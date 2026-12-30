package architect

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"zunft/internal/core"
	"zunft/internal/db/dbq"
	"zunft/internal/engineer"
	"zunft/internal/enum"
	"zunft/internal/modeljson"
	"zunft/internal/runs"
	"zunft/internal/sandbox"
	"zunft/internal/xtext"
)

// The Architect in plan mode (D103, D112): for a case, it proposes a design: up to three options
// with a recommendation, the risks, and one ticket for each repository that changes. Each claim
// about the code carries a file, line and quote that Zunft checks after the run. A design whose
// every quote was found starts at once: its tickets join the case and the Engineer begins. One
// with a quote Zunft didn't find waits for an engineer, who approves it or asks for changes.

const (
	maxDesignOptions  = 3
	maxDesignTickets  = 6
	maxOptionEvidence = 6
	// What a person sees of the design's texts without unfolding them in the UI (D121). A
	// ticket's description stays long: it is the Engineer's brief.
	maxDesignSummary  = 500
	maxOptionApproach = 500
	// planTries is how many runs the Architect gets to plan a case before the Engineer starts
	// from the task as written.
	planTries = 2
	// maxCasePlans is how many designs a case may have: its plan and the follow-ups for what
	// another repository needed. Beyond that a need is left to people, so that two repositories
	// can't send each other work forever.
	maxCasePlans = 4
)

// planActor is Zunft as the one who starts a plan's tickets, tries a failed plan again, or
// skips it.
var planActor = core.Actor{Kind: "system", ID: "plan", Name: "Zunft"}

// Service holds the designs (D103): what an engineer asks the Architect for, what its runs
// submit, and the decisions on them.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	runs *runs.Service
	// engineer makes the tickets of an approved design and starts the Engineer on them.
	engineer *engineer.Service
	// propose files a case's proposal when a follow-up can't be planned because the repository
	// isn't known: the cases service provides it. Finding the plan wrong is a person's decision,
	// not a note in the change's summary.
	propose func(ctx context.Context, tx pgx.Tx, q *dbq.Queries, f engineer.FollowUp) error
	// proposeRescope files a case's proposal to change its plan: a need in a repository the
	// executed plan doesn't cover, so the plan itself must be revised (D148).
	proposeRescope func(ctx context.Context, tx pgx.Tx, q *dbq.Queries, f engineer.FollowUp) error
}

// WithProposer sets how a need in a repository Zunft doesn't know becomes a case's proposal: the
// cases service files it, in the submit's transaction, and planFollowUp then reports Proposed.
func (s *Service) WithProposer(f func(ctx context.Context, tx pgx.Tx, q *dbq.Queries, fu engineer.FollowUp) error) {
	s.propose = f
}

// WithRescopeProposer sets how a need in a repository the case's executed plan doesn't cover
// becomes a proposal to change the plan (D148): the cases service files it, in the submit's
// transaction.
func (s *Service) WithRescopeProposer(f func(ctx context.Context, tx pgx.Tx, q *dbq.Queries, fu engineer.FollowUp) error) {
	s.proposeRescope = f
}

// Config is the Architect's settings (D103).
type Config struct {
	// Timeout is a run's working time.
	Timeout time.Duration
}

// New makes the service and registers the Architect's kind of run.
func New(pool *pgxpool.Pool, rs *runs.Service, cfg Config, eng *engineer.Service) *Service {
	s := &Service{pool: pool, q: dbq.New(pool), runs: rs, engineer: eng}
	rs.Handle(runs.KindDesign, runs.Work{Brief: s.briefDesign, Time: cfg.Timeout})
	eng.PlanWith(s.planFollowUp)
	return s
}

// Design is a case's design with its versions, newest first.
type Design struct {
	ID        uuid.UUID         `json:"id"`
	CaseID    uuid.UUID         `json:"caseId"`
	Repo      runs.Repo         `json:"repo"`
	Title     string            `json:"title"`
	Ask       string            `json:"ask"`
	FindingID *uuid.UUID        `json:"findingId"`
	Status    enum.DesignStatus `json:"status" enum:"drafting,proposed,approved,failed,skipped" doc:"drafting: the Architect works on it; proposed: it waits for an engineer; skipped: the Architect produced none, and the Engineer works from the task as written"`
	CreatedBy string            `json:"createdBy"`
	CreatedAt time.Time         `json:"createdAt"`
	DecidedBy string            `json:"decidedBy"`
	DecidedAt *time.Time        `json:"decidedAt"`
	// Chosen is the option that was approved, from 0: by an engineer (DecidedBy), or by Zunft
	// when every quote was found.
	Chosen    *int            `json:"chosen"`
	LatestRun *runs.Run       `json:"latestRun"`
	Versions  []DesignVersion `json:"versions"`
	// Revises is the case's earlier plan this design revises (D148): approving it reconciles the
	// case, cancelling the old plan's unfinished tickets. A revision waits for a person; Zunft
	// doesn't start it on its own.
	Revises *uuid.UUID `json:"revises,omitempty" doc:"The design this one revises: the case's plan was revised (D148)"`
	// Reconcile is what approving the design did to the plan it revises, once it was approved
	// (D148): how many of the old plan's tickets it cancelled, and how many the new plan started
	// (the old plan's other repositories kept their shipped work).
	Reconcile *Reconcile `json:"reconcile,omitempty" doc:"What approving a revised plan did to the old plan's tickets"`
}

// Reconcile is what approving a revised plan (D148) did to the case: the old plan's tickets that
// hadn't shipped were cancelled, and the new plan's tickets started (in the repositories the old
// plan hadn't shipped, that is; the others keep their merged change and get no ticket).
type Reconcile struct {
	Cancelled int `json:"cancelled" doc:"How many of the old plan's tickets were cancelled"`
	Started   int `json:"started" doc:"How many of the new plan's tickets started"`
}

// DesignVersion is one run's proposal.
type DesignVersion struct {
	ID          uuid.UUID      `json:"id"`
	RunID       uuid.UUID      `json:"runId"`
	Version     int            `json:"version"`
	Summary     string         `json:"summary"`
	Options     []DesignOption `json:"options"`
	Recommended int            `json:"recommended"`
	Risks       []string       `json:"risks"`
	Tickets     []DesignTicket `json:"tickets"`
	// Checked: Zunft looked for each quote in its file.
	Checked    bool       `json:"checked"`
	CreatedAt  time.Time  `json:"createdAt"`
	Feedback   string     `json:"feedback" doc:"What an engineer asked to change in this version"`
	FeedbackBy string     `json:"feedbackBy"`
	FeedbackAt *time.Time `json:"feedbackAt"`
}

type DesignOption struct {
	Title    string           `json:"title" jsonschema:"a few words, e.g. Verify signatures in billing-api"`
	Approach string           `json:"approach" jsonschema:"what changes where, in a few sentences: at most 500 characters"`
	Pros     []string         `json:"pros,omitempty" jsonschema:"at most 5"`
	Cons     []string         `json:"cons,omitempty" jsonschema:"at most 5"`
	Evidence []DesignEvidence `json:"evidence" jsonschema:"1 to 6 places in the code the option rests on"`
}

