//! Per-plugin stores. Names in a record are labels, never paths to remove.
//! A record owns exactly one private directory. References do not own the
//! original. Shelf updates are committed by renaming a staged directory.
use foldarc_core::{
    archive::component,
    catalog::{Cancel, Catalog, Result},
};
use serde::{Deserialize, Serialize};
use std::{
    fs::{self, File},
    io::{Read, Write},
    path::{Path, PathBuf},
    time::{SystemTime, UNIX_EPOCH},
};

mod go_import;
pub use go_import::GoImportReport;

const MAX_ENTRIES: usize = 512;
const MAX_OBJECTS: usize = 50000;
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Shelf {
    pub id: String,
    pub name: String,
    pub root: PathBuf,
    pub mib: u32,
    pub days: u32,
    pub storage: u8,
}
#[derive(Clone, Debug, Serialize, Deserialize)]
struct Reference {
    path: PathBuf,
    identity: String,
}
#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Meta {
    name: String,
    leaf: String,
    dir: bool,
    created: u64,
    kind: String,
    bytes: u64,
    link: Option<Reference>,
    format: String,
    summary: String,
}
#[derive(Clone, Debug)]
pub struct Record {
    meta: Meta,
    base: PathBuf,
    // View-only state, never written back to the private receipt.
    observed: Option<Observation>,
}
#[derive(Clone, Debug)]
pub struct Listing {
    pub spec: Shelf,
    pub list: Vec<Record>,
    pub usage: u64,
    pub broken: usize,
}
fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs()
}
fn ordinary(path: &Path) -> Result<fs::Metadata> {
    let m = fs::symlink_metadata(path)?;
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        if m.file_attributes() & 0x400 != 0 {
            return Err("跳过重解析点".into());
        }
    }
    if !m.is_dir() && !m.is_file() || m.is_symlink() {
        return Err("无法收集链接或特殊文件".into());
    }
    Ok(m)
}
fn real_dir(p: &Path) -> Result<()> {
    if !ordinary(p)?.is_dir() {
        return Err("收集区目录无效".into());
    }
    Ok(())
}
#[cfg(windows)]
fn identity(p: &Path) -> Result<String> {
    use std::os::windows::fs::OpenOptionsExt;
    use windows_sys::Win32::Storage::FileSystem::*;
    let file = File::options()
        .access_mode(FILE_READ_ATTRIBUTES)
        .share_mode(FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE)
        .custom_flags(FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT)
        .open(p)?;
    handle_identity(&file)
}
#[cfg(windows)]
fn handle_identity(file: &File) -> Result<String> {
    use std::os::windows::io::AsRawHandle;
    use windows_sys::Win32::Storage::FileSystem::*;
    let mut info = BY_HANDLE_FILE_INFORMATION::default();
    if unsafe { GetFileInformationByHandle(file.as_raw_handle(), &mut info) } == 0
        || info.dwFileAttributes & FILE_ATTRIBUTE_REPARSE_POINT != 0
        || info.nFileIndexHigh == 0 && info.nFileIndexLow == 0
    {
        return Err("无法验证源文件标识".into());
    }
    Ok(format!(
        "{:x}:{:x}:{:x}:{:x}:{:x}",
        info.dwVolumeSerialNumber,
        info.nFileIndexHigh,
        info.nFileIndexLow,
        info.ftCreationTime.dwHighDateTime,
        info.ftCreationTime.dwLowDateTime
    ))
}
#[cfg(unix)]
fn identity(p: &Path) -> Result<String> {
    Ok(unix_identity(&ordinary(p)?))
}
#[cfg(unix)]
fn handle_identity(file: &File) -> Result<String> {
    Ok(unix_identity(&file.metadata()?))
}
#[cfg(unix)]
fn unix_identity(m: &fs::Metadata) -> String {
    use std::os::unix::fs::MetadataExt;
    format!("{}:{}:{:?}", m.dev(), m.ino(), m.created().ok())
}
#[cfg(not(any(unix, windows)))]
fn identity(_: &Path) -> Result<String> {
    Err("当前平台不支持引用".into())
}

#[cfg(not(any(unix, windows)))]
fn handle_identity(_: &File) -> Result<String> {
    Err("当前平台不支持引用".into())
}

