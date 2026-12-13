package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	sqlite3 "github.com/mattn/go-sqlite3" // SQLite itself, for SQL written for SQLite or Cloudflare D1

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/sqltext"
)

// SQLitePolicy is what a source's policy asks of a query that runs in SQLite itself.
type SQLitePolicy struct {
	// Table refuses a table (named main.<table>) the policy does not allow; nil allows all.
	Table func(name string) error
	// LimitsTables hides SQLite's own catalog (sqlite_master), which names denied tables.
	LimitsTables bool
	// Masked columns may not be read at all. The caller sets it when DuckDB's parser could
	// not read the query, so the finer mask check (a masked column shown as it is) never ran.
	Masked map[string]bool
}

// SQLite runs a query in SQLite itself when it reads one SQLite source and nothing else,
// so SQL copied from a SQLite or Cloudflare D1 code base (date('now', '-7 days'),
// strftime('%Y', x), integer division) runs as written and gives SQLite's answer.
// <source>.main.<table> is read as <source>.<table>.
//
// ran is false when the query does not qualify, and the caller should use DuckDB; a
// refusal by the policy also comes back with ran false and the error. When it ran and
// SQLite could not run it (DuckDB syntax such as date_diff or ::), err is SQLite's error
// and the caller should try DuckDB before reporting it.
//
// SQLite's authorizer checks every table and column the statement reads, after SQLite has
// resolved the names, so an unqualified or quoted name cannot get around the policy: only
// tables of this source are read, each one passes pol.Table, pol.Masked columns are not
// read, and nothing but reading is allowed (no PRAGMA, ATTACH or writes). The file is
// attached read-only and the connection is query_only.
func (e *Engine) SQLite(ctx context.Context, srcs []config.Entry, q string, pol SQLitePolicy) (rows *sql.Rows, done func(), ran bool, err error) {
	if len(srcs) != 1 || srcs[0].Kind != config.KindSQLite || sqltext.Count(q) != 1 {
		return nil, nil, false, nil
	}
	src := srcs[0]
	db, conn, err := openSQLite(ctx, src)
	if err != nil {
		return nil, nil, false, err
	}
	closeAll := func() { conn.Close(); db.Close() }
	var refused string
	deny := func(format string, a ...any) int {
		if refused == "" {
			refused = fmt.Sprintf(format, a...)
		}
		return sqlite3.SQLITE_DENY
	}
	auth := func(op int, arg1, arg2, dbName string) int {
		switch op {
		case sqlite3.SQLITE_SELECT, sqlite3.SQLITE_FUNCTION, sqliteRecursive:
			return sqlite3.SQLITE_OK
		case sqlite3.SQLITE_READ:
		default:
			return deny("only reading is allowed")
		}
		table, col := strings.ToLower(arg1), strings.ToLower(arg2)
		switch {
		case table == "json_each" || table == "json_tree":
			return sqlite3.SQLITE_OK
		case !strings.EqualFold(dbName, src.Name):
			return deny("table %s is not in source %s", arg1, src.Name)
		case strings.HasPrefix(table, "pragma_"):
			return deny("%s is not allowed; use list_tables or describe", arg1)
		case table == "sqlite_master" || table == "sqlite_schema":
			if pol.LimitsTables {
				return deny("%s is not allowed while a policy limits tables; use list_tables", arg1)
			}
			return sqlite3.SQLITE_OK
		}
		if pol.Table != nil {
			if err := pol.Table("main." + arg1); err != nil {
				return deny("%v", err)
			}
		}
		if pol.Masked[col] {
			return deny("column %s is masked; this query is SQLite SQL that fons could not check more finely, so it may not read %s at all", arg2, arg2)
		}
		return sqlite3.SQLITE_OK
	}
	if err := conn.Raw(func(dc any) error {
		c, ok := dc.(*sqlite3.SQLiteConn)
		if !ok {
			return fmt.Errorf("unexpected driver connection %T", dc)
		}
		c.RegisterAuthorizer(auth)
		return nil
	}); err != nil {
		closeAll()
		return nil, nil, false, err
	}
	rows, err = conn.QueryContext(ctx, StripMain(q, src.Name))
	if err != nil {
		closeAll()
		if refused != "" {
			if strings.HasPrefix(refused, "policy of source") {
				return nil, nil, false, errors.New(refused)
			}
			return nil, nil, false, fmt.Errorf("policy of source %s: %s", src.Name, refused)
		}
		return nil, nil, true, err
	}
	return rows, func() { rows.Close(); closeAll() }, true, nil
}

// SoleSQLite is the only local source when it is a SQLite file, so a query that names no
// source (FROM users, as in the app's own code) can run in it. SQLite's authorizer keeps
// it to that file's tables and the policy (see SQLite).
func SoleSQLite(all []config.Entry) []config.Entry {
	var local []config.Entry
	for _, e := range all {
		if !config.IsRemote(e.Kind) {
			local = append(local, e)
		}
	}
	if len(local) == 1 && local[0].Kind == config.KindSQLite {
		return local
	}
	return nil
}

// SQLiteTables lists the tables and views of a SQLite source as main.<name>, read by
// SQLite itself, so a view that only SQLite can read does not hide the rest.
func SQLiteTables(ctx context.Context, src config.Entry) ([]string, error) {
	db, conn, err := openSQLite(ctx, src)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	defer conn.Close()
	rows, err := conn.QueryContext(ctx, fmt.Sprintf(
		"SELECT 'main.' || name FROM %s.sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite\\_%%' ESCAPE '\\' ORDER BY 1",
		ident(src.Name)))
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
		out = append(out, n)
	}
	return out, rows.Err()
}

