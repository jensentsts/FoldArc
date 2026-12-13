package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// Allow replacing a verified archive with one same-volume rename while a
// preview still has a handle to the original file.
func openArchiveFile(name string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}
func publishFile(from, to string, replace bool) error {
	a, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	b, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	flags := uintptr(8)
	if replace {
		flags |= 1
	}
	r, _, e := syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW").Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), flags)
	if r == 0 {
		return fmt.Errorf("无法保存压缩包 %s: %w", to, e)
	}
	return nil
}
func heldByEditor(name string) bool {
	p, e := syscall.UTF16PtrFromString(name)
	if e != nil {
		return true
	}
	h, e := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return true
	}
	syscall.CloseHandle(h)
	return false
}
func moveStaged(from, to string) error { return publishFile(from, to, false) }
