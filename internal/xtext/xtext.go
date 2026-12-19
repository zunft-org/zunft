// Package xtext is the backend's shared text helpers: cutting a text to fit a briefing, a
// transcript or a form (Short, Clip, ClipBytes), the length every run's briefing observes
// (BriefingCap), and the briefing variables every agent's brief shares (SetCommonBriefVars).
// The helpers are used from every package that shows text, so one semantics (runes or bytes,
// with or without an ellipsis) is defined once.
package xtext

import (
	"unicode/utf8"

	"zunft/internal/runs"
)

// Short is the first n runes of s, exactly as they are, without an ellipsis: the short form of
// a commit or an ID, which git refs and the UI carry as their first 8 characters.
func Short(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// Clip is s cut to at most n runes, with "…" where it cut something: how an excerpt or a
// briefing shows a longer text.
func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ClipBytes is s cut to at most n bytes, on a rune boundary, with "…" where it cut something:
// a limit in bytes (e.g. a web form's length) that must not split a rune.
func ClipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// Tail is the end of s, at most n bytes, with "…" where something of it was left off: how a
// long transcript or log shows its tail. It never splits a rune.
func Tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := len(s) - n + len("…")
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return "…" + s[cut:]
}

// BriefingCap is the most of one text a run's briefing shows, in characters: enough to answer
// a section of it, not so much that it crowds the work out.
const BriefingCap = 6000

// SetCommonBriefVars puts into a run's briefing what every agent's brief shares: the commit the
// run looks at (the head of the branch it starts from, as the runs core sees it), the
// repository's default branch, and what the run may read (D91), as runs.ReadsText lists it.
// The runs core knows these, but each agent's brief sets them where it fills the rest of the
// draft.
func SetCommonBriefVars(d *runs.Draft, base, defaultBranch, runsText string) {
	d.Vars["Commit"], d.Vars["DefaultBranch"] = base, defaultBranch
	d.Vars["Neighbours"] = runsText
}
