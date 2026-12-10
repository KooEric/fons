package engine

import "testing"

func TestRenameDateTime(t *testing.T) {
	for in, want := range map[string]string{
		"select date('now', '-7 days')":                    "select sqlite_date('now', '-7 days')",
		"select DATE (x), time(y), t.date(z) from t":       "select sqlite_DATE (x), sqlite_time(y), t.date(z) from t",
		"select 'date(' || \"date\"(1) -- date(x)\n, date": "select 'date(' || \"date\"(1) -- date(x)\n, date",
		"select datetime(x), update_date(y) /* time( */":   "select datetime(x), update_date(y) /* time( */",
	} {
		if got := renameDateTime(in); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}
}
