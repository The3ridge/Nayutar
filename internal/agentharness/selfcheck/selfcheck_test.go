package selfcheck

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"testing"
	"time"
)

type memNode struct {
	data    []byte
	dir     bool
	symlink string
	mode    fs.FileMode
}

type memFS struct {
	nodes map[string]memNode
}

func newMemFS() *memFS {
	return &memFS{nodes: map[string]memNode{"/": {dir: true}}}
}

func (m *memFS) mkdirAll(p string) {
	p = path.Clean(p)
	for cur := p; cur != "/" && cur != "."; cur = path.Dir(cur) {
		if _, ok := m.nodes[cur]; !ok {
			m.nodes[cur] = memNode{dir: true}
		}
	}
}

func (m *memFS) writeFile(p, content string) {
	p = path.Clean(p)
	m.mkdirAll(path.Dir(p))
	m.nodes[p] = memNode{data: []byte(content), mode: 0o644}
}

func (m *memFS) writeExecutable(p, content string) {
	p = path.Clean(p)
	m.mkdirAll(path.Dir(p))
	m.nodes[p] = memNode{data: []byte(content), mode: 0o755}
}

func (m *memFS) symlink(target, linkPath string) {
	linkPath = path.Clean(linkPath)
	m.mkdirAll(path.Dir(linkPath))
	m.nodes[linkPath] = memNode{symlink: target}
}

func (m *memFS) remove(p string) {
	delete(m.nodes, path.Clean(p))
}

func (m *memFS) resolve(p string) (string, memNode, error) {
	cleaned := path.Clean(p)
	resolved := ""
	var pending []string
	for _, seg := range strings.Split(cleaned, "/") {
		if seg != "" {
			pending = append(pending, seg)
		}
	}
	links := 0
	for len(pending) > 0 {
		seg := pending[0]
		pending = pending[1:]
		switch seg {
		case ".":
			continue
		case "..":
			if idx := strings.LastIndex(resolved, "/"); idx >= 0 {
				resolved = resolved[:idx]
			} else {
				resolved = ""
			}
			continue
		}
		cand := resolved + "/" + seg
		node, ok := m.nodes[cand]
		if !ok {
			return "", memNode{}, fs.ErrNotExist
		}
		if node.symlink != "" {
			links++
			if links > 40 {
				return "", memNode{}, errors.New("too many symbolic links")
			}
			if strings.HasPrefix(node.symlink, "/") {
				resolved = ""
			}
			var tgt []string
			for _, s := range strings.Split(node.symlink, "/") {
				if s != "" {
					tgt = append(tgt, s)
				}
			}
			pending = append(tgt, pending...)
			continue
		}
		resolved = cand
	}
	if resolved == "" {
		resolved = "/"
	}
	node, ok := m.nodes[resolved]
	if !ok {
		return "", memNode{}, fs.ErrNotExist
	}
	return resolved, node, nil
}

type memFileInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (fi memFileInfo) Name() string       { return fi.name }
func (fi memFileInfo) Size() int64        { return fi.size }
func (fi memFileInfo) Mode() fs.FileMode  { return fi.mode }
func (fi memFileInfo) ModTime() time.Time { return time.Time{} }
func (fi memFileInfo) IsDir() bool        { return fi.mode.IsDir() }
func (fi memFileInfo) Sys() any           { return nil }

type memDirEntry struct {
	info memFileInfo
}

func (de memDirEntry) Name() string               { return de.info.name }
func (de memDirEntry) IsDir() bool                { return de.info.IsDir() }
func (de memDirEntry) Type() fs.FileMode          { return de.info.mode.Type() }
func (de memDirEntry) Info() (fs.FileInfo, error) { return de.info, nil }

func nodeInfo(p string, n memNode) memFileInfo {
	mode := n.mode
	if mode == 0 {
		mode = 0o644
	}
	size := int64(len(n.data))
	if n.symlink != "" {
		mode = fs.ModeSymlink | 0o777
		size = int64(len(n.symlink))
	} else if n.dir {
		mode = fs.ModeDir | 0o755
		size = 0
	}
	return memFileInfo{name: path.Base(p), size: size, mode: mode}
}

func (m *memFS) Lstat(p string) (fs.FileInfo, error) {
	p = path.Clean(p)
	parent := path.Dir(p)
	base := path.Base(p)
	if parent != p {
		resParent, _, err := m.resolve(parent)
		if err != nil {
			return nil, err
		}
		p = path.Join(resParent, base)
	}
	n, ok := m.nodes[p]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return nodeInfo(p, n), nil
}

func (m *memFS) Stat(p string) (fs.FileInfo, error) {
	res, n, err := m.resolve(p)
	if err != nil {
		return nil, err
	}
	return nodeInfo(res, n), nil
}

func (m *memFS) Readlink(p string) (string, error) {
	p = path.Clean(p)
	parent := path.Dir(p)
	base := path.Base(p)
	if parent != p {
		resParent, _, err := m.resolve(parent)
		if err != nil {
			return "", err
		}
		p = path.Join(resParent, base)
	}
	n, ok := m.nodes[p]
	if !ok {
		return "", fs.ErrNotExist
	}
	if n.symlink == "" {
		return "", errors.New("not a symlink")
	}
	return n.symlink, nil
}

func (m *memFS) ReadFile(p string) ([]byte, error) {
	_, n, err := m.resolve(p)
	if err != nil {
		return nil, err
	}
	if n.dir {
		return nil, errors.New("is a directory")
	}
	return slices.Clone(n.data), nil
}

func (m *memFS) ReadDir(p string) ([]fs.DirEntry, error) {
	res, n, err := m.resolve(p)
	if err != nil {
		return nil, err
	}
	if !n.dir {
		return nil, errors.New("not a directory")
	}
	prefix := res
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	seen := map[string]memNode{}
	for k, v := range m.nodes {
		if !strings.HasPrefix(k, prefix) || k == res {
			continue
		}
		rest := strings.TrimPrefix(k, prefix)
		if strings.Contains(rest, "/") {
			continue
		}
		seen[rest] = v
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]fs.DirEntry, 0, len(names))
	for _, name := range names {
		out = append(out, memDirEntry{info: nodeInfo(name, seen[name])})
	}
	return out, nil
}

