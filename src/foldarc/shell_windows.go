package main

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const modernClass = "7e2713ef-bd3a-490a-92b0-60c2cfe48aba"
const shellClass = "{F64FD138-DCA7-4964-94E1-58AEAEB02371}"
const shellComponent = "FoldArcShell-" + version

// A loaded Explorer DLL must remain in place across upgrades. Accept the
// legacy name and earlier side-by-side versions only from this install.
func ownsShellServer(dir, path string) bool {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Dir(path), filepath.Clean(dir)) {
		return false
	}
	name := strings.ToLower(filepath.Base(path))
	if name == "foldarcshell.dll" {
		return true
	}
	tag, ok := strings.CutPrefix(name, "foldarcshell-")
	if !ok {
		return false
	}
	tag, ok = strings.CutSuffix(tag, ".dll")
	if !ok || strings.Count(tag, ".") != 2 {
		return false
	}
	for part := range strings.SplitSeq(tag, ".") {
		if _, err := strconv.ParseUint(part, 10, 16); err != nil {
			return false
		}
	}
	return true
}

const shellServer = `Software\Classes\CLSID\` + shellClass + `\InprocServer32`

var shellKeys = []string{
	`Software\Classes\*\shellex\ContextMenuHandlers\FoldArc`,
	`Software\Classes\Directory\shellex\ContextMenuHandlers\FoldArc`,
}

func shellValue(key string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	value, _, _ := k.GetStringValue("")
	return value
}
func setShellKey(key, value string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err = k.SetStringValue("", value); err != nil {
		return err
	}
	if key == shellServer || key == zipServer {
		return k.SetStringValue("ThreadingModel", "Apartment")
	}
	return nil
}

// PackageFamilyNameFromId for the publisher in AppxManifest.xml. Windows
// returns the family even when it canonicalizes the OID in the publisher.
const shellFamily = "FoldArc.Explorer_719ajf77w0jmc"
const localShellFamily = "FoldArc.Explorer_vgfznf4ctfhqa"

// Local test packages are signed under CN=FoldArc Local Test. Keep the
// unsigned distribution's identity separate and never trust a key here.
func menuFamily(dir string) string {
	z, err := zip.OpenReader(filepath.Join(dir, shellComponent+".msix"))
	if err != nil {
		return shellFamily
	}
	defer z.Close()
	manifest, err := z.Open("AppxManifest.xml")
	if err != nil {
		return shellFamily
	}
	defer manifest.Close()
	var pkg struct {
		Identity struct {
			Name      string `xml:"Name,attr"`
			Publisher string `xml:"Publisher,attr"`
		} `xml:"Identity"`
	}
	if xml.NewDecoder(io.LimitReader(manifest, 128<<10)).Decode(&pkg) == nil &&
		pkg.Identity.Name == "FoldArc.Explorer" && pkg.Identity.Publisher == "CN=FoldArc Local Test" {
		return localShellFamily
	}
	return shellFamily
}

const (
	menuOff     = "未启用"
	menuOn      = "已注册"
	menuUpdate  = "待更新"
	menuOther   = "其他副本"
	menuUnknown = "未能确认"
)

func modernSupported() bool { return windows.RtlGetVersion().BuildNumber >= 22000 }

func classicStatus(dir string) string {
	server := shellValue(shellServer)
	if server == "" {
		return menuOff
	}
	if !ownsShellServer(dir, server) {
		return menuOther
	}
	for _, key := range shellKeys {
		if !strings.EqualFold(shellValue(key), shellClass) {
			return menuOff
		}
	}
	if !strings.EqualFold(filepath.Base(server), shellComponent+".dll") {
		return menuUpdate
	}
	return menuOn
}

// Query the current user's package catalog only when viewing Settings or
// changing registration. Do not start PowerShell to paint a status label.
func modernStatus(dir string) (string, error) {
	family, err := windows.UTF16PtrFromString(menuFamily(dir))
	if err != nil {
		return menuUnknown, err
	}
	var names [4]*uint16
	var buf [1024]uint16
	count, size := uint32(len(names)), uint32(len(buf))
	getPackages := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPackagesByPackageFamily")
	rc, _, _ := getPackages.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&names[0])), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buf[0])))
	if rc != 0 {
		return menuUnknown, windows.Errno(rc)
	}
	if count == 0 {
		return menuOff, nil
	}
	if count != 1 || names[0] == nil {
		return menuUnknown, errors.New("未能确认")
	}

	// Keep ownership independent from the optional classic COM keys.
	pathProc := windows.NewLazySystemDLL("kernelbase.dll").NewProc("GetPackagePathByFullName2")
	if err := pathProc.Find(); err != nil {
		return menuUnknown, err
	}
	path := make([]uint16, 32768)
	size = uint32(len(path))
	const effectiveExternal = 5
	rc, _, _ = pathProc.Call(uintptr(unsafe.Pointer(names[0])), effectiveExternal,
		uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&path[0])))
	if rc != 0 {
		return menuUnknown, windows.Errno(rc)
	}
	if !strings.EqualFold(filepath.Clean(windows.UTF16ToString(path)), filepath.Clean(dir)) {
		return menuOther, nil
	}
	if !strings.HasPrefix(windows.UTF16PtrToString(names[0]), "FoldArc.Explorer_"+version+".0_") {
		return menuUpdate, nil
	}
	return menuOn, nil
}

func changeClassic(dir string, remove bool) error {
	if !remove {
		if err := setShellKey(shellServer, filepath.Join(dir, shellComponent+".dll")); err != nil {
			return err
		}
		for _, key := range shellKeys {
			if err := setShellKey(key, shellClass); err != nil {
				return err
			}
		}
		return nil
	}
	previous := shellValue(shellServer)
	if !ownsShellServer(dir, previous) {
		return nil
	}
	var errs []error
	for _, key := range shellKeys {
		if strings.EqualFold(shellValue(key), shellClass) {
			errs = append(errs, registry.DeleteKey(registry.CURRENT_USER, key))
		}
	}
	if strings.EqualFold(shellValue(shellServer), previous) {
		for _, key := range []string{shellServer, filepath.Dir(shellServer)} {
			errs = append(errs, registry.DeleteKey(registry.CURRENT_USER, key))
		}
	}
	return errors.Join(errs...)
}

func checkShellFiles(dir string, scope shellScope) error {
	exts := []string{".dll"}
	if scope&shellModern != 0 {
		exts = append(exts, ".msix", ".exe")
	}
	for _, ext := range exts {
		info, err := os.Lstat(filepath.Join(dir, shellComponent+ext))
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("缺少当前版本的右键菜单组件，请重新解压完整安装包")
		}
	}
	return nil
}

// The editor controls each menu independently. CLI registration keeps the
// classic fallback. Neither path requests shutdown, elevation or a certificate.
func registerShell(ctx context.Context, remove bool, scope shellScope) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	if !remove && !strings.EqualFold(filepath.Base(exe), "FoldArc.exe") {
		return "", errors.New("请保留 FoldArc.exe 原文件名")
	}
	if scope == shellPreview || (scope == shellBoth && remove && ownsShellServer(dir, shellValue(zipServer))) {
		if !remove {
			if err := checkShellFiles(dir, scope); err != nil {
				return "", err
			}
		}
		err := changeZipPreview(dir, remove)
		windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
		if err != nil || scope == shellPreview {
			return zipStatus(dir), err
		}
	}
	if !modernSupported() {
		scope &= shellClassic
	}
	if scope == 0 {
		return "", errors.New("此选项需要 Windows 11")
	}
	if !remove {
		if err := checkShellFiles(dir, scope); err != nil {
			return "", err
		}
	}
	changed := false
	defer func() {
		if changed {
			windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
		}
	}()
	if scope&shellClassic != 0 && (!remove || ownsShellServer(dir, shellValue(shellServer))) {
		if err := changeClassic(dir, remove); err != nil {
			return "", err
		}
		changed = true
	}
	if scope&shellModern != 0 {
		state, err := modernStatus(dir)
		if state == menuOther && !remove {
			err = errors.New("请先在原目录移除新版菜单")
		}
		if err == nil && (!remove || state == menuOn || state == menuUpdate) {
			err = deployShell(ctx, dir, remove)
			if err == nil {
				changed = true
				state, err = modernStatus(dir)
				if err == nil && ((remove && state != menuOff) || (!remove && state != menuOn)) {
					err = errors.New("Windows 尚未完成菜单更新")
				}
			}
		}
		if err != nil {
			if scope == shellBoth && !remove && changed {
				return "经典菜单已启用，Win11 注册未成功。请使用「显示更多选项」。  " + err.Error(), nil
			}
			return "", fmt.Errorf("Win11 菜单更新失败  %w", err)
		}
	}
	if remove {
		if !changed {
			return "此副本未注册右键菜单", nil
		}
		return "已移除资源管理器右键菜单", nil
	}
	if scope == shellModern {
		return "已注册新版菜单，可在「自定义菜单」调整位置", nil
	}
	return "已启用资源管理器右键菜单", nil
}

const deployScript = `
$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
try {
    function Get-FoldArcIdentity {
        Get-AppxPackage -Name 'FoldArc.Explorer' | Where-Object { $_.PackageFamilyName -eq $env:FOLDARC_SHELL_FAMILY }
    }
    if ($env:FOLDARC_SHELL_ACTION -eq 'remove') {
        Get-FoldArcIdentity | ForEach-Object { Remove-AppxPackage -Package $_.PackageFullName }
    } elseif ($env:FOLDARC_SHELL_ACTION -eq 'add') {
        $loc=$env:FOLDARC_SHELL_BASE
        $package=Join-Path $loc $env:FOLDARC_SHELL_PACKAGE
        $options=@{}
        if ($env:FOLDARC_SHELL_FAMILY -ne '` + localShellFamily + `') { $options.AllowUnsigned=$true }
        Add-AppxPackage -Path $package -ExternalLocation $loc -DeferRegistrationWhenPackagesAreInUse @options
        $current=Get-FoldArcIdentity
        if (!$current -or [version]$current.Version -ne [version]$env:FOLDARC_SHELL_VERSION) { throw 'Registration pending' }
        $xml=Get-AppxPackageManifest -Package $current.PackageFullName
        $id=$env:FOLDARC_SHELL_CLASS
        $verbs=$xml.SelectNodes("//*[local-name()='Verb' and @Clsid='$id']")
        if ($verbs.Count -ne 2) { throw 'Missing Explorer verbs' }
    } else { throw 'Invalid menu operation' }
} catch {
    $msg=$_.Exception.Message
    $code=[regex]::Match($msg,'0x[0-9a-fA-F]{8}').Value
    if ($code -eq '0x80073D2B') { $msg='Windows 拒绝未签名的菜单包，请安装带受信任签名的菜单组件。经典菜单可从「显示更多选项」打开。' }
    [Console]::Error.WriteLine(($code+' '+$msg.Split([char]10)[0]).Trim())
    exit 1
}`

func deployShell(parent context.Context, dir string, remove bool) error {
	ctx, cancel := context.WithTimeout(parent, 40*time.Second)
	defer cancel()
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", deployScript)
	action := "add"
	if remove {
		action = "remove"
	}
	cmd.Env = append(os.Environ(), "FOLDARC_SHELL_BASE="+dir,
		"FOLDARC_SHELL_PACKAGE="+shellComponent+".msix", "FOLDARC_SHELL_VERSION="+version+".0",
		"FOLDARC_SHELL_CLASS="+modernClass, "FOLDARC_SHELL_FAMILY="+menuFamily(dir), "FOLDARC_SHELL_ACTION="+action)
	hideHelper(cmd)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if msg := strings.TrimSpace(string(output)); msg != "" {
			return errors.New(strings.Join(strings.Fields(msg), " "))
		}
	}
	return err
}

const zipClass = "{D80222E5-73EF-44B8-9E45-A8EFD7116043}"
const zipKey = "Software\\Classes\\CLSID\\" + zipClass
const zipServer = zipKey + "\\InprocServer32"
const zipAssoc = "Software\\Classes\\.zip\\shellex\\" + previewIID
const previewList = "Software\\Microsoft\\Windows\\CurrentVersion\\PreviewHandlers"

func zipStatus(dir string) string {
	target := shellValue(zipAssoc)
	if target == "" {
		return menuOff
	}
	server := shellValue(zipServer)
	if !strings.EqualFold(target, zipClass) || !ownsShellServer(dir, server) {
		return menuOther
	}
	if !strings.EqualFold(filepath.Base(server), shellComponent+".dll") {
		return menuUpdate
	}
	return menuOn
}
func changeZipPreview(dir string, remove bool) error {
	server := shellValue(zipServer)
	if server != "" && !ownsShellServer(dir, server) {
		return errors.New("预览组件属于其他副本")
	}
	if remove {
		if server == "" {
			return nil
		}
		if strings.EqualFold(shellValue(zipAssoc), zipClass) {
			if err := registry.DeleteKey(registry.CURRENT_USER, zipAssoc); err != nil {
				return err
			}
		}
		if k, x := registry.OpenKey(registry.CURRENT_USER, previewList, registry.SET_VALUE); x == nil {
			err := k.DeleteValue(zipClass)
			k.Close()
			if err != nil && !errors.Is(err, registry.ErrNotExist) {
				return err
			}
		}
		if err := registry.DeleteKey(registry.CURRENT_USER, zipServer); err != nil {
			return err
		}
		return registry.DeleteKey(registry.CURRENT_USER, zipKey)
	}
	if v := shellValue(zipAssoc); v != "" && !strings.EqualFold(v, zipClass) {
		return errors.New("已有其他 ZIP 预览组件，保留原配置")
	}
	if err := setShellKey(zipServer, filepath.Join(dir, shellComponent+".dll")); err != nil {
		return err
	}
	for _, item := range [][3]string{{zipKey, "", "FoldArc ZIP Preview"}, {zipKey, "AppID", "{6d2b5079-2f0b-48dd-ab7f-97cec514d30b}"}, {previewList, zipClass, "FoldArc ZIP Preview"}} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, item[0], registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = k.SetStringValue(item[1], item[2])
		k.Close()
		if err != nil {
			return err
		}
	}
	return setShellKey(zipAssoc, zipClass)
}
