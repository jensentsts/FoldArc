//! Cross-directory hits have their own IDs and never enter the current
//! folder's selection. Only a locate/open action can change the book.
use super::*;
use foldarc_core::{
    Search, natural,
    search::{self, Batch, Hit},
};
use serde_json::json;
use std::{
    path::Path,
    sync::{
        Arc, Mutex,
        mpsc::{self, Receiver, SyncSender, TryRecvError, TrySendError},
    },
};
use windows_sys::Win32::Storage::FileSystem::GetDriveTypeW;

const PAGE: usize = 40;

struct Request {
    roots: Vec<PathBuf>,
    multi_root: bool,
    recursive: bool,
    query: Search,
    cancel: Cancel,
    out: SyncSender<Batch>,
    accepted: Receiver<()>,
}

// One worker per searching window. A slow/offline volume cannot spawn a
// growing set of concurrent walks. Closing the receiver releases a blocked send.
struct SearchWorker {
    next: Arc<Mutex<Option<Request>>>,
    wake: SyncSender<()>,
}
impl SearchWorker {
    fn start(hwnd: usize) -> std::io::Result<Self> {
        let next = Arc::new(Mutex::new(None));
        let (wake, rx) = mpsc::sync_channel(1);
        let jobs = Arc::clone(&next);
        std::thread::Builder::new()
            .name("foldarc-search".into())
            .spawn(move || worker_loop(hwnd, rx, jobs))?;
        Ok(Self { next, wake })
    }
    fn submit(&self, request: Request) -> bool {
        // Only the most recent query is relevant. Never hold this mutex while
        // visiting a directory, reading a file or sending results to the UI.
        *self.next.lock().unwrap_or_else(|e| e.into_inner()) = Some(request);
        !matches!(self.wake.try_send(()), Err(TrySendError::Disconnected(_)))
    }
}

// Keep UI input and other applications ahead of a background metadata walk.
struct ScanPriority(bool);
impl ScanPriority {
    fn begin() -> Self {
        use windows_sys::Win32::System::Threading::{GetCurrentThread, SetThreadPriority};
        Self(unsafe { SetThreadPriority(GetCurrentThread(), 0x10000) != 0 })
    }
}
impl Drop for ScanPriority {
    fn drop(&mut self) {
        use windows_sys::Win32::System::Threading::{GetCurrentThread, SetThreadPriority};
        if self.0 {
            unsafe {
                SetThreadPriority(GetCurrentThread(), 0x20000);
            }
        }
    }
}

// A property query requires no read access to the raw volume. Unknown
// volumes, removable media and text searches use a single reader.
fn solid_state(path: &Path) -> bool {
    use windows_sys::Win32::{
        Foundation::{CloseHandle, INVALID_HANDLE_VALUE},
        Storage::FileSystem::{CreateFileW, OPEN_EXISTING},
        System::IO::DeviceIoControl,
    };
    let s = path.as_os_str().as_encoded_bytes();
    if s.len() < 3 || !s[0].is_ascii_alphabetic() || s[1..3] != *b":\\" {
        return false;
    }
    let drive = s[0] as char;
    unsafe {
        if GetDriveTypeW(wide(&format!("{drive}:\\")).as_ptr()) != 3 {
            return false;
        }
        let h = CreateFileW(
            wide(&format!(r"\\.\{drive}:")).as_ptr(),
            0,
            7,
            std::ptr::null(),
            OPEN_EXISTING,
            0,
            std::ptr::null_mut(),
        );
        if h == INVALID_HANDLE_VALUE {
            return false;
        }
        let query = [7u32, 0, 0]; // StorageDeviceSeekPenaltyProperty
        let mut out = [0u8; 12];
        let mut n = 0;
        let ok = DeviceIoControl(
            h,
            0x2d1400,
            query.as_ptr().cast(),
            12,
            out.as_mut_ptr().cast(),
            12,
            &mut n,
            std::ptr::null_mut(),
        );
        CloseHandle(h);
        ok != 0 && n >= 9 && out[8] == 0
    }
}

