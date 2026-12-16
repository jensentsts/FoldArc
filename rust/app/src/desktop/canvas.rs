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
    pub(super) fn canvas_wheel(&self, msg: &MSG) -> Result<bool> {
        if self.challenge.is_some() || self.editing || self.busy {
            return Ok(false);
        }
        let demo = self.settings && self.section == 4 && self.demo.is_some();
        let w = if demo {
            self.ui.find(c"demoCanvas")
        } else if !self.settings && self.peek && self.has_image {
            self.ui.find(c"picture")
        } else {
            return Ok(false);
        };
        let (x, y) = self.local_xy(msg.pt.x, msg.pt.y);
        let a = &self.ui.api;
        let r = unsafe { (a.widget_get_rect)(w) };
        if x < r.l || x >= r.r || y < r.t || y >= r.b {
            return Ok(false);
        }
        let steps = ((msg.wParam >> 16) as i16 as f32 / 120.).clamp(-8., 8.);
        let zoom = (self.cfg["WheelZoom"] == true) ^ (msg.wParam & 8 != 0);
        unsafe {
            if zoom {
                if !demo && self.cfg["WheelZoom"] == true {
                    return Ok(false);
                }
                let scale = (a.gh_img_view_get_zoom)(w) * 1.2_f32.powf(steps);
                (a.gh_img_view_set_zoom_around)(w, scale, x - r.l, y - r.t);
            } else {
                let (mut px, mut py) = (0., 0.);
                (a.gh_img_view_get_pan)(w, &mut px, &mut py);
                if msg.wParam & 4 != 0 {
                    px += steps * 48.;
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
