"""CT3 (static path): LLM diagnosis on [A]-lite units of a real project (results/ct3_units_<p>.jsonl)."""
import json, re, sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))
from triage import llm  # noqa: E402
sys.path.insert(0, str(ROOT / "scripts"))
from ct1_llm import parse  # noqa: E402
MODEL, CAP = "gpt-oss-120b", 250
OPS = re.compile(r"<-|\bselect\b|\.(R?Lock|Wait|Add|Done)\(|\bclose\(")

def numbered(L, lo, hi):
    return "\n".join(f"{i:5d}  {L[i-1]}" for i in range(lo, hi + 1))

def main(p, src):
    U = [json.loads(l) for l in open(ROOT / f"results/ct3_units_{p}.jsonl")]
    byfile = {}
    for u in U:
        byfile.setdefault(u["file"], []).append(u)
    tpl = (ROOT / "triage/prompts/ct3_diagnose.txt").read_text()
    funcs = {}
    def file_funcs(f):
        if f not in funcs:
            L = (Path(src) / f).read_text().split("\n"); spans = []; i = 0
            while i < len(L):
                if L[i].startswith("func "):
                    j = i + 1
                    while j < len(L) and not L[j].startswith("}"): j += 1
                    spans.append((i + 1, j + 1)); i = j
                i += 1
            funcs[f] = (L, spans)
        return funcs[f]
    def one(u):
        L, spans = file_funcs(u["file"])
        parts, used = [numbered(L, u["start"], u["end"])], u["end"] - u["start"] + 1
        for lo, hi in spans:
            if lo == u["start"] or used + (hi - lo + 1) > CAP: continue
            if OPS.search("\n".join(L[lo-1:hi])):
                parts.append(numbered(L, lo, hi)); used += hi - lo + 1
        r = llm.complete(tpl.format(project=p, file=u["file"], func=u["func"], code="\n\n".join(parts)), model=MODEL, tag="ct3")
        o = parse(r["text"]); llm.log_call(r, "ok" if o else "parse_fail", "ct3")
        return {**u, "parsed": o is not None, "answer": o, "lines_shown": used, "tin": r["prompt_tokens"], "tout": r["completion_tokens"]}
    with ThreadPoolExecutor(4) as ex:
        rows = list(ex.map(one, U))
    with open(ROOT / f"results/ct3_llm_{p}.jsonl", "w") as fh:
        for r in rows: fh.write(json.dumps(r) + "\n")
    yes = [r for r in rows if r["answer"] and r["answer"].get("bug")]
    print(p, "units", len(rows), "parsed", sum(r["parsed"] for r in rows), "bug claims", len(yes),
          "by confidence", {c: sum(1 for r in yes if r["answer"].get("confidence") == c) for c in ("high", "medium", "low")})
    for r in yes:
        a = r["answer"]; print(f"  {r['file']}:{[b.get('line') for b in a.get('blocking', [])]} {r['func']} [{a.get('confidence')}] {a.get('scenario','')[:160]}")

if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2])
