//! Register only the ZIP preview slot. Never replace a third-party provider,
//! even if the component files were copied over an older preview.
use super::*;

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
        {
            return Err("已有其他 ZIP 预览组件，保留原配置".into());
        }
        state.push((item, current));
    }
    Ok(state)
}
pub(super) fn status(dir: &Path) -> &'static str {
    match inspect(dir, Item::read) {
        Err(_) => "注册冲突或不可读",
        Ok(s) if s.iter().all(|(_, v)| v.is_none()) => "未启用",
        Ok(s) if s.iter().any(|(_, v)| v.is_none()) || !dll(dir).is_file() => "待修复",
        Ok(s)
            if s[0]
                .1
                .as_ref()
                .is_some_and(|v| v.eq_ignore_ascii_case(&s[0].0.value)) =>
        {
            "已注册"
        }
        _ => "待更新",
    }
}
pub(super) fn deploy(dir: &Path, on: bool, cancel: &Cancel) -> Result<()> {
    if on && !dll(dir).is_file() {
        return Err("缺少 ZIP 预览组件，请重新解压完整安装包".into());
    }
    let mut plan = inspect(dir, Item::read)?;
    if !on {
        if plan[0].1.is_none() {
            return Err("未能确认 ZIP 预览组件的位置".into());
        }
        plan.reverse();
    }
    plan.retain(|(item, old)| {
        if on {
            old.as_deref() != Some(&item.value)
        } else {
            old.is_some()
        }
    });
    for (i, (item, old)) in plan.iter().enumerate() {
        cancel.report(i, plan.len());
        let result = cancel.check().and_then(|_| {
            if item.read()? != *old {
                return Err("预览注册已更改，请刷新后重试".into());
            }
            item.write(on)
        });
        if let Err(err) = result {
            for (previous, value) in plan[..i].iter().rev() {
                if let Ok(actual) = previous.read()
                    && actual.as_ref() == on.then_some(&previous.value)
                {
                    if let Some(value) = value {
                        let _ = Item::new(&previous.key, &previous.name, value).write(true);
                    } else {
                        let _ = previous.write(false);
                    }
                }
            }
            return Err(err);
        }
    }
    cancel.report(plan.len(), plan.len());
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
            inspect(dir, |item| Ok(
                (item.key == ASSOCIATION).then(|| "other".into())
            ))
            .is_err()
        );
        assert!(owned(dir, r"e:\FoldArc Rust\FoldArcPreview-1.6.2.9.dll"));
        assert!(!owned(dir, r"E:\Other\FoldArcPreview-1.6.2.9.dll"));
        assert!(!owned(dir, r"E:\FoldArc Rust\FoldArcShell-1.6.2.dll"));
        assert!(inspect(dir, |i| Ok(Some(i.value.clone()))).is_ok());
        Ok(())
    }
}
