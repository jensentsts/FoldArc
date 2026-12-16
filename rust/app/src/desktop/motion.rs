//! The artwork lives in the UIX tree; these layers only draw on its
//! hit-transparent canvases. No OS-wide hooks, no animation timer at rest.
mod about;
mod glow;
mod sketch;

use super::*;
use api::{Color, Point, Rect};
use std::{
    cell::RefCell,
    collections::HashMap,
    ffi::{CStr, c_void},
    rc::{Rc, Weak},
    time::{Duration, Instant},
};
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{GetCapture, ReleaseCapture, SetCapture};

const TICK: usize = 0xfa2a;
const RAIL: usize = 3;
const HERO: usize = 4;
const CHOICE: usize = 5;
const TARGETS: [(&CStr, &CStr, u32); 10] = [
    (c"heroDrop", c"glowDrop", 0x37a3ff),
    (c"new", c"glowNew", 0x20d5b2),
    (c"explore", c"glowBrowse", 0x6b74ff),
    (c"settingsRail", c"glowSettings", 0x47b5f2),
    (c"aboutHero", c"glowAbout", 0x20d5b2),
    (c"theme0", c"glowTheme0", 0x22c4a2),
    (c"theme1", c"glowTheme1", 0xf5ad39),
    (c"theme2", c"glowTheme2", 0x8385ff),
    (c"spacing1", c"glowSpacing1", 0x429bfa),
    (c"spacing0", c"glowSpacing0", 0x429bfa),
];

type Context = *mut c_void;
#[derive(Clone, Copy)]
struct Painter {
    bitmap: unsafe extern "C" fn(Context, *const u8, i32, i32, i32, Rect),
    line: unsafe extern "C" fn(Context, *const Point, i32, Color, f32, i32),
    quad: unsafe extern "C" fn(Context, *const Point, Color),
    rect: unsafe extern "C" fn(H) -> Rect,
}
impl Painter {
    fn area(self, widget: H) -> Rect {
        if widget == 0 {
            return Rect::default();
        }
        unsafe { (self.rect)(widget) }
    }
}

fn contains(r: Rect, x: f32, y: f32) -> bool {
    x >= r.l && x < r.r && y >= r.t && y < r.b
}

fn client_animations() -> bool {
    let mut enabled = 0i32;
    unsafe {
        SystemParametersInfoW(
            SPI_GETCLIENTAREAANIMATION,
            0,
            std::ptr::addr_of_mut!(enabled).cast(),
            0,
        ) != 0
            && enabled != 0
    }
}

#[derive(Default)]
struct Scene {
    api: Option<Painter>,
    hosts: [H; TARGETS.len()],
    layers: [H; TARGETS.len()],
    sketches: [H; 4],
    lines: H,
    logo_hit: H,
    dark: bool,
    glow: Option<glow::Glow>,
    scratch: Vec<u8>,
    roll: about::Roll,
    preview: sketch::Preview,
}

// Store weak references to page-local state rather than a pointer to a
// movable Window. A callback during shutdown or a nested paint is harmless.
thread_local! {
    static CANVASES: RefCell<HashMap<H, Weak<RefCell<Scene>>>> = RefCell::default();
}

extern "C" fn paint(widget: H, ctx: Context, bounds: Rect, _: Context) {
    let Some(scene) = CANVASES.with(|map| map.borrow().get(&widget).and_then(Weak::upgrade)) else {
        return;
    };
    let Ok(mut frame) = scene.try_borrow_mut() else {
        return;
    };
    let frame = &mut *frame;
    let Some(api) = frame.api else { return };
    if widget == frame.lines {
        if frame.roll.running {
            frame
                .roll
                .paint(api, ctx, bounds, api.area(frame.logo_hit), frame.dark);
        }
    } else if let Some(i) = frame.sketches.iter().position(|&w| w == widget) {
        frame.preview.paint(api, ctx, bounds, i, frame.dark);
    } else if let Some(g) = &frame.glow
        && frame.layers[g.index] == widget
    {
        let area = api.area(frame.hosts[g.index]);
        let hit = if g.index == HERO {
            api.area(frame.logo_hit).l
        } else {
            0.
        };
        if let Some((rect, width, height)) = g.raster(area, hit, frame.dark, &mut frame.scratch) {
            // ui_draw_bitmap copies the premultiplied pixels synchronously.
            unsafe { (api.bitmap)(ctx, frame.scratch.as_ptr(), width, height, width * 4, rect) };
        }
    }
}

