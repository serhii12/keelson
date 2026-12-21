// Package anyparam reports function parameters typed as the empty interface.
package anyparam

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports parameters typed as any or interface{}.
var Analyzer = &analysis.Analyzer{
	Name: "anyparam",
	Doc: "report parameters typed as any or interface{}\n\n" +
		"A parameter of type any leaves its input unparsed. Accept a named type, an interface with the needed methods, " +
		"or a type parameter. Variadic ...any and methods that satisfy an imported interface are allowed.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	owners := check.NewOwners(pass)
	for cur := range check.Root(pass).Preorder((*ast.FuncDecl)(nil), (*ast.InterfaceType)(nil), (*ast.TypeSpec)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.FuncDecl:
			if !owners.Own(n) {
				params(pass, r, n.Type)
			}
		case *ast.InterfaceType:
			for _, m := range n.Methods.List {
				if ft, ok := m.Type.(*ast.FuncType); ok {
					params(pass, r, ft)
				}
			}
		case *ast.TypeSpec:
			if ft, ok := n.Type.(*ast.FuncType); ok {
				params(pass, r, ft)
			}
		}
	}
}

func params(pass *analysis.Pass, r *check.Reporter, ft *ast.FuncType) {
	for _, f := range ft.Params.List {
		if _, variadic := f.Type.(*ast.Ellipsis); variadic {
			continue
		}
		if check.IsAny(pass.TypesInfo.TypeOf(f.Type)) {
			r.Report(f.Type, "parameter typed as any leaves its input unparsed; accept a named type, an interface with the needed methods, or a type parameter")
		}
	}
}
