package agentapp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/domain/memorybus"
	"github.com/serhii12/keelson/business/domain/memorybus/stores/memorydb"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/types/feature"
	"github.com/serhii12/keelson/business/types/scope"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// ListMemory is the memory list input. Zero values take the defaults.
type ListMemory struct {
	Limit  int    `json:"limit,omitzero" schema:"minimum=1,maximum=50,default=20"`
	Cursor string `json:"cursor,omitzero" schema:"maxLength=64" doc:"next_cursor from the previous page."`
}

// Validate checks the page size.
func (l ListMemory) Validate() error {
	if l.Limit < 0 || l.Limit > memorybus.MaxNotes {
		return web.FieldErrors{{Field: "limit", Message: "must be a number from 1 to 50"}}
	}
	return nil
}

// MemoryNote is one saved note.
type MemoryNote struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	UpdatedAt string `json:"updated_at"`
}

func toAppNote(n memorybus.Note) MemoryNote {
	return MemoryNote{Name: n.Name, Value: n.Value, UpdatedAt: n.UpdatedAt.UTC().Format(time.RFC3339Nano)}
}

// MemoryPage is one page of notes in name order.
type MemoryPage struct {
	Items      []MemoryNote `json:"items"`
	NextCursor string       `json:"next_cursor,omitempty" doc:"Send it as cursor to read the next page."`
	HasMore    bool         `json:"has_more"`
}

// SetMemory saves one note.
type SetMemory struct {
	Name  string `json:"name" schema:"minLength=1,maxLength=64" doc:"Lowercase letters, digits, - and _."`
	Value string `json:"value" schema:"minLength=1,maxLength=500"`
}

// MemoryValue is the HTTP body of a save; the name comes from the path.
type MemoryValue struct {
	Value string `json:"value"`
}

// MemoryRef names one note.
type MemoryRef struct {
	Name string `json:"name" schema:"minLength=1,maxLength=64" doc:"Note name from list_agent_memory."`
}

// MemoryDeleted is the result of a delete.
type MemoryDeleted struct {
	Name string `json:"name"`
}

var errNoteNotFound = action.Fail(action.NotFound, "Memory note not found.", "Use list_agent_memory to find a valid name.")

type memoryActions struct {
	list   *action.Action[ListMemory, MemoryPage]
	set    *action.Action[SetMemory, MemoryNote]
	delete *action.Action[MemoryRef, MemoryDeleted]
}

func newMemoryActions() memoryActions {
	safe := action.Risk{Stakes: action.Low, Reversible: true}
	return memoryActions{
		list: &action.Action[ListMemory, MemoryPage]{
			Name: "list_agent_memory", Title: "List agent memory", Toolset: "agents", Feature: feature.Agents,
			Class: action.Read, Risk: safe, Scope: scope.AgentsRun,
			Description: "List the notes the user saved for their agents, by name. Every agent run reads them as facts. " +
				"Returns 20 per page; send next_cursor as cursor to read on.",
			Next: []string{"set_agent_memory"},
			Run:  listMemory,
		},
		set: &action.Action[SetMemory, MemoryNote]{
			Name: "set_agent_memory", Title: "Save an agent memory note", Toolset: "agents", Feature: feature.Agents,
			// High stakes: a note steers every later run of the user, so a
			// prompt-injected client must not save one without the user.
			Class: action.Update, Risk: action.Risk{Stakes: action.High, Reversible: true}, Scope: scope.AgentsRun,
			Summary: "Saves a note that every later agent run of the user reads.",
			Description: "Save a note that every agent run of the user reads, such as a preference. A note with the same name is replaced. " +
				"A user keeps at most 50 notes of 500 characters.",
			Next:    []string{"list_agent_memory"},
			Pattern: `Remember a preference: set_agent_memory {"name":"tone","value":"Answer in two sentences."}`,
			Run:     setMemory,
		},
		delete: &action.Action[MemoryRef, MemoryDeleted]{
			Name: "delete_agent_memory", Title: "Delete an agent memory note", Toolset: "agents", Feature: feature.Agents,
			Class: action.Delete, Risk: action.Risk{Stakes: action.Low, Reversible: false}, Scope: scope.AgentsRun,
			Description: "Delete one saved note by name. Use set_agent_memory to change a note instead.",
			Summary:     "Deletes the note for good. Agent runs stop reading it.",
			Next:        []string{"list_agent_memory"},
			Run:         deleteMemory,
		},
	}
}

