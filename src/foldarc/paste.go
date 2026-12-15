package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxClipboardBytes = 96 << 20
const maxClipboardPixels = 24 << 20

var errClipboardImage = errors.New("剪贴板图片无效或尺寸过大")

type pastePart struct {
	created, folder bool
	name            string
	data            []byte
	convert         func([]byte) ([]byte, error)
}

// Only remove the exact snapshots we created, never a pasted file path,
// a replacement file, or a directory containing other files.
type pasteFiles map[string]os.FileInfo

func (p pasteFiles) remove(file string) {
	if old, ok := p[file]; ok {
		if now, err := os.Lstat(file); err == nil && os.SameFile(old, now) {
			if os.Remove(file) != nil {
				return
			}
		}
		delete(p, file)
		_ = os.Remove(filepath.Dir(file))
	}
}
func (p pasteFiles) clear() {
	for file := range p {
		p.remove(file)
	}
}

func pastedImage(data []byte) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxClipboardPixels/cfg.Height {
		return nil, errClipboardImage
	}
	if _, err = png.Decode(bytes.NewReader(data)); err != nil {
		return nil, errClipboardImage
	}
	return data, nil
}

// Write one paste as a batch, without exposing incomplete inputs to the
// compression worker. Cancellation and failures leave the previous list intact.
func (a *app) stagePaste(parts []pastePart) {
	a.stageParts(parts, "正在粘贴…")
}

func (a *app) stageParts(parts []pastePart, title string) {
	if a.v.Options == nil || a.v.ReadOnly || a.v.Dialog != nil || a.v.Busy {
		return
	}
	if len(parts) == 0 {
		a.status("剪贴板中没有可添加的内容", true)
		return
	}
	names := map[string]bool{}
	for _, p := range a.files {
		names[strings.ToLower(filepath.Base(p))] = true
	}
	a.run(title, func(ctx context.Context, _ progress) (func(), error) {
		dir, err := jobRoot(ctx).newDir("clipboard", "foldarc-paste-*")
		if err != nil {
			return nil, err
		}
		owned := pasteFiles{}
		keep := false
		defer func() {
			if !keep {
				owned.clear()
				_ = os.Remove(dir)
			}
		}()
		var paths []string
		stamp := time.Now().Format("20060102-150405")
		for _, part := range parts {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			data := part.data
			if part.created && !part.folder {
				data, err = newFileContents(part.name)
				if err != nil {
					return nil, err
				}
			}
			if part.convert != nil {
				data, err = part.convert(data)
				if err != nil {
					return nil, err
				}
			}
			base := part.name
			switch {
			case !part.created && base == ".txt":
				base = "剪贴板文本-" + stamp + ".txt"
			case !part.created && base == ".png":
				base = "剪贴板图片-" + stamp + ".png"
			}
			if !validLeaf(base) {
				return nil, errors.New("剪贴板文件名无效")
			}
			name, ext := base, filepath.Ext(base)
			for i := 2; names[strings.ToLower(name)]; i++ {
				name = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(base, ext), i, ext)
			}
			names[strings.ToLower(name)] = true
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			p := filepath.Join(dir, name)
			if part.folder {
				if err := os.Mkdir(p, 0700); err != nil {
					return nil, err
				}
				info, err := os.Lstat(p)
				if err != nil {
					_ = os.Remove(p)
					return nil, err
				}
				owned[p] = info
				paths = append(paths, p)
				continue
			}
			f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return nil, err
			}
			info, e := f.Stat()
			if e == nil {
				_, e = f.Write(data)
			}
			if err := errors.Join(e, f.Close()); err != nil {
				_ = os.Remove(p)
				return nil, err
			}
			owned[p] = info
			paths = append(paths, p)
		}
		keep = true
		return func() {
			if a.closing || a.v.Options == nil || a.v.ReadOnly {
				owned.clear()
				return
			}
			if a.v.HasArchive {
				d := a.activeTab().form
				if d.pastes == nil {
					d.pastes = pasteFiles{}
				}
				for p, info := range owned {
					d.pastes[p] = info
				}
				a.addToBook(paths)
				return
			}
			if a.pasted == nil {
				a.pasted = pasteFiles{}
			}
			for p, info := range owned {
				a.pasted[p] = info
			}
			a.page = (len(a.files) + len(paths) - 1) / pageSize
			a.stage(paths)
		}, nil
	})
}
