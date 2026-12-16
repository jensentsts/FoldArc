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
        let mut bundled = Vec::new();
        for p in &providers::ITEMS {
            let r = json!({"id":p.id,"name":p.name,"summary":p.detail,"on":p.enabled(&self.cfg),"removed":self.cfg[p.removed]});
            if self.cfg[p.removed] != true {
                options.push(r.clone());
            }
            bundled.push(r);
        }
        self.ui.set(c"bundled", &bundled)?;
        for p in &self.registry.entries {
            let e = &p.plugin;
            let detail = if p.enabled && !p.active() {
                "运行失败，已暂停 · 刷新后重试".into()
            } else {
                e.description()
            };
            let r = json!({"id":e.id(),"name":e.name(),"summary":detail,"on":p.active(),"preview":matches!(e,Extension::Preview(_))});
            if matches!(e,Extension::Preview(s) if s.toggle) {
                options.push(r.clone());
            }
            rows.push(r);
        }
        self.ui.set(c"pluginRows", &rows)?;
        self.ui.set(c"pluginOptions", &options)?;
        self.ui.set(c"skippedPlugins", &self.registry.skipped)?;
        self.ui.set(c"cfg", &self.cfg)
    }
    pub(super) fn install_plugins(&mut self, paths: Vec<PathBuf>) -> Result<()> {
        if paths.len() > 16 {
            return Err("每次最多添加 16 个插件".into());
        }
        for path in paths {
            let data = plugins::read(&path)?;
            let p = plugins::inspect(&data)?;
            if shell::confirm(
                self.ui.hwnd,
                &format!(
                    "要添加「{}」吗？\n{}\n\n安装后默认关闭。",
                    p.name(),
                    p.description()
                ),
            ) {
                self.registry.add(&data)?;
                self.sync_plugins()?;
            }
        }
        Ok(())
    }
    pub(super) fn plugin_action(&mut self, cmd: &Command) -> Result<()> {
        let key = cmd.value.as_str();
        let owner = self.ui.hwnd;
        let provider = providers::ITEMS.iter().find(|p| p.id == key);
        match cmd.op.as_str() {
            "pluginToggle"
                if let Some(p) = provider
                    && self.cfg[p.removed] != true =>
            {
                self.cfg[p.option] = json!(!p.enabled(&self.cfg));
            }
            "removePlugin" if let Some(p) = provider => {
                let installed = self.cfg[p.removed] != true;
                if installed
                    && !shell::confirm(
                        owner,
                        &format!("卸载「{}」？\n可随时离线重新安装。", p.name),
                    )
                {
                    return Ok(());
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
                if installed
                    && !shell::confirm(owner, "卸载此插件？\n已有数据会保留，可随时离线重新安装。")
                {
                    return Ok(());
                }
                self.cfg[enabled] = json!(false);
                self.cfg[removed] = json!(installed);
            }
            "removePlugin" => {
                let name = self.registry.get(key)?.plugin.name();
                if shell::confirm(owner, &format!("卸载「{name}」？\n将保留已经收集的文件。"))
                {
                    self.registry.uninstall(key)?;
                }
            }
            "pluginToggle" if matches!(key, "station" | "clipboard") => {
                let prop = if key == "station" {
                    "Station"
                } else {
                    "History"
                };
                let enable = self.cfg[prop] != true;
                if enable
                    && key == "clipboard"
                    && !shell::confirm(
                        owner,
                        "开启剪切板历史？\n\n只记录开启后复制的内容，可能包含敏感信息。记录保存在本机，未加密。",
                    )
                {
                    self.ui.set(c"cfg", &self.cfg)?;
                    return Ok(());
                }
                self.cfg[prop] = json!(enable);
            }
            "pluginToggle" => {
                let p = self.registry.get(key)?;
                let want = !p.active();
                if want
                    && matches!(p.plugin, Extension::Preview(_))
                    && !shell::confirm(
                        owner,
                        &format!(
                            "允许「{}」预览 {} 文件？\n\n此插件将在独立进程读取匹配文件开头最多 256 KiB。请确认你信任它的来源。",
                            p.plugin.name(),
                            p.plugin.description()
                        ),
                    )
                {
                    return self.sync_plugins();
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
        self.persist()?;
        self.monitor_history()?;
        self.plugins_changed = true;
        self.sync_plugins()
    }

    pub(super) fn enter_settings(&mut self, index: usize) -> Result<()> {
        self.section = index;
        self.ui.set(c"tab", &index)?;
        if matches!(index, 4 | 5) {
            self.sync_plugins()?;
        }
        if !self.settings {
            return self.command(Command::new("settings"));
        }
        self.demo_sync()
    }

    pub(super) fn attach_providers(&self, cmd: &mut Command) {
        cmd.providers = Some(Arc::new(self.providers()));
    }
}
