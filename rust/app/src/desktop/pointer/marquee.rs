use super::*;

const EDGE_TIMER: usize = 0xfa49;

// Keep the anchor in content space, independent of which rows are mounted.
// The pointer is in client coordinates, including positions beyond the clip.
pub(super) struct Gesture {
    origin: (f32, f32),
    anchor: f32,
    cursor: (f32, f32),
    ctrl: bool,
    shift: bool,
    pub(super) click: Option<Command>,
    drag: Option<Drag>,
    last: Option<Span>,
    locations: Option<Vec<bool>>,
}

struct Drag {
    id: usize,
    selected: bool,
    name: bool,
    tile: bool,
    path: PathBuf,
}

impl Drag {
    fn eligible(&self, dx: f32, dy: f32, tree: bool) -> bool {
        self.selected || self.name || self.tile && (tree || dx.abs() >= dy.abs())
    }
}

#[derive(Debug, Copy, Clone, PartialEq, Eq, Default)]
struct Span {
    start: usize,
    end: usize, // exclusive
    cols: usize,
    first: usize,
    last: usize,
    lead: usize,
}

struct Grid {
    clip: Rect,
    count: usize,
    cols: usize,
    height: f32,
    width: f32,
    lead: usize,
}

impl Grid {
    fn measure(&self, g: &Gesture, scroll: f32) -> (Rect, Span) {
        self.measure_at(g, scroll, 0., 0.)
    }
    // A group heading and an inset change the grid origin, not its scroll
    // viewport. Keep the rectangle clipped to the entire visible surface.
    fn measure_at(&self, g: &Gesture, scroll: f32, dx: f32, dy: f32) -> (Rect, Span) {
        let c = self.clip;
        let x = g.cursor.0.clamp(c.l, c.r);
        let y = g.cursor.1.clamp(c.t, c.b);
        let ay = c.t + g.anchor - scroll;
        let left = x.min(g.origin.0);
        let right = x.max(g.origin.0).max(left + 1.);
        let paint = Rect {
            l: left,
            r: right.min(c.r),
            t: ay.min(y).clamp(c.t, c.b - 1.),
            b: ay.max(y).max(ay.min(y) + 1.).clamp(c.t + 1., c.b),
        };
        let end = y - c.t + scroll;
        let row = |v: f32| {
            (v as usize * self.cols)
                .saturating_sub(self.lead)
                .min(self.count)
        };
        let start = row(((g.anchor.min(end) - dy) / self.height).floor());
        let end = row(((g.anchor.max(end) - dy) / self.height).ceil());
        let first = ((left - c.l - dx) / self.width).floor() as usize;
        let last = (((right - c.l - dx) / self.width).ceil() as usize).min(self.cols);
        if start >= end || first >= last {
            return (paint, Span::default());
        }
        (
            paint,
            Span {
                start,
                end,
                cols: self.cols,
                first,
                last: last - 1,
                lead: self.lead,
            },
        )
    }
}

impl Span {
    fn command(self, g: &Gesture, commit: bool) -> Command {
        let mut cmd = Command::new(if commit { "boxCommit" } else { "boxSelect" });
        cmd.multi = g.ctrl;
        cmd.range = g.shift;
        cmd.id = self.start;
        if self.end > self.start {
            cmd.value = format!(
                "{},{},{},{},{}",
                self.end - 1,
                self.cols,
                self.first,
                self.last,
                self.lead
            );
        }
        cmd
    }
}

fn edge_delta(clip: Rect, y: f32) -> f32 {
    if y > clip.b - 10. {
        12.
    } else if y < clip.t + 10. {
        -12.
    } else {
        0.
    }
}

