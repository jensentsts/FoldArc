//! Full-size viewing is a temporary layer over the current list. Reading and
//! preloading stay on the serial preview worker, never on the window thread.
use super::*;
use std::collections::VecDeque;
use std::sync::{Arc, Mutex};

type Cache = Arc<Mutex<VecDeque<(usize, Content)>>>;
const BUDGET: usize = 80 << 20;

pub(super) struct Gallery {
    photo: Preview,
    forward: bool,
    cache: Cache,
}
pub(super) struct Request {
    pub photo: Preview,
    ahead: Vec<usize>,
    cache: Cache,
}

fn destination(pos: usize, n: usize, action: usize, wrap: bool) -> usize {
    match action {
        2 => 0,
        3 => n.saturating_sub(1),
        0 if pos == 0 && wrap => n.saturating_sub(1),
        0 => pos.saturating_sub(1),
        _ if pos + 1 < n => pos + 1,
        _ if wrap => 0,
        _ => pos,
    }
}

impl Gallery {
    pub(super) fn filename(&self) -> &str {
        self.photo.filename()
    }
    pub(super) fn request(&self, wrap: bool, preload: bool) -> Request {
        let mut ahead = Vec::new();
        if preload && let Some((pos, n)) = self.photo.sequence() {
            let direction = usize::from(self.forward);
            let first = destination(pos, n, direction, wrap);
            for i in [
                first,
                destination(pos, n, 1 - direction, wrap),
                destination(first, n, direction, wrap),
            ] {
                if i != pos && !ahead.contains(&i) {
                    ahead.push(i);
                }
            }
        }
        Request {
            photo: self.photo.clone(),
            ahead,
            cache: self.cache.clone(),
        }
    }
}
impl Request {
    pub(super) fn take(&self) -> Option<Content> {
        let (id, _) = self.photo.sequence()?;
        let mut cache = self.cache.lock().ok()?;
        let idx = cache.iter().position(|p| p.0 == id)?;
        cache.remove(idx).map(|item| item.1)
    }
    pub(super) fn fill(&self, cancel: &Cancel, mut load: impl FnMut(Preview) -> Result<Content>) {
        for &id in &self.ahead {
            if cancel.check().is_err() {
                return;
            }
            let Some(photo) = self.photo.at(id) else {
                continue;
            };
            if photo.size() > 24 << 20
                || photo.filename().to_ascii_lowercase().ends_with(".gif")
                || self
                    .cache
                    .lock()
                    .is_ok_and(|cache| cache.iter().any(|p| p.0 == id))
            {
                continue;
            }
            let Ok(data @ Content::Image { pdf: None, .. }) = load(photo) else {
                continue;
            };
            if cancel.check().is_err() {
                return;
            }
            let size = |v: &Content| {
                if let Content::Image { pixels, .. } = v {
                    pixels.len()
                } else {
                    0
                }
            };
            if size(&data) > BUDGET {
                continue;
            }
            let Ok(mut cache) = self.cache.lock() else {
                return;
            };
            while cache.len() >= 4
                || cache.iter().map(|(_, v)| size(v)).sum::<usize>() + size(&data) > BUDGET
            {
                cache.pop_front();
            }
            cache.push_back((id, data));
        }
    }
}

