package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"zunft/internal/cases"
)

type proposalIn struct {
	Action string `json:"action" jsonschema:"What to ask: stop — the case isn't needed any more, and nothing should work on it; rescope — the case's plan doesn't fit the work, and the Architect should revise it"`
	Reason string `json:"reason" jsonschema:"Why, for the engineer who decides: at most 800 characters"`
}

type proposalOut struct {
	Proposal *cases.Proposal `json:"proposal,omitempty"`
}

// addProposalTool offers a run a voice on its own case: propose that the case should stop, or
// that its plan should be changed because the work found a repository it doesn't cover (D148).
// It does not end the run, and it never closes anything or revises anything by itself: the
// proposal is a decision a person settles. Every run of an open case can call it; one open
// proposal per case.
func (s *runServer) addProposalTool(srv *mcp.Server) {
	if s.src == nil || s.src.Cases == nil {
		return
	}
	addTool(srv, &mcp.Tool{
		Name: "propose_case",
		Description: "Propose, for the case your run belongs to, that it should stop (its work is not needed any more — already done, superseded, or a plan that no longer fits), or that its plan should be revised (rescope: its work needs a change in a repository the plan doesn't cover). " +
			"One open proposal per case, and a person decides it: accepting a stop closes the case with your reason, accepting a rescope asks the Architect to revise the plan, and a decision to keep it going is told to the case's runs so nobody asks again. " +
			"The call doesn't end your run: submit your work (or none) as you otherwise would.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in proposalIn) (*mcp.CallToolResult, proposalOut, error) {
		run, rerr := s.runOf(ctx, req)
		if rerr != nil {
			return nil, proposalOut{}, rerr
		}
		prop, err := s.src.Cases.Propose(ctx, run, cases.ProposeInput{Action: in.Action, Reason: in.Reason})
		out := proposalOut{}
		if err == nil {
			out.Proposal = &prop
		}
		s.record(ctx, run, "propose_case", in, out, err)
		return nil, out, userError(err)
	})
}
