// Package widenassert reports local variables that widen a known value to any and later assert it back.
package widenassert

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports a type assertion on a never-reassigned local that was widened to any from a concrete value.
var Analyzer = &analysis.Analyzer{
	Name: "widenassert",
	Doc: "report type assertions on a local that widened a concrete value to any\n\n" +
		"var v any = user followed by v.(User) throws away the type and then rebuilds it by assertion. " +
		"Keep the precise type from initialization through use.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	for cur := range check.Root(pass).Preorder((*ast.TypeAssertExpr)(nil)) {
		ta, ok := cur.Node().(*ast.TypeAssertExpr)
		if !ok || check.AssertsToTypeParam(pass.TypesInfo, cur) {
			continue
		}
		id, ok := ast.Unparen(ta.X).(*ast.Ident)
		if !ok {
			continue
		}
		v, ok := pass.TypesInfo.Uses[id].(*types.Var)
		if !ok || !check.IsAny(v.Type()) || v.Parent() == nil || v.Parent() == v.Pkg().Scope() {
			continue
		}
		body, ok := enclosingBody(cur)
		if !ok {
			continue
		}
		def, ok := body.FindByPos(v.Pos(), v.Pos()+token.Pos(len(v.Name())))
		if !ok || !widened(pass, def) || reassigned(pass, body, v) {
			continue
		}
		r.Report(ta, id.Name+" widened a known value to any and is asserted back; keep the precise type")
	}
}

func enclosingBody(cur inspector.Cursor) (inspector.Cursor, bool) {
	for c := range cur.Enclosing((*ast.FuncDecl)(nil), (*ast.FuncLit)(nil)) {
		return c, true
	}
	return inspector.Cursor{}, false
}

func widened(pass *analysis.Pass, def inspector.Cursor) bool {
	kind, i := def.ParentEdge()
	switch p := def.Parent().Node().(type) {
	case *ast.ValueSpec:
		if kind != edge.ValueSpec_Names || p.Type == nil || len(p.Values) != len(p.Names) {
			return false
		}
		return check.IsAny(pass.TypesInfo.TypeOf(p.Type)) && check.IsConcrete(pass.TypesInfo.TypeOf(p.Values[i]))
	case *ast.AssignStmt:
		if kind != edge.AssignStmt_Lhs || p.Tok != token.DEFINE || len(p.Rhs) != len(p.Lhs) {
			return false
		}
		conv, ok := ast.Unparen(p.Rhs[i]).(*ast.CallExpr)
		if !ok || len(conv.Args) != 1 || !pass.TypesInfo.Types[conv.Fun].IsType() {
			return false
		}
		return check.IsAny(pass.TypesInfo.TypeOf(conv.Fun)) && check.IsConcrete(pass.TypesInfo.TypeOf(conv.Args[0]))
	}
	return false
}

func reassigned(pass *analysis.Pass, body inspector.Cursor, v *types.Var) bool {
	for c := range body.Preorder((*ast.AssignStmt)(nil), (*ast.UnaryExpr)(nil)) {
		switch n := c.Node().(type) {
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				if id, ok := ast.Unparen(lhs).(*ast.Ident); ok && pass.TypesInfo.Uses[id] == v {
					return true
				}
			}
		case *ast.UnaryExpr:
			if id, ok := ast.Unparen(n.X).(*ast.Ident); ok && n.Op == token.AND && pass.TypesInfo.Uses[id] == v {
				return true
			}
		}
	}
	return false
}
