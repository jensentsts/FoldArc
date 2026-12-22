package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	notices "foldarc"
)

func TestAboutCreditsAndLanguage(t *testing.T) {
	a := newShelfTest(t)
	a.home()
	a.act(command{Op: "settings"})
	for _, lang := range []int{1, 2, 0, 1, 0} {
		a.act(command{Op: "tab", Index: 0})
		a.act(command{Op: "pref", Text: "language", Index: lang})
		if a.lang != lang || a.v.Settings != 1 || a.present().About != nil {
			t.Fatal("appearance", lang)
		}
		a.act(command{Op: "tab", Index: aboutTab})
		p := a.present().About
		if p == nil || p.Version != version || p.Author != "jensentsts" || p.Text != "" || p.Repository != projectURL || p.Releases != releasesURL || p.Changes[0].Version != version {
			t.Fatal("missing about info")
		}
		if !strings.Contains(notices.License, strings.Replace(p.Copyright, "©", "Copyright (c)", 1)) {
			t.Fatal("stale copyright")
		}
		for i, c := range p.Credits {
			a.act(command{Op: "notice", Index: i + 1})
			detail := a.present().About
			if detail.Name != c.Name || detail.Source != aboutURL(2, i+1) || detail.Text == "" || paths[c.Icon] == "" {
				t.Fatal(c.Name)
			}
			switch c.section {
			case "LICENSE":
				if detail.Text != notices.License || c.License != "MIT + NO CLAUDE License (MITNC-1.0)" {
					t.Fatal("incorrect project license")
				}
			case "":
				if detail.Text != notices.ThirdParty {
					t.Fatal("missing notices")
				}
			default:
				if detail.Text == notices.ThirdParty || !strings.Contains(detail.Text, c.License) || !strings.Contains(detail.Text, "Copyright") || strings.Contains(detail.Text, strings.Repeat("-", 65)) {
					t.Fatal("wrong section", c.Name)
				}
			}
			a.act(command{Op: "notice"})
			if a.present().About.Text != "" {
				t.Fatal("back")
			}
		}
		a.act(command{Op: "notice", Index: len(credits) + 1})
		if a.present().About.Text != "" || aboutURL(2, -1) != "" || aboutURL(3, 1) != "" || aboutURL(2, len(credits)+1) != "" {
			t.Fatal("invalid ID")
		}
	}
	if componentText("absent") != notices.ThirdParty {
		t.Fatal("no fallback")
	}
}

func TestReleaseHistory(t *testing.T) {
	a := newShelfTest(t)
	a.home()
	a.act(command{Op: "settings"})
	a.act(command{Op: "tab", Index: aboutTab})
	if len(releaseHistory) == 0 || releaseHistory[0].Version != version {
		t.Fatal("add the new version without relabeling previous releases")
	}
	seen := map[string]bool{}
	for i, r := range releaseHistory {
		if seen[r.Version] || r.Version == "" || len(r.Sections) == 0 {
			t.Fatalf("missing or duplicate release %q", r.Version)
		}
		seen[r.Version] = true
		for lang := range r.Title {
			a.configure("language", lang)
			a.act(command{Op: "changes", Index: i + 1})
			p := a.present().About
			if p.Name != "" || p.Text != "" || p.Release != r.Version+"   ·   "+r.Title[lang] ||
				r.Title[lang] == "" || r.Summary[lang] == "" || p.Changes[i].Summary != r.Summary[lang] ||
				len(p.Sections) != len(r.Sections) {
				t.Fatalf("incorrect release %s for language %d", r.Version, lang)
			}
			topics := map[string]bool{}
			for j, item := range p.Sections {
				if item.Topic == "" || item.Body == "" || topics[item.Topic] ||
					item.Topic != r.Sections[j].Topic[lang] || item.Body != r.Sections[j].Body[lang] {
					t.Fatalf("%s language %d section %d", r.Version, lang, j)
				}
				topics[item.Topic] = true
			}
			a.act(command{Op: "changes"})
			if overview := a.present().About; overview.Release != "" || len(overview.Sections) != 0 {
				t.Fatal("back should only show summaries")
			}
		}
	}
	if !seen["1.6.0"] || !seen["1.5.3"] {
		t.Fatal("missing earlier changes")
	}
	for _, id := range []int{-1, len(releaseHistory) + 1} {
		a.act(command{Op: "changes", Index: id})
		if a.present().About.Release != "" {
			t.Fatal("invalid release opened")
		}
	}
	a.act(command{Op: "changes", Index: 1})
	a.act(command{Op: "tab", Index: 0})
	a.act(command{Op: "tab", Index: aboutTab})
	if a.present().About.Release != "" {
		t.Fatal("stale release details after changing settings section")
	}
}

