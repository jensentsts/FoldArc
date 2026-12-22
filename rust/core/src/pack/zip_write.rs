//! Bounded ZIP encoding. Workers produce small archives in memory, the
//! original writer merges their compressed records in input order.
use super::*;
use crate::parallel::Helpers;
use std::io::{Cursor, Seek, SeekFrom};
use std::sync::mpsc::sync_channel;
use zip::ZipArchive;

const BATCH_BYTES: u64 = 1 << 20;
const BATCH_ITEMS: usize = 128;
const SAMPLE: usize = 64 << 10;

pub(super) fn append<W: Write + Seek>(
    out: &mut ZipWriter<W>,
    item: &Item,
    input: &mut dyn Read,
    level: Level,
    password: &str,
    cancel: &Cancel,
) -> Result<()> {
    let opts = SimpleFileOptions::default().large_file(item.size >= u32::MAX.into());
    if item.dir {
        out.add_directory(&item.name, opts)?;
        return Ok(());
    }
    let opts = match level {
        Level::Store => opts.compression_method(CompressionMethod::Stored),
        _ => opts
            .compression_method(CompressionMethod::Deflated)
            .compression_level(Some(match level {
                Level::Fast => 1,
                Level::Max => 9,
                _ => 6,
            })),
    };
    let opts = if password.is_empty() {
        opts
    } else {
        opts.with_aes_encryption(AesMode::Aes256, password)
    };
    out.start_file(&item.name, opts)?;
    copy_checked(input, out, item.size, cancel)
}

// First rule out structured input from the already buffered prefix. For
// high-entropy input, check real DEFLATE savings in three separate windows.
// A compressed header alone must not force the whole file to be stored.
fn incompressible(input: &mut dyn SourceReader, size: u64, cancel: &Cancel) -> Result<bool> {
    if size < 512 << 10 {
        return Ok(false);
    }
    let prefix = input.fill_buf()?;
    if prefix.len() < 4096 {
        return Ok(false);
    }
    let mut counts = [0u32; 256];
    for &b in &prefix[..4096] {
        let count = &mut counts[b as usize];
        *count += 1;
        if *count > 40 {
            return Ok(false);
        }
    }
    if counts.iter().any(|&n| n < 2) {
        return Ok(false);
    }
    let mut buf = [0u8; SAMPLE];
    let last = size - SAMPLE as u64;
    let mut store = true;
    for pos in [0, last / 2, last] {
        cancel.check()?;
        if pos != 0 {
            input.seek(SeekFrom::Start(pos))?;
        }
        input.read_exact(&mut buf)?;
        let mut trial = flate2::write::DeflateEncoder::new(io::sink(), flate2::Compression::fast());
        trial.write_all(&buf)?;
        trial.try_finish()?;
        if trial.total_out() < SAMPLE as u64 {
            store = false;
            break;
        }
    }
    input.rewind()?;
    Ok(store)
}

fn encode<W: Write + Seek>(
    out: &mut ZipWriter<W>,
    items: &[Item],
    options: &Save<'_>,
    cancel: &Cancel,
) -> Result<()> {
    for item in items {
        cancel.check()?;
        item.with_input(|input| {
            let mut level = options.level;
            if matches!(level, Level::Fast | Level::Normal)
                && incompressible(input, item.size, cancel)?
            {
                level = Level::Store;
            }
            append(out, item, input, level, options.password, cancel)
        })?;
    }
    Ok(())
}

// Limit both bytes and entry metadata. A file exceeding the limit is
// always streamed by the caller and never queued for a helper.
fn take_batch<'a>(rest: &mut &'a [Item]) -> &'a [Item] {
    let mut left = BATCH_BYTES;
    let mut names = 64 << 10;
    let mut count = 0;
    for item in rest.iter().take(BATCH_ITEMS) {
        if item.size > left || item.name.len() > names {
            break;
        }
        left -= item.size;
        names -= item.name.len();
        count += 1;
    }
    let (batch, tail) = rest.split_at(count);
    *rest = tail;
    batch
}

fn stage(
    items: &[Item],
    options: &Save<'_>,
    cancel: &Cancel,
) -> Result<ZipArchive<Cursor<Vec<u8>>>> {
    let mut zip = ZipWriter::new(Cursor::new(Vec::new()));
    encode(&mut zip, items, options, cancel)?;
    Ok(zip.finish_into_readable()?)
}

pub(super) fn write_new(
    out: &mut ZipWriter<Sink<'_>>,
    items: &[Item],
    options: &Save<'_>,
    cancel: &Cancel,
) -> Result<()> {
    let mut wanted: usize = 0;
    if options.level != Level::Store && options.password.is_empty() {
        // Bound preparation even for a collection of many oversized files.
        let mut rest = &items[..items.len().min(4 * BATCH_ITEMS)];
        while !rest.is_empty() && wanted < 4 {
            cancel.check()?;
            if take_batch(&mut rest).is_empty() {
                rest = &rest[1..];
            } else {
                wanted += 1;
            }
        }
    }
    let helpers = Helpers::claim(wanted.saturating_sub(1));
    write_batches(out, items, options, cancel, helpers.count())
}

