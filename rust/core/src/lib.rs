//! Read-only directory views. IDs belong to one snapshot. The caller
//! supplies the result buffer, so two views share no mutable state.
#![forbid(unsafe_code)]

pub mod archive;
pub mod catalog;
mod containers;
pub mod formats;
pub mod locations;
mod name;
pub mod pack;
mod parallel;
mod phonetic;
mod rar;
pub mod search;
mod search_filter;
pub mod spanned;
mod stream;
pub mod templates;
pub mod volumes;

use name::by_type;
pub use name::{Search, natural};
use std::cmp::Ordering;

pub const DIRECTORY: u32 = 1 << 31;

/// Byte range in a shared buffer of leaf names. The high bit of length
/// marks a directory. No paths are opened and no host pointers are stored.
#[derive(Clone, Copy, Debug)]
pub struct Row {
    pub start: u32,
    pub length: u32,
    pub bytes: u64,
}

impl Row {
    fn directory(&self) -> bool {
        self.length & DIRECTORY != 0
    }

    fn range(&self) -> std::ops::Range<usize> {
        let start = self.start as usize;
        start..start.saturating_add((self.length & !DIRECTORY) as usize)
    }
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Sort {
    Modified,
    Packed,
    Ratio,
    Name,
    Size,
    Type,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Error {
    InvalidRow,
    InvalidText,
}

pub struct Snapshot<'a> {
    pub rows: &'a [Row],
    pub names: &'a [u8],
}

/// Only split wide orders. Each half owns distinct output slots, shares
/// immutable data and receives part of the caller's existing worker budget.
fn sort_ids(
    ids: &mut [usize],
    compare: impl Fn(&usize, &usize) -> Ordering + Sync + Copy,
    workers: usize,
) {
    if workers <= 1 || ids.len() < 16_384 {
        ids.sort_unstable_by(compare);
        return;
    }
    let mid = ids.len() / 2;
    let (left, _, right) = ids.select_nth_unstable_by(mid, compare);
    let parallel = std::thread::scope(|scope| {
        let helper = std::thread::Builder::new()
            .spawn_scoped(scope, || sort_ids(left, compare, workers / 2));
        if helper.is_err() {
            return false;
        }
        sort_ids(right, compare, workers - workers / 2);
        true
    });
    if !parallel {
        // Thread creation can fail under load. The median is already in place.
        left.sort_unstable_by(compare);
        right.sort_unstable_by(compare);
    }
}

impl Snapshot<'_> {
    /// None selects the entire snapshot. Otherwise candidates are the
    /// physical IDs of one directory, in any order. On success only read
    /// output[..count] if count fits. A larger count requests a retry.
    pub fn view(
        &self,
        candidates: Option<&[usize]>,
        sort: Sort,
        descending: bool,
        query: &str,
        output: &mut [usize],
        workers: usize,
    ) -> Result<usize, Error> {
        let mut search = (!query.is_empty()).then(|| Search::new(query));
        let mut count = 0;
        let n = candidates.map_or(self.rows.len(), <[usize]>::len);
        for i in 0..n {
            let id = candidates.map_or(i, |ids| ids[i]);
            let row = self.rows.get(id).ok_or(Error::InvalidRow)?;
            let leaf = self.names.get(row.range()).ok_or(Error::InvalidRow)?;
            if let Some(plan) = &mut search {
                if plan.excludes(leaf) {
                    continue;
                }
                let text = std::str::from_utf8(leaf).map_err(|_| Error::InvalidText)?;
                if !plan.matches_entry(text, "", "", row.directory(), Some(row.bytes), None) {
                    continue;
                }
            }
            if let Some(slot) = output.get_mut(count) {
                *slot = id;
            }
            count += 1;
        }
        if count <= output.len() {
            sort_ids(
                &mut output[..count],
                |&i, &j| self.compare(i, j, sort, descending),
                workers.clamp(1, 4),
            );
        }
        Ok(count)
    }

    fn compare(&self, i: usize, j: usize, sort: Sort, descending: bool) -> Ordering {
        let (left, right) = (&self.rows[i], &self.rows[j]);
        if left.directory() != right.directory() {
            return right.directory().cmp(&left.directory());
        }
        let (a, b) = (&self.names[left.range()], &self.names[right.range()]);
        let key = match sort {
            Sort::Size => left.bytes.cmp(&right.bytes),
            Sort::Type if !left.directory() => by_type(a, b),
            _ => Ordering::Equal,
        };
        let order = key.then_with(|| natural(a, b));
        let order = if descending { order.reverse() } else { order };
        // Repeated archive names keep their physical order either way.
        order.then_with(|| i.cmp(&j))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn independent_orders_and_sparse_ids() {
        let rows = [
            Row {
                start: 0,
                length: 2,
                bytes: 4,
            },
            Row {
                start: 2,
                length: 2 | DIRECTORY,
                bytes: 0,
            },
            Row {
                start: 4,
                length: 3,
                bytes: 1,
            },
            Row {
                start: 0,
                length: 2,
                bytes: 4,
            },
        ];
        let snapshot = Snapshot {
            rows: &rows,
            names: b"b2xxb10",
        };
        let children = [3, 2, 0];
        std::thread::scope(|scope| {
            let other = scope.spawn(|| {
                let mut ids = [0; 4];
                let n = snapshot
                    .view(None, Sort::Size, false, "", &mut ids, 1)
                    .unwrap();
                assert_eq!(n, 4);
                assert_eq!(ids, [1, 2, 0, 3]);
            });
            let mut ids = [0; 3];
            assert_eq!(
                snapshot.view(Some(&children), Sort::Name, true, "B", &mut ids, 1),
                Ok(3)
            );
            assert_eq!(ids, [2, 0, 3]);
            assert_eq!(
                snapshot.view(None, Sort::Name, false, "b2", &mut [], 1),
                Ok(2)
            );
            assert_eq!(
                snapshot.view(None, Sort::Name, true, "xx", &mut ids, 1),
                Ok(1)
            );
            assert_eq!(ids[0], 1);
            other.join().unwrap();
        });
        assert_eq!(children, [3, 2, 0]);
    }

    #[test]
    fn boundaries() {
        let rows = [Row {
            start: 0,
            length: 1,
            bytes: 1,
        }];
        let mut snapshot = Snapshot {
            rows: &rows,
            names: b"",
        };
        assert_eq!(
            snapshot.view(Some(&[]), Sort::Name, false, "", &mut [], 1),
            Ok(0)
        );
        assert_eq!(
            snapshot.view(None, Sort::Name, false, "", &mut [], 1),
            Err(Error::InvalidRow)
        );
        snapshot.names = &[255];
        assert_eq!(
            snapshot.view(None, Sort::Name, false, "x", &mut [], 1),
            Err(Error::InvalidText)
        );
        assert_eq!(
            snapshot.view(Some(&[1]), Sort::Name, false, "", &mut [], 1),
            Err(Error::InvalidRow)
        );
    }
}
