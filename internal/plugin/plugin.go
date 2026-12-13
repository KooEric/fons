// Package plugin runs a query through a driver plugin: a separate fons-<kind> executable
// that holds a heavy driver (Snowflake, Spark, ...), so the fons binary stays small and
// starts with little memory. One process runs one query.
//
// Protocol, newline-delimited JSON over stdio:
//
//	fons -> plugin (stdin):  {"dsn": "...", "sql": "..."}
//	plugin -> fons (stdout): {"columns": [{"name": "id", "type": "FIXED", "precision": 38, "scale": 0, "has_size": true}, ...]}
//	                         [1, "a", "2024-01-02T00:00:00Z"]   one array per row
//	                         {"done": true, "rows": 2}          or {"error": "..."}
//
// The DSN travels on stdin, never in arguments or the environment, so it does not show in
// a process list. The plugin checks again that the SQL is one read-only statement.
package plugin

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Meerkatia/fons/internal/sqltext"
)

// Request is what fons sends.
type Request struct {
	DSN string `json:"dsn"`
	SQL string `json:"sql"`
	// MaxRows, when above 0, is the most rows fons will read. A plugin whose driver
	// cannot stream (Spark) limits the query to it instead of holding the whole result.
	MaxRows int `json:"max_rows,omitempty"`
}

// ColType describes one result column.
type ColType struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Precision int64  `json:"precision,omitempty"`
	Scale     int64  `json:"scale,omitempty"`
	HasSize   bool   `json:"has_size,omitempty"`
}

type header struct {
	Columns []ColType `json:"columns"`
}

type trailer struct {
	Done  bool   `json:"done,omitempty"`
	Rows  int64  `json:"rows,omitempty"`
	Error string `json:"error,omitempty"`
}

// Result is one running query inside a plugin.
type Result interface {
	Columns() []ColType
	// Next returns the next row, or ok=false at the end.
	Next() (row []any, ok bool, err error)
	Close() error
}

// Query runs a request inside a plugin.
type Query func(ctx context.Context, req Request) (Result, error)

// ServeQuery is a plugin's main loop: read one request, check that it is one read-only
// statement, run it and stream the result. Errors go in the trailer, not the exit code.
func ServeQuery(ctx context.Context, in io.Reader, out io.Writer, run Query) error {
	w := bufio.NewWriterSize(out, 64*1024)
	defer w.Flush()
	enc := json.NewEncoder(w)
	fail := func(err error) error {
		_ = enc.Encode(trailer{Error: err.Error()})
		return nil
	}
	var req Request
	if err := json.NewDecoder(in).Decode(&req); err != nil {
		return fail(fmt.Errorf("bad request: %w", err))
	}
	if err := sqltext.CheckReadOnly(req.SQL); err != nil {
		return fail(err)
	}
	req.SQL = strings.TrimRight(strings.TrimSpace(req.SQL), ";")
	res, err := run(ctx, req)
	if err != nil {
		return fail(err)
	}
	defer res.Close()
	if err := enc.Encode(header{Columns: res.Columns()}); err != nil {
		return err
	}
	var n int64
	for {
		row, ok, err := res.Next()
		if err != nil {
			return fail(err)
		}
		if !ok {
			break
		}
		for i, v := range row {
			row[i] = wire(v)
		}
		if err := enc.Encode(row); err != nil {
			return err // fons stopped reading: it has enough rows
		}
		n++
	}
	return enc.Encode(trailer{Done: true, Rows: n})
}

// Serve runs requests with a database/sql driver.
func Serve(ctx context.Context, driver string, in io.Reader, out io.Writer) error {
	return ServeQuery(ctx, in, out, func(ctx context.Context, req Request) (Result, error) {
		db, err := sql.Open(driver, req.DSN)
		if err != nil {
			return nil, err
		}
		rows, err := db.QueryContext(ctx, req.SQL)
		if err != nil {
			db.Close()
			return nil, err
		}
		types, err := rows.ColumnTypes()
		if err != nil {
			rows.Close()
			db.Close()
			return nil, err
		}
		cols := make([]ColType, len(types))
		for i, t := range types {
			c := ColType{Name: t.Name(), Type: strings.ToUpper(t.DatabaseTypeName())}
			if p, s, ok := t.DecimalSize(); ok {
				c.Precision, c.Scale, c.HasSize = p, s, true
			}
			cols[i] = c
		}
		return &sqlResult{db: db, rows: rows, cols: cols}, nil
	})
}

type sqlResult struct {
	db   *sql.DB
	rows *sql.Rows
	cols []ColType
}

func (r *sqlResult) Columns() []ColType { return r.cols }

