//! Scroll spacers double as canvases. Core UI clips and translates them
//! with the actual rows, including compositor turns between worker replies.
use super::*;
use api::{Color, Rect};
use foldarc::session::GlideSource;
use std::{
    cell::RefCell,
    collections::HashMap,
    ffi::c_void,
    rc::{Rc, Weak},
};
type Context = *mut c_void;

#[derive(Default)]
pub(super) struct Glide(Rc<RefCell<Scene>>);
#[derive(Default)]
struct Scene {
    source: Option<GlideSource>,
    paint: Option<Paint>,
    grid: Value,
    lead: usize,
    parent: &'static str,
    dark: bool,
    drawn: std::ops::Range<usize>,
    selected: Option<usize>,
}
#[derive(Clone, Copy)]
struct Paint {
    area: unsafe extern "C" fn(H) -> Rect,
    fill: unsafe extern "C" fn(Context, Rect, Color),
    text: unsafe extern "C" fn(Context, *const u16, Rect, Color, f32, i32, i32),
    files: H,
    steady: H,
    cols: usize,
    h: f32,
}

thread_local! {
    static LAYERS:RefCell<HashMap<H,Weak<RefCell<Scene>>>>=RefCell::default();
}
extern "C" fn draw(widget: H, ctx: Context, r: Rect, _: Context) {
    let Some(scene) = LAYERS.with(|m| m.borrow().get(&widget).and_then(Weak::upgrade)) else {
        return;
    };
    let Ok(mut scene) = scene.try_borrow_mut() else {
        return;
    };
    if let Some(p) = scene.paint {
        p.render(&mut scene, widget, ctx, r);
    }
}

fn color(n: u32) -> Color {
    let c = |shift: u32| ((n >> shift) & 255) as f32 / 255.;
    Color {
        r: c(16),
        g: c(8),
        b: c(0),
        a: 1.,
    }
}
fn rect(l: f32, t: f32, r: f32, b: f32) -> Rect {
    Rect { l, t, r, b }
}

