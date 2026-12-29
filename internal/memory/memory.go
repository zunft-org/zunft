// Package memory is Zunft's shared memory (docs/src/content/docs/concepts/memory.md): learned facts in four scopes.
// The entries are their own engine: an embedding sits on each row (pgvector), extraction and
// embeddings come from the model through Zunft's proxy, and the written text a fact was
// extracted from is kept next to it. Personal entries are for their owner only and need no
// review. Shared entries (repo, team, global) start as proposals; an observation with enough
// independent sources is confirmed automatically, everything else waits for an engineer in
// Work › To confirm. Confirmed shared entries expire when nobody uses them: using one renews
// it, letting it sit retires it, both handled by the memory_expire job and shown in
// Memory › Automation, where a machine decision can be undone.
package memory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"zunft/internal/core"
	"zunft/internal/db/dbq"
)

type Scope string

const (
	Personal Scope = "personal"
	Repo     Scope = "repo"
	Team     Scope = "team"
	Global   Scope = "global"
)

func (s Scope) valid() bool { return s == Personal || s == Repo || s == Team || s == Global }

// View is a list in the UI: the review queue, one shared scope, or the viewer's personal memory.
type View string

const (
	ViewReview   View = "review"
	ViewTeam     View = "team"
	ViewRepo     View = "repo"
	ViewGlobal   View = "global"
	ViewPersonal View = "personal"
)

const maxTextLen = 4000

// DedupDistance is how close an entry's embedding must be to a proposal in the same scope for
// the proposal to count as something the team already knows: cosine distance 0.05.
const DedupDistance = 0.05

// DefaultMinScore is the blended search score a hit needs to be relevant (D132), the default
// of ZUNFT_MEMORY_MIN_SCORE. Search drops everything below it, so a query that matches nothing
// doesn't suggest unrelated facts.
const DefaultMinScore = 0.4

// errNoModel is what Propose and Search fail with when no model is wired (a worker): storing
// unsearchable text would be worse than failing.
var errNoModel = errors.New("memory needs a model: no embedding or extraction is wired")

type Proposer struct {
	Kind string `json:"kind" enum:"user,agent,system"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Entry struct {
	ID          uuid.UUID  `json:"id"`
	Content     string     `json:"content"`
	Scope       Scope      `json:"scope" enum:"personal,repo,team,global"`
	ScopeRef    string     `json:"scopeRef" doc:"The repo or service, for scope repo"`
	Status      string     `json:"status" enum:"proposed,confirmed,rejected,expired"`
	Source      string     `json:"source" doc:"Where it came from, e.g. “MCP (opencode)”"`
	SourceLinks []string   `json:"sourceLinks" doc:"The evidence: files, runs, issues that support the fact"`
	ProposedBy  Proposer   `json:"proposedBy"`
	Mine        bool       `json:"mine" doc:"A personal entry of the viewer, or proposed by them"`
	SharedFrom  *uuid.UUID `json:"sharedFrom,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	ReviewedBy  string     `json:"reviewedBy,omitempty" doc:"Who confirmed it: a person's name, or “auto”"`
	ReviewedAt  *time.Time `json:"reviewedAt,omitempty"`
	ReviewNote  string     `json:"reviewNote,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	// OriginalText is the text this fact was extracted from; Verbatim entries store their text
	// twice.
	OriginalText string `json:"originalText,omitempty" doc:"What was written, for extracted facts"`
	// Auto marks a machine decision: the last review (a confirm, a renewal, a retirement) was
	// the memory_expire job's or the evidence gate's, not a person's.
	Auto       bool       `json:"auto" doc:"The last call on it was the machine's, not a person's"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty" doc:"When an agent or tool last used it; using one renews it"`
}

type Service struct {
	pool          *pgxpool.Pool
	q             *dbq.Queries
	embed         EmbedFunc
	extract       ExtractFunc
	expiry        time.Duration
	renewal       time.Duration
	corroboration int
	minScore      float64
	log           *slog.Logger
}

