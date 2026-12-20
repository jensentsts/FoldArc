//! Windows PDF on-demand preview. All streams stay in memory on the preview worker.
use super::{Content, rgba};
use foldarc_core::catalog::{Cancel, Result};
use std::io::Cursor;
use std::sync::Arc;
use std::time::{Duration, Instant};
use windows::Data::Pdf::{PdfDocument, PdfPageRenderOptions};
use windows::Storage::Streams::{DataReader, DataWriter, InMemoryRandomAccessStream};
use windows::Win32::System::WinRT::{RO_INIT_MULTITHREADED, RoInitialize, RoUninitialize};

pub(in crate::desktop) const LIMIT: usize = 32 << 20;
const EDGE: u32 = 1600;

struct Apartment;
impl Drop for Apartment {
    fn drop(&mut self) {
        // SAFETY: paired with a successful RoInitialize on this same worker.
        unsafe { RoUninitialize() }
    }
}

use super::super::providers::office::workbook::Book;

pub(in crate::desktop) struct PdfSource {
    pub book: Option<Arc<Book>>,
    pub(super) bytes: Arc<Vec<u8>>,
    pub(super) office: Option<u8>,
    pub page: u32,
    pub pages: u32,
    pub sheet: String,
    pub turning: bool,
    pub width: u32,
    pub height: u32,
    pub displayed: Instant,
}
impl PdfSource {
    pub(in crate::desktop) fn is_slides(&self) -> bool {
        self.office == Some(1)
    }
}
pub(super) fn book_page(book: Arc<Book>, number: u32) -> Result<Content> {
    let page = book.render(number)?;
    Ok(Content::Image {
        w: page.w,
        h: page.h,
        pixels: page.pixels,
        pdf: Some(PdfSource {
            bytes: Arc::default(),
            office: Some(2),
            book: Some(book),
            sheet: page.sheet,
            page: number,
            pages: page.count,
            turning: false,
            width: page.w,
            height: page.h,
            displayed: Instant::now(),
        }),
    })
}

pub(super) fn extract(bytes: Arc<Vec<u8>>, kind: u8, cancel: &Cancel) -> Result<Content> {
    let data = super::super::host::pipe(Arc::from([1, 0, 0, 0, kind]), bytes, cancel, true)?;
    cancel.check()?;
    if matches!(kind, 6 | 7 | 10 | 11) {
        book_page(Arc::new(Book::decode(&data)?), 1)
    } else {
        let text = String::from_utf8(data)?;
        if text.trim().is_empty() {
            return Err("没有可显示的文字".into());
        }
        Ok(Content::Text(text))
    }
}

// Keep the Windows PDF runtime out of the Core UI process, including at shutdown.
pub(super) fn render(bytes: Arc<Vec<u8>>, number: u32, cancel: &Cancel) -> Result<Content> {
    render_page(bytes, number, cancel, None)
}

// Only the built-in Office provider can supply a page kind. Plugin manifests
// have no access to the page channel or its larger pixel buffer.
pub(super) fn render_page(
    bytes: Arc<Vec<u8>>,
    number: u32,
    cancel: &Cancel,
    office: Option<u8>,
) -> Result<Content> {
    if bytes.len() > LIMIT || number == 0 {
        return Err("无效 PDF".into());
    }
    let mut header = number.to_le_bytes().to_vec();
    if let Some(kind) = office {
        if bytes.len() > LIMIT {
            return Err("预览输入超过上限".into());
        }
        header.push(kind);
    }
    let mut data = super::super::host::pipe(header.into(), bytes.clone(), cancel, true)?;
    if data.len() < 12 {
        return Err("PDF 页面无效".into());
    }
    let w = u32::from_le_bytes(data[0..4].try_into()?);
    let h = u32::from_le_bytes(data[4..8].try_into()?);
    let pages = u32::from_le_bytes(data[8..12].try_into()?);
    if !(1..=EDGE).contains(&w) || !(1..=EDGE).contains(&h) || pages < number || pages > 1_000_000 {
        return Err("PDF 页面无效".into());
    }
    let pixel_end = 12 + (w * h * 4) as usize;
    let sheet = if office == Some(2) {
        let tail = data
            .get(pixel_end..)
            .filter(|s| (1..=400).contains(&s.len()))
            .ok_or("无效工作表名")?;
        std::str::from_utf8(tail)?
            .chars()
            .filter(|c| !c.is_control())
            .take(100)
            .collect::<String>()
    } else {
        if data.len() != pixel_end {
            return Err("PDF 页面无效".into());
        }
        String::new()
    };
    data.truncate(pixel_end);
    data.drain(..12);
    let pdf = Some(PdfSource {
        book: None,
        bytes,
        office,
        sheet,
        page: number,
        pages,
        turning: false,
        width: w,
        height: h,
        displayed: Instant::now(),
    });
    Ok(Content::Image {
        w,
        h,
        pixels: data,
        pdf,
    })
}

