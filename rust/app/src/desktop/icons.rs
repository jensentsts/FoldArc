//! Request stock and file-type artwork on an independent STA. A slow Shell
//! provider must not hold up file navigation, selection, previews or painting.
//! We only pass known-folder IDs, our install folder, drive letters and synthetic filenames.
//! Never resolve a user-supplied shortcut or pass archive paths to the shell.
use super::{Result, Ui, Value, api::wide, fileops::Apartment, worker::WAKE};
use image::{ExtendedColorType, ImageEncoder, codecs::png::PngEncoder};
use std::{
    collections::HashMap, ffi::CString, mem::size_of, path::Path, ptr::null_mut, sync::mpsc, thread,
};
use windows_sys::{
    Win32::{
        Foundation::HWND,
        Graphics::Gdi::*,
        Storage::FileSystem::{FILE_ATTRIBUTE_NORMAL, GetDriveTypeW, GetVolumeInformationW},
        System::Com::CoTaskMemFree,
        UI::{
            Shell::*,
            WindowsAndMessaging::{DI_NORMAL, DestroyIcon, DrawIconEx, HICON, PostMessageW},
        },
    },
    core::GUID,
};

mod tiles;
const SIDE: i32 = 32;
const CACHE: usize = 384;
const BATCH: usize = 48;
struct Artwork {
    key: String,
    png: Option<Vec<u8>>,
    label: Option<String>,
}
type Batch = Vec<Artwork>;
type Registered = (String, Box<[u8]>);

pub(super) struct Icons {
    send: mpsc::SyncSender<Vec<String>>,
    received: mpsc::Receiver<Batch>,
    // Core UI borrows the bytes through asset_reset. Window drops Ui before
    // Workers. Every registered Box allocation is retained until then. A full
    // cache falls back to the existing type artwork, never unbounded storage.
    cache: HashMap<String, Option<Registered>>,
    labels: HashMap<String, String>,
    loading: bool,
    tiles: tiles::Tiles,
}

impl Icons {
    pub(super) fn new(hwnd: HWND) -> Self {
        let address = hwnd as usize;
        let (send, requests) = mpsc::sync_channel::<Vec<String>>(1);
        let (out, received) = mpsc::sync_channel(1);
        let _ = thread::Builder::new()
            .name("shell-icons".into())
            .spawn(move || {
                let Ok(_sta) = Apartment::new() else { return };
                while let Ok(keys) = requests.recv() {
                    let batch = keys
                        .into_iter()
                        .map(|key| {
                            let data = std::panic::catch_unwind(|| load(&key)).ok().flatten();
                            let label = volume_label(&key);
                            Artwork {
                                key,
                                png: data,
                                label,
                            }
                        })
                        .collect();
                    if out.send(batch).is_err() {
                        break;
                    }
                    unsafe {
                        PostMessageW(address as HWND, WAKE, 0, 0);
                    }
                }
            });
        Self {
            send,
            received,
            cache: HashMap::new(),
            labels: HashMap::new(),
            loading: false,
            tiles: tiles::Tiles::default(),
        }
    }

