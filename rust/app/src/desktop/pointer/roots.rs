use super::*;
use serde_json::json;

const ROOT_TIMER: usize = 0xfa4a;

pub(super) struct RootDrag {
    origin: (f32, f32),
    cursor: Option<(f32, f32)>,
    id: usize,
    focused: bool,
    name: String,
    saved: Option<PathBuf>,
}

// Session::reorder inserts at the destination's original index. Removing a
// source above the insertion gap shifts the gap up one place.
fn destination(ids: &[usize], source: usize, gap: usize) -> Option<usize> {
    let from = ids.iter().position(|id| *id == source)?;
    let to = gap - usize::from(from < gap);
    ids.get(to).copied().filter(|id| *id != source)
}

impl Window {
    pub(super) fn begin_root(&mut self, x: f32, y: f32) -> bool {
        let clip = self.bounds(c"treeScroll");
        if !self.tree
            || !self.is("workspace")
            || !clip.inside(x, y)
            || x >= clip.r - 12.
            || self.pending.is_some()
        {
            return false;
        }
        let Some(rows) = self.view["tree"].as_array() else {
            return false;
        };
        let Some(row) = rows.iter().enumerate().find_map(|(i, n)| {
            (n["tab"] == true
                && self
                    .child(c"treeScroll", &format!("nameHit{i}"))
                    .inside(x, y))
            .then_some(n)
        }) else {
            return false;
        };
        let Some(id) = row["id"].as_u64() else {
            return false;
        };
        let saved = row["path"]
            .as_str()
            .map(PathBuf::from)
            .filter(|p| p.is_absolute() && row["icon"] == "zip" && row["dirty"] != true);
        let drag = RootDrag {
            origin: (x, y),
            cursor: None,
            id: id as usize,
            focused: row["focused"] == true,
            name: row["name"].as_str().unwrap_or_default().into(),
            saved,
        };
        if self.live {
            unsafe {
                (self.ui.api.window_focus_widget)(self.ui.win, 0);
                SetCapture(self.ui.hwnd);
                if GetCapture() != self.ui.hwnd {
                    return false;
                }
                SetTimer(self.ui.hwnd, ROOT_TIMER, 16, None);
            }
        }
        self.pointer.tab = Some(drag);
        true
    }

    pub(in crate::desktop) fn hide_root(&mut self) {
        let Some(drag) = self.pointer.tab.take() else {
            return;
        };
        unsafe {
            if self.live {
                KillTimer(self.ui.hwnd, ROOT_TIMER);
                if GetCapture() == self.ui.hwnd {
                    ReleaseCapture();
                }
            }
            if drag.cursor.is_some() {
                let _ = self.ui.set(
                    c"rootDrop",
                    &json!({"x":0,"y":0,"w":0,"h":0,"gx":0,"gy":0,"name":""}),
                );
                (self.ui.api.window_invalidate)(self.ui.win);
            }
        }
    }

    pub(super) fn root_tick(&mut self) {
        if self.pointer.tab.is_some()
            && (!self.tree
                || !self.is("workspace")
                || self.settings
                || self.busy
                || self.expanded
                || self.modal_open()
                || !self.panel.is_empty()
                || self.pending.is_some()
                || self.live
                    && unsafe {
                        GetCapture() != self.ui.hwnd || GetForegroundWindow() != self.ui.hwnd
                    })
        {
            self.hide_root();
        }
    }

