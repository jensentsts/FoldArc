use super::*;
use serde_json::json;
impl Window {
    pub(super) fn preference(&mut self, id: usize, key: &str) -> Result<()> {
        match key {
            "theme" => {
                self.theme(["system", "light", "dark"][id.min(2)])?;
                self.cfg["Theme"] = json!(id.min(2));
            }
            "language" => self.cfg["Language"] = json!(id.min(2)),
            "spacing" => self.cfg["TiledTight"] = json!(id == 1),
            "level" => self.cfg["Level"] = json!(id.min(3)),
            "format" => {
                self.cfg["Format"] =
                    json!(foldarc_core::formats::ORDER.get(id).copied().unwrap_or(0))
            }
            "deleteMode" => self.cfg["DeleteMode"] = json!(id.min(2)),
            "reset" => {
                self.cfg = layout::defaults();
                self.mode = 0;
                self.tree = true;
                self.peek = true;
                self.theme("system")?;
                self.ui.set(c"defaultFmt", &0)?;
            }
            _ => {
                let property = match key {
                    "checker" => "Checker",
                    "smooth" => "Smooth",
                    "autoFit" => "AutoFit",
                    "wheel" => {
                        self.cfg["WheelZoom"] = json!(id == 1);
                        "WheelZoom"
                    }
                    "compact" => "Compact",
                    "packed" => "HidePacked",
                    "reveal" => "Reveal",
                    "deleteKeys" => "DisableDeleteKeys",
                    "quickDelete" => "QuickDelete",
                    _ => return Ok(()),
                };
                if key != "wheel" {
                    self.cfg[property] = json!(self.cfg[property] != true);
                }
            }
        }
        self.apply_preferences()?;
        self.persist()?;
        self.layout()
    }
    pub(super) fn menu(&mut self, new: bool) -> Result<()> {
        if new {
            if self.is("locked") || self.is("computer") {
                return self.command(Command::new("new"));
            }
            const BLANK: [&str; 11] = [
                "空压缩包.zip",
                "文本文档.txt",
                "文档.md",
                "Word 文档.docx",
                "Excel 工作表.xlsx",
                "PowerPoint 演示文稿.pptx",
                "表格.csv",
                "网页.html",
                "数据.json",
                "配置.ini",
                "新建文件",
            ];
            match shell::menu(
                self.ui.hwnd,
                &[
                    "文件夹",
                    "独立压缩包",
                    "",
                    "空压缩包",
                    "文本文档",
                    "Markdown",
                    "Word 文档",
                    "Excel 工作表",
                    "PowerPoint 演示文稿",
                    "CSV 表格",
                    "HTML 网页",
                    "JSON",
                    "INI 配置",
                    "其他文件…",
                ],
            ) {
                1 => self.edit("mkdir"),
                2 => self.command(Command::new("new")),
                n @ 4..=14 => {
                    self.edit("newfile")?;
                    self.ui.set(c"newName", &BLANK[n - 4])?;
                    self.ui.focus(c"editName");
                    Ok(())
                }
                _ => Ok(()),
            }
        } else {
            match shell::menu(
                self.ui.hwnd,
                &[
                    "详细信息",
                    "列表",
                    "中等图标",
                    "大图标",
                    "",
                    "按名称排序",
                    "按类型排序",
                    "按大小排序",
                    "按修改时间排序",
                    "按压缩后大小排序",
                    "",
                    "紧凑行距",
                ],
            ) {
                n @ 1..=4 => {
                    self.mode = n - 1;
                    self.cfg["Mode"] = json!(self.mode);
                    self.persist()?;
                    self.layout()
                }
                n @ 6..=10 => self.command(Command {
                    value: ["name", "type", "size", "modified", "packed"][n - 6].into(),
                    ..Command::new("sort")
                }),
                12 => self.preference(0, "compact"),
                _ => Ok(()),
            }
        }
    }
}
