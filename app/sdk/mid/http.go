package mid

import (
	"net/http"
	"slices"
	"strings"

	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// The handlers in this file wrap the whole server outside the router, so they
// also cover unmatched paths and static files.

// SecureHeaders sets the security headers that every response carries.
func SecureHeaders(next http.Handler, hsts bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if hsts {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		if isDynamic(r.URL.Path) {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// DescribedBy adds a Link header to API and MCP responses that points the
// client at doc, the llms.txt file that describes the service.
func DescribedBy(next http.Handler, doc string) http.Handler {
	link := "<" + doc + `>; rel="describedby"`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/mcp") {
			w.Header().Add("Link", link)
		}
		next.ServeHTTP(w, r)
	})
}

func isDynamic(path string) bool {
	for _, p := range []string{"/api/", "/auth/", "/hooks/", "/mcp"} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// CORS allows exactly the listed origins.
func CORS(next http.Handler, origins []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin") // a cache must not serve one origin's answer to another

		origin := r.Header.Get("Origin")
		allowed := origin != "" && origin != "null" && slices.Contains(origins, origin)

		if allowed {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
		}

		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			if allowed {
				h := w.Header()
				h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, If-Match, X-CSRF-Protection, traceparent, "+
					"MCP-Protocol-Version, Mcp-Method, Mcp-Name, Last-Event-ID")
				h.Set("Access-Control-Max-Age", "600")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// MaxBody caps every request body. Decode turns the overflow into 413.
func MaxBody(next http.Handler, n int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > n {
			web.WriteProblem(w, http.StatusRequestEntityTooLarge, "The request body is too large.", otel.TraceID(r.Context()))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, n)
		next.ServeHTTP(w, r)
	})
}

// CrossOrigin rejects unsafe cross-origin browser requests. Non-browser
// clients send no Sec-Fetch-Site or Origin header and pass.
func CrossOrigin(next http.Handler, trusted []string) (http.Handler, error) {
	cop := http.NewCrossOriginProtection()
	for _, o := range trusted {
		if err := cop.AddTrustedOrigin(o); err != nil {
			return nil, err
		}
	}
	cop.AddInsecureBypassPattern("POST /hooks/") // server-to-server, verified by HMAC
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		web.WriteProblem(w, http.StatusForbidden, "Cross-origin request blocked.", otel.TraceID(r.Context()))
	}))
	return cop.Handler(next), nil
}
