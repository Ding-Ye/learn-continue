# s03 · Config system & models-by-role

> Self-contained Go module `learn-continue/s03`. Go 1.23, standard library only.
> Part of the [learn-continue](../../README.md) companion to
> [continuedev/continue](https://github.com/continuedev/continue) @ `cb27309`.

A real assistant uses a *different* model for chat than for autocomplete or
embeddings. This chapter builds the layer that makes that mapping data, not code:
a config file lists models tagged by **role**, and a `ConfigHandler` resolves the
active model per role — and reloads when the file changes.

| Mechanism | Upstream | This chapter |
| --- | --- | --- |
| Parse config (YAML/JSON) | `core/config/load.ts` | `LoadConfig` (JSON via stdlib) |
| Group models by role | `modelsByRole` (load.ts L509) | `Config.byRole` index |
| Resolve one model per role | `selectedModelByRole` (L519) | `Config.SelectModel` |
| provider → constructor | `llmFromDescription` | `providerRegistry` factory |
| Cache + reload + notify | `ConfigHandler` (ConfigHandler.ts L42, L506) | `ConfigHandler.Reload` |

## Files

- `provider.go` — canonical shared types (`ConfigModel`, `LLM`, `Message`, …) plus an offline `FakeProvider`.
- `config.go` — `Config`, `LoadConfig(path)`, `SelectModel(role)`, and the `providerName → constructor` factory.
- `confighandler.go` — `ConfigHandler` that caches the config and reloads on demand.
- `main.go` — the `-config` demo: load → print resolved models by role → run one offline `StreamChat`.
- `config_test.go` — 12 tests (load, select, fallback, missing file, reload, factory, …).
- `testdata/config.json` — a sample five-model config. `testdata/expected.txt` — the demo's output shape.

## Run it

```bash
cd agents/s03-config-system

# load the sample config and see each role's resolved model
go run . -config testdata/config.json

# run the offline chat demo for a different role (falls back to chat)
go run . -config testdata/config.json -role rerank

# tests (offline, no network)
GOWORK=off go test -count=1 ./...
```

Expected output shape: see [`testdata/expected.txt`](testdata/expected.txt).

## The one idea

In s01/s02 you picked a provider with a CLI flag. Here you don't: the config
names the provider per role, and a factory builds it. Selection logic — *first
model for the role, else the chat fallback, else a clean error* — lives in
`SelectModel`, mirroring upstream's `selectedModelByRole`.

Full walkthrough: [`docs/en/s03-config-system.md`](../../docs/en/s03-config-system.md)
· 中文：[`docs/zh/s03-config-system.md`](../../docs/zh/s03-config-system.md).

---

# s03 · 配置系统与按角色选模型

> 独立 Go 模块 `learn-continue/s03`，Go 1.23，仅用标准库。

真实的助手聊天用一个模型、自动补全和向量化用另一个模型。这一章构建的，就是让"角色→模型"成为**数据**而非代码的那一层：配置文件按 **role**（角色）列出模型，`ConfigHandler` 按角色解析出当前模型，并在文件变化时重新加载。

## 文件

- `provider.go` —— 共享类型目录的子集（`ConfigModel`、`LLM`、`Message` 等）+ 离线 `FakeProvider`。
- `config.go` —— `Config`、`LoadConfig(path)`、`SelectModel(role)`，以及 `providerName → 构造器` 工厂。
- `confighandler.go` —— 缓存配置并按需重载的 `ConfigHandler`。
- `main.go` —— `-config` 演示：加载 → 打印按角色解析出的模型 → 跑一次离线 `StreamChat`。
- `config_test.go` —— 12 个测试。`testdata/` —— 示例配置与期望输出。

## 运行

```bash
cd agents/s03-config-system
go run . -config testdata/config.json
GOWORK=off go test -count=1 ./...
```

完整讲解见 [`docs/zh/s03-config-system.md`](../../docs/zh/s03-config-system.md)。
