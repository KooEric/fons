package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Meerkatia/fons/internal/config"
)

// session sends requests through Serve and returns the replies by id.
func session(t *testing.T, s *Server, reqs ...string) map[float64]map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(reqs, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	replies := map[float64]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("bad reply %q: %v", line, err)
		}
		id, _ := m["id"].(float64)
		replies[id] = m
	}
	return replies
}

func call(id int, tool string, args map[string]any) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args}})
	return string(b)
}

// text returns the tool result text and whether it was an error.
func text(t *testing.T, reply map[string]any) (string, bool) {
	t.Helper()
	res, ok := reply["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", reply)
	}
	content := res["content"].([]any)[0].(map[string]any)
	isErr, _ := res["isError"].(bool)
	return content["text"].(string), isErr
}

func setup(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("FONS_HOME", home)
	t.Setenv("FONS_AUDIT", filepath.Join(home, "audit.jsonl"))
	dir := t.TempDir()
	t.Chdir(dir)
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "users.csv"), []byte("id,email,plan\n1,a@x.com,pro\n2,b@y.com,free\n3,c@z.com,pro\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "outside.csv"), []byte("secret\nhidden\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &config.File{Sources: map[string]config.Source{
		"users": {Kind: config.KindFiles, URL: filepath.Join(data, "users.csv")},
		"shop":  {Kind: config.KindPostgres, URL: "postgres://app:${FONS_T_SHOP_PW}@127.0.0.1:1/shop"},
	}}
	if err := config.Write(filepath.Join(home, "sources.yaml"), f); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestHandshakeAndToolList(t *testing.T) {
	setup(t)
	r := session(t, New(Options{Version: "test"}),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"nope"}`,
		`{"jsonrpc":"2.0","id":4,"method":"ping"}`,
	)
	init := r[1]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-06-18" || init["serverInfo"].(map[string]any)["name"] != "fons" {
		t.Fatalf("initialize: %v", init)
	}
	var names []string
	for _, tool := range r[2]["result"].(map[string]any)["tools"].([]any) {
		m := tool.(map[string]any)
		names = append(names, m["name"].(string))
		if m["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("%s is not marked read-only", m["name"])
		}
	}
	if strings.Join(names, ",") != "list_sources,list_tables,describe,peek,query" {
		t.Fatal(names)
	}
	if r[3]["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatal("unknown method must be -32601")
	}
	if _, ok := r[4]["result"]; !ok {
		t.Fatal("ping")
	}
	if len(r) != 4 {
		t.Fatalf("a notification must get no reply: %d replies", len(r))
	}
}

func TestUnknownProtocolVersionGetsTheLatest(t *testing.T) {
	setup(t)
	r := session(t, New(Options{}), `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if r[1]["result"].(map[string]any)["protocolVersion"] != protocolVersions[0] {
		t.Fatal(r[1])
	}
}

func TestQueryReturnsMaskedJSON(t *testing.T) {
	setup(t)
	r := session(t, New(Options{}),
		call(1, "query", map[string]any{"sql": "select plan, count(*) as n from users group by 1 order by 1"}),
		call(2, "peek", map[string]any{"table": "users", "rows": 2}),
		call(3, "list_sources", nil),
		call(4, "describe", map[string]any{"table": "users"}),
	)
	got, isErr := text(t, r[1])
	if isErr || got != `{"columns":["plan","n"],"row_count":2,"rows":[["free",1],["pro",2]],"truncated":false}` {
		t.Fatalf("%v %s", isErr, got)
	}
	peek, _ := text(t, r[2])
	if strings.Contains(peek, "a@x.com") || !strings.Contains(peek, `"masked_columns":["email"]`) {
		t.Fatal(peek)
	}
	sources, _ := text(t, r[3])
	if strings.Contains(sources, "FONS_T_SHOP_PW") || !strings.Contains(sources, `"name":"shop","kind":"postgres"`) {
		t.Fatal(sources)
	}
	desc, _ := text(t, r[4])
	if !strings.Contains(desc, `"email","VARCHAR"`) {
		t.Fatal(desc)
	}
}

func TestOnlyASingleSelectRuns(t *testing.T) {
	dir := setup(t)
	for i, q := range []string{
		"create table x as select 1",
		"copy (select * from users) to '" + filepath.Join(dir, "data", "leak.csv") + "'",
		"select 1; select 2",
		"attach '" + filepath.Join(dir, "new.duckdb") + "' as z",
		"set enable_external_access = true",
		"install httpfs",
		"pragma memory_limit = '64GB'",
		"select 1; drop table if exists users",
		"-- note\nselect 1;\n/* x */ create table y(i int)",
	} {
		r := session(t, New(Options{}), call(i+1, "query", map[string]any{"sql": q}))
		if msg, isErr := text(t, r[float64(i+1)]); !isErr {
			t.Errorf("%q ran: %s", q, msg)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "leak.csv")); !os.IsNotExist(err) {
		t.Fatal("COPY wrote a file")
	}
}

func TestFilesOutsideSourcesAreUnreachable(t *testing.T) {
	dir := setup(t)
	outside := filepath.Join(dir, "outside.csv")
	r := session(t, New(Options{}),
		call(1, "query", map[string]any{"sql": "select * from read_csv('" + outside + "')"}),
		call(2, "query", map[string]any{"sql": "select count(*) as n from users u, read_csv('" + outside + "')"}),
		call(3, "query", map[string]any{"sql": "select * from read_text('/etc/hostname')"}),
	)
	for id := 1; id <= 3; id++ {
		msg, isErr := text(t, r[float64(id)])
		if !isErr || strings.Contains(msg, "hidden") {
			t.Errorf("call %d read outside the sources: %s", id, msg)
		}
	}
}

func TestRowCapAndTruncation(t *testing.T) {
	setup(t)
	r := session(t, New(Options{MaxRows: 5}), call(1, "query", map[string]any{"sql": "select * from range(100)", "max_rows": 50}))
	got, _ := text(t, r[1])
	if !strings.Contains(got, `"row_count":5`) || !strings.Contains(got, `"truncated":true`) {
		t.Fatal(got)
	}
}

func TestSecretsNeverReachTheAgent(t *testing.T) {
	setup(t)
	t.Setenv("FONS_T_SHOP_PW", "hunter2-very-secret")
	r := session(t, New(Options{}),
		call(1, "list_tables", map[string]any{"source": "shop"}),
		call(2, "query", map[string]any{"sql": "select * from shop.public.orders"}),
	)
	for id := 1; id <= 2; id++ {
		msg, isErr := text(t, r[float64(id)])
		if !isErr {
			t.Fatalf("an unreachable database must fail: %s", msg)
		}
		if strings.Contains(msg, "hunter2-very-secret") {
			t.Fatalf("secret leaked: %s", msg)
		}
	}
}

func TestDatabaseNeedsATableName(t *testing.T) {
	setup(t)
	r := session(t, New(Options{}), call(1, "peek", map[string]any{"table": "shop"}))
	if msg, isErr := text(t, r[1]); !isErr || !strings.Contains(msg, "shop.public.orders") {
		t.Fatal(msg)
	}
}

func TestParseErrorKeepsServing(t *testing.T) {
	setup(t)
	r := session(t, New(Options{}), `not json`, `{"jsonrpc":"2.0","id":7,"method":"ping"}`)
	if _, ok := r[7]["result"]; !ok {
		t.Fatal("server stopped after a bad line")
	}
}
