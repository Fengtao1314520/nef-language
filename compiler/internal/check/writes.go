// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Interprocedural parameter-mutation summary and aliasing check at call sites.
//
// For example:
//
//	method sink(xs: list<Item>, one: Item) { xs.clear() }
//	sink(a, a[0]) // rejected: `a[0]` borrows an element while `xs.clear()` frees it
//
// Each function or class method is summarized by which parameters (and field paths) it mutates
// directly via assignment, increment/decrement, or container `clear`/`remove`/`set`. Method
// calls and package-qualified calls are resolved to canonical keys using the checker's own
// import tables, then propagated to a fixed point. Interface method summaries take the union
// of all known implementations because dispatch is dynamic. Calls that cannot be resolved
// remain protected at runtime by `@free_guarded` (error 10097).
package check

import (
	"strings"

	"neflang.org/nf/internal/ast"
)

// writeResolver builds canonical symbol keys from the raw Program tables before the checking
// phase installs per-file scopes. It mirrors the name resolution in checkImports and pkgMember
// without recording diagnostics or marking imports as used.
type writeResolver struct {
	c        *Checker
	files    map[string]*ast.File
	funcs    map[string]map[string]string // file path -> local name -> canonical function key
	packages map[string]map[string]string // file path -> package alias -> package root
	types    map[string]map[string]string // file path -> local type name -> canonical type key
}

func (c *Checker) newWriteResolver() *writeResolver {
	r := &writeResolver{
		c:        c,
		files:    map[string]*ast.File{},
		funcs:    map[string]map[string]string{},
		packages: map[string]map[string]string{},
		types:    map[string]map[string]string{},
	}
	for _, f := range c.prog.Files {
		r.files[f.Path] = f
		r.funcs[f.Path] = map[string]string{}
		r.packages[f.Path] = map[string]string{}
		r.types[f.Path] = map[string]string{}
	}
	for _, f := range c.prog.Files {
		for _, imp := range f.Imports {
			if imp.Package != "" {
				if root, ok := c.prog.PkgRefs[PkgRefKey(f.Path, imp.Path)]; ok {
					r.packages[f.Path][imp.Package] = root
				}
				continue
			}
			if !IsLocalImportPath(imp.Path) {
				continue
			}
			g, ok := r.files[ResolveImportPath(f.Path, imp.Path)]
			if !ok {
				continue
			}
			root, _ := c.prog.packageOf(g.Path)
			for _, nm := range imp.Names {
				local := nm.Alias
				if local == "" {
					local = nm.Name
				}
				canon := qualKey(root, nm.Name)
				for _, d := range g.Defs {
					if fn, ok := d.(*ast.Func); ok && !fn.IsMethod && fn.NameText == nm.Name {
						r.funcs[f.Path][local] = canon
					}
					switch d.(type) {
					case *ast.Object, *ast.Interface, *ast.Enum, *ast.TypeAlias:
						if d.Name() == nm.Name {
							r.types[f.Path][local] = canon
						}
					}
				}
			}
		}
	}
	return r
}

// funcKey resolves a bare callee name in file to its canonical key.
func (r *writeResolver) funcKey(file *ast.File, name string) string {
	if m := r.funcs[file.Path]; m != nil {
		if k, ok := m[name]; ok {
			return k
		}
	}
	root, _ := r.c.prog.packageOf(file.Path)
	k := qualKey(root, name)
	if _, ok := r.c.funcs[k]; ok {
		return k
	}
	return ""
}

// pkgFuncKey resolves `alias.name(...)` to the exported function's canonical key.
func (r *writeResolver) pkgFuncKey(file *ast.File, alias, name string) string {
	root, ok := r.packages[file.Path][alias]
	if !ok {
		return ""
	}
	k := qualKey(root, name)
	if _, ok := r.c.funcs[k]; ok {
		return k
	}
	return ""
}

// typeKey resolves a syntactic type annotation name to a canonical type key.
func (r *writeResolver) typeKey(file *ast.File, name string) string {
	if dot := strings.IndexByte(name, '.'); dot > 0 {
		root, ok := r.packages[file.Path][name[:dot]]
		if !ok {
			return ""
		}
		return qualKey(root, name[dot+1:])
	}
	if m := r.types[file.Path]; m != nil {
		if k, ok := m[name]; ok {
			return k
		}
	}
	root, _ := r.c.prog.packageOf(file.Path)
	return qualKey(root, name)
}

