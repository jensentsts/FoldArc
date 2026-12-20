mod integration;
mod places;
use foldarc::session::{Command, Session};
use foldarc_core::catalog::{Cancel, Result};
use serde_json::{Value, json};
use std::io::{BufRead, BufReader, Read};

#[cfg_attr(test, allow(dead_code))]
pub fn desktop_requested() -> bool {
    std::env::args_os().nth(1).is_none_or(|a| {
        a == "--desktop"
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
    use std::{io::Write, net::TcpListener, path::PathBuf, time::Duration};
    let mut random = [0u8; 32];
    std::fs::File::open("/dev/urandom")?.read_exact(&mut random)?;
    use base64::Engine;
    let token = base64::engine::general_purpose::URL_SAFE_NO_PAD.encode(random);
    let listener = TcpListener::bind(("127.0.0.1", 0))?;
    let host = listener.local_addr()?.to_string();
    let url = format!("http://{host}/#{token}");
    let mut paths: Vec<_> = std::env::args_os()
        .skip(1)
        .skip_while(|a| a == "--desktop")
        .map(PathBuf::from)
        .collect();
    if paths.is_empty() {
        paths.push(std::env::current_dir()?);
    }
    let mut roots = places::roots();
    let mut session = Session::default();
    let mut picks = PanePicks::default();
    if let Err(e) = session.apply(Command::open(paths), &Cancel::default()) {
        session.status = e.to_string();
    }
    let opener = if cfg!(target_os = "macos") {
        "/usr/bin/open"
    } else {
        "xdg-open"
    };
    std::thread::spawn(move || {
        if !std::process::Command::new(opener)
            .arg(&url)
            .status()
            .is_ok_and(|s| s.success())
        {
            eprintln!("请在本机浏览器打开 {url}");
        }
    });
    listener.set_nonblocking(true)?;
    let mut idle = std::time::Instant::now();
    while idle.elapsed() < Duration::from_secs(3600) {
        match listener.accept() {
            Ok((mut stream, _)) => {
                stream.set_nonblocking(false)?;
                stream.set_read_timeout(Some(Duration::from_secs(3)))?;
                stream.set_write_timeout(Some(Duration::from_secs(10)))?;
                if let Ok((kind, data, quit)) = request(
                    &mut stream,
                    &host,
                    &token,
                    &mut session,
                    &mut roots,
                    &mut picks,
                ) {
                    let _ = write!(
                        stream,
                        "HTTP/1.1 200 OK\r\nContent-Type: {kind}; charset=utf-8\r\nContent-Length: {}\r\nCache-Control: no-store\r\nX-Frame-Options: DENY\r\nReferrer-Policy: no-referrer\r\nContent-Security-Policy: default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'\r\nConnection: close\r\n\r\n{data}",
                        data.len()
                    );
                    if quit {
                        break;
                    }
                    if kind == "application/json" {
                        idle = std::time::Instant::now();
                    }
                }
            }
            Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                std::thread::sleep(Duration::from_millis(35))
            }
            Err(e) => return Err(e.into()),
        }
    }
    Ok(())
}

type PanePicks = std::collections::HashMap<u64, LocationPicks>;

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
    let op = body["op"].as_str().ok_or("op")?;
    let mut c = Command::new(op);
    c.id = body["id"].as_u64().unwrap_or_default() as usize;
    c.value = body["value"].as_str().unwrap_or_default().to_owned();
    c.password = body["password"].as_str().unwrap_or_default().to_owned();
    c.multi = body["multi"] == true;
    let cancel = Cancel::default();
    let mut error = String::new();
    if matches!(op, "address" | "open")
        && let Some(local) = places::resolve(c.value.trim().trim_matches('"'))
    {
        c.value = local;
    } else if matches!(op, "address" | "open") {
        error = "路径无效".into();
    }
    if op == "refresh" || op == "systemLocation" {
        *roots = places::roots()
    }
    if error.is_empty() {
        match op {
            "state" | "quit" | "revealItems" | "openDefault" => {}
            "select" | "all" | "none" | "invert" if s.system_location().is_some() => {}
            "address" | "systemLocation" | "open" | "new" | "up" | "back" | "forward"
            | "switch" | "close" | "refresh" | "search" | "sort" | "select" | "enter" | "all"
            | "none" | "invert" | "page" | "test" | "extract" | "smart" | "compress" | "save"
            | "lock" | "add" | "manager" | "paneNew" | "paneClose" | "paneSelect" | "paneSplit"
            | "paneResize" | "paneMove" | "paneDock" | "paneActivate" | "paneUp" | "panePick"
            | "paneOpen" | "panePrev" | "paneNext" => {
                if matches!(op, "paneOpen" | "panePick") {
                    // Resolve the visible entry on the server, including Unix mount roots.
                    let model = s.pane_model(roots);
                    let row = model["PeerRows"]
                        .as_array()
                        .and_then(|rows| rows.iter().find(|row| row["ID"] == c.id))
                        .ok_or("peer row")?;
                    c.value = row["Path"].as_str().unwrap_or_default().to_owned();
                }
                if matches!(op, "save" | "extract" | "smart" | "add") {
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
    let frame = s.frame(roots);
    let mut view = frame.view;
    view["panes"] = s.pane_model(roots);
    let active = view["panes"]["Active"].as_u64().unwrap_or_default();
    // Keep a separate set for each live tab. Refreshes may reorder mount points.
    if let Some(tabs) = view["panes"]["Items"].as_array() {
        picks.retain(|id, _| {
            tabs.iter()
                .any(|tab| tab["ID"] == *id && tab["LocationGrid"] == true)
        });
    }
    if view["locationGrid"] == true {
        let picks = picks.entry(active).or_default();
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
    view["localFolder"] = json!(s.local_dir().is_some());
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
    Ok(("application/json", view.to_string(), op == "quit"))
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn authenticated_session() {
        let mut s = Session::default();
        let mut picks = PanePicks::default();
        let tmp = tempfile::tempdir().unwrap();
        std::fs::write(tmp.path().join("sample.txt"), "hello").unwrap();
        let mut roots = vec![("年度计划".to_owned(), tmp.path().to_owned())];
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
