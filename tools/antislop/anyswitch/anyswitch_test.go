package anyswitch_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/serhii12/keelson/tools/antislop/anyswitch"
)

func TestReportsTypeChecksOnAnyParameters(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anyswitch.Analyzer, "bad")
}

func TestAllowsBoundaryValuesInterfacesAndScanners(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), anyswitch.Analyzer, "good")
}
