package repocache

import (
	"context"
	"strings"

	"zunft/internal/quote"
	"zunft/internal/xtext"
)

// MaxEvidenceFile is the most of a file Zunft reads to check one piece of evidence, in bytes:
// every agent that keeps an agent's claim only where its file and line hold reads with this cap,
// so that a claim on a binary or a generated monolith fails instead of loading it whole.
const MaxEvidenceFile = 64 << 20

// Lines returns a file's lines at a commit, or an error when it can't be read. At most
// MaxEvidenceFile bytes are read, enough for any real source file.
func Lines(ctx context.Context, dir, rev, path string) ([]string, error) {
	b, err := ReadFile(ctx, dir, rev, path, MaxEvidenceFile)
	if err != nil {
		return nil, err
	}
	// A file that ends with a newline doesn't get a blank line of its own.
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), nil
}

// FindQuote is where a quote is in the lines, nearest to the line it cited: the line's number
// and its text, cut to a readable length. A quote not in the file, or a line past the file's
// end, is not found (0, "").
func FindQuote(lines []string, line int, q string) (int, string) {
	if q != "" {
		line = quote.Locate(lines, line, q)
	}
	if line < 1 || line > len(lines) {
		return 0, ""
	}
	return line, xtext.Clip(strings.TrimSpace(lines[line-1]), quoteExcerpt)
}

// quoteExcerpt is how much of the line a quote is on a briefing or a record shows.
const quoteExcerpt = 300
