package mid

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/business/sdk/idem"
	"github.com/serhii12/keelson/foundation/web"
)

// IdempotencyHeader is the request header that carries the key.
const IdempotencyHeader = "Idempotency-Key"

// Idempotency makes a POST safe to retry. It must run inside Transaction so
// the key row commits or rolls back with the write.
func Idempotency() web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) web.Encoder {
			key := r.Header.Get(IdempotencyHeader)
			if key == "" {
				return next(ctx, r)
			}
			if len(key) > 255 || !printable(key) {
				return errs.Errorf(errs.InvalidArgument, "Idempotency-Key must be 1 to 255 printable characters.")
			}

			p, ok := auth.GetPrincipal(ctx)
			if !ok {
				return errs.Errorf(errs.Internal, "idempotency needs an authenticated route")
			}
			tx, err := GetTx(ctx)
			if err != nil {
				return errs.From(err)
			}

			body, err := io.ReadAll(r.Body)
			if err != nil {
				return errs.ReadBody(err)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))

			h := sha256.New()
			h.Write([]byte(r.Method + " " + r.URL.Path + "\n"))
			h.Write(body)
			k := idem.Key{TenantID: p.TenantID, UserID: p.UserID, Key: key}

			stored, found, err := idem.Begin(ctx, tx, k, h.Sum(nil))
			switch {
			case errors.Is(err, idem.ErrMismatch):
				return errs.Errorf(errs.Unprocessable, "This Idempotency-Key was used with a different request.")
			case errors.Is(err, idem.ErrInProgress):
				return errs.Errorf(errs.Conflict, "A request with this Idempotency-Key is still running.")
			case err != nil:
				return errs.Wrap(errs.Internal, err, "")
			case found:
				h := http.Header{}
				for k, v := range stored.Headers {
					h.Set(k, v)
				}
				return replay{status: stored.Status, ctype: stored.ContentType, body: stored.Body, header: h, replayed: true}
			}

			resp := next(ctx, r)
			if isError(resp) {
				return resp // the transaction rolls back and takes the key row with it
			}

			data, ctype, err := encode(resp)
			if err != nil {
				return errs.Wrap(errs.Internal, err, "")
			}
			out := replay{status: statusOf(resp), ctype: ctype, body: data, header: headersOf(resp)}
			kept := map[string]string{}
			for _, name := range replayedHeaders {
				if v := out.header.Get(name); v != "" {
					kept[name] = v
				}
			}
			if err := idem.Finish(ctx, tx, k, idem.Response{Status: out.status, ContentType: ctype, Body: data, Headers: kept}); err != nil {
				return errs.Wrap(errs.Internal, err, "")
			}
			return out
		}
	}
}

// replayedHeaders are the response headers a replay repeats. Set-Cookie and
// the like are never stored.
var replayedHeaders = []string{"Location", "ETag", "Content-Location"}

func printable(s string) bool {
	for _, c := range s {
		if c < 0x21 || c > 0x7e {
			return false
		}
	}
	return true
}

func encode(resp web.Encoder) ([]byte, string, error) {
	if resp == nil {
		return nil, "", nil
	}
	return resp.Encode()
}

type httpHeaders interface{ Headers() http.Header }

func headersOf(resp web.Encoder) http.Header {
	if h, ok := resp.(httpHeaders); ok {
		return h.Headers()
	}
	return nil
}

type replay struct {
	status   int
	ctype    string
	body     []byte
	header   http.Header
	replayed bool
}

func (r replay) Encode() ([]byte, string, error) { return r.body, r.ctype, nil }
func (r replay) HTTPStatus() int                 { return r.status }
func (r replay) Headers() http.Header {
	h := r.header.Clone()
	if h == nil {
		h = http.Header{}
	}
	if r.replayed {
		h.Set("Idempotent-Replayed", "true")
	}
	return h
}
