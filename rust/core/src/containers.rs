//! Random-access containers: ar (GNU/BSD), newc/crc/odc cpio and
//! ISO 9660 / Joliet. Keep offsets, never buffer a member's body.
use crate::archive::member_path;
use crate::catalog::{Cancel, Format, MAX_ITEMS, Result};
use std::{
    collections::{HashSet, VecDeque},
    fs::File,
    io::{self, Read, Seek, SeekFrom},
    path::Path,
};
pub struct Entry {
    pub name: String,
    pub dir: bool,
    pub size: u64,
    blocks: Vec<(u64, u64)>,
    checksum: Option<u32>,
}
#[derive(Default)]
struct Index {
    items: Vec<Entry>,
    names: usize,
    length: u64,
}
impl Index {
    fn add(
        &mut self,
        name: &str,
        dir: bool,
        start: u64,
        len: u64,
        checksum: Option<u32>,
    ) -> Result<()> {
        if start.checked_add(len).is_none_or(|end| end > self.length) {
            return Err("条目超出容器边界".into());
        }
        let name = member_path(name, dir)?;
        if dir && name.is_empty() {
            return Ok(());
        }
        self.names += name.len();
        if self.items.len() >= MAX_ITEMS || self.names > 128 << 20 {
            return Err("容器索引过大".into());
        }
        self.items.push(Entry {
            name,
            dir,
            size: if dir { 0 } else { len },
            blocks: vec![(start, len)],
            checksum,
        });
        Ok(())
    }
    fn ar(&mut self, f: &mut File, c: &Cancel) -> Result<()> {
        if &read::<8>(f, 0)? != b"!<arch>\n" {
            return Err("无法读取 ar 文件头".into());
        }
        let mut pos = 8;
        let mut table = vec![];
        while pos < self.length {
            c.check()?;
            let b = read::<60>(f, pos)?;
            if &b[58..] != b"\x60\n" {
                return Err("ar 头损坏".into());
            }
            let size = number(&b[48..58], 10)?;
            let start = pos + 60;
            let end = start
                .checked_add(size)
                .filter(|&n| n <= self.length)
                .ok_or("ar 内容不完整")?;
            pos = end.next_multiple_of(2);
            let id = std::str::from_utf8(&b[..16])?.trim_end();
            match id {
                "/" | "/SYM64/" | "__.SYMDEF" | "__.SYMDEF SORTED" => continue,
                "//" => {
                    if size > 16 << 20 {
                        return Err("ar 文件名表过大".into());
                    }
                    table.resize(size as usize, 0);
                    f.read_exact(&mut table)?;
                }
                _ if id.starts_with("#1/") => {
                    let n = id[3..].parse::<u64>()?;
                    if n > size || n > 32768 {
                        return Err("ar 名称长度不正确".into());
                    }
                    let mut bytes = vec![0; n as usize];
                    f.read_exact(&mut bytes)?;
                    let name = std::str::from_utf8(&bytes)?.trim_end_matches('\0');
                    if !name.starts_with("__.SYMDEF") {
                        self.add(name, false, start + n, size - n, None)?;
                    }
                }
                _ if id.starts_with('/') => {
                    let offset = id[1..].parse::<usize>()?;
                    let name = table
                        .get(offset..)
                        .ok_or("ar 长名称越界")?
                        .split(|b| *b == b'\n' || *b == 0)
                        .next()
                        .ok_or("缺少 ar 名称")?;
                    self.add(
                        std::str::from_utf8(name)?.trim_end_matches('/'),
                        false,
                        start,
                        size,
                        None,
                    )?;
                }
                _ => self.add(id.trim_end_matches('/'), false, start, size, None)?,
            }
        }
        Ok(())
    }
    fn cpio(&mut self, f: &mut File, c: &Cancel) -> Result<()> {
        let mut pos = 0;
        loop {
            c.check()?;
            let magic = read::<6>(f, pos)?;
            let (mode, n, len, align, checksum) = match &magic {
                b"070701" | b"070702" => {
                    let b = read::<110>(f, pos)?;
                    let field = |i: usize| number(&b[i..i + 8], 16);
                    let sum = if magic[5] == b'2' {
                        Some(field(102)? as u32)
                    } else {
                        None
                    };
                    (field(14)?, field(94)?, field(54)?, 4, sum)
                }
                b"070707" => {
                    let b = read::<76>(f, pos)?;
                    (
                        number(&b[18..24], 8)?,
                        number(&b[59..65], 8)?,
                        number(&b[65..76], 8)?,
                        1,
                        None,
                    )
                }
                _ => return Err("不支持的 CPIO 版本".into()),
            };
            if !(1..=32769).contains(&n) {
                return Err("CPIO 名称长度不正确".into());
            }
            let mut bytes = vec![0; n as usize];
            f.read_exact(&mut bytes)?;
            if bytes.pop() != Some(0) {
                return Err("CPIO 名称未终止".into());
            }
            let decoded = match std::str::from_utf8(&bytes) {
                Ok(s) => std::borrow::Cow::Borrowed(s),
                Err(_) => encoding_rs::GBK
                    .decode_without_bom_handling_and_without_replacement(&bytes)
                    .ok_or("无法解码 CPIO 路径")?,
            };
            let name = decoded.as_ref();
            if name == "TRAILER!!!" {
                break;
            }
            let start = f.stream_position()?.next_multiple_of(align);
            let dir = match mode & 0o170000 {
                0o040000 => true,
                0 | 0o100000 => false,
                _ => return Err("CPIO 含链接或设备，无法安全展开".into()),
            };
            self.add(name, dir, start, len, checksum)?;
            pos = (start + len).next_multiple_of(align);
        }
        Ok(())
    }
    fn iso(&mut self, f: &mut File, c: &Cancel) -> Result<()> {
        let mut root = None;
        for sector in 16..80 {
            c.check()?;
            let v = read::<2048>(f, sector * 2048)?;
            if &v[1..6] != b"CD001" || v[6] != 1 {
                return Err("ISO 卷描述符无效".into());
            }
            if v[0] == 255 {
                break;
            }
            let wide = v[0] == 2 && matches!(&v[88..91], b"%/@" | b"%/C" | b"%/E");
            if wide || v[0] == 1 && root.is_none() {
                let unit = u16::from_le_bytes([v[128], v[129]]) as u64;
                if !matches!(unit, 512 | 1024 | 2048 | 4096) || v[156] < 34 {
                    return Err("ISO 逻辑块无效".into());
                }
                root = Some((wide, unit, u32le(&v[158..]) * unit, u32le(&v[166..])));
            }
        }
        let (wide, unit, offset, len) = root.ok_or("缺少 ISO 根目录")?;
        let mut queue = VecDeque::from([(String::new(), offset, len)]);
        let mut seen = HashSet::new();
        let mut budget = 256u64 << 20;
        while let Some((prefix, start, size)) = queue.pop_front() {
            if !seen.insert(start) || start + size > self.length || size > budget {
                return Err("ISO 目录循环、截断或过大".into());
            }
            budget -= size;
            let mut pos = start;
            let end = start + size;
            let mut more = false;
            while pos < end {
                c.check()?;
                let n = read::<1>(f, pos)?[0] as usize;
                if n == 0 {
                    pos = (pos + 1).next_multiple_of(2048);
                    continue;
                }
                if n < 34 || pos + n as u64 > end {
                    return Err("ISO 目录记录损坏".into());
                }
                let mut b = [0; 255];
                b[0] = n as u8;
                f.read_exact(&mut b[1..n])?;
                pos += n as u64;
                let raw = b[..n]
                    .get(33..33 + b[32] as usize)
                    .ok_or("ISO 文件名越界")?;
                if matches!(raw, [0] | [1]) {
                    continue;
                }
                let mut leaf = if wide {
                    if !raw.len().is_multiple_of(2) {
                        return Err("Joliet 文件名不完整".into());
                    }
                    String::from_utf16(
                        &raw.as_chunks::<2>()
                            .0
                            .iter()
                            .copied()
                            .map(u16::from_be_bytes)
                            .collect::<Vec<_>>(),
                    )?
                } else {
                    std::str::from_utf8(raw)?.to_owned()
                };
                if let Some((name, version)) = leaf.rsplit_once(';')
                    && version.parse::<u16>().is_ok()
                {
                    leaf = name.trim_end_matches('.').to_owned();
                }
                crate::archive::component(&leaf)?;
                let name = format!("{prefix}{leaf}");
                let dir = b[25] & 2 != 0;
                let loc = (u32le(&b[2..]) + b[1] as u64) * unit;
                let len = u32le(&b[10..]);
                if b[26] != 0 || b[27] != 0 || loc + len > self.length {
                    return Err("ISO 范围无效或使用了交错存储".into());
                }
                if more {
                    let entry = self.items.last_mut().ok_or("ISO 多段文件不连续")?;
                    if entry.name != name || dir || entry.blocks.len() >= 65536 {
                        return Err("ISO 多段文件损坏".into());
                    }
                    entry.blocks.push((loc, len));
                    entry.size = entry.size.checked_add(len).ok_or("ISO 文件过大")?;
                } else {
                    self.add(&name, dir, loc, len, None)?;
                }
                more = b[25] & 128 != 0;
                if dir {
                    if more {
                        return Err("ISO 目录不支持多段".into());
                    }
                    queue.push_back((format!("{name}/"), loc, len));
                }
            }
            if more {
                return Err("ISO 文件缺少最后一段".into());
            }
        }
        Ok(())
    }
}
fn read<const N: usize>(file: &mut File, offset: u64) -> io::Result<[u8; N]> {
    let mut buf = [0; N];
    file.seek(SeekFrom::Start(offset))?;
    file.read_exact(&mut buf)?;
    Ok(buf)
}
pub(crate) fn udf_only(path: &Path, cancel: &Cancel) -> Result<bool> {
    let mut file = File::open(path)?;
    let mut udf = false;
    for sector in 16..128.min(file.metadata()?.len() / 2048) {
        cancel.check()?;
        let v = read::<2048>(&mut file, sector * 2048)?;
        match &v[1..6] {
            b"NSR02" | b"NSR03" => udf = true,
            b"CD001" if matches!(v[0], 1 | 2) => return Ok(false),
            _ => {}
        }
    }
    Ok(udf)
}

