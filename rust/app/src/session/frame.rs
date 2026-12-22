use super::*;
use serde_json::{Value, json};

pub struct Frame {
    pub local_children: Option<Arc<Vec<PathBuf>>>,
    pub edit_probe: Option<EditProbe>,
    pub glide: Option<GlideSource>,
    pub tiles: Option<TileSource>,
    pub view: Value,
    pub preview: Option<Preview>,
    pub external: Option<PathBuf>,
}

#[derive(Clone)]
pub struct Preview {
    album: Option<Arc<Album>>,
    position: usize,
    record: Option<crate::shelf::Record>,
    catalog: Arc<Catalog>,
    draft: Option<Arc<Draft>>,
    password: String,
    id: usize,
}

// Build the picture sequence on the session worker only when the viewer
// opens. The side pane never scans the directory or holds an extra order.
struct Album {
    ids: Vec<usize>,
    listing: Option<Arc<Listing>>,
}

impl Preview {
    pub fn sequence(&self) -> Option<(usize, usize)> {
        self.album.as_ref().map(|a| (self.position, a.ids.len()))
    }
    pub fn at(&self, pos: usize) -> Option<Self> {
        let album = self.album.as_ref()?;
        let id = *album.ids.get(pos)?;
        Some(Self {
            position: pos,
            id,
            record: album.listing.as_ref().and_then(|l| l.list.get(id)).cloned(),
            ..self.clone()
        })
    }
    pub fn side_preview(&self) -> Self {
        Self {
            album: None,
            position: 0,
            ..self.clone()
        }
    }
    pub fn local_archive_path(&self) -> Option<PathBuf> {
        (self.catalog.format == Format::Folder && self.record.is_none() && self.draft.is_none())
            .then(|| self.catalog.location.join(self.filename()))
    }
    pub fn size(&self) -> u64 {
        self.catalog.size(self.id)
    }
    pub fn is_image(&self) -> bool {
        icon(self.catalog.name(self.id), false) == "picture"
    }
    pub fn filename(&self) -> &str {
        self.catalog.name(self.id)
    }
    pub fn bytes(&self, cancel: &Cancel) -> Result<Vec<u8>> {
        let limit = if self.is_image() { 24 << 20 } else { 96 << 10 };
        if self.is_image() && self.catalog.size(self.id) > limit as u64 {
            return Err("图片较大，已暂停预览".into());
        }
        self.prefix(limit, cancel)
    }
    pub fn prefix(&self, limit: usize, cancel: &Cancel) -> Result<Vec<u8>> {
        if let Some(r) = &self.record {
            return r.read_prefix(limit, cancel);
        }
        if let Some(draft) = &self.draft {
            draft.preview(
                self.catalog.info(self.id).ordinal,
                limit,
                &self.password,
                cancel,
            )
        } else {
            self.catalog.preview(self.id, limit, &self.password, cancel)
        }
    }
}

pub fn icon(name: &str, dir: bool) -> &'static str {
    if dir {
        return "folder";
    }
    if Format::from_path(Path::new(name)).is_some()
        || foldarc_core::volumes::base(Path::new(name)).is_some()
        || foldarc_core::spanned::is_part(Path::new(name))
    {
        return "zip";
    }
    match name
        .rsplit('.')
        .next()
        .unwrap_or("")
        .to_ascii_lowercase()
        .as_str()
    {
        "png" | "webp" | "jpg" | "jpeg" | "gif" | "bmp" | "ico" | "qoi" | "tif" | "tiff"
        | "svg" => "picture",
        "xlsx" | "xls" | "csv" => "sheet",
        "pptx" | "ppt" => "slide",
        _ => "text",
    }
}

pub fn bytes(value: u64) -> String {
    if value < 1024 {
        return format!("{value} B");
    }
    let mut f = value as f64;
    for unit in ["KiB", "MiB", "GiB", "TiB", "PiB"] {
        f /= 1024.0;
        if f < 1024.0 {
            return format!("{f:.1} {unit}");
        }
    }
    format!("{value} B")
}

