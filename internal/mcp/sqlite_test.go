package mcp

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/Meerkatia/fons/internal/config"
)

// SQL written for SQLite or Cloudflare D1 runs in SQLite itself on a sqlite source, under
// the same policy, and an unqualified table name cannot reach a denied table.
func TestSQLiteNative(t *testing.T) {
	sqliteSource(t, false)
	r := session(t, New(Options{Format: "json"}),
		call(1, "query", map[string]any{"sql": "select count(*) as n from lite.users where created_at >= date('2026-01-10', '-7 days')"}),
		call(2, "query", map[string]any{"sql": "select 7/2 as x from lite.users limit 1"}),
		call(3, "query", map[string]any{"sql": "select id, provider_id from lite.users order by id"}),
		call(4, "query", map[string]any{"sql": "select * from lite.push_tokens"}),
		call(5, "query", map[string]any{"sql": "select u.id from lite.users u, push_tokens p where p.user_id = u.id"}),
		call(6, "query", map[string]any{"sql": "select token from push_tokens"}),
		call(7, "query", map[string]any{"sql": "select id from lite.users; delete from lite.users"}),
		call(8, "query", map[string]any{"sql": "select u.id, exists (select 1 from lite.push_tokens p where p.user_id = u.id) as has_token from lite.users u"}),
		call(9, "query", map[string]any{"sql": "select name from lite.users u, pragma_table_info('push_tokens')"}),
		call(10, "query", map[string]any{"sql": "select u.id, exists (select 1 from lite.users v where v.id > u.id) as has_later from lite.users u order by 1"}),
		// list_tables shows main.<table>; SQLite still runs it, with SQLite's answer
		call(11, "query", map[string]any{"sql": "select 7/2 as x from lite.main.users limit 1"}),
		// SQLite SQL that DuckDB's parser refuses: SQLite's authorizer applies the policy
		call(12, "query", map[string]any{"sql": "select count(*) as days from lite.main.users where date(created_at, 'weekday 0', '-6 days') <= '2026-01-05'"}),
		call(13, "query", map[string]any{"sql": "select count(*) as n from lite.users where provider_id like 'k%' limit 0, 5"}),
		call(14, "query", map[string]any{"sql": "select count(*) as n from lite.users u where exists (select 1 from push_tokens p where p.user_id = u.id) limit 0, 5"}),
		call(15, "query", map[string]any{"sql": "select 'lite.main.users' as s, id from lite.main.users where id = 1"}),
		call(16, "query", map[string]any{"sql": "select name from lite.sqlite_master"}),
		call(17, "query", map[string]any{"sql": "select id from lite.main.users order by id limit 1, 1"}),
		call(18, "query", map[string]any{"sql": "select * from lite.users limit 0, 1"}),
	)
	want := map[float64]string{1: `[[2]]`, 2: `[[3]]`, 10: `[[1,1],[2,1],[3,0]]`, 11: `[[3]]`, 12: `[[3]]`, 15: `[["lite.main.users",1]]`, 17: `[[2]]`}
	for id, w := range want {
		got, isErr := text(t, r[id])
		if isErr || !strings.Contains(strings.ReplaceAll(got, " ", ""), `"rows":`+w) {
			t.Errorf("%v: %v %s", id, isErr, got)
		}
	}
	if got, isErr := text(t, r[3]); isErr || strings.Contains(got, "kakao") || !strings.Contains(got, "provider_id") {
		t.Errorf("mask: %v %s", isErr, got)
	}
	for _, id := range []float64{4, 5, 6, 7, 8, 9, 13, 14, 16, 18} {
		if testing.Verbose() {
			g, _ := text(t, r[id])
			t.Logf("%v: %s", id, g)
		}
		got, isErr := text(t, r[id])
		if !isErr || strings.Contains(got, "tok-secret") || strings.Contains(got, "push_tokens\t") {
			t.Errorf("%v should be refused: %v %s", id, isErr, got)
		}
	}
}

// With the SQLite file as the only local source, SQL pasted from the app's code (FROM users)
// runs there, and the authorizer still keeps out denied tables.
func TestSQLiteSoleSource(t *testing.T) {
	sqliteSource(t, true)
	r := session(t, New(Options{Format: "json"}),
		`{"jsonrpc":"2.0","id":9,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"t","version":"1"}}}`,
		call(4, "query", map[string]any{"sql": "select count(*) from users where created_at >= DATE '2026-01-01' - INTERVAL 7 DAY and created_at < date('now')"}),
		call(1, "query", map[string]any{"sql": "select count(*) as n from users where created_at >= date('2026-01-10', '-7 days')"}),
		call(2, "query", map[string]any{"sql": "select token from push_tokens"}),
		call(3, "query", map[string]any{"sql": "select u.id from users u join push_tokens p on p.user_id = u.id"}),
	)
	if got, isErr := text(t, r[1]); isErr || !strings.Contains(strings.ReplaceAll(got, " ", ""), `"rows":[[2]]`) {
		t.Errorf("bare names: %v %s", isErr, got)
	}
	if res, _ := r[9]["result"].(map[string]any); !strings.Contains(fmt.Sprint(res["instructions"]), "SQLite source runs SQLite SQL") {
		t.Errorf("instructions: %v", res["instructions"])
	}
	if got, isErr := text(t, r[4]); !isErr || !strings.HasPrefix(got, "as SQLite SQL:") || !strings.Contains(got, "as DuckDB SQL:") {
		t.Errorf("both errors, SQLite's first: %v %s", isErr, got)
	}
	for _, id := range []float64{2, 3} {
		if got, isErr := text(t, r[id]); !isErr || strings.Contains(got, "tok-secret") {
			t.Errorf("%v should be refused: %v %s", id, isErr, got)
		}
	}
}

// sqliteSource registers a SQLite file as source lite under a policy: push_tokens denied,
// provider_id masked. sole leaves it the only source.
func sqliteSource(t *testing.T, sole bool) {
	t.Helper()
	setup(t)
	path := filepath.Join(t.TempDir(), "app.sqlite")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"CREATE TABLE users (id INTEGER, provider_id TEXT, created_at TEXT)",
		"INSERT INTO users VALUES (1, 'kakao-123', '2026-01-01'), (2, 'naver-456', '2026-01-05'), (3, 'google-789', '2026-01-09')",
		"CREATE TABLE push_tokens (user_id INTEGER, token TEXT)",
		"INSERT INTO push_tokens VALUES (1, 'tok-secret')",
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
	if sole {
		f.Sources = map[string]config.Source{}
	}
	f.Sources["lite"] = config.Source{Kind: config.KindSQLite, URL: path, Policy: &config.Policy{
		Deny: []string{"push_tokens"}, Mask: []string{"provider_id"},
	}}
	if err := config.Write(filepath.Join(home, "sources.yaml"), f); err != nil {
		t.Fatal(err)
	}
}
