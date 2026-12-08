// Package sqltext looks at SQL text without running it: how many statements it holds,
// and which keywords appear outside quotes and comments.
package sqltext

import (
	"regexp"
	"strings"
)

// Split splits on semicolons outside quotes and comments. Comments are dropped.
func Split(q string) []string {
	var parts []string
	var b strings.Builder
	for i := 0; i < len(q); i++ {
		c := q[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for j < len(q) {
				if q[j] == c {
					if j+1 < len(q) && q[j+1] == c {
						j += 2
						continue
					}
					break
				}
				j++
			}
			b.WriteString(q[i:min(j+1, len(q))])
			i = j
		case c == '-' && i+1 < len(q) && q[i+1] == '-':
			for i < len(q) && q[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case c == '/' && i+1 < len(q) && q[i+1] == '*':
			end := strings.Index(q[i+2:], "*/")
			if end < 0 {
				i = len(q)
			} else {
				i += end + 3
			}
			b.WriteByte(' ')
		case c == ';':
			parts = append(parts, b.String())
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	return append(parts, b.String())
}

// Count counts the non-empty statements in q, the way Split cuts them.
func Count(q string) int {
	n := 0
	for _, part := range Split(q) {
		if strings.TrimSpace(part) != "" {
			n++
		}
	}
	return n
}

var quoted = regexp.MustCompile("'(?:[^']|'')*'|\"(?:[^\"]|\"\")*\"|`(?:[^`]|``)*`")

// Words returns the lower-case bare words of q, with comments, string literals and
// quoted identifiers removed, so a word inside 'text' or "a name" never counts.
func Words(q string) []string {
	var out []string
	for _, part := range Split(q) {
		part = quoted.ReplaceAllString(part, " ")
		for _, w := range wordRe.FindAllString(part, -1) {
			out = append(out, strings.ToLower(w))
		}
	}
	return out
}

var wordRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_$]*`)
