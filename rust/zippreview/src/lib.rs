//! Apartment-threaded, read-only Explorer preview.
#![cfg(windows)]
use std::{
    cell::{Cell, RefCell},
    ffi::c_void,
    sync::atomic::{AtomicUsize, Ordering::SeqCst},
};
use windows::{
    Win32::{
        Foundation::*,
        Graphics::Gdi::*,
        System::{Com::*, Ole::*},
        UI::{
            Controls::*,
            Input::KeyboardAndMouse,
            Shell::{PropertiesSystem::*, *},
            WindowsAndMessaging::*,
        },
    },
    core::*,
};
mod tree;
const CLASS: GUID = GUID::from_u128(0xbbaa0946_87eb_44d4_952b_e4f233a4a714);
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
extern "system" fn DllCanUnloadNow() -> HRESULT {
    if LIVE.load(SeqCst) == 0 && LOCKS.load(SeqCst) == 0 {
        S_OK
    } else {
        S_FALSE
    }
}
fn clear(iid: *const GUID, out: *mut *mut c_void) -> Result<()> {
    if out.is_null() {
        return Err(E_POINTER.into());
    }
    unsafe { *out = std::ptr::null_mut() }
    if iid.is_null() {
        return Err(E_POINTER.into());
    }
    Ok(())
}
#[unsafe(no_mangle)]
unsafe extern "system" fn DllGetClassObject(
    class: *const GUID,
    iid: *const GUID,
    out: *mut *mut c_void,
) -> HRESULT {
    if clear(iid, out).is_err() || class.is_null() {
        return E_POINTER;
    }
    if unsafe { *class } != CLASS {
        return CLASS_E_CLASSNOTAVAILABLE;
    }
    let factory: IClassFactory = Factory {
        _life: Lifetime::new(),
    }
    .into();
    unsafe { factory.query(iid, out) }
}
#[implement(IClassFactory)]
struct Factory {
    _life: Lifetime,
}
impl IClassFactory_Impl for Factory_Impl {
    fn CreateInstance(
        &self,
        outer: Ref<IUnknown>,
        iid: *const GUID,
        out: *mut *mut c_void,
    ) -> Result<()> {
        clear(iid, out)?;
        if !outer.is_null() {
            return Err(CLASS_E_NOAGGREGATION.into());
        }
        let handler: IPreviewHandler = Preview {
            source: Default::default(),
            site: Default::default(),
            parent: Default::default(),
            child: Default::default(),
            area: Default::default(),
            busy: Cell::new(false),
            bg: Cell::new(COLORREF(unsafe { GetSysColor(COLOR_WINDOW) })),
            fg: Cell::new(COLORREF(unsafe { GetSysColor(COLOR_WINDOWTEXT) })),
            _life: Lifetime::new(),
        }
        .into();
        unsafe { handler.query(iid, out).ok() }
    }
    fn LockServer(&self, lock: BOOL) -> Result<()> {
        if lock.as_bool() {
            LOCKS.fetch_add(1, SeqCst);
        } else {
            // Keep the lock count nonnegative, including concurrent releases.
            let mut current = LOCKS.load(SeqCst);
            loop {
                let next = current.checked_sub(1).ok_or(E_UNEXPECTED)?;
                match LOCKS.compare_exchange_weak(current, next, SeqCst, SeqCst) {
                    Ok(_) => break,
                    Err(actual) => current = actual,
                }
            }
        }
        Ok(())
    }
}
#[implement(
    IPreviewHandler,
    IInitializeWithStream,
    IInitializeWithFile,
    IObjectWithSite,
    IPreviewHandlerVisuals,
    IOleWindow
)]
struct Preview {
    source: RefCell<Option<IStream>>,
    site: RefCell<Option<IUnknown>>,
    parent: Cell<HWND>,
    child: Cell<HWND>,
    area: Cell<RECT>,
    busy: Cell<bool>,
    bg: Cell<COLORREF>,
    fg: Cell<COLORREF>,
    _life: Lifetime,
}
impl Preview {
    fn close(&self) {
        let child = self.child.take();
        if !child.0.is_null() {
            unsafe {
                let _ = DestroyWindow(child);
            }
        }
        drop(self.source.take());
    }
    fn initialize(&self, s: IStream) -> Result<()> {
        if self.source.borrow().is_some() {
            return Err(E_INVALIDARG.into());
        }
        self.source.replace(Some(s));
        Ok(())
    }
    fn colors(&self) {
        let h = self.child.get();
        if !h.0.is_null() {
            tree::send(h, TVM_SETBKCOLOR, 0, self.bg.get().0 as isize);
            tree::send(h, TVM_SETTEXTCOLOR, 0, self.fg.get().0 as isize);
        }
    }
}
impl Drop for Preview {
    fn drop(&mut self) {
        self.close()
    }
}
impl IInitializeWithStream_Impl for Preview_Impl {
    fn Initialize(&self, s: Ref<IStream>, _: u32) -> Result<()> {
        self.initialize(s.cloned().ok_or(E_INVALIDARG)?)
    }
}
impl IInitializeWithFile_Impl for Preview_Impl {
    fn Initialize(&self, p: &PCWSTR, _: u32) -> Result<()> {
        if p.is_null() || self.source.borrow().is_some() {
            return Err(E_INVALIDARG.into());
        }
        self.initialize(unsafe {
            SHCreateStreamOnFileEx(*p, STGM_SHARE_DENY_NONE.0, 0, false, None)?
        })
    }
}
impl IObjectWithSite_Impl for Preview_Impl {
    fn SetSite(&self, s: Ref<IUnknown>) -> Result<()> {
        drop(self.site.replace(s.cloned()));
        Ok(())
    }
    fn GetSite(&self, iid: *const GUID, out: *mut *mut c_void) -> Result<()> {
        clear(iid, out)?;
        let site = self.site.borrow().clone().ok_or(E_FAIL)?;
        unsafe { site.query(iid, out).ok() }
    }
}
impl IPreviewHandlerVisuals_Impl for Preview_Impl {
    fn SetBackgroundColor(&self, c: COLORREF) -> Result<()> {
        self.bg.set(c);
        self.colors();
        Ok(())
    }
    fn SetTextColor(&self, c: COLORREF) -> Result<()> {
        self.fg.set(c);
        self.colors();
        Ok(())
    }
    fn SetFont(&self, _: *const LOGFONTW) -> Result<()> {
        Err(E_NOTIMPL.into())
    }
}
impl IOleWindow_Impl for Preview_Impl {
    fn GetWindow(&self) -> Result<HWND> {
        let h = self.child.get();
        if h.0.is_null() {
            Err(E_FAIL.into())
        } else {
            Ok(h)
        }
    }
    fn ContextSensitiveHelp(&self, _: BOOL) -> Result<()> {
        Err(E_NOTIMPL.into())
    }
}
impl IPreviewHandler_Impl for Preview_Impl {
    fn SetWindow(&self, h: HWND, r: *const RECT) -> Result<()> {
        if r.is_null() {
            return Err(E_POINTER.into());
        }
        if let Ok(child) = self.GetWindow() {
            unsafe {
                SetParent(child, Some(h))?;
            }
        }
        self.parent.set(h);
        self.SetRect(r)
    }
    fn SetRect(&self, r: *const RECT) -> Result<()> {
        let r = *unsafe { r.as_ref() }.ok_or(E_POINTER)?;
        self.area.set(r);
        if let Ok(child) = self.GetWindow() {
            unsafe {
                MoveWindow(
                    child,
                    r.left,
                    r.top,
                    r.right.saturating_sub(r.left),
                    r.bottom.saturating_sub(r.top),
                    true,
                )?;
            }
        }
        Ok(())
    }
    fn DoPreview(&self) -> Result<()> {
        let parent = self.parent.get();
        if parent.0.is_null() || self.GetWindow().is_ok() || self.busy.replace(true) {
            return Err(E_UNEXPECTED.into());
        }
        let result = (|| {
            let stream = self.source.borrow().clone().ok_or(E_UNEXPECTED)?;
            let directory = tree::directory(&stream)?;
            let child = tree::create(parent)?;
            self.child.set(child);
            self.colors();
            tree::populate(child, directory)?;
            self.SetRect(&self.area.get())?;
            unsafe {
                let _ = ShowWindow(child, SW_SHOWNOACTIVATE);
            }
            Ok(())
        })();
        if result.is_err()
            && let Ok(child) = self.GetWindow()
        {
            self.child.take();
            unsafe {
                let _ = DestroyWindow(child);
            }
        }
        self.busy.set(false);
        result
    }
    fn Unload(&self) -> Result<()> {
        if self.busy.get() {
            return Err(E_UNEXPECTED.into());
        }
        self.close();
        Ok(())
    }
    fn SetFocus(&self) -> Result<()> {
        unsafe {
            let _ = KeyboardAndMouse::SetFocus(Some(self.GetWindow()?));
        }
        Ok(())
    }
    fn QueryFocus(&self) -> Result<HWND> {
        Ok(unsafe { KeyboardAndMouse::GetFocus() })
    }
    fn TranslateAccelerator(&self, p: *const MSG) -> Result<()> {
        let msg = unsafe { p.as_ref() }.ok_or(E_POINTER)?;
        if msg.message == WM_KEYDOWN
            && (33..=40).contains(&msg.wParam.0)
            && let Ok(h) = self.GetWindow()
        {
            tree::send(h, msg.message, msg.wParam.0, msg.lParam.0);
            return Ok(());
        }
        let site = self.site.borrow().clone();
        if let Some(frame) = site.and_then(|s| s.cast::<IPreviewHandlerFrame>().ok()) {
            return unsafe { frame.TranslateAccelerator(p) };
        }
        Err(Error::from_hresult(S_FALSE))
    }
}

#[cfg(test)]
mod tests;
