// rename: renames every identifier declared in a single-file main package (types, funcs, methods, fields, vars,
// consts) to neutral names (T1, f1, m1, a1, v1, c1), keeping main and methods that may satisfy std interfaces
// (Error, String, Lock, Unlock, RLock, RUnlock, Read, Write, Close, Done, Err, Deadline, Value, Len, Less, Swap).
// Strips all comments. Usage: rename in.go > out.go
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"sort"
)

var keep = map[string]bool{"main": true, "kmain": true, "init": true, "_": true, "Error": true, "String": true, "Lock": true,
	"Unlock": true, "RLock": true, "RUnlock": true, "Read": true, "Write": true, "Close": true, "Done": true, "Err": true,
	"Deadline": true, "Value": true, "Len": true, "Less": true, "Swap": true}

func main() {
	fset := token.NewFileSet()
	norename := len(os.Args) > 2 && os.Args[2] == "-norename"
	f, err := parser.ParseFile(fset, os.Args[1], nil, 0) // no comments
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Implicits: map[ast.Node]types.Object{}}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil), Error: func(error) {}}
	pkg, _ := conf.Check("main", fset, []*ast.File{f}, info)
	var objs []types.Object
	seen := map[types.Object]bool{}
	for id, o := range info.Defs {
		if norename || o == nil || o.Pkg() != pkg || keep[id.Name] || seen[o] {
			continue
		}
		seen[o] = true
		objs = append(objs, o)
	}
	sort.Slice(objs, func(i, j int) bool { return objs[i].Pos() < objs[j].Pos() })
	cnt := map[string]int{}
	newName := map[types.Object]string{}
	methName := map[string]string{} // methods (concrete and interface) renamed by name, so implementations still match
	for _, o := range objs {
		if fn, ok := o.(*types.Func); ok && fn.Type().(*types.Signature).Recv() != nil {
			if nn, ok := methName[o.Name()]; ok {
				newName[o] = nn
				continue
			}
			p := "m"
			if o.Exported() {
				p = "M"
			}
			cnt[p]++
			methName[o.Name()] = fmt.Sprintf("%s%d", p, cnt[p])
			newName[o] = methName[o.Name()]
			continue
		}
		p := "v"
		switch x := o.(type) {
		case *types.TypeName:
			p = "T"
		case *types.Func:
			if x.Type().(*types.Signature).Recv() != nil {
				p = "m"
			} else {
				p = "f"
			}
		case *types.Var:
			if x.IsField() {
				p = "a"
			}
		case *types.Const:
			p = "c"
		case *types.Label:
			p = "L"
		}
		if o.Exported() && p != "v" && p != "c" {
			p = string(bytes.ToUpper([]byte(p)))
			if p == "TT" {
				p = "T"
			}
		}
		cnt[p]++
		newName[o] = fmt.Sprintf("%s%d", p, cnt[p])
	}
	// embedded fields: the field object and the type share the identifier
	ast.Inspect(f, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		if o := info.Defs[id]; o != nil {
			if v, ok := o.(*types.Var); ok && v.Embedded() {
				if tn, ok := info.Uses[id]; ok {
					if nn, ok := newName[tn]; ok {
						id.Name = nn
					}
				}
				return true
			}
			if nn, ok := newName[o]; ok {
				id.Name = nn
			}
		} else if o := info.Uses[id]; o != nil {
			if nn, ok := newName[o]; ok {
				id.Name = nn
			}
		}
		return true
	})
	var buf bytes.Buffer
	format.Node(&buf, fset, f)
	os.Stdout.Write(buf.Bytes())
}
