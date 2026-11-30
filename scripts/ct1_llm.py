"""CT1: blind LLM diagnosis of GoKer kernels (motivating study, kernels). Scores against leak-oracle lines; compares with GCatch."""
import json
import re
import sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))
from triage import llm  # noqa: E402

MODEL = "gpt-oss-120b"


def numbered(text):
    return "\n".join(f"{i:4d}  {l}" for i, l in enumerate(text.split("\n"), 1))


def parse(text):
    t = re.sub(r"<think>.*?</think>", "", text or "", flags=re.S)
    t = re.sub(r"```(?:json)?", "", t)
    i = t.find("{")
    if i < 0:
        return None
    try:
        obj, _ = json.JSONDecoder().raw_decode(t[i:])
        return obj if isinstance(obj, dict) else None
    except json.JSONDecodeError:
        return None


def leak_truth(path):
    T = {}
    for l in open(path):
        r = json.loads(l)
        if "runs" in r:
            T[r["kernel"]] = sorted({x for run in r["runs"] for x in run["lines"]})
    return T


def gcatch_lines(kernel):
    f = ROOT / "results/gcatch_goker" / (kernel.replace("/", "_") + ".log")
    if not f.exists():
        return []
    return sorted({int(x) for x in re.findall(r"main\.go:(\d+)", f.read_text(errors="replace"))} |
                  {int(x) for x in re.findall(r"main\.go\s+Line:(\d+)", f.read_text(errors="replace"))})


def run(variant):
    tpl = (ROOT / "triage/prompts/ct1_diagnose.txt").read_text()
    K = ROOT / f"kernels_{variant}/src/gobench/goker"
    truth = leak_truth(ROOT / f"results/ct2_leak_{variant}.jsonl")
    built = set(truth)
    dirs = [d for d in sorted(K.glob("*/*/*")) if str(d.relative_to(K)) in built]

    def one(d):
        k = str(d.relative_to(K))
        r = llm.complete(tpl.format(code=numbered((d / "main.go").read_text())), model=MODEL, tag="ct1")
        o = parse(r["text"])
        llm.log_call(r, "ok" if o else "parse_fail", "ct1")
        lines = []
        for b in (o or {}).get("blocking", []) or []:
            try:
                lines.append(int(b.get("line")))
            except (TypeError, ValueError, AttributeError):
                pass
        return {"kernel": k, "parsed": o is not None, "bug": bool((o or {}).get("bug")), "lines": lines,
                "waits_for": (o or {}).get("waits_for", ""), "truth": truth.get(k, []),
                "tin": r["prompt_tokens"], "tout": r["completion_tokens"]}
    with ThreadPoolExecutor(4) as ex:
        rows = list(ex.map(one, dirs))
    with open(ROOT / f"results/ct1_{variant}.jsonl", "w") as fh:
        for r in rows:
            fh.write(json.dumps(r) + "\n")
    return rows


def score(variant, rows):
    orig = leak_truth(ROOT / "results/ct2_leak.jsonl")
    bug = [r for r in rows if r["kernel"].startswith("blocking") and not r["kernel"].endswith("_fixed") and r["truth"]]
    fixed = [r for r in rows if r["kernel"].endswith("_fixed")]
    hit = [r for r in bug if set(r["lines"]) & set(r["truth"])]
    said = [r for r in bug if r["bug"]]
    gc = {r["kernel"]: bool(set(gcatch_lines(r["kernel"])) & set(orig.get(r["kernel"], []))) for r in bug}
    llm_only = [r["kernel"] for r in hit if not gc[r["kernel"]]]
    gc_only = [r["kernel"] for r in bug if gc[r["kernel"]] and r not in hit]
    print(f"[{variant}] parsed {sum(r['parsed'] for r in rows)}/{len(rows)}")
    print(f"  blocking kernels with leak truth: {len(bug)}; LLM says bug: {len(said)}; LLM line hit: {len(hit)}; "
          f"GCatch line hit: {sum(gc.values())}")
    print(f"  LLM-only hits: {len(llm_only)} {llm_only}")
    print(f"  GCatch-only hits: {len(gc_only)}")
    print(f"  fixed variants: {len(fixed)}; LLM says bug on {sum(r['bug'] for r in fixed)}")
    print(f"  tokens in/out: {sum(r['tin'] for r in rows)}/{sum(r['tout'] for r in rows)}")


if __name__ == "__main__":
    for v in sys.argv[1:] or ["strip", "ren"]:
        score(v, run(v))
