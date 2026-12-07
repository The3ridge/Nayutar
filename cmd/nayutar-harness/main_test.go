package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/agy"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/claude"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/codex"
)

const repoHooks = "../../.agents/hooks.json"

func TestRepositoryWiresTheAgyGuards(t *testing.T) {
	data, err := osFS{}.ReadFile(repoHooks)
	if err != nil {
		t.Fatalf(".agents/hooks.json must exist: %v", err)
	}
	findings, handlers := agy.CheckWiring(data)
	for _, finding := range findings {
		t.Errorf(".agents/hooks.json: %s", finding)
	}
	if handlers != 4 {
		t.Errorf("harness handlers = %d, want 4", handlers)
	}
	for _, launcher := range []string{"../../" + agy.Launcher} {
		info, err := osFS{}.Stat(launcher)
		if err != nil || info.Mode()&0o111 == 0 {
			t.Errorf("%s must exist and be executable (err = %v)", launcher, err)
		}
	}
}

func hook(event, root, stdin string, sys system) (string, string) {
	var stderr bytes.Buffer
	reply := agyHook(event, root, strings.NewReader(stdin), &stderr, sys)
	return string(reply), stderr.String()
}

func TestAgyHookFailsClosed(t *testing.T) {
	sys := realSystem()
	edit := `{"cwd":"/nonexistent","toolCall":{"name":"write_file","args":{"Path":"notes.txt"}}}`
	denied := map[string][2]string{
		"unreadable JSON":       {"pre-edit", "{not json"},
		"empty stdin":           {"pre-shell", ""},
		"no toolCall":           {"pre-edit", `{"cwd":"/nonexistent"}`},
		"edit without a path":   {"pre-edit", `{"cwd":"/nonexistent","toolCall":{"name":"write_file","args":{"Content":"x"}}}`},
		"shell without command": {"pre-shell", `{"cwd":"/nonexistent","toolCall":{"name":"run_command","args":{}}}`},
		"unknown edit tool":     {"pre-edit", `{"cwd":"/nonexistent","toolCall":{"name":"patch_file","args":{"Path":"a"}}}`},
		"unknown shell tool":    {"pre-shell", `{"cwd":"/nonexistent","toolCall":{"name":"Bash","args":{"CommandLine":"ls"}}}`},
		"unknown subcommand":    {"pre-everything", edit},
	}
	for name, c := range denied {
		if reply, _ := hook(c[0], "/nonexistent", c[1], sys); !strings.HasPrefix(reply, `{"decision":"deny","reason":"BLOCKED: `) {
			t.Errorf("%s: reply = %s", name, reply)
		}
	}
	if reply, _ := hook("pre-edit", "", edit, sys); !strings.HasPrefix(reply, `{"decision":"deny"`) {
		t.Errorf("missing --root: reply = %s", reply)
	}
	if reply, _ := hook("pre-edit", "/nonexistent", edit, sys); reply != `{"decision":"ask"}`+"\n" {
		t.Errorf("harmless edit: reply = %s", reply)
	}
	if reply, _ := hook("pre-edit", "relative/root", edit, sys); !strings.HasPrefix(reply, `{"decision":"deny"`) {
		t.Errorf("relative --root: reply = %s", reply)
	}
	crashing := sys
	crashing.fs = nil
	if reply, _ := hook("pre-edit", "/nonexistent", edit, crashing); !strings.Contains(reply, `"decision":"deny"`) || !strings.Contains(reply, "crashed") {
		t.Errorf("a crash must deny: reply = %s", reply)
	}
	if reply, _ := hook("post-edit", "/nonexistent", edit, crashing); reply != "{}\n" {
		t.Errorf("a crash after an edit must still reply {}: reply = %q", reply)
	}
	for name, stdin := range map[string]string{"unreadable JSON": "{not json", "unknown tool": `{"cwd":"/x","toolCall":{"name":"run_command","args":{}}}`} {
		if reply, stderr := hook("post-edit", "/nonexistent", stdin, sys); reply != "{}\n" || stderr == "" {
			t.Errorf("post-edit with %s: reply = %q, stderr = %q", name, reply, stderr)
		}
	}
}

func TestSessionStartReportsTheWiring(t *testing.T) {
	sys := realSystem()
	if reply, _ := hook("session-start", "/nonexistent", "", sys); !strings.Contains(reply, "agent_harness_selfcheck_FAILED: ") {
		t.Errorf("missing repo: reply = %s", reply)
	}
	cwd, err := sys.getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := cwd[:strings.LastIndex(cwd, "/cmd/nayutar-harness")]
	wantOK := "agent_harness_selfcheck: OK (claude_hooks=4, codex_hooks=4, rules=1, codex_skills=3, nested_instructions=18, agy_hooks=4)"
	if reply, _ := hook("session-start", repoRoot, "", sys); !strings.Contains(reply, wantOK) {
		t.Errorf("real repo agy session-start: reply = %s, want %q", reply, wantOK)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"agy-hook"}, strings.NewReader(""), &stdout, &stderr, sys); code != 2 || stdout.Len() != 0 {
		t.Errorf("usage error: code = %d, stdout = %q", code, stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"claude-hook"}, strings.NewReader(""), &stdout, &stderr, sys); code != 2 || stdout.Len() != 0 {
		t.Errorf("claude usage error: code = %d, stdout = %q", code, stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"unknown-hook", "pre-edit"}, strings.NewReader(""), &stdout, &stderr, sys); code != 2 || stdout.Len() != 0 {
		t.Errorf("unknown hook usage error: code = %d, stdout = %q", code, stdout.String())
	}
}

func runHookMode(mode, event, root, stdin string, sys system) (int, string, string) {
	var stdout, stderr bytes.Buffer
	var code int
	switch mode {
	case "claude-hook":
		code = claudeHook(event, root, strings.NewReader(stdin), &stdout, &stderr, sys)
	case "codex-hook":
		code = codexHook(event, root, strings.NewReader(stdin), &stdout, &stderr, sys)
	default:
		panic("unexpected mode " + mode)
	}
	return code, stdout.String(), stderr.String()
}

