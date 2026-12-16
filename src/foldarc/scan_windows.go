package main

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var folderBuffer = sync.Pool{New: func() any { return new([64 << 10]byte) }}
var errScanFallback = errors.New("use standard directory reader")

// Request one batch of names, sizes and timestamps. The list never needs
// a file ID, volume query, or allocated FileInfo object for every item.
// The handle belongs exclusively to readDirectory. The first ReadDir on
// this handle issues its own restart query if the fast path is unavailable.
func scanDirectory(ctx context.Context, f *os.File, b *book) error {
	b.scannedAt = time.Now()
	buf := folderBuffer.Get().(*[64 << 10]byte)
	defer func() {
		clear(buf[:])
		folderBuffer.Put(buf)
		runtime.KeepAlive(f)
	}()
	h := windows.Handle(f.Fd())
	scan := folderScan{book: b}
	for class := uint32(windows.FileFullDirectoryRestartInfo); ; class = windows.FileFullDirectoryInfo {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := windows.GetFileInformationByHandleEx(h, class, &buf[0], uint32(len(buf)))
		if err == windows.ERROR_NO_MORE_FILES {
			return scan.finish(ctx)
		}
		if err == nil {
			err = scan.readWindowsBatch(ctx, buf[:])
			if err == nil {
				continue
			}
			if err != errScanFallback {
				return err
			}
		}
		// Leave reparse-point classification and special file systems to
		// Go. Never merge the partial results of two enumeration passes.
		b.items, b.total = nil, 0
		scan.pages = nil
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return scanStandard(ctx, f, b)
	}
}

// FILE_FULL_DIR_INFO has a 68-byte fixed part and a UTF-16 name. Validate
// every size and offset before reading memory, even on network volumes.
func (s *folderScan) readWindowsBatch(ctx context.Context, data []byte) error {
	const header = 68
	le := binary.LittleEndian
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(data) < header {
			return errScanFallback
		}
		next, n := int(le.Uint32(data)), int(le.Uint32(data[60:]))
		if n <= 0 || n%2 != 0 || n > len(data)-header || next != 0 && (next < header+n || next%8 != 0 || next > len(data)-header) {
			return errScanFallback
		}
		attr := le.Uint32(data[56:])
		if attr&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 {
			return errScanFallback
		}
		units := unsafe.Slice((*uint16)(unsafe.Pointer(&data[header])), n/2)
		if !(units[0] == '.' && (len(units) == 1 || len(units) == 2 && units[1] == '.')) {
			name := syscall.UTF16ToString(units)
			if name == "" || strings.ContainsAny(name, "/\\") {
				return errScanFallback
			}
			write := syscall.Filetime{LowDateTime: le.Uint32(data[24:]), HighDateTime: le.Uint32(data[28:])}
			size := int64(le.Uint64(data[40:]))
			if err := s.add(name, size, time.Unix(0, write.Nanoseconds()), attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0); err != nil {
				return err
			}
		}
		if next == 0 {
			return nil
		}
		data = data[next:]
	}
}
