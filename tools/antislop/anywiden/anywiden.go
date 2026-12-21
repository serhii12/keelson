// Package anywiden reports concrete values stored into variables declared as any.
package anywiden

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports var v any = concrete and v = concrete for a variable of type any.
var Analyzer = &analysis.Analyzer{
	Name: "anywiden",
	Doc: "report concrete values stored into variables declared as any\n\n" +
		"var v any = user and v = user discard type evidence the compiler already has. " +
		"Keep inference or declare the variable with the concrete or named interface type.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	for cur := range check.Root(pass).Preorder((*ast.ValueSpec)(nil), (*ast.AssignStmt)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.ValueSpec:
			if n.Type == nil || !check.IsAny(pass.TypesInfo.TypeOf(n.Type)) {
				continue
			}
			for i, val := range n.Values {
				report(pass, r, n.Names[min(i, len(n.Names)-1)].Name, val)
			}
		case *ast.AssignStmt:
			if n.Tok != token.ASSIGN || len(n.Lhs) != len(n.Rhs) {
				continue
			}
			for i, lhs := range n.Lhs {
				id, ok := ast.Unparen(lhs).(*ast.Ident)
				if !ok {
					continue
				}
				if v, ok := pass.TypesInfo.Uses[id].(*types.Var); ok && !v.IsField() && check.IsAny(v.Type()) {
					report(pass, r, id.Name, n.Rhs[i])
				}
			}
		}
	}
}

func report(pass *analysis.Pass, r *check.Reporter, name string, val ast.Expr) {
	t := pass.TypesInfo.TypeOf(val)
	if !check.IsConcrete(t) {
		return
	}
	r.Report(val, "storing a "+types.TypeString(t, types.RelativeTo(pass.Pkg))+" in "+name+" of type any discards known type evidence; declare "+name+" with a precise type")
}
