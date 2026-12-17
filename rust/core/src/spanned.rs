//! Traditional split ZIP (.z01 … .zip). Disk numbers are zero based.
//! Preserve compressed/encrypted data verbatim and translate only metadata.
use crate::{
    catalog::{Cancel, Catalog, MAX_ITEMS, Result, Stamp},
    pack::{Draft, Save},
    volumes::{Backing, MAX_BYTES, copy_exact, private},
};
use std::{
    collections::BTreeMap,
    fs::{self, File},
    io::{Read, Seek, SeekFrom, Write},
    path::{Path, PathBuf},
};
use tempfile::NamedTempFile;
const BAD: &str = "传统 ZIP 分卷目录损坏或不完整";
const MAX_DIR: u64 = 128 << 20;
const U32: u64 = u32::MAX as u64;
const U16: usize = u16::MAX as usize;

fn number(path: &Path) -> Option<usize> {
    let ext = path.extension()?.to_str()?.to_ascii_lowercase();
    let digits = ext.strip_prefix('z')?;
    let n = digits.parse::<usize>().ok()?;
    (n > 0 && n < U16 && format!("{n:02}") == digits).then_some(n)
}
pub fn is_part(path: &Path) -> bool {
    number(path).is_some()
}
fn final_zip(path: &Path) -> bool {
    path.extension()
        .is_some_and(|s| s.eq_ignore_ascii_case("zip"))
}
fn siblings(base: &Path, c: &Cancel) -> Result<BTreeMap<usize, PathBuf>> {
    let mut parts = BTreeMap::new();
    let stem = base.file_stem().ok_or(BAD)?;
    for entry in fs::read_dir(base.parent().ok_or(BAD)?)? {
        c.check()?;
        let path = entry?.path();
        if !path
            .file_stem()
            .is_some_and(|s| s.eq_ignore_ascii_case(stem))
        {
            continue;
        }
        let n = if final_zip(&path) {
            0
        } else if let Some(n) = number(&path) {
            n
        } else {
            continue;
        };
        if parts.insert(n, path).is_some() {
            return Err("重复的 ZIP 分卷编号".into());
        }
    }
    Ok(parts)
}

// Only use these on previously bounded fixed-length structures.
fn word(b: &[u8], at: usize) -> usize {
    u16::from_le_bytes(b[at..at + 2].try_into().unwrap()) as usize
}
fn dword(b: &[u8], at: usize) -> u64 {
    u32::from_le_bytes(b[at..at + 4].try_into().unwrap()) as u64
}
fn wide(b: &[u8], at: usize) -> u64 {
    u64::from_le_bytes(b[at..at + 8].try_into().unwrap())
}
fn put(b: &mut [u8], at: usize, n: usize) {
    b[at..at + 2].copy_from_slice(&(n as u16).to_le_bytes())
}
fn read_at<const N: usize>(src: &mut File, pos: u64) -> Result<[u8; N]> {
    let mut buf = [0; N];
    src.seek(SeekFrom::Start(pos))?;
    src.read_exact(&mut buf)?;
    Ok(buf)
}

