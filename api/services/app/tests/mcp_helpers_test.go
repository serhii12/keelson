package tests

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/foundation/fakeidp"
)

const mcpResource = apitest.Origin + "/mcp"

var allScopes = []string{"projects:read", "projects:write", "agents:run", "webhooks:manage", "activity:read"}

// mcpToken mints a token for the MCP resource. org picks the tenant when
// the user belongs to several.
func mcpToken(t *testing.T, env *apitest.Env, sub, org string, scopes ...string) string {
	t.Helper()
	now := time.Now()
	tok, err := fakeidp.Sign(fakeidp.RS256(env.IdP.PrivateKey()), env.IdP.KeyID(), "at+jwt", fakeidp.Claims{
		Issuer: env.IdPURL, Subject: sub, Audience: mcpResource, ClientID: "mcp-test-client", Scope: strings.Join(scopes, " "),
		OrgID: org, IssuedAt: now.Unix(), Expiry: now.Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

type rpcReply struct {
	Status int
	Header http.Header
	ID     jsontext.Value `json:"id"`
	Result jsontext.Value `json:"result"`
	Error  *struct {
		Code    int            `json:"code"`
		Message string         `json:"message"`
		Data    jsontext.Value `json:"data"`
	} `json:"error"`
}

type mcpClient struct {
	t       *testing.T
	h       http.Handler
	token   string
	query   string
	caps    string
	headers map[string]string
	n       int
}

func newMCP(t *testing.T, h http.Handler, token, query string) *mcpClient {
	t.Helper()
	return &mcpClient{t: t, h: h, token: token, query: query, caps: `{"elicitation":{}}`}
}

// rpc sends a 2026-07-28 request with the required headers and _meta.
func (c *mcpClient) rpc(method string, params map[string]jsontext.Value) rpcReply {
	c.t.Helper()
	c.n++
	if params == nil {
		params = map[string]jsontext.Value{}
	}
	params["_meta"] = jsontext.Value(`{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":` + c.caps + `}`)
	body, err := json.Marshal(struct {
		JSONRPC string                    `json:"jsonrpc"`
		ID      int                       `json:"id"`
		Method  string                    `json:"method"`
		Params  map[string]jsontext.Value `json:"params"`
	}{"2.0", c.n, method, params})
	if err != nil {
		c.t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(c.t.Context(), http.MethodPost, apitest.Origin+"/mcp"+c.query, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", method)
	if method == "tools/call" {
		var name string
		if err := json.Unmarshal(params["name"], &name); err != nil {
			c.t.Fatal(err)
		}
		req.Header.Set("Mcp-Name", name)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, req)
	r := rpcReply{Status: w.Code, Header: w.Header()}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
			c.t.Fatalf("%s: body is not JSON-RPC: %v %s", method, err, w.Body)
		}
	}
	return r
}

type mcpTool struct {
	Name         string                    `json:"name"`
	Title        string                    `json:"title"`
	Description  string                    `json:"description"`
	InputSchema  jsontext.Value            `json:"inputSchema"`
	OutputSchema jsontext.Value            `json:"outputSchema"`
	Annotations  map[string]jsontext.Value `json:"annotations"`
}

func (c *mcpClient) list() ([]mcpTool, jsontext.Value) {
	c.t.Helper()
	r := c.rpc("tools/list", nil)
	if r.Error != nil || r.Status != http.StatusOK {
		c.t.Fatalf("tools/list: %d %+v", r.Status, r.Error)
	}
	var res struct {
		Tools      []mcpTool `json:"tools"`
		CacheScope string    `json:"cacheScope"`
		TTLMs      int       `json:"ttlMs"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil {
		c.t.Fatal(err)
	}
	if res.CacheScope != "private" || res.TTLMs <= 0 {
		c.t.Errorf("tools/list must carry ttlMs and cacheScope private, got %d %q", res.TTLMs, res.CacheScope)
	}
	return res.Tools, r.Result
}

func (c *mcpClient) instructions() string {
	c.t.Helper()
	r := c.rpc("server/discover", nil)
	if r.Error != nil {
		c.t.Fatalf("server/discover: %+v", r.Error)
	}
	var res struct {
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil {
		c.t.Fatal(err)
	}
	return res.Instructions
}

type toolCallResult struct {
	ResultType        string         `json:"resultType"`
	IsError           bool           `json:"isError"`
	StructuredContent jsontext.Value `json:"structuredContent"`
	Content           []struct {
		Text string `json:"text"`
	} `json:"content"`
	InputRequests map[string]jsontext.Value `json:"inputRequests"`
	RequestState  string                    `json:"requestState"`
}

func (c *mcpClient) call(name string, args string, extra map[string]jsontext.Value) (rpcReply, toolCallResult) {
	c.t.Helper()
	params := map[string]jsontext.Value{"name": jsontext.Value(`"` + name + `"`), "arguments": jsontext.Value(args)}
	maps.Copy(params, extra)
	r := c.rpc("tools/call", params)
	var res toolCallResult
	if len(r.Result) > 0 {
		if err := json.Unmarshal(r.Result, &res); err != nil {
			c.t.Fatal(err)
		}
	}
	return r, res
}

// callConfirmed runs a tool and accepts a confirmation if the server asks.
func (c *mcpClient) callConfirmed(name, args string) (rpcReply, toolCallResult) {
	c.t.Helper()
	r, res := c.call(name, args, nil)
	if res.ResultType != "input_required" {
		return r, res
	}
	return c.call(name, args, map[string]jsontext.Value{
		"requestState":   jsontext.Value(`"` + res.RequestState + `"`),
		"inputResponses": jsontext.Value(`{"confirm":{"action":"accept","content":{"confirm":true}}}`),
	})
}

// validate checks v against the JSON Schema subset the registry emits.
func validate(schema jsontext.Value, v jsontext.Value) error {
	var s struct {
		Type                 string                    `json:"type"`
		Properties           map[string]jsontext.Value `json:"properties"`
		Required             []string                  `json:"required"`
		AdditionalProperties *bool                     `json:"additionalProperties"`
		Items                jsontext.Value            `json:"items"`
		Enum                 []string                  `json:"enum"`
		MaxLength            *int                      `json:"maxLength"`
	}
	if err := json.Unmarshal(schema, &s); err != nil {
		return err
	}
	switch s.Type {
	case "object":
		var obj map[string]jsontext.Value
		if err := json.Unmarshal(v, &obj); err != nil {
			return fmt.Errorf("want object, got %s", v)
		}
		for _, r := range s.Required {
			if _, ok := obj[r]; !ok {
				return fmt.Errorf("missing required %q", r)
			}
		}
		for k, val := range obj {
			sub, ok := s.Properties[k]
			if !ok {
				if s.AdditionalProperties != nil && !*s.AdditionalProperties {
					return fmt.Errorf("property %q is not in the schema", k)
				}
				continue
			}
			if err := validate(sub, val); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
	case "array":
		var arr []jsontext.Value
		if err := json.Unmarshal(v, &arr); err != nil {
			return fmt.Errorf("want array, got %s", v)
		}
		for i, it := range arr {
			if err := validate(s.Items, it); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
	case "string":
		var str string
		if err := json.Unmarshal(v, &str); err != nil {
			return fmt.Errorf("want string, got %s", v)
		}
		if len(s.Enum) > 0 && !slices.Contains(s.Enum, str) {
			return fmt.Errorf("%q is not in %v", str, s.Enum)
		}
	case "integer", "number":
		var n float64
		if err := json.Unmarshal(v, &n); err != nil {
			return fmt.Errorf("want number, got %s", v)
		}
	case "boolean":
		var b bool
		if err := json.Unmarshal(v, &b); err != nil {
			return fmt.Errorf("want boolean, got %s", v)
		}
	}
	return nil
}

var (
	secretParam = regexp.MustCompile(`(?i)(token|key|password|secret)`)
	nameInText  = regexp.MustCompile(`\b[a-z]+(?:_[a-z0-9]+)+\b`)
)

// schemaIssues walks a schema the way the standard's audit script does. In
// an input schema it checks argument names at every depth.
func schemaIssues(tool string, s jsontext.Value, path string, input bool) []string {
	return walkSchema(tool, s, path, input, true)
}

func walkSchema(tool string, s jsontext.Value, path string, input, root bool) []string {
	var sc struct {
		Type                 string                    `json:"type"`
		Properties           map[string]jsontext.Value `json:"properties"`
		AdditionalProperties *bool                     `json:"additionalProperties"`
		Items                jsontext.Value            `json:"items"`
		AnyOf                jsontext.Value            `json:"anyOf"`
		OneOf                jsontext.Value            `json:"oneOf"`
		AllOf                jsontext.Value            `json:"allOf"`
	}
	if err := json.Unmarshal(s, &sc); err != nil {
		return []string{tool + ": bad schema at " + path}
	}
	var out []string
	if root && input && (sc.Type != "object" || len(sc.AnyOf) > 0 || len(sc.OneOf) > 0 || len(sc.AllOf) > 0) {
		out = append(out, tool+": root must be a plain object")
	}
	if sc.Type == "object" && (sc.AdditionalProperties == nil || *sc.AdditionalProperties) {
		out = append(out, tool+": open object at "+path)
	}
	for k, v := range sc.Properties {
		if input && secretParam.MatchString(k) {
			out = append(out, tool+": secret-like parameter "+path+"."+k)
		}
		out = append(out, walkSchema(tool, v, path+"."+k, input, false)...)
	}
	if len(sc.Items) > 0 {
		out = append(out, walkSchema(tool, sc.Items, path+"[]", input, false)...)
	}
	return out
}
