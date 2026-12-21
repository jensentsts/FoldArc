//! Core UI owns the controls. Only the active video uses a child HWND.
//! No decoder, timer or temporary copy exists until the user presses Play.
use super::{Cancel, Command, Content, Preview, Result, Ui, Window};
use foldarc::preferences::cache;
use libloading::os::windows::Library;
use std::{
    ffi::c_void,
    io::Write,
    os::windows::ffi::OsStrExt,
    path::{Path, PathBuf},
    ptr::{null, null_mut},
    time::{Duration, Instant},
};
use windows::{
    Win32::{
        Media::MediaFoundation::{IMFPMediaPlayer, MFP_MEDIAPLAYER_STATE_PLAYING},
        System::Com::StructuredStorage::PROPVARIANT,
    },
    core::{GUID, Interface},
};
use windows_sys::Win32::{
    Foundation::HWND, System::LibraryLoader::LOAD_LIBRARY_SEARCH_SYSTEM32,
    UI::WindowsAndMessaging::*,
};

const TICKS: i64 = 10_000_000;
const STEPS: usize = 10_000;
const TIMER: usize = 0xFA23;
const POLL: Duration = Duration::from_millis(125);
const CLOCK: &str = "00:00  /  --:--";

fn kind(ext: &str) -> Option<bool> {
    match ext {
        "mp3" | "wav" | "aac" | "ogg" | "oga" | "m4a" | "wma" | "flac" | "opus" | "aiff" => {
            Some(false)
        }
        "mp4" | "m4v" | "webm" | "mkv" | "mov" | "avi" | "wmv" | "mpg" | "mpeg" | "ogv" => {
            Some(true)
        }
        _ => None,
    }
}

pub(super) struct Source {
    video: bool,
    file: File,
}

enum File {
    Local(PathBuf),
    Member(String, Vec<u8>),
}

pub(super) fn prepare(preview: &Preview, cancel: &Cancel) -> Option<Result<Content>> {
    let ext = Path::new(preview.filename())
        .extension()?
        .to_str()?
        .to_ascii_lowercase();
    let video = kind(&ext)?;
    Some((|| {
        cancel.check()?;
        let size = preview.size();
        if size == 0 {
            return Err("空文件".into());
        }
        if size > 96 << 20 {
            return Err("此类预览上限 96 MiB".into());
        }
        let file = if let Some(path) = preview.local_archive_path() {
            File::Local(std::path::absolute(path)?)
        } else {
            if size > 32 << 20 {
                return Err("包内媒体预览上限 32 MiB".into());
            }
            let data = preview.prefix(size as usize, cancel)?;
            cancel.check()?;
            if data.len() as u64 != size {
                return Err("未能完整读取媒体".into());
            }
            File::Member(ext, data)
        };
        Ok(Content::Media(Source { video, file }))
    })())
}

fn clock(ticks: i64) -> String {
    let s = ticks.max(0) / TICKS;
    if s >= 3600 {
        format!("{}:{:02}:{:02}", s / 3600, s / 60 % 60, s % 60)
    } else {
        format!("{:02}:{:02}", s / 60, s % 60)
    }
}

fn position(step: usize, duration: i64) -> i64 {
    ((step.min(STEPS) as i128 * duration.max(0) as i128) / STEPS as i128) as i64
}

struct Video(HWND);
impl Drop for Video {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe {
                DestroyWindow(self.0);
            }
        }
    }
}

struct Playback {
    // The IMFPMediaPlayer must be released before the child and its DLL.
    player: IMFPMediaPlayer,
    video: Video,
    _file: Option<tempfile::TempPath>,
    _dll: Library,
    owner: HWND,
    rect: [i32; 4],
    starting: Option<Instant>,
    pause_on_start: bool,
    seeking: Option<(Instant, i64)>,
    duration: i64,
    next_poll: Instant,
    last_clock: String,
    last_step: usize,
    last_playing: bool,
}

impl Drop for Playback {
    fn drop(&mut self) {
        unsafe {
            KillTimer(self.owner, TIMER);
            let _ = self.player.Shutdown();
        }
    }
}