// New returns the memory service. A confirmed shared entry is renewed by being used: it
// expires after expiry, but one used again within renewal renews instead of dying, so hot
// knowledge doesn't die because nobody re-confirmed it. An observation (an agent's or tool's
// text citing at least corroboration distinct sources) is confirmed automatically; everything
// else needs a person. Search hits with a blended score below minScore are dropped (D132).
func New(pool *pgxpool.Pool, expiry, renewal time.Duration, corroboration int, minScore float64, log *slog.Logger) *Service {
	return &Service{pool: pool, q: dbq.New(pool), expiry: expiry, renewal: renewal, corroboration: corroboration, minScore: minScore, log: log}
}

func entryFrom(r dbq.MemoryEntry, viewer *core.User) Entry {
	e := Entry{
		ID: r.ID, Content: r.Content, Scope: Scope(r.Scope), ScopeRef: r.ScopeRef, Status: r.Status,
		Source: r.Source, SourceLinks: r.SourceLinks,
		ProposedBy: Proposer{Kind: r.ProposedByKind, ID: r.ProposedByID, Name: r.ProposedByName},
		SharedFrom: r.SharedFrom, CreatedAt: r.CreatedAt, ReviewedBy: r.ReviewedByName, ReviewedAt: r.ReviewedAt,
		ReviewNote: r.ReviewNote, ExpiresAt: r.ExpiresAt,
		OriginalText: r.OriginalText, Auto: r.Auto, LastUsedAt: r.LastUsedAt,
	}
	if viewer != nil {
		e.Mine = (r.OwnerID != nil && *r.OwnerID == viewer.ID) ||
			(r.ProposedByKind == "user" && r.ProposedByID == viewer.ID.String())
	}
	return e
}

// visible reports whether the viewer may see the entry: their own personal entries and all
// shared ones (proposed shared entries are in everyone's review queue).
func visible(r dbq.MemoryEntry, viewer core.User) bool {
	if Scope(r.Scope) == Personal {
		return r.OwnerID != nil && *r.OwnerID == viewer.ID
	}
	return true
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.q.WithTx(tx)) })
}

func (s *Service) load(ctx context.Context, id uuid.UUID) (dbq.MemoryEntry, error) {
	r, err := s.q.GetMemory(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, core.ErrNotFound
	}
	return r, err
}

func (s *Service) embedOne(ctx context.Context, text string) (pgvector.Vector, error) {
	vecs, err := s.embed(ctx, []string{text})
	if err != nil {
		return pgvector.Vector{}, err
	}
	return pgvector.NewVector(vecs[0]), nil
}

type ProposeInput struct {
	Text        string
	Scope       Scope
	ScopeRef    string
	Source      string
	SourceLinks []string
	// Verbatim keeps the text as one entry. Engineers typing into the UI write the fact
	// they mean; text from tools and agents goes through the model's extraction.
	Verbatim bool
}

func checkScope(scope Scope, ref string) error {
	if !scope.valid() {
		return core.Invalid("The scope must be personal, repo, team or global.")
	}
	if scope == Repo && strings.TrimSpace(ref) == "" {
		return core.Invalid("A repo or service is required for scope repo.")
	}
	return nil
}

