//! Plugin grants, UI contributions and commands share one registry.
//! No code runs when scanning or installing an extension.
use super::*;
use foldarc::{
    plugins::{self, Extension},
    shelf::Shelf,
};
use serde_json::json;
use std::sync::Arc;

const LIMITS: [u32; 4] = [64, 256, 512, 2048];
const DAYS: [u32; 4] = [1, 7, 30, 90];
impl Window {
    pub(super) fn providers(&self) -> Vec<Shelf> {
        let mut out = Vec::new();
        if self.profile.as_os_str().is_empty() {
            return out;
        }
        let mut add = |id: &str, name: &str, mib: u32, days: u32, storage: u8| {
            out.push(Shelf {
                id: id.into(),
                name: name.into(),
                root: self.profile.join("shelves").join(id),
                mib,
                days,
                storage,
            });
        };
        let option = |name: &str| self.cfg[name].as_u64().unwrap_or_default().min(3) as usize;
        if self.cfg["History"] == true && self.cfg["HistoryRemoved"] != true {
            add(
                "clipboard",
                "剪切板",
                LIMITS[option("HistorySize")],
                DAYS[option("HistoryDays")],
                1,
            );
        }
        if self.cfg["Station"] == true && self.cfg["StationRemoved"] != true {
            add(
                "station",
                "文件中转站",
                LIMITS[option("StationSize")],
                DAYS[option("StationDays")],
                option("Storage").min(2) as u8,
            );
        }
        for p in &self.registry.entries {
            if p.active()
                && let Extension::Shelf(s) = &p.plugin
            {
                add(p.plugin.id(), p.plugin.name(), s.mib, s.days, 1);
            }
        }
        out
    }
    pub(super) fn sync_plugins(&self) -> Result<()> {
        let mut rows = Vec::new();
        let mut options = Vec::new();
        let mut previews = Vec::new();
        // Registry grants still decide what can run. This list just describes
        // the renderers and their existing grants to both settings pages.
        let mut add_preview = |mut row: Value, formats: Vec<String>, output: &str, toggle: bool| {
            let formats = formats.join(" · ");
            row["more"] = json!(formats.len() > 48);
            row["formats"] = json!(formats);
            row["output"] = json!(self.tr(if output == "text" {
                "文本预览"
            } else {
                "图像预览"
            }));
            row["limit"] = json!(format!("{} KiB", plugins::CAP / 1024));
            if toggle && row["removed"] != true {
                options.push(row.clone());
            }
            previews.push(row);
        };
        for p in &providers::ITEMS {
            let Some(ext) = p.extensions.first() else {
                continue;
            };
            let output = providers::kind(ext)?;
            let row = json!({"id":p.id,"name":self.tr(p.name),"summary":self.tr(p.detail),
                "on":p.enabled(&self.cfg),"removed":self.cfg[p.removed]});
            add_preview(
                row,
                p.extensions
                    .iter()
                    .map(|ext| ext.to_ascii_uppercase())
                    .collect(),
                output,
                true,
            );
        }
        for p in &self.registry.entries {
            let e = &p.plugin;
            let detail = if p.enabled && !p.active() {
                self.tr("运行失败，已暂停 · 刷新后重试").into()
            } else {
                e.description()
            };
            let row = json!({"id":e.id(),"name":e.name(),"summary":detail,"on":p.active(),"removed":false});
            if let Extension::Preview(manifest) = e {
                add_preview(
                    row,
                    manifest
                        .extensions
                        .iter()
                        .map(|ext| ext.to_ascii_uppercase())
                        .collect(),
                    &manifest.output,
                    manifest.toggle,
                );
            } else {
                rows.push(row);
            }
        }
        self.ui.set(c"previewRows", &previews)?;
        self.ui.set(c"pluginRows", &rows)?;
        self.ui.set(c"pluginOptions", &options)?;
        self.ui.set(c"skippedPlugins", &self.registry.skipped)?;
        self.ui.set(c"cfg", &self.cfg)
    }
    pub(super) fn install_plugins(&mut self, paths: Vec<PathBuf>) -> Result<()> {
        if paths.len() > 16 {
            return Err("每次最多添加 16 个插件".into());
        }
        let mut remaining = paths.into_iter();
        let Some(path) = remaining.next() else {
            return Ok(());
        };
        let data = plugins::read(&path)?;
        let p = plugins::inspect(&data)?;
        let title = format!("要添加「{}」吗？", p.name());
        let detail = p.description();
        self.ask(
            "plugin",
            [&title, &detail, "安装后默认关闭。"],
            ["添加", "", "", ""],
            move |w, n| {
                if n == 1 {
                    w.registry.add(&data)?;
                    w.sync_plugins()?;
                }
                w.install_plugins(remaining.collect())
            },
        )
    }
    pub(super) fn plugin_action(&mut self, cmd: &Command) -> Result<()> {
        let key = cmd.value.as_str();
        let owner = self.ui.hwnd;
        let provider = providers::ITEMS.iter().find(|p| p.id == key);
        match cmd.op.as_str() {
            "pluginPref" if provider.is_some() || self.registry.get(key).is_ok() => {
                // Opening a details pane never changes a grant or starts a renderer.
                if cmd.id == 2 {
                    let (name, formats) = if let Some(p) = provider {
                        (self.tr(p.name).to_string(), p.extensions.join(" · "))
                    } else {
                        let ext = &self.registry.get(key)?.plugin;
                        (ext.name().to_owned(), ext.description())
                    };
                    return self.info(&name, &formats.to_ascii_uppercase(), "支持格式");
                }
                let active = cmd.id == 1 && provider.is_none_or(|p| self.cfg[p.removed] != true);
                return self
                    .ui
                    .set(c"pluginDetail", &if active { json!(key) } else { json!(0) });
            }
            "pluginToggle"
                if let Some(p) = provider
                    && self.cfg[p.removed] != true =>
            {
                self.cfg[p.option] = json!(!p.enabled(&self.cfg));
            }
            "removePlugin" if let Some(p) = provider => {
                let installed = self.cfg[p.removed] != true;
                if installed && !cmd.confirmed {
                    return self.confirm_plugin(
                        cmd,
                        &format!("卸载「{}」？", p.name),
                        "可随时离线重新安装。",
                        "卸载",
                    );
                }
                self.cfg[p.removed] = json!(installed);
                self.cfg[p.option] = json!(false);
            }
            "addPlugin" => return self.install_plugins(shell::files(owner, None, true)?),
            "reloadPlugins" => self.registry.reload(),
            "removePlugin" if matches!(key, "station" | "clipboard") => {
                let (enabled, removed) = if key == "station" {
                    ("Station", "StationRemoved")
                } else {
                    ("History", "HistoryRemoved")
                };
                let installed = self.cfg[removed] != true;
                if installed && !cmd.confirmed {
                    return self.confirm_plugin(
                        cmd,
                        "卸载此插件？",
                        "已有数据会保留，可随时离线重新安装。",
                        "卸载",
                    );
                }
                self.cfg[enabled] = json!(false);
                self.cfg[removed] = json!(installed);
            }
            "removePlugin" => {
                let name = self.registry.get(key)?.plugin.name();
                if !cmd.confirmed {
                    return self.confirm_plugin(
                        cmd,
                        &format!("卸载「{name}」？"),
                        "将保留已经收集的文件。",
                        "卸载",
                    );
                }
                self.registry.uninstall(key)?;
            }
            "pluginToggle" if matches!(key, "station" | "clipboard") => {
                let prop = if key == "station" {
                    "Station"
                } else {
                    "History"
                };
                let enable = self.cfg[prop] != true;
                if enable && key == "clipboard" && !cmd.confirmed {
                    return self.confirm_plugin(
                        cmd,
                        "开启剪切板历史？",
                        "只记录开启后复制的内容，可能包含敏感信息。记录保存在本机，未加密。",
                        "开启",
                    );
                }
                self.cfg[prop] = json!(enable);
            }
            "pluginToggle" => {
                let p = self.registry.get(key)?;
                let want = !p.active();
                if want && matches!(p.plugin, Extension::Preview(_)) && !cmd.confirmed {
                    return self.confirm_plugin(cmd,&format!("允许「{}」预览文件？",p.plugin.name()),&format!("{}。此插件将在独立进程读取匹配文件开头最多 256 KiB，请确认你信任它的来源。",p.plugin.description()),"允许");
                }
                self.registry.enable(key, want)?;
            }
            "pluginPref" if key == "ClipRaw" => self.cfg["ClipRaw"] = json!(cmd.id == 1),
            "pluginPref" => {
                let max = match key {
                    "Storage" => 2,
                    "StationDays" | "StationSize" | "HistoryDays" | "HistorySize" => 3,
                    _ => return Err("无效的插件选项".into()),
                };
                self.cfg[key] = json!(cmd.id.min(max));
            }
            "pluginFolder" => {
                let spec = self
                    .providers()
                    .into_iter()
                    .find(|p| p.id == key)
                    .ok_or("请先启用此插件")?;
                std::fs::create_dir_all(&spec.root)?;
                return shell::open_external(owner, &spec.root);
            }
            _ => return Err("无法识别此插件操作".into()),
        }
        if matches!(cmd.op.as_str(), "removePlugin" | "reloadPlugins") {
            self.ui.set(c"pluginDetail", &0)?;
        }
        self.persist()?;
        self.monitor_history()?;
        self.plugins_changed = true;
        self.sync_plugins()
    }

