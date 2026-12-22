//! Launch the Explorer action without initializing the workspace or its GPU,
//! clipboard, preview, and file-watcher services.
mod window;

use super::*;
use std::sync::mpsc::{self, TryRecvError};
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{VK_ESCAPE, VK_RETURN, VK_SPACE, VK_TAB};

pub(super) fn run(command: &Command) -> Result<()> {
    let cfg = foldarc::preferences::read(&foldarc::preferences::profile()?);
    let locale = foldarc::preferences::language_index(&cfg);
    let tr = |key| navigation::translate(locale, key);
    let format = if command.value == "7z" { "7z" } else { "ZIP" };
    let subject = match command.paths.as_slice() {
        [path] => path
            .file_name()
            .unwrap_or_default()
            .to_string_lossy()
            .into_owned(),
        paths => format!("{} {}", paths.len(), tr("项")),
    };
    let window = window::TaskWindow::show(
        configured_dark(&cfg, shell::system_dark()),
        tr("叠卷"),
        &format!("{} {format}", tr("正在压缩")),
        &subject,
        tr("取消"),
    )?;

    let token = Cancel::default();
    let hwnd = window.hwnd as usize;
    let outputs = std::thread::scope(|scope| -> Result<_> {
        let (tx, rx) = mpsc::sync_channel(1);
        let cancel = &token;
        let worker = std::thread::Builder::new()
            .name("pack".into())
            .spawn_scoped(scope, move || {
                let result = shell_actions::pack_beside(&command.paths, &command.value, cancel);
                let _ = tx.send(result);
                worker::post(hwnd);
            })?;
        let result = pump(&window, locale, cancel, rx);
        if result.is_err() {
            cancel.stop();
        }
        worker.join().map_err(|_| "压缩线程已停止")?;
        result
    })?;
    if cfg["RevealPack"] == true && !outputs.is_empty() {
        // Hand off the files before the system finishes closing the window.
        // Shell activation can then overlap the normal close animation.
        window.progress(Some(100));
        shell::show_outputs(window.hwnd, &cfg, &outputs, false)?;
    }
    Ok(())
}

fn pump(
    window: &window::TaskWindow,
    locale: usize,
    cancel: &Cancel,
    rx: mpsc::Receiver<Result<Vec<PathBuf>>>,
) -> Result<Vec<PathBuf>> {
    let tr = |key| navigation::translate(locale, key);
    let mut failed = false;
    let mut msg = MSG::default();
    loop {
        match unsafe { GetMessageW(&mut msg, null_mut(), 0, 0) } {
            -1 => return Err(std::io::Error::last_os_error().into()),
            0 => {
                cancel.stop();
                return Ok(Vec::new());
            }
            _ => {}
        }
        let tick = msg.hwnd == window.hwnd && msg.message == WM_TIMER && msg.wParam == TIMER;
        if !failed && (msg.message == worker::WAKE || tick) {
            match rx.try_recv() {
                Ok(Ok(paths)) => return Ok(paths),
                Ok(Err(_)) if cancel.stopped() => return Ok(Vec::new()),
                Ok(Err(error)) => {
                    failed = true;
                    let details = error.to_string();
                    window.fail(tr(feedback::reason(&details)), &details, tr("确定"));
                }
                Err(TryRecvError::Disconnected) => return Err("压缩线程已停止".into()),
                Err(TryRecvError::Empty) => window.progress(cancel.percent()),
            }
        } else if msg.message == WM_KEYDOWN && msg.wParam as u16 == VK_TAB {
            window.focus();
        } else if msg.message == window::CANCEL
            || (msg.message == WM_KEYDOWN
                && (msg.wParam as u16 == VK_ESCAPE
                    || ((failed || window.focused())
                        && matches!(msg.wParam as u16, VK_RETURN | VK_SPACE))))
        {
            if failed {
                return Ok(Vec::new());
            }
            if !cancel.stopped() {
                cancel.stop();
                window.stopping(tr("正在取消"));
            }
        } else {
            if matches!(msg.message, WM_MOUSEMOVE | WM_MOUSELEAVE) {
                window.hover(msg.hwnd, msg.message == WM_MOUSEMOVE);
            }
            unsafe {
                TranslateMessage(&msg);
                DispatchMessageW(&msg);
            }
        }
    }
}
