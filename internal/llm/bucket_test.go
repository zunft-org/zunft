package llm

import (
	"testing"
	"time"
)

// The rate cap's bucket (D150): refill grows the balance by the rate over the elapsed time, up
// to the burst; spend takes a call's tokens out, down to one burst of debt; refill repays debt
// before any burst becomes spendable.

func TestRefillBucket(t *testing.T) {
	since := time.Unix(0, 0)
	cases := []struct {
		name       string
		balance    float64
		rate       float64
		burst      float64
		elapsed    time.Duration
		wantTokens float64
	}{
		{"empty bucket gains the rate times the time", 0, 100, 10000, time.Minute, 100 * 60},
		{"debt climbs towards zero before any burst", -500, 100, 10000, time.Minute, -500 + 100*60},
		{"the balance is capped at the burst", 900, 100, 1000, time.Minute, 1000},
		{"no time passes, nothing changes", 300, 100, 10000, 0, 300},
		{"a clock moved backwards changes nothing", 300, 100, 10000, -time.Minute, 300},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tokens, at := refillBucket(c.balance, c.rate, c.burst, since, since.Add(c.elapsed))
			if at != since.Add(c.elapsed) {
				t.Errorf("refillBucket: balance counts from %v, want %v", at, since.Add(c.elapsed))
			}
			if tokens != c.wantTokens {
				t.Errorf("refillBucket: tokens %v, want %v", tokens, c.wantTokens)
			}
		})
	}
}

func TestSpendBucket(t *testing.T) {
	const burst = 1000.0
	cases := []struct {
		name    string
		balance float64
		cost    int
		want    float64
	}{
		{"a call takes its tokens out", 500, 200, 300},
		{"spending a full burst empties the bucket", 1000, 1000, 0},
		{"more than a burst leaves one burst of debt", 200, 3000, -1000},
		{"debt never grows past one burst", -990, 50, -1000},
		{"a free call costs nothing", 500, 0, 500},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := spendBucket(c.balance, c.cost, burst); got != c.want {
				t.Errorf("spendBucket: %v, want %v", got, c.want)
			}
		})
	}
}

// A bucket that refills 100 tokens a second with a 1000-token burst lets a burst of 10 calls
// through at once and then paces the rest to the rate: the first ten calls spend the burst,
// the eleventh starts once a second's refill has turned the balance positive.
func TestRateCapPacesCalls(t *testing.T) {
	now := time.Unix(0, 0)
	balance, burst, cost := 1000.0, 1000.0, 100
	for i := 0; i < 10; i++ {
		if balance <= 0 {
			t.Fatalf("call %d: the bucket is empty before the burst is spent", i+1)
		}
		balance = spendBucket(balance, cost, burst)
	}
	if balance != 0 {
		t.Fatalf("after ten 100-token calls the bucket holds %v, want 0", balance)
	}
	balance, _ = refillBucket(balance, 100, burst, now, now.Add(time.Second))
	if balance != 100 {
		t.Fatalf("after one second the bucket holds %v, want the rate times the second", balance)
	}
}

// The arithmetic keeps the average spend at the rate even over a demanding sequence: spend as
// fast as the burst allows, refill steadily, and the total spent after a day is the day's
// refill at the rate, plus (at most) the one-time start-up burst.
func TestRateCapAverage(t *testing.T) {
	now := time.Unix(0, 0)
	const burst, rate, cost = 1000.0, 50.0, 100
	balance := burst
	for step := 0; step < 86400; step++ { // one second per step, a day
		balance, _ = refillBucket(balance, rate, burst, now.Add(time.Duration(step)*time.Second), now.Add(time.Duration(step+1)*time.Second))
		for balance >= cost {
			balance = spendBucket(balance, cost, burst)
		}
	}
	day := 86400.0 * rate
	total := burst + day - balance
	if total <= day || total > day+burst {
		t.Errorf("spent %v tokens in a day at %v/s, want at most the refill plus the burst (%.0f..%.0f)", total, rate, day, day+burst)
	}
}
