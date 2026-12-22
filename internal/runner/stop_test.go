package runner

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A harness is stopped as soon as Zunft has the run's submission, so a harness that doesn't exit
// after its last answer doesn't idle the sandbox in "reporting" until its deadline.
func TestStopWhenSubmitted(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"submitted": calls.Add(1) >= 3})
	}))
	t.Cleanup(srv.Close)
	r := &runner{env: Env{URL: srv.URL}, http: &http.Client{Timeout: 5 * time.Second}, log: slog.Default()}
	ctx, stop := context.WithCancel(t.Context())
	r.stopWhenSubmitted(ctx, stop)
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the harness ran on although the run submitted")
	}
}

// A run that hasn't submitted keeps its harness: the watcher only reacts to the state server.
func TestStopWhenSubmittedKeepsUnsubmittedHarness(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"submitted": false})
	}))
	t.Cleanup(srv.Close)
	r := &runner{env: Env{URL: srv.URL}, http: &http.Client{Timeout: 5 * time.Second}, log: slog.Default()}
	ctx, stop := context.WithCancel(t.Context())
	r.stopWhenSubmitted(ctx, stop)
	select {
	case <-ctx.Done():
		t.Fatal("the harness stopped although the run hasn't submitted")
	case <-time.After(3 * time.Second):
	}
	stop() // the run's end stops the watcher
}
