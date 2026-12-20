use super::*;
use std::path::Path;

impl Window {
    pub(super) fn selected_paths(&self) -> Vec<PathBuf> {
        self.file_paths("paths")
    }
    pub(super) fn file_paths(&self, key: &str) -> Vec<PathBuf> {
        self.view[key]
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
        self.transfer_to(paths, dest, choice, false)
    }
    pub(super) fn transfer_to(
        &mut self,
        paths: Vec<PathBuf>,
        dest: PathBuf,
        choice: Option<bool>,
        transfer_to_peer: bool,
    ) -> Result<()> {
        if paths.is_empty() {
            return Err("剪切板中没有文件".into());
        }
        if choice.is_none() && paths.iter().all(|p| p.parent() == Some(dest.as_path())) {
            return Ok(());
        }
        let Some(moving) = choice else {
            let detail = format!("{} 项  →  {}", paths.len(), dest.display());
            return self.ask(
                "transfer",
                ["如何处理这些文件？", &detail, ""],
                ["复制", "移动", "", ""],
                move |w, n| {
                    if n == 0 {
                        return Ok(());
                    }
                    w.transfer_to(paths, dest, Some(n == 2), transfer_to_peer)
                },
            );
        };
        if moving && paths.iter().all(|p| p.parent() == Some(dest.as_path())) {
            return Ok(());
        }
        self.dispatch(Command {
            paths,
            transfer_to_peer,
            value: dest.to_string_lossy().into_owned(),
            ..Command::new(if moving { "moveHere" } else { "copyHere" })
        })
    }
    pub(super) fn local_delete(&mut self, permanent: bool) -> Result<()> {
        if self.is("ShelfTop") {
            if self.view["selected"] == 0 {
                return Ok(());
            }
            let title = if self.view["Shelf"] == 1 {
                "删除剪切板记录？"
            } else {
                "从中转站移除？"
            };
            let detail = self.selected_label();
            return self.ask(
                "delete",
                [title, &detail, "移除所选记录及其副本，原位置的文件将保留。"],
                ["移除", "", "", ""],
                |w, n| {
                    if n == 1 {
                        return w.dispatch(Command::new("remove"));
                    }
                    Ok(())
                },
            );
        }
        let paths = self.selected_paths();
        if paths.is_empty() {
            return Ok(());
        }
        let mode = if permanent {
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
        if mode == 0 && self.cfg["QuickDelete"] == true {
            return self.dispatch(Command {
                paths,
                ..Command::new("deleteLocal")
            });
        }
        self.ask_local_delete(mode, paths, what)
    }
    pub(super) fn quit(&mut self) -> Result<()> {
        if let Some(p) = &self.pending {
            self.queued = None;
            p.cancel.stop();
            self.quitting = true;
            return Ok(());
        }
        if self.is("hasCopies") {
            let roots = self.get("copyRoot").to_owned();
            let (title, action) = if self.is("hasDirty") {
                ("放弃草稿并保留编辑副本？", "放弃草稿并退出")
            } else {
                ("保留编辑副本并退出？", "保留并退出")
            };
            return self.ask(
                "discard",
                [title, &roots, "退出后可在此目录找回副本。"],
                [action, "", "", ""],
                |w, n| {
                    w.closed = n == 1;
                    Ok(())
                },
            );
        }
        if self.is("hasDirty") {
            return self.ask(
                "discard",
                ["放弃修改并退出叠卷？", "还有未保存的压缩包。", ""],
                ["放弃并退出", "", "", ""],
                |w, n| {
                    w.closed = n == 1;
                    Ok(())
                },
            );
        }
        self.closed = true;
        Ok(())
    }

    pub(super) fn dropped(&mut self, paths: Vec<PathBuf>) -> Result<()> {
        if paths.is_empty() || self.modal_open() {
            return Ok(());
        }
        if self.settings {
            if self.section == 5 {
                return self.install_plugins(paths);
            }
            return Err("请切换到插件页添加插件，或退出设置后拖入文件".into());
        }
        if self.is("local") && places::Capabilities::for_view(&self.view).files {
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

    fn save(&mut self, mut cmd: Command) -> Result<Option<Command>> {
        if !self.is("archive") || self.is("locked") {
            return Err("请先关闭压缩包的只读开关".into());
        }
        let target = self.get("target");
        let owner = self.ui.hwnd;
        let input = self.ui.input(c"destination");
        let destination = Path::new(input.trim());
        cmd.volume = self.volume;
        cmd.spanned = self.format == 0 && self.volume != 0 && self.spanned;
        if cmd.op == "save" && destination.is_absolute() && destination != Path::new(target) {
            cmd.paths.push(destination.to_owned());
        } else if self.is("saved")
            && self.volume == 0
            && self.is("canUpdate")
            && self.view["Depth"] == 0
            && cmd.op == "save"
            && destination == Path::new(target)
        {
            let path = PathBuf::from(target);
            if !cmd.confirmed && !self.overwrite_ok.contains(&path) {
                let original = target.to_owned();
                self.ask(
                    "overwrite",
                    [
                        "保存到原压缩包？",
                        &original,
                        "本次会话中再次保存此压缩包时不再询问。",
                    ],
                    ["确认覆盖", "另存为…", "", ""],
                    move |w, n| match n {
                        1 => {
                            cmd.confirmed = true;
                            w.command(cmd)
                        }
                        2 => w.command(Command::new("saveAs")),
                        _ => Ok(()),
                    },
                )?;
                return Ok(None);
            }
            cmd.confirmed = true;
            cmd.paths.push(path);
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
        let output_id = foldarc_core::formats::output(&cmd.paths[0]).ok_or("不支持此保存格式")?;
        let output_format = layout::position(output_id);
        if output_format != self.format {
            return Err("文件扩展名与所选格式不符，请检查保存路径".into());
        }
        cmd.level = if self.format == 2 {
            if self.rar_compress {
                Level::Max
            } else {
                Level::Store
            }
        } else {
            self.level
        };
        cmd.reuse_zip = self.level == self.initial_level && self.is("canUpdate");
        cmd.password = if matches!(self.format, 0 | 1 | 4) {
            self.ui.input(c"secret")
        } else {
            String::new()
        };
        if self.is("encrypted") && cmd.password.is_empty() {
            if cmd.confirmed {
                return Err("取消加密时请另存为新文件，或输入保存密码".into());
            }
            self.ask(
                "overwrite",
                [
                    "取消加密并另存为？",
                    "原压缩包中有加密文件。",
                    "新文件将不再需要密码。",
                ],
                ["取消加密并保存", "", "", ""],
                move |w, n| {
                    if n != 1 {
                        return Ok(());
                    }
                    cmd.allow_plaintext = true;
                    w.dispatch(cmd)
                },
            )?;
            return Ok(None);
        }
        Ok(Some(cmd))
    }

    pub(super) fn edit(&mut self, kind: &str) -> Result<()> {
        if (self.is("locked") && kind != "renameRoot")
            || !places::Capabilities::for_view(&self.view).create
        {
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

    fn set_settings(&mut self, open: bool) -> Result<()> {
        if !open {
            if self.release_detail {
                self.show_release(0)?;
            }
            self.tool_panel.clear();
            self.ui.set(c"pluginDetail", &0)?;
        }
        self.settings = open;
        if self.settings {
            self.compact_on_entry = self.cfg["Compact"] == true;
            self.explorer_status()?;
        }
        self.cache_sync()?;
        self.sync_caption();
        self.ui.set(c"settings", &self.settings)?;
        self.demo_sync()?;
        if self.settings {
            if matches!(self.section, 4 | 5) {
                self.refresh_preview_controls();
            }
            self.sync_plugins()?;
        } else {
            // The tree can only measure its new row height once the browser is visible.
            if self.compact_on_entry != (self.cfg["Compact"] == true) {
                self.follow_tree();
            }
            if std::mem::take(&mut self.plugins_changed) {
                return self.dispatch(Command::new("providers"));
            }
        }
        Ok(())
    }

    pub(super) fn command(&mut self, mut cmd: Command) -> Result<()> {
        if cmd.op == "togglePattern" {
            let value = cmd
                .value
                .strip_prefix("re:")
                .map(str::to_owned)
                .unwrap_or_else(|| format!("re:{}", cmd.value));
            self.ui.set(c"query", &value)?;
            self.ui.focus(c"query");
            cmd = Command {
                value,
                ..Command::new("liveSearch")
            };
        }
        if cmd.op == "refresh" && !self.settings && self.is("local") && !self.modal_open() {
            self.ui.set(c"refreshPulse", &true)?;
            unsafe {
                (self.ui.api.window_invalidate)(self.ui.win);
                SetTimer(self.ui.hwnd, REFRESH_PULSE, 170, None);
            }
        }
        if cmd.op == "textEdit" {
            self.apply_text_edit(cmd.id);
            return Ok(());
        }
        let owner = self.ui.hwnd;
        if self.dialog.is_some() {
            return self.answer(&cmd);
        }
        // A gallery page is independent of the list selection. Never send a
        // hidden list's Delete / Rename / Cut action to a different file.
        if self.gallery.is_some() && !self.settings {
            match cmd.op.as_str() {
                "quit" | "theme" | "settings" | "cancel" | "dismiss" | "errorDetails"
                | "playMedia" | "restartMedia" | "seekMedia" | "rotate" | "fit" | "actual"
                | "collapsePeek" | "turnPhoto" | "esc" => {}
                "back" | "up" => return self.set_expanded(false),
                "manager" | "bench" | "home" | "resume" | "explore" | "open" => {
                    self.set_expanded(false)?
                }
                _ => return Ok(()),
            }
        }
        if self.editing && cmd.op == "esc" {
            cmd.op = "cancelEdit".to_string();
        }
        if self.editing
            && !matches!(
                cmd.op.as_str(),
                "esc"
                    | "cancelEdit"
                    | "quit"
                    | "rename"
                    | "renameRoot"
                    | "mkdir"
                    | "newfile"
                    | "setVolume"
            )
        {
            return Ok(());
        }
        if !self.panel.is_empty() {
            if self.panel == "volume"
                && matches!(
                    cmd.op.as_str(),
                    "volumeChoice" | "setZipStyle" | "applyVolume"
                )
            {
                return self.volume_command(&cmd);
            }
            if cmd.op == "esc"
                || cmd.op == "dismissPanel"
                || (self.panel == "volume" && cmd.op == "volumeMenu")
            {
                return self.close_panel();
            }
            if !matches!(cmd.op.as_str(), "pref" | "sort" | "viewOrder") {
                self.close_panel()?;
            }
        }
        if cmd.op == "esc" && self.path_edit {
            return self.end_path();
        }
        if cmd.op == "captionOpen" {
            cmd.op = if self.is("local") && !self.is("ShelfTop") {
                "folder"
            } else {
                "open"
            }
            .into();
        }
        if self.settings
            && self.release_detail
            && self.notice.is_empty()
            && matches!(cmd.op.as_str(), "settings" | "esc" | "back")
        {
            return self.show_release(0);
        }
        if self.settings
            && self.section == 5
            && !self.tool_panel.is_empty()
            && self.dialog.is_none()
            && matches!(cmd.op.as_str(), "pluginBack" | "settings" | "esc" | "back")
        {
            self.tool_panel.clear();
            return self.ui.set(c"pluginDetail", &0);
        }
        if self.settings && self.section == 5 && cmd.op == "pluginPage" && matches!(cmd.id, 1 | 2) {
            self.tool_panel = if cmd.id == 1 { "clipboard" } else { "station" }.to_owned();
            return self.ui.set(c"pluginDetail", &cmd.id);
        }
        if self.settings && cmd.op == "back" {
            cmd.op = "settings".into();
        }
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
            } else if self.expanded {
                "collapsePeek"
            } else if events::in_pdf()
                || self.pdf.as_ref().is_some_and(|p| p.turning) && !events::in_text()
            {
                return self.cancel_pdf();
            } else if events::in_query() || self.finder.active {
                unsafe { (self.ui.api.window_focus_widget)(self.ui.win, 0) };
                return self.command(Command::new("search"));
            } else if events::in_text() {
                unsafe { (self.ui.api.window_focus_widget)(self.ui.win, 0) };
                return Ok(());
            } else if self.is("local") || self.is("archive") {
                "none"
            } else {
                "dismiss"
            }
            .into();
        }
        self.route_pane_key(&mut cmd);
        if cmd.op.starts_with("lookup") {
            return self.finder_command(&cmd);
        }
        if !self.settings && self.finder.pane {
            match cmd.op.as_str() {
                "up" => return self.command(Command::new("search")),
                "refresh" | "copyFiles" | "enter" => return self.finder_command(&cmd),
                "edit" | "remove" | "permanent" | "cutFiles" | "pasteFiles" | "properties"
                | "toggleAll" | "select" | "all" | "invert" | "none" | "selectParent"
                | "boxSelect" | "menuKey" | "addToStation" | "compressSelected" | "compress"
                | "toStation" | "intoShelf" | "paste" | "deleteLocal" | "deleteForever"
                | "delete" | "viewMenu" | "newMenu" | "undoBin" | "preview" => return Ok(()),
                _ => {}
            }
        }
        if self.is("locationGrid") && !self.settings && !self.finder.pane {
            match cmd.op.as_str() {
                "copyFiles" if self.view["driveCount"].as_u64().unwrap_or(0) > 0 => {
                    return shell::copy_text(owner, &self.location_paths());
                }
                "enter" if self.view["driveCount"] == 1 => {
                    if let Some(i) = self.location_set().iter().position(|&x| x) {
                        return self.open_location(i);
                    }
                }
                _ => {}
            }
        }
        if !self.settings
            && !self.finder.pane
            && cmd.tab_id == 0
            && !places::Capabilities::for_view(&self.view).allows(&cmd.op)
            && !(cmd.op == "compress"
                && self.split_visible()
                && self.view["panes"]["PeerView"]["selected"]
                    .as_u64()
                    .unwrap_or_default()
                    > 0)
        {
            return Ok(());
        }
        match cmd.op.as_str() {
            "answer" => return Ok(()),
            "quit" => return self.quit(),
            "cancel" => {
                if let Some(p) = &self.pending {
                    p.cancel.stop();
                }
                self.queued = None;
                return Ok(());
            }
            "dismissPanel" => return self.close_panel(),
            "dismiss" => return self.notice(""),
            "errorDetails" => return self.error_details(),
            "toggleAll" => {
                cmd.op = if self.is("allSelected") {
                    "none"
                } else {
                    "all"
                }
                .into()
            }
            "selectParent" if cmd.multi || cmd.range => return Ok(()),
            "theme" => return self.preference(if self.dark { 1 } else { 2 }, "theme"),
            _ => {}
        }
        if let Some(p) = &self.pending {
            // A double click may arrive before the first click's selection.
            // Only queue it against the same listing. Never replay stale IDs.
            if matches!(
                p.op.as_str(),
                "viewport"
                    | "panePick"
                    | "boxSelect"
                    | "boxCommit"
                    | "boxEnd"
                    | "boxCancel"
                    | "select"
                    | "all"
                    | "invert"
                    | "none"
                    | "focusNext"
                    | "focusPrev"
                    | "selectParent"
            ) && !self.quitting
            {
                // Win32 emits a final button-up click after the double click.
                // Do not let it replace the navigation we just accepted.
                if !matches!(cmd.op.as_str(), "select" | "selectParent" | "panePick")
                    || self.queued.as_ref().is_none_or(|q| {
                        matches!(q.op.as_str(), "select" | "selectParent" | "panePick")
                    })
                {
                    self.queued = Some(cmd);
                }
            } else if !matches!(
                cmd.op.as_str(),
                "select" | "selectParent" | "enter" | "panePick"
            ) {
                return Err("正在处理上一步，可按 Esc 取消".into());
            }
            return Ok(());
        }
        if cmd.tab_id != 0 || cmd.op.starts_with("pane") && !cmd.op.starts_with("panel") {
            return self.pane_command(cmd);
        }
        if cmd.op == "openPreview" {
            if !self.is("canOpenFile") || self.gallery.is_some() || self.view["selected"] != 1 {
                return Ok(());
            }
            if self.is("local") && !self.is("ShelfTop") {
                let paths = self.selected_paths();
                if let [path] = paths.as_slice() {
                    return shell::open_external(owner, path);
                }
            }
            cmd.op = "enter".into();
            cmd.value = "picked".into();
            cmd.open_in_system = true;
        }
        if cmd.op == "enter" && cmd.value == "picked" && self.is("parentPicked") {
            cmd = Command::new("up");
        }
        if !matches!(cmd.op.as_str(), "refresh" | "monitor") {
            self.notice("")?;
        }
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
        if self.settings
            && (matches!(cmd.op.as_str(), "bench" | "manager")
                || cmd.op == "home" && self.is("home"))
        {
            return self.set_settings(false);
        }
        if self.settings && cmd.op == "explorerPref" {
            return self.explorer_option(&cmd.value);
        }
        if self.settings && cmd.op.starts_with("cache") {
            return self.cache_command(&cmd);
        }
        if self.settings && cmd.op.starts_with("demo") {
            return self.demo_control(&cmd.op);
        }
        if cmd.op == "tab" {
            self.enter_settings(cmd.id)?;
            if cmd.id == 4 && !cmd.value.is_empty() {
                self.reveal_preview_option(&cmd.value);
            }
            return Ok(());
        }
        if self.settings
            && matches!(
                cmd.op.as_str(),
                "addPlugin"
                    | "removePlugin"
                    | "pluginToggle"
                    | "previewOption"
                    | "importHistory"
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
                    | "viewer"
                    | "resetviewer"
                    | "pref"
                    | "changes"
                    | "license"
                    | "binOpen"
                    | "binProperties"
                    | "aboutLink"
                    | "manageInstall"
                    | "settings"
                    | "tree"
                    | "preview"
                    | "github"
                    | "home"
                    | "bench"
                    | "explore"
                    | "manager"
                    | "resume"
                    | "folder"
                    | "open"
                    | "new"
            )
        {
            return Ok(());
        }
        match cmd.op.as_str() {
            "context" => return self.run_context(&cmd.value),
            "playMedia" | "restartMedia" | "volumeMedia" | "seekMedia" | "muteMedia" => {
                return self.media_command(&cmd);
            }
            "readPreview" => return self.toggle_reading(),
            "readFind" => return self.read_find(cmd.id != 0),
            "previewPage" | "jumpPreview" | "sheetJump" => return self.turn_pdf(&cmd),
            "browseOutline" => return self.browse_outline(cmd.id, &cmd.value),
            "showFolder" => return shell::open_external(owner, Path::new(self.get("target"))),
            "renameItem" => return self.edit("rename"),
            "revealPacked" | "copyPacked" | "copyPackedPath" | "sharePacked" => {
                let paths = self.file_paths("packedFiles");
                if paths.is_empty() {
                    return Ok(());
                }
                match cmd.op.as_str() {
                    "sharePacked" => return fileops::share(owner as usize, &paths),
                    "revealPacked" => return self.show_outputs(&paths, false),
                    "copyPacked" => fileops::copy(owner as usize, &paths, false)?,
                    _ => shell::copy_text(
                        owner,
                        &paths
                            .iter()
                            .map(|p| p.to_string_lossy())
                            .collect::<Vec<_>>()
                            .join("\r\n"),
                    )?,
                }
                self.view["status"] = "已复制".into();
                self.ui.set(c"v", &self.view)?;
                return Ok(());
            }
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
                    if paths.is_empty() && places::Capabilities::for_view(&self.view).files {
                        paths.push(self.get("target").into())
                    }
                    return fileops::properties(&paths);
                }
                let title = self.get("previewTitle").to_owned();
                let path = self.get("address").to_owned();
                let note = format!("{}    {}", self.get("previewInfo"), self.get("previewSize"));
                return self.info(&title, &path, &note);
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
                if self.is("local") && places::Capabilities::for_view(&self.view).files {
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
            "settings" => return self.set_settings(!self.settings),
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
            "changes" => return self.show_release(cmd.id),
            "manageInstall" => {
                return shell::open_external(owner, Path::new("ms-settings:appsfeatures"));
            }
            "aboutLink" => {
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
            "menuKey" => return self.keyboard_context(),
            "tree" => {
                self.tree = !self.tree;
                self.cfg["HideTree"] = Value::Bool(!self.tree);
                self.persist()?;
                self.layout()?;
                return self.ui.set(c"showTree", &self.tree);
            }
            "expandPeek" | "collapsePeek" => return self.set_expanded(cmd.op == "expandPeek"),
            "turnPhoto" => return self.step_photo(cmd.id),
            "rotate" => return self.rotate_photo(),
            "viewer" | "resetviewer" => return self.pick_viewer(cmd.op == "resetviewer"),
            "copyPreview" => return shell::copy_text(owner, &self.last_text),
            "pickDrive" | "none" | "all" | "invert" if self.is("locationGrid") => {
                return self.select_locations(&cmd);
            }
            "openLocation" if self.is("locationGrid") => return self.open_location(cmd.id),
            "pickDrive" | "openLocation" => return Ok(()),
            "address" => {
                if let Some((kind, value)) = places::resolve(&cmd.value) {
                    match kind {
                        1 => cmd.value = value,
                        2 => {
                            cmd.op = "systemLocation".to_owned();
                            cmd.value = foldarc::locations::SystemLocation::root().id().to_owned()
                        }
                        3 => return places::browse(owner, Path::new(&value)),
                        _ => {}
                    }
                }
            }
            "systemFolder" => {
                return shell::open_external(
                    owner,
                    Path::new(
                        foldarc::locations::SystemLocation::parse(self.get("systemId"))
                            .map_or(self.get("target"), |location| location.external()),
                    ),
                );
            }
            "bin" | "binOpen" => {
                return shell::open_external(owner, Path::new("shell:RecycleBinFolder"));
            }
            "binProperties" => return fileops::bin_properties(),
            "moreDirs" if self.is("local") => return self.more_local_dirs(),
            "expand" => return self.fold_tree(cmd.id),
            "collapse" if self.is("local") => return self.collapse_local_dirs(),
            "collapse" if self.is("archive") => return self.dispatch(Command::new("foldArchive")),
            "collapse" | "foldSystem" => {
                self.collapsed = !self.collapsed;
                self.ui.set(c"collapsed", &self.collapsed)?;
                if let Some(rows) = self.view["tree"].as_array_mut() {
                    for row in rows {
                        if row["op"] == "systemLocation" {
                            row["open"] = Value::Bool(!self.collapsed);
                        }
                    }
                }
                self.ui.set(c"v", &self.view)?;
                if !self.collapsed {
                    self.follow_tree();
                }
                return Ok(());
            }
            "newFolder" => return self.edit("mkdir"),
            "newFile" => return self.new_file(cmd.id),
            "viewOrder" => {
                if cmd.value == "asc" || cmd.value == "desc" {
                    if self.is("desc") == (cmd.value == "desc") {
                        return Ok(());
                    }
                    cmd.value = self.get("sort").to_string();
                } else if cmd.value == self.get("sort") {
                    return Ok(());
                }
                cmd.op = "sort".into();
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
            "volumeMenu" => return self.open_volumes(),
            "rarMode" => {
                self.rar_compress = cmd.id == 1;
                return Ok(());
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
                self.follow_size = cmd.op == "fit" && self.pdf.is_none();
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
            "parentsMenu" => return self.parents_menu(),
            "copyPath" => return shell::copy_text(owner, self.get("address")),
            "query" | "location" => {
                if self.is("home") {
                    return Ok(());
                }
                if cmd.op == "location" {
                    self.path_edit = true;
                    self.ui.set(c"address", &self.view["address"])?;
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
            "save" | "saveAs" | "lock" | "discardLock" if self.view["editCopy"].is_object() => {
                return self.review_pending();
            }
            "lock" if !self.is("locked") && self.is("dirty") && !cmd.confirmed => {
                let name = self.get("rootName").to_owned();
                let saved = self.is("saved");
                let choices = if saved {
                    ["保存", "放弃修改", "另存为…", "仅锁定"]
                } else {
                    ["保存", "仅锁定", "另存为…", ""]
                };
                return self.ask(
                    "lock",
                    ["切换为只读", &name, ""],
                    choices,
                    move |w, n| match n {
                        1 => w.command(Command::new("save")),
                        3 => w.command(Command::new("saveAs")),
                        2 if saved => w.dispatch(Command::new("discardLock")),
                        2 | 4 => w.dispatch(Command::new("lock")),
                        _ => w.ui.set(c"v", &w.view),
                    },
                );
            }
            "externalEdit"
                if self.is("encrypted")
                    && !self.is("locked")
                    && self.view["selected"] == 1
                    && !self.is("reuseEdit") =>
            {
                let name = self.get("previewTitle").to_owned();
                return self.ask(
                    "externalEdit",
                    ["打开明文副本？", &name, "编辑副本会以明文存入临时目录。"],
                    ["打开副本", "", "", ""],
                    move |w, n| {
                        if n == 1 {
                            cmd.allow_plaintext = true;
                            w.dispatch(cmd)?;
                        }
                        Ok(())
                    },
                );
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
                if self.view["tab"] == cmd.id && self.view["editCopy"].is_object() {
                    return self.review_pending();
                }
                let dirty = self.view["tree"].as_array().is_some_and(|nodes| {
                    nodes
                        .iter()
                        .any(|n| n["tab"] == true && n["id"] == cmd.id && n["dirty"] == true)
                });
                if dirty {
                    let name = self.view["tree"]
                        .as_array()
                        .and_then(|a| a.iter().find(|n| n["tab"] == true && n["id"] == cmd.id))
                        .and_then(|v| v["name"].as_str())
                        .unwrap_or_default()
                        .to_string();
                    return self.ask(
                        "discard",
                        ["放弃修改并关闭？", &name, "未保存的修改将丢失。"],
                        ["放弃修改", "", "", ""],
                        move |w, n| {
                            if n != 1 {
                                return Ok(());
                            }
                            cmd.confirmed = true;
                            w.dispatch(cmd)
                        },
                    );
                }
            }
            "remove" | "delete" | "permanent" => {
                cmd.op = "remove".into();
                if !self.is("archive") || self.is("locked") {
                    return Ok(());
                }
                if self.view["selected"] == 0 {
                    return Ok(());
                }
                return self.ask(
                    "delete",
                    [
                        "从压缩包移除？",
                        &self.selected_label(),
                        "保存压缩包后生效，原文件不会被删除。",
                    ],
                    ["移除", "", "", ""],
                    move |w, n| {
                        if n == 1 { w.dispatch(cmd) } else { Ok(()) }
                    },
                );
            }
            "back" if !self.is("canBack") => return Ok(()),
            "forward" if !self.is("canForward") => return Ok(()),
            "up" if !self.is("canUp") => return Ok(()),
            "select" | "sort" | "all" | "none" | "invert"
                if self.is("locationGrid") || self.is("desk") =>
            {
                return Ok(());
            }
            "refresh" | "all" | "none" | "invert" if self.is("home") => return Ok(()),
            _ => {}
        }
        self.dispatch(cmd)
    }
}
