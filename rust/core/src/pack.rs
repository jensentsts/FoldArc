//! Pending edits reference their inputs. No file is written before save.
//! A failed or cancelled operation cannot replace an existing archive.
mod iso;
#[path = "rar_external.rs"]
mod rar_external;
mod zip_update;
mod zip_write;
use crate::archive::{component, copy_checked, member_path};
use crate::catalog::{Builder, Cancel, Catalog, Format, Info, MAX_ITEMS, ROOT, Result, Stamp};
use crate::{formats, rar, stream::Stream};
use sevenz_rust2::{
    ArchiveEntry, ArchiveWriter, EncoderMethod, Password,
    encoder_options::{AesEncoderOptions, Lzma2Options},
};
use std::collections::{HashMap, HashSet};
use std::fs::{self, File};
use std::io::{self, BufReader, BufWriter, Read, Write};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use zip::{AesMode, CompressionMethod, ZipWriter, write::SimpleFileOptions};

#[derive(Clone, Debug)]
enum Source {
    Disk(PathBuf, Stamp),
    Member(usize),
    Empty,
    Template(&'static [u8]),
}

#[derive(Clone, Debug)]
struct Item {
    name: String,
    dir: bool,
    size: u64,
    source: Source,
}

trait SourceReader: io::BufRead + io::Seek {}
impl<T: io::BufRead + io::Seek> SourceReader for T {}

impl Item {
    fn with_input(&self, write: impl FnOnce(&mut dyn SourceReader) -> Result<()>) -> Result<()> {
        match &self.source {
            Source::Disk(path, stamp) if !self.dir => {
                let check = || -> Result<()> {
                    let meta = fs::symlink_metadata(path)?;
                    if !meta.is_file() || Stamp::from_metadata(&meta) != *stamp {
                        return Err(format!("源文件已更改 {}", path.display()).into());
                    }
                    Ok(())
                };
                check()?;
                let capacity = self.size.clamp(1, 64 << 10) as usize;
                let mut reader = BufReader::with_capacity(capacity, File::open(path)?);
                write(&mut reader)?;
                check()
            }
            Source::Template(data) => write(&mut io::Cursor::new(*data)),
            Source::Member(_) => Err("缺少原包".into()),
            Source::Empty | Source::Disk(..) => write(&mut io::empty()),
        }
    }
}

#[derive(Clone, Debug, Default)]
pub struct Draft {
    original: Option<Arc<Catalog>>,
    items: Vec<Item>,
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum Level {
    Store,
    Fast,
    #[default]
    Normal,
    Max,
}

#[derive(Default)]
pub struct Save<'a> {
    pub level: Level,
    pub password: &'a str,
    pub input_password: &'a str,
    pub replace_original: bool,
    /// Only requested for ordinary edits with the original compression settings.
    pub reuse_zip: bool,
    /// Explicit consent is valid for a separate, unencrypted copy only.
    pub allow_plaintext: bool,
}

fn within(name: &str, base: &str) -> bool {
    name == base || name.strip_prefix(base).is_some_and(|s| s.starts_with('/'))
}

impl Draft {
    /// An unlocked draft can point to any readable archive. Only formats we
    /// can safely rewrite are candidates for replacing the source on disk.
    pub fn supports_update(&self) -> bool {
        self.original.as_ref().is_some_and(|c| {
            c.volumes.is_none()
                && matches!(c.format, Format::Zip | Format::Tar(_))
                && Format::from_path(&c.location) == Some(c.format)
                && formats::output(&c.location).is_some()
        })
    }

    pub fn edit(source: Arc<Catalog>) -> Result<Self> {
        if matches!(source.format, Format::Folder | Format::Draft) {
            return Err("只能编辑压缩包".into());
        }
        source.unchanged()?;
        let items = (0..source.len())
            .map(|id| {
                let dir = source.is_dir(id);
                Item {
                    name: source.relative(id),
                    dir,
                    size: if dir { 0 } else { source.size(id) },
                    source: if dir {
                        Source::Empty
                    } else {
                        Source::Member(id)
                    },
                }
            })
            .collect();
        let draft = Self {
            original: Some(source),
            items,
        };
        draft.validate()?;
        Ok(draft)
    }

    fn validate(&self) -> Result<()> {
        if self.items.len() > MAX_ITEMS {
            return Err("待保存条目过多".into());
        }
        let mut names = HashMap::with_capacity(self.items.len());
        let mut length = 0usize;
        for item in &self.items {
            length += item.name.len();
            if length > 128 << 20 {
                return Err("条目名称总长度超出限制".into());
            }
            if names.insert(item.name.as_str(), item.dir).is_some() {
                return Err(format!("存在重名条目，未覆盖 {}", item.name).into());
            }
        }
        for item in &self.items {
            for (i, _) in item.name.match_indices('/') {
                if names.get(&item.name[..i]) == Some(&false) {
                    return Err("不能把文件作为目录使用".into());
                }
            }
        }
        Ok(())
    }

