//! One owner for mutations. Preview reads are cancellable, and never keep a
//! queue of obsolete image buffers while the selection moves.
mod delimited;
use super::markdown;
pub(super) mod pdf;
use super::shell;
use foldarc::plugins::Package;
use foldarc::session::{Command, Frame, Preview, Session};
use foldarc_core::catalog::{Cancel, Result};
pub(super) use pdf::{PdfSource, test_pdf};
use std::io::Cursor;
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::sync::{Arc, Mutex, mpsc};
use std::thread;
use windows_sys::Win32::Foundation::HWND;
use windows_sys::Win32::UI::WindowsAndMessaging::{PostMessageW, WM_APP};

pub const WAKE: u32 = WM_APP + 481;
pub enum Content {
    Animation(super::animation::Timeline),
    Media(super::media::Source),
    Outline(Box<super::archive_preview::Outline>),
    Text(String),
    Markdown(String, Vec<markdown::Line>, bool),
    Image {
        w: u32,
        h: u32,
        pixels: Vec<u8>,
        pdf: Option<PdfSource>,
    },
    Note(String),
}

pub enum Renderer {
    External(Arc<Package>, std::path::PathBuf),
    Included(
        &'static str,
        std::path::PathBuf,
        super::providers::converter::Grant,
    ),
}
fn decode(preview: Preview, plugin: Option<Renderer>, cancel: &Cancel) -> Result<Content> {
    if preview.sequence().is_some()
        && std::path::Path::new(preview.filename())
            .extension()
            .is_some_and(|s| s.eq_ignore_ascii_case("svg"))
    {
        let bytes = preview.prefix(foldarc::plugins::CAP, cancel)?;
        if bytes.len() as u64 != preview.size() {
            return Err("预览输入超过上限".into());
        }
        return super::host::render_builtin("svg", bytes, cancel)?
            .ok_or_else(|| "无法读取图片".into());
    }
    if let Some(Renderer::Included(ext, profile, grant)) = &plugin {
        use super::providers::converter;
        if let Some(p) = converter::provider(ext)
            && profile.is_absolute()
            && !p.renders(&foldarc::preferences::read(profile))
        {
            return Ok(Content::Note(String::new()));
        }
        if grant.allowed
            && preview.size() <= pdf::LIMIT as u64
            && let Some(p) = converter::provider(ext)
            && p.grant(profile) == *grant
            && p.valid(std::path::Path::new(&grant.path))
            && let Ok(bytes) = preview.prefix(pdf::LIMIT, cancel)
            && bytes.len() as u64 == preview.size()
            && let Ok(data) = converter::convert(profile, ext, grant, &bytes, cancel)
            && let Ok(result) = pdf::render(Arc::new(data), 1, cancel)
        {
            return Ok(result);
        }
        cancel.check()?;
        let kind = super::providers::office::kind(ext);
        let document_kind = match *ext {
            "docx" | "docm" | "dotx" => Some(7),
            "odt" | "odp" => Some(9),
            "doc" => Some(10),
            "ppt" | "pps" => Some(11),
            _ => None,
        };
        if kind.is_some() || document_kind.is_some() {
            if preview.size() > pdf::LIMIT as u64 {
                return Ok(Content::Note("文档预览上限为 32 MiB".into()));
            }
            let bytes = Arc::new(preview.prefix(pdf::LIMIT, cancel)?);
            if bytes.len() as u64 != preview.size() {
                return Ok(Content::Note("文档读取不完整，请重新打开".into()));
            }
            if kind == Some(2)
                && let Ok(page) = pdf::extract(bytes.clone(), 6, cancel)
            {
                return Ok(page);
            }
            cancel.check()?;
            if kind.is_some()
                && let Ok(page) = pdf::render_page(bytes.clone(), 1, cancel, kind)
            {
                return Ok(page);
            }
            cancel.check()?;
            if let Some(n) = document_kind
                && let Ok(text) = pdf::extract(bytes, n, cancel)
            {
                return Ok(text);
            }
            return Ok(Content::Note(
                "无法读取文档，可能已加密或格式不受支持。请用默认应用打开".into(),
            ));
        }
        let input = preview.prefix(foldarc::plugins::CAP, cancel)?;
        if let Some(result) = super::host::render_builtin(ext, input, cancel)? {
            return Ok(result);
        }
        return Ok(Content::Note(
            "无法生成预览，文件过大或没有可显示内容".into(),
        ));
    }
    if let Some(Renderer::External(p, profile)) = plugin
        && p.still_permitted(&profile)
        && super::providers::PreviewControl::package(&p)
            .is_some_and(|c| c.renders(&foldarc::preferences::read(&profile)))
    {
        let input = preview.prefix(foldarc::plugins::CAP, cancel)?;
        match super::host::render(&p, input, cancel) {
            Ok(Some(result)) => return Ok(result),
            Ok(None) => {}
            Err(_) => {
                cancel.check()?;
                p.pause();
            }
        }
    }
    if let Some(result) = super::media::prepare(&preview, cancel) {
        return result;
    }
    if let Some(outline) = super::archive_preview::inspect(&preview, cancel) {
        return Ok(outline);
    }
    let extension = std::path::Path::new(preview.filename())
        .extension()
        .and_then(|s| s.to_str())
        .map(str::to_ascii_lowercase);
    if matches!(
        extension.as_deref(),
        Some("exe" | "dll" | "sys" | "msi" | "lnk")
    ) {
        return Ok(Content::Note(String::new()));
    }
    if extension.as_ref().is_some_and(|e| {
        super::providers::converter::provider(e).is_some_and(|p| p.id == "documents")
    }) {
        return Ok(Content::Note("Office 文档预览已关闭".into()));
    }
    if extension.as_deref() == Some("pdf") {
        if preview.size() > pdf::LIMIT as u64 {
            return Ok(Content::Note("PDF 预览上限为 32 MiB".into()));
        }
        let bytes = preview.prefix(pdf::LIMIT, cancel)?;
        let result = pdf::render(Arc::new(bytes), 1, cancel);
        cancel.check()?;
        return Ok(result.unwrap_or_else(|_| {
            Content::Note("无法预览 PDF 首页，文件可能损坏、加密或系统不支持".into())
        }));
    }
    let full = preview.sequence().is_some();
    let bytes = if full {
        if preview.size() > 96 << 20 {
            return Err("图片较大，已暂停预览".into());
        }
        preview.prefix(96 << 20, cancel)?
    } else {
        preview.bytes(cancel)?
    };
    cancel.check()?;
    if !preview.is_image() {
        let text = if bytes.starts_with(&[0xff, 0xfe]) || bytes.starts_with(&[0xfe, 0xff]) {
            let utf16 = bytes[2..].as_chunks::<2>().0.iter().map(|p| {
                if bytes[0] == 0xff {
                    u16::from_le_bytes([p[0], p[1]])
                } else {
                    u16::from_be_bytes([p[0], p[1]])
                }
            });
            String::from_utf16_lossy(&utf16.collect::<Vec<_>>())
        } else if bytes.contains(&0) {
            return Ok(Content::Note("二进制文件 · 仅显示属性".into()));
        } else {
            let text = String::from_utf8_lossy(&bytes);
            if text.matches('\u{fffd}').take(9).count() > 8 {
                return Ok(Content::Note("无法识别文本编码".into()));
            }
            text.trim_start_matches('\u{feff}').to_owned()
        };
        let text = text.replace('\0', "�");
        let delimiter = match extension.as_deref() {
            Some("md" | "markdown" | "mdx") => {
                let (lines, partial) =
                    markdown::render(&text, preview.size() > bytes.len() as u64, cancel)?;
                return Ok(Content::Markdown(text, lines, partial));
            }
            Some("csv") => ',',
            Some("tsv") => '\t',
            _ => return Ok(Content::Text(text)),
        };
        let partial = preview.size() > bytes.len() as u64;
        return Ok(Content::Text(delimited::render(
            &text, delimiter, partial, cancel,
        )?));
    }
    if extension.as_deref() == Some("gif") && preview.size() <= 16 << 20 {
        if let Some(g) = super::animation::decode(&bytes, cancel) {
            return Ok(Content::Animation(g));
        }
        cancel.check()?;
    }
    let mut reader = image::ImageReader::new(Cursor::new(bytes)).with_guessed_format()?;
    let mut limits = image::Limits::default();
    limits.max_image_width = Some(16384);
    limits.max_image_height = Some(16384);
    limits.max_alloc = Some(96 << 20);
    reader.limits(limits);
    let mut img = reader.decode()?;
    cancel.check()?;
    if full && u64::from(img.width()) * u64::from(img.height()) > (24 << 20) {
        return Err("图片较大，已暂停预览".into());
    }
    if !full && img.width().max(img.height()) > 1600 {
        img = img.thumbnail(1600, 1600);
    }
    let buf = img.into_rgba8();
    let (w, h) = buf.dimensions();
    Ok(rgba(buf.into_raw(), w, h))
}
pub(super) fn rgba(mut buf: Vec<u8>, w: u32, h: u32) -> Content {
    for p in buf.as_chunks_mut::<4>().0 {
        p.swap(0, 2);
        let alpha = p[3] as u16;
        if alpha != 255 {
            for value in &mut p[..3] {
                *value = ((*value as u16 * alpha + 127) / 255) as u8;
            }
        }
    }
    Content::Image {
        w,
        h,
        pixels: buf,
        pdf: None,
    }
}

