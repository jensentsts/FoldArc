//! Providers and devices have an Explorer parsing name, never a writable
//! PathBuf in the file catalog. Only explicit opens bind the provider.
use super::*;
use libloading::os::windows::Library;
use serde_json::json;
use std::path::Path;
use windows_sys::Win32::UI::WindowsAndMessaging::HICON;

pub(super) fn extras(drives: &mut Vec<Value>) {
    let Ok(lib) = Library::open_already_loaded("core-ui.dll") else {
        return;
    };
    type List = unsafe extern "C" fn(*mut u16, u32) -> u32;
    let Ok(list) = (unsafe { lib.get::<List>(b"ui_foldarc_locations\0") }) else {
        return;
    };
    let mut buf = vec![0u16; 4096];
    for _ in 0..3 {
        let n = unsafe { list(buf.as_mut_ptr(), buf.len() as u32) } as usize;
        if n > 1 << 22 {
            return;
        }
        if n > buf.len() {
            buf.resize(n, 0);
            continue;
        }
        let mut fields = buf[..n].split(|&c| c == 0).map(String::from_utf16_lossy);
        while let (Some(label), Some(path), Some(tag)) =
            (fields.next(), fields.next(), fields.next())
        {
            let device = tag == "device";
            let kind = if device {
                "便携设备"
            } else {
                "系统入口"
            };
            drives.push(json!({"ID":drives.len(),"Name":path,"path":path,"Caption":label,"Volume":"","Hits":[],
                "Info":kind,"title":label,"kind":kind,"available":kind,"op":"namespace",
                "Virtual":true,"Device":device,"properties":[]}));
        }
        return;
    }
}

pub(super) fn resource_icon(path: &str) -> Option<HICON> {
    let lib = Library::open_already_loaded("core-ui.dll").ok()?;
    type Icon = unsafe extern "C" fn(*const u16) -> HICON;
    let icon = unsafe { lib.get::<Icon>(b"ui_foldarc_location_icon\0") }.ok()?;
    Some(unsafe { icon(api::wide(path).as_ptr()) })
}

pub(super) fn resolve(address: &str) -> Option<(i32, String)> {
    let text = address.trim();
    if text.contains(['\0', '\n', '\r']) || text.is_empty() {
        return None;
    }
    let lib = Library::open_already_loaded("core-ui.dll").ok()?;
    type Resolve = unsafe extern "C" fn(*const u16, *mut u16, u32) -> i32;
    let resolve = unsafe { lib.get::<Resolve>(b"ui_foldarc_resolve\0") }.ok()?;
    let mut buf = vec![0u16; 32768];
    let kind = unsafe { resolve(api::wide(text).as_ptr(), buf.as_mut_ptr(), buf.len() as u32) };
    if kind == 0 {
        return None;
    }
    let n = buf.iter().position(|&x| x == 0)?;
    Some((kind, String::from_utf16_lossy(&buf[..n])))
}

pub(super) fn browse(owner: windows_sys::Win32::Foundation::HWND, path: &Path) -> Result<()> {
    type Browse = unsafe extern "C" fn(windows_sys::Win32::Foundation::HWND, *const u16) -> i32;
    if let Ok(lib) = Library::open_already_loaded("core-ui.dll")
        && let Ok(open) = unsafe { lib.get::<Browse>(b"ui_foldarc_browse\0") }
    {
        let s = wide(&path.to_string_lossy());
        match unsafe { open(owner, s.as_ptr()) } {
            0 => return Ok(()),
            1 => {}
            hr => return Err(format!("无法访问该位置，请检查连接和设备授权 (0x{hr:08X})").into()),
        }
    }
    shell::open_external(owner, path)
}

