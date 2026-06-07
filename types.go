package lspx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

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
	CapabilityDiagnostics       Capability = "diagnostics"
	CapabilityCompletions       Capability = "completions"
	CapabilityHover             Capability = "hover"
	CapabilityDeclaration       Capability = "declaration"
	CapabilityDefinition        Capability = "definition"
	CapabilityTypeDefinition    Capability = "typeDefinition"
	CapabilityImplementation    Capability = "implementation"
	CapabilityReferences        Capability = "references"
	CapabilityCallHierarchy     Capability = "callHierarchy"
	CapabilityTypeHierarchy     Capability = "typeHierarchy"
	CapabilityDocumentHighlight Capability = "documentHighlight"
	CapabilityDocumentLink      Capability = "documentLink"
	CapabilityCodeLens          Capability = "codeLens"
	CapabilityFoldingRange      Capability = "foldingRange"
	CapabilitySelectionRange    Capability = "selectionRange"
	CapabilityDocumentSymbol    Capability = "documentSymbol"
)

// TraceValue represents the level of verbosity with which the server systematically reports its execution trace.
type TraceValue = string

const (
	TraceOff      TraceValue = "off"
	TraceMessages TraceValue = "messages"
	TraceVerbose  TraceValue = "verbose"
)

// LSP Method names
const (
	MethodInitialize                    = "initialize"
	MethodInitialized                   = "initialized"
	MethodShutdown                      = "shutdown"
	MethodExit                          = "exit"
	MethodTextDocumentDidOpen           = "textDocument/didOpen"
	MethodTextDocumentDidChange         = "textDocument/didChange"
	MethodTextDocumentDidClose          = "textDocument/didClose"
	MethodTextDocumentWillSave          = "textDocument/willSave"
	MethodTextDocumentWillSaveWaitUntil = "textDocument/willSaveWaitUntil"
	MethodTextDocumentDidSave           = "textDocument/didSave"
	MethodWorkspaceDidRenameFiles       = "workspace/didRenameFiles"
	MethodWorkspaceWillRenameFiles      = "workspace/willRenameFiles"
	MethodNotebookDocumentDidOpen       = "notebookDocument/didOpen"
	MethodNotebookDocumentDidChange     = "notebookDocument/didChange"
	MethodNotebookDocumentDidSave       = "notebookDocument/didSave"
	MethodNotebookDocumentDidClose      = "notebookDocument/didClose"
	MethodSetTrace                      = "$/setTrace"

	MethodTextDocumentHover                = "textDocument/hover"
	MethodTextDocumentCompletion           = "textDocument/completion"
	MethodTextDocumentDefinition           = "textDocument/definition"
	MethodTextDocumentDeclaration          = "textDocument/declaration"
	MethodTextDocumentTypeDefinition       = "textDocument/typeDefinition"
	MethodTextDocumentImplementation       = "textDocument/implementation"
	MethodTextDocumentReferences           = "textDocument/references"
	MethodTextDocumentPrepareCallHierarchy = "textDocument/prepareCallHierarchy"
	MethodCallHierarchyIncomingCalls       = "callHierarchy/incomingCalls"
	MethodCallHierarchyOutgoingCalls       = "callHierarchy/outgoingCalls"
	MethodTextDocumentPrepareTypeHierarchy = "textDocument/prepareTypeHierarchy"
	MethodTypeHierarchySupertypes          = "typeHierarchy/supertypes"
	MethodTypeHierarchySubtypes            = "typeHierarchy/subtypes"
	MethodTextDocumentDocumentHighlight    = "textDocument/documentHighlight"
	MethodTextDocumentDocumentLink         = "textDocument/documentLink"
	MethodDocumentLinkResolve              = "documentLink/resolve"
	MethodTextDocumentFormatting           = "textDocument/formatting"
	MethodTextDocumentCodeLens             = "textDocument/codeLens"
	MethodCodeLensResolve                  = "codeLens/resolve"
	MethodWorkspaceCodeLensRefresh         = "workspace/codeLens/refresh"
	MethodTextDocumentFoldingRange         = "textDocument/foldingRange"
	MethodWorkspaceFoldingRangeRefresh     = "workspace/foldingRange/refresh"
	MethodTextDocumentSelectionRange       = "textDocument/selectionRange"
	MethodTextDocumentDocumentSymbol       = "textDocument/documentSymbol"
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

// DocumentURI represents the URI of a text document.
type DocumentURI = string

// URI represents a regular URI.
type URI = string

// RegularExpressionEngineKind defines the regular expression engines supported by the client.
type RegularExpressionEngineKind = string

const (
	// RegularExpressionEngineKindES2020 represents the ECMAScript 2020 regular expression engine.
	RegularExpressionEngineKindES2020 RegularExpressionEngineKind = "ES2020"
)

// RegularExpressionsClientCapabilities defines the client capabilities specific to regular expressions.
type RegularExpressionsClientCapabilities struct {
	// Engine is the name of the regular expression engine.
	Engine RegularExpressionEngineKind `json:"engine"`

	// Version is the optional version of the engine.
	Version string `json:"version,omitempty"`
}

// PositionEncodingKind indicates how positions are encoded, specifically what column offsets mean.
type PositionEncodingKind = string

const (
	// PositionEncodingKindUTF8 means character offsets count UTF-8 code units (i.e. bytes).
	PositionEncodingKindUTF8 PositionEncodingKind = "utf-8"

	// PositionEncodingKindUTF16 means character offsets count UTF-16 code units (the default).
	PositionEncodingKindUTF16 PositionEncodingKind = "utf-16"

	// PositionEncodingKindUTF32 means character offsets count UTF-32 code units (Unicode code points).
	PositionEncodingKindUTF32 PositionEncodingKind = "utf-32"
)

const MethodPublishDiagnostics = "textDocument/publishDiagnostics"

// ProgressToken represents a progress token (integer or string).
type ProgressToken struct {
	// Integer is set if the token is an integer.
	Integer *int

	// String is set if the token is a string.
	String *string
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete progress token type.
func (t *ProgressToken) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		t.String = &s
		return nil
	}

	var i int
	if err := json.Unmarshal(data, &i); err != nil {
		return err
	}
	t.Integer = &i
	return nil
}

// MarshalJSON marshals the underlying concrete progress token value.
func (t ProgressToken) MarshalJSON() ([]byte, error) {
	if t.Integer != nil {
		return json.Marshal(t.Integer)
	}
	if t.String != nil {
		return json.Marshal(t.String)
	}
	return json.Marshal(nil)
}

// Value returns the interface{} value (either int or string) of the progress token, or nil if not set.
func (t ProgressToken) Value() any {
	if t.Integer != nil {
		return *t.Integer
	}
	if t.String != nil {
		return *t.String
	}
	return nil
}

// WorkDoneProgressOptions represents work done progress options.
type WorkDoneProgressOptions struct {
	WorkDoneProgress bool `json:"workDoneProgress,omitempty"`
}

// WorkDoneProgressParams represents work done progress params.
type WorkDoneProgressParams struct {
	// WorkDoneToken is an optional token that a server can use to report work done progress.
	WorkDoneToken *ProgressToken `json:"workDoneToken,omitempty"`
}

// PartialResultParams represents partial result progress params.
type PartialResultParams struct {
	// PartialResultToken is an optional token that a server can use to report partial results (e.g. streaming) to the client.
	PartialResultToken *ProgressToken `json:"partialResultToken,omitempty"`
}

// WorkDoneProgressBegin represents the start of progress reporting.
type WorkDoneProgressBegin struct {
	Kind string `json:"kind"`

	// Title is the mandatory title of the progress operation.
	Title string `json:"title"`

	// Cancellable controls if a cancel button should be shown.
	Cancellable bool `json:"cancellable,omitempty"`

	// Message is the optional, more detailed progress message.
	Message string `json:"message,omitempty"`

	// Percentage is the optional progress percentage to display. Range is [0, 100].
	Percentage int `json:"percentage,omitempty"`
}

// WorkDoneProgressReport represents ongoing progress reporting.
type WorkDoneProgressReport struct {
	Kind string `json:"kind"`

	// Cancellable controls enablement state of a cancel button.
	Cancellable bool `json:"cancellable,omitempty"`

	// Message is the optional, more detailed progress message.
	Message string `json:"message,omitempty"`

	// Percentage is the optional progress percentage to display. Range is [0, 100].
	Percentage int `json:"percentage,omitempty"`
}

// WorkDoneProgressEnd represents the end of progress reporting.
type WorkDoneProgressEnd struct {
	Kind string `json:"kind"`

	// Message is the optional final message.
	Message string `json:"message,omitempty"`
}

// ProgressValueUnion represents a union of WorkDoneProgressBegin, WorkDoneProgressReport, or WorkDoneProgressEnd.
type ProgressValueUnion struct {
	Begin  *WorkDoneProgressBegin
	Report *WorkDoneProgressReport
	End    *WorkDoneProgressEnd
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete progress value type.
func (p *ProgressValueUnion) UnmarshalJSON(data []byte) error {
	var probe struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}

	switch probe.Kind {
	case "begin":
		var begin WorkDoneProgressBegin
		if err := json.Unmarshal(data, &begin); err != nil {
			return err
		}
		p.Begin = &begin
		return nil
	case "report":
		var report WorkDoneProgressReport
		if err := json.Unmarshal(data, &report); err != nil {
			return err
		}
		p.Report = &report
		return nil
	case "end":
		var end WorkDoneProgressEnd
		if err := json.Unmarshal(data, &end); err != nil {
			return err
		}
		p.End = &end
		return nil
	default:
		return errors.New("unknown progress value kind")
	}
}

// MarshalJSON marshals the underlying concrete progress value.
func (p ProgressValueUnion) MarshalJSON() ([]byte, error) {
	if p.Begin != nil {
		return json.Marshal(p.Begin)
	}
	if p.Report != nil {
		return json.Marshal(p.Report)
	}
	if p.End != nil {
		return json.Marshal(p.End)
	}
	return json.Marshal(nil)
}

