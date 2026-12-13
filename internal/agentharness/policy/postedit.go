package policy

import (
	"errors"
	"fmt"
	"strings"
)

// Run executes a tool in dir. found is false when the executable is missing.
type Run func(dir, name string, args ...string) (stdout, stderr string, exitCode int, found bool)

const immutableGuidance = "This ADR was settled at HEAD and is append-only: undo the rewrite, " +
	"then record the new decision in an ADR that supersedes it (docdag new --supersedes)."

func (e *Env) isFile(name string) bool {
	info, err := e.FS.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

func (e *Env) isDir(name string) bool {
	info, err := e.FS.Stat(name)
	return err == nil && info.IsDir()
}

func combineOutput(stdout, stderr string) string {
	var parts []string
	for _, part := range []string{stdout, stderr} {
		if part = strings.TrimFunc(part, pySpace); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "\n")
}

func (e *Env) checkLkalFile(target, raw string, run Run) string {
	if !e.isFile(target) {
		return ""
	}
	commands := [][]string{{"fmt", "-w", target}, {"check", target}}
	dir, name := parentDir(target), baseName(target)
	if strings.HasSuffix(strings.ToLower(name), ".schema.lkal") {
		commands = append(commands, []string{"schema", "check", target})
		if stem := name[:len(name)-len(".schema.lkal")]; stem != "" {
			if doc := joinPath(dir, stem+".lkal"); e.isFile(doc) {
				commands = append(commands, []string{"check", "--schema", target, doc})
			}
		}
	} else if stem := name[:len(name)-len(".lkal")]; stem != "" {
		if schema := joinPath(dir, stem+".schema.lkal"); e.isFile(schema) {
			commands = append(commands, []string{"check", "--schema", schema, target})
		}
	}
	for _, args := range commands {
		stdout, stderr, code, found := run(e.Cwd, "lkal", args...)
		if !found {
			return fmt.Sprintf("post_edit_checks: 'lkal' executable not found on PATH while checking %s. "+
				"Install lkal so edited .lkal files can be formatted and validated.", raw)
		}
		if code != 0 {
			if detail := combineOutput(stdout, stderr); detail != "" {
				return detail
			}
			return fmt.Sprintf("post_edit_checks: lkal %s failed for %s", args[0], raw)
		}
	}
	return ""
}

func (e *Env) checkADRImmutability(root, rel, raw string, run Run) string {
	stdout, stderr, code, found := run(root, "docdag", "validate", "--immutable-since", "HEAD", "--touching", rel)
	if !found {
		return fmt.Sprintf("post_edit_checks: 'docdag' executable not found on PATH while checking %s. "+
			"Install docdag so settled ADR immutability can be verified.", raw)
	}
	combined := combineOutput(stdout, stderr)
	if code != 0 && code != 1 {
		if combined != "" {
			return fmt.Sprintf("post_edit_checks: docdag validate failed (exit %d) while checking %s:\n%s", code, raw, combined)
		}
		return fmt.Sprintf("post_edit_checks: docdag validate failed (exit %d) while checking %s", code, raw)
	}
	var violations []string
	for _, line := range strings.Split(combined, "\n") {
		if strings.Contains(line, "immutable_violation") {
			violations = append(violations, strings.TrimRight(line, "\r"))
		}
	}
	if len(violations) == 0 {
		return ""
	}
	return strings.Join(append(violations, immutableGuidance), "\n")
}

func (e *Env) repoRootOf(target string) string {
	probe := parentDir(target)
	for !e.isDir(probe) && parentDir(probe) != probe {
		probe = parentDir(probe)
	}
	for _, start := range []string{probe, e.Cwd} {
		if root, ok := e.gitToplevel(start); ok {
			return root
		}
	}
	return e.HarnessRoot
}

// CheckEditedPath formats and validates an edited .lkal file and verifies that
// a settled ADR was only appended to. It returns the failure, or "".
func (e *Env) CheckEditedPath(raw string, run Run) string {
	lexical := e.lexicalAbs(raw)
	resolved, err := e.realpath(lexical)
	if errors.Is(err, errEmbeddedNul) {
		return fmt.Sprintf("post_edit_checks: target path %s could not be safely resolved.", raw)
	}
	if err != nil {
		resolved = lexical
	}
	if isLkal(resolved) || isLkal(lexical) {
		if e.isFile(resolved) {
			return e.checkLkalFile(resolved, raw, run)
		}
		return e.checkLkalFile(lexical, raw, run)
	}
	root := e.repoRootOf(resolved)
	for _, cand := range []string{resolved, lexical} {
		if cand == root || !inside(cand, root) {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(cand, root), "/")
		if parentDir(rel) == "docs/ADR" && strings.ToLower(suffix(baseName(rel))) == ".md" {
			return e.checkADRImmutability(root, rel, raw, run)
		}
	}
	return ""
}

func isLkal(p string) bool {
	return strings.ToLower(suffix(baseName(p))) == ".lkal"
}
