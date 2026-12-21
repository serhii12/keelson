// Package monkeypatch reports tests that replace package-level functions or interface values.
package monkeypatch

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports assignments in _test.go files to package-level func or interface variables declared outside tests.
var Analyzer = &analysis.Analyzer{
	Name: "monkeypatch",
	Doc: "report tests that overwrite package-level func or interface variables\n\n" +
		"timeNow = fakeNow in a test swaps a hidden global, so the test passes against wiring production never uses " +
		"and parallel tests race. Pass the dependency in through a parameter, a struct field or an interface.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	for cur := range check.Root(pass).Preorder((*ast.AssignStmt)(nil)) {
		as, ok := cur.Node().(*ast.AssignStmt)
		if !ok || as.Tok != token.ASSIGN || !check.IsTestFile(pass, as.Pos()) {
			continue
		}
		for _, lhs := range as.Lhs {
			var id *ast.Ident
			switch l := ast.Unparen(lhs).(type) {
			case *ast.Ident:
				id = l
			case *ast.SelectorExpr:
				id = l.Sel
			default:
				continue
			}
			v, ok := pass.TypesInfo.Uses[id].(*types.Var)
			if !ok || !seam(pass, v) {
				continue
			}
			r.Report(lhs, "test replaces package-level "+v.Name()+"; pass the dependency in instead of patching a global")
		}
	}
}

func seam(pass *analysis.Pass, v *types.Var) bool {
	if v.IsField() || v.Pkg() == nil || v.Parent() != v.Pkg().Scope() {
		return false
	}
	if f := pass.Fset.File(v.Pos()); f == nil || check.IsTestFile(pass, v.Pos()) {
		return false
	}
	switch u := v.Type().Underlying().(type) {
	case *types.Signature:
		return true
	case *types.Interface:
		return !u.Empty() && !types.Identical(v.Type(), types.Universe.Lookup("error").Type())
	}
	return false
}
