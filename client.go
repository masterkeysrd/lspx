package lspx

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/masterkeysrd/lspx/jsonrpc2"
)

type serverInstance struct {
	config ServerConfig
	cmd    *exec.Cmd
	conn   *jsonrpc2.Conn
	rwc    io.ReadWriteCloser
}

// Client is a multiplexing LSP client.
type Client struct {
	opts ClientOptions

	mu                     sync.Mutex
	servers                []*serverInstance
	openedFiles            map[string]string // maps URI -> LanguageID
	notificationHandlers   map[string]reflect.Value
	requestHandlers        map[string]jsonrpc2.Handler
	anyNotificationHandler func(method string, params json.RawMessage)
	anyRequestHandler      func(ctx context.Context, method string, params json.RawMessage) (any, error)
	diagnosticsCache       map[DocumentURI]map[string][]Diagnostic
}

func NewClient(ctx context.Context, opts ClientOptions) (*Client, error) {
	client := &Client{
		opts:                 opts,
		openedFiles:          make(map[string]string),
		notificationHandlers: make(map[string]reflect.Value),
		requestHandlers:      make(map[string]jsonrpc2.Handler),
		diagnosticsCache:     make(map[DocumentURI]map[string][]Diagnostic),
	}

	for _, sc := range opts.Servers {
		var rwc io.ReadWriteCloser
		var cmd *exec.Cmd

		if opts.TestHook != nil {
			var err error
			rawConn, err := opts.TestHook(ctx, sc)
			if err != nil {
				client.Close()
				return nil, fmt.Errorf("testhook failed for %s: %w", sc.Name, err)
			}
			rwc = &lspConn{
				r:      &lspReader{br: bufio.NewReader(rawConn)},
				w:      &lspWriter{w: rawConn},
				closer: rawConn.Close,
			}
		} else {
			if len(sc.Command) == 0 {
				client.Close()
				return nil, fmt.Errorf("empty command for server %s", sc.Name)
			}

			cmd = exec.CommandContext(ctx, sc.Command[0], sc.Command[1:]...)
			if len(sc.Env) > 0 {
				cmd.Env = os.Environ()
				for k, v := range sc.Env {
					cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
				}
			}

			stdin, err := cmd.StdinPipe()
			if err != nil {
				client.Close()
				return nil, fmt.Errorf("stdin pipe for %s: %w", sc.Name, err)
			}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				client.Close()
				return nil, fmt.Errorf("stdout pipe for %s: %w", sc.Name, err)
			}

			if err := cmd.Start(); err != nil {
				client.Close()
				return nil, fmt.Errorf("failed to start server %s: %w", sc.Name, err)
			}

			rwc = &lspConn{
				r: &lspReader{br: bufio.NewReader(stdout)},
				w: &lspWriter{w: stdin},
				closer: func() error {
					_ = stdin.Close()
					_ = stdout.Close()
					return cmd.Process.Kill()
				},
			}
		}

		serverHandler := jsonrpc2.HandlerFunc(func(hCtx context.Context, req *jsonrpc2.Request) (any, error) {
			if req.IsNotification() {
				client.handleNotification(sc.Name, req.Method, req.Params)
				return nil, nil
			}
			return client.handleRequest(hCtx, req.Method, req.Params)
		})

		conn := jsonrpc2.NewConn(rwc, serverHandler)
		conn.Go(ctx)

		inst := &serverInstance{
			config: sc,
			cmd:    cmd,
			conn:   conn,
			rwc:    rwc,
		}
		client.servers = append(client.servers, inst)

		var textDocCaps TextDocumentClientCapabilities

		if hasCapability(sc, CapabilityCompletions) {
			textDocCaps.Completion = &CompletionClientCapabilities{
				CompletionItem: &struct {
					SnippetSupport bool `json:"snippetSupport,omitempty"`
				}{SnippetSupport: true},
			}
		}

		if hasCapability(sc, CapabilityHover) {
			textDocCaps.Hover = &HoverClientCapabilities{
				DynamicRegistration: new(true),
				ContentFormat:       []MarkupKind{MarkupKindMarkdown, MarkupKindPlainText},
			}
		}

		if hasCapability(sc, CapabilityDeclaration) {
			textDocCaps.Declaration = &DeclarationClientCapabilities{
				DynamicRegistration: new(true),
				LinkSupport:         new(true),
			}
		}

		if hasCapability(sc, CapabilityDefinition) {
			textDocCaps.Definition = &DefinitionClientCapabilities{
				DynamicRegistration: new(true),
				LinkSupport:         new(true),
			}
		}

		if hasCapability(sc, CapabilityTypeDefinition) {
			textDocCaps.TypeDefinition = &TypeDefinitionClientCapabilities{
				DynamicRegistration: new(true),
				LinkSupport:         new(true),
			}
		}

		if hasCapability(sc, CapabilityImplementation) {
			textDocCaps.Implementation = &ImplementationClientCapabilities{
				DynamicRegistration: new(true),
				LinkSupport:         new(true),
			}
		}

		if hasCapability(sc, CapabilityReferences) {
			textDocCaps.References = &ReferenceClientCapabilities{
				DynamicRegistration: new(true),
			}
		}

		if hasCapability(sc, CapabilityDocumentHighlight) {
			textDocCaps.DocumentHighlight = &DocumentHighlightClientCapabilities{
				DynamicRegistration: new(true),
			}
		}

		if hasCapability(sc, CapabilityCodeLens) {
			textDocCaps.CodeLens = &CodeLensClientCapabilities{
				DynamicRegistration: new(true),
				ResolveSupport: &ClientCodeLensResolveOptions{
					Properties: []string{"command"},
				},
			}
		}

		if hasCapability(sc, CapabilityDocumentLink) {
			textDocCaps.DocumentLink = &DocumentLinkClientCapabilities{
				DynamicRegistration: new(true),
				TooltipSupport:      new(true),
			}
		}

		if hasCapability(sc, CapabilityDocumentSymbol) {
			textDocCaps.DocumentSymbol = &DocumentSymbolClientCapabilities{
				DynamicRegistration:               new(true),
				HierarchicalDocumentSymbolSupport: new(true),
				LabelSupport:                      new(true),
				SymbolKind: &ClientSymbolKindOptions{
					ValueSet: []SymbolKind{
						SymbolKindFile, SymbolKindModule, SymbolKindNamespace, SymbolKindPackage,
						SymbolKindClass, SymbolKindMethod, SymbolKindProperty, SymbolKindField,
						SymbolKindConstructor, SymbolKindEnum, SymbolKindInterface, SymbolKindFunction,
						SymbolKindVariable, SymbolKindConstant, SymbolKindString, SymbolKindNumber,
						SymbolKindBoolean, SymbolKindArray, SymbolKindObject, SymbolKindKey,
						SymbolKindNull, SymbolKindEnumMember, SymbolKindStruct, SymbolKindEvent,
						SymbolKindOperator, SymbolKindTypeParameter,
					},
				},
				TagSupport: &ClientSymbolTagOptions{
					ValueSet: []SymbolTag{SymbolTagDeprecated},
				},
			}
		}

		if hasCapability(sc, CapabilityFoldingRange) {
			textDocCaps.FoldingRange = &FoldingRangeClientCapabilities{
				DynamicRegistration: new(true),
			}
		}

		if hasCapability(sc, CapabilitySelectionRange) {
			textDocCaps.SelectionRange = &SelectionRangeClientCapabilities{
				DynamicRegistration: new(true),
			}
		}

		if hasCapability(sc, CapabilityCallHierarchy) {
			textDocCaps.CallHierarchy = &CallHierarchyClientCapabilities{
				DynamicRegistration: new(true),
			}
		}

		if hasCapability(sc, CapabilityTypeHierarchy) {
			textDocCaps.TypeHierarchy = &TypeHierarchyClientCapabilities{
				DynamicRegistration: new(true),
			}
		}

		var workspaceCaps *WorkspaceClientCapabilities
		if hasCapability(sc, CapabilityCodeLens) || hasCapability(sc, CapabilityFoldingRange) {
			workspaceCaps = &WorkspaceClientCapabilities{}
			if hasCapability(sc, CapabilityCodeLens) {
				workspaceCaps.CodeLens = &CodeLensWorkspaceClientCapabilities{
					RefreshSupport: new(true),
				}
			}
			if hasCapability(sc, CapabilityFoldingRange) {
				workspaceCaps.FoldingRange = &FoldingRangeWorkspaceClientCapabilities{
					RefreshSupport: new(true),
				}
			}
		}

		var pid = os.Getpid()
		initParams := InitializeParams{
			ProcessID: &pid,
			RootURI:   &opts.RootURI,
			Capabilities: ClientCapabilities{
				Workspace:    workspaceCaps,
				TextDocument: &textDocCaps,
			},
		}

		resp, err := conn.Call(ctx, MethodInitialize, initParams)
		if err != nil {
			client.Close()
			return nil, fmt.Errorf("initialize request to %s: %w", sc.Name, err)
		}
		if resp.IsError() {
			client.Close()
			return nil, fmt.Errorf("initialize response from %s: %v", sc.Name, resp.Error)
		}

		if err := conn.Notify(ctx, MethodInitialized, map[string]any{}); err != nil {
			client.Close()
			return nil, fmt.Errorf("initialized notification to %s: %w", sc.Name, err)
		}
	}

	return client, nil
}

