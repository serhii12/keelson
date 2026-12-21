// Package action defines each capability once: a typed input and output, JSON
// Schemas made from those types, a scope, a risk class and a run function.
// HTTP routes, agent tools and later MCP and CLI read the same Registry, so
// the doors cannot drift apart.
package action

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"uuid"

	"github.com/serhii12/keelson/business/sdk/idem"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/business/types/actor"
	"github.com/serhii12/keelson/foundation/validate"
)

// Class is the kind of effect an action has. It sets the four tool hints.
type Class string

// Action classes.
const (
	Read         Class = "read"
	ReadExternal Class = "read_external"
	Create       Class = "create"
	Update       Class = "update"
	Delete       Class = "delete"
	SendExternal Class = "send_external"
)

// Hints are the four MCP tool annotations.
type Hints struct {
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
}

var hints = map[Class]Hints{
	Read:         {ReadOnly: true, Idempotent: true},
	ReadExternal: {ReadOnly: true, Idempotent: true, OpenWorld: true},
	Create:       {},
	Update:       {Idempotent: true},
	Delete:       {Destructive: true, Idempotent: true},
	SendExternal: {Destructive: true, OpenWorld: true},
}

// Hints returns the tool hints for c.
func (c Class) Hints() Hints { return hints[c] }

// Valid reports whether c is a known class.
func (c Class) Valid() bool {
	_, ok := hints[c]
	return ok
}

// Stakes is how much harm one wrong call can do.
type Stakes string

// Stakes levels.
const (
	Low  Stakes = "low"
	High Stakes = "high"
)

// Risk decides whether an agent needs a person to approve a call.
type Risk struct {
	Stakes     Stakes
	Reversible bool
}

// NeedsApproval reports whether an agent call waits for a person. Only a
// low-stakes call that can be undone runs on its own.
func (r Risk) NeedsApproval() bool { return r.Stakes != Low || !r.Reversible }

// Door is a way into the registry.
type Door string

// Doors.
const (
	HTTP  Door = "http"
	Agent Door = "agent"
	MCP   Door = "mcp"
)

var allDoors = []Door{HTTP, Agent, MCP}

// Caller is who runs an action, in which tenant, and on which transaction.
type Caller struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Admin    bool
	Scopes   []string
	Actor    actor.Actor
	// IP is the client address for the audit trail; empty for background work.
	IP string
	// Features are the flags that are on for this deployment and tenant.
	Features []string
	// IdempotencyKey makes a repeated write return the first result.
	IdempotencyKey string
	Q              sqldb.Querier
}

// HasScope reports whether c holds scope.
func (c Caller) HasScope(scope string) bool { return slices.Contains(c.Scopes, scope) }

// Info describes an action without its run function. Doors build their lists from it.
type Info struct {
	Name        string
	Title       string
	Description string
	Summary     string
	Toolset     string
	Scope       string
	Feature     string
	Admin       bool
	Class       Class
	Risk        Risk
	Next        []string
	Pattern     string
	// Paged is true when the input takes limit and cursor and the output is a page of items.
	Paged bool
	// Doors are the doors that serve the action.
	Doors    []Door
	DoorsWhy string
	Input    jsontext.Value
	Output   jsontext.Value
}

// Serves reports whether door d serves the action.
func (i Info) Serves(d Door) bool { return slices.Contains(i.Doors, d) }

// Hints returns the tool hints of the action's class.
func (i Info) Hints() Hints { return i.Class.Hints() }

// On reports whether the action's feature flag is in features.
func (i Info) On(features []string) bool {
	return i.Feature == "" || slices.Contains(features, i.Feature)
}

// Def is an action with its types erased. Register it in a Registry.
type Def interface {
	Describe() (Info, error)
	Check(c Caller, args jsontext.Value) error
	Call(ctx context.Context, c Caller, args jsontext.Value) (jsontext.Value, error)
	OwnerOf(ctx context.Context, c Caller, args jsontext.Value) (uuid.UUID, error)
}

// Validator is an input that checks its own values.
type Validator interface {
	Validate() error
}

// Action is one typed capability.
type Action[In, Out any] struct {
	Name        string
	Title       string
	Description string
	// Toolset groups tools for opt-in lists. Empty means core.
	Toolset string
	Class   Class
	Risk    Risk
	Scope   string
	// Feature names a flag that must be on for the action to be listed or run.
	Feature string
	// Next names the actions that usually follow a success.
	Next []string
	// Pattern is one common request and the call that serves it, for example
	// `Find a project by name: list_projects {"q":"Apollo"}`.
	Pattern string
	// SecretOutput means the output holds a secret that is shown once, so
	// it is never stored for an idempotent replay.
	SecretOutput bool
	// Admin limits the action to tenant admins.
	Admin bool
	// Summary says what one call does, for the person who approves it.
	Summary string
	// Doors limits the doors that serve the action. Empty means every door.
	Doors []Door
	// DoorsWhy says why a door is left out. It is required with Doors.
	DoorsWhy string
	// Owner returns the user who owns the object that a write changes, or
	// uuid.Nil() when nobody does. An agent's write to an object that its
	// user does not own waits for a person, so text that one member wrote
	// cannot steer another member's run into changing it.
	Owner func(ctx context.Context, c Caller, in In) (uuid.UUID, error)
	Run   func(ctx context.Context, c Caller, in In) (Out, error)
}

