//! Only copy data in native callbacks. Defer updates, file pickers and message
//! boxes until Core UI has returned, including nested modal message loops.
use super::api::{H, Ui, read_wide, wide};
use foldarc::session::Command;
use foldarc_core::catalog::Result;
use std::cell::{Cell, RefCell};
use std::collections::VecDeque;
use std::ffi::{CStr, CString, OsString, c_char, c_void};
use std::os::windows::ffi::OsStringExt;
use std::path::PathBuf;
use std::ptr::{null, null_mut};
use windows_sys::Win32::UI::Input::KeyboardAndMouse::*;

pub enum Event {
    Action(Box<Command>),
    Resize(i32, i32),
    Drop(Vec<PathBuf>),
    SelectPage,
    QueryEdited,
    QueryFocus(bool),
    Invalid,
}

thread_local! {
    static QUEUE:RefCell<VecDeque<Event>>=const {RefCell::new(VecDeque::new())};
    static IN_PDF:Cell<bool>=const {Cell::new(false)};
    static IN_QUERY:Cell<bool>=const {Cell::new(false)};
    static IN_TEXT:Cell<bool>=const {Cell::new(false)};
}
pub fn pop() -> Option<Event> {
    QUEUE.with_borrow_mut(VecDeque::pop_front)
}
pub(super) fn take_resize() -> Option<(i32, i32)> {
    QUEUE.with_borrow_mut(|q| {
        let &Event::Resize(w, h) = q.front()? else {
            return None;
        };
        q.pop_front();
        Some((w, h))
    })
}
fn push(event: Event) {
    QUEUE.with_borrow_mut(|q| match (event, q.back_mut()) {
        (Event::Resize(w, h), Some(Event::Resize(prev, prev_h))) => (*prev, *prev_h) = (w, h),
        (Event::Drop(files), Some(Event::Drop(batch))) => batch.extend(files),
        (Event::QueryEdited, Some(Event::QueryEdited)) => (),
        (event, _) => q.push_back(event),
    });
}
fn action(op: &str) {
    queue_command(Command::new(op));
}
fn queue_command(command: Command) {
    push(Event::Action(Box::new(command)));
}
fn down(key: u16) -> bool {
    unsafe { GetKeyState(key as i32) < 0 }
}

