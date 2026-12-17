//! A bounded read-only view for the desktop text pane. Never evaluate cells.
use foldarc_core::catalog::{Cancel, Result};
use std::iter::Peekable;
use std::str::Chars;

const COLUMNS: usize = 32;
const LINES: usize = 96;

fn clip(text: &str, limit: usize) -> String {
    match text.char_indices().nth(limit) {
        Some((end, _)) => format!("{}…", &text[..end]),
        None => text.to_owned(),
    }
}

// Quoting is only special at a field boundary. Keep stray quotes literally
// and accept a final incomplete field when the input prefix ends mid-record.
fn record(
    input: &mut Peekable<Chars<'_>>,
    delimiter: char,
    partial: &mut bool,
) -> Option<Vec<String>> {
    while input.next_if_eq(&'\n').is_some() {}
    input.peek()?;
    let mut row = Vec::new();
    loop {
        let mut quoted = input.next_if_eq(&'"').is_some();
        let mut field = String::new();
        let more = loop {
            let Some(c) = input.next() else { break false };
            if quoted && c == '"' {
                if input.next_if_eq(&'"').is_some() {
                    field.push('"');
                    continue;
                }
                if input
                    .peek()
                    .is_none_or(|&next| next == delimiter || next == '\n')
                {
                    quoted = false;
                    continue;
                }
            }
            if !quoted && (c == delimiter || c == '\n') {
                break c == delimiter;
            }
            field.push(match c {
                '\n' => '↵',
                '\t' => '⇥',
                _ => c,
            });
        };
        if row.len() < COLUMNS {
            row.push(field);
        } else {
            *partial = true;
        }
        if !more {
            return Some(row);
        }
    }
}

pub(super) fn render(
    text: &str,
    delimiter: char,
    mut partial: bool,
    cancel: &Cancel,
) -> Result<String> {
    let normalized = text.replace("\r\n", "\n").replace('\r', "\n");
    let mut input = normalized.chars().peekable();
    let mut lines = Vec::new();
    let mut headings = Vec::new();
    for index in 0..LINES {
        cancel.check()?;
        let Some(row) = record(&mut input, delimiter, &mut partial) else {
            break;
        };
        if index == 0 && row.len() > 3 {
            headings = row.iter().map(|s| clip(s.trim(), 28)).collect::<Vec<_>>();
            continue;
        }
        if lines.len() == LINES {
            partial = true;
            break;
        }
        if headings.is_empty() {
            let mut cells: Vec<_> = row.iter().take(2).map(|s| clip(s, 60)).collect();
            if row.len() >= 3 {
                cells.push(clip(&row[2..].join(" · "), 85));
            }
            lines.push(cells.join(" │ "));
        } else {
            let mut first = true;
            for (column, value) in row.iter().enumerate().filter(|(_, v)| !v.trim().is_empty()) {
                if lines.len() == LINES {
                    partial = true;
                    break;
                }
                let key = headings
                    .get(column)
                    .filter(|s| !s.is_empty())
                    .cloned()
                    .unwrap_or_else(|| format!("列 {}", column + 1));
                let mark = if first { "▸ " } else { "  " };
                lines.push(clip(&format!("{mark}{key}   {value}"), 340));
                first = false;
            }
        }
    }
    if lines.is_empty() && !headings.is_empty() {
        lines.push(clip(&headings.join(" · "), 340));
    }
    if partial || input.peek().is_some() {
        lines.push("… 预览已截取".into());
    }
    Ok(lines.join("\r\n"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn quotes_crlf_and_variable_width() -> Result<()> {
        let csv = "a,b,c\r\n\r\n1,\"two,2\",3\r\n\"a\"\"b\",\"hi\r\nthere\",\r\nx\"y,z";
        assert_eq!(
            render(csv, ',', false, &Cancel::default())?,
            "a │ b │ c\r\n1 │ two,2 │ 3\r\na\"b │ hi↵there │ \r\nx\"y │ z"
        );
        assert_eq!(
            render("A\t\"B\tC\"\tD", '\t', false, &Cancel::default())?,
            "A │ B⇥C │ D"
        );
        Ok(())
    }

    #[test]
    fn wide_rows_use_headings() -> Result<()> {
        let cancel = Cancel::default();
        assert_eq!(
            render("甲,乙,丙,丁", ',', false, &cancel)?,
            "甲 · 乙 · 丙 · 丁"
        );
        assert_eq!(
            render("甲,,丙,丁\n1,2,,4\n,5", ',', false, &cancel)?,
            "▸ 甲   1\r\n  列 2   2\r\n  丁   4\r\n▸ 列 2   5"
        );
        Ok(())
    }

    #[test]
    fn limits_and_cancel() -> Result<()> {
        let cancel = Cancel::default();
        let data = format!("{}\"未完", "甲,".repeat(32));
        let out = render(&data, ',', false, &cancel)?;
        assert!(out.ends_with("预览已截取") && !out.contains("未完"));
        let out = render(&"A,B,C\n".repeat(200), ',', false, &cancel)?;
        assert_eq!(out.lines().count(), LINES + 1);
        let out = render(&"甲".repeat(999), ',', false, &cancel)?;
        assert_eq!(out.chars().count(), 61);
        assert_eq!(render("\"a,b", ',', true, &cancel)?, "a,b\r\n… 预览已截取");
        cancel.stop();
        assert!(render("1", ',', false, &cancel).is_err());
        Ok(())
    }
}
