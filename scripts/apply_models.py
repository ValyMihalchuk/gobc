"""Inline a models implementation (context, sync.Cond, sync.WaitGroup) into each GoKer kernel's own package, with
prefixed names (m_X), so GCatch (which only analyses operations inside the checked package path) sees them.
usage: apply_models.py <models_dir_with_models.go> <out_gopath>"""
import re, shutil, sys
from pathlib import Path
ROOT = Path(__file__).resolve().parent.parent
K = ROOT / "kernels/src/gobench"
src_models, out = Path(sys.argv[1]), Path(sys.argv[2])
M = (src_models / "models.go").read_text()
names = set(re.findall(r"^(?:func|type|var|const)\s+(?:\([^)]*\)\s*)?([A-Z]\w*)", M, re.M))
names |= set(re.findall(r"^func\s+([A-Z]\w*)", M, re.M))
names = {n for n in names if not re.search(r"^func \([^)]*\) " + n + r"\(", M, re.M) or re.search(r"^(type|func) " + n + r"\b", M, re.M)}
body = re.sub(r"^package \w+", "package main", M, count=1, flags=re.M)
for n in sorted(names, key=len, reverse=True):
    body = re.sub(r"(?<![.\w])" + n + r"\b", "m_" + n, body)
body = re.sub(r"(?s)^package main\s*\n", "package main\n\n", body)
if out.exists():
    shutil.rmtree(out)
n = changed = 0
for f in sorted(K.glob("goker/*/*/*/main.go")):
    s = f.read_text()
    t = re.sub(r"\bcontext\.([A-Za-z]\w*)", r"m_\1", s)
    t = re.sub(r"\bsync\.(WaitGroup|NewCond|Cond)\b", r"m_\1", t)
    d = out / "src/gobench" / f.parent.relative_to(K)
    d.mkdir(parents=True, exist_ok=True)
    if t != s:
        changed += 1
        t = re.sub(r'^\s*"context"\s*$', "", t, flags=re.M)
        if not re.search(r"\bsync\.", t):
            t = re.sub(r'^\s*"sync"\s*$', "", t, flags=re.M)
        (d / "models.go").write_text(body)
    (d / "main.go").write_text(t)
    n += 1
print("kernels", n, "rewritten", changed, "model names", sorted(names))
