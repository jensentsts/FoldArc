use super::*;
use serde_json::json;
use windows_sys::Win32::Foundation::{FILETIME, SYSTEMTIME};
use windows_sys::Win32::Storage::FileSystem::*;
use windows_sys::Win32::System::Time::FileTimeToSystemTime;

pub use foldarc::preferences::defaults;
pub fn about() -> Value {
    let license = include_str!("../../../../LICENSE")
        .lines()
        .next()
        .expect("FoldArc license title");
    json!({"Version":foldarc::VERSION,"Platform":"Rust · Windows x64","Author":"jensentsts","Copyright":"© 2026 FoldArc contributors",
        "Repository":"https://github.com/jensentsts/FoldArc", "Changes":[],
        "Credits":[{"Icon":"box","Name":"FoldArc","Role":"叠卷源代码","License":license},
        {"Icon":"display","Name":"Core UI 1.9.0","Role":"Windows 界面框架 · 果核团队","License":"MIT License"},
        {"Icon":"notice","Name":"全部第三方声明","Role":"组件、版权与许可原文","License":"THIRD_PARTY.txt"}]})
}
pub(super) fn modified(seconds: u64) -> String {
    let t = seconds
        .saturating_add(11644473600)
        .saturating_mul(10_000_000);
    let file = FILETIME {
        dwLowDateTime: t as u32,
        dwHighDateTime: (t >> 32) as u32,
    };
    let mut local = FILETIME::default();
    let mut dt = SYSTEMTIME::default();
    if unsafe {
        FileTimeToLocalFileTime(&file, &mut local) != 0
            && FileTimeToSystemTime(&local, &mut dt) != 0
    } {
        return format!(
            "{:04}-{:02}-{:02} {:02}:{:02}",
            dt.wYear, dt.wMonth, dt.wDay, dt.wHour, dt.wMinute
        );
    }
    String::new()
}
// Store only presentation metadata, never a live device, shell object or
// file handle. The workspace recreates this snapshot on navigation/refresh.
#[derive(Default)]
pub(super) struct DriveSnapshot(Option<Vec<Value>>);

fn enumerate_drives(v: &Value) -> Vec<Value> {
    let mut drives = Vec::new();
    for row in v["rows"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|r| r["icon"] == "drive")
    {
        let path = row["path"].as_str().unwrap_or_default();
        let letter = path.trim_end_matches('\\');
        let mut info = String::new();
        let mut used = 0.0;
        let mut caption = String::from("磁盘");
        let mut fs = [0_u16; 64];
        let name = wide(path);
        let mut total = 0;
        let mut free = 0;
        // Avoid waking removable disks and waiting for network drive timeouts.
        let drive_type = unsafe { GetDriveTypeW(name.as_ptr()) };
        if drive_type == 3 {
            caption = "本地磁盘".into();
            let mut label = [0u16; 261];
            unsafe {
                if GetVolumeInformationW(
                    name.as_ptr(),
                    label.as_mut_ptr(),
                    261,
                    null_mut(),
                    null_mut(),
                    null_mut(),
                    fs.as_mut_ptr(),
                    fs.len() as u32,
                ) != 0
                    && label[0] != 0
                {
                    caption = String::from_utf16_lossy(api::read_wide(label.as_ptr()));
                }
                if GetDiskFreeSpaceExW(name.as_ptr(), &mut free, &mut total, null_mut()) != 0
                    && total > 0
                {
                    used = 1.0 - free as f64 / total as f64;
                    info = format!(
                        "{:.2} GiB 可用，共 {:.2} GiB",
                        free as f64 / 1073741824.,
                        total as f64 / 1073741824.
                    );
                }
            }
        }
        let filesystem =
            String::from_utf16_lossy(&fs[..fs.iter().position(|&v| v == 0).unwrap_or(fs.len())]);
        let kind = match drive_type {
            2 => "可移动磁盘",
            3 => "本地磁盘",
            4 => "网络驱动器",
            5 => "光盘驱动器",
            6 => "内存盘",
            _ => "磁盘",
        };
        if caption == "磁盘" {
            caption = kind.into();
        }
        let title = format!("{caption} ({letter})");
        let mut properties = vec![json!({"label":"位置","value":path})];
        if !filesystem.is_empty() {
            properties.push(json!({"label":"文件系统","value":filesystem}));
        }
        if total > 0 {
            for (label, amount) in [
                ("容量", total),
                ("已用空间", total.saturating_sub(free)),
                ("可用空间", free),
            ] {
                properties.push(
                    json!({"label":label,"value":format!("{:.2} GiB",amount as f64/1073741824.)}),
                );
            }
        }
        let available = if total > 0 {
            format!("{:.2} GiB 可用", free as f64 / 1073741824.)
        } else {
            kind.to_owned()
        };
        drives.push(json!({"ID":drives.len(),"Hits":[],"filesystem":filesystem,"Name":letter,"Caption":caption,"Volume":format!("({letter})"),"path":path,"Info":info,"Used":used,"Low":used>0.9,"title":title,"kind":kind,"available":available,"properties":properties}));
    }

    places::extras(&mut drives);
    drives
}