    pub(super) fn enter_settings(&mut self, index: usize) -> Result<()> {
        if index == 6 || self.release_detail {
            self.show_release(0)?;
        }
        self.section = index;
        self.explorer_status()?;
        self.cache_sync()?;
        self.ui.set(c"tab", &index)?;
        if matches!(index, 4 | 5) {
            self.sync_plugins()?;
        }
        if !self.settings {
            return self.command(Command::new("settings"));
        }
        self.demo_sync()
    }

    pub(super) fn verify_plugin_details(&mut self, out: &std::path::Path) -> Result<()> {
        self.click(c"previewSettings-documents", false)?;
        self.ui.paint();
        let visible = |app: &Self, id: &std::ffi::CStr| {
            let handle = app.ui.find(id);
            handle != 0 && unsafe { (app.ui.api.debug_widget_is_visible)(handle) != 0 }
        };
        if !visible(self, c"previewDetails-documents")
            || visible(self, c"previewDetails-kicad")
            || !visible(self, c"previewFormats-documents")
        {
            return Err("文档插件设置没有独立展开".into());
        }
        self.shot(out, "plugin-details")?;
        self.click(c"previewSettings-kicad", false)?;
        self.ui.paint();
        if visible(self, c"previewDetails-documents") || !visible(self, c"previewDetails-kicad") {
            return Err("插件设置切换失败".into());
        }
        self.click(c"previewSettings-kicad", false)?;
        self.click(c"previewSettings-documents", false)?;
        self.click(c"previewRemove-documents", false)?;
        if self.dialog.is_none() || !providers::ITEMS[0].enabled(&self.cfg) {
            return Err("卸载前必须确认".into());
        }
        self.command(Command {
            id: 1,
            ..Command::new("answer")
        })?;
        self.ui.paint();
        if providers::select("demo.docx", &self.cfg).is_some()
            || !visible(self, c"previewInstall-documents")
        {
            return Err("卸载没有撤销文档预览".into());
        }
        self.click(c"previewInstall-documents", false)?;
        if self.cfg["DocumentsRemoved"] != false
            || providers::select("demo.docx", &self.cfg).is_some()
        {
            return Err("重新安装不得自动启用".into());
        }
        self.click(c"previewToggle-documents", false)?;
        if providers::select("demo.docx", &self.cfg).is_none() {
            return Err("无法开启重新安装的插件".into());
        }
        // Exercise the same controls with a user-added renderer. Expanding it
        // and cancelling the consent prompt must not grant access to files.
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"pluginsScroll"), 1024.);
        }
        self.click(c"previewToggle-hex-preview", false)?;
        if self.registry.renderer("test.bin").is_some() {
            return Err("未能关闭第三方预览插件".into());
        }
        self.click(c"previewSettings-hex-preview", false)?;
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"pluginsScroll"), 1024.);
        }
        // Let Core UI finish the off animation before capturing this frame.
        for _ in 0..15 {
            std::thread::sleep(std::time::Duration::from_millis(16));
            self.wait_ready()?;
        }
        self.shot(out, "plugin-external")?;
        if !visible(self, c"previewDetails-hex-preview")
            || self.registry.renderer("test.bin").is_some()
        {
            return Err("查看插件能力不得授予权限".into());
        }
        self.click(c"previewToggle-hex-preview", false)?;
        if self.dialog.is_none() || self.registry.renderer("test.bin").is_some() {
            return Err("第三方预览插件未请求权限".into());
        }
        self.command(Command::new("esc"))?;
        if self.registry.renderer("test.bin").is_some() {
            return Err("取消授权后插件仍处于开启状态".into());
        }
        self.click(c"previewToggle-hex-preview", false)?;
        self.command(Command {
            id: 1,
            ..Command::new("answer")
        })?;
        if self.registry.renderer("test.bin").is_none() {
            return Err("授权后插件未生效".into());
        }
        self.click(c"previewSettings-hex-preview", false)?;
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"pluginsScroll"), 0.);
        }
        Ok(())
    }

    pub(super) fn attach_providers(&self, cmd: &mut Command) {
        cmd.providers = Some(Arc::new(self.providers()));
    }
}
