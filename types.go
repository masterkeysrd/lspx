package lspx

import (
	"context"
	"io"

	"github.com/masterkeysrd/lspx/jsonrpc2"
)

// LSP-specific error codes defined in the Language Server Protocol (LSP) specification.
const (
	CodeServerNotInitialized jsonrpc2.ErrorCode = -32002
	CodeUnknownErrorCode     jsonrpc2.ErrorCode = -32001
	CodeRequestFailed        jsonrpc2.ErrorCode = -32803
	CodeServerCancelled      jsonrpc2.ErrorCode = -32802
	CodeContentModified      jsonrpc2.ErrorCode = -32801
	CodeRequestCancelled     jsonrpc2.ErrorCode = -32800
)

// Capability represents limited server capabilities.
type Capability string

const (
	CapabilityDiagnostics Capability = "diagnostics"
	CapabilityCompletions Capability = "completions"
	CapabilityHover       Capability = "hover"
)

// ServerConfig configures a language server managed by the multiplexer.
type ServerConfig struct {
	Name          string            `json:"name" toml:"name"`
	Command       []string          `json:"command" toml:"command"`
	FileTypes     []string          `json:"filetypes" toml:"filetypes"`
	Env           map[string]string `json:"env" toml:"env"`
	Capabilities  []Capability      `json:"capabilities" toml:"capabilities"`
	ShareSessions bool              `json:"share_sessions" toml:"share_sessions"`
}

// AggregateOptions defines result aggregation rules.
type AggregateOptions struct {
	Diagnostics bool `json:"diagnostics" toml:"diagnostics"`
	Completions bool `json:"completions" toml:"completions"`
	References  bool `json:"references" toml:"references"`
}

// ClientOptions specifies options for NewClient.
type ClientOptions struct {
	Servers   []ServerConfig   `json:"servers"`
	Aggregate AggregateOptions `json:"aggregate"`
	RootURI   DocumentURI      `json:"rootUri"`

	// TestHook allows unit tests to supply an in-process mock connection
	// instead of executing a subprocess.
	TestHook func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error)
}

// ---------------------------------------------------------------------------
// LSP Types
// ---------------------------------------------------------------------------

type DocumentURI = string
type URI = string

const MethodPublishDiagnostics = "textDocument/publishDiagnostics"

type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type Location struct {
	URI   DocumentURI `json:"uri"`
	Range Range       `json:"range"`
}

type TextDocumentItem struct {
	URI        DocumentURI `json:"uri"`
	LanguageID string      `json:"languageId"`
	Version    int         `json:"version"`
	Text       string      `json:"text"`
}

type TextDocumentIdentifier struct {
	URI DocumentURI `json:"uri"`
}

type VersionedTextDocumentIdentifier struct {
	TextDocumentIdentifier
	Version int `json:"version"`
}

type TextDocumentContentChangeEvent struct {
	Range       *Range `json:"range,omitempty"`
	RangeLength int    `json:"rangeLength,omitempty"`
	Text        string `json:"text"`
}

type DidOpenTextDocumentParams struct {
	TextDocument TextDocumentItem `json:"textDocument"`
}

type DidChangeTextDocumentParams struct {
	TextDocument   VersionedTextDocumentIdentifier  `json:"textDocument"`
	ContentChanges []TextDocumentContentChangeEvent `json:"contentChanges"`
}

type DidCloseTextDocumentParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

type HoverParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type Hover struct {
	Contents MarkupContent `json:"contents"`
	Range    *Range        `json:"range,omitempty"`
}

type CompletionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

type CompletionItem struct {
	Label         string `json:"label"`
	Kind          int    `json:"kind,omitempty"`
	Detail        string `json:"detail,omitempty"`
	Documentation string `json:"documentation,omitempty"`
}

type CompletionList struct {
	IsIncomplete bool             `json:"isIncomplete"`
	Items        []CompletionItem `json:"items"`
}

type ReferenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

type ReferenceParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
	Context      ReferenceContext       `json:"context"`
}

type DocumentFormattingParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

type DiagnosticSeverity int

const (
	DiagnosticSeverityError       DiagnosticSeverity = 1
	DiagnosticSeverityWarning     DiagnosticSeverity = 2
	DiagnosticSeverityInformation DiagnosticSeverity = 3
	DiagnosticSeverityHint        DiagnosticSeverity = 4
)

type DiagnosticTag int

const (
	DiagnosticTagUnnecessary DiagnosticTag = 1
	DiagnosticTagDeprecated  DiagnosticTag = 2
)

type CodeDescription struct {
	Href URI `json:"href"`
}

type DiagnosticRelatedInformation struct {
	Location Location `json:"location"`
	Message  string   `json:"message"`
}

type Diagnostic struct {
	Range              Range                          `json:"range"`
	Severity           DiagnosticSeverity             `json:"severity,omitempty"`
	Code               any                            `json:"code,omitempty"`
	CodeDescription    *CodeDescription               `json:"codeDescription,omitempty"`
	Source             string                         `json:"source,omitempty"`
	Message            any                            `json:"message"`
	Tags               []DiagnosticTag                `json:"tags,omitempty"`
	RelatedInformation []DiagnosticRelatedInformation `json:"relatedInformation,omitempty"`
	Data               any                            `json:"data,omitempty"`
}

type PublishDiagnosticsParams struct {
	URI         DocumentURI  `json:"uri"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}
