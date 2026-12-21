package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func cli(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("缺少命令")
	}
	ctx := context.Background()
	switch args[0] {
	case "--help", "-h":
		fmt.Println("FoldArc " + version + " [FILE] | pack [--rar-compress] [--volume 100M | --split-zip 100M] OUT.zip INPUT... | list FILE | test FILE | extract FILE NEW_DIR | album FILE NEW_DIR | smart FILE [DEST]")
		return nil
	case "pack":
		mode := "normal"
		if len(args) > 1 && args[1] == "--rar-compress" {
			mode = "rar-compress"
			args = append([]string{"pack"}, args[2:]...)
		}
		var limit int64
		writer := packVolumes
		if len(args) > 1 && (args[1] == "--volume" || args[1] == "--split-zip") {
			if args[1] == "--split-zip" {
				writer = packSpanned
			}
			if len(args) < 5 {
				return fmt.Errorf("pack --volume 100M OUT.zip INPUT...")
			}
			size, err := volumeLimit(args[2])
			if err != nil || size <= 0 {
				return fmt.Errorf("请指定有效的分卷大小")
			}
			limit = size
			args = append([]string{"pack"}, args[3:]...)
		}
		if len(args) < 3 {
			return fmt.Errorf("pack OUT.zip INPUT...")
		}
		if mode == "rar-compress" && formatOf(args[1]) != "rar" {
			return fmt.Errorf("--rar-compress requires OUT.rar")
		}
		return writer(ctx, args[2:], args[1], mode, os.Getenv("FOLDARC_PASSWORD"), limit, nil)
	}
	if len(args) < 2 {
		return fmt.Errorf("缺少输入路径")
	}
	b, err := openBook(ctx, args[1], os.Getenv("FOLDARC_PASSWORD"))
	if err != nil {
		return err
	}
	defer b.Close()
	if b.mountOnly {
		return fmt.Errorf("此镜像请挂载后浏览")
	}
	switch args[0] {
	case "list":
		for _, e := range b.items {
			fmt.Printf("%12d  %s\n", e.size, e.name)
		}
		return nil
	case "smart":
		dest := filepath.Dir(b.file)
		if len(args) > 2 {
			dest = args[2]
		}
		out, err := b.smartUnpack(ctx, dest, nil, nil)
		if err == nil {
			fmt.Println(out)
		}
		return err
	case "test":
		return b.unpack(ctx, "", nil, false, nil)
	case "extract", "album":
		if len(args) != 3 || args[2] == "" {
			return fmt.Errorf("请指定新的输出目录")
		}
		return b.unpack(ctx, args[2], nil, args[0] == "album", nil)
	}
	return fmt.Errorf("未知命令")
}
func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "--windows-shell-ui", "--foldarc-extension-host":
			if err := runShellDialog(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "--plugin-preview", "--plugin-check":
			if !previewWorker(args[0] == "--plugin-check") {
				os.Exit(3)
			}
			return
		case "--preview-render":
			if !renderHelper(args[1:]) {
				os.Exit(2)
			}
			return
		case "--register-shell", "--unregister-shell", "--register-zip-preview", "--unregister-zip-preview":
			scope := shellBoth
			if args[0] == "--register-zip-preview" || args[0] == "--unregister-zip-preview" {
				scope = shellPreview
			}
			msg, err := registerShell(context.Background(), args[0] == "--unregister-shell" || args[0] == "--unregister-zip-preview", scope)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println(msg)
			return
		case "--register-archives", "--unregister-archives":
			if err := registerArchives(args[0] == "--unregister-archives"); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "--help", "-h", "pack", "test", "extract", "album", "list", "smart":
			if err := cli(args); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	runtime.LockOSThread()
	a := newApp()
	a.loadPreferences()
	action := ""
	if len(args) >= 3 && args[0] == "--shell" {
		action = args[1]
		args = args[2:]
	}
	var selectItems bool
	if action == "" && (runtime.GOOS == "windows" || len(args) > 0 && args[0] == "--select") {
		var err error
		args, selectItems, err = explorerArgs(args)
		if err != nil {
			showError(err)
			return
		}
	}
	for i, p := range args {
		if s, err := filepath.Abs(p); err == nil {
			args[i] = s
		}
	}
	a.history.launching = len(args) > 0
	if action != "" {
		a.shellAction(action, args)
	} else if selectItems {
		a.locatePaths(args)
	} else if len(args) == 1 {
		if fi, e := os.Stat(args[0]); e == nil && fi.IsDir() {
			a.explore(args[0], "", "start")
		} else {
			a.drop(args)
		}
	} else {
		a.drop(args)
	}
	var err error
	if !a.edit.exit {
		err = desktop(a)
	}
	a.shutdown()
	if err != nil {
		showError(err)
		os.Exit(1)
	}
}
