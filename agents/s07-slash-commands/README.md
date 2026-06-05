# s07 · Slash commands & prompt composition / 斜杠命令与提示词组装

> The `/command` system from [continuedev/continue](https://github.com/continuedev/continue)'s
> `core/commands` layer: one `Command` interface, a registry that resolves a
> leading `/name`, a parser that splits `/name args`, and commands that *compose
> a prompt* (from a template + args + context items) and optionally stream an LLM
> reply — a workflow layer distinct from free chat.
>
> continue 的 `core/commands` 层 `/command` 系统：一个 `Command` 接口、一个把开头
> `/name` 解析到命令的注册表、一个切分 `/name args` 的解析器，以及一组**组装提示词**
> （模板 + 参数 + 上下文 item）并可选地流式返回 LLM 回复的命令 —— 一个区别于自由聊天
> 的工作流层。

---

## What this teaches / 教什么

**EN** — How `/edit`, `/commit`, and custom commands are a *registered, prompt-
composing* layer, not a hard-coded `if`. We define one `Command` interface
(`Name` / `Description` / `Run(ctx, input, cctx) -> <-chan StreamChunk`), a
`Registry` (`map[string]Command`) that resolves a typed `/name`, a `ParseSlash`
that pulls `name + args` off a line (and reports "not a command" so the line
falls through to chat), and three commands: `/edit` (composes an edit prompt and
returns it — *compose only*), `/commit` (composes a prompt **and** streams it
through the LLM — *compose and call*), and `/help` (lists the registry). A
`templateCommand` + `convertCustomCommand` bridge a declarative, YAML-style
`SlashCommand { name, description, prompt }` into a runnable command with
`{{input}}` / `{{context}}` interpolation. This is the Go mirror of upstream's
`{ name, description, run }` command objects, `convertCustomCommandToSlashCommand`,
and the dispatch branch in `core/llm/streamChat.ts`.

**ZH** — `/edit`、`/commit` 和自定义命令为何是一个**已注册、组装提示词**的层，而非
写死的 `if`。我们定义一个 `Command` 接口（`Name` / `Description` /
`Run(ctx, input, cctx) -> <-chan StreamChunk`）、一个把 `/name` 解析到命令的
`Registry`（`map[string]Command`）、一个从行里抽出 `name + args` 的 `ParseSlash`
（并能报告"这不是命令"，让该行落回普通聊天），以及三个命令：`/edit`（组装编辑提示词并
返回 —— *只组装*）、`/commit`（组装提示词**并**通过 LLM 流式返回 —— *组装并调用*）、
`/help`（列出注册表）。`templateCommand` 加 `convertCustomCommand` 把一个声明式、
YAML 风格的 `SlashCommand { name, description, prompt }` 桥接成可运行命令，并支持
`{{input}}` / `{{context}}` 插值。这正是上游 `{ name, description, run }` 命令对象、
`convertCustomCommandToSlashCommand` 以及 `core/llm/streamChat.ts` 分发分支的 Go 翻版。

> Conceptually builds on s04 (context items folded into the prompt) and s02 (the
> `LLM` a command streams through), but stays a self-contained module.
> 概念上基于 s04（上下文 item 拼进提示词）与 s02（命令流式经过的 `LLM`），但本身是独立模块。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | canonical types — chat shape (`Message`/`StreamChunk`/`LLM`), `ContextItem`, declarative `SlashCommand` |
| `slash.go` | the engine — `Command` interface, `Registry`, `ParseSlash`, `Dispatch`, offline `FakeProvider` |
| `commands.go` | three commands (`/edit`, `/commit`, `/help`) + the declarative→runnable `convertCustomCommand` bridge |
| `main.go` | REPL demo: a `/`-line runs a command, anything else streams as chat (`-list`) |
| `slash_test.go` | parse, dispatch, unknown-command error, prompt composition, `/help` listing, custom template, streaming |

## Run it / 运行

```bash
cd agents/s07-slash-commands

# List the registered commands.
go run . -list

# Compose-only: /edit returns the edit prompt it builds (no model call).
echo '/edit make add variadic' | go run .

# Compose-and-call: /commit builds a prompt and streams the reply.
echo '/commit' | go run .

# A custom, YAML-style command defined in config — no Go per command.
echo '/summarize the quick brown fox' | go run .

# Not a slash command → the line streams as ordinary chat.
echo 'hello there friend' | go run .

# An unknown /name prints an error to stderr and the REPL keeps going.
echo '/nope x' | go run .
```

No network, no API key — the demo uses an offline `FakeProvider`. Swap in s02's
`AnthropicProvider` behind the same `LLM` interface for real replies. Output
shape is in `testdata/expected.txt`.

无需网络、无需 API key —— demo 用离线的 `FakeProvider`。把 s02 的 `AnthropicProvider`
插到同一个 `LLM` 接口后即可获得真实回复。输出形态见 `testdata/expected.txt`。

## Test it / 测试

```bash
GOWORK=off go vet ./...
GOWORK=off go build ./...
GOWORK=off go test -count=1 ./...
```

Tests are offline and hermetic — the `FakeProvider` echoes the composed prompt,
so assertions check the *prompt a command builds*, not a non-deterministic reply.

测试离线且自洽 —— `FakeProvider` 回显组装出的提示词，所以断言检查**命令组装出的提示词**，
而非不确定的回复。

## Key idea / 核心心智模型

A slash command is a *prompt composer with a name*. The registry and parser
depend only on the `Command` interface, never a concrete type — so `/share` or
`/test` is one more implementer, not a new `case`. The split that carries the
chapter is **compose-only** (`/edit` returns the prompt the edit pipeline will
send) vs **compose-and-call** (`/commit` streams the reply itself): both satisfy
the same `Run() -> <-chan StreamChunk`, so the dispatcher drains them
identically. The declarative `SlashCommand` path means a user adds a command in
YAML — name, description, prompt template — without writing any Go.

斜杠命令是**有名字的提示词组装器**。注册表与解析器只依赖 `Command` 接口，从不依赖具体
类型 —— 所以 `/share` 或 `/test` 只是再加一个实现，而非新增一个 `case`。贯穿本章的区分
是**只组装**（`/edit` 返回编辑流水线将要发送的提示词）与**组装并调用**（`/commit` 自己
流式返回回复）：两者都满足同一个 `Run() -> <-chan StreamChunk`，所以分发器以相同方式
消费它们。声明式 `SlashCommand` 路径意味着用户用 YAML 即可新增命令 —— 名字、描述、
提示词模板 —— 无需写任何 Go。

## Read more / 延伸阅读

- Walkthrough: [`docs/en/s07-slash-commands.md`](../../docs/en/s07-slash-commands.md) · [`docs/zh/s07-slash-commands.md`](../../docs/zh/s07-slash-commands.md)
- Upstream excerpt: [`upstream-readings/s07-slash-commands.ts`](../../upstream-readings/s07-slash-commands.ts)
- Real source: `core/commands/slash/customSlashCommand.ts` `convertCustomCommandToSlashCommand` (L3-16); `core/llm/streamChat.ts` legacy-slash-command branch (L54-115); `core/commands/slash/built-in-legacy/cmd.ts` `GenerateTerminalCommand` (L13-60)
