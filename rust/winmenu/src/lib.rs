#![cfg(windows)]
#![allow(non_snake_case)]

use std::{
    ffi::{OsString, c_void},
    os::windows::ffi::{OsStrExt, OsStringExt},
    path::{Path, PathBuf},
    ptr::null_mut,
    sync::atomic::{AtomicUsize, Ordering::SeqCst},
};
use windows::{
    Win32::{
        Foundation::*,
        Storage::EnhancedStorage::{PKEY_FileAttributes, PKEY_FileName, PKEY_ParsingPath},
        System::Com::*,
        System::SystemServices::{SFGAO_FOLDER, SFGAO_STREAM},
        UI::Shell::{PropertiesSystem::*, *},
    },
    core::*,
};
use windows_sys::Win32::{Globalization::GetUserDefaultUILanguage, System::LibraryLoader::*};

mod classic;
const CLASSIC: GUID = GUID::from_u128(0x75eb592b_194f_4deb_9de5_d780719177d1);
const CLASS: GUID = GUID::from_u128(0x72917442_e5d7_464b_ab4b_16f2ef7bd540);
static LIVE: AtomicUsize = AtomicUsize::new(0);
static LOCKS: AtomicUsize = AtomicUsize::new(0);

struct Lifetime;
impl Lifetime {
    fn new() -> Self {
        LIVE.fetch_add(1, SeqCst);
        Self
    }
}
impl Drop for Lifetime {
    fn drop(&mut self) {
        LIVE.fetch_sub(1, SeqCst);
    }
}

#[unsafe(no_mangle)]
pub extern "system" fn DllCanUnloadNow() -> HRESULT {
    if LIVE.load(SeqCst) == 0 && LOCKS.load(SeqCst) == 0 {
        S_OK
    } else {
        S_FALSE
    }
}

/// # Safety
/// COM supplies readable GUIDs and writable interface storage for this call.
#[unsafe(no_mangle)]
pub unsafe extern "system" fn DllGetClassObject(
    cls: *const GUID,
    iid: *const GUID,
    out: *mut *mut c_void,
) -> HRESULT {
    unsafe {
        if out.is_null() {
            return E_POINTER;
        }
        out.write(null_mut());
        if cls.is_null() || iid.is_null() {
            return E_POINTER;
        }
        if *cls != CLASS && *cls != CLASSIC {
            return CLASS_E_CLASSNOTAVAILABLE;
        }
        let factory: IClassFactory = Factory {
            classic: *cls == CLASSIC,
            _life: Lifetime::new(),
        }
        .into();
        factory.query(iid, out)
    }
}
#[implement(IClassFactory)]
struct Factory {
    classic: bool,
    _life: Lifetime,
}
impl IClassFactory_Impl for Factory_Impl {
    fn CreateInstance(
        &self,
        outer: Ref<IUnknown>,
        iid: *const GUID,
        out: *mut *mut c_void,
    ) -> Result<()> {
        if out.is_null() {
            return Err(E_POINTER.into());
        }
        unsafe { out.write(null_mut()) };
        if iid.is_null() {
            return Err(E_POINTER.into());
        }
        if outer.is_some() {
            return Err(CLASS_E_NOAGGREGATION.into());
        }
        if self.classic {
            return unsafe { classic::create().query(iid, out).ok() };
        }
        unsafe { command(0).query(iid, out).ok() }
    }
    fn LockServer(&self, lock: BOOL) -> Result<()> {
        if lock.as_bool() {
            LOCKS.fetch_add(1, SeqCst);
        } else {
            // Keep the lock count nonnegative, including concurrent releases.
            let mut current = LOCKS.load(SeqCst);
            loop {
                let next = current
                    .checked_sub(1)
                    .ok_or(Error::from_hresult(E_UNEXPECTED))?;
                match LOCKS.compare_exchange_weak(current, next, SeqCst, SeqCst) {
                    Ok(_) => break,
                    Err(actual) => current = actual,
                }
            }
        }
        Ok(())
    }
}