// DesignEvidence is a place in the code a claim rests on. Zunft looks for the quote near the line and
// keeps the line it found it on, or marks it not found.
type DesignEvidence struct {
	Repo  string `json:"repo" jsonschema:"the repository, by its name"`
	Path  string `json:"path" jsonschema:"file path in that repository"`
	Line  int    `json:"line" jsonschema:"the line number, from 1"`
	Quote string `json:"quote" jsonschema:"the text on that line, copied exactly"`
	Note  string `json:"note,omitempty" jsonschema:"what it shows, in a few words"`
	// Found and Excerpt are Zunft's: whether the quote is in the file, and the line it's on.
	Found   *bool  `json:"found,omitempty" jsonschema:"leave out: Zunft sets it"`
	Excerpt string `json:"excerpt,omitempty" jsonschema:"leave out: Zunft sets it"`
}

type DesignTicket struct {
	Title       string   `json:"title" jsonschema:"what the ticket does, at most 200 characters"`
	Repo        string   `json:"repo" jsonschema:"the repository the Engineer works in, by its name"`
	Description string   `json:"description" jsonschema:"what to change, for the Engineer"`
	Done        []string `json:"done" jsonschema:"1 to 6 things that are true when it's done"`
	// DependsOn is the number, counted from 1, of an earlier ticket whose change this ticket
	// builds on: the Engineer starts on it only once that change is checked, and reads that
	// repository at the change's head. 0 (the default) starts with the others (D144).
	DependsOn int `json:"dependsOn,omitempty" jsonschema:"the number, counted from 1, of the earlier ticket this one builds on; leave it out (0) for one that can start with the others"`
}

// DesignInput is the submit_design tool's input.
type DesignInput struct {
	Summary     string         `json:"summary" jsonschema:"the problem and your recommendation, in a few sentences: at most 500 characters"`
	Options     []DesignOption `json:"options" jsonschema:"1 to 3 options"`
	Recommended int            `json:"recommended" jsonschema:"the option you recommend, counted from 0"`
	Risks       []string       `json:"risks,omitempty" jsonschema:"at most 6"`
	Tickets     []DesignTicket `json:"tickets" jsonschema:"the tickets for the recommended option: one for each repository that changes, in the order to do them"`
}

// DesignCreate is a person's ask for a design.
type DesignCreate struct {
	RepoID      uuid.UUID
	Title       string
	Description string
	Finding     *uuid.UUID
	Case        *uuid.UUID
}

// CreateDesign opens a case (or joins one) for what a person asks and starts the Architect on
// it.
func (s *Service) CreateDesign(ctx context.Context, by core.User, in DesignCreate) (Design, error) {
	in.Title, in.Description = strings.TrimSpace(in.Title), strings.TrimSpace(in.Description)
	switch {
	case in.Title == "" || len(in.Title) > 200:
		return Design{}, core.Invalid("Title must be 1 to 200 characters.")
	case len(in.Description) > 20000:
		return Design{}, core.Invalid("Description must be at most 20,000 characters.")
	}
	repo, err := s.runs.Repo(ctx, in.RepoID)
	if err != nil {
		return Design{}, err
	}
	var id uuid.UUID
	err = dbq.InTx(ctx, s.pool, func(tx pgx.Tx, q *dbq.Queries) error {
		caseID, err := s.engineer.CaseFor(ctx, q, by, engineer.WorkItemInput{Title: in.Title, Finding: in.Finding, Case: in.Case})
		if err != nil {
			return err
		}
		d, err := q.InsertDesign(ctx, dbq.InsertDesignParams{
			CaseID: caseID, RepoID: repo.ID, Title: in.Title, Ask: in.Description, FindingID: in.Finding, CreatedBy: &by.ID,
		})
		if err != nil {
			return err
		}
		id = d.ID
		if err := core.WriteAudit(ctx, q, core.UserActor(by), "design.create", d.ID.String(), map[string]any{"repo": repo.Name, "case": caseID.String()}); err != nil {
			return err
		}
		if in.Finding != nil {
			if _, err := q.AcknowledgeNewFinding(ctx, dbq.AcknowledgeNewFindingParams{ID: *in.Finding, DecidedBy: &by.ID}); err != nil {
				return err
			}
		}
		_, err = s.startArchitect(ctx, tx, q, &by.ID, core.UserActor(by), d)
		return err
	})
	if err != nil {
		return Design{}, err
	}
	return s.Design(ctx, id)
}

// planFollowUp plans what a ticket needs in another repository (D112): a design of its own in
// the ticket's case, for that repository alone, owned by whoever owns the ticket. It plans
// nothing where the case has work in that repository already (the plan's other task, most
// likely), where Zunft doesn't know the repository, where the Architect doesn't run, or once the
// case has its share of plans (revisions of a plan don't count: D148). A repository Zunft
// doesn't know becomes a proposal to stop the case (D147): the plan can't cover what the change
// needs, so a person decides whether the case should go on at all instead of finding out from
// the change's summary. A repository a plan the case is carrying out doesn't cover becomes a
// proposal to change the plan (D148): the plan itself is wrong, and revising it cancels started
// work, so a person decides whether to ask the Architect for it. Without an executed plan the
// need stays a follow-up, as before.
func (s *Service) planFollowUp(ctx context.Context, tx pgx.Tx, q *dbq.Queries, f engineer.FollowUp) (engineer.Planned, error) {
	if !s.Plans() {
		return engineer.Left, nil
	}
	repo, err := q.GetRepoByName(ctx, f.Repo)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && repo.ArchivedAt != nil) {
		if s.propose == nil || f.Run.ID == uuid.Nil {
			return engineer.Left, nil
		}
		if err := s.propose(ctx, tx, q, f); err != nil {
			return engineer.Left, err
		}
		return engineer.Proposed, nil
	}
	if err != nil {
		return engineer.Left, err
	}
	if covered, err := q.CaseCoversRepo(ctx, dbq.CaseCoversRepoParams{CaseID: f.Ticket.CaseID, RepoID: repo.ID}); err != nil || covered {
		return engineer.Covered, err
	}
	// The case is carrying out its plan: adding a repository it didn't cover means the plan
	// doesn't fit the work. That is a person's decision, not a plan made on the side.
	if executing, err := q.CaseHasApprovedPlan(ctx, f.Ticket.CaseID); err != nil {
		return engineer.Left, err
	} else if executing {
		if s.proposeRescope == nil || f.Run.ID == uuid.Nil {
			return engineer.Left, nil
		}
		if err := s.proposeRescope(ctx, tx, q, f); err != nil {
			return engineer.Left, err
		}
		return engineer.Proposed, nil
	}
	if n, err := q.CountCasePlans(ctx, f.Ticket.CaseID); err != nil || n >= maxCasePlans {
		return engineer.Left, err
	}
	from, err := q.GetRepo(ctx, f.Ticket.RepoID)
	if err != nil {
		return engineer.Left, err
	}
	title := "Follow-up in " + repo.Name + ": " + f.Ticket.Title
	if r := []rune(title); len(r) > 200 {
		title = string(r[:199]) + "…"
	}
	ask := fmt.Sprintf("The task \"%s\" in %s needs a change in %s for its own change to work:\n\n%s\n\nPlan that change in %s. The task's own change in %s is made already and isn't part of this plan.",
		f.Ticket.Title, from.Name, repo.Name, f.Change, repo.Name, from.Name)
	d, err := q.InsertDesign(ctx, dbq.InsertDesignParams{
		CaseID: f.Ticket.CaseID, RepoID: repo.ID, Title: title, Ask: ask, FindingID: f.Ticket.FindingID, CreatedBy: f.Ticket.CreatedBy, FollowUpOf: &f.Ticket.ID,
	})
	if err != nil {
		return engineer.Left, err
	}
	if err := core.WriteAudit(ctx, q, planActor, "design.create", d.ID.String(), map[string]any{
		"repo": repo.Name, "case": f.Ticket.CaseID.String(), "followUpOf": f.Ticket.ID.String(),
	}); err != nil {
		return engineer.Left, err
	}
	if _, err := s.startArchitect(ctx, tx, q, f.Ticket.CreatedBy, planActor, d); err != nil {
		return engineer.Left, err
	}
	return engineer.Taken, nil
}

