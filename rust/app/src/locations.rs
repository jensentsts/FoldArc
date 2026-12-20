//! Platform-owned navigation targets. Never feed their IDs to a filesystem API.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct SystemLocation(&'static Provider);

#[derive(Debug, PartialEq, Eq)]
struct Provider {
    id: &'static str,
    title: &'static str,
    aliases: &'static [&'static str],
    icon: &'static str,
    external: &'static str,
    actions: Actions,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, serde::Serialize)]
#[serde(rename_all = "PascalCase")]
pub struct Actions {
    pub create: bool,
    pub files: bool,
    pub select: bool,
    pub layout: bool,
}

impl Actions {
    pub const DIRECTORY: Self = Self {
        create: true,
        files: true,
        select: true,
        layout: true,
    };
    const BROWSE: Self = Self {
        create: false,
        files: false,
        select: true,
        layout: false,
    };
    pub fn allows(self, op: &str) -> bool {
        match op {
            "newMenu" | "newFolder" | "newFile" | "newEmptyZip" | "paste" => self.create,
            "cutFiles" | "copyFiles" | "rename" | "deleteLocal" | "deleteForever" | "intoShelf"
            | "compress" | "compressSelected" => self.files,
            "all" | "none" | "invert" | "pickDrive" => self.select,
            "viewMenu" => self.layout,
            _ => true,
        }
    }
}

#[cfg(windows)]
const ROOT: Provider = Provider {
    id: "system:explorer",
    title: "此电脑",
    aliases: &[
        "This PC",
        "PC",
        "shell:MyComputerFolder",
        "::{20D04FE0-3AEA-1069-A2D8-08002B30309D}",
    ],
    icon: "systemRoot",
    external: "shell:MyComputerFolder",
    actions: Actions::BROWSE,
};
#[cfg(target_os = "macos")]
const ROOT: Provider = Provider {
    id: "system:finder",
    title: "位置",
    aliases: &["Locations", "Finder", "此电脑", "This PC", "PC"],
    icon: "locations",
    external: "/Volumes",
    actions: Actions::BROWSE,
};
#[cfg(not(any(windows, target_os = "macos")))]
const ROOT: Provider = Provider {
    id: "system:mounts",
    title: "设备和位置",
    aliases: &["Locations", "Places", "此电脑", "This PC", "PC"],
    icon: "locations",
    external: "/",
    actions: Actions::BROWSE,
};
impl SystemLocation {
    pub const fn root() -> Self {
        Self(&ROOT)
    }
    pub fn parse(input: &str) -> Option<Self> {
        let name = input.trim();
        [Self::root()].into_iter().find(|p| {
            [p.id(), p.title()]
                .into_iter()
                .chain(p.0.aliases.iter().copied())
                .any(|a| a.eq_ignore_ascii_case(name))
        })
    }
    pub fn id(self) -> &'static str {
        self.0.id
    }
    pub fn title(self) -> &'static str {
        self.0.title
    }
    pub fn icon(self) -> &'static str {
        self.0.icon
    }
    pub fn external(self) -> &'static str {
        self.0.external
    }
    pub fn actions(self) -> Actions {
        self.0.actions
    }
}

/// Apply a gesture to the entries visible in this provider snapshot.
/// The caller remaps the anchor by resource identity after a refresh.
pub fn select_visible(
    set: &mut [bool],
    anchor: &mut Option<usize>,
    op: &str,
    index: usize,
    multi: bool,
    range: bool,
) -> bool {
    match op {
        "none" => {
            set.fill(false);
            *anchor = None;
        }
        "all" => set.fill(true),
        "invert" => set.iter_mut().for_each(|b| *b = !*b),
        "select" if index < set.len() => {
            if !multi {
                set.fill(false);
            }
            if range {
                let start = anchor.filter(|&a| a < set.len()).unwrap_or(index);
                *anchor = Some(start);
                set[start.min(index)..=start.max(index)].fill(true);
            } else {
                set[index] = !set[index];
                *anchor = Some(index);
            }
        }
        _ => return false,
    }
    true
}

#[test]
fn system_names_are_not_filesystem_paths() {
    let root = SystemLocation::root();
    for alias in [root.id(), root.title(), "this pc", " PC "] {
        assert_eq!(SystemLocation::parse(alias), Some(root));
    }
    for path in ["/", "/Volumes", "/Volumes/Data", "system:unknown", ""] {
        assert_eq!(SystemLocation::parse(path), None);
    }
    assert!(root.actions().allows("invert"));
    assert!(!root.actions().allows("paste"));
}

#[test]
fn range_and_invert_follow_visible_order() {
    let mut picked = [false; 4];
    let mut anchor = None;
    assert!(select_visible(
        &mut picked,
        &mut anchor,
        "select",
        2,
        false,
        false
    ));
    assert!(select_visible(
        &mut picked,
        &mut anchor,
        "select",
        1,
        false,
        true
    ));
    assert_eq!(picked, [false, true, true, false]);
    assert!(select_visible(
        &mut picked,
        &mut anchor,
        "invert",
        0,
        false,
        false
    ));
    assert_eq!(picked, [true, false, false, true]);
    assert!(!select_visible(
        &mut picked,
        &mut anchor,
        "select",
        8,
        false,
        false
    ));
    assert_eq!(anchor, Some(2));
}