#[derive(Clone, Debug)]
enum Observation {
    Available { path: PathBuf, bytes: u64 },
    Unresolved,
}

const RENAME_SCAN: usize = 1024;

impl Reference {
    fn inspect(&self, path: &Path, dir: bool) -> Option<u64> {
        let meta = ordinary(path).ok()?;
        (meta.is_dir() == dir && identity(path).ok()? == self.identity).then_some(if dir {
            0
        } else {
            meta.len()
        })
    }
    fn resolve(&self, dir: bool) -> Result<PathBuf> {
        let matches = |p: &Path| self.inspect(p, dir).is_some();
        if !self.path.is_absolute() {
            return Err("引用不是绝对路径".into());
        }
        if matches(&self.path) {
            return Ok(self.path.clone());
        }
        if let Some(parent) = self.path.parent()
            && let Ok(list) = fs::read_dir(parent)
        {
            for entry in list.take(RENAME_SCAN).flatten() {
                if matches(&entry.path()) {
                    return Ok(entry.path());
                }
            }
        }
        Err("原文件已移动、删除或替换，请重新放入".into())
    }
}
impl Record {
    // Private stable identifier for restoring a selection after the shelf was
    // re-read. Neither the source file nor a possibly duplicated display name.
    pub(crate) fn key(&self) -> &std::ffi::OsStr {
        self.base.file_name().unwrap_or_default()
    }
    pub fn kind(&self) -> &str {
        &self.meta.kind
    }
    pub fn format(&self) -> &str {
        &self.meta.format
    }
    pub fn created(&self) -> u64 {
        self.meta.created
    }
    pub fn name(&self) -> &str {
        &self.meta.name
    }
    pub fn summary(&self) -> &str {
        &self.meta.summary
    }
    pub fn is_reference(&self) -> bool {
        self.meta.link.is_some()
    }
    pub fn is_dir(&self) -> bool {
        self.meta.dir
    }
    pub fn unresolved(&self) -> bool {
        matches!(self.observed, Some(Observation::Unresolved))
    }
    fn display_bytes(&self) -> u64 {
        match &self.observed {
            Some(Observation::Available { bytes, .. }) => *bytes,
            Some(Observation::Unresolved) => 0,
            None => self.meta.bytes,
        }
    }
    pub fn source(&self) -> Result<PathBuf> {
        if let Some(reference) = &self.meta.link {
            if let Some(Observation::Available { path, .. }) = &self.observed
                && path != &reference.path
                && reference.inspect(path, self.meta.dir).is_some()
            {
                return Ok(path.clone());
            }
            return reference.resolve(self.meta.dir);
        }
        real_dir(&self.base)?;
        let files = self.base.join("data");
        real_dir(&files)?;
        component(&self.meta.leaf)?;
        let p = files.join(&self.meta.leaf);
        let m = ordinary(&p)?;
        if m.is_dir() != self.meta.dir {
            return Err("收集区内容已变化".into());
        }
        Ok(p)
    }
    pub fn read_prefix(&self, max: usize, c: &Cancel) -> Result<Vec<u8>> {
        c.check()?;
        let path = self.source()?;
        let mut buf = Vec::new();
        let file = File::open(path)?;
        // The path can change between resolution and open. Check the actual
        // handle before reading even the first byte of a replacement.
        if let Some(link) = &self.meta.link
            && handle_identity(&file)? != link.identity
        {
            return Err("原文件已移动、删除或替换，请重新放入".into());
        }
        file.take(max as u64).read_to_end(&mut buf)?;
        c.check()?;
        Ok(buf)
    }
    pub fn rename(&self, name: &str) -> Result<()> {
        component(name)?;
        real_dir(&self.base)?;
        let mut meta = self.meta.clone();
        meta.name = name.to_owned();
        let mut f = tempfile::NamedTempFile::new_in(&self.base)?;
        serde_json::to_writer(f.as_file_mut(), &meta)?;
        f.as_file().sync_all()?;
        f.persist(self.base.join("record.json"))
            .map_err(|e| e.error)?;
        Ok(())
    }
}

