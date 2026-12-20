pub(super) mod transfer;
use super::*;
use serde_json::{Value, json};

const PAGE_SIZE: usize = 64;
const LIMIT: usize = 8;

// Only inactive file browsers are stored. The active one lives in Session,
// so the regular command, preview, search and history paths stay authoritative.
#[derive(Clone, Default)]
pub(super) struct Deck {
    active: usize,
    next: usize,
    groups: Vec<Pair>,
    order: Vec<usize>,
    parked: std::collections::BTreeMap<usize, Browser>,
}

#[derive(Clone)]
struct Browser {
    place: Place,
    local: Option<Book>,
    query: String,
    manager: Option<Arc<Visit>>,
    resume: Option<Arc<Visit>>,
    back: VecDeque<Arc<Visit>>,
    forward: Vec<Arc<Visit>>,
    page: usize,
}

impl Deck {
    pub(super) fn retain(&mut self, keep: &impl Fn(&Place) -> bool) {
        for b in self.parked.values_mut() {
            b.back.retain(|v| keep(&v.place));
            b.forward.retain(|v| keep(&v.place));
            if b.resume.as_ref().is_some_and(|v| !keep(&v.place)) {
                b.resume = None;
            }
        }
    }
    fn ids(&self) -> Vec<usize> {
        if self.order.is_empty() {
            vec![self.active]
        } else {
            self.order.clone()
        }
    }
    fn pair(&self, id: usize) -> Option<Pair> {
        self.groups
            .iter()
            .copied()
            .find(|p| p.first == id || p.second == id)
    }
    fn partner(&self) -> Option<usize> {
        self.pair(self.active).map(|p| {
            if p.first == self.active {
                p.second
            } else {
                p.first
            }
        })
    }
    fn detach(&mut self, id: usize) {
        self.groups.retain(|p| p.first != id && p.second != id);
    }
    // A visible pair is one unit, regardless of which half was grabbed.
    fn move_to_gap(&mut self, id: usize, gap: usize) {
        if gap > self.order.len()
            || self
                .order
                .get(gap)
                .is_some_and(|&t| self.pair(t).is_some_and(|p| p.second == t))
        {
            return;
        }
        let (first, n) = self.pair(id).map_or((id, 1), |p| (p.first, 2));
        let Some(from) = self.order.iter().position(|&t| t == first) else {
            return;
        };
        if gap < from {
            self.order[gap..from + n].rotate_right(n);
        } else if gap > from + n {
            self.order[from..gap].rotate_left(n);
        }
    }
    fn bind(&mut self, a: usize, b: usize, side: &str) {
        self.detach(a);
        self.detach(b);
        let (first, second) = if matches!(side, "left" | "top") {
            (a, b)
        } else {
            (b, a)
        };
        self.groups.push(Pair {
            first,
            second,
            stacked: matches!(side, "top" | "bottom"),
            ratio: 500,
        });
        // The tab strip and keyboard cycling use the same stable order.
        let start = self
            .order
            .iter()
            .position(|&id| id == a || id == b)
            .unwrap();
        self.order.retain(|&id| id != a && id != b);
        self.order.splice(start..start, [first, second]);
    }
}

#[derive(Clone, Copy)]
struct Pair {
    first: usize,
    second: usize,
    stacked: bool,
    // Share of the left/top tab in thousandths. Focus never changes the axis.
    ratio: i32,
}

fn title(p: &Place, full: bool) -> String {
    if let Place::Folder(path) = p {
        if !full && let Some(name) = path.file_name() {
            return name.to_string_lossy().into_owned();
        }
        return path.display().to_string();
    }
    p.system()
        .map_or_else(String::new, |location| location.title().to_owned())
}

impl Session {
    fn snapshot_browser(&self) -> Browser {
        Browser {
            place: self.place.clone(),
            local: self.local.clone(),
            query: self.drive_query.clone(),
            manager: self.manager.clone(),
            resume: self.resume.clone(),
            back: self.back.clone(),
            forward: self.forward.clone(),
            page: self.active().map_or(0, |b| b.start / PAGE_SIZE),
        }
    }