impl Window {
    pub(super) fn launch_file(&self, path: &std::path::Path, op: &str) -> Result<()> {
        if op == "enter"
            && let Some(viewer) = &self.viewer
            && path.extension().and_then(|e| e.to_str()).is_some_and(|e| {
                matches!(
                    e.to_ascii_lowercase().as_str(),
                    "png"
                        | "jpg"
                        | "jpeg"
                        | "webp"
                        | "gif"
                        | "bmp"
                        | "ico"
                        | "qoi"
                        | "tif"
                        | "tiff"
                        | "svg"
                )
            })
        {
            std::process::Command::new(viewer).arg(path).spawn()?;
            return Ok(());
        }
        shell::open_external(self.ui.hwnd, path)
    }
    pub(super) fn open_gallery(&mut self) -> Result<()> {
        let photo = self.preview.take().ok_or("无法读取图片")?;
        self.preview = Some(photo.side_preview());
        self.gallery = Some(Gallery {
            photo,
            forward: true,
            cache: Cache::default(),
        });
        self.expanded = true;
        self.ui.set(c"peekExpanded", &true)?;
        self.ui.set(c"gallery", &true)?;
        self.layout()?;
        self.update_pager()
    }
    pub(super) fn photo_size(&self, w: u32, h: u32) -> Result<()> {
        if self.gallery.is_some() {
            self.ui.set(c"photoSize", &format!("{w} × {h}"))?;
        }
        Ok(())
    }
    pub(super) fn rotate_photo(&self) -> Result<()> {
        if self.has_image && self.gallery.is_some() {
            let pic = self.ui.find(c"picture");
            unsafe {
                let a = (self.ui.api.gh_img_view_get_rotation)(pic);
                (self.ui.api.gh_img_view_set_rotation)(pic, (a + 90) % 360);
                if self.cfg["AutoFit"] == true {
                    (self.ui.api.gh_img_view_fit)(pic);
                }
            }
            self.ui.paint();
        }
        Ok(())
    }
    pub(super) fn update_pager(&self) -> Result<()> {
        self.sync_caption();
        let mut total = self.index("count");
        let mut pos = self.index("focus");
        if let Some(g) = &self.gallery {
            (pos, total) = g.photo.sequence().ok_or("无法读取图片")?;
            self.ui.set(c"photoTitle", &g.photo.filename())?;
            self.ui.set(c"photoSize", &"")?;
        } else if self.view["selected"] != 1 {
            total = 0;
        }
        let wrap = self.gallery.is_some() && self.cfg["Loop"] == true;
        self.ui.set(
            c"photoNumber",
            &if total > 0 {
                format!("{} / {total}", pos + 1)
            } else {
                String::new()
            },
        )?;
        self.ui.set(c"hasPrev", &(total > 1 && (wrap || pos > 0)))?;
        self.ui
            .set(c"hasNext", &(total > 1 && (wrap || pos + 1 < total)))
    }
    pub(super) fn step_photo(&mut self, action: usize) -> Result<()> {
        if !self.expanded || self.settings || self.pending.is_some() {
            return Ok(());
        }
        if let Some(g) = &mut self.gallery {
            if let Some((pos, n)) = g.photo.sequence() {
                let i = destination(pos, n, action, self.cfg["Loop"] == true);
                if i == pos {
                    return Ok(());
                }
                g.forward = action == 1 || action == 3;
                g.photo = g.photo.at(i).ok_or("图片已更改")?;
                self.update_pager()?;
                self.request_preview()?;
                self.read_preview();
                self.ui.paint();
            }
        } else if self.view["selected"] == 1 {
            let pos = self.index("focus");
            let i = destination(pos, self.index("count"), action, false);
            if i != pos {
                self.dispatch(Command {
                    id: pos.abs_diff(i),
                    ..Command::new(if i > pos { "focusNext" } else { "focusPrev" })
                })?;
            }
        }
        Ok(())
    }
    pub(super) fn preview_pane(&mut self, show: bool) -> Result<()> {
        let changed = self.peek != show;
        if changed {
            self.cfg["HidePreview"] = Value::Bool(!show);
            self.persist()?;
            self.peek = show;
            self.ui.set(c"showPreview", &show)?;
        }
        if self.expanded {
            return self.set_expanded(false);
        }
        if changed {
            self.layout()?;
            self.request_preview()?;
            self.read_preview();
        }
        Ok(())
    }

    pub(super) fn set_expanded(&mut self, open: bool) -> Result<()> {
        if self.expanded == open {
            return Ok(());
        }
        let gallery = self.gallery.take().is_some();
        let mut restore = None;
        if !gallery && let Some(id) = self.view["panes"]["Active"].as_u64().filter(|id| *id != 0) {
            if open {
                self.save_peer_scroll();
                let y = self.tab_snapshot(id as usize).0;
                self.browsers.looks.insert(id, y);
            } else {
                restore = self.browsers.looks.remove(&id);
            }
        }
        self.expanded = open;
        self.sync_caption();
        self.ui.set(c"gallery", &false)?;
        self.ui.set(c"peekExpanded", &open)?;
        if open {
            self.update_pager()?;
        }
        self.layout()?;
        if !self.peek || gallery {
            self.request_preview()?;
            self.read_preview();
        }
        self.fit_after_layout();
        self.ui.paint();
        if !open && !gallery {
            if self.is("locationGrid") {
                if let Some(y) = restore {
                    unsafe { (self.ui.api.debug_scroll_set)(self.ui.find(c"driveScroll"), y) };
                }
            } else {
                self.restore_viewport(
                    "focusNext",
                    false,
                    restore.unwrap_or_else(|| self.scroll_top()),
                );
            }
            self.reset_peer_scroll();
        }
        Ok(())
    }
    pub(super) fn pick_viewer(&mut self, reset: bool) -> Result<()> {
        if reset {
            self.viewer = None;
        } else if let Some(file) = shell::viewer_program(self.ui.hwnd)? {
            self.viewer = Some(file);
        }
        let viewer = self
            .viewer
            .as_ref()
            .and_then(|p| p.file_name())
            .unwrap_or_default()
            .to_string_lossy();
        self.ui.set(c"viewerName", &viewer)
    }
}