fn u32le(bytes: &[u8]) -> u64 {
    u32::from_le_bytes([bytes[0], bytes[1], bytes[2], bytes[3]]) as u64
}
fn number(buf: &[u8], radix: u32) -> Result<u64> {
    Ok(u64::from_str_radix(
        std::str::from_utf8(buf)?.trim(),
        radix,
    )?)
}
pub fn list(path: &Path, format: Format, c: &Cancel) -> Result<Vec<Entry>> {
    let mut f = File::open(path)?;
    let mut index = Index {
        length: f.metadata()?.len(),
        ..Index::default()
    };
    match format {
        Format::Iso => index.iso(&mut f, c)?,
        Format::Ar => index.ar(&mut f, c)?,
        Format::Cpio => index.cpio(&mut f, c)?,
        _ => return Err("容器格式无效".into()),
    }
    Ok(index.items)
}
impl Entry {
    pub fn reader<'a>(&'a self, file: &'a mut File) -> Reader<'a> {
        Reader {
            file,
            entry: self,
            next: 0,
            left: 0,
            sum: 0,
        }
    }
}
pub struct Reader<'a> {
    file: &'a mut File,
    entry: &'a Entry,
    next: usize,
    left: u64,
    sum: u32,
}
impl Read for Reader<'_> {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        if buf.is_empty() {
            return Ok(0);
        }
        while self.left == 0 {
            let Some(&(pos, len)) = self.entry.blocks.get(self.next) else {
                if self.entry.checksum.is_some_and(|sum| sum != self.sum) {
                    return Err(io::Error::new(io::ErrorKind::InvalidData, "CPIO 校验失败"));
                }
                return Ok(0);
            };
            self.file.seek(SeekFrom::Start(pos))?;
            self.next += 1;
            self.left = len;
        }
        let max = self.left.min(buf.len() as u64) as usize;
        let n = self.file.read(&mut buf[..max])?;
        if n == 0 {
            return Err(io::ErrorKind::UnexpectedEof.into());
        }
        self.left -= n as u64;
        if let Some(check) = self.entry.checksum {
            self.sum = buf[..n]
                .iter()
                .fold(self.sum, |v, b| v.wrapping_add(u32::from(*b)));
            if self.left == 0 && self.next == self.entry.blocks.len() && check != self.sum {
                return Err(io::Error::new(io::ErrorKind::InvalidData, "CPIO 校验失败"));
            }
        }
        Ok(n)
    }
}