func baseClaudeSettings(useGo bool) string {
	deny := append(slices.Clone(RequiredClaudeDeny), "Edit(spec/Nayutar/Store.lean)")
	sessionCmd := `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/harness_selfcheck.py" --hook`
	pushCmd := `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_push_commands.py"`
	editCmd := `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_protected_paths.py"`
	postCmd := `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/post_edit_checks.py"`
	sessionTimeout, preTimeout, postTimeout := 30, 10, 30
	if useGo {
		sessionCmd = `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'`
		pushCmd = `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`
		editCmd = `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-edit || exit 2`
		postCmd = `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2`
		sessionTimeout, preTimeout, postTimeout = 120, 30, 60
	}
	cfg := map[string]any{
		"permissions": map[string]any{"deny": deny},
		"hooks": map[string]any{
			"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": sessionCmd, "timeout": sessionTimeout}}}},
			"PreToolUse": []any{
				map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": pushCmd, "timeout": preTimeout, "onFailure": "block"}}},
				map[string]any{"matcher": "Edit|MultiEdit|Write|NotebookEdit", "hooks": []any{map[string]any{"type": "command", "command": editCmd, "timeout": preTimeout, "onFailure": "block"}}},
			},
			"PostToolUse": []any{
				map[string]any{"matcher": "Edit|MultiEdit|Write|NotebookEdit", "hooks": []any{map[string]any{"type": "command", "command": postCmd, "timeout": postTimeout}}},
			},
		},
	}
	b, _ := json.Marshal(cfg)
	return string(b)
}

func baseCodexHooks(useGo bool) string {
	sessionCmd := `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/harness_selfcheck.py" --hook`
	pushCmd := `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_push_commands.py"`
	editCmd := `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_protected_paths.py"`
	postCmd := `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/post_edit_checks.py"`
	sessionTimeout, preTimeout, postTimeout := 30, 10, 30
	if useGo {
		sessionCmd = `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'`
		pushCmd = `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`
		editCmd = `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2`
		postCmd = `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit || exit 2`
		sessionTimeout, preTimeout, postTimeout = 120, 30, 60
	}
	cfg := map[string]any{
		"hooks": map[string]any{
			"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": sessionCmd, "timeout": sessionTimeout}}}},
			"PreToolUse": []any{
				map[string]any{"matcher": "apply_patch|Edit|Write", "hooks": []any{map[string]any{"type": "command", "command": editCmd, "timeout": preTimeout}}},
				map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": pushCmd, "timeout": preTimeout}}},
			},
			"PostToolUse": []any{
				map[string]any{"matcher": "apply_patch|Edit|Write", "hooks": []any{map[string]any{"type": "command", "command": postCmd, "timeout": postTimeout}}},
			},
		},
	}
	b, _ := json.Marshal(cfg)
	return string(b)
}

func baseAgyHooks() string {
	cfg := map[string]any{
		"nayutar-agent-harness": map[string]any{
			"SessionStart": []any{
				map[string]any{
					"type":    "command",
					"command": requiredAgyCommands["session-start"],
					"timeout": 120,
				},
			},
			"PreToolUse": []any{
				map[string]any{
					"matcher": "write_file|edit_file|write_to_file|replace_file_content|multi_replace_file_content",
					"hooks": []any{map[string]any{
						"type":    "command",
						"command": requiredAgyCommands["pre-edit"],
						"timeout": 60,
					}},
				},
				map[string]any{
					"matcher": "run_command",
					"hooks": []any{map[string]any{
						"type":    "command",
						"command": requiredAgyCommands["pre-shell"],
						"timeout": 60,
					}},
				},
			},
			"PostToolUse": []any{
				map[string]any{
					"matcher": "write_file|edit_file|write_to_file|replace_file_content|multi_replace_file_content",
					"hooks": []any{map[string]any{
						"type":    "command",
						"command": requiredAgyCommands["post-edit"],
						"timeout": 60,
					}},
				},
			},
		},
	}
	b, _ := json.Marshal(cfg)
	return string(b)
}

func validCodeowners() string {
	return strings.Join([]string{
		"/spec/ @owner",
		"/.github/ @owner",
		"/scripts/agent-harness/ @owner",
		"/.claude/settings.json @owner",
		"/.claude/settings.local.json @owner",
		"/.codex/hooks.json @owner",
		"/.agents/hooks.json @owner",
		"/cmd/check-protected-theorems/ @owner",
		"/core/theoremguard.go @owner",
		"/core/theoremguard_test.go @owner",
		"/core/theoremguard_fuzz_test.go @owner",
		"/core/doc.go @owner",
		"/core/ci_test.go @owner",
		"/scripts/tests/ @owner",
		"/cmd/nayutar-harness/ @owner",
		"/internal/agentharness/ @owner",
	}, "\n") + "\n"
}

func buildManifest(files map[string]string) string {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		sum := sha256.Sum256([]byte(files[k]))
		b.WriteString(hex.EncodeToString(sum[:]))
		b.WriteString("  ")
		b.WriteString(k)
		b.WriteByte('\n')
	}
	return b.String()
}

func validRepoEnv(useGoWiring bool) (*memFS, Env) {
	m := newMemFS()
	root := "/repo"
	files := map[string]string{
		".claude/settings.json":                          baseClaudeSettings(useGoWiring),
		".codex/hooks.json":                              baseCodexHooks(useGoWiring),
		".agents/hooks.json":                             baseAgyHooks(),
		".github/CODEOWNERS":                             validCodeowners(),
		".github/workflows/ci.yml":                       "name: ci\n",
		"scripts/agent-harness/harness_selfcheck.py":     "",
		"scripts/agent-harness/guard_push_commands.py":   "",
		"scripts/agent-harness/guard_protected_paths.py": "",
		"scripts/agent-harness/post_edit_checks.py":      "",
		"scripts/agent-harness/nayutar-harness":          "",
		".claude/rules/ci.md":                            "---\npaths:\n  - \".github/workflows/*.{yml,yaml}\"\n---\n# rule\n",
		"CLAUDE.md":                                      "@AGENTS.md\n",
		"AGENTS.md":                                      "# Map\n- `core/AGENTS.md`\n",
		"core/AGENTS.md":                                 "# core\n",
		"core/CLAUDE.md":                                 "@AGENTS.md\n",
		".claude/skills/demo/SKILL.md":                   "---\nname: demo\n---\n# Demo\n",
		".claude/skills/manual/SKILL.md":                 "---\nname: manual\ndisable-model-invocation: true\n---\n# Manual\n",
		"spec/comparator.json":                           "{}",
		"spec/Nayutar/Statements.lean":                   "",
		"spec/Nayutar/Store.lean":                        "",
	}
	manifestSources := map[string]string{
		"cmd/nayutar-harness/main.go":                  "package main\n",
		"core/doc.go":                                  "package core\n",
		"core/theoremguard.go":                         "package core\n",
		"internal/agentharness/selfcheck/selfcheck.go": "package selfcheck\n",
	}
	for rel, body := range manifestSources {
		files[rel] = body
	}
	files[SourceManifestRel] = buildManifest(manifestSources)
	var tracked []string
	for rel, body := range files {
		if rel == "scripts/agent-harness/nayutar-harness" {
			m.writeExecutable(root+"/"+rel, body)
		} else {
			m.writeFile(root+"/"+rel, body)
		}
		tracked = append(tracked, rel)
	}
	m.symlink("../../.claude/skills/demo", root+"/.agents/skills/demo")
	slices.Sort(tracked)
	return m, Env{
		Root:         root,
		FS:           m,
		TrackedFiles: tracked,
		RepoFiles:    slices.Clone(tracked),
		Closure: func(string) ([]string, error) {
			return []string{"spec/Nayutar/Store.lean"}, nil
		},
	}
}

