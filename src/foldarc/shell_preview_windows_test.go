package main

import (
	"os"
	"strings"
	"testing"
)

// Read-only integration check. The packaging job explicitly enables this
// on a clean Windows runner and removes the registration on uninstall.
func TestInstalledZipPreview(t *testing.T) {
	dir := os.Getenv("FOLDARC_TEST_ZIP_PREVIEW")
	if dir == "" {
		t.Skip("requires the installed ZIP preview on a clean Windows runner")
	}
	if status := zipStatus(dir); status != menuOn {
		t.Fatal(status)
	}
	if id := shellExtension("zip", previewIID); !strings.EqualFold(id, zipClass) {
		t.Fatalf("Windows resolved %q, want %q", id, zipClass)
	}
	if id := shellExtension("rar", previewIID); strings.EqualFold(id, zipClass) {
		t.Fatal("ZIP handler leaked to RAR")
	}
}
