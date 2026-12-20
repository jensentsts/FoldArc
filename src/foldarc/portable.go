//go:build !windows || portable

package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"foldarc/src/plugins"
	"foldarc/src/ui"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const useBGRA = false

var html = ui.Portable

var portableMark = ui.SmallIcon

func init() {
	html = windowLayout(html, systemRoundedCorners())
	html = strings.Replace(html, "/*FOLDARC_ALPINE*/", base64.StdEncoding.EncodeToString(ui.Alpine), 1)
	html = strings.Replace(html, "/*FOLDARC_MARK*/", base64.StdEncoding.EncodeToString(portableMark), 1)
	menus := map[string][]menuNode{}
	for _, name := range menuTypes {
		menus[name] = menuTree(name, true)
	}
	types := make([][3]string, 0, len(newFileTypes))
	for _, f := range newFileTypes {
		types = append(types, [3]string{f.Label, f.Ext, f.icon()})
	}
	typesJSON, _ := json.Marshal(types)
	html = strings.Replace(html, "/*NEWTYPES*/[]", string(typesJSON), 1)
	menuJSON, _ := json.Marshal(menus)
	html = strings.Replace(html, "/*MENUS*/{}", string(menuJSON), 1)
	data, _ := json.Marshal(paths)
	html = strings.Replace(html, "/*ICONS*/{}", string(data), 1)
	order, _ := json.Marshal(formatOrder)
	html = strings.Replace(html, "/*FORMATORDER*/[]", string(order), 1)
	formats, _ := json.Marshal(createFormats)
	html = strings.Replace(html, "/*FORMATS*/[]", string(formats), 1)
	html = strings.Replace(html, "/*RECYCLE*/false", strconv.FormatBool(portableTrashEnabled()), 1)
	html = strings.Replace(html, "/*MAC_TRASH*/false", strconv.FormatBool(runtime.GOOS == "darwin"), 1)
	html = aboutMarkup(html)
	initLanguages.Do(buildLanguages)
	messages, _ := json.Marshal(labels)
	html = strings.Replace(html, "/*MESSAGES*/{}", string(messages), 1)
	html = strings.Replace(html, "/*ABOUT_ICON*/", base64.StdEncoding.EncodeToString(ui.Icon), 1)
}

func showError(e error)        { fmt.Fprintln(os.Stderr, e) }
func openImage(p string) error { return openAssociated(p, false, nil, nil) }
func runShellDialog() error    { return errors.New("仅支持 Windows 桌面版") }

func launch(p string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "/usr/bin/open"
	}
	if opener == "xdg-open" && filepath.IsAbs(p) {
		if _, err := exec.LookPath("gio"); err == nil {
			if err := runPortableManager("gio", "open", p); err == nil {
				return nil
			}
		}
	}
	cmd := exec.Command(opener, p)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// The web client has no native filesystem drop source. Never interpret
// a local drop as an open request.
func (a *app) dropLocal([]string, bool, bool) { a.status("请在系统文件管理器中操作", true) }

func (a *app) requestAdd()           { a.chooseAddKind() }
func (a *app) requestOpen(pw string) { a.chooseOpenKind(pw) }

