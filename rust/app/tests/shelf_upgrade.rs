//! All paths, receipts and approval state are confined to a fresh test profile.
use foldarc::{
    plugins::Registry,
    preferences,
    session::{Command, Session},
    shelf::Shelf,
};
use foldarc_core::catalog::{Cancel, Result};
use serde_json::json;
use std::{fs, path::Path, sync::Arc};

fn provider(root: &Path, id: &str) -> Shelf {
    Shelf {
        id: id.into(),
        name: id.into(),
        root: root.join("shelves").join(id),
        mib: 8,
        days: 7,
        storage: if id == "station" { 2 } else { 1 },
    }
}

fn open(spec: &Shelf) -> Result<Session> {
    let mut session = Session::default();
    session.apply(
        Command {
            value: spec.id.clone(),
            providers: Some(Arc::new(vec![spec.clone()])),
            ..Command::new("shelf")
        },
        &Cancel::default(),
    )?;
    Ok(session)
}

#[test]
fn old_rust_receipts_survive_reopening_and_disabling_a_provider() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    for id in ["station", "clipboard"] {
        let spec = provider(tmp.path(), id);
        let base = spec.root.join("item-old123");
        fs::create_dir_all(base.join("data"))?;
        let data = base.join("data/original.txt");
        fs::write(&data, b"notes")?;
        // Literal fixture from the original Rust metadata schema. Do not
        // serialize today's Record here: the test must catch schema drift.
        let receipt = json!({
            "name":"标签.txt","leaf":"original.txt","dir":false,"created":1700000000,
            "kind":if id == "clipboard" { "text" } else { "file" },
            "bytes":5,"link":null,"format":"text","summary":""
        })
        .to_string();
        let record = base.join("record.json");
        fs::write(&record, &receipt)?;
        let mut s = open(&spec)?;
        let cancel = Cancel::default();
        s.apply(Command::new("all"), &cancel)?;
        assert_eq!(s.frame(&[]).preview.unwrap().bytes(&cancel)?, b"notes");
        s.apply(
            Command {
                providers: Some(Arc::new(vec![])),
                ..Command::new("providers")
            },
            &cancel,
        )?;
        assert!(s.outbound(None, &cancel).is_err());
        assert_eq!(open(&spec)?.frame(&[]).view["count"], 1);
        assert_eq!(fs::read_to_string(&record)?, receipt);
        assert_eq!(fs::read(&data)?, b"notes");
    }
    Ok(())
}

#[test]
fn reference_rechecks_identity_after_rename_and_temporary_loss() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let spec = provider(tmp.path(), "station");
    let original = tmp.path().join("source.txt");
    let renamed = tmp.path().join("renamed.txt");
    let other = tmp.path().join("other");
    fs::create_dir(&other)?;
    fs::write(&original, b"x")?;
    let cancel = Cancel::default();
    spec.import(std::slice::from_ref(&original), false, &cancel)?;
    spec.list()?.entry(0)?.rename("别名.txt")?;
    fs::rename(&original, &renamed)?;
    fs::write(&original, b"replacement")?;
    fs::write(&renamed, b"original after edit")?;
    let mut s = open(&spec)?;
    s.apply(Command::new("all"), &cancel)?;
    let frame = s.frame(&[]);
    assert_eq!(frame.view["rows"][0]["name"], "别名.txt");
    assert_eq!(frame.view["rows"][0]["size"], "19 B");
    assert_eq!(frame.view["previewInfo"], "引用 · 原文件");
    assert_eq!(
        frame.preview.as_ref().unwrap().bytes(&cancel)?,
        b"original after edit"
    );
    assert_eq!(s.outbound(None, &cancel)?, vec![renamed.clone()]);
    let away = other.join("away.txt");
    fs::rename(&renamed, &away)?;
    assert!(frame.preview.unwrap().bytes(&cancel).is_err());
    assert!(s.outbound(None, &cancel).is_err());
    assert!(s.apply(Command::new("enter"), &cancel).is_err());
    s.apply(Command::new("refresh"), &cancel)?;
    s.apply(Command::new("all"), &cancel)?;
    let frame = s.frame(&[]);
    assert_eq!(frame.view["rows"][0]["type"], "引用已失效");
    assert_eq!(frame.view["previewInfo"], "引用已失效");
    assert_eq!(frame.view["count"], 1);
    fs::rename(&away, &renamed)?;
    assert_eq!(s.outbound(None, &cancel)?, vec![renamed]);
    s.apply(Command::new("refresh"), &cancel)?;
    assert_ne!(s.frame(&[]).view["rows"][0]["type"], "引用已失效");
    assert_eq!(spec.list()?.entry(0)?.name(), "别名.txt");
    assert_eq!(fs::read(&original)?, b"replacement");
    Ok(())
}

