use super::*;
use serde_json::json;
use windows_sys::Win32::Foundation::{FILETIME, SYSTEMTIME};
use windows_sys::Win32::Storage::FileSystem::*;
use windows_sys::Win32::System::Time::FileTimeToSystemTime;

pub use foldarc::preferences::defaults;
pub fn about() -> Value {
    json!({"Version":foldarc::VERSION,"Platform":"Windows x64","Author":"jensentsts","Copyright":"© 2026 FoldArc contributors",
        "Repository":"https://github.com/jensentsts/FoldArc","Changes":[
            {"Version":"Rust 4","Summary":"加入密码与缓存、媒体播放、资源管理器集成，改进窗口间拖放与缩放适配。"},
            {"Version":"Rust 3","Summary":"恢复工作台往返、侧键导航、右键菜单、压缩包目录预览和光标效果。"},
            {"Version":"Rust 2","Summary":"加入分卷、嵌套压缩包、预览插件、剪切板历史、中转站和系统拖放。"},
            {"Version":"Rust 1","Summary":"在同一窗口浏览文件夹、编辑多个压缩包，支持 ZIP、7Z、TAR 和 TAR.GZ。"},
            {"Version":"1.6.2","Summary":"优化窗口缩放、文件列表与拖放，支持预览插件。"}],
        "Credits":[{"Icon":"box","Name":"FoldArc","Role":"叠卷源代码","License":"MIT License"},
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
pub fn decorate(v: &mut Value) {
    let mut drives = Vec::new();
    if v["computer"] == true {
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
            let name = wide(path);
            let mut total = 0;
            let mut free = 0;
            // Avoid waking removable disks and waiting for network drive timeouts.
            if unsafe { GetDriveTypeW(name.as_ptr()) } == 3 {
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
                        null_mut(),
                        0,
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
            drives.push(json!({"ID":drives.len(),"Name":letter,"Caption":caption,"Volume":format!("({letter})"),"path":path,"Info":info,"Used":used,"Low":used>0.9}));
        }
        v["summary"] = json!(format!("{} 个驱动器", drives.len()));
    }
    v["drives"] = json!(drives);
    v["modified"] = json!(v["mtime"].as_u64().map(modified).unwrap_or_default());
    if let Some(rows) = v["rows"].as_array_mut() {
        for r in rows {
            r["modified"] = json!(r["mtime"].as_u64().map(modified).unwrap_or_default());
        }
    }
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
impl Window {
    pub(super) fn prepare_output(&mut self) -> Result<()> {
        let path = std::path::Path::new(self.get("target"));
        let target = foldarc_core::volumes::base(path).map_or_else(
            || self.get("target").to_owned(),
            |p| p.to_string_lossy().into_owned(),
        );
        self.format = if self.is("saved") {
            EXT.iter()
                .position(|ext| target.to_lowercase().ends_with(&format!(".{ext}")))
                .unwrap_or(0)
        } else {
            position(self.cfg["Format"].as_u64().unwrap_or_default() as usize)
        };
        self.ui.set(c"fmt", &self.format)?;
        self.ui.set(c"level", &self.cfg["Level"])?;
        self.level = level(self.cfg["Level"].as_u64().unwrap_or_default() as usize);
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
    pub(super) fn layout(&self) -> Result<()> {
        let width = self.width;
        let (tree, side) = self.panel_sizes();
        let peek = if self.expanded { width } else { side };
        let area = (width
            - if self.tree { tree + 1 } else { 0 }
            - if self.peek && !self.expanded {
                peek + 1
            } else {
                0
            })
        .max(260);
        let tight = self.cfg["TiledTight"] == true;
        let compact = self.cfg["Compact"] == true;
        let mut sizes = [0, 74, 98, 98, 152];
        let hidden = self.cfg["HiddenColumns"].as_u64().unwrap_or(0);
        for (i, s) in sizes.iter_mut().enumerate() {
            if hidden & (1 << i) != 0 {
                *s = 0;
            }
        }
        let zoom = self.cfg["Zoom"].as_i64().unwrap_or(100).clamp(70, 160) as i32;
        self.ui.set(
            c"shownCols",
            &[
                true,
                hidden & 2 == 0,
                hidden & 4 == 0,
                hidden & 8 == 0 && self.cfg["HidePacked"] != true,
                hidden & 16 == 0,
            ],
        )?;
        if self.is("local") || self.cfg["HidePacked"] == true {
            sizes[3] = 0;
        }
        for i in [4, 3, 1, 2] {
            if self.mode == 1 || area - sizes.iter().sum::<i32>() < 260 {
                sizes[i] = 0;
            }
        }
        sizes[0] = area - 86 - sizes.iter().sum::<i32>();
        let mut slots = Vec::new();
        for (i, (key, title)) in [
            ("name", "名称"),
            ("type", "类型"),
            ("size", "大小"),
            ("packed", "压缩后"),
            ("modified", "修改时间"),
        ]
        .into_iter()
        .enumerate()
        {
            slots.push(json!({"Key":key,"Title":title,"Width":sizes[i]}));
        }
        let tile = (if self.mode == 3 { 158 } else { 114 }) * zoom / 100;
        let h = match self.mode {
            2 => 110,
            3 => 148,
            _ if compact => 26,
            _ => {
                if tight {
                    29
                } else {
                    34
                }
            }
        };
        let h = (h * zoom / 100).max(24);
        let count =
            self.view["rows"].as_array().map_or(0, Vec::len) + usize::from(self.is("canUp"));
        let cols = ((area - 16) / tile).max(1) as usize;
        let drive_cols = ((area - 18) / 244).max(1);
        let drive_tile = ((area - 20) / drive_cols).clamp(230, 302);
        let grid = json!({"Slots":slots,"First":0,"Mode":self.mode,"Height":h,"Gap":if tight{0}else{4},"Zoom":zoom,
            "HintInset":if self.is("canUp"){h}else{0},"Tile":tile,"TileRows":count.div_ceil(cols),"IconSize":(if self.mode==3{86}else{60})*zoom/100,
            "Drive":{"Columns":drive_cols,"Tile":drive_tile,"Bar":drive_tile-76,"Icon":48,"Height":76}});
        let bar = json!({"Search":(peek-2).clamp(208,448),"Volume":if width<1000{83}else{110},"Password":(width-857).clamp(80,1050),
            "Format":if width<1000{80}else{104},"Level":if width<1000{83}else{106},"SaveLabel":width>=990});
        self.ui.set(c"windowWidth", &width)?;
        self.ui.set(c"treeWidth", &tree)?;
        self.ui.set(c"side", &peek)?;
        self.ui.set(c"barSize", &bar)?;
        self.ui.set(c"grid", &grid)?;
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
