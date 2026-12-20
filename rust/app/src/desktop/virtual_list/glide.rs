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
    cache: RowCache,
    utf16: Vec<u16>,
    sample: Option<Duration>,
    paint: Option<Paint>,
    grid: Value,
    lead: usize,
    parent: &'static str,
    dark: bool,
    drawn: std::ops::Range<usize>,
    selected: Option<usize>,
}
// Keep only the visible interval, reusing rows and formatted timestamps.
#[derive(Default)]
struct RowCache {
    start: usize,
    rows: std::collections::VecDeque<Value>,
}
impl RowCache {
    fn update<I: DoubleEndedIterator<Item = Value>>(
        &mut self,
        start: usize,
        limit: usize,
        mut fetch: impl FnMut(usize, usize) -> I,
    ) {
        let end = start + limit;
        let old_end = self.start + self.rows.len();
        if start >= old_end || end <= self.start {
            self.rows.clear();
            self.start = start;
        }
        if start > self.start {
            self.rows.drain(..start - self.start);
        } else if start < self.start {
            for row in fetch(start, self.start - start).rev() {
                self.rows.push_front(row);
            }
        }
        self.start = start;
        self.rows.truncate(limit);
        if self.rows.len() < limit {
            self.rows
                .extend(fetch(start + self.rows.len(), limit - self.rows.len()));
        }
    }
    fn fetch(
        source: &GlideSource,
        start: usize,
        len: usize,
    ) -> impl DoubleEndedIterator<Item = Value> {
        source.rows(start, len).into_iter().map(|mut row| {
            if let Some(sec) = row["mtime"].as_u64() {
                row["modified"] = Value::String(layout::modified(sec));
            }
            row
        })
    }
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
        let timer = scene.sample.map(|_| Instant::now());
        p.render(&mut scene, widget, ctx, r);
        if let (Some(timer), Some(sample)) = (timer, scene.sample.as_mut()) {
            *sample += timer.elapsed();
        }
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
        s.cache
            .update(start, limit, |i, n| RowCache::fetch(source, i, n));
        let rows = &s.cache.rows;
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
        let mut text = |name: &str, b: Rect, c, align| {
            if !name.is_empty() && b.r > b.l {
                s.utf16.clear();
                s.utf16.extend(name.encode_utf16().chain([0]));
                unsafe { (self.text)(ctx, s.utf16.as_ptr(), b, color(c), font, align, 0) }
            }
        };
        let parent = (first == 0 && s.lead == 1)
            .then(|| serde_json::json!({"name":s.parent,"iconName":"dir"}));
        let back = parent.as_ref();
        for (i, row) in back.into_iter().chain(rows.iter()).enumerate() {
            let slot = first + i;
            let x = r.l + (slot % self.cols) as f32 * width;
            let y = r.t + (base.t - gap.t) + (slot / self.cols) as f32 * self.h;
            let h = self.h;
            if row["selected"] == true {
                s.selected = slot.checked_sub(s.lead);
                let p = if tile { pad } else { 0. };
                fill(rect(x + p, y + pad, x + width - p, y + h - pad), selected);
                let check_height = if tile { h.min(29.) } else { h };
                text("✓", rect(x + 14., y, x + 32., y + check_height), main, 2);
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
                    let v = row[key].as_str().unwrap_or_default();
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
    pub(in crate::desktop) fn set_source(&mut self, source: Option<GlideSource>) {
        self.sync_worker.set(false);
        self.motion = Motion::default();
        let mut scene = self.glide.0.borrow_mut();
        scene.cache.rows.clear();
        scene.source = source;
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
        let (x, y) = self.pointer_xy(msg);
        self.mount_at(x, y)
    }
    fn mount_at(&mut self, x: f32, y: f32) -> Result<()> {
        if self.settings
            || self.finder.pane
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
    pub(super) fn verify_continuous_scroll(&mut self, out: &Path) -> Result<()> {
        let old = self.scroll_top();
        let (cols, h) = self.virtual_geometry();
        let lead = usize::from(self.is("canUp"));
        let file = wide(
            &out.join(format!("scroll-{}.png", self.mode))
                .to_string_lossy(),
        );
        let mut paint = Vec::new();
        let mut capture = Vec::new();
        // Hold back worker replies while sampling successive frames. Include
        // sub-row advances, overlap in both directions and a cold start.
        for n in (0..12).chain((1..=12).rev()) {
            let line = 2000 / cols + n / 2;
            let y = line as f32 * h + if n % 2 == 0 { 0. } else { (h / 2.).floor() };
            let pos = line * cols - lead;
            self.scroll_to(y);
            let scene = &self.viewport.glide.0;
            scene.borrow_mut().sample = Some(Duration::ZERO);
            scene.borrow_mut().drawn = 0..0;
            let now = Instant::now();
            let status = unsafe { (self.ui.api.debug_screenshot)(self.ui.win, file.as_ptr()) };
            capture.push(now.elapsed().as_micros());
            let mut scene = scene.borrow_mut();
            paint.push(scene.sample.take().unwrap_or_default().as_micros());
            if status != 0 || !scene.drawn.contains(&pos) || (self.scroll_top() - y).abs() > 1. {
                return Err(format!(
                    "scroll mode={} y={y} actual={} expected={pos} drawn={:?}",
                    self.mode,
                    self.scroll_top(),
                    scene.drawn
                )
                .into());
            }
            let row = scene
                .cache
                .rows
                .get(pos - scene.cache.start)
                .ok_or("visible row missing from cache")?;
            if row["name"] != format!("item{pos:05}.txt") {
                return Err(format!("stale row at {pos}").into());
            }
        }
        self.scroll_to(old);
        let stats = |mut v: Vec<u128>| {
            v.sort_unstable();
            serde_json::json!({"p50":v[v.len().div_ceil(2)-1],"p95":v[(95*v.len()).div_ceil(100)-1],"max":v.last()})
        };
        let report = serde_json::json!({"mode":self.mode,"frames":paint.len(),
            "offline_gap_draw_us":stats(paint),"offline_screenshot_including_png_us":stats(capture)});
        std::fs::write(
            out.join(format!("scroll-{}.json", self.mode)),
            report.to_string(),
        )?;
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

#[test]
fn overlapping_scroll_fetches_only_new_rows() {
    let mut cache = RowCache::default();
    for (start, len, expected) in [
        (100, 20, 20),
        (100, 20, 0),
        (101, 20, 1),
        (97, 26, 6),
        (99, 20, 0),
        (998, 20, 2),
        (997, 3, 1),
        (0, 8, 8),
    ] {
        let mut fetched = 0;
        cache.update(start, len, |i, n| {
            let range = i..(i + n).min(1000);
            fetched += range.len();
            range.map(Value::from)
        });
        assert_eq!(fetched, expected);
        assert!(
            cache
                .rows
                .iter()
                .cloned()
                .eq((start..(start + len).min(1000)).map(Value::from))
        );
    }
}
