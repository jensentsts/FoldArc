use super::{Cancel, Command, Content, Result, Window, worker};
use image::{AnimationDecoder, ImageDecoder, codecs::gif::GifDecoder};
use std::{
    io::Cursor,
    sync::atomic::{AtomicU64, Ordering},
    time::{Duration, Instant},
};
use windows_sys::Win32::UI::WindowsAndMessaging::{IsIconic, KillTimer, SetTimer};

const TIMER: usize = 0xFA82;
static NEXT: AtomicU64 = AtomicU64::new(1);

// Walk descriptors before allocating even the first composited canvas.
fn budget(raw: &[u8], cancel: &Cancel) -> Option<usize> {
    if raw.len() > 16 << 20 || raw.len() < 13 || !matches!(&raw[..6], b"GIF87a" | b"GIF89a") {
        return None;
    }
    let word = |i: usize| u16::from_le_bytes([raw[i], raw[i + 1]]) as u64;
    let table = |flags: u8| {
        if flags & 128 == 0 {
            0
        } else {
            6usize << (flags & 7)
        }
    };
    let (w, h) = (word(6), word(8));
    if !(1..=4096 * 4096).contains(&(w * h)) {
        return None;
    }
    let mut i = 13 + table(raw[10]);
    let mut n = 0;
    loop {
        cancel.check().ok()?;
        match *raw.get(i)? {
            0x3b => return (n > 1).then_some(n),
            0x21 => i += 2,
            0x2c => {
                raw.get(i + 10)?;
                n += 1;
                if n > 600
                    || w * h * n as u64 > 24_000_000
                    || word(i + 5) == 0
                    || word(i + 7) == 0
                    || word(i + 1) + word(i + 5) > w
                    || word(i + 3) + word(i + 7) > h
                {
                    return None;
                }
                i += 11 + table(raw[i + 9]);
            }
            _ => return None,
        }
        loop {
            let size = *raw.get(i)? as usize;
            i += 1 + size;
            if size == 0 {
                break;
            }
        }
    }
}

pub(super) struct Timeline {
    frames: Vec<Vec<u8>>,
    ends: Vec<Duration>,
    w: u32,
    h: u32,
    total: Duration,
    elapsed: Duration,
    last: Option<Instant>,
    pub(super) paused: bool,
    pub(super) displayed: usize,
    serial: String,
    ticking: bool,
}

pub(super) fn decode(raw: &[u8], cancel: &Cancel) -> Option<Timeline> {
    let n = budget(raw, cancel)?;
    let mut decoder = GifDecoder::new(Cursor::new(raw)).ok()?;
    let mut limits = image::Limits::default();
    limits.max_alloc = Some(96 << 20);
    decoder.set_limits(limits).ok()?;
    // The GIF iterator applies transparency and Previous/Background disposal.
    let mut stream = decoder.into_frames();
    let mut frames = Vec::with_capacity(n);
    let mut ends = Vec::with_capacity(n);
    let mut total = Duration::ZERO;
    let (mut w, mut h) = (0, 0);
    for _ in 0..n {
        cancel.check().ok()?;
        let frame = stream.next()?.ok()?;
        let (ms, den) = frame.delay().numer_denom_ms();
        let ms = ms / den;
        total += Duration::from_millis(if ms < 20 { 100 } else { ms as u64 });
        ends.push(total);
        let mut img = frame.into_buffer();
        if img.width().max(img.height()) > 1600 {
            img = image::DynamicImage::ImageRgba8(img)
                .thumbnail(1600, 1600)
                .into_rgba8();
        }
        (w, h) = img.dimensions();
        let Content::Image { pixels, .. } = worker::rgba(img.into_raw(), w, h) else {
            return None;
        };
        frames.push(pixels);
    }
    cancel.check().ok()?;
    Some(Timeline {
        frames,
        ends,
        w,
        h,
        total,
        elapsed: Duration::ZERO,
        last: None,
        paused: false,
        displayed: usize::MAX,
        serial: format!("gif{}", NEXT.fetch_add(1, Ordering::Relaxed)),
        ticking: false,
    })
}

