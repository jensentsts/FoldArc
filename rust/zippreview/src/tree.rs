use super::*;
use std::collections::HashMap;
use windows::Win32::{Globalization::*, Storage::FileSystem::*, UI::HiDpi::*};

// A full ZipArchive would allocate for every name in the archive. Read only
// the bounded directory prefix, with no local file reads or decompression.
const MAX_BYTES: u64 = 4 << 20;
const MAX_ITEMS: usize = 4096;
fn read(s: &IStream, offset: u64, size: u64) -> Result<Vec<u8>> {
    let mut bytes = vec![0; size as usize];
    if size != 0 {
        let mut got = 0;
        unsafe {
            s.Seek(
                i64::try_from(offset).map_err(|_| E_FAIL)?,
                STREAM_SEEK_SET,
                None,
            )?;
            s.Read(bytes.as_mut_ptr().cast(), size as u32, Some(&mut got))
                .ok()?;
        }
        if u64::from(got) != size {
            return Err(E_FAIL.into());
        }
    }
    Ok(bytes)
}
// Called only with fixed-size, bounds-checked records.
fn word(b: &[u8], i: usize) -> u64 {
    u16::from_le_bytes([b[i], b[i + 1]]).into()
}
fn dword(b: &[u8], i: usize) -> u64 {
    word(b, i) | (word(b, i + 2) << 16)
}
fn qword(b: &[u8], i: usize) -> u64 {
    dword(b, i) | (dword(b, i + 4) << 32)
}
pub(super) struct Directory {
    bytes: Vec<u8>,
    count: u64,
    truncated: bool,
}
pub(super) fn directory(s: &IStream) -> Result<Directory> {
    let mut st = STATSTG::default();
    unsafe {
        s.Stat(&mut st, STATFLAG_NONAME)?;
    }
    let end = st.cbSize;
    let n = end.min(65557);
    let tail = read(s, end - n, n)?;
    let (index, e) = tail
        .windows(22)
        .enumerate()
        .rev()
        .find(|(i, e)| e.starts_with(b"PK\x05\x06") && i + 22 + word(e, 20) as usize == tail.len())
        .ok_or(E_FAIL)?;
    if dword(e, 4) != 0 || word(e, 8) != word(e, 10) {
        return Err(E_FAIL.into());
    }
    let mut count = word(e, 10);
    let mut length = dword(e, 12);
    let mut offset = dword(e, 16);
    let mut stop = end - n + index as u64;
    if count == 65535 || length == 0xffffffff || offset == 0xffffffff {
        let loc = stop.checked_sub(20).ok_or(E_FAIL)?;
        let l = read(s, loc, 20)?;
        stop = qword(&l, 8);
        if !l.starts_with(b"PK\x06\x07")
            || dword(&l, 4) != 0
            || dword(&l, 16) != 1
            || stop > loc
            || loc - stop < 56
        {
            return Err(E_FAIL.into());
        }
        let r = read(s, stop, 56)?;
        if !r.starts_with(b"PK\x06\x06")
            || qword(&r, 4) < 44
            || qword(&r, 4) > loc - stop - 12
            || qword(&r, 16) != 0
            || qword(&r, 24) != qword(&r, 32)
        {
            return Err(E_FAIL.into());
        }
        count = qword(&r, 32);
        length = qword(&r, 40);
        offset = qword(&r, 48);
    }
    if offset > stop || length > stop - offset || count > length / 46 {
        return Err(E_FAIL.into());
    }
    Ok(Directory {
        bytes: read(s, offset, length.min(MAX_BYTES))?,
        count,
        truncated: length > MAX_BYTES,
    })
}
pub(super) fn send(h: HWND, msg: u32, w: usize, l: isize) -> isize {
    unsafe { SendMessageW(h, msg, Some(WPARAM(w)), Some(LPARAM(l))).0 }
}
pub(super) fn create(parent: HWND) -> Result<HWND> {
    unsafe {
        InitCommonControlsEx(&INITCOMMONCONTROLSEX {
            dwSize: size_of::<INITCOMMONCONTROLSEX>() as u32,
            dwICC: ICC_TREEVIEW_CLASSES,
        })
        .ok()?;
        let style = WS_CHILD
            | WS_TABSTOP
            | WINDOW_STYLE(
                TVS_HASBUTTONS
                    | TVS_HASLINES
                    | TVS_LINESATROOT
                    | TVS_SHOWSELALWAYS
                    | TVS_FULLROWSELECT,
            );
        let child = CreateWindowExW(
            WINDOW_EX_STYLE::default(),
            WC_TREEVIEWW,
            w!(""),
            style,
            0,
            0,
            1,
            1,
            Some(parent),
            None,
            None,
            None,
        )?;
        send(
            child,
            WM_SETFONT,
            GetStockObject(DEFAULT_GUI_FONT).0 as usize,
            0,
        );
        send(
            child,
            TVM_SETITEMHEIGHT,
            25 * GetDpiForWindow(parent) as usize / 96,
            0,
        );
        Ok(child)
    }
}
fn icon(name: &str, attr: FILE_FLAGS_AND_ATTRIBUTES) -> (usize, i32) {
    let mut info = SHFILEINFOW::default();
    let list = unsafe {
        SHGetFileInfoW(
            &HSTRING::from(name),
            attr,
            Some(&mut info),
            size_of::<SHFILEINFOW>() as u32,
            SHGFI_USEFILEATTRIBUTES | SHGFI_SYSICONINDEX | SHGFI_SMALLICON,
        )
    };
    (list, info.iIcon)
}
fn add(h: HWND, parent: HTREEITEM, text: &str, index: i32) -> Result<HTREEITEM> {
    let mut wide: Vec<_> = text.encode_utf16().chain([0]).collect();
    let item = TVINSERTSTRUCTW {
        hParent: parent,
        hInsertAfter: TVI_LAST,
        Anonymous: TVINSERTSTRUCTW_0 {
            item: TVITEMW {
                mask: TVIF_TEXT | TVIF_IMAGE | TVIF_SELECTEDIMAGE,
                pszText: PWSTR(wide.as_mut_ptr()),
                iImage: index,
                iSelectedImage: index,
                ..Default::default()
            },
        },
    };
    let id = send(h, TVM_INSERTITEMW, 0, &item as *const _ as isize);
    if id == 0 {
        return Err(E_FAIL.into());
    }
    Ok(HTREEITEM(id))
}
fn decode(raw: &[u8]) -> String {
    let mut name = match std::str::from_utf8(raw) {
        Ok(s) => s.to_owned(),
        Err(_) => {
            let mut out = vec![0; raw.len()];
            let len =
                unsafe { MultiByteToWideChar(CP_ACP, Default::default(), raw, Some(&mut out)) };
            String::from_utf16_lossy(&out[..len as usize])
        }
    };
    name = name.replace(['\\'], "/");
    name.replace(
        |c: char| c.is_control() || matches!(c,'\u{202a}'..='\u{202e}'|'\u{2066}'..='\u{2069}'),
        "�",
    )
}
pub(super) fn populate(h: HWND, dir: Directory) -> Result<()> {
    let (list, folder) = icon("folder", FILE_ATTRIBUTE_DIRECTORY);
    if list != 0 {
        send(h, TVM_SETIMAGELIST, 0, list as isize);
    }
    let file = icon("file", FILE_ATTRIBUTE_NORMAL).1;
    let root = add(
        h,
        TVI_ROOT,
        &format!("ZIP    ·    {}", dir.count),
        icon("file.zip", FILE_ATTRIBUTE_NORMAL).1,
    )?;
    let mut dirs = HashMap::new();
    let mut icons = HashMap::new();
    let mut bytes = dir.bytes.as_slice();
    let mut added = 0;
    let mut limited = false;
    for j in 0..dir.count {
        if j >= MAX_ITEMS as u64 || added >= MAX_ITEMS {
            limited = true;
            break;
        }
        if bytes.len() < 46 {
            if !dir.truncated {
                return Err(E_FAIL.into());
            }
            limited = true;
            break;
        }
        if !bytes.starts_with(b"PK\x01\x02") {
            return Err(E_FAIL.into());
        }
        let size = dword(bytes, 24);
        let len = word(bytes, 28) as usize;
        let next = 46 + len + (word(bytes, 30) + word(bytes, 32)) as usize;
        if bytes.len() < next {
            if !dir.truncated {
                return Err(E_FAIL.into());
            }
            limited = true;
            break;
        }
        let raw = &bytes[46..46 + len];
        bytes = &bytes[next..];
        if !(1..=4096).contains(&len) {
            limited = true;
            continue;
        }
        let name = decode(raw);
        let mut parts = name.split('/').peekable();
        let mut parent = root;
        let mut depth = 0;
        while let Some(part) = parts.next() {
            depth += 1;
            if depth > 64 || added >= MAX_ITEMS || part == ".." {
                limited = true;
                break;
            }
            if part.is_empty() || part == "." {
                continue;
            }
            if parts.peek().is_some() {
                let key = (parent.0, part.to_owned());
                if let Some(id) = dirs.get(&key) {
                    parent = *id;
                    continue;
                }
                parent = add(h, parent, part, folder)?;
                dirs.insert(key, parent);
            } else {
                let mut index = file;
                if let Some((_, ext)) = part.rsplit_once('.')
                    && (1..=11).contains(&ext.len())
                    && ext.bytes().all(|b| b.is_ascii_alphanumeric())
                {
                    if let Some(&cached) = icons.get(ext) {
                        index = cached
                    } else if icons.len() < 64 {
                        let (list, idx) = icon(&format!("file.{ext}"), FILE_ATTRIBUTE_NORMAL);
                        if list != 0 {
                            index = idx
                        }
                        icons.insert(ext.to_owned(), index);
                    }
                }
                let mut label = part.to_owned();
                let mut buf = [0; 48];
                if size != 0xffffffff
                    && !unsafe { StrFormatByteSizeW(size as i64, &mut buf) }.is_null()
                {
                    let n = buf.iter().position(|&c| c == 0).unwrap_or(buf.len());
                    label.push_str("     ");
                    label.push_str(&String::from_utf16_lossy(&buf[..n]));
                }
                add(h, parent, &label, index)?;
            }
            added += 1;
        }
    }
    if limited {
        add(h, root, "…", file)?;
    }
    send(h, TVM_EXPAND, TVE_EXPAND.0 as usize, root.0);
    send(h, TVM_SELECTITEM, TVGN_CARET as usize, root.0);
    Ok(())
}
