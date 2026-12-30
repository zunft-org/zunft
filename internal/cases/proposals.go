package cases

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"zunft/internal/core"
	"zunft/internal/db/dbq"
	"zunft/internal/enum"
	"zunft/internal/runs"
)

// A run's proposal about its case. Agents only propose; a person decides (D5). A proposal says
// the case is not needed (stop) or that its plan must change because the work found a repository
// it doesn't cover (rescope, D148). Accepting closes the case with the agent's reason, or starts
// the Architect on a revision of the plan; rejecting is remembered, and the case's runs are told
// of it so they don't propose the same again.
type Proposal struct {
	ID        uuid.UUID               `json:"id"`
	CaseID    uuid.UUID               `json:"caseId"`
	RunID     uuid.UUID               `json:"runId"`
	Role      string                  `json:"role"`
	Action    enum.CaseProposalAction `json:"action" enum:"stop,rescope" doc:"What the proposal asks"`
	Reason    string                  `json:"reason" doc:"Why, for the engineer who decides"`
	Status    enum.CaseProposalStatus `json:"status" enum:"proposed,accepted,rejected"`
	DecidedBy string                  `json:"decidedBy,omitempty" doc:"Who decided it, when it did"`
	DecidedAt *time.Time              `json:"decidedAt,omitempty"`
	Decision  string                  `json:"decision,omitempty" doc:"A person's note on keeping the case going"`
	CreatedAt time.Time               `json:"createdAt"`
}

// ProposeInput is what a run proposes, as the propose_case tool hands it over.
type ProposeInput struct {
	Action string `json:"action" jsonschema:"What to ask: stop — the case isn't needed and nothing should work on it any more; rescope — the case's plan doesn't fit the work, and an Architect should revise it."`
	Reason string `json:"reason" jsonschema:"Why, for the engineer who decides: at most 800 characters."`
}

const maxProposalReason = 800

// Propose files a run's proposal about its case: not a submit, the tool it is called with does not
// end the run. One open proposal per case; proposing again waits until a person decided the first.
func (s *Service) Propose(ctx context.Context, run runs.Run, in ProposeInput) (Proposal, error) {
	reason := strings.TrimSpace(in.Reason)
	if in.Action != string(enum.CaseProposalStop) && in.Action != string(enum.CaseProposalRescope) {
		return Proposal{}, core.Invalid("A proposal asks to stop the case or to change its plan. Say why in the reason.")
	}
	if len(reason) < 1 || len(reason) > maxProposalReason {
		return Proposal{}, core.Invalid(fmt.Sprintf("The reason must be at most %d characters.", maxProposalReason))
	}
	caseID, err := s.caseIDOfRun(ctx, run)
	if err != nil {
		return Proposal{}, err
	}
	if caseID == nil {
		return Proposal{}, core.Invalid("This run belongs to no open case, so it has nothing a proposal could be about.")
	}
	var out Proposal
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockCase(ctx, *caseID); err != nil {
			return err
		}
		if c, err := q.GetCase(ctx, *caseID); err != nil {
			return err
		} else if c.Status == enum.CaseClosed {
			return core.Invalid("The case is closed.")
		}
		if open, err := q.OpenProposalsForCase(ctx, *caseID); err != nil {
			return err
		} else if len(open) > 0 {
			return core.Invalid("The case already has a proposal that waits for a person. Its runs are told of the decision, and nothing proposes twice.")
		}
		r, err := q.InsertCaseProposal(ctx, dbq.InsertCaseProposalParams{
			CaseID: *caseID, RunID: run.ID, Role: run.Role, Action: enum.CaseProposalAction(in.Action), Reason: reason,
		})
		if err != nil {
			return err
		}
		out = proposalFrom(r)
		return core.WriteAudit(ctx, q, run.Actor(), "case.propose", r.ID.String(), map[string]any{"case": caseID.String(), "action": r.Action})
	})
	if err != nil {
		return Proposal{}, err
	}
	return out, nil
}

