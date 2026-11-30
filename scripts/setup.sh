#!/usr/bin/env bash
# Reproducible setup for the Go concurrency project (macOS arm64 / Linux).
# Toolchains: go1.27 (main), go1.16.15 (GCatch, GOPATH mode), go1.18.10 (GOAT). Z3 >= 4.8 (headers + lib).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TP="$ROOT/third_party"; mkdir -p "$TP"
clone() { [ -d "$TP/$2" ] || git clone -q "https://github.com/$1.git" "$TP/$2"; (cd "$TP/$2" && git checkout -q "$3"); }
clone system-pclub/GCatch GCatch f39ad0c3
clone cs-au-dk/goat goat e7b9eed
clone system-pclub/GFuzz GFuzz 8c2d885
clone system-pclub/go-concurrency-bugs go-concurrency-bugs f265506
clone timmyyuan/gobench gobench 2e91eb1
GOTOOLCHAIN=local go install golang.org/dl/go1.16.15@latest golang.org/dl/go1.18.10@latest
"$HOME/go/bin/go1.16.15" download; "$HOME/go/bin/go1.18.10" download
# GCatch: GOPATH layout + deps; patch go-z3 for Z3 >= 4.8 (Z3_bool removed)
G="$ROOT/gopath"; mkdir -p "$G/src/github.com/system-pclub" "$G/src/golang.org/x"
[ -d "$G/src/github.com/system-pclub/GCatch" ] || cp -R "$TP/GCatch" "$G/src/github.com/system-pclub/GCatch"
for m in "xerrors 04be3eba64a2" "mod v0.10.0" "sys v0.7.0"; do set -- $m
  [ -d "$G/src/golang.org/x/$1" ] || git clone -q "https://go.googlesource.com/$1" "$G/src/golang.org/x/$1"; (cd "$G/src/golang.org/x/$1" && git checkout -q "$2"); done
Z="$G/src/github.com/system-pclub/GCatch/GCatch/tools/github.com/aclements/go-z3/z3/package.go"
sed -i.bak 's/C\.Z3_bool/C.bool/g' "$Z"; grep -q stdbool "$Z" || sed -i.bak 's|#include <z3.h>|#include <stdbool.h>\n#include <z3.h>|' "$Z"
ZP="$(brew --prefix 2>/dev/null || echo /usr)"
(cd "$G/src/github.com/system-pclub/GCatch/GCatch/cmd/GCatch" && PATH="$HOME/sdk/go1.16.15/bin:$PATH" GOPATH="$G" GO111MODULE=off \
  CGO_CFLAGS="-I$ZP/include" CGO_LDFLAGS="-L$ZP/lib" go install)
# GOAT
(cd "$TP/goat" && PATH="$HOME/sdk/go1.18.10/bin:$HOME/go/bin:$PATH" bash -c 'GOFLAGS=-mod=mod go install golang.org/x/tools/cmd/goimports@v0.6.0 && go generate ./... && go build -o goat .')
# GoKer kernels in GOPATH layout (GOAT's copy: main() programs, with *_fixed variants)
mkdir -p "$ROOT/kernels/src"; [ -d "$ROOT/kernels/src/gobench" ] || cp -R "$TP/goat/examples/src/gobench" "$ROOT/kernels/src/"
echo "setup done: $G/bin/GCatch, $TP/goat/goat"