// Close shuts down all connections and terminates the subprocesses.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var firstErr error
	for _, inst := range c.servers {
		if err := inst.conn.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		_ = inst.rwc.Close()
		if inst.cmd != nil {
			_ = inst.cmd.Wait()
		}
	}
	c.servers = nil
	return firstErr
}

// Initialize is a no-op implementation of the core API lifecycle (servers are initialized on NewClient).
func (c *Client) Initialize(ctx context.Context) error {
	return nil
}

// DidOpen registers the text document URI with its language ID and notifies matching servers.
func (c *Client) DidOpen(ctx context.Context, params *DidOpenTextDocumentParams) error {
	c.mu.Lock()
	c.openedFiles[params.TextDocument.URI] = params.TextDocument.LanguageID
	c.mu.Unlock()

	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodTextDocumentDidOpen, params)
	}
	return nil
}

// DidChange notifies matching servers of content changes.
func (c *Client) DidChange(ctx context.Context, params *DidChangeTextDocumentParams) error {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodTextDocumentDidChange, params)
	}
	return nil
}

// DidClose notifies matching servers of document closure.
func (c *Client) DidClose(ctx context.Context, params *DidCloseTextDocumentParams) error {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodTextDocumentDidClose, params)
	}

	c.mu.Lock()
	delete(c.openedFiles, params.TextDocument.URI)
	c.mu.Unlock()
	return nil
}

