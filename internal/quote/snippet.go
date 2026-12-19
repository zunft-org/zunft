package quote

import "strings"

// Snippet is the lines around a line, each cut to a readable length, for a record to show the
// code it is about. Line numbers start at 1.
func Snippet(lines []string, line int) (string, int) {
	const around, width = 3, 240
	if line < 1 || line > len(lines) {
		return "", 0
	}
	from, to := max(1, line-around), min(len(lines), line+around)
	out := make([]string, 0, to-from+1)
	for _, l := range lines[from-1 : to] {
		l = strings.TrimRight(l, "\r")
		if r := []rune(l); len(r) > width {
			l = string(r[:width]) + " …"
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n"), from
}