// Count the window's response time, not just the buffered send. Only the
// producer waits. Cancelling or closing drops the per-query ack sender.
fn deliver_batch(
    out: &SyncSender<Batch>,
    accepted: &Receiver<()>,
    wake: impl FnOnce(),
    batch: Batch,
) -> bool {
    let done = batch.done;
    if out.send(batch).is_err() {
        return false;
    }
    wake();
    done || accepted.recv().is_ok()
}

fn worker_loop(hwnd: usize, wake: Receiver<()>, jobs: Arc<Mutex<Option<Request>>>) {
    while wake.recv().is_ok() {
        let Some(mut job) = jobs.lock().unwrap_or_else(|e| e.into_inner()).take() else {
            continue;
        };
        if job.cancel.stopped() {
            continue;
        }
        if job.multi_root {
            job.roots.retain(|path| unsafe {
                !job.cancel.stopped() && GetDriveTypeW(wide(&path.to_string_lossy()).as_ptr()) == 3
            });
        }
        let workers = if job.recursive
            && !job.query.needs_content()
            && !job.roots.is_empty()
            && job.roots.iter().all(|p| solid_state(p))
        {
            std::thread::available_parallelism().map_or(1, |n| (n.get() / 2).clamp(1, 2))
        } else {
            1
        };
        search::scan_with_workers(
            &job.roots,
            job.recursive,
            job.query,
            &job.cancel,
            |batch| deliver_batch(&job.out, &job.accepted, || worker::post(hwnd), batch),
            workers,
            ScanPriority::begin,
        );
    }
}

