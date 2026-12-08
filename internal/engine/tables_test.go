package engine

import (
	"context"
	"strings"
	"testing"
)

func TestTablesIn(t *testing.T) {
	ctx := context.Background()
	cases := []struct{ q, want string }{
		{"SELECT * FROM shop.public.orders o JOIN shop.customers c USING (id)", "shop.public.orders|shop.customers"},
		{"WITH recent AS (SELECT * FROM shop.public.orders) SELECT * FROM recent", "shop.public.orders"},
		{"SELECT (SELECT max(x) FROM a.b) FROM c WHERE id IN (SELECT id FROM d.e)", "c|a.b|d.e"},
		{"SELECT 1", ""},
	}
	for _, c := range cases {
		refs, err := ParseTables(ctx, c.q)
		if err != nil {
			t.Fatalf("%s: %v", c.q, err)
		}
		var got []string
		for _, p := range refs.Tables {
			got = append(got, strings.Join(p, "."))
		}
		if g := strings.Join(got, "|"); !sameSet(g, c.want) {
			t.Errorf("%s: got %q, want %q", c.q, g, c.want)
		}
	}
	refs, err := ParseTables(ctx, "SELECT * FROM postgres_query('pg', 'select 1') JOIN range(3) ON true")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(refs.Functions, ",") != "postgres_query,range" && strings.Join(refs.Functions, ",") != "range,postgres_query" {
		t.Errorf("functions: %v", refs.Functions)
	}
	if _, err := ParseTables(ctx, "SELEC broken FROM"); err == nil || !strings.Contains(err.Error(), "cannot read the tables") {
		t.Errorf("parse error: %v", err)
	}
}

func sameSet(a, b string) bool {
	set := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, x := range strings.Split(s, "|") {
			if x != "" {
				m[x] = true
			}
		}
		return m
	}
	x, y := set(a), set(b)
	if len(x) != len(y) {
		return false
	}
	for k := range x {
		if !y[k] {
			return false
		}
	}
	return true
}
