// Package chainassert reports type assertions that fabricate evidence by asserting twice or by widening first.
package chainassert

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports x.(A).(B) and I(x).(T) where x already has a concrete type.
var Analyzer = &analysis.Analyzer{
	Name: "chainassert",
	Doc: "report chained type assertions and assertions on a value widened in place\n\n" +
		"x.(A).(B) and any(x).(T) with a concrete x discard the type the compiler already knows. " +
		"Keep the precise type. Assertions from or to a type that mentions a type parameter are allowed, because generic code has no other way to reach it.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	for cur := range check.Root(pass).Preorder((*ast.TypeAssertExpr)(nil)) {
		ta, ok := cur.Node().(*ast.TypeAssertExpr)
		if !ok || check.AssertsToTypeParam(pass.TypesInfo, cur) {
			continue
		}
		switch x := ast.Unparen(ta.X).(type) {
		case *ast.TypeAssertExpr:
			if x.Type != nil {
				r.Report(ta, "chained type assertion discards type evidence; assert once to the type you need")
			}
		case *ast.CallExpr:
			if len(x.Args) != 1 || !pass.TypesInfo.Types[x.Fun].IsType() || !types.IsInterface(pass.TypesInfo.TypeOf(x.Fun)) {
				continue
			}
			if t := pass.TypesInfo.TypeOf(x.Args[0]); check.IsConcrete(t) {
				r.Report(ta, "converting a "+types.TypeString(t, types.RelativeTo(pass.Pkg))+" to an interface and asserting it back discards a type the compiler already knows")
			}
		}
	}
}
