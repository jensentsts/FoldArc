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
		fmt.Println("FoldArc " + version + " [FILE] | pack OUT.zip INPUT... | list FILE | test FILE | extract FILE NEW_DIR | album FILE NEW_DIR | smart FILE [DEST]")
		return nil
	case "pack":
		if len(args) < 3 {
			return fmt.Errorf("pack OUT.zip INPUT...")
		}
		return packWithPassword(ctx, args[2:], args[1], "normal", os.Getenv("FOLDARC_PASSWORD"), nil)
	}
	if len(args) < 2 {
		return fmt.Errorf("缺少输入路径")
	}
	b, err := openBook(ctx, args[1], os.Getenv("FOLDARC_PASSWORD"))
	if err != nil {
		return err
	}
	defer b.Close()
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
	for i, p := range args {
		if s, err := filepath.Abs(p); err == nil {
			args[i] = s
		}
	}
	if len(args) == 1 {
		if fi, e := os.Stat(args[0]); e == nil && fi.IsDir() {
			a.open(args[0], "")
		} else {
			a.drop(args)
		}
	} else {
		a.drop(args)
	}
	err := desktop(a)
	a.shutdown()
	if err != nil {
		showError(err)
		os.Exit(1)
	}
}
