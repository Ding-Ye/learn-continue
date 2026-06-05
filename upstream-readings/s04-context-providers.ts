// Source: core/context/index.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/context/index.ts
// Also: core/context/providers/index.ts and core/context/providers/FileContextProvider.ts (same SHA).
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalinks for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// The @-mention plugin system has three moving parts, and all three are tiny:
//
//   1. BaseContextProvider  (context/index.ts)         — the CONTRACT.
//        Every @-source subclasses it and implements ONE method:
//        getContextItems(query, extras) -> ContextItem[].
//   2. Providers[]          (context/providers/index.ts) — the REGISTRY.
//        A plain array of provider classes; new sources are added here, never
//        by editing a switch. contextProviderClassFromName() finds one by
//        matching `cls.description.title === name`.
//   3. FileContextProvider  (providers/FileContextProvider.ts) — an EXAMPLE.
//        Treats the query as a filepath, reads it, returns one fenced
//        ContextItem. The whole provider is ~30 lines.
//
// Our Go s04 maps this onto: a ContextProvider interface (provider.go), a
// Registry = map[string]ContextProvider keyed by Name() (context.go), and a
// FileContextProvider that fences file contents (providers.go). We swap the
// linear array-scan for an O(1) map lookup and drop the `extras` DI bundle.

// =====================  core/context/index.ts  L10-L38  =====================
// THE CONTRACT. Note `static description` (title/displayTitle/type) is class
// metadata, and getContextItems is the only abstract method — that is the
// entire surface a new provider must implement.
export abstract class BaseContextProvider implements IContextProvider {
  options: { [key: string]: any };

  constructor(options: { [key: string]: any }) {
    this.options = options;
  }

  // Each provider sets this as a class-static: { title, displayTitle, type, ... }.
  // `title` is the @name the user types; the registry matches on it (below).
  static description: ContextProviderDescription;

  get description(): ContextProviderDescription {
    return (this.constructor as any).description;
  }

  // THE one method. `query` is the text after @name; `extras` is a DI bundle
  // (ide, llm, embeddings, reranker, fullIndex) handed in at call time so the
  // provider stays stateless. Our Go version drops `extras` — s04's providers
  // read the filesystem directly; s05 reintroduces the embeddings dependency.
  abstract getContextItems(
    query: string,
    extras: ContextProviderExtras,
  ): Promise<ContextItem[]>;

  // The picker UI (fuzzy-find list). Default empty; we omit this entirely in
  // s04 — it is about getContextItems, not the @-menu.
  async loadSubmenuItems(
    args: LoadSubmenuItemsArgs,
  ): Promise<ContextSubmenuItem[]> {
    return [];
  }

  get deprecationMessage(): string | null {
    return null;
  }
}

// =================  core/context/providers/index.ts  L43-L83  ================
// THE REGISTRY. Adding @web or @mcp means appending one class here — the
// dispatch path never changes (open/closed). Lookup is a linear .find() over
// the array, matching description.title; our Go Registry uses a map for O(1).
export const Providers: (typeof BaseContextProvider)[] = [
  FileContextProvider, // <- the example we port
  DiffContextProvider,
  FileTreeContextProvider,
  TerminalContextProvider,
  // … ~30 more: CodebaseContextProvider, DocsContextProvider, WebContext-
  //   Provider, MCPContextProvider, … each just another implementer.
];

export function contextProviderClassFromName(
  name: ContextProviderName,
): typeof BaseContextProvider | undefined {
  // Resolve @name -> provider class by matching its static title.
  //   ↑ This single line is exactly what Registry.Resolve(name) does in Go.
  const provider = Providers.find((cls) => cls.description.title === name);
  return provider;
}

// =============  core/context/providers/FileContextProvider.ts  L19-L51  ======
// THE EXAMPLE. The whole provider: declare a title ("file"), then read the
// query-as-path and return ONE fenced ContextItem. We copy the ``` fencing
// verbatim so the model sees a source-attributed block.
class FileContextProvider extends BaseContextProvider {
  static description: ContextProviderDescription = {
    title: "file", // <- the @name
    displayTitle: "Files",
    description: "Type to search",
    type: "submenu",
  };

  async getContextItems(
    query: string,
    extras: ContextProviderExtras,
  ): Promise<ContextItem[]> {
    const fileUri = query.trim(); // the query IS the filepath
    const content = await extras.ide.readFile(fileUri); // DI: ide reads it
    const { relativePathOrBasename, last2Parts, baseName } = getUriDescription(
      fileUri,
      await extras.ide.getWorkspaceDirs(),
    );
    return [
      {
        name: baseName, // basename     → our ContextItem.Name
        description: last2Parts, // short path   → our .Description
        content: `\`\`\`${relativePathOrBasename}\n${content}\n\`\`\``, // fenced → .Content
        uri: { type: "file", value: fileUri }, // provenance → our .URI
      },
    ];
  }
}
// =====================  end excerpt  =====================

// ---------------------------------------------------------------------------
// READING MAP  (follow the real source in this order)
// ---------------------------------------------------------------------------
// 1. core/context/index.ts → BaseContextProvider (L10)   — the one-method
//      contract. Note `extras: ContextProviderExtras` — the DI bundle.
// 2. core/context/providers/index.ts → Providers[] (L43) and
//      contextProviderClassFromName (L77) — registration + @name → class.
// 3. core/context/providers/FileContextProvider.ts → getContextItems (L27)
//      — the simplest real provider; reads a file, fences it. (We port this.)
// 4. core/context/providers/FolderContextProvider.ts → getContextItems
//      — one line: `return retrieveContextItemsFromEmbeddings(extras, …)`.
//      That call is the doorway to s05 (codebase indexing & retrieval).
// 5. core/context/providers/MCPContextProvider.ts — how an external protocol
//      becomes just another provider. That is the doorway to s10.
//
// That trace is the real-source map for s04 → s05 (retrieval) → s10 (MCP).
