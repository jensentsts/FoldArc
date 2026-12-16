use super::*;

impl Session {
    /// Native copy and drag share all validation and materialization. A
    /// temporary export is owned by the session until the receiving app has
    /// finished reading it. It can never point back into the archive.
    pub fn outbound(&mut self, row: Option<usize>, c: &Cancel) -> Result<Vec<PathBuf>> {
        let mut b = self.active().ok_or("没有可复制的项目")?.clone();
        if let Some(id) = row
            && !b.selected.contains(&id)
        {
            if !b.order.contains(&id) {
                return Err("条目已更改".into());
            }
            b.pick(id, false, false)?;
        }
        if b.selected.is_empty() {
            return Err("请先选择要复制的项目".into());
        }
        if let Some(l) = &b.listing {
            return b.selected.iter().map(|&id| l.entry(id)?.source()).collect();
        }
        if b.index.format == Format::Folder {
            return self.selected_paths();
        }
        let tmp = Arc::new(
            tempfile::Builder::new()
                .prefix("FoldArc-export-")
                .tempdir()?,
        );
        let paths = b.export_selection(tmp.path(), 2 << 30, c)?;
        self.exports.push(tmp);
        Ok(paths)
    }

    pub(super) fn load_shelf(&mut self, key: &str, keep: bool) -> Result<()> {
        let spec = self
            .providers
            .iter()
            .find(|s| s.id == key)
            .ok_or("此插件已关闭或卸载")?;
        let listing = spec.list()?;
        let mut b = Book::new(0, listing.catalog()?, String::new())?;
        b.listing = Some(Arc::new(listing));
        b.locked = false;
        if keep && let Some(old) = &self.collection {
            b.kind.clone_from(&old.kind);
            b.days = old.days;
            b.query.clone_from(&old.query);
            b.sort = old.sort;
            b.desc = old.desc;
        }
        b.update(true)?;
        self.collection = Some(b);
        Ok(())
    }

    pub(super) fn deposit(&mut self, cmd: &Command, c: &Cancel) -> Result<()> {
        let key = if cmd.value.is_empty() {
            "station"
        } else {
            cmd.value.as_str()
        };
        let spec = self
            .providers
            .iter()
            .find(|s| s.id == key && !s.history())
            .ok_or("请先启用收集插件")?;
        let work;
        let (paths, volatile) = if !cmd.paths.is_empty() {
            (cmd.paths.clone(), false)
        } else {
            let b = self.active().ok_or("请先选择项目")?;
            if b.index.format == Format::Folder {
                (self.selected_paths()?, b.listing.is_some())
            } else if b.selected.is_empty() {
                if b.dirty || !b.index.location.is_absolute() {
                    return Err("请先保存压缩包，或选中要放入的文件".into());
                }
                (vec![b.index.location.clone()], b.nested.is_some())
            } else {
                if spec.storage == 2 {
                    return Err("包内文件需要保存副本，请先切换中转站模式".into());
                }
                work = tempfile::Builder::new()
                    .prefix("FoldArc-collect-")
                    .tempdir()?;
                (
                    b.export_selection(work.path(), u64::from(spec.mib) << 20, c)?,
                    true,
                )
            }
        };
        let count = spec.import(&paths, volatile, c)?;
        self.status = format!("已放入{}  ·  {count} 项", spec.name);
        if matches!(&self.place,Place::Shelf(id) if id==key) {
            self.load_shelf(key, true)?;
        }
        Ok(())
    }
}

impl Book {
    // Extract just the selected roots, retaining their directory structure.
    // All names are validated before they become host paths. A search may
    // select a parent as well as some of its descendants.
    pub(super) fn export_selection(
        &self,
        root: &Path,
        mut left: u64,
        c: &Cancel,
    ) -> Result<Vec<PathBuf>> {
        let mut result = Vec::new();
        let mut pending = Vec::new();
        for &id in self.selected.iter() {
            let mut parent = self.index.info(id).parent;
            while parent != ROOT && !self.selected.contains(&parent) {
                parent = self.index.info(parent).parent;
            }
            if parent != ROOT {
                continue;
            }
            let name = self.index.name(id);
            foldarc_core::archive::component(name)?;
            let path = root.join(name);
            result.push(path.clone());
            pending.push((id, path));
        }
        while let Some((id, path)) = pending.pop() {
            c.check()?;
            if self.index.is_dir(id) {
                std::fs::create_dir(&path)?;
                for &child in self.index.children(id) {
                    let name = self.index.name(child);
                    foldarc_core::archive::component(name)?;
                    pending.push((child, path.join(name)));
                }
            } else {
                left = left
                    .checked_sub(self.index.size(id))
                    .ok_or("所选文件超过容量限制")?;
                self.export_file(id, &path, c)?;
            }
        }
        Ok(result)
    }
}
