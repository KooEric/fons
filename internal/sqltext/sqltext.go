// Package sqltext looks at SQL text without running it: how many statements it holds,
// and which keywords appear outside quotes and comments.
package sqltext

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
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

// ErrNotReadOnly is returned for anything but one read-only statement.
var ErrNotReadOnly = errors.New("only one read-only statement (SELECT, WITH, SHOW, DESCRIBE or EXPLAIN) is allowed")

var leading = []string{"select", "with", "show", "describe", "desc", "explain", "values", "table"}

// Words that change data, schema or grants, or write files. Any of them outside quotes
// and comments refuses the query, even inside a WITH, a subquery or EXPLAIN ANALYZE.
// Transaction and session statements (BEGIN, SET, ...) are already refused because the
// statement must start with a read-only keyword.
var writes = []string{
	"insert", "update", "delete", "merge", "upsert", "create", "drop", "alter", "truncate",
	"rename", "grant", "revoke", "copy", "unload", "into", "call", "execute", "prepare",
	"deallocate", "refresh", "vacuum", "analyze",
}

// CheckReadOnly accepts exactly one statement that starts with a read-only keyword and has
// no writing keyword anywhere. The READ ONLY transaction is the second line of defence.
func CheckReadOnly(q string) error {
	if Count(q) != 1 {
		return ErrNotReadOnly
	}
	words := Words(q)
	if len(words) == 0 || !slices.Contains(leading, words[0]) {
		return ErrNotReadOnly
	}
	for _, w := range words {
		if slices.Contains(writes, w) {
			return fmt.Errorf("%w (found %s)", ErrNotReadOnly, strings.ToUpper(w))
		}
	}
	return nil
}