impl Window {
    pub(super) fn list_gesture(
        &self,
        x: f32,
        y: f32,
        flags: usize,
        double: bool,
    ) -> Option<Gesture> {
        let multi_root = self.is("locationGrid");
        let scroll = if multi_root { c"driveScroll" } else { c"files" };
        let files = self.bounds(scroll);
        if self.is("desk")
            || !files.inside(x, y)
            || x >= files.r - 12.
            || unsafe { (self.ui.api.debug_widget_is_visible)(self.ui.find(scroll)) } == 0
        {
            return None;
        }
        let ctrl = flags & 8 != 0;
        let shift = flags & 4 != 0;
        let mut g = Gesture {
            origin: (x, y),
            anchor: y - files.t + self.gesture_scroll(multi_root),
            cursor: (x, y),
            ctrl,
            shift,
            click: None,
            drag: None,
            last: None,
            locations: None,
        };
        if multi_root {
            g.locations = Some(self.location_set());
            if let Some((row, r)) = self.hit_box("drives", x, y, false) {
                let check =
                    crate::desktop::layout::LocationGrid::on_check(x - r.l, y - (r.b + r.t) * 0.5);
                g.click = Some(Command {
                    id: row["ID"].as_u64()? as usize,
                    multi: ctrl || check,
                    range: shift,
                    ..Command::new(if double && !check {
                        "openLocation"
                    } else {
                        "pickDrive"
                    })
                })
            } else if !ctrl && !shift {
                g.click = Some(Command::new("none"))
            }
            return Some(g);
        }
        if self.is("canUp")
            && self.view["start"] == 0
            && self
                .bounds(if self.mode < 2 {
                    c"parentSlot"
                } else {
                    c"parentTile"
                })
                .inside(x, y)
        {
            if !ctrl && !shift {
                g.click = Some(Command::new(if double { "up" } else { "selectParent" }));
            }
            return Some(g);
        }
        let Some(row) = self.hit("rows", x, y, false) else {
            if !ctrl && !shift && (self.view["selected"] != 0 || self.is("parentPicked")) {
                g.click = Some(Command::new("none"));
            }
            return Some(g);
        };
        let id = row["id"].as_u64()? as usize;
        let check = if self.mode < 2 {
            x - files.l <= 37.
        } else {
            let tile = self.child(c"files", &format!("hit{id}"));
            x - tile.l <= 27. && y - tile.t <= 27.
        };
        g.click = Some(Command {
            id,
            multi: ctrl || check && !shift,
            range: shift,
            ..Command::new(if double && !check { "enter" } else { "select" })
        });
        let selected = row["selected"] == true;
        if !ctrl && !shift && (selected || !check) && (self.is("local") || self.is("archive")) {
            let name_width = row["name"]
                .as_str()
                .unwrap_or_default()
                .chars()
                .map(|c| if c.is_ascii() { 8. } else { 14. })
                .sum::<f32>();
            g.drag = Some(Drag {
                id,
                selected,
                name: self.mode >= 2 || self.table().name_hit(x - files.l, name_width),
                tile: self.mode >= 2,
                path: self.item_path(row),
            });
        }
        Some(g)
    }

    pub(super) fn capture_list(&mut self, g: Gesture) {
        // A hidden verification window must never steal desktop capture.
        if !self.live {
            self.pointer.gesture = Some(g);
            return;
        }
        unsafe {
            (self.ui.api.window_focus_widget)(self.ui.win, 0);
            SetCapture(self.ui.hwnd);
            if GetCapture() == self.ui.hwnd {
                self.pointer.gesture = Some(g);
                SetTimer(self.ui.hwnd, EDGE_TIMER, 16, None);
            }
        }
    }

    pub(in crate::desktop) fn hide_marquee(&mut self) {
        unsafe {
            if self.pointer.gesture.take().is_some() && self.live {
                KillTimer(self.ui.hwnd, EDGE_TIMER);
                if GetCapture() == self.ui.hwnd {
                    ReleaseCapture();
                }
            }
            let _ = self.ui.set(
                c"selectionBox",
                &serde_json::json!({"x":0,"y":0,"w":0,"h":0}),
            );
            (self.ui.api.window_invalidate)(self.ui.win);
        }
    }

