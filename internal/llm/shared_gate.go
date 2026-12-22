package llm

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/platinummonkey/go-concurrency-limits/core"
	"github.com/platinummonkey/go-concurrency-limits/limit"

	"zunft/internal/db/dbq"
)

// AgingStep is how long a call waits at the gate before it moves up one priority class: the
// lowest class (sweeps) ranks with alerts after 2.5 minutes.
const AgingStep = 30 * time.Second

// The gate's contract with Postgres. slotLease is set in the SQL (llm.sql: the stale check and
// ExpireLLMSlots both use "interval '1 minute'") and named here so the Go side can hold the
// invariant; the two must stay in step when one of them changes. releaseBudget must stay below
// slotLease: a release that took longer than the lease would let the database expire the very
// slot it is still cleaning up.
const (
	slotLease       = time.Minute
	releaseBudget   = 10 * time.Second
	grantTick       = time.Second // how often Run looks at the gate
	grantEveryTicks = 5           // …and grants every so many looks
	listenRetry     = 5 * time.Second
)

// gateLockKey identifies the advisory lock that serialises changes to the gate.
const gateLockKey int64 = 0x7a756e66746c6c6d // "zunftllm"

// SharedGate limits how many chat calls run at once across all server replicas. Postgres
// holds the state: a row per waiting or running call (llm_slots) and the adaptive limit
// (llm_gate). Every change happens under one advisory lock: a finished call updates the limit
// with go-concurrency-limits' AIMD (one more when fast while all slots are busy, halved when
// slow or failing), then free slots go to the waiting calls with the highest priority, on any
// replica. Waiting replicas wake on a notification, or by polling once a second.
//
// A waiting call moves up one priority class every AgingStep, so a call of the lowest class
// waits behind the others for at most a few minutes: harnesses give up on a call that gets no
// first token for 5 minutes (OpenCode), which failed whole sweep runs on a busy model.
type SharedGate struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	owner    string // this replica
	start    int
	aging    time.Duration
	schedule Schedule
	metrics  *Metrics // optional
	log      *slog.Logger

	// The rate cap (D150): tokens per second chat calls may spend on average, and the bucket's
	// burst in tokens. 0, 0: no cap; the bucket below is untouched and no row is made.
	rate, burst float64

	mu      sync.Mutex
	waiting map[int64]chan struct{} // slot → closed once granted
	held    map[int64]time.Time     // granted slots this replica still holds, and since when

	limit atomic.Int32 // the limit last seen, for call records
}

// NewSharedGate makes the gate; rate is the token rate cap in tokens per second, burstSeconds
// its burst as seconds' worth of the rate (0: no cap, the deployment's default).
func NewSharedGate(pool *pgxpool.Pool, owner string, start int, schedule Schedule, rate, burstSeconds float64, metrics *Metrics, log *slog.Logger) *SharedGate {
	g := &SharedGate{
		pool: pool, q: dbq.New(pool), owner: owner, start: start, aging: AgingStep, schedule: schedule, metrics: metrics, log: log,
		waiting: map[int64]chan struct{}{}, held: map[int64]time.Time{},
	}
	g.limit.Store(int32(start))
	if rate > 0 {
		g.rate, g.burst = rate, rate*burstSeconds
	}
	return g
}

func (g *SharedGate) Limit() int { return int(g.limit.Load()) }

func (g *SharedGate) Acquire(ctx context.Context, p Priority) (func(Sample), error) {
	id, err := g.q.InsertLLMSlot(ctx, dbq.InsertLLMSlotParams{Priority: int32(p), Owner: g.owner})
	if err != nil {
		return nil, err
	}
	ready := make(chan struct{})
	g.mu.Lock()
	g.waiting[id] = ready
	g.mu.Unlock()

	if err := g.Grant(ctx); err == nil {
		g.collect(ctx)
	} else if ctx.Err() == nil {
		g.log.Warn("model gate: grant", "err", err)
	}
	select {
	case <-ready:
		return g.releaser(id), nil
	case <-ctx.Done():
		g.mu.Lock()
		delete(g.waiting, id)
		g.held[id] = time.Now() // so the release below cleans it up, granted or not
		g.mu.Unlock()
		g.releaser(id)(Sample{Ignore: true})
		return nil, ctx.Err()
	}
}

