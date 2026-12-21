mod animation;
mod api;
mod archive_preview;
mod cache;
mod columns;
mod dialog;
mod markdown;
mod media;
mod motion;
mod navigation;
mod pdf_navigation;
use windows_sys::Win32::UI::Controls::WM_MOUSELEAVE;
mod canvas;
mod context;
mod controls;
mod edits;
mod events;
mod explorer;
mod extensions;
mod feedback;
mod fileops;
mod finder;
mod forms;
mod gallery;
mod history;
mod host;
mod icons;
mod iso;
mod layout;
mod menus;
mod ole;
mod panes;
mod picker;
mod places;
mod pointer;
mod prefs;
mod providers;
mod reading;
mod releases;
mod shell;
mod shell_actions;
mod sidebar;
mod smoke;
mod tab_drag;
mod tab_link;
mod text_menu;
mod virtual_list;
mod watch;
mod worker;

use api::{H, Ui, wide};
use events::Event;
use foldarc::session::{Command, Frame, Preview, Session};
use foldarc_core::{
    catalog::{Cancel, Result},
    pack::Level,
};
use serde_json::Value;
use std::ffi::OsString;
use std::path::PathBuf;
use std::ptr::null_mut;

use windows_sys::Win32::UI::WindowsAndMessaging::*;
use worker::{Answer, Content, Workers};

const PAGE: &str = include_str!(concat!(env!("OUT_DIR"), "/main.uix"));
const REFRESH: usize = 0xFA17;
const TIMER: usize = 0xFA16;
// Keep separate from the viewport's settle timer. Both can be active
// when typing during a scroll, and KillTimer only keys on (HWND, id).
const SEARCH_TIMER: usize = 0xFA74;
const REFRESH_PULSE: usize = 0xFA83;
const ZOOM_SAVE: usize = 0xFA71;

struct Pending {
    overwrite: Option<PathBuf>,
    retry: Option<Command>,
    op: String,
    cancel: Cancel,
}

struct Window {
    editor: edits::Monitor,
    tab_drag: Option<tab_drag::TabDrag>,
    tab_link: tab_link::Transfer,
    columns: columns::Columns,
    viewport: virtual_list::Viewport,
    browsers: panes::Views,
    finder: finder::Finder,
    cache_job: std::cell::RefCell<Option<cache::Job>>,
    animation: Option<animation::Timeline>,
    media: media::Player,
    ui: Ui,
    workers: Workers,
    pending: Option<Pending>,
    challenge: Option<Command>,
    resume: Option<Command>,
    queued: Option<Command>,
    view: Value,
    preview: Option<Preview>,
    gallery: Option<gallery::Gallery>,
    viewer: Option<PathBuf>,
    pdf: Option<worker::PdfSource>,
    outline: Option<Box<archive_preview::Outline>>,
    motion: motion::Motion,
    dialog: Option<dialog::Dialog>,
    context_target: Option<context::Target>,
    text_target: H,
    panel_focus: i32,
    tree_focused: bool,
    panel: &'static str,
    path_edit: bool,
    caption_open: bool,
    caption_state: std::cell::RefCell<String>,
    overwrite_ok: std::collections::HashSet<PathBuf>,
    settings: bool,
    compact_on_entry: bool,
    section: usize,
    tool_panel: String,
    grants: std::collections::HashMap<&'static str, providers::converter::Grant>,
    plugins_changed: bool,
    tree: bool,
    peek: bool,
    dark: bool,
    theme: H,
    nav: Vec<H>,
    demo: Option<(u32, u32)>,
    has_image: bool,
    follow_size: bool,
    page_height: std::cell::Cell<f32>,
    level: Level,
    initial_level: Level,
    revealed: bool,
    editing: bool,
    quitting: bool,
    closed: bool,
    busy: bool,
    notice: String,
    release_detail: bool,
    width: i32,
    height: i32,
    cfg: Value,
    live: bool,
    monitor: Option<history::Monitor>,
    profile: PathBuf,
    registry: foldarc::plugins::Registry,
    watch: Option<watch::Watch>,
    pointer: pointer::Pointer,
    mode: usize,
    expanded: bool,
    format: usize,
    volume: u64,
    spanned: bool,
    volume_choice: usize,
    volume_span_choice: bool,
    rar_compress: bool,
    outputs: std::collections::HashMap<u64, forms::Output>,
    collapsed: bool,
    sidebar: sidebar::Sidebar,
    last_text: String,
    reading: Option<reading::Reading>,
}

