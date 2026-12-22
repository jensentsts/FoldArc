use foldarc_core::{
    Sort,
    catalog::{Cancel, Catalog, ROOT, Result},
    pack::{Draft, Level, Save},
};
use std::{fs, io::Write, path::Path, sync::Arc};
use tempfile::tempdir;

fn make_tree(base: &Path) -> Result<Draft> {
    let input = base.join("项目");
    fs::create_dir_all(input.join("空目录"))?;
    fs::write(input.join("页10.txt"), "你好，叠卷")?;
    fs::write(input.join("页2.txt"), vec![12u8; 182_123])?;
    fs::write(input.join(".empty"), [])?;
    let mut draft = Draft::default();
    draft.add("", &[input], &Cancel::default())?;
    Ok(draft)
}

#[test]
fn archives_roundtrip() -> Result<()> {
    let dir = tempdir()?;
    let base = dir.path();
    let draft = make_tree(base)?;
    let cancel = Cancel::default();
    for ext in ["zip", "7z", "tar", "tar.gz"] {
        let path = base.join(format!("新建.{ext}"));
        draft.save(&path, Save::default(), &cancel)?;
        let c = Catalog::open(&path, "", &cancel)?;
        assert_eq!(c.len(), 5, "{ext}");
        assert_eq!(c.total, 182_123 + "你好，叠卷".len() as u64);
        let folder = c.directory("项目").unwrap();
        assert_eq!(c.size(folder), c.total);
        let ids = c.order(folder, Sort::Name, false, "")?;
        assert_eq!(
            ids.iter().map(|&id| c.name(id)).collect::<Vec<_>>(),
            ["空目录", ".empty", "页2.txt", "页10.txt"]
        );
        assert_eq!(c.order(ROOT, Sort::Name, false, "项目/页")?, ids[2..]);
        assert_eq!(
            c.preview(ids[3], 128, "", &cancel)?,
            "你好，叠卷".as_bytes()
        );
        assert_eq!(c.preview(ids[2], 19, "", &cancel)?, vec![12; 19]);
        c.verify("", &cancel)?;
        let out = base.join(format!("out.{ext}"));
        c.extract(&out, &[], "", &cancel)?;
        assert!(out.join("项目/空目录").is_dir());
        assert_eq!(fs::read(out.join("项目/页2.txt"))?, vec![12u8; 182_123]);
        assert_eq!(fs::read_to_string(out.join("项目/页10.txt"))?, "你好，叠卷");
        assert!(c.extract(&out, &[], "", &cancel).is_err());
        let partial = base.join(format!("partial.{ext}"));
        c.extract(&partial, &ids[3..], "", &cancel)?;
        assert!(!partial.join("项目/页2.txt").exists());
        assert_eq!(
            fs::read_to_string(partial.join("项目/页10.txt"))?,
            "你好，叠卷"
        );
    }
    Ok(())
}

#[test]
fn edit_requires_confirmation_and_preserves_original_on_failure() -> Result<()> {
    let dir = tempdir()?;
    let cancel = Cancel::default();
    let path = dir.path().join("edit.zip");
    let draft = make_tree(dir.path())?;
    draft.save(&path, Save::default(), &cancel)?;
    let bytes = fs::read(&path)?;
    let mut edit = Draft::edit(Arc::new(Catalog::open(&path, "", &cancel)?))?;
    assert!(edit.rename("项目/页10.txt", "页2.txt").is_err());
    edit.rename("项目", "2026")?;
    edit.remove(&["2026/页2.txt".into()]);
    edit.create("2026/新的.txt", false)?;
    assert!(edit.save(&path, Save::default(), &cancel).is_err());
    assert_eq!(fs::read(&path)?, bytes);
    let confirm = || Save {
        replace_original: true,
        ..Save::default()
    };
    let cancelled = Cancel::default();
    cancelled.stop();
    assert!(edit.save(&path, confirm(), &cancelled).is_err());
    assert_eq!(fs::read(&path)?, bytes);
    edit.save(&path, confirm(), &cancel)?;
    let c = Catalog::open(&path, "", &cancel)?;
    c.verify("", &cancel)?;
    assert!(c.directory("2026").is_some());
    assert_eq!(c.order(ROOT, Sort::Name, false, "新的")?.len(), 1);
    assert_eq!(c.total as usize, "你好，叠卷".len());
    let mut next = Draft::edit(Arc::new(c))?;
    next.create("foo.txt", false)?;
    fs::write(&path, "other process")?;
    assert!(next.save(&path, confirm(), &cancel).is_err());
    assert_eq!(fs::read_to_string(path)?, "other process");
    Ok(())
}

