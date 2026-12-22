"""Compare release CLIs with fixed inputs. psutil adds peak RSS and CPU samples."""
import argparse
import csv
import gzip
import os
import random
import shutil
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import zipfile

try:
    import psutil
except ImportError:
    psutil = None


def fixtures(directory):
    rng = random.Random(172)
    names = ["records", "media", "small", "tiny", "single", "mixed"]
    for name in names:
        (directory / name).mkdir()
    sample = b"".join(
        f"{i:06d} sensor={rng.randrange(90)} time={i//10} status=active value={rng.randrange(10000)}\n".encode()
        for i in range(20000)
    )
    for index in range(32):
        start = index * 1024
        (directory / "records" / f"{index}.log").write_bytes(sample[start:start + 524288])
    for index in range(16):
        (directory / "media" / f"{index}.gz").write_bytes(
            gzip.compress(rng.randbytes(1048576), compresslevel=1, mtime=0)
        )
    for index in range(512):
        (directory / "small" / f"{index}.csv").write_bytes(sample[index:index + 4096])
    for index in range(32):
        (directory / "tiny" / f"{index}.csv").write_bytes(sample[index:index + 16384])
    (directory / "single" / "large.log").write_bytes(sample * 16)
    (directory / "mixed" / "header.bin").write_bytes(rng.randbytes(131072) + b"A" * 8388608)


def measure(cmd, env):
    cpu = peak = 0
    start = time.perf_counter()
    with subprocess.Popen(cmd, stdout=subprocess.DEVNULL, env=env) as child:
        if psutil is not None:
            try:
                proc = psutil.Process(child.pid)
                while child.poll() is None:
                    info = proc.memory_info()
                    peak = max(peak, getattr(info, "peak_wset", info.rss))
                    usage = proc.cpu_times()
                    cpu = usage.user + usage.system
                    time.sleep(0.004)
            except psutil.NoSuchProcess:
                pass
        if child.wait():
            raise RuntimeError(cmd)
    elapsed = round(time.perf_counter() - start, 4)
    if psutil is None or peak == 0:
        return elapsed, None, None
    return elapsed, round(cpu, 3), round(peak / 1048576, 2)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("cli", type=Path, nargs="+")
    p.add_argument("--runs", type=int, default=3)
    args = p.parse_args()
    if args.runs < 1:
        p.error("--runs must be positive")
    env = os.environ.copy()
    env.pop("FOLDARC_PASSWORD", None)
    rows = csv.writer(sys.stdout, lineterminator="\n")
    rows.writerow(["cli", "case", "round", "seconds", "cpu_s", "peak_MiB", "bytes"])
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        fixtures(root)
        for case in ["records.zip", "media.zip", "small.zip", "single.zip", "mixed.zip", "tiny.7z"]:
            out = root / case
            src = root / out.stem
            for i in range(args.runs):
                for binary in (args.cli if i % 2 == 0 else args.cli[::-1]):
                    exe = binary.resolve(strict=True)
                    values = measure([exe, "pack", out, src], env)
                    rows.writerow([str(binary), case, i, *values, out.stat().st_size])
                    sys.stdout.flush()
                    subprocess.run([exe, "test", out], check=True, env=env, stdout=subprocess.DEVNULL)
                    if out.suffix == ".zip":
                        with zipfile.ZipFile(out) as archive:
                            paths = sorted(src.iterdir())
                            assert sorted(x for x in archive.namelist() if not x.endswith("/")) == [
                                f"{src.name}/{path.name}" for path in paths
                            ]
                            for path in paths:
                                assert archive.read(f"{src.name}/{path.name}") == path.read_bytes()
                    else:
                        target = root / "unpacked"
                        subprocess.run(
                            [exe, "extract", out, target], check=True,
                            env=env, stdout=subprocess.DEVNULL,
                        )
                        paths = sorted(src.iterdir())
                        assert sorted((target / src.name).iterdir()) == [
                            target / src.name / path.name for path in paths
                        ]
                        for path in paths:
                            assert (target / src.name / path.name).read_bytes() == path.read_bytes()
                        shutil.rmtree(target)
                    out.unlink()


if __name__ == "__main__":
    main()
