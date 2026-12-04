// Package agy reads Antigravity CLI hook payloads and writes its hook replies.
// It holds no policy: callers turn a Call into paths or a command line, decide,
// and encode the decision here.
package agy

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// EditTools are the tool names treated as file edits. write_file and edit_file
// are named by the bundled migrate-agent-settings skill, write_to_file by the
// bundled automation skill; replace_file_content and multi_replace_file_content
// are known only from another adapter and are listed so they cannot slip past.
var EditTools = []string{
	"write_file", "edit_file", "write_to_file", "replace_file_content", "multi_replace_file_content",
}

// ShellTool is the only shell tool the hook documentation names.
const ShellTool = "run_command"

// pathKeys are read on every edit tool, whichever tool the key belongs to, so
// a wrong tool-to-key pairing still finds the target.
var pathKeys = []string{"Path", "AbsolutePath", "TargetFile"}

// PassDecision is sent when a guard has no objection. The contract has no
// "no opinion" value; "ask" keeps the user's own permission flow, where
// "allow" would auto-approve every call the guard does not deny.
const PassDecision = "ask"

// Call is one tool call taken from a PreToolUse or PostToolUse payload.
type Call struct {
	Tool string
	Args map[string]any
	// Dirs are the absolute directories a relative path may resolve against,
	// most specific first: the payload cwd, then each workspace path.
	Dirs []string
}

// ParseCall decodes a tool-call payload. Any shape it cannot read is an error,
// which callers turn into a deny.
func ParseCall(raw []byte) (Call, error) {
	if !utf8.Valid(raw) {
		return Call{}, errors.New("hook payload is not valid UTF-8")
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Call{}, fmt.Errorf("hook payload is not a JSON object: %v", err)
	}
	if payload == nil {
		return Call{}, errors.New("hook payload is not a JSON object")
	}
	if hasLoneSurrogateEscape(raw) {
		return Call{}, errors.New("hook payload contains an unpaired UTF-16 surrogate escape")
	}
	var tc struct {
		Name *string        `json:"name"`
		Args map[string]any `json:"args"`
	}
	rawCall, ok := payload["toolCall"]
	if !ok {
		return Call{}, errors.New("hook payload has no toolCall")
	}
	if err := json.Unmarshal(rawCall, &tc); err != nil {
		return Call{}, fmt.Errorf("hook payload toolCall is unreadable: %v", err)
	}
	if tc.Name == nil || strings.TrimSpace(*tc.Name) == "" {
		return Call{}, errors.New("hook payload toolCall has no name")
	}
	if tc.Args == nil {
		return Call{}, fmt.Errorf("hook payload toolCall has no args for %s", *tc.Name)
	}
	dirs, err := payloadDirs(payload)
	if err != nil {
		return Call{}, err
	}
	return Call{Tool: *tc.Name, Args: tc.Args, Dirs: dirs}, nil
}

func payloadDirs(payload map[string]json.RawMessage) ([]string, error) {
	var candidates []string
	if raw, ok := payload["cwd"]; ok {
		var cwd string
		if err := json.Unmarshal(raw, &cwd); err != nil {
			return nil, errors.New("hook payload cwd is not a string")
		}
		candidates = append(candidates, cwd)
	}
	if raw, ok := payload["workspacePaths"]; ok {
		var workspaces []string
		if err := json.Unmarshal(raw, &workspaces); err != nil {
			return nil, errors.New("hook payload workspacePaths is not a list of strings")
		}
		candidates = append(candidates, workspaces...)
	}
	var dirs []string
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if !path.IsAbs(dir) {
			return nil, fmt.Errorf("hook payload names a working directory that is not absolute: %q", dir)
		}
		if dir = path.Clean(dir); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) == 0 {
		return nil, errors.New("hook payload has neither cwd nor workspacePaths, so relative paths cannot be resolved")
	}
	return dirs, nil
}

// EditTargets returns the files an edit tool call writes.
func (c Call) EditTargets() ([]string, error) {
	if !slices.Contains(EditTools, c.Tool) {
		return nil, fmt.Errorf("the edit guard does not know the tool %q; add it to the adapter or narrow the matcher", c.Tool)
	}
	var targets []string
	for _, key := range pathKeys {
		value, ok := c.Args[key]
		if !ok {
			continue
		}
		target, isString := value.(string)
		if target = strings.TrimSpace(target); !isString || target == "" {
			return nil, fmt.Errorf("%s has an unreadable %s argument", c.Tool, key)
		}
		if !slices.Contains(targets, target) {
			targets = append(targets, target)
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("%s names no target path (looked for %s)", c.Tool, strings.Join(pathKeys, ", "))
	}
	return targets, nil
}

// Command returns the command line of a shell tool call and the directories it
// may run in. A Cwd argument is not documented for run_command; when one is
// present it is checked in addition to the payload directories, never instead.
func (c Call) Command() (string, []string, error) {
	if c.Tool != ShellTool {
		return "", nil, fmt.Errorf("the shell guard does not know the tool %q; add it to the adapter or narrow the matcher", c.Tool)
	}
	command, ok := c.Args["CommandLine"].(string)
	if !ok || strings.TrimSpace(command) == "" {
		return "", nil, fmt.Errorf("%s has no CommandLine", c.Tool)
	}
	dirs := c.Dirs
	if value, present := c.Args["Cwd"]; present {
		cwd, isString := value.(string)
		if !isString {
			return "", nil, fmt.Errorf("%s has an unreadable Cwd argument", c.Tool)
		}
		if cwd != "" {
			if !path.IsAbs(cwd) {
				cwd = path.Join(c.Dirs[0], cwd)
			}
			if cwd = path.Clean(cwd); !slices.Contains(dirs, cwd) {
				dirs = append([]string{cwd}, dirs...)
			}
		}
	}
	return command, dirs, nil
}

// Deny encodes a PreToolUse reply that blocks the call.
func Deny(reason string) []byte {
	return encode(map[string]any{"decision": "deny", "reason": reason})
}

// Pass encodes a PreToolUse reply for a call the guard does not object to.
func Pass() []byte {
	return encode(map[string]any{"decision": PassDecision})
}

// PostToolUse encodes the only reply the contract defines for that event.
func PostToolUse() []byte {
	return []byte("{}\n")
}

// SessionStart encodes a reply that injects one system message.
func SessionStart(message string) []byte {
	step := map[string]any{"systemMessage": map[string]any{"systemMessage": message}}
	return encode(map[string]any{"injectSteps": []any{step}})
}

func encode(v any) []byte {
	out, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"decision":"deny","reason":"the harness could not encode its reply"}` + "\n")
	}
	return append(out, '\n')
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
