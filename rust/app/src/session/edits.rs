//! An editor owns its working file until the user makes a review decision.
//! Never give Draft::add a live editor path. Its sources are read lazily.
use super::*;
use crate::preferences::cache::{self, Kind};
use sha2::{Digest, Sha256};
use std::{
    fs::{self, File},
    io::{Read, Write},
};

const LIMIT: u64 = 512 << 20;
type Hash = [u8; 32];

#[derive(Clone)]
pub(super) struct Copy {
    file: PathBuf,
    member: String,
    catalog: Arc<Catalog>,
    initial: Hash,
    reviewed: Option<Hash>,
}

fn regular(path: &Path, dir: bool) -> Result<()> {
    let meta = path.symlink_metadata()?;
    #[cfg(windows)]
    if std::os::windows::fs::MetadataExt::file_attributes(&meta) & 0x400 != 0 {
        return Err("缓存路径不能是重解析点".into());
    }
    if !(if dir { meta.is_dir() } else { meta.is_file() }) {
        return Err("缓存路径无效".into());
    }
    Ok(())
}

fn inspect(path: &Path, output: &mut impl Write, cancel: &Cancel) -> Result<(File, Hash)> {
    read_copy(path, output, cancel, true)
}

fn read_copy(
    path: &Path,
    output: &mut impl Write,
    cancel: &Cancel,
    exclusive: bool,
) -> Result<(File, Hash)> {
    regular(path.parent().ok_or("缓存路径无效")?, true)?;
    regular(path, false)?;
    let mut options = File::options();
    options.read(true);
    #[cfg(not(windows))]
    let _ = exclusive;
    #[cfg(windows)]
    {
        use std::os::windows::fs::OpenOptionsExt;
        use windows_sys::Win32::{
            Foundation::GENERIC_READ,
            Storage::FileSystem::{
                DELETE, FILE_FLAG_OPEN_REPARSE_POINT, FILE_SHARE_DELETE, FILE_SHARE_READ,
                FILE_SHARE_WRITE,
            },
        };
        options
            .share_mode(if exclusive {
                0
            } else {
                FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE
            })
            .access_mode(if exclusive {
                GENERIC_READ | DELETE
            } else {
                GENERIC_READ
            })
            .custom_flags(FILE_FLAG_OPEN_REPARSE_POINT);
    }
    let mut file = options.open(path)?;
    let meta = file.metadata()?;
    if !meta.is_file() || meta.len() > LIMIT {
        return Err("编辑副本不能超过 512 MiB".into());
    }
    let mut hash = Sha256::new();
    let mut buf = vec![0; 128 << 10];
    let mut size = 0;
    loop {
        cancel.check()?;
        let n = file.read(&mut buf)?;
        if n == 0 {
            break;
        }
        size += n as u64;
        if size > meta.len() {
            return Err("副本已变化，请重新检查".into());
        }
        output.write_all(&buf[..n])?;
        hash.update(&buf[..n]);
    }
    if size != meta.len() {
        return Err("副本已变化，请重新检查".into());
    }
    Ok((file, hash.finalize().into()))
}

// Delete only the file checked above, never recursively remove an editor's
// directory (it may contain recovery files the application doesn't own).
fn retire(file: File, path: &Path) -> Result<()> {
    #[cfg(windows)]
    {
        use std::os::windows::io::AsRawHandle;
        use windows_sys::Win32::Storage::FileSystem::{
            FILE_DISPOSITION_INFO, FileDispositionInfo, SetFileInformationByHandle,
        };
        let info = FILE_DISPOSITION_INFO { DeleteFile: true };
        if unsafe {
            SetFileInformationByHandle(
                file.as_raw_handle(),
                FileDispositionInfo,
                (&info as *const FILE_DISPOSITION_INFO).cast(),
                size_of_val(&info) as u32,
            )
        } == 0
        {
            return Err(std::io::Error::last_os_error().into());
        }
    }
    #[cfg(not(windows))]
    fs::remove_file(path)?;
    drop(file);
    if let Some(dir) = path.parent() {
        let _ = fs::remove_dir(dir);
    }
    Ok(())
}

