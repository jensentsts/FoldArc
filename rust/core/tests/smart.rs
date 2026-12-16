use foldarc_core::catalog::{Cancel, Catalog, Result};
use std::{fs, io::Write, path::Path};

fn make_zip(base: &Path, entries: &[&str]) -> Result<Catalog> {
    let path = base.join("展览.zip");
    let mut zip = zip::ZipWriter::new(fs::File::create(&path)?);
    let options = zip::write::SimpleFileOptions::default();
    for &entry in entries {
        if entry.ends_with('/') {
            zip.add_directory(entry, options)?;
        } else {
            zip.start_file(entry, options)?;
            zip.write_all(entry.as_bytes())?;
        }
    }
    zip.finish()?;
    Catalog::open(&path, "", &Cancel::default())
}

#[test]
fn smart_layout_and_numbering() -> Result<()> {
    for (entries, name, note, inside, second) in [
        (
            vec!["顶层/", "顶层/目录/文件.txt"],
            "顶层",
            "保留单层目录",
            "目录/文件.txt",
            "顶层 (2)",
        ),
        (
            vec!["顶层/目录/文件.txt"],
            "顶层",
            "保留单层目录",
            "目录/文件.txt",
            "顶层 (2)",
        ),
        (
            vec!["单文件.txt"],
            "单文件.txt",
            "直接解出文件",
            "",
            "单文件 (2).txt",
        ),
        (
            vec!["a.txt", "b/b.txt"],
            "展览",
            "归入同名文件夹",
            "b/b.txt",
            "展览 (2)",
        ),
        (vec!["留空.d/"], "留空.d", "保留单层目录", ".", "留空 (2).d"),
    ] {
        let dir = tempfile::tempdir()?;
        let base = dir.path();
        let c = make_zip(base, &entries)?;
        assert_eq!(c.smart_preview(), (name, note));
        let extract = || c.smart_extract(base, &[], "", &Cancel::default());
        let first = extract()?;
        assert_eq!(first, base.join(name));
        assert_eq!(extract()?, base.join(second));
        if inside.is_empty() {
            assert_eq!(fs::read_to_string(first)?, entries[0]);
        } else {
            assert!(first.join(inside).exists());
        }
    }
    Ok(())
}

#[test]
fn smart_selection_uses_deepest_common_parent() -> Result<()> {
    let dir = tempfile::tempdir()?;
    let base = dir.path();
    let c = make_zip(base, &["x/y/a", "x/y/z/b", "x/y/c", "other"])?;
    let extract = |ids: &[usize]| c.smart_extract(base, ids, "", &Cancel::default());
    let find = |name| (0..c.len()).find(|&id| c.name(id) == name).unwrap();
    let (a, b) = (find("a"), find("b"));
    assert_eq!(fs::read_to_string(extract(&[b])?)?, "x/y/z/b");
    let out = extract(&[b, a])?;
    assert_eq!(out, base.join("y"));
    assert!(out.join("a").is_file() && out.join("z/b").is_file());
    assert!(!out.join("c").exists());
    assert!(extract(&[find("y")])?.join("c").is_file());
    assert!(extract(&[a, find("other")])?.join("x/y/a").is_file());
    Ok(())
}

#[test]
fn smart_rejects_unsafe_and_stale_inputs_without_output() -> Result<()> {
    let dir = tempfile::tempdir()?;
    let base = dir.path();
    assert!(make_zip(base, &["ok/../outside"]).is_err());
    let c = make_zip(base, &["a"])?;
    let cancel = Cancel::default();
    assert!(c.smart_extract(base, &[c.len()], "", &cancel).is_err());
    fs::write(&c.location, b"changed")?;
    assert!(c.smart_extract(base, &[], "", &cancel).is_err());
    assert_eq!(fs::read_dir(base)?.count(), 1);
    Ok(())
}
