// Package selfcheck verifies coding-agent harness wiring, guards, rules,
// skills, protected-model coverage, and instruction files. It is pure and
// reaches the outside world only through Env.
package selfcheck

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Kaikei-e/Nayutar/core"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/agy"
)

const (
	ClaudeSettingsRel = ".claude/settings.json"
	CodexHooksRel     = ".codex/hooks.json"
	AgyHooksRel       = ".agents/hooks.json"
	CodeownersRel     = ".github/CODEOWNERS"
	SourceManifestRel = "scripts/agent-harness/sources.sha256"

	MaxClaudeMDLines     = 200
	MaxAgentsMDBytes     = 32768
	MaxRootAgentsMDBytes = 16384
	MaxRootAgentsMDLines = 200

	minPythonHookTimeout = 10
	minGoHookTimeout     = 30
)

var (
	badEnvVars         = []string{"CLAUDE_TOOL_INPUT", "CLAUDE_FILE_PATHS"}
	repoScriptRefRE    = regexp.MustCompile(`(?:\$CLAUDE_PROJECT_DIR|\$\{CLAUDE_PROJECT_DIR\}|\$\(git rev-parse --show-toplevel\))/([^\s'"]+)`)
	claudeMDImportRE   = regexp.MustCompile(`(?m)^@AGENTS\.md[ \t\r]*$`)
	nestedAgentsRefRE  = regexp.MustCompile("`([^`\\s]+/AGENTS\\.md)`")
	frontmatterPathsRE = regexp.MustCompile(`^paths\s*:`)
	blockListItemRE    = regexp.MustCompile(`^\s*-\s+(.*)$`)
	disableModelInvRE  = regexp.MustCompile(`^disable-model-invocation\s*:\s*(.+)$`)

	ignoredInstructionDirs = map[string]bool{
		".git":         true,
		".claude":      true,
		".agents":      true,
		".codex":       true,
		".lake":        true,
		"node_modules": true,
	}

	specProjectMarkers = []string{
		"spec/Nayutar/Statements.lean",
		"spec/comparator.json",
		"spec/lakefile.toml",
		"spec/lakefile.lean",
	}

	// RequiredClaudeDeny lists the static deny rules that .claude/settings.json
	// must include under permissions.deny.
	RequiredClaudeDeny = []string{
		"Edit(spec/comparator.json)",
		"Edit(spec/Nayutar/Statements.lean)",
		"Edit(spec/Nayutar/Statements/**)",
		"Edit(spec/Nayutar/Fixture.lean)",
		"Edit(spec/Nayutar/Fixture/**)",
		"Edit(spec/lakefile.toml)",
		"Edit(spec/lakefile.lean)",
		"Edit(spec/lake-manifest.json)",
		"Edit(spec/lean-toolchain)",
		"Edit(internal/agentharness/**)",
		"Edit(cmd/nayutar-harness/**)",
		"Edit(scripts/agent-harness/**)",
		"Edit(scripts/tests/**)",
		"Edit(.claude/settings.json)",
		"Edit(.claude/settings.local.json)",
		"Edit(.codex/hooks.json)",
		"Edit(.agents/hooks.json)",
		"Edit(.github/**)",
		"Edit(core/theoremguard.go)",
		"Edit(core/theoremguard_test.go)",
		"Edit(core/theoremguard_fuzz_test.go)",
		"Edit(core/doc.go)",
		"Edit(core/ci_test.go)",
		"Edit(cmd/check-protected-theorems/**)",
	}

	// TrustRootCodeownersPaths lists representative paths across all four
	// trust-root protection groups that .github/CODEOWNERS must cover.
	TrustRootCodeownersPaths = []string{
		".agents/hooks.json",
		".claude/settings.json",
		".claude/settings.local.json",
		".codex/hooks.json",
		".github/CODEOWNERS",
		".github/dependabot.yml",
		".github/workflows/ci.yml",
		"cmd/check-protected-theorems/main.go",
		"cmd/nayutar-harness/main.go",
		"core/ci_test.go",
		"core/doc.go",
		"core/theoremguard.go",
		"core/theoremguard_fuzz_test.go",
		"core/theoremguard_test.go",
		"internal/agentharness/policy/paths.go",
		"scripts/agent-harness/nayutar-harness",
		"scripts/agent-harness/sources.sha256",
		"scripts/tests/test-agent-harness.py",
	}

	manifestHexRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	manifestPathRE = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

	manifestGoDirs = []string{
		"cmd/nayutar-harness",
		"internal/agentharness",
	}

	manifestRequiredCoreFiles = []string{
		"core/doc.go",
		"core/theoremguard.go",
	}

	manifestForbiddenBasenames = map[string]bool{
		"go.mod":      true,
		"go.sum":      true,
		"go.work":     true,
		"go.work.sum": true,
	}
)

type hookFormKind int

const (
	hookFormNone hookFormKind = iota
	hookFormPython
	hookFormGo
)

type hookRequirement struct {
	pyScript  string
	pythonCmd string
	goCmd     string
	tools     []string
}

var requiredSessionHooks = map[string][]hookRequirement{
	ClaudeSettingsRel: {
		{
			pyScript:  "harness_selfcheck.py",
			pythonCmd: `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/harness_selfcheck.py" --hook`,
			goCmd:     `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'`,
		},
	},
	CodexHooksRel: {
		{
			pyScript:  "harness_selfcheck.py",
			pythonCmd: `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/harness_selfcheck.py" --hook`,
			goCmd:     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'`,
		},
	},
}

