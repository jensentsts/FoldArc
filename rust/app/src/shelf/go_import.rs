//! Explicit one-way transfer. Never read a path from Ref, resolve file lists,
//! activate a plugin, or invoke the normal quota reclamation path.
use super::*;
use sha2::{Digest, Sha256};
use time::{OffsetDateTime, format_description::well_known::Rfc3339};

const PER_ITEM: u64 = 32 << 20;
const READ_LIMIT: u64 = 256 << 20;
const RECEIPT: u64 = 32768;

#[derive(Default, Debug, Serialize)]
pub struct GoImportReport {
    pub imported: usize,
    pub duplicates: usize,
    pub skipped: Vec<String>,
    pub bytes: u64,
    pub truncated: bool,
    pub omitted_formats: usize,
    pub snapshots: usize,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase", deny_unknown_fields)]
struct Receipt {
    name: String,
    kind: String,
    key: String,
    bytes: u64,
    created: String,
    #[serde(default)]
    formats: Vec<String>,
    #[serde(rename = "Ref")]
    reference: Option<serde_json::Value>,
    #[serde(rename = "Named")]
    _named: Option<bool>,
}

// Check every existing component before creating any destination directory.
// Missing trailing components are permitted only on the destination side.
fn checked_root(path: &Path, new: bool) -> Result<PathBuf> {
    use std::path::Component;
    if path.as_os_str().is_empty() || path.components().any(|c| matches!(c, Component::ParentDir)) {
        return Err("请选择明确的目录路径".into());
    }
    let path = std::path::absolute(path)?;
    let mut root = PathBuf::new();
    for part in path.components() {
        root.push(part);
        if let Component::Normal(name) = part {
            component(name.to_str().ok_or("目录名称编码无效")?)?;
            match fs::symlink_metadata(&root) {
                Err(e) if new && e.kind() == std::io::ErrorKind::NotFound => {}
                _ => real_dir(&root)?,
            }
        }
    }
    if root.parent().is_none() {
        return Err("不能选择磁盘根目录".into());
    }
    Ok(root)
}

fn comparable(path: &Path) -> Result<PathBuf> {
    let mut base = path;
    while !base.try_exists()? {
        base = base.parent().ok_or("无法验证目录路径")?;
    }
    let p = base.canonicalize()?.join(path.strip_prefix(base)?);
    #[cfg(windows)]
    let p = PathBuf::from(p.to_string_lossy().to_lowercase());
    Ok(p)
}

fn single_file(path: &Path) -> Result<File> {
    if !ordinary(path)?.is_file() {
        return Err("不是普通文件".into());
    }
    let mut opts = File::options();
    opts.read(true);
    #[cfg(windows)]
    {
        use std::os::windows::fs::OpenOptionsExt;
        use windows_sys::Win32::Storage::FileSystem::*;
        opts.share_mode(FILE_SHARE_READ)
            .custom_flags(FILE_FLAG_OPEN_REPARSE_POINT);
    }
    let file = opts.open(path)?;
    #[cfg(windows)]
    {
        use std::os::windows::io::AsRawHandle;
        use windows_sys::Win32::Storage::FileSystem::*;
        let mut info = BY_HANDLE_FILE_INFORMATION::default();
        if unsafe { GetFileInformationByHandle(file.as_raw_handle(), &mut info) } == 0
            || info.nNumberOfLinks != 1
            || info.dwFileAttributes & (FILE_ATTRIBUTE_REPARSE_POINT | FILE_ATTRIBUTE_DIRECTORY)
                != 0
        {
            return Err("拒绝链接或无法验证的文件".into());
        }
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::MetadataExt;
        if file.metadata()?.nlink() != 1 || handle_identity(&file)? != identity(path)? {
            return Err("拒绝链接或无法验证的文件".into());
        }
    }
    Ok(file)
}

fn bounded_read(path: &Path, max: u64, remaining: &mut u64) -> Result<Vec<u8>> {
    let file = single_file(path)?;
    let len = file.metadata()?.len();
    if len > max || len > *remaining {
        return Err("文件大小超出记录或导入限额".into());
    }
    *remaining -= len;
    let mut data = vec![0; len as usize];
    let mut file = file;
    file.read_exact(&mut data)?;
    if file.metadata()?.len() != len {
        return Err("读取期间文件已变化".into());
    }
    Ok(data)
}

fn hex(bytes: &[u8]) -> String {
    use std::fmt::Write;
    let mut text = String::with_capacity(bytes.len() * 2);
    for byte in bytes {
        let _ = write!(text, "{byte:02x}");
    }
    text
}

fn field(hash: &mut Sha256, data: &[u8]) {
    hash.update(format!("{}:", data.len()));
    hash.update(data);
}

struct Capture {
    meta: Meta,
    payload: Vec<u8>,
    id: String,
    omitted: usize,
    snapshot: bool,
}

fn capture(
    dir: &Path,
    files: &Path,
    history: bool,
    left: &mut u64,
    cancel: &Cancel,
) -> Result<Capture> {
    real_dir(dir)?;
    let receipt = bounded_read(&dir.join("entry.json"), RECEIPT, left)?;
    let r: Receipt = serde_json::from_slice(&receipt).map_err(|_| "不兼容的 Go 记录")?;
    if r.reference.is_some() {
        return Err("不导入外部引用".into());
    }
    component(&r.name).map_err(|_| "无效的文件名")?;
    if r.name.len() > 255
        || dir.file_name().and_then(|n| n.to_str())
            != Some(&hex(&Sha256::digest(r.name.as_bytes())))
    {
        return Err("记录目录与文件名不匹配".into());
    }
    let created = OffsetDateTime::parse(&r.created, &Rfc3339)
        .map_err(|_| "创建时间无效")?
        .unix_timestamp();
    if created <= 0 || created as u64 > now().saturating_add(86400) {
        return Err("创建时间无效".into());
    }
    let snapshot = r.key.is_empty();
    if r.bytes > PER_ITEM
        || r.formats.len() > 32
        || (snapshot && (history || !r.formats.is_empty()))
    {
        return Err("记录超限或缺少必要校验".into());
    }
    let ext = Path::new(&r.name)
        .extension()
        .and_then(|s| s.to_str())
        .unwrap_or_default()
        .to_ascii_lowercase();
    let (kind, format) = match (snapshot, r.kind.as_str(), ext.as_str()) {
        (
            true,
            "文本" | "图片" | "文件",
            "txt" | "log" | "md" | "csv" | "json" | "yaml" | "xml" | "png" | "jpg" | "jpeg" | "gif"
            | "webp" | "bmp" | "pdf" | "docx" | "xlsx" | "pptx" | "odt" | "ods" | "zip" | "7z"
            | "rar" | "tar" | "gz" | "bin" | "dat",
        ) => ("file", ""),
        (false, "文本" | "文件", "txt") => ("text", "纯文本"),
        (false, "图片", "png") => ("image", "PNG"),
        _ => return Err("未支持的内容类型或扩展名".into()),
    };
    let payload = bounded_read(&files.join(&r.name), r.bytes, left)?;
    let mut size = payload.len() as u64;
    let mut hash = Sha256::new();
    field(&mut hash, &payload);
    for (i, name) in r.formats.iter().enumerate() {
        cancel.check()?;
        let extra = bounded_read(&dir.join(format!("format-{i:02}")), r.bytes - size, left)?;
        size += extra.len() as u64;
        field(&mut hash, &extra);
        hash.update(name.as_bytes());
    }
    let digest = hex(&hash.finalize());
    if size != r.bytes || (!snapshot && digest != r.key) {
        return Err("内容大小或校验值不匹配".into());
    }
    let summary = match kind {
        "text" => {
            let value = std::str::from_utf8(&payload).map_err(|_| "文本不是 UTF-8")?;
            if value.is_empty() || value.contains('\0') {
                return Err("无效文本".into());
            }
            value.chars().take(512).collect()
        }
        "image" => {
            validate_png(&payload)?;
            String::new()
        }
        _ => String::new(),
    };
    let mut id = Sha256::new();
    field(&mut id, r.name.as_bytes());
    field(&mut id, r.created.as_bytes());
    field(&mut id, digest.as_bytes());
    let meta = Meta {
        leaf: r.name.clone(),
        name: r.name,
        dir: false,
        created: created as u64,
        kind: kind.into(),
        bytes: payload.len() as u64,
        link: None,
        format: format.into(),
        summary,
    };
    Ok(Capture {
        meta,
        payload,
        id: format!("item-go1-{}", hex(&id.finalize())),
        omitted: r.formats.len(),
        snapshot,
    })
}

fn validate_png(data: &[u8]) -> Result<()> {
    if !data.starts_with(b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR")
        || !data.ends_with(b"\0\0\0\0IEND\xaeB\x60\x82")
        || data.len() < 45
    {
        return Err("PNG 结构无效".into());
    }
    let w = u32::from_be_bytes(data[16..20].try_into()?);
    let h = u32::from_be_bytes(data[20..24].try_into()?);
    if w == 0 || h == 0 || w > 16384 || h > 16384 || u64::from(w) * u64::from(h) > 16_000_000 {
        return Err("PNG 尺寸超限".into());
    }
    let mut reader =
        image::ImageReader::with_format(std::io::Cursor::new(data), image::ImageFormat::Png);
    let mut limits = image::Limits::default();
    limits.max_image_width = Some(16384);
    limits.max_image_height = Some(16384);
    limits.max_alloc = Some(96 << 20);
    reader.limits(limits);
    reader.decode().map_err(|_| "PNG 无法解码")?;
    Ok(())
}

impl Record {
    // Retention starts at import, independent of the capture date displayed
    // in the list. The separate marker keeps old Rust record.json readable.
    pub(super) fn retained_since(&self) -> u64 {
        if !self.key().to_string_lossy().starts_with("item-go1-") {
            return self.created();
        }
        let mut stamp = [0; 8];
        let read = single_file(&self.base.join("imported-at")).and_then(|mut f| {
            f.read_exact(&mut stamp)?;
            Ok(())
        });
        if read.is_ok() {
            return self.created().max(u64::from_le_bytes(stamp).min(now()));
        }
        self.created()
    }
}

fn check_destination(target: &Path, id: &str) -> Result<()> {
    let leaf = target
        .file_name()
        .and_then(|v| v.to_str())
        .unwrap_or_default();
    let parent = target
        .parent()
        .and_then(Path::file_name)
        .and_then(|v| v.to_str());
    if matches!(
        leaf.to_ascii_lowercase().as_str(),
        "plugins" | "grants" | "shelves"
    ) || (parent.is_some_and(|p| p.eq_ignore_ascii_case("shelves"))
        || matches!(leaf.to_ascii_lowercase().as_str(), "station" | "clipboard"))
        && !leaf.eq_ignore_ascii_case(id)
    {
        return Err("目标收集区与所选插件不匹配".into());
    }
    if !target.try_exists()? {
        return Ok(());
    }
    for (i, entry) in fs::read_dir(target)?.enumerate() {
        if i > MAX_ENTRIES {
            return Err("目标目录条目过多".into());
        }
        let entry = entry?;
        let name = entry.file_name();
        if name == ".lock" {
            if single_file(&entry.path())?.metadata()?.len() != 0 {
                return Err("目标锁文件不兼容".into());
            }
        } else if name.to_string_lossy().starts_with("item-") {
            real_dir(&entry.path())?;
            let receipt = bounded_read(&entry.path().join("record.json"), 65536, &mut 65536)?;
            let meta: Meta = serde_json::from_slice(&receipt).map_err(|_| "目标记录格式不兼容")?;
            component(&meta.name)?;
            component(&meta.leaf)?;
            if meta.link.is_some() && id != "station" {
                return Err("目标收集区与所选插件不匹配".into());
            }
        } else {
            return Err("目标应为空目录或已有的 Rust 收集区".into());
        }
    }
    Ok(())
}

impl Shelf {
    /// Import from the explicitly selected Go store only. No automatic discovery,
    /// grant changes or expiry processing. Each item is independently atomic.
    pub fn import_go_v1(&self, source: &Path, cancel: &Cancel) -> Result<GoImportReport> {
        cancel.check()?;
        if !matches!(self.id.as_str(), "station" | "clipboard") {
            return Err("仅支持内置剪切板与中转站".into());
        }
        let source = checked_root(source, false)?;
        let target = checked_root(&self.root, true)?;
        let a = comparable(&source)?;
        let b = comparable(&target)?;
        if a.starts_with(&b) || b.starts_with(&a) {
            return Err("来源与目标目录不能重叠".into());
        }
        let records = source.join("records");
        let files = source.join("files");
        real_dir(&records)?;
        real_dir(&files)?;
        let mut dirs = Vec::new();
        let mut report = GoImportReport::default();
        for entry in fs::read_dir(&records)?.take(MAX_ENTRIES + 1) {
            if dirs.len() == MAX_ENTRIES {
                report.truncated = true;
                break;
            }
            dirs.push(entry?.path());
        }
        dirs.sort();
        if dirs.is_empty() {
            return Ok(report);
        }
        check_destination(&target, &self.id)?;
        let _guard = self.lock()?;
        let mut count = 0;
        for (i, entry) in fs::read_dir(&target)?.enumerate() {
            if i >= 2048 {
                return Err("目标目录条目过多".into());
            }
            if entry?.file_name().to_string_lossy().starts_with("item-") {
                count += 1;
            }
        }
        let listing = self.list()?;
        if listing.broken != 0 || listing.list.len() != count {
            return Err("目标包含无法核实容量的记录，已停止导入".into());
        }
        let mut available = self.limit().saturating_sub(listing.usage);
        let mut left = READ_LIMIT;
        for (i, dir) in dirs.iter().enumerate() {
            cancel.check()?;
            let skip = |msg: &str| format!("#{} {msg}", i + 1);
            if left == 0 {
                report.truncated = true;
                break;
            }
            if !dir
                .file_name()
                .and_then(|n| n.to_str())
                .is_some_and(|n| n.len() == 64 && n.bytes().all(|b| b.is_ascii_hexdigit()))
            {
                report.skipped.push(skip("无效的记录目录"));
                continue;
            }
            let item = match capture(dir, &files, self.history(), &mut left, cancel) {
                Ok(item) => item,
                Err(e) => {
                    cancel.check()?;
                    report.skipped.push(skip(&e.to_string()));
                    continue;
                }
            };
            let dest = target.join(&item.id);
            if dest.try_exists()? {
                if listing.list.iter().any(|r| {
                    r.key() == std::ffi::OsStr::new(&item.id)
                        && !r.is_reference()
                        && r.meta.leaf == item.meta.leaf
                        && r.meta.bytes == item.meta.bytes
                        && r.source()
                            .and_then(|p| bounded_read(&p, item.meta.bytes, &mut left))
                            .is_ok_and(|v| v == item.payload)
                }) {
                    report.duplicates += 1;
                } else {
                    report.skipped.push(skip("目标记录冲突或无法验证"));
                }
                continue;
            }
            if count >= MAX_ENTRIES || item.meta.bytes > available {
                report.skipped.push(skip("目标容量或记录数已达上限"));
                continue;
            }
            let staging = tempfile::Builder::new()
                .prefix(".new-")
                .tempdir_in(&target)?;
            let data = staging.path().join("data");
            fs::create_dir(&data)?;
            {
                let mut payload = File::create_new(data.join(&item.meta.leaf))?;
                payload.write_all(&item.payload)?;
                payload.sync_all()?;
                let mut stamp = File::create_new(staging.path().join("imported-at"))?;
                stamp.write_all(&now().to_le_bytes())?;
                stamp.sync_all()?;
                let mut record = File::create_new(staging.path().join("record.json"))?;
                serde_json::to_writer(&mut record, &item.meta)?;
                record.sync_all()?;
            }
            cancel.check()?;
            if fs::symlink_metadata(&dest).is_ok() {
                report.skipped.push(skip("目标已存在"));
                continue;
            }
            fs::rename(staging.path(), dest)?;
            count += 1;
            available -= item.meta.bytes;
            report.imported += 1;
            report.bytes += item.meta.bytes;
            report.omitted_formats += item.omitted;
            report.snapshots += usize::from(item.snapshot);
        }
        Ok(report)
    }
}
