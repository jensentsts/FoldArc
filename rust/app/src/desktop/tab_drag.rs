//! Local tab gestures never use the file-transfer drop target.
use super::*;
use api::Rect;
use serde_json::json;
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{GetCapture, ReleaseCapture, SetCapture};

pub(super) struct TabDrag {
    id: usize,
    tab: Rect,
    body: Rect,
    press: Rect,
    start: (f32, f32),
    moved: bool,
    last: Option<(Option<usize>, &'static str)>,
}

fn target(mut r: Rect, x: f32, y: f32) -> Option<(&'static str, Rect)> {
    if !r.inside(x, y) || r.r <= r.l || r.b <= r.t {
        return None;
    }
    let dx = (x - r.l) / (r.r - r.l) - 0.5;
    let dy = (y - r.t) / (r.b - r.t) - 0.5;
    if dx.abs().max(dy.abs()) < 0.14 {
        return None;
    }
    let side = if dx.abs() > dy.abs() {
        let mid = (r.l + r.r) * 0.5;
        if dx < 0. {
            r.r = mid;
            "left"
        } else {
            r.l = mid;
            "right"
        }
    } else {
        let mid = (r.t + r.b) * 0.5;
        if dy < 0. {
            r.b = mid;
            "top"
        } else {
            r.t = mid;
            "bottom"
        }
    };
    Some((side, r))
}

impl Window {
    pub(super) fn remember_tab(&self, next: &serde_json::Value) {
        let panes = &self.view["panes"];
        if self.expanded
            || !self.tab_strip_visible()
            || next["Open"] != true
            || panes["Active"] == next["Active"]
            || panes["Active"] == next["PeerID"]
        {
            return;
        }
        let Some(id) = panes["Active"].as_u64() else {
            return;
        };
        if next["Items"]
            .as_array()
            .is_some_and(|tabs| tabs.iter().any(|tab| tab["ID"] == id))
        {
            let area = self.bounds(c"grid");
            unsafe {
                (self.ui.api.foldarc_tab_remember)(self.ui.hwnd as u64, id as usize, &area);
            }
        }
    }

