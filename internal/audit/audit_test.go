package audit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFinishAndRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "audit.jsonl")
	t.Setenv("FONS_AUDIT", path)
	t.Setenv("FONS_AUDIT_SQL", "")
	start := time.Now()
	if err := Finish(Entry{Surface: "cli", Command: "sql", Sources: []string{"pg"}, SQL: "select 'hunter2'"}, start, nil, []string{"hunter2"}); err != nil {
		t.Fatal(err)
	}
	if err := Finish(Entry{Surface: "mcp", Command: "query", Sources: []string{"rs"}}, start, errors.New("policy of source rs: x is denied"), nil); err != nil {
		t.Fatal(err)
	}
	if err := Finish(Entry{Surface: "mcp", Command: "query", Sources: []string{"rs"}}, start, errors.New("connection refused"), nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record file: %v %v", info, err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "hunter2") {
		t.Error("a secret reached the record")
	}
	f, _, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	all, err := Read(f, Filter{Source: "rs"}, 0)
	if err != nil || len(all) != 2 || all[0].Outcome != Refused || all[1].Outcome != Failed {
		t.Fatalf("%+v %v", all, err)
	}
	f.Seek(0, 0)
	last, _ := Read(f, Filter{}, 1)
	if len(last) != 1 || last[0].Reason != "connection refused" {
		t.Errorf("last: %+v", last)
	}
	f.Seek(0, 0)
	future, _ := Read(f, Filter{Since: time.Now().Add(time.Hour)}, 0)
	if len(future) != 0 {
		t.Error("since")
	}
}

func TestPath(t *testing.T) {
	t.Setenv("FONS_AUDIT", "off")
	if p, _ := Path(); p != "" {
		t.Error("off")
	}
	t.Setenv("FONS_AUDIT", "")
	t.Setenv("XDG_STATE_HOME", "/tmp/state")
	if p, _ := Path(); p != "/tmp/state/fons/audit.jsonl" {
		t.Error(p)
	}
	t.Setenv("FONS_AUDIT", filepath.Join(t.TempDir(), "none.jsonl"))
	if _, _, err := Open(); !errors.Is(err, ErrNoRecord) {
		t.Error(err)
	}
}
