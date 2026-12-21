package anyparam_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"example.com/keelson/tools/antislop/anyparam"
)

func TestReportsAnyParametersAndAllowWithoutReason(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anyparam.Analyzer, "bad")
}

func TestAllowsVariadicGenericOwnedAndExplainedParameters(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anyparam.Analyzer, "good")
}
