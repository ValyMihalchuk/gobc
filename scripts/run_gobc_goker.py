"""Run gobc on GoKer blocking kernels (dev or heldout split) and score against GOAT's //@ blocks annotations.
usage: run_gobc_goker.py dev|heldout|all [kernels_gopath]"""
import json, os, re, subprocess, sys
from pathlib import Path
ROOT = Path(__file__).resolve().parent.parent
DEV = {"cockroach", "etcd", "grpc"}
split = sys.argv[1]
KG = Path(sys.argv[2]) if len(sys.argv) > 2 else ROOT / "kernels"
OUT = ROOT / f"results/gobc_goker_{split}"
OUT.mkdir(parents=True, exist_ok=True)
S = {r["kernel"]: r for r in json.load(open(ROOT / "results/annotation_scores.json"))}

def inSplit(k):
    proj = k.split("/")[1]
    return split == "all" or (split == "dev") == (proj in DEV)

rows = []
for d in sorted((KG / "src/gobench/goker/blocking").glob("*/*")):
    k = "blocking/" + str(d.relative_to(KG / "src/gobench/goker/blocking"))
    if not inSplit(k):
        continue
    out = OUT / (k.replace("/", "_") + ".jsonl")
    r = subprocess.run([str(ROOT / "bin/gobc"), "-gopath", str(KG), "-dir", str(d), "-pkgs", ".", "-out", str(out)],
                       capture_output=True, text=True, env=dict(os.environ, GOTOOLCHAIN="local"), timeout=600)
    F = [json.loads(l) for l in open(out)] if out.exists() else []
    bugs = [f for f in F if f["verdict"] == "bug"]
    lines = {f["line"] for f in bugs} | {int(e.split(":")[1]) for f in bugs for e in f.get("evidence", []) if re.match(r"main\.go:\d+$", e)}
    base = k.replace("_fixed", "")
    ann = set(S[base]["ann"]) if base in S else set()
    rows.append({"kernel": k, "fixed": k.endswith("_fixed"), "bugs": len(bugs), "hit": bool(lines & ann) if not k.endswith("_fixed") else None,
                 "annotated": base in S, "err": r.stderr.strip().split("\n")[-1][:160]})
json.dump(rows, open(OUT / "summary.json", "w"), indent=1)
buggy = [r for r in rows if not r["fixed"] and r["annotated"]]
fixed = [r for r in rows if r["fixed"]]
print(f"[{split}] annotated buggy kernels {len(buggy)}: gobc hit {sum(r['hit'] for r in buggy)}; "
      f"GCatch hit {sum(S[r['kernel']]['gcatch_hit'] for r in buggy)}; LLM(CT1) hit {sum(S[r['kernel']]['llm_hit'] for r in buggy)}")
print(f"  fixed kernels {len(fixed)}: with any gobc bug report {sum(r['bugs'] > 0 for r in fixed)}")
print(f"  bug reports per buggy kernel: {sum(r['bugs'] for r in buggy)/max(1,len(buggy)):.1f}")