#[test]
fn no_partial_output_for_missing_or_changed_sources() -> Result<()> {
    let dir = tempdir()?;
    let cancel = Cancel::default();
    let mut draft = make_tree(dir.path())?;
    let path = dir.path().join("out.zip");
    assert!(draft.add("", &[dir.path().join("项目")], &cancel).is_err());
    fs::write(dir.path().join("项目/页10.txt"), "changed")?;
    assert!(draft.save(&path, Save::default(), &cancel).is_err());
    assert!(!path.exists());
    assert_eq!(fs::read_dir(dir.path())?.count(), 1);
    Ok(())
}

fn raw_zip(path: &Path) -> Result<Vec<u8>> {
    let opts =
        zip::write::SimpleFileOptions::default().compression_method(zip::CompressionMethod::Stored);
    let mut archive = zip::ZipWriter::new(fs::File::create(path)?);
    for (name, content) in [("x/a.txt", "one!"), ("x/b.txt", "two!")] {
        archive.start_file(name, opts)?;
        archive.write_all(content.as_bytes())?;
    }
    archive.finish()?;
    Ok(fs::read(path)?)
}

#[test]
fn duplicate_names_have_distinct_stable_ids() -> Result<()> {
    let dir = tempdir()?;
    let path = dir.path().join("dup.zip");
    let mut data = raw_zip(&path)?;
    // Patch both local and central headers. Writers correctly disallow duplicates.
    for k in 0..data.len() - 7 {
        if &data[k..k + 7] == b"x/b.txt" {
            data[k + 2] = b'a';
        }
    }
    fs::write(&path, data)?;
    let cancel = Cancel::default();
    let c = Catalog::open(&path, "", &cancel)?;
    let folder = c.directory("x").unwrap();
    let ids = c.order(folder, Sort::Size, false, "")?;
    assert_eq!(ids.len(), 2);
    assert_eq!(ids, c.order(folder, Sort::Size, true, "")?);
    assert_eq!(c.preview(ids[0], 4, "", &cancel)?, b"one!");
    assert_eq!(c.preview(ids[1], 4, "", &cancel)?, b"two!");
    let dest = dir.path().join("out");
    assert!(c.extract(&dest, &[], "", &cancel).is_err());
    assert!(!dest.exists());
    c.extract(&dest, &ids[1..], "", &cancel)?;
    assert_eq!(fs::read(dest.join("x/a.txt"))?, b"two!");
    assert!(Draft::edit(Arc::new(c)).is_err());
    Ok(())
}

#[test]
fn refuse_unsafe_paths_corruption_and_partial_results() -> Result<()> {
    use foldarc_core::archive::member_path;
    for path in [
        "../bad",
        "..\\bad",
        "x/../bad",
        "/abs",
        "C:/drive",
        "//share",
        "a:N",
        "nul",
        "x/NUL.txt",
        "file.",
        "file ",
        "x/\0",
    ] {
        assert!(member_path(path, false).is_err(), "accepted {path:?}");
    }
    let dir = tempdir()?;
    let path = dir.path().join("bad.zip");
    let mut data = raw_zip(&path)?;
    let pos = data.windows(4).position(|s| s == b"two!").unwrap();
    data[pos] ^= 4;
    fs::write(&path, data)?;
    let cancel = Cancel::default();
    let c = Catalog::open(&path, "", &cancel)?;
    let dest = dir.path().join("partial");
    assert!(c.verify("", &cancel).is_err());
    assert!(c.extract(&dest, &[], "", &cancel).is_err());
    assert!(!dest.exists());
    assert_eq!(fs::read_dir(dir.path())?.count(), 1);
    Ok(())
}

