//! The preview child never receives a filename or an inherited handle to
//! the selected file. A closed pipe, bad result, cancellation or timeout
//! must not prevent the next file from being previewed.
use super::{Cancel, Content, Result};
use foldarc::plugins::{self, CAP, Extension, Package};
use std::{
    io::{self, Read, Write},
    os::windows::{io::AsRawHandle, process::CommandExt},
    process::{Command, Stdio},
    sync::Arc,
    thread,
    time::{Duration, Instant},
};

pub const FLAG: &str = "--preview-guest";
const MAX_RESULT: u64 = (1 << 20) + 8;
pub fn child() -> Result<()> {
    let mut stdin = io::stdin().lock();
    let mut head = [0; 8];
    stdin.read_exact(&mut head)?;
    let pkg = u32::from_le_bytes(head[..4].try_into()?) as usize;
    let len = u32::from_le_bytes(head[4..].try_into()?) as usize;
    if std::env::args_os().nth(2).as_deref() == Some(std::ffi::OsStr::new("pdf")) {
        if !matches!(pkg, 4 | 5) || len > super::worker::pdf::LIMIT {
            return Err("PDF 数据过大".into());
        }
        let mut number = [0; 4];
        stdin.read_exact(&mut number)?;
        if pkg == 5 {
            let mut kind = [0];
            stdin.read_exact(&mut kind)?;
            let mut bytes = vec![0; len];
            stdin.read_exact(&mut bytes)?;
            if matches!(kind[0], 6 | 7 | 10 | 11) {
                use super::providers::office::{word, workbook::Book};
                let book = match kind[0] {
                    6 => Book::read(&bytes)?,
                    7 => word::read(&bytes)?,
                    _ => word::legacy(&bytes, kind[0] == 11)?,
                };
                serde_json::to_writer(io::stdout().lock(), &book)?;
                return Ok(());
            }
            if let Some(ext) = match kind[0] {
                8 => Some("pptx"),
                9 => Some("odt"),
                _ => None,
            } {
                let text = super::providers::document(&bytes, ext)?;
                io::stdout().lock().write_all(&text)?;
                return Ok(());
            }
            let sheet =
                super::providers::office::render(kind[0], &bytes, u32::from_le_bytes(number))?;
            let mut out = io::stdout().lock();
            for n in [sheet.w, sheet.h, sheet.count] {
                out.write_all(&n.to_le_bytes())?;
            }
            out.write_all(&sheet.pixels)?;
            // Only the worksheet provider adds a bounded UTF-8 caption.
            out.write_all(sheet.sheet.as_bytes())?;
            return Ok(());
        }
        let mut bytes = vec![0; len];
        stdin.read_exact(&mut bytes)?;
        let Content::Image { w, h, pixels, pdf } = super::worker::pdf::render_local(
            Arc::new(bytes),
            u32::from_le_bytes(number),
            &Cancel::default(),
        )?
        else {
            return Err("PDF 数据无效".into());
        };
        let mut out = io::stdout().lock();
        for n in [w, h, pdf.map_or(1, |p| p.pages)] {
            out.write_all(&n.to_le_bytes())?;
        }
        out.write_all(&pixels)?;
        return Ok(());
    }
    if pkg == 0 || pkg > CAP || len > CAP {
        return Err("插件请求超过上限".into());
    }
    let mut buffer = vec![0; pkg + len];
    stdin.read_exact(&mut buffer)?;
    let (data, bytes) = buffer.split_at(pkg);
    let output = if let Some(key) = data.strip_prefix(b"FoldArc.draw/") {
        super::providers::render(std::str::from_utf8(key)?, bytes).unwrap_or_default()
    } else {
        plugins::execute(data, bytes)?
    };
    io::stdout().lock().write_all(&output)?;
    Ok(())
}

fn invoke(data: Arc<[u8]>, input: Vec<u8>, cancel: &Cancel) -> Result<Vec<u8>> {
    cancel.check()?;
    if data.len() > CAP || input.len() > CAP {
        return Err("插件输入超过限制".into());
    }
    pipe(data, Arc::new(input), cancel, false)
}

pub(super) fn pipe(
    data: Arc<[u8]>,
    input: Arc<Vec<u8>>,
    cancel: &Cancel,
    pdf: bool,
) -> Result<Vec<u8>> {
    cancel.check()?;
    let mut proc = Command::new(std::env::current_exe()?)
        .arg(FLAG)
        .args(pdf.then_some("pdf"))
        .creation_flags(0x08000000)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()?;
    let result = (|| -> Result<Vec<u8>> {
        let mut writer = proc.stdin.take().ok_or("无法连接预览输入")?;
        let mut reader = proc.stdout.take().ok_or("无法连接预览输出")?.take(if pdf {
            1600 * 1600 * 4 + 13 + 400
        } else {
            MAX_RESULT + 1
        });
        let io = thread::Builder::new()
            .name("preview-pipe".to_owned())
            .spawn(move || -> io::Result<Vec<u8>> {
                writer.write_all(&(data.len() as u32).to_le_bytes())?;
                writer.write_all(&(input.len() as u32).to_le_bytes())?;
                writer.write_all(&data)?;
                writer.write_all(&input)?;
                drop(writer);
                let mut result = Vec::new();
                reader.read_to_end(&mut result)?;
                Ok(result)
            })?;
        let deadline = Instant::now() + Duration::from_millis(if pdf { 9500 } else { 2500 });
        loop {
            cancel.check()?;
            if let Some(status) = proc.try_wait()? {
                if !status.success() {
                    return Err("预览子进程无法解码此文件".into());
                }
                return Ok(io.join().map_err(|_| "预览管道异常")??);
            }
            if Instant::now() >= deadline {
                return Err("插件运行超时".into());
            }
            // Wake as soon as the guest exits even with coarse timer resolution.
            // SAFETY: proc owns a live process handle throughout this call.
            if unsafe {
                windows_sys::Win32::System::Threading::WaitForSingleObject(proc.as_raw_handle(), 10)
            } == windows_sys::Win32::Foundation::WAIT_FAILED
            {
                return Err(io::Error::last_os_error().into());
            }
        }
    })();
    if result.is_err() {
        let _ = proc.kill();
        let _ = proc.wait();
    }
    result
}
pub fn render(p: &Package, bytes: Vec<u8>, c: &Cancel) -> Result<Option<Content>> {
    let Extension::Preview(manifest) = &p.plugin else {
        return Ok(None);
    };
    let out = invoke(p.bytes.clone(), bytes, c)?;
    decode(&manifest.output, out)
}
pub fn render_builtin(ext: &str, bytes: Vec<u8>, c: &Cancel) -> Result<Option<Content>> {
    let kind = super::providers::kind(ext)?;
    let out = invoke(
        Arc::from(format!("FoldArc.draw/{ext}").into_bytes()),
        bytes,
        c,
    )?;
    decode(kind, out)
}
fn decode(kind: &str, out: Vec<u8>) -> Result<Option<Content>> {
    if out.is_empty() {
        return Ok(None);
    }
    plugins::validate(kind, &out)?;
    if kind == "text" {
        return Ok(Some(Content::Text(String::from_utf8(out)?)));
    }
    let w = u32::from_le_bytes(out[..4].try_into()?);
    let h = u32::from_le_bytes(out[4..8].try_into()?);
    Ok(Some(super::worker::rgba(out[8..].to_vec(), w, h)))
}
