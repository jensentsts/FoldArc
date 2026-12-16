use foldarc::session::{Command, Session};
use foldarc_core::{
    catalog::{Cancel, Result},
    pack::{Draft, Save},
};

#[test]
fn smart_preview_and_nested_output_use_archive_layout() -> Result<()> {
    let temp = tempfile::tempdir()?;
    let base = temp.path();
    let cancel = Cancel::default();
    let inner = base.join("inner.zip");
    let outer = base.join("outer.zip");
    let mut draft = Draft::default();
    draft.create("目录", true)?;
    draft.create("目录/a.txt", false)?;
    draft.save(&inner, Save::default(), &cancel)?;
    let mut archive = Draft::default();
    archive.add("", &[inner], &cancel)?;
    archive.save(&outer, Save::default(), &cancel)?;
    let mut session = Session::default();
    session.apply(
        Command {
            value: format!("{}!/inner.zip!/目录", outer.display()),
            ..Command::new("address")
        },
        &cancel,
    )?;
    session.apply(Command::new("up"), &cancel)?;
    session.apply(Command::new("none"), &cancel)?;
    let mut view = session.frame(&[]).view;
    session.preview_summary(&mut view);
    assert_eq!(view["previewSection"], "智能解压");
    assert_eq!(view["previewLines"][0], "目录");
    assert_eq!(view["previewFooter"], "保留单层目录");
    session.apply(Command::new("smart"), &cancel)?;
    assert!(base.join("目录/a.txt").is_file());
    session.apply(Command::new("smart"), &cancel)?;
    assert!(base.join("目录 (2)/a.txt").is_file());
    Ok(())
}

#[test]
fn disk_smart_checks_the_captured_source_and_reveals_only_the_directory() -> Result<()> {
    let temp = tempfile::tempdir()?;
    let base = temp.path();
    let cancel = Cancel::default();
    let path = base.join("run.zip");
    let mut draft = Draft::default();
    draft.create("run.exe", false)?;
    draft.save(&path, Save::default(), &cancel)?;
    let mut session = Session::default();
    session.apply(Command::open(vec![base.to_owned()]), &cancel)?;
    session.apply(Command::new("all"), &cancel)?;
    let action = |source| Command {
        smart_source: Some(source),
        reveal_output: true,
        ..Command::new("smart")
    };
    assert!(
        session
            .apply(action(base.join("wrong.zip")), &cancel)
            .is_err()
    );
    assert!(session.frame(&[]).external.is_none());
    assert!(!base.join("run.exe").exists());
    session.apply(action(path), &cancel)?;
    assert!(base.join("run.exe").is_file());
    assert_eq!(session.frame(&[]).external.as_deref(), Some(base));
    session.apply(Command::new("smart"), &cancel)?;
    assert!(base.join("run (2).exe").is_file());
    assert!(session.frame(&[]).external.is_none());
    Ok(())
}

#[test]
fn disk_smart_ignores_a_previous_member_selection_and_failed_open() -> Result<()> {
    let temp = tempfile::tempdir()?;
    let base = temp.path();
    let cancel = Cancel::default();
    let path = base.join("set.zip");
    let mut draft = Draft::default();
    draft.create("one", false)?;
    draft.create("two", false)?;
    draft.save(&path, Save::default(), &cancel)?;
    let mut session = Session::default();
    session.apply(Command::open(vec![path.clone()]), &cancel)?;
    session.apply(Command::new("select"), &cancel)?;
    session.apply(Command::open(vec![base.to_owned()]), &cancel)?;
    session.apply(Command::new("all"), &cancel)?;
    session.apply(
        Command {
            smart_source: Some(path),
            reveal_output: true,
            ..Command::new("smart")
        },
        &cancel,
    )?;
    assert!(base.join("set/one").is_file() && base.join("set/two").is_file());
    assert_eq!(session.frame(&[]).external, Some(base.join("set")));
    let bad_dir = base.join("bad");
    std::fs::create_dir(&bad_dir)?;
    let bad = bad_dir.join("corrupt.zip");
    std::fs::write(&bad, b"invalid")?;
    session.apply(Command::open(vec![bad_dir.clone()]), &cancel)?;
    session.apply(Command::new("all"), &cancel)?;
    assert!(
        session
            .apply(
                Command {
                    smart_source: Some(bad),
                    reveal_output: true,
                    ..Command::new("smart")
                },
                &cancel
            )
            .is_err()
    );
    assert_eq!(std::fs::read_dir(&bad_dir)?.count(), 1);
    assert!(!base.join("set (2)").exists());
    assert!(session.frame(&[]).external.is_none());
    Ok(())
}
