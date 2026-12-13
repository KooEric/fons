package guard

import (
	"context"
	"strings"
	"testing"

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/engine"
)

func src(name, kind string, p *config.Policy) config.Entry {
	return config.Entry{Name: name, Source: config.Source{Kind: kind, URL: "x", Policy: p}}
}

func TestLocalTables(t *testing.T) {
	ctx := context.Background()
	shop := src("shop", config.KindPostgres, &config.Policy{Allow: []string{"public.orders", "sales.*"}, Deny: []string{"sales.salaries"}})
	free := src("free", config.KindDuckDB, nil)
	all := []config.Entry{shop, free}
	ok := []string{
		"SELECT * FROM shop.orders",
		"SELECT * FROM shop.public.orders",
		"SELECT * FROM shop.sales.deals JOIN free.main.t USING (id)",
		"WITH x AS (SELECT * FROM shop.orders) SELECT * FROM x",
		"SELECT * FROM range(3)",
	}
	for _, q := range ok {
		if err := Local(ctx, engine.ParseTables, q, all); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	bad := map[string]string{
		"SELECT * FROM shop.public.users":                     "not in its allow list",
		"SELECT * FROM shop.sales.salaries":                   "is denied",
		"SELECT * FROM (SELECT * FROM shop.SALES.Salaries) s": "is denied",
		"SELECT * FROM postgres_query('shop', 'select 1')":    "table function postgres_query",
		"SELECT * FROM users":                                 "cannot tell which source",
		"SELEC nonsense":                                      "cannot read the tables",
	}
	for q, want := range bad {
		err := Local(ctx, engine.ParseTables, q, all)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", q, err, want)
		}
	}
	// No policy: nothing is parsed, so even SQL DuckDB cannot read is left to the engine.
	if err := Local(ctx, engine.ParseTables, "SELEC nonsense", []config.Entry{free}); err != nil {
		t.Errorf("no policy: %v", err)
	}
}

func TestRemoteNames(t *testing.T) {
	ctx := context.Background()
	tr := src("lake", config.KindTrino, &config.Policy{Allow: []string{"hive.sales.*"}})
	if err := Remote(ctx, engine.ParseTables, "SELECT * FROM orders", tr, "hive", "sales"); err != nil {
		t.Error(err)
	}
	if err := Remote(ctx, engine.ParseTables, "SELECT * FROM iceberg.sales.orders", tr, "hive", "sales"); err == nil {
		t.Error("another catalog should be refused")
	}
	rs := src("rs", config.KindRedshift, &config.Policy{Deny: []string{"hr.*"}})
	if err := Remote(ctx, engine.ParseTables, "SELECT * FROM hr.people", rs, "", "public"); err == nil {
		t.Error("denied schema should be refused")
	}
	if err := Remote(ctx, engine.ParseTables, "SELECT * FROM people", rs, "", "public"); err != nil {
		t.Error(err)
	}
	if got := RemoteName(config.KindSpark, "", "", []string{"t"}); got != "default.t" {
		t.Errorf("spark default: %s", got)
	}
	// peek and describe pass a Unity Catalog name apart: catalog, schema, table.
	if got := RemoteName(config.KindSpark, "samples", "tpch", []string{"orders"}); got != "samples.tpch.orders" {
		t.Errorf("spark catalog: %s", got)
	}
}

func TestTable(t *testing.T) {
	shop := src("shop", config.KindPostgres, &config.Policy{Allow: []string{"public.*"}})
	if err := Table(shop, "orders"); err != nil {
		t.Error(err)
	}
	if err := Table(shop, "hr.people"); err == nil {
		t.Error("hr.people should be refused")
	}
	my := src("my", config.KindMySQL, &config.Policy{Allow: []string{"app.*"}})
	my.URL = "mysql://u@h/app"
	if err := Table(my, "users"); err != nil {
		t.Error(err)
	}
}

