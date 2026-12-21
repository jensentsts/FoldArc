//! The wire format carries only directory bookmarks and provider IDs.
//! No catalog handles, passwords, archive paths, or executable commands.
use super::*;
use crate::session::navigation::Rows;
use serde::{Deserialize, Serialize};

#[derive(Clone, Default, Serialize)]
pub struct TabView {
    pub scroll: f32,
    #[serde(rename = "quickLook")]
    pub quick_look: bool,
    pub selected: Vec<String>,
    pub anchor: String,
}

#[derive(Default, Serialize, Deserialize)]
#[serde(default, deny_unknown_fields)]
struct Entry {
    kind: String,
    path: String,
    selected: Vec<String>,
    anchor: String,
    top: usize,
    scroll: f32,
    #[serde(rename = "quickLook", skip_serializing_if = "std::ops::Not::not")]
    quick_look: bool,
    query: String,
    sort: String,
    desc: bool,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub(super) struct Snapshot {
    version: u32,
    current: Entry,
    #[serde(default)]
    back: Vec<Entry>,
    #[serde(default)]
    forward: Vec<Entry>,
}

fn directory(path: &str) -> bool {
    let p = Path::new(path);
    #[cfg(windows)]
    {
        use std::path::{Component, Prefix};
        let normalized = path.replace('\\', "/");
        if normalized.starts_with("//./") || normalized.starts_with("//?/") {
            return false;
        }
        let Some(Component::Prefix(prefix)) = p.components().next() else {
            return false;
        };
        if !matches!(prefix.kind(), Prefix::Disk(_) | Prefix::UNC(..)) || path[2..].contains(':') {
            return false;
        }
    }
    p.is_absolute()
        && !path.contains(['\0', '\r', '\n'])
        && !path
            .split(|c| c == '/' || cfg!(windows) && c == '\\')
            .any(|s| matches!(s, "." | ".."))
}

impl Entry {
    fn validate(&self) -> Result<()> {
        let folder = self.kind == "folder";
        let safe = |name: &str| {
            !name.is_empty()
                && !name.contains(['\0', '\r', '\n'])
                && (!folder
                    || (!name.contains('/')
                        && (!cfg!(windows) || !name.contains(['\\', ':']))
                        && !matches!(name, "." | "..")))
        };
        if !(folder && directory(&self.path) || self.kind == "root" && self.path.is_empty())
            || !self.selected.iter().all(|name| safe(name))
            || !self.anchor.is_empty() && !self.selected.contains(&self.anchor)
            || self.top > i32::MAX as usize
            || !self.scroll.is_finite()
            || self.scroll < 0.
            || self.query.contains('\0')
            || !matches!(
                self.sort.as_str(),
                "" | "name" | "type" | "size" | "modified" | "date"
            )
        {
            return Err("标签位置或视图参数无效".into());
        }
        Ok(())
    }

    fn capture(place: &Place, rows: Option<&Rows>, query: &str, hint: &TabView) -> Result<Self> {
        let mut e = Self {
            scroll: hint.scroll,
            quick_look: hint.quick_look,
            sort: "name".into(),
            ..Self::default()
        };
        match place {
            Place::System(_) => {
                e.kind = "root".into();
                e.query = query.into();
                e.selected = hint.selected.clone();
                e.anchor = hint.anchor.clone();
            }
            Place::Folder(path) => {
                e.kind = "folder".into();
                e.path = path.to_str().ok_or("标签路径无法编码")?.into();
                if let Some(rows) = rows {
                    e.selected = rows
                        .selected
                        .iter()
                        .map(|key| key.to_string_lossy().into_owned())
                        .collect();
                    e.selected.sort();
                    e.anchor = rows
                        .anchor
                        .as_ref()
                        .map(|key| key.to_string_lossy().into_owned())
                        .unwrap_or_default();
                    e.top = rows.start;
                    e.query = rows.query.clone();
                    e.desc = rows.desc;
                    e.sort = match rows.sort {
                        Sort::Modified => "modified",
                        Sort::Size => "size",
                        Sort::Type => "type",
                        _ => "name",
                    }
                    .into();
                }
            }
            _ => return Err("仅可传递目录标签".into()),
        }
        e.validate()?;
        Ok(e)
    }

