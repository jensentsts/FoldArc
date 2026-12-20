//! Physical positions move independently of the stable settings/sort identities.
use super::*;
use serde_json::json;
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{
    GetCapture, ReleaseCapture, SetCapture, VK_ESCAPE,
};

const IDS: [usize; 6] = [0, 1, 2, 3, 4, 5];
const KEYS: [&str; 6] = ["name", "type", "size", "packed", "modified", "ratio"];
const TITLES: [&str; 6] = ["名称", "类型", "大小", "压缩后", "修改时间", "节省空间"];
const MIN: [i32; 6] = [96, 48, 62, 64, 92, 64];
const HEADER_LEFT: f32 = 35.; // padding + checkbox + spacer
const DIVIDER: f32 = HEADER_LEFT + 26.; // first heading includes the icon

#[derive(Default)]
pub(super) struct Columns {
    drag: Option<Drag>,
}
impl Columns {
    pub(super) fn dragging(&self) -> bool {
        self.drag.is_some()
    }
}
#[derive(Clone, Copy)]
struct Drag {
    from: usize,
    id: usize,
    to: usize,
    start: f32,
    original: i32,
    width: i32,
    edge: bool,
    moved: bool,
}

pub(super) struct Table {
    order: [usize; 6],
    widths: [i32; 6],
    pub(super) visible: [bool; 6],
}