impl Window {
    fn new(dark: bool) -> Result<Self> {
        let testing = std::env::args_os()
            .nth(1)
            .is_some_and(|v| v == "--check-ui");
        let profile = if testing {
            PathBuf::new()
        } else {
            foldarc::preferences::profile()?
        };
        let cfg = if testing {
            layout::defaults()
        } else {
            foldarc::preferences::read(&profile)
        };
        let dark = match cfg["Theme"].as_u64() {
            Some(1) => false,
            Some(2) => true,
            _ => dark,
        };
        let ui = Ui::create(PAGE, dark)?;
        let (theme, nav) = events::connect(&ui, dark)?;
        let workers = Workers::new(ui.hwnd)?;
        icons::register_pending(&ui);
        ui.set(c"version", &foldarc::VERSION)?;
        let installed =
            std::env::current_exe().is_ok_and(|exe| exe.with_file_name("unins000.exe").is_file());
        ui.set(c"installed", &installed)?;
        let mut window = Self {
            tab_drag: None,
            tab_link: tab_link::Transfer::default(),
            columns: Default::default(),
            viewport: Default::default(),
            browsers: Default::default(),
            finder: finder::Finder::default(),
            cache_job: Default::default(),
            animation: None,
            media: media::Player::default(),
            ui,
            watch: None,
            pointer: pointer::Pointer::default(),
            workers,
            pending: None,
            challenge: None,
            resume: None,
            queued: None,
            view: Value::Null,
            preview: None,
            gallery: None,
            viewer: None,
            pdf: None,
            outline: None,
            motion: motion::Motion::default(),
            dialog: None,
            context_target: None,
            text_target: 0,
            editor: edits::Monitor::default(),
            panel_focus: -1,
            tree_focused: false,
            panel: "",
            path_edit: false,
            caption_open: false,
            caption_state: Default::default(),
            overwrite_ok: Default::default(),
            settings: false,
            compact_on_entry: false,
            section: 0,
            tool_panel: String::new(),
            grants: providers::ITEMS
                .iter()
                .map(|p| (p.id, p.grant(&profile)))
                .collect(),
            plugins_changed: false,
            tree: cfg["HideTree"] != true,
            peek: cfg["HidePreview"] != true,
            dark,
            theme,
            nav,
            demo: None,
            has_image: false,
            follow_size: false,
            page_height: std::cell::Cell::default(),
            level: Level::Normal,
            initial_level: Level::Normal,
            revealed: false,
            editing: false,
            quitting: false,
            closed: false,
            busy: false,
            notice: String::new(),
            release_detail: false,
            width: 0,
            height: 0,
            mode: cfg["Mode"].as_u64().unwrap_or_default() as usize,
            cfg,
            registry: foldarc::plugins::Registry::load(profile.clone()),
            profile,
            live: false,
            monitor: None,
            expanded: false,
            format: 0,
            volume: 0,
            spanned: false,
            volume_choice: 0,
            volume_span_choice: false,
            rar_compress: false,
            outputs: Default::default(),
            collapsed: false,
            sidebar: sidebar::Sidebar::default(),
            last_text: String::new(),
            reading: None,
        };
        window.install_motion();
        window.hide_marquee();
        window.hide_root();
        window.ui.set(c"about", &layout::about())?;
        window.apply_preferences()?;
        window.sync_plugins()?;
        window.resize(1180, 726)?;
        window.draw(Session::default().frame(&[]), "home")?;
        Ok(window)
    }

