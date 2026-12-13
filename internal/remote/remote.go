// Package remote runs queries inside a warehouse or query engine, in its own SQL dialect:
// Amazon Redshift, Trino and PrestoDB (and through them Hive, Iceberg and Delta tables).
//
// Nothing is copied into fons first. Every query must be one read-only statement, and it
// runs inside a READ ONLY transaction, so the server refuses writes even if the statement
// check missed one. Results stream back and stop at the caller's row limit.
package remote

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"              // registers "pgx"
	"github.com/prestodb/presto-go-client/presto" // registers "presto"
	_ "github.com/trinodb/trino-go-client/trino"  // registers "trino"

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/plugin"
	"github.com/Meerkatia/fons/internal/sqltext"
)

// Conn is an open connection to one remote source.
type Conn struct {
	Name    string
	Kind    string
	Catalog string // Trino and Presto: the catalog named in the URL, such as hive
	Schema  string // the schema named in the URL; public for Redshift
	db      *sql.DB
	tx      bool
	// extended is set when the server reports standard_conforming_strings other than on
	// (some Redshift clusters): pgx refuses simple-protocol queries there, so queries go
	// over the extended protocol, with no client-side escaping, instead.
	extended atomic.Bool
	plugin   string // path of the fons-<kind> plugin that runs queries, for plugin kinds
	dsn      string // the plugin's DSN, sent on its stdin

	// MaxRows, when above 0, tells a plugin how many rows will be read at most, so a
	// driver that cannot stream (Spark) fetches no more than that.
	MaxRows int
}

// pluginKinds run through a separate fons-<kind> executable that holds the driver.
var pluginKinds = map[string]bool{config.KindSnowflake: true, config.KindSpark: true}

// Target is how to reach a source with a Go database driver.
type Target struct {
	Driver  string
	DSN     string
	Catalog string
	Schema  string
	ReadTx  bool // run every query in a READ ONLY transaction
}

