//! Approximate OOXML page layout. Runs only in the bounded preview guest.
//! No Office automation, external links, macro execution or disk extraction.
use super::Result;
use roxmltree::{Document, Node};
use std::{
    collections::{BTreeMap, HashMap},
    io::{Cursor, Read},
    ptr::null_mut,
};
use windows_sys::Win32::{Foundation::RECT, Graphics::Gdi::*};

pub fn kind(ext: &str) -> Option<u8> {
    match ext {
        "pptx" | "ppsx" | "potx" => Some(1),
        "xlsx" | "xltx" => Some(2),
        "vsdx" => Some(3),
        _ => None,
    }
}
struct Parts<'a> {
    zip: zip::ZipArchive<Cursor<&'a [u8]>>,
    left: usize,
}
impl Parts<'_> {
    fn read(&mut self, key: &str) -> Result<Vec<u8>> {
        let f = self.zip.by_name(key)?;
        if f.encrypted() || f.size() > self.left.min(4 << 20) as u64 {
            return Err("文档预览超出限制".into());
        }
        let mut data = Vec::new();
        f.take((self.left.min(4 << 20) + 1) as u64)
            .read_to_end(&mut data)?;
        self.left = self
            .left
            .checked_sub(data.len())
            .ok_or("文档预览超出限制")?;
        Ok(data)
    }
    fn xml(&mut self, key: &str) -> Result<String> {
        Ok(String::from_utf8(self.read(key)?)?)
    }
    fn links(&mut self, part: &str) -> HashMap<String, String> {
        let mut out = HashMap::new();
        let Some((dir, file)) = part.rsplit_once('/') else {
            return out;
        };
        let Ok(raw) = self.xml(&format!("{dir}/_rels/{file}.rels")) else {
            return out;
        };
        let Ok(doc) = parse(&raw) else { return out };
        for link in doc
            .descendants()
            .filter(|n| n.tag_name().name() == "Relationship")
            .take(2048)
        {
            let (Some(id), Some(target)) = (link.attribute("Id"), link.attribute("Target")) else {
                continue;
            };
            if link.attribute("TargetMode") == Some("External")
                || target.len() > 512
                || id.len() > 256
                || target.contains(['\\', ':'])
            {
                continue;
            }
            let mut components: Vec<_> = if target.starts_with('/') {
                vec![]
            } else {
                dir.split('/').collect()
            };
            for component in target.split('/') {
                match component {
                    "" | "." => {}
                    ".." => {
                        components.pop();
                    }
                    _ => components.push(component),
                }
            }
            out.insert(id.to_string(), components.join("/"));
        }
        out
    }
}
fn parse(raw: &str) -> Result<Document<'_>> {
    Ok(Document::parse_with_options(
        raw,
        roxmltree::ParsingOptions {
            nodes_limit: 80000,
            ..Default::default()
        },
    )?)
}
fn string(n: Node<'_, '_>, limit: usize) -> String {
    n.descendants()
        .filter(|e| e.is_text())
        .filter_map(|e| e.text())
        .flat_map(str::chars)
        .take(limit)
        .collect()
}
fn number(n: Node<'_, '_>, key: &str) -> Option<f64> {
    n.attribute(key)?
        .parse::<f64>()
        .ok()
        .filter(|v| v.is_finite() && v.abs() < 1e10)
}
pub struct Page {
    pub w: u32,
    pub h: u32,
    pub count: u32,
    pub pixels: Vec<u8>,
    pub sheet: String,
}
pub fn render(kind: u8, bytes: &[u8], page: u32) -> Result<Page> {
    if page == 0 || bytes.len() > foldarc::plugins::CAP {
        return Err("无效页面".into());
    }
    let mut parts = Parts {
        zip: zip::ZipArchive::new(Cursor::new(bytes))?,
        left: 8 << 20,
    };
    if parts.zip.len() > 2048 {
        return Err("文档条目过多".into());
    }
    let (prefix, manifest) = match kind {
        1 => ("ppt/slides/slide", "ppt/presentation.xml"),
        2 => ("xl/worksheets/sheet", "xl/workbook.xml"),
        3 => ("visio/pages/page", "visio/pages/pages.xml"),
        _ => return Err("未知预览格式".into()),
    };
    let mut names: Vec<_> = parts
        .zip
        .file_names()
        .filter_map(|row| {
            let name = row.ok()?;
            let n = name
                .strip_prefix(prefix)?
                .strip_suffix(".xml")?
                .parse::<u32>()
                .ok()?;
            Some((n, name.into_owned()))
        })
        .collect();
    names.sort_unstable();
    if names.is_empty() || names.len() > 512 {
        return Err("无效页面".into());
    }
    let mut pages: Vec<_> = names
        .into_iter()
        .map(|(_, name)| (name, String::new()))
        .collect();
    let mut size = (12192000., 6858000.);
    let links = parts.links(manifest);
    if let Ok(raw) = parts.xml(manifest)
        && let Ok(doc) = parse(&raw)
    {
        let mut order = Vec::new();
        for n in doc.descendants().filter(|n| n.is_element()) {
            if n.tag_name().name() == "sldSz"
                && let (Some(w), Some(h)) = (number(n, "cx"), number(n, "cy"))
                && w > 0.
                && h > 0.
            {
                size = (w, h)
            }
            if matches!(n.tag_name().name(), "sldId" | "sheet" | "Rel")
                && let Some(name) = n
                    .attributes()
                    .filter(|a| a.name() == "id")
                    .find_map(|a| links.get(a.value()))
                && pages.iter().any(|(s, _)| s == name)
            {
                order.push((
                    name.clone(),
                    n.attribute("name")
                        .unwrap_or("")
                        .chars()
                        .take(100)
                        .collect(),
                ));
                if order.len() > pages.len() {
                    break;
                }
            }
        }
        if !order.is_empty() && order.len() <= pages.len() {
            pages = order
        }
    }
    if kind == 2 {
        return sheets(&mut parts, &pages, page);
    }
    let (part, _) = pages.get(page as usize - 1).ok_or("无效页面")?;
    let raw = parts.xml(part)?;
    let doc = parse(&raw)?;
    let canvas = if kind == 1 {
        slide(&mut parts, part, &doc, size)?
    } else {
        visio(&doc)?
    };
    canvas.finish(pages.len())
}