    fn is(&self, key: &str) -> bool {
        self.view[key].as_bool().unwrap_or(false)
    }
    fn get(&self, key: &str) -> &str {
        self.view[key].as_str().unwrap_or_default()
    }
    fn draw(&mut self, frame: Frame, op: &str) -> Result<()> {
        if op == "viewport" {
            return self.mount_rows(frame.view);
        }
        // A sidebar change leaves the adjacent viewport and preview intact.
        if matches!(op, "branch" | "moreDirs" | "foldArchive") {
            let mut incoming = frame.view;
            for key in ["tree", "MoreDirs", "status"] {
                self.view[key] = incoming[key].take();
            }
            self.workers.icons.decorate(&mut self.view);
            self.ui.set(c"panes", &self.view["panes"])?;
            self.ui.set(c"v", &self.view)?;
            self.ui.paint();
            return Ok(());
        }
        let Frame {
            local_children,
            edit_probe,
            mut view,
            preview,
            external,
            glide,
            tiles,
        } = frame;
        self.workers.icons.tile_source(&self.ui, tiles);
        self.viewport.set_source(glide);
        let changed =
            self.view["tab"] != view["tab"] || self.view["saved"] != view["saved"] || op == "save";
        self.remember_tab(&view["panes"]);
        let previous = self.view["options"] == true;
        let location_changed = self.view["address"] != view["address"];
        if location_changed || op == "refresh" {
            self.workers.icons.change_location(op == "refresh");
        }
        if changed || location_changed {
            self.hide_root();
        }
        if location_changed {
            self.context_target = None;
            self.hide_marquee();
            self.pointer.clear();
            self.watch = if view["local"] == true
                && view["locationGrid"] != true
                && view["ShelfTop"] != true
            {
                view["target"].as_str().and_then(watch::Watch::folder)
            } else {
                None
            };
        }
        let monitor_changed = self.editor.update(edit_probe, op);
        if location_changed || monitor_changed {
            unsafe {
                if self.watch.is_some() || view["Shelf"] == 1 || self.editor.active() {
                    SetTimer(self.ui.hwnd, REFRESH, 310, None);
                } else {
                    KillTimer(self.ui.hwnd, REFRESH);
                }
            }
        }
        self.ui.set(c"historyChanged", &false)?;
        self.has_image = false;
        if changed
            || previous != (view["options"] == true)
            || op == "close" && view["options"] != true
        {
            self.leave_output(&view, op)?;
        }
        view["Actions"] = serde_json::to_value(places::Capabilities::for_view(&view))?;
        if let Some(id) = view["shelfID"].as_str() {
            view["ShelfBar"] = serde_json::to_value(self.shelf_bar(id))?;
        }
        let pane_scroll = self.prepare_panes(&mut view, op)?;
        let owner = view["panes"]["Active"].as_u64().unwrap_or_default();
        let same = self.view["panes"]["Active"] == view["panes"]["Active"];
        if same && (location_changed || matches!(op, "paneOpen" | "paneUp" | "search")) {
            self.browsers.looks.remove(&owner);
        }
        let look = view["panes"]["Open"] == true && self.browsers.looks.contains_key(&owner)
            || self.expanded
                && self.gallery.is_none()
                && same
                && matches!(op, "focusPrev" | "focusNext");
        if self.gallery.take().is_some() || self.expanded != look {
            self.expanded = look;
            self.ui.set(c"peekExpanded", &look)?;
            self.ui.set(c"gallery", &false)?;
        }
        self.view = view;
        self.view["parentPicked"] = Value::Bool(op == "selectParent");
        if self.view["options"] == true && (changed || !previous) {
            self.enter_output()?;
        }
        if op == "renameRoot" && self.is("draft") {
            let mut target = PathBuf::from(self.ui.input(c"destination"));
            target.set_file_name(self.get("rootName"));
            self.ui.set(
                c"destination",
                &layout::output_name(&target, self.format).to_string_lossy(),
            )?;
        }
        let old_y = self.scroll_top();
        self.layout()?;
        self.update_sidebar(location_changed, op, local_children)?;
        let was_split = self.split_visible();
        self.sync_finder(op)?;
        if was_split != self.split_visible() {
            self.layout()?;
        }
        self.workers.icons.decorate(&mut self.view);
        self.ui.set(c"panes", &self.view["panes"])?;
        let view = &self.view;
        let ui = &self.ui;
        if self.editing {
            self.editing = false;
            ui.set(c"edit", &"")?;
        }
        let reset = !matches!(
            op,
            "select"
                | "all"
                | "paneSplit"
                | "paneDock"
                | "paneMove"
                | "paneResize"
                | "panePick"
                | "panePrev"
                | "paneNext"
                | "boxSelect"
                | "boxCommit"
                | "boxCancel"
                | "invert"
                | "none"
                | "selectParent"
                | "focusPrev"
                | "focusNext"
                | "lock"
                | "test"
                | "extract"
                | "smart"
                | "mount"
                | "eject"
                | "refresh"
        ) || location_changed;
        ui.set(c"parentPicked", &view["parentPicked"])?;
        if reset {
            ui.set(
                c"drivePicked",
                &view["locationFocus"].as_u64().map_or(0, |i| i + 1),
            )?;
            self.path_edit = false;
            ui.set(c"editingPath", &false)?;
            ui.set(c"address", &view["address"])?;
            // A filter result may arrive after the next keystroke.
            if !matches!(op, "liveSearch" | "sort" | "page") || location_changed {
                unsafe {
                    KillTimer(ui.hwnd, SEARCH_TIMER);
                }
                ui.set(c"query", &view["query"])?;
            }
        }
        if self.settings {
            ui.set(c"settings", &false)?;
            self.settings = false;
            self.cache_sync()?;
            if self.demo.take().is_some() {
                unsafe {
                    (ui.api.gh_img_view_clear)(ui.find(c"demoCanvas"));
                }
            }
            self.plugins_changed = false;
        }
        self.sync_caption();
        ui.set(c"v", view)?;
        if location_changed || op == "switch" {
            self.follow_tree();
        }
        self.last_text.clear();
        self.outline = None;
        self.preview = preview;
        if self
            .preview
            .as_ref()
            .is_some_and(|p| p.sequence().is_some())
        {
            self.open_gallery()?;
        } else if self.expanded {
            self.update_pager()?;
        }
        self.request_preview()?;
        self.ui.paint();
        self.size_trail()?;
        self.restore_viewport(op, reset, old_y);
        if let Some(y) = pane_scroll {
            if self.is("locationGrid") {
                unsafe {
                    (self.ui.api.debug_scroll_set)(self.ui.find(c"driveScroll"), y.max(0.));
                }
            } else {
                self.scroll_to(y);
            }
        }
        if pane_scroll.is_some()
            || matches!(
                op,
                "panePrev"
                    | "paneNext"
                    | "paneSplit"
                    | "paneDock"
                    | "paneActivate"
                    | "panePick"
                    | "paneSelect"
                    | "paneCycle"
                    | "paneReverse"
                    | "paneClose"
                    | "paneOpen"
                    | "paneUp"
            )
        {
            self.reset_peer_scroll();
        }
        if self.live
            && let Some(path) = self.view["outputPath"].as_str().map(PathBuf::from)
        {
            let unpack = matches!(op, "smart" | "extract");
            if (unpack && self.cfg["Reveal"] == true)
                || (matches!(op, "save" | "packNow" | "packSeven" | "packEach")
                    && self.cfg["RevealPack"] == true)
            {
                let files = self.file_paths("packedFiles");
                if !unpack && !files.is_empty() {
                    return self.show_outputs(&files, false);
                }
                return self.show_outputs(std::slice::from_ref(&path), unpack && path.is_dir());
            }
        }
        if let Some(path) = external
            && let Err(err) = self.launch_file(&path, op)
        {
            if op == "externalEdit" {
                self.queued = None;
                return self.dispatch(Command {
                    paths: vec![path],
                    ..Command::new("launchFailed")
                });
            }
            return Err(err);
        }
        Ok(())
    }