fn node(
    op: &str,
    id: usize,
    name: &str,
    path: &str,
    icon: &str,
    active: bool,
    child: bool,
) -> Value {
    json!({"op":op,"id":id,"name":name,"path":path,"icon":icon,"active":active,"child":child,
        "indent":if child||icon=="drive" {"indent1"} else {""},"tab":op=="switch","branch":op=="switch"||icon=="drive"||op=="systemLocation","open":active||op=="systemLocation"})
}

pub(super) fn sort_key(sort: Sort) -> &'static str {
    match sort {
        Sort::Name => "name",
        Sort::Size => "size",
        Sort::Type => "type",
        Sort::Modified => "modified",
        Sort::Packed => "packed",
        Sort::Ratio => "ratio",
    }
}

pub(super) fn row(c: &Catalog, id: usize, checked: bool, search: bool) -> Value {
    let name = c.name(id);
    let dir = c.is_dir(id);
    let ext = name
        .rsplit_once('.')
        .map(|(_, e)| e)
        .filter(|e| !e.is_empty() && e.len() <= 16);
    let display = if search {
        c.relative(id)
    } else {
        name.to_owned()
    };
    let kind = if dir {
        "目录".into()
    } else {
        ext.unwrap_or("文件").to_uppercase()
    };
    let size = if dir && c.format == Format::Folder {
        "—".into()
    } else {
        bytes(c.size(id))
    };
    let icon_name = match icon(name, dir) {
        "folder" => "dir",
        "zip" => "archive",
        "picture" => "image",
        s => s,
    };
    json!({"op":"enter","id":id,"name":display,"type":kind,"size":size,
        "mark":if checked{"✓"}else{""},"iconName":icon_name,"ratio":c.savings(id).map_or_else(||"\u{2014}".to_owned(),|s|format!("{s:.1}%")),"packed":c.info(id).packed.map(bytes).unwrap_or_default(),"mtime":c.info(id).modified,
        "icon":icon(name,dir),"selected":checked,"path":"","encrypted":c.info(id).encrypted})
}

/// Keep the trail to the current folder visible even when a directory contains
/// thousands of siblings. Expanded siblings are read from the existing index.
fn book_tree(tree: &mut Vec<Value>, book: &Book) -> bool {
    let catalog = &book.index;
    let mut route = std::collections::HashMap::new();
    let mut id = book.dir;
    while id != ROOT {
        let parent = catalog.info(id).parent;
        route.insert(parent, id);
        id = parent;
    }
    // Keep only one cursor per open ancestor, even for very deep archives.
    let mut left = book.tree_limit;
    let mut more = false;
    let mut stack = Vec::new();
    let mut parent = ROOT;
    loop {
        let dirs = book.directories(parent);
        let focus = route
            .get(&parent)
            .and_then(|id| dirs.iter().position(|d| d == id));
        let range = tree::window(dirs.len(), focus, left);
        more |= range.len() < dirs.len();
        stack.push((dirs, range, focus));
        loop {
            let depth = stack.len();
            let Some((dirs, range, focus)) = stack.last_mut() else {
                return more;
            };
            if left == 0 && range.start < range.end {
                if let Some(pos) = focus.filter(|pos| range.contains(pos)) {
                    more |= range.len() > 1;
                    *range = pos..pos + 1;
                } else {
                    more = true;
                    *range = 0..0;
                }
            }
            let Some(pos) = range.next() else {
                stack.pop();
                continue;
            };
            left = left.saturating_sub(1);
            let id = dirs[pos];
            let path = catalog.relative(id);
            let branch = catalog.children(id).iter().any(|&i| catalog.is_dir(i));
            let open = branch
                && book
                    .branches
                    .get(&path)
                    .copied()
                    .unwrap_or(Some(pos) == *focus);
            let mut row = node(
                "enter",
                id,
                catalog.name(id),
                "",
                "folder",
                id == book.dir,
                true,
            );
            row["indent"] = json!(format!("indent{}", depth.min(8)));
            row["branch"] = json!(branch);
            row["branchPath"] = if catalog.format == Format::Folder {
                json!(catalog.location.join(&path))
            } else {
                json!(format!("{}!/{path}", book.address()))
            };
            row["open"] = json!(open);
            tree.push(row);
            if open {
                parent = id;
                break;
            }
        }
    }
}

