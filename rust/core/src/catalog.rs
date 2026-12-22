//! A directory and an archive share this immutable listing. Navigation, selection
//! and sort order belong to a view. Multiple panes may keep the same Arc<Catalog>.
use crate::{DIRECTORY, Row, Snapshot, Sort, archive};
use std::collections::HashMap;
use std::fs;
use std::io;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, AtomicU64, AtomicUsize, Ordering};
use std::time::{SystemTime, UNIX_EPOCH};

pub type Result<T> = std::result::Result<T, Box<dyn std::error::Error + Send + Sync>>;
pub const ROOT: usize = usize::MAX;
pub const MAX_ITEMS: usize = 1_000_000;
const MAX_NAMES: usize = 128 << 20;

#[derive(Clone, Default, Debug)]
pub struct Cancel {
    state: Arc<TaskState>,
    segment: Option<(usize, usize)>,
    bytes: Option<Arc<ByteCount>>,
}

#[derive(Debug)]
struct ByteCount {
    read: AtomicU64,
    total: u64,
}

#[derive(Default, Debug)]
struct TaskState {
    stopped: AtomicBool,
    // Zero means a total has not been reported. Keep this independent of
    // cancellation so the UI can sample without blocking the worker.
    progress: AtomicUsize,
}

impl Cancel {
    /// Share cancellation and reserve one portion of the parent progress bar.
    pub fn segment(&self, index: usize, count: usize) -> Self {
        let count = count.max(1);
        let (start, parts) = self.segment.unwrap_or((0, 1));
        let segment = parts
            .checked_mul(count)
            .map(|total| (start * count + index.min(count - 1), total))
            .or(self.segment);
        Self {
            state: self.state.clone(),
            segment,
            bytes: None,
        }
    }

    fn progress_value(&self, percent: usize) -> usize {
        let (index, count) = self.segment.unwrap_or((0, 1));
        1 + ((index as u128 * 100 + percent as u128) / count as u128) as usize
    }

    pub fn report(&self, done: usize, total: usize) {
        if total != 0 && self.bytes.is_none() {
            let value = (done.min(total) as u128 * 100 / total as u128) as usize;
            self.state
                .progress
                .store(self.progress_value(value), Ordering::Relaxed);
        }
    }

    /// Count only the input consumed by the encoder. Probes and separately
    /// compressed ZIP batches must never reset or double-count progress.
    pub(crate) fn counting_bytes(&self, total: u64) -> Self {
        self.report(0, 1);
        let mut task = self.clone();
        task.bytes = (total != 0).then(|| {
            Arc::new(ByteCount {
                read: AtomicU64::new(0),
                total,
            })
        });
        task
    }

    pub(crate) fn advance_bytes(&self, amount: usize) {
        if let Some(bytes) = &self.bytes {
            let n = amount as u64;
            let done = bytes.read.fetch_add(n, Ordering::Relaxed).saturating_add(n);
            // Parallel readers can publish out of order. Reserve 100% for
            // the caller after finalization, sync and atomic publication.
            let percent = (done as u128 * 100 / bytes.total as u128).min(99) as usize;
            self.state
                .progress
                .fetch_max(self.progress_value(percent), Ordering::Relaxed);
        }
    }

    pub fn percent(&self) -> Option<usize> {
        self.state.progress.load(Ordering::Relaxed).checked_sub(1)
    }

    pub fn stop(&self) {
        self.state.stopped.store(true, Ordering::Release);
    }

    pub fn stopped(&self) -> bool {
        self.state.stopped.load(Ordering::Acquire)
    }
    pub fn check(&self) -> Result<()> {
        if self.stopped() {
            return Err(io::Error::new(io::ErrorKind::Interrupted, "操作已取消").into());
        }
        Ok(())
    }
}

pub use crate::formats::Format;

#[derive(Debug, Copy, Clone, Eq, PartialEq)]
pub struct Stamp {
    pub size: u64,
    pub modified: Option<SystemTime>,
}

impl Stamp {
    pub fn read(path: &Path) -> io::Result<Self> {
        Ok(Self::from_metadata(&fs::metadata(path)?))
    }

