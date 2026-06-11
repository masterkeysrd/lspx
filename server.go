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

		if currState == stateShutdown {
			if req.Method == "exit" {
				// Allow exit
			} else {
				if req.ID != nil {
					return nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "server is shutting down")
				}
				return nil, nil
			}
		} else if currState == stateUninitialized || currState == stateInitializing {
			if req.Method == "exit" {
				// Allow exit
			} else if req.Method == "initialize" {
				// Allow initialize
			} else {
				if req.ID != nil {
					return nil, jsonrpc2.NewError(CodeServerNotInitialized, "server not initialized")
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

		case MethodTextDocumentDidOpen:
			var params DidOpenTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidOpen(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentDidChange:
			var params DidChangeTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				if !client.IsOpened(params.TextDocument.URI) {
					return nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "document is not open")
				}
				_ = client.DidChange(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentDidClose:
			var params DidCloseTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				if !client.IsOpened(params.TextDocument.URI) {
					return nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "document is not open")
				}
				_ = client.DidClose(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentDidSave:
			var params DidSaveTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				if !client.IsOpened(params.TextDocument.URI) {
					return nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "document is not open")
				}
				_ = client.DidSave(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentWillSave:
			var params WillSaveTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				if !client.IsOpened(params.TextDocument.URI) {
					return nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "document is not open")
				}
				_ = client.WillSave(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentWillSaveWaitUntil:
			var params WillSaveTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				if !client.IsOpened(params.TextDocument.URI) {
					return nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "document is not open")
				}
				return client.WillSaveWaitUntil(ctx, &params)
			}
			return nil, nil
		case MethodWorkspaceDidRenameFiles:
			var params RenameFilesParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidRenameFiles(ctx, &params)
			}
			return nil, nil
		case MethodWorkspaceWillRenameFiles:
			var params RenameFilesParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.WillRenameFiles(ctx, &params)
			}
			return nil, nil
		case MethodNotebookDocumentDidOpen:
			var params DidOpenNotebookDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidOpenNotebook(ctx, &params)
			}
			return nil, nil
		case MethodNotebookDocumentDidChange:
			var params DidChangeNotebookDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidChangeNotebook(ctx, &params)
			}
			return nil, nil
		case MethodNotebookDocumentDidSave:
			var params DidSaveNotebookDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidSaveNotebook(ctx, &params)
			}
			return nil, nil
		case MethodNotebookDocumentDidClose:
			var params DidCloseNotebookDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidCloseNotebook(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentHover:
			var params HoverParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Hover(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentCompletion:
			var params CompletionParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Completion(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentDefinition:
			var params DefinitionParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Definition(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentDeclaration:
			var params DeclarationParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Declaration(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentTypeDefinition:
			var params TypeDefinitionParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.TypeDefinition(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentImplementation:
			var params ImplementationParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Implementation(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentReferences:
			var params ReferenceParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.References(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentPrepareCallHierarchy:
			var params CallHierarchyPrepareParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.PrepareCallHierarchy(ctx, &params)
			}
			return nil, nil
		case MethodCallHierarchyIncomingCalls:
			var params CallHierarchyIncomingCallsParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.CallHierarchyIncomingCalls(ctx, &params)
			}
			return nil, nil
		case MethodCallHierarchyOutgoingCalls:
			var params CallHierarchyOutgoingCallsParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.CallHierarchyOutgoingCalls(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentPrepareTypeHierarchy:
			var params TypeHierarchyPrepareParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.PrepareTypeHierarchy(ctx, &params)
			}
			return nil, nil
		case MethodTypeHierarchySupertypes:
			var params TypeHierarchySupertypesParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.TypeHierarchySupertypes(ctx, &params)
			}
			return nil, nil
		case MethodTypeHierarchySubtypes:
			var params TypeHierarchySubtypesParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.TypeHierarchySubtypes(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentDocumentLink:
			var params DocumentLinkParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.DocumentLink(ctx, &params)
			}
			return nil, nil
		case MethodDocumentLinkResolve:
			var params DocumentLink
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.ResolveDocumentLink(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentDocumentHighlight:
			var params DocumentHighlightParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.DocumentHighlight(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentFormatting:
			var params DocumentFormattingParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Formatting(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentCodeLens:
			var params CodeLensParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.CodeLens(ctx, &params)
			}
			return nil, nil
		case MethodCodeLensResolve:
			var params CodeLens
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.ResolveCodeLens(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentFoldingRange:
			var params FoldingRangeParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.FoldingRange(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentSelectionRange:
			var params SelectionRangeParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.SelectionRange(ctx, &params)
			}
			return nil, nil
		case MethodTextDocumentDocumentSymbol:
			var params DocumentSymbolParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.DocumentSymbol(ctx, &params)
			}
			return nil, nil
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
