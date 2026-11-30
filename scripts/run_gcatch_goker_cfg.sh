#!/usr/bin/env bash
# GCatch (all checkers) on every GoKer kernel (buggy and *_fixed), one log per kernel.
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; K="${GK:-$ROOT/kernels}"; OUT="${GOUT:-$ROOT/results/gcatch_goker}"; mkdir -p "$OUT"
export PATH="$HOME/sdk/go1.16.15/bin:$PATH" GO111MODULE=off GOPATH="$K"
cd /tmp
for d in $(cd "$K/src" && find gobench/goker/blocking -mindepth 2 -maxdepth 2 -type d | sort); do
  f="$OUT/$(echo "$d" | sed 's|gobench/goker/||; s|/|_|g').log"
  [ -s "$f" ] && continue
  s=$(date +%s)
  timeout 600 "$ROOT/gopath/bin/GCatch" -path="$K/src/$d" -include="$d" -checker=BMOC:double:unlock:conflict:structfield:fatal > "$f" 2>&1
  echo "exit=$? secs=$(( $(date +%s) - s ))" >> "$f"
done
echo done