impl Window {
    pub(super) fn location_set(&self) -> Vec<bool> {
        self.view["drives"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|r| r["Picked"] == true)
            .collect()
    }
    pub(super) fn location_paths(&self) -> String {
        self.view["drives"]
            .as_array()
            .into_iter()
            .flatten()
            .filter(|r| r["Picked"] == true)
            .filter_map(|r| r["path"].as_str())
            .collect::<Vec<_>>()
            .join("\r\n")
    }
    pub(super) fn mark_locations(&mut self, set: &[bool], current: usize) -> Result<()> {
        let idx = apply_selection(&mut self.view, set, current);
        self.workers.icons.decorate(&mut self.view);
        self.ui.set(c"drivePicked", &idx.map_or(0, |id| id + 1))?;
        self.ui.set(c"v", &self.view)?;
        self.sync_file_commands()?;
        self.ui.paint();
        Ok(())
    }

    pub(super) fn select_locations(&mut self, c: &Command) -> Result<()> {
        let mut set = self.location_set();
        let i = c.id;
        let mut anchor = self.view["driveAnchor"].as_u64().map(|i| i as usize);
        let op = if c.op == "pickDrive" {
            "select"
        } else {
            c.op.as_str()
        };
        if !foldarc::locations::select_visible(&mut set, &mut anchor, op, i, c.multi, c.range) {
            return Ok(());
        }
        self.view["driveAnchor"] = json!(anchor);
        self.mark_locations(&set, i)
    }
    pub(super) fn open_location(&mut self, id: usize) -> Result<()> {
        let Some(item) = self.view["drives"].get(id) else {
            return Ok(());
        };
        let Some(path) = item["path"].as_str() else {
            return Ok(());
        };
        if item["Virtual"] == true {
            return browse(self.ui.hwnd, Path::new(path));
        }
        self.command(Command {
            value: path.to_string(),
            ..Command::new("address")
        })
    }
}

pub(super) fn select_item(view: &mut Value, i: usize, c: &Command) {
    let mut set = view["drives"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|r| r["Picked"] == true)
        .collect::<Vec<_>>();
    let mut anchor = view["driveAnchor"].as_u64().map(|i| i as usize);
    if foldarc::locations::select_visible(&mut set, &mut anchor, "select", i, c.multi, c.range) {
        view["driveAnchor"] = json!(anchor);
        apply_selection(view, &set, i);
    }
}

fn apply_selection(view: &mut Value, set: &[bool], current: usize) -> Option<usize> {
    let rows = view["drives"].as_array_mut()?;
    if rows.len() != set.len() {
        return None;
    }
    for (row, on) in rows.iter_mut().zip(set) {
        row["Picked"] = Value::Bool(*on)
    }
    let count = set.iter().filter(|&&v| v).count();
    let idx = if set.get(current) == Some(&true) {
        Some(current)
    } else {
        set.iter().position(|&v| v)
    };
    let total = rows.len();
    let base = if rows.iter().any(|r| r["Virtual"] == true) {
        format!("当前 {total} 项")
    } else {
        format!("{total} 个驱动器")
    };
    let mut summary = base.clone();
    if count > 0 {
        summary += &format!("   ·   已选 {count}")
    }
    let (title, info, footer, pairs, path) = if let Some(i) = idx
        && count == 1
    {
        let row = &rows[i];
        (
            row["title"].clone(),
            row["kind"].clone(),
            if row["Virtual"] == true {
                ""
            } else {
                "双击打开驱动器"
            },
            row["properties"].clone(),
            row["path"].clone(),
        )
    } else {
        let pairs=rows.iter().filter(|r|count==0||r["Picked"]==true)
                .map(|r|json!({"label":if r["Virtual"]==true||count>0{&r["title"]}else{&r["path"]},"value":r["available"]})).collect();
        let (title, info) = if count == 0 {
            (view["title"].clone(), json!(base))
        } else {
            (json!(format!("已选 {count} 项")), json!("批量选择"))
        };
        (title, info, "", Value::Array(pairs), Value::Null)
    };
    view["pickedDrivePath"] = path;
    view["previewTitle"] = title;
    view["previewInfo"] = info;
    view["previewFooter"] = json!(footer);
    view["pairs"] = pairs;
    view["summary"] = json!(summary);
    view["driveCount"] = json!(count);
    view["selected"] = json!(count);
    view["locationFocus"] = json!(idx);

    idx
}

