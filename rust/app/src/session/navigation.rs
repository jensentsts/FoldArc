//! History is bounded, and owns only locations and small row bookmarks.
//! It never holds a directory listing, archive reader, password, or clipboard data.
use super::*;
use std::collections::HashSet;
use std::ffi::OsString;

const HISTORY_LIMIT: usize = 128;
const SELECTION_LIMIT: usize = 512;

pub(super) struct Visit {
    pub(super) place: Place,
    pub(super) rows: Option<Rows>,
    pub(super) hint: Option<Arc<TabView>>,
    pub(super) query: String,
}

pub(super) struct Rows {
    pub(super) kind: String,
    pub(super) days: u32,
    pub(super) query: String,
    pub(super) sort: Sort,
    pub(super) desc: bool,
    pub(super) start: usize,
    pub(super) limit: usize,
    pub(super) anchor: Option<OsString>,
    pub(super) selected: HashSet<OsString>,
}

impl Book {
    pub(super) fn row_key(&self, id: usize) -> OsString {
        if let Some(list) = &self.listing {
            return list.list[id].key().to_owned();
        }
        if self.query.is_empty() || self.index.format == Format::Folder {
            return self.index.name(id).into();
        }
        self.index.relative(id).into()
    }

    pub(super) fn remember_rows(&self) -> Rows {
        let anchor = self
            .anchor
            .filter(|id| self.selected.contains(id))
            .map(|id| self.row_key(id));
        let selected = if self.selected.len() <= SELECTION_LIMIT {
            self.selected.iter().map(|&id| self.row_key(id)).collect()
        } else {
            anchor.iter().cloned().collect()
        };
        Rows {
            kind: self.kind.clone(),
            days: self.days,
            query: self.query.clone(),
            desc: self.desc,
            sort: self.sort,
            start: self.start,
            limit: self.limit,
            anchor,
            selected,
        }
    }

    pub(super) fn restore_rows(&mut self, rows: &Rows) -> Result<()> {
        if self.kind != rows.kind
            || self.days != rows.days
            || self.sort != rows.sort
            || self.desc != rows.desc
            || self.query != rows.query
        {
            self.kind.clone_from(&rows.kind);
            self.days = rows.days;
            self.sort = rows.sort;
            self.desc = rows.desc;
            self.query.clone_from(&rows.query);
            self.update(true)?;
        }
        self.start = rows.start.min(self.order.len().saturating_sub(1));
        self.limit = rows.limit;
        self.focus = None;
        self.marquee = None;
        self.anchor = None;
        self.selected = Arc::default();
        if !rows.selected.is_empty() {
            for (pos, &id) in self.order.iter().enumerate() {
                let key = self.row_key(id);
                if rows.selected.contains(&key) {
                    if Some(&key) == rows.anchor.as_ref() {
                        self.anchor = Some(id);
                        self.focus = Some(pos);
                    }
                    Arc::make_mut(&mut self.selected).insert(id);
                    if self.selected.len() == rows.selected.len() {
                        break;
                    }
                }
            }
        }
        Ok(())
    }
}

impl Session {
    pub(super) fn visit(&self) -> Arc<Visit> {
        self.visit_with(self.view_hint.clone())
    }

    pub(super) fn visit_with(&self, hint: Option<Arc<TabView>>) -> Arc<Visit> {
        Arc::new(Visit {
            hint,
            query: self.drive_query.clone(),
            place: self.place.clone(),
            rows: self.active().map(Book::remember_rows),
        })
    }

    pub(super) fn bookmark(&mut self, visit: &Arc<Visit>) {
        if visit.place == Place::Home {
            return;
        }
        self.resume = Some(visit.clone());
        if let Place::Shelf(id) = &visit.place {
            self.shelves.insert(id.clone(), visit.clone());
        }
        if visit.place.in_workspace() {
            self.workspace = Some(visit.clone());
        } else {
            self.manager = Some(visit.clone());
        }
    }

    pub(super) fn retain_places(&mut self, keep: impl Fn(&Place) -> bool) {
        self.panes.retain(&keep);
        self.back.retain(|v| keep(&v.place));
        self.forward.retain(|v| keep(&v.place));
        self.shelves.retain(|_, v| keep(&v.place));
        for entry in [&mut self.resume, &mut self.manager, &mut self.workspace] {
            if entry.as_ref().is_some_and(|v| !keep(&v.place)) {
                *entry = None;
            }
        }
    }

    pub(super) fn push_back(&mut self, visit: Arc<Visit>) {
        if self.back.len() >= HISTORY_LIMIT {
            self.back.pop_front();
        }
        self.back.push_back(visit);
    }

    pub(super) fn restore(&mut self, visit: &Visit, cancel: &Cancel) -> Result<()> {
        self.jump(visit.place.clone(), cancel)?;
        if let Some(rows) = &visit.rows {
            self.book()?.restore_rows(rows)?;
        }
        self.drive_query.clone_from(&visit.query);
        self.restored = visit.hint.clone();
        if self.place.system().is_some() && self.restored.is_none() {
            self.restored = Some(Arc::default());
        }
        Ok(())
    }

    pub(super) fn show_manager(&mut self, cancel: &Cancel) -> Result<()> {
        if !self.place.in_workspace() && self.place != Place::Home {
            return Ok(());
        }
        if let Some(visit) = self.manager.clone() {
            if self.restore(&visit, cancel).is_ok() {
                return Ok(());
            }
            // A disconnected drive must not trap the user in the workspace.
            cancel.check()?;
            self.manager = None;
        }
        self.jump(Place::system_root(), cancel)
    }

    pub(super) fn show_workspace(&mut self, cancel: &Cancel) -> Result<()> {
        if self.place.in_workspace() {
            return Ok(());
        }
        if let Some(visit) = self.workspace.clone() {
            if self.restore(&visit, cancel).is_ok() {
                return Ok(());
            }
            cancel.check()?;
            self.workspace = None;
        }
        let next = self
            .tabs
            .iter()
            .find(|b| b.id == self.last_tab && b.pinned.is_none())
            .or_else(|| self.tabs.iter().find(|b| b.pinned.is_none()))
            .map(Book::place)
            .unwrap_or(Place::Desk);
        self.jump(next, cancel)
    }

    pub(super) fn resume_list(&mut self, cancel: &Cancel) -> Result<()> {
        if self.resume.as_ref().is_some_and(|v| v.place.in_workspace()) {
            return self.show_workspace(cancel);
        }
        self.show_manager(cancel)
    }

    pub(super) fn travel(&mut self, forward: bool, cancel: &Cancel) -> Result<()> {
        let from = self.visit();
        while let Some(target) = if forward {
            self.forward.pop()
        } else {
            self.back.pop_back()
        } {
            cancel.check()?;
            if target.place == self.place {
                continue;
            }
            if let Err(error) = self.restore(&target, cancel) {
                // A deleted folder may be skipped. Access denied, cancellation
                // and password errors stay retryable through Session::apply.
                if error.downcast_ref::<std::io::Error>().is_some_and(|e| {
                    matches!(
                        e.kind(),
                        std::io::ErrorKind::NotFound | std::io::ErrorKind::NotADirectory
                    )
                }) {
                    continue;
                }
                return Err(error);
            }
            self.bookmark(&from);
            if forward {
                self.push_back(from);
            } else {
                self.forward.push(from);
            }
            break;
        }
        Ok(())
    }
}
