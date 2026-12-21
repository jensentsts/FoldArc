//! Unix desktop locations. Keep mount discovery independent of the view and
//! never dispatch an address through a shell or a third-party URL handler.
use std::{
    collections::{HashMap, HashSet},
    io::Read,
    path::{Path, PathBuf},
};

#[derive(Default)]
pub struct Roots {
    pub entries: Vec<(String, PathBuf)>,
    pub names: HashMap<PathBuf, String>,
}

impl Roots {
    pub fn refresh(&mut self) {
        self.entries = roots();
        self.apply_names();
    }

    pub fn apply_names(&mut self) {
        for (label, path) in &mut self.entries {
            if let Some(name) = self.names.get(path).filter(|s| !s.is_empty()) {
                label.clone_from(name);
            }
        }
    }
}

fn bounded(path: &Path, limit: u64) -> String {
    let mut bytes = Vec::new();
    if std::fs::File::open(path)
        .and_then(|f| f.take(limit + 1).read_to_end(&mut bytes))
        .is_err()
        || bytes.len() as u64 > limit
    {
        return String::new();
    }
    String::from_utf8(bytes).unwrap_or_default()
}
fn home() -> Option<PathBuf> {
    std::env::var_os("HOME")
        .map(PathBuf::from)
        .filter(|p| p.is_absolute())
}
pub fn address(text: &str, base: Option<&Path>) -> Option<String> {
    if text == "~" || text.starts_with("~/") {
        return Some(
            base?
                .join(text[1..].trim_start_matches('/'))
                .to_str()?
                .to_owned(),
        );
    }
    if !text
        .get(..5)
        .is_some_and(|s| s.eq_ignore_ascii_case("file:"))
    {
        return (text.starts_with('/') || !text.contains("://")).then(|| text.into());
    }
    let mut raw = &text[5..];
    if let Some(auth) = raw.strip_prefix("//") {
        let split = auth.find('/')?;
        if split != 0 && !auth[..split].eq_ignore_ascii_case("localhost") {
            return None;
        }
        raw = &auth[split..];
    }
    if !raw.starts_with('/') || raw.contains(['?', '#']) {
        return None;
    }
    let mut decoded = Vec::with_capacity(raw.len());
    let mut it = raw.bytes();
    while let Some(b) = it.next() {
        decoded.push(if b == b'%' {
            let a = (it.next()? as char).to_digit(16)?;
            let b = (it.next()? as char).to_digit(16)?;
            (a * 16 + b) as u8
        } else {
            b
        });
    }
    String::from_utf8(decoded)
        .ok()
        .filter(|s| !s.contains(['\r', '\n', '\0']))
}
pub fn resolve(text: &str) -> Option<String> {
    address(text, home().as_deref())
}