impl Playback {
    fn open(ui: &Ui, source: &Source) -> Result<Self> {
        // Binding only the factory at runtime keeps Windows N installations
        // without the Media Feature Pack able to launch and browse normally.
        type Create = unsafe extern "system" fn(
            *const u16,
            i32,
            i32,
            *mut c_void,
            HWND,
            *mut *mut c_void,
        ) -> i32;
        let dll = unsafe { Library::load_with_flags("mfplay.dll", LOAD_LIBRARY_SEARCH_SYSTEM32) }
            .map_err(|_| "系统缺少媒体功能组件")?;
        let create = unsafe {
            *dll.get::<Create>(b"MFPCreateMediaPlayer\0")
                .map_err(|_| "无法启动系统播放器")?
        };
        let mut file = None;
        let path: &Path = match &source.file {
            File::Local(p) => p,
            File::Member(ext, bytes) => {
                let mut tmp = tempfile::Builder::new()
                    .prefix("FoldArc-media-")
                    .suffix(&format!(".{ext}"))
                    .tempfile_in(cache::directory(Some(cache::Kind::Preview))?)?;
                tmp.write_all(bytes)?;
                file.insert(tmp.into_temp_path())
            }
        };
        let name: Vec<u16> = path.as_os_str().encode_wide().chain([0]).collect();
        let mut video = Video(null_mut());
        if source.video {
            video.0 = unsafe {
                CreateWindowExW(
                    0,
                    windows_sys::core::w!("STATIC"),
                    null(),
                    WS_CHILD | WS_VISIBLE | WS_CLIPSIBLINGS | 4,
                    0,
                    0,
                    1,
                    1,
                    ui.hwnd,
                    null_mut(),
                    null_mut(),
                    null(),
                )
            };
            if video.0.is_null() {
                return Err("无法创建播放窗口".into());
            }
        }
        let mut raw = null_mut();
        let hr = unsafe { create(name.as_ptr(), 0, 0, null_mut(), video.0, &mut raw) };
        if hr < 0 || raw.is_null() {
            return Err("系统解码器无法播放此媒体".into());
        }
        // Successful factory returns one owned IMFPMediaPlayer reference.
        let player = unsafe { IMFPMediaPlayer::from_raw(raw) };
        let mut result = Self {
            player,
            video,
            _file: file,
            _dll: dll,
            owner: ui.hwnd,
            rect: [0; 4],
            starting: None,
            pause_on_start: false,
            seeking: None,
            duration: 0,
            next_poll: Instant::now(),
            last_clock: String::new(),
            last_step: 0,
            last_playing: false,
        };
        result.resize(ui);
        if unsafe { SetTimer(ui.hwnd, TIMER, POLL.as_millis() as u32, None) } == 0 {
            return Err("无法启动播放计时器".into());
        }
        Ok(result)
    }

    fn resize(&mut self, ui: &Ui) {
        if self.video.0.is_null() {
            return;
        }
        unsafe {
            let a = &ui.api;
            let r = (a.widget_get_rect)(ui.find(c"mediaHost"));
            let scale = (a.window_dpi_scale)(ui.win).max(0.5);
            let rect = [r.l, r.t, r.r - r.l, r.b - r.t].map(|v| (v * scale).round() as i32);
            if self.rect != rect {
                let [x, y, w, h] = rect;
                MoveWindow(self.video.0, x, y, w.max(1), h.max(1), 1);
                let _ = self.player.UpdateVideo();
                self.rect = rect;
            }
        }
    }

    fn volume(&self, level: usize, muted: bool) {
        // Videos with no audio stream do not expose a volume interface.
        unsafe {
            let _ = self.player.SetVolume(level.min(100) as f32 / 100.0);
            let _ = self.player.SetMute(muted);
        }
    }

