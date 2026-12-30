package engineer

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"zunft/internal/core"
	"zunft/internal/db/dbq"
	"zunft/internal/enum"
)

// CancelTask is what a revision of a case's plan does to a ticket of the plan it replaces
// (D148), in the caller's transaction (which holds the case's lock): the runs at work on it are
// stopped, what its runs asked to fetch that nobody decided ends with them, its latest change
// goes no further (continued), and the pushes of its changes that wait for an ack, or failed,
// are withdrawn. A ticket whose change was merged is not cancelled: that work stands.
func (s *Service) CancelTask(ctx context.Context, tx pgx.Tx, q *dbq.Queries, actor core.Actor, wi dbq.WorkItem, reason string) error {
	active, err := q.ActiveRunsOnWorkItem(ctx, wi.ID)
	if err != nil {
		return err
	}
	why := "Stopped: " + reason
	for _, r := range active {
		if _, err := s.runs.Stop(ctx, tx, actor, r.ID, why); err != nil {
			return err
		}
	}
	if _, err := q.CancelDependencyRequestsOfWorkItem(ctx, wi.ID); err != nil {
		return err
	}
	// Its change goes no further: the plan it was made under is replaced, so it is not a change
	// that ships. One that is pushed stays what it is, the change on the branch.
	if cs, err := q.LatestChangeSetForWorkItem(ctx, wi.ID); err == nil {
		switch cs.Status {
		case enum.ChangeSetReviewing, enum.ChangeSetReady, enum.ChangeSetPaused, enum.ChangeSetQuestion:
			if _, err := moveChangeSet(ctx, q, cs.ID, cs.Status, enum.ChangeSetContinued); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	withdrawn, err := q.WithdrawPushes(ctx, dbq.WithdrawPushesParams{WorkItemID: &wi.ID, Reason: reason})
	if err != nil {
		return err
	}
	for _, id := range withdrawn {
		if err := core.WriteAudit(ctx, q, actor, "outbox.withdraw", id.String(), map[string]any{"reason": reason}); err != nil {
			return err
		}
	}
	if _, err := q.CancelWorkItem(ctx, dbq.CancelWorkItemParams{ID: wi.ID, CancelledReason: reason}); err != nil {
		return err
	}
	return core.WriteAudit(ctx, q, actor, "work_item.cancel", wi.ID.String(), map[string]any{
		"reason": reason, "stopped": len(active), "pushesWithdrawn": len(withdrawn),
	})
}