    pub(super) fn decorate(&mut self, view: &mut Value) -> bool {
        self.tiles.dirty = true;
        if view["home"] == true || !view.is_object() {
            return false;
        }
        // Reuse fresh drive captions when the main pane has enumerated them.
        if let Some(drives) = view["drives"].as_array() {
            for drive in drives {
                if let (Some(path), Some(label)) =
                    (drive["path"].as_str(), drive["Caption"].as_str())
                    && !label.is_empty()
                    && label != "磁盘"
                {
                    self.labels.insert(path.to_owned(), label.to_owned());
                }
            }
        }
        let mut missing = Vec::new();
        let mut changed = false;
        let mut assign = |row: &mut Value, field: &str, key: &str| {
            if row["icon"] == "drive"
                && row["op"] == "address"
                && let Some(label) = self.labels.get(key)
            {
                let suffix = format!("({})", key.trim_end_matches(char::from(92)));
                let title = format!("{label} {suffix}");
                if row["name"] != title {
                    row["name"] = Value::String(title);
                    row["Volume"] = Value::String(suffix);
                    changed = true;
                }
            }
            if let Some(loaded) = self.cache.get(key) {
                if let Some((name, _)) = loaded
                    && row[field] != *name
                {
                    row[field] = Value::String(name.clone());
                    changed = true;
                }
            } else if !self.loading
                && missing.len() < BATCH
                && self.cache.len() + missing.len() < CACHE
                && !missing.iter().any(|s| s == key)
            {
                missing.push(key.to_owned());
            }
        };
        let mut location = if view["computer"] == true {
            "pc"
        } else if view["local"] == true && view["ShelfTop"] != true {
            "folder"
        } else {
            ""
        }
        .to_owned();
        if view["archive"] == true && view["saved"] == true {
            location = file_key(view["rootName"].as_str().unwrap_or_default());
        }
        for key in ["tree", "drives", "rows"] {
            let Some(rows) = view[key].as_array_mut() else {
                continue;
            };
            for row in rows {
                let icon = row["icon"].as_str().unwrap_or("drive");
                let asset = if icon == "drive" {
                    drive_key(row["path"].as_str().unwrap_or_default())
                } else if key == "tree" {
                    match icon {
                        "folder" | "display" | "home" | "trash" | "pc" | "text" | "picture"
                        | "music" | "play" | "download" => icon.to_owned(),
                        "zip" if row["op"] == "switch" => {
                            file_key(row["name"].as_str().unwrap_or_default())
                        }
                        _ => continue,
                    }
                } else if icon == "folder" {
                    "folder".to_owned()
                } else {
                    file_key(row["name"].as_str().unwrap_or_default())
                };
                if key == "tree"
                    && row["active"] == true
                    && !location.is_empty()
                    && asset != "folder"
                {
                    location.clone_from(&asset)
                }
                assign(row, "Thumb", &asset);
            }
        }
        if !location.is_empty() {
            assign(view, "LocationIcon", &location)
        }
        if view["computer"] == true {
            assign(view, "fileIcon", "pc")
        } else {
            let art = match view["previewArt"].as_str() {
                Some("folder") => "folder".to_owned(),
                Some("location" | "archive") => location,
                Some("file") => file_key(view["name"].as_str().unwrap_or_default()),
                _ => String::new(),
            };
            if !art.is_empty() {
                assign(view, "fileIcon", &art);
            }
        }
        if !missing.is_empty() && self.send.try_send(missing).is_ok() {
            self.loading = true
        }
        changed
    }

    pub(super) fn receive(&mut self, ui: &Ui, view: &mut Value) -> Result<()> {
        if let Ok(batch) = self.received.try_recv() {
            self.loading = false;
            for Artwork { key, png, label } in batch {
                if let Some(label) = label {
                    self.labels.entry(key.clone()).or_insert(label);
                }
                if self.cache.contains_key(&key) || self.cache.len() >= CACHE {
                    continue;
                }
                let value = png.and_then(|data| {
                    let name = format!("type-{}.png", self.cache.len());
                    let id = CString::new(name.as_str()).ok()?;
                    let bytes = data.into_boxed_slice();
                    unsafe {
                        (ui.api.asset_register_blob)(
                            id.as_ptr(),
                            bytes.as_ptr().cast(),
                            bytes.len(),
                        );
                    }
                    Some((name, bytes))
                });
                self.cache.insert(key, value);
            }
            if self.decorate(view) {
                ui.set(c"v", view)?;
                ui.paint();
            }
        }
        Ok(())
    }
}