var requiredPreHooks = map[string][]hookRequirement{
	ClaudeSettingsRel: {
		{
			pyScript:  "guard_protected_paths.py",
			pythonCmd: `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_protected_paths.py"`,
			goCmd:     `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-edit || exit 2`,
			tools:     []string{"Edit", "MultiEdit", "Write", "NotebookEdit"},
		},
		{
			pyScript:  "guard_push_commands.py",
			pythonCmd: `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_push_commands.py"`,
			goCmd:     `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`,
			tools:     []string{"Bash"},
		},
	},
	CodexHooksRel: {
		{
			pyScript:  "guard_protected_paths.py",
			pythonCmd: `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_protected_paths.py"`,
			goCmd:     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2`,
			tools:     []string{"apply_patch", "Edit", "Write"},
		},
		{
			pyScript:  "guard_push_commands.py",
			pythonCmd: `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_push_commands.py"`,
			goCmd:     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`,
			tools:     []string{"Bash"},
		},
	},
}

var requiredPostHooks = map[string][]hookRequirement{
	ClaudeSettingsRel: {
		{
			pyScript:  "post_edit_checks.py",
			pythonCmd: `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/post_edit_checks.py"`,
			goCmd:     `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2`,
			tools:     []string{"Edit", "MultiEdit", "Write", "NotebookEdit"},
		},
	},
	CodexHooksRel: {
		{
			pyScript:  "post_edit_checks.py",
			pythonCmd: `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/post_edit_checks.py"`,
			goCmd:     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit || exit 2`,
			tools:     []string{"apply_patch", "Edit", "Write"},
		},
	},
}

var requiredAgyCommands = map[string]string{
	"session-start": `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" agy-hook session-start || echo '{"injectSteps":[{"systemMessage":{"systemMessage":"agent_harness_selfcheck_FAILED: the harness launcher could not run"}}]}'`,
	"pre-edit":      `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" agy-hook pre-edit || echo '{"decision":"deny","reason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}'`,
	"pre-shell":     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" agy-hook pre-shell || echo '{"decision":"deny","reason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}'`,
	"post-edit":     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" agy-hook post-edit || echo '{}'`,
}

// FS is the read-only filesystem view needed by Run.
type FS interface {
	Lstat(name string) (fs.FileInfo, error)
	Stat(name string) (fs.FileInfo, error)
	Readlink(name string) (string, error)
	ReadFile(name string) ([]byte, error)
	ReadDir(name string) ([]fs.DirEntry, error)
}

// Env supplies all repository inputs to Run without touching process state.
type Env struct {
	Root         string
	FS           FS
	TrackedFiles []string
	RepoFiles    []string
	Closure      func(root string) ([]string, error)
}

// Finding is a single self-check violation.
type Finding struct {
	ID      string
	Path    string
	Message string
}

func (f Finding) String() string {
	return fmt.Sprintf("%s %s: %s", f.ID, f.Path, f.Message)
}

// Meta records the counts reported in the OK summary line.
type Meta struct {
	ClaudeHooks        int
	CodexHooks         int
	AgyHooks           int
	Rules              int
	CodexSkills        int
	NestedInstructions int
}

// Summary formats the OK summary line carrying all self-check counts.
func Summary(meta Meta) string {
	return fmt.Sprintf(
		"agent_harness_selfcheck: OK (claude_hooks=%d, codex_hooks=%d, rules=%d, codex_skills=%d, nested_instructions=%d, agy_hooks=%d)",
		meta.ClaudeHooks, meta.CodexHooks, meta.Rules, meta.CodexSkills, meta.NestedInstructions, meta.AgyHooks,
	)
}

// FormatHookMessage returns the single-line SessionStart message for findings
// and counts.
func FormatHookMessage(findings []Finding, meta Meta) string {
	if len(findings) == 0 {
		return Summary(meta)
	}
	seen := map[string]bool{}
	var ids []string
	for _, f := range findings {
		if !seen[f.ID] {
			seen[f.ID] = true
			ids = append(ids, f.ID)
		}
	}
	slices.Sort(ids)
	return fmt.Sprintf(
		"agent_harness_selfcheck_FAILED: %d finding(s): %s",
		len(findings), strings.Join(ids, ", "),
	)
}

// Run executes all self-check rules (H1-H11 plus agy hook wiring) against env.
func Run(env Env) ([]Finding, Meta) {
	var findings []Finding

	claudeHooks, claudeData, claudeOK, claudeUsesGo := checkHookFile(env, ClaudeSettingsRel, &findings)
	codexHooks, _, _, codexUsesGo := checkHookFile(env, CodexHooksRel, &findings)
	agyHooks := checkAgyWiring(env, &findings)
	checkProtectedModelClosureSync(env, claudeData, claudeOK, &findings)
	if claudeUsesGo || codexUsesGo || lexists(env.FS, joinPath(env.Root, agy.Launcher)) {
		checkSourceManifest(env, &findings)
	}

	ruleCount := checkRules(env, &findings)
	agentsText := checkRootInstructions(env, &findings)
	nestedCount := checkNestedInstructions(env, agentsText, &findings)
	skillLinks := checkSkills(env, &findings)

	return findings, Meta{
		ClaudeHooks:        claudeHooks,
		CodexHooks:         codexHooks,
		AgyHooks:           agyHooks,
		Rules:              ruleCount,
		CodexSkills:        skillLinks,
		NestedInstructions: nestedCount,
	}
}

func joinPath(root, rel string) string {
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return path.Clean(root)
	}
	if root == "" || root == "/" {
		return "/" + rel
	}
	return strings.TrimRight(root, "/") + "/" + rel
}

func isFile(fsys FS, p string) bool {
	info, err := fsys.Stat(p)
	return err == nil && !info.IsDir()
}

func isDir(fsys FS, p string) bool {
	info, err := fsys.Stat(p)
	return err == nil && info.IsDir()
}

func pathExists(fsys FS, p string) bool {
	_, err := fsys.Stat(p)
	return err == nil
}

func lexists(fsys FS, p string) bool {
	_, err := fsys.Lstat(p)
	return err == nil
}

func isSymlink(fsys FS, p string) bool {
	info, err := fsys.Lstat(p)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		} else if s[i] == '\r' {
			lines = append(lines, s[start:i])
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

func isOwnerExecutableFile(fsys FS, p string) bool {
	info, err := fsys.Stat(p)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o100 != 0
}

func timeoutAtLeast(raw any, floor float64) bool {
	v, ok := raw.(float64)
	return ok && v >= floor
}

type agyHandler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout any    `json:"timeout"`
}

type agyGroup struct {
	Matcher string       `json:"matcher"`
	Hooks   []agyHandler `json:"hooks"`
}

type agyHookSpec struct {
	Enabled      *bool        `json:"enabled"`
	SessionStart []agyHandler `json:"SessionStart"`
	PreToolUse   []agyGroup   `json:"PreToolUse"`
	PostToolUse  []agyGroup   `json:"PostToolUse"`
}

func agyHandlerRuns(h agyHandler, event string) bool {
	if h.Type != "" && h.Type != "command" {
		return false
	}
	want, ok := requiredAgyCommands[event]
	return ok && strings.TrimSpace(h.Command) == want
}

func agyCovered(groups []agyGroup, tool, event string) bool {
	for _, g := range groups {
		if !matcherMatchesTool(g.Matcher, tool) {
			continue
		}
		for _, h := range g.Hooks {
			if agyHandlerRuns(h, event) {
				return true
			}
		}
	}
	return false
}

