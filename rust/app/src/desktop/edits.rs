use super::*;

use foldarc::session::{EditProbe, EditReview};
use std::{
    collections::HashMap,
    thread::JoinHandle,
    time::{Duration, Instant, SystemTime},
};

type Observation = (PathBuf, (u64, SystemTime), Option<EditReview>);

#[derive(Default)]
pub(super) struct Monitor {
    probes: Vec<EditProbe>,
    cursor: usize,
    stamps: HashMap<PathBuf, (u64, SystemTime)>,
    shown: HashMap<PathBuf, EditReview>,
    task: Option<JoinHandle<Option<Observation>>>,
    cancel: Cancel,
    next: Option<Instant>,
    foreground: bool,
}

impl Monitor {
    pub(super) fn active(&self) -> bool {
        !self.probes.is_empty()
    }

    fn reset(&mut self) {
        self.cancel.stop();
        self.task = None;
        self.stamps.clear();
        self.cursor = 0;
        self.next = None;
    }

    pub(super) fn update(&mut self, probe: Option<EditProbe>, op: &str) -> bool {
        let probes = probe.map(EditProbe::into_group).unwrap_or_default();
        let changed = self
            .probes
            .iter()
            .map(EditProbe::path)
            .ne(probes.iter().map(EditProbe::path));
        if changed || matches!(op, "reviewEdit" | "reviewEdits" | "externalEdit") {
            self.reset();
        }
        if matches!(
            op,
            "applyEdit"
                | "exportEdit"
                | "keepEdit"
                | "cleanEdit"
                | "launchFailed"
                | "applyEdits"
                | "cleanEdits"
                | "keepEdits"
        ) {
            for old in &self.probes {
                if !probes.iter().any(|p| p.path() == old.path()) {
                    self.shown.remove(old.path());
                }
            }
        }
        if matches!(op, "reviewEdit" | "reviewEdits") {
            for p in probes
                .iter()
                .take(if op == "reviewEdit" { 1 } else { probes.len() })
            {
                if let Some(r) = p.reviewed() {
                    self.shown.insert(p.path().to_owned(), r);
                }
            }
        }
        self.probes = probes;
        changed
    }

    pub(super) fn focus(&mut self, foreground: bool) {
        if self.foreground != foreground {
            self.foreground = foreground;
            self.reset();
        }
    }

    pub(super) fn poll(&mut self) -> Option<EditReview> {
        if !self.active() {
            return None;
        }
        if let Some(task) = &self.task {
            if !task.is_finished() {
                return None;
            }
            let (path, stamp, review) = self.task.take()?.join().ok()??;
            self.stamps.insert(path.clone(), stamp);
            let review = review?;
            if self.shown.get(&path) == Some(&review) {
                return None;
            }
            self.shown.insert(path, review.clone());
            return Some(review);
        }
        let now = Instant::now();
        if self.next.is_none_or(|t| t <= now) {
            // A locked or missing sibling must not starve the other copies.
            let probe = self.probes[self.cursor].clone();
            self.cursor = (self.cursor + 1) % self.probes.len();
            let stamp = self.stamps.get(probe.path()).copied();
            self.next =
                Some(now + Duration::from_millis((1000 / self.probes.len() as u64).max(100)));
            self.cancel = Cancel::default();
            let cancel = self.cancel.clone();
            self.task = std::thread::Builder::new()
                .name("edit-check".into())
                .spawn(move || {
                    probe
                        .scan(stamp, &cancel)
                        .ok()
                        .map(|(s, r)| (probe.path().to_owned(), s, r))
                })
                .ok();
        }
        None
    }
}

