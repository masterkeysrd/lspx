package lspx

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"sync"

	"github.com/masterkeysrd/lspx/jsonrpc2"
)

type serverState int

const (
	stateUninitialized serverState = iota
	stateInitializing
	stateInitialized
	stateReady
	stateShutdown
)

var osExit = os.Exit

// Server is a multiplexing LSP Server that listens to editor client requests
// (e.g., over stdio) and handles them via a multiplexed Client.
type Server struct {
	client *Client
	conn   *jsonrpc2.Conn
	mu     sync.Mutex
	state  serverState
	trace  TraceValue
}

// NewServer wraps the multiplexed Client in an LSP Server communicating over rwc.
func NewServer(rwc io.ReadWriteCloser, client *Client) *Server {
	s := &Server{
		client: client,
	}

	handler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		s.mu.Lock()
		currState := s.state
		s.mu.Unlock()

		switch currState {
		case stateShutdown:
			if req.Method != MethodExit {
				if req.ID != nil {
					return nil, jsonrpc2.NewError(CodeRequestCancelled, "Server is shutting down")
				}
				return nil, nil
			}
		case stateUninitialized, stateInitializing:
			if req.Method != MethodInitialize && req.Method != MethodShutdown {
				if req.ID != nil {
					return nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "server not initialized")
				}
				return nil, nil
			}
		}

		switch req.Method {
		case MethodInitialize:
			s.mu.Lock()
			if s.state != stateUninitialized {
				s.mu.Unlock()
				return nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "initialize request may only be sent once")
			}
			s.state = stateInitializing
			s.trace = TraceValueOff // default
			var initParams InitializeParams
			if err := json.Unmarshal(req.Params, &initParams); err == nil {
				if initParams.Trace != nil {
					s.trace = *initParams.Trace
				}
			}
			s.mu.Unlock()

			willSaveSupported := false
			if initParams.Capabilities.TextDocument != nil && initParams.Capabilities.TextDocument.Synchronization != nil && initParams.Capabilities.TextDocument.Synchronization.WillSave != nil {
				willSaveSupported = *initParams.Capabilities.TextDocument.Synchronization.WillSave
			}
			willSaveWaitUntilSupported := false
			if initParams.Capabilities.TextDocument != nil && initParams.Capabilities.TextDocument.Synchronization != nil && initParams.Capabilities.TextDocument.Synchronization.WillSaveWaitUntil != nil {
				willSaveWaitUntilSupported = *initParams.Capabilities.TextDocument.Synchronization.WillSaveWaitUntil
			}
			didSaveSupported := false
			if initParams.Capabilities.TextDocument != nil && initParams.Capabilities.TextDocument.Synchronization != nil && initParams.Capabilities.TextDocument.Synchronization.DidSave != nil {
				didSaveSupported = *initParams.Capabilities.TextDocument.Synchronization.DidSave
			}

			textDocumentSync := TextDocumentSyncOptions{
				OpenClose: new(true),
				Change:    new(TextDocumentSyncKindFull), // Full document sync
			}
			if willSaveSupported {
				textDocumentSync.WillSave = new(true)
			}
			if willSaveWaitUntilSupported {
				textDocumentSync.WillSaveWaitUntil = new(true)
			}
			if didSaveSupported {
				textDocumentSync.Save = &TextDocumentSyncOptionsSave{Bool: new(true)}
			}

			caps := ServerCapabilities{
				TextDocumentSync:           &ServerCapabilitiesTextDocumentSync{TextDocumentSyncOptions: &textDocumentSync},
				CompletionProvider:         &CompletionOptions{ResolveProvider: new(false)},
				HoverProvider:              &ServerCapabilitiesHoverProvider{Bool: new(true)},
				DeclarationProvider:        &ServerCapabilitiesDeclarationProvider{Bool: new(true)},
				DefinitionProvider:         &ServerCapabilitiesDefinitionProvider{Bool: new(true)},
				TypeDefinitionProvider:     &ServerCapabilitiesTypeDefinitionProvider{Bool: new(true)},
				ImplementationProvider:     &ServerCapabilitiesImplementationProvider{Bool: new(true)},
				ReferencesProvider:         &ServerCapabilitiesReferencesProvider{Bool: new(true)},
				CallHierarchyProvider:      &ServerCapabilitiesCallHierarchyProvider{Bool: new(true)},
				TypeHierarchyProvider:      &ServerCapabilitiesTypeHierarchyProvider{Bool: new(true)},
				DocumentHighlightProvider:  &ServerCapabilitiesDocumentHighlightProvider{Bool: new(true)},
				DocumentLinkProvider:       &DocumentLinkOptions{ResolveProvider: new(true)},
				DocumentSymbolProvider:     &ServerCapabilitiesDocumentSymbolProvider{Bool: new(true)},
				DocumentFormattingProvider: &ServerCapabilitiesDocumentFormattingProvider{Bool: new(true)},
				CodeLensProvider:           &CodeLensOptions{ResolveProvider: new(true)},
				FoldingRangeProvider:       &ServerCapabilitiesFoldingRangeProvider{Bool: new(true)},
				SelectionRangeProvider:     &ServerCapabilitiesSelectionRangeProvider{Bool: new(true)},
			}

			if initParams.Capabilities.NotebookDocument != nil {
				var cells []NotebookCellLanguage
				seenLangs := make(map[string]bool)
				for _, srv := range s.client.opts.Servers {
					for _, ft := range srv.FileTypes {
						if !seenLangs[ft] {
							seenLangs[ft] = true
							cells = append(cells, NotebookCellLanguage{Language: ft})
						}
					}
				}
				var notebookWildcard = "*"
				caps.NotebookDocumentSync = &ServerCapabilitiesNotebookDocumentSync{
					NotebookDocumentSyncOptions: &NotebookDocumentSyncOptions{
						NotebookSelector: []NotebookDocumentSyncOptionsNotebookSelectorItem{
							{
								NotebookDocumentFilterWithNotebook: &NotebookDocumentFilterWithNotebook{
									Notebook: NotebookDocumentFilterWithNotebookNotebook{String: &notebookWildcard},
									Cells:    cells,
								},
							},
						},
						Save: new(true),
					},
				}
			}

			res := InitializeResult{
				Capabilities: caps,
				ServerInfo: &ServerInfo{
					Name:    "lspx-proxy",
					Version: new("1.0.0"),
				},
			}

			s.mu.Lock()
			s.state = stateInitialized
			s.mu.Unlock()
			return res, nil

		case MethodInitialized:
			s.mu.Lock()
			if s.state == stateInitialized {
				s.state = stateReady
			}
			s.mu.Unlock()
			return nil, nil

		case MethodSetTrace:
			var setParams struct {
				Value TraceValue `json:"value"`
			}
			if err := json.Unmarshal(req.Params, &setParams); err == nil {
				s.mu.Lock()
				s.trace = setParams.Value
				s.mu.Unlock()

				s.client.SetTrace(ctx, setParams.Value)
			}
			return nil, nil

		case MethodWorkspaceDidChangeConfiguration:
			var params DidChangeConfigurationParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = s.client.DidChangeConfiguration(ctx, &params)
			}
			return nil, nil

		case MethodShutdown:
			s.mu.Lock()
			s.state = stateShutdown
			s.mu.Unlock()
			return nil, nil

		case MethodExit:
			_ = client.Close()
			s.mu.Lock()
			conn := s.conn
			shutdownReceived := s.state == stateShutdown
			s.mu.Unlock()

			if conn != nil {
				_ = conn.Close()
			}

			if shutdownReceived {
				osExit(0)
			} else {
				osExit(1)
			}
			return nil, nil
		}

		if res, err, handled := s.routeRequest(ctx, req); handled {
			return res, err
		}
		if req.ID != nil {
			return nil, jsonrpc2.NewError(jsonrpc2.MethodNotFound, "method not found")
		}
		return nil, nil
	})

	lspRWC := &lspConn{
		r:      &lspReader{br: bufio.NewReader(rwc)},
		w:      &lspWriter{w: rwc},
		closer: rwc.Close,
	}

	s.conn = jsonrpc2.NewConn(lspRWC, handler)

	// Catch-all notification forwarder: passes all server notifications
	// (e.g. diagnostics) from the backend servers back to the editor client.
	client.OnAnyNotification(func(method string, params json.RawMessage) {
		s.mu.Lock()
		state := s.state
		conn := s.conn
		s.mu.Unlock()

		if conn == nil {
			return
		}

		switch state {
		case stateInitialized, stateReady:
			if method == "$/logTrace" {
				s.mu.Lock()
				traceVal := s.trace
				s.mu.Unlock()

				if traceVal == TraceValueOff || traceVal == "" {
					return
				}
				if traceVal == TraceValueMessages {
					var clean struct {
						Message string `json:"message"`
					}
					if err := json.Unmarshal(params, &clean); err == nil {
						_ = conn.Notify(context.Background(), method, clean)
					}
					return
				}
				_ = conn.Notify(context.Background(), method, cleanParams(params))
				return
			}
			_ = conn.Notify(context.Background(), method, cleanParams(params))
		case stateInitializing:
			// Allowed during initialization
			if method == "window/showMessage" ||
				method == "window/logMessage" ||
				method == "telemetry/event" ||
				method == "window/showMessageRequest" ||
				method == "$/progress" {
				_ = conn.Notify(context.Background(), method, cleanParams(params))
			}
		}
	})

	// Catch-all request forwarder: passes all server requests (like registerCapability)
	// from the backend servers back to the editor client.
	client.OnAnyRequest(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		s.mu.Lock()
		state := s.state
		conn := s.conn
		s.mu.Unlock()

		if conn == nil {
			return nil, jsonrpc2.NewError(jsonrpc2.InternalError, "connection not established")
		}

		if state == stateInitializing {
			if method != "window/showMessageRequest" {
				return nil, jsonrpc2.NewError(CodeServerNotInitialized, "server not initialized")
			}
		} else if state != stateInitialized && state != stateReady {
			return nil, jsonrpc2.NewError(CodeServerNotInitialized, "server not initialized")
		}

		resp, err := conn.Call(ctx, method, cleanParams(params))
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		return resp.Result, nil
	})

	return s
}

// Serve runs the server connection loop, blocking until the connection is closed.
func (s *Server) Serve(ctx context.Context) error {
	return s.conn.Serve(ctx)
}

// Close closes the server connection.
func (s *Server) Close() error {
	return s.conn.Close()
}

func cleanParams(params json.RawMessage) any {
	if len(params) == 0 || string(params) == "null" {
		return nil
	}
	return params
}
