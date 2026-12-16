use foldarc::{
    session::{Command, Session},
    shelf::Shelf,
};
use foldarc_core::catalog::{Cancel, Result};
use std::{fs, path::Path, sync::Arc};

fn shelf(root: &Path, id: &str, storage: u8) -> Shelf {
    Shelf {
        id: id.into(),
        name: id.into(),
        root: root.join("shelves").join(id),
        mib: 2,
        days: 7,
        storage,
    }
}
fn go(op: &str, id: &str) -> Command {
    Command {
        value: id.into(),
        ..Command::new(op)
    }
}
#[test]
fn station_directory_copy_is_complete_or_not_visible() -> Result<()> {
    let d = tempfile::tempdir()?;
    let root = d.path();
    let spec = shelf(root, "station", 1);
    let folder = root.join("文件夹");
    fs::create_dir_all(folder.join("子目录/空文件夹"))?;
    fs::write(folder.join("子目录/文字.txt"), "note")?;
    let c = Cancel::default();
    let p = std::slice::from_ref(&folder);
    spec.import(p, false, &c)?;
    let list = spec.list()?;
    let saved = list.entry(0)?.source()?;
    assert_ne!(saved, folder);
    assert!(saved.join("子目录/空文件夹").is_dir());
    assert_eq!(fs::read(saved.join("子目录/文字.txt"))?, b"note");
    assert_eq!(list.usage, 4);
    fs::File::create(folder.join("huge.bin"))?.set_len(3 << 20)?;
    assert!(spec.import(p, false, &c).is_err());
    assert_eq!(spec.list()?.list.len(), 1);
    assert!(spec.import(&[root.to_owned()], false, &c).is_err());
    list.remove(&[0])?;
    assert!(folder.join("子目录/文字.txt").exists());
    assert!(!saved.exists());
    Ok(())
}
#[test]
fn reference_tracks_rename_but_never_substitutes_a_replacement() -> Result<()> {
    let d = tempfile::tempdir()?;
    let root = d.path();
    let spec = shelf(root, "station", 2);
    let old = root.join("a.txt");
    let new = root.join("renamed.txt");
    fs::write(&old, "original")?;
    spec.import(std::slice::from_ref(&old), false, &Cancel::default())?;
    let list = spec.list()?;
    assert!(list.entry(0)?.is_reference());
    list.entry(0)?.rename("标签.txt")?;
    fs::rename(&old, &new)?;
    fs::write(&old, "not the original")?;
    assert_eq!(list.entry(0)?.source()?, new);
    assert_eq!(spec.list()?.entry(0)?.name(), "标签.txt");
    fs::remove_file(&new)?;
    assert!(list.entry(0)?.source().is_err());
    list.remove(&[0])?;
    assert_eq!(fs::read(&old)?, b"not the original");
    Ok(())
}
#[test]
fn archive_to_station_then_back_and_reopen() -> Result<()> {
    let d = tempfile::tempdir()?;
    let root = d.path();
    let s = shelf(root, "station", 0);
    let folder = root.join("项目");
    fs::create_dir_all(folder.join("空"))?;
    fs::write(folder.join("a.txt"), b"archive")?;
    let mut session = Session::default();
    let c = Cancel::default();
    session.apply(
        Command {
            providers: Some(Arc::new(vec![s.clone()])),
            paths: vec![folder],
            ..Command::new("new")
        },
        &c,
    )?;
    session.apply(Command::new("all"), &c)?;
    let files = session.outbound(None, &c)?;
    assert_eq!(files.len(), 1);
    assert_eq!(fs::read(files[0].join("a.txt"))?, b"archive");
    assert!(files[0].join("空").is_dir());
    session.apply(Command::new("intoShelf"), &c)?;
    let list = s.list()?;
    assert!(list.entry(0)?.source()?.join("空").is_dir());
    assert_eq!(
        fs::read(list.entry(0)?.source()?.join("a.txt"))?,
        b"archive"
    );
    session.apply(
        Command {
            paths: vec![root.join("项目.zip")],
            ..Command::new("save")
        },
        &c,
    )?;
    session.apply(Command::new("intoShelf"), &c)?;
    session.apply(go("shelf", "station"), &c)?;
    assert!(session.local_dir().is_none());
    assert_eq!(session.frame(&[]).view["count"], 2);
    session.apply(Command::new("back"), &c)?;
    assert_eq!(session.frame(&[]).view["archive"], true);
    session.apply(Command::new("forward"), &c)?;
    session.apply(
        Command {
            providers: Some(Arc::default()),
            ..Command::new("providers")
        },
        &c,
    )?;
    assert_eq!(session.frame(&[]).view["desk"], true);
    session.apply(Command::new("back"), &c)?;
    assert_eq!(session.frame(&[]).view["archive"], true);
    assert_eq!(s.list()?.list.len(), 2);
    Ok(())
}
#[test]
fn clipboard_filter_uses_declared_content_and_record_payload() -> Result<()> {
    let d = tempfile::tempdir()?;
    let s = shelf(d.path(), "clipboard", 1);
    s.capture("文本.txt", "text", "text", "project 会议", b"notes")?;
    s.capture(
        "图片.png",
        "image",
        "PNG",
        "custom screenshot format",
        b"pixels",
    )?;
    let mut session = Session::default();
    let c = Cancel::default();
    session.apply(
        Command {
            providers: Some(Arc::new(vec![s])),
            ..go("shelf", "clipboard")
        },
        &c,
    )?;
    session.apply(go("shelfFilter", "image"), &c)?;
    assert_eq!(session.frame(&[]).view["count"], 1);
    session.apply(Command::new("all"), &c)?;
    assert_eq!(session.frame(&[]).preview.unwrap().bytes(&c)?, b"pixels");
    session.apply(go("shelfFilter", "text"), &c)?;
    session.apply(go("search", "会议"), &c)?;
    assert_eq!(session.frame(&[]).view["count"], 1);
    session.apply(Command::new("all"), &c)?;
    assert_eq!(session.frame(&[]).preview.unwrap().bytes(&c)?, b"notes");
    Ok(())
}

