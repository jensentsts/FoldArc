use super::*;
use std::path::Path;

impl Window {
    pub(super) fn selected_paths(&self) -> Vec<PathBuf> {
        self.view["paths"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|v| v.as_str().map(PathBuf::from))
            .collect()
    }
    pub(super) fn transfer_files(
        &mut self,
        paths: Vec<PathBuf>,
        dest: PathBuf,
        choice: Option<bool>,
    ) -> Result<()> {
        if paths.is_empty() {
            return Err("剪切板中没有文件".into());
        }
        if choice.is_none() && paths.iter().all(|p| p.parent() == Some(dest.as_path())) {
            return Ok(());
        }
        let moving = match choice {
            Some(v) => v,
            None => match shell::menu(self.ui.hwnd, &["复制", "移动"]) {
                1 => false,
                2 => true,
                _ => return Ok(()),
            },
        };
        if moving && paths.iter().all(|p| p.parent() == Some(dest.as_path())) {
            return Ok(());
        }
        self.dispatch(Command {
            paths,
            value: dest.to_string_lossy().into_owned(),
            ..Command::new(if moving { "moveHere" } else { "copyHere" })
        })
    }
    pub(super) fn local_delete(&mut self, permanent: bool) -> Result<()> {
        if self.is("ShelfTop") {
            if self.view["selected"] != 0
                && shell::confirm(self.ui.hwnd, "移除所选记录及其副本？\n原位置的文件将保留。")
            {
                return self.dispatch(Command::new("remove"));
            }
            return Ok(());
        }
        let paths = self.selected_paths();
        if paths.is_empty() {
            return Ok(());
        }
        let mut mode = if permanent {
            2
        } else {
            self.cfg["DeleteMode"].as_u64().unwrap_or(0).min(2) as usize
        };
        let what = if paths.len() == 1 {
            paths[0]
                .file_name()
                .unwrap_or_default()
                .to_string_lossy()
                .into_owned()
        } else {
            format!("已选 {} 项", paths.len())
        };
        if mode == 0 && self.cfg["QuickDelete"] != true {
            mode = match shell::message(
                self.ui.hwnd,
                &format!("将 {what} 移入回收站？\n\n选「否」可改为永久删除，随后还会再次确认。"),
                MB_YESNOCANCEL | MB_ICONQUESTION,
            ) {
                IDYES => 1,
                IDNO => 2,
                _ => return Ok(()),
            };
        } else if mode == 1 && !shell::confirm(self.ui.hwnd, &format!("将 {what} 移入回收站？"))
        {
            return Ok(());
        }
        if mode == 2
            && !shell::confirm(
                self.ui.hwnd,
                &format!("永久删除 {what}？\n将跳过回收站，无法撤销。"),
            )
        {
            return Ok(());
        }
        self.dispatch(Command {
            confirmed: mode == 2,
            id: mode,
            paths,
            ..Command::new("deleteLocal")
        })
    }
    pub(super) fn sync_caption(&self) {
        for &button in &self.nav {
            unsafe { (self.ui.api.widget_set_visible)(button, i32::from(!self.settings)) };
        }
    }
    pub(super) fn quit(&mut self) -> Result<()> {
        if let Some(p) = &self.pending {
            self.queued = None;
            p.cancel.stop();
            self.quitting = true;
            return Ok(());
        }
        if !self.is("hasDirty")
            || shell::confirm(self.ui.hwnd, "还有未保存的压缩包。\n放弃修改并退出叠卷？")
        {
            self.closed = true;
        }
        Ok(())
    }