// syntacticTypeName reads the nominal name from a parameter annotation. Containers and other
// composite annotations have no user-defined methods, so only NamedType is relevant here.
func syntacticTypeName(t ast.Type) string {
	nt, ok := t.(*ast.NamedType)
	if !ok {
		return ""
	}
	return nt.Name
}

// writeArg is a caller-side expression reduced to a root parameter and a field path.
type writeArg struct {
	root string
	path string
}

// writeScan collects direct parameter writes and forwarding call edges within one function body.
type writeScan struct {
	params      map[string]int
	paramTypes  []string
	written     []bool
	fields      []map[string]bool // Mutated field paths per parameter (e.g. "xs", "xs.y"); empty means whole-parameter mutation.
	calls       []writeForward
	root        string // Enclosing package root used to qualify same-package callees.
	file        *ast.File
	res         *writeResolver
	method      bool   // True while scanning a class method body.
	ownerType   string // Canonical type key of `this` inside a method.
	recvWritten bool   // True when the method body mutates its receiver.
	recvFields  map[string]bool
}

// writeForward records parameter names passed directly at each argument slot of a call to key.
type writeForward struct {
	key     string
	args    []writeArg
	recv    writeArg
	hasRecv bool
}

// summarizeWrites computes the fixed-point parameter-mutation summary after collecting all
// declarations and before checking function bodies.
func (c *Checker) summarizeWrites() {
	c.writes = map[string][]bool{}
	c.writeFields = map[string][]map[string]bool{}
	c.writeRecv = map[string]bool{}
	c.writeRecvFields = map[string]map[string]bool{}
	res := c.newWriteResolver()
	type rec struct {
		key  string
		scan *writeScan
	}
	var recs []*rec
	seen := map[string]bool{}
	add := func(key string, fn *ast.Func, file *ast.File, method bool, owner string) {
		if fn == nil || len(fn.Body) == 0 || seen[key] {
			return
		}
		seen[key] = true
		sc := &writeScan{params: map[string]int{}, written: make([]bool, len(fn.Params)),
			fields: make([]map[string]bool, len(fn.Params)), paramTypes: make([]string, len(fn.Params)),
			file: file, res: res, method: method, ownerType: owner}
		for i, p := range fn.Params {
			if p.Take {
				// `take` parameters are owned by the callee, not borrowed from the caller;
				// exclude them from borrowed-parameter write summaries and ParamBorrow pruning.
				continue
			}
			sc.params[p.NameText] = i
			if file != nil {
				sc.paramTypes[i] = res.typeKey(file, syntacticTypeName(p.Typ))
			}
		}
		if root, ok := c.prog.packageOf(file.Path); ok {
			sc.root = root
		}
		if method {
			sc.recvFields = map[string]bool{}
		}
		scanStmts(fn.Body, sc)
		recs = append(recs, &rec{key: key, scan: sc})
	}
	for key, fi := range c.funcs {
		add(key, fi.fn, fi.file, false, "")
	}
	for _, ti := range c.types {
		if ti.obj == nil || genericTemplate(ti) || ti.file == nil {
			continue
		}
		for _, m := range ti.obj.Methods {
			if len(m.TypeParams) > 0 {
				// Generic templates are instantiated during checking with a different key.
				continue
			}
			add(ti.name+"."+m.NameText, m, ti.file, true, ti.name)
		}
	}

	// Seed direct writes before running fixed-point propagation over call edges.
	for _, r := range recs {
		c.writes[r.key] = r.scan.written
		c.writeFields[r.key] = r.scan.fields
		if r.scan.method {
			c.writeRecv[r.key] = r.scan.recvWritten
			c.writeRecvFields[r.key] = r.scan.recvFields
		}
	}
	c.unionInterfaceWrites(res)
	for changed := true; changed; {
		changed = false
		for _, r := range recs {
			for _, fw := range r.scan.calls {
				callee, ok := c.writes[fw.key]
				if !ok {
					continue
				}
				for i, arg := range fw.args {
					if arg.root == "" || i >= len(callee) || !callee[i] {
						continue
					}
					if r.scan.forwardMark(arg, calleeFields(c, fw.key, i)) {
						changed = true
					}
				}
				if fw.hasRecv && c.writeRecv[fw.key] && r.scan.forwardMark(fw.recv, c.writeRecvFields[fw.key]) {
					changed = true
				}
			}
		}
	}
	for _, r := range recs {
		c.writes[r.key] = r.scan.written
		c.writeFields[r.key] = r.scan.fields
		if r.scan.method {
			c.writeRecv[r.key] = r.scan.recvWritten
			c.writeRecvFields[r.key] = r.scan.recvFields
		}
		if !anyWritten(r.scan.written) && !r.scan.recvWritten {
			// Checked via isStaticPureReadLeaf during body checking once fn AST is paired.
			c.pureReadLeaf[r.key] = true
		}
		if c.facts != nil {
			c.facts.Writes[r.key] = r.scan.written
		}
	}
}