// WillSave notifies matching servers that a text document will be saved.
func (c *Client) WillSave(ctx context.Context, params *WillSaveTextDocumentParams) error {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodTextDocumentWillSave, params)
	}
	return nil
}

// DidSave notifies matching servers that a text document was saved.
func (c *Client) DidSave(ctx context.Context, params *DidSaveTextDocumentParams) error {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodTextDocumentDidSave, params)
	}
	return nil
}

// WillSaveWaitUntil requests text edits from matching servers before saving.
func (c *Client) WillSaveWaitUntil(ctx context.Context, params *WillSaveTextDocumentParams) ([]TextEdit, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		resp, err := inst.conn.Call(ctx, MethodTextDocumentWillSaveWaitUntil, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var edits []TextEdit
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &edits); err != nil {
				return nil, err
			}
		}
		return edits, nil
	}
	return nil, nil
}

// DidRenameFiles notifies matching servers of document rename operations.
func (c *Client) DidRenameFiles(ctx context.Context, params *RenameFilesParams) error {
	servers := c.routeServersForRename(params)
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodWorkspaceDidRenameFiles, params)
	}
	return nil
}

// WillRenameFiles requests workspace edits for document rename operations.
func (c *Client) WillRenameFiles(ctx context.Context, params *RenameFilesParams) (*WorkspaceEdit, error) {
	servers := c.routeServersForRename(params)
	var merged WorkspaceEdit
	for _, inst := range servers {
		resp, err := inst.conn.Call(ctx, MethodWorkspaceWillRenameFiles, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var edit WorkspaceEdit
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &edit); err != nil {
				return nil, err
			}
			mergeWorkspaceEdits(&merged, &edit)
		}
	}
	return &merged, nil
}

func (c *Client) routeServersForRename(params *RenameFilesParams) []*serverInstance {
	var matched []*serverInstance
	seen := make(map[*serverInstance]bool)
	for _, f := range params.Files {
		servers := c.routeServers(f.OldURI)
		servers = append(servers, c.routeServers(f.NewURI)...)
		for _, s := range servers {
			if !seen[s] {
				seen[s] = true
				matched = append(matched, s)
			}
		}
	}
	return matched
}

func mergeWorkspaceEdits(target, src *WorkspaceEdit) {
	if src == nil {
		return
	}
	if src.Changes != nil {
		if target.Changes == nil {
			target.Changes = make(map[DocumentURI][]TextEdit)
		}
		for uri, edits := range src.Changes {
			target.Changes[uri] = append(target.Changes[uri], edits...)
		}
	}
	if src.DocumentChanges != nil {
		target.DocumentChanges = append(target.DocumentChanges, src.DocumentChanges...)
	}
	if src.ChangeAnnotations != nil {
		if target.ChangeAnnotations == nil {
			target.ChangeAnnotations = make(map[ChangeAnnotationIdentifier]ChangeAnnotation)
		}
		maps.Copy(target.ChangeAnnotations, src.ChangeAnnotations)
	}
}

// DidOpenNotebook registers cell documents and notifies matching backend servers.
func (c *Client) DidOpenNotebook(ctx context.Context, params *DidOpenNotebookDocumentParams) error {
	c.mu.Lock()
	for _, cellDoc := range params.CellTextDocuments {
		c.openedFiles[cellDoc.URI] = cellDoc.LanguageID
	}
	c.mu.Unlock()

	servers := c.routeServersForNotebook(params.NotebookDocument.Cells, params.CellTextDocuments)
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodNotebookDocumentDidOpen, params)
	}
	return nil
}

// DidChangeNotebook updates registered cell documents and notifies matching backend servers.
func (c *Client) DidChangeNotebook(ctx context.Context, params *DidChangeNotebookDocumentParams) error {
	c.mu.Lock()
	if params.Change.Cells != nil && params.Change.Cells.Structure != nil {
		for _, cellDoc := range params.Change.Cells.Structure.DidOpen {
			c.openedFiles[cellDoc.URI] = cellDoc.LanguageID
		}
		for _, cellDoc := range params.Change.Cells.Structure.DidClose {
			delete(c.openedFiles, cellDoc.URI)
		}
	}
	c.mu.Unlock()

	var cells []NotebookCell
	var textDocs []TextDocumentItem
	if params.Change.Cells != nil {
		cells = params.Change.Cells.Data
		if params.Change.Cells.Structure != nil {
			textDocs = params.Change.Cells.Structure.DidOpen
			cells = append(cells, params.Change.Cells.Structure.Array.Cells...)
		}
		for _, tc := range params.Change.Cells.TextContent {
			textDocs = append(textDocs, TextDocumentItem{URI: tc.Document.URI})
		}
	}

	servers := c.routeServersForNotebook(cells, textDocs)
	if len(servers) == 0 {
		servers = c.routeServersForOpenNotebookCells()
	}
	if len(servers) == 0 {
		servers = c.routeServers(params.NotebookDocument.URI)
	}

	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodNotebookDocumentDidChange, params)
	}
	return nil
}

