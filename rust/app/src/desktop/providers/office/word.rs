//! Reflow the main story, then append up to four locally embedded workbooks.
//! Reading mode joins soft wraps so a search also works across page breaks.
use super::{Canvas, Cursor, Page, Parts, Result, parse, workbook::Book};
use serde::{Deserialize, Serialize};
use std::io::Read;

#[derive(Serialize, Deserialize)]
pub(super) struct Line {
    pub text: String,
    heading: bool,
    pub end: bool,
    #[serde(default)]
    table: bool,
}

// Only short rows are kept together. A very wide or tall row is reflowed
// through the normal paragraph path so its text is still readable.
fn row_height(text: &str) -> Option<i32> {
    let columns = text.split('\t').count();
    if columns > 12 || text.len() > 1024 {
        return None;
    }
    let units = (908 / columns - 20) / 14;
    let lines = text
        .split('\t')
        .map(|cell| {
            let width: usize = cell
                .chars()
                .map(|c| {
                    if c.is_ascii_lowercase() || c.is_ascii_digit() {
                        1
                    } else {
                        2
                    }
                })
                .sum();
            width.div_ceil(units).max(1)
        })
        .max()?;
    (lines <= 8).then_some(18 + 32 * lines as i32)
}
impl Line {
    fn height(&self) -> i32 {
        if self.table {
            return row_height(&self.text).unwrap_or(49);
        }
        if self.heading {
            60
        } else if self.end {
            49
        } else {
            39
        }
    }
}
#[derive(Default)]
struct Body {
    pages: Vec<Vec<Line>>,
    height: i32,
}
impl Body {
    fn push(&mut self, line: Line) -> bool {
        if self.pages.is_empty() || self.height + line.height() > 1320 {
            if self.pages.len() >= 512 {
                return false;
            }
            self.pages.push(Vec::new());
            self.height = 0;
        }
        self.height += line.height();
        if let Some(page) = self.pages.last_mut() {
            page.push(line);
        }
        true
    }
    fn row(&mut self, cells: &mut Vec<String>) -> bool {
        let text = cells.join("\t");
        cells.clear();
        if row_height(&text).is_none() {
            return self.paragraph(&text, false);
        }
        self.push(Line {
            text,
            heading: false,
            end: true,
            table: true,
        })
    }
    fn paragraph(&mut self, s: &str, heading: bool) -> bool {
        let mut line = String::new();
        let mut width = 0;
        let limit = if heading { 44 } else { 62 };
        for ch in s.chars() {
            let advance = match ch {
                '\t' => 4,
                'i' | 'l' | ' ' | '.' | ',' => 1,
                'm' | 'w' | 'A'..='Z' => 2,
                _ if ch.is_ascii() => 1,
                _ => 2,
            };
            if width + advance > limit || ch == '\n' {
                if !self.push(Line {
                    text: std::mem::take(&mut line),
                    heading,
                    end: ch == '\n',
                    table: false,
                }) {
                    return false;
                }
                width = 0;
                if ch == '\n' {
                    continue;
                }
            }
            line.push(ch);
            width += advance;
        }
        line.is_empty()
            || self.push(Line {
                text: line,
                heading,
                end: true,
                table: false,
            })
    }
}
fn embedded_book(raw: &[u8]) -> Result<Book> {
    // Some Office hosts wrap an OOXML package in an OLE Package stream.
    if raw.starts_with(&[0xd0, 0xcf, 0x11, 0xe0]) {
        let mut cf = cfb::CompoundFile::open(Cursor::new(raw))?;
        if let Ok(package) = cf.open_stream("Package") {
            let mut data = Vec::new();
            package.take((8 << 20) + 1).read_to_end(&mut data)?;
            if data.len() > 8 << 20 || !data.starts_with(b"PK") {
                return Err("无效内嵌工作簿".into());
            }
            return Book::read(&data);
        }
    }
    Book::read(raw)
}
pub fn read(bytes: &[u8]) -> Result<Book> {
    let mut parts = Parts {
        zip: zip::ZipArchive::new(Cursor::new(bytes))?,
        left: 8 << 20,
    };
    if parts.zip.len() > 4096 {
        return Err("文档条目过多".into());
    }
    let xml = parts.xml("word/document.xml")?;
    let doc = parse(&xml)?;
    let mut body = Body::default();
    let mut partial = false;
    let mut para = String::new();
    let mut heading = false;
    let mut embedded: Vec<String> = Vec::new();
    let mut overflow = false;
    let mut links = None;
    // Traverse once, avoiding quadratic work on maliciously nested paragraphs.
    let mut row: Option<roxmltree::Node<'_, '_>> = None;
    let mut cells = Vec::<String>::new();
    for n in doc.descendants().filter(|n| n.is_element()) {
        if row.is_some_and(|r| n.range().start >= r.range().end) {
            if !cells.is_empty() && !body.row(&mut cells) {
                partial = true;
                break;
            }
            row = None;
        }
        let tag = n.tag_name().name();
        if tag == "tr" && row.is_none() {
            if !para.trim().is_empty() && !body.paragraph(&para, heading) {
                partial = true;
                break;
            }
            para.clear();
            heading = false;
            row = Some(n);
            continue;
        }
        if row.is_some() && tag != "OLEObject" {
            if tag == "tc" && n.parent() == row {
                cells.push(String::new());
            } else if let Some(value) = cells.last_mut() {
                match tag {
                    "t" => value.extend(
                        n.text()
                            .unwrap_or_default()
                            .chars()
                            .map(|c| if c.is_whitespace() { ' ' } else { c }),
                    ),
                    "p" | "tab" | "br" | "cr" if !value.is_empty() => value.push(' '),
                    _ => {}
                }
            }
            continue;
        }
        match tag {
            "p" => {
                if !para.trim().is_empty() && !body.paragraph(&para, heading) {
                    partial = true;
                    break;
                }
                para.clear();
                heading = false;
            }
            "pStyle" => {
                heading = n.attributes().any(|a| {
                    a.name() == "val"
                        && (matches!(a.value(), "Title" | "Subtitle" | "标题")
                            || a.value().starts_with("Heading"))
                })
            }
            "t" => para.push_str(n.text().unwrap_or_default()),
            "tab" => para.push('\t'),
            "pageBreakBefore"
                if !n
                    .attributes()
                    .any(|a| a.name() == "val" && matches!(a.value(), "0" | "off" | "false")) =>
            {
                body.height = 1320
            }
            "br" if n
                .attributes()
                .any(|a| a.name() == "type" && a.value() == "page") =>
            {
                if !para.trim().is_empty() && !body.paragraph(&para, heading) {
                    partial = true;
                    break;
                }
                para.clear();
                body.height = 1320;
            }
            "br" | "cr" => para.push('\n'),
            "OLEObject" => {
                let refs = links.get_or_insert_with(|| parts.links("word/document.xml"));
                if let Some(key) = n
                    .attributes()
                    .find(|a| a.name() == "id")
                    .and_then(|a| refs.get(a.value()))
                    && key.starts_with("word/embeddings/")
                    && matches!(
                        key.rsplit('.')
                            .next()
                            .map(str::to_ascii_lowercase)
                            .as_deref(),
                        Some("xlsx" | "xlsm" | "xlsb" | "xls" | "xltx" | "xltm" | "bin")
                    )
                    && !embedded.contains(key)
                {
                    if embedded.len() < 4 {
                        embedded.push(key.clone());
                    } else {
                        overflow = true;
                    }
                }
            }
            _ => {}
        }
    }
    if !partial && !cells.is_empty() && !body.row(&mut cells) {
        partial = true;
    }
    if !partial && !para.trim().is_empty() && !body.paragraph(&para, heading) {
        partial = true;
    }
    let mut book = Book::default();
    partial |= overflow;
    let mut budget = 8usize << 20;
    let mut index = 0;
    for key in &embedded {
        if let Ok(file) = parts.zip.by_name(key)
            && !file.encrypted()
            && file.size() <= budget as u64
        {
            let mut raw = Vec::new();
            if file
                .take((budget + 1) as u64)
                .read_to_end(&mut raw)
                .is_err()
                || raw.len() > budget
            {
                partial = true;
                break;
            }
            budget -= raw.len();
            if let Ok(b) = embedded_book(&raw) {
                let id = if embedded.len() > 1 { index + 1 } else { 0 };
                if book.append_embedded(b, id) {
                    index += 1;
                } else {
                    partial = true;
                    break;
                }
            } else {
                partial = true;
            }
        } else {
            partial = true;
        }
    }
    if body.pages.is_empty() && !book.has_cells() {
        return Err("没有可显示的文档正文".into());
    }
    book.body = body.pages;
    book.partial |= partial;
    Ok(book)
}
// Read only the legacy document story or presentation text records. Refuse
// encrypted, fast-saved or unknown streams rather than scan arbitrary bytes.
pub fn legacy(data: &[u8], slides: bool) -> Result<Book> {
    let mut cf = cfb::CompoundFile::open(Cursor::new(data))?;
    let mut b = Vec::new();
    cf.open_stream(if slides {
        "PowerPoint Document"
    } else {
        "WordDocument"
    })?
    .take((12 << 20) + 1)
    .read_to_end(&mut b)?;
    if b.len() > 12 << 20 {
        return Err("文档预览超出限制".into());
    }
    let mut body = Body::default();
    let mut partial = false;
    let mut append = |text: &str| -> bool {
        for line in text
            .split(['\r', '\n', '\u{b}', '\u{c}'])
            .map(str::trim)
            .filter(|s| !s.is_empty())
        {
            let clean: String = line
                .chars()
                .filter(|c| !c.is_control() || *c == '\t')
                .collect();
            if !clean.is_empty() && !body.paragraph(&clean, false) {
                return false;
            }
        }
        true
    };
    let unicode = |bytes: &[u8]| {
        String::from_utf16_lossy(
            &bytes
                .as_chunks::<2>()
                .0
                .iter()
                .copied()
                .map(u16::from_le_bytes)
                .collect::<Vec<_>>(),
        )
    };
    if slides {
        let mut stream = b.as_slice();
        while stream.len() >= 8 {
            let container = stream[0] & 15 == 15;
            let kind = u16::from_le_bytes([stream[2], stream[3]]);
            let len = u32::from_le_bytes(stream[4..8].try_into()?) as usize;
            stream = &stream[8..];
            if len > stream.len() {
                return Err("幻灯片记录无效".into());
            }
            if container {
                continue;
            }
            let record = &stream[..len];
            stream = &stream[len..];
            let text = match kind {
                4000 => unicode(record),
                4008 => record.iter().copied().map(char::from).collect(),
                _ => continue,
            };
            if !append(&text) {
                partial = true;
                break;
            }
        }
    } else {
        if b.len() < 80
            || b[..2] != [0xec, 0xa5]
            || u16::from_le_bytes([b[10], b[11]]) & 0x8104 != 0
        {
            return Err("不支持此版本或已加密的 Word 文档".into());
        }
        let offset = |i: usize| u32::from_le_bytes([b[i], b[i + 1], b[i + 2], b[i + 3]]) as usize;
        let start = offset(24);
        let end = offset(28);
        let count = offset(76);
        if start < 80 || start >= end || end > b.len() || count == 0 || count > end - start {
            return Err("文档正文范围无效".into());
        }
        let bytes = &b[start..end];
        let text = if bytes.len() >= count * 2 {
            unicode(&bytes[..count * 2])
        } else {
            encoding_rs::WINDOWS_1252
                .decode(&bytes[..count])
                .0
                .into_owned()
        };
        partial = !append(&text);
    }
    if body.pages.is_empty() {
        return Err("没有可显示的文档正文".into());
    }
    let mut book = Book::default();
    book.body = body.pages;
    book.partial = partial;
    Ok(book)
}
pub(super) fn render(lines: &[Line], count: usize) -> Result<Page> {
    let mut c = Canvas::new(984, 1392)?;
    let mut y = 30;
    for l in lines {
        if l.table
            && let Some(height) = row_height(&l.text)
        {
            let cols = l.text.split('\t').count() as i32;
            c.fill([38, y, 946, y + height], 0xe9ded4);
            for (i, cell) in l.text.split('\t').enumerate() {
                let x = 38 + 908 * i as i32 / cols;
                let right = 38 + 908 * (i as i32 + 1) / cols;
                c.fill([x + 1, y + 1, right - 1, y + height - 1], 0xffffff);
                c.text([x + 8, y + 8, right - 8, y + height - 4], cell, 23, false);
            }
            y += height;
            continue;
        }
        c.text(
            [38, y, 946, y + if l.heading { 56 } else { 39 }],
            &l.text.replace('\t', "    "),
            if l.heading { 36 } else { 26 },
            true,
        );
        y += l.height();
    }
    c.finish(count)
}
