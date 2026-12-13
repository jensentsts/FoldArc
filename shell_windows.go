package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const shellClass = "{F64FD138-DCA7-4964-94E1-58AEAEB02371}"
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
	dll := filepath.Join(dir, "FoldArcShell.dll")
	previous := shellValue(shellServer)
	if remove && !strings.EqualFold(previous, dll) {
		return "此副本未注册右键菜单", nil
	}
	if !remove {
		if !strings.EqualFold(filepath.Base(exe), "FoldArc.exe") {
			return "", errors.New("请保留 FoldArc.exe 原文件名")
		}
		if fi, x := os.Lstat(dll); x != nil || !fi.Mode().IsRegular() {
			return "", errors.New("未找到 FoldArcShell.dll，请重新安装完整版本")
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
		deployErr = deployShell(ctx, dir, remove, previous != "" && !strings.EqualFold(previous, dll))
	}
	if remove {
		var errs []error
		for _, key := range shellKeys {
			if strings.EqualFold(shellValue(key), shellClass) {
				errs = append(errs, registry.DeleteKey(registry.CURRENT_USER, key))
			}
		}
		for _, key := range []string{shellServer, filepath.Dir(shellServer)} {
			errs = append(errs, registry.DeleteKey(registry.CURRENT_USER, key))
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
 `
	}
	if !remove {
		script += `$loc=$env:FOLDARC_SHELL_BASE
 Add-AppxPackage -Path (Join-Path $loc 'FoldArcShell.msix') -ExternalLocation $loc -AllowUnsigned
 if (!(Get-AppxPackage -Name $name | Where-Object { $_.Publisher -eq $pub })) { throw 'Missing identity' }`
	}
	cmd := exec.CommandContext(ctx, ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "FOLDARC_SHELL_BASE="+dir)
	hideHelper(cmd)
	return cmd.Run()
}
