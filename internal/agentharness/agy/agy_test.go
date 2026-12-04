package agy

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func payload(t *testing.T, tool string, args map[string]any, extra map[string]any) []byte {
	t.Helper()
	p := map[string]any{"cwd": "/repo", "workspacePaths": []string{"/repo", "/other"}, "hookEventName": "PreToolUse"}
	if tool != "" {
		p["toolCall"] = map[string]any{"id": "t", "name": tool, "args": args}
	}
	for k, v := range extra {
		if v == nil {
			delete(p, k)
		} else {
			p[k] = v
		}
	}
	out, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParseCallRejectsUnreadablePayloads(t *testing.T) {
	noDirs := map[string]any{"cwd": nil, "workspacePaths": nil}
	cases := map[string][]byte{
		"not json":         []byte("{not json"),
		"invalid utf-8":    []byte{0xff, 0xfe},
		"not an object":    []byte("[]"),
		"null":             []byte("null"),
		"no toolCall":      payload(t, "", nil, nil),
		"toolCall string":  payload(t, "", nil, map[string]any{"toolCall": "x"}),
		"no tool name":     payload(t, "", nil, map[string]any{"toolCall": map[string]any{"args": map[string]any{}}}),
		"blank tool name":  payload(t, " ", map[string]any{}, nil),
		"no args":          payload(t, "", nil, map[string]any{"toolCall": map[string]any{"name": "write_file"}}),
		"args not object":  payload(t, "", nil, map[string]any{"toolCall": map[string]any{"name": "write_file", "args": "x"}}),
		"no directories":   payload(t, "write_file", map[string]any{"Path": "a"}, noDirs),
		"relative cwd":     payload(t, "write_file", map[string]any{"Path": "a"}, map[string]any{"cwd": "repo"}),
		"cwd not a string": payload(t, "write_file", map[string]any{"Path": "a"}, map[string]any{"cwd": 3}),
	}
	for name, raw := range cases {
		if _, err := ParseCall(raw); err == nil {
			t.Errorf("%s: ParseCall accepted %s", name, raw)
		}
	}
}

func TestParseCallSurrogateEscapes(t *testing.T) {
	rejected := map[string]string{
		"lone high":                        `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\ud800.md"}}}`,
		"lone high upper bound":            `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\uDBFF.md"}}}`,
		"lone high before bmp escape":      `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\ud800\u0041.md"}}}`,
		"lone high before escaped slash":   `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\ud83d\\ude00.md"}}}`,
		"lone high before valid pair":      `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\ud800\ud83d\ude00.md"}}}`,
		"lone low":                         `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\udcff.md"}}}`,
		"lone low lower bound":             `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\uDC00.md"}}}`,
		"valid pair then lone low":         `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\ud83d\ude00\udc00.md"}}}`,
		"reversed pair":                    `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\ude00\ud83d.md"}}}`,
		"escaped backslash then lone high": `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\\\ud800.md"}}}`,
		"nested edits file_path lone high": `{"cwd":"/repo","toolCall":{"name":"edit_file","args":{"Path":"README.md","edits":[{"file_path":"README\ud800.md"}]}}}`,
	}
	for name, raw := range rejected {
		if _, err := ParseCall([]byte(raw)); err == nil {
			t.Errorf("%s: ParseCall accepted %s", name, raw)
		}
	}

	accepted := []struct {
		name     string
		raw      string
		wantPath string
	}{
		{
			name:     "valid surrogate pair",
			raw:      `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\uD83D\uDE00.md"}}}`,
			wantPath: "README😀.md",
		},
		{
			name:     "valid lowercase surrogate pair",
			raw:      `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\ud800\udc00.md"}}}`,
			wantPath: "README\U00010000.md",
		},
		{
			name:     "escaped backslash before ud800",
			raw:      `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\\ud800.md"}}}`,
			wantPath: `README\ud800.md`,
		},
		{
			name:     "double escaped backslash before udcff",
			raw:      `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\\\\udcff.md"}}}`,
			wantPath: `README\\udcff.md`,
		},
		{
			name:     "non-surrogate boundary escapes",
			raw:      `{"cwd":"/repo","toolCall":{"name":"write_file","args":{"Path":"README\ud7ff\ue000.md"}}}`,
			wantPath: "README\uD7FF\uE000.md",
		},
	}
	for _, tc := range accepted {
		call, err := ParseCall([]byte(tc.raw))
		if err != nil {
			t.Fatalf("%s: ParseCall rejected %s: %v", tc.name, tc.raw, err)
		}
		targets, err := call.EditTargets()
		if err != nil || !slices.Equal(targets, []string{tc.wantPath}) {
			t.Errorf("%s: EditTargets = %v (err %v), want [%q]", tc.name, targets, err, tc.wantPath)
		}
	}
}

func TestParseCallCollectsDirectories(t *testing.T) {
	call, err := ParseCall(payload(t, "run_command", map[string]any{"CommandLine": "ls"}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/repo", "/other"}; !slices.Equal(call.Dirs, want) {
		t.Errorf("Dirs = %v, want %v", call.Dirs, want)
	}
	call, err = ParseCall(payload(t, "run_command", map[string]any{"CommandLine": "ls"}, map[string]any{"cwd": nil}))
	if err != nil || call.Dirs[0] != "/repo" {
		t.Errorf("workspace fallback: Dirs = %v, err = %v", call.Dirs, err)
	}
}

func TestEditTargets(t *testing.T) {
	keys := map[string]string{
		"write_file": "Path", "edit_file": "Path", "write_to_file": "TargetFile",
		"replace_file_content": "TargetFile", "multi_replace_file_content": "TargetFile",
	}
	if len(keys) != len(EditTools) {
		t.Fatalf("test covers %d tools, EditTools has %d", len(keys), len(EditTools))
	}
	for tool, key := range keys {
		got, err := Call{Tool: tool, Args: map[string]any{key: " a/b.txt ", "Content": "x"}}.EditTargets()
		if err != nil || !slices.Equal(got, []string{"a/b.txt"}) {
			t.Errorf("%s: targets = %v, err = %v", tool, got, err)
		}
		for name, args := range map[string]map[string]any{
			"no path":         {"Content": "x"},
			"blank path":      {key: "  "},
			"non-string path": {key: 7},
			"one bad key":     {"Path": "a", "AbsolutePath": nil},
		} {
			if got, err := (Call{Tool: tool, Args: args}).EditTargets(); err == nil {
				t.Errorf("%s with %s: accepted, targets = %v", tool, name, got)
			}
		}
	}
	got, err := Call{Tool: "write_file", Args: map[string]any{"Path": "a", "TargetFile": "b", "AbsolutePath": "a"}}.EditTargets()
	if err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("every path key is a target: got %v, err = %v", got, err)
	}
	for _, tool := range []string{"run_command", "view_file", "Write", "apply_patch"} {
		if _, err := (Call{Tool: tool, Args: map[string]any{"Path": "a"}}).EditTargets(); err == nil {
			t.Errorf("the edit guard accepted the unknown tool %s", tool)
		}
	}
}

func TestCommand(t *testing.T) {
	dirs := []string{"/repo", "/other"}
	command, got, err := Call{Tool: ShellTool, Args: map[string]any{"CommandLine": "git status"}, Dirs: dirs}.Command()
	if err != nil || command != "git status" || !slices.Equal(got, dirs) {
		t.Errorf("Command = %q, %v, %v", command, got, err)
	}
	for cwd, want := range map[string][]string{
		"spec":      {"/repo/spec", "/repo", "/other"},
		"/tmp/x/..": {"/tmp", "/repo", "/other"},
		"/other":    {"/repo", "/other"},
		"":          {"/repo", "/other"},
	} {
		_, got, err := Call{Tool: ShellTool, Args: map[string]any{"CommandLine": "ls", "Cwd": cwd}, Dirs: dirs}.Command()
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("Cwd %q: dirs = %v, err = %v, want %v", cwd, got, err, want)
		}
	}
	for name, call := range map[string]Call{
		"no CommandLine":         {Tool: ShellTool, Args: map[string]any{"command": "git push"}},
		"blank CommandLine":      {Tool: ShellTool, Args: map[string]any{"CommandLine": " \n"}},
		"non-string CommandLine": {Tool: ShellTool, Args: map[string]any{"CommandLine": []any{"git", "push"}}},
		"non-string Cwd":         {Tool: ShellTool, Args: map[string]any{"CommandLine": "ls", "Cwd": 1}},
		"unknown tool":           {Tool: "Bash", Args: map[string]any{"CommandLine": "ls"}},
		"edit tool":              {Tool: "write_file", Args: map[string]any{"CommandLine": "ls"}},
	} {
		call.Dirs = dirs
		if _, _, err := call.Command(); err == nil {
			t.Errorf("%s: Command accepted the call", name)
		}
	}
}