// openSQLite attaches a SQLite source read-only under its name to an in-memory database.
func openSQLite(ctx context.Context, src config.Entry) (*sql.DB, *sql.Conn, error) {
	loc, err := config.ExpandEntry(src)
	if err != nil {
		return nil, nil, err
	}
	path, err := filepath.Abs(strings.TrimPrefix(loc, "sqlite:"))
	if err != nil {
		return nil, nil, err
	}
	if _, err := os.Stat(path); err != nil {
		return nil, nil, fmt.Errorf("source %s: %w", src.Name, err)
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // C:/data/app.db; SQLite drops the slash before a drive letter
	}
	db, err := sql.Open("sqlite3", "file::memory:")
	if err != nil {
		return nil, nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	uri := (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "mode=ro"}).String()
	for _, s := range []string{
		fmt.Sprintf("ATTACH DATABASE %s AS %s", quote(uri), ident(src.Name)),
		"PRAGMA query_only = 1",
	} {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			conn.Close()
			db.Close()
			return nil, nil, fmt.Errorf("source %s: %w", src.Name, err)
		}
	}
	return db, conn, nil
}

// StripMain turns <source>.main.<table> into <source>.<table> outside string literals and
// comments: list_tables shows main.<table>, and SQLite names an attached file's tables
// <source>.<table>.
func StripMain(q, source string) string {
	masked := []byte(maskLiterals(q))
	re := regexp.MustCompile(`(?i)("?` + regexp.QuoteMeta(source) + `"?)\s*\.\s*"?main"?\s*\.`)
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllSubmatchIndex(masked, -1) {
		if m[0] > 0 && isWordByte(masked[m[0]-1]) || m[0] > 0 && masked[m[0]-1] == '.' {
			continue
		}
		b.WriteString(q[last:m[0]])
		b.WriteString(q[m[2]:m[3]])
		b.WriteString(".")
		last = m[1]
	}
	b.WriteString(q[last:])
	return b.String()
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// maskLiterals blanks string literals and comments with spaces, keeping every offset.
func maskLiterals(q string) string {
	b := []byte(q)
	for i := 0; i < len(b); {
		switch {
		case b[i] == '\'':
			j := i + 1
			for j < len(b) && !(b[j] == '\'' && (j+1 >= len(b) || b[j+1] != '\'')) {
				if b[j] == '\'' {
					j++
				}
				j++
			}
			for k := i; k < min(j+1, len(b)); k++ {
				b[k] = ' '
			}
			i = j + 1
		case b[i] == '-' && i+1 < len(b) && b[i+1] == '-':
			for i < len(b) && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			j := strings.Index(string(b[i+2:]), "*/")
			end := len(b)
			if j >= 0 {
				end = i + 2 + j + 2
			}
			for k := i; k < end; k++ {
				b[k] = ' '
			}
			i = end
		default:
			i++
		}
	}
	return string(b)
}

// TablesInSQLite is TablesIn for SQL written for SQLite. DuckDB's parser refuses SQLite's
// date(x, modifier...) and time(x, modifier...) outright, so for reading the tables only,
// those calls are renamed. They read no table, so what is checked does not change.
func (e *Engine) TablesInSQLite(ctx context.Context, query string) (Refs, error) {
	return e.TablesIn(ctx, renameDateTime(query))
}

// renameDateTime turns date( and time( into sqlite_date( and sqlite_time( outside string
// literals, quoted names and comments.
func renameDateTime(q string) string {
	var b strings.Builder
	isWord := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	for i := 0; i < len(q); {
		c := q[i]
		switch {
		case c == '\'' || c == '"' || c == '`' || c == '[':
			end := c
			if c == '[' {
				end = ']'
			}
			j := i + 1
			for j < len(q) {
				if q[j] == end {
					if end != ']' && j+1 < len(q) && q[j+1] == end {
						j += 2
						continue
					}
					break
				}
				j++
			}
			j = min(j+1, len(q))
			b.WriteString(q[i:j])
			i = j
		case c == '-' && i+1 < len(q) && q[i+1] == '-':
			j := strings.IndexByte(q[i:], '\n')
			if j < 0 {
				j = len(q) - i
			}
			b.WriteString(q[i : i+j])
			i += j
		case c == '/' && i+1 < len(q) && q[i+1] == '*':
			j := strings.Index(q[i+2:], "*/")
			if j < 0 {
				j = len(q) - i - 2
			} else {
				j += 2
			}
			b.WriteString(q[i : i+2+j])
			i += 2 + j
		case isWord(c):
			j := i
			for j < len(q) && isWord(q[j]) {
				j++
			}
			w := q[i:j]
			k := j
			for k < len(q) && (q[k] == ' ' || q[k] == '\t' || q[k] == '\n' || q[k] == '\r') {
				k++
			}
			prev := strings.TrimRight(q[:i], " \t\r\n")
			if (strings.EqualFold(w, "date") || strings.EqualFold(w, "time")) && k < len(q) && q[k] == '(' &&
				!strings.HasSuffix(prev, ".") {
				b.WriteString("sqlite_")
			}
			b.WriteString(w)
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// sqliteRecursive is SQLITE_RECURSIVE (WITH RECURSIVE), which the driver does not name.
const sqliteRecursive = 33
