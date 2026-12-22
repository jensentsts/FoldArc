//! Window-independent state. History stores locations, never complete listings.
//! Each view owns its own order and selection; navigation between tabs is cheap.
use crate::shelf::{Listing, Shelf};
use foldarc_core::Sort;
use foldarc_core::catalog::{Cancel, Catalog, Format, ROOT, Result};
use foldarc_core::pack::{Draft, Level, Save};
use serde::Deserialize;
use std::collections::{BTreeSet, VecDeque};
use std::path::{Path, PathBuf};
use std::sync::Arc;

mod address;
mod collections;
mod edits;
pub use edits::{EditProbe, EditReview};
mod frame;
mod group;
mod local;
mod quick;
pub use quick::pack_beside;
mod navigation;
mod nested;
mod panes;
pub use panes::transfer::TabView;
mod preview_summary;
pub mod tree;
mod viewport;
pub use frame::{Frame, GlideSource, Preview, TileSource, bytes, icon};
use navigation::Visit;

pub const PAGE: usize = 96;

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Command {
    #[serde(skip)]
    pub tab_view: Option<TabView>,
    pub op: String,
    /// Origin of a split-view event. Zero denotes the focused command target.
    pub tab_id: usize,
    #[serde(skip)]
    pub edit_review: Option<Box<EditReview>>,
    #[serde(skip)]
    pub transfer_to_peer: bool,
    pub id: usize,
    pub value: String,
    #[serde(skip)]
    pub paths: Vec<PathBuf>,
    #[serde(skip)]
    pub providers: Option<Arc<Vec<Shelf>>>,
    #[serde(skip)]
    pub password: String,
    #[serde(skip)]
    pub multi: bool,
    #[serde(skip)]
    pub allow_plaintext: bool,
    #[serde(skip)]
    pub reveal_output: bool,
    #[serde(skip)]
    pub internal_viewer: bool,
    /// The desktop scanner owns a recursive folder query. Other callers
    /// and other views still get the ordinary in-catalog order.
    #[serde(skip)]
    pub search_in_pane: bool,
    #[serde(skip)]
    pub open_in_system: bool,
    #[serde(skip)]
    pub smart_source: Option<PathBuf>,
    #[serde(skip)]
    pub shell_source: Option<PathBuf>,
    #[serde(skip)]
    pub range: bool,
    #[serde(skip)]
    pub confirmed: bool,
    #[serde(skip)]
    pub level: Level,
    #[serde(skip)]
    pub volume: u64,
    #[serde(skip)]
    pub spanned: bool,
    #[serde(skip)]
    pub reuse_zip: bool,
}

impl Command {
    pub fn new(op: &str) -> Self {
        Self {
            op: op.into(),
            ..Default::default()
        }
    }
    pub fn open(paths: Vec<PathBuf>) -> Self {
        Self {
            paths,
            ..Self::new("open")
        }
    }
}

#[derive(Clone)]
struct Book {
    published: bool,
    nested: Option<nested::Nested>,
    external_edits: Vec<edits::Copy>,
    snapshots: Vec<Arc<tempfile::TempDir>>,
    alias: Option<String>,
    pinned: Option<PathBuf>,
    output_dir: Option<PathBuf>,
    listing: Option<Arc<Listing>>,
    kind: String,
    days: u32,
    counts: (usize, usize),
    filtered: Option<(usize, u64)>,
    id: usize,
    index: Arc<Catalog>,
    draft: Option<Arc<Draft>>,
    password: String,
    encrypted_member: Option<usize>,
    locked: bool,
    dirty: bool,
    dir: usize,
    order: Arc<Vec<usize>>,
    sort: Sort,
    desc: bool,
    query: String,
    start: usize,
    limit: usize,
    focus: Option<usize>,
    marquee: Option<viewport::Marquee>,
    selected: Arc<BTreeSet<usize>>,
    anchor: Option<usize>,
    // Store expansion by member path so rebuilding a draft cannot retarget a fold.
    tree_limit: usize,
    folders: Arc<std::sync::Mutex<tree::Folders>>,
    branches: Arc<std::collections::BTreeMap<String, bool>>,
}

impl Book {
    fn new(id: usize, index: Catalog, password: String) -> Result<Self> {
        let order = index.order(ROOT, Sort::Name, false, "")?;
        Ok(Self {
            published: false,
            nested: None,
            external_edits: Vec::new(),
            snapshots: Vec::new(),
            alias: None,
            pinned: None,
            output_dir: None,
            listing: None,
            kind: String::new(),
            days: 0,
            counts: counts(&index),
            filtered: None,
            encrypted_member: if index.format == Format::Folder {
                None
            } else {
                (0..index.len())
                    .filter(|&id| !index.is_dir(id) && index.info(id).encrypted)
                    .min_by_key(|&id| index.size(id))
            },
            id,
            index: Arc::new(index),
            draft: None,
            password,
            locked: true,
            dirty: false,
            dir: ROOT,
            order: Arc::new(order),
            sort: Sort::Name,
            desc: false,
            query: String::new(),
            start: 0,
            limit: PAGE,
            focus: None,
            marquee: None,
            selected: Arc::default(),
            anchor: None,
            tree_limit: tree::PAGE,
            folders: Arc::default(),
            branches: Arc::default(),
        })
    }

    fn place(&self) -> Place {
        if self.pinned.is_some() {
            Place::Pinned(self.id, self.index.location.clone())
        } else {
            Place::Archive(self.id, self.index.relative(self.dir))
        }
    }
    fn title(&self) -> String {
        if let Some(name) = &self.alias {
            return name.clone();
        }
        let p = self.pinned.as_ref().unwrap_or(&self.index.location);
        p.file_name()
            .unwrap_or(p.as_os_str())
            .to_string_lossy()
            .into_owned()
    }

