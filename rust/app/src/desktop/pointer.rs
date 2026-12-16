use super::*;
use api::Rect;
use std::ffi::{CStr, CString};
use windows_sys::Win32::{
    Foundation::POINT,
    Graphics::Gdi::ScreenToClient,
    UI::Input::KeyboardAndMouse::{GetCapture, ReleaseCapture, SetCapture},
};
#[derive(Default)]
pub(super) struct Pointer {
    press: Option<(i32, i32, usize, Vec<PathBuf>)>,
    hot: Option<usize>,
    resizing: Option<(&'static str, i32, i32)>,
    tab: Option<(i32, i32, usize)>,
}
impl Pointer {
    pub(super) fn dragging(&self) -> bool {
        self.resizing.is_some() || self.press.is_some() || self.tab.is_some()
    }
    pub fn clear(&mut self) {
        self.press = None;
        self.hot = None;
        self.tab = None;
    }
}
impl Rect {
    pub(super) fn inside(&self, x: f32, y: f32) -> bool {
        x >= self.l && x < self.r && y >= self.t && y < self.b
    }
}
impl Window {
    pub(super) fn local_xy(&self, x: i32, y: i32) -> (f32, f32) {
        let mut pt = POINT { x, y };
        unsafe {
            ScreenToClient(self.ui.hwnd, &mut pt);
            let dpi = (self.ui.api.window_dpi_scale)(self.ui.win).max(0.5);
            (pt.x as f32 / dpi, pt.y as f32 / dpi)
        }
    }
    pub(super) fn bounds(&self, key: &CStr) -> Rect {
        unsafe { (self.ui.api.widget_get_rect)(self.ui.find(key)) }
    }
    pub(super) fn child(&self, parent: &CStr, key: &str) -> Rect {
        let Ok(id) = CString::new(key) else {
            return Rect::default();
        };
        unsafe { (self.ui.api.foldarc_child_rect)(self.ui.find(parent), id.as_ptr()) }
    }
    // Read live geometry. A repeated child must never be cached across
    // navigation or scrolling, even while a Shell menu is open.
    pub(super) fn hit(&self, group: &str, x: f32, y: f32, tight: bool) -> Option<&Value> {
        let (parent, prefix) = match group {
            "tree" if self.tree => (c"treeScroll", "nodeHit"),
            "drives" if self.is("computer") => (c"driveScroll", "driveHit"),
            "rows" if !self.is("computer") => (c"files", "hit"),
            _ => return None,
        };
        if !self.bounds(parent).inside(x, y) {
            return None;
        }
        for (i, row) in self.view[group].as_array()?.iter().enumerate() {
            let Some(id) = (if group == "rows" {
                row["id"].as_u64()
            } else {
                Some(i as u64)
            }) else {
                continue;
            };
            if group == "tree" && self.collapsed && (row["child"] == true || row["icon"] == "drive")
            {
                continue;
            }
            let rect = self.child(parent, &format!("{prefix}{id}"));
            if !rect.inside(x, y) {
                continue;
            }
            if tight && self.cfg["TiledTight"] == true && group == "rows" {
                if self.mode < 2 {
                    let w = row["name"]
                        .as_str()
                        .unwrap_or("")
                        .chars()
                        .map(|c| if c.is_ascii() { 7.6 } else { 14.0 })
                        .sum::<f32>();
                    if x - rect.l > 86.0 + w {
                        return None;
                    }
                } else if (x - (rect.r + rect.l) / 2.0).abs() > (rect.r - rect.l) * 0.41 {
                    return None;
                }
            }
            return Some(row);
        }
        None
    }
    pub(super) fn item_path(&self, row: &Value) -> PathBuf {
        if let Some(p) = row["path"].as_str().filter(|p| !p.is_empty()) {
            return p.into();
        }
        PathBuf::from(self.get("target")).join(row["name"].as_str().unwrap_or_default())
    }
    fn grip(&self, x: f32, y: f32) -> Option<(&'static str, i32)> {
        if y < 114.0 || y > self.height as f32 - 27. {
            return None;
        }
        let (left, right) = self.panel_sizes();
        if self.tree && (x - left as f32).abs() <= 3.0 {
            return Some(("TreeWidth", left));
        }
        if self.peek && (x - (self.width - right) as f32).abs() <= 3.0 {
            return Some(("SideWidth", right));
        }
        None
    }
    pub(super) fn drag_grip(&mut self, key: &str, desired: i32) -> Result<()> {
        let (left, right) = self.panel_sizes();
        let (old, min, max) = if key == "TreeWidth" {
            (
                left,
                170,
                (self.width * 2 / 5)
                    .min(self.width - if self.peek { right } else { 0 } - 282)
                    .max(170),
            )
        } else {
            (
                right,
                210,
                (self.width - if self.tree { left } else { 0 } - 282).max(210),
            )
        };
        let value = desired.clamp(min, max);
        if value != old {
            self.cfg[key] = serde_json::json!(value);
            self.layout()?;
        }
        Ok(())
    }
    pub(super) fn pointer_event(&mut self, msg: &MSG) -> Result<bool> {
        if let Some((key, start, initial)) = self.pointer.resizing {
            if msg.message == WM_MOUSEMOVE
                && msg.wParam & 1 != 0
                && unsafe { GetCapture() } == self.ui.hwnd
            {
                let x = self.local_xy(msg.pt.x, msg.pt.y).0.round() as i32;
                let delta = if key == "TreeWidth" {
                    x - start
                } else {
                    start - x
                };
                self.drag_grip(key, initial + delta)?;
                unsafe {
                    SetCursor(LoadCursorW(null_mut(), IDC_SIZEWE));
                }
                return Ok(true);
            }
            if msg.message != WM_MOUSELEAVE {
                self.pointer.resizing = None;
                unsafe {
                    if GetCapture() == self.ui.hwnd {
                        ReleaseCapture();
                    }
                }
                self.persist()?;
            }
            return Ok(true);
        }
        if self.dialog.is_some()
            || !self.panel.is_empty()
            || self.challenge.is_some()
            || self.settings
            || self.is("home")
            || self.editing
            || self.busy
            || self.expanded
        {
            return Ok(false);
        }
        let (x, y) = self.local_xy(msg.pt.x, msg.pt.y);
        if matches!(msg.message, WM_MOUSEMOVE | WM_LBUTTONDOWN)
            && self.pointer.press.is_none()
            && self.pointer.tab.is_none()
            && let Some((key, initial)) = self.grip(x, y)
        {
            unsafe {
                SetCursor(LoadCursorW(null_mut(), IDC_SIZEWE));
                if msg.message == WM_LBUTTONDOWN {
                    SetCapture(self.ui.hwnd);
                    self.pointer.resizing = Some((key, x.round() as i32, initial));
                }
            }
            return Ok(true);
        }
        match msg.message {
            WM_RBUTTONUP
                if y >= 78.0 && (!self.peek || !self.bounds(c"inspector").inside(x, y)) =>
            {
                self.context(x, y)?;
                return Ok(true);
            }
            WM_LBUTTONDOWN => {
                self.pointer.press = None;
                self.pointer.tab = self
                    .hit("tree", x, y, false)
                    .filter(|n| n["op"] == "switch")
                    .and_then(|n| n["id"].as_u64())
                    .map(|id| (msg.pt.x, msg.pt.y, id as usize));
                if (self.is("local") || self.is("archive"))
                    && msg.wParam & 12 == 0
                    && let Some(row) = self.hit("rows", x, y, false)
                {
                    let id = row["id"].as_u64().unwrap_or_default() as usize;
                    let paths = if self.is("archive") || self.is("ShelfTop") {
                        Vec::new()
                    } else if row["selected"] == true {
                        self.selected_paths()
                    } else {
                        vec![self.item_path(row)]
                    };
                    self.pointer.press = Some((msg.pt.x, msg.pt.y, id, paths));
                }
            }
            WM_MOUSEMOVE if msg.wParam & 1 != 0 => {
                if let Some((px, py, _, _)) = &self.pointer.press
                    && ((msg.pt.x - px).abs() >= unsafe { GetSystemMetrics(SM_CXDRAG) }
                        || (msg.pt.y - py).abs() >= unsafe { GetSystemMetrics(SM_CYDRAG) })
                    && let Some((_, _, id, paths)) = self.pointer.press.take()
                {
                    unsafe {
                        ReleaseCapture();
                        SendMessageW(self.ui.hwnd, WM_CANCELMODE, 0, 0);
                    }
                    if !paths.is_empty() {
                        ole::start(self.ui.hwnd, &paths, false)?;
                    } else if self.is("archive") || self.is("ShelfTop") {
                        self.command(Command {
                            id,
                            ..Command::new("exportDrag")
                        })?;
                    }
                    return Ok(true);
                }
            }
            WM_LBUTTONUP | WM_CANCELMODE => {
                self.pointer.press = None;
                if let Some((px, py, id)) = self.pointer.tab.take()
                    && msg.message == WM_LBUTTONUP
                    && ((px - msg.pt.x).abs() >= unsafe { GetSystemMetrics(SM_CXDRAG) }
                        || (py - msg.pt.y).abs() >= unsafe { GetSystemMetrics(SM_CYDRAG) })
                    && let Some(n) = self.hit("tree", x, y, false)
                    && n["op"] == "switch"
                    && n["id"] != id
                {
                    let value = n["id"].to_string();
                    unsafe {
                        ReleaseCapture();
                        SendMessageW(self.ui.hwnd, WM_CANCELMODE, 0, 0);
                    }
                    self.command(Command {
                        id,
                        value,
                        ..Command::new("reorder")
                    })?;
                    return Ok(true);
                }
            }
            WM_MOUSEMOVE | WM_MOUSELEAVE => {
                let next = if msg.message == WM_MOUSELEAVE {
                    None
                } else {
                    self.hit("rows", x, y, false)
                        .and_then(|r| r["id"].as_u64())
                        .map(|n| n as usize)
                };
                if next != self.pointer.hot {
                    let id = |n: Option<usize>| n.map_or(-1, |v| v as i64);
                    unsafe {
                        (self.ui.api.foldarc_row_hover)(
                            self.ui.find(c"files"),
                            id(self.pointer.hot),
                            id(next),
                        );
                        (self.ui.api.window_invalidate)(self.ui.win);
                    }
                    self.pointer.hot = next;
                }
            }
            _ => {}
        }
        Ok(false)
    }
    pub(super) fn accept(&mut self, p: ole::Packet) -> Result<()> {
        let (x, y) = self.local_xy(p.x, p.y);
        if self.challenge.is_some() || self.settings || self.is("home") {
            return self.dropped(p.paths);
        }
        let tree = self.tree && self.bounds(c"treeScroll").inside(x, y);
        if tree
            && let Some(node) = self.hit("tree", x, y, false)
            && node["op"] == "shelf"
        {
            let key = node["path"].as_str().unwrap_or_default().to_owned();
            if key == self.get("shelfID") && p.paths == self.selected_paths() {
                return Ok(());
            }
            return self.command(Command {
                value: key,
                paths: p.paths,
                ..Command::new("intoShelf")
            });
        }
        if self.is("ShelfTop") && !tree {
            if p.paths == self.selected_paths() {
                return Ok(());
            }
            return self.dropped(p.paths);
        }
        if tree && self.is("pinned") && self.hit("tree", x, y, false).is_none() {
            return self.command(Command {
                paths: p.paths,
                ..Command::new("treeDrop")
            });
        }
        if self.is("local") && !self.is("ShelfTop") {
            let dest = if tree {
                self.hit("tree", x, y, false)
            } else if self.is("computer") {
                self.hit("drives", x, y, false)
            } else {
                self.hit("rows", x, y, false)
                    .filter(|r| r["icon"] == "folder")
            }
            .map(|row| self.item_path(row))
            .filter(|p| p.is_absolute());
            if dest.is_none() && (tree || self.is("computer")) {
                return Ok(());
            }
            let dst = dest.unwrap_or_else(|| PathBuf::from(self.get("target")));
            if p.paths.iter().any(|s| dst.starts_with(s)) {
                return Ok(());
            }
            let op = if p.keys & 8 != 0 {
                Some(false)
            } else if p.keys & 4 != 0 {
                Some(true)
            } else {
                None
            };
            return self.transfer_files(p.paths, dst, op);
        }
        if tree {
            return self.command(Command {
                paths: p.paths,
                ..Command::new("treeDrop")
            });
        }
        self.dropped(p.paths)
    }
}
