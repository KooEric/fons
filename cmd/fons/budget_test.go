//go:build linux || darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// The memory budget is part of the product. Run with FONS_BUDGET=1 (CI does).
const (
	budgetListMB  = 40  // fons ls: no database is opened
	budgetQueryMB = 120 // fons sql "select 42": DuckDB started, nothing attached
	budgetBinMB   = 120 // the release binary, stripped
)

func TestMemoryBudget(t *testing.T) {
	if os.Getenv("FONS_BUDGET") != "1" {
		t.Skip("set FONS_BUDGET=1 to measure")
	}
	bin := filepath.Join(t.TempDir(), "fons")
	build := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", bin, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	sizeMB := st.Size() >> 20
	t.Logf("binary: %d MB", sizeMB)
	if sizeMB > budgetBinMB {
		t.Errorf("binary is %d MB, budget %d MB", sizeMB, budgetBinMB)
	}
	home := t.TempDir()
	measure := func(limit int64, args ...string) {
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "FONS_HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		ru := cmd.ProcessState.SysUsage().(*syscall.Rusage)
		mb := ru.Maxrss >> 10 // Linux reports KiB
		if runtime.GOOS == "darwin" {
			mb = ru.Maxrss >> 20 // macOS reports bytes
		}
		t.Logf("fons %v: %d MB peak", args, mb)
		if mb > limit {
			t.Errorf("fons %v used %d MB, budget %d MB", args, mb, limit)
		}
	}
	measure(budgetListMB, "ls")
	measure(budgetQueryMB, "sql", "select 42")
}
