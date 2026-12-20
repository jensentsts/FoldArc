use foldarc_core::{
    catalog::{Cancel, Catalog, Format, ROOT},
    formats::{CREATE, EXTENSIONS, ORDER},
    pack::{Draft, Save},
};
use std::{fs, path::Path};

#[test]
fn picker_and_saved_format_ids_agree() {
    let mut ids = ORDER;
    ids.sort();
    for (i, id) in ids.into_iter().enumerate() {
        assert_eq!(i, id)
    }
    for ext in EXTENSIONS {
        assert!(
            Format::from_path(Path::new(&format!("project.{}", ext.to_uppercase()))).is_some(),
            "{ext}"
        );
    }
    assert!(Format::document(Path::new("draft.docx")));
    assert!(!Format::document(Path::new("demo.zip")));
}
#[test]
fn create_open_read_test_all_formats() {
    let tmp = tempfile::tempdir().unwrap();
    let payload = (0..100_000u32)
        .map(|i| (i ^ (i >> 10)) as u8)
        .collect::<Vec<_>>();
    let src = tmp.path().join("示例.txt");
    fs::write(&src, &payload).unwrap();
    let mut draft = Draft::default();
    let c = Cancel::default();
    draft.add("", &[src], &c).unwrap();
    for ext in CREATE {
        let path = tmp.path().join(format!("示例.txt.{ext}"));
        eprintln!("checking {ext}");
        draft.save(&path, Save::default(), &c).unwrap();
        let opened = Catalog::open(&path, "", &c).unwrap();
        let id = opened.children(ROOT)[0];
        assert_eq!(opened.name(id), "示例.txt", "{ext}");
        assert_eq!(opened.size(id), payload.len() as u64);
        assert!(
            opened.preview(id, payload.len(), "", &c).unwrap() == payload,
            "{ext}"
        );
        opened.verify("", &c).unwrap();
    }
}
#[test]
fn invalid_single_stream_and_document_output_leave_no_file() {
    let tmp = tempfile::tempdir().unwrap();
    for name in ["x.xlsx", "x.docx", "x.gz", "x.tar.unknown"] {
        let p = tmp.path().join(name);
        assert!(
            Draft::default()
                .save(&p, Save::default(), &Cancel::default())
                .is_err()
        );
        assert!(!p.exists());
    }
}

#[test]
fn distribution_containers_are_read_only() {
    let tmp = tempfile::tempdir().unwrap();
    let file = tmp.path().join("manifest.txt");
    fs::write(&file, b"test").unwrap();
    let mut draft = Draft::default();
    let c = Cancel::default();
    draft.add("", &[file], &c).unwrap();
    for (ext, base) in [
        ("crate", "tar.gz"),
        ("ova", "tar"),
        ("gem", "tar"),
        ("conda", "zip"),
        ("wgt", "zip"),
    ] {
        let path = tmp.path().join(format!("app.{base}"));
        draft.save(&path, Save::default(), &c).unwrap();
        let target = tmp.path().join(format!("app.{}", ext.to_uppercase()));
        fs::rename(path, &target).unwrap();
        let opened = Catalog::open(&target, "", &c).unwrap();
        assert_eq!(opened.name(opened.children(ROOT)[0]), "manifest.txt");
        assert!(foldarc_core::formats::output(&target).is_none());
    }
}
