package engine

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	_ "github.com/mattn/go-sqlite3" // SQLite itself, for SQL written for SQLite or Cloudflare D1

	"github.com/KooEric/fons/internal/config"
	"github.com/KooEric/fons/internal/sqltext"
)

// SQLite runs a query in SQLite itself when it reads one SQLite source and nothing else,
// so SQL copied from a SQLite or Cloudflare D1 code base (date('now', '-7 days'),
// strftime('%Y', x), integer division) runs as written and gives SQLite's answer.
//
// ran is false when the query does not qualify and the caller should use DuckDB. When it
// ran and SQLite refused the query (DuckDB syntax such as date_diff or ::), err is
// SQLite's error and the caller should try DuckDB before reporting it.
//
// Policy checks are the caller's and come first. This adds its own limits: one statement,
// one that DuckDB's parser reads as a SELECT; every table named <source>.<table>, so an
// unqualified name cannot reach a table the policy checked under another name; no table
// functions (pragma_table_info and the like); the file attached read-only and the
// connection set to query_only.
func (e *Engine) SQLite(ctx context.Context, srcs []config.Entry, q string) (rows *sql.Rows, done func(), ran bool, err error) {
	if len(srcs) != 1 || srcs[0].Kind != config.KindSQLite || sqltext.Count(q) != 1 {
		return nil, nil, false, nil
	}
	src := srcs[0]
	refs, perr := e.TablesInSQLite(ctx, q)
	if perr != nil || len(refs.Functions) > 0 || len(refs.Shows) > 0 {
		return nil, nil, false, nil
	}
	for _, p := range refs.Tables {
		if len(p) != 2 || !strings.EqualFold(p[0], src.Name) {
			return nil, nil, false, nil
		}
	}
	loc, err := config.ExpandEntry(src)
	if err != nil {
		return nil, nil, false, err
	}
	path, err := filepath.Abs(strings.TrimPrefix(loc, "sqlite:"))
	if err != nil {
		return nil, nil, false, err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // C:/data/app.db; SQLite drops the slash before a drive letter
	}
	db, err := sql.Open("sqlite3", "file::memory:")
	if err != nil {
		return nil, nil, false, err
	}
	db.SetMaxOpenConns(1)
	uri := (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "mode=ro"}).String()
	for _, s := range []string{
		fmt.Sprintf("ATTACH DATABASE %s AS %s", quote(uri), ident(src.Name)),
		"PRAGMA query_only = 1",
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			db.Close()
			return nil, nil, false, fmt.Errorf("source %s: %w", src.Name, err)
		}
	}
	rows, err = db.QueryContext(ctx, q)
	if err != nil {
		db.Close()
		return nil, nil, true, err
	}
	return rows, func() { rows.Close(); db.Close() }, true, nil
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
