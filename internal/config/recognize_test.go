package config

import (
	"strings"
	"testing"
)

func TestRecognize(t *testing.T) {
	cases := []struct{ in, kind, url string }{
		{"postgres://me:${RS_PW}@cl.abc.ap-northeast-2.redshift.amazonaws.com:5439/dev", KindRedshift, "redshift://me:${RS_PW}@cl.abc.ap-northeast-2.redshift.amazonaws.com:5439/dev"},
		{"jdbc:redshift://cl.abc.ap-northeast-2.redshift.amazonaws.com:5439/dev", KindRedshift, "redshift://cl.abc.ap-northeast-2.redshift.amazonaws.com:5439/dev"},
		{"jdbc:postgresql://db.internal:5432/shop", KindPostgres, "postgres://db.internal:5432/shop"},
		{"postgres://app@db/shop", KindPostgres, "postgres://app@db/shop"},
		{"jdbc:mariadb://db:3306/shop", KindMySQL, "mysql://db:3306/shop"},
		{"jdbc:trino://trino.internal:8080/hive/default?user=me", KindTrino, "trino+http://me@trino.internal:8080/hive/default"},
		{"jdbc:trino://trino.internal:443/hive?user=me&SSL=true", KindTrino, "trino://me@trino.internal:443/hive"},
		{"jdbc:presto://presto.internal:8080/hive/default?user=me", KindPresto, "presto+http://me@presto.internal:8080/hive/default"},
		{"trino://me@trino.internal/hive/default", KindTrino, "trino://me@trino.internal/hive/default"},
		{"https://me@trino.internal/hive", KindTrino, "trino://me@trino.internal/hive"},
		{"jdbc:snowflake://xy12345.ap-northeast-2.snowflakecomputing.com/?db=ANALYTICS&schema=PUBLIC&warehouse=WH&role=READER&user=me", KindSnowflake, "snowflake://me@xy12345.ap-northeast-2/ANALYTICS/PUBLIC?role=READER&warehouse=WH"},
		{"snowflake://me:${SF_PW}@xy12345/analytics", KindSnowflake, "snowflake://me:${SF_PW}@xy12345/analytics"},
		{"spark://spark.internal:15002/sales", KindSpark, "spark://spark.internal:15002/sales"},
		{"https://example.org/data.parquet", KindFiles, "https://example.org/data.parquet"},
		{"./data/*.csv", KindFiles, "./data/*.csv"},
	}
	for _, c := range cases {
		r, err := Recognize(c.in)
		if err != nil || r.Kind != c.kind || r.URL != c.url {
			t.Errorf("%s:\n got %q %q %v\nwant %q %q", c.in, r.Kind, r.URL, err, c.kind, c.url)
		}
	}
}

func TestRecognizeNamesWhatIsNotSupported(t *testing.T) {
	for in, want := range map[string]string{
		"jdbc:hive2://hive.internal:10000/default":                   "Trino or Presto",
		"jdbc:clickhouse://ch.internal:8123/default":                 "ClickHouse",
		"clickhouse://ch.internal:9000/default":                      "ClickHouse",
		"jdbc:bigquery://https://www.googleapis.com/bigquery/v2:443": "BigQuery",
		"jdbc:databricks://dbc-1.cloud.databricks.com:443/default":   "spark://dbc-1.cloud.databricks.com:443",
		"jdbc:sqlserver://db:1433":                                   "SQL Server",
		"tcp://db.internal:5439":                                     "Redshift",
	} {
		_, err := Recognize(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v (want %q)", in, err, want)
		}
	}
}

func TestRecognizeNotes(t *testing.T) {
	r, _ := Recognize("postgres://me@cl.x.redshift.amazonaws.com/dev")
	if !strings.Contains(r.Note, "Redshift") {
		t.Errorf("redshift note: %q", r.Note)
	}
	r, _ = Recognize("postgres://me@db:3306/x")
	if r.Kind != KindPostgres || !strings.Contains(r.Note, "mysql://") {
		t.Errorf("port mismatch: %+v", r)
	}
	if r, _ := Recognize("postgres://app@db/shop"); r.Note != "" {
		t.Errorf("no note for a plain URL: %q", r.Note)
	}
}
