package jsonrpc2

import (
	"fmt"
	"strconv"
)

// jsonNull is the JSON encoding of null, used as a sentinel to avoid
// allocating []byte("null") on every MarshalJSON call.
var jsonNull = []byte("null")

// ID represents a JSON-RPC 2.0 request identifier.
//
// Per the specification (section 4), an ID MUST contain a String, Number, or
// Null value. Numbers SHOULD NOT contain fractional parts.
//
// Use [StringID], [NumberID], or [NullID] to construct an ID.
type ID struct {
	str   string
	num   int64
	isStr bool
	isNum bool
	// if neither isStr nor isNum → null
}

// StringID returns an ID whose value is the given string.
func StringID(s string) ID {
	return ID{str: s, isStr: true}
}

// NumberID returns an ID whose value is the given integer.
func NumberID(n int64) ID {
	return ID{num: n, isNum: true}
}

// NullID is a null ID. The specification discourages using Null as a request
// ID; it is used in error responses when the request ID cannot be determined.
var NullID = ID{}

// IsNull reports whether the ID is null.
func (id ID) IsNull() bool { return !id.isStr && !id.isNum }

// IsString reports whether the ID is a string.
func (id ID) IsString() bool { return id.isStr }

// IsNumber reports whether the ID is a number.
func (id ID) IsNumber() bool { return id.isNum }

// String returns a human-readable representation of the ID.
func (id ID) String() string {
	switch {
	case id.isStr:
		return id.str
	case id.isNum:
		return strconv.FormatInt(id.num, 10)
	default:
		return "null"
	}
}

// MarshalJSON encodes the ID as a JSON string, number, or null.
// It uses strconv directly to avoid allocating an inner json.Encoder.
func (id ID) MarshalJSON() ([]byte, error) {
	switch {
	case id.isStr:
		// Fast path: if the string does not need escaping, manually construct the quoted byte slice.
		needsEsc := false
		for i := 0; i < len(id.str); i++ {
			c := id.str[i]
			if c == '"' || c == '\\' || c < 0x20 {
				needsEsc = true
				break
			}
		}
		if !needsEsc {
			buf := make([]byte, len(id.str)+2)
			buf[0] = '"'
			copy(buf[1:], id.str)
			buf[len(buf)-1] = '"'
			return buf, nil
		}
		// strconv.AppendQuote handles all JSON string escaping.
		return strconv.AppendQuote(nil, id.str), nil
	case id.isNum:
		return strconv.AppendInt(nil, id.num, 10), nil
	default:
		// Return the shared sentinel; callers only read, never modify.
		return jsonNull, nil
	}
}

// UnmarshalJSON decodes a JSON string, number, or null into an ID.
// It uses strconv directly to avoid allocating an inner json.Decoder.
func (id *ID) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] == 'n' { // "null"
		*id = NullID
		return nil
	}
	if data[0] == '"' {
		// Fast path: if there is no backslash in the quoted string, we can just slice
		// and convert to string, avoiding strconv.Unquote which always parses and allocates.
		hasEsc := false
		for i := 1; i < len(data)-1; i++ {
			if data[i] == '\\' {
				hasEsc = true
				break
			}
		}
		if !hasEsc && len(data) >= 2 {
			*id = StringID(string(data[1 : len(data)-1]))
			return nil
		}
		// strconv.Unquote parses a JSON/Go-quoted string without a second decoder.
		s, err := strconv.Unquote(string(data))
		if err != nil {
			return fmt.Errorf("jsonrpc2: unmarshal string id: %w", err)
		}
		*id = StringID(s)
		return nil
	}
	// Number — JSON integers fit in int64; fractional parts are rejected.
	n, err := parseIntBytes(data)
	if err != nil {
		return fmt.Errorf("jsonrpc2: unmarshal number id: %w", err)
	}
	*id = NumberID(n)
	return nil
}

// parseIntBytes parses a base-10 decimal integer from a byte slice without allocations.
func parseIntBytes(b []byte) (int64, error) {
	if len(b) == 0 {
		return 0, strconv.ErrSyntax
	}
	neg := false
	if b[0] == '-' {
		neg = true
		b = b[1:]
	} else if b[0] == '+' {
		b = b[1:]
	}
	if len(b) == 0 {
		return 0, strconv.ErrSyntax
	}
	var n int64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, strconv.ErrSyntax
		}
		// check overflow
		if n > (9223372036854775807-int64(c-'0'))/10 {
			return 0, strconv.ErrRange
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n, nil
	}
	return n, nil
}
