"""Run the built Explorer commands in a temporary folder, without registration."""
import json
import os
import subprocess
import sys
import tempfile
import zipfile
from pathlib import Path

exe = Path(sys.argv[1]).resolve()
with tempfile.TemporaryDirectory() as temp:
    root = Path(temp)
    docs = root / "PSPC_26"
    docs.mkdir()
    first, second = docs / "文档 & 1.txt", docs / "2.txt"
    first.write_bytes(b"one")
    second.write_bytes(b"two")
    env = dict(os.environ, FOLDARC_CONFIG_DIR=temp, FOLDARC_SMOKE=temp)

    def run(*args):
        subprocess.run([exe, *args], cwd=temp, env=env, timeout=45, check=True)

    def check(archive, *sources):
        with zipfile.ZipFile(archive) as z:
            assert {n: z.read(n) for n in z.namelist()} == {p.name: p.read_bytes() for p in sources}

    run("--shell", "zip", first, second)
    check(docs / "PSPC_26.zip", first, second)
    def visible_widgets(node):
        if node.get("visible", True):
            if "id" in node:
                yield node["id"], node
            for child in node.get("children", []):
                yield from visible_widgets(child)

    for prefix in ((), ("--shell", "open")):
        archive = docs / "PSPC_26.zip"
        run(*prefix, archive)
        tree = root / "first-paint.json"
        widgets = dict(visible_widgets(json.loads(tree.read_text(encoding="utf-8"))))
        assert archive.name in widgets["caption"]["title"]
        assert "grid" in widgets and "open" not in widgets, "Home screen flashed before the archive"
        tree.unlink()
    print("Direct and Explorer open both start on the requested archive")
    empty = docs / "empty.zip"
    with zipfile.ZipFile(empty, "w"):
        pass
    run(empty)
    widgets = dict(visible_widgets(json.loads(tree.read_text(encoding="utf-8"))))
    # The parent row shares the viewport with the hint, even without files.
    left, top, right, bottom = widgets["listBody"]["rect"]
    assert widgets["parentRow"]["rect"][1] == top
    def hint_parts(node):
        if node.get("visible", True):
            if node["type"] in ("Widget", "Label"):
                yield node["rect"]
            for child in node.get("children", []):
                yield from hint_parts(child)
    icon, label = hint_parts(widgets["emptyHint"])
    assert abs(icon[1] + label[3] - top - bottom) <= 2, (icon, label)
    for part in (icon, label):
        assert abs(part[0] + part[2] - left - right) <= 2, part
    print("Empty archive hint centered with parent entry visible")
    run("--shell", "7z", first, second)
    run("test", docs / "PSPC_26.7z")
    run("--shell", "separate", first, second)
    for item in first, second:
        check(item.with_suffix(".zip"), item)
    run("--shell", "zip", first)
    check(docs / "文档 & 1 (2).zip", first)
    # Exercise the progress-window path as well as the sub-300 ms path.
    large = docs / "large.bin"
    large.write_bytes(os.urandom(32 * 1024 * 1024))
    run("--shell", "zip", large)
    check(large.with_suffix(".zip"), large)
    snapshot = root / "shell-create.json"
    assert not snapshot.exists(), "a shortcut remained open"
    before = set(docs.iterdir())
    run("--shell", "create", first, second)
    assert before == set(docs.iterdir()), "More options wrote a file"
    assert snapshot.is_file(), "More options failed to open the editor"
    widgets = dict(visible_widgets(json.loads(snapshot.read_text(encoding="utf-8"))))
    def center(key):
        x, y, right, bottom = widgets[key]["rect"]
        assert x < right and y < bottom, key
        return (y + bottom) / 2
    assert abs(center("secret") - center("save")) < 3
    assert abs(center("secretEye") - center("secret")) < 3
    for key in ("volume", "viewMode", "add", "removeSources", "pasteSource"):
        assert abs(center(key) - center("save")) < 3, key
    # Sidebar switches frame the navigation row. The search action sits
    # inside its field, while the preview switch sits outside the field.
    navigation = ("treeSwitch", "backDir", "forwardDir", "up", "jumpLocation",
                  "destination", "chooseOutput", "query", "togglePattern", "find", "previewSwitch")
    for key in navigation:
        assert abs(center(key) - center("query")) < 3, key
    assert not {"location", "browseSources", "adddir", "copyAddress", "delete"} & widgets.keys()
    assert widgets["save"]["rect"][3] <= widgets["query"]["rect"][1]
    assert widgets["volume"]["rect"][2] <= widgets["passwordRow"]["rect"][0]
    for left, right in zip(navigation, navigation[1:]):
        assert widgets[left]["rect"][2] <= widgets[right]["rect"][0], (left, right)
    encrypted = root / "shell-create-encrypted.json"
    custom = dict(visible_widgets(json.loads(encrypted.read_text(encoding="utf-8"))))
    for key in ("passwordRow", "secret", "secretEye", "createFormat", "save", "query", "backDir"):
        assert widgets[key]["rect"] == custom[key]["rect"], key
    assert widgets["createLevel"]["rect"] == custom["cipherLevel"]["rect"]
    assert "zipStyle" not in custom
    for key in (*navigation, "searchBox", "searchGroup", "volume", "viewMode"):
        assert widgets[key]["rect"] == custom[key]["rect"], key
    assert widgets["treeSwitch"]["rect"][0] == widgets["add"]["rect"][0]
    assert widgets["previewSwitch"]["rect"][2] == widgets["save"]["rect"][2]
    assert abs(widgets["find"]["rect"][2] - widgets["searchBox"]["rect"][2]) <= 2
    assert widgets["searchBox"]["rect"][2] <= widgets["previewSwitch"]["rect"][0]
    assert widgets["previewSwitch"]["rect"][2] == widgets["searchGroup"]["rect"][2]
    if "inspector" in custom:
        assert abs(custom["query"]["rect"][0] - custom["inspector"]["rect"][0]) <= 1
    print("Explorer ZIP, 7z, separate ZIPs, collisions, progress and staging passed")