func TestReplies(t *testing.T) {
	for want, got := range map[string][]byte{
		`{"decision":"deny","reason":"no \"x\""}` + "\n": Deny(`no "x"`),
		`{"decision":"ask"}` + "\n":                      Pass(),
		"{}\n":                                           PostToolUse(),
		`{"injectSteps":[{"systemMessage":{"systemMessage":"hi"}}]}` + "\n": SessionStart("hi"),
	} {
		if string(got) != want {
			t.Errorf("reply = %q, want %q", got, want)
		}
	}
}

const wired = `{"h": {
 "SessionStart": [{"type": "command", "command": "x/scripts/agent-harness/nayutar-harness agy-hook session-start"}],
 "PreToolUse": [
  {"matcher": "write_file|edit_file|write_to_file|replace_file_content|multi_replace_file_content",
   "hooks": [{"command": "x/scripts/agent-harness/nayutar-harness agy-hook pre-edit"}]},
  {"matcher": "run_command", "hooks": [{"type": "command", "command": "x/scripts/agent-harness/nayutar-harness agy-hook pre-shell"}]}],
 "PostToolUse": [
  {"matcher": "*", "hooks": [{"type": "command", "command": "x/scripts/agent-harness/nayutar-harness agy-hook post-edit"}]}]}}`

