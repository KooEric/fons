package mcp

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Meerkatia/fons/internal/audit"
	"github.com/Meerkatia/fons/internal/config"
)

// policySetup registers a DuckDB file with two schemas, under a policy.
func policySetup(t *testing.T) {
	t.Helper()
	setup(t)
	path := filepath.Join(t.TempDir(), "wh.duckdb")
	db, err := sql.Open("duckdb", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"CREATE TABLE users (id INT, email VARCHAR, note VARCHAR)",
		"INSERT INTO users VALUES (1, 'a@x.com', 'vip'), (2, 'b@y.com', 'n'), (3, 'c@z.com', 'n')",
		"CREATE SCHEMA hr",
		"CREATE TABLE hr.salaries (id INT, pay INT)",
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	home := os.Getenv("FONS_HOME")
	f, err := config.Read(filepath.Join(home, "sources.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	f.Sources["wh"] = config.Source{Kind: config.KindDuckDB, URL: path, Policy: &config.Policy{
		Deny: []string{"hr.*"}, Mask: []string{"note"}, MaxRows: 2,
	}}
	if err := config.Write(filepath.Join(home, "sources.yaml"), f); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyInMCP(t *testing.T) {
	policySetup(t)
	r := session(t, New(Options{NoMask: true}),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"claude-code","version":"9.9"}}}`,
		call(2, "query", map[string]any{"sql": "select id, note from wh.users order by id"}),
		call(3, "query", map[string]any{"sql": "select * from wh.hr.salaries"}),
		call(4, "peek", map[string]any{"table": "wh.hr.salaries"}),
		call(5, "query", map[string]any{"sql": "select id from wh.users where note = 'vip'"}),
		call(6, "peek", map[string]any{"table": "wh.main.users", "rows": 10}),
		call(7, "list_tables", map[string]any{"source": "wh"}),
	)
	if got, _ := text(t, r[7]); strings.Contains(got, "salaries") || !strings.Contains(got, "main.users") {
		t.Errorf("list_tables shows a denied table: %s", got)
	}
	got, isErr := text(t, r[2])
	if isErr || !strings.Contains(got, `"masked_columns":["note"]`) || strings.Contains(got, "vip") || !strings.Contains(got, `"truncated":true`) || !strings.Contains(got, `"row_count":2`) {
		t.Fatalf("query: %v %s", isErr, got)
	}
	for _, id := range []float64{3, 4} {
		if got, isErr := text(t, r[id]); !isErr || !strings.Contains(got, "is denied") {
			t.Errorf("%v: %v %s", id, isErr, got)
		}
	}
	if got, isErr := text(t, r[5]); !isErr || !strings.Contains(got, "column note is masked") {
		t.Errorf("filter on masked column: %v %s", isErr, got)
	}
	// --no-mask is the person's choice for name-based masking; the policy still masks.
	if got, _ := text(t, r[6]); strings.Contains(got, "vip") || !strings.Contains(got, "a@x.com") || !strings.Contains(got, `"row_count":2`) {
		t.Errorf("peek: %s", got)
	}

	f, _, err := audit.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	entries, err := audit.Read(f, audit.Filter{}, 0)
	if err != nil || len(entries) != 6 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	first := entries[0]
	if first.Surface != "mcp" || first.Client != "claude-code 9.9" || first.Command != "query" || first.Outcome != audit.OK ||
		first.Rows == nil || *first.Rows != 2 || strings.Join(first.Sources, ",") != "wh" {
		t.Errorf("first entry: %+v", first)
	}
	refused, _ := audit.Read(mustOpen(t), audit.Filter{Outcome: audit.Refused}, 0)
	if len(refused) != 3 {
		t.Errorf("%d refused entries, want 3", len(refused))
	}
}

func mustOpen(t *testing.T) *os.File {
	t.Helper()
	f, _, err := audit.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestAuditOffAndHash(t *testing.T) {
	setup(t)
	t.Setenv("FONS_AUDIT_SQL", "hash")
	session(t, New(Options{}), call(1, "query", map[string]any{"sql": "select count(*) from users"}))
	b, err := os.ReadFile(os.Getenv("FONS_AUDIT"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "count(*)") || !strings.Contains(string(b), `"sql_sha256":"`) {
		t.Errorf("hash mode kept the SQL: %s", b)
	}
	path := os.Getenv("FONS_AUDIT")
	t.Setenv("FONS_AUDIT", "off")
	session(t, New(Options{}), call(1, "query", map[string]any{"sql": "select 1"}))
	if after, _ := os.ReadFile(path); len(after) != len(b) {
		t.Error("FONS_AUDIT=off still wrote a record")
	}
}
