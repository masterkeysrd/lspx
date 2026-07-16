package lspx

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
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
				Contents: HoverContents{MarkupContent: &MarkupContent{Kind: "plaintext", Value: "Go docs"}},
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
				Contents: HoverContents{MarkupContent: &MarkupContent{Kind: "plaintext", Value: "Rust docs"}},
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
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
	})
	if err != nil {
		t.Fatalf("Hover Go: %v", err)
	}
	if hoverGo.Contents.MarkupContent == nil || !strings.Contains(hoverGo.Contents.MarkupContent.Value, "Go docs") {
		t.Errorf("hover.Contents = %+v, want MarkupContent with value containing %q", hoverGo.Contents, "fmt.Println")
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
		TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.rs"},
	})
	if err != nil {
		t.Fatalf("Hover Rust: %v", err)
	}
	if hoverRust.Contents.MarkupContent == nil || !strings.Contains(hoverRust.Contents.MarkupContent.Value, "Rust docs") {
		t.Errorf("hover.Contents = %+v, want MarkupContent with value containing %q", hoverRust.Contents, "std::println")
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
		if req.Method == MethodTextDocumentPublishDiagnostics {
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
				Severity: new(DiagnosticSeverityError),
				Message:  DiagnosticMessage{String: func() *string { s := "compile error"; return &s }()},
			},
		},
	}

	// Gopls pushes diagnostics to client
	err = goplsConn.Notify(ctx, MethodTextDocumentPublishDiagnostics, diagParams)
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}

	// Wait for diagnostics to be forwarded to editor
	select {
	case diag := <-diagReceived:
		if diag.URI != diagParams.URI {
			t.Errorf("got diag URI %q, want %q", diag.URI, diagParams.URI)
		}
		if len(diag.Diagnostics) != 1 || diag.Diagnostics[0].Message.String == nil || *diag.Diagnostics[0].Message.String != "compile error" {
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

	// 2. Send an unhandled request method (e.g. textDocument/doesNotExist)
	resp, err = editorConn.Call(ctx, "textDocument/doesNotExist", map[string]any{})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	if resp == nil {
		t.Fatal("expected response")
	}
	if !resp.IsError() {
		t.Fatalf("expected error response, got success: %+v", resp.Result)
	}
	if resp.Error.Code != -32601 { // MethodNotFound
		t.Errorf("expected MethodNotFound error for unhandled request, got: %v", resp.Error)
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
			{Name: "gopls", FileTypes: []string{"go"}, Capabilities: []Capability{CapabilityHoverProvider}},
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
			TextDocument: TextDocumentIdentifier{URI: "file:///mock/project/main.go"},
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
		if req.Method == MethodTextDocumentPublishDiagnostics {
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
			{Message: DiagnosticMessage{String: func() *string { s := "go warning"; return &s }()}, Severity: new(DiagnosticSeverityWarning)},
		},
	}
	_ = goplsConn.Notify(ctx, MethodTextDocumentPublishDiagnostics, diag1)

	// Wait for first notification
	select {
	case diag := <-diagReceived:
		if len(diag.Diagnostics) != 1 || diag.Diagnostics[0].Message.String == nil || *diag.Diagnostics[0].Message.String != "go warning" {
			t.Fatalf("unexpected first diagnostic: %+v", diag.Diagnostics)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for first diagnostic")
	}

	// Send diagnostic from rust-analyzer
	diag2 := PublishDiagnosticsParams{
		URI: "file:///mock/project/main.go",
		Diagnostics: []Diagnostic{
			{Message: DiagnosticMessage{String: func() *string { s := "rust error"; return &s }()}, Severity: new(DiagnosticSeverityError)},
		},
	}
	_ = rustConn.Notify(ctx, MethodTextDocumentPublishDiagnostics, diag2)

	// Wait for aggregated notification (should contain BOTH diagnostics)
	select {
	case diag := <-diagReceived:
		if len(diag.Diagnostics) != 2 {
			t.Fatalf("expected 2 diagnostics aggregated, got %d: %+v", len(diag.Diagnostics), diag.Diagnostics)
		}
		msgs := map[string]bool{}
		if diag.Diagnostics[0].Message.String != nil {
			msgs[*diag.Diagnostics[0].Message.String] = true
		}
		if diag.Diagnostics[1].Message.String != nil {
			msgs[*diag.Diagnostics[1].Message.String] = true
		}
		if !msgs["go warning"] || !msgs["rust error"] {
			t.Errorf("expected diagnostics to contain both 'go warning' and 'rust error', got %v", msgs)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for aggregated diagnostic")
	}
}

func TestLSPX_InitializationOptions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var receivedInitOpts json.RawMessage

	goplsClientPipe, goplsServerPipe := newPipePair()

	rpcHandler := jsonrpc2.HandlerFunc(func(cCtx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == "initialize" {
			var params InitializeParams
			if err := json.Unmarshal(req.Params, &params); err != nil {
				return nil, err
			}
			if params.InitializationOptions != nil {
				receivedInitOpts = *params.InitializationOptions
			}
			return map[string]any{
				"capabilities": map[string]any{},
			}, nil
		}
		if req.Method == "initialized" {
			return nil, nil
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

	initOpts := map[string]any{
		"staticcheck":      true,
		"directoryFilters": []string{"-vendor"},
		"analyses": map[string]bool{
			"unusedparams": true,
		},
	}

	opts := ClientOptions{
		Servers: []ServerConfig{
			{
				Name:                  "gopls",
				FileTypes:             []string{"go"},
				InitializationOptions: initOpts,
			},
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

	if receivedInitOpts == nil {
		t.Fatal("expected initializationOptions to be received by server, got nil")
	}

	var received map[string]any
	if err := json.Unmarshal(receivedInitOpts, &received); err != nil {
		t.Fatalf("failed to unmarshal received initializationOptions: %v", err)
	}

	if received["staticcheck"] != true {
		t.Errorf("expected staticcheck=true, got %v", received["staticcheck"])
	}

	filters, ok := received["directoryFilters"].([]any)
	if !ok || len(filters) != 1 || filters[0] != "-vendor" {
		t.Errorf("expected directoryFilters=[\"-vendor\"], got %v", received["directoryFilters"])
	}
}

func TestLSPX_InitializationOptionsNil(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var receivedInitOpts *json.RawMessage

	goplsClientPipe, goplsServerPipe := newPipePair()

	rpcHandler := jsonrpc2.HandlerFunc(func(cCtx context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method == "initialize" {
			var params InitializeParams
			if err := json.Unmarshal(req.Params, &params); err != nil {
				return nil, err
			}
			receivedInitOpts = params.InitializationOptions
			return map[string]any{
				"capabilities": map[string]any{},
			}, nil
		}
		if req.Method == "initialized" {
			return nil, nil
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
			{
				Name:      "gopls",
				FileTypes: []string{"go"},
				// No InitializationOptions set
			},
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

	if receivedInitOpts != nil {
		t.Errorf("expected initializationOptions to be nil when not set, got %s", string(*receivedInitOpts))
	}
}

func TestLSPX_DidChangeConfiguration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	configReceived := make(chan json.RawMessage, 2)

	goplsClientPipe, goplsServerPipe := newPipePair()
	rustClientPipe, rustServerPipe := newPipePair()

	startMockServerWithNotification := func(rwc io.ReadWriteCloser, onNotify func(method string, params json.RawMessage)) *jsonrpc2.Conn {
		rpcHandler := jsonrpc2.HandlerFunc(func(cCtx context.Context, req *jsonrpc2.Request) (any, error) {
			if req.Method == "initialize" {
				return map[string]any{
					"capabilities": map[string]any{},
				}, nil
			}
			if req.Method == "initialized" {
				return nil, nil
			}
			if req.IsNotification() {
				onNotify(req.Method, req.Params)
				return nil, nil
			}
			return nil, nil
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

	goplsConn := startMockServerWithNotification(goplsServerPipe, func(method string, params json.RawMessage) {
		if method == MethodWorkspaceDidChangeConfiguration {
			configReceived <- params
		}
	})
	defer goplsConn.Close()

	rustConn := startMockServerWithNotification(rustServerPipe, func(method string, params json.RawMessage) {
		if method == MethodWorkspaceDidChangeConfiguration {
			configReceived <- params
		}
	})
	defer rustConn.Close()

	opts := ClientOptions{
		Servers: []ServerConfig{
			{Name: "gopls", FileTypes: []string{"go"}},
			{Name: "rust-analyzer", FileTypes: []string{"rust"}},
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

	settings := map[string]any{
		"gopls": map[string]any{
			"staticcheck": true,
		},
	}
	settingsJSON, _ := json.Marshal(settings)

	err = client.DidChangeConfiguration(ctx, &DidChangeConfigurationParams{
		Settings: settingsJSON,
	})
	if err != nil {
		t.Fatalf("DidChangeConfiguration: %v", err)
	}

	// Both servers should receive the notification
	for i := 0; i < 2; i++ {
		select {
		case params := <-configReceived:
			var parsed DidChangeConfigurationParams
			if err := json.Unmarshal(params, &parsed); err != nil {
				t.Fatalf("unmarshal config params: %v", err)
			}
			var receivedSettings map[string]any
			if err := json.Unmarshal(parsed.Settings, &receivedSettings); err != nil {
				t.Fatalf("unmarshal settings: %v", err)
			}
			goplsSettings, ok := receivedSettings["gopls"].(map[string]any)
			if !ok {
				t.Fatalf("expected gopls key in settings, got %v", receivedSettings)
			}
			if goplsSettings["staticcheck"] != true {
				t.Errorf("expected staticcheck=true, got %v", goplsSettings["staticcheck"])
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("timeout waiting for didChangeConfiguration notification %d", i+1)
		}
	}
}
