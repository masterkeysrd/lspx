package jsonrpc2

import (
	"encoding/json"
	"fmt"
)

// Version is the JSON-RPC protocol version string. All messages MUST set the
// "jsonrpc" member to this value.
const Version = "2.0"

// Request represents a JSON-RPC 2.0 Request object (section 4).
//
// When ID is nil the request is a Notification (section 4.1): the server
// MUST NOT reply.
type Request struct {
	// Version specifies the JSON-RPC protocol version. MUST be "2.0".
	Version string `json:"jsonrpc"`

	// Method is the name of the method to be invoked.
	// Names starting with "rpc." are reserved for system extensions.
	Method string `json:"method"`

	// Params holds the parameter values as a raw JSON value.
	// When present it MUST be a JSON Array (by-position) or Object (by-name).
	Params json.RawMessage `json:"params,omitempty"`

	// ID is the request identifier. When nil, the request is a Notification.
	ID *ID `json:"id,omitempty"`
}

// IsNotification reports whether the request is a Notification (no ID).
func (r *Request) IsNotification() bool {
	return r.ID == nil
}

type requestWithID struct {
	Request
	idVal ID
}

// NewRequest creates a new Request with the given ID, method, and params.
//
// params may be nil, a JSON Array value, a JSON Object value, or any Go value
// that marshals to one of those. The function returns an error if params
// cannot be marshaled or is not a structured JSON value.
func NewRequest(id ID, method string, params any) (*Request, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc2: new request: %w", err)
	}
	r := &requestWithID{
		Request: Request{
			Version: Version,
			Method:  method,
			Params:  raw,
		},
		idVal: id,
	}
	r.Request.ID = &r.idVal
	return &r.Request, nil
}

// NewNotification creates a new Notification with the given method and params.
//
// A Notification is a Request without an ID; the server MUST NOT reply to it.
func NewNotification(method string, params any) (*Request, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc2: new notification: %w", err)
	}
	return &Request{
		Version: Version,
		Method:  method,
		Params:  raw,
	}, nil
}

// Response represents a JSON-RPC 2.0 Response object (section 5).
//
// Exactly one of Result or Error MUST be set. Both MUST NOT be set at the
// same time.
type Response struct {
	// Version specifies the JSON-RPC protocol version. MUST be "2.0".
	Version string `json:"jsonrpc"`

	// Result is the result of the method invocation on success.
	// MUST NOT exist if there was an error.
	Result json.RawMessage `json:"result,omitempty"`

	// Error describes the error that occurred.
	// MUST NOT exist if there was no error.
	Error *Error `json:"error,omitempty"`

	// ID mirrors the ID of the corresponding Request object.
	// MUST be Null when the request ID could not be determined (e.g. parse error).
	ID ID `json:"id"`
}

// IsError reports whether the response contains an error.
func (r *Response) IsError() bool {
	return r.Error != nil
}

// UnmarshalResult unmarshals the response result into v.
// Returns r.Error if the response is an error response.
func (r *Response) UnmarshalResult(v any) error {
	if r.Error != nil {
		return r.Error
	}
	return json.Unmarshal(r.Result, v)
}

// NewResponse creates a successful Response for the given id and result.
// result is marshaled to JSON; an error is returned if marshaling fails.
func NewResponse(id ID, result any) (*Response, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc2: marshal result: %w", err)
	}
	return &Response{
		Version: Version,
		Result:  raw,
		ID:      id,
	}, nil
}

// NewErrorResponse creates an error Response for the given id and error.
func NewErrorResponse(id ID, rpcErr *Error) *Response {
	return &Response{
		Version: Version,
		Error:   rpcErr,
		ID:      id,
	}
}

// marshalParams marshals params to JSON. Returns nil for nil params.
// Returns an error if the resulting JSON is not a structured value (Array or Object).
func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("marshal params: %w", err)
	}
	if len(raw) > 0 && raw[0] != '{' && raw[0] != '[' {
		return nil, fmt.Errorf("params must be a JSON Object or Array, got: %.32s", raw)
	}
	return raw, nil
}
