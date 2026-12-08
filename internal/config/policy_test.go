package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchTable(t *testing.T) {
	cases := []struct {
		pat, table string
		want       bool
	}{
		{"sales.*", "sales.orders", true},
		{"sales.*", "hive.sales.orders", true},
		{"sales.*", "marketing.orders", false},
		{"*.events", "hive.web.events", true},
		{"hive.sales.*", "sales.orders", false},
		{"*.sales.*", "sales.orders", true},
		{"SALES.Orders", "sales.ORDERS", true},
		{"sales.ord?rs", "sales.orders", true},
		{"orders", "sales.orders", true},
	}
	for _, c := range cases {
		if got := MatchTable(c.pat, c.table); got != c.want {
			t.Errorf("MatchTable(%q, %q) = %v", c.pat, c.table, got)
		}
	}
}

func TestPolicyRules(t *testing.T) {
	p := &Policy{Allow: []string{"sales.*"}, Deny: []string{"sales.salaries"}}
	if err := p.CheckTable("s", "sales.orders"); err != nil {
		t.Error(err)
	}
	if err := p.CheckTable("s", "sales.salaries"); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Error(err)
	}
	if err := p.CheckTable("s", "hr.people"); err == nil || !strings.Contains(err.Error(), "allow list") {
		t.Error(err)
	}
	var none *Policy
	if none.LimitsTables() || none.CheckTable("s", "x.y") != nil || none.MaskColumn("a") {
		t.Error("a nil policy limits nothing")
	}
	a := Entry{Name: "a", Source: Source{Policy: &Policy{MaxRows: 50, Mask: []string{"x"}}}}
	b := Entry{Name: "b", Source: Source{Policy: &Policy{MaxRows: 10}}}
	if RowCap(1000, a, b) != 10 || RowCap(0, a) != 50 || RowCap(5, a) != 5 {
		t.Error("RowCap")
	}
	bad := []struct {
		kind string
		p    Policy
	}{
		{KindPostgres, Policy{Allow: []string{"sales..x"}}},
		{KindPostgres, Policy{Deny: []string{"[a"}}},
		{KindPostgres, Policy{MaxScanRows: 10}},
		{KindTrino, Policy{MaxRows: -1}},
		{KindFiles, Policy{Allow: []string{"x"}}},
		{KindPostgres, Policy{Mask: []string{" "}}},
	}
	for _, c := range bad {
		if err := c.p.Validate(c.kind); err == nil {
			t.Errorf("%s %+v should be refused", c.kind, c.p)
		}
	}
	if err := (&Policy{MaxScanRows: 1e9, Allow: []string{"hive.*.*"}}).Validate(KindTrino); err != nil {
		t.Error(err)
	}
}

func TestReadRefusesBadPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sources.yaml")
	body := "sources:\n  pg:\n    kind: postgres\n    url: postgres://h/db\n    policy:\n      max_scan_rows: 100\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil || !strings.Contains(err.Error(), "max_scan_rows") {
		t.Fatalf("got %v", err)
	}
}