    fn time(&self, total: bool) -> i64 {
        let value = unsafe {
            if total {
                self.player.GetDuration(&GUID::zeroed())
            } else {
                self.player.GetPosition(&GUID::zeroed())
            }
        };
        value
            .ok()
            .and_then(|v| i64::try_from(&v).ok())
            .unwrap_or(0)
            .max(0)
    }
    fn seek(&mut self, step: usize) -> Result<()> {
        if self.duration == 0 && step != 0 {
            return Err("此媒体暂不支持定位".into());
        }
        let target = position(step, self.duration);
        unsafe {
            self.player
                .SetPosition(&GUID::zeroed(), &PROPVARIANT::from(target))
        }
        .map_err(|_| "此媒体暂不支持定位")?;
        self.seeking = Some((Instant::now() + Duration::from_secs(2), target));
        self.next_poll = Instant::now();
        Ok(())
    }
    fn playing(&self) -> bool {
        unsafe { self.player.GetState() }.is_ok_and(|s| s == MFP_MEDIAPLAYER_STATE_PLAYING)
    }
    fn toggle(&mut self, restart: bool) -> Result<()> {
        self.next_poll = Instant::now();
        if !restart && self.starting.is_some_and(|until| Instant::now() < until) {
            self.pause_on_start = !self.pause_on_start;
            return Ok(());
        }
        self.pause_on_start = false;
        if restart {
            self.seek(0)?;
        }
        if self.playing() {
            if !restart {
                unsafe { self.player.Pause() }.map_err(|_| "无法暂停此媒体")?;
            }
        } else {
            unsafe { self.player.Play() }.map_err(|_| "无法播放此媒体")?;
            self.starting = Some(Instant::now() + Duration::from_secs(4));
        }
        Ok(())
    }
    fn update(&mut self, ui: &Ui) -> Result<()> {
        self.resize(ui);
        let now = Instant::now();
        if now < self.next_poll {
            return Ok(());
        }
        self.next_poll = now + POLL;
        let mut playing = self.playing();
        if let Some(until) = self.starting {
            if !playing && now < until {
                playing = !self.pause_on_start
            } else {
                self.starting = None;
                if playing && self.pause_on_start {
                    self.pause_on_start = false;
                    playing = unsafe { self.player.Pause() }.is_err();
                }
            }
        }
        let mut dirty = false;
        if playing != self.last_playing {
            ui.set(c"playing", &playing)?;
            self.last_playing = playing;
            dirty = true;
        }
        if self.duration == 0 {
            self.duration = self.time(true)
        }
        let mut elapsed = self.time(false);
        let end = if self.duration > 0 {
            // Seek completion is asynchronous. Ignore a stale position for
            // up to two seconds rather than snapping the thumb backwards.
            if let Some((until, target)) = self.seeking
                && now < until
                && !(-1_000_000..=15_000_000).contains(&(elapsed - target))
            {
                elapsed = target;
            } else {
                self.seeking = None;
            }
            elapsed = elapsed.min(self.duration);
            let step = ((elapsed as f64 / self.duration as f64) * STEPS as f64).round() as usize;
            if self.last_step != step {
                self.last_step = step;
                ui.set(c"mediaStep", &step)?;
                dirty = true;
            }
            clock(self.duration)
        } else {
            "--:--".to_owned()
        };
        let label = format!("{}  /  {end}", clock(elapsed));
        if self.last_clock != label {
            ui.set(c"mediaTime", &label)?;
            ui.set(c"canSeek", &(self.duration > 0))?;
            self.last_clock = label;
            dirty = true;
        }
        if dirty {
            unsafe {
                (ui.api.window_invalidate)(ui.win);
            }
        }
        Ok(())
    }
}

