package claude

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func TestParseCallRejectsUnreadablePayloads(t *testing.T) {
	cases := map[string][]byte{
		"not json":        []byte("{not json"),
		"empty":           []byte(""),
		"invalid utf-8":   []byte{0xff, 0xfe},
		"array":           []byte("[]"),
		"null":            []byte("null"),
		"string":          []byte(`"hi"`),
		"missing tool":    []byte(`{"tool_input":{}}`),
		"blank tool":      []byte(`{"tool_name":"  ","tool_input":{}}`),
		"non-string tool": []byte(`{"tool_name":123,"tool_input":{}}`),
	}
	for name, raw := range cases {
		if _, err := ParseCall(raw); err == nil {
			t.Errorf("%s: ParseCall accepted %q", name, raw)
		}
	}
}

func TestParseCallSurrogateEscapes(t *testing.T) {
	rejected := map[string]string{
		"lone high":                        `{"tool_name":"Write","tool_input":{"file_path":"README\ud800.md"}}`,
		"lone high upper bound":            `{"tool_name":"Write","tool_input":{"file_path":"README\uDBFF.md"}}`,
		"lone high before bmp escape":      `{"tool_name":"Write","tool_input":{"file_path":"README\ud800\u0041.md"}}`,
		"lone high before escaped slash":   `{"tool_name":"Write","tool_input":{"file_path":"README\ud83d\\ude00.md"}}`,
		"lone high before valid pair":      `{"tool_name":"Write","tool_input":{"file_path":"README\ud800\ud83d\ude00.md"}}`,
		"lone low":                         `{"tool_name":"Write","tool_input":{"file_path":"README\udcff.md"}}`,
		"lone low lower bound":             `{"tool_name":"Write","tool_input":{"file_path":"README\uDC00.md"}}`,
		"valid pair then lone low":         `{"tool_name":"Write","tool_input":{"file_path":"README\ud83d\ude00\udc00.md"}}`,
		"reversed pair":                    `{"tool_name":"Write","tool_input":{"file_path":"README\ude00\ud83d.md"}}`,
		"escaped backslash then lone high": `{"tool_name":"Write","tool_input":{"file_path":"README\\\ud800.md"}}`,
		"nested edits file_path lone high": `{"tool_name":"MultiEdit","tool_input":{"edits":[{"file_path":"README\ud800.md","old_string":"a","new_string":"b"}]}}`,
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
			raw:      `{"tool_name":"Write","tool_input":{"file_path":"README\uD83D\uDE00.md"}}`,
			wantPath: "README😀.md",
		},
		{
			name:     "valid lowercase surrogate pair",
			raw:      `{"tool_name":"Write","tool_input":{"file_path":"README\ud800\udc00.md"}}`,
			wantPath: "README\U00010000.md",
		},
		{
			name:     "escaped backslash before ud800",
			raw:      `{"tool_name":"Write","tool_input":{"file_path":"README\\ud800.md"}}`,
			wantPath: `README\ud800.md`,
		},
		{
			name:     "double escaped backslash before udcff",
			raw:      `{"tool_name":"Write","tool_input":{"file_path":"README\\\\udcff.md"}}`,
			wantPath: `README\\udcff.md`,
		},
		{
			name:     "non-surrogate boundary escapes",
			raw:      `{"tool_name":"Write","tool_input":{"file_path":"README\ud7ff\ue000.md"}}`,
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

func TestEditTargets(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "Write",
			raw:  `{"tool_name":"Write","tool_input":{"file_path":" a.txt ","content":"x"}}`,
			want: []string{"a.txt"},
		},
		{
			name: "Edit",
			raw:  `{"tool_name":"Edit","tool_input":{"file_path":"b.txt","old_string":"a","new_string":"b"}}`,
			want: []string{"b.txt"},
		},
		{
			name: "NotebookEdit",
			raw:  `{"tool_name":"NotebookEdit","tool_input":{"notebook_path":"nb.ipynb","new_source":"1"}}`,
			want: []string{"nb.ipynb"},
		},
		{
			name: "MultiEdit top-level file_path",
			raw:  `{"tool_name":"MultiEdit","tool_input":{"file_path":"config/dev.lkal","edits":[{"old_string":"a","new_string":"b"}]}}`,
			want: []string{"config/dev.lkal"},
		},
		{
			name: "MultiEdit nested edits file_path",
			raw:  `{"tool_name":"MultiEdit","tool_input":{"edits":[{"file_path":"a.lkal","new_string":"1"},{"file_path":"b.lkal","new_string":"2"},{"file_path":"a.lkal","new_string":"3"}]}}`,
			want: []string{"a.lkal", "b.lkal"},
		},
		{
			name: "MultiEdit mixed top-level and nested",
			raw:  `{"tool_name":"MultiEdit","tool_input":{"file_path":"top.txt","edits":[{"file_path":"nested.txt"},{"old_string":"a"}]}}`,
			want: []string{"top.txt", "nested.txt"},
		},
	}
	for _, tc := range cases {
		call, err := ParseCall([]byte(tc.raw))
		if err != nil {
			t.Fatalf("%s: ParseCall: %v", tc.name, err)
		}
		got, err := call.EditTargets()
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v (err %v), want %v", tc.name, got, err, tc.want)
		}
	}

	rejected := map[string]string{
		"missing tool_input":     `{"tool_name":"Write"}`,
		"non-object tool_input":  `{"tool_name":"Write","tool_input":"x"}`,
		"no path":                `{"tool_name":"Write","tool_input":{"content":"x"}}`,
		"blank path":             `{"tool_name":"Edit","tool_input":{"file_path":"  "}}`,
		"MultiEdit no paths":     `{"tool_name":"MultiEdit","tool_input":{"edits":[{"old_string":"a","new_string":"b"}]}}`,
		"NotebookEdit no path":   `{"tool_name":"NotebookEdit","tool_input":{"new_source":"1"}}`,
		"unknown tool Read":      `{"tool_name":"Read","tool_input":{"file_path":"a.txt"}}`,
		"shell tool Bash":        `{"tool_name":"Bash","tool_input":{"command":"ls"}}`,
		"codex tool apply_patch": `{"tool_name":"apply_patch","tool_input":{"command":"*** Update File: a.txt"}}`,
	}
	for name, raw := range rejected {
		call, err := ParseCall([]byte(raw))
		if err != nil {
			t.Fatalf("%s: ParseCall: %v", name, err)
		}
		if got, err := call.EditTargets(); err == nil {
			t.Errorf("%s: EditTargets accepted with %v", name, got)
		}
	}
}