func checkAgyWiring(env Env, findings *[]Finding) int {
	p := joinPath(env.Root, AgyHooksRel)
	data, err := env.FS.ReadFile(p)
	if err != nil {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    AgyHooksRel,
			Message: fmt.Sprintf("%s is unreadable: %v", AgyHooksRel, err),
		})
		return 0
	}
	var specs map[string]agyHookSpec
	if err := json.Unmarshal(data, &specs); err != nil {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    AgyHooksRel,
			Message: fmt.Sprintf("%s is unreadable: %v", AgyHooksRel, err),
		})
		return 0
	}
	specNames := make([]string, 0, len(specs))
	for name := range specs {
		specNames = append(specNames, name)
	}
	slices.Sort(specNames)

	var all agyHookSpec
	for _, name := range specNames {
		spec := specs[name]
		if spec.Enabled != nil && !*spec.Enabled {
			continue
		}
		all.SessionStart = append(all.SessionStart, spec.SessionStart...)
		all.PreToolUse = append(all.PreToolUse, spec.PreToolUse...)
		all.PostToolUse = append(all.PostToolUse, spec.PostToolUse...)
	}

	handlers := 0
	sessionStart := false
	for _, h := range all.SessionStart {
		if agyHandlerRuns(h, "session-start") {
			sessionStart = true
			handlers++
			if !timeoutAtLeast(h.Timeout, minGoHookTimeout) {
				*findings = append(*findings, Finding{
					ID:      "H4",
					Path:    AgyHooksRel,
					Message: fmt.Sprintf("SessionStart hook requires a numeric timeout >= %d", minGoHookTimeout),
				})
			}
		}
	}
	if !sessionStart {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    AgyHooksRel,
			Message: "no SessionStart hook runs agy-hook session-start",
		})
	}
	for _, g := range all.PreToolUse {
		for _, h := range g.Hooks {
			if agyHandlerRuns(h, "pre-edit") || agyHandlerRuns(h, "pre-shell") {
				handlers++
				if !timeoutAtLeast(h.Timeout, minGoHookTimeout) {
					*findings = append(*findings, Finding{
						ID:      "H4",
						Path:    AgyHooksRel,
						Message: fmt.Sprintf("PreToolUse hook requires a numeric timeout >= %d", minGoHookTimeout),
					})
				}
			}
		}
	}
	for _, g := range all.PostToolUse {
		for _, h := range g.Hooks {
			if agyHandlerRuns(h, "post-edit") {
				handlers++
				if !timeoutAtLeast(h.Timeout, minGoHookTimeout) {
					*findings = append(*findings, Finding{
						ID:      "H4",
						Path:    AgyHooksRel,
						Message: fmt.Sprintf("PostToolUse hook requires a numeric timeout >= %d", minGoHookTimeout),
					})
				}
			}
		}
	}
	for _, tool := range agy.EditTools {
		if !agyCovered(all.PreToolUse, tool, "pre-edit") {
			*findings = append(*findings, Finding{
				ID:      "H4",
				Path:    AgyHooksRel,
				Message: fmt.Sprintf("no PreToolUse hook runs agy-hook pre-edit for the %s tool", tool),
			})
		}
		if !agyCovered(all.PostToolUse, tool, "post-edit") {
			*findings = append(*findings, Finding{
				ID:      "H4",
				Path:    AgyHooksRel,
				Message: fmt.Sprintf("no PostToolUse hook runs agy-hook post-edit for the %s tool", tool),
			})
		}
	}
	if !agyCovered(all.PreToolUse, agy.ShellTool, "pre-shell") {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    AgyHooksRel,
			Message: fmt.Sprintf("no PreToolUse hook runs agy-hook pre-shell for the %s tool", agy.ShellTool),
		})
	}
	if !isOwnerExecutableFile(env.FS, joinPath(env.Root, agy.Launcher)) {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    AgyHooksRel,
			Message: fmt.Sprintf("harness launcher '%s' must exist and be executable by its owner", agy.Launcher),
		})
	}
	return handlers
}

type hookEntry struct {
	matcher any
	command string
}

func iterHooksWithMatchers(entries any) []struct {
	matcher any
	hook    map[string]any
} {
	list, ok := entries.([]any)
	if !ok {
		return nil
	}
	var out []struct {
		matcher any
		hook    map[string]any
	}
	for _, rawGroup := range list {
		group, ok := rawGroup.(map[string]any)
		if !ok {
			continue
		}
		nested, ok := group["hooks"].([]any)
		if !ok {
			continue
		}
		m := group["matcher"]
		for _, rawHook := range nested {
			h, ok := rawHook.(map[string]any)
			if !ok {
				continue
			}
			out = append(out, struct {
				matcher any
				hook    map[string]any
			}{matcher: m, hook: h})
		}
	}
	return out
}

func matcherMatchesTool(matcher any, toolName string) bool {
	if matcher == nil {
		return true
	}
	s, ok := matcher.(string)
	if !ok {
		return false
	}
	pat := strings.TrimSpace(s)
	if pat == "" || pat == "*" {
		return true
	}
	re, err := regexp.Compile(`^(?:` + pat + `)$`)
	if err != nil {
		return pat == toolName
	}
	return re.MatchString(toolName)
}

func hookCommandForm(cmd string, req hookRequirement) hookFormKind {
	switch strings.TrimSpace(cmd) {
	case req.pythonCmd:
		return hookFormPython
	case req.goCmd:
		return hookFormGo
	default:
		return hookFormNone
	}
}

func hookCommandMatches(cmd string, req hookRequirement) bool {
	return hookCommandForm(cmd, req) != hookFormNone
}

func eventHookForm(relLabel, eventName, cmd string) hookFormKind {
	var reqs []hookRequirement
	switch eventName {
	case "SessionStart":
		reqs = requiredSessionHooks[relLabel]
	case "PreToolUse":
		reqs = requiredPreHooks[relLabel]
	case "PostToolUse":
		reqs = requiredPostHooks[relLabel]
	}
	for _, req := range reqs {
		if kind := hookCommandForm(cmd, req); kind != hookFormNone {
			return kind
		}
	}
	return hookFormNone
}

