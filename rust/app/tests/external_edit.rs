use foldarc::session::{Command, Session};
use foldarc_core::{
    catalog::{Cancel, Result},
    pack::{Draft, Save},
};
use std::{fs, path::PathBuf};

fn archive() -> Result<(tempfile::TempDir, PathBuf, Session)> {
    let tmp = tempfile::tempdir()?;
    let path = tmp.path().join("original.zip");
    let file = tmp.path().join("原件.txt");
    fs::write(&file, b"before")?;
    let c = Cancel::default();
    let mut d = Draft::default();
    d.add("", &[file], &c)?;
    d.save(&path, Save::default(), &c)?;
    let mut s = Session::default();
    s.apply(Command::open(vec![path.clone()]), &c)?;
    s.apply(Command::new("select"), &c)?;
    assert!(s.apply(Command::new("externalEdit"), &c).is_err());
    s.apply(Command::new("lock"), &c)?;
    s.apply(Command::new("externalEdit"), &c)?;
    Ok((tmp, path, s))
}
#[test]
fn editor_snapshot_is_reviewed_twice_and_saved_only_on_request() -> Result<()> {
    let (tmp, path, mut s) = archive()?;
    let before = fs::read(&path)?;
    let c = Cancel::default();
    let file = s.frame(&[]).external.unwrap();
    assert!(!file.metadata()?.permissions().readonly());
    assert!(s.frame(&[]).view["hasCopies"] == true);
    for op in [
        "lock",
        "save",
        "discardLock",
        "externalEdit",
        "applyEdit",
        "close",
    ] {
        assert!(
            s.apply(
                Command {
                    id: 1,
                    confirmed: true,
                    ..Command::new(op)
                },
                &c
            )
            .is_err(),
            "{op}"
        );
    }
    fs::write(&file, b"edited")?;
    #[cfg(windows)]
    {
        let held = fs::File::open(&file)?;
        s.apply(Command::new("reviewEdit"), &c)?;
        assert_eq!(s.frame(&[]).view["editCopy"]["blocked"], true);
        drop(held);
    }
    s.apply(Command::new("reviewEdit"), &c)?;
    assert_eq!(s.frame(&[]).view["editCopy"]["changed"], true);
    fs::write(&file, b"second")?;
    assert!(s.apply(Command::new("applyEdit"), &c).is_err());
    assert!(file.exists());
    s.apply(Command::new("reviewEdit"), &c)?;
    s.apply(Command::new("applyEdit"), &c)?;
    assert!(!file.exists());
    assert_eq!(s.frame(&[]).view["dirty"], true);
    assert_eq!(s.frame(&[]).view["hasCopies"], false);
    assert_eq!(fs::read(&path)?, before);
    let output = tmp.path().join("edited.zip");
    s.apply(
        Command {
            paths: vec![output],
            ..Command::new("save")
        },
        &c,
    )?;
    s.apply(Command::new("select"), &c)?;
    assert_eq!(s.frame(&[]).preview.unwrap().bytes(&c)?, b"second");
    assert_eq!(fs::read(path)?, before);
    Ok(())
}

#[test]
fn editor_lifecycle_and_no_clobber_export() -> Result<()> {
    let (tmp, _, mut s) = archive()?;
    let c = Cancel::default();
    let first = s.frame(&[]).external.unwrap();
    s.apply(Command::new("launchFailed"), &c)?;
    assert!(!first.exists());
    s.apply(Command::new("externalEdit"), &c)?;
    let unchanged = s.frame(&[]).external.unwrap();
    s.apply(Command::new("reviewEdit"), &c)?;
    assert_eq!(s.frame(&[]).view["editCopy"]["changed"], false);
    s.apply(Command::new("cleanEdit"), &c)?;
    assert!(!unchanged.exists());
    s.apply(Command::new("externalEdit"), &c)?;
    let edited = s.frame(&[]).external.unwrap();
    fs::write(&edited, b"export")?;
    s.apply(Command::new("launchFailed"), &c)?;
    s.apply(Command::new("reviewEdit"), &c)?;
    let export = |dir: PathBuf| Command {
        paths: vec![dir],
        ..Command::new("exportEdit")
    };
    assert!(s.apply(export(tmp.path().to_owned()), &c).is_err());
    assert_eq!(fs::read(tmp.path().join("原件.txt"))?, b"before");
    let out = tmp.path().join("output");
    fs::create_dir(&out)?;
    s.apply(export(out.clone()), &c)?;
    assert_eq!(fs::read(out.join("原件.txt"))?, b"export");
    assert!(!edited.exists());
    assert_eq!(s.frame(&[]).view["dirty"], false);
    Ok(())
}
#[test]
fn editor_conflict_preserves_the_copy_across_tabs() -> Result<()> {
    let (_tmp, _, mut s) = archive()?;
    let c = Cancel::default();
    let file = s.frame(&[]).external.unwrap();
    fs::write(&file, b"retained")?;
    s.apply(Command::new("new"), &c)?;
    assert_eq!(s.frame(&[]).view["hasCopies"], true);
    assert!(s.apply(Command::new("reviewEdit"), &c).is_err());
    s.apply(
        Command {
            id: 1,
            ..Command::new("switch")
        },
        &c,
    )?;
    s.apply(
        Command {
            value: "renamed.txt".into(),
            ..Command::new("rename")
        },
        &c,
    )?;
    s.apply(Command::new("reviewEdit"), &c)?;
    assert!(s.apply(Command::new("applyEdit"), &c).is_err());
    s.apply(Command::new("keepEdit"), &c)?;
    assert_eq!(s.frame(&[]).view["hasCopies"], false);
    drop(s);
    assert_eq!(fs::read(&file)?, b"retained");
    fs::remove_file(&file)?;
    fs::remove_dir(file.parent().unwrap())?;
    Ok(())
}

#[test]
fn background_review_tracks_versions_and_rechecks_before_writing() -> Result<()> {
    let (_tmp, archive, mut s) = archive()?;
    let original = fs::read(&archive)?;
    let c = Cancel::default();
    let probe = s.frame(&[]).edit_probe.unwrap();
    let file = probe.path();
    let cancelled = Cancel::default();
    cancelled.stop();
    assert!(probe.scan(None, &cancelled).is_err());
    assert!(probe.scan(None, &c)?.1.is_none());
    fs::write(file, b"save 1")?;
    #[cfg(windows)]
    {
        let held = fs::File::open(file)?;
        assert!(probe.scan(None, &c).is_err());
        drop(held);
    }
    let (stamp, first) = probe.scan(None, &c)?;
    assert!(first.is_some());
    assert!(probe.scan(Some(stamp), &c)?.1.is_none());
    assert!(probe.scan(None, &c)?.1 == first);
    assert_eq!(s.frame(&[]).view["dirty"], false);
    fs::write(file, b"save 2")?;
    let apply = |edit_review: Option<_>| Command {
        edit_review: edit_review.map(Box::new),
        ..Command::new("applyEdit")
    };
    assert!(s.apply(apply(first.clone()), &c).is_err());
    assert_eq!(fs::read(file)?, b"save 2");
    let second = probe.scan(None, &c)?.1;
    assert!(second.is_some() && second != first);
    s.apply(apply(second), &c)?;
    assert!(!file.exists());
    assert!(s.frame(&[]).edit_probe.is_none());
    assert_eq!(s.frame(&[]).view["dirty"], true);
    assert_eq!(fs::read(archive)?, original);
    Ok(())
}