func (g *SharedGate) releaser(id int64) func(Sample) {
	var once sync.Once
	return func(s Sample) {
		once.Do(func() {
			// The caller's context may be gone (it hung up); the slot must be freed anyway.
			ctx, cancel := context.WithTimeout(context.Background(), releaseBudget)
			defer cancel()
			if err := g.release(ctx, id, s); err != nil {
				g.log.Warn("model gate: release; the slot expires in a minute", "slot", id, "err", err)
			}
			g.mu.Lock()
			delete(g.held, id)
			g.mu.Unlock()
		})
	}
}

// release frees the slot, feeds the call's outcome into the limit, and hands out free slots.
func (g *SharedGate) release(ctx context.Context, id int64, s Sample) error {
	return pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		q := g.q.WithTx(tx)
		if err := q.LockLLMGate(ctx, gateLockKey); err != nil {
			return err
		}
		st, err := g.state(ctx, q)
		if err != nil {
			return err
		}
		counts, err := q.CountLLMSlots(ctx)
		if err != nil {
			return err
		}
		granted, err := q.DeleteLLMSlot(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			granted = false // expired meanwhile
		} else if err != nil {
			return err
		}
		if granted && !s.Ignore {
			aimd := limit.NewAIMDLimit("llm", st.adaptive, 0.5, 1, core.EmptyMetricRegistryInstance)
			aimd.OnSample(s.Start.UnixNano(), int64(time.Since(s.Start)), int(counts.Running), s.Slow)
			next := max(1, min(aimd.EstimatedLimit(), st.hardCap))
			if next != st.adaptive {
				reason := "all slots busy and calls fast"
				if next < st.adaptive {
					reason = "slow or failed call"
				}
				if err := g.setLimit(ctx, q, st, next, reason); err != nil {
					return err
				}
				st.adaptive = next
			}
			if s.Tokens > 0 {
				if err := g.spend(ctx, q, s.Tokens); err != nil {
					return err
				}
			}
		}
		return g.grant(ctx, q, st)
	})
}

// Grant hands free slots to the highest-priority waiting calls, on any replica. Acquire and
// release do it; Run does it every few seconds too, for hard-cap changes and dead replicas.
func (g *SharedGate) Grant(ctx context.Context) error {
	return pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		q := g.q.WithTx(tx)
		if err := q.LockLLMGate(ctx, gateLockKey); err != nil {
			return err
		}
		st, err := g.state(ctx, q)
		if err != nil {
			return err
		}
		return g.grant(ctx, q, st)
	})
}

type gateState struct {
	adaptive, hardCap int
	night             bool
}

// state reads the gate, creating it on first use and applying a new hard cap (day and night).
// Lock held.
func (g *SharedGate) state(ctx context.Context, q *dbq.Queries) (gateState, error) {
	hardCap, night := g.schedule.HardCap(time.Now())
	row, err := q.GetLLMGate(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		st := gateState{adaptive: max(1, min(g.start, hardCap)), hardCap: hardCap, night: night}
		if err := q.InitLLMGate(ctx, dbq.InitLLMGateParams{AdaptiveLimit: int32(st.adaptive), HardCap: int32(hardCap), Night: night}); err != nil {
			return st, err
		}
		return st, q.InsertLLMLimitChange(ctx, dbq.InsertLLMLimitChangeParams{LimitValue: int32(st.adaptive), HardCap: int32(hardCap), Reason: "start"})
	}
	if err != nil {
		return gateState{}, err
	}
	st := gateState{adaptive: int(row.AdaptiveLimit), hardCap: int(row.HardCap), night: row.Night}
	if hardCap != st.hardCap || night != st.night {
		reason := "working hours: lower hard cap"
		if night {
			reason = "night: higher hard cap"
		}
		// The limit drops with the cap; at night it grows again step by step.
		st.hardCap, st.night = hardCap, night
		st.adaptive = max(1, min(st.adaptive, hardCap))
		return st, g.setLimit(ctx, q, st, st.adaptive, reason)
	}
	return st, nil
}

