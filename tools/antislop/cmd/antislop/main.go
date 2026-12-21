// Command antislop runs every antislop analyzer, standalone or as go vet -vettool.
package main

import (
	"golang.org/x/tools/go/analysis/multichecker"

	"github.com/serhii12/keelson/tools/antislop/plugin"
)

func main() {
	multichecker.Main(plugin.Analyzers...)
}
