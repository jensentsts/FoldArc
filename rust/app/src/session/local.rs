use super::*;
use foldarc_core::{archive::component, templates};
use std::fs;
use std::io::Write;
impl Book {
    pub(super) fn reload(&mut self, focus: &[String], cancel: &Cancel) -> Result<()> {
        let path = self.index.relative(self.dir);
        let next = Catalog::open_for_view(&self.index.location, &self.password, cancel)?;
        if (self.index.format == Format::Folder) != (next.format == Format::Folder) {
            return Err(std::io::Error::new(
                std::io::ErrorKind::NotADirectory,
                "当前路径的文件类型已改变",
            )
            .into());
        }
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
                        self.focus = Some(pos);
                        self.start = pos / self.limit * self.limit;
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
    // The proposed destination does not make a draft a saved archive.
    // Its real output remains subject to the usual no-clobber save checks.
    pub(super) fn suggest_destination(
        &self,
        paths: &[PathBuf],
        cancel: &Cancel,
    ) -> Result<(String, Option<PathBuf>)> {
        let ordinary = |p: &Path| {
            p.is_absolute()
                && !self.providers.iter().any(|s| p.starts_with(&s.root))
                && !self.exports.iter().any(|d| p.starts_with(d.path()))
                && !self.tabs.iter().any(|b| {
                    b.nested.is_some()
                        && b.index
                            .location
                            .parent()
                            .is_some_and(|dir| p.starts_with(dir))
                })
        };
        let source = paths.iter().find(|p| ordinary(p));
        let parent = source
            .and_then(|p| p.parent())
            .or_else(|| self.local_dir())
            .or_else(|| self.local.as_ref().map(|b| b.index.location.as_path()))
            .filter(|dir| ordinary(dir));
        let stem = match source {
            Some(path) if paths.len() == 1 && path.is_dir() => path.file_name(),
            Some(path) if paths.len() == 1 => path.file_stem(),
            Some(_) => parent.and_then(Path::file_name),
            None => None,
        }
        .and_then(|s| s.to_str())
        .filter(|s| component(s).is_ok())
        .unwrap_or("新建压缩包");
        for n in 1..=10_000 {
            cancel.check()?;
            let name = if n == 1 {
                format!("{stem}.zip")
            } else {
                format!("{stem} ({n}).zip")
            };
            if self
                .tabs
                .iter()
                .any(|t| t.title().eq_ignore_ascii_case(&name))
                || parent.is_some_and(|dir| fs::symlink_metadata(dir.join(&name)).is_ok())
            {
                continue;
            }
            return Ok((name, parent.map(Path::to_owned)));
        }
        Err("请先清理同名文件或更换目录".into())
    }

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
