package main

import (
	"context"
	"errors"
	"time"
)

type pluginRuntime struct {
	next, maintenance     time.Time
	sequence              uintptr
	primed, busy, refresh bool
	generation            uint64
	cancel                context.CancelFunc
	notice                string
}

func (a *app) resetPlugins() {
	p := &a.plugins
	if p.cancel != nil {
		p.cancel()
	}
	*p = pluginRuntime{generation: p.generation + 1}
}

var errSkipClip = errors.New("已跳过标记为私密的内容")
var errClipBusy = errors.New("剪切板暂时不可用")

// Only the UI thread owns runtime state. No clipboard calls at all before
// consent. Establish a baseline on startup, never import a pre-existing item.
// Panic boundaries must execute on the same goroutine as the provider.
// A fault never overwrites persisted permissions and disables only its slot.
func (a *app) pausePlugin(id int) {
	a.resetPlugins()
	a.cfg.faulted |= 1 << id
	a.pluginMessage(a.cfg.provider(id).Name+" · "+errPluginFault.Error(), true)
	if a.v.listing() && a.v.Shelf != id {
		a.treeRows()
	}
	if a.v.Settings == 6 {
		a.pluginPanel()
	}
}

// Cleanup is automatic. Require both the live session and the stored
// plugin to allow it, with the same retention policy and location.
func (p preferences) mayPrune(id int) bool {
	if !p.enabled(id) {
		return false
	}
	if id >= len(shelves) {
		u := p.extra.slots[id-len(shelves)]
		return u.current(id - len(shelves))
	}
	saved, ok := storedProviderSettings()
	return ok && saved.enabled(id) && saved.plugin(id) == p.plugin(id) &&
		(id == clipID || saved.TempRoot == p.TempRoot && p.stationFallback == "")
}

func (a *app) pluginTick() {
	defer func() {
		if recover() != nil {
			a.pausePlugin(clipID)
		}
	}()
	if !a.cfg.hasShelves() || a.closing || a.edit.exit {
		return
	}
	p := &a.plugins
	now := time.Now()
	if p.busy || now.Before(p.next) {
		return
	}
	p.next = now.Add(220 * time.Millisecond)
	if p.refresh && !a.v.Busy && a.v.Dialog == nil && a.v.Settings == 0 {
		p.refresh = false
		if a.v.ShelfTop && a.v.Shelf == clipID {
			if a.query == "" && len(a.selection) == 0 && a.nav.offset == 0 && a.nav.top == 0 {
				a.fileManager("refreshDir")
			} else {
				a.status("有新的剪切板记录 · 刷新查看", false)
			}
		}
	}
	var seq uintptr
	if a.cfg.permitsShelf(clipID, "history.read") {
		seq = a.device.Sequence()
		if !p.primed {
			p.sequence = seq
			p.primed = true
		}
	}
	changed := seq != 0 && seq != p.sequence
	clean := !now.Before(p.maintenance)
	if !changed && !clean {
		return
	}
	device := a.device
	cfg, gen, keep := a.cfg, p.generation, a.protectedPaths(true)
	if clean {
		p.maintenance = now.Add(time.Hour)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.busy = true
	p.cancel = cancel
	go func() {
		defer cancel()
		provider := clipID
		defer func() {
			if recover() != nil {
				select {
				case a.update <- func() {
					if a.plugins.generation == gen {
						a.pausePlugin(provider)
					}
				}:
				case <-ctx.Done():
				}
			}
		}()
		var err error
		saved := false
		// Recheck consent before every automatic read. Another FoldArc window
		// may have disabled the plugin while this window was minimized.
		var stopped *pluginPrefs
		if changed {
			clip, _, ok := storedPlugins()
			if !ok || clip.State != activated {
				changed = false
				stopped = &clip
			} else {
				cfg.Clip = clip
			}
		}
		if changed && ctx.Err() == nil && cfg.permitsShelf(clipID, "history.read") {
			_, items, e := device.Capture(true, cfg.Clip.Objects)
			if e == nil && ctx.Err() == nil {
				s, x := cfg.store(clipID)
				if x == nil {
					_, x = s.insert(ctx, items, keep)
				}
				saved = x == nil
				e = x
			}
			err = e
		}
		if clean {
			for id := 1; id < cfg.providerCount(); id++ {
				provider = id
				if ctx.Err() != nil || !cfg.mayPrune(id) {
					continue
				}
				s, e := cfg.store(id)
				if e == nil {
					e = s.prune(keep, nil, false)
				}
				if err == nil {
					err = e
				}
			}
		}
		select {
		case a.update <- func() {
			if p.generation != gen {
				return
			}
			p.busy = false
			p.cancel = nil
			if stopped != nil {
				a.cfg.Clip = *stopped
				if a.v.listing() {
					a.treeRows()
				}
			}
			if !errors.Is(err, errClipBusy) {
				p.sequence = seq
			}
			if err != nil && !errors.Is(err, errSkipClip) {
				p.notice = err.Error()
				if a.v.ShelfTop && !a.v.Busy {
					a.status(p.notice, true)
				}
			} else if saved {
				p.notice = ""
			}
			if saved {
				p.refresh = true
			}
			if a.v.Settings == 6 && (a.pluginDetail == clipID || a.pluginDetail == stationID) {
				a.pluginPanel()
			}
		}:
		case <-ctx.Done():
		}
	}()
}

func (a *app) resetTempView() {
	a.resetPlugins()
	if a.v.Settings == 4 || a.v.Settings == 6 {
		a.pluginPanel()
	}
}
