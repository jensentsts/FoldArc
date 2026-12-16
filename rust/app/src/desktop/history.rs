//! The monitor is opt-in. Reading a delayed-rendering clipboard can block,
//! so only the background reader opens it. Never copy pre-enable contents.
use super::{
    Command, Result, Window,
    fileops::{self, Clipboard},
    shell, wide,
};
use foldarc::shelf::Shelf;
use std::{
    fs::File,
    path::PathBuf,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
        mpsc,
    },
    time::Duration,
};
use windows_sys::Win32::System::DataExchange::*;

const MAX: usize = 24 << 20;
const DIB: u32 = 8;
const DIBV5: u32 = 17;
const WTEXT: u32 = 13;
const DROP: u32 = 15;

struct Sample {
    kind: &'static str,
    extension: &'static str,
    format: String,
    summary: String,
    bytes: Vec<u8>,
}
fn named(s: &str) -> u32 {
    unsafe { RegisterClipboardFormatW(wide(s).as_ptr()) }
}
fn has(id: u32) -> bool {
    id != 0 && unsafe { IsClipboardFormatAvailable(id) != 0 }
}
fn sequence() -> u32 {
    unsafe { GetClipboardSequenceNumber() }
}
fn dib_bitmap(bytes: &[u8]) -> Option<Vec<u8>> {
    let word = |i: usize| u32::from_le_bytes(bytes[i..i + 4].try_into().unwrap());
    if bytes.len() < 40 || bytes.len() > MAX {
        return None;
    }
    let header = word(0);
    if !matches!(header, 40 | 52 | 56 | 108 | 124) {
        return None;
    }
    let bits = u16::from_le_bytes([bytes[14], bytes[15]]);
    if !matches!(bits, 1 | 4 | 8 | 16 | 24 | 32) {
        return None;
    }
    let colors = match word(32) {
        0 if bits <= 8 => 1u32 << bits,
        n => n,
    };
    let masks = if header == 40 {
        match word(16) {
            3 => 12,
            6 => 16,
            _ => 0,
        }
    } else {
        0
    };
    let offset = (header + masks).checked_add(colors.checked_mul(4)?)?;
    if offset as usize >= bytes.len() {
        return None;
    }
    let mut bmp = vec![0; 14];
    bmp[..2].copy_from_slice(b"BM");
    bmp[2..6].copy_from_slice(&((bytes.len() + 14) as u32).to_le_bytes());
    bmp[10..14].copy_from_slice(&(offset + 14).to_le_bytes());
    bmp.extend_from_slice(bytes);
    Some(bmp)
}
fn allowed(clipboard: &Clipboard) -> bool {
    if has(named("ExcludeClipboardContentFromMonitorProcessing")) {
        return false;
    }
    let marker = named("CanIncludeInClipboardHistory");
    !has(marker)
        || clipboard
            .bytes(marker, 64)
            .is_some_and(|v| v.starts_with(&1u32.to_le_bytes()))
}
fn object_name(name: &str) -> bool {
    let low = name.to_ascii_lowercase();
    name.len() < 180
        && !name.chars().any(char::is_control)
        && [
            "mathtype",
            "equation native",
            "blender",
            "application/x-blender",
            "embed source",
            "embedded object",
        ]
        .iter()
        .any(|prefix| low.starts_with(prefix))
}
fn collect(raw: bool) -> Result<Option<Sample>> {
    let cb = Clipboard::open(0)?;
    if !allowed(&cb) {
        return Ok(None);
    }
    // CF_HDROP may include an icon or text in a different format. Preserve
    // the list of original paths without recursively copying whole folders.
    if has(DROP) {
        let paths = fileops::clipboard_paths()?;
        if paths.is_empty()
            || paths
                .iter()
                .any(|p| p.to_str().is_none_or(|s| s.contains(['\r', '\n'])))
        {
            return Ok(None);
        }
        let text = paths
            .iter()
            .map(|p| p.to_string_lossy())
            .collect::<Vec<_>>()
            .join("\r\n");
        return Ok(Some(Sample {
            kind: "file",
            extension: "txt",
            format: "文件位置".into(),
            summary: format!("{} 个项目", paths.len()),
            bytes: text.into_bytes(),
        }));
    }
    for name in ["PNG", "image/png"] {
        let fmt = named(name);
        if has(fmt)
            && let Some(bytes) = cb.bytes(fmt, MAX)
            && bytes.starts_with(b"\x89PNG\r\n\x1a\n")
        {
            return Ok(Some(Sample {
                kind: "image",
                extension: "png",
                format: "PNG".into(),
                summary: String::new(),
                bytes,
            }));
        }
    }
    for fmt in [DIBV5, DIB] {
        if has(fmt)
            && let Some(data) = cb.bytes(fmt, MAX)
            && let Some(bytes) = dib_bitmap(&data)
        {
            return Ok(Some(Sample {
                kind: "image",
                extension: "bmp",
                format: if fmt == DIBV5 { "DIBV5" } else { "DIB" }.into(),
                summary: String::new(),
                bytes,
            }));
        }
    }
    if has(WTEXT)
        && let Some(bytes) = cb.bytes(WTEXT, 4 << 20)
    {
        let units = bytes
            .as_chunks::<2>()
            .0
            .iter()
            .copied()
            .map(u16::from_le_bytes)
            .take_while(|u| *u != 0)
            .collect::<Vec<_>>();
        let text = String::from_utf16_lossy(&units);
        if !text.is_empty() {
            return Ok(Some(Sample {
                kind: "text",
                extension: "txt",
                format: "纯文本".into(),
                summary: text.chars().take(512).collect(),
                bytes: text.into_bytes(),
            }));
        }
    }
    if raw {
        let mut fmt = 0;
        let mut buf = [0u16; 256];
        for _ in 0..128 {
            fmt = unsafe { EnumClipboardFormats(fmt) };
            if fmt == 0 {
                break;
            }
            if fmt < 0xc000 {
                continue;
            }
            let len = unsafe { GetClipboardFormatNameW(fmt, buf.as_mut_ptr(), buf.len() as i32) };
            if len <= 0 {
                continue;
            }
            let name = String::from_utf16_lossy(&buf[..len as usize]);
            if object_name(&name)
                && let Some(bytes) = cb.bytes(fmt, MAX)
            {
                return Ok(Some(Sample {
                    kind: "object",
                    extension: "bin",
                    format: name,
                    summary: String::new(),
                    bytes,
                }));
            }
        }
    }
    Ok(None)
}

