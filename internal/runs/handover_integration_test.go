package runs_test

import (
	"strings"
	"testing"
)

// A run's handover digest ends with its notes; a run with fewer than six notes must not lose the
// end of its slice and panic, as it did when the digest kept a window of six unconditionally (D152).
func TestHandoverDigestWithFewNotes(t *testing.T) {
	e := setup(t, 1000)
	ctx := t.Context()
	run := e.EngineerRun(t, "A task")
	for i := 0; i < 2; i++ {
		e.Runs.Note(ctx, run.ID, "step "+string(rune('a'+i)))
	}
	r, err := e.Runs.Run(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.Runs.HandoverDigest(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Its notes:") || !strings.Contains(out, "step b") {
		t.Fatalf("the digest lost the notes: %q", out)
	}
}
