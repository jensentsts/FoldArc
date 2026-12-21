//! Keep preferences separate from the legacy Go application. Never persist secrets,
//! file names, application bindings, or paths from the active window.
use foldarc_core::catalog::Result;
use serde_json::{Value, json};
use std::{
    fs,
    io::Write,
    path::{Path, PathBuf},
};

pub fn profile() -> Result<PathBuf> {
    if let Some(dir) = std::env::var_os("FOLDARC_CONFIG_DIR").filter(|v| !v.is_empty()) {
        return Ok(PathBuf::from(dir));
    }
    #[cfg(windows)]
    let dir = std::env::var_os("LOCALAPPDATA").map(PathBuf::from);
    #[cfg(not(windows))]
    let dir = std::env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .or_else(|| std::env::var_os("HOME").map(|p| PathBuf::from(p).join(".config")));
    Ok(dir.ok_or("无法定位配置目录")?.join("FoldArc-Rust"))
}
pub fn language_index(cfg: &Value) -> usize {
    cfg["Language"].as_u64().unwrap_or_default().min(2) as usize
}

pub fn defaults() -> Value {
    let mut cfg = json!({"Theme":0,"Language":0,"Compact":false,"NewTabSystem":true,"HidePacked":false,"Level":0,"Format":0,
        "DeleteMode":0,"DisableDeleteKeys":false,"QuickDelete":false,"TiledTight":false,"Reveal":false,
        "HideTree":false,"HidePreview":false,"Zoom":100,"HiddenColumns":0,"Mode":0,"WheelZoom":false,"Checker":false,"Smooth":true,
        "StationSize":3,"HistorySize":2,"HistoryDays":2,"StationDays":2,"Storage":0,
        "Documents":true,"Engineering":true,"KiCad":true,"TempRoot":"",
        "DocumentsRemoved":false,"EngineeringRemoved":false,"KiCadRemoved":false,
        "StationRemoved":false,"HistoryRemoved":false,"TreeWidth":0,"SideWidth":0,"History":false,"ClipRaw":false,"Station":true,"AutoFit":true,"SystemPreview":true});
    cfg["RevealPack"] = json!(false);
    cfg["RevealInApp"] = json!(false);
    cfg["MutedPreviews"] = json!([]);
    cfg["InternalViewer"] = json!(false);
    cfg["Loop"] = json!(true);
    cfg["Prefetch"] = json!(true);
    cfg["ColumnOrder"] = json!([0, 1, 2, 3, 4, 5]);
    cfg["ColumnWidths"] = json!([0, 0, 0, 0, 0, 0]);
    cfg
}
pub fn read(dir: &Path) -> Value {
    let path = dir.join("settings.json");
    let mut cfg = defaults();
    if fs::metadata(&path).is_ok_and(|m| m.len() <= 32768)
        && let Some(saved) = fs::read(path)
            .ok()
            .and_then(|b| serde_json::from_slice::<Value>(&b).ok())
    {
        for (key, val) in cfg.as_object_mut().unwrap() {
            let item = if key == "NewTabSystem" && saved[key].is_null() {
                &saved["NewTabComputer"]
            } else {
                &saved[key]
            };
            if key == "MutedPreviews"
                && item.as_array().is_some_and(|ids| {
                    ids.len() <= 64
                        && ids
                            .iter()
                            .all(|id| id.as_str().is_some_and(crate::plugins::identifier))
                })
                || key == "TempRoot" && item.as_str().is_some_and(valid_root)
                || key == "ColumnOrder"
                    && item.as_array().is_some_and(|a| {
                        matches!(a.len(), 5 | 6) && (0..a.len()).all(|i| a.contains(&json!(i)))
                    })
                || key == "ColumnWidths"
                    && item.as_array().is_some_and(|a| {
                        matches!(a.len(), 5 | 6)
                            && a.iter().all(|n| n.as_u64().is_some_and(|v| v <= 1800))
                    })
                || val.is_boolean() && item.is_boolean()
                || val.is_number()
                    && item.as_u64().is_some_and(|n| {
                        n <= match key.as_str() {
                            "Format" => 23,
                            "Zoom" => 200,
                            "HiddenColumns" => 62,
                            "Mode" | "Level" | "HistoryDays" | "StationDays" | "HistorySize"
                            | "StationSize" => 3,
                            "TreeWidth" | "SideWidth" => 1600,
                            _ => 2,
                        }
                    })
            {
                *val = item.clone();
                if matches!(key.as_str(), "ColumnOrder" | "ColumnWidths")
                    && let Some(a) = val.as_array_mut()
                    && a.len() == 5
                {
                    a.push(if key == "ColumnOrder" {
                        json!(5)
                    } else {
                        json!(0)
                    });
                }
            }
        }
    }
    cfg
}
pub fn write(dir: &Path, cfg: &Value) -> Result<()> {
    fs::create_dir_all(dir)?;
    let mut tmp = tempfile::NamedTempFile::new_in(dir)?;
    let mut allowed = defaults();
    for (k, v) in allowed.as_object_mut().unwrap() {
        if let Some(n) = cfg.get(k)
            && (k != "TempRoot" || n.as_str().is_some_and(valid_root))
        {
            *v = n.clone();
        }
    }
    tmp.write_all(&serde_json::to_vec_pretty(&allowed)?)?;
    tmp.as_file().sync_all()?;
    tmp.persist(dir.join("settings.json"))
        .map_err(|e| e.error)?;
    Ok(())
}