pub(super) struct Monitor {
    spec: Shelf,
    raw: bool,
    _shutdown: mpsc::Sender<()>,
    changed: Arc<AtomicBool>,
}
impl Monitor {
    fn start(spec: Shelf, raw: bool) -> Result<Self> {
        let (tx, rx) = mpsc::channel();
        let changed = Arc::new(AtomicBool::new(false));
        let notify = changed.clone();
        let target = spec.clone();
        let mut last = sequence();
        std::fs::create_dir_all(&spec.root)?;
        let lock = File::options()
            .create(true)
            .truncate(false)
            .write(true)
            .open(spec.root.join(".reader"))?;
        std::thread::Builder::new()
            .name("clipboard-history".into())
            .spawn(move || {
                let mut own = false;
                while let Err(mpsc::RecvTimeoutError::Timeout) =
                    rx.recv_timeout(Duration::from_millis(270))
                {
                    let current = sequence();
                    if !own {
                        own = lock.try_lock().is_ok();
                        if !own {
                            last = current;
                            continue;
                        }
                    }
                    if current == last || current == 0 {
                        continue;
                    }
                    let Ok(sample) = collect(raw) else {
                        continue;
                    };
                    if !matches!(rx.try_recv(), Err(mpsc::TryRecvError::Empty)) {
                        break;
                    }
                    last = current;
                    if let Some(s) = sample {
                        let title = match s.kind {
                            "image" => "图片",
                            "text" => "文本",
                            "file" => "文件位置",
                            _ => "对象",
                        };
                        let name = format!("{title} {current:08X}.{}", s.extension);
                        if target
                            .capture(&name, s.kind, &s.format, &s.summary, &s.bytes)
                            .is_ok()
                        {
                            notify.store(true, Ordering::Release);
                        }
                    }
                }
            })?;
        Ok(Self {
            spec,
            raw,
            _shutdown: tx,
            changed,
        })
    }
}
impl Window {
    pub(super) fn monitor_history(&mut self) -> Result<()> {
        let config = self.providers().into_iter().find(Shelf::history);
        let raw = self.cfg["ClipRaw"] == true;
        if !self.live || config.is_none() {
            self.monitor = None;
        } else if let Some(spec) = config
            && self
                .monitor
                .as_ref()
                .is_none_or(|m| m.spec != spec || m.raw != raw)
        {
            self.monitor = None;
            self.monitor = Some(Monitor::start(spec, raw)?);
        }
        Ok(())
    }
    pub(super) fn history_tick(&mut self) -> Result<()> {
        if self.view["Shelf"] == 1
            && self.pending.is_none()
            && !self.settings
            && !self.editing
            && self
                .monitor
                .as_ref()
                .is_some_and(|m| m.changed.swap(false, Ordering::AcqRel))
        {
            if self.view["selected"] == 0 {
                self.dispatch(Command::new("refresh"))?;
            } else {
                self.ui.set(c"historyChanged", &true)?;
            }
        }
        Ok(())
    }
    pub(super) fn restore_history(&self) -> Result<()> {
        let paths = self.selected_paths();
        let [path] = paths.as_slice() else {
            return fileops::copy(self.ui.hwnd as usize, &paths, false);
        };
        let mut bytes = Vec::new();
        use std::io::Read;
        File::open(path)?
            .take((MAX + 15) as u64)
            .read_to_end(&mut bytes)?;
        if bytes.len() > MAX + 14 || bytes.is_empty() {
            return Err("记录超出剪切板容量".into());
        }
        let owner = self.ui.hwnd as usize;
        let (fmt, data) = match self.get("clipFormat") {
            "纯文本" => return shell::copy_text(self.ui.hwnd, std::str::from_utf8(&bytes)?),
            "文件位置" => {
                let files: Vec<_> = std::str::from_utf8(&bytes)?
                    .lines()
                    .map(PathBuf::from)
                    .collect();
                if files.is_empty() || files.iter().any(|p| !p.is_absolute() || !p.exists()) {
                    return Err("记录中的原文件已移动或删除，可在预览中复制原路径".into());
                }
                return fileops::copy(owner, &files, false);
            }
            "PNG" if bytes.starts_with(b"\x89PNG\r\n\x1a\n") => (named("PNG"), bytes.as_slice()),
            kind @ ("DIB" | "DIBV5")
                if bytes.starts_with(b"BM")
                    && bytes.len() > 54
                    && dib_bitmap(&bytes[14..]).is_some() =>
            {
                (if kind == "DIB" { DIB } else { DIBV5 }, &bytes[14..])
            }
            name if self.cfg["ClipRaw"] == true && object_name(name) => {
                (named(name), bytes.as_slice())
            }
            _ => return Err("无法还原原始格式，可拖出记录副本".into()),
        };
        if fmt == 0 {
            return Err("系统未注册此剪切板格式".into());
        }
        let clipboard = Clipboard::open(owner)?;
        clipboard.clear()?;
        clipboard.put(fmt, data)
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn validates_dib_palette_and_converts_to_bmp() {
        let mut tiny = vec![0; 44];
        tiny[0] = 40;
        tiny[4] = 1;
        tiny[8] = 1;
        tiny[12] = 1;
        tiny[14] = 24;
        tiny[40..43].copy_from_slice(&[42, 17, 190]);
        let bmp = dib_bitmap(&tiny).unwrap();
        let rgb = image::load_from_memory(&bmp).unwrap().into_rgb8();
        assert_eq!(rgb.get_pixel(0, 0).0, [190, 17, 42]);
        tiny[32..36].fill(255);
        assert!(dib_bitmap(&tiny).is_none());
        assert!(dib_bitmap(&[1; 8]).is_none());
        assert!(!object_name("application/x-capturer-status"));
    }
}
