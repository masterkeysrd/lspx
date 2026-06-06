// Package lspx implements a Language Server Protocol (LSP) client multiplexer.
//
// It allows a single client connection to interact with multiple background
// language servers (such as gopls, rust-analyzer, or typescript-language-server)
// transparently. The package manages server processes, routes requests/notifications
// based on language/file type, aggregates response payloads (e.g. completions,
// references, or diagnostics), and handles request cancellation natively.
//
// # Key Components
//
//   - [Client]: Represents a multiplexing LSP client that manages connections
//     and lifecycle of multiple backend language servers.
//   - [Server]: Represents a proxy LSP server (typically listening on stdio) that
//     forwards and routes editor client requests to a multiplexed [Client].
//
// # Basic Usage
//
// To configure a multiplexed client with Go and Rust backend support:
//
//	ctx := context.Background()
//	client, err := lspx.NewClient(ctx, lspx.ClientOptions{
//		Servers: []lspx.ServerConfig{
//			{
//				Name:      "gopls",
//				Command:   []string{"gopls", "serve"},
//				FileTypes: []string{"go"},
//			},
//			{
//				Name:      "rust-analyzer",
//				Command:   []string{"rust-analyzer"},
//				FileTypes: []string{"rust"},
//			},
//		},
//		RootURI: "file:///path/to/project",
//	})
//	if err != nil {
//		log.Fatal(err)
//	}
//	defer client.Close()
//
//	// Route file actions and query documentation
//	client.DidOpen(ctx, &lspx.DidOpenTextDocumentParams{
//		TextDocument: lspx.TextDocumentItem{
//			URI:        "file:///path/to/project/main.go",
//			LanguageID: "go",
//			Version:    1,
//		},
//	})
//
//	hover, err := client.Hover(ctx, &lspx.HoverParams{
//		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
//			TextDocument: lspx.TextDocumentIdentifier{URI: "file:///path/to/project/main.go"},
//			Position:     lspx.Position{Line: 10, Character: 5},
//		},
//	})
package lspx
