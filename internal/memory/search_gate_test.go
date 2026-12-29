package memory_test

import (
	"log/slog"
	"slices"
	"testing"
	"time"

	"zunft/internal/core"
	"zunft/internal/memory"
	"zunft/internal/memory/memorytest"
	"zunft/internal/testdb"
)

// The relevance gate (D132) lives in the search SQL: hits rank by 0.7·cosine + 0.3·ts_rank and
// everything below the score floor (ZUNFT_MEMORY_MIN_SCORE, 0.4 by default) is dropped. The
// fake model's bag-of-words embeddings make an exact match score 1, a shared-words match
// several times the floor, and disjoint text zero, so the gate shows itself without the real
// model.
func TestSearchDropsHitsBelowTheRelevanceGate(t *testing.T) {
	m, u := gateService(t)
	ledger := proposeOne(t, m, u, memory.Personal, "the ledger stub starts before the integration runs")
	proposeOne(t, m, u, memory.Personal, "sourdough needs water flour and salt for the starter")
	flatcar := proposeOne(t, m, u, memory.Personal, "flatcar pods reboot during node upgrades")

	contents := func(query string) []string {
		entries, err := m.Search(t.Context(), u, query, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(entries))
		for i, en := range entries {
			out[i] = en.Content
		}
		return out
	}

	// The exact text scores highest; the disjoint entries score zero and are gone.
	if got := contents(flatcar.Content); !slices.Equal(got, []string{flatcar.Content}) {
		t.Errorf("search(exact) = %q, want just the flatcar entry", got)
	}
	// A query sharing three of the entry's words finds it, and nothing else.
	if got := contents("flatcar pods reboot"); !slices.Equal(got, []string{flatcar.Content}) {
		t.Errorf("search(shared words) = %q, want just the flatcar entry", got)
	}
	// Two facts in the same view, ranked by score, best first.
	if got := contents(ledger.Content + " " + flatcar.Content); !slices.Equal(got, []string{ledger.Content, flatcar.Content}) {
		t.Errorf("search(two topics) = %q, want the ledger entry before the flatcar one", got)
	}

	// Nothing reaches the cutoff: the answer is the empty list, not nil, so the API answers [].
	if got := contents("quantum garden gnome painting"); got == nil || len(got) != 0 {
		t.Errorf("search with no hit at the cutoff = %v, want the empty list", got)
	}
}

// Known reports what the team already knows or soon will; nothing relevant is nil, so the
// learner treats it as unknown.
func TestKnownReturnsNilWhenNothingReachesTheGate(t *testing.T) {
	m, u := gateService(t)
	fact := proposeOne(t, m, u, memory.Team, "the flatcar service runs on flatcar linux")

	got, err := m.Known(t.Context(), "purple elephant submarine", 5)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("known with nothing relevant = %q, want nil (the learner must treat it as unknown)", got)
	}

	got, err = m.Known(t.Context(), "flatcar linux service", 5)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{fact.Content}; !slices.Equal(got, want) {
		t.Errorf("known with a relevant hit = %q, want %q", got, want)
	}
}

// gateService is a memory service with the fake model for the gate tests.
func gateService(t *testing.T) (*memory.Service, core.User) {
	t.Helper()
	pool := testdb.New(t)
	c := core.New(pool, slog.Default())
	model := memorytest.New()
	m := memory.New(pool, time.Hour, time.Hour, 2, memory.DefaultMinScore, slog.Default()).WithModel(model.Embed, model.Extract)
	u, err := c.LoginOIDC(t.Context(), core.OIDCIdentity{Subject: "Lena Hoffmann", DisplayName: "Lena Hoffmann"})
	if err != nil {
		t.Fatal(err)
	}
	return m, u
}

// proposeOne stores one entry of the given scope and text.
func proposeOne(t *testing.T, m *memory.Service, u core.User, scope memory.Scope, text string) memory.Entry {
	t.Helper()
	var owner *core.User
	if scope == memory.Personal {
		owner = &u
	}
	got, err := m.Propose(t.Context(), core.UserActor(u), owner, memory.ProposeInput{Text: text, Scope: scope, Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want one entry, got %d", len(got))
	}
	return got[0]
}
