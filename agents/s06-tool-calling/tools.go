package main

// tools.go — the Tool registry and the built-in tools. This is the Go mirror of
// two upstream pieces working together: the dispatch table in
// core/tools/callTool.ts callBuiltInTool (L187-230), and the per-tool definitions
// + implementations under core/tools/definitions/ and core/tools/implementations/.
//
// Upstream splits a tool across two files: a *definition* (the schema the model
// sees — definitions/readFile.ts) and an *implementation* (the code that runs —
// implementations/readFile.ts). We fuse both halves into one Go type per tool:
// Schema() is the definition, Call() is the implementation. The registry replaces
// upstream's hand-written `switch (functionName)` with a map, so adding a tool is
// "register one value", not "edit the dispatcher" (open/closed).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Registry — a name → Tool lookup. callTool resolves a ToolCall.Name through Get;
// Schemas() collects every tool's definition (what a real chat loop would pass to
// the model). A map (not a switch) is the point: tools register themselves, the
// dispatcher never changes. Mirrors the role of callBuiltInTool's switch, but as
// data instead of code.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry builds an empty registry. Register adds tools; chaining is fine.
func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

// Register adds a tool under its schema name. A later registration with the same
// name overwrites — that is how a user tool could shadow a built-in, matching
// upstream's "user/MCP tools can override built-ins" behavior (applyToolOverrides).
func (r *Registry) Register(t Tool) *Registry {
	r.tools[t.Schema().Name] = t
	return r
}

// Get looks up a tool by name. The bool is the "unknown tool" signal callTool
// turns into an error — the model can hallucinate a tool name, so this lookup is
// a real failure mode, not a should-never-happen.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Schemas returns every registered tool's schema, sorted by name for a stable
// order (so a demo / test output is deterministic). This is the list a chat loop
// hands to StreamChat as the `tools` argument.
func (r *Registry) Schemas() []ToolSchema {
	out := make([]ToolSchema, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t.Schema())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// DefaultRegistry returns a registry pre-loaded with the three built-ins, all
// rooted at `root` (so file/dir tools resolve relative paths from one place and a
// test can point them at t.TempDir()). These three — read a file, list a
// directory, run a command — are the minimum agentic toolkit: observe a file,
// observe a directory, take an action.
func DefaultRegistry(root string) *Registry {
	return NewRegistry().
		Register(&ReadFileTool{Root: root}).
		Register(&LSTool{Root: root}).
		Register(&RunTerminalCommandTool{Root: root})
}

// ---------------------------------------------------------------------------
// read_file — core/tools/{definitions,implementations}/readFile.ts
// ---------------------------------------------------------------------------

// ReadFileTool returns the contents of one file. Root anchors relative paths.
type ReadFileTool struct{ Root string }

func (t *ReadFileTool) Schema() ToolSchema {
	return ToolSchema{
		Name:        "read_file",
		Description: "Read the full contents of an existing file.",
		InputSchema: map[string]interface{}{
			"type":     "object",
			"required": []interface{}{"filepath"},
			"properties": map[string]interface{}{
				"filepath": map[string]interface{}{
					"type":        "string",
					"description": "Path of the file to read, relative to the workspace root.",
				},
			},
		},
	}
}

func (t *ReadFileTool) Call(_ context.Context, input map[string]interface{}) ([]ContextItem, error) {
	// getStringArg's job (parseArgs.ts L65): pull a required string or error.
	filepath, err := stringArg(input, "filepath")
	if err != nil {
		return nil, err
	}
	full := t.resolve(filepath)
	data, err := os.ReadFile(full)
	if err != nil {
		// Upstream throws ContinueError(FileNotFound); we surface the os error,
		// which callTool will package into ToolResult.ErrorMessage.
		return nil, fmt.Errorf("read_file: %q: %w", filepath, err)
	}
	return []ContextItem{{
		Name:        baseName(filepath),
		Description: filepath,
		Content:     string(data),
		URI:         full,
	}}, nil
}

func (t *ReadFileTool) resolve(p string) string { return resolveUnder(t.Root, p) }

// ---------------------------------------------------------------------------
// ls — core/tools/{definitions,implementations}/ls.ts / lsTool.ts
// ---------------------------------------------------------------------------

// maxLSLines caps the listing the way upstream's MAX_LS_TOOL_LINES (=200) does,
// so a huge directory cannot blow up the context window.
const maxLSLines = 200

// LSTool lists the entries of one directory, optionally recursively.
type LSTool struct{ Root string }

func (t *LSTool) Schema() ToolSchema {
	return ToolSchema{
		Name:        "ls",
		Description: "List files and folders in a given directory.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"dirPath": map[string]interface{}{
					"type":        "string",
					"description": "Directory to list, relative to the workspace root. Defaults to root.",
				},
				"recursive": map[string]interface{}{
					"type":        "boolean",
					"description": "If true, walk subdirectories too. Use sparingly.",
				},
			},
		},
	}
}