impl Listing {
    // Only an explicitly opened shelf inspects external files. Quota checks,
    // package installation and metadata enumeration remain local to the store.
    pub(crate) fn observe_references(&mut self, cancel: &Cancel) -> Result<()> {
        use std::collections::HashMap;
        let mut scans = HashMap::<PathBuf, HashMap<String, PathBuf>>::new();
        let mut left = RENAME_SCAN;
        for record in &mut self.list {
            let Some(link) = &record.meta.link else {
                continue;
            };
            cancel.check()?;
            let dir = record.meta.dir;
            record.observed = Some(Observation::Unresolved);
            if let Some(bytes) = link.inspect(&link.path, dir) {
                record.observed = Some(Observation::Available {
                    path: link.path.clone(),
                    bytes,
                });
                continue;
            }
            let Some(parent) = link.path.parent() else {
                continue;
            };
            if left > 0 && !scans.contains_key(parent) {
                let known = scans.entry(parent.to_owned()).or_default();
                if let Ok(entries) = fs::read_dir(parent) {
                    for entry in entries.take(left) {
                        cancel.check()?;
                        left -= 1;
                        let Ok(entry) = entry else { continue };
                        let path = entry.path();
                        if let Ok(key) = identity(&path) {
                            known.insert(key, path);
                        }
                    }
                }
            }
            if let Some(path) = scans.get(parent).and_then(|m| m.get(&link.identity))
                && let Some(bytes) = link.inspect(path, dir)
            {
                record.observed = Some(Observation::Available {
                    path: path.clone(),
                    bytes,
                });
            }
        }
        Ok(())
    }
    pub fn catalog(&self) -> Result<Catalog> {
        Catalog::collection(
            &self.spec.root,
            self.list
                .iter()
                .map(|r| (r.name(), r.is_dir(), r.display_bytes(), r.created())),
        )
    }
    pub fn entry(&self, id: usize) -> Result<&Record> {
        self.list.get(id).ok_or_else(|| "记录已变化".into())
    }
    pub fn remove(&self, ids: &[usize]) -> Result<()> {
        let _guard = self.spec.lock()?;
        for &id in ids {
            self.spec.discard(self.entry(id)?)?;
        }
        Ok(())
    }
}

// Unix locks can outlive a closed handle if a concurrent child inherited it
// before exec. End the write transaction explicitly, including on early return.
struct ShelfLock(File);

impl Drop for ShelfLock {
    fn drop(&mut self) {
        let _ = self.0.unlock();
    }
}

