//! RAR 5 store writer. Patch the two CRCs on the unpublished temporary
//! file, so a mutable input is read only once.
use crate::catalog::{Cancel, MAX_ITEMS, Result};
use std::io::{self, Read, Seek, SeekFrom, Write};
use std::path::Path;
pub fn options(password: &str) -> rars::ArchiveReadOptions<'_> {
    rars::ArchiveReadOptions::with_optional_password(
        (!password.is_empty()).then_some(password.as_bytes()),
    )
    .with_max_header_count(MAX_ITEMS as u64 + 16)
    .with_max_header_bytes(128 << 20)
    .with_max_reader_workspace_bytes(256 << 20)
    .with_max_rar50_dictionary_bytes(128 << 20)
    .with_max_member_output_bytes(256 << 30)
    .with_threads(1)
}
pub fn open(path: &Path, password: &str) -> Result<rars::Archive> {
    Ok(rars::ArchiveReader::read_reader_with_options(
        std::fs::File::open(path)?,
        options(password),
    )?)
}
fn var(buf: &mut Vec<u8>, mut n: u64) {
    while n >= 128 {
        buf.push(n as u8 | 128);
        n >>= 7
    }
    buf.push(n as u8);
}
fn block(out: &mut dyn Write, body: &[u8]) -> io::Result<()> {
    let mut b = Vec::with_capacity(body.len() + 10);
    var(&mut b, body.len() as u64);
    b.extend(body);
    out.write_all(&crc32fast::hash(&b).to_le_bytes())?;
    out.write_all(&b)
}
pub fn begin(w: &mut dyn Write) -> io::Result<()> {
    w.write_all(b"Rar!\x1a\x07\x01\x00")?;
    block(w, &[1, 0, 0])
}
pub fn end(w: &mut dyn Write) -> io::Result<()> {
    block(w, &[5, 0, 0])?;
    w.flush()
}
pub fn append(
    w: &mut (impl Write + Seek),
    name: &str,
    dir: bool,
    size: u64,
    reader: &mut dyn Read,
    cancel: &Cancel,
) -> Result<()> {
    let mut body = vec![2, 2];
    var(&mut body, size);
    body.push(if dir { 1 } else { 4 });
    var(&mut body, size);
    body.push(if dir { 16 } else { 32 });
    let crc = body.len();
    if !dir {
        body.extend([0; 4]);
    }
    body.extend([0, 0]);
    var(&mut body, name.len() as u64);
    body.extend(name.as_bytes());
    let start = w.stream_position()?;
    block(w, &body)?;
    if dir {
        return Ok(());
    }
    let mut sum = crc32fast::Hasher::new();
    let mut left = size;
    let mut buf = [0; 65536];
    while left > 0 {
        cancel.check()?;
        let len = left.min(buf.len() as u64) as usize;
        reader.read_exact(&mut buf[..len])?;
        w.write_all(&buf[..len])?;
        sum.update(&buf[..len]);
        left -= len as u64;
    }
    body[crc..crc + 4].copy_from_slice(&sum.finalize().to_le_bytes());
    let end = w.stream_position()?;
    w.seek(SeekFrom::Start(start))?;
    block(w, &body)?;
    w.seek(SeekFrom::Start(end))?;
    Ok(())
}
