//! One-time keys stay out of preferences and out of the UI action payload.
//! The worker touches disk, the desktop thread only presents its result.
use super::*;
use foldarc::preferences::cache::{self as temp, Kind};
use serde_json::json;
use std::sync::mpsc;

pub(super) struct Job {
    root: PathBuf,
    cleaning: bool,
    answer: mpsc::Receiver<(Value, Option<String>)>,
}

fn size(bytes: u64) -> String {
    for (factor, unit) in [(1 << 30, "GiB"), (1 << 20, "MiB"), (1 << 10, "KiB")] {
        if bytes >= factor {
            return format!("{:.1} {unit}", bytes as f64 / factor as f64);
        }
    }
    format!("{bytes} B")
}

impl Window {
    fn mask_cache_key(&self, show: bool) -> Result<()> {
        unsafe {
            (self.ui.api.text_input_set_password)(self.ui.find(c"pwd"), i32::from(!show));
        }
        self.ui.set(c"cacheReveal", &show)
    }

    pub(super) fn cache_sync(&self) -> Result<()> {
        self.ui.set(c"pwdText", &"")?;
        self.mask_cache_key(false)?;
        if self.settings && self.section == 3 {
            self.start_cache(None)?;
        }
        Ok(())
    }

    fn start_cache(&self, clean: Option<Option<Kind>>) -> Result<()> {
        let root = temp::root();
        self.ui.set(c"cacheRoot", &root.to_string_lossy())?;
        let mut slot = self.cache_job.borrow_mut();
        if let Some(previous) = slot.as_ref()
            && previous.root == root
            && (clean.is_none() || previous.cleaning)
        {
            return Ok(());
        }
        let station = self.providers().into_iter().find(|s| s.id == "station");
        let hwnd = self.ui.hwnd as usize;
        let (tx, answer) = mpsc::channel();
        let dir = root.clone();
        self.ui.set(
            c"cacheUsage",
            &json!({"Albums":"…","Transfers":"…","Edits":"…","Station":"…"}),
        )?;
        std::thread::Builder::new()
            .name("foldarc-cache".into())
            .spawn(move || {
                let error = clean
                    .and_then(|kind| temp::clean(&dir, kind).err())
                    .map(|e| e.to_string());
                let bytes = temp::usage(&dir);
                let shelf = station
                    .map(|s| {
                        s.list()
                            .map(|l| format!("{} / {} MiB", size(l.usage), s.mib))
                            .unwrap_or_else(|_| "—".into())
                    })
                    .unwrap_or_else(|| "—".into());
                let data = json!({"Albums":size(bytes.preview),"Transfers":size(bytes.transfer),
                          "Edits":size(bytes.nested),"Station":shelf});
                if tx.send((data, error)).is_ok() {
                    unsafe {
                        PostMessageW(hwnd as _, worker::WAKE, 0, 0);
                    }
                }
            })?;
        *slot = Some(Job {
            root,
            cleaning: clean.is_some(),
            answer,
        });
        Ok(())
    }

    pub(super) fn poll_cache(&mut self) -> Result<()> {
        let slot = self.cache_job.get_mut();
        let Some(job) = slot.as_ref() else {
            return Ok(());
        };
        let data = match job.answer.try_recv() {
            Err(mpsc::TryRecvError::Empty) => return Ok(()),
            Err(mpsc::TryRecvError::Disconnected) => (json!({}), Some("缓存统计失败".to_string())),
            Ok(result) => result,
        };
        let show = self.settings && self.section == 3 && job.root == temp::root();
        *slot = None;
        if show {
            self.ui.set(c"cacheUsage", &data.0)?;
            self.ui.paint();
        }
        if let Some(message) = data.1 {
            self.notice(&message)?;
        }
        Ok(())
    }

