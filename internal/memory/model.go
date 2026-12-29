package memory

import "context"

// EmbedFunc embeds texts into vectors for Zunft's own memory service (the model proxy's
// embedding endpoint, in process). Nil on a worker, which never stores or searches memory; a
// nil model makes Propose and Search fail clearly instead of storing unsearchable text.
type EmbedFunc func(ctx context.Context, texts []string) ([][]float32, error)

// ExtractFunc turns text into the facts worth keeping (the model proxy's chat endpoint, in
// process). Nil on a worker, like EmbedFunc.
type ExtractFunc func(ctx context.Context, text string) ([]string, error)

// WithModel gives the service the model calls: embedding for new and searched text, and the
// extraction that turns an agent's or tool's text into facts. The server wires it once its
// model proxy exists; the worker never calls Propose or Search and so never needs it.
func (s *Service) WithModel(embed EmbedFunc, extract ExtractFunc) *Service {
	s.embed, s.extract = embed, extract
	return s
}

// Ready reports whether the service can add and search memory: the model is wired.
func (s *Service) Ready() bool { return s.embed != nil && s.extract != nil }

func (s *Service) requireModel() error {
	if s.embed == nil || s.extract == nil {
		return errNoModel
	}
	return nil
}