    fn root_target(&self, drag: &RootDrag, x: f32, y: f32) -> (Rect, Option<Command>) {
        let clip = self.bounds(c"treeScroll");
        let grid = self.bounds(c"grid");
        let rows = self.view["tree"]
            .as_array()
            .map(Vec::as_slice)
            .unwrap_or_default();
        let tree = self.bounds(c"directory").inside(x, y);
        let mut ids = Vec::new();
        let mut gap = None;
        let mut line = 0.;
        for (i, row) in rows.iter().enumerate() {
            if self.collapsed && row["child"] == true {
                continue;
            }
            if row["op"] == "shelf" {
                if let Some(path) = &drag.saved
                    && (row["icon"] == "station" || row["path"] == "clipboard")
                {
                    let r = self.child(c"treeScroll", &format!("nodeHit{i}"));
                    let key = row["path"].as_str().unwrap_or_default();
                    let on_row = clip.inside(x, y) && y >= r.t + 6. && y < r.b - 6.;
                    if on_row
                        || self.is("ShelfTop") && self.get("shelfID") == key && grid.inside(x, y)
                    {
                        let area = if on_row {
                            Rect {
                                t: r.t.max(clip.t),
                                b: r.b.min(clip.b),
                                ..r
                            }
                        } else {
                            grid
                        };
                        return (
                            area,
                            Some(Command {
                                paths: vec![path.clone()],
                                value: key.into(),
                                ..Command::new("intoShelf")
                            }),
                        );
                    }
                }
                continue;
            }
            if !tree {
                continue;
            }
            if row["tab"] == true
                && let Some(id) = row["id"].as_u64()
            {
                let r = self.child(c"treeScroll", &format!("nodeHit{i}"));
                if gap.is_none() && y < (r.t + r.b) * 0.5 {
                    gap = Some(ids.len());
                    line = r.t - 1.;
                }
                ids.push(id as usize);
            }
        }
        if ids.is_empty() || clip.b <= clip.t + 4. {
            return Default::default();
        }
        if gap.is_none() {
            // The last root includes its whole expanded subtree.
            if let Some(i) = rows
                .iter()
                .rposition(|r| !self.collapsed || r["child"] != true)
            {
                line = self.child(c"treeScroll", &format!("nodeHit{i}")).b + 1.;
            }
        }
        let to = destination(&ids, drag.id, gap.unwrap_or(ids.len()));
        line = line.clamp(clip.t + 2., clip.b - 2.);
        let marker = Rect {
            l: clip.l + 4.,
            r: clip.r - 8.,
            t: line - 1.5,
            b: line + 1.5,
        };
        (
            marker,
            to.map(|id| Command {
                id: drag.id,
                value: id.to_string(),
                ..Command::new("reorder")
            }),
        )
    }

    fn paint_root(&self, drag: &RootDrag, x: f32, y: f32) -> Result<()> {
        let (r, _) = self.root_target(drag, x, y);
        let gx = (x + 14.).min(self.width as f32 - 180.).max(0.);
        let gy = (y + 14.).min(self.height as f32 - 34.).max(0.);
        self.ui.set(
            c"rootDrop",
            &json!({"x":r.l,"y":r.t,"w":r.r-r.l,"h":r.b-r.t,"gx":gx,"gy":gy,"name":drag.name}),
        )?;
        unsafe {
            (self.ui.api.window_invalidate)(self.ui.win);
        }
        Ok(())
    }

    fn scroll_roots(&self) -> Result<()> {
        let Some(drag) = &self.pointer.tab else {
            return Ok(());
        };
        let Some((x, y)) = drag.cursor else {
            return Ok(());
        };
        let clip = self.bounds(c"treeScroll");
        if x < clip.l || x >= clip.r {
            return Ok(());
        }
        let delta = if y < clip.t + 14. {
            -10.
        } else if y > clip.b - 14. {
            10.
        } else {
            return Ok(());
        };
        let top = self.child(c"treeScroll", "nodeHit0").t;
        unsafe {
            (self.ui.api.debug_scroll_set)(
                self.ui.find(c"treeScroll"),
                (clip.t + 7. - top + delta).max(0.),
            );
        }
        self.ui.paint();
        if self.child(c"treeScroll", "nodeHit0").t == top {
            return Ok(());
        }
        self.paint_root(drag, x, y)
    }