// DidSaveNotebook notifies matching servers that a notebook document was saved.
func (c *Client) DidSaveNotebook(ctx context.Context, params *DidSaveNotebookDocumentParams) error {
	servers := c.routeServersForOpenNotebookCells()
	if len(servers) == 0 {
		servers = c.routeServers(params.NotebookDocument.URI)
	}
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodNotebookDocumentDidSave, params)
	}
	return nil
}

// DidCloseNotebook removes registered cell documents and notifies matching backend servers.
func (c *Client) DidCloseNotebook(ctx context.Context, params *DidCloseNotebookDocumentParams) error {
	c.mu.Lock()
	for _, cellDoc := range params.CellTextDocuments {
		delete(c.openedFiles, cellDoc.URI)
	}
	c.mu.Unlock()

	var cells []NotebookCell
	var textDocs []TextDocumentItem
	for _, doc := range params.CellTextDocuments {
		textDocs = append(textDocs, TextDocumentItem{URI: doc.URI})
	}

	servers := c.routeServersForNotebook(cells, textDocs)
	if len(servers) == 0 {
		servers = c.routeServersForOpenNotebookCells()
	}
	if len(servers) == 0 {
		servers = c.routeServers(params.NotebookDocument.URI)
	}

	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodNotebookDocumentDidClose, params)
	}
	return nil
}

func (c *Client) routeServersForNotebook(cells []NotebookCell, textDocs []TextDocumentItem) []*serverInstance {
	var matched []*serverInstance
	seen := make(map[*serverInstance]bool)

	addServers := func(uri, langID string) {
		if langID != "" {
			for _, inst := range c.servers {
				if slices.Contains(inst.config.FileTypes, langID) {
					if !seen[inst] {
						seen[inst] = true
						matched = append(matched, inst)
					}
				}
			}
			return
		}
		servers := c.routeServers(uri)
		for _, s := range servers {
			if !seen[s] {
				seen[s] = true
				matched = append(matched, s)
			}
		}
	}

	for _, doc := range textDocs {
		addServers(doc.URI, doc.LanguageID)
	}
	for _, cell := range cells {
		addServers(cell.Document, "")
	}

	return matched
}

func (c *Client) routeServersForOpenNotebookCells() []*serverInstance {
	c.mu.Lock()
	defer c.mu.Unlock()
	var matched []*serverInstance
	seen := make(map[*serverInstance]bool)
	for _, langID := range c.openedFiles {
		for _, inst := range c.servers {
			if slices.Contains(inst.config.FileTypes, langID) {
				if !seen[inst] {
					seen[inst] = true
					matched = append(matched, inst)
				}
			}
		}
	}
	return matched
}

// IsOpened checks if a text document with the given URI is currently open (managed by the client).
func (c *Client) IsOpened(uri string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.openedFiles[uri]
	return ok
}

// Hover returns hover documentation from the first matching server.
func (c *Client) Hover(ctx context.Context, params *HoverParams) (*Hover, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityHover) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentHover, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var h Hover
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &h); err != nil {
				return nil, fmt.Errorf("unmarshal hover result: %w", err)
			}
			return &h, nil
		}
	}
	return nil, fmt.Errorf("no matching server found or returned hover")
}

// Completion returns aggregated or first-matching completions based on AggregateOptions.
func (c *Client) Completion(ctx context.Context, params *CompletionParams) (*CompletionList, error) {
	servers := c.routeServers(params.TextDocument.URI)
	var mergedItems []CompletionItem
	var isIncomplete bool

	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityCompletions) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentCompletion, params)
		if err != nil {
			continue
		}
		if resp.IsError() {
			continue
		}
		items, incomplete, err := parseCompletionResult(resp.Result)
		if err != nil {
			continue
		}
		mergedItems = append(mergedItems, items...)
		if incomplete {
			isIncomplete = true
		}

		if !c.opts.Aggregate.Completions {
			return &CompletionList{
				IsIncomplete: isIncomplete,
				Items:        mergedItems,
			}, nil
		}
	}

	return &CompletionList{
		IsIncomplete: isIncomplete,
		Items:        mergedItems,
	}, nil
}

// Definition returns locations or location links from the first matching server.
func (c *Client) Definition(ctx context.Context, params *DefinitionParams) (any, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityDefinition) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentDefinition, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		return parseLocationsOrLinks(resp.Result)
	}
	return nil, fmt.Errorf("no matching server found")
}

// Declaration returns locations or location links from the first matching server.
func (c *Client) Declaration(ctx context.Context, params *DeclarationParams) (any, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityDeclaration) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentDeclaration, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		return parseLocationsOrLinks(resp.Result)
	}
	return nil, fmt.Errorf("no matching server found")
}

// TypeDefinition returns locations or location links from the first matching server.
func (c *Client) TypeDefinition(ctx context.Context, params *TypeDefinitionParams) (any, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityTypeDefinition) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentTypeDefinition, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		return parseLocationsOrLinks(resp.Result)
	}
	return nil, fmt.Errorf("no matching server found")
}