func anyWritten(ws []bool) bool {
	for _, w := range ws {
		if w {
			return true
		}
	}
	return false
}

// isStaticPureReadLeaf reports whether fi is a statically pure-read leaf function whose
// parameters can never collide with a runtime @free_guarded check, allowing ParamBorrow pruning.
func (c *Checker) isStaticPureReadLeaf(fi funcInfo) bool {
	if fi.fn == nil {
		return false
	}
	if _, ok := c.pureReadLeaf[fi.key]; !ok && !strings.Contains(fi.key, "<") {
		if len(fi.fn.Body) > 0 {
			return false
		}
	}
	if anyWritten(c.writes[fi.key]) || c.writeRecv[fi.key] {
		return false
	}
	locals := map[string]bool{}
	collectBodyLocals(fi.fn.Body, locals)
	return pureReadStmts(fi.fn.Body, locals)
}

func collectBodyLocals(stmts []ast.Stmt, locals map[string]bool) {
	for _, s := range stmts {
		switch x := s.(type) {
		case *ast.Decl:
			locals[x.NameText] = true
		case *ast.If:
			for _, b := range x.Bodies {
				collectBodyLocals(b, locals)
			}
			collectBodyLocals(x.Else, locals)
		case *ast.While:
			collectBodyLocals(x.Body, locals)
		case *ast.For:
			if x.Var != nil {
				locals[x.Var.NameText] = true
			}
			collectBodyLocals(x.Body, locals)
		case *ast.Switch:
			for _, cs := range x.Cases {
				if cs.Pattern != nil {
					for _, b := range cs.Pattern.Bindings {
						locals[b.NameText] = true
					}
				}
				collectBodyLocals(cs.Body, locals)
			}
		case *ast.Try:
			if x.HasCatch {
				locals[x.CodeName] = true
				locals[x.MsgName] = true
				locals[x.AtName] = true
				if x.TraceName != "" {
					locals[x.TraceName] = true
				}
			}
			collectBodyLocals(x.Body, locals)
			collectBodyLocals(x.Catch, locals)
			collectBodyLocals(x.Finally, locals)
		}
	}
}

func pureReadStmts(stmts []ast.Stmt, locals map[string]bool) bool {
	for _, s := range stmts {
		switch x := s.(type) {
		case *ast.Decl:
			if !pureReadExpr(x.Value) {
				return false
			}
		case *ast.Assign:
			n, ok := x.Target.(*ast.Name)
			if !ok || !locals[n.Text] {
				return false
			}
			if !pureReadExpr(x.Value) {
				return false
			}
		case *ast.Incdec:
			n, ok := x.What.(*ast.Name)
			if !ok || !locals[n.Text] {
				return false
			}
		case *ast.ExprStmt:
			if !pureReadExpr(x.E) {
				return false
			}
		case *ast.Return:
			if !pureReadExpr(x.Val) {
				return false
			}
		case *ast.If:
			for _, cond := range x.Conds {
				if !pureReadExpr(cond) {
					return false
				}
			}
			for _, b := range x.Bodies {
				if !pureReadStmts(b, locals) {
					return false
				}
			}
			if !pureReadStmts(x.Else, locals) {
				return false
			}
		case *ast.While:
			if !pureReadExpr(x.Cond) || !pureReadStmts(x.Body, locals) {
				return false
			}
		case *ast.For:
			if !pureReadExpr(x.From) || !pureReadExpr(x.Until) || !pureReadExpr(x.Iter) || !pureReadStmts(x.Body, locals) {
				return false
			}
		case *ast.Switch:
			if !pureReadExpr(x.Head) {
				return false
			}
			for _, cs := range x.Cases {
				if cs.Pattern != nil {
					for _, b := range cs.Pattern.Bindings {
						if b.Take {
							return false
						}
					}
				}
				for _, l := range cs.Labels {
					if !pureReadExpr(l) {
						return false
					}
				}
				if !pureReadStmts(cs.Body, locals) {
					return false
				}
			}
		case *ast.Try:
			if !pureReadStmts(x.Body, locals) || !pureReadStmts(x.Catch, locals) || !pureReadStmts(x.Finally, locals) {
				return false
			}
		case *ast.Break, *ast.Continue:
		default:
			return false
		}
	}
	return true
}

