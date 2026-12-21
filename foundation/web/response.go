package web

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"reflect"
	"slices"
	"strconv"

	"github.com/serhii12/keelson/foundation/otel"
)

type httpStatus interface{ HTTPStatus() int }

type httpHeaders interface{ Headers() http.Header }

// Respond writes resp. A nil resp is 204. An error resp without a status is 500.
func Respond(ctx context.Context, w http.ResponseWriter, resp Encoder) error {
	if isNil(resp) {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if s, ok := resp.(SSE); ok {
		return s.serve(ctx, w)
	}

	status := http.StatusOK
	if s, ok := resp.(httpStatus); ok {
		status = s.HTTPStatus()
	} else if _, ok := resp.(error); ok {
		status = http.StatusInternalServerError
	}

	// The encoder's values replace earlier ones, so a header that the outer
	// middleware also sets, such as Cache-Control, is sent once.
	if h, ok := resp.(httpHeaders); ok {
		for k, vs := range h.Headers() {
			w.Header()[http.CanonicalHeaderKey(k)] = slices.Clone(vs)
		}
	}

	data, contentType, err := resp.Encode()
	if err != nil {
		WriteProblem(w, http.StatusInternalServerError, "", otel.TraceID(ctx))
		return err
	}

	if len(data) == 0 {
		w.WriteHeader(status)
		return nil
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	_, err = w.Write(data)
	return err
}

func isNil(e Encoder) bool {
	if e == nil {
		return true
	}
	v := reflect.ValueOf(e)
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return v.IsNil()
	default:
		return false
	}
}

// Problem is an RFC 9457 problem document. Code is stable for clients to
// branch on; Hint says what to do next.
type Problem struct {
	Type    string       `json:"type"`
	Title   string       `json:"title"`
	Status  int          `json:"status"`
	Code    string       `json:"code"`
	Detail  string       `json:"detail,omitempty"`
	Hint    string       `json:"hint,omitempty"`
	TraceID string       `json:"trace_id,omitempty"`
	Errors  []FieldError `json:"errors,omitempty"`
}

var problemCodes = map[int]string{
	http.StatusBadRequest:            "invalid_argument",
	http.StatusUnauthorized:          "unauthenticated",
	http.StatusForbidden:             "permission_denied",
	http.StatusNotFound:              "not_found",
	http.StatusMethodNotAllowed:      "method_not_allowed",
	http.StatusConflict:              "conflict",
	http.StatusPreconditionFailed:    "precondition_failed",
	http.StatusRequestEntityTooLarge: "payload_too_large",
	http.StatusUnsupportedMediaType:  "unsupported_media_type",
	http.StatusUnprocessableEntity:   "unprocessable",
	http.StatusPreconditionRequired:  "precondition_required",
	http.StatusTooManyRequests:       "rate_limited",
	http.StatusInternalServerError:   "internal",
	http.StatusServiceUnavailable:    "unavailable",
}

// ProblemCode returns the stable code for status. api/openapi.json lists
// every code in the Problem schema.
func ProblemCode(status int) string {
	if c, ok := problemCodes[status]; ok {
		return c
	}
	if status >= 500 {
		return "internal"
	}
	return "invalid_argument"
}

// ProblemCodes returns every code ProblemCode can return.
func ProblemCodes() []string {
	out := make([]string, 0, len(problemCodes))
	for _, c := range problemCodes {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

// ProblemContentType is the media type of a Problem.
const ProblemContentType = "application/problem+json"

// WriteProblem writes a problem document with the standard title for status.
func WriteProblem(w http.ResponseWriter, status int, detail, traceID string) {
	data, _ := json.Marshal(Problem{ //nolint:errcheck // strings, ints and string slices always marshal
		Type:    "about:blank",
		Title:   http.StatusText(status),
		Status:  status,
		Code:    ProblemCode(status),
		Detail:  detail,
		TraceID: traceID,
	})
	w.Header().Set("Content-Type", ProblemContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// JSONContentType is the media type of every JSON response.
const JSONContentType = "application/json; charset=utf-8"

// JSON is an Encoder for any value with a status and optional headers.
type JSON struct {
	Status int
	Value  any
	Header http.Header
}

// Encode implements Encoder.
func (j JSON) Encode() ([]byte, string, error) {
	data, err := json.Marshal(j.Value)
	return data, JSONContentType, err
}

// HTTPStatus implements the status interface.
func (j JSON) HTTPStatus() int {
	if j.Status == 0 {
		return http.StatusOK
	}
	return j.Status
}

// Headers implements the headers interface.
func (j JSON) Headers() http.Header { return j.Header }

// Redirect is a 303 See Other with optional cookies and headers.
type Redirect struct {
	Location string
	Cookies  []*http.Cookie
}

// Encode implements Encoder with an empty body.
func (Redirect) Encode() ([]byte, string, error) { return nil, "", nil }

// HTTPStatus implements the status interface.
func (Redirect) HTTPStatus() int { return http.StatusSeeOther }

// Headers implements the headers interface.
func (rd Redirect) Headers() http.Header {
	h := http.Header{}
	h.Set("Location", rd.Location)
	h.Set("Cache-Control", "no-store")
	for _, c := range rd.Cookies {
		h.Add("Set-Cookie", c.String())
	}
	return h
}

// NoContent is a 204 with optional cookies.
type NoContent struct {
	Cookies []*http.Cookie
}

// Encode implements Encoder with an empty body.
func (NoContent) Encode() ([]byte, string, error) { return nil, "", nil }

// HTTPStatus implements the status interface.
func (NoContent) HTTPStatus() int { return http.StatusNoContent }

// Headers implements the headers interface.
func (n NoContent) Headers() http.Header {
	h := http.Header{}
	for _, c := range n.Cookies {
		h.Add("Set-Cookie", c.String())
	}
	return h
}
