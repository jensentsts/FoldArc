"""Run comparable, local performance checks. Requires Python 3.10+ and Go."""
import argparse
import json
import os
from pathlib import Path
import re
import shutil
import statistics
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
BENCH = re.compile(r"^Benchmark(.+?)(?:-(\d+))?\s+\d+\s+(.+)$")
# Relative increase AND minimum absolute delta. Avoid gating on e.g. a few
# nanoseconds of timer noise. Keep tails visible even when too noisy to gate.
BUDGETS = {"ns/op": (1.30, 100), "B/op": (1.20, 128), "allocs/op": (1.20, 1)}


def collect(lines):
    metrics, machine = {}, {}
    for line in lines:
        name, _, value = line.partition(": ")
        if name in ("goos", "goarch", "cpu"):
            machine[name] = value.strip()
        m = BENCH.match(line)
        if not m:
            continue
        name, procs, fields = m.groups()
        key = name + "-" + (procs or "1")
        sample = metrics.setdefault(key, {})
        tokens = fields.split()
        for value, unit in zip(tokens[::2], tokens[1::2]):
            sample.setdefault(unit, []).append(float(value))
    if not metrics or any("ns/op" not in row for row in metrics.values()):
        raise ValueError("missing benchmark output")
    return machine, {k: {u: statistics.median(v) for u, v in row.items()} for k, row in metrics.items()}


def regressions(old, new):
    if old["machine"] != new["machine"]:
        raise ValueError("use the same OS, architecture, CPU, Go version and benchmark settings")
    for name, metrics in old["medians"].items():
        current = new["medians"].get(name, {})
        if not current:
            yield f"{name}: missing benchmark or different GOMAXPROCS"
            continue
        for key, (factor, minimum) in BUDGETS.items():
            if key not in metrics:
                continue
            before, after = metrics[key], current.get(key)
            if after is None:
                yield f"{name}: missing {key}"
            elif after > before * factor and after - before >= minimum:
                yield f"{name}: {before:g} -> {after:g} {key}"


def run(args, tmp):
    env = os.environ.copy()
    env.pop("FOLDARC_BENCH_DESKTOP", None)
    env["FOLDARC_CONFIG_DIR"] = str(tmp / "settings")

    def invoke(*cmd):
        proc = subprocess.run(cmd, cwd=ROOT, env=env, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, encoding="utf-8", errors="replace",
                              timeout=300, check=False)
        if proc.returncode:
            sys.stderr.write(proc.stdout)
            proc.check_returncode()
        return proc.stdout.strip()

    version = invoke("go", "version")
    exe = tmp / ("bench.exe" if os.name == "nt" else "bench")
    invoke("go", "test", "-c", "-o", exe, "./src/foldarc")
    if args.dll:
        shutil.copyfile(args.dll, tmp / "core-ui.dll")
    lines = []
    for i in range(args.count):
        print(f"Run {i+1}/{args.count}", flush=True)
        if not args.desktop_only:
            lines.extend(invoke(exe, "-test.run=^$", "-test.bench=.", "-test.benchmem",
                                f"-test.benchtime={args.ms}ms").splitlines())
        if args.dll:
            env["FOLDARC_BENCH_DESKTOP"] = "1"
            out = invoke(exe, "-test.run=^TestDesktopPerformance$", "-test.timeout=90s")
            env.pop("FOLDARC_BENCH_DESKTOP")
            if "BenchmarkDesktop/" not in out:
                raise ValueError("the test executable does not include the Windows renderer")
            lines.extend(out.splitlines())
    machine, medians = collect(lines)
    machine.update(go=version, ms=args.ms, desktop=bool(args.dll), desktop_only=args.desktop_only)
    return dict(machine=machine, medians=medians, samples=lines)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--count", default=3, type=int, help="independent runs per benchmark")
    p.add_argument("--ms", default=500, type=int, help="Go benchmark duration per case")
    p.add_argument("--dll", type=Path, help="also test this local Windows core-ui.dll")
    p.add_argument("--desktop-only", action="store_true", help="only run the isolated Windows UI cases")
    p.add_argument("--save", type=Path, help="save measurements as JSON")
    p.add_argument("--compare", type=Path, help="fail on regressions against a previous JSON file")
    args = p.parse_args()
    if args.count < 1 or args.ms < 1:
        p.error("count and ms must be positive")
    if args.desktop_only and not args.dll:
        p.error("--desktop-only requires --dll")
    if args.dll and (os.name != "nt" or not args.dll.is_file()):
        p.error("--dll requires Windows and an existing local DLL")
    if args.compare and args.save and args.compare.resolve() == args.save.resolve():
        p.error("do not overwrite the baseline")
    baseline = json.loads(args.compare.read_text(encoding="utf-8")) if args.compare else None
    with tempfile.TemporaryDirectory(prefix="foldarc-perf-") as temp:
        report = run(args, Path(temp))
    for name, metrics in report["medians"].items():
        print(f"{name:38} " + "  ".join(f"{v:,.2f} {u}" for u, v in metrics.items()))
    if args.save:
        args.save.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    if baseline is not None:
        failures = list(regressions(baseline, report))
        if failures:
            sys.exit("Review regressions:\n" + "\n".join(failures))
        print("No budget exceeded.")


if __name__ == "__main__":
    main()