impl DriveSnapshot {
    fn filter(
        &mut self,
        v: &Value,
        reuse: bool,
        enumerate: impl FnOnce(&Value) -> Vec<Value>,
    ) -> Vec<Value> {
        if !reuse {
            self.0 = None;
        }
        let rows = self.0.get_or_insert_with(|| enumerate(v));
        // Only an explicit view filter changes the visible items. Editing
        // a recursive search must never hide drives or rebind providers.
        let filter = v["locationFilter"].as_str().unwrap_or_default();
        if filter.is_empty() {
            return rows
                .iter()
                .enumerate()
                .map(|(i, row)| {
                    let mut entry = row.clone();
                    entry["ID"] = json!(i);
                    entry
                })
                .collect();
        }
        let mut query = foldarc_core::Search::new(filter);
        let mut filtered = Vec::with_capacity(rows.len());
        for row in rows.iter() {
            let name = row["title"].as_str().unwrap_or_default();
            let kind = row["kind"].as_str().unwrap_or_default();
            let device = row["Virtual"] == true;
            let path = if device {
                String::new()
            } else {
                row["path"].as_str().unwrap_or_default().replace('\\', "/")
            };
            let details = if device {
                kind.to_owned()
            } else {
                format!(
                    "{path} {} {kind}",
                    row["filesystem"].as_str().unwrap_or_default()
                )
            };
            let item = foldarc_core::locations::Entry {
                name,
                display_path: &path,
                details: &details,
                directory: true,
                ..Default::default()
            };
            if item.match_name(&mut query).is_none() {
                continue;
            }
            let mut visible = row.clone();
            visible["ID"] = json!(filtered.len());
            visible["Hits"] =
                json!(query.highlights(row["Caption"].as_str().unwrap_or_default(), false));
            filtered.push(visible);
        }
        filtered
    }
    pub(super) fn decorate(&mut self, v: &mut Value, reuse: bool) {
        let drives = if v["locationGrid"] == true {
            let drives = self.filter(v, reuse, enumerate_drives);
            let physical = drives.iter().filter(|d| d["Virtual"] != true).count();
            v["pairs"] = Value::Array(
            drives
                .iter()
                .map(|d| json!({"label":if d["Virtual"]==true{&d["title"]}else{&d["path"]},"value":d["available"]}))
                .collect(),
        );
            v["count"] = json!(drives.len());
            v["summary"] = if physical == drives.len() {
                json!(format!("{} 个驱动器", drives.len()))
            } else {
                json!(format!("当前 {} 项", drives.len()))
            };
            v["previewInfo"] = v["summary"].clone();
            drives
        } else {
            self.0 = None;
            Vec::new()
        };
        v["drives"] = Value::Array(drives);
        v["modified"] = json!(v["mtime"].as_u64().map(modified).unwrap_or_default());
        if let Some(rows) = v["rows"].as_array_mut() {
            for r in rows {
                r["modified"] = json!(r["mtime"].as_u64().map(modified).unwrap_or_default());
            }
        }
    }
}

pub fn decorate(v: &mut Value) {
    DriveSnapshot::default().decorate(v, false);
}

