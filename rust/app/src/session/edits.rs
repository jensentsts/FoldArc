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
    reopened: bool,
    missing: bool,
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
    others: Vec<EditProbe>,
    path: PathBuf,
    initial: Hash,
    reviewed: Option<Hash>,
}

#[derive(Clone, PartialEq, Eq)]
pub struct EditReview {
    path: PathBuf,
    digest: Hash,
}

impl EditReview {
    pub fn path(&self) -> &Path {
        &self.path
    }
}

pub type Stamp = (u64, std::time::SystemTime);

impl EditProbe {
    pub fn into_group(mut self) -> Vec<Self> {
        let mut rest = std::mem::take(&mut self.others);
        rest.insert(0, self);
        rest
    }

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
            others: Vec::new(),
            path: self.file.clone(),
            initial: self.initial,
            reviewed: self.reviewed,
        }
    }

    fn review(&mut self, cancel: &Cancel) -> Result<()> {
        self.reviewed = inspect(&self.file, &mut std::io::sink(), cancel)
            .ok()
            .map(|(_, h)| h);
        cancel.check()?;
        self.missing = self.reviewed.is_none() && matches!(self.file.try_exists(), Ok(false));
        Ok(())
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
        serde_json::json!({"path":self.file,"member":self.member,"missing":self.missing,"blocked":self.reviewed.is_none(),
            "conflict":!Arc::ptr_eq(&b.index,&self.catalog),"changed":self.reviewed.is_some_and(|h| h!=self.initial)})
    }
}

impl Book {
    // The selected member takes priority. A selection outside the pending
    // copies still permits review, including when a member was renamed.
    pub(super) fn focused_copy(&self) -> Option<&Copy> {
        let pending = &self.external_edits;
        if pending.is_empty() {
            return None;
        }
        self.selected_one()
            .ok()
            .and_then(|id| {
                let member = self.index.relative(id);
                pending.iter().find(|c| c.member == member)
            })
            .or_else(|| pending.first())
    }
    pub(super) fn edit_probe(&self) -> Option<EditProbe> {
        let mut first = self.focused_copy()?.probe();
        first.others = self
            .external_edits
            .iter()
            .filter(|c| c.file != first.path)
            .map(Copy::probe)
            .collect();
        Some(first)
    }
    // Bind a dialog to both the exact member set and the reviewed versions.
    // A response from a different tab or an earlier review cannot authorize
    // a newer working copy.
    pub(super) fn edit_ticket(&self) -> String {
        let mut hash = Sha256::new();
        for copy in &self.external_edits {
            let path = copy.file.as_os_str().as_encoded_bytes();
            hash.update(path.len().to_le_bytes());
            hash.update(path);
            hash.update(copy.initial);
            hash.update([u8::from(copy.reviewed.is_some()), u8::from(copy.missing)]);
            if let Some(h) = copy.reviewed {
                hash.update(h)
            }
        }
        base64::Engine::encode(&base64::engine::general_purpose::STANDARD, hash.finalize())
    }

    fn review_all(&mut self, cancel: &Cancel) -> Result<()> {
        for copy in &mut self.external_edits {
            cancel.check()?;
            copy.review(cancel)?;
        }
        Ok(())
    }

