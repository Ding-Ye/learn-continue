---
title: "附录A · 上下文提供方作为插件系统"
slug: appendix-a-context-providers-plugin-system
kind: appendix
est_read_min: 9
---

# 附录A · 上下文提供方作为插件系统

> 一篇围绕 `s04` 背后思想的深度叙述：Continue 里每一个 `@`-提及来源，都是同一个接口的一个实现者，通过同一个中心注册表被发现，并且只在用户真正召唤它时才被惰性调用。这就是 Continue 的可扩展性接缝——40 多个知识来源在这里插入，而没有任何人需要去改一个分发器。

---

## 这份附录讲什么

`s04` 给你看的是*代码*：一个 `ContextProvider` 接口、一个基于 `map` 的注册表、一个 `@`-提及解析器。这份附录讲的是这段代码所例示的那个*思想*——**插件模式**，以及为什么 Continue 把"上下文"建模成一个插件系统，而不是一张功能清单。

当你在 Continue 里输入 `@file src/main.go` 或 `@codebase "auth flow"` 时，你并不是在调用一个内置命令。你是在*点名一个插件*并递给它一个查询。这个插件从它知道如何读取的地方去读——磁盘、向量索引、GitHub API、你的剪贴板、一个远程 MCP 服务器——然后交回一个统一的"上下文"单元，被前置拼接进提示词。聊天循环永远不会知道 `@codebase` 是什么；它只知道*某个提供方*返回了一些 `ContextItem`。

正是这一层间接，让 Continue 能够发布数十个上下文来源、还能接纳社区贡献的来源，而聊天路径自始至终都不需要长出一个 `switch`。这份附录的目标是把这个模式讲明白：点出契约、沿着真实的上游文件追踪它、把它和我们的 Go mini 对照、再为你指出延伸阅读的去处。读完之后，你应该能够看着任意一个尚不存在的新 `@`-来源，准确说出它必须提供哪三样东西、以及它会在哪里注册。

## 心智模型

把提示词想象成一条带有可插拔前置工位的流水线：

```
   用户输入:  "explain @file auth.go and @codebase login"
                         │
                         ▼
              ┌──────────────────────┐
              │   @-提及解析器          │  抽出 (name, query) 对
              └──────────┬───────────┘
                         │  @file→auth.go   @codebase→login
                         ▼
              ┌──────────────────────┐        ┌──────────────────────────┐
              │   Providers 注册表      │──查找→ │  IContextProvider 实现者  │
              │  (title → provider)   │        │  file · codebase · web · │
              └──────────┬───────────┘        │  terminal · mcp · …      │
                         │                     └──────────────────────────┘
              getContextItems(query, extras)
                         │  返回 []ContextItem
                         ▼
              ┌──────────────────────┐
              │  前置拼接进提示词        │ → model.streamChat(...)
              └──────────────────────┘
```

这份契约小到可以装进脑子里。上游把它叫做 `IContextProvider`（`core/index.d.ts`）。它是两个想法焊在一起：

1. **一份 `description`**——静态元数据：`title`（用户输入的 `@`-句柄，例如 `"file"`）、`displayTitle`（菜单标签，`"Files"`）、一行 `description`、一个 `type`（`"normal"` | `"submenu"` | …），以及可选的 `dependsOnIndexing` 列表。`title` 就是*主键*：注册表靠匹配它来找到提供方。
2. **一个行为**——`getContextItems(query, extras)` 返回 `Promise<ContextItem[]>`。这是唯一真正干活的方法。一个提供方产出的一切都从这里流出。

最关键的设计动作是**通过 `extras` 做依赖注入**。一个提供方并不持有对 IDE、LLM、嵌入模型或重排器的引用。它们在*调用时*随 `extras` 包到达（`ide`、`llm`、`embeddingsProvider`、`reranker`、`fetch`、……）。于是提供方实际上是 `(query, extras) → items` 的无状态函数。这正是让它们注册起来廉价（无需接线）、测试起来轻松（传一个假的 `extras`）、调用起来可以安全惰性化（在被某个提及点名之前什么都不会跑）的原因。一个需要已建索引的提供方会通过 `dependsOnIndexing` 提前声明——`@codebase` 声明 `["embeddings", "fullTextSearch", "chunk"]`——这样宿主可以在调用前拒绝或警告，而不是在检索中途失败。

