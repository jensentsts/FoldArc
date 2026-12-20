//! A path entered in the address bar can select a regular file but must never
//! launch a program or hand arbitrary user input to the Windows shell.
use super::*;
use std::path::Component;

fn is_archive(path: &Path) -> bool {
    foldarc_core::volumes::base(path).is_some()
        || foldarc_core::spanned::is_part(path)
        || Format::from_path(path).is_some() && !Format::document(path)
}

fn same_name(left: &str, right: &str) -> bool {
    left == right || cfg!(windows) && left.eq_ignore_ascii_case(right)
}

// Resolve . and .. lexically without canonicalizing the directory through a
// junction. Keep drive roots and UNC prefixes intact on Windows.
fn clean(path: &Path) -> PathBuf {
    let mut out = PathBuf::new();
    for part in path.components() {
        match part {
            Component::CurDir => {}
            Component::ParentDir => {
                out.pop();
            }
            _ => out.push(part),
        }
    }
    out
}

// Try literal filesystem names first. A backslash can be part of a Unix
// filename, but also separates members in paths pasted from Explorer. Only
// translate separators after finding an actual archive on disk.
fn archive_route(path: &Path, cancel: &Cancel) -> Result<Option<(PathBuf, String)>> {
    for ancestor in path.ancestors() {
        let Some(leaf) = ancestor.file_name().and_then(|s| s.to_str()) else {
            break;
        };
        let separators = leaf.rmatch_indices('\\').map(|(i, _)| i);
        for end in std::iter::once(leaf.len()).chain(separators) {
            cancel.check()?;
            let (name, member) = leaf.split_at(end);
            let outer = ancestor.with_file_name(name.strip_suffix('!').unwrap_or(name));
            if !is_archive(&outer) || !outer.is_file() {
                continue;
            }
            let mut inside = member.trim_start_matches('\\').to_owned();
            if ancestor != path {
                if !inside.is_empty() {
                    inside.push('/');
                }
                inside.push_str(&path.strip_prefix(ancestor)?.to_string_lossy());
            }
            return Ok(Some((outer, inside.replace('\\', "/"))));
        }
    }
    Ok(None)
}

impl Book {
    pub(super) fn focus_child(&mut self, path: &Path) -> Result<()> {
        self.focus_children([path])
    }

    pub(super) fn focus_children<'a>(
        &mut self,
        paths: impl IntoIterator<Item = &'a Path>,
    ) -> Result<()> {
        let key = |name: &str| {
            if cfg!(windows) {
                name.to_ascii_lowercase()
            } else {
                name.to_owned()
            }
        };
        let mut names = std::collections::HashSet::new();
        for path in paths {
            names.insert(key(path
                .file_name()
                .and_then(|n| n.to_str())
                .ok_or("无法读取文件名")?));
        }
        let mut selected = BTreeSet::new();
        for &id in self.index.children(self.dir) {
            if names.remove(&key(self.index.name(id))) {
                selected.insert(id);
            }
            if names.is_empty() {
                break;
            }
        }
        if !names.is_empty() || selected.is_empty() {
            return Err("找不到所选文件，请刷新目录".into());
        }
        self.query.clear();
        self.update(true)?;
        self.anchor = self.order.iter().find(|id| selected.contains(*id)).copied();
        self.selected = Arc::new(selected);
        self.update(false)
    }
}

impl Session {
    fn virtual_location(&self, input: &str) -> Option<Place> {
        if let Some(location) = SystemLocation::parse(input) {
            return Some(Place::System(location));
        }
        if [
            "文件工作台",
            "工作台",
            "File Workbench",
            "Workbench",
            "ファイル作業台",
        ]
        .iter()
        .any(|s| input.eq_ignore_ascii_case(s))
        {
            return Some(Place::Desk);
        }
        self.providers
            .iter()
            .find(|s| {
                s.name.eq_ignore_ascii_case(input)
                    || s.id.eq_ignore_ascii_case(input)
                    || s.history() && matches!(input, "剪贴板" | "剪切板" | "クリップボード")
                    || s.id == "station"
                        && matches!(input, "中转站" | "文件中转站" | "File station")
            })
            .map(|s| Place::Shelf(s.id.clone()))
    }