    fn activate_browser(&mut self, id: usize) -> Result<()> {
        if id == self.panes.active {
            return Ok(());
        }
        let b = self.panes.parked.remove(&id).ok_or("标签已关闭")?;
        let old = self.panes.active;
        self.panes.parked.insert(old, self.snapshot_browser());
        self.panes.active = id;
        self.place = b.place;
        self.local = b.local;
        self.drive_query = b.query;
        self.manager = b.manager;
        self.resume = b.resume;
        self.back = b.back;
        self.forward = b.forward;
        Ok(())
    }

    /// Keep the source in place when a Shell drop targets the other pane.
    pub fn focus_transfer_peer(&mut self) -> Result<()> {
        if let Some(id) = self.panes.partner() {
            self.activate_browser(id)?;
        }
        Ok(())
    }

    fn duplicate_browser(&mut self) -> Result<usize> {
        if self.panes.parked.len() + 1 >= LIMIT {
            return Err("最多可打开 8 个标签".into());
        }
        self.panes.next += 1;
        let id = self.panes.next;
        let mut b = self.snapshot_browser();
        b.back.clear();
        b.forward.clear();
        b.resume = None;
        b.manager = None;
        b.page = 0;
        if let Some(local) = &mut b.local {
            local.start = 0;
            local.selected = Arc::default();
            local.anchor = None;
            local.focus = None;
            local.marquee = None;
        }
        if self.panes.order.is_empty() {
            self.panes.order.push(self.panes.active);
        }
        self.panes.order.push(id);
        self.panes.parked.insert(id, b);
        Ok(id)
    }

    // Apply the originating tab's action and the focus change in one session
    // transaction. A late event cannot affect a newly bound partner.
    pub(super) fn apply_tab_command(&mut self, mut cmd: Command, cancel: &Cancel) -> Result<()> {
        if !matches!(cmd.op.as_str(), "all" | "none" | "sort" | "selectParent") {
            return Err("不支持的分栏操作".into());
        }
        let Some(id) = self.panes.partner().filter(|&id| id + 1 == cmd.tab_id) else {
            return Ok(());
        };
        self.activate_browser(id)?;
        cmd.tab_id = 0;
        self.execute(cmd, cancel)
    }

