//! Bundled renderers receive the same bounded input and output as a preview
//! package. Only the preview child invokes a renderer. No filename or host
//! callbacks are passed. Renderer IDs are not a permission granted by a manifest.
use super::Result;
#[cfg(windows)]
pub mod converter;
pub mod office;
use foldarc::plugins;
use resvg::tiny_skia::{self as sk, Transform};
use serde_json::Value;
use std::{
    io::{Cursor, Read},
    path::Path,
};

pub struct Provider {
    pub id: &'static str,
    pub name: &'static str,
    pub detail: &'static str,
    pub extensions: &'static [&'static str],
    pub option: &'static str,
    pub removed: &'static str,
    pub preview_toggle: bool,
}
pub const ITEMS: [Provider; 3] = [
    Provider {
        id: "documents",
        name: "Office 文档",
        detail: "Word · Excel · PowerPoint · Visio",
        extensions: &[
            "docx", "xlsx", "pptx", "odt", "ods", "odp", "ppt", "pps", "ppsx", "potx", "doc",
            "dotx", "xls", "xltx", "vsd", "vsdx", "xlsm", "xltm", "xlsb", "docm", "pptm",
        ],
        option: "Documents",
        removed: "DocumentsRemoved",
        preview_toggle: true,
    },
    Provider {
        id: "kicad",
        name: "KiCad",
        detail: "PCB 走线与原理图连线",
        extensions: &["kicad_pcb", "kicad_sch"],
        option: "KiCad",
        removed: "KiCadRemoved",
        preview_toggle: true,
    },
    Provider {
        id: "engineering",
        name: "工程图",
        detail: "DXF · Gerber",
        extensions: &["dxf", "gbr", "ger", "gtl", "gbl", "gto", "gbo"],
        option: "Engineering",
        removed: "EngineeringRemoved",
        preview_toggle: true,
    },
];
// A declaration is not a grant. Only an active owner can contribute a
// preference, and that preference can only restrict an existing grant.
#[derive(Clone, Copy)]
pub(super) struct PreviewControl<'a> {
    pub id: &'a str,
    pub active: bool,
    declared: bool,
}
impl<'a> PreviewControl<'a> {
    pub fn package(p: &'a plugins::Package) -> Option<Self> {
        let plugins::Extension::Preview(manifest) = &p.plugin else {
            return None;
        };
        Some(Self {
            id: p.plugin.id(),
            active: p.active(),
            declared: manifest.toggle,
        })
    }
    pub fn registered(self) -> bool {
        self.active && self.declared
    }
    pub fn renders(self, cfg: &Value) -> bool {
        self.active
            && (!self.declared
                || !cfg["MutedPreviews"]
                    .as_array()
                    .is_some_and(|ids| ids.iter().any(|id| id == self.id)))
    }
}
impl Provider {
    pub(super) fn control(&self, cfg: &Value) -> PreviewControl<'static> {
        PreviewControl {
            id: self.id,
            active: self.enabled(cfg),
            declared: self.preview_toggle,
        }
    }
    pub fn renders(&self, cfg: &Value) -> bool {
        self.control(cfg).renders(cfg)
    }
    pub fn enabled(&self, cfg: &Value) -> bool {
        cfg[self.option] == true && cfg[self.removed] != true
    }
}
#[cfg(windows)]
pub(super) fn copy_preview_options(source: &Value, destination: &mut Value) -> bool {
    let mut changed = false;
    for key in ITEMS
        .iter()
        .flat_map(|p| [p.option, p.removed])
        .chain(["MutedPreviews"])
    {
        if destination[key] != source[key] {
            destination[key] = source[key].clone();
            changed = true;
        }
    }
    changed
}
pub fn select(name: &str, cfg: &Value) -> Option<&'static str> {
    let ext = Path::new(name).extension()?.to_str()?;
    if ext.eq_ignore_ascii_case("svg") {
        return Some("svg");
    }
    ITEMS
        .iter()
        .filter(|item| item.renders(cfg))
        .flat_map(|item| item.extensions.iter().copied())
        .find(|s| s.eq_ignore_ascii_case(ext))
}
pub fn kind(ext: &str) -> Result<&'static str> {
    if ext == "svg" {
        return Ok("rgba");
    }
    let idx = ITEMS
        .iter()
        .position(|p| p.extensions.contains(&ext))
        .ok_or("未知预览格式")?;
    Ok(if idx == 0 { "text" } else { "rgba" })
}
pub fn render(ext: &str, data: &[u8]) -> Result<Vec<u8>> {
    if data.len() > plugins::CAP {
        return Err("预览输入超过上限".into());
    }
    let mode = kind(ext)?;
    let bytes = if ext == "svg" {
        svg(data)?
    } else if mode == "text" {
        document(data, ext)?
    } else {
        let source = std::str::from_utf8(data)?;
        let mut shape = Shape::default();
        match ext {
            "dxf" => shape.dxf(source),
            "kicad_pcb" | "kicad_sch" => shape.kicad(source),
            _ => shape.gerber(source),
        }
        shape.draw()?
    };
    plugins::validate(mode, &bytes)?;
    Ok(bytes)
}

