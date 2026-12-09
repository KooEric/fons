package mcp

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// definitionsMax bounds one definitions reply.
const definitionsMax = 6000

// definitionsTop is how many tables a search returns at most.
const definitionsTop = 3

// definitionsNear is how close to the best score another match must come to be returned:
// "net revenue" returns net_revenue_monthly, not every revenue_by_* report beside it.
const definitionsNear = 0.7

// stopWords are left out of a search: they say nothing about which table is meant.
var stopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an and are as at be by did do does for from give had has have how
		in is it its many much of on or our per rounded round the their there this to was we were what
		when which who with year years month months day days total number count nearest dollar one two
		percent percentage rate show list top most best highest lowest each all`) {
		stopWords[w] = true
	}
}

// words splits text into lower-case search words: `net_revenue_monthly` gives net, revenue, monthly.
func words(text string) []string {
	f := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := f[:0]
	for _, w := range f {
		if len(w) < 2 || stopWords[w] {
			continue
		}
		out = append(out, stem(w))
	}
	return out
}

// stem drops a plural ending so `buyers` finds `buyer`.
func stem(w string) string {
	switch {
	case len(w) > 4 && strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss"):
		return w[:len(w)-1]
	}
	return w
}

// definitions answers the definitions tool: the named tables, or the tables whose names,
// comments and SQL best match the search words.
func (c *Context) definitions(names, search string) (string, error) {
	if c == nil || len(c.Blocks) == 0 {
		return "", fmt.Errorf("no definitions were loaded; start fons mcp with --context from arche 1.8 or later")
	}
	var picked []Block
	var unknown []string
	for _, n := range strings.Split(names, ",") {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		found := false
		for _, b := range c.Blocks {
			name := strings.ToLower(b.Name)
			if name == n || strings.HasSuffix(name, "."+n) {
				picked = appendBlock(picked, b)
				found = true
			}
		}
		if !found {
			unknown = append(unknown, n)
		}
	}
	if strings.TrimSpace(search) != "" {
		for _, b := range c.search(search) {
			picked = appendBlock(picked, b)
		}
	}
	var out strings.Builder
	for _, b := range picked {
		if out.Len()+len(b.Text) > definitionsMax && out.Len() > 0 {
			fmt.Fprintf(&out, "(more matched; ask for them by name)\n")
			break
		}
		out.WriteString(b.Text + "\n")
	}
	if len(unknown) > 0 {
		fmt.Fprintf(&out, "No table named %s in the repository's SQL.\n", strings.Join(unknown, ", "))
	}
	if len(picked) == 0 && len(unknown) == 0 {
		out.WriteString("Nothing in the repository's SQL matches; the question may need no company definition.\n")
	}
	return strings.TrimSpace(out.String()), nil
}

func appendBlock(list []Block, b Block) []Block {
	for _, have := range list {
		if have.Name == b.Name {
			return list
		}
	}
	return append(list, b)
}

// search ranks blocks by the search words they hold, rarer words counting more (IDF): a word in
// the table's name or a column alias counts three times, in its comments or column expressions
// twice, elsewhere in its SQL once. Only blocks near the best score are returned, so a
// word every model shares does not drown the one model the question is about.
func (c *Context) search(query string) []Block {
	var terms []string
	for t := range set(words(query)) {
		terms = append(terms, t)
	}
	if len(terms) == 0 {
		return nil
	}
	type doc struct {
		name, note, body map[string]bool
	}
	docs := make([]doc, len(c.Blocks))
	df := map[string]int{}
	for i, b := range c.Blocks {
		named := words(b.Name)
		for _, alias := range aliases(b.Text) {
			named = append(named, words(alias)...)
		}
		docs[i] = doc{set(named), set(words(note(b.Text) + " " + line(b.Text, "columns:"))), set(words(b.Text))}
		for w := range docs[i].body {
			df[w]++
		}
		for w := range docs[i].name {
			if !docs[i].body[w] {
				df[w]++
			}
		}
	}
	n := float64(len(c.Blocks))
	type hit struct {
		i     int
		score float64
	}
	var hits []hit
	for i, d := range docs {
		score := 0.0
		for _, t := range terms {
			idf := math.Log(1 + n/float64(1+df[t]))
			switch {
			case d.name[t]:
				score += 3 * idf
			case d.note[t]:
				score += 2 * idf // comments and column expressions
			case d.body[t]:
				score += idf
			}
		}
		if score > 0 {
			hits = append(hits, hit{i, score})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].score > hits[b].score })
	var out []Block
	for k, h := range hits {
		if k >= definitionsTop || h.score < hits[0].score*definitionsNear {
			break
		}
		out = append(out, c.Blocks[h.i])
	}
	return out
}

// note is the block's `note:` line, the SQL's own comments: a word there says what the
// table means, not only which column it touches.
func note(text string) string { return line(text, "note:") }

// line is the rest of the block's first line that starts with prefix.
func line(text, prefix string) string {
	for _, l := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), prefix); ok {
			return rest
		}
	}
	return ""
}

var aliasRE = regexp.MustCompile(`(?i)\bas\s+"?([a-z_][a-z0-9_]*)"?\s*(?:;|$)`)

// aliases are the names the block's columns are given (`... AS item_revenue`): the terms the
// table defines, which count like words of its name.
func aliases(text string) []string {
	var out []string
	for _, item := range strings.Split(line(text, "columns:"), ";") {
		if m := aliasRE.FindStringSubmatch(strings.TrimSpace(item)); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

func set(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, w := range list {
		m[w] = true
	}
	return m
}