impl Book {
    fn visible_rows(&self) -> Vec<Value> {
        GlideSource::from(self).rows(self.start, self.limit)
    }
}

/// Separate from the scroll layer, which only needs names and order.
#[derive(Clone)]
pub struct TileSource {
    index: Arc<Catalog>,
    listing: Option<Arc<Listing>>,
    draft: Option<Arc<Draft>>,
    password: String,
}
impl From<&Book> for TileSource {
    fn from(b: &Book) -> Self {
        Self {
            index: b.index.clone(),
            listing: b.listing.clone(),
            draft: b.draft.clone(),
            password: b.password.clone(),
        }
    }
}
impl TileSource {
    pub fn same_content(&self, other: &Self) -> bool {
        Arc::ptr_eq(&self.index, &other.index)
            && self.password == other.password
            && match (&self.draft, &other.draft) {
                (Some(a), Some(b)) => Arc::ptr_eq(a, b),
                (None, None) => true,
                _ => false,
            }
    }
    pub fn picture(&self, id: usize) -> Option<Preview> {
        if id >= self.index.len() || icon(self.index.name(id), self.index.is_dir(id)) != "picture" {
            return None;
        }
        Some(Preview {
            id,
            position: 0,
            album: None,
            catalog: self.index.clone(),
            password: self.password.clone(),
            draft: self.draft.clone(),
            record: self.listing.as_ref().and_then(|l| l.list.get(id)).cloned(),
        })
    }
}

/// Share the exact order and selection with the scroll canvas. The UI can
/// paint an arbitrary visible range before the worker replies, without
/// copying the directory or retaining the book's password and draft.
pub struct GlideSource {
    index: Arc<Catalog>,
    order: Arc<Vec<usize>>,
    selected: Arc<BTreeSet<usize>>,
    listing: Option<Arc<Listing>>,
    query: String,
}

impl From<&Book> for GlideSource {
    fn from(book: &Book) -> Self {
        Self {
            index: book.index.clone(),
            order: book.order.clone(),
            selected: book.selected.clone(),
            listing: book.listing.clone(),
            query: book.query.clone(),
        }
    }
}

impl GlideSource {
    pub fn rows(&self, start: usize, limit: usize) -> Vec<Value> {
        let ids = self.order.iter().skip(start).take(limit);
        let mut rows: Vec<_> = ids
            .map(|&id| {
                row(
                    &self.index,
                    id,
                    self.selected.contains(&id),
                    !self.query.is_empty(),
                )
            })
            .collect();
        if let Some(l) = &self.listing {
            for item in &mut rows {
                let r = &l.list[item["id"].as_u64().unwrap_or_default() as usize];
                if r.kind() == "text" && !r.summary().is_empty() {
                    item["name"] =
                        json!(r.summary().split_whitespace().collect::<Vec<_>>().join(" "));
                }
                if r.unresolved() {
                    item["type"] = json!("引用已失效");
                } else if r.is_reference() {
                    item["type"] = json!(format!(
                        "{} · 引用",
                        item["type"].as_str().unwrap_or_default()
                    ));
                }
            }
        }
        if !self.query.is_empty() {
            let mut q = foldarc_core::Search::new(&self.query);
            for item in &mut rows {
                item["Hits"] =
                    json!(q.highlights(item["name"].as_str().unwrap_or_default(), false));
            }
        }
        rows
    }
}

impl Session {
    /// A scroll never changes the selection, preview or navigation tree.
    /// Build only the fields consumed by the row mounting path.
    pub fn viewport_frame(&self) -> Frame {
        let mut view = json!({"start":0,"page":0,"count":0,"rows":[]});
        if let Some(b) = self.active() {
            view["start"] = json!(b.start);
            view["page"] = json!(b.start / PAGE);
            view["count"] = json!(b.order.len());
            view["rows"] = Value::Array(b.visible_rows());
        }
        Frame {
            local_children: None,
            edit_probe: None,
            glide: None,
            tiles: None,
            view,
            preview: None,
            external: None,
        }
    }

