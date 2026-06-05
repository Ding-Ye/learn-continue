// Source: core/tools/callTool.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/tools/callTool.ts
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalink for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// Tool calling has TWO layers. callBuiltInTool (L187) is the dispatch table: a
// flat `switch (functionName)` from a tool's name to its implementation. callTool
// (L235) is the orchestrator that wraps it: parse the model's raw args, route to
// either an HTTP/MCP tool (by uri) or a built-in (by name), and — the load-bearing
// part — catch ANY failure and return it as `errorMessage` instead of throwing.
// Our Go s06 keeps both layers but swaps the switch for a registry map (so adding
// a tool is data, not a code edit) and collapses the uri branch (that's s10's job).

// =====================  core/tools/callTool.ts  L187-L230  ===================
// callBuiltInTool: the dispatch table. One case per built-in; the default arm is
// the "unknown tool" failure mode — a model can emit a name that doesn't exist,
// so this throw is real control flow (our registry returns ok=false instead).
export async function callBuiltInTool(
  functionName: string,
  args: any,
  extras: ToolExtras,
): Promise<ContextItem[]> {
  switch (functionName) {
    case BuiltInToolNames.ReadFile: // ← our ReadFileTool
      return await readFileImpl(args, extras);
    case BuiltInToolNames.GrepSearch:
      return await grepSearchImpl(args, extras);
    case BuiltInToolNames.RunTerminalCommand: // ← our RunTerminalCommandTool
      return await runTerminalCommandImpl(args, extras);
    case BuiltInToolNames.LSTool: // ← our LSTool
      return await lsToolImpl(args, extras);
    // ... ~12 more built-ins elided (createNewFile, fetchUrlContent, codebase, …) ...
    default:
      throw new Error(`Tool "${functionName}" not found`); // ← our reg.Get → ok=false
  }
}

// =====================  core/tools/callTool.ts  L235-L280  ===================
// callTool: the orchestrator. Note the comment in the source: "Returns an error
// context item if the tool call fails" — failure is data, not an exception, so
// the agent loop can feed the error back to the model and let it recover.
export async function callTool(
  tool: Tool,
  toolCall: ToolCall,
  extras: ToolExtras,
): Promise<{
  contextItems: ContextItem[];
  errorMessage: string | undefined; // ← our ToolResult.ErrorMessage
  errorReason?: ContinueErrorReason;
  mcpUiState?: McpUiState;
}> {
  try {
    // (1) Parse the raw argument blob — best-effort, never throws (our safeParseArgs).
    const args = safeParseToolCallArgs(toolCall);

    // (2) Route: a tool with a `uri` is HTTP/MCP (s10); otherwise dispatch by name
    //     through the built-in switch above. We only keep the built-in arm here.
    const { contextItems, mcpUiState } = tool.uri
      ? await callToolFromUri(tool.uri, args, extras) // ← s10: mcp:// / http:// routing
      : {
          contextItems: await callBuiltInTool(tool.function.name, args, extras),
        };

    // (3) Decorate results (icons) — cosmetic; we drop it.
    if (tool.faviconUrl) {
      contextItems.forEach((item) => {
        item.icon = tool.faviconUrl;
      });
    }

    return { contextItems, errorMessage: undefined, mcpUiState };
  } catch (e) {
    // (4) THE catch: any throw — bad JSON, missing arg (getStringArg), unknown
    //     tool (switch default), a runtime failure inside an impl — lands here and
    //     becomes errorMessage with empty contextItems. This is exactly our
    //     callTool returning ToolResult{ErrorMessage: ...}: the loop never crashes.
    let errorMessage = `${e}`;
    let errorReason: ContinueErrorReason | undefined;
    if (e instanceof ContinueError) {
      errorMessage = e.message;
      errorReason = e.reason; // typed reason (FileNotFound, …) — we keep just the string
    } else if (e instanceof Error) {
      errorMessage = e.message;
    }
    return { contextItems: [], errorMessage, errorReason };
  }
}
// =====================  end excerpt  =====================

// ---------------------------------------------------------------------------
// ARG PARSING  (core/tools/parseArgs.ts L3-25 + L65-102) — our calltool.go helpers
// ---------------------------------------------------------------------------
// safeParseToolCallArgs is "best effort, never throw": if the args already arrived
// as an object use it, else JSON.parse the string, else return {} — never an error.
// We port this verbatim as safeParseArgs (an empty map flows into the required-
// field check, which yields a far better message than a JSON-syntax error).
//
//   export function safeParseToolCallArgs(toolCall) {
//     const args = toolCall.function?.arguments;
//     if (args && typeof args === "object" && !Array.isArray(args)
//         && Object.keys(args).length > 0) return args;   // already an object
//     try { return JSON.parse(args?.trim() || "{}"); }     // parse the JSON blob
//     catch (e) { return {}; }                             // ← swallow, never throw
//   }
//
// Then each impl pulls typed args and throws on bad input — the per-arg validation
// our stringArg / boolArg mirror, and the "required" half we lift into validateArgs:
//
//   export function getStringArg(args, argName, allowEmpty = false): string {
//     if (!args || !(argName in args)) throw new Error(`\`${argName}\` is required…`);
//     // ... object→string coercion (a .json file's content parsed into an object) ...
//     if (typeof value !== "string") throw new Error(`\`${argName}\` is required…`);
//     if (!allowEmpty && !value.trim()) throw new Error(`… must not be empty …`);
//     return value;
//   }

// ---------------------------------------------------------------------------
// READING MAP  (follow the real source in this order)
// ---------------------------------------------------------------------------
// 1. core/tools/callTool.ts → callTool (L235)        — this excerpt: the try/catch
//      orchestrator. Then callBuiltInTool (L187) for the name→impl switch.
// 2. core/tools/parseArgs.ts → safeParseToolCallArgs (L3), getStringArg (L65)
//      — the best-effort parse + per-arg validation our calltool.go helpers mirror.
// 3. core/tools/builtIn.ts → BuiltInToolNames (L1)    — the canonical tool-name enum
//      the switch cases key off (our schema Name strings).
// 4. core/tools/definitions/readFile.ts + implementations/readFile.ts
//      — the DEFINITION (schema the model sees) and IMPLEMENTATION (code that runs)
//      that our single ReadFileTool fuses into Schema() + Call().
// 5. core/tools/callTool.ts → callToolFromUri (L67), encodeMCPToolUri (L52)
//      — the uri branch we stub out; that is the entry point for s10 (MCP routing).
//
// That trace is the real-source map for s06 → s10: the same callTool, with the uri
// arm lit up to route mcp:// tool calls to a remote server.