// Propose stores what someone learned. owner is set for personal entries, which are usable
// immediately; shared entries are confirmed by the evidence gate when they cite enough
// independent sources, and otherwise wait for a person in Work › To confirm. A text may become
// several facts (extraction), or none: one that duplicates what a scope already knows is left
// out (DedupDistance).
func (s *Service) Propose(ctx context.Context, by core.Actor, owner *core.User, in ProposeInput) ([]Entry, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" || len(text) > maxTextLen {
		return nil, core.Invalid(fmt.Sprintf("Content must be 1 to %d characters.", maxTextLen))
	}
	if in.Scope == "" {
		in.Scope = Personal
	}
	if err := checkScope(in.Scope, in.ScopeRef); err != nil {
		return nil, err
	}
	if in.Scope == Personal && owner == nil {
		return nil, core.Invalid("Only users have personal memory.")
	}
	if err := s.requireModel(); err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(in.ScopeRef)
	var ownerID *uuid.UUID
	if in.Scope == Personal {
		ref, ownerID = "", &owner.ID
	} else if in.Scope != Repo {
		ref = ""
	}
	facts := []string{text}
	if !in.Verbatim {
		extracted, err := s.extract(ctx, text)
		if err != nil {
			return nil, err
		}
		// The raw-text fallback: kept as one fact unless the model found worthier facts.
		if len(extracted) > 0 {
			facts = extracted
		}
	}
	vecs, err := s.embed(ctx, facts)
	if err != nil {
		return nil, err
	}
	links := in.SourceLinks
	if links == nil {
		links = []string{}
	}
	status, auto := s.gate(by, in, links)
	var expires *time.Time
	if in.Scope != Personal {
		if status == "confirmed" {
			due := time.Now().Add(s.expiry)
			expires = &due
		}
	}
	out := make([]Entry, 0, len(facts))
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		for i, f := range facts {
			if _, err := q.FindSimilarMemory(ctx, dbq.FindSimilarMemoryParams{
				Scope: string(in.Scope), ScopeRef: ref, OwnerID: ownerID,
				Embedding: pgvector.NewVector(vecs[i]), DedupDistance: DedupDistance,
			}); err == nil {
				continue // the scope already has this fact; nobody needs it twice
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			r, err := q.InsertMemory(ctx, dbq.InsertMemoryParams{
				Content: f, Embedding: pgvector.NewVector(vecs[i]), OriginalText: text,
				Scope: string(in.Scope), ScopeRef: ref, OwnerID: ownerID,
				Status: status, Source: in.Source, SourceLinks: links,
				ProposedByKind: by.Kind, ProposedByID: by.ID, ProposedByName: by.Name,
				ExpiresAt: expires, Auto: auto,
			})
			if err != nil {
				return err
			}
			out = append(out, entryFrom(r, owner))
			if auto {
				if err := s.record(ctx, q, autoActor, r.ID, "confirmed",
					"Confirmed automatically: an observation with evidence.", evidenceSentence(links)); err != nil {
					return err
				}
			}
			if err := core.WriteAudit(ctx, q, by, "memory.propose", r.ID.String(), map[string]any{"scope": r.Scope, "source": in.Source, "auto": auto}); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// gate decides how a proposal enters: personal entries are usable at once; a shared
// observation — an agent's or tool's text citing at least corroboration distinct sources — is
// confirmed by the machine; a person's text, or an observation without enough evidence, is a
// decision or an unverifiable claim and waits for an engineer.
func (s *Service) gate(by core.Actor, in ProposeInput, links []string) (status string, auto bool) {
	if in.Scope == Personal {
		return "confirmed", false
	}
	if by.Kind == "user" {
		return "proposed", false
	}
	if len(distinct(links)) >= s.corroboration {
		return "confirmed", true
	}
	return "proposed", false
}

// distinct counts a proposal's sources: the corroboration gate needs several independent ones.
func distinct(links []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(links))
	for _, l := range links {
		if l = strings.TrimSpace(l); l != "" && !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}

func evidenceSentence(links []string) string {
	u := distinct(links)
	if len(u) == 0 {
		return ""
	}
	if len(u) == 1 {
		return "Source: " + u[0]
	}
	return "Sources: " + strings.Join(u[:min(len(u), 3)], ", ")
}

// Confirm makes a proposed shared entry usable by agents, or extends a confirmed one. Nobody
// confirms their own proposal: shared knowledge is reviewed by a second person.
func (s *Service) Confirm(ctx context.Context, reviewer core.User, id uuid.UUID) (Entry, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return Entry{}, err
	}
	switch {
	case Scope(r.Scope) == Personal:
		return Entry{}, core.Forbidden("Personal memories cannot be confirmed.")
	case r.Status != "proposed" && r.Status != "confirmed" && r.Status != "expired":
		return Entry{}, core.Invalid("Only proposed, confirmed or expired memories can be confirmed.")
	case r.ProposedByKind == "user" && r.ProposedByID == reviewer.ID.String() && r.Status == "proposed":
		return Entry{}, core.Forbidden("You cannot confirm a memory you proposed.")
	}
	expires := time.Now().Add(s.expiry)
	return s.review(ctx, reviewer, r, "confirmed", "", &expires, "memory.confirm", false)
}

// Reject removes a proposed shared entry from the review queue.
func (s *Service) Reject(ctx context.Context, reviewer core.User, id uuid.UUID, note string) (Entry, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return Entry{}, err
	}
	if Scope(r.Scope) == Personal || r.Status != "proposed" {
		return Entry{}, core.Invalid("Only proposed shared memories can be rejected.")
	}
	return s.review(ctx, reviewer, r, "rejected", strings.TrimSpace(note), nil, "memory.reject", false)
}

