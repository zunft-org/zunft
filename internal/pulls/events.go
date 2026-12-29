package pulls

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/go-github/v93/github"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"zunft/internal/agents"
	"zunft/internal/core"
	"zunft/internal/db/dbq"
	"zunft/internal/engineer"
	"zunft/internal/enum"
	"zunft/internal/githubapp"
	"zunft/internal/outbox"
	"zunft/internal/qa"
	"zunft/internal/repocache"
	"zunft/internal/runs"
)

// Service handles the events the receiver stored, in the worker.
type Service struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	runs     *runs.Service
	engineer *engineer.Service
	qa       *qa.Service
	log      *slog.Logger
	// cache is the worker's clone of each repository, nil without one: the conflicts sweep
	// merges the open pull requests against it (D133).
	cache *repocache.Cache
	// app reads checks and logs; checks looks at them soon; outbox pushes fixes a person's
	// approval covers. All nil without the App.
	app    *githubapp.App
	checks ChecksQueue
	outbox *outbox.Service
}

func New(pool *pgxpool.Pool, ag agents.Set, log *slog.Logger) *Service {
	return &Service{pool: pool, q: dbq.New(pool), runs: ag.Runs, engineer: ag.Engineer, qa: ag.QA, log: log}
}

// WithCache lets the conflicts sweep merge against the worker's repo cache (D133).
func (s *Service) WithCache(c *repocache.Cache) *Service {
	s.cache = c
	return s
}

// WithGitHub has the service read checks with the App, looking at them through queue, and say
// on a pull request what the outbox pushed onto it without an ack (D140).
func (s *Service) WithGitHub(app *githubapp.App, queue ChecksQueue, ob *outbox.Service) *Service {
	s.app, s.checks, s.outbox = app, queue, ob
	if ob != nil {
		ob.TellPulls(s.pushTold)
	}
	return s
}

