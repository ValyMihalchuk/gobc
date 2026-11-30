"""SoCLaaS client [D]: temperature 0, response cache, per-call log.

Cache key = sha256(model + "\\0" + prompt); cache file llm_cache/<key>.json.
Log: results/llm_log.jsonl (model, prompt hash, tokens in/out, latency, parse status).
The API key is read from .env and never printed or logged.
"""
import hashlib
import json
import re
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CACHE = ROOT / "llm_cache"
LOG = ROOT / "results" / "llm_log.jsonl"


def load_env():
    env = {}
    for line in (ROOT / ".env").read_text().splitlines():
        line = line.strip()
        if line and not line.startswith("#") and "=" in line:
            k, v = line.split("=", 1)
            env[k.strip()] = v.strip()
    return env


def config():
    cfg = json.loads((ROOT / "llm" / "config.json").read_text())
    env = load_env()
    model = cfg.get("model") or env["SOCLAAS_MODEL"]
    return model, cfg.get("temperature", 0), cfg.get("max_tokens", 2048)


_client = None


def client():
    global _client
    if _client is None:
        from openai import OpenAI
        env = load_env()
        _client = OpenAI(base_url=env["SOCLAAS_BASE_URL"], api_key=env["SOCLAAS_API_KEY"], timeout=300)
    return _client


def key(model, prompt):
    return hashlib.sha256((model + "\0" + prompt).encode()).hexdigest()


def complete(prompt, model=None, tag=""):
    """Returns dict(text, prompt_tokens, completion_tokens, latency, cached, key)."""
    m, temp, max_tokens = config()
    model = model or m
    k = key(model, prompt)
    path = CACHE / f"{k}.json"
    if path.exists():
        r = json.loads(path.read_text())
        r["cached"] = True
        return r
    import openai
    for attempt in range(10):
        t0 = time.time()
        try:
            resp = client().chat.completions.create(
                model=model, temperature=temp, max_tokens=max_tokens,
                messages=[{"role": "user", "content": prompt}])
            break
        except (openai.RateLimitError, openai.APIConnectionError, openai.APITimeoutError,
                openai.InternalServerError) as e:
            if attempt == 9:
                raise
            time.sleep(min(60, 2 ** (attempt + 1)))  # backoff on 429 / 5xx / connection errors
    lat = time.time() - t0
    u = resp.usage
    r = {"model": model, "key": k, "text": resp.choices[0].message.content or "",
         "prompt_tokens": getattr(u, "prompt_tokens", None),
         "completion_tokens": getattr(u, "completion_tokens", None),
         "latency": round(lat, 3), "finish_reason": resp.choices[0].finish_reason}
    CACHE.mkdir(exist_ok=True)
    path.write_text(json.dumps(r, indent=1))
    r["cached"] = False
    return r


def log_call(r, parse_status, tag):
    LOG.parent.mkdir(parents=True, exist_ok=True)
    with LOG.open("a") as fh:
        fh.write(json.dumps({"model": r["model"], "prompt_hash": r["key"], "tokens_in": r["prompt_tokens"],
                             "tokens_out": r["completion_tokens"], "latency": r["latency"],
                             "cached": r["cached"], "parse": parse_status, "tag": tag}) + "\n")


THINK = re.compile(r"<think>.*?</think>", re.S)


def extract_json(text):
    """Strip <think> blocks and code fences; parse the first top-level JSON object."""
    t = THINK.sub("", text)
    if "<think>" in t:  # unterminated think block
        t = t.split("</think>")[-1] if "</think>" in t else ""
    t = re.sub(r"```(?:json)?", "", t)
    start = t.find("{")
    # Only the first top-level object counts: an unbalanced or invalid object is a
    # format failure (we do not fall back to a nested object such as an evidence item).
    if start != -1:
        depth, instr, esc = 0, False, False
        for i in range(start, len(t)):
            ch = t[i]
            if instr:
                if esc:
                    esc = False
                elif ch == "\\":
                    esc = True
                elif ch == '"':
                    instr = False
            elif ch == '"':
                instr = True
            elif ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
                if depth == 0:
                    try:
                        return json.loads(t[start:i + 1])
                    except json.JSONDecodeError:
                        return None
        return None  # unbalanced braces (truncated or malformed)
    return None


ROLES = {"guard", "init", "return", "callsite", "map_store", "range_key", "other"}


def validate_idiom(obj):
    """Check the verdict/evidence JSON schema. Returns (ok, reason)."""
    if not isinstance(obj, dict):
        return False, "not an object"
    if obj.get("verdict") not in ("safe", "unsafe", "unknown"):
        return False, "bad verdict"
    ev = obj.get("evidence", [])
    if not isinstance(ev, list):
        return False, "evidence not a list"
    for e in ev:
        if not isinstance(e, dict) or not isinstance(e.get("file"), str) or not isinstance(e.get("line"), int) \
                or isinstance(e.get("line"), bool) or e.get("role") not in ROLES:
            return False, "bad evidence item"
    if not isinstance(obj.get("rationale", ""), str):
        return False, "bad rationale"
    return True, "ok"


def validate_naive(obj):
    if not isinstance(obj, dict) or obj.get("verdict") not in ("bug", "not_bug", "unknown"):
        return False, "bad verdict"
    return True, "ok"
