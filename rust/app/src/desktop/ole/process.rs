//! Two processes, two OLE apartments, one Shell data object. No mouse events,
//! clipboard writes, public pipe names or command-line handlers in FoldArc.
//! Only the parent unmarshals, exclusively from its own child's stdout pipe.
use super::*;
use base64::{Engine, engine::general_purpose::STANDARD};
use std::{
    ffi::c_void,
    io::{BufRead, BufReader, Read, Write},
    os::windows::process::CommandExt,
    path::Path,
    process::{Child, Command, Stdio},
    ptr::{null, null_mut},
    sync::mpsc,
    thread,
    time::{Duration, Instant},
};
use windows::{
    Win32::{
        Foundation::HGLOBAL,
        System::Com::{
            IStream, MSHCTX_LOCAL, MSHLFLAGS_TABLESTRONG, STREAM_SEEK_CUR, STREAM_SEEK_SET,
            StructuredStorage::CreateStreamOnHGlobal,
        },
    },
    core::{GUID, HRESULT, Interface},
};
use windows_sys::Win32::{System::Threading::CREATE_NO_WINDOW, UI::WindowsAndMessaging::*};

// These three test-only bindings avoid adding a COM feature to the product.
#[link(name = "ole32")]
unsafe extern "system" {
    fn CoMarshalInterface(
        stream: *mut c_void,
        iid: *const GUID,
        object: *mut c_void,
        context: u32,
        reserved: *const c_void,
        flags: u32,
    ) -> HRESULT;
    fn CoReleaseMarshalData(stream: *mut c_void) -> HRESULT;
    fn CoUnmarshalInterface(
        stream: *mut c_void,
        iid: *const GUID,
        result: *mut *mut c_void,
    ) -> HRESULT;
}

const ROLE: &str = "FOLDARC_TEST_OLE_SOURCE";
const LIMIT: usize = 64 * 1024;
const DEADLINE: Duration = Duration::from_secs(15);
const POLL: Duration = Duration::from_millis(10);

fn files(dir: &Path) -> [PathBuf; 2] {
    [dir.join("跨进程 数据.txt"), dir.join("子目录")]
}

// TABLESTRONG makes the source responsible for releasing the marshal packet,
// including when its receiver exits before successfully opening the proxy.
struct Marshaled(IStream);
impl Drop for Marshaled {
    fn drop(&mut self) {
        unsafe {
            if self.0.Seek(0, STREAM_SEEK_SET, None).is_ok() {
                let _ = CoReleaseMarshalData(self.0.as_raw());
            }
        }
    }
}

fn source() -> Result<()> {
    let _sta = fileops::Apartment::new()?;
    let paths = files(&std::env::current_dir()?);
    let object = fileops::data(&paths)?;
    let stream = unsafe { CreateStreamOnHGlobal(HGLOBAL::default(), true)? };
    unsafe {
        CoMarshalInterface(
            stream.as_raw(),
            &IDataObject::IID,
            object.as_raw(),
            MSHCTX_LOCAL.0 as u32,
            null(),
            MSHLFLAGS_TABLESTRONG.0 as u32,
        )
        .ok()?;
    }
    let export = Marshaled(stream);
    let mut size = 0;
    unsafe {
        export.0.Seek(0, STREAM_SEEK_CUR, Some(&mut size))?;
    }
    if !(1..=LIMIT as u64).contains(&size) {
        return Err("Invalid OLE marshal size".into());
    }
    let mut bytes = vec![0; size as usize];
    let mut count = 0;
    unsafe {
        export.0.Seek(0, STREAM_SEEK_SET, None)?;
        export
            .0
            .Read(bytes.as_mut_ptr().cast(), size as u32, Some(&mut count))
            .ok()?;
    }
    if count as u64 != size {
        return Err("Truncated OLE marshal stream".into());
    }
    // Dedicating a line to the packet keeps libtest's progress text separate.
    println!(
        "\nFA-OLE-{} {}",
        std::process::id(),
        STANDARD.encode(&bytes)
    );
    std::io::stdout().flush()?;

    // COM dispatches calls to the thread that owns the Shell data object.
    // Parent closure (including a crash) signals EOF on this private pipe.
    let (done, stop) = mpsc::channel();
    thread::spawn(move || {
        let mut signal = [0];
        let _ = std::io::stdin().read(&mut signal);
        let _ = done.send(());
    });
    let started = Instant::now();
    while stop.try_recv().is_err() {
        if started.elapsed() >= DEADLINE {
            return Err("OLE source timed out".into());
        }
        unsafe {
            MsgWaitForMultipleObjectsEx(0, null(), 10, QS_ALLINPUT, MWMO_INPUTAVAILABLE);
            let mut msg = MSG::default();
            while PeekMessageW(&mut msg, null_mut(), 0, 0, PM_REMOVE) != 0 {
                TranslateMessage(&msg);
                DispatchMessageW(&msg);
            }
        }
    }
    Ok(())
}

