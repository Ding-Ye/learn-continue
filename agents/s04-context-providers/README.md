# s04 · Context providers (@-mention plugins) / 上下文提供方（@-提及插件）

> The `@`-mention plugin system from [continuedev/continue](https://github.com/continuedev/continue)'s
> `core/context` layer: one `ContextProvider` interface, a registry that resolves
> `@name` to a provider, and a parser that turns `@file x.go` into injected prompt
> context — extensibility by *adding an implementer*, not editing a switch.
>
> continue 的 `core/context` 层 `@`-提及插件系统：一个 `ContextProvider` 接口、一个把
> `@name` 解析到 provider 的注册表，以及一个把 `@file x.go` 变成注入提示词上下文的
> 解析器 —— 靠**新增实现**扩展，而非改 switch。

---

## What this teaches / 教什么

**EN** — How `@file` / `@codebase` are a *plugin system*, not a `switch`. We define
one `ContextProvider` interface (`Name` / `Title` / `Description` /
`GetContextItems`), a `Registry` (`map[string]ContextProvider`) that resolves a
typed `@name` to its provider, an `@`-mention parser that pulls `name + query` out
of a user line, and two concrete providers — `FileContextProvider` (`@file`, reads
a path and fences it) and `CurrentDirContextProvider` (`@currentDir`, lists a
folder). `Enrich` ties them together: parse → dispatch → prepend each returned
`ContextItem` as a context block ahead of the user's question. This is the Go
mirror of upstream's `BaseContextProvider.getContextItems` + the `Providers[]`
registry searched by `contextProviderClassFromName`.

**ZH** — `@file` / `@codebase`为何是**插件系统**而非 `switch`。我们定义一个
`ContextProvider` 接口（`Name` / `Title` / `Description` / `GetContextItems`）、一个
把 `@name` 解析到对应 provider 的 `Registry`（`map[string]ContextProvider`）、一个从
用户行里抽出 `name + query` 的 `@`-提及解析器，以及两个具体 provider ——
`FileContextProvider`（`@file`，读路径并加代码围栏）和 `CurrentDirContextProvider`
（`@currentDir`，列目录）。`Enrich` 把它们串起来：解析 → 分发 → 把每个返回的
`ContextItem` 作为上下文块拼在用户问题之前。这正是上游 `BaseContextProvider.getContextItems`
加上由 `contextProviderClassFromName` 检索的 `Providers[]` 注册表的 Go 翻版。

> Builds on s01's `Message` shape. s05 backs `@codebase` with a real embed-and-rank
> index; s07 composes slash-command prompts from these same context items.
> 基于 s01 的 `Message` 结构。s05 用真正的 embed-and-rank 索引支撑 `@codebase`；
> s07 用同样的上下文 item 组装斜杠命令的提示词。

## Files / 文件

| File | Role |
| --- | --- |
| `provider.go` | canonical types — `ContextItem`, the `ContextProvider` interface, s01's `Message`/`ContentBlock` |
| `context.go` | the engine — `Registry` (register/resolve), `ParseMentions`, `Enrich`, `BuildPrompt` |
| `providers.go` | two providers — `FileContextProvider` (`@file`) and `CurrentDirContextProvider` (`@currentDir`) |
| `main.go` | CLI demo: parse a line, dispatch, print the enriched prompt (`-dir`, `-list`) |
| `context_test.go` | register+resolve, file content, unknown @name, parser, multiple mentions, dir listing |

## Run it / 运行

```bash
cd agents/s04-context-providers

# List the registered providers.
go run . -list

# Resolve a single @file mention and print the prompt it composes.
go run . "summarize @file provider.go"

# Multiple mentions in one line — each becomes its own context block.
go run . "compare @file go.mod and @currentDir ."

# An unknown @name warns on stderr and is skipped (non-fatal).
go run . "hello @nope there"

# Point @file / @currentDir at a different workspace root:
go run . -dir /path/to/repo "open @file README.md"
```

No network, no API key — s04 only parses and reads local files. Output shape is in
`testdata/expected.txt`.

无需网络、无需 API key —— s04 只做解析和读本地文件。输出形态见 `testdata/expected.txt`。

## Test it / 测试

```bash
GOWORK=off go vet ./...
GOWORK=off go build ./...
GOWORK=off go test -count=1 ./...
```

Tests are offline and hermetic — every file/dir is created under `t.TempDir()`, so
they never touch your real workspace.

测试离线且自洽 —— 每个文件/目录都建在 `t.TempDir()` 下，绝不碰你的真实工作区。

## Key idea / 核心心智模型

A context provider is the open/closed principle made concrete: the `Registry` and
the parser depend only on the `ContextProvider` *interface*, never on a concrete
type. Teaching `@codebase`, `@web`, or `@mcp` means writing one more `GetContextItems`
and one `Register` call — the dispatch path never changes. Lookup is by the `@name`
handle (a `map`), so resolution is O(1) and a duplicate registration is caught
instead of silently shadowing.

上下文提供方是"开闭原则"的具象化：`Registry` 与解析器只依赖 `ContextProvider`
**接口**，从不依赖具体类型。要支持 `@codebase`、`@web` 或 `@mcp`，只需再写一个
`GetContextItems` 和一行 `Register` —— 分发路径永不改动。查找按 `@name` 句柄（一个
`map`），所以解析是 O(1)，且重复注册会被发现而非被悄悄覆盖。

## Read more / 延伸阅读

- Walkthrough: [`docs/en/s04-context-providers.md`](../../docs/en/s04-context-providers.md) · [`docs/zh/s04-context-providers.md`](../../docs/zh/s04-context-providers.md)
- Upstream excerpt: [`upstream-readings/s04-context-providers.ts`](../../upstream-readings/s04-context-providers.ts)
- Real source: `core/context/index.ts` `BaseContextProvider` (L10-38); `core/context/providers/index.ts` `Providers` / `contextProviderClassFromName` (L43-83); `core/context/providers/FileContextProvider.ts`
