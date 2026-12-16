//! One native drop target for Explorer and all FoldArc windows. The Shell
//! owns the drag image. Never call the application recursively from OLE.
use super::{Result, fileops};
use std::{
    cell::{Cell, RefCell},
    path::PathBuf,
};
use windows::{
    Win32::{
        Foundation::{E_INVALIDARG, HWND, POINT, POINTL},
        System::{
            Com::{CLSCTX_INPROC_SERVER, CoCreateInstance, IDataObject},
            Ole::*,
            SystemServices::MODIFIERKEYS_FLAGS,
        },
        UI::Shell::*,
    },
    core::{Ref, Result as WinResult, implement},
};
pub struct Packet {
    pub paths: Vec<PathBuf>,
    pub x: i32,
    pub y: i32,
    pub keys: u32,
}
thread_local! {static QUEUE:RefCell<Vec<Packet>>=const{RefCell::new(Vec::new())};}
pub fn drain() -> Vec<Packet> {
    QUEUE.with(|q| std::mem::take(&mut *q.borrow_mut()))
}
fn collect(obj: &IDataObject) -> WinResult<Vec<PathBuf>> {
    unsafe {
        let array: IShellItemArray = SHCreateShellItemArrayFromDataObject(obj)?;
        let count = array.GetCount()?;
        if count == 0 || count > 65536 {
            return Err(E_INVALIDARG.into());
        }
        (0..count)
            .map(|index| {
                let item = array.GetItemAt(index)?;
                fileops::name(&item, SIGDN_FILESYSPATH)
                    .filter(|p| p.is_absolute())
                    .ok_or_else(|| E_INVALIDARG.into())
            })
            .collect()
    }
}
#[implement(IDropTarget)]
struct Target {
    hwnd: HWND,
    helper: Option<IDropTargetHelper>,
    can_copy: Cell<bool>,
}
fn point(pt: &POINTL) -> POINT {
    POINT { x: pt.x, y: pt.y }
}
impl IDropTarget_Impl for Target_Impl {
    fn DragEnter(
        &self,
        data: Ref<IDataObject>,
        keys: MODIFIERKEYS_FLAGS,
        pt: &POINTL,
        effect: *mut DROPEFFECT,
    ) -> WinResult<()> {
        let obj = data.ok()?;
        unsafe {
            if effect.is_null() {
                return Err(E_INVALIDARG.into());
            }
            // Shell receives COPY only. A move is a separate, confirmed
            // transaction after the destination has accepted the drop.
            self.can_copy
                .set((*effect & DROPEFFECT_COPY) != DROPEFFECT_NONE);
            *effect = if self.can_copy.get() {
                DROPEFFECT_COPY
            } else {
                DROPEFFECT_NONE
            };
            if let Some(h) = &self.helper {
                let _ = h.DragEnter(self.hwnd, obj, &point(pt), *effect);
            }
        }
        self.DragOver(keys, pt, effect)
    }
    fn DragOver(
        &self,
        _: MODIFIERKEYS_FLAGS,
        pt: &POINTL,
        effect: *mut DROPEFFECT,
    ) -> WinResult<()> {
        if effect.is_null() {
            return Err(E_INVALIDARG.into());
        }
        unsafe {
            *effect = if self.can_copy.get() {
                DROPEFFECT_COPY
            } else {
                DROPEFFECT_NONE
            };
            if let Some(h) = &self.helper {
                let _ = h.DragOver(&point(pt), *effect);
            }
        }
        Ok(())
    }
    fn DragLeave(&self) -> WinResult<()> {
        self.can_copy.set(false);
        if let Some(h) = &self.helper {
            unsafe {
                let _ = h.DragLeave();
            }
        }
        Ok(())
    }
    fn Drop(
        &self,
        data: Ref<IDataObject>,
        keys: MODIFIERKEYS_FLAGS,
        pt: &POINTL,
        effect: *mut DROPEFFECT,
    ) -> WinResult<()> {
        if effect.is_null() {
            return Err(E_INVALIDARG.into());
        }
        let obj = data.ok()?;
        unsafe {
            *effect = DROPEFFECT_NONE;
            if self.can_copy.replace(false)
                && let Ok(paths) = collect(obj)
            {
                let packet = Packet {
                    paths,
                    x: pt.x,
                    y: pt.y,
                    keys: keys.0,
                };
                QUEUE.with(|q| q.borrow_mut().push(packet));
                *effect = DROPEFFECT_COPY;
                windows_sys::Win32::UI::WindowsAndMessaging::PostMessageW(
                    self.hwnd.0,
                    super::worker::WAKE,
                    0,
                    0,
                );
            }
            if let Some(h) = &self.helper {
                let _ = h.Drop(obj, &point(pt), *effect);
            }
        }
        Ok(())
    }
}
pub struct Registration(HWND);
impl Registration {
    pub fn register(hwnd: windows_sys::Win32::Foundation::HWND) -> Result<Self> {
        let hwnd = HWND(hwnd);
        unsafe {
            let helper = CoCreateInstance(&CLSID_DragDropHelper, None, CLSCTX_INPROC_SERVER).ok();
            let target: IDropTarget = Target {
                hwnd,
                helper,
                can_copy: Cell::new(false),
            }
            .into();
            RegisterDragDrop(hwnd, &target)?;
        }
        Ok(Self(hwnd))
    }
}
impl Drop for Registration {
    fn drop(&mut self) {
        unsafe {
            let _ = RevokeDragDrop(self.0);
        }
    }
}
pub fn start(
    hwnd: windows_sys::Win32::Foundation::HWND,
    paths: &[PathBuf],
    read_only: bool,
) -> Result<()> {
    let data = fileops::data(paths)?;
    let effects = if read_only {
        DROPEFFECT_COPY
    } else {
        DROPEFFECT_COPY | DROPEFFECT_MOVE
    };
    unsafe {
        SHDoDragDrop(Some(HWND(hwnd)), &data, None, effects)?;
    }
    Ok(())
}