struct End {
    disk: usize,
    first: usize,
    count: usize,
    size: u64,
    offset: u64,
    pos: u64,
    comment: Vec<u8>,
}
impl End {
    fn read(src: &mut File) -> Result<Self> {
        let length = src.metadata()?.len();
        let mut tail = vec![0; length.min(65535 + 22) as usize];
        src.seek(SeekFrom::Start(length - tail.len() as u64))?;
        src.read_exact(&mut tail)?;
        let i = (0..=tail.len().checked_sub(22).ok_or(BAD)?)
            .rev()
            .find(|&i| {
                tail[i..].starts_with(b"PK\x05\x06") && i + 22 + word(&tail, i + 20) == tail.len()
            })
            .ok_or(BAD)?;
        let b = &tail[i..];
        let mut z = Self {
            disk: word(b, 4),
            first: word(b, 6),
            count: word(b, 10),
            size: dword(b, 12),
            offset: dword(b, 16),
            pos: length - b.len() as u64,
            comment: b[22..].to_vec(),
        };
        if z.pos >= 20 {
            let loc = read_at::<20>(src, z.pos - 20)?;
            if loc.starts_with(b"PK\x06\x07") {
                let pos = wide(&loc, 8);
                if pos > z.pos - 20 || z.pos - 20 - pos < 56 {
                    return Err(BAD.into());
                }
                let big = read_at::<56>(src, pos)?;
                if !big.starts_with(b"PK\x06\x06") || wide(&big, 4) != z.pos - pos - 32 {
                    return Err(BAD.into());
                }
                z.disk = dword(&big, 16) as usize;
                z.first = dword(&big, 20) as usize;
                z.count = wide(&big, 32).try_into()?;
                z.size = wide(&big, 40);
                z.offset = wide(&big, 48);
                z.pos = pos;
                if dword(&loc, 4) != z.disk as u64 || dword(&loc, 16) != z.disk as u64 + 1 {
                    return Err(BAD.into());
                }
            }
        }
        if z.disk >= U16
            || z.first > z.disk
            || z.count > MAX_ITEMS
            || z.size < 46 * z.count as u64
            || z.size > MAX_DIR
            || z.offset > MAX_BYTES
        {
            return Err(BAD.into());
        }
        Ok(z)
    }
    fn trailer(&self, here: usize, pos: u64) -> Vec<u8> {
        let mut b = Vec::new();
        if self.count >= U16 || self.offset >= U32 || self.size >= U32 {
            b.extend(b"PK\x06\x06");
            b.extend(44u64.to_le_bytes());
            for n in [(45 << 16) | 45, self.disk, self.first] {
                b.extend((n as u32).to_le_bytes())
            }
            for n in [here as u64, self.count as u64, self.size, self.offset] {
                b.extend(n.to_le_bytes())
            }
            b.extend(b"PK\x06\x07");
            b.extend((self.disk as u32).to_le_bytes());
            b.extend(pos.to_le_bytes());
            b.extend((self.disk as u32 + 1).to_le_bytes());
        }
        b.extend(b"PK\x05\x06");
        for n in [self.disk, self.first, here, self.count] {
            b.extend((n.min(U16) as u16).to_le_bytes())
        }
        for n in [self.size, self.offset] {
            b.extend((n.min(U32) as u32).to_le_bytes())
        }
        b.extend((self.comment.len() as u16).to_le_bytes());
        b.extend(&self.comment);
        b
    }
}

fn record_len(p: &[u8]) -> usize {
    46 + word(p, 28) + word(p, 30) + word(p, 32)
}

