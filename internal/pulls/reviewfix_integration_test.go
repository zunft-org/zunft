package pulls_test

import (
	"strings"
	"testing"

	"zunft/internal/enum"
	"zunft/internal/githubapp/githubtest"
)

// requestChanges submits a review that asks for changes on the task's pull request, as a reviewer
// would, and hands the event to the service, as the worker would.
func (e *env) requestChanges(t *testing.T, user, body string, comments []githubtest.ReviewComment) {
	t.Helper()
	if err := e.gh.ReviewWithComments("example-org", "payments-api", 1, user, "CHANGES_REQUESTED", body, comments); err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
}

// A review that asks for changes on one of Zunft's own pull requests starts the Engineer to
// address them (D153): what the review asked is recorded for the head, one run per reviewed head,
// and the notice comment says Zunft is on it. A later review on the same head replaces what was
// asked, not the run. The fix is pushed without an ack while the review still asks (D140), told
// in the same notice; an approval of the new head takes the notice away.
func TestRequestedChangesSetTheEngineerOnIt(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	wi, cs := e.openPull(t, "Show cents")

	e.requestChanges(t, "lena", "The cents are dropped.", []githubtest.ReviewComment{{Path: "first.go", Line: 1, Body: "Use %d.%02d."}})
	w, err := e.runs.Engineer.WorkItem(ctx, wi.ID)
	if err != nil {
		t.Fatal(err)
	}
	fix := w.LatestRun
	if fix == nil || fix.Reason != enum.RunReview {
		t.Fatalf("no review-fix run: %+v", fix)
	}
	b, err := e.runs.Runs.Briefing(ctx, *fix)
	if err != nil {
		t.Fatal(err)
	}
	if b.Base != cs.HeadSHA || b.Branch != cs.Branch ||
		!strings.Contains(b.Prompt, "## The requested changes") ||
		!strings.Contains(b.Prompt, "lena asked for changes") ||
		!strings.Contains(b.Prompt, "The cents are dropped.") ||
		!strings.Contains(b.Prompt, "`first.go:1`: Use %d.%02d.") {
		t.Fatalf("briefing: base %s, branch %s\n%s", b.Base, b.Branch, b.Prompt)
	}
	if notes := e.notices(t); len(notes) != 1 ||
		!strings.HasPrefix(notes[0], "### 🔧 Zunft is addressing the requested changes\n\n") ||
		!strings.Contains(notes[0], "lena asked for changes") {
		t.Fatalf("the review notice: %q", notes)
	}

	// A review that asks on the same head replaces what the first asked, and starts no run.
	e.requestChanges(t, "marta", "More importantly: rename.", nil)
	if w, _ = e.runs.Engineer.WorkItem(ctx, wi.ID); w.LatestRun == nil || w.LatestRun.ID != fix.ID {
		t.Fatalf("a second review started another run: %+v", w.LatestRun)
	}
	if notes := e.notices(t); len(notes) != 1 || !strings.Contains(notes[0], "marta asked for changes") {
		t.Fatalf("the notice after the second review: %q", notes)
	}

	// The Engineer addresses it. The change goes through the ack like any other, and is pushed
	// without one while the review still asks (D140); the one notice says it was.
	fixCS := e.engineer(t, *fix, wi, "cents_fix.go")
	it, err := e.outbox.ProposeChangeSet(ctx, fixCS)
	if err != nil {
		t.Fatal(err)
	}
	if it.Status != enum.OutboxAcked || !it.WithoutAck || it.ReviewFix == nil || it.ReviewFix.Number != 1 || it.ReviewFix.Reviewer != "marta" {
		t.Fatalf("the fix isn't pushed on its own: %+v", it)
	}
	if err := e.outbox.Execute(ctx, it.ID, true); err != nil {
		t.Fatal(err)
	}
	if p := e.gh.Pull("example-org", "payments-api", 1); p.HeadSHA != fixCS.HeadSHA {
		t.Fatalf("the fix wasn't pushed: head %s", p.HeadSHA)
	}
	e.q.handled(t, e.svc)
	if notes := e.notices(t); len(notes) != 1 ||
		!strings.HasPrefix(notes[0], "### 🚀 Zunft pushed a fix for the requested changes\n\n") ||
		!strings.Contains(notes[0], "marta's requested changes") ||
		!strings.Contains(notes[0], "> Added cents_fix.go") ||
		!strings.Contains(notes[0], "- `"+fixCS.HeadSHA[:8]+"`: a fix for marta's requested changes (push 1 of at most 3)") {
		t.Fatalf("the review notice after the push: %q", notes)
	}

	// An approval of the new head answers the requested changes: the notice is taken away.
	if err := e.gh.Review("example-org", "payments-api", 1, "lena", "APPROVED", "Looks good now."); err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	if notes := e.notices(t); len(notes) != 0 {
		t.Fatalf("after the approval the pull request still has the notice: %q", notes)
	}
}

// Requested changes of a person's pull request are for its author, not for Zunft's Engineer:
// nobody's fixes start, and the approval bookkeeping still sees the review.
func TestRequestedChangesOnAPersonsPullRequest(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	if _, err := e.gh.Commit("example-org", "payments-api", "lena/rounding", "refs/heads/main", map[string]string{
		"amount.go": "package main\n\nfunc Format(c int64) string {\n\treturn fmt.Sprint(c / 100)\n}\n",
	}, "Format euros"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.gh.OpenPull("example-org", "payments-api", "lena/rounding", "main", "Format euros", "Shows amounts in euros.", "lena", false); err != nil {
		t.Fatal(err)
	}
	e.requestChanges(t, "luca", "Use names, not numbers.", nil)
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pull_request_change_requests`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d change requests on a person's pull request", n)
	}
	if p := e.gh.Pull("example-org", "payments-api", 1); p.Comments != nil {
		t.Fatalf("a person's pull request carries a notice: %+v", p.Comments)
	}
}
