//! Only the host creates grants. A package never receives a path or a process handle.
use super::{ITEMS, Provider, Result};
use foldarc::preferences::{self, cache};
use foldarc_core::catalog::Cancel;
use std::{
    fs,
    io::{Read, Write},
    os::windows::{
        fs::{MetadataExt, OpenOptionsExt},
        io::{AsRawHandle, FromRawHandle, OwnedHandle},
    },
    path::{Path, PathBuf},
    time::{Duration, Instant},
};
use windows_sys::Win32::{
    Foundation::{WAIT_OBJECT_0, WAIT_TIMEOUT},
    System::{JobObjects::*, Threading::*},
};

const LIMIT: usize = 32 << 20;
#[derive(Default, Clone, serde::Serialize, serde::Deserialize, PartialEq, Debug)]
pub struct Grant {
    pub path: String,
    pub allowed: bool,
}
// An update or replacement of the configured executable requires a new
// choice. The recorded file id is local, never sent to a preview provider.
#[derive(serde::Serialize, serde::Deserialize)]
struct SavedGrant {
    #[serde(flatten)]
    grant: Grant,
    stamp: Option<[u32; 7]>,
}

fn open_tool(path: &str) -> Result<(fs::File, [u32; 7])> {
    use windows_sys::Win32::Storage::FileSystem::*;
    let file = fs::File::options()
        .read(true)
        .share_mode(FILE_SHARE_READ)
        .custom_flags(FILE_FLAG_OPEN_REPARSE_POINT)
        .open(path)?;
    let mut info = BY_HANDLE_FILE_INFORMATION::default();
    // SAFETY: the handle remains owned by file for the duration of the call.
    if unsafe { GetFileInformationByHandle(file.as_raw_handle(), &mut info) } == 0
        || info.dwFileAttributes & (FILE_ATTRIBUTE_REPARSE_POINT | FILE_ATTRIBUTE_DIRECTORY) != 0
        || info.nFileIndexHigh == 0 && info.nFileIndexLow == 0
    {
        return Err("无法确认预览程序".into());
    }
    Ok((
        file,
        [
            info.dwVolumeSerialNumber,
            info.nFileIndexHigh,
            info.nFileIndexLow,
            info.ftLastWriteTime.dwHighDateTime,
            info.ftLastWriteTime.dwLowDateTime,
            info.nFileSizeHigh,
            info.nFileSizeLow,
        ],
    ))
}
impl Provider {
    pub fn tool(&self) -> Option<&'static str> {
        match self.id {
            "documents" => Some("LibreOffice"),
            "kicad" => Some("KiCad CLI"),
            _ => None,
        }
    }
    pub fn prompt(&self) -> &'static str {
        if self.id == "documents" {
            "指定 LibreOffice 路径"
        } else {
            "指定 KiCad 路径"
        }
    }
    pub fn names(&self) -> &'static [&'static str] {
        match self.id {
            "documents" => &["soffice.com", "soffice.exe"],
            "kicad" => &["kicad-cli.exe"],
            _ => &[],
        }
    }
    pub fn valid(&self, path: &Path) -> bool {
        path.is_absolute()
            && path.to_str().is_some_and(|s| {
                s.chars().count() <= 400 && !s.starts_with(r"\\") && !s.contains(['"', '\0'])
            })
            && path
                .file_name()
                .is_some_and(|n| self.names().iter().any(|x| n.eq_ignore_ascii_case(x)))
            && path.is_file()
    }
    pub fn detect(&self) -> Option<PathBuf> {
        let mut dirs = Vec::new();
        for base in ["ProgramFiles", "ProgramFiles(x86)"]
            .iter()
            .filter_map(std::env::var_os)
            .map(PathBuf::from)
            .filter(|d| d.is_absolute())
        {
            if self.id == "documents" {
                dirs.push(base.join("LibreOffice/program"));
            } else if let Ok(entries) = fs::read_dir(base.join("KiCad")) {
                let mut versions: Vec<_> = entries.flatten().take(100).map(|v| v.path()).collect();
                versions.sort_by_cached_key(|v| {
                    std::cmp::Reverse(
                        v.file_name()
                            .unwrap_or_default()
                            .to_string_lossy()
                            .split('.')
                            .filter_map(|x| x.parse::<u32>().ok())
                            .collect::<Vec<_>>(),
                    )
                });
                dirs.extend(versions.into_iter().map(|v| v.join("bin")));
            }
        }
        dirs.extend(
            std::env::split_paths(&std::env::var_os("PATH").unwrap_or_default())
                .filter(|d| d.is_absolute()),
        );
        dirs.iter()
            .flat_map(|d| self.names().iter().map(move |n| d.join(n)))
            .find(|p| self.valid(p))
    }
    fn file(&self, profile: &Path) -> PathBuf {
        profile.join(format!("{}-converter.json", self.id))
    }
    pub fn grant(&self, profile: &Path) -> Grant {
        if self.tool().is_none() || !profile.is_absolute() {
            return Grant::default();
        }
        let Some(saved) = fs::File::open(self.file(profile))
            .ok()
            .and_then(|f| serde_json::from_reader::<_, SavedGrant>(f.take(4096)).ok())
        else {
            return Grant::default();
        };
        let mut grant = saved.grant;
        if grant.allowed
            && (!self.valid(Path::new(&grant.path))
                || saved.stamp.is_none()
                || open_tool(&grant.path).ok().map(|(_, stamp)| stamp) != saved.stamp)
        {
            grant.allowed = false;
        }
        grant
    }
    pub fn save(&self, profile: &Path, g: &Grant) -> Result<()> {
        if !profile.is_absolute()
            || self.tool().is_none()
            || (g.allowed && !self.valid(Path::new(&g.path)))
        {
            return Err("请选择对应的预览程序".into());
        }
        fs::create_dir_all(profile)?;
        let mut t = tempfile::NamedTempFile::new_in(profile)?;
        let stamp = if g.allowed {
            Some(open_tool(&g.path)?.1)
        } else {
            None
        };
        t.write_all(&serde_json::to_vec(&SavedGrant {
            grant: g.clone(),
            stamp,
        })?)?;
        t.persist(self.file(profile)).map_err(|e| e.error)?;
        Ok(())
    }
}
pub fn provider(ext: &str) -> Option<&'static Provider> {
    ITEMS.iter().find(|p| p.extensions.contains(&ext))
}

