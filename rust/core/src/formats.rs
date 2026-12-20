//! Keep the persisted format ids independent from the order in the picker.
use crate::catalog::Result;
use std::io::Read;
use std::path::Path;
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Codec {
    Gz,
    Xz,
    Bz2,
    Br,
    Lzma,
    Zst,
    Lz4,
    Zlib,
    Sz,
}
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Format {
    Folder,
    Draft,
    Zip,
    SevenZip,
    Rar,
    Iso,
    Ar,
    Cpio,
    Tar(Option<Codec>),
    Single(Codec),
}
pub const CREATE: [&str; 24] = [
    "zip", "tar.zst", "tar.gz", "tar", "cbz", "tar.xz", "tar.lz4", "tar.br", "gz", "xz", "zst",
    "lz4", "br", "tar.bz2", "bz2", "tar.lzma", "lzma", "tar.zlib", "zlib", "tar.sz", "sz", "7z",
    "rar", "iso",
];
pub const ORDER: [usize; 24] = [
    0, 21, 22, 23, 4, 1, 2, 3, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20,
];
pub const EXTENSIONS: &[&str] = &[
    "3mf",
    "7z",
    "a",
    "aab",
    "aar",
    "apk",
    "apkm",
    "apks",
    "appx",
    "appxbundle",
    "ar",
    "br",
    "bz",
    "bz2",
    "bzip2",
    "cb7",
    "cbr",
    "cbt",
    "cbz",
    "conda",
    "cpio",
    "crate",
    "deb",
    "docm",
    "docx",
    "dorico",
    "dotm",
    "dotx",
    "dwfx",
    "ear",
    "egg",
    "epub",
    "gem",
    "ggb",
    "gz",
    "gzip",
    "hwpx",
    "hwt",
    "idml",
    "ipa",
    "ipk",
    "iso",
    "jar",
    "jmod",
    "key",
    "kmz",
    "kra",
    "lib",
    "lz4",
    "lzma",
    "mcaddon",
    "mcpack",
    "mcworld",
    "mscz",
    "msix",
    "msixbundle",
    "mtz",
    "musx",
    "numbers",
    "nupkg",
    "odb",
    "odc",
    "odf",
    "odg",
    "odm",
    "odp",
    "ods",
    "odt",
    "omnijar",
    "ora",
    "otg",
    "oth",
    "otp",
    "ots",
    "ott",
    "ova",
    "oxps",
    "oxt",
    "pages",
    "pk3",
    "pk4",
    "potm",
    "potx",
    "ppam",
    "ppsm",
    "ppsx",
    "pptm",
    "pptx",
    "pyz",
    "pyzw",
    "rar",
    "sb2",
    "sb3",
    "sketch",
    "sldm",
    "sldx",
    "snappy",
    "snupkg",
    "sz",
    "tar",
    "tar.br",
    "tar.bz",
    "tar.bz2",
    "tar.bzip2",
    "tar.gz",
    "tar.gzip",
    "tar.lz4",
    "tar.lzma",
    "tar.snappy",
    "tar.sz",
    "tar.xz",
    "tar.zlib",
    "tar.zst",
    "tar.zstd",
    "tbr",
    "tbz",
    "tbz2",
    "tgz",
    "thmx",
    "tlz",
    "tlz4",
    "tlzma",
    "txz",
    "tzst",
    "tzstd",
    "udeb",
    "usdz",
    "vsdm",
    "vsdx",
    "vsix",
    "vssm",
    "vssx",
    "vstm",
    "vstx",
    "war",
    "wgt",
    "whl",
    "xap",
    "xapk",
    "xlam",
    "xlsb",
    "xlsm",
    "xlsx",
    "xltm",
    "xltx",
    "xmind",
    "xpi",
    "xps",
    "xz",
    "zip",
    "zipx",
    "zlib",
    "zst",
    "zstd",
    "zxp",
    "zz",
];
pub fn suffix(path: &Path) -> Option<String> {
    let name = path.file_name()?.to_str()?.to_ascii_lowercase();
    let (stem, ext) = name.rsplit_once('.')?;
    let tar = format!("tar.{ext}");
    if stem.ends_with(".tar") && EXTENSIONS.contains(&tar.as_str()) {
        return Some(tar);
    }
    EXTENSIONS.contains(&ext).then(|| ext.to_owned())
}
pub fn stem(path: &Path) -> &str {
    let s = path.file_name().and_then(|x| x.to_str()).unwrap_or("");
    suffix(path)
        .and_then(|ext| s.get(..s.len() - ext.len() - 1))
        .filter(|s| !s.is_empty())
        .unwrap_or(s)
}
pub fn output(path: &Path) -> Option<usize> {
    let ext = suffix(path)?;
    CREATE.iter().position(|x| *x == ext)
}
impl Format {
    pub fn from_path(path: &Path) -> Option<Self> {
        Some(match suffix(path)?.as_str() {
            "7z" | "cb7" => Self::SevenZip,
            "rar" | "cbr" => Self::Rar,
            "conda" | "wgt" | "zip" | "cbz" | "zipx" | "jar" | "war" | "ear" | "apk" | "aab"
            | "apks" | "xapk" | "ipa" | "epub" | "xpi" | "vsix" | "nupkg" | "whl" | "kmz"
            | "3mf" | "docx" | "pptx" | "xlsx" | "docm" | "pptm" | "xlsm" | "odt" | "ods"
            | "odp" | "odg" | "ora" | "kra" | "sketch" | "aar" | "apkm" | "appx" | "appxbundle"
            | "msix" | "msixbundle" | "xap" | "oxt" | "snupkg" | "egg" | "pyz" | "pyzw"
            | "jmod" | "omnijar" | "hwt" | "mtz" | "mcpack" | "mcaddon" | "mcworld" | "xmind"
            | "dorico" | "musx" | "mscz" | "sb2" | "sb3" | "oxps" | "xps" | "dwfx" | "idml"
            | "hwpx" | "dotx" | "dotm" | "xltx" | "xltm" | "xlam" | "xlsb" | "potx" | "potm"
            | "ppsx" | "ppsm" | "ppam" | "sldx" | "sldm" | "thmx" | "vsdx" | "vsdm" | "vstx"
            | "vstm" | "vssx" | "vssm" | "odf" | "odb" | "odm" | "otg" | "otp" | "ots" | "ott"
            | "oth" | "odc" | "pages" | "numbers" | "key" | "pk3" | "pk4" | "usdz" | "zxp"
            | "ggb" => Self::Zip,
            "iso" => Self::Iso,
            "ar" | "a" | "lib" | "deb" | "udeb" | "ipk" => Self::Ar,
            "cpio" => Self::Cpio,
            "gem" | "ova" | "tar" | "cbt" => Self::Tar(None),
            "gz" | "gzip" => Self::Single(Codec::Gz),
            "crate" | "tar.gz" | "tgz" | "tar.gzip" => Self::Tar(Some(Codec::Gz)),
            "xz" => Self::Single(Codec::Xz),
            "tar.xz" | "txz" => Self::Tar(Some(Codec::Xz)),
            "bz" | "bz2" | "bzip2" => Self::Single(Codec::Bz2),
            "tar.bz" | "tar.bz2" | "tbz" | "tbz2" | "tar.bzip2" => Self::Tar(Some(Codec::Bz2)),
            "br" => Self::Single(Codec::Br),
            "tbr" | "tar.br" => Self::Tar(Some(Codec::Br)),
            "lzma" => Self::Single(Codec::Lzma),
            "tlzma" | "tar.lzma" | "tlz" => Self::Tar(Some(Codec::Lzma)),
            "zst" | "zstd" => Self::Single(Codec::Zst),
            "tzstd" | "tar.zst" | "tzst" | "tar.zstd" => Self::Tar(Some(Codec::Zst)),
            "lz4" => Self::Single(Codec::Lz4),
            "tar.lz4" | "tlz4" => Self::Tar(Some(Codec::Lz4)),
            "zlib" | "zz" => Self::Single(Codec::Zlib),
            "tar.zlib" => Self::Tar(Some(Codec::Zlib)),
            "sz" | "snappy" => Self::Single(Codec::Sz),
            "tar.sz" | "tar.snappy" => Self::Tar(Some(Codec::Sz)),
            _ => return None,
        })
    }
    pub fn label(self) -> &'static str {
        match self {
            Self::Folder => "本地文件",
            Self::Draft => "草稿",
            Self::SevenZip => "7Z",
            Self::Rar => "RAR",
            Self::Zip => "ZIP",
            Self::Iso => "ISO",
            Self::Ar => "AR",
            Self::Cpio => "CPIO",
            Self::Tar(None) => "TAR",
            Self::Single(Codec::Gz) => "GZ",
            Self::Tar(Some(Codec::Gz)) => "TAR.GZ",
            Self::Single(Codec::Xz) => "XZ",
            Self::Tar(Some(Codec::Xz)) => "TAR.XZ",
            Self::Single(Codec::Bz2) => "BZ2",
            Self::Tar(Some(Codec::Bz2)) => "TAR.BZ2",
            Self::Single(Codec::Br) => "BR",
            Self::Tar(Some(Codec::Br)) => "TAR.BR",
            Self::Single(Codec::Lzma) => "LZMA",
            Self::Tar(Some(Codec::Lzma)) => "TAR.LZMA",
            Self::Single(Codec::Zst) => "ZST",
            Self::Tar(Some(Codec::Zst)) => "TAR.ZST",
            Self::Single(Codec::Lz4) => "LZ4",
            Self::Tar(Some(Codec::Lz4)) => "TAR.LZ4",
            Self::Single(Codec::Zlib) => "ZLIB",
            Self::Tar(Some(Codec::Zlib)) => "TAR.ZLIB",
            Self::Single(Codec::Sz) => "SZ",
            Self::Tar(Some(Codec::Sz)) => "TAR.SZ",
        }
    }
    pub fn document(path: &Path) -> bool {
        Self::from_path(path) == Some(Self::Zip)
            && suffix(path).is_some_and(|s| !matches!(s.as_str(), "zip" | "zipx" | "cbz"))
    }
    // A positive container signature beats the suffix. For self-extracting
    // stubs, short reads and split headers keep the supplied decoder.
    pub(crate) fn container_header(data: &[u8]) -> Option<Self> {
        if data.starts_with(b"PK\x03\x04") || data.starts_with(b"PK\x05\x06") {
            Some(Self::Zip)
        } else if data.starts_with(b"7z\xbc\xaf\x27\x1c") {
            Some(Self::SevenZip)
        } else if data.starts_with(b"Rar!\x1a\x07\x00") || data.starts_with(b"Rar!\x1a\x07\x01\x00")
        {
            Some(Self::Rar)
        } else {
            None
        }
    }
    pub fn detect(path: &Path) -> Result<Self> {
        let named = Self::from_path(path);
        if let Some(fmt) = named
            && !matches!(fmt, Self::Zip | Self::SevenZip | Self::Rar)
        {
            return Ok(fmt);
        }
        let mut header = [0; 512];
        let n = std::fs::File::open(path)?.read(&mut header)?;
        let data = &header[..n];
        if let Some(fmt) = Self::container_header(data).or(named) {
            return Ok(fmt);
        }
        for (magic, fmt) in [
            (b"!<arch>\n".as_slice(), Self::Ar),
            (b"070701", Self::Cpio),
            (b"070702", Self::Cpio),
            (b"\x1f\x8b", Self::Single(Codec::Gz)),
            (b"BZh", Self::Single(Codec::Bz2)),
            (b"\xfd7zXZ\0", Self::Single(Codec::Xz)),
            (b"\x28\xb5\x2f\xfd", Self::Single(Codec::Zst)),
            (b"\x04\x22\x4d\x18", Self::Single(Codec::Lz4)),
        ] {
            if data.starts_with(magic) {
                return Ok(fmt);
            }
        }
        if data.get(257..262) == Some(b"ustar") {
            return Ok(Self::Tar(None));
        }
        Ok(Self::Zip)
    }
}