struct Canvas {
    dc: HDC,
    bmp: HBITMAP,
    original: HGDIOBJ,
    bits: *mut u8,
    w: i32,
    h: i32,
    painted: bool,
}
impl Drop for Canvas {
    fn drop(&mut self) {
        // SAFETY: the DC and bitmap are exclusively owned by this guest page.
        unsafe {
            SelectObject(self.dc, self.original);
            DeleteObject(self.bmp);
            DeleteDC(self.dc);
        }
    }
}
fn bitmap_info(w: i32, h: i32) -> BITMAPINFO {
    BITMAPINFO {
        bmiHeader: BITMAPINFOHEADER {
            biSize: size_of::<BITMAPINFOHEADER>() as u32,
            biWidth: w,
            biHeight: -h,
            biPlanes: 1,
            biBitCount: 32,
            biCompression: BI_RGB,
            ..Default::default()
        },
        ..Default::default()
    }
}
impl Canvas {
    fn new(w: i32, h: i32) -> Result<Self> {
        let (w, h) = (w.clamp(1, 1600), h.clamp(1, 1600));
        // SAFETY: a 32-bit top-down DIB has exactly w*h*4 bytes, no row padding.
        unsafe {
            let dc = CreateCompatibleDC(null_mut());
            if dc.is_null() {
                return Err("无法创建图像缓冲区".into());
            }
            let mut bits = null_mut();
            let bmp = CreateDIBSection(
                dc,
                &bitmap_info(w, h),
                DIB_RGB_COLORS,
                &mut bits,
                null_mut(),
                0,
            );
            let original = if bmp.is_null() {
                null_mut()
            } else {
                SelectObject(dc, bmp)
            };
            if bits.is_null() || original.is_null() || original as isize == -1 {
                DeleteDC(dc);
                DeleteObject(bmp);
                return Err("无法创建图像缓冲区".into());
            }
            SetBkMode(dc, TRANSPARENT as i32);
            SetTextColor(dc, 0x402d1c);
            let c = Self {
                dc,
                bmp,
                original,
                bits: bits.cast(),
                w,
                h,
                painted: false,
            };
            c.fill([0, 0, w, h], 0xffffff);
            Ok(c)
        }
    }
    fn fill(&self, [left, top, right, bottom]: [i32; 4], color: u32) {
        unsafe {
            let brush = CreateSolidBrush(color);
            if !brush.is_null() {
                FillRect(
                    self.dc,
                    &RECT {
                        left,
                        top,
                        right,
                        bottom,
                    },
                    brush,
                );
                DeleteObject(brush);
            }
        }
    }
    fn text(&mut self, [left, top, right, bottom]: [i32; 4], s: &str, size: i32, single: bool) {
        if s.trim().is_empty()
            || left >= right
            || top >= bottom
            || left >= self.w
            || top >= self.h
            || bottom < 0
            || right < 0
        {
            return;
        }
        let words: Vec<u16> = s.encode_utf16().take(2048).collect();
        let flags = if single {
            DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS
        } else {
            DT_WORDBREAK | DT_EDITCONTROL
        };
        unsafe {
            let font = CreateFontW(
                -size.clamp(10, 90),
                0,
                0,
                0,
                400,
                0,
                0,
                0,
                1,
                0,
                0,
                4,
                0,
                windows_sys::core::w!("Microsoft YaHei UI"),
            );
            let old = if font.is_null() {
                null_mut()
            } else {
                SelectObject(self.dc, font)
            };
            let mut r = RECT {
                left,
                top,
                right,
                bottom,
            };
            self.painted |= DrawTextW(
                self.dc,
                words.as_ptr(),
                words.len() as i32,
                &mut r,
                flags | DT_NOPREFIX,
            ) > 0;
            if !old.is_null() {
                SelectObject(self.dc, old);
            }
            if !font.is_null() {
                DeleteObject(font);
            }
        }
    }
    fn image(&mut self, rect: [i32; 4], data: &[u8]) -> Result<()> {
        let mut reader = image::ImageReader::new(Cursor::new(data)).with_guessed_format()?;
        if !matches!(
            reader.format(),
            Some(image::ImageFormat::Png | image::ImageFormat::Jpeg)
        ) {
            return Err("无效图像".into());
        }
        let mut limits = image::Limits::default();
        limits.max_alloc = Some(32 << 20);
        limits.max_image_width = Some(4096);
        limits.max_image_height = Some(4096);
        reader.limits(limits);
        let mut img = reader.decode()?.into_rgba8();
        for p in img.pixels_mut() {
            let a = p[3] as u32;
            for channel in &mut p.0[..3] {
                *channel = ((u32::from(*channel) * a + 255 * (255 - a)) / 255) as u8
            }
            p.0.swap(0, 2);
        }
        let (w, h) = (img.width() as i32, img.height() as i32);
        let [x, y, r, b] = rect;
        unsafe {
            SetStretchBltMode(self.dc, HALFTONE);
            self.painted |= StretchDIBits(
                self.dc,
                x,
                y,
                r - x,
                b - y,
                0,
                0,
                w,
                h,
                img.as_ptr().cast(),
                &bitmap_info(w, h),
                DIB_RGB_COLORS,
                SRCCOPY,
            ) > 0;
        }
        Ok(())
    }
    fn finish(self, count: usize) -> Result<Page> {
        if !self.painted {
            return Err("没有可显示的文档正文".into());
        }
        // SAFETY: flush all GDI writers before reading the selected DIB.
        let mut out = unsafe {
            GdiFlush();
            std::slice::from_raw_parts(self.bits, (self.w * self.h * 4) as usize).to_vec()
        };
        for pixel in out.as_chunks_mut::<4>().0 {
            pixel[3] = 255;
        }
        Ok(Page {
            w: self.w as u32,
            h: self.h as u32,
            count: count as u32,
            pixels: out,
            sheet: String::new(),
        })
    }
}