func (t *LSTool) Call(_ context.Context, input map[string]interface{}) ([]ContextItem, error) {
	// dirPath is optional (no "required" in the schema), so use optionalStringArg
	// and default to "." — mirrors lsTool.ts resolveLsToolDirPath.
	dirPath := optionalStringArg(input, "dirPath", ".")
	recursive := boolArg(input, "recursive", false)
	base := t.resolve(dirPath)

	var entries []string
	if recursive {
		err := filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == base {
				return nil
			}
			rel, _ := filepath.Rel(base, p)
			if d.IsDir() {
				rel += "/"
			}
			entries = append(entries, rel)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("ls: %q: %w", dirPath, err)
		}
	} else {
		des, err := os.ReadDir(base)
		if err != nil {
			return nil, fmt.Errorf("ls: %q: %w", dirPath, err)
		}
		for _, d := range des {
			name := d.Name()
			if d.IsDir() {
				name += "/"
			}
			entries = append(entries, name)
		}
	}
	sort.Strings(entries)

	truncated := false
	if len(entries) > maxLSLines {
		entries = entries[:maxLSLines]
		truncated = true
	}
	content := strings.Join(entries, "\n")
	if content == "" {
		content = "(empty directory)"
	}
	items := []ContextItem{{
		Name:        "File/folder list",
		Description: "Files/folders in " + dirPath,
		Content:     content,
	}}
	if truncated {
		items = append(items, ContextItem{
			Name:    "Truncation warning",
			Content: fmt.Sprintf("listing truncated to %d entries", maxLSLines),
		})
	}
	return items, nil
}

func (t *LSTool) resolve(p string) string { return resolveUnder(t.Root, p) }

// ---------------------------------------------------------------------------
// run_terminal_command — core/tools/{definitions,implementations}/runTerminalCommand.ts
// ---------------------------------------------------------------------------

// RunTerminalCommandTool runs one shell command in the workspace and returns its
// combined stdout+stderr. This is the one *write* tool (readonly:false upstream):
// it can change the world, which is why the real Continue gates it behind a
// permission policy (defaultToolPolicy: "allowedWithPermission"). We keep the
// execution but drop the policy layer — noted as a deliberate fidelity gap.
type RunTerminalCommandTool struct{ Root string }

func (t *RunTerminalCommandTool) Schema() ToolSchema {
	return ToolSchema{
		Name:        "run_terminal_command",
		Description: "Run a terminal command in the workspace directory and return its output.",
		InputSchema: map[string]interface{}{
			"type":     "object",
			"required": []interface{}{"command"},
			"properties": map[string]interface{}{
				"command": map[string]interface{}{
					"type":        "string",
					"description": "The command to run, passed to the shell.",
				},
			},
		},
	}
}

func (t *RunTerminalCommandTool) Call(ctx context.Context, input map[string]interface{}) ([]ContextItem, error) {
	command, err := stringArg(input, "command")
	if err != nil {
		return nil, err
	}
	// ctx threads cancellation into the child process — upstream honors an
	// AbortSignal the same way. `sh -c` mirrors "passed directly into the shell".
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = t.Root
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		// A non-zero exit is still useful output for the model, so include it in
		// the error message alongside whatever the command printed.
		return nil, fmt.Errorf("run_terminal_command: %w\n%s", runErr, strings.TrimRight(string(out), "\n"))
	}
	return []ContextItem{{
		Name:        "Terminal",
		Description: command,
		Content:     strings.TrimRight(string(out), "\n"),
	}}, nil
}

// ---------------------------------------------------------------------------
// path helpers
// ---------------------------------------------------------------------------

// resolveUnder joins a model-supplied (relative) path onto the workspace root.
// An absolute path is returned unchanged, matching upstream's resolveInputPath
// which accepts absolute, relative, and ~ forms. We keep it deliberately simple:
// this is a teaching sandbox, not a security boundary (see README fidelity gap).
func resolveUnder(root, p string) string {
	if p == "" || p == "." {
		return root
	}
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(root, p)
}

// baseName returns the final path element, used as a ContextItem display name.
func baseName(p string) string { return filepath.Base(p) }
