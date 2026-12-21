package anyalias_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/serhii12/keelson/tools/antislop/anyalias"
)

func TestReportsTypesThatResolveToAny(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anyalias.Analyzer, "bad")
}

func TestAllowsInterfacesWithMethodsOrTypeSets(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anyalias.Analyzer, "good")
}
