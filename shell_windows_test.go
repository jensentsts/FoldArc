package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	data, err := os.ReadFile("tools/setup.iss")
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
	if fileCount != 2 {
		t.Errorf("expected both menu components, got %d", fileCount)
	}
	if !strings.Contains(string(data), "#define Version \""+version+"\"") {
		t.Error("stale installer version")
	}
	manifest, err := os.ReadFile("tools/shell/AppxManifest.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"Path=\"" + shellComponent + ".dll\"", "Version=\"" + version + ".0\"", "Id=\"" + strings.ToLower(strings.Trim(shellClass, "{}")) + "\""} {
		if !strings.Contains(string(manifest), required) {
			t.Errorf("identity package missing %s", required)
		}
	}
}
