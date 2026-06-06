package jsonrpc2

import (
	"encoding/json"
	"testing"
)

// TestStringID verifies a string-valued ID.
func TestStringID(t *testing.T) {
	id := StringID("foo")
	if !id.IsString() {
		t.Error("IsString() = false, want true")
	}
	if id.IsNumber() {
		t.Error("IsNumber() = true, want false")
	}
	if id.IsNull() {
		t.Error("IsNull() = true, want false")
	}
	if id.String() != "foo" {
		t.Errorf("String() = %q, want %q", id.String(), "foo")
	}
}

// TestNumberIDZero verifies that NumberID(0) is NOT null.
func TestNumberIDZero(t *testing.T) {
	id := NumberID(0)
	if !id.IsNumber() {
		t.Error("IsNumber() = false, want true")
	}
	if id.IsNull() {
		t.Error("IsNull() = true for NumberID(0), want false — zero is a valid number ID")
	}
	if id.IsString() {
		t.Error("IsString() = true, want false")
	}
}

// TestNumberID42 verifies a non-zero number ID.
func TestNumberID42(t *testing.T) {
	id := NumberID(42)
	if !id.IsNumber() {
		t.Error("IsNumber() = false, want true")
	}
	if id.String() != "42" {
		t.Errorf("String() = %q, want %q", id.String(), "42")
	}
}

// TestNullID verifies the null ID sentinel.
func TestNullID(t *testing.T) {
	if !NullID.IsNull() {
		t.Error("IsNull() = false, want true")
	}
	if NullID.IsString() {
		t.Error("IsString() = true, want false")
	}
	if NullID.IsNumber() {
		t.Error("IsNumber() = true, want false")
	}
	if NullID.String() != "null" {
		t.Errorf("String() = %q, want %q", NullID.String(), "null")
	}
}

// TestIDMarshalJSON verifies MarshalJSON for all three kinds.
func TestIDMarshalJSON(t *testing.T) {
	tests := []struct {
		name string
		id   ID
		want string
	}{
		{"string", StringID("foo"), `"foo"`},
		{"number 1", NumberID(1), `1`},
		{"number 0", NumberID(0), `0`},
		{"null", NullID, `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(tt.id)
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(b) != tt.want {
				t.Errorf("MarshalJSON() = %s, want %s", b, tt.want)
			}
		})
	}
}

// TestIDUnmarshalJSON verifies UnmarshalJSON for all three kinds.
func TestIDUnmarshalJSON(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantStr  bool
		wantNum  bool
		wantNull bool
		wantVal  string // String() value
	}{
		{"string foo", `"foo"`, true, false, false, "foo"},
		{"number 42", `42`, false, true, false, "42"},
		{"number 0", `0`, false, true, false, "0"},
		{"null", `null`, false, false, true, "null"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var id ID
			if err := json.Unmarshal([]byte(tt.input), &id); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", tt.input, err)
			}
			if id.IsString() != tt.wantStr {
				t.Errorf("IsString() = %v, want %v", id.IsString(), tt.wantStr)
			}
			if id.IsNumber() != tt.wantNum {
				t.Errorf("IsNumber() = %v, want %v", id.IsNumber(), tt.wantNum)
			}
			if id.IsNull() != tt.wantNull {
				t.Errorf("IsNull() = %v, want %v", id.IsNull(), tt.wantNull)
			}
			if id.String() != tt.wantVal {
				t.Errorf("String() = %q, want %q", id.String(), tt.wantVal)
			}
		})
	}
}

// TestIDUnmarshalJSONFractional documents how the implementation handles
// fractional numbers: json.Unmarshal into int64 truncates or errors.
// The implementation uses json.Unmarshal(data, &int64) which will return an
// error for 1.5 because it cannot fit into int64 without loss.
func TestIDUnmarshalJSONFractional(t *testing.T) {
	var id ID
	err := json.Unmarshal([]byte(`1.5`), &id)
	// The spec says numbers SHOULD NOT have fractional parts.
	// Our impl returns an error because json.Unmarshal into int64 fails.
	// We simply document the actual behaviour here.
	if err == nil {
		// If somehow it succeeded, the implementation truncated: log the result.
		t.Logf("fractional 1.5 unmarshaled without error, id = %s", id.String())
	} else {
		t.Logf("fractional 1.5 produced expected error: %v", err)
	}
}

// TestIDRoundTrip verifies that marshal → unmarshal gives back the same ID.
func TestIDRoundTrip(t *testing.T) {
	ids := []ID{StringID("hello"), NumberID(0), NumberID(99), NullID}
	for _, orig := range ids {
		t.Run(orig.String(), func(t *testing.T) {
			b, err := json.Marshal(orig)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var got ID
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.String() != orig.String() {
				t.Errorf("round-trip: got %q, want %q", got.String(), orig.String())
			}
			if got.IsString() != orig.IsString() {
				t.Errorf("IsString mismatch after round-trip")
			}
			if got.IsNumber() != orig.IsNumber() {
				t.Errorf("IsNumber mismatch after round-trip")
			}
			if got.IsNull() != orig.IsNull() {
				t.Errorf("IsNull mismatch after round-trip")
			}
		})
	}
}

// TestIDStringMapKey verifies that the same ID always produces the same map key.
func TestIDStringMapKey(t *testing.T) {
	id := NumberID(7)
	m := make(map[string]int)
	m[id.String()] = 1
	// A freshly constructed identical ID must address the same key.
	id2 := NumberID(7)
	if m[id2.String()] != 1 {
		t.Errorf("map key not stable: id.String()=%q, id2.String()=%q", id.String(), id2.String())
	}
}
