package projectbus_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/serhii12/keelson/business/domain/projectbus"
	"github.com/serhii12/keelson/business/domain/projectbus/stores/projectdb"
	"github.com/serhii12/keelson/business/sdk/dbtest"
)

type recorder struct {
	projectbus.ExtBusiness
	name string
	log  *[]string
}

func (r recorder) QueryByID(ctx context.Context, tenantID, id uuid.UUID) (projectbus.Project, error) {
	*r.log = append(*r.log, r.name+" in")
	defer func() { *r.log = append(*r.log, r.name+" out") }()
	return r.ExtBusiness.QueryByID(ctx, tenantID, id)
}

func TestFirstExtensionIsOutermost(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	var log []string
	ext := func(name string) projectbus.Extension {
		return func(b projectbus.ExtBusiness) projectbus.ExtBusiness {
			return recorder{ExtBusiness: b, name: name, log: &log}
		}
	}

	b := projectbus.New(projectdb.New(db.Pool), ext("trace"), ext("audit"))
	if _, err := b.QueryByID(t.Context(), uuid.NewV7(), uuid.NewV7()); err == nil {
		t.Fatal("a missing project must not be found")
	}

	want := []string{"trace in", "audit in", "audit out", "trace out"}
	if len(log) != len(want) {
		t.Fatalf("calls = %v, want %v", log, want)
	}
	for i := range want {
		if log[i] != want[i] {
			t.Fatalf("calls = %v, want %v: the first extension must wrap the others, as middleware does", log, want)
		}
	}
}
