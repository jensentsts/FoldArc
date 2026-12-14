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
const previewIID = "{8895b1c6-b41f-4c1c-a562-0d564250836f}"

func hasThumbnail(ext string) bool {
	return shellExtension(ext, "{e357fccd-a995-4576-b01f-234630154e96}") != ""
}
func shellExtension(ext, category string) string {
	if !previewExtension(ext) {
		return ""
	}
	key, _ := syscall.UTF16PtrFromString("." + ext)
	iid, _ := syscall.UTF16PtrFromString(category)
	var buf [80]uint16
	n := uint32(len(buf))
	hr, _, _ := assocQuery.Call(0, 16, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(key)
	runtime.KeepAlive(iid)
	if hr != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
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
