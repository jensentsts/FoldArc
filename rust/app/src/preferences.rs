//! Store preferences separately from stable releases. Never persist secrets,
//! file names, application bindings, or paths from the active window.
use foldarc_core::catalog::Result;
use serde_json::{Value, json};
use std::{
    fs,
    io::Write,
    path::{Path, PathBuf},
};

pub fn profile() -> Result<PathBuf> {
    if let Some(dir) = std::env::var_os("FOLDARC_CONFIG_DIR").filter(|v| !v.is_empty()) {
        return Ok(PathBuf::from(dir));
    }
    #[cfg(windows)]
    let dir = std::env::var_os("LOCALAPPDATA").map(PathBuf::from);
    #[cfg(not(windows))]
    let dir = std::env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .or_else(|| std::env::var_os("HOME").map(|p| PathBuf::from(p).join(".config")));
    Ok(dir.ok_or("无法定位配置目录")?.join("FoldArc-Rust"))
}
pub fn defaults() -> Value {
    json!({"Theme":0,"Language":0,"Compact":false,"HidePacked":false,"Level":0,"Format":0,
        "DeleteMode":0,"DisableDeleteKeys":false,"QuickDelete":false,"TiledTight":false,"Reveal":false,
        "HideTree":false,"HidePreview":false,"Zoom":100,"HiddenColumns":0,"Mode":0,"WheelZoom":false,"Checker":false,"Smooth":true,
        "StationSize":3,"HistorySize":2,"HistoryDays":2,"StationDays":2,"Storage":0,
        "Documents":true,"Engineering":true,"KiCad":true,
        "DocumentsRemoved":false,"EngineeringRemoved":false,"KiCadRemoved":false,
        "StationRemoved":false,"HistoryRemoved":false,"TreeWidth":0,"SideWidth":0,"History":false,"ClipRaw":false,"Station":true,"AutoFit":true,"SystemPreview":true})
}
pub fn read(dir: &Path) -> Value {
    let path = dir.join("settings.json");
    let mut cfg = defaults();
    if fs::metadata(&path).is_ok_and(|m| m.len() <= 32768)
        && let Some(saved) = fs::read(path)
            .ok()
            .and_then(|b| serde_json::from_slice::<Value>(&b).ok())
    {
        for (key, val) in cfg.as_object_mut().unwrap() {
            let item = &saved[key];
            if val.is_boolean() && item.is_boolean()
                || val.is_number()
                    && item.as_u64().is_some_and(|n| {
                        n <= match key.as_str() {
                            "Format" => 23,
                            "Zoom" => 160,
                            "HiddenColumns" => 62,
                            "Mode" | "Level" | "HistoryDays" | "StationDays" | "HistorySize"
                            | "StationSize" => 3,
                            "TreeWidth" | "SideWidth" => 1600,
                            _ => 2,
                        }
                    })
            {
                *val = item.clone()
            }
        }
    }
    cfg
}
pub fn write(dir: &Path, cfg: &Value) -> Result<()> {
    fs::create_dir_all(dir)?;
    let mut tmp = tempfile::NamedTempFile::new_in(dir)?;
    let mut allowed = defaults();
    for (k, v) in allowed.as_object_mut().unwrap() {
        if let Some(n) = cfg.get(k) {
            *v = n.clone();
        }
    }
    tmp.write_all(&serde_json::to_vec_pretty(&allowed)?)?;
    tmp.as_file().sync_all()?;
    tmp.persist(dir.join("settings.json"))
        .map_err(|e| e.error)?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn invalid_fields_are_ignored_and_secrets_stay_in_memory() -> Result<()> {
        let root = tempfile::tempdir()?;
        let p = root.path();
        write(
            p,
            &json!({"Mode":2,"password":"do not record","Theme":9,"DeleteMode":-1}),
        )?;
        assert!(!fs::read_to_string(p.join("settings.json"))?.contains("password"));
        let mut v = read(p);
        assert_eq!(v["Mode"], 2);
        assert_eq!(v["Theme"], 0);
        assert_eq!(v["DeleteMode"], 0);
        v["Language"] = json!(2);
        write(p, &v)?;
        assert_eq!(read(p), v);
        fs::write(p.join("settings.json"), b"bad")?;
        assert_eq!(read(p), defaults());
        Ok(())
    }
}
