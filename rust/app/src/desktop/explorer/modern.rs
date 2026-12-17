//! Sparse MSIX registration is opt-in. Read status through the package
//! catalog without launching a child process on the UI thread.
use super::*;
use std::{
    os::windows::process::CommandExt,
    process::{Command as Process, Stdio},
    time::{Duration, Instant},
};
use windows_sys::Win32::{
    Storage::Packaging::Appx::{GetPackagesByPackageFamily, PackagePathType_EffectiveExternal},
    System::{
        LibraryLoader::{GetModuleHandleW, GetProcAddress},
        SystemInformation::OSVERSIONINFOW,
        Threading::CREATE_NO_WINDOW,
    },
};

const FAMILY: &str = "FoldArc.Rust.Explorer_719ajf77w0jmc";
#[cfg(test)]
const LOCAL_FAMILY: &str = "FoldArc.Rust.Explorer_vgfznf4ctfhqa";
const CLSID: &str = "72917442-e5d7-464b-ab4b-16f2ef7bd540";

pub(super) fn supported() -> bool {
    unsafe {
        let Some(addr) = GetProcAddress(
            GetModuleHandleW(wide("ntdll.dll").as_ptr()),
            c"RtlGetVersion".as_ptr().cast(),
        ) else {
            return false;
        };
        let version: unsafe extern "system" fn(*mut OSVERSIONINFOW) -> i32 =
            std::mem::transmute(addr);
        let mut os = OSVERSIONINFOW {
            dwOSVersionInfoSize: std::mem::size_of::<OSVERSIONINFOW>() as u32,
            ..Default::default()
        };
        version(&mut os) == 0 && os.dwBuildNumber >= 22000
    }
}

fn classify(dir: &Path, external: &Path, full: &str) -> &'static str {
    if !external.as_os_str().eq_ignore_ascii_case(dir.as_os_str()) {
        "其他副本"
    } else if full.starts_with(&format!("FoldArc.Rust.Explorer_{}_x64__", version())) {
        "已注册"
    } else {
        "待更新"
    }
}

// The publisher is supplied by the selected signing certificate. Ask the
// Windows package API for its family instead of hardcoding a test signer.
fn publisher_family(publisher: &str) -> Option<String> {
    use windows_sys::Win32::Storage::Packaging::Appx::{PACKAGE_ID, PackageFamilyNameFromId};
    if publisher.is_empty() || publisher.contains('\0') {
        return None;
    }
    let mut name = wide("FoldArc.Rust.Explorer");
    let mut publisher = wide(publisher);
    let id = PACKAGE_ID {
        name: name.as_mut_ptr(),
        publisher: publisher.as_mut_ptr(),
        ..Default::default()
    };
    let mut buf = [0u16; 128];
    let mut len = buf.len() as u32;
    if unsafe { PackageFamilyNameFromId(&id, &mut len, buf.as_mut_ptr()) } != 0 {
        return None;
    }
    String::from_utf16(&buf[..buf.iter().position(|&u| u == 0)?]).ok()
}

fn family(dir: &Path) -> String {
    use std::io::Read;
    let identity = || -> Option<String> {
        let file = std::fs::File::open(dir.join(format!("FoldArcMenu-{}.msix", version()))).ok()?;
        let mut archive = zip::ZipArchive::new(file).ok()?;
        let mut xml = String::new();
        archive
            .by_name("AppxManifest.xml")
            .ok()?
            .take(128 * 1024)
            .read_to_string(&mut xml)
            .ok()?;
        let doc = roxmltree::Document::parse(&xml).ok()?;
        let id = doc
            .descendants()
            .find(|e| e.tag_name().name() == "Identity")?;
        if id.attribute("Name") != Some("FoldArc.Rust.Explorer") {
            return None;
        }
        publisher_family(id.attribute("Publisher")?)
    };
    identity().unwrap_or_else(|| FAMILY.to_owned())
}
pub(super) fn status(dir: &Path) -> &'static str {
    if !supported() {
        return "此选项需要 Windows 11";
    }
    let mut names = [null_mut(); 4];
    let mut buf = [0u16; 1024];
    let mut count = names.len() as u32;
    let mut len = buf.len() as u32;
    unsafe {
        if GetPackagesByPackageFamily(
            wide(&family(dir)).as_ptr(),
            &mut count,
            names.as_mut_ptr(),
            &mut len,
            buf.as_mut_ptr(),
        ) != 0
        {
            return "未能确认";
        }
        if count == 0 {
            return "未启用";
        }
        if count != 1 || names[0].is_null() {
            return "未能确认";
        }
        // Keep the application loadable on older Windows builds.
        let Some(addr) = GetProcAddress(
            GetModuleHandleW(wide("kernelbase.dll").as_ptr()),
            c"GetPackagePathByFullName2".as_ptr().cast(),
        ) else {
            return "未能确认";
        };
        let path_of: unsafe extern "system" fn(*const u16, i32, *mut u32, *mut u16) -> u32 =
            std::mem::transmute(addr);
        let mut path = vec![0u16; 32768];
        len = path.len() as u32;
        if path_of(
            names[0],
            PackagePathType_EffectiveExternal,
            &mut len,
            path.as_mut_ptr(),
        ) != 0
        {
            return "未能确认";
        }
        let read = |s: &[u16]| {
            String::from_utf16_lossy(&s[..s.iter().position(|c| *c == 0).unwrap_or(s.len())])
        };
        classify(dir, Path::new(&read(&path)), &read(&buf))
    }
}

