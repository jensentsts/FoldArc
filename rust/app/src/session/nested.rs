use super::*;
use crate::preferences::cache::{self, Kind};
use std::{fs, io::Write};

#[derive(Clone)]
pub(super) struct Nested {
    pub origin: Place,
    outer_file: PathBuf,
    pub address: String,
    pub depth: usize,
    _dir: Arc<tempfile::TempDir>,
}
impl Book {
    pub(super) fn output_file(&self) -> &Path {
        self.nested
            .as_ref()
            .map_or(&self.index.location, |n| &n.outer_file)
    }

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
        let kind = if nested { Kind::Nested } else { Kind::Preview };
        let work = Arc::new(cache::work(kind)?);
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
            let outer_file = b.output_file().to_owned();
            let catalog = Catalog::open(&path, password, c)?;
            self.next += 1;
            let mut tab = Book::new(self.next, catalog, password.into())?;
            cache::completed(&work, kind);
            tab.nested = Some(Nested {
                origin,
                outer_file,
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
            cache::completed(&work, kind);
            self.exports.push(work);
            self.open_external = Some(path);
            Ok(())
        }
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
