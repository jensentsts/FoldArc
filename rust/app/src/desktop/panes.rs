use super::*;
use serde_json::json;
use std::collections::HashMap;

#[derive(Default)]
pub(super) struct Views {
    saved: HashMap<u64, (f32, Value)>,
    // Only coordinates survive a tab change. Decoders belong to the active view.
    pub(super) looks: HashMap<u64, f32>,
}

impl Window {
    pub(super) fn tab_strip_visible(&self) -> bool {
        !self.settings
            && !self.finder.pane
            && self.gallery.is_none()
            && self.view["panes"]["Open"] == true
    }

    pub(super) fn split_visible(&self) -> bool {
        !self.finder.pane
            && !self.expanded
            && self.view["panes"]["Open"] == true
            && self.view["panes"]["Split"] == true
    }

    pub(super) fn route_pane_key(&self, cmd: &mut Command) {
        let browser = self.tab_strip_visible();
        match cmd.op.as_str() {
            "paneCloseKey" => cmd.op = if browser { "paneClose" } else { "close" }.into(),
            "paneFocusKey" => {
                cmd.op = if browser && self.split_visible() {
                    "paneActivate"
                } else {
                    "location"
                }
                .into()
            }
            _ => {}
        }
    }

    pub(super) fn pane_command(&mut self, mut cmd: Command) -> Result<()> {
        let panes = &self.view["panes"];
        if cmd.tab_id != 0 && (panes["PeerID"] != cmd.tab_id || !self.split_visible()) {
            return Ok(());
        }
        if !self.tab_strip_visible() {
            return Ok(());
        }
        if cmd.op == "paneNext" && panes["PeerPage"] == panes["PeerPages"]
            || cmd.op == "panePrev" && panes["PeerPage"] == 1
            || cmd.op == "paneSelect" && panes["Active"] == cmd.id
        {
            return Ok(());
        }
        self.save_peer_scroll();
        let panes = &self.view["panes"];
        if cmd.op == "paneNew" && self.cfg["NewTabSystem"] == false {
            cmd.value = "current".into();
        }
        if cmd.op == "panePick" && cmd.value == "toggle" {
            cmd.multi = true;
            cmd.value.clear();
        }
        if matches!(cmd.op.as_str(), "panePick" | "paneOpen") {
            if panes["PeerView"]["locationGrid"] == true {
                let Some(i) = cmd.id.checked_sub(1) else {
                    return Ok(());
                };
                let row = &panes["PeerView"]["drives"][i];
                let Some(path) = row["path"].as_str() else {
                    return Ok(());
                };
                if cmd.op == "paneOpen" && row["Virtual"] == true {
                    return places::browse(self.ui.hwnd, std::path::Path::new(path));
                }
                cmd.value = path.to_owned();
                if cmd.op == "panePick"
                    && let Some(id) = peer_id(panes)
                {
                    let parked = self.browsers.saved.entry(id).or_default();
                    parked.1 = panes["PeerView"].clone();
                    places::select_item(&mut parked.1, i, &cmd);
                }
            } else if !panes["PeerRows"]
                .as_array()
                .is_some_and(|list| list.iter().any(|row| row["ID"] == cmd.id))
            {
                return Ok(());
            }
        }
        self.notice("")?;
        self.end_path()?;
        self.dispatch(cmd)
    }

    pub(super) fn save_peer_scroll(&mut self) {
        if self.split_visible()
            && let Some(id) = peer_id(&self.view["panes"])
            && let Some((clip, body, base)) = self.peer_viewport()
        {
            let rect = self.bounds(&clip);
            if rect.b > rect.t {
                self.browsers.saved.entry(id).or_default().0 =
                    base + (rect.t - self.bounds(&body).t).max(0.);
            }
        }
    }

    fn list_offset(&self, id: usize, current: f32) -> f32 {
        self.browsers
            .looks
            .get(&(id as u64))
            .copied()
            .unwrap_or(current)
    }

    pub(super) fn tab_snapshot(&self, id: usize) -> (f32, Value) {
        if self.view["panes"]["Active"] != id {
            return self
                .browsers
                .saved
                .get(&(id as u64))
                .cloned()
                .unwrap_or_default();
        }
        if !self.is("locationGrid") {
            return (self.list_offset(id, self.scroll_top()), Value::Null);
        }
        let y = (self.bounds(c"driveScroll").t - self.bounds(c"driveArea").t).max(0.);
        (
            self.list_offset(id, y),
            json!({"locationGrid":true,"systemId":self.view["systemId"],"drives":self.view["drives"],
            "driveCount":self.view["driveCount"],"locationFocus":self.view["locationFocus"],"driveAnchor":self.view["driveAnchor"]}),
        )
    }