// Handle handles a stored event once; an error asks for another attempt.
func (s *Service) Handle(ctx context.Context, id int64) error {
	ev, err := s.q.GetGitHubEvent(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && ev.HandledAt != nil {
		return nil // pruned, or handled already
	}
	if err != nil {
		return err
	}
	note, err := s.handle(ctx, ev)
	if err != nil {
		return err
	}
	s.log.Info("github: event", "event", ev.Event, "action", ev.Action, "delivery", ev.Delivery, "note", note)
	return s.q.FinishGitHubEvent(ctx, dbq.FinishGitHubEventParams{ID: id, Note: note})
}

func (s *Service) handle(ctx context.Context, ev dbq.GithubEvent) (string, error) {
	switch ev.Event {
	case "pull_request":
		var e github.PullRequestEvent
		if err := json.Unmarshal(ev.Payload, &e); err != nil {
			return "not a pull request event: " + err.Error(), nil
		}
		return s.pullRequest(ctx, &e)
	case "pull_request_review":
		var e github.PullRequestReviewEvent
		if err := json.Unmarshal(ev.Payload, &e); err != nil {
			return "not a review event: " + err.Error(), nil
		}
		return s.review(ctx, &e)
	case "check_run":
		var e github.CheckRunEvent
		if err := json.Unmarshal(ev.Payload, &e); err != nil {
			return "not a check run event: " + err.Error(), nil
		}
		if e.GetAction() != "completed" {
			return "check run " + e.GetAction(), nil
		}
		return s.checksDone(ctx, e.GetRepo(), e.GetCheckRun().GetHeadSHA())
	case "check_suite":
		var e github.CheckSuiteEvent
		if err := json.Unmarshal(ev.Payload, &e); err != nil {
			return "not a check suite event: " + err.Error(), nil
		}
		if e.GetAction() != "completed" {
			return "check suite " + e.GetAction(), nil
		}
		return s.checksDone(ctx, e.GetRepo(), e.GetCheckSuite().GetHeadSHA())
	case "status":
		// A commit status, which CI systems outside GitHub report instead of a check run (D126).
		var e github.StatusEvent
		if err := json.Unmarshal(ev.Payload, &e); err != nil {
			return "not a status event: " + err.Error(), nil
		}
		if e.GetState() == "pending" {
			return "status " + e.GetContext() + " pending", nil
		}
		return s.checksDone(ctx, e.GetRepo(), e.GetSHA())
	}
	return "not handled yet", nil
}

// repoFor is the repository in Zunft an event is about, by its clone URL or its page.
func (s *Service) repoFor(ctx context.Context, r *github.Repository) (dbq.Repo, error) {
	var remotes []string
	for _, u := range []string{r.GetCloneURL(), r.GetHTMLURL()} {
		if u != "" {
			u = strings.TrimSuffix(u, ".git")
			remotes = append(remotes, u, u+".git")
		}
	}
	return s.q.RepoByRemote(ctx, remotes)
}

// pullRequest keeps Zunft's record of a pull request, and has QA review a person's pull request
// when it's opened, reopened, marked ready for review or pushed to (D146): drafts wait until
// they're ready. A pull request that carries a task's change as QA reviewed it before the ack
// isn't reviewed a second time, whoever opened it (D124). After new commits, the review Zunft
// posted says that QA is at them.
func (s *Service) pullRequest(ctx context.Context, e *github.PullRequestEvent) (string, error) {
	repo, err := s.repoFor(ctx, e.GetRepo())
	if errors.Is(err, pgx.ErrNoRows) {
		return "not a repository in Zunft", nil
	}
	if err != nil {
		return "", err
	}
	p := e.GetPullRequest()
	row, err := s.record(ctx, repo.ID, p)
	if err != nil {
		return "", err
	}
	// A pull request that ended — merged, or closed without merging — retires the pending posts
	// of its review: nothing is left to post them on (D131). A review of it that is still being
	// made stops too: nothing can be posted on it, and there is no head to review (D151).
	if row.State != enum.PullOpen && row.ReviewRequestID != nil {
		ended := "closed without merging"
		if row.State == enum.PullMerged {
			ended = "merged"
		}
		if s.outbox != nil {
			reason := fmt.Sprintf("pull request #%d %s", row.Number, ended)
			if err := s.outbox.WithdrawReviewPosts(ctx, *row.ReviewRequestID, reason); err != nil {
				return "", err
			}
		}
		if err := s.qa.StopBecauseEnded(ctx, row.ID, ended); err != nil {
			return "", err
		}
	}
	action := e.GetAction()
	switch {
	case action != "opened" && action != "reopened" && action != "ready_for_review" && action != "synchronize":
		return fmt.Sprintf("#%d %s", row.Number, action), nil
	case row.State != enum.PullOpen:
		return fmt.Sprintf("#%d is %s", row.Number, row.State), nil
	}
	// Whatever comes of the new commits below, the review Zunft posted says where QA is with
	// them (D146).
	if action == "synchronize" {
		defer s.reviewShown(ctx, row.ID)
	}
	switch ok, why, err := s.reviewable(ctx, row); {
	case err != nil:
		return "", err
	case !ok && why == ownChange:
		return fmt.Sprintf("#%d %s: %s", row.Number, action, why), nil
	case !ok && row.Draft:
		return fmt.Sprintf("#%d %s", row.Number, why), nil
	case !ok:
		return why, nil
	}
	_, err = s.qa.ReviewPull(ctx, row.ID, qa.ReviewRequestInput{
		Title: p.GetTitle(), Description: p.GetBody(), Base: p.GetBase().GetRef(), Head: p.GetHead().GetSHA(),
	})
	if errors.Is(err, qa.ErrReviewRunning) {
		// The commits moved on while QA reviewed the last ones: their review stops here, and the
		// sweep reviews the head (D151).
		if err := s.qa.StopForNewHead(ctx, row.ID); err != nil {
			return "", err
		}
		return fmt.Sprintf("#%d %s: QA's review of the last commits is stopped; the new head is reviewed", row.Number, action), nil
	}
	var invalid *core.ValidationError
	if errors.As(err, &invalid) {
		return fmt.Sprintf("#%d not reviewed: %s", row.Number, invalid.Msg), nil
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("#%d %s: QA reviews it", row.Number, action), nil
}

// review keeps track of people's approvals, which the task's pull request shows. An approval no
// longer decides whether a fix goes without an ack (D140). A review that asks for changes on one
// of Zunft's own pull requests sends the Engineer to address them (D153).
func (s *Service) review(ctx context.Context, e *github.PullRequestReviewEvent) (string, error) {
	repo, err := s.repoFor(ctx, e.GetRepo())
	if errors.Is(err, pgx.ErrNoRows) {
		return "not a repository in Zunft", nil
	}
	if err != nil {
		return "", err
	}
	row, err := s.record(ctx, repo.ID, e.GetPullRequest())
	if err != nil {
		return "", err
	}
	user := e.GetReview().GetUser()
	login, state := user.GetLogin(), strings.ToLower(e.GetReview().GetState())
	if user.GetType() == "Bot" || strings.HasSuffix(login, "[bot]") {
		return fmt.Sprintf("#%d: a bot's review", row.Number), nil
	}
	// A review that asks for changes: the Engineer addresses it on the reviewed head, where the
	// pull request carries a task's change. A person's pull request answers its author.
	requested := ""
	if e.GetAction() == "submitted" && state == "changes_requested" {
		if requested, err = s.changeRequested(ctx, repo, row, e, login); err != nil {
			return "", err
		}
	}
	approved := e.GetAction() == "submitted" && state == "approved"
	gone := e.GetAction() == "dismissed" || state == "changes_requested"
	if !approved && !gone {
		return fmt.Sprintf("#%d: review %s", row.Number, e.GetAction()), nil
	}
	by := ""
	if approved {
		by = login
	}
	if err := s.q.SetPullRequestApproval(ctx, dbq.SetPullRequestApprovalParams{RepoID: repo.ID, Number: row.Number, ApprovedBy: by, Login: login}); err != nil {
		return "", err
	}
	// An approval of the new head answers the requested changes: the note Zunft kept on the
	// pull request is taken away, and the review says where things stand. An approval of an
	// older commit answers nothing: it isn't the head the fix was made for (D153).
	if approved {
		if commit := e.GetReview().GetCommitID(); commit == "" || commit == row.HeadSha {
			if err := s.clearReviewNotice(ctx, row); err != nil {
				return "", err
			}
		}
	}
	if requested != "" {
		return requested, nil
	}
	if !approved {
		return fmt.Sprintf("#%d: %s's approval went", row.Number, login), nil
	}
	return fmt.Sprintf("#%d approved by %s", row.Number, login), nil
}

// changeRequested starts the Engineer on a review that asks for changes (D153): the review body
// and the comments it made on lines of the diff are recorded for the pull request's head, and a
// fix starts once per head. "" when nothing followed from the review.
func (s *Service) changeRequested(ctx context.Context, repo dbq.Repo, pr dbq.PullRequest, e *github.PullRequestReviewEvent, login string) (string, error) {
	if pr.WorkItemID == nil || pr.State != enum.PullOpen || !strings.HasPrefix(pr.HeadBranch, engineer.BranchPrefix) {
		return "", nil
	}
	// The review was made against an older commit, which isn't the pull request's head any more.
	if commit := e.GetReview().GetCommitID(); commit != "" && commit != pr.HeadSha {
		return "", nil
	}
	if s.app == nil {
		return fmt.Sprintf("#%d: %s asked for changes; a GitHub App would send the Engineer to address them", pr.Number, login), nil
	}
	comments, err := s.reviewComments(ctx, repo, pr, e.GetReview().GetID())
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(comments)
	if err != nil {
		return "", err
	}
	row, err := s.q.UpsertPullRequestChangeRequest(ctx, dbq.UpsertPullRequestChangeRequestParams{
		PullRequestID: pr.ID, HeadSha: pr.HeadSha, ReviewID: e.GetReview().GetID(), Reviewer: login,
		Body: e.GetReview().GetBody(), Comments: raw,
	})
	if err != nil {
		return "", err
	}
	run, why, err := s.engineer.StartReviewFix(ctx, row.ID)
	if err != nil {
		return "", err
	}
	if run != nil {
		s.notice(ctx, pr, noticeReview, reviewNotice(pr, login))
		return fmt.Sprintf("#%d: %s asked for changes; the Engineer addresses them", pr.Number, login), nil
	}
	if row.RunID != nil {
		// A fix runs already: the notice, where there is one, says who asked in the end (D153).
		if pr.ChangeRequestNoticeCommentID != 0 {
			s.notice(ctx, pr, noticeReview, reviewNotice(pr, login))
		}
		return fmt.Sprintf("#%d: %s asked for changes; a fix runs already", pr.Number, login), nil
	}
	if why != "" {
		s.log.Info("github: requested changes, no fix started", "pull", pr.Number, "why", why)
	}
	return fmt.Sprintf("#%d: %s asked for changes", pr.Number, login), nil
}

// reviewComments are the comments a review made on lines of the pull request's diff, on the
// read-only token. None where the App isn't installed.
func (s *Service) reviewComments(ctx context.Context, repo dbq.Repo, pr dbq.PullRequest, reviewID int64) ([]githubapp.ReviewComment, error) {
	r, ok := s.app.Covers(repo.Remote)
	if !ok {
		return nil, nil
	}
	return s.app.ReviewComments(ctx, r, int(pr.Number), reviewID)
}

// clearReviewNotice takes the review notice off a pull request: a person's approval answered the
// requested changes (D153). A notice that is gone already is no error.
func (s *Service) clearReviewNotice(ctx context.Context, pr dbq.PullRequest) error {
	if pr.ChangeRequestNoticeCommentID == 0 || s.app == nil {
		return nil
	}
	repo, err := s.runs.Repo(ctx, pr.RepoID)
	if err != nil {
		return err
	}
	if r, ok := s.app.Covers(repo.Remote); ok {
		if err := s.app.DeleteComment(ctx, r, pr.ChangeRequestNoticeCommentID); err != nil {
			return err
		}
	}
	return s.q.SetChangeRequestNoticeComment(ctx, dbq.SetChangeRequestNoticeCommentParams{ID: pr.ID, CommentID: 0})
}

// record stores a pull request as GitHub describes it. One from a branch Zunft pushed for a task
// carries that task's change, whoever opened it: where a person opens the pull requests (D124),
// this is how the task gets its own. Only a branch of the repository itself counts: a fork can
// have a branch of any name.
func (s *Service) record(ctx context.Context, repoID uuid.UUID, p *github.PullRequest) (dbq.PullRequest, error) {
	state := enum.PullOpen
	if p.GetState() == "closed" {
		state = enum.PullClosed
		if p.GetMerged() {
			state = enum.PullMerged
		}
	}
	var task *uuid.UUID
	if head, base := p.GetHead().GetRepo(), p.GetBase().GetRepo(); head != nil && base != nil && head.GetID() == base.GetID() {
		own, err := s.q.OwnPushedBranch(ctx, dbq.OwnPushedBranchParams{RepoID: repoID, Branch: p.GetHead().GetRef()})
		switch {
		case err == nil:
			task = &own.WorkItemID
		case !errors.Is(err, pgx.ErrNoRows):
			return dbq.PullRequest{}, err
		}
	}
	return s.q.UpsertPullRequest(ctx, dbq.UpsertPullRequestParams{
		RepoID: repoID, Number: int32(p.GetNumber()), Url: p.GetHTMLURL(), Title: p.GetTitle(),
		HeadBranch: p.GetHead().GetRef(), BaseBranch: p.GetBase().GetRef(), HeadSha: p.GetHead().GetSHA(),
		State: state, Draft: p.GetDraft(), Author: p.GetUser().GetLogin(), WorkItemID: task,
	})
}

// Prune deletes events older than 30 days.
func (s *Service) Prune(ctx context.Context) (int64, error) {
	return s.q.DeleteOldGitHubEvents(ctx)
}
