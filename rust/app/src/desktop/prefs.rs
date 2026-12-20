use super::*;
use foldarc::preferences;
use std::ffi::CString;

impl Window {
    pub(super) fn persist(&self) -> Result<()> {
        if self.profile.as_os_str().is_empty() {
            return Ok(());
        }
        // A layout change in another window must not restore a disabled provider.
        let mut saved = self.cfg.clone();
        providers::copy_preview_options(&preferences::read(&self.profile), &mut saved);
        preferences::write(&self.profile, &saved)
    }
    pub(super) fn apply_preferences(&self) -> Result<()> {
        preferences::cache::configure(&self.cfg);
        let ui = &self.ui;
        let index = self.cfg["Language"].as_u64().unwrap_or_default().min(2) as usize;
        let name = [c"zh-CN", c"en", c"ja"][index];
        let data = CString::new(
            [
                include_str!(concat!(env!("OUT_DIR"), "/zh.txt")),
                include_str!(concat!(env!("OUT_DIR"), "/en.txt")),
                include_str!(concat!(env!("OUT_DIR"), "/ja.txt")),
            ][index],
        )?;
        unsafe {
            (ui.api.page_load_language_string)(ui.page, name.as_ptr(), data.as_ptr());
            (ui.api.page_set_locale)(ui.page, name.as_ptr());
            let tip =
                self.tr("空格组合关键词，双引号匹配短语。示例：报告 ext:pdf,xlsx -草稿 或 *.zip");
            (ui.api.widget_set_tooltip)(ui.find(c"find"), wide(tip).as_ptr());
            let img = ui.find(c"picture");
            (ui.api.gh_img_view_set_checkerboard)(img, i32::from(self.cfg["Checker"] == true));
            (ui.api.gh_img_view_set_wheel_zoom_enabled)(img, 0);
            (ui.api.gh_img_view_set_wheel_zoom_smooth_ms)(
                img,
                if self.cfg["Smooth"] == true {
                    120.0
                } else {
                    0.0
                },
            );
        }
        ui.set(c"showPreview", &self.peek)?;
        ui.set(c"showTree", &self.tree)?;
        ui.set(
            c"defaultFmt",
            &layout::position(self.cfg["Format"].as_u64().unwrap_or_default() as usize),
        )?;
        self.sync_caption();
        ui.set(c"cfg", &self.cfg)
    }
}