fn receive(
    child_id: u32,
    stdout: &mut std::process::ChildStdout,
    expected: &[PathBuf],
) -> Result<()> {
    let prefix = format!("FA-OLE-{child_id} ");
    let mut packet = None;
    for line in BufReader::new(stdout.take((2 * LIMIT) as u64)).lines() {
        if let Some(encoded) = line?.strip_prefix(&prefix) {
            packet = Some(STANDARD.decode(encoded)?);
            break;
        }
    }
    let bytes = packet.ok_or("No packet from OLE source")?;
    if bytes.is_empty() || bytes.len() > LIMIT {
        return Err("Invalid OLE packet".into());
    }
    let _sta = fileops::Apartment::new()?;
    let hidden = Hidden::new()?;
    let target = Registration::register(hidden.0)?;
    let data = unsafe {
        let stream = CreateStreamOnHGlobal(HGLOBAL::default(), true)?;
        let mut count = 0;
        stream
            .Write(bytes.as_ptr().cast(), bytes.len() as u32, Some(&mut count))
            .ok()?;
        if count as usize != bytes.len() {
            return Err("Truncated OLE proxy stream".into());
        }
        stream.Seek(0, STREAM_SEEK_SET, None)?;
        let mut proxy = null_mut();
        CoUnmarshalInterface(stream.as_raw(), &IDataObject::IID, &mut proxy).ok()?;
        if proxy.is_null() {
            return Err("No IDataObject proxy".into());
        }
        IDataObject::from_raw(proxy)
    };

    let point = POINTL { x: -80, y: 350 };
    let keys = MODIFIERKEYS_FLAGS(4); // Shift
    // A cancelled hover and a source allowing only destructive moves must
    // leave no packet or sticky hover state for the next actual drop.
    unsafe {
        let mut effect = DROPEFFECT_COPY;
        target.1.DragEnter(&data, keys, point, &mut effect)?;
        if hover(hidden.0) != Some((point.x, point.y)) {
            return Err("Cross-process drag never entered".into());
        }
        target.1.DragLeave()?;
        if hover(hidden.0).is_some() || queued(hidden.0) {
            return Err("Cancelled cross-process drag left stale state".into());
        }
        effect = DROPEFFECT_MOVE;
        target.1.DragEnter(&data, keys, point, &mut effect)?;
        target.1.Drop(&data, keys, point, &mut effect)?;
        if effect != DROPEFFECT_NONE || hover(hidden.0).is_some() || queued(hidden.0) {
            return Err("Move-only source was unexpectedly accepted".into());
        }
    }
    for movable in [false, true] {
        let mut effect = if movable {
            DROPEFFECT_COPY | DROPEFFECT_MOVE
        } else {
            DROPEFFECT_COPY
        };
        unsafe {
            target
                .1
                .DragEnter(&data, keys, POINTL { x: 0, y: 0 }, &mut effect)?;
            target.1.DragOver(keys, point, &mut effect)?;
            target.1.Drop(&data, keys, point, &mut effect)?;
        }
        let packets = drain(hidden.0);
        let [p] = packets.as_slice() else {
            return Err("Expected one cross-process OLE drop".into());
        };
        if effect != DROPEFFECT_COPY
            || p.keys != if movable { 4 } else { 8 }
            || (p.x, p.y) != (point.x, point.y)
            || p.origin.is_some()
            || hover(hidden.0).is_some()
        {
            return Err("Cross-process drop state or permissions mismatch".into());
        }
        verify_paths(&p.paths, expected)?;
        if std::fs::read(&p.paths[0])? != b"test data"
            || std::fs::read(p.paths[1].join("nested.txt"))? != b"nested data"
        {
            return Err("Cross-process source content changed".into());
        }
    }
    Ok(())
}

struct Source(Child);
impl Drop for Source {
    fn drop(&mut self) {
        if !matches!(self.0.try_wait(), Ok(Some(_))) {
            let _ = self.0.kill();
            let _ = self.0.wait();
        }
    }
}

#[test]
fn shell_data_crosses_processes() -> Result<()> {
    if std::env::var_os(ROLE).is_some() {
        return source();
    }
    let temp = tempfile::tempdir()?;
    let expected = files(temp.path());
    std::fs::write(&expected[0], b"test data")?;
    std::fs::create_dir(&expected[1])?;
    std::fs::write(expected[1].join("nested.txt"), b"nested data")?;
    let mut sender = Source(
        Command::new(std::env::current_exe()?)
            .args([
                "--exact",
                "desktop::ole::process::shell_data_crosses_processes",
                "--nocapture",
                "--test-threads=1",
            ])
            .env(ROLE, "1")
            .current_dir(temp.path())
            .creation_flags(CREATE_NO_WINDOW)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()?,
    );
    let child_id = sender.0.id();
    assert_ne!(child_id, std::process::id());
    let mut stdout = sender.0.stdout.take().ok_or("Missing child stdout")?;
    let (tx, rx) = mpsc::channel();
    let receiver = thread::spawn(move || {
        let result = receive(child_id, &mut stdout, &expected);
        let _ = tx.send((result, stdout));
    });
    // libtest writes a final status line after the source releases the object.
    // Its output pipe must stay open until after the child has terminated.
    let (result, _stdout) = rx.recv_timeout(DEADLINE)?;
    receiver.join().map_err(|_| "OLE receiver panicked")?;
    drop(sender.0.stdin.take());
    let start = Instant::now();
    let status = loop {
        if let Some(exit) = sender.0.try_wait()? {
            break exit;
        }
        if start.elapsed() > Duration::from_secs(3) {
            return Err("OLE source did not exit".into());
        }
        thread::sleep(POLL);
    };
    result?;
    if !status.success() {
        return Err(format!("OLE source exited {status}").into());
    }
    Ok(())
}
