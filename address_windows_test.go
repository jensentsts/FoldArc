//go:build !portable

package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCompactTrail(t *testing.T) {
	nodes := []nodeView{{ID: -1, Name: "Archive.zip"}, {ID: 5, Name: "分组 A"}, {ID: 8, Name: "素材"}, {ID: 12, Name: "2026.11"}, {ID: 20, Name: "2026.12"}, {ID: 22, Name: ".antigravity-ide", Active: true}}
	path := fitTrail(nodes, 300)
	if len(path) < 3 || path[0] != nodes[0] || path[1].ID != overflowID || path[len(path)-1] != nodes[len(nodes)-1] {
		t.Fatal(path)
	}
	if len(fitTrail(nodes, 1200)) != len(nodes) {
		t.Fatal("room for every segment")
	}
	nodes[5].Name = strings.Repeat("叠卷📁", 100) + "文件夹"
	compact := fitTrail(nodes, 420)
	end := compact[len(compact)-1]
	if !utf8.ValidString(end.Name) || !strings.HasSuffix(end.Name, "文件夹") || !strings.Contains(end.Name, "…") || len(end.Name) >= len(nodes[5].Name) {
		t.Fatal(end)
	}
}
