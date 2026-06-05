---
title: "s03 · Config system & models-by-role"
chapter: 3
slug: s03-config-system
est_read_min: 11
---

# s03 · Config system & models-by-role

> What this teaches: the config layer that turns "which model?" into data. We
> parse a config file, group its models by **role** (chat / edit / autocomplete /
> embed / rerank), resolve one model per role, and wrap it in a `ConfigHandler`
> that caches and reloads. It earns its own chapter because every later feature
> reads its model from this one object.

---

## Problem

s02 made the provider pluggable: an `LLM` interface with Anthropic and OpenAI
behind it, picked by a CLI flag. That is fine for a demo with one model. But a
real assistant uses *several* models at once — a strong chat model, a cheap fast
model for inline edits, a code model for autocomplete, an embedding model for
retrieval. A flag can name one provider; it can't express "use Sonnet for chat
but Codestral for autocomplete".

So the question this chapter answers is: **where does the role → model mapping
live, and who resolves it?** Upstream's answer is a config file (`config.yaml`)
parsed into two parallel maps — `modelsByRole` (every model eligible for a role)
and `selectedModelByRole` (the one chosen) — all managed by a 660-line
`ConfigHandler` that also watches the file and reloads on change. That is a lot
of surface for one idea. This chapter isolates the idea: a list of role-tagged
models in, the right model per role out, reloadable without a restart.

## Solution

Make selection data-driven. The config is a flat `models:` list where each entry
carries a `role`. On load we *index* that list into a `role → []ConfigModel`
map; resolving a role is then "take the first model for it". A
`providerName → constructor` factory turns the chosen entry into a live `LLM`, so
nobody constructs a provider by hand anymore — the config does.

Three decisions carry the chapter:

1. **One flat list, two derived views.** The file stores models flat; we compute
   `modelsByRole` (all eligible) and resolve `selectedModelByRole` (first wins,
   file order). This is exactly upstream's split — the file is the source of
   truth, the maps are conveniences.
2. **Graceful resolution, never a panic.** `SelectModel(role)` tries the exact
   role, then falls back to the `chat` default, then returns an *error*. An
   unknown provider name is likewise an error, not a crash — the safety
   discipline a config layer must have because the input is user-edited.
3. **A `ConfigHandler` owns the cache and the reload.** Features call the handler,
   not `LoadConfig`, so they share one parsed config; `Reload()` re-reads the
   file, swaps the cache atomically, bumps a counter, and notifies listeners —
   the load-bearing slice of upstream's `reloadConfig`.

## How It Works

```ascii-anim frames=2
┌────────────────────────────────────────────────────────────────┐
│  config.json (flat models[], each tagged role)                 │
│        │  LoadConfig + index()                                  │
│        ▼                                                        │
│  Config.byRole :  chat → [Sonnet, GPT-4o]                      │
│                   edit → [Haiku]                               │
│                   embed→ [Embed-3]                             │
│        │  SelectModel("autocomplete")                          │
│        ▼                                                        │
│  first of role  →  else chat fallback  →  else error          │
│        │  BuildLLM  (providerName → constructor factory)       │
│        ▼                                                        │
│  LLM.StreamChat(...)        ConfigHandler caches all of this   │
│                             Reload() re-reads & notifies       │
└────────────────────────────────────────────────────────────────┘
```

