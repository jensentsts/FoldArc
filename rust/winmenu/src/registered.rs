//! After registering the test build, set FOLDARC_REGISTERED_EXE to the absolute
//! FoldArc.exe path. Run cargo test -p foldarc-winmenu --lib registered_surrogate
//! -- --ignored --nocapture. This launches the real ZIP command.
use super::*;
use std::{fs, process::Command};

struct Apartment;
impl Drop for Apartment {
    fn drop(&mut self) {
        unsafe { CoUninitialize() }
    }
}

struct Scratch(PathBuf);
impl Drop for Scratch {
    fn drop(&mut self) {
        if let Err(e) = fs::remove_dir_all(&self.0) {
            eprintln!("Cleanup {:?}: {e}", self.0);
        }
    }
}

fn selection(paths: &[&Path]) -> Result<IShellItemArray> {
    let mut ids = Vec::new();
    let result = (|| unsafe {
        for p in paths {
            let mut id = null_mut();
            SHParseDisplayName(&HSTRING::from(p.as_os_str()), None, &mut id, 0, None)?;
            ids.push(id.cast_const());
        }
        SHCreateShellItemArrayFromIDLists(&ids)
    })();
    for id in ids {
        unsafe { CoTaskMemFree(Some(id.cast())) }
    }
    result
}

fn take_string(s: PWSTR) -> String {
    assert!(!s.is_null());
    unsafe {
        let text = s.to_string();
        CoTaskMemFree(Some(s.0.cast()));
        text.unwrap()
    }
}

#[test]
#[ignore = "requires the registered sparse package and launches FoldArc.exe"]
fn registered_surrogate() -> Result<()> {
    let exe = PathBuf::from(
        std::env::var_os("FOLDARC_REGISTERED_EXE").expect("set FOLDARC_REGISTERED_EXE"),
    );
    assert!(exe.is_absolute() && exe.is_file() && exe.ends_with("FoldArc.exe"));
    let dir = std::env::current_exe()
        .unwrap()
        .parent()
        .unwrap()
        .join(format!("FoldArc QA {}", std::process::id()));
    fs::create_dir(&dir).unwrap();
    let scratch = Scratch(dir);
    let dir = &scratch.0;
    let first = dir.join("选中 A.txt");
    let second = dir.join("second & B.txt");
    let archive = dir.join("example.ZIP");
    let image = dir.join("example.ISO");
    let split_image = dir.join("example.IsO.001");
    let folder = dir.join("folder.zip");
    fs::write(&first, b"one").unwrap();
    fs::write(&second, b"two").unwrap();
    fs::write(&archive, [0u8; 0]).unwrap();
    fs::write(&image, [0u8; 0]).unwrap();
    fs::write(&split_image, [0u8; 0])?;
    fs::create_dir(&folder).unwrap();
    unsafe {
        CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()?;
        let _apt = Apartment;
        let ctx = if std::env::var_os("FOLDARC_CLASSIC_PROBE").is_some() {
            CLSCTX_INPROC_SERVER
        } else {
            CLSCTX_LOCAL_SERVER
        };
        let root: IExplorerCommand = CoCreateInstance(&CLASS, None, ctx)?;
        let pair = selection(&[&first, &second])?;
        let lang = match GetUserDefaultUILanguage() & 0x3ff {
            4 => 0,
            17 => 2,
            _ => 1,
        };
        let icon = format!("{},0", exe.display());
        let title = take_string(root.GetTitle(&pair)?);
        let actual = take_string(root.GetIcon(&pair)?);
        println!("{title} | {actual}");
        assert_eq!(actual, icon);
        assert_eq!(title, ITEMS[0].1[lang]);
        assert_eq!(root.GetCanonicalName()?, CLASS);
        assert_eq!(root.GetFlags()?, ECF_HASSUBCOMMANDS.0 as u32);
        assert_eq!(root.GetState(&pair, false)?, ECS_ENABLED.0 as u32);
        let list = root.EnumSubCommands()?;
        let mut entries = vec![None; ITEMS.len()];
        let mut count = 0;
        assert_eq!(list.Next(&mut entries, Some(&mut count)), S_FALSE);
        assert_eq!(count as usize, ITEMS.len() - 1);
        for (kind, items, allowed) in [
            ("text", selection(&[&first])?, "zip 7z create"),
            (
                "archive",
                selection(&[&archive])?,
                "open smart quick test zip 7z create",
            ),
            (
                "image",
                selection(&[&image])?,
                "open smart quick test mount zip 7z create",
            ),
            (
                "split image",
                selection(&[&split_image])?,
                "open smart quick test mount zip 7z create",
            ),
            ("directory", selection(&[&folder])?, "zip 7z create"),
            ("pair", pair.clone(), "zip 7z separate create"),
        ] {
            let mut labels = Vec::new();
            for (i, &(op, names)) in ITEMS.iter().enumerate().skip(1) {
                let cmd = entries[i - 1].as_ref().unwrap();
                let mut id = CLASS;
                id.data1 += i as u32;
                assert_eq!(cmd.GetCanonicalName()?, id);
                let flags = if op == "create" {
                    ECF_SEPARATORBEFORE
                } else {
                    ECF_DEFAULT
                };
                assert_eq!(cmd.GetFlags()?, flags.0 as u32);
                assert_eq!(take_string(cmd.GetIcon(&items)?), icon);
                let label = take_string(cmd.GetTitle(&items)?);
                if matches!(op, "zip" | "7z") {
                    if kind == "pair" || kind == "text" {
                        let stem = if kind == "pair" {
                            dir.file_name().unwrap().to_str().unwrap()
                        } else {
                            "选中 A"
                        };
                        let expected = match lang {
                            0 => format!("压缩为“{stem}.{op}”"),
                            2 => format!("「{stem}.{op}」に圧縮"),
                            _ => format!("Compress to “{stem}.{op}”"),
                        };
                        assert_eq!(label, expected);
                    }
                } else {
                    assert_eq!(label, names[lang]);
                }
                let show = allowed.split_whitespace().any(|v| v == op);
                let expected = if show { ECS_ENABLED } else { ECS_HIDDEN }.0 as u32;
                if kind != "pair" && i <= 5 {
                    assert_eq!(cmd.GetState(&items, false).unwrap_err().code(), E_PENDING);
                } else {
                    assert_eq!(cmd.GetState(&items, false)?, expected);
                }
                assert_eq!(cmd.GetState(&items, true)?, expected, "{kind}: {op}");
                if show {
                    labels.push(label);
                }
            }
            println!("{kind}: {}", labels.join(" | "));
        }
        let index = ITEMS.iter().position(|v| v.0 == "zip").unwrap();
        entries[index - 1].as_ref().unwrap().Invoke(&pair, None)?;
    }
    let status = Command::new("powershell.exe")
        .args([
            "-NoProfile",
            "-NonInteractive",
            "-Command",
            include_str!("verify.ps1"),
        ])
        .env("FOLDARC_SAMPLE", dir)
        .status()
        .unwrap();
    assert!(status.success());
    assert_eq!(fs::read(first).unwrap(), b"one");
    assert_eq!(fs::read(second).unwrap(), b"two");
    Ok(())
}
