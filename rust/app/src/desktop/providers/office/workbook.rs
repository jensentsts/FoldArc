//! The Office guest decodes a workbook once. Only a bounded sparse set of
//! displayed values crosses the pipe; only bounded local arithmetic is evaluated, no macros are executed or links opened.
//! The desktop worker paints one requested region, never a bitmap of a sheet.
use super::{Page, Result, draw_region, word};
use calamine::{Data, DataRef, Reader, Sheets, open_workbook_auto_from_rs};
use serde::{Deserialize, Serialize};
use std::{collections::BTreeMap, io::Cursor};

pub(super) const ROWS: usize = 22;
pub(super) const COLS: usize = 4;
const MAX_BLOCKS: usize = 4096;
const MAX_CELLS: usize = 100_000;
const MAX_TEXT: usize = 4 << 20;
type Cell = (usize, usize, String);

#[derive(Serialize, Deserialize)]
struct Block {
    title: String,
    row: usize,
    col: usize,
    cells: Vec<Cell>,
}

#[derive(Default, Serialize, Deserialize)]
pub struct Book {
    blocks: Vec<Block>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub(super) body: Vec<Vec<word::Line>>,
    pub partial: bool,
}

fn display(value: Data) -> String {
    match value {
        Data::DateTime(date) if date.is_datetime() => {
            let (y, m, d, hour, min, s, _) = date.to_ymd_hms_milli();
            if date.as_f64() < 1.0 {
                format!("{hour:02}:{min:02}:{s:02}")
            } else if hour | min | s == 0 {
                format!("{y}-{m:02}-{d:02}")
            } else {
                format!("{y}-{m:02}-{d:02} {hour:02}:{min:02}:{s:02}")
            }
        }
        // Match Excel's 15 significant display digits. A binary rounding
        // tail must not obscure a decimal amount such as 9.03.
        Data::Float(v) if v.is_finite() && v.fract() != 0. => {
            let n = 14 - v.abs().log10().floor() as i32;
            if (0..=20).contains(&n) {
                let s = format!("{:.*}", n as usize, v);
                if n == 0 {
                    s
                } else {
                    s.trim_end_matches('0').trim_end_matches('.').to_owned()
                }
            } else {
                format!("{v:.14e}")
            }
        }
        Data::Bool(v) => if v { "TRUE" } else { "FALSE" }.to_owned(),
        v => v.to_string(),
    }
}