func hasFinding(findings []Finding, id, pathSub, msgSub string) bool {
	for _, f := range findings {
		if f.ID == id && (pathSub == "" || f.Path == pathSub) && strings.Contains(f.Message, msgSub) {
			return true
		}
	}
	return false
}

func TestValidRepoPassesWithPythonOrGoWiring(t *testing.T) {
	for _, tc := range []struct {
		name  string
		useGo bool
	}{
		{name: "python_wiring", useGo: false},
		{name: "go_launcher_wiring", useGo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, env := validRepoEnv(tc.useGo)
			findings, meta := Run(env)
			if len(findings) != 0 {
				t.Fatalf("expected 0 findings, got %v", findings)
			}
			wantMeta := Meta{
				ClaudeHooks:        4,
				CodexHooks:         4,
				AgyHooks:           4,
				Rules:              1,
				CodexSkills:        1,
				NestedInstructions: 1,
			}
			if meta != wantMeta {
				t.Errorf("meta = %+v, want %+v", meta, wantMeta)
			}
			wantSummary := "agent_harness_selfcheck: OK (claude_hooks=4, codex_hooks=4, rules=1, codex_skills=1, nested_instructions=1, agy_hooks=4)"
			if got := FormatHookMessage(findings, meta); got != wantSummary {
				t.Errorf("FormatHookMessage = %q, want %q", got, wantSummary)
			}
		})
	}
}

func TestHookWiringRejectsWrongSubcommandOrEvent(t *testing.T) {
	cases := []struct {
		name      string
		rel       string
		mutate    func(string) string
		wantPath  string
		wantMatch string
	}{
		{
			name: "claude_uses_codex_subcommand",
			rel:  ClaudeSettingsRel,
			mutate: func(s string) string {
				return strings.Replace(s, "claude-hook pre-edit", "codex-hook pre-edit", 1)
			},
			wantPath:  ClaudeSettingsRel,
			wantMatch: "no PreToolUse hook runs guard_protected_paths.py for the Edit tool",
		},
		{
			name: "codex_uses_claude_subcommand",
			rel:  CodexHooksRel,
			mutate: func(s string) string {
				return strings.Replace(s, "codex-hook pre-shell", "claude-hook pre-shell", 1)
			},
			wantPath:  CodexHooksRel,
			wantMatch: "no PreToolUse hook runs guard_push_commands.py for the Bash tool",
		},
		{
			name: "claude_wrong_event_name",
			rel:  ClaudeSettingsRel,
			mutate: func(s string) string {
				return strings.Replace(s, "claude-hook post-edit", "claude-hook pre-edit", 1)
			},
			wantPath:  ClaudeSettingsRel,
			wantMatch: "no PostToolUse hook runs post_edit_checks.py for the Edit tool",
		},
		{
			name: "claude_extra_event_suffix",
			rel:  ClaudeSettingsRel,
			mutate: func(s string) string {
				return strings.Replace(s, "claude-hook pre-shell", "claude-hook pre-shell-extra", 1)
			},
			wantPath:  ClaudeSettingsRel,
			wantMatch: "no PreToolUse hook runs guard_push_commands.py for the Bash tool",
		},
		{
			name: "claude_session_start_wrong_subcommand",
			rel:  ClaudeSettingsRel,
			mutate: func(s string) string {
				return strings.Replace(s, "claude-hook session-start", "codex-hook session-start", 1)
			},
			wantPath:  ClaudeSettingsRel,
			wantMatch: "no SessionStart hook runs harness_selfcheck.py",
		},
		{
			name: "codex_session_start_wrong_event",
			rel:  CodexHooksRel,
			mutate: func(s string) string {
				return strings.Replace(s, "codex-hook session-start", "codex-hook pre-edit", 1)
			},
			wantPath:  CodexHooksRel,
			wantMatch: "no SessionStart hook runs harness_selfcheck.py",
		},
		{
			name: "arbitrary_command_rejected",
			rel:  CodexHooksRel,
			mutate: func(s string) string {
				return strings.Replace(s, `\"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness\" codex-hook post-edit || exit 2`, `true`, 1)
			},
			wantPath:  CodexHooksRel,
			wantMatch: "no PostToolUse hook runs post_edit_checks.py for the apply_patch tool",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, env := validRepoEnv(true)
			raw, err := m.ReadFile(env.Root + "/" + tc.rel)
			if err != nil {
				t.Fatal(err)
			}
			m.writeFile(env.Root+"/"+tc.rel, tc.mutate(string(raw)))
			findings, _ := Run(env)
			if !hasFinding(findings, "H4", tc.wantPath, tc.wantMatch) {
				t.Errorf("expected H4 %s containing %q, got %v", tc.wantPath, tc.wantMatch, findings)
			}
		})
	}
}