// DecideProposal is where a person answers a run's proposal. For "stop", accepting closes the
// case with the agent's reason; for "rescope", accepting asks the Architect to revise the plan
// the work belongs to (D148). Rejecting keeps the case going and records a note its runs are
// told of.
func (s *Service) DecideProposal(ctx context.Context, by core.User, id uuid.UUID, accept bool, note string) (Case, error) {
	note = strings.TrimSpace(note)
	if !accept && len(note) > 1000 {
		return Case{}, core.Invalid("The note must be at most 1000 characters.")
	}
	p, err := s.q.GetCaseProposal(ctx, id)
	if err != nil {
		return Case{}, core.NotFound(err)
	}
	if p.Status != enum.CaseProposalProposed {
		return Case{}, core.Invalid("The proposal was decided already.")
	}
	if !accept {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			if _, err := q.RejectCaseProposal(ctx, dbq.RejectCaseProposalParams{ID: id, DecidedBy: &by.ID, Decision: note}); err != nil {
				return err
			}
			return core.WriteAudit(ctx, q, core.UserActor(by), "case.proposal.reject", id.String(), map[string]any{"case": p.CaseID.String(), "action": p.Action, "decision": note})
		})
		if err != nil {
			return Case{}, err
		}
		return s.Get(ctx, p.CaseID)
	}
	if p.Action == enum.CaseProposalRescope {
		return s.acceptRescope(ctx, by, p)
	}
	return s.acceptStop(ctx, by, id, p)
}

// acceptStop answers a proposal to stop the case: accepting closes it with the agent's reason.
// The same transaction closes the case and marks the proposal accepted, so the two never
// disagree. When the case closed meanwhile, the proposal is accepted without it: the person
// agreed, and nothing should keep asking.
func (s *Service) acceptStop(ctx context.Context, by core.User, id uuid.UUID, p dbq.CaseProposal) (Case, error) {
	if c, err := s.q.GetCase(ctx, p.CaseID); err != nil {
		return Case{}, err
	} else if c.Status == enum.CaseClosed {
		if _, err := s.q.AcceptCaseProposal(ctx, dbq.AcceptCaseProposalParams{ID: id, DecidedBy: &by.ID}); err != nil {
			return Case{}, err
		}
		return s.Get(ctx, p.CaseID)
	}
	if _, err := s.close(ctx, by, p.CaseID, p.Reason, func(ctx context.Context, tx pgx.Tx, q *dbq.Queries) error {
		if _, err := q.AcceptCaseProposal(ctx, dbq.AcceptCaseProposalParams{ID: id, DecidedBy: &by.ID}); err != nil {
			return err
		}
		return core.WriteAudit(ctx, q, core.UserActor(by), "case.proposal.accept", id.String(), map[string]any{"case": p.CaseID.String()})
	}); err != nil {
		return Case{}, err
	}
	return s.Get(ctx, p.CaseID)
}

// acceptRescope answers a proposal to change the plan (D148): the Architect revises the plan the
// proposal's run works under. Accepting the proposal and starting the revision are one
// transaction: a "change the plan" that is decided is seen through.
func (s *Service) acceptRescope(ctx context.Context, by core.User, p dbq.CaseProposal) (Case, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if c, err := q.GetCase(ctx, p.CaseID); err != nil {
			return err
		} else if c.Status == enum.CaseClosed {
			return core.Invalid("The case is closed.")
		}
		old, err := s.designToRevise(ctx, q, p)
		if err != nil {
			return err
		}
		var runID *uuid.UUID
		if r, err := s.q.GetRun(ctx, p.RunID); err == nil && r.WorkItemID != nil {
			runID = r.WorkItemID
		}
		ask := fmt.Sprintf("Revise the case's plan as this says — the case is carrying it out now, and approving your revision takes over from it:\n\n%s", p.Reason)
		d, err := q.InsertDesign(ctx, dbq.InsertDesignParams{
			CaseID: old.CaseID, RepoID: old.RepoID, Title: old.Title, Ask: ask, FindingID: old.FindingID, CreatedBy: &by.ID, Revises: &old.ID,
		})
		if err != nil {
			return err
		}
		if _, err := q.AcceptCaseProposal(ctx, dbq.AcceptCaseProposalParams{ID: p.ID, DecidedBy: &by.ID}); err != nil {
			return err
		}
		if err := core.WriteAudit(ctx, q, core.UserActor(by), "design.create", d.ID.String(), map[string]any{
			"case": d.CaseID.String(), "revises": old.ID.String(), "proposal": p.ID.String(), "fromRun": runID,
		}); err != nil {
			return err
		}
		if _, err := s.architect.StartRevisionDesign(ctx, tx, q, &by.ID, core.UserActor(by), d); err != nil {
			return err
		}
		return core.WriteAudit(ctx, q, core.UserActor(by), "case.proposal.accept", p.ID.String(), map[string]any{
			"case": p.CaseID.String(), "action": p.Action, "revises": old.ID.String(),
		})
	})
	if err != nil {
		return Case{}, err
	}
	return s.Get(ctx, p.CaseID)
}