相对于硬编码 `switch` 的胜利，是最纯粹形态的开闭原则：分发路径对修改是**封闭**的（它只认接口），而提供方集合对扩展是**开放**的（加一个实现者、注册它）。加第 41 个提供方是一个新文件加一行数组条目——永远不是去改那段*运行*提供方的代码。

## 在上游里的位置

钉在 SHA `cb273098d968906d25ee737b454f0b5f13ea2482` 上，这个模式就活在 `core/` 下寥寥几个小文件里：

- **契约**——`core/index.d.ts:261` 声明 `interface IContextProvider`：一个 `get description()` getter、`:264` 处的 `getContextItems(query, extras)`、`:269` 处的 `loadSubmenuItems(args)`、以及 `:271` 处的 `deprecationMessage` getter。整个插件表面，十一行讲完。
- **description 形状**——`core/index.d.ts:188` 定义 `ContextProviderDescription`，含 `title`、`displayTitle`、`description`、可选 `renderInlineAs`、`type` 与可选 `dependsOnIndexing`。`title` 字段被标注为 `ContextProviderName` 类型，昭示它就是查找键。
- **被注入的依赖**——`core/index.d.ts:199` 定义 `ContextProviderExtras`：`config`、`fullInput`、`embeddingsProvider`、`reranker`、`llm`、`ide`、`selectedCode`、`fetch`、`isInAgentMode`。这是调用时递给每个提供方的依赖注入包，也是提供方得以保持无状态的原因。
- **抽象基类**——`core/context/index.ts:10` 是 `abstract class BaseContextProvider implements IContextProvider`。它存 `options`（`:11`），通过实例 getter 把子类的 `static description` 暴露出来（`:19-21`），声明 `abstract getContextItems`（`:24-27`），并给 `loadSubmenuItems` 一个默认空实现（`:29-33`）。每一个发布出去的提供方都继承它。
- **注册表**——`core/context/providers/index.ts:43` 是 `export const Providers: (typeof BaseContextProvider)[]`，一个扁平的数组字面量，列出每一个提供方类：`FileContextProvider`、`CodebaseContextProvider`、`HttpContextProvider`、`MCPContextProvider`、`TerminalContextProvider`，一路到 `:75` 还有约 26 个。注册*就是*成为这个数组的成员。
- **查找**——`core/context/providers/index.ts:77` 是 `contextProviderClassFromName(name)`，它做的是 `Providers.find((cls) => cls.description.title === name)`（`:80`）。一次匹配 `description.title` 的线性扫描——这正是我们 Go `map` 查找所替代的那一步解析。
- **一个极简实现者**——`core/context/providers/FileContextProvider.ts:19` 继承基类，把 `static description` 设为 `title: "file"`（`:20-25`），并实现 `getContextItems`（`:27-51`）：把查询当作路径，经 `extras.ide.readFile` 读取（`:33`），返回一个带围栏的 `ContextItem`（`:40-50`）。注意它从不 import 任何 IDE——它用的是 `extras` 里的那一个。
- **一个声明依赖的实现者**——`core/context/providers/CodebaseContextProvider.ts:9` 设置 `dependsOnIndexing: ["embeddings", "fullTextSearch", "chunk"]`（`:16`），并把 `getContextItems`（`:19-24`）实现成一行，委托给 `retrieveContextItemsFromEmbeddings(extras, this.options, undefined)`（`:23`）。和 `@file` 完全相同的接口，背后却是截然不同的机器——这正是全部用意所在。
- **扩展故事**——`core/context/providers/index.ts` 里同一个数组包含 `HttpContextProvider`（`:52`）和 `MCPContextProvider`（`:71`）。一个 HTTP 端点和一个远程 MCP 服务器，加入插件集合的方式和一个本地文件读取器一模一样：实现接口、加一行。不需要 fork。