func pureReadExpr(e ast.Expr) bool {
	if e == nil {
		return true
	}
	switch x := e.(type) {
	case *ast.Lit, *ast.Name:
		return true
	case *ast.Binary:
		return pureReadExpr(x.Left) && pureReadExpr(x.Right)
	case *ast.Unary:
		return pureReadExpr(x.What)
	case *ast.Take:
		return false
	case *ast.Convert:
		return pureReadExpr(x.What)
	case *ast.Test:
		return pureReadExpr(x.What)
	case *ast.Index:
		return pureReadExpr(x.What) && pureReadExpr(x.At)
	case *ast.Member:
		return pureReadExpr(x.What)
	case *ast.ListLit:
		for _, it := range x.Items {
			if !pureReadExpr(it) {
				return false
			}
		}
		return true
	case *ast.Interp:
		for _, pt := range x.Parts {
			if pt.Expr != nil && !pureReadExpr(pt.Expr) {
				return false
			}
		}
		return true
	case *ast.SetLit:
		for _, it := range x.Items {
			if !pureReadExpr(it) {
				return false
			}
		}
		return true
	case *ast.MapLit:
		for _, p := range x.Pairs {
			if !pureReadExpr(p.Key) || !pureReadExpr(p.Value) {
				return false
			}
		}
		return true
	case *ast.StructLit:
		for _, f := range x.Fields {
			if !pureReadExpr(f.Value) {
				return false
			}
		}
		return true
	case *ast.New:
		for _, f := range x.Fields {
			if !pureReadExpr(f.Value) {
				return false
			}
		}
		return true
	case *ast.Throw:
		return pureReadExpr(x.Code) && pureReadExpr(x.Msg)
	case *ast.Exit:
		return pureReadExpr(x.Code) && pureReadExpr(x.Msg)
	case *ast.Call:
		if !isPureReadStdCall(x) {
			return false
		}
		if m, ok := x.Callee.(*ast.Member); ok {
			if !pureReadExpr(m.What) {
				return false
			}
		}
		for _, a := range x.Args {
			if !pureReadExpr(a) {
				return false
			}
		}
		return true
	}
	return false
}

func isPureReadStdCall(call *ast.Call) bool {
	if n, ok := call.Callee.(*ast.Name); ok {
		return n.Text == "length"
	}
	m, ok := call.Callee.(*ast.Member)
	if !ok {
		return false
	}
	if recv, ok := m.What.(*ast.Name); ok && isStdGroup(recv.Text) {
		switch recv.Text {
		case "console", "text", "number", "math", "time", "path", "regular_expression":
			return true
		case "json":
			return m.NameText == "parse" || m.NameText == "explain" || m.NameText == "empty_object" || m.NameText == "empty_array"
		case "bytes":
			return true
		}
		return false
	}
	// Built-in pure-read receiver methods (never invoke user code or mutate containers).
	switch m.NameText {
	case "first", "last", "index_of", "contains", "slice", "to_set", "keys", "values", "get",
		"union", "intersect", "difference",
		"to_upper", "to_lower", "trim", "trim_start", "trim_end", "split", "starts_with", "ends_with",
		"last_index_of", "repeat", "to_bytes", "pad_start", "pad_end", "replace", "to_list",
		"to_base64", "kind", "to_text", "to_json", "to_int", "to_float", "to_boolean",
		"header", "header_all", "peer_address", "number":
		return true
	}
	return false
}

