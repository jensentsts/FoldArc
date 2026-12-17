use foldarc::shelf::Shelf;
use foldarc_core::catalog::{Cancel, Result};
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use std::{
    fs,
    path::{Path, PathBuf},
    process::Command,
};

struct Fixture {
    _temp: tempfile::TempDir,
    source: PathBuf,
    shelf: Shelf,
}

fn hex(bytes: &[u8]) -> String {
    use std::fmt::Write;
    let mut text = String::new();
    for b in bytes {
        write!(text, "{b:02x}").unwrap();
    }
    text
}

impl Fixture {
    fn new(id: &str) -> Result<Self> {
        let tmp = tempfile::tempdir()?;
        // macOS may expose the temporary directory through /var -> /private/var.
        // Use the physical fixture root so only the deliberately inserted links
        // in the refusal tests are encountered during import.
        #[cfg(unix)]
        let root = tmp.path().canonicalize()?;
        #[cfg(not(unix))]
        let root = tmp.path();
        let source = root.join("Go 旧版").join(format!("{id}-v1"));
        fs::create_dir_all(source.join("files"))?;
        fs::create_dir_all(source.join("records"))?;
        let shelf = Shelf {
            id: id.into(),
            name: id.into(),
            root: root.join("Rust 新版").join(id),
            mib: 64,
            days: 7,
            storage: 1,
        };
        Ok(Self {
            _temp: tmp,
            source,
            shelf,
        })
    }

    fn record(
        &self,
        name: &str,
        kind: &str,
        body: &[u8],
        extras: &[(&str, &[u8])],
        snapshot: bool,
    ) -> Result<PathBuf> {
        let dir = self
            .source
            .join("records")
            .join(hex(&Sha256::digest(name.as_bytes())));
        fs::create_dir(&dir)?;
        fs::write(self.source.join("files").join(name), body)?;
        let mut key = Sha256::new();
        key.update(format!("{}:", body.len()));
        key.update(body);
        let mut bytes = body.len();
        let mut names = Vec::new();
        for (i, (label, data)) in extras.iter().enumerate() {
            fs::write(dir.join(format!("format-{i:02}")), data)?;
            names.push(*label);
            key.update(format!("{}:", data.len()));
            key.update(data);
            key.update(label);
            bytes += data.len();
        }
        let mut meta = json!({
            "Name":name,"Kind":kind,"Bytes":bytes,
            "Created":"2024-01-01T08:00:00.123456789+08:00",
            "Key":if snapshot { String::new() } else { hex(&key.finalize()) }
        });
        if !names.is_empty() {
            meta["Formats"] = json!(names);
        }
        fs::write(dir.join("entry.json"), meta.to_string())?;
        Ok(dir)
    }
    fn run(&self) -> Result<foldarc::shelf::GoImportReport> {
        self.shelf.import_go_v1(&self.source, &Cancel::default())
    }
}

fn change(dir: &Path, key: &str, value: Value) -> Result<()> {
    let path = dir.join("entry.json");
    let mut meta: Value = serde_json::from_slice(&fs::read(&path)?)?;
    meta[key] = value;
    fs::write(path, meta.to_string())?;
    Ok(())
}

#[test]
fn verified_extra_formats_preserve_main_and_deduplicate_without_pruning() -> Result<()> {
    let f = Fixture::new("clipboard")?;
    let text = f.record(
        "文本.txt",
        "文本",
        b"hello",
        &[("HTML Format", b"abc")],
        false,
    )?;
    let original = fs::read_to_string(text.join("entry.json"))?;
    assert!(original.contains("920b41db40672b844e431590762a0bb61b49e8d43002d40c6c30b7b9808731c2"));
    let png = include_bytes!("../../../src/ui/assets/foldarc.png");
    f.record(
        "图片.png",
        "图片",
        png,
        &[("@text", b"pixels"), ("HTML Format", b"note")],
        false,
    )?;
    f.record("文件位置.txt", "文件", b"C:\\nothing.txt", &[], false)?;
    let a = f.run()?;
    assert_eq!(
        (a.imported, a.omitted_formats, a.snapshots),
        (3, 3, 0),
        "{a:?}"
    );
    assert_eq!(a.bytes, 5 + png.len() as u64 + 14);
    let list = f.shelf.list()?;
    assert_eq!(list.list.len(), 3);
    for r in &list.list {
        assert_eq!(r.created(), 1704067200);
        assert!(!r.is_reference());
        assert_eq!(
            fs::read(r.source()?)?,
            fs::read(f.source.join("files").join(r.name()))?
        );
        assert_eq!(
            r.format(),
            if r.name() == "图片.png" {
                "PNG"
            } else {
                "纯文本"
            }
        );
    }
    list.list[0].rename("标签.txt")?;
    let again = f.run()?;
    assert_eq!((again.imported, again.duplicates), (0, 3), "{again:?}");
    assert_eq!(fs::read_to_string(text.join("entry.json"))?, original);
    assert_eq!(fs::read(text.join("format-00"))?, b"abc");
    assert_eq!(fs::read_dir(&f.source)?.count(), 2);
    assert!(f.shelf.list()?.list.iter().any(|r| r.name() == "标签.txt"));
    Ok(())
}

