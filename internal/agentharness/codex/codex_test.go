package codex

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
		"missing tool":    []byte(`{"tool_input":{}}`),
		"blank tool":      []byte(`{"tool_name":" ","tool_input":{}}`),
		"non-string tool": []byte(`{"tool_name":1,"tool_input":{}}`),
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
		"nested edits file_path lone high": `{"tool_name":"Write","tool_input":{"file_path":"README.md","edits":[{"file_path":"README\ud800.md"}]}}`,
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
			name: "apply_patch string with Add Update Delete Move to",
			raw:  `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Add File: a.txt\n+one\n*** Update File: b.txt\n*** Move to: c.txt\n@@\n+two\n*** Delete File: d.txt\n*** End Patch"}}`,
			want: []string{"a.txt", "b.txt", "c.txt", "d.txt"},
		},
		{
			name: "apply_patch list command with CRLF and duplicates",
			raw:  `{"tool_name":"apply_patch","tool_input":{"command":["apply_patch","*** Begin Patch\r\n*** Update File: a.txt\r\n*** Move to: b.txt\r\n*** Update File: a.txt\r\n*** End Patch"]}}`,
			want: []string{"a.txt", "b.txt"},
		},
		{
			name: "Edit",
			raw:  `{"tool_name":"Edit","tool_input":{"file_path":" config/dev.lkal "}}`,
			want: []string{"config/dev.lkal"},
		},
		{
			name: "Write",
			raw:  `{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`,
			want: []string{"notes.txt"},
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
		"missing tool_input":     `{"tool_name":"apply_patch"}`,
		"empty patch":            `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** End Patch"}}`,
		"missing command":        `{"tool_name":"apply_patch","tool_input":{}}`,
		"numeric command":        `{"tool_name":"apply_patch","tool_input":{"command":123}}`,
		"Write no path":          `{"tool_name":"Write","tool_input":{}}`,
		"unknown tool Read":      `{"tool_name":"Read","tool_input":{"file_path":"a.txt"}}`,
		"unknown tool MultiEdit": `{"tool_name":"MultiEdit","tool_input":{"file_path":"a.txt"}}`,
		"shell tool Bash":        `{"tool_name":"Bash","tool_input":{"command":"ls"}}`,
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
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "Bash string",
			raw:  `{"tool_name":"Bash","tool_input":{"command":"git status"}}`,
			want: "git status",
		},
		{
			name: "shell string",
			raw:  `{"tool_name":"shell","tool_input":{"command":"git push"}}`,
			want: "git push",
		},
		{
			name: "shell list with spaces and quotes",
			raw:  `{"tool_name":"shell","tool_input":{"command":["git","commit","-m","don't skip -n",""]}}`,
			want: `git commit -m 'don'"'"'t skip -n' ''`,
		},
		{
			name: "shell list bash -lc",
			raw:  `{"tool_name":"shell","tool_input":{"command":["bash","-lc","git push"]}}`,
			want: "bash -lc 'git push'",
		},
	}
	for _, tc := range cases {
		call, err := ParseCall([]byte(tc.raw))
		if err != nil {
			t.Fatalf("%s: ParseCall: %v", tc.name, err)
		}
		if got, err := call.Command(); err != nil || got != tc.want {
			t.Errorf("%s: got %q (err %v), want %q", tc.name, got, err, tc.want)
		}
	}

	unreadable := map[string]string{
		"missing tool_input": `{"tool_name":"shell"}`,
		"missing command":    `{"tool_name":"shell","tool_input":{}}`,
		"empty list":         `{"tool_name":"shell","tool_input":{"command":[]}}`,
		"non-string element": `{"tool_name":"shell","tool_input":{"command":["bash",true]}}`,
		"null command":       `{"tool_name":"Bash","tool_input":{"command":null}}`,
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

	for _, tool := range []string{"apply_patch", "Write", "Read"} {
		call := Call{Tool: tool, Input: map[string]any{"command": "ls"}}
		if _, err := call.Command(); err == nil || errors.Is(err, ErrUnreadableCommand) {
			t.Errorf("unknown tool %s: err = %v, want non-unreadable unknown-tool error", tool, err)
		}
	}
}

func TestReplies(t *testing.T) {
	got := DenyShell("BLOCKED: x")
	var decoded map[string]any
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatalf("DenyShell invalid JSON: %v", err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: x"}}` + "\n"
	if string(got) != want {
		t.Errorf("DenyShell = %q, want %q", got, want)
	}
	if s := string(SessionStart("agent_harness_selfcheck_FAILED: boom")); s != "agent_harness_selfcheck_FAILED: boom\n" {
		t.Errorf("SessionStart = %q", s)
	}
}
