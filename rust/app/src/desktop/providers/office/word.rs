//! Reflow the main story, then append the first locally embedded workbook.
//! Reading mode joins soft wraps so a search also works across page breaks.
use super::{Canvas, Cursor, Page, Parts, Result, parse, workbook::Book};
use serde::{Deserialize, Serialize};
use std::io::Read;

#[derive(Serialize, Deserialize)]
pub(super) struct Line {
    pub text: String,
    heading: bool,
    pub end: bool,
}
impl Line {
    fn height(&self) -> i32 {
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
    let mut embedded = None;
    // Traverse once, avoiding quadratic work on maliciously nested paragraphs.
    for n in doc.descendants().filter(|n| n.is_element()) {
        match n.tag_name().name() {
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
            "br" | "cr" => para.push('\n'),
            "OLEObject" if embedded.is_none() => {
                embedded = n.attributes().find(|a| a.name() == "id").map(|a| a.value())
            }
            _ => {}
        }
    }
    if !partial && !para.trim().is_empty() && !body.paragraph(&para, heading) {
        partial = true;
    }
    let mut book = Book::default();
    if let Some(id) = embedded
        && let Some(key) = parts.links("word/document.xml").get(id)
        && key.starts_with("word/embeddings/")
        && matches!(
            key.rsplit('.')
                .next()
                .map(str::to_ascii_lowercase)
                .as_deref(),
            Some("xlsx" | "xlsm" | "xlsb" | "xls" | "xltx" | "xltm" | "bin")
        )
    {
        if let Ok(file) = parts.zip.by_name(key)
            && !file.encrypted()
            && file.size() <= 8 << 20
        {
            let mut raw = Vec::new();
            if file.take((8 << 20) + 1).read_to_end(&mut raw).is_ok()
                && raw.len() <= 8 << 20
                && let Ok(b) = embedded_book(&raw)
            {
                book = b;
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
