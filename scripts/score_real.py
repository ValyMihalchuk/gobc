"""Precision per source on the blind-labelled real-project pool (label/labels_<proj>.tsv + label/key_real.jsonl).
Reports k/n bug (and by-design, safe, unsure) per (project, source); configurations: gobc, llm, llm_filtered,
H4 = gobc ∪ llm_filtered, gcatch."""
import collections, json
from pathlib import Path
ROOT = Path(__file__).resolve().parent.parent
key = {k["id"]: k for k in map(json.loads, open(ROOT / "label/key_real.jsonl"))}
lab = {}
for p in ["grpc141", "grpchead", "etcd"]:
    f = ROOT / f"label/labels_{p}.tsv"
    if f.exists():
        for line in f.read_text().strip().split("\n")[1:]:
            parts = line.split("\t")
            if len(parts) >= 2:
                lab[parts[0]] = parts[1].strip()
# verification overrides (label/verify_bug_labels.tsv): column "verification"
vf = ROOT / "label/verify_bug_labels.tsv"
if vf.exists():
    for line in vf.read_text().strip().split("\n")[1:]:
        a = line.split("\t")
        v = a[3]
        lab[a[0]] = "bug" if v.startswith("bug") else ("by-design" if v.startswith("by-design") else "unsure")
cfgs = {"gobc": lambda s: "gobc" in s, "llm": lambda s: "llm" in s, "llm_filtered": lambda s: "llm_filtered" in s,
        "H4 gobc∪llm_filtered": lambda s: "gobc" in s or "llm_filtered" in s, "gcatch": lambda s: "gcatch" in s}
print(f"labelled {len(lab)}/{len(key)}")
for proj in ["grpc141", "grpchead", "etcd", "ALL"]:
    print(f"== {proj}")
    for name, pred in cfgs.items():
        c = collections.Counter(lab.get(i, "unlabelled") for i, k in key.items()
                                if (proj == "ALL" or k["project"] == proj) and pred(k["sources"]))
        n = sum(c.values())
        if n:
            print(f"  {name:22s} n={n:3d}  bug={c['bug']:2d}  by-design={c['by-design']:2d}  safe={c['safe']:2d}  unsure={c['unsure']:2d}"
                  + (f"  unlabelled={c['unlabelled']}" if c['unlabelled'] else ""))
bugs = [(i, k["file"], k["line"], k["sources"]) for i, k in key.items() if lab.get(i) == "bug"]
print("bug-labelled items:")
for b in sorted(bugs):
    print("  ", b)
