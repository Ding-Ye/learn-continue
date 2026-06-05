---
title: "s03 · 配置系统与按角色选模型"
chapter: 3
slug: s03-config-system
est_read_min: 11
---

# s03 · 配置系统与按角色选模型

> 教什么：把"用哪个模型"变成数据的那一层配置系统。我们解析配置文件，把其中的模型按 **role**（角色：chat / edit / autocomplete / embed / rerank）分组，按角色解析出唯一一个模型，再用一个会缓存、能重载的 `ConfigHandler` 把它包起来。它单独成章，是因为后面每一个特性都从这一个对象里读自己的模型。

---

## Problem / 问题

s02 让 provider 变得可插拔：一个 `LLM` 接口，背后是 Anthropic 和 OpenAI，用一个命令行 flag 来选。对"只有一个模型的 demo"来说够用了。但真实的助手会**同时**用好几个模型——聊天用强模型，行内编辑用便宜的快模型，自动补全用代码模型，检索用向量化模型。一个 flag 只能点名一个 provider，表达不了"聊天用 Sonnet，但自动补全用 Codestral"。

所以这一章要回答的问题是：**角色 → 模型 的映射放在哪里，由谁来解析？** 上游的答案是一个配置文件（`config.yaml`），被解析成两张平行的表——`modelsByRole`（某角色下所有可用的模型）和 `selectedModelByRole`（被选中的那一个）——全部由一个 660 行的 `ConfigHandler` 管理，它还会监听文件、变化时重载。一个想法摊开成这么大一片。这一章把想法抽出来：进去的是一串带角色标签的模型，出来的是每个角色对应的那个模型，而且不重启就能重载。

## Solution / 解决方案

让选择由数据驱动。配置是一个扁平的 `models:` 列表，每一项带一个 `role`。加载时我们把这个列表**索引**成一张 `role → []ConfigModel` 的表；解析一个角色就是"取它名下的第一个模型"。一个 `providerName → 构造器` 的工厂把选中的那一项变成一个真正的 `LLM`，于是再也没人手工 new 一个 provider——配置说了算。

三个关键决策：

1. **一个扁平列表，两个派生视图。** 文件里平铺地存模型；我们算出 `modelsByRole`（全部可用），再解析出 `selectedModelByRole`（第一个胜出，按文件顺序）。这正是上游的拆法——文件是唯一真相源，两张表只是便利。
2. **优雅解析，绝不 panic。** `SelectModel(role)` 先试精确的角色，再退到 `chat` 默认角色，最后返回一个**错误**。未知的 provider 名同样是错误而非崩溃——这是配置层必须有的安全纪律，因为输入是用户手改的。
3. **`ConfigHandler` 持有缓存和重载。** 特性调用 handler 而不是 `LoadConfig`，于是它们共享同一份解析好的配置；`Reload()` 重读文件、原子地换掉缓存、自增计数、通知监听者——这正是上游 `reloadConfig` 最承重的那一小片。

## How It Works / 工作原理

```ascii-anim frames=2
┌────────────────────────────────────────────────────────────────┐
│  config.json（扁平 models[]，每项带 role）                      │
│        │  LoadConfig + index()                                  │
│        ▼                                                        │
│  Config.byRole :  chat → [Sonnet, GPT-4o]                      │
│                   edit → [Haiku]                               │
│                   embed→ [Embed-3]                             │
│        │  SelectModel("autocomplete")                          │
│        ▼                                                        │
│  该角色第一个  →  否则退到 chat  →  否则报错                   │
│        │  BuildLLM（providerName → 构造器工厂）                │
│        ▼                                                        │
│  LLM.StreamChat(...)        ConfigHandler 缓存以上全部          │
│                             Reload() 重读并通知监听者           │
└────────────────────────────────────────────────────────────────┘
```

