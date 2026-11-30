#!/usr/bin/env bash
# Runs gobc on one counterexample per veto rule (rep, loopcall: buffered-send rule; selesc: select-escape rule;
# deflt: select-with-default rule). Expected: rep/loopcall/selesc are judged "safe" although they block (unsound rules);
# deflt is judged "safe" and is safe (sound rule).
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"; T="$(mktemp -d)"; mkdir -p "$T/src/cex"
cp -R "$ROOT/tests/veto_counterexamples/"{rep,loopcall,selesc,deflt} "$T/src/cex/"
for k in rep loopcall selesc deflt; do
  "$ROOT/bin/gobc" -gopath "$T" -dir "$T/src/cex/$k" -pkgs . -out "$T/$k.jsonl" 2>/dev/null
  echo "== $k"; cat "$T/$k.jsonl"
done
