//! Windows PDF first-page preview. All streams stay in memory on the preview worker.
use super::{Content, rgba};
use foldarc_core::catalog::{Cancel, Result};
use std::io::Cursor;
use std::time::{Duration, Instant};
use windows::Data::Pdf::{PdfDocument, PdfPageRenderOptions};
use windows::Storage::Streams::{DataReader, DataWriter, InMemoryRandomAccessStream};
use windows::Win32::System::WinRT::{RO_INIT_MULTITHREADED, RoInitialize, RoUninitialize};

pub(super) const LIMIT: usize = 32 << 20;
const EDGE: u32 = 1600;

struct Apartment;
impl Drop for Apartment {
    fn drop(&mut self) {
        // SAFETY: paired with a successful RoInitialize on this same worker.
        unsafe { RoUninitialize() }
    }
}

pub(super) fn render(bytes: &[u8], cancel: &Cancel) -> Result<Content> {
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
    writer.WriteBytes(bytes)?;
    if wait!(writer.StoreAsync()) as usize != bytes.len() {
        return Err("PDF 输入不完整".into());
    }
    input.Seek(0)?;
    let document = wait!(PdfDocument::LoadFromStreamAsync(&input));
    let page = document.GetPage(0)?;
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
    Ok(rgba(pixels.into_raw(), w, h))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fmt::Write;

    #[test]
    fn first_page_pixels() -> Result<()> {
        let mut pdf = String::from("%PDF-1.4\n");
        let mut xref = String::from("xref\n0 5\n0000000000 65535 f \n");
        let commands = "1 0 0 rg 0 0 200 100 re f\n";
        for (id, body) in [
            "<< /Type /Catalog /Pages 2 0 R >>",
            "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
            "<< /Type /Page /Parent 2 0 R /Resources << >> /MediaBox [0 0 200 100] /Contents 4 0 R >>",
            &format!("<< /Length {} >>\nstream\n{commands}endstream",commands.len()),
        ].iter().enumerate() {
            writeln!(xref, "{:010} 00000 n ", pdf.len())?;
            writeln!(pdf, "{} 0 obj\n{body}\nendobj",id+1)?;
        }
        let offset = pdf.len();
        writeln!(
            pdf,
            "{xref}trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n{offset}\n%%EOF"
        )?;
        let Content::Image { w, h, pixels } = render(pdf.as_bytes(), &Cancel::default())? else {
            panic!()
        };
        assert_eq!((w, h), (1600, 800));
        let i = pixels.len() / 2 + 4 * 800;
        assert_eq!(&pixels[i..i + 4], &[0, 0, 255, 255]);
        Ok(())
    }

    #[test]
    fn invalid_and_cancelled() {
        let stop = Cancel::default();
        assert!(render(b"%PDF-1.4\nbad", &stop).is_err());
        stop.stop();
        assert!(render(b"%PDF-1.4\n", &stop).is_err());
    }
}
