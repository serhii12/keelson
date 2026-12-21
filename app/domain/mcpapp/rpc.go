package mcpapp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
)

type rpcError struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    jsontext.Value `json:"data,omitzero"`
}

type rpcResponse struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id"`
	Result  jsontext.Value `json:"result,omitzero"`
	Error   *rpcError      `json:"error,omitzero"`
}

// reply is one JSON-RPC response with its HTTP status and headers.
type reply struct {
	status int
	header http.Header
	body   rpcResponse
}

func (r reply) Encode() ([]byte, string, error) {
	data, err := json.Marshal(r.body)
	return data, "application/json", err
}

func (r reply) HTTPStatus() int      { return r.status }
func (r reply) Headers() http.Header { return r.header }

func (r reply) with(key, value string) reply {
	if r.header == nil {
		r.header = http.Header{}
	}
	r.header.Set(key, value)
	return r
}

// rpcOK, rpcFail and rpcFailData are the only ways the server answers a request.
func rpcOK[T any](id jsontext.Value, result T) reply {
	data, err := json.Marshal(result)
	if err != nil {
		return rpcFail(http.StatusInternalServerError, id, codeInternal, "Internal error.")
	}
	return reply{status: http.StatusOK, body: rpcResponse{JSONRPC: "2.0", ID: id, Result: data}}
}

func rpcFail(status int, id jsontext.Value, code int, msg string) reply {
	if len(id) == 0 {
		id = jsontext.Value("null")
	}
	return reply{status: status, body: rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}}
}

func rpcFailData[T any](status int, id jsontext.Value, code int, msg string, data T) reply {
	r := rpcFail(status, id, code, msg)
	if d, err := json.Marshal(data); err == nil {
		r.body.Error.Data = d
	}
	return r
}

// accepted answers a notification: 202 and no body.
type accepted struct{}

func (accepted) Encode() ([]byte, string, error) { return nil, "", nil }
func (accepted) HTTPStatus() int                 { return http.StatusAccepted }
