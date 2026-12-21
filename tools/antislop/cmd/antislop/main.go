// Command antislop runs every antislop analyzer, standalone or as go vet -vettool.
package main

import (
	"golang.org/x/tools/go/analysis/multichecker"

	"example.com/keelson/tools/antislop/plugin"
)

func main() {
	multichecker.Main(plugin.Analyzers...)
}
