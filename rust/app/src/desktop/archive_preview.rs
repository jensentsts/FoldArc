//! Panel-local navigation. Never forward an outline ID to the main file list.
use super::{Command, Content, Preview, Result, Value, Window, layout};
use foldarc_core::{
    archive::outline::{Entry, Index},
    catalog::{Cancel, Format},
    formats::suffix,
};
use serde_json::json;
use std::{
    path::Path,
    sync::atomic::{AtomicU64, Ordering},
    time::{Duration, Instant},
};

const PAGE: usize = 48;
const FIRST: usize = 6;
const EMBEDDED_LIMIT: usize = 12 << 20;
static SERIAL: AtomicU64 = AtomicU64::new(1);

pub(super) struct Outline {
    index: Index,
    folder: usize,
    page: usize,
    picked: Option<usize>,
    usage: bool,
    serial: u64,
}

fn kind(path: &Path) -> Option<Format> {
    let format = Format::from_path(path)?;
    match format {
        // Keep document packages in their own viewers, even when a provider
        // is turned off. Only package-like ZIP extensions get a listing.
        Format::Zip
            if !matches!(
                suffix(path)?.as_str(),
                "zip"
                    | "zipx"
                    | "cbz"
                    | "jar"
                    | "war"
                    | "ear"
                    | "apk"
                    | "apks"
                    | "xapk"
                    | "aab"
                    | "ipa"
                    | "nupkg"
                    | "whl"
            ) =>
        {
            None
        }
        Format::Single(_) | Format::Draft | Format::Folder => None,
        _ => Some(format),
    }
}

pub(super) fn inspect(preview: &Preview, cancel: &Cancel) -> Option<Content> {
    let format = kind(Path::new(preview.filename()))?;
    let result = if let Some(path) = preview.local_archive_path() {
        Index::open(&path, format, cancel)
    } else if preview.size() <= EMBEDDED_LIMIT as u64 {
        preview
            .prefix(EMBEDDED_LIMIT, cancel)
            .and_then(|bytes| Index::from_bytes(bytes, format, cancel))
    } else {
        return Some(Content::Note("双击打开压缩包".into()));
    };
    Some(match result {
        Ok(index) => Content::Outline(Box::new(Outline::new(index))),
        Err(_) => Content::Note("无法预览目录，请双击打开压缩包".into()),
    })
}

fn icon(node: &Entry) -> &'static str {
    if node.directory {
        return "dir";
    }
    let path = Path::new(&node.name);
    if kind(path).is_some() {
        return "archive";
    }
    match path
        .extension()
        .and_then(|s| s.to_str())
        .unwrap_or_default()
        .to_ascii_lowercase()
        .as_str()
    {
        "exe" | "msi" | "app" | "dll" => "app",
        "jpg" | "jpeg" | "png" | "bmp" | "webp" | "ico" | "svg" | "tif" | "tiff" | "gif"
        | "avif" => "image",
        "txt" | "md" | "yaml" | "json" | "xml" | "html" | "ini" | "log" | "docx" | "doc"
        | "rtf" | "odt" | "pdf" => "text",
        "mp3" | "mp4" | "mov" | "m4a" | "wav" | "avi" | "ogg" | "flac" | "mkv" | "webm" => "play",
        "xls" | "xlsx" | "xlsm" | "ods" | "csv" => "sheet",
        "ppt" | "pptx" | "odp" => "slide",
        _ => "file",
    }
}

fn size(bytes: u64) -> String {
    if bytes < 1024 {
        return format!("{bytes} B");
    }
    let mut value = bytes as f64;
    for unit in ["KiB", "MiB", "GiB", "TiB", "PiB", "EiB"] {
        value /= 1024.;
        if value < 1024. {
            return format!("{value:.1} {unit}");
        }
    }
    format!("{bytes} B")
}

fn shorten(name: &str, count: usize) -> String {
    let Some((end, _)) = name.char_indices().nth(count) else {
        return name.to_owned();
    };
    format!("{}…", &name[..end])
}