    fn finish_tab_drag(&mut self) -> Result<Option<TabDrag>> {
        let Some(drag) = self.tab_drag.take() else {
            return Ok(None);
        };
        if self.live && unsafe { GetCapture() == self.ui.hwnd } {
            unsafe {
                ReleaseCapture();
            }
        }
        if drag.moved {
            unsafe {
                (self.ui.api.foldarc_tab_preview)(
                    self.ui.hwnd as u64,
                    0,
                    0,
                    std::ptr::null(),
                    std::ptr::null(),
                );
            }
            self.ui.set(
                c"tabDrag",
                &json!({"Side":"","Mark":false,"L":0,"T":0,"W":0,"H":0}),
            )?;
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
            }
        }
        Ok(Some(drag))
    }
    fn tab_gap(&self, x: f32, y: f32) -> Option<(usize, f32)> {
        if !(0.0..36.0).contains(&y) || x < 0. {
            return None;
        }
        let strip = self.bounds(c"folderTabs");
        let items = self.view["panes"]["Items"].as_array()?;
        if x > strip.r + 24. || items.is_empty() {
            return None;
        }
        let w = (strip.r - strip.l - 27.) / items.len() as f32;
        for (i, t) in items.iter().enumerate() {
            if t["Part"] == 2 {
                continue;
            }
            let mid = i as f32 + if t["Part"] == 1 { 1. } else { 0.5 };
            if x < strip.l + mid * w {
                return Some((i, strip.l + i as f32 * w - 1.));
            }
        }
        Some((items.len(), strip.r - 28.))
    }
    pub(super) fn check_tab_drag(&mut self) -> Result<()> {
        if self.tab_drag.is_some()
            && (!self.tab_strip_visible()
                || self.modal_open()
                || self.busy
                || self.live && unsafe { GetCapture() != self.ui.hwnd })
        {
            self.finish_tab_drag()?;
        }
        Ok(())
    }
    pub(super) fn tab_event(&mut self, msg: &MSG) -> Result<bool> {
        if self.tab_drag.is_none() {
            if !matches!(msg.message, WM_LBUTTONDOWN | WM_LBUTTONDBLCLK)
                || !self.tab_strip_visible()
                || self.busy
                || self.modal_open()
                || !self.panel.is_empty()
                || self.pointer.dragging()
            {
                return Ok(false);
            }
            let (x, y) = self.pointer_xy(msg);
            if !self.bounds(c"tabViewport").inside(x, y) || !self.bounds(c"folderTabs").inside(x, y)
            {
                return Ok(false);
            }
            if let Some(items) = self.view["panes"]["Items"].as_array() {
                for (slot, tab) in items.iter().enumerate() {
                    let press = self.child(c"folderTabs", &format!("folderTab{slot}"));
                    if !press.inside(x, y) {
                        continue;
                    }
                    let Some(id) = tab["ID"].as_u64() else {
                        return Ok(false);
                    };
                    self.tab_drag = Some(TabDrag {
                        id: id as usize,
                        tab: self.child(c"folderTabs", &format!("tabBody{slot}")),
                        body: if self.expanded && tab["Active"] == true {
                            self.bounds(c"inspector")
                        } else if self.expanded {
                            Rect::default()
                        } else if tab["Active"] == true {
                            self.bounds(c"grid")
                        } else if tab["Peer"] == true {
                            let side = self.view["panes"]["PeerSide"].as_str().unwrap_or_default();
                            self.child(c"paneArea", &format!("peer{side}"))
                        } else {
                            Rect::default()
                        },
                        press,
                        start: (x, y),
                        moved: false,
                        last: None,
                    });
                    if self.live {
                        unsafe {
                            SetCapture(self.ui.hwnd);
                        }
                    }
                    return Ok(true);
                }
            }
            return Ok(false);
        }
        self.check_tab_drag()?;
        if self.tab_drag.is_none() {
            return Ok(false);
        }
        match msg.message {
            WM_CANCELMODE | WM_CAPTURECHANGED | WM_KILLFOCUS | WM_SYSKEYDOWN | WM_DPICHANGED
            | WM_SIZE | WM_RBUTTONDOWN => {
                self.finish_tab_drag()?;
                return Ok(msg.message == WM_RBUTTONDOWN);
            }
            WM_KEYDOWN => {
                if msg.wParam == 27 {
                    self.suppress_escape_repeats();
                    self.finish_tab_drag()?;
                }
                return Ok(true);
            }
            WM_MOUSEMOVE if msg.wParam & 1 == 0 => {
                self.finish_tab_drag()?;
                return Ok(true);
            }
            WM_LBUTTONUP | WM_MOUSEMOVE => {}
            WM_LBUTTONDOWN | WM_LBUTTONDBLCLK | WM_MOUSEWHEEL | WM_RBUTTONUP => return Ok(true),
            _ => return Ok(false),
        }
        let (x, y) = self.pointer_xy(msg);
        let area = self.bounds(c"paneArea");
        let dock = if self.expanded {
            None
        } else {
            target(area, x, y)
        };
        let gap = self.tab_gap(x, y);
        let Some(drag) = self.tab_drag.as_mut() else {
            return Ok(false);
        };
        drag.moved |= (x - drag.start.0).abs() >= 5. || (y - drag.start.1).abs() >= 5.;
        if msg.message == WM_LBUTTONUP {
            if let Some(drag) = self.finish_tab_drag()? {
                if drag.moved {
                    if let Some((slot, _)) = gap {
                        self.command(Command {
                            id: drag.id,
                            value: slot.to_string(),
                            ..Command::new("paneMove")
                        })?;
                    } else if let Some((side, _)) = dock {
                        self.command(Command {
                            id: drag.id,
                            value: side.to_owned(),
                            ..Command::new("paneDock")
                        })?;
                    } else {
                        self.offer_tab(drag.id, msg.lParam)?;
                    }
                } else if drag.press.inside(x, y) && self.view["panes"]["Active"] != drag.id {
                    self.command(Command {
                        id: drag.id,
                        ..Command::new("paneSelect")
                    })?;
                }
            }
        } else if drag.moved {
            unsafe {
                (self.ui.api.foldarc_tab_preview)(
                    self.ui.hwnd as u64,
                    msg.lParam,
                    drag.id,
                    &drag.tab,
                    &drag.body,
                );
            }
            let (side, rect) = dock.unwrap_or_default();
            let hint = (gap.map(|g| g.0), side);
            if drag.last == Some(hint) {
                return Ok(true);
            }
            drag.last = Some(hint);
            let line = gap.map_or(rect.l + 4., |(_, x)| x);
            self.ui.set(c"tabDrag",&json!({"Side":side,"Mark":gap.is_some(),
                "L":line,"T":rect.t+4.,"W":(rect.r-rect.l-8.).max(0.),"H":(rect.b-rect.t-8.).max(0.)}))?;
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
            }
        }
        Ok(true)
    }
}