const DEPLOY: &str = r#"
$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
try {
    function Get-FoldArcIdentity {
        Get-AppxPackage -Name 'FoldArc.Rust.Explorer' | Where-Object { $_.PackageFamilyName -ceq $env:FOLDARC_SHELL_FAMILY }
    }
    if ($env:FOLDARC_SHELL_ACTION -eq 'remove') {
        $current=Get-FoldArcIdentity
        if (!$current) {throw 'Registration changed'}
        Remove-AppxPackage -Package $current.PackageFullName
    } elseif ($env:FOLDARC_SHELL_ACTION -eq 'add') {
        $loc=$env:FOLDARC_SHELL_BASE
        $package=Join-Path $loc $env:FOLDARC_SHELL_PACKAGE
        $options=@{}
        if ($env:FOLDARC_SHELL_FAMILY -eq 'FoldArc.Rust.Explorer_719ajf77w0jmc') { $options.AllowUnsigned=$true }
        Add-AppxPackage -Path $package -ExternalLocation $loc -DeferRegistrationWhenPackagesAreInUse @options
        $current=Get-FoldArcIdentity
        if (!$current -or [version]$current.Version -ne [version]$env:FOLDARC_SHELL_VERSION) { throw 'Registration pending' }
        $xml=Get-AppxPackageManifest -Package $current.PackageFullName
        $id=$env:FOLDARC_SHELL_CLASS
        if ($xml.SelectNodes("//*[local-name()='Verb' and @Clsid='$id']").Count -ne 2) { throw 'Missing Explorer verbs' }
    } else {throw 'Invalid menu operation'}
} catch {
    [Console]::Error.WriteLine($_.Exception.Message.Split([char]10)[0])
    exit 1
}
"#;

pub(super) fn deploy(dir: &Path, on: bool, cancel: &Cancel) -> Result<()> {
    let state = status(dir);
    match state {
        "未启用" if !on => return Ok(()),
        "未启用" | "已注册" | "待更新" => {}
        "其他副本" => return Err("请先在原目录移除新版菜单".into()),
        _ => return Err(state.into()),
    }
    let component = format!("FoldArcMenu-{}", version());
    if on {
        for ext in ["dll", "exe", "msix"] {
            if !dir.join(format!("{component}.{ext}")).is_file() {
                return Err("缺少当前版本的右键菜单组件，请重新解压完整安装包".into());
            }
        }
    }
    cancel.check()?;
    cancel.report(1, 5);
    let ps = PathBuf::from(std::env::var_os("SystemRoot").ok_or("找不到 Windows")?)
        .join(r"System32\WindowsPowerShell\v1.0\powershell.exe");
    let mut child = Process::new(ps)
        .args([
            "-NoLogo",
            "-NoProfile",
            "-NonInteractive",
            "-Command",
            DEPLOY,
        ])
        .env("FOLDARC_SHELL_BASE", dir)
        .env("FOLDARC_SHELL_FAMILY", family(dir))
        .env("FOLDARC_SHELL_VERSION", version())
        .env("FOLDARC_SHELL_PACKAGE", format!("{component}.msix"))
        .env("FOLDARC_SHELL_ACTION", if on { "add" } else { "remove" })
        .env("FOLDARC_SHELL_CLASS", CLSID)
        .creation_flags(CREATE_NO_WINDOW)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::piped())
        .spawn()?;
    let start = Instant::now();
    loop {
        if child.try_wait()?.is_some() {
            break;
        }
        if start.elapsed() > Duration::from_secs(40) || cancel.check().is_err() {
            let _ = child.kill();
            let _ = child.wait();
            cancel.check()?;
            return Err("Windows 尚未完成菜单更新".into());
        }
        std::thread::sleep(Duration::from_millis(65));
    }
    let result = child.wait_with_output()?;
    if !result.status.success() {
        let diagnostic = String::from_utf8_lossy(&result.stderr).to_ascii_uppercase();
        if ["0X80073D2B", "0X800B0109", "0X800B010A", "0X800B0101"]
            .iter()
            .any(|code| diagnostic.contains(code))
        {
            return Err("Windows 要求菜单包具有受信任的签名。可启用经典右键菜单，在「显示更多选项」中使用。".into());
        }
        return Err(format!(
            "Win11 菜单更新失败 · {}",
            String::from_utf8_lossy(&result.stderr).trim()
        )
        .into());
    }
    cancel.report(4, 5);
    if status(dir) != if on { "已注册" } else { "未启用" } {
        return Err("Windows 尚未完成菜单更新".into());
    }
    cancel.report(5, 5);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn sparse_identity_and_ownership() {
        let text = include_str!("../../../../../src/windows/shell/AppxManifest.xml");
        let doc = roxmltree::Document::parse(text).unwrap();
        let identity = doc
            .descendants()
            .find(|e| e.tag_name().name() == "Identity")
            .unwrap();
        assert_eq!(identity.attribute("Version"), Some(version().as_str()));
        assert_eq!(identity.attribute("Name"), Some("FoldArc.Rust.Explorer"));
        assert_eq!(
            doc.descendants()
                .filter(|e| e.attribute("Clsid") == Some(CLSID))
                .count(),
            2
        );
        assert_eq!(
            publisher_family(identity.attribute("Publisher").unwrap()).as_deref(),
            Some(FAMILY)
        );
        assert_eq!(
            publisher_family("CN=FoldArc Local Test").as_deref(),
            Some(LOCAL_FAMILY)
        );
        assert_eq!(publisher_family(""), None);
        let dir = Path::new(r"E:\FoldArc");
        let full = format!("FoldArc.Rust.Explorer_{}_x64__719ajf77w0jmc", version());
        assert_eq!(classify(dir, dir, &full), "已注册");
        assert_eq!(classify(dir, Path::new(r"E:\Other"), &full), "其他副本");
        assert_eq!(
            classify(dir, dir, "FoldArc.Rust.Explorer_1.6.2.9_x64__719ajf77w0jmc"),
            "待更新"
        );
    }
}
