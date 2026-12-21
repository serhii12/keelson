// Package anyswitch reports type switches and assertions that narrow an any parameter.
package anyswitch

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports runtime type narrowing of a parameter typed as any.
var Analyzer = &analysis.Analyzer{
	Name: "anyswitch",
	Doc: "report type switches and type assertions on a parameter typed as any\n\n" +
		"Narrowing an any parameter by its dynamic type checks representation, not a contract. " +
		"Accept a named type or an interface and branch on the domain value. " +
		"Values that other packages hand out as any, such as ctx.Value or recover, are allowed, " +
		"and so are signatures an imported package dictates and assertions to a type parameter.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	owners := check.NewOwners(pass)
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
		if !ok || !check.IsAny(v.Type()) {
			continue
		}
		for fc := range cur.Enclosing((*ast.FuncDecl)(nil)) {
			fd, ok := fc.Node().(*ast.FuncDecl)
			if !ok || v.Pos() < fd.Type.Params.Pos() || v.Pos() >= fd.Type.Params.End() || owners.Own(fd) {
				continue
			}
			r.Report(ta, "type check on any parameter "+id.Name+" narrows representation, not a contract; accept a named type or an interface")
		}
	}
}
