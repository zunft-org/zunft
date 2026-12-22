package qa_test

import (
	"testing"

	"github.com/google/uuid"

	"zunft/internal/db/dbq"
	"zunft/internal/enum"
)

// linkPull is a pull request on GitHub that asks for the review request's review (step 5b).
func linkPull(t *testing.T, e *env, rrID uuid.UUID) uuid.UUID {
	t.Helper()
	pr, err := dbq.New(e.Pool).UpsertPullRequest(t.Context(), dbq.UpsertPullRequestParams{
		RepoID: e.Repo.ID, Number: 1, Url: "https://example/demo/1", Title: "Rework storage",
		HeadBranch: "main", BaseBranch: "main", HeadSha: "main", State: enum.PullOpen, Draft: false, Author: "lena",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := dbq.New(e.Pool).SetPullRequestReviewRequest(t.Context(), dbq.SetPullRequestReviewRequestParams{ID: pr.ID, ReviewRequestID: &rrID}); err != nil {
		t.Fatal(err)
	}
	return pr.ID
}

// setPullHead moves the pull request's head, as a push would (D152).
func setPullHead(t *testing.T, e *env, sha string) {
	t.Helper()
	if _, err := dbq.New(e.Pool).UpsertPullRequest(t.Context(), dbq.UpsertPullRequestParams{
		RepoID: e.Repo.ID, Number: 1, Url: "https://example/demo/1", Title: "Rework storage",
		HeadBranch: "main", BaseBranch: "main", HeadSha: sha, State: enum.PullOpen, Draft: false, Author: "lena",
	}); err != nil {
		t.Fatal(err)
	}
}

// A push that keeps the commit leaves the review alone: only a head that moved on stops it (D152).
func TestStopForNewHeadLeavesAReviewOfTheHeadAlone(t *testing.T) {
	e := setup(t, 1000)
	ctx := t.Context()
	rr := e.Request(t) // reviews "add-median"; the pull request is at "main" (linkPull)
	prID := linkPull(t, e, rr.ID)
	// Both at the review's head: nothing to stop.
	setPullHead(t, e, rr.Head)
	if err := e.QA.StopForNewHead(ctx, prID); err != nil {
		t.Fatal(err)
	}
	got, err := e.QA.ReviewRequest(ctx, rr.ID)
	if err != nil || got.LatestRun == nil {
		t.Fatalf("the review request: %+v, %v", got, err)
	}
	if got.LatestRun.Status != enum.RunQueued {
		t.Fatalf("a review of the pull request's head was stopped: %s", got.LatestRun.Status)
	}
	// The head moved on: the review stops.
	setPullHead(t, e, "new-commits")
	if err := e.QA.StopForNewHead(ctx, prID); err != nil {
		t.Fatal(err)
	}
	got, err = e.QA.ReviewRequest(ctx, rr.ID)
	if err != nil || got.LatestRun == nil || got.LatestRun.Status != enum.RunCancelled {
		t.Fatalf("the review of the old head: %+v, %v", got.LatestRun, err)
	}
}

// A pull request whose commits moved on stops the running review, so the new head is reviewed
// instead of a review of commits nobody will merge (D151).
func TestStopForNewHeadStopsTheReview(t *testing.T) {
	e := setup(t, 1000)
	rr := e.Request(t)
	prID := linkPull(t, e, rr.ID)
	if err := e.QA.StopForNewHead(t.Context(), prID); err != nil {
		t.Fatal(err)
	}
	got, err := e.QA.ReviewRequest(t.Context(), rr.ID)
	if err != nil || got.LatestRun == nil {
		t.Fatalf("the review request: %+v, %v", got, err)
	}
	if got.LatestRun.Status != enum.RunCancelled {
		t.Fatalf("the review's run is %s, want it cancelled", got.LatestRun.Status)
	}
}

// A review in parts stops as a whole: the split, and the runs of the parts at work.
func TestStopForNewHeadStopsASplit(t *testing.T) {
	e := setup(t, 1000)
	svc, rr := startCase(t, e)
	prID := linkPull(t, e, rr.ID)
	setPullHead(t, e, "new-commits") // the pull request's head moved on
	if err := e.QA.StopForNewHead(t.Context(), prID); err != nil {
		t.Fatal(err)
	}
	c := current(t, svc, rr)
	if c.Status != enum.SplitCancelled {
		t.Fatalf("the split is %s, want it cancelled", c.Status)
	}
	for _, task := range c.Parts {
		if task.RunID != nil && task.RunStatus != enum.RunCancelled {
			t.Errorf("part %s's run is %s, want it cancelled", task.Title, task.RunStatus)
		}
	}
	if _, err := svc.QA.ReviewAgain(t.Context(), e.User, rr.ID); err != nil {
		t.Errorf("after the stop, the change can be reviewed again: %v", err)
	}
}

// A pull request without a review request has nothing to stop.
func TestStopForNewHeadHasNothingToStop(t *testing.T) {
	e := setup(t, 1000)
	pr, err := dbq.New(e.Pool).UpsertPullRequest(t.Context(), dbq.UpsertPullRequestParams{
		RepoID: e.Repo.ID, Number: 1, Url: "https://example/demo/1", Title: "Rework storage",
		HeadBranch: "main", BaseBranch: "main", HeadSha: "main", State: enum.PullOpen, Draft: false, Author: "lena",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.QA.StopForNewHead(t.Context(), pr.ID); err != nil {
		t.Fatalf("nothing to stop: %v", err)
	}
}

// A pull request that ended, merged or closed, stops the running review: nothing can be posted
// on it, and no head is reviewed again (D151).
func TestStopBecauseEndedStopsTheReview(t *testing.T) {
	e := setup(t, 1000)
	rr := e.Request(t)
	prID := linkPull(t, e, rr.ID)
	if err := e.QA.StopBecauseEnded(t.Context(), prID, "merged"); err != nil {
		t.Fatal(err)
	}
	got, err := e.QA.ReviewRequest(t.Context(), rr.ID)
	if err != nil || got.LatestRun == nil {
		t.Fatalf("the review request: %+v, %v", got, err)
	}
	if got.LatestRun.Status != enum.RunCancelled {
		t.Fatalf("the review's run is %s, want it cancelled", got.LatestRun.Status)
	}
}
