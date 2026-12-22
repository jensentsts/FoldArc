//! Corresponding 1.6.2 behaviors from workspace_flow_test, folder_roots_test,
//! address_test and the original Back/Forward journey.
use foldarc::{
    session::{Command, Session},
    shelf::Shelf,
};
use foldarc_core::{
    catalog::{Cancel, Result},
    pack::{Draft, Save},
};
use std::{fs, path::Path, sync::Arc};

fn go(s: &mut Session, op: &str, value: &str) -> Result<()> {
    s.apply(
        Command {
            value: value.into(),
            ..Command::new(op)
        },
        &Cancel::default(),
    )
}
fn path(s: &mut Session, name: &Path) -> Result<()> {
    go(s, "address", &format!("\"{}\"", name.display()))
}
fn make_archive(p: &Path) -> Result<()> {
    let mut d = Draft::default();
    for (name, dir) in [
        ("项目", true),
        ("项目/a", true),
        ("项目/a/doc.txt", false),
        ("项目/b", true),
    ] {
        d.create(name, dir)?;
    }
    d.save(p, Save::default(), &Cancel::default())
}
fn shelves(s: &mut Session, p: &Path) -> Result<()> {
    let providers = ["clipboard", "station"]
        .into_iter()
        .map(|id| Shelf {
            id: id.into(),
            name: if id == "station" {
                "文件中转站"
            } else {
                "剪切板"
            }
            .into(),
            root: p.join(id),
            mib: 2,
            days: 30,
            storage: 1,
        })
        .collect::<Vec<_>>();
    providers[0].capture("记录.txt", "text", "text", "会议", b"work")?;
    s.apply(
        Command {
            providers: Some(Arc::new(providers)),
            ..Command::new("providers")
        },
        &Cancel::default(),
    )
}

#[test]
fn caption_switch_restores_folder_and_draft_without_opening_new_tabs() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let folder = tmp.path();
    fs::write(folder.join("说明.txt"), b"note")?;
    let mut s = Session::default();
    path(&mut s, folder)?;
    go(&mut s, "search", "说明")?;
    go(&mut s, "all", "")?;
    go(&mut s, "bench", "")?;
    assert_eq!(s.frame(&[]).view["desk"], true);
    fs::write(folder.join("说明 2.txt"), b"new")?;
    for op in ["manager", "back", "forward"] {
        go(&mut s, op, "")?;
        let v = s.frame(&[]).view;
        if op == "back" {
            assert_eq!(v["desk"], true);
            assert_eq!(v["workspace"], true);
        } else {
            assert_eq!(v["workspace"], false);
            assert_eq!(s.local_dir(), Some(folder));
            assert_eq!(v["query"], "说明");
            assert_eq!(v["selected"], 1);
            assert_eq!(v["name"], "说明.txt");
            assert_eq!(v["count"], 2);
        }
    }
    go(&mut s, "bench", "")?;
    go(&mut s, "new", "")?;
    go(&mut s, "newfile", "订单.txt")?;
    for op in ["manager", "bench", "home", "resume"] {
        go(&mut s, op, "")?;
        let v = s.frame(&[]).view;
        if op == "manager" {
            assert_eq!(v["workspace"], false);
            assert_eq!(v["name"], "说明.txt");
        } else if op == "home" {
            assert_eq!(v["hasBook"], true);
        } else {
            assert_eq!(v["workspace"], true);
            assert_eq!(v["tab"], 1);
            assert_eq!(v["dirty"], true);
            assert_eq!(v["count"], 1);
        }
    }
    Ok(())
}