核心解析逻辑（节选自
[`agents/s03-config-system/config.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s03-config-system/config.go)）：

```go
// SelectModel 解析某角色对应的唯一模型 —— 即上游的 selectedModelByRole[role]。
// 解析顺序：
//   1. 该精确角色下声明的第一个模型（按文件顺序，第一个胜出）；
//   2. 若没有，退到 DefaultRole（"chat"）下的第一个模型；
//   3. 若连它也为空，返回 error（绝不解引用零值模型）。
func (c *Config) SelectModel(role string) (ConfigModel, bool, error) {
	if c.byRole == nil {
		c.index()
	}
	if models := c.byRole[role]; len(models) > 0 {
		return models[0], true, nil
	}
	if role != DefaultRole {
		if models := c.byRole[DefaultRole]; len(models) > 0 {
			return models[0], false, nil // 回退（exact == false）
		}
	}
	return ConfigModel{}, false, fmt.Errorf(
		"no model configured for role %q (and no %q fallback)", role, DefaultRole)
}

// BuildLLM 先解析角色，再用工厂构造它的 provider。
// 未知的 provider 名是一个干净的 error —— 绝不 panic。
func (c *Config) BuildLLM(role string) (LLM, ConfigModel, error) {
	model, _, err := c.SelectModel(role)
	if err != nil {
		return nil, ConfigModel{}, err
	}
	factory, ok := providerRegistry[model.Provider]
	if !ok {
		return nil, model, fmt.Errorf("unknown provider %q for model %q (role %q)",
			model.Provider, model.Title, role)
	}
	llm, err := factory(model)
	return llm, model, err
}
```

**四个非显然之处**：

1. **那个 `bool` 返回值就是"是否回退"的信号。** `SelectModel` 返回 `(model, exact, err)`。`exact == false` 意思是"这是从 chat 回退来的，不是你要的那个角色"——demo 正是在这些行上打印 `[fallback -> chat]`。它让调用方无需第二次查表就能区分"配置过的"和"借来的"。
2. **空 `role` 默认归到 `chat`。** `index()` 把没有 role 的模型塞进 `DefaultRole`，对应上游的"未指定就默认 chat 角色"（`load.ts` L342-347）。所以一份只列了一个模型的极简配置，照样能回答 `SelectModel("chat")`。
3. **工厂是一张 `map`，不是 `switch`。** 加一个 provider 只需加一个注册项，调用方一行都不用改。这就是"从配置数据而非 flag 里选 provider"带来的开闭原则红利——s04 给上下文 provider 用的也是同一种注册表形状。
4. **解析是惰性的，并和缓存绑在一起。** `index()` 只跑一次（由 `byRole == nil` 守卫）；`SelectModel` 会重新检查但绝不重建。`ConfigHandler` 再把整个 `*Config` 缓存住，于是热路径上的 `SelectModel` 永远不碰磁盘——只有 `Reload()` 才碰。

## What Changed / 与 s02 的变化

```diff
- // s02：provider 由命令行 flag 选，在 main 里就地构造。
- provider := flag.String("provider", "anthropic", "anthropic|openai")
- var llm LLM
- switch *provider {
- case "anthropic": llm = NewAnthropicProvider(apiKey, model)
- case "openai":    llm = NewOpenAIProvider(apiKey, model)
- }

+ // s03：provider 由配置“数据”选，由工厂按角色构造。
+ handler, _ := NewConfigHandler("config.json")   // 缓存 + 重载
+ llm, model, err := handler.BuildLLM("chat")      // 角色 -> 模型 -> LLM
+ // 换个角色就是换个模型，调用方式不变：
+ embedModel, _, _ := handler.SelectModel("embed")
```

语义上的转变：s02 里是程序决定用哪个模型；s03 里是**配置**决定，程序只按角色去问。s02 那个 `LLM` 接口原封不动——这正是当初抽它出来的意义。新增的是它前面那一层：一个装满带角色标签模型的文件、一个解析器、一个工厂，以及一个让文件能在运行时变化的 `ConfigHandler`（`Reload()` 会拾取这次编辑并通知监听者），整个过程不必重启聊天循环。

## Try It / 动手试一试

```bash
cd agents/s03-config-system

# 加载示例配置；打印每个角色解析出的模型，再跑一次离线聊天
go run . -config testdata/config.json

# 请求一个自己没有条目的角色 —— 看它回退到 chat
go run . -config testdata/config.json -role rerank

# 测试（离线，无网络，无需 API key）
GOWORK=off go test -count=1 ./...
```

期望输出形态：

```
loaded testdata/config.json — 5 model(s), 1 reload(s)

resolved models by role:
  chat:         Claude Sonnet via anthropic/claude-sonnet-4
  edit:         Claude Haiku (fast edits) via anthropic/claude-haiku-4
  autocomplete: Codestral via openai/codestral-latest
  embed:        Text Embedding 3 via openai/text-embedding-3-small
  rerank:       Claude Sonnet via anthropic/claude-sonnet-4  [fallback -> chat]

demo StreamChat for role "chat":
  (using anthropic/claude-sonnet-4)
  Hello from anthropic/claude-sonnet-4 (offline stub).
```

回复是一段确定性的离线桩（无需 key）：这一章讲的是**选择**，所以 provider 被做成了假的。把 s02 里真正的 Anthropic/OpenAI provider 换进来，只是 `providerRegistry` 里改一行的事。

## Upstream Source Reading / 上游源码阅读

Continue 的 `ConfigHandler` 是每个特性都去问"我现在的配置是什么"的那个对象。我们关心的两半：它**缓存**当前配置（`loadConfig`，L607——热读取）并按需**重建**配置（`reloadConfig`，L506——自增计数、清理过期缓存、重载、通知监听者）。角色 → 模型 的两张表本身在隔壁文件 `core/config/load.ts` 里填充（`modelsByRole` L509，`selectedModelByRole` L519）。我们的 Go 保留了重载主干和角色解析的形状，丢掉了 org/profile/control-plane 那一整棵树。

```upstream:core/config/ConfigHandler.ts#L506-L543
// reloadConfig —— Continue 配置“级联”的最底层。
// 操作顺序就是要点：计数 -> 清理过期 -> 重载 -> 通知。
async reloadConfig(reason: string, injectErrors?: ConfigValidationError[]) {
  this.totalConfigReloads += 1;                 // 每次（重）载都计数
                                                //   （对应我们的 ConfigHandler.TotalConfigReloads）
  if (!this.currentProfile) {                   // 还没东西可载 ...
    const out = { config: undefined, errors: injectErrors, configLoadInterrupted: true };
    this.notifyConfigListeners(out);            // ... 仍然通知监听者
    return out;
  }

  // 把每个“其他”profile 缓存的配置清掉，只让当前这个是热的。
  // （我们的 mini 只有一份配置，所以这一段塌缩成“换指针”。）
  for (const org of this.organizations) {
    for (const profile of org.profiles) {
      if (profile.profileDescription.id !== this.currentProfile.profileDescription.id) {
        profile.clearConfig();
      }
    }
  }

  // 真正的 YAML/JSON 读取+解析发生在 profile loader 里面。
  const { config, errors = [], configLoadInterrupted } =
    await this.currentProfile.reloadConfig(this.additionalContextProviders);

  this.notifyConfigListeners({ config, errors, configLoadInterrupted }); // 扇出给 GUI/indexer/MCP
  this.initter.emit("init");                    // “配置就绪”信号
  return { config, errors: errors.length ? errors : undefined, configLoadInterrupted };
}
```

**对照阅读要点**：

- **清缓存 → 换指针**：上游清掉*其他* profile 的缓存，是因为配置可能来自很多 profile（本地文件 + hub assistant）。我们的模块只有一份配置，所以 `Reload()` 只是在锁里换掉 `h.config`——意图相同，记账少得多。
- **`notifyConfigListeners` → `OnConfigUpdate`**：上游把新配置扇出给 GUI、indexer 和 MCP 单例。我们保留了监听者切片，在重载**成功后**才触发（解析失败时**不**触发），于是一份半坏的配置永远到不了监听者手里。
- **`await isInitialized` → 同步构造**：上游的 `loadConfig` 要 block 在一个 init promise 上，因为首次加载是异步的（可能要打 hub）。我们的 `NewConfigHandler` 同步加载，所以当你拿到一个 handler 时缓存已经是热的，`Config()` 直接返回它。
- **角色表在隔壁**：在上游这个时点 `selectedModelByRole`（load.ts L519）其实**全是 null**——GUI 之后才挑默认值。我们的 `SelectModel` 更积极（角色第一个胜出），这样不用 GUI 这一章也能端到端跑起来。
- **我们刻意保留的"正确但更简单"**：上游会收集 `ConfigValidationError[]`，非致命错误时降级到默认值。我们直接返回错误，并**保留上一份好配置**（`TestReloadFailureKeepsPreviousConfig`）——同样是"坏编辑也别崩"的精神，只是少了那套错误分类。

**想读更多**：从 `core/config/ConfigHandler.ts` 的 `reloadConfig`（L506）入手，跟着 `notifyConfigListeners` 进 `onConfigUpdate`（L584），再跳到 `core/config/load.ts` 的 `selectedModelByRole`（L519）和模型解析循环（L308-351）——那里 `llmFromDescription` 按 provider 分发。这条线就是 s03 → s04 的真实代码地图（上下文 provider 也来自这同一个配置对象）。

---

**下一节预告**：s04 从这同一个配置对象里读 `contextProviders`，把每个 `@mention` 变成一个插件——还是这套注册表模式，只不过这次作用在上下文而非模型上。
