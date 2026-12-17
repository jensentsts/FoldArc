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
    regular(path.parent().ok_or("缓存路径无效")?, true)?;
    regular(path, false)?;
    let mut options = File::options();
    options.read(true);
    #[cfg(windows)]
    {
        use std::os::windows::fs::OpenOptionsExt;
        use windows_sys::Win32::{
            Foundation::GENERIC_READ,
            Storage::FileSystem::{DELETE, FILE_FLAG_OPEN_REPARSE_POINT},
        };
        options
            .share_mode(0)
            .access_mode(GENERIC_READ | DELETE)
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

impl Copy {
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