#[test]
fn explicit_filters_and_pending_search_share_one_device_snapshot() {
    let mut cache = DriveSnapshot::default();
    let make = |_: &Value| {
        vec![
            json!({"title":"数据 (D:)","Caption":"数据","path":"D:\\","kind":"本地磁盘","filesystem":"NTFS"}),
            json!({"title":"Phone","Caption":"Phone","path":"::secret","kind":"便携设备","Virtual":true}),
        ]
    };
    assert_eq!(
        cache
            .filter(&json!({"locationFilter":"data-no-result"}), false, make)
            .len(),
        0
    );
    let pending = cache.filter(&json!({"query":"MPCE"}), true, |_| {
        panic!("extra enumeration")
    });
    assert_eq!(pending.len(), 2);
    assert_eq!(pending[1]["ID"], 1);
    let only = cache.filter(&json!({"locationFilter":"phone"}), true, |_| {
        panic!("extra enumeration")
    });
    assert_eq!(only.len(), 1);
    assert_eq!(only[0]["ID"], 0);
    assert_eq!(only[0]["title"], "Phone");
    for (q, count) in [("path:secret", 0), ("NTFS", 1), ("path:D:/", 1), ("", 2)] {
        assert_eq!(
            cache
                .filter(&json!({"locationFilter":q}), true, |_| panic!(
                    "reopened device"
                ))
                .len(),
            count
        );
    }
    assert!(
        cache
            .filter(&json!({"locationFilter":""}), false, |_| vec![])
            .is_empty()
    );
}

use foldarc_core::formats::{self, CREATE, ORDER};
pub const EXT: [&str; ORDER.len()] = {
    let mut out = [""; ORDER.len()];
    let mut i = 0;
    while i < ORDER.len() {
        out[i] = CREATE[ORDER[i]];
        i += 1;
    }
    out
};
pub fn position(id: usize) -> usize {
    ORDER.iter().position(|&v| v == id).unwrap_or(0)
}
pub fn output_name(path: &std::path::Path, index: usize) -> PathBuf {
    let mut out = path.to_path_buf();
    let stem = formats::stem(path);
    if !stem.is_empty() {
        out.set_file_name(format!("{stem}.{}", EXT[index]));
    }
    out
}
// Only the body scales. The blank strip between items stays available for
// background gestures at every zoom level, including the compact density.
fn row_metrics(mode: usize, zoom: i32, compact: bool, tight: bool) -> (i32, i32) {
    let gap = if tight { 0 } else { 4 };
    let body = match mode {
        2 => return ((110 * zoom / 100).max(24), gap),
        3 => return ((148 * zoom / 100).max(24), gap),
        _ if compact => 26,
        1 => 32,
        _ => 34,
    };
    ((body * zoom / 100).max(24) + gap, gap)
}

// Width includes the inset around the tile, the two inner margins,
// two gaps, the checkbox, the artwork and the remaining text column.
#[derive(serde::Serialize)]
#[serde(rename_all = "PascalCase")]
pub(super) struct LocationGrid {
    pub(super) columns: i32,
    pub(super) tile: i32,
    icon: i32,
    bar: i32,
    height: i32,
}

impl LocationGrid {
    const INSET: i32 = 2;
    const PADDING: i32 = 6;
    const GAP: i32 = 8;
    const CHECK: i32 = 18;
    const CHROME: i32 = 2 * (Self::INSET + Self::PADDING + Self::GAP) + Self::CHECK;

    fn new(width: i32, zoom: i32) -> Self {
        let available = (width - 32).max(1);
        let icon = (48 * zoom / 100).clamp(36, 72);
        let minimum = Self::CHROME + icon + 152;
        let columns = (available / minimum).max(1);
        let tile = (available / columns).min(minimum + 36);
        Self {
            columns,
            tile,
            icon,
            bar: (tile - Self::CHROME - icon).max(1),
            height: (icon + 18).max(72),
        }
    }

    pub(super) fn on_check(x: f32, dy: f32) -> bool {
        let edge = Self::INSET + Self::PADDING + Self::CHECK + Self::GAP / 4;
        (0.0..=edge as f32).contains(&x) && dy.abs() <= ((Self::CHECK + Self::GAP) / 2) as f32
    }
}

