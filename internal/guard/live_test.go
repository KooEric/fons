package guard

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/remote"
)

// TestLiveScan asks real servers for plans; it runs where CI starts them (see the remote
// package's live tests for the variables). tpch/tiny customer has 1,500 rows.
func TestLiveScan(t *testing.T) {
	cases := []struct {
		kind, env, small, big string
	}{
		{config.KindTrino, "FONS_IT_TRINO", "SELECT name FROM customer WHERE custkey = 1", "SELECT * FROM customer c JOIN orders o ON c.custkey = o.custkey"},
		{config.KindPresto, "FONS_IT_PRESTO", "SELECT name FROM nation", "SELECT * FROM customer c JOIN orders o ON c.custkey = o.custkey"},
		{config.KindRedshift, "FONS_IT_REDSHIFT", "SELECT 1", "SELECT * FROM sales.orders a, sales.orders b, sales.orders c"},
	}
	for _, lc := range cases {
		t.Run(lc.kind, func(t *testing.T) {
			url := os.Getenv(lc.env)
			if url == "" {
				t.Skipf("%s not set", lc.env)
			}
			src := config.Entry{Name: "it", Source: config.Source{Kind: lc.kind, URL: url, Policy: &config.Policy{MaxScanRows: 2000}}}
			c, err := remote.Open(src)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := RemoteQuery(ctx, c, src, lc.small); err != nil {
				t.Errorf("small query refused: %v", err)
			}
			err = RemoteQuery(ctx, c, src, lc.big)
			if err == nil || !strings.Contains(err.Error(), "max_scan_rows") {
				t.Errorf("big query: got %v, want a max_scan_rows refusal", err)
			}
			t.Log(err)
		})
	}
}
