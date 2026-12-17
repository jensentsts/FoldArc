//! One native drop target for Explorer and all FoldArc windows. The Shell
//! owns the drag image. Never call the application recursively from OLE.
use super::{Result, Window, fileops};
use std::{
    cell::{Cell, RefCell},
    path::PathBuf,
};
use windows::{
    Win32::{
        Foundation::{E_INVALIDARG, HWND, POINT, POINTL},
        System::{
            Com::{CLSCTX_INPROC_SERVER, CoCreateInstance, IDataObject},
            Ole::*,
            SystemServices::MODIFIERKEYS_FLAGS,
        },
        UI::Shell::*,
    },
    core::{Ref, Result as WinResult, implement},
};
use windows_sys::Win32::{
    Foundation::HWND as RawWindow,
    UI::WindowsAndMessaging::{KillTimer, PostMessageW, SetTimer},
};
pub struct Packet {
    pub paths: Vec<PathBuf>,
    // Freeze client coordinates before a delayed IDataObject can pump
    // WM_MOVE or WM_DPICHANGED. Keep POINTL intact for Shell and diagnostics.
    pub client: Option<(i32, i32, u32)>,
    pub session: u64,
    pub x: i32,
    pub y: i32,
    pub keys: u32,
    pub origin: Option<String>,
    hwnd: RawWindow,
}
const DRAG_TIMER: usize = 0xFA34;
thread_local! {
    static QUEUE: RefCell<Vec<Packet>> = const { RefCell::new(Vec::new()) };
    static SESSION: Cell<u64> = const { Cell::new(0) };
    static KEYS: Cell<u32> = const { Cell::new(0) };
    static SOURCES: RefCell<Vec<PathBuf>> = const { RefCell::new(Vec::new()) };
    static HOVER: Cell<Option<(RawWindow, i32, i32)>> = const { Cell::new(None) };
    static ORIGIN: RefCell<Option<(RawWindow, String)>> = const { RefCell::new(None) };
    static MODAL: Cell<*mut Window> = const { Cell::new(std::ptr::null_mut()) };
}
pub(super) fn queued(hwnd: RawWindow) -> bool {
    QUEUE.with(|q| q.borrow().iter().any(|p| p.hwnd == hwnd))
}
pub fn drain(hwnd: RawWindow) -> Vec<Packet> {
    QUEUE.with(|q| {
        let mut queue = q.borrow_mut();
        if queue.is_empty() {
            return Vec::new();
        }
        let (ours, rest) = std::mem::take(&mut *queue)
            .into_iter()
            .partition(|p| p.hwnd == hwnd);
        *queue = rest;
        ours
    })
}

pub(super) fn hover(hwnd: RawWindow) -> Option<(i32, i32)> {
    HOVER
        .get()
        .and_then(|(h, x, y)| (h == hwnd).then_some((x, y)))
}
pub(super) fn with_sources<T>(
    hwnd: RawWindow,
    f: impl FnOnce(&[PathBuf], u32, Option<&str>) -> T,
) -> T {
    let origin = local_origin(hwnd);
    SOURCES.with(|s| f(&s.borrow(), KEYS.get(), origin.as_deref()))
}
fn local_origin(hwnd: RawWindow) -> Option<String> {
    ORIGIN.with(|o| {
        o.borrow()
            .as_ref()
            .filter(|(h, _)| *h == hwnd)
            .map(|(_, p)| p.clone())
    })
}
pub(super) fn session() -> u64 {
    SESSION.get()
}
fn track(hwnd: RawWindow, pt: &POINTL, keys: u32) {
    let changed = KEYS.replace(keys) != keys;
    let old = HOVER.replace(Some((hwnd, pt.x, pt.y)));
    if old.is_none_or(|(h, _, _)| h != hwnd) {
        unsafe {
            SetTimer(hwnd, DRAG_TIMER, 32, Some(tick));
            PostMessageW(hwnd, super::worker::WAKE, 0, 0);
        }
    } else if changed {
        // A modifier can change without any mouse movement.
        unsafe {
            PostMessageW(hwnd, super::worker::WAKE, 0, 0);
        }
    }
}
fn stop(hwnd: RawWindow) {
    if hover(hwnd).is_some() {
        HOVER.set(None);
        KEYS.set(0);
        SOURCES.with(|s| s.take());
        unsafe {
            // A suspended source does not pump our WAKE message until the
            // system drag finishes. Let one final tick clear its hover state.
            if MODAL.get().is_null() {
                KillTimer(hwnd, DRAG_TIMER);
            }
            PostMessageW(hwnd, super::worker::WAKE, 0, 0);
        }
    }
}

