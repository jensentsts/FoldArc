// Package places discovers desktop locations without opening the target or
// translating provider IDs into paths. Keep parsers independent of the host OS.
package places

import (
	"net/url"
	"path"
	"strings"
	"unicode/utf8"
)

// UnixAddress accepts only local file URLs. A literal filename containing
// percent escapes, a plus sign or a backslash is never decoded as a URL.
func UnixAddress(s, home string) (string, bool) {
	switch {
	case s == "~" || strings.HasPrefix(s, "~/"):
		if !path.IsAbs(home) {
			return "", false
		}
		return path.Join(home, strings.TrimPrefix(s, "~")), true
	case len(s) >= 5 && strings.EqualFold(s[:5], "file:"):
		u, e := url.Parse(s)
		if e != nil || u.Opaque != "" || u.User != nil || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) || strings.ContainsAny(s, "?#") || !path.IsAbs(u.Path) || !utf8.ValidString(u.Path) || strings.ContainsAny(u.Path, "\x00\r\n") {
			return "", false
		}
		return u.Path, true
	case strings.Contains(s, "://") && !path.IsAbs(s):
		return "", false
	}
	return s, true
}

// XDG user-dirs.dirs is data, never code. Only $HOME at the beginning is
// expanded. A directory set to HOME is a disabled shortcut.
func XDG(config, home string) map[string]string {
	dirs := map[string]string{}
	for _, line := range strings.Split(config, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || !strings.HasPrefix(key, "XDG_") || !strings.HasSuffix(key, "_DIR") || len(key) <= 8 {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
			continue
		}
		v := value[1 : len(value)-1]
		if v == "$HOME" || strings.HasPrefix(v, "$HOME/") {
			v = home + v[5:]
		}
		if !path.IsAbs(v) || strings.ContainsAny(v, "$\x00\r\n") || !utf8.ValidString(v) {
			continue
		}
		v = strings.NewReplacer("\\\\", "\\", "\\\"", "\"").Replace(v)
		v = path.Clean(v)
		if v == home {
			v = ""
		}
		dirs[key[4:len(key)-4]] = v
	}
	return dirs
}

// Parse the mount-point field, not the source device. Do not probe every
// directory, cross a network mount or show pseudo-filesystems.
func LinuxMounts(input string) []string {
	out := []string{"/"}
	seen := map[string]bool{"/": true}
	escapes := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	for line := range strings.SplitSeq(input, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields := strings.Fields(left)
		fs, _, _ := strings.Cut(right, " ")
		if !ok || len(fields) < 6 || fs == "" {
			continue
		}
		switch fs {
		case "autofs", "proc", "sysfs", "devtmpfs", "devpts", "tmpfs", "cgroup", "cgroup2", "overlay", "squashfs", "debugfs", "securityfs":
			continue
		}
		p := escapes.Replace(fields[4])
		if !utf8.ValidString(p) || strings.ContainsAny(p, "\x00\r\n") || path.Clean(p) != p || seen[p] {
			continue
		}
		if strings.HasPrefix(p, "/media/") || strings.HasPrefix(p, "/run/media/") || strings.HasPrefix(p, "/mnt/") || p == "/mnt" || strings.HasPrefix(p, "/run/user/") && strings.HasSuffix(p, "/gvfs") {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
