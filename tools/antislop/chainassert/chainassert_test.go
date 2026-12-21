package chainassert_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"example.com/keelson/tools/antislop/chainassert"
)

func TestReportsChainedAndWidenedInPlaceAssertions(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), chainassert.Analyzer, "bad")
}

func TestAllowsGenericAndSingleAssertions(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), chainassert.Analyzer, "good")
}