// unionInterfaceWrites gives an interface method the union of the writes performed by every
// known implementation, since a call through an interface value dispatches dynamically.
func (c *Checker) unionInterfaceWrites(res *writeResolver) {
	impls := map[string][]string{}
	for _, ti := range c.types {
		if ti.obj == nil || genericTemplate(ti) || ti.file == nil {
			continue
		}
		base := c.baseName(ti)
		if base == "" {
			continue
		}
		baseKey := res.typeKey(ti.file, base)
		if baseKey == "" {
			continue
		}
		for _, m := range ti.obj.Methods {
			if len(m.TypeParams) > 0 {
				continue
			}
			implKey := ti.name + "." + m.NameText
			if _, ok := c.writes[implKey]; !ok {
				continue
			}
			ifaceKey := baseKey + "." + m.NameText
			impls[ifaceKey] = append(impls[ifaceKey], implKey)
		}
	}
	for ifaceKey, keys := range impls {
		if len(keys) == 0 {
			continue
		}
		maxParams := 0
		for _, k := range keys {
			if len(c.writes[k]) > maxParams {
				maxParams = len(c.writes[k])
			}
		}
		c.writes[ifaceKey] = make([]bool, maxParams)
		c.writeFields[ifaceKey] = make([]map[string]bool, maxParams)
		c.writeRecvFields[ifaceKey] = map[string]bool{}
		for _, k := range keys {
			for i, w := range c.writes[k] {
				if i >= len(c.writes[ifaceKey]) {
					break
				}
				if w {
					c.writes[ifaceKey][i] = true
				}
				for f := range calleeFields(c, k, i) {
					if c.writeFields[ifaceKey][i] == nil {
						c.writeFields[ifaceKey][i] = map[string]bool{}
					}
					c.writeFields[ifaceKey][i][f] = true
				}
			}
			if c.writeRecv[k] {
				c.writeRecv[ifaceKey] = true
			}
			for f := range c.writeRecvFields[k] {
				if c.writeRecvFields[ifaceKey] == nil {
					c.writeRecvFields[ifaceKey] = map[string]bool{}
				}
				c.writeRecvFields[ifaceKey][f] = true
			}
		}
	}
}

// scanStmts records direct parameter mutations and call forwards across a statement list.
func scanStmts(list []ast.Stmt, sc *writeScan) {
	for _, s := range list {
		switch x := s.(type) {
		case *ast.Assign:
			// `p = v`, `p[i] = v`, and `p.f = v` all count: indexed and field writes release the previous element.
			if n, ok := rootName(x.Target); ok {
				_, path := fieldPath(x.Target)
				sc.markField(n, path)
			}
			scanExpr(x.Target, sc)
			scanExpr(x.Value, sc)
		case *ast.Incdec:
			if n, ok := rootName(x.What); ok {
				_, path := fieldPath(x.What)
				sc.markField(n, path)
			}
			scanExpr(x.What, sc)
		case *ast.Decl:
			scanExpr(x.Value, sc)
		case *ast.ExprStmt:
			scanExpr(x.E, sc)
		case *ast.Return:
			scanExpr(x.Val, sc)
		case *ast.If:
			for _, cond := range x.Conds {
				scanExpr(cond, sc)
			}
			for _, body := range x.Bodies {
				scanStmts(body, sc)
			}
			scanStmts(x.Else, sc)
		case *ast.While:
			scanExpr(x.Cond, sc)
			scanStmts(x.Body, sc)
		case *ast.For:
			scanExpr(x.From, sc)
			scanExpr(x.Until, sc)
			scanExpr(x.Iter, sc)
			scanStmts(x.Body, sc)
		case *ast.Switch:
			scanExpr(x.Head, sc)
			for _, cs := range x.Cases {
				for _, l := range cs.Labels {
					scanExpr(l, sc)
				}
				scanStmts(cs.Body, sc)
			}
		case *ast.Try:
			scanStmts(x.Body, sc)
			scanStmts(x.Catch, sc)
			scanStmts(x.Finally, sc)
		}
	}
}

