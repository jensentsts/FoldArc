//! Host file pickers are owner-modal. No shell command line is assembled.
use super::api::{read_wide, wide};
use foldarc_core::catalog::Result;
use std::ffi::OsString;
use std::mem::size_of;
use std::os::windows::ffi::{OsStrExt, OsStringExt};
use std::path::{Path, PathBuf};
use std::ptr::{null, null_mut};
use windows_sys::Win32::Foundation::HWND;
use windows_sys::Win32::Storage::FileSystem::GetLogicalDrives;
use windows_sys::Win32::System::Com::CoTaskMemFree;
use windows_sys::Win32::System::Registry::{HKEY_CURRENT_USER, RRF_RT_REG_DWORD, RegGetValueW};
use windows_sys::Win32::UI::Controls::Dialogs::*;
use windows_sys::Win32::UI::Shell::*;
use windows_sys::Win32::UI::WindowsAndMessaging::*;

pub fn system_dark() -> bool {
    let key = wide(r"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize");
    let value = wide("AppsUseLightTheme");
    let mut mode = 1u32;
    let mut len = 4;
    unsafe {
        RegGetValueW(
            HKEY_CURRENT_USER,
            key.as_ptr(),
            value.as_ptr(),
            RRF_RT_REG_DWORD,
            null_mut(),
            (&mut mode as *mut u32).cast(),
            &mut len,
        ) == 0
            && mode == 0
    }
}

pub fn menu(owner: HWND, items: &[&str]) -> usize {
    unsafe {
        let h = CreatePopupMenu();
        if h.is_null() {
            return 0;
        }
        for (i, label) in items.iter().enumerate() {
            AppendMenuW(
                h,
                if label.is_empty() {
                    MF_SEPARATOR
                } else {
                    MF_STRING
                },
                i + 1,
                wide(label).as_ptr(),
            );
        }
        let mut pt = windows_sys::Win32::Foundation::POINT::default();
        GetCursorPos(&mut pt);
        let result = TrackPopupMenu(
            h,
            TPM_RETURNCMD | TPM_RIGHTBUTTON,
            pt.x,
            pt.y,
            0,
            owner,
            null(),
        );
        DestroyMenu(h);
        result as usize
    }
}

pub fn locations() -> Vec<(String, PathBuf)> {
    let mut roots = Vec::new();
    for (label, id) in [
        ("主目录", FOLDERID_Profile),
        ("桌面", FOLDERID_Desktop),
        ("下载", FOLDERID_Downloads),
        ("文档", FOLDERID_Documents),
        ("图片", FOLDERID_Pictures),
        ("音乐", FOLDERID_Music),
        ("视频", FOLDERID_Videos),
    ] {
        let mut path = null_mut();
        unsafe {
            if SHGetKnownFolderPath(&id, KF_FLAG_DONT_VERIFY as u32, null_mut(), &mut path) >= 0
                && !path.is_null()
            {
                roots.push((
                    label.to_string(),
                    PathBuf::from(OsString::from_wide(read_wide(path))),
                ));
            }
            CoTaskMemFree(path.cast());
        }
    }
    let mask = unsafe { GetLogicalDrives() };
    for i in 0..26 {
        if mask & (1 << i) != 0 {
            let name = format!("{}:\\", (b'A' + i) as char);
            roots.push((name.clone(), PathBuf::from(name)));
        }
    }
    roots
}

pub fn message(owner: HWND, body: &str, flags: u32) -> i32 {
    unsafe {
        MessageBoxW(
            owner,
            wide(body).as_ptr(),
            wide("叠卷  ·  FoldArc").as_ptr(),
            flags,
        )
    }
}

pub(super) fn show_outputs(
    owner: HWND,
    cfg: &serde_json::Value,
    paths: &[PathBuf],
    folder: bool,
) -> Result<()> {
    if cfg["RevealInApp"] == true {
        let mut app = std::process::Command::new(std::env::current_exe()?);
        if !folder {
            app.arg("--select");
        }
        app.args(paths).spawn()?;
        Ok(())
    } else if folder {
        open_external(owner, &paths[0])
    } else {
        super::fileops::reveal(paths)
    }
}

