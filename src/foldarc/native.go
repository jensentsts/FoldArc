//go:build !windows || portable

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Only the bundled widgets executable receives this private stream. The app
// owns all paths, selection, archive operations and cancellation as on Windows.
func desktop(a *app) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	proc := exec.Command(filepath.Join(filepath.Dir(exe), "foldarc-desktop"))
	proc.Stderr = os.Stderr
	in, err := proc.StdoutPipe()
	if err != nil {
		return err
	}
	out, err := proc.StdinPipe()
	if err != nil {
		return err
	}
	if err = proc.Start(); err != nil {
		return err
	}
	err = a.widgetSession(in, out)
	out.Close()
	return errors.Join(err, proc.Wait())
}

type widgetAction struct {
	Op, Value, Password string
	ID                  int
	Multi, Range        bool
}

func (a *app) widgetSession(in io.Reader, out io.Writer) error {
	dec, enc := json.NewDecoder(in), json.NewEncoder(out)
	for {
		var req widgetAction
		if err := dec.Decode(&req); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		a.drain()
		a.pluginTick()
		a.widgetAction(req)
		if err := enc.Encode(a.widgetFrame()); err != nil {
			return err
		}
	}
}
func (a *app) widgetAction(q widgetAction) {
	c := command{Op: q.Op, Text: q.Value, Index: q.ID, Password: q.Password}
	if q.Multi {
		c.Mode = "toggle"
	}
	if q.Range {
		c.Mode = "range"
	}
	if q.Op == "state" || q.Op == "quit" {
		return
	}
	if a.v.Busy || a.v.Dialog != nil && q.Op != "answer" {
		if q.Op == "cancel" {
			a.act(c)
		}
		return
	}
	switch q.Op {
	case "answer":
		if a.v.Dialog == nil {
			return
		}
		c.Request = a.v.Dialog.ID
	case "manager":
		if a.v.Screen == "home" {
			a.managerStart()
			return
		}
	case "refresh":
		c.Op = "refreshDir"
	case "back", "forward":
		c.Op += "Dir"
	case "compress":
		c.Op = "packSelection"
	case "page":
		c.Index -= a.page
	case "open":
		if !filepath.IsAbs(q.Value) {
			return
		}
		if st, err := os.Stat(q.Value); err == nil && st.IsDir() {
			a.explore(q.Value, "", "dir")
		} else {
			a.drop([]string{q.Value})
		}
		return
	case "paneFolder":
		a.openFolderTab(q.Value)
		return
	case "paneRoot":
		a.openFolderTab(systemRoot().address)
		return
	case "revealItems", "openDefault":
		if a.b != nil && q.ID >= 0 && q.ID < len(a.b.items) && filepath.Join(a.b.file, a.b.items[q.ID].name) == q.Value {
			a.portableItem(q.Op, q.ID, a.v.Visit, a.revision)
		}
		return
	case "select":
		if a.v.Collection {
			c.Op = "pickLocation"
		}
	case "enter":
		if a.v.Collection {
			if q.ID >= 0 && q.ID < len(a.v.Locations) {
				a.jump(a.v.Locations[q.ID].Name)
			}
			return
		}
	case "add":
		if filepath.IsAbs(q.Value) {
			a.stage([]string{q.Value})
		}
		return
	case "save":
		if a.sources != nil && a.v.Options != nil && filepath.IsAbs(q.Value) {
			a.sources.draft.options.Destination = q.Value
			a.v.Options.Destination = q.Value
			c.Format = formatOf(q.Value)
			c.Mode = "normal"
		}
	case "extract":
		if !filepath.IsAbs(q.Value) {
			return
		}
		c.destination = q.Value
	case "pref":
		if q.Value != "reveal" && q.Value != "revealPack" && q.Value != "revealInApp" {
			return
		}
	case "address", "up", "home", "new", "search", "sort", "all", "none", "invert", "test", "smart", "lock", "paneNew", "paneClose", "paneSelect", "paneSplit", "paneMove", "paneDock", "paneResize", "panePick", "paneOpen", "paneActivate", "paneUp", "paneNext", "panePrev", "previewPage", "cancel", "dismissError":
	default:
		return
	}
	a.act(c)
}

func (a *app) widgetFrame() map[string]any {
	v := a.present()
	rows := []map[string]any{}
	if v.Collection {
		for i, x := range v.Locations {
			rows = append(rows, map[string]any{"id": i, "name": x.Title, "path": x.Name, "icon": "drive", "size": x.Info, "selected": x.Picked})
		}
	} else if a.b != nil {
		for _, x := range v.Rows {
			m := map[string]any{"id": x.ID, "name": x.Name, "size": x.Size, "type": x.Type, "date": x.Date, "selected": a.selection[x.ID], "icon": x.Icon}
			if x.ID >= 0 && x.ID < len(a.b.items) && a.b.items[x.ID].dir {
				m["icon"] = "folder"
			}
			if a.managerVisible() && !v.Collection && v.Shelf == 0 {
				m["path"] = filepath.Join(a.b.file, x.Name)
			}
			rows = append(rows, m)
		}
	}
	panes := a.paneModel()
	type tab struct {
		paneItem
		Path string
	}
	tabs := []tab{}
	for i, x := range panes.Items {
		p := a.tabLocation(a.panes.tabs[i])
		if !filepath.IsAbs(p) {
			p = ""
		}
		tabs = append(tabs, tab{x, p})
	}
	var text strings.Builder
	text.WriteString(v.Preview.Plain)
	for _, line := range v.Preview.Lines {
		text.WriteString(strings.TrimSpace(line.Text+"  "+line.Right+"  "+line.Third) + "\n")
	}
	state := map[string]any{
		"home": v.Screen == "home", "title": v.Title, "address": v.Address, "query": v.Query, "summary": v.Summary, "status": v.Status,
		"busy": v.Busy || v.Opening, "progress": v.Progress, "hasDirty": v.HasUnsaved, "dialog": v.Dialog, "rows": rows, "selected": v.Selected, "page": a.page, "pages": v.Pages,
		"localFolder": a.managerVisible() && !v.Collection, "archive": v.HasArchive, "draft": v.Draft, "locationGrid": v.Collection,
		"previewTitle": v.Preview.Title, "previewInfo": v.Preview.Info, "text": text.String(), "panes": struct {
			paneView
			Items []tab
		}{panes, tabs},
		"prefs": map[string]bool{"reveal": a.cfg.Reveal, "revealPack": a.cfg.RevealPack, "revealInApp": a.cfg.RevealInApp},
	}
	if v.Failed {
		state["error"] = v.Status
	}
	if d := a.peek.data; d != nil && d.frame != nil {
		var b bytes.Buffer
		if d.frame.png(&b) == nil {
			state["image"] = b.Bytes()
		}
	}
	return state
}