// designToRevise is the plan a rescope proposal's run asks to change: the design its ticket came
// from (work_items.design_id, D148), or the case's newest approved design for a ticket that
// predates the link.
func (s *Service) designToRevise(ctx context.Context, q *dbq.Queries, p dbq.CaseProposal) (dbq.Design, error) {
	r, err := s.q.GetRun(ctx, p.RunID)
	if err != nil {
		return dbq.Design{}, err
	}
	wiID := r.WorkItemID
	if wiID == nil && r.ChangeSetID != nil {
		if cs, err := q.GetChangeSet(ctx, *r.ChangeSetID); err == nil {
			wiID = &cs.WorkItemID
		}
	}
	if wiID != nil {
		if wi, err := q.GetWorkItem(ctx, *wiID); err == nil && wi.DesignID != nil {
			if d, err := q.GetDesign(ctx, *wi.DesignID); err == nil {
				return d, nil
			}
		}
	}
	ds, err := q.DesignsForCase(ctx, p.CaseID)
	if err != nil {
		return dbq.Design{}, err
	}
	for _, d := range ds {
		if d.Status == enum.DesignApproved {
			return d, nil
		}
	}
	return dbq.Design{}, core.Invalid("There is no plan to revise: the case has no design it is carrying out.")
}

// caseIDOfRun is the case a run belongs to: through its work item or the change set QA reviews, a
// design it drafts, or the check of a finding it makes. nil, nil: it belongs to no case.
func (s *Service) caseIDOfRun(ctx context.Context, run runs.Run) (*uuid.UUID, error) {
	wiID := run.WorkItemID
	if wiID == nil && run.ChangeSetID != nil {
		cs, err := s.q.GetChangeSet(ctx, *run.ChangeSetID)
		if err != nil {
			return nil, err
		}
		wiID = &cs.WorkItemID
	}
	if wiID != nil {
		wi, err := s.q.GetWorkItem(ctx, *wiID)
		if err != nil {
			return nil, err
		}
		if wi.CaseID != uuid.Nil {
			return &wi.CaseID, nil
		}
	}
	if run.DesignID != nil {
		d, err := s.q.GetDesign(ctx, *run.DesignID)
		if err != nil {
			return nil, err
		}
		return &d.CaseID, nil
	}
	if run.FindingCheckID != nil {
		fc, err := s.q.GetFindingCheck(ctx, *run.FindingCheckID)
		if err != nil {
			return nil, err
		}
		return &fc.CaseID, nil
	}
	return nil, nil
}

func proposalFrom(r dbq.CaseProposal) Proposal {
	p := Proposal{
		ID: r.ID, CaseID: r.CaseID, RunID: r.RunID, Role: r.Role,
		Action: r.Action, Reason: r.Reason,
		Status: r.Status, DecidedAt: r.DecidedAt, Decision: r.Decision, CreatedAt: r.CreatedAt,
	}
	return p
}
