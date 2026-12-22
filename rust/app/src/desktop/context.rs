//! Capture the target independently of selection. Opening a context menu
//! must not enter a folder, switch a tab or follow a shortcut.
use super::*;
use serde_json::json;
use std::ffi::CString;
use std::path::Path;

#[derive(Default)]
pub(super) struct Target {
    id: usize,
    path: PathBuf,
    op: String,
    name: String,
    paste_into: bool,
    selection: Vec<PathBuf>,
}
impl Target {
    fn from(v: &Value) -> Self {
        Self {
            paste_into: false,
            selection: Vec::new(),
            id: v["id"].as_u64().unwrap_or_default() as usize,
            path: v["path"].as_str().unwrap_or_default().into(),
            op: v["op"].as_str().unwrap_or_default().into(),
            name: v["name"].as_str().unwrap_or_default().into(),
        }
    }
}
impl Window {
    pub(super) fn keyboard_context(&mut self) -> Result<()> {
        if self.is("home") || self.settings || self.modal_open() {
            return Ok(());
        }
        if !self.expanded
            && let FileFocus::Root(id) = self.file_focus
            && let Some(i) = self.view["tree"]
                .as_array()
                .and_then(|rows| rows.iter().position(|n| n["tab"] == true && n["id"] == id))
        {
            let row = self.child(c"treeScroll", &format!("nameHit{i}"));
            let clip = self.bounds(c"treeScroll");
            if row.b > clip.t && row.t < clip.b {
                return self.context(
                    (row.l + row.r) * 0.5,
                    (row.b.min(clip.b) + row.t.max(clip.t)) * 0.5,
                );
            }
            return Ok(());
        }
        if let Some(row) = self.view["rows"]
            .as_array()
            .and_then(|v| v.iter().find(|r| r["selected"] == true))
        {
            let r = self.child(c"files", &format!("hit{}", row["id"]));
            let clip = self.bounds(c"files");
            let y = if r.b > clip.t && r.t < clip.b {
                (r.b.min(clip.b) + r.t.max(clip.t)) * 0.5
            } else {
                clip.t + 8.
            };
            return self.show_context(clip.l + 57., y, true);
        }
        let r = self.bounds(c"grid");
        self.context(r.r - 5., r.b - 4.)
    }
    pub(super) fn context(&mut self, x: f32, y: f32) -> Result<()> {
        if !self.is("locationGrid") && !self.is("desk") && self.bounds(c"tableHead").inside(x, y) {
            return self.menu(false);
        }
        let inspector = self.bounds(c"inspector");
        let preview = self.peek && inspector.inside(x, y) && y >= self.bounds(c"previewBar").b;
        self.show_context(x, y, preview)
    }
    fn show_context(&mut self, x: f32, y: f32, use_selection: bool) -> Result<()> {
        if self.modal_open() || self.busy || self.settings || self.is("home") {
            return Ok(());
        }
        self.pointer.clear();
        let mut target = Target::default();
        let mut paired = false;
        let mut dock = false;
        let mut single = true;
        let mut folder = false;
        let mut archive = false;
        let kind = if self.tab_strip_visible() && self.bounds(c"tabViewport").inside(x, y) {
            let Some((_, tab)) = self.view["panes"]["Items"]
                .as_array()
                .into_iter()
                .flatten()
                .enumerate()
                .find(|(slot, _)| {
                    self.child(c"folderTabs", &format!("folderTab{slot}"))
                        .inside(x, y)
                })
            else {
                return Ok(());
            };
            paired = tab["Part"].as_i64().unwrap_or_default() > 0;
            dock = paired
                || tab["Active"] != true
                || self.view["panes"]["Items"]
                    .as_array()
                    .is_some_and(|tabs| tabs.len() < 8);
            target.id = tab["ID"].as_u64().unwrap_or_default() as usize;
            target.path = tab["Path"].as_str().unwrap_or_default().into();
            if tab["LocationGrid"] == true {
                target.op = "paneRoot".into()
            }
            "tab"
        } else if self.bounds(c"location").inside(x, y) && !self.path_edit && !self.is("options") {
            "path"
        } else if let Some(row) = self
            .hit("tree", x, y, false)
            .or_else(|| self.hit("drives", x, y, false))
        {
            target = Target::from(row);
            if row["Picked"] == true && self.view["driveCount"].as_u64().unwrap_or(0) > 1 {
                target.path = self.location_paths().into();
                "locations"
            } else {
                match target.op.as_str() {
                    "namespace" => "namespace",
                    "shelf" => "shelfRoot",
                    "switch" => "root",
                    "systemLocation" => "systemLocation",
                    "bin" => "bin",
                    "enter" => {
                        if let Some(path) = row["branchPath"].as_str() {
                            target.path = path.into()
                        }
                        "branch"
                    }
                    _ => "target",
                }
            }
        } else if self.tree && self.bounds(c"treeScroll").inside(x, y) || self.is("desk") {
            "treeBlank"
        } else if self.is("locationGrid") {
            "systemLocation"
        } else if self.is("canUp")
            && self
                .bounds(if self.mode < 2 {
                    c"parent"
                } else {
                    c"parentTile"
                })
                .inside(x, y)
        {
            "parent"
        } else if let Some(r) = if use_selection {
            self.view["rows"]
                .as_array()
                .and_then(|rows| rows.iter().find(|r| r["selected"] == true))
        } else {
            self.hit("rows", x, y, true)
        } {
            target = Target::from(r);
            if self.is("local") {
                target.path = self.item_path(r);
            }
            single = r["selected"] != true || self.view["selected"] == 1;
            if self.is("local") {
                target.selection = if single {
                    vec![target.path.clone()]
                } else {
                    self.selected_paths()
                };
            }
            folder = r["icon"] == "folder";
            archive = r["iconName"] == "archive"
                && (!foldarc_core::catalog::Format::document(&target.path)
                    || target
                        .path
                        .extension()
                        .and_then(|ext| ext.to_str())
                        .is_some_and(|ext| {
                            matches!(
                                ext.to_ascii_lowercase().as_str(),
                                "jar"
                                    | "war"
                                    | "ear"
                                    | "apk"
                                    | "apks"
                                    | "xapk"
                                    | "aab"
                                    | "ipa"
                                    | "nupkg"
                                    | "whl"
                            )
                        }));
            if r["selected"] != true {
                self.command(Command {
                    id: target.id,
                    ..Command::new("select")
                })?;
            }
            if self.is("ShelfTop") {
                "collection"
            } else if self.is("local") {
                "items"
            } else {
                "member"
            }
        } else if self.bounds(c"grid").inside(x, y) {
            if self.view["selected"] != 0 {
                self.command(Command::new("none"))?;
            }
            if self.is("ShelfTop") {
                "collectionEmpty"
            } else if self.is("local") {
                target.path = self.get("target").into();
                "background"
            } else {
                "archiveEmpty"
            }
        } else {
            return Ok(());
        };
        let drive = target.path.is_absolute() && target.path.parent().is_none();
        self.ui.set(c"ctx",&json!({"items":kind=="items","canPaste":fileops::can_paste_files(),"paired":paired,"dock":dock,"tabs":self.tab_strip_visible(),"drive":drive,"single":single,"folder":folder,"archive":archive,"real":target.path.is_absolute()}))?;
        target.paste_into = kind == "items" && single && folder;
        if matches!(kind, "items" | "background") {
            let paths = if kind == "background" {
                std::slice::from_ref(&target.path)
            } else {
                target.selection.as_slice()
            };
            let wide: Vec<_> = paths
                .iter()
                .map(|p| api::wide(&p.to_string_lossy()))
                .collect();
            let refs: Vec<_> = wide.iter().map(|p| p.as_ptr()).collect();
            unsafe {
                (self.ui.api.foldarc_scope)(
                    refs.as_ptr(),
                    refs.len() as u32,
                    i32::from(kind == "background"),
                );
            }
        }
        self.context_target = Some(target);
        let key = CString::new(format!("ctx_{kind}"))?;
        unsafe {
            let menu = (self.ui.api.page_menu)(self.ui.page, key.as_ptr());
            if menu == 0 {
                return Err(format!("菜单未加载 {kind}").into());
            }
            (self.ui.api.menu_show)(self.ui.win, menu, x, y);
        }
        Ok(())
    }
    pub(super) fn run_context(&mut self, action: &str) -> Result<()> {
        let Some(t) = self.context_target.take() else {
            return Ok(());
        };
        let owner = self.ui.hwnd;
        let mut command = Command::new(action);
        match action {
            "openTarget" => match t.op.as_str() {
                "namespace" => return super::places::browse(owner, &t.path),
                "switch" | "enter" => {
                    command = Command {
                        id: t.id,
                        ..Command::new(&t.op)
                    }
                }
                "shelf" => {
                    command = Command {
                        value: t.path.to_string_lossy().into_owned(),
                        ..Command::new("shelf")
                    }
                }
                _ => command = Command::open(vec![t.path]),
            },
            "archiveSmart" | "archiveTest" | "archiveExtract" => {
                command = Command {
                    smart_source: Some(t.path),
                    ..Command::new(match action {
                        "archiveTest" => "test",
                        "archiveExtract" => "extract",
                        _ => "smart",
                    })
                };
            }
            "enter" => command.id = t.id,
            "pluginSettings" => return self.enter_settings(5),
            "deletePrefs" => return self.enter_settings(7),
            "copyWorkspaceRoot" => command.id = t.id,
            "renameTab" => {
                if self.view["tab"] == t.id {
                    return self.edit("renameRoot");
                }
                self.command(Command {
                    id: t.id,
                    ..Command::new("switch")
                })?;
                self.queued = Some(Command {
                    value: "renameRoot".into(),
                    ..Command::new("edit")
                });
                return Ok(());
            }
            "closeTab" => {
                command = Command {
                    id: t.id,
                    ..Command::new("close")
                }
            }
            "systemRootExternal" => {
                return shell::open_external(
                    owner,
                    Path::new(foldarc::locations::SystemLocation::root().external()),
                );
            }
            "copyTarget" => return shell::copy_text(owner, &t.path.to_string_lossy()),
            "copyBranch" => {
                return shell::copy_text(
                    owner,
                    &if t.path.as_os_str().is_empty() {
                        format!("{}/{}", self.get("address").trim_end_matches('/'), t.name)
                    } else {
                        t.path.to_string_lossy().into_owned()
                    },
                );
            }
            "copyRecord" => return self.dispatch(Command::new("exportCopy")),
            "copyNames" => {
                let paths = self.selected_paths();
                let names = if !paths.is_empty() {
                    paths
                        .iter()
                        .filter_map(|p| p.file_name())
                        .map(|n| n.to_string_lossy().into_owned())
                        .collect::<Vec<_>>()
                } else {
                    self.view["rows"]
                        .as_array()
                        .into_iter()
                        .flatten()
                        .filter(|r| r["selected"] == true)
                        .filter_map(|r| r["name"].as_str().map(str::to_owned))
                        .collect()
                };
                return shell::copy_text(owner, &names.join("\r\n"));
            }
            "openParent" => {
                command = Command::open(vec![t.path.parent().ok_or("没有上级目录")?.to_owned()])
            }
            "chooseApp" => return fileops::choose_app(owner as usize, &t.path),
            "revealItems" => return fileops::reveal(&t.selection),
            "shareFiles" => return self.share_files(&t.selection),
            "shellItems" => return fileops::shell_menu(&t.selection, false),
            "shellTarget" | "shellBackground" => {
                return fileops::shell_menu(&[t.path], action == "shellBackground");
            }
            "exploreTarget" => return shell::open_external(owner, &t.path),
            "folderProps" => return fileops::properties(&[self.get("target").into()]),
            "targetProps" => return fileops::properties(&[t.path]),
            "permanentMenu" => return self.local_delete(true),
            "newWindow" => {
                if !t.path.is_absolute() {
                    return Err("请先保存压缩包".into());
                }
                std::process::Command::new(std::env::current_exe()?)
                    .arg(t.path)
                    .spawn()?;
                return Ok(());
            }
            "look" => {
                if !self.peek {
                    self.command(Command::new("preview"))?;
                }
                command = Command::new("expandPeek");
            }
            "paste" | "pasteInto" if t.paste_into || action == "pasteInto" => {
                let (paths, cut) = fileops::paste(owner as usize)?;
                return self.transfer_files(paths, t.path, Some(cut));
            }
            "paneFolder" => {
                if t.op == "paneRoot" {
                    command = Command::new("paneRoot");
                } else {
                    command.value = t.path.to_string_lossy().into_owned();
                }
            }
            "paneClose" | "paneKeep" | "paneDetach" => command.id = t.id,
            "tabRight" | "tabBottom" => {
                command = Command {
                    id: t.id,
                    value: if action == "tabRight" {
                        "right"
                    } else {
                        "bottom"
                    }
                    .into(),
                    ..Command::new("paneDock")
                };
            }
            "sendRoot" | "pinTarget" => {
                command = Command {
                    paths: vec![t.path],
                    ..Command::new(if action == "sendRoot" {
                        "intoShelf"
                    } else {
                        "pin"
                    })
                };
            }
            "sortName" | "sortDate" | "sortType" | "sortSize" | "sortAsc" | "sortDesc" => {
                command = Command {
                    value: match action {
                        "sortName" => "name",
                        "sortDate" => "modified",
                        "sortType" => "type",
                        "sortSize" => "size",
                        "sortAsc" => "asc",
                        _ => "desc",
                    }
                    .into(),
                    ..Command::new("viewOrder")
                };
            }
            _ => {}
        }
        self.command(command)
    }
}
