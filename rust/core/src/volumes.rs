//! Numbered binary volumes are slices of a single ordinary archive stream.
//! Encoders and random-access decoders use a private, scoped backing file.
//! Publish the first volume last. A reader never mistakes a partial write
//! for a complete set, and we don't overwrite or remove an existing volume.
use crate::{
    catalog::{Cancel, Catalog, Format, Result, Stamp},
    pack::{Draft, Save},
};
use std::{
    collections::BTreeMap,
    fs::{self, File},
    io::{Read, Write},
    path::{Path, PathBuf},
};
use tempfile::{NamedTempFile, TempDir};
const MAX_PARTS: usize = 10000;
pub(crate) const MAX_BYTES: u64 = 1 << 40;

#[derive(Debug)]
pub(crate) struct Backing {
    pub file: PathBuf,
    pub(crate) _dir: TempDir,
    pub(crate) sources: Vec<(PathBuf, Stamp)>,
}
impl Backing {
    pub(crate) fn unchanged(&self) -> Result<()> {
        for (path, stamp) in &self.sources {
            if Stamp::read(path)? != *stamp {
                return Err(format!("分卷已更改，请重新打开 {}", path.display()).into());
            }
        }
        Ok(())
    }
}
pub fn size(value: &str) -> Result<u64> {
    let s = value.trim().to_ascii_lowercase();
    if s.is_empty() || s == "0" {
        return Ok(0);
    }
    let k = s.find(|c: char| !c.is_ascii_digit()).unwrap_or(s.len());
    let factor = match s[k..].trim() {
        "b" => 1,
        "k" | "kb" | "kib" => 1024,
        "" | "m" | "mb" | "mib" => 1 << 20,
        "g" | "gb" | "gib" => 1 << 30,
        _ => return Err("请输入分卷大小，例如 100M 或 2G".into()),
    };
    s[..k]
        .parse::<u64>()
        .ok()
        .and_then(|v| v.checked_mul(factor))
        .filter(|v| (65536..=MAX_BYTES).contains(v))
        .ok_or_else(|| "分卷大小应为 64 KiB 至 1 TiB".into())
}
pub fn base(path: &Path) -> Option<PathBuf> {
    let suffix = path.extension()?.to_str()?;
    let n = suffix.parse::<usize>().ok()?;
    if n == 0 || n > MAX_PARTS || format!("{n:03}") != suffix {
        return None;
    }
    let base = path.with_extension("");
    Format::from_path(&base)?;
    Some(base)
}
fn part(base: &Path, n: usize) -> PathBuf {
    let mut name = base.as_os_str().to_os_string();
    name.push(format!(".{n:03}"));
    name.into()
}
fn members(base: &Path, cancel: &Cancel) -> Result<BTreeMap<usize, PathBuf>> {
    let folder = base.parent().ok_or("缺少分卷目录")?;
    let mut map = BTreeMap::new();
    let Some(prefix) = base.file_name().and_then(|p| p.to_str()) else {
        return Err("分卷名称无效".into());
    };
    for f in fs::read_dir(folder)? {
        cancel.check()?;
        let item = f?;
        let name = item.file_name();
        let Some((stem, ext)) = name.to_str().and_then(|s| s.rsplit_once('.')) else {
            continue;
        };
        if stem != prefix && !(cfg!(windows) && stem.eq_ignore_ascii_case(prefix)) {
            continue;
        }
        if !(3..=6).contains(&ext.len()) || !ext.bytes().all(|b| b.is_ascii_digit()) {
            continue;
        }
        let n = ext.parse::<usize>()?;
        if n == 0 || format!("{n:03}") != ext {
            continue;
        }
        if n > MAX_PARTS || map.insert(n, item.path()).is_some() {
            return Err("分卷序号重复或数量过多".into());
        }
    }
    Ok(map)
}

pub(crate) fn copy_exact(
    from: &mut File,
    to: &mut File,
    mut left: u64,
    buf: &mut [u8],
    cancel: &Cancel,
) -> Result<()> {
    while left > 0 {
        cancel.check()?;
        let n = left.min(buf.len() as u64) as usize;
        from.read_exact(&mut buf[..n])?;
        to.write_all(&buf[..n])?;
        cancel.advance_bytes(n);
        left -= n as u64;
    }
    Ok(())
}
pub(crate) fn private(base: &Path) -> Result<(TempDir, PathBuf)> {
    let dir = tempfile::Builder::new()
        .prefix("foldarc-volume-")
        .tempdir()?;
    let file = dir.path().join(base.file_name().ok_or("无效文件名")?);
    Ok((dir, file))
}
pub(crate) fn open(base: &Path, password: &str, cancel: &Cancel, viewer: bool) -> Result<Catalog> {
    let files = members(base, cancel)?;
    let count = files.len();
    if count == 0 {
        return Err("找不到分卷".into());
    }
    let mut sources = Vec::with_capacity(count);
    let mut total = 0;
    let mut unit = 0;
    for (i, (n, p)) in files.into_iter().enumerate() {
        if n != i + 1 {
            return Err(format!("缺少分卷 {}", part(base, i + 1).display()).into());
        }
        if !fs::symlink_metadata(&p)?.is_file() {
            return Err("只支持普通分卷文件".into());
        }
        let stamp = Stamp::read(&p)?;
        if i == 0 {
            unit = stamp.size;
        }
        if stamp.size == 0
            || stamp.size > unit
            || (n < count && stamp.size != unit)
            || stamp.size > MAX_BYTES - total
        {
            return Err(format!("分卷不完整或过大 {}", p.display()).into());
        }
        total += stamp.size;
        sources.push((p, stamp));
    }
    let (dir, file) = private(base)?;
    let mut out = File::create_new(&file)?;
    let mut buf = vec![0; 256 * 1024];
    for (path, stamp) in &sources {
        copy_exact(
            &mut File::open(path)?,
            &mut out,
            stamp.size,
            &mut buf,
            cancel,
        )?;
    }
    drop(out);
    let backing = Backing {
        file,
        _dir: dir,
        sources,
    };
    backing.unchanged()?;
    let mut result = Catalog::load(&backing.file, password, cancel, viewer)?;
    result.location = part(base, 1);
    result.volumes = Some(backing);
    Ok(result)
}
pub(crate) fn publish(
    staged: impl Iterator<Item = (PathBuf, tempfile::TempPath)>,
    cancel: &Cancel,
) -> Result<Vec<(PathBuf, Stamp)>> {
    cancel.check()?;
    let mut sources = Vec::new();
    // Do not cancel in the short publication phase. No destructive
    // rollback if a different process races us for a destination.
    for (path, tmp) in staged {
        tmp.persist_noclobber(&path).map_err(|e| {
            format!(
                "无法写入 {}，请检查已经生成的 {} 个分卷。{}",
                path.display(),
                sources.len(),
                e.error
            )
        })?;
        let stamp = Stamp::read(&path)?;
        sources.push((path, stamp));
    }
    cancel.report(1, 1);
    Ok(sources)
}

