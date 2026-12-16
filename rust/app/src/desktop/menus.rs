use super::*;
use serde_json::json;
impl Window {
    pub(super) fn preference(&mut self, id: usize, key: &str) -> Result<()> {
        match key {
            "theme" => {
                self.theme(["system", "light", "dark"][id.min(2)])?;
                self.cfg["Theme"] = json!(id.min(2));
            }
            "spacing" => self.cfg["TiledTight"] = json!(id == 1),
            "level" => self.cfg["Level"] = json!(id.min(3)),
            "format" => self.cfg["Format"] = json!(id.min(3)),
            "deleteMode" => self.cfg["DeleteMode"] = json!(id.min(2)),
            "reset" => {
                self.cfg = layout::defaults();
                self.theme("system")?;
                self.ui.set(c"defaultFmt", &0)?;
            }
            _ => {
                let property = match key {
                    "compact" => "Compact",
                    "packed" => "HidePacked",
                    "reveal" => "Reveal",
                    "deleteKeys" => "DisableDeleteKeys",
                    "quickDelete" => "QuickDelete",
                    _ => return Ok(()),
                };
                self.cfg[property] = json!(self.cfg[property] != true);
            }
        }
        self.ui.set(c"cfg", &self.cfg)?;
        self.layout()
    }
    pub(super) fn menu(&mut self, new: bool) -> Result<()> {
        if new {
            if self.is("locked") || self.is("computer") {
                return self.command(Command::new("new"));
            }
            match shell::menu(
                self.ui.hwnd,
                &[
                    "文件夹",
                    "独立压缩包",
                    "",
                    "文本文档",
                    "Markdown",
                    "其他文件…",
                ],
            ) {
                1 => self.edit("mkdir"),
                2 => self.command(Command::new("new")),
                n @ 4..=6 => {
                    self.edit("newfile")?;
                    if n == 5 {
                        self.ui.set(c"newName", &"文档.md")?;
                    }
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
                    "",
                    "紧凑行距",
                ],
            ) {
                n @ 1..=4 => {
                    self.mode = n - 1;
                    self.layout()
                }
                n @ 6..=8 => self.command(Command {
                    value: ["name", "type", "size"][n - 6].into(),
                    ..Command::new("sort")
                }),
                10 => self.preference(0, "compact"),
                _ => Ok(()),
            }
        }
    }
}
