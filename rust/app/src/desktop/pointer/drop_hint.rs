//! A single hit test for the pointer badge and the eventual Shell drop.
//! Paths are only compared lexically while hovering. No directory probes.
use super::*;
use serde_json::json;

#[derive(PartialEq)]
pub(super) struct Hint {
    point: (i32, i32),
    viewport: (i32, i32),
    bounds: [i32; 4],
    text: String,
    blocked: bool,
}
enum Action {
    Transfer(PathBuf, Option<bool>),
    Shelf(String),
    Tree,
    Tab,
    Default,
    Ignore,
}
struct Destination {
    action: Action,
    rect: Rect,
}
fn transfer_mode(keys: u32) -> Option<bool> {
    if keys & 8 != 0 {
        Some(false)
    } else if keys & 4 != 0 {
        Some(true)
    } else {
        None
    }
}
fn clip(r: Rect, p: Rect) -> Rect {
    Rect {
        l: r.l.max(p.l),
        t: r.t.max(p.t),
        r: r.r.min(p.r),
        b: r.b.min(p.b),
    }
}
impl Window {
    // A hit on a virtual root must never fall through to the active folder.
    fn peer_drop(&self, (x, y): (f32, f32)) -> Option<(PathBuf, Rect)> {
        if !self.split_visible() {
            return None;
        }
        let panes = &self.view["panes"];
        let side = panes["PeerSide"].as_str()?;
        let panel = std::ffi::CString::new(format!("peer{side}")).ok()?;
        let area = self.bounds(&panel);
        if !area.inside(x, y) {
            return None;
        }
        let root = PathBuf::from(panes["PeerPath"].as_str().unwrap_or_default());
        let content = &panes["PeerView"];
        let collection = content["locationGrid"] == true;
        let (host, prefix, items) = if collection {
            ("peerDriveScroll", "peerDrive", &content["drives"])
        } else {
            (
                "peerScroll",
                if self.mode >= 2 {
                    "peerTile"
                } else {
                    "peerRow"
                },
                &panes["PeerRows"],
            )
        };
        let scroll = std::ffi::CString::new(format!("{host}{side}")).ok()?;
        let viewport = self.bounds(&scroll);
        if viewport.inside(x, y)
            && let Some(rows) = items.as_array()
        {
            let mut range = 0..rows.len();
            if !collection && self.mode < 2 && !rows.is_empty() {
                let first = self.child(&scroll, &format!("{prefix}{side}0"));
                let step = first.b - first.t;
                if step > 2. && y >= first.t {
                    let slot = ((y - first.t) / step) as usize;
                    range = slot..rows.len().min(slot.saturating_add(1));
                }
            }
            for slot in range {
                let row = &rows[slot];
                let item = self.child(&scroll, &format!("{prefix}{side}{slot}"));
                if !item.inside(x, y) {
                    continue;
                }
                let destination = if collection && row["Virtual"] != true {
                    row["path"].as_str().map(PathBuf::from)
                } else if !collection && row["Dir"] == true && root.is_absolute() {
                    row["Name"].as_str().map(|name| root.join(name))
                } else {
                    None
                };
                if let Some(path) = destination.filter(|p| p.is_absolute()) {
                    return Some((path, clip(item, viewport)));
                }
                break;
            }
        }
        Some((root, area))
    }

