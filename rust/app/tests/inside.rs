use foldarc::session::{Command, Session};
use foldarc_core::{
    catalog::{Cancel, Result},
    pack::{Draft, Save},
};
use std::fs;
#[test]
fn nested_path_and_parent_do_not_leak_the_cache() -> Result<()> {
    let root = tempfile::tempdir()?;
    let c = Cancel::default();
    let a = root.path().join("inner.zip");
    let z = root.path().join("outer.zip");
    let mut d = Draft::default();
    d.create("目录", true)?;
    d.create("目录/a.txt", false)?;
    d.save(&a, Save::default(), &c)?;
    let mut outer = Draft::default();
    outer.add("", &[a], &c)?;
    outer.save(&z, Save::default(), &c)?;
    let mut s = Session::default();
    let address = format!("{}!/inner.zip!/目录", z.display());
    s.apply(
        Command {
            value: address.clone(),
            ..Command::new("address")
        },
        &c,
    )?;
    let v = s.frame(&[]).view;
    assert_eq!(v["address"], address);
    assert_eq!(v["Depth"], 1);
    assert_eq!(v["count"], 1);
    s.apply(Command::new("up"), &c)?;
    s.apply(Command::new("up"), &c)?;
    assert_eq!(s.frame(&[]).view["target"], z.to_string_lossy().as_ref());
    s.apply(Command::new("back"), &c)?;
    assert_eq!(s.frame(&[]).view["Depth"], 1);
    Ok(())
}
#[test]
fn drop_to_tree_keeps_the_previous_draft_intact() -> Result<()> {
    let root = tempfile::tempdir()?;
    let c = Cancel::default();
    let mut s = Session::default();
    s.apply(Command::new("new"), &c)?;
    let p = root.path().join("说明.md");
    fs::write(&p, "abc")?;
    s.apply(
        Command {
            paths: vec![p],
            ..Command::new("treeDrop")
        },
        &c,
    )?;
    assert_eq!(s.frame(&[]).view["tab"], 2);
    s.apply(Command::new("back"), &c)?;
    assert_eq!(s.frame(&[]).view["count"], 0);
    Ok(())
}
