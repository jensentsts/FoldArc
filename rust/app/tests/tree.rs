use foldarc::session::{Command, Session};
use foldarc_core::catalog::{Cancel, Result};
use foldarc_core::pack::{Draft, Save};

#[test]
fn tree_pages_and_nested_folds_in_real_zip() -> Result<()> {
    let tmp = tempfile::tempdir()?;
    let path = tmp.path().join("folders.zip");
    let cancel = Cancel::default();
    let mut draft = Draft::default();
    for i in (0..250).rev() {
        draft.create(&format!("dir{i}/sub"), true)?;
    }
    draft.save(&path, Save::default(), &cancel)?;
    let mut s = Session::default();
    s.apply(Command::open(vec![path]), &cancel)?;
    let tree = |s: &Session| {
        s.frame(&[]).view["tree"]
            .as_array()
            .unwrap()
            .iter()
            .filter(|r| r["child"] == true)
            .cloned()
            .collect::<Vec<_>>()
    };
    assert_eq!(tree(&s).len(), 120);
    assert_eq!(tree(&s)[9]["name"], "dir9");
    assert_eq!(s.frame(&[]).view["MoreDirs"], true);
    s.apply(Command::new("moreDirs"), &cancel)?;
    assert_eq!(tree(&s).len(), 240);
    s.apply(Command::new("moreDirs"), &cancel)?;
    assert_eq!(tree(&s).len(), 250);
    assert_eq!(s.frame(&[]).view["MoreDirs"], false);
    let rows = tree(&s);
    let command = |op: &str, i: usize| Command {
        id: rows[i]["id"].as_u64().unwrap() as usize,
        ..Command::new(op)
    };
    s.apply(command("branch", 0), &cancel)?;
    s.apply(command("branch", 1), &cancel)?;
    s.apply(command("enter", 249), &cancel)?;
    let rows = tree(&s);
    assert_eq!(rows.len(), 253);
    assert_eq!(rows[251]["active"], true);
    assert_eq!(rows[252]["name"], "sub");
    s.apply(command("branch", 0), &cancel)?;
    let rows = tree(&s);
    assert_eq!(rows[0]["open"], false);
    assert_eq!(rows[1]["open"], true);
    assert_eq!(rows[250]["active"], true);
    s.apply(Command::new("foldArchive"), &cancel)?;
    let rows = tree(&s);
    assert_eq!(rows.len(), 120);
    assert!(rows.iter().all(|r| r["open"] == false));
    assert_eq!(s.frame(&[]).view["MoreDirs"], true);
    Ok(())
}
