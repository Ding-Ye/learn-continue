---
title: "s04 · 上下文提供方（@-提及插件）"
chapter: 4
slug: s04-context-providers
est_read_min: 11
---

# s04 · 上下文提供方（@-提及插件）

> 教什么：`@`-提及插件系统 —— `@file`、`@codebase` 为何是**一组接口实现的注册表**，而非一个 `switch`。一个 `ContextProvider` 契约、一个把 `@name` 解析到 provider 的 map 注册表、一个把指令变成注入提示词上下文的解析器。它单独成章，是因为这正是 Continue 的扩展接缝：每一个新知识源都从这里接入。

---

## Problem / 问题

到 s03 为止，我们能加载配置、按角色选模型、流式输出回复。但模型只知道我们发给它的消息里的内容。真正的编码助手会让用户**指向某个东西**：`@file src/main.go`、`@currentDir .`、`@codebase "auth flow"`。每一个都从不同来源拉取不同内容 —— 磁盘上的一个文件、一份目录清单、一次 embed-and-rank 检索。

支持它们最朴素的写法是 `switch mention { case "file": …; case "codebase": … }`。三个还行，三十个就烂掉了：每加一个来源都要改同一个函数，分发器把触手伸进文件 I/O 和向量嵌入，而且不 fork 内核就加不了 provider。Continue 自带 **40+** 个上下文提供方。本章的问题是：怎样让"加第 41 个"成为一行改动，而不是对分发器动手术？

## Solution / 解决方案

让每一个 `@`-来源都实现**同一个接口**，并通过**同一个注册表**被发现。`ContextProvider` 暴露一个 `Name()`（`@` 句柄）、几个标签，以及唯一要紧的方法 —— `GetContextItems(ctx, query) ([]ContextItem, error)`。注册表是一个 `map[string]ContextProvider`；解析 `@name` 就是一次 map 查找。解析器从用户行里抽出 `name + query`；`Enrich` 分发每个提及、收集返回的 `ContextItem`，并把它们拼在用户真正的问题之前。

三个设计决策撑起本章：

1. **注册表只依赖接口。** 加 `@web` 就是写一个 `GetContextItems` 加一行 `Register`。分发路径永不改动 —— 对扩展开放、对修改封闭。
2. **按句柄查找，O(1)，且冲突会被发现。** 以 `Name()` 为键的 `map` 瞬时解析；重复 `Register` 返回错误，而不是悄悄遮蔽第一个 provider。
3. **enrich 是非致命的。** 拼错的 `@nosuch` 记一条警告并跳过 —— 一个坏指令绝不能中断对话。这呼应上游"配置出错就用默认值"的哲学。

## How It Works / 工作原理

```ascii-anim frames=2
┌──────────────────────────────────────────────────────────────┐
│  用户行:  "summarize @file main.go and @currentDir ."        │
│        │                                                      │
│        ▼  ParseMentions（解析提及）                           │
│   [{file, main.go}, {currentDir, .}]   + 残文 "summarize"    │
│        │                                                      │
│        ▼  Registry.Resolve(name)   (map[string]Provider)     │
│   @file ───► FileContextProvider.GetContextItems("main.go")  │
│   @currentDir ─► CurrentDirContextProvider.GetContextItems(".")│
│        │                                                      │
│        ▼  BuildPrompt（组装提示词）                           │
│   [system: main.go ```…```] [system: 目录清单] [user: …]     │
└──────────────────────────────────────────────────────────────┘
```

