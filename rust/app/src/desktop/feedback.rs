//! Keep the actionable part of a failure visible without distorting the
//! current list. The original error remains available in a read-only pane.
use super::*;

pub(super) fn reason(message: &str) -> &'static str {
    let lower = message.to_ascii_lowercase();
    let has = |tokens: &[&str]| tokens.iter().any(|s| lower.contains(s));
    if has(&[
        "(os error 5)",
        "0x80070005",
        "access is denied",
        "permission denied",
        "拒绝访问",
        "没有访问权限",
    ]) {
        "没有访问权限"
    } else if has(&[
        "(os error 2)",
        "(os error 3)",
        "0x80070002",
        "0x80070003",
        "系统找不到",
        "no such file",
        "文件不存在",
        "路径不存在",
    ]) {
        "找不到文件或文件夹"
    } else if has(&[
        "(os error 80)",
        "(os error 183)",
        "0x800700b7",
        "already exists",
        "同名文件已存在",
    ]) {
        "同名文件或文件夹已存在"
    } else if has(&[
        "(os error 32)",
        "0x80070020",
        "另一个程序正在使用",
        "sharing violation",
    ]) {
        "文件正在使用"
    } else if has(&[
        "(os error 112)",
        "0x80070070",
        "磁盘空间不足",
        "not enough space",
    ]) {
        "磁盘空间不足"
    } else {
        "文件操作失败"
    }
}

fn short_line(message: &str) -> String {
    let single = message.split_whitespace().collect::<Vec<_>>().join(" ");
    let cost = |c: char| if c.is_ascii() { 1 } else { 2 };
    if single.chars().map(cost).sum::<usize>() <= 40 {
        return single;
    }
    let mut width = 0;
    let left: String = single
        .chars()
        .take_while(|&c| {
            width += cost(c);
            width <= 16
        })
        .collect();
    width = 0;
    let tail: Vec<char> = single
        .chars()
        .rev()
        .take_while(|&c| {
            width += cost(c);
            width <= 21
        })
        .collect();
    format!("{left}…{}", tail.into_iter().rev().collect::<String>())
}

impl Window {
    pub(super) fn notice(&mut self, s: &str) -> Result<()> {
        let s = match s.trim() {
            "已取消操作" | "操作已取消" | "已取消" => "",
            s => s,
        };
        if self.notice == s {
            return Ok(());
        }
        self.notice = s.to_owned();
        let title = self.tr(reason(s));
        // Prefer the affected file over a second copy of the OS error code.
        let context = s.lines().next().unwrap_or_default();
        let summary = short_line(self.tr(context));
        self.ui.set(c"failureTitle", &title)?;
        self.ui.set(c"notice", &summary)
    }

    pub(super) fn error_details(&mut self) -> Result<()> {
        if self.notice.is_empty() {
            return Ok(());
        }
        let body = wide(&self.notice);
        let title = reason(&self.notice);
        self.ask(
            "failure",
            [title, "", ""],
            ["确定", "", "", ""],
            |app, _| {
                unsafe {
                    (app.ui.api.text_area_set_text)(app.ui.find(c"failureBody"), wide("").as_ptr());
                }
                app.notice("")
            },
        )?;
        let area = self.ui.find(c"failureBody");
        unsafe {
            (self.ui.api.text_area_set_read_only)(area, 1);
            (self.ui.api.text_area_set_text)(area, body.as_ptr());
        }
        self.ui.paint();
        Ok(())
    }

    pub(super) fn show_progress(&mut self, op: &str) -> Result<()> {
        let status = match op {
            "updateMenu" | "updateModern" => "正在更新右键菜单…",
            "updateZipPreview" | "switchZipPreview" => "正在更新 ZIP 预览…",
            "updateAssociations" => "正在更新文件关联…",
            "importHistory" => "正在导入旧版记录…",
            "deleteLocal" | "remove" => "正在删除…",
            "copyHere" | "exportCopy" | "exportRoot" => "正在复制",
            "moveHere" => "正在移动…",
            "smart" | "extract" => "正在解压",
            "save" => "正在保存压缩包",
            "mount" | "shellMount" => "正在挂载镜像…",
            "eject" => "正在弹出镜像…",
            "test" => "正在校验",
            _ => "正在读取",
        };
        self.ui.set(c"busyLabel", &self.tr(status))?;
        self.busy = true;
        self.ui.set(c"busy", &true)?;
        self.update_progress(
            matches!(
                op,
                "updateMenu"
                    | "updateAssociations"
                    | "updateModern"
                    | "updateZipPreview"
                    | "switchZipPreview"
            )
            .then_some(0),
        )?;
        if self.live {
            unsafe {
                SetTimer(self.ui.hwnd, TIMER, 64, None);
            }
        }
        Ok(())
    }

    pub(super) fn update_progress(&self, percent: Option<usize>) -> Result<()> {
        let value = percent.map_or(-1, |n| n.min(100) as i32);
        self.ui.set(c"taskPercent", &value)?;
        if value < 0 {
            static START: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();
            let t = START
                .get_or_init(std::time::Instant::now)
                .elapsed()
                .as_millis()
                % 2400;
            self.ui
                .set(c"taskOffset", &(t.abs_diff(1200) as f32 / 1200.))?;
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn classify_shell_and_io_failures() {
        assert_eq!(
            reason("open X: Access is denied. (os error 5)"),
            "没有访问权限"
        );
        assert_eq!(reason("无法删除 (0x80070020)"), "文件正在使用");
        assert_eq!(reason("无法读取 (os error 3)"), "找不到文件或文件夹");
        assert_eq!(reason("read (os error 50)"), "文件操作失败");
        assert_eq!(reason("无法移入回收站，已停止删除"), "文件操作失败");
    }

    #[test]
    fn banner_has_one_line_and_preserves_the_filename() {
        assert_eq!(short_line(" 123\n 456\t789 "), "123 456 789");
        let value = short_line(&format!("E:\\项目\\{}\\最终版本.zip", "示例".repeat(100)));
        assert!(
            value.starts_with("E:\\项目\\")
                && value.ends_with("最终版本.zip")
                && value.contains('…')
        );
    }
}
