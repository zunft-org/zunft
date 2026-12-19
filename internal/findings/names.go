package findings

import "strings"

// DetectorPrefix is how a finding's detector names the Auditor's category it came from
// ("auditor:" + category). Everywhere a detector is told apart from its source, this prefix is
// the boundary; the SQL that matches the Auditor's findings (fixes.sql) knows it too.
const DetectorPrefix = "auditor:"

// Category is what a finding is about: the Auditor's category for one of its findings, else the
// detector as it is.
func Category(detector string) string {
	return strings.TrimPrefix(detector, DetectorPrefix)
}

// Judgement statuses (D90): the status of a Compactor judgement, named so that no package spells
// them again.
const (
	// VerdictHolds: the Compactor says the finding holds in its own repository.
	VerdictHolds = "holds"
	// VerdictElsewhere: the finding is handled in a related repository (D88, D90).
	VerdictElsewhere = "elsewhere"
	// VerdictUnsure: the Compactor couldn't tell, or Zunft couldn't check the place it named.
	VerdictUnsure = "unsure"
	// StatusPending: a "handled elsewhere" that waits for an engineer.
	StatusPending = "pending"
	// StatusKept: an engineer said the finding holds after all (D94).
	StatusKept = "kept"
)

// SeverityRank orders severities, most severe first: high (and QA's blocker) before medium
// (major) before low (minor) before the rest; anything unknown sorts as most severe, so it leads
// rather than trailing the list.
func SeverityRank(s string) int {
	switch s {
	case "blocker", "high":
		return 0
	case "major", "medium":
		return 1
	case "minor", "low":
		return 2
	case "nit":
		return 3
	}
	return 0
}