func (g *SharedGate) setLimit(ctx context.Context, q *dbq.Queries, st gateState, next int, reason string) error {
	if err := q.UpdateLLMGate(ctx, dbq.UpdateLLMGateParams{AdaptiveLimit: int32(next), HardCap: int32(st.hardCap), Night: st.night}); err != nil {
		return err
	}
	return q.InsertLLMLimitChange(ctx, dbq.InsertLLMLimitChangeParams{LimitValue: int32(next), HardCap: int32(st.hardCap), Reason: reason})
}

// spend charges the rate cap a finished call's tokens: its balance drops, but never below one
// burst of debt, so a burst of calls can't postpone every later call forever (D150). The
// bucket's row is made by the first refill; a capped deployment whose row is missing anyway
// has nothing to spend.
func (g *SharedGate) spend(ctx context.Context, q *dbq.Queries, cost int) error {
	b, err := q.GetLLMBucket(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.SpendLLMBucket(ctx, spendBucket(b.Tokens, cost, g.burst))
}

// allow refills the rate cap's bucket and reports the balance now: positive when a new call
// may start. A call blocked here waits at its slot, as one that waits for a slot does.
func (g *SharedGate) allow(ctx context.Context, q *dbq.Queries) (float64, error) {
	now := time.Now()
	b, err := q.GetLLMBucket(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := q.InitLLMBucket(ctx, g.burst); err != nil {
			return 0, err
		}
		return g.burst, nil
	}
	if err != nil {
		return 0, err
	}
	tokens, at := refillBucket(b.Tokens, g.rate, g.burst, b.RefilledAt, now)
	if tokens != b.Tokens || !at.Equal(b.RefilledAt) {
		if err := q.RefillLLMBucket(ctx, dbq.RefillLLMBucketParams{Tokens: tokens, RefilledAt: at}); err != nil {
			return 0, err
		}
	}
	return tokens, nil
}

// refillBucket is the rate cap's refill rule (D150): the balance grows by the rate times the
// time since it was last refilled, at most the bucket's size. A negative balance (debt from a
// burst) climbs to zero before any burst becomes spendable again. at is the moment the
// returned balance counts from; a clock moved backwards changes nothing.
func refillBucket(balance, rate, burst float64, since, now time.Time) (tokens float64, at time.Time) {
	dt := max(0.0, now.Sub(since).Seconds())
	return min(burst, balance+rate*dt), now
}

// spendBucket is the rate cap's spending rule: a finished call takes its tokens out of the
// balance, but the balance never drops below one burst of debt; the debt is what refill (above)
// repays, and it bounds how long a spend beyond the average can stall the next call.
func spendBucket(balance float64, cost int, burst float64) float64 {
	return max(-burst, balance-float64(cost))
}

// grant expires dead replicas' slots and fills free slots. Lock held.
func (g *SharedGate) grant(ctx context.Context, q *dbq.Queries, st gateState) error {
	if _, err := q.ExpireLLMSlots(ctx); err != nil {
		return err
	}
	if err := q.UpdateLLMGate(ctx, dbq.UpdateLLMGateParams{AdaptiveLimit: int32(st.adaptive), HardCap: int32(st.hardCap), Night: st.night}); err != nil {
		return err // also marks the gate as alive for the capacity page
	}
	limitNow := max(1, min(st.adaptive, st.hardCap))
	g.limit.Store(int32(limitNow))
	counts, err := q.CountLLMSlots(ctx)
	if err != nil {
		return err
	}
	free := int32(limitNow) - counts.Running
	if g.rate > 0 && free > 0 {
		tokens, err := g.allow(ctx, q)
		if err != nil {
			return err
		}
		if tokens <= 0 {
			free = 0 // the rate cap is empty; waiting calls stay queued until it refills
			if counts.Waiting > 0 {
				// A grant the cap held back: count it, so the capacity page and Grafana can
				// show whether the cap is doing anything (D150).
				if g.metrics != nil {
					g.metrics.paced()
				}
				if err := q.StallLLMBucket(ctx); err != nil {
					return err
				}
			}
		} else if float64(free) > tokens {
			free = max(int32(tokens), 1) // a positive balance, however small, lets one call start
		}
	}
	if g.metrics != nil {
		g.metrics.gate(limitNow, st.hardCap, int(counts.Running), int(counts.Waiting))
	}
	granted, err := q.GrantLLMSlots(ctx, dbq.GrantLLMSlotsParams{Free: free, AgeSeconds: g.aging.Seconds()})
	if err != nil || len(granted) == 0 {
		return err
	}
	return q.NotifyLLMSlots(ctx)
}

// collect wakes this replica's waiting calls whose slots were granted.
func (g *SharedGate) collect(ctx context.Context) {
	g.mu.Lock()
	ids := make([]int64, 0, len(g.waiting))
	for id := range g.waiting {
		ids = append(ids, id)
	}
	g.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	granted, err := g.q.GrantedLLMSlots(ctx, ids)
	if err != nil {
		if ctx.Err() == nil {
			g.log.Warn("model gate: check slots", "err", err)
		}
		return
	}
	g.mu.Lock()
	for _, id := range granted {
		if ready, ok := g.waiting[id]; ok {
			delete(g.waiting, id)
			g.held[id] = time.Now()
			close(ready)
		}
	}
	g.mu.Unlock()
}

// Run keeps this replica's slots alive and wakes its waiting calls, until ctx ends: on a
// notification, every grantTick, and every grantEveryTicks ticks it also grants (hard-cap
// changes, expired slots of dead replicas).
func (g *SharedGate) Run(ctx context.Context) {
	notes := make(chan struct{}, 1)
	go g.listen(ctx, notes)
	tick := time.NewTicker(grantTick)
	defer tick.Stop()
	for n := 0; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-notes:
		case <-tick.C:
			if n%grantEveryTicks == 0 {
				g.touch(ctx)
				if err := g.Grant(ctx); err != nil && ctx.Err() == nil {
					g.log.Warn("model gate: grant", "err", err)
				}
			}
		}
		g.collect(ctx)
	}
}

