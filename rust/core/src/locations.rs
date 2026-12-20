//! A provider gives the matcher *display metadata*, never an access token.
//! Cursor positions, security-scoped URLs, bookmarks, shell parsing names and
//! Android document IDs stay in their host. Matching cannot open a resource.
use crate::Search;

#[derive(Default)]
pub struct Entry<'a> {
    pub name: &'a str,
    /// User-visible path, if any. No content:// or private provider IDs.
    pub display_path: &'a str,
    pub details: &'a str,
    pub directory: bool,
    pub size: Option<u64>,
    /// Seconds since the Unix epoch. Missing metadata must stay unknown.
    pub modified: Option<u64>,
}

impl Entry<'_> {
    /// None means filtered out. An empty list means an accepted item with
    /// no name highlight (e.g. selected by size or type alone).
    pub fn match_name(&self, query: &mut Search) -> Option<Vec<usize>> {
        if self.name.is_empty()
            || self.name.contains('\0')
            || query.uses_path() && self.display_path.is_empty()
            || !query.matches_entry(
                self.name,
                self.display_path,
                self.details,
                self.directory,
                self.size,
                self.modified,
            )
        {
            return None;
        }
        Some(query.highlights(self.name, false))
    }
}

#[test]
fn same_names_for_tree_uris_and_directories() {
    let tests: serde_json::Value =
        serde_json::from_str(include_str!("../../../src/platform/name-cases.json")).unwrap();
    for case in tests.as_array().unwrap() {
        let row = Entry {
            name: case[1].as_str().unwrap(),
            directory: case[2].as_bool().unwrap(),
            ..Entry::default()
        };
        let result = row.match_name(&mut Search::new(case[0].as_str().unwrap()));
        assert_eq!(serde_json::json!(result), case[3], "{case}");
    }
}
