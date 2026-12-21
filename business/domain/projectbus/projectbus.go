// Package projectbus is the example business domain. Copy its shape for a new domain.
package projectbus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/sdk/order"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/types/name"
)

// Errors returned by Business.
var (
	ErrNotFound        = errors.New("project not found")
	ErrExists          = errors.New("project already exists")
	ErrVersionConflict = errors.New("project was changed by someone else")
)

// Project is a project inside one tenant.
type Project struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	OwnerID     uuid.UUID
	Name        name.Name
	Description string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Version     int
}

// NewProject holds the fields Create needs.
type NewProject struct {
	OwnerID     uuid.UUID
	Name        name.Name
	Description string
}

// UpdateProject holds the fields to change. Nil means unchanged.
type UpdateProject struct {
	Name        *name.Name
	Description *string
}

// Filter narrows a query.
type Filter struct {
	NameContains string
}

// Overview is the tenant's project counts. Mine counts the caller's projects.
type Overview struct {
	Total        int
	Mine         int
	ChangedSince int
}

// Fields a query can be ordered by. The store maps them to columns.
const (
	OrderByCreated = "created"
	OrderByName    = "name"
)

// DefaultOrderBy is newest first.
var DefaultOrderBy = order.By{Field: OrderByCreated, Desc: true}

// Storer is the persistence port.
type Storer interface {
	Create(ctx context.Context, p Project) error
	Update(ctx context.Context, p Project, expectVersion int) error
	Delete(ctx context.Context, tenantID, id uuid.UUID) error
	QueryByID(ctx context.Context, tenantID, id uuid.UUID) (Project, error)
	Query(ctx context.Context, tenantID uuid.UUID, f Filter, o order.By, pg page.Page) ([]Project, error)
	Overview(ctx context.Context, tenantID, ownerID uuid.UUID, since time.Time) (Overview, error)
}

// ExtBusiness is the project API. Extensions wrap it to add work such as
// tracing or audit around each call.
type ExtBusiness interface {
	Create(ctx context.Context, tenantID uuid.UUID, np NewProject) (Project, error)
	Update(ctx context.Context, p Project, up UpdateProject, expectVersion int) (Project, error)
	Delete(ctx context.Context, actorID uuid.UUID, p Project) error
	QueryByID(ctx context.Context, tenantID, id uuid.UUID) (Project, error)
	Query(ctx context.Context, tenantID uuid.UUID, f Filter, o order.By, pg page.Page) ([]Project, *page.Cursor, error)
	Overview(ctx context.Context, tenantID, ownerID uuid.UUID, since time.Time) (Overview, error)
}

// Extension wraps one layer around an ExtBusiness.
type Extension func(ExtBusiness) ExtBusiness

// Business is the project API.
type Business struct {
	store Storer
	now   func() time.Time
}

// New returns the Business wrapped in exts. The first extension is the
// outermost, as with middleware.
func New(store Storer, exts ...Extension) ExtBusiness {
	b := ExtBusiness(&Business{store: store, now: time.Now})
	for _, ext := range slices.Backward(exts) {
		b = ext(b)
	}
	return b
}

// Create adds a project.
func (b *Business) Create(ctx context.Context, tenantID uuid.UUID, np NewProject) (Project, error) {
	now := b.now().UTC().Truncate(time.Microsecond) // Postgres keeps microseconds
	p := Project{
		ID:          uuid.NewV7(),
		TenantID:    tenantID,
		OwnerID:     np.OwnerID,
		Name:        np.Name,
		Description: np.Description,
		CreatedAt:   now,
		UpdatedAt:   now,
		Version:     1,
	}
	if err := b.store.Create(ctx, p); err != nil {
		return Project{}, fmt.Errorf("create: %w", err)
	}
	return p, nil
}

// Update changes a project if it is still at expectVersion.
func (b *Business) Update(ctx context.Context, p Project, up UpdateProject, expectVersion int) (Project, error) {
	if p.Version != expectVersion {
		return Project{}, ErrVersionConflict
	}
	if up.Name != nil {
		p.Name = *up.Name
	}
	if up.Description != nil {
		p.Description = *up.Description
	}
	p.UpdatedAt = b.now().UTC().Truncate(time.Microsecond)

	if err := b.store.Update(ctx, p, expectVersion); err != nil {
		return Project{}, fmt.Errorf("update: %w", err)
	}
	p.Version++
	return p, nil
}

// Delete removes a project.
func (b *Business) Delete(ctx context.Context, _ uuid.UUID, p Project) error {
	return b.store.Delete(ctx, p.TenantID, p.ID)
}

// QueryByID returns one project in the tenant.
func (b *Business) QueryByID(ctx context.Context, tenantID, id uuid.UUID) (Project, error) {
	return b.store.QueryByID(ctx, tenantID, id)
}

// Query returns one page and the cursor for the next page, if any.
func (b *Business) Query(ctx context.Context, tenantID uuid.UUID, f Filter, o order.By, pg page.Page) ([]Project, *page.Cursor, error) {
	want := pg.Limit
	pg.Limit++ // read one extra row to know whether a next page exists

	ps, err := b.store.Query(ctx, tenantID, f, o, pg)
	if err != nil {
		return nil, nil, fmt.Errorf("query: %w", err)
	}
	if len(ps) <= want {
		return ps, nil, nil
	}

	ps = ps[:want]
	last := ps[len(ps)-1]
	next := page.Cursor{ID: last.ID.String(), Value: CursorValue(last, o.Field)}
	return ps, &next, nil
}

// Overview counts the tenant's projects, those ownerID owns, and those changed since since.
func (b *Business) Overview(ctx context.Context, tenantID, ownerID uuid.UUID, since time.Time) (Overview, error) {
	o, err := b.store.Overview(ctx, tenantID, ownerID, since)
	if err != nil {
		return Overview{}, fmt.Errorf("overview: %w", err)
	}
	return o, nil
}

// CursorValue returns the sort value of p for field.
func CursorValue(p Project, f string) string {
	if f == OrderByName {
		return p.Name.String()
	}
	return p.CreatedAt.Format(time.RFC3339Nano)
}
