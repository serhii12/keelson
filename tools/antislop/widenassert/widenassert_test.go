package widenassert_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/serhii12/keelson/tools/antislop/widenassert"
)

func TestReportsLocalsWidenedThenAssertedBack(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), widenassert.Analyzer, "bad")
}

func TestAllowsReassignedAddressedGenericAndBoundaryLocals(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), widenassert.Analyzer, "good")
}
