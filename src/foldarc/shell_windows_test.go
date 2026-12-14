package main

import (
	"archive/zip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMenuPackageIdentity(t *testing.T) {
	for publisher, want := range map[string]string{"CN=FoldArc Local Test": localShellFamily, "CN=Other": shellFamily} {
		dir := t.TempDir()
		f, err := os.Create(filepath.Join(dir, shellComponent+".msix"))
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		w, err := z.Create("AppxManifest.xml")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(`<Package><Identity Name="FoldArc.Explorer" Publisher="` + publisher + `"/></Package>`)); err != nil {
			t.Fatal(err)
		}
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		if got := menuFamily(dir); got != want {
			t.Fatal(got)
		}
	}
}

func TestShellOwnerAcrossUpgrades(t *testing.T) {
	dir := "C:\\Apps\\叠卷"
	for _, tc := range []struct {
		path  string
		owned bool
	}{
		{filepath.Join(dir, "FoldArcShell.dll"), true},
		{filepath.Join(dir, shellComponent+".dll"), true},
		{"c:\\apps\\叠卷\\FOLDARCSHELL-1.3.2.DLL", true},
		{"C:\\Apps\\Other\\FoldArcShell.dll", false},
		{"C:\\Apps\\叠卷-old\\FoldArcShell-1.3.2.dll", false},
		{filepath.Join(dir, "FoldArcShell-backup.dll"), false},
		{filepath.Join(dir, "FoldArcShell-1.3.2.dll.bak"), false},
		{filepath.Join(dir, "FoldArcShell-1..0.dll"), false},
		{filepath.Join(dir, "FoldArcShell-1.4.70000.dll"), false},
		{"FoldArcShell.dll", false}, {"", false},
	} {
		if got := ownsShellServer(dir, tc.path); got != tc.owned {
			t.Errorf("ownsShellServer(%q, %q) = %t", dir, tc.path, got)
		}
	}
}

