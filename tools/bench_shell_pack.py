"""Time Explorer quick actions on a private Windows desktop. Requires pywin32."""
import argparse
import csv
import ctypes
import filecmp
import json
import os
from pathlib import Path
import random
import subprocess
import sys
import tempfile
import time
import zipfile

import pywintypes
import win32con as wc
import win32event as event
import win32gui as gui
import win32process as process
import win32service as service


def visible_window(desktop, pid):
    try:
        handles = desktop.EnumDesktopWindows()
    except pywintypes.error as error:
        # Some versions of pywin32 report an empty desktop as error 0.
        if error.winerror:
            raise
        return None
    for hwnd in handles:
        try:
            if process.GetWindowThreadProcessId(hwnd)[1] != pid or not gui.IsWindowVisible(hwnd):
                continue
            if gui.GetWindowLong(hwnd, wc.GWL_EXSTYLE) & wc.WS_EX_LAYERED:
                flags = ctypes.c_uint()
                alpha = ctypes.c_ubyte()
                if ctypes.windll.user32.GetLayeredWindowAttributes(
                    ctypes.c_void_p(int(hwnd)), None, ctypes.byref(alpha), ctypes.byref(flags)
                ) and flags.value & wc.LWA_ALPHA and not alpha.value:
                    continue
            left, top, right, bottom = gui.GetWindowRect(hwnd)
            if right - left > 100 and bottom - top > 60:
                return int(hwnd), f"{right-left}x{bottom-top}"
        except pywintypes.error:
            # A tiny job can close its window between enumeration and inspection.
            if gui.IsWindow(hwnd):
                raise
    return None


def measure(exe, source, verb, desktop, desktop_name):
    env = dict(os.environ, FOLDARC_CONFIG_DIR=str(source.parent / "profile"))
    startup = process.STARTUPINFO()
    startup.lpDesktop = desktop_name
    command = subprocess.list2cmdline([str(exe), "--shell", verb, str(source)])
    output = source.with_suffix("." + verb)
    visible = temporary = published = hidden = size = hwnd = None
    start = time.perf_counter_ns()

    def elapsed():
        return round((time.perf_counter_ns() - start) / 1_000_000, 2)

    proc, thread, pid, _ = process.CreateProcess(
        str(exe), command, None, None, False, wc.CREATE_UNICODE_ENVIRONMENT,
        env, str(exe.parent), startup,
    )
    try:
        while True:
            if visible is None:
                found = visible_window(desktop, pid)
                if found:
                    hwnd, size = found
                    visible = elapsed()
            elif hidden is None and not gui.IsWindowVisible(hwnd):
                hidden = elapsed()
            if temporary is None and next(source.parent.glob(".foldarc-*"), None):
                temporary = elapsed()
            if published is None and output.exists():
                published = elapsed()
            if event.WaitForSingleObject(proc, 0) == event.WAIT_OBJECT_0:
                break
            if elapsed() > 60000:
                raise TimeoutError(command)
            time.sleep(0.001)
        end = elapsed()
        if visible is not None and hidden is None:
            hidden = end
        peak = process.GetProcessMemoryInfo(proc)["PeakWorkingSetSize"] / (1 << 20)
        if process.GetExitCodeProcess(proc) or not output.is_file():
            raise RuntimeError(command)
    finally:
        if event.WaitForSingleObject(proc, 0) == event.WAIT_TIMEOUT:
            process.TerminateProcess(proc, 1)
            event.WaitForSingleObject(proc, 5000)
        thread.Close()
        proc.Close()

    # No validation or fixture creation is included in the timed interval.
    if verb == "zip":
        with zipfile.ZipFile(output) as z:
            if z.namelist() != [source.name] or z.read(source.name) != source.read_bytes():
                raise ValueError(output)
    else:
        dest = source.parent / "unpacked"
        subprocess.run([exe.with_name("foldarc-cli.exe"), "extract", output, dest],
                       stdout=subprocess.DEVNULL, check=True)
        if not filecmp.cmp(source, dest / source.name, shallow=False):
            raise ValueError(output)
    return [size, visible, temporary, published or end, hidden, end, round(peak, 2)]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("exe", type=Path)
    parser.add_argument("--baseline", type=Path)
    parser.add_argument("--rounds", type=int, default=5)
    args = parser.parse_args()
    if args.rounds < 0:
        parser.error("--rounds must be nonnegative")
    builds = [("current", args.exe.resolve(strict=True))]
    if args.baseline:
        builds.append(("baseline", args.baseline.resolve(strict=True)))
    name = f"FoldArcBench-{os.getpid()}"
    desktop = service.CreateDesktop(name, 0, wc.DESKTOP_CREATEWINDOW | wc.DESKTOP_READOBJECTS
                                    | wc.DESKTOP_WRITEOBJECTS | wc.DESKTOP_ENUMERATE, None)
    csv_out = csv.writer(sys.stdout, lineterminator="\n")
    csv_out.writerow(["build", "round", "case", "window", "visible_ms", "temporary_ms",
                      "published_ms", "hidden_ms", "exit_ms", "peak_mib"])
    block = random.Random(172).randbytes(8192).hex().encode("ascii")
    try:
        for index in range(args.rounds + 1):
            # Round zero records the first launch separately. Alternate the order.
            for case, verb, count in [("tiny", "zip", 1), ("text", "zip", 2048), ("text", "7z", 256)]:
                for label, exe in (builds if index % 2 == 0 else reversed(builds)):
                    with tempfile.TemporaryDirectory(prefix="foldarc-bench-") as work:
                        profile = Path(work) / "profile"
                        profile.mkdir()
                        (profile / "settings.json").write_text(json.dumps({
                            "RevealPack": False, "RevealInApp": False, "Theme": 2,
                        }), encoding="utf8")
                        source = Path(work) / "样本 文件.txt"
                        source.write_bytes(block * count)
                        row = measure(exe, source, verb, desktop, name)
                        csv_out.writerow([label, index, f"{case}-{verb}", *row])
                        sys.stdout.flush()
    finally:
        desktop.CloseDesktop()


if __name__ == "__main__":
    main()
