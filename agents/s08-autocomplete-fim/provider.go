package main

// provider.go — the small slice of shared types this chapter needs, plus the
// FIM provider seam. Each learn-continue session is a standalone Go module and
// redeclares only the canonical types it uses (no shared import path), so this
// file is the s08 copy of the curriculum's "Shared types catalog".
//
// s08 teaches tab autocomplete via fill-in-the-middle (FIM). Unlike chat
// (s01/s02), the cursor sits in the *middle* of a file, so the model needs BOTH
// what comes before (prefix) AND what comes after (suffix) — it infills the gap.
// The pipeline is:
//
//	file content + cursor (line,col)
//	  → extractPrefixSuffix → (prefix, suffix)
//	  → buildFimPrompt (provider-specific <PRE>/<SUF>/<MID> tokens)
//	  → FimProvider.FIM(prefix, suffix) → raw completion
//	  → postProcess(completion, suffix): stop at a closing bracket, trim the
//	    overlap with suffix, drop blanks → the text inserted at the cursor.
//
// FIDELITY GAP (read this before believing the toy is "how Continue works"):
// upstream Continue runs a real FIM-capable model (BaseLLM.streamFim →
// Codestral / StarCoder2 / Qwen-Coder), streams the completion token-by-token
// through a CompletionStreamer with a debouncer, an LRU cache, a bracket-
// matching service, snippet retrieval, and a multi-stage postprocessing
// pipeline (core/autocomplete/postprocessing/index.ts). We keep the *shape* of
// that pipeline — extract prefix/suffix, build a FIM prompt, call the model,
// post-process — but the provider is a deterministic fake so `go test` runs
// offline with zero network. The FimProvider interface below is the seam where
// a real FIM model (the AnthropicProvider sketch, or Codestral) plugs in.

import (
	"context"
	"strings"
)

// FimRequest — the inputs to one fill-in-the-middle call. The cursor split has
// already happened: Prefix is everything before the cursor, Suffix everything
// after. (Upstream this is the (prefix, suffix) pair passed to
// BaseLLM.streamFim in core/llm/index.ts L607.)
type FimRequest struct {
	Prefix string `json:"prefix"`
	Suffix string `json:"suffix"`
}

// FimResult — the model's raw infill, before post-processing. In upstream this
// is the concatenation of the streamed deltas yielded by streamFim; we return
// it whole because the fake provider has nothing to stream.
type FimResult struct {
	Completion string `json:"completion"`
}

// FimProvider — the pluggable autocomplete backend. This is the FIM analogue of
// the chat-side LLM interface from s02: one method, so the orchestration in
// autocomplete.go depends only on the contract, never on which model answers.
// Upstream the equivalent is BaseLLM.streamFim (AsyncGenerator<string>); we
// collapse the stream into a single buffered string for teaching clarity, the
// same simplification s01 made for chat (channel → string here).
//
// FimTemplate reports the provider-specific token template, so buildFimPrompt
// can format <PRE>/<SUF>/<MID> the way *this* model was trained (StarCoder2 and
// Codestral disagree on the exact tokens — see fimTemplates below).
type FimProvider interface {
	FimTemplate() FimTemplate
	FIM(ctx context.Context, req FimRequest) (FimResult, error)
}

// FimTemplate — a provider's fill-in-the-middle token vocabulary. A FIM model is
// trained with sentinel tokens that mark where prefix/suffix/middle go; send the
// wrong ones and the model produces garbage. Upstream stores these per provider
// in core/autocomplete/templating/AutocompleteTemplate.ts (stableCodeFimTemplate,
// codestralFimTemplate, …); we keep the three fields that actually shape the
// prompt and the stop list.
type FimTemplate struct {
	Name  string   // human label, e.g. "starcoder2"
	Pre   string   // token that precedes the prefix, e.g. "<fim_prefix>"
	Suf   string   // token that introduces the suffix, e.g. "<fim_suffix>"
	Mid   string   // token that asks for the middle, e.g. "<fim_middle>"
	Stops []string // tokens that end a completion (the FIM sentinels + endoftext)
}

