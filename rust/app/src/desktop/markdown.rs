//! Bounded Markdown presentation. File contents only reach label values and
//! the read-only source textarea, never markup, script or resource URLs.
use foldarc_core::catalog::{Cancel, Result};
use serde::Serialize;

const MAX_ROWS: usize = 96;
const MAX_COLUMNS: usize = 32;

#[derive(Serialize, Default)]
pub(crate) struct Line {
    kind: &'static str,
    text: String,
    right: String,
    third: String,
}

fn clip(text: &str, limit: usize, partial: &mut bool) -> String {
    if let Some((end, _)) = text.char_indices().nth(limit) {
        *partial = true;
        format!("{}…", &text[..end])
    } else {
        text.to_owned()
    }
}

#[derive(Default)]
struct Document {
    lines: Vec<Line>,
    columns: Vec<String>,
    table: bool,
    partial: bool,
}
impl Document {
    fn add(&mut self, kind: &'static str, text: &str) {
        if !text.is_empty() {
            self.lines.push(Line {
                kind,
                text: clip(text, 340, &mut self.partial),
                ..Default::default()
            });
        }
    }
    fn row(&mut self, row: &str) {
        let row = row.strip_suffix('|').unwrap_or(row);
        let mut input = row.split('|').map(str::trim);
        let cells: Vec<_> = input.by_ref().take(MAX_COLUMNS).collect();
        self.partial |= input.next().is_some();
        let head = !self.table;
        self.table = true;
        if head {
            self.columns.clear();
            if cells.len() > 3 {
                self.columns = cells
                    .iter()
                    .map(|s| clip(s, 28, &mut self.partial))
                    .collect();
                self.add("columns", &self.columns.join(" · "));
                return;
            }
        }
        if self.columns.is_empty() {
            self.lines.push(Line {
                kind: if head { "head" } else { "cell" },
                text: clip(cells[0], 60, &mut self.partial),
                right: clip(cells.get(1).copied().unwrap_or(""), 60, &mut self.partial),
                third: clip(
                    &cells.get(2..).unwrap_or_default().join(" · "),
                    85,
                    &mut self.partial,
                ),
            });
            return;
        }
        let mut first = true;
        for (i, value) in cells.iter().enumerate().filter(|(_, v)| !v.is_empty()) {
            if first && self.lines.last().is_some_and(|l| l.kind == "columns") {
                self.lines.pop();
            }
            if self.lines.len() == MAX_ROWS {
                self.partial = true;
                break;
            }
            let key = self
                .columns
                .get(i)
                .filter(|s| !s.is_empty())
                .cloned()
                .unwrap_or_else(|| format!("列 {}", i + 1));
            self.add(
                if first { "record" } else { "field" },
                &format!("{key}   {value}"),
            );
            first = false;
        }
    }
}

pub(super) fn render(text: &str, partial: bool, cancel: &Cancel) -> Result<(Vec<Line>, bool)> {
    let mut doc = Document {
        partial,
        ..Default::default()
    };
    let mut code = false;
    for line in text.split('\n') {
        cancel.check()?;
        if doc.lines.len() == MAX_ROWS {
            doc.partial = true;
            break;
        }
        let mut s = line.trim();
        if s.starts_with("```") || s.starts_with("~~~") {
            code = !code;
            doc.table = false;
            continue;
        }
        if code {
            doc.add("mono", &line.trim_end().replace('\t', "  "));
            continue;
        }
        if let Some(row) = s.strip_prefix('|') {
            if !row.trim_matches([' ', '|', ':', '-']).is_empty() {
                doc.row(row);
            }
            continue;
        }
        doc.table = false;
        let mut kind = "text";
        if s.starts_with('#') {
            kind = "section";
            s = s.trim_start_matches('#').trim();
        }
        let prefix = if s.starts_with("- ") || s.starts_with("* ") {
            s = &s[2..];
            "• "
        } else {
            if let Some(quote) = s.strip_prefix("> ") {
                kind = "quote";
                s = quote;
            }
            ""
        };
        doc.add(
            kind,
            &format!("{prefix}{}", s.replace("**", "").replace('\t', "  ")),
        );
    }
    Ok((doc.lines, doc.partial))
}

