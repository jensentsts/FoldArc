use super::*;
use api::Rect;
use std::{
    path::Path,
    sync::{
        atomic::{AtomicUsize, Ordering},
        mpsc,
    },
    time::{Duration, Instant},
};
use windows_sys::Win32::UI::HiDpi::{GetDpiForWindow, GetSystemMetricsForDpi};

fn crossed(hwnd: windows_sys::Win32::Foundation::HWND, origin: (i32, i32), pt: POINT) -> bool {
    unsafe {
        let dpi = GetDpiForWindow(hwnd).max(96);
        pt.x.abs_diff(origin.0) >= GetSystemMetricsForDpi(SM_CXDRAG, dpi).max(1) as u32
            || pt.y.abs_diff(origin.1) >= GetSystemMetricsForDpi(SM_CYDRAG, dpi).max(1) as u32
    }
}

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
    press: Option<(i32, i32, usize, Vec<PathBuf>)>,
    pick: Option<(i32, i32, Command)>,
    hot: Option<usize>,
    dwell: Option<Dwell>,
    peek: Option<FolderPeek>,
    resizing: Option<(&'static str, i32, i32)>,
    tab: Option<(i32, i32, usize)>,
}
impl Pointer {
    pub(super) fn dragging(&self) -> bool {
        self.resizing.is_some() || self.press.is_some() || self.tab.is_some() || self.pick.is_some()
    }
    pub fn clear(&mut self) {
        self.press = None;
        self.pick = None;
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
            if ScreenToClient(self.ui.hwnd, &mut pt) == 0 {
                return (f32::NEG_INFINITY, f32::NEG_INFINITY);
            }
            let dpi = (self.ui.api.window_dpi_scale)(self.ui.win);
            let dpi = if dpi.is_finite() && dpi > 0.0 {
                dpi
            } else {
                GetDpiForWindow(self.ui.hwnd).max(96) as f32 / 96.0
            };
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
    // The check glyph is visual only in the shared row template. Capture
    // modifiers at mouse-down so releasing Ctrl before the button is safe.
    fn list_pick(&self, x: f32, y: f32, flags: usize) -> Option<Command> {
        let files = self.bounds(c"files");
        if self.is("computer") || self.is("desk") || !files.inside(x, y) || x >= files.r - 12. {
            return None;
        }
        if self.mode >= 2
            && self.is("canUp")
            && self.view["page"] == 0
            && self.bounds(c"parentTile").inside(x, y)
        {
            return None;
        }
        let Some(row) = self.hit("rows", x, y, false) else {
            return (flags & 12 == 0 && (self.view["selected"] != 0 || self.is("parentPicked")))
                .then(|| Command::new("none"));
        };
        let id = row["id"].as_u64()? as usize;
        let check = if self.mode < 2 {
            x - files.l <= 37.
        } else {
            let tile = self.child(c"files", &format!("hit{id}"));
            x - tile.l <= 27. && y - tile.t <= 27.
        };
        let range = flags & 4 != 0;
        let multi = flags & 8 != 0 || (check && !range);
        (multi || range).then(|| Command {
            id,
            multi,
            range,
            ..Command::new("select")
        })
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
                .list_pick(rect.l + offset, (rect.t + rect.b) / 2., flags)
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
        if self.pointer.pick.is_some() {
            let captured = unsafe { GetCapture() } == self.ui.hwnd;
            if !captured || matches!(msg.message, WM_CANCELMODE | WM_LBUTTONUP | WM_LBUTTONDOWN) {
                let pick = self.pointer.pick.take();
                if captured {
                    unsafe {
                        ReleaseCapture();
                    }
                }
                if msg.message == WM_LBUTTONUP {
                    if captured
                        && let Some((x, y, cmd)) = pick
                        && !crossed(self.ui.hwnd, (x, y), msg.pt)
                    {
                        self.command(cmd)?;
                    }
                    return Ok(true);
                }
            } else {
                return Ok(true);
            }
        }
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
        // The error banner floats above real rows. Leave its buttons to
        // Core UI even when a checkbox or a pane divider sits behind it.
        if !self.notice.is_empty()
            && self.bounds(c"errorBanner").inside(x, y)
            && !self.pointer.dragging()
            && self.pointer.pick.is_none()
        {
            return Ok(msg.message == WM_RBUTTONUP);
        }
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
            WM_RBUTTONUP if y >= 78.0 => {
                self.context(x, y)?;
                return Ok(true);
            }
            WM_LBUTTONDOWN => {
                self.pointer.press = None;
                if let Some(cmd) = self.list_pick(x, y, msg.wParam) {
                    unsafe {
                        (self.ui.api.window_focus_widget)(self.ui.win, 0);
                        SetCapture(self.ui.hwnd);
                    }
                    self.pointer.pick = Some((msg.pt.x, msg.pt.y, cmd));
                    return Ok(true);
                }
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
                    && crossed(self.ui.hwnd, (*px, *py), msg.pt)
                    && let Some((_, _, id, paths)) = self.pointer.press.take()
                {
                    unsafe {
                        ReleaseCapture();
                        SendMessageW(self.ui.hwnd, WM_CANCELMODE, 0, 0);
                    }
                    if !paths.is_empty() {
                        self.start_drag(&paths, false)?;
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
                    && crossed(self.ui.hwnd, (px, py), msg.pt)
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
        let (x, y) = self.local_xy(px, py);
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
        let switched = self.pointer.dwell.take();
        let (x, y) = self.local_xy(p.x, p.y);
        if self.modal_open()
            || self.busy
            || self.pending.is_some()
            || !self.panel.is_empty()
            || self.expanded
        {
            return Ok(());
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
            if d.op != "manager" || self.is("workspace") || !self.is("local") || self.is("computer")
            {
                return Ok(());
            }
        }
        self.route_drop(p, preview)
    }
    fn route_drop(&mut self, p: ole::Packet, preview: Option<PathBuf>) -> Result<()> {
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
            if p.origin.as_deref() == Some(&format!("shelf:{key}")) {
                return Ok(());
            }
            return self.command(Command {
                value: key,
                paths: p.paths,
                ..Command::new("intoShelf")
            });
        }
        if tree && self.is("workspace") {
            return self.command(Command {
                paths: p.paths,
                ..Command::new("treeDrop")
            });
        }
        if p.origin.as_ref() == Some(&self.drag_origin())
            && (self.is("archive") || self.is("ShelfTop"))
        {
            return Ok(());
        }
        if self.is("local") && !self.is("ShelfTop") {
            let dest = if tree {
                self.tree_dir(x, y)
            } else if preview.is_some() && self.bounds(c"files").inside(x, y) {
                preview
            } else {
                let row = if self.is("computer") {
                    self.hit("drives", x, y, false)
                } else {
                    self.hit("rows", x, y, false)
                        .filter(|r| r["icon"] == "folder")
                };
                row.map(|r| self.item_path(r)).filter(|p| p.is_absolute())
            };
            if dest.is_none() && (tree || self.is("computer")) {
                return Ok(());
            }
            let dst = dest.unwrap_or_else(|| PathBuf::from(self.get("target")));
            if same_location(&p.paths, &dst) {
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