fn xdg(data: &str, home: &Path) -> HashMap<String, PathBuf> {
    let mut dirs = HashMap::new();
    for line in data.lines() {
        let Some((k, v)) = line.trim().split_once('=') else {
            continue;
        };
        let Some(key) = k.strip_prefix("XDG_").and_then(|s| s.strip_suffix("_DIR")) else {
            continue;
        };
        let Some(v) = v.trim().strip_prefix('"').and_then(|s| s.strip_suffix('"')) else {
            continue;
        };
        let v = v.replace("\\\\", "\\").replace("\\\"", "\"");
        let tail = v
            .strip_prefix("$HOME")
            .filter(|s| s.is_empty() || s.starts_with('/'));
        if tail.unwrap_or(&v).contains(['$', '\0', '\r', '\n']) {
            continue;
        }
        let path = if let Some(t) = tail {
            home.join(t.trim_start_matches('/'))
        } else if v.starts_with('/') {
            PathBuf::from(v)
        } else {
            continue;
        };
        dirs.insert(key.to_owned(), path);
    }
    dirs
}
fn linux_mounts(data: &str) -> Vec<String> {
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    for line in data.lines() {
        let Some((left, right)) = line.split_once(" - ") else {
            continue;
        };
        let fs = right.split_ascii_whitespace().next().unwrap_or("");
        if matches!(
            fs,
            "" | "autofs"
                | "proc"
                | "sysfs"
                | "devtmpfs"
                | "devpts"
                | "tmpfs"
                | "cgroup"
                | "cgroup2"
                | "overlay"
                | "squashfs"
                | "debugfs"
                | "securityfs"
        ) {
            continue;
        }
        let mut fields = left.split_ascii_whitespace();
        let Some(path) = fields.nth(4) else { continue };
        if fields.next().is_none() {
            continue;
        }
        let p = path
            .replace("\\040", " ")
            .replace("\\011", "\t")
            .replace("\\012", "\n")
            .replace("\\134", "\\");
        if p.contains(['\r', '\n', '\0']) || p.split('/').any(|s| s == "." || s == "..") {
            continue;
        }
        if (["/media/", "/run/media/", "/mnt/"]
            .iter()
            .any(|s| p.starts_with(s))
            || p == "/mnt"
            || p.starts_with("/run/user/") && p.ends_with("/gvfs"))
            && seen.insert(p.clone())
        {
            out.push(p)
        }
    }
    out
}
// Only rebuilt on navigation to This PC or refresh. Do not stat network
// mounts while drawing a row, switching tabs, or typing in the search field.
fn roots() -> Vec<(String, PathBuf)> {
    let mut out = Vec::new();
    if let Some(home) = home() {
        let mut overrides = HashMap::new();
        if cfg!(target_os = "linux") {
            let config = std::env::var_os("XDG_CONFIG_HOME")
                .map(PathBuf::from)
                .filter(|s| s.is_absolute())
                .unwrap_or_else(|| home.join(".config"));
            overrides = xdg(&bounded(&config.join("user-dirs.dirs"), 65536), &home)
        }
        out.push(("主目录".into(), home.clone()));
        for (key, standard, label) in [
            ("DESKTOP", "Desktop", "桌面"),
            ("DOWNLOAD", "Downloads", "下载"),
            ("DOCUMENTS", "Documents", "文档"),
            ("PICTURES", "Pictures", "图片"),
            ("MUSIC", "Music", "音乐"),
            (
                "VIDEOS",
                if cfg!(target_os = "macos") {
                    "Movies"
                } else {
                    "Videos"
                },
                "视频",
            ),
        ] {
            let p = overrides.remove(key).unwrap_or_else(|| home.join(standard));
            if !out.iter().any(|(_, dir)| dir == &p) && p.is_dir() {
                out.push((label.into(), p))
            }
        }
    }
    out.push(("/".to_owned(), "/".into()));
    let mut mounts = Vec::new();
    if cfg!(target_os = "linux") {
        mounts = linux_mounts(&bounded(Path::new("/proc/self/mountinfo"), 4 << 20))
    }
    if cfg!(target_os = "macos")
        && let Ok(entries) = std::fs::read_dir("/Volumes")
    {
        for e in entries.flatten() {
            if e.file_type().is_ok_and(|t| t.is_dir())
                && !e.file_name().to_string_lossy().starts_with('.')
                && let Ok(p) = e.path().into_os_string().into_string()
            {
                mounts.push(p)
            }
        }
        mounts.sort();
    }
    for p in mounts {
        if !out.iter().any(|(_, dir)| dir == Path::new(&p)) {
            out.push((p.clone(), p.into()))
        }
    }
    out
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn local_only() {
        for (s, expected) in [
            ("file:///tmp/a%20b+%E6%96%87", "/tmp/a b+文"),
            ("file://localhost/Users/m", "/Users/m"),
            ("/tmp/x%2B", "/tmp/x%2B"),
        ] {
            assert_eq!(address(s, None).as_deref(), Some(expected))
        }
        for bad in [
            "file://other/device",
            "file:///a%0a",
            "file:///a%00",
            "file:relative",
            "file:///a?x",
            "content://example/id",
            "file:///a%zz",
        ] {
            assert_eq!(address(bad, None), None)
        }
        assert_eq!(
            address("~/下载", Some(Path::new("/home/u"))).map(PathBuf::from),
            Some(Path::new("/home/u").join("下载"))
        );
    }
    #[test]
    fn mount_points_and_redirected_folders() {
        let data = "1 2 3:4 / /media/u/My\\040Disk rw - vfat /dev/sdc rw\n2 1 2:2 / /mnt/x rw - proc proc rw\n2 1 2:2 / /mnt/cloud rw - fuse.sshfs cloud rw\n1 2 0:0 / /mnt/cloud rw - fuse.sshfs x rw\nbroken";
        assert_eq!(linux_mounts(data), vec!["/media/u/My Disk", "/mnt/cloud"]);
        let home = Path::new("/home/u");
        let m = xdg(
            "XDG_DOWNLOAD_DIR=\"$HOME/下载\"\nXDG_DESKTOP_DIR=\"$HOME/\"\nXDG_PICTURES_DIR=\"$(false)\"\nXDG_VIDEOS_DIR=\"/mnt/D/Videos\"\n",
            home,
        );
        assert_eq!(m.len(), 3);
        assert_eq!(m["DOWNLOAD"], home.join("下载"));
        assert_eq!(m["DESKTOP"], home);
        assert_eq!(m["VIDEOS"], Path::new("/mnt/D/Videos"));
    }
}