pub(in crate::desktop) fn render_local(
    bytes: Arc<Vec<u8>>,
    number: u32,
    cancel: &Cancel,
) -> Result<Content> {
    cancel.check()?;
    if bytes.len() > LIMIT || !bytes.starts_with(b"%PDF-") {
        return Err("无效 PDF".into());
    }
    // SAFETY: initialize the worker's apartment and balance it after releasing objects.
    unsafe { RoInitialize(RO_INIT_MULTITHREADED)? };
    let _apartment = Apartment;
    let deadline = Instant::now() + Duration::from_secs(8);
    macro_rules! wait {
        ($start:expr) => {{
            cancel.check()?;
            let op = $start?;
            while op.Status()?.0 == 0 {
                if cancel.check().is_err() || Instant::now() >= deadline {
                    let _ = op.Cancel();
                    cancel.check()?;
                    return Err("PDF 预览超时".into());
                }
                std::thread::sleep(Duration::from_millis(10));
            }
            op.GetResults()?
        }};
    }
    let input = InMemoryRandomAccessStream::new()?;
    let writer = DataWriter::CreateDataWriter(&input.GetOutputStreamAt(0)?)?;
    writer.WriteBytes(&bytes)?;
    if wait!(writer.StoreAsync()) as usize != bytes.len() {
        return Err("PDF 输入不完整".into());
    }
    input.Seek(0)?;
    let document = wait!(PdfDocument::LoadFromStreamAsync(&input));
    let pages = document.PageCount()?;
    if !(1..=1_000_000).contains(&pages) || !(1..=pages).contains(&number) {
        return Err("PDF 页码无效".into());
    }
    cancel.check()?;
    let page = document.GetPage(number - 1)?;
    let size = page.Size()?;
    let (w, h) = (size.Width, size.Height);
    if ![w, h]
        .iter()
        .all(|n| n.is_finite() && (1.0..=100_000.0).contains(n))
    {
        return Err("PDF 页面尺寸无效".into());
    }
    let factor = EDGE as f32 / w.max(h);
    let options = PdfPageRenderOptions::new()?;
    options.SetDestinationWidth((w * factor).round().max(1.0) as u32)?;
    options.SetDestinationHeight((h * factor).round().max(1.0) as u32)?;
    let output = InMemoryRandomAccessStream::new()?;
    wait!(page.RenderWithOptionsToStreamAsync(&output, &options));
    page.Close()?;
    let length = output.Size()?;
    if !(1..=16 << 20).contains(&length) {
        return Err("PDF 位图尺寸无效".into());
    }
    let reader = DataReader::CreateDataReader(&output.GetInputStreamAt(0)?)?;
    if wait!(reader.LoadAsync(length as u32)) as u64 != length {
        return Err("PDF 位图不完整".into());
    }
    let mut data = vec![0; length as usize];
    reader.ReadBytes(&mut data)?;
    cancel.check()?;
    let mut decoder = image::ImageReader::new(Cursor::new(data)).with_guessed_format()?;
    let mut limits = image::Limits::default();
    limits.max_image_width = Some(EDGE);
    limits.max_image_height = Some(EDGE);
    limits.max_alloc = Some(48 << 20);
    decoder.limits(limits);
    let pixels = decoder.decode()?.into_rgba8();
    let (w, h) = pixels.dimensions();
    cancel.check()?;
    let mut image = rgba(pixels.into_raw(), w, h);
    if let Content::Image { pdf, .. } = &mut image
        && pages > 1
    {
        *pdf = Some(PdfSource {
            book: None,
            bytes,
            office: None,
            sheet: String::new(),
            page: number,
            pages,
            turning: false,
            width: w,
            height: h,
            displayed: Instant::now(),
        });
    }
    Ok(image)
}

