package pulls

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"zunft/internal/db/dbq"
	"zunft/internal/gfm"
	"zunft/internal/gitx"
	"zunft/internal/repocache"
)

// When the default branch moves, a task's pull request can stop being mergeable (D133). The
// sweep merges each open pull request's head into its repository's default branch, from the
// repo cache, and notes the files that get in the way; a head that still carries Zunft's own
// commit, or a cooperating tool's (D153), starts the Engineer rebasing the branch.

// Conflicts looks at the open pull requests of tasks and notes for each whether the head still
// merges into the repository's current default branch, and starts the Engineer's rebase where it
// can't (D133). A merge is tried once per default branch per look; a pull request is retried
// when its head or the default branch moved since — never against what is already recorded.
func (s *Service) Conflicts(ctx context.Context) error {
	if s.cache == nil {
		return nil
	}
	rows, err := s.q.OpenOwnPullRequests(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	// The merge is tried against each repository's default branch once per look.
	type target struct{ base, branch, remote string }
	targets := map[uuid.UUID]target{}
	for _, pr := range rows {
		t, known := targets[pr.RepoID]
		if !known {
			repo, err := s.runs.Repo(ctx, pr.RepoID)
			if err != nil {
				return err
			}
			dir, err := s.cache.Fresh(ctx, repocache.Repo{ID: repo.ID, Remote: repo.Remote, DefaultBranch: repo.DefaultBranch})
			if err != nil {
				s.log.Warn("conflicts: the repo cache", "repo", repo.Name, "err", err)
				continue
			}
			base, err := s.defaultHead(ctx, dir, repo.DefaultBranch)
			if err != nil {
				s.log.Warn("conflicts: the default branch", "repo", repo.Name, "err", err)
				continue
			}
			t = target{base: base, branch: repo.DefaultBranch, remote: repo.Remote}
			targets[pr.RepoID] = t
		}
		// The last look already decided this merge against this base and this head.
		if latest, err := s.q.LatestPullRequestConflict(ctx, pr.ID); err == nil && latest.BaseSha == t.base && latest.HeadSha == pr.HeadSha {
			continue
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		files, found, err := repocache.ConflictFiles(ctx, s.cache.Path(pr.RepoID), t.branch, pr.HeadSha)
		if err != nil {
			return err
		}
		if !found {
			continue // can't tell yet; the next look
		}
		raw, _ := json.Marshal(files)
		c, err := s.q.UpsertPullRequestConflict(ctx, dbq.UpsertPullRequestConflictParams{
			PullRequestID: pr.ID, HeadSha: pr.HeadSha, BaseSha: t.base, Conflicts: len(files) > 0, Files: raw,
		})
		if err != nil {
			return err
		}
		if len(files) == 0 {
			// The branch merges again: a notice Zunft posted before is edited to say so (D133).
			if pr.ConflictNoticeCommentID != 0 {
				s.notice(ctx, pr, noticeConflicts, conflictCleared(pr))
			}
			continue
		}
		if c.RunID != nil {
			continue
		}
		// A head Zunft itself or one of its cooperating tools pushed is rebased; a person's
		// commit took the branch over, and has what they have (D153).
		if own, err := s.keptOwned(ctx, pr, t.remote); err != nil {
			return err
		} else if !own {
			continue
		}
		if run, why, err := s.engineer.StartConflictFix(ctx, c.ID); err != nil {
			return err
		} else if run != nil {
			s.log.Info("github: the branch can't be merged; the Engineer rebases it", "pull", pr.Number, "run", run.ID)
			s.notice(ctx, pr, noticeConflicts, conflictNotice(c.Files, gfm.AtWork("🔀", s.moving(pr.ConflictNoticeCommentID != 0))))
		} else if why != "" {
			s.log.Info("github: the branch can't be merged; no rebase started", "pull", pr.Number, "why", why)
		}
	}
	return nil
}

// defaultHead is the default branch's head in the clone at dir.
func (s *Service) defaultHead(ctx context.Context, dir, branch string) (string, error) {
	return gitx.Git(ctx, dir, "", "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
}

// keptOwned reports whether Zunft keeps managing the pull request's branch at its head: the head
// is its own commit or a cooperating tool's (D153). A person's commit hands the branch back to
// them, and Zunft's automatic loops leave it alone. Without the App, the head Zunft pushed last
// is the measure.
func (s *Service) keptOwned(ctx context.Context, pr dbq.PullRequest, remote string) (bool, error) {
	if s.app != nil {
		if r, ok := s.app.Covers(remote); ok {
			commits, err := s.app.BranchCommits(ctx, r, pr.HeadBranch)
			if err != nil {
				return false, err
			}
			if len(commits) == 0 {
				return false, nil
			}
			return s.engineer.IsOwnCommit(commits[0]), nil
		}
	}
	last, err := s.q.LastPushedHead(ctx, pr.WorkItemID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	return last == pr.HeadSha, nil
}