pub fn open_external(owner: HWND, path: &Path) -> Result<()> {
    let arg: Vec<u16> = path.as_os_str().encode_wide().chain([0]).collect();
    let rc = unsafe {
        ShellExecuteW(
            owner,
            wide("open").as_ptr(),
            arg.as_ptr(),
            null(),
            null(),
            SW_SHOWNORMAL,
        )
    };
    if rc as isize <= 32 {
        return Err("系统未能打开此项目".into());
    }
    Ok(())
}

pub fn folder(owner: HWND, prompt: &str) -> Result<Option<PathBuf>> {
    let title = wide(prompt);
    let mut name = [0u16; 260];
    let params = BROWSEINFOW {
        hwndOwner: owner,
        pszDisplayName: name.as_mut_ptr(),
        lpszTitle: title.as_ptr(),
        ulFlags: BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE | BIF_EDITBOX,
        ..Default::default()
    };
    let item = unsafe { SHBrowseForFolderW(&params) };
    if item.is_null() {
        return Ok(None);
    }
    let mut buf = vec![0u16; 32768];
    let ok = unsafe { SHGetPathFromIDListEx(item, buf.as_mut_ptr(), buf.len() as u32, 0) };
    unsafe {
        CoTaskMemFree(item.cast());
    }
    if ok == 0 {
        return Err("请选择本地目录".into());
    }
    Ok(Some(PathBuf::from(OsString::from_wide(unsafe {
        read_wide(buf.as_ptr())
    }))))
}

use super::layout::EXT;
use foldarc_core::formats;
const ALL: &str = "所有文件\0*.*\0";
pub(super) fn archive_filter() -> String {
    let mut patterns = formats::EXTENSIONS
        .iter()
        .filter(|e| !e.contains('.'))
        .map(|e| format!("*.{e}"))
        .collect::<Vec<_>>();
    patterns.extend(["*.001".to_string(), "*.z01".to_string()]);
    let a = patterns.join(";");
    let photos = "*.png;*.jpg;*.jpeg;*.gif;*.bmp;*.webp;*.ico;*.tif;*.tiff;*.svg;*.qoi";
    format!("压缩包和图片\0{a};{photos}\0压缩包和文档包\0{a}\0图片\0{photos}\0{ALL}")
}
pub fn files(owner: HWND, save: Option<&str>, sources: bool) -> Result<Vec<PathBuf>> {
    file_dialog(owner, save, sources, None)
}

pub(super) fn viewer_program(owner: HWND) -> Result<Option<PathBuf>> {
    let mut selected = converter_file(owner, "外部看图 · 当前会话", &["*.exe"])?;
    let Some(path) = selected.pop() else {
        return Ok(None);
    };
    if !selected.is_empty()
        || !path.is_absolute()
        || path.to_string_lossy().starts_with(r"\\")
        || !path
            .extension()
            .is_some_and(|ext| ext.eq_ignore_ascii_case("exe"))
        || !path.is_file()
    {
        return Err("请选择对应的预览程序".into());
    }
    Ok(Some(path))
}

pub(super) fn converter_file(owner: HWND, title: &str, names: &[&str]) -> Result<Vec<PathBuf>> {
    file_dialog(owner, None, false, Some((title, names)))
}

