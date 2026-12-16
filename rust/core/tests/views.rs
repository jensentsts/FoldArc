use foldarc_core::{DIRECTORY, Row, Snapshot, Sort};
use serde_json::Value;

#[test]
fn stable_release_directory_contract() {
    let fixture: Value = serde_json::from_str(include_str!("data/directory_views.json")).unwrap();
    assert_eq!(fixture["schema"], 1);
    let mut names = vec![];
    let mut rows = vec![];
    for item in fixture["entries"].as_array().unwrap() {
        let name = item["name"].as_str().unwrap().as_bytes();
        let flag = if item["directory"] == true {
            DIRECTORY
        } else {
            0
        };
        rows.push(Row {
            start: names.len() as u32,
            length: name.len() as u32 | flag,
            bytes: item["bytes"].as_u64().unwrap_or(0),
        });
        names.extend_from_slice(name);
    }
    let shared = Snapshot {
        rows: &rows,
        names: &names,
    };
    std::thread::scope(|scope| {
        for view in fixture["views"].as_array().unwrap() {
            scope.spawn(|| {
                let sort = match view["sort"].as_str().unwrap() {
                    "size" => Sort::Size,
                    "type" => Sort::Type,
                    "name" => Sort::Name,
                    _ => panic!("unknown sort"),
                };
                let mut ids = vec![0; rows.len()];
                let count = shared
                    .view(
                        None,
                        sort,
                        view["descending"] == true,
                        view["search"].as_str().unwrap_or(""),
                        &mut ids,
                        1,
                    )
                    .unwrap();
                assert_eq!(view["ids"], serde_json::json!(&ids[..count]));
            });
        }
    });
}

#[test]
fn partitioned_orders_are_identical() {
    let mut names = Vec::new();
    let mut rows = Vec::new();
    for i in 0..40000 {
        let k = i * 7919 % 40000;
        let name = format!(
            "研究资料{} - {k:08}.{}",
            k % 91,
            if i % 5 == 0 { "表" } else { "txt" }
        );
        rows.push(Row {
            start: names.len() as u32,
            length: name.len() as u32 | if i % 13 == 0 { DIRECTORY } else { 0 },
            bytes: i % 101,
        });
        names.extend_from_slice(name.as_bytes());
    }
    let shared = Snapshot {
        rows: &rows,
        names: &names,
    };
    for sort in [Sort::Name, Sort::Size, Sort::Type] {
        let mut sequential = vec![0; rows.len()];
        let mut parallel = vec![0; rows.len()];
        shared
            .view(None, sort, true, "", &mut sequential, 1)
            .unwrap();
        shared.view(None, sort, true, "", &mut parallel, 4).unwrap();
        assert_eq!(sequential, parallel);
    }
}