    fn show_outputs(&self, paths: &[PathBuf], folder: bool) -> Result<()> {
        if self.cfg["RevealInApp"] == true {
            let mut app = std::process::Command::new(std::env::current_exe()?);
            if !folder {
                app.arg("--select");
            }
            app.args(paths).spawn()?;
            Ok(())
        } else if folder {
            shell::open_external(self.ui.hwnd, &paths[0])
        } else {
            fileops::reveal(paths)
        }
    }

    fn request_preview(&mut self) -> Result<()> {
        let path = if (self.peek || self.expanded)
            && !self.settings
            && self.is("local")
            && !self.is("locationGrid")
            && self.view["selected"] == 1
            && self.view["Shelf"].as_u64().unwrap_or_default() == 0
        {
            self.view["paths"][0].as_str().unwrap_or_default()
        } else {
            ""
        };
        let path = api::wide(path);
        unsafe {
            (self.ui.api.foldarc_details)(self.ui.win, self.ui.page, path.as_ptr());
        }
        self.close_reading()?;
        self.last_text.clear();
        self.ui.set(c"canRead", &false)?;
        if self.pdf.take().is_some() {
            self.blur_pdf();
            self.sync_pdf()?;
        }
        self.has_image = false;
        self.follow_size = false;
        self.clear_animation()?;
        self.media.clear(&self.ui)?;
        let ui = &self.ui;
        ui.set(c"preview", &"")?;
        ui.set(c"mdLines", &Value::Null)?;
        ui.set(c"mdSource", &false)?;
        ui.set(c"outline", &Value::Null)?;
        ui.set(c"note", &"")?;
        unsafe {
            (ui.api.gh_img_view_clear)(ui.find(c"picture"));
            (ui.api.text_area_set_text)(ui.find(c"text"), wide("").as_ptr());
        }
        Ok(())
    }

    fn read_preview(&mut self) {
        if let Some(g) = &self.gallery {
            self.workers
                .photo(g.request(self.cfg["Loop"] == true, self.cfg["Prefetch"] == true));
            return;
        }
        let target = if self.peek || self.expanded {
            self.preview.clone()
        } else {
            None
        };
        let renderer = target.as_ref().and_then(|v| {
            self.registry
                .renderer(v.filename())
                .filter(|p| {
                    providers::PreviewControl::package(p).is_some_and(|c| c.renders(&self.cfg))
                })
                .map(|p| worker::Renderer::External(p, self.profile.clone()))
                .or_else(|| {
                    providers::select(v.filename(), &self.cfg).map(|ext| {
                        let grant = providers::converter::provider(ext)
                            .and_then(|p| self.grants.get(p.id))
                            .cloned()
                            .unwrap_or_default();
                        worker::Renderer::Included(ext, self.profile.clone(), grant)
                    })
                })
        });
        self.workers.preview(target, renderer);
    }

