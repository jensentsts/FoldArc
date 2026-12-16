mod api;
mod controls;
mod events;
mod fileops;
mod layout;
mod menus;
mod shell;
mod smoke;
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
use std::ptr::{null, null_mut};
use windows_sys::Win32::System::Com::{COINIT_APARTMENTTHREADED, CoInitializeEx, CoUninitialize};
use windows_sys::Win32::UI::WindowsAndMessaging::*;
use worker::{Answer, Content, Workers};

const PAGE: &str = include_str!(concat!(env!("OUT_DIR"), "/main.uix"));
const TIMER: usize = 0xFA16;

struct Pending {
    op: String,
    cancel: Cancel,
}

struct Window {
    ui: Ui,
    workers: Workers,
    pending: Option<Pending>,
    queued: Option<Command>,
    view: Value,
    preview: Option<Preview>,
    settings: bool,
    tree: bool,
    peek: bool,
    dark: bool,
    theme: H,
    nav: Vec<H>,
    level: Level,
    revealed: bool,
    editing: bool,
    quitting: bool,
    closed: bool,
    busy: bool,
    notice: String,
    width: i32,
    cfg: Value,
    mode: usize,
    expanded: bool,
    format: usize,
    collapsed: bool,
    last_text: String,
}

impl Window {
    fn new(dark: bool) -> Result<Self> {
        let ui = Ui::create(PAGE, dark)?;
        let (theme, nav) = events::connect(&ui, dark)?;
        let workers = Workers::new(ui.hwnd)?;
        ui.set(c"version", &foldarc::VERSION)?;
        let mut window = Self {
            ui,
            workers,
            pending: None,
            queued: None,
            view: Value::Null,
            preview: None,
            settings: false,
            tree: true,
            peek: true,
            dark,
            theme,
            nav,
            level: Level::Normal,
            revealed: false,
            editing: false,
            quitting: false,
            closed: false,
            busy: false,
            notice: String::new(),
            width: 0,
            cfg: layout::defaults(),
            mode: 0,
            expanded: false,
            format: 0,
            collapsed: false,
            last_text: String::new(),
        };
        window.ui.set(c"about", &layout::about())?;
        window.ui.set(c"cfg", &window.cfg)?;
        window.resize(1180)?;
        window.draw(Session::default().frame(&[]), "home")?;
        Ok(window)
    }

    fn is(&self, key: &str) -> bool {
        self.view[key].as_bool().unwrap_or(false)
    }
    fn get(&self, key: &str) -> &str {
        self.view[key].as_str().unwrap_or_default()
    }
    fn notice(&mut self, s: &str) -> Result<()> {
        if s != self.notice {
            self.notice = s.chars().take(360).collect();
            self.ui.set(c"notice", &self.notice)?;
        }
        Ok(())
    }

    fn draw(&mut self, frame: Frame, op: &str) -> Result<()> {
        let Frame {
            view,
            preview,
            external,
        } = frame;
        let changed =
            self.view["tab"] != view["tab"] || self.view["saved"] != view["saved"] || op == "save";
        let previous = self.view["options"] == true;
        let location_changed = self.view["address"] != view["address"];
        self.view = view;
        if self.view["options"] == true && (changed || !previous) {
            self.prepare_output()?;
        }
        self.layout()?;
        let view = &self.view;
        let ui = &self.ui;
        if changed {
            ui.set(c"secret", &"")?;
            self.revealed = false;
            unsafe {
                (ui.api.text_input_set_password)(ui.find(c"secret"), 1);
            }
        }
        if self.editing {
            self.editing = false;
            ui.set(c"edit", &"")?;
        }
        let reset = !matches!(op, "select" | "all" | "lock" | "test" | "extract" | "smart")
            || location_changed;
        if reset || self.settings {
            let short = view["title"].as_str().unwrap_or("叠卷");
            ui.title(&if view["home"] == true {
                short.to_owned()
            } else {
                format!("{short}    —    叠卷")
            });
        }
        if reset {
            ui.set(c"parentPicked", &false)?;
            ui.set(c"drivePicked", &0)?;
            ui.set(c"editingPath", &false)?;
            ui.set(c"address", &view["address"])?;
            ui.set(c"query", &view["query"])?;
        }
        if self.settings {
            ui.set(c"settings", &false)?;
            self.settings = false;
            self.sync_caption();
        }
        ui.set(c"v", view)?;
        if reset {
            unsafe {
                (ui.api.debug_scroll_set)(ui.find(c"files"), 0.0);
            }
        }
        self.last_text.clear();
        self.preview = preview;
        self.request_preview()?;
        ui.paint();
        if let Some(path) = external {
            shell::open_external(ui.hwnd, &path)?;
        }
        Ok(())
    }