#[test]
fn device_columns_do_not_overlap() {
    for zoom in [60, 100, 160, 200] {
        for width in (220..2200).step_by(7) {
            let g = LocationGrid::new(width, zoom);
            assert!(g.tile * g.columns <= width - 32 && g.bar > 0 && g.height >= g.icon);
            assert_eq!(g.icon + g.bar + 2 * (2 + 6 + 8) + 18, g.tile);
        }
    }
    assert!(LocationGrid::on_check(17., 0.));
    assert!(!LocationGrid::on_check(34., 0.));
    assert!(!LocationGrid::on_check(17., 16.));
}

impl Window {
    pub(super) fn prepare_output(&mut self) -> Result<()> {
        let path = std::path::Path::new(self.get("target"));
        let target = foldarc_core::volumes::base(path).map_or_else(
            || self.get("target").to_owned(),
            |p| p.to_string_lossy().into_owned(),
        );
        self.format = if self.is("saved") {
            formats::output(std::path::Path::new(&target))
                .map(position)
                .unwrap_or(0)
        } else {
            position(self.cfg["Format"].as_u64().unwrap_or_default() as usize)
        };
        self.ui.set(c"fmt", &self.format)?;
        self.ui.set(c"level", &self.cfg["Level"])?;
        self.level = level(self.cfg["Level"].as_u64().unwrap_or_default() as usize);
        self.initial_level = self.level;
        let dest = if self.is("saved") {
            target
        } else {
            format!("{}.{}", target.trim_end_matches(".zip"), EXT[self.format])
        };
        self.ui.set(c"destination", &dest)
    }
    pub(super) fn panel_sizes(&self) -> (i32, i32) {
        let width = self.width;
        let preferred = |k: &str, default: i32| {
            self.cfg[k]
                .as_i64()
                .filter(|n| *n > 0)
                .map_or(default, |n| n.min(1600) as i32)
        };
        let left = preferred("TreeWidth", (width * 19 / 100).clamp(201, 260))
            .clamp(170, (width * 2 / 5).max(170));
        let max_right = (width - if self.tree { left } else { 0 } - 282).max(210);
        let right =
            preferred("SideWidth", (width * 23 / 100).clamp(218, 420)).clamp(210, max_right);
        (left, right)
    }
    fn pane_width(&self) -> i32 {
        let width = self.width;
        let (tree, peek) = self.panel_sizes();
        let available = width
            - if self.tree { tree + 1 } else { 0 }
            - if self.peek && !self.expanded {
                peek + 1
            } else {
                0
            };
        available.max(1)
    }
    pub(super) fn split_range(&self) -> (i32, i32) {
        let (length, min) = if self.view["panes"]["Stacked"] == true {
            let r = self.bounds(c"paneArea");
            ((r.b - r.t).round() as i32, 100)
        } else {
            (self.pane_width(), 150)
        };
        let span = (length - 1).max(2);
        (span, min.min(span / 2))
    }
    pub(super) fn split_size(&self) -> (i32, i32) {
        let (span, min) = self.split_range();
        let ratio = self
            .pointer
            .split_ratio
            .unwrap_or_else(|| self.view["panes"]["Ratio"].as_i64().unwrap_or(500) as i32);
        let first = ((span * ratio + 500) / 1000).clamp(min, span - min);
        if self.view["panes"]["PeerLeft"] == true {
            (span - first, first)
        } else {
            (first, span - first)
        }
    }
    pub(super) fn column_area(&self) -> i32 {
        if self.split_visible() && self.view["panes"]["Stacked"] != true {
            self.split_size().0
        } else {
            self.pane_width()
        }
    }
    pub(super) fn location_grid(&self) -> LocationGrid {
        let zoom = self.cfg["Zoom"].as_i64().unwrap_or(100).clamp(70, 200);
        LocationGrid::new(self.column_area(), zoom as i32)
    }
    pub(super) fn layout(&self) -> Result<()> {
        let width = self.width;
        let (tree, side) = self.panel_sizes();
        let peek = if self.expanded { width } else { side };
        let area = self.column_area();
        let tight = self.cfg["TiledTight"] == true;
        let compact = self.cfg["Compact"] == true;
        let table = self.table();
        let slots = table.slots(self);
        let first = table.first();
        let zoom = self.cfg["Zoom"].as_i64().unwrap_or(100).clamp(70, 200) as i32;
        self.ui.set(c"shownCols", &table.visible)?;
        let tile = self.tile_width() as i32;
        let (h, gap) = row_metrics(self.mode, zoom, compact, tight);
        let cols = if self.mode >= 2 {
            ((area - 12) / tile).max(1) as usize
        } else {
            1
        };
        let (top, mounted, end) = self.virtual_padding(cols, h);
        let grid = json!({"Slots":slots,"First":first,"Mode":self.mode,"Height":h,"Gap":gap,"Zoom":zoom,
            "HintInset":if self.is("canUp"){h}else{0},"Tile":tile,"Columns":cols,"TileRows":mounted,"Top":top,"End":end,"IconSize":(if self.mode==3{86}else{60})*zoom/100,
            "Drive":self.location_grid()});
        let bar = toolbar_size(width, peek);
        self.ui.set(c"windowWidth", &width)?;
        self.ui.set(c"treeWidth", &tree)?;
        self.ui.set(c"side", &peek)?;
        self.ui.set(c"barSize", &bar)?;
        if self.split_visible() {
            let (_, peer_span) = self.split_size();
            let peer_width = if self.view["panes"]["Stacked"] == true {
                area
            } else {
                peer_span
            };
            let parked = self.table_for(peer_width);
            let mut peer_grid = grid.clone();
            peer_grid["Slots"] = json!(parked.slots(self));
            peer_grid["First"] = json!(parked.first());
            peer_grid["Columns"] = json!(if self.mode >= 2 {
                ((peer_width - 12) / tile).max(1)
            } else {
                1
            });
            peer_grid["Drive"] = json!(LocationGrid::new(peer_width, zoom));
            self.ui.set(c"peerSpan", &peer_span)?;
            self.ui.set(c"peerGrid", &peer_grid)?;
        }
        self.ui.set(c"grid", &grid)?;
        self.configure_glide(&grid);
        Ok(())
    }
}
pub fn level(value: usize) -> Level {
    match value {
        1 => Level::Fast,
        2 => Level::Max,
        3 => Level::Store,
        _ => Level::Normal,
    }
}

