package web

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/serhii12/keelson/foundation/validate"
)

// ErrUnsupportedMediaType is returned by Decode when the body is not JSON.
var ErrUnsupportedMediaType = errors.New("web: content type must be application/json")

// FieldError is one problem with one input field.
type FieldError = validate.FieldError

// FieldErrors collects every field problem so one 400 can list them all.
type FieldErrors = validate.FieldErrors //nolint:errname // an alias of a slice of errors; the plural name fits

// Validator is implemented by request models that check their own values.
type Validator interface {
	Validate() error
}

// ErrMalformedQuery is returned by Query when the query string does not parse.
var ErrMalformedQuery = errors.New("web: the query string is malformed")

// Query parses the query string. A key that is not in allowed, or that comes
// more than once, is a field error: a repeated key would otherwise be read
// as its first value with no warning.
func Query(r *http.Request, allowed ...string) (url.Values, FieldErrors, error) {
	qs, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, nil, ErrMalformedQuery
	}
	var fe FieldErrors
	for k, vs := range qs {
		switch {
		case !slices.Contains(allowed, k):
			fe.Add(k, "unknown query parameter")
		case len(vs) > 1:
			fe.Add(k, "must appear once")
		}
	}
	slices.SortFunc(fe, func(a, b FieldError) int { return cmp.Compare(a.Field, b.Field) })
	return qs, fe, nil
}

// Param returns a path value from the route pattern.
func Param(r *http.Request, key string) string { return r.PathValue(key) }

// Decode strictly decodes a JSON object into the struct that v points to, runs
// Validate, and returns every unknown member and field problem in one FieldErrors.
func Decode[T any](r *http.Request, v *T) error {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return ErrUnsupportedMediaType
	}

	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err // a *http.MaxBytesError must reach the caller unwrapped so it can answer 413
	}

	var members map[string]jsontext.Value
	if jerr := json.Unmarshal(data, &members); jerr != nil {
		return FieldErrors{{Field: "", Message: "body must be one valid JSON object with unique member names"}}
	}

	// Unknown members are reported, then left out, so the known ones are
	// still type checked and validated and one 400 lists every problem.
	var fields FieldErrors
	known := memberNames(reflect.TypeFor[T]())
	for name := range members {
		if !known[name] {
			fields.Add(name, "unknown field")
			delete(members, name)
		}
	}
	if len(fields) > 0 {
		if data, err = json.Marshal(members); err != nil {
			return err
		}
	}

	// Top-level unknowns are gone, so an unknown name here is inside a nested object.
	typed := true
	if err := json.Unmarshal(data, v, json.RejectUnknownMembers(true)); err != nil {
		msg := "has the wrong type"
		if errors.Is(err, json.ErrUnknownName) {
			msg = "unknown field"
		}
		fields.Add(pointerField(err), msg)
		typed = false
	}

	if val, ok := any(v).(Validator); ok && typed {
		if err := val.Validate(); err != nil {
			fe, ok := errors.AsType[FieldErrors](err)
			if !ok {
				return err
			}
			fields = append(fields, fe...)
		}
	}

	slices.SortFunc(fields, func(a, b FieldError) int { return cmp.Compare(a.Field, b.Field) })
	return fields.Err()
}

func pointerField(err error) string {
	if se, ok := errors.AsType[*json.SemanticError](err); ok {
		return strings.TrimPrefix(string(se.JSONPointer), "/")
	}
	return ""
}

func memberNames(t reflect.Type) map[string]bool {
	names := map[string]bool{}
	for f := range t.Fields() {
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		names[name] = true
	}
	return names
}