impl Shelf {
    pub fn history(&self) -> bool {
        self.id == "clipboard"
    }
    fn limit(&self) -> u64 {
        self.mib.min(2048) as u64 * 1024 * 1024
    }
    fn lock(&self) -> Result<ShelfLock> {
        fs::create_dir_all(&self.root)?;
        real_dir(&self.root)?;
        let file = File::options()
            .create(true)
            .truncate(false)
            .write(true)
            .open(self.root.join(".lock"))?;
        match file.try_lock() {
            Ok(()) => Ok(ShelfLock(file)),
            Err(fs::TryLockError::WouldBlock) => {
                Err("收集区正在被另一个窗口更新，请稍后再试".into())
            }
            Err(fs::TryLockError::Error(error)) => Err(error.into()),
        }
    }
    fn discard(&self, item: &Record) -> Result<()> {
        if item.base.parent() != Some(self.root.as_path())
            || !item
                .base
                .file_name()
                .is_some_and(|s| s.to_string_lossy().starts_with("item-"))
        {
            return Err("无效的收集区路径".into());
        }
        real_dir(&self.root)?;
        real_dir(&item.base)?;
        fs::remove_dir_all(&item.base)?;
        Ok(())
    }
    pub fn list(&self) -> Result<Listing> {
        let mut out = Listing {
            spec: self.clone(),
            list: Vec::new(),
            usage: 0,
            broken: 0,
        };
        if !self.root.try_exists()? {
            return Ok(out);
        }
        real_dir(&self.root)?;
        for d in fs::read_dir(&self.root)?.flatten().take(2048) {
            let base = d.path();
            if !d.file_name().to_string_lossy().starts_with("item-") || real_dir(&base).is_err() {
                continue;
            }
            let path = base.join("record.json");
            let read = || -> Result<Meta> {
                if ordinary(&path)?.len() > 65536 {
                    return Err("记录过大".into());
                }
                let m: Meta = serde_json::from_slice(&fs::read(&path)?)?;
                component(&m.name)?;
                component(&m.leaf)?;
                if let Some(link) = &m.link
                    && (self.id != "station"
                        || !link.path.is_absolute()
                        || link.identity.is_empty()
                        || link.path.starts_with(&self.root)
                        || self.root.starts_with(&link.path))
                {
                    return Err("当前收集区不允许外部引用".into());
                }
                Ok(m)
            };
            match read() {
                Ok(meta) => {
                    if meta.link.is_none() {
                        out.usage = out.usage.saturating_add(meta.bytes);
                    }
                    out.list.push(Record {
                        meta,
                        base,
                        observed: None,
                    });
                }
                Err(_) => out.broken += 1,
            }
        }
        out.list.sort_by_key(|r| std::cmp::Reverse(r.meta.created));
        Ok(out)
    }
    fn reclaim(&self, requested: u64) -> Result<u64> {
        let mut listing = self.list()?;
        let cutoff = now().saturating_sub(u64::from(self.days) * 86400);
        listing
            .list
            .sort_by_cached_key(|r| std::cmp::Reverse(r.retained_since()));
        while let Some(item) = listing.list.last() {
            if item.retained_since() >= cutoff
                && (!self.history()
                    || listing.list.len() < MAX_ENTRIES
                        && listing.usage.saturating_add(requested) <= self.limit())
            {
                break;
            }
            self.discard(item)?;
            if item.meta.link.is_none() {
                listing.usage = listing.usage.saturating_sub(item.meta.bytes);
            }
            listing.list.pop();
        }
        if listing.list.len() >= MAX_ENTRIES
            || listing.usage.saturating_add(requested) > self.limit()
        {
            return Err("收集区已满，请移除不需要的记录或调高容量".into());
        }
        Ok(self.limit() - listing.usage)
    }
    fn commit(&self, temp: tempfile::TempDir, meta: Meta) -> Result<()> {
        let path = temp.path();
        let mut file = File::create_new(path.join("record.json"))?;
        serde_json::to_writer(&mut file, &meta)?;
        file.sync_all()?;
        drop(file);
        let name = path.file_name().ok_or("收集区路径无效")?.to_string_lossy();
        let dest = self
            .root
            .join(format!("item-{}", name.trim_start_matches(".new-")));
        // A Windows indexer can briefly hold a child without delete sharing.
        // A freshly copied archive can stay open for longer than 250 ms.
        // Bound retries to ~2 s on the worker, and retry only the atomic
        // publish. Never repeat a copy or a quota purge.
        #[cfg(windows)]
        for millis in [8, 16, 32, 64, 128, 256, 384, 512, 600] {
            match fs::rename(path, &dest) {
                Ok(()) => return Ok(()),
                Err(e)
                    if matches!(e.raw_os_error(), Some(5 | 32 | 33)) && !dest.try_exists()? =>
                {
                    std::thread::sleep(std::time::Duration::from_millis(millis));
                }
                Err(e) => return Err(format!("无法提交收集记录，{e}").into()),
            }
        }
        fs::rename(path, dest).map_err(|e| format!("无法提交收集记录，{e}").into())
    }
    pub fn capture(
        &self,
        leaf: &str,
        kind: &str,
        format: &str,
        summary: &str,
        data: &[u8],
    ) -> Result<()> {
        if !self.history()
            || data.is_empty()
            || data.len() as u64 > self.limit()
            || data.len() > 32 << 20
        {
            return Err("无法保存此剪切板记录".into());
        }
        component(leaf)?;
        let _guard = self.lock()?;
        let temp = tempfile::Builder::new()
            .prefix(".new-")
            .tempdir_in(&self.root)?;
        let dir = temp.path().join("data");
        fs::create_dir(&dir)?;
        let mut file = File::create_new(dir.join(leaf))?;
        file.write_all(data)?;
        file.sync_all()?;
        drop(file);
        self.reclaim(data.len() as u64)?;
        self.commit(
            temp,
            Meta {
                name: leaf.into(),
                leaf: leaf.into(),
                dir: false,
                created: now(),
                kind: kind.into(),
                bytes: data.len() as u64,
                link: None,
                format: format.into(),
                summary: summary.chars().take(512).collect(),
            },
        )
    }
    pub fn import(&self, paths: &[PathBuf], volatile: bool, c: &Cancel) -> Result<usize> {
        if self.history() || paths.is_empty() {
            return Err("请选择文件或目录".into());
        }
        let _guard = self.lock()?;
        let root = self.root.canonicalize()?;
        let mut left = self.reclaim(0)?;
        if self.list()?.list.len().saturating_add(paths.len()) > MAX_ENTRIES {
            return Err("收集区最多保留 512 项".into());
        }
        let mut batch = Vec::new();
        for src in paths {
            c.check()?;
            let src = std::path::absolute(src)?;
            let attr = ordinary(&src)?;
            let actual = src.canonicalize()?;
            if actual.starts_with(&root) || root.starts_with(&actual) {
                return Err("无法收集自身或上级目录".into());
            }
            let name = src
                .file_name()
                .and_then(|s| s.to_str())
                .ok_or("无法收集磁盘根目录")?
                .to_owned();
            component(&name)?;
            let temp = tempfile::Builder::new()
                .prefix(".new-")
                .tempdir_in(&self.root)?;
            let mut m = Meta {
                name: name.clone(),
                leaf: name.clone(),
                dir: attr.is_dir(),
                kind: if attr.is_dir() { "folder" } else { "file" }.into(),
                created: now(),
                bytes: attr.len(),
                link: None,
                format: String::new(),
                summary: String::new(),
            };
            let ephemeral = volatile
                || src.starts_with(std::env::temp_dir())
                || self.root.parent().is_some_and(|p| src.starts_with(p));
            if self.id == "station"
                && self.storage != 1
                && !volatile
                && (!ephemeral || self.storage == 2)
                && let Ok(key) = identity(&src)
            {
                m.link = Some(Reference {
                    path: src,
                    identity: key,
                });
            } else {
                if self.storage == 2 {
                    return Err("此来源无法创建稳定引用，请改用智能或副本模式".into());
                }
                let dir = temp.path().join("data");
                fs::create_dir(&dir)?;
                let before = left;
                let mut count = 0;
                copy_tree(&src, &dir.join(name), &mut left, &mut count, 0, c)?;
                m.bytes = before - left;
            }
            batch.push((temp, m));
        }
        c.check()?;
        for (dir, m) in batch {
            self.commit(dir, m)?;
        }
        Ok(paths.len())
    }
}
fn copy_tree(
    src: &Path,
    dst: &Path,
    left: &mut u64,
    count: &mut usize,
    depth: usize,
    c: &Cancel,
) -> Result<()> {
    c.check()?;
    *count += 1;
    if depth > 128 || *count > MAX_OBJECTS {
        return Err("文件夹过深或项目过多".into());
    }
    let attr = ordinary(src)?;
    if attr.is_dir() {
        fs::create_dir(dst)?;
        for entry in fs::read_dir(src)? {
            let entry = entry?;
            copy_tree(
                &entry.path(),
                &dst.join(entry.file_name()),
                left,
                count,
                depth + 1,
                c,
            )?;
        }
    } else {
        *left = left
            .checked_sub(attr.len())
            .ok_or("超出收集区容量，未放入")?;
        let mut from = File::open(src)?;
        let mut to = File::create_new(dst)?;
        let mut buf = vec![0; 128 * 1024];
        let mut n = attr.len();
        while n > 0 {
            c.check()?;
            let len = n.min(buf.len() as u64) as usize;
            from.read_exact(&mut buf[..len])?;
            to.write_all(&buf[..len])?;
            n -= len as u64;
        }
        if from.read(&mut buf[..1])? != 0
            || from.metadata()?.modified().ok() != attr.modified().ok()
        {
            return Err("文件在收集期间发生变化".into());
        }
    }
    Ok(())
}

#[test]
fn shelf_lock_ends_with_the_writer_even_if_a_handle_survives() -> Result<()> {
    let dir = tempfile::tempdir()?;
    let shelf = Shelf {
        root: dir.path().join("clipboard"),
        id: "clipboard".into(),
        name: "Clipboard".into(),
        mib: 64,
        days: 7,
        storage: 1,
    };
    let writer = shelf.lock()?;
    // A duplicate retains the same open file description, just like fork().
    let inherited = writer.0.try_clone()?;
    assert!(shelf.lock().is_err());
    drop(writer);
    let _next_writer = shelf.lock()?;
    drop(inherited);
    assert!(shelf.lock().is_err());
    Ok(())
}