impl Window {
    pub(super) fn verify_batch_review(&mut self, out: &std::path::Path) -> Result<()> {
        use foldarc_core::pack::{Draft, Save};
        use std::fs;
        let folder = out.join("batch-editor");
        fs::create_dir(&folder)?;
        let archive = folder.join("项目资料.zip");
        let c = Cancel::default();
        let mut draft = Draft::default();
        for name in ["说明.txt", "记录.md"] {
            let source = folder.join(name);
            fs::write(&source, "before")?;
            draft.add("", &[source], &c)?;
        }
        draft.save(&archive, Save::default(), &c)?;
        let before = fs::read(&archive)?;
        let mut state = Session::default();
        state.apply(Command::open(vec![archive.clone()]), &c)?;
        state.apply(Command::new("lock"), &c)?;
        let mut files = Vec::new();
        for id in 0..2 {
            state.apply(
                Command {
                    id,
                    ..Command::new("select")
                },
                &c,
            )?;
            state.apply(Command::new("externalEdit"), &c)?;
            let path = state.frame(&[]).external.ok_or("Missing editor copy")?;
            fs::write(&path, "after")?;
            files.push(path);
        }
        // This session is detached from the window worker. Draw only review
        // frames and consume both launch requests locally.
        let mut held = Some(fs::File::open(&files[1])?);
        for (blocked, stem) in [(true, "edit-batch-blocked"), (false, "edit-batch")] {
            state.apply(Command::new("reviewEdits"), &c)?;
            let mut frame = state.frame(&[]);
            if frame.external.is_some() || frame.view["editCopy"]["blocked"] != blocked {
                return Err("Unexpected batch review state".into());
            }
            super::layout::decorate(&mut frame.view);
            state.preview_summary(&mut frame.view);
            self.draw(frame, "reviewEdits")?;
            self.review_edits()?;
            self.shot(out, stem)?;
            self.answer(&Command::new("esc"))?;
            drop(held.take());
        }
        self.quit()?;
        if self.closed || self.dialog.is_none() {
            return Err("Quit bypassed pending working copies".into());
        }
        self.answer(&Command::new("esc"))?;
        if self.closed || !files.iter().all(|file| file.is_file()) {
            return Err("Cancelling exit lost a working copy".into());
        }
        state.apply(
            Command {
                value: self.get("editTicket").to_owned(),
                ..Command::new("applyEdits")
            },
            &c,
        )?;
        if files.iter().any(|file| file.exists()) || fs::read(archive)? != before {
            return Err("Batch review did not preserve the original archive".into());
        }
        self.editor.update(None, "applyEdits");
        Ok(())
    }

    pub(super) fn review_pending(&mut self) -> Result<()> {
        self.dispatch(Command::new(if self.view["editTicket"].is_string() {
            "reviewEdits"
        } else {
            "reviewEdit"
        }))
    }

    pub(super) fn review_edits(&mut self) -> Result<()> {
        let ticket = self.get("editTicket").to_owned();
        let copies = self.view["editCopies"]
            .as_array()
            .ok_or("没有待检查的编辑副本")?;
        let blocked = copies.iter().any(|c| c["blocked"] == true);
        let conflict = copies
            .iter()
            .any(|c| c["changed"] == true && c["conflict"] == true);
        let changed = copies.iter().filter(|c| c["changed"] == true).count();
        let (title, note, primary, op) = if blocked {
            (
                "文件被占用或无法检查",
                "请保存并关闭外部程序后重试。保留副本不会写回压缩包。",
                "重新检查",
                "reviewEdits",
            )
        } else if conflict {
            (
                "草稿已变化",
                "无法写回，请另存或保留副本。",
                "检查修改",
                "reviewEdit",
            )
        } else if changed > 0 {
            (
                "外部文件已修改",
                "请确认已关闭所有外部文档。保留副本不会写回压缩包。",
                "写入草稿",
                "applyEdits",
            )
        } else {
            (
                "外部文件已关闭？",
                "尚未发现内容改动。请先保存并关闭外部程序，再清理副本。",
                "已关闭，清理副本",
                "cleanEdits",
            )
        };
        let names = copies
            .iter()
            .filter(|c| {
                if blocked {
                    c["blocked"] == true
                } else {
                    changed == 0 || c["changed"] == true
                }
            })
            .filter_map(|c| c["member"].as_str())
            .collect::<Vec<_>>();
        let detail = format!(
            "{} / {}   {}{}",
            names.len(),
            copies.len(),
            names.iter().take(3).copied().collect::<Vec<_>>().join("、"),
            if names.len() > 3 { " …" } else { "" }
        );
        self.ask(
            "externalEdit",
            [title, &detail, note],
            [primary, "", "保留副本", ""],
            move |w, n| {
                let mut cmd = match n {
                    1 => Command::new(op),
                    3 => Command::new("keepEdits"),
                    _ => return Ok(()),
                };
                if cmd.op != "reviewEdit" {
                    cmd.value = ticket;
                }
                w.dispatch(cmd)
            },
        )
    }
    pub(super) fn review_edit(&mut self) -> Result<()> {
        self.show_review(None)
    }