    pub(super) fn change_pane(&mut self, cmd: Command, cancel: &Cancel) -> Result<()> {
        if matches!(cmd.op.as_str(), "paneImport" | "paneFolder" | "paneRoot") {
            cancel.check()?;
            let snapshot = if cmd.op == "paneImport" {
                transfer::Snapshot::decode(&cmd.value)?
            } else {
                transfer::Snapshot::location(&cmd.value, cmd.op == "paneRoot")?
            };
            if self.place == Place::Home && self.manager.is_some() {
                self.show_manager(cancel)?;
            }
            match self.place {
                Place::Folder(_) | Place::System(_) => {
                    let id = self.duplicate_browser()?;
                    self.activate_browser(id)?;
                }
                Place::Home => {}
                _ => return Err("请返回资源管理器".into()),
            }
            self.local = None;
            self.drive_query.clear();
            snapshot.install(self, cancel)?;
            return Ok(());
        }
        if !matches!(self.place, Place::Folder(_) | Place::System(_)) {
            return Err("请返回资源管理器".into());
        }
        cancel.check()?;
        let active = self.panes.active;
        let peer = self.panes.partner();
        if cmd.tab_id != 0 && peer.map(|id| id + 1) != Some(cmd.tab_id) {
            return Ok(());
        }
        let target = cmd.id.checked_sub(1).unwrap_or(active);
        let ids = self.panes.ids();
        let pos = ids.iter().position(|&id| id == active).unwrap();
        match cmd.op.as_str() {
            "paneNew" => {
                let id = self.duplicate_browser()?;
                self.activate_browser(id)?;
                if cmd.value != "current" {
                    self.place = Place::system_root();
                    self.local = None;
                    self.drive_query.clear();
                }
            }
            "paneSplit" => {
                if peer.is_some() {
                    self.panes.detach(active);
                } else {
                    let new = self.duplicate_browser()?;
                    self.panes.bind(active, new, "left");
                }
            }
            "paneDock" => {
                if cmd.id == 0
                    || !ids.contains(&target)
                    || !matches!(cmd.value.as_str(), "left" | "right" | "top" | "bottom")
                {
                    return Err("分栏目标已失效".into());
                }
                let other = if target != active {
                    active
                } else if let Some(id) = peer {
                    id
                } else {
                    self.duplicate_browser()?
                };
                self.panes.bind(target, other, &cmd.value);
            }
            "paneResize" => {
                if cmd.id != 0
                    && peer == Some(target)
                    && let Ok(ratio) = cmd.value.parse::<i32>()
                    && (1..1000).contains(&ratio)
                    && let Some(pair) = self
                        .panes
                        .groups
                        .iter_mut()
                        .find(|p| p.first == active || p.second == active)
                {
                    pair.ratio = ratio;
                }
            }
            "paneMove" => {
                if cmd.id != 0
                    && let Ok(gap) = cmd.value.parse()
                {
                    self.panes.move_to_gap(target, gap);
                }
            }
            "paneSelect" => self.activate_browser(target)?,
            "paneDetach" | "paneKeep" => {
                if cmd.id == 0 || !ids.contains(&target) {
                    return Err("标签已关闭".into());
                }
                if cmd.op == "paneDetach" {
                    self.panes.detach(target);
                } else {
                    if target != active {
                        self.activate_browser(target)?;
                    }
                    self.panes.groups.clear();
                    self.panes.parked.clear();
                    self.panes.order = vec![target];
                }
            }
            "paneCycle" | "paneReverse" => {
                let step = if cmd.op == "paneCycle" {
                    1
                } else {
                    ids.len() - 1
                };
                self.activate_browser(ids[(pos + step) % ids.len()])?;
            }
            "paneClose" => {
                if ids.len() == 1 {
                    return Ok(());
                }
                if target == active {
                    self.activate_browser(peer.unwrap_or(ids[(pos + 1) % ids.len()]))?
                }
                self.panes.parked.remove(&target);
                self.panes.detach(target);
                self.panes.order.retain(|&id| id != target);
            }
            "panePrev" | "paneNext" | "panePick" => {
                let b = self
                    .panes
                    .parked
                    .get_mut(&peer.ok_or("未开启并排")?)
                    .ok_or("标签已关闭")?;
                match cmd.op.as_str() {
                    "panePrev" => b.page = b.page.saturating_sub(1),
                    "paneNext" => b.page = b.page.saturating_add(1),
                    _ if b.place.system().is_some() => {}
                    _ => {
                        let book = b.local.as_mut().ok_or("目录不可用")?;
                        book.pick(
                            cmd.id.checked_sub(1).ok_or("条目已更改")?,
                            cmd.multi,
                            cmd.range,
                        )?;
                    }
                }
                if cmd.op == "panePick" {
                    self.activate_browser(peer.ok_or("未开启并排")?)?;
                }
            }
            "paneActivate" | "paneOpen" | "paneUp" => {
                self.activate_browser(peer.ok_or("未开启并排")?)?;
                if cmd.op != "paneActivate" {
                    let mut next = cmd;
                    next.op = if next.op == "paneUp" {
                        "up"
                    } else if self.place.system().is_some() {
                        "address"
                    } else {
                        next.id = next.id.checked_sub(1).ok_or("条目已更改")?;
                        "enter"
                    }
                    .into();
                    self.apply(next, cancel)?;
                }
            }
            _ => return Err("未知标签操作".into()),
        }
        Ok(())
    }

