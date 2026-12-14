//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func registerShell(context.Context, bool, shellScope) (string, error) {
	return "", errors.New("此选项仅适用于 Windows")
}
func registerArchives(bool) error { return errors.New("此选项仅适用于 Windows") }

const archiveMIMEs = "application/zip;application/x-7z-compressed;application/vnd.rar;application/x-rar;application/x-tar;application/gzip;application/x-compressed-tar;application/x-bzip;application/x-bzip-compressed-tar;application/x-xz;application/x-xz-compressed-tar;application/zstd;application/x-zstd-compressed-tar;application/x-lzma;application/x-lz4;application/x-cpio;application/vnd.comicbook+zip;application/vnd.comicbook-rar"

func (a *app) defaults() {
	a.ask(decision{Title: "设为默认程序？", Detail: "ZIP · 7Z · RAR · TAR · GZ · XZ · BZ2 · ZST", Note: "使用叠卷打开常见压缩包，不更改文档、图片和镜像的关联。", Primary: "设为默认程序"}, func(_ int, _ string) {
		a.run("正在设置文件关联…", func(ctx context.Context, _ progress) (func(), error) {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			exe, err := os.Executable()
			if err != nil {
				return nil, err
			}
			if runtime.GOOS == "darwin" {
				helper := filepath.Join(filepath.Dir(exe), "FoldArcLauncher")
				if err = exec.CommandContext(ctx, helper, "--defaults").Run(); err != nil {
					return nil, errors.New("请在访达的显示简介中选择打开方式并点击全部更改")
				}
			} else {
				if _, err = os.Stat("/usr/share/applications/foldarc.desktop"); err != nil {
					root := os.Getenv("XDG_DATA_HOME")
					if root == "" {
						h, e := os.UserHomeDir()
						if e != nil {
							return nil, e
						}
						root = filepath.Join(h, ".local", "share")
					}
					dir := filepath.Join(root, "applications")
					if err = os.MkdirAll(dir, 0755); err != nil {
						return nil, err
					}
					if strings.ContainsAny(exe, "\n\r") {
						return nil, errors.New("无效的程序路径")
					}
					quoted := strings.NewReplacer("\\", "\\\\\\\\", "\"", "\\\\\"", "$", "\\\\$", "\x60", "\\\\\x60", "%", "%%").Replace(exe)
					desktop := "[Desktop Entry]\nType=Application\nName=FoldArc\nExec=\"" + quoted + "\" %f\nTerminal=false\nMimeType=" + archiveMIMEs + ";\n"
					if err = os.WriteFile(filepath.Join(dir, "foldarc.desktop"), []byte(desktop), 0644); err != nil {
						return nil, err
					}
				}
				args := append([]string{"default", "foldarc.desktop"}, strings.Split(archiveMIMEs, ";")...)
				if err = exec.CommandContext(ctx, "xdg-mime", args...).Run(); err != nil {
					return nil, err
				}
			}
			return func() { a.status("已更新文件关联", false) }, nil
		})
	})
}