impl Draft {
    // The private archive and the final volumes are two sequential writes.
    // Finishing the first must not signal completion to the caller.
    pub(crate) fn prepare_volumes(
        &self,
        base: &Path,
        options: Save<'_>,
        cancel: &Cancel,
    ) -> Result<(TempDir, PathBuf, Catalog)> {
        let (dir, file) = private(base)?;
        let password = options.password;
        self.save(&file, options, &cancel.segment(0, 2))?;
        let catalog = Catalog::open(&file, password, cancel)?;
        Ok((dir, file, catalog))
    }

    pub fn save_volumes(
        &self,
        base: &Path,
        unit: u64,
        options: Save<'_>,
        cancel: &Cancel,
    ) -> Result<Catalog> {
        cancel.check()?;
        if !(65536..=MAX_BYTES).contains(&unit) || options.replace_original {
            return Err("请使用新文件名和有效的分卷大小".into());
        }
        let base = std::path::absolute(base)?;
        if base.try_exists()? || !members(&base, cancel)?.is_empty() {
            return Err("同名文件或分卷已存在，请另存为".into());
        }
        let folder = base.parent().ok_or("缺少保存目录")?;
        let (dir, file, mut catalog) = self.prepare_volumes(&base, options, cancel)?;
        let bytes = catalog.stamp.size;
        let count = bytes.div_ceil(unit);
        if count == 0 || count > MAX_PARTS as u64 || bytes > MAX_BYTES {
            return Err("分卷过多，请增大分卷大小".into());
        }
        let split = cancel.segment(1, 2).counting_bytes(bytes);
        let mut reader = File::open(&file)?;
        let mut buf = vec![0; 256 * 1024];
        let mut staged = Vec::new();
        for i in 0..count {
            cancel.check()?;
            let mut tmp = NamedTempFile::new_in(folder)?;
            copy_exact(
                &mut reader,
                tmp.as_file_mut(),
                unit.min(bytes - unit * i),
                &mut buf,
                &split,
            )?;
            tmp.as_file().sync_all()?;
            staged.push((part(&base, i as usize + 1), tmp.into_temp_path()));
        }
        drop(reader);
        let mut sources = publish(staged.into_iter().rev(), cancel)?;
        // Publish .001 last, but expose the same volume order as a reopened archive.
        sources.reverse();
        catalog.location = part(&base, 1);
        catalog.volumes = Some(Backing {
            file,
            _dir: dir,
            sources,
        });
        Ok(catalog)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::pack::Level;
    #[test]
    fn encrypted_split_reload_and_refuse_conflicts() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let folder = tmp.path();
        let path = folder.join("项目.zip");
        let input = folder.join("样本.bin");
        let data = vec![9; 160000];
        fs::write(&input, &data)?;
        let c = Cancel::default();
        let mut draft = Draft::default();
        draft.add("", &[input], &c)?;
        let opts = || Save {
            level: Level::Store,
            password: "1234",
            ..Default::default()
        };
        let intermediate = draft.prepare_volumes(&path, opts(), &c)?;
        assert_eq!(c.percent(), Some(50));
        drop(intermediate);
        let first = draft.save_volumes(&path, size("64KiB")?, opts(), &c)?;
        assert_eq!(c.percent(), Some(100));
        assert!(!path.exists());
        assert_eq!(first.location, part(&path, 1));
        first.verify("1234", &c)?;
        assert!(!first.location.is_dir());
        assert!(draft.save_volumes(&path, 65536, opts(), &c).is_err());
        let joined = Catalog::open(&part(&path, 3), "1234", &c)?;
        assert_eq!(first.source_files(), joined.source_files());
        let mut out = Vec::new();
        joined.write_member(0, &mut out, "1234", &c)?;
        assert_eq!(data, out);
        fs::remove_file(part(&path, 2))?;
        assert!(joined.unchanged().is_err());
        assert!(Catalog::open(&part(&path, 1), "1234", &c).is_err());
        c.stop();
        assert!(
            draft
                .save_volumes(&folder.join("cancel.zip"), 65536, opts(), &c)
                .is_err()
        );
        assert!(!folder.join("cancel.zip.001").exists());
        assert!(size("41 KiB").is_err());
        assert!(size("1099511627777b").is_err());
        Ok(())
    }
}