The core resolution logic (excerpt from
[`agents/s03-config-system/config.go`](https://github.com/Ding-Ye/learn-continue/blob/main/agents/s03-config-system/config.go)):

```go
// SelectModel resolves the single model for a role — upstream's
// selectedModelByRole[role]. Resolution order:
//   1. the first model declared for that exact role (file order wins);
//   2. if none, fall back to the first DefaultRole ("chat") model;
//   3. if even that is empty, return an error (no zero-value deref).
func (c *Config) SelectModel(role string) (ConfigModel, bool, error) {
	if c.byRole == nil {
		c.index()
	}
	if models := c.byRole[role]; len(models) > 0 {
		return models[0], true, nil
	}
	if role != DefaultRole {
		if models := c.byRole[DefaultRole]; len(models) > 0 {
			return models[0], false, nil // fallback (exact == false)
		}
	}
	return ConfigModel{}, false, fmt.Errorf(
		"no model configured for role %q (and no %q fallback)", role, DefaultRole)
}

// BuildLLM resolves the role, then constructs its provider via the factory.
// An unknown provider name is a clean error — never a panic.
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

**Four non-obvious points**:

1. **The `bool` return is the fallback signal.** `SelectModel` returns `(model,
   exact, err)`. `exact == false` means "this came from the chat fallback, not
   the role you asked for" — the demo prints `[fallback -> chat]` on exactly
   those. It lets a caller distinguish "configured" from "borrowed" without a
   second lookup.
2. **An empty `role` defaults to `chat`.** `index()` buckets a model with no role
   into `DefaultRole`, mirroring upstream's "default to chat role if not
   specified" (`load.ts` L342-347). So a minimal config that just lists one model
   still answers `SelectModel("chat")`.
3. **The factory is a `map`, not a `switch`.** Adding a provider means adding one
   registry entry; no caller changes. This is the open/closed payoff of choosing
   the provider from config data instead of a flag — and the same registry shape
   s04 uses for context providers.
4. **Resolution is lazy and cached together.** `index()` runs once (guarded by
   `byRole == nil`); `SelectModel` re-checks but never rebuilds. The
   `ConfigHandler` then caches the whole `*Config`, so a hot `SelectModel` call
   never touches disk — only `Reload()` does.

## What Changed (vs. s02)

```diff
- // s02: provider chosen by a CLI flag, constructed inline in main.
- provider := flag.String("provider", "anthropic", "anthropic|openai")
- var llm LLM
- switch *provider {
- case "anthropic": llm = NewAnthropicProvider(apiKey, model)
- case "openai":    llm = NewOpenAIProvider(apiKey, model)
- }

+ // s03: provider chosen by config DATA, constructed by a factory, per role.
+ handler, _ := NewConfigHandler("config.json")   // cache + reload
+ llm, model, err := handler.BuildLLM("chat")      // role -> model -> LLM
+ // different role, different model, same call:
+ embedModel, _, _ := handler.SelectModel("embed")
```

The semantic shift: in s02 the program decided which model to use; in s03 the
*config* decides, and the program just asks by role. The `LLM` interface from s02
is untouched — that's the point of having had it. What's new is the layer in
front: a file of role-tagged models, a resolver, a factory, and a `ConfigHandler`
that lets the file change at runtime (`Reload()` picks up the edit and notifies
listeners) without restarting the chat loop.

## Try It

```bash
cd agents/s03-config-system

# load the sample config; print each role's resolved model, then one offline chat
go run . -config testdata/config.json

# ask for a role with no entry of its own — watch it fall back to chat
go run . -config testdata/config.json -role rerank

# tests (offline, no network, no API key)
GOWORK=off go test -count=1 ./...
```

Expected output shape:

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

The reply is a deterministic offline stub (no key needed): this chapter is about
*selection*, so the provider is faked. Swapping in s02's real Anthropic/OpenAI
providers is a one-line change in `providerRegistry`.

## Upstream Source Reading

Continue's `ConfigHandler` is the object every feature asks "what's my config
right now?". The two halves we care about: it **caches** the active config
(`loadConfig`, L607 — the hot read) and **rebuilds** it on demand
(`reloadConfig`, L506 — bump counter, clear stale caches, reload, notify
listeners). The role → model maps themselves are filled in the sibling file
`core/config/load.ts` (`modelsByRole` L509, `selectedModelByRole` L519). Our Go
keeps the reload spine and the role-resolution shape, and drops the org/profile
/control-plane tree.

```upstream:core/config/ConfigHandler.ts#L506-L543
// reloadConfig — the bottom of Continue's config "cascade".
// Order of operations is the lesson: count -> clear stale -> reload -> notify.
async reloadConfig(reason: string, injectErrors?: ConfigValidationError[]) {
  this.totalConfigReloads += 1;                 // every (re)load is counted
                                                //   (our ConfigHandler.TotalConfigReloads)
  if (!this.currentProfile) {                   // nothing to load yet ...
    const out = { config: undefined, errors: injectErrors, configLoadInterrupted: true };
    this.notifyConfigListeners(out);            // ... still tell listeners
    return out;
  }

  // Evict every OTHER profile's cached config so only the active one is hot.
  // (Our mini holds a single config, so this collapses to "swap the pointer".)
  for (const org of this.organizations) {
    for (const profile of org.profiles) {
      if (profile.profileDescription.id !== this.currentProfile.profileDescription.id) {
        profile.clearConfig();
      }
    }
  }

  // The real YAML/JSON read+parse happens inside the profile loader.
  const { config, errors = [], configLoadInterrupted } =
    await this.currentProfile.reloadConfig(this.additionalContextProviders);

  this.notifyConfigListeners({ config, errors, configLoadInterrupted }); // fan out to GUI/indexer/MCP
  this.initter.emit("init");                    // "config is ready" signal
  return { config, errors: errors.length ? errors : undefined, configLoadInterrupted };
}
```

**Reading notes**:

- **Cache eviction → pointer swap**: upstream clears *other* profiles' caches
  because config can come from many profiles (local files + hub assistants). Our
  module has exactly one config, so `Reload()` just swaps `h.config` under a
  mutex — same intent, far less bookkeeping.
- **`notifyConfigListeners` → `OnConfigUpdate`**: upstream fans the new config out
  to the GUI, indexer, and MCP singleton. We keep the listener slice and fire it
  after a successful reload (and *not* on a failed parse), so a half-broken config
  never reaches a listener.
- **`await isInitialized` → synchronous constructor**: upstream's `loadConfig`
  blocks on an init promise because the first load is async (it may hit the hub).
  Our `NewConfigHandler` loads synchronously, so by the time you hold a handler
  the cache is warm and `Config()` just returns it.
- **Role maps live next door**: `selectedModelByRole` (load.ts L519) is *all
  nulls* at this point in upstream — the GUI later picks defaults. Our
  `SelectModel` is more eager (first-of-role wins) so the chapter is runnable
  end to end without a GUI.
- **Failure handling we kept "correct but simpler"**: upstream collects
  `ConfigValidationError[]` and degrades to defaults on non-fatal errors. We
  return the error and *keep the last good config* (`TestReloadFailureKeepsPreviousConfig`)
  — the same "never crash on a bad edit" spirit, minus the error taxonomy.

**Read further**: start at `core/config/ConfigHandler.ts` → `reloadConfig`
(L506), follow `notifyConfigListeners` into `onConfigUpdate` (L584), then jump to
`core/config/load.ts` → `selectedModelByRole` (L519) and the model-parsing loop
(L308-351) where `llmFromDescription` switches on provider. That trace is the
real-source map for s03 → s04 (context providers come from this same config).

---

**Next**: s04 reads `contextProviders` from this very config object and turns
each `@mention` into a plugin — the registry pattern, applied to context instead
of models.