fn svg(data: &[u8]) -> Result<Vec<u8>> {
    let options = resvg::usvg::Options {
        image_href_resolver: resvg::usvg::ImageHrefResolver {
            resolve_data: Box::new(|_, _, _| None),
            resolve_string: Box::new(|_, _| None),
        },
        ..Default::default()
    };
    let xml = std::str::from_utf8(data)?;
    let doc = roxmltree::Document::parse_with_options(
        xml,
        roxmltree::ParsingOptions {
            nodes_limit: 20000,
            ..Default::default()
        },
    )?;
    let tree = resvg::usvg::Tree::from_xmltree(&doc, &options)?;
    let size = tree.size();
    let scale = 512. / size.width().max(size.height());
    let w = (size.width() * scale).round().clamp(1., 512.) as u32;
    let h = (size.height() * scale).round().clamp(1., 512.) as u32;
    let mut surface = sk::Pixmap::new(w, h).ok_or("无法创建图像缓冲区")?;
    resvg::render(
        &tree,
        Transform::from_scale(scale, scale),
        &mut surface.as_mut(),
    );
    let mut out = w.to_le_bytes().to_vec();
    out.extend_from_slice(&h.to_le_bytes());
    for p in surface.pixels() {
        let p = p.demultiply();
        out.extend_from_slice(&[p.red(), p.green(), p.blue(), p.alpha()]);
    }
    Ok(out)
}