fn write_batches<W: Write + Seek>(
    out: &mut ZipWriter<W>,
    items: &[Item],
    options: &Save<'_>,
    cancel: &Cancel,
    workers: usize,
) -> Result<()> {
    if workers == 0 {
        for (i, item) in items.iter().enumerate() {
            cancel.report(i, items.len() + 1);
            encode(out, std::slice::from_ref(item), options, cancel)?;
        }
        return Ok(());
    }
    std::thread::scope(|scope| {
        let mut pool = Vec::with_capacity(workers);
        for _ in 0..workers {
            // No backlog: a worker holds at most one batch until it is merged.
            let (send, jobs) = sync_channel::<&[Item]>(0);
            let (done, recv) = sync_channel(0);
            let worker = std::thread::Builder::new().spawn_scoped(scope, move || {
                for batch in jobs {
                    if done.send(stage(batch, options, cancel)).is_err() {
                        break;
                    }
                }
            });
            if worker.is_err() {
                break;
            }
            pool.push((send, recv));
        }
        let mut rest = items;
        while !rest.is_empty() {
            cancel.check()?;
            cancel.report(items.len() - rest.len(), items.len() + 1);
            let mut first = take_batch(&mut rest);
            if first.is_empty() {
                (first, rest) = rest.split_at(1);
            }
            let mut active = 0;
            for (send, _) in &pool {
                let batch = take_batch(&mut rest);
                if batch.is_empty() {
                    break;
                }
                send.send(batch).map_err(|_| "压缩线程已停止")?;
                active += 1;
            }
            encode(out, first, options, cancel)?;
            for (_, recv) in &pool[..active] {
                let part = recv.recv()??;
                cancel.check()?;
                out.merge_archive(part)?;
            }
        }
        Ok(())
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn noisy(size: usize) -> Vec<u8> {
        let mut v = 71u32;
        (0..size)
            .map(|_| {
                v ^= v << 13;
                v ^= v >> 17;
                v ^= v << 5;
                v as u8
            })
            .collect()
    }

    #[test]
    fn probes_are_conservative_and_restore_stream_position() -> Result<()> {
        let cancel = Cancel::default();
        let mut bytes = noisy(1 << 20);
        for pos in [None, Some(0), Some(500_000), Some(1_000_000)] {
            let mut data = bytes.clone();
            if let Some(i) = pos {
                data[i..i + 20_000].fill(0);
            }
            let n = data.len();
            let mut reader = Cursor::new(data);
            assert_eq!(
                incompressible(&mut reader, n as u64, &cancel)?,
                pos.is_none()
            );
            assert_eq!(reader.position(), 0);
        }
        cancel.stop();
        assert!(incompressible(&mut Cursor::new(&mut bytes), 1 << 20, &cancel).is_err());
        Ok(())
    }

    #[test]
    fn batches_merge_in_order_with_streamed_and_empty_entries() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let cancel = Cancel::default();
        let mut draft = Draft::default();
        let paths: Vec<_> = (0..9)
            .map(|n| tmp.path().join(format!("页{n}.bin")))
            .collect();
        for (i, path) in paths.iter().enumerate() {
            match i {
                1 => fs::write(path, noisy(550_000))?,
                3 => fs::write(path, [])?,
                4 => fs::create_dir(path)?,
                6 => fs::write(path, vec![66; 1_200_000])?,
                _ => fs::write(path, vec![i as u8; 530_000])?,
            }
        }
        draft.add("", &paths, &cancel)?;
        for (workers, level) in [(0, Level::Normal), (3, Level::Normal), (2, Level::Max)] {
            let mut out = ZipWriter::new(Cursor::new(Vec::new()));
            write_batches(
                &mut out,
                &draft.items,
                &Save {
                    level,
                    ..Default::default()
                },
                &cancel,
                workers,
            )?;
            let mut archive = ZipArchive::new(out.finish()?)?;
            assert_eq!(archive.len(), paths.len());
            for (i, path) in paths.iter().enumerate() {
                let mut f = archive.by_index(i)?;
                assert_eq!(
                    f.name()?.trim_end_matches('/'),
                    path.file_name().unwrap().to_str().unwrap()
                );
                assert_eq!(f.is_dir(), path.is_dir());
                if path.is_file() {
                    let mut actual = Vec::new();
                    f.read_to_end(&mut actual)?;
                    assert_eq!(actual, fs::read(path)?);
                    let stored = i == 1 && level == Level::Normal;
                    assert_eq!(f.compression() == CompressionMethod::Stored, stored);
                }
            }
        }
        // A changed helper input must invalidate the whole save, even after
        // the main writer has committed the first batch to the temporary file.
        fs::write(&paths[1], b"changed")?;
        let dest = tmp.path().join("failed.zip");
        assert!(draft.save(&dest, Save::default(), &cancel).is_err());
        assert!(!dest.exists());
        assert_eq!(fs::read_dir(tmp.path())?.count(), paths.len());
        Ok(())
    }
}