impl Timeline {
    fn advance(&mut self, now: Instant) -> usize {
        if let Some(last) = self.last.replace(now)
            && !self.paused
        {
            self.elapsed = Duration::from_nanos(
                ((self.elapsed + now.saturating_duration_since(last)).as_nanos()
                    % self.total.as_nanos()) as u64,
            );
        }
        self.ends.partition_point(|&end| end <= self.elapsed)
    }
    fn control(&mut self, cmd: &Command) {
        if !cmd.value.is_empty() && cmd.value != self.serial {
            return;
        }
        match cmd.op.as_str() {
            "playMedia" => self.paused = !self.paused,
            "restartMedia" => {
                self.paused = false;
                self.elapsed = Duration::ZERO
            }
            "seekMedia" => {
                self.elapsed = (self.total * cmd.id.min(10000) as u32 / 10000)
                    .min(self.total - Duration::from_nanos(1))
            }
            _ => return,
        }
        self.displayed = usize::MAX;
        self.last = None;
    }
}
impl Window {
    pub(super) fn clear_animation(&mut self) -> Result<()> {
        if let Some(g) = self.animation.take() {
            if g.ticking {
                unsafe {
                    KillTimer(self.ui.hwnd, TIMER);
                }
            }
            self.ui.set(c"animated", &false)?;
            self.ui.set(c"playing", &false)?;
            self.ui.set(c"canSeek", &false)?;
            self.ui.set(c"mediaStep", &0)?;
            self.ui.set(c"mediaTime", &"00:00  /  --:--")?;
        }
        Ok(())
    }
    pub(super) fn show_animation(&mut self, g: Timeline) -> Result<()> {
        self.clear_animation()?;
        let ui = &self.ui;
        self.has_image = true;
        self.follow_size = self.cfg["AutoFit"] == true;
        ui.set(c"preview", &"image")?;
        ui.set(c"animated", &true)?;
        ui.set(c"mediaSerial", &g.serial)?;
        ui.set(c"canSeek", &true)?;
        let canvas = ui.find(c"picture");
        self.photo_size(g.w, g.h)?;
        unsafe {
            (ui.api.window_relayout)(ui.win);
            (ui.api.gh_img_view_begin)(canvas, ui.win, [g.w, g.h, 256, 1, 0, 0, 0, 0].as_ptr());
            if self.cfg["AutoFit"] == true {
                (ui.api.gh_img_view_fit)(canvas);
            } else {
                (ui.api.gh_img_view_reset)(canvas);
            }
        }
        self.animation = Some(g);
        self.tick_animation()
    }
    pub(super) fn animation_command(&mut self, cmd: &Command) -> Result<()> {
        if let Some(g) = &mut self.animation {
            g.control(cmd);
        }
        self.tick_animation()
    }
    pub(super) fn tick_animation(&mut self) -> Result<()> {
        if self.animation.is_none() {
            return Ok(());
        }
        let visible = (self.peek || self.expanded)
            && !self.settings
            && !self.closed
            && !self.modal_open()
            && !self.is("home")
            && unsafe { IsIconic(self.ui.hwnd) == 0 };
        let ui = &self.ui;
        let g = self.animation.as_mut().unwrap();
        if g.ticking != (visible && !g.paused) {
            unsafe {
                if g.ticking {
                    KillTimer(ui.hwnd, TIMER);
                    g.ticking = false;
                } else {
                    g.ticking = SetTimer(ui.hwnd, TIMER, 16, None) != 0;
                }
            }
        }
        if !visible {
            g.last = None;
            return Ok(());
        }
        let i = g.advance(Instant::now());
        if g.displayed == i {
            return Ok(());
        }
        g.displayed = i;
        ui.set(c"playing", &!g.paused)?;
        ui.set(
            c"mediaStep",
            &((g.elapsed.as_nanos() * 10000 / g.total.as_nanos()) as usize),
        )?;
        ui.set(
            c"mediaTime",
            &format!(
                "{:.2} / {:.2} s",
                g.elapsed.as_secs_f64(),
                g.total.as_secs_f64()
            ),
        )?;
        unsafe {
            (ui.api.gh_img_view_set_preview)(
                ui.find(c"picture"),
                ui.win,
                g.frames[i].as_ptr().cast(),
                g.w,
                g.h,
                g.w * 4,
            );
            (ui.api.window_invalidate)(ui.win);
        }
        Ok(())
    }
}

