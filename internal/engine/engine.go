// Package engine runs SQL in an in-process DuckDB with only the sources a query names attached.
package engine

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	duckdb "github.com/duckdb/duckdb-go/v2"

	"github.com/KooEric/fons/internal/config"
)

// Options bound what one command may use.
type Options struct {
	MemoryLimit string // DuckDB memory_limit, for example "1GB"
	Threads     int    // 0 keeps DuckDB's default
}

// Engine is one DuckDB database living for one command.
type Engine struct {
	db       *sql.DB
	attached map[string]bool
}

// Open starts an in-memory DuckDB with the memory limit set before anything runs.
func Open(ctx context.Context, o Options) (*Engine, error) {
	db, err := sql.Open("duckdb", "")
	if err != nil {
		return nil, err
	}
	// One connection, so ATTACH and views made earlier are visible to the query.
	db.SetMaxOpenConns(1)
	stmts := []string{}
	if o.MemoryLimit != "" {
		stmts = append(stmts, fmt.Sprintf("SET memory_limit = %s", quote(o.MemoryLimit)))
	}
	if o.Threads > 0 {
		stmts = append(stmts, fmt.Sprintf("SET threads = %d", o.Threads))
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", s, err)
		}
	}
	return &Engine{db: db, attached: map[string]bool{}}, nil
}

// Close releases the database.
func (e *Engine) Close() error { return e.db.Close() }

// DB exposes the connection pool for callers that run their own statements.
func (e *Engine) DB() *sql.DB { return e.db }

// Attach makes a source reachable by its name: a read-only database catalog, or a view over files.
func (e *Engine) Attach(ctx context.Context, src config.Entry) error {
	if e.attached[src.Name] {
		return nil
	}
	stmt, err := AttachSQL(src)
	if err != nil {
		return err
	}
	if _, err := e.db.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("source %s: %w", src.Name, err)
	}
	e.attached[src.Name] = true
	return nil
}

// AttachSQL builds the statement that exposes one source. Environment references are expanded here, at use time.
func AttachSQL(src config.Entry) (string, error) {
	loc, err := config.Expand(src.URL)
	if err != nil {
		return "", fmt.Errorf("source %s: %w", src.Name, err)
	}
	name := ident(src.Name)
	switch src.Kind {
	case config.KindFiles:
		fn, err := config.FileReader(src.URL)
		if err != nil {
			return "", err
		}
		path := loc
		if strings.HasSuffix(path, "/") {
			path += "**/*.parquet"
		}
		return fmt.Sprintf("CREATE OR REPLACE TEMP VIEW %s AS SELECT * FROM %s(%s)", name, fn, quote(path)), nil
	case config.KindPostgres:
		return fmt.Sprintf("ATTACH %s AS %s (TYPE postgres, READ_ONLY)", quote(loc), name), nil
	case config.KindMySQL:
		dsn, err := mysqlDSN(loc)
		if err != nil {
			return "", fmt.Errorf("source %s: %w", src.Name, err)
		}
		return fmt.Sprintf("ATTACH %s AS %s (TYPE mysql, READ_ONLY)", quote(dsn), name), nil
	case config.KindSQLite:
		return fmt.Sprintf("ATTACH %s AS %s (TYPE sqlite, READ_ONLY)", quote(strings.TrimPrefix(loc, "sqlite:")), name), nil
	case config.KindDuckDB:
		return fmt.Sprintf("ATTACH %s AS %s (READ_ONLY)", quote(loc), name), nil
	}
	return "", fmt.Errorf("source %s: unknown kind %q", src.Name, src.Kind)
}

// mysqlDSN turns mysql://user:pass@host:port/db into the key=value form the DuckDB mysql extension reads.
func mysqlDSN(loc string) (string, error) {
	u, err := url.Parse(loc)
	if err != nil {
		return "", err
	}
	parts := []string{}
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	add("host", u.Hostname())
	add("port", u.Port())
	if u.User != nil {
		add("user", u.User.Username())
		if pw, ok := u.User.Password(); ok {
			add("passwd", pw)
		}
	}
	add("database", strings.TrimPrefix(u.Path, "/"))
	return strings.Join(parts, " "), nil
}