    pub(super) fn dropped(&mut self, paths: Vec<PathBuf>) -> Result<()> {
        if paths.is_empty() || self.challenge.is_some() {
            return Ok(());
        }
        if self.settings {
            if self.section == 5 {
                return self.install_plugins(paths);
            }
            return Err("请切换到插件页添加插件，或退出设置后拖入文件".into());
        }
        if self.is("local") && !self.is("computer") {
            if self.is("ShelfTop") {
                return self.command(Command {
                    paths,
                    value: self.get("shelfID").into(),
                    ..Command::new("intoShelf")
                });
            }
            return self.transfer_files(paths, PathBuf::from(self.get("target")), None);
        }
        self.command(Command {
            paths,
            ..Command::new("drop")
        })
    }

    fn save(&self, mut cmd: Command) -> Result<Option<Command>> {
        if !self.is("archive") || self.is("locked") {
            return Err("请先关闭压缩包的只读开关".into());
        }
        let target = self.get("target");
        let owner = self.ui.hwnd;
        let input = self.ui.input(c"destination");
        let destination = Path::new(input.trim());
        cmd.volume = self.volume;
        if cmd.op == "save" && destination.is_absolute() && destination != Path::new(target) {
            cmd.paths.push(destination.to_owned());
        } else if self.is("saved")
            && self.volume == 0
            && foldarc_core::volumes::base(Path::new(target)).is_none()
            && self.view["Depth"] == 0
            && cmd.op == "save"
            && destination == Path::new(target)
        {
            match shell::message(
                owner,
                &format!("覆盖原压缩包？\n{target}\n\n选「否」可另存为。"),
                MB_YESNOCANCEL | MB_ICONQUESTION | MB_DEFBUTTON2,
            ) {
                IDYES => {
                    cmd.confirmed = true;
                    cmd.paths.push(target.into());
                }
                IDNO => {}
                _ => return Ok(None),
            }
        }
        if cmd.paths.is_empty() {
            cmd.paths = shell::files(
                owner,
                Some(if input.is_empty() { target } else { &input }),
                false,
            )?;
        }
        if cmd.paths.is_empty() {
            return Ok(None);
        }
        cmd.op = "save".into();
        cmd.password = if self.format < 2 {
            self.ui.input(c"secret")
        } else {
            String::new()
        };
        if self.is("encrypted") && cmd.password.is_empty() {
            if cmd.confirmed {
                return Err("取消加密时请另存为新文件，或输入保存密码".into());
            }
            if !shell::confirm(owner, "原包有加密文件。确定以不加密的方式保存吗？")
            {
                return Ok(None);
            }
            cmd.allow_plaintext = true;
        }
        cmd.level = self.level;
        Ok(Some(cmd))
    }

    pub(super) fn edit(&mut self, kind: &str) -> Result<()> {
        if (self.is("locked") && kind != "renameRoot") || self.is("computer") {
            return Err("请先打开可编辑的目录或压缩包".into());
        }
        let (label, init) = match kind {
            "renameRoot" => (
                if self.is("saved") {
                    "标签名称"
                } else {
                    "压缩包名称"
                },
                self.get("rootName"),
            ),
            "rename" if self.get("name").is_empty() => return Err("请选中一个项目".into()),
            "rename" => ("重命名", self.get("name")),
            "setVolume" => ("分卷大小", "100 MiB"),
            "mkdir" => ("新建目录", "新建文件夹"),
            _ => ("新建文件", "文本文件.txt"),
        };
        self.ui.set(c"editLabel", &label)?;
        self.ui.set(c"newName", &init)?;
        self.ui.set(c"edit", &kind)?;
        self.ui.paint();
        self.ui.focus(c"editName");
        self.editing = true;
        Ok(())
    }

    pub(super) fn theme(&mut self, mode: &str) -> Result<()> {
        let dark = match mode {
            "light" => false,
            "dark" => true,
            "system" => shell::system_dark(),
            _ => !self.dark,
        };
        if dark != self.dark {
            self.dark = dark;
            events::icon(&self.ui, self.theme, if dark { "sun" } else { "moon" })?;
            unsafe {
                (self.ui.api.foldarc_theme_switch)(self.ui.win, self.ui.page, i32::from(!dark));
            }
        }
        Ok(())
    }

