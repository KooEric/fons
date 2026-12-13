package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/engine"
	"github.com/Meerkatia/fons/internal/guard"
	"github.com/Meerkatia/fons/internal/remote"
)

// catalogDoc is what fons catalog --json prints: which tables each source holds, so other
// tools (arche, de-arsenal) can tell where a table named in code lives. Names only.
type catalogDoc struct {
	Version int             `json:"version"`
	Sources []catalogSource `json:"sources"`
}

type catalogSource struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Remote  bool     `json:"remote,omitempty"`
	Catalog string   `json:"catalog,omitempty"` // the default catalog (Trino, Presto) or database (Snowflake) of the names
	Schema  string   `json:"schema,omitempty"`  // the default schema: a bare table name in this source's SQL resolves here
	Tables  []string `json:"tables"`            // schema.table, the policy's denied tables left out
	Error   string   `json:"error,omitempty"`
}

func cmdCatalog(ctx context.Context, args []string, w io.Writer) error {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	rf := addRunFlags(fs)
	asJSON := fs.Bool("json", false, "print one JSON document")
	var schemas multiFlag
	fs.Var(&schemas, "schema", "only this schema and the source's default one (repeatable); default every schema, or a remote source's own")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	all, err := config.LoadAll()
	if err != nil {
		return fail(exitError, "%v", err)
	}
	var srcs []config.Entry
	if len(pos) == 0 {
		srcs = all
	} else {
		for _, n := range pos {
			s, err := config.Find(n)
			if err != nil {
				return fail(exitError, "%v", err)
			}
			srcs = append(srcs, s)
		}
	}
	trail.Command = "catalog"
	for _, s := range srcs {
		trail.Sources = append(trail.Sources, s.Name)
	}
	doc := catalogDoc{Version: 1, Sources: []catalogSource{}}
	failed := 0
	for _, s := range srcs {
		cs := listSource(ctx, rf, s, schemas)
		if cs.Error != "" {
			failed++
		}
		doc.Sources = append(doc.Sources, cs)
	}
	if *asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(doc); err != nil {
			return err
		}
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "SOURCE\tKIND\tTABLES\tNOTE")
		for _, s := range doc.Sources {
			note := s.Error
			if note == "" && len(s.Tables) > 0 {
				note = oneLine(strings.Join(s.Tables, ", "), 80)
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", s.Name, s.Kind, len(s.Tables), note)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if failed > 0 {
		return fail(exitProblem, "%d of %d sources could not be listed", failed, len(srcs))
	}
	return nil
}

// listSource lists one source's tables; a failure is kept in the entry, not returned.
func listSource(ctx context.Context, rf runFlags, s config.Entry, schemas []string) catalogSource {
	cs := catalogSource{Name: s.Name, Kind: s.Kind, Remote: config.IsRemote(s.Kind), Tables: []string{}}
	var names []string
	var err error
	if cs.Remote {
		names, cs.Catalog, cs.Schema, err = remoteTables(ctx, s, schemas)
	} else {
		names, err = localTables(ctx, rf, s, schemas)
		if s.Kind != config.KindFiles {
			cs.Schema = guard.DefaultSchema(s)
		}
	}
	if err != nil {
		cs.Error = remote.Redact(err, s).Error()
		return cs
	}
	for _, n := range names {
		full := n
		if cs.Remote {
			full = guard.RemoteName(s.Kind, cs.Catalog, cs.Schema, strings.Split(n, "."))
		}
		if s.Kind == config.KindFiles || guard.Table(s, full) == nil {
			cs.Tables = append(cs.Tables, n)
		}
	}
	slices.Sort(cs.Tables)
	cs.Tables = slices.Compact(cs.Tables)
	return cs
}

