package engine

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/Meerkatia/fons/internal/config"
)

// SQL copied from a SQLite or D1 code base uses julianday(); on a sqlite source it gives
// SQLite's own values.
func TestSQLiteSourceHasJulianday(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "app.sqlite")
	setup, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"ATTACH " + quote(path) + " AS w (TYPE sqlite)",
		"CREATE TABLE w.users (id INTEGER, created_at VARCHAR)",
		"INSERT INTO w.users VALUES (1, '2026-01-02'), (2, '2026-11-17T04:40:10.455Z')",
	} {
		if _, err := setup.DB().ExecContext(ctx, s); err != nil {
			t.Skipf("sqlite extension not available: %v", err)
		}
	}
	setup.Close()

	e, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.Attach(ctx, config.Entry{Name: "app", Source: config.Source{Kind: config.KindSQLite, URL: path}}); err != nil {
		t.Fatal(err)
	}
	var a, b float64
	var recent bool
	row := e.DB().QueryRowContext(ctx, `SELECT
		(SELECT julianday(created_at) FROM app.users WHERE id = 1),
		(SELECT julianday(created_at) FROM app.users WHERE id = 2),
		julianday('now') - julianday('2026-01-01') > 300`)
	if err := row.Scan(&a, &b, &recent); err != nil {
		t.Fatal(err)
	}
	// sqlite3: select julianday('2026-01-02'), julianday('2026-11-17T04:40:10.455Z')
	if a != 2461042.5 || math.Abs(b-2461361.6945654512) > 1e-6 || !recent {
		t.Errorf("julianday: %v %v %v", a, b, recent)
	}
}
