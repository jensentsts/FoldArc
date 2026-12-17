use foldarc::session::Command;
use foldarc_core::{
    catalog::{Cancel, Result},
    pack::{Draft, Save},
};
use std::{ffi::OsString, path::PathBuf};

pub(super) fn request(args: &[OsString]) -> Command {
    let Some((verb, files)) = args.split_first() else {
        return Command::new("invalidShell");
    };
    let paths: Vec<_> = files.iter().map(PathBuf::from).collect();
    if paths.is_empty()
        || paths
            .iter()
            .any(|p| !p.is_absolute() || p.file_name().is_none())
    {
        return Command::new("invalidShell");
    }
    match verb.to_str().unwrap_or_default() {
        "open" => Command::open(paths),
        "create" => Command {
            paths,
            ..Command::new("new")
        },
        op @ ("smart" | "quick" | "test") if paths.len() == 1 => Command {
            shell_source: paths.into_iter().next(),
            ..Command::new(if op == "quick" { "extract" } else { op })
        },
        "mount" if paths.len() == 1 => Command {
            paths,
            ..Command::new("shellMount")
        },
        op @ ("zip" | "7z" | "separate") => Command {
            paths,
            value: op.to_owned(),
            ..Command::new("shellPack")
        },
        _ => Command::new("invalidShell"),
    }
}

pub(super) fn pack_beside(paths: &[PathBuf], verb: &str, cancel: &Cancel) -> Result<PathBuf> {
    let parent = paths
        .first()
        .and_then(|p| p.parent())
        .ok_or("请选择文件或文件夹")?;
    if verb == "separate" {
        if paths.iter().any(|p| p.parent() != Some(parent)) {
            return Err("请选择同一目录中的文件".into());
        }
        let mut last = None;
        for file in paths {
            last = Some(pack_beside(std::slice::from_ref(file), "zip", cancel)?);
        }
        return last.ok_or_else(|| "请选择文件".into());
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
        return Ok(target);
    }
    Err("没有可用的输出文件名".into())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn shell_pack_and_extract() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let a = tmp.path().join("a.txt");
        let b = tmp.path().join("b.md");
        let original = tmp.path().join("a.zip");
        for p in [&a, &b, &original] {
            std::fs::write(p, b"source")?
        }
        let c = Cancel::default();
        let paths = [a.clone(), b];
        let out = pack_beside(&paths, "separate", &c)?;
        assert_eq!(out, tmp.path().join("b.zip"));
        assert_eq!(std::fs::read(original)?, b"source");
        assert!(tmp.path().join("a (2).zip").is_file());
        let seven = pack_beside(&paths, "7z", &c)?;
        assert!(seven.is_file());
        let mut state = foldarc::session::Session::default();
        for (verb, file) in [("test", seven), ("quick", out)] {
            let cmd = request(&[verb.into(), file.into_os_string()]);
            state.apply(cmd, &c)?;
        }
        assert_eq!(std::fs::read(tmp.path().join("b/b.md"))?, b"source");
        c.stop();
        assert!(pack_beside(&[a], "zip", &c).is_err());
        Ok(())
    }
}
