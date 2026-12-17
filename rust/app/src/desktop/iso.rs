use foldarc::session::{Command, Session};
use foldarc_core::catalog::{Cancel, Catalog, Result};
use serde_json::{Value, json};
use std::{
    collections::HashMap,
    os::windows::{fs::MetadataExt, process::CommandExt},
    path::{Path, PathBuf},
    process::{Command as Process, Stdio},
    sync::Arc,
    time::{Duration, Instant},
};

// Closing a tab must neither eject a disk nor release its joined backing file.
#[derive(Default)]
pub(super) struct Discs(HashMap<PathBuf, Arc<Catalog>>);

impl Discs {
    pub(super) fn decorate(&self, state: &Session, view: &mut Value) {
        let image = state.active_iso();
        view["IsISO"] = json!(image.is_some());
        view["Mounted"] = json!(
            image
                .as_ref()
                .is_some_and(|c| self.0.contains_key(&c.location))
        );
        let only = image.is_some_and(|c| c.mount_only());
        view["MountOnly"] = json!(only);
        if only {
            view["FixedLock"] = json!(true);
            for key in ["saved", "emptyArchive"] {
                view[key] = json!(false);
            }
        }
    }

    pub(super) fn run(&mut self, state: &mut Session, cmd: Command, cancel: &Cancel) -> Result<()> {
        cancel.check()?;
        // A shell request opens and verifies the exact image before mounting.
        let mut next = state.clone();
        if cmd.op == "shellMount" {
            let [path] = &cmd.paths[..] else {
                return Err("请选择镜像".into());
            };
            let base = foldarc_core::volumes::base(path).unwrap_or_else(|| path.clone());
            if !base
                .extension()
                .is_some_and(|v| v.eq_ignore_ascii_case("iso"))
                || !regular(path)?
            {
                return Err("无法识别 ISO 镜像".into());
            }
            next.apply(Command::open(cmd.paths), cancel)?;
        }
        let current = next.active_iso().ok_or("请先解压镜像再挂载")?;
        let key = current.location.clone();
        let eject = cmd.op == "eject";
        let image = if eject {
            self.0.get(&key).ok_or("镜像设备已更改")?.clone()
        } else {
            if self.0.contains_key(&key) {
                return Err("已挂载镜像".into());
            }
            current.unchanged()?;
            current
        };
        let path = image.iso_path().ok_or("无法识别 ISO 镜像")?;
        if !regular(path)? {
            return Err("镜像设备已更改".into());
        }
        cancel.check()?;
        // Once Windows has received the request, finish recording its outcome even
        // if Esc is pressed. Killing it mid-attach can leave an untracked mount.
        let drive = operate(path, eject)?;
        next.open_external = None;
        if eject {
            self.0.remove(&key);
            next.status = "已弹出镜像".into();
        } else {
            self.0.insert(key, image);
            next.status = "已挂载镜像".into();
            if let Some(folder) = drive {
                next.status.push_str(&format!("  {}", folder.display()));
                if cmd.reveal_output {
                    next.open_external = Some(folder);
                }
            }
        }
        *state = next;
        Ok(())
    }
}

fn regular(path: &Path) -> Result<bool> {
    let meta = path.symlink_metadata()?;
    Ok(path.is_absolute() && meta.is_file() && meta.file_attributes() & 0x400 == 0)
}

