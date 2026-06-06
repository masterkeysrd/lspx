package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/masterkeysrd/lspx"
)

func main() {
	// 1. Check if gopls is installed on the machine
	_, err := exec.LookPath("gopls")
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error: 'gopls' was not found in your PATH.")
		fmt.Fprintln(os.Stderr, "Please install it by running:")
		fmt.Fprintln(os.Stderr, "  go install golang.org/x/tools/gopls@latest")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 2. Prepare a temporary Go file to run LSP operations on
	tmpDir, err := os.MkdirTemp("", "lspx-example-*")
	if err != nil {
		log.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	filePath := filepath.Join(tmpDir, "main.go")
	content := []byte(`package main

import "fmt"

func main() {
	fmt.Println("Hello, LSPX!")
}
`)
	if err := os.WriteFile(filePath, content, 0644); err != nil {
		log.Fatalf("failed to write temp file: %v", err)
	}

	fmt.Printf("Created temporary project file at: %s\n", filePath)

	// 3. Create a multiplexed Client backed by gopls
	fmt.Println("Launching gopls and initializing client...")
	client, err := lspx.NewClient(ctx, lspx.ClientOptions{
		Servers: []lspx.ServerConfig{
			{
				Name:      "gopls",
				Command:   []string{"gopls"},
				FileTypes: []string{"go"},
			},
		},
		RootURI: "file://" + tmpDir,
	})
	if err != nil {
		log.Fatalf("failed to create LSP client: %v", err)
	}
	defer client.Close()

	// 4. Open the file in the editor client session
	fileURI := "file://" + filePath
	fmt.Println("Sending didOpen notification...")
	err = client.DidOpen(ctx, &lspx.DidOpenTextDocumentParams{
		TextDocument: lspx.TextDocumentItem{
			URI:        fileURI,
			LanguageID: "go",
			Version:    1,
			Text:       string(content),
		},
	})
	if err != nil {
		log.Fatalf("DidOpen failed: %v", err)
	}

	// 5. Query Hover information (hover on "Println" which is at line 5, char 8)
	fmt.Println("Requesting hover information for 'fmt.Println'...")
	hover, err := client.Hover(ctx, &lspx.HoverParams{
		TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
		Position: lspx.Position{
			Line:      5,
			Character: 8,
		},
	})
	if err != nil {
		log.Fatalf("Hover request failed: %v", err)
	}

	fmt.Println("\n--- Hover Result ---")
	fmt.Println(hover.Contents.Value)
	fmt.Println("--------------------")
}
