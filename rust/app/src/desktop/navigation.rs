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

fn crumb_width(c: char) -> i32 {
    match c {
        c if c as u32 > 0xffff => 18,
        c if !c.is_ascii() => 13,
        c if "WM@%mw".contains(c) => 12,
        c if "ilI.,|: !".contains(c) => 5,
        _ => 8,
    }
}

fn fit_crumb(node: &mut Value, budget: i32) -> i32 {
    let name = node["name"].as_str().unwrap_or_default();
    let width: i32 = name.chars().map(crumb_width).sum();
    if width <= budget {
        return width;
    }
    // Retain both ends so archive extensions remain identifiable.
    let mut used = 14;
    let mut tail = name.len();
    for (i, c) in name.char_indices().rev() {
        if used + crumb_width(c) > budget / 3 + 14 {
            break;
        }
        used += crumb_width(c);
        tail = i;
    }
    let mut head = 0;
    for c in name[..tail].chars() {
        if used + crumb_width(c) > budget {
            break;
        }
        used += crumb_width(c);
        head += c.len_utf8();
    }
    node["name"] = Value::String(format!("{}…{}", &name[..head], &name[tail..]));
    used
}

fn fit_trail(nodes: &[Value], width: i32) -> Vec<Value> {
    let Some((root, rest)) = nodes.split_first() else {
        return vec![];
    };
    let width = (width - 20).max(120);
    let mut root = root.clone();
    let Some((last, middle)) = rest.split_last() else {
        fit_crumb(&mut root, width - 16);
        return vec![root];
    };
    let mut last = last.clone();
    let available = width - if middle.is_empty() { 40 } else { 84 };
    let natural: i32 = last["name"]
        .as_str()
        .unwrap_or_default()
        .chars()
        .map(crumb_width)
        .sum();
    let rw = fit_crumb(&mut root, (width / 3).max(available - natural));
    let lw = fit_crumb(&mut last, available - rw);
    let mut left = width - rw - lw - 48;
    let mut first = middle.len();
    for (i, node) in middle.iter().enumerate().rev() {
        let w = 30
            + node["name"]
                .as_str()
                .unwrap_or_default()
                .chars()
                .map(crumb_width)
                .sum::<i32>();
        if w + if i > 0 { 50 } else { 0 } > left {
            break;
        }
        left -= w;
        first = i;
    }
    let mut trail = vec![root];
    if first > 0 {
        trail.push(serde_json::json!({"name":"…","overflow":true,"path":""}));
    }
    trail.extend_from_slice(&middle[first..]);
    trail.push(last);
    trail
}

#[test]
fn compact_trail_preserves_navigation_and_file_suffix() {
    use serde_json::json;
    let mut nodes: Vec<Value> = [
        "Archive.zip",
        "分组 A",
        "素材",
        "2026.11",
        "2026.12",
        ".antigravity-ide",
    ]
    .iter()
    .enumerate()
    .map(|(i, name)| json!({"name": name, "path": i}))
    .collect();
    let short = fit_trail(&nodes, 300);
    assert_eq!(short[0], nodes[0]);
    assert_eq!(short[1]["overflow"], true);
    assert_eq!(short.last(), nodes.last());
    assert_eq!(fit_trail(&nodes, 1200), nodes);
    nodes[5]["name"] = json!(format!("{}文件夹", "叠卷📁".repeat(100)));
    let compact = fit_trail(&nodes, 420);
    let end = compact.last().unwrap();
    let name = end["name"].as_str().unwrap();
    assert!(name.contains('…') && name.ends_with("文件夹"));
    assert_eq!(end["path"], nodes[5]["path"]);
}

