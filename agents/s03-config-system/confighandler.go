package main

// confighandler.go — a tiny ConfigHandler: cache the loaded config, expose role
// resolution through it, and reload from disk on demand.
//
// Upstream's ConfigHandler (core/config/ConfigHandler.ts L42) is a ~660-line
// orchestrator: orgs, profiles, control-plane auth, cascade abort, telemetry. We
// keep the *teachable spine* and drop the rest:
//
//   - it holds the current config so callers don't re-read the file every time
//     (loadConfig, L607: "await isInitialized; return cached profile config");
//   - reloadConfig (L506) re-reads, swaps the cache, bumps a reload counter, and
//     notifies listeners. We mirror exactly that: Reload -> swap -> count ->
//     notify.
//
// The point of the chapter: a model is now chosen from config *data*, and the
// handler lets that data change at runtime without restarting the loop.

import (
	"context"
	"sync"
)

// ConfigUpdateListener is called after every successful (re)load with the fresh
// config. Upstream's onConfigUpdate registers the same kind of callback so the
// GUI/indexer/MCP can react to config changes.
type ConfigUpdateListener func(*Config)

// ConfigHandler caches a parsed Config and reloads it on request. It is safe for
// concurrent use: the cached pointer is guarded by a mutex.
type ConfigHandler struct {
	path string

	mu      sync.RWMutex
	config  *Config
	loadErr error

	// TotalConfigReloads counts (re)loads, mirroring upstream's
	// totalConfigReloads counter. A fresh NewConfigHandler counts as load #1.
	TotalConfigReloads int

	listeners []ConfigUpdateListener
}

// NewConfigHandler builds a handler bound to a config path and performs the
// initial load. The constructor returning (handler, error) is our stand-in for
// upstream's async `isInitialized` promise: by the time you hold a non-error
// handler, the first config is in cache and ready to query.
func NewConfigHandler(path string) (*ConfigHandler, error) {
	h := &ConfigHandler{path: path}
	if err := h.Reload(); err != nil {
		return nil, err
	}
	return h, nil
}

// Reload re-reads the config file, swaps the cache, bumps the reload counter, and
// notifies listeners — the load-bearing slice of upstream's reloadConfig. Calling
// it after the file changes on disk is how the handler "picks up a change" with
// no restart.
//
// On a read/parse error the previous good config is *kept* (upstream likewise
// falls back to defaults rather than crashing); the error is returned and cached
// for LoadErr(), but listeners are not fired with a half-broken config.
func (h *ConfigHandler) Reload() error {
	cfg, err := LoadConfig(h.path)

	h.mu.Lock()
	h.TotalConfigReloads++
	h.loadErr = err
	if err == nil {
		h.config = cfg
	}
	current := h.config
	listeners := append([]ConfigUpdateListener(nil), h.listeners...)
	h.mu.Unlock()

	if err != nil {
		return err
	}
	// Notify outside the lock so a listener can't deadlock the handler.
	for _, fn := range listeners {
		fn(current)
	}
	return nil
}

// Config returns the currently cached config without touching disk — the cheap,
// hot path equivalent of upstream's loadConfig() returning the already-loaded
// profile config.
func (h *ConfigHandler) Config() *Config {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.config
}

// LoadErr reports the error from the most recent Reload (nil if it succeeded).
func (h *ConfigHandler) LoadErr() error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.loadErr
}

// OnConfigUpdate registers a listener fired after each successful Reload.
func (h *ConfigHandler) OnConfigUpdate(fn ConfigUpdateListener) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listeners = append(h.listeners, fn)
}

// SelectModel resolves the active model for role against the cached config —
// the handler's front door to selectedModelByRole.
func (h *ConfigHandler) SelectModel(role string) (ConfigModel, bool, error) {
	return h.Config().SelectModel(role)
}

// BuildLLM resolves and constructs the provider for role against the cached
// config. This is the one call the chat loop from s01/s02 would make instead of
// reading a CLI flag.
func (h *ConfigHandler) BuildLLM(role string) (LLM, ConfigModel, error) {
	return h.Config().BuildLLM(role)
}

// StreamChatForRole is a convenience that resolves the role's provider and starts
// a stream — proof the config path reaches a live LLM.StreamChat call.
func (h *ConfigHandler) StreamChatForRole(ctx context.Context, role string, messages []Message) (<-chan StreamChunk, ConfigModel, error) {
	llm, model, err := h.BuildLLM(role)
	if err != nil {
		return nil, model, err
	}
	ch, err := llm.StreamChat(ctx, messages, nil)
	return ch, model, err
}
