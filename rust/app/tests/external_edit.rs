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
        "saveAs",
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

fn two_members() -> Result<(tempfile::TempDir, PathBuf, Session, PathBuf, PathBuf)> {
    let tmp = tempfile::tempdir()?;
    let path = tmp.path().join("two.zip");
    let a = tmp.path().join("a.txt");
    let b = tmp.path().join("b.txt");
    fs::write(&a, b"first")?;
    fs::write(&b, b"second")?;
    let cancel = Cancel::default();
    let mut draft = Draft::default();
    draft.add("", &[a, b], &cancel)?;
    draft.save(&path, Save::default(), &cancel)?;
    let mut s = Session::default();
    s.apply(Command::open(vec![path.clone()]), &cancel)?;
    s.apply(Command::new("lock"), &cancel)?;
    let mut open = |id| -> Result<PathBuf> {
        s.apply(
            Command {
                id,
                ..Command::new("select")
            },
            &cancel,
        )?;
        s.apply(Command::new("externalEdit"), &cancel)?;
        Ok(s.frame(&[]).external.unwrap())
    };
    let a = open(0)?;
    let b = open(1)?;
    assert_ne!(a, b);
    Ok((tmp, path, s, a, b))
}

#[test]
fn independent_members_reopen_switch_and_commit_in_either_order() -> Result<()> {
    let (tmp, path, mut s, a, b) = two_members()?;
    let original = fs::read(&path)?;
    let c = Cancel::default();
    assert_eq!(s.frame(&[]).view["editCopies"].as_array().unwrap().len(), 2);
    s.apply(Command::new("externalEdit"), &c)?;
    assert_eq!(s.frame(&[]).external.as_ref(), Some(&b));
    s.apply(Command::new("launchFailed"), &c)?;
    assert!(b.exists());
    fs::write(&a, b"one changed")?;
    fs::write(&b, b"two changed")?;
    let probes = s.frame(&[]).edit_probe.unwrap().into_group();
    assert_eq!(probes[0].path(), b);
    assert_eq!(probes[1].path(), a);
    let review = probes[1].scan(None, &c)?.1.unwrap();
    let apply = || Command {
        edit_review: Some(Box::new(review.clone())),
        ..Command::new("applyEdit")
    };
    s.apply(Command::new("new"), &c)?;
    assert!(s.apply(apply(), &c).is_err());
    s.apply(
        Command {
            id: 1,
            ..Command::new("switch")
        },
        &c,
    )?;
    s.apply(apply(), &c)?;
    assert!(!a.exists());
    assert_eq!(fs::read(&b)?, b"two changed");
    assert!(s.apply(apply(), &c).is_err());
    assert!(s.apply(Command::new("save"), &c).is_err());
    s.apply(Command::new("reviewEdit"), &c)?;
    assert_eq!(s.frame(&[]).view["editCopy"]["conflict"], false);
    s.apply(Command::new("applyEdit"), &c)?;
    assert!(!b.exists());
    assert_eq!(s.frame(&[]).view["hasCopies"], false);
    let output = tmp.path().join("edited.zip");
    s.apply(
        Command {
            paths: vec![output.clone()],
            ..Command::new("save")
        },
        &c,
    )?;
    let mut saved = Session::default();
    saved.apply(Command::open(vec![output]), &c)?;
    for id in 0..2 {
        saved.apply(
            Command {
                id,
                ..Command::new("select")
            },
            &c,
        )?;
        let p = saved.frame(&[]).preview.unwrap();
        assert_eq!(
            p.bytes(&c)?,
            if p.filename() == a.file_name().unwrap().to_str().unwrap() {
                b"one changed"
            } else {
                b"two changed"
            }
        );
    }
    assert_eq!(fs::read(path)?, original);
    Ok(())
}

