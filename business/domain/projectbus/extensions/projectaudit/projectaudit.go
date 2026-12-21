// Package projectaudit wraps projectbus with an audit row for each write, so
// every create, update and delete says whether a person or an agent did it.
package projectaudit

import (
	"context"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/projectbus"
	"github.com/serhii12/keelson/business/sdk/order"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/types/actor"
	"github.com/serhii12/keelson/foundation/otel"
)

// Extension records an audit event after each successful write.
type Extension struct {
	bus    projectbus.ExtBusiness
	audit  *auditbus.Business
	userID uuid.UUID
	actor  actor.Actor
	ip     string
}

// NewExtension returns the audit extension for one caller from ip. Give it
// an audit business on the same transaction as the project store, so the
// row commits with the write.
func NewExtension(audit *auditbus.Business, userID uuid.UUID, a actor.Actor, ip string) projectbus.Extension {
	return func(bus projectbus.ExtBusiness) projectbus.ExtBusiness {
		return &Extension{bus: bus, audit: audit, userID: userID, actor: a, ip: ip}
	}
}

func (ext *Extension) record(ctx context.Context, p projectbus.Project, action string) error {
	return ext.audit.Record(ctx, auditbus.Event{
		TenantID: p.TenantID,
		UserID:   ext.userID,
		Actor:    ext.actor,
		Action:   action,
		Subject:  p.ID.String(),
		Outcome:  "success",
		IP:       ext.ip,
		TraceID:  otel.TraceID(ctx),
	})
}

// Create creates the project and records project.create.
func (ext *Extension) Create(ctx context.Context, tenantID uuid.UUID, np projectbus.NewProject) (projectbus.Project, error) {
	p, err := ext.bus.Create(ctx, tenantID, np)
	if err != nil {
		return projectbus.Project{}, err
	}
	return p, ext.record(ctx, p, "project.create")
}

// Update updates the project and records project.update.
func (ext *Extension) Update(ctx context.Context, p projectbus.Project, up projectbus.UpdateProject, expectVersion int) (projectbus.Project, error) {
	p, err := ext.bus.Update(ctx, p, up, expectVersion)
	if err != nil {
		return projectbus.Project{}, err
	}
	return p, ext.record(ctx, p, "project.update")
}

// Delete deletes the project and records project.delete.
func (ext *Extension) Delete(ctx context.Context, actorID uuid.UUID, p projectbus.Project) error {
	if err := ext.bus.Delete(ctx, actorID, p); err != nil {
		return err
	}
	return ext.record(ctx, p, "project.delete")
}

// QueryByID implements projectbus.ExtBusiness without audit.
func (ext *Extension) QueryByID(ctx context.Context, tenantID, id uuid.UUID) (projectbus.Project, error) {
	return ext.bus.QueryByID(ctx, tenantID, id)
}

// Query implements projectbus.ExtBusiness without audit.
func (ext *Extension) Query(ctx context.Context, tenantID uuid.UUID, f projectbus.Filter, o order.By, pg page.Page) ([]projectbus.Project, *page.Cursor, error) {
	return ext.bus.Query(ctx, tenantID, f, o, pg)
}

// Overview implements projectbus.ExtBusiness without audit.
func (ext *Extension) Overview(ctx context.Context, tenantID, ownerID uuid.UUID, since time.Time) (projectbus.Overview, error) {
	return ext.bus.Overview(ctx, tenantID, ownerID, since)
}
