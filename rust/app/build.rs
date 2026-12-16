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
    fs::write(out.join("main.uix"), markup).unwrap();
}
