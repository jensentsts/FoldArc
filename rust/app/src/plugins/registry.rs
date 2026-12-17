//! External extensions never inherit authority from a filename. Approval
//! records bind one enabled plugin to the exact bytes the user saw.
use super::*;
use sha2::{Digest, Sha256};
use std::io::ErrorKind;
use std::sync::{
    Arc,
    atomic::{AtomicBool, Ordering},
};

pub struct Package {
    pub plugin: Extension,
    pub bytes: Arc<[u8]>,
    pub enabled: bool,
    pub suspended: AtomicBool,
    digest: [u8; 32],
}
impl Package {
    pub fn active(&self) -> bool {
        self.enabled && !self.suspended.load(Ordering::Acquire)
    }
    // Recheck the original grant on the content worker before sharing input.
    pub fn still_permitted(&self, profile: &Path) -> bool {
        self.active() && permitted_digest(&grant(profile, self.plugin.id()), &self.digest)
    }
    pub fn pause(&self) {
        self.suspended.store(true, Ordering::Release);
    }
}
pub struct Registry {
    root: PathBuf,
    pub entries: Vec<Arc<Package>>,
    pub skipped: usize,
}
fn digest(bytes: &[u8]) -> [u8; 32] {
    Sha256::digest(bytes).into()
}
fn permitted_digest(file: &Path, expected: &[u8; 32]) -> bool {
    fs::symlink_metadata(file).is_ok_and(|m| m.is_file() && m.len() == 32)
        && fs::read(file).is_ok_and(|s| s == *expected)
}
fn regular(dir: &Path) -> Result<()> {
    fs::create_dir_all(dir)?;
    let meta = fs::symlink_metadata(dir)?;
    if !meta.is_dir() || meta.is_symlink() {
        return Err("不能将插件写到链接".into());
    }
    Ok(())
}
fn grant(root: &Path, id: &str) -> PathBuf {
    root.join("grants").join(id)
}
fn remove_if_present(path: &Path) -> Result<()> {
    match fs::remove_file(path) {
        Ok(()) => Ok(()),
        Err(e) if e.kind() == ErrorKind::NotFound => Ok(()),
        Err(e) => Err(e.into()),
    }
}
impl Registry {
    pub fn load(root: PathBuf) -> Self {
        let mut out = Self {
            root,
            entries: Vec::new(),
            skipped: 0,
        };
        if out.root.as_os_str().is_empty() {
            return out;
        }
        let Ok(list) = fs::read_dir(out.root.join("plugins")) else {
            return out;
        };
        for f in list.flatten().take(64) {
            let p = f.path();
            if !p.extension().is_some_and(|e| e == "json" || e == "faplug") {
                continue;
            }
            let result = std::panic::catch_unwind(|| -> Result<Package> {
                if !f.file_type()?.is_file() {
                    return Err("不是普通文件".into());
                }
                let data = read(&p)?;
                let plugin = inspect(&data)?;
                if f.file_name() != std::ffi::OsStr::new(&plugin.filename()) {
                    return Err("标识与文件名不符".into());
                }
                let digest = digest(&data);
                let permit = grant(&out.root, plugin.id());
                let enabled = permitted_digest(&permit, &digest);
                Ok(Package {
                    plugin,
                    bytes: data.into(),
                    digest,
                    enabled,
                    suspended: AtomicBool::new(false),
                })
            });
            if let Ok(Ok(p))=result&&out.entries.len()<16&&!out.entries.iter().any(|other|other.plugin.id()==p.plugin.id()||other.plugin.name()==p.plugin.name()||matches!(&p.plugin,Extension::Preview(r) if r.extensions.iter().any(|e|other.plugin.matches(e)))){
                out.entries.push(Arc::new(p));
            }else{out.skipped+=1;}
        }
        out.entries.sort_by(|a, b| a.plugin.id().cmp(b.plugin.id()));
        out
    }
    pub fn reload(&mut self) {
        *self = Self::load(self.root.clone());
    }
    // Keep unchanged package instances, including any fault raised by their
    // current content worker. Only an explicit retry should lift a suspension.
    fn refresh(&mut self, changed: Option<&str>) {
        let mut next = Self::load(self.root.clone());
        for entry in &mut next.entries {
            let id = entry.plugin.id();
            if changed != Some(id)
                && let Ok(previous) = self.get(id)
                && previous.digest == entry.digest
                && previous.enabled == entry.enabled
            {
                *entry = previous.clone();
            }
        }
        *self = next;
    }
    pub fn sync_grants(&mut self) -> bool {
        if self
            .entries
            .iter()
            .any(|p| p.enabled != permitted_digest(&grant(&self.root, p.plugin.id()), &p.digest))
        {
            self.refresh(None);
            return true;
        }
        false
    }
    pub fn add(&mut self, data: &[u8]) -> Result<()> {
        if self.root.as_os_str().is_empty() {
            return Err("缺少插件配置目录".into());
        }
        regular(&self.root.join("plugins"))?;
        let key = install(&self.root, data)?;
        remove_if_present(&grant(&self.root, key.id()))?;
        self.refresh(Some(key.id()));
        Ok(())
    }
    pub fn get(&self, id: &str) -> Result<&Arc<Package>> {
        self.entries
            .iter()
            .find(|p| p.plugin.id() == id)
            .ok_or_else(|| "插件已发生变化，请刷新".into())
    }
    pub fn enable(&mut self, id: &str, enabled: bool) -> Result<()> {
        let p = self.get(id)?;
        regular(&self.root.join("grants"))?;
        let target = grant(&self.root, p.plugin.id());
        if enabled {
            if digest(&read(&path(&self.root, &p.plugin))?) != p.digest {
                return Err("插件文件已改变，请刷新并重新确认".into());
            }
            let mut temp = tempfile::NamedTempFile::new_in(self.root.join("grants"))?;
            temp.write_all(&p.digest)?;
            temp.as_file().sync_all()?;
            temp.persist(target).map_err(|e| e.error)?;
        } else {
            remove_if_present(&target)?;
        }
        self.refresh(Some(id));
        Ok(())
    }
    pub fn uninstall(&mut self, id: &str) -> Result<()> {
        let p = self.get(id)?;
        remove_if_present(&grant(&self.root, p.plugin.id()))?;
        remove_if_present(&path(&self.root, &p.plugin))?;
        self.refresh(Some(id));
        Ok(())
    }
    pub fn renderer(&self, name: &str) -> Option<Arc<Package>> {
        let ext = Path::new(name).extension()?.to_str()?;
        self.entries
            .iter()
            .find(|p| p.active() && p.plugin.matches(ext))
            .cloned()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn changed_or_broken_package_never_inherits_permission() -> Result<()> {
        let root = tempfile::tempdir()?;
        let mut r = Registry::load(root.path().to_owned());
        let sample = include_bytes!("../../../../docs/examples/hex-preview.faplug");
        r.add(sample)?;
        assert!(r.renderer("example.bin").is_none());
        r.enable("hex-preview", true)?;
        assert!(r.renderer("example.BIN").is_some());
        let snapshot = r.renderer("example.bin").unwrap();
        assert!(snapshot.still_permitted(root.path()));
        r.enable("hex-preview", false)?;
        assert!(!snapshot.still_permitted(root.path()));
        r.enable("hex-preview", true)?;
        let mut other = Registry::load(root.path().to_owned());
        let paused = r.renderer("example.bin").unwrap();
        paused.pause();
        r.add(include_bytes!(
            "../../../../docs/examples/review-shelf.json"
        ))?;
        r.enable("review-desk", true)?;
        r.uninstall("review-desk")?;
        assert!(Arc::ptr_eq(&paused, r.get("hex-preview")?));
        assert!(!r.sync_grants());
        assert!(r.renderer("example.bin").is_none());
        r.enable("hex-preview", false)?;
        assert!(other.sync_grants());
        assert!(other.renderer("example.bin").is_none());
        r.enable("hex-preview", true)?;
        assert!(other.sync_grants());
        assert!(other.renderer("example.bin").is_some());
        r.renderer("example.bin").unwrap().pause();
        r.reload();
        assert!(r.renderer("example.bin").is_some());
        fs::write(root.path().join("plugins/hex-preview.faplug"), b"invalid")?;
        r.reload();
        assert!(r.renderer("example.bin").is_none());
        assert_eq!(r.skipped, 1);
        let shelf = include_bytes!("../../../../docs/examples/review-shelf.json");
        r.add(shelf)?;
        r.enable("review-desk", true)?;
        let mut changed = shelf.to_vec();
        changed.push(b' ');
        fs::write(root.path().join("plugins/review-desk.json"), changed)?;
        r.reload();
        assert!(!r.get("review-desk")?.active());
        r.uninstall("review-desk")?;
        assert!(r.entries.is_empty());
        Ok(())
    }
}
