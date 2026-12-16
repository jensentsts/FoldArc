//! Single-file streams and their TAR counterparts share the same codecs.
use crate::catalog::Result;
use crate::formats::Codec;
use crate::pack::Level;
use bzip2::{read::MultiBzDecoder, write::BzEncoder};
use flate2::{
    Compression,
    read::{MultiGzDecoder, ZlibDecoder},
    write::{GzEncoder, ZlibEncoder},
};
use lz4_flex::frame::{FrameDecoder, FrameEncoder};
use lzma_rust2::{LzmaOptions, LzmaReader, LzmaWriter, XzOptions, XzReader, XzWriter};
use std::fs::File;
use std::io::{self, BufReader, BufWriter, Read, Write};
use std::path::Path;
const BUF: usize = 128 * 1024;
pub(crate) fn reader(path: &Path, codec: Option<Codec>) -> Result<Box<dyn Read>> {
    let input = BufReader::with_capacity(BUF, File::open(path)?);
    Ok(match codec {
        None => Box::new(input),
        Some(Codec::Gz) => Box::new(MultiGzDecoder::new(input)),
        Some(Codec::Zlib) => Box::new(ZlibDecoder::new(input)),
        Some(Codec::Bz2) => Box::new(MultiBzDecoder::new(input)),
        Some(Codec::Lz4) => Box::new(FrameDecoder::new(input)),
        Some(Codec::Br) => Box::new(brotli::Decompressor::new(input, BUF)),
        Some(Codec::Sz) => Box::new(snap::read::FrameDecoder::new(input)),
        Some(Codec::Zst) => {
            let mut d = zstd::stream::read::Decoder::with_buffer(input)?;
            d.window_log_max(27)?;
            Box::new(d)
        }
        Some(Codec::Xz) => Box::new(XzReader::new_mem_limit(input, true, 128 * 1024)),
        Some(Codec::Lzma) => Box::new(LzmaReader::new_mem_limit(input, 128 * 1024, None)?),
    })
}

type Sink<'a> = BufWriter<&'a mut File>;
pub(crate) enum Stream<'a> {
    Raw(Sink<'a>),
    Gz(GzEncoder<Sink<'a>>),
    Zlib(ZlibEncoder<Sink<'a>>),
    Bz(BzEncoder<Sink<'a>>),
    Xz(Box<XzWriter<Sink<'a>>>),
    Lzma(Box<LzmaWriter<Sink<'a>>>),
    Lz4(Box<FrameEncoder<Sink<'a>>>),
    Br(Box<brotli::CompressorWriter<Sink<'a>>>),
    Sz(Box<snap::write::FrameEncoder<Sink<'a>>>),
    Zst(zstd::stream::write::Encoder<'static, Sink<'a>>),
}
impl<'a> Stream<'a> {
    pub fn new(out: Sink<'a>, codec: Option<Codec>, level: Level) -> Result<Self> {
        let preset = match level {
            Level::Store => 0,
            Level::Fast => 1,
            Level::Normal => 5,
            Level::Max => 7,
        };
        let comp = Compression::new(if level == Level::Max { 9 } else { preset });
        Ok(match codec {
            None => Self::Raw(out),
            Some(Codec::Gz) => Self::Gz(GzEncoder::new(out, comp)),
            Some(Codec::Zlib) => Self::Zlib(ZlibEncoder::new(out, comp)),
            Some(Codec::Xz) => Self::Xz(Box::new(XzWriter::new(
                out,
                XzOptions::with_preset(preset),
            )?)),
            Some(Codec::Lzma) => Self::Lzma(Box::new(LzmaWriter::new_use_header(
                out,
                &LzmaOptions::with_preset(preset),
                None,
            )?)),
            Some(Codec::Bz2) => {
                Self::Bz(BzEncoder::new(out, bzip2::Compression::new(preset.max(1))))
            }
            Some(Codec::Lz4) => Self::Lz4(Box::new(FrameEncoder::new(out))),
            Some(Codec::Br) => Self::Br(Box::new(brotli::CompressorWriter::new(
                out, BUF, preset, 22,
            ))),
            Some(Codec::Sz) => Self::Sz(Box::new(snap::write::FrameEncoder::new(out))),
            Some(Codec::Zst) => Self::Zst(zstd::stream::write::Encoder::new(
                out,
                preset.max(1) as i32,
            )?),
        })
    }
    fn sink(&mut self) -> &mut dyn Write {
        match self {
            Self::Raw(w) => w,
            Self::Gz(w) => w,
            Self::Zlib(w) => w,
            Self::Bz(w) => w,
            Self::Xz(w) => w,
            Self::Lzma(w) => w,
            Self::Lz4(w) => w,
            Self::Br(w) => w,
            Self::Sz(w) => w,
            Self::Zst(w) => w,
        }
    }
    pub fn finish(self) -> Result<()> {
        let mut sink = match self {
            Self::Raw(w) => w,
            Self::Gz(w) => w.finish()?,
            Self::Zlib(w) => w.finish()?,
            Self::Bz(w) => w.finish()?,
            Self::Xz(w) => w.finish()?,
            Self::Lzma(w) => w.finish()?,
            Self::Lz4(w) => w.finish()?,
            Self::Br(w) => w.finish()?,
            Self::Sz(w) => w.into_inner().map_err(|e| e.into_error())?,
            Self::Zst(w) => w.finish()?,
        };
        sink.flush()?;
        Ok(())
    }
}
impl Write for Stream<'_> {
    fn write(&mut self, b: &[u8]) -> io::Result<usize> {
        self.sink().write(b)
    }
    fn flush(&mut self) -> io::Result<()> {
        self.sink().flush()
    }
}
