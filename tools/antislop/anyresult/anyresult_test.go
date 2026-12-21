package anyresult_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/serhii12/keelson/tools/antislop/anyresult"
)

func TestReportsAnyResults(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anyresult.Analyzer, "bad")
}

func TestAllowsNamedGenericAndImportedInterfaceResults(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anyresult.Analyzer, "good")
}
