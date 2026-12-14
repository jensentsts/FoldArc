package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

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
	if key == shellServer {
		return k.SetStringValue("ThreadingModel", "Apartment")
	}
	return nil
}

// Scope registration to the current user. No Explorer restarts, policy
// changes or certificate installation. The DLL also implements IContextMenu
// for machines where deployment of the Win11 identity package is restricted.
func registerShell(ctx context.Context, remove bool) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	dll := filepath.Join(dir, shellComponent+".dll")
	previous := shellValue(shellServer)
	owned := ownsShellServer(dir, previous)
	if remove && !owned {
		return "此副本未注册右键菜单", nil
	}
	if !remove {
		if !strings.EqualFold(filepath.Base(exe), "FoldArc.exe") {
			return "", errors.New("请保留 FoldArc.exe 原文件名")
		}
		if fi, x := os.Lstat(dll); x != nil || !fi.Mode().IsRegular() {
			return "", errors.New("缺少当前版本的右键菜单组件，请重新解压完整安装包")
		}
		if err = setShellKey(shellServer, dll); err != nil {
			return "", err
		}
		for _, key := range shellKeys {
			if err = setShellKey(key, shellClass); err != nil {
				return "", err
			}
		}
	}
	defer windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
	var deployErr error
	if windows.RtlGetVersion().BuildNumber >= 22000 {
		deployErr = deployShell(ctx, dir, remove, previous != "" && !owned)
	}
	if remove {
		var errs []error
		for _, key := range shellKeys {
			if strings.EqualFold(shellValue(key), shellClass) {
				errs = append(errs, registry.DeleteKey(registry.CURRENT_USER, key))
			}
		}
		// Keep the ownership marker if Windows deferred removal, so a
		// subsequent explicit retry can still identify this installation.
		if deployErr == nil && strings.EqualFold(shellValue(shellServer), previous) {
			for _, key := range []string{shellServer, filepath.Dir(shellServer)} {
				errs = append(errs, registry.DeleteKey(registry.CURRENT_USER, key))
			}
		}
		if err = errors.Join(errs...); err != nil {
			return "", err
		}
		if deployErr != nil {
			return "", errors.New("经典菜单已移除，未能确认新版菜单移除结果")
		}
		return "已移除资源管理器右键菜单", nil
	}
	if deployErr != nil {
		return "经典菜单已启用，Win11 注册未成功。请使用「显示更多选项」。", nil
	}
	return "已启用资源管理器右键菜单", nil
}
func deployShell(parent context.Context, dir string, remove, relocate bool) error {
	ctx, cancel := context.WithTimeout(parent, 40*time.Second)
	defer cancel()
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	script := `$ErrorActionPreference='Stop'
 $name='FoldArc.Explorer'
 $pub='CN=FoldArc, OID.2.25.311729368913984317654407730594956997722=1'
 $old=Get-AppxPackage -Name $name | Where-Object { $_.Publisher -eq $pub }
 `
	if remove || relocate {
		script += `$old | ForEach-Object { Remove-AppxPackage -Package $_.PackageFullName }
 $old=$null
 `
	}
	if !remove {
		script += `$loc=$env:FOLDARC_SHELL_BASE
 $version=[version]$env:FOLDARC_SHELL_VERSION
 $package=Join-Path $loc $env:FOLDARC_SHELL_PACKAGE
 if (!$old -or $old.Version -ne $version) {
    Add-AppxPackage -Path $package -ExternalLocation $loc -AllowUnsigned -DeferRegistrationWhenPackagesAreInUse
 }
 if (!(Get-AppxPackage -Name $name | Where-Object { $_.Publisher -eq $pub -and $_.Version -eq $version })) { throw 'Missing identity' }`
	}
	cmd := exec.CommandContext(ctx, ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "FOLDARC_SHELL_BASE="+dir,
		"FOLDARC_SHELL_PACKAGE="+shellComponent+".msix", "FOLDARC_SHELL_VERSION="+version+".0")
	hideHelper(cmd)
	return cmd.Run()
}