    pub fn catalog(&self, path: &Path) -> Result<Catalog> {
        let mut b = Builder::new(
            path.to_owned(),
            Format::Draft,
            Stamp {
                size: 0,
                modified: None,
            },
        );
        for (ordinal, item) in self.items.iter().enumerate() {
            b.member(
                &item.name,
                item.dir,
                item.size,
                Info {
                    parent: ROOT,
                    ordinal,
                    packed: None,
                    modified: None,
                    encrypted: false,
                },
            )?;
        }
        Ok(b.finish())
    }

    pub fn write_member(
        &self,
        ordinal: usize,
        out: &mut dyn Write,
        password: &str,
        c: &Cancel,
    ) -> Result<()> {
        let item = self.items.get(ordinal).ok_or("条目已失效")?;
        match &item.source {
            Source::Member(id) => self
                .original
                .as_ref()
                .ok_or("缺少原包")?
                .write_member(*id, out, password, c),
            Source::Empty => Ok(()),
            Source::Template(data) => Ok(out.write_all(data)?),
            Source::Disk(path, stamp) => {
                if fs::symlink_metadata(path)?.is_symlink() || Stamp::read(path)? != *stamp {
                    return Err("源文件已变化".into());
                }
                copy_checked(&mut File::open(path)?, out, item.size, c)?;
                if Stamp::read(path)? != *stamp {
                    return Err("读取时源文件已变化".into());
                }
                Ok(())
            }
        }
    }

    pub fn preview(
        &self,
        ordinal: usize,
        limit: usize,
        password: &str,
        cancel: &Cancel,
    ) -> Result<Vec<u8>> {
        let item = self.items.get(ordinal).ok_or("条目已失效")?;
        match &item.source {
            Source::Disk(path, stamp) => {
                if *stamp != Stamp::read(path)? {
                    return Err("源文件已更改".into());
                }
                let mut bytes = Vec::new();
                File::open(path)?
                    .take(limit.min(32 << 20) as u64)
                    .read_to_end(&mut bytes)?;
                Ok(bytes)
            }
            Source::Member(id) => self
                .original
                .as_ref()
                .ok_or("缺少原包")?
                .preview(*id, limit, password, cancel),
            Source::Empty => Ok(Vec::new()),
            Source::Template(data) => Ok(data[..data.len().min(limit)].to_vec()),
        }
    }

    pub fn add(&mut self, folder: &str, paths: &[PathBuf], cancel: &Cancel) -> Result<()> {
        let folder = member_path(folder, true)?;
        let mut stack = Vec::new();
        for path in paths.iter().rev() {
            let path = std::path::absolute(path)?;
            let name = path
                .file_name()
                .and_then(|x| x.to_str())
                .ok_or("无法添加根目录或无效名称")?;
            let entry = if folder.is_empty() {
                name.to_owned()
            } else {
                format!("{folder}/{name}")
            };
            stack.push((path, entry));
        }
        let mut batch = Vec::new();
        let mut bytes = 0;
        while let Some((path, name)) = stack.pop() {
            cancel.check()?;
            let attrs = fs::symlink_metadata(&path)?;
            if !attrs.is_file() && !attrs.is_dir() {
                return Err(format!("不跟随链接或特殊文件 {}", path.display()).into());
            }
            #[cfg(windows)]
            if std::os::windows::fs::MetadataExt::file_attributes(&attrs) & 0x400 != 0 {
                return Err(format!("不跟随重解析点 {}", path.display()).into());
            }
            let dir = attrs.is_dir();
            let name = member_path(&name, dir)?;
            bytes += name.len();
            if bytes > 128 << 20 || self.items.len() + batch.len() + stack.len() >= MAX_ITEMS {
                return Err("待保存条目过多".into());
            }
            if dir {
                let start = stack.len();
                for child in fs::read_dir(&path)? {
                    cancel.check()?;
                    let child = child?;
                    let leaf = child
                        .file_name()
                        .into_string()
                        .map_err(|_| "文件名编码无法显示")?;
                    component(&leaf)?;
                    if stack.len() + batch.len() >= MAX_ITEMS {
                        return Err("待保存条目过多".into());
                    }
                    stack.push((child.path(), format!("{name}/{leaf}")));
                }
                stack[start..].sort_unstable_by(|a, b| b.1.cmp(&a.1));
            }
            let stamp = Stamp::from_metadata(&attrs);
            batch.push(Item {
                name,
                dir,
                size: if dir { 0 } else { stamp.size },
                source: Source::Disk(path, stamp),
            });
        }
        let old = self.items.len();
        self.items.append(&mut batch);
        if let Err(err) = self.validate() {
            self.items.truncate(old);
            return Err(err);
        }
        Ok(())
    }