    // Unlike local edits, compression consumes both visible selections, in
    // visual order. Never collect selections from unrelated parked tabs.
    pub(super) fn compression_inputs(&self) -> Result<Vec<PathBuf>> {
        if !matches!(self.place, Place::Folder(_) | Place::System(_)) {
            return self.selected_paths();
        }
        let peer = self
            .panes
            .partner()
            .and_then(|id| self.panes.parked.get(&id))
            .and_then(|b| b.local.as_ref());
        let mut pair = [self.active(), peer];
        if self
            .panes
            .pair(self.panes.active)
            .is_some_and(|p| p.second == self.panes.active)
        {
            pair.reverse()
        }
        let mut files = Vec::new();
        let mut seen = std::collections::HashSet::new();
        for b in pair
            .into_iter()
            .flatten()
            .filter(|b| !b.selected.is_empty())
        {
            for path in Self::book_paths(b)? {
                if seen.insert(path.clone()) {
                    files.push(path)
                }
            }
        }
        if files.is_empty() {
            return Err("请先选择要压缩的文件或目录".into());
        }
        Ok(files)
    }
    pub fn pane_model(&self, roots: &[(String, PathBuf)]) -> Value {
        let d = &self.panes;
        let open = matches!(self.place, Place::Folder(_) | Place::System(_));
        let items: Vec<_> = d.ids().into_iter().map(|id| {
            let p = d.parked.get(&id).map_or(&self.place, |b| &b.place);
            let pair = d.pair(id);
            let part=pair.map_or(0,|p|if id==p.first {1} else {2});
            json!({"ID":id+1,"Title":title(p,false),"Path":match p {Place::Folder(path)=>path.to_str(),_=>None},"SystemId":p.system().map_or("", SystemLocation::id),"LocationGrid":p.system().is_some(),"SystemIcon":p.system().map_or("", SystemLocation::icon),"Volume":matches!(p,Place::Folder(path) if path.parent().is_none()),"Active":id==d.active,"Peer":Some(id)==d.partner(),
                   "Part":part,"Stacked":pair.is_some_and(|p|p.stacked)})
        }).collect();
        let peer = d
            .partner()
            .and_then(|id| d.parked.get(&id))
            .filter(|_| open);
        let mut rows = Vec::new();
        let mut pages = 1;
        let mut page = 0;
        let mut contents =
            json!({"locationGrid":false,"drives":[],"canUp":false,"start":0,"selected":0});
        if let Some(b) = peer {
            if let Some(location) = b.place.system() {
                contents["locationGrid"] = json!(true);
                contents["systemId"] = json!(location.id());
                contents["query"] = json!(b.query);
                // Portable hosts supply their mounted volumes through the same location adapter.
                for (i, (name, path)) in roots.iter().enumerate() {
                    rows.push(json!({"ID":i+1,"Name":name,"Path":path,"Dir":true,"icon":"drive","name":name,"path":path,"size":"","selected":false}));
                }
            } else if let Some(book) = b.local.as_ref() {
                pages = book.order.len().div_ceil(PAGE_SIZE).max(1);
                page = b.page.min(pages - 1);
                let start = page * PAGE_SIZE;
                contents["start"] = json!(start);
                contents["canUp"] = json!(true);
                contents["sort"] = json!(frame::sort_key(book.sort));
                contents["desc"] = json!(book.desc);
                contents["selected"] = json!(book.selected.len());
                contents["allSelected"] =
                    json!(!book.order.is_empty() && book.selected.len() == book.order.len());
                contents["query"] = json!(book.query);
                for &id in book.order.iter().skip(start).take(PAGE_SIZE) {
                    let mut r = frame::row(
                        &book.index,
                        id,
                        book.selected.contains(&id),
                        !book.query.is_empty(),
                    );
                    // Shell commands are 1-based. Keep the file identity local to this book.
                    r["ID"] = json!(id + 1);
                    r["Dir"] = json!(book.index.is_dir(id));
                    r["Name"] = json!(book.index.name(id));
                    rows.push(r);
                }
            }
        }
        let side = match d
            .pair(d.active)
            .filter(|_| open)
            .map(|p| (p.stacked, p.second == d.active))
        {
            Some((false, true)) => "Left",
            Some((false, false)) => "Right",
            Some((true, true)) => "Top",
            Some((true, false)) => "Bottom",
            None => "",
        };
        json!({"Open":open,"PeerID":d.partner().map_or(0,|id|id+1),"PeerSide":side,"Items":items,"Active":d.active+1,"Split":peer.is_some(),"PeerLeft":d.pair(d.active).is_some_and(|p| p.second==d.active),
               "Stacked":d.pair(d.active).is_some_and(|p|p.stacked),
               "Ratio":d.pair(d.active).map_or(500,|p|p.ratio),
               "PeerPath":peer.and_then(|b|match &b.place {Place::Folder(p)=>p.to_str(),_=>None}),
               "PeerTitle":peer.map_or_else(String::new,|b|title(&b.place,true)),
               "PeerView":contents,"PeerRows":rows,"PeerPage":page+1,"PeerPages":pages})
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    #[test]
    fn moving_members_preserves_pairs() {
        let mut s = Session::default();
        let p = &mut s.panes;
        p.order = vec![0, 1, 2, 3];
        p.bind(0, 1, "bottom");
        p.move_to_gap(0, 4);
        assert_eq!(p.ids(), [2, 3, 1, 0]);
        assert_eq!(p.partner(), Some(1));
        p.move_to_gap(2, 3);
        assert_eq!(p.ids(), [2, 3, 1, 0]);
        p.move_to_gap(3, 0);
        assert_eq!(p.ids(), [3, 2, 1, 0]);
    }
    fn run(s: &mut Session, op: &str, id: usize) -> Result<()> {
        s.apply(
            Command {
                id,
                ..Command::new(op)
            },
            &Cancel::default(),
        )
    }

    #[test]
    fn explicit_folder_tab_preserves_source_and_rejects_files() -> Result<()> {
        let root = tempfile::tempdir()?;
        let folder = root.path().join("新 文件夹");
        fs::create_dir(&folder)?;
        let file = folder.join("file");
        fs::write(&file, "ok")?;
        let mut s = Session::default();
        let cancel = Cancel::default();
        let open = |path: &Path| Command {
            value: path.to_string_lossy().into_owned(),
            ..Command::new("paneFolder")
        };
        s.apply(open(root.path()), &cancel)?;
        s.apply(open(&folder), &cancel)?;
        assert_eq!(s.local_dir(), Some(folder.as_path()));
        let before = s.pane_model(&[]);
        assert!(s.apply(open(&file), &cancel).is_err());
        assert_eq!(before, s.pane_model(&[]));
        run(&mut s, "paneSelect", 1)?;
        assert_eq!(s.local_dir(), Some(root.path()));
        Ok(())
    }

    #[test]
    fn transferred_tabs_do_not_replace_existing_tabs_or_open_files() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let folder = tmp.path().join("资料");
        fs::create_dir(&folder)?;
        let file = folder.join("note.txt");
        fs::write(&file, "test")?;
        let mut s = Session::default();
        let c = Cancel::default();
        let receive = |dir: &Path| Command {
            value: json!({"version":2,"current":{"kind":"folder","path":dir}}).to_string(),
            ..Command::new("paneImport")
        };
        s.apply(receive(tmp.path()), &c)?;
        assert_eq!(s.local_dir(), Some(tmp.path()));
        s.apply(receive(&folder), &c)?;
        assert_eq!(s.local_dir(), Some(folder.as_path()));
        let before = s.pane_model(&[]);
        assert_eq!(before["Items"].as_array().unwrap().len(), 2);
        for invalid in [file, tmp.path().join("missing"), PathBuf::from("relative")] {
            assert!(s.apply(receive(&invalid), &c).is_err());
            assert_eq!(s.pane_model(&[]), before);
        }
        s.apply(
            Command {
                value: json!({"version":2,"current":{"kind":"root"}}).to_string(),
                ..Command::new("paneImport")
            },
            &c,
        )?;
        assert!(s.place.system().is_some());
        assert_eq!(s.panes.ids().len(), 3);
        Ok(())
    }

