// Package userbus owns users, tenants and memberships. A user is global and
// can belong to many tenants.
package userbus

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/types/actor"
	"github.com/serhii12/keelson/foundation/otel"
)

// Errors returned by Business.
var (
	ErrNotFound      = errors.New("user not found")
	ErrExists        = errors.New("user already exists")
	ErrNotMember     = errors.New("user is not a member of the tenant")
	ErrDisabled      = errors.New("user is disabled")
	ErrUnknownTenant = errors.New("tenant not found")
)

// Role is a member's role in a tenant.
type Role string

// Roles.
const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// CanAdmin reports whether the role may manage other people's resources.
func (r Role) CanAdmin() bool { return r == RoleOwner || r == RoleAdmin }

// User is a person.
type User struct {
	ID        uuid.UUID
	Issuer    string
	Subject   string
	Email     string
	Name      string
	Disabled  bool
	CreatedAt time.Time
}

// Membership is one user's role in one tenant.
type Membership struct {
	TenantID   uuid.UUID
	TenantName string
	UserID     uuid.UUID
	Role       Role
}

// Storer is the persistence port.
type Storer interface {
	WithinTx(ctx context.Context, fn func(Storer) error) error
	QueryByIdentity(ctx context.Context, issuer, subject string) (User, error)
	QueryByID(ctx context.Context, id uuid.UUID) (User, error)
	Create(ctx context.Context, u User) error
	CreateTenant(ctx context.Context, id uuid.UUID, name string) error
	// InTenant scopes the store's transaction to one tenant. Writes to a
	// tenant's rows need it.
	InTenant(ctx context.Context, tenantID uuid.UUID) error
	AddMembership(ctx context.Context, m Membership) error
	Memberships(ctx context.Context, userID uuid.UUID) ([]Membership, error)
	Membership(ctx context.Context, tenantID, userID uuid.UUID) (Membership, error)
	// Audit records e in the store's transaction, so it commits with the change.
	Audit(ctx context.Context, e auditbus.Event) error
}

// Business is the user API.
type Business struct {
	store Storer
	now   func() time.Time
}

// New returns a Business.
func New(store Storer) *Business { return &Business{store: store, now: time.Now} }

// Identity is what the identity provider asserts after sign-in.
type Identity struct {
	Issuer  string
	Subject string
	Email   string
	Name    string
}

// SignIn returns the user for id, creating the user, a personal tenant and
// an owner membership on first sign-in, in one transaction. Two first
// sign-ins of one person can race. The loser retries and finds the user.
func (b *Business) SignIn(ctx context.Context, id Identity) (User, []Membership, error) {
	u, ms, err := b.signIn(ctx, id)
	if errors.Is(err, ErrExists) {
		u, ms, err = b.signIn(ctx, id)
	}
	return u, ms, err
}

func (b *Business) signIn(ctx context.Context, id Identity) (User, []Membership, error) {
	var u User
	var ms []Membership

	txErr := b.store.WithinTx(ctx, func(s Storer) error {
		var err error
		u, err = s.QueryByIdentity(ctx, id.Issuer, id.Subject)
		if errors.Is(err, ErrNotFound) {
			u = User{ID: uuid.NewV7(), Issuer: id.Issuer, Subject: id.Subject, Email: id.Email, Name: id.Name, CreatedAt: b.now()}
			err = createWithTenant(ctx, s, u, personalTenantName(id))
		}
		if err != nil {
			return err
		}

		if u.Disabled {
			return ErrDisabled
		}
		ms, err = s.Memberships(ctx, u.ID)
		return err
	})
	if txErr != nil {
		return User{}, nil, fmt.Errorf("signin: %w", txErr)
	}
	return u, ms, nil
}

func createWithTenant(ctx context.Context, s Storer, u User, tenantName string) error {
	if err := s.Create(ctx, u); err != nil {
		return err
	}
	tenantID := uuid.NewV7()
	if err := s.CreateTenant(ctx, tenantID, tenantName); err != nil {
		return err
	}
	if err := s.InTenant(ctx, tenantID); err != nil {
		return err
	}
	return s.AddMembership(ctx, Membership{TenantID: tenantID, UserID: u.ID, Role: RoleOwner})
}

func personalTenantName(id Identity) string {
	if id.Name != "" {
		return id.Name + "'s workspace"
	}
	return "Personal workspace"
}

// QueryByID returns a user.
func (b *Business) QueryByID(ctx context.Context, id uuid.UUID) (User, error) {
	return b.store.QueryByID(ctx, id)
}

// QueryByIdentity returns the user for an issuer and subject.
func (b *Business) QueryByIdentity(ctx context.Context, issuer, subject string) (User, error) {
	return b.store.QueryByIdentity(ctx, issuer, subject)
}

// Memberships returns every tenant the user belongs to.
func (b *Business) Memberships(ctx context.Context, userID uuid.UUID) ([]Membership, error) {
	return b.store.Memberships(ctx, userID)
}

// Membership returns the user's role in a tenant, or ErrNotMember.
func (b *Business) Membership(ctx context.Context, tenantID, userID uuid.UUID) (Membership, error) {
	return b.store.Membership(ctx, tenantID, userID)
}

// Grant adds a user to a tenant or changes their role. By is the person who
// made the change, and Actor says whether a person or an agent did it.
type Grant struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Role     Role
	By       uuid.UUID
	Actor    actor.Actor
	IP       string
}

// Invite adds an existing user to a tenant, or changes their role, and
// audits it as membership.grant in the same transaction.
func (b *Business) Invite(ctx context.Context, g Grant) error {
	err := b.store.WithinTx(ctx, func(s Storer) error {
		if err := s.InTenant(ctx, g.TenantID); err != nil {
			return err
		}
		if err := s.AddMembership(ctx, Membership{TenantID: g.TenantID, UserID: g.UserID, Role: g.Role}); err != nil {
			return err
		}
		return s.Audit(ctx, auditbus.Event{
			TenantID: g.TenantID, UserID: g.By, Actor: g.Actor, Action: "membership.grant", Outcome: string(g.Role),
			Subject: g.UserID.String(), IP: g.IP, TraceID: otel.TraceID(ctx),
		})
	})
	if err != nil {
		return fmt.Errorf("invite: %w", err)
	}
	return nil
}
