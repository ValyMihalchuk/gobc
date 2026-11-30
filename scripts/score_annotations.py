"""Score GCatch and the CT1 LLM answers against GOAT's `//@ blocks` annotations (second ground truth).

Annotations live in the original kernels (kernels/...). The LLM saw the comment-stripped, gofmt'd variant
(kernels_strip/...); lines are mapped original -> strip with difflib on comment-free, whitespace-normalised text.
Output: results/annotation_scores.json and a printed summary.
"""
import difflib
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
K = ROOT / "kernels/src/gobench/goker"
KS = ROOT / "kernels_strip/src/gobench/goker"


def norm(l):
    l = re.sub(r"//.*$", "", l)
    return re.sub(r"\s+", "", l)


def ann_lines(src):
    return [i for i, l in enumerate(src.split("\n"), 1) if re.search(r"//\s*@\s*blocks", l)]


def line_map(a_lines, b_lines):
    a = [norm(x) for x in a_lines]
    b = [norm(x) for x in b_lines]
    m = {}
    for tag, i1, i2, j1, j2 in difflib.SequenceMatcher(None, a, b, autojunk=False).get_opcodes():
        if tag == "equal":
            for k in range(i2 - i1):
                m[i1 + k + 1] = j1 + k + 1
    return m


def gcatch_lines(kernel):
    f = ROOT / "results/gcatch_goker" / (kernel.replace("/", "_") + ".log")
    if not f.exists():
        return set()
    t = f.read_text(errors="replace")
    return {int(x) for x in re.findall(r"main\.go:(\d+)", t)} | {int(x) for x in re.findall(r"main\.go\s+Line:(\d+)", t)}


def main():
    ct1 = {json.loads(l)["kernel"]: json.loads(l) for l in open(ROOT / "results/ct1_strip.jsonl")}
    rows = []
    for d in sorted(K.glob("blocking/*/*")):
        k = str(d.relative_to(K))
        if k.endswith("_fixed"):
            continue
        src = (d / "main.go").read_text()
        A = ann_lines(src)
        if not A:
            continue
        m = line_map(src.split("\n"), (KS / k / "main.go").read_text().split("\n")) if (KS / k / "main.go").exists() else {}
        A_strip = {m[a] for a in A if a in m}
        g = gcatch_lines(k)
        r = ct1.get(k, {})
        rows.append({"kernel": k, "ann": A, "ann_strip": sorted(A_strip), "gcatch_hit": bool(g & set(A)),
                     "llm_hit": bool(set(r.get("lines", [])) & A_strip), "llm_bug": r.get("bug")})
    (ROOT / "results/annotation_scores.json").write_text(json.dumps(rows, indent=1))
    n = len(rows)
    g = sum(r["gcatch_hit"] for r in rows)
    l = sum(r["llm_hit"] for r in rows)
    print(f"blocking kernels with //@ blocks annotations: {n}")
    print(f"GCatch hit: {g}   LLM (CT1 strip) hit: {l}   both: {sum(r['gcatch_hit'] and r['llm_hit'] for r in rows)}"
          f"   LLM-only: {sum(r['llm_hit'] and not r['gcatch_hit'] for r in rows)}   GCatch-only: {sum(r['gcatch_hit'] and not r['llm_hit'] for r in rows)}")
    print("unmapped annotations:", sum(1 for r in rows if len(r["ann_strip"]) < len(r["ann"])))


if __name__ == "__main__":
    main()
