//! API 1 is a manual shelf declaration. API 2 receives bytes only; no
//! imports, start routines, host paths, ambient state or native extensions.
mod registry;
use foldarc_core::{catalog::Result, formats::Format};
pub use registry::{Package, Registry};
use serde::{Deserialize, Serialize};
use std::{
    collections::HashSet,
    fs,
    io::{Cursor, Read, Write},
    path::{Path, PathBuf},
};
use wasmi::{Config, Engine, Linker, Module, Store, StoreLimits, StoreLimitsBuilder};
use wasmparser::{Parser, Payload};
#[derive(Default, Clone, Copy, Debug, Deserialize, Serialize, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub enum FilterBar {
    #[default]
    Status,
    Toolbar,
    None,
}

pub const CAP: usize = 256 * 1024;
#[derive(Deserialize, Serialize, Clone, Debug)]
#[serde(deny_unknown_fields)]
pub struct Manual {
    #[serde(default, rename = "filterBar")]
    pub filter_bar: FilterBar,
    api: u32,
    id: String,
    name: String,
    version: String,
    source: String,
    icon: String,
    #[serde(rename = "quotaMiB")]
    pub mib: u32,
    pub days: u32,
    capabilities: Vec<String>,
}
#[derive(Deserialize, Serialize, Clone, Debug)]
#[serde(deny_unknown_fields)]
pub struct Renderer {
    api: u32,
    id: String,
    name: String,
    version: String,
    pub extensions: Vec<String>,
    pub output: String,
    #[serde(rename = "previewToggle", default)]
    pub toggle: bool,
}
#[derive(Debug, Clone)]
pub enum Extension {
    Shelf(Manual),
    Preview(Renderer),
}
impl Extension {
    pub fn id(&self) -> &str {
        match self {
            Self::Shelf(s) => &s.id,
            Self::Preview(s) => &s.id,
        }
    }
    pub fn name(&self) -> &str {
        match self {
            Self::Shelf(s) => &s.name,
            Self::Preview(s) => &s.name,
        }
    }
    pub fn description(&self) -> String {
        match self {
            Self::Shelf(s) => format!("{} MiB · {} 天", s.mib, s.days),
            Self::Preview(s) => s.extensions.join(" · "),
        }
    }
    pub fn filename(&self) -> String {
        format!(
            "{}.{}",
            self.id(),
            if matches!(self, Self::Shelf(_)) {
                "json"
            } else {
                "faplug"
            }
        )
    }
    pub fn matches(&self, ext: &str) -> bool {
        matches!(self,Self::Preview(s) if s.extensions.iter().any(|v|v.eq_ignore_ascii_case(ext)))
    }
}
pub(crate) fn identifier(id: &str) -> bool {
    id.len() <= 32
        && id.as_bytes().first().is_some_and(u8::is_ascii_lowercase)
        && id
            .bytes()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == b'-')
}
fn label(s: &str) -> bool {
    !s.is_empty()
        && s.trim() == s
        && !s
            .chars()
            .any(|c| c.is_control() || matches!(c,'\u{202a}'..='\u{202e}'|'\u{2066}'..='\u{2069}'))
}
fn permitted(s: &str) -> bool {
    !s.is_empty()&&s.len()<=24&&s.as_bytes()[0].is_ascii_alphanumeric()
        &&s.bytes().all(|b|b.is_ascii_lowercase()||b.is_ascii_digit()||matches!(b,b'-'|b'_'))
        &&Format::from_path(Path::new(&format!("x.{s}"))).is_none()
        &&!"exe dll com msi sys reg lnk bat cmd ps1 vbs js scr png jpg jpeg gif bmp tif tiff webp svg ico heic avif qoi wav mp3 mp4 avi mkv pdf doc docx xls xlsx ppt pptx kicad_pcb kicad_sch dxf gbr ger gtl gbl gto gbo odt ods odp faplug".split_whitespace().any(|t|t==s)
}
pub fn read(path: &Path) -> Result<Vec<u8>> {
    let mut data = Vec::new();
    fs::File::open(path)?
        .take((CAP + 1) as u64)
        .read_to_end(&mut data)?;
    if data.len() > CAP {
        return Err("插件包超过 256 KiB".into());
    }
    Ok(data)
}
fn parse(data: &[u8]) -> Result<(Extension, Vec<u8>)> {
    if data.len() > CAP {
        return Err("插件过大".into());
    }
    let (plugin, wasm) = if data.starts_with(b"PK") {
        let mut zip = zip::ZipArchive::new(Cursor::new(data))?;
        if zip.len() != 2 {
            return Err("需要 manifest.json 和 preview.wasm".into());
        }
        let mut member = |name: &str, limit: u64| -> Result<Vec<u8>> {
            let item = zip.by_name(name)?;
            if !item.is_file() || item.is_symlink() || item.size() > limit || item.encrypted() {
                return Err("插件包含非法条目".into());
            }
            let mut bytes = Vec::new();
            item.take(limit + 1).read_to_end(&mut bytes)?;
            if bytes.len() as u64 > limit {
                return Err("插件条目过大".into());
            }
            Ok(bytes)
        };
        let r: Renderer = serde_json::from_slice(&member("manifest.json", 8192)?)?;
        if r.api != 2
            || !matches!(r.output.as_str(), "text" | "rgba")
            || !(1..=16).contains(&r.extensions.len())
            || r.extensions.iter().collect::<HashSet<_>>().len() != r.extensions.len()
            || !r.extensions.iter().all(|s| permitted(s))
        {
            return Err("预览插件声明或扩展名不受支持".into());
        }
        let bytes = member("preview.wasm", CAP as u64)?;
        let mut memory = false;
        for section in Parser::new(0).parse_all(&bytes) {
            match section? {
                Payload::StartSection { .. }
                | Payload::ImportSection(_)
                | Payload::TableSection(_)
                | Payload::ElementSection(_)
                | Payload::TagSection(_) => return Err("不允许导入、表或启动函数".into()),
                Payload::MemorySection(m) => {
                    for entry in m {
                        let ty = entry?;
                        if memory
                            || ty.shared
                            || ty.memory64
                            || ty.page_size_log2.is_some()
                            || ty.initial > 124
                            || ty.maximum.is_some_and(|v| v < ty.initial + 4 || v > 128)
                        {
                            return Err("插件内存声明无效".into());
                        }
                        memory = true;
                    }
                }
                _ => {}
            }
        }
        if !memory {
            return Err("缺少插件内存".into());
        }
        (Extension::Preview(r), bytes)
    } else {
        if data.len() > 8192 {
            return Err("清单过大".into());
        }
        let s: Manual = serde_json::from_slice(data)?;
        if s.api != 1
            || s.source != "manual"
            || s.icon != "station"
            || !matches!(s.mib, 32 | 128 | 512 | 2048)
            || !matches!(s.days, 1 | 7 | 30)
            || s.capabilities != ["files.import", "paste.user", "store.temporary"]
        {
            return Err("工作台插件权限不符合 API 1".into());
        }
        (Extension::Shelf(s), Vec::new())
    };
    let version = match &plugin {
        Extension::Shelf(m) => &m.version,
        Extension::Preview(m) => &m.version,
    };
    if !identifier(plugin.id())
        || matches!(
            plugin.id(),
            "clipboard"
                | "station"
                | "libreoffice"
                | "kicad"
                | "documents"
                | "engineering"
                | "con"
                | "nul"
                | "aux"
                | "prn"
        )
        || !label(plugin.name())
        || plugin.name().chars().count() > 32
        || matches!(
            plugin.name(),
            "文件中转站" | "剪切板" | "KiCad" | "LibreOffice" | "Office 文档" | "工程图"
        )
        || !label(version)
        || version.len() > 24
    {
        return Err("插件标识、名称或版本无效".into());
    }
    foldarc_core::archive::component(plugin.id())?;
    Ok((plugin, wasm))
}
pub fn inspect(data: &[u8]) -> Result<Extension> {
    Ok(parse(data)?.0)
}
pub fn installed(root: &Path) -> Vec<Extension> {
    let mut plugins = Vec::new();
    if let Ok(entries) = fs::read_dir(root.join("plugins")) {
        for entry in entries.flatten().take(64) {
            if entry.file_type().is_ok_and(|v| v.is_file())
                && let Ok(data) = read(&entry.path())
                && let Ok(p) = inspect(&data)
                && entry.file_name() == std::ffi::OsStr::new(&p.filename())
                && plugins.len() < 16
            {
                plugins.push(p);
            }
        }
    }
    plugins.sort_by(|a, b| a.id().cmp(b.id()));
    plugins
}
pub fn path(root: &Path, p: &Extension) -> PathBuf {
    root.join("plugins").join(p.filename())
}
pub fn install(root: &Path, data: &[u8]) -> Result<Extension> {
    let p = inspect(data)?;
    let known = installed(root);
    if known.len() >= 16 || known.iter().any(|t| {
        t.id() == p.id()
            || t.name().eq_ignore_ascii_case(p.name())
            || matches!(&p,Extension::Preview(r) if r.extensions.iter().any(|ext|t.matches(ext)))
    }) {
        return Err("插件数量超限或与已安装的插件冲突".into());
    }
    let dir = root.join("plugins");
    fs::create_dir_all(&dir)?;
    let mut f = tempfile::NamedTempFile::new_in(&dir)?;
    f.write_all(data)?;
    f.as_file().sync_all()?;
    f.persist_noclobber(path(root, &p))?;
    Ok(p)
}
pub fn execute(data: &[u8], input: &[u8]) -> Result<Vec<u8>> {
    let (Extension::Preview(r), bytes) = parse(data)? else {
        return Err("不是预览插件".into());
    };
    let mut cfg = Config::default();
    cfg.consume_fuel(true);
    let engine = Engine::new(&cfg);
    let module = Module::new(&engine, &bytes[..])?;
    let mut store = Store::new(
        &engine,
        StoreLimitsBuilder::new()
            .memory_size(8 << 20)
            .memories(1)
            .tables(0)
            .instances(1)
            .build(),
    );
    store.limiter(|s| s);
    store.set_fuel(12_000_000)?;
    let linker = Linker::<StoreLimits>::new(&engine);
    let instance = linker.instantiate_and_start(&mut store, &module)?;
    let mem = instance.get_memory(&store, "memory").ok_or("缺少 memory")?;
    let func = instance.get_typed_func::<(i32, i32), i64>(&store, "preview")?;
    let offset = mem.grow(&mut store, 4)? as usize * 65536;
    let input = &input[..input.len().min(CAP)];
    mem.write(&mut store, offset, input)?;
    let n = func.call(&mut store, (offset as i32, input.len() as i32))? as u64;
    if n == 0 {
        return Ok(Vec::new());
    }
    let start = (n >> 32) as usize;
    let len = n as u32 as usize;
    let result = mem
        .data(&store)
        .get(start..)
        .and_then(|b| b.get(..len))
        .ok_or("插件返回范围越界")?;
    validate(&r.output, result)?;
    Ok(result.to_vec())
}
pub fn validate(kind: &str, data: &[u8]) -> Result<()> {
    if kind == "text" {
        if data.is_empty()
            || data.len() > 131072
            || data.contains(&0)
            || std::str::from_utf8(data).is_err()
        {
            return Err("插件文本输出无效".into());
        }
    } else {
        if data.len() < 8 || data.len() > 8 + (1 << 20) {
            return Err("图像长度无效".into());
        }
        let w = u32::from_le_bytes(data[..4].try_into()?);
        let h = u32::from_le_bytes(data[4..8].try_into()?);
        if w == 0 || h == 0 || w > 2048 || h > 2048 || w * h * 4 + 8 != data.len() as u32 {
            return Err("图像尺寸无效".into());
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn shelf_filter_placement() -> Result<()> {
        let mut m: serde_json::Value =
            serde_json::from_slice(include_bytes!("../../../docs/examples/review-shelf.json"))?;
        let parse = |m: &serde_json::Value| serde_json::from_value::<Manual>(m.clone());
        assert_eq!(parse(&m)?.filter_bar, FilterBar::Status);
        for (key, target) in [
            ("toolbar", FilterBar::Toolbar),
            ("status", FilterBar::Status),
            ("none", FilterBar::None),
        ] {
            m["filterBar"] = key.into();
            assert_eq!(parse(&m)?.filter_bar, target);
        }
        m["filterBar"] = "script".into();
        assert!(parse(&m).is_err());
        Ok(())
    }
    #[test]
    fn original_packages_are_compatible() -> Result<()> {
        let root = tempfile::tempdir()?;
        let pkg = include_bytes!("../../../docs/examples/hex-preview.faplug");
        let json = include_bytes!("../../../docs/examples/review-shelf.json");
        install(root.path(), pkg)?;
        install(root.path(), json)?;
        assert_eq!(installed(root.path()).len(), 2);
        assert!(install(root.path(), pkg).is_err());
        let view = String::from_utf8(execute(pkg, &[0, 0x33, 0xff])?)?;
        assert!(view.to_uppercase().contains("FF"));
        assert!(inspect(&pkg[..120]).is_err());
        assert!(validate("rgba", &[255; 16]).is_err());
        let invalid = std::str::from_utf8(json)?.replace("manual", "clipboard");
        assert!(inspect(invalid.as_bytes()).is_err());
        Ok(())
    }
}
