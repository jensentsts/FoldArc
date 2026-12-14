package main

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"
)

// The child owns COM and any third-party provider. Input and output are
// bounded pipes, so a hung handler can be discarded on selection change.
func hasThumbnail(ext string) bool {
	if !previewExtension(ext) {
		return false
	}
	key, _ := syscall.UTF16PtrFromString("." + ext)
	iid, _ := syscall.UTF16PtrFromString("{e357fccd-a995-4576-b01f-234630154e96}")
	var buf [80]uint16
	n := uint32(len(buf))
	hr, _, _ := assocQuery.Call(0, 16, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(key)
	runtime.KeepAlive(iid)
	return hr == 0 && buf[0] != 0
}
func renderHelper(args []string) bool {
	if len(args) != 2 || !previewExtension(args[0]) {
		return false
	}
	index, err := strconv.ParseUint(args[1], 10, 32)
	if err != nil {
		return false
	}
	file, err := os.Executable()
	if err != nil {
		return false
	}
	lib, err := syscall.LoadDLL(filepath.Join(filepath.Dir(file), "core-ui.dll"))
	if err != nil {
		return false
	}
	proc, err := lib.FindProc("ui_foldarc_render")
	if err != nil {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, (32<<20)+1))
	if err != nil || len(raw) == 0 || len(raw) > 32<<20 {
		return false
	}
	var ext *uint16
	if args[0] != "pdf" {
		ext, _ = syscall.UTF16PtrFromString("." + args[0])
	}
	var info [3]uint32
	out := make([]byte, 16<<20)
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(ext)), uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw)), uintptr(index), uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)))
	runtime.KeepAlive(raw)
	runtime.KeepAlive(ext)
	if n == 0 || n > uintptr(len(out)) || binary.Write(os.Stdout, binary.LittleEndian, info) != nil {
		return false
	}
	_, err = os.Stdout.Write(out[:n])
	return err == nil
}
