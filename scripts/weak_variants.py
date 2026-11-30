"""Weakened gobc variants (pattern subsets of full gobc) and their union with the LLM, on dev kernels and real code.
Variants: FULL; CHAN (channel + context patterns only); LOCK (lock patterns only); INTRA (no call-based lock findings:
drops call-lock, call-rlock, lock-order via calls); MIN (channel partner + intraprocedural double lock only, ~GCatch scope)."""
import json, re, sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).parent))
from score_annotations import line_map
ROOT = Path(__file__).resolve().parent.parent
CHANP = {"chan-partner", "ctx-cancel", "ctx-never-done", "chan"}
LOCKP = {"double-lock", "rwr", "ab-ba", "missing-unlock", "lock-held-blocking"}
V = {"FULL": lambda f: True,
     "CHAN": lambda f: f["pattern"] in CHANP,
     "LOCK": lambda f: f["pattern"] in LOCKP,
     "INTRA": lambda f: f["kind"] not in ("call-lock", "call-rlock", "call-order"),
     "MIN": lambda f: f["pattern"] == "chan-partner" or (f["pattern"] == "double-lock" and f["kind"] == "lock")}
STRONG = ("select with default", "buffered channel", "another select case can proceed")

# ---- dev kernels
S = {r["kernel"]: r for r in json.load(open(ROOT / "results/annotation_scores.json"))}
ct1 = {json.loads(l)["kernel"]: json.loads(l) for l in open(ROOT / "results/ct1_strip.jsonl")}
kres = {v: {"g": 0, "u": 0, "fx": 0, "fxu": 0} for v in V}
nb = nf = 0
for f in sorted((ROOT / "results/gobc_goker_dev").glob("blocking_*.jsonl")):
    parts = f.stem.split("_")
    k = "blocking/" + parts[1] + "/" + "_".join(parts[2:])
    fixed = k.endswith("_fixed"); base = k.replace("_fixed", "")
    F = [json.loads(l) for l in open(f)]
    strongl = {x["line"] for x in F if x["verdict"] == "safe" and x["reason"].startswith(STRONG)}
    llm = set()
    r = ct1.get(k)
    if r and r.get("bug"):
        orig = (ROOT / "kernels/src/gobench/goker" / k / "main.go").read_text().split("\n")
        strip = (ROOT / "kernels_strip/src/gobench/goker" / k / "main.go").read_text().split("\n")
        inv = {v2: kk for kk, v2 in line_map(orig, strip).items()}
        llm = {inv[x] for x in r["lines"] if x in inv} - strongl
    if not fixed and base not in S:
        continue
    nb += not fixed; nf += fixed
    for v, pred in V.items():
        B = [x for x in F if x["verdict"] == "bug" and pred(x)]
        L = {x["line"] for x in B} | {int(e.split(":")[1]) for x in B for e in x.get("evidence", []) if re.match(r"main\.go:\d+$", e)}
        if fixed:
            kres[v]["fx"] += bool(L); kres[v]["fxu"] += bool(L | llm)
        else:
            ann = set(S[base]["ann"])
            kres[v]["g"] += bool(L & ann); kres[v]["u"] += bool((L | llm) & ann)
print(f"DEV KERNELS (n={nb} buggy, {nf} fixed); LLM alone: 16")
for v, d in kres.items():
    print(f"  {v:6s} gobc {d['g']:2d}  gobc∪LLM {d['u']:2d}  LLM adds {d['u']-d['g']:2d} | fixed flagged gobc {d['fx']} / union {d['fxu']}")

# ---- real code (labels from the blind pool)
key = {k["id"]: k for k in map(json.loads, open(ROOT / "label/key_real.jsonl"))}
lab = {}
for p in ["grpc141", "grpchead", "etcd"]:
    for line in (ROOT / f"label/labels_{p}.tsv").read_text().strip().split("\n")[1:]:
        a = line.split("\t"); lab[a[0]] = a[1].strip()
vf = ROOT / "label/verify_bug_labels.tsv"
for line in vf.read_text().strip().split("\n")[1:]:
    a = line.split("\t"); v = a[3]
    lab[a[0]] = "bug" if v.startswith("bug") else ("by-design" if v.startswith("by-design") else "unsure")
GF = {"grpc141": ["gobc_grpc141.jsonl"], "grpchead": ["gobc_grpchead.jsonl"],
      "etcd": ["gobc_etcd_server.jsonl", "gobc_etcd_client_v3.jsonl", "gobc_etcd_pkg.jsonl", "gobc_etcd_api.jsonl"]}
PFX = {"gobc_etcd_server.jsonl": "server/", "gobc_etcd_client_v3.jsonl": "client/v3/", "gobc_etcd_pkg.jsonl": "pkg/", "gobc_etcd_api.jsonl": "api/"}
gfind = {}
for proj, files in GF.items():
    for gf in files:
        for l in open(ROOT / "results" / gf):
            x = json.loads(l)
            if x["verdict"] == "bug":
                gfind.setdefault((proj, PFX.get(gf, "") + x["file"], x["line"]), []).append(x)
print("\nREAL CODE (blind labels): bug / reports")
for v, pred in V.items():
    g = {i for i, k in key.items() if any(pred(x) for x in gfind.get((k["project"], k["file"], k["line"]), []))}
    lf = {i for i, k in key.items() if "llm_filtered" in k["sources"]}
    def cnt(ids): return sum(lab[i] == "bug" for i in ids), len(ids)
    gb, gn = cnt(g); ub, un = cnt(g | lf); lb, ln = cnt(lf)
    print(f"  {v:6s} gobc {gb}/{gn}   LLM(filtered) {lb}/{ln}   union {ub}/{un}   LLM adds {ub-gb}")
