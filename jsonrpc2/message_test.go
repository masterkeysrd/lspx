package jsonrpc2

import (
	"encoding/json"
	"testing"
)

// ---- NewRequest tests -------------------------------------------------------

// TestNewRequest_Version checks that NewRequest sets Version to "2.0".
func TestNewRequest_Version(t *testing.T) {
	req, err := NewRequest(NumberID(1), "ping", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if req.Version != "2.0" {
		t.Errorf("Version = %q, want %q", req.Version, "2.0")
	}
}

// TestNewRequest_IDNonNil checks that the ID pointer is non-nil.
func TestNewRequest_IDNonNil(t *testing.T) {
	req, err := NewRequest(NumberID(1), "ping", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if req.ID == nil {
		t.Error("ID is nil, want non-nil")
	}
}

// TestNewRequest_NilParams checks that nil params produces nil/empty Params.
func TestNewRequest_NilParams(t *testing.T) {
	req, err := NewRequest(NumberID(1), "ping", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if len(req.Params) != 0 {
		t.Errorf("Params = %s, want nil/empty", req.Params)
	}
}

// TestNewRequest_ArrayParams checks array params.
func TestNewRequest_ArrayParams(t *testing.T) {
	req, err := NewRequest(NumberID(1), "subtract", []int{42, 23})
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	want := "[42,23]"
	if string(req.Params) != want {
		t.Errorf("Params = %s, want %s", req.Params, want)
	}
}

// TestNewRequest_ObjectParams checks object params.
func TestNewRequest_ObjectParams(t *testing.T) {
	req, err := NewRequest(NumberID(1), "method", map[string]int{"a": 1})
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	// Unmarshal and compare to avoid key-ordering sensitivity.
	var got map[string]int
	if err := json.Unmarshal(req.Params, &got); err != nil {
		t.Fatalf("unmarshal params: %v", err)
	}
	if got["a"] != 1 {
		t.Errorf("params[\"a\"] = %d, want 1", got["a"])
	}
}

// TestNewRequest_ScalarParamsError checks that a scalar (non-structured) param is rejected.
func TestNewRequest_ScalarParamsError(t *testing.T) {
	_, err := NewRequest(NumberID(1), "method", 42)
	if err == nil {
		t.Error("expected error for scalar params, got nil")
	}
}

// TestNewRequest_IsNotification checks that a Request created with NewRequest is not a notification.
func TestNewRequest_IsNotification(t *testing.T) {
	req, err := NewRequest(NumberID(1), "ping", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if req.IsNotification() {
		t.Error("IsNotification() = true, want false")
	}
}

// ---- NewNotification tests --------------------------------------------------

// TestNewNotification_IDNil checks that a notification has a nil ID.
func TestNewNotification_IDNil(t *testing.T) {
	n, err := NewNotification("update", nil)
	if err != nil {
		t.Fatalf("NewNotification: %v", err)
	}
	if n.ID != nil {
		t.Errorf("ID = %v, want nil", n.ID)
	}
}

// TestNewNotification_IsNotification checks IsNotification() == true.
func TestNewNotification_IsNotification(t *testing.T) {
	n, err := NewNotification("update", nil)
	if err != nil {
		t.Fatalf("NewNotification: %v", err)
	}
	if !n.IsNotification() {
		t.Error("IsNotification() = false, want true")
	}
}

// TestNewNotification_NilParams checks that nil params is accepted.
func TestNewNotification_NilParams(t *testing.T) {
	n, err := NewNotification("update", nil)
	if err != nil {
		t.Fatalf("NewNotification: %v", err)
	}
	if len(n.Params) != 0 {
		t.Errorf("Params = %s, want nil/empty", n.Params)
	}
}

// TestNewNotification_ArrayParams checks that array params are marshaled correctly.
func TestNewNotification_ArrayParams(t *testing.T) {
	n, err := NewNotification("update", []int{7})
	if err != nil {
		t.Fatalf("NewNotification: %v", err)
	}
	want := "[7]"
	if string(n.Params) != want {
		t.Errorf("Params = %s, want %s", n.Params, want)
	}
}

// ---- NewResponse tests ------------------------------------------------------

// TestNewResponse_Fields checks Version, non-nil Result, nil Error.
func TestNewResponse_Fields(t *testing.T) {
	resp, err := NewResponse(NumberID(1), 19)
	if err != nil {
		t.Fatalf("NewResponse: %v", err)
	}
	if resp.Version != "2.0" {
		t.Errorf("Version = %q, want %q", resp.Version, "2.0")
	}
	if len(resp.Result) == 0 {
		t.Error("Result is empty, want non-empty")
	}
	if resp.Error != nil {
		t.Errorf("Error = %v, want nil", resp.Error)
	}
}

// TestNewResponse_IsError checks IsError() == false.
func TestNewResponse_IsError(t *testing.T) {
	resp, err := NewResponse(NumberID(1), 19)
	if err != nil {
		t.Fatalf("NewResponse: %v", err)
	}
	if resp.IsError() {
		t.Error("IsError() = true, want false")
	}
}

// TestNewResponse_UnmarshalResult checks UnmarshalResult into the correct type.
func TestNewResponse_UnmarshalResult(t *testing.T) {
	resp, err := NewResponse(NumberID(1), 19)
	if err != nil {
		t.Fatalf("NewResponse: %v", err)
	}
	var result int
	if err := resp.UnmarshalResult(&result); err != nil {
		t.Fatalf("UnmarshalResult: %v", err)
	}
	if result != 19 {
		t.Errorf("result = %d, want 19", result)
	}
}

// ---- NewErrorResponse tests -------------------------------------------------

// TestNewErrorResponse_Fields checks Version, Error set, Result nil.
func TestNewErrorResponse_Fields(t *testing.T) {
	rpcErr := NewError(MethodNotFound, "method not found")
	resp := NewErrorResponse(StringID("1"), rpcErr)
	if resp.Version != "2.0" {
		t.Errorf("Version = %q, want %q", resp.Version, "2.0")
	}
	if resp.Error == nil {
		t.Error("Error is nil, want non-nil")
	}
	if len(resp.Result) != 0 {
		t.Errorf("Result = %s, want nil/empty", resp.Result)
	}
}

// TestNewErrorResponse_IsError checks IsError() == true.
func TestNewErrorResponse_IsError(t *testing.T) {
	rpcErr := NewError(MethodNotFound, "method not found")
	resp := NewErrorResponse(StringID("1"), rpcErr)
	if !resp.IsError() {
		t.Error("IsError() = false, want true")
	}
}

// TestNewErrorResponse_UnmarshalResultReturnsError checks that UnmarshalResult returns the error.
func TestNewErrorResponse_UnmarshalResultReturnsError(t *testing.T) {
	rpcErr := NewError(MethodNotFound, "method not found")
	resp := NewErrorResponse(StringID("1"), rpcErr)
	var v int
	err := resp.UnmarshalResult(&v)
	if err == nil {
		t.Fatal("expected error from UnmarshalResult on error response, got nil")
	}
}

// ---- Spec wire examples (JSON marshal) --------------------------------------

// TestSpecWire_Request verifies the spec example: subtract([42,23]) id=1.
func TestSpecWire_Request(t *testing.T) {
	req, err := NewRequest(NumberID(1), "subtract", []int{42, 23})
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Parse both sides to compare structurally.
	var got, want map[string]any
	_ = json.Unmarshal(b, &got)
	_ = json.Unmarshal([]byte(`{"jsonrpc":"2.0","method":"subtract","params":[42,23],"id":1}`), &want)

	if got["jsonrpc"] != want["jsonrpc"] {
		t.Errorf("jsonrpc = %v, want %v", got["jsonrpc"], want["jsonrpc"])
	}
	if got["method"] != want["method"] {
		t.Errorf("method = %v, want %v", got["method"], want["method"])
	}
	gotParams, _ := json.Marshal(got["params"])
	wantParams, _ := json.Marshal(want["params"])
	if string(gotParams) != string(wantParams) {
		t.Errorf("params = %s, want %s", gotParams, wantParams)
	}
	// ID should be numeric 1.
	if got["id"] != float64(1) {
		t.Errorf("id = %v (%T), want 1", got["id"], got["id"])
	}
}

// TestSpecWire_Notification verifies the spec example: update([1,2,3,4,5]).
func TestSpecWire_Notification(t *testing.T) {
	n, err := NewNotification("update", []int{1, 2, 3, 4, 5})
	if err != nil {
		t.Fatalf("NewNotification: %v", err)
	}
	b, err := json.Marshal(n)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["jsonrpc"] != "2.0" {
		t.Errorf("jsonrpc = %v, want 2.0", got["jsonrpc"])
	}
	if got["method"] != "update" {
		t.Errorf("method = %v, want update", got["method"])
	}
	if _, hasID := got["id"]; hasID {
		t.Error("notification must not have an id field")
	}
}

// TestSpecWire_SuccessResponse verifies a result:19 id:1 response.
func TestSpecWire_SuccessResponse(t *testing.T) {
	resp, err := NewResponse(NumberID(1), 19)
	if err != nil {
		t.Fatalf("NewResponse: %v", err)
	}
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["jsonrpc"] != "2.0" {
		t.Errorf("jsonrpc = %v, want 2.0", got["jsonrpc"])
	}
	if got["result"] != float64(19) {
		t.Errorf("result = %v, want 19", got["result"])
	}
	if got["id"] != float64(1) {
		t.Errorf("id = %v, want 1", got["id"])
	}
}

// TestSpecWire_ErrorResponse verifies a MethodNotFound error response with string id "1".
func TestSpecWire_ErrorResponse(t *testing.T) {
	rpcErr := NewError(MethodNotFound, "Method not found")
	resp := NewErrorResponse(StringID("1"), rpcErr)
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["jsonrpc"] != "2.0" {
		t.Errorf("jsonrpc = %v, want 2.0", got["jsonrpc"])
	}
	if got["id"] != "1" {
		t.Errorf("id = %v (%T), want \"1\"", got["id"], got["id"])
	}
	errObj, ok := got["error"].(map[string]any)
	if !ok {
		t.Fatalf("error field is not an object: %T", got["error"])
	}
	if errObj["code"] != float64(-32601) {
		t.Errorf("error.code = %v, want -32601", errObj["code"])
	}
	if errObj["message"] != "Method not found" {
		t.Errorf("error.message = %v, want \"Method not found\"", errObj["message"])
	}
}