func choose(kind, hint string) ([]string, error) {
	folder := kind == "folder" || kind == "adddir" || kind == "dest" || kind == "temp"
	multi := kind == "add" || kind == "open"
	var cmd *exec.Cmd
	sep := "\n"
	if runtime.GOOS == "darwin" {
		script := "POSIX path of (choose file)"
		if folder {
			script = "POSIX path of (choose folder)"
		}
		if multi {
			script = "set fs to choose file with multiple selections allowed\nset txt to \"\"\nrepeat with f in fs\nset txt to txt & POSIX path of f & linefeed\nend repeat\nreturn txt"
		}
		if kind == "save" {
			script = "on run args\nif (count of args) = 1 then return POSIX path of (choose file name default name (item 1 of args))\nreturn POSIX path of (choose file name default name (item 1 of args) default location (POSIX file (item 2 of args)))\nend run"
		}
		cmd = exec.Command("/usr/bin/osascript", "-e", script)
		if kind == "save" {
			cmd.Args = append(cmd.Args, filepath.Base(hint))
			if filepath.IsAbs(hint) {
				cmd.Args = append(cmd.Args, filepath.Dir(hint))
			}
		}
	} else if _, e := exec.LookPath("zenity"); e == nil {
		args := []string{"--file-selection"}
		if folder {
			args = append(args, "--directory")
		}
		if multi {
			args = append(args, "--multiple", "--separator=\n")
		}
		if kind == "save" {
			args = append(args, "--save", "--filename="+hint)
		}
		cmd = exec.Command("zenity", args...)
	} else if _, e := exec.LookPath("kdialog"); e == nil {
		args := []string{"--getopenfilename"}
		if folder {
			args = []string{"--getexistingdirectory"}
		}
		if multi {
			args = append(args, "--multiple", "--separate-output")
		}
		if kind == "save" {
			args = []string{"--getsavefilename", hint}
		}
		cmd = exec.Command("kdialog", args...)
	} else {
		return nil, errors.New("文件选择需要 zenity 或 kdialog，也可通过命令行传入文件")
	}
	out, err := cmd.Output()
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) && e.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}
	val := strings.TrimRight(string(out), "\r\n")
	if val == "" {
		return nil, nil
	}
	paths := strings.Split(val, sep)
	for i, p := range paths {
		if !filepath.IsAbs(p) {
			return nil, errors.New("请选择本地绝对路径")
		}
		paths[i] = filepath.Clean(p)
	}
	return paths, nil
}

type localSession struct {
	mu           sync.Mutex
	app          *app
	host, secret string
	last         time.Time
	quit         chan struct{}
	once         sync.Once
	drag         downloadTicket
}

// Chromium's DownloadURL cannot send our API header. A drag authorizes one
// GET of one selected file without revealing the authenticated session URL.
type downloadTicket struct {
	Token    string
	Revision uint64
	Index    int
	expires  time.Time
}

func (t downloadTicket) valid(a *app) bool {
	return t.Revision == a.revision && a.v.listing() && !a.v.Busy &&
		a.b != nil && a.v.HasArchive && t.Index >= 0 && t.Index < len(a.b.items) &&
		len(a.selection) == 1 && a.selection[t.Index] && !a.b.items[t.Index].dir &&
		a.b.items[t.Index].size <= maxExpand
}

// Keep the last chunk until the archive reader has also verified the checksum.
type downloadWriter struct {
	dst  io.Writer
	tail []byte
}

func (d *downloadWriter) Write(p []byte) (int, error) {
	if len(d.tail) > 0 {
		if _, err := d.dst.Write(d.tail); err != nil {
			return 0, err
		}
	}
	d.tail = append(d.tail[:0], p...)
	return len(p), nil
}

func (s *localSession) download(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	t, a := s.drag, s.app
	if len(t.Token) != 36 || r.URL.Path != "/export/"+t.Token || time.Now().After(t.expires) || !t.valid(a) {
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	s.drag = downloadTicket{}
	b := a.b
	if !a.worker.TryLock() {
		s.mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		return
	}
	s.mu.Unlock()
	defer a.worker.Unlock()
	e := b.items[t.Index]
	name, err := safeName(e.name)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(name)}))
	w.Header().Set("Content-Length", fmt.Sprint(e.size))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
	dst := downloadWriter{dst: w}
	m := meter{ctx: r.Context()}
	err = b.each(r.Context(), map[int]bool{t.Index: true}, func(_ int, e entry, src io.Reader) error {
		return m.copy(&dst, src, e)
	})
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	_, _ = w.Write(dst.tail)
}