fn widths(cfg: &Value) -> [i32; 6] {
    IDS.map(|i| {
        cfg["ColumnWidths"][i]
            .as_i64()
            .filter(|w| (MIN[i] as i64..=1800).contains(w))
            .unwrap_or_default() as i32
    })
}
impl Table {
    fn new(
        cfg: &Value,
        local: bool,
        ratio: bool,
        mode: usize,
        sort: &str,
        space: i32,
        preview: Option<Drag>,
    ) -> Self {
        let mut order = IDS.map(|i| cfg["ColumnOrder"][i].as_u64().unwrap_or(u64::MAX) as usize);
        if !IDS.iter().all(|i| order.contains(i)) {
            order = IDS;
        }
        let hidden = cfg["HiddenColumns"].as_u64().unwrap_or_default();
        let visible = IDS.map(|i| match i {
            0 => true,
            3 => cfg["HidePacked"] != true,
            5 => hidden & 32 != 0,
            _ => hidden & (1 << i) == 0,
        });
        let mut want = widths(cfg);
        if let Some(d) = preview.filter(|d| d.edge && d.moved) {
            want[d.id] = d.width;
        }
        let mut w = [96, 74, 98, 98, 152, 90];
        for i in IDS {
            if !visible[i]
                || i != 0 && (mode != 0 || local && i == 3 || i == 5 && (local || !ratio))
            {
                w[i] = 0;
            } else if want[i] > 0 && mode == 0 {
                w[i] = want[i].min(space);
            }
        }
        // Preserve automatic widths for the current sort while there is room.
        // Then shrink custom widths, finally omit columns that cannot fit.
        for pass in 0..3 {
            for i in [5, 3, 4, 1, 2] {
                let excess = w.iter().sum::<i32>() - space;
                if excess <= 0 {
                    break;
                }
                if w[i] == 0 {
                    continue;
                }
                match pass {
                    0 if i != 5 && want[i] == 0 && sort != KEYS[i] => w[i] = 0,
                    1 => w[i] = (w[i] - excess).max(MIN[i]),
                    2 => w[i] = 0,
                    _ => {}
                }
            }
        }
        let room = (space - w[1..].iter().sum::<i32>()).max(64);
        w[0] = if mode == 0 && want[0] > 0 {
            room.min(want[0])
        } else {
            room
        };
        Self {
            order,
            widths: w,
            visible,
        }
    }
    pub(super) fn first(&self) -> usize {
        self.order
            .iter()
            .position(|&i| self.widths[i] > 0)
            .unwrap_or_default()
    }
    pub(super) fn slots(&self, app: &Window) -> [Value; 6] {
        self.order
            .map(|id| json!({"Key":KEYS[id],"Title":app.tr(TITLES[id]),"Width":self.widths[id]}))
    }
    fn hit(&self, x: f32) -> Option<(usize, bool)> {
        if x < HEADER_LEFT {
            return None;
        }
        let mut right = DIVIDER;
        for (pos, id) in self.order.into_iter().enumerate() {
            if self.widths[id] == 0 {
                continue;
            }
            right += self.widths[id] as f32;
            if x < right + 4. {
                return Some((pos, x >= right - 5.));
            }
        }
        None
    }
    pub(super) fn name_hit(&self, x: f32, text: f32) -> bool {
        // The icon and checkbox stay fixed even when the name moves.
        let mut left = 68.;
        if x <= left {
            return true;
        }
        for id in self.order {
            let w = self.widths[id] as f32;
            if id == 0 {
                return x >= left && x <= left + w.min(6. + text);
            }
            left += w;
        }
        false
    }
    fn moved(mut self, from: usize, to: usize) -> [usize; 6] {
        if from < to {
            self.order[from..=to].rotate_left(1);
        } else {
            self.order[to..=from].rotate_right(1);
        }
        self.order
    }
}
impl Window {
    pub(super) fn table(&self) -> Table {
        self.table_for(self.column_area())
    }
    pub(super) fn table_for(&self, area: i32) -> Table {
        Table::new(
            &self.cfg,
            self.is("local"),
            self.is("saved"),
            self.mode,
            self.get("sort"),
            area - 86,
            self.columns.drag,
        )
    }
    fn write_width(&mut self, id: usize, width: i32) -> Result<()> {
        let mut next = widths(&self.cfg);
        next[id] = width;
        self.cfg["ColumnWidths"] = json!(next);
        self.layout()?;
        self.persist()
    }
    fn end_column(&mut self, cancel: bool) -> Result<()> {
        let Some(d) = self.columns.drag.take() else {
            return Ok(());
        };
        unsafe {
            if self.live && GetCapture() == self.ui.hwnd {
                ReleaseCapture();
            }
        }
        self.ui.set(c"dropColumn", &-1)?;
        if cancel {
            return self.layout();
        }
        if d.edge {
            if d.moved {
                return self.write_width(d.id, d.width);
            }
        } else if !d.moved {
            self.command(Command {
                value: KEYS[d.id].into(),
                ..Command::new("sort")
            })?;
        } else if d.from != d.to {
            self.cfg["ColumnOrder"] = json!(self.table().moved(d.from, d.to));
            self.layout()?;
            self.persist()?;
        }
        Ok(())
    }
    pub(super) fn check_columns(&mut self) -> Result<()> {
        if self.columns.drag.is_some() && self.live && unsafe { GetCapture() != self.ui.hwnd } {
            self.end_column(true)?;
        }
        Ok(())
    }
    pub(super) fn column_event(&mut self, msg: &MSG) -> Result<bool> {
        if self.columns.drag.is_some() {
            self.check_columns()?;
            if matches!(
                msg.message,
                WM_CANCELMODE | WM_CAPTURECHANGED | WM_KILLFOCUS | WM_SYSKEYDOWN
            ) || msg.message == WM_KEYDOWN && msg.wParam == VK_ESCAPE as usize
            {
                if msg.message == WM_KEYDOWN {
                    self.suppress_escape_repeats();
                }
                self.end_column(true)?;
                return Ok(msg.message == WM_KEYDOWN);
            }
            if msg.message == WM_LBUTTONUP {
                self.end_column(false)?;
                return Ok(true);
            }
            if matches!(
                msg.message,
                WM_MOUSEWHEEL
                    | WM_RBUTTONDOWN
                    | WM_RBUTTONUP
                    | WM_LBUTTONDOWN
                    | WM_LBUTTONDBLCLK
                    | WM_KEYDOWN
            ) {
                return Ok(true);
            }
        }
        if !matches!(
            msg.message,
            WM_MOUSEMOVE | WM_LBUTTONDOWN | WM_LBUTTONDBLCLK
        ) {
            return Ok(false);
        }
        let (x, y) = self.pointer_xy(msg);
        let head = self.bounds(c"tableHead");
        let rel = x - head.l;
        if let Some(mut d) = self.columns.drag {
            if msg.wParam & 1 == 0 {
                self.end_column(true)?;
                return Ok(true);
            }
            let delta = rel - d.start;
            if delta.abs() >= 3. || d.moved {
                d.moved = true;
                if d.edge {
                    let width = (d.original + delta as i32).clamp(MIN[d.id], 1800);
                    if d.width != width {
                        d.width = width;
                        self.columns.drag = Some(d);
                        self.layout()?;
                    }
                } else if let Some((to, _)) = self.table().hit(rel.max(HEADER_LEFT))
                    && d.to != to
                {
                    d.to = to;
                    self.ui.set(c"dropColumn", &to)?;
                }
                self.columns.drag = Some(d);
            }
            if self.live && d.edge {
                unsafe {
                    SetCursor(LoadCursorW(null_mut(), IDC_SIZEWE));
                }
            }
            return Ok(true);
        }
        if !head.inside(x, y)
            || self.pointer.dragging()
            || self.modal_open()
            || !self.panel.is_empty()
            || self.busy
            || self.settings
            || self.expanded
            || self.is("locationGrid")
            || self.is("home")
            || !self.notice.is_empty() && self.bounds(c"errorBanner").inside(x, y)
            || unsafe { (self.ui.api.debug_widget_is_visible)(self.ui.find(c"tableHead")) } == 0
        {
            return Ok(false);
        }
        let table = self.table();
        let Some((from, border)) = table.hit(rel) else {
            return Ok(false);
        };
        let id = table.order[from];
        let edge = border && self.mode == 0;
        if msg.message == WM_MOUSEMOVE {
            if self.live && edge {
                unsafe {
                    SetCursor(LoadCursorW(null_mut(), IDC_SIZEWE));
                }
            }
            return Ok(edge);
        }
        self.tree_focused = false;
        if edge && msg.message == WM_LBUTTONDBLCLK {
            self.write_width(id, 0)?;
            return Ok(true);
        }
        if self.live {
            unsafe {
                SetCapture(self.ui.hwnd);
                if GetCapture() != self.ui.hwnd {
                    return Ok(false);
                }
            }
        }
        let original = table.widths[id];
        self.columns.drag = Some(Drag {
            from,
            id,
            to: from,
            start: rel,
            original,
            width: original,
            edge,
            moved: false,
        });
        self.ui.set(c"dropColumn", &from)?;
        Ok(true)
    }
}

