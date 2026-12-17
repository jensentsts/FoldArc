//! Optional RAR encoder. Only fixed arguments ever reach the child process.
use super::{Item, Sink, copy_checked, member_path, rar};
use crate::catalog::{Cancel, Result};
use std::collections::HashMap;
use std::env;
use std::fs::{self, File};
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::Duration;

fn find_tool() -> Result<PathBuf> {
    #[cfg(windows)]
    let standard = ["ProgramFiles", "ProgramFiles(x86)"]
        .into_iter()
        .filter_map(env::var_os)
        .map(|root| PathBuf::from(root).join("WinRAR/Rar.exe"));
    #[cfg(not(windows))]
    let standard = [
        "/opt/homebrew/bin/rar",
        "/usr/local/bin/rar",
        "/usr/bin/rar",
    ]
    .into_iter()
    .map(PathBuf::from);
    let path = env::var_os("PATH").unwrap_or_default();
    let paths = env::split_paths(&path)
        .filter(|dir| dir.is_absolute())
        .map(|dir| dir.join(if cfg!(windows) { "rar.exe" } else { "rar" }));
    standard
        .chain(paths)
        .find(|p| p.is_absolute() && p.is_file())
        .ok_or_else(|| "未找到 RAR 命令行工具，请选择内置的仅存储模式或安装 RAR".into())
}

pub(super) struct Encoder<'a> {
    tool: PathBuf,
    work: tempfile::TempDir,
    expected: HashMap<String, (bool, u64)>,
    out: Sink<'a>,
}

impl<'a> Encoder<'a> {
    pub(super) fn new(out: Sink<'a>) -> Result<Self> {
        let tool = find_tool()?;
        let mut builder = tempfile::Builder::new();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            builder.permissions(fs::Permissions::from_mode(0o700));
        }
        let work = builder.prefix("FoldArc-rar-").tempdir()?;
        fs::create_dir(work.path().join("input"))?;
        Ok(Self {
            tool,
            work,
            expected: HashMap::new(),
            out,
        })
    }

    pub(super) fn append(
        &mut self,
        item: &Item,
        data: &mut dyn Read,
        cancel: &Cancel,
    ) -> Result<()> {
        cancel.check()?;
        let name = member_path(&item.name, item.dir)?;
        let path = self.work.path().join("input").join(&name);
        if name.is_empty() || self.expected.insert(name, (item.dir, item.size)).is_some() {
            return Err("RAR 输入名称为空或重复".into());
        }
        if item.dir {
            fs::create_dir_all(path)?;
        } else {
            fs::create_dir_all(path.parent().ok_or("缺少输入目录")?)?;
            let mut file = File::create_new(path)?;
            copy_checked(data, &mut file, item.size, cancel)?;
            if let super::Source::Disk(_, stamp) = &item.source
                && let Some(modified) = stamp.modified
            {
                let _ = file.set_modified(modified);
            }
        }
        Ok(())
    }

    pub(super) fn finish(mut self, cancel: &Cancel) -> Result<()> {
        cancel.check()?;
        // Draft paths can contain implicit parents. RAR emits those as entries too.
        let parents: Vec<_> = self
            .expected
            .keys()
            .filter_map(|name| name.rsplit_once('/').map(|(p, _)| p.to_owned()))
            .collect();
        for parent in parents {
            cancel.check()?;
            let mut dir = parent.as_str();
            while !self.expected.contains_key(dir) {
                self.expected.insert(dir.to_owned(), (true, 0));
                let Some((next, _)) = dir.rsplit_once('/') else {
                    break;
                };
                dir = next;
            }
        }
        let mut cmd = Command::new(&self.tool);
        cmd.current_dir(self.work.path())
            .env_remove("RAR")
            .args([
                "a",
                "-cfg-",
                "-idq",
                "-o-",
                "-ma5",
                "-m5",
                "-md32m",
                "-r",
                "-ep1",
                "result.rar",
            ])
            .arg(Path::new("input").join("*"))
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null());
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            cmd.creation_flags(0x08000000);
        }
        run(&mut cmd, cancel)?;
        let result = self.work.path().join("result.rar");
        verify(&result, self.expected, cancel)?;
        let mut src = File::open(result)?;
        let size = src.metadata()?.len();
        copy_checked(&mut src, &mut self.out, size, cancel)?;
        self.out.flush()?;
        Ok(())
    }
}

fn run(cmd: &mut Command, cancel: &Cancel) -> Result<()> {
    let mut child = cmd
        .spawn()
        .map_err(|e| format!("无法启动 RAR 命令行工具：{e}"))?;
    loop {
        match cancel.check().and_then(|()| Ok(child.try_wait()?)) {
            Ok(Some(status)) if status.success() => return Ok(()),
            Ok(Some(status)) => {
                return Err(format!("RAR 压缩失败（{status}），请检查工具版本和可用空间").into());
            }
            Ok(None) => std::thread::sleep(Duration::from_millis(50)),
            Err(e) => {
                let _ = child.kill();
                let _ = child.wait();
                return Err(e);
            }
        }
    }
}