// Referenced returns the sources whose name appears in the query as an identifier,
// so a query that reads one database does not open connections to all of them.
func Referenced(query string, all []config.Entry) []config.Entry {
	scrubbed := stripLiterals(query)
	var out []config.Entry
	for _, e := range all {
		re := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_."])"?` + regexp.QuoteMeta(e.Name) + `"?($|[^A-Za-z0-9_])`)
		if re.MatchString(scrubbed) {
			out = append(out, e)
		}
	}
	return out
}

var literalRe = regexp.MustCompile(`'(?:[^']|'')*'|--[^\n]*`)

func stripLiterals(q string) string { return literalRe.ReplaceAllString(q, " ") }

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func ident(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// Quote is exported for callers building SQL with literals.
func Quote(s string) string { return quote(s) }

// Ident is exported for callers building SQL with identifiers.
func Ident(s string) string { return ident(s) }

// Lockdown forbids, for the rest of this engine's life, any file or network access
// beyond the sources already attached: no new ATTACH, no INSTALL, no reading or writing
// other paths, and no changing these settings back. File sources keep working because
// their folders are allowed.
func (e *Engine) Lockdown(ctx context.Context, sources []config.Entry) error {
	var dirs []string
	for _, s := range sources {
		if s.Kind != config.KindFiles || !e.attached[s.Name] {
			continue
		}
		loc, err := config.Expand(s.URL)
		if err != nil {
			return err
		}
		dirs = append(dirs, quote(globRoot(loc)))
	}
	stmts := []string{}
	if len(dirs) > 0 {
		stmts = append(stmts, "SET allowed_directories = ["+strings.Join(dirs, ", ")+"]")
	}
	stmts = append(stmts,
		"SET enable_external_access = false",
		"SET autoinstall_known_extensions = false",
		"SET lock_configuration = true",
	)
	for _, s := range stmts {
		if _, err := e.db.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return nil
}

// globRoot is the folder a file location reads from: the part before any glob character.
func globRoot(loc string) string {
	if i := strings.IndexAny(loc, "*?[{"); i >= 0 {
		loc = loc[:i]
	}
	if j := strings.LastIndex(loc, "/"); j >= 0 {
		return loc[:j+1]
	}
	return "./"
}

// ErrNotReadOnly is returned for any statement that is not a single SELECT.
var ErrNotReadOnly = fmt.Errorf("only a single SELECT statement is allowed")

// CheckSelect prepares the query and refuses it unless it is exactly one SELECT.
// Preparing binds the query, so unknown tables and columns are reported here too.
func (e *Engine) CheckSelect(ctx context.Context, query string) error {
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(dc any) error {
		c, ok := dc.(*duckdb.Conn)
		if !ok {
			return fmt.Errorf("unexpected driver connection %T", dc)
		}
		// Prepare, not PrepareContext: PrepareContext runs every statement but the last
		// while preparing, and Prepare refuses more than one statement outright.
		if n := countStatements(query); n != 1 {
			return ErrNotReadOnly
		}
		s, err := c.Prepare(query)
		if err != nil {
			return err
		}
		defer s.Close()
		st, ok := s.(*duckdb.Stmt)
		if !ok {
			return fmt.Errorf("unexpected statement %T", s)
		}
		t, err := st.StatementType()
		if err != nil {
			return err
		}
		if t != duckdb.STATEMENT_TYPE_SELECT {
			return ErrNotReadOnly
		}
		return nil
	})
}

// countStatements counts statements the way DuckDB splits them, without running any.
func countStatements(query string) int {
	n := 0
	for _, part := range splitStatements(query) {
		if strings.TrimSpace(part) != "" {
			n++
		}
	}
	return n
}

// splitStatements splits on semicolons outside quotes and comments.
func splitStatements(q string) []string {
	var parts []string
	var b strings.Builder
	for i := 0; i < len(q); i++ {
		c := q[i]
		switch {
		case c == '\'' || c == '"':
			j := i + 1
			for j < len(q) {
				if q[j] == c {
					if j+1 < len(q) && q[j+1] == c {
						j += 2
						continue
					}
					break
				}
				j++
			}
			b.WriteString(q[i:min(j+1, len(q))])
			i = j
		case c == '-' && i+1 < len(q) && q[i+1] == '-':
			for i < len(q) && q[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(q) && q[i+1] == '*':
			end := strings.Index(q[i+2:], "*/")
			if end < 0 {
				i = len(q)
			} else {
				i += end + 3
			}
		case c == ';':
			parts = append(parts, b.String())
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	return append(parts, b.String())
}