// scanExpr visits expressions to detect mutating container method calls and call forwards.
func scanExpr(e ast.Expr, sc *writeScan) {
	switch x := e.(type) {
	case nil:
		return
	case *ast.Name, *ast.Lit:
		return
	case *ast.Call:
		if m, ok := x.Callee.(*ast.Member); ok {
			switch m.NameText {
			case "clear", "remove", "set", "add", "insert_at", "add_all", "remove_at", "sort", "sort_by", "reverse", "take", "take_at":
				if n, ok := rootName(m.What); ok {
					_, path := fieldPath(m.What)
					sc.markField(n, path)
				}
			}
		}
		fw, ok := sc.forwardOf(x)
		if ok {
			sc.calls = append(sc.calls, fw)
		}
		scanExpr(x.Callee, sc)
		for _, a := range x.Args {
			scanExpr(a, sc)
		}
	case *ast.Member:
		scanExpr(x.What, sc)
	case *ast.Index:
		scanExpr(x.What, sc)
		scanExpr(x.At, sc)
	case *ast.Binary:
		scanExpr(x.Left, sc)
		scanExpr(x.Right, sc)
	case *ast.Unary:
		scanExpr(x.What, sc)
	case *ast.Take:
		if n, ok := rootName(x.What); ok {
			_, path := fieldPath(x.What)
			sc.markField(n, path)
		}
		scanExpr(x.What, sc)
	case *ast.Convert:
		scanExpr(x.What, sc)
	case *ast.Test:
		scanExpr(x.What, sc)
	case *ast.New:
		for _, f := range x.Fields {
			scanExpr(f.Value, sc)
		}
	case *ast.StructLit:
		for _, f := range x.Fields {
			scanExpr(f.Value, sc)
		}
	case *ast.ListLit:
		for _, it := range x.Items {
			scanExpr(it, sc)
		}
	case *ast.Interp:
		for _, pt := range x.Parts {
			if pt.Expr != nil {
				scanExpr(pt.Expr, sc)
			}
		}
	case *ast.SetLit:
		for _, it := range x.Items {
			scanExpr(it, sc)
		}
	case *ast.MapLit:
		for _, p := range x.Pairs {
			scanExpr(p.Key, sc)
			scanExpr(p.Value, sc)
		}
	case *ast.Throw:
		scanExpr(x.Code, sc)
		scanExpr(x.Msg, sc)
	case *ast.Exit:
		scanExpr(x.Code, sc)
		scanExpr(x.Msg, sc)
	}
}

func (c *Checker) funcParamsOfKey(key string) []*ast.Param {
	if fi, ok := c.funcs[key]; ok && fi.fn != nil {
		return fi.fn.Params
	}
	if dot := strings.LastIndexByte(key, '.'); dot > 0 {
		if ti, ok := c.types[key[:dot]]; ok {
			mName := key[dot+1:]
			for _, m := range ti.objMethods() {
				if m.NameText == mName {
					return m.Params
				}
			}
			if ti.iface != nil {
				for _, m := range ti.iface.Methods {
					if m.NameText == mName {
						return m.Params
					}
				}
			}
		}
	}
	return nil
}

// forwardOf resolves a call to a canonical callee key when the target is statically known.
func (sc *writeScan) forwardOf(call *ast.Call) (writeForward, bool) {
	fw := writeForward{}
	if n, ok := call.Callee.(*ast.Name); ok {
		fw.key = sc.res.funcKey(sc.file, n.Text)
	} else if m, ok := call.Callee.(*ast.Member); ok {
		if n, ok := m.What.(*ast.Name); ok {
			if key := sc.res.pkgFuncKey(sc.file, n.Text, m.NameText); key != "" {
				fw.key = key
			} else {
				fw.key, fw.hasRecv = sc.methodForward(n.Text, m.NameText)
				if fw.hasRecv {
					fw.recv = sc.argOf(m.What)
				}
			}
		}
	}
	if fw.key == "" {
		return writeForward{}, false
	}
	if len(call.ArgNames) > 0 {
		if params := sc.res.c.funcParamsOfKey(fw.key); len(params) > 0 {
			fw.args = make([]writeArg, len(params))
			seenNamed := false
			for i, a := range call.Args {
				nm := ""
				if i < len(call.ArgNames) {
					nm = call.ArgNames[i]
				}
				if _, isName := a.(*ast.Name); !isName {
					if nm != "" {
						seenNamed = true
					}
					continue
				}
				if nm == "" {
					if !seenNamed && i < len(params) {
						fw.args[i] = sc.argOf(a)
					}
					continue
				}
				seenNamed = true
				for j, p := range params {
					if p.NameText == nm {
						fw.args[j] = sc.argOf(a)
						break
					}
				}
			}
			return fw, true
		}
	}
	fw.args = make([]writeArg, len(call.Args))
	for i, a := range call.Args {
		if _, isName := a.(*ast.Name); isName {
			fw.args[i] = sc.argOf(a)
		}
	}
	return fw, true
}