    pub(super) fn tab_drop_area(&self, x: f32, y: f32) -> Option<Rect> {
        if !self.tab_strip_visible() {
            return None;
        }
        let mut area = self.bounds(c"tabViewport");
        area.r = self.caption_actions().l;
        area.inside(x, y).then_some(area)
    }
    fn destination(
        &self,
        pos: (f32, f32),
        preview: Option<&Path>,
        paths: &[PathBuf],
        keys: u32,
        origin: Option<&str>,
    ) -> Destination {
        let (x, y) = pos;
        let zone = |action, rect| Destination { action, rect };
        let plain = |action| zone(action, Rect::default());
        if self.challenge.is_some() || self.settings || self.is("home") {
            return plain(Action::Default);
        }
        if let Some(area) = self.tab_drop_area(x, y) {
            return zone(
                if paths.len() <= 1
                    && self.view["panes"]["Items"]
                        .as_array()
                        .is_some_and(|v| v.len() < 8)
                {
                    Action::Tab
                } else {
                    Action::Ignore
                },
                area,
            );
        }
        let tree = self.tree && self.bounds(c"treeScroll").inside(x, y);
        let node = tree.then(|| self.hit_box("tree", x, y, false)).flatten();
        if let Some((row, rect)) = node
            && row["op"] == "shelf"
        {
            let id = row["path"].as_str().unwrap_or_default();
            if origin.and_then(|s| s.strip_prefix("shelf:")) == Some(id) {
                return plain(Action::Ignore);
            }
            return zone(
                Action::Shelf(id.into()),
                clip(rect, self.bounds(c"treeScroll")),
            );
        }
        if tree && self.is("workspace") {
            return zone(Action::Tree, self.bounds(c"treeScroll"));
        }
        if (self.is("archive") || self.is("ShelfTop"))
            && origin.is_some_and(|s| s == self.drag_origin())
        {
            return plain(Action::Ignore);
        }
        if self.is("local") && !self.is("ShelfTop") {
            let (dst, r) = if tree {
                let Some((row, r)) = node.filter(|(v, _)| v["op"] == "address") else {
                    return plain(Action::Ignore);
                };
                (
                    PathBuf::from(row["path"].as_str().unwrap_or_default()),
                    clip(r, self.bounds(c"treeScroll")),
                )
            } else if let Some(path) = preview
                && self.bounds(c"files").inside(x, y)
            {
                (path.to_owned(), self.bounds(c"files"))
            } else if let Some(peer) = self.peer_drop(pos) {
                peer
            } else if self.is("locationGrid") {
                let Some((row, r)) = self
                    .hit_box("drives", x, y, false)
                    .filter(|(r, _)| r["Virtual"] != true)
                else {
                    return plain(Action::Ignore);
                };
                (self.item_path(row), clip(r, self.bounds(c"driveScroll")))
            } else if let Some((row, r)) = self
                .hit_box("rows", x, y, false)
                .filter(|(v, _)| v["icon"] == "folder")
            {
                (self.item_path(row), clip(r, self.bounds(c"files")))
            } else {
                (PathBuf::from(self.get("target")), self.bounds(c"files"))
            };
            if !dst.is_absolute() || (!paths.is_empty() && same_location(paths, &dst)) {
                return plain(Action::Ignore);
            }
            return zone(Action::Transfer(dst, transfer_mode(keys)), r);
        }
        if tree {
            return zone(Action::Tree, self.bounds(c"treeScroll"));
        }
        if self.is("ShelfTop") {
            return zone(
                Action::Shelf(self.get("shelfID").into()),
                self.bounds(c"files"),
            );
        }
        zone(Action::Default, self.bounds(c"files"))
    }
    pub(super) fn route_drop(
        &mut self,
        p: ole::Packet,
        pos: (f32, f32),
        preview: Option<PathBuf>,
    ) -> Result<()> {
        let dst = self.destination(
            pos,
            preview.as_deref(),
            &p.paths,
            p.keys,
            p.origin.as_deref(),
        );
        match dst.action {
            Action::Tab => {
                if let [dir] = p.paths.as_slice() {
                    self.command(Command {
                        value: dir.to_string_lossy().into_owned(),
                        ..Command::new("paneFolder")
                    })
                } else {
                    Ok(())
                }
            }
            Action::Transfer(path, op) => {
                self.transfer_to(p.paths, path, op, self.peer_drop(pos).is_some())
            }
            Action::Shelf(value) => self.command(Command {
                paths: p.paths,
                value,
                ..Command::new("intoShelf")
            }),
            Action::Tree => self.command(Command {
                paths: p.paths,
                ..Command::new("treeDrop")
            }),
            Action::Default => self.dropped(p.paths),
            Action::Ignore => Ok(()),
        }
    }
    fn hint(&self, pos: (f32, f32), paths: &[PathBuf], keys: u32, origin: Option<&str>) -> Hint {
        let preview = self
            .pointer
            .peek
            .as_ref()
            .filter(|p| p.shown)
            .map(|p| p.path.as_path());
        let Destination { action, mut rect } = self.destination(pos, preview, paths, keys, origin);
        let lang = self.locale();
        let mut blocked = false;
        let (x, y) = pos;
        let text = if y < 36. && !matches!(action, Action::Tab) {
            let (op, target) = self.switch_target();
            rect = target;
            if !target.inside(x, y) {
                blocked = true;
                ["无法放在这里", "Cannot drop here", "ここには配置できません"][lang].into()
            } else if self.pointer.dwell.as_ref().is_some_and(|d| d.due.is_none()) {
                if self.is("workspace") {
                    ["放入工作台", "Add to workspace", "ワークスペースに追加"][lang].into()
                } else if self.is("locationGrid") {
                    blocked = true;
                    ["请选择文件夹", "Choose a folder", "フォルダーを選択"][lang].into()
                } else {
                    [
                        "放入当前目录",
                        "Drop in current folder",
                        "現在のフォルダーに配置",
                    ][lang]
                        .into()
                }
            } else if op == "bench" {
                [
                    "停留切换到文件工作台",
                    "Hold to switch to workspace",
                    "ワークスペースに切り替え",
                ][lang]
                    .into()
            } else {
                [
                    "停留切换到文件管理器",
                    "Hold to switch to files",
                    "ファイル管理に切り替え",
                ][lang]
                    .into()
            }
        } else {
            match action {
                Action::Transfer(path, mode) => {
                    let verb = match mode {
                        Some(false) => ["＋  复制到", "＋  Copy to", "＋  コピー先"],
                        Some(true) => ["→  移动到", "→  Move to", "→  移動先"],
                        None => ["复制或移动到", "Copy or move to", "コピーまたは移動先"],
                    }[lang];
                    format!(
                        "{verb}  {}",
                        path.file_name()
                            .unwrap_or(path.as_os_str())
                            .to_string_lossy()
                    )
                }
                Action::Shelf(id) => if id == "station" {
                    ["放入文件中转站", "Add to File Station", "中継所に追加"][lang]
                } else {
                    ["加入剪切板历史", "Add to clipboard history", "履歴に追加"][lang]
                }
                .into(),
                Action::Tab => {
                    ["在新标签页中打开", "Open in new tab", "新しいタブで開く"][lang].into()
                }
                Action::Tree => if paths.len() > 1 {
                    ["新建压缩包", "Create archive", "書庫を作成"][lang]
                } else {
                    ["放入文件工作台", "Add to workspace", "ワークスペースに追加"][lang]
                }
                .into(),
                Action::Default if self.settings && self.section == 5 => {
                    ["添加插件", "Add plugin", "プラグインを追加"][lang].into()
                }
                Action::Default if self.settings => {
                    blocked = true;
                    [
                        "请切换到插件页",
                        "Switch to Plugins",
                        "プラグインを開いてください",
                    ][lang]
                        .into()
                }
                Action::Default if self.is("archive") && !self.is("locked") => {
                    ["加入当前压缩包", "Add to archive", "書庫に追加"][lang].into()
                }
                Action::Default => [
                    "打开或新建压缩包",
                    "Open or create archive",
                    "開く、または書庫を作成",
                ][lang]
                    .into(),
                Action::Ignore => {
                    blocked = true;
                    ["无法放在这里", "Cannot drop here", "ここには配置できません"][lang].into()
                }
            }
        };
        let bounds = if blocked {
            [0; 4]
        } else {
            [
                rect.l.round() as i32,
                rect.t.round() as i32,
                (rect.r - rect.l).max(0.) as i32,
                (rect.b - rect.t).max(0.) as i32,
            ]
        };
        Hint {
            viewport: (self.width, self.height),
            point: (x.round() as i32, y.round() as i32),
            bounds,
            text,
            blocked,
        }
    }
    fn show_hint(&mut self, hint: Option<Hint>) -> Result<()> {
        if self.pointer.hint == hint {
            return Ok(());
        }
        let value = if let Some(ref h) = hint {
            let [left, top, w, height] = h.bounds;
            let (x, y) = h.point;
            let width = (h
                .text
                .chars()
                .take(48)
                .map(|c| if c.is_ascii() { 8 } else { 14 })
                .sum::<i32>()
                + 26)
                .clamp(112, 356)
                .min((self.width - 12).max(1));
            let tx = (x + 16).min(self.width - width - 6).max(6);
            let ty = (if y > 50 { y - 43 } else { y + 64 })
                .min(self.height - 38)
                .max(6);
            json!({"x":left,"y":top,"w":w,"h":height,"tx":tx,"ty":ty,"tw":width,"text":h.text,"bad":h.blocked})
        } else {
            json!({"w":0,"text":""})
        };
        self.ui.set(c"dragTip", &value)?;
        self.pointer.hint = hint;
        self.ui.paint();
        Ok(())
    }
    pub(super) fn update_drop_hint(&mut self) -> Result<()> {
        let hint = ole::hover(self.ui.hwnd)
            .filter(|_| {
                !self.modal_open()
                    && !self.expanded
                    && !self.busy
                    && self.pending.is_none()
                    && self.panel.is_empty()
            })
            .and_then(|(x, y)| self.drop_xy(x, y))
            .map(|pos| {
                ole::with_sources(self.ui.hwnd, |paths, keys, origin| {
                    self.hint(pos, paths, keys, origin)
                })
            });
        self.show_hint(hint)
    }
    pub(in crate::desktop) fn hint_at(&self, pos: (f32, f32)) -> bool {
        self.pointer
            .hint
            .as_ref()
            .is_some_and(|hint| hint.point == (pos.0.round() as i32, pos.1.round() as i32))
    }
    pub(in crate::desktop) fn verify_hint_state(
        &self,
        pos: (f32, f32),
        paths: &[PathBuf],
        keys: u32,
    ) -> bool {
        let expected = self.hint(pos, paths, keys, None);
        let badge = self.bounds(c"dropHint");
        !expected.blocked
            && self.pointer.hint.as_ref() == Some(&expected)
            && badge.l >= 0.
            && badge.t >= 0.
            && badge.r <= self.width as f32 + 1.
            && badge.b <= self.height as f32 + 1.
            && unsafe { (self.ui.api.debug_widget_is_visible)(self.ui.find(c"dropHint")) != 0 }
    }
    pub(in crate::desktop) fn drag_hint_visible(&self) -> bool {
        self.pointer.hint.is_some()
            || unsafe {
                (self.ui.api.debug_widget_is_visible)(self.ui.find(c"dropHint")) != 0
                    || (self.ui.api.debug_widget_is_visible)(self.ui.find(c"dropMark")) != 0
            }
    }
    pub(in crate::desktop) fn verify_scaled_hover(
        &mut self,
        out: &Path,
        dpi: usize,
        pos: (f32, f32),
    ) -> Result<()> {
        let dir = PathBuf::from(self.get("target"));
        let paths = [dir.join("Notes.txt")];
        let expected = dir.join("设计稿");
        let copied = expected.join("Notes.txt");
        if copied.try_exists()? {
            return Err("Existing DPI test destination".into());
        }
        let target = ole::Registration::register(self.ui.hwnd)?;
        target.cross_window(self, pos, &paths, out, Some(dpi))?;
        if self.drag_hint_visible() {
            return Err(format!("Drag hint survived drop at DPI {dpi}").into());
        }
        if Path::new(self.get("target")) != expected
            || std::fs::read(&copied)? != std::fs::read(&paths[0])?
        {
            return Err(format!("Incorrect copy destination or content at DPI {dpi}").into());
        }
        std::fs::remove_file(copied)?;
        self.click(c"parent", true)?;
        self.ui.paint();
        Ok(())
    }
    pub(in crate::desktop) fn verify_peer_drop(&self, place: &Path) -> Result<()> {
        let r = self.child(c"peerScrollRight", "peerRowRight0");
        let pos = (r.l + 10., (r.t + r.b) / 2.);
        for (keys, mode) in [(8, Some(false)), (4, Some(true)), (0, None)] {
            let hit = self.destination(pos, None, &[place.join("Notes.txt")], keys, None);
            if !matches!(hit.action, Action::Transfer(p, op) if p == place.join("设计稿") && op == mode)
            {
                return Err(format!("并排窗格拖放目标异常 {r:?}").into());
            }
        }
        Ok(())
    }