pub fn convert(
    profile: &Path,
    ext: &str,
    g: &Grant,
    bytes: &[u8],
    cancel: &Cancel,
) -> Result<Vec<u8>> {
    let p = provider(ext).ok_or("未知预览格式")?;
    cancel.check()?;
    if !g.allowed
        || bytes.len() > LIMIT
        || !p.valid(Path::new(&g.path))
        || p.grant(profile) != *g
        || !p.renders(&preferences::read(profile))
    {
        return Err("内置预览".into());
    }
    let tmp = tempfile::Builder::new()
        .prefix("render-")
        .tempdir_in(cache::directory(Some(cache::Kind::Preview))?)?;
    let dir = tmp.path();
    let src = format!("document.{ext}");
    fs::write(dir.join(&src), bytes)?;
    let root = dir.to_str().ok_or("内置预览")?;
    let args = match ext {
        "kicad_sch" => format!("sch export pdf --output document.pdf {src}"),
        "kicad_pcb" => format!(
            "pcb export pdf --output document.pdf --layers F.Cu,B.Cu,Edge.Cuts --mode-single {src}"
        ),
        _ => format!(
            "-env:UserInstallation={} --headless --norestore --nodefault --convert-to pdf --outdir . {src}",
            profile_url(root)
        ),
    };
    cancel.check()?;
    // Keep the executable open without write/delete sharing through launch.
    // Revoking the grant from another window also stops an in-flight job.
    let (_tool, _) = open_tool(&g.path)?;
    let allowed = || p.grant(profile) == *g && p.renders(&preferences::read(profile));
    if !allowed() {
        return Err("内置预览".into());
    }
    run(
        &g.path,
        root,
        &args,
        cancel,
        Duration::from_secs(15),
        allowed,
    )?;
    if !allowed() || !within_budget(dir) {
        return Err("内置预览".into());
    }
    let dest = dir.join("document.pdf");
    let meta = fs::symlink_metadata(&dest)?;
    if !meta.is_file() || meta.file_attributes() & 0x400 != 0 || meta.len() > LIMIT as u64 {
        return Err("内置预览".into());
    }
    let mut pdf = Vec::new();
    fs::File::open(dest)?
        .take(LIMIT as u64 + 1)
        .read_to_end(&mut pdf)?;
    if pdf.len() > LIMIT || !pdf.starts_with(b"%PDF-") {
        return Err("内置预览".into());
    }
    Ok(pdf)
}
fn profile_url(root: &str) -> String {
    let mut uri = String::from("file:///");
    for b in root.replace('\\', "/").bytes() {
        if b.is_ascii_alphanumeric() || b"/:.-_~".contains(&b) {
            uri.push(b as char)
        } else {
            uri.push_str(&format!("%{b:02X}"))
        }
    }
    uri + "/profile"
}
fn within_budget(root: &Path) -> bool {
    let mut dirs = vec![root.to_owned()];
    let mut remaining = 128u64 << 20;
    let mut count = 0;
    while let Some(dir) = dirs.pop() {
        let Ok(entries) = fs::read_dir(dir) else {
            continue;
        };
        for entry in entries.flatten() {
            count += 1;
            if count > 4096 {
                return false;
            }
            let Ok(m) = entry.metadata() else { continue };
            if m.file_attributes() & 0x400 != 0 {
                return false;
            }
            if m.is_dir() {
                dirs.push(entry.path())
            } else if m.len() > remaining {
                return false;
            } else {
                remaining -= m.len()
            }
        }
    }
    true
}
fn run(
    tool: &str,
    root: &str,
    args: &str,
    cancel: &Cancel,
    timeout: Duration,
    allowed: impl Fn() -> bool,
) -> Result<()> {
    fn wide(s: &str) -> Vec<u16> {
        s.encode_utf16().chain([0]).collect()
    }
    let fail = || std::io::Error::last_os_error();
    let mut line = wide(&format!("\"{tool}\" {args}"));
    let mut env = Vec::new();
    for name in [
        "CommonProgramFiles",
        "ProgramData",
        "ProgramFiles",
        "ProgramFiles(x86)",
        "SystemDrive",
        "SystemRoot",
        "WINDIR",
    ] {
        if let Ok(v) = std::env::var(name) {
            env.extend(wide(&format!("{name}={v}")))
        }
    }
    for name in [
        "APPDATA",
        "LOCALAPPDATA",
        "TEMP",
        "TMP",
        "USERPROFILE",
        "KICAD_CONFIG_HOME",
    ] {
        env.extend(wide(&format!("{name}={root}")));
    }
    env.push(0);
    // Spawn suspended so even a launcher cannot leave an orphaned converter.
    unsafe {
        let job = CreateJobObjectW(std::ptr::null(), std::ptr::null());
        if job.is_null() {
            return Err(fail().into());
        }
        let mut limits = JOBOBJECT_EXTENDED_LIMIT_INFORMATION::default();
        let guard = OwnedHandle::from_raw_handle(job);
        limits.BasicLimitInformation.LimitFlags =
            JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_JOB_MEMORY;
        limits.JobMemoryLimit = 1024 * 1024 * 1024;
        if SetInformationJobObject(
            job,
            JobObjectExtendedLimitInformation,
            (&limits as *const JOBOBJECT_EXTENDED_LIMIT_INFORMATION).cast(),
            size_of_val(&limits) as u32,
        ) == 0
        {
            return Err(fail().into());
        }
        let start = STARTUPINFOW {
            cb: size_of::<STARTUPINFOW>() as u32,
            ..Default::default()
        };
        let mut pi = PROCESS_INFORMATION::default();
        if CreateProcessW(
            wide(tool).as_ptr(),
            line.as_mut_ptr(),
            std::ptr::null(),
            std::ptr::null(),
            0,
            CREATE_SUSPENDED | CREATE_NO_WINDOW | CREATE_UNICODE_ENVIRONMENT,
            env.as_ptr().cast(),
            wide(root).as_ptr(),
            &start,
            &mut pi,
        ) == 0
        {
            return Err(fail().into());
        }
        let _process = OwnedHandle::from_raw_handle(pi.hProcess);
        let _thread = OwnedHandle::from_raw_handle(pi.hThread);
        if AssignProcessToJobObject(job, pi.hProcess) == 0 || ResumeThread(pi.hThread) == u32::MAX {
            let e = fail();
            TerminateProcess(pi.hProcess, 1);
            return Err(e.into());
        }
        let now = Instant::now();
        let result = (|| -> Result<()> {
            let mut checked = now;
            loop {
                cancel.check()?;
                if checked.elapsed() >= Duration::from_millis(250) {
                    if !allowed() {
                        return Err("内置预览".into());
                    }
                    checked = Instant::now();
                }
                if now.elapsed() > timeout || !within_budget(Path::new(root)) {
                    return Err("内置预览".into());
                }
                match WaitForSingleObject(pi.hProcess, 80) {
                    WAIT_OBJECT_0 => break,
                    WAIT_TIMEOUT => continue,
                    _ => return Err(fail().into()),
                }
            }
            let mut code = 1;
            if GetExitCodeProcess(pi.hProcess, &mut code) == 0 || code != 0 {
                return Err("内置预览".into());
            }
            Ok(())
        })();
        drop(guard);
        WaitForSingleObject(pi.hProcess, 500);
        result
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::desktop::worker::{Content, pdf::render_local, test_pdf};
    #[test]
    fn grants_job_and_pdf() -> Result<()> {
        if crate::desktop::worker::pdf::pdf_test_parent()? {
            return Ok(());
        }
        let tmp = tempfile::tempdir()?;
        let profile = tmp.path();
        let office = profile.join("soffice.exe");
        let board = profile.join("kicad-cli.exe");
        let src = profile.join("mock.rs");
        fs::write(
            &src,
            r#"
            fn main() {
                let args: Vec<_> = std::env::args().skip(1).collect();
                if args[0]=="wait" { std::thread::sleep(std::time::Duration::from_secs(20)); return }
                assert!(std::env::var("CARGO_HOME").is_err());
                let input=args.last().unwrap();
                assert_eq!(std::fs::canonicalize(std::env::var_os("TEMP").unwrap()).unwrap(),std::env::current_dir().unwrap().canonicalize().unwrap());
                match input.as_str() {
                    "document.docx"=>{assert!(args[0].starts_with("-env:UserInstallation=file:///"));assert_eq!(args[1],"--headless");},
                    "document.kicad_pcb"=>{assert_eq!(args[0],"pcb");assert!(args.contains(&"--mode-single".to_owned()));},
                    "document.kicad_sch"=>assert_eq!(args[0],"sch"),
                    _=>panic!()
                }
                std::fs::copy(input,"document.pdf").unwrap();
            }
        "#,
        )?;
        assert!(
            std::process::Command::new("rustc")
                .arg(src)
                .arg("-o")
                .arg(&office)
                .status()?
                .success()
        );
        fs::copy(&office, &board)?;
        let cancel = Cancel::default();
        let bytes = test_pdf();
        let root = profile.to_str().unwrap();
        assert!(!ITEMS[0].valid(&board));
        assert!(!ITEMS[1].valid(&office));
        assert!(!ITEMS[0].valid(Path::new("soffice.exe")));
        for (ext, path) in [
            ("docx", &office),
            ("kicad_sch", &board),
            ("kicad_pcb", &board),
        ] {
            let p = provider(ext).unwrap();
            let mut g = Grant {
                path: path.to_string_lossy().into_owned(),
                allowed: false,
            };
            p.save(profile, &g)?;
            assert!(convert(profile, ext, &g, &bytes, &cancel).is_err());
            g.allowed = true;
            p.save(profile, &g)?;
            let mut cfg = preferences::defaults();
            cfg[p.option] = serde_json::json!(false);
            preferences::write(profile, &cfg)?;
            assert!(convert(profile, ext, &g, &bytes, &cancel).is_err());
            cfg[p.option] = serde_json::json!(true);
            cfg[p.removed] = serde_json::json!(true);
            preferences::write(profile, &cfg)?;
            assert!(convert(profile, ext, &g, &bytes, &cancel).is_err());
            preferences::write(profile, &preferences::defaults())?;
            let out = convert(profile, ext, &g, &bytes, &cancel)?;
            assert_eq!(out, bytes);
            assert!(matches!(
                render_local(std::sync::Arc::new(out), 2, &cancel)?,
                Content::Image { pdf: Some(_), .. }
            ));
            assert!(convert(profile, ext, &g, b"bad", &cancel).is_err());
            p.save(profile, &Grant::default())?;
            assert!(convert(profile, ext, &g, &bytes, &cancel).is_err());
        }
        let oversize = profile.join("oversize");
        fs::File::create(&oversize)?.set_len(129 << 20)?;
        assert!(!within_budget(profile));
        fs::remove_file(oversize)?;
        let start = Instant::now();
        assert!(
            run(
                office.to_str().unwrap(),
                root,
                "wait",
                &cancel,
                Duration::from_millis(150),
                || true
            )
            .is_err()
        );
        let stop = cancel.clone();
        let t = std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(150));
            stop.stop();
        });
        assert!(
            run(
                office.to_str().unwrap(),
                root,
                "wait",
                &cancel,
                Duration::from_secs(10),
                || true
            )
            .is_err()
        );
        t.join().unwrap();
        assert!(start.elapsed() < Duration::from_secs(9));
        // A new binary at the same location does not inherit permission.
        let p = provider("kicad_pcb").unwrap();
        let g = Grant {
            path: board.to_str().unwrap().into(),
            allowed: true,
        };
        p.save(profile, &g)?;
        assert!(p.grant(profile).allowed);
        fs::rename(&board, profile.join("old-cli.exe"))?;
        fs::copy(&office, &board)?;
        assert!(!p.grant(profile).allowed);
        let revoked = std::cell::Cell::new(false);
        assert!(
            run(
                office.to_str().unwrap(),
                root,
                "wait",
                &Cancel::default(),
                Duration::from_secs(6),
                || {
                    revoked.set(true);
                    false
                }
            )
            .is_err()
        );
        assert!(revoked.get());
        Ok(())
    }
}
