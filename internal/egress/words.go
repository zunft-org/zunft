package egress

import (
	"bufio"
	"compress/gzip"
	"embed"
	"strings"
	"sync"
	"unicode"
)

// The 50,000 most frequent English and German words (words/NOTICE.md), to tell internal names
// made of ordinary words from distinctive ones (D79).
//
//go:embed words/*.txt.gz
var wordFiles embed.FS

var dictionary = sync.OnceValue(func() map[string]bool {
	words := make(map[string]bool, 100000)
	for _, name := range []string{"words/en.txt.gz", "words/de.txt.gz"} {
		f, err := wordFiles.Open(name)
		if err != nil {
			panic("egress: " + err.Error()) // embedded: can't happen
		}
		z, err := gzip.NewReader(f)
		if err != nil {
			panic("egress: " + err.Error())
		}
		s := bufio.NewScanner(z)
		for s.Scan() {
			if w := normalize(s.Text()); w != "" {
				words[w] = true
			}
		}
		_ = f.Close()
	}
	return words
})

// ordinaryWords: every word of the name is a common English or German word, without digits:
// Ledger, cluster-management, hello-world-service. k8s-agents, gitops-demo and opsdeck aren't.
func ordinaryWords(name string) bool {
	words := strings.Fields(normalize(name))
	if len(words) == 0 {
		return false
	}
	dict := dictionary()
	for _, w := range words {
		if !dict[w] || strings.ContainsFunc(w, unicode.IsDigit) {
			return false
		}
	}
	return true
}

// allWords reports whether s reads as ordinary words when split on upper-case and digit
// boundaries: "SecurityAdvisory" reads "security advisory", "throughout" is a word, while
// "c2VjcmV0" doesn't split into words. The encoded-data check uses it to spare names that
// happen to be valid base64.
func allWords(s string) bool {
	var words []string
	var b strings.Builder
	prevLower := false
	appendWord := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	for _, r := range s {
		switch {
		case unicode.IsDigit(r):
			appendWord()
			prevLower = false
		case unicode.IsUpper(r):
			if prevLower {
				appendWord()
			}
			b.WriteRune(unicode.ToLower(r))
			prevLower = false
		default:
			b.WriteRune(r)
			prevLower = true
		}
	}
	appendWord()
	if len(words) == 0 {
		return false
	}
	dict := dictionary()
	for _, w := range words {
		if !dict[w] {
			return false
		}
	}
	return true
}
