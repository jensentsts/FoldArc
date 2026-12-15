// Command plugincheck verifies one or more manifests without installing them.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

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
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil {
		return plugins.Manifest{}, e
	}
	return plugins.Parse(b)
}
func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: plugincheck <manifest.json> ...")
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
