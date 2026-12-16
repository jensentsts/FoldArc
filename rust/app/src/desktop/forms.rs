//! Output choices follow an open archive, never the global preferences file.
use super::*;
pub(super) struct Output {
    level: Level,
    format: usize,
    volume: u64,
    secret: String,
    target: String,
}
impl Window {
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
            self.outputs.insert(
                id,
                Output {
                    level: self.level,
                    format: self.format,
                    volume: self.volume,
                    secret: self.ui.input(c"secret"),
                    target: self.ui.input(c"destination"),
                },
            );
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
            self.format = prev.format;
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
        self.set_volume(0)?;
        self.prepare_output()
    }
}
