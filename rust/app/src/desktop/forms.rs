//! Output choices follow an open archive, never the global preferences file.
use super::*;
pub(super) struct Output {
    level: Level,
    initial_level: Level,
    format: usize,
    volume: u64,
    spanned: bool,
    rar_compress: bool,
    secret: String,
    target: String,
}
impl Output {
    /// Save and clipboard export take the same snapshot of the compression controls.
    pub(super) fn configure(&self, cmd: &mut Command) {
        cmd.volume = self.volume;
        cmd.spanned = self.format == 0 && self.volume != 0 && self.spanned;
        cmd.level = match (self.format, self.rar_compress) {
            (2, true) => Level::Max,
            (2, false) => Level::Store,
            _ => self.level,
        };
        cmd.reuse_zip = self.level == self.initial_level;
        if matches!(self.format, 0 | 1 | 4) {
            cmd.password.clone_from(&self.secret);
        } else {
            cmd.password.clear();
        }
    }
}

impl Window {
    pub(super) fn current_output(&self) -> Output {
        Output {
            level: self.level,
            initial_level: self.initial_level,
            format: self.format,
            volume: self.volume,
            spanned: self.spanned,
            rar_compress: self.rar_compress,
            secret: self.ui.input(c"secret"),
            target: self.ui.input(c"destination"),
        }
    }

    pub(super) fn copy_workspace_root(&mut self, id: usize) -> Result<()> {
        let mut cmd = Command {
            id,
            ..Command::new("exportRoot")
        };
        // A context menu can refer to a background draft. Don't switch to it or
        // use the foreground draft's password, name or volume settings.
        let current = (self.view["tab"] == id && self.is("options")).then(|| self.current_output());
        if let Some(output) = current.as_ref().or_else(|| self.outputs.get(&(id as u64))) {
            let name = std::path::Path::new(output.target.trim());
            if !name.as_os_str().is_empty() {
                cmd.value = layout::output_name(name, output.format)
                    .file_name()
                    .and_then(|s| s.to_str())
                    .ok_or("请指定压缩包名称")?
                    .to_owned();
            }
            output.configure(&mut cmd);
        }
        self.dispatch(cmd)
    }

    pub(super) fn set_volume(&mut self, n: u64) -> Result<()> {
        self.volume = n;
        let label = if n == 0 {
            "不分卷".to_owned()
        } else if n.is_multiple_of(1 << 30) {
            format!("{} GiB", n >> 30)
        } else if n.is_multiple_of(1 << 20) {
            format!("{} MiB", n >> 20)
        } else if n.is_multiple_of(1024) {
            format!("{} KiB", n >> 10)
        } else {
            format!("{n} B")
        };
        self.ui.set(c"volume", &label)
    }
    pub(super) fn leave_output(&mut self, next: &Value, op: &str) -> Result<()> {
        let id = self.view["tab"].as_u64().unwrap_or_default();
        if self.is("options")
            && id != 0
            && !matches!(op, "save" | "discardLock")
            && (next["tab"] != id || next["options"] != true)
        {
            self.outputs.insert(id, self.current_output());
        }
        if matches!(op, "save" | "discardLock") {
            self.outputs.remove(&id);
        }
        if let Some(open) = next["openTabs"].as_array() {
            self.outputs.retain(|k, _| open.iter().any(|n| n == k));
        }
        self.ui.set(c"secret", &"")?;
        self.ui.set(c"revealed", &"")?;
        self.revealed = false;
        unsafe {
            (self.ui.api.text_input_set_password)(self.ui.find(c"secret"), 1);
        }
        Ok(())
    }
    pub(super) fn enter_output(&mut self) -> Result<()> {
        let id = self.view["tab"].as_u64().unwrap_or_default();
        if let Some(prev) = self.outputs.remove(&id) {
            self.level = prev.level;
            self.initial_level = prev.initial_level;
            self.format = prev.format;
            self.spanned = prev.spanned;
            self.rar_compress = prev.rar_compress;
            self.ui.set(c"rarMode", &usize::from(self.rar_compress))?;
            self.set_volume(prev.volume)?;
            let level = match self.level {
                Level::Normal => 0,
                Level::Fast => 1,
                Level::Max => 2,
                Level::Store => 3,
            };
            self.ui.set(c"level", &level)?;
            self.ui.set(c"fmt", &self.format)?;
            self.ui.set(c"secret", &prev.secret)?;
            self.ui.set(c"destination", &prev.target)?;
            return Ok(());
        }
        self.spanned = false;
        self.rar_compress = false;
        self.ui.set(c"rarMode", &0)?;
        self.set_volume(0)?;
        self.prepare_output()
    }
}

const VOLUMES: [u64; 6] = [0, 10 << 20, 100 << 20, 500 << 20, 1 << 30, 4095 << 20];

impl Window {
    pub(super) fn open_volumes(&mut self) -> Result<()> {
        let anchor = self.bounds(c"volume");
        self.volume_choice = VOLUMES.iter().position(|&n| n == self.volume).unwrap_or(6);
        let custom = if self.volume_choice == 6 {
            if self.volume.is_multiple_of(1 << 20) {
                (self.volume >> 20).to_string()
            } else {
                format!("{} B", self.volume)
            }
        } else {
            "100".into()
        };
        self.volume_span_choice = self.spanned;
        self.ui.set(c"volumeSize", &custom)?;
        self.ui.set(c"volumeIndex", &self.volume_choice)?;
        self.ui.set(c"zipStyle", &usize::from(self.spanned))?;
        self.ui.set(
            c"viewLeft",
            &(anchor.l as i32).clamp(8, (self.width - 326).max(8)),
        )?;
        self.ui.set(
            c"viewTop",
            &(anchor.b as i32 + 6).clamp(38, (self.height - 280).max(38)),
        )?;
        self.panel = "volume";
        self.ui.set(c"volumePanel", &true)?;
        self.ui.paint();
        Ok(())
    }
    pub(super) fn volume_command(&mut self, cmd: &Command) -> Result<()> {
        match cmd.op.as_str() {
            "volumeChoice" => {
                self.volume_choice = cmd.id.min(6);
                self.ui.set(c"volumeIndex", &self.volume_choice)?;
                if self.volume_choice == 6 {
                    self.ui.focus(c"volumeSize");
                }
            }
            "setZipStyle" => {
                self.volume_span_choice = cmd.id == 1;
                self.ui
                    .set(c"zipStyle", &usize::from(self.volume_span_choice))?;
            }
            "applyVolume" => {
                let n = if self.volume_choice == 6 || cmd.id == 6 {
                    foldarc_core::volumes::size(&self.ui.input(c"volumeSize"))?
                } else {
                    VOLUMES[self.volume_choice]
                };
                self.spanned = self.volume_span_choice;
                self.set_volume(n)?;
                self.close_panel()?;
            }
            _ => {}
        }
        Ok(())
    }
}
