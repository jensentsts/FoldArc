use foldarc_core::{
    catalog::{Cancel, Result},
    pack::{Draft, Save},
};
use std::path::PathBuf;

pub fn pack_beside(paths: &[PathBuf], verb: &str, cancel: &Cancel) -> Result<Vec<PathBuf>> {
    let parent = paths
        .first()
        .and_then(|p| p.parent())
        .ok_or("请选择文件或文件夹")?;
    if verb == "separate" {
        if paths.iter().any(|p| p.parent() != Some(parent)) {
            return Err("请选择同一目录中的文件".into());
        }
        // A missing later input (e.g. a.zip after a.txt) must never be
        // silently replaced by the result of an earlier job in this batch.
        for file in paths {
            cancel.check()?;
            file.symlink_metadata()
                .map_err(|e| format!("{}\n{e}", file.display()))?;
        }
        let mut outputs = Vec::new();
        for file in paths {
            outputs.extend(pack_beside(std::slice::from_ref(file), "zip", cancel)?);
        }
        return Ok(outputs);
    }
    if !matches!(verb, "zip" | "7z") {
        return Err("不支持此格式".into());
    }
    cancel.check()?;
    let mut draft = Draft::default();
    draft.add("", paths, cancel)?;
    let stem = match paths {
        [p] if p.is_dir() => p.file_name(),
        [p] => p.file_stem(),
        _ => parent.file_name(),
    }
    .and_then(|v| v.to_str())
    .filter(|s| foldarc_core::archive::component(s).is_ok())
    .unwrap_or("FoldArc");
    for i in 1..10000 {
        cancel.check()?;
        let leaf = if i == 1 {
            format!("{stem}.{verb}")
        } else {
            format!("{stem} ({i}).{verb}")
        };
        let target = parent.join(leaf);
        match target.symlink_metadata() {
            Ok(_) => continue,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
            Err(e) => return Err(e.into()),
        }
        // Draft::save publishes with persist_noclobber even if another writer wins the race.
        draft.save(&target, Save::default(), cancel)?;
        return Ok(vec![target]);
    }
    Err("没有可用的输出文件名".into())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::session::{Command, Session};
    #[test]
    fn quick_pack_reveals_new_outputs_without_waiting_for_watcher() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let file = dir.path().join("example.txt");
        std::fs::write(&file, b"ok")?;
        let mut session = Session::default();
        let cancel = Cancel::default();
        session.apply(
            Command {
                paths: vec![file.clone()],
                ..Command::new("locateResult")
            },
            &cancel,
        )?;
        session.apply(Command::new("packNow"), &cancel)?;
        let zip = file.with_extension("zip");
        assert!(zip.is_file());
        assert_eq!(session.selected_paths()?, vec![zip.clone()]);
        assert_eq!(
            session.frame(&[]).view["packedFiles"],
            serde_json::json!([zip])
        );
        Ok(())
    }
}