// A drive-letter, Shell parsing name or live device interface is the stable
// key within this snapshot. Never transfer a pick to the next tile by index.
pub(super) fn restore(old: &Value, view: &mut Value) {
    if old["locationGrid"] != true
        || view["locationGrid"] != true
        || (old["systemId"].is_string() && old["systemId"] != view["systemId"])
        || old["driveCount"].as_u64().unwrap_or(0) == 0
    {
        return;
    }
    let Some(rows) = view["drives"].as_array() else {
        return;
    };
    let keys = old["drives"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|row| row["Picked"] == true)
        .filter_map(|row| row["path"].as_str())
        .collect::<std::collections::HashSet<_>>();
    let picked = rows
        .iter()
        .map(|r| r["path"].as_str().is_some_and(|p| keys.contains(p)))
        .collect::<Vec<_>>();
    let remap = |field: &str| {
        let id = old[field].as_u64()? as usize;
        let key = old["drives"][id]["path"].as_str()?;
        rows.iter().position(|r| r["path"] == key)
    };
    let focus = remap("locationFocus");
    let anchor = remap("driveAnchor");
    let id = apply_selection(view, &picked, focus.unwrap_or(usize::MAX));
    view["driveAnchor"] = json!(anchor.or(id));
}
#[test]
fn retains_identity_across_device_changes() {
    let old = json!({"locationGrid":true,"drives":[{"path":"A","Picked":true},{"path":"B"},{"path":"C","Picked":true}],"driveAnchor":0,"locationFocus":2,"driveCount":2});
    let mut new = json!({"locationGrid":true,"drives":[{"path":"C"},{"path":"A"},{"path":"D"}]});
    restore(&old, &mut new);
    assert_eq!(new["driveCount"], 2);
    assert_eq!(new["locationFocus"], 0);
    assert_eq!(new["driveAnchor"], 1);
    assert_eq!(new["drives"][2]["Picked"], false);
    let mut unplugged = json!({"locationGrid":true,"drives":[{"path":"A"},{"path":"D"}]});
    restore(&new, &mut unplugged);
    assert_eq!(unplugged["pickedDrivePath"], "A");
}

#[test]
fn different_providers_never_inherit_a_selection() {
    let old = json!({"locationGrid":true,"systemId":"one","drives":[{"path":"A","Picked":true}],"driveCount":1});
    let mut other = json!({"locationGrid":true,"systemId":"two","drives":[{"path":"A"}]});
    restore(&old, &mut other);
    assert!(other["drives"][0]["Picked"].is_null());
    other["title"] = json!("Locations");
    apply_selection(&mut other, &[false], 0);
    assert_eq!(other["previewTitle"], "Locations");
}

pub(super) struct Capabilities;
impl Capabilities {
    pub(super) fn for_view(view: &Value) -> foldarc::locations::Actions {
        use foldarc::locations::{Actions, SystemLocation};
        if view["locationGrid"] == true {
            view["systemId"]
                .as_str()
                .and_then(SystemLocation::parse)
                .unwrap_or_else(SystemLocation::root)
                .actions()
        } else {
            Actions::DIRECTORY
        }
    }
}

#[test]
fn toolbar_and_keyboard_share_provider_permissions() {
    let locations = Capabilities::for_view(&json!({"locationGrid": true}));
    let folder = Capabilities::for_view(&json!({"local": true}));
    for name in [
        "newMenu",
        "newFolder",
        "deleteLocal",
        "paste",
        "viewMenu",
        "compress",
    ] {
        assert!(!locations.allows(name));
        assert!(folder.allows(name));
    }
    for name in [
        "invert",
        "copyAddress",
        "paneSplit",
        "paneSelect",
        "refresh",
    ] {
        assert!(locations.allows(name));
    }
}
