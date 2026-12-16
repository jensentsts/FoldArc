//! Opt-in registration for the current user. The portable Rust preview has
//! its own ProgID and command verbs, independent of the installed stable app.
use super::*;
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
        for kind in ["*", "Directory"] {
            let key = format!(r"Software\Classes\{kind}\shell\FoldArc.Rust.Pack");
            out.push(Item::new(
                format!(r"{key}\command"),
                "",
                &format!("\"{path}\" --pack \"%1\""),
            ));
            out.push(Item::new(&key, "Icon", &icon));
            out.push(Item::new(&key, "MultiSelectModel", "Single"));
            out.push(Item::new(&key, "", "用叠卷压缩…"));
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
                return Err("另一份叠卷预览版已注册，请先从原位置移除".into());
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

fn update(classic: bool, on: bool) -> Result<()> {
    let list = items(&std::env::current_exe()?, classic)?;
    let plan = changes(&list, on, Item::read)?;
    for (i, item) in plan.iter().enumerate() {
        if let Err(e) = item.write(on) {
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
    unsafe {
        SHChangeNotify(SHCNE_ASSOCCHANGED as i32, SHCNF_IDLIST, null(), null());
    }
    Ok(())
}
impl Window {
    pub(super) fn explorer_status(&self) -> Result<()> {
        if self.section != 1 {
            return Ok(());
        }
        let exe = std::env::current_exe()?;
        for (key, classic) in [(c"openWith", false), (c"classicVerb", true)] {
            let list = items(&exe, classic)?;
            let enabled = changes(&list, true, Item::read).is_ok_and(|d| d.is_empty());
            self.ui.set(key, &enabled)?;
        }
        Ok(())
    }
    pub(super) fn explorer_option(&mut self, action: &str) -> Result<()> {
        if self.section != 1 || !self.settings {
            return Ok(());
        }
        let (classic, on) = match action {
            "defaults" => (false, true),
            "forget" => (false, false),
            "menuOn" => (true, true),
            "menuOff" => (true, false),
            _ => return Ok(()),
        };
        update(classic, on)?;
        self.explorer_status()?;
        if action == "defaults" {
            shell::open_external(self.ui.hwnd, Path::new("ms-settings:defaultapps"))?;
        }
        Ok(())
    }
}
#[cfg(test)]
mod tests {
    use super::*;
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
                    assert_eq!(item.value.contains("--pack"), classic);
                }
            }
        }
        Ok(())
    }
}
