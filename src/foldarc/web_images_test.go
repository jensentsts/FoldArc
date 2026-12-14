package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixtureArchive(t *testing.T, data map[string]string) string {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "sample.zip")
	f, err := os.Create(dest)
	must(t, err)
	z := zip.NewWriter(f)
	for name, content := range data {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Modified: time.Date(2026, 5, 14, 11, 35, 26, 0, time.UTC)})
		must(t, err)
		_, err = io.WriteString(w, content)
		must(t, err)
	}
	must(t, z.Close())
	must(t, f.Close())
	return dest
}

func TestOpenOfflineSite(t *testing.T) {
	file := fixtureArchive(t, map[string]string{
		"miniGames/首 页.html":           "<html><head><title>Games</title><style>body{color:red}</style></head><body><h1>Play &amp; go</h1><script>secret()</script></body></html>",
		"miniGames/js/play.mjs":        "import './lib.js'",
		"miniGames/js/lib.js":          "export {}",
		"miniGames/css/ui.css":         "body{color:red}",
		"miniGames/图标.svg":             "<svg/>",
		"miniGames/other/index.html":   "OK",
		"miniGames/.private/data.json": "private",
		"miniGames/source.go":          "private",
		"outside.js":                   "private",
	})
	a := newApp()
	defer a.shutdown()
	var opened string
	a.edit.launch = func(target string) error { opened = target; return nil }
	a.open(file, "")
	awaitOpen(t, a)
	enterNamed(t, a, "miniGames")
	var id int
	for i, e := range a.b.items {
		if strings.HasSuffix(e.name, "首 页.html") {
			id = i
		}
	}
	a.act(command{Op: "select", Index: id})
	waitView(t, a, func() bool { return a.v.Preview.Kind == "content" })
	p := a.v.Preview
	if p.Modified == "" || len(p.Lines) != 2 || p.Lines[1].Text != "Play & go" || p.Lines[1].Kind != "section" || opened != "" {
		t.Fatalf("unexpected passive preview: %+v %s", p, opened)
	}
	enterNamed(t, a, "首 页.html")
	u, err := url.Parse(opened)
	must(t, err)
	if u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Path != "/首 页.html" || u.Query().Get("foldarc") == "" || len(a.edit.copies) != 0 {
		t.Fatalf("bad opening: %s", opened)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Get(opened)
	must(t, err)
	data, err := io.ReadAll(res.Body)
	res.Body.Close()
	must(t, err)
	if res.StatusCode != 200 || !bytes.Contains(data, []byte("secret()")) || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(res.Status)
	}
	for _, test := range []struct {
		target, kind string
		status       int
	}{
		{"/js/play.mjs?v=2", "text/javascript", 200}, {"/css/ui.css", "text/css", 200}, {"/图标.svg", "image/svg+xml", 200}, {"/other/", "text/html", 200},
		{"/outside.js", "", 404}, {"/source.go", "", 404}, {"/.private/data.json", "", 404}, {"/../outside.js", "", 404}, {"/", "", 404},
	} {
		r := httptest.NewRequest("GET", "http://"+u.Host+test.target, nil)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		a.site.ServeHTTP(w, r)
		if w.Code != test.status || w.Header().Get("Content-Type") != test.kind {
			t.Errorf("%s: %d %s", test.target, w.Code, w.Header().Get("Content-Type"))
		}
	}
	for _, kind := range []string{"POST", "service", "host", "cross-site", "anonymous"} {
		r := httptest.NewRequest("GET", opened, nil)
		switch kind {
		case "host":
			r.Host = "invalid.example"
		case "POST":
			r.Method = "POST"
		case "service":
			r.Header.Set("Service-Worker", "script")
		case "cross-site":
			r.URL.RawQuery = ""
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		case "anonymous":
			r.URL.RawQuery = ""
		}
		w := httptest.NewRecorder()
		a.site.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("%s returned %d", kind, w.Code)
		}
	}
	a.closeBooks()
	if res, err = client.Get(opened); err == nil {
		res.Body.Close()
		t.Fatal("site still listening after close")
	}
}

