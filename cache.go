package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Older releases stored numbered galleries under a hidden *-cache folder.
// Match the gallery structure so legacy photos stay private without skipping
// unrelated hidden caches or following links.
func isAlbumCache(dir string) bool {
	name := strings.ToLower(filepath.Base(dir))
	if managedFolder(dir) || name == ".foldarc-cache" {
		return true
	}
	if !strings.HasPrefix(name, ".") || !strings.HasSuffix(name, "-cache") {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "gallery-") {
			return false
		}
		images := filepath.Join(dir, e.Name(), "images")
		if info, err := os.Lstat(images); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}