// Describe returns the action's Info with schemas made from In and Out.
func (a *Action[In, Out]) Describe() (Info, error) {
	in, err := schemaOf[In](true)
	if err != nil {
		return Info{}, err
	}
	out, err := schemaOf[Out](false)
	if err != nil {
		return Info{}, err
	}
	paged := in.Properties["limit"] != nil && in.Properties["cursor"] != nil &&
		out.Properties["items"] != nil && out.Properties["next_cursor"] != nil
	if paged {
		out.Properties["truncated"] = &schema{Type: "boolean", Description: "The page was cut to fit the result size cap."}
	}
	inJSON, err := json.Marshal(in, json.Deterministic(true))
	if err != nil {
		return Info{}, err
	}
	outJSON, err := json.Marshal(out, json.Deterministic(true))
	if err != nil {
		return Info{}, err
	}
	toolset := a.Toolset
	if toolset == "" {
		toolset = "core"
	}
	doors := a.Doors
	if len(doors) == 0 {
		doors = allDoors
	}
	return Info{
		Name: a.Name, Title: a.Title, Description: a.Description, Summary: cmp.Or(a.Summary, a.Title), Toolset: toolset, Scope: a.Scope,
		Feature: a.Feature, Admin: a.Admin, Class: a.Class, Risk: a.Risk, Next: a.Next, Pattern: a.Pattern, Paged: paged,
		Doors: slices.Clone(doors), DoorsWhy: a.DoorsWhy, Input: inJSON, Output: outJSON,
	}, nil
}

// Check decodes args strictly and validates them for c without running anything.
func (a *Action[In, Out]) Check(c Caller, args jsontext.Value) error {
	in, err := Decode[In](args)
	if err != nil {
		return err
	}
	return a.check(c, &in)
}

// OwnerOf returns the owner of the object that args name, or uuid.Nil()
// when the action has no Owner or args do not decode. Such a call fails on
// its own when it runs.
func (a *Action[In, Out]) OwnerOf(ctx context.Context, c Caller, args jsontext.Value) (uuid.UUID, error) {
	if a.Owner == nil {
		return uuid.Nil(), nil
	}
	in, err := Decode[In](args)
	if err != nil {
		return uuid.Nil(), nil //nolint:nilerr // the call reports the bad arguments when it runs
	}
	return a.Owner(ctx, c, in)
}

// Do validates in, checks the scope and runs the action.
func (a *Action[In, Out]) Do(ctx context.Context, c Caller, in In) (Out, error) {
	if err := a.check(c, &in); err != nil {
		var zero Out
		return zero, err
	}
	return a.run(ctx, c, in)
}

// Call decodes args strictly and runs the action. A write with an
// idempotency key that ran before returns the stored result without running.
func (a *Action[In, Out]) Call(ctx context.Context, c Caller, args jsontext.Value) (jsontext.Value, error) {
	in, err := Decode[In](args)
	if err != nil {
		return nil, err
	}
	if cerr := a.check(c, &in); cerr != nil {
		return nil, cerr
	}

	replay := c.IdempotencyKey != "" && !a.Class.Hints().ReadOnly && !a.SecretOutput
	key := idem.Key{TenantID: c.TenantID, UserID: c.UserID, Key: c.IdempotencyKey}
	if replay {
		h := sha256.Sum256(append([]byte(a.Name+"\n"), args...))
		stored, found, berr := idem.Begin(ctx, c.Q, key, h[:])
		switch {
		case errors.Is(berr, idem.ErrMismatch):
			return nil, Fail(Conflict, "This idempotency key was used with other arguments.", "Use a new key for a different call.")
		case errors.Is(berr, idem.ErrInProgress):
			return nil, Fail(Conflict, "A call with this idempotency key is still running.", "Wait, then call again with the same key.")
		case berr != nil:
			return nil, internal(berr)
		case found:
			return stored.Body, nil
		}
	}

	out, err := a.run(ctx, c, in)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, internal(err)
	}
	if replay {
		if err := idem.Finish(ctx, c.Q, key, idem.Response{Status: 200, ContentType: "application/json; charset=utf-8", Body: data}); err != nil {
			return nil, internal(err)
		}
	}
	return data, nil
}

func (a *Action[In, Out]) check(c Caller, in *In) error {
	if v, ok := any(in).(Validator); ok {
		if err := v.Validate(); err != nil {
			return invalid(err)
		}
	}
	if !c.HasScope(a.Scope) {
		return Fail(PermissionDenied, "The caller does not hold the "+a.Scope+" scope.",
			"Use a credential, or an agent, that holds "+a.Scope+".")
	}
	if a.Admin && !c.Admin {
		return Fail(PermissionDenied, "Only a tenant admin can run "+a.Name+".", "Ask a tenant admin to do it.")
	}
	if a.Feature != "" && !slices.Contains(c.Features, a.Feature) {
		return Fail(Unavailable, "The "+a.Feature+" feature is off.", "Ask the operator to turn the "+a.Feature+" feature on.")
	}
	return nil
}

func (a *Action[In, Out]) run(ctx context.Context, c Caller, in In) (Out, error) {
	out, err := a.Run(ctx, c, in)
	if err != nil {
		var zero Out
		if e, ok := errors.AsType[*Error](err); ok {
			return zero, e
		}
		return zero, internal(err)
	}
	return out, nil
}

func internal(err error) *Error {
	return &Error{Code: Internal, Message: "The action failed.", Hint: "Retry later.", Cause: err}
}

func invalid(err error) *Error {
	if e, ok := errors.AsType[*Error](err); ok {
		return e
	}
	if fe, ok := errors.AsType[validate.FieldErrors](err); ok {
		return &Error{
			Code: InvalidArgument, Message: "The input has invalid fields.",
			Hint: "Fix the fields listed in errors, then call again.", Fields: fe, Cause: err,
		}
	}
	return &Error{Code: InvalidArgument, Message: err.Error(), Hint: "Fix the input, then call again.", Cause: err}
}
