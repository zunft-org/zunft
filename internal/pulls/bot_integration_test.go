package pulls_test

import (
	"testing"

	"github.com/google/uuid"
)

// A bot's pull request is noticed but not reviewed on its own (D155): it waits in Zunft until an
// engineer starts its review there, and neither new commits nor the sweep review it later. A
// person's pull request is reviewed as always.
func TestABotsPullRequestWaitsForItsReview(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	// A person's pull request is reviewed at once.
	if _, err := e.gh.Commit("example-org", "payments-api", "lena/rounding", "refs/heads/main", map[string]string{
		"amount.go": "package main\n\nfunc Format(c int64) string {\n\treturn fmt.Sprint(c / 100)\n}\n",
	}, "Format euros"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.gh.OpenPull("example-org", "payments-api", "lena/rounding", "main", "Format euros", "Shows amounts in euros.", "lena", false); err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	if len(e.q.reviews) != 1 {
		t.Fatalf("the person's pull request wasn't reviewed: %v", e.q.reviews)
	}
	// A bot's pull request is noticed but not reviewed on its own.
	if _, err := e.gh.Commit("example-org", "payments-api", "renovate/go", "refs/heads/main", map[string]string{
		"go.mod": "module example.org/payments\n",
	}, "Bump Go"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.gh.OpenPull("example-org", "payments-api", "renovate/go", "main", "Update Go", "", "renovate[bot]", false); err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	if len(e.q.reviews) != 1 {
		t.Fatalf("a bot's pull request was reviewed on its own: %v", e.q.reviews)
	}
	awaiting, err := e.runs.QA.ListAwaitingPulls(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	var pullID uuid.UUID
	for _, p := range awaiting {
		if p.Repo == e.repo.Name && p.Number == 2 {
			pullID = p.ID
		}
	}
	if pullID == uuid.Nil {
		t.Fatalf("the bot's pull request isn't the one awaiting: %+v", awaiting)
	}
	// Starting its review in Zunft does: the review request is made, at the pull request's head.
	if _, err := e.runs.QA.StartPullReview(ctx, e.user, pullID); err != nil {
		t.Fatal(err)
	}
	if len(e.q.reviews) != 2 {
		t.Fatalf("starting the bot's review: %v", e.q.reviews)
	}
	if n, err := e.awaitingCount(t); err != nil {
		t.Fatal(err)
	} else if n != 0 {
		t.Fatalf("the started review still waits: %d", n)
	}
	// New commits don't start it again on their own, or through the sweep: only the start in
	// Zunft does.
	head, err := e.gh.Commit("example-org", "payments-api", "renovate/go", "", map[string]string{"go.mod": "module x\n"}, "Bump Go")
	if err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	if err := e.svc.Reviews(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.q.reviews) != 2 {
		t.Fatalf("a bot's new commits were reviewed on their own: %v", e.q.reviews)
	}
	// Starting it again is a re-review, of the same review request at the new head (D146): the
	// commits that came since are reviewed, and it doesn't wait anew.
	rr, err := e.runs.QA.StartPullReview(ctx, e.user, pullID)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.q.reviews) != 3 || e.q.reviews[2] != e.q.reviews[1] {
		t.Fatalf("starting the bot's review again: %v", e.q.reviews)
	}
	if rr.Head != head {
		t.Fatalf("the re-review is at %s, want the new head %s", rr.Head, head)
	}
	if n, err := e.awaitingCount(t); err != nil {
		t.Fatal(err)
	} else if n != 0 {
		t.Fatalf("a running review still waits: %d", n)
	}
}

// awaitingCount is how many pull requests wait for their review in Zunft.
func (e *env) awaitingCount(t *testing.T) (int, error) {
	t.Helper()
	awaiting, err := e.runs.QA.ListAwaitingPulls(t.Context(), 100)
	return len(awaiting), err
}
