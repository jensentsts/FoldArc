use super::*;

use foldarc::session::{EditProbe, EditReview};
use std::{
    collections::HashMap,
    thread::JoinHandle,
    time::{Duration, Instant, SystemTime},
};

type Observation = ((u64, SystemTime), Option<EditReview>);

#[derive(Default)]
pub(super) struct Monitor {
    probe: Option<EditProbe>,
    stamp: Option<(u64, SystemTime)>,
    shown: HashMap<PathBuf, EditReview>,
    task: Option<JoinHandle<Option<Observation>>>,
    cancel: Cancel,
    next: Option<Instant>,
    foreground: bool,
}

impl Monitor {
    pub(super) fn active(&self) -> bool {
        self.probe.is_some()
    }

    fn reset(&mut self) {
        self.cancel.stop();
        self.task = None;
        self.stamp = None;
        self.next = None;
    }

    pub(super) fn update(&mut self, probe: Option<EditProbe>, op: &str) -> bool {
        let changed =
            self.probe.as_ref().map(EditProbe::path) != probe.as_ref().map(EditProbe::path);
        if changed || op == "reviewEdit" {
            self.reset();
        }
        if matches!(op, "applyEdit" | "exportEdit" | "keepEdit" | "cleanEdit")
            && let Some(old) = &self.probe
        {
            self.shown.remove(old.path());
        }
        if op == "reviewEdit"
            && let Some(p) = &probe
            && let Some(r) = p.reviewed()
        {
            self.shown.insert(p.path().to_owned(), r);
        }
        self.probe = probe;
        changed
    }

    pub(super) fn focus(&mut self, foreground: bool) {
        if self.foreground != foreground {
            self.foreground = foreground;
            self.reset();
        }
    }

    pub(super) fn poll(&mut self) -> Option<EditReview> {
        let probe = self.probe.as_ref()?;
        if let Some(task) = &self.task {
            if !task.is_finished() {
                return None;
            }
            let (stamp, review) = self.task.take()?.join().ok()??;
            self.stamp = Some(stamp);
            let review = review?;
            if self.shown.get(probe.path()) == Some(&review) {
                return None;
            }
            self.shown.insert(probe.path().to_owned(), review.clone());
            return Some(review);
        }
        let now = Instant::now();
        if self.next.is_none_or(|t| t <= now) {
            let probe = probe.clone();
            let stamp = self.stamp;
            self.next = Some(now + Duration::from_secs(1));
            self.cancel = Cancel::default();
            let cancel = self.cancel.clone();
            self.task = std::thread::Builder::new()
                .name("edit-check".into())
                .spawn(move || probe.scan(stamp, &cancel).ok())
                .ok();
        }
        None
    }
}

impl Window {
    pub(super) fn review_edit(&mut self) -> Result<()> {
        self.show_review(None)
    }

    pub(super) fn show_review(&mut self, review: Option<EditReview>) -> Result<()> {
        let changed = review.is_some() || self.view["editCopy"]["changed"] == true;
        let copy = &self.view["editCopy"];
        let detail = copy["path"]
            .as_str()
            .ok_or("没有待检查的编辑副本")?
            .to_owned();
        let (title, note, primary, action, export) = if review.is_none() && copy["blocked"] == true
        {
            (
                "文件被占用或无法检查",
                "请保存并关闭外部程序后重试。",
                "重新检查",
                "reviewEdit",
                "",
            )
        } else if changed && copy["conflict"] == true {
            (
                "草稿已变化",
                "无法写回，请另存或保留副本。",
                "另存副本",
                "exportEdit",
                "",
            )
        } else if changed {
            (
                "外部文件已修改",
                "请先保存并关闭外部文档。写入草稿后仍需保存压缩包。",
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
                let mut cmd = match n {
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
                cmd.edit_review = review.map(Box::new);
                w.dispatch(cmd)
            },
        )
    }
}