    pub fn create(&mut self, path: &str, dir: bool) -> Result<()> {
        let name = member_path(path, dir)?;
        if name.is_empty() {
            return Err("名称不能为空".into());
        }
        let data = if dir {
            &[][..]
        } else {
            crate::templates::contents(&name)
        };
        self.items.push(Item {
            name,
            dir,
            size: data.len() as u64,
            source: Source::Template(data),
        });
        if let Err(err) = self.validate() {
            self.items.pop();
            return Err(err);
        }
        Ok(())
    }

    pub fn rename(&mut self, path: &str, leaf: &str) -> Result<()> {
        component(leaf)?;
        let replacement = path
            .rsplit_once('/')
            .map_or_else(|| leaf.to_owned(), |(dir, _)| format!("{dir}/{leaf}"));
        if path == replacement {
            return Ok(());
        }
        if self.items.iter().any(|i| within(&i.name, &replacement)) {
            return Err("此名称已存在".into());
        }
        let changes = self
            .items
            .iter()
            .enumerate()
            .filter(|(_, i)| within(&i.name, path))
            .map(|(id, item)| (id, format!("{}{}", replacement, &item.name[path.len()..])))
            .collect::<Vec<_>>();
        if changes.is_empty() {
            return Err("条目已失效".into());
        }
        let mut old = Vec::new();
        for (id, name) in changes {
            old.push((id, std::mem::replace(&mut self.items[id].name, name)));
        }
        if let Err(e) = self.validate() {
            for (id, name) in old {
                self.items[id].name = name;
            }
            return Err(e);
        }
        Ok(())
    }

    pub fn remove(&mut self, paths: &[String]) {
        let selected = paths.iter().map(String::as_str).collect::<HashSet<_>>();
        self.items.retain(|i| {
            !selected.contains(i.name.as_str())
                && !i
                    .name
                    .match_indices('/')
                    .any(|(j, _)| selected.contains(&i.name[..j]))
        });
    }