// Resolve relative to this DLL. Explorer and the COM surrogate have their own executables.
fn application() -> Result<PathBuf> {
    let mut module = null_mut();
    let mut buf = vec![0; 32768];
    unsafe {
        if GetModuleHandleExW(
            GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
            DllCanUnloadNow as *const () as *const u16,
            &mut module,
        ) == 0
        {
            return Err(Error::from_thread());
        }
        let n = GetModuleFileNameW(module, buf.as_mut_ptr(), buf.len() as u32) as usize;
        if n == 0 || n >= buf.len() {
            return Err(E_FAIL.into());
        }
        Ok(PathBuf::from(OsString::from_wide(&buf[..n])).with_file_name("FoldArc.exe"))
    }
}

fn selected(items: &IShellItemArray, index: u32) -> Result<PathBuf> {
    let path = unsafe {
        let raw = items.GetItemAt(index)?.GetDisplayName(SIGDN_FILESYSPATH)?;
        if raw.is_null() {
            return Err(E_INVALIDARG.into());
        }
        let value = OsString::from_wide(raw.as_wide());
        CoTaskMemFree(Some(raw.0.cast()));
        PathBuf::from(value)
    };
    validate(&path)?;
    Ok(path)
}

fn validate(path: &Path) -> Result<()> {
    let s = path.as_os_str().as_encoded_bytes();
    if !path.is_absolute()
        || s.contains(&b'"')
        || s.ends_with(b"\\")
        || s.ends_with(b"/")
        || path.file_name().is_none()
    {
        return Err(E_INVALIDARG.into());
    }
    Ok(())
}

const ITEMS: &[(&str, [&str; 3])] = &[
    (
        "",
        [
            "叠卷 · Rust 预览版",
            "FoldArc · Rust Preview",
            "FoldArc · Rust プレビュー",
        ],
    ),
    (
        "open",
        ["用叠卷打开", "Open with FoldArc", "FoldArc で開く"],
    ),
    ("smart", ["智能解压", "Smart extract", "スマート展開"]),
    (
        "quick",
        [
            "解压到同名文件夹",
            "Extract to named folder",
            "同名のフォルダーに展開",
        ],
    ),
    ("test", ["校验压缩包", "Test archive", "書庫をテスト"]),
    ("mount", ["挂载镜像", "Mount image", "イメージをマウント"]),
    ("zip", ["压缩为 ZIP", "Compress to ZIP", "ZIP に圧縮"]),
    ("7z", ["压缩为 7Z", "Compress to 7z", "7z に圧縮"]),
    (
        "separate",
        [
            "分别压缩为 ZIP",
            "Compress to separate ZIPs",
            "個別の ZIP に圧縮",
        ],
    ),
    (
        "create",
        [
            "更多压缩选项…",
            "More compression options…",
            "その他の圧縮オプション…",
        ],
    ),
];

fn supports(op: &str, path: &Path) -> bool {
    let name = path
        .file_name()
        .unwrap_or_default()
        .to_string_lossy()
        .to_ascii_lowercase();
    let Some((_, ext)) = name.rsplit_once('.') else {
        return false;
    };
    if op == "mount" {
        return ext == "iso" || name.ends_with(".iso.001");
    }
    "zip zipx 7z rar gz tgz tar xz txz zst tzst br tbr lzma tlz lz4 tlz4 bz2 bzip2 tbz tbz2 gzip zlib sz cpio ar deb cbz cbr cbt cb7 apk jar iso 001"
    .split_ascii_whitespace().any(|v|v==ext) || ext.strip_prefix('z').is_some_and(|v|(2..=5).contains(&v.len()) && v.bytes().all(|b|b.is_ascii_digit()))
}