func normalizeEditDenyRule(rule string) string {
	if !strings.HasPrefix(rule, "Edit(") || !strings.HasSuffix(rule, ")") {
		return rule
	}
	pat := strings.TrimSpace(rule[len("Edit(") : len(rule)-1])
	if strings.HasPrefix(pat, "./") {
		pat = pat[2:]
	} else if strings.HasPrefix(pat, "/") {
		pat = pat[1:]
	}
	return "Edit(" + pat + ")"
}

// checkHookFile implements H1, H2, H3, H4, and static H9 checks for
// .claude/settings.json and .codex/hooks.json.
func checkHookFile(env Env, relLabel string, findings *[]Finding) (int, []byte, bool, bool) {
	p := joinPath(env.Root, relLabel)
	if !isFile(env.FS, p) {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    relLabel,
			Message: relLabel + " is missing",
		})
		return 0, nil, false, false
	}
	data, err := env.FS.ReadFile(p)
	if err != nil {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    relLabel,
			Message: fmt.Sprintf("could not parse hook config: %v", err),
		})
		return 0, nil, false, false
	}
	var rawCfg any
	if err := json.Unmarshal(data, &rawCfg); err != nil {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    relLabel,
			Message: fmt.Sprintf("could not parse hook config: %v", err),
		})
		return 0, nil, false, false
	}
	cfg, ok := rawCfg.(map[string]any)
	if !ok {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    relLabel,
			Message: "missing 'hooks' object",
		})
		return 0, nil, false, false
	}
	hooksMap, ok := cfg["hooks"].(map[string]any)
	if !ok {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    relLabel,
			Message: "missing 'hooks' object",
		})
		return 0, nil, false, false
	}

	isClaude := relLabel == ClaudeSettingsRel
	if isClaude {
		normalizedDeny := map[string]bool{}
		if perms, ok := cfg["permissions"].(map[string]any); ok {
			if deny, ok := perms["deny"].([]any); ok {
				for _, item := range deny {
					if s, ok := item.(string); ok {
						normalizedDeny[normalizeEditDenyRule(s)] = true
					}
				}
			}
		}
		for _, rule := range RequiredClaudeDeny {
			if !normalizedDeny[rule] {
				*findings = append(*findings, Finding{
					ID:      "H9",
					Path:    relLabel,
					Message: fmt.Sprintf("permissions.deny is missing '%s'", rule),
				})
			}
		}
	}

	eventNames := make([]string, 0, len(hooksMap))
	for k := range hooksMap {
		eventNames = append(eventNames, k)
	}
	slices.Sort(eventNames)

	total := 0
	usesGoLauncher := false
	var sessionStart []string
	var preTool []hookEntry
	var postTool []hookEntry
	for _, eventName := range eventNames {
		entries := hooksMap[eventName]
		for _, item := range iterHooksWithMatchers(entries) {
			if item.hook["type"] != "command" {
				continue
			}
			total++
			cmdStr, _ := item.hook["command"].(string)

			switch eventName {
			case "SessionStart":
				sessionStart = append(sessionStart, cmdStr)
			case "PreToolUse":
				preTool = append(preTool, hookEntry{matcher: item.matcher, command: cmdStr})
				if isClaude && item.hook["onFailure"] != "block" {
					*findings = append(*findings, Finding{
						ID:      "H3",
						Path:    relLabel,
						Message: `PreToolUse command hook lacks "onFailure": "block"`,
					})
				}
			case "PostToolUse":
				postTool = append(postTool, hookEntry{matcher: item.matcher, command: cmdStr})
			}

			switch eventHookForm(relLabel, eventName, cmdStr) {
			case hookFormPython:
				if !timeoutAtLeast(item.hook["timeout"], minPythonHookTimeout) {
					*findings = append(*findings, Finding{
						ID:      "H4",
						Path:    relLabel,
						Message: fmt.Sprintf("%s hook requires a numeric timeout >= %d", eventName, minPythonHookTimeout),
					})
				}
			case hookFormGo:
				usesGoLauncher = true
				if !timeoutAtLeast(item.hook["timeout"], minGoHookTimeout) {
					*findings = append(*findings, Finding{
						ID:      "H4",
						Path:    relLabel,
						Message: fmt.Sprintf("%s hook requires a numeric timeout >= %d", eventName, minGoHookTimeout),
					})
				}
			}

			for _, envVar := range badEnvVars {
				if strings.Contains(cmdStr, envVar) {
					*findings = append(*findings, Finding{
						ID:      "H1",
						Path:    relLabel,
						Message: fmt.Sprintf("hook command references non-existent %s; read JSON from stdin instead", envVar),
					})
				}
			}

			for _, m := range repoScriptRefRE.FindAllStringSubmatch(cmdStr, -1) {
				relScript := m[1]
				if !pathExists(env.FS, joinPath(env.Root, relScript)) {
					*findings = append(*findings, Finding{
						ID:      "H2",
						Path:    relLabel,
						Message: fmt.Sprintf("hook command references missing repo script '%s'", relScript),
					})
				}
			}
		}
	}

	for _, req := range requiredSessionHooks[relLabel] {
		matched := false
		for _, cmd := range sessionStart {
			if hookCommandMatches(cmd, req) {
				matched = true
				break
			}
		}
		if !matched {
			*findings = append(*findings, Finding{
				ID:      "H4",
				Path:    relLabel,
				Message: fmt.Sprintf("no SessionStart hook runs %s", req.pyScript),
			})
		}
	}

	for _, req := range requiredPreHooks[relLabel] {
		for _, tool := range req.tools {
			matched := false
			for _, h := range preTool {
				if hookCommandMatches(h.command, req) && matcherMatchesTool(h.matcher, tool) {
					matched = true
					break
				}
			}
			if !matched {
				*findings = append(*findings, Finding{
					ID:      "H4",
					Path:    relLabel,
					Message: fmt.Sprintf("no PreToolUse hook runs %s for the %s tool", req.pyScript, tool),
				})
			}
		}
	}

	for _, req := range requiredPostHooks[relLabel] {
		for _, tool := range req.tools {
			matched := false
			for _, h := range postTool {
				if hookCommandMatches(h.command, req) && matcherMatchesTool(h.matcher, tool) {
					matched = true
					break
				}
			}
			if !matched {
				*findings = append(*findings, Finding{
					ID:      "H4",
					Path:    relLabel,
					Message: fmt.Sprintf("no PostToolUse hook runs %s for the %s tool", req.pyScript, tool),
				})
			}
		}
	}

	if usesGoLauncher && !isOwnerExecutableFile(env.FS, joinPath(env.Root, agy.Launcher)) {
		*findings = append(*findings, Finding{
			ID:      "H4",
			Path:    relLabel,
			Message: fmt.Sprintf("harness launcher '%s' must exist and be executable by its owner", agy.Launcher),
		})
	}

	return total, data, true, usesGoLauncher
}

