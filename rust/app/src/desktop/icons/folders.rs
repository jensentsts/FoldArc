use super::*;
use std::os::windows::fs::MetadataExt;
use windows_sys::Win32::System::SystemInformation::GetSystemDirectoryW;

pub(super) const PREFIX: &str = "directory:";
pub(super) fn key(path: &str, known: &HashMap<String, String>) -> String {
    let path = path.trim_end_matches('\\');
    let bytes = path.as_bytes();
    if bytes.len() < 3
        || !bytes[0].is_ascii_alphabetic()
        || bytes[1] != b':'
        || bytes[2] != b'\\'
        || path[3..].contains([':', '/', '\0'])
        || path[3..].split('\\').any(|s| matches!(s, "" | "." | ".."))
    {
        return "folder".into();
    }
    let lower = path.to_ascii_lowercase();
    known
        .get(&lower)
        .cloned()
        .unwrap_or_else(|| format!("{PREFIX}{path}"))
}

// Reject redirects and files that could require hydration before opening anything.
fn local(path: &Path, dir: bool) -> bool {
    let Ok(m) = path.symlink_metadata() else {
        return false;
    };
    const AVOID: u32 = 0x400 | 0x1000 | 0x40000 | 0x400000;
    m.file_attributes() & AVOID == 0 && if dir { m.is_dir() } else { m.is_file() }
}

fn resource(data: &str) -> Option<(&str, i32)> {
    let mut section = false;
    let mut file = None;
    let mut index = 0;
    for line in data.lines().map(str::trim) {
        if line.starts_with('[') {
            section = line.eq_ignore_ascii_case("[.ShellClassInfo]");
            continue;
        }
        if !section {
            continue;
        }
        let Some((k, v)) = line.split_once('=') else {
            continue;
        };
        let v = v.trim();
        if k.trim().eq_ignore_ascii_case("IconResource") {
            let (file, index) = v.rsplit_once(',').unwrap_or((v, "0"));
            return Some((file.trim().trim_matches('"'), index.trim().parse().ok()?));
        }
        if k.trim().eq_ignore_ascii_case("IconFile") {
            file = Some(v.trim_matches('"'))
        }
        if k.trim().eq_ignore_ascii_case("IconIndex") {
            index = v.parse().ok()?
        }
    }
    Some((file?, index))
}

// Never bind a folder's Shell extension, activate a CLSID, or follow an
// arbitrary DLL reference. Only extract from Windows resources or local ICOs.
pub(super) fn icon(dir: &str) -> Option<HICON> {
    use std::io::Read;
    let folder = Path::new(dir);
    if unsafe { GetDriveTypeW(wide(dir.get(..3)?).as_ptr()) } != 3 {
        return None;
    }
    // Explorer consults desktop.ini only for folders marked read-only
    // or system. Avoid a second file lookup on every normal directory.
    if folder.symlink_metadata().ok()?.file_attributes() & (0x1 | 0x4) == 0 {
        return None;
    }
    let ancestors = folder.ancestors().take(66).collect::<Vec<_>>();
    if ancestors.len() > 65 || !ancestors.iter().rev().skip(1).all(|p| local(p, true)) {
        return None;
    }
    let ini = folder.join("desktop.ini");
    if !local(&ini, false) {
        return None;
    }
    let mut bytes = vec![];
    std::fs::File::open(ini)
        .ok()?
        .take(65537)
        .read_to_end(&mut bytes)
        .ok()?;
    if bytes.len() > 65536 {
        return None;
    }
    let text = if let Some(raw) = bytes.strip_prefix(&[255, 254]) {
        String::from_utf16(
            &raw.as_chunks::<2>()
                .0
                .iter()
                .copied()
                .map(u16::from_le_bytes)
                .collect::<Vec<_>>(),
        )
        .ok()?
    } else {
        String::from_utf8_lossy(&bytes).into_owned()
    };
    let (file, index) = resource(text.trim_start_matches('\u{feff}'))?;
    if index == -1 || file.contains('\0') {
        return None;
    }
    let name = Path::new(file).file_name()?.to_str()?;
    let path = if [
        "shell32.dll",
        "imageres.dll",
        "imagesp1.dll",
        "moricons.dll",
    ]
    .iter()
    .any(|d| name.eq_ignore_ascii_case(d))
    {
        let mut buf = [0u16; 512];
        let n = unsafe { GetSystemDirectoryW(buf.as_mut_ptr(), buf.len() as u32) } as usize;
        if n == 0 || n >= buf.len() {
            return None;
        }
        Path::new(&String::from_utf16(&buf[..n]).ok()?).join(name)
    } else if file == name && !file.contains(':') && file.to_ascii_lowercase().ends_with(".ico") {
        let icon = folder.join(file);
        if !local(&icon, false) {
            return None;
        }
        icon
    } else {
        return None;
    };
    let mut icon = null_mut();
    unsafe {
        ExtractIconExW(
            wide(path.to_str()?).as_ptr(),
            index,
            &mut icon,
            null_mut(),
            1,
        )
    };
    (!icon.is_null()).then_some(icon)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn local_directory_keys_and_resources() {
        let known = HashMap::from([(r"c:\pictures".into(), "picture".into())]);
        assert_eq!(key(r"C:\Pictures", &known), "picture");
        assert_eq!(key(r"D:\Demo", &known), "directory:D:\\Demo");
        for p in [
            r"\\host\folder",
            r"C:\..\folder",
            r"C:\a:b",
            "archive!/x",
            "",
        ] {
            assert_eq!(key(p, &known), "folder")
        }
        assert_eq!(
            resource("[.ShellClassInfo]\nIconResource=shell32.dll,15"),
            Some(("shell32.dll", 15))
        );
        assert_eq!(
            resource("[.ShellClassInfo]\nIconFile=demo.ico\nIconIndex=0"),
            Some(("demo.ico", 0))
        );
        assert!(resource("[Other]\nIconResource=x,1").is_none());
    }
}
