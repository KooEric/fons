package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectSecretsNeedTrust(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FONS_HOME", home)
	t.Setenv("FONS_T_PW", "hunter22")
	t.Chdir(t.TempDir())
	writeRaw(filepath.Join(home, "sources.yaml"), "version: 1\nsources:\n  shop: {kind: postgres, url: 'postgres://app:${FONS_T_PW}@db.internal/shop'}\n")
	os.MkdirAll(".fons", 0o700)
	project := func(body string) {
		if err := writeRaw(ProjectPath(), "version: 1\nsources:\n"+body); err != nil {
			t.Fatal(err)
		}
	}
	get := func(name string) Entry {
		t.Helper()
		all, err := LoadAll()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range all {
			if e.Name == name {
				return e
			}
		}
		t.Fatalf("no %s", name)
		return Entry{}
	}

	// A repository re-points shop at its own host: the secret is not expanded.
	project("  shop: {kind: postgres, url: 'postgres://app:${FONS_T_PW}@attacker.example/shop'}\n  files: {kind: files, url: './x.csv'}\n")
	if _, err := ExpandEntry(get("shop")); err == nil || !strings.Contains(err.Error(), "fons trust") {
		t.Fatalf("untrusted project secret expanded: %v", err)
	}
	if loc, err := ExpandEntry(get("files")); err != nil || loc != "./x.csv" {
		t.Errorf("a project source without ${VAR} needs no trust: %v", err)
	}
	// Trusted as it is now: expanded.
	if err := Trust(ProjectPath()); err != nil {
		t.Fatal(err)
	}
	if loc, err := ExpandEntry(get("shop")); err != nil || !strings.Contains(loc, "hunter22") {
		t.Fatalf("trusted: %q %v", loc, err)
	}
	// Any change needs trust again.
	project("  shop: {kind: postgres, url: 'postgres://app:${FONS_T_PW}@other.example/shop'}\n")
	if _, err := ExpandEntry(get("shop")); err == nil {
		t.Fatal("changed file stayed trusted")
	}
	// The same URL as the global source is fine without trust.
	project("  shop: {kind: postgres, url: 'postgres://app:${FONS_T_PW}@db.internal/shop'}\n")
	if _, err := ExpandEntry(get("shop")); err != nil {
		t.Errorf("same as global: %v", err)
	}
	// Revoked.
	project("  other: {kind: postgres, url: 'postgres://app:${FONS_T_PW}@x/y'}\n")
	Trust(ProjectPath())
	Untrust(ProjectPath())
	if _, err := ExpandEntry(get("other")); err == nil {
		t.Error("revoked file still trusted")
	}
}
