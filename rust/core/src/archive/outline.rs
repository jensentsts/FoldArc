//! Read-only, bounded table of contents for the preview pane. IDs in this
//! table never address a workspace, extraction target, or shell command.
use crate::catalog::{Cancel, Format, Result, Stamp};
use crate::{name::natural, rar, stream};
use sevenz_rust2::{ArchiveReader, Password};
use std::{
    cmp::Reverse,
    collections::HashMap,
    fs::File,
    io::{self, BufReader, Cursor, Read, Seek, SeekFrom},
    path::Path,
    time::{Duration, Instant},
};
use zip::unstable::read::ZipIterable;

const MAX_NODES: usize = 32768;
const MAX_NAMES: usize = 12 << 20;
const ZIP_BUDGET: usize = 12 << 20;
const OTHER_BUDGET: usize = 32 << 20;

#[derive(Default, Debug)]
pub struct Entry {
    pub name: String,
    pub parent: usize,
    pub directory: bool,
    pub bytes: u64,
    pub packed: Option<u64>,
    pub modified: Option<u64>,
    pub local_date: Option<zip::DateTime>,
    children: Vec<usize>,
    ranked: Vec<usize>,
}
impl Entry {
    pub fn children(&self, by_size: bool) -> &[usize] {
        if by_size && !self.ranked.is_empty() {
            &self.ranked
        } else {
            &self.children
        }
    }
}

#[derive(Debug)]
pub struct Index {
    // Root is always at zero. Do not expose a partial catalog as a normal
    // Catalog. In particular it cannot be edited, extracted or saved.
    pub entries: Vec<Entry>,
    pub partial: bool,
}
impl Index {
    pub fn open(path: &Path, kind: Format, cancel: &Cancel) -> Result<Self> {
        let mut builder = Builder::new(cancel);
        builder.check()?;
        let stamp = Stamp::read(path)?;
        match kind {
            Format::Iso | Format::Ar | Format::Cpio => {
                if stamp.size > OTHER_BUDGET as u64 {
                    return Err("双击打开大型容器".into());
                }
                for item in crate::containers::list(path, kind, cancel)? {
                    if !builder.add(&item.name, item.dir, item.size, Some(item.size), None, None)? {
                        break;
                    }
                }
            }
            Format::Tar(Some(codec)) => {
                if stamp.size > OTHER_BUDGET as u64 {
                    return Err("双击打开大型压缩包".into());
                }
                let input = stream::reader(path, Some(codec))?;
                let reader = builder.limit(input, 64 << 20);
                builder.tar(tar::Archive::new(reader).entries()?)?;
            }
            _ => builder.scan(File::open(path)?, kind)?,
        }
        if Stamp::read(path)? != stamp {
            return Err("文件已更改，请刷新".into());
        }
        builder.finish()
    }

    pub fn from_bytes(bytes: Vec<u8>, kind: Format, cancel: &Cancel) -> Result<Self> {
        let mut builder = Builder::new(cancel);
        builder.check()?;
        builder.scan(Cursor::new(bytes), kind)?;
        builder.finish()
    }
}

struct Builder {
    nodes: Vec<Entry>,
    folders: HashMap<(usize, String), usize>,
    names: usize,
    count: usize,
    partial: bool,
    deadline: Instant,
    cancel: Cancel,
}

impl Builder {
    fn new(cancel: &Cancel) -> Self {
        Self {
            nodes: vec![Entry {
                directory: true,
                ..Default::default()
            }],
            folders: HashMap::new(),
            names: 0,
            count: 0,
            partial: false,
            deadline: Instant::now() + Duration::from_secs(2),
            cancel: cancel.clone(),
        }
    }
    fn check(&self) -> Result<()> {
        self.cancel.check()?;
        if Instant::now() >= self.deadline {
            return Err("预览超时，请双击打开压缩包".into());
        }
        Ok(())
    }
    fn limit<R>(&self, reader: R, left: usize) -> Limited<R> {
        Limited {
            reader,
            left,
            cancel: self.cancel.clone(),
            deadline: self.deadline,
        }
    }

