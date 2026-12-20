//! Streaming, cancellable filesystem searches. A query never replaces a
//! live directory catalog or borrows its selection / edit handles.
use crate::{Search, catalog::Cancel};
use std::{
    collections::VecDeque,
    fs::{self, Metadata},
    io::{self, Read},
    path::{Path, PathBuf},
    time::{Duration, Instant, UNIX_EPOCH},
};

pub const MAX_HITS: usize = 10_000;
const PATH_BUDGET: usize = 8 << 20;
const TEXT_LIMIT: u64 = 4 << 20;
const PENDING_LIMIT: usize = 32768;

#[derive(Debug)]
pub struct Hit {
    pub path: PathBuf,
    pub dir: bool,
    pub size: u64,
    pub modified: Option<u64>,
}
#[derive(Default)]
pub struct Batch {
    pub hits: Vec<Hit>,
    pub seen: usize,
    pub skipped: usize,
    pub large: usize,
    pub done: bool,
    pub limited: bool,
}

fn skip_link(meta: &Metadata) -> bool {
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        // Reparse point, offline or recall on open / data access. A search
        // must not follow junctions or hydrate cloud files as a side effect.
        if meta.file_attributes() & (0x400 | 0x1000 | 0x40000 | 0x400000) != 0 {
            return true;
        }
    }
    meta.is_symlink()
}

pub fn plain(path: &Path) -> bool {
    let ext = path.extension().and_then(|s| s.to_str()).unwrap_or("");
    const ALLOWED: &[&str] = &[
        "",
        "txt",
        "text",
        "md",
        "markdown",
        "rst",
        "log",
        "csv",
        "tsv",
        "json",
        "jsonl",
        "xml",
        "yaml",
        "yml",
        "toml",
        "ini",
        "cfg",
        "conf",
        "sql",
        "srt",
        "vtt",
        "html",
        "htm",
        "css",
        "js",
        "jsx",
        "ts",
        "tsx",
        "vue",
        "py",
        "go",
        "rs",
        "c",
        "cpp",
        "cc",
        "h",
        "hpp",
        "java",
        "kt",
        "cs",
        "swift",
        "rb",
        "php",
        "lua",
        "r",
        "m",
        "tex",
        "bib",
        "sh",
        "ps1",
        "bat",
        "cmd",
        "gitignore",
        "env",
    ];
    ALLOWED.iter().any(|s| s.eq_ignore_ascii_case(ext))
}

fn content(path: &Path, q: &Search, cancel: &Cancel, buf: &mut Vec<u8>) -> io::Result<bool> {
    let mut file = fs::File::open(path)?;
    let meta = file.metadata()?;
    if !meta.is_file() || meta.len() > TEXT_LIMIT || skip_link(&meta) {
        return Ok(false);
    }
    buf.resize(meta.len() as usize, 0);
    for chunk in buf.chunks_mut(64 << 10) {
        if cancel.stopped() {
            return Ok(false);
        }
        file.read_exact(chunk)?;
    }
    let (encoding, skip) = encoding_rs::Encoding::for_bom(buf).unwrap_or_else(|| {
        (
            if std::str::from_utf8(buf).is_ok() {
                encoding_rs::UTF_8
            } else {
                encoding_rs::GB18030
            },
            0,
        )
    });
    let Some(text) = encoding.decode_without_bom_handling_and_without_replacement(&buf[skip..])
    else {
        return Ok(false);
    };
    if text.contains('\0') {
        return Ok(false);
    }
    let mut folded = String::new();
    crate::name::lowercase(&text, &mut folded);
    Ok(q.content
        .iter()
        .all(|(term, exclude)| folded.contains(term) != *exclude))
}

impl Batch {
    fn send(&mut self, emit: &mut impl FnMut(Batch) -> bool) -> bool {
        emit(Batch {
            hits: std::mem::take(&mut self.hits),
            ..*self
        })
    }
}

/// Visit nearer directories first. Only unreadable entries count as errors.
/// Even a slow consumer has bounded memory and may stop collecting early.
pub fn scan(
    roots: &[PathBuf],
    recursive: bool,
    q: Search,
    cancel: &Cancel,
    emit: impl FnMut(Batch) -> bool,
) {
    scan_bounded(roots, recursive, q, cancel, emit, PENDING_LIMIT);
}

