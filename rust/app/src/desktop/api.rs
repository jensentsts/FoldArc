//! Core UI 1.9: the only dynamic component of the Windows desktop.
//! Load the exact sibling DLL. No search of the current directory or PATH.
//! Handles and callbacks belong to the window thread. C strings passed to
//! synchronous setters are copied by Core UI. Blobs have static lifetime.
use foldarc_core::catalog::Result;
use libloading::os::windows::Library;
use std::ffi::{CStr, CString, c_char, c_void};
use std::ptr::null;
use windows_sys::Win32::Foundation::HWND;
use windows_sys::Win32::System::LibraryLoader::{
    LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR, LOAD_LIBRARY_SEARCH_SYSTEM32,
};

#[repr(C)]
#[derive(Default, Clone, Copy, Debug)]
pub struct Rect {
    pub l: f32,
    pub t: f32,
    pub r: f32,
    pub b: f32,
}
pub type H = u64;
type Text = *const c_char;
type Wide = *const u16;
type Data = *mut c_void;
type Callback = extern "C" fn(H, Data);
type Watch = extern "C" fn(H, Text, Text, Data);
type DropPath = extern "C" fn(H, Wide, Data);
type Key = extern "C" fn(H, i32, Data);
type Close = extern "C" fn(H, Data) -> i32;
type Resize = extern "C" fn(H, i32, i32, Data);
type Draw = extern "C" fn(H, Data, Rect, Data);

#[repr(C)]
#[derive(Clone, Copy)]
pub struct Color {
    pub r: f32,
    pub g: f32,
    pub b: f32,
    pub a: f32,
}

#[repr(C)]
#[derive(Clone, Copy, Default)]
pub struct Point {
    pub x: f32,
    pub y: f32,
}

macro_rules! table {
    ($($name:ident($($arg:ty),*) $(-> $out:ty)?;)+) => {
        pub struct Api {
            $(pub $name: unsafe extern "C" fn($($arg),*) $(-> $out)?,)+
            _library: Library,
        }
        impl Api {
            pub fn load()->Result<Self> {
                let file=std::env::current_exe()?.with_file_name("core-ui.dll");
                // SAFETY: this is the bundled Core UI renderer, loaded from
                // the app directory. The library outlives all of its symbols.
                unsafe {
                    let lib=Library::load_with_flags(file,LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|LOAD_LIBRARY_SEARCH_SYSTEM32)
                        .map_err(|e|format!("无法加载同目录下的 core-ui.dll\n{e}"))?;
                    Ok(Self{
                        $($name:*lib.get::<unsafe extern "C" fn($($arg),*) $(-> $out)?>(concat!("ui_",stringify!($name),"\0").as_bytes())
                          .map_err(|e|format!("Core UI 接口 {} 不可用\n{e}",stringify!($name)))?,)+
                        _library:lib
                    })
                }
            }
        }
    };
}