// methodForward resolves `recv.method(...)` to a class or interface method key when recv is a
// parameter or the implicit receiver of the enclosing method.
func (sc *writeScan) methodForward(recvName, methodName string) (string, bool) {
	var typeKey string
	if sc.method && recvName == "this" {
		typeKey = sc.ownerType
	} else if j, ok := sc.params[recvName]; ok {
		typeKey = sc.paramTypes[j]
	}
	if typeKey == "" {
		return "", false
	}
	return typeKey + "." + methodName, true
}

// argOf reduces a caller-side expression to a parameter root and field path.
func (sc *writeScan) argOf(e ast.Expr) writeArg {
	name, path := fieldPath(e)
	if name == "" {
		return writeArg{}
	}
	if sc.method && name == "this" {
		return writeArg{root: name, path: path}
	}
	if _, ok := sc.params[name]; !ok {
		return writeArg{}
	}
	return writeArg{root: name, path: path}
}

// forwardMark records a mutation reached through a forwarding edge. It reports whether any
// new information was added so the fixed-point loop can stop.
func (sc *writeScan) forwardMark(arg writeArg, fields map[string]bool) bool {
	if arg.root == "" {
		return false
	}
	changed := false
	if sc.method && arg.root == "this" {
		if !sc.recvWritten {
			sc.recvWritten = true
			changed = true
		}
		for f := range fields {
			p := joinField(arg.path, f)
			if !sc.recvFields[p] {
				sc.recvFields[p] = true
				changed = true
			}
		}
		return changed
	}
	j, ok := sc.params[arg.root]
	if !ok || j >= len(sc.written) {
		return false
	}
	if !sc.written[j] {
		sc.written[j] = true
		changed = true
	}
	if sc.fields[j] == nil {
		sc.fields[j] = map[string]bool{}
	}
	for f := range fields {
		p := joinField(arg.path, f)
		if !sc.fields[j][p] {
			sc.fields[j][p] = true
			changed = true
		}
	}
	return changed
}

// mark records a whole-parameter mutation if name refers to a parameter or `this`.
func (sc *writeScan) mark(name string) {
	if sc.method && name == "this" {
		sc.recvWritten = true
		return
	}
	if j, ok := sc.params[name]; ok {
		sc.written[j] = true
	}
}

// markField records a mutation on field path of parameter name (or the whole parameter if path == "").
func (sc *writeScan) markField(name, path string) {
	if path == "" {
		sc.mark(name)
		return
	}
	if sc.method && name == "this" {
		sc.recvWritten = true
		if sc.recvFields == nil {
			sc.recvFields = map[string]bool{}
		}
		sc.recvFields[path] = true
		return
	}
	if j, ok := sc.params[name]; ok {
		sc.written[j] = true
		if sc.fields[j] == nil {
			sc.fields[j] = map[string]bool{}
		}
		sc.fields[j][path] = true
	}
}

// rootName extracts the base identifier of an lvalue expression (`p`, `p[0]`, `p.f`, `p[0].f` -> `p`).
func rootName(e ast.Expr) (string, bool) {
	for {
		switch x := e.(type) {
		case *ast.Name:
			return x.Text, true
		case *ast.Index:
			e = x.What
		case *ast.Member:
			e = x.What
		case *ast.Convert:
			e = x.What
		default:
			return "", false
		}
	}
}