// Resolve turns a source's URL into a driver and DSN. Environment references are expanded here.
//
//	redshift://user:${PW}@host:5439/db[?sslmode=...]
//	trino://user:${PW}@host[:443]/catalog[/schema]   (https; trino+http:// for plain http)
//	presto://user:${PW}@host[:443]/catalog[/schema]  (https; presto+http:// for plain http)
//	snowflake://user:${PW}@account/database[/schema][?warehouse=WH&role=ROLE]
//	spark://host[:15002][/database][?token=${TOKEN}&use_ssl=true&user_id=me]  (Spark Connect; sc:// too)
//
// Snowflake has no read-only transaction: there the statement check is the guard, so
// connect with a role that can only read. Any gosnowflake DSN parameter (authenticator,
// private_key_file, ...) passes through the query string.
// readonly_tx=false in the query string turns off the READ ONLY transaction, for a server
// that refuses explicit transactions; the single read-only statement check still applies.
func Resolve(src config.Entry) (Target, error) {
	loc, err := config.ExpandEntry(src)
	if err != nil {
		return Target{}, fmt.Errorf("source %s: %w", src.Name, err)
	}
	u, err := url.Parse(loc)
	if err != nil {
		return Target{}, fmt.Errorf("source %s: the URL does not parse; percent-encode special characters in the password", src.Name)
	}
	q := u.Query()
	t := Target{ReadTx: true}
	if v := q.Get("readonly_tx"); v != "" {
		t.ReadTx = v != "false" && v != "0" && v != "off"
		q.Del("readonly_tx")
	}
	switch src.Kind {
	case config.KindRedshift:
		if u.Scheme != "redshift" {
			return Target{}, fmt.Errorf("source %s: a redshift URL starts with redshift://", src.Name)
		}
		if u.Port() == "" {
			u.Host += ":5439"
		}
		if q.Get("sslmode") == "" {
			q.Set("sslmode", "require")
		}
		// Redshift speaks an old Postgres protocol: the simple protocol avoids the
		// prepared-statement and type-loading round trips it does not support well.
		q.Set("default_query_exec_mode", "simple_protocol")
		if q.Get("application_name") == "" {
			q.Set("application_name", "fons")
		}
		u.Scheme = "postgres"
		u.RawQuery = q.Encode()
		t.Driver, t.DSN, t.Schema = "pgx", u.String(), "public"
		return t, nil
	case config.KindTrino, config.KindPresto:
		scheme := "https"
		switch u.Scheme {
		case src.Kind:
		case src.Kind + "+http":
			scheme = "http"
		case src.Kind + "+https":
		default:
			return Target{}, fmt.Errorf("source %s: a %s URL starts with %s:// (or %s+http:// without TLS)", src.Name, src.Kind, src.Kind, src.Kind)
		}
		if u.User == nil || u.User.Username() == "" {
			return Target{}, fmt.Errorf("source %s: put a user name in the URL, for example %s://me@host/hive", src.Name, src.Kind)
		}
		if u.Port() == "" {
			if scheme == "https" {
				u.Host += ":443"
			} else {
				u.Host += ":8080"
			}
		}
		path := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(path) > 0 && path[0] != "" {
			t.Catalog = path[0]
			q.Set("catalog", path[0])
		}
		if len(path) > 1 && path[1] != "" {
			t.Schema = path[1]
			q.Set("schema", path[1])
		}
		if len(path) > 2 {
			return Target{}, fmt.Errorf("source %s: the URL path is /catalog/schema at most", src.Name)
		}
		if src.Kind == config.KindTrino && q.Get("source") == "" {
			q.Set("source", "fons")
		}
		u.Scheme, u.Path, u.RawQuery = scheme, "", q.Encode()
		t.Driver, t.DSN = src.Kind, u.String()
		return t, nil
	case config.KindSnowflake:
		if u.Scheme != "snowflake" || u.Host == "" {
			return Target{}, fmt.Errorf("source %s: a snowflake URL looks like snowflake://user:${PW}@account/database/schema?warehouse=WH", src.Name)
		}
		path := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(path) > 2 {
			return Target{}, fmt.Errorf("source %s: the URL path is /database/schema at most", src.Name)
		}
		if len(path) > 0 && path[0] != "" {
			t.Catalog = path[0]
		}
		if len(path) > 1 {
			t.Schema = path[1]
		}
		if q.Get("application") == "" {
			q.Set("application", "fons")
		}
		t.ReadTx = false // Snowflake ignores READ ONLY; the statement check guards it
		u.Scheme = ""
		u.RawQuery = q.Encode()
		t.Driver, t.DSN = "snowflake", strings.TrimPrefix(u.String(), "//")
		return t, nil
	case config.KindSpark:
		if (u.Scheme != "spark" && u.Scheme != "sc") || u.Hostname() == "" {
			return Target{}, fmt.Errorf("source %s: a spark URL looks like spark://host:15002/database?token=${TOKEN}", src.Name)
		}
		if u.User != nil {
			return Target{}, fmt.Errorf("source %s: put the Spark Connect token in ?token=${VAR}, not before the host", src.Name)
		}
		host := u.Host
		if u.Port() == "" {
			host += ":15002"
		}
		if db := strings.Trim(u.Path, "/"); db != "" {
			if strings.Contains(db, "/") {
				return Target{}, fmt.Errorf("source %s: the URL path is /database at most", src.Name)
			}
			t.Schema = db
		}
		// Spark Connect's own form: sc://host:port/;key=value;key=value
		dsn := "sc://" + host
		keys := make([]string, 0, len(q))
		for k := range q {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if len(keys) > 0 {
			dsn += "/"
		}
		for _, k := range keys {
			dsn += ";" + k + "=" + q.Get(k)
		}
		t.ReadTx = false
		t.Driver, t.DSN = "spark", dsn
		return t, nil
	}
	return Target{}, fmt.Errorf("source %s: %s is not a remote kind", src.Name, src.Kind)
}

// Open connects to a remote source. It does not run a query yet.
func Open(src config.Entry) (*Conn, error) {
	t, err := Resolve(src)
	if err != nil {
		return nil, err
	}
	if pluginKinds[src.Kind] {
		path, err := plugin.Find(src.Kind)
		if err != nil {
			return nil, err
		}
		return &Conn{Name: src.Name, Kind: src.Kind, Catalog: t.Catalog, Schema: t.Schema, plugin: path, dsn: t.DSN}, nil
	}
	c := &Conn{Name: src.Name, Kind: src.Kind, Catalog: t.Catalog, Schema: t.Schema, tx: t.ReadTx}
	if t.Driver == "pgx" {
		cfg, err := pgx.ParseConfig(t.DSN)
		if err != nil {
			return nil, Redact(fmt.Errorf("source %s: %w", src.Name, err), src)
		}
		c.db = stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(_ context.Context, pc *pgx.Conn) error {
			c.extended.Store(pc.PgConn().ParameterStatus("standard_conforming_strings") != "on")
			return nil
		}))
	} else {
		db, err := sql.Open(t.Driver, t.DSN)
		if err != nil {
			return nil, Redact(fmt.Errorf("source %s: %w", src.Name, err), src)
		}
		c.db = db
	}
	c.db.SetMaxOpenConns(1)
	return c, nil
}

// Close ends the connection.
func (c *Conn) Close() error {
	if c.db == nil {
		return nil
	}
	return c.db.Close()
}

// Rows is a running query, from a Go driver or a plugin. Close it to end the query and
// its transaction.
type Rows struct {
	rows   *sql.Rows
	tx     *sql.Tx
	conn   *sql.Conn
	stream *plugin.Stream
}

