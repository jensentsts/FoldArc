package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Keep the device returned by the OS with this book. Closing a view never
// implicitly ejects media still in use by another application.
type disc struct {
	device, folder, cache string
	cached                os.FileInfo
}

func (d disc) releaseCache() {
	if d.cache != "" && d.cached != nil {
		if fi, e := os.Lstat(d.cache); e == nil && os.SameFile(d.cached, fi) {
			_ = os.Remove(d.cache)
		}
	}
}

// A device needs a single seekable image. Keep the joined file for exactly
// the lifetime of the mount, independent of the currently open book.
func joinISO(ctx context.Context, v *volumeSet, notify progress) (disc, error) {
	f, err := jobRoot(ctx).newFile("images", "FoldArc-*.iso")
	if err != nil {
		return disc{}, err
	}
	d := disc{cache: f.Name()}
	m := meter{ctx: ctx, total: v.total, notify: notify}
	err = m.copy(f, io.NewSectionReader(v, 0, v.total), entry{name: filepath.Base(v.names[0]), size: v.total})
	err = errors.Join(err, f.Close(), ctx.Err())
	if err == nil {
		err = os.Chmod(d.cache, 0400)
	}
	if err == nil {
		d.cached, err = os.Stat(d.cache)
	}
	if err != nil {
		os.Remove(d.cache)
		return disc{}, err
	}
	return d, nil
}

type discCommand func(string, ...string) (string, error)