#[test]
fn password_roundtrip() -> Result<()> {
    let dir = tempdir()?;
    let cancel = Cancel::default();
    let mut draft = Draft::default();
    let file = dir.path().join("message.txt");
    fs::write(&file, "secret")?;
    draft.add("", &[file], &cancel)?;
    for ext in ["zip", "7z", "cbz"] {
        let path = dir.path().join(format!("encrypted.{ext}"));
        let password = "abc测试321";
        draft.save(
            &path,
            Save {
                password,
                level: Level::Fast,
                ..Save::default()
            },
            &cancel,
        )?;
        let c = Catalog::open(&path, password, &cancel)?;
        assert!(c.verify("wrong", &cancel).is_err());
        c.verify(password, &cancel)?;
        assert_eq!(c.preview(0, 10, password, &cancel)?, b"secret");
    }
    Ok(())
}

#[cfg(windows)]
#[test]
fn an_open_reader_delays_replacement_but_cannot_bypass_validation() -> Result<()> {
    use std::os::windows::fs::OpenOptionsExt;
    let dir = tempdir()?;
    let path = dir.path().join("busy.zip");
    let cancel = Cancel::default();
    make_tree(dir.path())?.save(&path, Save::default(), &cancel)?;
    let mut edit = Draft::edit(Arc::new(Catalog::open(&path, "", &cancel)?))?;
    edit.create("new.txt", false)?;
    let lock = || fs::OpenOptions::new().read(true).share_mode(3).open(&path);
    let opts = || Save {
        replace_original: true,
        ..Save::default()
    };
    let handle = lock()?;
    let original = fs::read(&path)?;
    assert!(edit.save(&path, opts(), &cancel).is_err());
    assert_eq!(fs::read(&path)?, original);
    let unlock = std::thread::spawn(move || {
        std::thread::sleep(std::time::Duration::from_millis(34));
        drop(handle);
    });
    edit.save(&path, opts(), &cancel)?;
    unlock.join().unwrap();
    let c = Catalog::open(&path, "", &cancel)?;
    assert_eq!(c.order(ROOT, Sort::Name, false, "new.txt")?.len(), 1);
    Ok(())
}

#[test]
fn encrypted_edits_require_explicit_save_as() -> Result<()> {
    let dir = tempdir()?;
    let cancel = Cancel::default();
    let draft = make_tree(dir.path())?;
    let archive = dir.path().join("original.cbz");
    let copy = dir.path().join("copy.zip");
    draft.save(
        &archive,
        Save {
            password: "old",
            ..Save::default()
        },
        &cancel,
    )?;
    let bytes = fs::read(&archive)?;
    let edit = Draft::edit(Arc::new(Catalog::open(&archive, "old", &cancel)?))?;
    assert!(
        edit.save(
            &archive,
            Save {
                input_password: "old",
                password: "next",
                replace_original: true,
                ..Save::default()
            },
            &cancel
        )
        .is_err()
    );
    assert_eq!(fs::read(&archive)?, bytes);
    assert!(
        edit.save(
            &copy,
            Save {
                input_password: "old",
                ..Save::default()
            },
            &cancel
        )
        .is_err()
    );
    assert!(!copy.exists());
    edit.save(
        &copy,
        Save {
            input_password: "old",
            allow_plaintext: true,
            ..Save::default()
        },
        &cancel,
    )?;
    Catalog::open(&copy, "", &cancel)?.verify("", &cancel)?;
    for ext in ["iso", "rar", "tar"] {
        let target = dir.path().join(format!("secret.{ext}"));
        assert!(
            draft
                .save(
                    &target,
                    Save {
                        password: "data",
                        ..Save::default()
                    },
                    &cancel
                )
                .is_err()
        );
        assert!(!target.exists());
    }
    Ok(())
}

