package guard

import (
	"fmt"
	"strings"

	"github.com/KooEric/fons/internal/config"
	"github.com/KooEric/fons/internal/engine"
)

// checkMasked keeps a policy's masked columns masked. Results are masked by column name,
// so a query may name a masked column only as a plain item of a select list, where it
// keeps its name. Filtering, joining, computing on or renaming it is refused, and so are
// the SQL forms that can rename columns without naming them (UNION, column aliases on a
// table, RENAME/REPLACE/COLUMNS on *, PIVOT, a whole row as a value).
func checkMasked(refs engine.Refs, srcs []config.Entry) error {
	masked := map[string]bool{}
	for _, c := range config.MaskColumns(srcs...) {
		masked[strings.ToLower(strings.TrimSpace(c))] = true
	}
	if len(masked) == 0 {
		return nil
	}
	m := maskWalk{masked: masked, names: map[string]bool{}, source: strictestMask(srcs)}
	m.collectNames(refs.Tree)
	m.walk(refs.Tree)
	return m.err
}

type maskWalk struct {
	masked map[string]bool
	names  map[string]bool // table names and aliases: a bare reference to one is a whole row
	source string
	err    error
}

func (m *maskWalk) fail(format string, a ...any) {
	if m.err == nil {
		m.err = fmt.Errorf("policy of source %s: "+format, append([]any{m.source}, a...)...)
	}
}

func (m *maskWalk) collectNames(v any) {
	switch x := v.(type) {
	case []any:
		for _, c := range x {
			m.collectNames(c)
		}
	case map[string]any:
		switch x["type"] {
		case "BASE_TABLE", "SUBQUERY", "TABLE_FUNCTION", "JOIN", "PIVOT":
			if a, _ := x["alias"].(string); a != "" {
				m.names[strings.ToLower(a)] = true
			}
			if t, _ := x["table_name"].(string); t != "" {
				m.names[strings.ToLower(t)] = true
			}
		}
		for _, c := range x {
			m.collectNames(c)
		}
	}
}

func (m *maskWalk) walk(v any) {
	if m.err != nil {
		return
	}
	switch x := v.(type) {
	case []any:
		for _, c := range x {
			m.walk(c)
		}
	case map[string]any:
		m.node(x)
	}
}

func (m *maskWalk) node(x map[string]any) {
	switch x["type"] {
	case "SET_OPERATION_NODE":
		m.fail("UNION, INTERSECT and EXCEPT are not allowed while columns are masked")
		return
	case "PIVOT":
		m.fail("PIVOT and UNPIVOT are not allowed while columns are masked")
		return
	}
	if aliases, ok := x["column_name_alias"].([]any); ok && len(aliases) > 0 {
		m.fail("renaming a table's columns (AS t(a, b)) is not allowed while columns are masked")
		return
	}
	if x["class"] == "STAR" {
		if nonEmpty(x["rename_list"]) || nonEmpty(x["replace_list"]) || x["columns"] == true || x["expr"] != nil {
			m.fail("RENAME, REPLACE and COLUMNS() on * are not allowed while columns are masked")
			return
		}
	}
	if x["class"] == "COLUMN_REF" {
		names, _ := x["column_names"].([]any)
		if len(names) > 0 {
			last, _ := names[len(names)-1].(string)
			if m.masked[strings.ToLower(last)] {
				m.fail("column %s is masked; it may only be selected as it is, not filtered, computed on or renamed", last)
				return
			}
			if len(names) == 1 && m.names[strings.ToLower(last)] {
				m.fail("%s is a whole row, which would show masked columns", last)
				return
			}
		}
	}
	if x["type"] == "SELECT_NODE" {
		for k, c := range x {
			if k != "select_list" {
				m.walk(c)
			}
		}
		items, _ := x["select_list"].([]any)
		for _, it := range items {
			if m.plainMasked(it) {
				continue // shown under its own name, so the result masks it
			}
			m.walk(it)
		}
		return
	}
	for _, c := range x {
		m.walk(c)
	}
}

// plainMasked reports a select item that is a masked column kept under its own name.
func (m *maskWalk) plainMasked(v any) bool {
	x, ok := v.(map[string]any)
	if !ok || x["class"] != "COLUMN_REF" {
		return false
	}
	names, _ := x["column_names"].([]any)
	if len(names) == 0 {
		return false
	}
	last, _ := names[len(names)-1].(string)
	if !m.masked[strings.ToLower(last)] {
		return false
	}
	alias, _ := x["alias"].(string)
	return alias == "" || strings.EqualFold(alias, last)
}

func nonEmpty(v any) bool {
	switch x := v.(type) {
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return false
}

func strictestMask(srcs []config.Entry) string {
	for _, s := range srcs {
		if s.Policy != nil && len(s.Policy.Mask) > 0 {
			return s.Name
		}
	}
	return srcs[0].Name
}
