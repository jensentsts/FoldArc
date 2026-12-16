//! Light travels along the original roll-lines.svg strokes. The SVG remains
//! visible before the first three clicks and under the moving highlights.
use super::{Color, Context, Painter, Point, Rect};
use std::time::{Duration, Instant};

const CURVES: [[f32; 8]; 7] = [
    [0., 174., 72., 143., 2., 49., 104., 0.],
    [14., 174., 80., 148., 18., 51., 119., 0.],
    [28., 174., 87., 140., 34., 54., 134., 0.],
    [42., 174., 98., 129., 46., 57., 149., 0.],
    [201., 174., 252., 141., 234., 64., 294., 24.],
    [216., 174., 264., 146., 242., 79., 294., 42.],
    [231., 174., 271., 146., 253., 91., 294., 60.],
];

#[derive(Default)]
pub(super) struct Roll {
    pub(super) down: bool,
    pub(super) running: bool,
    clicks: u8,
    click: Option<Instant>,
    start: Option<Instant>,
    painted: Option<Instant>,
    pressed: Option<Instant>,
    released: Option<Instant>,
    bursts: [Option<(Instant, bool)>; 4],
    next: usize,
}

fn ink(rgb: u32) -> Color {
    let [b, g, r, _] = rgb.to_le_bytes();
    Color {
        r: f32::from(r) / 255.,
        g: f32::from(g) / 255.,
        b: f32::from(b) / 255.,
        a: 1.,
    }
}

impl Roll {
    pub(super) fn unlocked(&self) -> bool {
        self.start.is_some()
    }

    fn burst(&mut self, now: Instant, release: bool) {
        self.bursts[self.next] = Some((now, release));
        self.next = (self.next + 1) % self.bursts.len();
    }
    pub(super) fn press(&mut self, now: Instant) {
        self.down = true;
        if self.unlocked() {
            self.pressed = Some(now);
            self.burst(now, false);
        }
    }
    pub(super) fn cancel(&mut self) {
        self.clicks = 0;
        self.click = None;
        if self.down {
            self.down = false;
            self.released = Some(Instant::now());
        }
    }
    pub(super) fn release(&mut self, now: Instant, inside: bool) {
        if !self.down {
            return;
        }
        self.down = false;
        if !self.unlocked() {
            if !inside {
                self.cancel();
                return;
            }
            if self
                .click
                .is_none_or(|t| now.duration_since(t) > Duration::from_millis(900))
            {
                self.clicks = 0;
            }
            self.click = Some(now);
            self.clicks += 1;
            if self.clicks < 3 {
                return;
            }
            self.start = Some(now);
        }
        self.released = Some(now);
        self.burst(now, true);
    }

    fn scale(&self, now: Instant) -> f32 {
        if self.down
            && let Some(press) = self.pressed
        {
            let t = (now.duration_since(press).as_secs_f32() / 0.105).min(1.);
            return 1. - 0.13 * t * (2. - t);
        }
        if let Some(release) = self.released {
            let t = now.duration_since(release).as_secs_f32() / 0.36;
            if t < 1. {
                return 1. - 0.13 * (1. - t) * (1. - t) * (8. * t).cos();
            }
        }
        1.
    }

    pub(super) fn animate(&mut self, now: Instant, hit: Rect) -> Rect {
        self.running = true;
        self.painted = Some(now);
        let k = (1. - self.scale(now)) / 2.;
        let dx = (hit.r - hit.l) * k;
        let dy = (hit.b - hit.t) * k;
        Rect {
            l: hit.l + dx,
            t: hit.t + dy,
            r: hit.r - dx,
            b: hit.b - dy,
        }
    }

