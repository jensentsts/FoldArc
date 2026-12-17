use super::*;

impl Window {
    pub(super) fn review_edit(&mut self) -> Result<()> {
        let copy = &self.view["editCopy"];
        let detail = copy["path"]
            .as_str()
            .ok_or("没有待检查的编辑副本")?
            .to_owned();
        let (title, note, primary, action, export) = if copy["blocked"] == true {
            (
                "文件被占用或无法检查",
                "请保存并关闭外部程序后重试。",
                "重新检查",
                "reviewEdit",
                "",
            )
        } else if copy["changed"] == true && copy["conflict"] == true {
            (
                "草稿已变化",
                "无法写回，请另存或保留副本。",
                "另存副本",
                "exportEdit",
                "",
            )
        } else if copy["changed"] == true {
            (
                "外部文件已修改",
                "仅更新草稿，保存压缩包后生效。",
                "写入草稿",
                "applyEdit",
                "另存副本",
            )
        } else {
            (
                "外部文件已关闭？",
                "未发现修改。请先关闭外部程序。",
                "清理副本",
                "cleanEdit",
                "",
            )
        };
        self.ask(
            "externalEdit",
            [title, &detail, note],
            [primary, export, "保留副本", ""],
            move |w, n| {
                let cmd = match n {
                    1 if action != "exportEdit" => Command::new(action),
                    1 | 2 => {
                        let Some(folder) = shell::folder(w.ui.hwnd, w.tr("选择另存副本的文件夹"))?
                        else {
                            return Ok(());
                        };
                        Command {
                            paths: vec![folder],
                            ..Command::new("exportEdit")
                        }
                    }
                    3 => Command::new("keepEdit"),
                    _ => return Ok(()),
                };
                w.dispatch(cmd)
            },
        )
    }
}
