package main

import (
	"fmt"
	"os"

	"golang.org/x/tools/go/ssa"
)

func (a *analysis) debugDump() {
	if os.Getenv("GOBC_DEBUG") == "" {
		return
	}
	for f := range a.inScope {
		fmt.Fprintln(os.Stderr, "FUNC", f, "summ", len(a.summ[f]))
		for _, b := range f.Blocks {
			for _, ins := range b.Instrs {
				if c, ok := ins.(ssa.CallInstruction); ok {
					n := a.cg.Nodes[f]
					var callees []string
					if n != nil {
						for _, e := range n.Out {
							if e.Site == c {
								callees = append(callees, e.Callee.Func.String())
							}
						}
					}
					fmt.Fprintln(os.Stderr, "   call", a.posKey(ins.Pos()), "held", a.held[ins], "callees", callees)
				}
			}
		}
	}
}

func (a *analysis) debugFunc(name string) {
	for f := range a.inScope {
		if f.Name() != name {
			continue
		}
		for _, b := range f.Blocks {
			fmt.Fprintln(os.Stderr, "BLOCK", b.Index, "succs", b.Succs)
			for _, ins := range b.Instrs {
				fmt.Fprintf(os.Stderr, "   %-50s held=%v\n", ins.String(), a.held[ins])
			}
		}
	}
}
