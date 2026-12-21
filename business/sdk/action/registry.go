package action

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"uuid"
)

// Entry is one registered action: its description and its JSON door.
type Entry struct {
	Info Info
	def  Def
}

// Call decodes args strictly and runs the action.
func (e Entry) Call(ctx context.Context, c Caller, args jsontext.Value) (jsontext.Value, error) {
	return e.def.Call(ctx, c, args)
}

// OwnerOf returns the owner of the object that args name, or uuid.Nil().
func (e Entry) OwnerOf(ctx context.Context, c Caller, args jsontext.Value) (uuid.UUID, error) {
	return e.def.OwnerOf(ctx, c, args)
}

// Check decodes and validates args for c without running the action.
func (e Entry) Check(c Caller, args jsontext.Value) error { return e.def.Check(c, args) }

// Tokens estimates the model tokens in data as one token per four bytes.
func Tokens(data []byte) int { return (len(data) + 3) / 4 }

// CallWithin runs the action and keeps its result under maxTokens. A read
// whose page is too large runs again with a limit that fits, so the page
// ends on an item boundary, next_cursor points at the rest, and truncated
// is true.
func (e Entry) CallWithin(ctx context.Context, c Caller, args jsontext.Value, maxTokens int) (jsontext.Value, bool, error) {
	data, err := e.Call(ctx, c, args)
	if err != nil || Tokens(data) <= maxTokens {
		return data, false, err
	}
	tooLarge := Fail(ResultTooLarge, "The result is larger than "+strconv.Itoa(maxTokens)+" tokens.",
		"Ask for fewer items with limit, or narrow the query.")
	if !e.Info.Paged || !e.Info.Hints().ReadOnly {
		return nil, false, tooLarge
	}

	var pg struct {
		Items []jsontext.Value `json:"items"`
	}
	if uerr := json.Unmarshal(data, &pg); uerr != nil {
		return nil, false, internal(uerr)
	}
	budget, fit := (maxTokens-pageOverhead)*4, 0
	for _, it := range pg.Items {
		budget -= len(it) + 1
		if budget < 0 {
			break
		}
		fit++
	}
	if fit == 0 {
		return nil, false, tooLarge
	}

	var in map[string]jsontext.Value
	if len(args) == 0 {
		args = jsontext.Value("{}")
	}
	if uerr := json.Unmarshal(args, &in); uerr != nil {
		return nil, false, internal(uerr)
	}
	in["limit"] = jsontext.Value(strconv.Itoa(fit))
	smaller, err := json.Marshal(in)
	if err != nil {
		return nil, false, internal(err)
	}
	data, err = e.Call(ctx, c, smaller)
	if err != nil {
		return nil, false, err
	}
	if Tokens(data) > maxTokens || len(data) < 2 {
		return nil, false, tooLarge
	}
	return append(data[:len(data)-1:len(data)-1], `,"truncated":true}`...), true, nil
}

// pageOverhead is the token room left for next_cursor and the other page fields.
const pageOverhead = 100

// Registry holds every action by name. NewRegistry refuses a definition that
// a model or a client would misread.
type Registry struct {
	entries []Entry
}

// NewRegistry checks every definition and returns them sorted by toolset, then name.
func NewRegistry(defs ...Def) (*Registry, error) {
	r := &Registry{}
	var errs []error
	for _, d := range defs {
		info, err := d.Describe()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := lint(info); err != nil {
			errs = append(errs, fmt.Errorf("action %s: %w", info.Name, err))
			continue
		}
		if _, dup := r.Lookup(info.Name); dup {
			errs = append(errs, fmt.Errorf("action %s: registered twice", info.Name))
			continue
		}
		r.entries = append(r.entries, Entry{Info: info, def: d})
	}
	for _, e := range r.entries {
		for _, next := range e.Info.Next {
			if _, ok := r.Lookup(next); !ok {
				errs = append(errs, fmt.Errorf("action %s: next action %s is not registered", e.Info.Name, next))
			}
		}
		if call, _, ok := strings.Cut(e.Info.Pattern, " {"); ok || e.Info.Pattern != "" {
			if name := call[strings.LastIndex(call, " ")+1:]; !ok || !strings.Contains(call, ": ") || name != e.Info.Name {
				errs = append(errs, fmt.Errorf("action %s: pattern must be \"<request>: %s {...}\"", e.Info.Name, e.Info.Name))
			}
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	slices.SortFunc(r.entries, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(a.Info.Toolset, b.Info.Toolset), cmp.Compare(a.Info.Name, b.Info.Name))
	})
	return r, nil
}

