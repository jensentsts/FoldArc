//! Commands follow the last content surface. Toolbar buttons never take ownership
//! of a selection. A tree root and the last member selected in it can coexist.
use super::*;

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum FileFocus {
    List,
    Tree,
    Root(usize),
}

impl FileFocus {
    fn root(self) -> usize {
        if let Self::Root(id) = self { id } else { 0 }
    }

    fn after(self, op: &str, tab: usize) -> Self {
        match op {
            "rootDir" | "switch" | "new" | "pin" if tab != 0 => Self::Root(tab),
            "select" | "selectParent" | "all" | "none" | "invert" | "boxSelect" | "boxCommit"
            | "focusFirst" | "focusLast" | "focusNext" | "focusPrev" | "enter" | "up"
            | "address" | "back" | "forward" | "close" | "open" | "search" | "liveSearch" => {
                Self::List
            }
            _ if self.root() != 0 && self.root() != tab => Self::List,
            _ => self,
        }
    }

    fn commands(self, view: &Value) -> Value {
        let root = self.root();
        let files = view["Actions"]["Files"] == true;
        let selected = view["selected"].as_u64().unwrap_or_default();
        let members = files && selected > 0;
        let editable = members && view["locked"] != true;
        let drives =
            view["locationGrid"] == true && view["driveCount"].as_u64().unwrap_or_default() > 0;
        let peer = &view["panes"];
        serde_json::json!({
            "root": root,
            "cut": root == 0 && members && view["local"] == true,
            "copyFiles": root > 0 || members || drives,
            "rename": root > 0 || editable && selected == 1,
            "delete": root > 0 || editable,
            "station": members || files && view["archive"] == true && view["saved"] == true,
            "compress": members || peer["Split"] == true && peer["PeerView"]["selected"].as_u64().unwrap_or_default() > 0
        })
    }

    pub(super) fn route(self, mut cmd: Command) -> Option<Command> {
        let Self::Root(id) = self else {
            return Some(cmd);
        };
        match cmd.op.as_str() {
            "cutFiles" => return None,
            "copyFiles" => {
                cmd = Command {
                    id,
                    ..Command::new("copyWorkspaceRoot")
                }
            }
            "edit" if cmd.value == "rename" => cmd.value = "renameRoot".into(),
            "renameItem" => {
                cmd = Command {
                    value: "renameRoot".into(),
                    ..Command::new("edit")
                }
            }
            // Removing a workspace entry closes it, including the normal dirty-draft
            // confirmation. Never forward Delete to a previously selected member.
            "remove" | "delete" | "deleteLocal" | "permanent" => {
                cmd = Command {
                    id,
                    ..Command::new("close")
                };
            }
            _ => {}
        }
        Some(cmd)
    }
}

impl Window {
    pub(super) fn set_file_focus(&mut self, focus: FileFocus) -> Result<()> {
        let changed = self.file_focus.root() != focus.root();
        self.file_focus = focus;
        if changed {
            self.sync_file_commands()?;
        }
        Ok(())
    }

    pub(super) fn sync_file_commands(&self) -> Result<()> {
        self.ui
            .set(c"commands", &self.file_focus.commands(&self.view))
    }

    pub(super) fn sync_file_focus(&mut self, op: &str) -> Result<()> {
        let tab = if self.tree && (self.is("archive") || self.is("pinned")) {
            self.view["tab"].as_u64().unwrap_or_default() as usize
        } else {
            0
        };
        self.file_focus = self.file_focus.after(op, tab);
        self.sync_file_commands()
    }

    pub(super) fn focus_pane(&mut self, msg: &MSG) -> Result<()> {
        if !self.panel.is_empty()
            || self.modal_open()
            || self.settings
            || self.is("home")
            || self.expanded
        {
            return Ok(());
        }
        let (x, y) = self.pointer_xy(msg);
        if self.tree && self.bounds(c"directory").inside(x, y) {
            let focus = match self.hit("tree", x, y, false) {
                Some(n) if n["tab"] == true && n["focused"] == true => {
                    FileFocus::Root(n["id"].as_u64().unwrap_or_default() as usize)
                }
                _ => FileFocus::Tree,
            };
            self.set_file_focus(focus)?;
        } else if self.bounds(c"grid").inside(x, y) {
            self.set_file_focus(FileFocus::List)?;
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn workspace_commands_follow_focus_without_changing_the_list_selection() {
        let mut focus = FileFocus::List.after("rootDir", 5);
        for (op, target) in [
            ("copyFiles", "copyWorkspaceRoot"),
            ("remove", "close"),
            ("delete", "close"),
            ("deleteLocal", "close"),
            ("permanent", "close"),
        ] {
            let cmd = focus.route(Command::new(op)).unwrap();
            assert_eq!(cmd.op, target);
            assert_eq!(cmd.id, 5);
        }
        assert!(focus.route(Command::new("cutFiles")).is_none());
        let rename = Command {
            value: "rename".into(),
            ..Command::new("edit")
        };
        let rename = focus.route(rename).unwrap();
        assert_eq!(rename.value, "renameRoot");
        assert_eq!(focus.after("refresh", 6), FileFocus::List);
        assert_eq!(focus.after("switch", 6), FileFocus::Root(6));
        focus = focus.after("focusNext", 5);
        assert_eq!(focus, FileFocus::List);
        let cmd = focus.route(Command::new("remove")).unwrap();
        assert_eq!(cmd.op, "remove");
    }
}
