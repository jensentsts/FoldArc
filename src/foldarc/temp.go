package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A job keeps its original root while preferences can change in the UI.
// Do not change TEMP/TMP for system dialogs or other processes.
type tempRoot string
type rootKey struct{}

const workFolder = "FoldArc-Temp"
const workMarker = ".foldarc-workspace-v1"

func (r tempRoot) context(ctx context.Context) context.Context {
	if r == "" {
		return ctx
	}
	return context.WithValue(ctx, rootKey{}, r)
}
func jobRoot(ctx context.Context) tempRoot {
	r, _ := ctx.Value(rootKey{}).(tempRoot)
	return r
}

func managedFolder(path string) bool {
	if !strings.EqualFold(filepath.Base(path), workFolder) {
		return false
	}
	marker, err := os.Lstat(filepath.Join(path, workMarker))
	return err == nil && marker.Mode().IsRegular() && marker.Size() == 0
}
func ensureDir(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("临时目录必须为普通文件夹")
	}
	return nil
}

// Use an app-owned child, never clean the directory selected by the user.
func (r tempRoot) dir(kind string) (string, error) {
	if r == "" {
		return "", nil
	}
	if !filepath.IsAbs(string(r)) {
		return "", errors.New("请选择本地绝对路径")
	}
	base := filepath.Join(string(r), workFolder)
	if err := ensureDir(base); err != nil {
		return "", err
	}
	if !managedFolder(base) {
		entries, err := os.ReadDir(base)
		if err != nil {
			return "", err
		}
		if len(entries) != 0 && !managedFolder(base) {
			return "", errors.New("FoldArc-Temp 已有其他文件，请选择不同目录")
		}
		if len(entries) == 0 {
			f, err := os.OpenFile(filepath.Join(base, workMarker), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
			if err != nil && !managedFolder(base) {
				return "", err
			}
			if f != nil {
				if err = f.Close(); err != nil {
					return "", err
				}
			}
		}
	}
	if kind == "" {
		return base, nil
	}
	p := filepath.Join(base, kind)
	return p, ensureDir(p)
}

func (r tempRoot) cache(kind string) (string, error) {
	if r != "" {
		return r.dir(kind)
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "FoldArc", kind), nil
}

func (r tempRoot) newDir(kind, pattern string) (string, error) {
	base, err := r.dir(kind)
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(base, pattern)
}
func (r tempRoot) newFile(kind, pattern string) (*os.File, error) {
	base, err := r.dir(kind)
	if err != nil {
		return nil, err
	}
	return os.CreateTemp(base, pattern)
}

func (a *app) changeTempRoot(path string) {
	if path != "" {
		if !filepath.IsAbs(path) {
			a.preferenceError("请选择本地绝对路径")
			return
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			a.preferenceError("临时目录不可用  " + err.Error())
			return
		}
		path = filepath.Clean(resolved)
		if managedFolder(path) {
			path = filepath.Dir(path)
		}
		for p := path; ; p = filepath.Dir(p) {
			if managedFolder(p) {
				a.preferenceError("请选择临时目录之外的位置")
				return
			}
			if filepath.Dir(p) == p {
				break
			}
		}
		f, err := tempRoot(path).newFile("", ".write-test-*")
		if err == nil {
			err = errors.Join(f.Close(), os.Remove(f.Name()))
		}
		if err != nil {
			a.preferenceError("临时目录不可用  " + err.Error())
			return
		}
	}
	p := a.cfg
	p.TempRoot = tempRoot(path)
	p.preservePlugins()
	if err := savePreferences(p); err != nil {
		a.preferenceError("设置未保存 · " + err.Error())
		return
	}
	a.cfg = p
	a.resetTempView()
	if a.v.listing() {
		a.treeRows()
	}
	a.status("已保存 · 旧目录中的文件保留在原位", false)
}

func (r tempRoot) cleanAlbums(file string, all bool) error {
	if r == "" {
		if file == "" {
			return cleanAlbums("", all)
		}
		return errors.Join(cleanAlbums(file, all), cleanAlbums("", all))
	}
	base, err := r.dir("albums")
	if err != nil {
		return err
	}
	var before time.Time
	if !all {
		before = time.Now().Add(-24 * time.Hour)
	}
	return expireCompleted(base, "gallery-", before)
}
func (r tempRoot) clean(file string) error {
	base, err := r.cache("transfers")
	if err != nil {
		return err
	}
	return errors.Join(r.cleanAlbums(file, true), expireCompleted(base, "transfer-", time.Time{}))
}

type cacheReport struct{ Albums, Transfers, Edits, Other, Summary string }

func (r tempRoot) inspectCache(file string) cacheReport {
	var albums, transfers, edits, other int64
	visit := func(base string, amount *int64, prefix string) {
		if base == "" {
			return
		}
		_ = filepath.WalkDir(base, func(path string, d os.DirEntry, e error) error {
			if e != nil || d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				if filepath.Dir(path) == base && prefix != "" && !strings.HasPrefix(d.Name(), prefix) {
					return filepath.SkipDir
				}
				return nil
			}
			if st, e := d.Info(); e == nil && st.Mode().IsRegular() {
				*amount += st.Size()
			}
			return nil
		})
	}
	if r == "" {
		album, _ := cacheBase("")
		visit(album, &albums, "gallery-")
		if file != "" {
			album, _ = cacheBase(file)
			visit(album, &albums, "gallery-")
		}
		editDir, _ := r.cache("edits")
		visit(editDir, &edits, "")
		dir, _ := r.cache("transfers")
		visit(dir, &transfers, "transfer-")
	} else {
		base := filepath.Join(string(r), workFolder)
		if managedFolder(base) {
			dirs, _ := os.ReadDir(base)
			for _, d := range dirs {
				if !d.IsDir() || d.Type()&os.ModeSymlink != 0 {
					continue
				}
				path := filepath.Join(base, d.Name())
				switch d.Name() {
				case "albums":
					visit(path, &albums, "gallery-")
				case "transfers":
					visit(path, &transfers, "transfer-")
				case "edits":
					visit(path, &edits, "")
				case "station-v1":
				default:
					visit(path, &other, "")
				}
			}
		}
	}
	label := "外部相册 " + size(albums) + "  ·  拖出副本 " + size(transfers)
	if r != "" {
		label += "  ·  其他工作文件 " + size(other)
	}
	return cacheReport{size(albums), size(transfers), size(edits), size(other), label}
}

