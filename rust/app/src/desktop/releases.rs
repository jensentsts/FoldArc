//! Keep the original stable notes separate from previews of the Rust app.
use super::*;
use serde::Deserialize;
use serde_json::json;
use std::sync::OnceLock;

type Localized = [String; 3];
#[derive(Deserialize)]
struct Entry {
    version: String,
    title: Localized,
    summary: Localized,
    sections: Vec<Section>,
}
#[derive(Deserialize)]
struct Section {
    topic: Localized,
    body: Localized,
}

fn entries(stable: bool) -> &'static [Entry] {
    static STABLE: OnceLock<Vec<Entry>> = OnceLock::new();
    static PREVIEWS: OnceLock<Vec<Entry>> = OnceLock::new();
    let (cell, source) = if stable {
        (&STABLE, include_str!("stable-releases.json"))
    } else {
        (&PREVIEWS, include_str!("preview-releases.json"))
    };
    cell.get_or_init(|| serde_json::from_str(source).expect("invalid embedded release notes"))
}

pub(super) fn count(stable: bool) -> usize {
    entries(stable).len()
}

impl Window {
    pub(super) fn show_release(&mut self, index: usize) -> Result<()> {
        let lang = self.locale();
        let mut data = layout::about();
        let list = |stable| {
            entries(stable)
                .iter()
                .map(|entry| json!({"Version":entry.version, "Summary":entry.summary[lang]}))
                .collect::<Vec<_>>()
        };
        data["Changes"] = Value::Array(list(false));
        data["Stable"] = Value::Array(list(true));
        if let Some(id) = index.checked_sub(1) {
            let entry = entries(false)
                .iter()
                .chain(entries(true))
                .nth(id)
                .ok_or("版本记录不存在")?;
            data["Release"] = json!(format!("{}  ·  {}", entry.version, entry.title[lang]));
            data["Sections"] = Value::Array(
                entry
                    .sections
                    .iter()
                    .map(|item| json!({"Topic":item.topic[lang], "Body":item.body[lang]}))
                    .collect(),
            );
        }
        self.ui.set(c"about", &data)?;
        self.release_detail = index != 0;
        if self.release_detail {
            self.ui.paint();
            unsafe {
                (self.ui.api.debug_scroll_set)(self.ui.find(c"releaseScroll"), 0.);
            }
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn release_notes_match_the_binary_and_have_translated_details() {
        assert_eq!(entries(false)[0].version, foldarc::VERSION);
        assert_eq!(entries(true)[0].version, "1.6.2");
        let mut versions = std::collections::HashSet::new();
        for entry in entries(false).iter().chain(entries(true)) {
            assert!(versions.insert(&entry.version));
            assert!(!entry.sections.is_empty());
            assert!(
                entry
                    .title
                    .iter()
                    .chain(&entry.summary)
                    .all(|s| !s.is_empty())
            );
            for item in &entry.sections {
                assert!(item.topic.iter().chain(&item.body).all(|s| !s.is_empty()));
            }
        }
    }
}