// Columns are the result's column names.
func (r *Rows) Columns() ([]string, error) {
	if r.stream != nil {
		return r.stream.Columns()
	}
	return r.rows.Columns()
}

// ColumnTypes describe the result's columns.
func (r *Rows) ColumnTypes() ([]plugin.ColType, error) {
	if r.stream != nil {
		return r.stream.ColumnTypes(), nil
	}
	types, err := r.rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	out := make([]plugin.ColType, len(types))
	for i, t := range types {
		c := plugin.ColType{Name: t.Name(), Type: t.DatabaseTypeName()}
		if p, s, ok := t.DecimalSize(); ok {
			c.Precision, c.Scale, c.HasSize = p, s, true
		}
		out[i] = c
	}
	return out, nil
}

// Next moves to the next row.
func (r *Rows) Next() bool {
	if r.stream != nil {
		return r.stream.Next()
	}
	return r.rows.Next()
}

// Scan copies the current row into dest.
func (r *Rows) Scan(dest ...any) error {
	if r.stream != nil {
		return r.stream.Scan(dest...)
	}
	return r.rows.Scan(dest...)
}

// Err is the error that ended the rows, if any. The Presto client ends every result with
// its own EOF error carrying the query id; that is a normal end, not a failure.
func (r *Rows) Err() error {
	if r.stream != nil {
		return r.stream.Err()
	}
	err := r.rows.Err()
	var eof *presto.EOF
	if errors.As(err, &eof) {
		return nil
	}
	return err
}

// Close stops reading and rolls back the read-only transaction.
func (r *Rows) Close() error {
	if r.stream != nil {
		return r.stream.Close()
	}
	err := r.rows.Close()
	if r.tx != nil {
		_ = r.tx.Rollback()
	}
	if r.conn != nil {
		_ = r.conn.Close()
	}
	return err
}

// Query checks that q is one read-only statement and runs it inside the source.
func (c *Conn) Query(ctx context.Context, q string) (*Rows, error) {
	if err := CheckReadOnly(q); err != nil {
		return nil, err
	}
	return c.query(ctx, q)
}

// query runs SQL that fons wrote itself (catalog lookups), still in a read-only transaction.
func (c *Conn) query(ctx context.Context, q string) (*Rows, error) {
	q = strings.TrimRight(strings.TrimSpace(q), ";")
	if c.plugin != "" {
		s, err := plugin.Run(ctx, c.plugin, plugin.Request{DSN: c.dsn, SQL: q, MaxRows: c.MaxRows})
		if err != nil {
			return nil, err
		}
		return &Rows{stream: s}, nil
	}
	if !c.tx {
		conn, err := c.db.Conn(ctx) // opens the connection, so extended is known
		if err != nil {
			return nil, err
		}
		rows, err := conn.QueryContext(ctx, q, c.mode()...)
		if err != nil {
			conn.Close()
			return nil, err
		}
		return &Rows{rows: rows, conn: conn}, nil
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, q, c.mode()...)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return &Rows{rows: rows, tx: tx}, nil
}

// mode is the pgx query mode argument for this server: none (the simple protocol set in the
// DSN), or the extended protocol where the simple one is refused. Never a query parameter.
func (c *Conn) mode() []any {
	if c.extended.Load() {
		return []any{pgx.QueryExecModeExec}
	}
	return nil
}

// Ping runs SELECT 1 and returns the server's version when it can tell.
func (c *Conn) Ping(ctx context.Context) (string, error) {
	rows, err := c.query(ctx, "SELECT version()")
	if err != nil {
		// PrestoDB has no version() function on every release; fall back to a bare probe.
		rows, err = c.query(ctx, "SELECT 1")
		if err != nil {
			return "", err
		}
	}
	defer rows.Close()
	var v any
	if rows.Next() {
		if err := rows.Scan(&v); err != nil {
			return "", err
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if s, ok := v.(string); ok {
		return s, nil
	}
	return "", nil
}

// ErrNotReadOnly is returned for anything but one read-only statement.
var ErrNotReadOnly = sqltext.ErrNotReadOnly

// CheckReadOnly accepts exactly one statement that starts with a read-only keyword and has
// no writing keyword anywhere. The READ ONLY transaction is the second line of defence.
func CheckReadOnly(q string) error { return sqltext.CheckReadOnly(q) }

// Redact hides the secrets a source's URL refers to in an error message.
func Redact(err error, srcs ...config.Entry) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	changed := false
	for _, s := range srcs {
		for _, secret := range config.SecretValues(s.URL) {
			if strings.Contains(msg, secret) {
				msg = strings.ReplaceAll(msg, secret, "•••")
				changed = true
			}
			if enc := url.QueryEscape(secret); enc != secret && strings.Contains(msg, enc) {
				msg = strings.ReplaceAll(msg, enc, "•••")
				changed = true
			}
		}
	}
	if !changed {
		return err
	}
	return errors.New(msg)
}