// DesignsForCase lists a case's designs, newest first: its plan, and the follow-ups for what
// another repository needed.
func (s *Service) DesignsForCase(ctx context.Context, caseID uuid.UUID) ([]Design, error) {
	rows, err := s.q.DesignsForCase(ctx, caseID)
	if err != nil {
		return nil, err
	}
	out := make([]Design, 0, len(rows))
	for _, r := range rows {
		d, err := s.designFrom(ctx, r)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// Plans reports whether the Architect plans cases in this deployment: its runs may start.
func (s *Service) Plans() bool { return s.runs.RoleOn(runs.RoleArchitect) }

// PlanFix starts an automatic fix of a finding (D95) with the Architect's plan, like every case
// that implements something (D112): the fix is a case of its own, and its design is nobody's. It
// starts nothing when fixes run already or the finding is taken by now, and reports whether it
// started one.
func (s *Service) PlanFix(ctx context.Context, c engineer.FixCandidate, parallel int) (bool, error) {
	if !s.Plans() {
		return false, nil
	}
	started := false
	err := dbq.InTx(ctx, s.pool, func(tx pgx.Tx, q *dbq.Queries) error {
		kase, repo, err := s.engineer.OpenFix(ctx, q, c, parallel)
		if err != nil || kase == nil {
			return err
		}
		title, text := engineer.FixTask(c)
		d, err := q.InsertDesign(ctx, dbq.InsertDesignParams{CaseID: kase.ID, RepoID: repo.ID, Title: title, Ask: text, FindingID: &c.Finding})
		if err != nil {
			return err
		}
		if err := core.WriteAudit(ctx, q, engineer.FixActor, "design.create", d.ID.String(), map[string]any{"repo": repo.Name, "case": kase.ID.String(), "finding": c.Finding}); err != nil {
			return err
		}
		if _, err := s.startArchitect(ctx, tx, q, nil, engineer.FixActor, d); err != nil {
			return err
		}
		started = true
		return nil
	})
	return started, err
}

func (s *Service) startArchitect(ctx context.Context, tx pgx.Tx, q *dbq.Queries, by *uuid.UUID, actor core.Actor, d dbq.Design) (runs.Run, error) {
	if !s.runs.RoleOn(runs.RoleArchitect) {
		return runs.Run{}, s.runs.OffErr(runs.RoleArchitect)
	}
	r, err := s.runs.QueueTracked(ctx, tx, q, actor, runs.NewRun{Kind: runs.KindDesign, Repo: d.RepoID, By: by, Design: &d.ID},
		map[string]any{"role": runs.RoleArchitect, "design": d.ID.String()})
	if err != nil {
		return runs.Run{}, err
	}
	if err := q.SetDesignStatus(ctx, dbq.SetDesignStatusParams{ID: d.ID, Status: enum.DesignDrafting}); err != nil {
		return runs.Run{}, err
	}
	return r, nil
}

// Design returns a design with its versions.
func (s *Service) Design(ctx context.Context, id uuid.UUID) (Design, error) {
	d, err := s.q.GetDesign(ctx, id)
	if err != nil {
		return Design{}, core.NotFound(err)
	}
	return s.designFrom(ctx, d)
}

func (s *Service) designFrom(ctx context.Context, d dbq.Design) (Design, error) {
	repo, err := s.runs.Repo(ctx, d.RepoID)
	if err != nil {
		return Design{}, err
	}
	out := Design{
		ID: d.ID, CaseID: d.CaseID, Repo: repo, Title: d.Title, Ask: d.Ask, FindingID: d.FindingID, Status: d.Status,
		CreatedAt: d.CreatedAt, DecidedAt: d.DecidedAt, Versions: []DesignVersion{}, Revises: d.Revises,
	}
	if d.Chosen != nil {
		c := int(*d.Chosen)
		out.Chosen = &c
	}
	name := func(id *uuid.UUID) string {
		if id == nil {
			return ""
		}
		n, _ := s.q.UserDisplayName(ctx, *id)
		return n
	}
	out.CreatedBy, out.DecidedBy = name(d.CreatedBy), name(d.DecidedBy)
	rs, err := s.q.RunsForDesign(ctx, &d.ID)
	if err != nil {
		return out, err
	}
	if len(rs) > 0 {
		r := runs.RunFrom(rs[0])
		out.LatestRun = &r
	}
	vs, err := s.q.DesignVersions(ctx, d.ID)
	if err != nil {
		return out, err
	}
	for _, v := range vs {
		dv := designVersionFrom(v)
		dv.FeedbackBy = name(v.FeedbackBy)
		out.Versions = append(out.Versions, dv)
	}
	if d.Status == enum.DesignApproved && d.Revises != nil {
		// The plan is revised and the reconciling done (D148): what it did lives on the case's
		// tickets, and the new plan's, so the timeline can say it.
		old, err := s.q.WorkItemsForDesign(ctx, d.Revises)
		if err != nil {
			return out, err
		}
		cancelled := 0
		for _, t := range old {
			if t.CancelledAt != nil {
				cancelled++
			}
		}
		started, err := s.q.WorkItemsForDesign(ctx, &d.ID)
		if err != nil {
			return out, err
		}
		out.Reconcile = &Reconcile{Cancelled: cancelled, Started: len(started)}
	}
	return out, nil
}

func designVersionFrom(v dbq.DesignVersion) DesignVersion {
	out := DesignVersion{
		ID: v.ID, RunID: v.RunID, Version: int(v.Version), Summary: v.Summary, Recommended: int(v.Recommended),
		Checked: v.Checked, CreatedAt: v.CreatedAt, Feedback: v.Feedback, FeedbackAt: v.FeedbackAt,
		Options: []DesignOption{}, Risks: []string{}, Tickets: []DesignTicket{},
	}
	_ = json.Unmarshal(v.Options, &out.Options)
	_ = json.Unmarshal(v.Risks, &out.Risks)
	_ = json.Unmarshal(v.Tickets, &out.Tickets)
	return out
}

// Problems returns every problem with the input at once, so the agent can fix them in one go.
// repos are the repositories the design may name: the design's and the ones the run may read.
func (in *DesignInput) Problems(repos []string) []string {
	var p []string
	known := func(r string) bool {
		for _, k := range repos {
			if k == r {
				return true
			}
		}
		return false
	}
	in.Summary = strings.TrimSpace(in.Summary)
	if in.Summary == "" {
		p = append(p, "summary is missing")
	} else if long, ok := core.TooLong("summary", in.Summary, maxDesignSummary); ok {
		p = append(p, long)
	}
	if len(in.Options) < 1 || len(in.Options) > maxDesignOptions {
		p = append(p, fmt.Sprintf("give 1 to %d options", maxDesignOptions))
	}
	if in.Recommended < 0 || in.Recommended >= len(in.Options) {
		p = append(p, "recommended must be the index of one of your options, counted from 0")
	}
	for i := range in.Options {
		o := &in.Options[i]
		o.Title, o.Approach = strings.TrimSpace(o.Title), strings.TrimSpace(o.Approach)
		if o.Title == "" || len(o.Title) > 200 || o.Approach == "" {
			p = append(p, fmt.Sprintf("option %d needs a title (at most 200 characters) and an approach", i))
		} else if long, ok := core.TooLong(fmt.Sprintf("option %d's approach", i), o.Approach, maxOptionApproach); ok {
			p = append(p, long)
		}
		if len(o.Pros) > 5 || len(o.Cons) > 5 {
			p = append(p, fmt.Sprintf("option %d: at most 5 pros and 5 cons", i))
		}
		if len(o.Evidence) < 1 || len(o.Evidence) > maxOptionEvidence {
			p = append(p, fmt.Sprintf("option %d needs 1 to %d pieces of evidence: places in the code it rests on", i, maxOptionEvidence))
		}
		for j := range o.Evidence {
			e := &o.Evidence[j]
			e.Repo, e.Path, e.Quote, e.Note = strings.TrimSpace(e.Repo), strings.TrimSpace(e.Path), strings.TrimSpace(e.Quote), strings.TrimSpace(e.Note)
			e.Found, e.Excerpt = nil, ""
			switch {
			case !known(e.Repo):
				p = append(p, fmt.Sprintf("option %d, evidence %d: repo must be one of %s", i, j, strings.Join(repos, ", ")))
			case e.Path == "" || len(e.Path) > 300 || e.Line < 1:
				p = append(p, fmt.Sprintf("option %d, evidence %d needs a path and a line (1 or more)", i, j))
			case len(e.Quote) < 6 || len(e.Quote) > 300:
				p = append(p, fmt.Sprintf("option %d, evidence %d needs quote: the text on that line, copied exactly, 6 to 300 characters", i, j))
			}
		}
	}
	if len(in.Risks) > 6 {
		p = append(p, "at most 6 risks")
	}
	if len(in.Tickets) < 1 || len(in.Tickets) > maxDesignTickets {
		p = append(p, fmt.Sprintf("give 1 to %d tickets", maxDesignTickets))
	}
	first := map[string]int{}
	for i := range in.Tickets {
		t := &in.Tickets[i]
		t.Title, t.Repo, t.Description = strings.TrimSpace(t.Title), strings.TrimSpace(t.Repo), strings.TrimSpace(t.Description)
		if j, dup := first[t.Repo]; dup && t.Repo != "" {
			p = append(p, fmt.Sprintf("tickets %d and %d are both in %s: give one ticket per repository, with everything that changes there", j, i, t.Repo))
		} else {
			first[t.Repo] = i
		}
		switch {
		case t.Title == "" || len(t.Title) > 200:
			p = append(p, fmt.Sprintf("ticket %d needs a title of at most 200 characters", i))
		case !known(t.Repo):
			p = append(p, fmt.Sprintf("ticket %d: repo must be one of %s", i, strings.Join(repos, ", ")))
		case t.Description == "" || len(t.Description) > 8000:
			p = append(p, fmt.Sprintf("ticket %d needs a description of at most 8000 characters", i))
		case len(t.Done) < 1 || len(t.Done) > 6:
			p = append(p, fmt.Sprintf("ticket %d needs 1 to 6 things in done", i))
		case t.DependsOn < 0 || t.DependsOn > i:
			// Ticket number is i+1; it can build on tickets 1..i only, so its own change is an
			// earlier one's to make.
			p = append(p, fmt.Sprintf("ticket %d: dependsOn must be the number of an earlier ticket (1 to %d), or 0", i, i))
		}
	}
	return p
}

// SubmitDesign stores an Architect run's proposal; Zunft checks its evidence once the run ended.
func (s *Service) SubmitDesign(ctx context.Context, run runs.Run, in DesignInput) (DesignVersion, error) {
	if run.Kind() != runs.KindDesign || run.DesignID == nil {
		return DesignVersion{}, core.Forbidden("Only Architect runs submit designs.")
	}
	d, err := s.q.GetDesign(ctx, *run.DesignID)
	if err != nil {
		return DesignVersion{}, err
	}
	repo, err := s.runs.Repo(ctx, d.RepoID)
	if err != nil {
		return DesignVersion{}, err
	}
	reads, err := s.runs.RunReads(ctx, run.ID)
	if err != nil {
		return DesignVersion{}, err
	}
	names := []string{repo.Name}
	for _, r := range reads {
		names = append(names, r.Name)
	}
	// What Zunft can tell itself: a path into a related repository's checkout names it, and
	// evidence or a ticket without a repository is in the one the design is for.
	for i := range in.Options {
		for j := range in.Options[i].Evidence {
			e := &in.Options[i].Evidence[j]
			if r, rel := placeIn(e.Path); r != "" {
				e.Repo, e.Path = cmp.Or(e.Repo, r), rel
			} else {
				e.Path = rel
			}
			e.Repo = cmp.Or(strings.TrimSpace(e.Repo), repo.Name)
		}
	}
	for i := range in.Tickets {
		in.Tickets[i].Repo = cmp.Or(strings.TrimSpace(in.Tickets[i].Repo), repo.Name)
	}
	problems := in.Problems(names)
	// A follow-up plans what its repository needs, and nothing else: the change it follows is
	// made already (D112).
	if d.FollowUpOf != nil && (len(in.Tickets) != 1 || in.Tickets[0].Repo != repo.Name) {
		problems = append(problems, "this plan is for "+repo.Name+" alone: give one ticket, in "+repo.Name)
	}
	if len(problems) > 0 {
		return DesignVersion{}, core.Invalid("Fix these and submit again: " + strings.Join(problems, "; ") + ".")
	}
	if in.Risks == nil {
		in.Risks = []string{}
	}
	options, _ := json.Marshal(in.Options)
	risks, _ := json.Marshal(in.Risks)
	tickets, _ := json.Marshal(in.Tickets)
	var out DesignVersion
	err = s.runs.Submit(ctx, run, func(_ pgx.Tx, q *dbq.Queries) (runs.Submitted, error) {
		v, err := q.InsertDesignVersion(ctx, dbq.InsertDesignVersionParams{
			DesignID: d.ID, RunID: run.ID, Summary: in.Summary, Options: options, Recommended: int32(in.Recommended), Risks: risks, Tickets: tickets,
		})
		if err != nil {
			return runs.Submitted{}, err
		}
		out = designVersionFrom(v)
		return runs.Submitted{Action: "design.submit", Target: d.ID.String(), Data: map[string]any{"version": v.Version, "options": len(in.Options), "tickets": len(in.Tickets)}}, nil
	}, runs.KindDesign)
	return out, err
}

// DesignToCheck is an Architect run's proposal, for Zunft to look for its quotes, with the
// repositories it may name.
type DesignToCheck struct {
	Version DesignVersion
	Repos   map[string]runs.Repo
}

// DesignRunEnded is called once an Architect run ended: it returns the proposal to check, or nil
// when the run submitted none. Then the Architect gets one more try on its own; after a second
// run without a plan the Engineer starts from the task as written, and the design is skipped
// (D112). A run a person stopped, and a revision without a result, leave the design failed for a
// person to decide.
func (s *Service) DesignRunEnded(ctx context.Context, run runs.Run) (*DesignToCheck, error) {
	if run.Role != runs.RoleArchitect || run.DesignID == nil {
		return nil, nil
	}
	v, err := s.q.DesignVersionForRun(ctx, run.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, dbq.InTx(ctx, s.pool, func(tx pgx.Tx, q *dbq.Queries) error {
			d, err := q.LockDesign(ctx, *run.DesignID)
			if err != nil || d.Status != enum.DesignDrafting {
				return err
			}
			rs, err := q.RunsForDesign(ctx, &d.ID)
			if err != nil || (len(rs) > 0 && rs[0].ID != run.ID) {
				return err // a newer run works on it
			}
			vs, err := q.DesignVersions(ctx, d.ID)
			if err != nil {
				return err
			}
			fail := func() error {
				return q.SetDesignStatus(ctx, dbq.SetDesignStatusParams{ID: d.ID, Status: enum.DesignFailed})
			}
			switch {
			case run.Status == enum.RunCancelled || len(vs) > 0:
				return fail()
			case len(rs) < planTries && s.runs.RoleOn(runs.RoleArchitect):
				_, err := s.startArchitect(ctx, tx, q, d.CreatedBy, planActor, d)
				return err
			case !s.runs.RoleOn(runs.RoleEngineer):
				return fail()
			}
			return s.skip(ctx, tx, q, d)
		})
	}
	if err != nil {
		return nil, err
	}
	d, err := s.q.GetDesign(ctx, *run.DesignID)
	if err != nil {
		return nil, err
	}
	out := &DesignToCheck{Version: designVersionFrom(v), Repos: map[string]runs.Repo{}}
	repo, err := s.runs.Repo(ctx, d.RepoID)
	if err != nil {
		return nil, err
	}
	out.Repos[repo.Name] = repo
	reads, err := s.runs.RunReads(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range reads {
		if rr, err := s.runs.Repo(ctx, r.ID); err == nil {
			out.Repos[rr.Name] = rr
		}
	}
	return out, nil
}

// ProposeDesign stores what Zunft found of a proposal's quotes. A design whose every quote was
// found starts at once (D112): its tickets join the case and the Engineer begins. One with a
// quote Zunft didn't find waits for an engineer, and so does a version an engineer asked for.
func (s *Service) ProposeDesign(ctx context.Context, version uuid.UUID, options []DesignOption) error {
	b, _ := json.Marshal(options)
	return dbq.InTx(ctx, s.pool, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := q.CheckDesignVersion(ctx, dbq.CheckDesignVersionParams{ID: version, Options: b}); err != nil {
			return err
		}
		v, err := q.GetDesignVersionByID(ctx, version)
		if err != nil {
			return err
		}
		d, err := q.LockDesign(ctx, v.DesignID)
		if err != nil || d.Status != enum.DesignDrafting {
			return err
		}
		if err := q.SetDesignStatus(ctx, dbq.SetDesignStatusParams{ID: d.ID, Status: enum.DesignProposed}); err != nil {
			return err
		}
		vs, err := q.DesignVersions(ctx, d.ID)
		if err != nil || len(vs) == 0 || vs[0].ID != version {
			return err
		}
		asked := len(vs) > 1 && vs[1].Feedback != ""
		// A revision waits for a person: approving it cancels started work, so Zunft doesn't
		// start it on its own even when every quote was found (D148).
		if asked || d.Revises != nil || !grounded(options) || !s.runs.RoleOn(runs.RoleEngineer) {
			return nil
		}
		return s.start(ctx, tx, q, d, designVersionFrom(vs[0]), nil, d.CreatedBy, planActor)
	})
}

// grounded reports whether Zunft found every quote a design rests on.
func grounded(options []DesignOption) bool {
	n := 0
	for _, o := range options {
		for _, e := range o.Evidence {
			if e.Found == nil || !*e.Found {
				return false
			}
			n++
		}
	}
	return n > 0
}

// ApproveDesign approves the recommended option of the design's newest version, which its tickets
// are for: each joins the case, and the Engineer starts on it. Another option needs a revision
// that plans it.
func (s *Service) ApproveDesign(ctx context.Context, by core.User, id uuid.UUID, option int) (Design, error) {
	err := dbq.InTx(ctx, s.pool, func(tx pgx.Tx, q *dbq.Queries) error {
		d, err := q.LockDesign(ctx, id)
		if err != nil {
			return core.NotFound(err)
		}
		if d.Status != enum.DesignProposed {
			return core.Invalid("The design doesn't wait for a decision.")
		}
		vs, err := q.DesignVersions(ctx, d.ID)
		if err != nil || len(vs) == 0 {
			return errors.Join(err, errors.New("the design has no version"))
		}
		v := designVersionFrom(vs[0])
		if option < 0 || option >= len(v.Options) {
			return core.Invalid("Choose one of the design's options.")
		}
		if option != v.Recommended {
			return core.Invalid("The tasks are for the recommended option; to build another, ask the Architect to plan it.")
		}
		return s.start(ctx, tx, q, d, v, &by.ID, &by.ID, core.UserActor(by))
	})
	if err != nil {
		return Design{}, err
	}
	return s.Design(ctx, id)
}

// start approves a proposed design's recommended option and starts its tickets in the case.
// decidedBy is the engineer who approved it, nil when Zunft starts it because every quote was
// found; owner is whose tickets they are. A revision of the case's plan (d.Revises, D148)
// reconciles it first: the plan it revises' tickets that haven't shipped are cancelled, so the
// case never carries out two plans at once, and the repositories whose work shipped get no new
// ticket — the merged change already fulfils the plan there.
func (s *Service) start(ctx context.Context, tx pgx.Tx, q *dbq.Queries, d dbq.Design, v DesignVersion, decidedBy, owner *uuid.UUID, actor core.Actor) error {
	if _, err := q.ApproveDesign(ctx, dbq.ApproveDesignParams{ID: d.ID, DecidedBy: decidedBy, Chosen: ptr(int32(v.Recommended))}); err != nil {
		return err
	}
	cancelled := 0
	kept := map[string]bool{}
	if d.Revises != nil {
		var err error
		if cancelled, kept, err = s.reconcile(ctx, tx, q, actor, d); err != nil {
			return err
		}
	}
	audit := map[string]any{
		"version": v.Version, "option": v.Options[v.Recommended].Title, "tickets": len(v.Tickets), "automatic": decidedBy == nil,
	}
	if d.Revises != nil {
		audit["revised"], audit["cancelled"], audit["kept"] = true, cancelled, len(kept)
	}
	if err := core.WriteAudit(ctx, q, actor, "design.approve", d.ID.String(), audit); err != nil {
		return err
	}
	repos := map[string]uuid.UUID{}
	for _, r := range s.mustReads(ctx, v.RunID) {
		repos[r.Name] = r.ID
	}
	own, err := s.runs.Repo(ctx, d.RepoID)
	if err != nil {
		return err
	}
	repos[own.Name] = own.ID
	// The tickets are made first, in the design's order, so a ticket's dependsOn (D144) can
	// name the work item it waits for. One whose dependency's change is ready by then starts at
	// once; the rest wait for it in the worker's sweep: their change builds on an earlier one's,
	// which is still being made. Creating a ticket never starts a new run by itself. A ticket in
	// a repository whose work the old plan shipped is skipped: the merged change fulfils the
	// plan there, and nothing starts again.
	made := make([]*uuid.UUID, len(v.Tickets))
	for i, t := range v.Tickets {
		if kept[t.Repo] {
			continue
		}
		repoID, ok := repos[t.Repo]
		if !ok {
			repoID = own.ID
		}
		repo, err := s.runs.Repo(ctx, repoID)
		if err != nil {
			return err
		}
		wi, err := s.engineer.MakeTicket(ctx, tx, q, actor, dbq.InsertWorkItemParams{
			RepoID: repo.ID, Title: t.Title, Description: ticketText(d, v, v.Recommended, i), Base: repo.DefaultBranch,
			CreatedBy: owner, CaseID: d.CaseID, FindingID: d.FindingID, DesignID: &d.ID,
		}, map[string]any{"repo": repo.Name, "design": d.ID.String()}, false)
		if err != nil {
			return err
		}
		made[i] = &wi.ID
	}
	for i, t := range v.Tickets {
		if made[i] == nil {
			continue // the repository's work shipped with the old plan
		}
		if t.DependsOn > 0 {
			if dep := made[t.DependsOn-1]; dep != nil {
				if err := q.SetWorkItemDependsOn(ctx, dbq.SetWorkItemDependsOnParams{ID: *made[i], DependsOn: dep}); err != nil {
					return err
				}
				continue // its dependency's change isn't made yet; the sweep starts it when it is (D144)
			}
			// Its dependency is a repository the old plan shipped: that work is on the merged
			// change, so this ticket can start at once.
		}
		wi, err := q.GetWorkItem(ctx, *made[i])
		if err != nil {
			return err
		}
		if _, err := s.engineer.QueueEngineer(ctx, tx, q, owner, actor, wi); err != nil {
			return err
		}
	}
	return nil
}

// reconcile is what approving a revision of the case's plan does (D148), in the caller's
// transaction, which holds the case's lock: the plan it revises' tickets that haven't shipped
// are cancelled — together with the case's tickets that build on them — so the case is one plan
// again. A ticket ships when its change was merged or none was needed; its repository's work is
// then on the branch, and the new plan needs no ticket there. It returns how many tickets were
// cancelled, and the repositories whose shipped work the new plan keeps.
func (s *Service) reconcile(ctx context.Context, tx pgx.Tx, q *dbq.Queries, actor core.Actor, d dbq.Design) (int, map[string]bool, error) {
	old, err := q.GetDesign(ctx, *d.Revises)
	if err != nil {
		return 0, nil, err
	}
	if _, err := q.LockCase(ctx, d.CaseID); err != nil {
		return 0, nil, err
	}
	oldt, err := q.WorkItemsForDesign(ctx, &old.ID)
	if err != nil {
		return 0, nil, err
	}
	reason := "cancelled by the revised plan"

	// ships says whether the ticket's change is on the branch as done work: merged, or nothing
	// was needed (D111).
	ships := func(t dbq.WorkItem) bool {
		if cs, err := q.LatestChangeSetForWorkItem(ctx, t.ID); err == nil && (cs.MergedAt != nil || cs.Status == enum.ChangeSetEmpty) {
			return true
		}
		if prs, err := q.PullRequestsForWorkItem(ctx, &t.ID); err == nil {
			for _, pr := range prs {
				if pr.State == enum.PullMerged {
					return true
				}
			}
		}
		return false
	}

	kept := map[string]bool{}
	toCancel := map[uuid.UUID]struct{}{}
	for _, t := range oldt {
		if ships(t) {
			repo, err := s.runs.Repo(ctx, t.RepoID)
			if err != nil {
				return 0, nil, err
			}
			kept[repo.Name] = true
			continue
		}
		toCancel[t.ID] = struct{}{}
	}
	// The case's tickets under the old plan, wherever they came from, are under it with the old
	// plan's: a ticket that builds on one that is cancelled has nothing to build on (D144).
	if len(toCancel) > 0 {
		items, err := q.WorkItemsForCase(ctx, d.CaseID)
		if err != nil {
			return 0, nil, err
		}
		for {
			moved := false
			for _, t := range items {
				if t.DependsOn == nil {
					continue
				}
				if _, cancelled := toCancel[t.ID]; cancelled {
					continue
				}
				if _, depends := toCancel[*t.DependsOn]; !depends {
					continue
				}
				if ships(t) {
					continue
				}
				toCancel[t.ID] = struct{}{}
				moved = true
			}
			if !moved {
				break
			}
		}
	}
	for id := range toCancel {
		wi, err := q.GetWorkItem(ctx, id)
		if err != nil {
			return 0, nil, err
		}
		if err := s.engineer.CancelTask(ctx, tx, q, actor, wi, reason); err != nil {
			return 0, nil, err
		}
	}
	return len(toCancel), kept, nil
}

// ticket makes one of a design's tickets in its case and starts the Engineer on it. A ticket of
// a finding's design remembers the finding, as one made from it directly does (D95).
func (s *Service) ticket(ctx context.Context, tx pgx.Tx, q *dbq.Queries, d dbq.Design, repoID uuid.UUID, title, text string, owner *uuid.UUID, actor core.Actor) error {
	repo, err := s.runs.Repo(ctx, repoID)
	if err != nil {
		return err
	}
	_, err = s.engineer.MakeTicket(ctx, tx, q, actor, dbq.InsertWorkItemParams{
		RepoID: repo.ID, Title: title, Description: text, Base: repo.DefaultBranch, CreatedBy: owner, CaseID: d.CaseID, FindingID: d.FindingID, DesignID: &d.ID,
	}, map[string]any{"repo": repo.Name, "design": d.ID.String()}, true)
	return err
}

// skip gives up on a plan the Architect didn't produce: the Engineer starts from the task as
// it was asked, in the design's repository.
func (s *Service) skip(ctx context.Context, tx pgx.Tx, q *dbq.Queries, d dbq.Design) error {
	if err := q.SetDesignStatus(ctx, dbq.SetDesignStatusParams{ID: d.ID, Status: enum.DesignSkipped}); err != nil {
		return err
	}
	if err := core.WriteAudit(ctx, q, planActor, "design.skip", d.ID.String(), map[string]any{"tries": planTries}); err != nil {
		return err
	}
	return s.ticket(ctx, tx, q, d, d.RepoID, d.Title, d.Ask, d.CreatedBy, planActor)
}

func ptr[T any](v T) *T { return &v }

func (s *Service) mustReads(ctx context.Context, run uuid.UUID) []runs.ReadRepo {
	r, _ := s.runs.RunReads(ctx, run)
	return r
}

// ticketText is what the Engineer reads about a ticket from a design: the ticket, what makes it
// done, and the design around it.
func ticketText(d dbq.Design, v DesignVersion, option, i int) string {
	t, o := v.Tickets[i], v.Options[option]
	var b strings.Builder
	b.WriteString(t.Description)
	b.WriteString("\n\nDone when:\n")
	for _, c := range t.Done {
		fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(c))
	}
	fmt.Fprintf(&b, "\nThis task is %d of %d from the design \"%s\", option \"%s\": %s\n", i+1, len(v.Tickets), d.Title, o.Title, o.Approach)
	if t.DependsOn > 0 {
		dep := v.Tickets[t.DependsOn-1]
		fmt.Fprintf(&b, "\nIt starts once task %d (%s) is done, and that repository is checked out at task %d's change.\n", t.DependsOn, dep.Title, t.DependsOn)
	}
	if len(v.Tickets) > 1 {
		b.WriteString("\nThe design's tasks:\n")
		for j, x := range v.Tickets {
			fmt.Fprintf(&b, "%d. %s (%s)\n", j+1, x.Title, x.Repo)
		}
	}
	return strings.TrimSpace(b.String())
}

// ReviseDesign asks the Architect for a new version: what an engineer wants changed, or, after a
// failed run, simply again.
func (s *Service) ReviseDesign(ctx context.Context, by core.User, id uuid.UUID, feedback string) (Design, error) {
	feedback = strings.TrimSpace(feedback)
	if len(feedback) > 4000 {
		return Design{}, core.Invalid("Feedback must be at most 4000 characters.")
	}
	err := dbq.InTx(ctx, s.pool, func(tx pgx.Tx, q *dbq.Queries) error {
		d, err := q.LockDesign(ctx, id)
		if err != nil {
			return core.NotFound(err)
		}
		switch {
		case d.Status == enum.DesignFailed:
		case d.Status != enum.DesignProposed:
			return core.Invalid("Only a proposed design can be revised.")
		case feedback == "":
			return core.Invalid("Say what the Architect should change.")
		}
		if feedback != "" {
			vs, err := q.DesignVersions(ctx, d.ID)
			if err != nil {
				return err
			}
			if len(vs) > 0 {
				if err := q.SetDesignFeedback(ctx, dbq.SetDesignFeedbackParams{ID: vs[0].ID, Feedback: feedback, FeedbackBy: &by.ID}); err != nil {
					return err
				}
			}
		}
		if _, err := q.ReopenCase(ctx, d.CaseID); err != nil {
			return err
		}
		if err := core.WriteAudit(ctx, q, core.UserActor(by), "design.revise", d.ID.String(), map[string]any{"feedback": feedback}); err != nil {
			return err
		}
		_, err = s.startArchitect(ctx, tx, q, &by.ID, core.UserActor(by), d)
		return err
	})
	if err != nil {
		return Design{}, err
	}
	return s.Design(ctx, id)
}

// StartRevisionDesign starts the Architect on a revision of a case's plan (D148), in the
// caller's transaction: the design was made as a revision (its revises names the plan it
// replaces), and its run drafts the new plan. Approving it reconciles the case with what the
// old plan started.
func (s *Service) StartRevisionDesign(ctx context.Context, tx pgx.Tx, q *dbq.Queries, by *uuid.UUID, actor core.Actor, d dbq.Design) (runs.Run, error) {
	return s.startArchitect(ctx, tx, q, by, actor, d)
}

// ProposedDesigns lists the designs that wait for an engineer.
func (s *Service) CountProposedDesigns(ctx context.Context) (int, error) {
	n, err := s.q.CountProposedDesigns(ctx)
	return int(n), err
}

// briefDesign fills an Architect run's briefing: the ask, the finding it's for, and for a
// revision the last version with what an engineer asked to change.
func (s *Service) briefDesign(ctx context.Context, run runs.Run, repo runs.Repo, b *runs.Draft) error {
	d, err := s.q.GetDesign(ctx, *run.DesignID)
	if err != nil {
		return err
	}
	b.Title = d.Title
	b.Vars["Title"], b.Vars["Description"], b.Vars["DefaultBranch"] = d.Title, d.Ask, repo.DefaultBranch
	b.Vars["MaxOptions"], b.Vars["MaxTickets"] = fmt.Sprint(maxDesignOptions), fmt.Sprint(maxDesignTickets)
	if d.FollowUpOf != nil {
		b.Vars["FollowUp"] = "yes"
	}
	if d.Revises != nil {
		// A revision of the case's plan (D148): the Architect reads the plan it replaces, whose
		// tickets the case is still carrying out, next to the ask that says why it must change.
		if old, err := s.q.GetDesign(ctx, *d.Revises); err == nil {
			if olds, err := s.q.DesignVersions(ctx, old.ID); err == nil && len(olds) > 0 {
				b.Vars["Revised"] = designText(designVersionFrom(olds[0]))
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		b.Vars["Revision"] = "yes"
	}
	if d.FindingID != nil {
		f, err := s.q.GetFindingBrief(ctx, *d.FindingID)
		if err == nil {
			b.Vars["Finding"] = fmt.Sprintf("%s (%s, %s)\n\n%s\n\nHow to fix it, as the Auditor saw it: %s", f.Title, f.Severity, f.Domain, f.Explanation, f.Fix)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	vs, err := s.q.DesignVersions(ctx, d.ID)
	if err != nil {
		return err
	}
	if len(vs) > 0 {
		v := designVersionFrom(vs[0])
		b.Vars["Previous"] = designText(v)
		b.Vars["Feedback"] = v.Feedback
	}
	neighbours, err := s.runs.ReadsText(ctx, run.ID)
	if err != nil {
		return err
	}
	xtext.SetCommonBriefVars(b, b.Base, repo.DefaultBranch, neighbours)
	return nil
}

// designText is a version as the next run reads it.
func designText(v DesignVersion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Version %d: %s\n", v.Version, v.Summary)
	for i, o := range v.Options {
		rec := ""
		if i == v.Recommended {
			rec = " (recommended)"
		}
		fmt.Fprintf(&b, "\nOption %d%s: %s. %s\n", i, rec, o.Title, o.Approach)
		for _, e := range o.Evidence {
			mark := ""
			if e.Found != nil && !*e.Found {
				mark = " — Zunft didn't find this quote"
			}
			fmt.Fprintf(&b, "- %s %s:%d `%s`%s\n", e.Repo, e.Path, e.Line, e.Quote, mark)
		}
	}
	b.WriteString("\nTickets:\n")
	for i, t := range v.Tickets {
		fmt.Fprintf(&b, "%d. %s (%s)\n", i+1, t.Title, t.Repo)
	}
	return strings.TrimRight(b.String(), "\n")
}

// DesignRuns lists the Architect's runs on a design, newest first.
func (s *Service) DesignRuns(ctx context.Context, id uuid.UUID) ([]runs.Run, error) {
	rows, err := s.q.RunsForDesign(ctx, &id)
	out := make([]runs.Run, len(rows))
	for i, r := range rows {
		out[i] = runs.RunFrom(r)
	}
	return out, err
}

// RawDesignInput is submit_design's input as it arrives. Small models leave out fields Zunft can
// infer, or send lists as strings; DecodeDesignInput repairs the shape, and SubmitDesign fills in
// the repository an option's evidence or a ticket is in.
type RawDesignInput struct {
	Summary     string          `json:"summary"`
	Options     json.RawMessage `json:"options,omitempty"`
	Recommended json.RawMessage `json:"recommended,omitempty"`
	Risks       json.RawMessage `json:"risks,omitempty"`
	Tickets     json.RawMessage `json:"tickets,omitempty"`
}

// DesignInputSchema is the JSON schema submit_design shows the model: the clean shape, with the
// slips DecodeDesignInput repairs allowed.
var DesignInputSchema = json.RawMessage(`{
	"type": "object",
	"required": ["summary", "options", "tickets"],
	"properties": {
		"summary": {"type": "string", "description": "The problem and your recommendation, in a few sentences: at most 500 characters."},
		"options": {
			"type": ["array", "string"],
			"description": "1 to 3 options.",
			"items": {
				"type": "object",
				"properties": {
					"title": {"type": "string", "description": "A few words, e.g. Verify signatures in billing-api"},
					"approach": {"type": "string", "description": "What changes where, in a few sentences: at most 500 characters"},
					"pros": {"type": ["array", "string"], "items": {"type": "string"}},
					"cons": {"type": ["array", "string"], "items": {"type": "string"}},
					"evidence": {
						"type": ["array", "string"],
						"description": "1 to 6 places in the code the option rests on.",
						"items": {
							"type": "object",
							"properties": {
								"repo": {"type": "string", "description": "The repository, by its name; leave it out for the one you plan in"},
								"path": {"type": "string", "description": "File path in that repository, e.g. internal/webhooks/handler.go"},
								"line": {"type": ["integer", "string"], "description": "The line number"},
								"quote": {"type": "string", "description": "The text on that line, copied exactly"},
								"note": {"type": "string", "description": "What it shows, in a few words"}
							}
						}
					}
				}
			}
		},
		"recommended": {"type": ["integer", "string"], "description": "The option you recommend, counted from 0"},
		"risks": {"type": ["array", "string"], "description": "At most 6.", "items": {"type": "string"}},
		"tickets": {
			"type": ["array", "string"],
			"description": "1 to 6 tickets for the recommended option, in the order to do them.",
			"items": {
				"type": "object",
				"properties": {
					"title": {"type": "string"},
					"repo": {"type": "string", "description": "The repository the Engineer works in; leave it out for the one you plan in"},
					"description": {"type": "string", "description": "What to change, for the Engineer"},
					"done": {"type": ["array", "string"], "description": "1 to 6 things that are true when it's done", "items": {"type": "string"}},
					"dependsOn": {"type": ["integer", "string"], "description": "The number, counted from 1, of the earlier ticket this one builds on, so it starts only once that change is checked; leave it out for one that can start with the others"}
				}
			}
		}
	}
}`)

// DecodeDesignInput turns the raw input into a DesignInput, repairing common slips. It returns an
// error the model can act on when the input can't be understood.
func DecodeDesignInput(raw RawDesignInput) (DesignInput, error) {
	in := DesignInput{Summary: raw.Summary}
	var options []map[string]any
	if b := modeljson.Unquote(raw.Options); len(b) > 0 && string(b) != "null" {
		if err := json.Unmarshal(b, &options); err != nil {
			return in, core.Invalid(`options must be a list like [{"title": "…", "approach": "…", "evidence": [{"path": "main.go", "line": 12, "quote": "…"}]}].`)
		}
	}
	for _, o := range options {
		opt := DesignOption{
			Title:    modeljson.String(o["title"], o["name"]),
			Approach: modeljson.String(o["approach"], o["description"], o["summary"]),
			Pros:     strList(o["pros"]),
			Cons:     strList(o["cons"]),
		}
		for _, e := range objList(o["evidence"]) {
			opt.Evidence = append(opt.Evidence, DesignEvidence{
				Repo:  modeljson.String(e["repo"], e["repository"]),
				Path:  modeljson.String(e["path"], e["file"]),
				Line:  modeljson.Line(e["line"]),
				Quote: modeljson.String(e["quote"], e["text"], e["code"], e["snippet"]),
				Note:  modeljson.String(e["note"], e["why"]),
			})
		}
		in.Options = append(in.Options, opt)
	}
	if b := bytes.TrimSpace(raw.Recommended); len(b) > 0 && string(b) != "null" {
		var v any
		if err := json.Unmarshal(b, &v); err == nil {
			in.Recommended = modeljson.Line(v)
		}
	}
	var risks any
	if len(raw.Risks) > 0 {
		_ = json.Unmarshal(raw.Risks, &risks)
	}
	in.Risks = strList(risks)
	var tickets []map[string]any
	if b := modeljson.Unquote(raw.Tickets); len(b) > 0 && string(b) != "null" {
		if err := json.Unmarshal(b, &tickets); err != nil {
			return in, core.Invalid(`tickets must be a list like [{"title": "…", "description": "…", "done": ["…"]}].`)
		}
	}
	for _, t := range tickets {
		ticket := DesignTicket{
			Title:       modeljson.String(t["title"], t["name"]),
			Repo:        modeljson.String(t["repo"], t["repository"]),
			Description: modeljson.String(t["description"], t["body"], t["details"]),
			Done:        strList(t["done"]),
		}
		if n := modeljson.Line(t["dependsOn"]); n > 0 {
			ticket.DependsOn = n
		}
		in.Tickets = append(in.Tickets, ticket)
	}
	return in, nil
}

// strList reads a list of strings from a list, a JSON list in a string, or one string.
func strList(v any) []string {
	switch x := v.(type) {
	case []any:
		var out []string
		for _, it := range x {
			if s := modeljson.String(it); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		s := strings.TrimSpace(x)
		if strings.HasPrefix(s, "[") {
			var l []string
			if json.Unmarshal([]byte(s), &l) == nil {
				return l
			}
		}
		if s != "" {
			return []string{s}
		}
	}
	return nil
}

// objList reads a list of objects from a list, a JSON list in a string, or one object.
func objList(v any) []map[string]any {
	switch x := v.(type) {
	case []any:
		var out []map[string]any
		for _, it := range x {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	case map[string]any:
		return []map[string]any{x}
	case string:
		var l []map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(x)), &l) == nil {
			return l
		}
	}
	return nil
}

// placeIn reads a path the way an agent in its sandbox may write it: relative to its repository,
// absolute (with or without the first slash), or into a related repository's checkout. It
// returns the repository it's in (empty when the path doesn't say) and the path relative to it.
// A path Zunft doesn't recognise is looked for as it is, and its quote then counts as not found.
func placeIn(path string) (repo, rel string) {
	p := strings.TrimSpace(path)
	// A neighbour's path may come in with the leading slash left off ("home/agent/work/…"), as
	// agents wrote it at times; the shared truth of the layout still holds.
	for _, own := range []string{sandbox.RepoDir + "/", strings.TrimPrefix(sandbox.RepoDir, "/") + "/", "./"} {
		p = strings.TrimPrefix(p, own)
	}
	for _, n := range []string{
		sandbox.NeighboursDir + "/",
		strings.TrimPrefix(sandbox.NeighboursDir, "/") + "/",
		"../neighbours/",
		"neighbours/",
	} {
		if rest, ok := strings.CutPrefix(p, n); ok {
			if name, file, ok := strings.Cut(rest, "/"); ok {
				return name, file
			}
		}
	}
	return "", p
}