    pub(crate) fn from_metadata(meta: &fs::Metadata) -> Self {
        Self {
            size: meta.len(),
            modified: meta.modified().ok(),
        }
    }
}

#[derive(Clone, Copy, Debug)]
pub struct Info {
    pub parent: usize,
    /// Position in the original stream, independent of the tree and sort order.
    pub ordinal: usize,
    pub packed: Option<u64>,
    pub modified: Option<u64>,
    pub encrypted: bool,
}

#[derive(Debug)]
pub struct Catalog {
    mount_only: bool,
    pub(crate) volumes: Option<crate::volumes::Backing>,
    pub location: PathBuf,
    pub format: Format,
    pub stamp: Stamp,
    names: Vec<u8>,
    rows: Vec<Row>,
    info: Vec<Info>,
    children: HashMap<usize, Vec<usize>>,
    pub total: u64,
}

impl Catalog {
    /// Paths published on disk, in volume order. Never expose the private joined file.
    pub fn source_files(&self) -> Vec<PathBuf> {
        match &self.volumes {
            Some(v) if !v.sources.is_empty() => {
                v.sources.iter().map(|(path, _)| path.clone()).collect()
            }
            _ => vec![self.location.clone()],
        }
    }

    /// All parts identify the same archive, including the central directory volume.
    pub fn owns_source(&self, path: &Path) -> bool {
        self.location == path
            || self
                .volumes
                .as_ref()
                .is_some_and(|v| v.sources.iter().any(|(part, _)| part == path))
    }

    /// Manual collections have a display name and stable ordinal per item.
    /// Their storage, including external references, belongs to the provider.
    pub fn collection<'a>(
        location: &Path,
        rows: impl IntoIterator<Item = (&'a str, bool, u64, u64)>,
    ) -> Result<Self> {
        let mut builder = Builder::new(
            location.to_owned(),
            Format::Folder,
            Stamp {
                size: 0,
                modified: None,
            },
        );
        for (ordinal, (name, dir, size, time)) in rows.into_iter().enumerate() {
            archive::component(name)?;
            builder.push(
                ROOT,
                name,
                dir,
                size,
                Info {
                    ordinal,
                    parent: ROOT,
                    packed: None,
                    modified: Some(time),
                    encrypted: false,
                },
            )?;
        }
        Ok(builder.finish())
    }

    pub(crate) fn stream_path(&self) -> &Path {
        self.volumes
            .as_ref()
            .map_or(self.location.as_path(), |v| v.file.as_path())
    }
    /// Only the desktop viewer can represent a UDF-only disk without an archive listing.
    pub fn open_for_view(path: &Path, password: &str, cancel: &Cancel) -> Result<Self> {
        Self::load(path, password, cancel, true)
    }
    pub fn mount_only(&self) -> bool {
        self.mount_only
    }
    /// Keep this catalog alive until ejection. A split image uses its private backing file.
    pub fn iso_path(&self) -> Option<&Path> {
        (self.format == Format::Iso).then(|| self.stream_path())
    }
    pub fn open(path: &Path, password: &str, cancel: &Cancel) -> Result<Self> {
        Self::load(path, password, cancel, false)
    }
    pub(crate) fn load(path: &Path, password: &str, cancel: &Cancel, viewer: bool) -> Result<Self> {
        cancel.check()?;
        let location = std::path::absolute(path)?;
        if location.is_file()
            && let Some(catalog) = crate::spanned::open(&location, password, cancel, viewer)?
        {
            return Ok(catalog);
        }
        if let Some(base) = crate::volumes::base(&location)
            && location.is_file()
        {
            return crate::volumes::open(&base, password, cancel, viewer);
        }
        let stamp = Stamp::read(&location)?;
        let format = if location.is_dir() {
            Format::Folder
        } else {
            Format::detect(&location)?
        };
        let mut builder = Builder::new(location.clone(), format, stamp);
        if format == Format::Folder {
            for item in fs::read_dir(&location)? {
                cancel.check()?;
                let item = item?;
                let attr = item.metadata()?;
                if !attr.is_file() && !attr.is_dir() {
                    continue;
                }
                let name = item
                    .file_name()
                    .into_string()
                    .map_err(|_| "文件名编码无法显示")?;
                let modified = attr
                    .modified()
                    .ok()
                    .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
                    .map(|d| d.as_secs());
                builder.push(
                    ROOT,
                    &name,
                    attr.is_dir(),
                    if attr.is_file() { attr.len() } else { 0 },
                    Info {
                        parent: ROOT,
                        ordinal: builder.data.len(),
                        packed: None,
                        modified,
                        encrypted: false,
                    },
                )?;
            }
        } else {
            if let Err(e) = archive::scan(&mut builder, &location, format, password, cancel) {
                if !viewer
                    || format != Format::Iso
                    || !crate::containers::udf_only(&location, cancel)?
                {
                    return Err(e);
                }
                builder = Builder::new(location.clone(), format, stamp);
                builder.data.mount_only = true;
            }
            if Stamp::read(&location)? != stamp {
                return Err("读取期间文件已更改，请刷新".into());
            }
        }
        cancel.check()?;
        Ok(builder.finish())
    }