    fn abort_marquee(&mut self) -> Result<()> {
        let active = self
            .pointer
            .gesture
            .as_ref()
            .is_some_and(|g| g.last.is_some());
        let old = self
            .pointer
            .gesture
            .as_mut()
            .and_then(|g| g.locations.take());
        self.hide_marquee();
        if let Some(set) = old {
            if active && self.is("locationGrid") {
                self.mark_locations(&set, usize::MAX)?
            }
            return Ok(());
        }
        if active {
            self.command(Command::new("boxCancel"))?;
        }
        Ok(())
    }

    fn gesture_scroll(&self, multi_root: bool) -> f32 {
        if multi_root {
            (self.bounds(c"driveScroll").t - self.bounds(c"driveArea").t).max(0.)
        } else {
            self.scroll_top()
        }
    }
    fn scroll_marquee(&mut self) -> Result<()> {
        if let Some(g) = &self.pointer.gesture
            && g.last.is_some()
        {
            let multi_root = g.locations.is_some();
            let delta = edge_delta(
                self.bounds(if multi_root { c"driveScroll" } else { c"files" }),
                g.cursor.1,
            );
            if delta != 0. {
                let before = self.gesture_scroll(multi_root);
                let top = (before + delta).max(0.);
                if multi_root {
                    unsafe {
                        (self.ui.api.debug_scroll_set)(self.ui.find(c"driveScroll"), top);
                    }
                } else {
                    self.scroll_to(top)
                }
                if self.gesture_scroll(multi_root) != before {
                    self.update_marquee(false)?;
                }
            }
        }
        Ok(())
    }
    pub(in crate::desktop) fn suppress_escape_repeats(&mut self) {
        self.pointer.cancelled_by_escape = true;
    }
    pub(in crate::desktop) fn marquee_key(&mut self, msg: &MSG) -> Result<bool> {
        if msg.message == WM_TIMER && msg.wParam == EDGE_TIMER {
            if unsafe { GetCapture() } == self.ui.hwnd {
                self.scroll_marquee()?;
            }
            return Ok(true);
        }
        if msg.message == WM_LBUTTONDBLCLK {
            return self.pointer_event(msg);
        }
        if msg.wParam == 27 && matches!(msg.message, WM_KEYUP | WM_KEYDOWN) {
            // Repeats of the cancelling key must not clear the restored set.
            if self.pointer.cancelled_by_escape
                && msg.message == WM_KEYDOWN
                && msg.lParam & (1 << 30) != 0
            {
                return Ok(true);
            }
            self.pointer.cancelled_by_escape = false;
        }
        if self.pointer.gesture.is_none() {
            return Ok(false);
        }
        match msg.message {
            WM_KEYDOWN if msg.wParam == 27 => {
                self.suppress_escape_repeats();
                self.abort_marquee()?;
            }
            WM_KEYDOWN | WM_MOUSEWHEEL => {}
            WM_KILLFOCUS | WM_CAPTURECHANGED | WM_CANCELMODE | WM_SYSKEYDOWN => {
                self.abort_marquee()?;
                return Ok(false);
            }
            _ => return Ok(false),
        }
        Ok(true)
    }

    pub(super) fn marquee_tick(&mut self) -> Result<()> {
        // Capture and activation changes may arrive as sent messages, outside
        // GetMessage. Check ownership also on stationary timer ticks.
        if self.live
            && self.pointer.gesture.is_some()
            && unsafe { GetCapture() != self.ui.hwnd || GetForegroundWindow() != self.ui.hwnd }
        {
            self.abort_marquee()?;
        }
        Ok(())
    }