// ProgressParams represents the parameters for a $/progress notification.
type ProgressParams struct {
	// Token is the progress token provided by the client or server.
	Token ProgressToken `json:"token"`

	// Value is the progress data payload.
	Value ProgressValueUnion `json:"value"`
}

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

// LocationURIOnly represents a location with only URI and does not include range.
type LocationURIOnly struct {
	URI DocumentURI `json:"uri"`
}

// LocationLink represents a link between a source and a target location.
type LocationLink struct {
	// OriginSelectionRange is the span of the origin of this link.
	OriginSelectionRange *Range `json:"originSelectionRange,omitempty"`

	// TargetURI is the target resource identifier of this link.
	TargetURI DocumentURI `json:"targetUri"`

	// TargetRange is the full target range of this link.
	TargetRange Range `json:"targetRange"`

	// TargetSelectionRange is the range that should be selected and revealed when this link is followed.
	TargetSelectionRange Range `json:"targetSelectionRange"`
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

// OptionalVersionedTextDocumentIdentifier denotes a specific version of a text document, allowing nullable versions.
type OptionalVersionedTextDocumentIdentifier struct {
	TextDocumentIdentifier

	// Version is the version number of this document, or nil/null if the version is not known.
	Version *int `json:"version"`
}

// TextDocumentPositionParams is a parameter literal used in requests to pass a text document and a position inside that document.
type TextDocumentPositionParams struct {
	// The text document.
	TextDocument TextDocumentIdentifier `json:"textDocument"`

	// The position inside the text document.
	Position Position `json:"position"`
}

// Pattern represents a glob pattern to match paths.
type Pattern = string

// WorkspaceFolder represents a workspace folder root.
type WorkspaceFolder struct {
	// URI is the workspace folder's URI.
	URI DocumentURI `json:"uri"`

	// Name is the friendly name of the workspace folder.
	Name string `json:"name"`
}

// BaseURIUnion represents a union of WorkspaceFolder or a URI string.
type BaseURIUnion struct {
	// URI is set if the base URI is a simple URI string.
	URI *URI

	// WorkspaceFolder is set if the base URI is a WorkspaceFolder object.
	WorkspaceFolder *WorkspaceFolder
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete base URI type.
func (b *BaseURIUnion) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var s URI
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		b.URI = &s
		return nil
	}

	var folder WorkspaceFolder
	if err := json.Unmarshal(data, &folder); err != nil {
		return err
	}
	b.WorkspaceFolder = &folder
	return nil
}

// MarshalJSON marshals the underlying concrete base URI value.
func (b BaseURIUnion) MarshalJSON() ([]byte, error) {
	if b.URI != nil {
		return json.Marshal(b.URI)
	}
	if b.WorkspaceFolder != nil {
		return json.Marshal(b.WorkspaceFolder)
	}
	return json.Marshal(nil)
}

// RelativePattern is a helper to construct glob patterns that are matched relatively to a base URI.
type RelativePattern struct {
	// BaseURI is a workspace folder or a base URI to which this pattern will be matched relatively.
	BaseURI BaseURIUnion `json:"baseUri"`

	// Pattern is the actual pattern.
	Pattern Pattern `json:"pattern"`
}

// GlobPattern represents a glob pattern. It is either a string Pattern or a RelativePattern.
type GlobPattern struct {
	// Pattern is set if the glob pattern is a simple pattern string.
	Pattern *Pattern

	// RelativePattern is set if the glob pattern is matched relatively to a base URI.
	RelativePattern *RelativePattern
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete glob pattern type.
func (g *GlobPattern) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var s Pattern
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		g.Pattern = &s
		return nil
	}

	var rel RelativePattern
	if err := json.Unmarshal(data, &rel); err != nil {
		return err
	}
	g.RelativePattern = &rel
	return nil
}

// MarshalJSON marshals the underlying concrete glob pattern value.
func (g GlobPattern) MarshalJSON() ([]byte, error) {
	if g.Pattern != nil {
		return json.Marshal(g.Pattern)
	}
	if g.RelativePattern != nil {
		return json.Marshal(g.RelativePattern)
	}
	return json.Marshal(nil)
}

// TextDocumentFilterLanguage is a document filter where language is a required field.
type TextDocumentFilterLanguage struct {
	Language string       `json:"language"`
	Scheme   string       `json:"scheme,omitempty"`
	Pattern  *GlobPattern `json:"pattern,omitempty"`
}

// TextDocumentFilterScheme is a document filter where scheme is a required field.
type TextDocumentFilterScheme struct {
	Language string       `json:"language,omitempty"`
	Scheme   string       `json:"scheme"`
	Pattern  *GlobPattern `json:"pattern,omitempty"`
}

// TextDocumentFilterPattern is a document filter where pattern is a required field.
type TextDocumentFilterPattern struct {
	Language string      `json:"language,omitempty"`
	Scheme   string      `json:"scheme,omitempty"`
	Pattern  GlobPattern `json:"pattern"`
}

// TextDocumentFilter represents a union of TextDocumentFilterLanguage, TextDocumentFilterScheme, or TextDocumentFilterPattern.
type TextDocumentFilter struct {
	Language *TextDocumentFilterLanguage
	Scheme   *TextDocumentFilterScheme
	Pattern  *TextDocumentFilterPattern
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete TextDocumentFilter sub-type.
func (t *TextDocumentFilter) UnmarshalJSON(data []byte) error {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}

	if _, hasLanguage := probe["language"]; hasLanguage {
		var filter TextDocumentFilterLanguage
		if err := json.Unmarshal(data, &filter); err != nil {
			return err
		}
		t.Language = &filter
		return nil
	}

	if _, hasScheme := probe["scheme"]; hasScheme {
		var filter TextDocumentFilterScheme
		if err := json.Unmarshal(data, &filter); err != nil {
			return err
		}
		t.Scheme = &filter
		return nil
	}

	var filter TextDocumentFilterPattern
	if err := json.Unmarshal(data, &filter); err != nil {
		return err
	}
	t.Pattern = &filter
	return nil
}

// MarshalJSON marshals the underlying concrete TextDocumentFilter sub-type.
func (t TextDocumentFilter) MarshalJSON() ([]byte, error) {
	if t.Language != nil {
		return json.Marshal(t.Language)
	}
	if t.Scheme != nil {
		return json.Marshal(t.Scheme)
	}
	if t.Pattern != nil {
		return json.Marshal(t.Pattern)
	}
	return json.Marshal(nil)
}

// GetLanguage returns the language associated with this filter, or empty string if not set.
func (t TextDocumentFilter) GetLanguage() string {
	if t.Language != nil {
		return t.Language.Language
	}
	if t.Scheme != nil {
		return t.Scheme.Language
	}
	if t.Pattern != nil {
		return t.Pattern.Language
	}
	return ""
}

// GetScheme returns the scheme associated with this filter, or empty string if not set.
func (t TextDocumentFilter) GetScheme() string {
	if t.Language != nil {
		return t.Language.Scheme
	}
	if t.Scheme != nil {
		return t.Scheme.Scheme
	}
	if t.Pattern != nil {
		return t.Pattern.Scheme
	}
	return ""
}

// GetPattern returns the pattern associated with this filter, or nil if not set.
func (t TextDocumentFilter) GetPattern() *GlobPattern {
	if t.Language != nil {
		return t.Language.Pattern
	}
	if t.Scheme != nil {
		return t.Scheme.Pattern
	}
	if t.Pattern != nil {
		return &t.Pattern.Pattern
	}
	return nil
}

// NotebookDocumentFilter represents a filter for a notebook document.
type NotebookDocumentFilter struct {
	// NotebookType is the type of the notebook.
	NotebookType *string `json:"notebookType,omitempty"`

	// Scheme is the URI scheme.
	Scheme *string `json:"scheme,omitempty"`

	// Pattern is the glob pattern.
	Pattern *string `json:"pattern,omitempty"`
}

// NotebookUnion represents a union of a notebook type string or a NotebookDocumentFilter object.
type NotebookUnion struct {
	// NotebookType is set if the notebook is specified as a simple string pattern.
	NotebookType *string

	// NotebookFilter is set if the notebook is specified as a NotebookDocumentFilter object.
	NotebookFilter *NotebookDocumentFilter
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete notebook type.
func (n *NotebookUnion) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		n.NotebookType = &s
		return nil
	}

	var filter NotebookDocumentFilter
	if err := json.Unmarshal(data, &filter); err != nil {
		return err
	}
	n.NotebookFilter = &filter
	return nil
}

// MarshalJSON marshals the underlying concrete notebook value.
func (n NotebookUnion) MarshalJSON() ([]byte, error) {
	if n.NotebookType != nil {
		return json.Marshal(n.NotebookType)
	}
	if n.NotebookFilter != nil {
		return json.Marshal(n.NotebookFilter)
	}
	return json.Marshal(nil)
}

// NotebookCellTextDocumentFilter targets the text content of notebook cells.
type NotebookCellTextDocumentFilter struct {
	// Notebook matches against the notebook containing the notebook cell.
	Notebook NotebookUnion `json:"notebook"`

	// Language matches against the language id of the notebook cell document.
	Language string `json:"language,omitempty"`
}

