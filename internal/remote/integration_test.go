package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KooEric/fons/internal/config"
	"github.com/KooEric/fons/internal/engine"
)

// Live tests run only when a server is given, as CI does with containers:
//
//	FONS_IT_REDSHIFT  redshift://user:${PW}@host:5439/db?sslmode=disable (a Postgres works)
//	FONS_IT_TRINO     trino+http://user@localhost:8080/tpch/tiny
//	FONS_IT_PRESTO    presto+http://user@localhost:8081/tpch/tiny
//	FONS_IT_SPARK     spark://localhost:15002/sales (needs fons-spark in FONS_PLUGIN_DIR
//	                  and a sales.people table)
//
// Spark has no read-only transaction: the write below is refused by the statement check
// that fons-spark runs again on its own side.
//
// The Postgres stand-in for Redshift needs the svv_tables and svv_columns views and a
// sales.orders table; see .github/workflows/ci.yml.
func live(t *testing.T, kind, env string) (*Conn, config.Entry) {
	t.Helper()
	url := os.Getenv(env)
	if url == "" {
		t.Skipf("%s not set", env)
	}
	src := config.Entry{Name: "it", Source: config.Source{Kind: kind, URL: url}}
	c, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, src
}

type liveCase struct {
	kind, env, table, write string
}

var liveCases = []liveCase{
	{config.KindRedshift, "FONS_IT_REDSHIFT", "sales.orders", "CREATE TABLE fons_should_fail AS SELECT 1 AS a"},
	{config.KindTrino, "FONS_IT_TRINO", "customer", "CREATE TABLE memory.default.fons_should_fail AS SELECT 1 AS a"},
	{config.KindPresto, "FONS_IT_PRESTO", "customer", "CREATE TABLE memory.default.fons_should_fail AS SELECT 1 AS a"},
	{config.KindSpark, "FONS_IT_SPARK", "people", "CREATE TABLE fons_should_fail AS SELECT 1 AS a"},
}

func TestLive(t *testing.T) {
	for _, lc := range liveCases {
		t.Run(lc.kind, func(t *testing.T) {
			c, _ := live(t, lc.kind, lc.env)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()

			if _, err := c.Ping(ctx); err != nil {
				t.Fatalf("ping: %v", err)
			}

			// The server itself refuses a write in the READ ONLY transaction, even when
			// the statement check is skipped.
			rows, err := c.Run(ctx, lc.write)
			if err == nil {
				for rows.Next() {
				}
				err = rows.Err()
				rows.Close()
			}
			if err == nil || !readOnlyRefusal(err) {
				t.Fatalf("%s: write was not refused as read-only: %v", lc.kind, err)
			}

			schema := c.Schema
			q, err := c.TablesSQL("", schema)
			if err != nil {
				t.Fatal(err)
			}
			if n := count(t, c, ctx, q); n == 0 {
				t.Fatalf("no tables listed by %s", q)
			}
			tb, err := c.ParseTable(strings.Split(lc.table, "."))
			if err != nil {
				t.Fatal(err)
			}
			if n := count(t, c, ctx, c.ColumnsSQL(tb)); n == 0 {
				t.Fatalf("no columns for %s", lc.table)
			}

			e, err := engine.Open(ctx, engine.Options{MemoryLimit: "256MB"})
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			rows, err = c.Query(ctx, "SELECT * FROM "+tb.Ref())
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "out.parquet")
			n, err := Pull(ctx, e, rows, out, "parquet")
			if err != nil {
				t.Fatal(err)
			}
			var back int64
			if err := e.DB().QueryRowContext(ctx, "SELECT count(*) FROM read_parquet("+engine.Quote(out)+")").Scan(&back); err != nil {
				t.Fatal(err)
			}
			if n == 0 || back != n {
				t.Fatalf("pulled %d rows, file has %d", n, back)
			}
		})
	}
}

func count(t *testing.T, c *Conn, ctx context.Context, q string) int {
	t.Helper()
	rows, err := c.Run(ctx, q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// readOnlyRefusal recognises each server's "read-only transaction" error.
func readOnlyRefusal(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "read-only") || strings.Contains(m, "read only")
}
