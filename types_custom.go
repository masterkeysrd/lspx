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

// ServerConfig configures a language server managed by the multiplexer.
type ServerConfig struct {
	Name          string            `json:"name" toml:"name"`
	Command       []string          `json:"command" toml:"command"`
	FileTypes     []string          `json:"filetypes" toml:"filetypes"`
	Env           map[string]string `json:"env" toml:"env"`
	Capabilities  []Capability      `json:"capabilities" toml:"capabilities"`
	ShareSessions bool              `json:"share_sessions" toml:"share_sessions"`
	// InitializationOptions are raw user-provided options forwarded as
	// initializationOptions in the LSP initialize request. For example,
	// gopls settings like staticcheck, directoryFilters, and analyses.
	InitializationOptions any `json:"initialization_options,omitempty" toml:"initialization_options,omitempty"`
}

// AggregateOptions defines result aggregation rules.
type AggregateOptions struct {
	Diagnostics bool `json:"diagnostics" toml:"diagnostics"`
	Completions bool `json:"completions" toml:"completions"`
	References  bool `json:"references" toml:"references"`
}

type DocumentURI = string

// ClientOptions specifies options for NewClient.
type ClientOptions struct {
	Servers   []ServerConfig   `json:"servers"`
	Aggregate AggregateOptions `json:"aggregate"`
	RootURI   DocumentURI      `json:"rootUri"`

	// TestHook allows unit tests to supply an in-process mock connection
	// instead of executing a subprocess.
	TestHook func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error)
}