func localTables(ctx context.Context, rf runFlags, s config.Entry, schemas []string) ([]string, error) {
	if s.Kind == config.KindFiles {
		return []string{s.Name}, nil // a files source is one table, read by its name
	}
	if s.Kind == config.KindSQLite {
		// SQLite lists its own tables: through DuckDB one view that only SQLite can read
		// (julianday, date modifiers) made the whole list come back empty.
		return engine.SQLiteTables(ctx, s)
	}
	e, err := open(ctx, rf)
	if err != nil {
		return nil, err
	}
	defer e.Close()
	if err := e.Attach(ctx, s); err != nil {
		return nil, err
	}
	if len(schemas) > 0 {
		schemas = append(slices.Clone(schemas), guard.DefaultSchema(s))
	}
	q := fmt.Sprintf(`SELECT schema_name || '.' || table_name FROM duckdb_tables() WHERE database_name = %[1]s
UNION SELECT schema_name || '.' || view_name FROM duckdb_views() WHERE database_name = %[1]s AND NOT internal`, engine.Quote(s.Name))
	rows, err := e.DB().QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		if inSchemas(n, schemas) {
			out = append(out, n)
		}
	}
	return out, rows.Err()
}

func remoteTables(ctx context.Context, s config.Entry, schemas []string) ([]string, string, string, error) {
	c, err := remote.Open(s)
	if err != nil {
		return nil, "", "", err
	}
	defer c.Close()
	lists := slices.Clone(schemas)
	if len(lists) > 0 && c.Schema != "" && !slices.ContainsFunc(lists, func(x string) bool { return strings.EqualFold(x, c.Schema) }) {
		lists = append(lists, c.Schema) // a bare table name resolves to the default schema
	}
	if len(lists) == 0 {
		// Trino, Presto and Spark list one schema by default: a Hive metastore can hold thousands.
		def := ""
		if s.Kind != config.KindRedshift && s.Kind != config.KindSnowflake {
			def = c.Schema
		}
		lists = []string{def}
	}
	var out []string
	for _, schema := range lists {
		q, err := c.TablesSQL("", schema)
		if err != nil {
			return nil, "", "", err
		}
		rows, err := c.Run(ctx, q)
		if err != nil {
			return nil, "", "", err
		}
		names, err := tableNames(rows, schema, c.Schema)
		rows.Close()
		if err != nil {
			return nil, "", "", err
		}
		out = append(out, names...)
	}
	schema := c.Schema
	if s.Kind == config.KindSpark && schema == "" {
		schema = "default"
	}
	return out, c.Catalog, schema, nil
}

// tableNames reads a listing: a "table" column of schema.table, or Spark's SHOW TABLES
// (namespace, tableName, isTemporary).
func tableNames(rows *remote.Rows, schema, def string) ([]string, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	idx := func(name string) int {
		return slices.IndexFunc(cols, func(c string) bool { return strings.EqualFold(c, name) })
	}
	tableCol, nsCol, nameCol := idx("table"), idx("namespace"), idx("tableName")
	var out []string
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		switch {
		case tableCol >= 0:
			out = append(out, fmt.Sprint(vals[tableCol]))
		case nameCol >= 0:
			ns := schema
			if ns == "" {
				ns = def
			}
			if nsCol >= 0 {
				if v := fmt.Sprint(vals[nsCol]); v != "" && v != "<nil>" {
					ns = v
				}
			}
			if ns == "" {
				ns = "default"
			}
			out = append(out, ns+"."+fmt.Sprint(vals[nameCol]))
		default:
			return nil, fmt.Errorf("unexpected table listing columns %v", cols)
		}
	}
	return out, rows.Err()
}

func inSchemas(table string, schemas []string) bool {
	if len(schemas) == 0 {
		return true
	}
	schema, _, _ := strings.Cut(table, ".")
	return slices.ContainsFunc(schemas, func(s string) bool { return strings.EqualFold(s, schema) })
}

// multiFlag collects a repeatable flag; a comma-separated value counts as several.
type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }

func (m *multiFlag) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			*m = append(*m, p)
		}
	}
	return nil
}
