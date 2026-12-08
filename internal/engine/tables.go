package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Refs are what one statement reads.
type Refs struct {
	// Tables are dotted paths as written (orders, sales.orders, shop.public.orders),
	// without the names of common table expressions.
	Tables [][]string
	// Functions are the table functions it calls (read_parquet, postgres_query, ...).
	Functions []string
	// Shows are the SHOW statements it holds (SHOW TABLES, SHOW USERS, ...), by what they
	// show. They list what the engine holds without naming a table that can be checked.
	Shows []string
	// Tree is DuckDB's parse tree of the statement (json_serialize_sql), for finer checks.
	Tree any
}

// TablesIn reads one SQL statement with DuckDB's parser and returns the tables and table
// functions it reads. Nothing is run. SQL that DuckDB cannot parse (some engine-specific
// syntax) is an error, so a caller enforcing a policy can refuse it.
func (e *Engine) TablesIn(ctx context.Context, query string) (Refs, error) {
	var js string
	if err := e.db.QueryRowContext(ctx, "SELECT json_serialize_sql(?::VARCHAR)::VARCHAR", query).Scan(&js); err != nil {
		return Refs{}, fmt.Errorf("cannot read the tables of this query: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(js), &doc); err != nil {
		return Refs{}, fmt.Errorf("cannot read the tables of this query: %w", err)
	}
	if bad, _ := doc["error"].(bool); bad {
		msg, _ := doc["error_message"].(string)
		return Refs{}, fmt.Errorf("cannot read the tables of this query: %s", strings.TrimSpace(msg))
	}
	ctes := map[string]bool{}
	var found [][]string
	refs := Refs{Tree: doc["statements"]}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			if cm, ok := x["cte_map"].(map[string]any); ok {
				if list, ok := cm["map"].([]any); ok {
					for _, item := range list {
						if kv, ok := item.(map[string]any); ok {
							if k, ok := kv["key"].(string); ok {
								ctes[strings.ToLower(k)] = true
							}
						}
					}
				}
			}
			switch t, _ := x["type"].(string); t {
			case "BASE_TABLE":
				if p := tablePath(x); len(p) > 0 {
					found = append(found, p)
				}
			case "SHOW_REF":
				// DESCRIBE <table> carries its table as a subquery, walked below; a bare
				// SHOW <thing> does not.
				if x["query"] == nil {
					name, _ := x["table_name"].(string)
					refs.Shows = append(refs.Shows, strings.Trim(name, `"`))
				}
			case "TABLE_FUNCTION":
				if f, ok := x["function"].(map[string]any); ok {
					if n, _ := f["function_name"].(string); n != "" && !slices.Contains(refs.Functions, strings.ToLower(n)) {
						refs.Functions = append(refs.Functions, strings.ToLower(n))
					}
				}
			}
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(doc["statements"])
	seen := map[string]bool{}
	for _, p := range found {
		if len(p) == 1 && ctes[strings.ToLower(p[0])] {
			continue
		}
		key := strings.ToLower(strings.Join(p, "\x00"))
		if seen[key] {
			continue
		}
		seen[key] = true
		refs.Tables = append(refs.Tables, p)
	}
	return refs, nil
}

func tablePath(node map[string]any) []string {
	if q, ok := node["qualified_name"].(map[string]any); ok {
		if parts, ok := q["path"].([]any); ok && len(parts) > 0 {
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if s, ok := p.(string); ok && s != "" {
					out = append(out, s)
				}
			}
			return out
		}
	}
	var out []string
	for _, k := range []string{"catalog_name", "schema_name", "table_name"} {
		if s, _ := node[k].(string); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ParseTables is TablesIn on a small throwaway engine, for SQL that runs elsewhere.
func ParseTables(ctx context.Context, query string) (Refs, error) {
	e, err := Open(ctx, Options{MemoryLimit: "64MB", Threads: 1})
	if err != nil {
		return Refs{}, err
	}
	defer e.Close()
	return e.TablesIn(ctx, query)
}