extern "C" fn changed(_: H, _: *const c_char, json: *const c_char, _: *mut c_void) {
    if json.is_null() {
        return;
    }
    let data = unsafe { CStr::from_ptr(json) }.to_bytes();
    if data == b"null" {
        return;
    }
    if let Ok(mut cmd) = serde_json::from_slice::<Command>(data) {
        if cmd.tab_id == 0 && cmd.op == "all" {
            // The header checkbox toggles. Ctrl+A is always additive.
            cmd.op = "toggleAll".into();
        }
        cmd.multi = down(VK_CONTROL);
        cmd.range = down(VK_SHIFT);
        queue_command(cmd);
    } else {
        push(Event::Invalid);
    }
}
extern "C" fn dropped(_: H, path: *const u16, _: *mut c_void) {
    let path = unsafe { read_wide(path) };
    if !path.is_empty() {
        push(Event::Drop(vec![PathBuf::from(OsString::from_wide(path))]));
    }
}
extern "C" fn resize(_: H, width: i32, height: i32, _: *mut c_void) {
    if width > 0 && height > 0 {
        push(Event::Resize(width, height));
    }
}
extern "C" fn close(_: H, _: *mut c_void) -> i32 {
    action("quit");
    0
}
pub(super) fn in_pdf() -> bool {
    IN_PDF.get()
}
extern "C" fn page_focus(_: H, p: *mut c_void) {
    IN_PDF.set(!p.is_null());
    if !p.is_null() {
        push(Event::SelectPage);
    }
    IN_TEXT.set(!p.is_null());
}
pub(super) fn in_query() -> bool {
    IN_QUERY.get()
}
extern "C" fn query_focus(w: H, p: *mut c_void) {
    IN_QUERY.set(!p.is_null());
    push(Event::QueryFocus(in_query()));
    focus(w, p);
}
extern "C" fn query_edit(_: H, _: *const c_char, _: *const c_char, hwnd: *mut c_void) {
    if in_query() {
        push(Event::QueryEdited);
        unsafe {
            windows_sys::Win32::UI::WindowsAndMessaging::SetTimer(
                hwnd,
                super::SEARCH_TIMER,
                160,
                None,
            );
        }
    }
}
extern "C" fn focus(_: H, p: *mut c_void) {
    IN_PDF.set(false);
    IN_TEXT.set(!p.is_null());
}
extern "C" fn key(_: H, code: i32, _: *mut c_void) {
    let vk = code as u16;
    if down(VK_CONTROL) {
        match vk {
            VK_E if !IN_TEXT.get() => action(if down(VK_SHIFT) {
                "reviewEdit"
            } else {
                "externalEdit"
            }),
            VK_O => action("open"),
            VK_N if down(VK_SHIFT) => queue_command(Command {
                value: "mkdir".into(),
                ..Command::new("edit")
            }),
            VK_N => action("new"),
            VK_F => action("query"),
            VK_L | VK_D => action("location"),
            VK_S => action(if down(VK_SHIFT) { "saveAs" } else { "save" }),
            VK_W => action("paneCloseKey"),
            VK_T => action("paneNew"),
            VK_TAB => action(if down(VK_SHIFT) {
                "paneReverse"
            } else {
                "paneCycle"
            }),
            VK_A if !IN_TEXT.get() => action(if down(VK_SHIFT) { "none" } else { "all" }),
            VK_I if !IN_TEXT.get() => action("invert"),
            VK_C if !IN_TEXT.get() => action("copyFiles"),
            VK_X if !IN_TEXT.get() => action("cutFiles"),
            VK_V if !IN_TEXT.get() => action("paste"),
            VK_Z if !IN_TEXT.get() => action("undoDelete"),
            _ => {}
        }
    } else if down(VK_MENU) {
        match vk {
            VK_LEFT => action("back"),
            VK_RIGHT => action("forward"),
            VK_UP => action("up"),
            VK_RETURN => action("properties"),
            _ => {}
        }
    } else if vk == VK_ESCAPE {
        action("esc");
    } else if !IN_TEXT.get() {
        match vk {
            VK_APPS => action("menuKey"),
            VK_SPACE => action("playMedia"),
            VK_F10 if down(VK_SHIFT) => action("menuKey"),
            VK_BACK => action("up"),
            VK_F5 => action("refresh"),
            VK_F4 => action("location"),
            VK_F6 => action("paneFocusKey"),
            VK_F3 => action("query"),
            VK_DELETE => action(if down(VK_SHIFT) {
                "permanent"
            } else {
                "remove"
            }),
            VK_F2 => queue_command(Command {
                value: "rename".into(),
                ..Command::new("edit")
            }),
            VK_RETURN => queue_command(Command {
                value: "picked".into(),
                ..Command::new("enter")
            }),
            _ => {}
        }
    }
}

pub(super) const BUTTONS: [(&str, &str, &str); 7] = [
    ("settings", "gear", "设置"),
    ("bench", "box", "文件工作台"),
    ("manager", "workbench", "返回资源管理器"),
    ("theme", "moon", "切换主题"),
    ("captionOpen", "folder", "打开"),
    ("resume", "list", "文件列表"),
    ("home", "home", "首页"),
];
pub(super) fn in_text() -> bool {
    IN_TEXT.get()
}
extern "C" fn clicked(_: H, p: *mut c_void) {
    if let Some((op, _, _)) = BUTTONS.get(p as usize) {
        action(op);
    }
}
pub fn icon(ui: &Ui, h: H, name: &str) -> Result<()> {
    let paths: serde_json::Value =
        serde_json::from_str(include_str!("../../../../src/ui/icons.json"))?;
    let d = paths["paths"][name].as_str().ok_or("找不到标题栏图标")?;
    let svg = CString::new(format!(
        r#"<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path d="{d}" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>"#
    ))?;
    unsafe {
        (ui.api.titlebar_caption_button_set_svg)(h, svg.as_ptr());
    }
    Ok(())
}

