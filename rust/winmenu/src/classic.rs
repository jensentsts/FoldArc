use super::*;
use std::cell::RefCell;
use windows::Win32::{System::Registry::HKEY, UI::WindowsAndMessaging::*};

#[implement(IShellExtInit, IContextMenu)]
struct Classic {
    pending: RefCell<Option<IDataObject>>,
    active: RefCell<Option<(IShellItemArray, Vec<usize>)>>,
    _life: Lifetime,
}
pub(super) fn create() -> IShellExtInit {
    Classic {
        pending: Default::default(),
        active: Default::default(),
        _life: Lifetime::new(),
    }
    .into()
}
impl IShellExtInit_Impl for Classic_Impl {
    fn Initialize(
        &self,
        _: *const Common::ITEMIDLIST,
        data: Ref<IDataObject>,
        _: HKEY,
    ) -> Result<()> {
        self.active.take();
        self.pending.replace(data.as_ref().cloned());
        Ok(())
    }
}
fn label(id: usize, items: &IShellItemArray) -> Result<HSTRING> {
    unsafe {
        let p = command(id).GetTitle(items)?;
        let text = p.to_string();
        CoTaskMemFree(Some(p.0.cast()));
        Ok(HSTRING::from(text?.replace('&', "&&")))
    }
}
impl IContextMenu_Impl for Classic_Impl {
    fn QueryContextMenu(
        &self,
        menu: HMENU,
        pos: u32,
        first: u32,
        last: u32,
        flags: u32,
    ) -> HRESULT {
        let previous = self.active.take();
        if flags & (CMF_DEFAULTONLY | CMF_NOVERBS) != 0 || first > last {
            self.active.replace(previous.map(|(a, _)| (a, vec![])));
            return S_OK;
        }
        unsafe {
            let items = if let Some((a, _)) = previous {
                a
            } else {
                let data = self.pending.borrow().clone();
                let Some(data) = data else { return S_OK };
                let Ok(a) = SHCreateShellItemArrayFromDataObject::<_, IShellItemArray>(&data)
                else {
                    return S_OK;
                };
                self.pending.take();
                a
            };
            let Ok(title) = label(0, &items) else {
                return S_OK;
            };
            let Ok(sub) = CreatePopupMenu() else {
                return E_FAIL;
            };
            let mut ids = Vec::new();
            for (id, (op, _)) in ITEMS.iter().enumerate().skip(1) {
                if ids.len() > (last - first) as usize {
                    break;
                }
                if !visible(op, &items, true).unwrap_or(false) {
                    continue;
                }
                let Ok(text) = label(id, &items) else {
                    continue;
                };
                if !ids.is_empty() && matches!(*op, "zip" | "create") {
                    let _ = AppendMenuW(sub, MF_SEPARATOR, 0, PCWSTR::null());
                }
                if AppendMenuW(sub, MF_STRING, first as usize + ids.len(), &text).is_ok() {
                    ids.push(id)
                }
            }
            if ids.is_empty()
                || InsertMenuW(menu, pos, MF_BYPOSITION | MF_POPUP, sub.0 as usize, &title).is_err()
            {
                let _ = DestroyMenu(sub);
                ids.clear();
            }
            let count = ids.len();
            self.active.replace(Some((items, ids)));
            HRESULT(count as i32)
        }
    }
    fn InvokeCommand(&self, p: *const CMINVOKECOMMANDINFO) -> Result<()> {
        let info = unsafe { p.as_ref() }.ok_or(Error::from_hresult(E_POINTER))?;
        if info.cbSize < size_of::<CMINVOKECOMMANDINFO>() as u32 {
            return Err(E_INVALIDARG.into());
        }
        let (a, id) = self.choice(info.lpVerb.0 as usize)?;
        unsafe { command(id).Invoke(&a, None) }
    }
    fn GetCommandString(&self, _: usize, _: u32, _: *const u32, _: PSTR, _: u32) -> Result<()> {
        Err(E_NOTIMPL.into())
    }
}
impl Classic_Impl {
    fn choice(&self, index: usize) -> Result<(IShellItemArray, usize)> {
        self.active
            .borrow()
            .as_ref()
            .and_then(|(a, ids)| ids.get(index).map(|id| (a.clone(), *id)))
            .ok_or(E_INVALIDARG.into())
    }
}
