use serde_json::Value;
use std::env;
use std::fs;
use std::path::PathBuf;

fn main() {
    println!("cargo:rerun-if-changed=../../src/ui/main.uix");
    println!("cargo:rerun-if-changed=../../src/ui/icons.json");
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    if env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows")
        && env::var("CARGO_CFG_TARGET_ENV").as_deref() == Ok("msvc")
    {
        embed_icon(&out);
    }
    let icons: Value = serde_json::from_str(include_str!("../../src/ui/icons.json")).unwrap();
    let mut markup = String::from(include_str!("../../src/ui/main.uix"));
    println!("cargo:rerun-if-changed=../../src/ui/archive_outline.uix");
    markup = markup.replace(
        "<!--ARCHIVE_OUTLINE-->",
        include_str!("../../src/ui/archive_outline.uix"),
    );
    println!("cargo:rerun-if-changed=../../src/ui/preview_head.uix");
    let (header, body) = include_str!("../../src/ui/preview_head.uix")
        .split_once("<!--SPLIT_BODY-->")
        .expect("preview layout needs its body marker");
    markup = markup
        .replace("<!--PREVIEW_HEAD-->", header)
        .replace("<!--PREVIEW_BODY-->", body);
    println!("cargo:rerun-if-changed=../../src/ui/markdown.uix");
    markup = markup.replace(
        "<!--MARKDOWN_PREVIEW-->",
        include_str!("../../src/ui/markdown.uix"),
    );
    println!("cargo:rerun-if-changed=../../src/ui/media.uix");
    markup = markup.replace(
        "<!--MEDIA_PREVIEW-->",
        include_str!("../../src/ui/media.uix"),
    );
    println!("cargo:rerun-if-changed=../../src/ui/menus.uix");
    markup = markup.replace(
        "<!--CONTEXT_MENUS-->",
        include_str!("../../src/ui/menus.uix"),
    );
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
    println!("cargo:rerun-if-changed=../../src/ui/languages.txt");
    let mut dictionaries = [String::new(), String::new(), String::new()];
    let mut seen = std::collections::HashSet::new();
    for (n, line) in include_str!("../../src/ui/languages.txt")
        .lines()
        .enumerate()
    {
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

// MSVC and lld-link accept a compiled resource directly. Emit only the
// standard numeric RT_ICON and RT_GROUP_ICON records, without invoking rc.exe.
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
    let path = out.join("foldarc.res");
    fs::write(&path, res).unwrap();
    println!("cargo:rustc-link-arg-bin=foldarc={}", path.display());
}
