//go:build !windows || portable

package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

// ShowItems takes a GVariant array, not a shell command line. Escape the
// apostrophe explicitly even if the URL encoder leaves it unescaped.
func revealPortable(platform, file string, run func(string, ...string) error) error {
	if !path.IsAbs(file) || strings.HasPrefix(file, "//") || !utf8.ValidString(file) || strings.ContainsRune(file, 0) {
		return os.ErrInvalid
	}
	if platform == "darwin" {
		return run("/usr/bin/open", "-R", file)
	}
	uri := (&url.URL{Scheme: "file", Path: file}).String()
	arg := "['" + strings.ReplaceAll(uri, "'", "%27") + "']"
	if run("gdbus", "call", "--session", "--dest", "org.freedesktop.FileManager1", "--object-path", "/org/freedesktop/FileManager1", "--method", "org.freedesktop.FileManager1.ShowItems", arg, "''") == nil {
		return nil
	}
	parent := path.Dir(file)
	if run("gio", "open", parent) == nil {
		return nil
	}
	return run("xdg-open", parent)
}

func runPortableManager(name string, args ...string) error {
	return runManagerContext(context.Background(), name, args...)
}

func runManagerContext(ctx context.Context, name string, args ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if name == "xdg-open" {
		// Some desktops keep the opener attached for the viewer's entire lifetime.
		cmd := exec.Command(name, args...)
		if err := cmd.Start(); err != nil {
			return err
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
			return nil
		}
	}
	// LaunchServices can take several seconds to start Finder after login.
	// Still wait for open's exit status so a failed reveal is reported.
	timeout := 2 * time.Second
	if name == "/usr/bin/open" {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := exec.CommandContext(ctx, name, args...).Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func openManagerPath(ctx context.Context, file string) error {
	if runtime.GOOS == "darwin" {
		return runManagerContext(ctx, "/usr/bin/open", file)
	}
	if err := runManagerContext(ctx, "gio", "open", file); err == nil {
		return nil
	}
	return runManagerContext(ctx, "xdg-open", file)
}

// Only resolve the server-side selection. Never take a launch path from JS.
func (a *app) portableItem(op string, id int, visit, revision uint64) {
	b := a.b
	if a.v.Busy || a.v.Dialog != nil || a.v.Settings != 0 || a.v.Screen != "list" || b == nil || !b.local || a.v.Collection || a.v.Shelf != 0 {
		return
	}
	if visit != a.v.Visit || revision != a.revision || id < 0 || id >= len(b.items) || len(a.selection) != 1 || !a.selection[id] {
		a.status("文件已变动，请刷新后重试", true)
		return
	}
	item := b.items[id]
	file := a.checkedLocal(item.name)
	if file == "" {
		return
	}
	info, err := os.Lstat(file)
	if err == nil && (!filepath.IsAbs(file) || info.IsDir() != item.dir) {
		err = os.ErrInvalid
	}
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	open, choose := a.edit.launch, a.edit.choose
	a.run("正在打开", func(ctx context.Context, _ progress) (func(), error) {
		var result error
		switch {
		case op == "revealItems":
			result = revealPortable(runtime.GOOS, file, func(name string, args ...string) error { return runManagerContext(ctx, name, args...) })
		case item.dir && !strings.EqualFold(filepath.Ext(file), ".app"):
			result = openManagerPath(ctx, file)
		case info.Mode().IsRegular() && info.Mode().Perm()&0111 == 0 && canChooseEditor(item.name) && !nestedArchive(item.name):
			if open == nil && runtime.GOOS != "windows" {
				open = func(file string) error {
					ext := strings.ToLower(filepath.Ext(file))
					if ext == "" || applicationFor(ext, "").Name == "" {
						return errNoAssociation
					}
					return openManagerPath(ctx, file)
				}
			}
			result = openAssociated(file, false, open, choose)
		default:
			result = os.ErrPermission
		}
		return func() {
			if result != nil {
				a.status(result.Error(), !errors.Is(result, errOpenCanceled))
			} else {
				a.status("就绪", false)
			}
		}, nil
	})
}
