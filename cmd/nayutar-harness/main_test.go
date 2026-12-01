package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/internal/agentharness/agy"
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
	if reply, _ := hook("session-start", "/nonexistent", "", sys); !strings.Contains(reply, "agent_harness_selfcheck_FAILED: .agents/hooks.json is unreadable") {
		t.Errorf("missing hooks.json: reply = %s", reply)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"agy-hook"}, strings.NewReader(""), &stdout, &stderr, sys); code != 2 || stdout.Len() != 0 {
		t.Errorf("usage error: code = %d, stdout = %q", code, stdout.String())
	}
}