// Keep the search group tied to the preview width. The creation bar
// budgets only the actions it contains, including both section dividers.
fn toolbar_size(width: i32, peek: i32) -> Value {
    const TOOL: i32 = 30 + 5;
    const DIVIDER: i32 = 1 + 2 * 4 + 5;
    let (volume, format, level) = if width < 1000 {
        (83, 80, 83)
    } else {
        (110, 104, 106)
    };
    let new_item = if width >= 1050 { 86 } else { 50 };
    let save_label = width >= 990;
    let buttons = 4 + i32::from(width >= 960) + i32::from(width >= 1120);
    let left = 2 * 11 + buttons * TOOL + 2 * DIVIDER + new_item + 5 + 47 + 5;
    let right = 10 + 4 * 6 + 7 + 44 + if save_label { 60 } else { 0 };
    let password = (width - left - right - volume - format - level).clamp(140, 1050);
    json!({"Search":(peek-2).clamp(208,448),"Volume":volume,"Password":password,
        "Format":format,"Level":level,"SaveLabel":save_label})
}

#[test]
fn toolbar_keeps_search_independent_of_create_tools() {
    for width in (880..=2560).step_by(10) {
        let bar = toolbar_size(width, 302);
        assert_eq!(bar["Search"], 300);
        assert!(bar["Password"].as_i64().unwrap() >= 140);
        assert_eq!(bar["Password"], toolbar_size(width, 448)["Password"]);
    }
}

#[test]
fn row_density_and_hit_gaps() {
    assert_eq!(row_metrics(0, 100, false, false), (38, 4));
    assert_eq!(row_metrics(0, 100, false, true), (34, 0));
    assert_eq!(row_metrics(1, 100, false, false), (36, 4));
    assert_eq!(row_metrics(0, 100, true, false), (30, 4));
    assert_eq!(row_metrics(1, 100, true, true), (26, 0));
    assert_eq!(row_metrics(0, 150, false, false), (55, 4));
    assert_eq!(row_metrics(0, 70, true, false), (28, 4));
    assert_eq!(row_metrics(2, 100, false, false), (110, 4));
    assert_eq!(row_metrics(3, 100, true, true), (148, 0));
}
