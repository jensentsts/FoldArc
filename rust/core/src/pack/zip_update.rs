//! Reuse compressed bytes when the user edits a ZIP without requesting a
//! different encoder. Keep the same streaming directory reader as extraction.
use super::*;
use std::io::{Seek, SeekFrom};

// std::io::copy retries Interrupted errors, so translate a cancellation here.
// Check once per buffer refill, including inside one very large member.
struct Input<'a>(File, &'a Cancel);
impl Read for Input<'_> {
    fn read(&mut self, data: &mut [u8]) -> io::Result<usize> {
        self.1.check().map_err(io::Error::other)?;
        self.0.read(data)
    }
}
impl Seek for Input<'_> {
    fn seek(&mut self, pos: SeekFrom) -> io::Result<u64> {
        self.0.seek(pos)
    }
}

pub(super) fn copy(
    catalog: &Catalog,
    out: &mut ZipWriter<Sink<'_>>,
    pending: &mut HashMap<usize, &Item>,
    total: usize,
    cancel: &Cancel,
) -> Result<()> {
    catalog.unchanged()?;
    let ordinals: HashMap<_, _> = pending
        .keys()
        .map(|&id| (catalog.info(id).ordinal, id))
        .collect();
    let mut entries = crate::archive::zip_reader(catalog.stream_path())?;
    let mut body = BufReader::with_capacity(
        128 * 1024,
        Input(File::open(catalog.stream_path())?, cancel),
    );
    for (index, entry) in entries.files()?.enumerate() {
        cancel.check()?;
        let entry = entry?;
        let Some(&id) = ordinals.get(&index) else {
            continue;
        };
        // These readers never consume payload while constructing the decoder.
        // Other codecs retain the regular checked decode/encode path.
        if !matches!(
            entry.compression(),
            CompressionMethod::Stored | CompressionMethod::Deflated
        ) {
            continue;
        }
        let item = pending.remove(&id).ok_or("条目发生变化，请刷新")?;
        if entry.encrypted()
            || entry.is_dir()
            || entry.is_symlink()
            || entry.size() != item.size
            || Some(entry.compressed_size()) != catalog.info(id).packed
            || member_path(&entry.name()?, false)? != catalog.relative(id)
        {
            return Err("条目发生变化，请刷新".into());
        }
        let file = entry.with_reader(
            &mut body,
            zip::ZipReadOptions::new().enforce_header_consistency(true),
        )?;
        let end = file
            .data_start()
            .and_then(|start| start.checked_add(file.compressed_size()))
            .filter(|&n| n <= catalog.stamp.size)
            .ok_or("ZIP 文件数据不完整")?;
        out.raw_copy_file_rename(file, &item.name)?;
        if body.stream_position()? != end {
            return Err("ZIP 文件数据不完整".into());
        }
        cancel.report(total - 1 - pending.len(), total);
    }
    catalog.unchanged()
}
