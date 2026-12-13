package remote

import (
	"errors"
	"strings"
	"testing"

	"github.com/Meerkatia/fons/internal/config"
)

func entry(kind, url string) config.Entry {
	return config.Entry{Name: "wh", Source: config.Source{Kind: kind, URL: url}}
}

func TestResolve(t *testing.T) {
	t.Setenv("FONS_T_PW", "p@ss")
	cases := []struct {
		kind, url                     string
		driver, catalog, schema, want string
		tx                            bool
	}{
		{config.KindRedshift, "redshift://me:${FONS_T_PW}@cl.example.com/dev", "pgx", "", "public",
			"postgres://me:p%40ss@cl.example.com:5439/dev?application_name=fons&default_query_exec_mode=simple_protocol&sslmode=require", true},
		{config.KindRedshift, "redshift://me@cl:5440/dev?sslmode=verify-full", "pgx", "", "public",
			"postgres://me@cl:5440/dev?application_name=fons&default_query_exec_mode=simple_protocol&sslmode=verify-full", true},
		{config.KindTrino, "trino://me:${FONS_T_PW}@trino.example.com/hive/sales", "trino", "hive", "sales",
			"https://me:p%40ss@trino.example.com:443?catalog=hive&schema=sales&source=fons", true},
		{config.KindTrino, "trino+http://me@localhost:8080/hive", "trino", "hive", "",
			"http://me@localhost:8080?catalog=hive&source=fons", true},
		{config.KindPresto, "presto+http://me@localhost/hive/default?readonly_tx=false", "presto", "hive", "default",
			"http://me@localhost:8080?catalog=hive&schema=default", false},
		{config.KindPresto, "presto://me@presto.example.com:8443", "presto", "", "",
			"https://me@presto.example.com:8443", true},
		{config.KindSnowflake, "snowflake://me:${FONS_T_PW}@xy12345.ap-northeast-2/analytics/public?warehouse=COMPUTE_WH&role=READER", "snowflake", "analytics", "public",
			"me:p%40ss@xy12345.ap-northeast-2/analytics/public?application=fons&role=READER&warehouse=COMPUTE_WH", false},
		{config.KindSpark, "spark://localhost", "spark", "", "", "sc://localhost:15002", false},
		{config.KindSpark, "sc://dbc.example.com:443/sales?use_ssl=true&token=${FONS_T_PW}", "spark", "", "sales",
			"sc://dbc.example.com:443/;token=p@ss;use_ssl=true", false},
	}
	for _, c := range cases {
		got, err := Resolve(entry(c.kind, c.url))
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		if got.Driver != c.driver || got.DSN != c.want || got.Catalog != c.catalog || got.Schema != c.schema || got.ReadTx != c.tx {
			t.Errorf("%s:\n got %+v\nwant driver=%s dsn=%s catalog=%s schema=%s tx=%v", c.url, got, c.driver, c.want, c.catalog, c.schema, c.tx)
		}
	}
}

func TestResolveRefusesBadURLs(t *testing.T) {
	for kind, url := range map[string]string{
		config.KindTrino:    "trino://trino.example.com/hive", // no user
		config.KindPresto:   "trino://me@presto.example.com",  // wrong scheme
		config.KindRedshift: "postgres://me@cl/dev",           // wrong scheme
		config.KindSpark:    "spark://me:pw@host/db",          // token belongs in ?token=
		"postgres":          "postgres://me@db/x",             // not remote
	} {
		if _, err := Resolve(entry(kind, url)); err == nil {
			t.Errorf("%s %s: expected an error", kind, url)
		}
	}
	if _, err := Resolve(entry(config.KindTrino, "trino://me:${FONS_T_UNSET_PW}@h/hive")); err == nil || !strings.Contains(err.Error(), "FONS_T_UNSET_PW") {
		t.Errorf("unset variable: %v", err)
	}
}

func TestCheckReadOnly(t *testing.T) {
	ok := []string{
		"select 1",
		"  SELECT * FROM sales.orders;  ",
		"with t as (select 1 a) select * from t",
		"show tables",
		"describe sales.orders",
		"explain select 1",
		"select 'insert into x' as note",
		`select "update" from t`,
		"select 1 -- delete everything\n",
		"/* drop */ select 1",
		"select last_update, created_at from t",
		"values (1)",
	}
	for _, q := range ok {
		if err := CheckReadOnly(q); err != nil {
			t.Errorf("CheckReadOnly(%q) = %v, want ok", q, err)
		}
	}
	bad := []string{
		"", ";", "select 1; select 2", "select 1; drop table x",
		"insert into t select 1", "create table x as select 1", "drop table x",
		"select * into new_t from t", "with d as (delete from t returning *) select * from d",
		"explain analyze insert into t select 1", "explain analyze select 1",
		"unload ('select 1') to 's3://b/'", "copy t from 's3://b/'", "grant select on t to u",
		"set session query_max_run_time = '1h'", "start transaction", "begin", "commit",
		"call system.sync_partition_metadata('s', 't', 'ADD')", "use hive.x", "reset session x",
		"merge into t using s on true when matched then delete", "truncate table t", "vacuum t",
		"/* select */ delete from t", "-- select\ndelete from t",
	}
	for _, q := range bad {
		if err := CheckReadOnly(q); !errors.Is(err, ErrNotReadOnly) {
			t.Errorf("CheckReadOnly(%q) = %v, want refused", q, err)
		}
	}
}

