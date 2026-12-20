//! Separate demonstration and document canvases. The demo is discarded
//! when hidden, and never changes the zoom or position of a user's image.
use super::*;

impl Window {
    pub(super) fn demo_sync(&mut self) -> Result<()> {
        let ui = &self.ui;
        let w = ui.find(c"demoCanvas");
        if !self.settings || self.section != 4 {
            if self.demo.take().is_some() {
                unsafe {
                    (ui.api.gh_img_view_clear)(w);
                }
            }
            return Ok(());
        }
        if self.demo.is_some() {
            return Ok(());
        }
        let scene = resvg::usvg::Tree::from_data(
            include_bytes!("../../../../src/ui/assets/alpine.svg"),
            &resvg::usvg::Options::default(),
        )?;
        let (width, height) = (1200, 760);
        let mut pixels = resvg::tiny_skia::Pixmap::new(width, height).ok_or("无法创建预览画布")?;
        resvg::render(
            &scene,
            resvg::tiny_skia::Transform::identity(),
            &mut pixels.as_mut(),
        );
        for pixel in pixels.data_mut().as_chunks_mut::<4>().0 {
            pixel.swap(0, 2);
        }
        ui.paint();
        unsafe {
            (ui.api.gh_img_view_set_wheel_zoom_enabled)(w, 0);
            (ui.api.gh_img_view_set_checkerboard)(w, 0);
            (ui.api.gh_img_view_begin)(w, ui.win, [width, height, 256, 1, 0, 0, 0, 0].as_ptr());
            (ui.api.gh_img_view_set_preview)(
                w,
                ui.win,
                pixels.data().as_ptr().cast(),
                width,
                height,
                width * 4,
            );
        }
        self.demo = Some((width, height));
        self.demo_control("demoReset")
    }
    fn zoom_label(&self, w: H) -> Result<()> {
        let scale = unsafe { (self.ui.api.gh_img_view_get_zoom)(w) };
        self.ui.set(c"demoZoom", &format!("{:.0}%", scale * 100.0))
    }
    pub(super) fn demo_control(&self, op: &str) -> Result<()> {
        let Some((width, height)) = self.demo else {
            return Ok(());
        };
        let ui = &self.ui;
        let w = ui.find(c"demoCanvas");
        unsafe {
            let a = &ui.api;
            match op {
                "demoFit" => (a.gh_img_view_fit)(w),
                "demoActual" => (a.gh_img_view_reset)(w),
                "demoReset" => {
                    let r = (a.widget_get_rect)(w);
                    let scale =
                        ((r.r - r.l) / width as f32).max((r.b - r.t) * 1.12 / height as f32);
                    (a.gh_img_view_set_zoom)(w, scale);
                    (a.gh_img_view_set_pan)(w, 0., 0.);
                }
                "demoSmaller" | "demoLarger" => {
                    let factor = if op == "demoSmaller" { 0.8 } else { 1.25 };
                    (a.gh_img_view_set_zoom)(w, (a.gh_img_view_get_zoom)(w) * factor);
                }
                _ => return Ok(()),
            }
            (a.window_invalidate)(ui.win);
        }
        self.zoom_label(w)
    }
    // Ctrl+wheel changes the list scale without moving the item under the
    // cursor to a different screen row. When tiles reflow, follow its new row.
    fn list_zoom(&mut self, x: f32, y: f32, delta: f32) -> Result<bool> {
        let clip = self.bounds(c"files");
        if self.settings
            || self.expanded
            || self.is("home")
            || self.is("locationGrid")
            || self.is("desk")
            || self.pointer.dragging()
            || !clip.inside(x, y)
            || delta == 0.
        {
            return Ok(false);
        }
        let current = self.cfg["Zoom"].as_i64().unwrap_or(100);
        let next = (current + (10. * delta).round() as i64).clamp(70, 200);
        if current == next {
            return Ok(true);
        }
        let (cols, h) = self.virtual_geometry();
        let dy = y - clip.t;
        let position = (self.scroll_top() + dy) / h;
        let col = (((x - clip.l - 6.) / self.tile_width()).max(0.) as usize).min(cols - 1);
        let slot = position.floor() as usize * cols + col;
        self.cfg["Zoom"] = serde_json::json!(next);
        self.layout()?;
        self.ui.paint();
        let (new_cols, new_h) = self.virtual_geometry();
        let dest = ((slot / new_cols) as f32 + position.fract()) * new_h - dy;
        self.viewport.zoom_to(dest);
        self.scroll_to(dest);
        self.defer_zoom_save();
        Ok(true)
    }
    pub(super) fn verify_list_zoom(&mut self, out: &std::path::Path) -> Result<()> {
        let r = self.bounds(c"files");
        let (x, y) = (r.l + 76., r.t + (r.b - r.t) * 0.66);
        let old = (self.scroll_top() + y - r.t) / self.virtual_geometry().1;
        for step in [1., -1.] {
            if !self.list_zoom(x, y, step)? {
                return Err("列表缩放未响应".into());
            }
            self.wait_ready()?;
            let new = (self.scroll_top() + y - r.t) / self.virtual_geometry().1;
            if (new - old).abs() > 0.05 {
                return Err(format!("列表缩放锚点漂移 {old} -> {new}").into());
            }
            if step > 0. {
                self.shot(out, "list-zoom")?;
            }
        }
        Ok(())
    }
    // Refit only canvases that still follow the pane. A zoom chosen by
    // the user must survive a resize. A document follows its available width.
    pub(super) fn fit_after_layout(&self) {
        if !self.has_image || !self.follow_size || self.settings || !(self.peek || self.expanded) {
            return;
        }
        let a = &self.ui.api;
        let w = self.ui.find(c"picture");
        unsafe {
            (a.window_relayout)(self.ui.win);
            if let Some(doc) = &self.pdf {
                let r = (a.widget_get_rect)(w);
                let width = r.r - r.l;
                if width <= 1. || doc.width == 0 {
                    return;
                }
                let z = (a.gh_img_view_get_zoom)(w);
                let mut x = 0.;
                let mut y = 0.;
                (a.gh_img_view_get_pan)(w, &mut x, &mut y);
                let height = r.b - r.t;
                let previous = doc.top_offset(z, self.page_height.replace(height));
                let relative = if previous > 0. {
                    (y / previous).clamp(-1., 1.)
                } else {
                    1.
                };
                (a.gh_img_view_set_zoom)(w, width / doc.width as f32);
                let limit = doc.top_offset((a.gh_img_view_get_zoom)(w), height);
                (a.gh_img_view_set_pan)(w, 0., if limit <= 0. { limit } else { relative * limit });
            } else {
                (a.gh_img_view_fit)(w);
            }
            (a.window_invalidate)(self.ui.win);
        }
    }
    pub(super) fn canvas_wheel(&mut self, msg: &MSG) -> Result<bool> {
        if self.reading.is_some() {
            return Ok(false);
        }
        if self.challenge.is_some() || self.editing || self.busy {
            return Ok(false);
        }
        let (x, y) = self.pointer_xy(msg);
        let steps = ((msg.wParam >> 16) as i16 as f32 / 120.).clamp(-8., 8.);
        if msg.wParam & 8 != 0 && self.list_zoom(x, y, steps)? {
            return Ok(true);
        }
        let demo = self.settings && self.section == 4 && self.demo.is_some();
        let w = if demo {
            self.ui.find(c"demoCanvas")
        } else if !self.settings && (self.peek || self.expanded) && self.has_image {
            self.ui.find(c"picture")
        } else {
            return Ok(false);
        };
        let a = &self.ui.api;
        let r = unsafe { (a.widget_get_rect)(w) };
        if x < r.l || x >= r.r || y < r.t || y >= r.b {
            return Ok(false);
        }
        let zoom = (self.cfg["WheelZoom"] == true) ^ (msg.wParam & 8 != 0);
        unsafe {
            if zoom {
                if !demo {
                    self.follow_size = false;
                }
                // Core UI ScreenToImage subtracts the widget center itself.
                // The anchor is in client DIPs, including the canvas offset.
                (a.gh_img_view_set_dpi_scale)(w, (a.window_dpi_scale)(self.ui.win));
                let base = (a.gh_img_view_get_zoom_step_base)(w, i32::from(steps > 0.));
                let scale = base * 1.14_f32.powf(steps);
                if !demo && self.cfg["Smooth"] == true {
                    (a.gh_img_view_zoom_around_smooth)(w, scale, x, y, 90.);
                } else {
                    (a.gh_img_view_set_zoom_around)(w, scale, x, y);
                }
            } else {
                let (mut px, mut py) = (0., 0.);
                (a.gh_img_view_get_pan)(w, &mut px, &mut py);
                if msg.wParam & 4 != 0 {
                    px += steps * 48.;
                } else if !demo && let Some(pdf) = &self.pdf {
                    let top = pdf.top_offset((a.gh_img_view_get_zoom)(w), r.b - r.t);
                    let limit = top.max(0.);
                    if let Some(page) =
                        pdf.wheel_target(if limit == 0. { 0. } else { py }, limit, steps)
                    {
                        let mut cmd = Command::new("previewPage");
                        cmd.id = page as usize;
                        self.turn_pdf(&cmd)?;
                        return Ok(true);
                    }
                    if limit == 0. {
                        return Ok(true);
                    }
                    py = (py + steps * 64.).clamp(-limit, limit);
                } else {
                    py += steps * 48.;
                }
                (a.gh_img_view_set_pan)(w, px, py);
            }
            (a.window_invalidate)(self.ui.win);
        }
        if demo {
            self.zoom_label(w)?;
        }
        Ok(true)
    }
}

