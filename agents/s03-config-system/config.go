package main

// config.go — the config system: parse a config file, group models by role,
// resolve one model per role, and build the matching LLM via a factory.
//
// Upstream (core/config/load.ts) parses YAML *or* JSON into a ContinueConfig,
// then fills two parallel maps: `modelsByRole` (every model eligible for a role)
// and `selectedModelByRole` (the one chosen). We re-implement that shape in Go.
//
// We deserialize JSON (encoding/json, stdlib) to keep the module dependency-free.
// The real config.yaml is YAML; the wire *shape* (a `models:` list of entries
// with a role) is identical, so everything we teach transfers directly. See the
// doc's "Upstream Source Reading" for the YAML-vs-JSON note.

import (
	"encoding/json"
	"fmt"
	"os"
)

// DefaultRole is the role we fall back to when a requested role has no models of
// its own. Upstream defaults unspecified models to the "chat" role
// (applyRequestOptionsToModels(..., ["chat", ...]) in load.ts L342-347), so chat
// is the natural catch-all.
const DefaultRole = "chat"

// Config is the parsed configuration file. It mirrors the load-bearing slice of
// upstream's ContinueConfig: a flat list of models plus a couple of settings.
//
// The other fields (ContextProviders, SystemMessage) are carried so the shape is
// recognizable, but role selection only touches Models.
type Config struct {
	Models           []ConfigModel `json:"models"`
	ContextProviders []string      `json:"contextProviders,omitempty"`
	SystemMessage    string        `json:"systemMessage,omitempty"`

	// byRole is the derived index: role -> models eligible for that role, in the
	// order they appeared in the file. It is the Go analogue of upstream's
	// `modelsByRole`. Built once by index(), unexported so callers go through
	// ModelsForRole / SelectModel.
	byRole map[string][]ConfigModel
}

// LoadConfig reads and parses a JSON config file from path, then indexes its
// models by role. A missing file or malformed JSON is returned as an error
// (never a panic) — the chapter's "unknown provider returns an error not a
// panic" discipline starts right here at the file boundary.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		// Wrap so callers (and tests) get a clear, path-bearing message.
		return nil, fmt.Errorf("load config %q: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}

	cfg.index()
	return &cfg, nil
}

// index (re)builds the role -> models map from the flat Models slice. A model
// with an empty Role defaults to DefaultRole, matching upstream's "default to
// chat role if not specified" behavior.
func (c *Config) index() {
	c.byRole = make(map[string][]ConfigModel)
	for _, m := range c.Models {
		role := m.Role
		if role == "" {
			role = DefaultRole
		}
		c.byRole[role] = append(c.byRole[role], m)
	}
}

// ModelsForRole returns every model registered for role, in file order. This is
// the direct read of `modelsByRole[role]`.
func (c *Config) ModelsForRole(role string) []ConfigModel {
	if c.byRole == nil {
		c.index()
	}
	return c.byRole[role]
}

// SelectModel resolves the single model for a role — upstream's
// `selectedModelByRole[role]`. Resolution order:
//
//  1. the first model declared for that exact role (file order wins, like
//     upstream taking the head of the list);
//  2. if the role has none, fall back to the first DefaultRole ("chat") model;
//  3. if even that is empty, return an error so callers fail loudly instead of
//     dereferencing a zero-value model.
//
// The bool reports whether the result came from the requested role (true) or the
// default fallback (false) — handy for the demo and for the fallback test.
func (c *Config) SelectModel(role string) (ConfigModel, bool, error) {
	if c.byRole == nil {
		c.index()
	}

	if models := c.byRole[role]; len(models) > 0 {
		return models[0], true, nil
	}

	// Fallback: try the default role, but only if it isn't the role we just
	// missed (avoids reporting a "fallback" that is really the same lookup).
	if role != DefaultRole {
		if models := c.byRole[DefaultRole]; len(models) > 0 {
			return models[0], false, nil
		}
	}

	return ConfigModel{}, false, fmt.Errorf("no model configured for role %q (and no %q fallback)", role, DefaultRole)
}

// ---------------------------------------------------------------------------
// The provider factory: providerName -> constructor.
//
// Upstream's llmFromDescription switches on description.provider to pick a
// concrete BaseLLM subclass. We do the same with a small registry map. New
// providers join by adding a key — no caller changes, the open/closed payoff of
// driving construction from config data instead of a CLI flag.
// ---------------------------------------------------------------------------

// providerFactory builds an LLM from a resolved ConfigModel. Returning an error
// (not panicking) is the whole point of decision #3 above.
type providerFactory func(m ConfigModel) (LLM, error)

// providerRegistry maps a config `provider` string to its constructor. In a full
// build these would be the real Anthropic/OpenAI providers from s02; here every
// known provider yields the offline FakeProvider so the chapter stays runnable
// without network or API keys. The lookup logic is what matters.
var providerRegistry = map[string]providerFactory{
	"anthropic": func(m ConfigModel) (LLM, error) {
		return &FakeProvider{ProviderName: m.Provider, ModelID: m.Model, Reply: fakeReplyFor(m)}, nil
	},
	"openai": func(m ConfigModel) (LLM, error) {
		return &FakeProvider{ProviderName: m.Provider, ModelID: m.Model, Reply: fakeReplyFor(m)}, nil
	},
	"fake": func(m ConfigModel) (LLM, error) {
		return &FakeProvider{ProviderName: m.Provider, ModelID: m.Model, Reply: fakeReplyFor(m)}, nil
	},
}

// fakeReplyFor makes the offline reply self-describing so the demo output shows
// which model answered.
func fakeReplyFor(m ConfigModel) string {
	return fmt.Sprintf("Hello from %s/%s (offline stub).", m.Provider, m.Model)
}

// BuildLLM resolves the model for role and constructs its provider via the
// factory. An unknown provider name is a clean error — never a panic — which is
// the safety property the chapter advertises.
func (c *Config) BuildLLM(role string) (LLM, ConfigModel, error) {
	model, _, err := c.SelectModel(role)
	if err != nil {
		return nil, ConfigModel{}, err
	}

	factory, ok := providerRegistry[model.Provider]
	if !ok {
		return nil, model, fmt.Errorf("unknown provider %q for model %q (role %q)", model.Provider, model.Title, role)
	}

	llm, err := factory(model)
	if err != nil {
		return nil, model, fmt.Errorf("build provider %q: %w", model.Provider, err)
	}
	return llm, model, nil
}