func TestExactGoHookCommandsAccepted(t *testing.T) {
	m, env := validRepoEnv(true)
	claudeCfg := map[string]any{
		"permissions": map[string]any{"deny": append(slices.Clone(RequiredClaudeDeny), "Edit(spec/Nayutar/Store.lean)")},
		"hooks": map[string]any{
			"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{
				"type":    "command",
				"command": `  "$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'  `,
				"timeout": 120,
			}}}},
			"PreToolUse": []any{
				map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{
					"type":      "command",
					"command":   `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`,
					"timeout":   30,
					"onFailure": "block",
				}}},
				map[string]any{"matcher": "Edit|MultiEdit|Write|NotebookEdit", "hooks": []any{map[string]any{
					"type":      "command",
					"command":   `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-edit || exit 2`,
					"timeout":   30,
					"onFailure": "block",
				}}},
			},
			"PostToolUse": []any{
				map[string]any{"matcher": "Edit|MultiEdit|Write|NotebookEdit", "hooks": []any{map[string]any{
					"type":    "command",
					"command": `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2`,
					"timeout": 60,
				}}},
			},
		},
	}
	codexCfg := map[string]any{
		"hooks": map[string]any{
			"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{
				"type":    "command",
				"command": `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'`,
				"timeout": 120,
			}}}},
			"PreToolUse": []any{
				map[string]any{"matcher": "apply_patch|Edit|Write", "hooks": []any{map[string]any{
					"type":    "command",
					"command": `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2`,
					"timeout": 30,
				}}},
				map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{
					"type":    "command",
					"command": `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`,
					"timeout": 30,
				}}},
			},
			"PostToolUse": []any{
				map[string]any{"matcher": "apply_patch|Edit|Write", "hooks": []any{map[string]any{
					"type":    "command",
					"command": `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit || exit 2`,
					"timeout": 60,
				}}},
			},
		},
	}
	claudeJSON, err := json.Marshal(claudeCfg)
	if err != nil {
		t.Fatal(err)
	}
	codexJSON, err := json.Marshal(codexCfg)
	if err != nil {
		t.Fatal(err)
	}
	m.writeFile(env.Root+"/"+ClaudeSettingsRel, string(claudeJSON))
	m.writeFile(env.Root+"/"+CodexHooksRel, string(codexJSON))
	findings, meta := Run(env)
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings for exact Go hook commands, got %v", findings)
	}
	if meta.ClaudeHooks != 4 || meta.CodexHooks != 4 || meta.AgyHooks != 4 {
		t.Errorf("unexpected hook counts: %+v", meta)
	}
}

func mutateHookEntry(t *testing.T, raw []byte, eventName string, groupIdx int, fn func(map[string]any)) string {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	hooks := cfg["hooks"].(map[string]any)
	group := hooks[eventName].([]any)[groupIdx].(map[string]any)
	hook := group["hooks"].([]any)[0].(map[string]any)
	fn(hook)
	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestHookWiringRejectsNonBlockingForms(t *testing.T) {
	wrappers := []struct {
		name string
		wrap func(cmd string) string
	}{
		{name: "echo_then_true", wrap: func(cmd string) string { return "echo " + cmd + "; true" }},
		{name: "or_true", wrap: func(cmd string) string { return cmd + " || true" }},
		{name: "true_or", wrap: func(cmd string) string { return "true || " + cmd }},
		{name: "exit_0_before", wrap: func(cmd string) string { return "exit 0; " + cmd }},
		{name: "commented_out", wrap: func(cmd string) string { return "true # " + cmd }},
		{name: "redirect_then_exit_0", wrap: func(cmd string) string { return cmd + " >/dev/null 2>&1; exit 0" }},
	}

	targets := []struct {
		name      string
		rel       string
		useGo     bool
		eventName string
		groupIdx  int
		wantMatch string
	}{
		{
			name:      "claude_python_pre_edit",
			rel:       ClaudeSettingsRel,
			useGo:     false,
			eventName: "PreToolUse",
			groupIdx:  1,
			wantMatch: "no PreToolUse hook runs guard_protected_paths.py for the Edit tool",
		},
		{
			name:      "claude_go_pre_edit",
			rel:       ClaudeSettingsRel,
			useGo:     true,
			eventName: "PreToolUse",
			groupIdx:  1,
			wantMatch: "no PreToolUse hook runs guard_protected_paths.py for the Edit tool",
		},
		{
			name:      "codex_python_pre_edit",
			rel:       CodexHooksRel,
			useGo:     false,
			eventName: "PreToolUse",
			groupIdx:  0,
			wantMatch: "no PreToolUse hook runs guard_protected_paths.py for the apply_patch tool",
		},
		{
			name:      "codex_go_pre_edit",
			rel:       CodexHooksRel,
			useGo:     true,
			eventName: "PreToolUse",
			groupIdx:  0,
			wantMatch: "no PreToolUse hook runs guard_protected_paths.py for the apply_patch tool",
		},
	}

	for _, target := range targets {
		for _, w := range wrappers {
			t.Run(target.name+"/"+w.name, func(t *testing.T) {
				m, env := validRepoEnv(target.useGo)
				raw, err := m.ReadFile(env.Root + "/" + target.rel)
				if err != nil {
					t.Fatal(err)
				}
				updated := mutateHookEntry(t, raw, target.eventName, target.groupIdx, func(h map[string]any) {
					h["command"] = w.wrap(h["command"].(string))
				})
				m.writeFile(env.Root+"/"+target.rel, updated)
				findings, _ := Run(env)
				if !hasFinding(findings, "H4", target.rel, target.wantMatch) {
					t.Errorf("expected H4 %s containing %q, got %v", target.rel, target.wantMatch, findings)
				}
			})
		}
	}

	t.Run("codex_pre_edit_missing_or_exit_2", func(t *testing.T) {
		m, env := validRepoEnv(true)
		raw, err := m.ReadFile(env.Root + "/" + CodexHooksRel)
		if err != nil {
			t.Fatal(err)
		}
		updated := mutateHookEntry(t, raw, "PreToolUse", 0, func(h map[string]any) {
			h["command"] = strings.TrimSuffix(h["command"].(string), " || exit 2")
		})
		m.writeFile(env.Root+"/"+CodexHooksRel, updated)
		findings, _ := Run(env)
		if !hasFinding(findings, "H4", CodexHooksRel, "no PreToolUse hook runs guard_protected_paths.py for the apply_patch tool") {
			t.Errorf("expected H4 for stripped || exit 2 on Codex, got %v", findings)
		}
	})

	t.Run("claude_pre_edit_missing_or_exit_2", func(t *testing.T) {
		m, env := validRepoEnv(true)
		raw, err := m.ReadFile(env.Root + "/" + ClaudeSettingsRel)
		if err != nil {
			t.Fatal(err)
		}
		updated := mutateHookEntry(t, raw, "PreToolUse", 1, func(h map[string]any) {
			h["command"] = strings.TrimSuffix(h["command"].(string), " || exit 2")
		})
		m.writeFile(env.Root+"/"+ClaudeSettingsRel, updated)
		findings, _ := Run(env)
		if !hasFinding(findings, "H4", ClaudeSettingsRel, "no PreToolUse hook runs guard_protected_paths.py for the Edit tool") {
			t.Errorf("expected H4 for stripped || exit 2 on Claude, got %v", findings)
		}
	})
}

func TestHookWiringTimeoutsAndLauncherBit(t *testing.T) {
	timeoutCases := []struct {
		name      string
		rel       string
		useGo     bool
		eventName string
		groupIdx  int
		mutate    func(map[string]any)
		wantMatch string
	}{
		{
			name:      "claude_python_timeout_1",
			rel:       ClaudeSettingsRel,
			useGo:     false,
			eventName: "PreToolUse",
			groupIdx:  0,
			mutate:    func(h map[string]any) { h["timeout"] = 1 },
			wantMatch: "PreToolUse hook requires a numeric timeout >= 10",
		},
		{
			name:      "claude_python_missing_timeout",
			rel:       ClaudeSettingsRel,
			useGo:     false,
			eventName: "SessionStart",
			groupIdx:  0,
			mutate:    func(h map[string]any) { delete(h, "timeout") },
			wantMatch: "SessionStart hook requires a numeric timeout >= 10",
		},
		{
			name:      "claude_go_timeout_29",
			rel:       ClaudeSettingsRel,
			useGo:     true,
			eventName: "PreToolUse",
			groupIdx:  0,
			mutate:    func(h map[string]any) { h["timeout"] = 29 },
			wantMatch: "PreToolUse hook requires a numeric timeout >= 30",
		},
		{
			name:      "claude_go_missing_timeout",
			rel:       ClaudeSettingsRel,
			useGo:     true,
			eventName: "PostToolUse",
			groupIdx:  0,
			mutate:    func(h map[string]any) { delete(h, "timeout") },
			wantMatch: "PostToolUse hook requires a numeric timeout >= 30",
		},
		{
			name:      "codex_python_timeout_1",
			rel:       CodexHooksRel,
			useGo:     false,
			eventName: "PreToolUse",
			groupIdx:  1,
			mutate:    func(h map[string]any) { h["timeout"] = 1 },
			wantMatch: "PreToolUse hook requires a numeric timeout >= 10",
		},
		{
			name:      "codex_python_missing_timeout",
			rel:       CodexHooksRel,
			useGo:     false,
			eventName: "PostToolUse",
			groupIdx:  0,
			mutate:    func(h map[string]any) { delete(h, "timeout") },
			wantMatch: "PostToolUse hook requires a numeric timeout >= 10",
		},
		{
			name:      "codex_go_timeout_1",
			rel:       CodexHooksRel,
			useGo:     true,
			eventName: "PreToolUse",
			groupIdx:  0,
			mutate:    func(h map[string]any) { h["timeout"] = 1 },
			wantMatch: "PreToolUse hook requires a numeric timeout >= 30",
		},
		{
			name:      "codex_go_missing_timeout",
			rel:       CodexHooksRel,
			useGo:     true,
			eventName: "SessionStart",
			groupIdx:  0,
			mutate:    func(h map[string]any) { delete(h, "timeout") },
			wantMatch: "SessionStart hook requires a numeric timeout >= 30",
		},
	}

	for _, tc := range timeoutCases {
		t.Run(tc.name, func(t *testing.T) {
			m, env := validRepoEnv(tc.useGo)
			raw, err := m.ReadFile(env.Root + "/" + tc.rel)
			if err != nil {
				t.Fatal(err)
			}
			m.writeFile(env.Root+"/"+tc.rel, mutateHookEntry(t, raw, tc.eventName, tc.groupIdx, tc.mutate))
			findings, _ := Run(env)
			if !hasFinding(findings, "H4", tc.rel, tc.wantMatch) {
				t.Errorf("expected H4 %s containing %q, got %v", tc.rel, tc.wantMatch, findings)
			}
		})
	}

	t.Run("non_executable_launcher_fails_for_go_claude_codex_and_agy", func(t *testing.T) {
		m, env := validRepoEnv(true)
		m.writeFile(env.Root+"/scripts/agent-harness/nayutar-harness", "")
		findings, _ := Run(env)
		for _, rel := range []string{ClaudeSettingsRel, CodexHooksRel, AgyHooksRel} {
			if !hasFinding(findings, "H4", rel, "must exist and be executable by its owner") {
				t.Errorf("expected H4 executable launcher finding for %s, got %v", rel, findings)
			}
		}
	})

	t.Run("non_executable_launcher_only_fails_agy_when_claude_codex_use_python", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.writeFile(env.Root+"/scripts/agent-harness/nayutar-harness", "")
		findings, _ := Run(env)
		if hasFinding(findings, "H4", ClaudeSettingsRel, "executable") {
			t.Errorf("did not expect Claude executable finding for Python wiring, got %v", findings)
		}
		if hasFinding(findings, "H4", CodexHooksRel, "executable") {
			t.Errorf("did not expect Codex executable finding for Python wiring, got %v", findings)
		}
		if !hasFinding(findings, "H4", AgyHooksRel, "must exist and be executable by its owner") {
			t.Errorf("expected Agy executable launcher finding, got %v", findings)
		}
	})
}

