"""Sample just the isolated native backend and its widget process."""
from pathlib import Path
import json
import os
import subprocess
import sys
import time


def sample(pid):
    if sys.platform.startswith("linux"):
        def rss(child):
            try:
                return int(Path("/proc", str(child), "statm").read_text().split()[1]) * os.sysconf("SC_PAGE_SIZE") // 1024
            except (OSError, IndexError):
                return 0
        for f in Path("/proc", str(pid), "task").glob("*/children"):
            try:
                for child in f.read_text().split():
                    if Path("/proc", child, "comm").read_text().strip() == "foldarc-desktop":
                        return rss(pid), rss(child), int(child)
            except OSError:
                pass
        return 0, 0, 0
    def output(*cmd):
        return subprocess.run(cmd, stdout=subprocess.PIPE, text=True).stdout.strip()
    children = output("pgrep", "-P", str(pid), "-x", "foldarc-desktop").split()
    if not children:
        return 0, 0, 0
    return tuple(int(output("ps", "-p", str(p), "-o", "rss=") or 0) for p in (pid, children[0])) + (int(children[0]),)


def cpu_seconds(pid, child):
    # Measure just the pair, excluding the sampler, window manager and build.
    if sys.platform.startswith("linux"):
        ticks = 0
        for p in (pid, child):
            stat = Path("/proc", str(p), "stat").read_text().rsplit(")", 1)[1].split()
            ticks += int(stat[11]) + int(stat[12])
        return ticks / os.sysconf("SC_CLK_TCK")
    times = subprocess.check_output(
        ["ps", "-p", f"{pid},{child}", "-o", "time="], text=True).split()
    if len(times) != 2:
        return None
    total = 0
    for stamp in times:
        seconds = 0
        for part in stamp.split(":"):
            seconds = seconds * 60 + float(part)
        total += seconds
    return total


def main():
    for marker in ("idle.ready", "desktop.png", "document.png"):
        Path(marker).unlink(missing_ok=True)
    start = time.monotonic()
    cpu_samples = []
    proc = subprocess.Popen(["./foldarc", str(Path("sample").resolve())], env=dict(os.environ, FOLDARC_MEASURE="1"))
    idle = None
    peak = doc = 0
    try:
        while proc.poll() is None:
            if time.monotonic() - start > 45:
                raise TimeoutError("native smoke timed out")
            host, ui, child = sample(proc.pid)
            if host and ui:
                peak = max(peak, host + ui)
                if Path("document.png").exists():
                    doc = max(doc, host + ui)
                elif Path("idle.ready").exists() and not Path("desktop.png").exists():
                    idle = (host, ui)
                    cpu = cpu_seconds(proc.pid, child)
                    if cpu is not None:
                        cpu_samples.append((time.monotonic(), cpu))
            time.sleep(.065)
    finally:
        if proc.poll() is None:
            proc.kill()
        proc.wait()
    if proc.returncode:
        raise SystemExit(proc.returncode)
    stats = {"platform": sys.platform, "build": "native smoke, not release package",
             "executable_bytes": {exe: Path(exe).stat().st_size for exe in ("foldarc", "foldarc-desktop")},
             "idle_rss_kib": idle, "document_rss_kib": doc or None, "sampled_pair_peak_kib": peak or None}
    if len(cpu_samples) > 1:
        elapsed = cpu_samples[-1][0] - cpu_samples[0][0]
        cpu = cpu_samples[-1][1] - cpu_samples[0][1]
        stats.update(idle_interval_ms=round(1000 * elapsed), idle_cpu_ms=round(1000 * cpu))
    print(json.dumps(stats), flush=True)
    Path("metrics.json").write_text(json.dumps(stats, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