fn scan_bounded(
    roots: &[PathBuf],
    recursive: bool,
    q: Search,
    cancel: &Cancel,
    emit: impl FnMut(Batch) -> bool,
    capacity: usize,
) {
    scan_plan(roots, recursive, q, cancel, emit, (capacity, 1), || ())
}

/// The caller decides whether parallel reads are appropriate for these volumes.
/// One frontier, result budget and cancellation boundary span all workers.
pub fn scan_with_workers<G>(
    roots: &[PathBuf],
    recursive: bool,
    q: Search,
    cancel: &Cancel,
    emit: impl FnMut(Batch) -> bool,
    workers: usize,
    enter: impl Fn() -> G + Sync,
) {
    scan_plan(
        roots,
        recursive,
        q,
        cancel,
        emit,
        (PENDING_LIMIT, workers),
        enter,
    )
}

use std::sync::{Condvar, Mutex, mpsc::sync_channel};
type Folder<'a> = (PathBuf, &'a PathBuf);
struct Pending<'a> {
    queue: VecDeque<Folder<'a>>,
    bytes: usize,
    active: usize,
    closed: bool,
    quiet_until: Option<Instant>,
}
struct Frontier<'a> {
    pending: Mutex<Pending<'a>>,
    ready: Condvar,
    capacity: usize,
}
impl<'a> Frontier<'a> {
    fn take(&self, finished: bool) -> Option<Folder<'a>> {
        let mut f = self.pending.lock().unwrap_or_else(|e| e.into_inner());
        if finished {
            f.active -= 1;
        }
        while !f.closed
            && f.active != 0
            && (f.queue.is_empty() || f.quiet_until.is_some_and(|t| Instant::now() < t))
        {
            f = self.ready.wait(f).unwrap_or_else(|e| e.into_inner());
        }
        if f.closed || f.queue.is_empty() {
            self.ready.notify_all();
            return None;
        }
        if f.quiet_until.is_some_and(|t| Instant::now() >= t) {
            f.quiet_until = None;
            self.ready.notify_one();
        }
        let task = f.queue.pop_front()?;
        f.bytes -= task.0.as_os_str().len();
        f.active += 1;
        Some(task)
    }
    fn push(&self, child: Folder<'a>) -> Option<Folder<'a>> {
        let n = child.0.as_os_str().len();
        let mut f = self.pending.lock().unwrap_or_else(|e| e.into_inner());
        if f.queue.len() >= self.capacity || f.bytes + n > PATH_BUDGET {
            return Some(child);
        }
        f.bytes += n;
        f.queue.push_back(child);
        self.ready.notify_one();
        None
    }
    fn close(&self) {
        self.pending
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .closed = true;
        self.ready.notify_all();
    }
}