func TestSiteLimits(t *testing.T) {
	for _, name := range []string{"../test.html", "/absolute.html", "a\\b.js", ".hidden/image.svg", "a/../b.css", "private.exe"} {
		if webName(name) {
			t.Errorf("unsafe resource %s", name)
		}
	}
	b := &book{items: []entry{{name: "index.html", size: 50 << 20}}}
	if _, err := b.website(context.Background(), 0, nil); err == nil {
		t.Fatal("oversized site")
	}
}

const sampleVector = `<svg width="100%" height="100%" viewBox="0 0 180 90" xmlns:xlink="http://www.w3.org/1999/xlink" onload="run()"><script>run()</script><image href="file:///secret.png"/><defs><rect id="tile" width="10" height="10" fill="#ffcc00"/></defs><use xlink:href="#tile" x="36"/><text>叠卷</text><circle cx="90" cy="45" r="25" fill="#6699dd"/></svg>`

func TestVectorPreviewAndTiles(t *testing.T) {
	ctx := context.Background()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, err := gz.Write([]byte(sampleVector))
	must(t, err)
	must(t, gz.Close())
	doc, w, h, err := svgDocument(ctx, buf.Bytes())
	must(t, err)
	if w != 1920 || h != 960 || !bytes.Contains(doc, []byte("叠卷")) || !bytes.Contains(doc, []byte("href=\"#tile\"")) || bytes.Contains(doc, []byte("run()")) || bytes.Contains(doc, []byte("secret.png")) {
		t.Fatal(w, h, string(doc))
	}
	for _, bad := range []string{"<html/>", "<svg></svg><svg/>", "<svg>", strings.Repeat("<svg>", 500), "<svg>&unknown;</svg>"} {
		if _, _, _, err := svgDocument(ctx, []byte(bad)); err == nil {
			t.Fatal("accepted invalid XML")
		}
	}
	file := fixtureArchive(t, map[string]string{"vector.SVGZ": buf.String(), "icon.svg": sampleVector, "readme.md": "Test"})
	a := newApp()
	defer a.shutdown()
	if a.cfg.InternalViewer {
		t.Fatal("default viewer changed")
	}
	a.cfg.InternalViewer = true
	a.cfg.Table.Mode = 3
	a.open(file, "")
	awaitOpen(t, a)
	if len(a.b.photos) != 2 {
		t.Fatal("vectors missing from gallery")
	}
	a.syncTiles()
	waitView(t, a, func() bool { return a.tiles.cancel == nil })
	v := a.present()
	count := 0
	for _, r := range v.Rows {
		if r.Picture && r.Thumb != "" && len(a.tiles.items[r.ID].data) > 0 {
			count++
		}
		if !r.Picture && r.Thumb != "" {
			t.Fatal("thumbnail attached to a non-image")
		}
	}
	if count != 2 {
		t.Fatalf("got %d thumbnails", count)
	}
	enterNamed(t, a, "vector.SVGZ")
	waitView(t, a, func() bool { return a.v.Screen == "gallery" && a.current != nil })
	if a.current.w != 1920 || a.current.h != 960 {
		t.Fatal(a.v.Dimensions)
	}
}

func TestLocalPicturePreference(t *testing.T) {
	dir := images(t)
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "")
	awaitOpen(t, a)
	id := a.b.photos[0]
	var path string
	a.edit.launch = func(name string) error { path = name; return nil }
	a.act(command{Op: "enter", Index: id})
	if path != filepath.Join(dir, a.b.items[id].name) {
		t.Fatal("default viewer did not receive local path", path)
	}
	path = ""
	a.cfg.InternalViewer = true
	a.act(command{Op: "openLocalFile", Index: id})
	if path == "" {
		t.Fatal("explicit external open ignored")
	}
	path = ""
	a.act(command{Op: "enter", Index: id})
	waitView(t, a, func() bool { return a.v.Screen == "gallery" && a.current != nil })
	if path != "" {
		t.Fatal("internal viewer launched external app")
	}
}