#[test]
fn station_private_snapshots_never_resolve_refs_or_overwrite_changed_data() -> Result<()> {
    let f = Fixture::new("station")?;
    f.record("copy.dat", "文件", b"abc", &[], true)?;
    let r = f.record("link.txt", "文本", b"bad", &[], true)?;
    let replacement = f._temp.path().join("replacement");
    fs::write(&replacement, b"replacement")?;
    change(
        &r,
        "Ref",
        json!({"Path":replacement,"Identity":"old","Directory":false}),
    )?;
    let a = f.run()?;
    assert_eq!(
        (a.imported, a.snapshots, a.skipped.len()),
        (1, 1, 1),
        "{a:?}"
    );
    let old = f.shelf.list()?.entry(0)?.source()?;
    assert_eq!(fs::read(&old)?, b"abc");
    fs::write(&old, b"xyz")?;
    let again = f.run()?;
    assert_eq!(
        (again.imported, again.duplicates, again.skipped.len()),
        (0, 0, 2)
    );
    assert_eq!(fs::read(old)?, b"xyz");
    assert_eq!(fs::read(replacement)?, b"replacement");
    Ok(())
}

#[test]
fn rejects_bad_keys_links_unsafe_names_unknown_formats_and_oversize() -> Result<()> {
    let f = Fixture::new("clipboard")?;
    let extra = f.record(
        "tampered.txt",
        "文本",
        b"hello",
        &[("HTML Format", b"abc")],
        false,
    )?;
    fs::write(extra.join("format-00"), b"xyz")?;
    f.record("changed.txt", "文本", b"old", &[], false)?;
    fs::write(f.source.join("files/changed.txt"), b"new")?;
    let bad = f.record("name.txt", "文本", b"x", &[], false)?;
    change(&bad, "Name", json!("../escape.txt"))?;
    f.record("object.bin", "对象", b"raw", &[], false)?;
    f.record("fake.png", "图片", b"invalid", &[], false)?;
    let png = include_bytes!("../../../src/ui/assets/foldarc.png");
    let mut truncated = png[..33].to_vec();
    truncated.extend_from_slice(&png[png.len() - 12..]);
    f.record("missing-pixels.png", "图片", &truncated, &[], false)?;
    f.record("hardlink.txt", "文本", b"link", &[], false)?;
    fs::hard_link(
        f.source.join("files/hardlink.txt"),
        f._temp.path().join("outside"),
    )?;
    let huge = f.record("huge.txt", "文本", b"x", &[], false)?;
    change(&huge, "Bytes", json!(33554433))?;
    f.record("unkeyed.txt", "文本", b"x", &[], true)?;
    let rejected = f.run()?;
    assert_eq!(
        (rejected.imported, rejected.skipped.len()),
        (0, 9),
        "{rejected:?}"
    );
    assert!(f.shelf.list()?.list.is_empty());
    Ok(())
}

#[test]
fn overlapping_roots_cancel_and_quota_never_modify_originals() -> Result<()> {
    let mut f = Fixture::new("station")?;
    f.record("x.txt", "文本", b"abc", &[], true)?;
    let dest = f.shelf.root.clone();
    f.shelf.root = f.source.join("new");
    assert!(f.run().is_err());
    assert!(!f.shelf.root.exists());
    f.shelf.root = f.source.parent().unwrap().to_path_buf();
    assert!(f.run().is_err());
    f.shelf.root = dest;
    let cancel = Cancel::default();
    cancel.stop();
    assert!(f.shelf.import_go_v1(&f.source, &cancel).is_err());
    assert!(!f.shelf.root.exists());
    f.shelf.mib = 0;
    assert_eq!(f.run()?.skipped.len(), 1);
    assert_eq!(fs::read(f.source.join("files/x.txt"))?, b"abc");
    Ok(())
}