fn drive_key(path: &str) -> String {
    match path.as_bytes() {
        [letter, b':', b'\\'] if letter.is_ascii_alphabetic() => path.to_owned(),
        _ => "drive".to_owned(),
    }
}
fn volume_label(key: &str) -> Option<String> {
    if key.len() != 3 || drive_key(key) != key {
        return None;
    }
    let path = wide(key);
    if unsafe { GetDriveTypeW(path.as_ptr()) } != 3 {
        return None;
    }
    let mut name = [0_u16; 261];
    if unsafe {
        GetVolumeInformationW(
            path.as_ptr(),
            name.as_mut_ptr(),
            name.len() as u32,
            null_mut(),
            null_mut(),
            null_mut(),
            null_mut(),
            0,
        )
    } == 0
    {
        return None;
    }
    let len = name.iter().position(|&c| c == 0)?;
    Some(if len == 0 {
        "本地磁盘".to_owned()
    } else {
        String::from_utf16_lossy(&name[..len])
    })
}

fn file_key(name: &str) -> String {
    let ext = Path::new(name)
        .extension()
        .and_then(|s| s.to_str())
        .unwrap_or_default();
    if !ext.is_empty() && ext.len() <= 16 && ext.bytes().all(|c| c.is_ascii_alphanumeric()) {
        format!("type.{}", ext.to_ascii_lowercase())
    } else {
        "file".to_owned()
    }
}

fn stock(id: SHSTOCKICONID, extra: u32) -> HICON {
    let mut info = SHSTOCKICONINFO {
        cbSize: size_of::<SHSTOCKICONINFO>() as u32,
        ..Default::default()
    };
    if unsafe { SHGetStockIconInfo(id, SHGSI_ICON | SHGSI_LARGEICON | extra, &mut info) } >= 0 {
        info.hIcon
    } else {
        null_mut()
    }
}

fn associated(item: *const u16, flags: u32) -> HICON {
    let mut info = SHFILEINFOW::default();
    if unsafe {
        SHGetFileInfoW(
            item,
            FILE_ATTRIBUTE_NORMAL,
            &mut info,
            size_of::<SHFILEINFOW>() as u32,
            SHGFI_ICON | SHGFI_LARGEICON | flags,
        )
    } != 0
    {
        info.hIcon
    } else {
        null_mut()
    }
}

fn known(id: &GUID) -> HICON {
    let mut pidl = null_mut();
    if unsafe { SHGetKnownFolderIDList(id, KF_FLAG_DONT_VERIFY as u32, null_mut(), &mut pidl) } < 0
        || pidl.is_null()
    {
        return null_mut();
    }
    let icon = associated(pidl.cast(), SHGFI_PIDL);
    unsafe { CoTaskMemFree(pidl.cast()) };
    icon
}

fn load(key: &str) -> Option<Vec<u8>> {
    if key == "folder"
        && let Some(art) = folder_art()
    {
        return Some(art);
    }
    let icon = match key {
        "pc" => known(&FOLDERID_ComputerFolder),
        "home" => known(&FOLDERID_Profile),
        "display" => known(&FOLDERID_Desktop),
        "download" => known(&FOLDERID_Downloads),
        "text" => known(&FOLDERID_Documents),
        "picture" => known(&FOLDERID_Pictures),
        "music" => known(&FOLDERID_Music),
        "play" => known(&FOLDERID_Videos),
        "trash" => known(&FOLDERID_RecycleBinFolder),
        "folder" => stock(SIID_FOLDER, 0),
        "file" => stock(SIID_DOCNOASSOC, 0),
        "drive" => stock(SIID_DRIVEUNKNOWN, 0),
        "type.lnk" | "type.url" => stock(SIID_DOCASSOC, SHGSI_LINKOVERLAY),
        "type.exe" => stock(SIID_APPLICATION, 0),
        name if name.starts_with("type.") => {
            associated(wide(name).as_ptr(), SHGFI_USEFILEATTRIBUTES)
        }
        root if drive_key(root) == root => {
            let path = wide(root);
            match unsafe { GetDriveTypeW(path.as_ptr()) } {
                2 => stock(SIID_DRIVEREMOVE, 0),
                3 => associated(path.as_ptr(), 0),
                4 => stock(SIID_DRIVENET, 0),
                5 => stock(SIID_DRIVECD, 0),
                6 => stock(SIID_DRIVERAM, 0),
                _ => stock(SIID_DRIVEUNKNOWN, 0),
            }
        }
        _ => return None,
    };
    if icon.is_null() {
        return None;
    }
    let mut pixels = [0u8; (SIDE * SIDE * 4) as usize];
    let success = draw(icon, &mut pixels);
    unsafe {
        DestroyIcon(icon);
    }
    if !success || !pixels.as_chunks::<4>().0.iter().any(|p| p[3] != 0) {
        return None;
    }
    encode(&mut pixels, SIDE as u32, SIDE as u32)
}