// Implementation returns locations or location links from the first matching server.
func (c *Client) Implementation(ctx context.Context, params *ImplementationParams) (any, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityImplementation) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentImplementation, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		return parseLocationsOrLinks(resp.Result)
	}
	return nil, fmt.Errorf("no matching server found")
}

// References returns locations aggregated from all matching servers.
func (c *Client) References(ctx context.Context, params *ReferenceParams) ([]Location, error) {
	servers := c.routeServers(params.TextDocument.URI)
	var merged []Location

	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityReferences) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentReferences, params)
		if err != nil {
			if !c.opts.Aggregate.References {
				return nil, err
			}
			continue
		}
		if resp.IsError() {
			if !c.opts.Aggregate.References {
				return nil, resp.Error
			}
			continue
		}
		locs, err := parseLocations(resp.Result)
		if err != nil {
			continue
		}
		merged = append(merged, locs...)

		if !c.opts.Aggregate.References {
			return merged, nil
		}
	}
	return merged, nil
}

// PrepareCallHierarchy returns call hierarchy items from the first matching server.
func (c *Client) PrepareCallHierarchy(ctx context.Context, params *CallHierarchyPrepareParams) ([]CallHierarchyItem, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityCallHierarchy) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentPrepareCallHierarchy, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var items []CallHierarchyItem
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &items); err != nil {
				return nil, err
			}
		}
		return items, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// IncomingCalls returns incoming calls for a given call hierarchy item.
func (c *Client) IncomingCalls(ctx context.Context, params *CallHierarchyIncomingCallsParams) ([]CallHierarchyIncomingCall, error) {
	servers := c.routeServers(params.Item.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityCallHierarchy) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodCallHierarchyIncomingCalls, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var calls []CallHierarchyIncomingCall
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &calls); err != nil {
				return nil, err
			}
		}
		return calls, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// OutgoingCalls returns outgoing calls for a given call hierarchy item.
func (c *Client) OutgoingCalls(ctx context.Context, params *CallHierarchyOutgoingCallsParams) ([]CallHierarchyOutgoingCall, error) {
	servers := c.routeServers(params.Item.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityCallHierarchy) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodCallHierarchyOutgoingCalls, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var calls []CallHierarchyOutgoingCall
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &calls); err != nil {
				return nil, err
			}
		}
		return calls, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// PrepareTypeHierarchy prepares a type hierarchy for a given text document position.
func (c *Client) PrepareTypeHierarchy(ctx context.Context, params *TypeHierarchyPrepareParams) ([]TypeHierarchyItem, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityTypeHierarchy) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentPrepareTypeHierarchy, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var items []TypeHierarchyItem
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &items); err != nil {
				return nil, err
			}
		}
		return items, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// Supertypes resolves supertypes for a given type hierarchy item.
func (c *Client) Supertypes(ctx context.Context, params *TypeHierarchySupertypesParams) ([]TypeHierarchyItem, error) {
	servers := c.routeServers(params.Item.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityTypeHierarchy) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTypeHierarchySupertypes, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var items []TypeHierarchyItem
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &items); err != nil {
				return nil, err
			}
		}
		return items, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// Subtypes resolves subtypes for a given type hierarchy item.
func (c *Client) Subtypes(ctx context.Context, params *TypeHierarchySubtypesParams) ([]TypeHierarchyItem, error) {
	servers := c.routeServers(params.Item.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityTypeHierarchy) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTypeHierarchySubtypes, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var items []TypeHierarchyItem
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &items); err != nil {
				return nil, err
			}
		}
		return items, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// DocumentHighlight returns document highlights for a given text document position.
func (c *Client) DocumentHighlight(ctx context.Context, params *DocumentHighlightParams) ([]DocumentHighlight, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityDocumentHighlight) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentDocumentHighlight, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var highlights []DocumentHighlight
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &highlights); err != nil {
				return nil, err
			}
		}
		return highlights, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// DocumentLink returns document links from the first matching server.
func (c *Client) DocumentLink(ctx context.Context, params *DocumentLinkParams) ([]DocumentLink, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityDocumentLink) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentDocumentLink, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var links []DocumentLink
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &links); err != nil {
				return nil, err
			}
			for i := range links {
				c.wrapDocumentLink(&links[i], inst.config.Name)
			}
		}
		return links, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// ResolveDocumentLink resolves the target of a given document link.
func (c *Client) ResolveDocumentLink(ctx context.Context, link *DocumentLink) (*DocumentLink, error) {
	linkCopy := *link
	srvName := c.unwrapDocumentLink(&linkCopy)

	var targetInst *serverInstance
	if srvName != "" {
		c.mu.Lock()
		for _, inst := range c.servers {
			if inst.config.Name == srvName {
				targetInst = inst
				break
			}
		}
		c.mu.Unlock()
	}

	// Fallback to first server supporting CapabilityDocumentLink if not found
	if targetInst == nil {
		c.mu.Lock()
		for _, inst := range c.servers {
			if hasCapability(inst.config, CapabilityDocumentLink) {
				targetInst = inst
				srvName = inst.config.Name
				break
			}
		}
		c.mu.Unlock()
	}

	if targetInst == nil {
		return nil, fmt.Errorf("no matching server found to resolve document link")
	}

	resp, err := targetInst.conn.Call(ctx, MethodDocumentLinkResolve, &linkCopy)
	if err != nil {
		return nil, err
	}
	if resp.IsError() {
		return nil, resp.Error
	}

	var resolved DocumentLink
	if err := json.Unmarshal(resp.Result, &resolved); err != nil {
		return nil, err
	}

	c.wrapDocumentLink(&resolved, srvName)
	return &resolved, nil
}

