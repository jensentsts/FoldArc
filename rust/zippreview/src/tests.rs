use super::*;
use tree::send;
type Create = unsafe extern "system" fn(*const GUID, *const GUID, *mut *mut c_void) -> HRESULT;
type Idle = unsafe extern "system" fn() -> HRESULT;

// Set FOLDARC_PREVIEW_DLL to exercise an actual packaged DLL without registration.
#[test]
fn explorer_preview() -> Result<()> {
    unsafe {
        CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()?;
        let lib =
            std::env::var_os("FOLDARC_PREVIEW_DLL").map(|p| libloading::Library::new(p).unwrap());
        let (create, idle): (Create, Idle) = if let Some(lib) = &lib {
            (
                *lib.get::<Create>(b"DllGetClassObject").unwrap(),
                *lib.get::<Idle>(b"DllCanUnloadNow").unwrap(),
            )
        } else {
            (DllGetClassObject, DllCanUnloadNow)
        };
        assert_eq!(idle(), S_OK);
        exercise(create, idle)?;
        assert_eq!(idle(), S_OK);
        CoUninitialize();
    }
    Ok(())
}
fn exercise(create: Create, idle: Idle) -> Result<()> {
    let tmp = tempfile::tempdir().unwrap();
    let path = tmp.path().join("目录.zip");
    let mut writer = zip::ZipWriter::new(std::fs::File::create(&path).unwrap());
    for name in ["目录/AppxManifest.xml", "目录/test.txt", "../escape"] {
        writer
            .start_file(name, zip::write::SimpleFileOptions::default())
            .unwrap();
    }
    drop(writer.finish().unwrap());
    let path = HSTRING::from(path.as_os_str());
    unsafe {
        let mut ptr = std::ptr::null_mut();
        assert_eq!(
            create(&GUID::zeroed(), &IClassFactory::IID, &mut ptr),
            CLASS_E_CLASSNOTAVAILABLE
        );
        assert!(ptr.is_null());
        create(&CLASS, &IClassFactory::IID, &mut ptr).ok()?;
        let factory = IClassFactory::from_raw(ptr);
        assert_eq!(idle(), S_FALSE);
        factory.LockServer(true)?;
        factory.LockServer(false)?;
        let init: IInitializeWithStream = factory.CreateInstance(None)?;
        let handler: IPreviewHandler = init.cast()?;
        let site: IObjectWithSite = handler.cast()?;
        site.SetSite(&factory)?;
        assert_eq!(site.GetSite::<IClassFactory>()?, factory);
        site.SetSite(None)?;
        drop(factory);
        assert_eq!(idle(), S_FALSE);
        let visual: IPreviewHandlerVisuals = handler.cast()?;
        visual.SetBackgroundColor(COLORREF(0xffffff))?;
        let stream = SHCreateStreamOnFileEx(&path, STGM_SHARE_DENY_NONE.0, 0, false, None)?;
        init.Initialize(&stream, 0)?;
        assert!(init.Initialize(&stream, 0).is_err());
        assert!(handler.DoPreview().is_err());
        let host = CreateWindowExW(
            Default::default(),
            w!("STATIC"),
            w!(""),
            WS_POPUP,
            0,
            0,
            320,
            240,
            None,
            None,
            None,
            None,
        )?;
        let mut r = RECT {
            right: 320,
            bottom: 240,
            ..Default::default()
        };
        handler.SetWindow(host, &r)?;
        handler.DoPreview()?;
        assert!(handler.DoPreview().is_err());
        let ole: IOleWindow = handler.cast()?;
        let h = ole.GetWindow()?;
        assert_eq!(h, GetWindow(host, GW_CHILD)?);
        assert_eq!(send(h, TVM_GETCOUNT, 0, 0), 5);
        assert_ne!(send(h, TVM_GETIMAGELIST, 0, 0), 0);
        let root = send(h, TVM_GETNEXTITEM, TVGN_ROOT as usize, 0);
        let dir = send(h, TVM_GETNEXTITEM, TVGN_CHILD as usize, root);
        assert_ne!(send(h, TVM_EXPAND, TVE_EXPAND.0 as usize, dir), 0);
        let file = send(h, TVM_GETNEXTITEM, TVGN_CHILD as usize, dir);
        let mut buf = [0; 256];
        let mut item = TVITEMW {
            mask: TVIF_TEXT,
            hItem: HTREEITEM(file),
            pszText: PWSTR(buf.as_mut_ptr()),
            cchTextMax: 256,
            ..Default::default()
        };
        assert_ne!(send(h, TVM_GETITEMW, 0, &mut item as *mut _ as isize), 0);
        assert!(String::from_utf16_lossy(&buf).starts_with("AppxManifest.xml     "));
        assert_ne!(send(h, TVM_EXPAND, TVE_COLLAPSE.0 as usize, dir), 0);
        r.right = 500;
        handler.SetRect(&r)?;
        GetClientRect(h, &mut r)?;
        assert_eq!(r.right, 500);
        handler.Unload()?;
        assert!(ole.GetWindow().is_err());
        let file: IInitializeWithFile = handler.cast()?;
        file.Initialize(&path, 0)?;
        handler.DoPreview()?;
        handler.Unload()?;
        let bad = tmp.path().join("bad.zip");
        std::fs::write(&bad, b"invalid").unwrap();
        file.Initialize(&HSTRING::from(bad.as_os_str()), 0)?;
        assert!(handler.DoPreview().is_err());
        assert!(ole.GetWindow().is_err());
        handler.Unload()?;
        DestroyWindow(host)?;
    }
    Ok(())
}
