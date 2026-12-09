package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// contextMax bounds the context text put into the instructions.
const contextMax = 8000

// Context is arche's fons-context.json: what the SQL in a repository says about the tables
// fons serves (which it reads, how it joins and filters them, how it computes columns).
type Context struct {
	Version int      `json:"version"`
	Repo    string   `json:"repo"`
	Commit  string   `json:"commit"`
	Tables  []string `json:"tables"` // <source>.<schema>.<table>
	Text    string   `json:"text"`
}

// ReadContext reads and checks a fons-context.json.
func ReadContext(path string) (*Context, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Context
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.Version != 1 {
		return nil, fmt.Errorf("%s: version %d is not one fons reads (1); run a newer arche or fons", path, c.Version)
	}
	if len(c.Text) > contextMax {
		return nil, fmt.Errorf("%s: the text is %d characters, more than %d", path, len(c.Text), contextMax)
	}
	return &c, nil
}

// narrow keeps the columns of the tables the code reads in a list_tables columns=true
// listing and shows only the names of the rest, so the hint stays short on a large source.
func (c *Context) narrow(source, listing string) string {
	used := map[string]bool{}
	for _, t := range c.Tables {
		if rest, ok := strings.CutPrefix(strings.ToLower(t), strings.ToLower(source)+"."); ok {
			used[rest] = true
		}
	}
	if len(used) == 0 {
		return listing
	}
	lines := strings.Split(listing, "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "table\t") {
		return listing
	}
	var kept, others []string
	for _, line := range lines[1:] {
		name, _, _ := strings.Cut(line, "\t")
		switch {
		case strings.HasPrefix(line, "("):
		case used[strings.ToLower(name)]:
			kept = append(kept, line)
		case name != "":
			others = append(others, name)
		}
	}
	out := lines[0] + "\n" + strings.Join(kept, "\n")
	if len(others) > 0 {
		out += "\nOther tables (describe them if needed): " + strings.Join(others, ", ")
	}
	return out
}
