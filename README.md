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
