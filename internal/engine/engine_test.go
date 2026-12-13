package engine

import (
	"strings"
	"testing"

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/sqltext"
)

func entries(names ...string) []config.Entry {
	var out []config.Entry
	for _, n := range names {
		out = append(out, config.Entry{Name: n, Source: config.Source{Kind: config.KindPostgres, URL: "postgres://x/" + n}})
	}
	return out
}

func names(es []config.Entry) string {
	var s []string
	for _, e := range es {
		s = append(s, e.Name)
	}
	return strings.Join(s, ",")
}

func TestReferencedAttachesOnlyNamedSources(t *testing.T) {
	all := entries("shop", "wh", "sales")
	cases := map[string]string{
		"select * from shop.public.users":                       "shop",
		"select * from shop.public.users u join wh.a.b on true": "shop,wh",
		"SELECT * FROM SHOP.public.users":                       "shop",
		"select 'shop' as label":                                "",
		"select 1 -- from wh.x":                                 "",
		"select shopping from t":                                "",
		"select * from sales":                                   "sales",
		`select * from "wh".a.b`:                                "wh",
		"select u.shop from x u":                                "",
	}
	for q, want := range cases {
		if got := names(Referenced(q, all)); got != want {
			t.Errorf("Referenced(%q) = %q, want %q", q, got, want)
		}
	}
}

func TestAttachSQLIsReadOnly(t *testing.T) {
	t.Setenv("FONS_T_PW", "pw")
	for _, e := range []config.Entry{
		{Name: "shop", Source: config.Source{Kind: config.KindPostgres, URL: "postgres://app:${FONS_T_PW}@db/shop"}},
		{Name: "my", Source: config.Source{Kind: config.KindMySQL, URL: "mysql://app:${FONS_T_PW}@db:3306/shop"}},
		{Name: "lite", Source: config.Source{Kind: config.KindSQLite, URL: "/tmp/a.sqlite"}},
		{Name: "duck", Source: config.Source{Kind: config.KindDuckDB, URL: "/tmp/a.duckdb"}},
	} {
		s, err := AttachSQL(e)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(s, "READ_ONLY") {
			t.Errorf("%s: %s is not read-only", e.Name, s)
		}
	}
}

func TestMySQLDSN(t *testing.T) {
	got, err := mysqlDSN("mysql://app:pw@db.internal:3307/shop")
	if err != nil {
		t.Fatal(err)
	}
	want := "host=db.internal port=3307 user=app passwd=pw database=shop"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFilesFolderReadsParquetRecursively(t *testing.T) {
	s, err := AttachSQL(config.Entry{Name: "lake", Source: config.Source{Kind: config.KindFiles, URL: "s3://b/events/"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "read_parquet('s3://b/events/**/*.parquet')") {
		t.Fatal(s)
	}
}

func TestQuoteEscapes(t *testing.T) {
	if Quote("a'b") != "'a''b'" || Ident(`a"b`) != `"a""b"` {
		t.Fatal("quoting")
	}
}

func TestCountStatements(t *testing.T) {
	cases := map[string]int{
		"select 1":                          1,
		"select 1;":                         1,
		"select 1; select 2":                2,
		"select ';' as x":                   1,
		`select 1 as "a;b"`:                 1,
		"select 1 -- ; drop\n":              1,
		"select /* ; */ 1":                  1,
		"select 'it''s; fine'":              1,
		"select 1;\n/* x */ create table y": 2,
		"  ;  ":                             0,
	}
	for q, want := range cases {
		if got := sqltext.Count(q); got != want {
			t.Errorf("Count(%q) = %d, want %d", q, got, want)
		}
	}
}
