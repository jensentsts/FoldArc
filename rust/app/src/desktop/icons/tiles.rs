//! One cancellable decoder per window, allocated on the first grid of pictures.
//! Only the mounted slice is requested. Shell icons remain usable throughout.
use super::*;
use foldarc::session::TileSource;
use foldarc_core::catalog::Cancel;
use std::io::Cursor;

const MAX_TILES: usize = 192;
type Results = Vec<(usize, Option<Vec<u8>>)>;
struct Request {
    source: TileSource,
    ids: Vec<usize>,
    cancel: Cancel,
    send: mpsc::SyncSender<Results>,
}

struct Job {
    received: mpsc::Receiver<Results>,
    cancel: Cancel,
}
impl Drop for Job {
    fn drop(&mut self) {
        self.cancel.stop();
    }
}

#[derive(Default)]
pub(super) struct Tiles {
    pub(super) dirty: bool,
    enabled: bool,
    source: Option<TileSource>,
    images: HashMap<usize, Option<Registered>>,
    wanted: Vec<usize>,
    serial: u64,
    running: Option<Job>,
    pipe: Option<mpsc::SyncSender<Request>>,
}

fn decode(request: &Request, id: usize) -> Option<Vec<u8>> {
    let preview = request.source.picture(id)?;
    if preview.size() > 16 << 20 {
        return None;
    }
    let data = preview.prefix(16 << 20, &request.cancel).ok()?;
    request.cancel.check().ok()?;
    let mut reader = image::ImageReader::new(Cursor::new(data))
        .with_guessed_format()
        .ok()?;
    let mut limits = image::Limits::default();
    limits.max_image_width = Some(8192);
    limits.max_image_height = Some(8192);
    limits.max_alloc = Some(64 << 20);
    reader.limits(limits);
    let image = reader.decode().ok()?;
    request.cancel.check().ok()?;
    let pixels = image.thumbnail(150, 150).into_rgba8();
    let mut png = Vec::new();
    PngEncoder::new(&mut png)
        .write_image(
            &pixels,
            pixels.width(),
            pixels.height(),
            ExtendedColorType::Rgba8,
        )
        .ok()?;
    Some(png)
}

fn decoder(address: usize) -> mpsc::SyncSender<Request> {
    let (send, rx) = mpsc::sync_channel::<Request>(1);
    let _ = thread::Builder::new()
        .name("picture-tiles".into())
        .spawn(move || {
            let wake = || unsafe {
                PostMessageW(address as HWND, WAKE, 0, 0);
            };
            while let Ok(request) = rx.recv() {
                let mut batch = Vec::new();
                let mut started = std::time::Instant::now();
                for (n, &id) in request.ids.iter().enumerate() {
                    if request.cancel.check().is_err() {
                        break;
                    }
                    let result = std::panic::catch_unwind(|| decode(&request, id))
                        .ok()
                        .flatten();
                    batch.push((id, result));
                    if n + 1 == request.ids.len()
                        || batch.len() >= 8
                        || started.elapsed().as_millis() >= 80
                    {
                        if request.send.send(std::mem::take(&mut batch)).is_err() {
                            break;
                        }
                        wake();
                        started = std::time::Instant::now();
                    }
                }
                drop(request);
                wake();
            }
        });
    send
}

impl Tiles {
    fn start(&mut self, ui: &Ui) {
        let Some(source) = &self.source else { return };
        let ids = self
            .wanted
            .iter()
            .copied()
            .filter(|id| !self.images.contains_key(id))
            .collect::<Vec<_>>();
        if ids.is_empty() {
            return;
        }
        let pipe = self.pipe.get_or_insert_with(|| decoder(ui.hwnd as usize));
        let (send, received) = mpsc::sync_channel(2);
        let cancel = Cancel::default();
        let request = Request {
            source: source.clone(),
            ids,
            cancel: cancel.clone(),
            send,
        };
        match pipe.try_send(request) {
            Ok(()) => self.running = Some(Job { received, cancel }),
            Err(mpsc::TrySendError::Full(_)) => self.dirty = true,
            Err(mpsc::TrySendError::Disconnected(_)) => self.pipe = None,
        }
    }
    fn receive(&mut self, ui: &Ui) -> bool {
        let Some(job) = &self.running else {
            return false;
        };
        match job.received.try_recv() {
            Ok(batch) => {
                for (id, data) in batch {
                    let image = data.map(|bytes| {
                        self.serial = self.serial.wrapping_add(1);
                        let name = format!("tile-{}.png", self.serial);
                        let bytes = bytes.into_boxed_slice();
                        register(ui, &name, &bytes);
                        (name, bytes)
                    });
                    self.images.insert(id, image);
                }
                true
            }
            Err(mpsc::TryRecvError::Empty) => false,
            Err(mpsc::TryRecvError::Disconnected) => {
                self.running = None;
                false
            }
        }
    }
}