pub(in crate::desktop) fn test_pdf() -> Vec<u8> {
    use std::fmt::Write;
    let mut pdf = String::from("%PDF-1.4\n");
    let mut xref = String::from("xref\n0 7\n0000000000 65535 f \n");
    let commands = "1 0 0 rg 0 0 200 100 re f\n";
    let green = "0 1 0 rg 0 0 100 200 re f\n";
    for (id, body) in [
        "<< /Type /Catalog /Pages 2 0 R >>",
        "<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>",
        "<< /Type /Page /Parent 2 0 R /Resources << >> /MediaBox [0 0 200 100] /Contents 4 0 R >>",
        &format!(
            "<< /Length {} >>\nstream\n{commands}endstream",
            commands.len()
        ),
        "<< /Type /Page /Parent 2 0 R /Resources << >> /MediaBox [0 0 100 200] /Contents 6 0 R >>",
        &format!("<< /Length {} >>\nstream\n{green}endstream", green.len()),
    ]
    .iter()
    .enumerate()
    {
        writeln!(xref, "{:010} 00000 n ", pdf.len()).unwrap();
        writeln!(pdf, "{} 0 obj\n{body}\nendobj", id + 1).unwrap();
    }
    let offset = pdf.len();
    writeln!(
        pdf,
        "{xref}trailer\n<< /Size 7 /Root 1 0 R >>\nstartxref\n{offset}\n%%EOF"
    )
    .unwrap();

    pdf.into_bytes()
}
// Production loads Windows.Data.Pdf only in --preview-guest. libtest owns
// main here, so run the exact test in a fresh harness instead. In particular,
// unloading the Intel graphics runtime alongside Explorer menu extensions
// can fail during process teardown even after all assertions have passed.
#[cfg(test)]
pub(in crate::desktop) fn pdf_test_parent() -> Result<bool> {
    const ROLE: &str = "FOLDARC_PDF_TEST_CHILD";
    let thread = std::thread::current();
    let name = thread.name().ok_or("missing PDF test name")?;
    if std::env::var(ROLE).as_deref() == Ok(name) {
        return Ok(false);
    }
    let output = std::process::Command::new(std::env::current_exe()?)
        .args(["--exact", name, "--test-threads=1", "--nocapture"])
        .env(ROLE, name)
        .output()?;
    let stdout = String::from_utf8_lossy(&output.stdout);
    if !output.status.success() || !stdout.contains("test result: ok. 1 passed;") {
        return Err(format!(
            "{name} child {}\n{stdout}\n{}",
            output.status,
            String::from_utf8_lossy(&output.stderr)
        )
        .into());
    }
    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn pages_and_limits() -> Result<()> {
        if pdf_test_parent()? {
            return Ok(());
        }
        let bytes = Arc::new(test_pdf());
        let cancel = Cancel::default();
        for (number, dimensions, color) in [
            (1, (1600, 800), [0, 0, 255, 255]),
            (2, (800, 1600), [0, 255, 0, 255]),
        ] {
            let Content::Image {
                w,
                h,
                pixels,
                pdf: Some(mut source),
            } = render_local(bytes.clone(), number, &cancel)?
            else {
                panic!()
            };
            assert_eq!((source.page, source.pages), (number, 2));
            assert!(Arc::ptr_eq(&source.bytes, &bytes));
            assert_eq!((w, h), dimensions);
            source.displayed -= Duration::from_secs(1);
            assert!(source.top_offset(0.1, 600.) < 0.);
            let limit = source.top_offset(1., 600.);
            assert!(limit > 0.);
            assert_eq!(source.wheel_target(0., limit, 1.), None);
            assert_eq!(source.wheel_target(0., limit, -1.), None);
            assert_eq!(
                source.wheel_target(limit, limit, 1.),
                (number == 2).then_some(1)
            );
            assert_eq!(
                source.wheel_target(-limit, limit, -1.),
                (number == 1).then_some(2)
            );
            source.turning = true;
            assert_eq!(source.wheel_target(0., 0., 1.), None);
            assert_eq!(source.wheel_target(0., 0., -1.), None);
            let i = pixels.len() / 2 + 2 * w as usize;
            assert_eq!(&pixels[i..i + 4], &color);
        }
        for page in [0, 3, u32::MAX] {
            assert!(render_local(bytes.clone(), page, &cancel).is_err());
        }
        assert!(render_local(Arc::new(b"%PDF-1.4\nbad".to_vec()), 1, &cancel).is_err());
        cancel.stop();
        assert!(render_local(bytes, 2, &cancel).is_err());
        Ok(())
    }
}