impl Window {
    pub(super) fn verify_mouse_zoom(&mut self, out: &std::path::Path) -> Result<()> {
        use windows_sys::Win32::{Foundation::POINT, Graphics::Gdi::ClientToScreen};
        let canvas = self.ui.find(c"demoCanvas");
        let r = self.bounds(c"demoCanvas");
        let scale = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
        let old = self.cfg["WheelZoom"].clone();
        for reverse in [false, true] {
            self.cfg["WheelZoom"] = serde_json::json!(reverse);
            unsafe {
                (self.ui.api.gh_img_view_set_zoom)(canvas, 2.);
                (self.ui.api.gh_img_view_set_pan)(canvas, 22., -31.);
            }
            let mut pt = POINT {
                x: ((r.l * 0.27 + r.r * 0.73) * scale).round() as i32,
                y: ((r.t * 0.72 + r.b * 0.28) * scale).round() as i32,
            };
            if unsafe { ClientToScreen(self.ui.hwnd, &mut pt) } == 0 {
                return Err(std::io::Error::last_os_error().into());
            }
            let (x, y) = self.local_xy(pt.x, pt.y);
            let anchor = |app: &Self| unsafe {
                let (mut u, mut v) = (0., 0.);
                (app.ui.api.gh_img_view_get_pan)(canvas, &mut u, &mut v);
                let z = (app.ui.api.gh_img_view_get_zoom)(canvas);
                (
                    (x - (r.l + r.r) * 0.5 - u) / z,
                    (y - (r.t + r.b) * 0.5 - v) / z,
                    z,
                )
            };
            let a = anchor(self);
            for delta in [120i16, -120] {
                let msg = MSG {
                    pt,
                    lParam: (pt.x as isize & 0xffff) | ((pt.y as isize & 0xffff) << 16),
                    message: WM_MOUSEWHEEL,
                    wParam: ((delta as u16 as usize) << 16) | if reverse { 0 } else { 8 },
                    ..MSG::default()
                };
                if !self.canvas_wheel(&msg)? {
                    return Err("预览滚轮未响应".into());
                }
                let b = anchor(self);
                if (b.0 - a.0).abs() > 0.02 || (b.1 - a.1).abs() > 0.02 || delta > 0 && b.2 <= a.2 {
                    return Err(format!("预览定位漂移 {a:?} -> {b:?}").into());
                }
                if !reverse && delta > 0 {
                    self.shot(out, "mouse-zoom")?;
                }
            }
        }
        self.cfg["WheelZoom"] = old;
        self.demo_control("demoReset")
    }
}
