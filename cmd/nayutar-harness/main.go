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
	"github.com/Kaikei-e/Nayutar/internal/agentharness/policy"
)

const usage = "usage: nayutar-harness --root REPO agy-hook session-start|pre-edit|pre-shell|post-edit"

type system struct {
	fs      policy.FS
	getenv  func(string) string
	home    string
	run     policy.Run
	closure func(root string) ([]string, error)
}

type osFS struct{}

func (osFS) Lstat(name string) (fs.FileInfo, error) { return os.Lstat(name) }
func (osFS) Stat(name string) (fs.FileInfo, error)  { return os.Stat(name) }
func (osFS) Readlink(name string) (string, error)   { return os.Readlink(name) }
func (osFS) ReadFile(name string) ([]byte, error)   { return os.ReadFile(name) }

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
	return system{fs: osFS{}, getenv: os.Getenv, home: home, run: runTool, closure: core.ProtectedModelClosure}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, realSystem()))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer, sys system) int {
	root := ""
	if len(args) >= 2 && args[0] == "--root" {
		root, args = args[1], args[2:]
	}
	if len(args) != 2 || args[0] != "agy-hook" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if _, err := stdout.Write(agyHook(args[1], root, stdin, stderr, sys)); err != nil {
		return 1
	}
	return 0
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
	data, err := sys.fs.ReadFile(root + "/.agents/hooks.json")
	if err != nil {
		return agy.SessionStart(fmt.Sprintf("agent_harness_selfcheck_FAILED: .agents/hooks.json is unreadable: %v", err))
	}
	findings, handlers := agy.CheckWiring(data)
	if len(findings) > 0 {
		return agy.SessionStart(fmt.Sprintf("agent_harness_selfcheck_FAILED: %d finding(s) in .agents/hooks.json: %s",
			len(findings), strings.Join(findings, "; ")))
	}
	return agy.SessionStart(fmt.Sprintf("agent_harness_selfcheck: OK (agy_hooks=%d)", handlers))
}