    fn update(&mut self, reset: bool) -> Result<()> {
        self.update_order(reset, false)
    }

    fn update_order(&mut self, reset: bool, search_in_pane: bool) -> Result<()> {
        self.order = Arc::new(
            if search_in_pane
                && !self.query.is_empty()
                && self.listing.is_none()
                && self.index.format == Format::Folder
                && self.counts.1 != 0
            {
                // The streaming results include this directory. Do not do another
                // full pass and sort for a table that isn't being displayed.
                Vec::new()
            } else if let Some(l) = &self.listing {
                let mut query = foldarc_core::Search::new(&self.query);
                let mut ids = if l.spec.history() && self.sort == Sort::Name && !self.desc {
                    (0..l.list.len()).collect()
                } else {
                    self.index.order(ROOT, self.sort, self.desc, "")?
                };
                let cutoff = std::time::SystemTime::now()
                    .duration_since(std::time::UNIX_EPOCH)
                    .unwrap_or_default()
                    .as_secs()
                    .saturating_sub(u64::from(self.days) * 86400);
                ids.retain(|&id| {
                    let r = &l.list[id];
                    (self.days == 0 || r.created() >= cutoff)
                        && (self.kind.is_empty()
                            || self.kind == r.kind()
                            || self.kind == "file" && r.kind() == "folder")
                        && query.matches_entry(
                            r.name(),
                            "",
                            r.summary(),
                            r.kind() == "folder",
                            Some(self.index.size(id)),
                            Some(r.created()),
                        )
                });
                ids
            } else {
                self.index
                    .order(self.dir, self.sort, self.desc, &self.query)?
            },
        );
        // Aggregate once per filter, not once per scroll or selection frame.
        self.filtered = (!self.query.is_empty() || self.listing.is_some()).then(|| {
            self.order.iter().fold((0usize, 0u64), |(dirs, size), &id| {
                if self.index.is_dir(id) {
                    (dirs + 1, size)
                } else {
                    (dirs, size.saturating_add(self.index.size(id)))
                }
            })
        });
        self.start = 0;
        self.focus = None;
        self.marquee = None;
        if reset {
            self.selected = Arc::default();
            self.anchor = None;
        } else if let Some(anchor) = self.anchor
            && let Some(pos) = self.order.iter().position(|&id| id == anchor)
        {
            self.focus = Some(pos);
            self.start = pos / self.limit * self.limit;
        }
        Ok(())
    }

    fn change_dir(&mut self, dir: usize) -> Result<()> {
        if !self.branches.is_empty() {
            let mut id = dir;
            loop {
                Arc::make_mut(&mut self.branches).remove(&self.index.relative(id));
                if id == ROOT {
                    break;
                }
                id = self.index.info(id).parent;
            }
        }
        self.dir = dir;
        self.query.clear();
        self.update(true)
    }

    fn can_update(&self) -> bool {
        self.nested.is_none()
            && self.encrypted_member.is_none()
            && self
                .draft
                .as_ref()
                .is_some_and(|draft| draft.supports_update())
    }

    /// Materialize the current contents. Only an explicit Save may replace the
    /// open book, change its backing file, or publish a completed pack.
    fn write_archive(&self, path: &Path, cmd: &Command, cancel: &Cancel) -> Result<Catalog> {
        if self.nested.is_some() && path == self.index.location {
            return Err("请将内层压缩包另存到本地".into());
        }
        if self.encrypted_member.is_some() && cmd.password.is_empty() && !cmd.allow_plaintext {
            return Err("请设置保存密码，或在另存时确认取消加密".into());
        }
        let draft = self.draft.as_ref().ok_or("需要草稿")?;
        let opts = Save {
            password: &cmd.password,
            input_password: &self.password,
            level: cmd.level,
            reuse_zip: cmd.reuse_zip && self.can_update() && self.dirty && cmd.volume == 0,
            replace_original: cmd.confirmed,
            allow_plaintext: cmd.allow_plaintext,
        };
        if cmd.spanned {
            if cmd.volume == 0 || foldarc_core::formats::output(path) != Some(0) {
                return Err("传统分卷仅支持 ZIP，请选择分卷大小".into());
            }
            draft.save_spanned(path, cmd.volume, opts, cancel)
        } else if cmd.volume > 0 {
            draft.save_volumes(path, cmd.volume, opts, cancel)
        } else {
            draft.save(path, opts, cancel)?;
            Catalog::open(path, &cmd.password, &Cancel::default())
        }
    }

    fn refresh_draft(&mut self) -> Result<()> {
        let current = self.index.relative(self.dir);
        let next = self
            .draft
            .as_ref()
            .ok_or("请先解锁")?
            .catalog(&self.index.location)?;
        self.dir = next.directory(&current).unwrap_or(ROOT);
        self.index = Arc::new(next);
        self.counts = counts(&self.index);
        self.dirty = true;
        self.update(true)
    }

    fn editable(&mut self) -> Result<&mut Draft> {
        if self.locked {
            return Err("当前为只读，请先解锁".into());
        }
        Ok(Arc::make_mut(self.draft.as_mut().ok_or("需要压缩包草稿")?))
    }

    fn pick(&mut self, id: usize, multi: bool, range: bool) -> Result<()> {
        if id >= self.index.len() {
            return Err("条目已更改".into());
        }
        self.focus = self.order.iter().position(|&i| i == id);
        let picked = Arc::make_mut(&mut self.selected);
        if !multi {
            picked.clear();
        }
        if range
            && let Some(anchor) = self.anchor
            && let Some(a) = self.order.iter().position(|&i| i == anchor)
            && let Some(b) = self.focus
        {
            picked.extend(&self.order[a.min(b)..=a.max(b)]);
        } else {
            // With no anchor, Ctrl+Shift adds the target even if already selected.
            if !picked.insert(id) && !range {
                picked.remove(&id);
            }
            self.anchor = Some(id);
        }
        Ok(())
    }

