//! Retain the four silhouettes as runs and sample a shared gradient.
//! Moving the glint never touches the selection ring or text labels.
use super::{Context, Painter, Rect};
use std::time::Instant;

const WIDTH: usize = 260;
const HEIGHT: usize = 100;
const RADIUS: i32 = 94;
const ORIGIN: i32 = (WIDTH + HEIGHT / 3) as i32 + RADIUS;
const END: i32 = ORIGIN + 310 + 45;
const PERIOD_MS: u128 = 2600;

#[derive(Default)]
pub(super) struct Preview {
    started: Option<Instant>,
    beam: i32,
    renderer: Option<Renderer>,
}

struct Run {
    at: usize,
    beam: usize,
    width: usize,
    tone: usize,
}
struct Renderer {
    dark: bool,
    colors: [Vec<u32>; 3],
    runs: [Vec<Run>; 4],
    pixels: Vec<u32>,
}

fn silhouette(mode: usize) -> Vec<Run> {
    let mut runs = Vec::new();
    let mut block = |x: usize, y: usize, w: usize, h: usize, r: usize, tone: usize| {
        let (x, y, w, h, r) = (2 * x, 2 * y, 2 * w, 2 * h, 2 * r);
        for row in 0..h {
            let dy = (2 * r - 1).saturating_sub(2 * row.min(h - 1 - row));
            let inset = (0..r)
                .find(|i| {
                    let dx = 2 * r - 1 - 2 * i;
                    dx * dx + dy * dy <= 4 * r * r
                })
                .unwrap_or(r);
            let left = x + inset;
            runs.push(Run {
                at: (y + row) * WIDTH + left,
                beam: left + (y + row) / 3,
                width: w - 2 * inset,
                tone,
            });
        }
    };
    match mode {
        0 | 1 => {
            for (i, n) in [46, 36, 52, 41].into_iter().enumerate() {
                let y = 3 + i * 12;
                block(4, y, 8, 8, 2, 1);
                if mode == 0 {
                    block(17, y + 2, n, 4, 2, 0);
                    block(77, y + 2, 17, 4, 2, 2);
                    block(102, y + 2, 23, 4, 2, 2);
                } else {
                    block(17, y + 2, n * 2, 4, 2, 0);
                }
            }
        }
        2 => {
            for i in 0..8 {
                let (x, y) = (8 + 32 * (i % 4), 1 + 26 * (i / 4));
                block(x, y, 17, 15, 3, 1 - (i % 3) / 2);
                block(x - 2, y + 18, 21, 3, 1, 2);
            }
        }
        _ => {
            for i in 0..3 {
                let x = 5 + i * 44;
                block(x, 4, 32, 31, 5, 1 - i % 2);
                block(x + 1, 40, 30, 4, 2, 2);
            }
        }
    }
    runs
}

fn palette(dark: bool) -> [Vec<u32>; 3] {
    let (base, target) = if dark {
        (
            [[142, 133, 124], [213, 153, 91], [106, 100, 94]],
            [255, 244, 221],
        )
    } else {
        (
            [[174, 158, 139], [216, 149, 76], [203, 193, 180]],
            [255, 238, 213],
        )
    };
    base.map(|tone| {
        (-ORIGIN..=ORIGIN)
            .map(|d| {
                let v = if d.abs() < RADIUS {
                    0.35 * (1. + (std::f64::consts::PI * f64::from(d) / f64::from(RADIUS)).cos())
                } else {
                    0.
                };
                let mut pixel = 0xff000000;
                for (i, b) in tone.into_iter().enumerate() {
                    let c = b + (f64::from(target[i] - b) * v) as i32;
                    pixel |= (c as u32) << (8 * i);
                }
                pixel
            })
            .collect()
    })
}

impl Renderer {
    fn new(dark: bool) -> Self {
        Self {
            dark,
            colors: palette(dark),
            runs: std::array::from_fn(silhouette),
            pixels: vec![0; WIDTH * HEIGHT],
        }
    }
    fn raster(&mut self, mode: usize, beam: i32) -> &[u32] {
        let center = beam - (mode % 2) as i32 * 310 - (mode / 2) as i32 * 45;
        let offset = (ORIGIN - center.clamp(-RADIUS, ORIGIN)) as usize;
        self.pixels.fill(0);
        for r in &self.runs[mode] {
            let start = r.beam + offset;
            self.pixels[r.at..r.at + r.width]
                .copy_from_slice(&self.colors[r.tone][start..start + r.width]);
        }
        &self.pixels
    }
}

impl Preview {
    pub(super) fn open(&self) -> bool {
        self.started.is_some()
    }
    pub(super) fn advance(&mut self, now: Instant, open: bool, moving: bool) -> bool {
        if !open {
            return self.started.take().is_some();
        }
        let first = self.started.is_none();
        let elapsed = now
            .duration_since(*self.started.get_or_insert(now))
            .as_millis()
            % PERIOD_MS;
        let beam = if moving {
            ((elapsed * 960 / PERIOD_MS) as i32 - 100).clamp(-RADIUS, END)
        } else {
            -RADIUS
        };
        let changed = first || beam != self.beam;
        self.beam = beam;
        changed
    }
    pub(super) fn paint(
        &mut self,
        api: Painter,
        ctx: Context,
        rect: Rect,
        mode: usize,
        dark: bool,
    ) {
        let render = self.renderer.get_or_insert_with(|| Renderer::new(dark));
        if render.dark != dark {
            render.dark = dark;
            render.colors = palette(dark);
        }
        let pixels = render.raster(mode, self.beam);
        unsafe {
            (api.bitmap)(
                ctx,
                pixels.as_ptr().cast(),
                WIDTH as i32,
                HEIGHT as i32,
                (WIDTH * 4) as i32,
                rect,
            );
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn glint_changes_the_palette_but_not_the_silhouettes() {
        for dark in [true, false] {
            let mut renderer = Renderer::new(dark);
            for i in 0..4 {
                let before = renderer.raster(i, -RADIUS).to_vec();
                assert_eq!(before, renderer.raster(i, END));
                let lit = renderer.raster(i, 120 + (i % 2) as i32 * 310 + (i / 2) as i32 * 45);
                assert_ne!(lit, before);
                assert!(before.iter().zip(lit).all(|(a, b)| (*a == 0) == (*b == 0)));
            }
        }
    }
}