核心 40 来行（节选自 [`agents/s04-context-providers/context.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s04-context-providers/context.go)）：

```go
// Registry 持有可用的上下文提供方集合，以 @name 为键。
type Registry struct {
	providers map[string]ContextProvider
}

// Register 以 Name() 为键登记一个 provider；重复登记是错误，而非悄悄覆盖。
func (r *Registry) Register(p ContextProvider) error {
	name := p.Name()
	if name == "" {
		return fmt.Errorf("context provider has empty name")
	}
	if _, exists := r.providers[name]; exists {
		return fmt.Errorf("context provider %q already registered", name)
	}
	r.providers[name] = p
	return nil
}

// Resolve 按 `@` 后输入的名字查找 provider（comma-ok 惯用法）。
func (r *Registry) Resolve(name string) (ContextProvider, bool) {
	p, ok := r.providers[name]
	return p, ok
}

// Enrich 解析整行、运行每个解析到的 provider，并组装消息：
// 每个 ContextItem 一个 system 块，最后是用户的残文。
func (r *Registry) Enrich(ctx context.Context, line string) (EnrichedPrompt, error) {
	mentions, residual := ParseMentions(line)
	var out EnrichedPrompt
	for _, m := range mentions {
		provider, ok := r.Resolve(m.Name)
		if !ok {
			out.Warnings = append(out.Warnings,
				fmt.Sprintf("no context provider named @%s (skipped)", m.Name))
			continue
		}
		items, err := provider.GetContextItems(ctx, m.Query)
		if err != nil {
			out.Warnings = append(out.Warnings,
				fmt.Sprintf("@%s failed: %v (skipped)", m.Name, err))
			continue
		}
		out.Items = append(out.Items, items...)
	}
	out.Messages = BuildPrompt(out.Items, residual)
	return out, nil
}
```

**4 个非显然之处**：

1. **接口就是全部 API。** `Registry`、`ParseMentions`、`Enrich` 从不提及任何具体 provider —— 它们只碰 `ContextProvider`。所以 `providers.go` 可以被删掉重写而不动 `context.go`。上游用 `BaseContextProvider` 加 `Providers[]` 这个**类**数组达成同样效果。
2. **解析是 comma-ok，而非抛错。** `Resolve` 返回 `(provider, bool)`，让调用方分清"没有这个 `@name`"和"一个合法地返回了零个 item 的 provider"。`Enrich` 把前者变成警告，而非失败。
3. **`@name` 解析会拒绝邮箱地址。** 一个提及只在行首或空白之后的 `@` 处开始，所以 `a@b.com` 被当作普通散文。query 是句柄后的单个 token（路径/参数），这让两个提及可以共处一行。
4. **每个 `ContextItem` 成为独立的 `system` 块。** `BuildPrompt` 为每个 item 产出一条界限清晰的消息（带 `Name — Description` 头），用户问题放最后 —— 于是模型看到的是有出处标注的上下文，而非一锅粥。

## What Changed / 与 s03 的变化

s03 止步于"加载配置 → 选一个模型"。s04 在用户行与聊天调用之间插入一个**可插拔的输入增强层**：

```diff
  // s03：用户文本直接进模型。
- messages := []Message{ textMessage("user", userLine) }
- stream, _ := selectedModel.StreamChat(ctx, messages)

  // s04：解析 @-提及、运行 provider，先把它们的上下文拼在前面。
+ reg := NewRegistry()
+ reg.Register(NewFileContextProvider(dir))
+ reg.Register(NewCurrentDirContextProvider(dir))
+ enriched, _ := reg.Enrich(ctx, userLine)   // []system 上下文 + [user] 残文
+ // enriched.Messages 可喂给 s01 的 Chat()；enriched.Warnings → stderr
```

新词汇是 `ContextProvider`（契约）、`Registry`（发现）、`ContextItem`（注入上下文的单元）。语义上：聊天循环不再看到**原始**用户行 —— 它看到的是一条已被解析出指令的行，每条指令的内容由一个独立插件解析、作为上下文拼在前面。这一层正是 s05（`@codebase` 由检索支撑）和 s07（斜杠命令提示词组装）所依赖的。

## Try It / 动手试一试

```bash
cd agents/s04-context-providers

# 查看已登记的 provider。
go run . -list

# 解析一个 @file 提及；打印它组装出的提示词。
go run . "summarize @file provider.go"

# 一行里两个提及 —— 各自成为一个上下文块。
go run . "compare @file go.mod and @currentDir ."

# 未知 @name → stderr 上一条警告，跳过（非致命）。
go run . "hello @nope there"

# 测试（离线、自洽 —— 每个文件都在 t.TempDir() 下）：
go test -v ./...
```

期望输出形态：

```
$ go run . "summarize @file go.mod"
Resolved 1 context item(s) from 1 mention(s).

[system]
go.mod — go.mod
```go.mod
module learn-continue/s04

go 1.23
```

[user]
summarize
```

未知 provider 会向 stderr 打印 `warning: no context provider named @nope (skipped)`，并仍然组装出 `[user]` 块。退出码 0；测试无需 API key。

## Upstream Source Reading / 上游源码阅读

Continue 的等价实现住在三个小文件里。`BaseContextProvider`（`core/context/index.ts`）是契约 —— 一个抽象方法 `getContextItems(query, extras)`。`Providers[]` 数组（`core/context/providers/index.ts`）是注册表，由 `contextProviderClassFromName` 检索。`FileContextProvider.ts` 是最简单的真实实现。最大的差别：上游在调用时给每个 provider 一个 `extras` 依赖包（ide、llm、embeddings、reranker），让 provider 保持无状态；我们 s04 的 provider 直接读文件系统，把这个依赖留到 s05 再引入。

```upstream:core/context/index.ts#L10-L38
export abstract class BaseContextProvider implements IContextProvider {
  options: { [key: string]: any };

  constructor(options: { [key: string]: any }) {
    this.options = options;
  }

  // 类静态元数据：{ title, displayTitle, type, ... }。
  // `title` 就是用户输入的 @name；注册表按它匹配。
  static description: ContextProviderDescription;

  get description(): ContextProviderDescription {
    return (this.constructor as any).description;
  }

  // 每个 provider 唯一要实现的方法。`query` 是 @name 之后的文本；
  // `extras` 是调用时传入的 DI 包（ide、llm、embeddings、reranker），
  // 让 provider 保持无状态。我们的 Go ContextProvider 砍掉了 `extras`。
  abstract getContextItems(
    query: string,
    extras: ContextProviderExtras,
  ): Promise<ContextItem[]>;

  // @-菜单的模糊搜索列表。默认空；s04 完全省略它。
  async loadSubmenuItems(
    args: LoadSubmenuItemsArgs,
  ): Promise<ContextSubmenuItem[]> {
    return [];
  }

  get deprecationMessage(): string | null {
    return null;
  }
}
```

**对照阅读要点**：

- **只有一个方法，而非一堆**：上游唯一的抽象成员是 `getContextItems`；其余（`description`、`loadSubmenuItems`、`deprecationMessage`）都有默认实现。我们的接口让 `GetContextItems` 居中，把 `description` 折成三个平凡的 getter。
- **`extras` 是我们推迟的依赖接缝**：上游在调用时注入 `ide`、`llm`、`embeddings`、`reranker`。s04 的 provider 不需要它们（直接读文件）；s05 的 `@codebase` 正是 `embeddings` 回归之处。
- **数组扫描 vs map 查找**：`contextProviderClassFromName` 做的是 `Providers.find(cls => cls.description.title === name)` —— 线性扫描。我们用 `map[string]ContextProvider` 实现 O(1) 的 `Resolve`；语义一致，差别只在规模。
- **`description.type`（"submenu" vs "normal"）**：上游用它标记需要模糊搜索选择器的 provider。我们整个砍掉了选择器（`loadSubmenuItems`），因为 s04 教的是 *getContextItems* 契约，不是 @-菜单 UI —— 一个刻意的"正确但不完整"的取舍。
- **带围栏的 `content` 原样照搬**：`FileContextProvider.ts` 返回 `` `\`\`\`${path}\n${content}\n\`\`\`` `` —— 我们保留完全相同的围栏，让模型收到带出处标注的代码块。

**想读更多**：从 `core/context/index.ts` 的 `BaseContextProvider` 入手，跟着 `getContextItems` 进 `core/context/providers/FolderContextProvider.ts`（它一行的方法体调用 `retrieveContextItemsFromEmbeddings`），再读 `core/context/providers/MCPContextProvider.ts`。这条线就是 s04 → s05（检索）→ s10（MCP）的真实代码地图。

---

**下一节预告**：s05 用真正的 chunk → embed → 余弦排序索引支撑 `@codebase` / `@folder` provider，让一个提及返回**最相关**的片段，而非整个文件。
