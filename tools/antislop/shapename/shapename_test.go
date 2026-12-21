package shapename_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/serhii12/keelson/tools/antislop/shapename"
)

func TestReportsNamesThatDescribeStructure(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), shapename.Analyzer, "bad")
}

func TestAllowsAcronymsRoleNamesAndTypeWordsThatDoNotMatchTheType(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), shapename.Analyzer, "good")
}
