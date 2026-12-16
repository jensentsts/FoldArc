//! ISO 9660 and Joliet directories share the same streamed file extents.
use super::*;
const SECTOR: u64 = 2048;
const EXTENT: u64 = 0xfffff800;
struct Node {
    id: Vec<u8>,
    parent: usize,
    children: Vec<usize>,
    number: u16,
    dir: bool,
    sector: u64,
    size: u64,
}
struct Tree {
    wide: bool,
    nodes: Vec<Node>,
    dirs: Vec<usize>,
    table: u64,
    table_len: u64,
}
fn dual16(out: &mut [u8], n: u16) {
    out[..2].copy_from_slice(&n.to_le_bytes());
    out[2..4].copy_from_slice(&n.to_be_bytes());
}
fn dual32(out: &mut [u8], n: u64) {
    out[..4].copy_from_slice(&(n as u32).to_le_bytes());
    out[4..8].copy_from_slice(&(n as u32).to_be_bytes());
}
fn utf16(s: &str) -> Vec<u8> {
    s.encode_utf16().flat_map(u16::to_be_bytes).collect()
}
fn rec(b: &mut [u8], node: &Node, id: &[u8], off: u64) {
    b[0] = (33 + id.len()).next_multiple_of(2) as u8;
    dual32(&mut b[2..], node.sector + off / SECTOR);
    dual32(&mut b[10..], (node.size - off).min(EXTENT));
    b[18..25].copy_from_slice(&[126, 1, 1, 0, 0, 0, 0]);
    b[25] = if node.dir {
        2
    } else if node.size - off > EXTENT {
        128
    } else {
        0
    };
    dual16(&mut b[28..], 1);
    b[32] = id.len() as u8;
    b[33..33 + id.len()].copy_from_slice(id);
}
impl Tree {
    fn prepare(items: &[Item], wide: bool, sector: &mut u64) -> Result<Self> {
        let mut map = HashMap::from([("", 0usize)]);
        let mut nodes = vec![Node {
            id: vec![0],
            dir: true,
            parent: 0,
            children: vec![],
            number: 1,
            size: 0,
            sector: 0,
        }];
        for (i, item) in items.iter().enumerate() {
            let path = item.name.trim_end_matches('/');
            let name = path.rsplit('/').next().ok_or("ISO 名称无效")?;
            let id = if wide {
                let encoded = utf16(name);
                if encoded.len() > 128 || name.contains(';') || name.ends_with('.') {
                    return Err(format!("Joliet 名称过长或包含不支持的字符 {name}").into());
                }
                encoded
            } else if item.dir {
                format!("D{i:07X}").into_bytes()
            } else {
                let ext = name
                    .rsplit_once('.')
                    .map(|(_, e)| e.to_ascii_uppercase())
                    .filter(|s| {
                        !s.is_empty()
                            && s.len() <= 3
                            && s.bytes().all(|b| b.is_ascii_alphanumeric())
                    })
                    .unwrap_or_else(|| "BIN".into());
                format!("F{i:07X}.{ext};1").into_bytes()
            };
            if item.dir {
                map.insert(path, i + 1);
            }
            nodes.push(Node {
                id,
                parent: 0,
                children: vec![],
                dir: item.dir,
                number: 0,
                sector: 0,
                size: item.size,
            });
        }
        for (i, item) in items.iter().enumerate() {
            let parent = item
                .name
                .trim_end_matches('/')
                .rsplit_once('/')
                .map_or("", |v| v.0);
            let p = *map.get(parent).ok_or("缺少 ISO 上级目录")?;
            nodes[i + 1].parent = p;
            nodes[p].children.push(i + 1);
        }
        let mut dirs = vec![0];
        let mut pos = 0;
        let mut table_len = 0;
        while pos < dirs.len() {
            let i = dirs[pos];
            pos += 1;
            nodes[i].number = pos.try_into().map_err(|_| "ISO 目录数超过限制")?;
            table_len += 8 + (nodes[i].id.len() as u64).next_multiple_of(2);
            dirs.extend(nodes[i].children.iter().copied().filter(|&j| nodes[j].dir));
        }
        let mut t = Tree {
            nodes,
            dirs,
            wide,
            table: *sector,
            table_len,
        };
        *sector += 2 * table_len.div_ceil(SECTOR);
        for &i in &t.dirs {
            let len = t.directory(i, None)?;
            t.nodes[i].size = len;
            t.nodes[i].sector = *sector;
            *sector += len / SECTOR;
        }
        Ok(t)
    }
    fn directory(&self, i: usize, mut buf: Option<&mut [u8]>) -> Result<u64> {
        let dir = &self.nodes[i];
        let mut pos = 68usize;
        if let Some(b) = buf.as_deref_mut() {
            rec(b, dir, &[0], 0);
            rec(&mut b[34..], &self.nodes[dir.parent], &[1], 0);
        }
        for &j in &dir.children {
            let n = &self.nodes[j];
            let len = (33 + n.id.len()).next_multiple_of(2);
            let parts = if n.dir {
                1
            } else {
                n.size.div_ceil(EXTENT).max(1)
            };
            if parts > 4096 {
                return Err("文件超过 ISO 容量".into());
            }
            for part in 0..parts {
                if pos % 2048 + len > 2048 {
                    pos = pos.next_multiple_of(2048);
                }
                if pos + len > 128 << 20 {
                    return Err("ISO 目录过大".into());
                }
                if let Some(b) = buf.as_deref_mut() {
                    rec(&mut b[pos..], n, &n.id, part * EXTENT);
                }
                pos += len;
            }
        }
        Ok((pos as u64).next_multiple_of(SECTOR))
    }
    fn descriptor(&self, total: u64) -> [u8; 2048] {
        let mut b = [0; 2048];
        b[..7].copy_from_slice(b"\x01CD001\x01");
        b[8..72].fill(b' ');
        b[190..813].fill(b' ');
        b[40..47].copy_from_slice(b"FOLDARC");
        b[574..581].copy_from_slice(b"FOLDARC");
        if self.wide {
            b[0] = 2;
            b[88..91].copy_from_slice(b"%/E");
            for i in (8..72).step_by(2).chain((190..813).step_by(2)) {
                b[i] = 0;
                b[i + 1] = b' ';
            }
            for i in [40, 574] {
                b[i..i + 14].copy_from_slice(&utf16("FOLDARC"));
            }
        }
        dual32(&mut b[80..], total);
        dual16(&mut b[120..], 1);
        dual16(&mut b[124..], 1);
        dual16(&mut b[128..], 2048);
        dual32(&mut b[132..], self.table_len);
        b[140..144].copy_from_slice(&(self.table as u32).to_le_bytes());
        b[148..152].copy_from_slice(
            &((self.table + self.table_len.div_ceil(SECTOR)) as u32).to_be_bytes(),
        );
        rec(&mut b[156..], &self.nodes[0], &[0], 0);
        for i in [813, 830, 847, 864] {
            b[i..i + 16].fill(b'0');
        }
        b[881] = 1;
        b
    }
    fn emit(&self, w: &mut dyn Write, c: &Cancel) -> Result<()> {
        for little in [true, false] {
            let mut buf = vec![0; self.table_len.next_multiple_of(SECTOR) as usize];
            let mut p = 0;
            for &i in &self.dirs {
                let d = &self.nodes[i];
                let start = d.sector as u32;
                let parent = self.nodes[d.parent].number;
                buf[p] = d.id.len() as u8;
                buf[p + 2..p + 6].copy_from_slice(&if little {
                    start.to_le_bytes()
                } else {
                    start.to_be_bytes()
                });
                buf[p + 6..p + 8].copy_from_slice(&if little {
                    parent.to_le_bytes()
                } else {
                    parent.to_be_bytes()
                });
                buf[p + 8..p + 8 + d.id.len()].copy_from_slice(&d.id);
                p += 8 + d.id.len().next_multiple_of(2);
            }
            w.write_all(&buf)?;
        }
        for &i in &self.dirs {
            c.check()?;
            let mut buf = vec![0; self.nodes[i].size as usize];
            self.directory(i, Some(&mut buf))?;
            w.write_all(&buf)?;
        }
        Ok(())
    }
}
pub(super) fn write(f: &mut File, d: &Draft, opts: &Save<'_>, c: &Cancel) -> Result<()> {
    if !opts.password.is_empty() {
        return Err("ISO 不支持密码".into());
    }
    let mut pos = 19;
    let mut primary = Tree::prepare(&d.items, false, &mut pos)?;
    let mut joliet = Tree::prepare(&d.items, true, &mut pos)?;
    for (i, item) in d.items.iter().enumerate() {
        if !item.dir {
            primary.nodes[i + 1].sector = pos;
            joliet.nodes[i + 1].sector = pos;
            pos += item.size.div_ceil(SECTOR);
            if pos > u32::MAX as u64 {
                return Err("ISO 总大小超过 8 TiB".into());
            }
        }
    }
    let mut out = BufWriter::new(f);
    out.write_all(&[0; 32768])?;
    out.write_all(&primary.descriptor(pos))?;
    out.write_all(&joliet.descriptor(pos))?;
    let mut end = [0; 2048];
    end[..7].copy_from_slice(b"\xffCD001\x01");
    out.write_all(&end)?;
    primary.emit(&mut out, c)?;
    joliet.emit(&mut out, c)?;
    for item in d.items.iter().filter(|v| !v.dir) {
        c.check()?;
        match &item.source {
            Source::Disk(path, stamp) => {
                if fs::symlink_metadata(path)?.is_symlink() || Stamp::read(path)? != *stamp {
                    return Err("文件已变化".into());
                }
                copy_checked(&mut File::open(path)?, &mut out, item.size, c)?;
                if Stamp::read(path)? != *stamp {
                    return Err("保存时源文件已变化".into());
                }
            }
            Source::Template(data) => out.write_all(data)?,
            Source::Empty => {}
            Source::Member(id) => d.original.as_ref().ok_or("缺少原包")?.visit(
                &[*id],
                opts.input_password,
                c,
                |_, r| copy_checked(r, &mut out, item.size, c),
            )?,
        }
        out.write_all(&[0; 2048][..((SECTOR - item.size % SECTOR) % SECTOR) as usize])?;
    }
    out.flush()?;
    Ok(())
}
