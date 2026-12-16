use serde_json::Value;
use std::env;
use std::fs;
use std::path::PathBuf;

fn main() {
    println!("cargo:rerun-if-changed=../../src/ui/main.uix");
    println!("cargo:rerun-if-changed=../../src/ui/icons.json");
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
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