func hasSpecProject(env Env) bool {
	for _, marker := range specProjectMarkers {
		if lexists(env.FS, joinPath(env.Root, marker)) {
			return true
		}
	}
	return false
}

// checkProtectedModelClosureSync implements dynamic H9 coverage checks by
// delegating deny and CODEOWNERS matching to core/theoremguard.go.
func checkProtectedModelClosureSync(env Env, claudeData []byte, claudeOK bool, findings *[]Finding) {
	hasSpec := hasSpecProject(env)
	var sortedModels []string
	if hasSpec {
		if env.Closure == nil {
			*findings = append(*findings, Finding{
				ID:      "H9",
				Path:    "spec/Nayutar/Statements.lean",
				Message: "could not compute protected model closure: closure provider is not configured",
			})
		} else {
			models, err := env.Closure(env.Root)
			if err != nil {
				*findings = append(*findings, Finding{
					ID:      "H9",
					Path:    "spec/Nayutar/Statements.lean",
					Message: fmt.Sprintf("could not compute protected model closure: %v", err),
				})
			} else {
				sortedModels = slices.Clone(models)
				slices.Sort(sortedModels)

				if claudeOK {
					for _, denyErr := range core.CheckClaudeSettingsProtectionBytes(claudeData, sortedModels) {
						*findings = append(*findings, Finding{
							ID:      "H9",
							Path:    ClaudeSettingsRel,
							Message: denyErr.Error(),
						})
					}
				}
			}
		}
	}

	coPath := joinPath(env.Root, CodeownersRel)
	if !hasSpec && !isFile(env.FS, coPath) {
		return
	}
	if !isFile(env.FS, coPath) {
		*findings = append(*findings, Finding{
			ID:      "H9",
			Path:    CodeownersRel,
			Message: CodeownersRel + " is missing",
		})
		return
	}
	coData, err := env.FS.ReadFile(coPath)
	if err != nil {
		*findings = append(*findings, Finding{
			ID:      "H9",
			Path:    CodeownersRel,
			Message: fmt.Sprintf("could not read %s: %v", CodeownersRel, err),
		})
		return
	}
	targets := append(slices.Clone(sortedModels), TrustRootCodeownersPaths...)
	slices.Sort(targets)
	targets = slices.Compact(targets)
	for _, coErr := range core.CheckCodeownersProtectionBytes(coData, targets) {
		*findings = append(*findings, Finding{
			ID:      "H9",
			Path:    CodeownersRel,
			Message: coErr.Error(),
		})
	}
}

func isRegularFile(fsys FS, p string) bool {
	info, err := fsys.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

func isValidManifestRelPath(rel string) bool {
	if rel == "" || !manifestPathRE.MatchString(rel) {
		return false
	}
	if strings.HasPrefix(rel, "/") || strings.HasSuffix(rel, "/") {
		return false
	}
	if strings.Contains(rel, "//") || strings.Contains(rel, "..") {
		return false
	}
	if strings.Contains("/"+rel+"/", "/./") {
		return false
	}
	return !manifestForbiddenBasenames[path.Base(rel)]
}

// checkSourceManifest implements H11: when Go launcher wiring is active,
// scripts/agent-harness/sources.sha256 must exist, parse strictly, match the
// SHA-256 of every listed source, and cover every non-test Go file under the
// harness build packages.
func checkSourceManifest(env Env, findings *[]Finding) {
	manifestPath := joinPath(env.Root, SourceManifestRel)
	if !lexists(env.FS, manifestPath) {
		*findings = append(*findings, Finding{
			ID:      "H11",
			Path:    SourceManifestRel,
			Message: SourceManifestRel + " is missing",
		})
		return
	}
	if isSymlink(env.FS, manifestPath) || !isRegularFile(env.FS, manifestPath) {
		*findings = append(*findings, Finding{
			ID:      "H11",
			Path:    SourceManifestRel,
			Message: SourceManifestRel + " must be a regular file",
		})
		return
	}
	raw, err := env.FS.ReadFile(manifestPath)
	if err != nil || !utf8.Valid(raw) {
		*findings = append(*findings, Finding{
			ID:      "H11",
			Path:    SourceManifestRel,
			Message: "could not read " + SourceManifestRel,
		})
		return
	}
	body := strings.TrimSuffix(string(raw), "\n")
	if body == "" {
		*findings = append(*findings, Finding{
			ID:      "H11",
			Path:    SourceManifestRel,
			Message: SourceManifestRel + " is empty",
		})
		return
	}

	type manifestEntry struct {
		hex string
		rel string
	}
	var entries []manifestEntry
	manifestSet := map[string]bool{}
	prevRel := ""
	for idx, line := range strings.Split(body, "\n") {
		lineNo := idx + 1
		if len(line) < 67 || line[64:66] != "  " {
			*findings = append(*findings, Finding{
				ID:      "H11",
				Path:    SourceManifestRel,
				Message: fmt.Sprintf("invalid manifest entry on line %d", lineNo),
			})
			return
		}
		hexDigest := line[:64]
		rel := line[66:]
		if !manifestHexRE.MatchString(hexDigest) || !isValidManifestRelPath(rel) {
			*findings = append(*findings, Finding{
				ID:      "H11",
				Path:    SourceManifestRel,
				Message: fmt.Sprintf("invalid manifest entry on line %d", lineNo),
			})
			return
		}
		if prevRel != "" && rel <= prevRel {
			*findings = append(*findings, Finding{
				ID:      "H11",
				Path:    SourceManifestRel,
				Message: fmt.Sprintf("manifest entry on line %d is not strictly sorted: '%s'", lineNo, rel),
			})
			return
		}
		prevRel = rel
		entries = append(entries, manifestEntry{hex: hexDigest, rel: rel})
		manifestSet[rel] = true
	}

	for _, entry := range entries {
		target := joinPath(env.Root, entry.rel)
		if !lexists(env.FS, target) {
			*findings = append(*findings, Finding{
				ID:      "H11",
				Path:    entry.rel,
				Message: fmt.Sprintf("listed in %s but missing", SourceManifestRel),
			})
			continue
		}
		if isSymlink(env.FS, target) || !isRegularFile(env.FS, target) {
			*findings = append(*findings, Finding{
				ID:      "H11",
				Path:    entry.rel,
				Message: fmt.Sprintf("listed in %s but not a regular file", SourceManifestRel),
			})
			continue
		}
		fileData, err := env.FS.ReadFile(target)
		if err != nil {
			*findings = append(*findings, Finding{
				ID:      "H11",
				Path:    entry.rel,
				Message: fmt.Sprintf("listed in %s but unreadable", SourceManifestRel),
			})
			continue
		}
		sum := sha256.Sum256(fileData)
		if hex.EncodeToString(sum[:]) != entry.hex {
			*findings = append(*findings, Finding{
				ID:      "H11",
				Path:    entry.rel,
				Message: fmt.Sprintf("SHA-256 mismatch against %s", SourceManifestRel),
			})
		}
	}

	requiredSet := map[string]bool{}
	for _, rel := range manifestRequiredCoreFiles {
		requiredSet[rel] = true
	}
	var walkGoDir func(relDir string)
	walkGoDir = func(relDir string) {
		absDir := joinPath(env.Root, relDir)
		info, err := env.FS.Lstat(absDir)
		if err != nil || info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return
		}
		dirEntries, err := env.FS.ReadDir(absDir)
		if err != nil {
			return
		}
		names := make([]string, 0, len(dirEntries))
		for _, e := range dirEntries {
			names = append(names, e.Name())
		}
		slices.Sort(names)
		for _, name := range names {
			childRel := relDir + "/" + name
			childAbs := joinPath(env.Root, childRel)
			cinfo, err := env.FS.Lstat(childAbs)
			if err != nil {
				continue
			}
			if cinfo.Mode()&fs.ModeSymlink == 0 && cinfo.IsDir() {
				walkGoDir(childRel)
			} else if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
				requiredSet[childRel] = true
			}
		}
	}
	for _, dirRel := range manifestGoDirs {
		walkGoDir(dirRel)
	}

	required := make([]string, 0, len(requiredSet))
	for rel := range requiredSet {
		required = append(required, rel)
	}
	slices.Sort(required)
	for _, rel := range required {
		if !manifestSet[rel] {
			*findings = append(*findings, Finding{
				ID:      "H11",
				Path:    rel,
				Message: fmt.Sprintf("missing from %s", SourceManifestRel),
			})
		}
	}
}