    fn visit(self) -> Arc<Visit> {
        let root = self.kind == "root";
        let mut hint = TabView {
            scroll: self.scroll,
            quick_look: self.quick_look,
            ..Default::default()
        };
        let mut visit = Visit {
            place: Place::system_root(),
            rows: None,
            hint: None,
            query: String::new(),
        };
        if root {
            visit.query = self.query;
            hint.selected = self.selected;
            hint.anchor = self.anchor;
        } else {
            visit.place = Place::Folder(self.path.into());
            visit.rows = Some(Rows {
                kind: String::new(),
                days: 0,
                query: self.query,
                sort: match self.sort.as_str() {
                    "size" => Sort::Size,
                    "type" => Sort::Type,
                    "modified" | "date" => Sort::Modified,
                    _ => Sort::Name,
                },
                desc: self.desc,
                start: self.top,
                limit: PAGE,
                anchor: (!self.anchor.is_empty()).then(|| self.anchor.into()),
                selected: self.selected.into_iter().map(Into::into).collect(),
            });
        }
        visit.hint = Some(Arc::new(hint));
        Arc::new(visit)
    }
}

impl Snapshot {
    pub(super) fn location(path: &str, root: bool) -> Result<Self> {
        let current = Entry {
            kind: if root { "root" } else { "folder" }.into(),
            path: path.into(),
            ..Default::default()
        };
        current.validate()?;
        Ok(Self {
            version: 2,
            current,
            back: Vec::new(),
            forward: Vec::new(),
        })
    }
    pub(super) fn decode(text: &str) -> Result<Self> {
        if text.encode_utf16().count() >= 1_048_576 {
            return Err("标签数据过大".into());
        }
        let data: Self = serde_json::from_str(text)?;
        if data.version != 2 || data.back.len() > 128 || data.forward.len() > 128 {
            return Err("标签版本或历史长度无效".into());
        }
        for e in std::iter::once(&data.current)
            .chain(&data.back)
            .chain(&data.forward)
        {
            e.validate()?;
        }
        Ok(data)
    }
    pub(super) fn install(self, state: &mut Session, cancel: &Cancel) -> Result<()> {
        let current = self.current.visit();
        if let Place::Folder(path) = &current.place
            && !path.is_dir()
        {
            return Err("标签目录不可用".into());
        }
        state.restore(&current, cancel)?;
        state.back = self.back.into_iter().map(Entry::visit).collect();
        state.forward = self.forward.into_iter().map(Entry::visit).collect();
        state.manager = None;
        state.resume = None;
        cancel.check()?;
        Ok(())
    }
}

impl Session {
    pub fn restored_tab_view(&self) -> Option<&TabView> {
        self.restored.as_deref()
    }
    pub fn export_tab(&self, id: usize, hint: &TabView) -> Result<String> {
        let id = id.checked_sub(1).ok_or("标签不存在")?;
        let active;
        let b = if self.panes.active == id {
            active = self.snapshot_browser();
            &active
        } else {
            self.panes.parked.get(&id).ok_or("标签已关闭")?
        };
        let rows = b
            .local
            .as_ref()
            .filter(|_| matches!(b.place, Place::Folder(_)))
            .map(|book| {
                let mut rows = book.remember_rows();
                // History bookmarks are capped; a live tab retains the complete selection.
                rows.selected = book.selected.iter().map(|&i| book.row_key(i)).collect();
                rows
            });
        let current = Entry::capture(&b.place, rows.as_ref(), &b.query, hint)?;
        let history = |v: &Arc<Visit>| {
            if !matches!(v.place, Place::Folder(_) | Place::System(_)) {
                return None;
            }
            Some(Entry::capture(
                &v.place,
                v.rows.as_ref(),
                &v.query,
                v.hint.as_deref().unwrap_or(&TabView::default()),
            ))
        };
        let data = Snapshot {
            version: 2,
            current,
            back: b.back.iter().filter_map(history).collect::<Result<_>>()?,
            forward: b
                .forward
                .iter()
                .filter_map(history)
                .collect::<Result<_>>()?,
        };
        let text = serde_json::to_string(&data)?;
        if text.encode_utf16().count() >= 1_048_576 {
            return Err("标签数据过大".into());
        }
        Ok(text)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(windows)]
    #[test]
    fn device_paths_are_never_directory_bookmarks() {
        for path in [
            "//?/C:/folder",
            "//./PhysicalDrive0",
            "C:/data/../escape",
            "shell:folder",
            "D:relative",
        ] {
            assert!(!directory(path), "{path}");
        }
        assert!(directory("C:/folder"));
        assert!(directory("//host/share/folder"));
    }