// The image path is data, never PowerShell source. Limit output so a full pipe
// cannot block a child while the worker enforces the deadline.
const SCRIPT: &str = r#"
$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
try {
  $path=$env:FOLDARC_ISO
  $img=Get-DiskImage -ImagePath $path
  if ($env:FOLDARC_EJECT -eq '1') {
    if ($img.Attached) { Dismount-DiskImage -ImagePath $path | Out-Null }
    if ((Get-DiskImage -ImagePath $path).Attached) { throw 'Image still attached' }
  } else {
    if (!$img.Attached) {
      Mount-DiskImage -ImagePath $path -StorageType ISO -Access ReadOnly | Out-Null
    }
    for ($i=0; $i -lt 12; $i++) {
      $img=Get-DiskImage -ImagePath $path
      $letter=$img | Get-Volume -ErrorAction SilentlyContinue | Where-Object DriveLetter | Select-Object -First 1 -ExpandProperty DriveLetter
      if ($letter) { Write-Output $letter; break }
      Start-Sleep -Milliseconds 250
    }
    if (!$img.Attached) { throw 'Image not attached' }
  }
} catch {
  $msg=$_.Exception.Message
  [Console]::Error.WriteLine($msg.Substring(0,[Math]::Min(300,$msg.Length)))
  exit 1
}
"#;

