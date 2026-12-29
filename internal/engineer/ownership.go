package engineer

import (
	"slices"
	"strings"

	"zunft/internal/githubapp"
)

// IsOwnCommit says whether a commit on a task's branch was made by Zunft itself or by one of its
// cooperating tools on GitHub (D153). Zunft's own commits carry its configured git identity; a
// tool is a bot GitHub knows (author type Bot, or a login ending in [bot]), or an identity in
// the tool logins, matched against the commit's author login, email or name. Everything else is
// a person's commit, and hands the branch back to them: the pull request's automatic loops (the
// checks fix, the rebase) leave it alone again.
func (s *Service) IsOwnCommit(c githubapp.Commit) bool {
	if c.Email != "" && c.Email == s.runs.Config().GitAuthorEmail {
		return true
	}
	if c.Type == "Bot" || strings.HasSuffix(c.Login, "[bot]") {
		return true
	}
	tools := s.runs.Config().GitHubToolLogins
	return slices.Contains(tools, c.Login) || slices.Contains(tools, c.Email) || slices.Contains(tools, c.Name)
}