table! {
    init_with_theme(i32)->i32;
    shutdown();
    asset_register_blob(Text,*const c_void,usize);
    asset_reset();
    page_load_string(Text)->H;
    page_destroy(H);
    page_load_language_string(H,Text,Text);
    page_set_locale(H,Text);
    gh_img_view_set_checkerboard(H,i32);
    gh_img_view_set_wheel_zoom_enabled(H,i32);
    gh_img_view_set_wheel_zoom_smooth_ms(H,f32);
    page_root(H)->H;
    page_menu(H,Text)->H;
    menu_show(H,H,f32,f32);
    foldarc_text_target(H,*mut super::text_menu::State,i32,i32)->H;
    foldarc_text_command(H,H,i32,i32)->i32;
    menu_close(H);
    page_prepare_window(H,*const c_void)->H;
    page_set_json(H,Text,Text)->i32;
    page_last_error(H)->Text;
    page_watch(H,Text,Watch,Data);
    window_hwnd(H)->HWND;
    window_show(H);
    window_dpi_scale(H)->f32;
    widget_get_rect(H)->Rect;
    foldarc_child_rect(H,Text)->Rect;
    foldarc_row_hover(H,i64,i64);
    window_prepare_rt(H);
    window_destroy(H);
    window_set_title(H,Wide);
    window_relayout(H);
    window_invalidate(H);
    window_on_key(H,Key,Data);
    window_on_close_request(H,Close,Data);
    window_on_resize(H,Resize,Data);
    window_on_drop(H,DropPath,Data);
    window_focus_widget(H,H);
    titlebar_set_title(H,Wide);
    titlebar_set_title_weight(H,i32);
    widget_set_rect(H,Rect);
    custom_on_draw(H,Draw,Data);
    draw_fill_rect(Data,Rect,Color);
    draw_text_ex(Data,Wide,Rect,Color,f32,i32,i32);
    draw_bitmap(Data,*const u8,i32,i32,i32,Rect);
    draw_polyline(Data,*const Point,i32,Color,f32,i32);
    draw_fill_quad(Data,*const Point,Color);
    widget_set_visible(H,i32);
    titlebar_set_icon_pixels(H,*const c_void,i32,i32);
    titlebar_add_caption_button(H,Wide)->H;
    titlebar_caption_button_set_svg(H,Text);
    widget_find_by_id(H,Text)->H;
    widget_set_id(H,Text);
    widget_set_tooltip(H,Wide);
    widget_on_click(H,Callback,Data);
    widget_on_focus(H,Callback,Data);
    widget_on_blur(H,Callback,Data);
    text_input_set_password(H,i32);
    text_input_select_all(H);
    text_input_get_text(H)->Wide;
    text_area_set_read_only(H,i32);
    text_area_set_text(H,Wide);
    text_area_set_selection(H,i32,i32);
    gh_img_view_begin(H,H,*const u32);
    gh_img_view_set_preview(H,H,*const c_void,u32,u32,u32);
    gh_img_view_clear(H);
    gh_img_view_fit(H);
    gh_img_view_set_rotation(H,i32);
    gh_img_view_get_rotation(H)->i32;
    gh_img_view_reset(H);
    gh_img_view_get_zoom(H)->f32;
    gh_img_view_set_zoom(H,f32);
    gh_img_view_set_zoom_around(H,f32,f32,f32);
    gh_img_view_get_zoom_step_base(H,i32)->f32;
    gh_img_view_set_dpi_scale(H,f32);
    gh_img_view_zoom_around_smooth(H,f32,f32,f32,f32);
    gh_img_view_get_pan(H,*mut f32,*mut f32);
    gh_img_view_set_pan(H,f32,f32);
    foldarc_theme_switch(H,H,i32);
    foldarc_details(H,H,Wide);
    foldarc_keyboard(H,H,u32,usize,isize,i32)->i32;
    foldarc_extension_host(usize)->i32;
    foldarc_scope(*const Wide,u32,i32);
    foldarc_share(HWND,*const Wide,u32)->i32;
    foldarc_popup(*mut c_void,i32,i32)->i32;
    foldarc_tab_attach(H,i32)->i32;
    foldarc_tab_preview(H,isize,usize,*const Rect,*const Rect);
    foldarc_tab_remember(H,usize,*const Rect);
    foldarc_tab_offer(H,isize,Wide)->u32;
    foldarc_tab_child(H,u32);
    foldarc_tab_take(H,H,u32,*mut u16,u32)->i32;
    foldarc_tab_reply(H,H,u32)->i32;
    foldarc_tab_confirm(H,H,u32)->i32;
    debug_scroll_set(H,f32)->i32;
    debug_slider_set(H,H,f32)->i32;
    debug_screenshot(H,Wide)->i32;
    debug_screenshot_menu(H,Wide)->i32;
    debug_menu_click_id(H,i32)->i32;
    debug_menu_item_count(H)->i32;
    debug_set_menu_autoclose(i32);
    debug_pump()->i32;
    debug_click(H,H)->i32;
    debug_double_click(H,H)->i32;
    debug_double_click_at(H,f32,f32)->i32;
    debug_click_at(H,f32,f32)->i32;
    debug_widget_is_visible(H)->i32;
}

pub fn wide(s: &str) -> Vec<u16> {
    s.encode_utf16().chain([0]).collect()
}

