package plugin

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
)

// The test binary doubles as a plugin: with FONS_PLUGIN_TEST_SERVE=1 it serves queries
// with DuckDB, the way fons-snowflake serves them with the Snowflake driver.
func TestMain(m *testing.M) {
	if os.Getenv("FONS_PLUGIN_TEST_SERVE") == "1" {
		_ = Serve(context.Background(), "duckdb", os.Stdin, os.Stdout)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func run(t *testing.T, sql string) (*Stream, error) {
	t.Helper()
	t.Setenv("FONS_PLUGIN_TEST_SERVE", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return Run(ctx, os.Args[0], Request{DSN: "", SQL: sql})
}

func TestRoundTripKeepsTypes(t *testing.T) {
	s, err := run(t, `SELECT 1::BIGINT AS id, 'a' AS name, 1.5::DOUBLE AS ratio, 12.34::DECIMAL(10,2) AS amount,
		TIMESTAMP '2024-01-02 03:04:05' AS ts, NULL AS nothing, true AS ok FROM range(3)`)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cols, _ := s.Columns()
	if strings.Join(cols, ",") != "id,name,ratio,amount,ts,nothing,ok" {
		t.Fatalf("columns %v", cols)
	}
	n := 0
	for s.Next() {
		var id, name, ratio, amount, ts, nothing, ok any
		if err := s.Scan(&id, &name, &ratio, &amount, &ts, &nothing, &ok); err != nil {
			t.Fatal(err)
		}
		if id != int64(1) || name != "a" || ratio != 1.5 || ok != true || nothing != nil {
			t.Fatalf("row %v %v %v %v %v", id, name, ratio, ok, nothing)
		}
		if _, isTime := ts.(time.Time); !isTime {
			t.Fatalf("ts is %T", ts)
		}
		n++
	}
	if err := s.Err(); err != nil || n != 3 {
		t.Fatalf("rows %d err %v", n, err)
	}
}

func TestPluginRefusesWrites(t *testing.T) {
	for _, q := range []string{"CREATE TABLE x AS SELECT 1", "SELECT 1; SELECT 2", "SELECT * INTO y FROM x"} {
		if _, err := run(t, q); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Errorf("%q: %v", q, err)
		}
	}
}

func TestErrorsAndEarlyClose(t *testing.T) {
	if _, err := run(t, "SELECT * FROM no_such_table"); err == nil || !strings.Contains(err.Error(), "no_such_table") {
		t.Errorf("bad table: %v", err)
	}
	s, err := run(t, "SELECT * FROM range(100000000)")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Next() {
		t.Fatal("no first row")
	}
	start := time.Now()
	s.Close() // stops the plugin instead of reading 100 million rows
	if time.Since(start) > 5*time.Second {
		t.Fatal("close did not stop the plugin")
	}
}

func TestFindLooksInPluginDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FONS_PLUGIN_DIR", dir)
	t.Setenv("PATH", "")
	if _, err := Find("nosuch"); err == nil || !strings.Contains(err.Error(), "go install") {
		t.Fatalf("missing plugin: %v", err)
	}
	if err := os.WriteFile(dir+"/fons-nosuch", []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p, err := Find("nosuch"); err != nil || p != dir+"/fons-nosuch" {
		t.Fatalf("got %q %v", p, err)
	}
}