impl Outline {
    fn new(index: Index) -> Self {
        Self {
            index,
            folder: 0,
            page: 0,
            picked: None,
            usage: false,
            serial: SERIAL.fetch_add(1, Ordering::Relaxed),
        }
    }
    fn visible(&self) -> &[usize] {
        let ids = self.index.entries[self.folder].children(self.usage);
        let start = self.page * PAGE;
        &ids[start..ids.len().min(start + PAGE)]
    }
    fn navigate(&mut self, id: usize, serial: &str) -> bool {
        if serial.parse::<u64>().ok() != Some(self.serial) {
            return false;
        }
        let nodes = &self.index.entries;
        match id {
            1 if self.folder != 0 => {
                let parent = nodes[self.folder].parent;
                self.page = nodes[parent]
                    .children(self.usage)
                    .iter()
                    .position(|&i| i == self.folder)
                    .unwrap_or_default()
                    / PAGE;
                self.folder = parent;
            }
            2 => {
                self.folder = 0;
                self.page = 0;
            }
            3 if self.page > 0 => self.page -= 1,
            4 if (self.page + 1) * PAGE < nodes[self.folder].children(self.usage).len() => {
                self.page += 1
            }
            5 => {
                self.usage = !self.usage;
                self.page = 0;
            }
            FIRST.. if self.visible().contains(&(id - FIRST)) => {
                let member = id - FIRST;
                if !nodes[member].directory {
                    self.picked = (self.picked != Some(member)).then_some(member);
                    return true;
                }
                self.folder = member;
                self.page = 0;
            }
            _ => return false,
        }
        self.picked = None;
        self.serial = SERIAL.fetch_add(1, Ordering::Relaxed);
        true
    }
    fn view(&self) -> Value {
        let nodes = &self.index.entries;
        let total = nodes[self.folder].bytes;
        let count = nodes[self.folder].children(self.usage).len();
        let mut parts = Vec::new();
        let mut dir = self.folder;
        while dir > 0 {
            parts.push(nodes[dir].name.as_str());
            dir = nodes[dir].parent;
        }
        parts.reverse();
        let path = format!("/{}", parts.join(" / "));
        let rows:Vec<_>=self.visible().iter().map(|&id| {
            let n=&nodes[id];
            let amount=if !n.directory||self.usage {size(n.bytes)}else{String::new()};
            let mut fraction=0.;
            let mut share=String::new();
            if self.usage && total>0 {
                fraction=n.bytes as f64/total as f64;
                share=if n.bytes>0 && fraction<0.001 {"<0.1%".to_string()} else {format!("{:.1}%",fraction*100.)};
            }
            json!({"ID":id+FIRST,"Icon":icon(n),"Name":shorten(&n.name,100),"Size":amount,"Share":share,"Fraction":fraction})
        }).collect();
        let mut output = json!({"Dir":self.folder,"BySize":self.usage,"Total":size(total),"Count": count,"Page":self.page+1,
            "Pages":count.div_ceil(PAGE).max(1),"Path":path,"Rows":rows,"Picked":-1,"Title":"","Detail":"","Date":"","Serial":self.serial.to_string()});
        if let Some(id) = self.picked {
            let n = &nodes[id];
            output["Picked"] = json!(id + FIRST);
            output["Title"] = json!(shorten(&n.name, 120));
            let mut detail = size(n.bytes);
            if let Some(packed) = n.packed {
                detail.push_str("  →  ");
                detail.push_str(&size(packed));
            }
            output["Detail"] = json!(detail);
            if let Some(d) = n.local_date {
                output["Date"] = json!(format!(
                    "{:04}-{:02}-{:02} {:02}:{:02}",
                    d.year(),
                    d.month(),
                    d.day(),
                    d.hour(),
                    d.minute()
                ));
            } else if let Some(seconds) = n.modified {
                output["Date"] = json!(layout::modified(seconds));
            }
        }
        output
    }
}

impl Window {
    pub(super) fn show_outline(&self) -> Result<()> {
        let Some(outline) = &self.outline else {
            return Ok(());
        };
        self.ui.set(c"outline", &outline.view())?;
        self.ui.set(c"preview", &"archive")?;
        if outline.index.partial {
            self.ui.set(c"note", &"仅显示部分目录，双击打开压缩包")?;
        }
        Ok(())
    }