fn visible(op: &str, items: &IShellItemArray, slow: bool) -> Result<bool> {
    let n = unsafe { items.GetCount()? };
    if n == 0 {
        return Ok(false);
    }
    match op {
        "open" | "smart" | "quick" | "test" | "mount" => {
            if n != 1 {
                return Ok(false);
            }
            if !slow {
                return Err(E_PENDING.into());
            }
            let path = selected(items, 0)?;
            if !supports(op, &path) {
                return Ok(false);
            }
            let attr =
                unsafe { items.GetAttributes(SIATTRIBFLAGS_AND, SFGAO_FOLDER | SFGAO_STREAM)? };
            Ok(!attr.contains(SFGAO_FOLDER) || attr.contains(SFGAO_STREAM))
        }
        "separate" => Ok(n > 1),
        _ => Ok(true),
    }
}
#[implement(IExplorerCommand)]
struct Menu {
    _life: Lifetime,
    id: usize,
}
fn command(id: usize) -> IExplorerCommand {
    Menu {
        _life: Lifetime::new(),
        id,
    }
    .into()
}

const E_PENDING: HRESULT = HRESULT(0x8000000A_u32 as _);

// GetTitle runs on Explorer’s UI thread. Only consult cached properties of the first item.
fn cached_stem(items: &IShellItemArray) -> Option<String> {
    unsafe {
        let n = items.GetCount().ok()?;
        let item: IShellItem2 = items.GetItemAt(0).ok()?.cast().ok()?;
        let props: IPropertyStore = item.GetPropertyStore(GPS_FASTPROPERTIESONLY).ok()?;
        let key = if n > 1 {
            PKEY_ParsingPath
        } else {
            PKEY_FileName
        };
        let value = props.GetValue(&key).ok()?;
        let name = BSTR::try_from(&value).ok()?.to_string();
        let path = Path::new(&name);
        let stem = if n > 1 {
            if !path.is_absolute() {
                return None;
            }
            path.parent()?
                .file_name()
                .map_or("FoldArc", |p| p.to_str().unwrap_or_default())
        } else if path.extension().is_some() {
            let attr = props.GetValue(&PKEY_FileAttributes).ok()?;
            if u32::try_from(&attr).ok()? & 0x10 == 0 {
                path.file_stem()?.to_str()?
            } else {
                &name
            }
        } else {
            &name
        };
        (!stem.is_empty() && stem.encode_utf16().count() < 48).then(|| stem.to_owned())
    }
}
impl IExplorerCommand_Impl for Menu_Impl {
    fn GetTitle(&self, items: Ref<IShellItemArray>) -> Result<PWSTR> {
        let lang = match unsafe { GetUserDefaultUILanguage() } & 0x3ff {
            4 => 0,
            17 => 2,
            _ => 1,
        };
        let (op, labels) = ITEMS[self.id];
        if matches!(op, "zip" | "7z")
            && let Some(stem) = items.as_ref().and_then(cached_stem)
        {
            let label = match lang {
                0 => format!("压缩为“{stem}.{op}”"),
                2 => format!("「{stem}.{op}」に圧縮"),
                _ => format!("Compress to “{stem}.{op}”"),
            };
            return unsafe { SHStrDupW(&HSTRING::from(label)) };
        }
        unsafe { SHStrDupW(&HSTRING::from(labels[lang])) }
    }
    fn GetIcon(&self, _: Ref<IShellItemArray>) -> Result<PWSTR> {
        let mut path = application()?.into_os_string();
        path.push(",0");
        unsafe { SHStrDupW(&HSTRING::from(path.as_os_str())) }
    }
    fn GetToolTip(&self, _: Ref<IShellItemArray>) -> Result<PWSTR> {
        Err(E_NOTIMPL.into())
    }
    fn GetCanonicalName(&self) -> Result<GUID> {
        let mut g = CLASS;
        g.data1 += self.id as u32;
        Ok(g)
    }
    fn GetState(&self, items: Ref<IShellItemArray>, slow: BOOL) -> Result<u32> {
        if let Some(a) = items.as_ref() {
            match visible(ITEMS[self.id].0, a, slow.as_bool()) {
                Ok(true) => return Ok(ECS_ENABLED.0 as u32),
                Err(e) if e.code() == E_PENDING => return Err(e),
                _ => {}
            }
        }
        Ok(ECS_HIDDEN.0 as u32)
    }
    fn Invoke(&self, items: Ref<IShellItemArray>, _: Ref<IBindCtx>) -> Result<()> {
        let a = items.ok()?;
        let op = ITEMS[self.id].0;
        if op.is_empty() || !visible(op, a, true)? {
            return Err(E_INVALIDARG.into());
        }
        let exe = application()?;
        let mut len = exe.as_os_str().encode_wide().count() + 11 + op.len();
        let mut cmd = std::process::Command::new(exe);
        cmd.args(["--shell", op]);
        for i in 0..unsafe { a.GetCount()? } {
            let path = selected(a, i)?;
            len += path.as_os_str().encode_wide().count() + 3;
            if len >= 32767 {
                return Err(HRESULT::from_win32(ERROR_FILENAME_EXCED_RANGE.0).into());
            }
            cmd.arg(path);
        }
        cmd.spawn().map_err(|e| {
            Error::from_hresult(HRESULT::from_win32(e.raw_os_error().unwrap_or(1) as u32))
        })?;
        Ok(())
    }
    fn GetFlags(&self) -> Result<u32> {
        Ok(match ITEMS[self.id].0 {
            "" => ECF_HASSUBCOMMANDS,
            "create" => ECF_SEPARATORBEFORE,
            _ => ECF_DEFAULT,
        }
        .0 as u32)
    }
    fn EnumSubCommands(&self) -> Result<IEnumExplorerCommand> {
        if self.id != 0 {
            return Err(E_NOTIMPL.into());
        }
        Ok(enumerator(1))
    }
}

