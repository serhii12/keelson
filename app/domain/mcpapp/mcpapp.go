package mcpapp

import (
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/foundation/web"
)

// Protocol versions. Modern requests carry the version in a header and in
// params._meta; legacy clients start with initialize.
const (
	Version = "2026-07-28"
	metaKey = "io.modelcontextprotocol/"
)

var legacyVersions = []string{"2025-11-25", "2025-06-18"}

// JSON-RPC and MCP error codes. -32000 to -32019 are ours to define.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeNoMethod       = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
	codeUnauthorized   = -32001
	codeHeaderMismatch = -32020
	codeNeedCapability = -32021
	codeBadVersion     = -32022
)

// cacheTTL is how long a client may reuse a list or discover result.
const cacheTTL = 300_000

type server struct {
	cfg         Config
	authn       *auth.Authenticator
	resource    string
	metadataURL string
	info        serverInfo
}

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func newServer(cfg Config) *server {
	resource := strings.TrimSuffix(cfg.PublicOrigin, "/") + Path
	return &server{
		cfg:         cfg,
		authn:       cfg.Auth.ForAudience(resource),
		resource:    resource,
		metadataURL: strings.TrimSuffix(cfg.PublicOrigin, "/") + "/.well-known/oauth-protected-resource",
		info:        serverInfo{Name: "keelson", Version: cfg.Version},
	}
}

type request struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id"`
	Method  string         `json:"method"`
	Params  jsontext.Value `json:"params"`
	Result  jsontext.Value `json:"result"`
	Error   jsontext.Value `json:"error"`
}

type requestMeta struct {
	Meta map[string]jsontext.Value `json:"_meta"`
	Name string                    `json:"name"`
}

// call is one decoded request with what the methods need.
type call struct {
	id      jsontext.Value
	method  string
	params  jsontext.Value
	modern  bool
	caps    jsontext.Value
	request *http.Request
}

func (s *server) handle(ctx context.Context, r *http.Request) web.Encoder {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return rpcFail(http.StatusRequestEntityTooLarge, nil, codeInvalidRequest, "The request body is too large.")
	}
	var req request
	if err := json.Unmarshal(body, &req); err != nil {
		code, msg := codeParse, "The body is not valid JSON."
		if jsontext.Value(body).IsValid() {
			code, msg = codeInvalidRequest, "Send one JSON-RPC request object per POST."
		}
		return rpcFail(http.StatusBadRequest, nil, code, msg)
	}
	switch {
	case req.JSONRPC != "2.0" || (req.Method == "" && (len(req.Result) > 0 || len(req.Error) > 0)):
		return rpcFail(http.StatusBadRequest, req.ID, codeInvalidRequest, "Send a JSON-RPC 2.0 request; servers take no responses.")
	case req.Method == "":
		return rpcFail(http.StatusBadRequest, req.ID, codeInvalidRequest, "The method is missing.")
	case len(req.ID) == 0:
		return accepted{}
	}
	mid.AddEvent(ctx, attribute.String("app.mcp.method", req.Method))

	c, fail := s.negotiate(r, req)
	if fail != nil {
		return fail
	}
	switch req.Method {
	case "server/discover":
		return s.discover(ctx, c)
	case "initialize":
		return s.initialize(ctx, c)
	case "ping":
		return rpcOK(c.id, struct{}{})
	case "tools/list":
		return s.listTools(ctx, c)
	case "tools/call":
		return s.callTool(ctx, c)
	}
	return rpcFail(http.StatusNotFound, c.id, codeNoMethod, "Method not found: "+req.Method)
}