    fn scan<R: Read + Seek + Send + 'static>(&mut self, source: R, kind: Format) -> Result<()> {
        let mut source = source;
        let kind = if matches!(kind, Format::Zip | Format::Rar | Format::SevenZip) {
            let mut header = [0; 8];
            let n = source.read(&mut header)?;
            source.rewind()?;
            Format::container_header(&header[..n]).unwrap_or(kind)
        } else {
            kind
        };
        let max = if kind == Format::Zip {
            ZIP_BUDGET
        } else {
            OTHER_BUDGET
        };
        let input = BufReader::with_capacity(64 << 10, self.limit(source, max));
        match kind {
            Format::Zip => {
                let mut zip = ZipIterable::try_new(input, zip::read::Config::default())?;
                for item in zip.files()? {
                    let item = item?;
                    let raw = item.name_raw();
                    let name = if std::str::from_utf8(raw).is_err() {
                        encoding_rs::GB18030
                            .decode_without_bom_handling_and_without_replacement(raw)
                            .unwrap_or(item.name()?)
                    } else {
                        item.name()?
                    };
                    if !self.add(
                        &name,
                        item.is_dir(),
                        item.size(),
                        Some(item.compressed_size()),
                        None,
                        item.last_modified(),
                    )? {
                        break;
                    }
                }
            }
            Format::SevenZip => {
                let archive =
                    ArchiveReader::new_with_memory_limit(input, Password::empty(), 32 * 1024)?;
                for item in &archive.archive().files {
                    let modified = if item.has_last_modified_date {
                        u64::from(item.last_modified_date)
                            .checked_sub(u64::from(sevenz_rust2::NtTime::UNIX_EPOCH))
                            .map(|t| t / 10_000_000)
                    } else {
                        None
                    };
                    if !self.add(
                        &item.name,
                        item.is_directory,
                        item.size,
                        None,
                        modified,
                        None,
                    )? {
                        break;
                    }
                }
            }
            Format::Rar => {
                let options = rar::options("")
                    .with_max_header_count(MAX_NODES as u64 + 16)
                    .with_max_header_bytes(OTHER_BUDGET as u64)
                    .with_max_reader_workspace_bytes(OTHER_BUDGET as u64);
                let archive = rars::ArchiveReader::read_reader_with_options(input, options)?;
                for entry in archive.members() {
                    let m = entry.meta;
                    if !self.add(
                        &String::from_utf8_lossy(&m.name),
                        m.is_directory,
                        m.unpacked_size,
                        Some(m.packed_size),
                        None,
                        None,
                    )? {
                        break;
                    }
                }
            }
            Format::Tar(None) => self.tar(tar::Archive::new(input).entries_with_seek()?)?,
            _ => return Err("双击打开压缩包".into()),
        }
        Ok(())
    }

    fn tar<R: Read>(&mut self, entries: tar::Entries<'_, R>) -> Result<()> {
        for entry in entries {
            let entry = entry?;
            let path = entry.path_bytes();
            if !self.add(
                &String::from_utf8_lossy(&path),
                entry.header().entry_type().is_dir(),
                entry.size(),
                None,
                entry.header().mtime().ok(),
                None,
            )? {
                break;
            }
        }
        Ok(())
    }

    fn add(
        &mut self,
        path: &str,
        directory: bool,
        bytes: u64,
        packed: Option<u64>,
        modified: Option<u64>,
        local_date: Option<zip::DateTime>,
    ) -> Result<bool> {
        self.check()?;
        self.count += 1;
        self.names += path.len();
        if self.count > MAX_NODES || self.names > MAX_NAMES {
            self.partial = true;
            return Ok(false);
        }
        if path.len() > 4096 || path.starts_with(['/', '\\']) {
            self.partial = true;
            return Ok(true);
        }
        let parts: Vec<_> = path
            .split(['/', '\\'])
            .filter(|p| !p.is_empty() && *p != ".")
            .collect();
        if parts.len() > 65 || parts.contains(&"..") {
            self.partial = true;
            return Ok(true);
        }
        let mut parent = 0;
        for (i, part) in parts.iter().enumerate() {
            let dir = directory || i + 1 < parts.len();
            let key = (parent, part.to_string());
            if dir && let Some(&id) = self.folders.get(&key) {
                parent = id;
                continue;
            }
            if self.nodes.len() >= MAX_NODES {
                self.partial = true;
                return Ok(false);
            }
            let id = self.nodes.len();
            let name = part.chars().map(|c| {
                if c.is_control() || matches!(c, '\u{061c}'|'\u{200e}'|'\u{200f}'|'\u{202a}'..='\u{202e}'|'\u{2066}'..='\u{2069}') {
                    '\u{fffd}'
                } else { c }
            }).collect();
            let mut node = Entry {
                name,
                parent,
                directory: dir,
                ..Default::default()
            };
            if dir {
                self.folders.insert(key, id);
            } else {
                node.bytes = bytes;
                node.packed = packed;
                node.modified = modified;
                node.local_date = local_date;
            }
            self.nodes[parent].children.push(id);
            self.nodes.push(node);
            parent = id;
        }
        Ok(true)
    }

    fn finish(mut self) -> Result<Index> {
        self.check()?;
        for i in (1..self.nodes.len()).rev() {
            let parent = self.nodes[i].parent;
            self.nodes[parent].bytes = self.nodes[parent]
                .bytes
                .checked_add(self.nodes[i].bytes)
                .ok_or("目录大小超出范围")?;
        }
        for i in 0..self.nodes.len() {
            if self.nodes[i].children.len() < 2 {
                continue;
            }
            self.check()?;
            let mut ids = std::mem::take(&mut self.nodes[i].children);
            ids.sort_by(|&a, &b| {
                let (a, b) = (&self.nodes[a], &self.nodes[b]);
                b.directory
                    .cmp(&a.directory)
                    .then_with(|| natural(a.name.as_bytes(), b.name.as_bytes()))
            });
            let mut ranked = ids.clone();
            ranked.sort_by_key(|&id| Reverse(self.nodes[id].bytes));
            self.nodes[i].children = ids;
            self.nodes[i].ranked = ranked;
        }
        self.check()?;
        Ok(Index {
            entries: self.nodes,
            partial: self.partial,
        })
    }
}

