package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestSearchFields(t *testing.T) {
	data, err := os.ReadFile("../phonetic/queries.json")
	if err != nil {
		t.Fatal(err)
	}
	var specs [][]any
	if err = json.Unmarshal(data, &specs); err != nil {
		t.Fatal(err)
	}
	mod := time.Date(2026, 11, 14, 23, 59, 59, 0, time.Local)
	for _, tc := range specs {
		name := tc[1].(string)
		if compileSearch(tc[0].(string)).matchesEntry(name, "资料/北区/"+name, "", false, 1536, mod) != tc[2].(bool) {
			t.Errorf("search mismatch %v", tc)
		}
	}
	if compileSearch("size:<1MB").matchesEntry("dir", "", "", true, 0, mod) {
		t.Fatal("folder size is not zero")
	}
	if !compileSearch("date:today").matchesEntry("dir", "", "", true, 0, time.Now()) {
		t.Fatal("today")
	}
}

func TestSearchScan(t *testing.T) {
	root := t.TempDir()
	for name, value := range map[string]string{
		"本月计划.txt": "预算 SCHEDULE A", "资料/年度计划.txt": "预算 Schedule A", "资料/二级/年度计划.txt": "另一个内容",
		"资料/旧编码.txt": "\xd6\xd0\xce\xc4", "资料/Unicode.txt": "\xff\xfe\x2d\x4e\x87\x65", "资料/binary.txt": "\x00中文",
		"资料/数据.docx": "预算 Schedule A",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink(root, filepath.Join(root, "资料", "loop"))
	for _, tc := range []struct {
		q    string
		deep bool
		want int
	}{
		{"ndjh ext:txt", true, 2}, {"ndjh", false, 0}, {"jh", false, 1},
		{"资料/*.txt", true, 5}, {"path:二级 ext:txt", true, 1},
		{"内容:\"Schedule A\" 预算", true, 0}, {"内容:\"Schedule A\" jh", true, 2},
		{"content:预算", false, 1}, {"ext:txt content:中文", true, 2},
		{"ext:txt -content:预算 jh", true, 1}, {"type:folder", true, 2},
		{"", true, 0}, {"content:", true, 0}, {"size:bad", true, 0},
	} {
		var hits []fileMatch
		var done bool
		scanFiles(t.Context(), []string{root}, tc.deep, compileSearch(tc.q), func(batch searchBatch) bool {
			hits = append(hits, batch.hits...)
			done = batch.done
			return true
		})
		if !done || len(hits) != tc.want {
			t.Errorf("%+v done=%t hits=%v", tc, done, hits)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	scanFiles(ctx, []string{root}, true, compileSearch("*"), func(searchBatch) bool { t.Fatal("cancelled search published results"); return false })
}

func TestSearchMultiRootAndLimits(t *testing.T) {
	left, right := t.TempDir(), t.TempDir()
	for _, dir := range []string{left, right} {
		if err := os.WriteFile(filepath.Join(dir, "年度计划.txt"), []byte("报表"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	big := filepath.Join(left, "过大.txt")
	if err := os.WriteFile(big, []byte("报表"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, searchTextLimit+1); err != nil {
		t.Fatal(err)
	}
	matches := make(map[string]bool)
	var done bool
	scanFiles(t.Context(), []string{left, filepath.Join(left, "已删除"), right}, true, compileSearch("内容:报表"), func(b searchBatch) bool {
		for _, h := range b.hits {
			matches[filepath.Dir(h.path)] = true
		}
		if b.done {
			done = true
			if b.skipped != 1 || b.large != 1 || b.limited {
				t.Fatalf("unexpected report %+v", b)
			}
		}
		return true
	})
	if !done || !matches[left] || !matches[right] {
		t.Fatal(matches)
	}
	for i := range 135 {
		if err := os.WriteFile(filepath.Join(right, strconv.Itoa(i)+".txt"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var batches int
	scanFiles(ctx, []string{right}, true, compileSearch("*.txt"), func(b searchBatch) bool {
		if b.done || len(b.hits) > 128 {
			t.Fatal("expected a bounded partial batch")
		}
		batches++
		cancel()
		return true
	})
	if batches != 1 {
		t.Fatal("unexpected delivery after cancellation", batches)
	}
}

func TestSearchMarksAndFrontier(t *testing.T) {
	for _, c := range [][3]string{
		{"ndjh", "🎯年度计划.txt", "[2,4]"},
		{"niandujihua", "年度计划.txt", "[0,4]"},
		{"ai", "下载_修改_打开", ""},
		{"ai", "🎯mainAI.pak", "[3,2,6,2]"},
		{"ai", "爱_改_开", "[0,1]"},
		{"-ndjh", "年度计划", ""},
		{"ai", "a-i", ""},
	} {
		if got := compileSearch(c[0]).marks(c[1], false); string(got) != c[2] {
			t.Errorf("%s %s: want %s got %s", c[0], c[1], c[2], got)
		}
	}
	dir := t.TempDir()
	for j := 0; j < 9; j++ {
		sub := filepath.Join(dir, strconv.Itoa(j), "sub")
		if err := os.MkdirAll(sub, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "hit.txt"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	var end searchBatch
	scanFilesBounded(context.Background(), []string{dir}, true, compileSearch("hit.txt"), func(b searchBatch) bool { n += len(b.hits); end = b; return true }, 1)
	if !end.done || end.limited || end.skipped != 0 || n != 9 || end.seen != 27 {
		t.Fatalf("frontier lost entries %d, %+v", n, end)
	}
}

func TestParallelSearchFrontier(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 16; i++ {
		dir := filepath.Join(root, strconv.Itoa(i), "nested")
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
		for n := 0; n < 9; n++ {
			if e := os.WriteFile(filepath.Join(dir, "年度计划"+strconv.Itoa(n)+".txt"), nil, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	for _, limit := range []int{1, 32} {
		paths := map[string]bool{}
		var seen, done int
		scanWithWorkers(t.Context(), []string{root}, true, compileSearch("ndjh"), func(b searchBatch) bool {
			if b.seen < seen || b.limited || b.skipped != 0 || len(b.hits) > 128 {
				t.Error("incorrect counters")
			}
			seen = b.seen
			for _, h := range b.hits {
				if paths[h.path] {
					t.Error("duplicate search hit")
				}
				paths[h.path] = true
			}
			if b.done {
				done++
			}
			return true
		}, limit, 2)
		if len(paths) != 144 || seen != 176 || done != 1 {
			t.Fatal(len(paths), seen, done)
		}
	}
	calls := 0
	scanWithWorkers(t.Context(), []string{root}, true, compileSearch("*.txt"), func(b searchBatch) bool { calls++; return false }, 1, 2)
	if calls != 1 {
		t.Fatal("published after consumer stopped")
	}
}

func TestSearchRegexpFileName(t *testing.T) {
	q := compileSearch("re:(?:报告|plan) \\d{2}\\.pdf$")
	if q.invalid || !q.matches("📁报告 25.PDF", "", "", false) || q.matches("报告 2.pdf", "", "", false) || q.matches("other", "报告 25.pdf", "plan 12.pdf", false) || q.marks("📁报告 25.PDF", false) != "[2,9]" {
		t.Fatalf("regex hit spans: %s", q.marks("📁报告 25.PDF", false))
	}
	for _, raw := range []string{"re:", "re:(", "re:["} {
		q := compileSearch(raw)
		if !q.invalid || q.matches("other", "", "", false) {
			t.Fatal(raw)
		}
	}
	if compileSearch("a.b").matches("acb", "", "", false) {
		t.Fatal("literal search interpreted dot")
	}
}