// SHDoDragDrop pumps its own modal message loop. Only that loop may borrow
// the suspended source, only on this STA and never recursively. Other windows
// use their ordinary message pumps, and IDropTarget never calls UI code.
unsafe extern "system" fn tick(hwnd: RawWindow, _: u32, _: usize, _: u32) {
    if hover(hwnd).is_none() {
        unsafe {
            KillTimer(hwnd, DRAG_TIMER);
        }
    }
    let ptr = MODAL.replace(std::ptr::null_mut());
    if ptr.is_null() {
        return;
    }
    let _ = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
        // SAFETY: set solely by start(), which has an exclusive borrow for
        // the entire synchronous drag. No callback can borrow it twice.
        let window = unsafe { &mut *ptr };
        if window.ui.hwnd == hwnd {
            let _ = window.drag_tick();
            if window.pending.is_some() {
                let _ = window.receive();
            }
        }
    }));
    MODAL.set(ptr);
}

fn collect(obj: &IDataObject, limit: u32) -> WinResult<Vec<PathBuf>> {
    unsafe {
        let array: IShellItemArray = SHCreateShellItemArrayFromDataObject(obj)?;
        let count = array.GetCount()?;
        if count == 0 || count > limit {
            return Err(E_INVALIDARG.into());
        }
        (0..count)
            .map(|index| {
                let item = array.GetItemAt(index)?;
                fileops::name(&item, SIGDN_FILESYSPATH)
                    .filter(|p| p.is_absolute())
                    .ok_or_else(|| E_INVALIDARG.into())
            })
            .collect()
    }
}
#[implement(IDropTarget)]
struct Target {
    hwnd: HWND,
    helper: Option<IDropTargetHelper>,
    can_copy: Cell<bool>,
    can_move: Cell<bool>,
}
fn point(pt: &POINTL) -> POINT {
    POINT { x: pt.x, y: pt.y }
}
impl IDropTarget_Impl for Target_Impl {
    fn DragEnter(
        &self,
        data: Ref<IDataObject>,
        keys: MODIFIERKEYS_FLAGS,
        pt: &POINTL,
        effect: *mut DROPEFFECT,
    ) -> WinResult<()> {
        // Leave and re-entry can both occur before the UI gets a tick.
        if let Some((old, _, _)) = HOVER.get() {
            stop(old);
        }
        SESSION.set(session().wrapping_add(1));
        let obj = data.ok()?;
        unsafe {
            if effect.is_null() {
                return Err(E_INVALIDARG.into());
            }
            // Shell receives COPY only. A move is a separate, confirmed
            // transaction after the destination has accepted the drop.
            self.can_move
                .set((*effect & DROPEFFECT_MOVE) != DROPEFFECT_NONE);
            let format = windows::Win32::System::Com::FORMATETC {
                cfFormat: 15, // CF_HDROP
                dwAspect: 1,
                lindex: -1,
                tymed: 1,
                ..Default::default()
            };
            self.can_copy.set(
                (*effect & DROPEFFECT_COPY) != DROPEFFECT_NONE && obj.QueryGetData(&format).is_ok(),
            );
            *effect = if self.can_copy.get() {
                DROPEFFECT_COPY
            } else {
                DROPEFFECT_NONE
            };
            if let Some(h) = &self.helper {
                let _ = h.DragEnter(self.hwnd, obj, &point(pt), *effect);
            }
        }
        // Resolve a small selection once, never on each DragOver. The full
        // payload is always read afresh and validated when the button is released.
        if self.can_copy.get() {
            let paths = collect(obj, 128).unwrap_or_default();
            SOURCES.with(|s| s.replace(paths));
        }
        self.DragOver(keys, pt, effect)
    }
    fn DragOver(
        &self,
        keys: MODIFIERKEYS_FLAGS,
        pt: &POINTL,
        effect: *mut DROPEFFECT,
    ) -> WinResult<()> {
        if effect.is_null() {
            return Err(E_INVALIDARG.into());
        }
        if self.can_copy.get() {
            track(
                self.hwnd.0,
                pt,
                if self.can_move.get() { keys.0 } else { 8 },
            );
        }
        unsafe {
            *effect = if self.can_copy.get() {
                DROPEFFECT_COPY
            } else {
                DROPEFFECT_NONE
            };
            if let Some(h) = &self.helper {
                let _ = h.DragOver(&point(pt), *effect);
            }
        }
        Ok(())
    }
    fn DragLeave(&self) -> WinResult<()> {
        stop(self.hwnd.0);
        self.can_copy.set(false);
        if let Some(h) = &self.helper {
            unsafe {
                let _ = h.DragLeave();
            }
        }
        Ok(())
    }
    fn Drop(
        &self,
        data: Ref<IDataObject>,
        keys: MODIFIERKEYS_FLAGS,
        pt: &POINTL,
        effect: *mut DROPEFFECT,
    ) -> WinResult<()> {
        if effect.is_null() {
            return Err(E_INVALIDARG.into());
        }
        let session = session();
        let mut pixel = windows_sys::Win32::Foundation::POINT { x: pt.x, y: pt.y };
        let client = unsafe {
            (windows_sys::Win32::Graphics::Gdi::ScreenToClient(self.hwnd.0, &mut pixel) != 0).then(
                || {
                    (
                        pixel.x,
                        pixel.y,
                        windows_sys::Win32::UI::HiDpi::GetDpiForWindow(self.hwnd.0),
                    )
                },
            )
        };
        stop(self.hwnd.0);
        let obj = data.ok()?;
        unsafe {
            *effect = DROPEFFECT_NONE;
            if self.can_copy.replace(false)
                && let Ok(paths) = collect(obj, 65536)
            {
                let packet = Packet {
                    paths,
                    session,
                    client,
                    x: pt.x,
                    y: pt.y,
                    // A read-only export or clipboard snapshot may only be copied,
                    // even if Shift is pressed or a move prompt would be offered.
                    keys: if self.can_move.get() { keys.0 } else { 8 },
                    hwnd: self.hwnd.0,
                    origin: local_origin(self.hwnd.0),
                };
                QUEUE.with(|q| q.borrow_mut().push(packet));
                *effect = DROPEFFECT_COPY;
                windows_sys::Win32::UI::WindowsAndMessaging::PostMessageW(
                    self.hwnd.0,
                    super::worker::WAKE,
                    0,
                    0,
                );
            }
            if let Some(h) = &self.helper {
                let _ = h.Drop(obj, &point(pt), *effect);
            }
        }
        Ok(())
    }
}
mod monitors;
struct Hidden(RawWindow);
impl Hidden {
    fn new() -> Result<Self> {
        Self::at(0, 0)
    }
    fn at(x: i32, y: i32) -> Result<Self> {
        use windows_sys::Win32::UI::WindowsAndMessaging::{CreateWindowExW, WS_POPUP};
        let hwnd = unsafe {
            CreateWindowExW(
                0,
                windows_sys::core::w!("STATIC"),
                std::ptr::null(),
                WS_POPUP,
                x,
                y,
                1,
                1,
                std::ptr::null_mut(),
                std::ptr::null_mut(),
                std::ptr::null_mut(),
                std::ptr::null(),
            )
        };
        if hwnd.is_null() {
            return Err(std::io::Error::last_os_error().into());
        }
        Ok(Self(hwnd))
    }
}
impl Drop for Hidden {
    fn drop(&mut self) {
        unsafe {
            windows_sys::Win32::UI::WindowsAndMessaging::DestroyWindow(self.0);
        }
    }
}
// Shell item parsing expands short names and restores the case stored by NTFS.
// Check the ordered file identities in the probe, never resolve user drop paths
// on the UI thread during an actual drag.
fn verify_paths(actual: &[PathBuf], expected: &[PathBuf]) -> Result<()> {
    if actual.len() != expected.len() {
        return Err("拖放的项目数量不一致".into());
    }
    for (got, want) in actual.iter().zip(expected) {
        if got.canonicalize()? != want.canonicalize()? {
            return Err(format!("拖放路径不一致，收到 {got:?}，预期 {want:?}").into());
        }
    }
    Ok(())
}
pub struct Registration(HWND, IDropTarget);
impl Registration {
    /// Exercise two real, registered HWNDs and the Shell's IDataObject without
    /// synthesizing pointer input or changing the user's clipboard.
    pub(super) fn verify_transfer(&self) -> Result<()> {
        let files = tempfile::tempdir()?;
        let paths = [files.path().join("示例.txt"), files.path().join("folder")];
        std::fs::write(&paths[0], b"FoldArc OLE")?;
        std::fs::create_dir(&paths[1])?;
        let data = fileops::data(&paths)?;
        let hidden = Hidden::new()?;
        let second = Self::register(hidden.0)?;
        for (source, target, movable) in [(self, &second, false), (&second, self, true)] {
            let point = POINTL {
                x: -40_720,
                y: -1_150,
            };
            let keys = MODIFIERKEYS_FLAGS(4);
            let allowed = if movable {
                DROPEFFECT_COPY | DROPEFFECT_MOVE
            } else {
                DROPEFFECT_COPY
            };
            let mut effect = allowed;
            unsafe {
                source.1.DragEnter(&data, keys, point, &mut effect)?;
                source.1.DragLeave()?;
                effect = allowed;
                target.1.DragEnter(&data, keys, point, &mut effect)?;
                target.1.DragOver(keys, point, &mut effect)?;
                target.1.Drop(&data, keys, point, &mut effect)?;
            }
            if effect != DROPEFFECT_COPY || !drain(source.0.0).is_empty() {
                return Err("跨窗口拖放目标不正确".into());
            }
            let packets = drain(target.0.0);
            if packets.len() != 1
                || packets[0].keys != if movable { 4 } else { 8 }
                || (packets[0].x, packets[0].y) != (point.x, point.y)
            {
                return Err("跨窗口拖放次数、坐标或复制权限不匹配".into());
            }
            let mut origin = windows_sys::Win32::Foundation::POINT::default();
            if unsafe { windows_sys::Win32::Graphics::Gdi::ClientToScreen(target.0.0, &mut origin) }
                == 0
                || packets[0].client.map(|(x, y, _)| (x, y))
                    != Some((point.x - origin.x, point.y - origin.y))
            {
                return Err("Signed client coordinates were truncated".into());
            }
            verify_paths(&packets[0].paths, &paths)?;
        }
        Ok(())
    }