    fn show(&mut self, content: Content) -> Result<()> {
        let ui = &self.ui;
        unsafe {
            match content {
                Content::Animation(g) => return self.show_animation(g),
                Content::Media(data) => self.media.set(&self.ui, data)?,
                Content::Outline(outline) => {
                    self.outline = Some(outline);
                    self.show_outline()?;
                }
                Content::Markdown(s, lines, partial) => {
                    if !lines.is_empty() {
                        ui.set(c"mdLines", &lines)?;
                    }
                    ui.set(c"preview", &"text")?;
                    (ui.api.text_area_set_text)(ui.find(c"text"), wide(&s).as_ptr());
                    self.last_text = s;
                    if partial {
                        ui.set(c"note", &"预览已截取")?;
                    }
                    (ui.api.window_relayout)(ui.win);
                    (ui.api.debug_scroll_set)(ui.find(c"markdownScroll"), 0.);
                }
                Content::Text(s) if self.pdf.as_ref().is_some_and(|p| p.is_slides()) => {
                    if let Some(p) = &mut self.pdf {
                        p.turning = false;
                    }
                    self.sync_pdf()?;
                    self.last_text = s;
                    return self.toggle_reading();
                }
                Content::Text(s) => {
                    ui.set(c"preview", &"text")?;
                    (ui.api.text_area_set_text)(ui.find(c"text"), wide(&s).as_ptr());
                    self.last_text = s;
                }
                Content::Note(note) => {
                    if let Some(pdf) = &mut self.pdf {
                        pdf.turning = false;
                        self.sync_pdf()?;
                        ui.set(c"note", &"预览失败")?;
                        self.ui.paint();
                        return Ok(());
                    }
                    ui.set(
                        c"note",
                        &self.tr(&note).chars().take(180).collect::<String>(),
                    )?
                }
                Content::Image { w, h, pixels, pdf } => {
                    self.photo_size(w, h)?;
                    let canvas = ui.find(c"picture");
                    let previous = self.pdf.as_ref().map(|p| {
                        let zoom = (ui.api.gh_img_view_get_zoom)(canvas);
                        let (mut x, mut y) = (0., 0.);
                        (ui.api.gh_img_view_get_pan)(canvas, &mut x, &mut y);
                        (
                            p.page,
                            zoom * p.width as f32,
                            x,
                            !p.sheet.is_empty()
                                && pdf.as_ref().is_some_and(|next| p.sheet != next.sheet),
                        )
                    });
                    if previous.is_none() {
                        self.follow_size = pdf.is_some() || self.cfg["AutoFit"] == true;
                    }
                    if pdf.is_some() {
                        self.pdf = pdf;
                        self.sync_pdf()?;
                        let partial = self
                            .pdf
                            .as_ref()
                            .and_then(|p| p.book.as_ref())
                            .is_some_and(|b| b.partial);
                        ui.set(
                            c"note",
                            &if partial {
                                self.tr("预览已截取")
                            } else {
                                ""
                            },
                        )?;
                    }
                    self.has_image = true;
                    ui.set(c"preview", &"image")?;
                    (ui.api.window_relayout)(ui.win);
                    (ui.api.gh_img_view_begin)(canvas, ui.win, [w, h, 256, 1, 0, 0, 0, 0].as_ptr());
                    (ui.api.gh_img_view_set_preview)(
                        canvas,
                        ui.win,
                        pixels.as_ptr().cast(),
                        w,
                        h,
                        w * 4,
                    );
                    if let Some(pdf) = &self.pdf {
                        let r = (ui.api.widget_get_rect)(canvas);
                        let width = previous.map_or(r.r - r.l, |(_, width, ..)| width);
                        (ui.api.gh_img_view_set_zoom)(canvas, width.max(1.) / w as f32);
                        let zoom = (ui.api.gh_img_view_get_zoom)(canvas);
                        self.page_height.set(r.b - r.t);
                        let y = pdf.top_offset(zoom, r.b - r.t);
                        let span = (w as f32 * zoom - (r.r - r.l)) / 2.;
                        let x =
                            if span <= 0. {
                                span
                            } else {
                                previous.map_or(span, |(_, _, x, changed)| {
                                    if changed { span } else { x.clamp(-span, span) }
                                })
                            };
                        let reverse = y > 0.
                            && previous.is_some_and(|(page, _, _, changed)| {
                                !changed && page == pdf.page + 1
                            });
                        (ui.api.gh_img_view_set_pan)(canvas, x, if reverse { -y } else { y });
                    } else if self.cfg["AutoFit"] == true {
                        (ui.api.gh_img_view_fit)(canvas);
                    } else {
                        (ui.api.gh_img_view_reset)(canvas);
                    }
                }
            }
            ui.set(c"canRead", &self.can_read())?;
            (ui.api.window_invalidate)(ui.win);
        }
        Ok(())
    }

    fn dispatch(&mut self, mut cmd: Command) -> Result<()> {
        if self.view["panes"]["Open"] == true
            && matches!(
                cmd.op.as_str(),
                "up" | "back"
                    | "forward"
                    | "address"
                    | "enter"
                    | "open"
                    | "systemLocation"
                    | "bench"
                    | "home"
                    | "manager"
                    | "explore"
                    | "switch"
                    | "paneOpen"
                    | "paneUp"
            )
            && let Some(id) = self.view["panes"]["Active"].as_u64()
        {
            cmd.tab_view = Some(self.capture_tab(id as usize));
        }
        cmd.search_in_pane = matches!(cmd.op.as_str(), "search" | "liveSearch")
            && self.is("folderSearch")
            && self.is("hasSubfolders")
            && !(self.finder.here && self.finder.same_folder(self.get("target")));
        cmd.internal_viewer = !cmd.open_in_system && self.cfg["InternalViewer"] == true;
        cmd.reveal_output = self.live
            && self.cfg["Reveal"] == true
            && matches!(
                cmd.op.as_str(),
                "smart" | "extract" | "mount" | "shellMount"
            );
        self.attach_providers(&mut cmd);
        let op = cmd.op.clone();
        let retry = matches!(
            op.as_str(),
            "open"
                | "drop"
                | "enter"
                | "treeDrop"
                | "address"
                | "password"
                | "test"
                | "smart"
                | "extract"
        )
        .then(|| {
            let mut next = cmd.clone();
            next.password.clear();
            next
        });
        let overwrite = if op == "save" && cmd.confirmed {
            cmd.paths.first().cloned()
        } else {
            None
        };
        let cancel = self.workers.send(cmd)?;
        self.pending = Some(Pending {
            overwrite,
            op,
            cancel,
            retry,
        });
        unsafe {
            SetTimer(self.ui.hwnd, TIMER, 145, None);
        }
        Ok(())
    }

