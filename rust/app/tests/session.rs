use foldarc::session::{Command, Session};
use foldarc_core::catalog::{Cancel, Result};
use std::fs;

#[test]
fn image_open_selects_the_right_page_and_keeps_back_history() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    for n in 0..100 {
        fs::write(tmp.path().join(format!("{n}.txt")), [])?;
    }
    let file = tmp.path().join("z.PNG");
    fs::write(&file, b"image")?;
    let mut s = Session::default();
    let cancel = Cancel::default();
    s.apply(Command::open(vec![file]), &cancel)?;
    let frame = s.frame(&[]);
    assert_eq!(frame.view["page"], 1);
    assert_eq!(frame.view["selected"], 1);
    assert_eq!(frame.preview.unwrap().filename(), "z.PNG");
    s.apply(Command::new("back"), &cancel)?;
    assert_eq!(s.frame(&[]).view["home"], true);
    Ok(())
}
#[test]
fn batch_groups_matching_trees_and_preserves_prior_tabs() -> Result<()> {
    use foldarc_core::pack::{Draft, Save};
    let tmp = tempfile::tempdir()?;
    let cancel = Cancel::default();
    let mut session = Session::default();
    session.apply(Command::new("new"), &cancel)?;
    let mut batch = Vec::new();
    for (name, dirs) in [
        ("v1", ["src", "docs", "test"]),
        ("other", ["photos", "trip", "food"]),
        ("v2", ["src", "docs", "test"]),
    ] {
        let path = tmp.path().join(format!("{name}.zip"));
        let mut draft = Draft::default();
        for dir in dirs {
            draft.create(&format!("{name}/{dir}"), true)?;
        }
        draft.save(&path, Save::default(), &cancel)?;
        batch.push(path);
    }
    session.apply(Command::open(batch), &cancel)?;
    let view = session.frame(&[]).view;
    assert_eq!(view["openTabs"], serde_json::json!([1, 2, 4, 3]));
    assert_eq!(view["tab"], 2);
    Ok(())
}
#[test]
fn navigation_lock_and_failed_operation() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let file = tmp.path().join("进度.txt");
    fs::write(&file, "重要")?;
    let mut s = Session::default();
    let cancel = Cancel::default();
    s.apply(Command::open(vec![tmp.path().to_owned()]), &cancel)?;
    s.apply(
        Command {
            paths: vec![file],
            ..Command::new("new")
        },
        &cancel,
    )?;
    s.apply(Command::new("select"), &cancel)?;
    assert_eq!(
        s.frame(&[]).preview.unwrap().bytes(&cancel)?,
        "重要".as_bytes()
    );
    s.apply(Command::new("lock"), &cancel)?;
    let v = s.frame(&[]).view;
    assert!(v["locked"] == true && v["dirty"] == true);
    assert!(s.apply(Command::new("remove"), &cancel).is_err());
    assert!(
        s.apply(
            Command {
                id: 1,
                ..Command::new("close")
            },
            &cancel
        )
        .is_err()
    );
    assert!(
        s.apply(Command::open(vec![tmp.path().join("missing.zip")]), &cancel)
            .is_err()
    );
    assert_eq!(s.frame(&[]).view, v);
    s.apply(Command::new("new"), &cancel)?;
    assert_eq!(s.frame(&[]).view["tab"], 2);
    for op in ["home", "back", "back"] {
        s.apply(Command::new(op), &cancel)?;
    }
    let previous = s.frame(&[]).view;
    assert_eq!(previous["tab"], 1);
    assert_eq!(previous["selected"], 1);
    assert_eq!(previous["locked"], true);
    s.apply(Command::new("forward"), &cancel)?;
    assert_eq!(s.frame(&[]).view["tab"], 2);
    s.apply(Command::new("explore"), &cancel)?;
    assert_eq!(s.frame(&[]).view["count"], 1);
    s.apply(Command::new("bench"), &cancel)?;
    assert_eq!(s.frame(&[]).view["tab"], 2);
    s.apply(
        Command {
            id: 2,
            ..Command::new("close")
        },
        &cancel,
    )?;
    s.apply(
        Command {
            id: 1,
            confirmed: true,
            ..Command::new("close")
        },
        &cancel,
    )?;
    assert_eq!(s.frame(&[]).view["desk"], true);
    Ok(())
}