fn scan_plan<G>(
    roots: &[PathBuf],
    recursive: bool,
    q: Search,
    cancel: &Cancel,
    mut emit: impl FnMut(Batch) -> bool,
    (capacity, workers): (usize, usize),
    enter: impl Fn() -> G + Sync,
) {
    if cancel.stopped() {
        return;
    }
    let mut total = Batch::default();
    if !q.is_valid() || q.empty() {
        total.done = true;
        emit(total);
        return;
    }
    let front = Frontier {
        pending: Mutex::new(Pending {
            queue: roots.iter().map(|r| (r.clone(), r)).collect(),
            bytes: roots.iter().map(|r| r.as_os_str().len()).sum(),
            active: 0,
            closed: false,
            quiet_until: None,
        }),
        ready: Condvar::new(),
        capacity,
    };
    let mut used = 0;
    let mut count = 0;
    let mut next = Instant::now() + Duration::from_millis(70);
    // A slow consumer must not cause additional directory reads or
    // accumulated UI work. Back off at the next directory boundary.
    let mut publish = |b| {
        let start = Instant::now();
        let ok = emit(b);
        if ok && workers > 1 && start.elapsed() > Duration::from_millis(35) {
            front
                .pending
                .lock()
                .unwrap_or_else(|e| e.into_inner())
                .quiet_until = Some(Instant::now() + Duration::from_secs(1));
        }
        ok
    };
    let mut merge = |batch: Batch| {
        if cancel.stopped() {
            return false;
        }
        total.seen += batch.seen;
        total.skipped += batch.skipped;
        total.large += batch.large;
        for h in batch.hits {
            used += h.path.as_os_str().len();
            if used > PATH_BUDGET || count >= MAX_HITS {
                total.limited = true;
                total.done = true;
                total.send(&mut publish);
                return false;
            }
            count += 1;
            total.hits.push(h);
            if total.hits.len() == 128 {
                if !total.send(&mut publish) || cancel.stopped() {
                    return false;
                }
                next = Instant::now() + Duration::from_millis(120);
            }
        }
        if Instant::now() >= next {
            if !total.send(&mut publish) {
                return false;
            }
            next = Instant::now() + Duration::from_millis(120);
        }
        !cancel.stopped()
    };
    let workers = if recursive && !q.needs_content() {
        workers.clamp(1, 2)
    } else {
        1
    };
    let _priority = enter();
    let completed = if workers == 1 {
        walk(&front, recursive, q, cancel, &mut merge)
    } else {
        std::thread::scope(|scope| {
            let (tx, rx) = sync_channel(workers);
            let front = &front;
            let enter = &enter;
            let mut started = 0;
            for _ in 0..workers {
                let tx = tx.clone();
                let plan = q.clone();
                if std::thread::Builder::new()
                    .name("directory scan".into())
                    .spawn_scoped(scope, move || {
                        // Wake waiters on cancellation, receiver disconnect or unwind.
                        struct Stop<'a, 'b>(&'a Frontier<'b>);
                        impl Drop for Stop<'_, '_> {
                            fn drop(&mut self) {
                                self.0.close()
                            }
                        }
                        let _stop = Stop(front);
                        let _priority = enter();
                        walk(front, recursive, plan, cancel, |b| tx.send(b).is_ok());
                    })
                    .is_err()
                {
                    break;
                }
                started += 1;
            }
            drop(tx);
            if started == 0 {
                return walk(front, recursive, q, cancel, &mut merge);
            }
            for msg in rx {
                if !merge(msg) {
                    front.close();
                    return false;
                }
            }
            !cancel.stopped()
        })
    };
    if completed && !cancel.stopped() {
        total.done = true;
        emit(total);
    }
}