#[test]
fn missing_or_busy_copy_does_not_claim_another_member() -> Result<()> {
    let (_tmp, path, mut s, a, b) = two_members()?;
    let c = Cancel::default();
    let original = fs::read(&path)?;
    fs::remove_file(&b)?;
    s.apply(Command::new("reviewEdit"), &c)?;
    assert_eq!(s.frame(&[]).view["editCopy"]["blocked"], true);
    for op in ["externalEdit", "cleanEdit", "applyEdit", "save"] {
        assert!(s.apply(Command::new(op), &c).is_err(), "{op}");
    }
    fs::write(&a, b"keep this change")?;
    let probe = s.frame(&[]).edit_probe.unwrap().into_group().remove(1);
    let reviewed = probe.scan(None, &c)?.1.unwrap();
    let apply = || Command {
        edit_review: Some(Box::new(reviewed.clone())),
        ..Command::new("applyEdit")
    };
    #[cfg(windows)]
    {
        let held = fs::File::open(&a)?;
        assert!(s.apply(apply(), &c).is_err());
        drop(held);
    }
    s.apply(apply(), &c)?;
    assert!(!a.exists());
    assert_eq!(s.frame(&[]).edit_probe.unwrap().path(), b);
    s.apply(Command::new("keepEdit"), &c)?;
    assert_eq!(s.frame(&[]).view["hasCopies"], false);
    fs::remove_dir(b.parent().unwrap())?;
    assert_eq!(fs::read(path)?, original);
    Ok(())
}

#[test]
fn encrypted_member_needs_consent_before_creating_a_plaintext_copy() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let source = tmp.path().join("notes.txt");
    let path = tmp.path().join("private.zip");
    fs::write(&source, b"sample")?;
    let c = Cancel::default();
    let mut draft = Draft::default();
    draft.add("", &[source], &c)?;
    draft.save(
        &path,
        Save {
            password: "test-only",
            ..Save::default()
        },
        &c,
    )?;
    let original = fs::read(&path)?;
    let mut s = Session::default();
    s.apply(Command::open(vec![path.clone()]), &c)?;
    s.apply(
        Command {
            password: "test-only".into(),
            ..Command::new("password")
        },
        &c,
    )?;
    s.apply(Command::new("lock"), &c)?;
    s.apply(Command::new("select"), &c)?;
    assert!(s.apply(Command::new("externalEdit"), &c).is_err());
    assert!(!s.frame(&[]).view["hasCopies"].as_bool().unwrap());
    s.apply(
        Command {
            allow_plaintext: true,
            ..Command::new("externalEdit")
        },
        &c,
    )?;
    let copy = s.frame(&[]).external.unwrap();
    assert_eq!(fs::read(&copy)?, b"sample");
    assert_eq!(s.frame(&[]).view["reuseEdit"], true);
    s.apply(Command::new("externalEdit"), &c)?;
    assert_eq!(s.frame(&[]).external.as_ref(), Some(&copy));
    s.apply(Command::new("reviewEdit"), &c)?;
    s.apply(Command::new("cleanEdit"), &c)?;
    assert!(!copy.exists());
    assert_eq!(fs::read(path)?, original);
    Ok(())
}

#[test]
fn launch_failure_only_retires_the_copy_passed_to_the_editor() -> Result<()> {
    let (_tmp, _path, mut s, a, b) = two_members()?;
    let c = Cancel::default();
    let failed = || Command {
        paths: vec![a.clone()],
        ..Command::new("launchFailed")
    };
    s.apply(failed(), &c)?;
    assert!(!a.exists());
    assert!(b.exists());
    assert!(s.apply(failed(), &c).is_err());
    assert!(b.exists());
    s.apply(Command::new("reviewEdit"), &c)?;
    s.apply(Command::new("cleanEdit"), &c)?;
    assert!(!b.exists());
    Ok(())
}

fn batch(s: &Session, op: &str) -> Command {
    Command {
        value: s.frame(&[]).view["editTicket"].as_str().unwrap().to_owned(),
        ..Command::new(op)
    }
}