// A settings panel is rebuilt on navigation. Keep acknowledgements on
// that instance so they cannot follow the user to a different page.
func (a *app) cleanupComplete() {
	if (a.v.Settings == 4 || a.v.Settings == 6) && a.v.Plugins != nil {
		a.v.Plugins.Cleaned = true
		a.status("就绪", false)
		return
	}
	a.status("清理完成", false)
}

// Session edits and unmarked directories are deliberately excluded.
func (a *app) cleanCache(which string) {
	root := a.cfg.TempRoot
	filename := ""
	if a.b != nil && !a.b.local {
		filename = a.b.outputFile()
	}
	title := "清理已完成的缓存？"
	if which == "albums" {
		title = "清理外部相册？"
	} else if which == "transfers" {
		title = "清理拖出副本？"
	}
	a.ask(decision{settingsTab: a.v.Settings, Title: title, Detail: "请先完成粘贴、拖放或外部看图。清理后无法撤销。", Note: "编辑副本、插件数据和原文件都会保留。", Primary: "清理"}, func(_ int, _ string) {
		a.run("正在清理…", func(ctx context.Context, _ progress) (func(), error) {
			var err error
			switch which {
			case "albums":
				err = root.cleanAlbums(filename, true)
			case "transfers":
				var dir string
				dir, err = root.cache("transfers")
				if err == nil {
					err = expireCompleted(dir, "transfer-", time.Time{})
				}
			default:
				err = root.clean(filename)
			}
			if err != nil {
				return nil, err
			}
			return func() { a.pluginPanel(); a.cleanupComplete() }, nil
		})
	})
}