// ZIP64 fields appear in sentinel order: size, compressed size, offset, disk.
// Rebuild the offset and disk suffix, retaining the original size fields.
fn directory(
    src: &mut File,
    start: u64,
    z: &End,
    c: &Cancel,
    mut translate: impl FnMut(usize, u64) -> Result<(usize, u64)>,
) -> Result<Vec<u8>> {
    let mut raw = vec![0; z.size as usize];
    src.seek(SeekFrom::Start(start))?;
    src.read_exact(&mut raw)?;
    let mut out = Vec::with_capacity(raw.len());
    let mut rest = raw.as_mut_slice();
    for _ in 0..z.count {
        c.check()?;
        if rest.len() < 46 || !rest.starts_with(b"PK\x01\x02") {
            return Err(BAD.into());
        }
        let (p, next) = rest.split_at_mut_checked(record_len(rest)).ok_or(BAD)?;
        rest = next;
        let head = 46 + word(p, 28);
        let end = head + word(p, 30);
        let mut disk = word(p, 34);
        let mut offset = dword(p, 42);
        let sizes = 8 * (usize::from(dword(p, 24) == U32) + usize::from(dword(p, 20) == U32));
        let mut field = None;
        let mut i = head;
        while i + 4 <= end {
            let next = i + 4 + word(p, i + 2);
            if next > end {
                return Err(BAD.into());
            }
            if word(p, i) == 1 {
                // Two competing offset fields could make readers select different files.
                if field.is_some() {
                    return Err(BAD.into());
                }
                let mut at = i + 4 + sizes;
                if at > next {
                    return Err(BAD.into());
                }
                if offset == U32 {
                    if at + 8 > next {
                        return Err(BAD.into());
                    }
                    offset = wide(p, at);
                    at += 8;
                }
                if disk == U16 {
                    if at + 4 > next {
                        return Err(BAD.into());
                    }
                    disk = dword(p, at) as usize;
                }
                field = Some((i, next));
            }
            i = next;
        }
        if field.is_none() && (sizes != 0 || disk == U16 || offset == U32) {
            return Err(BAD.into());
        }
        let (disk, off) = translate(disk, offset)?;
        if disk >= U16 {
            return Err(BAD.into());
        }
        put(p, 34, disk);
        p[42..46].copy_from_slice(&(off.min(U32) as u32).to_le_bytes());
        let (begin, finish) = field.unwrap_or((head, head));
        let payload = sizes + if off >= U32 { 8 } else { 0 };
        let extra = end - head - (finish - begin) + if payload > 0 { 4 + payload } else { 0 };
        if extra > U16 {
            return Err(BAD.into());
        }
        put(p, 30, extra);
        if off >= U32 {
            let version = word(p, 6);
            put(p, 6, version.max(45))
        }
        out.extend(&p[..begin]);
        if payload > 0 {
            out.extend(1u16.to_le_bytes());
            out.extend((payload as u16).to_le_bytes());
            if sizes > 0 {
                out.extend(&p[begin + 4..begin + 4 + sizes]);
            }
            if off >= U32 {
                out.extend(off.to_le_bytes())
            }
        }
        out.extend(&p[finish..]);
        if out.len() as u64 > MAX_DIR {
            return Err(BAD.into());
        }
    }
    if !rest.is_empty() {
        return Err(BAD.into());
    }
    Ok(out)
}

pub(crate) fn open(
    path: &Path,
    password: &str,
    c: &Cancel,
    viewer: bool,
) -> Result<Option<Catalog>> {
    if final_zip(path) {
        // Do not enumerate siblings or require a readable parent for ordinary ZIPs.
        if !matches!(End::read(&mut File::open(path)?),Ok(z) if z.disk>0) {
            return Ok(None);
        }
    } else if !is_part(path) {
        return Ok(None);
    }
    let mut parts = siblings(path, c)?;
    let base = parts.remove(&0).ok_or("缺少分卷 .zip")?;
    let stamp = Stamp::read(&base)?;
    let mut z = End::read(&mut File::open(&base)?)?;
    if z.disk == 0 || parts.keys().any(|&n| n > z.disk) {
        return Err(BAD.into());
    }
    let mut sources = Vec::new();
    let mut starts = Vec::new();
    let mut total = 0;
    for i in 0..=z.disk {
        c.check()?;
        let p = if i == z.disk {
            base.clone()
        } else {
            parts
                .remove(&(i + 1))
                .ok_or_else(|| format!("缺少分卷 .z{:02}", i + 1))?
        };
        if !fs::symlink_metadata(&p)?.is_file() {
            return Err("只支持普通分卷文件".into());
        }
        let s = Stamp::read(&p)?;
        if s.size == 0 || s.size > MAX_BYTES - total {
            return Err(BAD.into());
        }
        starts.push(total);
        total += s.size;
        sources.push((p, s));
    }
    let start = starts[z.first] + z.offset;
    if sources[z.disk].1 != stamp
        || z.offset > sources[z.first].1.size
        || start + z.size != starts[z.disk] + z.pos
    {
        return Err(BAD.into());
    }
    let (dir, file) = private(&base)?;
    let mut out = File::options()
        .create_new(true)
        .read(true)
        .write(true)
        .open(&file)?;
    let mut buf = vec![0; 256 * 1024];
    for (p, s) in &sources {
        copy_exact(&mut File::open(p)?, &mut out, s.size, &mut buf, c)?;
    }
    let data = directory(&mut out, start, &z, c, |disk, off| {
        if disk > z.disk || off >= sources[disk].1.size || starts[disk] + off >= start {
            return Err(BAD.into());
        }
        Ok((0, starts[disk] + off))
    })?;
    z.first = 0;
    z.disk = 0;
    z.offset = start;
    z.size = data.len() as u64;
    out.seek(SeekFrom::Start(start))?;
    out.write_all(&data)?;
    out.write_all(&z.trailer(z.count, start + z.size))?;
    let len = out.stream_position()?;
    out.set_len(len)?;
    drop(out);
    let backing = Backing {
        file,
        _dir: dir,
        sources,
    };
    backing.unchanged()?;
    let mut catalog = Catalog::load(&backing.file, password, c, viewer)?;
    catalog.location = base;
    catalog.volumes = Some(backing);
    Ok(Some(catalog))
}