    pub(super) fn prompt_secret(&mut self, cmd: Command, help: &str) -> Result<()> {
        self.challenge = Some(cmd);
        self.ui.set(c"keyText", &"")?;
        self.ui.set(c"keyHelp", &help)?;
        self.ui.paint();
        self.ui.focus(c"keyInput");
        Ok(())
    }

    pub(super) fn command(&mut self, mut cmd: Command) -> Result<()> {
        let owner = self.ui.hwnd;
        if self.challenge.is_some() {
            match cmd.op.as_str() {
                "esc" | "cancelKey" | "quit" => {
                    self.challenge = None;
                    self.resume = None;
                    self.ui.set(c"keyText", &"")?;
                    self.ui.set(c"keyHelp", &"")?;
                    if cmd.op == "quit" {
                        return self.quit();
                    }
                }
                "acceptKey" => {
                    let key = self.ui.input(c"keyInput");
                    if key.is_empty() {
                        return self.ui.set(c"keyHelp", &"请输入密码");
                    }
                    let mut retry = self.challenge.take().ok_or("操作已取消")?;
                    self.ui.set(c"keyText", &"")?;
                    self.ui.set(c"keyHelp", &"")?;
                    retry.password = key;
                    return self.dispatch(retry);
                }
                _ => {}
            }
            return Ok(());
        }
        if cmd.op == "esc" {
            cmd.op = if self.pending.is_some() {
                "cancel"
            } else if !self.notice.is_empty() {
                "dismiss"
            } else if self.editing {
                "cancelEdit"
            } else if self.settings {
                "settings"
            } else {
                "dismiss"
            }
            .into();
        }
        match cmd.op.as_str() {
            "quit" => return self.quit(),
            "cancel" => {
                if let Some(p) = &self.pending {
                    p.cancel.stop();
                }
                self.queued = None;
                return Ok(());
            }
            "dismiss" => return self.notice(""),
            "selectParent" => return self.ui.set(c"parentPicked", &true),
            "theme" => return self.preference(if self.dark { 1 } else { 2 }, "theme"),
            _ => {}
        }
        if let Some(p) = &self.pending {
            // A double click may arrive before the first click's selection.
            // Only queue it against the same listing. Never replay stale IDs.
            if matches!(p.op.as_str(), "select" | "all") && !self.quitting {
                // Win32 emits a final button-up click after the double click.
                // Do not let it replace the navigation we just accepted.
                if cmd.op != "select" || self.queued.as_ref().is_none_or(|q| q.op == "select") {
                    self.queued = Some(cmd);
                }
            } else if !matches!(cmd.op.as_str(), "select" | "enter") {
                return Err("正在处理上一步，可按 Esc 取消".into());
            }
            return Ok(());
        }
        self.notice("")?;
        if !self.settings
            && (cmd.op == "password"
                || self.is("needsPassword")
                    && (matches!(
                        cmd.op.as_str(),
                        "test" | "smart" | "extract" | "lock" | "copyFiles"
                    ) || cmd.op == "intoShelf" && self.view["selected"] != 0
                        || cmd.op == "enter"
                            && self.view["rows"].as_array().is_some_and(|rows| {
                                rows.iter().any(|row| {
                                    row["encrypted"] == true
                                        && if cmd.value == "picked" {
                                            row["selected"] == true
                                        } else {
                                            row["id"] == cmd.id
                                        }
                                })
                            })))
        {
            self.resume = (cmd.op != "password").then_some(cmd);
            return self.prompt_secret(Command::new("password"), "输入密码以读取加密内容");
        }
        if self.settings && cmd.op.starts_with("demo") {
            return self.demo_control(&cmd.op);
        }
        if cmd.op == "tab" {
            return self.enter_settings(cmd.id);
        }
        if self.settings
            && matches!(
                cmd.op.as_str(),
                "addPlugin"
                    | "removePlugin"
                    | "pluginToggle"
                    | "pluginFolder"
                    | "pluginPref"
                    | "reloadPlugins"
            )
        {
            return self.plugin_action(&cmd);
        }
        if self.is("ShelfTop")
            && !self.settings
            && matches!(
                cmd.op.as_str(),
                "newMenu" | "cutFiles" | "undoDelete" | "showFolder" | "systemFolder"
            )
        {
            return Ok(());
        }
        if self.settings
            && !matches!(
                cmd.op.as_str(),
                "shelf"
                    | "pref"
                    | "changes"
                    | "license"
                    | "aboutLink"
                    | "settings"
                    | "tree"
                    | "preview"
                    | "github"
                    | "home"
                    | "bench"
                    | "explore"
                    | "open"
                    | "new"
            )
        {
            return Ok(());
        }
        match cmd.op.as_str() {
            "showFolder" => return shell::open_external(owner, Path::new(self.get("target"))),
            "renameItem" => return self.edit("rename"),
            "copySelectedPaths" => {
                return shell::copy_text(
                    owner,
                    &self
                        .selected_paths()
                        .iter()
                        .map(|p| p.to_string_lossy())
                        .collect::<Vec<_>>()
                        .join("\r\n"),
                );
            }
            "asArchive" => {
                cmd.paths = self.selected_paths();
                cmd.op = "open".into();
            }
            "properties" => {
                if self.is("local") {
                    let mut paths = self.selected_paths();
                    if paths.is_empty() && !self.is("computer") {
                        paths.push(self.get("target").into())
                    }
                    return fileops::properties(&paths);
                }
                shell::message(
                    owner,
                    &format!(
                        "{}\n{}\n{}  {}",
                        self.get("previewTitle"),
                        self.get("address"),
                        self.get("previewInfo"),
                        self.get("previewSize")
                    ),
                    MB_OK | MB_ICONINFORMATION,
                );
                return Ok(());
            }
            "copyFiles" if self.is("archive") || self.view["Shelf"] == 2 => {
                return self.dispatch(Command::new("exportCopy"));
            }
            "copyFiles" if self.view["Shelf"] == 1 => return self.restore_history(),
            "copyFiles" | "cutFiles" if self.is("local") => {
                return fileops::copy(owner as usize, &self.selected_paths(), cmd.op == "cutFiles");
            }
            "paste" => {
                let (paths, cut) = fileops::paste(owner as usize)?;
                if self.is("ShelfTop") {
                    return self.dropped(paths);
                }
                if self.is("local") && !self.is("computer") {
                    return self.transfer_files(paths, self.get("target").into(), Some(cut));
                }
                if paths.is_empty() {
                    return Err("剪切板中没有文件".into());
                }
                cmd.paths = paths;
                cmd.op = if self.is("options") { "add" } else { "new" }.into();
            }
            "deleteLocal" => return self.local_delete(false),
            "remove" | "permanent" if self.is("local") => {
                if self.cfg["DisableDeleteKeys"] == true {
                    return Ok(());
                }
                return self.local_delete(cmd.op == "permanent");
            }
            "undoDelete" if !self.is("local") => return Ok(()),
            "settings" => {
                self.settings = !self.settings;
                self.sync_caption();
                self.ui.set(c"settings", &self.settings)?;
                let title = if self.settings {
                    "设置    ·    叠卷".to_owned()
                } else if self.is("home") {
                    self.get("title").into()
                } else {
                    format!("{}    —    叠卷", self.get("title"))
                };
                self.ui.title(&title);
                self.demo_sync()?;
                if self.settings {
                    self.sync_plugins()?;
                } else if std::mem::take(&mut self.plugins_changed) {
                    return self.dispatch(Command::new("providers"));
                }
                return Ok(());
            }
            "github" => {
                return shell::open_external(
                    owner,
                    Path::new("https://github.com/jensentsts/FoldArc/tree/rust"),
                );
            }

            "pref" if cmd.value == "reset" => {
                self.plugins_changed = true;
                self.preference(cmd.id, &cmd.value)?;
                self.monitor_history()?;
                return self.sync_plugins();
            }
            "pref" => return self.preference(cmd.id, &cmd.value),
            "aboutLink" | "changes" => {
                return shell::open_external(
                    owner,
                    Path::new("https://github.com/jensentsts/FoldArc/releases"),
                );
            }
            "license" => {
                return shell::open_external(
                    owner,
                    &std::env::current_exe()?.with_file_name(if cmd.id == 1 {
                        "LICENSE"
                    } else {
                        "THIRD_PARTY.txt"
                    }),
                );
            }
            "errorDetails" => {
                shell::message(owner, &self.notice, MB_OK | MB_ICONERROR);
                return Ok(());
            }
            "tree" => {
                self.tree = !self.tree;
                self.cfg["HideTree"] = Value::Bool(!self.tree);
                self.persist()?;
                self.layout()?;
                return self.ui.set(c"showTree", &self.tree);
            }
            "expandPeek" | "collapsePeek" => {
                self.expanded = cmd.op == "expandPeek";
                self.ui.set(c"peekExpanded", &self.expanded)?;
                return self.layout();
            }
            "copyPreview" => return shell::copy_text(owner, &self.last_text),
            "pickDrive" => return self.ui.set(c"drivePicked", &(cmd.id + 1)),
            "systemFolder" => {
                return shell::open_external(
                    owner,
                    Path::new(if self.is("computer") {
                        r"shell:MyComputerFolder"
                    } else {
                        self.get("target")
                    }),
                );
            }
            "collapse" | "expand" => {
                self.collapsed = !self.collapsed;
                return self.ui.set(c"collapsed", &self.collapsed);
            }
            "newMenu" | "viewMenu" => return self.menu(cmd.op == "newMenu"),
            "chooseOutput" => {
                if let Some(file) =
                    shell::files(owner, Some(&self.ui.input(c"destination")), false)?.first()
                {
                    self.ui.set(c"destination", &file.to_string_lossy())?;
                }
                return Ok(());
            }
            "volumeMenu" => {
                match shell::menu(
                    owner,
                    &[
                        "不分卷",
                        "10 MiB",
                        "100 MiB",
                        "500 MiB",
                        "1 GiB",
                        "4095 MiB",
                        "",
                        "自定义…",
                    ],
                ) {
                    8 => return self.edit("setVolume"),
                    n @ 1..=6 => {
                        return self.set_volume([0, 10, 100, 500, 1024, 4095][n - 1] << 20);
                    }
                    _ => return Ok(()),
                }
            }
            "setVolume" => {
                let n = foldarc_core::volumes::size(&cmd.value)?;
                self.set_volume(n)?;
                self.editing = false;
                return self.ui.set(c"edit", &"");
            }
            "format" => {
                self.format = cmd.id.min(layout::EXT.len() - 1);
                let file = self.ui.input(c"destination");
                let name = layout::output_name(Path::new(&file), self.format);
                return self.ui.set(c"destination", &name.to_string_lossy());
            }
            "preview" => {
                self.peek = !self.peek;
                self.cfg["HidePreview"] = Value::Bool(!self.peek);
                self.persist()?;
                self.layout()?;
                self.ui.set(c"showPreview", &self.peek)?;
                self.request_preview()?;
                self.read_preview();
                return Ok(());
            }
            "reveal" => {
                self.revealed = !self.revealed;
                unsafe {
                    (self.ui.api.text_input_set_password)(
                        self.ui.find(c"secret"),
                        i32::from(!self.revealed),
                    );
                }
                return Ok(());
            }
            "level" => {
                self.level = layout::level(cmd.id);
                return Ok(());
            }
            "fit" | "actual" => {
                let apply = if cmd.op == "fit" {
                    self.ui.api.gh_img_view_fit
                } else {
                    self.ui.api.gh_img_view_reset
                };
                unsafe {
                    apply(self.ui.find(c"picture"));
                }
                return Ok(());
            }
            "copyPath" => return shell::copy_text(owner, self.get("address")),
            "query" | "location" => {
                if cmd.op == "location" {
                    self.ui.set(c"editingPath", &true)?;
                    self.ui.paint();
                }
                if !self.is("home") {
                    self.ui.focus(if cmd.op == "query" {
                        c"query"
                    } else {
                        c"address"
                    });
                }
                return Ok(());
            }
            "edit" => return self.edit(&cmd.value),
            "cancelEdit" => {
                self.editing = false;
                return self.ui.set(c"edit", &"");
            }
            "shelfAdd" if self.is("ShelfTop") => {
                return self.dropped(shell::files(owner, None, true)?);
            }
            "open" | "add" if cmd.paths.is_empty() => {
                cmd.paths = picker::choose(owner, cmd.op == "add")?;
                if cmd.paths.is_empty() {
                    return Ok(());
                }
            }
            "pinPicker" => {
                let Some(dir) = shell::folder(owner, "将文件夹加入工作台")? else {
                    return Ok(());
                };
                cmd.paths = vec![dir];
                cmd.op = "pin".into();
            }
            "folder" | "addDir" | "extract" => {
                let prompt = match cmd.op.as_str() {
                    "folder" => "打开文件夹",
                    "addDir" => "添加文件夹",
                    _ => "选择解压位置",
                };
                let Some(dir) = shell::folder(owner, prompt)? else {
                    return Ok(());
                };
                cmd.paths = vec![dir];
                cmd.op = match cmd.op.as_str() {
                    "folder" => "open",
                    "addDir" => "add",
                    _ => "extract",
                }
                .into();
                if cmd.op == "extract" {
                    cmd.password = self.ui.input(c"secret");
                }
            }
            "smart" | "test" => cmd.password = self.ui.input(c"secret"),
            "lock" if !self.is("locked") && self.is("dirty") => {
                match shell::message(
                    owner,
                    "切换为只读前保存更改？\n\n选「否」可保留草稿并锁定。",
                    MB_YESNOCANCEL | MB_ICONQUESTION,
                ) {
                    IDYES => return self.command(Command::new("save")),
                    IDNO => {}
                    _ => return Ok(()),
                }
            }
            "save" | "saveAs" => {
                let Some(saved) = self.save(cmd)? else {
                    return Ok(());
                };
                cmd = saved;
            }
            "close" => {
                if cmd.id == 0 {
                    cmd.id = self.view["tab"].as_u64().unwrap_or_default() as usize;
                }
                if cmd.id == 0 {
                    return Ok(());
                }
                let dirty = self.view["tree"].as_array().is_some_and(|nodes| {
                    nodes
                        .iter()
                        .any(|n| n["tab"] == true && n["id"] == cmd.id && n["dirty"] == true)
                });
                if dirty {
                    if !shell::confirm(owner, "放弃当前压缩包的修改并关闭？") {
                        return Ok(());
                    }
                    cmd.confirmed = true;
                }
            }
            "remove" | "delete" | "permanent" => {
                cmd.op = "remove".into();
                if !self.is("archive") || self.is("locked") {
                    return Ok(());
                }
                if self.view["selected"] != 0
                    && !shell::confirm(owner, "从压缩包草稿移除所选项？\n原文件不会被删除。")
                {
                    return Ok(());
                }
            }
            "up" if !self.is("canUp") => return Ok(()),
            "select" | "sort" | "all" if self.is("computer") || self.is("desk") => return Ok(()),
            "refresh" | "all" if self.is("home") => return Ok(()),
            _ => {}
        }
        self.dispatch(cmd)
    }
}
