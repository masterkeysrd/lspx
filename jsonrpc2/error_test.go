package jsonrpc2

import (
	"encoding/json"
	"testing"
)

// TestErrorCodeValues verifies that each pre-defined error code constant matches
// the exact integer value prescribed by the JSON-RPC 2.0 specification.
func TestErrorCodeValues(t *testing.T) {
	tests := []struct {
		name string
		got  ErrorCode
		want ErrorCode
	}{
		{"ParseError", ParseError, -32700},
		{"InvalidRequest", InvalidRequest, -32600},
		{"MethodNotFound", MethodNotFound, -32601},
		{"InvalidParams", InvalidParams, -32602},
		{"InternalError", InternalError, -32603},
		{"ServerErrorStart", ServerErrorStart, -32099},
		{"ServerErrorEnd", ServerErrorEnd, -32000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("%s = %d, want %d", tt.name, tt.got, tt.want)
			}
		})
	}
}

// TestErrorError checks the Error.Error() string format.
func TestErrorError(t *testing.T) {
	t.Run("without data", func(t *testing.T) {
		e := NewError(MethodNotFound, "method not found")
		got := e.Error()
		want := "jsonrpc2 error -32601: method not found"
		if got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	})

	t.Run("with data", func(t *testing.T) {
		e, err := NewErrorWithData(InternalError, "boom", map[string]string{"detail": "x"})
		if err != nil {
			t.Fatalf("NewErrorWithData: %v", err)
		}
		s := e.Error()
		if s == "" {
			t.Fatal("Error() returned empty string")
		}
		const needle = "(data:"
		found := false
		for i := 0; i+len(needle) <= len(s); i++ {
			if s[i:i+len(needle)] == needle {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Error() = %q, expected to contain %q", s, needle)
		}
	})
}

// TestIsServerError verifies the in-range and out-of-range behaviour.
func TestIsServerError(t *testing.T) {
	tests := []struct {
		code ErrorCode
		want bool
	}{
		{ServerErrorStart, true}, // -32099 — lower bound, inclusive
		{ServerErrorEnd, true},   // -32000 — upper bound, inclusive
		{-32050, true},           // midpoint
		{ParseError, false},      // -32700 — standard error
		{InvalidRequest, false},  // -32600
		{0, false},               // zero
		{-32100, false},          // just below ServerErrorStart
		{-31999, false},          // just above ServerErrorEnd
	}
	for _, tt := range tests {
		e := &Error{Code: tt.code}
		if got := e.IsServerError(); got != tt.want {
			t.Errorf("IsServerError() for code %d = %v, want %v", tt.code, got, tt.want)
		}
	}
}

// TestNewError checks that NewError sets Code and Message and leaves Data nil.
func TestNewError(t *testing.T) {
	e := NewError(InvalidParams, "bad params")
	if e.Code != InvalidParams {
		t.Errorf("Code = %d, want %d", e.Code, InvalidParams)
	}
	if e.Message != "bad params" {
		t.Errorf("Message = %q, want %q", e.Message, "bad params")
	}
	if e.Data != nil {
		t.Errorf("Data = %v, want nil", e.Data)
	}
}

// TestErrorf verifies that Errorf formats the message correctly.
func TestErrorf(t *testing.T) {
	e := Errorf(InternalError, "value %d is invalid", 42)
	if e.Code != InternalError {
		t.Errorf("Code = %d, want %d", e.Code, InternalError)
	}
	want := "value 42 is invalid"
	if e.Message != want {
		t.Errorf("Message = %q, want %q", e.Message, want)
	}
}

// TestNewErrorWithData verifies data marshaling and rejects unmarshalable data.
func TestNewErrorWithData(t *testing.T) {
	t.Run("valid data", func(t *testing.T) {
		type detail struct {
			Field string `json:"field"`
		}
		e, err := NewErrorWithData(InvalidParams, "validation failed", detail{Field: "name"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if e.Code != InvalidParams {
			t.Errorf("Code = %d, want %d", e.Code, InvalidParams)
		}
		if e.Message != "validation failed" {
			t.Errorf("Message = %q, want %q", e.Message, "validation failed")
		}
		var got detail
		if err := json.Unmarshal(e.Data, &got); err != nil {
			t.Fatalf("unmarshal Data: %v", err)
		}
		if got.Field != "name" {
			t.Errorf("Data.Field = %q, want %q", got.Field, "name")
		}
	})

	t.Run("unmarshalable data returns error", func(t *testing.T) {
		ch := make(chan int)
		_, err := NewErrorWithData(InternalError, "boom", ch)
		if err == nil {
			t.Fatal("expected error for channel value, got nil")
		}
	})
}

// TestErrorJSONRoundTrip verifies that an Error survives a marshal/unmarshal cycle.
func TestErrorJSONRoundTrip(t *testing.T) {
	original := &Error{
		Code:    -32050,
		Message: "custom server error",
		Data:    json.RawMessage(`{"hint":"try again"}`),
	}

	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var got Error
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if got.Code != original.Code {
		t.Errorf("Code = %d, want %d", got.Code, original.Code)
	}
	if got.Message != original.Message {
		t.Errorf("Message = %q, want %q", got.Message, original.Message)
	}
	if string(got.Data) != string(original.Data) {
		t.Errorf("Data = %s, want %s", got.Data, original.Data)
	}
}