func (r *sqlResult) Next() ([]any, bool, error) {
	if !r.rows.Next() {
		return nil, false, r.rows.Err()
	}
	vals := make([]any, len(r.cols))
	ptrs := make([]any, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := r.rows.Scan(ptrs...); err != nil {
		return nil, false, err
	}
	return vals, true, nil
}

func (r *sqlResult) Close() error {
	r.rows.Close()
	return r.db.Close()
}

// wire turns a driver value into JSON: numbers, strings, booleans and null as they are,
// times as RFC 3339 text, exact decimals as text, anything else as text.
func wire(v any) any {
	switch x := v.(type) {
	case nil, bool, string, int64, int32, int16, int8, int, float32:
		return x
	case float64:
		return x
	case []byte:
		return string(x)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case *big.Float:
		return x.Text('f', -1)
	case *big.Int:
		return x.String()
	case fmt.Stringer:
		return x.String()
	}
	return fmt.Sprint(v)
}

// Find locates the fons-<kind> executable: $FONS_PLUGIN_DIR, then the folder of the
// running fons, then PATH.
func Find(kind string) (string, error) {
	name := "fons-" + kind
	var dirs []string
	if d := os.Getenv("FONS_PLUGIN_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("the %s kind needs the %s plugin next to fons or on PATH; release archives and Homebrew include it, or run: go install github.com/Meerkatia/fons/cmd/%s@latest", kind, name, name)
}

// Stream is a running plugin query, read like *sql.Rows.
type Stream struct {
	cmd    *exec.Cmd
	stdout io.ReadCloser
	dec    *json.Decoder
	cols   []ColType
	row    []any
	err    error
	done   bool
	stderr *bytes.Buffer
}

// Run starts the plugin at path with one request and reads the column header.
func Run(ctx context.Context, path string, req Request) (*Stream, error) {
	cmd := exec.CommandContext(ctx, path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limited{&stderr, 4096}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &Stream{cmd: cmd, stdout: stdout, stderr: &stderr}
	if err := json.NewEncoder(stdin).Encode(req); err != nil {
		s.Close()
		return nil, err
	}
	stdin.Close()
	s.dec = json.NewDecoder(bufio.NewReaderSize(stdout, 64*1024))
	s.dec.UseNumber()
	var first json.RawMessage
	if err := s.dec.Decode(&first); err != nil {
		s.Close()
		return nil, s.processError(err)
	}
	var h header
	var t trailer
	if json.Unmarshal(first, &t) == nil && t.Error != "" {
		s.Close()
		return nil, errors.New(t.Error)
	}
	if err := json.Unmarshal(first, &h); err != nil || h.Columns == nil {
		s.Close()
		return nil, fmt.Errorf("plugin %s: unexpected reply", filepath.Base(path))
	}
	s.cols = h.Columns
	return s, nil
}

func (s *Stream) processError(err error) error {
	if msg := strings.TrimSpace(s.stderr.String()); msg != "" {
		return fmt.Errorf("plugin %s failed: %s", filepath.Base(s.cmd.Path), msg)
	}
	return fmt.Errorf("plugin %s: %w", filepath.Base(s.cmd.Path), err)
}

// ColumnTypes are the result's columns.
func (s *Stream) ColumnTypes() []ColType { return s.cols }

// Columns are the column names.
func (s *Stream) Columns() ([]string, error) {
	out := make([]string, len(s.cols))
	for i, c := range s.cols {
		out[i] = c.Name
	}
	return out, nil
}

// Next reads the next row; false at the end or on an error (see Err).
func (s *Stream) Next() bool {
	if s.done || s.err != nil {
		return false
	}
	var raw json.RawMessage
	if err := s.dec.Decode(&raw); err != nil {
		s.err = s.processError(err)
		return false
	}
	if len(raw) > 0 && raw[0] == '{' {
		var t trailer
		if err := json.Unmarshal(raw, &t); err != nil {
			s.err = err
		} else if t.Error != "" {
			s.err = errors.New(t.Error)
		}
		s.done = true
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var row []any
	if err := dec.Decode(&row); err != nil || len(row) != len(s.cols) {
		s.err = fmt.Errorf("plugin sent a malformed row")
		return false
	}
	for i, v := range row {
		row[i] = typed(s.cols[i], v)
	}
	s.row = row
	return true
}

// Scan copies the current row into dest, which must be *any.
func (s *Stream) Scan(dest ...any) error {
	if len(dest) != len(s.row) {
		return fmt.Errorf("scan: %d destinations for %d columns", len(dest), len(s.row))
	}
	for i, d := range dest {
		p, ok := d.(*any)
		if !ok {
			return fmt.Errorf("scan: destination %d must be *any", i)
		}
		*p = s.row[i]
	}
	return nil
}

// Err is the error that ended the stream, if any.
func (s *Stream) Err() error { return s.err }

// Close stops the plugin. Stopping early is normal: fons may need only a few rows.
func (s *Stream) Close() error {
	if s.cmd.Process != nil && !s.done {
		_ = s.cmd.Process.Kill()
	}
	s.stdout.Close()
	_ = s.cmd.Wait()
	return nil
}

// typed gives a wire value the Go type its column suggests, so output and Parquet keep it.
func typed(c ColType, v any) any {
	n, isNum := v.(json.Number)
	str, isStr := v.(string)
	base := c.Type
	if i := strings.IndexAny(base, "( "); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "FIXED", "NUMBER", "DECIMAL", "NUMERIC":
		if c.HasSize && c.Scale == 0 && c.Precision <= 18 {
			s := str
			if isNum {
				s = n.String()
			}
			if i, err := strconv.ParseInt(s, 10, 64); err == nil {
				return i
			}
		}
		if isNum {
			return n.String() // exact decimal as text
		}
	case "REAL", "FLOAT", "DOUBLE":
		if isNum {
			if f, err := n.Float64(); err == nil {
				return f
			}
		}
		if isStr {
			if f, err := strconv.ParseFloat(str, 64); err == nil {
				return f
			}
		}
	case "DATE", "TIMESTAMP", "TIMESTAMP_NTZ", "TIMESTAMP_LTZ", "TIMESTAMP_TZ", "TIME":
		if isStr {
			if t, err := time.Parse(time.RFC3339Nano, str); err == nil {
				return t
			}
		}
	}
	if isNum {
		if i, err := n.Int64(); err == nil {
			return i
		}
		if f, err := n.Float64(); err == nil {
			return f
		}
	}
	return v
}

type limited struct {
	b *bytes.Buffer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.n - l.b.Len(); room > 0 {
		l.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
