package monkeypatch_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/serhii12/keelson/tools/antislop/monkeypatch"
)

func TestReportsTestsThatReplacePackageFuncsAndInterfaces(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), monkeypatch.Analyzer, "bad")
}

func TestAllowsTestOwnedVarsPlainValuesAndProductionAssignments(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), monkeypatch.Analyzer, "good")
}