/// Read-only background observation. Never carries a draft or a live handle.
#[derive(Clone)]
pub struct EditProbe {
    path: PathBuf,
    initial: Hash,
    reviewed: Option<Hash>,
}

#[derive(Clone, PartialEq, Eq)]
pub struct EditReview {
    path: PathBuf,
    digest: Hash,
}

pub type Stamp = (u64, std::time::SystemTime);

impl EditProbe {
    pub fn path(&self) -> &Path {
        &self.path
    }

    pub fn reviewed(&self) -> Option<EditReview> {
        self.reviewed.map(|digest| EditReview {
            path: self.path.clone(),
            digest,
        })
    }

    fn stamp(&self) -> Result<Stamp> {
        regular(self.path.parent().ok_or("缓存路径无效")?, true)?;
        regular(&self.path, false)?;
        let m = self.path.symlink_metadata()?;
        Ok((m.len(), m.modified()?))
    }

    fn check_idle(&self) -> Result<()> {
        #[cfg(windows)]
        {
            use std::os::windows::fs::OpenOptionsExt;
            File::options()
                .read(true)
                .share_mode(0)
                .custom_flags(windows_sys::Win32::Storage::FileSystem::FILE_FLAG_OPEN_REPARSE_POINT)
                .open(&self.path)?;
        }
        Ok(())
    }

    /// A failed observation (including sharing violations) must be retried.
    /// Background hashing shares write/delete access with the editor. Test
    /// exclusivity briefly before and after the shared read.
    pub fn scan(
        &self,
        previous: Option<Stamp>,
        cancel: &Cancel,
    ) -> Result<(Stamp, Option<EditReview>)> {
        cancel.check()?;
        let stamp = self.stamp()?;
        if previous == Some(stamp) {
            return Ok((stamp, None));
        }
        self.check_idle()?;
        let (_, digest) = read_copy(&self.path, &mut std::io::sink(), cancel, false)?;
        cancel.check()?;
        self.check_idle()?;
        if self.stamp()? != stamp {
            return Err("副本已变化，请重新检查".into());
        }
        Ok((
            stamp,
            (digest != self.initial).then(|| EditReview {
                path: self.path.clone(),
                digest,
            }),
        ))
    }
}

impl Copy {
    pub(super) fn probe(&self) -> EditProbe {
        EditProbe {
            path: self.file.clone(),
            initial: self.initial,
            reviewed: self.reviewed,
        }
    }

    fn verified(&self, output: &mut impl Write, changed: bool, cancel: &Cancel) -> Result<File> {
        let expected = self.reviewed.ok_or("请先检查修改（Ctrl+Shift+E）")?;
        let (file, actual) = inspect(&self.file, output, cancel)?;
        if actual != expected || (actual != self.initial) != changed {
            return Err("副本已变化，请重新检查".into());
        }
        output.flush()?;
        Ok(file)
    }

    pub(super) fn view(&self, b: &Book) -> serde_json::Value {
        serde_json::json!({"path":self.file,"blocked":self.reviewed.is_none(),
            "conflict":!Arc::ptr_eq(&b.index,&self.catalog),"changed":self.reviewed.is_some_and(|h| h!=self.initial)})
    }
}

impl Book {
    pub(super) fn require_review(&self) -> Result<()> {
        if self.external_edit.is_some() {
            return Err("请先检查修改（Ctrl+Shift+E）".into());
        }
        Ok(())
    }
    fn start_edit(&mut self, cancel: &Cancel) -> Result<PathBuf> {
        self.require_review()?;
        if self.locked || self.draft.is_none() {
            return Err("当前为只读，请先解锁".into());
        }
        let id = self.selected_one()?;
        let leaf = self.index.name(id);
        foldarc_core::archive::component(leaf)?;
        Session::check_external_type(Path::new(leaf))?;
        if self.index.size(id) > LIMIT {
            return Err("编辑副本不能超过 512 MiB".into());
        }
        let dir = cache::work(Kind::Preview)?;
        let file = dir.path().join(leaf);
        self.export_file(id, &file, cancel)?;
        let (_, initial) = inspect(&file, &mut std::io::sink(), cancel)?;
        // Persist across shutdown/crashes. Only an explicit review retires it.
        let _ = dir.keep();
        self.external_edit = Some(Copy {
            file: file.clone(),
            member: self.index.relative(id),
            catalog: self.index.clone(),
            initial,
            reviewed: None,
        });
        Ok(file)
    }
}

