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
		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
			TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
			Position: lspx.Position{
				Line:      12,
				Character: 8,
			},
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

	// 10. Query Call Hierarchy information for 'main' (line 9, character 5)
	fmt.Println("Requesting call hierarchy prepare for 'main'...")
	chRes, err := client.PrepareCallHierarchy(ctx, &lspx.CallHierarchyPrepareParams{
		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
			TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
			Position: lspx.Position{
				Line:      9,
				Character: 5,
			},
		},
	})
	if err != nil {
		fmt.Printf("PrepareCallHierarchy request returned error (gopls may not support prepareCallHierarchy depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Call Hierarchy Prepare Result ---")
		for _, item := range chRes {
			fmt.Printf("Item: %s (Kind: %v, URI: %s, Range: Line %d to %d)\n",
				item.Name, item.Kind, item.URI, item.Range.Start.Line, item.Range.End.Line)

			// Query incoming calls for this item
			fmt.Printf("Requesting incoming calls for '%s'...\n", item.Name)
			incoming, err := client.IncomingCalls(ctx, &lspx.CallHierarchyIncomingCallsParams{
				Item: item,
			})
			if err != nil {
				fmt.Printf("  IncomingCalls error: %v\n", err)
			} else {
				fmt.Println("  --- Incoming Calls ---")
				for _, inc := range incoming {
					fmt.Printf("  From: %s (URI: %s, Ranges: %v)\n", inc.From.Name, inc.From.URI, inc.FromRanges)
				}
			}

			// Query outgoing calls for this item
			fmt.Printf("Requesting outgoing calls for '%s'...\n", item.Name)
			outgoing, err := client.OutgoingCalls(ctx, &lspx.CallHierarchyOutgoingCallsParams{
				Item: item,
			})
			if err != nil {
				fmt.Printf("  OutgoingCalls error: %v\n", err)
			} else {
				fmt.Println("  --- Outgoing Calls ---")
				for _, out := range outgoing {
					fmt.Printf("  To: %s (URI: %s, Ranges: %v)\n", out.To.Name, out.To.URI, out.FromRanges)
				}
			}
		}
		fmt.Println("-------------------------------------")
	}

	// 11. Query Type Hierarchy information for 'MyStruct' (line 5, character 5)
	fmt.Println("Requesting type hierarchy prepare for 'MyStruct'...")
	thRes, err := client.PrepareTypeHierarchy(ctx, &lspx.TypeHierarchyPrepareParams{
		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
			TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
			Position: lspx.Position{
				Line:      5,
				Character: 5,
			},
		},
	})
	if err != nil {
		fmt.Printf("PrepareTypeHierarchy request returned error (gopls may not support prepareTypeHierarchy depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Type Hierarchy Prepare Result ---")
		for _, item := range thRes {
			fmt.Printf("Item: %s (Kind: %v, URI: %s, Range: Line %d to %d)\n",
				item.Name, item.Kind, item.URI, item.Range.Start.Line, item.Range.End.Line)

			// Query supertypes for this item
			fmt.Printf("Requesting supertypes for '%s'...\n", item.Name)
			supertypes, err := client.Supertypes(ctx, &lspx.TypeHierarchySupertypesParams{
				Item: item,
			})
			if err != nil {
				fmt.Printf("  Supertypes error: %v\n", err)
			} else {
				fmt.Println("  --- Supertypes ---")
				for _, super := range supertypes {
					fmt.Printf("  Supertype: %s (URI: %s, Range: Line %d to %d)\n",
						super.Name, super.URI, super.Range.Start.Line, super.Range.End.Line)
				}
			}

			// Query subtypes for this item
			fmt.Printf("Requesting subtypes for '%s'...\n", item.Name)
			subtypes, err := client.Subtypes(ctx, &lspx.TypeHierarchySubtypesParams{
				Item: item,
			})
			if err != nil {
				fmt.Printf("  Subtypes error: %v\n", err)
			} else {
				fmt.Println("  --- Subtypes ---")
				for _, sub := range subtypes {
					fmt.Printf("  Subtype: %s (URI: %s, Range: Line %d to %d)\n",
						sub.Name, sub.URI, sub.Range.Start.Line, sub.Range.End.Line)
				}
			}
		}
		fmt.Println("-------------------------------------")
	}

	// 12. Query Document Highlights for variable 'item' (line 12, character 13)
	fmt.Println("Requesting document highlights for variable 'item'...")
	highlights, err := client.DocumentHighlight(ctx, &lspx.DocumentHighlightParams{
		TextDocumentPositionParams: lspx.TextDocumentPositionParams{
			TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
			Position: lspx.Position{
				Line:      12,
				Character: 13,
			},
		},
	})
	if err != nil {
		fmt.Printf("DocumentHighlight request returned error (gopls may not support documentHighlight depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Document Highlights Result ---")
		for _, hl := range highlights {
			fmt.Printf("Highlight: (Range: Line %d Char %d to Line %d Char %d, Kind: %v)\n",
				hl.Range.Start.Line, hl.Range.Start.Character, hl.Range.End.Line, hl.Range.End.Character, hl.Kind)
		}
		fmt.Println("----------------------------------")
	}

	// 13. Query Document Links for the file
	fmt.Println("Requesting document links...")
	links, err := client.DocumentLink(ctx, &lspx.DocumentLinkParams{
		TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
	})
	if err != nil {
		fmt.Printf("DocumentLink request returned error (gopls may not support documentLink depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Document Links Result ---")
		for _, link := range links {
			fmt.Printf("Link: (Range: Line %d Char %d to Line %d Char %d, Target: %s)\n",
				link.Range.Start.Line, link.Range.Start.Character, link.Range.End.Line, link.Range.End.Character, link.Target)

			// Try resolving the document link
			resolved, err := client.ResolveDocumentLink(ctx, &link)
			if err != nil {
				fmt.Printf("  ResolveDocumentLink error: %v\n", err)
			} else {
				fmt.Printf("  Resolved Target: %s\n", resolved.Target)
			}
		}
		fmt.Println("------------------------------")
	}

	// 14. Query Folding Ranges for the file
	fmt.Println("Requesting folding ranges...")
	foldingRanges, err := client.FoldingRange(ctx, &lspx.FoldingRangeParams{
		TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
	})
	if err != nil {
		fmt.Printf("FoldingRange request returned error (gopls may not support foldingRange depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Folding Ranges Result ---")
		for _, fr := range foldingRanges {
			fmt.Printf("Folding Range: Line %d to %d (Kind: %s)\n", fr.StartLine, fr.EndLine, fr.Kind)
		}
		fmt.Println("------------------------------")
	}

	// 15. Query Selection Ranges for the file
	fmt.Println("Requesting selection ranges...")
	selectionRanges, err := client.SelectionRange(ctx, &lspx.SelectionRangeParams{
		TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
		Positions: []lspx.Position{
			{Line: 11, Character: 15},
		},
	})
	if err != nil {
		fmt.Printf("SelectionRange request returned error (gopls may not support selectionRange depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Selection Ranges Result ---")
		for _, sr := range selectionRanges {
			fmt.Printf("Selection Range: Line %d Char %d to Line %d Char %d\n",
				sr.Range.Start.Line, sr.Range.Start.Character, sr.Range.End.Line, sr.Range.End.Character)
			if sr.Parent != nil {
				fmt.Printf("  Parent Selection Range: Line %d Char %d to Line %d Char %d\n",
					sr.Parent.Range.Start.Line, sr.Parent.Range.Start.Character, sr.Parent.Range.End.Line, sr.Parent.Range.End.Character)
			}
		}
		fmt.Println("------------------------------")
	}

	// 16. Query Document Symbols for the file
	fmt.Println("Requesting document symbols...")
	symbolsRes, err := client.DocumentSymbol(ctx, &lspx.DocumentSymbolParams{
		TextDocument: lspx.TextDocumentIdentifier{URI: fileURI},
	})
	if err != nil {
		fmt.Printf("DocumentSymbol request returned error (gopls may not support documentSymbol depending on version): %v\n", err)
	} else {
		fmt.Println("\n--- Document Symbols Result ---")
		switch symbols := symbolsRes.(type) {
		case []lspx.DocumentSymbol:
			var printSyms func(syms []lspx.DocumentSymbol, indent string)
			printSyms = func(syms []lspx.DocumentSymbol, indent string) {
				for _, sym := range syms {
					fmt.Printf("%sSymbol: %s (Kind: %v, Range: Line %d to %d)\n", indent, sym.Name, sym.Kind, sym.Range.Start.Line, sym.Range.End.Line)
					if len(sym.Children) > 0 {
						printSyms(sym.Children, indent+"  ")
					}
				}
			}
			printSyms(symbols, "")
		case []lspx.SymbolInformation:
			for _, sym := range symbols {
				fmt.Printf("Symbol Info: %s (Kind: %v, Location: %s Line %d)\n",
					sym.Name, sym.Kind, sym.Location.URI, sym.Location.Range.Start.Line)
			}
		default:
			fmt.Printf("Unexpected document symbol type: %T\n", symbols)
		}
		fmt.Println("------------------------------")
	}
}
