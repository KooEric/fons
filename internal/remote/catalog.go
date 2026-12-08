package remote

import (
	"context"
	"fmt"
	"strings"

	"github.com/KooEric/fons/internal/config"
)

// Table names one table inside a remote source.
type Table struct {
	Catalog string // Trino and Presto only
	Schema  string
	Name    string
}

// Ref is the table as a quoted SQL name, with the catalog when one was given.
func (t Table) Ref() string {
	parts := []string{}
	if t.Catalog != "" {
		parts = append(parts, ident(t.Catalog))
	}
	return strings.Join(append(parts, ident(t.Schema), ident(t.Name)), ".")
}

// ParseTable reads the parts after the source name: table, schema.table, or for
// Trino and Presto catalog.schema.table. Missing parts come from the source's URL.
func (c *Conn) ParseTable(parts []string) (Table, error) {
	t := Table{Catalog: c.Catalog, Schema: c.Schema}
	switch {
	case len(parts) == 1:
		t.Name = parts[0]
	case len(parts) == 2:
		t.Schema, t.Name = parts[0], parts[1]
	case len(parts) == 3 && c.Kind != config.KindRedshift:
		t.Catalog, t.Schema, t.Name = parts[0], parts[1], parts[2]
	default:
		return Table{}, fmt.Errorf("name a table as %s.<schema>.<table>", c.Name)
	}
	if t.Schema == "" {
		return Table{}, fmt.Errorf("%s has no default schema in its URL; name the table as %s.<schema>.<table>", c.Name, c.Name)
	}
	if c.Kind != config.KindRedshift && t.Catalog == "" {
		return Table{}, fmt.Errorf("%s has no catalog in its URL; name the table as %s.<catalog>.<schema>.<table> or add /hive to the URL", c.Name, c.Name)
	}
	return t, nil
}

// TablesSQL lists tables and views, in one schema when schema is not empty.
// Redshift reads svv_tables, which also shows Spectrum (external) tables.
func (c *Conn) TablesSQL(catalog, schema string) (string, error) {
	if c.Kind == config.KindRedshift {
		q := `SELECT table_schema || '.' || table_name AS "table", table_type
FROM svv_tables
WHERE table_schema NOT IN ('pg_catalog', 'information_schema', 'pg_internal', 'pg_automv')`
		if schema != "" {
			q += " AND table_schema = " + quote(schema)
		}
		return q + " ORDER BY 1", nil
	}
	if catalog == "" {
		catalog = c.Catalog
	}
	if catalog == "" {
		return "", fmt.Errorf("%s has no catalog in its URL: add one, for example %s://me@host/hive, or run fons tables %s.<catalog>", c.Name, c.Kind, c.Name)
	}
	q := fmt.Sprintf(`SELECT table_schema || '.' || table_name AS "table", table_type
FROM %s.information_schema.tables
WHERE table_schema <> 'information_schema'`, ident(catalog))
	if schema != "" {
		q += " AND table_schema = " + quote(schema)
	}
	return q + " ORDER BY 1", nil
}

// ColumnsSQL lists a table's columns in order.
func (c *Conn) ColumnsSQL(t Table) string {
	from := "svv_columns"
	if c.Kind != config.KindRedshift {
		from = ident(t.Catalog) + ".information_schema.columns"
	}
	return fmt.Sprintf(`SELECT column_name, data_type, is_nullable AS nullable
FROM %s WHERE table_schema = %s AND table_name = %s ORDER BY ordinal_position`, from, quote(t.Schema), quote(t.Name))
}

// PeekSQL selects the first n rows of a table.
func PeekSQL(t Table, n int) string { return fmt.Sprintf("SELECT * FROM %s LIMIT %d", t.Ref(), n) }

// Run runs SQL that fons built (catalog lookups and peeks) in a read-only transaction.
func (c *Conn) Run(ctx context.Context, q string) (*Rows, error) { return c.query(ctx, q) }

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func ident(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
