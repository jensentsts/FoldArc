//! Approximate OOXML page layout. Runs only in the bounded preview guest.
//! No Office automation, external links, macro execution or disk extraction.
#[cfg(unix)]
mod drawing;
#[cfg(unix)]
use drawing::Canvas;
pub mod word;
pub mod workbook;
use foldarc_core::catalog::Result;
use roxmltree::{Document, Node};
#[cfg(windows)]
use std::ptr::null_mut;
use std::{
    collections::{BTreeMap, HashMap},
    io::{Cursor, Read},
};
#[cfg(windows)]
use windows_sys::Win32::{Foundation::RECT, Graphics::Gdi::*};

pub fn kind(ext: &str) -> Option<u8> {
    match ext {
        "pptx" | "pptm" | "ppsx" | "potx" => Some(1),
        "xlsx" | "xlsm" | "xltm" | "xltx" | "xlsb" | "xls" | "ods" => Some(2),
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
    #[cfg(windows)]
    pub pixels: Vec<u8>,
    #[cfg(unix)]
    pub ops: Vec<serde_json::Value>,
    pub sheet: String,
}
pub fn render(kind: u8, bytes: &[u8], page: u32) -> Result<Page> {
    if page == 0 || bytes.len() > 32 << 20 {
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

#[cfg(windows)]
struct Canvas {
    dc: HDC,
    bmp: HBITMAP,
    original: HGDIOBJ,
    bits: *mut u8,
    w: i32,
    h: i32,
    painted: bool,
}
#[cfg(windows)]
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
#[cfg(windows)]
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
#[cfg(windows)]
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

// Join sparse cached categories by point index without opening data sources.
struct ChartPoint {
    kind: &'static str,
    name: String,
    category: String,
    index: usize,
    label: String,
    n: f64,
    series: usize,
}
fn chart_rows(chart: &Document<'_>) -> Vec<ChartPoint> {
    let mut sets = Vec::new();
    for series in chart
        .descendants()
        .filter(|n| n.tag_name().name() == "ser")
        .take(4)
    {
        let mut name = String::new();
        let mut labels: [String; 16] = Default::default();
        let mut values = [None; 16];
        for field in series.children().filter(|n| n.is_element()) {
            let key = field.tag_name().name();
            if key == "tx" {
                if let Some(t) = field
                    .descendants()
                    .find(|n| n.tag_name().name() == "v")
                    .and_then(|n| n.text())
                {
                    name = t.trim().chars().take(24).collect();
                }
                continue;
            }
            if !matches!(key, "cat" | "xVal" | "val" | "yVal") {
                continue;
            }
            for pt in field.descendants().filter(|n| n.tag_name().name() == "pt") {
                let Some(i) = pt
                    .attribute("idx")
                    .and_then(|s| s.parse::<usize>().ok())
                    .filter(|i| *i < 16)
                else {
                    continue;
                };
                let Some(v) = pt
                    .children()
                    .find(|n| n.tag_name().name() == "v")
                    .and_then(|n| n.text())
                    .map(str::trim)
                else {
                    continue;
                };
                if matches!(key, "cat" | "xVal") {
                    labels[i] = v.chars().take(24).collect();
                } else if let Ok(n) = v.parse::<f64>()
                    && n.is_finite()
                {
                    values[i] = Some(n);
                }
            }
        }
        let parent = series.parent_element().unwrap_or(series);
        let kind = if parent.children().any(|n| match n.tag_name().name() {
            "barDir" => n.attribute("val") == Some("bar"),
            "grouping" => matches!(n.attribute("val"), Some("stacked" | "percentStacked")),
            _ => false,
        }) {
            ""
        } else {
            match parent.tag_name().name() {
                "lineChart" => "lineChart",
                "barChart" => "barChart",
                _ => "",
            }
        };
        sets.push((name, labels, values, kind));
    }
    let mut rows = Vec::new();
    for i in 0..16 {
        for (j, (name, labels, values, kind)) in sets.iter().enumerate() {
            let Some(n) = values[i] else { continue };
            let mut label = labels[i].clone();
            if label.is_empty() {
                label = (i + 1).to_string();
            }
            if !name.is_empty() {
                label = format!("{name} · {label}");
            } else if sets.len() > 1 {
                label = format!("S{} · {label}", j + 1);
            }
            rows.push(ChartPoint {
                kind,
                name: name.clone(),
                category: labels[i].clone(),
                index: i,
                label,
                n,
                series: j,
            });
        }
    }
    rows
}
const CHART_COLORS: [u32; 4] = [0xb6772c, 0x7c941f, 0x2a69c5, 0xb05c80];
impl Canvas {
    fn plot_chart(&mut self, [x, y, r, b]: [i32; 4], values: &[ChartPoint]) -> bool {
        if values.is_empty() || r - x < 240 || b - y < 160 {
            return false;
        }
        let kind = values[0].kind;
        if kind.is_empty() {
            return false;
        }
        let mut names = [""; 4];
        let mut cats = [""; 16];
        let (mut groups, mut count) = (0usize, 0usize);
        let (mut lo, mut hi) = (0f64, 0f64);
        for v in values {
            if v.kind != kind {
                return false;
            }
            groups = groups.max(v.index + 1);
            count = count.max(v.series + 1);
            names[v.series] = &v.name;
            if !v.category.is_empty() {
                cats[v.index] = &v.category;
            }
            lo = lo.min(v.n);
            hi = hi.max(v.n);
        }
        if !(hi - lo).is_finite() {
            return false;
        }
        if hi == lo {
            hi = 1.;
        }
        let (left, top, right, bottom) = (x + 70, y + 38, r - 10, b - 30);
        let width = (right - left) / groups as i32;
        if width < count as i32 * 4 {
            return false;
        }
        let coord = |n: f64| top + ((hi - n) / (hi - lo) * f64::from(bottom - top)) as i32;
        let zero = coord(0.);
        for i in 0..count {
            let xx = left + i as i32 * (right - left) / count as i32;
            let name = if names[i].is_empty() {
                format!("S{}", i + 1)
            } else {
                names[i].to_string()
            };
            self.fill([xx, y + 9, xx + 12, y + 21], CHART_COLORS[i]);
            self.text(
                [
                    xx + 16,
                    y + 4,
                    left + (i + 1) as i32 * (right - left) / count as i32,
                    y + 26,
                ],
                &name,
                16,
                true,
            );
        }
        for n in [hi, lo, 0.] {
            let yy = coord(n);
            self.fill(
                [left, yy, right, yy + 1],
                if n == 0. { 0x402d1f } else { 0xe9ded4 },
            );
            if n == 0. || (yy - zero).abs() > 17 {
                self.text([x + 3, yy - 9, left - 2, yy + 10], &n.to_string(), 14, true);
            }
        }
        for (i, cat) in cats.iter().take(groups).enumerate() {
            let label = if cat.is_empty() {
                (i + 1).to_string()
            } else {
                cat.to_string()
            };
            let xx = left + i as i32 * width;
            self.text(
                [xx + 2, bottom + 4, xx + width, bottom + 25],
                &label,
                15,
                true,
            );
        }
        let mut last = [(0, 0, 0); 4];
        for v in values {
            let j = v.series;
            let mut xx = left + v.index as i32 * width;
            let yy = coord(v.n);
            if kind == "lineChart" {
                xx += width / 2;
                let (a, b, next) = last[j];
                if v.index > 0 && next == v.index {
                    #[cfg(unix)]
                    self.stroke([a, b, xx, yy], CHART_COLORS[j]);
                    // SAFETY: the canvas exclusively owns this DC. Restore its previous
                    // pen before deleting the temporary series pen.
                    #[cfg(windows)]
                    unsafe {
                        let pen = CreatePen(PS_SOLID, 3, CHART_COLORS[j]);
                        if !pen.is_null() {
                            let old = SelectObject(self.dc, pen);
                            self.line(a, b, xx, yy);
                            SelectObject(self.dc, old);
                            DeleteObject(pen);
                        }
                    }
                }
                last[j] = (xx, yy, v.index + 1);
                self.fill([xx - 4, yy - 4, xx + 5, yy + 5], CHART_COLORS[j]);
            } else {
                let bar = width * 4 / 5 / count as i32;
                xx += width / 10 + j as i32 * bar;
                self.fill(
                    [xx, yy.min(zero), xx + bar - 1, yy.max(zero)],
                    CHART_COLORS[j],
                );
            }
        }
        self.painted = true;
        true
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
    let mut charts = 0;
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
            #[cfg(unix)]
            {
                c.color = if light { 0x402d1c } else { 0xffffff };
            }
            #[cfg(windows)]
            unsafe {
                SetTextColor(c.dc, if light { 0x402d1c } else { 0xffffff });
            }
        } else {
            #[cfg(unix)]
            {
                c.color = 0x402d1c;
            }
            #[cfg(windows)]
            unsafe {
                SetTextColor(c.dc, 0x402d1c);
            }
        }
        if let Some(tbl) = shape.descendants().find(|n| n.tag_name().name() == "tbl") {
            let rows: Vec<_> = tbl
                .children()
                .filter(|n| n.tag_name().name() == "tr")
                .take(40)
                .collect();
            let nr = rows.len() as i32;
            for (i, row) in rows.into_iter().enumerate() {
                let cells: Vec<_> = row
                    .children()
                    .filter(|n| n.tag_name().name() == "tc")
                    .take(24)
                    .collect();
                let nc = cells.len() as i32;
                for (j, cell) in cells.into_iter().enumerate() {
                    let (i, j) = (i as i32, j as i32);
                    let (l, t, r, b) = (
                        x + j * dx / nc,
                        y + i * dy / nr,
                        x + (j + 1) * dx / nc,
                        y + (i + 1) * dy / nr,
                    );
                    let text: String = cell
                        .descendants()
                        .filter(|n| n.tag_name().name() == "t")
                        .filter_map(|n| n.text())
                        .flat_map(str::chars)
                        .take(512)
                        .collect();
                    c.fill([l, t, r, b], 0xe9ded4);
                    if r - l > 6 && b - t > 6 {
                        c.fill(
                            [l + 1, t + 1, r - 1, b - 1],
                            if i == 0 { 0xfbeee2 } else { 0xffffff },
                        );
                        c.text(
                            [l + 3, t + 2, r - 2, b - 2],
                            &text,
                            (b - t - 6).clamp(12, 24),
                            false,
                        );
                    }
                }
            }
            continue;
        }
        if charts < 8
            && let Some(link) = shape
                .descendants()
                .find(|n| n.tag_name().name() == "chart")
                .and_then(|n| n.attributes().find(|a| a.name() == "id"))
                .and_then(|a| links.get(a.value()))
                .filter(|v| v.starts_with("ppt/charts/"))
        {
            charts += 1;
            if let Ok(raw) = parts.xml(link)
                && let Ok(chart) = parse(&raw)
            {
                let values = chart_rows(&chart);
                if c.plot_chart(rect, &values) {
                    continue;
                }
                let values = &values[..values.len().min(16)];
                let peak = values.iter().fold(0f64, |a, v| a.max(v.n.abs()));
                let mid = x + dx / 2;
                for (
                    i,
                    ChartPoint {
                        label, n, series, ..
                    },
                ) in values.iter().enumerate()
                {
                    let top = y + i as i32 * dy / values.len() as i32;
                    let bottom = y + (i as i32 + 1) * dy / values.len() as i32;
                    if peak > 0. && bottom - top > 4 {
                        let end = mid + (n / peak * f64::from(dx / 2)) as i32;
                        c.fill(
                            [mid.min(end), top + 2, mid.max(end), bottom - 2],
                            CHART_COLORS[*series],
                        );
                        c.painted = true;
                    }
                    let (l, r) = if *n < 0. { (mid, x + dx) } else { (x, mid) };
                    if r - l > 4 {
                        c.text(
                            [l + 4, top, r, bottom],
                            &format!("{n}  {label}"),
                            (bottom - top).clamp(12, 24),
                            true,
                        );
                    }
                }
            }
            continue;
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
#[cfg(windows)]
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
    use workbook::{COLS, ROWS};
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
    let mut region = None;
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
            let label = if title.trim().is_empty() {
                format!("Sheet {}", i + 1)
            } else {
                title.trim().to_owned()
            };
            region = Some((row, col, label, cells));
        }
    }
    let (row, col, title, cells) = region.ok_or("无效页面")?;
    draw_region(row, col, &title, &cells, count)
}
fn draw_region(
    row: usize,
    col: usize,
    sheet: &str,
    cells: &[(usize, usize, String)],
    count: usize,
) -> Result<Page> {
    use workbook::{COLS, ROWS};
    const GUTTER: i32 = 72;
    const CW: i32 = 228;
    const CH: i32 = 43;
    let w = GUTTER + CW * COLS as i32;
    let h = CH * (ROWS as i32 + 1);
    let mut c = Canvas::new(w, h)?;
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
    for &(x, y, ref value) in cells {
        let left = GUTTER + x as i32 * CW;
        let top = (y as i32 + 1) * CH;
        c.text(
            [left + 7, top, left + CW - 7, top + CH - 1],
            value,
            23,
            true,
        );
    }
    let mut output = c.finish(count)?;
    output.sheet = sheet.to_owned();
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

#[cfg(all(test, windows))]
mod tests {
    use super::*;
    use std::io::Write;
    #[test]
    fn word_table_keeps_rows_across_page_breaks() -> Result<()> {
        let doc = fixture(&[(
            "word/document.xml",
            r#"<w:document xmlns:w="urn:word"><w:p><w:t>说明</w:t><w:br w:type="page"/></w:p><w:tbl><w:tr><w:tc><w:p><w:t>项目</w:t></w:p></w:tc><w:tc><w:p><w:t>金额</w:t></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:t>合计</w:t></w:p></w:tc><w:tc><w:p><w:t>2300</w:t></w:p></w:tc></w:tr></w:tbl><w:p><w:t>结束</w:t></w:p></w:document>"#,
        )])?;
        let book = word::read(&doc)?;
        let book = workbook::Book::decode(&serde_json::to_vec(&book)?)?;
        assert!(book.text().contains("项目\t金额\r\n合计\t2300\r\n结束"));
        let p = book.render(2)?;
        assert_eq!(p.count, 2);
        let offset = (55 * p.w as usize + 492) * 4;
        assert_ne!(&p.pixels[offset..offset + 3], &[255; 3]);
        Ok(())
    }
    fn fixture(files: &[(&str, &str)]) -> Result<Vec<u8>> {
        let mut z = zip::ZipWriter::new(Cursor::new(Vec::new()));
        for &(part, xml) in files {
            z.start_file(part, zip::write::SimpleFileOptions::default())?;
            z.write_all(xml.as_bytes())?;
        }
        Ok(z.finish()?.into_inner())
    }
    #[test]
    fn nested_workbook() -> Result<()> {
        let data = fixture(&[
            (
                "_rels/.rels",
                r#"<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>"#,
            ),
            (
                "[Content_Types].xml",
                r#"<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>"#,
            ),
            (
                "xl/workbook.xml",
                r#"<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="预算" sheetId="1" r:id="rId1"/></sheets></workbook>"#,
            ),
            (
                "xl/_rels/workbook.xml.rels",
                r#"<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>"#,
            ),
            (
                "xl/worksheets/sheet1.xml",
                r#"<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1"><v>100</v></c><c r="B1"><v>200</v></c><c r="C1"><f>AVERAGE(A1:B1)*2+7</f></c><c r="D1"><f>A1+B1</f><v>444</v></c></row></sheetData></worksheet>"#,
            ),
        ])?;
        let sheet = workbook::Book::read(&data)?.text();
        assert!(
            sheet.contains("307") && sheet.contains("444"),
            "standalone workbook: {sheet}"
        );
        let mut z = zip::ZipWriter::new(Cursor::new(Vec::new()));
        for (part, xml) in [
            (
                "word/document.xml",
                r#"<document><body><p><t>说明</t><OLEObject id="skip"/><OLEObject id="local"/><OLEObject id="local"/><OLEObject id="second"/></p></body></document>"#,
            ),
            (
                "word/_rels/document.xml.rels",
                r#"<Relationships><Relationship Id="skip" TargetMode="External" Target="https://example.invalid/skip.xlsx"/><Relationship Id="local" Target="embeddings/data.xlsx"/><Relationship Id="second" Target="embeddings/b.xlsx"/></Relationships>"#,
            ),
        ] {
            z.start_file(part, zip::write::SimpleFileOptions::default())?;
            z.write_all(xml.as_bytes())?;
        }
        z.start_file(
            "word/embeddings/data.xlsx",
            zip::write::SimpleFileOptions::default(),
        )?;
        z.write_all(&data)?;
        z.start_file(
            "word/embeddings/b.xlsx",
            zip::write::SimpleFileOptions::default(),
        )?;
        z.write_all(&data)?;
        let book = word::read(&z.finish()?.into_inner())?;
        let text = book.text();
        assert!(
            book.has_cells()
                && book.neighbor(2, true) == Some(3)
                && text.matches("307").count() == 2
                && text.contains("工作簿2")
                && text.contains("444"),
            "{text}"
        );
        Ok(())
    }
    #[test]
    fn chart_pixels() -> Result<()> {
        let sample = r#"<chart><TYPE><ser><val><numLit><pt idx="0"><v>1</v></pt><pt idx="1"><v>1</v></pt></numLit></val></ser><ser><val><numLit><pt idx="0"><v>-1</v></pt></numLit></val></ser></TYPE></chart>"#;
        for kind in ["lineChart", "barChart"] {
            let raw = sample.replace("TYPE", kind);
            let chart = parse(&raw)?;
            let mut c = Canvas::new(480, 268)?;
            assert!(c.plot_chart([0, 0, 480, 268], &chart_rows(&chart)));
            let page = c.finish(1)?;
            let pixel = |x: usize, y: usize| {
                let p = (y * 480 + x) * 4;
                &page.pixels[p..p + 3]
            };
            if kind == "lineChart" {
                assert_eq!(pixel(270, 38), &[182, 119, 44]);
            } else {
                assert_eq!(pixel(130, 88), &[182, 119, 44]);
                assert_eq!(pixel(210, 188), &[124, 148, 31]);
            }
        }
        Ok(())
    }
    #[test]
    fn chart_and_breaks() -> Result<()> {
        let chart = parse(
            r#"<chart><barChart><ser><tx><v>售电</v></tx><cat><strLit><pt idx="0"><v>甲</v></pt><pt idx="2"><v>丙</v></pt></strLit></cat><val><numLit><pt idx="2"><v>-4</v></pt></numLit></val></ser><ser><val><numLit><pt idx="0"><v>7</v></pt><pt idx="1"><v>NaN</v></pt></numLit></val></ser></barChart></chart>"#,
        )?;
        let rows = chart_rows(&chart);
        assert_eq!(rows.len(), 2);
        assert_eq!(rows[0].n, 7.);
        assert_eq!(
            (&*rows[1].label, rows[1].n, rows[1].series),
            ("售电 · 丙", -4., 0)
        );
        let bytes = fixture(&[(
            "word/document.xml",
            r#"<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>甲</w:t><w:br w:type="page"/><w:t>乙</w:t></w:r></w:p><w:p><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:t>丙</w:t></w:r></w:p><w:p><w:pPr><w:pageBreakBefore w:val="0"/></w:pPr><w:r><w:t>丁</w:t><w:br w:type="page"/></w:r></w:p></w:body></w:document>"#,
        )])?;
        let doc = word::read(&bytes)?;
        assert_eq!(doc.body.len(), 3);
        assert_eq!(doc.body[2][1].text, "丁");
        Ok(())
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
