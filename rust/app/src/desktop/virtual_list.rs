//! Keep the native ScrollView full height. Only the complete lines around
//! its viewport have live controls. The optional parent occupies slot zero.
use super::*;
mod glide;
use std::time::{Duration, Instant};
const GLIDE_TIMER: usize = 0xfa72;
const SETTLE: Duration = Duration::from_millis(85);

#[derive(Default)]
struct Motion {
    line: usize,
    changed: Option<Instant>,
    active: bool,
}
impl Motion {
    fn observe(&mut self, line: usize, now: Instant) {
        if self.line != line {
            self.active = self
                .changed
                .is_some_and(|last| now.duration_since(last) < SETTLE);
            self.changed = Some(now);
            self.line = line;
        }
    }
    fn moving(&self, now: Instant) -> bool {
        self.active
            && self
                .changed
                .is_some_and(|last| now.duration_since(last) < SETTLE)
    }
}
impl Viewport {
    pub(super) fn zoom_to(&self, offset: f32) {
        self.anchor.set(Some(offset.max(0.)));
    }

    pub(super) fn coasting(&self) -> bool {
        self.motion.moving(Instant::now())
    }
}

use std::{cell::Cell, path::Path};

#[derive(Default)]
pub(super) struct Viewport {
    glide: glide::Glide,
    motion: Motion,
    wake_armed: bool,
    sync_worker: Cell<bool>,
    geometry: Cell<(usize, i32)>,
    anchor: Cell<Option<f32>>,
}

fn slice(first: usize, visible: usize, cols: usize, lead: usize, total: usize) -> (usize, usize) {
    let buffer = 10usize.div_ceil(cols).max(3);
    let capacity = (visible + 2 * buffer).min(1024 / cols).max(1);
    let lines = (total + lead).div_ceil(cols);
    let row = first
        .saturating_sub(buffer)
        .min(lines.saturating_sub(capacity));
    let start = (row * cols).saturating_sub(lead);
    let end = ((row + capacity) * cols).saturating_sub(lead).min(total);
    (start, end.saturating_sub(start))
}

