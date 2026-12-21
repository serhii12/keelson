// Package anymap reports map types whose values are the empty interface.
package anymap

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports map[K]any and map[K]interface{} outside type parameter constraints.
var Analyzer = &analysis.Analyzer{
	Name: "anymap",
	Doc: "report map types whose value type is any or interface{}\n\n" +
		"map[string]any gives callers no contract for its values. Use a struct or a map with a named value type, " +
		"and parse external payloads before insertion. Type parameter constraints are allowed.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	for cur := range check.Root(pass).Preorder((*ast.MapType)(nil)) {
		mt, ok := cur.Node().(*ast.MapType)
		if !ok || !check.IsAny(pass.TypesInfo.TypeOf(mt.Value)) || inConstraint(cur) {
			continue
		}
		r.Report(mt, "map value typed as any gives callers no contract; use a struct or a named value type")
	}
}

func inConstraint(cur inspector.Cursor) bool {
	for c := cur; c.Node() != nil; c = c.Parent() {
		if k := c.ParentEdgeKind(); k == edge.FuncType_TypeParams || k == edge.TypeSpec_TypeParams {
			return true
		}
		if f, ok := c.Node().(*ast.Field); ok && len(f.Names) == 0 && c.Parent().ParentEdgeKind() == edge.InterfaceType_Methods {
			return true
		}
	}
	return false
}