#[derive(Default)]
pub(super) struct Finder {
    pub(super) active: bool,
    pub(super) pane: bool,
    pub(super) running: bool,
    pub(super) editing: bool,
    pub(super) hits: Vec<Hit>,
    root: String,
    query: String,
    multi_root: bool,
    pub(super) here: bool,
    invalid: bool,
    stopped: bool,
    copied: bool,
    limited: bool,
    count: usize,
    seen: usize,
    skipped: usize,
    base: usize,
    page: usize,
    pick: usize,
    sort: usize,
    descending: bool,
    order: Vec<usize>,
    mounted: Option<Vec<usize>>,
    worker: Option<SearchWorker>,
    job: Option<(Cancel, Receiver<Batch>, SyncSender<()>)>,
    dirty: bool,
    progress: bool,
    scroll: bool,
}
impl Drop for Finder {
    fn drop(&mut self) {
        self.halt();
    }
}
fn parent_label(path: &Path, plan: &mut Search) -> String {
    let parent = path.parent().unwrap_or(Path::new(""));
    let text = parent.to_string_lossy();
    let len = text.chars().count();
    if len <= 34 {
        return text.into_owned();
    }
    // Never elide the ancestor that explains a path match.
    if let [pos, n, ..] = plan.highlights(&text, true).as_slice() {
        let (mut units, mut start, mut end) = (0, 0, 0);
        for (i, c) in text.chars().enumerate() {
            if units <= *pos {
                start = i
            }
            if units >= *pos + *n {
                break;
            }
            units += c.len_utf16();
            end = i + 1;
        }
        let lo = start.saturating_sub(6);
        let hi = (lo + 30).max(end + 4).min(len);
        let part: String = text.chars().skip(lo).take(hi - lo).collect();
        return format!(
            "{}{}{}",
            if lo > 0 { "…" } else { "" },
            part,
            if hi < len { "…" } else { "" }
        );
    }
    let mut tail = &text[text.char_indices().nth(len - 28).map_or(0, |(n, _)| n)..];
    if let Some((_, rest)) = tail.split_once('\\')
        && !rest.is_empty()
    {
        tail = rest;
    }
    let drive = parent
        .components()
        .next()
        .and_then(|c| match c {
            std::path::Component::Prefix(p) => p.as_os_str().to_str(),
            _ => None,
        })
        .unwrap_or_default();
    format!(r"{drive}\…\{tail}")
}
impl Finder {
    pub(super) fn same_folder(&self, path: &str) -> bool {
        self.active && !self.multi_root && self.root == path
    }
    fn halt(&mut self) {
        if let Some((cancel, _, _)) = self.job.take() {
            cancel.stop();
        }
        self.running = false;
    }
    fn clear(&mut self) {
        self.halt();
        let base = self.base + self.hits.len();
        let worker = self.worker.take();
        *self = Self::default();
        self.base = base;
        self.worker = worker;
        self.dirty = true;
    }
    // Stop I/O on the first edit. Only the replacement job waits for the
    // debounce timer. Preserve the scope and generation of previously issued IDs.
    pub(super) fn editing_query(&mut self, value: &str) {
        if !self.active || !self.pane || self.editing || self.query == value {
            return;
        }
        let (root, query) = (
            std::mem::take(&mut self.root),
            std::mem::take(&mut self.query),
        );
        let (multi_root, here) = (self.multi_root, self.here);
        self.clear();
        self.active = true;
        self.pane = true;
        self.editing = true;
        (self.root, self.query, self.multi_root, self.here) = (root, query, multi_root, here);
    }
    fn hit(&self, key: usize) -> Option<&Hit> {
        self.hits.get(key.checked_sub(self.base + 1)?)
    }
    pub(super) fn selected_path(&self) -> Option<&Path> {
        self.hit(self.pick).map(|hit| hit.path.as_path())
    }
    fn position(&self) -> Option<usize> {
        let index = self.pick.checked_sub(self.base + 1)?;
        self.order.iter().position(|&i| i == index)
    }
    fn sort_rows(&mut self) {
        let hits = &self.hits;
        let cmp = |a: &Path, b: &Path| {
            natural(
                a.to_string_lossy().as_bytes(),
                b.to_string_lossy().as_bytes(),
            )
        };
        self.order.sort_unstable_by(|&i, &j| {
            let (a, b) = (&hits[i], &hits[j]);
            let by = match self.sort {
                1 => cmp(
                    Path::new(a.path.file_name().unwrap_or_default()),
                    Path::new(b.path.file_name().unwrap_or_default()),
                ),
                2 => cmp(
                    a.path.parent().unwrap_or(Path::new("")),
                    b.path.parent().unwrap_or(Path::new("")),
                ),
                3 => a.size.cmp(&b.size),
                _ => a.modified.cmp(&b.modified),
            }
            .then_with(|| cmp(&a.path, &b.path));
            if self.descending { by.reverse() } else { by }
        });
        self.page = self.position().unwrap_or_default() / PAGE;
        self.scroll = true;
    }
    fn poll(&mut self) -> Result<()> {
        for _ in 0..4 {
            let Some((_, rx, ack)) = &self.job else { break };
            let batch = match rx.try_recv() {
                Ok(b) => b,
                Err(TryRecvError::Empty) => break,
                Err(TryRecvError::Disconnected) => {
                    self.halt();
                    self.stopped = true;
                    self.dirty = true;
                    return Err("搜索中断，请重新搜索".into());
                }
            };
            if !batch.done {
                let _ = ack.try_send(());
            }
            self.order
                .extend(self.hits.len()..self.hits.len() + batch.hits.len());
            self.dirty |= !batch.hits.is_empty() || batch.done;
            self.hits.extend(batch.hits);
            self.count = self.hits.len();
            self.seen = batch.seen;
            self.skipped = batch.skipped + batch.large;
            self.limited = batch.limited;
            self.progress = true;
            if batch.done {
                self.halt();
                if self.sort != 0 {
                    self.sort_rows();
                }
                break;
            }
        }
        Ok(())
    }
    fn row(&self, i: usize, plan: &mut Search) -> Value {
        let hit = &self.hits[i];
        let name = hit.path.file_name().unwrap_or_default().to_string_lossy();
        let kind = match foldarc::session::icon(&name, hit.dir) {
            "folder" => "dir",
            "zip" => "archive",
            "picture" => "image",
            _ if search::plain(&hit.path) => "text",
            _ => "file",
        };
        let parent = parent_label(&hit.path, plan);
        let path_hits = plan.highlights(&parent, true);
        let mut hits = plan.highlights(&name, false);
        if path_hits.is_empty() && hits.is_empty() && plan.uses_path() {
            hits = plan.highlights(&name, true)
        }
        json!({
            "ID": self.base + i + 1, "Name": name, "Parent": parent,
            "Hits":hits,"PathHits":path_hits,
            "Kind": kind, "Size": if hit.dir { "—".to_owned() } else { foldarc::session::bytes(hit.size) },
            "Date": hit.modified.map(layout::modified).unwrap_or_else(|| "—".into())
        })
    }
    fn publish(&mut self, ui: &Ui) -> Result<()> {
        // Progress-only deliveries update two labels without invalidating
        // the grid, header, selected result and command strip.
        if self.progress || self.dirty {
            ui.set(
                c"lookupStats",
                &json!({"Seen":self.seen, "Skipped":self.skipped}),
            )?;
            self.progress = false;
        }
        if !self.dirty {
            return Ok(());
        }
        let pages = self.order.len().div_ceil(PAGE);
        self.page = self.page.min(pages.saturating_sub(1));
        let start = self.page * PAGE;
        let ids = &self.order[start..(start + PAGE).min(self.order.len())];
        // Progress updates need not invalidate forty rows and their icons.
        if self.mounted.as_deref() != Some(ids) {
            let mut plan = Search::new(&self.query);
            let rows: Vec<_> = ids.iter().map(|&i| self.row(i, &mut plan)).collect();
            ui.set(c"lookupRows", &rows)?;
            self.mounted = Some(ids.to_vec());
        }
        ui.set(c"finder", &json!({
            "Active": self.active, "Pane": self.pane, "MultiRoot": self.multi_root, "Here": self.here,
            "Invalid": self.invalid, "Stopped": self.stopped,
            "Running": self.running, "Limited": self.limited, "Count": self.count,
            "Seen": self.seen, "Skipped": self.skipped,
            "Page": self.page + 1, "Pages": pages, "Pick": self.pick,
            "Path": self.selected_path().map(Path::to_string_lossy).unwrap_or_default(),
            "Copied": self.copied, "Sort": self.sort, "Dir": if self.descending { "↓" } else { "↑" }
        }))?;
        self.dirty = false;
        if self.scroll {
            self.scroll = false;
            let offset = (self.position().unwrap_or_default() % PAGE).saturating_sub(4) * 42;
            unsafe {
                (ui.api.debug_scroll_set)(ui.find(c"lookupScroll"), offset as f32);
            }
        }
        Ok(())
    }
}
impl Window {
    pub(super) fn sync_finder(&mut self, op: &str) -> Result<()> {
        if op == "liveSearch"
            && events::in_query()
            && self.ui.input(c"query").trim() != self.get("query")
        {
            // A second edit arrived while the workspace was calculating the first.
            // Its timer will submit the replacement. Never start the old walk.
            return Ok(());
        }
        let f = &self.finder;
        let same =
            f.active && f.multi_root == self.is("locationGrid") && f.root == self.get("target");
        if self.get("query").is_empty() || !self.is("folderSearch") && !self.is("locationGrid") {
            if f.active {
                self.finder.clear();
            }
        } else if matches!(op, "liveSearch" | "search") || !same || f.query != self.get("query") {
            self.start_finder(op == "search", same && f.here && !f.multi_root)?;
        } else if !f.pane && !f.multi_root {
            let count = self.view["count"].as_u64().unwrap_or_default() as usize;
            if f.count != count {
                self.finder.count = count;
                self.finder.dirty = true;
            }
        }
        self.finder.publish(&self.ui)
    }
    fn start_finder(&mut self, submit: bool, here: bool) -> Result<()> {
        let root = self.get("target").to_owned();
        let multi_root = self.is("locationGrid");
        let query = self.get("query").to_owned();
        let plan = Search::new(&query);
        let children = self.is("hasSubfolders");
        let f = &mut self.finder;
        f.clear();
        f.active = true;
        f.root = root;
        f.multi_root = multi_root;
        f.query = query;
        f.here = here;
        f.invalid = !plan.is_valid() || plan.empty();
        f.pane = if multi_root {
            submit
        } else {
            f.invalid || plan.uses_path() || plan.needs_content() || (!here && children)
        };
        if !f.pane {
            f.count = self.view["count"].as_u64().unwrap_or_default() as usize;
            return Ok(());
        }
        if f.invalid {
            return Ok(());
        }
        let roots = if multi_root {
            self.view["rows"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|r| r["icon"] == "drive")
                .filter_map(|r| r["path"].as_str())
                .map(PathBuf::from)
                .collect()
        } else {
            vec![PathBuf::from(&f.root)]
        };
        let hwnd = self.ui.hwnd as usize;
        if f.worker.is_none() {
            f.worker = Some(SearchWorker::start(hwnd)?);
        }
        let (out, rx) = mpsc::sync_channel(1);
        let (ack, accepted) = mpsc::sync_channel(1);
        let cancel = Cancel::default();
        let request = Request {
            roots,
            multi_root,
            recursive: multi_root || !here,
            query: plan,
            cancel: cancel.clone(),
            out,
            accepted,
        };
        if f.worker
            .as_ref()
            .is_none_or(|worker| !worker.submit(request))
        {
            f.worker = None;
            f.stopped = true;
            return Err("搜索中断，请重新搜索".into());
        }
        f.job = Some((cancel, rx, ack));
        f.running = true;
        f.scroll = true;
        Ok(())
    }
    pub(super) fn poll_finder(&mut self) -> Result<()> {
        let result = self.finder.poll();
        self.finder.publish(&self.ui)?;
        result
    }
    pub(super) fn finder_command(&mut self, cmd: &Command) -> Result<()> {
        if self.busy
            || self.pending.is_some()
            || !self.finder.active
            || self.finder.editing
            || self.settings
            || self.get("query") != self.finder.query
        {
            return Ok(());
        }
        let id = cmd.id;
        let f = &mut self.finder;
        f.dirty = true;
        f.copied = false;
        match cmd.op.as_str() {
            "lookupScope" if id == 1 && !f.multi_root && f.pane && !f.here => {
                // Restore the normal filtered book only on a scope switch.
                let query = f.query.clone();
                f.halt();
                f.here = true;
                return self.command(Command {
                    value: query,
                    ..Command::new("liveSearch")
                });
            }
            "lookupScope" => self.start_finder(false, id == 1)?,
            "lookupRetry" | "refresh" => self.start_finder(true, self.finder.here)?,
            "lookupStop" if f.running => {
                f.halt();
                f.stopped = true;
                if f.sort != 0 {
                    f.sort_rows();
                }
            }
            "lookupSort" if (1..=4).contains(&id) => {
                f.descending = f.sort == id && !f.descending;
                f.sort = id;
                f.sort_rows();
            }
            "lookupPage" => {
                f.page = if id == 1 {
                    f.page + 1
                } else {
                    f.page.saturating_sub(1)
                };
                f.pick = 0;
                f.scroll = true;
            }
            "lookupMove" if !f.order.is_empty() => {
                let pos = f.position();
                let i = pos.unwrap_or_default();
                let last = f.order.len() - 1;
                let next = match id {
                    38 => i.saturating_sub(1),
                    40 => pos.map_or(0, |p| p + 1),
                    33 => i.saturating_sub(PAGE),
                    34 => i + PAGE,
                    35 => last,
                    _ => 0,
                }
                .min(last);
                f.pick = f.order[next] + f.base + 1;
                f.page = next / PAGE;
                f.scroll = true;
            }
            "lookupPick" | "lookupOpen" | "lookupLocate" | "lookupCopy" | "copyFiles" | "enter" => {
                let key = if matches!(cmd.op.as_str(), "copyFiles" | "enter") {
                    f.pick
                } else {
                    id
                };
                let Some(hit) = f.hit(key) else { return Ok(()) };
                let path = hit.path.clone();
                let dir = hit.dir;
                f.pick = key;
                match cmd.op.as_str() {
                    "lookupCopy" | "copyFiles" => {
                        shell::copy_text(self.ui.hwnd, &path.to_string_lossy())?;
                        f.copied = true;
                    }
                    "lookupPick" => unsafe {
                        (self.ui.api.window_focus_widget)(self.ui.win, 0);
                    },
                    _ => {
                        let op = if dir && cmd.op != "lookupLocate" {
                            "open"
                        } else {
                            "locateResult"
                        };
                        return self.command(Command {
                            paths: vec![path],
                            ..Command::new(op)
                        });
                    }
                }
            }
            _ => {}
        }
        self.finder.publish(&self.ui)
    }
}

