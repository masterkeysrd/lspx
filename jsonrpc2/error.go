package jsonrpc2

import (
	"encoding/json"
	"fmt"
)

// ErrorCode is a JSON-RPC 2.0 error code as described in section 5.1 of the
// specification.
type ErrorCode int64

const (
	// ParseError is returned when invalid JSON is received by the server.
	ParseError ErrorCode = -32700

	// InvalidRequest is returned when the JSON sent is not a valid Request object.
	InvalidRequest ErrorCode = -32600

	// MethodNotFound is returned when the method does not exist or is not available.
	MethodNotFound ErrorCode = -32601

	// InvalidParams is returned when invalid method parameter(s) are provided.
	InvalidParams ErrorCode = -32602

	// InternalError is returned for an internal JSON-RPC error.
	InternalError ErrorCode = -32603

	// ServerErrorStart is the inclusive lower bound of the range reserved for
	// implementation-defined server errors.
	ServerErrorStart ErrorCode = -32099

	// ServerErrorEnd is the inclusive upper bound of the range reserved for
	// implementation-defined server errors.
	ServerErrorEnd ErrorCode = -32000
)

// Error represents a JSON-RPC 2.0 error object (section 5.1).
// It implements the standard error interface.
type Error struct {
	// Code indicates the error type. MUST be an integer.
	Code ErrorCode `json:"code"`

	// Message is a short, human-readable description of the error.
	// SHOULD be limited to a concise single sentence.
	Message string `json:"message"`

	// Data contains additional information about the error. MAY be omitted.
	// Its structure is defined by the server.
	Data json.RawMessage `json:"data,omitempty"`
}

// Error implements the error interface.
func (e *Error) Error() string {
	if len(e.Data) > 0 {
		return fmt.Sprintf("jsonrpc2 error %d: %s (data: %s)", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("jsonrpc2 error %d: %s", e.Code, e.Message)
}

// IsServerError reports whether the error code falls within the server-defined
// range (ServerErrorStart to ServerErrorEnd, inclusive).
func (e *Error) IsServerError() bool {
	return e.Code >= ServerErrorStart && e.Code <= ServerErrorEnd
}

// NewError returns a new Error with the given code and message.
func NewError(code ErrorCode, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Errorf returns a new Error with the given code and a formatted message.
func Errorf(code ErrorCode, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// NewErrorWithData returns a new Error with additional structured data attached.
// It returns an error if data cannot be marshaled to JSON.
func NewErrorWithData(code ErrorCode, message string, data any) (*Error, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc2: marshal error data: %w", err)
	}
	return &Error{Code: code, Message: message, Data: raw}, nil
}
