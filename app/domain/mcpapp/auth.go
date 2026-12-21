package mcpapp

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/foundation/web"
)

// metadata serves RFC 9728 protected resource metadata.
func (s *server) metadata(context.Context, *http.Request) web.Encoder {
	return web.JSON{
		Value: resourceMetadata{
			Resource:             s.resource,
			AuthorizationServers: []string{s.cfg.Issuer},
			ScopesSupported:      auth.Scopes(),
			BearerMethods:        []string{"header"},
			ResourceName:         "keelson MCP server",
		},
		Header: http.Header{"Cache-Control": {"public, max-age=3600"}},
	}
}

type resourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
	BearerMethods        []string `json:"bearer_methods_supported"`
	ResourceName         string   `json:"resource_name"`
}

// checkOrigin refuses a browser page from another site, so a DNS
// rebinding page cannot reach the server. Clients without Origin pass.
func (s *server) checkOrigin(next web.HandlerFunc) web.HandlerFunc {
	return func(ctx context.Context, r *http.Request) web.Encoder {
		if o := r.Header.Get("Origin"); o != "" && !slices.Contains(s.cfg.Origins, o) {
			return rpcFail(http.StatusForbidden, nil, codeInvalidRequest, "Origin not allowed.")
		}
		return next(ctx, r)
	}
}

// authenticate accepts only a bearer token whose audience is this server's
// resource URL, so a token minted for the REST API or another server fails.
// Every MCP client is an agent acting for the token's user.
func (s *server) authenticate(next web.HandlerFunc) web.HandlerFunc {
	return func(ctx context.Context, r *http.Request) web.Encoder {
		p, err := s.authn.Authenticate(ctx, r, auth.Bearer)
		if err != nil {
			challenge := `Bearer resource_metadata="` + s.metadataURL + `", scope="` + strings.Join(auth.Scopes(), " ") + `"`
			if mid.HasBearer(r) {
				challenge += `, error="invalid_token"`
				mid.Deny(ctx, r, "auth.bearer", nil)
			}
			mid.AddEvent(ctx, attribute.String("app.mcp.result", "unauthenticated"))
			return rpcFail(http.StatusUnauthorized, nil, codeUnauthorized, "Authentication required.").with("WWW-Authenticate", challenge)
		}
		if !slices.ContainsFunc(auth.Scopes(), p.HasScope) {
			mid.AddEvent(ctx, attribute.String("app.mcp.result", "insufficient_scope"))
			mid.Deny(ctx, r, "auth.scope", &p)
			challenge := `Bearer error="insufficient_scope", scope="` + strings.Join(auth.Scopes(), " ") +
				`", resource_metadata="` + s.metadataURL + `", error_description="The token holds no scope this server uses."`
			return rpcFail(http.StatusForbidden, nil, codeUnauthorized, "The token holds no scope this server uses.").with("WWW-Authenticate", challenge)
		}
		return next(mid.WithPrincipal(ctx, p.AsAgent()), r)
	}
}