    fn change_temp(&mut self, base: Option<PathBuf>) -> Result<()> {
        let location = if let Some(path) = base {
            temp::probe(&path)?;
            let name = path.to_str().filter(|v| v.len() < 8192).ok_or("路径无效")?;
            name.to_owned()
        } else {
            String::new()
        };
        let previous = self.cfg["TempRoot"].take();
        self.cfg["TempRoot"] = json!(location);
        if let Err(e) = self.persist() {
            self.cfg["TempRoot"] = previous;
            return Err(e);
        }
        temp::configure(&self.cfg);
        self.ui.set(c"cfg", &self.cfg)?;
        self.start_cache(None)
    }

    pub(super) fn cache_command(&mut self, cmd: &Command) -> Result<()> {
        if self.section != 3 || !self.settings {
            return Ok(());
        }
        let owner = self.ui.hwnd;
        match cmd.op.as_str() {
            "cacheOpen" => {
                let paths = picker::choose(owner, false)?;
                if paths.is_empty() {
                    return Ok(());
                }
                let mut open = Command::open(paths);
                open.password = self.ui.input(c"pwd");
                self.ui.set(c"pwdText", &"")?;
                self.mask_cache_key(false)?;
                self.command(open)
            }
            "cacheEye" => self.mask_cache_key(cmd.id != 0),
            "cachePick" => {
                if let Some(base) = shell::folder(owner, self.tr("选择临时解压根目录"))? {
                    self.change_temp(Some(base))?;
                }
                Ok(())
            }
            "cacheReset" => self.change_temp(None),
            "cacheShow" | "cacheNested" => {
                let dir = temp::directory((cmd.op == "cacheNested").then_some(Kind::Nested))?;
                shell::open_external(owner, &dir)
            }
            "cacheScan" => self.start_cache(None),
            "cacheClean" => {
                let (kind, title) = match cmd.value.as_str() {
                    "albums" => (Some(Kind::Preview), "清理外部预览副本？"),
                    "transfers" => (Some(Kind::Transfer), "清理拖出副本？"),
                    "" => (None, "清理已完成的缓存？"),
                    _ => return Ok(()),
                };
                let detail = self
                    .tr("请先完成粘贴、拖放或外部查看。清理后无法撤销。")
                    .to_owned();
                self.ask(
                    "delete",
                    [title, &detail, "原文件、嵌套压缩包和插件数据都会保留。"],
                    ["清理", "", "", ""],
                    move |window, n| {
                        if n == 1 {
                            window.start_cache(Some(kind))?;
                        }
                        Ok(())
                    },
                )
            }
            _ => Ok(()),
        }
    }

    pub(super) fn verify_cache(&mut self, out: &std::path::Path) -> Result<()> {
        self.click(c"tab3", false)?;
        if self.section != 3 {
            return Err("无法打开密码与缓存".into());
        }
        let end = std::time::Instant::now() + std::time::Duration::from_secs(3);
        while self.cache_job.get_mut().is_some() {
            self.poll_cache()?;
            if std::time::Instant::now() > end {
                return Err("缓存统计超时".into());
            }
            std::thread::yield_now();
        }
        self.shot(out, "password-cache")?;
        self.ui.set(c"pwdText", &"not-for-settings")?;
        self.click(c"pwdEye", false)?;
        let base = std::path::absolute(out)?;
        self.change_temp(Some(base.clone()))?;
        if temp::root().parent() != Some(base.as_path())
            || self.ui.input(c"pwd") != "not-for-settings"
        {
            return Err("临时目录选择或密码框异常".into());
        }
        self.ui.paint();
        self.click(c"resetTemp", false)?;
        if self.cfg["TempRoot"] != "" {
            return Err("未能恢复默认临时目录".into());
        }
        self.click(c"clear", false)?;
        if self.dialog.is_none() {
            return Err("清理缺少确认".into());
        }
        self.command(Command::new("esc"))?;
        self.click(c"tab0", false)?;
        if !self.ui.input(c"pwd").is_empty()
            || std::fs::read_to_string(self.profile.join("settings.json"))?
                .contains("not-for-settings")
        {
            return Err("一次性密码未清除".into());
        }
        Ok(())
    }
}
