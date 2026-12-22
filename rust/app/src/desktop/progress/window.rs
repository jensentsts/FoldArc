//! A single-task native host. Keep the system frame, DPI and button input.
//! Painting a label and a meter does not need a D3D device or a render thread.
use super::super::{Result, TIMER, wide};
use std::{
    cell::{Cell, RefCell},
    ptr::{null, null_mut},
    time::Instant,
};
use windows_sys::{
    Win32::{
        Foundation::{HWND, LPARAM, LRESULT, POINT, RECT, WPARAM},
        Graphics::{
            Dwm::{DWMWA_USE_IMMERSIVE_DARK_MODE, DwmSetWindowAttribute},
            Gdi::*,
        },
        System::LibraryLoader::GetModuleHandleW,
        UI::{
            Controls::{
                BPBF_COMPATIBLEBITMAP, BeginBufferedPaint, BufferedPaintInit, BufferedPaintUnInit,
                DRAWITEMSTRUCT, EndBufferedPaint, ODS_DISABLED, ODS_FOCUS, ODS_SELECTED,
            },
            HiDpi::*,
            Input::KeyboardAndMouse::{
                EnableWindow, GetFocus, SetFocus, TME_LEAVE, TRACKMOUSEEVENT, TrackMouseEvent,
            },
            WindowsAndMessaging::*,
        },
    },
    core::w,
};

pub(super) const CANCEL: u32 = WM_APP + 482;
const CLASS: *const u16 = w!("FoldArc.Task");
const STYLE: u32 = WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX | WS_CLIPCHILDREN;

struct View {
    dark: bool,
    start: Instant,
    status: RefCell<Vec<u16>>,
    detail: RefCell<Vec<u16>>,
    percent: Cell<Option<usize>>,
    failed: Cell<bool>,
    hover: Cell<bool>,
    fonts: RefCell<Fonts>,
    buffered: bool,
}

impl Drop for View {
    fn drop(&mut self) {
        if self.buffered {
            unsafe {
                BufferedPaintUnInit();
            }
        }
    }
}

pub(super) struct TaskWindow {
    pub hwnd: HWND,
    button: HWND,
    view: Box<View>,
}

impl Drop for TaskWindow {
    fn drop(&mut self) {
        unsafe {
            DestroyWindow(self.hwnd);
        }
    }
}

fn scale(dpi: u32, n: i32) -> i32 {
    (n * dpi as i32 + 48) / 96
}

