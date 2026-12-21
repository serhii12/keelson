// Package anyresult reports function results typed as the empty interface.
package anyresult

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports results typed as any or interface{}.
var Analyzer = &analysis.Analyzer{
	Name: "anyresult",
	Doc: "report results typed as any or interface{}\n\n" +
		"A result of type any pushes parsing onto every caller. Return a named type. " +
		"Methods that satisfy an imported interface, such as context.Context.Value, are allowed.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	owners := check.NewOwners(pass)
	for cur := range check.Root(pass).Preorder((*ast.FuncDecl)(nil), (*ast.InterfaceType)(nil), (*ast.TypeSpec)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.FuncDecl:
			if !owners.Own(n) {
				results(pass, r, n.Type)
			}
		case *ast.InterfaceType:
			for _, m := range n.Methods.List {
				if ft, ok := m.Type.(*ast.FuncType); ok {
					results(pass, r, ft)
				}
			}
		case *ast.TypeSpec:
			if ft, ok := n.Type.(*ast.FuncType); ok {
				results(pass, r, ft)
			}
		}
	}
}

func results(pass *analysis.Pass, r *check.Reporter, ft *ast.FuncType) {
	if ft.Results == nil {
		return
	}
	for _, f := range ft.Results.List {
		if check.IsAny(pass.TypesInfo.TypeOf(f.Type)) {
			r.Report(f.Type, "result typed as any makes every caller parse it; return a named type")
		}
	}
}