impl Book {
    pub(super) fn has_cells(&self) -> bool {
        !self.blocks.is_empty()
    }
    pub fn read(bytes: &[u8]) -> Result<Self> {
        if bytes.starts_with(b"PK") {
            let mut archive = zip::ZipArchive::new(Cursor::new(bytes))?;
            if archive.len() > 8192 {
                return Err("工作簿条目过多".into());
            }
            let mut budget = 96u64 << 20;
            for i in 0..archive.len() {
                let item = archive.by_index_raw(i)?;
                let name = item.name()?;
                if name.starts_with("xl/") || name == "content.xml" {
                    budget = budget.checked_sub(item.size()).ok_or("工作簿内容过大")?;
                }
            }
        }
        let mut source = open_workbook_auto_from_rs(Cursor::new(bytes))?;
        let mut result = Book::default();
        let mut count = 0;
        let mut size = 0;
        for name in source.sheet_names() {
            let mut tiles = BTreeMap::<(usize, usize), Vec<Cell>>::new();
            let mut emit = |(row, col): (u32, u32), value: String| {
                if value.is_empty() || row >= 1_048_576 || col >= 16_384 {
                    return true;
                }
                let mut text = value
                    .chars()
                    .take(4096)
                    .collect::<String>()
                    .replace('\0', "�");
                if value.len() > text.len() {
                    text.push('…');
                    result.partial = true;
                }
                let (x, y) = (col as usize, row as usize);
                let key = (y / ROWS, x / COLS);
                if count >= MAX_CELLS
                    || size + text.len() > MAX_TEXT
                    || (result.blocks.len() + tiles.len() >= MAX_BLOCKS
                        && !tiles.contains_key(&key))
                {
                    return false;
                }
                count += 1;
                size += text.len();
                tiles
                    .entry(key)
                    .or_default()
                    .push((x % COLS, y % ROWS, text));
                true
            };
            let mut full = false;
            match &mut source {
                Sheets::Xlsx(file) => {
                    let Ok(mut rows) = file.worksheet_cells_reader(&name) else {
                        result.partial = true;
                        continue;
                    };
                    let mut numbers = BTreeMap::new();
                    while let Some(cell) = rows.next_cell_with_formula()? {
                        let text = if matches!(cell.value, DataRef::Empty) {
                            cell.formula
                                .map(|f| {
                                    if let Some(n) = preview_calc(&f, &numbers) {
                                        numbers.insert(cell.pos, n);
                                        display(Data::Float(n))
                                    } else {
                                        format!("={f}")
                                    }
                                })
                                .unwrap_or_default()
                        } else {
                            match &cell.value {
                                DataRef::Float(n) => {
                                    numbers.insert(cell.pos, *n);
                                }
                                DataRef::Int(n) => {
                                    numbers.insert(cell.pos, *n as f64);
                                }
                                _ => {}
                            }
                            display(cell.value.into())
                        };
                        if !emit(cell.pos, text) {
                            full = true;
                            break;
                        }
                    }
                }
                Sheets::Xlsb(file) => {
                    let Ok(mut rows) = file.worksheet_cells_reader(&name) else {
                        result.partial = true;
                        continue;
                    };
                    while let Some(cell) = rows.next_cell()? {
                        if !emit(
                            cell.get_position(),
                            display(cell.get_value().clone().into()),
                        ) {
                            full = true;
                            break;
                        }
                    }
                }
                Sheets::Ods(_) | Sheets::Xls(_) => {
                    let sheet = source.worksheet_range(&name)?;
                    let (top, left) = sheet.start().unwrap_or_default();
                    for (row, col, v) in sheet.used_cells() {
                        if !emit((top + row as u32, left + col as u32), display(v.clone())) {
                            full = true;
                            break;
                        }
                    }
                }
            }
            for ((row, col), cells) in tiles {
                result.blocks.push(Block {
                    row,
                    col,
                    cells,
                    title: name.chars().filter(|c| !c.is_control()).take(100).collect(),
                });
            }
            if full {
                result.partial = true;
                break;
            }
        }
        if result.blocks.is_empty() {
            return Err("工作簿没有可显示的单元格".into());
        }
        Ok(result)
    }