func (s *Service) review(ctx context.Context, reviewer core.User, r dbq.MemoryEntry, status, note string, expires *time.Time, action string, auto bool) (Entry, error) {
	var e Entry
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := q.SetMemoryReview(ctx, dbq.SetMemoryReviewParams{
			ID: r.ID, Status: status, Auto: auto, ReviewedBy: &reviewer.ID, ReviewedByName: reviewer.DisplayName,
			ReviewNote: note, ExpiresAt: expires,
		})
		if err != nil {
			return err
		}
		e = entryFrom(row, &reviewer)
		details := map[string]any{"scope": row.Scope, "auto": auto}
		if note != "" {
			details["note"] = note
		}
		return core.WriteAudit(ctx, q, core.UserActor(reviewer), action, row.ID.String(), details)
	})
	return e, err
}

type EditInput struct {
	Content  string // empty: unchanged
	Scope    Scope  // empty: unchanged; personal entries stay personal (share them instead)
	ScopeRef string
}

// Edit changes an entry's text or shared scope. Owners edit their personal entries; anyone
// edits shared ones, and an edited confirmed entry goes back to review. A changed text gets a
// new embedding.
func (s *Service) Edit(ctx context.Context, editor core.User, id uuid.UUID, in EditInput) (Entry, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return Entry{}, err
	}
	personal := Scope(r.Scope) == Personal
	if personal && (r.OwnerID == nil || *r.OwnerID != editor.ID) {
		return Entry{}, core.ErrNotFound
	}
	if r.Status == "rejected" || r.Status == "expired" {
		return Entry{}, core.Invalid("Rejected or expired memories cannot be edited.")
	}
	content := cmp.Or(strings.TrimSpace(in.Content), r.Content)
	if len(content) > maxTextLen {
		return Entry{}, core.Invalid(fmt.Sprintf("Content must be 1 to %d characters.", maxTextLen))
	}
	scope, ref := Scope(r.Scope), r.ScopeRef
	if in.Scope != "" && in.Scope != scope {
		if personal || in.Scope == Personal {
			return Entry{}, core.Invalid("The scope of a personal memory cannot be changed. Share it instead.")
		}
		scope = in.Scope
	}
	if scope == Repo {
		ref = cmp.Or(strings.TrimSpace(in.ScopeRef), ref)
	} else {
		ref = ""
	}
	if err := checkScope(scope, ref); err != nil {
		return Entry{}, err
	}
	embedding := pgvector.Vector{}
	if r.Embedding != nil {
		embedding = *r.Embedding
	}
	if content != r.Content {
		if err := s.requireModel(); err != nil {
			return Entry{}, err
		}
		vec, err := s.embedOne(ctx, content)
		if err != nil {
			return Entry{}, err
		}
		embedding = vec
	}
	var e Entry
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := q.UpdateMemoryContent(ctx, dbq.UpdateMemoryContentParams{
			ID: r.ID, Content: content, Scope: string(scope), ScopeRef: ref, Embedding: embedding,
		})
		if err != nil {
			return err
		}
		if !personal && row.Status == "confirmed" && content != r.Content {
			// Changed knowledge is reviewed again before agents use it.
			if row, err = q.SetMemoryReview(ctx, dbq.SetMemoryReviewParams{ID: r.ID, Status: "proposed", Auto: false}); err != nil {
				return err
			}
		}
		e = entryFrom(row, &editor)
		return core.WriteAudit(ctx, q, core.UserActor(editor), "memory.edit", row.ID.String(), map[string]any{"scope": row.Scope})
	})
	return e, err
}