func TestAgyWiringExactness(t *testing.T) {
	mutateAgy := func(t *testing.T, raw []byte, fn func(map[string]any)) string {
		t.Helper()
		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatal(err)
		}
		fn(root["nayutar-agent-harness"].(map[string]any))
		out, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}

	cases := []struct {
		name      string
		mutate    func(map[string]any)
		wantMatch string
	}{
		{
			name: "session_start_or_true",
			mutate: func(spec map[string]any) {
				h := spec["SessionStart"].([]any)[0].(map[string]any)
				h["command"] = h["command"].(string) + " || true"
			},
			wantMatch: "no SessionStart hook runs agy-hook session-start",
		},
		{
			name: "pre_edit_missing_fallback",
			mutate: func(spec map[string]any) {
				h := spec["PreToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
				h["command"] = `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" agy-hook pre-edit`
			},
			wantMatch: "no PreToolUse hook runs agy-hook pre-edit for the write_file tool",
		},
		{
			name: "pre_shell_echo_wrapper",
			mutate: func(spec map[string]any) {
				h := spec["PreToolUse"].([]any)[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)
				h["command"] = "echo " + h["command"].(string) + "; true"
			},
			wantMatch: "no PreToolUse hook runs agy-hook pre-shell for the run_command tool",
		},
		{
			name: "post_edit_missing_fallback",
			mutate: func(spec map[string]any) {
				h := spec["PostToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
				h["command"] = `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" agy-hook post-edit`
			},
			wantMatch: "no PostToolUse hook runs agy-hook post-edit for the write_file tool",
		},
		{
			name: "session_start_timeout_below_floor",
			mutate: func(spec map[string]any) {
				h := spec["SessionStart"].([]any)[0].(map[string]any)
				h["timeout"] = 1
			},
			wantMatch: "SessionStart hook requires a numeric timeout >= 30",
		},
		{
			name: "pre_edit_missing_timeout",
			mutate: func(spec map[string]any) {
				h := spec["PreToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
				delete(h, "timeout")
			},
			wantMatch: "PreToolUse hook requires a numeric timeout >= 30",
		},
		{
			name: "post_edit_timeout_below_floor",
			mutate: func(spec map[string]any) {
				h := spec["PostToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
				h["timeout"] = 29
			},
			wantMatch: "PostToolUse hook requires a numeric timeout >= 30",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, env := validRepoEnv(false)
			raw, err := m.ReadFile(env.Root + "/" + AgyHooksRel)
			if err != nil {
				t.Fatal(err)
			}
			m.writeFile(env.Root+"/"+AgyHooksRel, mutateAgy(t, raw, tc.mutate))
			findings, _ := Run(env)
			if !hasFinding(findings, "H4", AgyHooksRel, tc.wantMatch) {
				t.Errorf("expected H4 %s containing %q, got %v", AgyHooksRel, tc.wantMatch, findings)
			}
		})
	}
}

func TestRulesH1ThroughH10AndAgyWiring(t *testing.T) {
	t.Run("H1_bad_env_var", func(t *testing.T) {
		m, env := validRepoEnv(false)
		raw, _ := m.ReadFile(env.Root + "/" + ClaudeSettingsRel)
		updated := strings.Replace(string(raw), "guard_push_commands.py", "guard_push_commands.py $CLAUDE_TOOL_INPUT", 1)
		m.writeFile(env.Root+"/"+ClaudeSettingsRel, updated)
		findings, _ := Run(env)
		if !hasFinding(findings, "H1", ClaudeSettingsRel, "CLAUDE_TOOL_INPUT") {
			t.Errorf("expected H1 finding, got %v", findings)
		}
	})

	t.Run("H2_missing_repo_script", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.remove(env.Root + "/scripts/agent-harness/guard_push_commands.py")
		findings, _ := Run(env)
		if !hasFinding(findings, "H2", ClaudeSettingsRel, "missing repo script 'scripts/agent-harness/guard_push_commands.py'") {
			t.Errorf("expected H2 finding, got %v", findings)
		}
	})

	t.Run("H3_missing_onFailure_block", func(t *testing.T) {
		m, env := validRepoEnv(false)
		raw, _ := m.ReadFile(env.Root + "/" + ClaudeSettingsRel)
		updated := strings.Replace(string(raw), `"onFailure":"block"`, `"onFailure":"allow"`, 1)
		m.writeFile(env.Root+"/"+ClaudeSettingsRel, updated)
		findings, _ := Run(env)
		if !hasFinding(findings, "H3", ClaudeSettingsRel, `lacks "onFailure": "block"`) {
			t.Errorf("expected H3 finding, got %v", findings)
		}
	})

	t.Run("H4_missing_configs_and_agy_wiring", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.remove(env.Root + "/" + ClaudeSettingsRel)
		m.remove(env.Root + "/" + CodexHooksRel)
		m.writeFile(env.Root+"/"+AgyHooksRel, `{}`)
		findings, meta := Run(env)
		if !hasFinding(findings, "H4", ClaudeSettingsRel, ".claude/settings.json is missing") {
			t.Errorf("expected Claude H4 missing finding, got %v", findings)
		}
		if !hasFinding(findings, "H4", CodexHooksRel, ".codex/hooks.json is missing") {
			t.Errorf("expected Codex H4 missing finding, got %v", findings)
		}
		if !hasFinding(findings, "H4", AgyHooksRel, "no SessionStart hook runs agy-hook session-start") {
			t.Errorf("expected Agy H4 wiring finding, got %v", findings)
		}
		msg := FormatHookMessage(findings, meta)
		if !strings.HasPrefix(msg, "agent_harness_selfcheck_FAILED: ") {
			t.Errorf("unexpected failure hook message: %q", msg)
		}
	})

	t.Run("H4_claude_post_tool_use_skips_notebook_edit", func(t *testing.T) {
		m, env := validRepoEnv(true)
		raw, err := m.ReadFile(env.Root + "/" + ClaudeSettingsRel)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		hooks := cfg["hooks"].(map[string]any)
		hooks["PostToolUse"].([]any)[0].(map[string]any)["matcher"] = "Edit|MultiEdit|Write"
		updated, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		m.writeFile(env.Root+"/"+ClaudeSettingsRel, string(updated))
		findings, _ := Run(env)
		if !hasFinding(findings, "H4", ClaudeSettingsRel, "no PostToolUse hook runs post_edit_checks.py for the NotebookEdit tool") {
			t.Errorf("expected Claude PostToolUse H4 finding for NotebookEdit, got %v", findings)
		}
	})

	t.Run("H5_stale_rule_glob", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.writeFile(env.Root+"/.claude/rules/stale.md", "---\npaths: [\"nowhere/**\", \"CLAUDE.{md,txt}\"]\n---\n# x\n")
		findings, meta := Run(env)
		if meta.Rules != 2 {
			t.Errorf("meta.Rules = %d, want 2", meta.Rules)
		}
		if !hasFinding(findings, "H5", ".claude/rules/stale.md", "paths entry 'nowhere/**' matches no tracked file") {
			t.Errorf("expected H5 finding for nowhere/**, got %v", findings)
		}
		if hasFinding(findings, "H5", ".claude/rules/stale.md", "CLAUDE.{md,txt}") {
			t.Errorf("did not expect H5 finding for matching brace glob, got %v", findings)
		}
	})

	t.Run("H6_missing_import_and_files", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.writeFile(env.Root+"/CLAUDE.md", "# no import here\n")
		m.remove(env.Root + "/AGENTS.md")
		findings, _ := Run(env)
		if !hasFinding(findings, "H6", "CLAUDE.md", "does not import AGENTS.md") {
			t.Errorf("expected H6 CLAUDE.md import finding, got %v", findings)
		}
		if !hasFinding(findings, "H6", "AGENTS.md", "AGENTS.md does not exist") {
			t.Errorf("expected H6 AGENTS.md missing finding, got %v", findings)
		}
	})

	t.Run("H7_size_and_line_limits", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.writeFile(env.Root+"/CLAUDE.md", "@AGENTS.md\n"+strings.Repeat("x\n", 205))
		m.writeFile(env.Root+"/AGENTS.md", "# Map\n- `core/AGENTS.md`\n"+strings.Repeat("a", 17000))
		m.writeFile(env.Root+"/core/AGENTS.md", strings.Repeat("b", 20000))
		findings, _ := Run(env)
		if !hasFinding(findings, "H7", "CLAUDE.md", "limit is 200") {
			t.Errorf("expected H7 CLAUDE.md line limit finding, got %v", findings)
		}
		if !hasFinding(findings, "H7", "AGENTS.md", "limit is 16384") {
			t.Errorf("expected H7 AGENTS.md byte limit finding, got %v", findings)
		}
		if !hasFinding(findings, "H7", "core/AGENTS.md", "instruction chain down to core") {
			t.Errorf("expected H7 nested chain limit finding, got %v", findings)
		}
	})

	t.Run("H7_root_agents_line_limit", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.writeFile(env.Root+"/AGENTS.md", "- `core/AGENTS.md`\n"+strings.Repeat("x\n", 201))
		findings, _ := Run(env)
		if !hasFinding(findings, "H7", "AGENTS.md", "has 202 lines (limit is 200)") {
			t.Errorf("expected H7 AGENTS.md line limit finding, got %v", findings)
		}
	})

	t.Run("H8_skills", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.symlink("../../.claude/skills/missing", env.Root+"/.agents/skills/dangling")
		m.writeFile(env.Root+"/.claude/skills/unlinked/SKILL.md", "---\nname: unlinked\n---\n")
		m.writeFile(env.Root+"/.claude/skills/no-md/notes.txt", "x")
		m.writeFile(env.Root+"/.claude/skills/wrong/SKILL.md", "---\nname: wrong\n---\n")
		m.writeFile(env.Root+"/.agents/skills/wrong/SKILL.md", "# copy instead of link\n")
		findings, _ := Run(env)
		if !hasFinding(findings, "H8", ".agents/skills/dangling", "does not resolve to a directory containing SKILL.md") {
			t.Errorf("expected H8 dangling finding, got %v", findings)
		}
		if !hasFinding(findings, "H8", ".claude/skills/unlinked", "missing from .agents/skills/unlinked") {
			t.Errorf("expected H8 unlinked finding, got %v", findings)
		}
		if !hasFinding(findings, "H8", ".claude/skills/no-md", "missing SKILL.md") {
			t.Errorf("expected H8 missing SKILL.md finding, got %v", findings)
		}
		if !hasFinding(findings, "H8", ".agents/skills/wrong", "does not resolve to .claude/skills/wrong") {
			t.Errorf("expected H8 wrong target finding, got %v", findings)
		}
	})

	t.Run("H9_static_and_dynamic_protection", func(t *testing.T) {
		m, env := validRepoEnv(false)
		raw, _ := m.ReadFile(env.Root + "/" + ClaudeSettingsRel)
		updated := strings.Replace(string(raw), `"Edit(spec/comparator.json)",`, `"Edit(//spec/comparator.json)",`, 1)
		updated = strings.Replace(updated, `,"Edit(spec/Nayutar/Store.lean)"`, "", 1)
		m.writeFile(env.Root+"/"+ClaudeSettingsRel, updated)
		m.writeFile(env.Root+"/"+CodeownersRel, "/spec/ @owner\n/spec/Nayutar/Store.lean\n")
		findings, _ := Run(env)
		if !hasFinding(findings, "H9", ClaudeSettingsRel, "permissions.deny is missing 'Edit(spec/comparator.json)'") {
			t.Errorf("expected H9 static deny finding (double-slash rejected), got %v", findings)
		}
		if !hasFinding(findings, "H9", ClaudeSettingsRel, "spec/Nayutar/Store.lean") {
			t.Errorf("expected H9 dynamic deny finding for Store.lean, got %v", findings)
		}
		if !hasFinding(findings, "H9", CodeownersRel, "spec/Nayutar/Store.lean") {
			t.Errorf("expected H9 CODEOWNERS finding for Store.lean, got %v", findings)
		}
	})

	t.Run("H9_closure_error", func(t *testing.T) {
		_, env := validRepoEnv(false)
		env.Closure = func(string) ([]string, error) {
			return nil, errors.New("unclosed block comment")
		}
		findings, _ := Run(env)
		if !hasFinding(findings, "H9", "spec/Nayutar/Statements.lean", "could not compute protected model closure: unclosed block comment") {
			t.Errorf("expected H9 closure error finding, got %v", findings)
		}
	})

	t.Run("H9_missing_codeowners", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.remove(env.Root + "/" + CodeownersRel)
		findings, _ := Run(env)
		if !hasFinding(findings, "H9", CodeownersRel, ".github/CODEOWNERS is missing") {
			t.Errorf("expected H9 missing CODEOWNERS finding, got %v", findings)
		}
	})

	t.Run("H10_nested_instructions", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.writeFile(env.Root+"/AGENTS.md", "# Map\n- `core/AGENTS.md`\n- `gone/AGENTS.md`\n")
		m.writeFile(env.Root+"/a/AGENTS.md", "# a\n")
		m.writeFile(env.Root+"/b/AGENTS.md", "# b\n")
		m.writeFile(env.Root+"/b/CLAUDE.md", "# no import\n")
		m.writeFile(env.Root+"/c/CLAUDE.md", "@AGENTS.md\n")
		env.RepoFiles = append(env.RepoFiles, "a/AGENTS.md", "b/AGENTS.md", "b/CLAUDE.md", "c/CLAUDE.md")
		findings, _ := Run(env)
		if !hasFinding(findings, "H10", "AGENTS.md", "lists 'gone/AGENTS.md', which does not exist") {
			t.Errorf("expected H10 missing listed target finding, got %v", findings)
		}
		if !hasFinding(findings, "H10", "a/AGENTS.md", "nested AGENTS.md is not listed") {
			t.Errorf("expected H10 unlisted a/AGENTS.md finding, got %v", findings)
		}
		if !hasFinding(findings, "H10", "a/CLAUDE.md", "does not exist or does not import") {
			t.Errorf("expected H10 missing a/CLAUDE.md finding, got %v", findings)
		}
		if !hasFinding(findings, "H10", "b/CLAUDE.md", "does not exist or does not import") {
			t.Errorf("expected H10 non-importing b/CLAUDE.md finding, got %v", findings)
		}
		if !hasFinding(findings, "H10", "c/CLAUDE.md", "has no sibling AGENTS.md") {
			t.Errorf("expected H10 orphan c/CLAUDE.md finding, got %v", findings)
		}
	})
}

