use super::*;
use crate::preferences::cache::{self, Kind};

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
        Self::transfer_export(&mut self.exports, |root| {
            b.export_selection(root, 2 << 30, c)
        })
    }

    /// A workspace node denotes the entire book, regardless of the last selection
    /// in its file list. Never publish a draft to its proposed save destination.
    pub fn outbound_root(&mut self, cmd: &Command, c: &Cancel) -> Result<Vec<PathBuf>> {
        c.check()?;
        let book = self
            .tabs
            .iter()
            .find(|b| b.id == cmd.id)
            .ok_or("此标签已关闭")?;
        if let Some(dir) = &book.pinned {
            return Ok(vec![dir.clone()]);
        }
        book.require_review()?;
        if book.index.location.is_absolute() && !book.dirty {
            book.index.unchanged()?;
            return Ok(book.index.source_files());
        }
        if cmd.confirmed || cmd.allow_plaintext {
            return Err("复制压缩包不能覆盖原件或取消加密".into());
        }
        let name = if cmd.value.is_empty() {
            book.index
                .location
                .file_name()
                .and_then(|s| s.to_str())
                .ok_or("请指定压缩包名称")?
        } else {
            &cmd.value
        };
        foldarc_core::archive::component(name)?;
        Self::transfer_export(&mut self.exports, |root| {
            let snapshot = book.write_archive(&root.join(name), cmd, c)?;
            c.check()?;
            Ok(snapshot.source_files())
        })
    }

    fn transfer_export(
        exports: &mut Vec<Arc<tempfile::TempDir>>,
        write: impl FnOnce(&Path) -> Result<Vec<PathBuf>>,
    ) -> Result<Vec<PathBuf>> {
        let tmp = Arc::new(cache::work(Kind::Transfer)?);
        let paths = write(tmp.path())?;
        cache::completed(&tmp, Kind::Transfer);
        exports.push(tmp);
        Ok(paths)
    }

    pub(super) fn load_shelf(&mut self, key: &str, keep: bool, cancel: &Cancel) -> Result<()> {
        let spec = self
            .providers
            .iter()
            .find(|s| s.id == key)
            .ok_or("此插件已关闭或卸载")?;
        let mut listing = spec.list()?;
        listing.observe_references(cancel)?;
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
            .find(|s| s.id == key)
            .ok_or("请先启用收集插件")?;
        if spec.history() {
            // Only explicit Shell paths or saved tabs. Never export an archive
            // selection into a temporary directory to build a history entry.
            let paths = &cmd.paths;
            if paths.is_empty() || paths.len() > 50_000 {
                return Err("请选择有效的文件或目录".into());
            }
            let mut blocked = vec![cache::root(), spec.root.clone()];
            blocked.extend(self.exports.iter().map(|d| d.path().to_owned()));
            let roots: Vec<_> = blocked
                .iter()
                .filter_map(|p| p.canonicalize().ok())
                .collect();
            let mut data = String::new();
            for path in paths {
                c.check()?;
                let text = path
                    .to_str()
                    .filter(|s| path.is_absolute() && !s.contains(['\r', '\n', '\0']))
                    .ok_or("无效的文件路径")?;
                let actual = path.canonicalize()?;
                if blocked.iter().any(|p| path.starts_with(p))
                    || roots.iter().any(|p| actual.starts_with(p))
                {
                    return Err("临时文件请先保存到本地，再加入剪切板历史".into());
                }
                if !data.is_empty() {
                    data.push_str("\r\n");
                }
                if data.len() + text.len() > 32 << 20 {
                    return Err("记录超出剪切板容量".into());
                }
                data.push_str(text);
            }
            c.check()?;
            let stamp = std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)?
                .as_millis();
            spec.capture(
                &format!("文件位置 {stamp}.txt"),
                "file",
                "文件位置",
                &format!("{} 个项目", paths.len()),
                data.as_bytes(),
            )?;
            self.status = "已加入剪切板历史".into();
            if matches!(&self.place, Place::Shelf(id) if id == key) {
                self.load_shelf(key, true, c)?;
            }
            return Ok(());
        }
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
                work = cache::work(Kind::Transfer)?;
                (
                    b.export_selection(work.path(), u64::from(spec.mib) << 20, c)?,
                    true,
                )
            }
        };
        let count = spec.import(&paths, volatile, c)?;
        self.status = format!("已放入{}  ·  {count} 项", spec.name);
        if matches!(&self.place,Place::Shelf(id) if id==key) {
            self.load_shelf(key, true, c)?;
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

#[test]
fn drop_history_paths() -> Result<()> {
    let dir = tempfile::tempdir()?;
    let one = dir.path().join("资料 A.zip");
    let two = dir.path().join("B");
    std::fs::write(&one, b"unchanged")?;
    std::fs::create_dir(&two)?;
    let mut state = Session::default();
    let spec = Shelf {
        id: "clipboard".into(),
        name: "剪切板".into(),
        root: dir.path().join("shelves/clipboard"),
        mib: 64,
        days: 7,
        storage: 1,
    };
    let mut cmd = Command::new("intoShelf");
    cmd.value = spec.id.clone();
    cmd.paths = vec![one.clone(), two.clone()];
    let c = Cancel::default();
    assert!(state.deposit(&cmd, &c).is_err());
    state.providers = Arc::new(vec![spec.clone()]);
    state.deposit(&cmd, &c)?;
    let list = spec.list()?;
    assert_eq!(list.list.len(), 1);
    let item = list.entry(0)?;
    assert_eq!(item.kind(), "file");
    assert_eq!(item.format(), "文件位置");
    assert_eq!(
        std::fs::read_to_string(item.source()?)?,
        format!("{}\r\n{}", one.display(), two.display())
    );
    let exported = Arc::new(tempfile::tempdir()?);
    state.exports.push(exported.clone());
    for invalid in [
        item.source()?,
        PathBuf::from("relative"),
        dir.path().join("missing"),
        exported.path().to_owned(),
    ] {
        cmd.paths = vec![one.clone(), invalid];
        assert!(state.deposit(&cmd, &c).is_err());
    }
    assert_eq!(spec.list()?.list.len(), 1);
    assert_eq!(std::fs::read(one)?, b"unchanged");
    Ok(())
}
