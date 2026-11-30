// Command gobc ("Go blocking checker") is the static core of our neuro-symbolic analyzer for Go blocking bugs:
// [A] collects every blocking operation and the identity of its primitive; [C] checks each operation's partner
// obligation and reports bug / safe / unknown with evidence.
//
//	gobc -dir <module or GOPATH package dir> [-pkgs ./...] [-gopath P] -out findings.jsonl [-ops ops.jsonl]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/callgraph/cha"
	"golang.org/x/tools/go/callgraph/vta"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

type analysis struct {
	prog    *ssa.Program
	cg      *callgraph.Graph
	root    string   // absolute dir; only functions with files under it are analysed
	pkgPfx  []string // package path prefixes in scope
	ops     []*Op
	byKey   map[string][]*Op
	byFunc  map[*ssa.Function][]*Op
	spawned map[*ssa.Function][]*ssa.Go // functions started as goroutines -> go statements
	summ    map[*ssa.Function]map[string]bool
	summS   map[*ssa.Function]map[string]bool
	held    map[ssa.Instruction][]string
	finds   []*Finding
	inScope map[*ssa.Function]bool
}

func main() {
	dir := flag.String("dir", ".", "directory to load")
	pkgs := flag.String("pkgs", "./...", "package patterns")
	gopath := flag.String("gopath", "", "GOPATH (GOPATH mode, GO111MODULE=off)")
	out := flag.String("out", "findings.jsonl", "findings output")
	opsOut := flag.String("ops", "", "optional: all blocking operations output")
	tests := flag.Bool("tests", false, "include test files")
	flag.Parse()
	root, _ := filepath.Abs(*dir)
	cfg := &packages.Config{Mode: packages.LoadAllSyntax, Dir: root, Tests: *tests}
	if *gopath != "" {
		cfg.Env = append(os.Environ(), "GOPATH="+*gopath, "GO111MODULE=off")
	}
	initial, err := packages.Load(cfg, strings.Split(*pkgs, ",")...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load:", err)
		os.Exit(1)
	}
	if n := packages.PrintErrors(initial); n > 0 {
		fmt.Fprintf(os.Stderr, "warning: %d package errors\n", n)
	}
	prog, spkgs := ssautil.AllPackages(initial, ssa.InstantiateGenerics|ssa.GlobalDebug)
	prog.Build()
	a := &analysis{prog: prog, root: root, byKey: map[string][]*Op{}, byFunc: map[*ssa.Function][]*Op{},
		spawned: map[*ssa.Function][]*ssa.Go{}, inScope: map[*ssa.Function]bool{}}
	for _, p := range spkgs {
		if p != nil {
			a.pkgPfx = append(a.pkgPfx, p.Pkg.Path())
		}
	}
	all := ssautil.AllFunctions(prog)
	a.cg = vta.CallGraph(all, cha.CallGraph(prog))
	a.cg.DeleteSyntheticNodes()
	for f := range all {
		if a.scoped(f) {
			a.inScope[f] = true
		}
	}
	a.collect()
	a.summarise()
	a.lockDataflow()
	a.debugDump()
	if n := os.Getenv("GOBC_FUNC"); n != "" {
		a.debugFunc(n)
	}
	a.check()
	sort.Slice(a.finds, func(i, j int) bool {
		if a.finds[i].File != a.finds[j].File {
			return a.finds[i].File < a.finds[j].File
		}
		return a.finds[i].Line < a.finds[j].Line
	})
	writeJSONL(*out, a.finds)
	if *opsOut != "" {
		writeJSONL(*opsOut, a.ops)
	}
	nb := 0
	for _, f := range a.finds {
		if f.Verdict == "bug" {
			nb++
		}
	}
	fmt.Fprintf(os.Stderr, "gobc: %d functions in scope, %d blocking ops, %d findings (%d bug)\n", len(a.inScope), len(a.ops), len(a.finds), nb)
}

func (a *analysis) scoped(f *ssa.Function) bool {
	if f == nil || f.Blocks == nil {
		return false
	}
	pos := a.prog.Fset.Position(f.Pos())
	if pos.Filename == "" {
		if f.Parent() != nil {
			return a.scoped(f.Parent())
		}
		return false
	}
	ap, _ := filepath.Abs(pos.Filename)
	return strings.HasPrefix(ap, a.root+string(filepath.Separator)) && !strings.Contains(ap, "/vendor/")
}

func writeJSONL[T any](path string, xs []T) {
	fh, err := os.Create(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer fh.Close()
	enc := json.NewEncoder(fh)
	for _, x := range xs {
		enc.Encode(x)
	}
}

func (a *analysis) rel(p string) string {
	if r, err := filepath.Rel(a.root, p); err == nil {
		return r
	}
	return p
}