#[derive(Default)]
pub(super) struct Motion {
    frame: Rc<RefCell<Scene>>,
    tabs: [H; 8],
    rail_hot: Option<usize>,
    appearance: H,
    about: H,
    logo: H,
    enabled: bool,
    ticking: bool,
    last: Option<Instant>,
}

impl Drop for Motion {
    fn drop(&mut self) {
        let _ = CANVASES.try_with(|map| {
            map.borrow_mut()
                .retain(|_, scene| scene.as_ptr() != Rc::as_ptr(&self.frame));
        });
    }
}

#[derive(PartialEq, Clone, Copy)]
enum Page {
    Home,
    Settings(usize),
    Other,
}
impl Page {
    fn accepts(self, i: usize) -> bool {
        match i {
            0..=2 => self == Self::Home,
            RAIL => matches!(self, Self::Settings(_)),
            HERO => self == Self::Settings(6),
            _ => self == Self::Settings(0),
        }
    }
}

impl Window {
    pub(super) fn install_motion(&mut self) {
        let ui = &self.ui;
        let m = &mut self.motion;
        m.enabled = client_animations();
        m.tabs = [
            c"tab0", c"tab1", c"tab2", c"tab3", c"tab4", c"tab5", c"tab6", c"tab7",
        ]
        .map(|id| ui.find(id));
        m.about = ui.find(c"aboutScroll");
        m.appearance = ui.find(c"appearanceScroll");
        m.logo = ui.find(c"aboutLogo");
        let mut scene = m.frame.borrow_mut();
        scene.api = Some(Painter {
            bitmap: ui.api.draw_bitmap,
            line: ui.api.draw_polyline,
            quad: ui.api.draw_fill_quad,
            rect: ui.api.widget_get_rect,
        });
        scene.hosts = TARGETS.map(|(id, _, _)| ui.find(id));
        scene.layers = TARGETS.map(|(_, id, _)| ui.find(id));
        scene.logo_hit = ui.find(c"logoHit");
        scene.lines = ui.find(c"rollMotion");
        scene.sketches = [
            c"viewSketch0",
            c"viewSketch1",
            c"viewSketch2",
            c"viewSketch3",
        ]
        .map(|id| ui.find(id));
        scene.dark = self.dark;
        for w in scene
            .layers
            .into_iter()
            .chain(scene.sketches)
            .chain([scene.lines])
            .filter(|w| *w != 0)
        {
            CANVASES.with(|map| map.borrow_mut().insert(w, Rc::downgrade(&m.frame)));
            unsafe {
                (ui.api.custom_on_draw)(w, paint, null_mut());
            }
        }
    }

    fn motion_page(&self) -> Page {
        if self.busy || self.editing || self.dialog.is_some() || self.challenge.is_some() {
            Page::Other
        } else if self.settings {
            Page::Settings(self.section)
        } else if self.is("home") {
            Page::Home
        } else {
            Page::Other
        }
    }

