// Package output prints query results as a table, CSV or JSON, with masking and a row limit.
package output

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Mask is what a masked value prints as.
const Mask = "•••"

// sensitive matches column names whose values are hidden unless --no-mask is given.
var sensitive = regexp.MustCompile(`(?i)(e_?mail|phone|mobile|tel$|ssn|social_security|passport|password|passwd|secret|token|api_?key|credit_?card|card_?number|iban|account_?number|birth|dob$|address|ip_?addr|resident|주민|전화|이메일|주소)`)

// Sensitive reports whether a column's values are masked by default.
func Sensitive(column string) bool { return sensitive.MatchString(column) }

// Options control how rows are printed.
type Options struct {
	Format  string // table, csv or json
	MaxRows int    // 0 = no limit
	NoMask  bool
	Mask    []string // more columns to hide, even with NoMask (a source's policy)
}

// Result is what Print saw, for the caller's summary line.
type Result struct {
	Rows      int
	Truncated bool
	Masked    []string
	ByPolicy  []string // the masked columns a source's policy hides; --no-mask does not show them
}

// Rows is what Collect reads: *sql.Rows, or a driver's rows that fix up its end of results.
type Rows interface {
	Columns() ([]string, error)
	Next() bool
	Scan(dest ...any) error
	Err() error
}

// Collect reads at most MaxRows rows (all when 0), masking sensitive columns unless NoMask.
// It stops reading at the limit, so a huge result is never held in memory.
func Collect(rows Rows, o Options) ([]string, [][]any, Result, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, Result{}, err
	}
	var res Result
	mask := make([]bool, len(cols))
	for i, c := range cols {
		policy := slices.ContainsFunc(o.Mask, func(m string) bool { return strings.EqualFold(strings.TrimSpace(m), c) })
		if policy || (!o.NoMask && Sensitive(c)) {
			mask[i] = true
			res.Masked = append(res.Masked, c)
		}
		if policy {
			res.ByPolicy = append(res.ByPolicy, c)
		}
	}
	var data [][]any
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if o.MaxRows > 0 && len(data) == o.MaxRows {
			res.Truncated = true
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, res, err
		}
		row := make([]any, len(cols))
		for i, v := range vals {
			if mask[i] && v != nil {
				row[i] = Mask
			} else {
				row[i] = v
			}
		}
		data = append(data, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, res, err
	}
	res.Rows = len(data)
	return cols, data, res, nil
}

// Print writes rows in the chosen format, after Collect.
func Print(w io.Writer, rows Rows, o Options) (Result, error) {
	cols, data, res, err := Collect(rows, o)
	if err != nil {
		return res, err
	}
	switch o.Format {
	case "csv":
		err = writeCSV(w, cols, data)
	case "json":
		err = writeJSON(w, cols, data)
	case "", "table":
		err = writeTable(w, cols, data)
	default:
		err = fmt.Errorf("unknown format %q: use table, csv or json", o.Format)
	}
	return res, err
}

// JSONValue is how a cell appears in JSON output: JSON-native types kept, the rest as text.
func JSONValue(v any) any { return jsonValue(v) }

// Text is how a cell appears in a table: NULL for nil, dates and times as ISO text.
func Text(v any) string { return text(v) }

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		return string(x)
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 && x.Nanosecond() == 0 {
			return x.Format("2006-01-02")
		}
		return x.Format(time.RFC3339Nano)
	case string:
		return x
	}
	return fmt.Sprint(v)
}

func writeTable(w io.Writer, cols []string, data [][]any) error {
	width := make([]int, len(cols))
	cells := make([][]string, len(data))
	for i, c := range cols {
		width[i] = utf8.RuneCountInString(c)
	}
	for r, row := range data {
		cells[r] = make([]string, len(row))
		for i, v := range row {
			s := strings.ReplaceAll(text(v), "\n", "\\n")
			if n := utf8.RuneCountInString(s); n > 60 {
				s = string([]rune(s)[:59]) + "…"
			}
			cells[r][i] = s
			if n := utf8.RuneCountInString(s); n > width[i] {
				width[i] = n
			}
		}
	}
	line := func(vals []string) {
		var b strings.Builder
		for i, v := range vals {
			if i > 0 {
				b.WriteString("  ")
			}
			b.WriteString(v)
			if i < len(vals)-1 {
				b.WriteString(strings.Repeat(" ", width[i]-utf8.RuneCountInString(v)))
			}
		}
		fmt.Fprintln(w, b.String())
	}
	line(cols)
	sep := make([]string, len(cols))
	for i := range cols {
		sep[i] = strings.Repeat("─", width[i])
	}
	line(sep)
	for _, row := range cells {
		line(row)
	}
	return nil
}

func writeCSV(w io.Writer, cols []string, data [][]any) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(cols); err != nil {
		return err
	}
	for _, row := range data {
		rec := make([]string, len(row))
		for i, v := range row {
			if v == nil {
				rec[i] = ""
			} else {
				rec[i] = text(v)
			}
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeJSON(w io.Writer, cols []string, data [][]any) error {
	keys := make([][]byte, len(cols))
	for i, c := range cols {
		k, err := json.Marshal(c)
		if err != nil {
			return err
		}
		keys[i] = k
	}
	var b bytes.Buffer
	for _, row := range data {
		b.Reset()
		b.WriteByte('{')
		for i := range cols {
			if i > 0 {
				b.WriteByte(',')
			}
			b.Write(keys[i])
			b.WriteByte(':')
			v, err := json.Marshal(jsonValue(row[i]))
			if err != nil {
				return err
			}
			b.Write(v)
		}
		b.WriteString("}\n")
		if _, err := w.Write(b.Bytes()); err != nil {
			return err
		}
	}
	return nil
}

// jsonValue keeps JSON-native types and prints everything else as text.
func jsonValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case nil, string, bool, int8, int16, int32, int64, uint8, uint16, uint32, uint64, float32, float64, time.Time:
		return x
	}
	return text(v)
}