#[test]
fn cli_is_explicit_and_outputs_a_json_report() -> Result<()> {
    let f = Fixture::new("station")?;
    f.record("item.txt", "文本", b"test", &[], true)?;
    for count in [1, 0] {
        let out = Command::new(env!("CARGO_BIN_EXE_foldarc-cli"))
            .args(["import-go-shelf", "station"])
            .arg(&f.source)
            .arg(&f.shelf.root)
            .env("FOLDARC_CONFIG_DIR", f._temp.path().join("unused"))
            .output()?;
        assert!(
            out.status.success(),
            "{}",
            String::from_utf8_lossy(&out.stderr)
        );
        let report: Value = serde_json::from_slice(&out.stdout)?;
        assert_eq!(report["imported"], count);
        assert_eq!(report["duplicates"], 1 - count);
        assert!(!f._temp.path().join("unused").exists());
    }
    Ok(())
}

#[test]
fn record_limit_is_explicit_and_permission_state_is_untouched() -> Result<()> {
    let f = Fixture::new("station")?;
    for n in 0..513 {
        fs::create_dir(f.source.join("records").join(n.to_string()))?;
    }
    let report = f.run()?;
    assert!(report.truncated);
    assert_eq!(report.skipped.len(), 512);
    assert_eq!(report.imported, 0);
    assert!(!f.shelf.root.parent().unwrap().join("grants").exists());
    assert!(
        !f.shelf
            .root
            .parent()
            .unwrap()
            .join("settings.json")
            .exists()
    );
    Ok(())
}

#[test]
fn directory_payloads_and_record_links_are_not_followed() -> Result<()> {
    let f = Fixture::new("station")?;
    let meta = f.record("bad.txt", "文本", b"abc", &[], true)?;
    fs::hard_link(meta.join("entry.json"), f._temp.path().join("other.json"))?;
    f.record("folder.dat", "文件", b"abc", &[], true)?;
    let dir = f.source.join("files/folder.dat");
    fs::remove_file(&dir)?;
    fs::create_dir(&dir)?;
    fs::write(dir.join("hidden.txt"), b"abc")?;
    let report = f.run()?;
    assert_eq!((report.imported, report.skipped.len()), (0, 2));
    assert_eq!(fs::read(dir.join("hidden.txt"))?, b"abc");
    Ok(())
}

#[test]
fn old_capture_survives_next_write_without_changing_capture_date() -> Result<()> {
    let f = Fixture::new("clipboard")?;
    f.record("old.txt", "文本", b"old", &[], false)?;
    assert_eq!(f.run()?.imported, 1);
    f.shelf
        .capture("new.txt", "text", "纯文本", "new", b"new")?;
    let list = f.shelf.list()?;
    assert_eq!(list.list.len(), 2);
    let old = list.entry(1)?;
    assert_eq!(old.created(), 1704067200);
    let receipt = old.source()?.parent().unwrap().parent().unwrap().to_owned();
    fs::write(receipt.join("imported-at"), 1704067200u64.to_le_bytes())?;
    f.shelf
        .capture("later.txt", "text", "纯文本", "later", b"later")?;
    assert_eq!(f.shelf.list()?.list.len(), 2);
    assert!(!receipt.exists());
    assert_eq!(fs::read(f.source.join("files/old.txt"))?, b"old");
    Ok(())
}

#[test]
fn non_store_directory_is_untouched() -> Result<()> {
    let f = Fixture::new("station")?;
    f.record("item.txt", "文本", b"test", &[], true)?;
    fs::create_dir_all(&f.shelf.root)?;
    fs::write(f.shelf.root.join("private.txt"), b"unrelated")?;
    assert!(f.run().is_err());
    assert_eq!(fs::read_dir(&f.shelf.root)?.count(), 1);
    assert_eq!(fs::read(f.shelf.root.join("private.txt"))?, b"unrelated");
    Ok(())
}

#[test]
fn existing_malformed_stores_and_plugin_directories_are_not_modified() -> Result<()> {
    let mut f = Fixture::new("station")?;
    f.record("item.txt", "文本", b"test", &[], true)?;
    let private = f.shelf.root.join("item-existing");
    fs::create_dir_all(&private)?;
    fs::write(private.join("record.json"), b"invalid")?;
    assert!(f.run().is_err());
    assert!(!f.shelf.root.join(".lock").exists());
    for name in [
        "plugins",
        "grants",
        "shelves/clipboard",
        "shelves/custom-plugin",
    ] {
        f.shelf.root = f._temp.path().join(name);
        assert!(f.run().is_err());
        assert!(!f.shelf.root.exists());
    }
    Ok(())
}