    pub fn len(&self) -> usize {
        self.rows.len()
    }
    pub fn is_empty(&self) -> bool {
        self.rows.is_empty()
    }
    pub fn name(&self, id: usize) -> &str {
        std::str::from_utf8(&self.names[self.rows[id].range()]).expect("names originate from str")
    }
    /// Packed and original bytes for entries with a meaningful savings ratio.
    fn ratio_parts(&self, id: usize) -> Option<(u64, u64)> {
        let size = self.size(id);
        if self.is_dir(id) || size == 0 {
            return None;
        }
        Some((self.info(id).packed?, size))
    }

    pub fn savings(&self, id: usize) -> Option<f64> {
        self.ratio_parts(id)
            .map(|(packed, size)| 100. - 100. * packed as f64 / size as f64)
    }

    pub fn size(&self, id: usize) -> u64 {
        self.rows[id].bytes
    }
    pub fn is_dir(&self, id: usize) -> bool {
        id == ROOT || self.rows[id].directory()
    }
    pub fn info(&self, id: usize) -> Info {
        self.info[id]
    }
    pub fn children(&self, id: usize) -> &[usize] {
        self.children
            .get(&id)
            .map(Vec::as_slice)
            .unwrap_or_default()
    }

    pub fn relative(&self, mut id: usize) -> String {
        let mut parts = Vec::new();
        while id != ROOT {
            parts.push(self.name(id));
            id = self.info[id].parent;
        }
        parts.reverse();
        parts.join("/")
    }

    pub fn directory(&self, path: &str) -> Option<usize> {
        let mut dir = ROOT;
        for part in path.split('/').filter(|s| !s.is_empty()) {
            dir = *self
                .children(dir)
                .iter()
                .find(|&&id| self.is_dir(id) && self.name(id) == part)?;
        }
        Some(dir)
    }

    pub fn under(&self, mut id: usize, dir: usize) -> bool {
        while id != ROOT && id != dir {
            id = self.info[id].parent;
        }
        id == dir
    }

    pub fn order(
        &self,
        dir: usize,
        sort: Sort,
        descending: bool,
        query: &str,
    ) -> Result<Vec<usize>> {
        self.order_impl(dir, sort, descending, query, !query.is_empty())
    }

    pub fn order_recursive(
        &self,
        dir: usize,
        sort: Sort,
        descending: bool,
        query: &str,
    ) -> Result<Vec<usize>> {
        self.order_impl(dir, sort, descending, query, true)
    }

