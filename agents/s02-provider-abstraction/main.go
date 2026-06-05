package main

// main.go — the CLI entry point. Unlike s01, it does NOT hand-pick the provider
// with a switch. It resolves a profile, then calls constructLLM(name, opts) and
// streams one reply through the returned LLM interface — the loop is identical
// no matter which backend the registry handed back.
//
//	usage: s02 -provider <name> [flags] <prompt>

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
)

// providerProfiles map a short name to a base URL, default model, and the env
// var holding the API key. The two keys that the registry knows about are
// "anthropic" (native) and "openai"; the rest are OpenAI-compatible endpoints
// the OpenAI provider also serves, selected via the same registry name.
var providerProfiles = map[string]struct {
	Registry string // which registered constructor to use
	BaseURL  string
	Model    string
	APIKey   string // env var to read
}{
	"anthropic":  {Registry: "anthropic", Model: "claude-sonnet-4-6", APIKey: "ANTHROPIC_API_KEY"},
	"openai":     {Registry: "openai", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini", APIKey: "OPENAI_API_KEY"},
	"deepseek":   {Registry: "openai", BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-chat", APIKey: "DEEPSEEK_API_KEY"},
	"moonshot":   {Registry: "openai", BaseURL: "https://api.moonshot.cn/v1", Model: "moonshot-v1-8k", APIKey: "MOONSHOT_API_KEY"},
	"qwen":       {Registry: "openai", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Model: "qwen-plus", APIKey: "DASHSCOPE_API_KEY"},
	"groq":       {Registry: "openai", BaseURL: "https://api.groq.com/openai/v1", Model: "llama-3.3-70b-versatile", APIKey: "GROQ_API_KEY"},
	"openrouter": {Registry: "openai", BaseURL: "https://openrouter.ai/api/v1", Model: "openai/gpt-4o-mini", APIKey: "OPENROUTER_API_KEY"},
	"local":      {Registry: "openai", BaseURL: "http://localhost:8000/v1", Model: "local-model", APIKey: "OPENAI_API_KEY"},
}

func main() {
	system := flag.String("system", "You are a concise coding assistant.", "system prompt")
	provider := flag.String("provider", envOr("PROVIDER", "anthropic"),
		"provider profile: anthropic | openai | deepseek | moonshot | qwen | groq | openrouter | local")
	baseURL := flag.String("base-url", envOr("BASE_URL", ""),
		"override the base URL (e.g. http://localhost:8000/v1)")
	modelFlag := flag.String("model", envOr("MODEL", ""),
		"override the model id (defaults to the provider profile's default)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(),
			"usage: s02 [-provider P] [-model ID] [-base-url URL] [-system S] <prompt>\n\n"+
				"  s02 builds the provider through constructLLM(name, opts) — the registry,\n"+
				"  not a hand-wired switch. Set the matching API key env var first:\n"+
				"    anthropic  → ANTHROPIC_API_KEY     (Claude, native /v1/messages)\n"+
				"    openai     → OPENAI_API_KEY        (gpt-4o-mini default)\n"+
				"    deepseek   → DEEPSEEK_API_KEY      (deepseek-chat / deepseek-reasoner)\n"+
				"    moonshot   → MOONSHOT_API_KEY      (Kimi / moonshot-v1-8k)\n"+
				"    qwen       → DASHSCOPE_API_KEY     (Qwen via DashScope OpenAI-compat)\n"+
				"    groq       → GROQ_API_KEY          (llama-3.3-70b default)\n"+
				"    openrouter → OPENROUTER_API_KEY    (any model on OpenRouter)\n"+
				"    local      → http://localhost:8000/v1 (vLLM/SGLang etc.)\n\n"+
				"  Examples:\n"+
				"    s02 \"explain a goroutine in one sentence\"     # default Anthropic\n"+
				"    s02 -provider openai \"hello\"                   # OpenAI via registry\n"+
				"    s02 -provider deepseek \"hello\"                 # same OpenAI constructor\n")
	}
	flag.Parse()

	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	prompt := strings.Join(flag.Args(), " ")

	prof, ok := providerProfiles[*provider]
	if !ok {
		log.Fatalf("unknown -provider %q", *provider)
	}
	apiKey := os.Getenv(prof.APIKey)
	if apiKey == "" {
		log.Fatalf("%s is not set (required by -provider=%s)", prof.APIKey, *provider)
	}
	model := *modelFlag
	if model == "" {
		model = prof.Model
	}
	url := *baseURL
	if url == "" {
		url = prof.BaseURL
	}

	// THE s02 PAYOFF: one call replaces s01's `switch *provider`. constructLLM
	// returns an `LLM` — the concrete type is hidden behind the interface.
	p, err := constructLLM(prof.Registry, LLMOptions{APIKey: apiKey, Model: model, BaseURL: url})
	if err != nil {
		log.Fatalf("%v", err)
	}

	if _, err := streamReply(context.Background(), p, *system, prompt, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr)
		log.Fatalf("chat error: %v", err)
	}
	fmt.Fprintln(os.Stdout) // trailing newline after the streamed reply
}

// streamReply sends one user turn through ANY LLM and prints deltas as they
// arrive. It depends only on the interface — the same loop s01 had, now driving
// whatever the registry constructed. Tool calls are surfaced inline (s06
// executes them); here we just announce them so the demo shows the new chunk
// type.
func streamReply(ctx context.Context, p LLM, system, userPrompt string, w io.Writer) (string, error) {
	messages := []Message{
		{Role: "user", Content: []ContentBlock{{Type: "text", Text: userPrompt}}},
	}
	stream, err := p.StreamChat(ctx, system, messages, nil)
	if err != nil {
		return "", fmt.Errorf("start stream: %w", err)
	}

	var assembled strings.Builder
	for chunk := range stream {
		switch chunk.Type {
		case "text":
			assembled.WriteString(chunk.Text)
			fmt.Fprint(w, chunk.Text)
		case "tool_use":
			if chunk.ToolUse != nil {
				fmt.Fprintf(w, "\n[tool_use: %s %v]", chunk.ToolUse.Name, chunk.ToolUse.Input)
			}
		case "error":
			return assembled.String(), chunk.Err
		case "done":
		}
	}
	if err := ctx.Err(); err != nil {
		return assembled.String(), err
	}
	return assembled.String(), nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
