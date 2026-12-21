//! ZIP preview switching is explicit and reversible. Only the known legacy Go
//! FoldArc handler can be temporarily replaced, never another provider.
use super::*;

const LEGACY_GO: &str = "{D80222E5-73EF-44B8-9E45-A8EFD7116043}";
const CLASS_ID: &str = "{BBAA0946-87EB-44D4-952B-E4F233A4A714}";
const ASSOCIATION: &str = r"Software\Classes\.zip\shellex\{8895b1c6-b41f-4c1c-a562-0d564250836f}";
const HANDLERS: &str = r"Software\Microsoft\Windows\CurrentVersion\PreviewHandlers";
const NAME: &str = "FoldArc Rust ZIP Preview";

fn dll(dir: &Path) -> PathBuf {
    dir.join(format!("FoldArcPreview-{}.dll", version()))
}

fn entries(dir: &Path) -> Result<Vec<Item>> {
    let class = format!(r"Software\Classes\CLSID\{CLASS_ID}");
    let server = format!(r"{class}\InprocServer32");
    Ok(vec![
        Item::new(&server, "", dll(dir).to_str().ok_or("无法读取程序路径")?),
        Item::new(&server, "ThreadingModel", "Apartment"),
        Item::new(&class, "", NAME),
        Item::new(&class, "AppID", "{6d2b5079-2f0b-48dd-ab7f-97cec514d30b}"),
        Item::new(HANDLERS, CLASS_ID, NAME),
        Item::new(ASSOCIATION, "", CLASS_ID),
    ])
}

fn owned(dir: &Path, value: &str) -> bool {
    let path = Path::new(value);
    let Some(parent) = path.parent() else {
        return false;
    };
    if !parent.as_os_str().eq_ignore_ascii_case(dir.as_os_str()) {
        return false;
    }
    let name = path
        .file_name()
        .unwrap_or_default()
        .to_string_lossy()
        .to_ascii_lowercase();
    let Some(n) = name
        .strip_prefix("foldarcpreview-")
        .and_then(|s| s.strip_suffix(".dll"))
    else {
        return false;
    };
    n.split('.').count() == 4 && n.split('.').all(|s| s.parse::<u16>().is_ok())
}

fn association() -> Item {
    Item::new(ASSOCIATION, "", CLASS_ID)
}

fn backup() -> Item {
    Item::new(
        format!(r"Software\Classes\CLSID\{CLASS_ID}"),
        "PreviousFoldArcHandler",
        LEGACY_GO,
    )
}

fn equal(value: &Option<String>, expected: &str) -> bool {
    value
        .as_deref()
        .is_some_and(|v| v.eq_ignore_ascii_case(expected))
}

pub(super) fn legacy_active() -> bool {
    association().read().is_ok_and(|v| equal(&v, LEGACY_GO))
}

fn inspect(
    dir: &Path,
    read: impl Fn(&Item) -> Result<Option<String>>,
) -> Result<Vec<(Item, Option<String>)>> {
    let mut state = Vec::new();
    for (i, item) in entries(dir)?.into_iter().enumerate() {
        let current = read(&item)?;
        if let Some(val) = &current
            && !val.eq_ignore_ascii_case(&item.value)
            && !(i == 0 && owned(dir, val))
            && item.key != ASSOCIATION
        {
            return Err("预览组件属于其他副本".into());
        }
        state.push((item, current));
    }
    Ok(state)
}

pub(super) fn status(dir: &Path) -> &'static str {
    let Ok(state) = inspect(dir, Item::read) else {
        return "注册冲突或不可读";
    };
    let handler = &state.last().unwrap().1;
    if equal(handler, LEGACY_GO) && state[0].1.is_none() {
        return "Go 旧版已启用";
    }
    if handler.is_some() && !equal(handler, CLASS_ID) && state[0].1.is_none() {
        return "其他程序已启用";
    }
    if state.iter().all(|(_, v)| v.is_none()) {
        return "未启用";
    }
    if !equal(handler, CLASS_ID) || state.iter().any(|(_, v)| v.is_none()) || !dll(dir).is_file() {
        return "待修复";
    }
    if equal(&state[0].1, &state[0].0.value) {
        "已注册"
    } else {
        "待更新"
    }
}

#[derive(Debug)]
pub(super) struct Change {
    pub(super) item: Item,
    pub(super) before: Option<String>,
    pub(super) after: Option<String>,
}

fn plan(
    dir: &Path,
    on: bool,
    switch: bool,
    read: impl Fn(&Item) -> Result<Option<String>>,
) -> Result<Vec<Change>> {
    let mut state = inspect(dir, &read)?;
    let (slot, current) = state.pop().unwrap();
    let marker = backup();
    let previous = read(&marker)?;
    if previous.is_some() && !equal(&previous, LEGACY_GO) {
        return Err("注册已更改，请刷新后重试".into());
    }
    let mut actions = Vec::new();
    if on {
        if current.is_some()
            && !equal(&current, CLASS_ID)
            && !(switch && equal(&current, LEGACY_GO))
        {
            return Err("已有其他 ZIP 预览组件，保留原配置".into());
        }
        if equal(&current, LEGACY_GO) || previous.is_some() {
            state.push((marker, previous));
        }
        state.push((slot, current));
    } else {
        if state[0].1.is_none() {
            if state.iter().all(|(_, v)| v.is_none())
                && !equal(&current, CLASS_ID)
                && previous.is_none()
            {
                return Ok(actions);
            }
            return Err("未能确认 ZIP 预览组件的位置".into());
        }
        // Another program may have taken over the slot since installation.
        if equal(&current, CLASS_ID) {
            let target = previous.filter(|_| {
                let server = Item::new(
                    format!(r"Software\Classes\CLSID\{LEGACY_GO}\InprocServer32"),
                    "",
                    "",
                );
                read(&server)
                    .ok()
                    .flatten()
                    .is_some_and(|p| Path::new(&p).is_file())
            });
            actions.push(Change {
                item: slot,
                before: current,
                after: target,
            });
        }
        state.push((marker.clone(), read(&marker)?));
        state.reverse();
    }
    for (item, before) in state {
        let after = on.then(|| item.value.clone());
        if before != after {
            actions.push(Change {
                item,
                before,
                after,
            });
        }
    }
    Ok(actions)
}