fn slide(
    parts: &mut Parts<'_>,
    part: &str,
    doc: &Document<'_>,
    (w, h): (f64, f64),
) -> Result<Canvas> {
    let scale = 1600. / w.max(h);
    let mut c = Canvas::new((w * scale).round() as i32, (h * scale).round() as i32)?;
    let links = parts.links(part);
    let coord = |n: Node<'_, '_>, key: &str| {
        (number(n, key).unwrap_or(0.) * scale).clamp(-5000., 5000.) as i32
    };
    let mut fallback = 32;
    let mut pictures = 0;
    for shape in doc
        .descendants()
        .filter(|n| matches!(n.tag_name().name(), "sp" | "pic" | "graphicFrame" | "cxnSp"))
        .take(512)
    {
        let mut offset = (32, fallback);
        let mut extent = (c.w - 64, 90);
        let mut positioned = false;
        if let Some(xfrm) = shape.descendants().find(|n| n.tag_name().name() == "xfrm")
            && let Some(off) = xfrm.children().find(|n| n.tag_name().name() == "off")
            && let Some(ext) = xfrm.children().find(|n| n.tag_name().name() == "ext")
        {
            offset = (coord(off, "x"), coord(off, "y"));
            extent = (coord(ext, "cx"), coord(ext, "cy"));
            positioned = true;
        }
        let (x, y) = offset;
        let (dx, dy) = extent;
        if shape.tag_name().name() == "cxnSp" {
            c.line(x, y, x + dx, y + dy);
            continue;
        }
        if dx < 1 || dy < 1 || x >= c.w || y >= c.h || x + dx <= 0 || y + dy <= 0 {
            continue;
        }
        let rect = [x, y, x + dx, y + dy];
        if let Some(rgb) = shape
            .children()
            .find(|n| n.tag_name().name() == "spPr")
            .and_then(|n| n.children().find(|n| n.tag_name().name() == "solidFill"))
            .and_then(|n| n.children().find(|n| n.tag_name().name() == "srgbClr"))
            .and_then(|n| n.attribute("val"))
            .filter(|v| v.len() == 6)
            .and_then(|v| u32::from_str_radix(v, 16).ok())
        {
            let color = rgb.swap_bytes() >> 8;
            c.fill(rect, color);
            c.painted = true;
            let light = ((rgb >> 16) * 299 + ((rgb >> 8) & 255) * 587 + (rgb & 255) * 114) > 127500;
            unsafe {
                SetTextColor(c.dc, if light { 0x402d1c } else { 0xffffff });
            }
        } else {
            unsafe {
                SetTextColor(c.dc, 0x402d1c);
            }
        }
        if pictures < 32
            && let Some(link) = shape
                .descendants()
                .find(|n| n.tag_name().name() == "blip")
                .and_then(|n| n.attributes().find(|a| a.name() == "embed"))
                .and_then(|a| links.get(a.value()))
                .filter(|v| v.starts_with("ppt/media/"))
        {
            pictures += 1;
            if let Ok(data) = parts.read(link) {
                let _ = c.image(rect, &data);
            }
        }
        let mut text = String::new();
        for n in shape.descendants().filter(|n| n.is_element()) {
            match n.tag_name().name() {
                "p" | "br" if !text.is_empty() => text.push('\n'),
                "t" => text.extend(n.text().unwrap_or("").chars().take(2048)),
                _ => {}
            }
            if text.len() > 4096 {
                break;
            }
        }
        let size = shape
            .descendants()
            .find_map(|n| {
                if matches!(n.tag_name().name(), "rPr" | "defRPr") {
                    number(n, "sz")
                } else {
                    None
                }
            })
            .map(|v| (v * 127. * scale) as i32)
            .unwrap_or_else(|| {
                if shape
                    .descendants()
                    .any(|n| matches!(n.attribute("type"), Some("title" | "ctrTitle")))
                {
                    55
                } else {
                    30
                }
            });
        c.text(
            [x + 5, y + 3, x + dx - 4, y + dy],
            &text,
            size.min(dy - 3),
            false,
        );
        if !positioned {
            fallback += dy + 8
        }
    }
    Ok(c)
}
impl Canvas {
    fn line(&mut self, x: i32, y: i32, r: i32, b: i32) {
        unsafe {
            MoveToEx(self.dc, x, y, null_mut());
            self.painted |= LineTo(self.dc, r, b) != 0;
        }
    }
}
fn cell_ref(s: &str) -> Option<(usize, usize)> {
    let at = s.find(|b: char| b.is_ascii_digit())?;
    let (letters, row) = s.split_at(at);
    if letters.is_empty() || letters.len() > 3 || !letters.bytes().all(|b| b.is_ascii_uppercase()) {
        return None;
    }
    let col = letters
        .bytes()
        .fold(0usize, |v, c| v * 26 + (c - b'A' + 1) as usize);
    let row: usize = row.parse().ok()?;
    if col > 16384 || !(1..=1048576).contains(&row) {
        return None;
    }
    Some((col - 1, row - 1))
}
fn column(mut n: usize) -> String {
    let mut s = String::new();
    loop {
        s.insert(0, (b'A' + (n % 26) as u8) as char);
        if n < 26 {
            break;
        }
        n = n / 26 - 1;
    }
    s
}
fn sheets(parts: &mut Parts<'_>, pages: &[(String, String)], page: u32) -> Result<Page> {
    const ROWS: usize = 22;
    const COLS: usize = 4;
    let shared = if let Ok(raw) = parts.xml("xl/sharedStrings.xml") {
        parse(&raw)?
            .descendants()
            .filter(|n| n.tag_name().name() == "si")
            .take(40000)
            .map(|n| string(n, 180))
            .collect::<Vec<_>>()
    } else {
        vec![]
    };
    let mut count = 0;
    let mut canvas = None;
    let mut remaining = 40000usize;
    for (i, (name, title)) in pages.iter().enumerate() {
        let raw = parts.xml(name)?;
        let doc = parse(&raw)?;
        let mut tiles = BTreeMap::new();
        for cell in doc.descendants().filter(|n| n.tag_name().name() == "c") {
            remaining = remaining.checked_sub(1).ok_or("文档内容过多")?;
            let Some((x, y)) = cell.attribute("r").and_then(cell_ref) else {
                continue;
            };
            let value = cell
                .children()
                .find(|n| matches!(n.tag_name().name(), "v" | "is"))
                .map(|n| string(n, 180))
                .unwrap_or_default();
            let value = if cell.attribute("t") == Some("s") {
                value
                    .parse::<usize>()
                    .ok()
                    .and_then(|v| shared.get(v))
                    .cloned()
                    .unwrap_or_default()
            } else {
                value
            };
            if value.is_empty() {
                continue;
            }
            tiles
                .entry((y / ROWS, x / COLS))
                .or_insert_with(Vec::new)
                .push((x % COLS, y % ROWS, value));
        }
        for ((row, col), cells) in tiles {
            count += 1;
            if count != page as usize {
                continue;
            }
            const GUTTER: i32 = 72;
            const CW: i32 = 228;
            const CH: i32 = 43;
            let w = GUTTER + CW * COLS as i32;
            let h = CH * (ROWS as i32 + 1);
            let mut c = Canvas::new(w, h)?;
            let label = if title.trim().is_empty() {
                format!("Sheet {}", i + 1)
            } else {
                title.trim().to_owned()
            };
            // The header covers (0,0). Leave one pixel between cells and
            // never add a gutter outside the row and column headings.
            c.fill([0, 0, w, h], 0xe9ded4);
            for y in 0..=ROWS {
                for x in 0..=COLS {
                    let left = if x == 0 {
                        0
                    } else {
                        GUTTER + (x as i32 - 1) * CW
                    };
                    let right = GUTTER + x as i32 * CW - i32::from(x < COLS);
                    let top = y as i32 * CH;
                    let bottom = top + CH - i32::from(y < ROWS);
                    let header = x == 0 || y == 0;
                    c.fill(
                        [left, top, right, bottom],
                        if header { 0xfaf2ea } else { 0xffffff },
                    );
                    if header && (x != 0 || y != 0) {
                        let value = if y == 0 {
                            column(col * COLS + x - 1)
                        } else {
                            (row * ROWS + y).to_string()
                        };
                        c.text([left + 7, top, right - 2, bottom], &value, 23, true);
                    }
                }
            }
            for (x, y, value) in cells {
                let left = GUTTER + x as i32 * CW;
                let top = (y as i32 + 1) * CH;
                c.text(
                    [left + 7, top, left + CW - 7, top + CH - 1],
                    &value,
                    23,
                    true,
                );
            }
            canvas = Some((c, label));
        }
    }
    let (canvas, sheet) = canvas.ok_or("无效页面")?;
    let mut output = canvas.finish(count)?;
    output.sheet = sheet;
    Ok(output)
}
fn visio(doc: &Document<'_>) -> Result<Canvas> {
    let mut shapes = Vec::new();
    let mut bounds = [
        f64::INFINITY,
        f64::INFINITY,
        f64::NEG_INFINITY,
        f64::NEG_INFINITY,
    ];
    for shape in doc
        .descendants()
        .filter(|n| n.tag_name().name() == "Shape")
        .take(1500)
    {
        let prop = |key: &str| {
            shape
                .children()
                .find(|n| n.tag_name().name() == "Cell" && n.attribute("N") == Some(key))
                .and_then(|n| number(n, "V"))
        };
        let (line, x, y, r, b) = if let (Some(x), Some(y), Some(r), Some(b)) =
            (prop("BeginX"), prop("BeginY"), prop("EndX"), prop("EndY"))
        {
            (true, x, y, r, b)
        } else if let (Some(x), Some(y), Some(w), Some(h)) =
            (prop("PinX"), prop("PinY"), prop("Width"), prop("Height"))
        {
            (false, x - w / 2., y + h / 2., x + w / 2., y - h / 2.)
        } else {
            continue;
        };
        bounds[0] = bounds[0].min(x.min(r));
        bounds[1] = bounds[1].min(y.min(b));
        bounds[2] = bounds[2].max(x.max(r));
        bounds[3] = bounds[3].max(y.max(b));
        let text = shape
            .children()
            .find(|n| n.tag_name().name() == "Text")
            .map(|n| string(n, 300))
            .unwrap_or_default();
        shapes.push((line, x, y, r, b, text));
    }
    if shapes.is_empty() {
        return Err("无效页面".into());
    }
    let [l, t, r, b] = bounds;
    let scale = (1520. / (r - l).max(0.001)).min(1120. / (b - t).max(0.001));
    let mut c = Canvas::new(80 + ((r - l) * scale) as i32, 80 + ((b - t) * scale) as i32)?;
    let px = |v: f64| 40 + ((v - l) * scale) as i32;
    let py = |v: f64| 40 + ((b - v) * scale) as i32;
    for (line, x, y, r, b, text) in shapes {
        let [x, y, r, b] = [px(x), py(y), px(r), py(b)];
        if line {
            c.line(x, y, r, b)
        } else {
            c.fill([x, y, r, b], 0x986638);
            c.fill([x + 2, y + 2, r - 2, b - 2], 0xfdf6ee);
            c.painted = true;
            c.text(
                [x + 6, y + 4, r - 5, b - 4],
                &text,
                22.min(b - y - 8),
                false,
            );
        }
    }
    Ok(c)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Write;
    fn fixture(files: &[(&str, &str)]) -> Result<Vec<u8>> {
        let mut z = zip::ZipWriter::new(Cursor::new(Vec::new()));
        for &(part, xml) in files {
            z.start_file(part, zip::write::SimpleFileOptions::default())?;
            z.write_all(xml.as_bytes())?;
        }
        Ok(z.finish()?.into_inner())
    }
    #[test]
    fn slide_order_size_and_clipping() -> Result<()> {
        let data = fixture(&[
            (
                "ppt/presentation.xml",
                r#"<presentation xmlns:r="urn:rel"><sldSz cx="4" cy="3"/><sldId id="256" r:id="b"/><sldId id="257" r:id="a"/></presentation>"#,
            ),
            (
                "ppt/_rels/presentation.xml.rels",
                r#"<Relationships><Relationship Id="a" Target="slides/slide1.xml"/><Relationship Id="b" Target="slides/slide2.xml"/></Relationships>"#,
            ),
            (
                "ppt/slides/slide1.xml",
                r#"<sld><sp><spPr><xfrm><off x="0" y="0"/><ext cx="1" cy="1"/></xfrm><solidFill><srgbClr val="FF0000"/></solidFill></spPr></sp></sld>"#,
            ),
            (
                "ppt/slides/slide2.xml",
                r#"<sld><sp><spPr><xfrm><off x="-1" y="0"/><ext cx="3" cy="1"/></xfrm><solidFill><srgbClr val="0080FF"/></solidFill></spPr><p><t>演示文字</t></p></sp></sld>"#,
            ),
        ])?;
        let Page {
            w,
            h,
            count,
            pixels: first,
            ..
        } = render(1, &data, 1)?;
        assert_eq!((w, h, count), (1600, 1200, 2));
        assert_eq!(&first[0..4], &[255, 128, 0, 255]);
        assert_eq!(&first[800 * 4..800 * 4 + 4], &[255; 4]);
        assert_eq!(&render(1, &data, 2)?.pixels[..4], &[0, 0, 255, 255]);
        for page in [0, 3, u32::MAX] {
            assert!(render(1, &data, page).is_err());
        }
        Ok(())
    }
    #[test]
    fn regional_sheet_pages_and_visio() -> Result<()> {
        let sheet = fixture(&[
            ("xl/sharedStrings.xml", "<sst><si><t>报告</t></si></sst>"),
            (
                "xl/worksheets/sheet1.xml",
                r#"<sheet><row><c r="A1" t="s"><v>0</v></c><c r="XFD1048576"><v>123456789</v></c><c r="A0"><v>42</v></c></row></sheet>"#,
            ),
        ])?;
        let Page {
            w,
            h,
            count,
            pixels,
            sheet: label,
        } = render(2, &sheet, 1)?;
        assert_eq!(label, "Sheet 1");
        assert_eq!((w, h), (984, 989));
        assert_eq!(&pixels[..4], &[250, 242, 234, 255]);
        assert_eq!(count, 2);
        assert_eq!(pixels.len(), (w * h * 4) as usize);
        assert_ne!(pixels, render(2, &sheet, 2)?.pixels);
        assert_eq!(column(16383), "XFD");
        assert!(cell_ref("XFE1").is_none());
        let diagram = fixture(&[(
            "visio/pages/page1.xml",
            r#"<PageContents><Shape><Cell N="PinX" V="1"/><Cell N="PinY" V="1"/><Cell N="Width" V="3"/><Cell N="Height" V="2"/><Text>图形</Text></Shape></PageContents>"#,
        )])?;
        let Page {
            w,
            h,
            count,
            pixels,
            ..
        } = render(3, &diagram, 1)?;
        assert!(w <= 1600 && h <= 1600 && count == 1);
        assert!(pixels.as_chunks::<4>().0.iter().any(|p| p[0] < 230));
        Ok(())
    }
    #[test]
    fn rejects_external_resources_and_allows_text_fallback() -> Result<()> {
        let data = fixture(&[
            (
                "ppt/slides/slide1.xml",
                r#"<sld><pic><blip embed="imageId"/></pic><p><t>fallback</t></p></sld>"#,
            ),
            (
                "ppt/slides/_rels/slide1.xml.rels",
                r#"<Relationships><Relationship Id="imageId" TargetMode="External" Target="file:///example.png"/></Relationships>"#,
            ),
        ])?;
        assert!(render(1, &data, 1).is_err());
        assert_eq!(super::super::render("pptx", &data)?, b"fallback");
        assert!(render(4, &data, 1).is_err());
        assert!(render(1, &vec![0; foldarc::plugins::CAP + 1], 1).is_err());
        Ok(())
    }
}
