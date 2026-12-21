// Package agentbus runs agents as background work. A run is a row, each
// model turn is one job, and every message is stored, so a run survives a
// crash and can wait for a person to approve a tool call.
package agentbus

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/types/actor"
)

// TurnJob is the job kind that runs one turn of a run.
const TurnJob = "agent.turn"

// TurnPayload is the payload of a TurnJob.
type TurnPayload struct {
	RunID uuid.UUID `json:"run_id"`
}

// Errors returned by Business.
var (
	ErrNotFound   = errors.New("agent run not found")
	ErrExists     = errors.New("agent run already exists")
	ErrNotWaiting = errors.New("agent run is not waiting for approval")
	ErrDecided    = errors.New("approval is already decided")
	ErrFinished   = errors.New("agent run is finished")
	ErrNotHuman   = errors.New("only a person can decide an approval")
	ErrNotOwner   = errors.New("only the person who started the run can decide its approvals")
	ErrBadMove    = errors.New("agent run cannot move to that status")
	ErrTooMany    = errors.New("the tenant has too many active agent runs")
)

// Run error codes. Clients branch on them; Error holds the text.
const (
	CodeBudgetExceeded = "budget_exceeded"
	CodeTurnLimit      = "turn_limit"
	CodeModelFailed    = "model_failed"
	CodeUnknownAgent   = "unknown_agent"
	CodeAccessRevoked  = "access_revoked"
)

// Status is the state of a run.
type Status string

// Run states.
const (
	StatusQueued          Status = "queued"
	StatusRunning         Status = "running"
	StatusWaitingApproval Status = "waiting_approval"
	StatusDone            Status = "done"
	StatusFailed          Status = "failed"
	StatusCanceled        Status = "canceled"
)

// Finished reports whether the run can change no more.
func (s Status) Finished() bool {
	return s == StatusDone || s == StatusFailed || s == StatusCanceled
}

// moves is every legal status change. Running to running is a worker that
// picks up a turn a crashed worker left. Finished states have no way out.
var moves = map[Status][]Status{
	StatusQueued:          {StatusRunning, StatusWaitingApproval, StatusFailed, StatusCanceled},
	StatusRunning:         {StatusRunning, StatusQueued, StatusWaitingApproval, StatusDone, StatusFailed, StatusCanceled},
	StatusWaitingApproval: {StatusQueued, StatusCanceled},
}

// CanMove reports whether a run in s may move to next.
func (s Status) CanMove(next Status) bool { return slices.Contains(moves[s], next) }

// MoveTo changes the run's status, or returns ErrBadMove.
func (r *Run) MoveTo(next Status) error {
	if !r.Status.CanMove(next) {
		return fmt.Errorf("%w: %s to %s", ErrBadMove, r.Status, next)
	}
	r.Status = next
	return nil
}

// Run is one agent run inside one tenant.
type Run struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	UserID      uuid.UUID
	Agent       string
	Status      Status
	Input       string
	Output      string
	Error       string
	ErrorCode   string
	Turns       int
	Usage       Usage
	CostMicros  int64
	Compactions int
	// Scopes are the starting user's scopes. Tools get at most these.
	Scopes    []string
	ClientID  string
	Context   Context
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Context is the screen the person looked at when the run started. The
// model reads it as data. It never grants a tool or a scope.
type Context struct {
	View        string
	Query       string
	Sort        string
	SelectedIDs []string
}

// IsZero reports whether the client sent no context.
func (c Context) IsZero() bool {
	return c.View == "" && c.Query == "" && c.Sort == "" && len(c.SelectedIDs) == 0
}

// NewRun holds what Start needs.
type NewRun struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Agent    string
	Input    string
	Scopes   []string
	ClientID string
	Context  Context
	// MaxActive caps the tenant's queued and running runs. Zero means no cap.
	MaxActive int
}

// Viewer is who asks for a run. A run exists only for the person who
// started it and for tenant admins; to everyone else it looks missing.
type Viewer struct {
	UserID uuid.UUID
	Admin  bool
}