struct Limited<R> {
    reader: R,
    left: usize,
    cancel: Cancel,
    deadline: Instant,
}

impl<R> Limited<R> {
    fn check(&self) -> io::Result<()> {
        if self.cancel.check().is_err() || Instant::now() >= self.deadline {
            // Never return Interrupted: read_exact would retry indefinitely.
            return Err(io::Error::other("预览中止"));
        }
        Ok(())
    }
}
impl<R: Read> Read for Limited<R> {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        self.check()?;
        if self.left == 0 && !buf.is_empty() {
            return Err(io::Error::other("目录过大，请双击打开压缩包"));
        }
        let n = buf.len().min(self.left);
        let used = self.reader.read(&mut buf[..n])?;
        self.left -= used;
        Ok(used)
    }
}
impl<R: Seek> Seek for Limited<R> {
    fn seek(&mut self, pos: SeekFrom) -> io::Result<u64> {
        self.check()?;
        self.reader.seek(pos)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::pack::{Draft, Save};
    use std::fs;

    #[test]
    fn archive_previews_agree_with_contents() -> Result<()> {
        let temp = tempfile::tempdir()?;
        let dir = temp.path().join("资料");
        fs::create_dir_all(dir.join("空目录"))?;
        fs::write(dir.join("页10.txt"), b"123456")?;
        fs::write(dir.join("页2.txt"), b"abc")?;
        let cancel = Cancel::default();
        let mut draft = Draft::default();
        draft.add("", &[dir], &cancel)?;
        for ext in ["zip", "7z", "rar", "tar", "tar.gz", "iso"] {
            let path = temp.path().join(format!("文件.{ext}"));
            draft.save(&path, Save::default(), &cancel)?;
            let kind = Format::from_path(&path).unwrap();
            let outline = Index::open(&path, kind, &cancel)?;
            assert!(!outline.partial);
            let nodes = &outline.entries;
            assert_eq!(nodes[0].bytes, 9, "{ext}");
            let folder = &nodes[nodes[0].children(false)[0]];
            let ordered = |usage| {
                folder
                    .children(usage)
                    .iter()
                    .map(|&i| nodes[i].name.as_str())
                    .collect::<Vec<_>>()
            };
            assert_eq!(ordered(false), ["空目录", "页2.txt", "页10.txt"], "{ext}");
            assert_eq!(ordered(true), ["页10.txt", "页2.txt", "空目录"], "{ext}");
            if kind == Format::Rar {
                let alias = temp.path().join("mislabelled.zip");
                fs::copy(&path, &alias)?;
                assert_eq!(Format::detect(&alias)?, Format::Rar);
                let mismatched = Index::open(&alias, Format::Zip, &cancel)?;
                assert_eq!(mismatched.entries[0].bytes, 9);
                assert_eq!(
                    Index::from_bytes(fs::read(&alias)?, Format::Zip, &cancel)?.entries[0].bytes,
                    9
                );
                crate::catalog::Catalog::open(&alias, "", &cancel)?.verify("", &cancel)?;
            }
            if kind == Format::Zip {
                let nested = Index::from_bytes(fs::read(&path)?, kind, &cancel)?;
                assert_eq!(nested.entries[0].bytes, 9);
            }
        }
        Ok(())
    }

    #[test]
    fn unsafe_paths_are_hidden_and_limits_cannot_silently_wrap() -> Result<()> {
        let cancel = Cancel::default();
        let mut b = Builder::new(&cancel);
        b.add("a/../secret", false, 9, None, None, None)?;
        b.add("ok\\file\u{202e}.txt", false, 7, None, None, None)?;
        let index = b.finish()?;
        assert!(index.partial);
        assert_eq!(index.entries[0].bytes, 7);
        assert_eq!(index.entries[2].name, "file�.txt");
        let mut b = Builder::new(&cancel);
        b.add("one", false, u64::MAX, None, None, None)?;
        b.add("two", false, 1, None, None, None)?;
        assert!(b.finish().is_err());
        let mut b = Builder::new(&cancel);
        b.count = MAX_NODES;
        assert!(!b.add("overflow", false, 1, None, None, None)?);
        assert!(b.finish()?.partial);
        cancel.stop();
        assert!(Index::from_bytes(vec![], Format::Zip, &cancel).is_err());
        Ok(())
    }
}
