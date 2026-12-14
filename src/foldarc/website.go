package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	htmltok "golang.org/x/net/html"
)

// A web document gets a separate, read-only origin. The UI's control API,
// the filesystem and the password never belong to this origin.
var webTypes = map[string]string{
	".html": "text/html", ".htm": "text/html", ".xhtml": "application/xhtml+xml",
	".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript", ".json": "application/json",
	".webmanifest": "application/manifest+json", ".wasm": "application/wasm", ".xml": "application/xml",
	".avif": "image/avif", ".svg": "image/svg+xml", ".png": "image/png", ".apng": "image/apng",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif",
	".ico": "image/x-icon", ".bmp": "image/bmp", ".ttf": "font/ttf", ".otf": "font/otf",
	".woff": "font/woff", ".woff2": "font/woff2", ".mp3": "audio/mpeg", ".wav": "audio/wav",
	".ogg": "audio/ogg", ".m4a": "audio/mp4", ".mp4": "video/mp4", ".webm": "video/webm",
	".vtt": "text/vtt", ".glb": "model/gltf-binary", ".gltf": "model/gltf+json",
}

func webDocument(name string) bool {
	return oneOf(strings.ToLower(path.Ext(name)), ".html .htm .xhtml")
}
func webName(name string) bool {
	if len(name) > 4096 || webTypes[strings.ToLower(path.Ext(name))] == "" {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || !validLeaf(part) {
			return false
		}
	}
	return true
}

type archiveSite struct {
	server             *http.Server
	files              map[string][]byte
	token, entry, host string
}

func (s *archiveSite) close() {
	if s != nil && s.server != nil {
		_ = s.server.Close()
	}
}

