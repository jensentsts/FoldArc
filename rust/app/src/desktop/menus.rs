use super::*;
use serde_json::json;
impl Window {
    pub(super) fn preference(&mut self, id: usize, key: &str) -> Result<()> {
        match key {
            "zoom" => self.cfg["Zoom"] = json!(id.clamp(70, 200)),
            "mode" => {
                if !self.panel.is_empty() {
                    self.close_panel()?;
                }
                self.mode = id.min(3);
                self.cfg["Mode"] = json!(self.mode);
            }
            "columnsReset" => {
                self.cfg["HiddenColumns"] = json!(0);
                self.cfg["ColumnOrder"] = json!([0, 1, 2, 3, 4, 5]);
                self.cfg["ColumnWidths"] = json!([0, 0, 0, 0, 0, 0]);
                self.cfg["HidePacked"] = json!(false);
            }
            "column" if id == 3 => self.cfg["HidePacked"] = json!(self.cfg["HidePacked"] != true),
            "column" if matches!(id, 1 | 2 | 4 | 5) => {
                self.cfg["HiddenColumns"] =
                    json!(self.cfg["HiddenColumns"].as_u64().unwrap_or_default() ^ (1u64 << id));
            }
            "theme" => {
                self.theme(["system", "light", "dark"][id.min(2)])?;
                self.cfg["Theme"] = json!(id.min(2));
            }
            "language" => self.cfg["Language"] = json!(id.min(2)),
            "spacing" => self.cfg["TiledTight"] = json!(id == 1),
            "level" => self.cfg["Level"] = json!(id.min(3)),
            "format" => {
                self.cfg["Format"] =
                    json!(foldarc_core::formats::ORDER.get(id).copied().unwrap_or(0))
            }
            "deleteMode" => self.cfg["DeleteMode"] = json!(id.min(2)),
            "reset" => {
                let mut defaults = layout::defaults();
                providers::copy_preview_options(&self.cfg, &mut defaults);
                self.cfg = defaults;
                self.mode = 0;
                self.tree = true;
                self.peek = true;
                self.theme("system")?;
                self.ui.set(c"defaultFmt", &0)?;
            }
            _ => {
                let property = match key {
                    "checker" => "Checker",
                    "smooth" => "Smooth",
                    "autoFit" => "AutoFit",
                    "internalViewer" => "InternalViewer",
                    "loop" => "Loop",
                    "prefetch" => "Prefetch",
                    "wheel" => {
                        self.cfg["WheelZoom"] = json!(id == 1);
                        "WheelZoom"
                    }
                    "compact" => "Compact",
                    "newTabSystem" => "NewTabSystem",
                    "packed" => "HidePacked",
                    "reveal" => "Reveal",
                    "revealPack" => "RevealPack",
                    "revealInApp" => "RevealInApp",
                    "deleteKeys" => "DisableDeleteKeys",
                    "quickDelete" => "QuickDelete",
                    _ => return Ok(()),
                };
                if key != "wheel" {
                    self.cfg[property] = json!(self.cfg[property] != true);
                }
            }
        }
        self.apply_preferences()?;
        self.persist()?;
        self.layout()
    }
    pub(super) fn new_file(&mut self, id: usize) -> Result<()> {
        let name = [
            "空压缩包.zip",
            "文本文档.txt",
            "文档.md",
            "Word 文档.docx",
            "Excel 工作表.xlsx",
            "PowerPoint 演示文稿.pptx",
            "表格.csv",
            "网页.html",
            "数据.json",
            "配置.ini",
            "新建文件",
        ]
        .get(id)
        .ok_or("未知文件类型")?;
        self.edit("newfile")?;
        self.ui.set(c"newName", name)?;
        self.ui.focus(c"editName");
        Ok(())
    }
    pub(super) fn menu(&mut self, new: bool) -> Result<()> {
        if !self.panel.is_empty() {
            return self.close_panel();
        }
        if self.modal_open() || self.settings || self.expanded || self.busy {
            return Ok(());
        }
        let action = if new { "newMenu" } else { "viewMenu" };
        if !places::Capabilities::for_view(&self.view).allows(action) {
            return Ok(());
        }
        let anchor = self.bounds(if new { c"newItem" } else { c"viewMode" });
        let readonly = self.panel_readonly();
        let (left, width, height) = if new {
            (
                anchor.l,
                300,
                if readonly {
                    86
                } else {
                    24 + CREATE.len() as i32 * 36
                },
            )
        } else {
            (
                anchor.l - 12.,
                350,
                if self.is("local") { 419 } else { 485 },
            )
        };
        unsafe {
            (self.ui.api.window_focus_widget)(self.ui.win, 0);
        }
        self.panel = if new { "new" } else { "view" };
        self.panel_focus = if new { 1 } else { -1 };
        self.ui.set(c"newRootFirst", &self.root_first())?;
        self.ui.set(c"viewFocus", &self.panel_focus)?;
        self.ui.set(
            c"viewLeft",
            &(left as i32).clamp(8, (self.width - width - 8).max(8)),
        )?;
        self.ui.set(
            c"viewTop",
            &(anchor.b as i32 + 6).clamp(38, (self.height - height - 8).max(38)),
        )?;
        self.ui.set(c"newPanel", &new)?;
        self.ui.set(c"viewPanel", &true)?;
        self.ui.paint();
        Ok(())
    }
    pub(super) fn close_panel(&mut self) -> Result<()> {
        if self.panel == "volume" {
            self.ui.set(c"volumePanel", &false)?;
            unsafe {
                (self.ui.api.window_focus_widget)(self.ui.win, 0);
            }
        }
        self.panel = "";
        self.panel_focus = -1;
        self.ui.set(c"viewPanel", &false)?;
        self.ui.set(c"newPanel", &false)?;
        self.ui.paint();
        Ok(())
    }
    fn panel_readonly(&self) -> bool {
        self.is("locked") || !places::Capabilities::for_view(&self.view).create
    }
    fn root_first(&self) -> bool {
        (self.tree_focused && self.tree && !self.expanded) || self.panel_readonly()
    }
    // A click on the toolbar must leave the previous pane as the source
    // of the New command. Only the directory tree and the grid change it.
    pub(super) fn focus_pane(&mut self, msg: &MSG) {
        if !self.panel.is_empty()
            || self.modal_open()
            || self.settings
            || self.is("home")
            || self.expanded
        {
            return;
        }
        let (x, y) = self.pointer_xy(msg);
        if self.tree && self.bounds(c"directory").inside(x, y) {
            self.tree_focused = true;
        } else if self.bounds(c"grid").inside(x, y) {
            self.tree_focused = false;
        }
    }
    fn set_panel_focus(&mut self, next: i32) -> Result<()> {
        if self.panel_focus != next {
            self.panel_focus = next;
            self.ui.set(c"viewFocus", &next)?;
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
            }
        }
        Ok(())
    }
    fn activate_choice(&mut self, focus: i32) -> Result<()> {
        let Some(cmd) = choice(
            self.panel == "new",
            self.panel_readonly(),
            self.root_first(),
            focus,
        ) else {
            return Ok(());
        };
        self.close_panel()?;
        self.command(cmd)
    }
    pub(super) fn panel_input(&mut self, msg: &MSG) -> Result<bool> {
        let new = self.panel == "new";
        if self.panel == "volume" {
            match msg.message {
                WM_CANCELMODE | WM_SIZE | WM_KILLFOCUS => self.close_panel()?,
                WM_KEYDOWN | WM_SYSKEYDOWN if msg.wParam as u16 == VK_ESCAPE => {
                    self.close_panel()?;
                    return Ok(true);
                }
                WM_LBUTTONDOWN | WM_LBUTTONDBLCLK | WM_RBUTTONDOWN => {
                    let (x, y) = self.pointer_xy(msg);
                    if !self.bounds(c"volumeBox").inside(x, y) {
                        self.close_panel()?;
                        return Ok(true);
                    }
                    if self.bounds(c"volumeSize").inside(x, y) {
                        self.volume_choice = 6;
                        self.ui.set(c"volumeIndex", &6)?;
                    }
                }
                WM_MOUSEWHEEL | WM_MOUSEHWHEEL | WM_CONTEXTMENU => return Ok(true),
                _ => {}
            }
            return Ok(false);
        }
        match msg.message {
            WM_CANCELMODE | WM_SIZE | WM_KILLFOCUS => {
                self.close_panel()?;
                return Ok(false);
            }
            WM_KEYDOWN | WM_SYSKEYDOWN => {
                let key = msg.wParam as u16;
                match key {
                    VK_ESCAPE => self.close_panel()?,
                    VK_RETURN | VK_SPACE => {
                        if msg.lParam & (1 << 30) == 0 {
                            self.activate_choice(self.panel_focus)?;
                        }
                    }
                    _ => {
                        let shifted = key == VK_TAB && unsafe { GetKeyState(VK_SHIFT as i32) < 0 };
                        if let Some(next) = move_focus(
                            new,
                            self.panel_readonly(),
                            self.panel_focus,
                            self.mode,
                            key,
                            shifted,
                        ) {
                            self.set_panel_focus(next)?;
                        } else {
                            // Shift can be the first half of Shift+Tab.
                            if !matches!(key, VK_SHIFT | VK_LSHIFT | VK_RSHIFT) {
                                self.close_panel()?;
                                return Ok(false);
                            }
                        }
                    }
                }
                return Ok(true);
            }
            WM_MOUSEWHEEL | WM_MOUSEHWHEEL | WM_CONTEXTMENU | WM_MBUTTONDOWN | WM_MBUTTONUP
            | WM_RBUTTONUP => return Ok(true),
            WM_MOUSEMOVE | WM_LBUTTONDOWN | WM_LBUTTONDBLCLK | WM_RBUTTONDOWN => {
                let (x, y) = self.pointer_xy(msg);
                let rect = self.bounds(if new { c"newBox" } else { c"viewBox" });
                let inside = rect.inside(x, y);
                if msg.message != WM_MOUSEMOVE && !inside {
                    self.close_panel()?;
                    return Ok(true);
                }
                if msg.message == WM_RBUTTONDOWN {
                    return Ok(true);
                }
                let ids = if new { &CREATE[..] } else { &VIEWS[..] };
                let locked = new && self.panel_readonly();
                let hit =
                    |&i: &usize| inside && (!locked || i == 1) && self.bounds(ids[i]).inside(x, y);
                let current = self.panel_focus as usize;
                let focus = if current < ids.len() && hit(&current) {
                    self.panel_focus
                } else {
                    (0..ids.len()).find(hit).map_or(-1, |i| i as i32)
                };
                if msg.message == WM_MOUSEMOVE {
                    self.set_panel_focus(focus)?;
                    return Ok(new);
                }
                if focus >= 0 {
                    self.activate_choice(focus)?;
                    return Ok(true);
                }
                return Ok(new);
            }
            WM_LBUTTONUP if new => return Ok(true),
            _ => {}
        }
        Ok(false)
    }
}

