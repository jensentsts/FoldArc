//! Hidden OLE smoke windows. Select by actual per-window DPI, never by
//! resolution or the synthetic scale used by the renderer stress test.
use super::{Hidden, POINTL, RawWindow, Result};
use windows_sys::Win32::{
    Foundation::RECT,
    Graphics::Gdi::{
        EnumDisplayMonitors, HDC, HMONITOR, MONITOR_DEFAULTTONEAREST, MonitorFromWindow,
    },
    UI::HiDpi::GetDpiForWindow,
};

unsafe extern "system" fn center(_: HMONITOR, _: HDC, rect: *mut RECT, context: isize) -> i32 {
    let r = unsafe { *rect };
    let points = unsafe { &mut *(context as *mut Vec<(i32, i32)>) };
    points.push((r.left.midpoint(r.right), r.top.midpoint(r.bottom)));
    1
}

pub(super) fn source(target: RawWindow) -> Result<Hidden> {
    let mut points: Vec<(i32, i32)> = Vec::new();
    let mut best = None;
    let mut score = 0;
    unsafe {
        if EnumDisplayMonitors(
            std::ptr::null_mut(),
            std::ptr::null(),
            Some(center),
            (&raw mut points) as isize,
        ) == 0
        {
            return Err(std::io::Error::last_os_error().into());
        }
        let dst = MonitorFromWindow(target, MONITOR_DEFAULTTONEAREST);
        let dpi = GetDpiForWindow(target);
        for (x, y) in points {
            let candidate = Hidden::at(x, y)?;
            let src = MonitorFromWindow(candidate.0, MONITOR_DEFAULTTONEAREST);
            let rank = if src == dst {
                1
            } else if GetDpiForWindow(candidate.0) == dpi {
                2
            } else {
                3
            };
            if rank > score {
                score = rank;
                best = Some(candidate);
            }
        }
    }
    best.map_or_else(Hidden::new, Ok)
}

pub(super) fn record(
    out: &std::path::Path,
    source: RawWindow,
    target: RawWindow,
    start: POINTL,
    end: POINTL,
    scale: f32,
    attached: bool,
) -> Result<()> {
    use std::io::Write;
    let mut file = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(out.join("ole-dpi.jsonl"))?;
    let report = unsafe {
        serde_json::json!({
            "source_dpi": GetDpiForWindow(source),
            "target_dpi": GetDpiForWindow(target),
            "renderer_dpi": (scale * 96.).round() as u32,
            "separate_monitors": MonitorFromWindow(source, MONITOR_DEFAULTTONEAREST) != MonitorFromWindow(target, MONITOR_DEFAULTTONEAREST),
            "start": [start.x,start.y], "drop": [end.x,end.y],
            "shell_image": attached
        })
    };
    writeln!(file, "{report}")?;
    Ok(())
}

// Keep the virtual cursor stationary through a DPI change. There is no
// DragOver here: the destination must refresh from its last screen POINTL.
pub(super) fn stationary(window: &mut super::Window, pt: POINTL) -> Result<()> {
    use windows_sys::Win32::UI::WindowsAndMessaging::*;
    let hwnd = window.ui.hwnd;
    let mut saved = RECT::default();
    if unsafe { GetWindowRect(hwnd, &mut saved) } == 0 {
        return Err(std::io::Error::last_os_error().into());
    }
    let small = RECT {
        right: saved.left + (saved.right - saved.left) * 5 / 6,
        bottom: saved.top + (saved.bottom - saved.top) * 5 / 6,
        ..saved
    };
    let initial = window.local_xy(pt.x, pt.y);
    for (dpi, rect) in [(120usize, small), (144, saved)] {
        unsafe {
            SendMessageW(
                hwnd,
                WM_DPICHANGED,
                dpi | (dpi << 16),
                (&raw const rect) as isize,
            );
        }
        window.wait_ready()?;
        window.ui.paint();
        let pos = window.local_xy(pt.x, pt.y);
        if (window.pointer_scale() * 96.).round() as usize != dpi
            || !window.hint_at(pos)
            || (dpi == 120 && (pos.1 - initial.1).abs() < 10.)
            || (dpi == 144 && !window.bounds(c"dropMark").inside(initial.0, initial.1))
        {
            return Err(
                format!("Stationary hover failed at {dpi} DPI, {initial:?} to {pos:?}").into(),
            );
        }
    }
    Ok(())
}

// Simulate a delayed UI dispatch after the window has moved. Never move a
// visible window, activate the window or modify the system cursor.
pub(super) fn delayed_dispatch(window: &mut super::Window) -> Result<()> {
    use windows_sys::Win32::UI::WindowsAndMessaging::*;
    let hwnd = window.ui.hwnd;
    let mut saved = RECT::default();
    if unsafe { IsWindowVisible(hwnd) != 0 || GetWindowRect(hwnd, &mut saved) == 0 } {
        return Err("Expected hidden smoke window".into());
    }
    let shift = |top| unsafe {
        SetWindowPos(
            hwnd,
            std::ptr::null_mut(),
            saved.left,
            top,
            0,
            0,
            SWP_NOSIZE | SWP_NOZORDER | SWP_NOACTIVATE,
        )
    };
    if shift(saved.top + 96) == 0 {
        return Err(std::io::Error::last_os_error().into());
    }
    let result = window.wait_ready();
    if shift(saved.top) == 0 {
        return Err(std::io::Error::last_os_error().into());
    }
    result
}
