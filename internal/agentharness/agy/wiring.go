package agy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Launcher is the script every hook command must run.
const Launcher = "scripts/agent-harness/nayutar-harness"

type handler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

type group struct {
	Matcher string    `json:"matcher"`
	Hooks   []handler `json:"hooks"`
}

type hookSpec struct {
	Enabled      *bool     `json:"enabled"`
	SessionStart []handler `json:"SessionStart"`
	PreToolUse   []group   `json:"PreToolUse"`
	PostToolUse  []group   `json:"PostToolUse"`
}

func runs(h handler, subcommand string) bool {
	return (h.Type == "" || h.Type == "command") &&
		strings.Contains(h.Command, Launcher) && strings.Contains(h.Command, "agy-hook "+subcommand)
}

func matches(matcher, tool string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	re, err := regexp.Compile(`^(?:` + matcher + `)$`)
	return err == nil && re.MatchString(tool)
}

func covered(groups []group, tool, subcommand string) bool {
	for _, g := range groups {
		if !matches(g.Matcher, tool) {
			continue
		}
		for _, h := range g.Hooks {
			if runs(h, subcommand) {
				return true
			}
		}
	}
	return false
}

// CheckWiring reports every guard that the given .agents/hooks.json fails to
// wire, and the number of harness handlers it does wire.
func CheckWiring(data []byte) (findings []string, handlers int) {
	var specs map[string]hookSpec
	if err := json.Unmarshal(data, &specs); err != nil {
		return []string{fmt.Sprintf(".agents/hooks.json is unreadable: %v", err)}, 0
	}
	var all hookSpec
	for _, spec := range specs {
		if spec.Enabled != nil && !*spec.Enabled {
			continue
		}
		all.SessionStart = append(all.SessionStart, spec.SessionStart...)
		all.PreToolUse = append(all.PreToolUse, spec.PreToolUse...)
		all.PostToolUse = append(all.PostToolUse, spec.PostToolUse...)
	}
	sessionStart := false
	for _, h := range all.SessionStart {
		if runs(h, "session-start") {
			sessionStart = true
			handlers++
		}
	}
	if !sessionStart {
		findings = append(findings, "no SessionStart hook runs agy-hook session-start")
	}
	for _, g := range append(all.PreToolUse, all.PostToolUse...) {
		for _, h := range g.Hooks {
			if strings.Contains(h.Command, Launcher) {
				handlers++
			}
		}
	}
	for _, tool := range EditTools {
		if !covered(all.PreToolUse, tool, "pre-edit") {
			findings = append(findings, fmt.Sprintf("no PreToolUse hook runs agy-hook pre-edit for the %s tool", tool))
		}
		if !covered(all.PostToolUse, tool, "post-edit") {
			findings = append(findings, fmt.Sprintf("no PostToolUse hook runs agy-hook post-edit for the %s tool", tool))
		}
	}
	if !covered(all.PreToolUse, ShellTool, "pre-shell") {
		findings = append(findings, fmt.Sprintf("no PreToolUse hook runs agy-hook pre-shell for the %s tool", ShellTool))
	}
	return findings, handlers
}
