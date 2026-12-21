package action

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/serhii12/keelson/foundation/validate"
)

// Code is a stable snake_case error code that clients and models can branch on.
type Code string

// Error codes that actions return. The HTTP door maps each one to one status.
const (
	InvalidArgument    Code = "invalid_argument"
	NotFound           Code = "not_found"
	PermissionDenied   Code = "permission_denied"
	Conflict           Code = "conflict"
	PreconditionFailed Code = "precondition_failed"
	Unavailable        Code = "unavailable"
	ResultTooLarge     Code = "result_too_large"
	Internal           Code = "internal"
)

// Error is an action failure. Message and Hint reach the caller; Cause is for logs only.
type Error struct {
	Code    Code
	Message string
	Hint    string
	Fields  validate.FieldErrors
	Cause   error
}

// Fail returns an Error with a message and a hint that names the next step.
func Fail(code Code, message, hint string) *Error {
	return &Error{Code: code, Message: message, Hint: hint}
}

// Error implements error with the full detail for logs.
func (e *Error) Error() string {
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return e.Message
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Cause }

// Decode reads args into In strictly. An unknown key fails before any backend
// call, and the error names the key and lists the allowed ones.
func Decode[In any](args jsontext.Value) (In, error) {
	var in In
	if len(args) == 0 {
		args = jsontext.Value("{}")
	}

	var members map[string]jsontext.Value
	if err := json.Unmarshal(args, &members); err != nil {
		return in, Fail(InvalidArgument, "The arguments must be one JSON object with unique keys.", "Send the arguments as one JSON object.")
	}

	allowed := argNames(reflect.TypeFor[In]())
	var fe validate.FieldErrors
	for k := range members {
		if !slices.Contains(allowed, k) {
			fe.Add(k, "unknown argument")
		}
	}
	if len(fe) > 0 {
		slices.SortFunc(fe, func(a, b validate.FieldError) int { return cmp.Compare(a.Field, b.Field) })
		msg := "This action takes no arguments."
		if len(allowed) > 0 {
			msg = "Allowed arguments: " + strings.Join(allowed, ", ") + "."
		}
		return in, &Error{
			Code: InvalidArgument, Message: "Unknown argument " + names(fe) + ". " + msg,
			Hint: "Remove the unknown arguments and call again.", Fields: fe,
		}
	}

	if err := json.Unmarshal(args, &in, json.RejectUnknownMembers(true)); err != nil {
		field := ""
		if se, ok := errors.AsType[*json.SemanticError](err); ok {
			field = strings.TrimPrefix(string(se.JSONPointer), "/")
		}
		return in, &Error{
			Code: InvalidArgument, Message: "An argument has the wrong type.",
			Hint:   "Send each argument with the type that the input schema gives.",
			Fields: validate.FieldErrors{{Field: field, Message: "has the wrong type"}}, Cause: err,
		}
	}
	return in, nil
}

func names(fe validate.FieldErrors) string {
	out := make([]string, 0, len(fe))
	for _, f := range fe {
		out = append(out, `"`+f.Field+`"`)
	}
	return strings.Join(out, ", ")
}