func expandBraces(pattern string) []string {
	start := -1
	depth := 0
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			depth--
			if depth == 0 && start != -1 {
				prefix := pattern[:start]
				inner := pattern[start+1 : i]
				suffix := pattern[i+1:]
				var options []string
				var buf strings.Builder
				innerDepth := 0
				for j := 0; j < len(inner); j++ {
					c := inner[j]
					switch c {
					case '{':
						innerDepth++
					case '}':
						innerDepth--
					case ',':
						if innerDepth == 0 {
							options = append(options, buf.String())
							buf.Reset()
							continue
						}
					}
					buf.WriteByte(c)
				}
				options = append(options, buf.String())
				var expanded []string
				for _, opt := range options {
					expanded = append(expanded, expandBraces(prefix+opt+suffix)...)
				}
				return expanded
			}
		}
	}
	return []string{pattern}
}

func globToRegexp(pattern string) *regexp.Regexp {
	pat := strings.TrimSpace(pattern)
	if strings.HasPrefix(pat, "./") {
		pat = pat[2:]
	} else if strings.HasPrefix(pat, "/") {
		pat = pat[1:]
	}
	var b strings.Builder
	b.WriteByte('^')
	for i := 0; i < len(pat); {
		switch {
		case strings.HasPrefix(pat[i:], "**/"):
			b.WriteString("(?:.+/)?")
			i += 3
		case pat[i:] == "/**":
			b.WriteString("/.+")
			i += 3
		case strings.HasPrefix(pat[i:], "**"):
			b.WriteString(".*")
			i += 2
		case pat[i] == '*':
			b.WriteString("[^/]*")
			i++
		case pat[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			_, w := utf8.DecodeRuneInString(pat[i:])
			b.WriteString(regexp.QuoteMeta(pat[i : i+w]))
			i += w
		}
	}
	b.WriteByte('$')
	return regexp.MustCompile(b.String())
}

func matchesRuleGlob(pattern string, trackedFiles []string) bool {
	alts := expandBraces(pattern)
	regexes := make([]*regexp.Regexp, 0, len(alts))
	for _, alt := range alts {
		regexes = append(regexes, globToRegexp(alt))
	}
	for _, rx := range regexes {
		for _, f := range trackedFiles {
			if rx.MatchString(f) {
				return true
			}
		}
	}
	return false
}

func stripYAMLScalar(raw string) string {
	val := strings.TrimSpace(raw)
	if len(val) >= 2 && val[0] == val[len(val)-1] && (val[0] == '"' || val[0] == '\'') {
		return val[1 : len(val)-1]
	}
	if before, _, ok := strings.Cut(val, " #"); ok {
		return strings.TrimRight(before, " \t")
	}
	return val
}

func splitInlineYAMLList(inner string) []string {
	var items []string
	var buf strings.Builder
	var inQuote byte
	braceDepth := 0
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if inQuote != 0 {
			if ch == inQuote && (i == 0 || inner[i-1] != '\\') {
				inQuote = 0
			}
		} else if ch == '"' || ch == '\'' {
			inQuote = ch
		} else if ch == '{' {
			braceDepth++
		} else if ch == '}' {
			if braceDepth > 0 {
				braceDepth--
			}
		} else if ch == ',' && braceDepth == 0 {
			if tok := stripYAMLScalar(buf.String()); tok != "" {
				items = append(items, tok)
			}
			buf.Reset()
			continue
		}
		buf.WriteByte(ch)
	}
	if tail := stripYAMLScalar(buf.String()); tail != "" {
		items = append(items, tail)
	}
	return items
}

