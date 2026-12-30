package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"zunft/internal/qa"
)

// registerPulls is what Zunft can do with the pull requests it noticed but doesn't review on
// its own: the waiting queue of a bot's pull requests, and the start of their reviews.
func registerPulls(a huma.API, s *server) {
	tags := []string{"Pull requests"}
	register(a, huma.Operation{
		OperationID: "list-awaiting-bot-reviews", Method: http.MethodGet, Path: "/api/pulls/awaiting-review",
		Summary:     "Pull requests a bot opened that wait for a review",
		Description: "A bot's pull request is noticed but not reviewed on its own: QA reviews it once a person starts it here (D155). Each has no review Zunft posted yet, or one of an older commit.",
		Tags:        tags, Security: sessionOnly,
	}, func(ctx context.Context, in *ListInput) (*Out[[]qa.AwaitingPull], error) {
		if _, err := requireUser(ctx); err != nil {
			return nil, err
		}
		return out(s.qa.ListAwaitingPulls(ctx, in.Limit))
	})
	register(a, huma.Operation{
		OperationID: "start-pull-review", Method: http.MethodPost, Path: "/api/pulls/{id}/review",
		Summary:     "Start the review of a pull request a bot opened",
		Description: "The review is planned like any review, at the pull request's current head; starting it again reviews the commits that came since (D146).",
		Tags:        tags, Security: sessionOnly,
	}, func(ctx context.Context, in *IDPath) (*Out[qa.ReviewRequest], error) {
		u, err := requireUser(ctx)
		if err != nil {
			return nil, err
		}
		return out(s.qa.StartPullReview(ctx, u, in.ID))
	})
}