func (v Viewer) sees(r Run) bool { return v.Admin || r.UserID == v.UserID }

// Decider is the person who approves or denies a tool call.
type Decider struct {
	Viewer
	Kind actor.Kind
}

// Usage is the token count of a run.
type Usage struct {
	InputTokens     int
	OutputTokens    int
	CacheReadTokens int
}

// Add returns the sum of u and o.
func (u Usage) Add(o Usage) Usage {
	return Usage{
		InputTokens:     u.InputTokens + o.InputTokens,
		OutputTokens:    u.OutputTokens + o.OutputTokens,
		CacheReadTokens: u.CacheReadTokens + o.CacheReadTokens,
	}
}

// Role is the author of a message.
type Role string

// Message roles.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolCall is a tool call the model made. Arguments is the JSON text as the
// model wrote it, which can be invalid.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// Message is one stored message of a run. A tool message answers the call
// with ToolCallID. Seq is set by the store and ignored on append.
type Message struct {
	Seq        int
	Role       Role
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
}

// ApprovalStatus is the state of an approval.
type ApprovalStatus string

// Approval states.
const (
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalDenied   ApprovalStatus = "denied"
)

// Approval is a tool call that waits for a person.
type Approval struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	RunID      uuid.UUID
	ToolCallID string
	Tool       string
	Arguments  jsontext.Value
	Status     ApprovalStatus
	DecidedBy  uuid.UUID
	DecidedAt  time.Time
	Applied    bool
	CreatedAt  time.Time
}

// Rating is a person's verdict on a run.
type Rating string

// Ratings.
const (
	RatingUp   Rating = "up"
	RatingDown Rating = "down"
)