pub(super) struct Player {
    active: Option<Playback>,
    source: Option<Source>,
    serial: u64,
    level: usize,
    muted: bool,
}
impl Default for Player {
    fn default() -> Self {
        Self {
            active: None,
            source: None,
            serial: 0,
            level: 75,
            muted: false,
        }
    }
}
impl Player {
    fn stop(&mut self, ui: &Ui) -> Result<()> {
        if self.active.take().is_some() {
            ui.set(c"canSeek", &false)?;
            ui.set(c"playing", &false)?;
            ui.set(c"mediaStep", &0)?;
            ui.set(c"mediaTime", &CLOCK)?;
        }
        Ok(())
    }
    pub(super) fn clear(&mut self, ui: &Ui) -> Result<()> {
        self.stop(ui)?;
        self.source = None;
        Ok(())
    }
    pub(super) fn set(&mut self, ui: &Ui, data: Source) -> Result<()> {
        self.stop(ui)?;
        self.serial = self.serial.wrapping_add(1);
        ui.set(c"mediaSerial", &self.serial.to_string())?;
        ui.set(c"preview", &if data.video { "video" } else { "audio" })?;
        self.source = Some(data);
        Ok(())
    }
    fn control(&mut self, ui: &Ui, cmd: &Command) -> Result<()> {
        let Some(source) = &self.source else {
            return Ok(());
        };
        if !cmd.value.is_empty() && cmd.value.parse::<u64>().ok() != Some(self.serial) {
            return Ok(());
        }
        match cmd.op.as_str() {
            "muteMedia" | "volumeMedia" => {
                if cmd.op == "volumeMedia" {
                    self.level = cmd.id.min(100);
                    self.muted = false;
                } else if self.level == 0 {
                    self.level = 75;
                    self.muted = false;
                } else {
                    self.muted = !self.muted;
                }
                if let Some(player) = &self.active {
                    player.volume(self.level, self.muted);
                }
                ui.set(c"muted", &(self.muted || self.level == 0))?;
                ui.set(c"soundLevel", &self.level)?;
            }
            "seekMedia" => {
                if let Some(player) = &mut self.active {
                    player.seek(cmd.id)?;
                }
            }
            "playMedia" | "restartMedia" => {
                if let Some(player) = &mut self.active {
                    player.toggle(cmd.op == "restartMedia")?;
                } else {
                    let mut player = Playback::open(ui, source)?;
                    player.volume(self.level, self.muted);
                    player.toggle(false)?;
                    self.active = Some(player);
                }
            }
            _ => {}
        }
        Ok(())
    }
}

impl Window {
    pub(super) fn media_command(&mut self, cmd: &Command) -> Result<()> {
        if self.settings || self.modal_open() || self.is("home") {
            return Ok(());
        }
        if self.animation.is_some() {
            return self.animation_command(cmd);
        }
        // The untagged Space action still opens Quick Look on other files.
        if cmd.op == "playMedia"
            && cmd.value.is_empty()
            && self.media.source.is_none()
            && (self.expanded || (!self.is("desk") && !self.finder.pane))
        {
            return self.command(Command::new(if self.expanded {
                "collapsePeek"
            } else {
                "expandPeek"
            }));
        }
        if self.peek || self.expanded {
            self.media.control(&self.ui, cmd)?;
        }
        Ok(())
    }
    pub(super) fn tick_media(&mut self) -> Result<()> {
        if self.media.active.is_none() {
            return Ok(());
        }
        if self.settings
            || self.modal_open()
            || !(self.peek || self.expanded)
            || self.closed
            || self.is("home")
        {
            return self.media.stop(&self.ui);
        }
        if let Some(player) = &mut self.media.active {
            player.update(&self.ui)?;
        }
        Ok(())
    }