impl TaskWindow {
    pub fn show(dark: bool, title: &str, status: &str, detail: &str, button: &str) -> Result<Self> {
        let view = Box::new(View {
            dark,
            start: Instant::now(),
            status: wide(status).into(),
            detail: wide(detail).into(),
            percent: Cell::new(None),
            failed: Cell::new(false),
            hover: Cell::new(false),
            fonts: RefCell::default(),
            buffered: unsafe { BufferedPaintInit() >= 0 },
        });
        // This process owns one short-lived window on the launch thread.
        unsafe {
            SetThreadDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
            let module = GetModuleHandleW(null());
            let class = WNDCLASSW {
                lpfnWndProc: Some(proc),
                hInstance: module,
                hIcon: LoadIconW(module, std::ptr::without_provenance(1)),
                hCursor: LoadCursorW(null_mut(), IDC_ARROW),
                lpszClassName: CLASS,
                ..Default::default()
            };
            if RegisterClassW(&class) == 0 {
                return Err(std::io::Error::last_os_error().into());
            }
            let mut point = POINT::default();
            GetCursorPos(&mut point);
            let mut monitor = MONITORINFO {
                cbSize: size_of::<MONITORINFO>() as u32,
                ..Default::default()
            };
            if GetMonitorInfoW(
                MonitorFromPoint(point, MONITOR_DEFAULTTONEAREST),
                &mut monitor,
            ) == 0
            {
                return Err(std::io::Error::last_os_error().into());
            }
            let work = monitor.rcWork;
            let x = (work.left + work.right) / 2;
            let y = (work.top + work.bottom) / 2;
            let hwnd = CreateWindowExW(
                0,
                CLASS,
                wide(title).as_ptr(),
                STYLE,
                x,
                y,
                1,
                1,
                null_mut(),
                null_mut(),
                module,
                null(),
            );
            if hwnd.is_null() {
                return Err(std::io::Error::last_os_error().into());
            }
            let mut host = Self {
                hwnd,
                view,
                button: null_mut(),
            };
            // The Box is stable until DestroyWindow returns. All dispatch and
            // state changes stay on this thread, including synchronous paints.
            SetWindowLongPtrW(hwnd, GWLP_USERDATA, &*host.view as *const View as isize);
            let dark = i32::from(dark);
            DwmSetWindowAttribute(
                hwnd,
                DWMWA_USE_IMMERSIVE_DARK_MODE as u32,
                (&raw const dark).cast(),
                4,
            );
            host.button = CreateWindowExW(
                0,
                w!("BUTTON"),
                wide(button).as_ptr(),
                WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_OWNERDRAW as u32,
                0,
                0,
                0,
                0,
                hwnd,
                IDCANCEL as _,
                module,
                null(),
            );
            if host.button.is_null() || SetTimer(hwnd, TIMER, 64, None) == 0 {
                return Err(std::io::Error::last_os_error().into());
            }
            let dpi = GetDpiForWindow(hwnd);
            host.view.fonts.replace(Fonts::new(dpi));
            let mut r = RECT {
                right: scale(dpi, 436),
                bottom: scale(dpi, 142),
                ..Default::default()
            };
            AdjustWindowRectExForDpi(&mut r, STYLE, 0, 0, dpi);
            let (w, h) = (r.right - r.left, r.bottom - r.top);
            if SetWindowPos(
                hwnd,
                null_mut(),
                x - w / 2,
                y - h / 2,
                w,
                h,
                SWP_NOZORDER | SWP_NOACTIVATE,
            ) == 0
            {
                return Err(std::io::Error::last_os_error().into());
            }
            ShowWindow(hwnd, SW_SHOWNORMAL);
            UpdateWindow(hwnd);
            Ok(host)
        }
    }

    pub fn focus(&self) {
        unsafe {
            SetFocus(self.button);
        }
    }

    pub fn focused(&self) -> bool {
        unsafe { GetFocus() == self.button }
    }

    pub fn hover(&self, target: HWND, active: bool) {
        if target != self.button || self.view.hover.replace(active) == active {
            return;
        }
        unsafe {
            if active {
                TrackMouseEvent(&mut TRACKMOUSEEVENT {
                    cbSize: size_of::<TRACKMOUSEEVENT>() as u32,
                    dwFlags: TME_LEAVE,
                    hwndTrack: target,
                    dwHoverTime: 0,
                });
            }
            InvalidateRect(target, null(), 0);
        }
    }

    pub fn progress(&self, percent: Option<usize>) {
        if self.view.percent.replace(percent) != percent || percent.is_none() {
            unsafe {
                InvalidateRect(self.hwnd, null(), 0);
            }
        }
    }

    pub fn stopping(&self, message: &str) {
        self.view.status.replace(wide(message));
        unsafe {
            EnableWindow(self.button, 0);
            InvalidateRect(self.hwnd, null(), 0);
        }
    }

    pub fn fail(&self, status: &str, details: &str, button: &str) {
        self.view.status.replace(wide(status));
        self.view
            .detail
            .replace(wide(&details.replace(['\n', '\r'], " ")));
        self.view.failed.set(true);
        unsafe {
            KillTimer(self.hwnd, TIMER);
            SetWindowTextW(self.button, wide(button).as_ptr());
            InvalidateRect(self.hwnd, null(), 0);
            InvalidateRect(self.button, null(), 0);
        }
    }
}

