// Source: core/commands/slash/customSlashCommand.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/commands/slash/customSlashCommand.ts
// Also: core/llm/streamChat.ts and core/commands/slash/built-in-legacy/cmd.ts (same SHA).
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalinks for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// A slash command in Continue has two forms and one dispatcher:
//
//   1. The DECLARATIVE form — a { name, description, prompt } object a user
//      writes in config. convertCustomCommandToSlashCommand normalizes it
//      (strips a leading "/", fills defaults). (customSlashCommand.ts)
//   2. The RUNNABLE form — a { name, description, run } object where `run` is an
//      async generator that yields strings / chat-message deltas. The built-in
//      commands (cmd, commit, share, …) are written this way. (built-in-legacy/)
//   3. The DISPATCHER — streamChat.ts's legacy-slash-command branch: find the
//      command by name, call run({ input, llm, contextItems, … }), and re-yield
//      its deltas as assistant chunks.
//
// Our Go s07 maps this onto: a declarative SlashCommand struct (provider.go), a
// runnable Command interface with Run(...) -> <-chan StreamChunk (slash.go), a
// Registry.Dispatch that mirrors the branch below, and convertCustomCommand /
// templateCommand bridging declarative → runnable (commands.go).

// =================  core/commands/slash/customSlashCommand.ts  L3-L16  ========
// THE DECLARATIVE → normalized bridge. The only real logic: strip a leading "/"
// off the name. Everything else is carried across. Our convertCustomCommand
// does exactly this (and then wraps it in a runnable templateCommand).
export function convertCustomCommandToSlashCommand(
  customCommand: CustomCommand,
): SlashCommandWithSource {
  const commandName = customCommand.name.startsWith("/")
    ? customCommand.name.substring(1) // <- strip the leading slash (we do too)
    : customCommand.name;
  return {
    name: commandName,
    description: customCommand.description ?? "",
    prompt: customCommand.prompt, // <- the template; interpolated at run time
    source: "json-custom-command",
    sourceFile: customCommand.sourceFile,
  };
}

// =====================  core/llm/streamChat.ts  L54-L115  ====================
// THE DISPATCHER. This is the heart of the chapter: the fork between "run a
// slash command" and "plain chat". Registry.Dispatch in slash.go is the Go
// mirror — resolve by name, run, re-yield; an unknown name is a clean error.
if (legacySlashCommandData) {
  const { command, contextItems, historyIndex, input, selectedCode } =
    legacySlashCommandData;

  // Resolve "/name" → command by linear .find(). (We use a map for O(1).)
  const slashCommand = config.slashCommands?.find(
    (sc) => sc.name === command.name,
  );
  if (!slashCommand) {
    throw new Error(`Unknown slash command ${command.name}`); // clean error
  }
  if (!slashCommand.run) {
    throw new Error(`Slash command not found`);
  }

  // Hand the command its dependency bundle: the parsed input, the model to
  // stream through, the resolved context items (s04's output), history, etc.
  // Our CommandContext keeps the three that matter: Input, ContextItems, LLM.
  const gen = slashCommand.run({
    input, // the text after "/name"
    history: messages,
    llm: model, // the command may stream through this
    contextItems, // folded into the composed prompt
    params: command.params,
    ide,
    selectedCode,
    config,
    completionOptions,
    abortController, // cancellation — our ctx context.Context
  });

  // Drive the async generator, re-yielding each delta as an assistant chunk.
  // This loop is exactly what drain() + the channel range do in Go.
  let next = await gen.next();
  while (!next.done) {
    if (abortController.signal.aborted) break;
    if (next.value) {
      yield { role: "assistant", content: next.value };
    }
    next = await gen.next();
  }
  return next.value;
} else {
  // ELSE: not a slash command → plain chat (the s01 path). Our ParseSlash
  // returns ok=false here and the caller streams the raw line instead.
  const gen = model.streamChat(messages, abortController.signal, completionOptions);
  // … re-yield chunks (elided) …
}

// =============  core/commands/slash/built-in-legacy/cmd.ts  L13-L60  =========
// A CONCRETE RUNNABLE COMMAND. /cmd composes a prompt from `input` and STREAMS
// the reply — the "compose AND call" shape our /commit copies. (Our /edit is
// the "compose only" cousin: it builds the prompt and returns it, no model.)
const GenerateTerminalCommand: SlashCommand = {
  name: "cmd",
  description: "Generate a shell command",
  run: async function* ({ ide, llm, input }) {
    if (input.trim() === "") {
      yield "Please provide a description of the shell command…"; // empty-arg guard
      return;
    }
    // Compose the prompt from the user's input, then drive the model.
    const gen = llm.streamComplete(
      `The user has made a request to run a shell command. Their description
of what it should do is:\n\n"${input}"\n\nPlease write a shell command …`,
      new AbortController().signal,
    );
    let cmd = "";
    for await (const line of streamLines(gen)) {
      // … pick the command line out of the stream (elided) …
      cmd = line.trim();
      break;
    }
    yield `Generated shell command: ${cmd}`; // a yielded delta == our StreamChunk
  },
};
// =====================  end excerpt  =====================

// ---------------------------------------------------------------------------
// READING MAP  (follow the real source in this order)
// ---------------------------------------------------------------------------
// 1. core/commands/slash/customSlashCommand.ts → convertCustomCommandToSlash-
//      Command (L3) — declarative { name, prompt } → normalized command. We
//      port this as convertCustomCommand + templateCommand.
// 2. core/llm/streamChat.ts → the `if (legacySlashCommandData)` branch (L54) —
//      the dispatcher. Resolve by name, run(), re-yield. == Registry.Dispatch.
// 3. core/commands/slash/built-in-legacy/cmd.ts → GenerateTerminalCommand (L13)
//      — a runnable command that composes a prompt and streams. == our /commit.
//      (commit.ts and share.ts are two more, each ~20 lines.)
// 4. core/commands/slash/promptFileSlashCommand.ts and ruleBlockSlashCommand.ts
//      — other *sources* of declarative commands (prompt files, rule blocks),
//      all converging on the same { name, description, prompt } shape.
// 5. core/commands/slash/mcpSlashCommand.ts — commands sourced from an MCP
//      server. That is a doorway to s10 (MCP integration).
//
// That trace is the real-source map for s07's slash-command layer: a declarative
// spec, a dispatcher, and runnable commands that compose prompts (± a model call).