fn operate(path: &Path, eject: bool) -> Result<Option<PathBuf>> {
    let ps = PathBuf::from(std::env::var_os("SystemRoot").ok_or("无法识别镜像设备")?)
        .join(r"System32\WindowsPowerShell\v1.0\powershell.exe");
    let mut child = Process::new(ps)
        .args([
            "-NoLogo",
            "-NoProfile",
            "-NonInteractive",
            "-Command",
            SCRIPT,
        ])
        .creation_flags(0x08000000)
        .env("FOLDARC_ISO", path)
        .env("FOLDARC_EJECT", if eject { "1" } else { "0" })
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()?;
    let start = Instant::now();
    while child.try_wait()?.is_none() {
        if start.elapsed() > Duration::from_secs(60) {
            let _ = child.kill();
            let _ = child.wait();
            return Err(std::io::Error::from(std::io::ErrorKind::TimedOut).into());
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    let out = child.wait_with_output()?;
    if !out.status.success() {
        let error = String::from_utf8_lossy(&out.stderr);
        return Err(format!("无法识别镜像设备 · {}", error.trim()).into());
    }
    let stdout = String::from_utf8_lossy(&out.stdout);
    let letter = stdout.trim();
    Ok(
        (!eject && letter.len() == 1 && letter.as_bytes()[0].is_ascii_uppercase())
            .then(|| PathBuf::from(format!("{letter}:\\"))),
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use foldarc_core::pack::{Draft, Save};
    use std::fs;

    fn make_image(file: &Path, cancel: &Cancel) -> Result<()> {
        let dir = tempfile::tempdir_in(file.parent().unwrap())?;
        let source = dir.path().join("probe.txt");
        fs::write(&source, b"FoldArc read-only ISO QA")?;
        let mut draft = Draft::default();
        draft.add("", &[source], cancel)?;
        draft.save(file, Save::default(), cancel)
    }

    #[test]
    fn iso_constraints() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let file = dir.path().join("data.iso");
        let cancel = Cancel::default();
        let mut discs = Discs::default();
        let mut state = Session::default();
        assert!(
            discs
                .run(&mut state, Command::new("mount"), &cancel)
                .is_err()
        );
        let mut udf = vec![0; 20 * 2048];
        udf[17 * 2048 + 1..17 * 2048 + 6].copy_from_slice(b"NSR03");
        fs::write(&file, udf)?;
        assert!(Catalog::open(&file, "", &cancel).is_err());
        state.apply(Command::open(vec![file]), &cancel)?;
        let mut view = json!({});
        discs.decorate(&state, &mut view);
        assert!(view["MountOnly"] == true && view["FixedLock"] == true && view["IsISO"] == true);
        state.apply(Command::new("refresh"), &cancel)?;
        assert!(state.apply(Command::new("test"), &cancel).is_err());
        let file = dir.path().join("normal.iso");
        make_image(&file, &cancel)?;
        state.apply(Command::open(vec![file.clone()]), &cancel)?;
        discs.decorate(&state, &mut view);
        assert!(view["IsISO"] == true && view["MountOnly"] == false && view["Mounted"] == false);
        assert!(
            discs
                .run(&mut state, Command::new("eject"), &cancel)
                .is_err()
        );
        fs::write(file, b"changed")?;
        assert!(
            discs
                .run(&mut state, Command::new("mount"), &cancel)
                .is_err()
        );
        cancel.stop();
        assert!(
            discs
                .run(&mut state, Command::new("mount"), &cancel)
                .is_err()
        );
        Ok(())
    }

    #[test]
    fn iso_split_lifetime() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let source = dir.path().join("payload.bin");
        fs::write(&source, vec![1; 131072])?;
        let file = dir.path().join("split.iso");
        let cancel = Cancel::default();
        let mut draft = Draft::default();
        draft.add("", &[source], &cancel)?;
        draft.save_volumes(&file, 65536, Save::default(), &cancel)?;
        let mut state = Session::default();
        let first = file.with_extension("iso.001");
        state.apply(Command::open(vec![first.clone()]), &cancel)?;
        let current = state.active_iso().unwrap();
        let joined = current.iso_path().unwrap().to_owned();
        assert!(joined.is_file() && joined != first);
        let mut discs = Discs::default();
        discs.0.insert(first.clone(), current);
        let mut close = Command::new("close");
        close.id = state.frame(&[]).view["tab"].as_u64().unwrap() as usize;
        state.apply(close, &cancel)?;
        assert!(state.active_iso().is_none() && joined.exists());
        state.apply(Command::open(vec![first.clone()]), &cancel)?;
        let mut view = json!({});
        discs.decorate(&state, &mut view);
        assert_eq!(view["Mounted"], true);
        discs.0.remove(&first);
        assert!(!joined.exists());
        Ok(())
    }

    #[test]
    #[ignore = "Requires a new dedicated FOLDARC_QA_ISO path and Windows disk image service"]
    fn iso_live_round_trip() -> Result<()> {
        let file = PathBuf::from(std::env::var_os("FOLDARC_QA_ISO").unwrap());
        assert!(file.is_absolute() && !file.try_exists()? && file.extension().unwrap() == "iso");
        let cancel = Cancel::default();
        make_image(&file, &cancel)?;
        let mut discs = Discs::default();
        let mut state = Session::default();
        let mut cmd =
            super::super::shell_actions::request(&["mount".into(), file.into_os_string()]);
        cmd.reveal_output = true;
        discs.run(&mut state, cmd, &cancel)?;
        let check = (|| -> Result<()> {
            let mut view = json!({});
            discs.decorate(&state, &mut view);
            if view["Mounted"] != true {
                return Err("missing state".into());
            }
            let root = state.open_external.as_ref().ok_or("no drive letter")?;
            use std::{os::windows::ffi::OsStrExt, ptr::null_mut};
            use windows_sys::Win32::{
                Storage::FileSystem::GetVolumeInformationW,
                System::SystemServices::FILE_READ_ONLY_VOLUME,
            };
            let wide: Vec<_> = root.as_os_str().encode_wide().chain([0]).collect();
            let mut flags = 0;
            if unsafe {
                GetVolumeInformationW(
                    wide.as_ptr(),
                    null_mut(),
                    0,
                    null_mut(),
                    null_mut(),
                    &mut flags,
                    null_mut(),
                    0,
                )
            } == 0
            {
                return Err(std::io::Error::last_os_error().into());
            }
            if flags & FILE_READ_ONLY_VOLUME == 0 {
                return Err("volume is not read-only".into());
            }
            eprintln!("FILE_READ_ONLY_VOLUME=true");
            let contents = fs::read(root.join("probe.txt"))?;
            eprintln!("{} {:?}", state.status, String::from_utf8_lossy(&contents));
            if contents != b"FoldArc read-only ISO QA" {
                return Err("wrong file contents".into());
            }
            Ok(())
        })();
        discs.run(&mut state, Command::new("eject"), &cancel)?;
        eprintln!("{}", state.status);
        assert!(discs.0.is_empty() && state.open_external.is_none());
        check
    }
}