    fn tab_hover(&mut self, hot: Option<usize>) -> Result<()> {
        if self.motion.rail_hot != hot {
            self.motion.rail_hot = hot;
            self.ui.set(c"hoverTab", &hot.map_or(-1, |v| v as i32))?;
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
            }
        }
        Ok(())
    }

    fn motion_at(&mut self, x: f32, y: f32) -> Result<()> {
        let page = self.motion_page();
        if page == Page::Other {
            return Ok(());
        }
        let m = &self.motion;
        let mut scene = m.frame.borrow_mut();
        let Some(api) = scene.api else { return Ok(()) };
        let inside = |widget| contains(api.area(widget), x, y);
        let rail = page.accepts(RAIL) && inside(scene.hosts[RAIL]);
        let tab = if rail {
            m.rail_hot
                .filter(|&id| inside(m.tabs[id]))
                .or_else(|| m.tabs.iter().position(|&w| inside(w)))
        } else {
            None
        };
        if m.enabled {
            let index = if rail {
                Some(RAIL)
            } else if page == Page::Settings(6) && inside(m.about) && inside(scene.hosts[HERO]) {
                Some(HERO)
            } else if page == Page::Settings(0) && inside(m.appearance) {
                scene
                    .glow
                    .as_ref()
                    .map(|g| g.index)
                    .filter(|&i| i >= CHOICE && inside(scene.hosts[i]))
                    .or_else(|| (CHOICE..TARGETS.len()).find(|&i| inside(scene.hosts[i])))
            } else if page == Page::Home {
                (0..RAIL).find(|&i| inside(scene.hosts[i]))
            } else {
                None
            };
            glow::follow(&mut scene.glow, index, x, y, Instant::now());
        }
        drop(scene);
        self.tab_hover(tab)
    }

    pub(super) fn motion_event(&mut self, msg: &MSG) -> Result<bool> {
        let hwnd = self.ui.hwnd;
        if matches!(
            msg.message,
            WM_LBUTTONDOWN | WM_LBUTTONDBLCLK | WM_RBUTTONUP
        ) {
            self.focus_pane(msg);
        }
        match msg.message {
            WM_TIMER if msg.wParam == TICK => {
                self.sync_motion()?;
                return Ok(true);
            }
            WM_MOUSELEAVE => self.motion_at(-1., -1.)?,
            navigation::SYSTEM_APPEARANCE => {
                self.motion.enabled = client_animations();
                if self.cfg["Theme"] == 0 {
                    self.theme("system")?;
                    self.sync_caption();
                    self.sync_motion()?;
                }
                return Ok(true);
            }
            WM_CANCELMODE | WM_CAPTURECHANGED | WM_KILLFOCUS => {
                if self.motion.frame.borrow().roll.down {
                    self.motion.frame.borrow_mut().roll.cancel();
                    if msg.message != WM_CAPTURECHANGED
                        && self.live
                        && unsafe { GetCapture() == hwnd }
                    {
                        unsafe {
                            ReleaseCapture();
                        }
                    }
                }
                self.motion_at(-1., -1.)?;
            }
            WM_MOUSEMOVE | WM_LBUTTONDOWN | WM_LBUTTONDBLCLK | WM_LBUTTONUP => {
                if !self.settings && !self.is("home") {
                    return Ok(false);
                }
                let dpi = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) }.max(0.5);
                let x = msg.lParam as i16 as f32 / dpi;
                let y = (msg.lParam >> 16) as i16 as f32 / dpi;
                if msg.message == WM_MOUSEMOVE {
                    self.motion_at(x, y)?;
                } else if self.motion.enabled && self.motion_page() == Page::Settings(6) {
                    let mut frame = self.motion.frame.borrow_mut();
                    let Some(api) = frame.api else {
                        return Ok(false);
                    };
                    let inside = contains(api.area(self.motion.about), x, y)
                        && contains(api.area(frame.logo_hit), x, y);
                    if msg.message == WM_LBUTTONUP {
                        if !frame.roll.down {
                            return Ok(false);
                        }
                        frame.roll.release(Instant::now(), inside);
                        if self.live && unsafe { GetCapture() == hwnd } {
                            unsafe {
                                ReleaseCapture();
                            }
                        }
                    } else if inside {
                        frame.roll.press(Instant::now());
                        if self.live {
                            unsafe {
                                SetCapture(hwnd);
                            }
                        }
                    } else {
                        frame.roll.cancel();
                        return Ok(false);
                    }
                    drop(frame);
                    self.sync_motion()?;
                    return Ok(true);
                }
            }
            _ => {}
        }
        Ok(false)
    }

    pub(super) fn sync_motion(&mut self) -> Result<()> {
        let page = self.motion_page();
        if self.motion.rail_hot.is_some() && !page.accepts(RAIL) {
            self.tab_hover(None)?;
        }
        let m = &mut self.motion;
        let mut frame = m.frame.borrow_mut();
        let view = self.panel == "view" && !self.settings && self.dialog.is_none();
        if !m.ticking
            && frame.glow.is_none()
            && !view
            && !frame.preview.open()
            && !page.accepts(HERO)
            && !frame.roll.running
            && !frame.roll.down
        {
            return Ok(());
        }
        let Some(api) = frame.api else { return Ok(()) };
        let now = Instant::now();
        let hwnd = self.ui.hwnd;
        let visible = unsafe { IsIconic(hwnd) == 0 };
        let enabled = m.enabled && visible;
        let about = enabled && page.accepts(HERO);
        let mut changed = frame.dark != self.dark;
        frame.dark = self.dark;
        let due = m
            .last
            .is_none_or(|last| now.duration_since(last) >= Duration::from_millis(14));
        let mut active = false;
        if let Some(g) = &mut frame.glow {
            if !enabled || !page.accepts(g.index) || g.done(now) {
                frame.glow = None;
                changed = true;
            } else {
                active = g.active();
                if active && due {
                    g.sample(now);
                    changed = true;
                }
            }
        }
        if !about || (frame.roll.down && self.live && unsafe { GetCapture() != hwnd }) {
            if frame.roll.down && self.live && unsafe { GetCapture() == hwnd } {
                unsafe {
                    ReleaseCapture();
                }
            }
            frame.roll.cancel();
        }
        let can_play = about && frame.roll.unlocked();
        let hit = if can_play || frame.roll.running {
            api.area(frame.logo_hit)
        } else {
            Rect::default()
        };
        let play = can_play && hit.r > hit.l && {
            let clip = api.area(m.about);
            hit.b > clip.t && hit.t < clip.b
        };
        if play && (due || !frame.roll.running) {
            let logo = frame.roll.animate(now, hit);
            unsafe { (self.ui.api.widget_set_rect)(m.logo, logo) };
            changed = true;
        } else if !play && frame.roll.running {
            frame.roll.running = false;
            unsafe { (self.ui.api.widget_set_rect)(m.logo, hit) };
            changed = true;
        }
        active |= play;
        changed |= frame.preview.advance(now, view && visible, enabled);
        active |= view && enabled;
        if changed {
            m.last = Some(now);
        }
        drop(frame);
        if active != m.ticking {
            m.ticking = active;
            unsafe {
                if active {
                    SetTimer(hwnd, TICK, 15, None);
                } else {
                    KillTimer(hwnd, TICK);
                }
            }
        }
        if changed {
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
            }
        }
        Ok(())
    }
}