impl Paint {
    fn render(self, s: &mut Scene, widget: H, ctx: Context, r: Rect) {
        let Some(source) = s.source.as_ref() else {
            return;
        };
        // Widget rects are in window coordinates. The draw rect may be
        // relative to a cached render target, so keep those spaces separate.
        let (clip, gap, base) = unsafe {
            (
                (self.area)(self.files),
                (self.area)(widget),
                (self.area)(self.steady),
            )
        };
        let top = gap.t.max(clip.t);
        let bottom = gap.b.min(clip.b);
        if bottom <= top {
            return;
        }
        let first = ((top - base.t) / self.h).floor() as usize * self.cols;
        let end = ((bottom - base.t) / self.h).ceil() as usize * self.cols;
        let start = first.saturating_sub(s.lead);
        let limit = end.saturating_sub(s.lead + start).min(1024);
        let rows = source.rows(start, limit);
        s.drawn = start..start + rows.len();
        let (main, sub, selected) = if s.dark {
            (0xf5f5f5, 0xd0d0d0, 0x414141)
        } else {
            (0x202020, 0x515151, 0xdfebff)
        };
        let num = |k: &str| s.grid[k].as_f64().unwrap_or_default() as f32;
        let tile = num("Mode") >= 2.;
        let width = if tile { num("Tile") } else { r.r - r.l };
        let pad = num("Gap") / 2.;
        let font = match num("Zoom") as i32 {
            156.. => 21.,
            121.. => 16.,
            ..90 => 11.,
            _ => 13.,
        };
        let fill = |b, c| unsafe { (self.fill)(ctx, b, color(c)) };
        let text = |name: &str, b: Rect, c, align| {
            if !name.is_empty() && b.r > b.l {
                unsafe { (self.text)(ctx, wide(name).as_ptr(), b, color(c), font, align, 0) }
            }
        };
        let parent = serde_json::json!({"name":s.parent,"iconName":"dir"});
        let back = (first == 0 && s.lead == 1).then_some(&parent);
        for (i, row) in back.into_iter().chain(rows.iter()).enumerate() {
            let slot = first + i;
            let x = r.l + (slot % self.cols) as f32 * width;
            let y = r.t + (base.t - gap.t) + (slot / self.cols) as f32 * self.h;
            let h = self.h;
            if row["selected"] == true {
                s.selected = slot.checked_sub(s.lead);
                let p = if tile { pad } else { 0. };
                fill(rect(x + p, y + pad, x + width - p, y + h - pad), selected);
                text("✓", rect(x + 14., y, x + 32., y + h.min(29.)), main, 2);
            }
            let size = if tile { num("IconSize") } else { 17. };
            let left = x + if tile { (width - size) / 2. } else { 43. };
            let t = y + if tile {
                (h - size - 24.) / 2.
            } else {
                (h - size) / 2.
            };
            let icon = |a: f32, b: f32, c: f32, d: f32, ink| {
                fill(
                    rect(left + a * size, t + b * size, left + c * size, t + d * size),
                    ink,
                )
            };
            let kind = row["iconName"].as_str().unwrap_or_default();
            if kind == "dir" {
                icon(0., 0., 0.45, 0.4, 0xe89b22);
                icon(0., 0.19, 1., 0.92, 0xffc14a);
            } else {
                icon(
                    0.1,
                    0.,
                    0.9,
                    1.,
                    match kind {
                        "image" | "play" => 0x9374d5,
                        "sheet" => 0x31a279,
                        "slide" => 0xdd7540,
                        "archive" => 0x3366be,
                        _ => 0x6095d9,
                    },
                );
                icon(0.24, 0.35, 0.76, 0.45, 0xffffff);
                icon(0.24, 0.56, 0.61, 0.66, 0xffffff);
            }
            if tile {
                text(
                    row["name"].as_str().unwrap_or_default(),
                    rect(x + 6., t + size + 5., x + width - 6., t + size + 27.),
                    main,
                    2,
                );
            } else {
                let mut l = x + 67.;
                for col in s.grid["Slots"].as_array().into_iter().flatten() {
                    let w = col["Width"].as_f64().unwrap_or_default() as f32;
                    if w <= 0. {
                        continue;
                    }
                    let key = col["Key"].as_str().unwrap_or_default();
                    let date;
                    let v = if key == "modified" {
                        date = row["mtime"]
                            .as_u64()
                            .map(layout::modified)
                            .unwrap_or_default();
                        &date
                    } else {
                        row[key].as_str().unwrap_or_default()
                    };
                    text(
                        v,
                        rect(l, y, l + w - 8., y + h),
                        if key == "name" { main } else { sub },
                        0,
                    );
                    l += w;
                }
            }
        }
    }
}

impl Viewport {
    pub(in crate::desktop) fn set_source(&self, source: Option<GlideSource>) {
        self.sync_worker.set(false);
        self.glide.0.borrow_mut().source = source;
    }
}

impl Window {
    pub(in crate::desktop) fn configure_glide(&self, grid: &Value) {
        let scene = &self.viewport.glide.0;
        let mut s = scene.borrow_mut();
        let api = &self.ui.api;
        if s.paint.is_none() {
            for id in [c"topGap", c"endGap"] {
                let w = self.ui.find(id);
                LAYERS.with(|map| {
                    map.borrow_mut().insert(w, Rc::downgrade(scene));
                });
                unsafe {
                    (api.custom_on_draw)(w, draw, null_mut());
                }
            }
        }
        let (cols, h) = self.virtual_geometry();
        s.paint = Some(Paint {
            area: api.widget_get_rect,
            fill: api.draw_fill_rect,
            text: api.draw_text_ex,
            files: self.ui.find(c"files"),
            steady: self.ui.find(c"steadyRows"),
            cols,
            h,
        });
        s.grid = grid.clone();
        s.dark = self.dark;
        s.lead = usize::from(self.is("canUp"));
        s.parent = if !self.is("archiveRoot") {
            "返回上一级目录"
        } else if self.index("Depth") > 0 {
            "返回外层压缩包"
        } else {
            "返回所在文件夹"
        };
    }

