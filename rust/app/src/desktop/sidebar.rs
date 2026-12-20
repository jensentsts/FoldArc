//! Expand only requested folders. Never enumerate a drive or follow links
//! from a mouse-move handler. Keep slow devices off the UI and session threads.
use super::*;
use foldarc::session::tree::{MAX_ROWS, PAGE, window};
use serde_json::json;
use std::{
    collections::{HashMap, HashSet},
    path::{Path, PathBuf},
    sync::mpsc,
};
type Children = std::sync::Arc<Vec<PathBuf>>;
type Enumerator = (mpsc::SyncSender<(PathBuf, bool)>, mpsc::Receiver<Outcome>);
type Outcome = (PathBuf, std::io::Result<Children>);

#[derive(Default)]
pub(super) struct Sidebar {
    base: Vec<Value>,
    extra: usize,
    limits: HashMap<PathBuf, usize>,
    pin: Option<usize>,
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
    for entry in std::fs::read_dir(dir)?.flatten() {
        let Ok(meta) = entry.metadata() else { continue };
        if meta.is_dir() && meta.file_attributes() & (2 | 4 | 1024) == 0 {
            list.push(entry.path());
            if list.len() == 100_000 {
                break;
            }
        }
    }
    list.sort_unstable_by(|a, b| {
        let a = a.file_name().unwrap_or_default().to_string_lossy();
        let b = b.file_name().unwrap_or_default().to_string_lossy();
        foldarc_core::natural(a.as_bytes(), b.as_bytes())
    });
    Ok(std::sync::Arc::new(list))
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
    fn expand(&self, root: Value, out: &mut Vec<Value>, left: &mut usize, more: &mut bool) {
        // Depth-first traversal without recursing on the UI thread. Only
        // materialize rows as they become visible, not every cached child.
        let mut stack = Vec::new();
        let mut row = root;
        let mut depth = usize::from(self.pin.is_none());
        loop {
            let p = PathBuf::from(row["path"].as_str().unwrap_or_default());
            let on_route = self.current.starts_with(&p);
            let kids = self.cache.get(&p).map_or(&[][..], |v| v.as_slice());
            let next = self
                .current
                .strip_prefix(&p)
                .ok()
                .and_then(|s| s.iter().next())
                .map(|part| p.join(part));
            let branch = next.is_some() || !kids.is_empty() || !self.cache.contains_key(&p);
            let opened =
                branch && !self.folded.contains(&p) && (on_route || self.opened.contains(&p));
            row["branch"] = json!(branch);
            row["open"] = json!(opened);
            row["active"] = json!(self.current == p);
            if depth > 0 {
                row["indent"] = json!(format!("indent{}", depth.min(8)));
            }
            out.push(row);
            if opened {
                let focus = next
                    .as_ref()
                    .map(|path| kids.iter().position(|d| d == path).unwrap_or(kids.len()));
                let len = kids.len() + usize::from(focus == Some(kids.len()));
                let limit = self.limits.get(&p).copied().unwrap_or(PAGE);
                let range = window(len, focus, (*left).min(limit));
                *more |= range.len() < len;
                stack.push((kids, range, focus, next, depth + 1));
            }
            loop {
                let Some((kids, range, focus, next, level)) = stack.last_mut() else {
                    return;
                };
                if *left == 0 && range.start < range.end {
                    if let Some(pos) = focus.filter(|pos| range.contains(pos)) {
                        *more |= range.len() > 1;
                        *range = pos..pos + 1;
                    } else {
                        *more = true;
                        *range = 0..0;
                    }
                }
                let Some(i) = range.next() else {
                    stack.pop();
                    continue;
                };
                let Some(path) = kids.get(i).or(next.as_ref()) else {
                    continue;
                };
                let Some(name) = path.file_name() else {
                    continue;
                };
                *left = left.saturating_sub(1);
                depth = *level;
                let op = if self.pin.is_some() {
                    "pinnedDir"
                } else {
                    "address"
                };
                row = json!({"name":name.to_string_lossy(),"path":path.to_string_lossy(),
                    "branchPath":path.to_string_lossy(),"icon":"folder","op":op,
                    "id":self.pin.unwrap_or(out.len()),"child":true});
                break;
            }
        }
    }
    fn render(&self, collapsed: bool, view: &mut Value) {
        let mut out = Vec::new();
        let mut left = PAGE + self.extra;
        let mut more = false;
        for row in &self.base {
            match row["icon"].as_str() {
                _ if row["op"] == "systemLocation" => {
                    out.push(json!({"op":"bin","id":0,"name":"回收站","icon":"trash","path":"","indent":""}));
                    let mut multi_root = row.clone();
                    multi_root["open"] = json!(!collapsed);
                    out.push(multi_root);
                }
                Some("drive") => self.expand(row.clone(), &mut out, &mut left, &mut more),
                Some("folder") if self.pin.is_some() && row["focused"] == true => {
                    self.expand(row.clone(), &mut out, &mut left, &mut more)
                }
                _ => out.push(row.clone()),
            }
        }
        view["MoreDirs"] = json!(more && PAGE + self.extra < MAX_ROWS);
        if more && view["MoreDirs"] != true && view["status"] == "" {
            view["status"] = json!("目录树仅显示部分文件夹，可在文件列表中查看其余文件夹");
        }
        view["tree"] = Value::Array(out);
    }
    fn more(&mut self) {
        self.extra = (self.extra + PAGE).min(MAX_ROWS - PAGE);
        for dir in self.cache.keys() {
            if !self.folded.contains(dir)
                && (self.current.starts_with(dir) || self.opened.contains(dir))
            {
                let limit = self.limits.entry(dir.clone()).or_insert(PAGE);
                *limit = (*limit + PAGE).min(MAX_ROWS);
            }
        }
    }
    fn remember(&mut self, dir: PathBuf, items: Children) {
        if self.cache.len() >= 48 && !self.cache.contains_key(&dir) {
            self.cache.retain(|p, _| self.current.starts_with(p));
            if self.cache.len() >= 48 {
                self.cache.clear();
            }
            self.opened.retain(|p| self.cache.contains_key(p));
            self.folded.retain(|p| self.cache.contains_key(p));
            self.limits.retain(|p, _| self.cache.contains_key(p));
        }
        self.cache.insert(dir, items);
    }
}

