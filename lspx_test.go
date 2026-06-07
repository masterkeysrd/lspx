package lspx

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masterkeysrd/lspx/jsonrpc2"
)

// pipeRWC wraps a pair of io.Pipe readers/writers to implement io.ReadWriteCloser.
type pipeRWC struct {
	io.Reader
	io.Writer
	closer func() error
}

func (p *pipeRWC) Close() error {
	if p.closer != nil {
		return p.closer()
	}
	return nil
}

func newPipePair() (io.ReadWriteCloser, io.ReadWriteCloser) {
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()

	clientConn := &pipeRWC{
		Reader: cr,
		Writer: cw,
		closer: func() error {
			_ = cr.Close()
			_ = cw.Close()
			return nil
		},
	}

	serverConn := &pipeRWC{
		Reader: sr,
		Writer: sw,
		closer: func() error {
			_ = sr.Close()
			_ = sw.Close()
			return nil
		},
	}

	return clientConn, serverConn
}

func TestLSPX_ClientAndServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Track calls on mock servers
	var (
		goplsHoverCalled bool
		rustHoverCalled  bool
	)

	// Start gopls mock server
	goplsClientPipe, goplsServerPipe := newPipePair()
	_ = startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		switch method {
		case "textDocument/hover":
			goplsHoverCalled = true
			return &Hover{
				Contents: MarkupContent{Kind: "plaintext", Value: "Go docs"},
			}, nil
		case "textDocument/completion":
			return &CompletionList{
				IsIncomplete: false,
				Items: []CompletionItem{
					{Label: "fmt"},
				},
			}, nil
		}
		return nil, nil
	})

	// Start rust-analyzer mock server
	rustClientPipe, rustServerPipe := newPipePair()
	_ = startMockServer(rustServerPipe, func(method string, params json.RawMessage) (any, error) {
		switch method {
		case "textDocument/hover":
			rustHoverCalled = true
			return &Hover{
				Contents: MarkupContent{Kind: "plaintext", Value: "Rust docs"},
			}, nil
		case "textDocument/completion":
			return &CompletionList{
				IsIncomplete: false,
				Items: []CompletionItem{
					{Label: "std"},
				},
			}, nil
		}
		return nil, nil
	})

	// ClientOptions mapping
	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:      "gopls",
				FileTypes: []string{"go"},
			},
			{
				Name:      "rust-analyzer",
				FileTypes: []string{"rust"},
			},
		},
		Aggregate: AggregateOptions{
			Completions: true,
			Diagnostics: true,
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			if cfg.Name == "gopls" {
				return goplsClientPipe, nil
			}
			if cfg.Name == "rust-analyzer" {
				return rustClientPipe, nil
			}
			return nil, fmt.Errorf("unknown server: %s", cfg.Name)
		},
	}

	// Create Client
	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// 1. Test Routing (Hover)
	// Open Go file
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	hoverGo, err := client.Hover(ctx, &HoverParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
		},
	})
	if err != nil {
		t.Fatalf("Hover Go: %v", err)
	}
	if hoverGo.Contents.Value != "Go docs" {
		t.Errorf("got hover value %q, want \"Go docs\"", hoverGo.Contents.Value)
	}
	if !goplsHoverCalled {
		t.Error("gopls hover was not called")
	}

	// Open Rust file
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.rs",
			LanguageID: "rust",
		},
	})

	hoverRust, err := client.Hover(ctx, &HoverParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.rs"},
		},
	})
	if err != nil {
		t.Fatalf("Hover Rust: %v", err)
	}
	if hoverRust.Contents.Value != "Rust docs" {
		t.Errorf("got hover value %q, want \"Rust docs\"", hoverRust.Contents.Value)
	}
	if !rustHoverCalled {
		t.Error("rust-analyzer hover was not called")
	}

	// 2. Test Completion aggregation
	// When multiple servers handle a file type, we merge completions.
	// Let's modify the Go config to map both gopls and rust-analyzer to "go" for testing aggregation.
	client.mu.Lock()
	for _, inst := range client.servers {
		inst.config.FileTypes = []string{"go"}
	}
	client.mu.Unlock()

	compList, err := client.Completion(ctx, &CompletionParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
	})
	if err != nil {
		t.Fatalf("Completion: %v", err)
	}

	if len(compList.Items) != 2 {
		t.Fatalf("expected 2 completion items, got %d", len(compList.Items))
	}

	labels := map[string]bool{
		compList.Items[0].Label: true,
		compList.Items[1].Label: true,
	}
	if !labels["fmt"] || !labels["std"] {
		t.Errorf("expected completions to contain 'fmt' and 'std', got %v", labels)
	}
}

func startMockServer(rwc io.ReadWriteCloser, handler func(method string, params json.RawMessage) (any, error)) *jsonrpc2.Conn {
	rpcHandler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == "initialize" {
			return map[string]any{
				"capabilities": map[string]any{},
			}, nil
		}
		if req.Method == "initialized" {
			return nil, nil
		}
		return handler(req.Method, req.Params)
	})

	lspRWC := &lspConn{
		r:      &lspReader{br: bufio.NewReader(rwc)},
		w:      &lspWriter{w: rwc},
		closer: rwc.Close,
	}

	conn := jsonrpc2.NewConn(lspRWC, rpcHandler)
	conn.Go(context.Background())
	return conn
}

func TestLSPX_ServerDiagnosticsForwarding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Spawn proxy Server
	serverClientPipe, serverProxyPipe := newPipePair()

	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	// Run editor-side connection
	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	diagReceived := make(chan *PublishDiagnosticsParams, 1)

	editorHandler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == MethodPublishDiagnostics {
			var params PublishDiagnosticsParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				diagReceived <- &params
			}
		}
		return nil, nil
	})

	editorConn := jsonrpc2.NewConn(editorLSP, editorHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	// Start proxy server processing
	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Initialize proxy server from editor
	resp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if resp.IsError() {
		t.Fatalf("initialize response: %v", resp.Error)
	}

	// 2. Mock diagnostics push from gopls
	diagParams := PublishDiagnosticsParams{
		URI: "file:///mock/project/main.go",
		Diagnostics: []Diagnostic{
			{
				Range: Range{
					Start: Position{Line: 1, Character: 2},
					End:   Position{Line: 1, Character: 5},
				},
				Severity: 1,
				Message:  DiagnosticMessage{String: new("compile error")},
			},
		},
	}

	// Gopls pushes diagnostics to client
	err = goplsConn.Notify(ctx, MethodPublishDiagnostics, diagParams)
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}

	// Wait for diagnostics to be forwarded to editor
	select {
	case diag := <-diagReceived:
		if diag.URI != diagParams.URI {
			t.Errorf("got diag URI %q, want %q", diag.URI, diagParams.URI)
		}
		if len(diag.Diagnostics) != 1 || diag.Diagnostics[0].Message.Value() != "compile error" {
			t.Errorf("unexpected diagnostics contents: %+v", diag.Diagnostics)
		}
	case <-time.After(1 * time.Second):
		t.Error("timed out waiting for diagnostics forwarding")
	}
}

// TestLSPX_ReflectOnNotificationEdgeCases verifies OnNotification dynamic validation.
func TestLSPX_ReflectOnNotificationEdgeCases(t *testing.T) {
	client := &Client{
		notificationHandlers: make(map[string]reflect.Value),
	}

	// Valid callback
	called := false
	client.OnNotification("test", func(params *PublishDiagnosticsParams) {
		called = true
	})

	client.handleNotification("mockServer", "test", json.RawMessage(`{"uri":"foo"}`))
	if !called {
		t.Error("expected valid callback to be called")
	}

	// Invalid callback (wrong number of arguments)
	called2 := false
	client.OnNotification("test2", func() {
		called2 = true
	})

	client.handleNotification("mockServer", "test2", json.RawMessage(`{}`))
	if called2 {
		t.Error("expected callback with 0 args to be rejected")
	}
}

// TestLSPX_ServerUnhandledAndDollarMethods verifies $/ requests and unhandled methods.
func TestLSPX_ServerUnhandledAndDollarMethods(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	goplsClientPipe, goplsServerPipe := newPipePair()
	_ = startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 0. Initialize server first to transition it out of uninitialized state.
	_, err = editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}

	// 1. A request starting with "$/" must return MethodNotFound
	resp, err := editorConn.Call(ctx, "$/cancelRequest", map[string]any{"id": 1})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	if !resp.IsError() || resp.Error.Code != jsonrpc2.MethodNotFound {
		t.Errorf("expected MethodNotFound error for $/ request, got: %+v", resp.Error)
	}

	// 2. A regular unhandled request must also return MethodNotFound
	resp2, err := editorConn.Call(ctx, "textDocument/signatureHelp", map[string]any{})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	if !resp2.IsError() || resp2.Error.Code != jsonrpc2.MethodNotFound {
		t.Errorf("expected MethodNotFound error for unhandled request, got: %+v", resp2.Error)
	}

	// 3. A notification starting with "$/" must be ignored (no response/error)
	err = editorConn.Notify(ctx, "$/progress", map[string]any{})
	if err != nil {
		t.Fatalf("Notify returned error: %v", err)
	}
}

