// Package check holds the escape hatch and type helpers that every antislop analyzer shares.
package check

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"
)

const directive = "//antislop:allow"

type allow struct {
	pos    token.Pos
	reason string
}

// Reporter reports diagnostics for one rule and honors //antislop:allow directives.
type Reporter struct {
	pass   *analysis.Pass
	rule   string
	allows map[string]map[int]allow
	skip   map[string]bool
}

// NewReporter indexes the allow directives for the pass's analyzer in every file of pass.
func NewReporter(pass *analysis.Pass) *Reporter {
	rule := pass.Analyzer.Name
	r := &Reporter{pass: pass, rule: rule, allows: map[string]map[int]allow{}, skip: map[string]bool{}}
	for _, f := range pass.Files {
		name := pass.Fset.File(f.Pos()).Name()
		if ast.IsGenerated(f) {
			r.skip[name] = true
			continue
		}
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				rules, reason, ok := parse(c.Text)
				if !ok || !rules[rule] {
					continue
				}
				if r.allows[name] == nil {
					r.allows[name] = map[int]allow{}
				}
				r.allows[name][pass.Fset.Position(c.Pos()).Line] = allow{pos: c.Pos(), reason: reason}
			}
		}
	}
	return r
}

// Run adapts f to analysis.Analyzer.Run for an analyzer that has no result.
func Run(f func(*analysis.Pass)) func(*analysis.Pass) (any, error) {
	return func(pass *analysis.Pass) (any, error) {
		f(pass)
		return nil, nil
	}
}

// Root returns a cursor over every file of the pass.
func Root(pass *analysis.Pass) inspector.Cursor {
	return inspector.New(pass.Files).Root()
}

func parse(text string) (map[string]bool, string, bool) {
	rest, ok := strings.CutPrefix(text, directive)
	if !ok || (rest != "" && rest[0] != ' ') {
		return nil, "", false
	}
	// A trailing "// note" belongs to another comment, not to the reason.
	if i := strings.Index(rest, "//"); i >= 0 {
		rest = rest[:i]
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return nil, "", false
	}
	rules := map[string]bool{}
	for name := range strings.SplitSeq(fields[0], ",") {
		rules[name] = true
	}
	return rules, strings.Join(fields[1:], " "), true
}

// Report reports msg at node unless an allow directive with a reason sits on
// the same line or the line above. A directive without a reason is reported instead.
func (r *Reporter) Report(node ast.Node, msg string) {
	pos := r.pass.Fset.Position(node.Pos())
	if r.skip[pos.Filename] {
		return
	}
	for _, line := range []int{pos.Line, pos.Line - 1} {
		a, ok := r.allows[pos.Filename][line]
		if !ok {
			continue
		}
		if a.reason == "" {
			r.pass.Reportf(a.pos, "antislop:allow %s needs a reason", r.rule)
		}
		return
	}
	r.pass.Report(analysis.Diagnostic{Pos: node.Pos(), End: node.End(), Message: r.rule + ": " + msg})
}

// IsAny reports whether t is the empty interface, seen through aliases.
// A named type such as driver.Value is an owner contract and is not any.
func IsAny(t types.Type) bool {
	if t == nil {
		return false
	}
	if _, ok := types.Unalias(t).(*types.Named); ok {
		return false
	}
	iface, ok := types.Unalias(t).(*types.Interface)
	return ok && iface.Empty()
}

// IsConcrete reports whether t is a non-interface type with no type parameters in it.
func IsConcrete(t types.Type) bool {
	if t == nil || types.IsInterface(t) {
		return false
	}
	if b, ok := t.Underlying().(*types.Basic); ok && b.Kind() == types.UntypedNil {
		return false
	}
	return !HasTypeParam(t)
}

// HasTypeParam reports whether t mentions a type parameter.
func HasTypeParam(t types.Type) bool {
	switch t := types.Unalias(t).(type) {
	case *types.TypeParam:
		return true
	case *types.Pointer:
		return HasTypeParam(t.Elem())
	case *types.Slice:
		return HasTypeParam(t.Elem())
	case *types.Array:
		return HasTypeParam(t.Elem())
	case *types.Map:
		return HasTypeParam(t.Key()) || HasTypeParam(t.Elem())
	case *types.Chan:
		return HasTypeParam(t.Elem())
	case *types.Named:
		for a := range t.TypeArgs().Types() {
			if HasTypeParam(a) {
				return true
			}
		}
	}
	return false
}

// IsTestFile reports whether pos is in a _test.go file.
func IsTestFile(pass *analysis.Pass, pos token.Pos) bool {
	return strings.HasSuffix(pass.Fset.File(pos).Name(), "_test.go")
}

