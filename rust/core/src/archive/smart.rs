use super::*;

// Go's unused() inserts the number before the last suffix, even for folders.
fn unused(base: &Path, name: &str) -> Result<PathBuf> {
    component(name)?;
    let (stem, ext) = name.split_at(name.rfind('.').unwrap_or(name.len()));
    for n in 1..10000 {
        let path = if n == 1 {
            base.join(name)
        } else {
            base.join(format!("{stem} ({n}){ext}"))
        };
        match path.symlink_metadata() {
            Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(path),
            Err(e) => return Err(e.into()),
            Ok(_) => {}
        }
    }
    Err("目标重名过多".into())
}

impl Catalog {
    fn smart_root(&self) -> usize {
        match self.children(ROOT) {
            [id] => *id,
            _ => ROOT,
        }
    }

    pub fn smart_preview(&self) -> (&str, &'static str) {
        let root = self.smart_root();
        if root == ROOT {
            (crate::formats::stem(self.stream_path()), "归入同名文件夹")
        } else if self.is_dir(root) {
            (self.name(root), "保留单层目录")
        } else {
            (self.name(root), "直接解出文件")
        }
    }

    // Whole archives keep the first directory, even if it was implicit.
    // Explicit selections instead use their deepest common directory.
    fn selected_root(&self, ids: &[usize]) -> Result<usize> {
        if ids.iter().any(|&id| id >= self.len()) {
            return Err("选择失效".into());
        }
        match ids {
            [] => Ok(self.smart_root()),
            [id] => Ok(*id),
            [first, rest @ ..] => {
                // The builder always allocates parents before children. Walk the
                // newer node up until both paths meet (ROOT is a sentinel).
                let mut common = *first;
                for &id in rest {
                    let mut other = id;
                    while common != other {
                        if common == ROOT || other == ROOT {
                            return Ok(ROOT);
                        }
                        if common > other {
                            common = self.info(common).parent;
                        } else {
                            other = self.info(other).parent;
                        }
                    }
                }
                Ok(common)
            }
        }
    }

    pub fn smart_extract(
        &self,
        parent: &Path,
        selected: &[usize],
        password: &str,
        cancel: &Cancel,
    ) -> Result<PathBuf> {
        cancel.check()?;
        if matches!(self.format, Format::Folder | Format::Draft) {
            return Err("需要已保存的压缩包".into());
        }
        if self.is_empty() {
            return Err("没有可解压的条目".into());
        }
        let root = self.selected_root(selected)?;
        let name = if root == ROOT {
            crate::formats::stem(self.stream_path())
        } else {
            self.name(root)
        };
        let dest = unused(parent, name)?;
        if self.is_dir(root) {
            self.extract_tree(&dest, selected, password, cancel, root)?;
        } else {
            if self.size(root) > MAX_EXPANDED {
                return Err("展开数据超过 256 GiB".into());
            }
            let mut file = tempfile::NamedTempFile::new_in(parent)?;
            self.write_member(root, file.as_file_mut(), password, cancel)?;
            if let Some(timestamp) = self.info(root).modified
                && let Some(time) =
                    std::time::UNIX_EPOCH.checked_add(std::time::Duration::from_secs(timestamp))
            {
                let _ = file.as_file().set_modified(time);
            }
            cancel.check()?;
            file.persist_noclobber(&dest)?;
        }
        Ok(dest)
    }
}