    pub(in crate::desktop) fn root_event(&mut self, msg: &MSG) -> Result<bool> {
        self.root_tick();
        if msg.message == WM_TIMER && msg.wParam == ROOT_TIMER {
            self.scroll_roots()?;
            return Ok(true);
        }
        let Some(drag) = self.pointer.tab.as_ref() else {
            return Ok(false);
        };
        match msg.message {
            WM_KEYDOWN if msg.wParam == 27 => {
                self.pointer.cancelled_by_escape = true;
                self.hide_root();
            }
            WM_CANCELMODE | WM_CAPTURECHANGED | WM_KILLFOCUS | WM_SYSKEYDOWN | WM_DPICHANGED => {
                self.hide_root();
                return Ok(false);
            }
            WM_RBUTTONDOWN | WM_LBUTTONDOWN => self.hide_root(),
            WM_KEYDOWN | WM_MOUSEWHEEL => {}
            WM_MOUSEMOVE if msg.wParam & 1 == 0 => self.hide_root(),
            WM_MOUSEMOVE | WM_LBUTTONUP => {
                // Both hit testing and the four-DIP threshold use the same
                // conversion as the renderer, including fractional scaling.
                let (x, y) = self.pointer_xy(msg);
                let moving = drag.cursor.is_some()
                    || (drag.origin.0 - x).abs() >= 4.
                    || (drag.origin.1 - y).abs() >= 4.;
                if msg.message == WM_LBUTTONUP {
                    let g = drag;
                    let cmd = if moving {
                        self.root_target(g, x, y).1
                    } else {
                        Some(Command {
                            id: g.id,
                            ..Command::new(if g.focused { "rootDir" } else { "switch" })
                        })
                    };
                    self.hide_root();
                    if let Some(cmd) = cmd {
                        if cmd.op == "intoShelf" && !cmd.paths[0].is_file() {
                            return Err("请先保存压缩包".into());
                        }
                        self.command(cmd)?;
                    }
                } else if moving {
                    let result = self.paint_root(drag, x, y);
                    if let Some(g) = self.pointer.tab.as_mut() {
                        g.cursor = Some((x, y));
                    }
                    if let Err(e) = result {
                        self.hide_root();
                        return Err(e);
                    }
                }
            }
            _ => return Ok(false),
        }
        Ok(true)
    }
}