func TestLSPX_RequestCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	goplsClientPipe, goplsServerPipe := newPipePair()

	rpcHandler := jsonrpc2.HandlerFunc(func(cCtx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == "initialize" {
			return map[string]any{
				"capabilities": map[string]any{},
			}, nil
		}
		if req.Method == "initialized" {
			return nil, nil
		}
		if req.Method == "textDocument/hover" {
			<-cCtx.Done()
			return nil, cCtx.Err()
		}
		return nil, nil
	})

	lspRWC := &lspConn{
		r:      &lspReader{br: bufio.NewReader(goplsServerPipe)},
		w:      &lspWriter{w: goplsServerPipe},
		closer: goplsServerPipe.Close,
	}

	goplsConn := jsonrpc2.NewConn(lspRWC, rpcHandler)
	goplsConn.Go(ctx)
	defer goplsConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}, Capabilities: []Capability{CapabilityHover}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Initialize server (request ID 1)
	_, err = editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}

	// 2. Open file
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// 3. Make Hover call (request ID 2) in a goroutine
	type callResult struct {
		resp *jsonrpc2.Response
		err  error
	}
	ch := make(chan callResult, 1)
	go func() {
		resp, err := editorConn.Call(ctx, "textDocument/hover", HoverParams{
			TextDocumentPositionParams: TextDocumentPositionParams{
				TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			},
		})
		ch <- callResult{resp, err}
	}()

	// Give the hover request a moment to route and block on the backend handler.
	time.Sleep(50 * time.Millisecond)

	// Send $/cancelRequest for request ID 2
	err = editorConn.Notify(ctx, "$/cancelRequest", map[string]any{"id": 2})
	if err != nil {
		t.Fatalf("failed to send cancelRequest: %v", err)
	}

	// Wait for the hover call to complete
	select {
	case res := <-ch:
		if res.err != nil {
			t.Fatalf("call returned error: %v", res.err)
		}
		if res.resp == nil {
			t.Fatal("response is nil")
		}
		if !res.resp.IsError() {
			t.Fatalf("expected error response, got success: %+v", res.resp.Result)
		}
		if res.resp.Error.Code != -32800 {
			t.Errorf("expected error code -32800 (CodeRequestCancelled), got: %d", res.resp.Error.Code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for cancelled request to return")
	}
}

func TestLSPX_DiagnosticsAggregation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	goplsClientPipe, goplsServerPipe := newPipePair()
	rustClientPipe, rustServerPipe := newPipePair()

	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})
	rustConn := startMockServer(rustServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
			{Name: "rust-analyzer", FileTypes: []string{"rust"}},
		},
		Aggregate: AggregateOptions{
			Diagnostics: true, // enable aggregation
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			if cfg.Name == "gopls" {
				return goplsClientPipe, nil
			}
			return rustClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Map both to "go" for testing aggregation on a single document
	client.mu.Lock()
	for _, inst := range client.servers {
		inst.config.FileTypes = []string{"go"}
	}
	client.mu.Unlock()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	diagReceived := make(chan *PublishDiagnosticsParams, 5)

	editorHandler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == MethodPublishDiagnostics {
			var params PublishDiagnosticsParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				diagReceived <- &params
			}
		}
		return nil, nil
	})

	editorConn := jsonrpc2.NewConn(editorLSP, editorHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// Initialize server
	_, err = editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}

	// Send diagnostic from gopls
	diag1 := PublishDiagnosticsParams{
		URI: "file:///mock/project/main.go",
		Diagnostics: []Diagnostic{
			{Message: DiagnosticMessage{String: new("go warning")}, Severity: 2},
		},
	}
	_ = goplsConn.Notify(ctx, MethodPublishDiagnostics, diag1)

	// Wait for first notification
	select {
	case diag := <-diagReceived:
		if len(diag.Diagnostics) != 1 || diag.Diagnostics[0].Message.Value() != "go warning" {
			t.Errorf("unexpected first diagnostic: %+v", diag.Diagnostics)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for first diagnostic")
	}

	// Send diagnostic from rust-analyzer
	diag2 := PublishDiagnosticsParams{
		URI: "file:///mock/project/main.go",
		Diagnostics: []Diagnostic{
			{Message: DiagnosticMessage{String: new("rust error")}, Severity: 1},
		},
	}
	_ = rustConn.Notify(ctx, MethodPublishDiagnostics, diag2)

	// Wait for aggregated notification (should contain BOTH diagnostics)
	select {
	case diag := <-diagReceived:
		if len(diag.Diagnostics) != 2 {
			t.Fatalf("expected 2 diagnostics aggregated, got %d: %+v", len(diag.Diagnostics), diag.Diagnostics)
		}
		msgs := map[any]bool{
			diag.Diagnostics[0].Message.Value(): true,
			diag.Diagnostics[1].Message.Value(): true,
		}
		if !msgs["go warning"] || !msgs["rust error"] {
			t.Errorf("expected diagnostics to contain both 'go warning' and 'rust error', got %v", msgs)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for aggregated diagnostic")
	}
}

func TestTextDocumentEditJSON(t *testing.T) {
	inputJSON := `{
		"textDocument": {
			"uri": "file:///mock/project/main.go",
			"version": 42
		},
		"edits": [
			{
				"range": {
					"start": {"line": 1, "character": 0},
					"end": {"line": 1, "character": 5}
				},
				"newText": "hello"
			},
			{
				"range": {
					"start": {"line": 2, "character": 0},
					"end": {"line": 2, "character": 5}
				},
				"newText": "world",
				"annotationId": "change-1"
			},
			{
				"range": {
					"start": {"line": 3, "character": 0},
					"end": {"line": 3, "character": 5}
				},
				"snippet": {
					"kind": "snippet",
					"value": "snippet-val"
				},
				"annotationId": "change-2"
			}
		]
	}`

	var docEdit TextDocumentEdit
	if err := json.Unmarshal([]byte(inputJSON), &docEdit); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if len(docEdit.Edits) != 3 {
		t.Fatalf("expected 3 edits, got %d", len(docEdit.Edits))
	}

	// 1. First edit: TextEdit
	edit1 := docEdit.Edits[0].TextEdit
	if edit1 == nil {
		t.Fatalf("expected first edit to be TextEdit, got nil")
	}
	if edit1.NewText != "hello" {
		t.Errorf("expected newText 'hello', got %q", edit1.NewText)
	}

	// 2. Second edit: AnnotatedTextEdit
	edit2 := docEdit.Edits[1].AnnotatedTextEdit
	if edit2 == nil {
		t.Fatalf("expected second edit to be AnnotatedTextEdit, got nil")
	}
	if edit2.NewText != "world" || edit2.AnnotationID != "change-1" {
		t.Errorf("unexpected annotated edit: %+v", edit2)
	}

	// 3. Third edit: SnippetTextEdit
	edit3 := docEdit.Edits[2].SnippetTextEdit
	if edit3 == nil {
		t.Fatalf("expected third edit to be SnippetTextEdit, got nil")
	}
	if edit3.Snippet.Value != "snippet-val" || edit3.AnnotationID != "change-2" {
		t.Errorf("unexpected snippet edit: %+v", edit3)
	}

	// Verify Round-Trip JSON
	output, err := json.Marshal(docEdit)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var roundTripped TextDocumentEdit
	if err := json.Unmarshal(output, &roundTripped); err != nil {
		t.Fatalf("Unmarshal roundtrip failed: %v", err)
	}

	if len(roundTripped.Edits) != 3 {
		t.Fatalf("expected 3 roundtripped edits, got %d", len(roundTripped.Edits))
	}
}

func TestDocumentFilterJSON(t *testing.T) {
	inputJSON := `[
		{
			"language": "typescript",
			"scheme": "file",
			"pattern": "**/*.ts"
		},
		{
			"notebook": "jupyter-notebook",
			"language": "python"
		},
		{
			"notebook": {
				"notebookType": "jupyter-notebook",
				"scheme": "file"
			},
			"language": "python"
		}
	]`

	var selector DocumentSelector
	if err := json.Unmarshal([]byte(inputJSON), &selector); err != nil {
		t.Fatalf("Unmarshal DocumentSelector failed: %v", err)
	}

	if len(selector) != 3 {
		t.Fatalf("expected 3 filters, got %d", len(selector))
	}

	// 1. TextDocumentFilter
	f1 := selector[0]
	if f1.TextDocumentFilter == nil {
		t.Fatal("expected first filter to be TextDocumentFilter, got nil")
	}
	if f1.TextDocumentFilter.GetLanguage() != "typescript" || f1.TextDocumentFilter.GetScheme() != "file" {
		t.Errorf("unexpected TextDocumentFilter values: %+v", f1.TextDocumentFilter)
	}
	pattern := f1.TextDocumentFilter.GetPattern()
	if pattern == nil || pattern.Pattern == nil || *pattern.Pattern != "**/*.ts" {
		t.Errorf("unexpected pattern in TextDocumentFilter")
	}

	// 2. NotebookCellTextDocumentFilter with string notebook
	f2 := selector[1]
	if f2.NotebookCellTextDocumentFilter == nil {
		t.Fatal("expected second filter to be NotebookCellTextDocumentFilter, got nil")
	}
	if f2.NotebookCellTextDocumentFilter.Language != "python" {
		t.Errorf("expected language python, got %q", f2.NotebookCellTextDocumentFilter.Language)
	}
	if f2.NotebookCellTextDocumentFilter.Notebook.NotebookType == nil || *f2.NotebookCellTextDocumentFilter.Notebook.NotebookType != "jupyter-notebook" {
		t.Errorf("expected notebook type 'jupyter-notebook', got %+v", f2.NotebookCellTextDocumentFilter.Notebook)
	}

	// 3. NotebookCellTextDocumentFilter with NotebookDocumentFilter object
	f3 := selector[2]
	if f3.NotebookCellTextDocumentFilter == nil {
		t.Fatal("expected third filter to be NotebookCellTextDocumentFilter, got nil")
	}
	if f3.NotebookCellTextDocumentFilter.Notebook.NotebookFilter == nil {
		t.Fatal("expected NotebookDocumentFilter object, got nil")
	}
	filterObj := f3.NotebookCellTextDocumentFilter.Notebook.NotebookFilter
	if filterObj.NotebookType == nil || *filterObj.NotebookType != "jupyter-notebook" || filterObj.Scheme == nil || *filterObj.Scheme != "file" {
		t.Errorf("unexpected NotebookDocumentFilter values: %+v", filterObj)
	}

	// Verify Round-Trip JSON
	output, err := json.Marshal(selector)
	if err != nil {
		t.Fatalf("Marshal DocumentSelector failed: %v", err)
	}

	var roundTripped DocumentSelector
	if err := json.Unmarshal(output, &roundTripped); err != nil {
		t.Fatalf("Unmarshal roundtrip failed: %v", err)
	}

	if len(roundTripped) != 3 {
		t.Fatalf("expected 3 roundtripped filters, got %d", len(roundTripped))
	}
}

func TestLocationJSON(t *testing.T) {
	// Test LocationUriOnly JSON unmarshaling
	uriOnlyJSON := `{"uri": "file:///mock/file.go"}`
	var locURI LocationURIOnly
	if err := json.Unmarshal([]byte(uriOnlyJSON), &locURI); err != nil {
		t.Fatalf("failed to unmarshal LocationUriOnly: %v", err)
	}
	if locURI.URI != "file:///mock/file.go" {
		t.Errorf("expected URI 'file:///mock/file.go', got %q", locURI.URI)
	}

	// Test LocationLink JSON unmarshaling
	linkJSON := `{
		"originSelectionRange": {"start": {"line": 1, "character": 0}, "end": {"line": 1, "character": 5}},
		"targetUri": "file:///mock/target.go",
		"targetRange": {"start": {"line": 10, "character": 0}, "end": {"line": 15, "character": 0}},
		"targetSelectionRange": {"start": {"line": 11, "character": 2}, "end": {"line": 11, "character": 10}}
	}`
	var link LocationLink
	if err := json.Unmarshal([]byte(linkJSON), &link); err != nil {
		t.Fatalf("failed to unmarshal LocationLink: %v", err)
	}
	if link.OriginSelectionRange == nil || link.OriginSelectionRange.Start.Line != 1 {
		t.Error("expected valid OriginSelectionRange")
	}
	if link.TargetURI != "file:///mock/target.go" {
		t.Errorf("expected targetUri 'file:///mock/target.go', got %q", link.TargetURI)
	}
	if link.TargetRange.Start.Line != 10 {
		t.Errorf("expected TargetRange start line 10, got %d", link.TargetRange.Start.Line)
	}
	if link.TargetSelectionRange.Start.Character != 2 {
		t.Errorf("expected TargetSelectionRange start character 2, got %d", link.TargetSelectionRange.Start.Character)
	}
}

func TestDiagnosticCodeJSON(t *testing.T) {
	// 1. Integer Code
	diagIntJSON := `{
		"range": {"start": {"line": 1, "character": 0}, "end": {"line": 1, "character": 5}},
		"code": 42,
		"message": "error info"
	}`
	var d1 Diagnostic
	if err := json.Unmarshal([]byte(diagIntJSON), &d1); err != nil {
		t.Fatalf("failed to unmarshal diagnostic with integer code: %v", err)
	}
	if d1.Code == nil || d1.Code.Integer == nil || *d1.Code.Integer != 42 {
		t.Errorf("expected code 42, got %+v", d1.Code)
	}
	if val := d1.Code.Value(); val != 42 {
		t.Errorf("expected Value() to return 42, got %v", val)
	}

	// 2. String Code
	diagStrJSON := `{
		"range": {"start": {"line": 1, "character": 0}, "end": {"line": 1, "character": 5}},
		"code": "unused-import",
		"message": "error info"
	}`
	var d2 Diagnostic
	if err := json.Unmarshal([]byte(diagStrJSON), &d2); err != nil {
		t.Fatalf("failed to unmarshal diagnostic with string code: %v", err)
	}
	if d2.Code == nil || d2.Code.String == nil || *d2.Code.String != "unused-import" {
		t.Errorf("expected code 'unused-import', got %+v", d2.Code)
	}
	if val := d2.Code.Value(); val != "unused-import" {
		t.Errorf("expected Value() to return 'unused-import', got %v", val)
	}

	// Verify Round-Trip marshalling
	out, err := json.Marshal(d1)
	if err != nil {
		t.Fatalf("failed to marshal Diagnostic: %v", err)
	}
	var r1 Diagnostic
	if err := json.Unmarshal(out, &r1); err != nil {
		t.Fatalf("failed to unmarshal round-tripped Diagnostic: %v", err)
	}
	if r1.Code == nil || r1.Code.Integer == nil || *r1.Code.Integer != 42 {
		t.Errorf("expected roundtripped code 42, got %+v", r1.Code)
	}
}

func TestWorkspaceEditJSON(t *testing.T) {
	inputJSON := `{
		"changes": {
			"file:///mock/file.go": [
				{"range": {"start": {"line": 1, "character": 0}, "end": {"line": 1, "character": 5}}, "newText": "abc"}
			]
		},
		"documentChanges": [
			{
				"kind": "create",
				"uri": "file:///mock/newfile.go",
				"options": {"overwrite": true}
			},
			{
				"kind": "rename",
				"oldUri": "file:///mock/old.go",
				"newUri": "file:///mock/new.go"
			},
			{
				"kind": "delete",
				"uri": "file:///mock/delete.go",
				"options": {"recursive": true}
			},
			{
				"textDocument": {"uri": "file:///mock/edit.go", "version": 2},
				"edits": [
					{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "insert"}
				]
			}
		]
	}`

	var edit WorkspaceEdit
	if err := json.Unmarshal([]byte(inputJSON), &edit); err != nil {
		t.Fatalf("failed to unmarshal WorkspaceEdit: %v", err)
	}

	if len(edit.Changes) != 1 {
		t.Errorf("expected 1 change file, got %d", len(edit.Changes))
	}
	if len(edit.DocumentChanges) != 4 {
		t.Fatalf("expected 4 document changes, got %d", len(edit.DocumentChanges))
	}

	// 1. Create file
	c1 := edit.DocumentChanges[0]
	if c1.CreateFile == nil {
		t.Fatal("expected first document change to be CreateFile, got nil")
	}
	if c1.CreateFile.URI != "file:///mock/newfile.go" || c1.CreateFile.Options == nil || !c1.CreateFile.Options.Overwrite {
		t.Errorf("unexpected CreateFile: %+v", c1.CreateFile)
	}

	// 2. Rename file
	c2 := edit.DocumentChanges[1]
	if c2.RenameFile == nil {
		t.Fatal("expected second document change to be RenameFile, got nil")
	}
	if c2.RenameFile.OldURI != "file:///mock/old.go" || c2.RenameFile.NewURI != "file:///mock/new.go" {
		t.Errorf("unexpected RenameFile: %+v", c2.RenameFile)
	}

	// 3. Delete file
	c3 := edit.DocumentChanges[2]
	if c3.DeleteFile == nil {
		t.Fatal("expected third document change to be DeleteFile, got nil")
	}
	if c3.DeleteFile.URI != "file:///mock/delete.go" || c3.DeleteFile.Options == nil || !c3.DeleteFile.Options.Recursive {
		t.Errorf("unexpected DeleteFile: %+v", c3.DeleteFile)
	}

	// 4. Text document edit
	c4 := edit.DocumentChanges[3]
	if c4.TextDocumentEdit == nil {
		t.Fatal("expected fourth document change to be TextDocumentEdit, got nil")
	}
	if c4.TextDocumentEdit.TextDocument.URI != "file:///mock/edit.go" {
		t.Errorf("unexpected TextDocumentEdit: %+v", c4.TextDocumentEdit)
	}

	// Verify Round-Trip JSON
	output, err := json.Marshal(edit)
	if err != nil {
		t.Fatalf("failed to marshal WorkspaceEdit: %v", err)
	}

	var roundTripped WorkspaceEdit
	if err := json.Unmarshal(output, &roundTripped); err != nil {
		t.Fatalf("failed to unmarshal round-tripped WorkspaceEdit: %v", err)
	}

	if len(roundTripped.DocumentChanges) != 4 {
		t.Errorf("expected 4 roundtripped document changes, got %d", len(roundTripped.DocumentChanges))
	}
}

func TestWorkspaceEditClientCapabilitiesJSON(t *testing.T) {
	inputJSON := `{
		"documentChanges": true,
		"resourceOperations": ["create", "rename", "delete"],
		"failureHandling": "transactional",
		"normalizesLineEndings": true,
		"changeAnnotationSupport": {
			"groupsOnLabel": true
		},
		"metadataSupport": true,
		"snippetEditSupport": true
	}`

	var caps WorkspaceEditClientCapabilities
	if err := json.Unmarshal([]byte(inputJSON), &caps); err != nil {
		t.Fatalf("failed to unmarshal WorkspaceEditClientCapabilities: %v", err)
	}

	if !caps.DocumentChanges {
		t.Error("expected DocumentChanges to be true")
	}
	if len(caps.ResourceOperations) != 3 || caps.ResourceOperations[0] != ResourceOperationCreate {
		t.Errorf("unexpected ResourceOperations: %v", caps.ResourceOperations)
	}
	if caps.FailureHandling != FailureHandlingTransactional {
		t.Errorf("expected FailureHandling transactional, got %q", caps.FailureHandling)
	}
	if !caps.NormalizesLineEndings {
		t.Error("expected NormalizesLineEndings to be true")
	}
	if caps.ChangeAnnotationSupport == nil || !caps.ChangeAnnotationSupport.GroupsOnLabel {
		t.Error("expected ChangeAnnotationSupport.GroupsOnLabel to be true")
	}
	if !caps.MetadataSupport {
		t.Error("expected MetadataSupport to be true")
	}
	if !caps.SnippetEditSupport {
		t.Error("expected SnippetEditSupport to be true")
	}

	// Verify Round-Trip JSON
	output, err := json.Marshal(caps)
	if err != nil {
		t.Fatalf("failed to marshal WorkspaceEditClientCapabilities: %v", err)
	}

	var roundTripped WorkspaceEditClientCapabilities
	if err := json.Unmarshal(output, &roundTripped); err != nil {
		t.Fatalf("failed to unmarshal round-tripped WorkspaceEditClientCapabilities: %v", err)
	}

	if !roundTripped.DocumentChanges || roundTripped.FailureHandling != FailureHandlingTransactional {
		t.Error("unexpected roundtripped capabilities")
	}
}

func TestProgressJSON(t *testing.T) {
	// 1. WorkDoneProgressOptions
	optsJSON := `{"workDoneProgress": true}`
	var opts WorkDoneProgressOptions
	if err := json.Unmarshal([]byte(optsJSON), &opts); err != nil {
		t.Fatalf("failed to unmarshal WorkDoneProgressOptions: %v", err)
	}
	if !opts.WorkDoneProgress {
		t.Error("expected WorkDoneProgress to be true")
	}

	// 2. WorkDoneProgressParams with integer token
	paramsIntJSON := `{"workDoneToken": 123}`
	var params1 WorkDoneProgressParams
	if err := json.Unmarshal([]byte(paramsIntJSON), &params1); err != nil {
		t.Fatalf("failed to unmarshal WorkDoneProgressParams with int token: %v", err)
	}
	if params1.WorkDoneToken == nil || params1.WorkDoneToken.Integer == nil || *params1.WorkDoneToken.Integer != 123 {
		t.Errorf("expected token 123, got %+v", params1.WorkDoneToken)
	}
	if params1.WorkDoneToken.Value() != 123 {
		t.Errorf("expected Value() to return 123, got %v", params1.WorkDoneToken.Value())
	}

	// 3. WorkDoneProgressParams with string token
	paramsStrJSON := `{"workDoneToken": "token-xyz"}`
	var params2 WorkDoneProgressParams
	if err := json.Unmarshal([]byte(paramsStrJSON), &params2); err != nil {
		t.Fatalf("failed to unmarshal WorkDoneProgressParams with string token: %v", err)
	}
	if params2.WorkDoneToken == nil || params2.WorkDoneToken.String == nil || *params2.WorkDoneToken.String != "token-xyz" {
		t.Errorf("expected token 'token-xyz', got %+v", params2.WorkDoneToken)
	}
	if params2.WorkDoneToken.Value() != "token-xyz" {
		t.Errorf("expected Value() to return 'token-xyz', got %v", params2.WorkDoneToken.Value())
	}

	// Verify Round-Trip JSON
	output, err := json.Marshal(params1)
	if err != nil {
		t.Fatalf("failed to marshal WorkDoneProgressParams: %v", err)
	}
	var roundTripped WorkDoneProgressParams
	if err := json.Unmarshal(output, &roundTripped); err != nil {
		t.Fatalf("failed to unmarshal round-tripped WorkDoneProgressParams: %v", err)
	}
	if roundTripped.WorkDoneToken == nil || roundTripped.WorkDoneToken.Integer == nil || *roundTripped.WorkDoneToken.Integer != 123 {
		t.Errorf("expected roundtripped token 123, got %+v", roundTripped.WorkDoneToken)
	}
}

func TestProgressParamsJSON(t *testing.T) {
	inputJSON := `[
		{
			"token": "token-1",
			"value": {
				"kind": "begin",
				"title": "Indexing",
				"cancellable": true,
				"message": "1/10 files",
				"percentage": 10
			}
		},
		{
			"token": "token-1",
			"value": {
				"kind": "report",
				"cancellable": true,
				"message": "5/10 files",
				"percentage": 50
			}
		},
		{
			"token": "token-1",
			"value": {
				"kind": "end",
				"message": "Done indexing"
			}
		}
	]`

	var params []ProgressParams
	if err := json.Unmarshal([]byte(inputJSON), &params); err != nil {
		t.Fatalf("failed to unmarshal ProgressParams slice: %v", err)
	}

	if len(params) != 3 {
		t.Fatalf("expected 3 progress notifications, got %d", len(params))
	}

	// 1. Begin
	p1 := params[0]
	if p1.Token.String == nil || *p1.Token.String != "token-1" {
		t.Errorf("expected token 'token-1', got %+v", p1.Token)
	}
	if p1.Value.Begin == nil {
		t.Fatal("expected first payload to be begin, got nil")
	}
	if p1.Value.Begin.Kind != "begin" || p1.Value.Begin.Title != "Indexing" || p1.Value.Begin.Percentage != 10 {
		t.Errorf("unexpected begin payload: %+v", p1.Value.Begin)
	}

	// 2. Report
	p2 := params[1]
	if p2.Value.Report == nil {
		t.Fatal("expected second payload to be report, got nil")
	}
	if p2.Value.Report.Kind != "report" || p2.Value.Report.Percentage != 50 || p2.Value.Report.Message != "5/10 files" {
		t.Errorf("unexpected report payload: %+v", p2.Value.Report)
	}

	// 3. End
	p3 := params[2]
	if p3.Value.End == nil {
		t.Fatal("expected third payload to be end, got nil")
	}
	if p3.Value.End.Kind != "end" || p3.Value.End.Message != "Done indexing" {
		t.Errorf("unexpected end payload: %+v", p3.Value.End)
	}

	// Verify Round-Trip JSON
	output, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("failed to marshal ProgressParams slice: %v", err)
	}

	var roundTripped []ProgressParams
	if err := json.Unmarshal(output, &roundTripped); err != nil {
		t.Fatalf("failed to unmarshal round-tripped ProgressParams slice: %v", err)
	}

	if len(roundTripped) != 3 || roundTripped[0].Value.Begin.Title != "Indexing" {
		t.Error("unexpected roundtripped progress params")
	}
}