#[test]
fn ordinary_zip_update_preserves_payloads_but_repack_and_password_do_not() -> Result<()> {
    use std::io::Read;
    use zip::{CompressionMethod, ZipArchive, ZipWriter, write::SimpleFileOptions};
    let tmp = tempdir()?;
    let cancel = Cancel::default();
    let path = tmp.path().join("source.zip");
    let payload = b"FoldArc should not recompress this.\n".repeat(8000);
    let mut writer = ZipWriter::new(fs::File::create(&path)?);
    for (name, method) in [
        ("plain.txt", CompressionMethod::Stored),
        ("old.txt", CompressionMethod::Deflated),
    ] {
        writer.start_file(
            name,
            SimpleFileOptions::default().compression_method(method),
        )?;
        writer.write_all(&payload)?;
    }
    writer.finish()?;
    let raw = |archive: &Path, name: &str| -> Result<Vec<u8>> {
        let mut z = ZipArchive::new(fs::File::open(archive)?)?;
        let i = z.index_for_name(name).ok_or("missing member")?;
        let mut data = Vec::new();
        z.by_index_raw(i)?.read_to_end(&mut data)?;
        Ok(data)
    };
    let plain = raw(&path, "plain.txt")?;
    let deflated = raw(&path, "old.txt")?;
    let mut edit = Draft::edit(Arc::new(Catalog::open(&path, "", &cancel)?))?;
    edit.rename("old.txt", "改名.txt")?;
    edit.create("added.txt", false)?;
    let changed = tmp.path().join("changed.zip");
    edit.save(
        &changed,
        Save {
            reuse_zip: true,
            ..Default::default()
        },
        &cancel,
    )?;
    Catalog::open(&changed, "", &cancel)?.verify("", &cancel)?;
    assert_eq!(raw(&changed, "plain.txt")?, plain);
    assert_eq!(raw(&changed, "改名.txt")?, deflated);
    let repack = tmp.path().join("repack.zip");
    edit.save(
        &repack,
        Save {
            level: Level::Store,
            ..Default::default()
        },
        &cancel,
    )?;
    assert_eq!(raw(&repack, "改名.txt")?, payload);
    let secret = tmp.path().join("secret.zip");
    edit.save(
        &secret,
        Save {
            reuse_zip: true,
            password: "test",
            ..Default::default()
        },
        &cancel,
    )?;
    let locked = Catalog::open(&secret, "test", &cancel)?;
    assert!(locked.verify("wrong", &cancel).is_err());
    locked.verify("test", &cancel)?;
    Ok(())
}

#[test]
fn encrypted_archives_roundtrip_across_levels() -> Result<()> {
    let dir = tempdir()?;
    let base = dir.path();
    let mut draft = make_tree(base)?;
    let cancel = Cancel::default();
    let large = base.join("large.txt");
    fs::write(&large, vec![65; 1_300_001])?;
    draft.add("", std::slice::from_ref(&large), &cancel)?;
    let password = "测试-172";
    for (ext, level) in [
        ("zip", Level::Normal),
        ("7z", Level::Fast),
        ("7z", Level::Max),
    ] {
        let path = base.join(format!("encrypted-{level:?}.{ext}"));
        draft.save(
            &path,
            Save {
                level,
                password,
                ..Save::default()
            },
            &cancel,
        )?;
        let archive = Catalog::open(&path, password, &cancel)?;
        assert!(archive.verify("incorrect", &cancel).is_err());
        let out = path.with_extension(format!("{ext}-extracted"));
        archive.extract(&out, &[], password, &cancel)?;
        for name in ["项目/.empty", "项目/页2.txt", "项目/页10.txt", "large.txt"] {
            assert_eq!(fs::read(out.join(name))?, fs::read(base.join(name))?);
        }
    }
    Ok(())
}

#[test]
fn seven_zip_empty_files_do_not_consume_blocks() -> Result<()> {
    use sevenz_rust2::{ArchiveReader, Password};
    let dir = tempdir()?;
    let cancel = Cancel::default();
    let mut draft = Draft::default();
    let paths = ["before", "empty", "after"].map(|name| dir.path().join(name));
    fs::write(&paths[0], b"first")?;
    fs::write(&paths[1], [])?;
    fs::write(&paths[2], b"last")?;
    draft.add("", &paths, &cancel)?;
    for level in [Level::Store, Level::Normal] {
        let path = dir.path().join(format!("{level:?}.7z"));
        draft.save(
            &path,
            Save {
                level,
                ..Save::default()
            },
            &cancel,
        )?;
        let raw = ArchiveReader::new(fs::File::open(&path)?, Password::empty())?;
        let files = &raw.archive().files;
        assert_eq!(files.len(), 3);
        assert!(files[0].has_stream && files[2].has_stream);
        assert!(!files[1].is_directory && !files[1].has_stream);
        let catalog = Catalog::open(&path, "", &cancel)?;
        let out = path.with_extension("extracted");
        catalog.extract(&out, &[], "", &cancel)?;
        for source in &paths {
            assert_eq!(
                fs::read(out.join(source.file_name().unwrap()))?,
                fs::read(source)?
            );
        }
    }
    Ok(())
}
