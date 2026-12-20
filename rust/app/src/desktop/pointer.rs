use super::*;
mod drop_hint;
mod marquee;
mod roots;
use api::Rect;
use std::{
    path::Path,
    sync::{
        atomic::{AtomicUsize, Ordering},
        mpsc,
    },
    time::{Duration, Instant},
};
use windows_sys::Win32::UI::HiDpi::GetDpiForWindow;

// A drop into the source directory or onto a dragged folder is a cancellation.
// This rule applies to drag gestures only. Clipboard paste keeps its own semantics.
fn same_location(paths: &[PathBuf], dest: &Path) -> bool {
    if paths.is_empty() || !dest.is_absolute() {
        return true;
    }
    let key = |p: &Path| PathBuf::from(p.to_string_lossy().replace('/', "\\").to_lowercase());
    let dir = key(dest);
    let mut same = true;
    for p in paths {
        let src = key(p);
        if dir.starts_with(&src) {
            return true;
        }
        same &= src.parent() == Some(&dir);
    }
    same
}

struct Dwell {
    op: &'static str,
    rect: Rect,
    due: Option<Instant>,
}
impl Dwell {
    fn holds(&self, x: f32, y: f32) -> bool {
        let r = self.rect;
        Rect {
            l: r.l - 10.,
            t: r.t - 10.,
            r: r.r + 10.,
            b: r.b + 10.,
        }
        .inside(x, y)
    }
    fn advance(
        current: &mut Option<Self>,
        button: (&'static str, Rect),
        x: f32,
        y: f32,
        now: Instant,
    ) -> Option<&'static str> {
        let (op, r) = button;
        if !current.as_ref().is_some_and(|d| d.holds(x, y)) {
            *current = r.inside(x, y).then(|| Self {
                op,
                rect: r,
                due: Some(now + Duration::from_millis(320)),
            });
        }
        let d = current.as_mut()?;
        if d.due.is_some_and(|due| now >= due) {
            let before = d.rect;
            if d.op != op || (before.l, before.r, before.t, before.b) != (r.l, r.r, r.t, r.b) {
                *current = None;
                return None;
            }
            d.due = None;
            return Some(d.op);
        }
        None
    }
}

struct FolderPeek {
    path: PathBuf,
    due: Option<Instant>,
    cancel: Cancel,
    rx: Option<mpsc::Receiver<Value>>,
    shown: bool,
}
impl Drop for FolderPeek {
    fn drop(&mut self) {
        self.cancel.stop();
    }
}
impl FolderPeek {
    fn poll(&mut self) -> Option<Value> {
        // Limit outstanding lookups even when a slow share ignores cancellation.
        static ACTIVE: AtomicUsize = AtomicUsize::new(0);
        if self.due.is_some_and(|due| Instant::now() >= due)
            && (0..2).any(|n| {
                ACTIVE
                    .compare_exchange(n, n + 1, Ordering::AcqRel, Ordering::Acquire)
                    .is_ok()
            })
        {
            let path = self.path.clone();
            let cancel = self.cancel.clone();
            let (tx, rx) = mpsc::channel();
            self.rx = Some(rx);
            self.due = None;
            struct Slot;
            impl Drop for Slot {
                fn drop(&mut self) {
                    ACTIVE.fetch_sub(1, Ordering::Release);
                }
            }
            let slot = Slot;
            let _ = std::thread::Builder::new()
                .name("folder-hover".into())
                .spawn(move || {
                    let _slot = slot;
                    let mut session = Session::default();
                    if path.is_dir()
                        && session.apply(Command::open(vec![path]), &cancel).is_ok()
                        && cancel.check().is_ok()
                    {
                        let _ = tx.send(session.frame(&[]).view);
                    }
                });
        }
        let view = self.rx.as_ref()?.try_recv().ok()?;
        self.rx = None;
        Some(view)
    }
}
use std::ffi::{CStr, CString};
use windows_sys::Win32::{
    Foundation::POINT,
    Graphics::Gdi::ScreenToClient,
    UI::Input::KeyboardAndMouse::{GetCapture, ReleaseCapture, SetCapture},
};
#[derive(Default)]
pub(super) struct Pointer {
    gesture: Option<marquee::Gesture>,
    cancelled_by_escape: bool,
    hot: Option<usize>,
    dwell: Option<Dwell>,
    hint: Option<drop_hint::Hint>,
    drag_session: u64,
    peek: Option<FolderPeek>,
    hot_grip: u8,
    resizing: Option<(&'static str, i32, i32)>,
    pub(super) split_ratio: Option<i32>,
    tab: Option<roots::RootDrag>,
}
impl Pointer {
    pub(super) fn dragging(&self) -> bool {
        self.resizing.is_some() || self.gesture.is_some() || self.tab.is_some()
    }
    pub fn clear(&mut self) {
        self.gesture = None;
        self.hot = None;
        // Keep capture ownership until Window::hide_root releases it.
    }
}
impl Rect {
    pub(super) fn inside(&self, x: f32, y: f32) -> bool {
        x >= self.l && x < self.r && y >= self.t && y < self.b
    }
}
impl Window {
    // Use the coordinates that belong to the event. Window movement, capture
    // and queued messages can make the current screen cursor a different point.
    pub(super) fn pointer_xy(&self, msg: &MSG) -> (f32, f32) {
        let x = msg.lParam as i16 as i32;
        let y = (msg.lParam >> 16) as i16 as i32;
        if matches!(msg.message, WM_MOUSEWHEEL | WM_MOUSEHWHEEL) {
            return self.local_xy(x, y);
        }
        let scale = self.pointer_scale();
        (x as f32 / scale, y as f32 / scale)
    }