func (c *Client) wrapDocumentLink(link *DocumentLink, srvName string) {
	link.Data = map[string]any{
		"lspx_server": srvName,
		"lspx_data":   link.Data,
	}
}

func (c *Client) unwrapDocumentLink(link *DocumentLink) string {
	if link.Data == nil {
		return ""
	}
	m, ok := link.Data.(map[string]any)
	if !ok {
		return ""
	}
	srvVal, ok := m["lspx_server"]
	if !ok {
		return ""
	}
	srvName, ok := srvVal.(string)
	if !ok {
		return ""
	}
	link.Data = m["lspx_data"]
	return srvName
}

// Formatting returns text edits from the first matching server.
func (c *Client) Formatting(ctx context.Context, params *DocumentFormattingParams) ([]TextEdit, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		resp, err := inst.conn.Call(ctx, MethodTextDocumentFormatting, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var edits []TextEdit
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &edits); err != nil {
				return nil, err
			}
		}
		return edits, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// CodeLens returns code lenses for the given text document from the first matching server.
func (c *Client) CodeLens(ctx context.Context, params *CodeLensParams) ([]CodeLens, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityCodeLens) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentCodeLens, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var lenses []CodeLens
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &lenses); err != nil {
				return nil, err
			}
			for i := range lenses {
				c.wrapCodeLens(&lenses[i], inst.config.Name)
			}
		}
		return lenses, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// ResolveCodeLens resolves the command of a given code lens item.
func (c *Client) ResolveCodeLens(ctx context.Context, lens *CodeLens) (*CodeLens, error) {
	lensCopy := *lens
	srvName := c.unwrapCodeLens(&lensCopy)

	var targetInst *serverInstance
	if srvName != "" {
		c.mu.Lock()
		for _, inst := range c.servers {
			if inst.config.Name == srvName {
				targetInst = inst
				break
			}
		}
		c.mu.Unlock()
	}

	// Fallback to first server supporting CapabilityCodeLens if not found
	if targetInst == nil {
		c.mu.Lock()
		for _, inst := range c.servers {
			if hasCapability(inst.config, CapabilityCodeLens) {
				targetInst = inst
				srvName = inst.config.Name
				break
			}
		}
		c.mu.Unlock()
	}

	if targetInst == nil {
		return nil, fmt.Errorf("no matching server found to resolve code lens")
	}

	resp, err := targetInst.conn.Call(ctx, MethodCodeLensResolve, &lensCopy)
	if err != nil {
		return nil, err
	}
	if resp.IsError() {
		return nil, resp.Error
	}

	var resolved CodeLens
	if err := json.Unmarshal(resp.Result, &resolved); err != nil {
		return nil, err
	}

	c.wrapCodeLens(&resolved, srvName)
	return &resolved, nil
}

func (c *Client) wrapCodeLens(lens *CodeLens, srvName string) {
	lens.Data = map[string]any{
		"lspx_server": srvName,
		"lspx_data":   lens.Data,
	}
}

func (c *Client) unwrapCodeLens(lens *CodeLens) string {
	if lens.Data == nil {
		return ""
	}
	m, ok := lens.Data.(map[string]any)
	if !ok {
		return ""
	}
	srvVal, ok := m["lspx_server"]
	if !ok {
		return ""
	}
	srvName, ok := srvVal.(string)
	if !ok {
		return ""
	}
	lens.Data = m["lspx_data"]
	return srvName
}

// FoldingRange returns folding ranges for the given text document from the first matching server.
func (c *Client) FoldingRange(ctx context.Context, params *FoldingRangeParams) ([]FoldingRange, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityFoldingRange) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentFoldingRange, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var ranges []FoldingRange
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &ranges); err != nil {
				return nil, err
			}
		}
		return ranges, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// SelectionRange returns suggested selection ranges at an array of given positions.
func (c *Client) SelectionRange(ctx context.Context, params *SelectionRangeParams) ([]SelectionRange, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilitySelectionRange) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentSelectionRange, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		var ranges []SelectionRange
		if len(resp.Result) > 0 && string(resp.Result) != "null" {
			if err := json.Unmarshal(resp.Result, &ranges); err != nil {
				return nil, err
			}
		}
		return ranges, nil
	}
	return nil, fmt.Errorf("no matching server found")
}

// DocumentSymbol returns document symbols for the given text document from the first matching server.
// The result is either []DocumentSymbol, []SymbolInformation, or nil.
func (c *Client) DocumentSymbol(ctx context.Context, params *DocumentSymbolParams) (any, error) {
	servers := c.routeServers(params.TextDocument.URI)
	for _, inst := range servers {
		if !hasCapability(inst.config, CapabilityDocumentSymbol) {
			continue
		}
		resp, err := inst.conn.Call(ctx, MethodTextDocumentDocumentSymbol, params)
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			return nil, resp.Error
		}
		return parseDocumentSymbols(resp.Result)
	}
	return nil, fmt.Errorf("no matching server found")
}