impl super::Window {
    pub(super) fn verify_markdown(&mut self, out: &std::path::Path) -> Result<()> {
        use super::Command;
        use std::time::{Duration, Instant};
        let folder = out.join("Markdown");
        std::fs::create_dir(&folder)?;
        let source = "# 项目周报\n\n> 12 月 17 日 · 版本检查\n\n- 已核对 **版本信息**\n- 保留原始文件\n\n|格式|数量|状态|\n|---|---:|---|\n|ZIP|12|通过|\n|7Z|8|通过|\n\n## 示例代码\n```rust\nfn main() {\n    println!(\"FoldArc\");\n}\n```\n\n|名称|类型|大小|备注|\n|图纸|PDF|2 MB|已核对|\n";
        std::fs::write(folder.join("项目周报.md"), source)?;
        self.command(Command::open(vec![folder]))?;
        self.wait_ready()?;
        let original = self.peek;
        if !original {
            self.command(Command::new("preview"))?;
            self.wait_ready()?;
        }
        let id = self.view["rows"][0]["id"]
            .as_u64()
            .ok_or("Missing Markdown sample")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        let start = Instant::now();
        loop {
            self.wait_ready()?;
            if self.last_text == source {
                break;
            }
            if start.elapsed() > Duration::from_secs(5) {
                return Err("Markdown source did not load".into());
            }
            std::thread::sleep(Duration::from_millis(5));
        }
        let verify = |window: &Self, raw: bool| -> Result<()> {
            window.ui.paint();
            let visible = |id: &std::ffi::CStr| {
                let widget = window.ui.find(id);
                widget != 0 && unsafe { (window.ui.api.debug_widget_is_visible)(widget) != 0 }
            };
            if visible(c"markdownScroll") == raw
                || visible(c"text") != raw
                || !visible(c"copyPreview")
                || window.last_text != source
            {
                return Err(format!("Markdown preview mismatch, source mode={raw}").into());
            }
            Ok(())
        };
        verify(self, false)?;
        self.shot(out, "markdown")?;
        self.click(c"markdownSource", false)?;
        verify(self, true)?;
        self.shot(out, "markdown-source")?;
        self.click(c"markdownSource", false)?;
        verify(self, false)?;
        self.click(c"expandPeek", false)?;
        verify(self, false)?;
        self.shot(out, "markdown-expanded")?;
        self.click(c"lookClose", false)?;
        if !original {
            self.command(Command::new("preview"))?;
            self.wait_ready()?;
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn markdown_structure_and_literal_code() -> Result<()> {
        let (lines, partial) = render(
            "## **标题**\r\n- 项目\n> 引用\n```md\n  **原样**\n|a|b|\n```\n~~~\n# keep\n~~~\n<img src='file:///a'>{{x}}",
            false,
            &Cancel::default(),
        )?;
        assert!(!partial);
        assert_eq!(
            lines.iter().map(|l| l.kind).collect::<Vec<_>>(),
            ["section", "text", "quote", "mono", "mono", "mono", "text"]
        );
        assert_eq!(lines[0].text, "标题");
        assert_eq!(lines[1].text, "• 项目");
        assert_eq!(lines[3].text, "  **原样**");
        assert_eq!(lines[6].text, "<img src='file:///a'>{{x}}");
        Ok(())
    }
    #[test]
    fn markdown_tables() -> Result<()> {
        let (lines, partial) = render(
            "|A|B|C|\n|:-|-:|---|\n|1|2|3|\n\n|name|a|b|c|\n|X||Y|Z|\n\n|q|w|e|r|",
            false,
            &Cancel::default(),
        )?;
        assert!(!partial);
        assert_eq!(
            lines.iter().map(|l| l.kind).collect::<Vec<_>>(),
            ["head", "cell", "record", "field", "field", "columns"]
        );
        assert_eq!(lines[1].third, "3");
        assert_eq!(lines[3].text, "b   Y");
        assert_eq!(lines[5].text, "q · w · e · r");
        Ok(())
    }
    #[test]
    fn markdown_limits() -> Result<()> {
        let cancel = Cancel::default();
        let (lines, partial) = render(
            &("界".repeat(341) + "\n" + &"|a".repeat(20000) + "\n" + &"|b|c|d|e|\n".repeat(200)),
            false,
            &cancel,
        )?;
        assert!(partial);
        assert_eq!(lines.len(), MAX_ROWS);
        assert_eq!(lines[0].text.chars().count(), 341);
        assert!(lines[0].text.ends_with('…'));
        cancel.stop();
        assert!(render("# stop", false, &cancel).is_err());
        Ok(())
    }
}
