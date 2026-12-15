//go:build portable || !windows

package main

import "errors"

// Web builds have access to explicit paste events only.
const historyAvailable = false

func platformSequence() uintptr { return 0 }
func platformCapture(bool, bool) ([]string, []capture, error) {
	return nil, nil, errors.New("请使用 Ctrl+V 粘贴")
}
func platformRestore(capture) error { return errors.New("当前平台不支持系统剪切板历史") }
