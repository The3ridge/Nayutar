// Package claude reads Claude Code hook payloads and writes its hook replies.
// It holds no policy: callers turn a Call into paths or a command line, decide,
// and encode the decision here.
package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// EditTools are the Claude Code tool names treated as file edits.
var EditTools = []string{"Edit", "MultiEdit", "Write", "NotebookEdit"}

// ShellTool is the Claude Code shell tool name.
const ShellTool = "Bash"

// UnreadableShellReason is the fail-closed deny text returned when a shell
// hook payload cannot be decoded.
const UnreadableShellReason = "BLOCKED: the push guard could not read this shell command, so it fails closed. " +
	"Report the payload problem to the user."

// ErrUnreadableCommand marks a shell payload whose tool_input or command cannot
// be decoded.
var ErrUnreadableCommand = errors.New("unreadable shell command")

// Call is one tool call decoded from a Claude Code PreToolUse or PostToolUse payload.
type Call struct {
	Tool  string
	Input map[string]any
}

// ParseCall decodes a tool-call payload. Any shape it cannot read is an error,
// which callers turn into a fail-closed deny.
func ParseCall(raw []byte) (Call, error) {
	if !utf8.Valid(raw) {
		return Call{}, errors.New("guard could not read the hook payload: invalid UTF-8")
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return Call{}, fmt.Errorf("guard could not read the hook payload: invalid JSON (%v)", err)
	}
	if hasLoneSurrogateEscape(raw) {
		return Call{}, errors.New("guard could not read the hook payload: invalid UTF-16 surrogate escape")
	}
	payload, ok := decoded.(map[string]any)
	if !ok {
		return Call{}, errors.New("guard could not read the hook payload: expected a JSON object")
	}
	toolName, ok := payload["tool_name"].(string)
	if !ok || trimPySpace(toolName) == "" {
		return Call{}, errors.New("guard could not read the hook payload: missing tool_name")
	}
	input, _ := payload["tool_input"].(map[string]any)
	return Call{Tool: toolName, Input: input}, nil
}

// EditTargets returns the unique file paths an edit tool call writes, in
// first-seen order.
func (c Call) EditTargets() ([]string, error) {
	if !slices.Contains(EditTools, c.Tool) {
		return nil, fmt.Errorf("the edit guard does not know the tool %q; add it to the adapter or narrow the matcher", c.Tool)
	}
	if c.Input == nil {
		return nil, fmt.Errorf("guard could not read the hook payload: missing tool_input for %s", c.Tool)
	}
	var ordered []string
	add := func(p string) {
		if p != "" && !slices.Contains(ordered, p) {
			ordered = append(ordered, p)
		}
	}
	for _, field := range []string{"file_path", "notebook_path"} {
		if value, ok := c.Input[field].(string); ok {
			if cleaned := trimPySpace(value); cleaned != "" {
				add(cleaned)
			}
		}
	}
	if c.Tool == "MultiEdit" {
		topFP := ""
		if value, ok := c.Input["file_path"].(string); ok {
			topFP = trimPySpace(value)
		}
		if edits, ok := c.Input["edits"].([]any); ok {
			for _, item := range edits {
				entry, ok := item.(map[string]any)
				if !ok {
					continue
				}
				target := topFP
				if value, ok := entry["file_path"].(string); ok {
					if cleaned := trimPySpace(value); cleaned != "" {
						target = cleaned
					}
				}
				add(target)
			}
		}
	}
	if len(ordered) == 0 {
		return nil, fmt.Errorf("guard could not read the hook payload: %s yielded no target path", c.Tool)
	}
	return ordered, nil
}