    pub(super) fn paint(&self, api: Painter, ctx: Context, r: Rect, hit: Rect, dark: bool) {
        let (Some(now), Some(start)) = (self.painted, self.start) else {
            return;
        };
        let sx = (r.r - r.l) / 294.;
        let sy = (r.b - r.t) / 174.;
        if sx <= 0. || sy <= 0. {
            return;
        }
        let (mint, gold) = if dark {
            (ink(0x78f5d3), ink(0xffdb89))
        } else {
            (ink(0x087b75), ink(0xba6810))
        };
        let elapsed = now.duration_since(start).as_secs_f32();
        for (i, c) in CURVES.iter().enumerate() {
            let phase = (elapsed / (3.2 + 0.19 * (i % 3) as f32) + 0.31 * i as f32) % 1.4;
            if phase > 1.24 {
                continue;
            }
            let mut path = [Point::default(); 16];
            for (j, p) in path.iter_mut().enumerate() {
                let t = (phase - 0.24 + 0.016 * j as f32).clamp(0., 1.);
                let a = 1. - t;
                let cubic = |k: usize| {
                    a * a * a * c[k]
                        + 3. * a * a * t * c[k + 2]
                        + 3. * a * t * t * c[k + 4]
                        + t * t * t * c[k + 6]
                };
                *p = Point {
                    x: r.l + sx * cubic(0),
                    y: r.t + sy * cubic(1),
                };
            }
            for j in 0..3 {
                let color = Color {
                    a: 0.14 + 0.18 * j as f32,
                    ..mint
                };
                unsafe {
                    (api.line)(ctx, path[j * 5..].as_ptr(), 6, color, 1.4, 0);
                }
            }
        }
        let star = |x: f32, y: f32, size: f32, color: Color| {
            if x - size < r.l || x + size > r.r || y - size < r.t || y + size > r.b || size < 0.5 {
                return;
            }
            for f in [0.23, 1.] {
                let a = size * f;
                let b = size * (1.23 - f);
                let pts = [
                    Point { x: x - a, y },
                    Point { x, y: y - b },
                    Point { x: x + a, y },
                    Point { x, y: y + b },
                ];
                unsafe {
                    (api.quad)(ctx, pts.as_ptr(), color);
                }
            }
        };
        for (i, (x, y)) in [(92., 75.), (229., 39.), (87.5, 142.)]
            .into_iter()
            .enumerate()
        {
            let t = 0.5 + 0.5 * (3.3 * elapsed + i as f32 * 2.1).sin();
            let base = if i == 1 { gold } else { mint };
            star(
                r.l + x * sx,
                r.t + y * sy,
                3. + 4. * t,
                Color {
                    a: 0.26 + 0.65 * t,
                    ..base
                },
            );
        }
        let cx = (hit.l + hit.r) * 0.5;
        let cy = (hit.t + hit.b) * 0.5;
        for (i, burst) in self.bursts.iter().enumerate() {
            let Some((at, release)) = *burst else {
                continue;
            };
            let t = now.duration_since(at).as_secs_f32() / 0.68;
            if t >= 1. {
                continue;
            }
            let (n, reach) = if release { (12, 76.) } else { (8, 48.) };
            for j in 0..n {
                let angle = std::f32::consts::TAU * j as f32 / n as f32 + i as f32 * 0.7;
                let dist = 36. + (reach + (j % 3) as f32 * 7.) * t * (2. - t);
                let (sin, cos) = angle.sin_cos();
                let base = if j % 3 == 1 { mint } else { gold };
                let color = Color {
                    a: 1. - t * t,
                    ..base
                };
                star(
                    cx + cos * dist,
                    cy + sin * dist * 0.68 - 7. * t,
                    (4 + j % 4) as f32 * color.a,
                    color,
                );
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn three_completed_clicks_unlock_the_logo() {
        let mut roll = Roll::default();
        let mut now = Instant::now();
        for i in 0..3 {
            roll.press(now);
            roll.release(now, i != 2);
            now += Duration::from_millis(120);
        }
        assert!(!roll.unlocked());
        for i in 0..3 {
            roll.press(now);
            roll.release(now, true);
            assert_eq!(roll.unlocked(), i == 2);
            now += Duration::from_millis(130);
        }
        roll.press(now);
        now += Duration::from_millis(180);
        assert_eq!(roll.scale(now), 0.87);
        roll.release(now, true);
        assert!(roll.scale(now + Duration::from_millis(140)) > 1.);
        assert_eq!(roll.scale(now + Duration::from_millis(360)), 1.);
        assert_eq!(roll.bursts.iter().flatten().count(), 3);
    }
}