// fimTemplates — two real-world FIM token sets, copied from upstream so the demo
// can switch between them. StarCoder2 / StableCode use the bare <fim_*> form;
// Codestral / Qwen-Coder use the pipe-wrapped <|fim_*|> form. The ordering of
// prefix-vs-suffix in the wire format (PSM here) also varies upstream (DeepSeek
// uses SPM — suffix first); we teach the common PSM order.
var fimTemplates = map[string]FimTemplate{
	// https://huggingface.co/stabilityai/stable-code-3b — AutocompleteTemplate.ts
	"starcoder2": {
		Name: "starcoder2",
		Pre:  "<fim_prefix>",
		Suf:  "<fim_suffix>",
		Mid:  "<fim_middle>",
		Stops: []string{
			"<fim_prefix>", "<fim_suffix>", "<fim_middle>",
			"<file_sep>", "<|endoftext|>", "</fim_middle>",
		},
	},
	// https://github.com/QwenLM/Qwen2.5-Coder — codestral/qwen pipe form.
	"codestral": {
		Name: "codestral",
		Pre:  "<|fim_prefix|>",
		Suf:  "<|fim_suffix|>",
		Mid:  "<|fim_middle|>",
		Stops: []string{
			"<|fim_prefix|>", "<|fim_suffix|>", "<|fim_middle|>",
			"<|fim_pad|>", "<|endoftext|>",
		},
	},
}

// AnthropicProvider — a sketch of a real FIM-over-HTTP provider, kept here as the
// seam (not wired to the network in this chapter, mirroring how s05 keeps the
// real embedder as a documented seam). A live implementation would POST the FIM
// prompt to the model's completion endpoint and stream deltas; instead its FIM
// method documents that and returns the seam error so the demo and tests use the
// fakeProvider. The point is: callers depend on FimProvider, so dropping in a
// network model here changes no orchestration code.
type AnthropicProvider struct {
	Model  string
	APIKey string
}

func (p *AnthropicProvider) FimTemplate() FimTemplate {
	// A real Anthropic-family FIM model would pick its trained tokens; we default
	// to the codestral pipe form for the sketch.
	return fimTemplates["codestral"]
}

func (p *AnthropicProvider) FIM(ctx context.Context, req FimRequest) (FimResult, error) {
	// Seam only: a live build would marshal buildFimPrompt(template, prefix,
	// suffix) into a completion request, stream the response, and accumulate the
	// deltas (the streamFim loop in core/llm/index.ts L660). Offline we refuse so
	// nobody mistakes the toy for a real call.
	return FimResult{}, errFimSeam
}

// errFimSeam marks the unimplemented network seam.
var errFimSeam = &fimError{"AnthropicProvider.FIM is a network seam; use fakeProvider offline"}

type fimError struct{ msg string }

func (e *fimError) Error() string { return e.msg }

// fakeProvider — a deterministic, offline FIM backend so `go test` and the demo
// need no API key. Its FIM method returns a canned completion keyed off the
// prefix, then optionally appends a tail that *overlaps* the suffix and a trailing
// closing bracket + junk — exactly the messy raw output that postProcess must
// clean up. This lets the tests exercise the post-processing pipeline against
// realistic model noise without a model.
type fakeProvider struct {
	template   FimTemplate
	completion string // what the "model" infills (raw, pre-postprocess)
}

func newFakeProvider(completion string) *fakeProvider {
	return &fakeProvider{template: fimTemplates["starcoder2"], completion: completion}
}

func (p *fakeProvider) FimTemplate() FimTemplate { return p.template }

func (p *fakeProvider) FIM(ctx context.Context, req FimRequest) (FimResult, error) {
	if err := ctx.Err(); err != nil {
		return FimResult{}, err
	}
	// A real model conditions on the prompt; our fake conditions only on whether
	// the prefix is non-empty, returning the canned completion. We still build the
	// prompt in autocomplete.go so the template path is exercised end to end.
	if strings.TrimSpace(req.Prefix) == "" && strings.TrimSpace(req.Suffix) == "" {
		return FimResult{Completion: ""}, nil
	}
	return FimResult{Completion: p.completion}, nil
}

// Compile-time proof both providers satisfy the contract — the s02 pattern.
var (
	_ FimProvider = (*AnthropicProvider)(nil)
	_ FimProvider = (*fakeProvider)(nil)
)