    fn finish_all(&mut self, apply: bool, cancel: &Cancel) -> Result<bool> {
        let mut locked = Vec::new();
        let mut staged = Vec::new();
        for copy in &self.external_edits {
            cancel.check()?;
            let changed = copy.reviewed.is_some_and(|h| h != copy.initial);
            if changed {
                if !apply || !Arc::ptr_eq(&copy.catalog, &self.index) {
                    return Err("草稿已变化，请另存或保留副本".into());
                }
                let dir = cache::work(Kind::Preview)?;
                let path = dir
                    .path()
                    .join(copy.file.file_name().ok_or("缓存路径无效")?);
                let mut out = File::create_new(&path)?;
                locked.push(copy.verified(&mut out, true, cancel)?);
                out.sync_all()?;
                staged.push((copy.member.clone(), path, dir));
            } else {
                locked.push(copy.verified(&mut std::io::sink(), false, cancel)?);
            }
        }
        if apply && staged.is_empty() {
            return Err("副本已变化，请重新检查".into());
        }
        // Session::apply executes against a detached transaction. Until
        // refresh_draft succeeds, no original working file has been retired.
        for (member, path, dir) in staged {
            cancel.check()?;
            let draft = self.editable()?;
            draft.remove(std::slice::from_ref(&member));
            draft.add(member.rsplit_once('/').map_or("", |p| p.0), &[path], cancel)?;
            self.snapshots.push(Arc::new(dir));
        }
        if apply {
            self.refresh_draft()?;
        }
        cancel.check()?;
        // Cleanup is post-commit. Never roll back a complete draft after
        // deleting even one reviewed copy. Keep failed removals tracked.
        for (copy, file) in std::mem::take(&mut self.external_edits)
            .into_iter()
            .zip(locked)
        {
            if retire(file, &copy.file).is_err() {
                self.external_edits.push(copy);
            }
        }
        Ok(self.external_edits.is_empty())
    }
    pub(super) fn require_review(&self) -> Result<()> {
        if !self.external_edits.is_empty() {
            return Err("请先检查修改（Ctrl+Shift+E）".into());
        }
        Ok(())
    }
    fn start_edit(&mut self, cancel: &Cancel, allow_plaintext: bool) -> Result<PathBuf> {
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
        let member = self.index.relative(id);
        if let Some(copy) = self.external_edits.iter_mut().find(|c| c.member == member) {
            if !Arc::ptr_eq(&copy.catalog, &self.index) {
                return Err("草稿已变化，请另存或保留副本".into());
            }
            regular(copy.file.parent().ok_or("缓存路径无效")?, true)?;
            regular(&copy.file, false).map_err(|_| "编辑副本不可用，请检查修改")?;
            copy.missing = false;
            copy.reopened = true;
            copy.reviewed = None;
            return Ok(copy.file.clone());
        }
        if self.encrypted_member.is_some() && !allow_plaintext {
            return Err("编辑副本会以明文存入临时目录。".into());
        }
        let dir = cache::work(Kind::Preview)?;
        let file = dir.path().join(leaf);
        self.export_file(id, &file, cancel)?;
        let (_, initial) = inspect(&file, &mut std::io::sink(), cancel)?;
        // Persist across shutdown/crashes. Only an explicit review retires it.
        let _ = dir.keep();
        self.external_edits.push(Copy {
            file: file.clone(),
            member,
            reopened: false,
            missing: false,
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
            .flat_map(|t| &t.external_edits)
            .filter_map(|copy| Some(copy.file.parent()?.parent()?.display().to_string()))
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
            self.open_external = Some(b.start_edit(cancel, cmd.allow_plaintext)?);
            self.status = "保存并关闭文档后，请检查修改（Ctrl+Shift+E）".into();
            return Ok(());
        }
        if matches!(
            cmd.op.as_str(),
            "reviewEdits" | "applyEdits" | "cleanEdits" | "keepEdits"
        ) {
            if b.external_edits.len() < 2 {
                return Err("没有待检查的编辑副本".into());
            }
            if cmd.op == "reviewEdits" {
                return b.review_all(cancel);
            }
            if cmd.value != b.edit_ticket() {
                return Err("副本已变化，请重新检查".into());
            }
            if cmd.op == "keepEdits" {
                let root = b
                    .external_edits
                    .iter()
                    .find_map(|c| c.file.parent()?.parent())
                    .map(Path::to_path_buf);
                b.external_edits.clear();
                self.open_external = root.filter(|dir| regular(dir, true).is_ok());
                self.status = "编辑副本已保留".into();
                return Ok(());
            }
            let apply = cmd.op == "applyEdits";
            self.status = if !b.finish_all(apply, cancel)? {
                "请先检查修改（Ctrl+Shift+E）"
            } else if apply {
                "已写入草稿，请保存压缩包"
            } else {
                "已清理编辑副本"
            }
            .into();
            return Ok(());
        }
        // A response belongs to the exact copy shown in the dialog. Never
        // substitute another tab's selection for a late editor observation.
        let target = if cmd.op == "launchFailed"
            && let Some(path) = cmd.paths.first()
        {
            path.as_path()
        } else if let Some(r) = &cmd.edit_review {
            r.path()
        } else if !cmd.value.is_empty()
            && matches!(
                cmd.op.as_str(),
                "reviewEdit" | "applyEdit" | "keepEdit" | "cleanEdit" | "exportEdit"
            )
        {
            Path::new(&cmd.value)
        } else {
            &b.focused_copy().ok_or("没有待检查的编辑副本")?.file
        };
        let pos = b
            .external_edits
            .iter()
            .position(|c| c.file == target)
            .ok_or("没有待检查的编辑副本")?;
        let mut copy = b.external_edits.remove(pos);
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
                copy.review(cancel)?;
                b.external_edits.insert(pos, copy);
            }
            "launchFailed" => {
                if !copy.reopened
                    && let Ok((file, h)) = inspect(path, &mut std::io::sink(), cancel)
                    && h == copy.initial
                    && retire(file, path).is_ok()
                {
                    self.status = "系统未能打开此项目".into();
                } else {
                    b.external_edits.insert(pos, copy);
                    self.status = "打开失败，请检查修改（Ctrl+Shift+E）".into();
                }
            }
            "keepEdit" => {
                if matches!(path.try_exists(), Ok(false)) {
                    self.status = "找不到文件或文件夹".into();
                    return Ok(());
                }
                self.open_external = path
                    .parent()
                    .filter(|dir| regular(dir, true).is_ok())
                    .map(Path::to_path_buf);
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
                // Only this verified member changed. Rebase siblings from
                // the same generation, never an already-conflicting copy.
                for sibling in &mut b.external_edits {
                    if Arc::ptr_eq(&sibling.catalog, &copy.catalog) && sibling.member != copy.member
                    {
                        sibling.catalog = b.index.clone();
                    }
                }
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