/// Cache one high-DPI folder icon across all folder rows and the header. An
/// icon-only request on our own application directory avoids thumbnail scans
/// and loading shell customisations from arbitrary folders under the pointer.
fn folder_art() -> Option<Vec<u8>> {
    use windows::{
        Win32::{
            Foundation::SIZE,
            UI::Shell::{IShellItemImageFactory, SHCreateItemFromParsingName, SIIGBF_ICONONLY},
        },
        core::HSTRING,
    };
    let exe = std::env::current_exe().ok()?;
    let name = HSTRING::from(exe.parent()?.as_os_str());
    let factory: IShellItemImageFactory =
        unsafe { SHCreateItemFromParsingName(&name, None) }.ok()?;
    let bitmap = unsafe { factory.GetImage(SIZE { cx: 96, cy: 96 }, SIIGBF_ICONONLY) }
        .ok()?
        .0;
    if bitmap.is_null() {
        return None;
    }
    let result = bitmap_pixels(bitmap);
    unsafe { DeleteObject(bitmap) };
    result.and_then(|(mut pixels, w, h)| encode(&mut pixels, w, h))
}

fn bitmap_pixels(bitmap: HBITMAP) -> Option<(Vec<u8>, u32, u32)> {
    let mut b = BITMAP::default();
    if unsafe {
        GetObjectW(
            bitmap,
            size_of::<BITMAP>() as i32,
            (&mut b as *mut BITMAP).cast(),
        )
    } == 0
        || !(48..=256).contains(&b.bmWidth)
        || !(48..=256).contains(&b.bmHeight)
    {
        return None;
    }
    let mut pixels = vec![0u8; (b.bmWidth * b.bmHeight * 4) as usize];
    let mut info = BITMAPINFO {
        bmiHeader: BITMAPINFOHEADER {
            biSize: size_of::<BITMAPINFOHEADER>() as u32,
            biWidth: b.bmWidth,
            biHeight: -b.bmHeight,
            biPlanes: 1,
            biBitCount: 32,
            biCompression: BI_RGB,
            ..Default::default()
        },
        ..Default::default()
    };
    let dc = unsafe { CreateCompatibleDC(null_mut()) };
    if dc.is_null() {
        return None;
    }
    let rows = unsafe {
        GetDIBits(
            dc,
            bitmap,
            0,
            b.bmHeight as u32,
            pixels.as_mut_ptr().cast(),
            &mut info,
            DIB_RGB_COLORS,
        )
    };
    unsafe { DeleteDC(dc) };
    (rows == b.bmHeight && pixels.as_chunks::<4>().0.iter().any(|p| p[3] != 0)).then_some((
        pixels,
        b.bmWidth as u32,
        b.bmHeight as u32,
    ))
}

fn encode(pixels: &mut [u8], w: u32, h: u32) -> Option<Vec<u8>> {
    // DrawIconEx renders premultiplied BGRA. PNG stores straight RGBA.
    for p in pixels.as_chunks_mut::<4>().0 {
        p.swap(0, 2);
        let alpha = p[3] as u32;
        if alpha > 0 && alpha < 255 {
            for v in &mut p[..3] {
                *v = ((*v as u32 * 255 + alpha / 2) / alpha).min(255) as u8;
            }
        }
    }
    let mut png = Vec::new();
    PngEncoder::new(&mut png)
        .write_image(pixels, w, h, ExtendedColorType::Rgba8)
        .ok()?;
    Some(png)
}