impl Window {
    // The hidden renderer checks exercise the production hit targets. Coordinates
    // are delivered directly, without moving the system cursor or taking capture.
    pub(super) fn verify_motion(&mut self, out: &std::path::Path) -> Result<()> {
        let enabled = self.motion.enabled;
        self.motion.enabled = true;
        let rect = |ui: &Ui, id: &CStr| unsafe { (ui.api.widget_get_rect)(ui.find(id)) };
        let theme = self.cfg["Theme"].as_u64().unwrap_or_default() as usize;
        let tight = self.cfg["TiledTight"] == true;
        let dpi = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
        // Catch both the old vertical split and a seam through the miniature
        // window. Sample on either side of the diagonal in each colour band.
        {
            use image::GenericImageView;
            let img = image::open(out.join("settings.png"))?;
            let r = rect(&self.ui, c"systemPreview");
            for y in [7., 21., 45., 77., 97.] {
                let edge = 96. - 0.5 * y;
                for x in [edge - 5., edge + 5.] {
                    let px = ((r.l + x) * dpi).round() as u32;
                    let py = ((r.t + y) * dpi).round() as u32;
                    if !img.in_bounds(px, py) || (img.get_pixel(px, py)[0] > 140) != (x < edge) {
                        return Err(format!("跟随系统缩略图的斜分界异常 {px},{py} {r:?}").into());
                    }
                }
            }
        }
        // Probe the opaque part of each SVG through both the native mouse
        // path and Core UI's coordinate hit test, without moving the cursor.
        for (i, stem) in [
            (6, "appearance-glow"),
            (7, "appearance-dark"),
            (5, "appearance-system"),
            (8, "appearance-tight"),
            (9, "appearance-spaced"),
        ] {
            self.ui.paint();
            let card = rect(&self.ui, TARGETS[i].0);
            let (x, y) = if i < 8 {
                ((card.l + card.r) * 0.5, card.t + 64.)
            } else {
                (card.l + 48., card.t + 41.)
            };
            for px in [x - 18., x] {
                let lp = (px * dpi).round() as isize | (((y * dpi).round() as isize) << 16);
                self.motion_event(&MSG {
                    hwnd: self.ui.hwnd,
                    message: WM_MOUSEMOVE,
                    lParam: lp,
                    ..MSG::default()
                })?;
            }
            self.motion.frame.borrow_mut().scratch.clear();
            std::thread::sleep(Duration::from_millis(160));
            self.shot(out, stem)?;
            {
                let scene = self.motion.frame.borrow();
                if scene.glow.as_ref().is_none_or(|g| g.index != i)
                    || !scene.scratch.iter().any(|p| *p > 0)
                {
                    return Err(format!("{stem} 光效未绘制 {card:?}").into());
                }
            }
            if stem == "appearance-glow" {
                // A nonempty bitmap alone cannot detect a canvas hidden under the SVG.
                use image::GenericImageView;
                let pixel = |name: &str| -> Result<_> {
                    let img = image::open(out.join(format!("{name}.png")))?;
                    let px = (x * dpi).round() as u32;
                    let py = (y * dpi).round() as u32;
                    if !img.in_bounds(px, py) {
                        return Err(format!("缩略图坐标越界 {px},{py}").into());
                    }
                    Ok(img.get_pixel(px, py))
                };
                if pixel("settings")? == pixel(stem)? {
                    return Err("主题光效被缩略图遮挡".into());
                }
            }
            unsafe { (self.ui.api.debug_click_at)(self.ui.win, x, y) };
            self.wait_ready()?;
            if (i < 8 && self.cfg["Theme"] != i - CHOICE)
                || (i >= 8 && self.cfg["TiledTight"] != (i == 8))
            {
                return Err(format!("{stem} 缩略图点击无效 {card:?}").into());
            }
        }
        // Simulate a system broadcast without changing any Windows setting.
        let system = shell::system_dark();
        let event = MSG {
            hwnd: self.ui.hwnd,
            message: navigation::SYSTEM_APPEARANCE,
            ..MSG::default()
        };
        self.preference(if system { 1 } else { 2 }, "theme")?;
        self.motion_event(&event)?;
        if self.dark == system {
            return Err("指定主题被系统通知覆盖".into());
        }
        self.preference(0, "theme")?;
        self.theme(if system { "light" } else { "dark" })?;
        self.motion_event(&event)?;
        self.motion.enabled = true;
        if self.dark != system {
            return Err("跟随系统未更新".into());
        }
        self.preference(theme, "theme")?;
        self.preference(usize::from(tight), "spacing")?;
        let tab = rect(&self.ui, c"tab4");
        self.motion_at(tab.r - 34., tab.t + 20.)?;
        std::thread::sleep(Duration::from_millis(150));
        self.shot(out, "settings-rail")?;
        if self.motion.rail_hot != Some(4) {
            return Err("设置侧栏光效命中错误".into());
        }
        self.motion_at(-1., -1.)?;
        self.click(c"tab6", false)?;
        self.shot(out, "about-static")?;
        let logo = rect(&self.ui, c"logoHit");
        let x = (logo.l + logo.r) * 0.5;
        let y = (logo.t + logo.b) * 0.5;
        self.motion_at(x, y)?;
        let dpi = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
        let lp = (x * dpi).round() as isize | (((y * dpi).round() as isize) << 16);
        for i in 0..3 {
            let down = if i == 1 {
                WM_LBUTTONDBLCLK
            } else {
                WM_LBUTTONDOWN
            };
            for message in [down, WM_LBUTTONUP] {
                if !self.motion_event(&MSG {
                    hwnd: self.ui.hwnd,
                    message,
                    lParam: lp,
                    ..MSG::default()
                })? {
                    return Err(format!("关于页徽标未命中 {logo:?}").into());
                }
            }
            if self.motion.frame.borrow().roll.unlocked() != (i == 2) {
                return Err("关于页徽标三击触发错误".into());
            }
        }
        std::thread::sleep(Duration::from_millis(170));
        self.shot(out, "about-stars")?;
        self.motion_at(-1., -1.)?;
        self.click(c"tab0", false)?;
        self.motion.enabled = enabled;
        self.sync_motion()?;
        if self.motion.ticking {
            return Err("离开关于页后动画未停止".into());
        }
        Ok(())
    }
}
