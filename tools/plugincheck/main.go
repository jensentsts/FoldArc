// Command plugincheck verifies one or more manifests without installing them.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"foldarc/src/plugins"
)

type result struct {
	Path  string `json:"path"`
	OK    bool   `json:"ok"`
	ID    string `json:"id,omitempty"`
	Error string `json:"error,omitempty"`
}

func check(path string) (plugins.Manifest, error) {
	f, e := os.Open(path)
	if e != nil {
		return plugins.Manifest{}, e
	}
	defer f.Close()
	if strings.EqualFold(filepath.Ext(path), ".faplug") {
		b, e := io.ReadAll(io.LimitReader(f, plugins.MaxPackage+1))
		if e != nil {
			return plugins.Manifest{}, e
		}
		m, e := plugins.ParsePreview(b)
		if e == nil {
			e = m.Check(context.Background())
		}
		return plugins.Manifest{ID: m.ID}, e
	}
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil {
		return plugins.Manifest{}, e
	}
	return plugins.Parse(b)
}
func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: plugincheck <manifest.json | plugin.faplug> ...")
		os.Exit(2)
	}
	seen := map[string]bool{}
	enc := json.NewEncoder(os.Stdout)
	ok := true
	for _, path := range os.Args[1:] {
		m, e := check(path)
		if e == nil && seen[m.ID] {
			e = fmt.Errorf("duplicate plugin id %q", m.ID)
		}
		r := result{Path: path, ID: m.ID, OK: e == nil}
		if e != nil {
			r.Error = e.Error()
			ok = false
		} else {
			seen[m.ID] = true
		}
		if enc.Encode(r) != nil {
			os.Exit(1)
		}
	}
	if !ok {
		os.Exit(1)
	}
}
