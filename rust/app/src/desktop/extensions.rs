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
    pub(super) fn shelf_bar(&self, id: &str) -> plugins::FilterBar {
        use std::{collections::HashMap, sync::LazyLock};
        #[derive(serde::Deserialize)]
        struct Contribution {
            #[serde(rename = "filterBar")]
            bar: plugins::FilterBar,
        }
        static BUNDLED: LazyLock<HashMap<String, Contribution>> = LazyLock::new(|| {
            serde_json::from_str(include_str!("../../../../src/plugins/shelves.json"))
                .expect("bundled shelf controls")
        });
        if let Some(item) = BUNDLED.get(id) {
            return item.bar;
        }
        self.registry
            .entries
            .iter()
            .find_map(|p| {
                if p.active()
                    && p.plugin.id() == id
                    && let Extension::Shelf(m) = &p.plugin
                {
                    Some(m.filter_bar)
                } else {
                    None
                }
            })
            .unwrap_or(plugins::FilterBar::None)
    }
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
        let mut add_preview =
            |mut row: Value,
             formats: Vec<String>,
             output: &str,
             control: providers::PreviewControl<'_>| {
                row["on"] = json!(control.active);
                let formats = formats.join(" · ");
                row["more"] = json!(formats.len() > 48);
                row["formats"] = json!(formats);
                row["output"] =
                    json!(self.tr(if row["id"] == "documents" && row["full"] != true {
                        "版式与正文"
                    } else if output == "text" {
                        "文本预览"
                    } else {
                        "图像预览"
                    }));
                row["limit"] = if row["full"] == true {
                    json!("32 MiB")
                } else {
                    json!(format!("{} KiB", plugins::CAP / 1024))
                };
                let renders = control.renders(&self.cfg);
                row["muted"] = json!(control.registered() && !renders);
                if control.registered() {
                    options.push(json!({
                        "id":control.id, "name":row["name"],
                        "summary":row["summary"], "on":renders
                    }));
                }
                previews.push(row);
            };
        for p in &providers::ITEMS {
            let Some(ext) = p.extensions.first() else {
                continue;
            };
            let grant = &self.grants[p.id];
            let full = p.enabled(&self.cfg) && grant.allowed;
            let output = if full { "rgba" } else { providers::kind(ext)? };
            let mut row = json!({"id":p.id,"name":self.tr(p.name),"summary":self.tr(p.detail),
                "removed":self.cfg[p.removed]});
            if let Some(tool) = p.tool() {
                row["tool"] = json!(tool);
                row["full"] = json!(full);
                if full {
                    row["summary"] = json!(tool);
                }
                row["path"] = json!(if grant.path.is_empty() {
                    self.tr("内置预览")
                } else {
                    &grant.path
                });
                row["pick"] = json!(self.tr(p.prompt()));
            }
            add_preview(
                row,
                p.extensions
                    .iter()
                    .map(|ext| ext.to_ascii_uppercase())
                    .collect(),
                output,
                p.control(&self.cfg),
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
            if let Extension::Preview(manifest) = e
                && let Some(control) = providers::PreviewControl::package(p)
            {
                add_preview(
                    row,
                    manifest
                        .extensions
                        .iter()
                        .map(|ext| ext.to_ascii_uppercase())
                        .collect(),
                    &manifest.output,
                    control,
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
    fn set_converter(
        &mut self,
        p: &'static providers::Provider,
        path: String,
        allowed: bool,
    ) -> Result<()> {
        let grant = providers::converter::Grant { path, allowed };
        p.save(&self.profile, &grant)?;
        self.grants.insert(p.id, grant);
        self.plugins_changed = true;
        self.sync_plugins()
    }

    fn converter_action(&mut self, p: &'static providers::Provider, op: usize) -> Result<()> {
        if self.section != 5
            || !self.settings
            || self.tool_panel != p.id
            || !p.enabled(&self.cfg)
            || p.tool().is_none()
        {
            return Err("无法识别此插件操作".into());
        }
        let grant = &self.grants[p.id];
        match op {
            3 => {
                let paths = shell::converter_file(self.ui.hwnd, self.tr(p.prompt()), p.names())?;
                if paths.is_empty() {
                    return Ok(());
                }
                if paths.len() != 1 || !p.valid(&paths[0]) {
                    return Err("请选择对应的预览程序".into());
                }
                self.set_converter(p, paths[0].to_string_lossy().into_owned(), false)
            }
            4 => {
                let path = p.detect();
                self.set_converter(
                    p,
                    path.as_ref()
                        .map(|s| s.to_string_lossy().into_owned())
                        .unwrap_or_default(),
                    false,
                )?;
                if path.is_none() {
                    return Err("未找到预览程序".into());
                }
                Ok(())
            }
            5 => self.set_converter(p, grant.path.clone(), false),
            6 => {
                if !p.valid(std::path::Path::new(&grant.path)) {
                    return Err("未找到预览程序".into());
                }
                let selected = grant.clone();
                self.ask("plugin", ["允许外部预览？", &grant.path.clone(),
                    "该程序将读取完整文件（最多 32 MiB），以当前用户权限运行。请仅授权可信程序。"],
                    ["允许", "", "", ""], move |w, which| {
                        if which == 1 && w.settings && w.section == 5 && w.tool_panel == p.id
                            && p.enabled(&w.cfg) && p.enabled(&foldarc::preferences::read(&w.profile))
                            && p.grant(&w.profile) == selected {
                            return w.set_converter(p, selected.path, true);
                        }
                        w.sync_plugins()
                    })
            }
            _ => Err("无法识别此插件操作".into()),
        }
    }

    pub(super) fn refresh_preview_controls(&mut self) -> bool {
        if self.profile.as_os_str().is_empty() {
            return false;
        }
        let saved = foldarc::preferences::read(&self.profile);
        let changed = providers::copy_preview_options(&saved, &mut self.cfg);
        let grants_changed = self.registry.sync_grants();
        if changed || grants_changed {
            self.workers.preview(None, None);
            self.plugins_changed = true;
        }
        changed || grants_changed
    }

    pub(super) fn plugin_action(&mut self, cmd: &Command) -> Result<()> {
        let key = cmd.value.as_str();
        let owner = self.ui.hwnd;
        let provider = providers::ITEMS.iter().find(|p| p.id == key);
        // A stale UI event must never become a grant or an install command.
        let expected_section = if cmd.op == "previewOption" { 4 } else { 5 };
        if !self.settings || self.section != expected_section {
            return Ok(());
        }
        if self.refresh_preview_controls()
            && matches!(
                cmd.op.as_str(),
                "pluginToggle" | "removePlugin" | "previewOption"
            )
        {
            return self.sync_plugins();
        }
        match cmd.op.as_str() {
            "previewOption" => {
                let control = provider.map(|p| p.control(&self.cfg)).or_else(|| {
                    self.registry
                        .get(key)
                        .ok()
                        .and_then(|pkg| providers::PreviewControl::package(pkg))
                });
                if cmd.id > 1 || !control.is_some_and(|c| c.registered()) {
                    return self.sync_plugins();
                }
                let ids = self.cfg["MutedPreviews"]
                    .as_array_mut()
                    .ok_or("无效的插件选项")?;
                ids.retain(|id| id != key);
                if cmd.id == 0 {
                    ids.push(json!(key));
                }
            }
            "pluginPref" if provider.is_some() || self.registry.get(key).is_ok() => {
                if cmd.id >= 3
                    && let Some(p) = provider
                {
                    return self.converter_action(p, cmd.id);
                }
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
                self.tool_panel = if active {
                    key.to_string()
                } else {
                    String::new()
                };
                return self
                    .ui
                    .set(c"pluginDetail", &if active { json!(key) } else { json!(0) });
            }
            "pluginToggle"
                if let Some(p) = provider
                    && self.cfg[p.removed] != true =>
            {
                if cmd.id > 1 || p.enabled(&self.cfg) == (cmd.id == 1) {
                    return self.sync_plugins();
                }
                if p.tool().is_some() && p.enabled(&self.cfg) {
                    self.set_converter(p, self.grants[p.id].path.clone(), false)?;
                }
                self.cfg[p.option] = json!(cmd.id == 1);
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
                if p.tool().is_some() {
                    self.set_converter(p, String::new(), false)?;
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
                if matches!(p.plugin, Extension::Preview(_)) && cmd.id != usize::from(want) {
                    return self.sync_plugins();
                }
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
            "importHistory" if matches!(key, "station" | "clipboard") => {
                if !self.providers().iter().any(|p| p.id == key) {
                    return Err("请先启用此插件".into());
                }
                let title = if key == "station" {
                    "选择旧版 station-v1 目录"
                } else {
                    "选择旧版 clipboard-v1 目录"
                };
                let Some(path) = shell::folder(owner, self.tr(title))? else {
                    return Ok(());
                };
                return self.confirm_import(key, path);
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
        if cmd.op == "removePlugin"
            && let Some(ids) = self.cfg["MutedPreviews"].as_array_mut()
        {
            ids.retain(|id| id != key);
        }
        if matches!(
            cmd.op.as_str(),
            "previewOption" | "pluginToggle" | "removePlugin" | "reloadPlugins"
        ) {
            self.workers.preview(None, None);
        }
        if matches!(cmd.op.as_str(), "removePlugin" | "reloadPlugins") {
            self.tool_panel.clear();
            self.ui.set(c"pluginDetail", &0)?;
        }
        if !self.profile.as_os_str().is_empty() {
            foldarc::preferences::write(&self.profile, &self.cfg)?;
        }
        self.monitor_history()?;
        self.plugins_changed = true;
        self.sync_plugins()
    }

    pub(super) fn reveal_preview_option(&self, id: &str) {
        let Ok(key) = std::ffi::CString::new(format!("optionToggle-{id}")) else {
            return;
        };
        self.ui.paint();
        let list = self.ui.find(c"previewOptions");
        if list == 0 || self.ui.find(&key) == 0 {
            return;
        }
        unsafe {
            (self.ui.api.debug_scroll_set)(list, 0.);
        }
        self.ui.paint();
        let area = self.bounds(c"previewOptions");
        let item = self.bounds(&key);
        if item.b > area.b {
            let offset = (item.t + item.b - area.t - area.b) * 0.5;
            unsafe {
                (self.ui.api.debug_scroll_set)(list, offset);
            }
        }
    }

    pub(super) fn enter_settings(&mut self, index: usize) -> Result<()> {
        if !self.tool_panel.is_empty() {
            self.tool_panel.clear();
            self.ui.set(c"pluginDetail", &0)?;
        }
        if index == 6 || self.release_detail {
            self.show_release("")?;
        }
        self.section = index;
        if matches!(index, 4 | 5) {
            self.refresh_preview_controls();
        }
        if index == 5 {
            for p in &providers::ITEMS {
                self.grants.insert(p.id, p.grant(&self.profile));
            }
        }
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

    fn confirm_import(&mut self, key: &str, path: PathBuf) -> Result<()> {
        let key = key.to_owned();
        let detail = path.to_string_lossy().into_owned();
        let help = if key == "station" {
            "只复制旧版存储中的文件，不导入引用。源目录保持不变。"
        } else {
            "只复制文本和图片，不恢复附加格式。源目录保持不变。"
        };
        self.ask(
            "plugin",
            ["导入旧版记录？", &detail, help],
            ["导入", "", "", ""],
            move |w, choice| {
                if choice != 1 {
                    return Ok(());
                }
                w.dispatch(Command {
                    value: key,
                    paths: vec![path],
                    confirmed: true,
                    ..Command::new("importHistory")
                })
            },
        )
    }
    pub(super) fn import_result(&mut self, report: &foldarc::shelf::GoImportReport) -> Result<()> {
        let mut summary = format!(
            "{} {}    ·    {} {}    ·    {} {}",
            self.tr("已导入"),
            report.imported,
            self.tr("重复"),
            report.duplicates,
            self.tr("跳过"),
            report.skipped.len()
        );
        if report.omitted_formats > 0 {
            summary.push_str(&format!(
                "\n{} {}",
                self.tr("未导入的附加格式"),
                report.omitted_formats
            ));
        }
        if let Some(reason) = report.skipped.first() {
            summary.push_str(&format!("\n{reason}"));
        }
        let note = if report.truncated {
            "已达到本次读取上限，部分记录未检查。"
        } else {
            "旧版数据保持不变。"
        };
        self.info("导入结果", &summary, note)
    }
    pub(super) fn verify_import(&mut self, out: &std::path::Path) -> Result<()> {
        use sha2::{Digest, Sha256};
        let path = out.join("station-v1");
        let name = "交接单.txt";
        let payload = b"receipt";
        let digest = Sha256::digest(name.as_bytes());
        use std::fmt::Write;
        let mut receipt = String::new();
        for byte in digest {
            write!(receipt, "{byte:02x}")?;
        }
        let folder = path.join("records").join(receipt);
        std::fs::create_dir_all(&folder)?;
        std::fs::create_dir(path.join("files"))?;
        let stamp = time::OffsetDateTime::now_utc()
            .format(&time::format_description::well_known::Rfc3339)?;
        std::fs::write(
            folder.join("entry.json"),
            serde_json::to_vec(
                &json!({"Name":name,"Kind":"文件","Key":"","Bytes":payload.len(),"Created":stamp}),
            )?,
        )?;
        let original = path.join("files").join(name);
        std::fs::write(&original, payload)?;
        let shelf = self
            .providers()
            .into_iter()
            .find(|p| p.id == "station")
            .ok_or("中转站未启用")?;
        let n = shelf.list()?.list.len();
        for (attempt, choice) in [0, 1, 1].into_iter().enumerate() {
            self.confirm_import("station", path.clone())?;
            if attempt == 0 {
                self.shot(out, "import-confirm")?;
            }
            self.command(Command {
                id: choice,
                ..Command::new("answer")
            })?;
            self.wait_ready()?;
            if choice == 1 {
                if self.dialog.is_none() {
                    return Err("导入结果未显示".into());
                }
                if attempt == 1 {
                    self.shot(out, "import-result")?;
                }
                self.command(Command {
                    id: 1,
                    ..Command::new("answer")
                })?;
            }
            if shelf.list()?.list.len() != n + choice || std::fs::read(&original)? != payload {
                return Err("导入重复或旧版文件被改写".into());
            }
        }
        Ok(())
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
        self.click(c"pluginBack", false)?;
        // A page change can rebuild the list. Never reuse a widget handle across clicks.
        let scroll_list = |app: &Self, offset| -> Result<()> {
            let list = app.ui.find(c"pluginsScroll");
            if list == 0 || unsafe { (app.ui.api.debug_widget_is_visible)(list) } == 0 {
                return Err("Plugin list is not visible".into());
            }
            unsafe {
                (app.ui.api.debug_scroll_set)(list, offset);
            }
            Ok(())
        };
        scroll_list(self, 280.)?;
        self.ui.paint();
        self.click(c"previewSettings-kicad", false)?;
        self.ui.paint();
        if visible(self, c"previewDetails-documents") || !visible(self, c"previewDetails-kicad") {
            return Err("插件设置切换失败".into());
        }
        self.shot(out, "kicad-details")?;
        self.click(c"pluginBack", false)?;
        scroll_list(self, 0.)?;
        self.ui.paint();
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
            || providers::ITEMS[0].control(&self.cfg).registered()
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
        scroll_list(self, 1024.)?;
        self.click(c"previewToggle-hex-preview", false)?;
        if self.registry.renderer("test.bin").is_some() {
            return Err("未能关闭第三方预览插件".into());
        }
        self.click(c"previewSettings-hex-preview", false)?;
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
        self.click(c"detailToggle-hex-preview", false)?;
        if self.dialog.is_none() || self.registry.renderer("test.bin").is_some() {
            return Err("第三方预览插件未请求权限".into());
        }
        self.command(Command::new("esc"))?;
        if self.registry.renderer("test.bin").is_some() {
            return Err("取消授权后插件仍处于开启状态".into());
        }
        self.click(c"detailToggle-hex-preview", false)?;
        self.command(Command {
            id: 1,
            ..Command::new("answer")
        })?;
        if self.registry.renderer("test.bin").is_none() {
            return Err("授权后插件未生效".into());
        }
        self.click(c"pluginBack", false)?;
        scroll_list(self, 0.)?;
        Ok(())
    }

    pub(super) fn attach_providers(&self, cmd: &mut Command) {
        cmd.providers = Some(Arc::new(self.providers()));
    }
}