func memory(c action.Caller) *memorybus.Business { return memorybus.New(memorydb.New(c.Q)) }

func listMemory(ctx context.Context, c action.Caller, in ListMemory) (MemoryPage, error) {
	limit := in.Limit
	if limit == 0 {
		limit = 20
	}
	ns, next, err := memory(c).Query(ctx, c.TenantID, c.UserID, in.Cursor, limit)
	if err != nil {
		return MemoryPage{}, err
	}
	out := MemoryPage{Items: make([]MemoryNote, 0, len(ns)), NextCursor: next, HasMore: next != ""}
	for _, n := range ns {
		out.Items = append(out.Items, toAppNote(n))
	}
	return out, nil
}

func setMemory(ctx context.Context, c action.Caller, in SetMemory) (MemoryNote, error) {
	n, err := memory(c).Set(ctx, memorybus.Note{TenantID: c.TenantID, UserID: c.UserID, Name: in.Name, Value: in.Value})
	switch {
	case errors.Is(err, memorybus.ErrName):
		return MemoryNote{}, &action.Error{
			Code: action.InvalidArgument, Message: "The name is not valid.", Hint: "Fix the name, then call again.",
			Fields: web.FieldErrors{{Field: "name", Message: err.Error()}},
		}
	case errors.Is(err, memorybus.ErrValue):
		return MemoryNote{}, &action.Error{
			Code: action.InvalidArgument, Message: "The value is not valid.", Hint: "Fix the value, then call again.",
			Fields: web.FieldErrors{{Field: "value", Message: err.Error()}},
		}
	case errors.Is(err, memorybus.ErrFull):
		return MemoryNote{}, action.Fail(action.Conflict, "The user already keeps "+strconv.Itoa(memorybus.MaxNotes)+" notes.",
			"Use delete_agent_memory to remove a note first.")
	case err != nil:
		return MemoryNote{}, err
	}
	if err := recordMemory(ctx, c, "agent_memory.set", n.Name); err != nil {
		return MemoryNote{}, err
	}
	return toAppNote(n), nil
}

func deleteMemory(ctx context.Context, c action.Caller, in MemoryRef) (MemoryDeleted, error) {
	err := memory(c).Delete(ctx, c.TenantID, c.UserID, in.Name)
	switch {
	case errors.Is(err, memorybus.ErrNotFound):
		return MemoryDeleted{}, errNoteNotFound
	case err != nil:
		return MemoryDeleted{}, err
	}
	return MemoryDeleted(in), recordMemory(ctx, c, "agent_memory.delete", in.Name)
}

func recordMemory(ctx context.Context, c action.Caller, name, subject string) error {
	return auditbus.New(auditdb.New(c.Q)).Record(ctx, auditbus.Event{
		TenantID: c.TenantID, UserID: c.UserID, Actor: c.Actor, Action: name, Outcome: "success", Subject: subject,
		IP: c.IP, TraceID: otel.TraceID(ctx),
	})
}

func bindListMemory(r *http.Request) (ListMemory, error) {
	qs, fe, err := web.Query(r, "limit", "cursor")
	if err != nil {
		return ListMemory{}, errs.Errorf(errs.InvalidArgument, "The query string is malformed.")
	}
	in := ListMemory{Cursor: qs.Get("cursor")}
	if v := qs.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > memorybus.MaxNotes {
			fe.Add("limit", "must be a number from 1 to 50")
		}
		in.Limit = max(n, 0)
	}
	return in, fe.Err()
}

func bindSetMemory(r *http.Request) (SetMemory, error) {
	var in MemoryValue
	if err := web.Decode(r, &in); err != nil {
		return SetMemory{}, err
	}
	return SetMemory{Name: web.Param(r, "name"), Value: in.Value}, nil
}

func bindMemoryRef(r *http.Request) (MemoryRef, error) {
	return MemoryRef{Name: web.Param(r, "name")}, nil
}

func respondMemoryPage(p MemoryPage) web.Encoder { return web.JSON{Value: p} }

func respondNote(n MemoryNote) web.Encoder { return web.JSON{Value: n} }

func respondMemoryDeleted(MemoryDeleted) web.Encoder { return nil }