按顺序读完这九处引用，你就见过了整个模式：一份契约、一份 description、一个依赖注入包、一个抽象基类、一个注册表数组、一次按名查找、以及三个复杂度递增却共享同一签名的提供方。

## 我们的 mini 怎么体现

`agents/s04-context-providers` 就是同一个模式，缩成一个可运行的 Go 模块，把网络和 UI 磨掉了。映射是一一对应的：

- **契约** 在 `agents/s04-context-providers/provider.go` 里以 `interface ContextProvider` 出现。我们把上游的 `static description` getter 拍平成三个小方法——`Name()`（上游的 `description.title`）、`Title()`（`displayTitle`）、`Description()`——并保留那个承重的 `GetContextItems(ctx, query) ([]ContextItem, error)`。那里的文档注释把上游血缘交代得很清楚。
- **依赖注入包被刻意丢掉了。** 上游把 `extras`（ide/llm/embeddings/reranker）穿进每一次调用；我们的提供方是自包含的（它们直接读文件系统），所以没有 `extras` 参数。`provider.go` 里的注释把这一点标成唯一一处有意的简化——也就是当某个提供方需要 LLM 时，你会重新引入依赖包的那道接缝。
- **注册表** 是 `agents/s04-context-providers/context.go` 里的 `Registry`——一个按 `Name()` 作键的 `map[string]ContextProvider`。`Resolve(name)` 是上游 `Providers.find(... description.title === name)` 线性扫描的 O(1) 对应物；`Register` 甚至会*抓住*上游数组会默默容忍的那种重复句柄冲突。
- **提供方** 在 `agents/s04-context-providers/providers.go` 里：`FileContextProvider` 是 `FileContextProvider.ts` 的忠实移植——查询即路径、读取、返回一个带围栏的 `ContextItem`，配上 basename 与短路径标签。`CurrentDirContextProvider` 顶替 `@folder`/`@codebase` 这一族，但它列目录而不跑检索，让 `s04` 保持无网络（嵌入并排序的那个版本是 `s05`）。
- **惰性、前置于聊天的流程** 是 `context.go` 里的 `Enrich`：解析 `@name query` 对，逐个经注册表解析，只调用被点名的提供方，收集它们的 `ContextItem`，再用 `BuildPrompt` 把它们作为 system 消息拼在用户残余问题之前——和上游在 `model.streamChat` 之前收集条目时所用的形状完全一致。

在那个目录里跑 `go run . -list` 看注册表把自己枚举出来，或者跑 `go run . "summarize @file provider.go"` 看一个提及如何解析成前置上下文。`providers.go` 里那些编译期断言 `var _ ContextProvider = (*FileContextProvider)(nil)`，正是 Go 在陈述上游用 `extends BaseContextProvider` 所陈述的同一件事："这个类型遵守插件契约。"

## 延伸阅读

- **上游，按此顺序：** `core/index.d.ts:261`（`IContextProvider`）→ `core/index.d.ts:188`（`ContextProviderDescription`）→ `core/index.d.ts:199`（`ContextProviderExtras`）→ `core/context/index.ts:10`（`BaseContextProvider`）→ `core/context/providers/index.ts:43`（`Providers` 注册表）→ `core/context/providers/FileContextProvider.ts` → `core/context/providers/CodebaseContextProvider.ts`。
- **不靠继承的自定义提供方：** `core/index.d.ts:217` 定义 `CustomContextProvider`，即 Continue 会适配进同一接口的那种对配置友好的形状（`title` + `getContextItems`）——证明这个模式接纳外部插件，而不只是内置项。
- **条目在哪里被消费：** 把一个返回的 `ContextItem`（`core/index.d.ts:459`）追进提示词，去看那个统一返回类型带来的回报。
- **我们的章节文档：** `docs/zh/s04-context-providers.md` 逐节走读 Go 实现。
- **姊妹附录：** `docs/zh/appendix-b-upstream-map.md` 是用来把每一章和它的上游源头逐一对照的文件-章节表。
- **设计原则：** 去读"开闭原则"与"依赖注入"——这份附录就是这两者的一个具体、完整的实例。
