package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func shellName(files []string, ext string) string {
	dir := filepath.Dir(files[0])
	name := filepath.Base(dir)
	if len(files) == 1 {
		name = filepath.Base(files[0])
		if info, e := os.Stat(files[0]); e == nil && !info.IsDir() {
			if base := strings.TrimSuffix(name, filepath.Ext(name)); base != "" {
				name = base
			}
		}
	}
	if !validLeaf(name) {
		name = "FoldArc"
	}
	return unused(filepath.Join(dir, name+"."+ext))
}

// Both Shell shortcuts and list menus write beside their sources.
// Only the standalone Shell command owns the lifetime of the process.
func packBeside(ctx context.Context, op string, files []string, fn progress) ([]string, error) {
	if len(files) == 0 {
		return nil, errors.New("请选择文件或文件夹")
	}
	var outputs []string
	if op == "separate" {
		// Resolve all targets before creating files so no output can become
		// part of a subsequent source directory.
		for _, file := range files {
			if filepath.Dir(file) != filepath.Dir(files[0]) {
				return nil, errors.New("请选择同一目录中的文件")
			}
		}
		for i, file := range files {
			out := shellName([]string{file}, "zip")
			if err := pack(ctx, []string{file}, out, "normal", func(n, total int64, name string) {
				fn(int64(i)*1000+1000*n/max(1, total), int64(len(files))*1000, name)
			}); err != nil {
				return nil, err
			}
			outputs = append(outputs, out)
		}
	} else {
		out := shellName(files, op)
		if err := pack(ctx, files, out, "normal", fn); err != nil {
			return nil, err
		}
		outputs = append(outputs, out)
	}
	return outputs, nil
}

// Keep the requested operation with this input across password retries.
// Cancelling the password dialog must not act on the next archive opened.
func (a *app) shellAction(op string, files []string) {
	if len(files) == 0 {
		return
	}
	switch op {
	case "create":
		a.stage(files)
	case "open", "quick", "smart", "test", "mount":
		if op == "open" && allArchives(files) {
			a.openMany(files, "")
			return
		}
		if len(files) != 1 || !archivePath(files[0]) {
			a.status("请选择一个压缩包", true)
			return
		}
		a.openInput(&archiveInput{file: files[0], member: -1, action: op}, "")
	case "zip", "7z", "separate":
		a.stage(files)
		a.run("正在压缩…", func(ctx context.Context, fn progress) (func(), error) {
			outputs, err := packBeside(ctx, op, files, fn)
			if err != nil {
				return nil, err
			}
			// A shell invocation owns a separate process. Only close it after
			// every requested output has been finalized successfully.
			return func() {
				out := outputs[len(outputs)-1]
				a.v.Result = out
				a.status("已创建  "+out, false)
				a.packedOutputs(outputs)
				a.edit.exit = !a.v.Failed
			}, nil
		})
		// Short jobs never need a window. Hand slower jobs to the usual UI
		// loop with the same progress channel and cancellation context.
		timer := time.NewTimer(300 * time.Millisecond)
		defer timer.Stop()
		for a.v.Busy {
			select {
			case update := <-a.update:
				update()
				a.revision++
			case <-timer.C:
				return
			}
		}
	default:
		a.status("未知命令", true)
	}
}

type shellScope uint8

const (
	shellClassic shellScope = 1 << iota
	shellModern
	shellPreview
	shellBoth = shellClassic | shellModern
)

func (a *app) setupShell(disable bool, scope shellScope) {
	title := "正在更新右键菜单…"
	if scope == shellPreview {
		title = "正在更新 ZIP 预览…"
	}
	a.run(title, func(ctx context.Context, _ progress) (func(), error) {
		// The desktop refreshes the affected rows after the job. The CLI's
		// result string has no context outside the row that produced it.
		_, err := registerShell(ctx, disable, scope)
		return func() { a.status("就绪", false) }, err
	})
}

func (a *app) quickPack(op string, paths []string) {
	if len(paths) == 0 || len(paths) != len(a.selection) {
		return
	}
	method := "zip"
	if op == "packEach" {
		method = "separate"
	} else {
		paths = a.compressionInputs(paths)
		if op == "packSeven" {
			method = "7z"
		}
	}
	dir := filepath.Dir(paths[0])
	a.run("正在压缩…", func(ctx context.Context, fn progress) (func(), error) {
		outputs, err := packBeside(ctx, method, paths, fn)
		return func() {
			a.exploreThen(dir, "", "refresh", func() {
				if err != nil {
					a.status(err.Error(), true)
				} else {
					a.focusPaths(outputs)
					a.status("已创建  "+outputs[len(outputs)-1], false)
					a.quickOutputs, a.quickVisit = outputs, a.v.Visit
					a.packedOutputs(outputs)
				}
			})
		}, nil
	})
}