#[test]
fn manager_from_virtual_and_pinned_roots_keeps_filters_and_selection() -> Result<()> {
    let root = tempfile::tempdir()?;
    let start = root.path().join("folder");
    let pin = root.path().join("pin");
    fs::create_dir_all(&start)?;
    fs::create_dir_all(pin.join("child"))?;
    let mut s = Session::default();
    shelves(&mut s, root.path())?;
    path(&mut s, &start)?;
    go(&mut s, "new", "")?;
    path(&mut s, &pin)?;
    go(&mut s, "enter", "")?;
    for op in ["manager", "bench"] {
        go(&mut s, op, "")?;
    }
    assert_eq!(s.local_dir(), Some(pin.join("child").as_path()));
    assert_eq!(s.frame(&[]).view["pinned"], true);
    go(&mut s, "address", "剪切板")?;
    s.apply(
        Command {
            id: 7,
            value: "days".into(),
            ..Command::new("shelfFilter")
        },
        &Cancel::default(),
    )?;
    go(&mut s, "shelfFilter", "text")?;
    go(&mut s, "search", "会议")?;
    go(&mut s, "all", "")?;
    for op in ["manager", "bench", "manager", "back"] {
        go(&mut s, op, "")?;
        let v = s.frame(&[]).view;
        if op == "manager" {
            assert_eq!(s.local_dir(), Some(start.as_path()));
            assert_eq!(v["workspace"], false);
        } else {
            assert_eq!(v["workspace"], true);
            assert_eq!(v["Shelf"], 1);
            assert_eq!(v["shelfDays"], 7);
            assert_eq!(v["shelfKind"], "text");
            assert_eq!(v["query"], "会议");
            assert_eq!(v["selected"], 1);
        }
    }
    go(&mut s, "address", "文件中转站")?;
    assert_eq!(s.frame(&[]).view["shelfDays"], 0);
    go(&mut s, "manager", "")?;
    assert_eq!(s.local_dir(), Some(start.as_path()));
    go(&mut s, "bench", "")?;
    assert_eq!(s.frame(&[]).view["Shelf"], 2);
    go(&mut s, "shelf", "clipboard")?;
    let v = s.frame(&[]).view;
    assert_eq!(v["query"], "会议");
    assert_eq!(v["selected"], 1);
    assert_eq!(v["shelfDays"], 7);
    Ok(())
}

#[test]
fn missing_manager_and_stale_history_do_not_trap_the_user() -> Result<()> {
    let dir = tempfile::tempdir()?;
    let mut s = Session::default();
    for op in ["bench", "manager"] {
        go(&mut s, op, "")?;
    }
    assert_eq!(s.frame(&[]).view["locationGrid"], true);
    path(&mut s, dir.path())?;
    go(&mut s, "bench", "")?;
    dir.close()?;
    go(&mut s, "manager", "")?;
    assert_eq!(s.frame(&[]).view["locationGrid"], true);
    go(&mut s, "back", "")?;
    assert_eq!(s.frame(&[]).view["desk"], true);
    go(&mut s, "back", "")?;
    assert_eq!(s.frame(&[]).view["locationGrid"], true);
    go(&mut s, "forward", "")?;
    assert_eq!(s.frame(&[]).view["desk"], true);
    Ok(())
}

#[test]
fn typed_paths_select_without_launching_or_mistaking_office_for_zip() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let sub = tmp.path().join("a & b.zip");
    fs::create_dir(&sub)?;
    make_archive(&sub.join("report.zip"))?;
    fs::rename(sub.join("report.zip"), sub.join("report.docx"))?;
    let mut s = Session::default();
    path(&mut s, tmp.path())?;
    go(&mut s, "address", "a & b.zip")?;
    assert_eq!(s.local_dir(), Some(sub.as_path()));
    go(&mut s, "address", r#""report.docx""#)?;
    let f = s.frame(&[]);
    assert_eq!(f.view["name"], "report.docx");
    assert_eq!(f.view["archive"], false);
    assert!(f.external.is_none());
    go(&mut s, "back", "")?;
    let v = s.frame(&[]).view;
    assert_eq!(s.local_dir(), Some(tmp.path()));
    assert!(go(&mut s, "address", "missing").is_err());
    assert_eq!(v, s.frame(&[]).view);
    go(&mut s, "forward", "")?;
    assert_eq!(s.frame(&[]).view["name"], "report.docx");
    Ok(())
}

