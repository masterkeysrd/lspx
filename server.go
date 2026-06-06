package lspx

import (
	"bufio"
	"context"
	"encoding/json"
	"io"

	"github.com/masterkeysrd/lspx/jsonrpc2"
)

// Server is a multiplexing LSP Server that listens to editor client requests
// (e.g., over stdio) and handles them via a multiplexed Client.
type Server struct {
	client *Client
	conn   *jsonrpc2.Conn
}

// NewServer wraps the multiplexed Client in an LSP Server communicating over rwc.
func NewServer(rwc io.ReadWriteCloser, client *Client) *Server {
	s := &Server{
		client: client,
	}

	handler := jsonrpc2.HandlerFunc(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		switch req.Method {
		case "initialize":
			// Return capabilities indicating support for features we multiplex.
			return map[string]any{
				"capabilities": map[string]any{
					"textDocumentSync": map[string]any{
						"openClose": true,
						"change":    1, // Full document sync
					},
					"completionProvider": map[string]any{
						"resolveProvider": false,
					},
					"hoverProvider":              true,
					"definitionProvider":         true,
					"referencesProvider":         true,
					"documentFormattingProvider": true,
				},
			}, nil
		case "initialized":
			return nil, nil
		case "shutdown":
			return nil, nil
		case "exit":
			_ = client.Close()
			return nil, nil
		case "textDocument/didOpen":
			var params DidOpenTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidOpen(ctx, &params)
			}
			return nil, nil
		case "textDocument/didChange":
			var params DidChangeTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidChange(ctx, &params)
			}
			return nil, nil
		case "textDocument/didClose":
			var params DidCloseTextDocumentParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				_ = client.DidClose(ctx, &params)
			}
			return nil, nil
		case "textDocument/hover":
			var params HoverParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Hover(ctx, &params)
			}
			return nil, nil
		case "textDocument/completion":
			var params CompletionParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Completion(ctx, &params)
			}
			return nil, nil
		case "textDocument/definition":
			var params HoverParams // same structure as definition params
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Definition(ctx, &params)
			}
			return nil, nil
		case "textDocument/references":
			var params ReferenceParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.References(ctx, &params)
			}
			return nil, nil
		case "textDocument/formatting":
			var params DocumentFormattingParams
			if err := json.Unmarshal(req.Params, &params); err == nil {
				return client.Formatting(ctx, &params)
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
		_ = s.conn.Notify(context.Background(), method, params)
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
