package main

// [A]: blocking operations and primitive identities.

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"sort"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type Op struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // send recv close lock unlock rlock runlock wgadd wgdone wgwait condwait condsignal condbcast cancel
	Prim     string   `json:"prim"` // chan mutex rwmutex wg cond ctx
	Keys     []string `json:"keys"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Col      int      `json:"col"`
	Func     string   `json:"func"`
	Cap      int      `json:"cap"`       // channel capacity if known (-1 unknown)
	InSelect bool     `json:"in_select"` // a case of a select
	Default  bool     `json:"select_default"`
	Escapes  []string `json:"select_escapes,omitempty"` // keys of the other blocking cases of the select
	Deferred bool     `json:"deferred"`
	fn       *ssa.Function
	instr    ssa.Instruction
	sel      *ssa.Select
}

func (a *analysis) addOp(o *Op) {
	pos := a.prog.Fset.Position(o.instr.Pos())
	if !pos.IsValid() && o.fn != nil {
		pos = a.prog.Fset.Position(o.fn.Pos())
	}
	o.File, o.Line, o.Col = a.rel(pos.Filename), pos.Line, pos.Column
	o.Func = o.fn.String()
	o.ID = fmt.Sprintf("%s:%d:%d:%s", o.File, o.Line, o.Col, o.Kind)
	sort.Strings(o.Keys)
	a.ops = append(a.ops, o)
	a.byFunc[o.fn] = append(a.byFunc[o.fn], o)
	for _, k := range o.Keys {
		a.byKey[k] = append(a.byKey[k], o)
	}
}

func (a *analysis) collect() {
	for f := range a.inScope {
		for _, b := range f.Blocks {
			for _, ins := range b.Instrs {
				switch x := ins.(type) {
				case *ssa.Go:
					if g := goCallee(x.Call); g != nil {
						a.spawned[g] = append(a.spawned[g], x)
					}
				case *ssa.Send:
					a.addOp(&Op{Kind: "send", Prim: "chan", Keys: a.keys(x.Chan, 0), Cap: a.capOf(x.Chan), fn: f, instr: x})
				case *ssa.UnOp:
					if x.Op == token.ARROW {
						k, prim := a.recvKeys(x.X)
						a.addOp(&Op{Kind: "recv", Prim: prim, Keys: k, Cap: a.capOf(x.X), fn: f, instr: x})
					}
				case *ssa.Select:
					var all [][]string
					for _, st := range x.States {
						if st.Dir == types.SendOnly {
							all = append(all, a.keys(st.Chan, 0))
						} else {
							k, _ := a.recvKeys(st.Chan)
							all = append(all, k)
						}
					}
					for i, st := range x.States {
						var esc []string
						for j := range x.States {
							if j != i {
								esc = append(esc, all[j]...)
							}
						}
						kind, prim := "send", "chan"
						if st.Dir != types.SendOnly {
							kind = "recv"
							_, prim = a.recvKeys(st.Chan)
						}
						o := &Op{Kind: kind, Prim: prim, Keys: all[i], Cap: a.capOf(st.Chan), InSelect: true, Default: !x.Blocking,
							Escapes: esc, fn: f, instr: x, sel: x}
						a.addOp(o)
					}
				case *ssa.Call:
					a.callOp(f, x, x.Common(), false)
				case *ssa.Defer:
					a.callOp(f, x, x.Common(), true)
				}
			}
		}
	}
}

func goCallee(c ssa.CallCommon) *ssa.Function {
	if f := c.StaticCallee(); f != nil {
		return f
	}
	if mc, ok := c.Value.(*ssa.MakeClosure); ok {
		return mc.Fn.(*ssa.Function)
	}
	return nil
}

var syncMethods = map[string][2]string{
	"(*sync.Mutex).Lock": {"lock", "mutex"}, "(*sync.Mutex).Unlock": {"unlock", "mutex"},
	"(*sync.RWMutex).Lock": {"lock", "rwmutex"}, "(*sync.RWMutex).Unlock": {"unlock", "rwmutex"},
	"(*sync.RWMutex).RLock": {"rlock", "rwmutex"}, "(*sync.RWMutex).RUnlock": {"runlock", "rwmutex"},
	"(*sync.WaitGroup).Add": {"wgadd", "wg"}, "(*sync.WaitGroup).Done": {"wgdone", "wg"}, "(*sync.WaitGroup).Wait": {"wgwait", "wg"},
	"(*sync.Cond).Wait": {"condwait", "cond"}, "(*sync.Cond).Signal": {"condsignal", "cond"}, "(*sync.Cond).Broadcast": {"condbcast", "cond"},
}

func (a *analysis) callOp(f *ssa.Function, ins ssa.Instruction, c *ssa.CallCommon, deferred bool) {
	if b, ok := c.Value.(*ssa.Builtin); ok && b.Name() == "close" && len(c.Args) == 1 {
		a.addOp(&Op{Kind: "close", Prim: "chan", Keys: a.keys(c.Args[0], 0), Cap: -1, fn: f, instr: ins, Deferred: deferred})
		return
	}
	if cal := c.StaticCallee(); cal != nil {
		if m, ok := syncMethods[cal.String()]; ok && len(c.Args) > 0 {
			a.addOp(&Op{Kind: m[0], Prim: m[1], Keys: a.keys(c.Args[0], 0), Cap: -1, fn: f, instr: ins, Deferred: deferred})
			return
		}
	}
	// cancel functions from context.With*
	for _, k := range a.keys(c.Value, 0) {
		if strings.HasPrefix(k, "cancel@") {
			a.addOp(&Op{Kind: "cancel", Prim: "ctx", Keys: []string{"ctx@" + strings.TrimPrefix(k, "cancel@")}, Cap: -1, fn: f, instr: ins, Deferred: deferred})
			return
		}
	}
}

// recvKeys: a receive from ctx.Done() is a context wait; otherwise a channel receive.
func (a *analysis) recvKeys(ch ssa.Value) ([]string, string) {
	if c, ok := ch.(*ssa.Call); ok {
		cc := c.Common()
		if cc.IsInvoke() && cc.Method.Name() == "Done" && isContext(cc.Value.Type()) {
			return a.ctxKeys(cc.Value, 0), "ctx"
		}
		if f := cc.StaticCallee(); f != nil && f.Name() == "Done" && len(cc.Args) == 1 && isContext(cc.Args[0].Type()) {
			return a.ctxKeys(cc.Args[0], 0), "ctx"
		}
	}
	return a.keys(ch, 0), "chan"
}

func isContext(t types.Type) bool {
	return strings.HasSuffix(t.String(), "context.Context")
}

// ctxKeys: identity of a context value: ctx@<pos of the With* call>, ctxbg (Background/TODO: never done), or keys.
func (a *analysis) ctxKeys(v ssa.Value, depth int) []string {
	if depth > 4 {
		return []string{"?"}
	}
	switch x := v.(type) {
	case *ssa.Extract:
		if c, ok := x.Tuple.(*ssa.Call); ok {
			if f := c.Common().StaticCallee(); f != nil && f.Pkg != nil && f.Pkg.Pkg.Path() == "context" && strings.HasPrefix(f.Name(), "With") {
				return []string{"ctx@" + a.posKey(c.Pos())}
			}
		}
	case *ssa.Call:
		if f := x.Common().StaticCallee(); f != nil && f.Pkg != nil && f.Pkg.Pkg.Path() == "context" {
			if f.Name() == "Background" || f.Name() == "TODO" {
				return []string{"ctxbg"}
			}
			if f.Name() == "WithValue" && len(x.Common().Args) > 0 {
				return a.ctxKeys(x.Common().Args[0], depth+1)
			}
		}
	case *ssa.MakeInterface:
		return a.ctxKeys(x.X, depth+1)
	case *ssa.ChangeInterface:
		return a.ctxKeys(x.X, depth+1)
	}
	return a.keysD(v, depth+1)
}

func (a *analysis) posKey(p token.Pos) string {
	pos := a.prog.Fset.Position(p)
	return fmt.Sprintf("%s:%d:%d", a.rel(pos.Filename), pos.Line, pos.Column)
}

func (a *analysis) capOf(ch ssa.Value) int {
	c := -1
	for _, mk := range a.makes(ch, 0, map[ssa.Value]bool{}) {
		k, ok := mk.Size.(*ssa.Const)
		if !ok {
			return -1
		}
		n, _ := constant.Int64Val(constant.ToInt(k.Value))
		if c == -1 || int(n) < c {
			c = int(n)
		}
	}
	return c
}

// makes: MakeChan sites a channel value may come from (local flow only).
func (a *analysis) makes(v ssa.Value, depth int, seen map[ssa.Value]bool) []*ssa.MakeChan {
	if depth > 6 || seen[v] {
		return nil
	}
	seen[v] = true
	switch x := v.(type) {
	case *ssa.MakeChan:
		return []*ssa.MakeChan{x}
	case *ssa.Phi:
		var r []*ssa.MakeChan
		for _, e := range x.Edges {
			r = append(r, a.makes(e, depth+1, seen)...)
		}
		return r
	case *ssa.ChangeType:
		return a.makes(x.X, depth+1, seen)
	case *ssa.UnOp:
		if x.Op == token.MUL {
			var r []*ssa.MakeChan
			for _, s := range a.storesTo(x.X) {
				r = append(r, a.makes(s, depth+1, seen)...)
			}
			return r
		}
	case *ssa.FreeVar:
		for _, b := range a.bindings(x) {
			if r := a.makes(b, depth+1, seen); r != nil {
				return r
			}
		}
	case *ssa.Parameter:
		var r []*ssa.MakeChan
		for _, arg := range a.argsFor(x) {
			r = append(r, a.makes(arg, depth+1, seen)...)
		}
		return r
	}
	return nil
}

func (a *analysis) keys(v ssa.Value, depth int) []string { return a.keysD(v, depth) }

// keysD: abstract identity of a primitive value (field-based for struct fields, allocation-site otherwise).
func (a *analysis) keysD(v ssa.Value, depth int) []string {
	if depth > 5 {
		return []string{"?"}
	}
	set := map[string]bool{}
	add := func(ks ...string) {
		for _, k := range ks {
			set[k] = true
		}
	}
	switch x := v.(type) {
	case *ssa.MakeChan:
		add("chan@" + a.posKey(x.Pos()))
	case *ssa.Alloc:
		add("alloc@" + a.posKey(x.Pos()))
	case *ssa.FieldAddr:
		fk := fieldKey(x.X.Type(), x.Field)
		add(fk)
		if depth < 3 {
			for _, sv := range a.fieldStores()[fk] {
				for _, k := range a.keysD(sv, depth+2) {
					if strings.HasPrefix(k, "chan@") || strings.HasPrefix(k, "ctx@") || strings.HasPrefix(k, "cancel@") || k == "ctxbg" {
						add(k)
					}
				}
			}
		}
	case *ssa.Field:
		add(fieldKey(x.X.Type(), x.Field))
	case *ssa.Global:
		add("global:" + x.RelString(nil))
	case *ssa.UnOp:
		if x.Op == token.MUL {
			switch y := x.X.(type) {
			case *ssa.FieldAddr, *ssa.Global:
				add(a.keysD(y, depth+1)...)
			default:
				var st []ssa.Value
				for _, cell := range a.cells(x.X, 0) {
					st = append(st, a.storesTo(cell)...)
				}
				for _, s := range st {
					add(a.keysD(s, depth+1)...)
				}
				if len(st) == 0 {
					add(a.keysD(x.X, depth+1)...)
				}
			}
		} else {
			add(a.keysD(x.X, depth+1)...)
		}
	case *ssa.Phi:
		for _, e := range x.Edges {
			add(a.keysD(e, depth+1)...)
		}
	case *ssa.ChangeType:
		add(a.keysD(x.X, depth+1)...)
	case *ssa.MakeInterface:
		add(a.keysD(x.X, depth+1)...)
	case *ssa.ChangeInterface:
		add(a.keysD(x.X, depth+1)...)
	case *ssa.TypeAssert:
		add(a.keysD(x.X, depth+1)...)
	case *ssa.Convert:
		add(a.keysD(x.X, depth+1)...)
	case *ssa.IndexAddr:
		for _, k := range a.keysD(x.X, depth+1) {
			add("elem:" + k)
		}
	case *ssa.Index:
		for _, k := range a.keysD(x.X, depth+1) {
			add("elem:" + k)
		}
	case *ssa.Lookup:
		for _, k := range a.keysD(x.X, depth+1) {
			add("elem:" + k)
		}
	case *ssa.Slice:
		add(a.keysD(x.X, depth+1)...)
	case *ssa.FreeVar:
		bs := a.bindings(x)
		for _, b := range bs {
			add(a.keysD(b, depth+1)...)
		}
		if len(bs) == 0 {
			add("free:" + x.Parent().String() + "#" + x.Name())
		}
	case *ssa.Parameter:
		args := a.argsFor(x)
		for _, arg := range args {
			add(a.keysD(arg, depth+1)...)
		}
		if len(args) == 0 {
			if t := derefNamed(x.Type()); t != "" {
				add("type:" + t) // unknown caller: identify by type
			} else {
				add("param:" + x.Parent().String() + "#" + x.Name())
			}
		}
	case *ssa.Extract:
		if c, ok := x.Tuple.(*ssa.Call); ok {
			if f := c.Common().StaticCallee(); f != nil && f.Pkg != nil && f.Pkg.Pkg.Path() == "context" && strings.HasPrefix(f.Name(), "With") {
				if x.Index == 1 {
					add("cancel@" + a.posKey(c.Pos()))
				} else {
					add("ctx@" + a.posKey(c.Pos()))
				}
				break
			}
			add(a.retKeys(c, x.Index, depth)...)
		}
	case *ssa.Call:
		add(a.retKeys(x, 0, depth)...)
	case *ssa.MakeClosure:
		add("closure:" + x.Fn.(*ssa.Function).String())
	case *ssa.Function:
		add("func:" + x.String())
	case *ssa.Const:
		if x.IsNil() {
			add("nil")
		} else {
			add("const")
		}
	default:
		add("val:" + a.posKey(v.Pos()) + ":" + v.Name())
	}
	if len(set) > 1 {
		delete(set, "nil") // a nil alternative (e.g. a nil-receiver guard) does not change the identity
	}
	var r []string
	for k := range set {
		r = append(r, k)
	}
	sort.Strings(r)
	return r
}

func fieldKey(t types.Type, i int) string {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return "field:?"
	}
	name := types.TypeString(t, func(p *types.Package) string { return p.Name() })
	return "field:" + name + "." + st.Field(i).Name()
}

func derefNamed(t types.Type) string {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	if n, ok := t.(*types.Named); ok {
		if n.Obj().Pkg() == nil {
			return "" // predeclared (error)
		}
		switch n.Obj().Pkg().Path() {
		case "sync":
			return "" // a bare *sync.Mutex parameter: identify by caller only
		}
		return n.String()
	}
	return ""
}

// retKeys: keys of the values a static in-scope callee returns at index i.
func (a *analysis) retKeys(c *ssa.Call, i, depth int) []string {
	f := c.Common().StaticCallee()
	if f == nil || !a.inScope[f] {
		return []string{fmt.Sprintf("ret:%v#%d", c.Common().Value, i)}
	}
	set := map[string]bool{}
	for _, b := range f.Blocks {
		if r, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok && i < len(r.Results) {
			for _, k := range a.keysD(r.Results[i], depth+1) {
				set[k] = true
			}
		}
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	return out
}

func (a *analysis) storesTo(addr ssa.Value) []ssa.Value {
	var r []ssa.Value
	refs := addr.Referrers()
	if refs == nil {
		return nil
	}
	for _, u := range *refs {
		if s, ok := u.(*ssa.Store); ok && s.Addr == addr {
			r = append(r, s.Val)
		}
	}
	return r
}

func (a *analysis) bindings(fv *ssa.FreeVar) []ssa.Value {
	fn := fv.Parent()
	idx := -1
	for i, x := range fn.FreeVars {
		if x == fv {
			idx = i
		}
	}
	var r []ssa.Value
	if idx < 0 || fn.Parent() == nil {
		return nil
	}
	for _, b := range fn.Parent().Blocks {
		for _, ins := range b.Instrs {
			if mc, ok := ins.(*ssa.MakeClosure); ok && mc.Fn == fn && idx < len(mc.Bindings) {
				r = append(r, mc.Bindings[idx])
			}
		}
	}
	return r
}

func (a *analysis) argsFor(p *ssa.Parameter) []ssa.Value {
	fn := p.Parent()
	idx := -1
	for i, x := range fn.Params {
		if x == p {
			idx = i
		}
	}
	n := a.cg.Nodes[fn]
	if n == nil || idx < 0 {
		return nil
	}
	var r []ssa.Value
	for _, e := range n.In {
		cc := e.Site.Common()
		args := cc.Args
		if cc.Signature().Recv() != nil && !cc.IsInvoke() && fn.Signature.Recv() != nil {
			// static method call: receiver is Args[0], params follow — fn.Params includes the receiver too
		}
		if cc.IsInvoke() {
			args = append([]ssa.Value{cc.Value}, cc.Args...)
		}
		if idx < len(args) {
			r = append(r, args[idx])
		}
		if len(r) > 8 {
			break
		}
	}
	return r
}


// cells: the variable cells (Allocs) a pointer value may denote: an Alloc itself, or the Alloc a closure captured.
func (a *analysis) cells(v ssa.Value, depth int) []ssa.Value {
	if depth > 4 {
		return nil
	}
	switch x := v.(type) {
	case *ssa.Alloc:
		return []ssa.Value{x}
	case *ssa.FreeVar:
		var r []ssa.Value
		for _, b := range a.bindings(x) {
			r = append(r, a.cells(b, depth+1)...)
		}
		return r
	case *ssa.Parameter:
		var r []ssa.Value
		for _, arg := range a.argsFor(x) {
			r = append(r, a.cells(arg, depth+1)...)
		}
		return r
	}
	return []ssa.Value{v}
}

var fsIndex map[string][]ssa.Value

// fieldStores: values stored into each field (by field key) anywhere in scope.
func (a *analysis) fieldStores() map[string][]ssa.Value {
	if fsIndex != nil {
		return fsIndex
	}
	fsIndex = map[string][]ssa.Value{}
	for f := range a.inScope {
		for _, b := range f.Blocks {
			for _, ins := range b.Instrs {
				if st, ok := ins.(*ssa.Store); ok {
					if fa, ok := st.Addr.(*ssa.FieldAddr); ok {
						fk := fieldKey(fa.X.Type(), fa.Field)
						fsIndex[fk] = append(fsIndex[fk], st.Val)
					}
				}
			}
		}
	}
	return fsIndex
}

// escapes: a locally made channel that is sent over a channel, stored in a map/slice/interface, or passed to an
// out-of-scope function: its partners may be invisible.
func (a *analysis) escapes(mk *ssa.MakeChan) bool {
	seen := map[ssa.Value]bool{}
	var visit func(v ssa.Value) bool
	visit = func(v ssa.Value) bool {
		if seen[v] {
			return false
		}
		seen[v] = true
		refs := v.Referrers()
		if refs == nil {
			return false
		}
		for _, u := range *refs {
			switch x := u.(type) {
			case *ssa.Send:
				if x.X == v {
					return true
				}
			case *ssa.MakeInterface, *ssa.ChangeType, *ssa.Phi:
				if visit(x.(ssa.Value)) {
					return true
				}
			case *ssa.Store:
				if x.Val == v {
					switch x.Addr.(type) {
					case *ssa.IndexAddr:
						return true
					}
				}
			case *ssa.MapUpdate:
				return true
			case ssa.CallInstruction:
				c := x.Common()
				if f := c.StaticCallee(); f == nil || !a.inScope[f] {
					if b, ok := c.Value.(*ssa.Builtin); ok && (b.Name() == "close" || b.Name() == "len" || b.Name() == "cap") {
						continue
					}
					return true
				}
			}
		}
		return false
	}
	return visit(mk)
}
