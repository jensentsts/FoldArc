//! Expand only requested folders. Never enumerate a drive or follow links
//! from a mouse-move handler. Keep slow devices off the UI and session threads.
use super::*;
use serde_json::json;
use std::{
    collections::{HashMap, HashSet},
    path::{Path, PathBuf},
    sync::mpsc,
};
const MAX_VISIBLE: usize = 200;
type Children = Vec<PathBuf>;
type Enumerator = (mpsc::SyncSender<(PathBuf, bool)>, mpsc::Receiver<Outcome>);
type Outcome = (PathBuf, std::io::Result<Children>);

#[derive(Default)]
pub(super) struct Sidebar {
    base: Vec<Value>,
    current: PathBuf,
    cache: HashMap<PathBuf, Children>,
    opened: HashSet<PathBuf>,
    folded: HashSet<PathBuf>,
    loading: HashSet<PathBuf>,
    worker: Option<Enumerator>,
}

fn children(dir: &Path) -> std::io::Result<Children> {
    use std::os::windows::fs::MetadataExt;
    let mut list = Vec::new();
    for entry in std::fs::read_dir(dir)?.take(8192).flatten() {
        let Ok(meta) = entry.metadata() else { continue };
        if meta.is_dir() && meta.file_attributes() & (2 | 4 | 1024) == 0 {
            list.push(entry.path());
            if list.len() == 512 {
                break;
            }
        }
    }
    list.sort_by_cached_key(|p| {
        p.file_name()
            .unwrap_or_default()
            .to_string_lossy()
            .to_lowercase()
    });
    Ok(list)
}
impl Sidebar {
    fn request(&mut self, dir: PathBuf, hwnd: usize, automatic: bool) -> Result<()> {
        if self.loading.contains(&dir) {
            return Ok(());
        }
        if self.worker.is_none() {
            let (tx, rx) = mpsc::sync_channel::<(PathBuf, bool)>(8);
            let (response, answers) = mpsc::channel();
            std::thread::Builder::new()
                .name("folder-tree".into())
                .spawn(move || {
                    while let Ok((dir, automatic)) = rx.recv() {
                        let fixed = || {
                            dir.ancestors().last().is_some_and(|root| {
                                let path = root.as_os_str().to_string_lossy();
                                path.len() == 3
                                    && unsafe {
                                        windows_sys::Win32::Storage::FileSystem::GetDriveTypeW(
                                            wide(&path).as_ptr(),
                                        )
                                    } == 3
                            })
                        };
                        let list = if automatic && !fixed() {
                            Err(std::io::ErrorKind::Unsupported.into())
                        } else {
                            children(&dir)
                        };
                        if response.send((dir, list)).is_err() {
                            break;
                        }
                        unsafe {
                            PostMessageW(hwnd as _, worker::WAKE, 0, 0);
                        }
                    }
                })?;
            self.worker = Some((tx, answers));
        }
        if let Some((tx, _)) = &self.worker {
            tx.try_send((dir.clone(), automatic))
                .map_err(|_| "正在读取目录，请稍后重试")?;
            self.loading.insert(dir);
        }
        Ok(())
    }
    fn expand(&self, mut row: Value, out: &mut Vec<Value>, depth: usize) {
        let p = PathBuf::from(row["path"].as_str().unwrap_or_default());
        let active = self.current == p;
        let on_route = self.current.starts_with(&p);
        let mut kids = self.cache.get(&p).cloned().unwrap_or_default();
        let next = self
            .current
            .strip_prefix(&p)
            .ok()
            .and_then(|s| s.iter().next())
            .map(|part| p.join(part));
        if let Some(child) = &next
            && !kids.contains(child)
        {
            kids.push(child.clone())
        }
        let branch = depth < 48 && (!kids.is_empty() || !self.cache.contains_key(&p));
        let opened = branch && !self.folded.contains(&p) && (on_route || self.opened.contains(&p));
        row["branch"] = json!(branch);
        row["open"] = json!(opened);
        row["active"] = json!(active);
        row["indent"] = json!(format!("indent{}", depth.min(8)));
        out.push(row);
        if !opened {
            return;
        }
        for path in kids {
            if out.len() >= MAX_VISIBLE && Some(&path) != next.as_ref() {
                continue;
            }
            let Some(name) = path.file_name() else {
                continue;
            };
            let child = json!({"name":name.to_string_lossy(),"path":path.to_string_lossy(),"icon":"folder","op":"address","id":out.len(),"child":true});
            self.expand(child, out, depth + 1);
        }
    }
    fn render(&self, collapsed: bool) -> Value {
        let mut out = Vec::new();
        for row in &self.base {
            match row["icon"].as_str() {
                Some("pc") => {
                    out.push(json!({"op":"bin","id":0,"name":"回收站","icon":"trash","path":"","indent":""}));
                    let mut pc = row.clone();
                    pc["open"] = json!(!collapsed);
                    out.push(pc);
                }
                Some("drive") => self.expand(row.clone(), &mut out, 1),
                _ => out.push(row.clone()),
            }
        }
        Value::Array(out)
    }
    fn remember(&mut self, dir: PathBuf, items: Children) {
        if self.cache.len() >= 48 && !self.cache.contains_key(&dir) {
            self.cache.retain(|p, _| self.current.starts_with(p));
            if self.cache.len() >= 48 {
                self.cache.clear();
            }
            self.opened.retain(|p| self.cache.contains_key(p));
            self.folded.retain(|p| self.cache.contains_key(p));
        }
        self.cache.insert(dir, items);
    }
}

