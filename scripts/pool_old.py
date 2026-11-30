"""Pool reports on pre-generics snapshots (etcd v3.4.16, go-redis v8.11.4) and write blind label files.
Sources: gobc bugs, LLM claim lines, GCatch in-scope locations (if its log is complete). Output: label/blind_<p>.txt, label/key_<p>.jsonl"""
import json, re, sys, random
from pathlib import Path
ROOT = Path(__file__).resolve().parent.parent
EX = re.compile(r'(^|/)(examples|example|interop|benchmark|test|tests|testutil|testutils|testing|stress|cmd|tools|contrib|hack|scripts|vendor|functional|integration|Documentation)/|fake|_test\.go$|testdata|rafttest')
P = {"etcdold": ("subjects/etcd-old", "gobc_etcd_old.jsonl", "gcatch_etcd_old.log", "go.etcd.io/etcd/"),
     "goredisold": ("subjects/go-redis-old", "gobc_goredis_old.jsonl", "gcatch_goredis_old.log", "github.com/go-redis/redis/v8/")}
GC_EXTRA = {"goredisold": [("pubsub.go", 630), ("sentinel.go", 442)]}
for p in sys.argv[1:]:
    src, gf, gl, imp = P[p]
    pool = {}
    def add(f, line, s):
        if EX.search(f): return
        pool.setdefault((f, int(line)), set()).add(s)
    for l in open(ROOT / "results" / gf):
        x = json.loads(l)
        if x["verdict"] == "bug": add(x["file"], x["line"], "gobc")
    for l in open(ROOT / f"results/ct3_llm_{p}.jsonl"):
        r = json.loads(l); a = r.get("answer") or {}
        if a.get("bug"):
            for b in a.get("blocking", []) or []:
                try: add(r["file"], int(b.get("line")), "llm")
                except (TypeError, ValueError): pass
    log = (ROOT / "results" / gl).read_text(errors="replace")
    for m in re.finditer(re.escape(imp) + r"([A-Za-z0-9_/.-]+\.go):(\d+)", log):
        add(m.group(1), m.group(2), "gcatch")
    for f, l in GC_EXTRA.get(p, []): add(f, l, "gcatch")
    items = sorted(pool); random.Random(7).shuffle(items)
    out = [f"# Blind labelling: possible blocking operations in {p} (source root `{src}`)\n",
           "For each item, decide whether the operation at the given line can block forever (a goroutine leak or deadlock)\n"
           "on a feasible execution. Read the surrounding code and whatever else in the repository you need. Labels: `bug`,\n"
           "`by-design` (waits only because the caller never cancels/closes/stops something it must, or a remote peer never\n"
           "answers), `safe`, `unsure`. Give one line of reason (<= 30 words).\n"]
    with open(ROOT / f"label/key_{p}.jsonl", "w") as kf:
        for i, (f, line) in enumerate(items, 1):
            iid = f"{p}-{i:03d}"
            kf.write(json.dumps({"id": iid, "file": f, "line": line, "sources": sorted(pool[(f, line)])}) + "\n")
            L = (ROOT / src / f).read_text(errors="replace").split("\n")
            lo, hi = max(0, line - 16), min(len(L), line + 5)
            code = "\n".join(f"{j+1:5d}{'>' if j+1 == line else ' '} {L[j]}" for j in range(lo, hi))
            out.append(f"\n## {iid}\n`{f}:{line}` — `{L[line-1].strip()}`\n\n```go\n{code}\n```\n")
    (ROOT / f"label/blind_{p}.txt").write_text("".join(out))
    from collections import Counter
    print(p, len(items), Counter(s for v in pool.values() for s in v))
