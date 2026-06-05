// Source: core/config/ConfigHandler.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/config/ConfigHandler.ts
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalink for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// ConfigHandler is the single object the rest of Continue asks "what's my config
// right now?". It (a) caches the active config so every feature doesn't re-read
// disk, and (b) can REBUILD that cache on demand (reloadConfig) and tell anyone
// who cares (notifyConfigListeners). Our Go confighandler.go keeps exactly this
// spine — cache + Reload + listeners + a totalConfigReloads counter — and drops
// the orgs / profiles / control-plane / telemetry machinery around it.
//
// (The role-selection half — modelsByRole / selectedModelByRole — lives in the
//  sibling file core/config/load.ts L509-528; our config.go SelectModel mirrors
//  that. This excerpt focuses on the handler's cache + reload responsibility.)

// =====================  core/config/ConfigHandler.ts  L42-L50  =====================
// The class fields that matter for us: a place to hold "current" state and a
// reload counter. We keep `config` + `TotalConfigReloads`; upstream keeps a whole
// profile/org tree because config can come from local files OR the Continue hub.
export class ConfigHandler {
  controlPlaneClient: ControlPlaneClient;
  private organizations: OrgWithProfiles[] = [];
  currentProfile: ProfileLifecycleManager | null; // <- holds the cached config
  currentOrg: OrgWithProfiles | null;
  totalConfigReloads: number = 0; // <- we copy this exact counter

  // =====================  core/config/ConfigHandler.ts  L506-L543  =====================
  // The bottom of the "cascade": actually (re)build the config. Note the order —
  //   bump counter -> clear stale caches -> reload -> notify listeners -> init.
  // Our Go Reload() does the same four beats (count, swap cache, notify, ready).
  async reloadConfig(reason: string, injectErrors?: ConfigValidationError[]) {
    this.totalConfigReloads += 1; // every (re)load is counted

    if (!this.currentProfile) {
      // No profile -> nothing to load. Still notify, so listeners see the state.
      const out = { config: undefined, errors: injectErrors, configLoadInterrupted: true };
      this.notifyConfigListeners(out);
      return out;
    }

    // Drop the cached config of every *other* profile so only the active one is
    // hot. (Our mini has a single config, so this loop collapses to "swap it".)
    for (const org of this.organizations) {
      for (const profile of org.profiles) {
        if (profile.profileDescription.id !== this.currentProfile.profileDescription.id) {
          profile.clearConfig();
        }
      }
    }

    // The real read+parse happens inside the profile loader (YAML/JSON -> config).
    const { config, errors = [], configLoadInterrupted } =
      await this.currentProfile.reloadConfig(this.additionalContextProviders);

    this.notifyConfigListeners({ config, errors, configLoadInterrupted }); // fan out
    this.initter.emit("init"); // "config is ready" — our NewConfigHandler return
    return { config, errors: errors.length ? errors : undefined, configLoadInterrupted };
  }

  // =====================  core/config/ConfigHandler.ts  L607-L620  =====================
  // The cheap HOT PATH: hand back the already-loaded config. `await isInitialized`
  // is the async "wait until the first load finished" — our Go constructor does
  // that load synchronously, so Config() can just return the cached pointer.
  async loadConfig(): Promise<ConfigResult<ContinueConfig>> {
    await this.isInitialized; // block until first cascadeInit completed
    if (!this.currentProfile) {
      return { config: undefined, errors: undefined, configLoadInterrupted: true };
    }
    return await this.currentProfile.loadConfig(this.additionalContextProviders);
  }
}
// =====================  end excerpt  =====================

// ---------------------------------------------------------------------------
// READING MAP  (follow the real source in this order)
// ---------------------------------------------------------------------------
// 1. core/config/ConfigHandler.ts → reloadConfig (L506) — the reload spine we copy.
//      • notifyConfigListeners (L576) / onConfigUpdate (L584) — the listener fan-out.
//      • loadConfig (L607) — the cached read every feature actually calls.
// 2. core/config/load.ts → the model role maps (L509-528):
//      • modelsByRole   (L509)  — every model eligible per role   (our Config.byRole)
//      • selectedModelByRole (L519) — the one chosen per role     (our SelectModel)
//      • "default to chat role if not specified" (L342-347)       (our DefaultRole)
// 3. core/config/load.ts → where the models[] list is parsed into BaseLLM instances
//      (L308-351) and llmFromDescription switches on provider — our providerRegistry.
//
// That trace is the real-source map for s03 → s04 (context providers also come
// from this same config object).