const NAVIGATE: u32 = WM_APP + 0x4c2;
const CHECK_PREVIEW_GRANTS: u32 = WM_APP + 0x4c4;
pub(super) const SYSTEM_APPEARANCE: u32 = WM_APP + 0x4c3;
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
    // Windows broadcasts these synchronously. Apply the new preference on
    // the next message-loop pass, after Core UI has handled the broadcast.
    if matches!(
        msg,
        WM_THEMECHANGED | WM_SETTINGCHANGE | WM_DWMCOLORIZATIONCOLORCHANGED
    ) {
        unsafe {
            PostMessageW(hwnd, SYSTEM_APPEARANCE, 0, 0);
        }
    }
    if msg == WM_ACTIVATEAPP && w != 0 {
        unsafe {
            PostMessageW(hwnd, CHECK_PREVIEW_GRANTS, 0, 0);
        }
    }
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
    pub(super) fn keyboard_input(&mut self, msg: &MSG) -> Result<bool> {
        if !matches!(
            msg.message,
            WM_KEYDOWN
                | WM_KEYUP
                | WM_SYSKEYDOWN
                | WM_SYSKEYUP
                | WM_LBUTTONDOWN
                | WM_RBUTTONDOWN
                | WM_NCLBUTTONDOWN
                | WM_MOUSEWHEEL
                | WM_ACTIVATEAPP
                | WM_KILLFOCUS
                | WM_CANCELMODE
        ) {
            return Ok(false);
        }
        let blocked = self.busy || self.modal_open() || !self.panel.is_empty();
        let flags = i32::from(down(VK_CONTROL))
            | (i32::from(down(VK_SHIFT)) << 1)
            | (i32::from(down(VK_MENU)) << 2)
            | (i32::from(blocked) << 3)
            | (i32::from(self.expanded) << 4)
            | (i32::from(self.panel == "view") << 5);
        match unsafe {
            (self.ui.api.foldarc_keyboard)(
                self.ui.win,
                self.ui.page,
                msg.message,
                msg.wParam,
                msg.lParam,
                flags,
            )
        } {
            0 if !blocked
                && msg.message == WM_SYSKEYDOWN
                && msg.wParam as u16 == VK_HOME
                && down(VK_MENU)
                && !down(VK_SHIFT)
                && !down(VK_CONTROL) =>
            {
                self.command(Command::new("home"))?
            }
            0 => return Ok(false),
            2 => unsafe {
                TranslateMessage(msg);
            },
            3 => self.command(Command::new("paneActivate"))?,
            _ => {}
        }
        Ok(true)
    }

    // Use the same column count as marquee hit testing. A resize can
    // change it between key presses and a final row can be incomplete.
    pub(super) fn location_key(&mut self, key: u16, range: bool) -> Result<bool> {
        let n = self.view["drives"].as_array().map_or(0, Vec::len);
        if n == 0 {
            return Ok(false);
        }
        if key == VK_ESCAPE && self.view["driveCount"].as_u64().unwrap_or_default() > 0 {
            self.select_locations(&Command::new("none"))?;
            return Ok(true);
        }
        let focus = self.view["locationFocus"]
            .as_u64()
            .map(|v| v as usize)
            .filter(|&i| i < n);
        let clip = self.bounds(c"driveScroll");
        let rect = self.child(c"driveScroll", "driveHit0");
        let cols = self.location_grid().columns as usize;
        let page = (((clip.b - clip.t) / (rect.b - rect.t).max(1.)).floor() as usize).max(1) * cols;
        let current = focus.unwrap_or(0);
        let to = match key {
            VK_HOME => 0,
            VK_END => n - 1,
            VK_LEFT => current.saturating_sub(1),
            VK_RIGHT => current + 1,
            VK_UP => current.saturating_sub(cols),
            VK_DOWN => current + cols,
            VK_PRIOR => current.saturating_sub(page),
            VK_NEXT => current + page,
            _ => return Ok(false),
        };
        let id = if focus.is_none() && key != VK_END {
            0
        } else {
            to.min(n - 1)
        };
        self.select_locations(&Command {
            id,
            range,
            ..Command::new("pickDrive")
        })?;
        let r = self.child(c"driveScroll", &format!("driveHit{id}"));
        let delta = if r.t < clip.t {
            r.t - clip.t
        } else {
            (r.b - clip.b).max(0.)
        };
        if delta != 0. {
            let top = (clip.t - self.bounds(c"driveArea").t + delta).max(0.);
            unsafe {
                (self.ui.api.debug_scroll_set)(self.ui.find(c"driveScroll"), top);
            }
            self.ui.paint();
        }
        Ok(true)
    }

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
    pub(super) fn caption_actions(&self) -> super::api::Rect {
        let mut gear = unsafe { (self.ui.api.widget_get_rect)(self.nav[0]) };
        let slots = if self.caption_open { 5. } else { 2. };
        gear.l = gear.r - slots * (gear.r - gear.l);
        gear
    }
    pub(super) fn caption_point(&mut self, x: f32, y: f32) -> Result<()> {
        let mut open = false;
        if (0.0..36.).contains(&y)
            && self.tab_strip_visible()
            && !self.modal_open()
            && self.tab_drag.is_none()
            && !self.pointer.dragging()
        {
            let gear = self.caption_actions();
            open = x >= gear.l && x < gear.r;
        }
        if open != self.caption_open {
            self.caption_open = open;
            self.ui.set(c"captionOpen", &open)?;
            self.sync_caption();
        }
        Ok(())
    }
    pub(super) fn sync_caption(&self) {
        let home = self.is("home");
        let work = self.is("workspace");
        let overlay = self.modal_open();
        let tabs = self.tab_strip_visible();
        let flags = [
            tabs,
            home,
            work,
            self.settings,
            overlay,
            self.dark,
            self.is("hasBook"),
            self.caption_open,
            self.is("local"),
        ];
        let locale = self.locale();
        let title = self
            .gallery
            .as_ref()
            .map_or_else(|| self.get("title"), |g| g.filename());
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
                if work && self.is("desk") || self.is("locationGrid") || self.is("ShelfTop") {
                    self.tr(title)
                } else {
                    title
                }
            )
        };
        self.ui.title(&title, tabs);
        for (&h, (op, _, text)) in self.nav.iter().zip(events::BUTTONS) {
            let on = !overlay
                && match op {
                    // While Settings covers the browser this slot restores its
                    // source, even inside a plug-in or release detail page.
                    "bench" => work == self.settings,
                    "manager" => work != self.settings,
                    "settings" => true,
                    "resume" => !self.settings && home && self.is("hasBook"),
                    _ => !tabs || self.caption_open,
                };
            let text = if self.settings && home && matches!(op, "bench" | "manager") {
                "首页"
            } else {
                text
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
    pub(super) fn size_trail(&self) -> Result<()> {
        let Some(nodes) = self.view["crumbs"].as_array() else {
            return Ok(());
        };
        let bounds = self.bounds(c"crumbSpace");
        let width = (bounds.r - bounds.l) as i32;
        self.ui.set(
            c"trail",
            &fit_trail(nodes, if width > 0 { width } else { 220 }),
        )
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
        if msg.message == CHECK_PREVIEW_GRANTS {
            if self.settings && matches!(self.section, 4 | 5) && self.refresh_preview_controls() {
                self.sync_plugins()?;
            }
            return Ok(true);
        }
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
            if msg.message == WM_MOUSEWHEEL && self.dialog.is_some() && !self.notice.is_empty() {
                let (x, y) = self.pointer_xy(msg);
                return Ok(!self.bounds(c"failureBody").inside(x, y));
            }
            return Ok(msg.message == WM_MOUSEWHEEL);
        }
        if !self.panel.is_empty() {
            return self.panel_input(msg);
        }
        if self.path_edit && matches!(msg.message, WM_LBUTTONDOWN | WM_RBUTTONDOWN) {
            let (x, y) = self.pointer_xy(msg);
            if ![c"addressSlot", c"goAddress"]
                .iter()
                .any(|key| self.bounds(key).inside(x, y))
            {
                self.end_path()?;
            }
        }
        if msg.message == WM_KEYDOWN
            && msg.wParam as u16 == VK_TAB
            && down(VK_CONTROL)
            && !down(VK_MENU)
            && !self.busy
            && self.tab_strip_visible()
        {
            self.command(Command::new(if down(VK_SHIFT) {
                "paneReverse"
            } else {
                "paneCycle"
            }))?;
            return Ok(true);
        }
        if msg.message == WM_KEYDOWN
            && down(VK_CONTROL)
            && !down(VK_SHIFT)
            && !down(VK_MENU)
            && !self.busy
            && self.tab_strip_visible()
            && (0x31..=0x39).contains(&msg.wParam)
        {
            let tabs = &self.view["panes"]["Items"];
            let i = if msg.wParam == 0x39 {
                tabs.as_array().map_or(0, |v| v.len().saturating_sub(1))
            } else {
                msg.wParam - 0x31
            };
            if let Some(id) = tabs[i]["ID"].as_u64() {
                self.command(Command {
                    id: id as usize,
                    ..Command::new("paneSelect")
                })?;
            }
            return Ok(true);
        }
        if msg.message == WM_SYSKEYDOWN && msg.wParam as u16 == VK_D && down(VK_MENU) {
            self.command(Command::new("location"))?;
            return Ok(true);
        }
        if msg.message == WM_KEYDOWN && !self.settings && !self.busy && !self.path_edit {
            let key = msg.wParam as u16;
            if self.reading.is_some() {
                match key {
                    VK_ESCAPE => self.close_reading()?,
                    VK_F3 => self.read_find(!down(VK_SHIFT))?,
                    0x46 if down(VK_CONTROL) => self.ui.focus(c"readQuery"),
                    _ => return Ok(false),
                }
                return Ok(true);
            }
            if self.expanded && self.can_read() && key == 0x46 && down(VK_CONTROL) {
                self.toggle_reading()?;
                return Ok(true);
            }
            if self.pdf.is_some()
                && matches!(key, VK_NEXT | VK_PRIOR)
                && (self.expanded || down(VK_CONTROL))
                && !events::in_text()
            {
                self.page_step(key == VK_NEXT, down(VK_CONTROL))?;
                return Ok(true);
            }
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
        if self.finder.pane
            && !down(VK_CONTROL)
            && !down(VK_MENU)
            && matches!(key, VK_UP | VK_DOWN | VK_HOME | VK_END | VK_PRIOR | VK_NEXT)
        {
            self.command(Command {
                id: key as usize,
                ..Command::new("lookupMove")
            })?;
            return Ok(true);
        }
        if key == VK_ESCAPE && self.expanded {
            self.command(Command::new("collapsePeek"))?;
            return Ok(true);
        }
        if self.expanded && !down(VK_CONTROL) && !down(VK_MENU) {
            let to = match key {
                VK_DELETE | VK_F2 => return Ok(true),
                VK_SPACE | VK_RETURN if msg.lParam & (1 << 30) != 0 => return Ok(true),
                VK_LEFT | VK_UP | VK_PRIOR => 0,
                VK_RIGHT | VK_DOWN | VK_NEXT => 1,
                VK_HOME => 2,
                VK_END => 3,
                0x52 if self.gallery.is_some() => {
                    self.rotate_photo()?;
                    return Ok(true);
                }
                _ => return Ok(false),
            };
            self.step_photo(to)?;
            return Ok(true);
        }
        if self.is("locationGrid") && !self.finder.pane && !down(VK_CONTROL) && !down(VK_MENU) {
            return self.location_key(key, down(VK_SHIFT));
        }
        if self.is("locationGrid") || self.is("desk") {
            return Ok(false);
        }
        if down(VK_CONTROL) || down(VK_MENU) || self.expanded {
            return Ok(false);
        }
        let files = self.bounds(c"files");
        let (cols, height) = self.virtual_geometry();
        let empty = self.index("count") == 0;
        let focus = self.index("focus");
        if self.is("canUp")
            && !down(VK_SHIFT)
            && ((key == VK_UP && focus < cols)
                || (key == VK_LEFT && self.mode >= 2 && focus == 0)
                || (empty && matches!(key, VK_HOME | VK_END | VK_DOWN)))
        {
            self.command(Command::new("selectParent"))?;
            return Ok(true);
        }
        if empty {
            return Ok(false);
        }
        let page = (((files.b - files.t) / height) as usize)
            .saturating_sub(1)
            .max(1)
            * cols;
        let step = match key {
            VK_HOME | VK_END => usize::MAX,
            VK_DOWN if self.view["focus"].is_null() && !self.is("parentPicked") => 1,
            VK_UP | VK_DOWN => cols,
            VK_LEFT | VK_RIGHT if self.mode >= 2 => 1,
            VK_NEXT | VK_PRIOR => page,
            _ => return Ok(false),
        };
        self.command(Command {
            id: step,
            range: down(VK_SHIFT),
            ..Command::new(if matches!(key, VK_HOME | VK_UP | VK_LEFT | VK_PRIOR) {
                "focusPrev"
            } else {
                "focusNext"
            })
        })?;
        Ok(true)
    }
}