    pub(super) fn local_xy(&self, x: i32, y: i32) -> (f32, f32) {
        let mut pt = POINT { x, y };
        unsafe {
            if ScreenToClient(self.ui.hwnd, &mut pt) == 0 {
                return (f32::NEG_INFINITY, f32::NEG_INFINITY);
            }
        }
        let scale = self.pointer_scale();
        (pt.x as f32 / scale, pt.y as f32 / scale)
    }
    // Only OLE targets require a point inside the current client. Marquee
    // and splitter capture must continue tracking outside the window.
    fn drop_xy(&self, x: i32, y: i32) -> Option<(f32, f32)> {
        let pos = self.local_xy(x, y);
        self.checked_drop(pos)
    }
    fn checked_drop(&self, pos: (f32, f32)) -> Option<(f32, f32)> {
        let mut rc = windows_sys::Win32::Foundation::RECT::default();
        let scale = self.pointer_scale();
        (unsafe { GetClientRect(self.ui.hwnd, &mut rc) } != 0
            && pos.0 >= 0.
            && pos.1 >= 0.
            && pos.0 < rc.right as f32 / scale
            && pos.1 < rc.bottom as f32 / scale)
            .then_some(pos)
    }
    // During WM_DPICHANGED the renderer and the monitor can briefly disagree.
    // Use the scale of the currently rendered widgets for both hit testing and cards.
    pub(super) fn pointer_scale(&self) -> f32 {
        let scale = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
        if scale.is_finite() && scale > 0. {
            scale
        } else {
            unsafe { GetDpiForWindow(self.ui.hwnd).max(96) as f32 / 96.0 }
        }
    }
    pub(super) fn bounds(&self, key: &CStr) -> Rect {
        // Hidden widgets can still report their last layout bounds.
        if self.finder.pane
            && (key == c"files" || key == c"grid" || key == c"inspector" || key == c"driveScroll")
        {
            return Rect::default();
        }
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
        self.hit_box(group, x, y, tight).map(|(row, _)| row)
    }
    fn hit_box(&self, group: &str, x: f32, y: f32, tight: bool) -> Option<(&Value, Rect)> {
        let (parent, prefix) = match group {
            "tree" if self.tree => (c"treeScroll", "nodeHit"),
            "drives" if self.is("locationGrid") => (c"driveScroll", "driveHit"),
            "rows" if !self.is("locationGrid") => (c"files", "hit"),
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
                    if !self.table().name_hit(x - self.bounds(parent).l, w + 12.) {
                        return None;
                    }
                } else if (x - (rect.r + rect.l) / 2.0).abs() > (rect.r - rect.l) * 0.41 {
                    return None;
                }
            }
            return Some((row, rect));
        }
        None
    }
    pub(super) fn item_path(&self, row: &Value) -> PathBuf {
        if let Some(p) = row["path"].as_str().filter(|p| !p.is_empty()) {
            return p.into();
        }
        PathBuf::from(self.get("target")).join(row["name"].as_str().unwrap_or_default())
    }
    // Route divider gestures before column resizing. A horizontal split's
    // grab area extends into the first few pixels of the lower header.
    pub(super) fn divider_event(&mut self, msg: &MSG) -> Result<bool> {
        if self.pointer.resizing.is_some() && msg.message == WM_KEYDOWN && msg.wParam == 27 {
            return self.pointer_event(&MSG {
                message: WM_CANCELMODE,
                ..Default::default()
            });
        }
        if !matches!(
            msg.message,
            WM_LBUTTONDBLCLK | WM_LBUTTONDOWN | WM_MOUSEMOVE | WM_LBUTTONUP | WM_CANCELMODE
        ) {
            return Ok(false);
        }
        if self.pointer.resizing.is_some() {
            return self.pointer_event(msg);
        }
        if self.columns.dragging()
            || self.pointer.dragging()
            || !self.split_visible()
            || !matches!(msg.message, WM_LBUTTONDBLCLK | WM_LBUTTONDOWN)
        {
            return Ok(false);
        }
        let (x, y) = self.pointer_xy(msg);
        if matches!(self.grip(x, y), Some(("splitX" | "splitY", _))) {
            return self.pointer_event(msg);
        }
        Ok(false)
    }
    fn grip(&self, x: f32, y: f32) -> Option<(&'static str, i32)> {
        let (left, right) = self.panel_sizes();
        for (shown, id, key, width) in [
            (self.tree, c"treeGrip", "TreeWidth", left),
            (
                self.peek && !self.finder.pane,
                c"previewGrip",
                "SideWidth",
                right,
            ),
        ] {
            if !shown {
                continue;
            }
            let r = self.bounds(id);
            if r.r > r.l && x >= r.l - 4. && x <= r.r + 4. && y >= r.t && y < r.b {
                return Some((key, width));
            }
        }
        if self.split_visible() {
            let (id, stacked) = match self.view["panes"]["PeerSide"].as_str()? {
                "Left" => (c"splitLeft", false),
                "Right" => (c"splitRight", false),
                "Top" => (c"splitTop", true),
                "Bottom" => (c"splitBottom", true),
                _ => return None,
            };
            let r = self.bounds(id);
            let area = self.bounds(c"paneArea");
            if stacked && r.b > r.t && y >= r.t - 4. && y <= r.b + 4. && x >= r.l && x < r.r {
                return Some(("splitY", (r.t - area.t).round() as i32));
            }
            if !stacked && r.r > r.l && x >= r.l - 4. && x <= r.r + 4. && y >= r.t && y < r.b {
                return Some(("splitX", (r.l - area.l).round() as i32));
            }
        }
        None
    }
    pub(super) fn show_grip(&mut self, key: Option<&str>) -> Result<()> {
        let hot = match key {
            Some("TreeWidth") => 1,
            Some("SideWidth") => 2,
            Some("splitX" | "splitY") => 3,
            _ => 0,
        };
        if hot != self.pointer.hot_grip {
            self.pointer.hot_grip = hot;
            self.ui.set(c"gripHot", &hot)?;
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
            }
        }
        Ok(())
    }
    pub(super) fn commit_split(&mut self, ratio: i32) -> Result<()> {
        let id = self.view["panes"]["PeerID"].as_u64().unwrap_or(0) as usize;
        if id != 0 && self.split_visible() && self.view["panes"]["Ratio"] != ratio {
            self.command(Command {
                id,
                value: ratio.to_string(),
                ..Command::new("paneResize")
            })?;
        }
        Ok(())
    }
    pub(super) fn drag_grip(&mut self, key: &str, desired: i32) -> Result<()> {
        if matches!(key, "splitX" | "splitY") {
            let (span, min) = self.split_range();
            let ratio = (desired.clamp(min, span - min) * 1000 + span / 2) / span;
            if self.pointer.split_ratio != Some(ratio) {
                self.pointer.split_ratio = Some(ratio);
                self.layout()?;
                unsafe {
                    (self.ui.api.window_invalidate)(self.ui.win);
                }
            }
            return Ok(());
        }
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
            if key == "SideWidth" {
                self.fit_after_layout();
            }
        }
        Ok(())
    }
    pub(super) fn verify_file_selection(&mut self) -> Result<()> {
        use windows_sys::Win32::UI::Input::KeyboardAndMouse::{VK_DOWN, VK_END, VK_HOME};
        // Exercise live row geometry without moving or capturing the system pointer.
        self.command(Command::new("none"))?;
        self.wait_ready()?;
        for (index, offset, flags, count) in [
            (0usize, 18., 0, 1),
            (2, 18., 0, 2),
            (2, 60., 8, 1),
            (1, 60., 12, 3),
            (1, 60., 4, 2),
        ] {
            let id = &self.view["rows"][index]["id"];
            let rect = self.child(c"files", &format!("hit{id}"));
            let cmd = self
                .list_gesture(rect.l + offset, (rect.t + rect.b) / 2., flags, false)
                .and_then(|g| g.click)
                .ok_or("文件选择命中失败")?;
            self.command(cmd)?;
            self.wait_ready()?;
            if self.view["selected"] != count {
                return Err(
                    format!("列表勾选失败 {index} {flags} {:?}", self.view["selected"]).into(),
                );
            }
        }
        self.click(c"parent", false)?;
        if !self.is("parentPicked") || self.view["selected"] != 0 {
            return Err("上级目录未接管列表焦点".into());
        }
        for (key, index) in [(VK_END, 2usize), (VK_HOME, 0), (VK_DOWN, 1)] {
            let msg = MSG {
                message: WM_KEYDOWN,
                wParam: key as usize,
                ..Default::default()
            };
            if !self.route_navigation(&msg)? {
                return Err("列表未处理导航键".into());
            }
            self.wait_ready()?;
            if self.is("parentPicked") || self.view["rows"][index]["selected"] != true {
                return Err("键盘导航未移动列表焦点".into());
            }
        }
        self.command(Command::new("esc"))?;
        self.wait_ready()?;
        if self.view["selected"] != 0 {
            return Err("Esc 未清除列表选择".into());
        }
        Ok(())
    }

    pub(super) fn pointer_event(&mut self, msg: &MSG) -> Result<bool> {
        if self.pointer.gesture.is_some() {
            return self.track_marquee(msg);
        }
        if let Some((key, start, initial)) = self.pointer.resizing {
            if msg.message == WM_MOUSEMOVE
                && msg.wParam & 1 != 0
                && unsafe { GetCapture() } == self.ui.hwnd
            {
                let (x, y) = self.pointer_xy(msg);
                let x = if key == "splitY" { y } else { x }.round() as i32;
                let delta = if key != "SideWidth" {
                    x - start
                } else {
                    start - x
                };
                self.drag_grip(key, initial + delta)?;
                unsafe {
                    SetCursor(LoadCursorW(
                        null_mut(),
                        if key == "splitY" {
                            IDC_SIZENS
                        } else {
                            IDC_SIZEWE
                        },
                    ));
                }
                return Ok(true);
            }
            if msg.message != WM_MOUSELEAVE {
                self.pointer.resizing = None;
                let (x, y) = self.pointer_xy(msg);
                self.show_grip(self.grip(x, y).map(|g| g.0))?;
                unsafe {
                    if GetCapture() == self.ui.hwnd {
                        ReleaseCapture();
                    }
                }
                if matches!(key, "splitX" | "splitY") {
                    if let Some(ratio) = self.pointer.split_ratio.take() {
                        if msg.message == WM_LBUTTONUP {
                            self.commit_split(ratio)?
                        } else {
                            self.layout()?
                        }
                    }
                } else {
                    self.persist()?
                }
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
            self.show_grip(None)?;
            return Ok(false);
        }
        let (x, y) = self.pointer_xy(msg);
        // The error banner floats above real rows. Leave its buttons to
        // Core UI even when a checkbox or a pane divider sits behind it.
        if !self.notice.is_empty()
            && self.bounds(c"errorBanner").inside(x, y)
            && !self.pointer.dragging()
        {
            return Ok(msg.message == WM_RBUTTONUP);
        }
        let grip = if matches!(
            msg.message,
            WM_MOUSEMOVE | WM_LBUTTONDOWN | WM_LBUTTONDBLCLK | WM_LBUTTONUP
        ) && self.pointer.tab.is_none()
        {
            self.grip(x, y)
        } else {
            None
        };
        self.show_grip(grip.map(|g| g.0))?;
        if let Some((key, initial)) = grip
            && msg.message != WM_LBUTTONUP
        {
            if msg.message == WM_LBUTTONDBLCLK && matches!(key, "splitX" | "splitY") {
                self.commit_split(500)?;
                return Ok(true);
            }
            unsafe {
                SetCursor(LoadCursorW(
                    null_mut(),
                    if key == "splitY" {
                        IDC_SIZENS
                    } else {
                        IDC_SIZEWE
                    },
                ));
                if msg.message == WM_LBUTTONDOWN {
                    SetCapture(self.ui.hwnd);
                    if GetCapture() == self.ui.hwnd {
                        self.pointer.resizing = Some((
                            key,
                            if key == "splitY" { y } else { x }.round() as i32,
                            initial,
                        ));
                    }
                }
            }
            return Ok(true);
        }
        match msg.message {
            WM_RBUTTONUP
                if y >= 78.0
                    || self.tab_strip_visible() && self.bounds(c"tabViewport").inside(x, y) =>
            {
                self.context(x, y)?;
                return Ok(true);
            }
            WM_LBUTTONDOWN | WM_LBUTTONDBLCLK => {
                if let Some(g) =
                    self.list_gesture(x, y, msg.wParam, msg.message == WM_LBUTTONDBLCLK)
                {
                    self.capture_list(g);
                    return Ok(true);
                }
                return Ok(self.begin_root(x, y));
            }
            WM_MOUSEMOVE if msg.wParam & 1 != 0 => {}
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
    pub(super) fn drag_origin(&self) -> String {
        if self.is("ShelfTop") {
            return format!("shelf:{}", self.get("shelfID"));
        }
        format!("{}:{}", self.view["tab"], self.get("address"))
    }
    pub(super) fn start_drag(&mut self, paths: &[PathBuf], read_only: bool) -> Result<()> {
        ole::start(self, paths, read_only)
    }
    fn switch_target(&self) -> (&'static str, Rect) {
        let op = if self.is("workspace") {
            "manager"
        } else {
            "bench"
        };
        let rect = self
            .nav
            .iter()
            .zip(events::BUTTONS)
            .find(|(_, (cmd, _, _))| *cmd == op)
            .map(|(h, _)| unsafe { (self.ui.api.widget_get_rect)(*h) })
            .unwrap_or_default();
        (op, rect)
    }
    fn tree_dir(&self, x: f32, y: f32) -> Option<PathBuf> {
        if self.is("workspace") {
            return None;
        }
        self.hit("tree", x, y, false)
            .filter(|row| row["op"] == "address")
            .and_then(|row| row["path"].as_str())
            .map(PathBuf::from)
            .filter(|p| p.is_absolute())
    }
    fn clear_peek(&mut self) -> Result<()> {
        if self.pointer.peek.take().is_some_and(|p| p.shown) {
            self.ui.set(c"v", &self.view)?;
            self.ui.paint();
        }
        Ok(())
    }
    pub(super) fn drag_tick(&mut self) -> Result<()> {
        if ole::hover(self.ui.hwnd).is_some() || ole::queued(self.ui.hwnd) {
            // Core UI already changed scale. Commit its pending layout before
            // resolving the live row, including inside the Shell modal loop.
            if let Some((w, h)) = events::take_resize() {
                self.resize(w, h)?;
            }
        }
        if ole::hover(self.ui.hwnd).is_some() && self.pointer.drag_session != ole::session() {
            self.pointer.drag_session = ole::session();
            self.pointer.dwell = None;
            self.clear_peek()?;
        }
        self.drag_navigation()?;
        self.update_drop_hint()
    }
    fn drag_navigation(&mut self) -> Result<()> {
        // Capture loss can be sent directly to WndProc between queued
        // mouse messages, including when a monitor disappears.
        if self.pointer.resizing.is_some() && unsafe { GetCapture() } != self.ui.hwnd {
            self.pointer.resizing = None;
            self.show_grip(None)?;
            if self.pointer.split_ratio.take().is_some() {
                self.layout()?
            } else {
                self.persist()?
            }
        }
        self.root_tick();
        self.marquee_tick()?;
        let point = ole::hover(self.ui.hwnd);
        if point.is_none() && ole::queued(self.ui.hwnd) {
            return Ok(());
        }
        let Some((px, py)) =
            point.filter(|_| !self.modal_open() && !self.settings && !self.expanded && !self.busy)
        else {
            self.pointer.dwell = None;
            return self.clear_peek();
        };
        let Some((x, y)) = self.drop_xy(px, py) else {
            self.pointer.dwell = None;
            return self.clear_peek();
        };
        let target = self.switch_target();
        if let Some(op) = Dwell::advance(&mut self.pointer.dwell, target, x, y, Instant::now()) {
            self.clear_peek()?;
            if self.pending.is_none() {
                self.command(Command::new(op))?;
            }
            return Ok(());
        }
        if self.pointer.dwell.is_some()
            || self.pending.is_some()
            || self.is("home")
            || self.is("workspace")
        {
            return self.clear_peek();
        }
        let folder = self
            .tree_dir(x, y)
            .filter(|path| path != Path::new(self.get("target")));
        if self.pointer.peek.as_ref().is_some_and(|p| p.shown) && self.bounds(c"files").inside(x, y)
        {
            return Ok(());
        }
        if self.pointer.peek.as_ref().map(|p| &p.path) != folder.as_ref() {
            self.clear_peek()?;
            self.pointer.peek = folder.map(|path| FolderPeek {
                path,
                due: Some(Instant::now() + Duration::from_millis(350)),
                cancel: Cancel::default(),
                rx: None,
                shown: false,
            });
        }
        if let Some(peek) = &mut self.pointer.peek
            && let Some(mut view) = peek.poll()
        {
            view["tree"] = self.view["tree"].clone();
            view["previewTitle"] = serde_json::json!(peek.path);
            view["previewInfo"] = serde_json::json!("目标文件夹");
            self.ui.set(c"v", &view)?;
            peek.shown = true;
            self.ui.paint();
        }
        Ok(())
    }
    pub(super) fn accept(&mut self, p: ole::Packet) -> Result<()> {
        let preview = self
            .pointer
            .peek
            .as_ref()
            .filter(|p| p.shown)
            .map(|p| p.path.clone());
        self.clear_peek()?;
        let same_drag = self.pointer.drag_session == p.session;
        let preview = preview.filter(|_| same_drag);
        let switched = self.pointer.dwell.take().filter(|_| same_drag);
        let Some((px, py, dpi)) = p.client else {
            return Ok(());
        };
        let current = unsafe { GetDpiForWindow(self.ui.hwnd) };
        let scale = if dpi != 0 && current != dpi {
            dpi as f32 / 96.
        } else {
            self.pointer_scale()
        };
        let Some((x, y)) = self.checked_drop((px as f32 / scale, py as f32 / scale)) else {
            return Ok(());
        };
        if self.modal_open()
            || self.busy
            || self.pending.is_some()
            || !self.panel.is_empty()
            || self.expanded
        {
            return Ok(());
        }
        if self.tab_drop_area(x, y).is_some() {
            return self.route_drop(p, (x, y), None);
        }
        if y < 36.0 || switched.as_ref().is_some_and(|d| d.holds(x, y)) {
            let Some(d) = switched else {
                return Ok(());
            };
            if d.due.is_some() || !d.rect.inside(x, y) || !self.switch_target().1.inside(x, y) {
                return Ok(());
            }
            if d.op == "bench" && self.is("workspace") {
                return self.command(Command {
                    paths: p.paths,
                    ..Command::new("treeDrop")
                });
            }
            if d.op != "manager"
                || self.is("workspace")
                || !self.is("local")
                || self.is("locationGrid")
            {
                return Ok(());
            }
        }
        self.route_drop(p, (x, y), preview)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn caption_dwell_holds_through_navigation_and_dpi_edge_jitter() {
        let r = Rect {
            l: 300.,
            t: 0.,
            r: 346.,
            b: 36.,
        };
        let now = Instant::now();
        let mut state = None;
        let mut sample = |time, x, op| {
            Dwell::advance(
                &mut state,
                (op, r),
                x,
                19.,
                now + Duration::from_millis(time),
            )
        };
        assert_eq!(sample(0, 320., "bench"), None);
        assert_eq!(sample(319, 348., "bench"), None);
        assert_eq!(sample(320, 341., "bench"), Some("bench"));
        assert_eq!(sample(900, 345., "manager"), None);
        assert_eq!(sample(980, 359., "manager"), None);
        assert_eq!(sample(1040, 320., "manager"), None);
        assert_eq!(sample(1361, 320., "manager"), Some("manager"));
    }
    #[test]
    fn suppress_in_place_and_recursive_drops() {
        let sources = [
            PathBuf::from(r"D:\data\dir"),
            PathBuf::from(r"D:\data\file.zip"),
        ];
        for path in [
            r"D:\data",
            r"d:\DATA\",
            r"D:\data\file.zip",
            r"D:\data\dir\sub",
        ] {
            assert!(same_location(&sources, Path::new(path)), "{path}");
        }
        for path in [r"D:\data\dir2", r"C:\data", r"\\server\share\output"] {
            assert!(!same_location(&sources, Path::new(path)), "{path}");
        }
    }
}