#[test]
fn batch_apply_revalidates_every_copy_before_retiring_any() -> Result<()> {
    let (tmp, path, mut s, a, b) = two_members()?;
    let before = fs::read(&path)?;
    let c = Cancel::default();
    fs::write(&a, b"first edit")?;
    fs::write(&b, b"second edit")?;
    s.apply(Command::new("reviewEdits"), &c)?;
    let stale = batch(&s, "applyEdits");
    fs::write(&b, b"second revision")?;
    assert!(s.apply(stale.clone(), &c).is_err());
    assert!(a.exists() && b.exists());
    assert_eq!(s.frame(&[]).view["dirty"], false);
    s.apply(Command::new("reviewEdits"), &c)?;
    assert!(s.apply(stale, &c).is_err());
    let apply = batch(&s, "applyEdits");
    #[cfg(windows)]
    {
        let held = fs::File::open(&b)?;
        assert!(s.apply(apply.clone(), &c).is_err());
        drop(held);
    }
    for op in ["save", "saveAs", "discardLock", "lock", "refresh", "close"] {
        assert!(
            s.apply(
                Command {
                    id: 1,
                    confirmed: true,
                    ..Command::new(op)
                },
                &c
            )
            .is_err()
        );
    }
    s.apply(Command::new("new"), &c)?;
    assert!(s.apply(apply.clone(), &c).is_err());
    assert!(
        s.apply(
            Command {
                id: 1,
                confirmed: true,
                ..Command::new("close")
            },
            &c
        )
        .is_err()
    );
    assert_eq!(s.frame(&[]).view["hasCopies"], true);
    s.apply(
        Command {
            id: 1,
            ..Command::new("switch")
        },
        &c,
    )?;
    assert_eq!(fs::read(&a)?, b"first edit");
    assert_eq!(fs::read(&b)?, b"second revision");
    assert_eq!(s.frame(&[]).view["dirty"], false);
    s.apply(apply, &c)?;
    assert!(!a.exists() && !b.exists());
    assert_eq!(s.frame(&[]).view["dirty"], true);
    assert_eq!(s.frame(&[]).view["hasCopies"], false);
    let out = tmp.path().join("batch.zip");
    s.apply(
        Command {
            paths: vec![out.clone()],
            ..Command::new("save")
        },
        &c,
    )?;
    let mut saved = Session::default();
    saved.apply(Command::open(vec![out]), &c)?;
    for id in 0..2 {
        saved.apply(
            Command {
                id,
                ..Command::new("select")
            },
            &c,
        )?;
        let p = saved.frame(&[]).preview.unwrap();
        let expected: &[u8] = if p.filename() == a.file_name().unwrap().to_str().unwrap() {
            b"first edit"
        } else {
            b"second revision"
        };
        assert_eq!(p.bytes(&c)?, expected);
    }
    assert_eq!(fs::read(path)?, before);
    Ok(())
}

#[test]
fn batch_cleanup_never_removes_a_changed_or_unavailable_sibling() -> Result<()> {
    let (_tmp, path, mut s, a, b) = two_members()?;
    let c = Cancel::default();
    let before = fs::read(&path)?;
    s.apply(Command::new("reviewEdits"), &c)?;
    let clean = batch(&s, "cleanEdits");
    let original = fs::read(&b)?;
    fs::remove_file(&b)?;
    assert!(s.apply(clean.clone(), &c).is_err());
    assert!(a.exists());
    s.apply(Command::new("reviewEdits"), &c)?;
    assert_eq!(s.frame(&[]).view["editCopy"]["missing"], true);
    fs::write(&b, b"unexpected change")?;
    assert!(s.apply(clean, &c).is_err());
    s.apply(Command::new("reviewEdits"), &c)?;
    assert!(s.apply(batch(&s, "cleanEdits"), &c).is_err());
    assert!(a.exists() && b.exists());
    fs::write(&b, original)?;
    s.apply(Command::new("reviewEdits"), &c)?;
    s.apply(batch(&s, "cleanEdits"), &c)?;
    assert!(!a.exists() && !b.exists());
    assert_eq!(s.frame(&[]).view["dirty"], false);
    assert_eq!(fs::read(path)?, before);
    Ok(())
}

#[test]
fn batch_conflict_and_shutdown_keep_working_files() -> Result<()> {
    let (_tmp, path, mut s, a, b) = two_members()?;
    let c = Cancel::default();
    let before = fs::read(&path)?;
    fs::write(&a, b"retained A")?;
    fs::write(&b, b"retained B")?;
    s.apply(Command::new("reviewEdits"), &c)?;
    s.apply(
        Command {
            value: "another.txt".into(),
            ..Command::new("rename")
        },
        &c,
    )?;
    assert!(s.apply(batch(&s, "applyEdits"), &c).is_err());
    assert!(a.exists() && b.exists());
    let mut keep = s.clone();
    keep.apply(batch(&keep, "keepEdits"), &c)?;
    assert_eq!(keep.frame(&[]).view["hasCopies"], false);
    assert_eq!(s.frame(&[]).view["hasCopies"], true);
    drop(keep);
    drop(s);
    assert_eq!(fs::read(path)?, before);
    for (p, expected) in [(a, b"retained A"), (b, b"retained B")] {
        assert_eq!(fs::read(&p)?, expected);
        fs::remove_file(&p)?;
        fs::remove_dir(p.parent().unwrap())?;
    }
    Ok(())
}
