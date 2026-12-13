package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// The external RAR encoder is optional. Never search the input directory,
// download an encoder or include a third-party executable in the release.
func findRAR() (string, error) {
	var candidates []string
	if runtime.GOOS == "windows" {
		for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if root := os.Getenv(key); filepath.IsAbs(root) {
				candidates = append(candidates, filepath.Join(root, "WinRAR", "Rar.exe"))
			}
		}
	} else {
		candidates = []string{"/opt/homebrew/bin/rar", "/usr/local/bin/rar", "/usr/bin/rar"}
	}
	if p, e := exec.LookPath("rar"); e == nil && filepath.IsAbs(p) {
		candidates = append(candidates, p)
	}
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", errors.New("未找到 RAR 命令行工具，请选择内置的仅存储模式或安装 RAR")
}
func compressRAR(w io.Writer, list []packInput, m *meter) error {
	tool, err := findRAR()
	if err != nil {
		return err
	}
	dir, err := jobRoot(m.ctx).newDir("rar", "FoldArc-rar-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Use a private, exact input set. This covers files from different parent
	// folders and keeps names beginning with '-' or '@' out of the command line.
	src := filepath.Join(dir, "input")
	if err = os.Mkdir(src, 0700); err != nil {
		return err
	}
	expected := make(map[string]int64, len(list))
	for _, in := range list {
		if err = m.ctx.Err(); err != nil {
			return err
		}
		rel, err := safeName(in.name)
		if err != nil {
			return err
		}
		name := filepath.Join(src, rel)
		key := strings.TrimSuffix(in.name, "/")
		if in.info.IsDir() {
			expected[key] = -1
			if err = os.Mkdir(name, 0700); err != nil {
				return err
			}
			continue
		}
		expected[key] = in.info.Size()
		if err = os.Link(in.p, name); err == nil {
			continue
		}
		f, e := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		if e = errors.Join(in.copyTo(m, f), f.Close()); e != nil {
			return e
		}
		_ = os.Chtimes(name, in.info.ModTime(), in.info.ModTime())
	}
	if m.notify != nil {
		m.notify(0, 0, "RAR")
	}
	cmd := exec.CommandContext(m.ctx, tool, "a", "-cfg-", "-idq", "-o-", "-m3", "-r", "-ep1", "result.rar", filepath.Join("input", "*"))
	cmd.Dir = dir
	hideHelper(cmd)
	if err = cmd.Run(); err != nil {
		if m.ctx.Err() != nil {
			return m.ctx.Err()
		}
		return errors.New("RAR 压缩失败，请检查工具版本和可用空间")
	}
	result := filepath.Join(dir, "result.rar")
	b, err := openBook(m.ctx, result, "")
	if err != nil {
		return err
	}
	defer b.Close()
	for _, e := range b.items {
		key := strings.TrimSuffix(strings.ReplaceAll(e.name, "\\", "/"), "/")
		size, ok := expected[key]
		if !ok || e.dir != (size < 0) || !e.dir && size != e.size {
			return errors.New("RAR 输出与所选文件不一致")
		}
		delete(expected, key)
	}
	if len(expected) != 0 {
		return errors.New("RAR 输出缺少所选文件")
	}
	f, err := os.Open(result)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, cancelReader{m.ctx, f})
	return err
}
