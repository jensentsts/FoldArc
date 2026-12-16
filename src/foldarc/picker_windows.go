//go:build !portable

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"syscall"
	"unsafe"
)

var viewerProgram string
var pickerLanguage int

func openImage(p string) error {
	if viewerProgram != "" {
		cmd := exec.Command(viewerProgram, p)
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait()
		return nil
	}
	exe, _ := os.Executable()
	if strings.EqualFold(exe, p) {
		return errors.New("请选择图片")
	}
	return openAssociated(p, false, nil, nil)
}

var user = syscall.NewLazyDLL("user32.dll")
var shell = syscall.NewLazyDLL("shell32.dll")
var ole = syscall.NewLazyDLL("ole32.dll")
var dlg = syscall.NewLazyDLL("comdlg32.dll")

func wide(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
func readWide(p *uint16) string {
	if p == nil {
		return ""
	}
	var u []uint16
	for ; *p != 0; p = (*uint16)(unsafe.Add(unsafe.Pointer(p), 2)) {
		u = append(u, *p)
	}
	return syscall.UTF16ToString(u)
}
func showError(err error) {
	fmt.Fprintln(os.Stderr, err)
	if os.Getenv("FOLDARC_SMOKE") == "" {
		user.NewProc("MessageBoxW").Call(owner, uintptr(unsafe.Pointer(wide(err.Error()))), uintptr(unsafe.Pointer(wide("叠卷"))), 16)
	}
}
func launch(path string) error {
	v, _, _ := shell.NewProc("ShellExecuteW").Call(owner, uintptr(unsafe.Pointer(wide("open"))), uintptr(unsafe.Pointer(wide(path))), 0, 0, 1)
	if v == 31 || v == 27 { // SE_ERR_NOASSOC or SE_ERR_ASSOCINCOMPLETE
		return errNoAssociation
	}
	if v == 2 || v == 3 {
		return os.ErrNotExist
	}
	if v <= 32 {
		return fmt.Errorf("系统未能打开文件 (%d)，可点击打开目录", v)
	}
	return nil
}

type openName struct {
	Size                           uint32
	Owner, Instance                uintptr
	Filter, Custom                 *uint16
	MaxCustom, Index               uint32
	File                           *uint16
	MaxFile                        uint32
	FileTitle                      *uint16
	MaxTitle                       uint32
	Initial, Title                 *uint16
	Flags                          uint32
	Offset, Extension              uint16
	DefaultExt                     *uint16
	Data, Hook, Template, Reserved uintptr
	Res, FlagsEx                   uint32
}
type guid struct {
	A    uint32
	B, C uint16
	D    [8]byte
}
type com struct{ vt *[32]uintptr }

//go:uintptrescapes
func (o *com) call(i int, args ...uintptr) uintptr {
	v, _, _ := syscall.SyscallN(o.vt[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return v
}
func newFileDialog() (*com, error) {
	cls := guid{0xdc1c5a9c, 0xe88a, 0x4dde, [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iid := guid{0xd57c7288, 0xd4ad, 0x4768, [8]byte{0xbe, 2, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	var d *com
	hr, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&d)))
	if int32(hr) < 0 || d == nil {
		return nil, fmt.Errorf("文件选择失败 %08X", uint32(hr))
	}
	return d, nil
}

func directory(title string) ([]string, error) {
	d, err := newFileDialog()
	if err != nil {
		return nil, err
	}
	defer d.call(2)
	// FOS_PICKFOLDERS | FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST | FOS_NOCHANGEDIR
	d.call(9, 0x20|0x40|0x800|0x8)
	d.call(17, uintptr(unsafe.Pointer(wide(title))))
	hr := d.call(3, owner)
	if uint32(hr) == 0x800704c7 {
		return nil, nil
	}
	if int32(hr) < 0 {
		return nil, fmt.Errorf("选择目录失败 %x", hr)
	}
	var item *com
	if int32(d.call(20, uintptr(unsafe.Pointer(&item)))) < 0 {
		return nil, errors.New("无法读取目录")
	}
	defer item.call(2)
	if path := shellItemPath(item); path != "" {
		return []string{path}, nil
	}
	return nil, errors.New("请选择本地目录")
}
func choose(kind, hint string) ([]string, error) {
	title := map[string]string{"folder": "选择文件夹", "adddir": "添加文件夹", "temp": "选择临时解压根目录", "dest": "选择解压位置，将自动创建子目录", "viewer": "选择本次会话使用的看图软件 (.exe)", "open": "打开压缩包或图片", "add": "添加文件", "replace": "选择替换文件", "save": "创建压缩包"}[kind]
	title = (&app{lang: pickerLanguage}).translate(title)
	if kind == "folder" || kind == "adddir" || kind == "dest" || kind == "temp" {
		return directory(title)
	}
	buf := make([]uint16, 65536)
	copy(buf, syscall.StringToUTF16(hint))
	filters := "所有文件|*.*|"
	if kind == "plugin" {
		title = (&app{lang: pickerLanguage}).translate("添加插件")
		filters = "FoldArc (*.faplug, *.json)|*.faplug;*.json|"
	}
	if kind == "officeTool" || kind == "boardTool" {
		title = (&app{lang: pickerLanguage}).translate("请选择对应的预览程序")
		filters = "LibreOffice|soffice.exe;soffice.com|"
		if kind == "boardTool" {
			filters = "KiCad|kicad-cli.exe|"
		}
	}
	if kind == "viewer" {
		filters = "应用程序|*.exe|"
	}
	if kind == "open" {
		filters = archiveFilters() + filters
	}
	u := syscall.StringToUTF16((&app{lang: pickerLanguage}).translate(filters))
	for i, c := range u {
		if c == '|' {
			u[i] = 0
		}
	}
	of := openName{Owner: owner, Title: wide(title), Filter: &u[0], Index: 1, File: &buf[0], MaxFile: uint32(len(buf)), Flags: 0x80000 | 8 | 4 | 0x800}
	of.Size = uint32(unsafe.Sizeof(of))
	proc := "GetOpenFileNameW"
	if kind == "add" || kind == "open" {
		of.Flags |= 0x200
	}
	if kind == "save" {
		proc = "GetSaveFileNameW"
	} else {
		of.Flags |= 0x1000
	}
	ok, _, _ := dlg.NewProc(proc).Call(uintptr(unsafe.Pointer(&of)))
	if ok == 0 {
		code, _, _ := dlg.NewProc("CommDlgExtendedError").Call()
		if code != 0 {
			return nil, fmt.Errorf("文件选择失败 %x", code)
		}
		return nil, nil
	}
	var files []string
	for len(buf) > 0 && buf[0] != 0 {
		i := 0
		for i < len(buf) && buf[i] != 0 {
			i++
		}
		files = append(files, syscall.UTF16ToString(buf[:i]))
		if i == len(buf) || kind != "add" && kind != "open" {
			break
		}
		buf = buf[i+1:]
	}
	if len(files) > 1 {
		for j := 1; j < len(files); j++ {
			files[j] = filepath.Join(files[0], files[j])
		}
		files = files[1:]
	}
	return files, nil
}
