package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectKind(t *testing.T) {
	cases := map[string]string{
		"postgres://app@db/shop":   KindPostgres,
		"postgresql://app@db/shop": KindPostgres,
		"mysql://app@db:3306/shop": KindMySQL,
		"./app.sqlite":             KindSQLite,
		"sqlite:/tmp/x":            KindSQLite,
		"./local.duckdb":           KindDuckDB,
		"./data/*.csv":             KindFiles,
		"s3://bucket/events/":      KindFiles,
		"https://x.org/a.parquet":  KindFiles,
		"./orders.jsonl.gz":        KindFiles,
		"./book.xlsx":              KindFiles,
		"spark://host:15002/sales": KindSpark,
		"sc://host:15002":          KindSpark,
	}
	for loc, want := range cases {
		got, err := DetectKind(loc)
		if err != nil || got != want {
			t.Errorf("DetectKind(%q) = %q, %v; want %q", loc, got, err, want)
		}
	}
	if _, err := DetectKind("./notes.docx"); err == nil {
		t.Error("an unknown extension must be an error, not a guess")
	}
}

func TestInlineSecretsRefused(t *testing.T) {
	bad := []string{
		"postgres://app:hunter2@db/shop",
		"mysql://root:pw@db/shop",
		"postgres://db/shop?password=hunter2",
	}
	for _, loc := range bad {
		if CheckNoInlineSecret(loc) == nil {
			t.Errorf("%q must be refused", loc)
		}
	}
	good := []string{
		"postgres://app:${PG_PASSWORD}@db/shop",
		"postgres://app@db/shop",
		"postgres://db/shop?password=${PG}",
		"./data/*.csv",
	}
	for _, loc := range good {
		if err := CheckNoInlineSecret(loc); err != nil {
			t.Errorf("%q refused: %v", loc, err)
		}
	}
}

func TestExpand(t *testing.T) {
	t.Setenv("FONS_T_PW", "s3cret")
	got, err := Expand("postgres://app:${FONS_T_PW}@db/x")
	if err != nil || got != "postgres://app:s3cret@db/x" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := Expand("${FONS_T_UNSET_VAR}"); err == nil {
		t.Fatal("an unset variable must be an error")
	}
}

func TestValidateName(t *testing.T) {
	for _, n := range []string{"shop", "wh_2", "a"} {
		if err := ValidateName(n); err != nil {
			t.Errorf("%q: %v", n, err)
		}
	}
	for _, n := range []string{"", "Shop", "2x", "my-db", "main", "memory"} {
		if ValidateName(n) == nil {
			t.Errorf("%q must be refused", n)
		}
	}
}

