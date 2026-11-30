// units: [A]-lite. Lists functions (non-test, outside excluded dirs) that contain a go statement and at least one
// concurrency operation (channel send/recv/select/close, Lock/RLock, Wait, Add) in the function or its goroutine
// literals. Output JSONL: {file, func, start, end, gos, ops}.
package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

type unit struct {
	File  string `json:"file"`
	Func  string `json:"func"`
	Start int    `json:"start"`
	End   int    `json:"end"`
	Gos   int    `json:"gos"`
	Ops   int    `json:"ops"`
}

func main() {
	root := os.Args[1]
	excl := strings.Split(os.Args[2], ",")
	enc := json.NewEncoder(os.Stdout)
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if info.IsDir() {
			for _, e := range excl {
				if e != "" && (rel == e || strings.HasPrefix(rel, e+"/")) {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, p, nil, 0)
		if err != nil {
			return nil
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			gos, ops := 0, 0
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.GoStmt:
					gos++
				case *ast.SendStmt, *ast.SelectStmt:
					ops++
				case *ast.UnaryExpr:
					if x.Op == token.ARROW {
						ops++
					}
				case *ast.CallExpr:
					if s, ok := x.Fun.(*ast.SelectorExpr); ok {
						switch s.Sel.Name {
						case "Lock", "RLock", "Wait", "Add", "Done":
							ops++
						}
					}
					if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "close" {
						ops++
					}
				}
				return true
			})
			if gos == 0 || ops == 0 {
				continue
			}
			name := fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) > 0 {
				t := fd.Recv.List[0].Type
				if st, ok := t.(*ast.StarExpr); ok {
					t = st.X
				}
				if id, ok := t.(*ast.Ident); ok {
					name = id.Name + "." + name
				}
			}
			enc.Encode(unit{rel, name, fs.Position(fd.Pos()).Line, fs.Position(fd.End()).Line, gos, ops})
		}
		return nil
	})
}