unsafe extern "system" fn proc(hwnd: HWND, msg: u32, wp: WPARAM, lp: LPARAM) -> LRESULT {
    unsafe {
        let ptr = GetWindowLongPtrW(hwnd, GWLP_USERDATA) as *const View;
        if ptr.is_null() {
            return DefWindowProcW(hwnd, msg, wp, lp);
        }
        let view = &*ptr;
        let dpi = GetDpiForWindow(hwnd);
        let px = |n| scale(dpi, n);
        match msg {
            WM_CLOSE | WM_COMMAND if msg == WM_CLOSE || wp == IDCANCEL as usize => {
                PostMessageW(hwnd, CANCEL, 0, 0);
            }
            WM_DPICHANGED => {
                view.fonts.replace(Fonts::new(dpi));
                let r = &*(lp as *const RECT);
                SetWindowPos(
                    hwnd,
                    null_mut(),
                    r.left,
                    r.top,
                    r.right - r.left,
                    r.bottom - r.top,
                    SWP_NOACTIVATE | SWP_NOZORDER,
                );
            }
            WM_SIZE if wp != SIZE_MINIMIZED as usize => {
                let mut client = RECT::default();
                GetClientRect(hwnd, &mut client);
                MoveWindow(
                    GetDlgItem(hwnd, IDCANCEL),
                    client.right - px(112),
                    client.bottom - px(50),
                    px(90),
                    px(34),
                    1,
                );
            }
            WM_DRAWITEM if wp == IDCANCEL as usize => {
                view.button(&*(lp as *const DRAWITEMSTRUCT), dpi);
                return 1;
            }
            WM_PAINT => {
                let mut ps = PAINTSTRUCT::default();
                let dc = BeginPaint(hwnd, &mut ps);
                let mut r = RECT::default();
                GetClientRect(hwnd, &mut r);
                view.present(dc, r, dpi);
                EndPaint(hwnd, &ps);
            }
            _ => return DefWindowProcW(hwnd, msg, wp, lp),
        }
        0
    }
}

impl View {
    fn color(&self, light: u32, dark: u32) -> u32 {
        (if self.dark { dark } else { light }).swap_bytes() >> 8
    }

    fn button(&self, item: &DRAWITEMSTRUCT, dpi: u32) {
        unsafe {
            let dc = item.hDC;
            let mut buf = [0u16; 64];
            GetWindowTextW(item.hwndItem, buf.as_mut_ptr(), buf.len() as i32);
            let r = item.rcItem;
            let disabled = item.itemState & ODS_DISABLED != 0;
            let active = !disabled && (item.itemState & ODS_SELECTED != 0 || self.hover.get());
            let saved = SaveDC(dc);
            let brush = GetStockObject(DC_BRUSH);
            SetDCBrushColor(dc, self.color(0xf5f7fb, 0x202020));
            FillRect(dc, &r, brush);
            SelectObject(dc, brush);
            SelectObject(dc, GetStockObject(DC_PEN));
            SetDCPenColor(dc, self.color(0xc6d1e0, 0x505050));
            SetDCBrushColor(
                dc,
                if active {
                    self.color(0xe0ebff, 0x474747)
                } else {
                    self.color(0xffffff, 0x303030)
                },
            );
            let radius = scale(dpi, 12);
            RoundRect(dc, 0, 0, r.right, r.bottom, radius, radius);
            let ink = if disabled {
                self.color(0x72829b, 0x888888)
            } else {
                self.color(0x192439, 0xf6f6f6)
            };
            label(dc, self.fonts.borrow().body, &buf, r, ink, DT_CENTER);
            if item.itemState & ODS_FOCUS != 0 {
                let mut outline = r;
                let inset = scale(dpi, 4);
                InflateRect(&mut outline, -inset, -inset);
                DrawFocusRect(dc, &outline);
            }
            RestoreDC(dc, saved);
        }
    }

