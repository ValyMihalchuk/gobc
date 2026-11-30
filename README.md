# gobc + LLM: neuro-symbolic detection of Go blocking bugs

Artifact for the accompanying report. It compares the static detector **GCatch**
(ASPLOS'21) with **gobc** (our static analyzer for goroutine leaks and deadlocks) combined with an LLM.

## Layout
| Path | Content |
|---|---|
| `analyzer/` | gobc (Go): `ops.go` blocking operations and primitive identities, `check.go` partner obligations and lock checks, `main.go` driver |
| `tools/units`, `tools/rename` | selection of goroutine functions for the LLM; identifier renaming (memorisation control) |
| `triage/` | LLM client (`llm.py`, cached, temperature 0) and prompts (`prompts/`) |
| `scripts/` | setup, baseline runs, experiments, scoring (one script per table) |
| `models/oracle` | hand-written channel models of `context`, `Cond`, `WaitGroup` (+ behaviour tests) |
| `witness/etcd` | executable tests confirming two etcd goroutine leaks (Go 1.27 leak profile) |
| `upstream/` | tested fix (patch) for the two etcd leaks |
| `prereg/` | development / held-out split of GoBench kernels, prompt hashes |
| `label/` | blind label files, labels, key, verification of bug labels |
| `results/` | raw outputs of every tool and run, scores |

## Requirements
macOS or Linux; Go 1.27 (main toolchain); Python 3.11+ (`pip install openai`); Z3 ≥ 4.8 with headers (`brew install z3`);
git. `scripts/setup.sh` installs Go 1.16.15 (GCatch) and 1.18.10 (GOAT) via `golang.org/dl`.

LLM access: an OpenAI-compatible endpoint. Create `.env` with `SOCLAAS_BASE_URL`, `SOCLAAS_API_KEY`, `SOCLAAS_MODEL`
(model used: `gpt-oss-120b`, temperature 0; see `llm/config.json`).

## Setup
```sh
scripts/setup.sh                       # third_party/ (GCatch, GOAT, GFuzz, GoBench), gopath/, kernels/
(cd analyzer && go build -o ../bin/gobc .)
(cd tools/rename && go build -o ../../bin/rename .)
(cd tools/units && go build -o ../../bin/units .)
```
Subjects (not vendored): clone into `subjects/`:
`grpc-go` at tag `v1.41.0`, `grpc-go-head` at `f1646a08`, `etcd` at `4e090c033`, `go-redis` at `3de14bf`.

## Reproduce
| Result (paper) | Command |
|---|---|
| GCatch on all GoKer kernels | `scripts/run_gcatch_goker.sh` |
| Leak-profile truth for kernels | `python3 scripts/ct2_leak.py` (and `CT2_KERNELS=kernels_strip|kernels_ren`) |
| LLM alone on kernels (motivating study) | `python3 scripts/ct1_llm.py strip ren` |
| Annotation scoring | `python3 scripts/score_annotations.py` |
| gobc on kernels, dev / held-out | `python3 scripts/run_gobc_goker.py dev` / `heldout` |
| Table 1 / Fig. 2 (combinations) | `python3 scripts/combine_dev.py dev` / `heldout` |
| Weakened variants | `python3 scripts/weak_variants.py`, `python3 scripts/weak_variants_split.py heldout` |
| gobc on real code | `bin/gobc -dir subjects/<p> -pkgs ./... -out results/gobc_<p>.jsonl` (etcd: per module, workspace mode) |
| LLM on real code | `bin/units <src> <excludes> > results/ct3_units_<p>.jsonl; python3 scripts/ct3_llm.py <p> <src>` |
| GCatch on grpc-go v1.41 | GOPATH mode with vendored deps, `-checker=BMOC:double:unlock:conflict -r` |
| Pooled reports, real-code tables | `python3 scripts/pool_real.py; python3 scripts/score_real.py` |
| GCatch + models | `python3 scripts/apply_models.py models/oracle/src/models kernels_mod_oracle` then `GK=... scripts/run_gcatch_goker_cfg.sh`, `scripts/score_gcatch_cfg.py` |
| Veto-rule counterexamples | `tests/veto_counterexamples/run.sh` (rep, loopcall, selesc judged safe although they block; deflt sound) |
| Confirmed etcd leaks | `cd witness/etcd && GOWORK=off go test -v .` (tests pass when the leak is reproduced) |

LLM answers are cached by prompt hash; without the cache, new calls may differ slightly (temperature 0 over an API is
not fully deterministic). Everything without an LLM is deterministic.

The graded submission is tag `submission` (commit d964e09, 30 Nov 23:30 SGT).

## Additional results (not included in the report)
We ran GCatch, gobc and the LLM on two pre-generics snapshots that GCatch can load, **etcd v3.4.16** and
**go-redis v8.11.4** (both 2021), to extend the head-to-head comparison beyond grpc-go v1.41. All reports of all tools
were pooled per (file, line) and labelled blind to the reporting tool (`label/blind_*old.txt`, `label/labels_*old*.tsv`,
key in `label/key_*old*.jsonl`; GCatch locations that appeared after the first pooling are in the `*_supp*` files).
Raw GCatch output: `results/gcatch_*_old.txt`.

| Project | GCatch | gobc | LLM | gobc ∪ LLM |
|---|---|---|---|---|
| go-redis v8.11.4 | 0 / 2 | 0 / 2 | 0 / 7 | 0 / 9 |
| etcd v3.4.16 | 0 / 46 | 3 / 60 | 3 / 67 | 6 / 116 |

Verified-by-label bug sites / pooled in-scope reports (excluding tests, tools, examples, vendored code).
Bug labels on these snapshots come from blind code reading and are not
confirmed by executable tests.

The etcd bug sites: a Compact RPC waiting on a channel that is never closed if the store stops during a restore
(`etcdserver/v3_server.go:220`, gobc; still present at HEAD, see the report); `Etcd.Close` and the serving goroutine
blocking if the server stops before it becomes ready (`embed/etcd.go:381`, `embed/serve.go:92`, gobc); and sends in the
watch paths of the gRPC proxy and the v3 RPC server that block once their consumer loop has exited
(`proxy/grpcproxy/watch.go:301`, `etcdserver/api/v3rpc/watch.go:336`, `:350`, LLM).

Reproduce: clone the two tags into `subjects/etcd-old`, `subjects/go-redis-old`; run gobc (`-mod=vendor` for etcd), the
LLM (`bin/units` + `scripts/ct3_llm.py etcdold|goredisold <src>`), GCatch in GOPATH mode as for grpc-go v1.41, then
`python3 scripts/pool_old.py goredisold etcdold`.

**Why these runs are not included in the main evaluation.** The real-world evaluation primarily focuses on
contemporary Go code. GCatch cannot analyze our selected HEAD snapshots of grpc-go and etcd because it requires
Go 1.16 in GOPATH mode and cannot parse generics. We therefore retained grpc-go v1.41.0 as the direct head-to-head
comparison with GCatch in the main tables. We additionally ran the tools on historical snapshots of etcd and
go-redis to check whether the results of this comparison were consistent across other projects. The results
showed the same pattern: on etcd, GCatch reported no label-verified bugs, while gobc and the LLM found six bug
sites, three each with no overlap; on go-redis, no tool found a label-verified bug. We kept these experiments as
supplementary results because the main evaluation was intended to focus on contemporary code, while the
historical snapshots served primarily as additional compatibility checks. The complete results are in the
table above, and the blind labels are in label/.
