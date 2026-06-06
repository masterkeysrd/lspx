package jsonrpc2

import (
	"context"
	"testing"
)

// TestHandlerFunc verifies that HandlerFunc delegates to the wrapped function.
func TestHandlerFunc(t *testing.T) {
	called := false
	var hf HandlerFunc = func(_ context.Context, req *Request) (any, error) {
		called = true
		return "ok", nil
	}

	req := &Request{Version: "2.0", Method: "ping"}
	result, err := hf.Handle(context.Background(), req)
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !called {
		t.Error("underlying function was not called")
	}
	if result != "ok" {
		t.Errorf("result = %v, want \"ok\"", result)
	}
}

// TestNotFoundHandler_Request verifies that NotFoundHandler returns a MethodNotFound
// error for a regular request.
func TestNotFoundHandler_Request(t *testing.T) {
	id := NumberID(1)
	req := &Request{Version: "2.0", Method: "foobar", ID: &id}

	result, err := NotFoundHandler.Handle(context.Background(), req)
	if result != nil {
		t.Errorf("result = %v, want nil", result)
	}
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	rpcErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("err type = %T, want *Error", err)
	}
	if rpcErr.Code != MethodNotFound {
		t.Errorf("Code = %d, want %d (MethodNotFound)", rpcErr.Code, MethodNotFound)
	}
}

// TestNotFoundHandler_Notification verifies that NotFoundHandler does not panic
// for a notification (return values are ignored by the caller, but the handler
// must still run without panicking).
func TestNotFoundHandler_Notification(t *testing.T) {
	req := &Request{Version: "2.0", Method: "update"} // no ID → notification

	// Must not panic.
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("NotFoundHandler panicked on notification: %v", r)
		}
	}()

	_, err := NotFoundHandler.Handle(context.Background(), req)
	// The error is MethodNotFound — callers are expected to ignore it for
	// notifications, but the handler itself still returns it.
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	rpcErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("err type = %T, want *Error", err)
	}
	if rpcErr.Code != MethodNotFound {
		t.Errorf("Code = %d, want %d (MethodNotFound)", rpcErr.Code, MethodNotFound)
	}
}

type testParams struct {
	A int `json:"a"`
	B int `json:"b"`
}

type testResult struct {
	Sum int `json:"sum"`
}

// TestHandlerFor verifies that the generic HandlerFor wrapper works correctly.
func TestHandlerFor(t *testing.T) {
	f := func(ctx context.Context, req *testParams) (*testResult, error) {
		return &testResult{Sum: req.A + req.B}, nil
	}

	h := HandlerFor(f)

	reqData := []byte(`{"a": 10, "b": 20}`)
	req := &Request{
		Version: "2.0",
		Method:  "add",
		Params:  reqData,
	}

	res, err := h.Handle(context.Background(), req)
	if err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}

	got, ok := res.(*testResult)
	if !ok {
		t.Fatalf("expected *testResult, got %T", res)
	}

	if got.Sum != 30 {
		t.Errorf("got Sum = %d, want 30", got.Sum)
	}
}