impl Window {
    fn manager_tree(&self) -> bool {
        self.is("pinned") || self.is("local") && !self.is("workspace") && !self.is("ShelfTop")
    }
    pub(super) fn collapse_local_dirs(&mut self) -> Result<()> {
        self.collapsed = false;
        self.ui.set(c"collapsed", &false)?;
        let model = &mut self.sidebar;
        model.opened.clear();
        model.limits.clear();
        model.extra = 0;
        model.folded.clear();
        model
            .folded
            .extend(model.current.ancestors().map(Path::to_path_buf));
        self.sync_sidebar(false)
    }
    pub(super) fn more_local_dirs(&mut self) -> Result<()> {
        self.sidebar.more();
        self.sync_sidebar(false)
    }
    pub(super) fn update_sidebar(
        &mut self,
        changed: bool,
        op: &str,
        local_children: Option<Children>,
    ) -> Result<()> {
        if changed && self.collapsed {
            self.collapsed = false;
            self.ui.set(c"collapsed", &false)?;
        }
        if !self.manager_tree() {
            return Ok(());
        }
        let current = PathBuf::from(self.get("target"));
        let pin = self
            .is("pinned")
            .then(|| self.view["tab"].as_u64().unwrap_or_default() as usize);
        let model = &mut self.sidebar;
        model.pin = pin;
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
        if let Some(folders) = local_children {
            model.remember(current.clone(), folders);
        }
        if self.live && self.tree && current.is_absolute() && (changed || op == "refresh") {
            let root = model
                .base
                .iter()
                .find(|n| n["focused"] == true)
                .and_then(|n| n["path"].as_str())
                .map(PathBuf::from);
            // Only read previously unseen parents of local fixed drives.
            for parent in current.ancestors().skip(1).take(4) {
                if root.as_ref().is_some_and(|p| !parent.starts_with(p)) {
                    break;
                }
                if !model.cache.contains_key(parent)
                    || op == "refresh" && Some(parent) == current.parent()
                {
                    let _ = model.request(parent.to_owned(), self.ui.hwnd as usize, true);
                }
            }
        }
        model.render(self.collapsed, &mut self.view);
        Ok(())
    }
    fn sync_sidebar(&mut self, follow: bool) -> Result<()> {
        if !self.manager_tree() {
            return Ok(());
        }
        self.sidebar.render(self.collapsed, &mut self.view);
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
        let mut follow = false;
        while let Some((dir, items)) = self
            .sidebar
            .worker
            .as_ref()
            .and_then(|(_, rx)| rx.try_recv().ok())
        {
            self.sidebar.loading.remove(&dir);
            match items {
                // The current directory has an authoritative session snapshot.
                Ok(_) if dir == self.sidebar.current => {}
                Ok(items) => {
                    follow |= self.sidebar.current.starts_with(&dir);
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
            self.sync_sidebar(follow)?;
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
        let row = sel.b - sel.t;
        let stride = row + 2.; // .treeList gap
        if area.b <= area.t || row <= 0. || (sel.t >= area.t && sel.b + stride <= area.b) {
            return;
        }
        let y = ((i as f32) * stride + 7. + (row - (area.b - area.t)) * 0.5).max(0.);
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"treeScroll"), y);
        }
        self.ui.paint();
    }
    pub(super) fn verify_tree_pages(&mut self, out: &Path) -> Result<()> {
        use std::time::{Duration, Instant};
        let restore = PathBuf::from(self.get("target"));
        let fixture = tempfile::tempdir_in(out)?;
        // A normal absolute path keeps drive ancestors identical to the manager.
        let dir = fixture.path().join("TreePages");
        std::fs::create_dir(&dir)?;
        for i in 0..250 {
            std::fs::create_dir(dir.join(format!("folder{i}")))?;
        }
        std::fs::create_dir(dir.join("folder0").join("inside"))?;
        self.command(Command::open(vec![dir.clone()]))?;
        self.wait_ready()?;
        let find = |w: &Window, name: &str| {
            w.view["tree"]
                .as_array()?
                .iter()
                .position(|n| n["name"] == name)
        };
        if self.view["count"] != 250 || !self.is("MoreDirs") || find(self, "folder249").is_some() {
            return Err("目录树首屏分页错误".into());
        }
        let scroll = self.ui.find(c"treeScroll");
        for _ in 0..2 {
            self.ui.paint();
            unsafe {
                (self.ui.api.debug_scroll_set)(scroll, 20000.);
            }
            self.ui.paint();
            self.click(c"moreDirs", false)?;
        }
        if self.is("MoreDirs") || find(self, "folder249").is_none() {
            return Err("目录树加载更多失败".into());
        }
        self.shot(out, "tree-pages")?;
        self.follow_tree();
        let i = find(self, "folder0").ok_or("目录树首个分支丢失")?;
        let fold = std::ffi::CString::new(format!("foldHit{i}"))?;
        self.click(&fold, false)?;
        let start = Instant::now();
        while !self.sidebar.loading.is_empty() {
            self.wait_ready()?;
            self.poll_sidebar()?;
            if start.elapsed() > Duration::from_secs(5) {
                return Err("目录树后台展开超时".into());
            }
            std::thread::yield_now();
        }
        if find(self, "inside").is_none() || self.view["count"] != 250 {
            return Err("展开其他分支改变了文件列表".into());
        }
        self.shot(out, "tree-sibling")?;
        self.click(&fold, false)?;
        if find(self, "inside").is_some() || Path::new(self.get("target")) != dir {
            return Err("目录树分支折叠失败".into());
        }
        self.collapse_local_dirs()?;
        self.command(Command::open(vec![restore]))?;
        self.wait_ready()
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
            Some("systemLocation") => self.command(Command::new("foldSystem")),
            Some("switch") if row["focused"] != true => self.command(Command {
                id,
                ..Command::new("switch")
            }),
            Some("switch" | "enter") if !self.is("pinned") => self.command(Command {
                id,
                value: if row["tab"] == true { "root" } else { "member" }.to_string(),
                ..Command::new("branch")
            }),
            Some("address" | "switch" | "pinnedDir") => {
                let path = PathBuf::from(row["path"].as_str().unwrap_or_default());
                if !path.is_absolute() {
                    return Ok(());
                }
                if row["open"] == true {
                    self.sidebar.opened.remove(&path);
                    self.sidebar.folded.insert(path);
                } else {
                    if !self.sidebar.cache.contains_key(&path) || path != self.sidebar.current {
                        self.sidebar
                            .request(path.clone(), self.ui.hwnd as usize, false)?;
                    }
                    self.sidebar.folded.remove(&path);
                    self.sidebar.opened.insert(path);
                }
                self.sync_sidebar(false)
            }
            _ => Ok(()),
        }
    }
}