#[test]
fn reinstall_keeps_shelf_data_but_not_permission() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let sample = include_bytes!("../../../docs/examples/review-shelf.json");
    let spec = provider(tmp.path(), "review-desk");
    let mut plugins = Registry::load(tmp.path().to_owned());
    plugins.add(sample)?;
    assert!(!plugins.get(&spec.id)?.active());
    plugins.enable(&spec.id, true)?;
    let path = tmp.path().join("example.txt");
    fs::write(&path, b"saved copy")?;
    spec.import(&[path], false, &Cancel::default())?;
    plugins.uninstall(&spec.id)?;
    assert!(plugins.get(&spec.id).is_err());
    let mut restarted = Registry::load(tmp.path().to_owned());
    restarted.add(sample)?;
    assert!(!restarted.get(&spec.id)?.active());
    assert_eq!(fs::read(spec.list()?.entry(0)?.source()?)?, b"saved copy");
    let defaults = preferences::defaults();
    assert_eq!(defaults["History"], false);
    assert_eq!(defaults["Station"], true);
    Ok(())
}

#[test]
fn foreign_and_unrecognized_receipts_stay_untouched() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let spec = provider(tmp.path(), "station");
    let go = spec.root.join("records").join("a".repeat(64));
    let future = spec.root.join("item-newer");
    fs::create_dir_all(&go)?;
    fs::create_dir(&future)?;
    fs::write(
        go.join("entry.json"),
        br#"{"Name":"example.txt","Created":"2026-01-01T00:00:00Z"}"#,
    )?;
    fs::write(future.join("record.json"), br#"{"version":999}"#)?;
    let list = spec.list()?;
    assert!(list.list.is_empty());
    assert_eq!(list.broken, 1);
    assert!(go.join("entry.json").is_file());
    assert_eq!(fs::read(future.join("record.json"))?, br#"{"version":999}"#);
    Ok(())
}

#[test]
fn renamed_directories_and_files_share_a_scan_without_crossing_parents() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let spec = provider(tmp.path(), "station");
    let cancel = Cancel::default();
    let folder = tmp.path().join("folder");
    let file = tmp.path().join("note.txt");
    fs::create_dir(&folder)?;
    fs::write(&file, b"original")?;
    spec.import(&[folder.clone(), file.clone()], false, &cancel)?;
    let renamed = tmp.path().join("folder2");
    let renamed_file = tmp.path().join("note2.txt");
    fs::rename(&folder, &renamed)?;
    fs::rename(&file, &renamed_file)?;
    fs::create_dir(&folder)?;
    fs::write(&file, b"replacement")?;
    let mut s = open(&spec)?;
    s.apply(Command::new("all"), &cancel)?;
    let mut paths = s.outbound(None, &cancel)?;
    paths.sort();
    assert_eq!(paths, vec![renamed.clone(), renamed_file.clone()]);
    fs::rename(&renamed_file, renamed.join("nested.txt"))?;
    s.apply(Command::new("refresh"), &cancel)?;
    s.apply(Command::new("all"), &cancel)?;
    assert!(s.outbound(None, &cancel).is_err());
    let rows = s.frame(&[]).view["rows"].as_array().unwrap().clone();
    assert_eq!(rows.iter().filter(|r| r["type"] == "引用已失效").count(), 1);
    assert!(folder.is_dir());
    assert_eq!(fs::read(file)?, b"replacement");
    Ok(())
}