func TestRedact(t *testing.T) {
	t.Setenv("FONS_T_PW", "hunter2!")
	src := entry(config.KindRedshift, "redshift://me:${FONS_T_PW}@cl/dev")
	err := Redact(errors.New("dial postgres://me:hunter2!@cl and hunter2%21"), src)
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("secret leaked: %v", err)
	}
}

func TestTypeNames(t *testing.T) {
	for in, want := range map[string]string{
		"decimal(12,2)": "DECIMAL", "varchar(25)": "VARCHAR", "INT8": "INT8",
		"timestamp(3) with time zone": "TIMESTAMP WITH TIME ZONE", "double precision": "DOUBLE PRECISION",
	} {
		if got := baseType(in); got != want {
			t.Errorf("baseType(%q) = %q, want %q", in, got, want)
		}
	}
	if p, s, ok := sizeFromName("decimal(12,2)"); !ok || p != 12 || s != 2 {
		t.Errorf("sizeFromName = %d %d %v", p, s, ok)
	}
	if _, _, ok := sizeFromName("decimal(50,2)"); ok {
		t.Error("precision over 38 should not map to DECIMAL")
	}
}

func TestParseTable(t *testing.T) {
	rs := &Conn{Name: "wh", Kind: config.KindRedshift, Schema: "public"}
	if tb, err := rs.ParseTable([]string{"orders"}); err != nil || tb.Ref() != `"public"."orders"` {
		t.Errorf("redshift default schema: %v %v", tb, err)
	}
	if _, err := rs.ParseTable([]string{"a", "b", "c"}); err == nil {
		t.Error("redshift has no catalogs")
	}
	tr := &Conn{Name: "lake", Kind: config.KindTrino, Catalog: "hive", Schema: "default"}
	if tb, err := tr.ParseTable([]string{"iceberg", "s", "t"}); err != nil || tb.Ref() != `"iceberg"."s"."t"` {
		t.Errorf("trino catalog: %v %v", tb, err)
	}
	noCat := &Conn{Name: "lake", Kind: config.KindTrino}
	if _, err := noCat.ParseTable([]string{"s", "t"}); err == nil {
		t.Error("trino without catalog should ask for one")
	}
}

func TestSnowflakeCatalogSQL(t *testing.T) {
	c := &Conn{Name: "sf", Kind: config.KindSnowflake, Catalog: "analytics", Schema: "public"}
	tb, err := c.ParseTable([]string{"orders"})
	if err != nil || tb.Ref() != "analytics.public.orders" {
		t.Fatalf("plain names stay unquoted so Snowflake folds them: %q %v", tb.Ref(), err)
	}
	if tb, _ := c.ParseTable([]string{"Mixed Case", "t"}); tb.Ref() != `analytics."Mixed Case".t` {
		t.Errorf("odd names are quoted: %s", tb.Ref())
	}
	q, err := c.TablesSQL("", "public")
	if err != nil || !strings.Contains(q, "analytics.information_schema.tables") || !strings.Contains(q, "UPPER('public')") {
		t.Errorf("tables: %s %v", q, err)
	}
	if q := c.ColumnsSQL(tb); !strings.Contains(q, "table_name = UPPER('orders')") {
		t.Errorf("columns: %s", q)
	}
	if _, err := (&Conn{Name: "sf", Kind: config.KindSnowflake}).ParseTable([]string{"s", "t"}); err == nil {
		t.Error("no database should be refused")
	}
}

func TestSnowflakeNeedsItsPlugin(t *testing.T) {
	t.Setenv("FONS_PLUGIN_DIR", t.TempDir())
	t.Setenv("PATH", "")
	_, err := Open(entry(config.KindSnowflake, "snowflake://me@acct/db"))
	if err == nil || !strings.Contains(err.Error(), "fons-snowflake") {
		t.Fatalf("got %v", err)
	}
}

func TestSparkCatalogSQL(t *testing.T) {
	c := &Conn{Name: "sk", Kind: config.KindSpark, Schema: "sales"}
	tb, err := c.ParseTable([]string{"people"})
	if err != nil || tb.Ref() != "`sales`.`people`" {
		t.Fatalf("default database: %q %v", tb.Ref(), err)
	}
	if tb, _ := c.ParseTable([]string{"odd`db", "t"}); tb.Ref() != "`odd``db`.`t`" {
		t.Errorf("backticks are doubled: %s", tb.Ref())
	}
	if q, err := c.TablesSQL("", "sales"); err != nil || q != "SHOW TABLES IN `sales`" {
		t.Errorf("tables: %q %v", q, err)
	}
	if q := c.ColumnsSQL(tb); q != "DESCRIBE TABLE `sales`.`people`" {
		t.Errorf("columns: %q", q)
	}
	// Databricks Unity Catalog names tables catalog.schema.table.
	uc, err := c.ParseTable([]string{"samples", "tpch", "orders"})
	if err != nil || uc.Ref() != "`samples`.`tpch`.`orders`" {
		t.Errorf("three-part name: %q %v", uc.Ref(), err)
	}
	if q, err := c.TablesSQL("samples", "tpch"); err != nil || q != "SHOW TABLES IN `samples`.`tpch`" {
		t.Errorf("tables in catalog.schema: %q %v", q, err)
	}
	if q, err := c.TablesSQL("", "samples.tpch"); err != nil || q != "SHOW TABLES IN `samples`.`tpch`" {
		t.Errorf("tables in a dotted schema: %q %v", q, err)
	}
	noDB := &Conn{Name: "sk", Kind: config.KindSpark}
	if tb, _ := noDB.ParseTable([]string{"t"}); tb.Ref() != "`t`" {
		t.Errorf("no database: %q", tb.Ref())
	}
}