func TestCommand(t *testing.T) {
	call, err := ParseCall([]byte(`{"tool_name":"Bash","tool_input":{"command":"git status"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cmd, err := call.Command(); err != nil || cmd != "git status" {
		t.Errorf("Bash string: got %q, err %v", cmd, err)
	}

	call, err = ParseCall([]byte(`{"tool_name":"Bash","tool_input":{"command":""}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cmd, err := call.Command(); err != nil || cmd != "" {
		t.Errorf("Bash empty string: got %q, err %v", cmd, err)
	}

	call, err = ParseCall([]byte(`{"tool_name":"Bash","tool_input":{"command":["git","commit","-m","fix -n flag"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cmd, err := call.Command(); err != nil || cmd != "git commit -m 'fix -n flag'" {
		t.Errorf("Bash list: got %q, err %v", cmd, err)
	}

	unreadable := map[string]string{
		"missing tool_input": `{"tool_name":"Bash"}`,
		"missing command":    `{"tool_name":"Bash","tool_input":{}}`,
		"null command":       `{"tool_name":"Bash","tool_input":{"command":null}}`,
		"empty list":         `{"tool_name":"Bash","tool_input":{"command":[]}}`,
		"non-string element": `{"tool_name":"Bash","tool_input":{"command":["git",1]}}`,
		"numeric command":    `{"tool_name":"Bash","tool_input":{"command":42}}`,
	}
	for name, raw := range unreadable {
		call, err := ParseCall([]byte(raw))
		if err != nil {
			t.Fatalf("%s: ParseCall: %v", name, err)
		}
		if _, err := call.Command(); !errors.Is(err, ErrUnreadableCommand) {
			t.Errorf("%s: err = %v, want ErrUnreadableCommand", name, err)
		}
	}

	for _, tool := range []string{"shell", "Write", "Read"} {
		call := Call{Tool: tool, Input: map[string]any{"command": "ls"}}
		if _, err := call.Command(); err == nil || errors.Is(err, ErrUnreadableCommand) {
			t.Errorf("unknown tool %s: err = %v, want non-unreadable unknown-tool error", tool, err)
		}
	}
}

func TestReplies(t *testing.T) {
	got := DenyShell("BLOCKED: x > y & z")
	var decoded map[string]any
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatalf("DenyShell invalid JSON: %v", err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: x > y & z"}}` + "\n"
	if string(got) != want {
		t.Errorf("DenyShell = %q, want %q", got, want)
	}
	if s := string(SessionStart("agent_harness_selfcheck: OK (agy_hooks=4)")); s != "agent_harness_selfcheck: OK (agy_hooks=4)\n" {
		t.Errorf("SessionStart = %q", s)
	}
}
