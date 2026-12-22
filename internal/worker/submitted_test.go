package worker_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"zunft/internal/enum"
	"zunft/internal/qa"
	"zunft/internal/worker"
)

// review starts a QA review run and queues its run job, as a worker would pick it up.
func (e *env) review(t *testing.T, insert *river.Client[pgx.Tx]) uuid.UUID {
	t.Helper()
	rr, err := e.svc.QA.CreateReviewRequest(t.Context(), e.user, qa.ReviewRequestInput{RepoID: e.repo.ID, Title: "Greet by name", Base: "main", Head: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.QA.StartReview(t.Context(), rr.ID, e.user.ID, time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	rr, err = e.svc.QA.ReviewRequest(t.Context(), rr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := insert.Insert(t.Context(), worker.RunArgs{RunID: rr.LatestRun.ID}, nil); err != nil {
		t.Fatal(err)
	}
	return rr.LatestRun.ID
}

func waitLong(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("waited 60 s for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// A run that submitted ends succeeded, also when its sandbox outlived the deadline: its stored
// result is what counts, and a run that timed out after submitting would be tried again an hour
// later, redoing the review it already handed in.
func TestSubmittedRunEndsSucceededPastItsDeadline(t *testing.T) {
	e := setup(t)
	insert, err := river.NewClient(riverpgxv5.New(e.pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	id := e.review(t, insert)
	stop := e.worker(t)
	defer stop()
	select {
	case <-e.kube.started:
	case <-time.After(30 * time.Second):
		t.Fatal("the run didn't start")
	}
	if _, err := e.svc.QA.SubmitReview(t.Context(), e.status(t, id), qa.ReviewInput{Verdict: "comment", Summary: "Fine."}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE runs SET deadline = now() - interval '1 minute' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the submitted run to end", func() bool { return e.status(t, id).Status != enum.RunRunning })
	if r := e.status(t, id); r.Status != enum.RunSucceeded {
		t.Errorf("a submitted run ends succeeded past its deadline, not %s", r.Status)
	}
}

// A watcher that loses its lease to another worker must still record a run that submitted: every
// handover otherwise leaves the run to the next watcher, and a finished sandbox is never
// concluded (the run would sit in "reporting" until its deadline).
func TestRunLostByItsWatcherStillConcludesWhenSubmitted(t *testing.T) {
	e := setup(t)
	insert, err := river.NewClient(riverpgxv5.New(e.pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	id := e.review(t, insert)
	stop := e.worker(t)
	defer stop()
	select {
	case <-e.kube.started:
	case <-time.After(30 * time.Second):
		t.Fatal("the run didn't start")
	}
	if _, err := e.svc.QA.SubmitReview(t.Context(), e.status(t, id), qa.ReviewInput{Verdict: "comment", Summary: "Fine."}); err != nil {
		t.Fatal(err)
	}
	// The lease lapses (as under a worker restart) and another worker takes it; the watcher gives
	// the run up at its next renewal. The submitted run must be concluded anyway.
	if _, err := e.pool.Exec(t.Context(), `UPDATE runs SET supervised_until = now() - interval '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.svc.Runs.ClaimSupervision(t.Context(), id, "intruder", time.Minute); err != nil || !ok {
		t.Fatalf("the intruder claims the lease: %v, %v", ok, err)
	}
	waitLong(t, "the submitted run's end", func() bool { return e.status(t, id).Status != enum.RunRunning })
	if r := e.status(t, id); r.Status != enum.RunSucceeded || e.kube.stopped() != 1 {
		t.Errorf("the run ends succeeded and its sandbox stops: %s, %d stops", r.Status, e.kube.stopped())
	}
}
