//! Opt-in registration for the current user. The Rust edition has
//! its own ProgID and command verbs, independent of the installed stable app.
mod classic;
mod modern;
mod preview;
use super::*;
fn version() -> String {
    format!("{}.0", foldarc::VERSION)
}
use std::{path::Path, ptr::null};
use windows_sys::Win32::{
    System::Registry::*,
    UI::Shell::{SHCNE_ASSOCCHANGED, SHCNF_IDLIST, SHChangeNotify},
};

const CLASS: &str = r"Software\Classes\FoldArc.Rust.Archive";
const CAPS: &str = r"Software\FoldArc-Rust\Capabilities";
const ID: &str = "FoldArc.Rust.Archive";
const EXTENSIONS: &str =
    "zip 7z rar tar gz tgz bz2 tbz2 xz txz lzma zst tzst lz4 br zlib sz cpio cbz cbr cb7 cbt";

#[derive(Clone, Debug)]
struct Item {
    key: String,
    name: String,
    value: String,
}
impl Item {
    fn new(key: impl Into<String>, name: &str, value: &str) -> Self {
        Self {
            key: key.into(),
            name: name.into(),
            value: value.into(),
        }
    }
    fn read(&self) -> Result<Option<String>> {
        let mut size = 0;
        let key = wide(&self.key);
        let name = wide(&self.name);
        let read = |buf: *mut u16, n: &mut u32| unsafe {
            RegGetValueW(
                HKEY_CURRENT_USER,
                key.as_ptr(),
                name.as_ptr(),
                RRF_RT_REG_SZ,
                null_mut(),
                buf.cast(),
                n,
            )
        };
        match read(null_mut(), &mut size) {
            0 => {}
            2 | 3 => return Ok(None),
            code => return Err(std::io::Error::from_raw_os_error(code as i32).into()),
        }
        if size > 131072 {
            return Err("注册值过长".into());
        }
        let mut buf = vec![0u16; size as usize / 2 + 1];
        let code = read(buf.as_mut_ptr(), &mut size);
        if code != 0 {
            return Err(std::io::Error::from_raw_os_error(code as i32).into());
        }
        let length = buf.iter().position(|&i| i == 0).unwrap_or(buf.len());
        Ok(Some(String::from_utf16(&buf[..length])?))
    }
    fn write(&self, on: bool) -> Result<()> {
        let key = wide(&self.key);
        let name = wide(&self.name);
        let value = wide(&self.value);
        let code = unsafe {
            if on {
                let mut h = null_mut();
                let status = RegCreateKeyW(HKEY_CURRENT_USER, key.as_ptr(), &mut h);
                if status != 0 {
                    return Err(std::io::Error::from_raw_os_error(status as i32).into());
                }
                let status = RegSetValueExW(
                    h,
                    name.as_ptr(),
                    0,
                    REG_SZ,
                    value.as_ptr().cast(),
                    (value.len() * 2) as u32,
                );
                RegCloseKey(h);
                status
            } else {
                RegDeleteKeyValueW(HKEY_CURRENT_USER, key.as_ptr(), name.as_ptr())
            }
        };
        if code == 0 || (!on && matches!(code, 2 | 3)) {
            Ok(())
        } else {
            Err(std::io::Error::from_raw_os_error(code as i32).into())
        }
    }
}

fn items(exe: &Path, classic: bool) -> Result<Vec<Item>> {
    let path = exe.to_str().ok_or("无法读取程序路径")?;
    if !exe.is_absolute() || path.contains('"') {
        return Err("程序路径无效".into());
    }
    let mut out = Vec::new();
    let icon = format!("\"{path}\",0");
    if classic {
        let mut verb = |kind: &str, action: &str, args: &str, title: &str| {
            let key = format!(r"Software\Classes\{kind}\shell\FoldArc.Rust.{action}");
            out.push(Item::new(
                format!(r"{key}\command"),
                "",
                &format!("\"{path}\" {args}\"%1\""),
            ));
            out.push(Item::new(&key, "Icon", &icon));
            out.push(Item::new(&key, "MultiSelectModel", "Single"));
            out.push(Item::new(&key, "", title));
        };
        for kind in ["*", "Directory"] {
            verb(kind, "Pack", "--pack ", "用叠卷压缩…");
        }
        verb("Directory", "Browse", "", "在叠卷中浏览");
        for ext in EXTENSIONS.split_whitespace() {
            verb(
                &format!(r"SystemFileAssociations\.{ext}"),
                "Open",
                "",
                "用叠卷打开",
            );
        }
    } else {
        out.push(Item::new(
            format!(r"{CLASS}\shell\open\command"),
            "",
            &format!("\"{path}\" \"%1\""),
        ));
        out.push(Item::new(CLASS, "", "FoldArc Rust Archive"));
        out.push(Item::new(format!(r"{CLASS}\DefaultIcon"), "", &icon));
        out.push(Item::new(CAPS, "ApplicationName", "FoldArc Rust"));
        out.push(Item::new(
            CAPS,
            "ApplicationDescription",
            "叠卷 · ZIP, 7Z, RAR, TAR",
        ));
        out.push(Item::new(CAPS, "ApplicationIcon", &icon));
        for ext in EXTENSIONS.split_whitespace() {
            out.push(Item::new(
                format!(r"{CAPS}\FileAssociations"),
                &format!(".{ext}"),
                ID,
            ));
            out.push(Item::new(
                format!(r"Software\Classes\.{ext}\OpenWithProgids"),
                ID,
                "",
            ));
        }
        out.push(Item::new(
            r"Software\RegisteredApplications",
            "FoldArc Rust",
            CAPS,
        ));
    }
    Ok(out)
}