// Share proposes a copy of a personal entry for a shared scope; the personal entry stays.
func (s *Service) Share(ctx context.Context, owner core.User, id uuid.UUID, scope Scope, ref string) (Entry, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return Entry{}, err
	}
	if Scope(r.Scope) != Personal || r.OwnerID == nil || *r.OwnerID != owner.ID {
		return Entry{}, core.ErrNotFound
	}
	if scope == Personal {
		return Entry{}, core.Invalid("Scope must be repo, team or global.")
	}
	if err := checkScope(scope, ref); err != nil {
		return Entry{}, err
	}
	if scope != Repo {
		ref = ""
	}
	if err := s.requireModel(); err != nil {
		return Entry{}, err
	}
	vec, err := s.embedOne(ctx, r.Content)
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := q.InsertMemory(ctx, dbq.InsertMemoryParams{
			Content: r.Content, Embedding: vec, OriginalText: r.Content, Scope: string(scope), ScopeRef: ref,
			Status: "proposed", Source: r.Source, SourceLinks: r.SourceLinks, ProposedByKind: "user",
			ProposedByID: owner.ID.String(), ProposedByName: owner.DisplayName, SharedFrom: &r.ID,
		})
		if err != nil {
			return err
		}
		e = entryFrom(row, &owner)
		return core.WriteAudit(ctx, q, core.UserActor(owner), "memory.share", row.ID.String(), map[string]any{"scope": row.Scope, "from": r.ID.String()})
	})
	return e, err
}

// Delete removes one of the owner's personal entries. Shared entries are rejected or retire.
func (s *Service) Delete(ctx context.Context, owner core.User, id uuid.UUID) error {
	r, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if Scope(r.Scope) != Personal || r.OwnerID == nil || *r.OwnerID != owner.ID {
		return core.ErrNotFound
	}
	return s.inTx(ctx, func(q *dbq.Queries) error {
		if err := q.DeleteMemory(ctx, r.ID); err != nil {
			return err
		}
		return core.WriteAudit(ctx, q, core.UserActor(owner), "memory.delete", r.ID.String(), nil)
	})
}

func (s *Service) Get(ctx context.Context, viewer core.User, id uuid.UUID) (Entry, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return Entry{}, err
	}
	if !visible(r, viewer) {
		return Entry{}, core.ErrNotFound
	}
	// Reading an entry is using it: its renewal window is measured from here.
	if err := s.q.TouchMemories(ctx, []uuid.UUID{id}); err != nil {
		s.log.Warn("memory: touch entry", "id", id, "err", err)
	}
	return entryFrom(r, &viewer), nil
}

// List returns one view, newest first.
func (s *Service) List(ctx context.Context, viewer core.User, view View, limit int) ([]Entry, error) {
	limit = min(max(limit, 1), 200)
	var (
		rows []dbq.MemoryEntry
		err  error
	)
	switch view {
	case ViewReview:
		rows, err = s.q.ListMemoryByStatusScope(ctx, dbq.ListMemoryByStatusScopeParams{Status: "proposed", MaxRows: int32(limit)})
	case ViewTeam, ViewRepo, ViewGlobal:
		scope := string(view)
		rows, err = s.q.ListMemoryByStatusScope(ctx, dbq.ListMemoryByStatusScopeParams{Status: "confirmed", Scope: &scope, MaxRows: int32(limit)})
	case ViewPersonal:
		rows, err = s.q.ListPersonalMemory(ctx, dbq.ListPersonalMemoryParams{OwnerID: &viewer.ID, MaxRows: int32(limit)})
	default:
		return nil, core.Invalid("Unknown view.")
	}
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = entryFrom(r, &viewer)
	}
	return out, nil
}