// Exercise the event path without capturing or moving the desktop cursor.
impl Window {
    pub(super) fn verify_columns(&mut self, out: &std::path::Path) -> Result<()> {
        let saved = self.cfg.clone();
        let mode = self.mode;
        let sort = self.get("sort").to_owned();
        let desc = self.is("desc");
        self.mode = 0;
        self.preference(0, "columnsReset")?;
        self.ui.paint();
        let head = self.bounds(c"tableHead");
        let scale = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) }.max(0.5);
        let send = |app: &mut Self, message, x: f32| -> Result<()> {
            let x = ((head.l + x) * scale).round() as isize;
            let y = ((head.t + 12.) * scale).round() as isize;
            let msg = MSG {
                message,
                wParam: usize::from(message == WM_MOUSEMOVE),
                lParam: x | (y << 16),
                ..Default::default()
            };
            if !app.column_event(&msg)? {
                return Err(format!("列头事件未命中 {message} {x} {head:?}").into());
            }
            Ok(())
        };
        let old = self.table().widths[0];
        let edge = DIVIDER + old as f32;
        send(self, WM_LBUTTONDOWN, edge)?;
        send(self, WM_MOUSEMOVE, edge - 30.)?;
        if self.table().widths[0] >= old || widths(&self.cfg)[0] != 0 {
            return Err("列宽预览未独立于设置".into());
        }
        self.column_event(&MSG {
            message: WM_KEYDOWN,
            wParam: VK_ESCAPE as usize,
            ..Default::default()
        })?;
        let held = MSG {
            message: WM_KEYDOWN,
            wParam: VK_ESCAPE as usize,
            lParam: 1 << 30,
            ..Default::default()
        };
        if !self.marquee_key(&held)? {
            return Err("Escape repeat escaped the header drag".into());
        }
        self.marquee_key(&MSG {
            message: WM_KEYUP,
            wParam: VK_ESCAPE as usize,
            ..Default::default()
        })?;
        if self.table().widths[0] != old {
            return Err("取消列宽调整失败".into());
        }
        send(self, WM_LBUTTONDOWN, edge)?;
        send(self, WM_MOUSEMOVE, edge - 30.)?;
        self.shot(out, "column-resize")?;
        send(self, WM_LBUTTONUP, edge - 30.)?;
        let w = widths(&self.cfg)[0];
        if w == 0
            || (old - w - 30).abs() > 2
            || widths(&foldarc::preferences::read(&self.profile))[0] != w
        {
            return Err("列宽调整失败".into());
        }
        send(self, WM_LBUTTONDBLCLK, DIVIDER + w as f32)?;
        if self.table().widths[0] != old {
            return Err("列宽双击还原失败".into());
        }
        send(self, WM_LBUTTONDOWN, 80.)?;
        send(self, WM_MOUSEMOVE, edge + 20.)?;
        self.shot(out, "column-drag")?;
        send(self, WM_LBUTTONUP, edge + 20.)?;
        if self.table().order[0] != 1
            || self.get("sort") != sort
            || self.is("desc") != desc
            || foldarc::preferences::read(&self.profile)["ColumnOrder"] != json!([1, 0, 2, 3, 4, 5])
        {
            return Err("移动列改变排序或顺序错误".into());
        }
        self.shot(out, "column-order")?;
        send(self, WM_LBUTTONDOWN, 80.)?;
        send(self, WM_LBUTTONUP, 80.)?;
        self.wait_ready()?;
        if self.get("sort") != "type" {
            return Err("换列后排序字段不匹配".into());
        }
        self.preference(1, "column")?;
        if self.table().first() != 1 || self.table().widths[1] != 0 {
            return Err("换列后隐藏列错误".into());
        }
        if self.get("sort") != sort || self.is("desc") != desc {
            self.command(Command {
                value: sort.clone(),
                ..Command::new("sort")
            })?;
            self.wait_ready()?;
            if self.is("desc") != desc {
                self.command(Command {
                    value: sort,
                    ..Command::new("sort")
                })?;
                self.wait_ready()?;
            }
        }
        self.cfg = saved;
        self.mode = mode;
        self.apply_preferences()?;
        self.layout()?;
        self.persist()?;
        self.ui.paint();
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn savings_is_opt_in_and_only_available_in_saved_archives() {
        let mut cfg = layout::defaults();
        assert_eq!(Table::new(&cfg, false, true, 0, "", 800, None).widths[5], 0);
        cfg["HiddenColumns"] = json!(32);
        for (local, archive, expected) in [(true, false, 0), (false, false, 0), (false, true, 90)] {
            assert_eq!(
                Table::new(&cfg, local, archive, 0, "", 800, None).widths[5],
                expected
            );
        }
    }
    #[test]
    fn column_positions_are_not_identities() {
        let cfg = json!({"ColumnOrder":[3,2,0,1,4,5],"ColumnWidths":[180,0,110,0,0]});
        let t = Table::new(&cfg, true, false, 0, "", 700, None);
        assert_eq!(t.first(), 1);
        assert_eq!(t.hit(33.), None);
        assert_eq!(t.hit(47.), Some((1, false)));
        assert_eq!(t.hit(171.), Some((1, true)));
        assert_eq!(t.hit(175.), Some((2, false)));
        assert!(!t.name_hit(115., 70.));
        assert!(t.name_hit(195., 70.));
        assert!(t.name_hit(20., 70.));
        assert!(!t.name_hit(400., 600.));
        assert_eq!(t.moved(2, 4), [3, 2, 1, 4, 0, 5]);
        assert_eq!(
            Table::new(&cfg, true, false, 1, "", 700, None).widths,
            [700, 0, 0, 0, 0, 0]
        );
    }
    #[test]
    fn columns_validate_settings_and_fit_narrow_windows() {
        let cfg =
            json!({"ColumnOrder":[0,1,1,2,3],"ColumnWidths":[0,42,-9,1801,0],"HiddenColumns":1});
        let t = Table::new(&cfg, false, true, 0, "", 230, None);
        assert_eq!(t.order, IDS);
        assert_eq!(t.widths, [132, 0, 98, 0, 0, 0]);
        let cfg = json!({"ColumnWidths":[100,100,200,300,400]});
        for space in 174..1200 {
            let t = Table::new(&cfg, false, true, 0, "size", space, None);
            assert!(t.widths.iter().sum::<i32>() <= space);
            assert!(t.widths[0] >= MIN[0]);
            assert!(
                IDS.iter()
                    .all(|&i| t.widths[i] == 0 || t.widths[i] >= MIN[i])
            );
        }
    }
}