impl Window {
    // Send synthetic client messages to the hidden verification window. No
    // global cursor motion, capture or interaction with other applications.
    pub(in crate::desktop) fn verify_roots(&mut self, out: &Path) -> Result<()> {
        use windows_sys::Win32::Graphics::Gdi::ClientToScreen;
        let mut ids = Vec::new();
        for name in ["收件箱", "项目归档"] {
            let path = out.join(name);
            std::fs::create_dir(&path)?;
            if !ids.is_empty() {
                for i in 0..36 {
                    std::fs::create_dir(path.join(format!("项目 {i:02}")))?;
                }
            }
            self.command(Command {
                paths: vec![path],
                ..Command::new("pin")
            })?;
            self.wait_ready()?;
            ids.push(self.view["tab"].as_u64().ok_or("固定根节点失败")? as usize);
        }
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"treeScroll"), 0.);
        }
        self.ui.paint();
        let rect = |w: &Window, id: usize| -> Result<Rect> {
            let i = w.view["tree"]
                .as_array()
                .and_then(|rows| rows.iter().position(|r| r["tab"] == true && r["id"] == id))
                .ok_or("根节点缺失")?;
            Ok(w.child(c"treeScroll", &format!("nameHit{i}")))
        };
        let send = |w: &mut Window, message, x: f32, y: f32| -> Result<()> {
            let dpi = unsafe { (w.ui.api.window_dpi_scale)(w.ui.win) };
            let mut pt = POINT {
                x: (x * dpi).round() as i32,
                y: (y * dpi).round() as i32,
            };
            let xy = (pt.x as isize & 0xffff) | ((pt.y as isize & 0xffff) << 16);
            if unsafe { ClientToScreen(w.ui.hwnd, &mut pt) } == 0 {
                return Err(std::io::Error::last_os_error().into());
            }
            let msg = MSG {
                message,
                pt,
                lParam: xy,
                hwnd: w.ui.hwnd,
                wParam: usize::from(message != WM_LBUTTONUP),
                ..Default::default()
            };
            if !w.root_event(&msg)? && !w.pointer_event(&msg)? {
                return Err(format!("根节点未响应 {message} {x} {y}").into());
            }
            Ok(())
        };
        let clip = self.bounds(c"treeScroll");
        // At roomier densities the accumulated QA tabs no longer fit on a
        // single screen. Scroll the source into view before sending input.
        let reveal = |w: &Window, id: usize| -> Result<Rect> {
            let r = rect(w, id)?;
            if r.t < clip.t || r.b > clip.b {
                let offset = clip.t + 7. - w.child(c"treeScroll", "nodeHit0").t;
                let center = (r.t + r.b - clip.t - clip.b) * 0.5;
                unsafe {
                    (w.ui.api.debug_scroll_set)(
                        w.ui.find(c"treeScroll"),
                        (offset + center).max(0.),
                    );
                }
                w.ui.paint();
            }
            rect(w, id)
        };
        let second = reveal(self, ids[1])?;
        let first = rect(self, ids[0])?;
        let x = first.l + 20.;
        send(self, WM_LBUTTONDOWN, x, second.t + 10.)?;
        send(self, WM_MOUSEMOVE, x, clip.b - 3.)?;
        self.scroll_roots()?;
        if rect(self, ids[1])?.t >= second.t - 1. {
            return Err("根节点下滚失败".into());
        }
        send(self, WM_MOUSEMOVE, x, clip.t + 3.)?;
        self.scroll_roots()?;
        if (rect(self, ids[1])?.t - second.t).abs() > 1. {
            return Err("根节点上滚失败".into());
        }
        self.root_event(&MSG {
            message: WM_KEYDOWN,
            wParam: 27,
            ..Default::default()
        })?;
        if self.pointer.dragging() {
            return Err("根节点取消失败".into());
        }
        let tabs = self.view["openTabs"].clone();
        let tree = self.view["tree"].as_array().ok_or("目录树缺失")?;
        let archive = tree
            .iter()
            .find(|r| r["tab"] == true && r["name"] == "virtual.zip")
            .and_then(|r| r["id"].as_u64())
            .ok_or("归档测试根缺失")? as usize;
        let station = tree
            .iter()
            .position(|r| r["op"] == "shelf" && r["path"] == "station")
            .ok_or("中转站缺失")?;
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"treeScroll"), 0.);
        }
        self.ui.paint();
        let source = reveal(self, archive)?;
        let shelf = self.child(c"treeScroll", &format!("nodeHit{station}"));
        send(self, WM_LBUTTONDOWN, x, source.t + 10.)?;
        send(self, WM_MOUSEMOVE, x + 2., source.t + 10.)?;
        if self.pointer.tab.as_ref().is_none_or(|g| g.cursor.is_some()) {
            return Err("轻微位移误触拖动".into());
        }
        send(self, WM_MOUSEMOVE, x + 12., source.t + 10.)?;
        send(self, WM_LBUTTONUP, x + 12., source.t + 10.)?;
        if self.pending.is_some() || self.view["openTabs"] != tabs {
            return Err("原位放下不应切换或移动根节点".into());
        }
        send(self, WM_LBUTTONDOWN, x, source.t + 10.)?;
        send(self, WM_MOUSEMOVE, x, shelf.t + 3.)?;
        self.ui.paint();
        let line = self.bounds(c"rootMarker");
        if (line.b - line.t - 3.).abs() > 1. {
            return Err("中转站边缘未保留插入线".into());
        }
        send(self, WM_MOUSEMOVE, x, shelf.t + 15.)?;
        self.shot(out, "root-station")?;
        let area = self.bounds(c"rootMarker");
        if (area.t - shelf.t).abs() > 1. || (area.b - shelf.b).abs() > 1. {
            return Err(format!("中转站高亮错误 {area:?} {shelf:?}").into());
        }
        self.root_event(&MSG {
            message: WM_KILLFOCUS,
            ..Default::default()
        })?;
        self.ui.paint();
        if self.pointer.dragging()
            || unsafe { (self.ui.api.debug_widget_is_visible)(self.ui.find(c"rootMarker")) } != 0
        {
            return Err("失焦未清除根节点拖动".into());
        }
        send(self, WM_LBUTTONDOWN, x, source.t + 10.)?;
        send(self, WM_MOUSEMOVE, x, shelf.t + 15.)?;
        send(self, WM_LBUTTONUP, x, shelf.t + 15.)?;
        self.wait_ready()?;
        if self.view["openTabs"] != tabs {
            return Err("发送压缩包改变了根顺序".into());
        }
        let second = reveal(self, ids[1])?;
        let first = rect(self, ids[0])?;
        send(self, WM_LBUTTONDOWN, x, second.t + 10.)?;
        send(self, WM_MOUSEMOVE, x, first.t + 4.)?;
        self.shot(out, "root-insert")?;
        let r = self.bounds(c"rootMarker");
        if (r.t - first.t).abs() > 5. || (r.b - r.t - 3.).abs() > 1. {
            return Err(format!("根节点插入位置错误 {r:?} {first:?}").into());
        }
        send(self, WM_LBUTTONUP, x, first.t + 4.)?;
        self.wait_ready()?;
        if rect(self, ids[1])?.t >= rect(self, ids[0])?.t || self.view["tab"] != ids[1] {
            return Err("根节点换序失败".into());
        }
        // Switch to the collapsed root to expose the adjacent row again.
        self.command(Command {
            id: ids[0],
            ..Command::new("switch")
        })?;
        self.wait_ready()?;
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"treeScroll"), 0.);
        }
        self.ui.paint();
        let target = reveal(self, ids[0])?;
        let source = rect(self, ids[1])?;
        send(self, WM_LBUTTONDOWN, x, source.t + 10.)?;
        send(self, WM_MOUSEMOVE, x, target.b - 4.)?;
        send(self, WM_LBUTTONUP, x, target.b - 4.)?;
        self.wait_ready()?;
        if self.view["openTabs"] != tabs || self.view["tab"] != ids[0] {
            return Err("根节点后插失败".into());
        }
        let y = reveal(self, ids[1])?.t + 10.;
        send(self, WM_LBUTTONDOWN, x, y)?;
        send(self, WM_LBUTTONUP, x, y)?;
        self.wait_ready()?;
        if self.view["tab"] != ids[1] {
            return Err("单击根节点失败".into());
        }
        self.command(Command {
            value: "station".into(),
            ..Command::new("shelf")
        })?;
        self.wait_ready()?;
        if !self.view["rows"]
            .as_array()
            .is_some_and(|rows| rows.iter().any(|r| r["name"] == "virtual.zip"))
        {
            return Err("中转站没有收到根节点压缩包".into());
        }
        self.command(Command::open(vec![out.join("Sample")]))?;
        self.wait_ready()?;
        for id in ids {
            self.command(Command {
                id,
                ..Command::new("close")
            })?;
            self.wait_ready()?;
        }
        Ok(())
    }
}

#[test]
fn root_insertion_gaps() {
    let ids = [7, 33, 11, 1];
    assert_eq!(destination(&ids, 33, 0), Some(7));
    assert_eq!(destination(&ids, 33, 1), None);
    assert_eq!(destination(&ids, 33, 2), None);
    assert_eq!(destination(&ids, 33, 3), Some(11));
    assert_eq!(destination(&ids, 33, 4), Some(1));
    assert_eq!(destination(&ids, 1, 2), Some(11));
}