// Search finds entries the viewer may use: their personal memory and confirmed shared entries,
// or — with ViewReview — the proposals that wait for a person. Hits are ranked by an embedding
// and full-text blend (0.7 cosine, 0.3 ts_rank) and gated by s.minScore, so a query that
// matches nothing doesn't suggest unrelated facts. The hits an agent reads renew their life.
func (s *Service) Search(ctx context.Context, viewer core.User, query string, view View, limit int) ([]Entry, error) {
	limit = min(max(limit, 1), 100)
	if err := s.requireModel(); err != nil {
		return nil, err
	}
	vec, err := s.embedOne(ctx, query)
	if err != nil {
		return nil, err
	}
	forReview := view == ViewReview
	var owner *uuid.UUID
	scopeFilter := (*string)(nil)
	if !forReview && viewer.ID != uuid.Nil {
		owner = &viewer.ID
	}
	if view == ViewTeam || view == ViewRepo || view == ViewGlobal || view == ViewPersonal {
		v := string(view)
		scopeFilter = &v
	}
	rows, err := s.q.SearchMemory(ctx, dbq.SearchMemoryParams{
		QueryEmbedding: vec, QueryText: query, ForReview: forReview, OwnerID: owner,
		Scope: scopeFilter, MinScore: s.minScore, MaxRows: int32(limit),
	})
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		if err := s.q.TouchMemories(ctx, ids); err != nil {
			s.log.Warn("memory: touch search hits", "n", len(ids), "err", err)
		}
	}
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = Entry{
			ID: r.ID, Content: r.Content, Scope: Scope(r.Scope), ScopeRef: r.ScopeRef, Status: r.Status,
			Source: r.Source, SourceLinks: r.SourceLinks,
			ProposedBy: Proposer{Kind: r.ProposedByKind, ID: r.ProposedByID, Name: r.ProposedByName},
			SharedFrom: r.SharedFrom, CreatedAt: r.CreatedAt, ReviewedBy: r.ReviewedByName, ReviewedAt: r.ReviewedAt,
			ReviewNote: r.ReviewNote, ExpiresAt: r.ExpiresAt,
			OriginalText: r.OriginalText, Auto: r.Auto, LastUsedAt: r.LastUsedAt,
		}
	}
	return out, nil
}

// Known returns the shared entries that match the query, confirmed or waiting for review: what
// the team knows already or soon will, so a proposal doesn't repeat it. Personal entries
// never count.
func (s *Service) Known(ctx context.Context, query string, limit int) ([]string, error) {
	limit = min(max(limit, 1), 50)
	if err := s.requireModel(); err != nil {
		return nil, err
	}
	vec, err := s.embedOne(ctx, query)
	if err != nil {
		return nil, err
	}
	known, err := s.q.KnownMemory(ctx, dbq.KnownMemoryParams{
		QueryEmbedding: vec, QueryText: query, MinScore: s.minScore, MaxRows: int32(limit),
	})
	if len(known) == 0 {
		return nil, err // nothing relevant: nil, so the caller treats it as unknown
	}
	return known, err
}

func (s *Service) CountProposed(ctx context.Context) (int, error) {
	n, err := s.q.CountProposedMemory(ctx)
	return int(n), err
}

// ExpireDue settles confirmed shared entries whose time is up, by what happened to them since:
// one used again within the renewal window is renewed (it lives because agents use it), one
// nobody touched auto-retires. Both are the machine's call: marked on the row (auto), audited,
// and recorded in Memory › Automation, where either can be undone.
func (s *Service) ExpireDue(ctx context.Context) (int, error) {
	// No model needed: it only reads and updates rows. A worker runs it.
	now := time.Now()
	rows, err := s.q.ExpireDue(ctx, dbq.ExpireDueParams{RenewBefore: now.Add(-s.renewal), RenewExpires: now.Add(s.expiry)})
	if err != nil || len(rows) == 0 {
		return len(rows), err
	}
	renewed, retired := 0, 0
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		for _, r := range rows {
			if r.Status == "confirmed" {
				renewed++
				if err := s.record(ctx, q, autoActor, r.ID, "renewed",
					"Renewed: still in use.", ""); err != nil {
					return err
				}
			} else {
				retired++
				if err := s.record(ctx, q, autoActor, r.ID, "retired",
					"Auto-retired: not used since it fell due.", ""); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	details := map[string]any{"renewed": renewed, "retired": retired}
	if err := core.WriteAudit(ctx, s.q, core.SystemActor(), "memory.expire", "", details); err != nil {
		return 0, err
	}
	s.log.Info("memory: expiry done", "renewed", renewed, "retired", retired)
	return len(rows), nil
}

// autoActor is who the machine's calls are recorded under, in the feed and the audit.
var autoActor = core.Actor{Kind: "system", Name: "auto"}
