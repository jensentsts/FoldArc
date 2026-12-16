use super::*;
use std::{fs, io::Write};

#[derive(Clone)]
pub(super) struct Nested {
    pub origin: Place,
    pub address: String,
    pub depth: usize,
    _dir: Arc<tempfile::TempDir>,
}
impl Book {
    pub(super) fn address(&self) -> String {
        self.nested.as_ref().map_or_else(
            || self.index.location.to_string_lossy().into_owned(),
            |n| n.address.clone(),
        )
    }
    pub(super) fn export_file(&self, id: usize, path: &Path, c: &Cancel) -> Result<()> {
        if self.index.is_dir(id) || self.index.size(id) > 8 << 30 {
            return Err("请选择 8 GiB 以内的单个文件，较大文件请使用解压到".into());
        }
        let mut f = fs::File::create_new(path)?;
        if let Some(d) = &self.draft {
            d.write_member(self.index.info(id).ordinal, &mut f, &self.password, c)?;
        } else {
            self.index.write_member(id, &mut f, &self.password, c)?;
        }
        f.flush()?;
        c.check()
    }
}
impl Session {
    pub(super) fn member(&mut self, id: usize, password: &str, c: &Cancel) -> Result<()> {
        let b = self.active().ok_or("请打开压缩包")?;
        if id >= b.index.len() {
            return Err("条目已变化".into());
        }
        let leaf = b.index.name(id);
        foldarc_core::archive::component(leaf)?;
        let name = Path::new(leaf);
        let nested = Format::from_path(name).is_some() && !Format::document(name);
        let depth = b.nested.as_ref().map_or(1, |n| n.depth + 1);
        if nested && depth > 12 {
            return Err("嵌套超过 12 层，请先保存到本地".into());
        }
        let address = format!("{}!/{}", b.address(), b.index.relative(id));
        let origin = Place::Archive(b.id, b.index.relative(b.index.info(id).parent));
        if nested
            && !b.dirty
            && let Some(previous) = self
                .tabs
                .iter()
                .find(|t| t.nested.as_ref().is_some_and(|n| n.address == address))
        {
            return self.jump(
                Place::Archive(previous.id, previous.index.relative(previous.dir)),
                c,
            );
        }
        let work = Arc::new(tempfile::Builder::new().prefix("FoldArc-view-").tempdir()?);
        let path = work.path().join(leaf);
        if !nested {
            let ext = name
                .extension()
                .unwrap_or_default()
                .to_string_lossy()
                .to_ascii_lowercase();
            if !matches!(
                ext.as_str(),
                "txt"
                    | "md"
                    | "log"
                    | "csv"
                    | "xml"
                    | "json"
                    | "png"
                    | "jpg"
                    | "jpeg"
                    | "bmp"
                    | "gif"
                    | "webp"
                    | "tif"
                    | "tiff"
                    | "pdf"
                    | "docx"
                    | "xlsx"
                    | "pptx"
                    | "odt"
                    | "ods"
                    | "mp3"
                    | "mp4"
                    | "mkv"
                    | "wav"
                    | "flac"
                    | "avi"
            ) {
                return Err("此类型请先解压到本地，再自行打开".into());
            }
        }
        b.export_file(id, &path, c)?;
        if nested {
            let catalog = Catalog::open(&path, password, c)?;
            self.next += 1;
            let mut tab = Book::new(self.next, catalog, password.into())?;
            tab.nested = Some(Nested {
                origin,
                address,
                depth,
                _dir: work,
            });
            self.tabs.push(tab);
            self.jump(Place::Archive(self.next, String::new()), c)
        } else {
            let mut perm = fs::metadata(&path)?.permissions();
            perm.set_readonly(true);
            fs::set_permissions(&path, perm)?;
            self.book()?.pick(id, false, false)?;
            self.exports.push(work);
            self.open_external = Some(path);
            Ok(())
        }
    }
    pub(super) fn follow(&mut self, address: &str, password: &str, c: &Cancel) -> Result<()> {
        let mut parts = address.split("!/");
        let path = parts.next().ok_or("路径为空")?;
        if let Some(t) = self.tabs.iter().find(|t| t.address() == path) {
            self.jump(Place::Archive(t.id, String::new()), c)?;
        } else {
            self.open(Path::new(path), password, c)?;
        }
        let mut rest = parts.peekable();
        while let Some(part) = rest.next() {
            let b = self.book()?;
            if rest.peek().is_none()
                && let Some(dir) = b.index.directory(part)
            {
                b.change_dir(dir)?;
                self.place = Place::Archive(b.id, b.index.relative(dir));
            } else {
                let (parent, leaf) = part.rsplit_once('/').unwrap_or(("", part));
                let folder = b.index.directory(parent).ok_or("找不到包内目录")?;
                let id = *b
                    .index
                    .children(folder)
                    .iter()
                    .find(|&&id| b.index.name(id) == leaf && !b.index.is_dir(id))
                    .ok_or("找不到包内文件")?;
                if !Format::from_path(Path::new(leaf))
                    .is_some_and(|_| !Format::document(Path::new(leaf)))
                {
                    return Err("此路径不是压缩包".into());
                }
                self.member(id, password, c)?;
            }
        }
        Ok(())
    }
    // Prefer stable insertion next to the first close match. No comparison
    // with unrelated bare file names or temporary paths.
    pub(super) fn insert_tab(&mut self, tab: Book) {
        let shape = |book: &Book| {
            let mut values = BTreeSet::new();
            for i in 0..book.index.len().min(4096) {
                if book.index.is_dir(i) {
                    let name = book.index.relative(i);
                    let tail = name.split_once('/').map_or(name.as_str(), |v| v.1);
                    values.insert(tail.to_lowercase());
                    if values.len() == 128 {
                        break;
                    }
                }
            }
            values
        };
        let names = shape(&tab);
        if names.len() >= 2 {
            let mut best = None;
            for (i, b) in self.tabs.iter().enumerate().rev() {
                let other = shape(b);
                let common = names.intersection(&other).count();
                let score = 100 * common / (names.len() + other.len() - common);
                if score >= 70 && best.is_none_or(|(_, s)| score > s) {
                    best = Some((i + 1, score));
                }
            }
            if let Some((i, _)) = best {
                self.tabs.insert(i, tab);
                return;
            }
        }
        self.tabs.push(tab);
    }
}