fn valid_root(s: &str) -> bool {
    s.is_empty() || (s.len() < 8192 && !s.contains('\0') && Path::new(s).is_absolute())
}

/// This is process-local. It never changes TEMP/TMP or copies a password or a
/// list of file names into the profile. Only jobs created here can be cleaned.
pub mod cache {
    use super::*;
    use std::sync::{Arc, Mutex, Weak};
    use std::time::SystemTime;
    use tempfile::TempDir;

    #[derive(Clone, Copy, PartialEq, Eq)]
    pub enum Kind {
        Preview,
        Transfer,
        Nested,
    }
    impl Kind {
        const fn folder(self) -> &'static str {
            match self {
                Self::Preview => "previews",
                Self::Transfer => "transfers",
                Self::Nested => "nested",
            }
        }
    }

    static ROOT: Mutex<Option<PathBuf>> = Mutex::new(None);
    static JOBS: Mutex<Vec<Job>> = Mutex::new(Vec::new());

    /// Keep the effective directory stable for each in-flight operation.
    pub fn configure(cfg: &Value) {
        let dir = cfg["TempRoot"]
            .as_str()
            .filter(|p| !p.is_empty() && valid_root(p))
            .map(PathBuf::from);
        *ROOT.lock().unwrap_or_else(|e| e.into_inner()) = dir;
    }

    pub fn root() -> PathBuf {
        ROOT.lock()
            .unwrap_or_else(|e| e.into_inner())
            .clone()
            .unwrap_or_else(std::env::temp_dir)
            .join("FoldArc-Rust-Temp")
    }

    fn ordinary(path: &Path) -> Result<fs::Metadata> {
        let m = fs::symlink_metadata(path)?;
        #[cfg(windows)]
        {
            use std::os::windows::fs::MetadataExt;
            if m.file_attributes() & 0x400 != 0 {
                return Err("缓存路径不能是重解析点".into());
            }
        }
        if !m.is_dir() && !m.is_file() {
            return Err("缓存路径无效".into());
        }
        Ok(m)
    }

    fn folder(path: &Path) -> Result<()> {
        match fs::create_dir(path) {
            Err(e) if e.kind() != std::io::ErrorKind::AlreadyExists => return Err(e.into()),
            _ => {}
        }
        if !ordinary(path)?.is_dir() {
            return Err("需要普通目录".into());
        }
        Ok(())
    }

    fn prepare(root: &Path, kind: Option<Kind>) -> Result<PathBuf> {
        folder(root)?;
        let Some(kind) = kind else {
            return Ok(root.to_owned());
        };
        let dir = root.join(kind.folder());
        folder(&dir)?;
        Ok(dir)
    }

    pub fn directory(kind: Option<Kind>) -> Result<PathBuf> {
        prepare(&root(), kind)
    }

    pub fn probe(base: &Path) -> Result<()> {
        if !base.is_absolute() || !ordinary(base)?.is_dir() {
            return Err("请指定本地文件夹".into());
        }
        let dir = prepare(&base.join("FoldArc-Rust-Temp"), None)?;
        tempfile::Builder::new()
            .prefix("write-check-")
            .tempdir_in(dir)?
            .close()?;
        Ok(())
    }

    pub(crate) fn work(kind: Kind) -> Result<TempDir> {
        let p = directory(Some(kind))?;
        Ok(tempfile::Builder::new().prefix("job-").tempdir_in(p)?)
    }

    struct Entry {
        path: PathBuf,
        stamp: SystemTime,
        bytes: u64,
        dir: bool,
    }
    struct Job {
        handle: Weak<TempDir>,
        kind: Kind,
        path: PathBuf,
        entries: Vec<Entry>,
        size: u64,
    }
    impl Job {
        fn capture(handle: &Arc<TempDir>, kind: Kind) -> Result<Self> {
            let path = handle.path().canonicalize()?;
            let mut entries = Vec::new();
            let mut folders = vec![path.clone()];
            let mut size = 0u64;
            while let Some(dir) = folders.pop() {
                for item in fs::read_dir(dir)? {
                    // A very large job still gets TempDir's normal lifetime but
                    // never a partial list of files eligible for manual cleanup.
                    if entries.len() >= 8192 {
                        return Err("目录过大".into());
                    }
                    let file = item?.path();
                    let m = ordinary(&file)?;
                    if m.is_dir() {
                        folders.push(file.clone());
                    } else {
                        size = size.saturating_add(m.len());
                    }
                    entries.push(Entry {
                        path: file,
                        stamp: m.modified()?,
                        bytes: m.len(),
                        dir: m.is_dir(),
                    });
                }
            }
            Ok(Self {
                handle: Arc::downgrade(handle),
                kind,
                path,
                entries,
                size,
            })
        }

        fn clean(&self) -> Result<()> {
            let Some(_lease) = self.handle.upgrade() else {
                return Ok(());
            };
            if self.kind == Kind::Nested || !self.path.try_exists()? {
                return Ok(());
            }
            if !ordinary(&self.path)?.is_dir() || self.path.canonicalize()? != self.path {
                return Err("缓存目录已变更".into());
            }
            // Validate the whole snapshot before changing anything. Parent
            // directories precede children. Never follow a link or delete an
            // unrelated file dropped into a temporary folder after export.
            for item in &self.entries {
                let m = ordinary(&item.path)?;
                if m.is_dir() != item.dir || m.modified()? != item.stamp || m.len() != item.bytes {
                    return Err("缓存已被修改，已保留".into());
                }
            }
            for item in self.entries.iter().rev() {
                if item.dir {
                    fs::remove_dir(&item.path)?;
                } else {
                    fs::remove_file(&item.path)?;
                }
            }
            fs::remove_dir(&self.path)?;
            Ok(())
        }
    }

    pub(crate) fn completed(temp: &Arc<TempDir>, kind: Kind) {
        if let Ok(job) = Job::capture(temp, kind) {
            let mut jobs = JOBS.lock().unwrap_or_else(|e| e.into_inner());
            jobs.retain(|j| j.handle.strong_count() != 0);
            jobs.push(job);
        }
    }

    #[derive(Default)]
    pub struct Usage {
        pub preview: u64,
        pub transfer: u64,
        pub nested: u64,
    }

    pub fn usage(dir: &Path) -> Usage {
        let mut usage = Usage::default();
        let Ok(path) = dir.canonicalize() else {
            return usage;
        };
        let jobs = JOBS.lock().unwrap_or_else(|e| e.into_inner());
        for j in jobs
            .iter()
            .filter(|j| j.handle.strong_count() != 0 && j.path.starts_with(&path))
        {
            let sum = match j.kind {
                Kind::Preview => &mut usage.preview,
                Kind::Transfer => &mut usage.transfer,
                Kind::Nested => &mut usage.nested,
            };
            *sum = sum.saturating_add(j.size);
        }
        usage
    }

    pub fn clean(dir: &Path, kind: Option<Kind>) -> Result<()> {
        if !dir.try_exists()? {
            return Ok(());
        }
        let path = dir.canonicalize()?;
        let mut jobs = JOBS.lock().unwrap_or_else(|e| e.into_inner());
        let mut failed = false;
        jobs.retain(|j| {
            if j.kind == Kind::Nested
                || kind.is_some_and(|v| v != j.kind)
                || !j.path.starts_with(&path)
            {
                return true;
            }
            if j.clean().is_err() {
                failed = true;
                true
            } else {
                false
            }
        });
        if failed {
            return Err("部分副本已修改或正在使用，已保留".into());
        }
        Ok(())
    }

    #[cfg(test)]
    mod tests {
        use super::*;
        #[test]
        fn only_completed_unmodified_copies_are_eligible() -> Result<()> {
            let base = tempfile::tempdir()?;
            let tmp = Arc::new(tempfile::tempdir_in(base.path())?);
            let f = tmp.path().join("file");
            fs::write(&f, "a")?;
            let original = base.path().join("personal.txt");
            fs::write(&original, "unrelated")?;
            let job = Job::capture(&tmp, Kind::Transfer)?;
            fs::write(&f, "changed")?;
            assert!(job.clean().is_err());
            assert_eq!(fs::read_to_string(&f)?, "changed");
            Job::capture(&tmp, Kind::Nested)?.clean()?;
            assert!(f.exists());
            Job::capture(&tmp, Kind::Transfer)?.clean()?;
            assert!(!tmp.path().exists());
            assert_eq!(fs::read_to_string(original)?, "unrelated");
            Ok(())
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn legacy_new_tab_setting_survives_provider_migration() -> Result<()> {
        let root = tempfile::tempdir()?;
        let config = root.path().join("settings.json");
        fs::write(&config, br#"{"NewTabComputer":false}"#)?;
        assert_eq!(read(root.path())["NewTabSystem"], false);
        fs::write(&config, br#"{"NewTabComputer":false,"NewTabSystem":true}"#)?;
        assert_eq!(read(root.path())["NewTabSystem"], true);
        Ok(())
    }
    #[test]
    fn savings_migrates_five_column_profiles() -> Result<()> {
        let root = tempfile::tempdir()?;
        let dir = root.path();
        write(
            dir,
            &json!({"ColumnOrder":[3,2,1,0,4],"ColumnWidths":[150,0,0,90,0]}),
        )?;
        let mut cfg = read(dir);
        assert_eq!(cfg["ColumnOrder"], json!([3, 2, 1, 0, 4, 5]));
        assert_eq!(cfg["ColumnWidths"], json!([150, 0, 0, 90, 0, 0]));
        cfg["HiddenColumns"] = json!(32);
        cfg["ColumnOrder"] = json!([5, 3, 2, 1, 0, 4]);
        write(dir, &cfg)?;
        assert_eq!(read(dir), cfg);
        Ok(())
    }
    #[test]
    fn muted_previews_round_trip_without_changing_plugin_grants() -> Result<()> {
        let root = tempfile::tempdir()?;
        let dir = root.path();
        let mut cfg = defaults();
        cfg["MutedPreviews"] = json!(["kicad", "custom-docs"]);
        cfg["KiCad"] = json!(false);
        write(dir, &cfg)?;
        assert_eq!(read(dir), cfg);
        cfg["MutedPreviews"] = json!(["../kicad", "  ", 7]);
        write(dir, &cfg)?;
        assert_eq!(read(dir)["MutedPreviews"], json!([]));
        assert_eq!(read(dir)["KiCad"], false);
        Ok(())
    }
    #[test]
    fn invalid_fields_are_ignored_and_secrets_stay_in_memory() -> Result<()> {
        let root = tempfile::tempdir()?;
        let p = root.path();
        write(
            p,
            &json!({"Mode":2,"password":"do not record","Theme":9,"DeleteMode":-1}),
        )?;
        assert!(!fs::read_to_string(p.join("settings.json"))?.contains("password"));
        let mut v = read(p);
        assert_eq!(v["Mode"], 2);
        assert_eq!(v["Theme"], 0);
        assert_eq!(v["DeleteMode"], 0);
        v["Language"] = json!(2);
        write(p, &v)?;
        assert_eq!(read(p), v);
        v["TempRoot"] = json!(p);
        write(p, &v)?;
        assert_eq!(read(p)["TempRoot"], v["TempRoot"]);
        v["TempRoot"] = json!("../other");
        write(p, &v)?;
        assert_eq!(read(p)["TempRoot"], "");
        fs::write(p.join("settings.json"), b"bad")?;
        assert_eq!(read(p), defaults());
        Ok(())
    }
}