#[test]
fn elision_keeps_the_matched_ancestor() {
    let mut plan = Search::new("path:年度计划");
    let p = Path::new(
        r"E:\😀资料归档\年度计划\very-long-subdirectory\documents\project\archive\file.txt",
    );
    let s = parent_label(p, &mut plan);
    assert!(s.contains("年度计划"));
    assert_eq!(plan.highlights(&s, true)[1], 4);
}

#[test]
fn edit_cancels_before_debounce_and_rejects_old_batches() {
    let cancel = Cancel::default();
    let (tx, rx) = mpsc::sync_channel(1);
    assert!(tx.send(Batch::default()).is_ok());
    let mut f = Finder::default();
    f.query = "year".into();
    f.root = "root".into();
    f.base = 7;
    f.hits.push(Hit {
        path: "old.txt".into(),
        dir: false,
        size: 42,
        modified: None,
    });
    f.count = 1;
    f.pick = 8;
    f.active = true;
    f.running = true;
    f.pane = true;
    f.here = true;
    let (ack, _accepted) = mpsc::sync_channel(1);
    f.job = Some((cancel.clone(), rx, ack));
    f.editing_query("year");
    assert!(!cancel.stopped() && !f.editing);
    f.editing_query("year2");
    assert!(cancel.stopped() && !f.running && f.editing && f.job.is_none());
    assert!(matches!(
        tx.try_send(Batch::default()),
        Err(TrySendError::Disconnected(_))
    ));
    assert!(f.hit(8).is_none() && f.count == 0 && f.pick == 0);
    f.editing_query("year");
    assert!(f.editing && f.here && f.pane && f.root == "root");
    assert_eq!(f.base, 8);
    f.clear();
    assert!(!f.active && !f.editing && f.base == 8);
}