impl Session {
    pub(super) fn copy_roots(&self) -> String {
        self.tabs
            .iter()
            .filter_map(|t| {
                Some(
                    t.external_edit
                        .as_ref()?
                        .file
                        .parent()?
                        .parent()?
                        .display()
                        .to_string(),
                )
            })
            .collect::<BTreeSet<_>>()
            .into_iter()
            .collect::<Vec<_>>()
            .join("\n")
    }
    pub(super) fn external_action(&mut self, cmd: Command, cancel: &Cancel) -> Result<()> {
        if !matches!(self.place, Place::Archive(..)) {
            return Err("请先打开压缩包".into());
        }
        let b = self.book()?;
        if cmd.op == "externalEdit" {
            self.open_external = Some(b.start_edit(cancel)?);
            self.status = "保存并关闭文档后，请检查修改（Ctrl+Shift+E）".into();
            return Ok(());
        }
        let mut copy = b.external_edit.take().ok_or("没有待检查的编辑副本")?;
        let path = &copy.file;
        if let Some(review) = cmd.edit_review {
            if &review.path != path || review.digest == copy.initial {
                return Err("副本已变化，请重新检查".into());
            }
            // verified() still reopens exclusively and hashes the actual bytes.
            copy.reviewed = Some(review.digest);
        }
        match cmd.op.as_str() {
            "reviewEdit" => {
                copy.reviewed = inspect(path, &mut std::io::sink(), cancel)
                    .ok()
                    .map(|(_, h)| h);
                cancel.check()?;
                b.external_edit = Some(copy);
            }
            "launchFailed" => {
                if let Ok((file, h)) = inspect(path, &mut std::io::sink(), cancel)
                    && h == copy.initial
                    && retire(file, path).is_ok()
                {
                    self.status = "系统未能打开此项目".into();
                } else {
                    b.external_edit = Some(copy);
                    self.status = "打开失败，请检查修改（Ctrl+Shift+E）".into();
                }
            }
            "keepEdit" => {
                self.open_external = path.parent().map(Path::to_path_buf);
                self.status = format!("已保留副本 {}", path.display());
            }
            "cleanEdit" => {
                let file = copy.verified(&mut std::io::sink(), false, cancel)?;
                retire(file, path)?;
                self.status = "已清理编辑副本".into();
            }
            "applyEdit" => {
                if !Arc::ptr_eq(&b.index, &copy.catalog) {
                    return Err("草稿已变化，请另存或保留副本".into());
                }
                let snapshot = cache::work(Kind::Preview)?;
                let saved = snapshot
                    .path()
                    .join(path.file_name().ok_or("缓存路径无效")?);
                let file = copy.verified(&mut File::create_new(&saved)?, true, cancel)?;
                let parent = copy.member.rsplit_once('/').map_or("", |p| p.0);
                let draft = b.editable()?;
                draft.remove(std::slice::from_ref(&copy.member));
                draft.add(parent, &[saved], cancel)?;
                b.refresh_draft()?;
                b.snapshots.push(Arc::new(snapshot));
                retire(file, path)?;
                self.status = "已写入草稿，请保存压缩包".into();
            }
            "exportEdit" => {
                let dir = cmd.paths.first().ok_or("请指定本地文件夹")?;
                regular(dir, true)?;
                let dest = dir.join(path.file_name().ok_or("缓存路径无效")?);
                let mut tmp = tempfile::NamedTempFile::new_in(dir)?;
                let file = copy.verified(&mut tmp, true, cancel)?;
                tmp.persist_noclobber(&dest)?;
                retire(file, path)?;
                self.status = format!("已保存 {}", dest.display());
            }
            _ => return Err("操作已取消".into()),
        }
        Ok(())
    }
}
