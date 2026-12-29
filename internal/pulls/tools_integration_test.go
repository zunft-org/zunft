package pulls_test

import (
	"strings"
	"testing"

	"zunft/internal/agents"
	"zunft/internal/enum"
)

// A cooperating tool that pushes to a zunft/ branch after its pull request opened doesn't take
// the branch over (D153): its commit counts as Zunft's own, so a check that fails on the tool's
// head still starts the Engineer's fix, and its push goes without an ack. A bot needs no
// configuration: GitHub's own convention (a login ending in [bot]) tells.
func TestAToolsCommitKeepsTheChecksFix(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	wi, cs := e.openPull(t, "Show cents")

	tool, err := e.gh.ToolCommit("example-org", "payments-api", cs.Branch, "", map[string]string{"artifact.lock": "pin: 1\n"}, "Sync the lockfile", "artifactsync", true)
	if err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	fix := e.workOnFix(t, wi, tool, "fix.go")
	it, err := e.outbox.ProposeChangeSet(ctx, fix)
	if err != nil || it.Status != enum.OutboxAcked || !it.WithoutAck {
		t.Fatalf("the fix over the tool's commit: %+v, %v", it, err)
	}
}

// A service account Zunft's configuration lists keeps the loops running too (D153): a check
// that fails on its commit starts the fix, though GitHub doesn't know it as a bot.
func TestAConfiguredToolAccountKeepsTheChecksFix(t *testing.T) {
	e := setupWith(t, func(c *agents.Config) { c.Runs.GitHubToolLogins = []string{"artifactsync-sa"} })
	ctx := t.Context()
	wi, cs := e.openPull(t, "Show cents")

	tool, err := e.gh.ToolCommit("example-org", "payments-api", cs.Branch, "", map[string]string{"artifact.lock": "pin: 1\n"}, "Sync the lockfile", "artifactsync-sa", false)
	if err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	fix := e.workOnFix(t, wi, tool, "fix.go")
	if it, err := e.outbox.ProposeChangeSet(ctx, fix); err != nil || it.Status != enum.OutboxAcked || !it.WithoutAck {
		t.Fatalf("the fix over the listed account's commit: %+v, %v", it, err)
	}
}

// A service account Zunft doesn't list is a person to the loops: its commit hands the branch
// back, and a failure on it is left there (D153).
func TestAnUnlistedToolAccountStopsTheChecksFix(t *testing.T) {
	e := setup(t)
	wi, cs := e.openPull(t, "Show cents")

	tool, err := e.gh.ToolCommit("example-org", "payments-api", cs.Branch, "", map[string]string{"artifact.lock": "pin: 1\n"}, "Sync the lockfile", "artifactsync-sa", false)
	if err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	if err := e.gh.FinishChecks("example-org", "payments-api", tool, map[string]string{"test": "--- FAIL: fix.go"}); err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	e.looked(t)
	if ck := e.checks(t, wi); ck == nil || ck.HeadSHA != tool || ck.RunID != nil || !strings.Contains(ck.Note, "Someone else pushed") {
		t.Fatalf("the failure on an unlisted account's commit: %+v", ck)
	}
}

// A rebase replaces the branch's commits: a cooperating tool's among them is still Zunft's to
// replace, so the rebase goes without an ack (D140, D153).
func TestARebaseGoesOverToolsCommitsWithoutAck(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	wi, cs := e.openPull(t, "Show cents")

	if _, err := e.gh.ToolCommit("example-org", "payments-api", cs.Branch, "", map[string]string{"artifact.lock": "pin: 1\n"}, "Sync the lockfile", "artifactsync", true); err != nil {
		t.Fatal(err)
	}
	e.q.handled(t, e.svc)
	rebase := e.conflicts(t, wi, "first.go")
	redone := e.engineer(t, rebase, wi, "rebased.go")
	it, err := e.outbox.ProposeChangeSet(ctx, redone)
	if err != nil || it.Status != enum.OutboxAcked || !it.WithoutAck {
		t.Fatalf("the rebase over the tool's commit: %+v, %v", it, err)
	}
}