fn changes(
    items: &[Item],
    on: bool,
    read: impl Fn(&Item) -> Result<Option<String>>,
) -> Result<Vec<&Item>> {
    let mut pending = Vec::new();
    for item in items {
        match read(item)? {
            Some(s) if !s.eq_ignore_ascii_case(&item.value) => {
                return Err("另一份叠卷 Rust 版已注册，请先从原位置移除".into());
            }
            Some(_) if !on => pending.push(item),
            None if on => pending.push(item),
            _ => {}
        }
    }
    if !on {
        // Never detach the shared capabilities of a different portable copy.
        if pending.iter().any(|i| i.key.ends_with(r"\command")) {
            pending.reverse()
        } else {
            pending.clear();
        }
    }
    Ok(pending)
}

pub(super) fn update(op: &str, on: bool, cancel: &Cancel) -> Result<()> {
    let exe = std::env::current_exe()?;
    let dir = exe.parent().ok_or("无法读取程序路径")?;
    if on
        && !exe
            .file_name()
            .is_some_and(|n| n.eq_ignore_ascii_case("FoldArc.exe"))
    {
        return Err("请保留 FoldArc.exe 原文件名".into());
    }
    match op {
        "refreshModern" => {
            // An upgrade may refresh only an existing opt-in owned by this directory.
            // A removed menu, a portable copy or an unknown registration is left alone.
            if modern::status(dir) == "待更新" {
                return modern::deploy(dir, true, cancel);
            }
            return Ok(());
        }
        "updateModern" => return modern::deploy(dir, on, cancel),
        "updateZipPreview" | "switchZipPreview" => {
            return preview::deploy(dir, on, op == "switchZipPreview", cancel);
        }
        "updateMenu" => return classic::deploy(&exe, on, cancel),
        "updateAssociations" => {}
        _ => return Err("未知命令".into()),
    }
    let list = items(&exe, false)?;
    let plan = changes(&list, on, Item::read)?;
    for (i, item) in plan.iter().enumerate() {
        cancel.report(i, plan.len());
        if let Err(e) = cancel.check().and_then(|_| item.write(on)) {
            for prior in plan[..i].iter().rev() {
                if let Ok(current) = prior.read()
                    && (if on {
                        current.as_deref() == Some(&prior.value)
                    } else {
                        current.is_none()
                    })
                {
                    let _ = prior.write(!on);
                }
            }
            return Err(e);
        }
    }
    cancel.report(plan.len(), plan.len());
    unsafe {
        SHChangeNotify(SHCNE_ASSOCCHANGED as i32, SHCNF_IDLIST, null(), null());
    }
    Ok(())
}
pub(super) fn registration(flag: &str) -> Option<(&'static str, bool)> {
    Some(match flag {
        "--refresh-modern-menu" => ("refreshModern", true),
        "--register-modern-menu" => ("updateModern", true),
        "--unregister-modern-menu" => ("updateModern", false),
        "--register-zip-preview" => ("updateZipPreview", true),
        "--switch-foldarc-zip-preview" => ("switchZipPreview", true),
        "--unregister-zip-preview" => ("updateZipPreview", false),
        "--register-archives" => ("updateAssociations", true),
        "--unregister-archives" => ("updateAssociations", false),
        "--register-classic-menu" => ("updateMenu", true),
        "--unregister-classic-menu" => ("updateMenu", false),
        _ => return None,
    })
}
impl Window {
    pub(super) fn explorer_status(&self) -> Result<()> {
        if self.section != 1 {
            return Ok(());
        }
        let exe = std::env::current_exe()?;
        let associations = items(&exe, false)?;
        let open_with = changes(&associations, true, Item::read).is_ok_and(|d| d.is_empty());
        let (status, removable) = classic::status(&exe);
        let dir = exe.parent().ok_or("无法读取程序路径")?;
        self.extension_rows(modern::status(dir), preview::status(dir))?;
        self.explorer_rows(open_with, status, removable)
    }

