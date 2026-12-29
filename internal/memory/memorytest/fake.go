// Package memorytest provides a fake model for tests, so memory runs without the real model:
// deterministic bag-of-words embeddings that make texts sharing words similar, and an
// extraction that keeps the text as written.
package memorytest

import (
	"context"
	"math"
	"strings"
	"unicode"
)

// Dim is the embedding dimension, the memory column's vector(1024).
const Dim = 1024

// Model is the fake model: Embed and Extract.
type Model struct {
	// Sentences breaks extraction into one fact per sentence; by default the text is kept
	// as one fact.
	Sentences bool
	// DropFacts makes Extract return nothing, so the service stores the text as one fact
	// (its raw-text fallback).
	DropFacts bool
}

func New() *Model { return &Model{} }

// Embed embeds each text as a unit vector over its distinct words: every word owns a
// dimension (a hash of the word), so two texts are close exactly when they share words.
// Identical texts have cosine 1, texts sharing a few words a cosine of
// shared-words/√(wordsA·wordsB), disjoint texts 0.
func (m *Model) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = bag(t)
	}
	return out, nil
}

// Extract returns the text as one fact, or one per sentence when the model says so; with
// DropFacts it returns nothing and the service falls back to the raw text.
func (m *Model) Extract(_ context.Context, text string) ([]string, error) {
	switch {
	case m.DropFacts:
		return nil, nil
	case m.Sentences:
		return splitSentences(text), nil
	default:
		return []string{text}, nil
	}
}

// bag is the embedding: each distinct word sets one dimension, the vector then normalized.
func bag(text string) []float32 {
	v := make([]float32, Dim)
	n := 0
	for _, w := range words(text) {
		if v[h(w)%Dim] == 0 {
			n++
		}
		v[h(w)%Dim] = 1
	}
	if n == 0 {
		return v // a wordless text embeds nowhere: it matches nothing
	}
	norm := float32(math.Sqrt(float64(n)))
	for i := range v {
		v[i] /= norm
	}
	return v
}

// splitSentences cuts a text into its sentences, a fact each.
func splitSentences(text string) []string {
	parts := strings.FieldsFunc(text, func(r rune) bool { return r == '.' || r == ';' || r == '!' || r == '?' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		out = []string{text}
	}
	return out
}

// words splits text into its distinct lower-case words of at least two letters or digits.
func words(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len([]rune(w)) >= 2 && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// h is FNV-1a, the word's dimension: the same word hashes to the same dimension everywhere.
func h(s string) uint32 {
	var v uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		v ^= uint32(s[i])
		v *= 16777619
	}
	return v
}