func assertShellDenyJSON(t *testing.T, label, stdout string, wantSubstr string) string {
	t.Helper()
	var parsed map[string]any
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("%s: invalid JSON stdout %q: %v", label, stdout, err)
	}
	if len(parsed) != 1 {
		t.Errorf("%s: unexpected top-level keys in %q", label, stdout)
	}
	hso, ok := parsed["hookSpecificOutput"].(map[string]any)
	if !ok {
		t.Fatalf("%s: missing hookSpecificOutput in %q", label, stdout)
	}
	if len(hso) != 3 || hso["hookEventName"] != "PreToolUse" || hso["permissionDecision"] != "deny" {
		t.Errorf("%s: hookSpecificOutput = %v", label, hso)
	}
	reason, ok := hso["permissionDecisionReason"].(string)
	if !ok {
		t.Errorf("%s: missing string permissionDecisionReason in %v", label, hso)
	}
	if wantSubstr != "" && !strings.Contains(reason, wantSubstr) {
		t.Errorf("%s: reason = %q, want substring %q", label, reason, wantSubstr)
	}
	return reason
}

func assertShellDenyJSONExact(t *testing.T, label, stdout, wantReason string) {
	t.Helper()
	var parsed map[string]any
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("%s: invalid JSON stdout %q: %v", label, stdout, err)
	}
	want := map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "deny",
			"permissionDecisionReason": wantReason,
		},
	}
	if !reflect.DeepEqual(parsed, want) {
		t.Errorf("%s: reply = %v, want %v (raw %q)", label, parsed, want, stdout)
	}
}