    pub fn save(&self, path: &Path, options: Save<'_>, cancel: &Cancel) -> Result<()> {
        cancel.check()?;
        let target = std::path::absolute(path)?;
        let format = Format::from_path(&target).ok_or("不支持此保存格式")?;
        if formats::output(&target).is_none()
            && !matches!(format, Format::Tar(_) | Format::Single(_))
        {
            return Err("此格式仅供浏览，请另存为其他格式".into());
        }
        if !options.password.is_empty() && !matches!(format, Format::Zip | Format::SevenZip) {
            return Err("此格式不支持密码".into());
        }
        if !options.password.is_empty() && self.items.iter().all(|item| item.dir) {
            return Err("没有可加密的文件，请先添加文件".into());
        }
        if matches!(format, Format::Single(_)) && (self.items.len() != 1 || self.items[0].dir) {
            return Err("此格式只能保存单个文件，请选择 TAR 组合格式".into());
        }
        if options.replace_original {
            let original = self.original.as_ref().ok_or("新建时不能覆盖已有文件")?;
            if !self.supports_update() || (0..original.len()).any(|id| original.info(id).encrypted)
            {
                return Err("当前格式或分卷方式需要另存为，请选择新的保存路径".into());
            }
            if original.volumes.is_some()
                || original.location != target
                || original.format != format
                || fs::symlink_metadata(&target)?.is_symlink()
            {
                return Err("只能覆盖已确认的原包".into());
            }
            original.unchanged()?;
        } else if target.try_exists()? {
            return Err("目标已存在，请使用新文件名".into());
        }
        if let Some(c) = &self.original
            && (0..c.len()).any(|id| c.info(id).encrypted)
            && options.password.is_empty()
            && (!options.allow_plaintext || options.replace_original)
        {
            return Err("原包已加密，请设置输出密码".into());
        }
        let parent = target.parent().ok_or("缺少保存目录")?;
        let mut temp = tempfile::Builder::new()
            .prefix(".foldarc-")
            .tempfile_in(parent)?;
        if format == Format::Iso {
            iso::write(temp.as_file_mut(), self, &options, cancel)?;
        } else {
            // The draft already holds file sizes from discovery. Reuse them
            // instead of walking the filesystem a second time.
            let measured;
            let cancel =
                if self.original.is_none() && matches!(format, Format::Zip | Format::SevenZip) {
                    let size = self
                        .items
                        .iter()
                        .try_fold(0u64, |n, item| n.checked_add(item.size));
                    measured = cancel.counting_bytes(size.unwrap_or_default());
                    &measured
                } else {
                    cancel
                };
            let mut writer = Output::new(temp.as_file_mut(), format, &options)?;
            let mut originals = HashMap::new();
            let total = self.items.len() + 1;
            if self.original.is_none()
                && let Output::Zip(out) = &mut writer
            {
                zip_write::write_new(out, &self.items, &options, cancel)?;
            } else {
                for (index, item) in self.items.iter().enumerate() {
                    cancel.check()?;
                    cancel.report(index - originals.len(), total);
                    if let Source::Member(id) = item.source {
                        originals.insert(id, item);
                    } else {
                        item.with_input(|input| writer.append(item, input, &options, cancel))?;
                    }
                }
            }
            if let Some(c) = &self.original {
                if options.reuse_zip
                    && options.password.is_empty()
                    && self.supports_update()
                    && c.format == Format::Zip
                    && formats::output(&target) == formats::output(&c.location)
                    && !(0..c.len()).any(|i| c.info(i).encrypted)
                    && let Output::Zip(out) = &mut writer
                {
                    zip_update::copy(c, out, &mut originals, total, cancel)?;
                }
                let ids = originals.keys().copied().collect::<Vec<_>>();
                let mut copied = self.items.len() - ids.len();
                c.visit(&ids, options.input_password, cancel, |id, src| {
                    writer.append(originals[&id], src, &options, cancel)?;
                    copied += 1;
                    cancel.report(copied, total);
                    Ok(())
                })?;
            }
            cancel.report(self.items.len(), total);
            writer.finish(cancel)?;
        }
        temp.as_file().sync_all()?;
        cancel.check()?;
        if options.replace_original {
            let original = self.original.as_ref().ok_or("原包已关闭")?;
            // An indexer or viewer can transiently deny FILE_SHARE_DELETE.
            // Never delete the target to get around that lock. Recheck the
            // version after every wait, and retry only the final atomic move.
            let mut waits = [10, 25, 50, 100, 200].into_iter();
            loop {
                cancel.check()?;
                original.unchanged()?;
                match temp.persist(&target) {
                    Ok(_) => break,
                    Err(e)
                        if cfg!(windows) && matches!(e.error.raw_os_error(), Some(5 | 32 | 33)) =>
                    {
                        let Some(ms) = waits.next() else {
                            return Err(e.error.into());
                        };
                        temp = e.file;
                        std::thread::sleep(std::time::Duration::from_millis(ms));
                    }
                    Err(e) => return Err(e.error.into()),
                }
            }
        } else {
            temp.persist_noclobber(&target)?;
        }
        cancel.report(1, 1);
        Ok(())
    }
}

// A 7z entry here is an independent stream, so back-references can never
// reach beyond its own data. Keep dictionary sizes exactly representable
// in the LZMA2 properties, including empty files and sizes above 4 GiB.
fn seven_plan(level: Level, size: u64) -> Option<(u32, u32)> {
    let (preset, limit) = match level {
        Level::Store => return None,
        Level::Fast => (1, 1 << 20),
        Level::Normal => (6, 8 << 20),
        Level::Max => (7, 16 << 20),
    };
    Some((preset, (size.clamp(4096, limit) as u32).next_power_of_two()))
}

type Sink<'a> = BufWriter<&'a mut File>;
enum Output<'a> {
    Zip(Box<ZipWriter<Sink<'a>>>),
    Seven(Box<ArchiveWriter<Sink<'a>>>),
    Tar(Box<tar::Builder<Stream<'a>>>),
    Single(Box<Stream<'a>>),
    Rar(Sink<'a>),
    ExternalRar(Box<rar_external::Encoder<'a>>),
}

impl<'a> Output<'a> {
    fn new(file: &'a mut File, format: Format, opts: &Save<'_>) -> Result<Self> {
        let out = BufWriter::with_capacity(128 * 1024, file);
        Ok(match format {
            Format::Zip => Self::Zip(Box::new(ZipWriter::new(out))),
            Format::SevenZip => Self::Seven(Box::new(ArchiveWriter::new(out)?)),
            _ if !opts.password.is_empty() => return Err("此格式不支持密码".into()),
            Format::Tar(codec) => Self::Tar(Box::new(tar::Builder::new(Stream::new(
                out, codec, opts.level,
            )?))),
            Format::Single(codec) => {
                Self::Single(Box::new(Stream::new(out, Some(codec), opts.level)?))
            }
            Format::Rar if !opts.password.is_empty() => {
                return Err("RAR 输出暂不支持加密".into());
            }
            Format::Rar if opts.level == Level::Max => {
                Self::ExternalRar(Box::new(rar_external::Encoder::new(out)?))
            }
            Format::Rar => {
                let mut out = out;
                rar::begin(&mut out)?;
                Self::Rar(out)
            }
            _ => return Err("不支持该输出格式".into()),
        })
    }

    fn append(
        &mut self,
        item: &Item,
        data: &mut dyn Read,
        options: &Save<'_>,
        cancel: &Cancel,
    ) -> Result<()> {
        let mut input = CheckedInput {
            reader: data,
            remaining: item.size,
            cancel,
        };
        match self {
            Self::Zip(w) => {
                return zip_write::append(w, item, data, options.level, options.password, cancel);
            }
            Self::Seven(w) => {
                // 7z uses EmptyStream and EmptyFile for zero-length files.
                // A zero-byte block can shift the next stream in libarchive.
                if item.dir || item.size == 0 {
                    let entry = if item.dir {
                        ArchiveEntry::new_directory(&item.name)
                    } else {
                        ArchiveEntry::new_file(&item.name)
                    };
                    w.push_archive_entry::<io::Empty>(entry, None)?;
                } else {
                    let mut methods = Vec::with_capacity(2);
                    if !options.password.is_empty() {
                        methods
                            .push(AesEncoderOptions::new(Password::from(options.password)).into());
                    }
                    methods.push(match seven_plan(options.level, item.size) {
                        Some((preset, dictionary)) => {
                            let mut codec = Lzma2Options::from_level(preset);
                            codec.set_dictionary_size(dictionary);
                            codec.into()
                        }
                        None => EncoderMethod::COPY.into(),
                    });
                    w.set_content_methods(methods);
                    w.push_archive_entry(ArchiveEntry::new_file(&item.name), Some(&mut input))?;
                }
            }
            Self::Tar(w) => tar_item(w, item, &mut input)?,
            Self::Single(w) => return copy_checked(data, w, item.size, cancel),
            Self::ExternalRar(w) => return w.append(item, data, cancel),
            Self::Rar(w) => rar::append(w, &item.name, item.dir, item.size, &mut input, cancel)?,
        }
        if input.remaining != 0 || input.read(&mut [0])? != 0 {
            return Err("源文件大小发生变化".into());
        }
        Ok(())
    }

    fn finish(self, cancel: &Cancel) -> Result<()> {
        match self {
            Self::Zip(w) => w.finish()?.flush()?,
            Self::Seven(w) => w.finish()?.flush()?,
            Self::Tar(w) => w.into_inner()?.finish()?,
            Self::Single(w) => w.finish()?,
            Self::ExternalRar(w) => w.finish(cancel)?,
            Self::Rar(mut w) => rar::end(&mut w)?,
        }
        Ok(())
    }
}

struct CheckedInput<'a> {
    reader: &'a mut dyn Read,
    remaining: u64,
    cancel: &'a Cancel,
}

impl Read for CheckedInput<'_> {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        self.cancel.check().map_err(io::Error::other)?;
        let n = self.reader.read(buf)?;
        self.remaining = self
            .remaining
            .checked_sub(n as u64)
            .ok_or_else(|| io::Error::other("源文件变长"))?;
        self.cancel.advance_bytes(n);
        Ok(n)
    }
}

fn tar_item<W: Write>(w: &mut tar::Builder<W>, item: &Item, data: &mut dyn Read) -> Result<()> {
    let mut header = tar::Header::new_gnu();
    header.set_size(item.size);
    header.set_mode(if item.dir { 0o755 } else { 0o644 });
    if item.dir {
        header.set_entry_type(tar::EntryType::Directory);
    }
    w.append_data(&mut header, &item.name, data)?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn seven_dictionary_is_bounded_by_the_entry_and_preset() {
        assert_eq!(seven_plan(Level::Store, u64::MAX), None);
        assert_eq!(seven_plan(Level::Fast, 0), Some((1, 4096)));
        assert_eq!(seven_plan(Level::Normal, 4097), Some((6, 8192)));
        assert_eq!(seven_plan(Level::Fast, 1 << 31), Some((1, 1 << 20)));
        assert_eq!(seven_plan(Level::Normal, 1 << 35), Some((6, 8 << 20)));
        assert_eq!(seven_plan(Level::Max, u64::MAX), Some((7, 16 << 20)));
    }
}