    fn update_marquee(&mut self, commit: bool) -> Result<()> {
        let multi_root = self
            .pointer
            .gesture
            .as_ref()
            .is_some_and(|g| g.locations.is_some());
        if multi_root != self.is("locationGrid") {
            return self.abort_marquee();
        }
        let clip = self.bounds(if multi_root { c"driveScroll" } else { c"files" });
        if clip.r <= clip.l + 12. || clip.b <= clip.t + 1. {
            return self.abort_marquee();
        }
        let (cols, height) = self.virtual_geometry();
        let scroll = self.gesture_scroll(multi_root);
        let mut grid = Grid {
            clip,
            cols,
            height,
            width: if cols == 1 {
                clip.r - clip.l
            } else {
                self.tile_width()
            },
            lead: usize::from(self.is("canUp")),
            count: self.view["count"].as_u64().unwrap_or_default() as usize,
        };
        let first = if multi_root {
            let layout = self.location_grid();
            let first = self.child(c"driveScroll", "driveHit0");
            grid.cols = layout.columns as usize;
            grid.width = layout.tile as f32;
            grid.height = (first.b - first.t).max(1.);
            grid.count = self.view["drives"].as_array().map_or(0, Vec::len);
            grid.lead = 0;
            Some(first)
        } else {
            None
        };
        let Some(g) = self.pointer.gesture.as_mut() else {
            return Ok(());
        };
        let (paint, span) = if let Some(r) = first {
            grid.measure_at(g, scroll, r.l - clip.l, r.t - clip.t + scroll)
        } else {
            grid.measure(g, scroll)
        };
        if !commit {
            self.ui.set(c"selectionBox",&serde_json::json!({"x":paint.l,"y":paint.t,"w":paint.r-paint.l,"h":paint.b-paint.t}))?;
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
            }
            if g.last == Some(span) {
                return Ok(());
            }
        }
        g.last = Some(span);
        if let Some(old) = &g.locations {
            let mut set = if g.ctrl || g.shift {
                old.clone()
            } else {
                vec![false; old.len()]
            };
            for (i, on) in set.iter_mut().enumerate().take(span.end).skip(span.start) {
                if (span.first..=span.last).contains(&(i % span.cols)) {
                    *on = !g.ctrl || !*on
                }
            }
            if commit {
                self.view["driveAnchor"] = serde_json::json!(set.iter().position(|&on| on));
                self.hide_marquee();
            }
            return self.mark_locations(&set, span.start);
        }
        let command = span.command(g, commit);
        if commit {
            self.hide_marquee();
        }
        self.command(command)
    }

    pub(super) fn track_marquee(&mut self, msg: &MSG) -> Result<bool> {
        if (self.live && unsafe { GetCapture() } != self.ui.hwnd)
            || matches!(msg.message, WM_CANCELMODE | WM_LBUTTONDOWN | WM_RBUTTONUP)
            || msg.message == WM_MOUSEMOVE && msg.wParam & 1 == 0
        {
            self.abort_marquee()?;
            return Ok(true);
        }
        if !matches!(msg.message, WM_MOUSEMOVE | WM_LBUTTONUP) {
            return Ok(true);
        }
        let (x, y) = self.pointer_xy(msg);
        let in_tree = self.tree && self.bounds(c"treeScroll").inside(x, y);
        let Some(g) = self.pointer.gesture.as_mut() else {
            return Ok(false);
        };
        g.cursor = (x, y);
        let release = msg.message == WM_LBUTTONUP;
        if g.last.is_none() {
            let dx = x - g.origin.0;
            let dy = y - g.origin.1;
            if dx.abs().max(dy.abs()) < 4. {
                if release {
                    let click = g.click.take();
                    self.hide_marquee();
                    if let Some(cmd) = click {
                        self.command(cmd)?;
                    }
                }
                return Ok(true);
            }
            if let Some(drag) = g.drag.take().filter(|d| d.eligible(dx, dy, in_tree)) {
                self.hide_marquee();
                if !release {
                    if self.is("archive") || self.is("ShelfTop") {
                        self.command(Command {
                            id: drag.id,
                            ..Command::new("exportDrag")
                        })?;
                    } else {
                        let paths = if drag.selected {
                            self.selected_paths()
                        } else {
                            self.command(Command {
                                id: drag.id,
                                ..Command::new("select")
                            })?;
                            vec![drag.path]
                        };
                        if !paths.is_empty() {
                            self.start_drag(&paths, false)?;
                        }
                    }
                }
                return Ok(true);
            }
        }
        self.update_marquee(release)?;
        Ok(true)
    }
}

