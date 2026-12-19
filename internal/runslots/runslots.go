// Package runslots is the shared slot-filling sweep of the agents that start their own runs
// (D77, D81, D90): the Indexer, the Auditor and the Compactor all do "end the runs that were
// never recorded, count what is at work, then start what was queued by hand before the sweep's
// candidates", under an advisory lock the caller takes that keeps two replicas from filling the
// same slot. Each agent expresses itself as the queries it makes and what starting one candidate
// does; the loop is one.
package runslots

import "context"

// Fill starts the runs of one agent while fewer than parallel run: the orphaned runs are ended
// first, then what is at work is counted, then what was queued by hand is started, and then the
// sweep's candidates — in the caller's transaction, under the lock the caller took, which the
// hooks' queries run on. It returns how many runs it started.
//
// Each hook is the caller's own queries and logic: running says how many of its runs are at
// work; queued starts what was queued by hand, at most slots of it, oldest first, and returns
// how many it started; due starts the sweep's candidates in the slots that are still free, or
// none where a sweep is not wanted (nil, or its own earlier check), and returns how many it
// started.
func Fill(ctx context.Context, parallel int, orphans func(ctx context.Context) error, running func(ctx context.Context) (int, error), queued func(ctx context.Context, slots int) (int, error), due func(ctx context.Context, slots int) (int, error)) (int, error) {
	if orphans != nil {
		if err := orphans(ctx); err != nil {
			return 0, err
		}
	}
	active, err := running(ctx)
	if err != nil {
		return 0, err
	}
	slots := max(parallel, 1) - active
	if slots <= 0 {
		return 0, nil
	}
	started, err := queued(ctx, slots)
	if err != nil {
		return started, err
	}
	if due == nil || started >= slots {
		return started, nil
	}
	more, err := due(ctx, slots-started)
	return started + more, err
}