// DocumentFilter represents a union of TextDocumentFilter or NotebookCellTextDocumentFilter.
type DocumentFilter struct {
	// TextDocumentFilter matches standard text documents.
	TextDocumentFilter *TextDocumentFilter

	// NotebookCellTextDocumentFilter matches notebook cell documents.
	NotebookCellTextDocumentFilter *NotebookCellTextDocumentFilter
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete document filter type.
func (d *DocumentFilter) UnmarshalJSON(data []byte) error {
	// Probe for the "notebook" field to distinguish from TextDocumentFilter
	var probe struct {
		Notebook json.RawMessage `json:"notebook"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}

	if len(probe.Notebook) > 0 {
		var cellFilter NotebookCellTextDocumentFilter
		if err := json.Unmarshal(data, &cellFilter); err != nil {
			return err
		}
		d.NotebookCellTextDocumentFilter = &cellFilter
		return nil
	}

	var textFilter TextDocumentFilter
	if err := json.Unmarshal(data, &textFilter); err != nil {
		return err
	}
	d.TextDocumentFilter = &textFilter
	return nil
}

// MarshalJSON marshals the underlying concrete document filter value.
func (d DocumentFilter) MarshalJSON() ([]byte, error) {
	if d.NotebookCellTextDocumentFilter != nil {
		return json.Marshal(d.NotebookCellTextDocumentFilter)
	}
	if d.TextDocumentFilter != nil {
		return json.Marshal(d.TextDocumentFilter)
	}
	return json.Marshal(nil)
}

// DocumentSelector is the combination of one or more document filters.
type DocumentSelector = []DocumentFilter

// StringValue represents a template string used as a snippet for text insertion and cursor control.
type StringValue struct {
	// Kind is the kind of string value. Currently must be 'snippet'.
	Kind string `json:"kind"`

	// Value is the snippet template string.
	Value string `json:"value"`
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

type TextDocumentSaveReason int

const (
	SaveReasonManual     TextDocumentSaveReason = 1
	SaveReasonAfterDelay TextDocumentSaveReason = 2
	SaveReasonFocusOut   TextDocumentSaveReason = 3
)

type WillSaveTextDocumentParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Reason       TextDocumentSaveReason `json:"reason"`
}

type SaveOptions struct {
	IncludeText bool `json:"includeText,omitempty"`
}

type DidSaveTextDocumentParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Text         *string                `json:"text,omitempty"`
}

type FileRename struct {
	OldURI string `json:"oldUri"`
	NewURI string `json:"newUri"`
}

type RenameFilesParams struct {
	Files []FileRename `json:"files"`
}

type HoverParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
}

// MarkupKind defines the format of a MarkupContent.
type MarkupKind = string

const (
	// MarkupKindPlainText indicates plain text.
	MarkupKindPlainText MarkupKind = "plaintext"

	// MarkupKindMarkdown indicates GitHub Flavored Markdown.
	MarkupKindMarkdown MarkupKind = "markdown"
)

// MarkdownClientCapabilities represents client capabilities specific to the markdown parser used.
type MarkdownClientCapabilities struct {
	// Parser is the name of the parser.
	Parser string `json:"parser"`

	// Version is the version of the parser.
	Version string `json:"version,omitempty"`

	// AllowedTags is a list of HTML tags that the client allows / supports in Markdown.
	AllowedTags []string `json:"allowedTags,omitempty"`
}

// MarkedString can be used to render human readable text. It is either a
// markdown string or a code-block that provides a language and a code snippet.
type MarkedString struct {
	Language string `json:"language"`
	Value    string `json:"value"`
}

// UnmarshalJSON unmarshals a MarkedString from JSON.
func (m *MarkedString) UnmarshalJSON(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		m.Value = s
		return nil
	}
	type alias MarkedString
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*m = MarkedString(a)
	return nil
}

// MarshalJSON marshals a MarkedString to JSON.
func (m MarkedString) MarshalJSON() ([]byte, error) {
	if m.Language == "" {
		return json.Marshal(m.Value)
	}
	type alias MarkedString
	return json.Marshal(alias(m))
}

type MarkupContent struct {
	Kind  MarkupKind `json:"kind"`
	Value string     `json:"value"`

	// MarkedStrings contains the raw marked strings if the contents
	// were deserialized from MarkedString or MarkedString[] format.
	MarkedStrings []MarkedString `json:"-"`
}

// UnmarshalJSON unmarshals MarkupContent from JSON, supporting standard MarkupContent
// as well as the deprecated MarkedString and MarkedString[] formats.
func (m *MarkupContent) UnmarshalJSON(data []byte) error {
	if len(data) == 0 {
		return nil
	}

	// 1. Try to unmarshal as standard MarkupContent (object with "kind" and "value")
	type alias MarkupContent
	var a alias
	if err := json.Unmarshal(data, &a); err == nil && a.Kind != "" {
		*m = MarkupContent(a)
		return nil
	}

	// 2. Try to unmarshal as a single MarkedString (either a string or {language, value})
	var single MarkedString
	if err := json.Unmarshal(data, &single); err == nil {
		m.MarkedStrings = []MarkedString{single}
		if single.Language != "" {
			m.Value = "```" + single.Language + "\n" + single.Value + "\n```"
			m.Kind = MarkupKindMarkdown
		} else {
			m.Value = single.Value
			m.Kind = MarkupKindPlainText
		}
		return nil
	}

	// 3. Try to unmarshal as MarkedString[]
	var list []MarkedString
	if err := json.Unmarshal(data, &list); err == nil {
		m.MarkedStrings = list
		var parts []string
		for _, ms := range list {
			if ms.Language != "" {
				parts = append(parts, "```"+ms.Language+"\n"+ms.Value+"\n```")
			} else {
				parts = append(parts, ms.Value)
			}
		}
		m.Value = strings.Join(parts, "\n\n")
		m.Kind = MarkupKindMarkdown
		return nil
	}

	return fmt.Errorf("failed to unmarshal markup content: %s", string(data))
}

// MarshalJSON marshals MarkupContent to JSON.
func (m MarkupContent) MarshalJSON() ([]byte, error) {
	if len(m.MarkedStrings) > 0 {
		if len(m.MarkedStrings) == 1 {
			return json.Marshal(m.MarkedStrings[0])
		}
		return json.Marshal(m.MarkedStrings)
	}
	type alias MarkupContent
	return json.Marshal(alias(m))
}

// HoverClientCapabilities represents client capabilities for Hover.
type HoverClientCapabilities struct {
	// DynamicRegistration whether hover supports dynamic registration.
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	// ContentFormat client supports the following content formats if the content
	// property refers to a `literal of type MarkupContent`.
	// The order describes the preferred format of the client.
	ContentFormat []MarkupKind `json:"contentFormat,omitempty"`
}

// HoverOptions represents options to configure a hover provider.
type HoverOptions struct {
	WorkDoneProgressOptions
}

// HoverRegistrationOptions represents registration options for a hover provider.
type HoverRegistrationOptions struct {
	TextDocumentRegistrationOptions
	HoverOptions
}

type Hover struct {
	Contents MarkupContent `json:"contents"`
	Range    *Range        `json:"range,omitempty"`
}

type CompletionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

// Command represents a reference to a command.
type Command struct {
	// Title of the command, like `save`.
	Title string `json:"title"`

	// Tooltip is an optional tooltip (since 3.18.0).
	Tooltip string `json:"tooltip,omitempty"`

	// Command is the identifier of the actual command handler.
	Command string `json:"command"`

	// Arguments are the arguments that the command handler should be invoked with.
	Arguments []any `json:"arguments,omitempty"`
}

type CompletionItem struct {
	Label         string   `json:"label"`
	Kind          int      `json:"kind,omitempty"`
	Detail        string   `json:"detail,omitempty"`
	Documentation string   `json:"documentation,omitempty"`
	Command       *Command `json:"command,omitempty"`
}

type CompletionList struct {
	IsIncomplete bool             `json:"isIncomplete"`
	Items        []CompletionItem `json:"items"`
}

type ReferenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

type ReferenceParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
	PartialResultParams
	Context ReferenceContext `json:"context"`
}

type DocumentFormattingParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// ChangeAnnotation represents additional information that describes document changes.
type ChangeAnnotation struct {
	// Label is a human-readable string describing the actual change.
	Label string `json:"label"`

	// NeedsConfirmation is a flag which indicates that user confirmation is needed before applying the change.
	NeedsConfirmation bool `json:"needsConfirmation,omitempty"`

	// Description is a human-readable string which is rendered less prominently in the UI.
	Description string `json:"description,omitempty"`
}

// ChangeAnnotationIdentifier refers to a change annotation managed by a workspace edit.
type ChangeAnnotationIdentifier = string

// AnnotatedTextEdit represents a special text edit with an additional change annotation.
type AnnotatedTextEdit struct {
	TextEdit

	// AnnotationID is the actual annotation identifier.
	AnnotationID ChangeAnnotationIdentifier `json:"annotationId"`
}

// SnippetTextEdit represents an interactive text edit that inserts a snippet instead of plain text.
type SnippetTextEdit struct {
	// Range is the range of the text document to be manipulated.
	Range Range `json:"range"`

	// Snippet is the snippet to be inserted.
	Snippet StringValue `json:"snippet"`

	// AnnotationID is the actual identifier of the snippet edit.
	AnnotationID ChangeAnnotationIdentifier `json:"annotationId,omitempty"`
}

// TextEditUnion represents a union of TextEdit, AnnotatedTextEdit, or SnippetTextEdit.
type TextEditUnion struct {
	// TextEdit is set if it is a simple plain text edit.
	TextEdit *TextEdit

	// AnnotatedTextEdit is set if it is a text edit with an additional change annotation.
	AnnotatedTextEdit *AnnotatedTextEdit

	// SnippetTextEdit is set if it is a text edit inserting a snippet instead of plain text.
	SnippetTextEdit *SnippetTextEdit
}

// UnmarshalJSON unmarshals a JSON object into the correct concrete edit struct.
func (u *TextEditUnion) UnmarshalJSON(data []byte) error {
	var probe struct {
		AnnotationID string          `json:"annotationId"`
		Snippet      json.RawMessage `json:"snippet"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}

	if len(probe.Snippet) > 0 {
		var edit SnippetTextEdit
		if err := json.Unmarshal(data, &edit); err != nil {
			return err
		}
		u.SnippetTextEdit = &edit
		return nil
	}

	if probe.AnnotationID != "" {
		var edit AnnotatedTextEdit
		if err := json.Unmarshal(data, &edit); err != nil {
			return err
		}
		u.AnnotatedTextEdit = &edit
		return nil
	}

	var edit TextEdit
	if err := json.Unmarshal(data, &edit); err != nil {
		return err
	}
	u.TextEdit = &edit
	return nil
}

// MarshalJSON marshals the underlying concrete edit struct.
func (u TextEditUnion) MarshalJSON() ([]byte, error) {
	if u.SnippetTextEdit != nil {
		return json.Marshal(u.SnippetTextEdit)
	}
	if u.AnnotatedTextEdit != nil {
		return json.Marshal(u.AnnotatedTextEdit)
	}
	if u.TextEdit != nil {
		return json.Marshal(u.TextEdit)
	}
	return json.Marshal(nil)
}

// TextDocumentEdit describes textual changes on a single text document.
type TextDocumentEdit struct {
	// TextDocument is the text document to change.
	TextDocument OptionalVersionedTextDocumentIdentifier `json:"textDocument"`

	// Edits is the array of edits to be applied.
	Edits []TextEditUnion `json:"edits"`
}

// CreateFileOptions represents options to create a file.
type CreateFileOptions struct {
	// Overwrite existing file. Overwrite wins over `ignoreIfExists`.
	Overwrite bool `json:"overwrite,omitempty"`

	// Ignore if exists.
	IgnoreIfExists bool `json:"ignoreIfExists,omitempty"`
}

// CreateFile represents a create file operation.
type CreateFile struct {
	// Kind is the kind of resource operation, which must be 'create'.
	Kind string `json:"kind"`

	// URI is the resource to create.
	URI DocumentURI `json:"uri"`

	// Options is the additional options.
	Options *CreateFileOptions `json:"options,omitempty"`

	// AnnotationID is the optional annotation identifier describing the operation.
	AnnotationID ChangeAnnotationIdentifier `json:"annotationId,omitempty"`
}

// RenameFileOptions represents rename file options.
type RenameFileOptions struct {
	// Overwrite target if existing. Overwrite wins over `ignoreIfExists`.
	Overwrite bool `json:"overwrite,omitempty"`

	// Ignores if target exists.
	IgnoreIfExists bool `json:"ignoreIfExists,omitempty"`
}

// RenameFile represents a rename file operation.
type RenameFile struct {
	// Kind is the kind of resource operation, which must be 'rename'.
	Kind string `json:"kind"`

	// OldURI is the old (existing) location.
	OldURI DocumentURI `json:"oldUri"`

	// NewURI is the new location.
	NewURI DocumentURI `json:"newUri"`

	// Options is the rename options.
	Options *RenameFileOptions `json:"options,omitempty"`

	// AnnotationID is the optional annotation identifier describing the operation.
	AnnotationID ChangeAnnotationIdentifier `json:"annotationId,omitempty"`
}

// DeleteFileOptions represents delete file options.
type DeleteFileOptions struct {
	// Recursive deletes the content recursively if a folder is denoted.
	Recursive bool `json:"recursive,omitempty"`

	// IgnoreIfNotExists ignores the operation if the file doesn't exist.
	IgnoreIfNotExists bool `json:"ignoreIfNotExists,omitempty"`
}

// DeleteFile represents a delete file operation.
type DeleteFile struct {
	// Kind is the kind of resource operation, which must be 'delete'.
	Kind string `json:"kind"`

	// URI is the file to delete.
	URI DocumentURI `json:"uri"`

	// Options is the delete options.
	Options *DeleteFileOptions `json:"options,omitempty"`

	// AnnotationID is the optional annotation identifier describing the operation.
	AnnotationID ChangeAnnotationIdentifier `json:"annotationId,omitempty"`
}

// DocumentChangeUnion represents a union of TextDocumentEdit, CreateFile, RenameFile, or DeleteFile.
type DocumentChangeUnion struct {
	TextDocumentEdit *TextDocumentEdit
	CreateFile       *CreateFile
	RenameFile       *RenameFile
	DeleteFile       *DeleteFile
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete document change type.
func (d *DocumentChangeUnion) UnmarshalJSON(data []byte) error {
	var probe struct {
		Kind         string          `json:"kind"`
		TextDocument json.RawMessage `json:"textDocument"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}

	if probe.Kind == "create" {
		var op CreateFile
		if err := json.Unmarshal(data, &op); err != nil {
			return err
		}
		d.CreateFile = &op
		return nil
	}
	if probe.Kind == "rename" {
		var op RenameFile
		if err := json.Unmarshal(data, &op); err != nil {
			return err
		}
		d.RenameFile = &op
		return nil
	}
	if probe.Kind == "delete" {
		var op DeleteFile
		if err := json.Unmarshal(data, &op); err != nil {
			return err
		}
		d.DeleteFile = &op
		return nil
	}
	if len(probe.TextDocument) > 0 {
		var edit TextDocumentEdit
		if err := json.Unmarshal(data, &edit); err != nil {
			return err
		}
		d.TextDocumentEdit = &edit
		return nil
	}

	return errors.New("unknown document change type")
}

// MarshalJSON marshals the underlying concrete document change value.
func (d DocumentChangeUnion) MarshalJSON() ([]byte, error) {
	if d.CreateFile != nil {
		return json.Marshal(d.CreateFile)
	}
	if d.RenameFile != nil {
		return json.Marshal(d.RenameFile)
	}
	if d.DeleteFile != nil {
		return json.Marshal(d.DeleteFile)
	}
	if d.TextDocumentEdit != nil {
		return json.Marshal(d.TextDocumentEdit)
	}
	return json.Marshal(nil)
}

// WorkspaceEdit represents a workspace edit.
type WorkspaceEdit struct {
	// Changes holds changes to a set of existing documents.
	Changes map[DocumentURI][]TextEdit `json:"changes,omitempty"`

	// DocumentChanges holds resource operations or textual changes on a single text document.
	DocumentChanges []DocumentChangeUnion `json:"documentChanges,omitempty"`

	// ChangeAnnotations is a map of change annotations that can be referenced in AnnotatedTextEdits or resource operations.
	ChangeAnnotations map[ChangeAnnotationIdentifier]ChangeAnnotation `json:"changeAnnotations,omitempty"`
}

// ResourceOperationKind defines the kind of resource operations supported by the client.
type ResourceOperationKind = string

const (
	ResourceOperationCreate ResourceOperationKind = "create"
	ResourceOperationRename ResourceOperationKind = "rename"
	ResourceOperationDelete ResourceOperationKind = "delete"
)

// FailureHandlingKind defines the failure handling strategy of a client if applying the workspace edit fails.
type FailureHandlingKind = string

const (
	FailureHandlingAbort                 FailureHandlingKind = "abort"
	FailureHandlingTransactional         FailureHandlingKind = "transactional"
	FailureHandlingTextOnlyTransactional FailureHandlingKind = "textOnlyTransactional"
	FailureHandlingUndo                  FailureHandlingKind = "undo"
)

// ChangeAnnotationsSupportOptions represents the client capability workspace.changeAnnotationSupport.
type ChangeAnnotationsSupportOptions struct {
	// GroupsOnLabel is set to true if the client groups edits with equal labels into tree nodes.
	GroupsOnLabel bool `json:"groupsOnLabel,omitempty"`
}

// WorkspaceEditClientCapabilities represents capabilities of a workspace edit.
type WorkspaceEditClientCapabilities struct {
	// DocumentChanges indicates if the client supports versioned document changes in WorkspaceEdits.
	DocumentChanges bool `json:"documentChanges,omitempty"`

	// ResourceOperations indicates the resource operations the client supports.
	ResourceOperations []ResourceOperationKind `json:"resourceOperations,omitempty"`

	// FailureHandling represents the failure handling strategy of a client.
	FailureHandling FailureHandlingKind `json:"failureHandling,omitempty"`

	// NormalizesLineEndings indicates if the client normalizes line endings.
	NormalizesLineEndings bool `json:"normalizesLineEndings,omitempty"`

	// ChangeAnnotationSupport describes support for change annotations.
	ChangeAnnotationSupport *ChangeAnnotationsSupportOptions `json:"changeAnnotationSupport,omitempty"`

	// MetadataSupport indicates support for WorkspaceEditMetadata.
	MetadataSupport bool `json:"metadataSupport,omitempty"`

	// SnippetEditSupport indicates support for snippets as text edits.
	SnippetEditSupport bool `json:"snippetEditSupport,omitempty"`
}

// DiagnosticSeverity defines the severity levels of a diagnostic.
type DiagnosticSeverity int

const (
	// DiagnosticSeverityError reports an error.
	DiagnosticSeverityError DiagnosticSeverity = 1

	// DiagnosticSeverityWarning reports a warning.
	DiagnosticSeverityWarning DiagnosticSeverity = 2

	// DiagnosticSeverityInformation reports information.
	DiagnosticSeverityInformation DiagnosticSeverity = 3

	// DiagnosticSeverityHint reports a hint.
	DiagnosticSeverityHint DiagnosticSeverity = 4
)

// DiagnosticTag represents additional metadata about the diagnostic (e.g. Unnecessary or Deprecated).
type DiagnosticTag int

const (
	// DiagnosticTagUnnecessary marks unused or unnecessary code.
	DiagnosticTagUnnecessary DiagnosticTag = 1

	// DiagnosticTagDeprecated marks deprecated or obsolete code.
	DiagnosticTagDeprecated DiagnosticTag = 2
)

// CodeDescription captures a description for an error code.
type CodeDescription struct {
	// Href is a URI to open with more information about the diagnostic error.
	Href URI `json:"href"`
}

// DiagnosticCode represents a diagnostic's code, which can be an integer or a string.
type DiagnosticCode struct {
	// Integer is set if the code is an integer.
	Integer *int

	// String is set if the code is a string.
	String *string
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete diagnostic code type.
func (c *DiagnosticCode) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		c.String = &s
		return nil
	}

	var i int
	if err := json.Unmarshal(data, &i); err != nil {
		return err
	}
	c.Integer = &i
	return nil
}

// MarshalJSON marshals the underlying concrete diagnostic code value.
func (c DiagnosticCode) MarshalJSON() ([]byte, error) {
	if c.Integer != nil {
		return json.Marshal(c.Integer)
	}
	if c.String != nil {
		return json.Marshal(c.String)
	}
	return json.Marshal(nil)
}

// Value returns the interface{} value (either int or string) of the diagnostic code, or nil if not set.
func (c DiagnosticCode) Value() any {
	if c.Integer != nil {
		return *c.Integer
	}
	if c.String != nil {
		return *c.String
	}
	return nil
}

// DiagnosticRelatedInformation represents a related message and source code location for a diagnostic.
type DiagnosticRelatedInformation struct {
	// Location is the location of this related diagnostic information.
	Location Location `json:"location"`

	// Message is the message of this related diagnostic information.
	Message string `json:"message"`
}

// DiagnosticMessage represents a union of a plain string or a MarkupContent object.
type DiagnosticMessage struct {
	// String is set if the message is a simple plain text string.
	String *string

	// MarkupContent is set if the message contains formatted markup (markdown or plaintext object).
	MarkupContent *MarkupContent
}

// UnmarshalJSON unmarshals a JSON value into the correct concrete diagnostic message type.
func (m *DiagnosticMessage) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		m.String = &s
		return nil
	}

	var markup MarkupContent
	if err := json.Unmarshal(data, &markup); err != nil {
		return err
	}
	m.MarkupContent = &markup
	return nil
}

// MarshalJSON marshals the underlying concrete diagnostic message value.
func (m DiagnosticMessage) MarshalJSON() ([]byte, error) {
	if m.String != nil {
		return json.Marshal(m.String)
	}
	if m.MarkupContent != nil {
		return json.Marshal(m.MarkupContent)
	}
	return json.Marshal(nil)
}

// Value returns the string content of the diagnostic message, regardless of whether it is a plain string or MarkupContent.
func (m DiagnosticMessage) Value() string {
	if m.String != nil {
		return *m.String
	}
	if m.MarkupContent != nil {
		return m.MarkupContent.Value
	}
	return ""
}

// Diagnostic represents a diagnostic, such as a compiler error or warning.
type Diagnostic struct {
	// Range is the range at which the message applies.
	Range Range `json:"range"`

	// Severity is the diagnostic's severity.
	Severity DiagnosticSeverity `json:"severity,omitempty"`

	// Code is the diagnostic's code (integer or string).
	Code *DiagnosticCode `json:"code,omitempty"`

	// CodeDescription is an optional description link for the error code.
	CodeDescription *CodeDescription `json:"codeDescription,omitempty"`

	// Source is a human-readable string describing the source of this diagnostic (e.g. 'typescript').
	Source string `json:"source,omitempty"`

	// Message is the diagnostic's message (string or MarkupContent).
	Message DiagnosticMessage `json:"message"`

	// Tags are additional metadata about the diagnostic.
	Tags []DiagnosticTag `json:"tags,omitempty"`

	// RelatedInformation represents related diagnostic messages and locations.
	RelatedInformation []DiagnosticRelatedInformation `json:"relatedInformation,omitempty"`

	// Data is a data entry field that is preserved between diagnostics and codeAction requests.
	Data any `json:"data,omitempty"`
}

type PublishDiagnosticsParams struct {
	URI         DocumentURI  `json:"uri"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

type NotebookCellKind int

const (
	CellKindMarkup NotebookCellKind = 1
	CellKindCode   NotebookCellKind = 2
)

type ExecutionSummary struct {
	ExecutionOrder uint32 `json:"executionOrder"`
	Success        *bool  `json:"success,omitempty"`
}

type NotebookCell struct {
	Kind             NotebookCellKind  `json:"kind"`
	Document         DocumentURI       `json:"document"`
	Metadata         json.RawMessage   `json:"metadata,omitempty"`
	ExecutionSummary *ExecutionSummary `json:"executionSummary,omitempty"`
}

type NotebookDocument struct {
	URI          DocumentURI     `json:"uri"`
	NotebookType string          `json:"notebookType"`
	Version      int32           `json:"version"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
	Cells        []NotebookCell  `json:"cells"`
}

type NotebookCellLanguage struct {
	Language string `json:"language"`
}

type NotebookDocumentFilterWithNotebook struct {
	Notebook NotebookUnion          `json:"notebook"`
	Cells    []NotebookCellLanguage `json:"cells,omitempty"`
}

type NotebookDocumentFilterWithCells struct {
	Notebook *NotebookUnion         `json:"notebook,omitempty"`
	Cells    []NotebookCellLanguage `json:"cells"`
}

type NotebookDocumentSyncOptions struct {
	NotebookSelector []any `json:"notebookSelector"` // NotebookDocumentFilterWithNotebook | NotebookDocumentFilterWithCells
	Save             bool  `json:"save,omitempty"`
}

type NotebookDocumentSyncRegistrationOptions struct {
	NotebookDocumentSyncOptions
	ID *string `json:"id,omitempty"`
}

type DidOpenNotebookDocumentParams struct {
	NotebookDocument  NotebookDocument   `json:"notebookDocument"`
	CellTextDocuments []TextDocumentItem `json:"cellTextDocuments"`
}

type VersionedNotebookDocumentIdentifier struct {
	Version int32       `json:"version"`
	URI     DocumentURI `json:"uri"`
}

type NotebookCellArrayChange struct {
	Start       uint32         `json:"start"`
	DeleteCount uint32         `json:"deleteCount"`
	Cells       []NotebookCell `json:"cells,omitempty"`
}

type NotebookDocumentCellChangeStructure struct {
	Array    NotebookCellArrayChange  `json:"array"`
	DidOpen  []TextDocumentItem       `json:"didOpen,omitempty"`
	DidClose []TextDocumentIdentifier `json:"didClose,omitempty"`
}

type NotebookDocumentCellContentChanges struct {
	Document VersionedTextDocumentIdentifier  `json:"document"`
	Changes  []TextDocumentContentChangeEvent `json:"changes"`
}

type NotebookDocumentCellChanges struct {
	Structure   *NotebookDocumentCellChangeStructure `json:"structure,omitempty"`
	Data        []NotebookCell                       `json:"data,omitempty"`
	TextContent []NotebookDocumentCellContentChanges `json:"textContent,omitempty"`
}

type NotebookDocumentChangeEvent struct {
	Metadata json.RawMessage              `json:"metadata,omitempty"`
	Cells    *NotebookDocumentCellChanges `json:"cells,omitempty"`
}

type DidChangeNotebookDocumentParams struct {
	NotebookDocument VersionedNotebookDocumentIdentifier `json:"notebookDocument"`
	Change           NotebookDocumentChangeEvent         `json:"change"`
}

type NotebookDocumentIdentifier struct {
	URI DocumentURI `json:"uri"`
}

type DidSaveNotebookDocumentParams struct {
	NotebookDocument NotebookDocumentIdentifier `json:"notebookDocument"`
}

type DidCloseNotebookDocumentParams struct {
	NotebookDocument  NotebookDocumentIdentifier `json:"notebookDocument"`
	CellTextDocuments []TextDocumentIdentifier   `json:"cellTextDocuments"`
}

// StaticRegistrationOptions represents options for static registration.
type StaticRegistrationOptions struct {
	ID *string `json:"id,omitempty"`
}

// TextDocumentRegistrationOptions options to register for text document events.
type TextDocumentRegistrationOptions struct {
	DocumentSelector DocumentSelector `json:"documentSelector"`
}

// DeclarationOptions options to configure a declaration provider.
type DeclarationOptions struct {
	WorkDoneProgressOptions
}

// DeclarationRegistrationOptions registration options for a declaration provider.
type DeclarationRegistrationOptions struct {
	DeclarationOptions
	TextDocumentRegistrationOptions
	StaticRegistrationOptions
}

// DeclarationParams is the params for Go to Declaration request.
type DeclarationParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
	PartialResultParams
}

// DefinitionClientCapabilities represents client capabilities for Goto Definition.
type DefinitionClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	LinkSupport         *bool `json:"linkSupport,omitempty"`
}

// DefinitionOptions options to configure a definition provider.
type DefinitionOptions struct {
	WorkDoneProgressOptions
}

// DefinitionRegistrationOptions registration options for a definition provider.
type DefinitionRegistrationOptions struct {
	TextDocumentRegistrationOptions
	DefinitionOptions
}

// DefinitionParams is the params for Go to Definition request.
type DefinitionParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
	PartialResultParams
}

// TypeDefinitionClientCapabilities represents client capabilities for Goto Type Definition.
type TypeDefinitionClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	LinkSupport         *bool `json:"linkSupport,omitempty"`
}

// TypeDefinitionOptions options to configure a type definition provider.
type TypeDefinitionOptions struct {
	WorkDoneProgressOptions
}

// TypeDefinitionRegistrationOptions registration options for a type definition provider.
type TypeDefinitionRegistrationOptions struct {
	TextDocumentRegistrationOptions
	TypeDefinitionOptions
	StaticRegistrationOptions
}

// TypeDefinitionParams is the params for Go to Type Definition request.
type TypeDefinitionParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
	PartialResultParams
}

// ImplementationClientCapabilities represents client capabilities for Goto Implementation.
type ImplementationClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	LinkSupport         *bool `json:"linkSupport,omitempty"`
}

// ImplementationOptions options to configure an implementation provider.
type ImplementationOptions struct {
	WorkDoneProgressOptions
}

// ImplementationRegistrationOptions registration options for an implementation provider.
type ImplementationRegistrationOptions struct {
	TextDocumentRegistrationOptions
	ImplementationOptions
	StaticRegistrationOptions
}

// ImplementationParams is the params for Go to Implementation request.
type ImplementationParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
	PartialResultParams
}

// ReferenceClientCapabilities represents client capabilities for Find References.
type ReferenceClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

// ReferenceOptions options to configure a references provider.
type ReferenceOptions struct {
	WorkDoneProgressOptions
}

// ReferenceRegistrationOptions registration options for a references provider.
type ReferenceRegistrationOptions struct {
	TextDocumentRegistrationOptions
	ReferenceOptions
}

// CallHierarchyClientCapabilities represents client capabilities for Call Hierarchy.
type CallHierarchyClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

// CallHierarchyOptions options to configure a call hierarchy provider.
type CallHierarchyOptions struct {
	WorkDoneProgressOptions
}

// CallHierarchyRegistrationOptions registration options for a call hierarchy provider.
type CallHierarchyRegistrationOptions struct {
	TextDocumentRegistrationOptions
	CallHierarchyOptions
	StaticRegistrationOptions
}

// CallHierarchyPrepareParams is the params for Prepare Call Hierarchy request.
type CallHierarchyPrepareParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
}

// SymbolKind is the kind of a symbol.
type SymbolKind int

const (
	SymbolKindFile          SymbolKind = 1
	SymbolKindModule        SymbolKind = 2
	SymbolKindNamespace     SymbolKind = 3
	SymbolKindPackage       SymbolKind = 4
	SymbolKindClass         SymbolKind = 5
	SymbolKindMethod        SymbolKind = 6
	SymbolKindProperty      SymbolKind = 7
	SymbolKindField         SymbolKind = 8
	SymbolKindConstructor   SymbolKind = 9
	SymbolKindEnum          SymbolKind = 10
	SymbolKindInterface     SymbolKind = 11
	SymbolKindFunction      SymbolKind = 12
	SymbolKindVariable      SymbolKind = 13
	SymbolKindConstant      SymbolKind = 14
	SymbolKindString        SymbolKind = 15
	SymbolKindNumber        SymbolKind = 16
	SymbolKindBoolean       SymbolKind = 17
	SymbolKindArray         SymbolKind = 18
	SymbolKindObject        SymbolKind = 19
	SymbolKindKey           SymbolKind = 20
	SymbolKindNull          SymbolKind = 21
	SymbolKindEnumMember    SymbolKind = 22
	SymbolKindStruct        SymbolKind = 23
	SymbolKindEvent         SymbolKind = 24
	SymbolKindOperator      SymbolKind = 25
	SymbolKindTypeParameter SymbolKind = 26
)

// SymbolTag is the tag of a symbol.
type SymbolTag int

const (
	SymbolTagDeprecated SymbolTag = 1
)

// LSPAny is any JSON value.
type LSPAny = any

// CallHierarchyItem represents a call hierarchy item.
type CallHierarchyItem struct {
	Name           string      `json:"name"`
	Kind           SymbolKind  `json:"kind"`
	Tags           []SymbolTag `json:"tags,omitempty"`
	Detail         string      `json:"detail,omitempty"`
	URI            DocumentURI `json:"uri"`
	Range          Range       `json:"range"`
	SelectionRange Range       `json:"selectionRange"`
	Data           LSPAny      `json:"data,omitempty"`
}

// CallHierarchyIncomingCallsParams is the parameters for Incoming Calls request.
type CallHierarchyIncomingCallsParams struct {
	WorkDoneProgressParams
	PartialResultParams
	Item CallHierarchyItem `json:"item"`
}

// CallHierarchyIncomingCall represents an incoming call.
type CallHierarchyIncomingCall struct {
	From       CallHierarchyItem `json:"from"`
	FromRanges []Range           `json:"fromRanges"`
}

// CallHierarchyOutgoingCallsParams is the parameters for Outgoing Calls request.
type CallHierarchyOutgoingCallsParams struct {
	WorkDoneProgressParams
	PartialResultParams
	Item CallHierarchyItem `json:"item"`
}

// CallHierarchyOutgoingCall represents an outgoing call.
type CallHierarchyOutgoingCall struct {
	To         CallHierarchyItem `json:"to"`
	FromRanges []Range           `json:"fromRanges"`
}

// TypeHierarchyClientCapabilities represents client capabilities for Type Hierarchy.
type TypeHierarchyClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

// TypeHierarchyOptions options to configure a type hierarchy provider.
type TypeHierarchyOptions struct {
	WorkDoneProgressOptions
}

// TypeHierarchyRegistrationOptions registration options for a type hierarchy provider.
type TypeHierarchyRegistrationOptions struct {
	TextDocumentRegistrationOptions
	TypeHierarchyOptions
	StaticRegistrationOptions
}

// TypeHierarchyPrepareParams is the parameters for Prepare Type Hierarchy request.
type TypeHierarchyPrepareParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
}

// TypeHierarchyItem represents a type hierarchy item.
type TypeHierarchyItem struct {
	Name           string      `json:"name"`
	Kind           SymbolKind  `json:"kind"`
	Tags           []SymbolTag `json:"tags,omitempty"`
	Detail         string      `json:"detail,omitempty"`
	URI            DocumentURI `json:"uri"`
	Range          Range       `json:"range"`
	SelectionRange Range       `json:"selectionRange"`
	Data           LSPAny      `json:"data,omitempty"`
}

// TypeHierarchySupertypesParams is the parameters for Supertypes request.
type TypeHierarchySupertypesParams struct {
	WorkDoneProgressParams
	PartialResultParams
	Item TypeHierarchyItem `json:"item"`
}

// TypeHierarchySubtypesParams is the parameters for Subtypes request.
type TypeHierarchySubtypesParams struct {
	WorkDoneProgressParams
	PartialResultParams
	Item TypeHierarchyItem `json:"item"`
}

// DocumentHighlightClientCapabilities represents client capabilities for Document Highlights.
type DocumentHighlightClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

// DocumentHighlightOptions options to configure a document highlight provider.
type DocumentHighlightOptions struct {
	WorkDoneProgressOptions
}

// DocumentHighlightRegistrationOptions registration options for a document highlight provider.
type DocumentHighlightRegistrationOptions struct {
	TextDocumentRegistrationOptions
	DocumentHighlightOptions
}

// DocumentHighlightKind represents the kind of document highlight.
type DocumentHighlightKind int

const (
	DocumentHighlightKindText  DocumentHighlightKind = 1
	DocumentHighlightKindRead  DocumentHighlightKind = 2
	DocumentHighlightKindWrite DocumentHighlightKind = 3
)

// DocumentHighlightParams is the parameters for Document Highlights request.
type DocumentHighlightParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
	PartialResultParams
}

// DocumentHighlight is a range inside a text document which deserves special attention.
type DocumentHighlight struct {
	Range Range                 `json:"range"`
	Kind  DocumentHighlightKind `json:"kind,omitempty"`
}

// DocumentLinkClientCapabilities represents client capabilities for Document Links.
type DocumentLinkClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	TooltipSupport      *bool `json:"tooltipSupport,omitempty"`
}

// DocumentLinkOptions options to configure a document link provider.
type DocumentLinkOptions struct {
	WorkDoneProgressOptions
	ResolveProvider *bool `json:"resolveProvider,omitempty"`
}

// DocumentLinkRegistrationOptions registration options for a document link provider.
type DocumentLinkRegistrationOptions struct {
	TextDocumentRegistrationOptions
	DocumentLinkOptions
}

// DocumentLinkParams is the parameters for Document Links request.
type DocumentLinkParams struct {
	WorkDoneProgressParams
	PartialResultParams
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// DocumentLink is a range in a text document that links to an internal or external resource.
type DocumentLink struct {
	Range   Range  `json:"range"`
	Target  string `json:"target,omitempty"`
	Tooltip string `json:"tooltip,omitempty"`
	Data    LSPAny `json:"data,omitempty"`
}

// ClientCodeLensResolveOptions represents the properties that a client can resolve lazily.
type ClientCodeLensResolveOptions struct {
	Properties []string `json:"properties"`
}

// CodeLensClientCapabilities represents client capabilities for Code Lens.
type CodeLensClientCapabilities struct {
	DynamicRegistration *bool                         `json:"dynamicRegistration,omitempty"`
	ResolveSupport      *ClientCodeLensResolveOptions `json:"resolveSupport,omitempty"`
}

// CodeLensWorkspaceClientCapabilities represents workspace client capabilities for Code Lens.
type CodeLensWorkspaceClientCapabilities struct {
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

// CodeLensOptions represents options to configure a Code Lens provider.
type CodeLensOptions struct {
	WorkDoneProgressOptions
	ResolveProvider *bool `json:"resolveProvider,omitempty"`
}

// CodeLensRegistrationOptions represents registration options for a Code Lens provider.
type CodeLensRegistrationOptions struct {
	TextDocumentRegistrationOptions
	CodeLensOptions
}

// CodeLensParams is the parameters for Code Lens request.
type CodeLensParams struct {
	WorkDoneProgressParams
	PartialResultParams
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// CodeLens represents a command that should be shown along with source text.
type CodeLens struct {
	Range   Range    `json:"range"`
	Command *Command `json:"command,omitempty"`
	Data    LSPAny   `json:"data,omitempty"`
}

// ClientFoldingRangeKindOptions represents specific options for the folding range kind.
type ClientFoldingRangeKindOptions struct {
	ValueSet []FoldingRangeKind `json:"valueSet,omitempty"`
}

// ClientFoldingRangeOptions represents specific options for the folding range.
type ClientFoldingRangeOptions struct {
	CollapsedText *bool `json:"collapsedText,omitempty"`
}

// FoldingRangeClientCapabilities represents client capabilities for Folding Range.
type FoldingRangeClientCapabilities struct {
	DynamicRegistration *bool                          `json:"dynamicRegistration,omitempty"`
	RangeLimit          *int                           `json:"rangeLimit,omitempty"`
	LineFoldingOnly     *bool                          `json:"lineFoldingOnly,omitempty"`
	FoldingRangeKind    *ClientFoldingRangeKindOptions `json:"foldingRangeKind,omitempty"`
	FoldingRange        *ClientFoldingRangeOptions     `json:"foldingRange,omitempty"`
}

// FoldingRangeKind represents predefined range kinds.
type FoldingRangeKind = string

const (
	FoldingRangeKindComment FoldingRangeKind = "comment"
	FoldingRangeKindImports FoldingRangeKind = "imports"
	FoldingRangeKindRegion  FoldingRangeKind = "region"
)

// FoldingRangeOptions options to configure a folding range provider.
type FoldingRangeOptions struct {
	WorkDoneProgressOptions
}

// FoldingRangeRegistrationOptions registration options for a folding range provider.
type FoldingRangeRegistrationOptions struct {
	TextDocumentRegistrationOptions
	FoldingRangeOptions
	StaticRegistrationOptions
}

// FoldingRangeParams is the parameters for Folding Range request.
type FoldingRangeParams struct {
	WorkDoneProgressParams
	PartialResultParams
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// FoldingRange represents a folding range.
type FoldingRange struct {
	StartLine      int              `json:"startLine"`
	StartCharacter *int             `json:"startCharacter,omitempty"`
	EndLine        int              `json:"endLine"`
	EndCharacter   *int             `json:"endCharacter,omitempty"`
	Kind           FoldingRangeKind `json:"kind,omitempty"`
	CollapsedText  string           `json:"collapsedText,omitempty"`
}

// SelectionRangeClientCapabilities represents client capabilities for selection ranges.
type SelectionRangeClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

// SelectionRangeOptions options to configure a selection range provider.
type SelectionRangeOptions struct {
	WorkDoneProgressOptions
}

// SelectionRangeRegistrationOptions registration options for a selection range provider.
type SelectionRangeRegistrationOptions struct {
	SelectionRangeOptions
	TextDocumentRegistrationOptions
	StaticRegistrationOptions
}

// SelectionRangeParams is the parameters for Selection Range request.
type SelectionRangeParams struct {
	WorkDoneProgressParams
	PartialResultParams
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Positions    []Position             `json:"positions"`
}

// SelectionRange represents a selection range.
type SelectionRange struct {
	Range  Range           `json:"range"`
	Parent *SelectionRange `json:"parent,omitempty"`
}

// ClientSymbolKindOptions represents the symbol kind values supported by the client.
type ClientSymbolKindOptions struct {
	ValueSet []SymbolKind `json:"valueSet,omitempty"`
}

// ClientSymbolTagOptions represents the tags supported by the client.
type ClientSymbolTagOptions struct {
	ValueSet []SymbolTag `json:"valueSet"`
}

// DocumentSymbolClientCapabilities represents client capabilities for document symbols.
type DocumentSymbolClientCapabilities struct {
	DynamicRegistration               *bool                    `json:"dynamicRegistration,omitempty"`
	SymbolKind                        *ClientSymbolKindOptions `json:"symbolKind,omitempty"`
	HierarchicalDocumentSymbolSupport *bool                    `json:"hierarchicalDocumentSymbolSupport,omitempty"`
	TagSupport                        *ClientSymbolTagOptions  `json:"tagSupport,omitempty"`
	LabelSupport                      *bool                    `json:"labelSupport,omitempty"`
}

// DocumentSymbolOptions options to configure a document symbol provider.
type DocumentSymbolOptions struct {
	WorkDoneProgressOptions
	Label string `json:"label,omitempty"`
}

// DocumentSymbolRegistrationOptions registration options for a document symbol provider.
type DocumentSymbolRegistrationOptions struct {
	TextDocumentRegistrationOptions
	DocumentSymbolOptions
}

// DocumentSymbolParams represents parameters for document symbol request.
type DocumentSymbolParams struct {
	WorkDoneProgressParams
	PartialResultParams
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// DocumentSymbol represents programming constructs like variables, classes, interfaces etc.
type DocumentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           SymbolKind       `json:"kind"`
	Tags           []SymbolTag      `json:"tags,omitempty"`
	Deprecated     bool             `json:"deprecated,omitempty"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Children       []DocumentSymbol `json:"children,omitempty"`
}

// SymbolInformation represents information about programming constructs.
type SymbolInformation struct {
	Name          string      `json:"name"`
	Kind          SymbolKind  `json:"kind"`
	Tags          []SymbolTag `json:"tags,omitempty"`
	Deprecated    bool        `json:"deprecated,omitempty"`
	Location      Location    `json:"location"`
	ContainerName string      `json:"containerName,omitempty"`
}

// CompletionClientCapabilities represents client capabilities for Completion.
type CompletionClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	CompletionItem      *struct {
		SnippetSupport bool `json:"snippetSupport,omitempty"`
	} `json:"completionItem,omitempty"`
}

// DeclarationClientCapabilities represents client capabilities for Goto Declaration.
type DeclarationClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	LinkSupport         *bool `json:"linkSupport,omitempty"`
}

// TextDocumentSyncClientCapabilities represents client synchronization capabilities.
type TextDocumentSyncClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	WillSave            *bool `json:"willSave,omitempty"`
	WillSaveWaitUntil   *bool `json:"willSaveWaitUntil,omitempty"`
	DidSave             *bool `json:"didSave,omitempty"`
}

// TextDocumentFilterClientCapabilities defines client capabilities for text document filters.
type TextDocumentFilterClientCapabilities struct {
	RelativePatternSupport *bool `json:"relativePatternSupport,omitempty"`
}

// DidChangeConfigurationClientCapabilities defines client capabilities for didChangeConfiguration notification.
type DidChangeConfigurationClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

// DidChangeWatchedFilesClientCapabilities defines client capabilities for didChangeWatchedFiles notification.
type DidChangeWatchedFilesClientCapabilities struct {
	DynamicRegistration    *bool `json:"dynamicRegistration,omitempty"`
	RelativePatternSupport *bool `json:"relativePatternSupport,omitempty"`
}

// WorkspaceSymbolClientCapabilities defines client capabilities for workspace symbols.
type WorkspaceSymbolClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	SymbolKind          *struct {
		ValueSet []SymbolKind `json:"valueSet,omitempty"`
	} `json:"symbolKind,omitempty"`
	TagSupport *struct {
		ValueSet []SymbolTag `json:"valueSet,omitempty"`
	} `json:"tagSupport,omitempty"`
	ResolveSupport *struct {
		Properties []string `json:"properties"`
	} `json:"resolveSupport,omitempty"`
}

