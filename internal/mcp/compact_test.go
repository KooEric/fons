package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompactFormat(t *testing.T) {
	policySetup(t)
	r := session(t, New(Options{Format: "compact"}),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"t","version":"1"}}}`,
		call(2, "query", map[string]any{"sql": "select id, email, 1234567.5::double AS big, NULL AS n, 'a\tb\nc' AS odd from wh.users order by id"}),
		call(3, "list_tables", map[string]any{"source": "wh", "columns": true}),
		call(4, "list_sources", map[string]any{}),
		call(5, "peek", map[string]any{"table": "users"}),
	)
	got, isErr := text(t, r[2])
	want := "id\temail\tbig\tn\todd\n1\t•••\t1234567.5\tNULL\ta b\\nc\n2\t•••\t1234567.5\tNULL\ta b\\nc\n(2 rows; cut at the row cap; aggregate in SQL, or pass a larger max_rows; masked: email)"
	if isErr || got != want {
		t.Errorf("compact query:\n%q\nwant\n%q", got, want)
	}
	got, _ = text(t, r[3])
	if !strings.Contains(got, "main.users\t3\tid int, email varchar, note varchar") || strings.Contains(got, "salaries") {
		t.Errorf("list_tables columns=true: %s", got)
	}
	got, _ = text(t, r[4])
	if !strings.Contains(got, "wh\tduckdb\tlocal") {
		t.Errorf("list_sources: %s", got)
	}
	got, _ = text(t, r[5])
	if !strings.HasPrefix(got, "id\temail\tplan\n") || !strings.Contains(got, "long text cut") {
		t.Errorf("peek: %s", got)
	}
}

func TestPeekCutsLongCells(t *testing.T) {
	long := strings.Repeat("x", 200)
	got := compact("peek", map[string]any{"columns": []string{"a"}, "rows": [][]any{{long}}})
	if strings.Contains(got, long) || !strings.Contains(got, "…") {
		t.Errorf("peek kept a 200-character cell: %s", got)
	}
	got = compact("query", map[string]any{"columns": []string{"a"}, "rows": [][]any{{long}}})
	if !strings.Contains(got, long) {
		t.Errorf("query must not cut cells")
	}
}

func TestDescribeSeveralTables(t *testing.T) {
	policySetup(t)
	r := session(t, New(Options{Format: "compact"}),
		call(1, "describe", map[string]any{"table": "wh.main.users, users"}),
		call(2, "describe", map[string]any{"table": "wh.main.users, wh.hr.salaries"}),
	)
	got, isErr := text(t, r[1])
	if isErr || !strings.Contains(got, "wh.main.users\tid int, email varchar, note varchar") || !strings.Contains(got, "users\tid bigint") {
		t.Errorf("describe two tables: %s", got)
	}
	if got, isErr := text(t, r[2]); !isErr || !strings.Contains(got, "salaries") {
		t.Errorf("a denied table in the list must refuse the call: %s", got)
	}
}

func TestSchemaHintInInstructions(t *testing.T) {
	policySetup(t)
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"t","version":"1"}}}`
	instructions := func(o Options) string {
		r := session(t, New(o), init)
		return r[1]["result"].(map[string]any)["instructions"].(string)
	}
	got := instructions(Options{Format: "compact", SchemaHint: true})
	if !strings.Contains(got, "Source wh (duckdb):") || !strings.Contains(got, "main.users\t3\tid int, email varchar, note varchar") ||
		strings.Contains(got, "salaries") || strings.Contains(got, "FONS_T_SHOP_PW") {
		t.Errorf("schema hint: %s", got)
	}
	if got := instructions(Options{Format: "json", SchemaHint: true}); strings.Contains(got, "Source wh") {
		t.Errorf("JSON clients get no schema hint: %s", got)
	}
	if got := instructions(Options{Format: "compact"}); strings.Contains(got, "Source wh") {
		t.Errorf("hint without SchemaHint: %s", got)
	}
}

func TestContextNarrowsHint(t *testing.T) {
	policySetup(t)
	path := filepath.Join(t.TempDir(), "fons-context.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"repo":"r","commit":"c","tables":["wh.main.users"],"text":"analytics.x reads wh.main.users\n  keeps: note = 'vip'"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := ReadContext(path)
	if err != nil {
		t.Fatal(err)
	}
	r := session(t, New(Options{Format: "compact", SchemaHint: true, Context: c}),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"t","version":"1"}}}`)
	got := r[1]["result"].(map[string]any)["instructions"].(string)
	if !strings.Contains(got, "keeps: note = 'vip'") || !strings.Contains(got, "main.users\t3\tid int") {
		t.Errorf("context instructions: %s", got)
	}
	if err := os.WriteFile(path, []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadContext(path); err == nil {
		t.Error("an unknown context version must be refused")
	}
	listing := "table\trows_estimate\tcolumns\nmain.a\t1\tid int\nmain.b\t2\tid int\n(2 rows)"
	if got := (&Context{Tables: []string{"src.main.a"}}).narrow("src", listing); got != "table\trows_estimate\tcolumns\nmain.a\t1\tid int\nOther tables (describe them if needed): main.b" {
		t.Errorf("narrow: %q", got)
	}
}
