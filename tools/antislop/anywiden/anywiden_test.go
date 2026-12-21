package anywiden_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/serhii12/keelson/tools/antislop/anywiden"
)

func TestReportsConcreteValuesStoredInAnyVariables(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anywiden.Analyzer, "bad")
}

func TestAllowsNilInterfacesGenericsAndFields(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anywiden.Analyzer, "good")
}
