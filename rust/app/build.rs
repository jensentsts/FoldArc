use serde_json::Value;
use std::env;
use std::fs;
use std::path::PathBuf;

// Cargo may rerun a cached build script when just a UI asset changed.
// Read the current file on each run instead of embedding it in the script.
fn asset(name: &str) -> String {
    let path = format!("../../src/ui/{name}");
    println!("cargo:rerun-if-changed={path}");
    fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"))
}

fn main() {
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    if env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows")
        && env::var("CARGO_CFG_TARGET_ENV").as_deref() == Ok("msvc")
    {
        embed_icon(&out);
    }
    let icons: Value = serde_json::from_str(&asset("icons.json")).unwrap();
    let mut markup = asset("main.uix")
        .replace("<!--SHELF_FILTERS-->", &asset("shelf_filters.uix"))
        .replace("<!--PREVIEW_ACTIONS-->", &asset("preview_actions.uix"));
    let field = asset("text_action.uix");
    const FIELD: &str = "<!--FIELD:";
    while let Some(start) = markup.find(FIELD) {
        let (spec, rest) = markup[start + FIELD.len()..]
            .split_once("-->")
            .expect("text action header");
        let (extra, tail) = rest
            .split_once("<!--/FIELD-->")
            .expect("text action content");
        let spec: Value = serde_json::from_str(spec).expect("text action properties");
        let mut content = field.clone();
        for key in ["input", "model", "submit", "button", "icon"] {
            let attr = spec[key]
                .as_str()
                .filter(|v| !v.is_empty())
                .unwrap_or_else(|| panic!("missing text action property {key}"));
            content = content.replace(&format!("FIELD_{}", key.to_ascii_uppercase()), attr);
        }
        let end = markup.len() - tail.len();
        markup.replace_range(start..end, &content.replace("FIELD_EXTRA", extra));
    }
    // Resolve both browser instances from the same table, tile and location
    // template. The bindings vary only the data owner, event route and IDs.
    let browser = asset("browser.uix");
    let props: std::collections::BTreeMap<String, [String; 2]> =
        serde_json::from_str(&asset("browser.json")).expect("browser bindings");
    let instance = |side: usize| {
        let mut result = browser.clone();
        for (key, pair) in &props {
            result = result.replace(&format!("__{key}__"), &pair[side]);
        }
        result
    };
    markup = markup.replace("<!--BROWSER-->", &instance(0));
    let peer = asset("peer.uix").replace("<!--BROWSER-->", &instance(1));
    for side in ["Top", "Left", "Right", "Bottom"] {
        let slot = format!("<!--PEER_{}-->", side.to_ascii_uppercase());
        let visible = format!("panes.PeerSide=='{side}'");
        let axis = if matches!(side, "Top" | "Bottom") {
            "height"
        } else {
            "width"
        };
        let view = peer
            .replace("SPLIT_AXIS", axis)
            .replace("grid.", "peerGrid.")
            .replace("SHOW_SIDE", &visible)
            .replace("SIDE", side);
        markup = markup.replace(&slot, &view);
    }
    markup = markup.replace("<!--ARCHIVE_OUTLINE-->", &asset("archive_outline.uix"));
    let preview = asset("preview_head.uix");
    let (header, body) = preview
        .split_once("<!--SPLIT_BODY-->")
        .expect("preview layout needs its body marker");
    markup = markup
        .replace("<!--PREVIEW_HEAD-->", header)
        .replace("<!--PREVIEW_BODY-->", body);
    markup = markup.replace("<!--MARKDOWN_PREVIEW-->", &asset("markdown.uix"));
    markup = markup.replace("<!--MEDIA_PREVIEW-->", &asset("media.uix"));
    let actions = asset("file_actions.uix");
    let background = actions
        .lines()
        .enumerate()
        .map(|(i, line)| {
            let (_, tail) = line.split_once("\" ").expect("action id");
            format!(" <menuitem id=\"{}\" {tail}", 8100 + i)
        })
        .collect::<Vec<_>>()
        .join("\n");
    let menus = asset("menus.uix")
        .replace("<!--FILE_ACTIONS-->", &actions)
        .replace("<!--BACKGROUND_ACTIONS-->", &background);
    markup = markup.replace("<!--CONTEXT_MENUS-->", &menus);
    while let Some(start) = markup.find("<!--@") {
        let end = markup[start..].find("-->").unwrap() + start;
        let token = &markup[start + 5..end];
        let name = token.strip_prefix("large").unwrap_or(token);
        let size = if token == name { 20 } else { 48 };
        let svg = if let Some(body) = icons["colors"][name].as_str() {
            body.to_owned()
        } else {
            let d = icons["paths"][name]
                .as_str()
                .unwrap_or_else(|| panic!("missing icon: {name}"));
            format!(
                r#"<path d="{d}" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"/>"#
            )
        };
        markup.replace_range(start..end+3,&format!(r#"<svg class="glyph" width="{size}" height="{size}" viewBox="0 0 24 24">{svg}</svg>"#));
    }
    // Bind only template literals. File names and user-provided strings never
    // pass through the dictionary when switching language.
    let mut dictionaries = [String::new(), String::new(), String::new()];
    let mut seen = std::collections::HashSet::new();
    for (n, line) in asset("languages.txt").lines().enumerate() {
        let parts: Vec<_> = line.split('|').collect();
        if parts.len() != 3 || parts[0].is_empty() || !seen.insert(parts[0]) {
            continue;
        }
        let key = format!("m{n}");
        for (dict, value) in dictionaries.iter_mut().zip(&parts) {
            dict.push_str(&format!("{key}={value}\n"));
        }
        for tag in ["label", "option", "button"] {
            let text = format!(">{}</{tag}>", parts[0]);
            if markup.contains(&text) {
                markup = markup.replace(&text, &format!(">@{key}</{tag}>"));
            }
        }
        if let Some((pre, template)) = markup.split_once("<template>") {
            let quoted = format!("'{}'", parts[0]);
            if template.contains(&quoted) {
                markup = format!(
                    "{pre}<template>{}",
                    template.replace(&quoted, &format!("$t('{key}')"))
                );
            }
        }
    }
    for (name, data) in ["zh.txt", "en.txt", "ja.txt"].into_iter().zip(dictionaries) {
        fs::write(out.join(name), data).unwrap();
    }
    fs::write(out.join("main.uix"), markup).unwrap();
}

// MSVC and lld-link accept a compiled resource directly. Keep the icon
// and file properties together without a build-time dependency on rc.exe.
fn embed_icon(out: &std::path::Path) {
    fn record(res: &mut Vec<u8>, kind: u16, id: u16, bytes: &[u8]) {
        res.extend((bytes.len() as u32).to_le_bytes());
        res.extend(32u32.to_le_bytes());
        // Integer type/name, data version, flags, language, version, traits.
        let flags = if kind == 0 { 0 } else { 0x1030 };
        for word in [0xffff, kind, 0xffff, id, 0, 0, flags, 0, 0, 0, 0, 0] {
            res.extend(word.to_le_bytes());
        }
        res.extend_from_slice(bytes);
        res.resize(res.len().next_multiple_of(4), 0);
    }

    println!("cargo:rerun-if-changed=../../src/ui/assets/foldarc.ico");
    let ico = include_bytes!("../../src/ui/assets/foldarc.ico");
    assert_eq!(&ico[..4], &[0, 0, 1, 0]);
    let count = u16::from_le_bytes([ico[4], ico[5]]);
    let mut res = Vec::new();
    record(&mut res, 0, 0, &[]);
    let mut group = ico[..6].to_vec();
    for id in 1..=count {
        let pos = 6 + usize::from(id - 1) * 16;
        let entry = &ico[pos..pos + 16];
        let size = u32::from_le_bytes(entry[8..12].try_into().unwrap()) as usize;
        let offset = u32::from_le_bytes(entry[12..16].try_into().unwrap()) as usize;
        record(&mut res, 3, id, &ico[offset..offset + size]);
        group.extend_from_slice(&entry[..12]);
        group.extend(id.to_le_bytes());
    }
    record(&mut res, 14, 1, &group);
    record(&mut res, 16, 1, &version_info());
    let path = out.join("foldarc.res");
    fs::write(&path, res).unwrap();
    println!("cargo:rustc-link-arg-bin=foldarc={}", path.display());
}

// Win32 VERSIONINFO nodes store byte lengths except for UTF-16 string values.
// Each child's header starts at a DWORD boundary.
fn version_info() -> Vec<u8> {
    fn utf16(text: &str) -> Vec<u8> {
        text.encode_utf16()
            .chain([0])
            .flat_map(u16::to_le_bytes)
            .collect()
    }
    fn node(key: &str, text: bool, value: &[u8], children: &[Vec<u8>]) -> Vec<u8> {
        let units = if text { value.len() / 2 } else { value.len() };
        let mut out = vec![0, 0];
        out.extend(u16::try_from(units).unwrap().to_le_bytes());
        out.extend(u16::from(text).to_le_bytes());
        out.extend(utf16(key));
        out.resize(out.len().next_multiple_of(4), 0);
        out.extend(value);
        for child in children {
            out.resize(out.len().next_multiple_of(4), 0);
            out.extend(child);
        }
        let size = u16::try_from(out.len()).unwrap();
        out[..2].copy_from_slice(&size.to_le_bytes());
        out
    }

    let version = env!("CARGO_PKG_VERSION");
    let major = env!("CARGO_PKG_VERSION_MAJOR").parse::<u16>().unwrap();
    let minor = env!("CARGO_PKG_VERSION_MINOR").parse::<u16>().unwrap();
    let patch = env!("CARGO_PKG_VERSION_PATCH").parse::<u16>().unwrap();
    let hi = u32::from(major) << 16 | u32::from(minor);
    let lo = u32::from(patch) << 16;
    let fixed = [
        0xfeef04bd, 0x10000, hi, lo, hi, lo, 0x3f, 0, 0x40004, 1, 0, 0, 0,
    ]
    .into_iter()
    .flat_map(u32::to_le_bytes)
    .collect::<Vec<_>>();
    let strings = [
        ("FileDescription", "叠卷 · FoldArc Rust"),
        ("FileVersion", version),
        ("ProductName", "FoldArc Rust"),
        ("ProductVersion", version),
        ("OriginalFilename", "FoldArc.exe"),
    ]
    .map(|(key, value)| node(key, true, &utf16(value), &[]));
    let lang = node("080404B0", true, &[], &strings);
    let translation = node("Translation", false, &[4, 8, 0xb0, 4], &[]);
    node(
        "VS_VERSION_INFO",
        false,
        &fixed,
        &[
            node("StringFileInfo", true, &[], &[lang]),
            node("VarFileInfo", true, &[], &[translation]),
        ],
    )
}