    pub fn frame(&self, roots: &[(String, PathBuf)]) -> Frame {
        let home = self.place == Place::Home;
        let system = self.place.system();
        let root = SystemLocation::root();
        let desk = self.place == Place::Desk;
        let archive = matches!(self.place, Place::Archive(..));
        let pinned = matches!(self.place, Place::Pinned(..));
        let roots_edit = self.copy_roots();
        let mut v = json!({
            "hasCopies":!roots_edit.is_empty(),"copyRoot":roots_edit,
            "home":home,"desk":desk,"archive":archive,
            "workspace":self.place.in_workspace(),"hasBook":self.resume.is_some(),
            "canBack":!self.back.is_empty(),"canForward":!self.forward.is_empty(),"canUp":false,
            "openTabs":self.tabs.iter().map(|t|t.id).collect::<Vec<_>>(),
            "hasDirty":self.tabs.iter().any(|t| t.dirty),
            "status":self.status,"dirty":false,"locked":true,"saved":false,
            "address":"","rows":[],"tree":[],"query":"","kind":"","title":"",
            "start":0,"focus":null,"count":0,"selected":0,"page":0,"pages":1,"tab":0,"name":"",
            "description":"","estimate":"","previewTitle":"","previewInfo":"","previewSize":"","summary":"","sort":"","desc":false
        });
        v["locationGrid"] = json!(system.is_some());
        v["systemId"] = json!(system.map_or("", SystemLocation::id));
        v["systemTitle"] = json!(root.title());
        v["systemIcon"] = json!(system.map_or("", SystemLocation::icon));
        v["Actions"] = json!(system.map_or(
            crate::locations::Actions::DIRECTORY,
            SystemLocation::actions
        ));
        let mut rows = Vec::new();
        let mut tree = Vec::new();
        let mut tree_truncated = false;
        let mut preview = None;
        let shelf = matches!(self.place, Place::Shelf(_));
        v["ShelfTop"] = json!(shelf);
        v["Shelf"] = json!(0);
        v["shelfID"] = json!("");
        v["clipFormat"] = json!("");
        if !home {
            for (i, s) in self.providers.iter().enumerate() {
                let active = matches!(&self.place,Place::Shelf(id) if *id==s.id);
                tree.push(node(
                    "shelf",
                    i,
                    &s.name,
                    &s.id,
                    if s.history() { "paste" } else { "station" },
                    active,
                    false,
                ));
            }
        }
        v["pinned"] = json!(pinned);
        if archive || desk || shelf || pinned {
            for t in &self.tabs {
                let active =
                    matches!(self.place,Place::Archive(id,_)|Place::Pinned(id,_) if id==t.id);
                let label = t.title();
                let tip = if t.nested.is_none() && t.index.location.is_absolute() {
                    t.pinned
                        .as_ref()
                        .unwrap_or(&t.index.location)
                        .to_string_lossy()
                        .into_owned()
                } else {
                    String::new()
                };
                let mut root = node(
                    "switch",
                    t.id,
                    &label,
                    &tip,
                    if t.pinned.is_some() { "folder" } else { "zip" },
                    active,
                    false,
                );
                root["dirty"] = json!(t.dirty);
                root["focused"] = json!(active);
                root["active"] = json!(active && t.dir == ROOT);
                let open = active && t.branches.get("").copied().unwrap_or(true);
                root["open"] = json!(open);
                root["branch"] = json!(t.index.children(ROOT).iter().any(|&id| t.index.is_dir(id)));
                tree.push(root);
                if open {
                    tree_truncated |= book_tree(&mut tree, t);
                }
            }
        } else if !home {
            for (i, (label, path)) in roots.iter().enumerate() {
                let active = matches!(&self.place,Place::Folder(p) if p==path);
                let icon = if path.parent().is_none() {
                    "drive"
                } else {
                    match label.as_str() {
                        "主目录" => "home",
                        "桌面" => "display",
                        "下载" => "download",
                        "文档" => "text",
                        "图片" => "picture",
                        "音乐" => "music",
                        "视频" => "play",
                        _ => "folder",
                    }
                };
                if icon == "drive" && !tree.iter().any(|n| n["op"] == "systemLocation") {
                    tree.push(node(
                        "systemLocation",
                        0,
                        root.title(),
                        root.id(),
                        root.icon(),
                        system == Some(root),
                        false,
                    ));
                }
                let mut n = node(
                    "address",
                    i,
                    label,
                    &path.to_string_lossy(),
                    icon,
                    active,
                    false,
                );
                if system.is_some() {
                    n["size"] = json!("");
                    n["type"] = json!(if icon == "drive" {
                        "驱动器"
                    } else {
                        "目录"
                    });
                    rows.push(n.clone());
                }
                // Build the visible path from the current location. Never enumerate
                // unrelated folders or trigger a network lookup to draw the sidebar.
                let route = match &self.place {
                    Place::Folder(current) if icon == "drive" => current.strip_prefix(path).ok(),
                    _ => None,
                };
                n["open"] = json!(active || route.is_some());
                tree.push(n);
                if let Some(route) = route {
                    let mut cursor = path.clone();
                    let mut parts = route.iter().peekable();
                    let mut depth = 1;
                    while let Some(part) = parts.next() {
                        cursor.push(part);
                        depth = (depth + 1).min(6);
                        let leaf = parts.peek().is_none();
                        let mut item = node(
                            "address",
                            tree.len(),
                            &part.to_string_lossy(),
                            &cursor.to_string_lossy(),
                            "folder",
                            leaf,
                            true,
                        );
                        item["indent"] = json!(format!("indent{depth}"));
                        item["branch"] = json!(!leaf);
                        item["open"] = json!(!leaf);
                        tree.push(item);
                    }
                }
            }
        }
        let mut pairs = Vec::new();
        let mut crumbs = Vec::new();
        v["local"] =
            json!(pinned || shelf || matches!(self.place, Place::Folder(_) | Place::System(_)));
        if let Some(b) = self.active() {
            let c = &b.index;
            let dir = c.relative(b.dir);
            let title = if pinned && b.pinned.as_ref() != Some(&c.location) {
                c.location
                    .file_name()
                    .unwrap_or(c.location.as_os_str())
                    .to_string_lossy()
                    .into_owned()
            } else if b.dir == ROOT {
                b.title()
            } else {
                c.name(b.dir).to_owned()
            };
            let mut address = b.address();
            v["Depth"] = json!(b.nested.as_ref().map_or(0, |n| n.depth));
            if shelf {
                address = String::new();
            } else if archive {
                // Trace the original chain, never a nested reader's temporary path.
                let mut ancestor = b;
                while let Some(nested) = &ancestor.nested {
                    let Place::Archive(parent_id, parent_dir) = &nested.origin else {
                        break;
                    };
                    let Some(parent) = self.tabs.iter().find(|book| book.id == *parent_id) else {
                        break;
                    };
                    let parent_path = parent.address();
                    if !parent_dir.is_empty() {
                        let name = parent_dir.rsplit('/').next().unwrap_or_default();
                        crumbs.push(
                            json!({"name":name,"path":format!("{parent_path}!/{parent_dir}")}),
                        );
                    }
                    crumbs.push(json!({"name":parent.title(),"path":format!("{parent_path}!/")}));
                    ancestor = parent;
                }
                crumbs.reverse();
                crumbs.push(json!({"name":b.title(),"path":format!("{address}!/")}));
                let mut part = String::new();
                for name in dir.split('/').filter(|p| !p.is_empty()) {
                    if !part.is_empty() {
                        part.push('/');
                    }
                    part.push_str(name);
                    crumbs.push(json!({"name":name,"path":format!("{address}!/{part}")}));
                }
            } else {
                for path in c.location.ancestors().take(64) {
                    crumbs.push(json!({"name":path.file_name().unwrap_or(path.as_os_str()).to_string_lossy(),"path":path.to_string_lossy()}));
                }
                crumbs.reverse();
            }
            if !dir.is_empty() {
                address.push_str("!/");
                address.push_str(&dir);
            }
            rows = b.visible_rows();
            v["tab"] = json!(b.id);
            v["rootName"] = json!(b.title());
            v["title"] = json!(title);
            v["address"] = json!(address);
            v["target"] = if b.nested.is_some() {
                json!(b.title())
            } else if let Some(parent) = &b.output_dir {
                json!(parent.join(&c.location))
            } else {
                json!(c.location)
            };
            v["saved"] = json!(archive && c.location.is_absolute());
            if b.published && !b.dirty && b.nested.is_none() && archive && c.location.is_absolute()
            {
                v["packedFiles"] = json!(c.source_files());
            }
            v["canUpdate"] = json!(b.can_update());
            v["encrypted"] = json!(b.encrypted_member.is_some());
            v["needsPassword"] = json!(b.encrypted_member.is_some() && b.password.is_empty());
            v["folderSearch"] = json!(matches!(self.place, Place::Folder(_) | Place::Pinned(..)));
            v["hasSubfolders"] = json!(b.counts.1 != 0);
            v["query"] = json!(b.query);
            v["canUp"] = json!(
                !b.query.is_empty()
                    || c.format == Format::Folder
                    || b.dir != ROOT
                    || c.location.is_absolute()
            );
            v["kind"] = json!(c.format.label());
            v["dirty"] = json!(b.dirty);
            v["locked"] = json!(archive && b.locked);
            if archive && let Some(copy) = b.focused_copy() {
                v["editCopies"] =
                    Value::Array(b.external_edits.iter().map(|c| c.view(b)).collect());
                v["editCopy"] = copy.view(b);
                if b.external_edits.len() > 1 {
                    v["editTicket"] = json!(b.edit_ticket());
                }
                v["reuseEdit"] = json!(
                    b.selected_one()
                        .is_ok_and(|id| v["editCopy"]["member"] == b.index.relative(id))
                );
            }
            v["options"] = json!(archive && !b.locked);
            v["draft"] = json!(archive && !c.location.is_absolute());
            v["archiveRoot"] = json!(archive && b.dir == ROOT);
            v["emptyArchive"] = json!(archive && c.is_empty());
            v["allSelected"] = json!(!b.selected.is_empty() && b.selected.len() == b.order.len());
            v["selected"] = json!(b.selected.len());
            if let Some(l) = &b.listing {
                v["paths"] = json!(self.selected_paths().unwrap_or_default());
                v["title"] = json!(l.spec.name);
                v["address"] = json!(l.spec.name);
                v["target"] = json!("");
                v["canUp"] = json!(false);
                v["kind"] = json!(l.spec.name);
                v["Shelf"] = json!(if l.spec.history() { 1 } else { 2 });
                v["shelfID"] = json!(l.spec.id);
                v["shelfKind"] = json!(b.kind);
                v["shelfDays"] = json!(b.days);
                v["shelfUsage"] = json!(format!(
                    "{} / {} MiB  ·  {} 天",
                    bytes(l.usage),
                    l.spec.mib,
                    l.spec.days
                ));
            } else if c.format == Format::Folder {
                v["paths"] = json!(
                    b.selected
                        .iter()
                        .map(|&id| c.location.join(c.name(id)))
                        .collect::<Vec<_>>()
                );
            }

            v["count"] = json!(b.order.len());
            v["start"] = json!(b.start);
            v["focus"] = json!(b.focus);
            v["page"] = json!(b.start / PAGE);
            v["pages"] = json!(b.order.len().div_ceil(PAGE).max(1));
            v["sort"] = json!(sort_key(b.sort));
            v["desc"] = json!(b.desc);
            if let Ok(id) = b.selected_one() {
                v["name"] = json!(c.name(id));
                v["previewTitle"] = v["name"].clone();
                v["canOpenFile"] = json!(
                    !c.is_dir(id) && Session::check_external_type(Path::new(c.name(id))).is_ok()
                );
                v["mtime"] = json!(c.info(id).modified);
                let type_name = if c.is_dir(id) {
                    "文件夹".to_string()
                } else {
                    let ext = Path::new(c.name(id))
                        .extension()
                        .and_then(|e| e.to_str())
                        .filter(|s| s.len() <= 16)
                        .unwrap_or("文件")
                        .to_uppercase();
                    format!(
                        "{}  ·  {}{}",
                        ext,
                        bytes(c.size(id)),
                        if c.info(id).encrypted {
                            "  ·  已加密"
                        } else {
                            ""
                        }
                    )
                };
                v["previewInfo"] = json!(type_name);
                v["previewSize"] = json!(bytes(c.size(id)));
                if !c.is_dir(id) {
                    let mut album = None;
                    let mut position = 0;
                    if self.album_requested && icon(c.name(id), false) == "picture" {
                        let ids: Vec<_> = b
                            .order
                            .iter()
                            .copied()
                            .filter(|&i| icon(c.name(i), c.is_dir(i)) == "picture")
                            .collect();
                        if let Some(pos) = ids.iter().position(|&i| i == id) {
                            position = pos;
                            album = Some(Arc::new(Album {
                                ids,
                                listing: b.listing.clone(),
                            }));
                        }
                    }
                    preview = Some(Preview {
                        album,
                        position,
                        record: b.listing.as_ref().and_then(|l| l.list.get(id)).cloned(),
                        catalog: c.clone(),
                        draft: b.draft.clone(),
                        password: b.password.clone(),
                        id,
                    });
                }
            } else {
                v["previewTitle"] = if b.selected.is_empty() {
                    json!(title)
                } else {
                    json!(format!("已选 {} 项", b.selected.len()))
                };
                v["previewInfo"] = json!(format!(
                    "{}  ·  当前 {} 项",
                    c.format.label(),
                    b.order.len()
                ));
                let value = if !b.selected.is_empty() {
                    b.selected
                        .iter()
                        .fold(0u64, |s, &id| s.saturating_add(c.size(id)))
                } else if let Some((_, size)) = b.filtered {
                    size
                } else if b.dir == ROOT {
                    c.total
                } else {
                    c.size(b.dir)
                };
                v["previewSize"] = json!(bytes(value));
            }
            if let Some(l) = &b.listing {
                if b.selected.is_empty() {
                    v["previewTitle"] = json!(l.spec.name);
                    v["previewInfo"] = v["shelfUsage"].clone();
                    if l.broken > 0 {
                        v["status"] = json!(format!("已跳过 {} 条损坏记录", l.broken));
                    }
                } else if let Ok(id) = b.selected_one() {
                    let r = &l.list[id];
                    v["clipFormat"] = json!(r.format());
                    v["previewInfo"] = json!(if r.unresolved() {
                        "引用已失效"
                    } else if r.is_reference() {
                        "引用 · 原文件"
                    } else if l.spec.history() {
                        r.format()
                    } else {
                        "独立副本"
                    });
                }
            }
            if b.selected.is_empty() {
                let (files, folders) = b.counts;
                let at_root = b.dir == ROOT && b.query.is_empty() && !shelf;
                let (files, folders) = if at_root {
                    (files, folders)
                } else if let Some((dirs, _)) = b.filtered {
                    (b.order.len() - dirs, dirs)
                } else {
                    let dirs = b.order.iter().filter(|&&i| c.is_dir(i)).count();
                    (b.order.len() - dirs, dirs)
                };
                pairs.push(json!({"label":"文件","value":files.to_string()}));
                pairs.push(json!({"label":"文件夹","value":folders.to_string()}));
                if archive && c.location.is_absolute() && at_root {
                    v["previewInfo"] =
                        json!(format!("{}  ·  全包 {} 项", c.format.label(), c.len()));
                    v["description"] = json!(format!("全包 {} 项", c.len()));
                    v["estimate"] = json!(format!("预计解压后  {}", bytes(c.total)));
                    pairs.push(json!({"label":"解压后","value":bytes(c.total)}));
                    pairs.push(json!({"label":"压缩后","value":bytes(c.stamp.size)}));
                    if c.total > 0 && c.stamp.size <= c.total {
                        pairs.push(json!({"label":"节省空间","value":format!("{:.1}%",100.0*(1.0-c.stamp.size as f64/c.total as f64))}));
                    }
                } else {
                    v["description"] = json!(format!("{folders} 个文件夹"));
                    v["estimate"] = json!(format!(
                        "当前目录  {}",
                        v["previewSize"].as_str().unwrap_or("")
                    ));
                    pairs.push(json!({"label":"大小","value":v["previewSize"]}));
                }
            } else {
                pairs.push(json!({"label":"大小","value":v["previewSize"]}));
                v["estimate"] = json!(format!("已选  {}", v["previewSize"].as_str().unwrap_or("")));
            }
            let count_label = if b.query.is_empty() {
                "当前"
            } else {
                "匹配"
            };
            if !b.query.is_empty() && b.selected.is_empty() {
                v["estimate"] = v["previewSize"].clone();
            }
            v["summary"] = json!(if b.selected.is_empty() {
                format!("{count_label} {} 项", b.order.len())
            } else {
                format!(
                    "{count_label} {} 项    ·    已选 {} 项",
                    b.order.len(),
                    b.selected.len()
                )
            });
        } else {
            let name = if home {
                "叠卷  ·  FoldArc"
            } else if let Some(location) = system {
                location.title()
            } else {
                "文件工作台"
            };
            v["title"] = json!(name);
            v["address"] = json!(name);
            // A provider root and an empty desk have no catalog to supply the status prefix.
            if desk {
                v["kind"] = json!(name);
            }
            if system.is_some() {
                v["kind"] = json!(Format::Folder.label());
                v["estimate"] = json!(name);
                v["query"] = json!(self.drive_query);
                v["canUp"] = json!(!self.drive_query.is_empty());
            }
            v["previewTitle"] = json!(name);
            v["previewInfo"] = json!(if system.is_some() {
                "双击打开目录"
            } else {
                "选择左侧项目或打开压缩包"
            });
            v["count"] = json!(rows.len());
            v["summary"] = json!(format!("当前 {} 项", rows.len()));
        }
        if crumbs.is_empty() {
            crumbs.push(json!({"name":v["title"],"path":""}));
        }
        if let Some(last) = crumbs.last_mut() {
            last["active"] = json!(true);
        }
        v["crumbs"] = Value::Array(crumbs);
        v["pairs"] = Value::Array(pairs);
        v["rows"] = Value::Array(rows);
        v["MoreDirs"] =
            json!(tree_truncated && self.active().is_some_and(|b| b.tree_limit < tree::MAX_ROWS));
        if tree_truncated && v["MoreDirs"] != true && v["status"] == "" {
            v["status"] = json!("目录树仅显示部分文件夹，可在文件列表中查看其余文件夹");
        }
        v["tree"] = Value::Array(tree);
        v["outputPath"] = json!(self.output_path);
        if !self.quick_outputs.is_empty() {
            v["packedFiles"] = json!(self.quick_outputs);
        }
        Frame {
            local_children: self
                .active()
                .filter(|_| pinned || matches!(self.place, Place::Folder(_)))
                .map(Book::local_children),
            edit_probe: self.active().filter(|_| archive).and_then(Book::edit_probe),
            glide: self.active().map(GlideSource::from),
            tiles: self.active().map(TileSource::from),
            view: v,
            preview,
            external: self.open_external.clone(),
        }
    }
}

#[cfg(test)]
mod tree_tests {
    use super::*;

    #[test]
    fn tree_reports_omitted_siblings_and_keeps_current_folder() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        for n in 0..250 {
            std::fs::create_dir(tmp.path().join(n.to_string()))?;
        }
        let index = Catalog::open(tmp.path(), "", &Cancel::default())?;
        let mut book = Book::new(1, index, String::new())?;
        book.dir = book.index.directory("249").unwrap();
        let mut tree = Vec::new();
        assert!(book_tree(&mut tree, &book));
        assert_eq!(tree.len(), 120);
        assert_eq!(tree[0]["name"], "130");
        book.tree_limit += 120;
        tree.clear();
        assert!(book_tree(&mut tree, &book));
        assert_eq!(tree.len(), 240);
        book.tree_limit += 120;
        tree.clear();
        assert!(!book_tree(&mut tree, &book));
        assert_eq!(tree.len(), 250);
        assert!(tree.iter().any(|r| r["active"] == true));
        Ok(())
    }
}
