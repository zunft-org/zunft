package memory

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"zunft/internal/core"
	"zunft/internal/db/dbq"
)

// Decision is one thing memory decided on its own: an auto-confirm, an auto-retire or a
// renewal. The feed (Memory › Automation) shows them with their evidence and a way back; a
// wrong call is one click from a person (UndoDecision).
type Decision struct {
	ID        uuid.UUID  `json:"id"`
	EntryID   *uuid.UUID `json:"entryId,omitempty"`
	Kind      string     `json:"kind" enum:"confirmed,retired,renewed,restored,correction"`
	Summary   string     `json:"summary"`
	Evidence  string     `json:"evidence,omitempty"`
	ByName    string     `json:"byName" doc:"Who decided: “auto”, or the person who undid it"`
	CreatedAt time.Time  `json:"createdAt"`
	Undone    bool       `json:"undone"`
	UndoneAt  *time.Time `json:"undoneAt,omitempty"`
	// Entry is the entry the decision was about, when it still exists.
	Entry *Entry `json:"entry,omitempty"`
}

// record writes one automation feed row, in the same transaction as the change it explains.
func (s *Service) record(ctx context.Context, q *dbq.Queries, by core.Actor, entryID uuid.UUID, kind, summary, evidence string) error {
	_, err := q.InsertMemoryDecision(ctx, dbq.InsertMemoryDecisionParams{
		EntryID: &entryID, Kind: kind, Summary: summary, Evidence: evidence, ByName: by.Name,
	})
	return err
}

// ListDecisions returns the automation feed, newest first, optionally one kind (the tab's
// filters). The entry each decision was about rides along, for the card and the undo.
func (s *Service) ListDecisions(ctx context.Context, kind string, limit int) ([]Decision, error) {
	rows, err := s.q.ListMemoryDecisions(ctx, dbq.ListMemoryDecisionsParams{
		Kind: nullableKind(kind), MaxRows: int32(min(max(limit, 1), 100)),
	})
	if err != nil {
		return nil, err
	}
	entries := map[uuid.UUID]Entry{}
	var ids []uuid.UUID
	for _, r := range rows {
		if r.EntryID != nil {
			ids = append(ids, *r.EntryID)
		}
	}
	for i := 0; i < len(ids); i += 100 {
		end := min(i+100, len(ids))
		es, err := s.q.GetMemoriesByIDs(ctx, ids[i:end])
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			entries[e.ID] = entryFrom(e, nil)
		}
	}
	out := make([]Decision, len(rows))
	for i, r := range rows {
		d := Decision{
			ID: r.ID, EntryID: r.EntryID, Kind: r.Kind, Summary: r.Summary, Evidence: r.Evidence,
			ByName: r.ByName, CreatedAt: r.CreatedAt, Undone: r.Undone, UndoneAt: r.UndoneAt,
		}
		if r.EntryID != nil {
			if e, ok := entries[*r.EntryID]; ok {
				d.Entry = &e
			}
		}
		out[i] = d
	}
	return out, nil
}

// ListDecisionKinds are the feed's filters.
func (s *Service) ListDecisionKinds() []string { return []string{"confirmed", "retired", "renewed"} }

// nullableKind is the feed's kind filter: empty means every kind.
func nullableKind(kind string) *string {
	if kind == "" {
		return nil
	}
	return &kind
}

// UndoDecision sends one of the machine's calls back to a person: an auto-confirmed entry
// goes to review again, an auto-retired one is restored. What the undo did is recorded in the
// audit log and marked on the feed row, so the automation stays auditable.
func (s *Service) UndoDecision(ctx context.Context, reviewer core.User, id uuid.UUID) (Decision, error) {
	d, err := s.q.GetMemoryDecision(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Decision{}, core.ErrNotFound
	}
	if err != nil {
		return Decision{}, err
	}
	if d.Undone {
		return Decision{}, core.Invalid("This decision was already undone.")
	}
	switch d.Kind {
	case "confirmed", "retired":
	default:
		return Decision{}, core.Invalid("Only an auto-confirm or an auto-retire can be undone.")
	}
	if d.EntryID == nil {
		return Decision{}, core.Invalid("The entry is gone.")
	}
	var entry *Entry
	var action, note string
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		r, err := q.GetMemory(ctx, *d.EntryID)
		if errors.Is(err, pgx.ErrNoRows) {
			return core.Invalid("The entry is gone; the decision is left as it is.")
		}
		if err != nil {
			return err
		}
		var row dbq.MemoryEntry
		if d.Kind == "confirmed" {
			if r.Status != "confirmed" || !r.Auto {
				return core.Invalid("This entry is no longer an auto-confirmed one; the decision is left as it is.")
			}
			action, note = "memory.decision.undo.confirm", "Auto-confirm undone: back to review."
			row, err = q.SetMemoryReview(ctx, dbq.SetMemoryReviewParams{ID: r.ID, Status: "proposed", Auto: false, ReviewNote: "auto-confirm undone"})
		} else {
			if r.Status != "expired" {
				return core.Invalid("This entry isn't retired any more; the decision is left as it is.")
			}
			action, note = "memory.decision.undo.retire", "Auto-retire undone: restored."
			expires := time.Now().Add(s.expiry)
			row, err = q.SetMemoryReview(ctx, dbq.SetMemoryReviewParams{
				ID: r.ID, Status: "confirmed", Auto: false, ReviewedBy: &reviewer.ID,
				ReviewedByName: reviewer.DisplayName, ExpiresAt: &expires,
			})
		}
		if err != nil {
			return err
		}
		if err := q.MarkMemoryDecisionUndone(ctx, id); err != nil {
			return err
		}
		e := entryFrom(row, &reviewer)
		entry = &e
		return core.WriteAudit(ctx, q, core.UserActor(reviewer), action, id.String(), map[string]any{
			"entry_id": r.ID.String(), "kind": d.Kind,
		})
	})
	if err != nil {
		return Decision{}, err
	}
	undone := time.Now()
	return Decision{
		ID: d.ID, EntryID: d.EntryID, Kind: d.Kind, Summary: fmt.Sprintf("%s %s", d.Kind, note), Evidence: d.Evidence,
		ByName: d.ByName, CreatedAt: d.CreatedAt, Undone: true, UndoneAt: &undone, Entry: entry,
	}, nil
}
