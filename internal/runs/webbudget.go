package runs

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"zunft/internal/core"
	"zunft/internal/db/dbq"
)

// ErrWebBudget: the run has used all its web requests.
var ErrWebBudget = errors.New("the run has used all its web requests")

// TakeWebRequest counts one web tool call against the run's budget.
func (s *Service) TakeWebRequest(ctx context.Context, runID uuid.UUID, budget int) (int, error) {
	n, err := s.q.TakeWebRequest(ctx, dbq.TakeWebRequestParams{ID: runID, Budget: int32(budget)})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrWebBudget
	}
	return int(n), err
}

// Audit writes what a run did to the audit log.
func (s *Service) Audit(ctx context.Context, run Run, action, target string, details map[string]any) {
	if err := core.WriteAudit(ctx, s.q, run.Actor(), action, target, details); err != nil {
		s.log.Warn("audit", "run", run.ID, "action", action, "err", err)
	}
}