func TestInstallerLeavesExplorerRunning(t *testing.T) {
	data, err := os.ReadFile("../../tools/setup.iss")
	if err != nil {
		t.Fatal(err)
	}
	var section string
	directives := map[string]string{}
	var fileCount int
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.ToLower(strings.TrimSpace(line))
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		switch section {
		case "[setup]":
			k, v, ok := strings.Cut(line, "=")
			if ok {
				directives[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		case "[run]":
			if strings.Contains(line, "-shell") || strings.Contains(line, "powershell") {
				t.Errorf("install must not enable, reset, or remove context menus: %s", line)
			}
		case "[files]":
			if strings.Contains(line, "restartreplace") || strings.Contains(line, "uninsrestartdelete") {
				t.Errorf("reboot flag on %s", line)
			}
			if strings.Contains(line, "foldarcshell") {
				fileCount++
				if !strings.Contains(line, "foldarcshell-{#version}.") || !strings.Contains(line, "onlyifdoesntexist") {
					t.Errorf("not a side-by-side menu component: %s", line)
				}
			}
		}
	}
	for k, want := range map[string]string{"closeapplications": "no", "closeapplicationsfilterexcludes": "*", "restartapplications": "no"} {
		if directives[k] != want {
			t.Errorf("unsafe %s=%q", k, directives[k])
		}
	}
	if fileCount != 3 {
		t.Errorf("expected all three menu components, got %d", fileCount)
	}
	if !strings.Contains(string(data), "#define Version \""+version+"\"") {
		t.Error("stale installer version")
	}
	manifest, err := os.ReadFile("../windows/shell/AppxManifest.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"Executable=\"" + shellComponent + ".exe\"", "Path=\"" + shellComponent + ".dll\"", "Version=\"" + version + ".0\"", "Id=\"" + modernClass + "\""} {
		if !strings.Contains(string(manifest), required) {
			t.Errorf("identity package missing %s", required)
		}
	}
}

func TestMenuFilesAndIdentity(t *testing.T) {
	dir := t.TempDir()
	write := func(ext string) { must(t, os.WriteFile(filepath.Join(dir, shellComponent+ext), []byte{0}, 0600)) }
	write(".dll")
	must(t, checkShellFiles(dir, shellClassic))
	write(".msix")
	if checkShellFiles(dir, shellModern) == nil {
		t.Fatal("missing activation executable accepted")
	}
	write(".exe")
	must(t, checkShellFiles(dir, shellBoth))
	if strings.Contains(strings.ToLower(shellClass), modernClass) {
		t.Fatal("the surrogate and in-process handler must have separate IDs")
	}
	if modernSupported() {
		// Read-only query, including the clean install case.
		state, err := modernStatus(dir)
		if err != nil {
			t.Log("Windows package catalog unavailable", err)
		} else if state != menuOff && state != menuOther {
			t.Fatal("unrelated installation reported as ours", state)
		}
		t.Log("identity status", state)
	}
}

// Exercise deployment and error propagation with isolated stand-ins only.
// Restrict every cmdlet name before passing the script to PowerShell.
func TestMenuDeploymentScript(t *testing.T) {
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	script := strings.NewReplacer("Get-AppxPackageManifest", "Get-FixtureManifest",
		"Get-AppxPackage", "Get-FixtureIdentity", "Add-AppxPackage", "Add-FixtureIdentity",
		"Remove-AppxPackage", "Remove-FixtureIdentity").Replace(deployScript)
	if strings.Contains(strings.ToLower(script), "appxpackage") {
		t.Fatal("unmocked deployment call")
	}
	script = `
function Get-FixtureIdentity {
    param($Name)
    if ($Name -ne 'FoldArc.Explorer') { throw 'wrong package' }
    [pscustomobject]@{PackageFamilyName=$env:FOLDARC_SHELL_FAMILY;Version=$env:FOLDARC_SHELL_VERSION;PackageFullName='own'}
    [pscustomobject]@{PackageFamilyName='other';PackageFullName='unrelated'}
}
function Add-FixtureIdentity {
    param($Path,$ExternalLocation,[switch]$AllowUnsigned,[switch]$DeferRegistrationWhenPackagesAreInUse)
    if (!$DeferRegistrationWhenPackagesAreInUse -or !$AllowUnsigned -or $Path -ne (Join-Path $ExternalLocation $env:FOLDARC_SHELL_PACKAGE)) { throw 'unexpected deployment options' }
    if ($env:FOLDARC_SIMULATE_DENIED) { throw 'Blocked 0x80070005' }
    'added'
}
function Get-FixtureManifest {
    param($Package)
    if ($Package -ne 'own') { throw 'unrelated manifest' }
    [xml](Get-Content -LiteralPath '../windows/shell/AppxManifest.xml' -Raw -Encoding UTF8)
}
function Remove-FixtureIdentity {
    param($Package)
    if ($Package -ne 'own') { throw 'unrelated package' }
    'removed'
}
` + script
	for _, tc := range []struct{ action, expect, deny string }{
		{"add", "added", ""}, {"remove", "removed", ""}, {"add", "0x80070005", "1"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-Command", script)
		cmd.Env = append(os.Environ(), "FOLDARC_SHELL_ACTION="+tc.action, "FOLDARC_SIMULATE_DENIED="+tc.deny,
			"FOLDARC_SHELL_BASE="+t.TempDir(), "FOLDARC_SHELL_CLASS="+modernClass, "FOLDARC_SHELL_FAMILY="+shellFamily,
			"FOLDARC_SHELL_PACKAGE="+shellComponent+".msix", "FOLDARC_SHELL_VERSION="+version+".0")
		hideHelper(cmd)
		data, err := cmd.CombinedOutput()
		cancel()
		if (err != nil) != (tc.deny != "") || !strings.Contains(string(data), tc.expect) {
			t.Fatalf("%s: %s (%v)", tc.action, data, err)
		}
	}
}