// The custom caption and the task switcher use separate icon sources.
// LR_SHARED keeps both handles valid for the lifetime of the executable.
#[cfg(target_env = "msvc")]
fn window_icons(ui: &Ui, verify: bool) -> Result<()> {
    use windows_sys::Win32::{
        System::LibraryLoader::GetModuleHandleW,
        UI::{HiDpi::GetSystemMetricsForDpi, WindowsAndMessaging::*},
    };
    unsafe {
        let module = GetModuleHandleW(null());
        let scale = (ui.api.window_dpi_scale)(ui.win);
        let dpi = (scale * 96.).round().clamp(96., 768.) as u32;
        for (kind, metric) in [(ICON_SMALL, SM_CXSMICON), (ICON_BIG, SM_CXICON)] {
            let size = GetSystemMetricsForDpi(metric, dpi);
            let icon = LoadImageW(
                module,
                std::ptr::without_provenance(1),
                IMAGE_ICON,
                size,
                size,
                LR_SHARED,
            );
            if icon.is_null() {
                return Err(std::io::Error::last_os_error().into());
            }
            if verify {
                if SendMessageW(ui.hwnd, WM_GETICON, kind as usize, 0) != icon as isize {
                    return Err(format!("Window icon mismatch ({size}px)").into());
                }
            } else {
                SendMessageW(ui.hwnd, WM_SETICON, kind as usize, icon as isize);
            }
        }
    }
    Ok(())
}

pub(super) fn verify_icons(_ui: &Ui) -> Result<()> {
    #[cfg(target_env = "msvc")]
    window_icons(_ui, true)?;
    Ok(())
}