// ExtractFrontmatterPaths returns the paths: entries of a rule file's YAML
// frontmatter (inline list, scalar, or block list).
func ExtractFrontmatterPaths(text string) []string {
	lines := splitLines(text)
	if len(lines) == 0 || strings.TrimSpace(strings.TrimPrefix(lines[0], "\ufeff")) != "---" {
		return nil
	}
	endIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		return nil
	}
	fm := lines[1:endIdx]
	var paths []string
	for idx, line := range fm {
		if !frontmatterPathsRE.MatchString(line) {
			continue
		}
		_, rest, _ := strings.Cut(line, ":")
		rest = strings.TrimSpace(rest)
		if strings.HasPrefix(rest, "[") && strings.HasSuffix(rest, "]") {
			paths = append(paths, splitInlineYAMLList(rest[1:len(rest)-1])...)
		} else if rest != "" {
			paths = append(paths, stripYAMLScalar(rest))
		} else {
			for _, sub := range fm[idx+1:] {
				trimmed := strings.TrimSpace(sub)
				if trimmed == "" || strings.HasPrefix(trimmed, "#") {
					continue
				}
				if sub[0] != ' ' && sub[0] != '\t' {
					break
				}
				if m := blockListItemRE.FindStringSubmatch(sub); m != nil {
					if item := stripYAMLScalar(m[1]); item != "" {
						paths = append(paths, item)
					}
				}
			}
		}
	}
	return paths
}

// checkRules implements H5: every .claude/rules/**/*.md frontmatter paths:
// entry must match at least one tracked file.
func checkRules(env Env, findings *[]Finding) int {
	rulesRoot := joinPath(env.Root, ".claude/rules")
	if !isDir(env.FS, rulesRoot) {
		return 0
	}
	var relFiles []string
	var walk func(relDir string)
	walk = func(relDir string) {
		entries, err := env.FS.ReadDir(joinPath(env.Root, relDir))
		if err != nil {
			return
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		slices.Sort(names)
		for _, name := range names {
			childRel := relDir + "/" + name
			childAbs := joinPath(env.Root, childRel)
			if isDir(env.FS, childAbs) {
				walk(childRel)
			} else if strings.HasSuffix(name, ".md") {
				relFiles = append(relFiles, childRel)
			}
		}
	}
	walk(".claude/rules")
	slices.Sort(relFiles)

	for _, relRule := range relFiles {
		data, err := env.FS.ReadFile(joinPath(env.Root, relRule))
		if err != nil {
			continue
		}
		for _, pat := range ExtractFrontmatterPaths(string(data)) {
			if !matchesRuleGlob(pat, env.TrackedFiles) {
				*findings = append(*findings, Finding{
					ID:      "H5",
					Path:    relRule,
					Message: fmt.Sprintf("paths entry '%s' matches no tracked file", pat),
				})
			}
		}
	}
	return len(relFiles)
}

// checkRootInstructions implements H6 and root H7 checks for CLAUDE.md and
// AGENTS.md.
func checkRootInstructions(env Env, findings *[]Finding) string {
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		if !isFile(env.FS, joinPath(env.Root, name)) {
			*findings = append(*findings, Finding{
				ID:      "H6",
				Path:    name,
				Message: name + " does not exist",
			})
		}
	}

	claudePath := joinPath(env.Root, "CLAUDE.md")
	if isFile(env.FS, claudePath) {
		if data, err := env.FS.ReadFile(claudePath); err == nil {
			claudeText := string(data)
			if !claudeMDImportRE.MatchString(claudeText) {
				*findings = append(*findings, Finding{
					ID:      "H6",
					Path:    "CLAUDE.md",
					Message: "CLAUDE.md does not import AGENTS.md with an '@AGENTS.md' line",
				})
			}
			lineCount := len(splitLines(claudeText))
			if lineCount > MaxClaudeMDLines {
				*findings = append(*findings, Finding{
					ID:      "H7",
					Path:    "CLAUDE.md",
					Message: fmt.Sprintf("CLAUDE.md has %d lines (limit is %d)", lineCount, MaxClaudeMDLines),
				})
			}
		}
	}

	agentsText := ""
	agentsPath := joinPath(env.Root, "AGENTS.md")
	if info, err := env.FS.Stat(agentsPath); err == nil && !info.IsDir() {
		byteSize := info.Size()
		if byteSize > MaxRootAgentsMDBytes {
			*findings = append(*findings, Finding{
				ID:      "H7",
				Path:    "AGENTS.md",
				Message: fmt.Sprintf("AGENTS.md is %d bytes (limit is %d)", byteSize, MaxRootAgentsMDBytes),
			})
		}
		if data, err := env.FS.ReadFile(agentsPath); err == nil {
			agentsText = string(data)
			agentsLines := len(splitLines(agentsText))
			if agentsLines > MaxRootAgentsMDLines {
				*findings = append(*findings, Finding{
					ID:      "H7",
					Path:    "AGENTS.md",
					Message: fmt.Sprintf("AGENTS.md has %d lines (limit is %d)", agentsLines, MaxRootAgentsMDLines),
				})
			}
		}
	}
	return agentsText
}

func isNestedInstruction(rel, filename string) bool {
	parts := strings.Split(rel, "/")
	if len(parts) <= 1 || parts[len(parts)-1] != filename {
		return false
	}
	for _, part := range parts[:len(parts)-1] {
		if ignoredInstructionDirs[part] {
			return false
		}
	}
	return true
}

func instructionChainBytes(env Env, dirRel string) int64 {
	var total int64
	if info, err := env.FS.Stat(joinPath(env.Root, "AGENTS.md")); err == nil && !info.IsDir() {
		total += info.Size()
	}
	cur := env.Root
	for _, part := range strings.Split(dirRel, "/") {
		if part == "" || part == "." {
			continue
		}
		cur = joinPath(cur, part)
		if info, err := env.FS.Stat(joinPath(cur, "AGENTS.md")); err == nil && !info.IsDir() {
			total += info.Size()
		}
	}
	return total
}