use std::ffi::CStr;
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{
    GetKeyState, VK_DOWN, VK_ESCAPE, VK_LEFT, VK_LSHIFT, VK_RETURN, VK_RIGHT, VK_RSHIFT, VK_SHIFT,
    VK_SPACE, VK_TAB, VK_UP,
};

const CREATE: [&CStr; 13] = [
    c"newFolder",
    c"newArchive",
    c"newPeer",
    c"newType1",
    c"newType2",
    c"newType3",
    c"newType4",
    c"newType5",
    c"newType6",
    c"newType7",
    c"newType8",
    c"newType9",
    c"newType10",
];
const VIEWS: [&CStr; 4] = [c"viewCard0", c"viewCard1", c"viewCard2", c"viewCard3"];

fn move_focus(
    new: bool,
    locked: bool,
    focus: i32,
    mode: usize,
    key: u16,
    shift: bool,
) -> Option<i32> {
    if new {
        if !matches!(key, VK_UP | VK_DOWN | VK_TAB) {
            return None;
        }
        if locked {
            return Some(1);
        }
        let back = key == VK_UP || key == VK_TAB && shift;
        let next = if back { focus.max(0) - 1 } else { focus + 1 };
        return Some(next.rem_euclid(CREATE.len() as i32));
    }
    let start = if focus < 0 { mode.min(3) as i32 } else { focus };
    match key {
        VK_LEFT | VK_RIGHT => Some(start ^ 1),
        VK_UP | VK_DOWN => Some(start ^ 2),
        VK_TAB => Some((start + if shift { 3 } else { 1 }) % 4),
        _ => None,
    }
}