fn verify(path: &Path, mut expected: HashMap<String, (bool, u64)>, cancel: &Cancel) -> Result<()> {
    cancel.check()?;
    if !fs::symlink_metadata(path)?.is_file() {
        return Err("RAR 工具没有生成普通文件".into());
    }
    let archive = rar::open(path, "")?;
    let mut buf = [0; 65536];
    for (ordinal, entry) in archive.members().enumerate() {
        cancel.check()?;
        let m = entry.meta;
        let name = member_path(std::str::from_utf8(&m.name)?, m.is_directory)?;
        if m.is_encrypted
            || m.is_redirection
            || m.is_split_before
            || m.is_split_after
            || expected.remove(&name) != Some((m.is_directory, m.unpacked_size))
        {
            return Err("RAR 输出与所选文件不一致".into());
        }
        if !m.is_directory {
            let mut input = File::open(path.with_file_name("input").join(name))?;
            let mut member = archive.open_member(ordinal, rar::options(""))?;
            let mut decoded = [0; 65536];
            loop {
                cancel.check()?;
                let n = input.read(&mut buf)?;
                if n == 0 {
                    if member.read(&mut decoded[..1])? != 0 {
                        return Err("RAR 输出长度不一致".into());
                    }
                    break;
                }
                member.read_exact(&mut decoded[..n])?;
                if decoded[..n] != buf[..n] {
                    return Err("RAR 输出内容不一致".into());
                }
            }
        }
    }
    if !expected.is_empty() {
        return Err("RAR 输出缺少所选文件".into());
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::pack::{Draft, Level, Save};

    #[test]
    fn verify_exact_set_and_content() -> Result<()> {
        let tmp = tempfile::tempdir()?;
        let input = tmp.path().join("input");
        let folder = input.join("-目录");
        fs::create_dir_all(&folder)?;
        let file = folder.join("@data");
        fs::write(&file, b"abc")?;
        let cancel = Cancel::default();
        let mut draft = Draft::default();
        draft.add("", &[folder], &cancel)?;
        let result = tmp.path().join("result.rar");
        draft.save(&result, Save::default(), &cancel)?;
        let expected = HashMap::from([
            ("-目录".to_owned(), (true, 0)),
            ("-目录/@data".to_owned(), (false, 3)),
        ]);
        verify(&result, expected.clone(), &cancel)?;
        let mut extra = expected.clone();
        extra.insert("missing".to_owned(), (false, 1));
        assert!(verify(&result, extra, &cancel).is_err());
        assert!(verify(&result, HashMap::new(), &cancel).is_err());
        fs::write(file, b"xyz")?;
        assert!(verify(&result, expected, &cancel).is_err());
        let opts = Save {
            level: Level::Max,
            ..Save::default()
        };
        let before = fs::read(&result)?;
        let error = draft.save(&result, opts, &cancel).unwrap_err();
        assert!(error.to_string().contains("目标已存在"));
        assert_eq!(fs::read(result)?, before);
        Ok(())
    }

    #[cfg(windows)]
    #[test]
    fn missing_tool_is_not_store() -> Result<()> {
        // Isolate PATH changes from other tests, without mutating process globals.
        if env::var_os("FOLDARC_TEST_NO_RAR").is_none() {
            let status = Command::new(env::current_exe()?)
                .args([
                    "--exact",
                    "pack::rar_external::tests::missing_tool_is_not_store",
                ])
                .env("FOLDARC_TEST_NO_RAR", "1")
                .env_remove("ProgramFiles")
                .env_remove("ProgramFiles(x86)")
                .env("PATH", ".")
                .status()?;
            assert!(status.success());
            return Ok(());
        }
        let tmp = tempfile::tempdir()?;
        let src = tmp.path().join("src");
        fs::write(&src, b"data")?;
        let mut draft = Draft::default();
        let cancel = Cancel::default();
        draft.add("", &[src], &cancel)?;
        let result = tmp.path().join("out.rar");
        let opts = Save {
            level: Level::Max,
            ..Save::default()
        };
        let error = draft.save(&result, opts, &cancel).unwrap_err();
        assert!(error.to_string().contains("未找到 RAR 命令行工具"));
        assert_eq!(fs::read_dir(tmp.path())?.count(), 1);
        Ok(())
    }

    #[test]
    fn cancel_child() -> Result<()> {
        if env::var_os("FOLDARC_TEST_WAIT_RAR").is_some() {
            std::thread::sleep(Duration::from_secs(5));
            return Ok(());
        }
        let mut cmd = Command::new(env::current_exe()?);
        cmd.args(["--exact", "pack::rar_external::tests::cancel_child"])
            .env("FOLDARC_TEST_WAIT_RAR", "1")
            .stdout(Stdio::null());
        let cancel = Cancel::default();
        let stop = cancel.clone();
        let timer = std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(150));
            stop.stop();
        });
        let error = run(&mut cmd, &cancel).unwrap_err();
        timer.join().unwrap();
        assert!(error.to_string().contains("已取消"));
        Ok(())
    }
}