impl Window {
    // Run without moving the OS cursor, entering OLE, or taking capture.
    pub(in crate::desktop) fn verify_location_marquee(&mut self, out: &Path) -> Result<()> {
        let rows = self.view["drives"].as_array().ok_or("设备列表缺失")?;
        let count = rows.len();
        if count == 0 {
            return Ok(());
        }
        self.ui.paint();
        let first = self.child(c"driveScroll", "driveHit0");
        let clip = self.bounds(c"driveScroll");
        let mut g = self
            .list_gesture(clip.r - 32., clip.b - 12., 0, false)
            .ok_or("设备框选起点不可见")?;
        g.cursor = (first.l + 28., first.t + 10.);
        self.pointer.gesture = Some(g);
        self.update_marquee(false)?;
        self.shot(out, "computer-marquee")?;
        let selected = self.location_set();
        if !selected[0] || self.bounds(c"marquee").r - self.bounds(c"marquee").l < 10. {
            return Err("设备框选矩形或命中错误".into());
        }
        self.abort_marquee()?;
        if self.location_set().iter().filter(|&&f| f).count() != 1 {
            return Err("设备框选取消失败".into());
        }
        self.command(Command::new("all"))?;
        if self.view["driveCount"] != count {
            return Err("设备全选失败".into());
        }
        if count > 1 {
            self.command(Command {
                multi: true,
                id: 1,
                ..Command::new("pickDrive")
            })?;
            if self.view["driveCount"] != count - 1 {
                return Err("设备反选失败".into());
            }
            self.command(Command {
                range: true,
                id: 0,
                ..Command::new("pickDrive")
            })?;
            if self.view["driveCount"] != 2 {
                return Err("设备范围选择失败".into());
            }
        }
        self.command(Command::new("none"))?;
        use windows_sys::Win32::UI::Input::KeyboardAndMouse::{VK_END, VK_ESCAPE, VK_HOME};
        self.location_key(VK_END, false)?;
        self.location_key(VK_HOME, true)?;
        if self.view["driveCount"] != count {
            return Err("设备键盘范围选择失败".into());
        }
        self.location_key(VK_ESCAPE, false)?;
        if self.view["driveCount"] != 0 {
            return Err("设备键盘取消选择失败".into());
        }
        Ok(())
    }
    pub(in crate::desktop) fn verify_marquee(&mut self, out: &Path) -> Result<()> {
        self.ui.paint();
        let clip = self.bounds(c"files");
        let center = |i: usize| {
            let id = &self.view["rows"][i]["id"];
            let r = self.child(c"files", &format!("hit{id}"));
            (r.t + r.b) * 0.5
        };
        let y = [center(0), center(1), center(2)];
        let x = clip.r - 42.;
        let mut g = self
            .list_gesture(x, y[0], 0, false)
            .ok_or("框选起点不可见")?;
        if g.drag
            .as_ref()
            .is_some_and(|d| d.eligible(-80., 20., false))
        {
            return Err("未选中行右侧留白不应启动文件拖放".into());
        }
        g.cursor = (clip.l + 62., y[1]);
        self.pointer.gesture = Some(g);
        self.update_marquee(false)?;
        let g = self.pointer.gesture.take();
        self.wait_ready()?;
        if self.view["selected"] != 2 {
            return Err(format!("框选命中错误 {}", self.view["selected"]).into());
        }
        self.shot(out, "marquee")?;
        let r = self.bounds(c"marquee");
        if r.r - r.l < 40. || (r.t - y[0]).abs() > 2. {
            return Err(format!("框选矩形未显示 {r:?}；期望 y={}", y[0]).into());
        }
        if !self
            .list_gesture(clip.l + 15., y[0], 0, false)
            .and_then(|g| g.drag)
            .is_some_and(|d| d.selected)
        {
            return Err("已选行勾选框拖出未接管选区".into());
        }
        self.pointer.gesture = g;
        self.marquee_key(&MSG {
            message: WM_KEYDOWN,
            wParam: 27,
            ..Default::default()
        })?;
        self.wait_ready()?;
        if self.view["selected"] != 0 {
            return Err("取消框选未还原".into());
        }
        for (flags, a, b, count) in [(0, 0, 1, 2), (8, 1, 2, 2), (4, 1, 1, 3)] {
            let mut g = self
                .list_gesture(x, y[a], flags, false)
                .ok_or("未命中框选区域")?;
            g.cursor = (clip.l + 92., y[b]);
            self.pointer.gesture = Some(g);
            self.update_marquee(true)?;
            self.wait_ready()?;
            if self.view["selected"] != count {
                return Err(format!("组合键框选失败 {flags} {}", self.view["selected"]).into());
            }
        }
        for message in [WM_KILLFOCUS, WM_CAPTURECHANGED, WM_KEYDOWN] {
            let mut g = self
                .list_gesture(x, y[0], 8, false)
                .ok_or("无法测试框选中断")?;
            g.cursor = (clip.l + 80., y[1]);
            self.pointer.gesture = Some(g);
            self.update_marquee(false)?;
            self.wait_ready()?;
            if self.view["selected"] != 1 {
                return Err("中断前反选失败".into());
            }
            self.marquee_key(&MSG {
                message,
                wParam: 27,
                ..Default::default()
            })?;
            self.wait_ready()?;
            if self.view["selected"] != 3 || self.pointer.gesture.is_some() {
                return Err(format!("中断框选未还原 {message}").into());
            }
        }
        if !self.marquee_key(&MSG {
            message: WM_KEYDOWN,
            wParam: 27,
            lParam: 1 << 30,
            ..Default::default()
        })? {
            return Err("长按 Esc 未拦截重复按键".into());
        }
        self.marquee_key(&MSG {
            message: WM_KEYUP,
            wParam: 27,
            ..Default::default()
        })?;
        self.command(Command::new("none"))?;
        self.wait_ready()
    }

