//go:build !windows || portable

package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func systemCopy(paths []string) error {
	if runtime.GOOS == "darwin" {
		script := `on run argv
set itemsToCopy to {}
repeat with p in argv
 set end of itemsToCopy to POSIX file (contents of p) as alias
end repeat
set the clipboard to itemsToCopy
end run`
		return exec.Command("/usr/bin/osascript", append([]string{"-e", script}, paths...)...).Run()
	}
	var lines strings.Builder
	for _, p := range paths {
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(p)}
		lines.WriteString(u.String() + "\r\n")
	}
	var cmd *exec.Cmd
	if _, err := exec.LookPath("wl-copy"); err == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		cmd = exec.Command("wl-copy", "--type", "text/uri-list")
	} else if _, err := exec.LookPath("xclip"); err == nil {
		cmd = exec.Command("xclip", "-selection", "clipboard", "-t", "text/uri-list", "-i")
	} else {
		return errors.New("复制文件需要 wl-copy 或 xclip")
	}
	cmd.Stdin = strings.NewReader(lines.String())
	return cmd.Run()
}
func (a *app) copyPortable() {
	if a.v.Busy || a.v.Dialog != nil || a.b == nil || (!a.v.listing() && a.v.Screen != "gallery") || len(a.actionSelection()) == 0 {
		return
	}
	snapshot := &app{b: a.b, sources: a.sources, selection: maps.Clone(a.actionSelection())}
	a.run("正在复制…", func(ctx context.Context, notify progress) (func(), error) {
		batch, err := snapshot.prepareTransfer(ctx, notify)
		if err != nil {
			return nil, err
		}
		if err = ctx.Err(); err == nil {
			err = systemCopy(batch.paths)
		}
		if err != nil {
			if batch.dir != "" {
				_ = os.RemoveAll(batch.dir)
			}
			return nil, err
		}
		return func() { a.status(fmt.Sprintf("已复制 %d 项", len(batch.paths)), false) }, nil
	})
}
