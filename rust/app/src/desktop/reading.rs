//! Search an explicitly requested, selectable copy of a preview. Keep the
//! displayed bitmap mounted so closing search preserves zoom, pan and page.
use super::{Command, Result, Window, wide};

#[derive(Default)]
pub(super) struct Reading {
    text: String,
    query: String,
    matches: Vec<(i32, i32)>,
    current: usize,
}

impl Reading {
    fn seek(&mut self, term: &str, forward: bool) -> Option<(i32, i32)> {
        if self.query != term {
            self.matches.clear();
            self.query = term.to_string();
            if term.is_empty() {
                return None;
            }
            let text = self.text.to_ascii_lowercase();
            let needle = term.to_ascii_lowercase();
            let len = needle.encode_utf16().count() as i32;
            let (mut prev, mut units) = (0, 0);
            for (offset, _) in text.match_indices(&needle).take(10_000) {
                units += text[prev..offset].encode_utf16().count() as i32;
                self.matches.push((units, units + len));
                prev = offset;
            }
            self.current = if forward {
                0
            } else {
                self.matches.len().saturating_sub(1)
            };
        } else if !self.matches.is_empty() {
            let n = self.matches.len();
            self.current = if forward {
                (self.current + 1) % n
            } else {
                (self.current + n - 1) % n
            };
        }
        self.matches.get(self.current).copied()
    }
}

impl Window {
    pub(super) fn can_read(&self) -> bool {
        !self.last_text.is_empty()
            || self
                .pdf
                .as_ref()
                .is_some_and(|p| p.book.is_some() || p.is_slides())
    }
    pub(super) fn close_reading(&mut self) -> Result<()> {
        if self.reading.take().is_some() {
            let ui = &self.ui;
            unsafe {
                (ui.api.window_focus_widget)(ui.win, 0);
                (ui.api.text_area_set_text)(ui.find(c"readBody"), wide("").as_ptr());
            }
            ui.set(c"reading", &false)?;
            ui.set(c"readQuery", &"")?;
            ui.set(c"readCount", &"")?;
            unsafe {
                (ui.api.window_relayout)(ui.win);
            }
        }
        Ok(())
    }
    pub(super) fn toggle_reading(&mut self) -> Result<()> {
        if self.reading.is_some() {
            return self.close_reading();
        }
        if let Some(p) = &mut self.pdf {
            if p.turning {
                return Ok(());
            }
            if p.is_slides() && self.last_text.is_empty() {
                p.turning = true;
                self.workers.slides(p);
                return self.sync_pdf();
            }
        }
        let text = if let Some(book) = self.pdf.as_ref().and_then(|p| p.book.as_ref()) {
            book.text()
        } else {
            self.last_text.clone()
        };
        if text.is_empty() {
            return Ok(());
        }
        let ui = &self.ui;
        ui.set(c"reading", &true)?;
        unsafe {
            (ui.api.window_relayout)(ui.win);
            let body = ui.find(c"readBody");
            (ui.api.text_area_set_text)(body, wide(&text).as_ptr());
            (ui.api.text_area_set_selection)(body, 0, 0);
        }
        self.reading = Some(Reading {
            text,
            ..Reading::default()
        });
        ui.focus(c"readQuery");
        Ok(())
    }
    pub(super) fn read_find(&mut self, forward: bool) -> Result<()> {
        let Some(state) = &mut self.reading else {
            return Ok(());
        };
        let query = self.ui.input(c"readQuery");
        let hit = state.seek(&query, forward);
        let count = if query.is_empty() {
            String::new()
        } else if hit.is_some() {
            format!(
                "{}/{}{}",
                state.current + 1,
                state.matches.len(),
                if state.matches.len() == 10000 {
                    "+"
                } else {
                    ""
                }
            )
        } else {
            "0/0".to_owned()
        };
        self.ui.set(c"readCount", &count)?;
        let (a, b) = hit.unwrap_or_default();
        unsafe {
            (self.ui.api.text_area_set_selection)(self.ui.find(c"readBody"), a, b);
            (self.ui.api.window_invalidate)(self.ui.win);
        }
        Ok(())
    }
    pub(super) fn page_step(&mut self, forward: bool, sheet: bool) -> Result<()> {
        let Some(pdf) = &self.pdf else { return Ok(()) };
        let number = if sheet {
            pdf.book
                .as_ref()
                .and_then(|b| b.neighbor(pdf.page, forward))
                .unwrap_or(0)
        } else if forward {
            pdf.page + 1
        } else {
            pdf.page - 1
        };
        if number > 0 && number <= pdf.pages {
            self.turn_pdf(&Command {
                id: number as usize,
                ..Command::new("previewPage")
            })?;
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn search_counts_utf16_and_wraps_in_both_directions() {
        let mut s = Reading {
            text: "📄报告 A报告".into(),
            ..Reading::default()
        };
        assert_eq!(s.seek("报告", true), Some((2, 4)));
        assert_eq!(s.seek("报告", false), Some((6, 8)));
        assert_eq!(s.seek("报告", true), Some((2, 4)));
        assert_eq!(s.seek("a", true), Some((5, 6)));
        assert_eq!(s.seek("", false), None);
    }
}
