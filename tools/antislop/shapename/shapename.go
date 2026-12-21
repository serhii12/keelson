// Package shapename reports names that describe a value's structure instead of its role.
package shapename

import (
	"go/ast"
	"go/types"
	"strings"
	"unicode"

	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/internal/check"
)

// Analyzer reports "shape" in names, Map, Slice, Array and Ptr suffixes that repeat a variable's type, and IFoo, FooStruct, FooInterface and FooImpl type names.
var Analyzer = &analysis.Analyzer{
	Name: "shapename",
	Doc: "report names that describe structure instead of role\n\n" +
		"userShape, userMap of a map, idSlice of a slice, nodePtr of a pointer, UserStruct, ReaderInterface, IReader and ServerImpl " +
		"say what the compiler already knows. Name the value for its role in the domain.",
	Run: check.Run(run),
}

var kindSuffixes = map[string]func(types.Type) bool{
	"Map":   func(t types.Type) bool { _, ok := t.Underlying().(*types.Map); return ok },
	"Slice": func(t types.Type) bool { _, ok := t.Underlying().(*types.Slice); return ok },
	"Array": func(t types.Type) bool { _, ok := t.Underlying().(*types.Array); return ok },
	"Ptr":   func(t types.Type) bool { _, ok := t.Underlying().(*types.Pointer); return ok },
}

func run(pass *analysis.Pass) {
	r := check.NewReporter(pass)
	for cur := range check.Root(pass).Preorder((*ast.Ident)(nil)) {
		id, ok := cur.Node().(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		if why := reason(pass.TypesInfo.Defs[id]); why != "" {
			r.Report(id, why)
		}
	}
}

func reason(obj types.Object) string {
	if obj == nil {
		return ""
	}
	name := obj.Name()
	if strings.Contains(strings.ToLower(name), "shape") {
		return `"shape" in ` + name + " describes structure; name it for its domain role"
	}
	switch obj := obj.(type) {
	case *types.Var:
		if obj.Embedded() {
			return ""
		}
		for word, matches := range kindSuffixes {
			if endsWithWord(name, word) && matches(obj.Type()) {
				return name + ` repeats its type with "` + word + `"; name it for what it holds`
			}
		}
	case *types.TypeName:
		_, isIface := obj.Type().Underlying().(*types.Interface)
		_, isStruct := obj.Type().Underlying().(*types.Struct)
		switch {
		case isIface && hungarian(name):
			return name + " uses an I prefix; name the interface for its behavior"
		case isIface && endsWithWord(name, "Interface"):
			return name + ` repeats "Interface"; name the interface for its behavior`
		case isStruct && endsWithWord(name, "Struct"):
			return name + ` repeats "Struct"; name the type for its role`
		case endsWithWord(name, "Impl"):
			return name + ` ends in "Impl"; name the type for what makes this implementation different`
		}
	}
	return ""
}

func endsWithWord(name, word string) bool {
	return len(name) > len(word) && strings.HasSuffix(name, word)
}

func hungarian(name string) bool {
	runes := []rune(name)
	return len(runes) > 2 && runes[0] == 'I' && unicode.IsUpper(runes[1]) && unicode.IsLower(runes[2])
}