    fn order_impl(
        &self,
        dir: usize,
        sort: Sort,
        descending: bool,
        query: &str,
        recursive: bool,
    ) -> Result<Vec<usize>> {
        if dir != ROOT && (dir >= self.len() || !self.is_dir(dir)) {
            return Err("目录已失效".into());
        }
        let snapshot = Snapshot {
            rows: &self.rows,
            names: &self.names,
        };
        let mut descendants = Vec::new();
        let mut direct = self.children(dir);
        let mut filter = query;
        // Filter as we walk the catalog. The snapshot can now sort the
        // matches directly without re-running a broad query on a second pass.
        if recursive {
            let mut todo = vec![dir];
            let mut pattern = crate::Search::new(query);
            let full = self.format != Format::Folder && pattern.uses_path();
            while let Some(folder) = todo.pop() {
                for &id in self.children(folder) {
                    if self.format != Format::Folder && self.is_dir(id) {
                        todo.push(id);
                    }
                    let relative;
                    let path = if full {
                        relative = self.relative(id);
                        relative.as_str()
                    } else {
                        ""
                    };
                    if pattern.matches_entry(
                        self.name(id),
                        path,
                        "",
                        self.is_dir(id),
                        Some(self.size(id)),
                        self.info(id).modified,
                    ) {
                        descendants.push(id);
                    }
                }
            }
            direct = &descendants;
            filter = "";
        }
        let helpers = crate::parallel::Helpers::claim((direct.len() / 16384).saturating_sub(1));
        let mut ids = if filter.is_empty() {
            vec![0; direct.len()]
        } else {
            vec![0; direct.len().min(256)]
        };
        loop {
            let count = snapshot
                .view(
                    Some(direct),
                    sort,
                    descending,
                    filter,
                    &mut ids,
                    helpers.count() + 1,
                )
                .map_err(|_| "目录索引无效")?;
            if count <= ids.len() {
                ids.truncate(count);
                if sort == Sort::Ratio {
                    // Compare exact fractions. Larger packed fractions save less.
                    ids.sort_by(|&a, &b| {
                        self.is_dir(b).cmp(&self.is_dir(a)).then_with(|| {
                            match (self.ratio_parts(a), self.ratio_parts(b)) {
                                (Some((p, n)), Some((q, m))) => {
                                    let cmp = (u128::from(q) * u128::from(n))
                                        .cmp(&(u128::from(p) * u128::from(m)));
                                    if descending { cmp.reverse() } else { cmp }
                                }
                                (x, y) => x.is_none().cmp(&y.is_none()),
                            }
                        })
                    });
                } else if matches!(sort, Sort::Modified | Sort::Packed) {
                    // Snapshot has already ordered equal values by file name.
                    // Keep folders first and unknown data last in both directions.
                    let value = |i: usize| {
                        if sort == Sort::Modified {
                            self.info(i).modified
                        } else {
                            self.info(i).packed
                        }
                    };
                    ids.sort_by(|&a, &b| {
                        self.is_dir(b).cmp(&self.is_dir(a)).then_with(|| {
                            match (value(a), value(b)) {
                                (Some(x), Some(y)) if descending => y.cmp(&x),
                                (x, y) => x.is_none().cmp(&y.is_none()).then_with(|| x.cmp(&y)),
                            }
                        })
                    });
                }
                return Ok(ids);
            }
            ids.resize(count, 0);
        }
    }
}

pub(crate) struct Builder {
    data: Catalog,
    folders: HashMap<String, usize>,
    path_bytes: usize,
}

impl Builder {
    pub(crate) fn new(location: PathBuf, format: Format, stamp: Stamp) -> Self {
        Self {
            data: Catalog {
                mount_only: false,
                volumes: None,
                location,
                format,
                stamp,
                names: Vec::new(),
                rows: Vec::new(),
                info: Vec::new(),
                children: HashMap::new(),
                total: 0,
            },
            folders: HashMap::new(),
            path_bytes: 0,
        }
    }

    fn push(
        &mut self,
        parent: usize,
        name: &str,
        dir: bool,
        bytes: u64,
        mut info: Info,
    ) -> Result<usize> {
        let c = &mut self.data;
        let id = c.len();
        if id >= MAX_ITEMS || c.names.len() + name.len() > MAX_NAMES {
            return Err("目录条目或名称总长度超出限制".into());
        }
        c.total = c.total.checked_add(bytes).ok_or("展开大小溢出")?;
        info.parent = parent;
        c.info.push(info);
        c.children.entry(parent).or_default().push(id);
        c.rows.push(Row {
            start: c.names.len() as u32,
            length: name.len() as u32 | if dir { DIRECTORY } else { 0 },
            bytes,
        });
        c.names.extend_from_slice(name.as_bytes());
        Ok(id)
    }

