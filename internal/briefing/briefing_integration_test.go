package briefing_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"zunft/internal/agents"
	"zunft/internal/briefing"
	"zunft/internal/catalog"
	"zunft/internal/core"
	"zunft/internal/engineer"
	"zunft/internal/findings"
	"zunft/internal/memory"
	"zunft/internal/memory/memorytest"
	"zunft/internal/runs"
	"zunft/internal/runs/runstest"
	"zunft/internal/testdb"
)

type noQueue struct{ runstest.NoQueue }

func TestBriefing(t *testing.T) {
	pool := testdb.New(t)
	c := core.New(pool, slog.Default())
	lena, _ := c.LoginOIDC(t.Context(), core.OIDCIdentity{Subject: "lena", DisplayName: "Lena"})
	svc := agents.New(pool, agents.Config{Runs: runs.Config{Backend: "none", AllowLocalRepos: true}, Engineer: engineer.Config{Timeout: time.Hour}}, noQueue{}, slog.Default())
	repo, err := svc.Runs.AddRepo(t.Context(), lena, runs.RepoInput{Name: "billing-api", Remote: "https://example.com/billing-api.git"})
	if err != nil {
		t.Fatal(err)
	}
	wi, err := svc.Engineer.CreateWorkItem(t.Context(), lena, engineer.WorkItemInput{RepoID: repo.ID, Title: "Retry ledger calls", Description: "Ledger calls time out under load; retry them."})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Runs.StoreDocs(t.Context(), repo.ID, strings.Repeat("a", 40), []runs.Doc{
		{Path: "AGENTS.md", Content: "Run make test before committing."}, {Path: "README.md", Content: "Billing API."},
	}); err != nil {
		t.Fatal(err)
	}
	cat := catalog.New(pool)
	if _, _, err := cat.Apply(t.Context(), repo.ID, "abc", []catalog.Found{
		{Service: "billing-api", Kind: "repo", Value: "billing-api", Rule: "found-in-repo"},
		{Service: "billing-api", Kind: "owner", Value: "@org/payments", Rule: "codeowners"},
		{Service: "billing-api", Kind: "workload", Value: "payments/Deployment/billing-api", Rule: "k8s-workload"},
		{Service: "checkout", Kind: "depends_on", Value: "billing-api", Rule: "env-url"},
	}); err != nil {
		t.Fatal(err)
	}
	store := findings.New(pool)
	if _, _, err := store.Report(t.Context(), []string{"no-alert-rules"}, nil, []findings.Result{
		{Detector: "no-alert-rules", Fingerprint: "a", Domain: "operations", Severity: "medium", Title: "billing-api has no alert rules", Explanation: "x", Services: []string{"billing-api"}},
		{Detector: "no-alert-rules", Fingerprint: "b", Domain: "operations", Severity: "medium", Title: "other-service has no alert rules", Explanation: "x", Services: []string{"other"}},
	}); err != nil {
		t.Fatal(err)
	}
	mem := memory.New(pool, time.Hour, time.Hour, 2, memory.DefaultMinScore, slog.Default()).WithModel(memorytest.New().Embed, memorytest.New().Extract)
	if _, err := mem.Propose(t.Context(), core.UserActor(lena), &lena, memory.ProposeInput{Text: "Ledger calls need a 2s timeout; retry ledger at most twice.", Scope: memory.Personal, Verbatim: true}); err != nil {
		t.Fatal(err)
	}

	b := &briefing.Builder{Runs: svc.Runs, Indexer: svc.Indexer, Engineer: svc.Engineer, Catalog: cat, Findings: store, Memory: mem, BaseURL: "https://zunft.example.com"}
	text, err := b.Build(t.Context(), lena, briefing.Request{Ticket: wi.ID.String()[:8]})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Ticket: Retry ledger calls",
		"https://zunft.example.com/work/tasks/" + wi.ID.String(),
		"Ledger calls time out under load",
		"- billing-api; owners @org/payments; repositories billing-api; workloads payments/Deployment/billing-api; used by checkout",
		"Run make test before committing.",
		"Ledger calls need a 2s timeout",
		"- medium: billing-api has no alert rules",
		"## Recent tickets in billing-api",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("briefing lacks %q:\n%s", want, text)
		}
	}
	for _, not := range []string{"Billing API.", "other-service"} {
		if strings.Contains(text, not) {
			t.Errorf("briefing has %q, which doesn't belong:\n%s", not, text)
		}
	}
	if _, err := b.Build(t.Context(), lena, briefing.Request{Service: "nope"}); err == nil {
		t.Error("an unknown service must be an error")
	}
	if _, err := b.Build(t.Context(), lena, briefing.Request{}); err == nil {
		t.Error("a briefing needs a ticket, repository or service")
	}
}
