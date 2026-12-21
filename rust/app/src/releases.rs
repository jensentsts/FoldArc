//! One offline release history shared by Core UI and the native Qt host.
use serde::Deserialize;
use serde_json::{Value, json};
use std::sync::OnceLock;

type Localized = [String; 3];

#[derive(Deserialize)]
pub(crate) struct Entry {
    #[serde(flatten)]
    note: Note,
    #[serde(default)]
    builds: Vec<Build>,
}

#[derive(Deserialize)]
struct Build {
    date: String,
    commit: String,
    #[serde(flatten)]
    note: Note,
}

#[derive(Deserialize)]
struct Note {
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

pub(crate) fn entries() -> &'static [Entry] {
    static HISTORY: OnceLock<Vec<Entry>> = OnceLock::new();
    HISTORY.get_or_init(|| {
        serde_json::from_str(include_str!("releases.json")).expect("invalid embedded release notes")
    })
}

impl Note {
    fn heading(&self, lang: usize) -> String {
        format!("{} · {}", self.version, self.title[lang])
    }
}

impl Entry {
    pub(crate) fn version(&self) -> &str {
        &self.note.version
    }

    pub(crate) fn summary(&self, lang: usize) -> Value {
        json!({"Version": self.version(), "Summary": self.note.summary[lang]})
    }

    #[cfg(windows)]
    pub(crate) fn has_builds(&self) -> bool {
        !self.builds.is_empty()
    }

    pub(crate) fn add_detail(&self, lang: usize, page: &mut Value) {
        let mut sections: Vec<_> = self
            .note
            .sections
            .iter()
            .map(|item| json!({"Topic":item.topic[lang], "Body":item.body[lang]}))
            .collect();
        for build in &self.builds {
            let note = &build.note;
            let mut lines = vec![note.summary[lang].clone()];
            lines.extend(
                note.sections
                    .iter()
                    .map(|s| format!("{}\n{}", s.topic[lang], s.body[lang])),
            );
            lines.push(format!(
                "{} · {}",
                build.date,
                build.commit.chars().take(7).collect::<String>()
            ));
            sections.push(json!({"Topic":note.heading(lang), "Body":lines.join("\n\n")}));
        }
        page["Release"] = Value::String(self.note.heading(lang));
        page["Sections"] = Value::Array(sections);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn verify(note: &Note) {
        assert!(!note.sections.is_empty());
        for field in [&note.title, &note.summary]
            .into_iter()
            .chain(note.sections.iter().flat_map(|s| [&s.topic, &s.body]))
        {
            assert!(
                field.iter().all(|s| !s.trim().is_empty()),
                "{}",
                note.version
            );
        }
    }

    #[test]
    fn history_matches_the_binary_and_is_in_descending_order() {
        assert_eq!(entries()[0].note.version, foldarc::VERSION);
        let mut previous = None;
        for entry in entries() {
            verify(&entry.note);
            let parts: Vec<_> = entry
                .note
                .version
                .split('.')
                .map(|s| s.parse::<u32>().unwrap())
                .collect();
            assert_eq!(parts.len(), 3);
            assert!(previous.as_ref().is_none_or(|v| v > &parts));
            previous = Some(parts);
            for lang in 0..3 {
                assert_eq!(entry.summary(lang)["Summary"], entry.note.summary[lang]);
                let mut detail = entry.summary(lang);
                entry.add_detail(lang, &mut detail);
                assert_eq!(
                    detail["Sections"].as_array().unwrap().len(),
                    entry.note.sections.len() + entry.builds.len()
                );
            }
        }
    }

    #[test]
    fn rust_previews_belong_to_their_original_release() {
        let entry = entries()
            .iter()
            .find(|e| e.note.version == "1.6.2")
            .unwrap();
        assert_eq!(entry.builds.len(), 15);
        let mut commits = std::collections::HashSet::new();
        for (i, build) in entry.builds.iter().enumerate() {
            verify(&build.note);
            assert_eq!(build.note.version, format!("1.6.2-rust.{}", 15 - i));
            assert!(matches!(build.date.as_str(), "2026-12-16" | "2026-12-17"));
            assert_eq!(build.commit.len(), 40);
            assert!(build.commit.bytes().all(|b| b.is_ascii_hexdigit()));
            assert!(commits.insert(&build.commit));
        }
        for lang in 0..3 {
            let mut detail = entry.summary(lang);
            entry.add_detail(lang, &mut detail);
            for (i, build) in entry.builds.iter().enumerate() {
                let row = &detail["Sections"][entry.note.sections.len() + i];
                assert_eq!(row["Topic"], build.note.heading(lang));
                let body = row["Body"].as_str().unwrap();
                assert!(body.contains(&build.date) && body.contains(&build.commit[..7]));
                for s in &build.note.sections {
                    assert!(body.contains(&s.body[lang]));
                }
            }
        }
    }
}