func (b *book) website(ctx context.Context, id int, notify progress) (*archiveSite, error) {
	const maxWebBytes = 128 << 20
	const maxWebFile = 48 << 20
	const maxWebItems = 4096
	name := b.items[id].name
	if !webDocument(name) || !webName(name) || b.local || b.items[id].dir {
		return nil, errors.New("网页路径无效")
	}
	// Strip one enclosing site directory. Both pages/... -> ../css/... and
	// root-relative references like /js/app.js now reach the same tree.
	prefix := ""
	if i := strings.IndexByte(name, '/'); i >= 0 {
		prefix = name[:i+1]
		// A nested page in a site whose home page lives at archive root
		// may depend on sibling folders such as ../css or ../images.
		for _, e := range b.items {
			if !e.dir && oneOf(strings.ToLower(e.name), "index.html index.htm index.xhtml") {
				prefix = ""
				break
			}
		}
	}
	s := &archiveSite{token: rand.Text(), entry: strings.TrimPrefix(name, prefix), files: map[string][]byte{}}
	ids := map[int]bool{}
	var total, done int64
	for i, e := range b.items {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e.dir || !strings.HasPrefix(e.name, prefix) || !webName(e.name) {
			continue
		}
		key := strings.TrimPrefix(e.name, prefix)
		if _, exists := s.files[key]; exists {
			return nil, errors.New("网页资源路径重复")
		}
		if e.size < 0 || e.size > maxWebFile || total+e.size > maxWebBytes || len(ids) >= maxWebItems {
			return nil, errors.New("网页资源过多或过大，请先解压后打开")
		}
		total += e.size
		s.files[key] = nil
		ids[i] = true
	}
	err := b.each(ctx, ids, func(i int, e entry, r io.Reader) error {
		data, err := io.ReadAll(io.LimitReader(cancelReader{ctx, r}, e.size+1))
		if err != nil {
			return err
		}
		if int64(len(data)) != e.size {
			return io.ErrUnexpectedEOF
		}
		s.files[strings.TrimPrefix(e.name, prefix)] = data
		done += e.size
		if notify != nil {
			notify(done, total, e.name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(s.files[s.entry]) == 0 {
		return nil, errors.New("空文件")
	}
	return s, ctx.Err()
}

func (s *archiveSite) start() (string, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	s.host = listener.Addr().String()
	s.server = &http.Server{Handler: s, ReadHeaderTimeout: 4 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	go s.server.Serve(listener)
	u := url.URL{Scheme: "http", Host: s.host, Path: "/" + s.entry, RawQuery: "foldarc=" + s.token}
	return u.String(), nil
}

func (s *archiveSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; media-src 'self' blob: data:; worker-src 'self' blob:; frame-ancestors 'self'; object-src 'none'; base-uri 'self'; form-action 'none'")
	key := strings.TrimPrefix(r.URL.Path, "/")
	// The secret bootstraps a single origin. Browser subresources, module
	// imports and subsequent page navigations carry Fetch Metadata instead.
	allowed := key == s.entry && r.URL.Query().Get("foldarc") == s.token
	if !allowed {
		site := r.Header.Get("Sec-Fetch-Site")
		allowed = site == "same-origin" || site == "" && strings.HasPrefix(r.Referer(), "http://"+s.host+"/")
	}
	if !allowed || r.Host != s.host || (r.Method != "GET" && r.Method != "HEAD") || r.Header.Get("Service-Worker") != "" || r.Header.Get("Sec-Fetch-Dest") == "serviceworker" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if key == "" || strings.HasSuffix(key, "/") {
		if _, ok := s.files[key+"index.html"]; ok {
			key += "index.html"
		} else {
			key += "index.htm"
		}
	}
	data, ok := s.files[key]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h.Set("Content-Type", webTypes[strings.ToLower(path.Ext(key))])
	http.ServeContent(w, r, key, time.Time{}, bytes.NewReader(data))
}

func (a *app) openWeb(id int) {
	b := a.b
	open := func() {
		a.run("正在准备网页…", func(ctx context.Context, notify progress) (func(), error) {
			site, err := b.website(ctx, id, notify)
			if err != nil {
				return nil, err
			}
			return func() {
				address, err := site.start()
				if err == nil {
					openURL := a.edit.launch
					if openURL == nil {
						openURL = launch
					}
					err = openURL(address)
				}
				if err != nil {
					site.close()
					a.status(err.Error(), true)
					return
				}
				a.site.close()
				a.site = site
				a.status("已在浏览器打开，关闭压缩包后停止提供网页资源", false)
			}, nil
		})
	}
	if b.encrypted {
		a.ask(decision{Title: "在浏览器中打开网页？", Detail: b.items[id].name, Note: "浏览器可读取同一站点的已解密资源并运行网页脚本。", Primary: "打开网页"}, func(_ int, _ string) { open() })
	} else {
		open()
	}
}

// Passive selection extracts readable text, never starts an app or runs JS.
func (p *preview) webSummary(raw []byte) {
	text, _ := decodeText(raw)
	z := htmltok.NewTokenizer(strings.NewReader(text))
	kind := "text"
	var line strings.Builder
	flush := func() { p.add(kind, strings.Join(strings.Fields(line.String()), " ")); line.Reset(); kind = "text" }
	skip := ""
	for len(p.Lines) < maxLines {
		typ := z.Next()
		if typ == htmltok.ErrorToken {
			break
		}
		token := z.Token()
		if skip != "" {
			if typ == htmltok.EndTagToken && token.Data == skip {
				skip = ""
			}
			continue
		}
		switch typ {
		case htmltok.StartTagToken, htmltok.SelfClosingTagToken:
			switch token.Data {
			case "script", "style", "template", "noscript", "svg", "iframe":
				if typ == htmltok.StartTagToken {
					skip = token.Data
				}
			case "title", "h1", "h2", "h3", "h4", "h5", "h6":
				flush()
				kind = "section"
			case "br", "p", "div", "article", "section", "tr", "main", "header", "footer":
				flush()
			case "td", "th":
				line.WriteString("  ")
			case "li":
				flush()
				line.WriteString("• ")
			case "img":
				for _, attr := range token.Attr {
					if attr.Key == "alt" {
						line.WriteString(attr.Val)
					}
				}
			}
		case htmltok.EndTagToken:
			if oneOf(token.Data, "title h1 h2 h3 h4 h5 h6 p div li tr article section main header footer") {
				flush()
			}
		case htmltok.TextToken:
			line.WriteString(token.Data)
		}
	}
	flush()
	p.Note = "双击在浏览器中打开完整网页"
}