    fn desired_slice(&self) -> (usize, usize) {
        let clip = self.bounds(c"files");
        let (cols, h) = self.virtual_geometry();
        slice(
            (self.scroll_top() / h).floor() as usize,
            ((clip.b - clip.t) / h).ceil() as usize + 1,
            cols,
            usize::from(self.is("canUp")),
            self.index("count"),
        )
    }
    pub(super) fn current_slice(&self, view: &Value) -> bool {
        self.desired_slice()
            == (
                view["start"].as_u64().unwrap_or_default() as usize,
                view["rows"].as_array().map_or(0, Vec::len),
            )
    }
    pub(in crate::desktop) fn mount_glide_click(&mut self, msg: &MSG) -> Result<()> {
        let (x, y) = self.local_xy(msg.pt.x, msg.pt.y);
        self.mount_at(x, y)
    }
    fn mount_at(&mut self, x: f32, y: f32) -> Result<()> {
        if self.settings
            || self.expanded
            || self.modal_open()
            || !self.panel.is_empty()
            || !self.bounds(c"files").inside(x, y)
        {
            return Ok(());
        }
        let gap = [c"topGap", c"endGap"].iter().any(|id| {
            let w = self.ui.find(id);
            unsafe {
                (self.ui.api.debug_widget_is_visible)(w) != 0
                    && (self.ui.api.widget_get_rect)(w).inside(x, y)
            }
        });
        if !gap {
            return Ok(());
        }
        let (id, limit) = self.desired_slice();
        let rows = {
            let scene = self.viewport.glide.0.borrow();
            let Some(source) = &scene.source else {
                return Ok(());
            };
            source.rows(id, limit)
        };
        let mut v = serde_json::json!({"start":id,"rows":rows,"page":id/foldarc::session::PAGE});
        layout::decorate(&mut v);
        self.bind_slice(v)?;
        self.viewport.sync_worker.set(true);
        Ok(())
    }
    pub(super) fn verify_glide(&mut self, out: &Path, pos: usize) -> Result<()> {
        self.viewport.glide.0.borrow_mut().drawn = 0..0;
        self.viewport.glide.0.borrow_mut().selected = None;
        let path = out.join(format!("glide-{}-{pos}.png", self.mode));
        let file = wide(&path.to_string_lossy());
        if unsafe { (self.ui.api.debug_screenshot)(self.ui.win, file.as_ptr()) } != 0 {
            return Err("glide screenshot failed".into());
        }
        let drawn = self.viewport.glide.0.borrow().drawn.clone();
        if !drawn.contains(&pos) {
            return Err(format!(
                "未绘制临时行 {} {pos} {drawn:?} {:?} {:?}",
                self.mode,
                self.bounds(c"topGap"),
                self.bounds(c"endGap")
            )
            .into());
        }
        if pos == 7701 && self.viewport.glide.0.borrow().selected != Some(pos) {
            return Err(format!("临时绘制选中行丢失 mode={}", self.mode).into());
        }
        if pos == 10016 {
            let clip = self.bounds(c"files");
            let (cols, h) = self.virtual_geometry();
            let slot = pos + usize::from(self.is("canUp"));
            let x = clip.l
                + if self.mode >= 2 {
                    (slot % cols) as f32 * self.tile_width() + 32.
                } else {
                    80.
                };
            let y = self.bounds(c"steadyRows").t + (slot / cols) as f32 * h + h / 2.;
            self.mount_at(x, y)?;
            if !self
                .hit("rows", x, y, false)
                .is_some_and(|row| row["name"] == "item10016.txt")
            {
                return Err(format!("临时行点击命中错误 mode={} x={x} y={y}", self.mode).into());
            }
        }
        Ok(())
    }
}
