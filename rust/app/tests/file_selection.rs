use foldarc::session::{Command, PAGE, Session};
use foldarc_core::catalog::{Cancel, Result};

#[test]
fn file_selection_anchor_and_page_navigation() -> Result<()> {
    let dir = tempfile::tempdir()?;
    for i in 0..PAGE + 5 {
        std::fs::write(dir.path().join(format!("{i:03}.txt")), b"x")?;
    }
    let mut session = Session::default();
    let cancel = Cancel::default();
    session.apply(
        Command {
            value: dir.path().to_string_lossy().into_owned(),
            ..Command::new("address")
        },
        &cancel,
    )?;
    let view = session.frame(&[]).view;
    let id = |i: usize| view["rows"][i]["id"].as_u64().unwrap() as usize;
    let mut apply = |op: &str, n: usize, multi: bool, range: bool| -> Result<_> {
        session.apply(
            Command {
                id: n,
                multi,
                range,
                ..Command::new(op)
            },
            &cancel,
        )?;
        Ok(session.frame(&[]).view)
    };
    for _ in 0..2 {
        assert_eq!(apply("all", 0, false, false)?["selected"], PAGE + 5);
    }
    assert_eq!(apply("selectParent", 0, false, false)?["selected"], 0);
    assert_eq!(apply("focusPrev", 1, false, false)?["name"], "000.txt");
    apply("select", id(7), false, false)?;
    apply("select", id(2), true, false)?;
    assert_eq!(apply("select", id(2), true, false)?["selected"], 1);
    // Arrow movement starts at the last toggled row, even after deselection.
    assert_eq!(apply("focusNext", 1, false, false)?["name"], "003.txt");
    assert_eq!(apply("focusPrev", 2, false, true)?["selected"], 3);
    assert_eq!(apply("invert", 0, false, false)?["selected"], PAGE + 2);
    assert_eq!(apply("focusNext", 1, false, false)?["name"], "004.txt");
    apply("none", 0, false, false)?;
    apply("all", 0, false, false)?;
    assert_eq!(apply("select", id(1), true, true)?["selected"], PAGE + 5);
    apply("select", id(PAGE - 1), false, false)?;
    let next = apply("focusNext", 1, false, true)?;
    assert_eq!(next["page"], 1);
    assert_eq!(next["selected"], 2);
    assert_eq!(next["rows"][0]["selected"], true);
    assert_eq!(
        apply("focusNext", usize::MAX, false, false)?["name"],
        "100.txt"
    );
    assert_eq!(
        apply("focusPrev", usize::MAX, false, false)?["name"],
        "000.txt"
    );
    Ok(())
}

#[test]
fn virtual_window_and_marquee_follow_sorted_positions() -> Result<()> {
    let dir = tempfile::tempdir()?;
    let path = dir.path().join("large.zip");
    let mut zip = zip::ZipWriter::new(std::fs::File::create(&path)?);
    let opts =
        zip::write::SimpleFileOptions::default().compression_method(zip::CompressionMethod::Stored);
    for i in (0..10_000).rev() {
        zip.start_file(format!("{i:05}.txt"), opts)?;
    }
    drop(zip.finish()?);
    let mut session = Session::default();
    let cancel = Cancel::default();
    session.apply(Command::open(vec![path]), &cancel)?;
    let mut act = |op, id, value: &str, multi, range| -> Result<_> {
        session.apply(
            Command {
                id,
                value: value.into(),
                multi,
                range,
                ..Command::new(op)
            },
            &cancel,
        )?;
        let view = session.frame(&[]).view;
        if op == "viewport" {
            let mounted = session.viewport_frame().view;
            for key in ["start", "rows", "count", "page"] {
                assert_eq!(mounted[key], view[key]);
            }
            assert!(mounted.get("tree").is_none());
        }
        Ok(view)
    };
    let v = act("viewport", 8123, "37", false, false)?;
    assert_eq!(v["count"], 10_000);
    assert_eq!(v["start"], 8123);
    assert_eq!(v["rows"].as_array().unwrap().len(), 37);
    assert_eq!(v["rows"][0]["name"], "08123.txt");
    let id = v["rows"][0]["id"].as_u64().unwrap() as usize;
    act("select", id, "", false, false)?;
    act("boxSelect", 8122, "8124", true, false)?;
    let v = act("viewport", 9000, "12", false, false)?;
    assert_eq!(v["selected"], 2);
    let v = act("boxSelect", 8122, "9001", true, false)?;
    assert_eq!(v["selected"], 879);
    assert_eq!(v["rows"][1]["selected"], true);
    assert_eq!(v["rows"][2]["selected"], false);
    let v = act("boxCancel", 0, "", false, false)?;
    assert_eq!(v["selected"], 1);
    assert_eq!(v["focus"], 8123);
    let v = act("boxCommit", 9000, "9011,4,1,2,1", false, true)?;
    assert_eq!(v["selected"], 7);
    for i in 0..12 {
        assert_eq!(v["rows"][i]["selected"], i % 4 < 2);
    }
    let v = act("focusNext", 13, "", false, true)?;
    assert_eq!(v["focus"], 9013);
    assert_eq!(v["selected"], 14);
    let v = act("focusPrev", 1, "", false, true)?;
    assert_eq!(v["selected"], 13);
    let v = act("focusLast", 0, "", false, false)?;
    assert_eq!(v["focus"], 9999);
    assert_eq!(v["name"], "09999.txt");
    let v = act("viewport", 9998, "50000", false, false)?;
    assert_eq!(v["rows"].as_array().unwrap().len(), 2);
    let v = act("viewport", 0, "50000", false, false)?;
    assert_eq!(v["rows"].as_array().unwrap().len(), 1024);
    Ok(())
}
