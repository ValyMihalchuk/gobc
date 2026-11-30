"""CT2 (leak-profile ground truth): run each GoKer kernel's main() N times under Go 1.27 and record goroutine leaks
(goroutineleak profile) and global deadlocks. No LLM.

For each kernel directory: copy main.go into a temp module, rename main -> kmain, add a driver that runs kmain in a
goroutine, waits up to 2 s, then writes the goroutineleak profile. Records the main.go lines of leaked goroutines.
Output: results/ct2_leak.jsonl
"""
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
K = ROOT / os.environ.get("CT2_KERNELS", "kernels") / "src/gobench/goker"
N = int(os.environ.get("CT2_RUNS", "20"))
DRIVER = '''package main

import (
	"os"
	"runtime/pprof"
	"time"
)

func main() {
	done := make(chan struct{})
	go func() { kmain(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	time.Sleep(100 * time.Millisecond)
	pprof.Lookup("goroutineleak").WriteTo(os.Stdout, 1)
}
'''


def run_kernel(d):
    rel = str(d.relative_to(K))
    src = (d / "main.go").read_text()
    if not re.search(r"^func main\(\)", src, re.M):
        return {"kernel": rel, "error": "no main"}
    src = re.sub(r"^func main\(\)", "func kmain()", src, count=1, flags=re.M)
    t = Path(tempfile.mkdtemp(prefix="ct2"))
    try:
        (t / "go.mod").write_text("module kernel\n\ngo 1.27\n")
        (t / "main.go").write_text(src)
        (t / "driver.go").write_text(DRIVER)
        b = subprocess.run(["go", "build", "-o", "k", "."], cwd=t, capture_output=True, text=True,
                           env=dict(os.environ, GOTOOLCHAIN="local", GOFLAGS="-mod=mod"))
        if b.returncode:
            return {"kernel": rel, "error": "build: " + b.stderr[-500:]}
        runs = []
        for _ in range(N):
            try:
                r = subprocess.run(["./k"], cwd=t, capture_output=True, text=True, timeout=20)
                out = r.stdout + r.stderr
            except subprocess.TimeoutExpired:
                runs.append({"outcome": "timeout", "lines": []})
                continue
            m = re.search(r"goroutineleak profile: total (\d+)", out)
            lines = sorted({int(x) for x in re.findall(r"/main\.go:(\d+)", out.split("goroutineleak profile")[-1])}) if m else []
            if "all goroutines are asleep" in out:
                oc = "global_deadlock"
            elif m and int(m.group(1)) > 0:
                oc = "leak"
            elif "panic:" in out or "fatal error" in out:
                oc = "crash"
            else:
                oc = "clean"
            runs.append({"outcome": oc, "lines": lines})
        return {"kernel": rel, "runs": runs}
    finally:
        shutil.rmtree(t, ignore_errors=True)


def main():
    dirs = sorted(p for p in K.glob("*/*/*") if p.is_dir())
    with ThreadPoolExecutor(6) as ex:
        rows = list(ex.map(run_kernel, dirs))
    with open(ROOT / os.environ.get("CT2_OUT", "results/ct2_leak.jsonl"), "w") as fh:
        for r in rows:
            fh.write(json.dumps(r) + "\n")
    for r in rows:
        if "error" in r:
            print(r["kernel"], "ERROR", r["error"][:120])
            continue
        oc = [x["outcome"] for x in r["runs"]]
        lines = sorted({l for x in r["runs"] for l in x["lines"]})
        print(f"{r['kernel']:40s} leak {oc.count('leak'):2d}/{len(oc)} crash {oc.count('crash')} lines {lines[:8]}")


if __name__ == "__main__":
    main()
