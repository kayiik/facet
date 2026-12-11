package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Issue #96: a source-built App missing compa-kernel must name the exact
// fetch/build remedy, never the misleading "reinstall it".
func TestPartMissingNamesRemedy(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "kernel", "compa-kernel")
	t.Setenv("FACET_APP_KERNEL", missing)
	_, err := part("FACET_APP_KERNEL", filepath.Join("..", "kernel", "compa-kernel"), kernelRemedy)
	if err == nil {
		t.Fatal("missing kernel: want error")
	}
	for _, want := range []string{"compa-kernel", missing, "fetch-compa-kernel.py", "FACET_APP_KERNEL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "reinstall") {
		t.Errorf("error %q still says reinstall", err)
	}
}

func TestPartPresentResolves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "compa-kernel")
	if err := os.WriteFile(path, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FACET_APP_KERNEL", path)
	got, err := part("FACET_APP_KERNEL", "unused", kernelRemedy)
	if err != nil || got != path {
		t.Fatalf("part = %q, %v; want %q", got, err, path)
	}
}
