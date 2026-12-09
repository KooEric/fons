package mcp

import (
	"fmt"
	"strings"
	"testing"
)

func scaleContext() *Context {
	c := &Context{Version: 1, Text: "The SQL builds 202 tables; call definitions.", Blocks: []Block{
		{Name: "analytics.net_revenue_monthly", Reads: []string{"shop.main.orders"},
			Text: "analytics.net_revenue_monthly (models/net_revenue.sql:2) reads shop.main.orders\n" +
				"  note: Net revenue: delivered and returned orders, minus every refund.\n" +
				"  keeps: o.status in ('delivered', 'returned')"},
		{Name: "marts.repeat_buyers", Reads: []string{"shop.main.orders"},
			Text: "marts.repeat_buyers (models/repeat_buyers.sql:3) reads shop.main.orders\n" +
				"  note: Repeat buyer: at least three delivered orders.\n  keeps: count(*) >= 3"},
	}}
	for i := 0; i < 200; i++ {
		c.Blocks = append(c.Blocks, Block{Name: fmt.Sprintf("stg.stg_orders_daily_%03d", i),
			Text: fmt.Sprintf("stg.stg_orders_daily_%03d (models/x.sql:2) reads shop.main.orders\n  note: orders daily.\n  keeps: status = 'shipped'", i)})
	}
	return c
}

func TestDefinitionsSearchFindsTheModelAmongMany(t *testing.T) {
	c := scaleContext()
	got, err := c.definitions("", "How many repeat buyers do we have?")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "marts.repeat_buyers") || !strings.Contains(got, "count(*) >= 3") {
		t.Errorf("repeat buyers: %q", got)
	}
	got, _ = c.definitions("", "What was our net revenue in 2025?")
	if !strings.HasPrefix(got, "analytics.net_revenue_monthly") || strings.Contains(got, "stg_orders_daily") {
		t.Errorf("net revenue: %q", got)
	}
	if got, _ := c.definitions("", "how much of the weather"); !strings.Contains(got, "Nothing in the repository's SQL matches") {
		t.Errorf("no match: %q", got)
	}
}

func TestDefinitionsByNameAndLimit(t *testing.T) {
	c := scaleContext()
	got, _ := c.definitions("repeat_buyers, analytics.net_revenue_monthly, nope", "")
	if !strings.Contains(got, "marts.repeat_buyers") || !strings.Contains(got, "net_revenue_monthly") ||
		!strings.Contains(got, "No table named nope") {
		t.Errorf("by name: %q", got)
	}
	var names []string
	for i := 0; i < 200; i++ {
		names = append(names, fmt.Sprintf("stg_orders_daily_%03d", i))
	}
	got, _ = c.definitions(strings.Join(names, ","), "")
	if len(got) > definitionsMax+200 || !strings.Contains(got, "more matched") {
		t.Errorf("a reply must stay short: %d chars", len(got))
	}
	if _, err := (&Context{}).definitions("x", ""); err == nil {
		t.Error("no blocks must be an error")
	}
}

func TestDefinitionsToolOnlyWithBlocks(t *testing.T) {
	setup(t)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	has := func(s *Server) bool {
		for _, tool := range session(t, s, list)[1]["result"].(map[string]any)["tools"].([]any) {
			if tool.(map[string]any)["name"] == "definitions" {
				return true
			}
		}
		return false
	}
	if has(New(Options{Context: &Context{Version: 1, Text: "x"}})) {
		t.Error("a context without blocks must not offer definitions")
	}
	s := New(Options{Format: "compact", Context: scaleContext()})
	if !has(s) {
		t.Fatal("definitions missing")
	}
	got, isErr := text(t, session(t, s, call(2, "definitions", map[string]any{"search": "repeat buyers"}))[2])
	if isErr || !strings.Contains(got, "count(*) >= 3") {
		t.Errorf("tool call: %q %v", got, isErr)
	}
}
