package remote

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/Meerkatia/fons/internal/config"
)

// Table names one table inside a remote source.
type Table struct {
	Catalog string // Trino and Presto; Snowflake's database; Spark's catalog (Databricks Unity Catalog)
	Schema  string
	Name    string

	snowflake bool // Snowflake folds unquoted names to upper case, so plain names stay unquoted
	spark     bool // Spark quotes with backticks
}

// Ref is the table as a quoted SQL name, with the catalog when one was given.
func (t Table) Ref() string {
	q := ident
	if t.snowflake {
		q = sfIdent
	}
	if t.spark {
		q = backtick
	}
	parts := []string{}
	if t.Catalog != "" {
		parts = append(parts, q(t.Catalog))
	}
	if t.Schema != "" {
		parts = append(parts, q(t.Schema))
	}
	return strings.Join(append(parts, q(t.Name)), ".")
}

// ParseTable reads the parts after the source name: table, schema.table, or
// catalog.schema.table (Trino, Presto, Spark with Unity Catalog; database.schema.table
// for Snowflake). Missing parts come from the source's URL.
func (c *Conn) ParseTable(parts []string) (Table, error) {
	t := Table{Catalog: c.Catalog, Schema: c.Schema}
	switch {
	case len(parts) == 1:
		t.Name = parts[0]
	case len(parts) == 2:
		t.Schema, t.Name = parts[0], parts[1]
	case len(parts) == 3 && c.Kind != config.KindRedshift: // catalog, or database for Snowflake
		t.Catalog, t.Schema, t.Name = parts[0], parts[1], parts[2]
	default:
		return Table{}, fmt.Errorf("name a table as %s.<schema>.<table>", c.Name)
	}
	if t.Schema == "" && c.Kind != config.KindSpark {
		return Table{}, fmt.Errorf("%s has no default schema in its URL; name the table as %s.<schema>.<table>", c.Name, c.Name)
	}
	if c.Kind == config.KindSpark {
		t.spark = true
		return t, nil
	}
	if c.Kind == config.KindSnowflake {
		if t.Catalog == "" {
			return Table{}, fmt.Errorf("%s has no database in its URL; name the table as %s.<database>.<schema>.<table>", c.Name, c.Name)
		}
		t.snowflake = true
		return t, nil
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
	if c.Kind == config.KindSpark {
		if schema == "" {
			schema = c.Schema
		}
		if schema == "" {
			return "SHOW TABLES", nil
		}
		// Unity Catalog (Databricks): catalog.schema, given apart or dotted.
		if cat, sch, ok := strings.Cut(schema, "."); ok && catalog == "" {
			catalog, schema = cat, sch
		}
		if catalog != "" {
			return "SHOW TABLES IN " + backtick(catalog) + "." + backtick(schema), nil
		}
		return "SHOW TABLES IN " + backtick(schema), nil
	}
	if c.Kind == config.KindSnowflake {
		if catalog == "" {
			return "", fmt.Errorf("%s has no database in its URL: add one, for example snowflake://me@account/analytics, or run fons tables %s.<database>.<schema>", c.Name, c.Name)
		}
		q := fmt.Sprintf(`SELECT table_schema || '.' || table_name AS "table", table_type, row_count AS rows_estimate
FROM %s.information_schema.tables
WHERE table_schema <> 'INFORMATION_SCHEMA'`, sfIdent(catalog))
		if schema != "" {
			q += " AND table_schema = UPPER(" + quote(schema) + ")"
		}
		return q + " ORDER BY 1", nil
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

// AllColumnsSQL lists every column of every table (in a schema, when given) as
// "table" (schema.table), column_name, data_type, in table and column order, so one call
// can show an agent a whole schema. Spark has no such view: describe its tables one by one.
func (c *Conn) AllColumnsSQL(catalog, schema string) (string, error) {
	if catalog == "" {
		catalog = c.Catalog
	}
	if schema == "" && c.Kind != config.KindRedshift {
		schema = c.Schema
	}
	var from, where string
	switch c.Kind {
	case config.KindSpark:
		return "", fmt.Errorf("%s is a spark source: list its tables, then describe the ones you need (several at once)", c.Name)
	case config.KindRedshift:
		from = "svv_columns"
		where = "table_schema NOT IN ('pg_catalog', 'information_schema', 'pg_internal', 'pg_automv')"
		if schema != "" {
			where += " AND table_schema = " + quote(schema)
		}
	case config.KindSnowflake:
		if catalog == "" {
			return "", fmt.Errorf("%s has no database in its URL: add one, for example snowflake://me@account/analytics", c.Name)
		}
		from = sfIdent(catalog) + ".information_schema.columns"
		where = "table_schema <> 'INFORMATION_SCHEMA'"
		if schema != "" {
			where += " AND table_schema = UPPER(" + quote(schema) + ")"
		}
	default:
		if catalog == "" {
			return "", fmt.Errorf("%s has no catalog in its URL: add one, for example %s://me@host/hive", c.Name, c.Kind)
		}
		from = ident(catalog) + ".information_schema.columns"
		where = "table_schema <> 'information_schema'"
		if schema != "" {
			where += " AND table_schema = " + quote(schema)
		}
	}
	return fmt.Sprintf(`SELECT table_schema || '.' || table_name AS "table", column_name, data_type
FROM %s WHERE %s ORDER BY table_schema, table_name, ordinal_position`, from, where), nil
}

// ColumnsSQL lists a table's columns in order.
func (c *Conn) ColumnsSQL(t Table) string {
	if c.Kind == config.KindSpark {
		return "DESCRIBE TABLE " + t.Ref()
	}
	if c.Kind == config.KindSnowflake {
		return fmt.Sprintf(`SELECT column_name, data_type, is_nullable AS nullable
FROM %s.information_schema.columns WHERE table_schema = UPPER(%s) AND table_name = UPPER(%s) ORDER BY ordinal_position`,
			sfIdent(t.Catalog), quote(t.Schema), quote(t.Name))
	}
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

func backtick(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }

var plainName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*$`)

// sfIdent leaves a plain Snowflake name unquoted, so orders finds ORDERS, and quotes the rest.
func sfIdent(s string) string {
	if plainName.MatchString(s) {
		return s
	}
	return ident(s)
}
