// Package anyalias reports type declarations that hide the empty interface behind a name.
package anyalias

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports type aliases and defined types whose type is any or interface{}.
var Analyzer = &analysis.Analyzer{
	Name: "anyalias",
	Doc: "report type declarations that resolve to any or interface{}\n\n" +
		"type Payload = any and type Payload interface{} make an unparsed value look like a domain type. " +
		"Keep any visible at the parsing boundary, or declare the methods the value must have.",
	Run: check.Run(run),
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	for cur := range check.Root(pass).Preorder((*ast.TypeSpec)(nil)) {
		if ts, ok := cur.Node().(*ast.TypeSpec); ok && check.IsAny(pass.TypesInfo.TypeOf(ts.Type)) {
			r.Report(ts.Name, "type "+ts.Name.Name+" hides any; keep any visible at the parsing boundary or declare the needed methods")
		}
	}
}
