package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The editable output belongs to the draft. Its directory is independent
// of the virtual folder being viewed and the folder used to add more files.
func (a *app) suggestDestination() {
	d := a.sources.draft
	if d.pinned || d.options.Destination != d.suggested {
		return
	}
	defaultName := a.translate("新建压缩包")
	dir, base := a.disk.last, defaultName
	if prev := a.sources.previous.b; prev != nil && prev.local {
		dir = prev.file
	}
	for i, f := range a.files {
		if _, temp := a.pasted[f]; temp {
			continue
		}
		dir = filepath.Dir(f)
		base = filepath.Base(dir)
		if len(a.files) == 1 {
			base = filepath.Base(f)
			if !a.b.items[i].dir {
				if stem := strings.TrimSuffix(base, filepath.Ext(base)); stem != "" {
					base = stem
				}
			}
		}
		break
	}
	if a.temporaryInput(dir) {
		dir, _ = os.UserHomeDir()
		if len(a.files) > 1 {
			base = defaultName
		}
	}
	if !validLeaf(base) {
		base = defaultName
	}
	if dir != "" && describeLocation(dir).filesystem() && !filepath.IsAbs(dir) {
		dir, _ = filepath.Abs(dir)
	}
	if !describeLocation(dir).acceptsFiles() {
		dir, _ = os.UserHomeDir()
	}
	suffix := "." + createFormats[d.options.Format]
	d.suggested = unusedWithSuffix(filepath.Join(dir, base+suffix), suffix)
	d.options.Destination = d.suggested
}

func withExtension(path, ext string) string {
	if !strings.HasSuffix(strings.ToLower(path), "."+ext) {
		return path + "." + ext
	}
	return path
}

func (d *sourceDraft) changeFormat(id int) {
	opt := &d.options
	if id == opt.Format {
		return
	}
	old := "." + createFormats[opt.Format]
	opt.Format = id
	automatic := !d.pinned && opt.Destination == d.suggested
	suffix := "." + createFormats[id]
	d.suggested = strings.TrimSuffix(d.suggested, old) + suffix
	if automatic {
		d.suggested = unusedWithSuffix(d.suggested, suffix)
		opt.Destination = d.suggested
	} else if strings.HasSuffix(strings.ToLower(opt.Destination), old) {
		opt.Destination = opt.Destination[:len(opt.Destination)-len(old)] + suffix
	}
}

func (d *sourceDraft) output(ext string) (string, error) {
	path := strings.TrimSpace(d.options.Destination)
	if !filepath.IsAbs(path) {
		return "", errors.New("请输入完整保存路径，或点击右侧文件夹选择位置")
	}
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		path = filepath.Join(path, filepath.Base(d.suggested))
	} else if os.IsPathSeparator(path[len(path)-1]) || !validLeaf(filepath.Base(path)) {
		return "", errors.New("请检查压缩包文件名")
	}
	path = withExtension(filepath.Clean(path), ext)
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || !fi.IsDir() {
		return "", errors.New("保存目录不存在，请重新选择")
	}
	return path, nil
}

func (a *app) chooseOutput() bool {
	d := a.activeTab().form
	ext := createFormats[d.options.Format]
	hint, err := d.output(ext)
	if err != nil {
		hint = d.suggested
	}
	if files := a.pick("save", hint); len(files) > 0 {
		d.pinned = true
		d.options.Destination = withExtension(files[0], ext)
		return true
	}
	return false
}