    // Tab identity, rather than the directory name, owns the viewport.
    pub(super) fn prepare_panes(&mut self, view: &mut Value, op: &str) -> Result<Option<f32>> {
        let previous = self.view["panes"]["Active"].as_u64().unwrap_or_default();
        let active = view["panes"]["Active"].as_u64().unwrap_or_default();
        let switching = previous != active && previous != 0;
        if switching {
            let (y, state) = self.tab_snapshot(previous as usize);
            self.browsers.saved.insert(previous, (y, state));
        }
        let new = &view["panes"];
        let live = |id: &u64| {
            new["Items"]
                .as_array()
                .is_some_and(|items| items.iter().any(|v| v["ID"] == *id))
        };
        self.browsers.saved.retain(|id, _| live(id));
        self.browsers.looks.retain(|id, _| live(id));
        let mut restore = None;
        if switching {
            self.pointer.clear();
            self.context_target = None;
            let (offset, saved) = self.browsers.saved.remove(&active).unwrap_or_default();
            if !matches!(op, "paneOpen" | "paneUp") {
                places::restore(&saved, view);
                restore = Some(offset);
            }
        } else if !view["Imported"].is_object() {
            places::restore(&self.view, view);
            if matches!(op, "paneClose" | "paneCycle" | "paneReverse") {
                restore = Some(self.scroll_top())
            }
        }
        if view["Imported"].is_object() {
            let incoming = view["Imported"].take();
            let y = incoming["scroll"].as_f64().unwrap_or_default() as f32;
            restore = Some(y);
            if incoming["quickLook"] == true {
                self.browsers.looks.insert(active, y);
            }
            if view["locationGrid"] == true {
                let rows = incoming["selected"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .map(|path| json!({"path":path,"Picked":true}))
                    .collect::<Vec<_>>();
                let anchor = rows.iter().position(|r| r["path"] == incoming["anchor"]);
                places::restore(
                    &json!({"locationGrid":true,"driveCount":rows.len(),"drives":rows,"locationFocus":anchor,"driveAnchor":anchor}),
                    view,
                );
            }
        }
        if let Some(peer) = peer_id(&view["panes"]) {
            let (scroll, parked) = self.browsers.saved.get(&peer).cloned().unwrap_or_default();
            view["panes"]["PeerScroll"] = if matches!(op, "paneNext" | "panePrev") {
                json!(0.)
            } else {
                json!(scroll)
            };
            if view["panes"]["PeerView"]["locationGrid"] == true {
                let mut items = if parked["drives"].is_array() {
                    parked["drives"].clone()
                } else {
                    view["drives"].clone()
                };
                if parked["locationGrid"] != true
                    && let Some(rows) = items.as_array_mut()
                {
                    for row in rows {
                        row["Picked"] = json!(false);
                    }
                }
                view["panes"]["PeerView"]["drives"] = items;
                places::restore(&parked, &mut view["panes"]["PeerView"]);
            }
            if let Some(rows) = view["panes"]["PeerRows"].as_array_mut() {
                for row in rows {
                    row["modified"] = json!(
                        row["mtime"]
                            .as_u64()
                            .map(layout::modified)
                            .unwrap_or_default()
                    );
                }
            }
        }
        Ok(restore)
    }

    fn peer_viewport(&self) -> Option<(std::ffi::CString, std::ffi::CString, f32)> {
        let peer = &self.view["panes"];
        let side = peer["PeerSide"].as_str().filter(|s| !s.is_empty())?;
        let (clip, body, base) = if peer["PeerView"]["locationGrid"] == true {
            (
                format!("peerDriveScroll{side}"),
                format!("peerDriveArea{side}"),
                0.,
            )
        } else {
            let start = peer["PeerView"]["start"].as_u64().unwrap_or_default() as usize;
            let (cols, h) = self.virtual_geometry();
            let base = if start == 0 {
                0.
            } else {
                ((start + 1) / cols) as f32 * h
            };
            (
                format!("peerScroll{side}"),
                format!("peer{side}_steadyRows"),
                base,
            )
        };
        Some((
            std::ffi::CString::new(clip).ok()?,
            std::ffi::CString::new(body).ok()?,
            base,
        ))
    }

    pub(super) fn reset_peer_scroll(&self) {
        if let Some((clip, _, base)) = self.peer_viewport() {
            let y = self.view["panes"]["PeerScroll"]
                .as_f64()
                .unwrap_or_default() as f32;
            unsafe {
                (self.ui.api.debug_scroll_set)(self.ui.find(&clip), (y - base).max(0.));
            }
        }
    }
}

fn peer_id(panes: &Value) -> Option<u64> {
    panes["Items"]
        .as_array()?
        .iter()
        .find(|tab| tab["Peer"] == true)?["ID"]
        .as_u64()
}
