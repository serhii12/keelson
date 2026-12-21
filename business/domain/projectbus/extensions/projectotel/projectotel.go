// Package projectotel wraps projectbus with one span per business call.
package projectotel

import (
	"context"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/domain/projectbus"
	"github.com/serhii12/keelson/business/sdk/order"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/foundation/otel"
)

// Extension adds a span around each projectbus call.
type Extension struct {
	bus projectbus.ExtBusiness
}

// NewExtension returns the tracing extension.
func NewExtension() projectbus.Extension {
	return func(bus projectbus.ExtBusiness) projectbus.ExtBusiness {
		return &Extension{bus: bus}
	}
}

// Create implements projectbus.ExtBusiness.
func (ext *Extension) Create(ctx context.Context, tenantID uuid.UUID, np projectbus.NewProject) (projectbus.Project, error) {
	ctx, span := otel.AddSpan(ctx, "business.projectbus.create")
	defer span.End()
	return ext.bus.Create(ctx, tenantID, np)
}

// Update implements projectbus.ExtBusiness.
func (ext *Extension) Update(ctx context.Context, p projectbus.Project, up projectbus.UpdateProject, expectVersion int) (projectbus.Project, error) {
	ctx, span := otel.AddSpan(ctx, "business.projectbus.update")
	defer span.End()
	return ext.bus.Update(ctx, p, up, expectVersion)
}

// Delete implements projectbus.ExtBusiness.
func (ext *Extension) Delete(ctx context.Context, actorID uuid.UUID, p projectbus.Project) error {
	ctx, span := otel.AddSpan(ctx, "business.projectbus.delete")
	defer span.End()
	return ext.bus.Delete(ctx, actorID, p)
}

// QueryByID implements projectbus.ExtBusiness.
func (ext *Extension) QueryByID(ctx context.Context, tenantID, id uuid.UUID) (projectbus.Project, error) {
	ctx, span := otel.AddSpan(ctx, "business.projectbus.querybyid")
	defer span.End()
	return ext.bus.QueryByID(ctx, tenantID, id)
}

// Query implements projectbus.ExtBusiness.
func (ext *Extension) Query(ctx context.Context, tenantID uuid.UUID, f projectbus.Filter, o order.By, pg page.Page) ([]projectbus.Project, *page.Cursor, error) {
	ctx, span := otel.AddSpan(ctx, "business.projectbus.query")
	defer span.End()
	return ext.bus.Query(ctx, tenantID, f, o, pg)
}

// Overview implements projectbus.ExtBusiness.
func (ext *Extension) Overview(ctx context.Context, tenantID, ownerID uuid.UUID, since time.Time) (projectbus.Overview, error) {
	ctx, span := otel.AddSpan(ctx, "business.projectbus.overview")
	defer span.End()
	return ext.bus.Overview(ctx, tenantID, ownerID, since)
}
