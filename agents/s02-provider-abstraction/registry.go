package main

// registry.go — construct an LLM by provider name.
//
// This is the payoff of the provider abstraction. s01 hand-wired the provider
// in main() with a `switch *provider`. Once every backend satisfies the one
// LLM interface (provider.go), we can replace that switch with a *data-driven
// registry*: a map from provider name → constructor. Adding a provider becomes
// "register one entry", not "edit the switch in every call site" — the
// open/closed principle.
//
// Upstream does exactly this. core/llm/llms/index.ts holds an `LLMClasses`
// array of every provider class, and `llmFromDescription` looks one up by
// `providerName` to instantiate it from config (the s03 lesson). Our
// constructLLM is the same idea shrunk to two providers and a plain map.

import (
	"fmt"
	"sort"
)

// LLMOptions carries everything a constructor needs. Upstream passes a rich
// LLMOptions object (core/llm/index.ts L213); we keep the four fields our two
// providers actually read. BaseURL is ignored by Anthropic (which only needs a
// key + model) and used by every OpenAI-compatible endpoint.
type LLMOptions struct {
	APIKey  string
	Model   string
	BaseURL string
}

// constructor builds one provider from options. Storing FUNCTIONS (not
// instances) in the registry means each constructLLM call gets a fresh,
// independently-configured provider — the registry holds recipes, not objects.
type constructor func(LLMOptions) LLM

// providerRegistry maps a provider name to its constructor. This is the Go
// analogue of upstream's LLMClasses array (core/llm/llms/index.ts L74+):
// a central catalog the factory consults instead of a hard-coded switch.
var providerRegistry = map[string]constructor{
	"anthropic": func(o LLMOptions) LLM {
		return NewAnthropicProvider(o.APIKey, o.Model, o.BaseURL)
	},
	"openai": func(o LLMOptions) LLM {
		return NewOpenAIProvider(o.APIKey, o.BaseURL, o.Model)
	},
}

// constructLLM builds a provider by name — the single entry point the rest of
// the program (and s03's config loader) uses to get an LLM. An unknown name is
// an *error*, never a panic: upstream returns a typed error from
// llmFromDescription for the same reason (a typo in config shouldn't crash the
// whole assistant). The error lists the registered names to aid debugging.
func constructLLM(name string, opts LLMOptions) (LLM, error) {
	build, ok := providerRegistry[name]
	if !ok {
		return nil, fmt.Errorf("unknown provider %q (registered: %v)", name, registeredProviders())
	}
	return build(opts), nil
}

// registeredProviders returns the sorted list of known provider names — used in
// error messages and by the CLI to advertise what's available.
func registeredProviders() []string {
	names := make([]string, 0, len(providerRegistry))
	for name := range providerRegistry {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