// Plan cuts in a logical stream (split marker, local data, rewritten directory,
// trailer). File data may cross disks; headers and trailer stay intact.
struct Plan {
    unit: u64,
    starts: Vec<u64>,
}
impl Plan {
    fn reserve(&mut self, pos: u64, len: u64) -> Result<(usize, u64)> {
        if len > self.unit {
            return Err("目录记录过长，请增大分卷大小".into());
        }
        let mut start = *self.starts.last().ok_or(BAD)?;
        if pos < start {
            return Err(BAD.into());
        }
        while pos - start >= self.unit || pos - start + len > self.unit {
            if self.starts.len() >= U16 {
                return Err("分卷过多，请增大分卷大小".into());
            }
            start = pos.min(start + self.unit);
            self.starts.push(start);
        }
        Ok((self.starts.len() - 1, pos - start))
    }
}

fn layout(src: &mut File, unit: u64, c: &Cancel) -> Result<(Vec<u64>, u64, Vec<u8>)> {
    let mut z = End::read(src)?;
    if z.disk != 0 || z.offset + z.size != z.pos {
        return Err(BAD.into());
    }
    let mut plan = Plan {
        unit,
        starts: vec![0],
    };
    let mut headers = src.try_clone()?;
    let mut previous_end = 0;
    let mut data = directory(src, z.offset, &z, c, |disk, off| {
        if disk != 0 || off < previous_end || off >= z.offset {
            return Err(BAD.into());
        }
        let h = read_at::<30>(&mut headers, off)?;
        let len = (30 + word(&h, 26) + word(&h, 28)) as u64;
        previous_end = off + len;
        if !h.starts_with(b"PK\x03\x04") || previous_end > z.offset {
            return Err(BAD.into());
        }
        plan.reserve(off + 4, len)
    })?;
    let body = z.offset;
    let mut pos = body + 4;
    z.size = data.len() as u64;
    let mut last = 0;
    let mut here = 0;
    let mut rest = &data[..];
    for i in 0..z.count {
        c.check()?;
        let n = record_len(rest);
        let (disk, offset) = plan.reserve(pos, n as u64)?;
        if i == 0 {
            z.first = disk;
            z.offset = offset
        }
        if disk != last {
            last = disk;
            here = 0
        }
        here += 1;
        pos += n as u64;
        rest = &rest[n..];
    }
    if z.count == 0 {
        z.offset = pos
    }
    let (disk, offset) = plan.reserve(pos, z.trailer(here, 0).len() as u64)?;
    if z.count == 0 {
        z.first = disk;
        z.offset = offset
    }
    z.disk = disk;
    data.extend(z.trailer(if disk == last { here } else { 0 }, offset));
    let total = body + 4 + data.len() as u64;
    if total > MAX_BYTES {
        return Err("分卷总大小超过限制".into());
    }
    plan.starts.push(total);
    Ok((plan.starts, body, data))
}

