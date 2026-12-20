use super::*;
use std::path::Path;
use std::process::{Command as Process, Stdio};

fn uri(path: &str) -> String {
    use std::fmt::Write;
    let mut out = String::from("file://");
    for b in path.bytes() {
        if b.is_ascii_alphanumeric() || b"/-._~".contains(&b) {
            out.push(b as char);
        } else {
            write!(out, "%{b:02X}").unwrap();
        }
    }
    out
}

fn dispatch(path: &str, reveal: bool, mac: bool, run: impl FnMut(&str, &[&str]) -> bool) -> bool {
    dispatch_files(&[path], reveal, mac, run)
}
fn dispatch_files(
    paths: &[&str],
    reveal: bool,
    mac: bool,
    mut run: impl FnMut(&str, &[&str]) -> bool,
) -> bool {
    let Some(&path) = paths.first() else {
        return false;
    };
    if mac {
        return if reveal {
            let mut args = vec!["-R"];
            args.extend_from_slice(paths);
            run("/usr/bin/open", &args)
        } else {
            run("/usr/bin/open", &[path])
        };
    }
    let target = if reveal {
        let items = format!(
            "['{}']",
            paths.iter().map(|p| uri(p)).collect::<Vec<_>>().join("','")
        );
        if run(
            "gdbus",
            &[
                "call",
                "--session",
                "--timeout",
                "3",
                "--dest",
                "org.freedesktop.FileManager1",
                "--object-path",
                "/org/freedesktop/FileManager1",
                "--method",
                "org.freedesktop.FileManager1.ShowItems",
                &items,
                "",
            ],
        ) {
            return true;
        }
        let Some((dir, _)) = path.rsplit_once('/') else {
            return false;
        };
        if dir.is_empty() { "/" } else { dir }
    } else {
        path
    };
    run("gio", &["open", target]) || run("xdg-open", &[target])
}

pub(super) fn launch(s: &Session, view: &Value, expected: &str, reveal: bool) -> Result<()> {
    let paths = s.selected_paths()?;
    let [path] = paths.as_slice() else {
        return Err("请只选择一个本地项目".into());
    };
    if !path.is_absolute()
        || expected.starts_with("//")
        || path.as_os_str() != Path::new(expected).as_os_str()
        || path.parent() != s.local_dir()
    {
        return Err("选择已变化，请重新选择".into());
    }
    let meta = path.symlink_metadata()?;
    if !meta.is_file() && !meta.is_dir() {
        return Err("仅支持普通文件和目录".into());
    }
    if !reveal {
        if meta.is_file() && view["canOpenFile"] != true {
            return Err("请在文件管理器中打开此类型".into());
        }
        #[cfg(unix)]
        if meta.is_file()
            && std::os::unix::fs::PermissionsExt::mode(&meta.permissions()) & 0o111 != 0
        {
            return Err("请在文件管理器中打开可执行文件".into());
        }
        if meta.is_dir()
            && path
                .extension()
                .is_some_and(|e| e.eq_ignore_ascii_case("app"))
        {
            return Err("请在访达中打开应用程序".into());
        }
    }
    let path = path.to_str().ok_or("路径无效")?;
    if !dispatch(path, reveal, cfg!(target_os = "macos"), run_manager) {
        return Err("无法调用系统应用，请检查桌面环境".into());
    }
    Ok(())
}

pub(super) fn open_window(paths: &[&str], select: bool) -> Result<()> {
    let mut cmd = Process::new(std::env::current_exe()?);
    if select {
        cmd.arg("--select");
    }
    let mut child = cmd
        .args(paths)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .spawn()?;
    std::thread::spawn(move || {
        let _ = child.wait();
    });
    Ok(())
}
pub(super) fn show_outputs(paths: &[&str], unpack: bool, internal: bool) -> Result<()> {
    let Some(path) = paths.first() else {
        return Ok(());
    };
    let select = !unpack || !Path::new(path).is_dir();
    if internal {
        return open_window(paths, select);
    }
    if !dispatch_files(paths, select, cfg!(target_os = "macos"), run_manager) {
        return Err("无法打开输出目录".into());
    }
    Ok(())
}

fn run_manager(program: &str, args: &[&str]) -> bool {
    use std::time::{Duration, Instant};
    let Ok(mut child) = Process::new(program)
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(if cfg!(test) {
            Stdio::inherit()
        } else {
            Stdio::null()
        })
        .spawn()
    else {
        return false;
    };
    // Finder may need to start on first use. LaunchServices returns once
    // it has handled the request, so require a successful exit even then.
    let limit = match program {
        "/usr/bin/open" => Duration::from_secs(15),
        "xdg-open" => Duration::from_millis(250),
        _ => Duration::from_secs(2),
    };
    let start = Instant::now();
    loop {
        match child.try_wait() {
            Ok(Some(status)) => return status.success(),
            Ok(None) if start.elapsed() < limit => {
                std::thread::sleep(Duration::from_millis(10));
            }
            // xdg-open may remain attached until the viewer exits.
            Ok(None) if program == "xdg-open" => {
                std::thread::spawn(move || {
                    let _ = child.wait();
                });
                return true;
            }
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return false;
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[cfg(target_os = "macos")]
    #[test]
    #[ignore = "requires a macOS desktop"]
    fn finder_reveal() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("FoldArc 中 ' #%.txt");
        std::fs::write(&file, b"FoldArc").unwrap();
        let path = file.to_str().unwrap();
        let mut called = false;
        assert!(dispatch(path, true, true, |program, args| {
            assert!(!called);
            called = true;
            assert_eq!(program, "/usr/bin/open");
            assert_eq!(args, ["-R", path]);
            run_manager(program, args)
        }));
        assert!(called);
    }

    #[cfg(target_os = "linux")]
    #[test]
    #[ignore = "requires an isolated desktop bus"]
    fn file_manager_bus() {
        let path = std::env::var("FOLDARC_TEST_SHOW_ITEM").unwrap();
        assert!(dispatch(&path, true, false, |program, args| {
            assert_eq!(program, "gdbus");
            run_manager(program, args)
        }));
    }

    #[cfg(unix)]
    #[test]
    fn nonzero_manager_exit() {
        assert!(!run_manager("/usr/bin/false", &[]));
    }

    #[test]
    fn desktop_arguments() {
        let path = "/a b/中'%#?$(x)";
        assert_eq!(uri(path), "file:///a%20b/%E4%B8%AD%27%25%23%3F%24%28x%29");
        assert!(dispatch(path, true, true, |p, a| p == "/usr/bin/open"
            && a == ["-R", path]));
        assert!(dispatch(path, false, true, |p, a| p == "/usr/bin/open"
            && a == [path]));
        assert!(dispatch(path, false, false, |p, a| p == "gio" && a == ["open", path]));
        let mut calls = vec![];
        assert!(dispatch(path, true, false, |p, a| {
            calls.push(p.to_owned());
            match p {
                "gdbus" => assert!(a.ends_with(&[
                    "org.freedesktop.FileManager1.ShowItems",
                    &format!(
                        "['{}']",
                        paths.iter().map(|p| uri(p)).collect::<Vec<_>>().join("','")
                    ),
                    ""
                ])),
                "gio" => assert_eq!(a, ["open", "/a b"]),
                "xdg-open" => return a == ["/a b"],
                _ => panic!(),
            }
            false
        }));
        assert_eq!(calls, ["gdbus", "gio", "xdg-open"]);
    }
}