// Command returns the command string of a shell tool call.
func (c Call) Command() (string, error) {
	if c.Tool != ShellTool {
		return "", fmt.Errorf("the shell guard does not know the tool %q; add it to the adapter or narrow the matcher", c.Tool)
	}
	if c.Input == nil {
		return "", fmt.Errorf("%w: missing tool_input for %s", ErrUnreadableCommand, c.Tool)
	}
	rawCmd, ok := c.Input["command"]
	if !ok {
		return "", fmt.Errorf("%w: missing command for %s", ErrUnreadableCommand, c.Tool)
	}
	switch cmd := rawCmd.(type) {
	case string:
		return cmd, nil
	case []any:
		if len(cmd) == 0 {
			return "", fmt.Errorf("%w: empty command list for %s", ErrUnreadableCommand, c.Tool)
		}
		parts := make([]string, len(cmd))
		for i, item := range cmd {
			part, ok := item.(string)
			if !ok {
				return "", fmt.Errorf("%w: non-string command element for %s", ErrUnreadableCommand, c.Tool)
			}
			parts[i] = part
		}
		return shlexJoin(parts), nil
	default:
		return "", fmt.Errorf("%w: invalid command for %s", ErrUnreadableCommand, c.Tool)
	}
}

type shellReply struct {
	HookSpecificOutput shellHookOutput `json:"hookSpecificOutput"`
}

type shellHookOutput struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
}

// DenyShell encodes a PreToolUse JSON reply that blocks a shell command.
func DenyShell(reason string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(shellReply{
		HookSpecificOutput: shellHookOutput{
			HookEventName:            "PreToolUse",
			PermissionDecision:       "deny",
			PermissionDecisionReason: reason,
		},
	}); err != nil {
		return []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness could not encode its reply"}}` + "\n")
	}
	return buf.Bytes()
}

// SessionStart encodes the plain-text SessionStart summary line.
func SessionStart(message string) []byte {
	return []byte(message + "\n")
}

func shlexQuote(s string) string {
	if s == "" {
		return "''"
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			strings.IndexByte("_@%+=:,./-", c) >= 0) {
			return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
		}
	}
	return s
}

func shlexJoin(parts []string) string {
	quoted := make([]string, len(parts))
	for i, part := range parts {
		quoted[i] = shlexQuote(part)
	}
	return strings.Join(quoted, " ")
}

func trimPySpace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch {
		case r >= '\t' && r <= '\r', r >= 0x1c && r <= 0x20, r == 0x85, r == 0xa0, r == 0x1680,
			r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
			return true
		}
		return false
	})
}

func hasLoneSurrogateEscape(raw []byte) bool {
	for i := 0; i < len(raw); {
		if raw[i] != '"' {
			i++
			continue
		}
		i++
		for i < len(raw) {
			if raw[i] == '"' {
				i++
				break
			}
			if raw[i] != '\\' {
				i++
				continue
			}
			if i+1 >= len(raw) {
				return false
			}
			if raw[i+1] != 'u' {
				i += 2
				continue
			}
			u1, ok := parseHex4(raw, i+2)
			if !ok {
				i += 2
				continue
			}
			i += 6
			if u1 >= 0xDC00 && u1 <= 0xDFFF {
				return true
			}
			if u1 >= 0xD800 && u1 <= 0xDBFF {
				if i+6 <= len(raw) && raw[i] == '\\' && raw[i+1] == 'u' {
					if u2, ok := parseHex4(raw, i+2); ok && u2 >= 0xDC00 && u2 <= 0xDFFF {
						i += 6
						continue
					}
				}
				return true
			}
		}
	}
	return false
}

func parseHex4(raw []byte, start int) (uint16, bool) {
	if start+4 > len(raw) {
		return 0, false
	}
	var v uint16
	for _, b := range raw[start : start+4] {
		v <<= 4
		switch {
		case b >= '0' && b <= '9':
			v |= uint16(b - '0')
		case b >= 'a' && b <= 'f':
			v |= uint16(b - 'a' + 10)
		case b >= 'A' && b <= 'F':
			v |= uint16(b - 'A' + 10)
		default:
			return 0, false
		}
	}
	return v, true
}