    fn request_preview(&self) -> Result<()> {
        let ui = &self.ui;
        ui.set(c"preview", &"")?;
        ui.set(c"note", &"")?;
        unsafe {
            (ui.api.gh_img_view_clear)(ui.find(c"picture"));
            (ui.api.text_area_set_text)(ui.find(c"text"), wide("").as_ptr());
        }
        Ok(())
    }

    fn read_preview(&mut self) {
        self.workers.preview(if self.peek {
            self.preview.clone()
        } else {
            None
        });
    }

    fn show(&mut self, content: Content) -> Result<()> {
        let ui = &self.ui;
        unsafe {
            match content {
                Content::Text(s) => {
                    ui.set(c"preview", &"text")?;
                    (ui.api.text_area_set_text)(ui.find(c"text"), wide(&s).as_ptr());
                    self.last_text = s;
                }
                Content::Note(note) => {
                    ui.set(c"note", &note.chars().take(180).collect::<String>())?
                }
                Content::Image { w, h, pixels } => {
                    let canvas = ui.find(c"picture");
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
                    (ui.api.gh_img_view_fit)(canvas);
                }
            }
            (ui.api.window_invalidate)(ui.win);
        }
        Ok(())
    }

    fn dispatch(&mut self, cmd: Command) -> Result<()> {
        let op = cmd.op.clone();
        let cancel = self.workers.send(cmd)?;
        self.pending = Some(Pending { op, cancel });
        unsafe {
            SetTimer(self.ui.hwnd, TIMER, 145, None);
        }
        Ok(())
    }

    fn receive(&mut self) -> Result<()> {
        while let Ok(item) = self.workers.answers.try_recv() {
            if let Answer::Preview(id, data) = item {
                if self.workers.current(id) {
                    self.show(data)?;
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
                    self.draw(*frame, &pending.op)?;
                    self.read_preview();
                }
                Answer::Error(e) => {
                    self.queued = None;
                    self.notice(&e)?;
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

    fn pump(&mut self) -> Result<()> {
        while let Some(event) = events::pop() {
            let result = match event {
                Event::Resize(width) => self.resize(width),
                Event::Action(cmd) => self.command(cmd),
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
        Ok(())
    }

    fn resize(&mut self, width: i32) -> Result<()> {
        if width != self.width {
            self.width = width;
            self.layout()?;
        }
        Ok(())
    }

    fn run(&mut self, paths: Vec<PathBuf>) -> Result<()> {
        if !paths.is_empty() {
            self.dispatch(Command::open(paths))?;
        }
        unsafe {
            (self.ui.api.window_show)(self.ui.win);
            let mut msg = MSG::default();
            while !self.closed {
                match GetMessageW(&mut msg, null_mut(), 0, 0) {
                    0 => break,
                    -1 => return Err(std::io::Error::last_os_error().into()),
                    _ => {}
                }
                if msg.hwnd == self.ui.hwnd && msg.message == WM_TIMER && msg.wParam == TIMER {
                    KillTimer(self.ui.hwnd, TIMER);
                    if self.pending.is_some() {
                        self.busy = true;
                        self.ui.set(c"busy", &true)?;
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

struct Apartment;
impl Drop for Apartment {
    fn drop(&mut self) {
        unsafe { CoUninitialize() }
    }
}

pub fn run() -> Result<()> {
    if unsafe { CoInitializeEx(null(), COINIT_APARTMENTTHREADED as u32) } < 0 {
        return Err("无法初始化 Windows 窗口线程".into());
    }
    let _com = Apartment;
    let args: Vec<OsString> = std::env::args_os().skip(1).collect();
    if args.first().is_some_and(|a| a == "--check-ui") {
        let out = PathBuf::from(args.get(1).ok_or("需要空白测试目录")?);
        return smoke::check(&out);
    }
    let mut app = Window::new(shell::system_dark())?;
    app.run(args.into_iter().map(PathBuf::from).collect())
}