pub(super) fn sample() -> Vec<u8> {
    use image::{Delay, Frame, Rgba, RgbaImage, codecs::gif::GifEncoder};
    let mut bytes = Vec::new();
    let mut encoder = GifEncoder::new(&mut bytes);
    for i in 0..3 {
        let image = RgbaImage::from_fn(360, 180, |x, y| {
            let dx = x as i32 - 80 - i * 100;
            let dy = y as i32 - 90;
            if dx * dx + dy * dy < 40 * 40 {
                Rgba([66, 215, 171, 255])
            } else if (y as i32 - 90).abs() < 2 && (80..=280).contains(&x) {
                Rgba([97, 134, 134, 255])
            } else {
                Rgba([24, 47, 53, 255])
            }
        });
        encoder
            .encode_frame(Frame::from_parts(
                image,
                0,
                0,
                Delay::from_numer_denom_ms([10, 200, 300][i as usize], 1),
            ))
            .unwrap();
    }
    drop(encoder);
    bytes
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn gif_real_frames_delays_loop_and_controls() {
        let mut g = decode(&sample(), &Cancel::default()).unwrap();
        assert_eq!((g.w, g.h), (360, 180));
        assert_ne!(g.frames[0], g.frames[1]);
        assert_eq!(g.total, Duration::from_millis(600));
        let t = Instant::now();
        assert_eq!(g.advance(t), 0);
        assert_eq!(g.advance(t + Duration::from_millis(99)), 0);
        assert_eq!(g.advance(t + Duration::from_millis(100)), 1);
        assert_eq!(g.advance(t + Duration::from_millis(300)), 2);
        assert_eq!(g.advance(t + Duration::from_millis(600)), 0);
        let mut toggle = Command::new("playMedia");
        toggle.value = "gif-stale".into();
        g.control(&toggle);
        assert!(!g.paused);
        toggle.value = g.serial.clone();
        g.control(&toggle);
        assert!(g.paused);
        let mut seek = Command::new("seekMedia");
        seek.id = 10001;
        g.control(&seek);
        assert_eq!(g.advance(t), 2);
        assert_eq!(g.advance(t + Duration::from_secs(2)), 2);
        g.control(&Command::new("restartMedia"));
        assert!(!g.paused);
        assert_eq!(g.advance(t), 0);
    }

    #[test]
    fn gif_static_fallback_and_cancellation() {
        let cancel = Cancel::default();
        let mut raw = sample();
        assert_eq!(budget(&raw, &cancel), Some(3));
        raw.pop();
        assert!(decode(&raw, &cancel).is_none());
        assert!(image::load_from_memory(&raw).is_ok());
        raw.push(0x3b);
        raw[6..10].copy_from_slice(&[0, 16, 0, 16]);
        assert!(decode(&raw, &cancel).is_none());
        cancel.stop();
        assert!(decode(&sample(), &cancel).is_none());
    }

    #[test]
    fn gif_partial_frames_restore_previous_and_clear_background() {
        // Two pixels, global palette black/red/green/blue. Each descriptor
        // paints one pixel with LZW codes CLEAR, palette index, END.
        let mut raw = b"GIF89a\x02\0\x01\0\x81\0\0".to_vec();
        raw.extend_from_slice(&[0, 0, 0, 255, 0, 0, 0, 255, 0, 0, 0, 255]);
        for (left, color, disposal) in [(0, 1, 1), (0, 2, 3), (1, 3, 2), (0, 2, 1)] {
            raw.extend_from_slice(&[0x21, 0xf9, 4, disposal << 2, 2, 0, 0, 0]);
            raw.extend_from_slice(&[
                0x2c,
                left,
                0,
                0,
                0,
                1,
                0,
                1,
                0,
                0,
                2,
                2,
                0x44 | (color << 3),
                1,
                0,
            ]);
        }
        raw.push(0x3b);
        let g = decode(&raw, &Cancel::default()).unwrap();
        assert_eq!(g.frames[2], [0, 0, 255, 255, 255, 0, 0, 255]);
        assert_eq!(g.frames[3], [0, 255, 0, 255, 0, 0, 0, 0]);
        assert_eq!(g.total, Duration::from_millis(80));
    }

    #[test]
    fn gif_descriptor_limits() {
        let cancel = Cancel::default();
        let mut raw = b"GIF89a\x01\0\x01\0\0\0\0".to_vec();
        for n in 1..=601 {
            raw.extend_from_slice(&[0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 0, 0x3b]);
            if matches!(n, 1 | 2 | 600 | 601) {
                assert_eq!(budget(&raw, &cancel), (2..=600).contains(&n).then_some(n));
            }
            raw.pop();
        }
    }
}
