use super::*;
use preview::Change;
const CLASS_ID: &str = "{75EB592B-194F-4DEB-9DE5-D780719177D1}";

fn dll(exe: &Path) -> PathBuf {
    exe.with_file_name(format!("FoldArcMenu-{}.dll", version()))
}

fn entries(exe: &Path) -> Result<Vec<Item>> {
    let server = format!(r"Software\Classes\CLSID\{CLASS_ID}\InprocServer32");
    let mut list = vec![
        Item::new(&server, "", dll(exe).to_str().ok_or("无法读取程序路径")?),
        Item::new(&server, "ThreadingModel", "Apartment"),
    ];
    for kind in ["*", "Directory"] {
        list.push(Item::new(
            format!(r"Software\Classes\{kind}\shellex\ContextMenuHandlers\FoldArc.Rust"),
            "",
            CLASS_ID,
        ));
    }
    Ok(list)
}

fn owned(exe: &Path, value: &str) -> bool {
    let path = Path::new(value);
    path.parent() == exe.parent()
        && path.file_name().and_then(|n| n.to_str()).is_some_and(|n| {
            let lower = n.to_ascii_lowercase();
            lower
                .strip_prefix("foldarcmenu-")
                .and_then(|n| n.strip_suffix(".dll"))
                .is_some_and(|v| {
                    v.split('.').count() == 4 && v.split('.').all(|n| n.parse::<u16>().is_ok())
                })
        })
}

fn plan(
    exe: &Path,
    on: bool,
    read: impl Fn(&Item) -> Result<Option<String>>,
) -> Result<Vec<Change>> {
    let mut result = Vec::new();
    for (i, item) in entries(exe)?.into_iter().enumerate() {
        let before = read(&item)?;
        if let Some(v) = &before
            && !v.eq_ignore_ascii_case(&item.value)
            && !(i == 0 && owned(exe, v))
        {
            return Err("另一份叠卷 Rust 版已注册，请先从原位置移除".into());
        }
        let after = on.then(|| item.value.clone());
        if before != after {
            result.push(Change {
                item,
                before,
                after,
            })
        }
    }
    if !on {
        result.reverse()
    }
    // Retire the previous static single-selection verbs only for this copy.
    let old = items(exe, true)?;
    for item in changes(&old, false, &read)? {
        let before = read(item)?;
        if !before
            .as_deref()
            .is_some_and(|s| s.eq_ignore_ascii_case(&item.value))
        {
            return Err("注册已更改，请刷新后重试".into());
        }
        result.push(Change {
            item: item.clone(),
            before,
            after: None,
        });
    }
    Ok(result)
}

pub(super) fn deploy(exe: &Path, on: bool, cancel: &Cancel) -> Result<()> {
    if on && !dll(exe).is_file() {
        return Err("缺少经典菜单组件，请重新解压完整安装包".into());
    }
    preview::apply(&plan(exe, on, Item::read)?, on, cancel, CLASS_ID)
}
pub(super) fn status(exe: &Path) -> (&'static str, bool) {
    match plan(exe, true, Item::read) {
        Ok(d) if d.is_empty() && dll(exe).is_file() => ("已注册", true),
        Ok(d) if d.len() == 4 && d.iter().all(|c| c.before.is_none()) => ("未启用", false),
        Ok(_) => ("待修复", true),
        Err(_) => ("注册冲突或不可读", false),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn classic_upgrade_and_removal() -> Result<()> {
        let exe = Path::new(r"D:\便携 版\FoldArc.exe");
        let existing = entries(exe)?;
        assert_eq!(plan(exe, true, |_| Ok(None))?.len(), 4);
        let old = |i: &Item| Ok(i.key.contains("FoldArc.Rust.Pack").then(|| i.value.clone()));
        let migration = plan(exe, true, old)?;
        assert_eq!(migration.len(), 12);
        assert!(migration[4..].iter().all(|c| c.after.is_none()));
        let read = |i: &Item| {
            Ok(existing
                .iter()
                .find(|e| e.key == i.key && e.name == i.name)
                .map(|e| e.value.clone()))
        };
        assert!(plan(exe, true, read)?.is_empty());
        assert_eq!(plan(exe, false, read)?.len(), 4);
        assert!(plan(Path::new(r"E:\FoldArc.exe"), false, read).is_err());
        Ok(())
    }
}
