//! Output choices follow an open archive, never the global preferences file.
use super::*;
pub(super) struct Output {
    level: Level,
    format: usize,
    secret: String,
    target: String,
}
impl Window {
    pub(super) fn leave_output(&mut self, next: &Value, op: &str) -> Result<()> {
        let id = self.view["tab"].as_u64().unwrap_or_default();
        if self.is("options")
            && id != 0
            && op != "save"
            && (next["tab"] != id || next["options"] != true)
        {
            self.outputs.insert(
                id,
                Output {
                    level: self.level,
                    format: self.format,
                    secret: self.ui.input(c"secret"),
                    target: self.ui.input(c"destination"),
                },
            );
        }
        if op == "save" {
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
        self.prepare_output()
    }
}