func TestMasked(t *testing.T) {
	ctx := context.Background()
	shop := src("shop", config.KindPostgres, &config.Policy{Mask: []string{"Email"}})
	all := []config.Entry{shop}
	ok := []string{
		"SELECT id, email FROM shop.users",
		"SELECT u.email AS email, count(*) OVER () FROM shop.users u",
		"SELECT * FROM shop.users",
		"SELECT * EXCLUDE (email) FROM shop.users",
		"SELECT count(*) FROM shop.users",
		"SELECT id FROM shop.users WHERE id IN (SELECT user_id FROM shop.orders)",
		"WITH c AS (SELECT email FROM shop.users) SELECT email FROM c",
		"SELECT email FROM (SELECT email FROM shop.users) s ORDER BY id",
		// set operations whose branches never name a masked column
		"SELECT id FROM shop.users UNION SELECT user_id FROM shop.orders",
		"WITH a AS (SELECT user_id, substr(day, 1, 10) AS d FROM shop.logs UNION SELECT user_id, day FROM shop.orders) SELECT count(*) FROM a",
		"SELECT id FROM shop.users EXCEPT SELECT user_id FROM shop.orders WHERE EXISTS (SELECT * FROM shop.users)",
		"SELECT email FROM shop.users WHERE id IN (SELECT id FROM shop.users UNION SELECT user_id FROM shop.orders)",
		// a subquery used as a value names a value, not a row
		"SELECT u.id, EXISTS (SELECT 1 FROM shop.orders o WHERE o.user_id = u.id) AS has_order FROM shop.users u",
		"WITH a AS (SELECT u.id, EXISTS (SELECT 1 FROM shop.orders o WHERE o.user_id = u.id) AS has_order FROM shop.users u) SELECT sum(CASE WHEN has_order THEN 1 ELSE 0 END) AS n FROM a",
		"SELECT has_order, count(*) FROM (SELECT (SELECT count(*) FROM shop.orders o WHERE o.user_id = u.id) > 0 AS has_order FROM shop.users u) t GROUP BY has_order",
		// positions are fine when the select list shows no masked column and no *
		"SELECT name, count(*) FROM shop.users GROUP BY 1 ORDER BY 2 DESC",
		"SELECT id, name FROM shop.users ORDER BY ALL",
		"SELECT d, n FROM (SELECT substr(day, 1, 7) AS d, count(*) AS n FROM shop.logs GROUP BY 1) t ORDER BY 1",
	}
	for _, q := range ok {
		if err := Local(ctx, engine.ParseTables, q, all); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	bad := []string{
		"SELECT email AS e FROM shop.users",
		"SELECT upper(email) FROM shop.users",
		"SELECT id FROM shop.users WHERE email LIKE 'a%'",
		"SELECT id FROM shop.users ORDER BY email",
		"SELECT name FROM shop.users UNION ALL SELECT email FROM shop.users",
		"SELECT email FROM shop.users UNION ALL SELECT name FROM shop.users",
		"SELECT email FROM shop.users INTERSECT SELECT 'a@b.c'",
		"SELECT id FROM shop.users WHERE id IN (SELECT id FROM shop.users WHERE email = 'x' UNION SELECT 1)",
		"SELECT * FROM shop.users UNION ALL SELECT * FROM shop.users",
		"SELECT u.* FROM shop.users u UNION SELECT * FROM shop.orders",
		"SELECT * FROM (SELECT id FROM shop.users UNION SELECT email FROM shop.users) s",
		"SELECT * FROM (SELECT * FROM shop.users) AS t(a, b)",
		"SELECT * RENAME (email AS e) FROM shop.users",
		"SELECT u FROM shop.users u",
		"SELECT COLUMNS('e.*') FROM shop.users",
		// a subquery used as a value renames its column
		"SELECT (SELECT email FROM shop.users LIMIT 1) AS x",
		"SELECT id FROM shop.orders WHERE 'a@b.c' IN (SELECT email FROM shop.users)",
		"SELECT ARRAY(SELECT email FROM shop.users) AS x",
		// columns by position, CTE column names, joins on a masked column
		"SELECT #2 AS x FROM shop.users",
		"WITH c(x) AS (SELECT email FROM shop.users) SELECT x FROM c",
		"SELECT * FROM (SELECT email FROM shop.users) a JOIN (SELECT email FROM shop.users) b USING (email)",
		"SELECT id, email FROM shop.users ORDER BY 2",
		"SELECT id, email FROM shop.users ORDER BY ALL",
		"SELECT * FROM shop.users ORDER BY 2",
		"SELECT u.* FROM shop.users u ORDER BY 1",
		"SELECT * FROM (SELECT id, email FROM shop.users) t ORDER BY 2",
		"SELECT id FROM shop.users UNION SELECT user_id FROM shop.orders ORDER BY 1",
		"SELECT id, (SELECT email FROM shop.users LIMIT 1) AS e FROM shop.orders ORDER BY 2",
		// a value alias still cannot hide a whole row
		"SELECT EXISTS (SELECT 1) AS u, u FROM shop.users u",
		// a whole row named with its source
		"SELECT shop.users AS r FROM shop.users",
	}
	for _, q := range bad {
		if err := Local(ctx, engine.ParseTables, q, all); err == nil {
			t.Errorf("%s: should be refused", q)
		}
	}
}

func TestEstimates(t *testing.T) {
	n, err := ioEstimate(`{"inputTableColumnInfos":[{"table":{},"estimate":{"outputRowCount":1500.0}},{"table":{},"estimate":{"outputRowCount":25}}],"estimate":{"outputRowCount":NaN}}`)
	if err != nil || n != 1525 {
		t.Errorf("io: %d %v", n, err)
	}
	if _, err := ioEstimate(`{"inputTableColumnInfos":[{"table":{},"estimate":{"outputRowCount":NaN}}]}`); err == nil {
		t.Error("NaN should be refused")
	}
	plan := "XN Hash Join DS_DIST_NONE  (cost=1.00..2.00 rows=10 width=8)\n  ->  XN Seq Scan on orders  (cost=0.00..1.00 rows=1000 width=4)\n  ->  XN Seq Scan on users  (cost=0.00..1.00 rows=50 width=4)"
	if n, err := pgEstimate(plan); err != nil || n != 1050 {
		t.Errorf("pg: %d %v", n, err)
	}
	if _, err := pgEstimate("garbage"); err == nil {
		t.Error("a plan without estimates should be refused")
	}
}

func TestPrestoEstimate(t *testing.T) {
	plan := `- Output[PlanNodeId 9][a] => [a:bigint]
        Estimates: {source: CostBasedSourceInfo, rows: 15,000 (4.60MB), cpu: 1.00}
    - ScanProject[PlanNodeId 1,417][table = TableHandle {}] => [a:bigint]
            Estimates: {source: CostBasedSourceInfo, rows: 15,000 (1.99MB)}/{source: CostBasedSourceInfo, rows: 15,000 (1.99MB)}
    - TableScan[PlanNodeId 0][table = TableHandle {}] => [b:bigint]
            Estimates: {source: CostBasedSourceInfo, rows: 1,500 (294.29kB)}`
	if n, err := prestoEstimate(plan); err != nil || n != 16500 {
		t.Errorf("presto: %d %v", n, err)
	}
	if _, err := prestoEstimate("- TableScan[x]\n    Estimates: {rows: ? (?)}"); err == nil {
		t.Error("an unknown estimate should be refused")
	}
}

// SHOW lists what the engine holds (every table of a schema, users, grants) without naming
// a table fons can check, so a policy that limits tables refuses it, locally and remotely.
func TestShowUnderTableLimits(t *testing.T) {
	ctx := context.Background()
	sf := src("sf", config.KindSnowflake, &config.Policy{Allow: []string{"TPCH_SF1.*"}, Deny: []string{"TPCH_SF1.SUPPLIER"}})
	for _, q := range []string{"show tables", "SHOW users", "show grants", "show catalogs", "show supplier"} {
		err := Remote(ctx, engine.ParseTables, q, sf, "SNOWFLAKE_SAMPLE_DATA", "TPCH_SF1")
		if err == nil || !strings.Contains(err.Error(), "SHOW") {
			t.Errorf("%s: got %v, want a SHOW refusal", q, err)
		}
	}
	shop := src("shop", config.KindPostgres, &config.Policy{Deny: []string{"public.secrets"}})
	if err := Local(ctx, engine.ParseTables, "SHOW TABLES", []config.Entry{shop}); err == nil {
		t.Error("local SHOW TABLES under deny should be refused")
	}
	// DESCRIBE names its table, so it is checked like a read, not refused outright.
	if err := Remote(ctx, engine.ParseTables, "describe table nation", sf, "SNOWFLAKE_SAMPLE_DATA", "TPCH_SF1"); err != nil {
		t.Errorf("describe an allowed table: %v", err)
	}
	// A mask alone does not limit tables: SHOW output is still masked by column name.
	masked := src("m", config.KindSnowflake, &config.Policy{Mask: []string{"email"}})
	if err := Remote(ctx, engine.ParseTables, "show tables", masked, "DB", "S"); err != nil {
		t.Errorf("mask-only policy: %v", err)
	}
}

func TestListedName(t *testing.T) {
	cases := []struct {
		kind, catalog, schema string
		cols                  []string
		row                   []any
		want                  string
	}{
		{config.KindSnowflake, "DB", "S", []string{"table", "TABLE_TYPE"}, []any{"S.T", "BASE TABLE"}, "DB.S.T"},
		{config.KindSpark, "", "default", []string{"database", "tableName", "isTemporary"}, []any{"default", "t", false}, "default.t"},
		{config.KindSpark, "samples", "tpch", []string{"database", "tableName", "isTemporary"}, []any{"tpch", "orders", false}, "samples.tpch.orders"},
		{config.KindSpark, "", "", []string{"namespace", "tableName", "isTemporary"}, []any{"", "tmp", true}, "default.tmp"},
	}
	for _, c := range cases {
		got, ok := ListedName(c.kind, c.catalog, c.schema, c.cols, c.row)
		if !ok || got != c.want {
			t.Errorf("%s %v: got %q %v, want %q", c.kind, c.row, got, ok, c.want)
		}
	}
	if _, ok := ListedName(config.KindSpark, "", "", []string{"col_name", "data_type"}, []any{"a", "int"}); ok {
		t.Error("a column listing is not a table listing")
	}
}
