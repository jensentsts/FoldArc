use super::*;
use crate::releases::entries;

impl Window {
    pub(super) fn show_release(&mut self, version: &str) -> Result<()> {
        let lang = self.locale();
        let mut data = layout::about();
        data["Changes"] = Value::Array(entries().iter().map(|e| e.summary(lang)).collect());
        if !version.is_empty() {
            let entry = entries()
                .iter()
                .find(|entry| entry.version() == version)
                .ok_or("版本记录不存在")?;
            entry.add_detail(lang, &mut data);
        }
        self.ui.set(c"about", &data)?;
        self.release_detail = !version.is_empty();
        if self.release_detail {
            self.ui.paint();
            unsafe {
                (self.ui.api.debug_scroll_set)(self.ui.find(c"releaseScroll"), 0.);
            }
        }
        Ok(())
    }
}