func TestProjectWinsOverGlobal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FONS_HOME", home)
	t.Chdir(t.TempDir())
	if err := Write(filepath.Join(home, "sources.yaml"), &File{Sources: map[string]Source{
		"shop": {Kind: KindPostgres, URL: "postgres://global/shop"},
		"wh":   {Kind: KindDuckDB, URL: "/x.duckdb"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := Write(ProjectPath(), &File{Sources: map[string]Source{
		"shop": {Kind: KindPostgres, URL: "postgres://project/shop"},
	}}); err != nil {
		t.Fatal(err)
	}
	all, err := LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Name != "shop" || all[0].Scope != Project || all[0].URL != "postgres://project/shop" {
		t.Fatalf("got %+v", all)
	}
}

func TestProjectKeepsGlobalPolicy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FONS_HOME", home)
	t.Chdir(t.TempDir())
	if err := Write(filepath.Join(home, "sources.yaml"), &File{Sources: map[string]Source{
		"shop": {Kind: KindPostgres, URL: "postgres://global/shop", Policy: &Policy{
			Allow: []string{"public.*"}, Deny: []string{"public.salaries"}, Mask: []string{"email"}, MaxRows: 100}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := Write(ProjectPath(), &File{Sources: map[string]Source{
		"shop": {Kind: KindPostgres, URL: "postgres://project/shop", Policy: &Policy{
			Allow: []string{"*.*"}, Mask: []string{"phone"}, MaxRows: 5000}},
	}}); err != nil {
		t.Fatal(err)
	}
	all, err := LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	p := all[0].Policy
	if all[0].URL != "postgres://project/shop" || p == nil {
		t.Fatalf("got %+v", all[0])
	}
	if p.CheckTable("shop", "public.salaries") == nil || p.CheckTable("shop", "hr.people") == nil {
		t.Errorf("project file loosened the global allow/deny: %+v", p)
	}
	if !p.MaskColumn("email") || !p.MaskColumn("phone") || p.MaxRows != 100 {
		t.Errorf("project file loosened mask or max_rows: %+v", p)
	}
	// without a policy of its own, the project entry still has the global one
	if err := Write(ProjectPath(), &File{Sources: map[string]Source{
		"shop": {Kind: KindPostgres, URL: "postgres://project/shop"},
	}}); err != nil {
		t.Fatal(err)
	}
	all, _ = LoadAll()
	if all[0].Policy == nil || !all[0].Policy.MaskColumn("email") {
		t.Errorf("project entry dropped the global policy: %+v", all[0].Policy)
	}
}

func TestReadRejectsUnknownVersionAndMissingKind(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.yaml")
	for _, body := range []string{"version: 2\nsources: {}\n", "version: 1\nsources:\n  x:\n    url: y\n"} {
		if err := writeRaw(p, body); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(p); err == nil {
			t.Errorf("must refuse:\n%s", body)
		}
	}
}

func TestUnknownKindIsReadNotFatal(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/sources.yaml"
	body := "version: 1\nsources:\n  a:\n    kind: files\n    url: /x.csv\n  b:\n    kind: bigquery\n    url: bigquery://proj\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Read(path)
	if err != nil {
		t.Fatalf("a newer kind must not break the file: %v", err)
	}
	if f.Sources["b"].Kind != "bigquery" || KnownKind("bigquery") {
		t.Fatalf("got %+v", f.Sources)
	}
}

func TestLooksLikeRedshift(t *testing.T) {
	for loc, want := range map[string]bool{
		"postgres://me:${PW}@cl.abc.ap-northeast-2.redshift.amazonaws.com/dev":      true,
		"postgres://me@wg.123.ap-northeast-2.redshift-serverless.amazonaws.com/dev": true,
		"postgres://me@10.0.0.5:5439/dev":                                           true,
		"postgres://me@db.internal:5432/shop":                                       false,
	} {
		if got := LooksLikeRedshift(loc); got != want {
			t.Errorf("%s: %v", loc, got)
		}
	}
	if got := AsRedshiftURL("PostgreSQL://me@h:5439/d"); got != "redshift://me@h:5439/d" {
		t.Error(got)
	}
}

func TestFolderGlob(t *testing.T) {
	dir := t.TempDir()
	write := func(p string) {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("flat/a.csv")
	write("flat/b.csv")
	write("flat/c.parquet")
	write("parts/dt=2024-01-01/p.parquet")
	write("empty/readme.md")
	if g, ok := FolderGlob(filepath.Join(dir, "flat")); !ok || g != filepath.Join(dir, "flat", "*.csv") {
		t.Errorf("flat: %q %v", g, ok)
	}
	if g, ok := FolderGlob(filepath.Join(dir, "parts")); !ok || g != filepath.Join(dir, "parts", "**", "*.parquet") {
		t.Errorf("partitions: %q %v", g, ok)
	}
	if _, ok := FolderGlob(filepath.Join(dir, "empty")); ok {
		t.Error("a folder without data files is not a source")
	}
	if _, ok := FolderGlob(filepath.Join(dir, "flat", "a.csv")); ok {
		t.Error("a file is not a folder")
	}
}
