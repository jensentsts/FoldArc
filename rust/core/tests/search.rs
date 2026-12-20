use chrono::{Local, TimeZone};
use foldarc_core::{Search, catalog::Cancel, search::scan};
use std::{fs, path::Path};

#[test]
fn search_fields() {
    let cases: Vec<(String, String, bool)> =
        serde_json::from_str(include_str!("../../../src/phonetic/queries.json")).unwrap();
    let date = Local
        .with_ymd_and_hms(2026, 11, 14, 23, 59, 59)
        .earliest()
        .unwrap()
        .timestamp() as u64;
    for (q, name, expected) in cases {
        assert_eq!(
            Search::new(&q).matches_entry(
                &name,
                &format!("资料/北区/{name}"),
                "",
                false,
                Some(1536),
                Some(date)
            ),
            expected,
            "{q} {name}"
        );
    }
    assert!(!Search::new("size:<1MB").matches_entry("dir", "", "", true, Some(0), Some(date)));
    assert!(Search::new("date:today").matches_entry(
        "dir",
        "",
        "",
        true,
        None,
        Some(Local::now().timestamp() as u64)
    ));
}

#[test]
fn search_scan() {
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path();
    for (name, value) in [
        ("本月计划.txt", "预算 SCHEDULE A".as_bytes()),
        ("资料/年度计划.txt", "预算 Schedule A".as_bytes()),
        ("资料/二级/年度计划.txt", "另一个内容".as_bytes()),
        ("资料/旧编码.txt", b"\xd6\xd0\xce\xc4"),
        ("资料/Unicode.txt", b"\xff\xfe\x2d\x4e\x87\x65"),
        ("资料/binary.txt", "\0中文".as_bytes()),
        ("资料/数据.docx", "预算 Schedule A".as_bytes()),
    ] {
        let path = root.join(Path::new(name));
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, value).unwrap();
    }
    #[cfg(unix)]
    std::os::unix::fs::symlink(root, root.join("资料/loop")).unwrap();
    #[cfg(windows)]
    let _ = std::os::windows::fs::symlink_dir(root, root.join("资料/loop"));
    for (q, deep, want) in [
        ("ndjh ext:txt", true, 2),
        ("ndjh", false, 0),
        ("jh", false, 1),
        ("资料/*.txt", true, 5),
        ("path:二级 ext:txt", true, 1),
        ("内容:\"Schedule A\" 预算", true, 0),
        ("内容:\"Schedule A\" jh", true, 2),
        ("content:预算", false, 1),
        ("ext:txt content:中文", true, 2),
        ("ext:txt -content:预算 jh", true, 1),
        ("type:folder", true, 2),
        ("", true, 0),
        ("content:", true, 0),
        ("size:bad", true, 0),
    ] {
        let mut hits = vec![];
        let mut done = false;
        scan(
            &[root.to_owned()],
            deep,
            Search::new(q),
            &Cancel::default(),
            |b| {
                done = b.done;
                hits.extend(b.hits);
                true
            },
        );
        assert!(done);
        assert_eq!(hits.len(), want, "{q} {deep} {hits:?}");
    }
    let cancel = Cancel::default();
    cancel.stop();
    scan(&[root.to_owned()], true, Search::new("*"), &cancel, |_| {
        panic!("cancelled search published results")
    });
}

#[test]
fn multi_root_limits_and_cancellation() {
    let temp = tempfile::tempdir().unwrap();
    let (left, right) = (temp.path().join("a"), temp.path().join("b"));
    for dir in [&left, &right] {
        fs::create_dir(dir).unwrap();
        fs::write(dir.join("年度计划.txt"), "报表").unwrap();
    }
    let big = fs::File::create(left.join("过大.txt")).unwrap();
    big.set_len((4 << 20) + 1).unwrap();
    drop(big);
    let cancel = Cancel::default();
    let mut files = Vec::new();
    let mut done = false;
    scan(
        &[left.clone(), left.join("missing"), right.clone()],
        true,
        Search::new("内容:报表"),
        &cancel,
        |batch| {
            files.extend(batch.hits.into_iter().map(|h| h.path));
            if batch.done {
                done = true;
                assert_eq!((batch.skipped, batch.large, batch.limited), (1, 1, false));
            }
            true
        },
    );
    assert!(done);
    assert_eq!(
        files,
        [left.join("年度计划.txt"), right.join("年度计划.txt")]
    );
    for n in 0..135 {
        fs::write(right.join(format!("{n}.txt")), "").unwrap();
    }
    let mut batches = 0;
    scan(&[right], true, Search::new("*.txt"), &cancel, |batch| {
        assert!(!batch.done && batch.hits.len() <= 128);
        batches += 1;
        cancel.stop();
        true
    });
    assert_eq!(batches, 1);
}

#[test]
fn search_marks_match_utf16_glyphs() {
    for (term, text, ranges) in [
        ("ndjh", "🎯年度计划.txt", vec![2, 4]),
        ("niandujihua", "年度计划.txt", vec![0, 4]),
        ("ai", "下载_修改_打开", vec![]),
        ("ai", "🎯mainAI.pak", vec![3, 2, 6, 2]),
        ("ai", "爱_改_开", vec![0, 1]),
        ("-ndjh", "年度计划", vec![]),
        ("ai", "a-i", vec![]),
    ] {
        assert_eq!(
            Search::new(term).highlights(text, false),
            ranges,
            "{term} {text}"
        )
    }
}

#[test]
fn expression_matches_only_names_and_highlights_utf16() {
    use foldarc_core::Search;
    let mut q = Search::new(r"re:(?:报告|plan) \d{2}\.pdf$");
    assert!(q.is_valid() && q.matches_item("📁报告 25.PDF", "", "", false));
    assert_eq!(q.highlights("📁报告 25.PDF", false), [2, 9]);
    assert!(!q.matches_item("报告 2.pdf", "", "", false));
    assert!(!q.matches_item("other", "报告 25.pdf", "plan 12.pdf", false));
    for bad in ["re:", "re:(", "re:["] {
        assert!(!Search::new(bad).is_valid());
    }
    assert!(!Search::new("a.b").matches_item("acb", "", "", false));
}
