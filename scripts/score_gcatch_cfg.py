"""Score a GCatch configuration (run on rewritten kernels) against GOAT's //@ blocks annotations.
usage: score_gcatch_cfg.py <kernels_gopath> <gcatch_log_dir>"""
import json, re, sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).parent))
from score_annotations import ann_lines, line_map
ROOT = Path(__file__).resolve().parent.parent
KG, LOGS = Path(sys.argv[1]), Path(sys.argv[2])
S = json.load(open(ROOT / "results/annotation_scores.json"))
hits, rows = 0, {}
for r in S:
    k = r["kernel"]
    f = LOGS / (k.replace("/", "_") + ".log")
    t = f.read_text(errors="replace") if f.exists() else ""
    rep = {int(x) for x in re.findall(r"main\.go:(\d+)", t)} | {int(x) for x in re.findall(r"main\.go\s+Line:(\d+)", t)}
    orig = (ROOT / "kernels/src/gobench/goker" / k / "main.go").read_text().split("\n")
    mod = (KG / "src/gobench/goker" / k / "main.go").read_text().split("\n")
    m = {v: kk for kk, v in line_map(orig, mod).items()}  # mod line -> orig line
    rep_orig = {m[x] for x in rep if x in m}
    rows[k] = bool(rep_orig & set(r["ann"]))
fixed = sorted(LOGS.glob("blocking_*_fixed.log"))
fp = sum(1 for f in fixed if re.search(r"-Bug\[", f.read_text(errors="replace")))
base = {r["kernel"]: r["gcatch_hit"] for r in S}
print(f"{LOGS.name}: annotated hits {sum(rows.values())}/60 (plain GCatch {sum(base.values())}); new vs plain "
      f"{sum(1 for k in rows if rows[k] and not base[k])}, lost {sum(1 for k in rows if base[k] and not rows[k])}; "
      f"fixed kernels with reports {fp}/{len(fixed)}")
json.dump(rows, open(ROOT / f"results/{LOGS.name}_hits.json", "w"), indent=1)