// checkNestedInstructions implements nested H7 (chain byte limit) and H10
// (root table listing and sibling CLAUDE.md pairing).
func checkNestedInstructions(env Env, agentsText string, findings *[]Finding) int {
	var listedPaths []string
	listedSet := map[string]bool{}
	for _, m := range nestedAgentsRefRE.FindAllStringSubmatch(agentsText, -1) {
		ref := m[1]
		if !listedSet[ref] {
			listedSet[ref] = true
			listedPaths = append(listedPaths, ref)
		}
	}

	for _, listed := range listedPaths {
		hasParent := slices.Contains(strings.Split(listed, "/"), "..")
		if strings.HasPrefix(listed, "/") || hasParent || !isFile(env.FS, joinPath(env.Root, listed)) {
			*findings = append(*findings, Finding{
				ID:      "H10",
				Path:    "AGENTS.md",
				Message: fmt.Sprintf("lists '%s', which does not exist", listed),
			})
		}
	}

	repoFiles := slices.Clone(env.RepoFiles)
	slices.Sort(repoFiles)
	repoFiles = slices.Compact(repoFiles)

	var nestedAgents []string
	for _, relPath := range repoFiles {
		if isNestedInstruction(relPath, "AGENTS.md") && isFile(env.FS, joinPath(env.Root, relPath)) {
			nestedAgents = append(nestedAgents, relPath)
		}
	}

	for _, relPath := range nestedAgents {
		dirRel := path.Dir(relPath)
		chainBytes := instructionChainBytes(env, dirRel)
		if chainBytes > MaxAgentsMDBytes {
			*findings = append(*findings, Finding{
				ID:      "H7",
				Path:    relPath,
				Message: fmt.Sprintf("instruction chain down to %s is %d bytes (limit is %d)", dirRel, chainBytes, MaxAgentsMDBytes),
			})
		}
		if !listedSet[relPath] {
			*findings = append(*findings, Finding{
				ID:      "H10",
				Path:    relPath,
				Message: "nested AGENTS.md is not listed in the root AGENTS.md",
			})
		}
		siblingClaudeRel := dirRel + "/CLAUDE.md"
		siblingClaudeAbs := joinPath(env.Root, siblingClaudeRel)
		siblingOK := false
		if isFile(env.FS, siblingClaudeAbs) {
			if data, err := env.FS.ReadFile(siblingClaudeAbs); err == nil && claudeMDImportRE.MatchString(string(data)) {
				siblingOK = true
			}
		}
		if !siblingOK {
			*findings = append(*findings, Finding{
				ID:      "H10",
				Path:    siblingClaudeRel,
				Message: "does not exist or does not import the sibling AGENTS.md with an '@AGENTS.md' line",
			})
		}
	}

	for _, relPath := range repoFiles {
		if !isNestedInstruction(relPath, "CLAUDE.md") || !isFile(env.FS, joinPath(env.Root, relPath)) {
			continue
		}
		dirRel := path.Dir(relPath)
		if !isFile(env.FS, joinPath(env.Root, dirRel+"/AGENTS.md")) {
			*findings = append(*findings, Finding{
				ID:      "H10",
				Path:    relPath,
				Message: "nested CLAUDE.md has no sibling AGENTS.md, so other agents would not see these instructions",
			})
		}
	}

	return len(nestedAgents)
}

func isModelInvocableSkill(text string) bool {
	lines := splitLines(text)
	if len(lines) == 0 || strings.TrimSpace(strings.TrimPrefix(lines[0], "\ufeff")) != "---" {
		return true
	}
	endIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		return true
	}
	for _, line := range lines[1:endIdx] {
		if m := disableModelInvRE.FindStringSubmatch(line); m != nil {
			if strings.ToLower(stripYAMLScalar(m[1])) == "true" {
				return false
			}
		}
	}
	return true
}

func resolveSymlinks(fsys FS, raw string) (string, error) {
	cleaned := path.Clean(raw)
	if !strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("non-absolute path %q", raw)
	}
	splitParts := func(p string) []string {
		var out []string
		for _, seg := range strings.Split(p, "/") {
			if seg != "" {
				out = append(out, seg)
			}
		}
		return out
	}
	resolved := ""
	pending := splitParts(cleaned)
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
		candidate := resolved + "/" + seg
		info, err := fsys.Lstat(candidate)
		if err != nil {
			resolved = candidate
			continue
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			resolved = candidate
			continue
		}
		links++
		if links > 40 {
			return "", errors.New("too many symbolic links")
		}
		target, err := fsys.Readlink(candidate)
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(target, "/") {
			resolved = ""
		}
		pending = append(splitParts(target), pending...)
	}
	if resolved == "" {
		return "/", nil
	}
	return resolved, nil
}

// checkSkills implements H8: .agents/skills entries resolve to directories with
// SKILL.md, and every model-invocable .claude/skills/<name> is exposed there.
func checkSkills(env Env, findings *[]Finding) int {
	skillsDir := joinPath(env.Root, ".agents/skills")
	skillLinks := 0
	if isDir(env.FS, skillsDir) {
		entries, err := env.FS.ReadDir(skillsDir)
		if err == nil {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			slices.Sort(names)
			for _, name := range names {
				skillLinks++
				entryAbs := joinPath(skillsDir, name)
				if !isDir(env.FS, entryAbs) || !isFile(env.FS, joinPath(entryAbs, "SKILL.md")) {
					*findings = append(*findings, Finding{
						ID:      "H8",
						Path:    ".agents/skills/" + name,
						Message: "entry under .agents/skills does not resolve to a directory containing SKILL.md",
					})
				}
			}
		}
	}

	claudeSkillsDir := joinPath(env.Root, ".claude/skills")
	if isDir(env.FS, claudeSkillsDir) {
		entries, err := env.FS.ReadDir(claudeSkillsDir)
		if err == nil {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			slices.Sort(names)
			for _, name := range names {
				claudeSkillAbs := joinPath(claudeSkillsDir, name)
				if !isDir(env.FS, claudeSkillAbs) {
					continue
				}
				skillMD := joinPath(claudeSkillAbs, "SKILL.md")
				if !isFile(env.FS, skillMD) {
					*findings = append(*findings, Finding{
						ID:      "H8",
						Path:    ".claude/skills/" + name,
						Message: "directory under .claude/skills is missing SKILL.md",
					})
					continue
				}
				data, err := env.FS.ReadFile(skillMD)
				if err != nil {
					continue
				}
				if !isModelInvocableSkill(string(data)) {
					continue
				}
				agentEntryAbs := joinPath(skillsDir, name)
				if !pathExists(env.FS, agentEntryAbs) && !isSymlink(env.FS, agentEntryAbs) {
					*findings = append(*findings, Finding{
						ID:      "H8",
						Path:    ".claude/skills/" + name,
						Message: fmt.Sprintf("model-invocable skill '%s' is missing from .agents/skills/%s", name, name),
					})
				} else if isDir(env.FS, agentEntryAbs) && isFile(env.FS, joinPath(agentEntryAbs, "SKILL.md")) {
					agentTarget, errA := resolveSymlinks(env.FS, agentEntryAbs)
					claudeTarget, errC := resolveSymlinks(env.FS, claudeSkillAbs)
					if errA != nil || errC != nil || agentTarget != claudeTarget {
						*findings = append(*findings, Finding{
							ID:      "H8",
							Path:    ".agents/skills/" + name,
							Message: fmt.Sprintf("skill entry does not resolve to .claude/skills/%s", name),
						})
					}
				}
			}
		}
	}

	return skillLinks
}