func TestPartialResultParamsJSON(t *testing.T) {
	// 1. PartialResultParams with integer token
	paramsIntJSON := `{"partialResultToken": 456}`
	var params1 PartialResultParams
	if err := json.Unmarshal([]byte(paramsIntJSON), &params1); err != nil {
		t.Fatalf("failed to unmarshal PartialResultParams with int token: %v", err)
	}
	if params1.PartialResultToken == nil || params1.PartialResultToken.Integer == nil || *params1.PartialResultToken.Integer != 456 {
		t.Errorf("expected token 456, got %+v", params1.PartialResultToken)
	}
	if params1.PartialResultToken.Value() != 456 {
		t.Errorf("expected Value() to return 456, got %v", params1.PartialResultToken.Value())
	}

	// 2. PartialResultParams with string token
	paramsStrJSON := `{"partialResultToken": "partial-token-abc"}`
	var params2 PartialResultParams
	if err := json.Unmarshal([]byte(paramsStrJSON), &params2); err != nil {
		t.Fatalf("failed to unmarshal PartialResultParams with string token: %v", err)
	}
	if params2.PartialResultToken == nil || params2.PartialResultToken.String == nil || *params2.PartialResultToken.String != "partial-token-abc" {
		t.Errorf("expected token 'partial-token-abc', got %+v", params2.PartialResultToken)
	}
	if params2.PartialResultToken.Value() != "partial-token-abc" {
		t.Errorf("expected Value() to return 'partial-token-abc', got %v", params2.PartialResultToken.Value())
	}

	// Verify Round-Trip JSON
	output, err := json.Marshal(params1)
	if err != nil {
		t.Fatalf("failed to marshal PartialResultParams: %v", err)
	}
	var roundTripped PartialResultParams
	if err := json.Unmarshal(output, &roundTripped); err != nil {
		t.Fatalf("failed to unmarshal round-tripped PartialResultParams: %v", err)
	}
	if roundTripped.PartialResultToken == nil || roundTripped.PartialResultToken.Integer == nil || *roundTripped.PartialResultToken.Integer != 456 {
		t.Errorf("expected roundtripped token 456, got %+v", roundTripped.PartialResultToken)
	}
}

func TestLSPX_ServerLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Intercept osExit
	var exitCode int
	var exitCalled bool
	origExit := osExit
	osExit = func(code int) {
		exitCode = code
		exitCalled = true
	}
	defer func() {
		osExit = origExit
	}()

	goplsClientPipe, goplsServerPipe := newPipePair()
	_ = startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Send request before initialize -> expects error -32002
	resp, err := editorConn.Call(ctx, "textDocument/hover", HoverParams{})
	if err != nil {
		t.Fatalf("hover request failed: %v", err)
	}
	if !resp.IsError() || resp.Error.Code != CodeServerNotInitialized {
		t.Errorf("expected CodeServerNotInitialized error, got: %+v", resp.Error)
	}

	// 2. Send notification before initialize -> should be dropped (no response, no client side actions)
	err = editorConn.Notify(ctx, "textDocument/didOpen", DidOpenTextDocumentParams{})
	if err != nil {
		t.Fatalf("Notify didOpen before initialize failed: %v", err)
	}

	// 3. Initialize the server
	initResp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize request failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize response is error: %+v", initResp.Error)
	}

	// Verify that the server's state is stateInitialized after responding to initialize
	server.mu.Lock()
	if server.state != stateInitialized {
		t.Errorf("expected stateInitialized, got %v", server.state)
	}
	server.mu.Unlock()

	// Send initialized notification
	err = editorConn.Notify(ctx, "initialized", map[string]any{})
	if err != nil {
		t.Fatalf("initialized notification failed: %v", err)
	}

	// Verify that the server's state is now stateReady (wait for async processing)
	var lastState serverState
	for start := time.Now(); time.Since(start) < time.Second; {
		server.mu.Lock()
		lastState = server.state
		server.mu.Unlock()
		if lastState == stateReady {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if lastState != stateReady {
		t.Errorf("expected stateReady, got %v", lastState)
	}

	// Send another initialized notification -> should be ignored (state remains stateReady)
	err = editorConn.Notify(ctx, "initialized", map[string]any{})
	if err != nil {
		t.Fatalf("second initialized notification failed: %v", err)
	}
	server.mu.Lock()
	if server.state != stateReady {
		t.Errorf("expected state to remain stateReady, got %v", server.state)
	}
	server.mu.Unlock()

	// 4. Try initializing again -> expects error (InvalidRequest)
	initResp2, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("second initialize request failed: %v", err)
	}
	if !initResp2.IsError() || initResp2.Error.Code != jsonrpc2.InvalidRequest {
		t.Errorf("expected InvalidRequest error for second initialize, got: %+v", initResp2.Error)
	}

	// 5. Send requests after initialize -> should work (since gopls is routed)
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})
	_, err = editorConn.Call(ctx, "textDocument/hover", HoverParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
		},
	})
	if err != nil {
		t.Fatalf("hover request after initialize failed: %v", err)
	}

	// 6. Send shutdown request -> expects success (nil result)
	shutdownResp, err := editorConn.Call(ctx, "shutdown", nil)
	if err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}
	if shutdownResp.IsError() {
		t.Errorf("shutdown returned error: %+v", shutdownResp.Error)
	}

	// 7. Send request after shutdown -> expects error (InvalidRequest)
	hoverPostShutdown, err := editorConn.Call(ctx, "textDocument/hover", HoverParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
		},
	})
	if err != nil {
		t.Fatalf("hover post shutdown call failed: %v", err)
	}
	if !hoverPostShutdown.IsError() || hoverPostShutdown.Error.Code != jsonrpc2.InvalidRequest {
		t.Errorf("expected InvalidRequest error post-shutdown, got: %+v", hoverPostShutdown.Error)
	}

	// 8. Send exit notification -> server should exit with code 0 (since shutdown was received)
	err = editorConn.Notify(ctx, "exit", nil)
	if err != nil {
		t.Fatalf("Notify exit failed: %v", err)
	}

	// Give it a moment to run handler and process exit
	time.Sleep(50 * time.Millisecond)

	if !exitCalled {
		t.Error("expected osExit to be called")
	}
	if exitCode != 0 {
		t.Errorf("expected exit code 0, got %d", exitCode)
	}
}

func TestLSPX_ServerExitWithoutShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var exitCode int
	var exitCalled bool
	origExit := osExit
	osExit = func(code int) {
		exitCode = code
		exitCalled = true
	}
	defer func() {
		osExit = origExit
	}()

	goplsClientPipe, goplsServerPipe := newPipePair()
	_ = startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// Send exit notification without shutdown
	err = editorConn.Notify(ctx, "exit", nil)
	if err != nil {
		t.Fatalf("Notify exit failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	if !exitCalled {
		t.Error("expected osExit to be called")
	}
	if exitCode != 1 {
		t.Errorf("expected exit code 1, got %d", exitCode)
	}
}