func (s *localSession) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src blob: data:; media-src blob:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	if r.Host != s.host {
		w.WriteHeader(403)
		return
	}
	if r.URL.Path == "/" && r.Method == "GET" {
		h.Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, html)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/export/") && r.Method == "GET" {
		s.download(w, r)
		return
	}
	if r.Method != "POST" || r.Header.Get("X-FoldArc") != s.secret || r.Header.Get("Origin") != "http://"+s.host {
		w.WriteHeader(403)
		return
	}
	s.mu.Lock()
	s.last = time.Now()
	a := s.app
	a.drain()
	a.pluginTick()
	if r.URL.Path == "/folder-view" {
		var q struct {
			Index int
			Visit uint64
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&q) != nil {
			s.mu.Unlock()
			w.WriteHeader(400)
			return
		}
		dest, cfg, lang := a.managerTarget(q.Index), a.cfg, a.lang
		visit := a.v.Visit
		s.mu.Unlock()
		if dest == "" || visit != q.Visit {
			w.WriteHeader(409)
			return
		}
		select {
		case folderLookups <- struct{}{}:
			defer func() { <-folderLookups }()
		default:
			w.WriteHeader(429)
			return
		}
		v, err := folderSnapshot(r.Context(), dest, cfg, 1, lang)
		if err != nil {
			w.WriteHeader(404)
			return
		}
		h.Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
		return
	}
	if r.URL.Path == "/opener" {
		var c struct{ Index int }
		ext := ""
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&c) == nil && a.b != nil && !a.v.Busy && a.v.Dialog == nil && c.Index >= 0 && c.Index < len(a.b.items) {
			allowed := a.actionSelection()[c.Index]
			if a.v.listing() {
				for _, row := range a.v.Rows {
					if row.ID == c.Index {
						allowed = true
						break
					}
				}
			}
			e := a.b.items[c.Index]
			if allowed && (e.picture || canChooseEditor(e.name)) {
				ext = strings.ToLower(filepath.Ext(e.name))
			}
		}
		tr := app{lang: a.lang}
		s.mu.Unlock()
		if ext == "" {
			w.WriteHeader(204)
			return
		}
		program := applicationFor(ext, "")
		known := program.Name != ""
		program.Name = tr.openerLabel(program.Name)
		h.Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			application
			Known bool
		}{program, known})
		return
	}
	if r.URL.Path == "/paths" || r.URL.Path == "/names" {
		content := ""
		if (a.v.listing() || a.v.Screen == "gallery") && a.b != nil && !a.v.Busy {
			content = a.copyText(r.URL.Path == "/names")
		}
		s.mu.Unlock()
		h.Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, content)
		return
	}
	if r.URL.Path == "/tile" {
		var req struct {
			ID  int
			Key string
		}
		var data []byte
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req) == nil && a.tiles.book == a.b && a.v.listing() && a.cfg.Table.Mode >= 2 {
			if tile, ok := a.tiles.items[req.ID]; ok && tile.key == req.Key {
				data = tile.data
			}
		}
		s.mu.Unlock()
		if len(data) == 0 {
			w.WriteHeader(204)
			return
		}
		if len(data) > 4 && string(data[:4]) == "<svg" {
			h.Set("Content-Type", "image/svg+xml")
		} else {
			h.Set("Content-Type", "image/png")
		}
		_, _ = w.Write(data)
		return
	}
	if r.URL.Path == "/preview" {
		d := a.peek.data
		ready := a.v.listing() && !a.cfg.HidePreview && d != nil && r.URL.Query().Get("id") == fmt.Sprint(d.Serial)
		s.mu.Unlock()
		if !ready {
			w.WriteHeader(204)
			return
		}
		if d.animation != nil {
			idx, err := strconv.Atoi(r.URL.Query().Get("frame"))
			if err != nil {
				idx = 0
			}
			if idx < 0 || idx >= len(d.animation.frames) {
				w.WriteHeader(404)
				return
			}
			h.Set("Content-Type", "image/png")
			_ = d.animation.frames[idx].png(w)
			return
		}
		if d.frame != nil {
			h.Set("Content-Type", "image/png")
			if len(d.frame.vector) > 0 {
				h.Set("Content-Type", "image/svg+xml")
				_, _ = w.Write(d.frame.vector)
			} else {
				_ = d.frame.png(w)
			}
			return
		}
		if len(d.media) > 0 {
			h.Set("Content-Type", d.mime)
			_, _ = w.Write(d.media)
			return
		}
		w.WriteHeader(204)
		return
	}
	if r.URL.Path == "/image" {
		f := a.current
		ok := a.v.Screen == "gallery" && f != nil && f.pos == a.pos
		s.mu.Unlock()
		if !ok {
			w.WriteHeader(204)
			return
		}
		h.Set("Content-Type", "image/png")
		if len(f.vector) > 0 {
			h.Set("Content-Type", "image/svg+xml")
			_, _ = w.Write(f.vector)
		} else {
			_ = f.png(w)
		}
		return
	}
	defer s.mu.Unlock()
	if r.URL.Path == "/ticket" {
		var t downloadTicket
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&t) != nil || len(t.Token) != 36 || !t.valid(a) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		t.expires = time.Now().Add(time.Minute)
		s.drag = t
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/paste" {
		tree := r.URL.Query().Get("tree") == "1"
		var target string
		shelf := 0
		if tree && r.URL.Query().Has("shelf") {
			root, err := strconv.Atoi(r.URL.Query().Get("shelf"))
			shelf = a.visibleShelfTarget(root)
			if err != nil || shelf < stationID || r.URL.Query().Get("visit") != strconv.FormatUint(a.v.Visit, 10) {
				w.WriteHeader(http.StatusConflict)
				return
			}
		} else if tree && !a.v.inWorkspace() {
			node, e := strconv.Atoi(r.URL.Query().Get("node"))
			target = a.managerTarget(node)
			if e != nil || target == "" || r.URL.Query().Get("visit") != strconv.FormatUint(a.v.Visit, 10) {
				w.WriteHeader(409)
				return
			}
		}
		if a.v.Busy || a.v.Dialog != nil || a.v.Settings != 0 || !a.v.listing() || !tree && (a.v.Options == nil && a.v.Shelf < stationID || a.v.ReadOnly) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxClipboardBytes)
		reader, err := r.MultipartReader()
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var parts []pastePart
		var options *creationOptions
		for {
			p, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil || len(parts) >= 256 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			data, err := io.ReadAll(p)
			if err != nil {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			part := pastePart{data: data}
			if tree && p.FormName() != "options" {
				kind, name, ok := strings.Cut(p.FormName(), "/")
				part.name, err = url.PathUnescape(name)
				part.folder = kind == "d"
				if !ok || err != nil || kind != "f" && !part.folder || part.folder && len(data) != 0 || !validUploadPath(part.name) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				parts = append(parts, part)
				continue
			}
			switch p.FormName() {
			case "options":
				if len(data) > 32768 || json.Unmarshal(data, &options) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				continue
			case "text":
				part.name = ".txt"
			case "png":
				part.name = ".png"
				part.convert = pastedImage
			case "file":
				part.name = p.FileName()
			default:
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			parts = append(parts, part)
		}
		if tree {
			if len(parts) == 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if shelf != 0 {
				a.stageUpload(parts, func(paths []string) { a.receiveShelf(shelf, paths) })
			} else if target != "" {
				a.stageUpload(parts, func(paths []string) { a.portableDrop(paths, target, false) })
			} else {
				a.applyDraftOptions(options)
				a.uploadTree(parts)
			}
		} else if a.v.Shelf >= stationID {
			var items []capture
			for _, p := range parts {
				data := p.data
				if p.convert != nil {
					var e error
					data, e = p.convert(data)
					if e != nil {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
				}
				name := p.name
				if name == ".txt" || name == ".png" {
					name = "粘贴 " + time.Now().Format("2006-01-02 150405") + name
				}
				if !validLeaf(name) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				items = append(items, capture{Name: name, Kind: fileKind(name), Data: data})
			}
			a.deposit(nil, items)
		} else {
			a.applyDraftOptions(options)
			a.stagePaste(parts)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/plugin" {
		if a.v.Settings != 6 || a.v.Busy || a.v.Dialog != nil {
			w.WriteHeader(409)
			return
		}
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, plugins.MaxPackage))
		if e != nil || len(b) == 0 {
			w.WriteHeader(400)
			return
		}
		a.installPreviewModule("", b)
		w.WriteHeader(204)
		return
	}
	if r.URL.Path != "/api" {
		w.WriteHeader(404)
		return
	}
	var c struct {
		command
		Top       *int
		TabID     int
		HasSecret bool
		Options   *creationOptions
		Revision  uint64
		Visit     uint64
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&c) != nil {
		w.WriteHeader(400)
		return
	}
	if c.Top != nil && a.v.listing() && !a.v.Busy && a.v.Settings == 0 {
		a.nav.top = min(max(0, *c.Top), len(a.order))
	}
	if c.Options != nil && c.TabID != a.v.TabID {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if c.Options != nil && a.v.Options != nil && !a.v.Busy && a.v.Dialog == nil {
		a.activeTab().hasSecret = c.HasSecret
	}
	a.applyDraftOptions(c.Options)
	if c.Op == "revealItems" || c.Op == "openDefault" {
		a.portableItem(c.Op, c.Index, c.Visit, c.Revision)
	} else if c.Op == "trashLocal" {
		// A queued event from the previous folder cannot delete the new selection.
		if portableTrashEnabled() && !a.v.Busy && a.v.Dialog == nil {
			if c.Visit == a.v.Visit && c.Revision == a.revision {
				a.requestTrash()
			} else {
				a.status("文件已变动，请刷新后重试", true)
			}
		}
	} else if c.Op == "binOpen" && portableTrashEnabled() && !a.v.Busy && a.v.Dialog == nil {
		if err := openRecycleBin(); err != nil {
			a.status(err.Error(), true)
		}
	} else if c.Op == "dropSelectionShelf" {
		if c.Visit == a.v.Visit && a.selection[c.End] {
			a.sendSelectionTo(a.visibleShelfTarget(c.Index))
		}
	} else if c.Op == "managerDrop" {
		if target := a.managerTarget(c.Index); target != "" && c.Visit == a.v.Visit && a.b != nil && !a.v.Collection && c.End >= 0 && c.End < len(a.b.items) {
			var paths []string
			if a.selection[c.End] {
				for _, id := range a.order {
					if a.selection[id] {
						paths = append(paths, filepath.Join(a.b.file, a.b.items[id].name))
					}
				}
			} else {
				for _, row := range a.v.Rows {
					if row.ID == c.End {
						paths = append(paths, filepath.Join(a.b.file, a.b.items[c.End].name))
						break
					}
				}
			}
			a.portableDrop(paths, target, true)
		}
	} else if c.Op == "copyFiles" {
		a.copyPortable()
	} else if c.Op != "" {
		a.act(c.command)
	}
	if a.edit.exit {
		s.once.Do(func() { close(s.quit) })
		w.WriteHeader(205)
		return
	}
	a.syncTiles()
	if c.Revision == a.revision {
		w.WriteHeader(204)
		return
	}
	h.Set("Content-Type", "application/json")
	v := a.present()
	v.markSearchRows(true)
	_ = json.NewEncoder(w).Encode(struct {
		Config          preferences
		View            view
		Panes           paneView
		Revision, Frame uint64
	}{a.cfg, v, a.paneModel(), a.revision, a.frameID})
}
func desktop(a *app) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s := &localSession{host: ln.Addr().String(), secret: rand.Text(), app: a, last: time.Now(), quit: make(chan struct{})}
	server := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	u := "http://" + s.host + "/#" + s.secret
	fmt.Println("叠卷 · 本机会话", u)
	if os.Getenv("FOLDARC_NO_OPEN") == "" {
		if err = launch(u); err != nil {
			showError(err)
		}
	}
	defer server.Shutdown(context.Background())
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.quit:
			return nil
		case e := <-done:
			return e
		case <-ticker.C:
			s.mu.Lock()
			a.drain()

			idle := time.Since(s.last) > 4*time.Minute && !a.v.Busy
			s.mu.Unlock()
			if idle {
				return nil
			}
		}
	}
}

func hideHelper(cmd *exec.Cmd) {}

func (a *app) applyDraftOptions(opt *creationOptions) {
	if opt != nil && a.v.Options != nil && !a.v.ReadOnly && !a.v.Busy && a.v.Dialog == nil &&
		opt.Format >= 0 && opt.Format < len(createFormats) && opt.Level >= 0 && opt.Level <= 3 &&
		opt.StreamLevel >= 0 && opt.StreamLevel <= 2 && opt.Volume >= 0 && opt.Volume <= 6 &&
		opt.ZipStyle >= 0 && opt.ZipStyle <= 1 && opt.RarMode >= 0 && opt.RarMode <= 1 && len(opt.VolumeSize) <= 12 {
		d := a.activeTab().form
		if opt.Format != d.options.Format {
			d.changeFormat(opt.Format)
		}
		if opt.Destination != d.options.Destination {
			d.pinned = true
		}
		d.options = *opt
	}
}