func TestLiveLanguageRetainsWorkspace(t *testing.T) {
	a := newShelfTest(t)
	a.home()
	workspaceStep(t, a, "archives", 0)
	a.act(command{Op: "settings"})
	a.configure("language", 1)
	if a.lang != 1 || a.cfg.Language != 1 {
		t.Fatal("switch failed")
	}
	a.act(command{Op: "settings"})
	if v := a.present(); v.Title != "File workspace" || v.Crumbs[0].Name != v.Title || v.Preview.Title != v.Title {
		t.Fatal("stale workspace", v.Title, v.Preview.Title)
	}
	a.act(command{Op: "new"})
	if a.v.Options == nil {
		t.Fatal("expected a draft")
	}
	if name := filepath.Base(a.v.Options.Destination); !strings.HasPrefix(name, "New archive") || a.present().Title != name {
		t.Fatal("title does not match the suggested name", name, a.present().Title)
	}
	file := filepath.Join(t.TempDir(), "文件工作台-Archive.zip")
	a.v.Options.Destination = file
	draft, tab, options, visit := a.b, a.activeTab(), a.v.Options, a.v.Visit
	tab.hasSecret = true
	a.act(command{Op: "settings"})
	for _, lang := range []int{2, 0, 1, 1, 2} {
		a.configure("language", lang)
		if v := a.present(); v.Title != filepath.Base(file) || v.Tree[0].Name != v.Title {
			t.Fatal("translated destination", v.Title, v.Tree[0].Name)
		}
		if a.b != draft || a.activeTab() != tab || !tab.hasSecret || a.v.Options != options || options.Destination != file || a.v.Visit != visit || a.lang != lang {
			t.Fatal("lost draft", lang)
		}
	}
	other := newApp()
	other.loadPreferences()
	if other.lang != 2 {
		t.Fatal("language not persisted")
	}
	a.configure("language", 17)
	if a.lang != 2 || a.cfg.Language != 2 {
		t.Fatal("invalid language accepted")
	}
	a.configure("reset", 0)
	if a.lang != 0 || a.cfg.Language != 0 {
		t.Fatal("reset did not restore default language")
	}
	bad := filepath.Join(t.TempDir(), "not-a-directory")
	must(t, os.WriteFile(bad, []byte("x"), 0600))
	t.Setenv("FOLDARC_CONFIG_DIR", bad)
	a.configure("language", 1)
	if a.lang != 0 || a.cfg.Language != 0 {
		t.Fatal("failed write changed language")
	}
}

// Isolate localization and copy-on-write overhead from disk and UI rendering.
func BenchmarkLocalizedViewport(b *testing.B) {
	a := newApp()
	a.lang = 1
	a.v.Screen = "list"
	a.v.Rows = make([]row, 128)
	for i := range a.v.Rows {
		a.v.Rows[i] = row{ID: i, Name: "文件工作台.md", Type: "TXT"}
	}
	a.v.Tree = make([]nodeView, 300)
	a.v.Kind = "本地文件"
	a.v.Status = "就绪"
	a.present()
	b.ReportAllocs()
	for b.Loop() {
		v := a.present()
		if v.Status != "Ready" || v.Rows[0].Name != "文件工作台.md" {
			b.Fatal("localized user input")
		}
	}
}