    #[test]
    fn independent_navigation_selection_and_viewport() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let root = tmp.path();
        let child = root.join("child");
        fs::create_dir(&child)?;
        for i in 0..70 {
            fs::write(root.join(format!("f{i:02}")), b"x")?;
        }
        let mut s = Session::default();
        let c = Cancel::default();
        s.apply(Command::open(vec![root.to_owned()]), &c)?;
        let first = s.active().unwrap().order[20];
        run(&mut s, "select", first)?;
        run(&mut s, "viewport", 16)?;
        s.apply(
            Command {
                value: "current".into(),
                ..Command::new("paneNew")
            },
            &c,
        )?;
        assert!(s.active().unwrap().selected.is_empty());
        assert_eq!(s.active().unwrap().start, 0);
        s.apply(Command::open(vec![child.clone()]), &c)?;
        run(&mut s, "back", 0)?;
        run(&mut s, "paneSelect", 1)?;
        assert_eq!(s.active().unwrap().selected_one()?, first);
        assert_eq!(s.active().unwrap().start, 16);
        run(&mut s, "forward", 0)?;
        assert_eq!(s.local_dir(), Some(root));
        run(&mut s, "paneCycle", 0)?;
        run(&mut s, "forward", 0)?;
        assert_eq!(s.local_dir(), Some(child.as_path()));
        s.apply(
            Command {
                id: 1,
                value: "right".into(),
                ..Command::new("paneDock")
            },
            &c,
        )?;
        let model = s.pane_model(&[]);
        assert_eq!(model["PeerPages"], 2);
        assert_eq!(model["PeerRows"].as_array().unwrap().len(), 64);
        run(&mut s, "paneNext", 0)?;
        assert_eq!(s.pane_model(&[])["PeerRows"].as_array().unwrap().len(), 7);
        run(&mut s, "panePrev", 0)?;
        run(&mut s, "paneActivate", 0)?;
        assert_eq!(s.active().unwrap().start, 16);
        assert_eq!(s.pane_model(&[])["PeerLeft"], true);
        Ok(())
    }

    #[test]
    fn header_action_is_bound_to_its_tab_even_when_paths_match() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        fs::create_dir(tmp.path().join("child"))?;
        let mut s = Session::default();
        let cancel = Cancel::default();
        s.apply(Command::open(vec![tmp.path().to_owned()]), &cancel)?;
        run(&mut s, "paneSplit", 0)?;
        let peer = s.panes.partner().unwrap();
        let action = |op| Command {
            tab_id: peer + 1,
            ..Command::new(op)
        };
        s.apply(action("all"), &cancel)?;
        assert_eq!(s.panes.active, peer);
        assert_eq!(s.active().unwrap().selected.len(), 1);
        // An event from before the switch must not select the other tab.
        s.apply(action("none"), &cancel)?;
        assert_eq!(s.panes.active, peer);
        assert_eq!(s.active().unwrap().selected.len(), 1);
        run(&mut s, "paneActivate", 0)?;
        assert!(s.active().unwrap().selected.is_empty());
        s.apply(
            Command {
                value: "size".into(),
                ..action("sort")
            },
            &cancel,
        )?;
        assert_eq!(s.panes.active, peer);
        assert!(matches!(s.active().unwrap().sort, Sort::Size));
        Ok(())
    }

    #[test]
    fn split_compression_and_peer_toggle() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let (a, b) = (dir.path().join("a"), dir.path().join("b"));
        fs::write(&a, "a")?;
        fs::write(&b, "b")?;
        let mut s = Session::default();
        let c = Cancel::default();
        s.apply(
            Command {
                paths: vec![a.clone(), b.clone()],
                ..Command::new("locateResult")
            },
            &c,
        )?;
        assert_eq!(s.selected_paths()?.len(), 2);
        run(&mut s, "paneSplit", 0)?;
        let row = s.pane_model(&[])["PeerRows"][0]["ID"].as_u64().unwrap() as usize;
        let click = || Command {
            id: row,
            multi: true,
            ..Command::new("panePick")
        };
        s.apply(click(), &c)?;
        assert_eq!(s.compression_inputs()?.len(), 2);
        s.apply(click(), &c)?;
        assert_eq!(s.active().unwrap().selected.len(), 1);
        assert_eq!(s.compression_inputs()?.len(), 2);
        run(&mut s, "compress", 0)?;
        assert_eq!(s.active().unwrap().order.len(), 2);
        let output = dir.path().join("split.zip");
        s.apply(
            Command {
                paths: vec![output.clone()],
                ..Command::new("save")
            },
            &c,
        )?;
        let mut archive = zip::ZipArchive::new(fs::File::open(output)?)?;
        assert_eq!(archive.len(), 2);
        for name in ["a", "b"] {
            assert_eq!(std::io::read_to_string(archive.by_name(name)?)?, name);
        }
        Ok(())
    }
    #[test]
    fn peer_open_keeps_side_and_workspace_survives() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let child = tmp.path().join("child");
        fs::create_dir(&child)?;
        let mut s = Session::default();
        s.apply(
            Command::open(vec![tmp.path().to_owned()]),
            &Cancel::default(),
        )?;
        run(&mut s, "paneSplit", 0)?;
        let row = s.pane_model(&[])["PeerRows"][0]["ID"].as_u64().unwrap() as usize;
        assert!(row > 0);
        run(&mut s, "panePick", row)?;
        assert!(s.active().unwrap().selected.contains(&(row - 1)));
        assert_eq!(s.pane_model(&[])["PeerLeft"], true);
        assert_eq!(s.pane_model(&[])["PeerRows"][0]["selected"], false);
        run(&mut s, "paneActivate", 0)?;
        assert_eq!(s.pane_model(&[])["PeerRows"][0]["selected"], true);
        run(&mut s, "paneOpen", row)?;
        assert_eq!(s.local_dir(), Some(child.as_path()));
        assert_eq!(s.pane_model(&[])["PeerLeft"], true);
        run(&mut s, "paneActivate", 0)?;
        assert_eq!(s.local_dir(), Some(tmp.path()));
        assert_eq!(s.pane_model(&[])["PeerLeft"], false);
        run(&mut s, "paneUp", 0)?;
        assert_eq!(s.local_dir(), Some(tmp.path()));
        run(&mut s, "bench", 0)?;
        assert_eq!(s.pane_model(&[])["Open"], false);
        run(&mut s, "manager", 0)?;
        assert_eq!(s.pane_model(&[])["Split"], true);
        run(&mut s, "paneClose", 0)?;
        assert_eq!(s.pane_model(&[])["Split"], false);
        assert_eq!(s.pane_model(&[])["Active"], 1);
        Ok(())
    }

    #[test]
    fn groups_survive_independent_navigation_and_detach() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let dir = tmp.path();
        let child = dir.join("child");
        fs::create_dir(&child)?;
        let mut s = Session::default();
        let c = Cancel::default();
        s.apply(Command::open(vec![dir.to_owned()]), &c)?;
        run(&mut s, "paneNew", 0)?;
        assert!(s.place.system().is_some() && s.local.is_none() && s.back.is_empty());
        s.apply(Command::open(vec![child.clone()]), &c)?;
        run(&mut s, "paneSplit", 0)?;
        let m = s.pane_model(&[]);
        assert_eq!(m["PeerPath"].as_str().map(Path::new), Some(child.as_path()));
        assert_eq!(m["Active"], 2);
        assert_eq!(m["PeerSide"], "Right");
        assert_eq!(m["Items"][0]["Part"], 0);
        assert_eq!(m["Items"][2]["Peer"], true);
        assert_eq!(m["Ratio"], 500);
        let resize = |v: &str| Command {
            id: 3,
            value: v.to_owned(),
            ..Command::new("paneResize")
        };
        s.apply(resize("357"), &c)?;
        run(&mut s, "paneActivate", 0)?;
        s.apply(resize("800"), &c)?;
        assert_eq!(s.pane_model(&[])["Ratio"], 357);
        run(&mut s, "paneActivate", 0)?;
        s.apply(resize("1000"), &c)?;
        assert_eq!(s.pane_model(&[])["Ratio"], 357);
        run(&mut s, "paneSelect", 1)?;
        assert_eq!(s.pane_model(&[])["Split"], false);
        run(&mut s, "paneSplit", 0)?;
        assert_eq!(s.panes.ids(), vec![0, 3, 1, 2]);
        assert_eq!(s.panes.groups.len(), 2);
        s.apply(
            Command {
                id: 4,
                value: "top".into(),
                ..Command::new("paneDock")
            },
            &c,
        )?;
        assert_eq!(s.panes.ids(), vec![3, 0, 1, 2]);
        assert_eq!(s.pane_model(&[])["PeerSide"], "Top");
        run(&mut s, "paneSelect", 3)?;
        assert_eq!(s.pane_model(&[])["PeerSide"], "Left");
        assert!(s.place == Place::Folder(child));
        run(&mut s, "paneSplit", 0)?;
        assert_eq!(s.panes.active, 2);
        assert_eq!(s.panes.ids(), vec![3, 0, 1, 2]);
        assert_eq!(s.panes.groups.len(), 1);
        assert_eq!(s.panes.partner(), None);
        run(&mut s, "paneSelect", 1)?;
        assert_eq!(s.pane_model(&[])["PeerSide"], "Top");
        run(&mut s, "paneClose", 4)?;
        assert_eq!(s.panes.partner(), None);
        assert_eq!(s.panes.ids(), vec![0, 1, 2]);
        Ok(())
    }

    #[test]
    fn tab_cap_and_invalid_ids_are_transactional() -> Result<()> {
        let mut s = Session::default();
        run(&mut s, "systemLocation", 0)?;
        for _ in 1..LIMIT {
            run(&mut s, "paneNew", 0)?;
        }
        let old = s.pane_model(&[]);
        assert!(run(&mut s, "paneNew", 0).is_err());
        assert!(run(&mut s, "paneSplit", 0).is_err());
        assert!(
            s.apply(
                Command {
                    id: 1,
                    value: "unknown".into(),
                    ..Command::new("paneDock")
                },
                &Cancel::default()
            )
            .is_err()
        );
        assert!(run(&mut s, "paneSelect", 999).is_err());
        assert_eq!(old, s.pane_model(&[]));
        Ok(())
    }
}