    pub(in crate::desktop) fn verify_marquee_scroll(&mut self, out: &Path) -> Result<()> {
        let clip = self.bounds(c"files");
        let (_, h) = self.virtual_geometry();
        let lead = usize::from(self.is("canUp"));
        let x = clip.r - 40.;
        let y = clip.t + (lead as f32 + 0.5) * h;
        let mut g = self
            .list_gesture(x, y, 0, false)
            .ok_or("跨页框选起点不可见")?;
        g.cursor = (clip.l + 75., clip.b + 18.);
        self.pointer.gesture = Some(g);
        self.update_marquee(false)?;
        self.wait_ready()?;
        let before = self.scroll_top();
        self.scroll_marquee()?;
        self.wait_ready()?;
        if self.scroll_top() <= before {
            return Err("框选底部自动滚动失败".into());
        }
        self.scroll_to(155. * h);
        self.wait_ready()?;
        self.scroll_marquee()?;
        self.wait_ready()?;
        let selected = ((self.scroll_top() + clip.b - clip.t) / h).ceil() as usize - lead;
        if self.view["start"] == 0 || self.view["selected"] != selected {
            return Err(format!(
                "跨页框选失败 start={} selected={} expected={selected}",
                self.view["start"], self.view["selected"]
            )
            .into());
        }
        self.shot(out, "marquee-scroll")?;
        let changed = out.join("virtual-local").join("000-external.txt");
        std::fs::File::create_new(&changed)?;
        self.refresh_tick()?;
        if self.pending.is_some() || self.view["count"] != 300 {
            return Err("框选中途不应重排目录".into());
        }
        let before = self.scroll_top();
        if let Some(g) = &mut self.pointer.gesture {
            g.cursor.1 = clip.t - 12.;
        }
        self.scroll_marquee()?;
        self.wait_ready()?;
        if self.scroll_top() >= before {
            return Err("框选顶部自动滚动失败".into());
        }
        self.abort_marquee()?;
        self.wait_ready()?;
        self.scroll_to(0.);
        self.wait_ready()?;
        if self.view["selected"] != 0 {
            return Err("跨页框选取消未还原".into());
        }
        let until = std::time::Instant::now() + std::time::Duration::from_secs(2);
        while self.view["count"] != 301 {
            self.refresh_tick()?;
            self.wait_ready()?;
            if std::time::Instant::now() >= until {
                return Err("框选结束后目录通知丢失".into());
            }
            std::thread::sleep(std::time::Duration::from_millis(5));
        }
        std::fs::remove_file(changed)?;
        self.command(Command::new("refresh"))?;
        self.wait_ready()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn gesture(x: f32, y: f32, anchor: f32) -> Gesture {
        Gesture {
            origin: (x, 20.),
            anchor,
            cursor: (x, y),
            ctrl: false,
            shift: false,
            click: None,
            drag: None,
            last: None,
            locations: None,
        }
    }
    #[test]
    fn tiles_use_partial_columns_and_ignore_parent() {
        let grid = Grid {
            clip: Rect {
                l: 5.,
                t: 10.,
                r: 351.,
                b: 210.,
            },
            count: 7,
            cols: 3,
            width: 100.,
            height: 50.,
            lead: 1,
        };
        let mut g = gesture(12., 40., 4.);
        let (_, hit) = grid.measure(&g, 0.);
        assert_eq!((hit.start, hit.end, hit.first, hit.last), (0, 2, 0, 0));
        g.cursor = (205., 100.);
        let (_, hit) = grid.measure(&g, 0.);
        assert_eq!(hit.command(&g, false).value, "4,3,0,1,1");
        let (_, hit) = grid.measure(&gesture(320., 40., 4.), 0.);
        assert_eq!(hit, Span::default());
    }
    #[test]
    fn anchor_survives_scrolling_in_both_directions() {
        let grid = Grid {
            clip: Rect {
                l: 0.,
                t: 10.,
                r: 500.,
                b: 210.,
            },
            count: 10017,
            cols: 1,
            width: 500.,
            height: 20.,
            lead: 1,
        };
        let (paint, hit) = grid.measure(&gesture(420., 500., 25.), 4000.);
        assert_eq!((paint.t, paint.b, hit.start, hit.end), (10., 210., 0, 209));
        let (paint, hit) = grid.measure(&gesture(420., -99., 4125.), 20.);
        assert_eq!((paint.t, paint.b, hit.start, hit.end), (10., 210., 0, 206));
        assert_eq!(edge_delta(grid.clip, 20.), 0.);
        assert_eq!(edge_delta(grid.clip, 201.), 12.);
        assert_eq!(edge_delta(grid.clip, -5.), -12.);
    }
    #[test]
    fn selected_padding_and_tile_gestures() {
        let mut drag = Drag {
            id: 0,
            selected: false,
            name: false,
            tile: false,
            path: PathBuf::new(),
        };
        assert!(!drag.eligible(12., 2., false));
        drag.selected = true;
        assert!(drag.eligible(1., 8., false));
        drag.selected = false;
        drag.tile = true;
        assert!(!drag.eligible(1., 8., false));
        assert!(drag.eligible(1., 8., true));
        assert!(drag.eligible(8., 1., false));
    }
}