    // Run the source and destination callbacks on two registered HWNDs.
    // Keep the source alive until the destination has completed the transfer.
    pub(super) fn cross_window(
        &self,
        window: &mut Window,
        pos: (f32, f32),
        paths: &[PathBuf],
        out: &std::path::Path,
        dpi: Option<usize>,
    ) -> Result<()> {
        let hidden = monitors::source(window.ui.hwnd)?;
        let source = Self::register(hidden.0)?;
        let data = fileops::data(paths)?;
        let source_dpi = unsafe { windows_sys::Win32::UI::HiDpi::GetDpiForWindow(hidden.0) };
        let attached = drag_image(&data, paths, window.dark, source_dpi, false)?;
        let allowed = DROPEFFECT_COPY | DROPEFFECT_MOVE;
        let mut effect = allowed;
        use windows_sys::Win32::{Foundation::POINT as Pixel, Graphics::Gdi::ClientToScreen};
        let mut origin = Pixel::default();
        if unsafe { ClientToScreen(hidden.0, &mut origin) } == 0 {
            return Err(std::io::Error::last_os_error().into());
        }
        let start = POINTL {
            x: origin.x,
            y: origin.y,
        };
        unsafe {
            source
                .1
                .DragEnter(&data, MODIFIERKEYS_FLAGS(1), start, &mut effect)?;
            if hover(hidden.0) != Some((start.x, start.y)) || effect != DROPEFFECT_COPY {
                return Err("Source did not accept the OLE drag".into());
            }
            source.1.DragLeave()?;
        }
        if hover(hidden.0).is_some() || queued(hidden.0) || KEYS.get() != 0 {
            return Err("Stale source drag state after leave".into());
        }
        let scale = window.pointer_scale();
        let mut loc = Pixel {
            x: (pos.0 * scale).round() as i32,
            y: (pos.1 * scale).round() as i32,
        };
        if unsafe { ClientToScreen(window.ui.hwnd, &mut loc) } == 0 {
            return Err(std::io::Error::last_os_error().into());
        }
        let pt = POINTL { x: loc.x, y: loc.y };
        let entry = POINTL {
            x: pt.x + 12,
            y: pt.y,
        };
        effect = allowed;
        unsafe {
            self.1
                .DragEnter(&data, MODIFIERKEYS_FLAGS(1), entry, &mut effect)?;
        }
        if hover(window.ui.hwnd) != Some((entry.x, entry.y)) {
            return Err("Missing hover on destination".into());
        }
        for (keys, stem) in [(1, "drop-choice"), (5, "drop-move"), (9, "drop-copy")] {
            effect = allowed;
            unsafe {
                self.1.DragOver(MODIFIERKEYS_FLAGS(keys), pt, &mut effect)?;
            }
            match dpi {
                Some(d) if keys == 9 => window.shot(out, &format!("drop-copy-{d}"))?,
                Some(_) => {
                    window.wait_ready()?;
                    window.ui.paint();
                }
                None => window.shot(out, stem)?,
            }
            if !window.bounds(c"dropMark").inside(pos.0, pos.1)
                || !window.verify_hint_state(pos, paths, keys)
                || KEYS.get() != keys
                || effect != DROPEFFECT_COPY
                || hover(window.ui.hwnd) != Some((pt.x, pt.y))
                || hover(hidden.0).is_some()
            {
                return Err(format!("Drag target mismatch {keys} at DPI {dpi:?}").into());
            }
        }
        if dpi == Some(144) {
            monitors::stationary(window, pt)?;
        }
        if dpi.is_some() {
            unsafe {
                self.1.DragLeave()?;
            }
            window.wait_ready()?;
            if hover(window.ui.hwnd).is_some()
                || queued(window.ui.hwnd)
                || KEYS.get() != 0
                || SOURCES.with(|s| !s.borrow().is_empty())
            {
                return Err("Stale destination after DragLeave".into());
            }
            if window.drag_hint_visible() {
                return Err("Stale hint after leave".into());
            }
            // Re-enter and release without waiting for a frame, as in a fast
            // cross-window drop. The release point, not the last hover, wins.
            effect = allowed;
            unsafe {
                self.1.DragEnter(
                    &data,
                    MODIFIERKEYS_FLAGS(1),
                    POINTL {
                        x: pt.x,
                        y: pt.y + 72,
                    },
                    &mut effect,
                )?;
            }
        }
        effect = allowed;
        unsafe {
            self.1.Drop(&data, MODIFIERKEYS_FLAGS(8), pt, &mut effect)?;
        }
        if dpi == Some(96)
            && unsafe {
                windows_sys::Win32::UI::WindowsAndMessaging::GetSystemMetrics(
                    windows_sys::Win32::UI::WindowsAndMessaging::SM_CMONITORS,
                )
            } == 1
        {
            monitors::delayed_dispatch(window)?;
        } else {
            window.wait_ready()?;
        }
        monitors::record(out, hidden.0, window.ui.hwnd, start, pt, scale, attached)?;
        if effect != DROPEFFECT_COPY
            || hover(window.ui.hwnd).is_some()
            || queued(hidden.0)
            || queued(window.ui.hwnd)
        {
            return Err("Stale destination after Drop".into());
        }
        Ok(())
    }
    pub(super) fn verify_folder_drop(
        &self,
        window: &mut Window,
        pos: (f32, f32),
        paths: &[PathBuf],
        out: &std::path::Path,
    ) -> Result<()> {
        self.cross_window(window, pos, paths, out, None)
    }
    pub fn register(hwnd: windows_sys::Win32::Foundation::HWND) -> Result<Self> {
        let hwnd = HWND(hwnd);
        unsafe {
            let helper = CoCreateInstance(&CLSID_DragDropHelper, None, CLSCTX_INPROC_SERVER).ok();
            let target: IDropTarget = Target {
                hwnd,
                helper,
                can_copy: Cell::new(false),
                can_move: Cell::new(false),
            }
            .into();
            RegisterDragDrop(hwnd, &target)?;
            // Otherwise the Shell may retry a rejected OLE drop as WM_DROPFILES.
            DragAcceptFiles(hwnd, false);
            Ok(Self(hwnd, target))
        }
    }
}
impl Drop for Registration {
    fn drop(&mut self) {
        stop(self.0.0);
        drop(drain(self.0.0));
        unsafe {
            let _ = RevokeDragDrop(self.0);
        }
    }
}
pub(super) fn window_station_visible() -> bool {
    use windows_sys::Win32::{
        System::StationsAndDesktops::*, UI::WindowsAndMessaging::WSF_VISIBLE,
    };
    let mut flags = USEROBJECTFLAGS::default();
    unsafe {
        GetUserObjectInformationW(
            GetProcessWindowStation(),
            UOI_FLAGS,
            (&raw mut flags).cast(),
            size_of::<USEROBJECTFLAGS>() as u32,
            std::ptr::null_mut(),
        ) == 0
            || flags.dwFlags & WSF_VISIBLE as u32 != 0
    }
}