    pub(super) fn address(&mut self, input: &str, password: &str, cancel: &Cancel) -> Result<()> {
        let text = input.trim();
        let text = text
            .strip_prefix('"')
            .and_then(|s| s.strip_suffix('"'))
            .unwrap_or(text);
        if text.is_empty() || text.contains(['\0', '\r', '\n']) {
            return Err("路径无效".into());
        }
        if text == ".." {
            return self.execute(Command::new("up"), cancel);
        }
        let mut slash = if cfg!(windows) || matches!(self.place, Place::Archive(..)) {
            text.replace('\\', "/")
        } else {
            text.to_owned()
        };
        if cfg!(windows)
            && slash.len() == 2
            && slash.ends_with(':')
            && slash.as_bytes()[0].is_ascii_alphabetic()
        {
            slash.push('/');
        }
        let raw = Path::new(&slash);
        let virtual_target = self.virtual_location(&slash);
        if let Place::Archive(..) = self.place {
            let b = self.active().ok_or("压缩包已关闭")?;
            let prefix = b.address().replace('\\', "/");
            if let Some(suffix) = slash.get(prefix.len()..)
                && same_name(&slash[..prefix.len()], &prefix)
                && (suffix.is_empty() || suffix.starts_with("!/") || suffix.starts_with('/'))
            {
                return self.inside("", suffix.trim_start_matches('!'), password, cancel);
            }
            let rooted = slash.starts_with('/') && !slash.starts_with("//");
            if rooted && (cfg!(windows) || b.index.directory(&slash).is_some()) {
                return self.inside("", &slash, password, cancel);
            }
            if !raw.is_absolute() {
                let base = b.index.relative(b.dir);
                if let Some(place) = virtual_target
                    && !b
                        .index
                        .children(b.dir)
                        .iter()
                        .any(|&id| b.index.name(id) == slash)
                {
                    return self.jump(place, cancel);
                }
                return self.inside(&base, &slash, password, cancel);
            }
        }

        // In the manager a real file or folder wins over a shelf alias. The
        // virtual screens have no filesystem base path of their own.
        let path = if raw.is_absolute() {
            clean(raw)
        } else if let Some(base) = self.local_dir() {
            clean(&base.join(raw))
        } else if let Some(place) = virtual_target {
            return self.jump(place, cancel);
        } else {
            return Err("请输入完整路径".into());
        };
        match path.metadata() {
            Ok(meta) if meta.is_dir() => self.open(&path, password, cancel),
            Ok(meta) if !meta.is_file() => Err("路径无效".into()),
            Ok(_) if is_archive(&path) => {
                self.open(&path, password, cancel)?;
                self.inside("", "", password, cancel)
            }
            Ok(_) => {
                let parent = path.parent().ok_or("找不到文件所在的目录")?;
                self.open(parent, "", cancel)?;
                self.book()?.focus_child(&path)
            }
            Err(e) => {
                if let Some(place) = virtual_target {
                    return self.jump(place, cancel);
                }
                if let Some((outer, part)) = archive_route(&path, cancel)? {
                    self.open(&outer, password, cancel)?;
                    return self.inside("", &part, password, cancel);
                }
                Err(e.into())
            }
        }
    }

    fn inside(&mut self, base: &str, path: &str, password: &str, cancel: &Cancel) -> Result<()> {
        let mut route = Vec::new();
        for part in base.split('/').chain(path.split('/')) {
            match part {
                "" | "." => {}
                ".." => {
                    route.pop();
                }
                name => route.push(name),
            }
        }
        let mut dir = ROOT;
        for part in route {
            cancel.check()?;
            let b = self.book()?;
            let children = b.index.children(dir);
            if let Some(&id) = children
                .iter()
                .find(|&&id| b.index.is_dir(id) && b.index.name(id) == part)
            {
                dir = id;
                continue;
            }
            let leaf = part.strip_suffix('!').unwrap_or(part);
            if !is_archive(Path::new(leaf)) {
                return Err("找不到包内目录".into());
            }
            let id = *children
                .iter()
                .find(|&&id| !b.index.is_dir(id) && b.index.name(id) == leaf)
                .ok_or("找不到包内压缩包")?;
            b.change_dir(dir)?;
            b.pick(id, false, false)?;
            if b.index.info(id).encrypted && b.password.is_empty() {
                b.password = password.into();
            }
            self.member(id, password, cancel)?;
            dir = ROOT;
        }
        let b = self.book()?;
        b.change_dir(dir)?;
        self.place = Place::Archive(b.id, b.index.relative(dir));
        Ok(())
    }
}
