// Command nayutar-harness runs the agent harness guards as hook subcommands.
// Every effect on the real environment lives in this file; the rules it calls
// are pure.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"

	"github.com/Kaikei-e/Nayutar/core"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/agy"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/claude"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/codex"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/policy"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/selfcheck"
)

const usage = "usage: nayutar-harness --root REPO claude-hook|codex-hook|agy-hook session-start|pre-edit|pre-shell|post-edit"

type system struct {
	fs      selfcheck.FS
	getenv  func(string) string
	getwd   func() (string, error)
	home    string
	run     policy.Run
	closure func(root string) ([]string, error)
}

type osFS struct{}

func (osFS) Lstat(name string) (fs.FileInfo, error)     { return os.Lstat(name) }
func (osFS) Stat(name string) (fs.FileInfo, error)      { return os.Stat(name) }
func (osFS) Readlink(name string) (string, error)       { return os.Readlink(name) }
func (osFS) ReadFile(name string) ([]byte, error)       { return os.ReadFile(name) }
func (osFS) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }

func runTool(dir, name string, args ...string) (string, string, int, bool) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return stdout.String(), stderr.String(), 0, true
	case errors.As(err, &exit):
		return stdout.String(), stderr.String(), exit.ExitCode(), true
	}
	return "", err.Error(), 1, !errors.Is(err, exec.ErrNotFound)
}

func realSystem() system {
	home, _ := os.UserHomeDir()
	return system{fs: osFS{}, getenv: os.Getenv, getwd: os.Getwd, home: home, run: runTool, closure: core.ProtectedModelClosure}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, realSystem()))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer, sys system) int {
	root := ""
	if len(args) >= 2 && args[0] == "--root" {
		root, args = args[1], args[2:]
	}
	if len(args) != 2 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "agy-hook":
		if _, err := stdout.Write(agyHook(args[1], root, stdin, stderr, sys)); err != nil {
			return 1
		}
		return 0
	case "claude-hook":
		return claudeHook(args[1], root, stdin, stdout, stderr, sys)
	case "codex-hook":
		return codexHook(args[1], root, stdin, stdout, stderr, sys)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
}

func (sys system) env(root, cwd string) *policy.Env {
	return &policy.Env{
		Cwd:              cwd,
		Home:             sys.home,
		KisageHostConfig: sys.getenv("KISAGE_HOST_CONFIG"),
		HarnessRoot:      root,
		FS:               sys.fs,
		Closure:          sys.closure,
	}
}

// agyHook answers one Antigravity CLI hook event. Whatever goes wrong, the
// reply is a valid one for that event, and for a pre-* event it is a deny.
func agyHook(event, root string, stdin io.Reader, stderr io.Writer, sys system) (reply []byte) {
	fail := func(reason string) []byte {
		switch event {
		case "post-edit":
			fmt.Fprintln(stderr, reason)
			return agy.PostToolUse()
		case "session-start":
			return agy.SessionStart("agent_harness_selfcheck_FAILED: " + reason)
		}
		return agy.Deny("BLOCKED: " + reason)
	}
	defer func() {
		if r := recover(); r != nil {
			reply = fail(fmt.Sprintf("the harness crashed (%v), so it fails closed", r))
		}
	}()
	if !path.IsAbs(root) {
		return fail("the harness was started without --root, so it fails closed")
	}
	root = path.Clean(root)
	if event == "session-start" {
		return sessionStart(root, sys)
	}
	if !slices.Contains([]string{"pre-edit", "pre-shell", "post-edit"}, event) {
		return fail(fmt.Sprintf("unknown agy-hook subcommand %q", event))
	}
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return fail(fmt.Sprintf("the hook payload could not be read: %v", err))
	}
	call, err := agy.ParseCall(raw)
	if err != nil {
		return fail(err.Error())
	}

	var reasons []string
	add := func(reason string) {
		if reason != "" && !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	switch event {
	case "pre-shell":
		command, dirs, err := call.Command()
		if err != nil {
			return fail(err.Error())
		}
		for _, dir := range dirs {
			add(sys.env(root, dir).CheckShellCommand(command))
		}
	default:
		targets, err := call.EditTargets()
		if err != nil {
			return fail(err.Error())
		}
		for _, dir := range call.Dirs {
			env := sys.env(root, dir)
			for _, target := range targets {
				if event == "pre-edit" {
					add(env.CheckEditPath(target))
				} else {
					add(env.CheckEditedPath(target, sys.run))
				}
			}
		}
	}
	switch {
	case event == "post-edit":
		if len(reasons) > 0 {
			fmt.Fprintln(stderr, strings.Join(reasons, "\n"))
		}
		return agy.PostToolUse()
	case len(reasons) > 0:
		return agy.Deny(strings.Join(reasons, "\n"))
	}
	return agy.Pass()
}

func sessionStart(root string, sys system) []byte {
	return agy.SessionStart(selfcheckMessage(root, sys))
}

func gitLSFiles(root string, run policy.Run, includeUntracked bool) []string {
	args := []string{"-C", root, "ls-files", "-z"}
	if includeUntracked {
		args = append(args, "--cached", "--others", "--exclude-standard")
	}
	stdout, _, code, ok := run(root, "git", args...)
	if !ok || code != 0 {
		return nil
	}
	var files []string
	for entry := range strings.SplitSeq(stdout, "\x00") {
		if entry != "" {
			files = append(files, entry)
		}
	}
	return files
}