// OnNotification registers a callback function to handle server-pushed notifications.
func (c *Client) OnNotification(method string, callback any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notificationHandlers[method] = reflect.ValueOf(callback)
}

// OnAnyNotification registers a callback function to handle all server-pushed notifications.
func (c *Client) OnAnyNotification(callback func(method string, params json.RawMessage)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.anyNotificationHandler = callback
}

// Empty represents an empty parameter or response payload.
type Empty struct{}

// OnRequest registers a JSON-RPC handler to process a specific server-pushed request.
func (c *Client) OnRequest(method string, handler jsonrpc2.Handler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requestHandlers[method] = handler
}

// Handle registers a strongly-typed request handler to a client using Go generics.
func Handle[Req any, Resp any](client *Client, method string, f func(ctx context.Context, req *Req) (Resp, error)) {
	client.OnRequest(method, jsonrpc2.HandlerFunc(func(ctx context.Context, r *jsonrpc2.Request) (any, error) {
		var reqVal Req
		if _, ok := any(&reqVal).(*Empty); !ok {
			if len(r.Params) > 0 {
				if err := json.Unmarshal(r.Params, &reqVal); err != nil {
					return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, err.Error())
				}
			}
		}
		resp, err := f(ctx, &reqVal)
		if err != nil {
			return nil, err
		}
		if _, ok := any(resp).(Empty); ok {
			return nil, nil // return nil for Empty response (void response)
		}
		return resp, nil
	}))
}

// OnAnyRequest registers a callback function to handle all server-pushed requests.
func (c *Client) OnAnyRequest(callback func(ctx context.Context, method string, params json.RawMessage) (any, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.anyRequestHandler = callback
}

func (c *Client) handleRequest(ctx context.Context, method string, rawParams json.RawMessage) (any, error) {
	c.mu.Lock()
	anyHandler := c.anyRequestHandler
	handler, ok := c.requestHandlers[method]
	c.mu.Unlock()

	var anyResult any
	var anyErr error
	var handledByAny bool

	if anyHandler != nil {
		anyResult, anyErr = anyHandler(ctx, method, rawParams)
		handledByAny = true
	}

	if !ok {
		if handledByAny {
			return anyResult, anyErr
		}
		return nil, jsonrpc2.NewError(jsonrpc2.MethodNotFound, "method not found")
	}

	req := &jsonrpc2.Request{
		Method: method,
		Params: rawParams,
	}

	return handler.Handle(ctx, req)
}

// SetTrace notifies all running backend servers of a change in the trace setting.
func (c *Client) SetTrace(ctx context.Context, value TraceValue) {
	c.mu.Lock()
	servers := make([]*serverInstance, len(c.servers))
	copy(servers, c.servers)
	c.mu.Unlock()

	params := map[string]any{"value": value}
	for _, inst := range servers {
		_ = inst.conn.Notify(ctx, MethodSetTrace, params)
	}
}

func (c *Client) handleNotification(serverName string, method string, rawParams json.RawMessage) {
	var finalParams = rawParams

	if method == MethodPublishDiagnostics && c.opts.Aggregate.Diagnostics {
		var params PublishDiagnosticsParams
		if err := json.Unmarshal(rawParams, &params); err == nil {
			c.mu.Lock()
			if c.diagnosticsCache[params.URI] == nil {
				c.diagnosticsCache[params.URI] = make(map[string][]Diagnostic)
			}
			c.diagnosticsCache[params.URI][serverName] = params.Diagnostics

			// Merge diagnostics from all servers for this URI
			var merged []Diagnostic
			for _, diags := range c.diagnosticsCache[params.URI] {
				merged = append(merged, diags...)
			}
			c.mu.Unlock()

			mergedParams := PublishDiagnosticsParams{
				URI:         params.URI,
				Diagnostics: merged,
			}
			if raw, err := json.Marshal(mergedParams); err == nil {
				finalParams = raw
			}
		}
	}

	c.mu.Lock()
	anyHandler := c.anyNotificationHandler
	callback, ok := c.notificationHandlers[method]
	c.mu.Unlock()

	if anyHandler != nil {
		anyHandler(method, finalParams)
	}

	if !ok {
		return
	}

	t := callback.Type()
	if t.Kind() != reflect.Func || t.NumIn() != 1 {
		return
	}

	argType := t.In(0)
	var arg reflect.Value
	if argType.Kind() == reflect.Pointer {
		arg = reflect.New(argType.Elem())
	} else {
		arg = reflect.New(argType)
	}

	if len(finalParams) > 0 {
		if err := json.Unmarshal(finalParams, arg.Interface()); err != nil {
			return
		}
	}

	if argType.Kind() != reflect.Pointer {
		arg = arg.Elem()
	}

	callback.Call([]reflect.Value{arg})
}

func (c *Client) routeServers(uri string) []*serverInstance {
	c.mu.Lock()
	langID, ok := c.openedFiles[uri]
	c.mu.Unlock()

	if !ok {
		langID = guessLanguageID(uri)
	}

	var matched []*serverInstance
	for _, inst := range c.servers {
		if slices.Contains(inst.config.FileTypes, langID) {
			matched = append(matched, inst)
		}
	}
	return matched
}

func guessLanguageID(uri string) string {
	parts := strings.Split(uri, ".")
	if len(parts) < 2 {
		return ""
	}
	ext := strings.ToLower(parts[len(parts)-1])
	switch ext {
	case "go":
		return "go"
	case "rs":
		return "rust"
	case "js", "jsx":
		return "javascript"
	case "ts", "tsx":
		return "typescript"
	default:
		return ext
	}
}

func hasCapability(config ServerConfig, cap Capability) bool {
	if len(config.Capabilities) == 0 {
		return true
	}
	return slices.Contains(config.Capabilities, cap)
}

func parseCompletionResult(raw json.RawMessage) ([]CompletionItem, bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false, nil
	}
	if raw[0] == '[' {
		var items []CompletionItem
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, false, err
		}
		return items, false, nil
	}
	var list CompletionList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, false, err
	}
	return list.Items, list.IsIncomplete, nil
}

