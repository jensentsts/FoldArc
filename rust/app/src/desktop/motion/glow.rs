//! Cursor light and expanding wave. All positions are in DIPs, including
//! the stationary origin of the wave and the moving centre of the light.
use super::{CHOICE, HERO, RAIL, Rect, TARGETS, contains};
use std::time::{Duration, Instant};

const ENTER: Duration = Duration::from_millis(850);
const LEAVE: Duration = Duration::from_millis(200);
const RADIUS: f32 = 178.;

pub(super) struct Glow {
    pub index: usize,
    x: f32,
    y: f32,
    cx: f32,
    cy: f32,
    entered: Instant,
    sampled: Instant,
    leaving: Option<Instant>,
    dirty: bool,
}

pub(super) fn follow(
    current: &mut Option<Glow>,
    index: Option<usize>,
    x: f32,
    y: f32,
    now: Instant,
) {
    let Some(index) = index else {
        if let Some(g) = current {
            g.leaving.get_or_insert(now);
        }
        return;
    };
    if let Some(g) = current
        && g.index == index
        && g.leaving.is_none()
    {
        if g.x != x || g.y != y {
            g.x = x;
            g.y = y;
            g.dirty = true;
        }
        return;
    }
    *current = Some(Glow {
        index,
        x,
        y,
        cx: x,
        cy: y,
        entered: now,
        sampled: now,
        leaving: None,
        dirty: true,
    });
}

fn horizontal_strength(x: f32, left: f32, icon_left: f32) -> f32 {
    let t = ((x - left) / (icon_left - left - 24.).max(1.)).clamp(0., 1.);
    t * t * (3. - 2. * t)
}

impl Glow {
    pub(super) fn active(&self) -> bool {
        self.dirty || self.leaving.is_some() || self.sampled.duration_since(self.entered) < ENTER
    }
    pub(super) fn done(&self, now: Instant) -> bool {
        self.leaving
            .is_some_and(|left| now.duration_since(left) >= LEAVE)
    }
    pub(super) fn sample(&mut self, now: Instant) {
        self.sampled = now;
        self.dirty = false;
    }

    pub(super) fn raster(
        &self,
        mut area: Rect,
        icon_left: f32,
        dark: bool,
        pixels: &mut Vec<u8>,
    ) -> Option<(Rect, i32, i32)> {
        let radius = if self.index == RAIL { 236. } else { RADIUS };
        if self.index >= CHOICE {
            if !contains(area, self.x, self.y) {
                return None;
            }
            // Do not paint over the selection ring.
            area.l += 2.;
            area.t += 2.;
            area.r -= 2.;
            area.b -= 2.;
        }
        let bounds = Rect {
            l: area.l.max(self.x - radius),
            t: area.t.max(self.y - radius),
            r: area.r.min(self.x + radius),
            b: area.b.min(self.y + radius),
        };
        let width = (bounds.r - bounds.l) as usize;
        let height = (bounds.b - bounds.t) as usize;
        if width == 0 || height == 0 {
            return None;
        }
        let t =
            (self.sampled.duration_since(self.entered).as_secs_f32() / ENTER.as_secs_f32()).min(1.);
        let mut strength = (t * 7.).min(1.);
        if let Some(left) = self.leaving {
            strength *= (1.
                - self.sampled.duration_since(left).as_secs_f32() / LEAVE.as_secs_f32())
            .max(0.);
        }
        if !dark {
            strength *= 0.8;
        }
        let mut tone = TARGETS[self.index].2;
        if self.index == HERO {
            strength *= horizontal_strength(self.x, area.l, icon_left);
        }
        if self.index == RAIL {
            strength *= 0.33;
            if !dark {
                tone = 0x1a79d7;
            }
        }
        if strength <= 0. {
            return None;
        }
        let [b, g, r, _] = tone.to_le_bytes();
        let wave = radius * (138. / RADIUS) * (1. - (1. - t) * (1. - t));
        let corner = match self.index {
            0 => 18.,
            RAIL => 0.,
            CHOICE.. => 12.,
            _ => 16.,
        };
        pixels.resize(width * height * 4, 0);
        pixels.fill(0);
        for (row, scanline) in pixels
            .as_chunks_mut::<4>()
            .0
            .chunks_exact_mut(width)
            .enumerate()
        {
            let y = bounds.t + row as f32;
            let dy = y - self.y;
            let py = y - self.cy;
            let dot_row = (y - area.t) as i32 % 15 < 2;
            let v = (corner - (y - area.t).min(area.b - y)).max(0.);
            for (column, pixel) in scanline.iter_mut().enumerate() {
                let x = bounds.l + column as f32;
                let dx = x - self.x;
                let soft = 1. - (dx * dx + dy * dy) / (radius * radius);
                if soft <= 0. {
                    continue;
                }
                if corner > 0. {
                    let u = (corner - (x - area.l).min(area.r - x)).max(0.);
                    if u * u + v * v > corner * (corner - 1.) {
                        continue;
                    }
                }
                let mut a = soft * soft * 42.;
                if t < 1. {
                    let px = x - self.cx;
                    let d = ((px * px + py * py).sqrt() - wave).abs();
                    a += (1. - d / 2.2).max(0.) * 105. * (1. - t) * soft;
                }
                if dot_row && (x - area.l) as i32 % 15 < 2 {
                    a += soft * soft * 62.;
                }
                let alpha = (a * strength) as u16;
                let pre = |channel: u8| (channel as u16 * alpha / 255) as u8;
                *pixel = [pre(b), pre(g), pre(r), alpha as u8];
            }
        }
        Some((bounds, width as i32, height as i32))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn horizontal_only_attenuation() {
        assert_eq!(horizontal_strength(100., 100., 684.), 0.);
        assert_eq!(horizontal_strength(380., 100., 684.), 0.5);
        assert_eq!(horizontal_strength(660., 100., 684.), 1.);
        assert_eq!(horizontal_strength(820., 100., 684.), 1.);
    }

    #[test]
    fn wave_follows_without_restarting_on_a_child_and_goes_idle() {
        let now = Instant::now();
        let mut effect = None;
        follow(&mut effect, Some(CHOICE), 120., 40., now);
        follow(
            &mut effect,
            Some(CHOICE),
            130.,
            50.,
            now + Duration::from_millis(70),
        );
        let g = effect.as_mut().unwrap();
        assert_eq!((g.cx, g.cy), (120., 40.));
        assert_eq!((g.x, g.y), (130., 50.));
        g.sample(now + ENTER);
        assert!(!g.active());
        let area = Rect {
            l: 2.,
            t: 10.,
            r: 270.,
            b: 150.,
        };
        let mut pixels = Vec::new();
        let (bounds, _, _) = g.raster(area, 0., true, &mut pixels).unwrap();
        assert_eq!(bounds.l, 4.);
        assert!(pixels.as_chunks::<4>().0.iter().any(|p| p[3] > 0));
        assert!(
            pixels
                .as_chunks::<4>()
                .0
                .iter()
                .all(|p| p[..3].iter().all(|&x| x <= p[3]))
        );
        follow(&mut effect, None, -1., -1., now + ENTER);
        assert!(effect.unwrap().done(now + ENTER + LEAVE));
    }
}