// ExecuteCommandClientCapabilities defines client capabilities for workspace executeCommand.
type ExecuteCommandClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

// SemanticTokensWorkspaceClientCapabilities defines client capabilities for semantic tokens scoped to the workspace.
type SemanticTokensWorkspaceClientCapabilities struct {
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

// InlineValueWorkspaceClientCapabilities defines client capabilities for inline values scoped to the workspace.
type InlineValueWorkspaceClientCapabilities struct {
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

// InlayHintWorkspaceClientCapabilities defines client capabilities for inlay hints scoped to the workspace.
type InlayHintWorkspaceClientCapabilities struct {
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

// DiagnosticWorkspaceClientCapabilities defines client capabilities for diagnostics scoped to the workspace.
type DiagnosticWorkspaceClientCapabilities struct {
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

// FoldingRangeWorkspaceClientCapabilities defines client capabilities for folding range scoped to the workspace.
type FoldingRangeWorkspaceClientCapabilities struct {
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

// TextDocumentContentClientCapabilities defines client capabilities for textDocumentContent scoped to the workspace.
type TextDocumentContentClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

// NotebookDocumentSyncClientCapabilities defines client capabilities for notebook document synchronization.
type NotebookDocumentSyncClientCapabilities struct {
	DynamicRegistration     *bool `json:"dynamicRegistration,omitempty"`
	ExecutionSummarySupport *bool `json:"executionSummarySupport,omitempty"`
}

// MessageActionItemClientCapabilities defines capabilities specific to the MessageActionItem type.
type MessageActionItemClientCapabilities struct {
	AdditionalPropertiesSupport *bool `json:"additionalPropertiesSupport,omitempty"`
}

// ShowMessageRequestClientCapabilities defines capabilities specific to the showMessage request.
type ShowMessageRequestClientCapabilities struct {
	MessageActionItem *MessageActionItemClientCapabilities `json:"messageActionItem,omitempty"`
}

// ShowDocumentClientCapabilities defines capabilities specific to the showDocument request.
type ShowDocumentClientCapabilities struct {
	Support bool `json:"support"`
}

// TextDocumentClientCapabilities represents text document-specific client capabilities.
type TextDocumentClientCapabilities struct {
	Synchronization   *TextDocumentSyncClientCapabilities   `json:"synchronization,omitempty"`
	Filters           *TextDocumentFilterClientCapabilities `json:"filters,omitempty"`
	Completion        *CompletionClientCapabilities         `json:"completion,omitempty"`
	Hover             *HoverClientCapabilities              `json:"hover,omitempty"`
	Declaration       *DeclarationClientCapabilities        `json:"declaration,omitempty"`
	Definition        *DefinitionClientCapabilities         `json:"definition,omitempty"`
	TypeDefinition    *TypeDefinitionClientCapabilities     `json:"typeDefinition,omitempty"`
	Implementation    *ImplementationClientCapabilities     `json:"implementation,omitempty"`
	References        *ReferenceClientCapabilities          `json:"references,omitempty"`
	DocumentHighlight *DocumentHighlightClientCapabilities  `json:"documentHighlight,omitempty"`
	CodeLens          *CodeLensClientCapabilities           `json:"codeLens,omitempty"`
	DocumentLink      *DocumentLinkClientCapabilities       `json:"documentLink,omitempty"`
	DocumentSymbol    *DocumentSymbolClientCapabilities     `json:"documentSymbol,omitempty"`
	FoldingRange      *FoldingRangeClientCapabilities       `json:"foldingRange,omitempty"`
	SelectionRange    *SelectionRangeClientCapabilities     `json:"selectionRange,omitempty"`
	CallHierarchy     *CallHierarchyClientCapabilities      `json:"callHierarchy,omitempty"`
	TypeHierarchy     *TypeHierarchyClientCapabilities      `json:"typeHierarchy,omitempty"`
}

// FileOperationClientCapabilities represents client capabilities for user file operations.
type FileOperationClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
	DidCreate           *bool `json:"didCreate,omitempty"`
	WillCreate          *bool `json:"willCreate,omitempty"`
	DidRename           *bool `json:"didRename,omitempty"`
	WillRename          *bool `json:"willRename,omitempty"`
	DidDelete           *bool `json:"didDelete,omitempty"`
	WillDelete          *bool `json:"willDelete,omitempty"`
}

// WorkspaceClientCapabilities represents workspace-specific client capabilities.
type WorkspaceClientCapabilities struct {
	ApplyEdit              *bool                                      `json:"applyEdit,omitempty"`
	WorkspaceEdit          *WorkspaceEditClientCapabilities           `json:"workspaceEdit,omitempty"`
	DidChangeConfiguration *DidChangeConfigurationClientCapabilities  `json:"didChangeConfiguration,omitempty"`
	DidChangeWatchedFiles  *DidChangeWatchedFilesClientCapabilities   `json:"didChangeWatchedFiles,omitempty"`
	Symbol                 *WorkspaceSymbolClientCapabilities         `json:"symbol,omitempty"`
	ExecuteCommand         *ExecuteCommandClientCapabilities          `json:"executeCommand,omitempty"`
	WorkspaceFolders       *bool                                      `json:"workspaceFolders,omitempty"`
	Configuration          *bool                                      `json:"configuration,omitempty"`
	SemanticTokens         *SemanticTokensWorkspaceClientCapabilities `json:"semanticTokens,omitempty"`
	CodeLens               *CodeLensWorkspaceClientCapabilities       `json:"codeLens,omitempty"`
	FileOperations         *FileOperationClientCapabilities           `json:"fileOperations,omitempty"`
	InlineValue            *InlineValueWorkspaceClientCapabilities    `json:"inlineValue,omitempty"`
	InlayHint              *InlayHintWorkspaceClientCapabilities      `json:"inlayHint,omitempty"`
	Diagnostics            *DiagnosticWorkspaceClientCapabilities     `json:"diagnostics,omitempty"`
	FoldingRange           *FoldingRangeWorkspaceClientCapabilities   `json:"foldingRange,omitempty"`
	TextDocumentContent    *TextDocumentContentClientCapabilities     `json:"textDocumentContent,omitempty"`
}

// NotebookDocumentClientCapabilities represents notebook capabilities provided by the client.
type NotebookDocumentClientCapabilities struct {
	Synchronization *NotebookDocumentSyncClientCapabilities `json:"synchronization,omitempty"`
}

// WindowClientCapabilities represents window-specific client capabilities.
type WindowClientCapabilities struct {
	WorkDoneProgress *bool                                 `json:"workDoneProgress,omitempty"`
	ShowMessage      *ShowMessageRequestClientCapabilities `json:"showMessage,omitempty"`
	ShowDocument     *ShowDocumentClientCapabilities       `json:"showDocument,omitempty"`
}

// StaleRequestSupportOptions represents stale request handling capabilities.
type StaleRequestSupportOptions struct {
	Cancel                 bool     `json:"cancel"`
	RetryOnContentModified []string `json:"retryOnContentModified"`
}

// GeneralClientCapabilities represents general client capabilities.
type GeneralClientCapabilities struct {
	StaleRequestSupport *StaleRequestSupportOptions           `json:"staleRequestSupport,omitempty"`
	RegularExpressions  *RegularExpressionsClientCapabilities `json:"regularExpressions,omitempty"`
	Markdown            *MarkdownClientCapabilities           `json:"markdown,omitempty"`
	PositionEncodings   []PositionEncodingKind                `json:"positionEncodings,omitempty"`
}

// ClientCapabilities represents capabilities provided by the client (editor).
type ClientCapabilities struct {
	Workspace        *WorkspaceClientCapabilities        `json:"workspace,omitempty"`
	TextDocument     *TextDocumentClientCapabilities     `json:"textDocument,omitempty"`
	NotebookDocument *NotebookDocumentClientCapabilities `json:"notebookDocument,omitempty"`
	Window           *WindowClientCapabilities           `json:"window,omitempty"`
	General          *GeneralClientCapabilities          `json:"general,omitempty"`
	Experimental     LSPAny                              `json:"experimental,omitempty"`
}

// ClientInfo represents information about the client.
type ClientInfo struct {
	Name    string  `json:"name"`
	Version *string `json:"version,omitempty"`
}

// InitializeParams represents parameters passed to initialize request.
type InitializeParams struct {
	WorkDoneProgressParams

	ProcessID             *int               `json:"processId"`
	ClientInfo            *ClientInfo        `json:"clientInfo,omitempty"`
	Locale                *string            `json:"locale,omitempty"`
	RootPath              *string            `json:"rootPath,omitempty"`
	RootURI               *DocumentURI       `json:"rootUri"`
	InitializationOptions LSPAny             `json:"initializationOptions,omitempty"`
	Capabilities          ClientCapabilities `json:"capabilities"`
	Trace                 TraceValue         `json:"trace,omitempty"`
	WorkspaceFolders      []WorkspaceFolder  `json:"workspaceFolders,omitempty"`
}

// TextDocumentSyncOptions represents text document synchronization options.
type TextDocumentSyncOptions struct {
	OpenClose         *bool `json:"openClose,omitempty"`
	Change            *int  `json:"change,omitempty"`
	WillSave          *bool `json:"willSave,omitempty"`
	WillSaveWaitUntil *bool `json:"willSaveWaitUntil,omitempty"`
	Save              any   `json:"save,omitempty"`
}

// CompletionOptions represents completion options.
type CompletionOptions struct {
	ResolveProvider *bool `json:"resolveProvider,omitempty"`
}

// WorkspaceFoldersServerCapabilities represents server capabilities for workspace folders.
type WorkspaceFoldersServerCapabilities struct {
	Supported           *bool `json:"supported,omitempty"`
	ChangeNotifications any   `json:"changeNotifications,omitempty"`
}

// FileOperationRegistrationOptions represents registration options for file operations.
type FileOperationRegistrationOptions struct {
	Filters []any `json:"filters"`
}

// FileOperationOptions represents file operations the server is interested in.
type FileOperationOptions struct {
	DidCreate  *FileOperationRegistrationOptions `json:"didCreate,omitempty"`
	WillCreate *FileOperationRegistrationOptions `json:"willCreate,omitempty"`
	DidRename  *FileOperationRegistrationOptions `json:"didRename,omitempty"`
	WillRename *FileOperationRegistrationOptions `json:"willRename,omitempty"`
	DidDelete  *FileOperationRegistrationOptions `json:"didDelete,omitempty"`
	WillDelete *FileOperationRegistrationOptions `json:"willDelete,omitempty"`
}

// TextDocumentContentOptions defines options for workspace/textDocumentContent request.
type TextDocumentContentOptions struct {
	Schemes []string `json:"schemes"`
}

// TextDocumentContentRegistrationOptions defines registration options for workspace/textDocumentContent request.
type TextDocumentContentRegistrationOptions struct {
	TextDocumentContentOptions
	StaticRegistrationOptions
}

// WorkspaceOptions defines workspace-specific capabilities of the server.
type WorkspaceOptions struct {
	WorkspaceFolders    *WorkspaceFoldersServerCapabilities `json:"workspaceFolders,omitempty"`
	FileOperations      *FileOperationOptions               `json:"fileOperations,omitempty"`
	TextDocumentContent any                                 `json:"textDocumentContent,omitempty"`
}

// ServerCapabilities represents capabilities of the server.
type ServerCapabilities struct {
	PositionEncoding           *PositionEncodingKind `json:"positionEncoding,omitempty"`
	TextDocumentSync           any                   `json:"textDocumentSync,omitempty"`
	NotebookDocumentSync       any                   `json:"notebookDocumentSync,omitempty"`
	CompletionProvider         *CompletionOptions    `json:"completionProvider,omitempty"`
	HoverProvider              any                   `json:"hoverProvider,omitempty"`
	DeclarationProvider        any                   `json:"declarationProvider,omitempty"`
	DefinitionProvider         any                   `json:"definitionProvider,omitempty"`
	TypeDefinitionProvider     any                   `json:"typeDefinitionProvider,omitempty"`
	ImplementationProvider     any                   `json:"implementationProvider,omitempty"`
	ReferencesProvider         any                   `json:"referencesProvider,omitempty"`
	CallHierarchyProvider      any                   `json:"callHierarchyProvider,omitempty"`
	TypeHierarchyProvider      any                   `json:"typeHierarchyProvider,omitempty"`
	DocumentHighlightProvider  any                   `json:"documentHighlightProvider,omitempty"`
	DocumentLinkProvider       *DocumentLinkOptions  `json:"documentLinkProvider,omitempty"`
	DocumentSymbolProvider     any                   `json:"documentSymbolProvider,omitempty"`
	DocumentFormattingProvider any                   `json:"documentFormattingProvider,omitempty"`
	CodeLensProvider           *CodeLensOptions      `json:"codeLensProvider,omitempty"`
	FoldingRangeProvider       any                   `json:"foldingRangeProvider,omitempty"`
	SelectionRangeProvider     any                   `json:"selectionRangeProvider,omitempty"`
	Workspace                  *WorkspaceOptions     `json:"workspace,omitempty"`
	Experimental               LSPAny                `json:"experimental,omitempty"`
}

// ServerInfo represents metadata about the server.
type ServerInfo struct {
	Name    string  `json:"name"`
	Version *string `json:"version,omitempty"`
}

// InitializeResult represents the result of the initialize request.
type InitializeResult struct {
	Capabilities ServerCapabilities `json:"capabilities"`
	ServerInfo   *ServerInfo        `json:"serverInfo,omitempty"`
}

// InitializeErrorCodes represents error codes for initialize error.
type InitializeErrorCodes int

const (
	// InitializeErrorCodeUnknownProtocolVersion indicates if the protocol version provided by the client can't be handled by the server.
	//
	// Deprecated: This initialize error got replaced by client capabilities. There is no version handshake in version 3.0x.
	InitializeErrorCodeUnknownProtocolVersion InitializeErrorCodes = 1
)

// InitializeError represents error data returned from initialize request.
type InitializeError struct {
	// Retry indicates whether the client executes the following retry logic:
	// (1) show the message provided by the ResponseError to the user
	// (2) user selects retry or cancel
	// (3) if user selected retry the initialize method is sent again.
	Retry bool `json:"retry"`
}