func (a *app) manageDisc(eject bool) {
	b := a.b
	if b == nil || !a.v.IsISO || a.v.Screen != "list" || b.kind != "iso" || eject != (b.mounted.device != "") {
		return
	}
	title := "正在挂载镜像…"
	if eject {
		title = "正在弹出镜像…"
	}
	a.run(title, func(ctx context.Context, notify progress) (func(), error) {
		if err := b.unchanged(); !eject && err != nil {
			return nil, err
		}
		file, err := filepath.Abs(b.file)
		if err != nil {
			return nil, err
		}
		var staged disc
		if b.parts != nil {
			if eject {
				file = b.mounted.cache
			} else {
				staged, err = joinISO(ctx, b.parts, notify)
				if err != nil {
					return nil, err
				}
				defer func() { staged.releaseCache() }()
				file = staged.cache
			}
		}
		if runtime.GOOS != "windows" {
			file, err = filepath.EvalSymlinks(file)
			if err != nil {
				return nil, err
			}
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		run := func(name string, args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Env = append(os.Environ(), "LC_ALL=C", "FOLDARC_ISO="+file)
			hideHelper(cmd)
			out, x := cmd.CombinedOutput()
			msg := strings.TrimSpace(string(out))
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if x != nil && msg != "" {
				return "", fmt.Errorf("%w · %.300s", x, msg)
			}
			return msg, x
		}
		mounted, err := discOperation(runtime.GOOS, file, b.mounted, run)
		if err != nil {
			return nil, err
		}
		if eject {
			b.mounted.releaseCache()
		} else {
			mounted.cache = staged.cache
			mounted.cached = staged.cached
			staged = disc{}
		}
		return func() {
			if a.mounts == nil {
				a.mounts = map[string]disc{}
			}
			if eject {
				delete(a.mounts, b.file)
			} else {
				a.mounts[b.file] = mounted
			}
			b.mounted = mounted
			a.v.Mounted = mounted.device != ""
			a.v.Result = mounted.folder
			if eject {
				a.status("已弹出镜像", false)
				return
			}
			a.status("已挂载镜像  "+mounted.folder, false)
			if mounted.folder != "" && a.cfg.Reveal {
				if x := launch(mounted.folder); x != nil {
					a.status(x.Error(), true)
				}
			}
		}, nil
	})
}

const discScript = `$ErrorActionPreference='Stop'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$img=Get-DiskImage -ImagePath $env:FOLDARC_ISO
`

func discOperation(platform, file string, old disc, run discCommand) (disc, error) {
	var d disc
	eject := old.device != ""
	switch platform {
	case "windows":
		ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		code := discScript + `if (!$img.Attached) { $img=Mount-DiskImage -ImagePath $env:FOLDARC_ISO -StorageType ISO -Access ReadOnly -PassThru }
for ($i = 0; $i -lt 12; $i++) {
  $letter=Get-DiskImage -ImagePath $env:FOLDARC_ISO | Get-Volume -ErrorAction SilentlyContinue | Where-Object DriveLetter | Select-Object -First 1 -ExpandProperty DriveLetter
  if ($letter) { Write-Output $letter; break }
  Start-Sleep -Milliseconds 250
}`
		if eject {
			code = discScript + `if ($img.Attached) { Dismount-DiskImage -ImagePath $env:FOLDARC_ISO | Out-Null }`
		}
		out, err := run(ps, "-NoLogo", "-NonInteractive", "-NoProfile", "-Command", code)
		if err != nil || eject {
			return d, err
		}
		d.device = file
		if len(out) == 1 && out[0] >= 'A' && out[0] <= 'Z' {
			d.folder = out + ":\\"
		}
	case "darwin":
		const HD = "/usr/bin/hdiutil"
		if eject {
			out, err := run(HD, "info")
			if err != nil {
				return d, err
			}
			for _, block := range strings.Split(out, "================================================") {
				match, same := false, false
				for _, line := range strings.Split(block, "\n") {
					if key, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "image-path" && strings.TrimSpace(value) != "" {
						if resolved, x := filepath.EvalSymlinks(strings.TrimSpace(value)); x == nil && resolved == file {
							match = true
						}
					}
					if fields := strings.Fields(line); len(fields) > 0 && fields[0] == old.device {
						same = true
					}
				}
				if match && same {
					_, err = run(HD, "detach", old.device)
					return d, err
				}
			}
			return d, errors.New("镜像设备已更改")
		}
		out, err := run(HD, "attach", "-readonly", "-nobrowse", file)
		if err != nil {
			return d, err
		}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 || !strings.HasPrefix(fields[0], "/dev/disk") {
				continue
			}
			if d.device == "" {
				d.device = fields[0]
			}
			if i := strings.Index(line, "/Volumes/"); i >= 0 {
				d.folder = strings.TrimSpace(line[i:])
				break
			}
		}
	case "linux":
		if eject {
			src, err := os.ReadFile(filepath.Join("/sys/class/block", filepath.Base(old.device), "loop/backing_file"))
			if err != nil || strings.TrimSuffix(string(src), "\n") != file {
				return d, errors.New("镜像设备已更改")
			}
			if _, err = run("udisksctl", "unmount", "-b", old.device); err != nil {
				return d, err
			}
			if _, err = os.Stat(old.device); err == nil {
				_, err = run("udisksctl", "loop-delete", "-b", old.device)
				return d, err
			}
			return d, nil
		}
		out, err := run("udisksctl", "loop-setup", "--read-only", "--file", file)
		if err != nil {
			return d, err
		}
		if at := strings.LastIndex(out, "/dev/loop"); at >= 0 {
			dev := strings.TrimSuffix(out[at:], ".")
			if len(dev) > 9 && strings.Trim(dev[9:], "0123456789") == "" {
				d.device = dev
			}
		}
		if d.device != "" {
			out, err = run("udisksctl", "mount", "-b", d.device, "-o", "ro")
			if err != nil {
				// Some desktops mount the loop device immediately.
				out, x := run("findmnt", "-n", "-o", "TARGET", "--source", d.device)
				if x == nil && path.IsAbs(out) {
					d.folder = out
					return d, nil
				}
				_, _ = run("udisksctl", "loop-delete", "-b", d.device)
				return disc{}, err
			}
			if _, folder, ok := strings.Cut(out, " at "); ok && path.IsAbs(folder) {
				d.folder = folder
			}
		}
	}
	if d.device == "" {
		return d, errors.New("无法识别镜像设备")
	}
	return d, nil
}