fn walk(
    front: &Frontier<'_>,
    recursive: bool,
    mut q: Search,
    cancel: &Cancel,
    mut emit: impl FnMut(Batch) -> bool,
) -> bool {
    let mut report = Batch::default();
    let mut next = Instant::now() + Duration::from_millis(70);
    let mut finished = false;
    let mut buffer = Vec::new();
    let paths = q.uses_path();
    let relative = q.relative_glob();
    // Keep the breadth-first queue bounded without throwing away subtrees.
    // A wide tree can exhaust the queue before the first match. Park the
    // current iterator, visit its child, then continue where we left off.

    let mut parked: Vec<(std::fs::ReadDir, &PathBuf)> = Vec::new();
    let mut descend = None;
    loop {
        let (mut items, root) = if descend.is_none() && !parked.is_empty() {
            parked.pop().unwrap()
        } else {
            let Some((folder, root)) = descend.take().or_else(|| front.take(finished)) else {
                break;
            };
            finished = true;
            if cancel.stopped() {
                return false;
            }
            let Ok(info) = folder.symlink_metadata() else {
                report.skipped += 1;
                continue;
            };
            if !info.is_dir() || skip_link(&info) {
                report.skipped += 1;
                continue;
            }
            if cancel.stopped() {
                return false;
            }
            let Ok(items) = fs::read_dir(&folder) else {
                report.skipped += 1;
                continue;
            };
            (items, root)
        };
        while descend.is_none() {
            let Some(item) = items.next() else { break };
            if cancel.stopped() {
                return false;
            }
            if report.hits.len() >= 128
                || (report.seen & 31 == 0 || !report.hits.is_empty()) && Instant::now() >= next
            {
                if !emit(std::mem::take(&mut report)) {
                    return false;
                }
                next = Instant::now() + Duration::from_millis(120);
            }
            report.seen += 1;
            let Ok(item) = item else {
                report.skipped += 1;
                continue;
            };
            let Ok(meta) = item.metadata() else {
                report.skipped += 1;
                continue;
            };
            if skip_link(&meta) || (!meta.is_dir() && !meta.is_file()) {
                continue;
            }
            if recursive
                && meta.is_dir()
                && let Some(child) = front.push((item.path(), root))
            {
                if parked.len() >= 256 {
                    report.skipped += 1;
                } else {
                    descend = Some(child);
                }
            }
            // Keep candidate filtering independent of traversal: a nonmatching
            // directory must still be visited, including for content queries.
            let name = item.file_name();
            let Some(leaf) = name.to_str() else {
                report.skipped += 1;
                continue;
            };
            let modified = meta
                .modified()
                .ok()
                .and_then(|d| d.duration_since(UNIX_EPOCH).ok())
                .map(|d| d.as_secs());
            let full;
            let path = if paths {
                let p = item.path();
                let s = if relative {
                    p.strip_prefix(root).unwrap_or(&p)
                } else {
                    &p
                };
                full = s.to_string_lossy().replace('\\', "/");
                &full[..]
            } else {
                ""
            };
            if !q.candidate(leaf, path, "", meta.is_dir(), Some(meta.len()), modified) {
                continue;
            }
            let path = item.path();
            if q.needs_content() {
                if !plain(&path) {
                    continue;
                }
                if meta.len() > TEXT_LIMIT {
                    report.large += 1;
                    continue;
                }
                match content(&path, &q, cancel, &mut buffer) {
                    Ok(true) => {}
                    Ok(false) => continue,
                    Err(_) => {
                        report.skipped += 1;
                        continue;
                    }
                }
            }
            report.hits.push(Hit {
                path,
                dir: meta.is_dir(),
                size: meta.len(),
                modified,
            });
        }
        if descend.is_some() {
            parked.push((items, root));
        }
    }
    !cancel.stopped() && emit(report)
}

#[cfg(test)]
#[test]
fn search_preserves_subtrees_on_a_full_frontier() {
    let root = tempfile::tempdir().unwrap();
    for i in 0..9 {
        let child = root.path().join(i.to_string()).join("sub");
        fs::create_dir_all(&child).unwrap();
        fs::write(child.join("hit.txt"), []).unwrap();
    }
    let mut total = 0;
    let mut end = Batch::default();
    scan_bounded(
        &[root.path().to_path_buf()],
        true,
        Search::new("hit.txt"),
        &Cancel::default(),
        |b| {
            total += b.hits.len();
            end = b;
            true
        },
        1,
    );
    assert!(end.done && !end.limited);
    assert_eq!((total, end.seen, end.skipped), (9, 27, 0));
}

#[cfg(test)]
#[test]
fn parallel_scan_shares_limits_and_stops_on_disconnect() {
    let root = tempfile::tempdir().unwrap();
    for i in 0..16 {
        let child = root.path().join(i.to_string()).join("nested");
        fs::create_dir_all(&child).unwrap();
        for n in 0..9 {
            fs::write(child.join(format!("年度计划{n}.txt")), []).unwrap();
        }
    }
    let roots = [root.path().to_path_buf()];
    for capacity in [1, 32] {
        let mut seen = 0;
        let mut done = 0;
        let mut paths = std::collections::HashSet::new();
        scan_plan(
            &roots,
            true,
            Search::new("ndjh"),
            &Cancel::default(),
            |b| {
                assert!(b.seen >= seen && !b.limited && b.skipped == 0 && b.hits.len() <= 128);
                seen = b.seen;
                for hit in b.hits {
                    assert!(paths.insert(hit.path));
                }
                done += usize::from(b.done);
                true
            },
            (capacity, 2),
            || (),
        );
        assert_eq!((paths.len(), seen, done), (144, 176, 1));
    }
    let mut calls = 0;
    scan_plan(
        &roots,
        true,
        Search::new("*.txt"),
        &Cancel::default(),
        |_| {
            calls += 1;
            false
        },
        (1, 2),
        || (),
    );
    assert_eq!(calls, 1);
}
