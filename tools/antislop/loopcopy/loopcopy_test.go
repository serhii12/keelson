package loopcopy_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/serhii12/keelson/tools/antislop/loopcopy"
)

func TestReportsAccumulatorCopiedEveryIteration(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), loopcopy.Analyzer, "bad")
}

func TestAllowsDirectAppendSnapshotsAndPerIterationCopies(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), loopcopy.Analyzer, "good")
}
