"""Combine gobc findings with the cached CT1 LLM answers on GoKer kernels (no new LLM calls).
H0 gobc alone, L LLM alone, H1 LLM filtered by gobc-safe, H2 gobc-bug ∪ H1, H3 gobc-bug ∪ (LLM on gobc-unknown).
usage: combine_dev.py dev|heldout"""
import json, re, sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).parent))
from score_annotations import line_map
ROOT = Path(__file__).resolve().parent.parent
split = sys.argv[1]
DEV = {"cockroach", "etcd", "grpc"}
S = {r["kernel"]: r for r in json.load(open(ROOT / "results/annotation_scores.json"))}
ct1 = {json.loads(l)["kernel"]: json.loads(l) for l in open(ROOT / "results/ct1_strip.jsonl")}
G = ROOT / f"results/gobc_goker_{split}"
res = {c: {"hit": 0, "fixed_flag": 0, "claims": 0} for c in ["H0", "L", "H1", "H2", "H3", "U", "H4", "H5"]}
nb = nf = 0
for f in sorted(G.glob("blocking_*.jsonl")):
    k = f.stem.replace("blocking_", "blocking/", 1).replace("_", "/", 1)
    # kernel names like blocking/cockroach/1462_fixed: stem blocking_cockroach_1462_fixed
    parts = f.stem.split("_")
    k = "blocking/" + parts[1] + "/" + "_".join(parts[2:])
    if (k.split("/")[1] in DEV) != (split == "dev"):
        continue
    fixed = k.endswith("_fixed")
    base = k.replace("_fixed", "")
    F = [json.loads(l) for l in open(f)]
    bugl = {x["line"] for x in F if x["verdict"] == "bug"} | {int(e.split(":")[1]) for x in F if x["verdict"] == "bug"
                                                              for e in x.get("evidence", []) if re.match(r"main\.go:\d+$", e)}
    safel = {x["line"] for x in F if x["verdict"] == "safe"} - {x["line"] for x in F if x["verdict"] != "safe"}
    STRONG = ("select with default", "buffered channel", "another select case can proceed")
    strongl = {x["line"] for x in F if x["verdict"] == "safe" and x["reason"].startswith(STRONG)} - {x["line"] for x in F if x["verdict"] != "safe"}
    unkl = {x["line"] for x in F if x["verdict"] == "unknown"}
    # LLM lines: strip numbering -> original
    r = ct1.get(k)
    llm = set()
    if r and r.get("bug"):
        orig = (ROOT / "kernels/src/gobench/goker" / k / "main.go").read_text().split("\n")
        strip = (ROOT / "kernels_strip/src/gobench/goker" / k / "main.go").read_text().split("\n")
        inv = {v: kk for kk, v in line_map(orig, strip).items()}
        llm = {inv[x] for x in r["lines"] if x in inv}
    cfg = {"H0": bugl, "L": llm, "H1": llm - safel, "H2": bugl | (llm - safel), "H3": bugl | (llm & unkl),
           "U": bugl | llm, "H4": bugl | (llm - strongl), "H5": llm - strongl}
    if fixed:
        nf += 1
        for c, L in cfg.items():
            res[c]["fixed_flag"] += bool(L)
    elif base in S:
        nb += 1
        ann = set(S[base]["ann"])
        for c, L in cfg.items():
            res[c]["hit"] += bool(L & ann)
            res[c]["claims"] += len(L)
print(f"[{split}] annotated buggy {nb}, fixed {nf}")
for c in ["H0", "L", "H1", "H2", "H3", "U", "H4", "H5"]:
    d = res[c]
    print(f"  {c}: hit {d['hit']}/{nb}  fixed flagged {d['fixed_flag']}/{nf}  claim lines on buggy {d['claims']}")