#[test]
fn folder_and_draft_roots_keep_their_own_location() -> Result<()> {
    let temp = tempfile::tempdir()?;
    let folder = temp.path().join("工作区");
    let child = folder.join("子目录");
    fs::create_dir_all(&child)?;
    let mut s = Session::default();
    let c = Cancel::default();
    s.apply(Command::new("new"), &c)?;
    s.apply(go("renameRoot", "交付"), &c)?;
    assert_eq!(s.frame(&[]).view["rootName"], "交付.zip");
    s.apply(
        Command {
            paths: vec![folder.clone()],
            ..Command::new("treeDrop")
        },
        &c,
    )?;
    assert_eq!(s.frame(&[]).view["pinned"], true);
    s.apply(Command::new("enter"), &c)?;
    assert_eq!(s.local_dir(), Some(child.as_path()));
    s.apply(
        Command {
            id: 1,
            ..Command::new("switch")
        },
        &c,
    )?;
    s.apply(
        Command {
            id: 2,
            ..go("reorder", "1")
        },
        &c,
    )?;
    assert_eq!(s.frame(&[]).view["tree"][0]["id"], 2);
    s.apply(Command::new("back"), &c)?;
    assert_eq!(s.local_dir(), Some(child.as_path()));
    s.apply(Command::new("up"), &c)?;
    assert_eq!(s.local_dir(), Some(folder.as_path()));
    s.apply(go("renameRoot", "工作"), &c)?;
    assert_eq!(s.frame(&[]).view["rootName"], "工作");
    assert!(folder.is_dir());
    s.apply(
        Command {
            id: 2,
            ..Command::new("close")
        },
        &c,
    )?;
    assert_eq!(s.frame(&[]).view["rootName"], "交付.zip");
    Ok(())
}
#[test]
fn metadata_sort_keeps_folders_first_and_unknowns_last() -> Result<()> {
    use foldarc_core::{
        Sort,
        catalog::{Catalog, ROOT},
    };
    let c = Catalog::collection(
        Path::new("items"),
        [
            ("apple", false, 1, 55),
            ("beta", false, 3, 2),
            ("folder", true, 0, 7),
        ],
    )?;
    assert_eq!(c.order(ROOT, Sort::Modified, false, "")?, [2, 1, 0]);
    assert_eq!(c.order(ROOT, Sort::Modified, true, "")?, [2, 0, 1]);
    Ok(())
}
