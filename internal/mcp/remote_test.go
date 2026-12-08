package mcp

import (
	"os"
	"strings"
	"testing"

	"github.com/KooEric/fons/internal/config"
)

// A remote source that never answers: these tests need no server.
func addRemote(t *testing.T, name, kind, url string) {
	t.Helper()
	path, err := config.GlobalPath()
	if err != nil {
		t.Fatal(err)
	}
	f, err := config.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Sources[name] = config.Source{Kind: kind, URL: url}
	if err := config.Write(path, f); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteSourceNeedsSourceArgument(t *testing.T) {
	setup(t)
	addRemote(t, "wh", config.KindRedshift, "redshift://me@127.0.0.1:1/dev")
	r := session(t, New(Options{}),
		call(1, "query", map[string]any{"sql": "select * from wh.public.orders"}),
		call(2, "query", map[string]any{"sql": "delete from public.orders", "source": "wh"}),
		call(3, "list_sources", nil),
	)
	if msg, isErr := text(t, r[1]); !isErr || !strings.Contains(msg, `source="wh"`) {
		t.Errorf("cross-engine reference: %q", msg)
	}
	if msg, isErr := text(t, r[2]); !isErr || !strings.Contains(msg, "read-only") {
		t.Errorf("delete on remote: %q", msg)
	}
	if msg, _ := text(t, r[3]); !strings.Contains(msg, `{"name":"wh","kind":"redshift","remote":true}`) {
		t.Errorf("list_sources: %s", msg)
	}
}

func TestRemoteSecretNotLeaked(t *testing.T) {
	setup(t)
	t.Setenv("FONS_T_RS_PW", "s3cr3t-value")
	addRemote(t, "wh", config.KindRedshift, "redshift://me:${FONS_T_RS_PW}@127.0.0.1:1/dev")
	r := session(t, New(Options{}), call(1, "query", map[string]any{"sql": "select 1", "source": "wh"}))
	msg, isErr := text(t, r[1])
	if !isErr || strings.Contains(msg, "s3cr3t") {
		t.Fatalf("got %q", msg)
	}
}

// TestRemoteLive runs the tools against a real Trino when FONS_IT_TRINO is set.
func TestRemoteLive(t *testing.T) {
	url := os.Getenv("FONS_IT_TRINO")
	if url == "" {
		t.Skip("FONS_IT_TRINO not set")
	}
	setup(t)
	addRemote(t, "lake", config.KindTrino, url)
	r := session(t, New(Options{MaxRows: 3}),
		call(1, "list_tables", map[string]any{"source": "lake"}),
		call(2, "describe", map[string]any{"table": "lake.customer"}),
		call(3, "peek", map[string]any{"table": "lake.customer", "rows": 2}),
		call(4, "query", map[string]any{"sql": "select custkey, phone from customer order by 1", "source": "lake", "max_rows": 50}),
	)
	for id, want := range map[float64]string{1: "customer", 2: "acctbal", 3: `"masked_columns"`, 4: `"truncated":true`} {
		msg, isErr := text(t, r[id])
		if isErr || !strings.Contains(msg, want) {
			t.Errorf("call %v: want %s in %s", id, want, msg)
		}
	}
	if msg, _ := text(t, r[4]); !strings.Contains(msg, `"row_count":3`) {
		t.Errorf("row cap: %s", msg)
	}
}