// Feedback is one person's rating of a run. A down rating with a corrected
// output can become a regression eval case.
type Feedback struct {
	TenantID        uuid.UUID
	RunID           uuid.UUID
	UserID          uuid.UUID
	Rating          Rating
	Comment         string
	CorrectedOutput string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// RunEvent is the data of the agent_run.finished webhook event. It holds no
// input or output text, so a receiver fetches what it may read through the API.
type RunEvent struct {
	RunID     string `json:"run_id"`
	Agent     string `json:"agent"`
	Status    string `json:"status"`
	ErrorCode string `json:"error_code,omitzero"`
}

// FinishedEvent returns the event data for a finished run.
func FinishedEvent(r Run) RunEvent {
	return RunEvent{RunID: r.ID.String(), Agent: r.Agent, Status: string(r.Status), ErrorCode: r.ErrorCode}
}

// ApprovalEvent is the data of the agent_approval.requested webhook event.
type ApprovalEvent struct {
	RunID      string `json:"run_id"`
	ApprovalID string `json:"approval_id"`
	Tool       string `json:"tool"`
}

// RequestedEvent returns the event data for a new approval.
func RequestedEvent(a Approval) ApprovalEvent {
	return ApprovalEvent{RunID: a.RunID.String(), ApprovalID: a.ID.String(), Tool: a.Tool}
}

// Storer is the persistence port.
type Storer interface {
	CreateRun(ctx context.Context, r Run) error
	UpdateRun(ctx context.Context, r Run) error
	QueryRun(ctx context.Context, tenantID, id uuid.UUID) (Run, error)
	LockRun(ctx context.Context, tenantID, id uuid.UUID) (Run, error)
	// QueryRuns returns runs of ownerID, or of every user when ownerID is nil.
	QueryRuns(ctx context.Context, tenantID, ownerID uuid.UUID, pg page.Page) ([]Run, error)
	AppendMessages(ctx context.Context, tenantID, runID uuid.UUID, msgs []Message) error
	Messages(ctx context.Context, tenantID, runID uuid.UUID) ([]Message, error)
	CreateApproval(ctx context.Context, a Approval) error
	UpdateApproval(ctx context.Context, a Approval) error
	Approvals(ctx context.Context, tenantID, runID uuid.UUID) ([]Approval, error)
	EnqueueTurn(ctx context.Context, tenantID, runID uuid.UUID) error
	// ActiveRuns counts the tenant's queued and running runs. It holds a
	// per-tenant lock until the transaction ends, so two starts cannot both
	// pass the cap.
	ActiveRuns(ctx context.Context, tenantID uuid.UUID) (int, error)
	// Member reports whether the user is still an enabled member of the tenant.
	Member(ctx context.Context, tenantID, userID uuid.UUID) (bool, error)
	Budget(ctx context.Context, tenantID uuid.UUID) (monthlyTokens int64, ok bool, err error)
	TokensSince(ctx context.Context, tenantID uuid.UUID, since time.Time) (int64, error)
	UpsertFeedback(ctx context.Context, f Feedback) (Feedback, error)
	Feedback(ctx context.Context, tenantID, runID uuid.UUID) ([]Feedback, error)
}

// Business is the agent run API for one transaction.
type Business struct {
	store Storer
	now   func() time.Time
}

// New returns a Business.
func New(store Storer) *Business { return &Business{store: store, now: time.Now} }

// Start creates a queued run and enqueues its first turn. It returns
// ErrTooMany when the tenant has nr.MaxActive runs queued or running, so one
// tenant cannot fill the shared worker.
func (b *Business) Start(ctx context.Context, nr NewRun) (Run, error) {
	now := b.now().UTC().Truncate(time.Microsecond)
	tenantID := nr.TenantID
	if nr.MaxActive > 0 {
		n, err := b.store.ActiveRuns(ctx, tenantID)
		if err != nil {
			return Run{}, fmt.Errorf("start: %w", err)
		}
		if n >= nr.MaxActive {
			return Run{}, ErrTooMany
		}
	}
	r := Run{
		ID: uuid.NewV7(), TenantID: tenantID, UserID: nr.UserID, Agent: nr.Agent, Status: StatusQueued,
		Input: nr.Input, Scopes: nr.Scopes, ClientID: nr.ClientID, Context: nr.Context, CreatedAt: now, UpdatedAt: now,
	}
	if err := b.store.CreateRun(ctx, r); err != nil {
		return Run{}, fmt.Errorf("start: %w", err)
	}
	if err := b.store.AppendMessages(ctx, tenantID, r.ID, []Message{{Role: RoleUser, Content: nr.Input}}); err != nil {
		return Run{}, fmt.Errorf("start: %w", err)
	}
	if err := b.store.EnqueueTurn(ctx, tenantID, r.ID); err != nil {
		return Run{}, fmt.Errorf("start: %w", err)
	}
	return r, nil
}

// QueryByID returns one run in the tenant that v may see.
func (b *Business) QueryByID(ctx context.Context, tenantID, id uuid.UUID, v Viewer) (Run, error) {
	r, err := b.store.QueryRun(ctx, tenantID, id)
	if err != nil {
		return Run{}, err
	}
	if !v.sees(r) {
		return Run{}, ErrNotFound
	}
	return r, nil
}

// Query returns one page of the runs v may see, newest first, and the next
// cursor, if any.
func (b *Business) Query(ctx context.Context, tenantID uuid.UUID, v Viewer, pg page.Page) ([]Run, *page.Cursor, error) {
	want := pg.Limit
	pg.Limit++
	owner := v.UserID
	if v.Admin {
		owner = uuid.Nil()
	}
	rs, err := b.store.QueryRuns(ctx, tenantID, owner, pg)
	if err != nil {
		return nil, nil, fmt.Errorf("query: %w", err)
	}
	if len(rs) <= want {
		return rs, nil, nil
	}
	rs = rs[:want]
	last := rs[len(rs)-1]
	return rs, &page.Cursor{ID: last.ID.String(), Value: last.CreatedAt.Format(time.RFC3339Nano)}, nil
}

// Messages returns the stored messages of a run in order.
func (b *Business) Messages(ctx context.Context, tenantID, runID uuid.UUID) ([]Message, error) {
	return b.store.Messages(ctx, tenantID, runID)
}

// Approvals returns the approvals of a run.
func (b *Business) Approvals(ctx context.Context, tenantID, runID uuid.UUID) ([]Approval, error) {
	return b.store.Approvals(ctx, tenantID, runID)
}

// Decide approves or denies one pending tool call. Only the person who
// started the run can decide: the approved call runs with that person's
// rights, and an agent never approves its own call. A tenant admin sees the
// run but gets ErrNotOwner. When no call is left pending, the run is queued
// for its next turn.
func (b *Business) Decide(ctx context.Context, tenantID, runID, approvalID uuid.UUID, d Decider, approved bool) (Run, error) {
	if d.Kind != actor.Human {
		return Run{}, ErrNotHuman
	}
	r, err := b.store.LockRun(ctx, tenantID, runID)
	if err != nil {
		return Run{}, err
	}
	switch {
	case !d.sees(r):
		return Run{}, ErrNotFound
	case r.UserID != d.UserID:
		return Run{}, ErrNotOwner
	}
	if r.Status != StatusWaitingApproval {
		return Run{}, ErrNotWaiting
	}
	as, err := b.store.Approvals(ctx, tenantID, runID)
	if err != nil {
		return Run{}, fmt.Errorf("decide: %w", err)
	}

	pending := 0
	var target *Approval
	for i := range as {
		if as[i].ID == approvalID {
			target = &as[i]
		}
		if as[i].Status == ApprovalPending {
			pending++
		}
	}
	switch {
	case target == nil:
		return Run{}, ErrNotFound
	case target.Status != ApprovalPending:
		return Run{}, ErrDecided
	}

	target.Status = ApprovalDenied
	if approved {
		target.Status = ApprovalApproved
	}
	target.DecidedBy = d.UserID
	target.DecidedAt = b.now().UTC().Truncate(time.Microsecond)
	if err := b.store.UpdateApproval(ctx, *target); err != nil {
		return Run{}, fmt.Errorf("decide: %w", err)
	}

	if pending > 1 {
		return r, nil
	}
	if err := r.MoveTo(StatusQueued); err != nil {
		return Run{}, err
	}
	r.UpdatedAt = target.DecidedAt
	if err := b.store.UpdateRun(ctx, r); err != nil {
		return Run{}, fmt.Errorf("decide: %w", err)
	}
	if err := b.store.EnqueueTurn(ctx, tenantID, runID); err != nil {
		return Run{}, fmt.Errorf("decide: %w", err)
	}
	return r, nil
}

// Cancel stops a run that has not finished. A turn in flight is discarded.
func (b *Business) Cancel(ctx context.Context, tenantID, runID uuid.UUID, v Viewer) (Run, error) {
	r, err := b.store.LockRun(ctx, tenantID, runID)
	if err != nil {
		return Run{}, err
	}
	if !v.sees(r) {
		return Run{}, ErrNotFound
	}
	if r.Status.Finished() {
		return Run{}, ErrFinished
	}
	if err := r.MoveTo(StatusCanceled); err != nil {
		return Run{}, err
	}
	r.UpdatedAt = b.now().UTC().Truncate(time.Microsecond)
	if err := b.store.UpdateRun(ctx, r); err != nil {
		return Run{}, fmt.Errorf("cancel: %w", err)
	}
	return r, nil
}

// Rate stores f as the person's only rating of the run, replacing an
// earlier one. admin lets a tenant admin rate another person's run.
func (b *Business) Rate(ctx context.Context, f Feedback, admin bool) (Feedback, error) {
	if _, err := b.QueryByID(ctx, f.TenantID, f.RunID, Viewer{UserID: f.UserID, Admin: admin}); err != nil {
		return Feedback{}, err
	}
	now := b.now().UTC().Truncate(time.Microsecond)
	f.CreatedAt, f.UpdatedAt = now, now
	return b.store.UpsertFeedback(ctx, f)
}

// Feedback returns every rating of a run.
func (b *Business) Feedback(ctx context.Context, tenantID, runID uuid.UUID) ([]Feedback, error) {
	return b.store.Feedback(ctx, tenantID, runID)
}
