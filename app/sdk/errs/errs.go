// Package errs is the error type the app layer returns to clients. Only 4xx
// messages reach the client; every 5xx gets the same generic body.
package errs

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"time"

	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/foundation/web"
)

// Code is an error class with one HTTP status.
type Code int

// The codes the app layer uses.
const (
	InvalidArgument Code = iota + 1
	Unauthenticated
	PermissionDenied
	NotFound
	Conflict
	PreconditionFailed
	PayloadTooLarge
	UnsupportedMediaType
	Unprocessable
	PreconditionRequired
	TooManyRequests
	Internal
	Unavailable
)

var status = map[Code]int{
	InvalidArgument:      http.StatusBadRequest,
	Unauthenticated:      http.StatusUnauthorized,
	PermissionDenied:     http.StatusForbidden,
	NotFound:             http.StatusNotFound,
	Conflict:             http.StatusConflict,
	PreconditionFailed:   http.StatusPreconditionFailed,
	PayloadTooLarge:      http.StatusRequestEntityTooLarge,
	UnsupportedMediaType: http.StatusUnsupportedMediaType,
	Unprocessable:        http.StatusUnprocessableEntity,
	PreconditionRequired: http.StatusPreconditionRequired,
	TooManyRequests:      http.StatusTooManyRequests,
	Internal:             http.StatusInternalServerError,
	Unavailable:          http.StatusServiceUnavailable,
}

var hints = map[Code]string{
	InvalidArgument:      "Fix the fields listed in errors, then send the request again.",
	Unauthenticated:      "Sign in again, or send a valid bearer access token.",
	PermissionDenied:     "Use a credential that holds the needed scope or role.",
	NotFound:             "Check the id. List the collection to find a valid one.",
	Conflict:             "Wait for the other request to finish, then retry.",
	PreconditionFailed:   "GET the resource again and send its new ETag in If-Match.",
	PayloadTooLarge:      "Send a smaller body.",
	UnsupportedMediaType: "Send the body as application/json.",
	Unprocessable:        "Use a new Idempotency-Key for a different request.",
	PreconditionRequired: "GET the resource and send its ETag in If-Match.",
	TooManyRequests:      "Wait for the seconds in Retry-After, then retry.",
	Internal:             "Retry later. If it fails again, give trace_id to support.",
	Unavailable:          "Retry later.",
}

// Error is an app error. Message and Hint reach the client for 4xx only,
// and Cause is for logs only.
type Error struct {
	Code    Code
	Message string
	// Hint names the next step. Empty uses the default for Code.
	Hint       string
	disabled   bool
	Fields     web.FieldErrors
	RetryAfter time.Duration
	// RateLimit is the bucket size, sent with a 429.
	RateLimit int
	TraceID   string
	Cause     error
	FileName  string
	FuncName  string
}

// New wraps err with code. The text of err becomes the 4xx client message.
func New(code Code, err error) *Error {
	e := &Error{Code: code, Message: err.Error(), Cause: err}
	e.caller()
	return e
}

// Errorf builds an Error with a formatted message.
func Errorf(code Code, format string, args ...any) *Error {
	e := &Error{Code: code, Message: fmt.Sprintf(format, args...)}
	e.Cause = fmt.Errorf(format, args...)
	e.caller()
	return e
}

// Wrap keeps cause for the logs and shows message to the client.
func Wrap(code Code, cause error, message string) *Error {
	e := &Error{Code: code, Message: message, Cause: cause}
	e.caller()
	return e
}

// InvalidFields returns a 400 that lists every field problem.
func InvalidFields(fe web.FieldErrors) *Error {
	e := &Error{Code: InvalidArgument, Message: "The request has invalid fields.", Fields: fe, Cause: fe}
	e.caller()
	return e
}