fn draw(icon: HICON, pixels: &mut [u8; (SIDE * SIDE * 4) as usize]) -> bool {
    let info = BITMAPINFO {
        bmiHeader: BITMAPINFOHEADER {
            biSize: size_of::<BITMAPINFOHEADER>() as u32,
            biWidth: SIDE,
            biHeight: -SIDE,
            biPlanes: 1,
            biBitCount: 32,
            biCompression: BI_RGB,
            ..Default::default()
        },
        ..Default::default()
    };
    unsafe {
        let dc = CreateCompatibleDC(null_mut());
        if dc.is_null() {
            return false;
        }
        let mut bits = null_mut();
        let bitmap = CreateDIBSection(dc, &info, DIB_RGB_COLORS, &mut bits, null_mut(), 0);
        let mut success = false;
        if !bitmap.is_null() && !bits.is_null() {
            let previous = SelectObject(dc, bitmap);
            if !previous.is_null() && previous as isize != -1 {
                bits.cast::<u8>().write_bytes(0, pixels.len());
                if DrawIconEx(dc, 0, 0, icon, SIDE, SIDE, 0, null_mut(), DI_NORMAL) != 0
                    && GdiFlush() != 0
                {
                    std::ptr::copy_nonoverlapping(
                        bits.cast::<u8>(),
                        pixels.as_mut_ptr(),
                        pixels.len(),
                    );
                    success = true;
                }
                SelectObject(dc, previous);
            }
        }
        if !bitmap.is_null() {
            DeleteObject(bitmap);
        }
        DeleteDC(dc);
        success
    }
}

impl super::Window {
    pub(super) fn verify_preview_head(&mut self, out: &Path) -> Result<()> {
        use super::Command;
        let sample = out.join("预览属性");
        std::fs::create_dir(&sample)?;
        std::fs::create_dir(sample.join("设计稿"))?;
        std::fs::write(sample.join("示例.dll"), [0_u8; 8])?;
        self.command(Command::open(vec![sample]))?;
        self.wait_ready()?;
        if self.view["previewArt"] != "location" {
            return Err("本地目录头部未更新".into());
        }
        self.shot(out, "preview-directory")?;
        for (name, art, shot) in [
            ("设计稿", "folder", "preview-folder"),
            ("示例.dll", "file", "preview-binary"),
        ] {
            let id = self.view["rows"]
                .as_array()
                .and_then(|rows| rows.iter().find(|r| r["name"] == name))
                .and_then(|r| r["id"].as_u64())
                .ok_or("未找到预览样本")? as usize;
            self.command(Command {
                id,
                ..Command::new("select")
            })?;
            self.wait_ready()?;
            if self.view["previewArt"] != art {
                return Err(format!("预览头部未更新 {name}").into());
            }
            let start = std::time::Instant::now();
            while self.workers.icons.loading && start.elapsed() < std::time::Duration::from_secs(2)
            {
                self.wait_ready()?;
                std::thread::sleep(std::time::Duration::from_millis(5));
            }
            self.shot(out, shot)?;
        }
        self.command(Command::new("all"))?;
        self.wait_ready()?;
        if self.view["previewLines"].as_array().map(Vec::len) != Some(2) {
            return Err("多选预览未更新".into());
        }
        self.shot(out, "preview-multi")?;
        self.command(Command::open(vec![out.join("Sample.zip")]))?;
        self.wait_ready()?;
        self.shot(out, "preview-archive")
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn icon_requests_are_synthetic_and_do_not_reference_real_files() {
        assert_eq!(file_key("private/path/Picture.PNG"), "type.png");
        assert_eq!(file_key("relative/name.lnk"), "type.lnk");
        assert_eq!(file_key("file.txt:stream"), "file");
        assert_eq!(file_key("no_suffix"), "file");
        assert_eq!(drive_key(r"\\host\share"), "drive");
        assert_eq!(drive_key(r"D:\"), r"D:\");
    }
}