pub enum Answer {
    Imported(foldarc::shelf::GoImportReport),
    Packed(Vec<std::path::PathBuf>),
    Explorer(bool),
    Update(Box<Frame>),
    Outbound(Vec<std::path::PathBuf>),
    TabOffer(Vec<u16>),
    Error(String),
    Preview(u64, Content),
}

type Request = (Command, Cancel);
enum Input {
    File(Box<Preview>, Option<Renderer>),
    Page(Arc<Vec<u8>>, u32, Option<u8>),
    Slides(Arc<Vec<u8>>),
    Book(Arc<super::providers::office::workbook::Book>, u32),
    Photo(Box<super::gallery::Request>),
}
type Read = (u64, Input, Cancel);
pub struct Workers {
    pub(super) icons: super::icons::Icons,
    actions: mpsc::SyncSender<Request>,
    pub answers: mpsc::Receiver<Answer>,
    next: Arc<Mutex<Option<Read>>>,
    notify: mpsc::SyncSender<()>,
    preview: Cancel,
    serial: u64,
}

pub(super) fn post(hwnd: usize) {
    // A notification carries no pointers. The receiver owns the result.
    unsafe {
        PostMessageW(hwnd as HWND, WAKE, 0, 0);
    }
}

impl Workers {
    pub fn new(hwnd: HWND) -> Result<Self> {
        let address = hwnd as usize;
        let (actions, requests) = mpsc::sync_channel::<Request>(1);
        let (tx, answers) = mpsc::sync_channel(3);
        let output = tx.clone();
        thread::Builder::new()
            .name("workspace".into())
            .spawn(move || {
                let mut state = Session::default();
                let mut discs = super::iso::Discs::default();
                let mut files = super::fileops::Files::default();
                let apartment = super::fileops::Apartment::new();
                let mut roots = Vec::new();
                let mut drives = super::layout::DriveSnapshot::default();
                while let Ok((cmd, cancel)) = requests.recv() {
                    let subject = match cmd.op.as_str() {
                        "address" if !cmd.value.is_empty() => Some(cmd.value.clone()),
                        "open" | "deleteLocal" | "copyHere" | "moveHere"
                            if cmd.paths.len() == 1 =>
                        {
                            Some(cmd.paths[0].display().to_string())
                        }
                        _ => None,
                    };
                    let result = catch_unwind(AssertUnwindSafe(|| -> Result<Answer> {
                        if matches!(
                            cmd.op.as_str(),
                            "updateMenu"
                                | "updateAssociations"
                                | "updateModern"
                                | "updateZipPreview"
                                | "switchZipPreview"
                        ) {
                            super::explorer::update(&cmd.op, cmd.id == 1, &cancel)?;
                            return Ok(Answer::Explorer(
                                cmd.op == "updateAssociations" && cmd.id == 1,
                            ));
                        }
                        if cmd.op == "importHistory" {
                            let shelf = cmd
                                .providers
                                .as_ref()
                                .and_then(|items| {
                                    items.iter().find(|p| {
                                        p.id == cmd.value
                                            && matches!(p.id.as_str(), "clipboard" | "station")
                                    })
                                })
                                .ok_or("请先启用此插件")?;
                            let source = cmd
                                .paths
                                .first()
                                .filter(|_| cmd.confirmed)
                                .ok_or("未选择目录")?;
                            return Ok(Answer::Imported(shelf.import_go_v1(source, &cancel)?));
                        }
                        if cmd.op == "shellPack" {
                            return super::shell_actions::pack_beside(
                                &cmd.paths, &cmd.value, &cancel,
                            )
                            .map(Answer::Packed);
                        }
                        if cmd.op == "invalidShell" {
                            return Err("右键菜单操作或所选文件无效".into());
                        }
                        if cmd.op == "paneExport" {
                            cancel.check()?;
                            let text = state
                                .export_tab(cmd.id, cmd.tab_view.as_ref().ok_or("缺少标签快照")?)?;
                            let data = text.encode_utf16().chain([0]).collect();
                            cancel.check()?;
                            return Ok(Answer::TabOffer(data));
                        }
                        if matches!(cmd.op.as_str(), "exportCopy" | "exportDrag") {
                            let clicked = (cmd.op == "exportDrag").then_some(cmd.id);
                            return Ok(Answer::Outbound(state.outbound(clicked, &cancel)?));
                        }
                        if roots.is_empty()
                            || matches!(cmd.op.as_str(), "systemLocation" | "explore" | "refresh")
                        {
                            roots = shell::locations();
                        }
                        if let Err(e) = &apartment {
                            return Err(e.to_string().into());
                        }
                        let viewport = cmd.op == "viewport";
                        let filtering = matches!(cmd.op.as_str(), "liveSearch" | "search");
                        if matches!(cmd.op.as_str(), "mount" | "eject" | "shellMount") {
                            discs.run(&mut state, cmd, &cancel)?;
                            roots = shell::locations();
                        } else {
                            files.run(address, &mut state, cmd, &cancel)?;
                        }
                        let mut frame = if viewport {
                            state.viewport_frame()
                        } else {
                            state.frame(&roots)
                        };
                        drives.decorate(&mut frame.view, filtering);
                        if !viewport {
                            frame.view["panes"] = state.pane_model(&roots);
                            if let Some(hint) = state.restored_tab_view() {
                                frame.view["Imported"] = serde_json::to_value(hint)?;
                            }
                            state.preview_summary(&mut frame.view);
                            discs.decorate(&state, &mut frame.view);
                        }
                        Ok(Answer::Update(Box::new(frame)))
                    }));
                    let response = match result {
                        Ok(Ok(answer)) => answer,
                        Ok(Err(e)) => {
                            let message = e.to_string();
                            let failure = if let Some(path) = subject
                                && e.is::<std::io::Error>()
                                && !message.contains(&path)
                                && !matches!(message.as_str(), "操作已取消" | "已取消操作")
                            {
                                format!("{path}\n{message}")
                            } else {
                                message
                            };
                            Answer::Error(failure)
                        }
                        Err(_) => Answer::Error("处理此项目时出错，当前视图已保留".into()),
                    };
                    if output.send(response).is_err() {
                        break;
                    }
                    post(address);
                }
            })?;
        let (notify, signals) = mpsc::sync_channel(1);
        let next = Arc::new(Mutex::new(None::<Read>));
        let slot = next.clone();
        thread::Builder::new()
            .name("preview".into())
            .spawn(move || {
                while signals.recv().is_ok() {
                    let task = slot.lock().unwrap_or_else(|e| e.into_inner()).take();
                    if let Some((id, input, cancel)) = task {
                        let mut ahead = None;
                        let result = catch_unwind(AssertUnwindSafe(|| match input {
                            Input::Photo(req) => {
                                let result = req
                                    .take()
                                    .map(Ok)
                                    .unwrap_or_else(|| decode(req.photo.clone(), None, &cancel));
                                if matches!(result, Ok(Content::Image { .. })) {
                                    ahead = Some(req);
                                }
                                result
                            }
                            Input::File(preview, plugin) => decode(*preview, plugin, &cancel),
                            Input::Book(book, page) => pdf::book_page(book, page),
                            Input::Slides(bytes) => pdf::extract(bytes, 8, &cancel),
                            Input::Page(bytes, page, office) => {
                                pdf::render_page(bytes, page, &cancel, office)
                            }
                        }));
                        if cancel.check().is_err() {
                            continue;
                        }
                        let data = match result {
                            Ok(Ok(value)) => value,
                            Ok(Err(e)) => Content::Note(e.to_string()),
                            Err(_) => Content::Note("预览失败，仍可继续浏览".into()),
                        };
                        if tx.send(Answer::Preview(id, data)).is_err() {
                            break;
                        }
                        post(address);
                        if let Some(req) = ahead {
                            // Publish the requested frame first. There is never a
                            // queue of stale prefetch jobs ahead of a new request.
                            let _ = catch_unwind(AssertUnwindSafe(|| {
                                req.fill(&cancel, |photo| decode(photo, None, &cancel));
                            }));
                        }
                    }
                }
            })?;
        Ok(Self {
            icons: super::icons::Icons::new(hwnd),
            actions,
            answers,
            next,
            notify,
            preview: Cancel::default(),
            serial: 0,
        })
    }
    pub fn send(&self, cmd: Command) -> Result<Cancel> {
        let cancel = Cancel::default();
        self.actions
            .try_send((cmd, cancel.clone()))
            .map_err(|_| "工作线程暂不可用")?;
        Ok(cancel)
    }
    pub fn preview(&mut self, preview: Option<Preview>, plugin: Option<Renderer>) {
        self.enqueue(preview.map(|p| Input::File(Box::new(p), plugin)));
    }
    pub(super) fn photo(&mut self, request: super::gallery::Request) {
        self.enqueue(Some(Input::Photo(Box::new(request))));
    }
    pub(super) fn slides(&mut self, source: &PdfSource) {
        self.enqueue(Some(Input::Slides(source.bytes.clone())));
    }
    pub(super) fn turn(&mut self, source: &PdfSource, page: u32) {
        if let Some(book) = &source.book {
            self.enqueue(Some(Input::Book(book.clone(), page)));
        } else {
            self.enqueue(Some(Input::Page(source.bytes.clone(), page, source.office)));
        }
    }
    fn enqueue(&mut self, input: Option<Input>) {
        self.preview.stop();
        self.serial = self.serial.wrapping_add(1);
        self.preview = Cancel::default();
        *self.next.lock().unwrap_or_else(|e| e.into_inner()) =
            input.map(|p| (self.serial, p, self.preview.clone()));
        let _ = self.notify.try_send(());
    }
    pub fn current(&self, id: u64) -> bool {
        self.serial == id
    }
}
impl Drop for Workers {
    fn drop(&mut self) {
        self.preview.stop();
    }
}
