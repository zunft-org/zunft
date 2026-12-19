package llm

import (
	"testing"
	"time"
)

// SetAging changes how long a call waits before it moves up a priority class, for tests.
func (g *SharedGate) SetAging(d time.Duration) { g.aging = d }

// TestGateContract pins the invariant the shared gate's constants carry: the slot lease in
// Postgres (llm.sql) is longer than the budget a release gets, so a release always finishes
// before the database can consider the slot a dead replica's.
func TestGateContract(t *testing.T) {
	if releaseBudget >= slotLease {
		t.Fatalf("releaseBudget %s must be shorter than slotLease %s", releaseBudget, slotLease)
	}
	if grantTick <= 0 || grantEveryTicks <= 0 || listenRetry <= 0 {
		t.Fatal("the gate's polling constants must be positive")
	}
}
