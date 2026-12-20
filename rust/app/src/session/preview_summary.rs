//! Additional preview metadata derived exclusively from the open catalog.
//! Never walk local folders or read the payload in order to populate a header.
use super::{Format, ROOT, Session};
use serde_json::{Value, json};
use std::path::Path;

impl Session {
    pub fn preview_summary(&self, v: &mut Value) {
        let Some(book) = self.active() else { return };
        let c = &book.index;
        let local = c.format == Format::Folder;
        if book.selected.len() > 1 {
            v["previewInfo"] = json!("批量选择");
            if local && book.selected.iter().any(|&id| c.is_dir(id)) {
                v["pairs"] = json!([]);
            } else if !local {
                v["pairs"][0]["label"] = json!("解压后");
            }
            let mut lines: Vec<_> = book
                .order
                .iter()
                .copied()
                .filter(|id| book.selected.contains(id))
                .take(18)
                .map(|id| c.name(id).to_owned())
                .collect();
            if book.selected.len() > lines.len() {
                lines.push(format!("还有 {} 项", book.selected.len() - lines.len()));
            }
            v["previewLines"] = json!(lines);
            return;
        }
        if let Ok(id) = book.selected_one() {
            if !c.is_dir(id) {
                v["previewArt"] = json!("file");
                let ext = Path::new(c.name(id))
                    .extension()
                    .and_then(|s| s.to_str())
                    .unwrap_or_default()
                    .to_ascii_lowercase();
                if matches!(ext.as_str(), "exe" | "dll" | "msi" | "lnk" | "sys") {
                    v["previewHeading"] = json!("详细信息");
                    v["pairs"] = json!([{"label":"类型","value":ext.to_uppercase()},
                        {"label":"大小","value":v["previewSize"]}]);
                    if local && book.listing.is_none() {
                        v["previewLines"] = json!([c.location]);
                    }
                }
                return;
            }
            if local || v["draft"] == true {
                v["previewArt"] = json!("folder");
                if let Some(listing) = &book.listing {
                    if listing
                        .list
                        .get(id)
                        .is_some_and(|entry| entry.is_reference())
                    {
                        v["previewFooter"] = json!("双击打开原文件夹");
                        v["pairs"] = json!([]);
                    } else {
                        v["previewInfo"] = json!("文件夹");
                        v["previewFooter"] = json!("双击打开文件夹");
                    }
                    return;
                }
                v["previewInfo"] = json!("文件夹");
                v["previewFooter"] = json!("双击打开文件夹");
                v["pairs"] = json!([]);
                return;
            }
        } else if let Some(shelf) = &book.listing {
            if shelf.spec.history() {
                v["previewInfo"] = json!("按日期、类型或内容查找");
                v["previewFooter"] = json!("单选后按 Ctrl+C 还原");
            } else {
                v["previewFooter"] = json!("拖入文件或按 Ctrl+V 放入");
            }
            return;
        } else if !book.query.is_empty() {
            v["previewInfo"] = v["summary"].clone();
            if local {
                v["previewArt"] = json!("location");
            } else if v["saved"] == true {
                v["previewArt"] = json!("archive");
            }
            return;
        } else if local {
            v["previewInfo"] = json!(format!(
                "本地文件  ·  {}",
                v["description"].as_str().unwrap_or_default()
            ));
            v["previewArt"] = json!("location");
            return;
        } else if book.dir == ROOT {
            if v["saved"] == true {
                v["previewArt"] = json!("archive");
                if !c.is_empty() && book.query.is_empty() {
                    v["previewSection"] = json!("智能解压");
                    let (name, note) = c.smart_preview();
                    v["previewLines"] = json!([name]);
                    v["previewFooter"] = json!(note);
                }
            } else {
                v["previewInfo"] = json!(format!("待压缩  ·  {} 个来源", book.order.len()));
            }
            return;
        }
        let dir = book.selected_one().unwrap_or(book.dir);
        v["previewInfo"] = json!("文件夹");
        if !book.selected.is_empty() {
            v["previewFooter"] = json!("双击打开文件夹");
        }
        // Reuse indexed subtrees, including implicit ZIP folders. Bound work on
        // huge archives and retain the precomputed size if counting is costly.
        let mut folders = 0usize;
        let mut files = 0usize;
        let mut stack = vec![dir];
        while let Some(parent) = stack.pop() {
            if files + folders + c.children(parent).len() > 65536 {
                v["pairs"] = json!([{"label":"解压后","value":v["previewSize"]}]);
                return;
            }
            for &id in c.children(parent) {
                if c.is_dir(id) {
                    stack.push(id);
                    folders += 1;
                } else {
                    files += 1;
                }
            }
        }
        v["pairs"] = json!([{"label":"文件","value":files.to_string()},
            {"label":"文件夹","value":folders.to_string()},
            {"label":"解压后","value":v["previewSize"]}]);
    }
}
