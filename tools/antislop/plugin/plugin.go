// Package plugin registers every antislop analyzer as the golangci-lint module plugin "antislop".
package plugin

import (
	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"

	"github.com/serhii12/keelson/tools/antislop/anyalias"
	"github.com/serhii12/keelson/tools/antislop/anymap"
	"github.com/serhii12/keelson/tools/antislop/anyparam"
	"github.com/serhii12/keelson/tools/antislop/anyresult"
	"github.com/serhii12/keelson/tools/antislop/anyswitch"
	"github.com/serhii12/keelson/tools/antislop/anywiden"
	"github.com/serhii12/keelson/tools/antislop/chainassert"
	"github.com/serhii12/keelson/tools/antislop/loopcopy"
	"github.com/serhii12/keelson/tools/antislop/monkeypatch"
	"github.com/serhii12/keelson/tools/antislop/shapename"
	"github.com/serhii12/keelson/tools/antislop/widenassert"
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
