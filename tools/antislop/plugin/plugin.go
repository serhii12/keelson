// Package plugin registers every antislop analyzer as the golangci-lint module plugin "antislop".
package plugin

import (
	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"

	"example.com/keelson/tools/antislop/anyalias"
	"example.com/keelson/tools/antislop/anymap"
	"example.com/keelson/tools/antislop/anyparam"
	"example.com/keelson/tools/antislop/anyresult"
	"example.com/keelson/tools/antislop/anyswitch"
	"example.com/keelson/tools/antislop/anywiden"
	"example.com/keelson/tools/antislop/chainassert"
	"example.com/keelson/tools/antislop/loopcopy"
	"example.com/keelson/tools/antislop/monkeypatch"
	"example.com/keelson/tools/antislop/shapename"
	"example.com/keelson/tools/antislop/widenassert"
)

// Analyzers is every antislop analyzer, in the order the command and the plugin run them.
var Analyzers = []*analysis.Analyzer{
	anyalias.Analyzer,
	anymap.Analyzer,
	anyparam.Analyzer,
	anyresult.Analyzer,
	anyswitch.Analyzer,
	anywiden.Analyzer,
	chainassert.Analyzer,
	loopcopy.Analyzer,
	monkeypatch.Analyzer,
	shapename.Analyzer,
	widenassert.Analyzer,
}

func init() {
	register.Plugin("antislop", func(any) (register.LinterPlugin, error) { return linter{}, nil })
}

type linter struct{}

func (linter) BuildAnalyzers() ([]*analysis.Analyzer, error) { return Analyzers, nil }

func (linter) GetLoadMode() string { return register.LoadModeTypesInfo }
