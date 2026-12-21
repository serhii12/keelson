package anymap_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"example.com/keelson/tools/antislop/anymap"
)

func TestReportsMapsWithAnyValues(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anymap.Analyzer, "bad")
}

func TestAllowsTypedValuesAndTypeParameterConstraints(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anymap.Analyzer, "good")
}
