package runs

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"zunft/internal/db/dbq"
)

// AddWebURLs records addresses the run may fetch without building them itself.
func (s *Service) AddWebURLs(ctx context.Context, runID uuid.UUID, source string, urls []string) error {
	valid := make([]string, 0, len(urls))
	for _, u := range urls {
		if len(u) > 2000 || !strings.HasPrefix(u, "https://") {
			continue
		}
		valid = append(valid, u)
	}
	if len(valid) == 0 {
		return nil
	}
	// One INSERT for all of them: a briefing and a search can hand over thousands, and each
	// statement of its own would be a round trip.
	_, err := s.pool.Exec(ctx, `
		INSERT INTO run_web_urls (run_id, url, source)
		SELECT $1, u, $3 FROM unnest($2::text[]) AS u
		ON CONFLICT DO NOTHING`, runID, valid, source)
	return err
}

// WebURLSource says where a run got an address from, if it got it from anywhere.
func (s *Service) WebURLSource(ctx context.Context, runID uuid.UUID, url string) (string, bool, error) {
	src, err := s.q.RunWebURLSource(ctx, dbq.RunWebURLSourceParams{RunID: runID, Url: url})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return src, err == nil, err
}

// ErrTooLate: the repository's addresses are accepted only before the agent starts.
var ErrTooLate = errors.New("the repository's addresses are reported once, before the run's first model call")

// ReportRepoURLs records the addresses in the run's repository. The runner reports them after
// cloning, before the agent starts; later the agent could report its own, so they're refused.
func (s *Service) ReportRepoURLs(ctx context.Context, run Run, urls []string) error {
	n, err := s.q.CountRunWebURLs(ctx, dbq.CountRunWebURLsParams{RunID: run.ID, Source: "repo"})
	if err != nil {
		return err
	}
	if run.TokensUsed > 0 || n > 0 {
		return ErrTooLate
	}
	if len(urls) > 5000 {
		urls = urls[:5000]
	}
	return s.AddWebURLs(ctx, run.ID, "repo", urls)
}

var urlInText = regexp.MustCompile("https://[^\\s<>\"'`()\\[\\]{}|\\\\^]+")

// URLsIn returns the https addresses in a text, without trailing punctuation.
func URLsIn(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range urlInText.FindAllString(text, -1) {
		u = strings.TrimRight(u, ".,;:!?*")
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}