    pub(super) fn append_embedded(&mut self, mut other: Self, id: usize) -> bool {
        if self.blocks.len() + other.blocks.len() > MAX_BLOCKS {
            return false;
        }
        let mut cells = 0;
        let mut bytes = 0;
        for block in self.blocks.iter().chain(&other.blocks) {
            cells += block.cells.len();
            bytes += block.cells.iter().map(|c| c.2.len()).sum::<usize>();
        }
        if cells > MAX_CELLS || bytes > MAX_TEXT {
            return false;
        }
        if id > 0 {
            for b in &mut other.blocks {
                b.title = format!("工作簿{id} · {}", b.title)
                    .chars()
                    .take(100)
                    .collect();
            }
        }
        self.partial |= other.partial;
        self.blocks.append(&mut other.blocks);
        true
    }
    #[cfg(any(windows, test))]
    pub fn decode(bytes: &[u8]) -> Result<Self> {
        let book: Self = serde_json::from_slice(bytes)?;
        if (book.blocks.is_empty() && book.body.is_empty())
            || book.body.len() > 512
            || book
                .body
                .iter()
                .any(|p| p.is_empty() || p.len() > 40 || p.iter().any(|l| l.text.len() > 1024))
            || book.blocks.len() > MAX_BLOCKS
            || book.blocks.iter().any(|b| {
                b.row > 1_048_575 / ROWS
                    || b.col > 16_383 / COLS
                    || b.title.len() > 400
                    || b.cells
                        .iter()
                        .any(|(x, y, s)| *x >= COLS || *y >= ROWS || s.len() > 16388)
            })
        {
            return Err("无效工作表数据".into());
        }
        Ok(book)
    }
    pub fn render(&self, number: u32) -> Result<Page> {
        let index = number.checked_sub(1).ok_or("无效页码")? as usize;
        let count = self.body.len() + self.blocks.len();
        if let Some(page) = self.body.get(index) {
            return word::render(page, count);
        }
        let b = self.blocks.get(index - self.body.len()).ok_or("无效页码")?;
        draw_region(b.row, b.col, &b.title, &b.cells, count)
    }
    pub fn neighbor(&self, page: u32, forward: bool) -> Option<u32> {
        let i = page.checked_sub(1)? as usize;
        let n = self.body.len();
        if i < n {
            return (forward && !self.blocks.is_empty()).then_some(n as u32 + 1);
        }
        let i = i - n;
        let title = &self.blocks.get(i)?.title;
        if forward {
            self.blocks
                .iter()
                .enumerate()
                .skip(i + 1)
                .find(|(_, b)| &b.title != title)
                .map(|(j, _)| (n + j + 1) as u32)
        } else {
            let Some(j) = self.blocks[..i].iter().rposition(|b| &b.title != title) else {
                return (n > 0).then_some(1);
            };
            let start = self.blocks[..j]
                .iter()
                .rposition(|b| b.title != self.blocks[j].title)
                .map_or(0, |k| k + 1);
            Some((n + start + 1) as u32)
        }
    }
    // Sparse rows stay sparse. Distant cells such as XFD1048576 must not
    // allocate a million blank lines or a dense table.
    pub fn text(&self) -> String {
        let mut out = String::new();
        for line in self.body.iter().flatten() {
            out.push_str(&line.text);
            if line.end {
                out.push_str("\r\n");
            }
            if out.len() > 1 << 20 {
                out.push_str("\r\n…");
                return out;
            }
        }
        let mut groups = self.blocks.chunk_by(|a, b| a.title == b.title);
        for sheet in &mut groups {
            out.push_str(&format!("〔{}〕\r\n", sheet[0].title));
            for band in sheet.chunk_by(|a, b| a.row == b.row) {
                let mut rows = BTreeMap::new();
                for block in band {
                    for (x, y, value) in &block.cells {
                        rows.insert((*y, block.col * COLS + x), value);
                    }
                }
                let mut prev: Option<(usize, usize)> = None;
                for ((row, col), value) in rows {
                    if let Some((y, x)) = prev {
                        if row != y {
                            out.push_str("\r\n");
                        } else {
                            out.extend(std::iter::repeat_n('\t', (col - x).min(8)));
                        }
                    }
                    out.push_str(value);
                    prev = Some((row, col));
                    if out.len() > 1 << 20 {
                        out.push_str("\r\n…");
                        return out;
                    }
                }
                out.push_str("\r\n");
            }
            out.push_str("\r\n");
        }
        out
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn decimal_amounts_and_sheet_navigation() {
        assert_eq!(display(Data::Float(3.01 * 3.0)), "9.03");
        assert_eq!(display(Data::Float(12.5)), "12.5");
        let mut book = Book::default();
        for (title, row) in [("预算", 0), ("预算", 1), ("支出", 0)] {
            book.blocks.push(Block {
                title: title.into(),
                row,
                col: 0,
                cells: vec![(0, 0, "内容".into())],
            });
        }
        assert_eq!(book.neighbor(1, true), Some(3));
        assert_eq!(book.neighbor(3, false), Some(1));
        assert!(book.neighbor(3, true).is_none());
        assert_eq!(book.text().matches("预算").count(), 1);
        book.blocks[0].col = usize::MAX;
        assert!(Book::decode(&serde_json::to_vec(&book).unwrap()).is_err());
    }
}

fn preview_calc(s: &str, m: &BTreeMap<(u32, u32), f64>) -> Option<f64> {
    if s.len() > 128 {
        return None;
    }
    calc_expr(&s.trim().to_ascii_uppercase(), m, 0, &mut 512)
}

fn addr(t: &str) -> Option<(u32, u32)> {
    let t = t.trim().strip_prefix('$').unwrap_or(t.trim());
    let i = t.find(|c: char| !c.is_ascii_uppercase())?;
    if !(1..=3).contains(&i) {
        return None;
    }
    let col = t[..i].bytes().fold(0u32, |a, b| a * 26 + u32::from(b - 64));
    let r = t[i..].strip_prefix('$').unwrap_or(&t[i..]);
    if r.starts_with('0') || !r.bytes().all(|c| c.is_ascii_digit()) {
        return None;
    }
    let row = r.parse::<u32>().ok()?;
    (row <= 1048576 && col <= 16384).then_some((row - 1, col - 1))
}

// Only numeric operands and previously read cells. Preserve the formula
// when any dependency is unknown or an intermediate result is invalid.
fn calc_expr(s: &str, m: &BTreeMap<(u32, u32), f64>, depth: u8, budget: &mut u32) -> Option<f64> {
    let s = s.trim();
    if depth > 12 || s.is_empty() {
        return None;
    }
    let finite = |v: f64| v.is_finite().then_some(v);
    let mut sub = |t: &str| calc_expr(t, m, depth + 1, budget);
    let (mut level, mut split, mut priority, mut prev) = (0, None, 3, '\0');
    for (i, ch) in s.char_indices() {
        match ch {
            ' ' | '\t' | '\r' | '\n' => continue,
            '(' => level += 1,
            ')' => {
                level -= 1;
                if level < 0 {
                    return None;
                }
            }
            '+' | '-' | '*' | '/' if level == 0 && prev != '\0' && !"+-*/".contains(prev) => {
                let rank = if matches!(ch, '+' | '-') { 1 } else { 2 };
                if rank <= priority {
                    split = Some(i);
                    priority = rank;
                }
            }
            _ => {}
        }
        prev = ch;
    }
    if level != 0 {
        return None;
    }
    if let Some(i) = split {
        let a = sub(&s[..i])?;
        let b = sub(&s[i + 1..])?;
        return finite(match s.as_bytes()[i] {
            b'+' => a + b,
            b'-' => a - b,
            b'*' => a * b,
            _ => a / b,
        });
    }
    if let Some(t) = s.strip_prefix('-') {
        return Some(-sub(t)?);
    }
    if let Some(t) = s.strip_prefix('+') {
        return sub(t);
    }
    if let Some(t) = s.strip_suffix('%') {
        return Some(sub(t)? / 100.);
    }
    if let Some((func, args)) = s.strip_suffix(')').and_then(|t| t.split_once('(')) {
        let func = func.trim();
        match func {
            "" => return sub(args),
            "SUM" | "AVERAGE" | "MIN" | "MAX" | "COUNT" => {}
            _ => return None,
        }
        let (l, r) = args.split_once(':')?;
        let (y, x) = addr(l)?;
        let (row, col) = addr(r)?;
        if x > col || y > row {
            return None;
        }
        let size = (col - x + 1).checked_mul(row - y + 1)?;
        *budget = budget.checked_sub(size)?;
        // Compensate for small values lost when summing dissimilar magnitudes.
        let (mut n, mut correction) = (0f64, 0f64);
        for i in y..=row {
            for j in x..=col {
                let v = finite(*m.get(&(i, j))?)?;
                n = match func {
                    "MIN" | "MAX" if (i, j) == (y, x) => v,
                    "MIN" => n.min(v),
                    "MAX" => n.max(v),
                    "COUNT" => n + 1.,
                    _ => {
                        let sum = n + v;
                        correction += if n.abs() >= v.abs() {
                            (n - sum) + v
                        } else {
                            (v - sum) + n
                        };
                        sum
                    }
                };
            }
        }
        n += correction;
        if func == "AVERAGE" {
            n /= f64::from(size);
        }
        return finite(n);
    }
    if let Some(k) = addr(s) {
        return finite(*m.get(&k)?);
    }
    if !s.bytes().all(|c| c.is_ascii_digit() || c == b'.')
        || s.bytes()
            .filter(|c| *c != b'.')
            .skip_while(|c| *c == b'0')
            .count()
            > 15
    {
        return None;
    }
    finite(s.parse().ok()?)
}
#[test]
fn bounded_preview_calc() {
    let m = BTreeMap::from([((0, 0), 2.), ((1, 0), 3.)]);
    assert_eq!(preview_calc("SUM(A1:$A$2)", &m), Some(5.));
    assert_eq!(preview_calc("A1*A2", &m), Some(6.));
    assert_eq!(preview_calc("(A1+A2)*20%", &m), Some(1.));
    assert_eq!(preview_calc("AVERAGE(A1:A2)+MAX(A1:A2)*2", &m), Some(8.5));
    assert_eq!(preview_calc("COUNT(A1:A2)-MIN(A1:A2)", &m), Some(0.));
    assert_eq!(preview_calc("-A2+8/2/2", &m), Some(-1.));
    let mixed = BTreeMap::from([((0, 0), 1e16), ((1, 0), 1.), ((2, 0), -1e16)]);
    assert_eq!(preview_calc("SUM(A1:A3)", &mixed), Some(1.));
    for f in [
        "1234567890123456+2",
        "A1/0",
        "SUM(A1:A999999)",
        "A1+B1",
        "LINK()",
        "A1/(A2-3)",
        "(A1+2",
        "Sheet2!A1",
        "MAX(A1:A3)",
    ] {
        assert_eq!(preview_calc(f, &m), None)
    }
}