    fn receive(&mut self) -> Result<()> {
        self.workers.icons.receive(&self.ui, &mut self.view)?;
        while let Ok(item) = self.workers.answers.try_recv() {
            if let Answer::Preview(id, data) = item {
                if self.workers.current(id) {
                    self.show(data)?;
                }
                // Faulted providers can lose their contributions during a preview.
                if self.settings && matches!(self.section, 4 | 5) {
                    self.sync_plugins()?;
                }
                continue;
            }
            unsafe {
                KillTimer(self.ui.hwnd, TIMER);
            }
            if self.busy {
                self.busy = false;
                self.ui.set(c"busy", &false)?;
            }
            let Some(pending) = self.pending.take() else {
                continue;
            };
            match item {
                Answer::Update(frame) => {
                    if let Some(path) = pending.overwrite {
                        self.overwrite_ok.insert(path);
                    }
                    if pending.op == "close" || pending.op == "discardLock" {
                        self.overwrite_ok.clear();
                    }
                    if pending.op == "password" {
                        self.queued = self.resume.take();
                    }
                    self.draw(*frame, &pending.op)?;
                    if pending.op == "paneImport" {
                        self.confirm_tab_import();
                    }
                    if matches!(pending.op.as_str(), "reviewEdit" | "reviewEdits") && !self.quitting
                    {
                        self.queued = None;
                        if pending.op == "reviewEdits" {
                            self.review_edits()?;
                        } else {
                            self.review_edit()?;
                        }
                    }
                    if !matches!(
                        pending.op.as_str(),
                        "viewport" | "branch" | "moreDirs" | "foldArchive"
                    ) {
                        self.read_preview();
                    }
                }
                Answer::Packed(paths) => {
                    if self.live && self.cfg["RevealPack"] == true {
                        self.show_outputs(&paths, false)?;
                    }
                    // A shortcut starts its own process. Close only after all
                    // outputs are published. Errors keep the normal window open.
                    self.closed = true;
                    return Ok(());
                }
                Answer::Imported(report) => {
                    self.plugins_changed = true;
                    if !self.quitting {
                        self.import_result(&report)?;
                    }
                }
                Answer::Explorer(open_defaults) => {
                    self.explorer_status()?;
                    if open_defaults && !self.quitting {
                        shell::open_external(
                            self.ui.hwnd,
                            std::path::Path::new("ms-settings:defaultapps"),
                        )?;
                    }
                }
                Answer::TabOffer(data) => self.send_tab_offer(data)?,
                Answer::Outbound(paths) => {
                    if pending.op == "exportCopy" {
                        fileops::copy(self.ui.hwnd as usize, &paths, false)?;
                    } else if unsafe {
                        windows_sys::Win32::UI::Input::KeyboardAndMouse::GetAsyncKeyState(1)
                    } < 0
                    {
                        self.start_drag(&paths, true)?;
                    }
                }
                Answer::Error(e) => {
                    self.queued = None;
                    if matches!(
                        pending.op.as_str(),
                        "updateModern"
                            | "updateMenu"
                            | "updateAssociations"
                            | "updateZipPreview"
                            | "switchZipPreview"
                    ) {
                        self.explorer_status()?;
                    }
                    let why = e.to_ascii_lowercase();
                    if let Some(next) = pending.retry
                        && pending.cancel.check().is_ok()
                        && !self.quitting
                        && (pending.op == "password"
                            || why.contains("password")
                            || why.contains("密码")
                            || why.contains("encrypted"))
                    {
                        self.prompt_secret(
                            next,
                            if pending.op == "password" {
                                "密码错误或文件损坏，请重试"
                            } else {
                                "需要密码才能继续"
                            },
                        )?;
                    } else {
                        self.resume = None;
                        self.notice(&e)?;
                    }
                }
                Answer::Preview(..) => unreachable!(),
            }
            if self.quitting {
                self.quitting = false;
                self.quit()?;
            } else if let Some(next) = self.queued.take() {
                self.command(next)?;
            }
        }
        Ok(())
    }

