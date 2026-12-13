package remote

import (
	"context"
	"database/sql/driver"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"

	"github.com/Meerkatia/fons/internal/engine"
	"github.com/Meerkatia/fons/internal/plugin"
)

// column says how one result column is staged in DuckDB and written to the file.
type column struct {
	name    string
	stage   string // DuckDB type of the staging column
	final   string // cast applied when writing, "" for none
	convert func(any) (driver.Value, error)
}

// Pull streams a remote result into a DuckDB staging table on disk, then writes it to out
// as Parquet, CSV or JSON. Memory stays within the engine's limit however big the result.
func Pull(ctx context.Context, e *engine.Engine, rows *Rows, out, format string) (int64, error) {
	types, err := rows.ColumnTypes()
	if err != nil {
		return 0, err
	}
	cols := planColumns(types)

	conn, err := e.DB().Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	stageFile, err := os.CreateTemp("", "fons-pull-*.duckdb")
	if err != nil {
		return 0, err
	}
	stagePath := stageFile.Name()
	stageFile.Close()
	os.Remove(stagePath) // DuckDB creates it; an empty file is not a valid database
	defer func() {
		os.Remove(stagePath)
		os.Remove(stagePath + ".wal")
	}()

	defs := make([]string, len(cols))
	for i, c := range cols {
		defs[i] = fmt.Sprintf("c%d %s", i, c.stage)
	}
	for _, s := range []string{
		fmt.Sprintf("ATTACH %s AS fons_stage", engine.Quote(stagePath)),
		fmt.Sprintf("CREATE TABLE fons_stage.main.pulled (%s)", strings.Join(defs, ", ")),
	} {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			return 0, err
		}
	}

	var n int64
	err = conn.Raw(func(dc any) error {
		a, err := duckdb.NewAppender(dc.(driver.Conn), "fons_stage", "main", "pulled")
		if err != nil {
			return err
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		row := make([]driver.Value, len(cols))
		for rows.Next() {
			if err := rows.Scan(ptrs...); err != nil {
				a.Close()
				return err
			}
			for i, c := range cols {
				v, err := c.convert(vals[i])
				if err != nil {
					a.Close()
					return fmt.Errorf("column %s: %w", c.name, err)
				}
				row[i] = v
			}
			if err := a.AppendRow(row...); err != nil {
				a.Close()
				return err
			}
			n++
			if n%100000 == 0 && ctx.Err() != nil {
				a.Close()
				return ctx.Err()
			}
		}
		if err := rows.Err(); err != nil {
			a.Close()
			return err
		}
		return a.Close()
	})
	if err != nil {
		return 0, err
	}
	rows.Close()

	sel := make([]string, len(cols))
	for i, c := range cols {
		expr := fmt.Sprintf("c%d", i)
		if c.final != "" {
			expr = fmt.Sprintf("CAST(%s AS %s)", expr, c.final)
		}
		sel[i] = expr + " AS " + engine.Ident(c.name)
	}
	copySQL := fmt.Sprintf("COPY (SELECT %s FROM fons_stage.main.pulled) TO %s (FORMAT %s)",
		strings.Join(sel, ", "), engine.Quote(out), format)
	if _, err := conn.ExecContext(ctx, copySQL); err != nil {
		return 0, err
	}
	_, _ = conn.ExecContext(ctx, "DETACH fons_stage")
	return n, nil
}

