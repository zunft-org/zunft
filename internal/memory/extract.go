package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// extractMarker is the line Zunft's memory service puts in every extraction call. The scripted
// fake model recognises extraction by it, so a provider or prompt rephrasing can't silently
// change what dev and CI see: without the marker, an extraction call would get the plain
// default instead of one fact.
const extractMarker = "zunft-memory-extract"

// extractRequest is the extraction call, as one JSON body for the model proxy's chat endpoint.
// The whole instruction lives in the user message, with the text under "## New Messages": the
// fake model reads exactly that section (internal/llm/fake.go, memoryNewMessages). A person's
// text (Verbatim) never goes through extraction and is stored as written.
func extractRequest(text string) []byte {
	prompt := `You are Zunft's memory. Extract the durable facts from the new messages: what the team should still know about its services, repositories, tools, conventions and ways of working in three months.

Write each fact so it makes sense on its own, in plain technical language. Keep names, commands, paths and identifiers exactly as written. Do not describe the speaker ("The user ..."); state the fact itself. Skip greetings, questions, transient details and anything that is not a lasting fact. Never keep secrets, credentials or personal data. ` + extractMarker + ` is not a fact.

Reply with a JSON object only: {"facts":["fact one","fact two"]}. If nothing is worth keeping, reply {"facts":[]}.

## New Messages
` + text
	req := map[string]any{
		"messages": []any{
			map[string]any{"role": "user", "content": prompt},
		},
		"response_format": map[string]any{"type": "json_object"},
	}
	b, _ := json.Marshal(req)
	return b
}

// ExtractRequest is the extraction call's body, for the model proxy's chat endpoint: the
// wiring sends it with a service caller and hands the answer to ExtractReply.
func ExtractRequest(text string) []byte { return extractRequest(text) }

// ExtractReply reads the facts from an extraction answer.
func ExtractReply(body []byte) ([]string, error) { return parseFacts(body) }

// parseFacts reads the model's answer to an extraction call: a JSON object with a "facts"
// array of strings. The {"memory":[...]} shape of extraction prompts that preceded this one is
// accepted too. An answer that isn't JSON, or holds no facts, is not an error: the caller
// keeps the text as one fact rather than storing nothing (the raw-text fallback).
func parseFacts(body []byte) ([]string, error) {
	var out struct {
		Facts  []string `json:"facts"`
		Memory []struct {
			Text string `json:"text"`
		} `json:"memory"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("memory extraction: the model didn't answer JSON: %w", err)
	}
	facts := make([]string, 0, len(out.Facts)+len(out.Memory))
	for _, f := range out.Facts {
		if f = strings.TrimSpace(f); f != "" {
			facts = append(facts, f)
		}
	}
	for _, m := range out.Memory {
		if m.Text = strings.TrimSpace(m.Text); m.Text != "" {
			facts = append(facts, m.Text)
		}
	}
	return facts, nil
}

var errParse = errors.New("memory extraction: the model didn't answer JSON")