pub(super) fn register(ui: &Ui, name: &str, bytes: &[u8]) {
    if let Ok(key) = CString::new(name) {
        unsafe {
            (ui.api.asset_register_blob)(key.as_ptr(), bytes.as_ptr().cast(), bytes.len());
        }
    }
}

impl Icons {
    fn prune(&mut self, ui: &Ui) {
        if self.tiles.images.is_empty() {
            return;
        }
        // Core UI borrows blob addresses. Detach before freeing any boxes,
        // then restore the process logo, shell art and still-visible images.
        unsafe {
            (ui.api.asset_reset)();
        }
        super::register_pending(ui);
        let Tiles { images, wanted, .. } = &mut self.tiles;
        images.retain(|id, _| wanted.contains(id));
        register(
            ui,
            "foldarc.png",
            include_bytes!("../../../../../src/ui/assets/foldarc.png"),
        );
        for (key, bytes) in self.cache.values().chain(images.values()).flatten() {
            register(ui, key, bytes);
        }
    }

    pub(in crate::desktop) fn tile_source(&mut self, ui: &Ui, source: Option<TileSource>) {
        if let (Some(old), Some(new)) = (&self.tiles.source, &source)
            && old.same_content(new)
        {
            return;
        }
        self.tiles.running = None;
        self.tiles.wanted.clear();
        self.tiles.source = source;
        self.tiles.dirty = true;
        self.prune(ui);
    }

    pub(in crate::desktop) fn tiles(
        &mut self,
        ui: &Ui,
        view: &mut Value,
        enabled: bool,
    ) -> Result<()> {
        let changed = self.tiles.dirty || self.tiles.enabled != enabled;
        if !changed && self.tiles.running.is_none() {
            return Ok(());
        }
        self.tiles.enabled = enabled;
        self.tiles.dirty = false;
        let Some(rows) = view.get_mut("rows").and_then(Value::as_array_mut) else {
            return Ok(());
        };
        if changed {
            let wanted: Vec<_> = rows
                .iter()
                .filter(|r| enabled && r["icon"] == "picture")
                .filter_map(|row| row["id"].as_u64().map(|id| id as usize))
                .take(MAX_TILES)
                .collect();
            if wanted != self.tiles.wanted {
                self.tiles.running = None;
                self.tiles.wanted = wanted;
                let missing = self
                    .tiles
                    .wanted
                    .iter()
                    .filter(|id| !self.tiles.images.contains_key(id))
                    .count();
                if !enabled || self.tiles.images.len() + missing > MAX_TILES {
                    self.prune(ui);
                }
            }
            if self.tiles.running.is_none() {
                self.tiles.start(ui);
            }
        }
        if !self.tiles.receive(ui) && !changed {
            return Ok(());
        }
        let mut repaint = false;
        for row in rows {
            let Some(id) = row["id"].as_u64() else {
                continue;
            };
            if enabled && let Some(Some((name, _))) = self.tiles.images.get(&(id as usize)) {
                if row["Tile"] != *name {
                    row["Tile"] = Value::String(name.clone());
                    repaint = true;
                }
            } else if !row["Tile"].is_null() {
                row["Tile"] = Value::Null;
                repaint = true;
            }
        }
        if repaint {
            ui.set(c"v", view)?;
            ui.paint();
        }
        Ok(())
    }
}
