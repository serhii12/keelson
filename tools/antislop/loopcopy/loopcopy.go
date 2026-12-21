// Package loopcopy reports loops that copy a growing accumulator on every iteration.
package loopcopy

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports acc = append([]T{}, acc...), slices.Clone(acc), maps.Clone(acc) and similar copies inside a loop.
var Analyzer = &analysis.Analyzer{
	Name: "loopcopy",
	Doc: "report loops that reassign an outer accumulator to a copy of itself\n\n" +
		"acc = append(slices.Clone(acc), x) inside a loop copies the whole accumulator each time, which is quadratic. " +
		"Append to or write into the accumulator directly.",
	Run: check.Run(run),
}

var copiers = map[string]bool{
	"slices.Clone":  true,
	"slices.Concat": true,
	"maps.Clone":    true,
	"bytes.Clone":   true,
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	for cur := range check.Root(pass).Preorder((*ast.AssignStmt)(nil)) {
		as, ok := cur.Node().(*ast.AssignStmt)
		if !ok || as.Tok != token.ASSIGN || len(as.Lhs) != len(as.Rhs) {
			continue
		}
		loop := enclosingLoop(cur, as)
		if loop == nil {
			continue
		}
		for i, lhs := range as.Lhs {
			id, ok := ast.Unparen(lhs).(*ast.Ident)
			if !ok {
				continue
			}
			v, ok := pass.TypesInfo.Uses[id].(*types.Var)
			if !ok || v.Pos() >= loop.Pos() {
				continue
			}
			if copies(pass, as.Rhs[i], v) {
				r.Report(as.Rhs[i], "copying accumulator "+id.Name+" on every iteration is quadratic; append to or write into it directly")
			}
		}
	}
}

func enclosingLoop(cur inspector.Cursor, as *ast.AssignStmt) ast.Node {
	for c := range cur.Enclosing((*ast.ForStmt)(nil), (*ast.RangeStmt)(nil), (*ast.FuncLit)(nil), (*ast.FuncDecl)(nil)) {
		var body *ast.BlockStmt
		switch n := c.Node().(type) {
		case *ast.ForStmt:
			body = n.Body
		case *ast.RangeStmt:
			body = n.Body
		default:
			return nil
		}
		if body.Pos() <= as.Pos() && as.End() <= body.End() {
			return c.Node()
		}
	}
	return nil
}

func copies(pass *analysis.Pass, e ast.Expr, v *types.Var) bool {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := typeutil.Callee(pass.TypesInfo, call).(type) {
	case *types.Builtin:
		if fn.Name() != "append" || len(call.Args) == 0 {
			return false
		}
		if call.Ellipsis.IsValid() && len(call.Args) == 2 && empty(pass, call.Args[0]) && is(pass, call.Args[1], v) {
			return true
		}
		return copies(pass, call.Args[0], v)
	case *types.Func:
		if !copiers[fn.FullName()] {
			return false
		}
		for _, a := range call.Args {
			if is(pass, a, v) {
				return true
			}
		}
	}
	return false
}

func is(pass *analysis.Pass, e ast.Expr, v *types.Var) bool {
	id, ok := ast.Unparen(e).(*ast.Ident)
	return ok && pass.TypesInfo.Uses[id] == v
}

func empty(pass *analysis.Pass, e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.CompositeLit:
		return len(e.Elts) == 0
	case *ast.Ident:
		return pass.TypesInfo.Types[e].IsNil()
	case *ast.CallExpr:
		return len(e.Args) == 1 && pass.TypesInfo.Types[e.Fun].IsType() && pass.TypesInfo.Types[e.Args[0]].IsNil()
	}
	return false
}