impl Window {
    fn manager_tree(&self) -> bool {
        self.is("local") && !self.is("workspace") && !self.is("ShelfTop")
    }
    pub(super) fn update_sidebar(&mut self, changed: bool, op: &str) -> Result<()> {
        if changed && self.collapsed {
            self.collapsed = false;
            self.ui.set(c"collapsed", &false)?;
        }
        if !self.manager_tree() {
            return Ok(());
        }
        let current = PathBuf::from(self.get("target"));
        let model = &mut self.sidebar;
        model.base = self.view["tree"]
            .as_array()
            .into_iter()
            .flatten()
            .filter(|n| n["child"] != true)
            .cloned()
            .collect();
        if changed || model.current != current {
            model.folded.retain(|path| !current.starts_with(path));
            model.current = current.clone();
        }
        if current.is_absolute() && self.view["query"] == "" && self.view["page"] == 0 {
            let folders = self.view["rows"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|r| r["icon"] == "folder")
                .filter_map(|r| r["name"].as_str())
                .map(|name| current.join(name))
                .collect();
            model.remember(current.clone(), folders);
        }
        if self.live && self.tree && current.is_absolute() && (changed || op == "refresh") {
            // Only read previously unseen parents of local fixed drives.
            for parent in current.ancestors().skip(1).take(4) {
                if !model.cache.contains_key(parent)
                    || op == "refresh" && Some(parent) == current.parent()
                {
                    let _ = model.request(parent.to_owned(), self.ui.hwnd as usize, true);
                }
            }
        }
        self.view["tree"] = model.render(self.collapsed);
        Ok(())
    }
    fn sync_sidebar(&mut self, follow: bool) -> Result<()> {
        if !self.manager_tree() {
            return Ok(());
        }
        self.view["tree"] = self.sidebar.render(self.collapsed);
        self.workers.icons.decorate(&mut self.view);
        self.ui.set(c"v", &self.view)?;
        self.ui.paint();
        if follow {
            self.follow_tree();
        }
        Ok(())
    }
    pub(super) fn poll_sidebar(&mut self) -> Result<()> {
        if self.sidebar.loading.is_empty()
            || self.pointer.dragging()
            || self.modal_open()
            || self.settings
            || self.busy
            || ole::hover(self.ui.hwnd).is_some()
        {
            return Ok(());
        }
        let mut changed = false;
        while let Some((dir, items)) = self
            .sidebar
            .worker
            .as_ref()
            .and_then(|(_, rx)| rx.try_recv().ok())
        {
            self.sidebar.loading.remove(&dir);
            match items {
                Ok(items) => {
                    changed |= self.sidebar.current.starts_with(&dir)
                        || self.sidebar.opened.contains(&dir);
                    self.sidebar.remember(dir, items);
                }
                Err(err) if self.sidebar.opened.remove(&dir) => {
                    self.notice(&format!("无法展开 {} · {err}", dir.display()))?;
                    changed = true;
                }
                Err(_) => {}
            }
        }
        if changed {
            self.sync_sidebar(true)?;
        }
        Ok(())
    }
    pub(super) fn follow_tree(&self) {
        if !self.tree || self.collapsed || self.settings || self.expanded {
            return;
        }
        let Some(i) = self.view["tree"]
            .as_array()
            .and_then(|items| items.iter().rposition(|r| r["active"] == true))
        else {
            return;
        };
        self.ui.paint();
        let area = self.bounds(c"treeScroll");
        let sel = self.child(c"treeScroll", &format!("nodeHit{i}"));
        if area.b <= area.t || sel.b <= sel.t || (sel.t >= area.t && sel.b + 32. <= area.b) {
            return;
        }
        let y = ((i as f32) * 32. + 7. - (area.b - area.t) * 0.48).max(0.);
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"treeScroll"), y);
        }
        self.ui.paint();
    }
    pub(super) fn verify_sidebar(&mut self, out: &Path) -> Result<()> {
        let address = self.get("target").to_owned();
        let locate = |w: &Window, name: &str| -> Result<usize> {
            w.view["tree"]
                .as_array()
                .and_then(|rows| rows.iter().position(|n| n["name"] == name))
                .ok_or_else(|| format!("目录树缺少 {name}").into())
        };
        let i = locate(self, "Sample")?;
        let area = self.bounds(c"treeScroll");
        let row = self.child(c"treeScroll", &format!("nodeHit{i}"));
        if row.b > area.b + 1. || row.t < area.t - 1. {
            return Err(format!("导航树没有跟随当前目录 {row:?} {area:?}").into());
        }
        locate(self, "设计稿")?;
        locate(self, "回收站")?;
        let toggle = std::ffi::CString::new(format!("foldHit{i}"))?;
        self.click(&toggle, false)?;
        if locate(self, "设计稿").is_ok() || self.get("target") != address {
            return Err("折叠目录影响导航".into());
        }
        self.click(&toggle, false)?;
        let start = std::time::Instant::now();
        while !self.sidebar.loading.is_empty() {
            self.wait_ready()?;
            if start.elapsed() > std::time::Duration::from_secs(3) {
                return Err("目录展开超时".into());
            }
            std::thread::yield_now();
        }
        locate(self, "设计稿")?;
        self.shot(out, "tree-focus")?;
        Ok(())
    }
    pub(super) fn fold_tree(&mut self, index: usize) -> Result<()> {
        let row = &self.view["tree"][index];
        if row["branch"] != true {
            return Ok(());
        }
        let id = row["id"].as_u64().unwrap_or_default() as usize;
        match row["op"].as_str() {
            Some("computer") => self.command(Command::new("collapse")),
            Some("switch") if row["focused"] != true => self.command(Command {
                id,
                ..Command::new("switch")
            }),
            Some("switch" | "enter") => self.command(Command {
                id,
                value: if row["tab"] == true { "root" } else { "member" }.to_string(),
                ..Command::new("branch")
            }),
            Some("address") => {
                let path = PathBuf::from(row["path"].as_str().unwrap_or_default());
                if !path.is_absolute() {
                    return Ok(());
                }
                if row["open"] == true {
                    self.sidebar.opened.remove(&path);
                    self.sidebar.folded.insert(path);
                } else {
                    self.sidebar
                        .request(path.clone(), self.ui.hwnd as usize, false)?;
                    self.sidebar.folded.remove(&path);
                    self.sidebar.opened.insert(path);
                }
                self.sync_sidebar(false)
            }
            _ => Ok(()),
        }
    }
}