/// SAFETY: input must be null or point to a valid nul-terminated UTF-16 string.
pub unsafe fn read_wide<'a>(s: Wide) -> &'a [u16] {
    if s.is_null() {
        return &[];
    }
    let mut n = 0;
    unsafe {
        while *s.add(n) != 0 {
            n += 1;
        }
        std::slice::from_raw_parts(s, n)
    }
}

pub struct Ui {
    pub api: Api,
    pub page: H,
    pub win: H,
    root: H,
    pub hwnd: HWND,
}

impl Ui {
    pub fn create(source: &str, dark: bool) -> Result<Self> {
        let document = CString::new(source)?;
        let api = Api::load()?;
        if unsafe { (api.init_with_theme)(i32::from(!dark)) } != 0 {
            return Err("无法初始化 Core UI".into());
        }
        let mut ui = Self {
            api,
            page: 0,
            win: 0,
            root: 0,
            hwnd: std::ptr::null_mut(),
        };
        const LOGO: &[u8] = include_bytes!("../../../../src/ui/assets/foldarc.png");
        unsafe {
            (ui.api.asset_register_blob)(c"foldarc.png".as_ptr(), LOGO.as_ptr().cast(), LOGO.len());
            ui.page = (ui.api.page_load_string)(document.as_ptr());
            if ui.page == 0 {
                return Err("Core UI 无法打开页面".into());
            }
            ui.check()?;
            ui.set(c"night", &dark)?;
            ui.root = (ui.api.page_root)(ui.page);
            ui.win = (ui.api.page_prepare_window)(ui.page, null());
            ui.hwnd = (ui.api.window_hwnd)(ui.win);
            if ui.root == 0 || ui.win == 0 || ui.hwnd.is_null() {
                return Err("无法创建叠卷窗口".into());
            }
            ui.check()?;
        }
        Ok(ui)
    }
    pub fn check(&self) -> Result<()> {
        let err = unsafe { (self.api.page_last_error)(self.page) };
        if !err.is_null() {
            let msg = unsafe { CStr::from_ptr(err) }.to_string_lossy();
            if !msg.is_empty() {
                return Err(msg.into_owned().into());
            }
        }
        Ok(())
    }
    pub fn set(&self, name: &CStr, value: &impl serde::Serialize) -> Result<()> {
        let data = CString::new(serde_json::to_vec(value)?)?;
        if unsafe { (self.api.page_set_json)(self.page, name.as_ptr(), data.as_ptr()) } != 0 {
            self.check()?;
            return Err(format!("无法更新 {}", name.to_string_lossy()).into());
        }
        Ok(())
    }
    pub fn find(&self, id: &CStr) -> H {
        unsafe { (self.api.widget_find_by_id)(self.root, id.as_ptr()) }
    }
    pub fn focus(&self, id: &CStr) {
        let widget = self.find(id);
        unsafe {
            (self.api.window_focus_widget)(self.win, widget);
            (self.api.text_input_select_all)(widget);
        }
    }
    pub fn input(&self, id: &CStr) -> String {
        unsafe {
            String::from_utf16_lossy(read_wide((self.api.text_input_get_text)(self.find(id))))
        }
    }
    pub fn title(&self, title: &str, tabs: bool) {
        let title = wide(title);
        unsafe {
            (self.api.widget_set_visible)(self.find(c"tabViewport"), i32::from(tabs));
            (self.api.window_set_title)(self.win, title.as_ptr());
            (self.api.titlebar_set_title)(
                self.find(c"caption"),
                if tabs {
                    [0u16].as_ptr()
                } else {
                    title.as_ptr()
                },
            );
        }
    }
    pub fn paint(&self) {
        unsafe {
            (self.api.window_relayout)(self.win);
            (self.api.window_invalidate)(self.win);
        }
    }
}

impl Drop for Ui {
    fn drop(&mut self) {
        unsafe {
            if self.win != 0 {
                (self.api.foldarc_tab_attach)(self.hwnd as u64, 0);
                (self.api.window_destroy)(self.win);
            }
            if self.page != 0 {
                (self.api.page_destroy)(self.page);
            }
            (self.api.asset_reset)();
            (self.api.shutdown)();
        }
    }
}