    fn selected_one(&self) -> Result<usize> {
        if self.selected.len() != 1 {
            return Err("请选中一项".into());
        }
        Ok(*self.selected.first().unwrap())
    }
}

#[derive(Clone, Default, PartialEq, Eq)]
enum Place {
    #[default]
    Home,
    System(SystemLocation),
    Folder(PathBuf),
    Pinned(usize, PathBuf),
    Shelf(String),
    Desk,
    Archive(usize, String),
}

use crate::locations::SystemLocation;

impl Place {
    fn system_root() -> Self {
        Self::System(SystemLocation::root())
    }

    fn system(&self) -> Option<SystemLocation> {
        match self {
            Self::System(location) => Some(*location),
            _ => None,
        }
    }

    fn in_workspace(&self) -> bool {
        matches!(
            self,
            Self::Desk | Self::Pinned(..) | Self::Archive(..) | Self::Shelf(_)
        )
    }
}

fn counts(c: &Catalog) -> (usize, usize) {
    let dirs = (0..c.len()).filter(|&i| c.is_dir(i)).count();
    (c.len() - dirs, dirs)
}

#[derive(Clone, Default)]
pub struct Session {
    view_hint: Option<Arc<TabView>>,
    restored: Option<Arc<TabView>>,
    panes: panes::Deck,
    place: Place,
    drive_query: String,
    resume: Option<Arc<Visit>>,
    manager: Option<Arc<Visit>>,
    workspace: Option<Arc<Visit>>,
    shelves: std::collections::HashMap<String, Arc<Visit>>,
    back: VecDeque<Arc<Visit>>,
    forward: Vec<Arc<Visit>>,
    local: Option<Book>,
    collection: Option<Book>,
    providers: Arc<Vec<Shelf>>,
    tabs: Vec<Book>,
    exports: Vec<Arc<tempfile::TempDir>>,
    next: usize,
    last_tab: usize,
    pub status: String,
    pub open_external: Option<PathBuf>,
    // Published only on successful completion. The host decides how to reveal it.
    pub output_path: Option<PathBuf>,
    quick_outputs: Vec<PathBuf>,
    album_requested: bool,
}

impl Session {
    pub fn system_location(&self) -> Option<SystemLocation> {
        self.place.system()
    }

    pub fn active_iso(&self) -> Option<Arc<Catalog>> {
        let b = self.active()?;
        (b.index.format == Format::Iso
            && b.nested.is_none()
            && b.locked
            && b.index.location.is_absolute())
        .then(|| b.index.clone())
    }

    fn active(&self) -> Option<&Book> {
        match self.place {
            Place::Shelf(_) => self.collection.as_ref(),
            Place::Folder(_) => self.local.as_ref(),
            Place::Pinned(id, _) | Place::Archive(id, _) => {
                self.tabs.iter().find(|book| book.id == id)
            }
            _ => None,
        }
    }

    fn book(&mut self) -> Result<&mut Book> {
        match self.place {
            Place::Shelf(_) => self.collection.as_mut(),
            Place::Folder(_) => self.local.as_mut(),
            Place::Pinned(id, _) | Place::Archive(id, _) => {
                self.tabs.iter_mut().find(|book| book.id == id)
            }
            _ => None,
        }
        .ok_or_else(|| "请先打开目录或压缩包".into())
    }

    fn jump(&mut self, next: Place, cancel: &Cancel) -> Result<()> {
        if let Place::Shelf(id) = &next {
            if self.place == next {
                return Ok(());
            }
            self.load_shelf(id, false, cancel)?;
            if let Some(rows) = self.shelves.get(id).and_then(|v| v.rows.as_ref())
                && let Some(book) = self.collection.as_mut()
            {
                book.restore_rows(rows)?;
            }
        }
        if let Place::Folder(path) = &next
            && self
                .local
                .as_ref()
                .is_none_or(|b| &b.index.location != path)
        {
            let folder = Catalog::open(path, "", cancel)?;
            if folder.format != Format::Folder {
                return Err(std::io::Error::new(
                    std::io::ErrorKind::NotADirectory,
                    "文件夹已被替换",
                )
                .into());
            }
            self.local = Some(Book::new(0, folder, String::new())?);
        } else if let Place::Folder(_) = &next
            && self.place != next
            && let Some(b) = &mut self.local
        {
            b.reload(cancel)?;
        }
        if let Place::Pinned(id, path) = &next {
            let b = self
                .tabs
                .iter_mut()
                .find(|b| b.id == *id)
                .ok_or("文件夹标签已关闭")?;
            let root = b.pinned.clone().ok_or("文件夹根节点已关闭")?;
            if !path.starts_with(&root) || !path.metadata()?.is_dir() {
                return Err(std::io::Error::new(
                    std::io::ErrorKind::NotADirectory,
                    "文件夹已移动或删除",
                )
                .into());
            }
            if path != &b.index.location {
                let mut next = Book::new(*id, Catalog::open(path, "", cancel)?, String::new())?;
                next.alias = b.alias.clone();
                next.pinned = Some(root);
                next.locked = false;
                *b = next;
            } else if !matches!(&self.place,Place::Pinned(n,_) if n==id) {
                b.reload(cancel)?;
            }
            self.last_tab = *id;
        }
        if let Place::Archive(id, folder) = &next {
            let book = self
                .tabs
                .iter_mut()
                .find(|b| b.id == *id)
                .ok_or("压缩包已关闭")?;
            let dir = book.index.directory(folder).unwrap_or(ROOT);
            if book.dir != dir {
                book.change_dir(dir)?;
            }
            self.last_tab = *id;
            self.place = Place::Archive(*id, book.index.relative(dir));
        } else {
            self.place = next;
        }
        Ok(())
    }

