use super::{Command, Result, Window, events};

impl super::worker::PdfSource {
    // Core UI centers the bitmap. Keep the sign for a short document so
    // the page starts at the top even in a very tall or narrow inspector.
    pub(super) fn top_offset(&self, zoom: f32, span: f32) -> f32 {
        (self.height as f32 * zoom - span) / 2.
    }

    pub(super) fn wheel_target(&self, y: f32, limit: f32, steps: f32) -> Option<u32> {
        if self.turning
            || self.displayed.elapsed().as_millis() < if self.book.is_some() { 70 } else { 160 }
        {
            return None;
        }
        if steps > 0. && y >= limit - 0.5 && self.page > 1 {
            Some(self.page - 1)
        } else if steps < 0. && y <= -limit + 0.5 && self.page < self.pages {
            Some(self.page + 1)
        } else {
            None
        }
    }
}

impl Window {
    pub(super) fn blur_pdf(&self) {
        if events::in_pdf() {
            unsafe { (self.ui.api.window_focus_widget)(self.ui.win, 0) };
        }
    }

    pub(super) fn sync_pdf(&self) -> Result<()> {
        let (page, pages, turning) = self
            .pdf
            .as_ref()
            .map(|p| (p.page, p.pages, p.turning))
            .unwrap_or_default();
        for (id, forward) in [(c"prevSheet", false), (c"nextSheet", true)] {
            let target = self
                .pdf
                .as_ref()
                .and_then(|p| p.book.as_ref()?.neighbor(page, forward))
                .unwrap_or(0);
            self.ui.set(id, &target)?;
        }
        self.ui.set(c"pdfPage", &page)?;
        self.ui.set(c"pdfPages", &pages)?;
        self.ui.set(
            c"sheetName",
            &self.pdf.as_ref().map_or("", |p| p.sheet.as_str()),
        )?;
        self.ui.set(c"pdfTurning", &turning)?;
        self.ui.set(
            c"pageDraft",
            &if page == 0 {
                String::new()
            } else {
                page.to_string()
            },
        )
    }

    pub(super) fn cancel_pdf(&mut self) -> Result<()> {
        self.blur_pdf();
        if let Some(pdf) = &mut self.pdf
            && pdf.turning
        {
            self.workers.preview(None, None);
            pdf.turning = false;
        }
        self.ui.set(c"note", &"")?;
        self.sync_pdf()
    }

    pub(super) fn turn_pdf(&mut self, cmd: &Command) -> Result<()> {
        let invalid_page = self.tr("请输入有效页码").to_owned();
        let Some(pdf) = &mut self.pdf else {
            return Ok(());
        };
        if pdf.turning {
            return self.sync_pdf();
        }
        let jump = cmd.op == "jumpPreview";
        let page = if jump {
            cmd.value.trim().parse::<u32>().ok()
        } else {
            u32::try_from(cmd.id).ok()
        };
        let Some(page) = page.filter(|n| (1..=pdf.pages).contains(n)) else {
            if jump {
                self.ui
                    .set(c"note", &format!("{} (1–{})", invalid_page, pdf.pages))?;
            }
            return self.sync_pdf();
        };
        self.ui.set(c"note", &"")?;
        if page != pdf.page {
            pdf.turning = true;
            self.workers.turn(pdf, page);
        }
        self.sync_pdf()
    }
}
