use crate::VERSION;
use foldarc_core::Sort;
use foldarc_core::catalog::{Cancel, Catalog, Format, ROOT, Result};
use foldarc_core::pack::{Draft, Level, Save};
use std::ffi::OsString;
use std::io::{self, BufWriter, Write};
use std::path::{Path, PathBuf};

const USAGE: &str =
    "foldarc-cli list PATH [--sort name|size|type] [--desc] [--search WORD] [--dir FOLDER] [--json]
foldarc-cli pack [--store|--fast|--max] [--volume 100M | --spanned 100M] OUT (zip, cbz, 7z, rar, iso, tar, tar.gz, tar.xz, tar.zst, ...) INPUT...
foldarc-cli test ARCHIVE
foldarc-cli extract ARCHIVE NEW_DIRECTORY
foldarc-cli smart ARCHIVE [PARENT_DIRECTORY]
foldarc-cli read ARCHIVE ID
foldarc-cli import-go-shelf clipboard|station SOURCE DESTINATION
  SOURCE is a Go v1 store containing records/ and files/. DESTINATION is the
  Rust shelf directory. Imports verified text/PNG and current station file
  snapshots (no original digest). Paths become text. Extra formats are omitted.
  Existing records are never purged. No plugins are installed or enabled.
Use --spanned for .z01 + .zip. RAR uses storage unless --max selects the external RAR CLI.
Passwords are read from FOLDARC_PASSWORD. Output files are never overwritten.";

pub fn run(mut args: Vec<OsString>) -> Result<()> {
    let command = if args.is_empty() {
        "--help".into()
    } else {
        args.remove(0)
    };
    let command = command.to_str().ok_or(USAGE)?;
    let cancel = Cancel::default();
    let password = std::env::var("FOLDARC_PASSWORD").unwrap_or_default();
    let mut out = BufWriter::new(io::stdout().lock());
    match command {
        "--help" | "-h" => writeln!(out, "FoldArc {VERSION} · Rust\n{USAGE}")?,
        "--version" | "-V" => writeln!(out, "FoldArc {VERSION} · Rust")?,
        "import-go-shelf" if args.len() == 3 => {
            let id = args[0].to_str().ok_or(USAGE)?;
            let shelf = crate::shelf::Shelf {
                id: id.into(),
                name: id.into(),
                root: PathBuf::from(&args[2]),
                mib: 256,
                days: 30,
                storage: 1,
            };
            let report = shelf.import_go_v1(Path::new(&args[1]), &cancel)?;
            serde_json::to_writer(&mut out, &report)?;
            writeln!(out)?;
        }
        "pack" => {
            let level = match args.first().and_then(|x| x.to_str()) {
                Some("--fast") => Level::Fast,
                Some("--max") => Level::Max,
                Some("--store") => Level::Store,
                _ => Level::Normal,
            };
            if level != Level::Normal {
                args.remove(0);
            }
            let spanned = args.first().is_some_and(|s| s == "--spanned");
            let unit = if spanned || args.first().is_some_and(|s| s == "--volume") {
                args.remove(0);
                if args.is_empty() {
                    return Err(USAGE.into());
                }
                foldarc_core::volumes::size(args.remove(0).to_str().ok_or(USAGE)?)?
            } else {
                0
            };
            if args.len() < 2 {
                return Err(USAGE.into());
            }
            let dest = PathBuf::from(args.remove(0));
            let paths = args.into_iter().map(PathBuf::from).collect::<Vec<_>>();
            let mut draft = Draft::default();
            draft.add("", &paths, &cancel)?;
            let options = Save {
                password: &password,
                level,
                ..Default::default()
            };
            if spanned {
                if unit == 0 || foldarc_core::formats::output(&dest) != Some(0) {
                    return Err("传统分卷仅支持 ZIP，请选择分卷大小".into());
                }
                draft.save_spanned(&dest, unit, options, &cancel)?;
            } else if unit == 0 {
                draft.save(&dest, options, &cancel)?;
            } else {
                draft.save_volumes(&dest, unit, options, &cancel)?;
            }
        }
        "list" | "test" | "extract" | "smart" | "read" if !args.is_empty() => {
            let path = PathBuf::from(args.remove(0));
            let c = Catalog::open(&path, &password, &cancel)?;
            match command {
                "list" => list(&c, &args, &mut out)?,
                "test" if args.is_empty() && c.format != Format::Folder => {
                    c.verify(&password, &cancel)?
                }
                "extract" if args.len() == 1 => {
                    c.extract(Path::new(&args[0]), &[], &password, &cancel)?
                }
                "smart" if args.len() <= 1 => {
                    let parent = args
                        .first()
                        .map(Path::new)
                        .or_else(|| c.location.parent())
                        .ok_or(USAGE)?;
                    let dest = c.smart_extract(parent, &[], &password, &cancel)?;
                    writeln!(out, "{}", dest.display())?;
                }
                "read" if args.len() == 1 && c.format != Format::Folder => {
                    let id = args[0].to_str().ok_or(USAGE)?.parse()?;
                    c.write_member(id, &mut out, &password, &cancel)?;
                }
                _ => return Err(USAGE.into()),
            }
        }
        _ => return Err(USAGE.into()),
    }
    out.flush()?;
    Ok(())
}

fn list(c: &Catalog, args: &[OsString], out: &mut impl Write) -> Result<()> {
    let mut key = Sort::Name;
    let (mut desc, mut json, mut query, mut dir) = (false, false, "", None);
    let mut flags = args.iter().map(|s| s.to_str().ok_or(USAGE));
    while let Some(flag) = flags.next() {
        match flag? {
            "--sort" => {
                key = match flags.next().ok_or(USAGE)?? {
                    "name" => Sort::Name,
                    "size" => Sort::Size,
                    "type" => Sort::Type,
                    _ => return Err(USAGE.into()),
                }
            }
            "--search" => query = flags.next().ok_or(USAGE)??,
            "--dir" => {
                dir = Some(
                    c.directory(flags.next().ok_or(USAGE)??)
                        .ok_or("目录不存在")?,
                )
            }
            "--desc" => desc = true,
            "--json" => json = true,
            _ => return Err(USAGE.into()),
        }
    }
    let order = if c.format != Format::Folder && query.is_empty() && dir.is_none() {
        c.order_recursive(ROOT, key, desc, "")?
    } else {
        c.order(dir.unwrap_or(ROOT), key, desc, query)?
    };
    for id in order {
        let name = c.relative(id);
        if json {
            let line = serde_json::json!({"id":id, "path":name, "size":c.size(id),
                "directory":c.is_dir(id),"encrypted":c.info(id).encrypted});
            writeln!(out, "{line}")?;
        } else {
            writeln!(
                out,
                "{:8}  {:12}  {name}{}",
                id,
                c.size(id),
                if c.is_dir(id) { "/" } else { "" }
            )?;
        }
    }
    Ok(())
}

pub fn main() {
    if let Err(err) = run(std::env::args_os().skip(1).collect()) {
        if err
            .downcast_ref::<io::Error>()
            .is_some_and(|e| e.kind() == io::ErrorKind::BrokenPipe)
        {
            return;
        }
        eprintln!("FoldArc: {err}");
        std::process::exit(1);
    }
}