    pub(crate) fn member(&mut self, name: &str, dir: bool, bytes: u64, info: Info) -> Result<()> {
        let name = name.trim_end_matches('/');
        if name.is_empty() && dir {
            return Ok(());
        }
        let mut parent = ROOT;
        let mut prefix = 0;
        let mut parts = name.split('/').peekable();
        while let Some(part) = parts.next() {
            prefix += part.len();
            let last = parts.peek().is_none();
            if last && !dir {
                self.push(parent, part, false, bytes, info)?;
                break;
            }
            let path = &name[..prefix];
            if let Some(&id) = self.folders.get(path) {
                if last {
                    self.data.info[id] = Info { parent, ..info };
                }
                parent = id;
            } else {
                self.path_bytes += path.len();
                if self.path_bytes > MAX_NAMES {
                    return Err("目录路径过长".into());
                }
                let meta = if last {
                    info
                } else {
                    Info {
                        ordinal: ROOT,
                        encrypted: false,
                        packed: None,
                        modified: None,
                        parent,
                    }
                };
                parent = self.push(parent, part, true, 0, meta)?;
                self.folders.insert(path.to_owned(), parent);
            }
            prefix += 1;
        }
        Ok(())
    }

    pub(crate) fn finish(mut self) -> Catalog {
        // Parents are always allocated before children, including implicit ones.
        for i in (0..self.data.len()).rev() {
            let parent = self.data.info[i].parent;
            if parent != ROOT {
                self.data.rows[parent].bytes += self.data.rows[i].bytes;
            }
        }
        self.data
    }
}

#[test]
fn savings_order_handles_overhead_and_unknown_sizes() -> Result<()> {
    let mut b = Builder::new(
        PathBuf::new(),
        Format::Zip,
        Stamp {
            size: 0,
            modified: None,
        },
    );
    for (ordinal, (name, size, packed)) in [
        ("a", 100, Some(80)),
        ("b", 1000, Some(200)),
        ("c", 10, Some(11)),
        ("d", 0, Some(1)),
        ("e", 50, None),
    ]
    .into_iter()
    .enumerate()
    {
        b.member(
            name,
            false,
            size,
            Info {
                ordinal,
                parent: ROOT,
                packed,
                modified: None,
                encrypted: false,
            },
        )?;
    }
    let c = b.finish();
    assert_eq!(c.savings(0), Some(20.));
    assert_eq!(c.savings(2), Some(-10.));
    assert_eq!(c.savings(3), None);
    assert_eq!(c.order(ROOT, Sort::Ratio, false, "")?, [2, 0, 1, 3, 4]);
    assert_eq!(&c.order(ROOT, Sort::Ratio, true, "")?[..3], &[1, 0, 2]);
    Ok(())
}

#[test]
fn worker_progress_distinguishes_zero_from_unknown() {
    let task = Cancel::default();
    let observer = task.clone();
    task.report(0, 0);
    assert_eq!(observer.percent(), None);
    task.report(0, 1);
    assert_eq!(observer.percent(), Some(0));
    task.report(2, 3);
    assert_eq!(observer.percent(), Some(66));
    task.report(usize::MAX, 123);
    assert_eq!(observer.percent(), Some(100));
    observer.stop();
    assert!(task.check().is_err());
}

#[test]
fn parallel_byte_progress_respects_publication_and_batch_boundaries() {
    let task = Cancel::default();
    let first = task.segment(0, 2);
    let inputs = first.counting_bytes(1024);
    assert_eq!(task.percent(), Some(0));
    std::thread::scope(|scope| {
        for _ in 0..4 {
            scope.spawn(|| inputs.advance_bytes(128));
        }
    });
    inputs.report(0, 100);
    assert_eq!(task.percent(), Some(25));
    inputs.advance_bytes(512);
    assert_eq!(task.percent(), Some(49));
    first.report(1, 1);
    assert_eq!(task.percent(), Some(50));
    let second = task.segment(1, 2);
    second.segment(0, 2).report(1, 1);
    assert_eq!(task.percent(), Some(75));
    let empty = second.segment(1, 2).counting_bytes(0);
    empty.report(1, 2);
    assert_eq!(task.percent(), Some(87));
    second.report(1, 1);
    assert_eq!(task.percent(), Some(100));
    task.stop();
    assert!(inputs.check().is_err() && empty.check().is_err());
}
