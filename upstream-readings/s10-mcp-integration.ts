// Source: core/context/mcp/MCPConnection.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/context/mcp/MCPConnection.ts
// Companion: core/tools/callTool.ts  (callToolFromUri, the routing side)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/tools/callTool.ts
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalinks for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// MCP (Model Context Protocol) is how continue talks to *external* tool servers.
// One MCPConnection wraps the official SDK Client, connects it over a transport
// (stdio / SSE / streamable-HTTP / websocket), then asks the server what it can
// do. The discovery step is the heart of the chapter: after connecting, the
// connection negotiates capabilities and, for each capability the server
// advertises, calls the matching list method — listResources, listTools,
// listPrompts — and caches the results. Those discovered tools later flow into
// the model's tool list, and a call to one is routed back over JSON-RPC via
// callToolFromUri (second excerpt).
//
// Our Go s10 keeps this exact spine — connect → list → call — but collapses the
// SDK + four transports into one Transport interface and one McpClient, and
// implements just two methods: tools/list (→ ListTools, mapped into ToolSchema)
// and tools/call (→ CallTool). prompts/resources/auth are dropped; the transport
// is an in-process channel so tests need no network.

// ============  core/context/mcp/MCPConnection.ts  L289-L357  =================
// connectClient (L122) has, by this point, constructed the right transport and
// done `await this.client.connect(transport)`. Now it discovers what the server
// offers. NOTE the comments: each MCP concept maps onto a continue concept —
// Resources → Context Providers, Tools → Tools, Prompts → Slash commands.
const capabilities = this.client.getServerCapabilities();

// Resources <—> Context Provider
if (capabilities?.resources) {
  try {
    // Only ask for what the server SAYS it has (capability-gated). Our mini
    // skips this gate and just calls tools/list — the fake always has tools.
    const { resources } = await this.client.listResources(
      {},
      { signal: timeoutController.signal }, // every list call is abortable
    );
    this.resources = resources; // cached on the connection, surfaced as context
  } catch (e) {
    // A failure to list one capability does NOT fail the whole connection —
    // it is recorded and the next capability is still tried. Our mini lets a
    // tools/list error propagate instead (one method, simpler contract).
    let errorMessage = `Error loading resources for MCP Server ${this.options.name}`;
    if (e instanceof Error) errorMessage += `: ${e.message}`;
    this.errors.push(errorMessage);
  }

  // Resource templates (parameterized resources) — elided here for brevity.
}

// Tools <—> Tools  ← THIS is the line our ListTools mirrors.
if (capabilities?.tools) {
  try {
    const { tools } = await this.client.listTools(
      {},
      { signal: timeoutController.signal },
    );
    this.tools = tools; // each {name, description, inputSchema}; we map → ToolSchema
  } catch (e) {
    let errorMessage = `Error loading tools for MCP Server ${this.options.name}`;
    if (e instanceof Error) errorMessage += `: ${e.message}`;
    this.errors.push(errorMessage);
  }
}

// Prompts <—> Slash commands
if (capabilities?.prompts) {
  try {
    const { prompts } = await this.client.listPrompts(
      {},
      { signal: timeoutController.signal },
    );
    this.prompts = prompts; // become user-invokable /commands
  } catch (e) {
    let errorMessage = `Error loading prompts for MCP Server ${this.options.name}`;
    if (e instanceof Error) errorMessage += `: ${e.message}`;
    this.errors.push(errorMessage);
  }
}
// this.status = "connected";  // (L359) discovery done → connection is live

// ============  core/tools/callTool.ts  L87-L113  (the routing side)  =========
// When the model asks to run a tool whose URI is mcp://<id>/<tool>, the
// dispatcher decodes the id, finds the owning connection, coerces the args to
// the tool's schema, and forwards the call over the SAME client. This is the
// remote half of "a remote tool looks local": our mcpTool.Call does exactly
// this, minus the URI codec (we register by name).
case "mcp:":
  const decoded = decodeMCPToolUri(uri);            // mcp://id/tool → [id, tool]
  if (!decoded) throw new Error(`Invalid MCP tool URI: ${uri}`);
  const [mcpId, toolName] = decoded;
  const client = MCPManagerSingleton.getInstance().getConnection(mcpId); // pooled conn
  if (!client) throw new Error("MCP connection not found");

  const coercedArgs = coerceArgsToSchema(args, extras.tool?.function?.parameters);
  const response = await client.client.callTool(    // ← our CallTool (tools/call)
    { name: toolName, arguments: coercedArgs },
    CallToolResultSchema,
    { timeout: client.options.timeout },
  );
  if (response.isError === true) {                  // ← our isError check
    throw new Error(JSON.stringify(response.content));
  }
  // ... response.content[] is then mapped into ContextItems (L144-180) ...

// ---------------------------------------------------------------------------
// READING MAP — follow these to see the full MCP path in upstream
// ---------------------------------------------------------------------------
// 1. core/context/mcp/MCPConnection.ts
//      - constructor (L81-99): builds the SDK Client {name, version}, capabilities.
//      - connectClient (L122-413): the lifecycle — pick transport, connect,
//        then the discovery block above (L289-357). Our McpClient.Initialize +
//        ListTools collapse this.
//      - constructStdioTransport (L556-613): the real transport our
//        inProcTransport stands in for (it spawns a child process over stdio).
// 2. core/context/mcp/MCPManagerSingleton.ts
//      - connections: Map<string, MCPConnection> (L10): one pooled connection per
//        server id — our serverID label hints at this (we keep a single client).
//      - createConnection / getConnection (L39-51): pool lookup, used by routing.
// 3. core/tools/callTool.ts
//      - encodeMCPToolUri / decodeMCPToolUri (L52-65): the mcp://id/tool codec.
//      - callToolFromUri (L67-185): the routing switch above; the mcp: arm is the
//        remote dispatch our mcpTool.Call mirrors.
//
// That trace — connect (MCPConnection) → pool (MCPManagerSingleton) → route
// (callTool) — is the real-source map for s10. It is the capstone: tools are no
// longer only local built-ins (s06), they can live behind a protocol.