impl Draft {
    pub fn save_spanned(
        &self,
        base: &Path,
        unit: u64,
        options: Save<'_>,
        cancel: &Cancel,
    ) -> Result<Catalog> {
        cancel.check()?;
        if !final_zip(base) || !(65536..=MAX_BYTES).contains(&unit) || options.replace_original {
            return Err("传统 ZIP 分卷需要新的 .zip 文件名和有效分卷大小".into());
        }
        let base = std::path::absolute(base)?;
        if !siblings(&base, cancel)?.is_empty() {
            return Err("目标分卷已存在，请换一个名称".into());
        }
        let folder = base.parent().ok_or(BAD)?;
        let (dir, file) = private(&base)?;
        let password = options.password;
        self.save(&file, options, cancel)?;
        let mut catalog = Catalog::open(&file, password, cancel)?;
        let mut src = File::open(&file)?;
        let (cuts, body, tail) = layout(&mut src, unit, cancel)?;
        src.rewind()?;
        let mut buf = vec![0; 256 * 1024];
        let mut staged = Vec::new();
        for (i, range) in cuts.windows(2).enumerate() {
            cancel.check()?;
            let mut tmp = NamedTempFile::new_in(folder)?;
            if i == 0 {
                tmp.write_all(b"PK\x07\x08")?
            }
            let start = range[0];
            let end = range[1];
            let boundary = body + 4;
            if start < boundary {
                copy_exact(
                    &mut src,
                    tmp.as_file_mut(),
                    end.min(boundary) - start.max(4),
                    &mut buf,
                    cancel,
                )?;
            }
            if end > boundary {
                tmp.write_all(
                    &tail[start.saturating_sub(boundary) as usize..(end - boundary) as usize],
                )?;
            }
            tmp.as_file().sync_all()?;
            let dest = if i + 2 == cuts.len() {
                base.clone()
            } else {
                base.with_extension(format!("z{:02}", i + 1))
            };
            staged.push((dest, tmp.into_temp_path()));
        }
        drop(src);
        cancel.check()?;
        let mut sources = Vec::new();
        // Publish the identifying .zip last, never replacing a racing writer.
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
        catalog.location = base;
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
    fn spanned_roundtrip() -> Result<()> {
        for password in ["", "test"] {
            let temp = tempfile::tempdir()?;
            let base = temp.path().join("项目.zip");
            let c = Cancel::default();
            let mut draft = Draft::default();
            let inputs = [temp.path().join("a.bin"), temp.path().join("b.bin")];
            let bytes = vec![42; 130000];
            for p in &inputs {
                fs::write(p, &bytes)?
            }
            draft.add("", &inputs, &c)?;
            let opts = || Save {
                level: Level::Store,
                password,
                ..Default::default()
            };
            let saved = draft.save_spanned(&base, 65536, opts(), &c)?;
            saved.verify(password, &c)?;
            let mut damaged = fs::read(base.with_extension("z02"))?;
            damaged[200] ^= 1;
            fs::write(base.with_extension("z02"), &damaged)?;
            assert!(
                Catalog::open(&base, password, &c)?
                    .verify(password, &c)
                    .is_err()
            );
            damaged[200] ^= 1;
            fs::write(base.with_extension("z02"), &damaged)?;
            assert!(draft.save_spanned(&base, 65536, opts(), &c).is_err());
            let first = base.with_extension("z01");
            let second = base.with_extension("z02");
            assert!(fs::read(&first)?.starts_with(b"PK\x07\x08"));
            for p in [&first, &second, &base] {
                let cat = Catalog::open(p, password, &c)?;
                assert_eq!(cat.location, base);
                cat.verify(password, &c)?;
                let mut output = Vec::new();
                cat.write_member(1, &mut output, password, &c)?;
                assert_eq!(bytes, output);
            }
            fs::remove_file(&second)?;
            assert!(saved.unchanged().is_err());
            assert!(
                Catalog::open(&base, password, &c)
                    .unwrap_err()
                    .to_string()
                    .contains(".z02")
            );
            fs::remove_file(&base)?;
            assert!(Catalog::open(&first, password, &c).is_err());
            assert!(draft.save_spanned(&base, 65536, opts(), &c).is_err());
        }
        Ok(())
    }

    #[test]
    #[ignore = "requires Info-ZIP zip with split archive support"]
    fn info_zip_interop() -> Result<()> {
        use std::process::{Command, Stdio};
        let tmp = tempfile::tempdir()?;
        let run = |args: &[&str]| -> Result<()> {
            let status = Command::new("zip")
                .current_dir(tmp.path())
                .stdin(Stdio::null())
                .args(args)
                .status()?;
            assert!(status.success());
            Ok(())
        };
        let input = tmp.path().join("sample.bin");
        let bytes: Vec<u8> = (0..100000).map(|n| (n % 251) as u8).collect();
        fs::write(&input, &bytes)?;
        run(&["-0", "-s", "64k", "external.zip", "sample.bin"])?;
        let c = Cancel::default();
        let check = |path: &str| -> Result<()> {
            let cat = Catalog::open(&tmp.path().join(path), "", &c)?;
            let mut output = Vec::new();
            cat.write_member(0, &mut output, "", &c)?;
            assert!(output == bytes);
            Ok(())
        };
        check("external.z01")?;
        check("external.zip")?;
        let mut draft = Draft::default();
        draft.add("", &[input], &c)?;
        draft.save_spanned(
            &tmp.path().join("rust.zip"),
            65536,
            Save {
                level: Level::Store,
                ..Default::default()
            },
            &c,
        )?;
        run(&["-s", "0", "rust.zip", "--out", "joined.zip"])?;
        check("joined.zip")
    }

    #[test]
    fn zip64_offsets_and_trailer() -> Result<()> {
        let c = Cancel::default();
        let mut file = tempfile::tempfile()?;
        let mut record = vec![0u8; 58];
        record[..4].copy_from_slice(b"PK\x01\x02");
        put(&mut record, 6, 45);
        put(&mut record, 30, 12);
        put(&mut record, 34, 3);
        record[24..28].fill(0xff);
        put(&mut record, 46, 1);
        put(&mut record, 48, 8);
        record[50..58].copy_from_slice(&(U32 + 789).to_le_bytes());
        file.write_all(&record)?;
        let mut z = End {
            disk: 3,
            first: 3,
            count: 1,
            size: 58,
            offset: U32 + 256,
            pos: 0,
            comment: b"note".to_vec(),
        };
        let big = directory(&mut file, 0, &z, &c, |d, n| {
            assert_eq!((d, n), (3, 0));
            Ok((0, U32 + 99))
        })?;
        assert_eq!(big.len(), 66);
        file.rewind()?;
        file.write_all(&big)?;
        z.size = 66;
        let small = directory(&mut file, 0, &z, &c, |d, n| {
            assert_eq!((d, n), (0, U32 + 99));
            Ok((3, 0))
        })?;
        assert_eq!(small, record);
        let mut duplicate = record.clone();
        duplicate.extend(&record[46..]);
        put(&mut duplicate, 30, 24);
        file.rewind()?;
        file.write_all(&duplicate)?;
        z.size = duplicate.len() as u64;
        assert!(directory(&mut file, 0, &z, &c, |d, n| Ok((d, n))).is_err());
        let mut trailer = tempfile::tempfile()?;
        trailer.write_all(&z.trailer(1, 0))?;
        let parsed = End::read(&mut trailer)?;
        assert_eq!(
            (parsed.disk, parsed.offset, parsed.comment),
            (3, U32 + 256, z.comment)
        );
        Ok(())
    }

    #[test]
    fn record_boundaries_and_single_disk() -> Result<()> {
        let mut plan = Plan {
            unit: 65536,
            starts: vec![0],
        };
        assert_eq!(plan.reserve(65530, 30)?, (1, 0));
        assert_eq!(plan.reserve(65530 + 65536 * 2 + 1, 46)?, (3, 1));
        assert!(plan.reserve(65530 + 65536 * 2 + 1, 65537).is_err());
        let dir = tempfile::tempdir()?;
        let c = Cancel::default();
        let input = dir.path().join("small.txt");
        fs::write(&input, "hello")?;
        let mut draft = Draft::default();
        draft.add("", &[input], &c)?;
        let base = dir.path().join("one.zip");
        draft.save_spanned(&base, 65536, Save::default(), &c)?;
        assert!(!base.with_extension("z01").exists());
        Catalog::open(&base, "", &c)?.verify("", &c)?;
        Ok(())
    }

    #[test]
    fn directory_across_disks() -> Result<()> {
        check_directory(1500)
    }

    #[test]
    #[ignore = "large ZIP64 directory with 65536 entries"]
    fn zip64_directory_across_disks() -> Result<()> {
        check_directory(65536)
    }

    fn check_directory(count: i32) -> Result<()> {
        let temp = tempfile::tempdir()?;
        let base = temp.path().join("many.zip");
        let c = Cancel::default();
        let mut zip = zip::ZipWriter::new(tempfile::tempfile()?);
        for i in 0..count {
            zip.start_file(
                format!("sample-{i}.txt"),
                zip::write::SimpleFileOptions::default()
                    .compression_method(zip::CompressionMethod::Stored),
            )?;
            zip.write_all(&i32::to_le_bytes(i))?;
        }
        let mut file = zip.finish()?;
        let (cuts, body, tail) = layout(&mut file, 65536, &c)?;
        assert!(tail.len() > 65536);
        let mut stream = b"PK\x07\x08".to_vec();
        file.rewind()?;
        file.take(body).read_to_end(&mut stream)?;
        stream.extend(tail);
        for (i, range) in cuts.windows(2).enumerate() {
            let path = if i + 2 == cuts.len() {
                base.clone()
            } else {
                base.with_extension(format!("Z{:02}", i + 1))
            };
            fs::write(path, &stream[range[0] as usize..range[1] as usize])?;
        }
        let z = End::read(&mut File::open(&base)?)?;
        assert!(z.first < z.disk);
        let cat = Catalog::open(&base, "", &c)?;
        assert_eq!(cat.len(), count as usize);
        cat.verify("", &c)?;
        let mut corrupted = fs::read(&base)?;
        let pos = z.pos as usize;
        if count as usize >= U16 {
            assert_eq!(&corrupted[pos..pos + 4], b"PK\x06\x06");
            put(&mut corrupted, pos + 20, z.disk);
        } else {
            put(&mut corrupted, pos + 6, z.disk);
        }
        fs::write(&base, corrupted)?;
        assert!(Catalog::open(&base, "", &c).is_err());
        Ok(())
    }
    #[test]
    #[ignore = "requires 13 GiB free temporary space and 7z"]
    fn zip64_large_spanned_interop() -> Result<()> {
        check_large_spanned("")
    }
    #[test]
    #[ignore = "requires 13 GiB free temporary space and 7z"]
    fn zip64_encrypted_spanned_interop() -> Result<()> {
        check_large_spanned("zip64-test")
    }
    fn check_large_spanned(password: &str) -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let large = tmp.path().join("a.bin");
        let small = tmp.path().join("b.txt");
        let base = tmp.path().join("large.zip");
        let mut f = File::create(&large)?;
        f.seek(SeekFrom::Start(U32 + 12345))?;
        f.write_all(b"end")?;
        drop(f);
        fs::write(&small, b"after 4 GiB")?;
        let c = Cancel::default();
        let mut draft = Draft::default();
        draft.add("", &[large, small], &c)?;
        draft.save_spanned(
            &base,
            1 << 30,
            Save {
                level: Level::Store,
                password,
                ..Default::default()
            },
            &c,
        )?;
        let end = End::read(&mut File::open(&base)?)?;
        assert_eq!((end.disk, end.first, end.count), (4, 4, 2));
        let mut verifier = std::process::Command::new(
            std::env::var_os("FOLDARC_7Z").unwrap_or_else(|| "7z".into()),
        );
        verifier.arg("t");
        if !password.is_empty() {
            verifier.arg(format!("-p{password}"));
        }
        let status = verifier.arg(&base).status()?;
        assert!(status.success());
        let cat = Catalog::open(&base.with_extension("z01"), password, &c)?;
        assert_eq!(cat.size(0), U32 + 12348);
        cat.verify(password, &c)?;
        let mut bytes = Vec::new();
        cat.write_member(1, &mut bytes, password, &c)?;
        assert_eq!(bytes, b"after 4 GiB");
        Ok(())
    }
}
