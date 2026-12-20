//! One worker, one replaceable pending selection, one visible page.
//! Selection changes invalidate old work before it can update the inspector.
use super::{
    Cancel, Result, Value, json,
    providers::{self, office},
};
use base64::{Engine, engine::general_purpose::STANDARD};
use foldarc::{
    plugins::{self, Extension, Package, Registry},
    session::Preview,
};
use std::{
    path::{Path, PathBuf},
    sync::{Arc, mpsc},
};
struct Job {
    source: Preview,
    page: u32,
    ext: Option<&'static str>,
    package: Option<Arc<Package>>,
    profile: PathBuf,
}
struct Active {
    stop: Cancel,
    rx: mpsc::Receiver<Result<Value>>,
}
pub(super) struct DesktopPreview {
    profile: PathBuf,
    registry: Registry,
    running: Option<Active>,
    pending: Option<Job>,
}
impl DesktopPreview {
    pub(super) fn new(profile: PathBuf) -> Self {
        Self {
            registry: Registry::load(profile.clone()),
            profile,
            running: None,
            pending: None,
        }
    }
    pub(super) fn list(&mut self, prefs: &Value) -> Value {
        self.registry.reload();
        let mut rows:Vec<_>=providers::ITEMS.iter().map(|p|{
            let ctl=p.control(prefs);
            json!({"id":p.id,"name":p.name,"detail":p.detail,"enabled":p.enabled(prefs),"removed":prefs[p.removed],"toggle":ctl.registered(),"muted":!p.renders(prefs)})
        }).collect();
        for p in &self.registry.entries {
            let ctl = providers::PreviewControl::package(p);
            rows.push(json!({"id":format!("ext/{}",p.plugin.id()),"name":p.plugin.name(),"detail":p.plugin.description(),"enabled":p.active(),"external":true,
                "toggle":ctl.is_some_and(|v|v.registered()),"muted":ctl.is_some_and(|v|!v.renders(prefs))}));
        }
        json!(rows)
    }
    pub(super) fn configure(&mut self, body: &Value, prefs: &mut Value) -> Result<()> {
        let id = body["value"].as_str().ok_or("缺少插件标识")?;
        let action = body["level"].as_str().ok_or("缺少操作")?;
        if action == "add" {
            return self.registry.add(&plugins::read(Path::new(id))?);
        }
        let mut next = foldarc::preferences::read(&self.profile);
        let ctl = if let Some(key) = id.strip_prefix("ext/") {
            match action {
                "on" | "off" => return self.registry.enable(key, action == "on"),
                "remove" => return self.registry.uninstall(key),
                _ => providers::PreviewControl::package(self.registry.get(key)?)
                    .ok_or("无预览选项")?,
            }
        } else {
            let p = providers::ITEMS
                .iter()
                .find(|x| x.id == id)
                .ok_or("未知插件")?;
            match action {
                "install" | "remove" => {
                    next[p.removed] = json!(action == "remove");
                    next[p.option] = json!(false);
                }
                "on" | "off" if next[p.removed] != true => next[p.option] = json!(action == "on"),
                "previewOn" | "previewOff" => {}
                _ => return Err("无法使用此操作".into()),
            }
            p.control(&next)
        };
        if matches!(action, "previewOn" | "previewOff") {
            if !ctl.registered() {
                return Err("预览选项不可用".into());
            }
            let mut ids = next["MutedPreviews"]
                .as_array()
                .cloned()
                .unwrap_or_default();
            ids.retain(|v| v != ctl.id);
            if action == "previewOff" {
                ids.push(json!(ctl.id));
            }
            next["MutedPreviews"] = json!(ids);
        }
        foldarc::preferences::write(&self.profile, &next)?;
        *prefs = next;
        Ok(())
    }
    pub(super) fn update(
        &mut self,
        op: &str,
        page: u32,
        input: Option<Preview>,
        prefs: &Value,
        out: &mut Value,
    ) {
        if !matches!(
            op,
            "state"
                | "plugins"
                | "pref"
                | "paneResize"
                | "paneMove"
                | "tabExport"
                | "tabWindow"
                | "revealItems"
                | "revealPacked"
        ) {
            if let Some(task) = &self.running {
                task.stop.stop();
            }
            self.pending = input.map(|source| {
                let ext = providers::select(source.filename(), prefs);
                let package = self.registry.renderer(source.filename()).filter(|p| {
                    providers::PreviewControl::package(p).is_some_and(|c| c.renders(prefs))
                });
                Job {
                    source,
                    ext,
                    package,
                    profile: self.profile.clone(),
                    page: if op == "jumpPreview" { page.max(1) } else { 1 },
                }
            });
            out["resetPreview"] = json!(true);
        }
        if let Some(active) = &self.running {
            let res = match active.rx.try_recv() {
                Ok(v) => v,
                Err(mpsc::TryRecvError::Empty) => {
                    out["previewPending"] = json!(true);
                    return;
                }
                Err(_) => Err("无法加载预览".into()),
            };
            if !active.stop.stopped() {
                let result = res.unwrap_or_else(|e| json!({"text":e.to_string()}));
                if let Value::Object(map) = result {
                    out.as_object_mut().unwrap().extend(map);
                }
            }
            self.running = None;
        }
        if let Some(job) = self.pending.take() {
            let (tx, rx) = mpsc::channel();
            let stop = Cancel::default();
            let cancel = stop.clone();
            self.running = Some(Active { stop, rx });
            std::thread::spawn(move || {
                let _ = tx.send(job.render(&cancel));
            });
            out["previewPending"] = json!(true);
        }
    }
}
impl Job {
    fn render(&self, c: &Cancel) -> Result<Value> {
        let p = &self.source;
        c.check()?;
        if let Some(pkg) = &self.package
            && let Extension::Preview(m) = &pkg.plugin
            && pkg.still_permitted(&self.profile)
        {
            let bytes = p.prefix(plugins::CAP, c)?;
            let output = plugins::execute(&pkg.bytes, &bytes)?;
            plugins::validate(&m.output, &output)?;
            if !pkg.still_permitted(&self.profile) {
                return Err("插件已停用".into());
            }
            return output_frame(&m.output, output);
        }
        if let Some(ext) = self.ext {
            let doc = providers::kind(ext)? == "text";
            let limit = if doc { 32 << 20 } else { plugins::CAP };
            if p.size() > limit as u64 {
                return Err("文件超过预览限制".into());
            }
            let bytes = p.prefix(limit, c)?;
            c.check()?;
            if doc {
                return document(ext, &bytes, self.page)
                    .or_else(|_| output_frame("text", providers::document(&bytes, ext)?));
            }
            return output_frame("rgba", providers::render(ext, &bytes)?);
        }
        if Path::new(p.filename())
            .extension()
            .and_then(|s| s.to_str())
            .is_some_and(|s| providers::kind(&s.to_lowercase()).is_ok())
        {
            return Ok(json!({"text":"已关闭此类型的预览"}));
        }
        let bytes = p.bytes(c)?;
        Ok(if p.is_image() {
            json!({"image":STANDARD.encode(bytes)})
        } else if !bytes.contains(&0) {
            json!({"text":String::from_utf8_lossy(&bytes)})
        } else {
            json!({"text":""})
        })
    }
}
fn output_frame(kind: &str, data: Vec<u8>) -> Result<Value> {
    plugins::validate(kind, &data)?;
    if kind == "text" {
        return Ok(json!({"text":String::from_utf8(data)?}));
    }
    Ok(json!({"rgba":STANDARD.encode(data)}))
}
fn document(ext: &str, data: &[u8], n: u32) -> Result<Value> {
    use office::{word, workbook::Book};
    let mut out = json!({"previewPage":n});
    let book = match ext {
        "docx" | "docm" | "dotx" => Some(word::read(data)?),
        "doc" | "ppt" | "pps" => Some(word::legacy(data, ext != "doc")?),
        _ if office::kind(ext) == Some(2) => Book::read(data).ok(),
        _ => None,
    };
    let page = if let Some(book) = book {
        out["reading"] = json!(book.text());
        out["prevSheet"] = json!(book.neighbor(n, false));
        out["nextSheet"] = json!(book.neighbor(n, true));
        book.render(n)?
    } else {
        office::render(office::kind(ext).ok_or("无页面")?, data, n)?
    };
    out["previewPages"] = json!(page.count);
    out["sheet"] = json!(page.sheet);
    out["drawing"] = json!({"w":page.w,"h":page.h,"ops":page.ops});
    Ok(out)
}
