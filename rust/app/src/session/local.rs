use super::*;
use foldarc_core::{archive::component, templates};
use std::fs;
use std::io::Write;
impl Book {
    pub(super) fn reload(&mut self, focus: &[String], cancel: &Cancel) -> Result<()> {
        let path = self.index.relative(self.dir);
        let next = Catalog::open(&self.index.location, &self.password, cancel)?;
        self.dir = next.directory(&path).unwrap_or(ROOT);
        self.counts = counts(&next);
        self.index = Arc::new(next);
        self.update(true)?;
        if !focus.is_empty() {
            let names = focus
                .iter()
                .map(String::as_str)
                .collect::<std::collections::HashSet<_>>();
            for (pos, &id) in self.order.iter().enumerate() {
                if names.contains(self.index.name(id)) {
                    if self.anchor.is_none() {
                        self.anchor = Some(id);
                        self.page = pos / PAGE;
                    }
                    Arc::make_mut(&mut self.selected).insert(id);
                }
            }
        }
        Ok(())
    }
    pub(super) fn local_edit(&mut self, cmd: &Command) -> Result<()> {
        if self.index.format != Format::Folder {
            return Err("请选择本地目录".into());
        }
        component(&cmd.value)?;
        let dest = self.index.location.join(&cmd.value);
        match cmd.op.as_str() {
            "mkdir" => fs::create_dir(&dest)?,
            "newfile" => {
                let mut f = tempfile::NamedTempFile::new_in(&self.index.location)?;
                f.write_all(templates::contents(&cmd.value))?;
                f.as_file().sync_all()?;
                f.persist_noclobber(&dest).map_err(|e| e.error)?;
            }
            "rename" => {
                let id = self.selected_one()?;
                let src = self.index.location.join(self.index.name(id));
                if src == dest {
                    return Ok(());
                }
                if dest.try_exists()?
                    && !(cfg!(windows) && self.index.name(id).eq_ignore_ascii_case(&cmd.value))
                {
                    return Err("目标已存在，未覆盖".into());
                }
                let meta = fs::symlink_metadata(&src)?;
                if meta.is_symlink()
                    || meta.is_dir() != self.index.is_dir(id)
                    || (!meta.is_dir() && meta.len() != self.index.size(id))
                {
                    return Err("文件已变动，请刷新".into());
                }
                #[cfg(windows)]
                {
                    use std::os::windows::ffi::OsStrExt;
                    let wide =
                        |p: &Path| p.as_os_str().encode_wide().chain([0]).collect::<Vec<u16>>();
                    if unsafe {
                        windows_sys::Win32::Storage::FileSystem::MoveFileW(
                            wide(&src).as_ptr(),
                            wide(&dest).as_ptr(),
                        )
                    } == 0
                    {
                        return Err(std::io::Error::last_os_error().into());
                    }
                }
                #[cfg(not(windows))]
                fs::rename(src, dest)?;
            }
            _ => return Err("本地目录不支持此操作".into()),
        }
        self.reload(std::slice::from_ref(&cmd.value), &Cancel::default())
    }
}
impl Session {
    pub fn selected_paths(&self) -> Result<Vec<PathBuf>> {
        let b = self.active().ok_or("请选择文件或目录")?;
        if b.index.format != Format::Folder || b.selected.is_empty() {
            return Err("请选择本地文件或目录".into());
        }
        if let Some(l) = &b.listing {
            return b.selected.iter().map(|&id| l.entry(id)?.source()).collect();
        }
        let mut items = Vec::with_capacity(b.selected.len());
        for &id in b.selected.iter() {
            let name = b.index.name(id);
            component(name)?;
            let path = b.index.location.join(name);
            let meta = fs::symlink_metadata(&path)?;
            if meta.is_dir() != b.index.is_dir(id)
                || (!meta.is_dir() && meta.len() != b.index.size(id))
                || b.index.info(id).modified.is_some_and(|m| {
                    meta.modified()
                        .ok()
                        .and_then(|v| v.duration_since(std::time::UNIX_EPOCH).ok())
                        .map(|v| v.as_secs())
                        != Some(m)
                })
            {
                return Err("文件已变动，请先刷新".into());
            }
            items.push(path);
        }
        Ok(items)
    }
    pub fn local_dir(&self) -> Option<&Path> {
        self.active()
            .filter(|b| b.index.format == Format::Folder && b.listing.is_none())
            .map(|b| b.index.location.as_path())
    }
}