impl Window {
    pub(super) fn verify_tab_drag(&mut self, out: &std::path::Path) -> Result<()> {
        let strip = self.bounds(c"folderTabs");
        let field = self.bounds(c"location");
        let copy = self.bounds(c"copyPath");
        let split = self.bounds(c"paneSplit");
        if strip.b > 37.
            || strip.t < 0.
            || copy.l < field.l
            || copy.r > field.r + 1.
            || copy.r <= copy.l
            || split.l < field.r - 1.
            || self.view["panes"]["Items"].as_array().map(Vec::len) != Some(3)
        {
            return Err(
                format!("标签或地址栏按钮位置异常 {strip:?} {field:?} {copy:?} {split:?}").into(),
            );
        }
        let scale = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) }.max(0.5);
        let send = |app: &mut Self, message, x: f32, y: f32| -> Result<()> {
            let msg = MSG {
                hwnd: app.ui.hwnd,
                message,
                wParam: usize::from(message == WM_MOUSEMOVE || message == WM_LBUTTONDOWN),
                lParam: (x * scale).round() as isize | (((y * scale).round() as isize) << 16),
                ..Default::default()
            };
            if !app.interaction(&msg)? {
                return Err(format!("tab event {message:x} at {x} {y} rejected").into());
            }
            Ok(())
        };
        // Tabs must receive client input without taking away the title bar drag region.
        use windows_sys::Win32::{Foundation::POINT, Graphics::Gdi::ClientToScreen};
        let hit = |x: f32| -> Result<isize> {
            let mut p = POINT {
                x: (x * scale).round() as i32,
                y: (18. * scale).round() as i32,
            };
            if unsafe { ClientToScreen(self.ui.hwnd, &mut p) } == 0 {
                return Err(std::io::Error::last_os_error().into());
            }
            let lp = (p.x as u16 as isize) | ((p.y as u16 as isize) << 16);
            Ok(unsafe { SendMessageW(self.ui.hwnd, WM_NCHITTEST, 0, lp) })
        };
        let first = self.child(c"folderTabs", "folderTab0");
        let tx = (first.l + first.r) * 0.5;
        let tab_hit = hit(tx)?;
        let grip_hit = hit(strip.r + 12.)?;
        if tab_hit != HTCLIENT as isize || grip_hit != HTCAPTION as isize {
            return Err(format!("标题栏命中异常，标签 {tab_hit}，拖动区 {grip_hit}").into());
        }
        let before = self.view["panes"].clone();
        let r = self.bounds(c"paneArea");
        send(self, WM_LBUTTONDOWN, tx, 18.)?;
        send(self, WM_MOUSEMOVE, r.l + 20., (r.b + r.t) * 0.5)?;
        let esc = MSG {
            hwnd: self.ui.hwnd,
            message: WM_KEYDOWN,
            wParam: 27,
            ..Default::default()
        };
        if !self.interaction(&esc)? || self.tab_drag.is_some() || self.view["panes"] != before {
            return Err("取消拖动改变了标签组".into());
        }
        for (side, px, py) in [
            ("Top", 0.5, 0.1),
            ("Bottom", 0.5, 0.9),
            ("Left", 0.1, 0.5),
            ("Right", 0.9, 0.5),
        ] {
            let slot = self.view["panes"]["Items"]
                .as_array()
                .and_then(|items| items.iter().position(|t| t["Peer"] == true))
                .ok_or("找不到分栏标签")?;
            let tab = self.child(c"folderTabs", &format!("folderTab{slot}"));
            let area = self.bounds(c"paneArea");
            let (w, h) = (area.r - area.l, area.b - area.t);
            let (x, y) = (area.l + w * px, area.t + h * py);
            send(
                self,
                WM_LBUTTONDOWN,
                (tab.l + tab.r) * 0.5,
                (tab.t + tab.b) * 0.5,
            )?;
            send(self, WM_MOUSEMOVE, x, y)?;
            self.ui.paint();
            if side == "Top" {
                self.shot(out, "drag-top")?;
            }
            send(self, WM_LBUTTONUP, x, y)?;
            self.wait_ready()?;
            self.ui.paint();
            let grid = self.bounds(c"grid");
            let vertical = matches!(side, "Top" | "Bottom");
            if self.view["panes"]["PeerSide"] != side
                || self.view["panes"]["Items"].as_array().map(Vec::len) != Some(3)
                || grid.r - grid.l < w * 0.40
                || grid.b - grid.t < h * 0.40
                || (vertical && (grid.r - grid.l < w * 0.9 || grid.b - grid.t > h * 0.65))
                || (!vertical && (grid.b - grid.t < h * 0.9 || grid.r - grid.l > w * 0.65))
            {
                return Err(format!(
                    "分栏方向 {side} 未生效 {:?} {area:?} {grid:?}",
                    self.view["panes"]["PeerSide"]
                )
                .into());
            }
            self.shot(out, &format!("dock-{}", side.to_lowercase()))?;
        }
        Ok(())
    }
}