    pub(in crate::desktop) fn verify_drop_hint(
        &mut self,
        out: &Path,
        target: &ole::Registration,
    ) -> Result<()> {
        self.ui.paint();
        let folder = self.view["rows"]
            .as_array()
            .and_then(|rows| rows.iter().find(|r| r["name"] == "设计稿"))
            .ok_or("拖入目标缺失")?;
        let r = self.child(c"files", &format!("hit{}", folder["id"]));
        let pos = (r.l + 120., (r.t + r.b) / 2.);
        let dir = PathBuf::from(self.get("target"));
        let paths = [dir.join("Notes.txt")];
        for (keys, mode) in [(8, Some(false)), (4, Some(true)), (0, None)] {
            let dst = self.destination(pos, None, &paths, keys, None);
            if !matches!(dst.action,Action::Transfer(ref p,op) if p==&dir.join("设计稿") && op==mode)
            {
                return Err(format!(
                    "拖入文件夹目标或操作有误 {dir:?} {pos:?} {r:?} {:?}",
                    self.hit("rows", pos.0, pos.1, false)
                )
                .into());
            }
        }
        let copy = dir.join("设计稿").join("Notes.txt");
        if copy.try_exists()? {
            return Err("拖入测试目标已存在".into());
        }
        target.verify_folder_drop(self, pos, &paths, out)?;
        if self.pointer.hint.is_some() || std::fs::read(&copy)? != std::fs::read(&paths[0])? {
            return Err("松手后提示未清除或复制内容有误".into());
        }
        if Path::new(self.get("target")) != dir.join("设计稿") {
            return Err("复制完成后未定位到目标文件夹".into());
        }
        std::fs::remove_file(&copy)?;
        self.click(c"parent", true)?;
        self.ui.paint();
        let denied = self.hint(pos, &[dir.join("设计稿")], 4, None);
        if !denied.blocked {
            return Err("递归拖放未拦截".into());
        }
        self.show_hint(Some(denied))?;
        self.update_drop_hint()?;
        if self.pointer.hint.is_some() {
            return Err("拖放提示未清除".into());
        }
        Ok(())
    }
}