fn choice(new: bool, locked: bool, root_first: bool, focus: i32) -> Option<Command> {
    if !new {
        return (0..4).contains(&focus).then(|| Command {
            id: focus as usize,
            value: "mode".into(),
            ..Command::new("pref")
        });
    }
    if locked {
        return (focus == 1).then(|| Command::new("new"));
    }
    match focus {
        0 => Some(Command::new("newFolder")),
        1 | 2 => Some(Command::new(if (focus == 1) == root_first {
            "new"
        } else {
            "newFile"
        })),
        i if (3..CREATE.len() as i32).contains(&i) => Some(Command {
            id: (i - 2) as usize,
            ..Command::new("newFile")
        }),
        _ => None,
    }
}

impl Window {
    // Exercise the real UIX hit rectangles and key handlers in a hidden
    // window. All clicks below are client messages sent to this instance.
    pub(super) fn verify_picker(&mut self, out: &std::path::Path) -> Result<()> {
        let key = |app: &mut Self, vk: u16| -> Result<()> {
            let msg = MSG {
                hwnd: app.ui.hwnd,
                message: WM_KEYDOWN,
                wParam: vk as usize,
                ..MSG::default()
            };
            if !app.panel_input(&msg)? {
                return Err("菜单未接收键盘操作".into());
            }
            Ok(())
        };
        let point = |app: &Self, id: &CStr, message: u32| -> Result<MSG> {
            let rect = app.bounds(id);
            if rect.r <= rect.l || rect.b <= rect.t {
                return Err(format!("菜单目标没有大小 {id:?}").into());
            }
            let dpi = unsafe { (app.ui.api.window_dpi_scale)(app.ui.win) };
            let x = ((rect.l + rect.r) * 0.5 * dpi).round() as isize;
            let y = ((rect.t + rect.b) * 0.5 * dpi).round() as isize;
            Ok(MSG {
                hwnd: app.ui.hwnd,
                message,
                lParam: x | (y << 16),
                ..MSG::default()
            })
        };
        let mode = self.mode;
        let cfg = self.cfg.clone();
        self.menu(false)?;
        self.sync_motion()?;
        key(self, VK_RIGHT)?;
        if self.panel_focus != ((mode as i32) ^ 1) {
            return Err("视图菜单左右键定位失败".into());
        }
        std::thread::sleep(std::time::Duration::from_millis(555));
        self.shot(out, "view-picker")?;
        let click = point(self, c"viewSketch2", WM_LBUTTONDOWN)?;
        if !self.panel_input(&click)? || self.mode != 2 || !self.panel.is_empty() {
            return Err("视图示意图点击失败".into());
        }
        self.mode = mode;
        self.cfg = cfg;
        self.persist()?;
        self.apply_preferences()?;
        self.layout()?;
        self.ui.paint();
        self.focus_pane(&point(self, c"directory", WM_LBUTTONDOWN)?);
        self.menu(true)?;
        if !self.root_first() || self.panel_focus != 1 {
            return Err("新建菜单未跟随目录树焦点".into());
        }
        self.shot(out, "new-root")?;
        key(self, VK_ESCAPE)?;
        self.focus_pane(&point(self, c"grid", WM_LBUTTONDOWN)?);
        self.menu(true)?;
        if self.root_first() || self.panel_focus != 1 {
            return Err("新建菜单未跟随文件区焦点".into());
        }
        key(self, VK_DOWN)?;
        key(self, VK_DOWN)?;
        if self.panel_focus != 3 {
            return Err("新建菜单键盘选择失败".into());
        }
        self.shot(out, "new-picker")?;
        key(self, VK_ESCAPE)?;
        self.sync_motion()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn view_keys_use_the_visual_two_by_two_layout() {
        assert_eq!(move_focus(false, false, -1, 1, VK_DOWN, false), Some(3));
        assert_eq!(move_focus(false, false, 3, 0, VK_RIGHT, false), Some(2));
        assert_eq!(move_focus(false, false, 0, 0, VK_TAB, true), Some(3));
        assert_eq!(move_focus(false, false, 3, 0, VK_TAB, false), Some(0));
        assert!(choice(false, false, false, -1).is_none());
        assert_eq!(choice(false, false, false, 2).unwrap().id, 2);
    }
    #[test]
    fn create_respects_focus_and_read_only_state() {
        assert_eq!(choice(true, false, false, 1).unwrap().op, "newFile");
        assert_eq!(choice(true, false, true, 1).unwrap().op, "new");
        assert_eq!(choice(true, false, true, 2).unwrap().op, "newFile");
        assert_eq!(move_focus(true, false, -1, 0, VK_UP, false), Some(12));
        assert_eq!(choice(true, false, false, 12).unwrap().id, 10);
        assert_eq!(move_focus(true, true, 1, 0, VK_TAB, true), Some(1));
        assert_eq!(choice(true, true, false, 1).unwrap().op, "new");
        assert!(choice(true, true, true, 2).is_none());
    }
}