// GDI rendering is mandatory everywhere. Only Shell's optional decoration
// may be unavailable on a service station or when full-window drag is off.
fn shell_image_required() -> bool {
    use windows_sys::Win32::UI::WindowsAndMessaging::*;
    let mut full = 0i32;
    window_station_visible()
        && unsafe {
            SystemParametersInfoW(SPI_GETDRAGFULLWINDOWS, 0, (&raw mut full).cast(), 0) == 0
                || full != 0
        }
}

// Attach the same compact filename and count card as the original UI.
// Once initialized, Windows owns the bitmap and tracks the pointer, even
// over a different application's window. There is no per-move raster work.
fn drag_image(
    data: &IDataObject,
    paths: &[PathBuf],
    dark: bool,
    dpi: u32,
    folder: bool,
) -> Result<bool> {
    use std::ptr::null_mut;
    use windows::Win32::{
        Foundation::{COLORREF, SIZE},
        Graphics::Gdi::HBITMAP,
    };
    use windows_sys::Win32::{Foundation::RECT, Graphics::Gdi::*};
    let Some(name) = paths.first().and_then(|p| p.file_name()) else {
        return Err("Missing drag filename".into());
    };
    let scale = |v: i32| (v * dpi.clamp(96, 384) as i32 + 48) / 96;
    let (width, height) = (scale(232), scale(56));
    let info = BITMAPINFO {
        bmiHeader: BITMAPINFOHEADER {
            biSize: size_of::<BITMAPINFOHEADER>() as u32,
            biWidth: width,
            biHeight: -height,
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
            return Err("Unable to render Shell drag bitmap".into());
        }
        let mut bits = null_mut();
        let bmp = CreateDIBSection(dc, &info, DIB_RGB_COLORS, &mut bits, null_mut(), 0);
        if bmp.is_null() || bits.is_null() {
            if !bmp.is_null() {
                DeleteObject(bmp);
            }
            DeleteDC(dc);
            return Err("Unable to render Shell drag bitmap".into());
        }
        let old = SelectObject(dc, bmp);
        if old.is_null() || old as isize == -1 {
            DeleteObject(bmp);
            DeleteDC(dc);
            return Err("Unable to render Shell drag bitmap".into());
        }
        {
            let pix = std::slice::from_raw_parts_mut(bits.cast::<u32>(), (width * height) as usize);
            pix.fill(0);
            let mut rect = |l, t, r, b, color| {
                for y in scale(t)..scale(b) {
                    pix[(y * width + scale(l)) as usize..(y * width + scale(r)) as usize]
                        .fill(color);
                }
            };
            if paths.len() > 1 {
                rect(9, 9, 231, 55, 0xff95b5de);
            }
            rect(2, 2, 224, 48, 0xff4a93df);
            rect(3, 3, 223, 47, if dark { 0xff292c32 } else { 0xfff4f8ff });
            if folder {
                rect(11, 16, 21, 20, 0xffe89b22);
                rect(11, 19, 33, 34, 0xffffc14a);
            } else {
                rect(13, 15, 29, 35, 0xff2164cc);
                rect(16, 20, 26, 22, 0xffffffff);
                rect(16, 25, 23, 27, 0xffffffff);
            }
            if paths.len() > 1 {
                rect(165, 13, 215, 37, 0xff2164cc);
            }
        }
        let font = CreateFontW(
            scale(15),
            0,
            0,
            0,
            500,
            0,
            0,
            0,
            1,
            0,
            0,
            4,
            0,
            windows_sys::core::w!("Segoe UI"),
        );
        let prev = if font.is_null() {
            null_mut()
        } else {
            SelectObject(dc, font)
        };
        SetBkMode(dc, TRANSPARENT as i32);
        let text = |s: &str, l, r, color, align| {
            SetTextColor(dc, color);
            let mut rect = RECT {
                left: scale(l),
                top: scale(3),
                right: scale(r),
                bottom: scale(47),
            };
            DrawTextW(
                dc,
                super::wide(s).as_ptr(),
                -1,
                &mut rect,
                DT_NOPREFIX | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS | align,
            );
        };
        text(
            &name.to_string_lossy(),
            40,
            if paths.len() > 1 { 160 } else { 212 },
            if dark { 0xfff7f4 } else { 0x452a1b },
            DT_LEFT,
        );
        if paths.len() > 1 {
            text(&paths.len().to_string(), 165, 215, 0xffffff, DT_CENTER);
        }
        GdiFlush();
        if !prev.is_null() {
            SelectObject(dc, prev);
        }
        SelectObject(dc, old);
        DeleteDC(dc);
        if !font.is_null() {
            DeleteObject(font);
        }
        let pix = std::slice::from_raw_parts_mut(bits.cast::<u32>(), (width * height) as usize);
        for y in scale(2)..scale(48) {
            for p in &mut pix[(y * width + scale(2)) as usize..(y * width + scale(224)) as usize] {
                *p |= 0xff000000;
            }
        }
        let image = SHDRAGIMAGE {
            sizeDragImage: SIZE {
                cx: width,
                cy: height,
            },
            ptOffset: POINT::default(),
            hbmpDragImage: HBITMAP(bmp),
            crColorKey: COLORREF(u32::MAX),
        };
        let attached = CoCreateInstance::<_, IDragSourceHelper>(
            &CLSID_DragDropHelper,
            None,
            CLSCTX_INPROC_SERVER,
        )
        .and_then(|helper| helper.InitializeFromBitmap(&image, data));
        if let Err(e) = attached {
            DeleteObject(bmp);
            if shell_image_required() {
                return Err(format!("Shell drag image at {dpi} DPI: {e}").into());
            }
            return Ok(false);
        }
        Ok(true)
    }
}
pub(super) fn start(window: &mut Window, paths: &[PathBuf], read_only: bool) -> Result<()> {
    let hwnd = window.ui.hwnd;
    let data = fileops::data(paths)?;
    let dpi = (window.pointer_scale() * 96.).round() as u32;
    let folder = window.view["rows"].as_array().is_some_and(|rows| {
        rows.iter().any(|r| {
            r["icon"] == "folder"
                && paths.first().is_some_and(|path| {
                    path.file_name().and_then(|s| s.to_str()) == r["name"].as_str()
                })
        })
    });
    let _ = drag_image(&data, paths, window.dark, dpi, folder);
    let effects = if read_only {
        DROPEFFECT_COPY
    } else {
        DROPEFFECT_COPY | DROPEFFECT_MOVE
    };
    if ORIGIN.with(|o| o.borrow().is_some()) {
        return Ok(());
    }
    ORIGIN.with(|o| o.replace(Some((hwnd, window.drag_origin()))));
    MODAL.set(window);
    let result = unsafe { SHDoDragDrop(Some(HWND(hwnd)), &data, None, effects) };
    MODAL.set(std::ptr::null_mut());
    ORIGIN.with(|o| o.replace(None));
    stop(hwnd);
    result?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn paired_windows_exchange_shell_data_without_input() -> Result<()> {
        let _com = fileops::Apartment::new()?;
        let hidden = Hidden::new()?;
        let window = Registration::register(hidden.0)?;
        window.verify_transfer()?;
        let temp = tempfile::tempdir()?;
        let paths = [temp.path().join("readme.txt"), temp.path().join("folder")];
        std::fs::write(&paths[0], b"test")?;
        std::fs::create_dir(&paths[1])?;
        assert!(verify_paths(&paths, &paths[..1]).is_err());
        assert!(verify_paths(&paths, &[paths[1].clone(), paths[0].clone()]).is_err());
        for (n, dpi) in [(1, 96), (2, 144), (2, 192)] {
            let data = fileops::data(&paths[..n])?;
            let attached = drag_image(&data, &paths[..n], n == 2, dpi, false)?;
            assert!(attached || !shell_image_required());
            verify_paths(&collect(&data, 65536)?, &paths[..n])?;
        }
        Ok(())
    }
}

#[cfg(test)]
mod process;