    pub(super) fn browse_outline(&mut self, id: usize, serial: &str) -> Result<()> {
        if self.settings || !self.peek {
            return Ok(());
        }
        let Some(outline) = &mut self.outline else {
            return Ok(());
        };
        let previous = outline.serial;
        if outline.navigate(id, serial) {
            self.ui.set(c"outline", &outline.view())?;
            if previous != outline.serial {
                let scroll = self.ui.find(c"zipScroll");
                if scroll != 0 {
                    unsafe {
                        (self.ui.api.debug_scroll_set)(scroll, 0.);
                    }
                }
            }
            self.ui.paint();
        }
        Ok(())
    }

    pub(super) fn verify_outline(&mut self, out: &Path) -> Result<()> {
        let folder = out.join("预览示例");
        std::fs::create_dir(&folder)?;
        std::fs::copy(out.join("Sample.zip"), folder.join("Sample.zip"))?;
        self.command(Command::open(vec![folder]))?;
        self.wait_ready()?;
        let id = self.view["rows"]
            .as_array()
            .and_then(|rows| rows.iter().find(|row| row["name"] == "Sample.zip"))
            .and_then(|row| row["id"].as_u64())
            .ok_or("示例 ZIP 未列出")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        let start = Instant::now();
        while self.outline.is_none() {
            self.wait_ready()?;
            if start.elapsed() > Duration::from_secs(4) {
                return Err("未能在预览栏读取示例 ZIP".into());
            }
            std::thread::sleep(Duration::from_millis(5));
        }
        self.shot(out, "outline")?;
        self.click(c"zipItem", false)?;
        if self.outline.as_ref().is_none_or(|o| o.folder == 0) {
            return Err("预览栏未进入 ZIP 文件夹".into());
        }
        self.click(c"zipUp", false)?;
        self.click(c"zipUsage", false)?;
        if self
            .outline
            .as_ref()
            .is_none_or(|o| o.folder != 0 || !o.usage)
            || !self.is("local")
        {
            return Err("预览栏未独立切换占用视图".into());
        }
        self.shot(out, "outline-size")
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Cursor, Write};
    use zip::write::SimpleFileOptions;

    #[test]
    fn preview_and_document_dispatch_stay_separate() {
        for name in [
            "note.docx",
            "sheet.xlsx",
            "book.epub",
            "file.odt",
            "image.png",
        ] {
            assert!(kind(Path::new(name)).is_none());
        }
        assert_eq!(kind(Path::new("交付.ZIP")), Some(Format::Zip));
        assert_eq!(kind(Path::new("资料.7z")), Some(Format::SevenZip));
    }

    #[test]
    fn preview_navigation_ignores_stale_and_offscreen_ids() -> Result<()> {
        let mut writer = zip::ZipWriter::new(Cursor::new(Vec::new()));
        for id in 0..=PAGE {
            writer.start_file(format!("项目{id}/file.txt"), SimpleFileOptions::default())?;
            writer.write_all(b"note")?;
        }
        let bytes = writer.finish()?.into_inner();
        let mut outline = Outline::new(Index::from_bytes(bytes, Format::Zip, &Cancel::default())?);
        let token = outline.serial.to_string();
        let folder = outline.index.entries[0].children(false)[PAGE];
        assert_eq!(outline.view()["Pages"], 2);
        assert!(!outline.navigate(folder + FIRST, &token));
        assert!(outline.navigate(4, &token));
        assert!(!outline.navigate(3, &token));
        assert_eq!(outline.visible(), [folder]);
        assert!(outline.navigate(folder + FIRST, &outline.serial.to_string()));
        let file = outline.visible()[0];
        assert!(outline.navigate(file + FIRST, &outline.serial.to_string()));
        assert_eq!(outline.view()["Title"], "file.txt");
        assert!(outline.navigate(1, &outline.serial.to_string()));
        assert!(outline.picked.is_none());
        assert_eq!(outline.page, 1);
        assert!(outline.navigate(5, &outline.serial.to_string()));
        assert!(outline.usage);
        assert_eq!(outline.page, 0);
        Ok(())
    }
}
