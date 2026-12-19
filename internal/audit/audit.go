// Package audit is the Auditor's work: audits of repositories (D81), the sweep that starts them
// and what its runs report (audits.go), the check of one finding once its case shipped (D104,
// checks.go), and recording what an audit reported, once its run ended: the findings whose
// evidence holds at the audited commit, and the open findings it saw fixed.
package audit

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"

	"zunft/internal/findings"
	"zunft/internal/quote"
	"zunft/internal/repocache"
	"zunft/internal/runs"
	"zunft/internal/xtext"
)

// Recorder records an Auditor run's audit once the run ended (D81): each finding it reported is
// kept only if its file exists at the audited commit and has that line; findings in one file and
// category become one; the open findings it saw fixed, and those whose file is gone, are resolved.
type Recorder struct {
	Audits   *Service
	Runs     *runs.Service
	Findings *findings.Store
	Cache    *repocache.Cache
	Log      *slog.Logger
}

// Record records the audit of an Auditor run that ended; one recorded already is left alone.
func (rec *Recorder) Record(ctx context.Context, run runs.Run) error {
	runSvc, store, cache, log := rec.Runs, rec.Findings, rec.Cache, rec.Log
	a, err := rec.Audits.AuditOfRun(ctx, run.ID)
	if err != nil || a.Status != "running" {
		return err // recorded already
	}
	done := run.SubmittedAt != nil
	reason := ""
	if !done {
		reason = cmp.Or(run.Error, "The run ended without submitting the audit.")
	}
	repo, err := runSvc.Repo(ctx, run.RepoID)
	if err != nil {
		return err
	}
	dir, err := cache.Fresh(ctx, repocache.Repo{ID: repo.ID, Remote: repo.Remote, DefaultBranch: repo.DefaultBranch})
	if err != nil {
		return rec.Audits.CompleteAudit(ctx, a.ID, false, 0, len(a.Reported), 0, "Zunft couldn't read the repository to check the findings: "+err.Error())
	}
	files := map[string][]string{} // a file's lines at the commit; nil: not there
	read := func(p string) []string {
		if l, ok := files[p]; ok {
			return l
		}
		l, err := repocache.Lines(ctx, dir, a.Commit, p)
		if err != nil {
			l = nil
		}
		files[p] = l
		return l
	}
	count := func(p string) int {
		if l := read(p); l != nil {
			return len(l)
		}
		return -1
	}
	evidence := func(f AuditFinding) findings.Evidence {
		ev := findings.Evidence{Label: fmt.Sprintf("%s:%d", f.Path, f.Line), Repo: repo.Name, Path: f.Path, Line: f.Line, Commit: a.Commit}
		ev.Snippet, ev.SnippetStart = quote.Snippet(read(f.Path), f.Line)
		return ev
	}
	var results []findings.Result
	byKey := map[string]int{}
	dropped := 0
	for _, f := range a.Reported {
		if n := count(f.Path); n < 0 || f.Line > n {
			dropped++
			continue
		}
		key := "auditor|" + repo.Name + "|" + f.Category + "|" + f.Path
		if i, ok := byKey[key]; ok {
			results[i].Explanation += fmt.Sprintf("\n\nAlso at line %d: %s. %s", f.Line, f.Title, f.Explanation)
			results[i].Evidence = append(results[i].Evidence, evidence(f))
			continue
		}
		byKey[key] = len(results)
		results = append(results, findings.Result{
			Detector: findings.DetectorPrefix + f.Category, Fingerprint: key, Domain: AuditCategories[f.Category], Severity: f.Severity,
			Title: f.Title, Explanation: f.Explanation, Fix: f.Fix, Services: f.Services,
			Evidence: []findings.Evidence{evidence(f)},
		})
	}
	var resolve []findings.Resolution
	if done {
		for _, r := range a.Resolutions {
			resolve = append(resolve, findings.Resolution{ID: r.Finding, Reason: fmt.Sprintf("The Auditor saw it fixed at %s: %s", xtext.Short(a.Commit, 8), r.Reason)})
		}
	}
	open, err := store.OpenInRepo(ctx, repo.ID)
	if err != nil {
		return err
	}
	for _, f := range open {
		if len(f.Evidence) > 0 && f.Evidence[0].Path != "" && count(f.Evidence[0].Path) < 0 {
			resolve = append(resolve, findings.Resolution{ID: f.ID, Reason: fmt.Sprintf("Its file %s is gone at %s.", f.Evidence[0].Path, xtext.Short(a.Commit, 8))})
		}
	}
	opened, resolved, err := store.Record(ctx, repo.ID, run.ID, results, resolve)
	if err != nil {
		return err
	}
	log.Info("audit: recorded", "repo", repo.Name, "commit", xtext.Short(a.Commit, 8), "found", len(results), "new", opened, "dropped", dropped, "resolved", resolved)
	return rec.Audits.CompleteAudit(ctx, a.ID, done, len(results), dropped, resolved, reason)
}