// negotiate checks the version and the header copies of the body. A
// request with _meta or the current version header is modern and must
// match exactly; anything else is a legacy client.
func (s *server) negotiate(r *http.Request, req request) (call, web.Encoder) {
	c := call{id: req.ID, method: req.Method, params: req.Params, request: r}
	var pm requestMeta
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &pm); err != nil {
			return c, rpcFail(http.StatusBadRequest, req.ID, codeInvalidParams, "params must be an object.")
		}
	}
	header := r.Header.Get("MCP-Protocol-Version")
	var bodyVersion string
	if v, ok := pm.Meta[metaKey+"protocolVersion"]; ok {
		if err := json.Unmarshal(v, &bodyVersion); err != nil {
			return c, rpcFail(http.StatusBadRequest, req.ID, codeInvalidParams, "_meta protocolVersion must be a string.")
		}
	}

	c.modern = header == Version || bodyVersion != ""
	if !c.modern {
		if header != "" && !slices.Contains(legacyVersions, header) {
			return c, unsupported(req.ID, header)
		}
		return c, nil
	}

	switch {
	case header == "":
		return c, mismatch(req.ID, "The MCP-Protocol-Version header is required.")
	case bodyVersion == "":
		return c, rpcFail(http.StatusBadRequest, req.ID, codeInvalidParams, "params._meta needs "+metaKey+"protocolVersion.")
	case header != bodyVersion:
		return c, mismatch(req.ID, "MCP-Protocol-Version does not match params._meta.")
	case header != Version:
		return c, unsupported(req.ID, header)
	case r.Header.Get("Mcp-Method") != req.Method:
		return c, mismatch(req.ID, "The Mcp-Method header must equal the method.")
	}
	caps, ok := pm.Meta[metaKey+"clientCapabilities"]
	if !ok {
		return c, rpcFail(http.StatusBadRequest, req.ID, codeInvalidParams, "params._meta needs "+metaKey+"clientCapabilities.")
	}
	c.caps = caps
	if req.Method == "tools/call" && headerName(r.Header.Get("Mcp-Name")) != pm.Name {
		return c, mismatch(req.ID, "The Mcp-Name header must equal params.name.")
	}
	return c, nil
}

// headerName decodes the =?base64?...?= form that carries non-ASCII names.
func headerName(v string) string {
	if enc, ok := strings.CutPrefix(v, "=?base64?"); ok {
		if enc, ok = strings.CutSuffix(enc, "?="); ok {
			if b, err := base64.StdEncoding.DecodeString(enc); err == nil {
				return string(b)
			}
		}
	}
	return v
}

func mismatch(id jsontext.Value, msg string) web.Encoder {
	return rpcFail(http.StatusBadRequest, id, codeHeaderMismatch, msg)
}

func unsupported(id jsontext.Value, requested string) web.Encoder {
	data := versionData{Supported: append([]string{Version}, legacyVersions...), Requested: requested}
	return rpcFailData(http.StatusBadRequest, id, codeBadVersion, "Unsupported protocol version.", data)
}

type versionData struct {
	Supported []string `json:"supported"`
	Requested string   `json:"requested"`
}

type discoverResult struct {
	ResultType        string       `json:"resultType"`
	SupportedVersions []string     `json:"supportedVersions"`
	Capabilities      capabilities `json:"capabilities"`
	Instructions      string       `json:"instructions"`
	TTLMs             int          `json:"ttlMs"`
	CacheScope        string       `json:"cacheScope"`
	Meta              resultMeta   `json:"_meta"`
}

// resultMeta is the _meta of every result.
type resultMeta struct {
	ServerInfo serverInfo `json:"io.modelcontextprotocol/serverInfo"`
}

type capabilities struct {
	Tools struct{} `json:"tools"`
}

func (s *server) discover(ctx context.Context, c call) web.Encoder {
	tools := s.visible(ctx, c.request)
	return rpcOK(c.id, discoverResult{
		ResultType: "complete", SupportedVersions: append([]string{Version}, legacyVersions...),
		Instructions: instructions(tools, s.cfg.Actions), TTLMs: cacheTTL, CacheScope: "private", Meta: s.meta(),
	})
}

type initializeResult struct {
	ProtocolVersion string       `json:"protocolVersion"`
	Capabilities    capabilities `json:"capabilities"`
	ServerInfo      serverInfo   `json:"serverInfo"`
	Instructions    string       `json:"instructions"`
}

// initialize answers 2025-11-25 clients with the same instructions that
// server/discover returns. No session id is minted.
func (s *server) initialize(ctx context.Context, c call) web.Encoder {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	v := legacyVersions[0]
	if err := json.Unmarshal(c.params, &p); err == nil && slices.Contains(legacyVersions, p.ProtocolVersion) {
		v = p.ProtocolVersion
	}
	tools := s.visible(ctx, c.request)
	return rpcOK(c.id, initializeResult{ProtocolVersion: v, ServerInfo: s.info, Instructions: instructions(tools, s.cfg.Actions)})
}

func (s *server) meta() resultMeta { return resultMeta{ServerInfo: s.info} }