#[test]
fn explicit_and_explorer_style_addresses_reach_the_same_nested_directory() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let inner = tmp.path().join("内层.zip");
    let outer = tmp.path().join("外层.zip");
    make_archive(&inner)?;
    let mut d = Draft::default();
    d.add("", &[inner], &Cancel::default())?;
    d.save(&outer, Save::default(), &Cancel::default())?;
    let mut s = Session::default();
    path(&mut s, tmp.path())?;
    go(&mut s, "address", r#"外层.zip\内层.zip\项目\a"#)?;
    let full = format!("{}!/内层.zip!/项目/a", outer.display());
    let v = s.frame(&[]).view;
    assert_eq!(v["address"], full);
    assert_eq!(v["Depth"], 1);
    assert_eq!(v["crumbs"][0]["name"], "外层.zip");
    assert_eq!(v["crumbs"][1]["name"], "内层.zip");
    for (route, title) in [
        ("../b", "b"),
        ("/项目/a", "a"),
        ("..", "项目"),
        ("/", "内层.zip"),
    ] {
        go(&mut s, "address", route)?;
        assert_eq!(s.frame(&[]).view["title"], title);
    }
    go(&mut s, "manager", "")?;
    assert_eq!(s.local_dir(), Some(tmp.path()));
    go(&mut s, "address", &full)?;
    assert_eq!(s.frame(&[]).view["address"], full);
    assert_eq!(s.frame(&[]).view["openTabs"], v["openTabs"]);
    Ok(())
}

#[cfg(unix)]
#[test]
fn literal_names_win_over_explorer_archive_separators() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let base = tmp.path().join(r"本地\项目");
    fs::create_dir(&base)?;
    let outer = base.join("外层.zip");
    make_archive(&outer)?;
    let literal = base.join(r"外层.zip\项目\a");
    fs::create_dir(&literal)?;
    let mut s = Session::default();
    path(&mut s, &literal)?;
    assert_eq!(s.local_dir(), Some(literal.as_path()));
    path(&mut s, &base)?;
    go(&mut s, "address", r"外层.zip!\项目/b")?;
    assert_eq!(
        s.frame(&[]).view["address"],
        format!("{}!/项目/b", outer.display())
    );
    Ok(())
}

#[test]
fn discard_only_reopens_existing_archives_and_is_transactional() -> Result<()> {
    let temp = tempfile::tempdir()?;
    let outer = temp.path().join("归档.zip");
    make_archive(&outer)?;
    let mut s = Session::default();
    go(&mut s, "new", "")?;
    assert!(go(&mut s, "discardLock", "").is_err());
    path(&mut s, &outer)?;
    go(&mut s, "lock", "")?;
    go(&mut s, "address", "项目/a")?;
    go(&mut s, "newfile", "草稿.txt")?;
    let before = s.frame(&[]).view;
    assert_eq!(before["count"], 2);
    let saved = fs::read(&outer)?;
    fs::remove_file(&outer)?;
    assert!(go(&mut s, "discardLock", "").is_err());
    assert_eq!(s.frame(&[]).view, before);
    fs::write(&outer, &saved)?;
    go(&mut s, "discardLock", "")?;
    let v = s.frame(&[]).view;
    assert_eq!(v["dirty"], false);
    assert_eq!(v["locked"], true);
    assert_eq!(v["count"], 1);
    assert_eq!(v["title"], "a");
    assert_eq!(fs::read(&outer)?, saved);
    Ok(())
}