impl Window {
    pub(super) fn index(&self, key: &str) -> usize {
        self.view[key].as_u64().unwrap_or_default() as usize
    }
    pub(super) fn tile_width(&self) -> f32 {
        let zoom = self.cfg["Zoom"].as_i64().unwrap_or(100).clamp(70, 200);
        ((if self.mode == 3 { 158 } else { 114 }) * zoom / 100) as f32
    }
    pub(super) fn virtual_geometry(&self) -> (usize, f32) {
        let (cols, h) = self.viewport.geometry.get();
        (cols.max(1), h.max(1) as f32)
    }
    pub(super) fn scroll_top(&self) -> f32 {
        (self.bounds(c"files").t - self.bounds(c"steadyRows").t).max(0.)
    }
    pub(super) fn scroll_to(&self, y: f32) {
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"files"), y.max(0.));
        }
    }
    pub(super) fn virtual_padding(&self, cols: usize, h: i32) -> (usize, usize, usize) {
        let (old_cols, old_h) = self.viewport.geometry.replace((cols, h));
        if old_h > 0 && (old_cols, old_h) != (cols, h) && self.viewport.anchor.get().is_none() {
            let y = self.scroll_top() / old_h as f32;
            let slot = y.floor() as usize * old_cols;
            self.viewport
                .anchor
                .set(Some(((slot / cols) as f32 + y.fract()) * h as f32));
        }
        let lead = usize::from(self.is("canUp"));
        let start = self.index("start");
        let mounted = self.view["rows"].as_array().map_or(0, Vec::len);
        let top = if start == 0 { 0 } else { (start + lead) / cols };
        let lines = (mounted + if start == 0 { lead } else { 0 }).div_ceil(cols);
        let bottom = (self.index("count") + lead)
            .div_ceil(cols)
            .saturating_sub(top + lines);
        (top * h as usize, lines, bottom * h as usize)
    }
    pub(super) fn restore_viewport(&self, op: &str, reset: bool, old_y: f32) {
        let (cols, h) = self.virtual_geometry();
        let lead = usize::from(self.is("canUp"));
        let mut y = self.viewport.anchor.take().unwrap_or(old_y);
        if reset {
            y = if self.index("start") == 0 {
                0.
            } else {
                ((self.index("start") + lead) / cols) as f32 * h
            };
        }
        if matches!(op, "focusNext" | "focusPrev" | "up")
            && let Some(pos) = self.view["focus"].as_u64()
        {
            let clip = self.bounds(c"files");
            let top = ((pos as usize + lead) / cols) as f32 * h;
            y = y.max(top + h - (clip.b - clip.t)).min(top);
        }
        if op == "selectParent" {
            y = 0.;
        }
        self.scroll_to(y);
    }
    pub(super) fn mount_rows(&mut self, view: Value) -> Result<()> {
        // Coalesce thumb jumps. A late reply must never replace the
        // controls under the pointer with a now off-screen slice.
        if self.viewport.coasting() || !self.current_slice(&view) {
            self.viewport.sync_worker.set(true);
            return Ok(());
        }
        self.viewport.sync_worker.set(false);
        if self.current_slice(&self.view) {
            return Ok(());
        }
        self.bind_slice(view)
    }
    fn bind_slice(&mut self, mut view: Value) -> Result<()> {
        let y = self.scroll_top();
        for field in ["start", "rows", "page"] {
            self.view[field] = view[field].take();
        }
        self.workers.icons.decorate(&mut self.view);
        self.layout()?;
        self.ui.set(c"v", &self.view)?;
        self.ui.paint();
        self.scroll_to(y);
        Ok(())
    }
    pub(super) fn update_viewport(&mut self) -> Result<()> {
        // An idle archive has no file watcher. Wake the Windows message loop
        // for the final mount even if no more pointer events arrive.
        if self.viewport.wake_armed && !self.viewport.coasting() {
            unsafe {
                KillTimer(self.ui.hwnd, GLIDE_TIMER);
            }
            self.viewport.wake_armed = false;
        }

        if self.settings
            || self.finder.pane
            || self.expanded
            || self.is("locationGrid")
            || self.is("home")
            || self.is("desk")
            || self.index("count") == 0
        {
            return Ok(());
        }
        if let Some(y) = self.viewport.anchor.take() {
            self.scroll_to(y);
        }
        if self.quitting || self.editing {
            return Ok(());
        }
        let clip = self.bounds(c"files");
        if clip.b <= clip.t || clip.r <= clip.l {
            return Ok(());
        }
        let (cols, h) = self.virtual_geometry();
        let first = (self.scroll_top() / h).floor() as usize;
        // Paint gap canvases until the thumb settles instead of repeatedly
        // rebinding controls and disrupting native scroll inertia.
        let changed = self.viewport.motion.line != first;
        self.viewport.motion.observe(first, Instant::now());
        if changed && self.live && self.viewport.coasting() {
            self.viewport.wake_armed = unsafe {
                SetTimer(self.ui.hwnd, GLIDE_TIMER, SETTLE.as_millis() as u32, None) != 0
            };
            if !self.viewport.wake_armed {
                self.viewport.motion.active = false;
            }
        }
        if self.pending.is_some() || self.viewport.coasting() {
            return Ok(());
        }
        let visible = ((clip.b - clip.t) / h).ceil() as usize + 1;
        let lead = usize::from(self.is("canUp"));
        let total = self.index("count");
        let start = self.index("start");
        let len = self.view["rows"].as_array().map_or(0, Vec::len);
        let (id, limit) = slice(first, visible, cols, lead, total);
        if self.viewport.sync_worker.get() {
            // A pointer-down may have mounted the rows before the worker.
            return self.dispatch(Command {
                id,
                value: limit.to_string(),
                ..Command::new("viewport")
            });
        }
        if (id, limit) == (start, len) {
            return Ok(());
        }
        // Ignore ordinary wheel ticks while there are still spare lines on both sides.
        if len <= limit + lead
            && (start == 0
                || ((start + lead).is_multiple_of(cols) && start + lead + cols <= first * cols))
            && (start + len == total || start + len + lead >= (first + visible + 1) * cols)
        {
            return Ok(());
        }
        self.dispatch(Command {
            id,
            value: limit.to_string(),
            ..Command::new("viewport")
        })
    }
    pub(super) fn verify_virtual_list(&mut self, out: &Path) -> Result<()> {
        let sample = out.join("virtual.zip");
        let mut z = zip::ZipWriter::new(std::io::BufWriter::new(std::fs::File::create(&sample)?));
        let options = zip::write::SimpleFileOptions::default()
            .compression_method(zip::CompressionMethod::Stored);
        for n in 0..10017 {
            z.start_file(format!("item{n:05}.txt"), options)?;
        }
        drop(z.finish()?);
        let old = self.mode;
        self.mode = 0;
        let dir = out.join("virtual-local");
        std::fs::create_dir(&dir)?;
        for n in 0..300 {
            std::fs::File::create(dir.join(format!("item{n:03}.txt")))?;
        }
        self.command(Command::open(vec![dir]))?;
        self.wait_ready()?;
        self.verify_marquee_scroll(out)?;
        for (op, expected) in [("focusNext", 299usize), ("focusPrev", 0)] {
            self.command(Command {
                id: usize::MAX,
                ..Command::new(op)
            })?;
            self.wait_ready()?;
            let start = self.index("start");
            let Some(row) = expected
                .checked_sub(start)
                .and_then(|n| self.view["rows"].get(n))
            else {
                return Err(format!("Keyboard focus offscreen {op}: {start}").into());
            };
            let r = self.child(c"files", &format!("hit{}", row["id"]));
            let clip = self.bounds(c"files");
            if row["selected"] != true || r.b <= clip.t || r.t >= clip.b {
                return Err(format!("Keyboard focus {op}: {r:?} {clip:?}").into());
            }
        }
        self.command(Command::open(vec![sample]))?;
        self.wait_ready()?;
        if self.index("count") != 10017 {
            return Err("虚拟滚动样本读取失败".into());
        }

        for mode in [0, 2, 3, 1] {
            let (prev_cols, prev_h) = self.virtual_geometry();
            let anchor = (self.scroll_top() / prev_h).floor() as usize * prev_cols;
            self.mode = mode;
            self.layout()?;
            self.ui.paint();
            self.wait_ready()?;
            let (cols, h) = self.virtual_geometry();
            if (self.scroll_top() - (anchor / cols) as f32 * h).abs() > 1. {
                return Err(format!(
                    "Reflow lost anchor {anchor} mode {mode}: {}",
                    self.scroll_top()
                )
                .into());
            }
            self.verify_continuous_scroll(out)?;
            for pos in [96, 100, 93, 7701, 10016, 0, 4096] {
                if pos == 7701 {
                    // A new thumb position can arrive before the last worker reply.
                    for line in [200, 1700, 41, 350, 770, 85] {
                        self.scroll_to(line as f32 * h);
                        self.pump()?;
                    }
                }
                let slot = pos + usize::from(self.is("canUp"));
                self.scroll_to((slot / cols) as f32 * h);
                if pos == 10016 || pos == 0 {
                    self.verify_glide(out, pos)?;
                }
                self.wait_ready()?;
                let start = self.index("start");
                let len = self.view["rows"].as_array().map_or(0, Vec::len);
                if !(start..start + len).contains(&pos) || len > 1024 {
                    return Err(format!(
                        "列表切片错误 {mode} {pos} {start}+{len} y={} cols={cols}",
                        self.scroll_top()
                    )
                    .into());
                }
                let id = &self.view["rows"][pos - start]["id"];
                let r = self.child(c"files", &format!("hit{id}"));
                let clip = self.bounds(c"files");
                let offset = self.scroll_top();
                let expected = clip.t + (slot / cols) as f32 * h - offset;
                if r.b <= clip.t || r.t >= clip.b || r.r <= r.l || (r.t - expected).abs() > 4. {
                    return Err(format!("滚动后条目不可见 {mode} {pos} {start}+{len} {r:?} {clip:?} y={} cols={cols}",self.scroll_top()).into());
                }
                if pos == 7701 {
                    let y = self.scroll_top();
                    self.command(Command {
                        id: id.as_u64().ok_or("missing member")? as usize,
                        ..Command::new("select")
                    })?;
                    self.wait_ready()?;
                    if (self.scroll_top() - y).abs() > 1. || self.index("selected") != 1 {
                        return Err(format!(
                            "Selection changed scroll position {mode} {y} -> {}",
                            self.scroll_top()
                        )
                        .into());
                    }
                    self.scroll_to(0.);
                    self.wait_ready()?;
                    self.scroll_to(y);
                    self.verify_glide(out, pos)?;
                    self.wait_ready()?;
                    self.command(Command::new("none"))?;
                    self.wait_ready()?;
                }
                if mode == 0 && pos == 4096 {
                    self.verify_list_zoom(out)?;
                }
                if mode == 0 && pos == 10016 {
                    self.shot(out, "virtual-end")?;
                }
            }
        }
        self.mode = old;
        self.command(Command::open(vec![out.join("Sample")]))?;
        self.wait_ready()
    }
}

#[test]
fn complete_visual_lines() {
    for cols in 1..32 {
        for lead in 0..=1 {
            for pos in [0, 1, 95, 96, 97, 7777, 10016] {
                let (start, len) = slice((pos + lead) / cols, 12, cols, lead, 10017);
                assert!(start == 0 || (start + lead).is_multiple_of(cols));
                assert!(start + len == 10017 || (start + len + lead).is_multiple_of(cols));
                assert!((start..start + len).contains(&pos));
            }
        }
    }
}

#[test]
fn continuous_scroll_settles_after_last_change() {
    let mut m = Motion::default();
    let t = Instant::now();
    m.observe(1, t);
    assert!(!m.moving(t));
    for i in 1..=240 {
        let now = t + Duration::from_millis(8 * i);
        m.observe((1 + i.min(240 - i)) as usize, now);
        assert!(m.moving(now));
    }
    let last = t + Duration::from_millis(1920);
    m.observe(1, last + Duration::from_millis(80));
    assert!(!m.moving(last + SETTLE));
}