    pub(super) fn show_review(&mut self, review: Option<EditReview>) -> Result<()> {
        let copy = if let Some(r) = &review {
            self.view["editCopies"]
                .as_array()
                .and_then(|copies| {
                    copies
                        .iter()
                        .find(|v| v["path"].as_str().map(std::path::Path::new) == Some(r.path()))
                })
                .ok_or("没有待检查的编辑副本")?
        } else {
            &self.view["editCopy"]
        };
        let changed = review.is_some() || copy["changed"] == true;
        let path = copy["path"]
            .as_str()
            .ok_or("没有待检查的编辑副本")?
            .to_owned();
        let detail = if self.view["editCopies"]
            .as_array()
            .is_some_and(|v| v.len() > 1)
        {
            format!("{}\n{}", copy["member"].as_str().unwrap_or_default(), path)
        } else {
            path.clone()
        };
        let missing = review.is_none() && copy["missing"] == true;
        let (title, note, primary, action, export) = if missing {
            (
                "找不到文件或文件夹",
                "编辑副本不可用，请检查修改",
                "重新检查",
                "reviewEdit",
                "",
            )
        } else if review.is_none() && copy["blocked"] == true {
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
            [
                primary,
                export,
                if missing {
                    "移除所选记录"
                } else {
                    "保留副本"
                },
                "",
            ],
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
                cmd.value = path;
                cmd.edit_review = review.map(Box::new);
                w.dispatch(cmd)
            },
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use foldarc_core::pack::{Draft, Save};
    use std::fs;

    #[test]
    fn background_monitor_skips_missing_member_and_cancels_on_tab_switch() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let path = tmp.path().join("original.zip");
        let c = Cancel::default();
        let mut draft = Draft::default();
        for name in ["left.txt", "right.txt"] {
            let file = tmp.path().join(name);
            fs::write(&file, name)?;
            draft.add("", &[file], &c)?;
        }
        draft.save(&path, Save::default(), &c)?;
        let mut session = Session::default();
        session.apply(Command::open(vec![path]), &c)?;
        session.apply(Command::new("lock"), &c)?;
        let mut files = Vec::new();
        for id in 0..2 {
            session.apply(
                Command {
                    id,
                    ..Command::new("select")
                },
                &c,
            )?;
            session.apply(Command::new("externalEdit"), &c)?;
            files.push(session.frame(&[]).external.unwrap());
        }
        fs::remove_file(&files[1])?;
        fs::write(&files[0], b"review")?;
        let mut monitor = Monitor::default();
        monitor.update(session.frame(&[]).edit_probe, "externalEdit");
        monitor.focus(true);
        assert!(monitor.poll().is_none());
        session.apply(Command::new("new"), &c)?;
        assert!(monitor.update(session.frame(&[]).edit_probe, "new"));
        assert!(!monitor.active() && monitor.poll().is_none());
        session.apply(
            Command {
                id: 1,
                ..Command::new("switch")
            },
            &c,
        )?;
        monitor.update(session.frame(&[]).edit_probe, "switch");
        let start = Instant::now();
        let r = loop {
            if let Some(r) = monitor.poll() {
                break r;
            }
            if start.elapsed() > Duration::from_secs(5) {
                return Err("Missing sibling blocked editor review".into());
            }
            std::thread::sleep(Duration::from_millis(10));
        };
        assert_eq!(r.path(), files[0]);
        session.apply(
            Command {
                edit_review: Some(Box::new(r)),
                ..Command::new("applyEdit")
            },
            &c,
        )?;
        session.apply(Command::new("reviewEdit"), &c)?;
        assert_eq!(session.frame(&[]).view["editCopy"]["missing"], true);
        session.apply(Command::new("keepEdit"), &c)?;
        fs::remove_dir(files[1].parent().unwrap())?;
        Ok(())
    }
}