    fn receive(state: &mut Session, value: String) -> Result<()> {
        state.apply(
            Command {
                value,
                ..Command::new("paneImport")
            },
            &Cancel::default(),
        )
    }

    #[test]
    fn folder_round_trip_keeps_rows_history_and_scroll() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let path = tmp.path();
        for i in 0..24 {
            std::fs::write(path.join(format!("sample-{i:02}.txt")), b"x")?;
        }
        let text = json!({"version":2,
 "current":{"kind":"folder","path":path,"top":4,"scroll":72.5,"query":"sample","sort":"size","desc":true,
 "selected":["sample-03.txt","sample-12.txt"],"anchor":"sample-12.txt"},
 "back":[{"kind":"root","query":"usb","selected":["device"],"anchor":"device","scroll":35}],
 "forward":[{"kind":"root","query":"drive"}]});
        let mut source = Session::default();
        receive(&mut source, text.to_string())?;
        let hint = source.restored_tab_view().unwrap().clone();
        let wire = source.export_tab(1, &hint)?;
        let mut target = Session::default();
        receive(&mut target, wire)?;
        let folder = target.active().unwrap();
        assert_eq!(folder.start, 4);
        assert_eq!(folder.query, "sample");
        assert!(folder.desc && folder.sort == Sort::Size);
        assert_eq!(folder.selected.len(), 2);
        assert_eq!(folder.index.name(folder.anchor.unwrap()), "sample-12.txt");
        assert_eq!(target.restored_tab_view().unwrap().scroll, 72.5);
        assert_eq!(target.forward.len(), 1);
        let cancel = Cancel::default();
        target.apply(
            Command {
                tab_view: Some(hint),
                ..Command::new("back")
            },
            &cancel,
        )?;
        assert_eq!(target.drive_query, "usb");
        assert_eq!(target.restored_tab_view().unwrap().anchor, "device");
        target.apply(Command::new("forward"), &cancel)?;
        assert_eq!(target.active().unwrap().selected.len(), 2);
        target.apply(Command::new("forward"), &cancel)?;
        assert_eq!(target.drive_query, "drive");
        Ok(())
    }

    #[test]
    fn bad_payload_does_not_replace_a_tab() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let mut state = Session::default();
        state.apply(
            Command::open(vec![tmp.path().to_owned()]),
            &Cancel::default(),
        )?;
        let before = state.pane_model(&[]);
        for payload in [
            json!({"version":1,"current":{"kind":"root"}}),
            json!({"version":2,"current":{"kind":"folder","path":tmp.path(),"selected":["../escape"]}}),
            json!({"version":2,"current":{"kind":"root","scroll":-1}}),
            json!({"version":2,"current":{"kind":"root"},"back":[{"kind":"folder","path":"relative"}]}),
            json!({"version":2,"current":{"kind":"root","path":"shell:Applications"}}),
            json!({"version":2,"current":{"kind":"root","anchor":"missing"}}),
            json!({"version":2,"current":{"kind":"root"},"forward":vec![json!({"kind":"root"});129]}),
        ] {
            assert!(receive(&mut state, payload.to_string()).is_err());
            assert_eq!(state.pane_model(&[]), before);
        }
        Ok(())
    }

    #[test]
    fn parked_tab_exports_its_own_view() -> Result<()> {
        let mut state = Session::default();
        let c = Cancel::default();
        let tmp = tempfile::tempdir()?;
        state.apply(Command::open(vec![tmp.path().to_owned()]), &c)?;
        state.apply(Command::new("paneNew"), &c)?;
        let snapshot = Snapshot::decode(&state.export_tab(1, &TabView::default())?)?;
        assert_eq!(snapshot.current.path, tmp.path().to_str().unwrap());
        let hint = TabView {
            scroll: 9.,
            quick_look: true,
            selected: vec!["provider:item".into()],
            anchor: "provider:item".into(),
        };
        let mut target = Session::default();
        receive(&mut target, state.export_tab(2, &hint)?)?;
        assert!(target.restored_tab_view().unwrap().quick_look);
        assert_eq!(target.restored_tab_view().unwrap().selected, hint.selected);
        Ok(())
    }
}
