use super::*;

// Selection is keyed by member ID. Window bounds and hit tests use positions
// in the current sorted/filtered order, including items outside the window.
#[derive(Clone)]
pub(super) struct Marquee {
    original: Arc<BTreeSet<usize>>,
    first: Option<usize>,
}

impl Book {
    pub(super) fn viewport(&mut self, cmd: &Command) -> Result<()> {
        self.start = cmd.id.min(self.order.len().saturating_sub(1));
        self.limit = if cmd.value.is_empty() {
            PAGE
        } else {
            cmd.value.parse::<usize>()?.clamp(1, 1024)
        };
        Ok(())
    }

    pub(super) fn reveal_focus(&mut self) {
        if let Some(pos) = self.focus
            && !(self.start..self.start.saturating_add(self.limit)).contains(&pos)
        {
            self.start = pos / self.limit * self.limit;
        }
    }

    pub(super) fn move_focus(&mut self, cmd: &Command) -> Result<()> {
        if self.order.is_empty() {
            return Ok(());
        }
        let last = self.order.len() - 1;
        let pos = match cmd.op.as_str() {
            "focusFirst" => 0,
            "focusLast" => last,
            "focusNext" => self
                .focus
                .map_or_else(|| cmd.id.saturating_sub(1), |i| i.saturating_add(cmd.id))
                .min(last),
            _ => self.focus.unwrap_or(0).saturating_sub(cmd.id),
        };
        self.pick(self.order[pos], cmd.multi, cmd.range)?;
        self.reveal_focus();
        Ok(())
    }

    // id and end are inclusive. Optional grid columns are zero-based and
    // inclusive, with leading slots reserved for non-member tiles.
    pub(super) fn box_select(&mut self, cmd: &Command) -> Result<()> {
        let snapshot = self.marquee.get_or_insert_with(|| Marquee {
            original: self.selected.clone(),
            first: None,
        });
        let mut picked = if cmd.multi || cmd.range {
            snapshot.original.clone()
        } else {
            Arc::default()
        };
        snapshot.first = None;
        if !cmd.value.is_empty() {
            let fields = cmd
                .value
                .split(',')
                .map(str::parse::<usize>)
                .collect::<std::result::Result<Vec<_>, _>>()?;
            let (end, cols, left, right, lead) = match *fields.as_slice() {
                [end] => (end, 1, 0, 0, 0),
                [end, cols, left, right, lead] if left <= right && right < cols => {
                    (end, cols, left, right, lead)
                }
                _ => return Err("invalid selection bounds".into()),
            };
            let lo = cmd.id.min(end);
            let hi = cmd.id.max(end).saturating_add(1).min(self.order.len());
            for i in lo..hi {
                let col = i.saturating_add(lead) % cols;
                if !(left..=right).contains(&col) {
                    continue;
                }
                snapshot.first.get_or_insert(i);
                let id = self.order[i];
                let ids = Arc::make_mut(&mut picked);
                if !cmd.multi || !ids.remove(&id) {
                    ids.insert(id);
                }
            }
        }
        self.selected = picked;
        if cmd.op == "boxCommit" {
            self.finish_box(false);
        }
        Ok(())
    }

    pub(super) fn finish_box(&mut self, cancel: bool) {
        if let Some(snapshot) = self.marquee.take() {
            if cancel {
                self.selected = snapshot.original;
            } else if let Some(i) = snapshot.first {
                self.anchor = Some(self.order[i]);
                self.focus = Some(i);
            }
        }
    }
}