// maxHold is longer than any model call takes.
const maxHold = time.Hour

// touch marks this replica's slots as alive.
func (g *SharedGate) touch(ctx context.Context) {
	g.mu.Lock()
	ids := make([]int64, 0, len(g.waiting)+len(g.held))
	for id := range g.waiting {
		ids = append(ids, id)
	}
	for id, since := range g.held {
		// No call takes an hour: a slot held that long leaked. Left untouched, it expires at the
		// slot lease instead of blocking every later call.
		if time.Since(since) > maxHold {
			g.log.Warn("model gate: a slot held for over an hour; letting it expire", "slot", id)
			delete(g.held, id)
			continue
		}
		ids = append(ids, id)
	}
	g.mu.Unlock()
	if len(ids) > 0 {
		if err := g.q.TouchLLMSlots(ctx, ids); err != nil && ctx.Err() == nil {
			g.log.Warn("model gate: touch slots", "err", err)
		}
	}
}

// listen forwards notifications about granted slots, reconnecting when the connection drops.
func (g *SharedGate) listen(ctx context.Context, notes chan<- struct{}) {
	for ctx.Err() == nil {
		conn, err := g.pool.Acquire(ctx)
		if err == nil {
			_, err = conn.Exec(ctx, "LISTEN llm_slots")
			for err == nil {
				_, err = conn.Conn().WaitForNotification(ctx)
				if err == nil {
					select {
					case notes <- struct{}{}:
					default:
					}
				}
			}
			// The connection still listens: close it instead of returning it to the pool.
			_ = conn.Hijack().Close(context.Background())
		}
		if ctx.Err() == nil {
			g.log.Warn("model gate: listen; polling meanwhile", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(listenRetry):
			}
		}
	}
}
