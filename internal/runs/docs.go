package runs

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"zunft/internal/db/dbq"
)

// DocFiles are the guideline files briefings include, in this order, at most DocLimit bytes each.
// Read-only: callers range over the names, nobody may change the list.
var DocFiles = []string{"AGENTS.md", "CONTRIBUTING.md", "docs/CONTRIBUTING.md", ".github/CONTRIBUTING.md", "README.md"}

const DocLimit = 16 << 10

// Doc is a guideline file of a repository.
type Doc struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Commit  string `json:"commit"`
}

// StoreDocs replaces a repository's guideline files with those at a commit.
func (s *Service) StoreDocs(ctx context.Context, repoID uuid.UUID, commit string, docs []Doc) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.DeleteRepoDocs(ctx, repoID); err != nil {
			return err
		}
		for _, d := range docs {
			if err := q.InsertRepoDoc(ctx, dbq.InsertRepoDocParams{RepoID: repoID, Path: d.Path, Content: d.Content, CommitSha: commit}); err != nil {
				return err
			}
		}
		return nil
	})
}

// Docs returns a repository's guideline files.
func (s *Service) Docs(ctx context.Context, repoID uuid.UUID) ([]Doc, error) {
	rows, err := s.q.ListRepoDocs(ctx, repoID)
	out := make([]Doc, len(rows))
	for i, r := range rows {
		out[i] = Doc{Path: r.Path, Content: r.Content, Commit: r.CommitSha}
	}
	return out, err
}