// ImplementsImported reports whether method m lets its receiver satisfy an
// interface that declares a method of the same name in a package that pass imports.
// Such a signature belongs to that interface's owner, not to this package.
func ImplementsImported(pass *analysis.Pass, m *types.Func) bool {
	sig, ok := m.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return false
	}
	recv := sig.Recv().Type()
	ptr := recv
	if _, isPtr := recv.(*types.Pointer); !isPtr {
		ptr = types.NewPointer(recv)
	}
	for _, imp := range pass.Pkg.Imports() {
		scope := imp.Scope()
		for _, name := range scope.Names() {
			obj, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || !obj.Exported() {
				continue
			}
			if generic(obj.Type()) {
				continue
			}
			iface, ok := obj.Type().Underlying().(*types.Interface)
			if !ok || iface.Empty() || !iface.IsMethodSet() {
				continue
			}
			if !declares(iface, m.Name()) {
				continue
			}
			if types.Implements(ptr, iface) {
				return true
			}
		}
	}
	return false
}

func declares(iface *types.Interface, name string) bool {
	for m := range iface.Methods() {
		if m.Name() == name {
			return true
		}
	}
	return false
}

// IsScanner matches database/sql.Scanner, which types often satisfy without importing database/sql.
func IsScanner(m *types.Func) bool {
	sig, ok := m.Type().(*types.Signature)
	if !ok || m.Name() != "Scan" || sig.Params().Len() != 1 || sig.Results().Len() != 1 {
		return false
	}
	return IsAny(sig.Params().At(0).Type()) && types.Identical(sig.Results().At(0).Type(), types.Universe.Lookup("error").Type())
}

// Owners knows which function signatures the packages imported by a pass dictate.
type Owners struct {
	pass  *analysis.Pass
	sigs  []*types.Signature
	ready bool
}

// NewOwners returns an Owners for pass. It indexes the imports on first use.
func NewOwners(pass *analysis.Pass) *Owners {
	return &Owners{pass: pass}
}

// Own reports whether an imported interface, func type, func-typed field or
// callback parameter dictates the signature of fd.
func (o *Owners) Own(fd *ast.FuncDecl) bool {
	fn, ok := o.pass.TypesInfo.Defs[fd.Name].(*types.Func)
	if !ok {
		return false
	}
	if fd.Recv != nil && (IsScanner(fn) || ImplementsImported(o.pass, fn)) {
		return true
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok {
		return false
	}
	bare := types.NewSignatureType(nil, nil, nil, sig.Params(), sig.Results(), sig.Variadic())
	if !o.ready {
		o.index()
	}
	for _, s := range o.sigs {
		if types.Identical(bare, s) {
			return true
		}
	}
	return false
}

func (o *Owners) index() {
	o.ready = true
	for _, imp := range o.pass.Pkg.Imports() {
		scope := imp.Scope()
		for _, name := range scope.Names() {
			switch obj := scope.Lookup(name).(type) {
			case *types.TypeName:
				if !obj.Exported() || generic(obj.Type()) {
					continue
				}
				o.add(obj.Type().Underlying())
				if st, ok := obj.Type().Underlying().(*types.Struct); ok {
					for f := range st.Fields() {
						if f.Exported() {
							o.add(f.Type())
						}
					}
				}
				if named, ok := obj.Type().(*types.Named); ok {
					for m := range named.Methods() {
						if m.Exported() {
							o.addParams(m.Type())
						}
					}
				}
			case *types.Func:
				if obj.Exported() {
					o.addParams(obj.Type())
				}
			}
		}
	}
}

func (o *Owners) addParams(t types.Type) {
	sig, ok := t.(*types.Signature)
	if !ok || sig.TypeParams().Len() > 0 {
		return
	}
	for p := range sig.Params().Variables() {
		o.add(p.Type())
	}
}

func (o *Owners) add(t types.Type) {
	if sig, ok := t.Underlying().(*types.Signature); ok && !generic(t) {
		o.sigs = append(o.sigs, sig)
	}
}

func generic(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	return ok && named.TypeParams().Len() > 0
}

// AssertsToTypeParam reports whether the assertion at cur targets a type that
// mentions a type parameter, either directly or through a type switch case.
// Generic code has no other way to reach such a type.
func AssertsToTypeParam(info *types.Info, cur inspector.Cursor) bool {
	ta, ok := cur.Node().(*ast.TypeAssertExpr)
	if !ok {
		return false
	}
	if ta.Type != nil {
		return HasTypeParam(info.TypeOf(ta.Type))
	}
	for c := range cur.Enclosing((*ast.TypeSwitchStmt)(nil)) {
		ts, ok := c.Node().(*ast.TypeSwitchStmt)
		if !ok {
			return false
		}
		for _, stmt := range ts.Body.List {
			cc, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, e := range cc.List {
				if HasTypeParam(info.TypeOf(e)) {
					return true
				}
			}
		}
		return false
	}
	return false
}