pub fn connect(ui: &Ui, dark: bool) -> Result<(H, Vec<H>)> {
    #[cfg(target_env = "msvc")]
    let _ = window_icons(ui, false);
    let api = &ui.api;
    let bar = ui.find(c"caption");
    let mut logo =
        image::load_from_memory(include_bytes!("../../../../src/ui/assets/caption.png"))?
            .into_rgba8();
    for pixel in logo.as_chunks_mut::<4>().0 {
        pixel.swap(0, 2);
    }
    let mut theme = 0;
    let mut nav = Vec::with_capacity(BUTTONS.len());
    unsafe {
        (api.titlebar_set_title_weight)(bar, 600);
        (api.titlebar_set_icon_pixels)(
            bar,
            logo.as_ptr().cast(),
            logo.width() as i32,
            logo.height() as i32,
        );
        for (i, (op, name, tip)) in BUTTONS.iter().copied().enumerate() {
            let h = (api.titlebar_add_caption_button)(bar, null());
            let id = CString::new(format!("caption.{op}"))?;
            (api.widget_set_id)(h, id.as_ptr());
            if op == "theme" {
                theme = h;
            }
            nav.push(h);
            icon(ui, h, if op == "theme" && dark { "sun" } else { name })?;
            (api.widget_set_tooltip)(h, wide(tip).as_ptr());
            (api.widget_on_click)(h, clicked, i as *mut c_void);
        }
        for (id, tip) in [
            (c"systemFolder", "在系统文件管理器中打开"),
            (c"copyFiles", "复制为文件  Ctrl+C"),
            (c"pasteLocal", "粘贴文件  Ctrl+V"),
            (c"cut", "剪切  Ctrl+X"),
            (c"delete", "删除  Del"),
            (c"invert", "反选  Ctrl+I"),
            (c"viewMode", "视图与列设置"),
            (c"togglePattern", "正则表达式 · 匹配文件名"),
            (c"find", "搜索  Enter"),
            (c"paneNew", "新建标签页  Ctrl+T"),
            (c"paneSplit", "分栏 / 解除分栏"),
            (c"peerUpLeft", "上一级"),
            (c"peerUpRight", "上一级"),
            (c"peerUpTop", "上一级"),
            (c"peerUpBottom", "上一级"),
            (c"treeSwitch", "显示或隐藏目录"),
            (c"peekSwitch", "显示或隐藏预览"),
            (c"openPreview", "用默认应用打开"),
            (c"itemProperties", "属性  Alt+Enter"),
            (c"peekFit", "适应窗口"),
            (c"peekActual", "预览原始比例"),
            (c"expandPeek", "快速查看  Space"),
            (c"dockPeek", "收起快速查看"),
            (c"hidePreview", "关闭预览栏"),
            (c"lookPrev", "上一项  ←"),
            (c"lookNext", "下一项  →"),
            (c"findPreview", "查找与复制文字"),
            (c"matchPrev", "上一处"),
            (c"matchNext", "下一处"),
            (c"closeFind", "关闭查找"),
            (c"previousSheet", "上一工作表"),
            (c"followingSheet", "下一工作表"),
            (c"prevPreviewPage", "上一页"),
            (c"nextPreviewPage", "下一页"),
            (c"newTab", "新建压缩包  Ctrl+N"),
            (c"openTab", "打开压缩包  Ctrl+O"),
            (c"add", "添加文件"),
            (c"newItem", "新建"),
            (c"rename", "重命名  F2"),
            (c"remove", "从压缩包移除  Del"),
            (c"readOnly", "只读锁"),
            (c"chooseOutput", "选择保存路径"),
            (c"save", "保存  Ctrl+S"),
            (c"verify", "测试压缩包"),
            (c"eye", "显示或隐藏密码"),
            (c"level", "切换压缩级别"),
            (c"back", "后退  Alt+← · 鼠标侧键 1"),
            (c"forward", "前进  Alt+→ · 鼠标侧键 2"),
            (c"refresh", "刷新  F5"),
            (c"up", "返回上一级  Alt+↑"),
            (c"copyPath", "复制路径"),
            (c"all", "全选 / 取消  Ctrl+A"),
            (c"closeTab", "关闭当前压缩包  Ctrl+W"),
            (c"address", "输入目录或压缩包路径  Ctrl+L"),
        ] {
            let w = ui.find(id);
            if w == 0 {
                return Err(format!("未找到控件 {id:?}").into());
            }
            (api.widget_set_tooltip)(w, wide(tip).as_ptr());
        }
        (api.text_input_set_password)(ui.find(c"secret"), 1);
        (api.text_input_set_password)(ui.find(c"keyInput"), 1);
        (api.text_area_set_read_only)(ui.find(c"text"), 1);
        (api.text_area_set_read_only)(ui.find(c"readBody"), 1);
        for id in [
            c"address",
            c"editName",
            c"settingsQuery",
            c"secret",
            c"keyInput",
            c"readQuery",
            c"readBody",
            c"destination",
            c"text",
        ] {
            (api.widget_on_focus)(ui.find(id), focus, std::ptr::dangling_mut());
            (api.widget_on_blur)(ui.find(id), focus, null_mut());
        }
        let query = ui.find(c"query");
        (api.widget_on_focus)(query, query_focus, std::ptr::dangling_mut());
        (api.widget_on_blur)(query, query_focus, null_mut());
        (api.page_watch)(ui.page, c"query".as_ptr(), query_edit, ui.hwnd);
        let page = ui.find(c"previewNumber");
        (api.widget_on_focus)(page, page_focus, std::ptr::dangling_mut());
        (api.widget_on_blur)(page, page_focus, null_mut());
        (api.window_on_drop)(ui.win, dropped, null_mut());
        (api.window_on_key)(ui.win, key, null_mut());
        (api.window_on_close_request)(ui.win, close, null_mut());
        (api.window_on_resize)(ui.win, resize, null_mut());
        (api.page_watch)(ui.page, c"action".as_ptr(), changed, null_mut());
    }
    Ok((theme, nav))
}