func (e *Error) caller() {
	pc, file, line, _ := runtime.Caller(2)
	e.FileName = file + ":" + strconv.Itoa(line)
	if fn := runtime.FuncForPC(pc); fn != nil {
		e.FuncName = fn.Name()
	}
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

// HTTPStatus returns the status for the code.
func (e *Error) HTTPStatus() int {
	if s, ok := status[e.Code]; ok {
		return s
	}
	return http.StatusInternalServerError
}

// Headers adds WWW-Authenticate for 401 and Retry-After for 429.
func (e *Error) Headers() http.Header {
	h := http.Header{"Cache-Control": {"no-store"}}
	switch e.Code {
	case Unauthenticated:
		h.Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	case TooManyRequests:
		secs := strconv.Itoa(max(int(e.RetryAfter.Seconds()), 1))
		h.Set("Retry-After", secs)
		if e.RateLimit > 0 {
			h.Set("RateLimit-Limit", strconv.Itoa(e.RateLimit))
			h.Set("RateLimit-Remaining", "0")
			h.Set("RateLimit-Reset", secs)
		}
	default:
	}
	return h
}

// Encode writes an RFC 9457 problem document.
func (e *Error) Encode() ([]byte, string, error) {
	s := e.HTTPStatus()
	data, err := json.Marshal(web.Problem{
		Type:    "about:blank",
		Title:   http.StatusText(s),
		Status:  s,
		Code:    web.ProblemCode(s),
		Detail:  e.Message,
		Hint:    cmp.Or(e.Hint, hints[e.Code]),
		TraceID: e.TraceID,
		Errors:  e.Fields,
	})
	return data, web.ProblemContentType, err
}

var actionCodes = map[action.Code]Code{
	action.InvalidArgument:    InvalidArgument,
	action.NotFound:           NotFound,
	action.PermissionDenied:   PermissionDenied,
	action.Conflict:           Conflict,
	action.PreconditionFailed: PreconditionFailed,
	action.Unavailable:        Unavailable,
	action.Internal:           Internal,
}

// ReadBody maps an error from reading the request body. A body over the cap
// is 413. A body that stopped arriving, such as on a read timeout, is 400.
func ReadBody(err error) *Error {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return Wrap(PayloadTooLarge, err, "The request body is too large.")
	}
	e := Wrap(InvalidArgument, err, "The request body could not be read.")
	e.Hint = "Send the whole body without pauses, then retry."
	return e
}

// From turns any error into an *Error. An unknown error becomes a 500.
func From(err error) *Error {
	if e, ok := errors.AsType[*Error](err); ok {
		return e
	}
	// Before the action error check: an action wraps a timeout as internal.
	if errors.Is(err, context.DeadlineExceeded) {
		return Wrap(Unavailable, err, "")
	}
	if ae, ok := errors.AsType[*action.Error](err); ok {
		code, known := actionCodes[ae.Code]
		if !known {
			code = Internal
		}
		e := &Error{Code: code, Message: ae.Message, Hint: ae.Hint, Fields: ae.Fields, Cause: err}
		e.caller()
		return e
	}
	if fe, ok := errors.AsType[web.FieldErrors](err); ok {
		return InvalidFields(fe)
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return Wrap(PayloadTooLarge, err, "The request body is too large.")
	}
	if errors.Is(err, web.ErrUnsupportedMediaType) {
		return Wrap(UnsupportedMediaType, err, "The request body must be application/json.")
	}
	return Wrap(Internal, err, "")
}

const disabledHint = "Ask the operator to turn this feature on."

// Disabled returns a 503 for a feature the operator turned off. The client
// sees the generic 5xx body with one fixed hint. The feature name goes to
// the log only.
func Disabled(feature string) *Error {
	e := &Error{Code: Unavailable, Hint: disabledHint, disabled: true, Cause: errors.New(feature + " is turned off")}
	e.caller()
	return e
}

// IsDisabled reports whether e came from Disabled. It is an expected state,
// not a fault, so it is not logged as an error.
func (e *Error) IsDisabled() bool { return e.disabled }

// Generic returns the body a client sees for the 5xx e: no detail, only the
// code, the trace ID and, for a disabled feature, its fixed hint.
func Generic(e *Error, traceID string) *Error {
	g := &Error{Code: e.Code, TraceID: traceID}
	if e.disabled {
		g.Hint = disabledHint
	}
	return g
}
