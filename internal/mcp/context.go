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
	// Blocks holds each table's definition on its own (arche 1.8 and later). When a
	// repository has too many to fit in Text, Text only names them and the agent fetches
	// the ones a question needs with the definitions tool.
	Blocks []Block `json:"blocks,omitempty"`
}

// Block is one table the repository's SQL builds, with its definition.
type Block struct {
	Name  string   `json:"name"`
	Reads []string `json:"reads"`
	Text  string   `json:"text"`
}

// contextFileMax bounds the whole file, blocks included.
const contextFileMax = 4 << 20

// ReadContext reads and checks a fons-context.json.
func ReadContext(path string) (*Context, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > contextFileMax {
		return nil, fmt.Errorf("%s: %d bytes, more than %d", path, info.Size(), contextFileMax)
	}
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