func TestTrustRootH9AndManifestH11(t *testing.T) {
	t.Run("H9_missing_each_required_deny_rule", func(t *testing.T) {
		if len(RequiredClaudeDeny) != 24 {
			t.Fatalf("len(RequiredClaudeDeny) = %d, want 24", len(RequiredClaudeDeny))
		}
		for _, rule := range RequiredClaudeDeny {
			m, env := validRepoEnv(true)
			raw, err := m.ReadFile(env.Root + "/" + ClaudeSettingsRel)
			if err != nil {
				t.Fatal(err)
			}
			var cfg map[string]any
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatal(err)
			}
			perms := cfg["permissions"].(map[string]any)
			var kept []any
			for _, item := range perms["deny"].([]any) {
				if item.(string) != rule {
					kept = append(kept, item)
				}
			}
			perms["deny"] = kept
			out, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			m.writeFile(env.Root+"/"+ClaudeSettingsRel, string(out))
			findings, _ := Run(env)
			want := "permissions.deny is missing '" + rule + "'"
			if !hasFinding(findings, "H9", ClaudeSettingsRel, want) {
				t.Errorf("removing %s: expected H9 %q, got %v", rule, want, findings)
			}
		}
	})

	t.Run("H9_codeowners_trust_root_gaps", func(t *testing.T) {
		cases := []struct {
			removeLine string
			wantPath   string
		}{
			{"/internal/agentharness/ @owner\n", "internal/agentharness/policy/paths.go"},
			{"/.claude/settings.local.json @owner\n", ".claude/settings.local.json"},
			{"/.github/ @owner\n", ".github/workflows/ci.yml"},
			{"/core/doc.go @owner\n", "core/doc.go"},
			{"/core/theoremguard_fuzz_test.go @owner\n", "core/theoremguard_fuzz_test.go"},
		}
		for _, tc := range cases {
			m, env := validRepoEnv(true)
			updated := strings.Replace(validCodeowners(), tc.removeLine, "", 1)
			m.writeFile(env.Root+"/"+CodeownersRel, updated)
			findings, _ := Run(env)
			if !hasFinding(findings, "H9", CodeownersRel, tc.wantPath) {
				t.Errorf("removing %q: expected H9 CODEOWNERS finding for %s, got %v", tc.removeLine, tc.wantPath, findings)
			}
		}
	})

	t.Run("H11_missing_manifest", func(t *testing.T) {
		m, env := validRepoEnv(true)
		m.remove(env.Root + "/" + SourceManifestRel)
		findings, _ := Run(env)
		if !hasFinding(findings, "H11", SourceManifestRel, "scripts/agent-harness/sources.sha256 is missing") {
			t.Errorf("expected H11 missing manifest finding, got %v", findings)
		}
	})

	t.Run("H11_symlink_manifest", func(t *testing.T) {
		m, env := validRepoEnv(true)
		m.symlink("other.sha256", env.Root+"/"+SourceManifestRel)
		findings, _ := Run(env)
		if !hasFinding(findings, "H11", SourceManifestRel, "must be a regular file") {
			t.Errorf("expected H11 symlink manifest finding, got %v", findings)
		}
	})

	t.Run("H11_malformed_and_unsorted_manifest", func(t *testing.T) {
		badManifests := []struct {
			name    string
			content string
			want    string
		}{
			{"empty", "", "is empty"},
			{"bad_hex", "zzzz  cmd/nayutar-harness/main.go\n", "invalid manifest entry on line 1"},
			{"forbidden_go_mod", strings.Repeat("a", 64) + "  go.mod\n", "invalid manifest entry on line 1"},
			{"unsorted", strings.Repeat("a", 64) + "  core/doc.go\n" + strings.Repeat("b", 64) + "  cmd/nayutar-harness/main.go\n", "not strictly sorted"},
		}
		for _, tc := range badManifests {
			m, env := validRepoEnv(true)
			m.writeFile(env.Root+"/"+SourceManifestRel, tc.content)
			findings, _ := Run(env)
			if !hasFinding(findings, "H11", SourceManifestRel, tc.want) {
				t.Errorf("%s: expected H11 containing %q, got %v", tc.name, tc.want, findings)
			}
		}
	})

	t.Run("H11_tampered_digest_and_missing_file", func(t *testing.T) {
		m, env := validRepoEnv(true)
		m.writeFile(env.Root+"/core/doc.go", "package core // tampered\n")
		findings, _ := Run(env)
		if !hasFinding(findings, "H11", "core/doc.go", "SHA-256 mismatch") {
			t.Errorf("expected H11 SHA-256 mismatch for core/doc.go, got %v", findings)
		}

		m2, env2 := validRepoEnv(true)
		m2.remove(env2.Root + "/cmd/nayutar-harness/main.go")
		findings2, _ := Run(env2)
		if !hasFinding(findings2, "H11", "cmd/nayutar-harness/main.go", "listed in scripts/agent-harness/sources.sha256 but missing") {
			t.Errorf("expected H11 missing listed file finding, got %v", findings2)
		}
	})

	t.Run("H11_unlisted_go_file_vs_test_file", func(t *testing.T) {
		m, env := validRepoEnv(true)
		m.writeFile(env.Root+"/internal/agentharness/policy/extra.go", "package policy\n")
		findings, _ := Run(env)
		if !hasFinding(findings, "H11", "internal/agentharness/policy/extra.go", "missing from scripts/agent-harness/sources.sha256") {
			t.Errorf("expected H11 missing unlisted go file finding, got %v", findings)
		}

		m.remove(env.Root + "/internal/agentharness/policy/extra.go")
		m.writeFile(env.Root+"/internal/agentharness/policy/extra_test.go", "package policy\n")
		findings2, _ := Run(env)
		if len(findings2) != 0 {
			t.Errorf("expected 0 findings for unlisted _test.go file, got %v", findings2)
		}
	})

	t.Run("H11_runs_when_only_agy_uses_go_launcher", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.remove(env.Root + "/" + SourceManifestRel)
		findings, _ := Run(env)
		if !hasFinding(findings, "H11", SourceManifestRel, "scripts/agent-harness/sources.sha256 is missing") {
			t.Errorf("expected H11 missing manifest finding when launcher exists and agy uses it, got %v", findings)
		}
	})

	t.Run("H11_skipped_for_python_wiring_without_launcher", func(t *testing.T) {
		m, env := validRepoEnv(false)
		m.remove(env.Root + "/scripts/agent-harness/nayutar-harness")
		m.remove(env.Root + "/" + SourceManifestRel)
		m.writeFile(env.Root+"/internal/agentharness/policy/extra.go", "package policy\n")
		findings, _ := Run(env)
		for _, f := range findings {
			if f.ID == "H11" {
				t.Errorf("expected no H11 findings when launcher does not exist and Claude/Codex use Python, got %v", findings)
			}
		}
	})
}
