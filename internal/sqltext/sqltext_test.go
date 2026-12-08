package sqltext

import "testing"

func TestCheckReadOnlyBackslash(t *testing.T) {
	ok := []string{
		`SELECT 'it''s', 'a\b' FROM t`,
		`SELECT 'a\'s' FROM t`,
		`WITH c AS (SELECT 1) SELECT * FROM c`,
	}
	for _, q := range ok {
		if err := CheckReadOnly(q); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	bad := []string{
		// Spark and Redshift read 'a\'' as one string, so INSERT is code there
		`WITH c AS (SELECT 'a\'' AS s) INSERT INTO t SELECT 1 -- '`,
		`SELECT 'a\'' ; DROP TABLE t ; -- '`,
		// Trino reads 'a\' as one string
		`SELECT 'a\' ; DROP TABLE t ; SELECT '\''`,
	}
	for _, q := range bad {
		if err := CheckReadOnly(q); err == nil {
			t.Errorf("%s: should be refused", q)
		}
	}
}