func TestCheckWiring(t *testing.T) {
	if findings, handlers := CheckWiring([]byte(wired)); len(findings) != 0 || handlers != 4 {
		t.Fatalf("intact wiring: findings = %v, handlers = %d", findings, handlers)
	}
	broken := map[string]struct{ old, new, finding string }{
		"no session start":      {"agy-hook session-start", "agy-hook pre-edit", "no SessionStart hook runs agy-hook session-start"},
		"edit tool unmatched":   {"|multi_replace_file_content", "", "no PreToolUse hook runs agy-hook pre-edit for the multi_replace_file_content tool"},
		"shell guard removed":   {"agy-hook pre-shell", "agy-hook pre-edit", "no PreToolUse hook runs agy-hook pre-shell for the run_command tool"},
		"shell matcher renamed": {`"run_command"`, `"Bash"`, "no PreToolUse hook runs agy-hook pre-shell for the run_command tool"},
		"post-edit removed":     {"agy-hook post-edit", "agy-hook pre-edit", "no PostToolUse hook runs agy-hook post-edit for the write_file tool"},
		"other launcher":        {"nayutar-harness agy-hook pre-shell", "other agy-hook pre-shell", "no PreToolUse hook runs agy-hook pre-shell for the run_command tool"},
		"unsupported type":      {`{"type": "command", "command": "x/scripts/agent-harness/nayutar-harness agy-hook pre-shell"}`, `{"type": "http", "command": "x/scripts/agent-harness/nayutar-harness agy-hook pre-shell"}`, "pre-shell"},
		"hook disabled":         {`{"h": {`, `{"h": {"enabled": false,`, "no PreToolUse hook runs agy-hook pre-edit for the write_file tool"},
		"bad matcher":           {`"matcher": "run_command"`, `"matcher": "run_command("`, "pre-shell"},
		"not json":              {`{"h"`, `{h`, "unreadable"},
	}
	for name, b := range broken {
		edited := strings.Replace(wired, b.old, b.new, 1)
		if edited == wired {
			t.Fatalf("%s: replacement did not apply", name)
		}
		findings, _ := CheckWiring([]byte(edited))
		if !slices.ContainsFunc(findings, func(f string) bool { return strings.Contains(f, b.finding) }) {
			t.Errorf("%s: findings %v lack %q", name, findings, b.finding)
		}
	}
}