// planColumns picks a staging type for each column from the type the server reports.
// Anything unknown is kept as text, so no value is ever lost.
func planColumns(types []plugin.ColType) []column {
	cols := make([]column, len(types))
	seen := map[string]int{}
	for i, t := range types {
		name := t.Name
		if name == "" {
			name = fmt.Sprintf("col%d", i+1)
		}
		if k := strings.ToLower(name); seen[k] > 0 {
			seen[k]++
			name = fmt.Sprintf("%s_%d", name, seen[k])
		} else {
			seen[k] = 1
		}
		c := column{name: name, stage: "VARCHAR", convert: toText}
		switch baseType(t.Type) {
		case "FIXED": // Snowflake NUMBER
			p, s, ok := t.Precision, t.Scale, t.HasSize
			switch {
			case ok && s == 0 && p <= 18:
				c.stage, c.convert = "BIGINT", toInt
			case ok && p > 0 && p <= 38:
				c.final = fmt.Sprintf("DECIMAL(%d,%d)", p, s)
			default:
				c.final = "DOUBLE"
			}
		case "TIMESTAMP_NTZ":
			c.stage, c.convert = "TIMESTAMP", toTime
		case "TIMESTAMP_LTZ", "TIMESTAMP_TZ":
			c.stage, c.convert = "TIMESTAMPTZ", toTime
		case "INT2", "INT4", "INT8", "SMALLINT", "INTEGER", "INT", "BIGINT", "TINYINT":
			c.stage, c.convert = "BIGINT", toInt
		case "FLOAT4", "FLOAT8", "REAL", "DOUBLE", "DOUBLE PRECISION", "FLOAT":
			c.stage, c.convert = "DOUBLE", toFloat
		case "BOOL", "BOOLEAN":
			c.stage, c.convert = "BOOLEAN", toBool
		case "DATE":
			c.stage, c.convert = "DATE", toTime
		case "TIMESTAMP", "TIMESTAMP WITHOUT TIME ZONE":
			c.stage, c.convert = "TIMESTAMP", toTime
		case "TIMESTAMPTZ", "TIMESTAMP WITH TIME ZONE":
			c.stage, c.convert = "TIMESTAMPTZ", toTime
		case "NUMERIC", "DECIMAL":
			// Decimals travel as text and are cast on the way out, so no digit is rounded.
			if p, s := t.Precision, t.Scale; t.HasSize && p > 0 && p <= 38 {
				c.final = fmt.Sprintf("DECIMAL(%d,%d)", p, s)
			} else if p, s, ok := sizeFromName(t.Type); ok {
				c.final = fmt.Sprintf("DECIMAL(%d,%d)", p, s)
			} else {
				c.final = "DOUBLE"
			}
		}
		cols[i] = c
	}
	return cols
}

// baseType is the upper-case type name without its size: decimal(12,2) is DECIMAL.
func baseType(name string) string {
	name = strings.ToUpper(strings.TrimSpace(name))
	if i := strings.Index(name, "("); i >= 0 {
		rest := ""
		if j := strings.Index(name[i:], ")"); j >= 0 {
			rest = name[i+j+1:]
		}
		name = strings.TrimSpace(name[:i] + rest)
	}
	return strings.Join(strings.Fields(name), " ")
}

// sizeFromName reads precision and scale from a name such as decimal(12,2).
func sizeFromName(name string) (int64, int64, bool) {
	i, j := strings.Index(name, "("), strings.Index(name, ")")
	if i < 0 || j < i {
		return 0, 0, false
	}
	parts := strings.Split(name[i+1:j], ",")
	p, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil || p <= 0 || p > 38 {
		return 0, 0, false
	}
	var s int64
	if len(parts) > 1 {
		if s, err = strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64); err != nil {
			return 0, 0, false
		}
	}
	return p, s, true
}

func toText(v any) (driver.Value, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		return x, nil
	case []byte:
		return string(x), nil
	case time.Time:
		return x.Format(time.RFC3339Nano), nil
	case fmt.Stringer:
		return x.String(), nil
	}
	return fmt.Sprint(v), nil
}

func toInt(v any) (driver.Value, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case int64:
		return x, nil
	case int32:
		return int64(x), nil
	case int16:
		return int64(x), nil
	case int8:
		return int64(x), nil
	case int:
		return int64(x), nil
	case uint8:
		return int64(x), nil
	case uint16:
		return int64(x), nil
	case uint32:
		return int64(x), nil
	case float64:
		return int64(x), nil
	case []byte:
		return strconv.ParseInt(string(x), 10, 64)
	case string:
		return strconv.ParseInt(x, 10, 64)
	}
	return nil, fmt.Errorf("cannot read %T as an integer", v)
}

func toFloat(v any) (driver.Value, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case int32:
		return float64(x), nil
	case []byte:
		return strconv.ParseFloat(string(x), 64)
	case string:
		return strconv.ParseFloat(x, 64)
	}
	return nil, fmt.Errorf("cannot read %T as a number", v)
}

func toBool(v any) (driver.Value, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case bool:
		return x, nil
	case string:
		return strconv.ParseBool(x)
	case []byte:
		return strconv.ParseBool(string(x))
	}
	return nil, fmt.Errorf("cannot read %T as a boolean", v)
}

var timeLayouts = []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999 Z07:00", "2006-01-02 15:04:05.999999999", "2006-01-02"}

func toTime(v any) (driver.Value, error) {
	var s string
	switch x := v.(type) {
	case nil:
		return nil, nil
	case time.Time:
		return x, nil
	case string:
		s = x
	case []byte:
		s = string(x)
	default:
		return nil, fmt.Errorf("cannot read %T as a time", v)
	}
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, nil
		}
	}
	return nil, fmt.Errorf("cannot read %q as a time", s)
}

// PullTemp is the temporary name a pull writes before renaming it into place.
func PullTemp(out string) string {
	return filepath.Join(filepath.Dir(out), "."+filepath.Base(out)+".fons-tmp")
}