func parseLocations(raw json.RawMessage) ([]Location, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '[' {
		var locs []Location
		if err := json.Unmarshal(raw, &locs); err != nil {
			return nil, err
		}
		return locs, nil
	}
	var loc Location
	if err := json.Unmarshal(raw, &loc); err != nil {
		return nil, err
	}
	return []Location{loc}, nil
}

func parseLocationsOrLinks(raw json.RawMessage) (any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '[' {
		var rawList []json.RawMessage
		if err := json.Unmarshal(raw, &rawList); err != nil {
			return nil, err
		}
		if len(rawList) == 0 {
			return []Location{}, nil
		}
		var firstMap map[string]any
		if err := json.Unmarshal(rawList[0], &firstMap); err != nil {
			return nil, err
		}
		if _, exists := firstMap["targetUri"]; exists {
			var links []LocationLink
			if err := json.Unmarshal(raw, &links); err != nil {
				return nil, err
			}
			return links, nil
		}
		var locs []Location
		if err := json.Unmarshal(raw, &locs); err != nil {
			return nil, err
		}
		return locs, nil
	}
	var firstMap map[string]any
	if err := json.Unmarshal(raw, &firstMap); err != nil {
		return nil, err
	}
	if _, exists := firstMap["targetUri"]; exists {
		var link LocationLink
		if err := json.Unmarshal(raw, &link); err != nil {
			return nil, err
		}
		return []LocationLink{link}, nil
	}
	var loc Location
	if err := json.Unmarshal(raw, &loc); err != nil {
		return nil, err
	}
	return []Location{loc}, nil
}

func parseDocumentSymbols(raw json.RawMessage) (any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '[' {
		var rawList []json.RawMessage
		if err := json.Unmarshal(raw, &rawList); err != nil {
			return nil, err
		}
		if len(rawList) == 0 {
			return []DocumentSymbol{}, nil
		}
		var firstMap map[string]any
		if err := json.Unmarshal(rawList[0], &firstMap); err != nil {
			return nil, err
		}
		if _, exists := firstMap["location"]; exists {
			var infos []SymbolInformation
			if err := json.Unmarshal(raw, &infos); err != nil {
				return nil, err
			}
			return infos, nil
		}
		var symbols []DocumentSymbol
		if err := json.Unmarshal(raw, &symbols); err != nil {
			return nil, err
		}
		return symbols, nil
	}
	var firstMap map[string]any
	if err := json.Unmarshal(raw, &firstMap); err != nil {
		return nil, err
	}
	if _, exists := firstMap["location"]; exists {
		var info SymbolInformation
		if err := json.Unmarshal(raw, &info); err != nil {
			return nil, err
		}
		return []SymbolInformation{info}, nil
	}
	var symbol DocumentSymbol
	if err := json.Unmarshal(raw, &symbol); err != nil {
		return nil, err
	}
	return []DocumentSymbol{symbol}, nil
}

// ---------------------------------------------------------------------------
// LSP Content-Length framing types
// ---------------------------------------------------------------------------

type lspReader struct {
	br        *bufio.Reader
	remaining int
}

func (r *lspReader) Read(p []byte) (n int, err error) {
	if r.remaining <= 0 {
		var contentLength int
		for {
			line, err := r.br.ReadString('\n')
			if err != nil {
				return 0, err
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			const headerPrefix = "Content-Length:"
			if strings.HasPrefix(line, headerPrefix) {
				valStr := strings.TrimSpace(line[len(headerPrefix):])
				val, err := strconv.Atoi(valStr)
				if err != nil {
					return 0, fmt.Errorf("invalid content-length: %w", err)
				}
				contentLength = val
			}
		}
		if contentLength <= 0 {
			return 0, fmt.Errorf("missing or invalid Content-Length header")
		}
		r.remaining = contentLength
	}

	toRead := min(len(p), r.remaining)
	n, err = r.br.Read(p[:toRead])
	r.remaining -= n
	return n, err
}

type lspWriter struct {
	w io.Writer
}

func (w *lspWriter) Write(p []byte) (n int, err error) {
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(p))
	if _, err := io.WriteString(w.w, header); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}

type lspConn struct {
	r      io.Reader
	w      io.Writer
	closer func() error
}

func (c *lspConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *lspConn) Write(p []byte) (int, error) { return c.w.Write(p) }
func (c *lspConn) Close() error                { return c.closer() }
