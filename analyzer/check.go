package main

// [C]: obligation checks.

import (
	"fmt"
	"sort"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type Finding struct {
	Op       string   `json:"op"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Func     string   `json:"func"`
	Kind     string   `json:"kind"`
	Prim     string   `json:"prim"`
	Keys     []string `json:"keys"`
	Pattern  string   `json:"pattern"`
	Verdict  string   `json:"verdict"` // bug | safe | unknown
	Reason   string   `json:"reason"`
	Evidence []string `json:"evidence,omitempty"`
}

func (a *analysis) report(o *Op, pattern, verdict, reason string, ev ...string) {
	a.finds = append(a.finds, &Finding{Op: o.ID, File: o.File, Line: o.Line, Func: o.Func, Kind: o.Kind, Prim: o.Prim,
		Keys: o.Keys, Pattern: pattern, Verdict: verdict, Reason: reason, Evidence: ev})
}

// ---------------------------------------------------------------- summaries

// summarise: per function, the "kind|key" operations it may perform, itself or through (non-go) calls, depth 4.
func isStaticSite(site ssa.CallInstruction) bool {
	c := site.Common()
	if c.StaticCallee() != nil {
		return true
	}
	_, mc := c.Value.(*ssa.MakeClosure)
	return mc
}

// summariseStatic: like summarise, but only through statically resolved calls (used by the lock checks).
func (a *analysis) summariseStatic() {
	a.summS = map[*ssa.Function]map[string]bool{}
	var visit func(f *ssa.Function, depth int, seen map[*ssa.Function]bool) map[string]bool
	visit = func(f *ssa.Function, depth int, seen map[*ssa.Function]bool) map[string]bool {
		if s, ok := a.summS[f]; ok && depth > 0 {
			return s
		}
		s := map[string]bool{}
		if seen[f] || depth > 4 || !a.inScope[f] {
			return s
		}
		seen[f] = true
		for _, o := range a.byFunc[f] {
			for _, k := range o.Keys {
				s[o.Kind+"|"+k] = true
			}
		}
		if n := a.cg.Nodes[f]; n != nil {
			for _, e := range n.Out {
				if _, isGo := e.Site.(*ssa.Go); isGo || !isStaticSite(e.Site) {
					continue
				}
				for k := range visit(e.Callee.Func, depth+1, seen) {
					s[k] = true
				}
			}
		}
		if depth == 0 {
			a.summS[f] = s
		}
		return s
	}
	for f := range a.inScope {
		visit(f, 0, map[*ssa.Function]bool{})
	}
}

// calleeDoesStatic: like calleeDoes, only through a statically resolved call site.
func (a *analysis) calleeDoesStatic(site ssa.CallInstruction, need map[string]bool) bool {
	if _, isGo := site.(*ssa.Go); isGo || !isStaticSite(site) {
		return false
	}
	n := a.cg.Nodes[site.Parent()]
	if n == nil {
		return false
	}
	for _, e := range n.Out {
		if e.Site != site {
			continue
		}
		for k := range need {
			if a.summS[e.Callee.Func][k] {
				return true
			}
		}
	}
	return false
}

func (a *analysis) summarise() {
	a.summariseStatic()
	a.summ = map[*ssa.Function]map[string]bool{}
	var visit func(f *ssa.Function, depth int, seen map[*ssa.Function]bool) map[string]bool
	visit = func(f *ssa.Function, depth int, seen map[*ssa.Function]bool) map[string]bool {
		if s, ok := a.summ[f]; ok {
			return s
		}
		s := map[string]bool{}
		if seen[f] || depth > 4 || !a.inScope[f] {
			return s
		}
		seen[f] = true
		for _, o := range a.byFunc[f] {
			for _, k := range o.Keys {
				s[o.Kind+"|"+k] = true
			}
		}
		if n := a.cg.Nodes[f]; n != nil {
			for _, e := range n.Out {
				if _, isGo := e.Site.(*ssa.Go); isGo {
					continue
				}
				for k := range visit(e.Callee.Func, depth+1, seen) {
					s[k] = true
				}
			}
		}
		if depth == 0 {
			a.summ[f] = s
		}
		return s
	}
	for f := range a.inScope {
		visit(f, 0, map[*ssa.Function]bool{})
	}
}

// calleeDoesAny: like calleeDoes but also for defer sites.
func (a *analysis) calleeDoesAny(site ssa.CallInstruction, need map[string]bool) bool {
	n := a.cg.Nodes[site.Parent()]
	if n == nil {
		return false
	}
	for _, e := range n.Out {
		if e.Site == site {
			for k := range need {
				if a.summ[e.Callee.Func][k] {
					return true
				}
			}
		}
	}
	return false
}

func (a *analysis) calleeDoes(site ssa.CallInstruction, need map[string]bool) bool {
	if _, isGo := site.(*ssa.Go); isGo {
		return false
	}
	n := a.cg.Nodes[site.Parent()]
	if n == nil {
		return false
	}
	for _, e := range n.Out {
		if e.Site != site {
			continue
		}
		for k := range need {
			if a.summ[e.Callee.Func][k] {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------- locks held (must)

func (a *analysis) lockDataflow() {
	a.held = map[ssa.Instruction][]string{}
	opAt := map[ssa.Instruction][]*Op{}
	for _, o := range a.ops {
		opAt[o.instr] = append(opAt[o.instr], o)
	}
	for f := range a.inScope {
		in := map[*ssa.BasicBlock]map[string]bool{}
		in[f.Blocks[0]] = map[string]bool{}
		work := []*ssa.BasicBlock{f.Blocks[0]}
		for len(work) > 0 {
			b := work[0]
			work = work[1:]
			cur := copySet(in[b])
			for _, ins := range b.Instrs {
				a.held[ins] = keysOf(cur)
				for _, o := range opAt[ins] {
					if o.Deferred || len(o.Keys) != 1 {
						continue
					}
					k := o.Keys[0]
					switch o.Kind {
					case "lock":
						cur["W:"+k] = true
					case "rlock":
						cur["R:"+k] = true
					case "unlock":
						delete(cur, "W:"+k)
					case "runlock":
						delete(cur, "R:"+k)
					case "condwait":
						// Wait releases and re-acquires its locker: held set unchanged after
					}
				}
				if _, isDefer := ins.(*ssa.Defer); isDefer {
					continue // deferred calls run at return, they do not release here
				}
				if c, ok := ins.(ssa.CallInstruction); ok {
					for k := range cur {
						key := k[2:]
						kind := map[byte]string{'W': "unlock", 'R': "runlock"}[k[0]]
						acq := map[byte]string{'W': "lock", 'R': "rlock"}[k[0]]
						// a callee releases the caller's lock only if it unlocks without acquiring (net release)
						if a.calleeDoesStatic(c, map[string]bool{kind + "|" + key: true}) && !a.calleeDoesStatic(c, map[string]bool{acq + "|" + key: true}) {
							delete(cur, k)
						}
					}
				}
			}
			for _, s := range b.Succs {
				if old, ok := in[s]; !ok {
					in[s] = copySet(cur)
					work = append(work, s)
				} else {
					n := intersect(old, cur)
					if len(n) != len(old) {
						in[s] = n
						work = append(work, s)
					}
				}
			}
		}
	}
}

func copySet(m map[string]bool) map[string]bool {
	r := map[string]bool{}
	for k, v := range m {
		r[k] = v
	}
	return r
}
func intersect(a, b map[string]bool) map[string]bool {
	r := map[string]bool{}
	for k := range a {
		if b[k] {
			r[k] = true
		}
	}
	return r
}
func keysOf(m map[string]bool) []string {
	var r []string
	for k := range m {
		r = append(r, k)
	}
	sort.Strings(r)
	return r
}

// ---------------------------------------------------------------- paths

// skippable: can f run from its entry (or from just after `start`) to a return without executing an instruction for
// which avoid() holds? Panicking paths do not count as exits. Returns the exit position as evidence.
func (a *analysis) skippable(f *ssa.Function, start ssa.Instruction, avoid func(ssa.Instruction) bool) (bool, string) {
	type item struct {
		b   *ssa.BasicBlock
		idx int
	}
	var q []item
	if start != nil {
		b := start.Block()
		for i, ins := range b.Instrs {
			if ins == start {
				q = append(q, item{b, i + 1})
			}
		}
	} else {
		q = append(q, item{f.Blocks[0], 0})
	}
	seen := map[*ssa.BasicBlock]bool{}
	for len(q) > 0 {
		it := q[0]
		q = q[1:]
		blocked := false
		for _, ins := range it.b.Instrs[it.idx:] {
			if avoid(ins) {
				blocked = true
				break
			}
			switch ins.(type) {
			case *ssa.Return:
				return true, a.posKey(ins.Pos())
			case *ssa.Panic:
				blocked = true
			}
			if blocked {
				break
			}
		}
		if blocked {
			continue
		}
		for _, s := range it.b.Succs {
			if !seen[s] {
				seen[s] = true
				q = append(q, item{s, 0})
			}
		}
	}
	return false, ""
}

// partnerAvoid: instructions in f that perform one of the needed kind|key operations, directly or via a call.
func (a *analysis) partnerAvoid(f *ssa.Function, need map[string]bool) func(ssa.Instruction) bool {
	direct := map[ssa.Instruction]bool{}
	for _, o := range a.byFunc[f] {
		for _, k := range o.Keys {
			if need[o.Kind+"|"+k] {
				direct[o.instr] = true
			}
		}
	}
	return func(ins ssa.Instruction) bool {
		if direct[ins] {
			return true
		}
		if c, ok := ins.(ssa.CallInstruction); ok {
			return a.calleeDoes(c, need)
		}
		return false
	}
}

func hasDeferred(a *analysis, f *ssa.Function, need map[string]bool) bool {
	for _, b := range f.Blocks {
		for _, ins := range b.Instrs {
			if d, ok := ins.(*ssa.Defer); ok && a.calleeDoesAny(d, need) {
				return true
			}
		}
	}
	for _, o := range a.byFunc[f] {
		if o.Deferred {
			for _, k := range o.Keys {
				if need[o.Kind+"|"+k] {
					return true
				}
			}
		}
	}
	return false
}

func resolved(keys []string) bool {
	if len(keys) == 0 {
		return false
	}
	for _, k := range keys {
		if k == "?" || strings.HasPrefix(k, "val:") || strings.HasPrefix(k, "param:") || strings.HasPrefix(k, "ret:") || strings.HasPrefix(k, "free:") {
			return false
		}
	}
	return true
}

// obligation: for a blocking op with keys K and partner kinds, is some partner guaranteed? Returns verdict, reason, evidence.
func (a *analysis) obligation(o *Op, partnerKinds []string) (string, string, []string) {
	if !resolved(o.Keys) {
		return "unknown", "primitive identity unresolved", nil
	}
	need := map[string]bool{}
	for _, k := range o.Keys {
		for _, pk := range partnerKinds {
			need[pk+"|"+k] = true
		}
	}
	funcs := map[*ssa.Function]bool{}
	var pos []string
	reach := a.reachable()
	for _, k := range o.Keys {
		for _, p := range a.byKey[k] {
			for _, pk := range partnerKinds {
				if p.Kind == pk && p != o && reach[p.fn] {
					funcs[p.fn] = true
					pos = append(pos, fmt.Sprintf("%s:%d", p.File, p.Line))
				}
			}
		}
	}
	if len(funcs) == 0 {
		if why := a.mayHaveHiddenPartner(o); why != "" {
			return "unknown", "no visible partner, but " + why, nil
		}
		return "bug", "no partner operation (" + strings.Join(partnerKinds, "/") + ") on this primitive", nil
	}
	var skips []string
	corr := false
	var flist []*ssa.Function
	for f := range funcs {
		flist = append(flist, f)
	}
	sort.Slice(flist, func(i, j int) bool { return flist[i].String() < flist[j].String() })
	for _, f := range flist {
		if hasDeferred(a, f, need) {
			return "safe", "a partner is deferred in " + f.Name(), pos
		}
		sk, ev := a.skippable(f, nil, a.partnerAvoid(f, need))
		if !sk {
			return "safe", "partner on every path of " + f.Name(), pos
		}
		if o.Kind == "wgwait" {
			// Add and Done correlated by the same condition (if s.StartTask() { ...; s.FinishTask() })
			adders := map[string]bool{}
			for _, k := range o.Keys {
				adders["wgadd|"+k] = true
			}
			pa, aa := a.partnerAvoid(f, need), a.partnerAvoid(f, adders)
			if sk2, _ := a.skippable(f, nil, func(i ssa.Instruction) bool { return pa(i) || aa(i) }); !sk2 {
				corr = true
			}
		}
		skips = append(skips, f.Name()+" exits at "+ev+" without a partner")
	}
	sort.Strings(skips)
	if corr {
		return "unknown", "Done is skipped only on paths that also pass an Add call (correlated)", append(pos, skips...)
	}
	return "bug", "every partner function can exit without the partner operation", append(pos, skips...)
}

// ---------------------------------------------------------------- patterns

func (a *analysis) escapeFires(o *Op) bool {
	for _, k := range o.Escapes {
		switch {
		case k == "ctxbg":
			continue
		case strings.HasPrefix(k, "ret:"), strings.HasPrefix(k, "?"), strings.HasPrefix(k, "val:"):
			return true // time.After, unknown channels: assume they can fire
		case strings.HasPrefix(k, "ctx@"):
			if len(a.byKey[k]) > 0 {
				for _, p := range a.byKey[k] {
					if p.Kind == "cancel" {
						return true
					}
				}
			}
			return true // derived context: parent cancellation possible
		default:
			for _, p := range a.byKey[k] {
				if p.Kind == "close" || p.Kind == "send" || p.Kind == "recv" {
					return true
				}
			}
		}
	}
	return false
}

func (a *analysis) check() {
	edges := map[[2]string][]*Op{}
	for _, o := range a.ops {
		h := a.held[o.instr]
		switch {
		case o.Prim == "chan" && (o.Kind == "send" || o.Kind == "recv"):
			if o.Default {
				a.report(o, "chan", "safe", "select with default")
				continue
			}
			if o.InSelect && a.escapeFires(o) {
				a.report(o, "chan", "safe", "another select case can proceed")
				continue
			}
			if o.Kind == "send" && o.Cap > 0 {
				// sound only if the buffer can hold every send: all sends on this channel outside loops, count <= cap
				// (fixed 2026-11-25 after the etcd endpoints_impl.go:169 witness: a cap-1 channel with a send in a loop)
				n, loop := 0, false
				for _, k := range o.Keys {
					for _, p := range a.byKey[k] {
						if p.Kind == "send" {
							n++
							if inLoop(p.instr) {
								loop = true
							}
						}
					}
				}
				if !loop && n <= o.Cap {
					a.report(o, "chan", "safe", fmt.Sprintf("buffered channel (cap %d, at most %d sends)", o.Cap, n))
					continue
				}
			}
			pk := []string{"recv"}
			if o.Kind == "recv" {
				pk = []string{"send", "close"}
			}
			v, r, ev := a.obligation(o, pk)
			a.report(o, "chan-partner", v, r, ev...)
			if len(h) > 0 && v != "bug" {
				a.checkLockHeld(o, h, pk)
			}
		case o.Prim == "ctx" && o.Kind == "recv":
			if o.Default || (o.InSelect && a.escapeFires(o)) {
				a.report(o, "ctx", "safe", "another select case can proceed")
				continue
			}
			if len(o.Keys) == 1 && o.Keys[0] == "ctxbg" {
				a.report(o, "ctx-never-done", "bug", "Done() of context.Background/TODO is never closed")
				continue
			}
			v, r, ev := a.obligation(o, []string{"cancel"})
			a.report(o, "ctx-cancel", v, r, ev...)
		case (o.Kind == "lock" || o.Kind == "rlock") && !o.Deferred && len(o.Keys) == 1:
			k := o.Keys[0]
			for _, hk := range h {
				if hk[2:] == k {
					switch {
					case o.Kind == "lock":
						a.report(o, "double-lock", "bug", "lock acquired while already held ("+hk[:1]+") on this path")
					case hk[0] == 'W':
						a.report(o, "double-lock", "bug", "RLock while the write lock is held")
					default:
						a.report(o, "rwr", "bug", "recursive RLock (deadlocks with a pending writer)")
					}
				} else {
					edges[[2]string{hk[2:], k}] = append(edges[[2]string{hk[2:], k}], o)
				}
			}
			a.checkMissingUnlock(o)
		case o.Kind == "wgwait":
			v, r, ev := a.obligation(o, []string{"wgdone"})
			a.report(o, "wg", v, r, ev...)
		case o.Kind == "condwait":
			v, r, ev := a.obligation(o, []string{"condsignal", "condbcast"})
			a.report(o, "cond", v, r, ev...)
		}
	}
	// calls made while holding a lock that (transitively) acquire the same lock, or another one (lock order edges)
	for f := range a.inScope {
		for _, b := range f.Blocks {
			for _, ins := range b.Instrs {
				c, ok := ins.(ssa.CallInstruction)
				if !ok {
					continue
				}
				if _, isDefer := ins.(*ssa.Defer); isDefer {
					continue
				}
				if !isStaticSite(c) {
					continue
				}
				for _, hk := range a.held[ins] {
					k := hk[2:]
					// lock-order edges through the call: k -> every other lock the callee acquires
					if n := a.cg.Nodes[f]; n != nil {
						for _, e := range n.Out {
							if e.Site != c {
								continue
							}
							for sk := range a.summS[e.Callee.Func] {
								if strings.HasPrefix(sk, "lock|") || strings.HasPrefix(sk, "rlock|") {
									k2 := sk[strings.Index(sk, "|")+1:]
									if k2 != k && !strings.HasPrefix(k2, "?") {
										co := &Op{Kind: "call-order", Prim: "mutex", Keys: []string{k2}, fn: f, instr: ins, Cap: -1}
										co.ID = a.posKey(ins.Pos()) + ":call-order"
										pos := a.prog.Fset.Position(ins.Pos())
										co.File, co.Line, co.Func = a.rel(pos.Filename), pos.Line, f.String()
										edges[[2]string{k, k2}] = append(edges[[2]string{k, k2}], co)
									}
								}
							}
						}
					}
					rl := hk[0] == 'R' && a.calleeDoesStatic(c, map[string]bool{"rlock|" + k: true})
					if rl {
						o := &Op{Kind: "call-rlock", Prim: "rwmutex", Keys: []string{k}, fn: f, instr: ins, Cap: -1}
						a.addOp(o)
						var ev []string
						for _, p := range a.byKey[k] {
							if p.Kind == "rlock" && p.fn != f {
								ev = append(ev, fmt.Sprintf("%s:%d", p.File, p.Line))
							}
						}
						a.report(o, "rwr", "bug", "call re-acquires a read lock already held (deadlocks with a pending writer)", ev...)
					}
					if a.calleeDoesStatic(c, map[string]bool{"lock|" + k: true}) {
						o := &Op{Kind: "call-lock", Prim: "mutex", Keys: []string{k}, fn: f, instr: ins, Cap: -1}
						a.addOp(o)
						var ev []string
						for _, p := range a.byKey[k] {
							if p.Kind == "lock" && p.fn != f {
								ev = append(ev, fmt.Sprintf("%s:%d", p.File, p.Line))
							}
						}
						a.report(o, "double-lock", "bug", "call acquires a lock already held by the caller", ev...)
					}
				}
			}
		}
	}
	// AB-BA: k1 -> k2 and k2 -> k1
	for e, os := range edges {
		if rev, ok := edges[[2]string{e[1], e[0]}]; ok && e[0] < e[1] {
			var ev []string
			for _, k := range []string{e[0], e[1]} {
				for _, p := range a.byKey[k] {
					if p.Kind == "lock" || p.Kind == "rlock" {
						ev = append(ev, fmt.Sprintf("%s:%d", p.File, p.Line))
					}
				}
			}
			first := func(xs []*Op) *Op {
				sort.Slice(xs, func(i, j int) bool { return xs[i].ID < xs[j].ID })
				return xs[0]
			}
			o1, o2 := first(os), first(rev)
			a.report(o1, "ab-ba", "bug", fmt.Sprintf("lock order %s -> %s here; reversed at %s:%d", e[0], e[1], o2.File, o2.Line), ev...)
		}
	}
}

// checkMissingUnlock: a function that unlocks k on some paths after this lock but can return holding it.
func (a *analysis) checkMissingUnlock(o *Op) {
	k := o.Keys[0]
	ul := "unlock"
	if o.Kind == "rlock" {
		ul = "runlock"
	}
	need := map[string]bool{ul + "|" + k: true}
	if hasDeferred(a, o.fn, need) {
		return
	}
	unlocksSomewhere := false
	for _, p := range a.byFunc[o.fn] {
		if p.Kind == ul && len(p.Keys) == 1 && p.Keys[0] == k {
			unlocksSomewhere = true
		}
	}
	if !unlocksSomewhere {
		return // lock helper: the caller unlocks
	}
	if sk, ev := a.skippable(o.fn, o.instr, a.partnerAvoid(o.fn, need)); sk {
		a.report(o, "missing-unlock", "bug", "a path returns without releasing the lock", "returns at "+ev)
	}
}

// checkLockHeld: a blocking channel op performed while holding lock(s) H, where every partner needs one of H.
func (a *analysis) checkLockHeld(o *Op, h []string, pk []string) {
	for _, hk := range h {
		k := hk[2:]
		all, n := true, 0
		var ev []string
		for _, key := range o.Keys {
			for _, p := range a.byKey[key] {
				for _, kind := range pk {
					if p.Kind != kind {
						continue
					}
					n++
					ph := a.held[p.instr]
					holds := false
					for _, x := range ph {
						if x[2:] == k {
							holds = true
						}
					}
					if !holds {
						all = false
					}
					ev = append(ev, fmt.Sprintf("%s:%d", p.File, p.Line))
				}
			}
		}
		if n > 0 && all {
			a.report(o, "lock-held-blocking", "bug", "blocks while holding "+k+"; every partner runs while holding it too", ev...)
		}
	}
}


// mayHaveHiddenPartner: reasons a missing partner may be outside what we see.
func (a *analysis) mayHaveHiddenPartner(o *Op) string {
	for _, k := range o.Keys {
		if strings.HasPrefix(k, "field:time.") {
			return "a runtime-owned timer channel (" + k + ")"
		}
		if strings.HasPrefix(k, "field:") || strings.HasPrefix(k, "type:") {
			name := strings.TrimPrefix(strings.TrimPrefix(k, "field:"), "type:")
			pkg := name
			if i := strings.Index(name, "."); i >= 0 {
				pkg = name[:i]
			}
			if pkg != "main" && !a.pkgNameInScope(pkg) {
				return "the primitive belongs to an external type (" + k + ")"
			}
		}
		if strings.HasPrefix(k, "chan@") {
			for _, f := range a.ops {
				_ = f
			}
			if mk := a.makeAt(k); mk != nil && a.escapes(mk) {
				return "the channel escapes (sent over a channel, stored in a container or passed out of scope)"
			}
		}
	}
	return ""
}

func (a *analysis) pkgNameInScope(name string) bool {
	for _, p := range a.pkgPfx {
		if p == name || strings.HasSuffix(p, "/"+name) {
			return true
		}
	}
	return false
}

var mkIndex map[string]*ssa.MakeChan

func (a *analysis) makeAt(key string) *ssa.MakeChan {
	if mkIndex == nil {
		mkIndex = map[string]*ssa.MakeChan{}
		for f := range a.inScope {
			for _, b := range f.Blocks {
				for _, ins := range b.Instrs {
					if mk, ok := ins.(*ssa.MakeChan); ok {
						mkIndex["chan@"+a.posKey(mk.Pos())] = mk
					}
				}
			}
		}
	}
	return mkIndex[key]
}


var reachIdx map[*ssa.Function]bool

// reachable: functions reachable (calls and go statements) from the entry points: main and init functions if the
// analysed packages have a main; otherwise every exported function and method (a library's users may call them).
func (a *analysis) reachable() map[*ssa.Function]bool {
	if reachIdx != nil {
		return reachIdx
	}
	reachIdx = map[*ssa.Function]bool{}
	var roots []*ssa.Function
	hasMain := false
	for f := range a.inScope {
		if f.Pkg != nil && f.Pkg.Pkg.Name() == "main" && f.Name() == "main" && f.Parent() == nil {
			hasMain = true
		}
	}
	for f := range a.inScope {
		if f.Parent() != nil {
			continue
		}
		if hasMain {
			if f.Name() == "main" || strings.HasPrefix(f.Name(), "init") || strings.HasPrefix(f.Name(), "Test") {
				roots = append(roots, f)
			}
		} else if f.Object() != nil && f.Object().Exported() || strings.HasPrefix(f.Name(), "init") {
			roots = append(roots, f)
		}
	}
	q := roots
	for _, r := range roots {
		reachIdx[r] = true
	}
	for len(q) > 0 {
		f := q[0]
		q = q[1:]
		n := a.cg.Nodes[f]
		if n == nil {
			continue
		}
		for _, e := range n.Out {
			if g := e.Callee.Func; !reachIdx[g] {
				reachIdx[g] = true
				q = append(q, g)
			}
		}
		// closures created in f are reachable through their call/go sites; include anonymous functions defined in f
		for _, an := range f.AnonFuncs {
			if !reachIdx[an] {
				reachIdx[an] = true
				q = append(q, an)
			}
		}
	}
	return reachIdx
}


// inLoop: the instruction's block lies on a cycle of the CFG.
func inLoop(ins ssa.Instruction) bool {
	b := ins.Block()
	seen := map[*ssa.BasicBlock]bool{}
	q := append([]*ssa.BasicBlock{}, b.Succs...)
	for len(q) > 0 {
		x := q[0]
		q = q[1:]
		if x == b {
			return true
		}
		if seen[x] {
			continue
		}
		seen[x] = true
		q = append(q, x.Succs...)
	}
	return false
}
