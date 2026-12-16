//! Local files and archive members use the same blank documents.
//! The OOXML parts are from FoldArc 1.6.2's embedded templates.
use std::path::Path;
pub fn contents(name: &str) -> &'static [u8] {
    let ext = Path::new(name)
        .extension()
        .and_then(|e| e.to_str())
        .unwrap_or_default();
    match ext.to_ascii_lowercase().as_str(){
 "zip"=>b"PK\x05\x06\0\0\0\0\0\0\0\0\0\0\0\0\0\0\0\0\0\0",
 "docx"=>include_bytes!("../templates/blank.docx"),
 "xlsx"=>include_bytes!("../templates/blank.xlsx"),
 "pptx"=>include_bytes!("../templates/blank.pptx"),
 "json"=>b"{}\n",
 "html"|"htm"=>b"<!doctype html>\n<html>\n<head>\n  <meta charset=\"utf-8\">\n  <title></title>\n</head>\n<body>\n\n</body>\n</html>\n",
 _=>b"",
 }
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn office_templates() {
        for (name, entry) in [
            ("新文档.docx", "word/document.xml"),
            ("工作簿.XLSX", "xl/worksheets/sheet1.xml"),
            ("演示.pptx", "ppt/slides/slide1.xml"),
        ] {
            let mut doc = zip::ZipArchive::new(std::io::Cursor::new(contents(name))).unwrap();
            for part in ["[Content_Types].xml", "_rels/.rels", entry] {
                assert!(doc.by_name(part).unwrap().size() > 0)
            }
        }
    }
}
