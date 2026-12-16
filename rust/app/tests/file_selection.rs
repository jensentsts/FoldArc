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
