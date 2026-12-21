//! The native bridge passes directory snapshots only. Never hand a received
//! location to the shell's generic Open command.
use super::*;
use std::time::{Duration, Instant};

const OFFER: u32 = WM_APP + 0x65a;
const ACCEPTED: u32 = OFFER + 1;
const INCOMING: &str = "FOLDARC_INCOMING_TAB";
const MAX_UNITS: usize = 1_048_576;

#[derive(Default)]
pub(super) struct Transfer {
    exporting: Option<(usize, isize)>,
    sent: Option<(usize, String)>,
    incoming: Option<(u64, u32, Instant)>,
}

impl Window {
    fn tab_location(&self, id: usize) -> Option<&str> {
        let tab = self.view["panes"]["Items"]
            .as_array()?
            .iter()
            .find(|t| t["ID"] == id)?;
        if tab["LocationGrid"] == true {
            tab["SystemId"].as_str()
        } else {
            tab["Path"].as_str()
        }
    }

    pub(super) fn capture_tab(&self, id: usize) -> foldarc::session::TabView {
        let (scroll, selection) = self.tab_snapshot(id);
        let mut hint = foldarc::session::TabView {
            scroll: scroll.max(0.),
            quick_look: self.browsers.looks.contains_key(&(id as u64)),
            ..Default::default()
        };
        if let Some(rows) = selection["drives"].as_array() {
            let anchor = selection["driveAnchor"].as_u64();
            for (i, row) in rows.iter().enumerate() {
                if row["Picked"] == true
                    && let Some(key) = row["path"].as_str()
                {
                    if anchor == Some(i as u64) {
                        hint.anchor = key.to_owned();
                    }
                    hint.selected.push(key.to_owned());
                }
            }
        }
        hint
    }

    pub(super) fn attach_tabs(&mut self) -> Result<()> {
        unsafe {
            (self.ui.api.foldarc_tab_attach)(self.ui.hwnd as u64, 1);
        }
        if let Ok(text) = std::env::var(INCOMING)
            && let Some((source, ticket)) = text.split_once(':')
            && let (Ok(source), Ok(ticket)) = (source.parse(), ticket.parse())
        {
            self.accept_tab(source, ticket)?;
        }
        Ok(())
    }

    pub(super) fn offer_tab(&mut self, id: usize, pos: isize) -> Result<()> {
        if self.pending.is_some() || self.tab_location(id).is_none() {
            return Ok(());
        }
        self.dispatch(Command {
            id,
            tab_view: Some(self.capture_tab(id)),
            ..Command::new("paneExport")
        })?;
        self.tab_link.exporting = Some((id, pos));
        Ok(())
    }

    pub(super) fn send_tab_offer(&mut self, name: Vec<u16>) -> Result<()> {
        let Some((id, pos)) = self.tab_link.exporting.take() else {
            return Ok(());
        };
        let Some(path) = self.tab_location(id).map(str::to_owned) else {
            return Ok(());
        };
        if name.len() > MAX_UNITS || !self.tab_strip_visible() {
            return Ok(());
        }

        let hwnd = self.ui.hwnd as u64;
        let key = unsafe { (self.ui.api.foldarc_tab_offer)(hwnd, pos, name.as_ptr()) };
        if key == 0 {
            return Ok(());
        }
        self.tab_link.sent = Some((id, path));
        if key > 1 {
            let launched = std::env::current_exe().and_then(|exe| {
                std::process::Command::new(exe)
                    .env(INCOMING, format!("{hwnd}:{key}"))
                    .spawn()
            });
            let pid = launched.as_ref().map_or(0, |child| child.id());
            unsafe {
                (self.ui.api.foldarc_tab_child)(hwnd, pid);
            }
            launched?;
        }
        Ok(())
    }

    fn accept_tab(&mut self, source: u64, key: u32) -> Result<()> {
        if !self.is("home") && !self.tab_strip_visible() {
            return Ok(());
        }
        let mut buf = vec![0u16; 32768];
        let take = |buf: &mut [u16]| unsafe {
            (self.ui.api.foldarc_tab_take)(
                self.ui.hwnd as u64,
                source,
                key,
                buf.as_mut_ptr(),
                buf.len() as u32,
            )
        };
        let size = take(&mut buf);
        if !(2..=MAX_UNITS as i32).contains(&size) {
            return Ok(());
        }
        let n = size as usize;
        if n > buf.len() {
            buf.resize(n, 0);
            if take(&mut buf) != size {
                return Ok(());
            }
        }
        if buf[n - 1] != 0 || buf[..n - 1].contains(&0) {
            return Ok(());
        }
        let value = String::from_utf16(&buf[..n - 1])?;
        self.dispatch(Command {
            value,
            ..Command::new("paneImport")
        })?;
        self.tab_link.incoming = Some((source, key, Instant::now()));
        Ok(())
    }

    pub(super) fn confirm_tab_import(&mut self) {
        if let Some((source, key, start)) = self.tab_link.incoming.take()
            && start.elapsed() < Duration::from_secs(30)
        {
            unsafe {
                (self.ui.api.foldarc_tab_reply)(self.ui.hwnd as u64, source, key);
            }
        }
    }

    pub(super) fn transfer_message(&mut self, msg: &MSG) -> Result<bool> {
        if !matches!(msg.message, OFFER | ACCEPTED) {
            return Ok(false);
        }
        if self.busy
            || self.pending.is_some()
            || self.settings
            || self.tab_drag.is_some()
            || self.modal_open()
        {
            return Ok(true);
        }
        let other = msg.wParam as u64;
        let key = msg.lParam as u32;
        if msg.message == OFFER {
            self.accept_tab(other, key)?;
        } else if unsafe { (self.ui.api.foldarc_tab_confirm)(self.ui.hwnd as u64, other, key) } != 0
            && let Some((id, path)) = self.tab_link.sent.take()
            && self.tab_strip_visible()
            && self.tab_location(id) == Some(path.as_str())
        {
            if self.view["panes"]["Items"]
                .as_array()
                .is_some_and(|tabs| tabs.len() == 1)
            {
                self.command(Command::new("home"))?;
            } else {
                self.pane_command(Command {
                    id,
                    ..Command::new("paneClose")
                })?;
            }
        }
        Ok(true)
    }
}