fn write_if_unchanged(item: &Item, was: &Option<String>, now: &Option<String>) -> Result<()> {
    if &item.read()? != was {
        return Err("注册已更改，请刷新后重试".into());
    }
    if let Some(value) = now {
        Item::new(&item.key, &item.name, value).write(true)
    } else {
        item.write(false)
    }
}

fn remove_empty_class(class_id: &str) {
    for suffix in [r"\InprocServer32", ""] {
        let path = wide(&format!(r"Software\Classes\CLSID\{class_id}{suffix}"));
        unsafe {
            let mut key = null_mut();
            if RegOpenKeyExW(HKEY_CURRENT_USER, path.as_ptr(), 0, KEY_READ, &mut key) != 0 {
                continue;
            }
            let (mut keys, mut values) = (0, 0);
            let result = RegQueryInfoKeyW(
                key,
                null_mut(),
                null_mut(),
                null(),
                &mut keys,
                null_mut(),
                null_mut(),
                &mut values,
                null_mut(),
                null_mut(),
                null_mut(),
                null_mut(),
            );
            RegCloseKey(key);
            if result == 0 && keys == 0 && values == 0 {
                RegDeleteKeyW(HKEY_CURRENT_USER, path.as_ptr());
            }
        }
    }
}
pub(super) fn deploy(dir: &Path, on: bool, switch: bool, cancel: &Cancel) -> Result<()> {
    if on && !dll(dir).is_file() {
        return Err("缺少 ZIP 预览组件，请重新解压完整安装包".into());
    }
    let changes = plan(dir, on, switch, Item::read)?;
    apply(&changes, on, cancel, CLASS_ID)
}
pub(super) fn apply(changes: &[Change], on: bool, cancel: &Cancel, class_id: &str) -> Result<()> {
    for (i, entry) in changes.iter().enumerate() {
        cancel.report(i, changes.len());
        if let Err(err) = cancel
            .check()
            .and_then(|_| write_if_unchanged(&entry.item, &entry.before, &entry.after))
        {
            for prior in changes[..i].iter().rev() {
                let _ = write_if_unchanged(&prior.item, &prior.after, &prior.before);
            }
            if on {
                remove_empty_class(class_id);
            }
            return Err(err);
        }
    }
    if !on && !changes.is_empty() {
        remove_empty_class(class_id);
    }
    cancel.report(changes.len(), changes.len());
    unsafe {
        SHChangeNotify(SHCNE_ASSOCCHANGED as i32, SHCNF_IDLIST, null(), null());
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn preserve_existing_providers_and_allow_own_upgrades() -> Result<()> {
        let dir = Path::new(r"E:\FoldArc Rust");
        let list = inspect(dir, |_| Ok(None))?;
        assert_eq!(list.last().unwrap().0.key, ASSOCIATION);
        assert_eq!(list.len(), 6);
        assert!(
            plan(dir, true, true, |item| Ok(
                (item.key == ASSOCIATION).then(|| "other".into())
            ))
            .is_err()
        );
        let stable = |i: &Item| Ok((i.key == ASSOCIATION).then(|| LEGACY_GO.to_string()));
        assert!(plan(dir, true, false, stable).is_err());
        let takeover = plan(dir, true, true, stable)?;
        assert_eq!(takeover.last().unwrap().item.key, ASSOCIATION);
        assert_eq!(
            takeover[takeover.len() - 2].item.name,
            "PreviousFoldArcHandler"
        );
        let release = plan(dir, false, false, |i| {
            Ok(Some(if i.key.contains(LEGACY_GO) {
                std::env::current_exe()?.display().to_string()
            } else {
                i.value.clone()
            }))
        })?;
        assert_eq!(release[0].after.as_deref(), Some(LEGACY_GO));
        let other = plan(dir, false, false, |i| {
            Ok(Some(if i.key == ASSOCIATION {
                "other".to_owned()
            } else {
                i.value.clone()
            }))
        })?;
        assert!(!other.iter().any(|a| a.item.key == ASSOCIATION));
        assert!(owned(dir, r"e:\FoldArc Rust\FoldArcPreview-1.6.2.9.dll"));
        assert!(!owned(dir, r"E:\Other\FoldArcPreview-1.6.2.9.dll"));
        assert!(!owned(dir, r"E:\FoldArc Rust\FoldArcShell-1.6.2.dll"));
        assert!(inspect(dir, |i| Ok(Some(i.value.clone()))).is_ok());
        Ok(())
    }
}