fn file_dialog(
    owner: HWND,
    save: Option<&str>,
    sources: bool,
    converter: Option<(&str, &[&str])>,
) -> Result<Vec<PathBuf>> {
    let filter = if let Some((title, names)) = converter {
        wide(&format!("{title}\0{}\0", names.join(";")))
    } else if save.is_some() {
        wide(
            &EXT.iter()
                .map(|e| format!("{}\0*.{e}\0", e.to_uppercase()))
                .collect::<String>(),
        )
    } else if sources {
        wide(ALL)
    } else {
        wide(&archive_filter())
    };
    let title = wide(if let Some((title, _)) = converter {
        title
    } else if save.is_some() {
        "保存压缩包"
    } else if sources {
        "添加文件"
    } else {
        "打开文件"
    });
    let mut buf = vec![0u16; 65536];
    let mut index = 1;
    if let Some(name) = save {
        let name = Path::new(name)
            .file_name()
            .unwrap_or_default()
            .to_string_lossy();
        let stem = formats::stem(Path::new(name.as_ref()));
        index = formats::output(Path::new(name.as_ref()))
            .map(|i| super::layout::position(i) as u32 + 1)
            .unwrap_or(1);
        let init = wide(stem);
        if init.len() >= buf.len() {
            return Err("文件名过长".into());
        }
        buf[..init.len()].copy_from_slice(&init);
    }
    let mut dialog = OPENFILENAMEW {
        lStructSize: size_of::<OPENFILENAMEW>() as u32,
        hwndOwner: owner,
        lpstrFilter: filter.as_ptr(),
        lpstrFile: buf.as_mut_ptr(),
        nMaxFile: buf.len() as u32,
        nFilterIndex: index,
        lpstrTitle: title.as_ptr(),
        Flags: OFN_EXPLORER
            | OFN_NOCHANGEDIR
            | OFN_PATHMUSTEXIST
            | OFN_DONTADDTORECENT
            | if save.is_some() {
                0
            } else {
                OFN_FILEMUSTEXIST
                    | if converter.is_some() {
                        0
                    } else {
                        OFN_ALLOWMULTISELECT
                    }
            },
        ..Default::default()
    };
    let ok = unsafe {
        if save.is_some() {
            GetSaveFileNameW(&mut dialog)
        } else {
            GetOpenFileNameW(&mut dialog)
        }
    };
    if ok == 0 {
        let code = unsafe { CommDlgExtendedError() };
        if code == 0 {
            return Ok(Vec::new());
        }
        if code == FNERR_BUFFERTOOSMALL {
            return Err("选择的文件太多，请分批添加".into());
        }
        return Err(format!("系统文件对话框错误 {code}").into());
    }
    let mut parts = buf
        .split(|&c| c == 0)
        .take_while(|s| !s.is_empty())
        .map(OsString::from_wide);
    let mut first = PathBuf::from(parts.next().ok_or("未选择文件")?);
    if save.is_some() {
        let ext = EXT[(dialog.nFilterIndex.clamp(1, EXT.len() as u32) - 1) as usize];
        if formats::output(&first).is_none() {
            first.as_mut_os_string().push(format!(".{ext}"));
        }
        return Ok(vec![first]);
    }
    let mut paths = parts.map(|leaf| first.join(leaf)).collect::<Vec<_>>();
    if paths.is_empty() {
        paths.push(first);
    }
    Ok(paths)
}

pub fn copy_text(owner: HWND, s: &str) -> Result<()> {
    use windows_sys::Win32::Foundation::GlobalFree;
    use windows_sys::Win32::System::DataExchange::{
        CloseClipboard, EmptyClipboard, OpenClipboard, SetClipboardData,
    };
    use windows_sys::Win32::System::Memory::{
        GMEM_MOVEABLE, GlobalAlloc, GlobalLock, GlobalUnlock,
    };
    const CF_UNICODETEXT: u32 = 13;
    let data = wide(s);
    // SetClipboardData takes ownership only on success.
    unsafe {
        let mem = GlobalAlloc(GMEM_MOVEABLE, data.len() * 2);
        if mem.is_null() {
            return Err("无法分配剪贴板内存".into());
        }
        let dest = GlobalLock(mem);
        if dest.is_null() {
            GlobalFree(mem);
            return Err("无法写入剪贴板".into());
        }
        dest.cast::<u16>()
            .copy_from_nonoverlapping(data.as_ptr(), data.len());
        GlobalUnlock(mem);
        if OpenClipboard(owner) == 0 {
            GlobalFree(mem);
            return Err("剪贴板正被占用".into());
        }
        let ok = EmptyClipboard() != 0 && !SetClipboardData(CF_UNICODETEXT, mem).is_null();
        CloseClipboard();
        if !ok {
            GlobalFree(mem);
            return Err("无法写入剪贴板".into());
        }
    }
    Ok(())
}