    fn open(&mut self, file: &Path, password: &str, cancel: &Cancel) -> Result<()> {
        let path = std::path::absolute(file)?;
        if path.is_dir() {
            if self.place.in_workspace() {
                if let Some(id) = self
                    .tabs
                    .iter()
                    .filter_map(|b| {
                        let root = b.pinned.as_ref()?;
                        path.starts_with(root)
                            .then_some((root.components().count(), b.id))
                    })
                    .max()
                    .map(|(_, id)| id)
                {
                    return self.jump(Place::Pinned(id, path), cancel);
                }
                return self.pin(&path, cancel);
            }
            return self.jump(Place::Folder(path), cancel);
        }
        if frame::icon(&path.to_string_lossy(), false) == "picture" && path.is_file() {
            let parent = path.parent().ok_or("无法定位图片所在目录")?;
            self.open(parent, "", cancel)?;
            let book = self.book()?;
            book.focus_child(&path)?;
            self.album_requested = true;
            return Ok(());
        }
        if let Some(t) = self.tabs.iter().find(|b| b.index.owns_source(&path)) {
            return self.jump(Place::Archive(t.id, t.index.relative(t.dir)), cancel);
        }
        let index = Catalog::open_for_view(&path, password, cancel)?;
        self.next += 1;
        let tab = Book::new(self.next, index, password.to_owned())?;
        self.insert_tab(tab);
        self.jump(Place::Archive(self.next, String::new()), cancel)
    }

    fn pin(&mut self, path: &Path, cancel: &Cancel) -> Result<()> {
        let full = std::path::absolute(path)?;
        if !full.is_dir() {
            return Err("请选择一个本地文件夹".into());
        }
        if let Some(b) = self.tabs.iter().find(|b| b.pinned.as_ref() == Some(&full)) {
            return self.jump(Place::Pinned(b.id, full), cancel);
        }
        self.next += 1;
        let mut book = Book::new(self.next, Catalog::open(&full, "", cancel)?, String::new())?;
        book.pinned = Some(full.clone());
        book.locked = false;
        self.tabs.push(book);
        self.last_tab = self.next;
        self.place = Place::Pinned(self.next, full);
        Ok(())
    }

    fn create(&mut self, paths: &[PathBuf], cancel: &Cancel) -> Result<()> {
        self.next += 1;
        let mut draft = Draft::default();
        draft.add("", paths, cancel)?;
        let (label, output_dir) = self.suggest_destination(paths, cancel)?;
        let mut tab = Book::new(self.next, draft.catalog(Path::new(&label))?, String::new())?;
        tab.output_dir = output_dir;
        tab.dirty = !paths.is_empty();
        tab.draft = Some(Arc::new(draft));
        tab.locked = false;
        self.tabs.push(tab);
        self.jump(Place::Archive(self.next, String::new()), cancel)
    }

    fn close(&mut self, id: usize, confirmed: bool, cancel: &Cancel) -> Result<()> {
        let pos = self
            .tabs
            .iter()
            .position(|b| b.id == id)
            .ok_or("此标签已关闭")?;
        self.tabs[pos].require_review()?;
        if self.tabs[pos].dirty && !confirmed {
            return Err("请先保存或确认放弃更改".into());
        }
        self.tabs.remove(pos);
        let keep = |p: &Place| !matches!(p,Place::Pinned(i,_)|Place::Archive(i,_) if *i==id);
        self.retain_places(keep);
        if !keep(&self.place) {
            let next = self
                .tabs
                .get(pos)
                .or_else(|| self.tabs.last())
                .map(Book::place)
                .unwrap_or(Place::Desk);
            self.jump(next, cancel)?;
        }
        Ok(())
    }

    /// Calculate on a private copy and publish only after success. A failed
    /// load leaves the original screen, history, selections and drafts intact.
    pub fn apply(&mut self, command: Command, cancel: &Cancel) -> Result<()> {
        let mut next = self.clone();
        next.restored = None;
        next.view_hint = command.tab_view.clone().map(Arc::new);
        if let Some(list) = command.providers.clone() {
            next.providers = list;
            let providers = next.providers.clone();
            let valid =
                |p: &Place| !matches!(p,Place::Shelf(id) if !providers.iter().any(|s|&s.id==id));
            next.retain_places(valid);
            if !valid(&next.place) {
                next.place = Place::Desk;
            }
            if let Some(list) = next
                .collection
                .as_ref()
                .and_then(|book| book.listing.as_deref())
                && !providers.iter().any(|s| s.id == list.spec.id)
            {
                next.collection = None;
            }
        }
        next.open_external = None;
        next.output_path = None;
        next.quick_outputs.clear();
        next.album_requested = false;
        next.status.clear();
        if command.tab_id != 0 && !command.op.starts_with("pane") {
            next.apply_tab_command(command, cancel)?;
            *self = next;
            return Ok(());
        }
        if command.op.starts_with("pane") {
            next.change_pane(command, cancel)?;
            *self = next;
            return Ok(());
        }
        let record = self.place == next.place
            && !matches!(command.op.as_str(), "back" | "forward" | "close");
        if !matches!(
            command.op.as_str(),
            "viewport" | "boxSelect" | "boxCommit" | "boxEnd" | "boxCancel" | "page"
        ) && let Ok(book) = next.book()
        {
            book.finish_box(false);
        }
        next.execute(command, cancel)?;
        if self.place != next.place && next.restored.is_none() {
            next.drive_query.clear();
        }
        if record && self.place != next.place {
            let from = self.visit_with(next.view_hint.clone());
            next.bookmark(&from);
            next.push_back(from);
            next.forward.clear();
        }
        *self = next;
        Ok(())
    }

