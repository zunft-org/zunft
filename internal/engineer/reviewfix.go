package engineer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"zunft/internal/core"
	"zunft/internal/db/dbq"
	"zunft/internal/enum"
	"zunft/internal/runs"
	"zunft/internal/xtext"
)

// A reviewer asked for changes on one of Zunft's pull requests (D153). The Engineer addresses the
// review in a run like the fix of failed checks (D97): on the pull request's branch at the head
// the review was made on, briefed with what the review asked. One run per reviewed head; none
// while another Engineer run of the ticket is queued or running. The change set it makes goes
// through the checks and the ack like any other.

// ReviewActor is the one who starts the fix of requested changes.
var ReviewActor = core.Actor{Kind: "system", ID: "review-fix", Name: "Requested changes"}

// StartReviewFix starts the Engineer on the ticket of a pull request a reviewer asked to change
// (D153): to address the review on the head it was made on. One run per reviewed head; none while
// another Engineer run of the ticket is queued or running. why says why none started.
func (s *Service) StartReviewFix(ctx context.Context, changeRequestID uuid.UUID) (*runs.Run, string, error) {
	if !s.runs.RoleOn(runs.RoleEngineer) {
		return nil, "The Engineer is switched off.", nil
	}
	var out *runs.Run
	note := ""
	err := dbq.InTx(ctx, s.pool, func(tx pgx.Tx, q *dbq.Queries) error {
		c, err := q.LockPullRequestChangeRequest(ctx, changeRequestID)
		if err != nil {
			return core.NotFound(err)
		}
		if c.RunID != nil {
			return nil
		}
		pr, err := q.GetPullRequest(ctx, c.PullRequestID)
		if err != nil {
			return err
		}
		// Moved on (merged, closed, a newer head), or a branch Zunft doesn't push over: the
		// review asked about commits that are no longer the pull request's.
		if pr.State != enum.PullOpen || pr.WorkItemID == nil || pr.HeadSha != c.HeadSha || !strings.HasPrefix(pr.HeadBranch, BranchPrefix) {
			note = "The pull request moved on, or the branch isn't Zunft's; the requested changes are left."
			return q.SetPullRequestChangeRequestNote(ctx, dbq.SetPullRequestChangeRequestNoteParams{ID: c.ID, Note: note})
		}
		wi, err := q.GetWorkItem(ctx, *pr.WorkItemID)
		if err != nil {
			return err
		}
		// A fix starts from the ticket's own repository; a pull request in another one, from
		// before a task changed one repository only (D112), waits for people.
		if pr.RepoID != wi.RepoID {
			note = "The pull request is in another repository than the task's; the Engineer addresses requested changes only in the task's own."
			return q.SetPullRequestChangeRequestNote(ctx, dbq.SetPullRequestChangeRequestNoteParams{ID: c.ID, Note: note})
		}
		if latest, err := q.RunsForWorkItem(ctx, &wi.ID); err == nil && len(latest) > 0 && (latest[0].Status == enum.RunQueued || latest[0].Status == enum.RunRunning) {
			note = "The Engineer was already working on the task."
			return q.SetPullRequestChangeRequestNote(ctx, dbq.SetPullRequestChangeRequestNoteParams{ID: c.ID, Note: note})
		}
		r, err := s.queueEngineer(ctx, tx, q, nil, ReviewActor, wi, enum.RunReview, nil)
		if err != nil {
			return err
		}
		out = &r
		return q.SetPullRequestChangeRequestRun(ctx, dbq.SetPullRequestChangeRequestRunParams{ID: c.ID, RunID: &r.ID})
	})
	return out, note, err
}

// reviewBriefing is the briefing's part about the requested changes, for a fix's run: the review
// a reviewer asked for changes with, its body and the comments it made on lines of the diff.
func reviewBriefing(c dbq.PullRequestChangeRequest, pr dbq.PullRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Pull request #%d, at `%s`: %s asked for changes.\n", pr.Number, xtext.Short(c.HeadSha, 8), c.Reviewer)
	if body := strings.TrimSpace(c.Body); body != "" {
		fmt.Fprintf(&b, "\nThe review says:\n\n%s\n", body)
	}
	var comments []struct {
		Path string `json:"path"`
		Line int    `json:"line"`
		Body string `json:"body"`
	}
	_ = json.Unmarshal(c.Comments, &comments)
	if len(comments) > 0 {
		b.WriteString("\nThe comments it made on lines of the diff:\n")
		for _, cm := range comments {
			if cm.Line > 0 {
				fmt.Fprintf(&b, "- `%s:%d`: %s\n", cm.Path, cm.Line, cm.Body)
			} else {
				fmt.Fprintf(&b, "- `%s`: %s\n", cm.Path, cm.Body)
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
