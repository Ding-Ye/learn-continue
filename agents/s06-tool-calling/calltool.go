package main

// calltool.go — the dispatcher. This is the heart of the chapter: the Go port of
// core/tools/callTool.ts callTool (L235-280). Given a ToolCall the model emitted,
// it (1) parses the raw argument string, (2) validates the parsed args against the
// tool's declared "required" fields, (3) looks the tool up by name, (4) runs it,
// and (5) packages the outcome — success or failure — into a ToolResult that the
// agent loop can feed back to the model.
//
// The load-bearing idea is that NONE of those five steps is allowed to panic or
// abort the loop. The model controls the input (it picks the tool name and writes
// the JSON args), so every step has a real failure mode: bad JSON, a missing
// argument, a hallucinated tool name, a tool that errors at runtime. callTool
// catches all of them and returns them as ToolResult.ErrorMessage, so the loop
// can say "that didn't work because X" and let the model try again. That recover-
// and-continue contract is what makes an agent robust rather than brittle.

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// callTool dispatches one ToolCall against the registry and returns a ToolResult.
// It never returns a Go error: a failed tool call is normal control flow in an
// agent loop (the model recovers from it), so the failure travels inside
// ToolResult.ErrorMessage, exactly like upstream's { contextItems, errorMessage }.
func callTool(ctx context.Context, reg *Registry, call ToolCall) ToolResult {
	// (1) Parse the raw argument blob. safeParseArgs never fails (mirrors
	//     safeParseToolCallArgs): worst case it yields an empty map, and the
	//     required-field check below turns "empty" into a precise error.
	args := safeParseArgs(call.Arguments)

	// (3) Look the tool up by name. A hallucinated name is a real failure mode —
	//     turn it into an error message, not a panic. (We resolve the tool before
	//     validating args because validation needs the tool's schema.)
	tool, ok := reg.Get(call.Name)
	if !ok {
		return ToolResult{ErrorMessage: fmt.Sprintf("tool %q not found", call.Name)}
	}

	// (2) Validate the parsed args against the schema's "required" list, so a
	//     tool's Call never has to defend against a missing key from the model.
	if err := validateArgs(tool.Schema(), args); err != nil {
		return ToolResult{ErrorMessage: err.Error()}
	}

	// (4) Run it, and (5) package the outcome. A runtime error becomes an error
	//     message with empty ContextItems — the loop reports it and continues.
	items, err := tool.Call(ctx, args)
	if err != nil {
		return ToolResult{ErrorMessage: err.Error()}
	}
	return ToolResult{ContextItems: items}
}

// safeParseArgs turns the model's raw argument string into a map, and is the
// direct port of core/tools/parseArgs.ts safeParseToolCallArgs (L3-25). The
// contract is "best effort, never throw": malformed or empty JSON yields an empty
// map rather than an error, because an empty map flows cleanly into the required-
// field check (which produces a far more useful "missing argument X" message than
// a raw JSON-syntax error would). An empty/blank string is treated as "{}".
func safeParseArgs(raw string) map[string]interface{} {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return map[string]interface{}{}
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return map[string]interface{}{} // swallow: validateArgs will say what's missing
	}
	if m == nil {
		return map[string]interface{}{}
	}
	return m
}

// validateArgs checks that every field listed in the schema's "required" array is
// present in the parsed args. This is the validation seam callTool runs before
// dispatch so each Tool.Call can assume its required keys exist. Upstream spreads
// this across per-arg getStringArg/getNumberArg throws inside each impl; we lift
// the "is it present?" half up to one place driven by the schema, which keeps the
// individual tools shorter and the error messages uniform.
func validateArgs(schema ToolSchema, args map[string]interface{}) error {
	required, _ := schema.InputSchema["required"].([]interface{})
	for _, r := range required {
		name, _ := r.(string)
		if name == "" {
			continue
		}
		if _, present := args[name]; !present {
			return fmt.Errorf("missing required argument %q for tool %q", name, schema.Name)
		}
	}
	return nil
}

// ToolResultBlock builds the tool_result ContentBlock the agent loop appends to
// the conversation after running a tool. It links back to the originating
// tool_use via ToolUseID (so the model knows which call this answers) and folds
// the ToolResult's body into a single string: joined ContextItem contents on
// success, or the error message on failure. This is the Go analogue of how the
// loop turns callTool's return value into the next user-turn content block.
func ToolResultBlock(call ToolCall, result ToolResult) ContentBlock {
	return ContentBlock{
		Type:        "tool_result",
		ToolUseID:   call.ID,
		ToolContent: renderToolResult(result),
	}
}

// renderToolResult flattens a ToolResult into the string body of a tool_result.
// On error it returns "Error: <message>" (what the model should see and react
// to); on success it concatenates each ContextItem's content, blank-line
// separated, which is the plain-text form a text-only tool_result carries.
func renderToolResult(result ToolResult) string {
	if result.ErrorMessage != "" {
		return "Error: " + result.ErrorMessage
	}
	parts := make([]string, 0, len(result.ContextItems))
	for _, it := range result.ContextItems {
		parts = append(parts, it.Content)
	}
	return strings.Join(parts, "\n\n")
}

// ---------------------------------------------------------------------------
// typed argument accessors — the parseArgs.ts get*Arg family (L65-153)
// ---------------------------------------------------------------------------
//
// validateArgs guarantees a required key is present; these helpers do the *type*
// half: read a key as the Go type the tool wants, coercing the few cross-type
// cases the wire actually produces (a number arriving as a JSON string, a bool as
// "true"/"false"). They mirror getStringArg / getBooleanArg, trimmed to what the
// three built-ins need.

// stringArg reads a required, non-empty string argument, mirroring
// getStringArg (parseArgs.ts L65). A missing/blank/non-string value is an error,
// which callTool surfaces as ToolResult.ErrorMessage.
func stringArg(args map[string]interface{}, name string) (string, error) {
	v, ok := args[name]
	if !ok {
		return "", fmt.Errorf("argument %q is required (type string)", name)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("argument %q must be a string", name)
	}
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("argument %q must not be empty", name)
	}
	return s, nil
}

// optionalStringArg reads a string argument, returning fallback when the key is
// absent or not a string. Mirrors getOptionalStringArg (parseArgs.ts L104): used
// for non-required args like ls's dirPath.
func optionalStringArg(args map[string]interface{}, name, fallback string) string {
	if s, ok := args[name].(string); ok && s != "" {
		return s
	}
	return fallback
}

// boolArg reads a boolean argument, coercing the "true"/"false" strings the model
// sometimes emits, and returning fallback when absent. Mirrors getBooleanArg
// (parseArgs.ts L133).
func boolArg(args map[string]interface{}, name string, fallback bool) bool {
	switch v := args[name].(type) {
	case bool:
		return v
	case string:
		if b, err := strconv.ParseBool(strings.ToLower(v)); err == nil {
			return b
		}
	}
	return fallback
}