func runSelfcheck(root string, sys system) ([]selfcheck.Finding, selfcheck.Meta) {
	return selfcheck.Run(selfcheck.Env{
		Root:         root,
		FS:           sys.fs,
		TrackedFiles: gitLSFiles(root, sys.run, false),
		RepoFiles:    gitLSFiles(root, sys.run, true),
		Closure:      sys.closure,
	})
}

func selfcheckMessage(root string, sys system) string {
	findings, meta := runSelfcheck(root, sys)
	return selfcheck.FormatHookMessage(findings, meta)
}

type hookAdapter struct {
	mode            string
	unreadableShell string
	errUnreadable   error
	parseEdit       func([]byte) ([]string, error)
	parseShell      func([]byte) (string, error)
	denyShell       func(string) []byte
	sessionStart    func(string) []byte
}

func claudeHook(event, root string, stdin io.Reader, stdout, stderr io.Writer, sys system) int {
	return runToolHook(hookAdapter{
		mode:            "claude-hook",
		unreadableShell: claude.UnreadableShellReason,
		errUnreadable:   claude.ErrUnreadableCommand,
		parseEdit: func(raw []byte) ([]string, error) {
			call, err := claude.ParseCall(raw)
			if err != nil {
				return nil, err
			}
			return call.EditTargets()
		},
		parseShell: func(raw []byte) (string, error) {
			call, err := claude.ParseCall(raw)
			if err != nil {
				return "", fmt.Errorf("%w: %v", claude.ErrUnreadableCommand, err)
			}
			return call.Command()
		},
		denyShell:    claude.DenyShell,
		sessionStart: claude.SessionStart,
	}, event, root, stdin, stdout, stderr, sys)
}

func codexHook(event, root string, stdin io.Reader, stdout, stderr io.Writer, sys system) int {
	return runToolHook(hookAdapter{
		mode:            "codex-hook",
		unreadableShell: codex.UnreadableShellReason,
		errUnreadable:   codex.ErrUnreadableCommand,
		parseEdit: func(raw []byte) ([]string, error) {
			call, err := codex.ParseCall(raw)
			if err != nil {
				return nil, err
			}
			return call.EditTargets()
		},
		parseShell: func(raw []byte) (string, error) {
			call, err := codex.ParseCall(raw)
			if err != nil {
				return "", fmt.Errorf("%w: %v", codex.ErrUnreadableCommand, err)
			}
			return call.Command()
		},
		denyShell:    codex.DenyShell,
		sessionStart: codex.SessionStart,
	}, event, root, stdin, stdout, stderr, sys)
}

func runToolHook(a hookAdapter, event, root string, stdin io.Reader, stdout, stderr io.Writer, sys system) (code int) {
	writeStdout := func(b []byte) int {
		if _, err := stdout.Write(b); err != nil {
			return 1
		}
		return 0
	}
	fail := func(reason string) int {
		switch event {
		case "pre-shell":
			return writeStdout(a.denyShell("BLOCKED: " + reason))
		case "session-start":
			return writeStdout(a.sessionStart("agent_harness_selfcheck_FAILED: " + reason))
		case "post-edit":
			fmt.Fprintln(stderr, reason)
			return 2
		default:
			fmt.Fprintln(stderr, "BLOCKED: "+reason)
			return 2
		}
	}
	defer func() {
		if r := recover(); r != nil {
			code = fail(fmt.Sprintf("the harness crashed (%v), so it fails closed", r))
		}
	}()
	if !path.IsAbs(root) {
		return fail("the harness was started without --root, so it fails closed")
	}
	root = path.Clean(root)
	if event == "session-start" {
		return writeStdout(a.sessionStart(selfcheckMessage(root, sys)))
	}
	if !slices.Contains([]string{"pre-edit", "pre-shell", "post-edit"}, event) {
		return fail(fmt.Sprintf("unknown %s subcommand %q", a.mode, event))
	}
	cwd, err := sys.getwd()
	if err != nil || !path.IsAbs(cwd) {
		return fail(fmt.Sprintf("the harness could not determine the working directory: %v", err))
	}
	cwd = path.Clean(cwd)
	raw, err := io.ReadAll(stdin)
	if err != nil {
		if event == "pre-shell" {
			return writeStdout(a.denyShell(a.unreadableShell))
		}
		fmt.Fprintf(stderr, "guard could not read the hook payload: %v\n", err)
		return 2
	}
	if event == "pre-shell" {
		command, err := a.parseShell(raw)
		if err != nil {
			if errors.Is(err, a.errUnreadable) {
				return writeStdout(a.denyShell(a.unreadableShell))
			}
			return writeStdout(a.denyShell("BLOCKED: " + err.Error()))
		}
		if reason := sys.env(root, cwd).CheckShellCommand(command); reason != "" {
			return writeStdout(a.denyShell(reason))
		}
		return 0
	}
	targets, err := a.parseEdit(raw)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 2
	}
	env := sys.env(root, cwd)
	var reasons []string
	for _, target := range targets {
		var reason string
		if event == "pre-edit" {
			reason = env.CheckEditPath(target)
		} else {
			reason = env.CheckEditedPath(target, sys.run)
		}
		if reason != "" {
			reasons = append(reasons, reason)
		}
	}
	if len(reasons) > 0 {
		fmt.Fprintln(stderr, strings.Join(reasons, "\n"))
		return 2
	}
	return 0
}
