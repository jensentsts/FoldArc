//! Run native Shell transactions on the workspace STA. Only a Shell-returned
//! identity is eligible for undo. A recycle-only operation may never fall back.
use super::{Cancel, Command, Result, Session, api::wide};
use std::{
    ffi::OsString,
    os::windows::ffi::OsStringExt,
    path::{Path, PathBuf},
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, Ordering},
    },
};
use windows::{
    Win32::{
        Foundation::{E_ABORT, HWND},
        System::{
            Com::{CLSCTX_INPROC_SERVER, CoCreateInstance, CoTaskMemFree, IDataObject},
            Ole::{OleInitialize, OleUninitialize},
        },
        UI::{
            Shell::*,
            WindowsAndMessaging::{CreatePopupMenu, DestroyMenu},
        },
    },
    core::{HRESULT, PCSTR, PCWSTR, Ref, implement},
};
use windows_sys::Win32::System::{DataExchange::*, Memory::*};

pub struct Apartment;
impl Apartment {
    pub fn new() -> Result<Self> {
        unsafe {
            OleInitialize(None)?;
        }
        Ok(Self)
    }
}
impl Drop for Apartment {
    fn drop(&mut self) {
        unsafe { OleUninitialize() }
    }
}
fn item(path: &Path) -> Result<IShellItem> {
    let s = windows::core::HSTRING::from(path.as_os_str());
    Ok(unsafe { SHCreateItemFromParsingName(&s, None)? })
}
pub(super) fn name(item: &IShellItem, mode: SIGDN) -> Option<PathBuf> {
    unsafe {
        let mem = item.GetDisplayName(mode).ok()?;
        if mem.is_null() {
            return None;
        }
        let name = OsString::from_wide(mem.as_wide());
        CoTaskMemFree(Some(mem.as_ptr().cast()));
        Some(PathBuf::from(name))
    }
}
struct Id(*mut Common::ITEMIDLIST);
impl Drop for Id {
    fn drop(&mut self) {
        unsafe { CoTaskMemFree(Some(self.0.cast())) }
    }
}
pub(super) fn array(items: &[IShellItem]) -> Result<IShellItemArray> {
    let ids = items
        .iter()
        .map(|it| unsafe { SHGetIDListFromObject(it).map(Id) })
        .collect::<windows::core::Result<Vec<_>>>()?;
    let ptrs = ids.iter().map(|id| id.0.cast_const()).collect::<Vec<_>>();
    Ok(unsafe { SHCreateShellItemArrayFromIDLists(&ptrs)? })
}
pub(super) fn data(paths: &[PathBuf]) -> Result<IDataObject> {
    let items = paths.iter().map(|p| item(p)).collect::<Result<Vec<_>>>()?;
    Ok(unsafe { array(&items)?.BindToHandler(None, &BHID_DataObject)? })
}
pub fn bin_properties() -> Result<()> {
    unsafe {
        let bin: IShellItem =
            SHGetKnownFolderItem(&FOLDERID_RecycleBinFolder, KF_FLAG_DEFAULT, None)?;
        let data: IDataObject = array(&[bin])?.BindToHandler(None, &BHID_DataObject)?;
        SHMultiFileProperties(&data, 0)?;
    }
    Ok(())
}
pub fn properties(paths: &[PathBuf]) -> Result<()> {
    if paths.is_empty() {
        return Err("请选择要查看的文件".into());
    }
    unsafe {
        SHMultiFileProperties(&data(paths)?, 0)?;
    }
    Ok(())
}
pub(super) fn valid(path: &Path) -> bool {
    if !path.is_absolute() || path.parent().is_none() || path.file_name().is_none() {
        return false;
    }
    let text = path.to_string_lossy();
    !text.starts_with(r"\\?\")
        && !text.starts_with(r"\\.\")
        && !path.components().any(|c| {
            c.as_os_str().eq_ignore_ascii_case("$recycle.bin")
                || matches!(c, std::path::Component::ParentDir)
        })
}
#[derive(Default)]
struct Log {
    refused: AtomicBool,
    removed: Mutex<Vec<(PathBuf, PathBuf)>>,
}
#[implement(IFileOperationProgressSink)]
struct Sink {
    recycle_only: bool,
    cancel: Cancel,
    log: Arc<Log>,
}
impl Sink_Impl {
    fn allowed(&self) -> windows::core::Result<()> {
        self.cancel.check().map_err(|_| E_ABORT.into())
    }
}
#[allow(non_snake_case)]
impl IFileOperationProgressSink_Impl for Sink_Impl {
    fn StartOperations(&self) -> windows_core::Result<()> {
        Ok(())
    }
    fn FinishOperations(&self, _hrresult: HRESULT) -> windows_core::Result<()> {
        Ok(())
    }
    fn PreRenameItem(
        &self,
        _dwflags: u32,
        _psiitem: Ref<IShellItem>,
        _psznewname: &PCWSTR,
    ) -> windows_core::Result<()> {
        self.allowed()
    }
    fn PostRenameItem(
        &self,
        _dwflags: u32,
        _psiitem: Ref<IShellItem>,
        _psznewname: &PCWSTR,
        _hrrename: HRESULT,
        _psinewlycreated: Ref<IShellItem>,
    ) -> windows_core::Result<()> {
        Ok(())
    }
    fn PreMoveItem(
        &self,
        _dwflags: u32,
        _psiitem: Ref<IShellItem>,
        _psidestinationfolder: Ref<IShellItem>,
        _psznewname: &PCWSTR,
    ) -> windows_core::Result<()> {
        self.allowed()
    }
    fn PostMoveItem(
        &self,
        _dwflags: u32,
        _psiitem: Ref<IShellItem>,
        _psidestinationfolder: Ref<IShellItem>,
        _psznewname: &PCWSTR,
        _hrmove: HRESULT,
        _psinewlycreated: Ref<IShellItem>,
    ) -> windows_core::Result<()> {
        Ok(())
    }
    fn PreCopyItem(
        &self,
        _dwflags: u32,
        _psiitem: Ref<IShellItem>,
        _psidestinationfolder: Ref<IShellItem>,
        _psznewname: &PCWSTR,
    ) -> windows_core::Result<()> {
        self.allowed()
    }
    fn PostCopyItem(
        &self,
        _dwflags: u32,
        _psiitem: Ref<IShellItem>,
        _psidestinationfolder: Ref<IShellItem>,
        _psznewname: &PCWSTR,
        _hrcopy: HRESULT,
        _psinewlycreated: Ref<IShellItem>,
    ) -> windows_core::Result<()> {
        Ok(())
    }
    fn PreDeleteItem(&self, dwflags: u32, _psiitem: Ref<IShellItem>) -> windows_core::Result<()> {
        if self.recycle_only && dwflags & TSF_DELETE_RECYCLE_IF_POSSIBLE.0 as u32 == 0 {
            self.log.refused.store(true, Ordering::Release);
            return Err(E_ABORT.into());
        }
        self.allowed()
    }
    fn PostDeleteItem(
        &self,
        _dwflags: u32,
        psiitem: Ref<IShellItem>,
        hrdelete: HRESULT,
        psinewlycreated: Ref<IShellItem>,
    ) -> windows_core::Result<()> {
        if hrdelete.is_ok()
            && let (Some(src), Some(dst)) = (psiitem.as_ref(), psinewlycreated.as_ref())
            && let (Some(src), Some(dst)) =
                (name(src, SIGDN_FILESYSPATH), name(dst, SIGDN_FILESYSPATH))
            && valid(&src)
            && dst.is_absolute()
        {
            self.log
                .removed
                .lock()
                .unwrap_or_else(|e| e.into_inner())
                .push((src, dst));
        }
        Ok(())
    }
    fn PreNewItem(
        &self,
        _dwflags: u32,
        _psidestinationfolder: Ref<IShellItem>,
        _psznewname: &PCWSTR,
    ) -> windows_core::Result<()> {
        self.allowed()
    }
    fn PostNewItem(
        &self,
        _dwflags: u32,
        _psidestinationfolder: Ref<IShellItem>,
        _psznewname: &PCWSTR,
        _psztemplatename: &PCWSTR,
        _dwfileattributes: u32,
        _hrnew: HRESULT,
        _psinewitem: Ref<IShellItem>,
    ) -> windows_core::Result<()> {
        Ok(())
    }
    fn UpdateProgress(&self, total: u32, done: u32) -> windows_core::Result<()> {
        self.cancel.report(done as usize, total as usize);
        self.allowed()
    }
    fn ResetTimer(&self) -> windows_core::Result<()> {
        Ok(())
    }
    fn PauseTimer(&self) -> windows_core::Result<()> {
        Ok(())
    }
    fn ResumeTimer(&self) -> windows_core::Result<()> {
        Ok(())
    }
}
#[derive(Default)]
pub struct Files {
    receipts: Vec<(PathBuf, PathBuf)>,
}
impl Files {
    fn restore(&mut self, owner: HWND, cancel: &Cancel) -> Result<()> {
        if self.receipts.is_empty() {
            return Err("此窗口没有可撤销的回收操作".into());
        }
        let mut wanted = std::collections::HashSet::new();
        for (src, bin) in &self.receipts {
            if !valid(src) || src.try_exists()? {
                return Err("原位置已有同名项目，请在回收站中还原".into());
            }
            wanted.insert(bin.to_string_lossy().to_lowercase());
        }
        unsafe {
            let folder: IShellItem =
                SHGetKnownFolderItem(&FOLDERID_RecycleBinFolder, KF_FLAG_DEFAULT, None)?;
            let items: IEnumShellItems = folder.BindToHandler(None, &BHID_EnumItems)?;
            let mut matched = Vec::new();
            while !wanted.is_empty() {
                cancel.check()?;
                let mut entry = [None];
                items.Next(&mut entry, None)?;
                let it = entry[0].take().ok_or("项目已不在回收站中")?;
                if [SIGDN_DESKTOPABSOLUTEPARSING, SIGDN_FILESYSPATH]
                    .iter()
                    .filter_map(|&mode| name(&it, mode))
                    .any(|n| wanted.remove(&n.to_string_lossy().to_lowercase()))
                {
                    matched.push(it)
                }
            }
            let menu: IContextMenu = array(&matched)?.BindToHandler(None, &BHID_SFUIObject)?;
            let handle = CreatePopupMenu()?;
            let hr = menu.QueryContextMenu(handle, 0, 1, 0x7fff, CMF_NORMAL);
            let _ = DestroyMenu(handle);
            hr.ok()?;
            menu.InvokeCommand(&CMINVOKECOMMANDINFO {
                cbSize: std::mem::size_of::<CMINVOKECOMMANDINFO>() as u32,
                hwnd: owner,
                lpVerb: PCSTR(c"undelete".as_ptr().cast()),
                fMask: 0x100,
                nShow: 1,
                ..Default::default()
            })?;
        }
        self.receipts.clear();
        Ok(())
    }
    fn transfer(&mut self, owner: HWND, cmd: &Command, cancel: &Cancel) -> Result<()> {
        let deleting = cmd.op == "deleteLocal";
        if cmd.paths.is_empty() || cmd.paths.len() > 16384 || cmd.paths.iter().any(|p| !valid(p)) {
            return Err("所选项目不支持该操作".into());
        }
        let mode = cmd.id;
        let flags = match (deleting, mode) {
            (true, 0) => FOF_ALLOWUNDO | FOF_WANTNUKEWARNING,
            (true, 1) => FOFX_RECYCLEONDELETE | FOFX_ADDUNDORECORD | FOF_WANTNUKEWARNING,
            (true, 2) if cmd.confirmed => FOF_NOCONFIRMATION,
            (true, _) => return Err("未确认删除".into()),
            _ => FOF_ALLOWUNDO | FOF_RENAMEONCOLLISION | FOF_WANTNUKEWARNING,
        } | FOF_NO_CONNECTED_ELEMENTS;
        let log = Arc::new(Log::default());
        let sink: IFileOperationProgressSink = Sink {
            log: log.clone(),
            cancel: cancel.clone(),
            recycle_only: deleting && mode == 1,
        }
        .into();
        unsafe {
            let op: IFileOperation = CoCreateInstance(&FileOperation, None, CLSCTX_INPROC_SERVER)?;
            op.SetOwnerWindow(owner)?;
            op.SetOperationFlags(flags)?;
            let dest = if deleting {
                None
            } else {
                let dst = Path::new(&cmd.value);
                if !dst.is_absolute() || !dst.is_dir() {
                    return Err("请选择目标文件夹".into());
                }
                let real = dst.canonicalize()?;
                for source in &cmd.paths {
                    if source.is_dir() && real.starts_with(source.canonicalize()?) {
                        return Err("不能将目录放入它自身或子目录".into());
                    }
                }
                Some(item(dst)?)
            };
            for p in &cmd.paths {
                cancel.check()?;
                let it = item(p)?;
                if let Some(d) = &dest {
                    if cmd.op == "moveHere" {
                        op.MoveItem(&it, d, PCWSTR::null(), &sink)?;
                    } else {
                        op.CopyItem(&it, d, PCWSTR::null(), &sink)?;
                    }
                } else {
                    op.DeleteItem(&it, &sink)?;
                }
            }
            let result = op.PerformOperations();
            if deleting {
                self.receipts =
                    std::mem::take(&mut *log.removed.lock().unwrap_or_else(|e| e.into_inner()));
            }
            if log.refused.load(Ordering::Acquire) {
                return Err("无法移入回收站，已停止删除".into());
            }
            result?;
            if op.GetAnyOperationsAborted()?.as_bool() {
                return Err("已取消操作".into());
            }
        }
        Ok(())
    }
    pub fn run(
        &mut self,
        owner: usize,
        state: &mut Session,
        cmd: Command,
        cancel: &Cancel,
    ) -> Result<()> {
        let owner = HWND(owner as *mut _);
        match cmd.op.as_str() {
            "deleteLocal" | "copyHere" | "moveHere" | "undoDelete" => {
                let message = match cmd.op.as_str() {
                    "undoDelete" => {
                        self.restore(owner, cancel)?;
                        "已还原到原位置"
                    }
                    "deleteLocal" => {
                        if state.local_dir().is_none() || cmd.paths != state.selected_paths()? {
                            return Err("选择已变动，请重试".into());
                        }
                        self.transfer(owner, &cmd, cancel)?;
                        if self.receipts.is_empty() {
                            "已删除"
                        } else {
                            "已移入回收站  ·  Ctrl+Z 撤销删除"
                        }
                    }
                    _ => {
                        self.transfer(owner, &cmd, cancel)?;
                        if cmd.transfer_to_peer {
                            state.focus_transfer_peer()?;
                        }
                        if cmd.op == "moveHere" {
                            "已移动"
                        } else {
                            "已复制"
                        }
                    }
                };
                if matches!(cmd.op.as_str(), "moveHere" | "copyHere")
                    && state.local_dir() != Some(std::path::Path::new(&cmd.value))
                {
                    state.apply(
                        Command::open(vec![PathBuf::from(&cmd.value)]),
                        &Cancel::default(),
                    )?;
                } else if state.local_dir().is_some() {
                    state.apply(Command::new("refresh"), &Cancel::default())?;
                }
                state.status = message.into();
                Ok(())
            }
            _ => state.apply(cmd, cancel),
        }
    }
}

pub struct Clipboard;
impl Clipboard {
    pub fn open(owner: usize) -> Result<Self> {
        if unsafe { OpenClipboard(owner as _) } == 0 {
            return Err("剪切板正忙，请重试".into());
        }
        Ok(Self)
    }
    pub fn put(&self, format: u32, bytes: &[u8]) -> Result<()> {
        unsafe {
            let h = GlobalAlloc(GMEM_MOVEABLE, bytes.len());
            if h.is_null() {
                return Err("剪切板内存不足".into());
            }
            let buf = GlobalLock(h);
            if !buf.is_null() {
                std::ptr::copy_nonoverlapping(bytes.as_ptr(), buf.cast(), bytes.len());
                GlobalUnlock(h);
                if !SetClipboardData(format, h).is_null() {
                    return Ok(());
                }
            }
            windows_sys::Win32::Foundation::GlobalFree(h);
            Err("无法写入剪切板".into())
        }
    }
    pub fn bytes(&self, fmt: u32, max: usize) -> Option<Vec<u8>> {
        unsafe {
            let h = GetClipboardData(fmt);
            if h.is_null() {
                return None;
            }
            let size = GlobalSize(h);
            if size == 0 || size > max {
                return None;
            }
            let src = GlobalLock(h);
            if src.is_null() {
                return None;
            }
            let raw = std::slice::from_raw_parts(src.cast::<u8>(), size).to_vec();
            GlobalUnlock(h);
            Some(raw)
        }
    }
    pub fn clear(&self) -> Result<()> {
        if unsafe { EmptyClipboard() } == 0 {
            return Err("无法更新剪切板".into());
        }
        Ok(())
    }
}
impl Drop for Clipboard {
    fn drop(&mut self) {
        unsafe {
            CloseClipboard();
        }
    }
}
fn effect() -> u32 {
    unsafe { RegisterClipboardFormatW(wide("Preferred DropEffect").as_ptr()) }
}
pub fn copy(owner: usize, paths: &[PathBuf], cut: bool) -> Result<()> {
    use std::os::windows::ffi::OsStrExt;
    if paths.is_empty() {
        return Err("请先选择文件".into());
    }
    let mut bytes = vec![0u8; 20];
    bytes[0] = 20;
    bytes[16] = 1;
    for path in paths {
        if !valid(path) {
            return Err("不支持此文件位置".into());
        }
        for ch in path.as_os_str().encode_wide().chain([0]) {
            bytes.extend(ch.to_le_bytes());
        }
    }
    bytes.extend([0, 0]);
    let clipboard = Clipboard::open(owner)?;
    clipboard.clear()?;
    clipboard.put(15, &bytes)?;
    clipboard.put(effect(), &(if cut { 2u32 } else { 1u32 }).to_le_bytes())
}
pub(super) fn can_paste_files() -> bool {
    unsafe { IsClipboardFormatAvailable(15) != 0 }
}

pub fn paste(owner: usize) -> Result<(Vec<PathBuf>, bool)> {
    let clipboard = Clipboard::open(owner)?;
    let cut = clipboard
        .bytes(effect(), 64)
        .is_some_and(|b| b.first() == Some(&2));
    Ok((clipboard_paths()?, cut))
}
pub fn clipboard_paths() -> Result<Vec<PathBuf>> {
    use windows_sys::Win32::UI::Shell::DragQueryFileW;
    let mut paths = Vec::new();
    let mut remaining = 1 << 20;
    unsafe {
        let h = GetClipboardData(15);
        if h.is_null() {
            return Ok(paths);
        }
        let n = DragQueryFileW(h, u32::MAX, std::ptr::null_mut(), 0);
        if n > 16384 {
            return Err("请分批粘贴文件".into());
        }
        for i in 0..n {
            let len = DragQueryFileW(h, i, std::ptr::null_mut(), 0);
            if len == 0 || len > 32767 || len > remaining {
                return Err("剪切板路径无效".into());
            }
            remaining -= len;
            let mut path = vec![0; len as usize + 1];
            if DragQueryFileW(h, i, path.as_mut_ptr(), len + 1) != len {
                return Err("读取剪切板文件失败".into());
            }
            paths.push(PathBuf::from(OsString::from_wide(&path[..len as usize])));
        }
    }
    Ok(paths)
}

// A shell selection is always relative to a single parent. Never silently
// reduce a mixed selection to the first path.
fn selection_parent(paths: &[PathBuf]) -> Result<&Path> {
    let parent = paths
        .first()
        .and_then(|p| p.parent())
        .filter(|p| p.is_absolute())
        .ok_or("请选择本地文件或文件夹")?;
    if !paths.iter().all(|p| p.parent() == Some(parent)) {
        return Err("请在同一文件夹内选择项目".into());
    }
    Ok(parent)
}

pub(super) fn reveal(paths: &[PathBuf]) -> Result<()> {
    let parent = selection_parent(paths)?;
    unsafe {
        let folder = Id(SHGetIDListFromObject(&item(parent)?)?);
        let ids = paths
            .iter()
            .map(|p| Ok(Id(SHGetIDListFromObject(&item(p)?)?)))
            .collect::<Result<Vec<_>>>()?;
        let children = ids
            .iter()
            .map(|id| ILFindLastID(id.0).cast_const())
            .collect::<Vec<_>>();
        SHOpenFolderAndSelectItems(folder.0, Some(&children), 0)?;
    }
    Ok(())
}

pub(super) fn choose_app(owner: usize, path: &Path) -> Result<()> {
    if !path.is_absolute() || !path.is_file() {
        return Err("请选择本地文件".into());
    }
    let text = windows::core::HSTRING::from(path.as_os_str());
    let opts = OPENASINFO {
        pcszFile: PCWSTR(text.as_ptr()),
        oaifInFlags: OAIF_EXEC | OAIF_ALLOW_REGISTRATION,
        ..Default::default()
    };
    if let Err(e) = unsafe { SHOpenWithDialog(Some(HWND(owner as _)), &opts) }
        && e.code() != HRESULT::from_win32(1223)
    {
        return Err(e.into());
    }
    Ok(())
}

// Forward lazy submenus and owner-drawn items only during TrackPopupMenu.
// The subclass owns a COM reference until detached or the owner closes.
unsafe extern "system" fn menu_proc(
    hwnd: HWND,
    msg: u32,
    wp: windows::Win32::Foundation::WPARAM,
    lp: windows::Win32::Foundation::LPARAM,
    id: usize,
    data: usize,
) -> windows::Win32::Foundation::LRESULT {
    use windows::{
        Win32::{Foundation::LRESULT, UI::WindowsAndMessaging::*},
        core::Interface,
    };
    unsafe {
        if msg == WM_NCDESTROY {
            if RemoveWindowSubclass(hwnd, Some(menu_proc), id).as_bool() {
                drop(IContextMenu::from_raw(data as _));
            }
        } else if matches!(msg, WM_INITMENUPOPUP | WM_MENUCHAR)
            || (wp.0 == 0 && matches!(msg, WM_DRAWITEM | WM_MEASUREITEM))
        {
            let menu = std::mem::ManuallyDrop::new(IContextMenu::from_raw(data as _));
            if let Ok(m) = menu.cast::<IContextMenu3>() {
                let mut result = LRESULT(0);
                if m.HandleMenuMsg2(msg, wp, lp, Some(&mut result)).is_ok() {
                    return result;
                }
            } else if msg != WM_MENUCHAR
                && let Ok(m) = menu.cast::<IContextMenu2>()
                && m.HandleMenuMsg(msg, wp, lp).is_ok()
            {
                return LRESULT(1);
            }
        }
        DefSubclassProc(hwnd, msg, wp, lp)
    }
}

fn bind_menu(hwnd: HWND, paths: &[PathBuf], background: bool) -> Result<IContextMenu> {
    if paths.is_empty() || paths.iter().any(|p| !p.is_absolute()) {
        return Err("没有可用的本地项目".into());
    }
    if paths.len() > 1 {
        selection_parent(paths)?;
    }
    unsafe {
        let menu: IContextMenu = if background {
            let folder: IShellFolder = item(&paths[0])?.BindToHandler(None, &BHID_SFObject)?;
            folder.CreateViewObject(hwnd)?
        } else {
            let items = paths.iter().map(|p| item(p)).collect::<Result<Vec<_>>>()?;
            match array(&items)?.BindToHandler(None, &BHID_SFUIObject) {
                Ok(menu) => menu,
                Err(_) => {
                    // The shell item array handler may be unavailable in a
                    // service session. Bind children of the same parent directly.
                    let ids = items
                        .iter()
                        .map(|it| SHGetIDListFromObject(it).map(Id))
                        .collect::<windows::core::Result<Vec<_>>>()?;
                    let parent: IShellFolder = SHBindToParent(ids[0].0, None)?;
                    let children = ids
                        .iter()
                        .map(|id| ILFindLastID(id.0).cast_const())
                        .collect::<Vec<_>>();
                    parent.GetUIObjectOf(hwnd, &children, None)?
                }
            }
        };
        Ok(menu)
    }
}

pub(super) fn shell_menu(owner: usize, paths: &[PathBuf], background: bool) -> Result<()> {
    selection_menu(owner, paths, background, false)
}
pub(super) fn share(owner: usize, paths: &[PathBuf]) -> Result<()> {
    selection_menu(owner, paths, false, true)
}
fn selection_menu(owner: usize, paths: &[PathBuf], background: bool, share: bool) -> Result<()> {
    use windows::{
        Win32::{Foundation::POINT, UI::WindowsAndMessaging::*},
        core::Interface,
    };
    let hwnd = HWND(owner as _);
    let menu = bind_menu(hwnd, paths, background)?;
    unsafe {
        let mut pt = POINT::default();
        GetCursorPos(&mut pt)?;
        let popup = CreatePopupMenu()?;
        let populated = menu.QueryContextMenu(popup, 0, 1, 0x7fff, CMF_NORMAL);
        if populated.is_err() {
            let _ = DestroyMenu(popup);
            populated.ok()?;
        }
        // Query only canonical verbs offered by the selected Shell items.
        // On older systems the regular extension menu remains available.
        if share {
            for ordinal in 0..(populated.0 as u16) as usize {
                let mut name = [0_u8; 128];
                if menu
                    .GetCommandString(
                        ordinal,
                        GCS_VERBA,
                        None,
                        windows::core::PSTR(name.as_mut_ptr()),
                        name.len() as u32,
                    )
                    .is_ok()
                {
                    let verb = name.split(|&b| b == 0).next().unwrap_or_default();
                    if verb.eq_ignore_ascii_case(b"modernshare")
                        || verb.eq_ignore_ascii_case(b"Windows.ModernShare")
                    {
                        let result = menu.InvokeCommand(&CMINVOKECOMMANDINFO {
                            cbSize: std::mem::size_of::<CMINVOKECOMMANDINFO>() as u32,
                            hwnd,
                            lpVerb: PCSTR(ordinal as _),
                            nShow: 1,
                            ..Default::default()
                        });
                        let _ = DestroyMenu(popup);
                        result?;
                        return Ok(());
                    }
                }
            }
        }
        let data = menu.clone().into_raw() as usize;
        let hooked = SetWindowSubclass(hwnd, Some(menu_proc), data, data).as_bool();
        let cmd = TrackPopupMenu(
            popup,
            TPM_RETURNCMD | TPM_RIGHTBUTTON,
            pt.x,
            pt.y,
            None,
            hwnd,
            None,
        )
        .0;
        if !hooked || RemoveWindowSubclass(hwnd, Some(menu_proc), data).as_bool() {
            drop(IContextMenu::from_raw(data as _));
        }
        let _ = DestroyMenu(popup);
        if (1..=0x7fff).contains(&cmd) {
            menu.InvokeCommand(&CMINVOKECOMMANDINFO {
                cbSize: std::mem::size_of::<CMINVOKECOMMANDINFO>() as u32,
                hwnd,
                lpVerb: PCSTR((cmd - 1) as usize as _),
                nShow: 1,
                ..Default::default()
            })?;
        }
    }
    Ok(())
}

#[cfg(test)]
#[test]
fn explorer_requires_one_absolute_parent() {
    assert_eq!(
        selection_parent(&[r"C:\素材 1\a.zip".into(), r"C:\素材 1\目录".into()]).unwrap(),
        Path::new(r"C:\素材 1")
    );
    assert!(selection_parent(&[]).is_err());
    assert!(selection_parent(&["a".into()]).is_err());
    assert!(selection_parent(&[r"C:\one".into(), r"D:\two".into()]).is_err());
}

#[cfg(test)]
#[test]
fn explorer_binds_native_menus_without_invocation() -> Result<()> {
    let _sta = Apartment::new()?;
    let root = std::env::current_dir()?;
    let file = root.join("Cargo.toml");
    let dir = root.join("src");
    let drive = root.ancestors().last().unwrap().to_owned();
    for (paths, background) in [
        (vec![file.clone()], false),
        (vec![dir.clone()], false),
        (vec![file, dir], false),
        (vec![root], true),
        (vec![drive], false),
    ] {
        // A Windows service session has no Explorer desktop. Still exercise
        // every real IShellItem and COM array, including the drive and selection.
        let items = paths.iter().map(|p| item(p)).collect::<Result<Vec<_>>>()?;
        assert_eq!(unsafe { array(&items)?.GetCount()? } as usize, paths.len());
        let query = || -> Result<()> {
            let menu = bind_menu(HWND::default(), &paths, background)?;
            unsafe {
                let popup = CreatePopupMenu()?;
                let status = menu.QueryContextMenu(popup, 0, 1, 0x7fff, CMF_NORMAL);
                let count = windows::Win32::UI::WindowsAndMessaging::GetMenuItemCount(Some(popup));
                let _ = DestroyMenu(popup);
                status.ok()?;
                if count <= 0 {
                    return Err("Explorer menu is empty".into());
                }
            }
            Ok(())
        };
        if let Err(err) = query() {
            if super::ole::window_station_visible()
                && !unsafe { windows_sys::Win32::UI::WindowsAndMessaging::GetShellWindow() }
                    .is_null()
            {
                return Err(format!(
                    "native context menu {paths:?}, background={background}: {err}"
                )
                .into());
            }
            eprintln!("No Explorer desktop for {paths:?}, background={background}: {err}");
        }
    }
    Ok(())
}