pub(super) fn document(data: &[u8], ext: &str) -> Result<Vec<u8>> {
    let mut zip = zip::ZipArchive::new(Cursor::new(data))?;
    if zip.len() > 2048 {
        return Err("文档条目过多".into());
    }
    let mut parts: Vec<_> = zip
        .file_names()
        .filter_map(|row| row.ok().map(|s| s.into_owned()))
        .filter(|p| match ext {
            "docx" | "docm" | "dotx" => *p == "word/document.xml",
            "xlsx" | "xltx" => p.starts_with("xl/worksheets/sheet") && p.ends_with(".xml"),
            "pptx" | "pptm" | "ppsx" | "potx" => {
                p.starts_with("ppt/slides/slide") && p.ends_with(".xml")
            }
            _ => *p == "content.xml",
        })
        .collect();
    parts.sort_by(|a, b| a.len().cmp(&b.len()).then_with(|| a.cmp(b)));
    let mut left = 4usize << 20;
    let mut read = |path: &str| -> Result<String> {
        let f = zip.by_name(path)?;
        if f.size() > left as u64 || f.encrypted() {
            return Err("文档预览超出限制".into());
        }
        let mut raw = String::new();
        f.take((left + 1) as u64).read_to_string(&mut raw)?;
        left = left.checked_sub(raw.len()).ok_or("文档内容过多")?;
        Ok(raw)
    };
    let opts = || roxmltree::ParsingOptions {
        nodes_limit: 80000,
        ..Default::default()
    };
    let mut shared = Vec::new();
    if matches!(ext, "xlsx" | "xltx")
        && let Ok(raw) = read("xl/sharedStrings.xml")
    {
        let doc = roxmltree::Document::parse_with_options(&raw, opts())?;
        for item in doc.descendants().filter(|e| e.tag_name().name() == "si") {
            shared.push(
                item.descendants()
                    .filter(|n| n.is_text())
                    .filter_map(|n| n.text())
                    .collect::<String>(),
            );
        }
    }
    let mut text = String::new();
    'parts: for part in parts.into_iter().take(20) {
        let raw = read(&part)?;
        let doc = roxmltree::Document::parse_with_options(&raw, opts())?;
        for n in doc.descendants().filter(|n| n.is_element()) {
            let tag = n.tag_name().name();
            if (tag == "row" || tag == "p") && !text.is_empty() {
                text.push('\n');
            }
            let segment = match tag {
                "v" if n.parent().and_then(|n| n.attribute("t")) == Some("s") => n
                    .text()
                    .and_then(|s| s.parse::<usize>().ok())
                    .and_then(|k| shared.get(k))
                    .map(String::as_str),
                "v" | "t" => n.text(),
                "p" | "span" if ext.starts_with('o') => n
                    .first_child()
                    .filter(|n| n.is_text())
                    .and_then(|n| n.text()),
                "br" => Some("\n"),
                "tab" => Some("\t"),
                _ => None,
            };
            if let Some(s) = segment {
                if text.len() + s.len() > 120000 {
                    break 'parts;
                }
                text.push_str(s);
                if matches!(ext, "xlsx" | "xltx") {
                    text.push('\t');
                }
            }
            if text.len() > 120000 {
                break 'parts;
            }
        }
        text.push('\n');
    }
    let out = text.trim();
    if out.is_empty() {
        return Err("没有可显示的文档正文".into());
    }
    Ok(out.as_bytes().to_vec())
}
type Point = (f32, f32);
#[derive(Default)]
struct Shape {
    lines: Vec<(Point, Point)>,
}
impl Shape {
    fn line(&mut self, a: Point, b: Point) {
        if self.lines.len() < 16000 && [a.0, a.1, b.0, b.1].into_iter().all(|n| n.abs() < 1e9) {
            self.lines.push((a, b));
        }
    }
    fn circle(&mut self, p: Point, r: f32, a: f32, b: f32) {
        let at = |t: f32| (p.0 + r * t.cos(), p.1 + r * t.sin());
        let end = if b < a { b + 360.0 } else { b };
        let mut prev = at(a.to_radians());
        for k in 1..=48 {
            let next = at((a + (end - a) * k as f32 / 48.).to_radians());
            self.line(prev, next);
            prev = next;
        }
    }
    fn dxf(&mut self, data: &str) {
        let mut lines = data.lines().map(str::trim);
        let mut group = Vec::new();
        while let (Some(code), Some(v)) = (lines.next(), lines.next()) {
            if code == "0" && !group.is_empty() {
                self.entity(&group);
                group.clear();
            }
            group.push((code, v));
        }
        if !group.is_empty() {
            self.entity(&group);
        }
    }
    fn entity(&mut self, pairs: &[(&str, &str)]) {
        let field = |key: &str| {
            pairs
                .iter()
                .find(|p| p.0 == key)
                .and_then(|p| p.1.parse::<f32>().ok())
        };
        let (Some(x), Some(y)) = (field("10"), field("20")) else {
            return;
        };
        match pairs[0].1 {
            "LINE" => {
                if let (Some(u), Some(v)) = (field("11"), field("21")) {
                    self.line((x, y), (u, v))
                }
            }
            "CIRCLE" | "ARC" => {
                if let Some(radius) = field("40") {
                    self.circle(
                        (x, y),
                        radius,
                        field("50").unwrap_or(0.),
                        field("51").unwrap_or(360.),
                    );
                }
            }
            "LWPOLYLINE" => {
                let mut last = None;
                let mut nx = None;
                for (key, val) in pairs {
                    match *key {
                        "10" => nx = val.parse().ok(),
                        "20" => {
                            if let (Some(u), Ok(v)) = (nx, val.parse())
                                && let Some(a) = last.replace((u, v))
                            {
                                self.line(a, (u, v));
                            }
                        }
                        _ => {}
                    }
                }
                if field("70") == Some(1.)
                    && let Some(prev) = last
                {
                    self.line(prev, (x, y));
                }
            }
            _ => {}
        }
    }
    fn kicad(&mut self, data: &str) {
        let mut point = None;
        let mut begin = None;
        let mut kind = "";
        for expr in data.split('(').skip(1) {
            let mut words = expr
                .split([')', ' ', '\n', '\r', '\t'])
                .filter(|s| !s.is_empty());
            let Some(op) = words.next() else { continue };
            if matches!(
                op,
                "segment"
                    | "gr_line"
                    | "wire"
                    | "polyline"
                    | "pts"
                    | "gr_rect"
                    | "gr_circle"
                    | "rectangle"
                    | "arc"
                    | "bus"
                    | "gr_poly"
            ) {
                point = None;
                begin = None;
                kind = op;
                continue;
            }
            if !matches!(op, "start" | "end" | "xy" | "center" | "mid") {
                continue;
            }
            let (Some(x), Some(y)) = (
                words.next().and_then(|s| s.parse::<f32>().ok()),
                words.next().and_then(|s| s.parse::<f32>().ok()),
            ) else {
                continue;
            };
            let b = (x, -y);
            if op == "start" || op == "center" {
                begin = Some(b);
                point = Some(b);
                continue;
            }
            if let Some((u, v)) = point.replace(b) {
                if matches!(kind, "gr_rect" | "rectangle") {
                    self.line((u, v), (x, v));
                    self.line((x, v), b);
                    self.line(b, (u, -y));
                    self.line((u, -y), (u, v));
                } else if kind == "gr_circle" && begin.is_some() {
                    self.circle((u, v), (x - u).hypot(-y - v), 0., 360.);
                } else {
                    self.line((u, v), b);
                }
            }
            if op == "end" {
                point = None;
                begin = None;
            }
        }
    }
    fn gerber(&mut self, data: &str) {
        let mut prev = None;
        let mut mode = 2;
        for cmd in data.split('*') {
            let cmd = cmd.trim().trim_start_matches('%');
            if !cmd.starts_with(['X', 'Y', 'G', 'D']) || cmd.starts_with("G04") {
                continue;
            }
            let val = |k: char| {
                cmd.split_once(k)
                    .and_then(|(_, v)| v.split(|c: char| c.is_ascii_alphabetic()).next())
                    .and_then(|s| s.parse::<f32>().ok())
            };
            if let Some(n) = val('D')
                && n <= 3.0
            {
                mode = n as u8;
            }
            let x = val('X');
            let y = val('Y');
            if x.is_none() && y.is_none() {
                continue;
            }
            let (a, b) = prev.unwrap_or((0., 0.));
            let p = (x.unwrap_or(a), y.unwrap_or(b));
            if mode == 1
                && let Some(from) = prev
            {
                self.line(from, p);
            }
            if mode == 3 {
                self.line(p, p);
            }
            prev = Some(p);
        }
    }
    fn draw(&self) -> Result<Vec<u8>> {
        if self.lines.is_empty() {
            return Err("找不到可显示的图元".into());
        }
        let (mut min_x, mut min_y, mut max_x, mut max_y) = (f32::MAX, f32::MAX, f32::MIN, f32::MIN);
        for &(p, q) in &self.lines {
            for (x, y) in [p, q] {
                min_x = min_x.min(x);
                max_x = max_x.max(x);
                min_y = min_y.min(y);
                max_y = max_y.max(y);
            }
        }
        let zoom = 476. / (max_x - min_x).max(max_y - min_y).max(1e-6);
        let map = |(x, y): Point| {
            (
                256. + (x - (min_x + max_x) / 2.) * zoom,
                256. - (y - (min_y + max_y) / 2.) * zoom,
            )
        };
        let mut board = sk::Pixmap::new(512, 512).ok_or("无法分配图形缓冲区")?;
        board.fill(sk::Color::from_rgba8(17, 38, 48, 255));
        let mut pen = sk::Paint::default();
        pen.set_color_rgba8(117, 222, 212, 255);
        let stroke = sk::Stroke {
            width: 1.7,
            line_cap: sk::LineCap::Round,
            ..Default::default()
        };
        for batch in self.lines.chunks(256) {
            let mut path = sk::PathBuilder::new();
            for &(a, b) in batch {
                let (x, y) = map(a);
                let (u, v) = map(b);
                path.move_to(x, y);
                if a == b {
                    path.line_to(u + 1., v);
                } else {
                    path.line_to(u, v);
                }
            }
            if let Some(p) = path.finish() {
                board.stroke_path(&p, &pen, &stroke, Transform::identity(), None);
            }
        }
        let mut result = 512u32.to_le_bytes().repeat(2);
        result.extend_from_slice(board.data());
        Ok(result)
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn reads_only_document_parts() -> Result<()> {
        use std::io::Write;
        for (ext, part, xml, expected) in [
            (
                "docx",
                "word/document.xml",
                "<p><t>报告 &amp; 附表</t></p>",
                "报告 & 附表",
            ),
            (
                "xlsx",
                "xl/worksheets/sheet1.xml",
                r#"<row><c t="s"><v>0</v></c><c><v>42</v></c></row>"#,
                "数值\t42",
            ),
            (
                "pptx",
                "ppt/slides/slide1.xml",
                "<p><t>演示</t></p>",
                "演示",
            ),
            ("odt", "content.xml", "<p>文档</p>", "文档"),
        ] {
            let mut z = zip::ZipWriter::new(Cursor::new(Vec::new()));
            for (path, text) in [
                (part, xml),
                ("xl/sharedStrings.xml", "<si><t>数值</t></si>"),
                ("private.xml", "<t>ignore</t>"),
            ] {
                z.start_file(path, zip::write::SimpleFileOptions::default())?;
                z.write_all(text.as_bytes())?;
            }
            let bytes = z.finish()?.into_inner();
            assert_eq!(render(ext, &bytes)?, expected.as_bytes());
        }
        assert!(render("docx", b"bad input").is_err());
        Ok(())
    }
    #[test]
    fn real_geometry_and_invalid_input() -> Result<()> {
        for (ext, input) in [
            ("gbr", "X0Y0D02*X900Y900D01*"),
            ("dxf", "0\nLINE\n10\n1\n20\n2\n11\n9\n21\n8"),
            ("kicad_pcb", "(segment (start 1 2) (end 9 8))"),
            ("kicad_sch", "(wire (pts (xy 1 2) (xy 4 5)))"),
        ] {
            let pixels = render(ext, input.as_bytes())?;
            assert!(pixels[8..].as_chunks::<4>().0.iter().any(|p| p[0] > 60));
            assert!(render(ext, b"not a drawing").is_err());
        }
        Ok(())
    }
}
