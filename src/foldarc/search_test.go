package main

import (
	"fmt"
	"testing"
)

func TestCombinedSearch(t *testing.T) {
	for _, c := range []struct {
		q, name, path, details string
		dir, want              bool
	}{
		{"年报 ext:pdf,xlsx -草稿", "2025年报.XLSX", "", "", false, true},
		{"年报 ext:pdf,xlsx -草稿", "草稿-年报.pdf", "", "", false, false},
		{"txt -临时", "收件.TXT", "", "临时文件", false, false},
		{"项目 北区", "第3项目.txt", "", "北区 2026-11", false, true},
		{"年度 计划", "计划2026 年度.md", "", "", false, true},
		{"\"年度 计划\"", "年度发展计划.csv", "", "", false, false},
		{"\"年度 计划\"", "2026 年度 计划.csv", "", "", false, true},
		{"\"年度 计", "2026 年度 计划.csv", "", "", false, true},
		{"\"-草稿\"", "-草稿-1.md", "", "", false, true},
		{"-\"第二 版\"", "报告 第二 版.xlsx", "", "", false, false},
		{"*.p?f", "中文.𠮷.PDF", "", "", false, true},
		{"*.p?f", "中文.pdf.bak", "", "", false, false},
		{"中?年报*.??", "中𠮷年报.MD", "", "", false, true},
		{"*.?*ab*c", "aaaa.ABCaaabc", "", "", false, true},
		{"\"a?b\"", "ab-c", "", "", false, false},
		{"材料\\2026\\*.pdf -作废", "报价.pdf", "材料/2026/报价.pdf", "", false, true},
		{"材料/ ext:pdf -作废", "报价.pdf", "材料/2026/报价.pdf", "", false, true},
		{"type:folder 计划", "年度计划", "", "", true, true},
		{"type:file", "资料", "", "", true, false},
		{"类型:文件夹", "计划", "", "", true, true},
		{"扩展名:.pdf，xlsx", "12.pdf", "", "", true, false},
		{"NTFS C:\\", "OS (C:)", "", "C:/ NTFS 本地磁盘", true, true},
		{"   ", "x", "", "", false, true},
	} {
		if got := compileSearch(c.q).matches(c.name, c.path, c.details, c.dir); got != c.want {
			t.Errorf("query %q on %q (%q): got %v", c.q, c.name, c.details, got)
		}
	}
}

func TestArchiveQueryCombinesPathAndFilename(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.b = &book{file: "a.zip", kind: "zip"}
	for _, name := range []string{"材料/2026/报价.pdf", "材料/2026/报价-作废.pdf", "材料/2025/报价.pdf", "材料/2026/报价.txt"} {
		must(t, a.b.add(entry{name: name}))
	}
	a.list()
	a.act(command{Op: "search", Text: "材料/2026/ 报价 ext:pdf -作废"})
	if len(a.order) != 1 || a.b.items[a.order[0]].name != "材料/2026/报价.pdf" {
		t.Fatal(a.order)
	}
	a.act(command{Op: "search"})
	if len(a.order) != 1 || a.b.items[a.order[0]].leaf() != "材料" {
		t.Fatal("did not restore root")
	}
}

func BenchmarkSearch100k(b *testing.B) {
	model := &book{flat: true, local: true, kind: "folder"}
	for i := range 100000 {
		model.items = append(model.items, entry{id: i, name: fmt.Sprintf("北区-年报-%06d.%s", i, []string{"xlsx", "pdf", "txt", "zip"}[i%4]), size: 1})
	}
	if err := model.buildTree(b.Context()); err != nil {
		b.Fatal(err)
	}
	a := app{b: model, nav: navigator{dir: rootID}}
	for _, c := range []struct {
		q string
		n int
	}{{"年报", 100000}, {"年报 ext:pdf,xlsx -草稿", 50000}, {"*.xlsx", 25000}} {
		b.Run(c.q, func(b *testing.B) {
			a.query = c.q
			b.ReportAllocs()
			for b.Loop() {
				a.orderEntries()
			}
			if len(a.order) != c.n {
				b.Fatal(len(a.order))
			}
			if int64(len(a.order)) != a.nav.matches.bytes {
				b.Fatal("result size is stale")
			}
		})
	}
}