#[implement(IEnumExplorerCommand)]
struct Children {
    _life: Lifetime,
    pos: AtomicUsize,
}
fn enumerator(start: usize) -> IEnumExplorerCommand {
    Children {
        _life: Lifetime::new(),
        pos: AtomicUsize::new(start),
    }
    .into()
}
impl IEnumExplorerCommand_Impl for Children_Impl {
    fn Next(&self, n: u32, out: *mut Option<IExplorerCommand>, fetched: *mut u32) -> HRESULT {
        if !fetched.is_null() {
            unsafe { fetched.write(0) }
        }
        if out.is_null() || (n != 1 && fetched.is_null()) {
            return E_POINTER;
        }
        let start = self.reserve(n);
        let count = (ITEMS.len() - start).min(n as usize);
        for i in 0..count {
            unsafe { out.add(i).write(Some(command(start + i))) }
        }
        if !fetched.is_null() {
            unsafe { fetched.write(count as u32) }
        }
        if count == n as usize { S_OK } else { S_FALSE }
    }
    fn Skip(&self, n: u32) -> Result<()> {
        if ITEMS.len() - self.reserve(n) < n as usize {
            return Err(Error::from_hresult(S_FALSE));
        }
        Ok(())
    }
    fn Reset(&self) -> Result<()> {
        self.pos.store(1, SeqCst);
        Ok(())
    }
    fn Clone(&self) -> Result<IEnumExplorerCommand> {
        Ok(enumerator(self.pos.load(SeqCst)))
    }
}
impl Children {
    fn reserve(&self, n: u32) -> usize {
        let mut start = self.pos.load(SeqCst);
        loop {
            let end = start.saturating_add(n as usize).min(ITEMS.len());
            match self.pos.compare_exchange_weak(start, end, SeqCst, SeqCst) {
                Ok(_) => return start,
                Err(actual) => start = actual,
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn file_filters() {
        for p in [
            r"C:\a.zip",
            r"C:\a.Z01",
            r"\\server\share\a.001",
            r"C:\a.tar.GZ",
        ] {
            assert!(validate(Path::new(p)).is_ok());
            assert!(supports("open", Path::new(p)));
        }
        for p in ["a.zip", r"C:\", r#"C:\a"b"#, r"C:\a\"] {
            assert!(validate(Path::new(p)).is_err());
        }
        assert!(supports("mount", Path::new("a.ISO")));
        assert!(supports("mount", Path::new("disc.IsO.001")));
        for name in ["a.001", "a.iso.002", "a.iso.zip.001", "a.iso001"] {
            assert!(!supports("mount", Path::new(name)));
        }
        assert!(!supports("open", Path::new("a.z1")));
    }

    #[test]
    fn exports_and_menu() -> Result<()> {
        unsafe {
            CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()?;
            assert_eq!(DllCanUnloadNow(), S_OK);
            let mut raw = null_mut();
            assert_eq!(
                DllGetClassObject(&GUID::zeroed(), &IClassFactory::IID, &mut raw),
                CLASS_E_CLASSNOTAVAILABLE
            );
            assert!(raw.is_null());
            DllGetClassObject(&CLASS, &IClassFactory::IID, &mut raw).ok()?;
            let factory = IClassFactory::from_raw(raw);
            assert_eq!(DllCanUnloadNow(), S_FALSE);
            assert_eq!(factory.LockServer(false).unwrap_err().code(), E_UNEXPECTED);
            factory.LockServer(true)?;
            factory.LockServer(false)?;
            let root: IExplorerCommand = factory.CreateInstance(None)?;
            drop(factory);
            assert_eq!(root.GetCanonicalName()?, CLASS);
            assert_eq!(root.GetFlags()?, ECF_HASSUBCOMMANDS.0 as u32);
            assert_eq!(root.GetState(None, false)?, ECS_HIDDEN.0 as u32);
            let list = root.EnumSubCommands()?;
            drop(root);
            assert_eq!(DllCanUnloadNow(), S_FALSE);
            let path = std::env::current_exe()
                .unwrap()
                .with_file_name(format!("foldarc-test-{}.zip", std::process::id()));
            // Use a temporary local file, never register or invoke a command.
            let file = std::fs::OpenOptions::new()
                .create_new(true)
                .write(true)
                .open(&path)
                .unwrap();
            drop(file);
            struct Scratch(PathBuf);
            impl Drop for Scratch {
                fn drop(&mut self) {
                    let _ = std::fs::remove_file(&self.0);
                }
            }
            let scratch = Scratch(path);
            check_archive(&list, &scratch.0)?;
            let split = scratch.0.with_extension("IsO.001");
            std::fs::File::create_new(&split).unwrap();
            let split = Scratch(split);
            let file: IShellItem =
                SHCreateItemFromParsingName(&HSTRING::from(split.0.as_os_str()), None)?;
            let files: IShellItemArray = SHCreateShellItemArrayFromShellItem(&file)?;
            {
                use windows::Win32::UI::WindowsAndMessaging::*;
                DllGetClassObject(&CLASSIC, &IClassFactory::IID, &mut raw).ok()?;
                let classic_factory = IClassFactory::from_raw(raw);
                let init: IShellExtInit = classic_factory.CreateInstance(None)?;
                let other: IShellItem =
                    SHCreateItemFromParsingName(&HSTRING::from(scratch.0.as_os_str()), None)?;
                let a = SHGetIDListFromObject(&file)?;
                let b = SHGetIDListFromObject(&other)?;
                let selected = SHCreateShellItemArrayFromIDLists(&[a, b]);
                CoTaskMemFree(Some(a.cast()));
                CoTaskMemFree(Some(b.cast()));
                let data: IDataObject = selected?.BindToHandler(None, &BHID_DataObject)?;
                init.Initialize(None, &data, Default::default())?;
                let menu: IContextMenu = init.cast()?;
                let popup = CreatePopupMenu()?;
                assert_eq!(
                    menu.QueryContextMenu(popup, 0, 100, 101, CMF_DEFAULTONLY),
                    S_OK
                );
                assert_eq!(
                    menu.QueryContextMenu(popup, 0, 100, 101, CMF_NORMAL),
                    HRESULT(2)
                );
                assert_eq!(GetMenuItemCount(Some(GetSubMenu(popup, 0))), 2);
                DestroyMenu(popup)?;
                let popup = CreatePopupMenu()?;
                assert_eq!(
                    menu.QueryContextMenu(popup, 0, 0, 100, CMF_NORMAL),
                    HRESULT(4)
                );
                DestroyMenu(popup)?;
            }
            let mount = command(ITEMS.iter().position(|v| v.0 == "mount").unwrap());
            assert_eq!(mount.GetState(&files, false).unwrap_err().code(), E_PENDING);
            assert_eq!(mount.GetState(&files, true)?, ECS_ENABLED.0 as u32);
            drop(mount);
            let mut child = [None];
            list.Reset()?;
            assert_eq!(list.Next(&mut child, None), S_OK);
            drop(list);
            assert_eq!(DllCanUnloadNow(), S_FALSE);
            drop(child);
            assert_eq!(DllCanUnloadNow(), S_OK);
            CoUninitialize();
            Ok(())
        }
    }

    fn check_archive(list: &IEnumExplorerCommand, path: &Path) -> Result<()> {
        unsafe {
            let file: IShellItem =
                SHCreateItemFromParsingName(&HSTRING::from(path.as_os_str()), None)?;
            let files: IShellItemArray = SHCreateShellItemArrayFromShellItem(&file)?;
            let mut first = null_mut();
            let mut second = null_mut();
            let exe = std::env::current_exe().unwrap();
            SHParseDisplayName(&HSTRING::from(path.as_os_str()), None, &mut first, 0, None)?;
            SHParseDisplayName(&HSTRING::from(exe.as_os_str()), None, &mut second, 0, None)?;
            let pair = SHCreateShellItemArrayFromIDLists(&[first, second]);
            CoTaskMemFree(Some(first.cast()));
            CoTaskMemFree(Some(second.cast()));
            let pair = pair?;
            assert_eq!(selected(&pair, 0)?, path);
            assert_eq!(selected(&pair, 1)?, exe);
            let mut count = 0;
            let mut entries = vec![None; ITEMS.len()];
            assert_eq!(list.Next(&mut entries, Some(&mut count)), S_FALSE);
            assert_eq!(count as usize, ITEMS.len() - 1);
            for (i, entry) in entries.into_iter().flatten().enumerate() {
                let op = ITEMS[i + 1].0;
                if matches!(op, "open" | "test" | "quick" | "smart" | "mount") {
                    assert_eq!(entry.GetState(&files, false).unwrap_err().code(), E_PENDING);
                    assert_eq!(entry.Invoke(&pair, None).unwrap_err().code(), E_INVALIDARG);
                }
                assert_eq!(
                    entry.GetState(&files, true)? == ECS_ENABLED.0 as u32,
                    !matches!(op, "mount" | "separate")
                );
                assert_eq!(
                    entry.GetState(&pair, false)? == ECS_ENABLED.0 as u32,
                    matches!(op, "zip" | "7z" | "separate" | "create")
                );
                if matches!(op, "zip" | "7z") {
                    let caption = entry.GetTitle(&pair)?;
                    let text = caption.to_string().unwrap();
                    CoTaskMemFree(Some(caption.0.cast()));
                    let parent = path
                        .parent()
                        .unwrap()
                        .file_name()
                        .unwrap()
                        .to_string_lossy();
                    assert!(text.contains(&format!("{parent}.{op}")), "{text}");
                }
                let title = entry.GetTitle(&files)?;
                let label = title.to_string().unwrap();
                CoTaskMemFree(Some(title.0.cast()));
                assert!(!label.is_empty());
                if matches!(op, "zip" | "7z") {
                    assert!(
                        label.contains(&format!("foldarc-test-{}.{op}", std::process::id())),
                        "{label}"
                    );
                }
                let icon = entry.GetIcon(None)?;
                assert!(icon.to_string().unwrap().ends_with("FoldArc.exe,0"));
                CoTaskMemFree(Some(icon.0.cast()));
            }
            let mut end = [None];
            assert_eq!(list.Next(&mut end, None), S_FALSE);
            assert!(end[0].is_none());
            list.Reset()?;
            let vt = Interface::vtable(list);
            assert_eq!((vt.Skip)(list.as_raw(), u32::MAX), S_FALSE);
            assert_eq!(list.Next(&mut end, None), S_FALSE);
            list.Reset()?;
            list.Skip(1)?;
            let other = list.Clone()?;
            let mut entry = [None];
            assert_eq!(other.Next(&mut entry, None), S_OK);
            assert_eq!(
                entry[0].as_ref().unwrap().GetCanonicalName()?.data1,
                CLASS.data1 + 2
            );
            Ok(())
        }
    }
}

#[cfg(test)]
mod registered;