    pub(super) fn extension_rows(&self, modern: &str, zip: &str) -> Result<()> {
        let ours = |v: &str| matches!(v, "已注册" | "待修复" | "待更新");
        self.ui.set(c"modernStatus", &self.tr(modern))?;
        self.ui
            .set(c"modernAvailable", &(modern != "此选项需要 Windows 11"))?;
        self.ui.set(c"removeModern", &ours(modern))?;
        self.ui.set(c"zipLegacy", &(zip == "Go 旧版已启用"))?;
        self.ui.set(c"zipStatus", &self.tr(zip))?;
        self.ui.set(c"removeZip", &ours(zip))
    }

    // Registration only adds FoldArc to Open With. The default app is
    // chosen by the user in Windows Settings, independently of these rows.
    pub(super) fn explorer_rows(
        &self,
        open_with: bool,
        status: &str,
        removable: bool,
    ) -> Result<()> {
        self.ui.set(c"openWith", &open_with)?;
        self.ui.set(c"classicStatus", &self.tr(status))?;
        self.ui.set(c"removeClassic", &removable)
    }

    pub(super) fn explorer_option(&mut self, action: &str) -> Result<()> {
        if self.section != 1 || !self.settings {
            return Ok(());
        }
        let (op, on) = match action {
            "defaults" => ("updateAssociations", true),
            "forget" => ("updateAssociations", false),
            "menuOn" => ("updateMenu", true),
            "menuOff" => ("updateMenu", false),
            "modernOn" => ("updateModern", true),
            "modernOff" => ("updateModern", false),
            "zipOn" if preview::legacy_active() => {
                return self.ask(
                    "switchPreview",
                    ["改用 Rust 版预览 ZIP？", "", "移除后将恢复 Go 旧版预览。"],
                    ["切换", "", "", ""],
                    |w, choice| {
                        if choice == 1 {
                            w.explorer_option("switchZip")
                        } else {
                            Ok(())
                        }
                    },
                );
            }
            "switchZip" => ("switchZipPreview", true),
            "zipOn" => ("updateZipPreview", true),
            "zipOff" => ("updateZipPreview", false),
            _ => return Ok(()),
        };
        self.dispatch(Command {
            id: usize::from(on),
            ..Command::new(op)
        })?;
        self.show_progress(op)
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn upgrade_classic_menu_preserves_existing_pack_verbs() -> Result<()> {
        let list = items(Path::new(r"D:\便携 版\FoldArc.exe"), true)?;
        let old = |i: &Item| Ok(i.key.contains("FoldArc.Rust.Pack").then(|| i.value.clone()));
        let add = changes(&list, true, old)?;
        assert_eq!(add.len(), 4 * (1 + EXTENSIONS.split_whitespace().count()));
        assert!(add.iter().any(|i| {
            i.key
                .ends_with(r"Directory\shell\FoldArc.Rust.Browse\command")
        }));
        assert!(add.iter().any(|i| {
            i.key
                .ends_with(r"SystemFileAssociations\.zip\shell\FoldArc.Rust.Open\command")
        }));
        assert_eq!(changes(&list, false, old)?.len(), 8);
        Ok(())
    }
    #[test]
    fn association_plan_is_reversible_and_owner_scoped() -> Result<()> {
        for classic in [false, true] {
            let items = items(Path::new(r"C:\Some path\叠卷\FoldArc.exe"), classic)?;
            assert_eq!(changes(&items, true, |_| Ok(None))?.len(), items.len());
            assert!(changes(&items, false, |_| Ok(None))?.is_empty());
            assert!(changes(&items, true, |i| Ok(Some(i.value.clone())))?.is_empty());
            assert_eq!(
                changes(&items, false, |i| Ok(Some(i.value.clone())))?.len(),
                items.len()
            );
            assert!(
                changes(&items, false, |i| Ok(Some(
                    i.value.replace("Some path", "Other")
                )))
                .is_err()
            );
            for item in items {
                assert!(!item.key.contains("UserChoice") && !item.key.contains(".docx"));
                if item.key.ends_with(r"\command") {
                    assert!(
                        item.value
                            .starts_with("\"C:\\Some path\\叠卷\\FoldArc.exe\" ")
                    );
                    assert!(item.value.ends_with("\"%1\""));
                    assert_eq!(
                        item.value.contains("--pack"),
                        item.key.ends_with(r"FoldArc.Rust.Pack\command")
                    );
                }
            }
        }
        Ok(())
    }
}