impl Window {
    pub(super) fn verify_gallery(&mut self, out: &std::path::Path) -> Result<()> {
        use std::time::{Duration, Instant};
        let folder = out.join("相册");
        std::fs::create_dir(&folder)?;
        let first = folder.join("01 林间.png");
        let image = image::RgbImage::from_fn(1800, 1000, |x, y| {
            if (x as i64 - 1340).pow(2) + (y as i64 - 265).pow(2) < 125 * 125 {
                image::Rgb([255, 221, 145])
            } else if y > 400 + (x.abs_diff(850) / 2) {
                image::Rgb([25, 87, 81])
            } else if y > 230 + (x.abs_diff(510) / 2) {
                image::Rgb([67, 127, 131])
            } else {
                image::Rgb([133 + (y / 12) as u8, 191 + (y / 26) as u8, 205])
            }
        });
        image.save(&first)?;
        let mut lake = image::imageops::thumbnail(&image, 360, 200);
        image::imageops::flip_horizontal_in_place(&mut lake);
        for pixel in lake.pixels_mut() {
            pixel.0.swap(0, 1);
        }
        lake.save(folder.join("02 湖畔.png"))?;
        std::fs::write(folder.join("03 风.gif"), animation::sample())?;
        std::fs::write(folder.join("04 图注.txt"), "相册图注")?;
        let wait = |w: &mut Window| -> Result<()> {
            let start = Instant::now();
            loop {
                w.wait_ready()?;
                if w.has_image {
                    return Ok(());
                }
                if start.elapsed() > Duration::from_secs(5) {
                    return Err(format!("看图等待超时 {:?}", w.get("name")).into());
                }
                std::thread::sleep(Duration::from_millis(8));
            }
        };
        let check = |w: &Window, pos| -> Result<()> {
            if w.gallery.as_ref().and_then(|g| g.photo.sequence()) != Some((pos, 3)) {
                return Err(format!("图库位置不匹配 {pos}").into());
            }
            Ok(())
        };
        let cfg = self.cfg.clone();
        self.cfg["Loop"] = Value::Bool(true);
        self.cfg["Prefetch"] = Value::Bool(true);
        self.cfg["InternalViewer"] = Value::Bool(true);
        self.command(Command::open(vec![folder.clone()]))?;
        self.wait_ready()?;
        let old_mode = self.mode;
        self.preference(3, "mode")?;
        let start = Instant::now();
        loop {
            self.wait_ready()?;
            let rows = &self.view["rows"];
            if (0..3).all(|i| rows[i]["Tile"].is_string()) {
                if rows[0]["Tile"] == rows[1]["Tile"] || !rows[3]["Tile"].is_null() {
                    return Err("缩略图对应文件不正确".into());
                }
                break;
            }
            if start.elapsed() > Duration::from_secs(8) {
                return Err(format!("缩略图等待超时 {rows}").into());
            }
            std::thread::sleep(Duration::from_millis(10));
        }
        self.shot(out, "gallery-tiles")?;
        // Prove the rendered pixels change when the same row ids and suffixes
        // are reused by a different source. Record names alone do not catch
        // a stale native image cache.
        let check_tiles = |name: &str, reversed: bool| -> Result<()> {
            let pixels = image::open(out.join(format!("{name}.png")))?.into_rgb8();
            let center = |[r, g, b]: [u8; 3]| -> Result<u64> {
                let (mut sum, mut count) = (0u64, 0u64);
                for (x, _, p) in pixels.enumerate_pixels() {
                    if p[0].abs_diff(r) < 4 && p[1].abs_diff(g) < 4 && p[2].abs_diff(b) < 4 {
                        sum += u64::from(x);
                        count += 1;
                    }
                }
                if count < 80 {
                    return Err(format!("{name} 缺少实际缩略图 {r} {g} {b}").into());
                }
                Ok(sum / count)
            };
            if (center([25, 87, 81])? > center([87, 25, 81])?) != reversed {
                return Err("缩略图位置未跟随文件".into());
            }
            Ok(())
        };
        check_tiles("gallery-tiles", false)?;
        let album = out.join("相册调序.zip");
        let mut zip = zip::ZipWriter::new(std::fs::File::create(&album)?);
        for (name, path) in [
            ("1.png", folder.join("02 湖畔.png")),
            ("2.png", first.clone()),
        ] {
            zip.start_file(name, zip::write::SimpleFileOptions::default())?;
            std::io::copy(&mut std::fs::File::open(path)?, &mut zip)?;
        }
        zip.finish()?;
        self.command(Command::open(vec![album]))?;
        let start = Instant::now();
        loop {
            self.wait_ready()?;
            if self.view["rows"][0]["Tile"].is_string() && self.view["rows"][1]["Tile"].is_string()
            {
                break;
            }
            if start.elapsed() > Duration::from_secs(8) {
                return Err("包内缩略图等待超时".into());
            }
            std::thread::sleep(Duration::from_millis(10));
        }
        self.shot(out, "gallery-archive-tiles")?;
        check_tiles("gallery-archive-tiles", true)?;
        self.dispatch(Command {
            id: self.view["tab"].as_u64().unwrap() as usize,
            confirmed: true,
            ..Command::new("close")
        })?;
        self.wait_ready()?;
        self.command(Command::open(vec![folder.clone()]))?;
        self.wait_ready()?;
        self.preference(old_mode, "mode")?;
        self.wait_ready()?;
        let id = self.view["rows"][0]["id"]
            .as_u64()
            .ok_or("未找到看图样本")? as usize;
        self.command(Command {
            id,
            ..Command::new("enter")
        })?;
        wait(self)?;
        check(self, 0)?;
        self.shot(out, "gallery")?;
        self.click(c"rotate", false)?;
        if unsafe { (self.ui.api.gh_img_view_get_rotation)(self.ui.find(c"picture")) } != 90 {
            return Err("未能旋转图片".into());
        }
        self.shot(out, "gallery-rotate")?;
        self.click(c"galleryNext", false)?;
        wait(self)?;
        check(self, 1)?;
        self.click(c"galleryNext", false)?;
        wait(self)?;
        check(self, 2)?;
        self.command(Command::new("playMedia"))?;
        self.command(Command {
            id: 7000,
            ..Command::new("seekMedia")
        })?;
        if !self
            .animation
            .as_ref()
            .is_some_and(|g| g.paused && g.displayed == 2)
        {
            return Err("动图定位失败".into());
        }
        self.shot(out, "gallery-animation")?;
        self.cfg["Loop"] = Value::Bool(false);
        self.step_photo(1)?;
        check(self, 2)?;
        self.cfg["Loop"] = Value::Bool(true);
        self.step_photo(1)?;
        wait(self)?;
        check(self, 0)?;
        if self.animation.is_some() {
            return Err("切换静态图片后动画仍在运行".into());
        }
        self.click(c"galleryBack", false)?;
        self.wait_ready()?;
        if self.expanded || self.gallery.is_some() || self.get("name") != "01 林间.png" {
            return Err("看图未恢复原始选择".into());
        }
        self.command(Command::new("expandPeek"))?;
        self.click(c"lookNext", false)?;
        wait(self)?;
        if self.get("name") != "02 湖畔.png" {
            return Err("快速查看翻页失败".into());
        }
        self.shot(out, "quick-look")?;
        self.step_photo(3)?;
        self.wait_ready()?;
        if self.get("name") != "04 图注.txt" {
            return Err("快速查看未到末项".into());
        }
        self.command(Command::new("collapsePeek"))?;
        self.command(Command::open(vec![first]))?;
        wait(self)?;
        check(self, 0)?;
        self.set_expanded(false)?;
        self.cfg = cfg;
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn edges_and_wrap_are_separate_from_quick_look() {
        assert_eq!(destination(0, 3, 0, false), 0);
        assert_eq!(destination(0, 3, 0, true), 2);
        assert_eq!(destination(2, 3, 1, true), 0);
        assert_eq!(destination(2, 3, 1, false), 2);
        assert_eq!(destination(1, 3, 2, true), 0);
        assert_eq!(destination(1, 3, 3, true), 2);
        assert_eq!(destination(0, 1, 0, true), 0);
    }
}
