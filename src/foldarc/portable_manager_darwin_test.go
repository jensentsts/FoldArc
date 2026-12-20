//go:build darwin

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// An opt-in LaunchServices smoke test. It does not inspect Finder windows.
func TestPortableFinder(t *testing.T) {
	if os.Getenv("FOLDARC_TEST_FINDER") != "1" {
		t.Skip("requires a macOS desktop")
	}
	file := filepath.Join(t.TempDir(), "FoldArc 中 ' #%.txt")
	if err := os.WriteFile(file, []byte("FoldArc"), 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	err := revealPortable("darwin", file, func(program string, args ...string) error {
		if called || program != "/usr/bin/open" || !reflect.DeepEqual(args, []string{"-R", file}) {
			t.Fatalf("unexpected invocation %s %q", program, args)
		}
		called = true
		return runPortableManager(program, args...)
	})
	if err != nil || !called {
		t.Fatalf("Finder invocation failed: called=%v err=%v", called, err)
	}
}