// Lookup returns the action called name.
func (r *Registry) Lookup(name string) (Entry, bool) {
	if r == nil {
		return Entry{}, false
	}
	i := slices.IndexFunc(r.entries, func(e Entry) bool { return e.Info.Name == name })
	if i < 0 {
		return Entry{}, false
	}
	return r.entries[i], true
}

// All returns every action, sorted by toolset, then name.
func (r *Registry) All() []Entry { return slices.Clone(r.entries) }

var (
	namePattern = regexp.MustCompile(`^[a-z]+(_[a-z0-9]+)+$`)
	secretName  = regexp.MustCompile(`(?i)(token|key|password|secret)`)
	verbClass   = map[string][]Class{
		"get":    {Read, ReadExternal},
		"list":   {Read, ReadExternal},
		"search": {Read, ReadExternal},
		"create": {Create},
		"update": {Update},
		"delete": {Delete},
	}
)

func lint(i Info) error {
	var errs []error
	add := func(bad bool, msg string) {
		if bad {
			errs = append(errs, errors.New(msg))
		}
	}
	add(!namePattern.MatchString(i.Name) || len(i.Name) >= 40, "name must be verb_noun in snake case, under 40 characters")
	verb, _, _ := strings.Cut(i.Name, "_")
	if classes, ok := verbClass[verb]; ok {
		add(!slices.Contains(classes, i.Class), "verb "+verb+"_ does not match class "+string(i.Class))
	}
	add(!i.Class.Valid(), "class must be one of read, read_external, create, update, delete, send_external")
	add(i.Risk.Stakes != Low && i.Risk.Stakes != High, "risk stakes must be low or high")
	add(i.Title == "", "title is required")
	add(i.Description == "" || len(i.Description) > 250, "description must be 1 to 250 characters")
	add(i.Scope == "", "scope is required")
	add(len(i.Doors) < len(allDoors) && i.DoorsWhy == "", "an action that skips a door needs DoorsWhy")
	add(len(i.Doors) == len(allDoors) && i.DoorsWhy != "", "DoorsWhy is set but the action serves every door")
	for _, d := range i.Doors {
		add(!slices.Contains(allDoors, d), "unknown door "+string(d))
	}

	var in schema
	if err := json.Unmarshal(i.Input, &in); err != nil {
		return errors.Join(append(errs, err)...)
	}
	lintArgs(in.Properties, "", add)
	return errors.Join(errs...)
}

// lintArgs walks nested objects too, so a secret cannot hide one level down.
func lintArgs(props map[string]*schema, prefix string, add func(bool, string)) {
	for name, p := range props {
		path := prefix + name
		add(secretName.MatchString(name), "argument "+path+" looks like a secret; take credentials from the request")
		add(name == "limit" && p.Maximum == nil, "argument "+path+" needs a maximum")
		add(p.Type == "string" && p.MaxLength == nil && len(p.Enum) == 0, "string argument "+path+" needs maxLength or enum")
		add(p.Type == "array" && p.MaxItems == nil, "array argument "+path+" needs maxItems")
		if p.Items != nil {
			add(p.Items.Type == "string" && p.Items.MaxLength == nil && len(p.Items.Enum) == 0, "items of "+path+" need maxLength or enum")
			lintArgs(p.Items.Properties, path+"[].", add)
		}
		lintArgs(p.Properties, path+".", add)
	}
}
