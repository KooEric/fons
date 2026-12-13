package guard

import (
	"fmt"
	"strings"

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/engine"
)

// checkMasked keeps a policy's masked columns masked. Results are masked by column name,
// so a query may name a masked column only as a plain item of a select list, where it
// keeps its name. Filtering, joining, computing on or renaming it is refused, and so are
// the SQL forms that can rename columns without naming them (column aliases on a table or
// a CTE, RENAME/REPLACE/COLUMNS on *, PIVOT, a whole row as a value, a column by position).
// Inside a subquery used as a value (scalar, IN, EXISTS, ARRAY) the result column takes
// another name, so there a masked column may not be named at all. The same holds inside
// UNION, INTERSECT and EXCEPT: a later branch's columns take the first branch's names, and
// INTERSECT/EXCEPT test values, so a set operation may run only when none of its branches
// names a masked column or uses *, which could bring one in.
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
	names  map[string]bool // table names and aliases: a reference to one is a whole row
	source string
	err    error
	inExpr int // depth of subqueries used as values, where no masked column may be named
	inSet  int // depth of set operations (UNION, INTERSECT, EXCEPT), the same, and no *
	// byPosition allows ORDER BY 1 or ALL in the SELECT being walked: its select list has
	// no * and no masked column, so a position can only point at a column that is not masked.
	byPosition bool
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
		// Table references only: a subquery used as a value (EXISTS (...) AS has_action)
		// is an expression, has a class, and its alias names a value, not a row.
		switch x["type"] {
		case "BASE_TABLE", "SUBQUERY", "TABLE_FUNCTION", "JOIN", "PIVOT":
			if x["class"] != nil {
				break
			}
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
		m.inSet++
		saved := m.byPosition
		m.byPosition = false
		for _, c := range x {
			m.walk(c)
		}
		m.byPosition = saved
		m.inSet--
		return
	case "PIVOT":
		m.fail("PIVOT and UNPIVOT are not allowed while columns are masked")
		return
	}
	if aliases, ok := x["column_name_alias"].([]any); ok && len(aliases) > 0 {
		m.fail("renaming a table's columns (AS t(a, b)) is not allowed while columns are masked")
		return
	}
	if aliases, ok := x["aliases"].([]any); ok && len(aliases) > 0 && (x["query"] != nil || x["query_node"] != nil) {
		m.fail("renaming a CTE's columns (WITH c(a, b) AS ...) is not allowed while columns are masked")
		return
	}
	if using, ok := x["using_columns"].([]any); ok {
		for _, u := range using {
			if c, _ := u.(string); m.masked[strings.ToLower(c)] {
				m.fail("column %s is masked; it may not be joined on (USING)", c)
				return
			}
		}
	}
	if x["class"] == "POSITIONAL_REFERENCE" {
		m.fail("columns by position (#1) are not allowed while columns are masked")
		return
	}
	if x["type"] == "ORDER_MODIFIER" {
		orders, _ := x["orders"].([]any)
		for _, o := range orders {
			om, _ := o.(map[string]any)
			e, _ := om["expression"].(map[string]any)
			if e["class"] == "CONSTANT" || e["class"] == "STAR" {
				if !m.byPosition {
					m.fail("ORDER BY a position or ALL is not allowed while columns are masked; order by column names")
					return
				}
				continue
			}
			m.walk(o)
		}
		return
	}
	if x["class"] == "SUBQUERY" {
		m.inExpr++
		for _, c := range x {
			m.walk(c)
		}
		m.inExpr--
		return
	}
	if x["class"] == "STAR" && m.inSet > 0 && m.inExpr == 0 {
		m.fail("* inside UNION, INTERSECT or EXCEPT is not allowed while columns are masked; name the columns")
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
				if m.inSet > 0 {
					m.fail("column %s is masked; it may not be named inside UNION, INTERSECT or EXCEPT", last)
					return
				}
				m.fail("column %s is masked; it may only be selected as it is, not filtered, computed on or renamed", last)
				return
			}
			if m.names[strings.ToLower(last)] {
				m.fail("%s is a whole row, which would show masked columns", last)
				return
			}
		}
	}
	if x["type"] == "SELECT_NODE" {
		items, _ := x["select_list"].([]any)
		saved := m.byPosition
		m.byPosition = m.inSet == 0 && !m.showsMaskedOrStar(items)
		for k, c := range x {
			if k != "select_list" {
				m.walk(c)
			}
		}
		m.byPosition = saved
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

// showsMaskedOrStar reports a select list with a * or a masked column anywhere in it.
func (m *maskWalk) showsMaskedOrStar(items []any) bool {
	found := false
	var look func(v any)
	look = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, c := range x {
				look(c)
			}
		case map[string]any:
			if x["class"] == "STAR" {
				found = true
				return
			}
			if x["class"] == "COLUMN_REF" {
				names, _ := x["column_names"].([]any)
				if len(names) > 0 {
					last, _ := names[len(names)-1].(string)
					if m.masked[strings.ToLower(last)] {
						found = true
						return
					}
				}
			}
			for _, c := range x {
				look(c)
			}
		}
	}
	look(items)
	return found
}

// plainMasked reports a select item that is a masked column kept under its own name.
func (m *maskWalk) plainMasked(v any) bool {
	x, ok := v.(map[string]any)
	if !ok || m.inExpr > 0 || m.inSet > 0 || x["class"] != "COLUMN_REF" {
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
