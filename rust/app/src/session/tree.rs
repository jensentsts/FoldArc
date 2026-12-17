//! The sidebar has its own order and page size, independent of list sorting/search.
use super::*;
use std::collections::HashMap;
use std::sync::Weak;

pub const PAGE: usize = 120;
// The UI instantiates the whole tree. Bound its size even after repeated clicks.
pub const MAX_ROWS: usize = 2040;

pub fn window(len: usize, focus: Option<usize>, limit: usize) -> std::ops::Range<usize> {
    let count = len.min(limit.max(usize::from(focus.is_some())));
    let start = focus
        .unwrap_or_default()
        .saturating_sub(count / 2)
        .min(len - count);
    start..start + count
}

#[derive(Default)]
pub(super) struct Folders {
    source: Weak<Catalog>,
    dirs: HashMap<usize, Arc<Vec<usize>>>,
    local: Option<Arc<Vec<PathBuf>>>,
}

impl Book {
    fn folder_cache(&self) -> std::sync::MutexGuard<'_, Folders> {
        let mut cache = self.folders.lock().unwrap_or_else(|e| e.into_inner());
        if !cache.source.ptr_eq(&Arc::downgrade(&self.index)) {
            *cache = Folders {
                source: Arc::downgrade(&self.index),
                ..Default::default()
            };
        }
        cache
    }

    pub(super) fn directories(&self, parent: usize) -> Arc<Vec<usize>> {
        self.folder_cache()
            .dirs
            .entry(parent)
            .or_insert_with(|| {
                let mut dirs: Vec<_> = self
                    .index
                    .children(parent)
                    .iter()
                    .copied()
                    .filter(|&id| self.index.is_dir(id))
                    .collect();
                dirs.sort_unstable_by(|&a, &b| {
                    foldarc_core::natural(
                        self.index.name(a).as_bytes(),
                        self.index.name(b).as_bytes(),
                    )
                });
                Arc::new(dirs)
            })
            .clone()
    }

    pub(super) fn local_children(&self) -> Arc<Vec<PathBuf>> {
        let dirs = self.directories(ROOT);
        let mut cache = self.folder_cache();
        cache
            .local
            .get_or_insert_with(|| {
                Arc::new(
                    dirs.iter()
                        .take(100_000)
                        .map(|&id| self.index.location.join(self.index.name(id)))
                        .collect(),
                )
            })
            .clone()
    }
}
