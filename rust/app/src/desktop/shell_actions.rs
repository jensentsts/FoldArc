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
    if files.is_empty() {
        return Command::new("invalidShell");
    }
    // Resolve relative arguments at launch, before dispatching to the worker.
    let mut paths = Vec::with_capacity(files.len());
    for file in files {
        let path = std::path::Path::new(file);
        if path.file_name().is_none() {
            return Command::new("invalidShell");
        }
        let Ok(path) = std::path::absolute(path) else {
            return Command::new("invalidShell");
        };
        paths.push(path);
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

pub(super) fn pack_beside(paths: &[PathBuf], verb: &str, cancel: &Cancel) -> Result<Vec<PathBuf>> {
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

// Consume switches only at the beginning of argv. Commas in names survive.
pub(super) fn explorer_request(args: &[OsString]) -> Option<Command> {
    let mut select = false;
    let mut seen = false;
    let mut values = args.iter();
    let mut first = values.next()?.to_str()?;
    loop {
        let (opt, rest) = first.split_once(',').unwrap_or((first, ""));
        match opt.to_ascii_lowercase().as_str() {
            "/select" | "--select" => select = true,
            "/e" | "/n" | "/separate" | "/root" => {}
            _ if !seen => return None,
            _ => break,
        }
        seen = true;
        first = if rest.is_empty() {
            values.next().and_then(|s| s.to_str()).unwrap_or("")
        } else {
            rest
        };
    }
    let mut paths = Vec::new();
    for path in std::iter::once(OsString::from(first))
        .chain(values.cloned())
        .filter(|s| !s.is_empty())
    {
        let Ok(absolute) = std::path::absolute(path) else {
            return Some(Command::new("invalidShell"));
        };
        paths.push(absolute);
    }
    if select {
        return Some(Command {
            paths,
            ..Command::new("locateResult")
        });
    }
    if paths.is_empty() {
        return Some(Command::new("manager"));
    }
    Some(Command::open(paths))
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn explorer_arguments_keep_commas_and_spaces() {
        for prefix in ["/select,", "/E,/SELECT,", "/n,/select,", "--select"] {
            let args = if prefix == "--select" {
                vec![prefix.into(), "a,b c".into()]
            } else {
                vec![format!("{prefix}a,b c").into()]
            };
            let cmd = explorer_request(&args).unwrap();
            assert_eq!(cmd.op, "locateResult");
            assert_eq!(cmd.paths, [std::path::absolute("a,b c").unwrap()]);
        }
        assert!(explorer_request(&["file.zip".into()]).is_none());
    }
    #[test]
    fn shell_selection_preserves_order_and_argument_boundaries() -> Result<()> {
        let a = OsString::from("目录 & 文档/一 号.zip");
        let b = OsString::from("目录 & 文档/(二).7z");
        let paths = [std::path::absolute(&a)?, std::path::absolute(&b)?];
        for (verb, op) in [
            ("open", "open"),
            ("create", "new"),
            ("zip", "shellPack"),
            ("7z", "shellPack"),
            ("separate", "shellPack"),
        ] {
            let cmd = request(&[verb.into(), a.clone(), b.clone()]);
            assert_eq!(cmd.op, op);
            assert_eq!(cmd.paths, paths);
            if op == "shellPack" {
                assert_eq!(cmd.value, verb);
            }
        }
        for verb in ["quick", "test", "smart", "mount"] {
            assert_eq!(
                request(&[verb.into(), a.clone(), b.clone()]).op,
                "invalidShell"
            );
        }
        assert_eq!(request(&["zip".into(), "".into()]).op, "invalidShell");
        assert_eq!(request(&["create".into()]).op, "invalidShell");
        Ok(())
    }

    #[test]
    fn separate_never_packs_an_output_as_a_missing_input() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let a = tmp.path().join("a.txt");
        let missing = tmp.path().join("a.zip");
        std::fs::write(&a, b"source")?;
        let error = pack_beside(&[a, missing.clone()], "separate", &Cancel::default()).unwrap_err();
        assert!(error.to_string().contains("a.zip"));
        assert!(!missing.exists());
        Ok(())
    }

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
        let outputs = pack_beside(&paths, "separate", &c)?;
        assert_eq!(outputs.len(), 2);
        let out = outputs[1].clone();
        assert_eq!(out, tmp.path().join("b.zip"));
        assert_eq!(std::fs::read(original)?, b"source");
        assert!(tmp.path().join("a (2).zip").is_file());
        let seven = pack_beside(&paths, "7z", &c)?.remove(0);
        assert!(seven.is_file());
        let mut state = foldarc::session::Session::default();
        for (verb, file) in [("test", seven), ("quick", out.clone()), ("smart", out)] {
            let cmd = request(&[verb.into(), file.into_os_string()]);
            state.apply(cmd, &c)?;
        }
        assert_eq!(std::fs::read(tmp.path().join("b/b.md"))?, b"source");
        assert_eq!(std::fs::read(tmp.path().join("b (2).md"))?, b"source");
        assert_eq!(std::fs::read(tmp.path().join("b.md"))?, b"source");
        c.stop();
        assert!(pack_beside(&[a], "zip", &c).is_err());
        Ok(())
    }
}