    fn execute(&mut self, cmd: Command, cancel: &Cancel) -> Result<()> {
        if matches!(
            cmd.op.as_str(),
            "save" | "saveAs" | "discardLock" | "lock" | "refresh"
        ) && let Some(b) = self.active()
        {
            b.require_review()?;
        }
        if matches!(
            cmd.op.as_str(),
            "test" | "smart" | "extract" | "lock" | "save" | "saveAs"
        ) && self.active().is_some_and(|b| b.index.mount_only())
        {
            return Err("此镜像请挂载后浏览".into());
        }
        cancel.check()?;
        match cmd.op.as_str() {
            "externalEdit" | "reviewEdit" | "applyEdit" | "keepEdit" | "exportEdit"
            | "cleanEdit" | "launchFailed" | "reviewEdits" | "applyEdits" | "cleanEdits"
            | "keepEdits" => return self.external_action(cmd, cancel),
            "pin" => {
                let path = cmd
                    .paths
                    .first()
                    .map(PathBuf::as_path)
                    .or_else(|| self.local_dir())
                    .ok_or("请选择目录")?
                    .to_owned();
                self.pin(&path, cancel)?;
            }
            "shelf" => self.jump(Place::Shelf(cmd.value), cancel)?,
            "providers" => {}
            "intoShelf" => self.deposit(&cmd, cancel)?,
            "shelfFilter" => {
                let b = self.book()?;
                if b.listing.is_none() {
                    return Err("请先打开收集区".into());
                }
                if cmd.value == "days" {
                    b.days = cmd.id as u32;
                } else {
                    b.kind = cmd.value;
                }
                b.update(true)?;
            }
            "treeDrop" if cmd.paths.len() == 1 && cmd.paths[0].is_dir() => {
                self.pin(&cmd.paths[0], cancel)?
            }
            "treeDrop" => {
                let inspect = cmd.paths.len() == 1
                    && (cmd.paths[0].is_dir()
                        || foldarc_core::volumes::base(&cmd.paths[0]).is_some()
                        || foldarc_core::spanned::is_part(&cmd.paths[0])
                        || Format::from_path(&cmd.paths[0]).is_some()
                            && !Format::document(&cmd.paths[0]));
                self.execute(
                    Command {
                        op: if inspect { "open" } else { "new" }.into(),
                        ..cmd
                    },
                    cancel,
                )?;
            }
            "drop" => {
                let archives = cmd.paths.iter().all(|p| {
                    Format::from_path(p).is_some()
                        || foldarc_core::volumes::base(p).is_some()
                        || foldarc_core::spanned::is_part(p)
                });
                let single_dir = cmd.paths.len() == 1 && cmd.paths[0].is_dir();
                let op = if matches!(self.place, Place::Archive(..))
                    && self.active().is_some_and(|b| !b.locked)
                {
                    "add"
                } else if single_dir || archives {
                    "open"
                } else {
                    "new"
                };
                self.execute(
                    Command {
                        op: op.into(),
                        ..cmd
                    },
                    cancel,
                )?;
            }
            "home" => self.place = Place::Home,
            "systemLocation" => {
                let location = if cmd.value.is_empty() {
                    SystemLocation::root()
                } else {
                    SystemLocation::parse(&cmd.value).ok_or("未知系统位置")?
                };
                self.jump(Place::System(location), cancel)?;
            }
            "explore" if self.place == Place::Home => self.place = Place::system_root(),
            "manager" | "explore" => self.show_manager(cancel)?,
            "bench" => self.show_workspace(cancel)?,
            "resume" => self.resume_list(cancel)?,
            "back" | "forward" => self.travel(cmd.op == "forward", cancel)?,
            "new" => self.create(&cmd.paths, cancel)?,
            "packNow" | "packSeven" | "packEach" => {
                let (verb, paths) = match cmd.op.as_str() {
                    "packEach" => ("separate", self.selected_paths()?),
                    "packSeven" => ("7z", self.compression_inputs()?),
                    _ => ("zip", self.compression_inputs()?),
                };
                let files = pack_beside(&paths, verb, cancel)?;
                self.execute(
                    Command {
                        paths: files.clone(),
                        ..Command::new("locateResult")
                    },
                    cancel,
                )?;
                self.output_path = files.first().cloned();
                self.status = format!("已创建 {} 个压缩包", files.len());
                self.quick_outputs = files;
            }
            "locateResult" => {
                let path = cmd.paths.first().ok_or("未选中搜索结果")?;
                let parent = path.parent().ok_or("无法定位所在目录")?;
                if !parent.is_dir() {
                    return Err("所在目录已移动或不可用".into());
                }
                if cmd.paths.iter().any(|p| p.parent() != Some(parent)) {
                    return Err("请选择同一目录中的项目".into());
                }
                // Navigation refreshes a different location. A reveal in the current
                // folder can precede its filesystem notification (e.g. after saving).
                let previous = self.place.clone();
                self.open(parent, "", cancel)?;
                if self.place == previous {
                    self.book()?.reload(cancel)?;
                }
                self.book()?
                    .focus_children(cmd.paths.iter().map(PathBuf::as_path))?;
            }
            "address" => {
                let address = cmd
                    .paths
                    .first()
                    .map(|p| p.to_string_lossy())
                    .unwrap_or_else(|| (&cmd.value).into());
                self.address(&address, &cmd.password, cancel)?;
            }
            "open" => {
                let mut paths = cmd.paths;
                if paths.is_empty() && !cmd.value.trim().is_empty() {
                    let value = cmd.value.trim().trim_matches('"');
                    if value.contains("!/") && !Path::new(value).exists() {
                        return self.address(value, &cmd.password, cancel);
                    }
                    paths.push(PathBuf::from(value));
                }
                let first_new = self.tabs.len();
                let mut errors = Vec::new();
                let mut first = None;
                for path in paths {
                    match self.open(&path, &cmd.password, cancel) {
                        Ok(()) => {
                            if first.is_none() {
                                first = Some(self.place.clone());
                            }
                        }
                        Err(e) => errors.push(format!("{}  {e}", path.display())),
                    }
                }
                cancel.check()?;
                if let Some(place) = first {
                    group::arrange(&mut self.tabs[first_new..], cancel)?;
                    self.jump(place, cancel)?;
                    self.status = errors.join(" · ");
                } else if !errors.is_empty() {
                    return Err(errors.join("\n").into());
                }
            }
            "renameRoot" => {
                let key = self.book()?.id;
                if key == 0 {
                    return Err("请选择压缩包根节点".into());
                }
                let name = cmd.value.trim();
                foldarc_core::archive::component(name)?;
                let book = self.book()?;
                if !book.index.location.is_absolute() {
                    let ext = book
                        .index
                        .location
                        .extension()
                        .and_then(|e| e.to_str())
                        .unwrap_or("zip");
                    let label = if name.to_lowercase().ends_with(&format!(".{ext}")) {
                        name.to_owned()
                    } else {
                        format!("{name}.{ext}")
                    };
                    foldarc_core::archive::component(&label)?;
                    book.index = Arc::new(
                        book.draft
                            .as_ref()
                            .ok_or("请先打开草稿")?
                            .catalog(Path::new(&label))?,
                    );
                    book.dirty = true;
                } else {
                    book.alias = Some(name.to_owned());
                }
            }
            "reorder" => {
                let to: usize = cmd.value.parse()?;
                let src = self
                    .tabs
                    .iter()
                    .position(|t| t.id == cmd.id)
                    .ok_or("原标签已关闭")?;
                let dst = self
                    .tabs
                    .iter()
                    .position(|t| t.id == to)
                    .ok_or("目标标签已关闭")?;
                let b = self.tabs.remove(src);
                self.tabs.insert(dst, b);
            }
            "foldArchive" => {
                let book = self.book()?;
                book.tree_limit = tree::PAGE;
                let folds = Arc::make_mut(&mut book.branches);
                folds.clear();
                if book.dir != ROOT {
                    let mut id = book.dir;
                    while book.index.info(id).parent != ROOT {
                        id = book.index.info(id).parent;
                    }
                    folds.insert(book.index.relative(id), false);
                }
            }
            "moreDirs" => {
                let book = self.book()?;
                book.tree_limit = (book.tree_limit + tree::PAGE).min(tree::MAX_ROWS);
            }
            "pinnedDir" => {
                let book = self
                    .active()
                    .filter(|b| b.id == cmd.id)
                    .ok_or("标签已切换")?;
                self.jump(Place::Pinned(book.id, PathBuf::from(&cmd.value)), cancel)?;
            }
            "branch" => {
                let book = self.book()?;
                let root = cmd.value == "root";
                if !root && (cmd.id >= book.index.len() || !book.index.is_dir(cmd.id)) {
                    return Err("该目录已变化，请刷新后重试".into());
                }
                let member = if root { ROOT } else { cmd.id };
                let path = book.index.relative(member);
                let was_open = book
                    .branches
                    .get(&path)
                    .copied()
                    .unwrap_or_else(|| book.index.under(book.dir, member));
                Arc::make_mut(&mut book.branches).insert(path, !was_open);
            }
            "rootDir" => {
                let book = self
                    .active()
                    .filter(|b| b.id == cmd.id)
                    .ok_or("标签已切换")?;
                let root = match &book.pinned {
                    Some(dir) => Place::Pinned(book.id, dir.clone()),
                    None => Place::Archive(book.id, String::new()),
                };
                self.jump(root, cancel)?;
            }
            "switch" => {
                let t = self
                    .tabs
                    .iter()
                    .find(|b| b.id == cmd.id)
                    .ok_or("标签已关闭")?;
                self.jump(t.place(), cancel)?;
            }
            "close" => self.close(cmd.id, cmd.confirmed, cancel)?,
            "up" if self.place.system().is_some() => self.drive_query.clear(),
            "up" if self.active().is_some_and(|b| !b.query.is_empty()) => {
                let book = self.book()?;
                book.query.clear();
                book.update(true)?;
            }
            "up" if matches!(self.place, Place::Pinned(..)) => {
                let b = self.active().ok_or("文件夹未打开")?;
                let child = b.index.location.clone();
                let parent = child.parent();
                let place = match parent {
                    Some(p) if b.pinned.as_deref() != Some(b.index.location.as_path()) => {
                        Place::Pinned(b.id, p.to_owned())
                    }
                    Some(p) => Place::Folder(p.to_owned()),
                    None => Place::system_root(),
                };
                self.jump(place, cancel)?;
                if let Ok(b) = self.book() {
                    let _ = b.focus_child(&child);
                }
            }
            "up" if matches!(self.place, Place::Shelf(_)) => self.place = Place::Desk,
            "up" => {
                let b = self.book()?;
                if b.dir == ROOT {
                    if let Some(n) = &b.nested {
                        let origin = n.origin.clone();
                        let parent = if matches!(origin,Place::Archive(id,_) if self.tabs.iter().any(|b|b.id==id))
                        {
                            origin
                        } else {
                            Place::Desk
                        };
                        return self.jump(parent, cancel);
                    }
                    let path = b
                        .index
                        .location
                        .parent()
                        .filter(|s| !s.as_os_str().is_empty())
                        .map(Path::to_owned);
                    let folder = b.index.format == Format::Folder;
                    let next = path.map(Place::Folder).unwrap_or(if folder {
                        Place::system_root()
                    } else {
                        Place::Desk
                    });
                    let child = b.index.location.clone();
                    self.jump(next, cancel)?;
                    if let Ok(parent) = self.book() {
                        let _ = parent.focus_child(&child);
                    }
                } else {
                    let child = b.dir;
                    b.change_dir(b.index.info(b.dir).parent)?;
                    b.pick(child, false, false)?;
                    b.reveal_focus();
                    self.place = Place::Archive(b.id, b.index.relative(b.dir));
                }
            }
            "select" if self.place.system().is_some() => {}
            "select" => self.book()?.pick(cmd.id, cmd.multi, cmd.range)?,
            "focusFirst" | "focusLast" | "focusNext" | "focusPrev" => {
                self.book()?.move_focus(&cmd)?
            }
            "viewport" => self.book()?.viewport(&cmd)?,
            "boxSelect" | "boxCommit" => self.book()?.box_select(&cmd)?,
            "boxEnd" | "boxCancel" => self.book()?.finish_box(cmd.op == "boxCancel"),
            "none" | "selectParent" | "invert" => {
                let b = self.book()?;
                if cmd.op == "selectParent" {
                    b.start = 0;
                }
                b.selected = if cmd.op != "invert" {
                    Arc::default()
                } else {
                    Arc::new(
                        b.order
                            .iter()
                            .copied()
                            .filter(|i| !b.selected.contains(i))
                            .collect(),
                    )
                };
                if cmd.op != "invert" {
                    b.anchor = None;
                }
                b.focus = b
                    .anchor
                    .and_then(|id| b.order.iter().position(|&i| i == id));
            }
            "all" => {
                let b = self.book()?;
                b.selected = Arc::new(b.order.iter().copied().collect());
            }
            "enter" => {
                let b = self.book()?;
                let id = if cmd.value == "picked" {
                    b.selected_one()?
                } else {
                    cmd.id
                };
                if id >= b.index.len() {
                    return Err("条目已更改".into());
                }
                if cmd.internal_viewer
                    && frame::icon(b.index.name(id), b.index.is_dir(id)) == "picture"
                {
                    b.pick(id, false, false)?;
                    b.reveal_focus();
                    self.album_requested = true;
                } else if b.index.format == Format::Folder {
                    let file = if let Some(l) = &b.listing {
                        l.entry(id)?.source()?
                    } else {
                        b.index.location.join(b.index.name(id))
                    };
                    if b.index.is_dir(id)
                        || foldarc_core::volumes::base(&file).is_some()
                        || foldarc_core::spanned::is_part(&file)
                        || (Format::from_path(&file).is_some() && !Format::document(&file))
                    {
                        self.open(&file, &cmd.password, cancel)?;
                    } else {
                        self.open_external = Some(file);
                    }
                } else if b.index.is_dir(id) {
                    b.change_dir(id)?;
                    self.place = Place::Archive(b.id, b.index.relative(id));
                } else {
                    self.member(id, &cmd.password, cancel)?;
                }
            }
            "page" => {
                let b = self.book()?;
                b.limit = PAGE;
                b.start = cmd.id.min(b.order.len().saturating_sub(1) / PAGE) * PAGE;
            }
            "search" | "liveSearch" if self.place.system().is_some() => {
                self.drive_query = cmd.value.trim().to_owned();
            }
            "search" | "liveSearch" => {
                let b = self.book()?;
                b.query = cmd.value.trim().to_owned();
                b.update_order(true, cmd.search_in_pane)?;
            }
            "sort" => {
                let b = self.book()?;
                let key = match cmd.value.as_str() {
                    "size" => Sort::Size,
                    "type" => Sort::Type,
                    "modified" => Sort::Modified,
                    "packed" => Sort::Packed,
                    "ratio" => Sort::Ratio,
                    _ => Sort::Name,
                };
                b.desc = key == b.sort && !b.desc;
                b.sort = key;
                b.update(false)?;
            }
            "refresh" if matches!(self.place, Place::System(_) | Place::Desk) => {}
            "refresh" if matches!(self.place, Place::Shelf(_)) => {
                let Place::Shelf(id) = self.place.clone() else {
                    unreachable!()
                };
                self.load_shelf(&id, true, cancel)?;
            }
            "refresh" => {
                let b = self.book()?;
                if b.draft.is_some() {
                    return Err("请先保存或关闭当前草稿".into());
                }
                b.reload(cancel)?;
            }
            "discardLock" => {
                if !matches!(self.place, Place::Archive(..)) {
                    return Err("请先打开压缩包".into());
                }
                let book = self.book()?;
                if book.locked || book.draft.is_none() || !book.index.location.is_absolute() {
                    return Err("只能放弃已有压缩包的编辑".into());
                }
                let password = if cmd.password.is_empty() {
                    book.password.clone()
                } else {
                    cmd.password
                };
                let index = Catalog::open(&book.index.location, &password, cancel)?;
                if index.format == Format::Folder {
                    return Err("原压缩包已被替换".into());
                }
                let dir = index
                    .directory(&book.index.relative(book.dir))
                    .unwrap_or(ROOT);
                let mut original = Book::new(book.id, index, password)?;
                original.alias.clone_from(&book.alias);
                original.nested.clone_from(&book.nested);
                original.change_dir(dir)?;
                original.restore_rows(&book.remember_rows())?;
                cancel.check()?;
                *book = original;
                self.place = book.place();
            }
            "lock" if !matches!(self.place, Place::Archive(..)) => {
                return Err("请先打开压缩包".into());
            }
            "lock" => {
                let b = self.book()?;
                if b.locked && b.draft.is_none() {
                    b.draft = Some(Arc::new(Draft::edit(b.index.clone())?));
                }
                b.locked = !b.locked;
                if b.locked && b.dirty {
                    self.status = "已锁定，未保存的修改仍在本窗口".into();
                }
            }
            "add" | "mkdir" | "newfile" | "rename" | "remove" => {
                let b = self.book()?;
                if let Some(l) = &b.listing {
                    let key = l.spec.id.clone();
                    match cmd.op.as_str() {
                        "rename" => l.entry(b.selected_one()?)?.rename(&cmd.value)?,
                        "remove" => l.remove(&b.selected.iter().copied().collect::<Vec<_>>())?,
                        _ => return Err("收集区不支持此操作".into()),
                    }
                    return self.load_shelf(&key, true, cancel);
                }
                if b.index.format == Format::Folder {
                    return b.local_edit(&cmd);
                }
                let dir = b.index.relative(b.dir);
                let full = if dir.is_empty() {
                    cmd.value.clone()
                } else {
                    format!("{dir}/{}", cmd.value)
                };
                match cmd.op.as_str() {
                    "add" => b.editable()?.add(&dir, &cmd.paths, cancel)?,
                    "mkdir" | "newfile" => {
                        foldarc_core::archive::component(&cmd.value)?;
                        b.editable()?.create(&full, cmd.op == "mkdir")?;
                    }
                    "rename" => {
                        let path = b.index.relative(b.selected_one()?);
                        b.editable()?.rename(&path, &cmd.value)?;
                    }
                    _ => {
                        let names = b
                            .selected
                            .iter()
                            .map(|&id| b.index.relative(id))
                            .collect::<Vec<_>>();
                        if names.is_empty() {
                            return Err("请先选择要移除的文件".into());
                        }
                        b.editable()?.remove(&names);
                    }
                }
                b.refresh_draft()?;
            }
            "compress" => {
                let files = self.compression_inputs()?;
                self.create(&files, cancel)?;
            }
            "save" => {
                let path = cmd.paths.first().ok_or("请选择保存位置")?;
                let b = self.book()?;
                if b.locked {
                    return Err("请先解锁".into());
                }
                let result = b.write_archive(path, &cmd, cancel)?;
                let actual = result.location.clone();
                let mut saved = Book::new(b.id, result, cmd.password)?;
                saved.published = true;
                if b.index.location.is_absolute() {
                    saved.alias = b.alias.take();
                }
                *b = saved;
                self.place = Place::Archive(b.id, String::new());
                self.status = format!("已保存 {}", actual.display());
                self.output_path = Some(actual);
            }
            "password" => {
                let b = self.book()?;
                let id = b.encrypted_member.ok_or("此压缩包没有加密文件")?;
                if cmd.password.is_empty() {
                    return Err("请输入压缩包密码".into());
                }
                b.index
                    .write_member(id, &mut std::io::sink(), &cmd.password, cancel)?;
                b.password = cmd.password;
                self.status = "已验证密码".into();
            }
            "test" | "extract" | "smart" => {
                // A disk context action captures its source before the menu closes.
                // Open and extract in one transaction, including password retries.
                if let Some(source) = &cmd.shell_source {
                    if !cmd.paths.is_empty() || !source.symlink_metadata()?.is_file() {
                        return Err("请选择一个本地压缩包".into());
                    }
                    self.open(source, &cmd.password, cancel)?;
                } else if let Some(source) = &cmd.smart_source {
                    if self.local_dir().is_none()
                        || self.selected_paths()?.as_slice() != std::slice::from_ref(source)
                        || !source.symlink_metadata()?.is_file()
                    {
                        return Err("请重新选择本地压缩包".into());
                    }
                    self.open(source, &cmd.password, cancel)?;
                    if !self.book()?.index.owns_source(source) {
                        return Err("压缩包路径已更改".into());
                    }
                }
                let mut reveal = None;
                let mut output = None;
                let b = self.book()?;
                if b.dirty {
                    return Err("请先保存当前更改".into());
                }
                let password = if cmd.password.is_empty() {
                    b.password.clone()
                } else {
                    cmd.password
                };
                let result = if cmd.op == "test" {
                    b.index.verify(&password, cancel)?;
                    "校验通过".to_string()
                } else {
                    let parent = cmd
                        .paths
                        .first()
                        .map(PathBuf::as_path)
                        .or_else(|| b.output_file().parent())
                        .ok_or("请选择输出目录")?;
                    let ids = if cmd.smart_source.is_some() || cmd.shell_source.is_some() {
                        Vec::new()
                    } else {
                        b.selected.iter().copied().collect::<Vec<_>>()
                    };
                    let dest = if cmd.op == "smart" {
                        b.index.smart_extract(parent, &ids, &password, cancel)?
                    } else {
                        let dest = b.index.suggested_directory(parent);
                        b.index.extract(&dest, &ids, &password, cancel)?;
                        dest
                    };
                    if cmd.reveal_output {
                        // Never launch a directly extracted file.
                        reveal = Some(if dest.is_dir() {
                            dest.clone()
                        } else {
                            parent.to_owned()
                        });
                    }
                    output = Some(dest.clone());
                    format!("已解压至 {}", dest.display())
                };
                b.password = password;
                self.open_external = reveal;
                self.output_path = output;
                self.status = result;
            }
            _ => return Err(format!("未知操作 {}", cmd.op).into()),
        }
        Ok(())
    }
}
