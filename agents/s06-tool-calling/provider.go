package main

// provider.go — the small slice of shared types this chapter needs. Each
// learn-continue session is a standalone Go module and redeclares only the
// canonical types it uses (no shared import path), so this file is the s06 copy
// of the curriculum's "Shared types catalog".
//
// s06 turns the chat loop into an *agent loop*: the model can ask to run a
// function, we run it, and we feed the result back. The wire vocabulary for that
// is three content-block shapes the Anthropic Messages API already speaks:
//
//	assistant emits  tool_use   {id, name, input}    "please run `name` with these args"
//	we reply with    tool_result{tool_use_id, ...}   "here is what it produced"
//
// callTool (calltool.go) is the bridge: it parses a ToolCall's args, looks up the
// Tool by name in the registry (tools.go), runs it, and wraps the output back
// into a tool_result ContentBlock so the next StreamChat turn can read it.

import "context"

// ToolCall — one function-call request emitted by the model. This is the unit
// callTool dispatches on. It mirrors the Anthropic `tool_use` block flattened
// onto the field names callTool needs: a stable ID (so the matching tool_result
// can link back), the tool Name to look up, and the raw Arguments string the
// model produced. Arguments is a *string* on purpose — that is how the wire
// delivers it (a JSON blob), and parsing/validating that blob is exactly the job
// this chapter teaches (see safeParseArgs). Mirrors core/index.d.ts ToolCall
// (the `.function.{name,arguments}` shape callTool reads in callTool.ts L246-250).
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // raw JSON object, e.g. `{"filepath":"main.go"}`
}

// ToolResult — what callTool returns: the outcome of running one tool. It carries
// the ContextItems the tool produced (file contents, a directory listing, command
// output) AND, separately, an ErrorMessage. The split is the whole error-handling
// design: a failing tool does NOT abort the agent loop or panic — callTool catches
// the error, leaves ContextItems empty, and reports the message here so the loop
// can feed "the tool failed because X" back to the model as a tool_result and let
// it recover. Mirrors the return shape of core/tools/callTool.ts callTool (L238-244):
// { contextItems, errorMessage }.
type ToolResult struct {
	ContextItems []ContextItem `json:"contextItems"`
	ErrorMessage string        `json:"errorMessage,omitempty"`
}

// ContextItem — one retrieved snippet a tool produces (core/index.d.ts
// ContextItem, L459). Built-in tools return these so the output shape matches
// what the rest of the engine already consumes: a display Name, a Description,
// and the Content body. ToolResultBlock turns a slice of these into the single
// string body of a tool_result ContentBlock.
type ContextItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	URI         string `json:"uri,omitempty"`
}

// ToolSchema — the function definition advertised to the model so it knows the
// tool exists and what arguments it takes (core/index.d.ts Tool.function, L1134).
// Each Tool exposes one of these via Schema(); the registry collects them and a
// real chat loop would pass them to StreamChat. InputSchema is a JSON-Schema
// fragment ({"type":"object","required":[...],"properties":{...}}); calltool.go
// reads its "required" list to validate args before running the tool.
type ToolSchema struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"input_schema"`
}

// ContentBlock — one tagged-union block on a message (core/llm/llms/Anthropic.ts
// convertMessageContentToBlocks, L88-129). s06 only needs the `tool_use` and
// `tool_result` arms: the model emits tool_use, and we append tool_result.
// ToolResultBlock below constructs the tool_result arm; a real loop would also
// read incoming tool_use blocks off the stream and feed each into a ToolCall.
type ContentBlock struct {
	Type        string                 `json:"type"`                  // "text" | "tool_use" | "tool_result"
	Text        string                 `json:"text,omitempty"`        //
	ID          string                 `json:"id,omitempty"`          // tool_use id
	Name        string                 `json:"name,omitempty"`        // tool_use name
	Input       map[string]interface{} `json:"input,omitempty"`       // tool_use args
	ToolUseID   string                 `json:"tool_use_id,omitempty"` // tool_result → tool_use link
	ToolContent interface{}            `json:"content,omitempty"`     // tool_result body
}

// Tool — an executable tool (core/tools/callTool.ts callBuiltInTool, L187-230).
// Two methods: Schema() advertises name + arg schema to the model; Call() runs
// the tool against already-parsed args and returns ContextItems. Keeping Call's
// input a map[string]interface{} (not a typed struct) matches the wire reality —
// the model hands us a JSON object — and lets one registry hold tools with wildly
// different argument shapes behind a single interface. ctx is threaded so a
// long-running tool (a shell command, a network call) can honor cancellation.
type Tool interface {
	Schema() ToolSchema
	Call(ctx context.Context, input map[string]interface{}) ([]ContextItem, error)
}