#[cfg(test)]
mod tree_tests {
    use super::*;

    #[test]
    fn local_pages_keep_the_active_path_and_independent_folds() {
        let root = PathBuf::from(r"E:\");
        let mut model = Sidebar::default();
        model.base.push(json!({"icon":"drive","path":root}));
        model.current = root.join("249").join("inner");
        model.remember(
            root.clone(),
            std::sync::Arc::new((0..250).map(|i| root.join(i.to_string())).collect()),
        );
        let sibling = root.join("130");
        model.opened.insert(sibling.clone());
        model.remember(
            sibling.clone(),
            std::sync::Arc::new((0..250).map(|i| sibling.join(i.to_string())).collect()),
        );
        let mut v = json!({});
        model.render(false, &mut v);
        assert_eq!(v["MoreDirs"], true);
        assert_eq!(v["tree"][1]["name"], "130");
        assert_eq!(
            v["tree"].as_array().unwrap().last().unwrap()["active"],
            true
        );
        model.folded.insert(sibling.clone());
        model.more();
        model.more();
        model.render(false, &mut v);
        assert_eq!(v["MoreDirs"], false);
        assert_eq!(v["tree"].as_array().unwrap().len(), 252);
        assert_eq!(v["tree"][131]["open"], false);
        assert_eq!(v["tree"][251]["active"], true);
        model.folded.remove(&sibling);
        model.render(false, &mut v);
        assert_eq!(v["tree"][131]["open"], true);
        assert_eq!(v["MoreDirs"], true);
    }

    #[test]
    fn pin_uses_its_own_root_and_can_follow_a_deep_path() {
        let root = PathBuf::from(r"E:\pin");
        let mut model = Sidebar {
            pin: Some(9),
            ..Default::default()
        };
        model
            .base
            .push(json!({"icon":"folder","focused":true,"path":root}));
        model.current = root;
        for _ in 0..150 {
            model.current.push("x");
        }
        let mut v = json!({});
        model.render(false, &mut v);
        assert_eq!(v["tree"][150]["active"], true);
        assert_eq!(v["tree"][150]["op"], "pinnedDir");
        assert_eq!(v["tree"][150]["id"], 9);
        assert_eq!(v["MoreDirs"], false);
    }
}
