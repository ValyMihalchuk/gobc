"""Pool reports on development real projects (grpc-go v1.41, grpc-go HEAD, etcd HEAD) for blind labelling.
Sources: gobc bugs; LLM claims (ct3_llm_*); LLM minus gobc strong-safe/select-guard (= H4's LLM part); GCatch (v1.41).
Output: results/pool_real.jsonl"""
import json, re, sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).parent))
from select_guard import guarded
ROOT = Path(__file__).resolve().parent.parent
EX = re.compile(r'(^|/)(examples|interop|benchmark|test|tests|testutil|testutils|testing|stress|cmd|tools|contrib|hack|scripts|vendor)/|fake|_test\.go$|testdata')
STRONG = ("select with default", "buffered channel", "another select case can proceed")
P = {"grpc141": ("subjects/grpc-go", ["gobc_grpc141.jsonl"], "grpc"),
     "grpchead": ("subjects/grpc-go-head", ["gobc_grpchead.jsonl"], "grpchead"),
     "etcd": ("subjects/etcd", ["gobc_etcd_server.jsonl", "gobc_etcd_client_v3.jsonl", "gobc_etcd_pkg.jsonl", "gobc_etcd_api.jsonl"], "etcd")}
PFX = {"gobc_etcd_server.jsonl": "server/", "gobc_etcd_client_v3.jsonl": "client/v3/", "gobc_etcd_pkg.jsonl": "pkg/", "gobc_etcd_api.jsonl": "api/"}
pool = {}
def add(proj, f, line, src, extra=None):
    k = (proj, f, int(line))
    it = pool.setdefault(k, {"project": proj, "file": f, "line": int(line), "sources": [], "notes": {}})
    if src not in it["sources"]:
        it["sources"].append(src)
    if extra:
        it["notes"][src] = extra
for proj, (src, gfiles, llmname) in P.items():
    strong, gsafe = set(), set()
    for gf in gfiles:
        pre = PFX.get(gf, "")
        for l in open(ROOT / "results" / gf):
            x = json.loads(l)
            fpath = pre + x["file"]
            if EX.search(fpath):
                continue
            if x["verdict"] == "bug":
                add(proj, fpath, x["line"], "gobc", x["pattern"] + ": " + x["reason"][:120])
            elif x["verdict"] == "safe" and x["reason"].startswith(STRONG):
                strong.add((fpath, x["line"]))
    for l in open(ROOT / f"results/ct3_llm_{llmname}.jsonl"):
        r = json.loads(l)
        a = r.get("answer") or {}
        if not a.get("bug") or EX.search(r["file"]):
            continue
        L = (ROOT / src / r["file"]).read_text().split("\n")
        for b in a.get("blocking", []) or []:
            ln = b.get("line")
            if not isinstance(ln, int):
                continue
            add(proj, r["file"], ln, "llm", a.get("scenario", "")[:200])
            if (r["file"], ln) not in strong and not guarded(L, ln):
                add(proj, r["file"], ln, "llm_filtered")
# GCatch on grpc-go v1.41 (non-vendor, non-test)
for log in ["ct3_gcatch_grpc.log", "ct3_gcatch_grpc_part2.log"]:
    p = ROOT / "results" / log
    if not p.exists():
        continue
    t = p.read_text(errors="replace")
    for blk in re.split(r"-{5,}Bug\[\d+\]-{5,}", t)[1:]:
        m = re.findall(r"(?:Blocking at:\s*\n\s*File: |File: )\S*/src/google\.golang\.org/grpc/(\S+?\.go):(\d+)", blk)
        typ = re.search(r"Type: ([^\t\n]+)", blk)
        for f, ln in m[:1]:
            if not EX.search(f):
                add("grpc141", f, ln, "gcatch", typ.group(1).strip() if typ else "BMOC")
with open(ROOT / "results/pool_real.jsonl", "w") as fh:
    for it in sorted(pool.values(), key=lambda x: (x["project"], x["file"], x["line"])):
        fh.write(json.dumps(it) + "\n")
import collections
c = collections.Counter()
for it in pool.values():
    for s in it["sources"]:
        c[(it["project"], s)] += 1
print("pool size", len(pool))
for k in sorted(c):
    print(k, c[k])
