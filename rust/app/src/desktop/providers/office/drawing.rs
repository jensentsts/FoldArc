//! A single bounded page. Text and paths stay resolution independent until
//! the native paint device is known. Never send external file references.
use super::{Page, Result};
use base64::{Engine, engine::general_purpose::STANDARD};
use serde_json::{Value, json};
pub(super) struct Canvas {
    pub(super) w: i32,
    pub(super) h: i32,
    pub(super) painted: bool,
    pub(super) color: u32,
    ops: Vec<Value>,
    budget: usize,
}
impl Canvas {
    pub(super) fn new(w: i32, h: i32) -> Result<Self> {
        if w < 1 || h < 1 {
            return Err("无效页面尺寸".into());
        }
        Ok(Self {
            w: w.min(1600),
            h: h.min(1600),
            painted: false,
            color: 0x402d1c,
            ops: Vec::new(),
            budget: 4 << 20,
        })
    }
    fn reserve(&mut self, n: usize) -> bool {
        if n > self.budget || self.ops.len() >= 12000 {
            return false;
        }
        self.budget -= n;
        true
    }
    pub(super) fn fill(&mut self, rect: [i32; 4], color: u32) {
        if self.reserve(48) {
            self.ops.push(json!(["fill", rect, color]));
        }
    }
    pub(super) fn text(&mut self, rect: [i32; 4], s: &str, size: i32, single: bool) {
        if s.trim().is_empty() || !self.reserve(s.len() + 64) {
            return;
        }
        self.painted = true;
        self.ops
            .push(json!(["text", rect, self.color, size, single, s]));
    }
    pub(super) fn image(&mut self, rect: [i32; 4], data: &[u8]) -> Result<()> {
        if !self.reserve(data.len() + 48) {
            return Err("嵌入图像过大".into());
        }
        self.painted = true;
        self.ops.push(json!(["image", rect, STANDARD.encode(data)]));
        Ok(())
    }
    pub(super) fn stroke(&mut self, rect: [i32; 4], color: u32) {
        if self.reserve(48) {
            self.painted = true;
            self.ops.push(json!(["line", rect, color]));
        }
    }
    pub(super) fn line(&mut self, x: i32, y: i32, r: i32, b: i32) {
        self.stroke([x, y, r, b], self.color);
    }
    pub(super) fn finish(self, count: usize) -> Result<Page> {
        if !self.painted {
            return Err("没有可显示的文档正文".into());
        }
        Ok(Page {
            w: self.w as u32,
            h: self.h as u32,
            count: count as u32,
            ops: self.ops,
            sheet: String::new(),
        })
    }
}
