package main

// main.go — the s03 demo.
//
//	go run . -config testdata/config.json
//
// It loads a config through a ConfigHandler, prints which model each role
// resolves to (the selectedModelByRole result), builds the chat provider via the
// factory, and runs one offline StreamChat so you can see the full path:
//
//	config file -> ConfigHandler cache -> role lookup -> factory -> LLM.StreamChat
//
// In s01/s02 the provider was chosen by a CLI flag. Here the only flag is *which
// config file* to read; the model and provider come from the data.

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
)

// rolesToShow are the roles we report on in the demo, in a stable order.
var rolesToShow = []string{"chat", "edit", "autocomplete", "embed", "rerank"}

func main() {
	configPath := flag.String("config", "testdata/config.json", "path to a JSON config file")
	role := flag.String("role", "chat", "role to run a demo StreamChat for")
	flag.Parse()

	handler, err := NewConfigHandler(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	cfg := handler.Config()
	fmt.Printf("loaded %s — %d model(s), %d reload(s)\n",
		*configPath, len(cfg.Models), handler.TotalConfigReloads)

	// Show role resolution: for each role, the chosen model and whether it came
	// from the role itself or the chat fallback.
	fmt.Println("\nresolved models by role:")
	for _, r := range rolesToShow {
		model, exact, selErr := handler.SelectModel(r)
		if selErr != nil {
			fmt.Printf("  %-13s (none)\n", r+":")
			continue
		}
		note := ""
		if !exact {
			note = "  [fallback -> chat]"
		}
		fmt.Printf("  %-13s %s via %s/%s%s\n",
			r+":", model.Title, model.Provider, model.Model, note)
	}

	// Run one offline chat through the resolved provider for -role.
	fmt.Printf("\ndemo StreamChat for role %q:\n", *role)
	ch, model, err := handler.StreamChatForRole(
		context.Background(),
		*role,
		[]Message{{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}}},
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "  cannot start chat: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("  (using %s/%s)\n  ", model.Provider, model.Model)
	var b strings.Builder
	for chunk := range ch {
		switch chunk.Type {
		case "text":
			b.WriteString(chunk.Text)
			fmt.Print(chunk.Text)
		case "done":
			// stream finished
		}
	}
	fmt.Println()
	_ = b // assembled reply also available as b.String()
}
