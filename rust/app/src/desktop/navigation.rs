//! One history action per physical click. Some mouse drivers send
//! WM_APPCOMMAND synchronously and bypass GetMessage altogether.
use super::*;
use windows_sys::Win32::{
    Foundation::HWND,
    UI::{
        Input::KeyboardAndMouse::*,
        Shell::{DefSubclassProc, RemoveWindowSubclass, SetWindowSubclass},
    },
};

const NAVIGATE: u32 = WM_APP + 0x4c2;
const SUBCLASS: usize = 0x464e;
pub(super) struct AppCommands(HWND);
impl AppCommands {
    pub fn listen(hwnd: HWND) -> Self {
        unsafe {
            SetWindowSubclass(hwnd, Some(commands), SUBCLASS, 0);
        }
        Self(hwnd)
    }
}
impl Drop for AppCommands {
    fn drop(&mut self) {
        unsafe {
            RemoveWindowSubclass(self.0, Some(commands), SUBCLASS);
        }
    }
}
unsafe extern "system" fn commands(
    hwnd: HWND,
    msg: u32,
    w: usize,
    l: isize,
    _id: usize,
    _data: usize,
) -> isize {
    if msg == WM_APPCOMMAND {
        let button = ((l >> 16) & 0xfff) as usize;
        if matches!(button, 1 | 2) {
            unsafe {
                PostMessageW(hwnd, NAVIGATE, button, 0);
            }
            return 1;
        }
    }
    unsafe { DefSubclassProc(hwnd, msg, w, l) }
}
fn history_input(msg: &MSG) -> Option<&'static str> {
    let button = match msg.message {
        WM_XBUTTONDOWN | WM_XBUTTONDBLCLK | WM_XBUTTONUP => {
            let button = (msg.wParam >> 16) & 0xffff;
            if msg.message != WM_XBUTTONUP {
                return matches!(button, 1 | 2).then_some("");
            }
            button
        }
        NAVIGATE => msg.wParam,
        WM_KEYDOWN | WM_SYSKEYDOWN => match msg.wParam as u16 {
            VK_BROWSER_BACK => 1,
            VK_BROWSER_FORWARD => 2,
            v @ (VK_LEFT | VK_RIGHT) if msg.lParam & (1 << 29) != 0 || down(VK_MENU) => {
                if v == VK_LEFT { 1 } else { 2 }
            }
            _ => return None,
        },
        _ => return None,
    };
    match button {
        1 => Some("back"),
        2 => Some("forward"),
        _ => None,
    }
}
fn down(vk: u16) -> bool {
    unsafe { GetKeyState(vk as i32) < 0 }
}
impl Window {
    pub(super) fn modal_open(&self) -> bool {
        self.dialog.is_some() || self.challenge.is_some() || self.editing
    }
    pub(super) fn locale(&self) -> usize {
        self.cfg["Language"].as_u64().unwrap_or_default().min(2) as usize
    }
    pub(super) fn tr<'a>(&self, text: &'a str) -> &'a str {
        let locale = self.locale();
        if locale != 0 {
            for line in include_str!("../../../../src/ui/languages.txt").lines() {
                if let Some((zh, rest)) = line.split_once('|')
                    && zh == text
                {
                    return rest
                        .split('|')
                        .nth(locale - 1)
                        .filter(|s| !s.is_empty())
                        .unwrap_or(text);
                }
            }
        }
        text
    }
    pub(super) fn sync_caption(&self) {
        let home = self.is("home");
        let work = self.is("workspace");
        let overlay = self.modal_open();
        let flags = [
            home,
            work,
            self.settings,
            overlay,
            self.dark,
            self.is("hasBook"),
            self.is("canForward"),
            self.is("canBack"),
            self.is("local"),
        ];
        let locale = self.locale();
        let title = self.get("title");
        let key = format!("{flags:?}{locale}{title}");
        if *self.caption_state.borrow() == key {
            return;
        }
        self.caption_state.replace(key);
        let app = if locale == 0 { "叠卷" } else { "FoldArc" };
        let title = if self.settings {
            format!("{}   ·   {app}", self.tr("设置"))
        } else if home {
            if locale == 0 {
                "叠卷   ·   FoldArc".into()
            } else {
                app.into()
            }
        } else {
            format!(
                "{}    —    {app}",
                if work && self.is("desk") || self.is("computer") || self.is("ShelfTop") {
                    self.tr(title)
                } else {
                    title
                }
            )
        };
        self.ui.title(&title);
        for (&h, (op, _, text)) in self.nav.iter().zip(events::BUTTONS) {
            let on = !overlay
                && match op {
                    "theme" => true,
                    _ if self.settings => false,
                    "home" | "captionOpen" => !home,
                    "bench" => !work,
                    "manager" => work,
                    "resume" => home && self.is("hasBook"),
                    "back" => home && self.is("canBack"),
                    "forward" => home && self.is("canForward"),
                    _ => true,
                };
            let mut tip = self.tr(text).to_owned();
            if op == "captionOpen" {
                tip.push_str("  Ctrl+O");
            }
            unsafe {
                (self.ui.api.widget_set_tooltip)(h, wide(&tip).as_ptr());
                (self.ui.api.widget_set_visible)(h, i32::from(on));
            }
        }
        self.ui.paint();
    }
    pub(super) fn end_path(&mut self) -> Result<()> {
        self.path_edit = false;
        self.ui.set(c"editingPath", &false)?;
        self.ui.set(c"address", &self.view["address"])?;
        unsafe {
            (self.ui.api.window_focus_widget)(self.ui.win, 0);
        }
        Ok(())
    }
    pub(super) fn parents_menu(&mut self) -> Result<()> {
        let Some(crumbs) = self.view["crumbs"].as_array() else {
            return Ok(());
        };
        let items: Vec<_> = crumbs.iter().rev().skip(1).collect();
        let labels: Vec<_> = items
            .iter()
            .map(|x| x["name"].as_str().unwrap_or_default().replace('&', "&&"))
            .collect();
        let n = shell::menu(
            self.ui.hwnd,
            &labels.iter().map(|s| s.as_str()).collect::<Vec<_>>(),
        );
        if let Some(item) = items.get(n.wrapping_sub(1)) {
            let path = item["path"].as_str().unwrap_or_default().to_string();
            return self.command(Command {
                value: path,
                ..Command::new("address")
            });
        }
        Ok(())
    }
    pub(super) fn route_navigation(&mut self, msg: &MSG) -> Result<bool> {
        if let Some(op) = history_input(msg) {
            if !op.is_empty() && !self.modal_open() && !self.busy && !self.pointer.dragging() {
                if !self.panel.is_empty() {
                    self.close_panel()?;
                } else if self.path_edit {
                    self.end_path()?;
                } else {
                    self.command(Command::new(op))?;
                }
            }
            return Ok(true);
        }
        if self.modal_open() {
            if msg.message == WM_KEYDOWN && self.dialog.is_some() && msg.wParam as u16 == VK_RETURN
            {
                if self.dialog.as_ref().is_some_and(|d| !d.destructive)
                    && msg.lParam & (1 << 30) == 0
                {
                    self.command(Command {
                        id: 1,
                        ..Command::new("answer")
                    })?;
                }
                return Ok(true);
            }
            return Ok(msg.message == WM_MOUSEWHEEL);
        }
        if !self.panel.is_empty() {
            return self.panel_input(msg);
        }
        if self.path_edit && matches!(msg.message, WM_LBUTTONDOWN | WM_RBUTTONDOWN) {
            let (x, y) = self.local_xy(msg.pt.x, msg.pt.y);
            if ![c"addressSlot", c"goAddress"]
                .iter()
                .any(|key| self.bounds(key).inside(x, y))
            {
                self.end_path()?;
            }
        }
        if msg.message == WM_SYSKEYDOWN && msg.wParam as u16 == VK_D && down(VK_MENU) {
            self.command(Command::new("location"))?;
            return Ok(true);
        }
        if msg.message != WM_KEYDOWN
            || self.settings
            || self.is("home")
            || events::in_text()
            || self.path_edit
            || self.busy
        {
            return Ok(false);
        }
        let key = msg.wParam as u16;
        if key == VK_ESCAPE && self.expanded {
            self.command(Command::new("collapsePeek"))?;
            return Ok(true);
        }
        if self.is("computer") || self.is("desk") {
            return Ok(false);
        }
        let Some(rows) = self.view["rows"].as_array().filter(|r| !r.is_empty()) else {
            return Ok(false);
        };
        let selected = rows.iter().rposition(|r| r["selected"] == true);
        let step = if self.mode >= 2 {
            let tile = if self.mode == 3 { 158. } else { 114. };
            let area = self.bounds(c"files");
            (((area.r - area.l - 16.) / tile) as usize).max(1)
        } else {
            1
        };
        let last = rows.len() - 1;
        let index = match key {
            VK_HOME => 0,
            VK_END => last,
            VK_UP => selected.map_or(last, |i| i.saturating_sub(step)),
            VK_DOWN => selected.map_or(0, |i| (i + step).min(last)),
            VK_LEFT if self.mode >= 2 => selected.map_or(last, |i| i.saturating_sub(1)),
            VK_RIGHT if self.mode >= 2 => selected.map_or(0, |i| (i + 1).min(last)),
            VK_NEXT | VK_PRIOR => {
                let page = self.view["page"].as_u64().unwrap_or_default() as usize;
                let total = self.view["pages"].as_u64().unwrap_or_default() as usize;
                let next = if key == VK_NEXT {
                    (page + 1).min(total.saturating_sub(1))
                } else {
                    page.saturating_sub(1)
                };
                if next != page {
                    self.command(Command {
                        id: next,
                        ..Command::new("page")
                    })?;
                }
                return Ok(true);
            }
            _ => return Ok(false),
        };
        if let Some(id) = rows[index]["id"].as_u64() {
            self.command(Command {
                id: id as usize,
                range: down(VK_SHIFT),
                ..Command::new("select")
            })?;
        }
        Ok(true)
    }
}