#[test]
fn handoff_waits_for_window_and_unblocks_on_edit_or_close() {
    use std::time::Duration;
    for action in ["poll", "edit", "close"] {
        let (out, rx) = mpsc::sync_channel(1);
        let (ack, accepted) = mpsc::sync_channel(1);
        let (wake, woken) = mpsc::sync_channel(1);
        let (result, returned) = mpsc::sync_channel(1);
        let mut f = Finder::default();
        f.active = true;
        f.pane = true;
        f.running = true;
        f.query = "year".into();
        f.job = Some((Cancel::default(), rx, ack));
        let keep_open = out.clone();
        let reader = std::thread::spawn(move || {
            let ok = deliver_batch(
                &out,
                &accepted,
                || wake.send(()).unwrap(),
                Batch {
                    seen: 42,
                    ..Default::default()
                },
            );
            result.send(ok).unwrap();
        });
        let timeout = Duration::from_secs(3);
        woken.recv_timeout(timeout).unwrap();
        assert_eq!(returned.try_recv(), Err(TryRecvError::Empty));
        match action {
            "poll" => {
                f.poll().unwrap();
                assert_eq!(f.seen, 42);
            }
            "edit" => f.editing_query("year2"),
            _ => drop(f),
        }
        assert_eq!(returned.recv_timeout(timeout).unwrap(), action == "poll");
        reader.join().unwrap();
        drop(keep_open);
    }
}