func TestLSPX_ServerNotificationFiltering(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// We'll receive notifications forwarded to the editor here
	receivedForwardedNotifications := make(chan string, 10)

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorHandler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.IsNotification() {
			receivedForwardedNotifications <- req.Method
		}
		return nil, nil
	})

	editorConn := jsonrpc2.NewConn(editorLSP, editorHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// At this stage, server is stateUninitialized.
	// Let's send a notification from backend (goplsConn). It should be dropped.
	_ = goplsConn.Notify(ctx, "window/showMessage", map[string]any{"message": "drop me"})
	_ = goplsConn.Notify(ctx, "custom/uninitializedNotification", map[string]any{})

	time.Sleep(50 * time.Millisecond)
	select {
	case method := <-receivedForwardedNotifications:
		t.Fatalf("expected no notifications in stateUninitialized, got: %s", method)
	default:
	}

	// Now we transition server to stateInitializing. To simulate notifications during
	// initialization, we can set state to stateInitializing programmatically for testing,
	// or we can invoke a notification from backend while the initialize request is in progress.
	// Since we have direct access to server, we can just set state under lock for testing!
	server.mu.Lock()
	server.state = stateInitializing
	server.mu.Unlock()

	// Send allowed and disallowed notifications from backend
	_ = goplsConn.Notify(ctx, "window/showMessage", map[string]any{"message": "allow me"})
	_ = goplsConn.Notify(ctx, "custom/disallowedNotification", map[string]any{})

	time.Sleep(50 * time.Millisecond)

	// We expect to only receive "window/showMessage"
	select {
	case method := <-receivedForwardedNotifications:
		if method != "window/showMessage" {
			t.Errorf("expected window/showMessage, got: %s", method)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("expected to receive window/showMessage notification")
	}

	// Ensure no other notification was received
	select {
	case method := <-receivedForwardedNotifications:
		t.Errorf("unexpected notification received: %s", method)
	default:
	}

	// Now transition to stateInitialized
	server.mu.Lock()
	server.state = stateInitialized
	server.mu.Unlock()

	// Send notifications from backend. All should be forwarded now.
	_ = goplsConn.Notify(ctx, "custom/anyNotification", map[string]any{})

	select {
	case method := <-receivedForwardedNotifications:
		if method != "custom/anyNotification" {
			t.Errorf("expected custom/anyNotification, got: %s", method)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("expected to receive custom/anyNotification notification")
	}
}

func TestLSPX_ServerRequestForwarding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	receivedRequests := make(chan *jsonrpc2.Request, 5)
	var editorRespondError bool

	editorHandler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		if !req.IsNotification() {
			receivedRequests <- req
			if editorRespondError {
				return nil, jsonrpc2.NewError(jsonrpc2.InternalError, "editor error")
			}
			return map[string]any{"status": "ok"}, nil
		}
		return nil, nil
	})

	editorConn := jsonrpc2.NewConn(editorLSP, editorHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Try sending request from backend while server is stateUninitialized -> expects error CodeServerNotInitialized
	resp, err := goplsConn.Call(ctx, "client/registerCapability", map[string]any{"id": "test-id"})
	if err != nil {
		t.Fatalf("Call failed: %v", err)
	}
	if !resp.IsError() || resp.Error.Code != CodeServerNotInitialized {
		t.Errorf("expected CodeServerNotInitialized (-32002), got: %+v", resp.Error)
	}

	// 2. Initialize the server from editor client
	_, err = editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 3. Send client/registerCapability from backend -> should be forwarded to editor
	regParams := map[string]any{
		"registrations": []map[string]any{
			{
				"id":     "reg-1",
				"method": "textDocument/willSaveWaitUntil",
			},
		},
	}

	var callResult json.RawMessage
	doneChan := make(chan error, 1)
	go func() {
		resp, err := goplsConn.Call(ctx, "client/registerCapability", regParams)
		if err != nil {
			doneChan <- err
			return
		}
		callResult = resp.Result
		doneChan <- nil
	}()

	// Check that editor receives it
	select {
	case req := <-receivedRequests:
		if req.Method != "client/registerCapability" {
			t.Errorf("expected client/registerCapability, got %s", req.Method)
		}
		var receivedParams map[string]any
		if err := json.Unmarshal(req.Params, &receivedParams); err != nil {
			t.Fatalf("unmarshal received params: %v", err)
		}
		regs := receivedParams["registrations"].([]any)
		if len(regs) != 1 || regs[0].(map[string]any)["id"] != "reg-1" {
			t.Errorf("unexpected params: %+v", receivedParams)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for request to be forwarded to editor")
	}

	// Wait for call to complete
	if err := <-doneChan; err != nil {
		t.Fatalf("Call from backend failed: %v", err)
	}

	// Verify that the response from the editor was returned to the backend
	var status struct{ Status string }
	if err := json.Unmarshal(callResult, &status); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if status.Status != "ok" {
		t.Errorf("expected status 'ok', got %q", status.Status)
	}

	// 4. Send client/unregisterCapability with error response from editor
	editorRespondError = true
	unregParams := map[string]any{
		"unregisterations": []map[string]any{
			{
				"id":     "reg-1",
				"method": "textDocument/willSaveWaitUntil",
			},
		},
	}

	respUnreg, err := goplsConn.Call(ctx, "client/unregisterCapability", unregParams)
	if err != nil {
		t.Fatalf("Call failed: %v", err)
	}
	if !respUnreg.IsError() || respUnreg.Error.Code != jsonrpc2.InternalError || respUnreg.Error.Message != "editor error" {
		t.Errorf("expected InternalError with 'editor error' message, got: %+v", respUnreg.Error)
	}
}

func TestLSPX_ServerTraceNotifications(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		goplsTraceValue  string
		goplsTraceCalled bool
		mu               sync.Mutex
	)

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "$/setTrace" {
			var p struct{ Value string }
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				goplsTraceValue = p.Value
				goplsTraceCalled = true
				mu.Unlock()
			}
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	receivedTraces := make(chan map[string]any, 10)

	editorHandler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == "$/logTrace" {
			var p map[string]any
			if err := json.Unmarshal(req.Params, &p); err == nil {
				receivedTraces <- p
			}
		}
		return nil, nil
	})

	editorConn := jsonrpc2.NewConn(editorLSP, editorHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Initialize with trace = "messages"
	_, err = editorConn.Call(ctx, "initialize", map[string]any{"trace": "messages"})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// Check that server's internal trace setting is updated
	server.mu.Lock()
	if server.trace != TraceMessages {
		t.Errorf("expected TraceMessages ('messages'), got %q", server.trace)
	}
	server.mu.Unlock()

	// 2. Send $/logTrace from backend with message and verbose
	logParams := map[string]any{
		"message": "some trace info",
		"verbose": "extra detailed logs here",
	}
	_ = goplsConn.Notify(ctx, "$/logTrace", logParams)

	// Since trace level is "messages", verbose field should be stripped
	select {
	case trace := <-receivedTraces:
		if trace["message"] != "some trace info" {
			t.Errorf("expected message 'some trace info', got %v", trace["message"])
		}
		if _, ok := trace["verbose"]; ok {
			t.Error("expected verbose field to be stripped")
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("timeout waiting for trace notification to editor")
	}

	// 3. Send $/setTrace notification from editor to server changing trace to "verbose"
	err = editorConn.Notify(ctx, "$/setTrace", map[string]any{"value": "verbose"})
	if err != nil {
		t.Fatalf("Notify $/setTrace failed: %v", err)
	}

	// Give it a moment to run and update state
	time.Sleep(50 * time.Millisecond)

	// Check that server's trace is now "verbose"
	server.mu.Lock()
	if server.trace != TraceVerbose {
		t.Errorf("expected trace 'verbose', got %q", server.trace)
	}
	server.mu.Unlock()

	// Check that $/setTrace was forwarded to the backend server
	mu.Lock()
	called := goplsTraceCalled
	val := goplsTraceValue
	mu.Unlock()

	if !called {
		t.Error("expected gopls mock server to receive $/setTrace")
	}
	if val != "verbose" {
		t.Errorf("expected gopls trace value 'verbose', got %q", val)
	}

	// 4. Send $/logTrace from backend -> should include verbose this time
	_ = goplsConn.Notify(ctx, "$/logTrace", logParams)

	select {
	case trace := <-receivedTraces:
		if trace["message"] != "some trace info" {
			t.Errorf("expected message 'some trace info', got %v", trace["message"])
		}
		if trace["verbose"] != "extra detailed logs here" {
			t.Errorf("expected verbose 'extra detailed logs here', got %v", trace["verbose"])
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("timeout waiting for trace notification to editor")
	}

	// 5. Change trace to "off"
	_ = editorConn.Notify(ctx, "$/setTrace", map[string]any{"value": "off"})
	time.Sleep(50 * time.Millisecond)

	// Send $/logTrace from backend -> should be dropped
	_ = goplsConn.Notify(ctx, "$/logTrace", logParams)

	time.Sleep(50 * time.Millisecond)
	select {
	case trace := <-receivedTraces:
		t.Fatalf("expected logTrace to be dropped when trace is off, got: %+v", trace)
	default:
	}
}

func TestLSPX_ServerWillSave(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		willSaveParams     *WillSaveTextDocumentParams
		willSaveWaitParams *WillSaveTextDocumentParams
		mu                 sync.Mutex
	)

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/willSave" {
			var p WillSaveTextDocumentParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				willSaveParams = &p
				mu.Unlock()
			}
		}
		if method == "textDocument/willSaveWaitUntil" {
			var p WillSaveTextDocumentParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				willSaveWaitParams = &p
				mu.Unlock()
			}
			return []TextEdit{
				{
					Range: Range{
						Start: Position{Line: 0, Character: 0},
						End:   Position{Line: 0, Character: 5},
					},
					NewText: "formatted",
				},
			}, nil
		}
		return nil, nil
	})
	defer goplsConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Initialize
	_, err = editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Open document
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// 3. Send textDocument/willSave notification
	saveParams := WillSaveTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
		Reason:       SaveReasonManual,
	}
	err = editorConn.Notify(ctx, "textDocument/willSave", saveParams)
	if err != nil {
		t.Fatalf("Notify willSave failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	p1 := willSaveParams
	mu.Unlock()
	if p1 == nil {
		t.Fatal("expected gopls backend to receive textDocument/willSave")
	}
	if p1.TextDocument.URI != "file:///mock/project/main.go" || p1.Reason != SaveReasonManual {
		t.Errorf("unexpected willSave params: %+v", p1)
	}

	// 4. Send textDocument/willSaveWaitUntil request
	resp, err := editorConn.Call(ctx, "textDocument/willSaveWaitUntil", saveParams)
	if err != nil {
		t.Fatalf("Call willSaveWaitUntil failed: %v", err)
	}
	if resp.IsError() {
		t.Fatalf("willSaveWaitUntil returned error: %+v", resp.Error)
	}

	var edits []TextEdit
	if err := json.Unmarshal(resp.Result, &edits); err != nil {
		t.Fatalf("failed to unmarshal edits result: %v", err)
	}
	if len(edits) != 1 || edits[0].NewText != "formatted" {
		t.Errorf("expected edits to contain 'formatted' edit, got: %+v", edits)
	}

	mu.Lock()
	p2 := willSaveWaitParams
	mu.Unlock()
	if p2 == nil {
		t.Fatal("expected gopls backend to receive textDocument/willSaveWaitUntil")
	}
}

func TestLSPX_ServerWillSaveCapabilitiesAndOpenState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/willSaveWaitUntil" {
			return []TextEdit{}, nil
		}
		return nil, nil
	})
	defer goplsConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Initialize with explicit capabilities set to true
	initParams := map[string]any{
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"synchronization": map[string]any{
					"willSave":          true,
					"willSaveWaitUntil": true,
				},
			},
		},
	}
	resp, err := editorConn.Call(ctx, "initialize", initParams)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if resp.IsError() {
		t.Fatalf("initialize returned error: %+v", resp.Error)
	}

	// Verify that the server capabilities advertise both
	var initResult struct {
		Capabilities struct {
			TextDocumentSync map[string]any `json:"textDocumentSync"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(resp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	tdSync := initResult.Capabilities.TextDocumentSync
	if tdSync["willSave"] != true {
		t.Errorf("expected willSave in capabilities, got: %+v", tdSync)
	}
	if tdSync["willSaveWaitUntil"] != true {
		t.Errorf("expected willSaveWaitUntil in capabilities, got: %+v", tdSync)
	}

	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Test willSave / willSaveWaitUntil when document is NOT open -> should return error
	saveParams := WillSaveTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/notopen.go"},
		Reason:       SaveReasonManual,
	}

	// For willSaveWaitUntil (request): expects error "document is not open"
	respWait, err := editorConn.Call(ctx, "textDocument/willSaveWaitUntil", saveParams)
	if err != nil {
		t.Fatalf("Call willSaveWaitUntil failed: %v", err)
	}
	if !respWait.IsError() {
		t.Error("expected willSaveWaitUntil to return an error when document is not open")
	} else if !strings.Contains(respWait.Error.Message, "not open") {
		t.Errorf("unexpected error message: %s", respWait.Error.Message)
	}

	// 3. Open document and try again -> should succeed
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/notopen.go",
			LanguageID: "go",
		},
	})

	respWait2, err := editorConn.Call(ctx, "textDocument/willSaveWaitUntil", saveParams)
	if err != nil {
		t.Fatalf("Call willSaveWaitUntil failed: %v", err)
	}
	if respWait2.IsError() {
		t.Errorf("expected willSaveWaitUntil to succeed after document is open, got error: %+v", respWait2.Error)
	}
}

func TestLSPX_ServerWillSaveCapabilitiesOmitted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})
	defer goplsConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// Initialize with capabilities set to false or omitted
	initParams := map[string]any{
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"synchronization": map[string]any{
					"willSave":          false,
					"willSaveWaitUntil": false,
				},
			},
		},
	}
	resp, err := editorConn.Call(ctx, "initialize", initParams)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if resp.IsError() {
		t.Fatalf("initialize returned error: %+v", resp.Error)
	}

	var initResult struct {
		Capabilities struct {
			TextDocumentSync map[string]any `json:"textDocumentSync"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(resp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	tdSync := initResult.Capabilities.TextDocumentSync
	if _, ok := tdSync["willSave"]; ok {
		t.Errorf("expected willSave to be omitted/nil, got: %+v", tdSync)
	}
	if _, ok := tdSync["willSaveWaitUntil"]; ok {
		t.Errorf("expected willSaveWaitUntil to be omitted/nil, got: %+v", tdSync)
	}
}

func TestLSPX_ServerDidSaveCapabilitiesAndOpenState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		didSaveParams *DidSaveTextDocumentParams
		mu            sync.Mutex
	)

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/didSave" {
			var p DidSaveTextDocumentParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				didSaveParams = &p
				mu.Unlock()
			}
		}
		return nil, nil
	})
	defer goplsConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Initialize with didSave capability set to true
	initParams := map[string]any{
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"synchronization": map[string]any{
					"didSave": true,
				},
			},
		},
	}
	resp, err := editorConn.Call(ctx, "initialize", initParams)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if resp.IsError() {
		t.Fatalf("initialize returned error: %+v", resp.Error)
	}

	// Verify that the server capabilities advertise save
	var initResult struct {
		Capabilities struct {
			TextDocumentSync map[string]any `json:"textDocumentSync"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(resp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	tdSync := initResult.Capabilities.TextDocumentSync
	if tdSync["save"] != true {
		t.Errorf("expected save in capabilities, got: %+v", tdSync)
	}

	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Open document
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// 3. Send textDocument/didSave notification
	saveText := "package main\n"
	saveParams := DidSaveTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
		Text:         &saveText,
	}
	err = editorConn.Notify(ctx, "textDocument/didSave", saveParams)
	if err != nil {
		t.Fatalf("Notify didSave failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	p1 := didSaveParams
	mu.Unlock()
	if p1 == nil {
		t.Fatal("expected gopls backend to receive textDocument/didSave")
	}
	if p1.TextDocument.URI != "file:///mock/project/main.go" || p1.Text == nil || *p1.Text != saveText {
		t.Errorf("unexpected didSave params: %+v", p1)
	}
}

func TestLSPX_ServerDidChangeAndCloseOpenState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		return nil, nil
	})
	defer goplsConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// Initialize
	_, _ = editorConn.Call(ctx, "initialize", map[string]any{})
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 1. Send textDocument/didChange before opening the file.
	changeParams := DidChangeTextDocumentParams{
		TextDocument: VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: TextDocumentIdentifier{URI: "file:///mock/project/notopen.go"},
			Version:                1,
		},
		ContentChanges: []TextDocumentContentChangeEvent{},
	}
	err = editorConn.Notify(ctx, "textDocument/didChange", changeParams)
	if err != nil {
		t.Fatalf("Notify didChange failed: %v", err)
	}

	// 2. Send textDocument/didClose before opening
	closeParams := DidCloseTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/notopen.go"},
	}
	err = editorConn.Notify(ctx, "textDocument/didClose", closeParams)
	if err != nil {
		t.Fatalf("Notify didClose failed: %v", err)
	}
}

func TestLSPX_ServerDocumentRenameAndWorkspaceOperations(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		didRenameParams  *RenameFilesParams
		willRenameParams *RenameFilesParams
		mu               sync.Mutex
	)

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "workspace/didRenameFiles" {
			var p RenameFilesParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				didRenameParams = &p
				mu.Unlock()
			}
		}
		if method == "workspace/willRenameFiles" {
			var p RenameFilesParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				willRenameParams = &p
				mu.Unlock()
			}
			return WorkspaceEdit{
				Changes: map[DocumentURI][]TextEdit{
					"file:///mock/project/renamed.go": {
						{
							Range: Range{
								Start: Position{Line: 0, Character: 0},
								End:   Position{Line: 0, Character: 0},
							},
							NewText: "// Renamed file comment\n",
						},
					},
				},
			}, nil
		}
		return nil, nil
	})
	defer goplsConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// Initialize
	_, _ = editorConn.Call(ctx, "initialize", map[string]any{})
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 1. Open document main.go
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	if !client.IsOpened("file:///mock/project/main.go") {
		t.Fatal("expected main.go to be open")
	}

	// 2. Simulate document rename from editor side: didClose old name -> didOpen new name
	err = editorConn.Notify(ctx, "textDocument/didClose", DidCloseTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
	})
	if err != nil {
		t.Fatalf("didClose failed: %v", err)
	}

	err = editorConn.Notify(ctx, "textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/renamed.go",
			LanguageID: "go",
		},
	})
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	if client.IsOpened("file:///mock/project/main.go") {
		t.Error("expected main.go to be closed after rename close notification")
	}
	if !client.IsOpened("file:///mock/project/renamed.go") {
		t.Error("expected renamed.go to be open after rename open notification")
	}

	// 3. Test workspace/didRenameFiles notification
	renameParams := RenameFilesParams{
		Files: []FileRename{
			{
				OldURI: "file:///mock/project/main.go",
				NewURI: "file:///mock/project/renamed.go",
			},
		},
	}
	err = editorConn.Notify(ctx, "workspace/didRenameFiles", renameParams)
	if err != nil {
		t.Fatalf("didRenameFiles failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	p1 := didRenameParams
	mu.Unlock()
	if p1 == nil {
		t.Fatal("expected gopls backend to receive workspace/didRenameFiles")
	}
	if len(p1.Files) != 1 || p1.Files[0].OldURI != "file:///mock/project/main.go" {
		t.Errorf("unexpected didRenameFiles params: %+v", p1)
	}

	// 4. Test workspace/willRenameFiles request
	resp, err := editorConn.Call(ctx, "workspace/willRenameFiles", renameParams)
	if err != nil {
		t.Fatalf("willRenameFiles failed: %v", err)
	}
	if resp.IsError() {
		t.Fatalf("willRenameFiles returned error: %+v", resp.Error)
	}

	var edit WorkspaceEdit
	if err := json.Unmarshal(resp.Result, &edit); err != nil {
		t.Fatalf("failed to unmarshal WorkspaceEdit result: %v", err)
	}
	if len(edit.Changes["file:///mock/project/renamed.go"]) != 1 {
		t.Errorf("expected 1 edit on renamed.go, got: %+v", edit.Changes)
	}

	mu.Lock()
	p2 := willRenameParams
	mu.Unlock()
	if p2 == nil {
		t.Fatal("expected gopls backend to receive workspace/willRenameFiles")
	}
}

func TestLSPX_ServerNotebookDocumentSynchronization(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		didOpenParams   *DidOpenNotebookDocumentParams
		didChangeParams *DidChangeNotebookDocumentParams
		didSaveParams   *DidSaveNotebookDocumentParams
		didCloseParams  *DidCloseNotebookDocumentParams
		mu              sync.Mutex
	)

	goplsClientPipe, goplsServerPipe := newPipePair()
	goplsConn := startMockServer(goplsServerPipe, func(method string, params json.RawMessage) (any, error) {
		switch method {
		case "notebookDocument/didOpen":
			var p DidOpenNotebookDocumentParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				didOpenParams = &p
				mu.Unlock()
			}
		case "notebookDocument/didChange":
			var p DidChangeNotebookDocumentParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				didChangeParams = &p
				mu.Unlock()
			}
		case "notebookDocument/didSave":
			var p DidSaveNotebookDocumentParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				didSaveParams = &p
				mu.Unlock()
			}
		case "notebookDocument/didClose":
			var p DidCloseNotebookDocumentParams
			if err := json.Unmarshal(params, &p); err == nil {
				mu.Lock()
				didCloseParams = &p
				mu.Unlock()
			}
		}
		return nil, nil
	})
	defer goplsConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return goplsClientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Initialize with notebook synchronization capability set to true
	initParams := map[string]any{
		"capabilities": map[string]any{
			"notebookDocument": map[string]any{
				"synchronization": map[string]any{
					"dynamicRegistration": true,
				},
			},
		},
	}
	resp, err := editorConn.Call(ctx, "initialize", initParams)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if resp.IsError() {
		t.Fatalf("initialize returned error: %+v", resp.Error)
	}

	// Verify notebookDocumentSync server capability was returned
	var initResult struct {
		Capabilities struct {
			NotebookDocumentSync map[string]any `json:"notebookDocumentSync"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(resp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	nbSync := initResult.Capabilities.NotebookDocumentSync
	if nbSync == nil {
		t.Fatal("expected notebookDocumentSync capability in initialize response")
	}

	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Open notebook document containing a Cell
	cellURI := "file:///mock/project/notebook_cell_1.go"
	openParams := DidOpenNotebookDocumentParams{
		NotebookDocument: NotebookDocument{
			URI:          "file:///mock/project/notebook.ipynb",
			NotebookType: "jupyter-notebook",
			Version:      1,
			Cells: []NotebookCell{
				{
					Kind:     CellKindCode,
					Document: cellURI,
				},
			},
		},
		CellTextDocuments: []TextDocumentItem{
			{
				URI:        cellURI,
				LanguageID: "go",
				Version:    1,
				Text:       "package main\n",
			},
		},
	}
	err = editorConn.Notify(ctx, "notebookDocument/didOpen", openParams)
	if err != nil {
		t.Fatalf("didOpen notebook failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	p1 := didOpenParams
	mu.Unlock()
	if p1 == nil {
		t.Fatal("expected backend to receive notebookDocument/didOpen")
	}
	if p1.NotebookDocument.URI != "file:///mock/project/notebook.ipynb" {
		t.Errorf("unexpected opened notebook URI: %s", p1.NotebookDocument.URI)
	}

	// Verify cell document is registered in openedFiles
	if !client.IsOpened(cellURI) {
		t.Error("expected cell document to be registered as opened in the client mapping")
	}

	// 3. Change notebook document cell text
	changeParams := DidChangeNotebookDocumentParams{
		NotebookDocument: VersionedNotebookDocumentIdentifier{
			URI:     "file:///mock/project/notebook.ipynb",
			Version: 2,
		},
		Change: NotebookDocumentChangeEvent{
			Cells: &NotebookDocumentCellChanges{
				TextContent: []NotebookDocumentCellContentChanges{
					{
						Document: VersionedTextDocumentIdentifier{
							TextDocumentIdentifier: TextDocumentIdentifier{URI: cellURI},
							Version:                2,
						},
						Changes: []TextDocumentContentChangeEvent{
							{
								Text: "package main\nfunc main() {}\n",
							},
						},
					},
				},
			},
		},
	}
	err = editorConn.Notify(ctx, "notebookDocument/didChange", changeParams)
	if err != nil {
		t.Fatalf("didChange notebook failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	p2 := didChangeParams
	mu.Unlock()
	if p2 == nil {
		t.Fatal("expected backend to receive notebookDocument/didChange")
	}

	// 4. Save notebook document
	saveParams := DidSaveNotebookDocumentParams{
		NotebookDocument: NotebookDocumentIdentifier{
			URI: "file:///mock/project/notebook.ipynb",
		},
	}
	err = editorConn.Notify(ctx, "notebookDocument/didSave", saveParams)
	if err != nil {
		t.Fatalf("didSave notebook failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	p3 := didSaveParams
	mu.Unlock()
	if p3 == nil {
		t.Fatal("expected backend to receive notebookDocument/didSave")
	}

	// 5. Close notebook document
	closeParams := DidCloseNotebookDocumentParams{
		NotebookDocument: NotebookDocumentIdentifier{
			URI: "file:///mock/project/notebook.ipynb",
		},
		CellTextDocuments: []TextDocumentIdentifier{
			{URI: cellURI},
		},
	}
	err = editorConn.Notify(ctx, "notebookDocument/didClose", closeParams)
	if err != nil {
		t.Fatalf("didClose notebook failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	p4 := didCloseParams
	mu.Unlock()
	if p4 == nil {
		t.Fatal("expected backend to receive notebookDocument/didClose")
	}

	// Verify cell document is unregistered
	if client.IsOpened(cellURI) {
		t.Error("expected cell document to be unregistered in client mapping after close")
	}
}

func TestLSPX_Declaration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		declCalled   bool
		responseMode string // "location", "locations", "links"
	)

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/declaration" {
			declCalled = true
			switch responseMode {
			case "location":
				return &Location{
					URI: "file:///mock/project/decl.go",
					Range: Range{
						Start: Position{Line: 5, Character: 10},
						End:   Position{Line: 5, Character: 15},
					},
				}, nil
			case "locations":
				return []Location{
					{
						URI: "file:///mock/project/decl1.go",
						Range: Range{
							Start: Position{Line: 5, Character: 10},
							End:   Position{Line: 5, Character: 15},
						},
					},
				}, nil
			case "links":
				return []LocationLink{
					{
						TargetURI: "file:///mock/project/decl_link.go",
						TargetRange: Range{
							Start: Position{Line: 10, Character: 0},
							End:   Position{Line: 12, Character: 0},
						},
						TargetSelectionRange: Range{
							Start: Position{Line: 11, Character: 5},
							End:   Position{Line: 11, Character: 10},
						},
					},
				}, nil
			}
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityDeclaration},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// Test Client.Declaration direct call: Single Location
	declCalled = false
	responseMode = "location"
	res, err := client.Declaration(ctx, &DeclarationParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("Declaration error: %v", err)
	}
	if !declCalled {
		t.Error("expected declaration to be called on mock server")
	}
	locs, ok := res.([]Location)
	if !ok {
		t.Fatalf("expected []Location, got %T", res)
	}
	if len(locs) != 1 || locs[0].URI != "file:///mock/project/decl.go" {
		t.Errorf("unexpected location result: %+v", locs)
	}

	// Test Client.Declaration direct call: Slice of LocationLinks
	declCalled = false
	responseMode = "links"
	res, err = client.Declaration(ctx, &DeclarationParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("Declaration error: %v", err)
	}
	links, ok := res.([]LocationLink)
	if !ok {
		t.Fatalf("expected []LocationLink, got %T", res)
	}
	if len(links) != 1 || links[0].TargetURI != "file:///mock/project/decl_link.go" {
		t.Errorf("unexpected location links result: %+v", links)
	}

	// Now verify the Multiplexing Server routing textDocument/declaration
	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Verify capability declarationProvider is present in initialize response
	initResp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}
	var initResult struct {
		Capabilities struct {
			DeclarationProvider bool `json:"declarationProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.DeclarationProvider {
		t.Error("expected declarationProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Call textDocument/declaration through the server
	declCalled = false
	responseMode = "location"
	declParams := DeclarationParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/declaration", declParams)
	if err != nil {
		t.Fatalf("textDocument/declaration failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/declaration returned error: %+v", serverResp.Error)
	}
	if !declCalled {
		t.Error("expected declaration to be called on mock server through the multiplexer server")
	}

	// Parse server response
	var gotLocs []Location
	if err := json.Unmarshal(serverResp.Result, &gotLocs); err != nil {
		t.Fatalf("failed to unmarshal server declaration result: %v", err)
	}
	if len(gotLocs) != 1 || gotLocs[0].URI != "file:///mock/project/decl.go" {
		t.Errorf("unexpected locations returned by server: %+v", gotLocs)
	}
}

func TestLSPX_Definition(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		defCalled    bool
		responseMode string // "location", "locations", "links"
	)

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/definition" {
			defCalled = true
			switch responseMode {
			case "location":
				return &Location{
					URI: "file:///mock/project/def.go",
					Range: Range{
						Start: Position{Line: 5, Character: 10},
						End:   Position{Line: 5, Character: 15},
					},
				}, nil
			case "locations":
				return []Location{
					{
						URI: "file:///mock/project/def1.go",
						Range: Range{
							Start: Position{Line: 5, Character: 10},
							End:   Position{Line: 5, Character: 15},
						},
					},
				}, nil
			case "links":
				return []LocationLink{
					{
						TargetURI: "file:///mock/project/def_link.go",
						TargetRange: Range{
							Start: Position{Line: 10, Character: 0},
							End:   Position{Line: 12, Character: 0},
						},
						TargetSelectionRange: Range{
							Start: Position{Line: 11, Character: 5},
							End:   Position{Line: 11, Character: 10},
						},
					},
				}, nil
			}
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityDefinition},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// Test Client.Definition direct call: Single Location
	defCalled = false
	responseMode = "location"
	res, err := client.Definition(ctx, &DefinitionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("Definition error: %v", err)
	}
	if !defCalled {
		t.Error("expected definition to be called on mock server")
	}
	locs, ok := res.([]Location)
	if !ok {
		t.Fatalf("expected []Location, got %T", res)
	}
	if len(locs) != 1 || locs[0].URI != "file:///mock/project/def.go" {
		t.Errorf("unexpected location result: %+v", locs)
	}

	// Test Client.Definition direct call: Slice of LocationLinks
	defCalled = false
	responseMode = "links"
	res, err = client.Definition(ctx, &DefinitionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("Definition error: %v", err)
	}
	links, ok := res.([]LocationLink)
	if !ok {
		t.Fatalf("expected []LocationLink, got %T", res)
	}
	if len(links) != 1 || links[0].TargetURI != "file:///mock/project/def_link.go" {
		t.Errorf("unexpected location links result: %+v", links)
	}

	// Now verify the Multiplexing Server routing textDocument/definition
	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Verify capability definitionProvider is present in initialize response
	initResp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}
	var initResult struct {
		Capabilities struct {
			DefinitionProvider bool `json:"definitionProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.DefinitionProvider {
		t.Error("expected definitionProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Call textDocument/definition through the server
	defCalled = false
	responseMode = "location"
	defParams := DefinitionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/definition", defParams)
	if err != nil {
		t.Fatalf("textDocument/definition failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/definition returned error: %+v", serverResp.Error)
	}
	if !defCalled {
		t.Error("expected definition to be called on mock server through the multiplexer server")
	}

	// Parse server response
	var gotLocs []Location
	if err := json.Unmarshal(serverResp.Result, &gotLocs); err != nil {
		t.Fatalf("failed to unmarshal server definition result: %v", err)
	}
	if len(gotLocs) != 1 || gotLocs[0].URI != "file:///mock/project/def.go" {
		t.Errorf("unexpected locations returned by server: %+v", gotLocs)
	}
}

func TestLSPX_TypeDefinition(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		typeDefCalled bool
		responseMode  string // "location", "locations", "links"
	)

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/typeDefinition" {
			typeDefCalled = true
			switch responseMode {
			case "location":
				return &Location{
					URI: "file:///mock/project/typedef.go",
					Range: Range{
						Start: Position{Line: 5, Character: 10},
						End:   Position{Line: 5, Character: 15},
					},
				}, nil
			case "locations":
				return []Location{
					{
						URI: "file:///mock/project/typedef1.go",
						Range: Range{
							Start: Position{Line: 5, Character: 10},
							End:   Position{Line: 5, Character: 15},
						},
					},
				}, nil
			case "links":
				return []LocationLink{
					{
						TargetURI: "file:///mock/project/typedef_link.go",
						TargetRange: Range{
							Start: Position{Line: 10, Character: 0},
							End:   Position{Line: 12, Character: 0},
						},
						TargetSelectionRange: Range{
							Start: Position{Line: 11, Character: 5},
							End:   Position{Line: 11, Character: 10},
						},
					},
				}, nil
			}
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityTypeDefinition},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// Test Client.TypeDefinition direct call: Single Location
	typeDefCalled = false
	responseMode = "location"
	res, err := client.TypeDefinition(ctx, &TypeDefinitionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("TypeDefinition error: %v", err)
	}
	if !typeDefCalled {
		t.Error("expected typeDefinition to be called on mock server")
	}
	locs, ok := res.([]Location)
	if !ok {
		t.Fatalf("expected []Location, got %T", res)
	}
	if len(locs) != 1 || locs[0].URI != "file:///mock/project/typedef.go" {
		t.Errorf("unexpected location result: %+v", locs)
	}

	// Test Client.TypeDefinition direct call: Slice of LocationLinks
	typeDefCalled = false
	responseMode = "links"
	res, err = client.TypeDefinition(ctx, &TypeDefinitionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("TypeDefinition error: %v", err)
	}
	links, ok := res.([]LocationLink)
	if !ok {
		t.Fatalf("expected []LocationLink, got %T", res)
	}
	if len(links) != 1 || links[0].TargetURI != "file:///mock/project/typedef_link.go" {
		t.Errorf("unexpected location links result: %+v", links)
	}

	// Now verify the Multiplexing Server routing textDocument/typeDefinition
	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Verify capability typeDefinitionProvider is present in initialize response
	initResp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}
	var initResult struct {
		Capabilities struct {
			TypeDefinitionProvider bool `json:"typeDefinitionProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.TypeDefinitionProvider {
		t.Error("expected typeDefinitionProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Call textDocument/typeDefinition through the server
	typeDefCalled = false
	responseMode = "location"
	typeDefParams := TypeDefinitionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/typeDefinition", typeDefParams)
	if err != nil {
		t.Fatalf("textDocument/typeDefinition failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/typeDefinition returned error: %+v", serverResp.Error)
	}
	if !typeDefCalled {
		t.Error("expected typeDefinition to be called on mock server through the multiplexer server")
	}

	// Parse server response
	var gotLocs []Location
	if err := json.Unmarshal(serverResp.Result, &gotLocs); err != nil {
		t.Fatalf("failed to unmarshal server typeDefinition result: %v", err)
	}
	if len(gotLocs) != 1 || gotLocs[0].URI != "file:///mock/project/typedef.go" {
		t.Errorf("unexpected locations returned by server: %+v", gotLocs)
	}
}

func TestLSPX_CallHierarchy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var prepareCalled bool

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/prepareCallHierarchy" {
			prepareCalled = true
			return []CallHierarchyItem{
				{
					Name:           "myFunc",
					Kind:           SymbolKindFunction,
					URI:            "file:///mock/project/main.go",
					Range:          Range{Start: Position{Line: 10, Character: 0}, End: Position{Line: 12, Character: 0}},
					SelectionRange: Range{Start: Position{Line: 10, Character: 5}, End: Position{Line: 10, Character: 11}},
				},
			}, nil
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityCallHierarchy},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// Test Client.PrepareCallHierarchy direct call
	prepareCalled = false
	res, err := client.PrepareCallHierarchy(ctx, &CallHierarchyPrepareParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 10, Character: 6},
		},
	})
	if err != nil {
		t.Fatalf("PrepareCallHierarchy error: %v", err)
	}
	if !prepareCalled {
		t.Error("expected prepareCallHierarchy to be called on mock server")
	}
	if len(res) != 1 || res[0].Name != "myFunc" {
		t.Errorf("unexpected call hierarchy items: %+v", res)
	}

	// Now verify the Multiplexing Server routing textDocument/prepareCallHierarchy
	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Verify capability callHierarchyProvider is present in initialize response
	initResp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}
	var initResult struct {
		Capabilities struct {
			CallHierarchyProvider bool `json:"callHierarchyProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.CallHierarchyProvider {
		t.Error("expected callHierarchyProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Call textDocument/prepareCallHierarchy through the server
	prepareCalled = false
	prepareParams := CallHierarchyPrepareParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 10, Character: 6},
		},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/prepareCallHierarchy", prepareParams)
	if err != nil {
		t.Fatalf("textDocument/prepareCallHierarchy failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/prepareCallHierarchy returned error: %+v", serverResp.Error)
	}
	if !prepareCalled {
		t.Error("expected prepareCallHierarchy to be called on mock server through the multiplexer server")
	}

	// Parse server response
	var gotItems []CallHierarchyItem
	if err := json.Unmarshal(serverResp.Result, &gotItems); err != nil {
		t.Fatalf("failed to unmarshal server prepareCallHierarchy result: %v", err)
	}
	if len(gotItems) != 1 || gotItems[0].Name != "myFunc" {
		t.Errorf("unexpected call hierarchy items returned by server: %+v", gotItems)
	}
}

func TestLSPX_Implementation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		implCalled   bool
		responseMode string // "location", "locations", "links"
	)

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/implementation" {
			implCalled = true
			switch responseMode {
			case "location":
				return &Location{
					URI: "file:///mock/project/impl.go",
					Range: Range{
						Start: Position{Line: 5, Character: 10},
						End:   Position{Line: 5, Character: 15},
					},
				}, nil
			case "locations":
				return []Location{
					{
						URI: "file:///mock/project/impl1.go",
						Range: Range{
							Start: Position{Line: 5, Character: 10},
							End:   Position{Line: 5, Character: 15},
						},
					},
				}, nil
			case "links":
				return []LocationLink{
					{
						TargetURI: "file:///mock/project/impl_link.go",
						TargetRange: Range{
							Start: Position{Line: 10, Character: 0},
							End:   Position{Line: 12, Character: 0},
						},
						TargetSelectionRange: Range{
							Start: Position{Line: 11, Character: 5},
							End:   Position{Line: 11, Character: 10},
						},
					},
				}, nil
			}
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityImplementation},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// Test Client.Implementation direct call: Single Location
	implCalled = false
	responseMode = "location"
	res, err := client.Implementation(ctx, &ImplementationParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("Implementation error: %v", err)
	}
	if !implCalled {
		t.Error("expected implementation to be called on mock server")
	}
	locs, ok := res.([]Location)
	if !ok {
		t.Fatalf("expected []Location, got %T", res)
	}
	if len(locs) != 1 || locs[0].URI != "file:///mock/project/impl.go" {
		t.Errorf("unexpected location result: %+v", locs)
	}

	// Test Client.Implementation direct call: Slice of LocationLinks
	implCalled = false
	responseMode = "links"
	res, err = client.Implementation(ctx, &ImplementationParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("Implementation error: %v", err)
	}
	links, ok := res.([]LocationLink)
	if !ok {
		t.Fatalf("expected []LocationLink, got %T", res)
	}
	if len(links) != 1 || links[0].TargetURI != "file:///mock/project/impl_link.go" {
		t.Errorf("unexpected location links result: %+v", links)
	}

	// Now verify the Multiplexing Server routing textDocument/implementation
	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// 1. Verify capability implementationProvider is present in initialize response
	initResp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}
	var initResult struct {
		Capabilities struct {
			ImplementationProvider bool `json:"implementationProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.ImplementationProvider {
		t.Error("expected implementationProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// 2. Call textDocument/implementation through the server
	implCalled = false
	responseMode = "location"
	implParams := ImplementationParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/implementation", implParams)
	if err != nil {
		t.Fatalf("textDocument/implementation failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/implementation returned error: %+v", serverResp.Error)
	}
	if !implCalled {
		t.Error("expected implementation to be called on mock server through the multiplexer server")
	}

	// Parse server response
	var gotLocs []Location
	if err := json.Unmarshal(serverResp.Result, &gotLocs); err != nil {
		t.Fatalf("failed to unmarshal server implementation result: %v", err)
	}
	if len(gotLocs) != 1 || gotLocs[0].URI != "file:///mock/project/impl.go" {
		t.Errorf("unexpected locations returned by server: %+v", gotLocs)
	}
}

func TestLSPX_CallHierarchyCalls(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var incomingCalled, outgoingCalled bool

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "callHierarchy/incomingCalls" {
			incomingCalled = true
			return []CallHierarchyIncomingCall{
				{
					From: CallHierarchyItem{
						Name: "callerFunc",
						Kind: SymbolKindFunction,
						URI:  "file:///mock/project/main.go",
					},
					FromRanges: []Range{
						{Start: Position{Line: 15, Character: 2}, End: Position{Line: 15, Character: 12}},
					},
				},
			}, nil
		}
		if method == "callHierarchy/outgoingCalls" {
			outgoingCalled = true
			return []CallHierarchyOutgoingCall{
				{
					To: CallHierarchyItem{
						Name: "calleeFunc",
						Kind: SymbolKindFunction,
						URI:  "file:///mock/project/main.go",
					},
					FromRanges: []Range{
						{Start: Position{Line: 11, Character: 2}, End: Position{Line: 11, Character: 12}},
					},
				},
			}, nil
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityCallHierarchy},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	item := CallHierarchyItem{
		Name: "myFunc",
		Kind: SymbolKindFunction,
		URI:  "file:///mock/project/main.go",
	}

	// 1. Direct Client calls
	incoming, err := client.IncomingCalls(ctx, &CallHierarchyIncomingCallsParams{Item: item})
	if err != nil {
		t.Fatalf("IncomingCalls error: %v", err)
	}
	if !incomingCalled {
		t.Error("expected incomingCalls to be called on mock server")
	}
	if len(incoming) != 1 || incoming[0].From.Name != "callerFunc" {
		t.Errorf("unexpected incoming result: %+v", incoming)
	}

	outgoing, err := client.OutgoingCalls(ctx, &CallHierarchyOutgoingCallsParams{Item: item})
	if err != nil {
		t.Fatalf("OutgoingCalls error: %v", err)
	}
	if !outgoingCalled {
		t.Error("expected outgoingCalls to be called on mock server")
	}
	if len(outgoing) != 1 || outgoing[0].To.Name != "calleeFunc" {
		t.Errorf("unexpected outgoing result: %+v", outgoing)
	}
}

func TestLSPX_TypeHierarchy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var prepareCalled, supertypesCalled, subtypesCalled bool

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/prepareTypeHierarchy" {
			prepareCalled = true
			return []TypeHierarchyItem{
				{
					Name: "MyClass",
					Kind: SymbolKindClass,
					URI:  "file:///mock/project/main.go",
				},
			}, nil
		}
		if method == "typeHierarchy/supertypes" {
			supertypesCalled = true
			return []TypeHierarchyItem{
				{
					Name: "ParentClass",
					Kind: SymbolKindClass,
					URI:  "file:///mock/project/main.go",
				},
			}, nil
		}
		if method == "typeHierarchy/subtypes" {
			subtypesCalled = true
			return []TypeHierarchyItem{
				{
					Name: "ChildClass",
					Kind: SymbolKindClass,
					URI:  "file:///mock/project/main.go",
				},
			}, nil
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityTypeHierarchy},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// 1. Test Prepare
	pre, err := client.PrepareTypeHierarchy(ctx, &TypeHierarchyPrepareParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 2},
		},
	})
	if err != nil {
		t.Fatalf("PrepareTypeHierarchy error: %v", err)
	}
	if !prepareCalled {
		t.Error("expected prepareTypeHierarchy to be called")
	}
	if len(pre) != 1 || pre[0].Name != "MyClass" {
		t.Fatalf("unexpected prepare result: %+v", pre)
	}

	item := pre[0]

	// 2. Test Supertypes
	supers, err := client.Supertypes(ctx, &TypeHierarchySupertypesParams{Item: item})
	if err != nil {
		t.Fatalf("Supertypes error: %v", err)
	}
	if !supertypesCalled {
		t.Error("expected supertypes to be called")
	}
	if len(supers) != 1 || supers[0].Name != "ParentClass" {
		t.Errorf("unexpected supertypes result: %+v", supers)
	}

	// 3. Test Subtypes
	subs, err := client.Subtypes(ctx, &TypeHierarchySubtypesParams{Item: item})
	if err != nil {
		t.Fatalf("Subtypes error: %v", err)
	}
	if !subtypesCalled {
		t.Error("expected subtypes to be called")
	}
	if len(subs) != 1 || subs[0].Name != "ChildClass" {
		t.Errorf("unexpected subtypes result: %+v", subs)
	}
}

func TestLSPX_DocumentHighlight(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var highlightCalled bool

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/documentHighlight" {
			highlightCalled = true
			return []DocumentHighlight{
				{
					Range: Range{
						Start: Position{Line: 1, Character: 2},
						End:   Position{Line: 1, Character: 10},
					},
					Kind: DocumentHighlightKindRead,
				},
			}, nil
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityDocumentHighlight},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// 1. Test Client.DocumentHighlight direct call
	res, err := client.DocumentHighlight(ctx, &DocumentHighlightParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 5},
		},
	})
	if err != nil {
		t.Fatalf("DocumentHighlight error: %v", err)
	}
	if !highlightCalled {
		t.Error("expected textDocument/documentHighlight to be called on mock server")
	}
	if len(res) != 1 || res[0].Kind != DocumentHighlightKindRead {
		t.Errorf("unexpected highlight result: %+v", res)
	}

	// 2. Test Server routing
	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// Verify capability is present in initialize response
	initResp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}
	var initResult struct {
		Capabilities struct {
			DocumentHighlightProvider bool `json:"documentHighlightProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.DocumentHighlightProvider {
		t.Error("expected documentHighlightProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// Reset mock server call flag
	highlightCalled = false

	// Call textDocument/documentHighlight through the server
	highlightParams := DocumentHighlightParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
			Position:     Position{Line: 1, Character: 5},
		},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/documentHighlight", highlightParams)
	if err != nil {
		t.Fatalf("textDocument/documentHighlight failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/documentHighlight returned error: %+v", serverResp.Error)
	}
	if !highlightCalled {
		t.Error("expected textDocument/documentHighlight to be called on mock server through the multiplexer server")
	}

	var gotHighlights []DocumentHighlight
	if err := json.Unmarshal(serverResp.Result, &gotHighlights); err != nil {
		t.Fatalf("failed to unmarshal server documentHighlight result: %v", err)
	}
	if len(gotHighlights) != 1 || gotHighlights[0].Kind != DocumentHighlightKindRead {
		t.Errorf("unexpected highlights from server response: %+v", gotHighlights)
	}
}

func TestLSPX_DocumentLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var linkCalled, resolveCalled bool

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/documentLink" {
			linkCalled = true
			return []DocumentLink{
				{
					Range: Range{
						Start: Position{Line: 1, Character: 2},
						End:   Position{Line: 1, Character: 10},
					},
					Data: "my-link-data",
				},
			}, nil
		}
		if method == "documentLink/resolve" {
			resolveCalled = true
			var link DocumentLink
			if err := json.Unmarshal(params, &link); err != nil {
				return nil, err
			}
			if link.Data != "my-link-data" {
				return nil, fmt.Errorf("unexpected link data: %v", link.Data)
			}
			link.Target = "https://google.com"
			return link, nil
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "test-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityDocumentLink},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// 1. Test Client.DocumentLink direct call
	links, err := client.DocumentLink(ctx, &DocumentLinkParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
	})
	if err != nil {
		t.Fatalf("DocumentLink error: %v", err)
	}
	if !linkCalled {
		t.Error("expected textDocument/documentLink to be called on mock server")
	}
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got: %d", len(links))
	}

	// 2. Test Client.ResolveDocumentLink direct call
	resolved, err := client.ResolveDocumentLink(ctx, &links[0])
	if err != nil {
		t.Fatalf("ResolveDocumentLink error: %v", err)
	}
	if !resolveCalled {
		t.Error("expected documentLink/resolve to be called on mock server")
	}
	if resolved.Target != "https://google.com" {
		t.Errorf("unexpected resolved target: %s", resolved.Target)
	}

	// 3. Test Server routing
	serverClientPipe, serverProxyPipe := newPipePair()
	server := NewServer(serverProxyPipe, client)
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(serverClientPipe)},
		w:      &lspWriter{w: serverClientPipe},
		closer: serverClientPipe.Close,
	}

	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	go func() {
		_ = server.Serve(ctx)
	}()

	// Verify capability is present in initialize response
	initResp, err := editorConn.Call(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}
	var initResult struct {
		Capabilities struct {
			DocumentLinkProvider struct {
				ResolveProvider bool `json:"resolveProvider"`
			} `json:"documentLinkProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.DocumentLinkProvider.ResolveProvider {
		t.Error("expected documentLinkProvider.resolveProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// Reset mock server call flags
	linkCalled = false
	resolveCalled = false

	// Call textDocument/documentLink through the server
	linkParams := DocumentLinkParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/documentLink", linkParams)
	if err != nil {
		t.Fatalf("textDocument/documentLink failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/documentLink returned error: %+v", serverResp.Error)
	}
	if !linkCalled {
		t.Error("expected textDocument/documentLink to be called on mock server through the multiplexer server")
	}

	var gotLinks []DocumentLink
	if err := json.Unmarshal(serverResp.Result, &gotLinks); err != nil {
		t.Fatalf("failed to unmarshal server documentLink result: %v", err)
	}
	if len(gotLinks) != 1 {
		t.Fatalf("unexpected links length from server response: %+v", gotLinks)
	}

	// Call documentLink/resolve through the server
	serverResolveResp, err := editorConn.Call(ctx, "documentLink/resolve", gotLinks[0])
	if err != nil {
		t.Fatalf("documentLink/resolve failed: %v", err)
	}
	if serverResolveResp.IsError() {
		t.Fatalf("documentLink/resolve returned error: %+v", serverResolveResp.Error)
	}
	if !resolveCalled {
		t.Error("expected documentLink/resolve to be called on mock server through the multiplexer server")
	}

	var gotResolved DocumentLink
	if err := json.Unmarshal(serverResolveResp.Result, &gotResolved); err != nil {
		t.Fatalf("failed to unmarshal server documentLink resolve result: %v", err)
	}
	if gotResolved.Target != "https://google.com" {
		t.Errorf("unexpected target from server resolved response: %+v", gotResolved)
	}
}

func TestMarkupContentJSON(t *testing.T) {
	// Case 1: MarkupContent
	markupJSON := `{"kind": "markdown", "value": "# Title\nContent"}`
	var contents1 MarkupContent
	if err := json.Unmarshal([]byte(markupJSON), &contents1); err != nil {
		t.Fatalf("failed to unmarshal MarkupContent: %v", err)
	}
	if contents1.Kind != MarkupKindMarkdown || contents1.Value != "# Title\nContent" {
		t.Errorf("unexpected contents1: %+v", contents1)
	}

	// Case 2: single MarkedString (string literal)
	stringJSON := `"plain string"`
	var contents2 MarkupContent
	if err := json.Unmarshal([]byte(stringJSON), &contents2); err != nil {
		t.Fatalf("failed to unmarshal string literal MarkedString: %v", err)
	}
	if contents2.Kind != MarkupKindPlainText || contents2.Value != "plain string" {
		t.Errorf("unexpected contents2: %+v", contents2)
	}
	if len(contents2.MarkedStrings) != 1 || contents2.MarkedStrings[0].Value != "plain string" || contents2.MarkedStrings[0].Language != "" {
		t.Errorf("unexpected MarkedStrings in contents2: %+v", contents2.MarkedStrings)
	}

	// Case 3: single MarkedString (object)
	objJSON := `{"language": "go", "value": "fmt.Println()"}`
	var contents3 MarkupContent
	if err := json.Unmarshal([]byte(objJSON), &contents3); err != nil {
		t.Fatalf("failed to unmarshal object MarkedString: %v", err)
	}
	if contents3.Kind != MarkupKindMarkdown || contents3.Value != "```go\nfmt.Println()\n```" {
		t.Errorf("unexpected contents3: %+v", contents3)
	}
	if len(contents3.MarkedStrings) != 1 || contents3.MarkedStrings[0].Value != "fmt.Println()" || contents3.MarkedStrings[0].Language != "go" {
		t.Errorf("unexpected MarkedStrings in contents3: %+v", contents3.MarkedStrings)
	}

	// Case 4: MarkedString[] (mix of string and object)
	arrJSON := `["first line", {"language": "rust", "value": "let x = 5;"}]`
	var contents4 MarkupContent
	if err := json.Unmarshal([]byte(arrJSON), &contents4); err != nil {
		t.Fatalf("failed to unmarshal MarkedString[]: %v", err)
	}
	expectedVal := "first line\n\n```rust\nlet x = 5;\n```"
	if contents4.Kind != MarkupKindMarkdown || contents4.Value != expectedVal {
		t.Errorf("unexpected contents4: %+v", contents4)
	}
	if len(contents4.MarkedStrings) != 2 ||
		contents4.MarkedStrings[0].Value != "first line" || contents4.MarkedStrings[0].Language != "" ||
		contents4.MarkedStrings[1].Value != "let x = 5;" || contents4.MarkedStrings[1].Language != "rust" {
		t.Errorf("unexpected MarkedStrings in contents4: %+v", contents4.MarkedStrings)
	}

	// Verify Marshal/Unmarshal round-trip for MarkupContent
	m1, err := json.Marshal(contents1)
	if err != nil {
		t.Fatalf("failed to marshal contents1: %v", err)
	}
	var contents1Round MarkupContent
	if err := json.Unmarshal(m1, &contents1Round); err != nil {
		t.Fatalf("failed to unmarshal roundtrip contents1: %v", err)
	}
	if contents1Round.Kind != contents1.Kind || contents1Round.Value != contents1.Value {
		t.Errorf("contents1 roundtrip mismatch: got %+v, want %+v", contents1Round, contents1)
	}

	// Verify Marshal/Unmarshal round-trip for single MarkedString (object)
	m3, err := json.Marshal(contents3)
	if err != nil {
		t.Fatalf("failed to marshal contents3: %v", err)
	}
	var contents3Round MarkupContent
	if err := json.Unmarshal(m3, &contents3Round); err != nil {
		t.Fatalf("failed to unmarshal roundtrip contents3: %v", err)
	}
	if len(contents3Round.MarkedStrings) != 1 || contents3Round.MarkedStrings[0].Language != "go" || contents3Round.MarkedStrings[0].Value != "fmt.Println()" {
		t.Errorf("contents3 roundtrip mismatch: %+v", contents3Round)
	}
}

func TestLSPX_CodeLens(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var (
		codeLensCalled bool
		resolveCalled  bool
	)

	// Mock server
	clientPipe, serverPipe := newPipePair()
	mockServer := startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		switch method {
		case "textDocument/codeLens":
			codeLensCalled = true
			return []CodeLens{
				{
					Range: Range{
						Start: Position{Line: 1, Character: 0},
						End:   Position{Line: 1, Character: 10},
					},
					Data: "some-data-payload",
				},
			}, nil
		case "codeLens/resolve":
			resolveCalled = true
			var lens CodeLens
			if err := json.Unmarshal(params, &lens); err != nil {
				return nil, err
			}
			// Verify data payload was correctly restored/unwrapped
			if lens.Data != "some-data-payload" {
				return nil, fmt.Errorf("unexpected lens.Data during resolve: %v", lens.Data)
			}
			lens.Command = &Command{
				Title:   "Run Test",
				Command: "test.run",
			}
			return lens, nil
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "lens-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityCodeLens},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Spin up server to handle RPC calls
	editorClientPipe, editorServerPipe := newPipePair()
	server := NewServer(editorServerPipe, client)
	go func() {
		_ = server.Serve(ctx)
	}()
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(editorClientPipe)},
		w:      &lspWriter{w: editorClientPipe},
		closer: editorClientPipe.Close,
	}
	var refreshCalled bool
	editorHandler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == "workspace/codeLens/refresh" {
			refreshCalled = true
			return nil, nil // void response
		}
		return nil, jsonrpc2.NewError(jsonrpc2.MethodNotFound, "method not found")
	})
	editorConn := jsonrpc2.NewConn(editorLSP, editorHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	// Initialize
	initParams := map[string]any{
		"capabilities": map[string]any{},
	}
	initResp, err := editorConn.Call(ctx, "initialize", initParams)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}

	// Unmarshal capabilities to verify codeLensProvider is returned
	var initResult struct {
		Capabilities struct {
			CodeLensProvider struct {
				ResolveProvider bool `json:"resolveProvider"`
			} `json:"codeLensProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.CodeLensProvider.ResolveProvider {
		t.Error("expected codeLensProvider.resolveProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// Open document
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// 1. Call textDocument/codeLens
	codeLensParams := CodeLensParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/codeLens", codeLensParams)
	if err != nil {
		t.Fatalf("textDocument/codeLens failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/codeLens returned error: %+v", serverResp.Error)
	}
	if !codeLensCalled {
		t.Error("expected textDocument/codeLens to be called on mock server")
	}

	var gotLenses []CodeLens
	if err := json.Unmarshal(serverResp.Result, &gotLenses); err != nil {
		t.Fatalf("failed to unmarshal server codeLens result: %v", err)
	}
	if len(gotLenses) != 1 {
		t.Fatalf("unexpected lenses length from server: %+v", gotLenses)
	}

	// 2. Call codeLens/resolve
	serverResolveResp, err := editorConn.Call(ctx, "codeLens/resolve", gotLenses[0])
	if err != nil {
		t.Fatalf("codeLens/resolve failed: %v", err)
	}
	if serverResolveResp.IsError() {
		t.Fatalf("codeLens/resolve returned error: %+v", serverResolveResp.Error)
	}
	if !resolveCalled {
		t.Error("expected codeLens/resolve to be called on mock server")
	}

	var gotResolved CodeLens
	if err := json.Unmarshal(serverResolveResp.Result, &gotResolved); err != nil {
		t.Fatalf("failed to unmarshal server resolved codeLens: %v", err)
	}
	if gotResolved.Command == nil || gotResolved.Command.Title != "Run Test" {
		t.Errorf("unexpected resolved command: %+v", gotResolved.Command)
	}

	// 3. Test workspace/codeLens/refresh request from backend server to editor
	res, err := mockServer.Call(ctx, "workspace/codeLens/refresh", nil)
	t.Logf("mockServer.Call err: %v, res: %+v", err, res)
	if err != nil {
		t.Fatalf("workspace/codeLens/refresh request failed: %v", err)
	}
	t.Logf("refreshCalled: %v", refreshCalled)
	if !refreshCalled {
		t.Error("expected workspace/codeLens/refresh to be forwarded to editor")
	}

	// 4. Test workspace/codeLens/refresh handled locally via OnRequest on the multiplexer Client
	var localRefreshCalled bool
	Handle(client, "workspace/codeLens/refresh", func(ctx context.Context, req *Empty) (Empty, error) {
		localRefreshCalled = true
		return Empty{}, nil
	})

	resLocal, err := mockServer.Call(ctx, "workspace/codeLens/refresh", nil)
	t.Logf("mockServer.Call local err: %v, res: %+v", err, resLocal)
	if err != nil {
		t.Fatalf("workspace/codeLens/refresh request locally failed: %v", err)
	}
	t.Logf("localRefreshCalled: %v", localRefreshCalled)
	if !localRefreshCalled {
		t.Error("expected workspace/codeLens/refresh to be handled locally by Client.OnRequest")
	}
}

func TestLSPX_FoldingRange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var foldingCalled bool

	// Mock server
	clientPipe, serverPipe := newPipePair()
	mockServer := startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/foldingRange" {
			foldingCalled = true
			return []FoldingRange{
				{
					StartLine: 1,
					EndLine:   5,
					Kind:      FoldingRangeKindComment,
				},
			}, nil
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "folding-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityFoldingRange},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Spin up server to handle RPC calls
	editorClientPipe, editorServerPipe := newPipePair()
	server := NewServer(editorServerPipe, client)
	go func() {
		_ = server.Serve(ctx)
	}()
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(editorClientPipe)},
		w:      &lspWriter{w: editorClientPipe},
		closer: editorClientPipe.Close,
	}
	var refreshCalled bool
	editorHandler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == "workspace/foldingRange/refresh" {
			refreshCalled = true
			return nil, nil // void response
		}
		return nil, jsonrpc2.NewError(jsonrpc2.MethodNotFound, "method not found")
	})
	editorConn := jsonrpc2.NewConn(editorLSP, editorHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	// Initialize
	initParams := map[string]any{
		"capabilities": map[string]any{},
	}
	initResp, err := editorConn.Call(ctx, "initialize", initParams)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}

	// Unmarshal capabilities to verify foldingRangeProvider is returned
	var initResult struct {
		Capabilities struct {
			FoldingRangeProvider bool `json:"foldingRangeProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.FoldingRangeProvider {
		t.Error("expected foldingRangeProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// Open document
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// Call textDocument/foldingRange
	foldingParams := FoldingRangeParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/foldingRange", foldingParams)
	if err != nil {
		t.Fatalf("textDocument/foldingRange failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/foldingRange returned error: %+v", serverResp.Error)
	}
	if !foldingCalled {
		t.Error("expected textDocument/foldingRange to be called on mock server")
	}

	var gotRanges []FoldingRange
	if err := json.Unmarshal(serverResp.Result, &gotRanges); err != nil {
		t.Fatalf("failed to unmarshal server foldingRange result: %v", err)
	}
	if len(gotRanges) != 1 {
		t.Fatalf("unexpected folding ranges length: %+v", gotRanges)
	}
	if gotRanges[0].StartLine != 1 || gotRanges[0].EndLine != 5 || gotRanges[0].Kind != FoldingRangeKindComment {
		t.Errorf("unexpected folding range details: %+v", gotRanges[0])
	}

	// Test workspace/foldingRange/refresh forwarded to editor
	_, err = mockServer.Call(ctx, "workspace/foldingRange/refresh", nil)
	if err != nil {
		t.Fatalf("workspace/foldingRange/refresh request failed: %v", err)
	}
	if !refreshCalled {
		t.Error("expected workspace/foldingRange/refresh to be forwarded to editor")
	}

	// Test workspace/foldingRange/refresh handled locally via Handle helper
	var localRefreshCalled bool
	Handle(client, "workspace/foldingRange/refresh", func(ctx context.Context, req *Empty) (Empty, error) {
		localRefreshCalled = true
		return Empty{}, nil
	})

	_, err = mockServer.Call(ctx, "workspace/foldingRange/refresh", nil)
	if err != nil {
		t.Fatalf("workspace/foldingRange/refresh request locally failed: %v", err)
	}
	if !localRefreshCalled {
		t.Error("expected workspace/foldingRange/refresh to be handled locally by Client.OnRequest")
	}
}

func TestLSPX_SelectionRange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var selectionCalled bool

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/selectionRange" {
			selectionCalled = true
			return []SelectionRange{
				{
					Range: Range{
						Start: Position{Line: 1, Character: 2},
						End:   Position{Line: 1, Character: 8},
					},
				},
			}, nil
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "selection-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilitySelectionRange},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Spin up server to handle RPC calls
	editorClientPipe, editorServerPipe := newPipePair()
	server := NewServer(editorServerPipe, client)
	go func() {
		_ = server.Serve(ctx)
	}()
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(editorClientPipe)},
		w:      &lspWriter{w: editorClientPipe},
		closer: editorClientPipe.Close,
	}
	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	// Initialize
	initParams := map[string]any{
		"capabilities": map[string]any{},
	}
	initResp, err := editorConn.Call(ctx, "initialize", initParams)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}

	// Unmarshal capabilities to verify selectionRangeProvider is returned
	var initResult struct {
		Capabilities struct {
			SelectionRangeProvider bool `json:"selectionRangeProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.SelectionRangeProvider {
		t.Error("expected selectionRangeProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// Open document
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// Call textDocument/selectionRange
	selectionParams := SelectionRangeParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
		Positions: []Position{
			{Line: 1, Character: 5},
		},
	}
	serverResp, err := editorConn.Call(ctx, "textDocument/selectionRange", selectionParams)
	if err != nil {
		t.Fatalf("textDocument/selectionRange failed: %v", err)
	}
	if serverResp.IsError() {
		t.Fatalf("textDocument/selectionRange returned error: %+v", serverResp.Error)
	}
	if !selectionCalled {
		t.Error("expected textDocument/selectionRange to be called on mock server")
	}

	var gotRanges []SelectionRange
	if err := json.Unmarshal(serverResp.Result, &gotRanges); err != nil {
		t.Fatalf("failed to unmarshal server selectionRange result: %v", err)
	}
	if len(gotRanges) != 1 {
		t.Fatalf("unexpected selection ranges length: %+v", gotRanges)
	}
	if gotRanges[0].Range.Start.Line != 1 || gotRanges[0].Range.Start.Character != 2 {
		t.Errorf("unexpected selection range details: %+v", gotRanges[0])
	}
}

func TestLSPX_DocumentSymbol(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var documentSymbolCalled int

	// Mock server
	clientPipe, serverPipe := newPipePair()
	_ = startMockServer(serverPipe, func(method string, params json.RawMessage) (any, error) {
		if method == "textDocument/documentSymbol" {
			documentSymbolCalled++
			if documentSymbolCalled == 1 {
				// Hierarchical response
				return []DocumentSymbol{
					{
						Name: "FooClass",
						Kind: SymbolKindClass,
						Range: Range{
							Start: Position{Line: 1, Character: 0},
							End:   Position{Line: 10, Character: 0},
						},
						SelectionRange: Range{
							Start: Position{Line: 1, Character: 6},
							End:   Position{Line: 1, Character: 14},
						},
						Children: []DocumentSymbol{
							{
								Name: "barMethod",
								Kind: SymbolKindMethod,
								Range: Range{
									Start: Position{Line: 2, Character: 1},
									End:   Position{Line: 5, Character: 1},
								},
								SelectionRange: Range{
									Start: Position{Line: 2, Character: 6},
									End:   Position{Line: 2, Character: 15},
								},
							},
						},
					},
				}, nil
			} else {
				// Flat response
				return []SymbolInformation{
					{
						Name: "FooVar",
						Kind: SymbolKindVariable,
						Location: Location{
							URI: "file:///mock/project/main.go",
							Range: Range{
								Start: Position{Line: 12, Character: 4},
								End:   Position{Line: 12, Character: 10},
							},
						},
					},
				}, nil
			}
		}
		return nil, nil
	})

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:         "symbol-server",
				FileTypes:    []string{"go"},
				Capabilities: []Capability{CapabilityDocumentSymbol},
			},
		},
		RootURI: "file:///mock/project",
		TestHook: func(ctx context.Context, cfg ServerConfig) (io.ReadWriteCloser, error) {
			return clientPipe, nil
		},
	}

	client, err := NewClient(ctx, opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Spin up server to handle RPC calls
	editorClientPipe, editorServerPipe := newPipePair()
	server := NewServer(editorServerPipe, client)
	go func() {
		_ = server.Serve(ctx)
	}()
	defer server.Close()

	editorLSP := &lspConn{
		r:      &lspReader{br: bufio.NewReader(editorClientPipe)},
		w:      &lspWriter{w: editorClientPipe},
		closer: editorClientPipe.Close,
	}
	editorConn := jsonrpc2.NewConn(editorLSP, jsonrpc2.NotFoundHandler)
	editorConn.Go(ctx)
	defer editorConn.Close()

	// Initialize
	initParams := map[string]any{
		"capabilities": map[string]any{},
	}
	initResp, err := editorConn.Call(ctx, "initialize", initParams)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	if initResp.IsError() {
		t.Fatalf("initialize returned error: %+v", initResp.Error)
	}

	// Unmarshal capabilities to verify documentSymbolProvider is returned
	var initResult struct {
		Capabilities struct {
			DocumentSymbolProvider bool `json:"documentSymbolProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initResult); err != nil {
		t.Fatalf("failed to unmarshal initialize result: %v", err)
	}
	if !initResult.Capabilities.DocumentSymbolProvider {
		t.Error("expected documentSymbolProvider capability to be true")
	}

	// Send initialized notification
	_ = editorConn.Notify(ctx, "initialized", map[string]any{})

	// Open document
	_ = client.DidOpen(ctx, &DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        "file:///mock/project/main.go",
			LanguageID: "go",
		},
	})

	// 1. Call textDocument/documentSymbol (expecting hierarchical results)
	symbolParams := DocumentSymbolParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
	}
	serverResp1, err := editorConn.Call(ctx, "textDocument/documentSymbol", symbolParams)
	if err != nil {
		t.Fatalf("textDocument/documentSymbol failed: %v", err)
	}
	if serverResp1.IsError() {
		t.Fatalf("textDocument/documentSymbol returned error: %+v", serverResp1.Error)
	}

	var gotSymbols []DocumentSymbol
	if err := json.Unmarshal(serverResp1.Result, &gotSymbols); err != nil {
		t.Fatalf("failed to unmarshal server hierarchical documentSymbol result: %v", err)
	}
	if len(gotSymbols) != 1 || gotSymbols[0].Name != "FooClass" {
		t.Fatalf("unexpected hierarchical document symbols result: %+v", gotSymbols)
	}
	if len(gotSymbols[0].Children) != 1 || gotSymbols[0].Children[0].Name != "barMethod" {
		t.Fatalf("unexpected hierarchical children: %+v", gotSymbols[0].Children)
	}

	// 2. Call textDocument/documentSymbol again (expecting flat results)
	serverResp2, err := editorConn.Call(ctx, "textDocument/documentSymbol", symbolParams)
	if err != nil {
		t.Fatalf("textDocument/documentSymbol (flat) failed: %v", err)
	}
	if serverResp2.IsError() {
		t.Fatalf("textDocument/documentSymbol (flat) returned error: %+v", serverResp2.Error)
	}

	var gotInfos []SymbolInformation
	if err := json.Unmarshal(serverResp2.Result, &gotInfos); err != nil {
		t.Fatalf("failed to unmarshal server flat documentSymbol result: %v", err)
	}
	if len(gotInfos) != 1 || gotInfos[0].Name != "FooVar" || gotInfos[0].Kind != SymbolKindVariable {
		t.Fatalf("unexpected flat document symbols result: %+v", gotInfos)
	}
}
