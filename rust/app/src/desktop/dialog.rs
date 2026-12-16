//! Core UI owns the overlay. Pending choices never enter a nested Win32
//! message loop. The continuation consumes exactly the original request.
use super::*;
use serde_json::json;

type AnswerFn = Box<dyn FnOnce(&mut Window, usize) -> Result<()>>;
pub(super) struct Dialog {
    pub(super) destructive: bool,
    resolve: AnswerFn,
    choices: [bool; 4],
}
impl Window {
    pub(super) fn ask(
        &mut self,
        kind: &str,
        copy: [&str; 3],
        labels: [&str; 4],
        resolve: impl FnOnce(&mut Window, usize) -> Result<()> + 'static,
    ) -> Result<()> {
        if self.dialog.is_some() || self.pending.is_some() {
            return Err("请先完成当前操作".into());
        }
        let [title, detail, note] = copy;
        let destructive = matches!(
            kind,
            "permanent" | "discard" | "delete" | "uninstall" | "overwrite"
        );
        let data = json!({
            "title":self.tr(title),"detail":detail.chars().take(480).collect::<String>(),
            "note":self.tr(note),"choices":labels.map(|s|self.tr(s)),"kind":kind,
            "red":matches!(kind,"permanent"|"discard"),"info":matches!(kind,"info"|"failure")
        });
        self.pointer.clear();
        self.ui.set(c"dialog", &data)?;
        self.dialog = Some(Dialog {
            destructive,
            resolve: Box::new(resolve),
            choices: labels.map(|s| !s.is_empty()),
        });
        self.sync_caption();
        self.ui.paint();
        Ok(())
    }
    pub(super) fn answer(&mut self, cmd: &Command) -> Result<()> {
        let index = match cmd.op.as_str() {
            "answer" => cmd.id,
            "quit" | "esc" => 0,
            _ => return Ok(()),
        };
        let Some(d) = self.dialog.as_ref() else {
            return Ok(());
        };
        if index > 0 && !d.choices.get(index - 1).copied().unwrap_or(false) {
            return Ok(());
        }
        self.ui.set(c"dialog", &Value::Null)?;
        let Some(d) = self.dialog.take() else {
            return Ok(());
        };
        self.sync_caption();
        self.ui.paint();
        if index == 0 && self.settings {
            self.sync_plugins()?;
        }
        (d.resolve)(self, index)
    }
    pub(super) fn info(&mut self, title: &str, body: &str, note: &str) -> Result<()> {
        self.ask(
            "info",
            [title, body, note],
            ["确定", "", "", ""],
            |_, _| Ok(()),
        )
    }
    pub(super) fn confirm_plugin(
        &mut self,
        cmd: &Command,
        title: &str,
        note: &str,
        accept: &str,
    ) -> Result<()> {
        let mut cmd = cmd.clone();
        cmd.confirmed = true;
        let kind = if accept == "卸载" {
            "uninstall"
        } else {
            "plugin"
        };
        self.ask(
            kind,
            [title, "", note],
            [accept, "", "", ""],
            move |w, which| {
                if which == 1 {
                    w.plugin_action(&cmd)
                } else {
                    w.sync_plugins()
                }
            },
        )
    }
    pub(super) fn selected_label(&self) -> String {
        if self.view["selected"] == 1 {
            self.view["previewTitle"]
                .as_str()
                .filter(|s| !s.is_empty())
                .unwrap_or(self.get("name"))
                .to_string()
        } else {
            format!("已选 {} 项", self.view["selected"])
        }
    }
    pub(super) fn ask_local_delete(
        &mut self,
        mode: usize,
        paths: Vec<PathBuf>,
        what: String,
    ) -> Result<()> {
        let (kind, title, note, buttons) = match mode {
            2 => (
                "permanent",
                "永久删除所选项目？",
                "跳过回收站，删除后无法撤销。",
                ["永久删除", "", "", ""],
            ),
            1 => (
                "delete",
                "移入回收站？",
                "无法回收时停止删除，可按 Ctrl+Z 撤销回收。",
                ["移入回收站", "", "", ""],
            ),
            _ => (
                "delete",
                "删除所选项目？",
                "",
                ["移入回收站", "永久删除…", "", ""],
            ),
        };
        self.ask(kind, [title, &what.clone(), note], buttons, move |w, n| {
            if n == 2 {
                return w.ask_local_delete(2, paths, what);
            }
            if n == 1 {
                return w.dispatch(Command {
                    id: mode.max(1),
                    confirmed: mode == 2,
                    paths,
                    ..Command::new("deleteLocal")
                });
            }
            Ok(())
        })
    }
}
