//! Streaming readers. Never construct an output path from a member name
//! without validation. Selecting a file uses its stream position, not its name.
use crate::catalog::{Builder, Cancel, Catalog, Format, Info, MAX_ITEMS, ROOT, Result, Stamp};
use flate2::read::MultiGzDecoder;
use sevenz_rust2::{ArchiveReader, EntryDecision, Password};
use std::collections::{HashMap, HashSet};
use std::fs::{self, File};
use std::io::{self, BufReader, BufWriter, Read, Write};
use std::path::{Path, PathBuf};
use zip::ZipReadOptions;
use zip::unstable::read::ZipIterable;

const BUFFER: usize = 128 * 1024;
const MAX_EXPANDED: u64 = 256 << 30;

pub fn component(s: &str) -> Result<()> {
    let stem = s
        .split('.')
        .next()
        .unwrap_or_default()
        .trim_end()
        .to_ascii_uppercase();
    let reserved = matches!(
        stem.as_str(),
        "CON" | "NUL" | "PRN" | "AUX" | "CONIN$" | "CONOUT$"
    ) || ["COM", "LPT"].iter().any(|p| {
        stem.strip_prefix(p)
            .is_some_and(|n| n.chars().count() == 1 && "0123456789¹²³".contains(n))
    });
    if reserved
        || s.is_empty()
        || s.ends_with(['.', ' '])
        || s.chars()
            .any(|c| c.is_control() || r#"<>:"/\|?*"#.contains(c))
    {
        return Err(format!("不安全或不兼容的文件名 {s:?}").into());
    }
    Ok(())
}

pub fn member_path(raw: &str, dir: bool) -> Result<String> {
    if raw.len() > 32768 || raw.starts_with(['/', '\\']) || (!dir && raw.ends_with(['/', '\\'])) {
        return Err("压缩包包含无效的绝对路径或文件名".into());
    }
    let mut result = String::new();
    for (depth, part) in raw.split(['/', '\\']).enumerate() {
        if depth > 256 {
            return Err("目录嵌套过深".into());
        }
        if part == "." || part.is_empty() {
            continue;
        }
        component(part)?;
        if !result.is_empty() {
            result.push('/');
        }
        result.push_str(part);
    }
    if result.is_empty() && !dir {
        return Err("文件名为空".into());
    }
    Ok(result)
}

fn zip_reader(path: &Path) -> Result<ZipIterable<BufReader<File>>> {
    let reader = BufReader::with_capacity(BUFFER, File::open(path)?);
    let zip = ZipIterable::try_new(reader, zip::read::Config::default())?;
    if zip.len() > MAX_ITEMS {
        return Err("ZIP 条目过多".into());
    }
    Ok(zip)
}

fn seven_reader(path: &Path, password: &str) -> Result<ArchiveReader<BufReader<File>>> {
    let reader = BufReader::with_capacity(BUFFER, File::open(path)?);
    let archive =
        ArchiveReader::new_with_memory_limit(reader, Password::from(password), 128 * 1024)?;
    if archive.archive().files.len() > MAX_ITEMS {
        return Err("7Z 条目过多".into());
    }
    Ok(archive)
}

fn tar_reader(path: &Path, format: Format) -> Result<tar::Archive<Box<dyn Read>>> {
    let input = BufReader::with_capacity(BUFFER, File::open(path)?);
    let stream: Box<dyn Read> = if format == Format::TarGz {
        Box::new(MultiGzDecoder::new(input))
    } else {
        Box::new(input)
    };
    Ok(tar::Archive::new(stream))
}

pub(crate) fn scan(
    builder: &mut Builder,
    path: &Path,
    format: Format,
    password: &str,
    cancel: &Cancel,
) -> Result<()> {
    let meta = |ordinal, packed, modified, encrypted| Info {
        parent: ROOT,
        ordinal,
        packed,
        modified,
        encrypted,
    };
    match format {
        Format::Zip => {
            let mut archive = zip_reader(path)?;
            for (ordinal, item) in archive.files()?.enumerate() {
                cancel.check()?;
                let item = item?;
                if item.is_symlink() {
                    return Err("不展开 ZIP 符号链接".into());
                }
                let name = member_path(&item.name()?, item.is_dir())?;
                builder.member(
                    &name,
                    item.is_dir(),
                    item.size(),
                    meta(
                        ordinal,
                        Some(item.compressed_size()),
                        None,
                        item.encrypted(),
                    ),
                )?;
            }
        }
        Format::SevenZip => {
            let archive = seven_reader(path, password)?;
            for (ordinal, item) in archive.archive().files.iter().enumerate() {
                cancel.check()?;
                if item.is_anti_item || item.windows_attributes & 0x400 != 0 {
                    return Err("不展开 7Z 删除标记或重解析点".into());
                }
                let name = member_path(&item.name, item.is_directory)?;
                builder.member(
                    &name,
                    item.is_directory,
                    item.size,
                    meta(
                        ordinal,
                        None,
                        None,
                        archive.archive().is_file_encrypted(ordinal),
                    ),
                )?;
            }
        }
        Format::Tar | Format::TarGz => {
            let mut archive = tar_reader(path, format)?;
            for (ordinal, item) in archive.entries()?.enumerate() {
                cancel.check()?;
                if ordinal >= MAX_ITEMS {
                    return Err("TAR 条目过多".into());
                }
                let item = item?;
                let ty = item.header().entry_type();
                if !ty.is_dir() && !ty.is_file() {
                    return Err("不展开 TAR 链接或设备文件".into());
                }
                let name = member_path(std::str::from_utf8(&item.path_bytes())?, ty.is_dir())?;
                builder.member(
                    &name,
                    ty.is_dir(),
                    item.size(),
                    meta(ordinal, None, item.header().mtime().ok(), false),
                )?;
            }
        }
        Format::Folder | Format::Draft => return Err("需要压缩包".into()),
    }
    Ok(())
}

pub(crate) fn copy_checked(
    reader: &mut dyn Read,
    writer: &mut dyn Write,
    size: u64,
    cancel: &Cancel,
) -> Result<()> {
    let mut buf = [0; 64 * 1024];
    let mut remaining = size;
    loop {
        cancel.check()?;
        let n = reader.read(&mut buf)?;
        if n == 0 {
            break;
        }
        remaining = remaining.checked_sub(n as u64).ok_or("数据超出记录大小")?;
        writer.write_all(&buf[..n])?;
    }
    if remaining != 0 {
        return Err("文件提前结束".into());
    }
    Ok(())
}

impl Catalog {
    pub fn unchanged(&self) -> Result<()> {
        if Stamp::read(&self.location)? != self.stamp {
            return Err("原文件已更改，请先刷新".into());
        }
        Ok(())
    }

    // One pass even when extracting thousands of entries from a solid archive.
    pub(crate) fn visit(
        &self,
        ids: &[usize],
        password: &str,
        cancel: &Cancel,
        mut consume: impl FnMut(usize, &mut dyn Read) -> Result<()>,
    ) -> Result<()> {
        self.unchanged()?;
        let mut pending = HashMap::new();
        for &id in ids {
            if id >= self.len() || self.is_dir(id) {
                return Err("文件选择失效".into());
            }
            pending.insert(self.info(id).ordinal, id);
        }
        if pending.is_empty() {
            return Ok(());
        }
        let mut check = |id, name: &str, size, data: &mut dyn Read| -> Result<()> {
            cancel.check()?;
            if self.size(id) != size || self.relative(id) != member_path(name, false)? {
                return Err("条目发生变化，请刷新".into());
            }
            consume(id, data)
        };
        match self.format {
            Format::Zip => {
                let mut zip = zip_reader(&self.location)?;
                let mut body = BufReader::with_capacity(BUFFER, File::open(&self.location)?);
                let options = ZipReadOptions::new()
                    .password((!password.is_empty()).then_some(password.as_bytes()))
                    .enforce_header_consistency(true);
                for (index, entry) in zip.files()?.enumerate() {
                    cancel.check()?;
                    let entry = entry?;
                    if let Some(id) = pending.remove(&index) {
                        let name = entry.name()?.into_owned();
                        let mut file = entry.with_reader(&mut body, options.clone())?;
                        check(id, &name, file.size(), &mut file)?;
                        if pending.is_empty() {
                            break;
                        }
                    }
                }
            }
            Format::Tar | Format::TarGz => {
                let mut archive = tar_reader(&self.location, self.format)?;
                for (index, entry) in archive.entries()?.enumerate() {
                    cancel.check()?;
                    let mut entry = entry?;
                    if let Some(id) = pending.remove(&index) {
                        let raw = entry.path_bytes().into_owned();
                        check(id, std::str::from_utf8(&raw)?, entry.size(), &mut entry)?;
                        if pending.is_empty() {
                            break;
                        }
                    }
                }
            }
            Format::SevenZip => {
                let mut archive = seven_reader(&self.location, password)?;
                // The decoder visits blocks first, then entries with no block.
                let blocks = &archive.archive().stream_map.file_block_index;
                let mut order = [true, false]
                    .into_iter()
                    .flat_map(|stream| {
                        blocks
                            .iter()
                            .enumerate()
                            .filter_map(move |(i, b)| (b.is_some() == stream).then_some(i))
                    })
                    .collect::<Vec<_>>()
                    .into_iter();
                let mut failure = None;
                archive.for_each_entries_with_decision(|file, data| {
                    let result = (|| -> Result<()> {
                        cancel.check()?;
                        let ordinal = order.next().ok_or("无效的 7Z 文件编号")?;
                        if let Some(id) = pending.remove(&ordinal) {
                            check(id, &file.name, file.size, data)?;
                        }
                        Ok(())
                    })();
                    if let Err(err) = result {
                        failure = Some(err);
                    }
                    Ok(if failure.is_some() || pending.is_empty() {
                        EntryDecision::Stop
                    } else {
                        EntryDecision::Continue
                    })
                })?;
                if let Some(err) = failure {
                    return Err(err);
                }
            }
            Format::Draft => return Err("请通过草稿访问源文件".into()),
            Format::Folder => {
                for &id in ids {
                    let file = self.location.join(self.name(id));
                    let mut src = File::open(file)?;
                    check(id, self.name(id), src.metadata()?.len(), &mut src)?;
                    pending.remove(&self.info(id).ordinal);
                }
            }
        }
        if !pending.is_empty() {
            return Err("未找到选中的文件".into());
        }
        self.unchanged()
    }

    pub fn preview(
        &self,
        id: usize,
        limit: usize,
        password: &str,
        cancel: &Cancel,
    ) -> Result<Vec<u8>> {
        let mut bytes = Vec::new();
        self.visit(&[id], password, cancel, |_, src| {
            src.take(limit.min(32 << 20) as u64)
                .read_to_end(&mut bytes)?;
            Ok(())
        })?;
        Ok(bytes)
    }

    pub fn write_member(
        &self,
        id: usize,
        out: &mut dyn Write,
        password: &str,
        cancel: &Cancel,
    ) -> Result<()> {
        self.visit(&[id], password, cancel, |_, data| {
            copy_checked(data, out, self.size(id), cancel)
        })
    }

    pub fn verify(&self, password: &str, cancel: &Cancel) -> Result<()> {
        let ids = (0..self.len())
            .filter(|&id| !self.is_dir(id))
            .collect::<Vec<_>>();
        self.visit(&ids, password, cancel, |id, data| {
            copy_checked(data, &mut io::sink(), self.size(id), cancel)
        })
    }

    pub fn extract(
        &self,
        dest: &Path,
        selected: &[usize],
        password: &str,
        cancel: &Cancel,
    ) -> Result<()> {
        if matches!(self.format, Format::Folder | Format::Draft) {
            return Err("需要已保存的压缩包".into());
        }
        if dest.try_exists()? {
            return Err("目标已存在，请选择新目录".into());
        }
        if selected.iter().any(|&i| i >= self.len()) {
            return Err("选择失效".into());
        }
        let selected: HashSet<_> = selected.iter().copied().collect();
        let mut keep = vec![false; self.len()];
        let mut ids = Vec::new();
        let mut bytes = 0u64;
        self.unchanged()?;
        let dest = std::path::absolute(dest)?;
        let parent = dest.parent().ok_or("需要目标目录")?;
        let staging = tempfile::Builder::new()
            .prefix(".foldarc-")
            .tempdir_in(parent)?;
        for i in 0..self.len() {
            cancel.check()?;
            let p = self.info(i).parent;
            keep[i] = selected.is_empty() || selected.contains(&i) || (p != ROOT && keep[p]);
            if !keep[i] {
                continue;
            }
            if self.is_dir(i) {
                fs::create_dir_all(staging.path().join(self.relative(i)))?;
            } else {
                bytes += self.size(i);
                if bytes > MAX_EXPANDED {
                    return Err("展开数据超过 256 GiB".into());
                }
                ids.push(i);
            }
        }
        self.visit(&ids, password, cancel, |id, data| {
            let target = staging.path().join(self.relative(id));
            if let Some(folder) = target.parent() {
                fs::create_dir_all(folder)?;
            }
            let mut out = BufWriter::new(File::create_new(target)?);
            copy_checked(data, &mut out, self.size(id), cancel)?;
            out.flush()?;
            Ok(())
        })?;
        cancel.check()?;
        if dest.try_exists()? {
            return Err("目标已存在".into());
        }
        fs::rename(staging.path(), &dest)?;
        let _ = staging.keep();
        Ok(())
    }

    pub fn suggested_directory(&self, base: &Path) -> PathBuf {
        let file = self.location.file_stem().unwrap_or_default();
        let name = if self.format == Format::TarGz {
            Path::new(file).file_stem().unwrap_or(file)
        } else {
            file
        };
        let stem = if name.is_empty() {
            "FoldArc".into()
        } else {
            name.to_string_lossy()
        };
        let mut dest = base.join(stem.as_ref());
        let mut n = 2;
        while dest.exists() {
            dest = base.join(format!("{stem} ({n})"));
            n += 1;
        }
        dest
    }
}
