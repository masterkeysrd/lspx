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

// MyStruct defines a custom structure.
type MyStruct struct {
	Value string
}

func main() {
	// Declaring a variable
	var item MyStruct = MyStruct{Value: "Hello"}
	fmt.Println(item.Value)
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

	// 5. Query Hover information (hover on "Println" which is at line 12, char 8)
	fmt.Println("Requesting hover information for 'fmt.Println'...")
	hover, err := client.Hover(ctx, &lspx.HoverParams{
		TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
		Position: lspx.Position{
			Line:      12,
			Character: 8,
		},
	})
	if err != nil {
		log.Fatalf("Hover request failed: %v", err)
	}

	fmt.Println("\n--- Hover Result ---")
	fmt.Println(hover.Contents.Value)
	fmt.Println("--------------------")

	// 6. Query Definition information for variable 'item' (points to its declaration on line 11)
	fmt.Println("Requesting definition for variable 'item'...")
	defRes, err := client.Definition(ctx, &lspx.DefinitionParams{
		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
			TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
			Position: lspx.Position{
				Line:      12,
				Character: 13,
			},
		},
	})
	if err != nil {
		log.Fatalf("Definition request failed: %v", err)
	}
	fmt.Println("\n--- Definition Result ---")
	switch res := defRes.(type) {
	case []lspx.Location:
		for _, loc := range res {
			fmt.Printf("Location: %s (Range: Line %d Char %d to Line %d Char %d)\n",
				loc.URI, loc.Range.Start.Line, loc.Range.Start.Character, loc.Range.End.Line, loc.Range.End.Character)
		}
	case []lspx.LocationLink:
		for _, link := range res {
			fmt.Printf("LocationLink: %s (TargetRange: Line %d to %d)\n",
				link.TargetURI, link.TargetRange.Start.Line, link.TargetRange.End.Line)
		}
	default:
		fmt.Printf("Unexpected result type: %T\n", res)
	}
	fmt.Println("-------------------------")

	// 7. Query Declaration information for variable 'item'
	fmt.Println("Requesting declaration for variable 'item'...")
	declRes, err := client.Declaration(ctx, &lspx.DeclarationParams{
		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
			TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
			Position: lspx.Position{
				Line:      12,
				Character: 13,
			},
		},
	})
	if err != nil {
		fmt.Printf("Declaration request returned error (gopls may not support declaration depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Declaration Result ---")
		switch res := declRes.(type) {
		case []lspx.Location:
			for _, loc := range res {
				fmt.Printf("Location: %s (Range: Line %d Char %d to Line %d Char %d)\n",
					loc.URI, loc.Range.Start.Line, loc.Range.Start.Character, loc.Range.End.Line, loc.Range.End.Character)
			}
		case []lspx.LocationLink:
			for _, link := range res {
				fmt.Printf("LocationLink: %s (TargetRange: Line %d to %d)\n",
					link.TargetURI, link.TargetRange.Start.Line, link.TargetRange.End.Line)
			}
		default:
			fmt.Printf("Unexpected result type: %T\n", res)
		}
		fmt.Println("--------------------------")
	}

	// 8. Query Type Definition information for variable 'item' (points to 'MyStruct' definition on line 5)
	fmt.Println("Requesting type definition for variable 'item'...")
	typeDefRes, err := client.TypeDefinition(ctx, &lspx.TypeDefinitionParams{
		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
			TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
			Position: lspx.Position{
				Line:      12,
				Character: 13,
			},
		},
	})
	if err != nil {
		fmt.Printf("TypeDefinition request returned error (gopls may not support typeDefinition depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Type Definition Result ---")
		switch res := typeDefRes.(type) {
		case []lspx.Location:
			for _, loc := range res {
				fmt.Printf("Location: %s (Range: Line %d Char %d to Line %d Char %d)\n",
					loc.URI, loc.Range.Start.Line, loc.Range.Start.Character, loc.Range.End.Line, loc.Range.End.Character)
			}
		case []lspx.LocationLink:
			for _, link := range res {
				fmt.Printf("LocationLink: %s (TargetRange: Line %d to %d)\n",
					link.TargetURI, link.TargetRange.Start.Line, link.TargetRange.End.Line)
			}
		default:
			fmt.Printf("Unexpected result type: %T\n", res)
		}
		fmt.Println("------------------------------")
	}

	// 9. Query Implementation information for variable 'item'
	fmt.Println("Requesting implementation for variable 'item'...")
	implRes, err := client.Implementation(ctx, &lspx.ImplementationParams{
		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
			TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
			Position: lspx.Position{
				Line:      12,
				Character: 13,
			},
		},
	})
	if err != nil {
		fmt.Printf("Implementation request returned error (gopls may not support implementation depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Implementation Result ---")
		switch res := implRes.(type) {
		case []lspx.Location:
			for _, loc := range res {
				fmt.Printf("Location: %s (Range: Line %d Char %d to Line %d Char %d)\n",
					loc.URI, loc.Range.Start.Line, loc.Range.Start.Character, loc.Range.End.Line, loc.Range.End.Character)
			}
		case []lspx.LocationLink:
			for _, link := range res {
				fmt.Printf("LocationLink: %s (TargetRange: Line %d to %d)\n",
					link.TargetURI, link.TargetRange.Start.Line, link.TargetRange.End.Line)
			}
		default:
			fmt.Printf("Unexpected result type: %T\n", res)
		}
		fmt.Println("------------------------------")
	}
}