    fn interaction(&mut self, msg: &MSG) -> Result<bool> {
        if self.transfer_message(msg)? {
            return Ok(true);
        }
        if msg.message == WM_TIMER && msg.wParam == REFRESH_PULSE {
            unsafe {
                KillTimer(self.ui.hwnd, REFRESH_PULSE);
            }
            self.ui.set(c"refreshPulse", &false)?;
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
            }
            return Ok(true);
        }
        if msg.message == WM_MOUSEMOVE && (self.caption_open || ((msg.lParam >> 16) as i16) < 160) {
            let (x, y) = self.pointer_xy(msg);
            self.caption_point(x, y)?;
        } else if self.caption_open
            && matches!(msg.message, WM_MOUSELEAVE | WM_KILLFOCUS | WM_NCMOUSEMOVE)
        {
            self.caption_point(-1., -1.)?;
        }
        if self.keyboard_input(msg)? || self.tab_event(msg)? || self.text_context(msg)? {
            return Ok(true);
        }
        if matches!(
            msg.message,
            WM_LBUTTONDOWN | WM_LBUTTONDBLCLK | WM_RBUTTONDOWN | WM_RBUTTONUP
        ) {
            self.mount_glide_click(msg)?;
        }
        if self.divider_event(msg)?
            || self.column_event(msg)?
            || self.root_event(msg)?
            || self.marquee_key(msg)?
        {
            return Ok(true);
        }
        self.route_navigation(msg)
    }
    fn defer_zoom_save(&self) {
        if self.live {
            unsafe {
                SetTimer(self.ui.hwnd, ZOOM_SAVE, 320, None);
            }
        }
    }
    fn search_tick(&mut self) -> Result<()> {
        if self.pending.is_some() {
            return Ok(());
        }
        unsafe {
            KillTimer(self.ui.hwnd, SEARCH_TIMER);
        }
        if self.settings
            || self.modal_open()
            || self.expanded
            || self.view["home"] == true
            || self.view["desk"] == true
        {
            return Ok(());
        }
        let value = self.ui.input(c"query");
        if self.finder.editing || self.view["query"] != value.trim() {
            self.command(Command {
                value,
                ..Command::new("liveSearch")
            })?;
        }
        Ok(())
    }

    fn pump(&mut self) -> Result<()> {
        self.check_tab_drag()?;
        self.check_columns()?;
        self.poll_cache()?;
        self.poll_sidebar()?;
        if let Err(e) = self.drag_tick() {
            self.notice(&e.to_string())?;
        }
        for packet in ole::drain(self.ui.hwnd) {
            if self.modal_open() {
                continue;
            }
            if let Err(e) = self.accept(packet) {
                self.notice(&e.to_string())?;
            }
        }
        while let Some(event) = events::pop() {
            let result = match event {
                Event::Resize(width, height) => self.resize(width, height),
                Event::QueryFocus(on) => self.ui.set(c"queryFocus", &on),
                Event::QueryEdited => {
                    self.finder.editing_query(self.ui.input(c"query").trim());
                    Ok(())
                }
                Event::SelectPage => {
                    if events::in_pdf() {
                        unsafe {
                            (self.ui.api.text_input_select_all)(self.ui.find(c"previewNumber"))
                        };
                    }
                    Ok(())
                }
                Event::Action(cmd) => self.command(*cmd),
                Event::Drop(paths) => self.dropped(paths),
                Event::Invalid => Err("无法识别此操作".into()),
            };
            if let Err(e) = result {
                self.notice(&e.to_string())?;
            }
        }
        if let Err(e) = self.receive() {
            self.notice(&e.to_string())?;
        }
        if let Err(e) = self.poll_finder() {
            self.notice(&e.to_string())?;
        }
        self.update_viewport()?;
        if !self.finder.pane
            && !self.viewport.coasting()
            && !self.busy
            && !self.settings
            && !self.expanded
        {
            self.workers
                .icons
                .tiles(&self.ui, &mut self.view, self.mode >= 2)?;
        }
        self.sync_caption();
        self.sync_motion()?;
        self.tick_animation()?;
        if let Err(e) = self.tick_media() {
            self.media.clear(&self.ui)?;
            self.notice(&e.to_string())?;
        }
        Ok(())
    }

    fn resize(&mut self, width: i32, height: i32) -> Result<()> {
        let resized = width != self.width || height != self.height;
        if !self.panel.is_empty() && resized {
            self.close_panel()?;
        }
        if height != self.height {
            self.height = height;
            self.ui.set(c"windowHeight", &height)?;
        }
        if resized {
            self.width = width;
            self.layout()?;
            self.ui.paint();
            self.size_trail()?;
            self.fit_after_layout();
        }
        Ok(())
    }

    fn refresh_tick(&mut self) -> Result<()> {
        let foreground = unsafe { GetForegroundWindow() == self.ui.hwnd };
        self.editor.focus(foreground);
        // Do not consume a watch notification while the gesture still
        // refers to the old sort order. Poll it after commit/cancellation.
        if self.pointer.dragging()
            || self.expanded
            || self.editing
            || self.modal_open()
            || !self.panel.is_empty()
            || self.path_edit
            || self.settings
            || self.pending.is_some()
            || unsafe { IsIconic(self.ui.hwnd) } != 0
        {
            return Ok(());
        }
        if foreground
            && !self.quitting
            && self.queued.is_none()
            && let Some(review) = self.editor.poll()
        {
            return self.show_review(Some(review));
        }
        self.history_tick()?;
        if self.pending.is_none() && self.watch.as_ref().is_some_and(watch::Watch::changed) {
            self.dispatch(Command::new("refresh"))?;
        }
        Ok(())
    }

    fn run(&mut self, launch: Option<Command>) -> Result<()> {
        self.live = true;
        self.attach_tabs()?;
        let _navigation = navigation::AppCommands::listen(self.ui.hwnd);
        let quick_pack = launch.as_ref().is_some_and(|cmd| cmd.op == "shellPack");
        if let Some(cmd) = launch {
            self.dispatch(cmd)?;
        }
        if quick_pack {
            // Avoid flashing a full workspace for short Explorer operations.
            let start = std::time::Instant::now();
            while self.pending.is_some() && start.elapsed() < std::time::Duration::from_millis(300)
            {
                self.receive()?;
                if self.closed {
                    return Ok(());
                }
                std::thread::sleep(std::time::Duration::from_millis(8));
            }
            if self.pending.is_some() {
                self.show_progress("shellPack")?;
            }
        }
        if !quick_pack && let Err(e) = self.monitor_history() {
            self.notice(&format!("无法启动剪切板记录 · {e}"))?;
        }
        unsafe {
            let _drop_target = ole::Registration::register(self.ui.hwnd).ok();
            (self.ui.api.window_show)(self.ui.win);
            let mut msg = MSG::default();
            while !self.closed {
                match GetMessageW(&mut msg, null_mut(), 0, 0) {
                    0 => break,
                    -1 => return Err(std::io::Error::last_os_error().into()),
                    _ => {}
                }
                if msg.hwnd == self.ui.hwnd {
                    if self.interaction(&msg).unwrap_or_else(|e| {
                        let _ = self.notice(&e.to_string());
                        true
                    }) {
                        self.pump()?;
                        continue;
                    }
                    if self.motion_event(&msg)? {
                        continue;
                    }
                }
                if msg.hwnd == self.ui.hwnd
                    && !self.modal_open()
                    && self.panel.is_empty()
                    && msg.message == WM_MOUSEWHEEL
                    && self.canvas_wheel(&msg)?
                {
                    continue;
                }
                if msg.hwnd == self.ui.hwnd
                    && matches!(
                        msg.message,
                        WM_MOUSEMOVE
                            | WM_LBUTTONDOWN
                            | WM_LBUTTONUP
                            | WM_RBUTTONUP
                            | WM_MOUSELEAVE
                            | WM_CANCELMODE
                    )
                {
                    match self.pointer_event(&msg) {
                        Ok(true) => {
                            self.pump()?;
                            continue;
                        }
                        Ok(false) => {}
                        Err(e) => {
                            self.notice(&e.to_string())?;
                            continue;
                        }
                    }
                }
                if msg.hwnd == self.ui.hwnd
                    && msg.message == WM_TIMER
                    && msg.wParam == icons::ICON_TIMER
                {
                    self.workers.icons.timeout(&self.ui, &mut self.view)?;
                } else if msg.hwnd == self.ui.hwnd
                    && msg.message == WM_TIMER
                    && msg.wParam == SEARCH_TIMER
                {
                    if let Err(error) = self.search_tick() {
                        self.notice(&error.to_string())?;
                    }
                } else if msg.hwnd == self.ui.hwnd
                    && msg.message == WM_TIMER
                    && msg.wParam == ZOOM_SAVE
                {
                    KillTimer(self.ui.hwnd, ZOOM_SAVE);
                    if let Err(e) = self.persist() {
                        self.notice(&e.to_string())?;
                    }
                } else if msg.hwnd == self.ui.hwnd
                    && msg.message == WM_TIMER
                    && msg.wParam == REFRESH
                {
                    if let Err(e) = self.refresh_tick() {
                        self.notice(&e.to_string())?;
                    }
                } else if msg.hwnd == self.ui.hwnd && msg.message == WM_TIMER && msg.wParam == TIMER
                {
                    if let Some(job) = &self.pending
                        && job.op != "viewport"
                    {
                        let percent = job.cancel.percent();
                        if !self.busy {
                            let op = job.op.clone();
                            self.show_progress(&op)?;
                        }
                        self.update_progress(percent)?;
                    } else {
                        KillTimer(self.ui.hwnd, TIMER);
                    }
                } else if msg.message != worker::WAKE {
                    TranslateMessage(&msg);
                    DispatchMessageW(&msg);
                }
                self.pump()?;
            }
        }
        Ok(())
    }
}

