package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Embed computes embeddings for one of Zunft's own services, in process: through the same
// record as calls over HTTP. Embedding calls take no slot at the gate (they run on their own
// model), so this returns one vector per input or an error.
func (p *Proxy) Embed(ctx context.Context, caller Caller, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	req, err := json.Marshal(map[string]any{"input": texts})
	if err != nil {
		return nil, err
	}
	w := &recorder{header: http.Header{}, status: http.StatusOK}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/embeddings", bytes.NewReader(req))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	p.forward(w, r, caller, "embeddings")
	if w.status != http.StatusOK {
		return nil, fmt.Errorf("embedding call: %d: %s", w.status, strings.TrimSpace(upstreamMessage(w.body.Bytes())))
	}
	var res struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.body.Bytes(), &res); err != nil {
		return nil, fmt.Errorf("embedding call: %w", err)
	}
	if len(res.Data) != len(texts) {
		return nil, fmt.Errorf("embedding call: got %d vectors for %d inputs", len(res.Data), len(texts))
	}
	out := make([][]float32, len(res.Data))
	for i, d := range res.Data {
		if len(d.Embedding) == 0 {
			return nil, fmt.Errorf("embedding call: input %d came back empty", i)
		}
		out[i] = d.Embedding
	}
	return out, nil
}