#[test]
fn suggestions_keep_a_draft_unsaved_and_avoid_existing_names() -> Result<()> {
    let dir = tempfile::tempdir()?;
    let root = dir.path();
    let doc = root.join("资料.txt");
    fs::write(&doc, b"content")?;
    fs::write(root.join("资料.zip"), b"keep")?;
    let mut s = Session::default();
    path(&mut s, root)?;
    go(&mut s, "new", "")?;
    assert_eq!(s.frame(&[]).view["rootName"], "新建压缩包.zip");
    go(&mut s, "new", "")?;
    assert_eq!(s.frame(&[]).view["rootName"], "新建压缩包 (2).zip");
    s.apply(
        Command {
            paths: vec![doc],
            ..Command::new("new")
        },
        &Cancel::default(),
    )?;
    let v = s.frame(&[]).view;
    assert_eq!(v["rootName"], "资料 (2).zip");
    assert_eq!(
        v["target"],
        root.join("资料 (2).zip").to_string_lossy().as_ref()
    );
    assert_eq!(v["saved"], false);
    assert_eq!(v["draft"], true);
    assert_eq!(fs::read(root.join("资料.zip"))?, b"keep");
    Ok(())
}

#[test]
fn replaced_folder_never_becomes_an_archive_in_the_manager() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let folder = tmp.path().join("项目.zip");
    fs::create_dir(&folder)?;
    let mut s = Session::default();
    path(&mut s, &folder)?;
    go(&mut s, "bench", "")?;
    fs::remove_dir(&folder)?;
    make_archive(&folder)?;
    go(&mut s, "manager", "")?;
    let v = s.frame(&[]).view;
    assert_eq!(v["locationGrid"], true);
    assert_eq!(v["workspace"], false);
    assert!(s.local_dir().is_none());
    Ok(())
}

#[test]
fn duplicate_clipboard_labels_do_not_change_the_selected_record() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let shelf = Shelf {
        id: "clipboard".into(),
        name: "剪切板".into(),
        root: tmp.path().join("clipboard"),
        mib: 2,
        days: 7,
        storage: 1,
    };
    shelf.capture("笔记.txt", "text", "text", "same", b"original")?;
    let mut s = Session::default();
    let c = Cancel::default();
    s.apply(
        Command {
            providers: Some(Arc::new(vec![shelf.clone()])),
            value: shelf.id.clone(),
            ..Command::new("shelf")
        },
        &c,
    )?;
    go(&mut s, "all", "")?;
    go(&mut s, "manager", "")?;
    shelf.capture("笔记.txt", "text", "text", "same", b"later")?;
    go(&mut s, "bench", "")?;
    let f = s.frame(&[]);
    assert_eq!(f.view["count"], 2);
    assert_eq!(f.view["selected"], 1);
    assert_eq!(f.preview.unwrap().bytes(&c)?, b"original");
    Ok(())
}

#[test]
fn system_navigation_uses_provider_identity_and_permissions() -> Result<()> {
    let mut s = Session::default();
    let root = foldarc::locations::SystemLocation::root();
    go(&mut s, "systemLocation", root.id())?;
    let view = s.frame(&[]).view;
    assert_eq!(view["systemId"], root.id());
    assert_eq!(view["title"], root.title());
    assert_eq!(view["kind"], foldarc_core::catalog::Format::Folder.label());
    assert_eq!(view["estimate"], root.title());
    assert_eq!(view["systemIcon"], root.icon());
    assert_eq!(view["Actions"]["Create"], false);
    assert_eq!(view["Actions"]["Select"], true);
    assert_eq!(s.pane_model(&[])["Items"][0]["SystemId"], root.id());
    assert!(go(&mut s, "systemLocation", "system:unknown").is_err());
    assert_eq!(s.system_location(), Some(root));
    let folder = tempfile::tempdir()?;
    path(&mut s, folder.path())?;
    assert_eq!(s.system_location(), None);
    assert_eq!(s.frame(&[]).view["kind"], view["kind"]);
    go(&mut s, "back", "")?;
    assert_eq!(s.system_location(), Some(root));
    assert_eq!(s.frame(&[]).view["kind"], view["kind"]);
    go(&mut s, "bench", "")?;
    let desk = s.frame(&[]).view;
    assert_eq!(desk["kind"], "文件工作台");
    assert_eq!(desk["estimate"], "");
    Ok(())
}