// fieldPath decomposes an expression into its root identifier and dotted field path
// (`p.xs[0]` -> ("p", "xs"), `p.xs.y[0]` -> ("p", "xs.y"), `a[0]` -> ("a", "")).
func fieldPath(e ast.Expr) (string, string) {
	var fields []string
	for {
		switch x := e.(type) {
		case *ast.Index:
			e = x.What
		case *ast.Convert:
			e = x.What
		case *ast.Member:
			fields = append(fields, x.NameText)
			e = x.What
		case *ast.Name:
			for i, j := 0, len(fields)-1; i < j; i, j = i+1, j-1 {
				fields[i], fields[j] = fields[j], fields[i]
			}
			return x.Text, strings.Join(fields, ".")
		default:
			return "", ""
		}
	}
}

// calleeFields returns the set of mutated field paths for the i-th parameter of callee key.
func calleeFields(c *Checker, key string, i int) map[string]bool {
	all := c.writeFields[key]
	if i >= len(all) || all[i] == nil {
		return nil
	}
	return all[i]
}

// checkBorrowedArgWrite rejects calls where an indexed borrow `a[...]` is passed alongside `a`
// (or an enclosing object) to a callee that mutates the underlying container. For method calls
// the implicit receiver occupies slot -1 and the explicit arguments keep their source indices.
func (c *Checker) checkBorrowedArgWrite(call *ast.Call, ref CallRef) {
	callee := ref.Func
	writes := c.writes[callee]
	if len(writes) == 0 && !c.writeRecv[callee] {
		return
	}
	type borrowSlot struct {
		expr ast.Expr
		idx  int
	}
	var slots []borrowSlot
	if ref.Kind == CallUser && ref.Recv.Name != "" {
		if m, ok := call.Callee.(*ast.Member); ok {
			slots = append(slots, borrowSlot{expr: m.What, idx: -1})
		}
	}
	if ref.ArgOrder != nil {
		for j, srcIdx := range ref.ArgOrder {
			if srcIdx >= 0 && srcIdx < len(call.Args) {
				slots = append(slots, borrowSlot{expr: call.Args[srcIdx], idx: j})
			}
		}
	} else {
		for i, a := range call.Args {
			slots = append(slots, borrowSlot{expr: a, idx: i})
		}
	}
	for _, from := range slots {
		if _, ok := from.expr.(*ast.Index); !ok {
			continue
		}
		// Strings use shared immutable storage and are not freed by container clear/overwrite.
		if c.exprTypeOf(from.expr).Kind == Str {
			continue
		}
		borrowRoot, borrowFields := fieldPath(from.expr)
		if borrowRoot == "" {
			continue
		}
		for _, to := range slots {
			if to.idx == from.idx {
				continue
			}
			var fs map[string]bool
			if to.idx < 0 {
				if !c.writeRecv[callee] {
					continue
				}
				fs = c.writeRecvFields[callee]
			} else {
				if to.idx >= len(writes) || !writes[to.idx] {
					continue
				}
				fs = calleeFields(c, callee, to.idx)
			}
			contRoot, contFields := fieldPath(to.expr)
			if contRoot != borrowRoot {
				continue
			}
			if len(fs) == 0 {
				if !pathPrefix(joinField(contFields, ""), borrowFields) {
					continue
				}
			} else {
				hit := false
				for f := range fs {
					if pathPrefix(joinField(contFields, f), borrowFields) {
						hit = true
						break
					}
				}
				if !hit {
					continue
				}
			}
			c.fail(from.expr.Where(), "cannot pass element borrowed from '%s' alongside '%s' to a function that mutates it", borrowRoot, borrowRoot)
			return
		}
	}
}

// joinField concatenates two dotted field paths, ignoring empty segments.
func joinField(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "." + b
}

// pathPrefix reports whether p is a segment-wise prefix of f ("xs" prefixes "xs" and "xs.y", not "xsy").
func pathPrefix(p, f string) bool {
	if p == "" {
		return true
	}
	return f == p || strings.HasPrefix(f, p+".")
}

// borrowedFrom extracts the outermost container identifier of an index expression (`a[i][j]` -> `a`).
func borrowedFrom(e ast.Expr) (string, bool) {
	idx, ok := e.(*ast.Index)
	if !ok {
		return "", false
	}
	for {
		switch x := idx.What.(type) {
		case *ast.Name:
			return x.Text, true
		case *ast.Index:
			idx = x
		case *ast.Convert:
			if inner, ok := x.What.(*ast.Index); ok {
				idx = inner
				continue
			}
			return "", false
		default:
			return "", false
		}
	}
}