func TestClaudeAndCodexHooksFailClosed(t *testing.T) {
	sys := realSystem()
	sys.getwd = func() (string, error) { return "/nonexistent", nil }

	for _, tc := range []struct {
		mode           string
		harmlessEdit   string
		harmlessShell  string
		unknownEdit    string
		unknownShell   string
		unreadableText string
	}{
		{
			mode:           "claude-hook",
			harmlessEdit:   `{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`,
			harmlessShell:  `{"tool_name":"Bash","tool_input":{"command":"git status"}}`,
			unknownEdit:    `{"tool_name":"apply_patch","tool_input":{"command":"*** Update File: notes.txt"}}`,
			unknownShell:   `{"tool_name":"shell","tool_input":{"command":"git status"}}`,
			unreadableText: claude.UnreadableShellReason,
		},
		{
			mode:           "codex-hook",
			harmlessEdit:   `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: notes.txt\n@@\n+x\n*** End Patch"}}`,
			harmlessShell:  `{"tool_name":"shell","tool_input":{"command":["git","status"]}}`,
			unknownEdit:    `{"tool_name":"MultiEdit","tool_input":{"file_path":"notes.txt","edits":[{"old_string":"a","new_string":"b"}]}}`,
			unknownShell:   `{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`,
			unreadableText: codex.UnreadableShellReason,
		},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			// Harmless calls print nothing and exit 0 (never return "allow").
			for _, pair := range [][2]string{{"pre-edit", tc.harmlessEdit}, {"pre-shell", tc.harmlessShell}, {"post-edit", tc.harmlessEdit}} {
				code, stdout, stderr := runHookMode(tc.mode, pair[0], "/nonexistent", pair[1], sys)
				if code != 0 || stdout != "" || stderr != "" {
					t.Errorf("harmless %s: code=%d stdout=%q stderr=%q", pair[0], code, stdout, stderr)
				}
			}

			// Unreadable payloads and missing fields fail closed.
			badEdit := map[string]string{
				"unreadable JSON":    "{not json",
				"empty stdin":        "",
				"invalid utf-8":      string([]byte{0xff, 0xfe}),
				"array":              "[]",
				"null":               "null",
				"no tool_name":       `{"tool_input":{"file_path":"a"}}`,
				"no tool_input":      `{"tool_name":"Write"}`,
				"no target path":     `{"tool_name":"Write","tool_input":{"content":"x"}}`,
				"unknown tool Read":  `{"tool_name":"Read","tool_input":{"file_path":"a"}}`,
				"other adapter edit": tc.unknownEdit,
			}
			for name, stdin := range badEdit {
				for _, ev := range []string{"pre-edit", "post-edit"} {
					code, stdout, stderr := runHookMode(tc.mode, ev, "/nonexistent", stdin, sys)
					if code != 2 || stdout != "" || strings.TrimSpace(stderr) == "" {
						t.Errorf("%s %s: code=%d stdout=%q stderr=%q", ev, name, code, stdout, stderr)
					}
				}
			}

			badShell := map[string]string{
				"unreadable JSON": "{not json",
				"empty stdin":     "",
				"invalid utf-8":   string([]byte{0xff, 0xfe}),
				"no tool_name":    `{"tool_input":{"command":"ls"}}`,
				"no tool_input":   `{"tool_name":"Bash"}`,
				"no command":      `{"tool_name":"Bash","tool_input":{}}`,
				"empty list":      `{"tool_name":"Bash","tool_input":{"command":[]}}`,
				"non-string elem": `{"tool_name":"Bash","tool_input":{"command":["ls",1]}}`,
				"numeric command": `{"tool_name":"Bash","tool_input":{"command":7}}`,
			}
			for name, stdin := range badShell {
				code, stdout, stderr := runHookMode(tc.mode, "pre-shell", "/nonexistent", stdin, sys)
				if code != 0 || stderr != "" {
					t.Errorf("pre-shell %s: code=%d stderr=%q", name, code, stderr)
				}
				assertShellDenyJSONExact(t, "pre-shell "+name, stdout, tc.unreadableText)
			}

			for name, stdin := range map[string]string{
				"Read":                `{"tool_name":"Read","tool_input":{"command":"ls"}}`,
				"other adapter shell": tc.unknownShell,
			} {
				code, stdout, stderr := runHookMode(tc.mode, "pre-shell", "/nonexistent", stdin, sys)
				if code != 0 || stderr != "" {
					t.Errorf("pre-shell unknown %s: code=%d stderr=%q", name, code, stderr)
				}
				assertShellDenyJSON(t, "pre-shell unknown "+name, stdout, "does not know the tool")
			}

			// Unknown subcommand fails closed.
			code, stdout, stderr := runHookMode(tc.mode, "pre-everything", "/nonexistent", tc.harmlessEdit, sys)
			if code != 2 || stdout != "" || !strings.Contains(stderr, "unknown "+tc.mode+" subcommand") {
				t.Errorf("unknown subcommand: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}

			// Missing or relative --root fails closed on all four events.
			for _, badRoot := range []string{"", "relative/root"} {
				code, stdout, stderr = runHookMode(tc.mode, "pre-edit", badRoot, tc.harmlessEdit, sys)
				if code != 2 || stdout != "" || stderr == "" {
					t.Errorf("bad root %q pre-edit: code=%d stdout=%q stderr=%q", badRoot, code, stdout, stderr)
				}
				code, stdout, stderr = runHookMode(tc.mode, "post-edit", badRoot, tc.harmlessEdit, sys)
				if code != 2 || stdout != "" || stderr == "" {
					t.Errorf("bad root %q post-edit: code=%d stdout=%q stderr=%q", badRoot, code, stdout, stderr)
				}
				code, stdout, stderr = runHookMode(tc.mode, "pre-shell", badRoot, tc.harmlessShell, sys)
				if code != 0 || stderr != "" {
					t.Errorf("bad root %q pre-shell: code=%d stderr=%q", badRoot, code, stderr)
				}
				assertShellDenyJSON(t, "bad root pre-shell", stdout, "--root")
				code, stdout, stderr = runHookMode(tc.mode, "session-start", badRoot, "", sys)
				if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "agent_harness_selfcheck_FAILED: ") {
					t.Errorf("bad root %q session-start: code=%d stdout=%q stderr=%q", badRoot, code, stdout, stderr)
				}
			}

			// getwd failure fails closed.
			badWd := sys
			badWd.getwd = func() (string, error) { return "", errors.New("deleted cwd") }
			code, stdout, stderr = runHookMode(tc.mode, "pre-edit", "/nonexistent", tc.harmlessEdit, badWd)
			if code != 2 || stdout != "" || stderr == "" {
				t.Errorf("bad getwd pre-edit: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			code, stdout, stderr = runHookMode(tc.mode, "pre-shell", "/nonexistent", tc.harmlessShell, badWd)
			if code != 0 || stderr != "" {
				t.Errorf("bad getwd pre-shell: code=%d stderr=%q", code, stderr)
			}
			assertShellDenyJSON(t, "bad getwd pre-shell", stdout, "working directory")

			// Panic recovery fails closed on all four events.
			crashing := sys
			crashing.fs = nil
			code, stdout, stderr = runHookMode(tc.mode, "pre-edit", "/nonexistent", tc.harmlessEdit, crashing)
			if code != 2 || stdout != "" || !strings.Contains(stderr, "crashed") {
				t.Errorf("crash pre-edit: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			code, stdout, stderr = runHookMode(tc.mode, "post-edit", "/nonexistent", tc.harmlessEdit, crashing)
			if code != 2 || stdout != "" || !strings.Contains(stderr, "crashed") {
				t.Errorf("crash post-edit: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			code, stdout, stderr = runHookMode(tc.mode, "pre-shell", "/nonexistent", tc.harmlessShell, crashing)
			if code != 0 || stderr != "" {
				t.Errorf("crash pre-shell: code=%d stderr=%q", code, stderr)
			}
			assertShellDenyJSON(t, "crash pre-shell", stdout, "crashed")
			code, stdout, stderr = runHookMode(tc.mode, "session-start", "/nonexistent", "", crashing)
			if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "agent_harness_selfcheck_FAILED: ") || !strings.Contains(stdout, "crashed") {
				t.Errorf("crash session-start: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}

			// session-start runs the full self-check and fails closed on a missing repo root.
			code, stdout, stderr = runHookMode(tc.mode, "session-start", "/nonexistent", "", sys)
			if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "agent_harness_selfcheck_FAILED: ") {
				t.Errorf("missing repo session-start: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			cwd, err := realSystem().getwd()
			if err != nil {
				t.Fatal(err)
			}
			repoRoot := cwd[:strings.LastIndex(cwd, "/cmd/nayutar-harness")]
			wantOK := "agent_harness_selfcheck: OK (claude_hooks=4, codex_hooks=4, rules=1, codex_skills=3, nested_instructions=18, agy_hooks=4)\n"
			code, stdout, stderr = runHookMode(tc.mode, "session-start", repoRoot, "", sys)
			if code != 0 || stderr != "" || stdout != wantOK {
				t.Errorf("real repo session-start: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}
}

func copyFileMode(t *testing.T, src, dst string, mode fs.FileMode) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(dst), err)
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

func copyLauncherTree(t *testing.T, repoRoot string) string {
	t.Helper()
	dst := t.TempDir()
	copyFileMode(t, filepath.Join(repoRoot, "go.mod"), filepath.Join(dst, "go.mod"), 0o644)
	copyFileMode(t, filepath.Join(repoRoot, "go.sum"), filepath.Join(dst, "go.sum"), 0o644)
	copyFileMode(t, filepath.Join(repoRoot, agy.Launcher), filepath.Join(dst, agy.Launcher), 0o755)

	copyNonTestGoDir := func(relDir string, recursive bool) {
		srcRoot := filepath.Join(repoRoot, relDir)
		err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if !recursive && p != srcRoot {
					return fs.SkipDir
				}
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(repoRoot, p)
			if err != nil {
				return err
			}
			copyFileMode(t, p, filepath.Join(dst, rel), 0o644)
			return nil
		})
		if err != nil {
			t.Fatalf("copy %s: %v", relDir, err)
		}
	}
	copyNonTestGoDir("core", false)
	copyNonTestGoDir("cmd/nayutar-harness", false)
	copyNonTestGoDir("internal/agentharness", true)
	return dst
}

func pathWithTools(t *testing.T, tools []string) string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range tools {
		target, err := exec.LookPath(tool)
		if err != nil {
			t.Fatalf("LookPath(%q): %v", tool, err)
		}
		if err := os.Symlink(target, filepath.Join(dir, tool)); err != nil {
			t.Fatalf("symlink %s: %v", tool, err)
		}
	}
	return dir
}

func pathWithoutGo(t *testing.T) string {
	t.Helper()
	return pathWithTools(t, []string{"sh", "dirname", "find", "mkdir", "mv", "rm"})
}

func pathWithoutFind(t *testing.T) string {
	t.Helper()
	return pathWithTools(t, []string{"sh", "dirname", "mkdir", "mv", "rm", "go"})
}

func replaceEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			out = append(out, prefix+value)
			replaced = true
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}

func TestLauncherFailsClosedForClaudeAndCodex(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("go must be on PATH to test launcher build failure: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Dir(filepath.Dir(wd))

	brokenRoot := copyLauncherTree(t, repoRoot)
	mainPath := filepath.Join(brokenRoot, "cmd/nayutar-harness/main.go")
	origMain, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, append(origMain, []byte("\nfunc broken(\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	noGoRoot := copyLauncherTree(t, repoRoot)
	noGoEnv := replaceEnv(os.Environ(), "PATH", pathWithoutGo(t))

	scenarios := []struct {
		name string
		root string
		env  []string
	}{
		{name: "broken_source", root: brokenRoot, env: os.Environ()},
		{name: "path_without_go", root: noGoRoot, env: noGoEnv},
	}

	modes := []struct {
		mode             string
		edit             string
		shell            string
		unreadableReason string
	}{
		{
			mode:             "claude-hook",
			edit:             `{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`,
			shell:            `{"tool_name":"Bash","tool_input":{"command":"git status"}}`,
			unreadableReason: claude.UnreadableShellReason,
		},
		{
			mode:             "codex-hook",
			edit:             `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: notes.txt\n@@\n+x\n*** End Patch"}}`,
			shell:            `{"tool_name":"shell","tool_input":{"command":["git","status"]}}`,
			unreadableReason: codex.UnreadableShellReason,
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			launcher := filepath.Join(sc.root, agy.Launcher)
			for _, m := range modes {
				events := []struct {
					name  string
					stdin string
				}{
					{name: "pre-edit", stdin: m.edit},
					{name: "pre-shell", stdin: m.shell},
					{name: "post-edit", stdin: m.edit},
					{name: "session-start", stdin: ""},
				}
				for _, ev := range events {
					t.Run(m.mode+"/"+ev.name, func(t *testing.T) {
						cmd := exec.Command(launcher, m.mode, ev.name)
						cmd.Dir = sc.root
						cmd.Env = sc.env
						cmd.Stdin = strings.NewReader(ev.stdin)
						var stdout, stderr bytes.Buffer
						cmd.Stdout, cmd.Stderr = &stdout, &stderr
						err := cmd.Run()
						if cmd.ProcessState == nil {
							t.Fatalf("launcher failed to start: %v", err)
						}
						code := cmd.ProcessState.ExitCode()
						outStr, errStr := stdout.String(), stderr.String()
						switch ev.name {
						case "pre-edit", "post-edit":
							if code != 2 || outStr != "" || !strings.Contains(errStr, "could not be built") {
								t.Errorf("%s %s: code=%d stdout=%q stderr=%q", m.mode, ev.name, code, outStr, errStr)
							}
						case "pre-shell":
							if code != 0 || !strings.Contains(errStr, "could not be built") {
								t.Errorf("%s pre-shell: code=%d stdout=%q stderr=%q", m.mode, code, outStr, errStr)
							}
							assertShellDenyJSONExact(t, sc.name+" "+m.mode+" pre-shell", outStr, m.unreadableReason)
						case "session-start":
							if code != 0 || !strings.HasPrefix(outStr, "agent_harness_selfcheck_FAILED: ") || !strings.Contains(outStr, "could not be built") {
								t.Errorf("%s session-start: code=%d stdout=%q stderr=%q", m.mode, code, outStr, errStr)
							}
						}
					})
				}
			}
			if _, err := os.Stat(filepath.Join(sc.root, "scripts/agent-harness/.bin/nayutar-harness")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("expected no built binary after failure, stat err = %v", err)
			}
		})
	}
}

func stampTreeMtimes(t *testing.T, root string, ts time.Time) {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	for i := len(paths) - 1; i >= 0; i-- {
		if err := os.Chtimes(paths[i], ts, ts); err != nil {
			t.Fatalf("chtimes %s: %v", paths[i], err)
		}
	}
}

func assertAgyDenyJSON(t *testing.T, label, stdout, wantSubstr string) {
	t.Helper()
	var parsed struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("%s: invalid JSON stdout %q: %v", label, stdout, err)
	}
	if parsed.Decision != "deny" || !strings.HasPrefix(parsed.Reason, "BLOCKED: ") || !strings.Contains(parsed.Reason, wantSubstr) {
		t.Errorf("%s: got %q, want deny with %q", label, stdout, wantSubstr)
	}
}

func assertAgySessionStartFailed(t *testing.T, label, stdout, wantSubstr string) {
	t.Helper()
	var parsed struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("%s: invalid JSON stdout %q: %v", label, stdout, err)
	}
	if len(parsed.InjectSteps) != 1 {
		t.Fatalf("%s: injectSteps = %d, want 1 (%q)", label, len(parsed.InjectSteps), stdout)
	}
	msg := parsed.InjectSteps[0].SystemMessage.SystemMessage
	if !strings.HasPrefix(msg, "agent_harness_selfcheck_FAILED: ") || !strings.Contains(msg, wantSubstr) {
		t.Errorf("%s: systemMessage = %q, want failure containing %q", label, msg, wantSubstr)
	}
}

func TestLauncherNeverFallsBackToStaleBinary(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("go must be on PATH to test launcher rebuilds: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Dir(filepath.Dir(wd))

	tOld := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	tBin := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	tNew := time.Date(2020, 1, 3, 0, 0, 0, 0, time.UTC)
	const binRel = "scripts/agent-harness/.bin/nayutar-harness"

	controlRoot := copyLauncherTree(t, repoRoot)
	builtBin := filepath.Join(controlRoot, binRel)
	initCmd := exec.Command(filepath.Join(controlRoot, agy.Launcher), "claude-hook", "pre-edit")
	initCmd.Dir = controlRoot
	initCmd.Stdin = strings.NewReader(`{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`)
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("initial launcher build failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(builtBin); err != nil {
		t.Fatalf("initial launcher build did not produce %s: %v", builtBin, err)
	}

	stampTreeMtimes(t, controlRoot, tOld)
	if err := os.Chtimes(builtBin, tBin, tBin); err != nil {
		t.Fatal(err)
	}

	deletedCoreRoot := copyLauncherTree(t, repoRoot)
	deletedCoreBin := filepath.Join(deletedCoreRoot, binRel)
	copyFileMode(t, builtBin, deletedCoreBin, 0o755)
	stampTreeMtimes(t, deletedCoreRoot, tOld)
	if err := os.Chtimes(deletedCoreBin, tBin, tBin); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(deletedCoreRoot, "core/theoremguard.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(deletedCoreRoot, "core"), tNew, tNew); err != nil {
		t.Fatal(err)
	}

	noFindRoot := copyLauncherTree(t, repoRoot)
	noFindBin := filepath.Join(noFindRoot, binRel)
	copyFileMode(t, builtBin, noFindBin, 0o755)
	stampTreeMtimes(t, noFindRoot, tOld)
	if err := os.Chtimes(noFindBin, tBin, tBin); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(noFindRoot, "cmd/nayutar-harness/main.go")
	origMain, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, append(origMain, []byte("\nfunc broken(\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(mainPath, tNew, tNew); err != nil {
		t.Fatal(err)
	}
	noFindEnv := replaceEnv(os.Environ(), "PATH", pathWithoutFind(t))

	modes := []struct {
		mode             string
		edit             string
		shell            string
		unreadableReason string
	}{
		{
			mode:             "claude-hook",
			edit:             `{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`,
			shell:            `{"tool_name":"Bash","tool_input":{"command":"git status"}}`,
			unreadableReason: claude.UnreadableShellReason,
		},
		{
			mode:             "codex-hook",
			edit:             `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: notes.txt\n@@\n+x\n*** End Patch"}}`,
			shell:            `{"tool_name":"shell","tool_input":{"command":["git","status"]}}`,
			unreadableReason: codex.UnreadableShellReason,
		},
		{
			mode:  "agy-hook",
			edit:  `{"cwd":"/nonexistent","toolCall":{"name":"write_file","args":{"Path":"notes.txt"}}}`,
			shell: `{"cwd":"/nonexistent","toolCall":{"name":"run_command","args":{"CommandLine":"git status"}}}`,
		},
	}

	failScenarios := []struct {
		name string
		root string
		env  []string
	}{
		{name: "deleted_core_file", root: deletedCoreRoot, env: os.Environ()},
		{name: "path_without_find_broken_source", root: noFindRoot, env: noFindEnv},
	}

	for _, sc := range failScenarios {
		t.Run(sc.name, func(t *testing.T) {
			launcher := filepath.Join(sc.root, agy.Launcher)
			for _, m := range modes {
				events := []struct {
					name  string
					stdin string
				}{
					{name: "pre-edit", stdin: m.edit},
					{name: "pre-shell", stdin: m.shell},
					{name: "post-edit", stdin: m.edit},
					{name: "session-start", stdin: ""},
				}
				for _, ev := range events {
					t.Run(m.mode+"/"+ev.name, func(t *testing.T) {
						cmd := exec.Command(launcher, m.mode, ev.name)
						cmd.Dir = sc.root
						cmd.Env = sc.env
						cmd.Stdin = strings.NewReader(ev.stdin)
						var stdout, stderr bytes.Buffer
						cmd.Stdout, cmd.Stderr = &stdout, &stderr
						err := cmd.Run()
						if cmd.ProcessState == nil {
							t.Fatalf("launcher failed to start: %v", err)
						}
						code := cmd.ProcessState.ExitCode()
						outStr, errStr := stdout.String(), stderr.String()
						if m.mode == "agy-hook" {
							if code != 0 || !strings.Contains(errStr, "could not be built") {
								t.Errorf("agy-hook %s: code=%d stdout=%q stderr=%q", ev.name, code, outStr, errStr)
							}
							switch ev.name {
							case "pre-edit", "pre-shell":
								assertAgyDenyJSON(t, sc.name+" agy-hook "+ev.name, outStr, "could not be built")
							case "post-edit":
								if outStr != "{}\n" {
									t.Errorf("agy-hook post-edit: stdout=%q, want {}\n", outStr)
								}
							case "session-start":
								assertAgySessionStartFailed(t, sc.name+" agy-hook session-start", outStr, "could not be built")
							}
							return
						}
						switch ev.name {
						case "pre-edit", "post-edit":
							if code != 2 || outStr != "" || !strings.Contains(errStr, "could not be built") {
								t.Errorf("%s %s: code=%d stdout=%q stderr=%q", m.mode, ev.name, code, outStr, errStr)
							}
						case "pre-shell":
							if code != 0 || !strings.Contains(errStr, "could not be built") {
								t.Errorf("%s pre-shell: code=%d stdout=%q stderr=%q", m.mode, code, outStr, errStr)
							}
							assertShellDenyJSONExact(t, sc.name+" "+m.mode+" pre-shell", outStr, m.unreadableReason)
						case "session-start":
							if code != 0 || !strings.HasPrefix(outStr, "agent_harness_selfcheck_FAILED: ") ||
								!strings.Contains(outStr, "could not be built") || !strings.Contains(errStr, "could not be built") {
								t.Errorf("%s session-start: code=%d stdout=%q stderr=%q", m.mode, code, outStr, errStr)
							}
						}
					})
				}
			}
		})
	}

	t.Run("control_untouched_reuses_binary", func(t *testing.T) {
		launcher := filepath.Join(controlRoot, agy.Launcher)
		for _, m := range modes {
			t.Run(m.mode+"/pre-edit", func(t *testing.T) {
				cmd := exec.Command(launcher, m.mode, "pre-edit")
				cmd.Dir = controlRoot
				cmd.Stdin = strings.NewReader(m.edit)
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if cmd.ProcessState == nil {
					t.Fatalf("launcher failed to start: %v", err)
				}
				code := cmd.ProcessState.ExitCode()
				outStr, errStr := stdout.String(), stderr.String()
				if m.mode == "agy-hook" {
					if code != 0 || outStr != `{"decision":"ask"}`+"\n" || errStr != "" {
						t.Errorf("agy-hook control pre-edit: code=%d stdout=%q stderr=%q", code, outStr, errStr)
					}
				} else if code != 0 || outStr != "" || errStr != "" {
					t.Errorf("%s control pre-edit: code=%d stdout=%q stderr=%q", m.mode, code, outStr, errStr)
				}
			})
		}
		info, err := os.Stat(builtBin)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(tBin) {
			t.Errorf("untouched tree rebuilt binary: mtime = %v, want %v", info.ModTime(), tBin)
		}
	})

	t.Run("core_subdir_change_reuses_binary", func(t *testing.T) {
		subDir := filepath.Join(controlRoot, "core", "sub")
		subFile := filepath.Join(subDir, "ignored.go")
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(subFile, []byte("package sub\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(controlRoot, "core"), tOld, tOld); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(subDir, tNew, tNew); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(subFile, tNew, tNew); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(filepath.Join(controlRoot, agy.Launcher), "claude-hook", "pre-edit")
		cmd.Dir = controlRoot
		cmd.Stdin = strings.NewReader(modes[0].edit)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("claude-hook pre-edit with newer core subdir failed: %v (stderr=%q)", err, stderr.String())
		}
		info, err := os.Stat(builtBin)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(tBin) {
			t.Errorf("newer core subdir triggered rebuild: mtime = %v, want %v", info.ModTime(), tBin)
		}
	})
}

func TestMultiTargetEditChecksEveryTarget(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"ok.lkal", "ok2.lkal", "bad.lkal"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("a: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sys := realSystem()
	sys.getwd = func() (string, error) { return root, nil }
	sys.run = func(_, name string, args ...string) (string, string, int, bool) {
		if name == "lkal" && len(args) >= 2 && args[0] == "check" && strings.HasSuffix(args[len(args)-1], "bad.lkal") {
			return "", "bad.lkal: syntax error", 1, true
		}
		return "", "", 0, true
	}

	multiEdit := func(paths ...string) string {
		edits := make([]map[string]any, len(paths))
		for i, p := range paths {
			edits[i] = map[string]any{"file_path": p, "old_string": "a", "new_string": "b"}
		}
		return marshalPayload(t, map[string]any{
			"tool_name":  "MultiEdit",
			"tool_input": map[string]any{"edits": edits},
		})
	}
	codexPatch := func(asList bool, patch string) string {
		var cmd any = patch
		if asList {
			cmd = []string{"apply_patch", patch}
		}
		return marshalPayload(t, map[string]any{
			"tool_name":  "apply_patch",
			"tool_input": map[string]any{"command": cmd},
		})
	}

	type editCase struct {
		name       string
		mode       string
		event      string
		payload    string
		wantCode   int
		wantSubstr string
	}

	preEditPatches := []struct {
		name  string
		patch string
	}{
		{
			name:  "allowed_then_add_protected",
			patch: "*** Begin Patch\n*** Update File: notes.txt\n@@\n+ok\n*** Add File: .env\n+SECRET=1\n*** End Patch",
		},
		{
			name:  "allowed_then_update_protected",
			patch: "*** Begin Patch\n*** Add File: notes.txt\n+ok\n*** Update File: .env\n@@\n+SECRET=1\n*** End Patch",
		},
		{
			name:  "allowed_then_delete_protected",
			patch: "*** Begin Patch\n*** Update File: notes.txt\n@@\n+ok\n*** Delete File: .env\n*** End Patch",
		},
		{
			name:  "allowed_then_move_to_protected",
			patch: "*** Begin Patch\n*** Update File: notes.txt\n*** Move to: .env\n@@\n+ok\n*** End Patch",
		},
		{
			name:  "add_protected_then_allowed",
			patch: "*** Begin Patch\n*** Add File: .env\n+SECRET=1\n*** Update File: notes.txt\n@@\n+ok\n*** End Patch",
		},
		{
			name:  "update_protected_then_allowed",
			patch: "*** Begin Patch\n*** Update File: .env\n@@\n+SECRET=1\n*** Add File: notes.txt\n+ok\n*** End Patch",
		},
		{
			name:  "delete_protected_then_allowed",
			patch: "*** Begin Patch\n*** Delete File: .env\n*** Update File: notes.txt\n@@\n+ok\n*** End Patch",
		},
		{
			name:  "move_from_protected_to_allowed",
			patch: "*** Begin Patch\n*** Update File: .env\n*** Move to: notes.txt\n@@\n+ok\n*** End Patch",
		},
	}

	cases := []editCase{
		{
			name:       "claude/pre-edit/MultiEdit/allowed_then_protected",
			mode:       "claude-hook",
			event:      "pre-edit",
			payload:    multiEdit("notes.txt", ".env"),
			wantCode:   2,
			wantSubstr: ".env",
		},
		{
			name:  "claude/pre-edit/MultiEdit/top_allowed_then_edit_protected",
			mode:  "claude-hook",
			event: "pre-edit",
			payload: marshalPayload(t, map[string]any{
				"tool_name": "MultiEdit",
				"tool_input": map[string]any{
					"file_path": "notes.txt",
					"edits": []map[string]any{
						{"old_string": "a", "new_string": "b"},
						{"file_path": ".env", "old_string": "c", "new_string": "d"},
					},
				},
			}),
			wantCode:   2,
			wantSubstr: ".env",
		},
		{
			name:       "claude/pre-edit/MultiEdit/protected_then_allowed",
			mode:       "claude-hook",
			event:      "pre-edit",
			payload:    multiEdit(".env", "notes.txt"),
			wantCode:   2,
			wantSubstr: ".env",
		},
		{
			name:     "claude/pre-edit/MultiEdit/all_allowed",
			mode:     "claude-hook",
			event:    "pre-edit",
			payload:  multiEdit("notes.txt", "other.txt"),
			wantCode: 0,
		},
		{
			name:       "claude/post-edit/MultiEdit/ok_then_bad",
			mode:       "claude-hook",
			event:      "post-edit",
			payload:    multiEdit("ok.lkal", "bad.lkal"),
			wantCode:   2,
			wantSubstr: "bad.lkal: syntax error",
		},
		{
			name:       "claude/post-edit/MultiEdit/bad_then_ok",
			mode:       "claude-hook",
			event:      "post-edit",
			payload:    multiEdit("bad.lkal", "ok.lkal"),
			wantCode:   2,
			wantSubstr: "bad.lkal: syntax error",
		},
		{
			name:     "claude/post-edit/MultiEdit/all_ok",
			mode:     "claude-hook",
			event:    "post-edit",
			payload:  multiEdit("ok.lkal", "ok2.lkal"),
			wantCode: 0,
		},
	}

	allAllowedPatch := "*** Begin Patch\n*** Update File: notes.txt\n*** Move to: moved.txt\n@@\n+ok\n*** Add File: added.txt\n+ok\n*** Delete File: deleted.txt\n*** End Patch"
	postEditOkThenBad := "*** Begin Patch\n*** Update File: ok.lkal\n@@\n+a: 1\n*** Update File: bad.lkal\n@@\n+a: 1\n*** End Patch"
	postEditBadThenOk := "*** Begin Patch\n*** Update File: bad.lkal\n@@\n+a: 1\n*** Update File: ok.lkal\n@@\n+a: 1\n*** End Patch"
	postEditAllOk := "*** Begin Patch\n*** Update File: ok.lkal\n@@\n+a: 1\n*** Update File: ok2.lkal\n@@\n+a: 1\n*** End Patch"

	for _, form := range []struct {
		label  string
		asList bool
	}{
		{"string", false},
		{"list", true},
	} {
		for _, p := range preEditPatches {
			cases = append(cases, editCase{
				name:       "codex/pre-edit/apply_patch/" + form.label + "/" + p.name,
				mode:       "codex-hook",
				event:      "pre-edit",
				payload:    codexPatch(form.asList, p.patch),
				wantCode:   2,
				wantSubstr: ".env",
			})
		}
		cases = append(cases,
			editCase{
				name:     "codex/pre-edit/apply_patch/" + form.label + "/all_allowed",
				mode:     "codex-hook",
				event:    "pre-edit",
				payload:  codexPatch(form.asList, allAllowedPatch),
				wantCode: 0,
			},
			editCase{
				name:       "codex/post-edit/apply_patch/" + form.label + "/ok_then_bad",
				mode:       "codex-hook",
				event:      "post-edit",
				payload:    codexPatch(form.asList, postEditOkThenBad),
				wantCode:   2,
				wantSubstr: "bad.lkal: syntax error",
			},
			editCase{
				name:       "codex/post-edit/apply_patch/" + form.label + "/bad_then_ok",
				mode:       "codex-hook",
				event:      "post-edit",
				payload:    codexPatch(form.asList, postEditBadThenOk),
				wantCode:   2,
				wantSubstr: "bad.lkal: syntax error",
			},
			editCase{
				name:     "codex/post-edit/apply_patch/" + form.label + "/all_ok",
				mode:     "codex-hook",
				event:    "post-edit",
				payload:  codexPatch(form.asList, postEditAllOk),
				wantCode: 0,
			},
		)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runHookMode(tc.mode, tc.event, root, tc.payload, sys)
			if code != tc.wantCode || stdout != "" {
				t.Fatalf("code=%d (want %d) stdout=%q stderr=%q", code, tc.wantCode, stdout, stderr)
			}
			if tc.wantCode == 0 {
				if stderr != "" {
					t.Errorf("unexpected stderr=%q", stderr)
				}
				return
			}
			if !strings.Contains(stderr, tc.wantSubstr) {
				t.Errorf("stderr=%q, want substring %q", stderr, tc.wantSubstr)
			}
		})
	}
}

func liveRepoClosure(t *testing.T) (string, []string, int) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Dir(filepath.Dir(wd))
	models, err := core.ProtectedModelClosure(repoRoot)
	if err != nil {
		t.Fatalf("ProtectedModelClosure(%q) error = %v", repoRoot, err)
	}
	if len(models) == 0 {
		t.Fatal("ProtectedModelClosure returned empty closure")
	}
	if !slices.Contains(models, "spec/Nayutar/Esr.lean") {
		t.Fatalf("ProtectedModelClosure(%q) = %v, missing spec/Nayutar/Esr.lean", repoRoot, models)
	}
	productCount := 0
	for _, rel := range models {
		if !strings.HasPrefix(rel, "spec/Nayutar/Fixture/") {
			productCount++
		}
	}
	if productCount == 0 {
		t.Fatalf("ProtectedModelClosure(%q) = %v, want at least one model outside spec/Nayutar/Fixture/", repoRoot, models)
	}
	return repoRoot, models, productCount
}

func marshalPayload(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return string(raw)
}

func TestLiveRepoClosureEditGuard(t *testing.T) {
	repoRoot, models, productCount := liveRepoClosure(t)
	sys := realSystem()
	sys.getwd = func() (string, error) { return repoRoot, nil }

	for _, rel := range models {
		claudeEdit := marshalPayload(t, map[string]any{
			"tool_name":  "Edit",
			"tool_input": map[string]any{"file_path": rel},
		})
		code, stdout, stderr := runHookMode("claude-hook", "pre-edit", repoRoot, claudeEdit, sys)
		if code != 2 || stdout != "" ||
			!strings.Contains(stderr, "determine what the protected theorem statements mean") ||
			!strings.Contains(stderr, "belongs to the user") {
			t.Errorf("claude Edit %s: code=%d stdout=%q stderr=%q", rel, code, stdout, stderr)
		}

		codexPatch := marshalPayload(t, map[string]any{
			"tool_name": "apply_patch",
			"tool_input": map[string]any{
				"command": "*** Begin Patch\n*** Update File: " + rel + "\n@@\n+x\n*** End Patch",
			},
		})
		code, stdout, stderr = runHookMode("codex-hook", "pre-edit", repoRoot, codexPatch, sys)
		if code != 2 || stdout != "" ||
			!strings.Contains(stderr, "determine what the protected theorem statements mean") ||
			!strings.Contains(stderr, "belongs to the user") {
			t.Errorf("codex apply_patch %s: code=%d stdout=%q stderr=%q", rel, code, stdout, stderr)
		}

		worktreeEdit := marshalPayload(t, map[string]any{
			"tool_name":  "Edit",
			"tool_input": map[string]any{"file_path": "/x/.claude/worktrees/w/" + rel},
		})
		code, stdout, stderr = runHookMode("claude-hook", "pre-edit", repoRoot, worktreeEdit, sys)
		if code != 2 || stdout != "" ||
			!strings.Contains(stderr, "determine what the protected theorem statements mean") ||
			!strings.Contains(stderr, "belongs to the user") {
			t.Errorf("worktree Edit %s: code=%d stdout=%q stderr=%q", rel, code, stdout, stderr)
		}
	}
	t.Logf("exercised %d closure models (%d outside Fixture/) across 3 edit forms", len(models), productCount)
}

func TestLiveRepoClosureShellGuard(t *testing.T) {
	repoRoot, models, productCount := liveRepoClosure(t)
	sys := realSystem()
	sys.getwd = func() (string, error) { return repoRoot, nil }

	for _, rel := range models {
		modelName := strings.TrimPrefix(rel, "spec/Nayutar/")
		forms := []struct {
			label string
			cmd   string
		}{
			{"redirect", fmt.Sprintf("echo x > %s", rel)},
			{"$VAR redirect", fmt.Sprintf(`echo x > "$PWD/%s"`, rel)},
			{"${VAR} cp", fmt.Sprintf("cp /tmp/x ${REPO}/%s", rel)},
			{"python -c", fmt.Sprintf(`python3 -c 'open("%s", "w").write("x")'`, rel)},
			{"python heredoc", fmt.Sprintf("python3 <<'PY'\nfrom pathlib import Path\nPath('%s').write_text('x')\nPY\n", rel)},
			{"cd spec", fmt.Sprintf("(cd spec && echo x > Nayutar/%s)", modelName)},
			{"cd spec/Nayutar", fmt.Sprintf("(cd spec/Nayutar && sed -i 's/a/b/' %s)", modelName)},
		}
		for _, form := range forms {
			adapters := []struct {
				name    string
				mode    string
				payload string
			}{
				{
					name: "claude Bash",
					mode: "claude-hook",
					payload: marshalPayload(t, map[string]any{
						"tool_name":  "Bash",
						"tool_input": map[string]any{"command": form.cmd},
					}),
				},
				{
					name: "codex Bash",
					mode: "codex-hook",
					payload: marshalPayload(t, map[string]any{
						"tool_name":  "Bash",
						"tool_input": map[string]any{"command": form.cmd},
					}),
				},
				{
					name: "codex shell",
					mode: "codex-hook",
					payload: marshalPayload(t, map[string]any{
						"tool_name":  "shell",
						"tool_input": map[string]any{"command": []string{"bash", "-lc", form.cmd}},
					}),
				},
			}
			for _, ad := range adapters {
				label := fmt.Sprintf("%s %s on %s", ad.name, form.label, rel)
				code, stdout, stderr := runHookMode(ad.mode, "pre-shell", repoRoot, ad.payload, sys)
				if code != 0 || stderr != "" {
					t.Errorf("%s: code=%d stderr=%q", label, code, stderr)
					continue
				}
				reason := assertShellDenyJSON(t, label, stdout, "")
				if !strings.Contains(strings.ToLower(reason), "protected") {
					t.Errorf("%s: reason = %q, want substring %q", label, reason, "protected")
				}
			}
		}
	}
	t.Logf("exercised %d closure models (%d outside Fixture/) across 7 shell forms x 3 adapters", len(models), productCount)
}

func TestInvalidUTF8StatementsFailsClosed(t *testing.T) {
	root := t.TempDir()
	nayutarDir := filepath.Join(root, "spec", "Nayutar")
	if err := os.MkdirAll(nayutarDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "spec", "comparator.json"),
		[]byte(`{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":[]}`),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "spec", "lakefile.toml"), []byte("name = \"nayutar\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nayutarDir, "Statements.lean"), []byte{0xff, 0xfe, 0xfd}, 0o644); err != nil {
		t.Fatal(err)
	}
	draftPath := filepath.Join(nayutarDir, "Draft.lean")
	if err := os.WriteFile(draftPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	sys := realSystem()
	sys.getwd = func() (string, error) { return root, nil }

	for _, tc := range []struct {
		name    string
		mode    string
		payload string
	}{
		{
			name: "claude Edit abs",
			mode: "claude-hook",
			payload: marshalPayload(t, map[string]any{
				"tool_name":  "Edit",
				"tool_input": map[string]any{"file_path": draftPath},
			}),
		},
		{
			name: "codex apply_patch rel",
			mode: "codex-hook",
			payload: marshalPayload(t, map[string]any{
				"tool_name": "apply_patch",
				"tool_input": map[string]any{
					"command": "*** Begin Patch\n*** Update File: spec/Nayutar/Draft.lean\n@@\n+x\n*** End Patch",
				},
			}),
		},
	} {
		code, stdout, stderr := runHookMode(tc.mode, "pre-edit", root, tc.payload, sys)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "fails closed") || !strings.Contains(stderr, "invalid UTF-8") {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", tc.name, code, stdout, stderr)
		}
	}

	proofEdit := marshalPayload(t, map[string]any{
		"tool_name":  "Edit",
		"tool_input": map[string]any{"file_path": "spec/Nayutar/Proofs/DraftProof.lean"},
	})
	if code, stdout, stderr := runHookMode("claude-hook", "pre-edit", root, proofEdit, sys); code != 0 || stdout != "" || stderr != "" {
		t.Errorf("Proofs edit should stay allowed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