#[test]
fn save_then_edit_and_switch() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let file = tmp.path().join("文件.txt");
    let output = tmp.path().join("归档.zip");
    fs::write(&file, "内容")?;
    let mut s = Session::default();
    let cancel = Cancel::default();
    s.apply(
        Command {
            paths: vec![file],
            ..Command::new("new")
        },
        &cancel,
    )?;
    s.apply(
        Command {
            paths: vec![output.clone()],
            ..Command::new("save")
        },
        &cancel,
    )?;
    let v = s.frame(&[]).view;
    assert_eq!(v["locked"], true);
    assert_eq!(v["saved"], true);
    s.apply(Command::new("lock"), &cancel)?;
    s.apply(Command::new("select"), &cancel)?;
    s.apply(
        Command {
            value: "修改.txt".into(),
            ..Command::new("rename")
        },
        &cancel,
    )?;
    s.apply(Command::new("new"), &cancel)?;
    s.apply(Command::open(vec![output.clone()]), &cancel)?;
    assert_eq!(s.frame(&[]).view["rows"][0]["name"], "修改.txt");
    assert!(
        s.apply(
            Command {
                paths: vec![output.clone()],
                ..Command::new("save")
            },
            &cancel
        )
        .is_err()
    );
    s.apply(
        Command {
            paths: vec![output],
            confirmed: true,
            ..Command::new("save")
        },
        &cancel,
    )?;
    assert_eq!(s.frame(&[]).view["dirty"], false);
    assert_eq!(fs::read_to_string(tmp.path().join("文件.txt"))?, "内容");
    Ok(())
}

#[test]
fn local_edit_creates_valid_documents_and_never_overwrites() -> Result<()> {
    let temp = tempfile::tempdir()?;
    let mut s = Session::default();
    let c = Cancel::default();
    s.apply(Command::open(vec![temp.path().to_owned()]), &c)?;
    let edit = |op: &str, value: &str| Command {
        value: value.into(),
        ..Command::new(op)
    };
    s.apply(edit("mkdir", "目录"), &c)?;
    for name in ["资料.docx", "表格.xlsx", "演示.pptx", "空压缩包.zip"] {
        s.apply(edit("newfile", name), &c)?;
        let path = temp.path().join(name);
        assert_eq!(s.selected_paths()?.as_slice(), std::slice::from_ref(&path));
        let zip = zip::ZipArchive::new(std::fs::File::open(&path)?)?;
        assert_eq!(zip.is_empty(), name.ends_with("zip"));
        assert!(s.apply(edit("newfile", name), &c).is_err());
    }
    assert!(s.apply(edit("rename", "资料.docx"), &c).is_err());
    assert!(s.apply(edit("rename", "../escape"), &c).is_err());
    s.apply(edit("rename", "新名称.zip"), &c)?;
    assert!(temp.path().join("新名称.zip").is_file());
    assert!(!temp.path().join("空压缩包.zip").exists());
    Ok(())
}

#[test]
fn tree_folds_are_local_and_the_active_root_returns_to_the_top() -> Result<()> {
    use foldarc_core::pack::{Draft, Save};
    let tmp = tempfile::tempdir()?;
    let path = tmp.path().join("folder.zip");
    let cancel = Cancel::default();
    let mut draft = Draft::default();
    for d in ["one/inner/deep", "two/other"] {
        draft.create(d, true)?;
    }
    draft.save(&path, Save::default(), &cancel)?;
    let mut s = Session::default();
    s.apply(Command::open(vec![path]), &cancel)?;
    let node = |s: &Session, n: &str| {
        s.frame(&[]).view["tree"]
            .as_array()
            .unwrap()
            .iter()
            .find(|r| r["name"] == n)
            .cloned()
    };
    let id = |s: &Session, n: &str| node(s, n).unwrap()["id"].as_u64().unwrap() as usize;
    let tab = id(&s, "folder.zip");
    let toggle = Command {
        id: id(&s, "one"),
        ..Command::new("branch")
    };
    s.apply(toggle.clone(), &cancel)?;
    assert!(node(&s, "inner").is_some());
    assert!(node(&s, "other").is_none());
    let inner = id(&s, "inner");
    s.apply(
        Command {
            id: inner,
            ..Command::new("enter")
        },
        &cancel,
    )?;
    assert_eq!(node(&s, "inner").unwrap()["active"], true);
    assert!(
        node(&s, "deep").unwrap()["branchPath"]
            .as_str()
            .unwrap()
            .ends_with("!/one/inner/deep")
    );
    let current = s.frame(&[]).view["address"].clone();
    s.apply(toggle, &cancel)?;
    assert!(node(&s, "inner").is_none());
    assert_eq!(s.frame(&[]).view["address"], current);
    s.apply(
        Command {
            id: tab,
            ..Command::new("rootDir")
        },
        &cancel,
    )?;
    assert_eq!(s.frame(&[]).view["archiveRoot"], true);
    s.apply(Command::new("back"), &cancel)?;
    assert_eq!(s.frame(&[]).view["address"], current);
    Ok(())
}
