//! The Office guest decodes a workbook once. Only a bounded sparse set of
//! displayed values crosses the pipe; no formulas are executed or links opened.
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
                    while let Some(cell) = rows.next_cell_with_formula()? {
                        let text = if matches!(cell.value, DataRef::Empty) {
                            cell.formula.map(|f| format!("={f}")).unwrap_or_default()
                        } else {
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
