package main

import (
	"encoding/json"
	"fmt"
)

type MetaModel struct {
	MetaData      MetaData       `json:"metaData"`
	Requests      []Request      `json:"requests"`
	Notifications []Notification `json:"notifications"`
	Structures    []Structure    `json:"structures"`
	Enumerations  []Enumeration  `json:"enumerations"`
	TypeAliases   []TypeAlias    `json:"typeAliases"`
}

type MetaData struct {
	Version string `json:"version"`
}

type Request struct {
	Method              string          `json:"method"`
	TypeName            string          `json:"typeName,omitempty"`
	Params              json.RawMessage `json:"params,omitempty"` // Type or Type[]
	Result              TypeWrapper     `json:"result"`
	PartialResult       *TypeWrapper    `json:"partialResult,omitempty"`
	ErrorData           *TypeWrapper    `json:"errorData,omitempty"`
	RegistrationMethod  string          `json:"registrationMethod,omitempty"`
	RegistrationOptions *TypeWrapper    `json:"registrationOptions,omitempty"`
	MessageDirection    string          `json:"messageDirection"`
	ClientCapability    string          `json:"clientCapability,omitempty"`
	ServerCapability    string          `json:"serverCapability,omitempty"`
	Documentation       string          `json:"documentation,omitempty"`
}

type Notification struct {
	Method              string          `json:"method"`
	TypeName            string          `json:"typeName,omitempty"`
	Params              json.RawMessage `json:"params,omitempty"` // Type or Type[]
	RegistrationMethod  string          `json:"registrationMethod,omitempty"`
	RegistrationOptions *TypeWrapper    `json:"registrationOptions,omitempty"`
	MessageDirection    string          `json:"messageDirection"`
	ClientCapability    string          `json:"clientCapability,omitempty"`
	ServerCapability    string          `json:"serverCapability,omitempty"`
	Documentation       string          `json:"documentation,omitempty"`
}

type Structure struct {
	Name          string        `json:"name"`
	Extends       []TypeWrapper `json:"extends,omitempty"`
	Mixins        []TypeWrapper `json:"mixins,omitempty"`
	Properties    []Property    `json:"properties"`
	Documentation string        `json:"documentation,omitempty"`
}

type Property struct {
	Name          string      `json:"name"`
	Type          TypeWrapper `json:"type"`
	Optional      bool        `json:"optional,omitempty"`
	Documentation string      `json:"documentation,omitempty"`
}

type Enumeration struct {
	Name                 string             `json:"name"`
	Type                 TypeWrapper        `json:"type"`
	Values               []EnumerationEntry `json:"values"`
	SupportsCustomValues bool               `json:"supportsCustomValues,omitempty"`
	Documentation        string             `json:"documentation,omitempty"`
}

type EnumerationEntry struct {
	Name          string `json:"name"`
	Value         any    `json:"value"` // string or float64
	Documentation string `json:"documentation,omitempty"`
}

type TypeAlias struct {
	Name          string      `json:"name"`
	Type          TypeWrapper `json:"type"`
	Documentation string      `json:"documentation,omitempty"`
}

type TypeWrapper struct {
	Kind string

	// BaseType & ReferenceType
	Name string

	// ArrayType
	Element *TypeWrapper

	// MapType
	Key   *TypeWrapper
	Value *TypeWrapper

	// AndType, OrType, TupleType
	Items []TypeWrapper

	// StructureLiteralType
	Properties []Property

	// StringLiteralType
	StringValue string

	// IntegerLiteralType
	IntegerValue int

	// BooleanLiteralType
	BooleanValue bool
}

func (t *TypeWrapper) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	var kind string
	if err := json.Unmarshal(raw["kind"], &kind); err != nil {
		return err
	}
	t.Kind = kind

	switch kind {
	case "base", "reference":
		return json.Unmarshal(raw["name"], &t.Name)
	case "array":
		t.Element = &TypeWrapper{}
		return json.Unmarshal(raw["element"], t.Element)
	case "map":
		t.Key = &TypeWrapper{}
		t.Value = &TypeWrapper{}
		if err := json.Unmarshal(raw["key"], t.Key); err != nil {
			return err
		}
		return json.Unmarshal(raw["value"], t.Value)
	case "and", "or", "tuple":
		return json.Unmarshal(raw["items"], &t.Items)
	case "literal":
		var literal struct {
			Properties []Property `json:"properties"`
		}
		if err := json.Unmarshal(raw["value"], &literal); err != nil {
			return err
		}
		t.Properties = literal.Properties
		return nil
	case "stringLiteral":
		return json.Unmarshal(raw["value"], &t.StringValue)
	case "integerLiteral":
		return json.Unmarshal(raw["value"], &t.IntegerValue)
	case "booleanLiteral":
		return json.Unmarshal(raw["value"], &t.BooleanValue)
	default:
		return fmt.Errorf("unknown type kind: %s", kind)
	}
}