    // A silent four-second PCM file exercises the real preview worker, with
    // an optional decoder check on machines with a Windows audio endpoint.
    pub(super) fn verify_media(&mut self, out: &Path) -> Result<()> {
        let folder = out.join("媒体示例");
        std::fs::create_dir(&folder)?;
        let bytes = 4 * 8000 * 2_u32;
        let mut sample = Vec::from(*b"RIFF");
        sample.extend_from_slice(&(bytes + 36).to_le_bytes());
        sample.extend_from_slice(b"WAVEfmt ");
        sample.extend_from_slice(&16_u32.to_le_bytes());
        sample.extend_from_slice(&[1, 0, 1, 0]);
        sample.extend_from_slice(&8000_u32.to_le_bytes());
        sample.extend_from_slice(&16000_u32.to_le_bytes());
        sample.extend_from_slice(&[2, 0, 16, 0]);
        sample.extend_from_slice(b"data");
        sample.extend_from_slice(&bytes.to_le_bytes());
        sample.resize(44 + bytes as usize, 0);
        std::fs::write(folder.join("静音.wav"), sample)?;
        self.command(Command::open(vec![folder]))?;
        self.wait_ready()?;
        let id = self.view["rows"][0]["id"]
            .as_u64()
            .ok_or("未列出媒体示例")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        self.wait_for_media(|media| media.source.is_some())?;
        self.click(c"muteMedia", false)?;
        if !self.media.muted || self.media.active.is_some() {
            return Err("预览不应自动播放".into());
        }
        self.media_slider(c"mediaVolume", 0.)?;
        if self.media.level != 0 {
            return Err("音量控件没有生效".into());
        }
        if std::env::var("FOLDARC_VERIFY_MEDIA").as_deref() == Ok("1") {
            self.click(c"playMedia", false)?;
            self.wait_for_media(|media| {
                media
                    .active
                    .as_ref()
                    .is_some_and(|p| p.duration > 0 && p.playing())
            })?;
            self.click(c"playMedia", false)?;
            self.wait_for_media(|media| {
                media
                    .active
                    .as_ref()
                    .is_some_and(|p| !p.playing() && p.starting.is_none())
            })?;
            self.media_slider(c"mediaSeek", 5000.)?;
            self.wait_for_media(|media| {
                media
                    .active
                    .as_ref()
                    .is_some_and(|p| (4500..=5500).contains(&p.last_step) && p.seeking.is_none())
            })?;
            self.shot(out, "media-seek")?;
            self.click(c"restartMedia", false)?;
            self.wait_for_media(|media| {
                media
                    .active
                    .as_ref()
                    .is_some_and(|p| p.playing() && p.last_step < 2500)
            })?;
        }
        self.shot(out, "media")?;
        if let Some(video) = std::env::var_os("FOLDARC_VERIFY_VIDEO") {
            let folder = out.join("视频示例");
            std::fs::create_dir(&folder)?;
            std::fs::copy(video, folder.join("预览.mp4"))?;
            self.command(Command::open(vec![folder]))?;
            self.wait_ready()?;
            if self.media.active.is_some() {
                return Err("音频没有停止".into());
            }
            let id = self.view["rows"][0]["id"].as_u64().ok_or("没有视频示例")? as usize;
            self.command(Command {
                id,
                ..Command::new("select")
            })?;
            self.wait_for_media(|m| m.source.as_ref().is_some_and(|s| s.video))?;
            self.shot(out, "video-ready")?;
            self.click(c"playMedia", false)?;
            self.wait_for_media(|m| {
                m.active
                    .as_ref()
                    .is_some_and(|p| p.playing() && p.rect[2] > 120 && p.rect[3] > 80)
            })?;
            let width = self.media.active.as_ref().ok_or("未能创建视频窗口")?.rect[2];
            self.click(c"expandPeek", false)?;
            self.ui.paint();
            self.wait_for_media(|m| m.active.as_ref().is_some_and(|p| p.rect[2] > width))?;
            self.click(c"dockPeek", false)?;
            self.ui.paint();
            self.wait_for_media(|m| m.active.as_ref().is_some_and(|p| p.rect[2] == width))?;
        }
        self.command(Command::open(vec![out.join("预览示例")]))?;
        self.wait_ready()?;
        if self.media.active.is_some() || self.media.source.is_some() {
            return Err("切换文件后播放没有停止".into());
        }
        Ok(())
    }
    fn media_slider(&mut self, id: &std::ffi::CStr, value: f32) -> Result<()> {
        self.ui.paint();
        if unsafe { (self.ui.api.debug_slider_set)(self.ui.win, self.ui.find(id), value) } != 0 {
            return Err(format!("找不到媒体滑块 {id:?}").into());
        }
        self.wait_ready()
    }
    fn wait_for_media(&mut self, ready: impl Fn(&Player) -> bool) -> Result<()> {
        let start = Instant::now();
        loop {
            self.wait_ready()?;
            if ready(&self.media) {
                return Ok(());
            }
            if start.elapsed() > Duration::from_secs(5) {
                let details = self
                    .media
                    .active
                    .as_ref()
                    .map(|p| (p.playing(), p.rect, p.last_step, p.last_clock.clone()));
                return Err(format!(
                    "媒体预览未按预期更新 expanded={} 状态 {details:?}",
                    self.expanded
                )
                .into());
            }
            std::thread::sleep(Duration::from_millis(10));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn media_formats_and_timing() {
        assert_eq!(kind("mp4"), Some(true));
        assert_eq!(kind("opus"), Some(false));
        assert_eq!(kind("xml"), None);
        assert_eq!(kind("m3u8"), None);
        assert_eq!(clock(-1), "00:00");
        assert_eq!(clock(TICKS * 3662), "1:01:02");
        assert_eq!(position(5000, TICKS * 4), TICKS * 2);
        assert_eq!(position(usize::MAX, i64::MAX), i64::MAX);
        let ticks = PROPVARIANT::from(2_i64 * TICKS);
        assert_eq!(i64::try_from(&ticks).unwrap(), 2 * TICKS);
    }
}
