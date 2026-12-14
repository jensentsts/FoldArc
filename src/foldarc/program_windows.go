//go:build !portable

package main

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Executables are never passed through the document viewer or Open With.
func archiveProgram(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return (ext == ".exe" || ext == ".msi") && validProgramName(name)
}

func validProgramName(name string) bool {
	return validLeaf(path.Base(name)) && !strings.ContainsAny(name, "\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069")
}

// The native shell owns local application launches, including any prompts.
// Archive members must go through confirmProgram and extraction first.
func localProgram(name string) bool {
	return filepath.Base(name) == name && (archiveProgram(name) ||
		strings.EqualFold(filepath.Ext(name), ".lnk") && validProgramName(name))
}

func (a *app) launchProgram(target string, expectedSize int64) {
	info, err := os.Lstat(target)
	if err != nil || !filepath.IsAbs(target) || !info.Mode().IsRegular() || info.Size() != expectedSize || !localProgram(filepath.Base(target)) {
		a.status("程序文件不可用", true)
		return
	}
	if a.edit.launch != nil {
		err = a.edit.launch(target)
	} else {
		err = windows.ShellExecute(windows.Handle(owner), wide("open"), wide(target), nil, wide(filepath.Dir(target)), windows.SW_SHOWNORMAL)
	}
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	a.status("已请求系统打开  "+target, false)
}

func inheritZone(archive, program string) error {
	f, err := os.Open(archive + ":Zone.Identifier")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return err
	}
	if len(data) > 65536 {
		return errors.New("文件来源信息异常")
	}
	return os.WriteFile(program+":Zone.Identifier", data, 0600)
}

func (a *app) confirmProgram(id int) {
	b := a.b
	if b == nil || b.local || !a.v.HasArchive || id < 0 || id >= b.tree.raw {
		return
	}
	e := b.items[id]
	if e.dir || !archiveProgram(e.name) {
		return
	}
	rel, err := safeName(e.name)
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	out := unused(filepath.Join(filepath.Dir(b.outputFile()), stem(b.file)))
	runOut := out
	if a.cfg.TempRoot != "" {
		runOut = unused(filepath.Join(string(a.cfg.TempRoot), workFolder, "programs", stem(b.file)))
	}

	a.selectEntries(command{Op: "select", Index: id})
	locations := shorten(out, 86)
	if runOut != out {
		locations = "仅解压  " + locations + "\n解压并运行  " + shorten(runOut, 86)
	}
	a.ask(decision{Title: "运行压缩包内的程序？", Detail: shorten(e.name, 85) + "  ·  " + size(b.total) + "\n" + locations, Note: "将完整解压到新目录并保留依赖。请仅运行来源可信的程序。", Primary: "仅解压", Secondary: "解压并运行"}, func(choice int, _ string) {
		if b != a.b {
			return
		}
		a.run("正在解压…", func(ctx context.Context, notify progress) (func(), error) {
			if choice == 2 && jobRoot(ctx) != "" {
				if _, err := jobRoot(ctx).dir("programs"); err != nil {
					return nil, err
				}
				out = runOut
			}
			target := filepath.Join(out, rel)
			if err := b.unchanged(); err != nil {
				return nil, err
			}
			if err := b.unpack(ctx, out, nil, false, notify); err != nil {
				return nil, err
			}
			if err := inheritZone(b.outputFile(), target); err != nil {
				return nil, err
			}
			if choice == 2 && out == runOut && jobRoot(ctx) != "" {
				if err := b.protectTemp(ctx, out); err != nil {
					return nil, err
				}
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return func() {
				a.v.Result = out
				a.status("已解压  "+out, false)
				if choice != 2 || a.closing {
					return
				}
				a.launchProgram(target, e.size)
			}, nil
		})
	})
}
