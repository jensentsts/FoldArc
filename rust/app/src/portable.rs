mod integration;
mod places;
#[cfg(unix)]
mod preview;
#[cfg(unix)]
#[path = "desktop/providers/mod.rs"]
mod providers;
use foldarc::session::{Command, Session};
use foldarc_core::catalog::{Cancel, Result};
use serde_json::{Value, json};
#[cfg(test)]
use std::io::Read;
use std::io::{BufRead, BufReader, Write};

#[cfg_attr(test, allow(dead_code))]
pub fn desktop_requested() -> bool {
    std::env::args_os().nth(1).is_none_or(|a| {
        a == "--desktop"
            || a == "--select"
            || (std::path::Path::new(&a).exists()
                && !matches!(
                    a.to_str(),
                    Some(
                        "list"
                            | "pack"
                            | "read"
                            | "test"
                            | "extract"
                            | "smart"
                            | "import-go-shelf"
                            | "-h"
                            | "-V"
                            | "--version"
                            | "--help"
                    )
                ))
    })
}

#[cfg_attr(test, allow(dead_code))]
pub fn run() -> Result<()> {
    use std::{
        path::PathBuf,
        process::{Command as Process, Stdio},
    };
    let exe = std::env::current_exe()?;
    let host = if exe.file_name().is_some_and(|name| name == "foldarc-rust") {
        "foldarc-rust-desktop"
    } else {
        "foldarc-desktop"
    };
    let mut ui = Process::new(exe.with_file_name(host))
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()?;
    let mut output = ui.stdin.take().ok_or("desktop input")?;
    let mut session = Session::default();
    let mut roots = places::Roots::default();
    roots.refresh();
    let mut picks = PanePicks::default();
    let profile = foldarc::preferences::profile()?;
    let mut prefs = foldarc::preferences::read(&profile);
    #[cfg(unix)]
    let mut preview = preview::DesktopPreview::new(profile.clone());
    let select = std::env::args_os().nth(1).is_some_and(|a| a == "--select");
    let paths = std::env::args_os()
        .skip(1)
        .skip_while(|a| a == "--desktop" || a == "--select")
        .map(|p| std::path::absolute(PathBuf::from(p)))
        .collect::<std::io::Result<Vec<_>>>()?;
    let mut initial = String::new();
    if !paths.is_empty() {
        let command = if select {
            Command {
                paths,
                ..Command::new("locateResult")
            }
        } else {
            Command::open(paths)
        };
        if let Err(err) = session.apply(command, &Cancel::default()) {
            initial = err.to_string();
        }
    }
    for line in BufReader::new(ui.stdout.take().ok_or("desktop output")?).lines() {
        let mut body: Value = serde_json::from_str(&line?)?;
        let op = body["op"].as_str().unwrap_or("").to_owned();
        let mut error = std::mem::take(&mut initial);
        if op == "tabWindow" {
            if let Some(ticket) = body["value"].as_str().filter(|s| s.len() < 128) {
                match Process::new(&exe)
                    .env("FOLDARC_TAB_JOIN", ticket)
                    .stdin(Stdio::null())
                    .stdout(Stdio::null())
                    .spawn()
                {
                    Ok(mut child) => {
                        std::thread::spawn(move || {
                            let _ = child.wait();
                        });
                    }
                    Err(e) => error = e.to_string(),
                }
            }
            body = json!({"op":"state"});
        }
        if op == "releaseNotes" {
            // This read-only request does not touch the active folder, selection or preview.
            let lang = foldarc::preferences::language_index(&prefs);
            let notes = crate::releases::entries()
                .iter()
                .map(|entry| {
                    let mut page = entry.summary(lang);
                    entry.add_detail(lang, &mut page);
                    page
                })
                .collect::<Vec<_>>();
            serde_json::to_writer(&mut output, &json!({"releases": notes}))?;
            output.write_all(b"\n")?;
            output.flush()?;
            continue;
        }
        if op == "window" {
            if let Some(path) = body["value"]
                .as_str()
                .filter(|p| std::path::Path::new(p).is_absolute())
                && let Err(e) = integration::open_window(&[path], false)
            {
                error = e.to_string();
            }
            body = json!({"op":"state"});
        }
        if op == "pref" {
            if let Some(key) = match body["value"].as_str() {
                Some("reveal") => Some("Reveal"),
                Some("revealPack") => Some("RevealPack"),
                Some("revealInApp") => Some("RevealInApp"),
                _ => None,
            } {
                let mut next = prefs.clone();
                next[key] = json!(prefs[key] != true);
                match foldarc::preferences::write(&profile, &next) {
                    Ok(()) => prefs = next,
                    Err(e) => error = e.to_string(),
                }
            }
            body = json!({"op":"state"});
        }
        #[cfg(unix)]
        let page = body["value"]
            .as_str()
            .and_then(|s| s.parse::<u32>().ok())
            .unwrap_or(1);
        #[cfg(unix)]
        if op == "plugins" || op == "pluginsClosed" || op == "pluginAction" || op == "jumpPreview" {
            if op == "pluginAction"
                && let Err(e) = preview.configure(&body, &mut prefs)
            {
                error = e.to_string();
            }
            body = json!({"op":"state"});
        }
        let mut view = match dispatch(body, &mut session, &mut roots, &mut picks) {
            Ok(view) => view,
            Err(e) => {
                error = e.to_string();
                dispatch(json!({"op":"state"}), &mut session, &mut roots, &mut picks)?
            }
        };
        if error.is_empty() && view["error"] == "" {
            let unpack = matches!(
                op.as_str(),
                "smart" | "extract" | "archiveSmart" | "archiveExtract"
            );
            let auto = matches!(op.as_str(), "save" | "packNow" | "packSeven" | "packEach")
                && prefs["RevealPack"] == true;
            let paths: Vec<&str> = if unpack && prefs["Reveal"] == true {
                view["outputPath"].as_str().into_iter().collect()
            } else if auto || op == "revealPacked" {
                view["packedFiles"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(Value::as_str)
                    .collect()
            } else {
                Vec::new()
            };
            if !paths.is_empty()
                && let Err(e) =
                    integration::show_outputs(&paths, unpack, prefs["RevealInApp"] == true)
            {
                error = e.to_string();
            }
        }
        if !error.is_empty() {
            view["error"] = json!(error);
        }
        #[cfg(unix)]
        {
            if op == "plugins" || op == "pluginAction" {
                view["plugins"] = preview.list(&prefs);
            }
            preview.update(&op, page, picks.preview.take(), &prefs, &mut view);
        }
        view["prefs"] = json!({"reveal":prefs["Reveal"],"revealPack":prefs["RevealPack"],"revealInApp":prefs["RevealInApp"]});
        serde_json::to_writer(&mut output, &view)?;
        output.write_all(b"\n")?;
        output.flush()?;
    }
    drop(output);
    if !ui.wait()?.success() {
        return Err("桌面窗口异常退出".into());
    }
    Ok(())
}

#[derive(Default)]
struct PanePicks {
    locations: std::collections::HashMap<u64, LocationPicks>,
    #[cfg(unix)]
    preview: Option<foldarc::session::Preview>,
}

#[derive(Default)]
struct LocationPicks {
    paths: std::collections::HashSet<String>,
    anchor: Option<String>,
}

impl LocationPicks {
    fn update(&mut self, rows: &mut [Value], op: &str, body: &Value) {
        let mut set: Vec<_> = rows
            .iter()
            .map(|row| row["path"].as_str().is_some_and(|p| self.paths.contains(p)))
            .collect();
        let mut anchor = self
            .anchor
            .as_ref()
            .and_then(|path| rows.iter().position(|row| row["path"] == path.as_str()));
        let index = rows
            .iter()
            .position(|row| row["id"] == body["id"])
            .unwrap_or(usize::MAX);
        foldarc::locations::select_visible(
            &mut set,
            &mut anchor,
            op,
            index,
            body["multi"] == true,
            body["range"] == true,
        );
        self.anchor = anchor.and_then(|i| rows[i]["path"].as_str().map(str::to_owned));
        self.paths.clear();
        for (row, selected) in rows.iter_mut().zip(set) {
            row["selected"] = json!(selected);
            if selected && let Some(path) = row["path"].as_str() {
                self.paths.insert(path.to_owned());
            }
        }
    }
}

#[cfg(test)]
fn request(
    input: impl Read,
    host: &str,
    token: &str,
    s: &mut Session,
    roots: &mut places::Roots,
    picks: &mut PanePicks,
) -> Result<(&'static str, String, bool)> {
    let mut r = BufReader::new(input.take(131072));
    let mut start = String::new();
    r.read_line(&mut start)?;
    let mut headers = std::collections::HashMap::new();
    loop {
        let mut line = String::new();
        r.read_line(&mut line)?;
        if line == "\r\n" {
            break;
        }
        let (k, v) = line.split_once(':').ok_or("header")?;
        if headers
            .insert(k.to_ascii_lowercase(), v.trim().to_owned())
            .is_some()
        {
            return Err("duplicate header".into());
        }
    }
    let get = |key: &str| headers.get(key).map(String::as_str).unwrap_or("");
    if get("host") != host {
        return Err("host".into());
    }
    if start.trim_end() == "GET / HTTP/1.1" {
        return Ok(("text/html", include_str!("portable.html").into(), false));
    }
    if start.trim_end() != "POST /api HTTP/1.1"
        || get("origin") != format!("http://{host}")
        || get("x-foldarc") != token
        || headers.contains_key("transfer-encoding")
    {
        return Err("denied".into());
    }
    let len: usize = get("content-length").parse()?;
    if len > 65536 {
        return Err("size".into());
    }
    let mut data = vec![0; len];
    r.read_exact(&mut data)?;
    let body: Value = serde_json::from_slice(&data)?;
    let quit = body["op"] == "quit";
    Ok((
        "application/json",
        {
            let response = dispatch(body, s, roots, picks)?;
            #[cfg(unix)]
            let response = {
                let mut v = response;
                if let Some(p) = picks.preview.as_ref()
                    && let Ok(bytes) = p.bytes(&Cancel::default())
                    && !bytes.contains(&0)
                {
                    v["text"] = json!(String::from_utf8_lossy(&bytes));
                }
                v
            };
            response.to_string()
        },
        quit,
    ))
}

fn dispatch(
    body: Value,
    s: &mut Session,
    roots: &mut places::Roots,
    picks: &mut PanePicks,
) -> Result<Value> {
    let op = body["op"].as_str().ok_or("op")?;
    let mut c = Command::new(if op == "tabImport" { "paneImport" } else { op });
    c.id = body["id"].as_u64().unwrap_or_default() as usize;
    c.value = body["value"].as_str().unwrap_or_default().to_owned();
    c.password = body["password"].as_str().unwrap_or_default().to_owned();
    if op == "save" {
        use foldarc_core::pack::Level;
        c.level = match body["level"].as_str() {
            Some("fast") => Level::Fast,
            Some("store") => Level::Store,
            Some("max") => Level::Max,
            _ => Level::Normal,
        };
    }
    c.multi = body["multi"] == true;
    c.range = body["range"] == true;
    let cancel = Cancel::default();
    let mut error = String::new();
    if matches!(op, "address" | "open")
        && let Some(local) = places::resolve(c.value.trim().trim_matches('"'))
    {
        c.value = local;
    } else if matches!(op, "address" | "open") {
        error = "路径无效".into();
    }
    if op == "state"
        && let Some(names) = body["locationNames"].as_object()
    {
        roots.names = names
            .iter()
            .filter_map(|(path, name)| Some((path.into(), name.as_str()?.to_owned())))
            .collect();
        roots.apply_names();
    }
    if op == "refresh" || op == "systemLocation" {
        roots.refresh();
    }
    if error.is_empty() {
        match op {
            "tabExport" | "state" | "quit" | "revealPacked" | "revealItems" | "openDefault" => {}
            "select" | "all" | "none" | "invert" if s.system_location().is_some() => {}
            "archiveRemove" => {
                let view = s.frame(&roots.entries).view;
                if view["archive"] != true || view["locked"] != false {
                    return Err("请先解锁压缩包".into());
                }
                s.apply(Command::new("remove"), &cancel)?;
            }
            "archiveSmart" | "archiveTest" | "archiveExtract" => {
                let paths = s.selected_paths()?;
                if paths.len() != 1 {
                    return Err("请选择一个压缩包".into());
                }
                c.smart_source = paths.into_iter().next();
                c.op = match op {
                    "archiveSmart" => "smart",
                    "archiveTest" => "test",
                    _ => "extract",
                }
                .into();
                s.apply(c, &cancel)?;
            }
            "packNow" | "packSeven" | "packEach" | "home" | "paneFolder" | "paneRoot"
            | "address" | "systemLocation" | "open" | "new" | "up" | "back" | "forward"
            | "switch" | "close" | "refresh" | "search" | "sort" | "select" | "enter" | "all"
            | "none" | "invert" | "page" | "test" | "extract" | "smart" | "compress" | "save"
            | "lock" | "add" | "manager" | "paneNew" | "paneClose" | "paneKeep" | "paneDetach"
            | "tabImport" | "paneSelect" | "paneSplit" | "paneResize" | "paneMove" | "paneDock"
            | "paneActivate" | "paneUp" | "panePick" | "paneOpen" | "panePrev" | "paneNext" => {
                if matches!(op, "paneOpen" | "panePick") {
                    // Resolve the visible entry on the server, including Unix mount roots.
                    let model = s.pane_model(&roots.entries);
                    let row = model["PeerRows"]
                        .as_array()
                        .and_then(|rows| rows.iter().find(|row| row["ID"] == c.id))
                        .ok_or("peer row")?;
                    c.value = row["Path"].as_str().unwrap_or_default().to_owned();
                }
                if matches!(op, "new" | "add") && body["paths"].is_array() {
                    for item in body["paths"].as_array().into_iter().flatten() {
                        let path = std::path::Path::new(item.as_str().ok_or("路径无效")?);
                        if !path.is_absolute() {
                            return Err("请选择本地文件".into());
                        }
                        c.paths.push(path.to_owned());
                    }
                } else if matches!(op, "save" | "extract" | "add")
                    || op == "smart" && !c.value.is_empty()
                {
                    c.value = places::resolve(&c.value).ok_or("路径无效")?;
                    if c.value.is_empty() {
                        return Err("path".into());
                    }
                    c.paths.push(c.value.clone().into());
                }
                if let Err(e) = s.apply(c, &cancel) {
                    error = e.to_string();
                }
            }
            _ => return Err("operation".into()),
        }
    }
    let frame = s.frame(&roots.entries);
    let mut view = frame.view;
    if op == "tabExport" {
        let hint = foldarc::session::TabView {
            scroll: body["scroll"].as_f64().unwrap_or_default() as f32,
            quick_look: body["quickLook"].as_bool().unwrap_or_default(),
            ..Default::default()
        };
        view["wire"] =
            json!(s.export_tab(body["id"].as_u64().unwrap_or_default() as usize, &hint)?);
    }
    view["panes"] = s.pane_model(&roots.entries);
    let active = view["panes"]["Active"].as_u64().unwrap_or_default();
    // Keep a separate set for each live tab. Refreshes may reorder mount points.
    if let Some(tabs) = view["panes"]["Items"].as_array() {
        picks.locations.retain(|id, _| {
            tabs.iter()
                .any(|tab| tab["ID"] == *id && tab["LocationGrid"] == true)
        });
    }
    if view["locationGrid"] == true {
        let picks = picks.locations.entry(active).or_default();
        let mut plan = foldarc_core::Search::new(view["query"].as_str().unwrap_or(""));
        if let Some(rows) = view["rows"].as_array_mut() {
            rows.retain_mut(|row| {
                let entry = foldarc_core::locations::Entry {
                    name: row["name"].as_str().unwrap_or_default(),
                    display_path: row["path"].as_str().unwrap_or_default(),
                    directory: true,
                    ..Default::default()
                };
                let Some(hits) = entry.match_name(&mut plan) else {
                    return false;
                };
                row["Hits"] = json!(hits);
                true
            });
            picks.update(rows, op, &body);
            let n = rows.len();
            view["selected"] = json!(picks.paths.len());
            view["count"] = json!(n);
            view["summary"] = json!(format!("当前 {n} 项"));
        }
    }
    view["folderPath"] = json!(s.local_dir());
    view["localFolder"] = json!(s.local_dir().is_some());
    if s.local_dir().is_some() {
        view["paths"] = json!(s.selected_paths().unwrap_or_default());
    }
    if let Some(dir) = s.local_dir()
        && let Some(rows) = view["rows"].as_array_mut()
    {
        for row in rows {
            if let Some(name) = row["name"].as_str()
                && std::path::Path::new(name)
                    .file_name()
                    .is_some_and(|n| n == name)
            {
                let file = dir.join(name);
                row["archive"] = json!(
                    row["iconName"] == "archive"
                        || foldarc_core::formats::output(&file).is_some()
                        || file
                            .extension()
                            .is_some_and(|ext| ext.eq_ignore_ascii_case("rar"))
                );
                row["path"] = json!(file);
            }
        }
    }
    view["revealLabel"] = json!(if cfg!(target_os = "macos") {
        "在访达中显示"
    } else {
        "在文件管理器中显示"
    });
    if matches!(op, "revealItems" | "openDefault") {
        if let Err(e) = integration::launch(
            s,
            &view,
            body["value"].as_str().unwrap_or_default(),
            op == "revealItems",
        ) {
            error = e.to_string();
        }
    } else if frame.external.is_some() {
        error = "请用系统文件管理器打开此文件".into();
    }
    #[cfg(unix)]
    {
        picks.preview = frame.preview;
    }
    #[cfg(all(windows, test))]
    if (op == "select" || op.starts_with("pane") || op == "manager")
        && let Some(p) = frame.preview
        && let Ok(bytes) = p.bytes(&cancel)
    {
        use base64::Engine;
        if p.is_image() {
            view["image"] = json!(base64::engine::general_purpose::STANDARD.encode(bytes));
        } else if !bytes.contains(&0) {
            view["text"] = json!(String::from_utf8_lossy(&bytes));
        }
    }
    view["error"] = json!(error);
    Ok(view)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn volume_label_survives_refresh_and_search() {
        let mut s = Session::default();
        let mut roots = places::Roots::default();
        let mut picks = PanePicks::default();
        let mut call = |body: Value| dispatch(body, &mut s, &mut roots, &mut picks).unwrap();
        call(json!({"op":"state","locationNames":{"/":"Sample Disk"}}));
        call(json!({"op":"systemLocation"}));
        let results = call(json!({"op":"search", "value":"sample"}));
        let row = results["rows"]
            .as_array()
            .unwrap()
            .iter()
            .find(|r| r["path"] == "/")
            .expect("root volume");
        assert_eq!(row["name"], "Sample Disk");
        assert_eq!(row["Hits"], json!([0, 6]));
    }

    #[test]
    fn authenticated_session() {
        let mut s = Session::default();
        let mut picks = PanePicks::default();
        let tmp = tempfile::tempdir().unwrap();
        std::fs::write(tmp.path().join("sample.txt"), "hello").unwrap();
        let mut roots = places::Roots {
            entries: vec![("年度计划".to_owned(), tmp.path().to_owned())],
            ..Default::default()
        };
        let mut call = |key: &str, b: Value| {
            let req = format!(
                "POST /api HTTP/1.1\r\nHost: localhost\r\nOrigin: http://localhost\r\nX-FoldArc: {key}\r\nContent-Length: {}\r\n\r\n{b}",
                b.to_string().len()
            );
            request(
                req.as_bytes(),
                "localhost",
                "secret",
                &mut s,
                &mut roots,
                &mut picks,
            )
            .map(|v| serde_json::from_str::<Value>(&v.1).unwrap())
        };
        assert!(call("bad", json!({"op":"state"})).is_err());
        assert!(call("secret", json!({"op":"remove"})).is_err());
        let system = call(
            "secret",
            json!({"op":"address","value":foldarc::locations::SystemLocation::root().title()}),
        )
        .unwrap();
        assert_eq!(system["rows"][0]["path"], json!(tmp.path()));
        assert_eq!(call("secret", json!({"op":"all"})).unwrap()["selected"], 1);
        assert_eq!(
            call("secret", json!({"op":"invert"})).unwrap()["selected"],
            0
        );
        assert_eq!(
            call("secret", json!({"op":"select","id":0})).unwrap()["rows"][0]["selected"],
            true
        );
        let result = call("secret", json!({"op":"search","value":"ndjh"})).unwrap();
        assert_eq!(result["rows"][0]["Hits"], json!([0, 4]));
        let invalid = call(
            "secret",
            json!({"op":"address","value":"file://remote/test"}),
        )
        .unwrap();
        assert_eq!(invalid["error"], "路径无效");
        let v = call("secret", json!({"op":"open","value":tmp.path()})).unwrap();
        assert_eq!(v["rows"][0]["name"], "sample.txt");
        let picked = call("secret", json!({"op":"select","id":v["rows"][0]["id"]})).unwrap();
        assert_eq!(picked["text"], "hello");
        assert_eq!(picked["localFolder"], true);
        for op in ["revealItems", "openDefault"] {
            assert!(
                call(
                    "bad",
                    json!({"op":op,"value":tmp.path().join("sample.txt")})
                )
                .is_err()
            );
            assert_eq!(
                call("secret", json!({"op":op,"value":tmp.path()})).unwrap()["error"],
                "选择已变化，请重新选择"
            );
        }
        let split = call("secret", json!({"op":"paneSplit"})).unwrap();
        let id = &split["panes"]["PeerRows"][0]["ID"];
        assert_eq!(split["panes"]["Split"], true);
        let docked = call("secret", json!({"op":"paneDock","id":2,"value":"bottom"})).unwrap();
        assert_eq!(docked["panes"]["PeerSide"], "Bottom");
        assert_eq!(docked["panes"]["Items"].as_array().unwrap().len(), 2);
        let pick = call("secret", json!({"op":"panePick","id":id})).unwrap();
        assert_eq!(pick["panes"]["PeerLeft"], true);
        assert_eq!(pick["panes"]["Active"], 2);
        assert_eq!(pick["selected"], 1);
        assert_eq!(pick["panes"]["PeerRows"][0]["selected"], true);
        let back = call("secret", json!({"op":"paneClose"})).unwrap();
        assert_eq!(back["panes"]["Split"], false);
        assert_eq!(back["text"], "hello");
        let archive = tmp.path().join("sample.zip");
        for body in [
            json!({"op":"compress"}),
            json!({"op":"save","value":archive}),
            json!({"op":"open","value":archive}),
            json!({"op":"test"}),
        ] {
            let result = call("secret", body).unwrap();
            assert_eq!(result["error"], "", "{result}");
        }
        assert!(archive.is_file());
    }
}