    fn present(&self, dc: HDC, r: RECT, dpi: u32) {
        // Publish the text, percentage and meter together. The system reuses
        // the backing surface for the lifetime of this thread's paint session.
        if self.buffered {
            unsafe {
                let mut back = null_mut();
                let frame = BeginBufferedPaint(dc, &r, BPBF_COMPATIBLEBITMAP, null(), &mut back);
                if frame != 0 {
                    self.paint(back, r, dpi);
                    if EndBufferedPaint(frame, 1) >= 0 {
                        return;
                    }
                }
            }
        }
        self.paint(dc, r, dpi);
    }

    fn paint(&self, dc: HDC, r: RECT, dpi: u32) {
        let px = |n| scale(dpi, n);
        let area = |top, bottom| RECT {
            left: px(22),
            right: r.right - px(22),
            top: px(top),
            bottom: px(bottom),
        };
        let fonts = self.fonts.borrow();
        let accent = self.color(0x2264d8, 0x86baff);
        let percent = self.percent.get().filter(|_| !self.failed.get());
        unsafe {
            let brush = GetStockObject(DC_BRUSH);
            SetDCBrushColor(dc, self.color(0xf5f7fb, 0x202020));
            FillRect(dc, &r, brush);
            let mut header = area(10, 39);
            if let Some(n) = percent {
                label(
                    dc,
                    fonts.heading,
                    &wide(&format!("{n}%")),
                    header,
                    accent,
                    DT_RIGHT,
                );
                header.right -= px(65);
            }
            label(
                dc,
                fonts.heading,
                &self.status.borrow(),
                header,
                self.color(0x192439, 0xf6f6f6),
                DT_LEFT,
            );
            label(
                dc,
                fonts.body,
                &self.detail.borrow(),
                area(40, 62),
                self.color(0x475974, 0xc6d1df),
                DT_LEFT,
            );
            if self.failed.get() {
                return;
            }
            let mut bar = area(73, 78);
            SetDCBrushColor(dc, self.color(0xd7dfeb, 0x414141));
            FillRect(dc, &bar, brush);
            let width = bar.right - bar.left;
            if let Some(n) = percent {
                bar.right = bar.left + width * n as i32 / 100;
            } else {
                let t = (self.start.elapsed().as_millis() % 2400) as i32;
                bar.left += (width - width / 4) * (1200 - (t - 1200).abs()) / 1200;
                bar.right = bar.left + width / 4;
            }
            SetDCBrushColor(dc, accent);
            FillRect(dc, &bar, brush);
        }
    }
}

#[derive(Default)]
struct Fonts {
    body: HFONT,
    heading: HFONT,
}

impl Fonts {
    fn new(dpi: u32) -> Self {
        unsafe {
            let size = size_of::<NONCLIENTMETRICSW>() as u32;
            let mut metrics = NONCLIENTMETRICSW {
                cbSize: size,
                ..Default::default()
            };
            SystemParametersInfoForDpi(
                SPI_GETNONCLIENTMETRICS,
                size,
                (&raw mut metrics).cast(),
                0,
                dpi,
            );
            let mut font = metrics.lfMessageFont;
            font.lfHeight = -scale(dpi, 14);
            let body = CreateFontIndirectW(&font);
            font.lfHeight = -scale(dpi, 18);
            font.lfWeight = FW_SEMIBOLD as i32;
            Self {
                body,
                heading: CreateFontIndirectW(&font),
            }
        }
    }
}

impl Drop for Fonts {
    fn drop(&mut self) {
        for font in [self.body, self.heading] {
            if !font.is_null() {
                unsafe {
                    DeleteObject(font);
                }
            }
        }
    }
}

fn label(dc: HDC, font: HFONT, text: &[u16], mut rect: RECT, color: u32, align: u32) {
    unsafe {
        let old = SelectObject(dc, font);
        SetTextColor(dc, color);
        SetBkMode(dc, TRANSPARENT as i32);
        DrawTextW(
            dc,
            text.as_ptr(),
            -1,
            &mut rect,
            align | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX | DT_END_ELLIPSIS,
        );
        SelectObject(dc, old);
    }
}