pub fn failure(error: &str) {
    if std::env::args_os().nth(1).as_deref() == Some(std::ffi::OsStr::new("--check-ui")) {
        eprintln!("{error}");
    } else {
        shell::message(null_mut(), error, MB_ICONERROR | MB_OK);
    }
}

pub fn run() -> Result<()> {
    if std::env::args_os().nth(1).is_some_and(|s| s == host::FLAG) {
        std::process::exit(if host::child().is_ok() { 0 } else { 2 });
    }
    let _com = fileops::Apartment::new()?;
    let args: Vec<OsString> = std::env::args_os().skip(1).collect();
    if let [flag, key] = args.as_slice()
        && flag == "--foldarc-extension-host"
    {
        let handle = key.to_string_lossy().parse::<usize>()?;
        let api = api::Api::load()?;
        std::process::exit(unsafe { (api.foldarc_extension_host)(handle) });
    }
    if args.first().is_some_and(|a| a == "--windows-shell-ui") {
        return fileops::menu_host();
    }
    if args.first().is_some_and(|a| a == "--check-ui") {
        let out = PathBuf::from(args.get(1).ok_or("需要空白测试目录")?);
        return smoke::check(&out);
    }
    if let [arg] = args.as_slice()
        && let Some((op, on)) = arg.to_str().and_then(explorer::registration)
    {
        if let Err(e) = explorer::update(op, on, &Cancel::default()) {
            eprintln!("{e}");
            std::process::exit(1);
        }
        return Ok(());
    }
    let mut app = Window::new(shell::system_dark())?;
    app.run(launch_request(args))
}

fn launch_request(mut args: Vec<OsString>) -> Option<Command> {
    if args.first().is_some_and(|a| a == "--shell") {
        return Some(shell_actions::request(&args[1..]));
    }
    if let Some(cmd) = shell_actions::explorer_request(&args) {
        return Some(cmd);
    }
    let pack = args.first().is_some_and(|a| a == "--pack");
    if pack {
        args.remove(0);
    }
    if args.is_empty() && !pack {
        return None;
    }
    let paths = args.into_iter().map(PathBuf::from).collect();
    Some(if pack {
        Command {
            paths,
            ..Command::new("new")
        }
    } else {
        Command::open(paths)
    })
}
