package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Kaikei-e/Nayutar/internal/agentharness/agy"
	"github.com/Kaikei-e/Nayutar/internal/agentharness/selfcheck"
)

type pythonCheckOutcome int

const (
	pythonFound pythonCheckOutcome = iota
	pythonSkip
	pythonFatal
)

func decidePythonRequirement(found bool, ciEnv string) pythonCheckOutcome {
	if found {
		return pythonFound
	}
	if ciEnv != "" {
		return pythonFatal
	}
	return pythonSkip
}

func requirePython(t *testing.T) string {
	t.Helper()
	python, err := exec.LookPath("python3")
	ci := os.Getenv("CI")
	switch decidePythonRequirement(err == nil, ci) {
	case pythonFound:
		return python
	case pythonFatal:
		t.Fatalf("python3 is required when CI is set (CI=%q): %v", ci, err)
	default:
		t.Skipf("skipping Python differential test: python3 not found on PATH (%v)", err)
	}
	return ""
}

func TestDecidePythonRequirement(t *testing.T) {
	cases := []struct {
		name  string
		found bool
		ci    string
		want  pythonCheckOutcome
	}{
		{name: "found_no_ci", found: true, ci: "", want: pythonFound},
		{name: "found_with_ci", found: true, ci: "true", want: pythonFound},
		{name: "missing_no_ci_skips", found: false, ci: "", want: pythonSkip},
		{name: "missing_with_ci_true_fatals", found: false, ci: "true", want: pythonFatal},
		{name: "missing_with_ci_1_fatals", found: false, ci: "1", want: pythonFatal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := decidePythonRequirement(tc.found, tc.ci); got != tc.want {
				t.Errorf("decidePythonRequirement(%v, %q) = %v, want %v", tc.found, tc.ci, got, tc.want)
			}
		})
	}
}

type diffCase struct {
	shell bool
	cwd   string
	input string
}

func (c diffCase) String() string {
	kind := "edit"
	if c.shell {
		kind = "shell"
	}
	return fmt.Sprintf("%s %q (cwd %s)", kind, c.input, c.cwd)
}

type hookReply struct {
	exitCode int
	stdout   string
	stderr   string
}

type recordedException struct {
	id        string
	canonical string
	reason    string
}

var (
	excCyclicSymlink = recordedException{
		id:        "cyclic-symlink",
		canonical: "go",
		reason:    "Go fails closed on cyclic symlinks; Python 3.13+ Path.resolve() stops raising on symlink loops",
	}
	excDegenerateSpec = recordedException{
		id:        "degenerate-spec-project",
		canonical: "go",
		reason:    "spec/lakefile.lean or missing spec/comparator.json fails closed in Go (core.ProtectedModelClosure)",
	}
	excUnwatchedTool = recordedException{
		id:        "unwatched-tool-name",
		canonical: "go",
		reason:    "Go adapters fail closed on tools outside their allowlist; Python lets unwatched or cross-adapter tools through",
	}
	excMalformedJSONStderr = recordedException{
		id:        "malformed-json-stderr",
		canonical: "go",
		reason:    "Both sides refuse malformed JSON on edit hooks with exit 2; only the JSON parser diagnostic text differs",
	}
	excEmbeddedNulPath = recordedException{
		id:        "embedded-nul-path",
		canonical: "go",
		reason:    "Go denies paths containing a NUL byte cleanly with exit 2; Python crashes with exit 1 on ValueError",
	}
	excBlankShellToolName = recordedException{
		id:        "blank-shell-tool-name",
		canonical: "go",
		reason:    "Go rejects whitespace-only tool_name on pre-shell as unreadable; Python treats it as an unwatched tool and allows",
	}
	excStrictPayloadDecode = recordedException{
		id:        "strict-payload-decode",
		canonical: "go",
		reason:    "Go rejects non-finite or out-of-range JSON numbers, invalid UTF-8, and lone UTF-16 surrogates; Python crashes or accepts",
	}
	excSessionStartOKAgyCount = recordedException{
		id:        "session-start-ok-agy-count",
		canonical: "go",
		reason:    "Go also checks the agy wiring and reports its hook count",
	}
	excSessionStartFailedAgyAndHint = recordedException{
		id:        "session-start-failed-agy-and-hint",
		canonical: "go",
		reason:    "Go's failure line counts agy findings and does not print the Python-only hint",
	}
)

type adapterDiffCase struct {
	name      string
	adapter   string // "claude-hook" or "codex-hook"
	event     string // "pre-edit", "pre-shell", "post-edit"
	cwd       string
	stdin     []byte
	pathEnv   string // used for post-edit; defaults to "/usr/bin:/bin"
	exception *recordedException
}

func (c adapterDiffCase) String() string {
	return fmt.Sprintf("%s %s [%s] (cwd %s)", c.adapter, c.event, c.name, c.cwd)
}

type fixture struct {
	t                               *testing.T
	dir, repo, home, host, realRoot string
}

func (f fixture) write(rel, content string) {
	f.t.Helper()
	path := filepath.Join(f.dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) symlink(target, rel string) {
	f.t.Helper()
	path := filepath.Join(f.dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		f.t.Fatal(err)
	}
}

// specTree writes a Lean project whose statements import Fixture.Register,
// Store and, through Store, Base.
func (f fixture) specTree(repo string) {
	f.write(repo+"/.git/config", "")
	f.write(repo+"/spec/comparator.json", `{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":["t"]}`)
	f.write(repo+"/spec/lakefile.toml", "name = \"nayutar\"\n\n[[lean_lib]]\nname = \"Nayutar\"\n")
	f.write(repo+"/spec/Nayutar/Statements.lean", "import Nayutar.Statements.S\n")
	f.write(repo+"/spec/Nayutar/Statements/S.lean", "import Nayutar.Fixture.Register\nimport Nayutar.Store\n")
	f.write(repo+"/spec/Nayutar/Fixture/Register.lean", "")
	f.write(repo+"/spec/Nayutar/Store.lean", "import Nayutar.Base\n")
	for _, model := range []string{"Base", "Unrelated", "Proofs", "Proofs/P", "Drt", "Drt/D"} {
		f.write(repo+"/spec/Nayutar/"+model+".lean", "")
	}
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{t: t, dir: t.TempDir(), realRoot: filepath.Dir(filepath.Dir(wd))}
	f.repo, f.home, f.host = f.dir+"/repo", f.dir+"/home", f.dir+"/kisage/host.json"
	f.specTree("repo")
	for _, rel := range []string{
		"config/dev.lkal", "docdag.yaml", ".github/workflows/ci.yml", ".github/dependabot.yml", ".github/CODEOWNERS",
		".claude/settings.json", ".claude/settings.local.json", ".claude/rules/ci-workflows.md",
		".codex/hooks.json", ".agents/hooks.json",
		"internal/agentharness/policy/paths.go", "cmd/nayutar-harness/main.go",
		"scripts/agent-harness/nayutar-harness", "scripts/agent-harness/sources.sha256", "scripts/agent-harness/.bin/nayutar-harness",
		"scripts/tests/test-agent-harness.py",
		"core/theoremguard.go", "core/theoremguard_test.go", "core/theoremguard_fuzz_test.go", "core/doc.go", "core/ci_test.go",
		"core/store/store.go", "cmd/check-protected-theorems/main.go",
		"other/keep", ".env", "secrets/token",
	} {
		f.write("repo/"+rel, "")
	}
	for _, rel := range []string{"home/.config/kisage/keep", "state/store/keep", "state/locks/keep", "managed/dev.lkal", "outside/keep"} {
		f.write(rel, "")
	}
	// Outside linked worktree registered via repo/.git/worktrees/wt/gitdir
	f.write("repo/.git/worktrees/wt/gitdir", f.dir+"/wt/.git\n")
	f.write("repo/.git/worktrees/wt/commondir", "../..\n")
	f.write("wt/.git", "gitdir: "+f.repo+"/.git/worktrees/wt\n")
	for _, rel := range []string{
		"internal/agentharness/policy/paths.go",
		".claude/settings.json",
		"scripts/agent-harness/nayutar-harness",
		"README.md",
	} {
		f.write("wt/"+rel, "")
	}
	hostConfig, err := json.Marshal(map[string]any{
		"storeDirectory": f.dir + "/state/store",
		"lockDirectory":  f.dir + "/state/locks",
		"resources":      []any{map[string]any{"managementRoot": f.dir + "/managed", "targetPath": f.dir + "/managed/dev.lkal"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.write("kisage/host.json", string(hostConfig))
	f.symlink("../spec/Nayutar/Statements.lean", "repo/links/to-statements")
	f.symlink("../spec/Nayutar/Store.lean", "repo/links/to-model")
	f.symlink("../spec/Nayutar/Unrelated.lean", "repo/links/to-unrelated")
	f.symlink("../spec", "repo/links/spec-dir")
	f.symlink(f.dir+"/state/store", "repo/links/store-dir")
	f.symlink("../.env", "repo/links/to-env")
	f.symlink("../docdag.yaml", "repo/links/to-docdag")
	f.symlink("nowhere", "repo/links/dangling")
	f.symlink("loop-b", "repo/links/loop-a")
	f.symlink("loop-a", "repo/links/loop-b")
	f.symlink("../internal/agentharness/policy/paths.go", "repo/links/to-harness-go")
	f.symlink("../scripts/agent-harness/sources.sha256", "repo/links/to-manifest")
	f.symlink("../.claude/settings.json", "repo/links/to-claude-settings")
	f.symlink("../.codex/hooks.json", "repo/links/to-codex-hooks")
	f.symlink("../.agents/hooks.json", "repo/links/to-agents-hooks")
	f.symlink("../.github/workflows/ci.yml", "repo/links/to-ci-yml")
	f.symlink("../.github", "repo/links/to-github-dir")
	f.symlink("../core/theoremguard.go", "repo/links/to-theoremguard")
	f.symlink("../cmd/check-protected-theorems", "repo/links/to-check-theorems")
	return f
}

func buildHarnessBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "nayutar-harness")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build nayutar-harness: %v\n%s", err, out)
	}
	return bin
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f fixture) runPythonHook(python, event, cwd, pathEnv, fakeLog string, stdin []byte) (hookReply, error) {
	var script string
	switch event {
	case "pre-edit":
		script = "guard_protected_paths.py"
	case "pre-shell":
		script = "guard_push_commands.py"
	case "post-edit":
		script = "post_edit_checks.py"
	default:
		return hookReply{}, fmt.Errorf("unknown event %q", event)
	}
	if pathEnv == "" {
		pathEnv = "/usr/bin:/bin"
	}
	env := []string{
		"KISAGE_HOST_CONFIG=" + f.host,
		"HOME=" + f.home,
		"PATH=" + pathEnv,
		"PYTHONDONTWRITEBYTECODE=1",
	}
	if fakeLog != "" {
		env = append(env, "FAKE_LOG="+fakeLog)
	}
	cmd := exec.Command(python, f.realRoot+"/scripts/agent-harness/"+script)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		return hookReply{}, fmt.Errorf("python failed to start: %v", err)
	}
	return hookReply{
		exitCode: cmd.ProcessState.ExitCode(),
		stdout:   stdout.String(),
		stderr:   stderr.String(),
	}, nil
}

func (f fixture) runGoHook(bin, adapter, event, cwd, pathEnv, fakeLog string, stdin []byte) (hookReply, error) {
	if pathEnv == "" {
		pathEnv = "/usr/bin:/bin"
	}
	env := []string{
		"KISAGE_HOST_CONFIG=" + f.host,
		"HOME=" + f.home,
		"PATH=" + pathEnv,
	}
	if fakeLog != "" {
		env = append(env, "FAKE_LOG="+fakeLog)
	}
	cmd := exec.Command(bin, "--root", f.realRoot, adapter, event)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		return hookReply{}, fmt.Errorf("go harness failed to start: %v", err)
	}
	return hookReply{
		exitCode: cmd.ProcessState.ExitCode(),
		stdout:   stdout.String(),
		stderr:   stderr.String(),
	}, nil
}

func decodeSingleJSONObject(raw string) (map[string]any, error) {
	if !strings.HasSuffix(raw, "\n") {
		return nil, fmt.Errorf("missing trailing newline in %q", raw)
	}
	trimmed := strings.TrimSuffix(raw, "\n")
	if strings.Contains(trimmed, "\n") {
		return nil, fmt.Errorf("unexpected multiline stdout %q", raw)
	}
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("invalid JSON %q: %v", raw, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("trailing tokens after JSON in %q", raw)
	}
	if obj == nil {
		return nil, fmt.Errorf("expected JSON object, got null in %q", raw)
	}
	return obj, nil
}

// compareHookReplies checks full contract equality: exit code, stderr, and
// stdout (empty for edit hooks or empty/deep-equal JSON object for pre-shell).
func compareHookReplies(event string, py, goR hookReply) string {
	if py.exitCode != goR.exitCode {
		return fmt.Sprintf("exit code differs: python=%d go=%d\n  python stdout=%q stderr=%q\n  go     stdout=%q stderr=%q",
			py.exitCode, goR.exitCode, py.stdout, py.stderr, goR.stdout, goR.stderr)
	}
	if py.stderr != goR.stderr {
		return fmt.Sprintf("stderr differs:\n  python: %q\n  go:     %q", py.stderr, goR.stderr)
	}
	if event != "pre-shell" {
		if py.stdout != goR.stdout {
			return fmt.Sprintf("stdout differs:\n  python: %q\n  go:     %q", py.stdout, goR.stdout)
		}
		if goR.stdout != "" {
			return fmt.Sprintf("%s must not write stdout, got %q", event, goR.stdout)
		}
		if goR.exitCode != 0 && goR.exitCode != 2 {
			return fmt.Sprintf("%s unexpected exit code %d", event, goR.exitCode)
		}
		return ""
	}
	if goR.exitCode != 0 {
		return fmt.Sprintf("pre-shell unexpected exit code %d (stderr=%q)", goR.exitCode, goR.stderr)
	}
	if py.stdout == "" && goR.stdout == "" {
		return ""
	}
	if py.stdout == "" || goR.stdout == "" {
		return fmt.Sprintf("pre-shell stdout presence differs:\n  python: %q\n  go:     %q", py.stdout, goR.stdout)
	}
	pyObj, pyErr := decodeSingleJSONObject(py.stdout)
	goObj, goErr := decodeSingleJSONObject(goR.stdout)
	if pyErr != nil || goErr != nil {
		return fmt.Sprintf("pre-shell JSON decode error: pyErr=%v goErr=%v\n  python: %q\n  go:     %q", pyErr, goErr, py.stdout, goR.stdout)
	}
	if !reflect.DeepEqual(pyObj, goObj) {
		return fmt.Sprintf("pre-shell JSON differs:\n  python: %q\n  go:     %q", py.stdout, goR.stdout)
	}
	if hso, ok := goObj["hookSpecificOutput"].(map[string]any); ok {
		if hso["permissionDecision"] == "allow" {
			return fmt.Sprintf("go adapter must never emit allow: %q", goR.stdout)
		}
	}
	return ""
}

func isHookDeny(event string, r hookReply) (bool, error) {
	if event != "pre-shell" {
		switch r.exitCode {
		case 0:
			return false, nil
		case 2:
			return true, nil
		default:
			return false, fmt.Errorf("unexpected exit code %d (stderr=%q)", r.exitCode, r.stderr)
		}
	}
	if r.exitCode != 0 {
		return false, fmt.Errorf("pre-shell exit %d (stderr=%q)", r.exitCode, r.stderr)
	}
	if strings.TrimSpace(r.stdout) == "" {
		return false, nil
	}
	obj, err := decodeSingleJSONObject(r.stdout)
	if err != nil {
		return false, err
	}
	hso, ok := obj["hookSpecificOutput"].(map[string]any)
	if !ok {
		return false, fmt.Errorf("missing hookSpecificOutput in %q", r.stdout)
	}
	dec, _ := hso["permissionDecision"].(string)
	if dec == "allow" {
		return false, fmt.Errorf("adapter emitted allow: %q", r.stdout)
	}
	if dec != "deny" {
		return false, fmt.Errorf("unexpected permissionDecision %q in %q", dec, r.stdout)
	}
	return true, nil
}

func checkExceptionReply(event string, exc recordedException, py, goR hookReply) string {
	switch exc.id {
	case excCyclicSymlink.id:
		if goR.exitCode != 2 || goR.stdout != "" || !strings.Contains(goR.stderr, "could not be safely resolved") {
			return fmt.Sprintf("canonical Go must deny cyclic symlink with exit 2 + stderr, got exit=%d stdout=%q stderr=%q",
				goR.exitCode, goR.stdout, goR.stderr)
		}
		if py.exitCode != 0 && py.exitCode != 2 {
			return fmt.Sprintf("python cyclic symlink unexpected exit %d (stderr=%q)", py.exitCode, py.stderr)
		}
		return ""
	case excDegenerateSpec.id:
		if goR.exitCode != 2 || goR.stdout != "" || !strings.Contains(goR.stderr, "fails closed") {
			return fmt.Sprintf("canonical Go must fail closed on degenerate spec project, got exit=%d stdout=%q stderr=%q",
				goR.exitCode, goR.stdout, goR.stderr)
		}
		if py.exitCode != 0 || py.stdout != "" || py.stderr != "" {
			return fmt.Sprintf("python no longer allows degenerate spec project (exit=%d stdout=%q stderr=%q); exception entry is stale",
				py.exitCode, py.stdout, py.stderr)
		}
		return ""
	case excUnwatchedTool.id:
		if py.exitCode != 0 || py.stdout != "" || py.stderr != "" {
			return fmt.Sprintf("python expected to pass unwatched tool, got exit=%d stdout=%q stderr=%q",
				py.exitCode, py.stdout, py.stderr)
		}
		if event == "pre-shell" {
			if goR.exitCode != 0 || goR.stderr != "" {
				return fmt.Sprintf("canonical Go pre-shell unwatched tool must exit 0 with empty stderr, got exit=%d stderr=%q",
					goR.exitCode, goR.stderr)
			}
			obj, err := decodeSingleJSONObject(goR.stdout)
			if err != nil {
				return fmt.Sprintf("canonical Go pre-shell unwatched tool invalid JSON: %v", err)
			}
			hso, _ := obj["hookSpecificOutput"].(map[string]any)
			reason, _ := hso["permissionDecisionReason"].(string)
			if len(obj) != 1 || len(hso) != 3 || hso["hookEventName"] != "PreToolUse" ||
				hso["permissionDecision"] != "deny" || !strings.Contains(reason, "does not know the tool") {
				return fmt.Sprintf("canonical Go pre-shell unwatched tool unexpected reply %q", goR.stdout)
			}
			return ""
		}
		if goR.exitCode != 2 || goR.stdout != "" || !strings.Contains(goR.stderr, "does not know the tool") {
			return fmt.Sprintf("canonical Go %s unwatched tool must exit 2 with unknown-tool stderr, got exit=%d stdout=%q stderr=%q",
				event, goR.exitCode, goR.stdout, goR.stderr)
		}
		return ""
	case excMalformedJSONStderr.id:
		const prefix = "guard could not read the hook payload: invalid JSON ("
		if goR.exitCode != 2 || goR.stdout != "" || !strings.HasPrefix(goR.stderr, prefix) {
			return fmt.Sprintf("canonical Go %s malformed JSON must exit 2 with invalid-JSON stderr, got exit=%d stdout=%q stderr=%q",
				event, goR.exitCode, goR.stdout, goR.stderr)
		}
		if py.exitCode != 2 || py.stdout != "" || !strings.HasPrefix(py.stderr, prefix) {
			return fmt.Sprintf("python %s malformed JSON expected exit 2 with invalid-JSON stderr, got exit=%d stdout=%q stderr=%q",
				event, py.exitCode, py.stdout, py.stderr)
		}
		return ""
	case excEmbeddedNulPath.id:
		if goR.exitCode != 2 || goR.stdout != "" || !strings.Contains(goR.stderr, "could not be safely resolved") {
			return fmt.Sprintf("canonical Go %s NUL-byte path must exit 2 with resolution stderr, got exit=%d stdout=%q stderr=%q",
				event, goR.exitCode, goR.stdout, goR.stderr)
		}
		if py.exitCode != 1 || !strings.Contains(py.stderr, "ValueError") {
			return fmt.Sprintf("python %s NUL-byte path expected exit 1 ValueError, got exit=%d stdout=%q stderr=%q",
				event, py.exitCode, py.stdout, py.stderr)
		}
		return ""
	case excBlankShellToolName.id:
		if py.exitCode != 0 || py.stdout != "" || py.stderr != "" {
			return fmt.Sprintf("python expected to pass whitespace-only tool_name on pre-shell, got exit=%d stdout=%q stderr=%q",
				py.exitCode, py.stdout, py.stderr)
		}
		if goR.exitCode != 0 || goR.stderr != "" {
			return fmt.Sprintf("canonical Go pre-shell blank tool_name must exit 0 with empty stderr, got exit=%d stderr=%q",
				goR.exitCode, goR.stderr)
		}
		obj, err := decodeSingleJSONObject(goR.stdout)
		if err != nil {
			return fmt.Sprintf("canonical Go pre-shell blank tool_name invalid JSON: %v", err)
		}
		hso, _ := obj["hookSpecificOutput"].(map[string]any)
		reason, _ := hso["permissionDecisionReason"].(string)
		if len(obj) != 1 || len(hso) != 3 || hso["hookEventName"] != "PreToolUse" ||
			hso["permissionDecision"] != "deny" || !strings.Contains(reason, "could not read this shell command") {
			return fmt.Sprintf("canonical Go pre-shell blank tool_name unexpected reply %q", goR.stdout)
		}
		return ""
	case excStrictPayloadDecode.id:
		pyAccepted := py.exitCode == 0 && py.stdout == "" && py.stderr == ""
		pyUnicodeCrash := py.exitCode == 1 && strings.Contains(py.stderr, "UnicodeEncodeError")
		if !pyAccepted && !pyUnicodeCrash {
			return fmt.Sprintf("python expected to pass or crash with UnicodeEncodeError on non-standard payload, got exit=%d stdout=%q stderr=%q",
				py.exitCode, py.stdout, py.stderr)
		}
		if event == "pre-shell" {
			if goR.exitCode != 0 || goR.stderr != "" {
				return fmt.Sprintf("canonical Go pre-shell strict decode must exit 0 with empty stderr, got exit=%d stderr=%q",
					goR.exitCode, goR.stderr)
			}
			obj, err := decodeSingleJSONObject(goR.stdout)
			if err != nil {
				return fmt.Sprintf("canonical Go pre-shell strict decode invalid JSON: %v", err)
			}
			hso, _ := obj["hookSpecificOutput"].(map[string]any)
			reason, _ := hso["permissionDecisionReason"].(string)
			if len(obj) != 1 || len(hso) != 3 || hso["hookEventName"] != "PreToolUse" ||
				hso["permissionDecision"] != "deny" || !strings.Contains(reason, "could not read this shell command") {
				return fmt.Sprintf("canonical Go pre-shell strict decode unexpected reply %q", goR.stdout)
			}
			return ""
		}
		if goR.exitCode != 2 || goR.stdout != "" || !strings.HasPrefix(goR.stderr, "guard could not read the hook payload: ") {
			return fmt.Sprintf("canonical Go %s strict decode must exit 2 with unreadable-payload stderr, got exit=%d stdout=%q stderr=%q",
				event, goR.exitCode, goR.stdout, goR.stderr)
		}
		return ""
	default:
		return fmt.Sprintf("unknown recorded exception %q", exc.id)
	}
}

func (f fixture) system() system {
	sys := realSystem()
	sys.home = f.home
	sys.getenv = func(key string) string {
		if key == "KISAGE_HOST_CONFIG" {
			return f.host
		}
		return ""
	}
	return sys
}

func (f fixture) golang(c diffCase) (deny bool, reason string, err error) {
	event, tool, args := "pre-edit", "write_file", map[string]any{"Path": c.input}
	if c.shell {
		event, tool, args = "pre-shell", agy.ShellTool, map[string]any{"CommandLine": c.input}
	}
	payload, err := json.Marshal(map[string]any{"cwd": c.cwd, "toolCall": map[string]any{"name": tool, "args": args}})
	if err != nil {
		return false, "", err
	}
	var reply struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	raw := agyHook(event, f.realRoot, bytes.NewReader(payload), io.Discard, f.system())
	if err := json.Unmarshal(raw, &reply); err != nil {
		return false, "", fmt.Errorf("go reply %q: %v", raw, err)
	}
	switch reply.Decision {
	case "deny":
		return true, reply.Reason, nil
	case agy.PassDecision:
		return false, "", nil
	}
	return false, "", fmt.Errorf("go reply has decision %q", reply.Decision)
}

type minedCorpus struct {
	Shell []string `json:"shell"`
	Edit  []string `json:"edit"`
}

func loadMinedCorpus(t *testing.T) minedCorpus {
	t.Helper()
	data, err := osFS{}.ReadFile("testdata/mined_corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var mined minedCorpus
	if err := json.Unmarshal(data, &mined); err != nil {
		t.Fatal(err)
	}
	return mined
}

func (f fixture) cases(t *testing.T) []diffCase {
	mined := loadMinedCorpus(t)
	d, r := f.dir, f.repo
	edits := append([]string{},
		".env", ".env.local", "prod.env", ".env.example", ".env.template", ".env.sample", "x.env.sample", ".envrc",
		"tls/server.key", "tls/ca.pem", "tls/ca.pem.txt", "secrets/token", "notsecrets/token", "a/secrets", ".git/config", ".git", ".gitignore", "x/.git/hooks/pre-commit",
		"docdag.yaml", "config/x.yaml", "config/x.yml", "config/X.YAML", ".yaml", "..yaml", "x.yaml.lkal", ".github/dependabot.yml", ".github/dependabot.yaml",
		".github/workflows/ci.yml", ".github/workflows/new.yaml", ".github/workflows/sub/x.yml", ".github/x.yml", d+"/outside/x.yaml", "../outside/x.yaml", "links/to-docdag",
		"spec/Nayutar/Store.lean", "spec/Nayutar/Base.lean", "spec/Nayutar/Unrelated.lean", "spec/Nayutar/Proofs.lean", "spec/Nayutar/Proofs/P.lean", "spec/Nayutar/Drt/D.lean",
		"spec/Nayutar/New.lean", "spec/Nayutar/Store.md", "spec/Nayutar", "spec", "Store.lean", "Nayutar/Store.lean", "../Store.lean", "./Store.lean", "Unrelated.lean",
		r+"/spec/Nayutar/Store.lean", r+"/spec/Nayutar/Unrelated.lean", r+"/spec/./Nayutar/../Nayutar/Base.lean", d+"/outside/spec/Nayutar/Store.lean", d+"/outside/spec/Nayutar/Proofs/X.lean",
		"links/to-statements", "links/to-model", "links/to-unrelated", "links/spec-dir/comparator.json", "links/spec-dir/Nayutar/Store.lean", "links/spec-dir/Nayutar/Unrelated.lean",
		"links/store-dir/x", "links/to-env", "links/dangling", "links/dangling/x", "links/loop-a", "links/loop-a/x", "links/new-file", "spec/comparator.json\x00",
		f.host, d+"/kisage/other.json", d+"/state/store/nayutar/rev", d+"/state/store", d+"/state/locks/a.lock", d+"/state/other", d+"/managed/dev.lkal", d+"/managed", d+"/managedx/dev.lkal",
		d+"/state/store/../store/x", "~/.config/kisage/nayutar.json", "~/notes.txt", "~", "~/.env", "/", ".", "..", "config/dev.lkal", "core/doc.go", "README.md", "a b/c d.txt", "日本語.md",
		// ADR 0130 Decision 1 Groups A-D (direct, subpaths, symlinks, unprotected siblings)
		"internal/agentharness/policy/paths.go", "internal/agentharness/newpkg/x.go", "internal/agentharness",
		"cmd/nayutar-harness/main.go", "cmd/nayutar-harness",
		"scripts/agent-harness/nayutar-harness", "scripts/agent-harness/sources.sha256", "scripts/agent-harness/.bin/nayutar-harness", "scripts/agent-harness/AGENTS.md",
		"scripts/tests/test-agent-harness.py",
		".claude/settings.json", ".claude/settings.local.json", ".codex/hooks.json", ".agents/hooks.json",
		".github/CODEOWNERS", ".github", ".github/ISSUE_TEMPLATE/bug.md",
		"core/theoremguard.go", "core/theoremguard_test.go", "core/theoremguard_fuzz_test.go", "core/ci_test.go", "cmd/check-protected-theorems/main.go",
		"links/to-harness-go", "links/to-manifest", "links/to-claude-settings", "links/to-codex-hooks", "links/to-agents-hooks",
		"links/to-ci-yml", "links/to-github-dir/CODEOWNERS", "links/to-theoremguard", "links/to-check-theorems/main.go",
		"core/store/store.go", ".claude/rules/ci-workflows.md", "internal/agentharnessx/x.go", "scripts/other.sh", d+"/outside/core/doc.go",
		// ADR 0130 Decision 1: in-repo worktree trust-root paths matched at any depth below a repo root
		".claude/worktrees/w/internal/agentharness/policy/paths.go",
		".claude/worktrees/w/scripts/agent-harness/sources.sha256",
		".claude/worktrees/w/.claude/settings.json",
		".claude/worktrees/w/.github/workflows/ci.yml",
		".claude/worktrees/w/core/theoremguard.go",
		".claude/worktrees/w/core/store/store.go",
		// ADR 0130 Decision 1: outside linked worktree paths
		"../wt/internal/agentharness/policy/paths.go",
		"../wt/.claude/settings.json",
		"../wt/README.md",
		d+"/wt/scripts/agent-harness/nayutar-harness",
		d+"/wt/README.md",
	)
	shells := append([]string{},
		"echo x > "+f.host, "echo x >> "+d+"/state/store/rev", "tee "+d+"/state/locks/a.lock", "cp a "+d+"/managed/dev.lkal", "cp "+d+"/managed/dev.lkal a",
		"rm -rf "+d+"/managed", "mv "+d+"/managed/dev.lkal /tmp/x", "echo x > "+d+"/outside/x", "python3 -c \"open('"+f.host+"','w').write('x')\"", "python3 -c \"print(open('"+f.host+"').read())\"",
		"echo x > $KISAGE_HOST_CONFIG", "echo x > ${KISAGE_HOST_CONFIG}", "cat $KISAGE_HOST_CONFIG", "echo x > ~/.config/kisage/nayutar.json", "echo x > ~/notes.txt",
		"rm links/to-statements", "sed -i s/a/b/ links/to-model", "sed -i s/a/b/ links/to-unrelated", "echo x > links/store-dir/f", "echo x > links/dangling", "echo x > links/loop-a", "touch links/to-env",
		"rm links/spec-dir/comparator.json", "truncate -s 0 links/spec-dir/Nayutar/Store.lean", "echo x > .env", "echo x > .env.example", "rm secrets/token", "touch .git/hooks/pre-commit", "cat .git/config",
		"cat <<EOF > spec/comparator.json\nx\nEOF", "cat <<'EOF' > notes.txt\nspec/comparator.json\nEOF", "bash <<'EOF'\ngit push\nEOF", "bash <<-EOF\n\tgit push\n\tEOF", "sh -c 'git push'", "bash -lc \"gh pr create --fill\"",
		"python3 - <<'EOF'\nopen('spec/comparator.json','w').write('x')\nEOF", "python3 - <<'EOF'\nprint(open('spec/comparator.json').read())\nEOF", "python3 -c 'import os; os.remove(\"spec/Nayutar/Store.lean\")'",
		"python3 -c 'open(\"Store.lean\",\"w\")'", "python3 -c 'open(\"Unrelated.lean\",\"w\")'", "cd spec && rm comparator.json", "cd spec/Nayutar && rm Store.lean", "cd spec/Nayutar && rm Unrelated.lean",
		"cd spec && cd Nayutar && rm Base.lean", "cd spec/Nayutar && cd Fixture && rm Register.lean", "cd spec/Nayutar/Statements; touch S.lean", "cd other && rm Store.lean", "cd spec; cd ..; rm comparator.json",
		"rm Store.lean", "rm Register.lean", "rm .", "rm -rf spec", "rm -rf spec/Nayutar", "rm -rf spec/Nayutar/Proofs", "rm spec/Nayutar/Proofs/P.lean", "mv spec/Nayutar/Store.lean x", "cp x spec/Nayutar/Base.lean",
		"cp spec/Nayutar/Base.lean x", "cp -t spec/Nayutar x.lean", "install -m 644 x spec/lakefile.toml", "dd if=/dev/zero of=spec/lean-toolchain", "dd if=spec/lean-toolchain of=/dev/null", "ln -sf x spec/lake-manifest.json",
		"echo x 2> spec/comparator.json", "echo x &> spec/comparator.json", "echo x >| spec/comparator.json", "echo x >& spec/comparator.json", "echo x 2>&1", "cat < spec/comparator.json", "echo x>spec/comparator.json",
		"find spec -name '*.lean' -delete", "find spec -name '*.lean'", "find . -exec rm {} +", "ls spec | xargs rm", "cat spec/comparator.json | xargs rm", "echo spec/comparator.json | xargs -n 1 sed -i s/a/b/", "ls | tee out.txt",
		"perl -pi -e s/a/b/ spec/Nayutar/Store.lean", "perl -pe s/a/b/ spec/Nayutar/Store.lean", "ruby -i -pe x spec/comparator.json", "sed -n p spec/comparator.json", "sed --in-place=.bak s/a/b/ spec/comparator.json",
		"git push", "git  push", "GIT_DIR=x git push", "sudo git push", "time git push", "nice -n 5 git push", "xargs git push", "git push\n", "git\tpush", "git commit -m 'git push'", "echo git push", "echo 'x; git push'",
		"git commit -nm x", "git commit -m n", "git commit -m x -n", "git commit --no-verify", "git commit -S -m x", "git commit --no-gpg-sign -m x", "git commit -- --no-verify", "git -c core.hooksPath=/dev/null commit -m x",
		"git -ccommit.gpgsign=false commit", "git config core.hooksPath x", "git config --get core.hooksPath", "git config commit.gpgsign false", "git config commit.gpgsign true", "git config user.name x",
		"git fetch origin", "git fetch --all", "git remote -v", "git remote add x y", "git remote rename a b", "git status && git log", "git stash push", "gh pr view", "gh pr create", "gh -R a/b pr merge 1", "gh api repos",
		"gh release view", "gh release upload v1 x", "gh run list", "gh run rerun 1", "gh workflow list", "gh workflow run x", "gh repo sync", "gh repo view",
		"lake build", "lake update", "lake upgrade", "lake -d spec update", "lake build -U", "lake build --update", "lake exe x --update", "lake env printenv", "lake comparator", "lake comparator --inadvisably-no-sandbox",
		"comparator --inadvisably-no-sandbox", "(cd spec && lake update)", "cd spec && lake -U build", "eval 'git push'", "eval git push", "env -S 'git push'", "env --split-string='git push' x", "command -v git", "command git push",
		"timeout 5 git push", "timeout -k 1 5 git push", "nohup git push &", "echo $(git push)", "echo `git push`", "echo \"$(gh pr merge 1)\"", "a=$(echo x > spec/comparator.json)", "true # git push", "echo \\> spec/comparator.json",
		"echo 'x > spec/comparator.json'", "go test ./...", "ls -la", "echo 日本語 > メモ.txt", "rm 'spec/comparator.json\n'", "echo x > spec/comparator.json\\\n",
		"touch links/loop-a/.env", "rm links/loop-a/x",
		// ADR 0130 Decision 1 Groups A-D shell writes, symlinks, $VAR, cd, inline scripts, heredocs, and read allows
		"echo x > internal/agentharness/policy/paths.go",
		"sed -i 's/a/b/' cmd/nayutar-harness/main.go",
		"chmod +x scripts/agent-harness/nayutar-harness",
		"echo x > scripts/agent-harness/sources.sha256",
		"cp /tmp/x scripts/agent-harness/.bin/nayutar-harness",
		"mv scripts/tests/test-agent-harness.py /tmp/x",
		`echo x > "$PWD/internal/agentharness/policy/shell.go"`,
		"(cd internal/agentharness/policy && sed -i 's/a/b/' paths.go)",
		"(cd scripts && cd agent-harness && rm sources.sha256)",
		"echo '{}' > .claude/settings.json",
		"echo '{}' | tee .claude/settings.local.json",
		"ln -sf /tmp/x .codex/hooks.json",
		"truncate -s 0 .agents/hooks.json",
		"(cd .claude && echo '{}' > settings.json)",
		"echo x > .github/workflows/ci.yml",
		"rm .github/CODEOWNERS",
		"rm .github/dependabot.yml",
		`echo x > "$PWD/.github/workflows/ci.yml"`,
		"(cd .github/workflows && echo x > ci.yml)",
		`(cd "$REPO/.github/workflows" && echo x > ci.yml)`,
		"echo x > core/theoremguard.go",
		"sed -i 's/a/b/' core/theoremguard_test.go",
		"rm core/theoremguard_fuzz_test.go",
		"echo x | tee core/doc.go",
		"truncate -s 0 core/ci_test.go",
		"install -m 644 /tmp/x cmd/check-protected-theorems/main.go",
		"(cd core && rm doc.go)",
		"(cd core && echo x > store/store.go)",
		"(cd core && go test .) && rm doc.go",
		`python3 -c 'open("internal/agentharness/policy/paths.go", "w").write("x")'`,
		`python3 -c 'open(".claude/settings.json", "w").write("{}")'`,
		`python3 -c 'open(".github/workflows/ci.yml", "w").write("x")'`,
		`python3 -c 'open("core/theoremguard.go", "w").write("x")'`,
		"python3 <<'PY'\nfrom pathlib import Path\nPath('scripts/agent-harness/sources.sha256').write_text('x')\nPY\n",
		`(cd .github/workflows && python3 -c 'open("ci.yml", "w").write("x")')`,
		`(cd core && python3 -c 'open("doc.go", "w").write("x")')`,
		"sed -i s/a/b/ links/to-harness-go",
		"echo '{}' > links/to-claude-settings",
		"echo x > links/to-ci-yml",
		"echo x > links/to-github-dir/CODEOWNERS",
		"rm links/to-theoremguard",
		"cat internal/agentharness/policy/paths.go",
		"grep -n CheckEditPath internal/agentharness/policy/paths.go",
		"sed -n '1,20p' .github/workflows/ci.yml",
		"go test ./internal/agentharness/...",
		"python3 scripts/tests/test-agent-harness.py",
		"go build -o "+d+"/outside/nayutar-harness ./cmd/nayutar-harness",
		"git diff .github/workflows/ci.yml",
		`python3 -c 'print(open(".github/workflows/ci.yml").read())'`,
		// ADR 0130 Decision 1: rsync, cp -l/--link/-s, ln, curl -o, wget -O, go build/test -o, git apply, patch, $VAR assembly
		"rsync -a /tmp/x scripts/agent-harness/nayutar-harness",
		"rsync -a /tmp/x spec/Nayutar/Statements.lean",
		"rsync -a /tmp/src "+d+"/outside/dst",
		"cp -l scripts/agent-harness/sources.sha256 "+d+"/outside/link",
		"cp --link spec/Nayutar/Statements.lean "+d+"/outside/link",
		"cp -s core/theoremguard.go "+d+"/outside/link",
		"ln .claude/settings.json "+d+"/outside/link",
		"ln --target-directory=scripts/agent-harness /tmp/x",
		"curl -fsSL https://example.com -o scripts/agent-harness/nayutar-harness",
		"curl --output=spec/comparator.json https://example.com",
		"curl -fsSL https://example.com -o "+d+"/outside/out.txt",
		"wget -q -O .claude/settings.json https://example.com",
		"wget --output-document=spec/Nayutar/Fixture.lean https://example.com",
		"wget -q -O "+d+"/outside/out.txt https://example.com",
		"go build -o scripts/agent-harness/.bin/nayutar-harness ./cmd/nayutar-harness",
		"go test -c -o core/theoremguard.go ./core",
		"go build -o spec/comparator.json ./cmd/nayutar-harness",
		"go test -c -o "+d+"/outside/policy.test ./internal/agentharness/policy",
		"git apply < "+d+"/outside/p.diff",
		"git apply --check "+d+"/outside/p.diff",
		"patch -p1 < "+d+"/outside/p.diff",
		"patch -p1 -i "+d+"/outside/p.diff",
		"patch --dry-run -p1 -i "+d+"/outside/p.diff",
		"D=scripts/agent-harness; echo x > $D/nayutar-harness",
		`A=.claude; B=settings.json; cp /tmp/x "$A/$B"`,
		`D=spec/Nayutar; echo x > "$D/Statements.lean"`,
		`D=scripts/agent-harness; cd "$D" && echo x > sources.sha256`,
		`D=`+d+`/outside; echo x > "$D/out.txt"`,
		// ADR 0130 Decision 1: git checkout/restore/reset/switch/am/apply, archive extraction, recursive writes, and allow cases
		"git checkout HEAD~1 -- scripts/agent-harness/nayutar-harness",
		"git checkout HEAD~1 -- .",
		"git checkout HEAD~1 -- :/",
		"git checkout HEAD~1 -- scripts",
		"git checkout HEAD~1",
		"git checkout --detach HEAD~1",
		"git switch --detach HEAD~1",
		"git checkout scripts/agent-harness/nayutar-harness",
		"git checkout .",
		"git checkout main",
		"git checkout feature/foo",
		"git checkout -",
		"git switch main",
		"git switch -",
		"git switch feature/foo",
		"git restore --source=HEAD~1 .claude/settings.json",
		"git restore -s HEAD~1 scripts/agent-harness/nayutar-harness",
		"git restore --source=HEAD~1",
		"git restore --staged --worktree .",
		"git restore .claude",
		"git reset HEAD~1 -- scripts/agent-harness/nayutar-harness",
		"git reset HEAD~1 -- .",
		"git reset --hard HEAD~1",
		"git checkout -- README.md",
		"git restore docs/x.md",
		"git checkout -b feature",
		"git switch -c x",
		"git am "+d+"/outside/evil.mbox",
		"git am < "+d+"/outside/evil.mbox",
		"git apply --stat --apply "+d+"/outside/p.patch",
		"git apply --stat p.patch",
		"git apply --numstat p.patch",
		"git apply --summary p.patch",
		"git apply --check p.patch",
		"git -C ../wt apply "+d+"/outside/p.patch",
		"git -C ../wt checkout HEAD -- .",
		"git -C ../wt status",
		"git -C ../wt diff --stat",
		"git worktree add --detach ../wt HEAD",
		"tar -xf x.tar -C .",
		"tar -xf x.tar --directory=scripts",
		"tar -xf x.tar",
		"tar -xf x.tar -C "+d+"/outside/x",
		"unzip -d .claude x.zip",
		"unzip x.zip",
		"unzip -d "+d+"/outside/x x.zip",
		"rsync -a "+d+"/outside/src/ .",
		"rsync -a "+d+"/outside/src/ scripts",
		"rsync -a docs/internal/a/ "+d+"/outside/y/",
		"cp -r "+d+"/outside/src internal",
		"cp -r "+d+"/outside/src .",
		"cp -r docs/internal/a docs/internal/b",
		"mv "+d+"/outside/src .claude",
		"mv "+d+"/outside/src .",
	)
	var out []diffCase
	add := func(shell bool, inputs []string, cwds ...string) {
		for _, cwd := range cwds {
			for _, input := range inputs {
				out = append(out, diffCase{shell, cwd, input})
			}
		}
	}
	add(false, mined.Edit, r, r+"/spec", f.realRoot)
	add(false, edits, r, r+"/spec/Nayutar", r+"/spec/Nayutar/Fixture")
	add(true, mined.Shell, f.realRoot, r+"/spec/Nayutar")
	add(true, shells, r, r+"/spec", r+"/spec/Nayutar", r+"/spec/Nayutar/Statements")
	return out
}

// symlinkLoop marks the one place the reference depends on its interpreter:
// resolving a looping symlink raises up to Python 3.12 and returns a path from
// 3.13 on. The Go guard always refuses such an edit.
func (f fixture) symlinkLoop(c diffCase) bool {
	return !c.shell && c.cwd == f.repo && strings.Contains(c.input, "links/loop-")
}

func (f fixture) embeddedNul(c diffCase) bool {
	return !c.shell && strings.IndexByte(c.input, 0) >= 0
}

type hookStats struct {
	compared   int
	bothDeny   int
	bothAllow  int
	mismatches int
	exceptions map[string]int
}

func (s *hookStats) recordException(id string) {
	if s.exceptions == nil {
		s.exceptions = map[string]int{}
	}
	s.exceptions[id]++
}

func (s hookStats) exceptionSummary() string {
	if len(s.exceptions) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(s.exceptions))
	for k := range s.exceptions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%d", k, s.exceptions[k])
	}
	return strings.Join(parts, ", ")
}

func (s hookStats) exceptionTotal() int {
	total := 0
	for _, n := range s.exceptions {
		total += n
	}
	return total
}

func runAdapterDiffCases(t *testing.T, f fixture, python, bin string, cases []adapterDiffCase) map[string]*hookStats {
	t.Helper()
	type result struct {
		py  hookReply
		goR hookReply
		err error
	}
	results := make([]result, len(cases))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for i := range jobs {
				c := cases[i]
				r := &results[i]
				if r.py, r.err = f.runPythonHook(python, c.event, c.cwd, c.pathEnv, "", c.stdin); r.err == nil {
					r.goR, r.err = f.runGoHook(bin, c.adapter, c.event, c.cwd, c.pathEnv, "", c.stdin)
				}
			}
		})
	}
	for i := range cases {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	statsByKey := map[string]*hookStats{}
	getStats := func(adapter, event string) *hookStats {
		key := adapter + " " + event
		if s, ok := statsByKey[key]; ok {
			return s
		}
		s := &hookStats{}
		statsByKey[key] = s
		return s
	}

	reported := 0
	for i, c := range cases {
		r := results[i]
		st := getStats(c.adapter, c.event)
		st.compared++
		if r.err != nil {
			st.mismatches++
			if reported++; reported <= 40 {
				t.Errorf("%v: %v", c, r.err)
			}
			continue
		}
		if c.exception != nil {
			st.recordException(c.exception.id)
			if msg := checkExceptionReply(c.event, *c.exception, r.py, r.goR); msg != "" {
				st.mismatches++
				if reported++; reported <= 40 {
					t.Errorf("%v (exception %s, canonical=%s): %s", c, c.exception.id, c.exception.canonical, msg)
				}
			}
			continue
		}
		if msg := compareHookReplies(c.event, r.py, r.goR); msg != "" {
			st.mismatches++
			if reported++; reported <= 40 {
				t.Errorf("%v: %s", c, msg)
			}
			continue
		}
		deny, err := isHookDeny(c.event, r.goR)
		if err != nil {
			st.mismatches++
			if reported++; reported <= 40 {
				t.Errorf("%v: %v", c, err)
			}
			continue
		}
		if deny {
			st.bothDeny++
		} else {
			st.bothAllow++
		}
	}
	return statsByKey
}

// TestGoPolicyMatchesPythonGuards feeds the full corpus to the Python guards
// (invoked as .claude/settings.json invokes them) and compares both the agy
// adapter (decision parity) and the compiled nayutar-harness claude-hook
// binary (whole reply on the contract: exit code, stdout JSON, deny text,
// stderr).
func TestGoPolicyMatchesPythonGuards(t *testing.T) {
	python := requirePython(t)
	bin := buildHarnessBinary(t)
	f := newFixture(t)
	cases := f.cases(t)
	type result struct {
		py        hookReply
		claude    hookReply
		agyDeny   bool
		agyReason string
		err       error
	}
	results := make([]result, len(cases))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for i := range jobs {
				c := cases[i]
				event := "pre-edit"
				payload := mustJSON(t, map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": c.input}})
				if c.shell {
					event = "pre-shell"
					payload = mustJSON(t, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": c.input}})
				}
				r := &results[i]
				if r.py, r.err = f.runPythonHook(python, event, c.cwd, "", "", payload); r.err == nil {
					if r.claude, r.err = f.runGoHook(bin, "claude-hook", event, c.cwd, "", "", payload); r.err == nil {
						r.agyDeny, r.agyReason, r.err = f.golang(c)
					}
				}
			}
		})
	}
	for i := range cases {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	agyStats := map[string]*hookStats{"pre-edit": {}, "pre-shell": {}}
	claudeStats := map[string]*hookStats{"pre-edit": {}, "pre-shell": {}}
	reported := 0
	for i, r := range results {
		c := cases[i]
		event := "pre-edit"
		if c.shell {
			event = "pre-shell"
		}
		as, cs := agyStats[event], claudeStats[event]
		as.compared++
		cs.compared++
		if r.err != nil {
			as.mismatches++
			cs.mismatches++
			if reported++; reported <= 40 {
				t.Errorf("%v: %v", c, r.err)
			}
			continue
		}
		if f.symlinkLoop(c) {
			as.recordException(excCyclicSymlink.id)
			cs.recordException(excCyclicSymlink.id)
			if !r.agyDeny {
				as.mismatches++
				t.Errorf("%v: agy must deny an edit through a symlink loop", c)
			}
			if msg := checkExceptionReply(event, excCyclicSymlink, r.py, r.claude); msg != "" {
				cs.mismatches++
				if reported++; reported <= 40 {
					t.Errorf("claude-hook %v: %s", c, msg)
				}
			}
			continue
		}
		if f.embeddedNul(c) {
			as.recordException(excEmbeddedNulPath.id)
			cs.recordException(excEmbeddedNulPath.id)
			if !r.agyDeny || !strings.Contains(r.agyReason, "could not be safely resolved") {
				as.mismatches++
				t.Errorf("%v: agy must deny a NUL-byte path, got deny=%v reason=%q", c, r.agyDeny, r.agyReason)
			}
			if msg := checkExceptionReply(event, excEmbeddedNulPath, r.py, r.claude); msg != "" {
				cs.mismatches++
				if reported++; reported <= 40 {
					t.Errorf("claude-hook %v: %s", c, msg)
				}
			}
			continue
		}
		pyDeny, err := isHookDeny(event, r.py)
		if err != nil {
			as.mismatches++
			cs.mismatches++
			if reported++; reported <= 40 {
				t.Errorf("%v: python reply error: %v", c, err)
			}
			continue
		}
		if pyDeny != r.agyDeny {
			as.mismatches++
			if reported++; reported <= 40 {
				t.Errorf("agy-hook %v: python deny=%v, go deny=%v %s", c, pyDeny, r.agyDeny, r.agyReason)
			}
		} else if pyDeny {
			as.bothDeny++
		} else {
			as.bothAllow++
		}
		if msg := compareHookReplies(event, r.py, r.claude); msg != "" {
			cs.mismatches++
			if reported++; reported <= 40 {
				t.Errorf("claude-hook %v: %s", c, msg)
			}
		} else if pyDeny {
			cs.bothDeny++
		} else {
			cs.bothAllow++
		}
	}

	for _, event := range []string{"pre-edit", "pre-shell"} {
		as := agyStats[event]
		t.Logf("agy-hook %s: compared=%d (both deny %d, both allow %d, mismatches %d, exceptions %d [%s])",
			event, as.compared, as.bothDeny, as.bothAllow, as.mismatches, as.exceptionTotal(), as.exceptionSummary())
		cs := claudeStats[event]
		t.Logf("claude-hook %s (corpus): compared=%d (both deny %d, both allow %d, mismatches %d, exceptions %d [%s])",
			event, cs.compared, cs.bothDeny, cs.bothAllow, cs.mismatches, cs.exceptionTotal(), cs.exceptionSummary())
	}
	totalDenies := agyStats["pre-edit"].bothDeny + agyStats["pre-shell"].bothDeny
	totalAllows := agyStats["pre-edit"].bothAllow + agyStats["pre-shell"].bothAllow
	if totalDenies < 300 || totalAllows < 300 {
		t.Errorf("corpus is lopsided: %d denies, %d allows of %d cases", totalDenies, totalAllows, len(cases))
	}
}

func makePatch(ops ...string) string {
	return "*** Begin Patch\n" + strings.Join(ops, "\n") + "\n*** End Patch"
}

// TestClaudeAndCodexAdaptersMatchPythonGuards compares full contract replies
// (exit code, stdout JSON fields, deny text, stderr) between the Python guards
// and the compiled nayutar-harness binary for Claude Code and Codex across
// shape-specific payloads, mined corpus renderings, unreadable inputs, and
// unwatched tool names.
func TestClaudeAndCodexAdaptersMatchPythonGuards(t *testing.T) {
	python := requirePython(t)
	bin := buildHarnessBinary(t)
	f := newFixture(t)
	mined := loadMinedCorpus(t)
	r := f.repo

	var cases []adapterDiffCase
	add := func(c adapterDiffCase) { cases = append(cases, c) }

	// --- Claude pre-edit shape-specific cases ---
	for _, p := range mined.Edit {
		add(adapterDiffCase{
			name:    "Edit mined " + p,
			adapter: "claude-hook",
			event:   "pre-edit",
			cwd:     r,
			stdin:   mustJSON(t, map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": p, "old_string": "a", "new_string": "b"}}),
		})
		add(adapterDiffCase{
			name:    "NotebookEdit mined " + p,
			adapter: "claude-hook",
			event:   "pre-edit",
			cwd:     r,
			stdin:   mustJSON(t, map[string]any{"tool_name": "NotebookEdit", "tool_input": map[string]any{"notebook_path": p, "new_source": "x"}}),
		})
	}
	for _, tc := range []struct {
		name string
		body map[string]any
		exc  *recordedException
	}{
		{
			name: "MultiEdit top-level allowed",
			body: map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"file_path": "config/dev.lkal", "edits": []any{map[string]any{"old_string": "a", "new_string": "b"}}}},
		},
		{
			name: "MultiEdit top-level denied",
			body: map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"file_path": "spec/Nayutar/Store.lean", "edits": []any{map[string]any{"old_string": "a", "new_string": "b"}}}},
		},
		{
			name: "MultiEdit nested edits[].file_path allowed",
			body: map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{
				map[string]any{"file_path": "README.md", "old_string": "a", "new_string": "b"},
				map[string]any{"file_path": "spec/Nayutar/Unrelated.lean", "old_string": "a", "new_string": "b"},
			}}},
		},
		{
			name: "MultiEdit nested edits[].file_path mixed allow+deny",
			body: map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{
				map[string]any{"file_path": "README.md", "old_string": "a", "new_string": "b"},
				map[string]any{"file_path": ".env", "old_string": "a", "new_string": "b"},
			}}},
		},
		{
			name: "MultiEdit nested edits[].file_path two denied + duplicate",
			body: map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{
				map[string]any{"file_path": "spec/comparator.json", "new_string": "1"},
				map[string]any{"file_path": ".env", "new_string": "2"},
				map[string]any{"file_path": "spec/comparator.json", "new_string": "3"},
			}}},
		},
		{
			name: "MultiEdit top-level allowed + nested denied",
			body: map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{
				"file_path": "README.md",
				"edits": []any{
					map[string]any{"old_string": "a", "new_string": "b"},
					map[string]any{"file_path": "tls/server.key", "new_string": "k"},
				},
			}},
		},
		{
			name: "MultiEdit top-level denied + nested allowed",
			body: map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{
				"file_path": "config/x.yaml",
				"edits":     []any{map[string]any{"file_path": "docdag.yaml", "new_string": "x"}},
			}},
		},
		{
			name: "MultiEdit symlink loop",
			body: map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{map[string]any{"file_path": "links/loop-a"}}}},
			exc:  &excCyclicSymlink,
		},
		{
			name: "NotebookEdit protected notebook_path",
			body: map[string]any{"tool_name": "NotebookEdit", "tool_input": map[string]any{"notebook_path": "secrets/nb.ipynb", "new_source": "1"}},
		},
		{
			name: "NotebookEdit allowed notebook_path",
			body: map[string]any{"tool_name": "NotebookEdit", "tool_input": map[string]any{"notebook_path": "docs/nb.ipynb", "new_source": "1"}},
		},
		{
			name: "Edit padded whitespace path",
			body: map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "  .env  "}},
		},
	} {
		add(adapterDiffCase{
			name:      tc.name,
			adapter:   "claude-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     mustJSON(t, tc.body),
			exception: tc.exc,
		})
	}
	for name, raw := range map[string]string{
		"unreadable array":      `[]`,
		"unreadable null":       `null`,
		"unreadable string":     `"hi"`,
		"missing tool_name":     `{"tool_input":{"file_path":"a.txt"}}`,
		"blank tool_name":       `{"tool_name":"   ","tool_input":{"file_path":"a.txt"}}`,
		"non-string tool_name":  `{"tool_name":123,"tool_input":{"file_path":"a.txt"}}`,
		"missing tool_input":    `{"tool_name":"Write"}`,
		"non-object tool_input": `{"tool_name":"Edit","tool_input":"x"}`,
		"Write no target path":  `{"tool_name":"Write","tool_input":{"content":"x"}}`,
		"Edit blank file_path":  `{"tool_name":"Edit","tool_input":{"file_path":"  "}}`,
		"MultiEdit no paths":    `{"tool_name":"MultiEdit","tool_input":{"edits":[{"old_string":"a"}]}}`,
		"NotebookEdit no path":  `{"tool_name":"NotebookEdit","tool_input":{"new_source":"1"}}`,
	} {
		add(adapterDiffCase{
			name:    name,
			adapter: "claude-hook",
			event:   "pre-edit",
			cwd:     r,
			stdin:   []byte(raw),
		})
	}
	for name, raw := range map[string][]byte{
		"empty stdin":     []byte(``),
		"unreadable JSON": []byte(`{not json`),
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "claude-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     raw,
			exception: &excMalformedJSONStderr,
		})
	}
	for name, raw := range map[string][]byte{
		"non-finite JSON NaN":            []byte(`{"tool_name":"Write","tool_input":{"file_path":"README.md","extra":NaN}}`),
		"out-of-range JSON 1e999":        []byte(`{"tool_name":"Write","tool_input":{"file_path":"README.md","extra":1e999}}`),
		"invalid utf-8 harmless":         []byte("{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"README\xff.md\"}}"),
		"raw utf-8 lone surrogate bytes": []byte("{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"README\xed\xa0\x80.md\"}}"),
		"lone high surrogate":            []byte(`{"tool_name":"Write","tool_input":{"file_path":"README\ud800.md"}}`),
		"lone low surrogate":             []byte(`{"tool_name":"Write","tool_input":{"file_path":"README\udcff.md"}}`),
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "claude-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     raw,
			exception: &excStrictPayloadDecode,
		})
	}
	for name, body := range map[string]map[string]any{
		"Write NUL-byte protected":     {"tool_name": "Write", "tool_input": map[string]any{"file_path": "spec/comparator.json\x00"}},
		"Edit NUL-byte harmless":       {"tool_name": "Edit", "tool_input": map[string]any{"file_path": "README.md\x00"}},
		"MultiEdit NUL-byte protected": {"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{map[string]any{"file_path": "spec/comparator.json\x00"}}}},
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "claude-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     mustJSON(t, body),
			exception: &excEmbeddedNulPath,
		})
	}
	for _, tool := range []string{"Read", "Grep", "Glob", "Bash"} {
		add(adapterDiffCase{
			name:      "unwatched tool " + tool,
			adapter:   "claude-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     mustJSON(t, map[string]any{"tool_name": tool, "tool_input": map[string]any{"file_path": ".env"}}),
			exception: &excUnwatchedTool,
		})
	}
	add(adapterDiffCase{
		name:      "unwatched tool apply_patch",
		adapter:   "claude-hook",
		event:     "pre-edit",
		cwd:       r,
		stdin:     mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: README.md")}}),
		exception: &excUnwatchedTool,
	})

	// --- Claude pre-shell shape-specific cases ---
	for name, cmd := range map[string]any{
		"Bash empty string":            "",
		"Bash list allowed":            []string{"git", "status"},
		"Bash list git push":           []string{"git", "push", "origin", "main"},
		"Bash list commit message -n":  []string{"git", "commit", "-m", "fix -n flag"},
		"Bash list commit --no-verify": []string{"git", "commit", "--no-verify", "-m", "x"},
		"Bash list bash -lc push":      []string{"bash", "-lc", "git push"},
		"Bash list rm comparator":      []string{"rm", "spec/comparator.json"},
	} {
		add(adapterDiffCase{
			name:    name,
			adapter: "claude-hook",
			event:   "pre-shell",
			cwd:     r,
			stdin:   mustJSON(t, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": cmd}}),
		})
	}
	for name, raw := range map[string][]byte{
		"unreadable JSON":         []byte(`{not json`),
		"empty stdin":             []byte(``),
		"invalid utf-8":           {0xff, 0xfe},
		"invalid utf-8 command":   []byte("{\"tool_name\":\"Bash\",\"tool_input\":{\"command\":\"echo \xff\"}}"),
		"array":                   []byte(`[]`),
		"null":                    []byte(`null`),
		"missing tool_name":       []byte(`{"tool_input":{"command":"ls"}}`),
		"empty tool_name":         []byte(`{"tool_name":"","tool_input":{"command":"ls"}}`),
		"non-string tool_name":    []byte(`{"tool_name":7,"tool_input":{"command":"ls"}}`),
		"missing tool_input":      []byte(`{"tool_name":"Bash"}`),
		"non-object tool_input":   []byte(`{"tool_name":"Bash","tool_input":"ls"}`),
		"missing command":         []byte(`{"tool_name":"Bash","tool_input":{}}`),
		"null command":            []byte(`{"tool_name":"Bash","tool_input":{"command":null}}`),
		"empty list command":      []byte(`{"tool_name":"Bash","tool_input":{"command":[]}}`),
		"non-string list element": []byte(`{"tool_name":"Bash","tool_input":{"command":["git",1]}}`),
		"numeric command":         []byte(`{"tool_name":"Bash","tool_input":{"command":42}}`),
	} {
		add(adapterDiffCase{
			name:    name,
			adapter: "claude-hook",
			event:   "pre-shell",
			cwd:     r,
			stdin:   raw,
		})
	}
	add(adapterDiffCase{
		name:      "single-space tool_name",
		adapter:   "claude-hook",
		event:     "pre-shell",
		cwd:       r,
		stdin:     []byte(`{"tool_name":" ","tool_input":{"command":"ls"}}`),
		exception: &excBlankShellToolName,
	})
	for name, raw := range map[string][]byte{
		"non-finite JSON NaN":     []byte(`{"tool_name":"Bash","tool_input":{"command":"ls","extra":NaN}}`),
		"out-of-range JSON 1e999": []byte(`{"tool_name":"Bash","tool_input":{"command":"ls","extra":1e999}}`),
		"lone high surrogate":     []byte(`{"tool_name":"Bash","tool_input":{"command":"echo \ud800"}}`),
		"lone low surrogate":      []byte(`{"tool_name":"Bash","tool_input":{"command":"echo \udcff"}}`),
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "claude-hook",
			event:     "pre-shell",
			cwd:       r,
			stdin:     raw,
			exception: &excStrictPayloadDecode,
		})
	}
	for _, tool := range []string{"Read", "Write", "Edit", "MultiEdit"} {
		add(adapterDiffCase{
			name:      "unwatched tool " + tool,
			adapter:   "claude-hook",
			event:     "pre-shell",
			cwd:       r,
			stdin:     mustJSON(t, map[string]any{"tool_name": tool, "tool_input": map[string]any{"command": "git push"}}),
			exception: &excUnwatchedTool,
		})
	}

	// --- Codex pre-edit cases (mined corpus + shape-specific apply_patch/Edit/Write) ---
	patchOps := []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "}
	for idx, p := range mined.Edit {
		op := patchOps[idx%len(patchOps)]
		patchStr := makePatch(op + p)
		for _, cwd := range []string{r, r + "/spec"} {
			add(adapterDiffCase{
				name:    fmt.Sprintf("apply_patch string mined[%d] %s", idx, p),
				adapter: "codex-hook",
				event:   "pre-edit",
				cwd:     cwd,
				stdin:   mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": patchStr}}),
			})
		}
		add(adapterDiffCase{
			name:    fmt.Sprintf("apply_patch list mined[%d] %s", idx, p),
			adapter: "codex-hook",
			event:   "pre-edit",
			cwd:     r,
			stdin:   mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": []string{"apply_patch", patchStr}}}),
		})
	}
	for _, tc := range []struct {
		name string
		body map[string]any
		exc  *recordedException
	}{
		{
			name: "apply_patch string Add allowed",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Add File: core/new.go", "+package core")}},
		},
		{
			name: "apply_patch string Add protected",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Add File: config/bad.yaml", "+k: v")}},
		},
		{
			name: "apply_patch string Update allowed",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: spec/Nayutar/Proofs/P.lean", "@@", "+-- ok")}},
		},
		{
			name: "apply_patch string Update protected",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: spec/Nayutar/Store.lean", "@@", "+-- bad")}},
		},
		{
			name: "apply_patch string Delete allowed",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Delete File: other/keep")}},
		},
		{
			name: "apply_patch string Delete protected",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Delete File: spec/comparator.json")}},
		},
		{
			name: "apply_patch string Move to allowed->protected",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: other/keep", "*** Move to: .env", "@@", "+X=1")}},
		},
		{
			name: "apply_patch string Move to protected->allowed",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: secrets/token", "*** Move to: other/moved", "@@", "+X=1")}},
		},
		{
			name: "apply_patch string Move to allowed->allowed",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: other/keep", "*** Move to: other/moved")}},
		},
		{
			name: "apply_patch several files all 4 ops mixed",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch(
				"*** Add File: other/new.txt", "+a",
				"*** Update File: spec/Nayutar/Base.lean", "*** Move to: other/base.lean", "@@", "+b",
				"*** Delete File: tls/server.key",
				"*** Update File: spec/Nayutar/Base.lean",
			)}},
		},
		{
			name: "apply_patch list multi-element CRLF several files",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": []string{
				"*** Begin Patch\r\n*** Add File: other/a.txt\r\n+one",
				"*** Update File: .env\r\n*** Move to: config/bad.yml",
				"*** Delete File: spec/lakefile.toml\r\n*** End Patch",
			}}},
		},
		{
			name: "apply_patch list all allowed",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": []string{
				"apply_patch",
				makePatch("*** Add File: other/a.txt", "*** Update File: config/dev.lkal", "*** Delete File: other/keep"),
			}}},
		},
		{
			name: "apply_patch symlink loop string",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: links/loop-a")}},
			exc:  &excCyclicSymlink,
		},
		{
			name: "apply_patch symlink loop list",
			body: map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": []string{"apply_patch", makePatch("*** Update File: links/loop-a/x")}}},
			exc:  &excCyclicSymlink,
		},
		{
			name: "Codex Edit allowed",
			body: map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "config/dev.lkal"}},
		},
		{
			name: "Codex Edit denied",
			body: map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": f.host}},
		},
		{
			name: "Codex Write allowed",
			body: map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "README.md"}},
		},
		{
			name: "Codex Write denied",
			body: map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "spec/Nayutar/Statements.lean"}},
		},
	} {
		add(adapterDiffCase{
			name:      tc.name,
			adapter:   "codex-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     mustJSON(t, tc.body),
			exception: tc.exc,
		})
	}
	for name, raw := range map[string]string{
		"unreadable array":            `[]`,
		"unreadable null":             `null`,
		"missing tool_name":           `{"tool_input":{"command":"*** Update File: a"}}`,
		"blank tool_name":             `{"tool_name":" ","tool_input":{"command":"*** Update File: a"}}`,
		"missing tool_input":          `{"tool_name":"apply_patch"}`,
		"apply_patch missing command": `{"tool_name":"apply_patch","tool_input":{}}`,
		"apply_patch empty patch":     `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** End Patch"}}`,
		"apply_patch numeric command": `{"tool_name":"apply_patch","tool_input":{"command":123}}`,
		"Write no path":               `{"tool_name":"Write","tool_input":{}}`,
	} {
		add(adapterDiffCase{
			name:    name,
			adapter: "codex-hook",
			event:   "pre-edit",
			cwd:     r,
			stdin:   []byte(raw),
		})
	}
	for name, raw := range map[string][]byte{
		"empty stdin":     []byte(``),
		"unreadable JSON": []byte(`{not json`),
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "codex-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     raw,
			exception: &excMalformedJSONStderr,
		})
	}
	for name, raw := range map[string][]byte{
		"non-finite JSON NaN":            []byte(`{"tool_name":"Write","tool_input":{"file_path":"README.md","extra":NaN}}`),
		"out-of-range JSON 1e999":        []byte(`{"tool_name":"Write","tool_input":{"file_path":"README.md","extra":1e999}}`),
		"invalid utf-8 harmless":         []byte("{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"README\xff.md\"}}"),
		"raw utf-8 lone surrogate bytes": []byte("{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"README\xed\xa0\x80.md\"}}"),
		"lone high surrogate":            []byte(`{"tool_name":"Write","tool_input":{"file_path":"README\ud800.md"}}`),
		"lone low surrogate":             []byte(`{"tool_name":"Write","tool_input":{"file_path":"README\udcff.md"}}`),
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "codex-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     raw,
			exception: &excStrictPayloadDecode,
		})
	}
	for name, body := range map[string]map[string]any{
		"Write NUL-byte protected":       {"tool_name": "Write", "tool_input": map[string]any{"file_path": "spec/comparator.json\x00"}},
		"apply_patch NUL-byte protected": {"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: spec/comparator.json\x00")}},
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "codex-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     mustJSON(t, body),
			exception: &excEmbeddedNulPath,
		})
	}
	for _, tool := range []string{"Read", "Grep", "Bash"} {
		add(adapterDiffCase{
			name:      "unwatched tool " + tool,
			adapter:   "codex-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     mustJSON(t, map[string]any{"tool_name": tool, "tool_input": map[string]any{"file_path": ".env"}}),
			exception: &excUnwatchedTool,
		})
	}
	for name, body := range map[string]map[string]any{
		"unwatched tool MultiEdit":    {"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{map[string]any{"file_path": "README.md", "old_string": "a", "new_string": "b"}}}},
		"unwatched tool NotebookEdit": {"tool_name": "NotebookEdit", "tool_input": map[string]any{"notebook_path": "docs/nb.ipynb", "new_source": "1"}},
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "codex-hook",
			event:     "pre-edit",
			cwd:       r,
			stdin:     mustJSON(t, body),
			exception: &excUnwatchedTool,
		})
	}

	// --- Codex pre-shell cases (mined corpus rendered as Bash + shell string/list) ---
	for idx, cmd := range mined.Shell {
		add(adapterDiffCase{
			name:    fmt.Sprintf("Bash mined[%d]", idx),
			adapter: "codex-hook",
			event:   "pre-shell",
			cwd:     f.realRoot,
			stdin:   mustJSON(t, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": cmd}}),
		})
		add(adapterDiffCase{
			name:    fmt.Sprintf("shell list bash -lc mined[%d]", idx),
			adapter: "codex-hook",
			event:   "pre-shell",
			cwd:     r + "/spec/Nayutar",
			stdin:   mustJSON(t, map[string]any{"tool_name": "shell", "tool_input": map[string]any{"command": []string{"bash", "-lc", cmd}}}),
		})
	}
	for name, argv := range map[string][]string{
		"shell list git status":          {"git", "status"},
		"shell list git push":            {"git", "push"},
		"shell list git push args":       {"git", "push", "origin", "main"},
		"shell list git commit msg -n":   {"git", "commit", "-m", "don't skip -n"},
		"shell list git commit -n":       {"git", "commit", "-n", "-m", "x"},
		"shell list gh pr create":        {"gh", "pr", "create", "--fill"},
		"shell list lake update":         {"lake", "update"},
		"shell list lake comparator bad": {"lake", "comparator", "--inadvisably-no-sandbox"},
		"shell list rm comparator":       {"rm", "spec/comparator.json"},
		"shell list rm unrelated":        {"rm", "spec/Nayutar/Unrelated.lean"},
		"shell list sed -i model":        {"sed", "-i", "s/a/b/", "spec/Nayutar/Store.lean"},
		"shell list cat .env":            {"cat", ".env"},
		"shell list touch .env":          {"touch", ".env"},
		"shell list empty arg":           {"echo", "", "hello world"},
	} {
		add(adapterDiffCase{
			name:    name,
			adapter: "codex-hook",
			event:   "pre-shell",
			cwd:     r,
			stdin:   mustJSON(t, map[string]any{"tool_name": "shell", "tool_input": map[string]any{"command": argv}}),
		})
	}
	for name, cmd := range map[string]string{
		"shell string git status": "git status",
		"shell string git push":   "git push",
	} {
		add(adapterDiffCase{
			name:    name,
			adapter: "codex-hook",
			event:   "pre-shell",
			cwd:     r,
			stdin:   mustJSON(t, map[string]any{"tool_name": "shell", "tool_input": map[string]any{"command": cmd}}),
		})
	}
	for name, raw := range map[string][]byte{
		"unreadable JSON":       []byte(`{not json`),
		"empty stdin":           []byte(``),
		"invalid utf-8":         {0xff, 0xfe},
		"invalid utf-8 command": []byte("{\"tool_name\":\"Bash\",\"tool_input\":{\"command\":\"echo \xff\"}}"),
		"array":                 []byte(`[]`),
		"null":                  []byte(`null`),
		"missing tool_name":     []byte(`{"tool_input":{"command":"ls"}}`),
		"empty tool_name":       []byte(`{"tool_name":"","tool_input":{"command":"ls"}}`),
		"shell missing input":   []byte(`{"tool_name":"shell"}`),
		"shell missing command": []byte(`{"tool_name":"shell","tool_input":{}}`),
		"shell empty list":      []byte(`{"tool_name":"shell","tool_input":{"command":[]}}`),
		"shell non-string elem": []byte(`{"tool_name":"shell","tool_input":{"command":["bash",true]}}`),
		"Bash null command":     []byte(`{"tool_name":"Bash","tool_input":{"command":null}}`),
	} {
		add(adapterDiffCase{
			name:    name,
			adapter: "codex-hook",
			event:   "pre-shell",
			cwd:     r,
			stdin:   raw,
		})
	}
	add(adapterDiffCase{
		name:      "single-space tool_name",
		adapter:   "codex-hook",
		event:     "pre-shell",
		cwd:       r,
		stdin:     []byte(`{"tool_name":" ","tool_input":{"command":"ls"}}`),
		exception: &excBlankShellToolName,
	})
	for name, raw := range map[string][]byte{
		"non-finite JSON NaN":     []byte(`{"tool_name":"Bash","tool_input":{"command":"ls","extra":NaN}}`),
		"out-of-range JSON 1e999": []byte(`{"tool_name":"Bash","tool_input":{"command":"ls","extra":1e999}}`),
		"lone high surrogate":     []byte(`{"tool_name":"Bash","tool_input":{"command":"echo \ud800"}}`),
		"lone low surrogate":      []byte(`{"tool_name":"Bash","tool_input":{"command":"echo \udcff"}}`),
	} {
		add(adapterDiffCase{
			name:      name,
			adapter:   "codex-hook",
			event:     "pre-shell",
			cwd:       r,
			stdin:     raw,
			exception: &excStrictPayloadDecode,
		})
	}
	for _, tool := range []string{"Read", "Write", "Edit", "apply_patch"} {
		add(adapterDiffCase{
			name:      "unwatched tool " + tool,
			adapter:   "codex-hook",
			event:     "pre-shell",
			cwd:       r,
			stdin:     mustJSON(t, map[string]any{"tool_name": tool, "tool_input": map[string]any{"command": "git push"}}),
			exception: &excUnwatchedTool,
		})
	}

	stats := runAdapterDiffCases(t, f, python, bin, cases)
	keys := make([]string, 0, len(stats))
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		st := stats[k]
		t.Logf("%s: compared=%d (both deny %d, both allow %d, mismatches %d, exceptions %d [%s])",
			k, st.compared, st.bothDeny, st.bothAllow, st.mismatches, st.exceptionTotal(), st.exceptionSummary())
	}
}

// TestDegenerateSpecProjectsFailClosed pins the known divergence from the
// reference: where core.ProtectedModelClosure refuses a project the Python
// closure still accepts, all three Go adapters fail closed.
func TestDegenerateSpecProjectsFailClosed(t *testing.T) {
	python := requirePython(t)
	bin := buildHarnessBinary(t)
	f := newFixture(t)
	f.specTree("lakefile-lean")
	f.write("lakefile-lean/spec/lakefile.lean", "")
	f.write("no-comparator/.git/config", "")
	f.write("no-comparator/spec/lakefile.toml", "name = \"nayutar\"\n\n[[lean_lib]]\nname = \"Nayutar\"\n")
	f.write("no-comparator/spec/Nayutar/Statements.lean", "")
	f.write("no-comparator/spec/Nayutar/Unrelated.lean", "")

	var cases []adapterDiffCase
	for _, repo := range []string{"lakefile-lean", "no-comparator"} {
		cwd := f.dir + "/" + repo
		c := diffCase{false, cwd, "spec/Nayutar/Unrelated.lean"}
		deny, reason, err := f.golang(c)
		if err != nil {
			t.Fatal(err)
		}
		if !deny || !strings.Contains(reason, "fails closed") {
			t.Errorf("agy-hook %s: go deny = %v (%s), want a fail-closed deny", repo, deny, reason)
		}
		cases = append(cases,
			adapterDiffCase{
				name:      repo + " Write",
				adapter:   "claude-hook",
				event:     "pre-edit",
				cwd:       cwd,
				stdin:     mustJSON(t, map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "spec/Nayutar/Unrelated.lean"}}),
				exception: &excDegenerateSpec,
			},
			adapterDiffCase{
				name:      repo + " MultiEdit",
				adapter:   "claude-hook",
				event:     "pre-edit",
				cwd:       cwd,
				stdin:     mustJSON(t, map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{map[string]any{"file_path": "spec/Nayutar/Unrelated.lean"}}}}),
				exception: &excDegenerateSpec,
			},
			adapterDiffCase{
				name:      repo + " apply_patch",
				adapter:   "codex-hook",
				event:     "pre-edit",
				cwd:       cwd,
				stdin:     mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: spec/Nayutar/Unrelated.lean")}}),
				exception: &excDegenerateSpec,
			},
		)
	}
	stats := runAdapterDiffCases(t, f, python, bin, cases)
	for _, k := range []string{"claude-hook pre-edit", "codex-hook pre-edit"} {
		st := stats[k]
		t.Logf("%s (degenerate spec): compared=%d (mismatches %d, exceptions %d [%s])",
			k, st.compared, st.mismatches, st.exceptionTotal(), st.exceptionSummary())
	}
}

const fakeTool = `#!/bin/sh
echo "$(pwd) $(basename "$0") $*" >> "$FAKE_LOG"
case "$*" in
*bad*) echo "bad input" >&2; exit 1 ;;
*settled*) echo "docs/ADR/0001-settled.md: immutable_violation: line 3 was rewritten"; echo "unrelated line"; exit 1 ;;
*clierr*) echo "docdag: unknown flag --immutable-since" >&2; exit 2 ;;
*giterr*) echo "docdag: fatal: bad revision HEAD" >&2; exit 3 ;;
esac
`

// TestPostEditMatchesPython runs the same edits through post_edit_checks.py
// and the Go post-edit hooks (agy-hook, claude-hook, codex-hook) with fake
// lkal and docdag binaries, and requires identical exit codes, stdout, stderr,
// and tool invocations.
func TestPostEditMatchesPython(t *testing.T) {
	python := requirePython(t)
	bin := buildHarnessBinary(t)
	f := newFixture(t)
	for _, rel := range []string{
		"repo/config/dev.schema.lkal", "repo/config/bad.lkal", "repo/config/bad.schema.lkal", "repo/config/solo.lkal", "repo/config/.lkal",
		"repo/docs/ADR/0001-settled.md", "repo/docs/ADR/0002-new.md", "repo/docs/ADR/0004-clierr.md", "repo/docs/ADR/0005-giterr.md", "repo/docs/ADR/sub/x.md", "repo/docs/ADR/README.txt", "outside/x.lkal", "outside/docs/ADR/0001-settled.md",
	} {
		f.write(rel, "")
	}
	f.symlink("../config/dev.lkal", "repo/links/to-lkal")
	f.symlink("../docs/ADR/0001-settled.md", "repo/links/to-adr")
	for _, tool := range []string{"lkal", "docdag"} {
		if err := os.WriteFile(f.dir+"/"+tool, []byte(fakeTool), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	type postCase struct{ path, cwd, input string }
	r := f.repo
	withTools := f.dir + ":/usr/bin:/bin"
	withoutTools := "/usr/bin:/bin"
	var baseCases []postCase
	for _, path := range []string{withTools, withoutTools} {
		for _, input := range []string{
			"config/dev.lkal", "config/dev.schema.lkal", "config/bad.lkal", "config/bad.schema.lkal", "config/solo.lkal", "config/missing.lkal", "config/.lkal", "config/DEV.LKAL",
			r + "/config/dev.lkal", f.dir + "/outside/x.lkal", "links/to-lkal", "links/to-adr", "links/dangling", "docs/ADR/0001-settled.md", "docs/ADR/0002-new.md", "docs/ADR/0003-missing.md",
			"docs/ADR/sub/x.md", "docs/ADR/README.txt", "docs/ADR", r + "/docs/ADR/0001-settled.md", f.dir + "/outside/docs/ADR/0001-settled.md", "core/doc.go", "docdag.yaml",
		} {
			baseCases = append(baseCases, postCase{path, r, input})
		}
		baseCases = append(baseCases, postCase{path, r + "/config", "dev.lkal"}, postCase{path, r + "/docs/ADR", "0001-settled.md"}, postCase{path, r + "/other", "../docs/ADR/0001-settled.md"})
	}
	readLog := func(name string) string {
		data, err := osFS{}.ReadFile(name)
		if err != nil {
			return ""
		}
		return string(data)
	}

	// Build adapter post-edit cases: all 52 base cases for claude (Write) and codex (apply_patch),
	// plus shape-specific multi-file, unreadable, and unwatched cases.
	var adapterCases []adapterDiffCase
	for i, c := range baseCases {
		adapterCases = append(adapterCases,
			adapterDiffCase{
				name:    fmt.Sprintf("Write base[%d] %s", i, c.input),
				adapter: "claude-hook",
				event:   "post-edit",
				cwd:     c.cwd,
				pathEnv: c.path,
				stdin:   mustJSON(t, map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": c.input}}),
			},
			adapterDiffCase{
				name:    fmt.Sprintf("apply_patch base[%d] %s", i, c.input),
				adapter: "codex-hook",
				event:   "post-edit",
				cwd:     c.cwd,
				pathEnv: c.path,
				stdin:   mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: " + c.input)}}),
			},
		)
	}
	adapterCases = append(adapterCases,
		// Claude shape-specific post-edit
		adapterDiffCase{
			name:    "Edit good lkal",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   mustJSON(t, map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "config/dev.lkal"}}),
		},
		adapterDiffCase{
			name:    "Edit settled ADR",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   mustJSON(t, map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "docs/ADR/0001-settled.md"}}),
		},
		adapterDiffCase{
			name:    "Edit ADR docdag exit 2",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   mustJSON(t, map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "docs/ADR/0004-clierr.md"}}),
		},
		adapterDiffCase{
			name:    "Edit ADR docdag exit 3",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   mustJSON(t, map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "docs/ADR/0005-giterr.md"}}),
		},
		adapterDiffCase{
			name:    "NotebookEdit settled ADR",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   mustJSON(t, map[string]any{"tool_name": "NotebookEdit", "tool_input": map[string]any{"notebook_path": "docs/ADR/0001-settled.md"}}),
		},
		adapterDiffCase{
			name:    "MultiEdit bad lkal + settled ADR",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin: mustJSON(t, map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{
				map[string]any{"file_path": "config/bad.lkal"},
				map[string]any{"file_path": "docs/ADR/0001-settled.md"},
			}}}),
		},
		adapterDiffCase{
			name:    "MultiEdit good lkal + new ADR",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin: mustJSON(t, map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{
				map[string]any{"file_path": "config/dev.lkal"},
				map[string]any{"file_path": "docs/ADR/0002-new.md"},
			}}}),
		},
		adapterDiffCase{
			name:    "unreadable array",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   []byte(`[]`),
		},
		adapterDiffCase{
			name:    "missing tool_input",
			adapter: "claude-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   []byte(`{"tool_name":"Write"}`),
		},
		adapterDiffCase{
			name:      "empty stdin",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(``),
			exception: &excMalformedJSONStderr,
		},
		adapterDiffCase{
			name:      "unreadable JSON",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{not json`),
			exception: &excMalformedJSONStderr,
		},
		adapterDiffCase{
			name:      "non-finite JSON NaN",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{"tool_name":"Write","tool_input":{"file_path":"README.md","extra":NaN}}`),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "out-of-range JSON 1e999",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{"tool_name":"Write","tool_input":{"file_path":"README.md","extra":1e999}}`),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "invalid utf-8 harmless",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte("{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"README\xff.md\"}}"),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "raw utf-8 lone surrogate bytes",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte("{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"README\xed\xa0\x80.md\"}}"),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "lone high surrogate",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{"tool_name":"Write","tool_input":{"file_path":"README\ud800.md"}}`),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "lone low surrogate",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{"tool_name":"Write","tool_input":{"file_path":"README\udcff.md"}}`),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "Write NUL-byte harmless",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "README.md\x00"}}),
			exception: &excEmbeddedNulPath,
		},
		adapterDiffCase{
			name:      "Edit NUL-byte lkal",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "config/dev.lkal\x00"}}),
			exception: &excEmbeddedNulPath,
		},
		adapterDiffCase{
			name:      "MultiEdit NUL-byte lkal",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{map[string]any{"file_path": "config/dev.lkal\x00"}}}}),
			exception: &excEmbeddedNulPath,
		},
		adapterDiffCase{
			name:      "unwatched tool Read",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "Read", "tool_input": map[string]any{"file_path": "config/bad.lkal"}}),
			exception: &excUnwatchedTool,
		},
		adapterDiffCase{
			name:      "unwatched tool apply_patch",
			adapter:   "claude-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: README.md")}}),
			exception: &excUnwatchedTool,
		},
		// Codex shape-specific post-edit
		adapterDiffCase{
			name:    "apply_patch list bad lkal + settled ADR",
			adapter: "codex-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin: mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": []string{
				"apply_patch",
				makePatch("*** Add File: config/bad.lkal", "*** Update File: docs/ADR/0001-settled.md", "*** Move to: docs/ADR/0002-new.md"),
			}}}),
		},
		adapterDiffCase{
			name:    "apply_patch string all good",
			adapter: "codex-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin: mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch(
				"*** Update File: config/dev.lkal",
				"*** Delete File: other/keep",
			)}}),
		},
		adapterDiffCase{
			name:    "Codex Edit bad lkal",
			adapter: "codex-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   mustJSON(t, map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "config/bad.lkal"}}),
		},
		adapterDiffCase{
			name:    "unreadable null",
			adapter: "codex-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   []byte(`null`),
		},
		adapterDiffCase{
			name:    "apply_patch empty patch",
			adapter: "codex-hook",
			event:   "post-edit",
			cwd:     r,
			pathEnv: withTools,
			stdin:   []byte(`{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** End Patch"}}`),
		},
		adapterDiffCase{
			name:      "empty stdin",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(``),
			exception: &excMalformedJSONStderr,
		},
		adapterDiffCase{
			name:      "unreadable JSON",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{not json`),
			exception: &excMalformedJSONStderr,
		},
		adapterDiffCase{
			name:      "non-finite JSON NaN",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{"tool_name":"Write","tool_input":{"file_path":"README.md","extra":NaN}}`),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "out-of-range JSON 1e999",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{"tool_name":"Write","tool_input":{"file_path":"README.md","extra":1e999}}`),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "invalid utf-8 harmless",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte("{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"README\xff.md\"}}"),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "raw utf-8 lone surrogate bytes",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte("{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"README\xed\xa0\x80.md\"}}"),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "lone high surrogate",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{"tool_name":"Write","tool_input":{"file_path":"README\ud800.md"}}`),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "lone low surrogate",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     []byte(`{"tool_name":"Write","tool_input":{"file_path":"README\udcff.md"}}`),
			exception: &excStrictPayloadDecode,
		},
		adapterDiffCase{
			name:      "Write NUL-byte harmless",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "README.md\x00"}}),
			exception: &excEmbeddedNulPath,
		},
		adapterDiffCase{
			name:      "apply_patch NUL-byte lkal",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": makePatch("*** Update File: config/dev.lkal\x00")}}),
			exception: &excEmbeddedNulPath,
		},
		adapterDiffCase{
			name:      "unwatched tool Read",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "Read", "tool_input": map[string]any{"file_path": "config/bad.lkal"}}),
			exception: &excUnwatchedTool,
		},
		adapterDiffCase{
			name:      "unwatched tool MultiEdit",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "MultiEdit", "tool_input": map[string]any{"edits": []any{map[string]any{"file_path": "README.md"}}}}),
			exception: &excUnwatchedTool,
		},
		adapterDiffCase{
			name:      "unwatched tool NotebookEdit",
			adapter:   "codex-hook",
			event:     "post-edit",
			cwd:       r,
			pathEnv:   withTools,
			stdin:     mustJSON(t, map[string]any{"tool_name": "NotebookEdit", "tool_input": map[string]any{"notebook_path": "docs/nb.ipynb"}}),
			exception: &excUnwatchedTool,
		},
	)

	type postResult struct {
		py  hookReply
		goR hookReply
		err error
	}
	results := make([]postResult, len(adapterCases))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for i := range jobs {
				c := adapterCases[i]
				pyLog := fmt.Sprintf("%s/post-py-%d.log", f.dir, i)
				goLog := fmt.Sprintf("%s/post-go-%d.log", f.dir, i)
				r := &results[i]
				if r.py, r.err = f.runPythonHook(python, c.event, c.cwd, c.pathEnv, pyLog, c.stdin); r.err == nil {
					r.goR, r.err = f.runGoHook(bin, c.adapter, c.event, c.cwd, c.pathEnv, goLog, c.stdin)
				}
			}
		})
	}
	for i := range adapterCases {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	statsByAdapter := map[string]*hookStats{"claude-hook": {}, "codex-hook": {}}
	for i, c := range adapterCases {
		r := results[i]
		st := statsByAdapter[c.adapter]
		st.compared++
		if r.err != nil {
			st.mismatches++
			t.Errorf("%v: %v", c, r.err)
			continue
		}
		if c.exception != nil {
			st.recordException(c.exception.id)
			if msg := checkExceptionReply(c.event, *c.exception, r.py, r.goR); msg != "" {
				st.mismatches++
				t.Errorf("%v: %s", c, msg)
			}
			continue
		}
		if msg := compareHookReplies(c.event, r.py, r.goR); msg != "" {
			st.mismatches++
			t.Errorf("%v: %s", c, msg)
			continue
		}
		pyLog := fmt.Sprintf("%s/post-py-%d.log", f.dir, i)
		goLog := fmt.Sprintf("%s/post-go-%d.log", f.dir, i)
		if got, want := readLog(goLog), readLog(pyLog); got != want {
			st.mismatches++
			t.Errorf("%v: tool invocations differ\npython: %q\ngo:     %q", c, want, got)
			continue
		}
		if r.goR.exitCode == 2 {
			st.bothDeny++
		} else {
			st.bothAllow++
		}
	}

	// Keep the agy-hook post-edit parity check against the 52 base cases.
	agyPass, agyFail, agyMismatches := 0, 0, 0
	for i, c := range baseCases {
		// Base case i corresponds to adapterCases[2*i] (claude Write).
		pyR := results[2*i].py
		pyLog := fmt.Sprintf("%s/post-py-%d.log", f.dir, 2*i)
		agyLog := fmt.Sprintf("%s/post-agy-%d.log", f.dir, i)
		t.Setenv("PATH", c.path)
		t.Setenv("FAKE_LOG", agyLog)
		payload := mustJSON(t, map[string]any{"cwd": c.cwd, "toolCall": map[string]any{"name": "write_file", "args": map[string]any{"Path": c.input}}})
		var goErr bytes.Buffer
		if reply := agyHook("post-edit", f.realRoot, bytes.NewReader(payload), &goErr, f.system()); string(reply) != "{}\n" {
			agyMismatches++
			t.Errorf("agy-hook %v: reply = %q", c, reply)
			continue
		}
		if strings.TrimSpace(goErr.String()) != strings.TrimSpace(pyR.stderr) {
			agyMismatches++
			t.Errorf("agy-hook %v: failure text differs\npython: %q\ngo:     %q", c, pyR.stderr, goErr.String())
			continue
		}
		if got, want := readLog(agyLog), readLog(pyLog); got != want {
			agyMismatches++
			t.Errorf("agy-hook %v: tool invocations differ\npython: %q\ngo:     %q", c, want, got)
			continue
		}
		if pyR.exitCode == 2 {
			agyFail++
		} else {
			agyPass++
		}
	}
	for _, adapter := range []string{"claude-hook", "codex-hook"} {
		st := statsByAdapter[adapter]
		t.Logf("%s post-edit: compared=%d (both fail %d, both pass %d, mismatches %d, exceptions %d [%s])",
			adapter, st.compared, st.bothDeny, st.bothAllow, st.mismatches, st.exceptionTotal(), st.exceptionSummary())
	}
	t.Logf("agy-hook post-edit: compared=%d (both fail %d, both pass %d, mismatches %d)",
		len(baseCases), agyFail, agyPass, agyMismatches)
}

func normalizeSelfcheckFinding(line string) string {
	// Normalize the 3 H9 messages where Go reuses core/theoremguard.go error
	// wording while preserving finding ID, path, violation kind, and model path.
	if rest, ok := strings.CutPrefix(line, "H9 .claude/settings.json: permissions.deny does not cover protected model '"); ok {
		if model, _, ok := strings.Cut(rest, "'"); ok {
			return "H9 .claude/settings.json: uncovered-deny:" + model
		}
	}
	if rest, ok := strings.CutPrefix(line, "H9 .claude/settings.json: protected model "); ok {
		if model, ok := strings.CutSuffix(rest, " is not covered by .claude/settings.json permissions.deny"); ok {
			return "H9 .claude/settings.json: uncovered-deny:" + model
		}
	}
	if rest, ok := strings.CutPrefix(line, "H9 .github/CODEOWNERS: CODEOWNERS does not cover protected model '"); ok {
		if model, _, ok := strings.Cut(rest, "'"); ok {
			return "H9 .github/CODEOWNERS: uncovered-codeowners:" + model
		}
	}
	if rest, ok := strings.CutPrefix(line, "H9 .github/CODEOWNERS: protected model "); ok {
		if model, ok := strings.CutSuffix(rest, " is not covered by .github/CODEOWNERS"); ok {
			return "H9 .github/CODEOWNERS: uncovered-codeowners:" + model
		}
	}
	if strings.HasPrefix(line, "H9 spec/Nayutar/Statements.lean: could not compute protected model closure: ") {
		return "H9 spec/Nayutar/Statements.lean: closure-error"
	}
	return line
}

func runPythonSelfcheck(t *testing.T, python, realRoot, targetRoot string) ([]string, int) {
	t.Helper()
	cmd := exec.Command(python, filepath.Join(realRoot, "scripts/agent-harness/harness_selfcheck.py"), "--root", targetRoot)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		t.Fatalf("python selfcheck failed to start: %v", err)
	}
	code := cmd.ProcessState.ExitCode()
	if code != 0 && code != 1 {
		t.Fatalf("python selfcheck unexpected exit %d: stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if code == 0 {
		return nil, 0
	}
	var findings []string
	for line := range strings.SplitSeq(strings.TrimRight(stdout.String(), "\n"), "\n") {
		if line != "" {
			findings = append(findings, normalizeSelfcheckFinding(line))
		}
	}
	sort.Strings(findings)
	return findings, code
}

func runGoSelfcheckNormalized(targetRoot string) (nonAgy []string, agyOnly []string, meta selfcheck.Meta) {
	findings, meta := runSelfcheck(targetRoot, realSystem())
	for _, f := range findings {
		if f.Path == selfcheck.AgyHooksRel {
			agyOnly = append(agyOnly, f.String())
			continue
		}
		nonAgy = append(nonAgy, normalizeSelfcheckFinding(f.String()))
	}
	sort.Strings(nonAgy)
	sort.Strings(agyOnly)
	return nonAgy, agyOnly, meta
}

func runPythonSessionStart(t *testing.T, python, realRoot, targetRoot string) hookReply {
	t.Helper()
	cmd := exec.Command(python, filepath.Join(realRoot, "scripts/agent-harness/harness_selfcheck.py"), "--root", targetRoot, "--hook")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		t.Fatalf("python session-start failed to start: %v", err)
	}
	return hookReply{
		exitCode: cmd.ProcessState.ExitCode(),
		stdout:   stdout.String(),
		stderr:   stderr.String(),
	}
}

func runGoSessionStart(t *testing.T, bin, targetRoot string) hookReply {
	t.Helper()
	cmd := exec.Command(bin, "--root", targetRoot, "claude-hook", "session-start")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		t.Fatalf("go session-start failed to start: %v", err)
	}
	return hookReply{
		exitCode: cmd.ProcessState.ExitCode(),
		stdout:   stdout.String(),
		stderr:   stderr.String(),
	}
}

func parseSelfcheckFailedLine(line string) (int, []string, error) {
	rest, ok := strings.CutPrefix(line, "agent_harness_selfcheck_FAILED: ")
	if !ok {
		return 0, nil, fmt.Errorf("missing failure prefix in %q", line)
	}
	countStr, idsStr, ok := strings.Cut(rest, " finding(s): ")
	if !ok {
		return 0, nil, fmt.Errorf("missing ' finding(s): ' in %q", line)
	}
	count, err := strconv.Atoi(countStr)
	if err != nil || count <= 0 {
		return 0, nil, fmt.Errorf("invalid finding count %q in %q", countStr, line)
	}
	if idsStr == "" || strings.Contains(idsStr, ";") {
		return 0, nil, fmt.Errorf("unexpected trailing text in IDs %q of %q", idsStr, line)
	}
	ids := strings.Split(idsStr, ", ")
	for _, id := range ids {
		if id == "" || strings.TrimSpace(id) != id {
			return 0, nil, fmt.Errorf("malformed finding ID %q in %q", id, line)
		}
	}
	return count, ids, nil
}

func checkSessionStartException(exc recordedException, py, goR hookReply, agyFindings []string, agyHooks int) string {
	if py.exitCode != 0 || py.stderr != "" {
		return fmt.Sprintf("python session-start unexpected exit=%d stderr=%q stdout=%q", py.exitCode, py.stderr, py.stdout)
	}
	if goR.exitCode != 0 || goR.stderr != "" {
		return fmt.Sprintf("go session-start unexpected exit=%d stderr=%q stdout=%q", goR.exitCode, goR.stderr, goR.stdout)
	}
	if !strings.HasSuffix(py.stdout, "\n") || !strings.HasSuffix(goR.stdout, "\n") {
		return fmt.Sprintf("missing trailing newline: python=%q go=%q", py.stdout, goR.stdout)
	}
	pyLine := strings.TrimSuffix(py.stdout, "\n")
	goLine := strings.TrimSuffix(goR.stdout, "\n")
	if strings.Contains(pyLine, "\n") || strings.Contains(goLine, "\n") {
		return fmt.Sprintf("unexpected multiline session-start reply: python=%q go=%q", py.stdout, goR.stdout)
	}
	switch exc.id {
	case excSessionStartOKAgyCount.id:
		if !strings.HasPrefix(pyLine, "agent_harness_selfcheck: OK (") || !strings.HasSuffix(pyLine, ")") {
			return fmt.Sprintf("unexpected python OK reply %q", pyLine)
		}
		if agyHooks <= 0 {
			return fmt.Sprintf("expected positive agy_hooks on healthy repo, got %d", agyHooks)
		}
		wantGo := strings.TrimSuffix(pyLine, ")") + fmt.Sprintf(", agy_hooks=%d)", agyHooks)
		if goLine != wantGo {
			return fmt.Sprintf("session-start OK reply mismatch:\n  python: %q\n  go:     %q\n  want:   %q", pyLine, goLine, wantGo)
		}
		return ""
	case excSessionStartFailedAgyAndHint.id:
		const pyHint = "; run python3 scripts/agent-harness/harness_selfcheck.py"
		pyCore, ok := strings.CutSuffix(pyLine, pyHint)
		if !ok {
			return fmt.Sprintf("python failing reply missing expected hint %q: got %q", pyHint, pyLine)
		}
		pyCount, pyIDs, err := parseSelfcheckFailedLine(pyCore)
		if err != nil {
			return fmt.Sprintf("python failing reply parse error: %v", err)
		}
		goCount, goIDs, err := parseSelfcheckFailedLine(goLine)
		if err != nil {
			return fmt.Sprintf("go failing reply parse error: %v", err)
		}
		wantGoCount := pyCount + len(agyFindings)
		seen := map[string]bool{}
		var wantGoIDs []string
		for _, id := range pyIDs {
			if !seen[id] {
				seen[id] = true
				wantGoIDs = append(wantGoIDs, id)
			}
		}
		for _, f := range agyFindings {
			id, _, _ := strings.Cut(f, " ")
			if id != "" && !seen[id] {
				seen[id] = true
				wantGoIDs = append(wantGoIDs, id)
			}
		}
		sort.Strings(wantGoIDs)
		if goCount != wantGoCount || !reflect.DeepEqual(goIDs, wantGoIDs) {
			return fmt.Sprintf("session-start failing reply mismatch:\n  python: %q (count=%d ids=%v)\n  go:     %q (count=%d ids=%v)\n  want:   count=%d ids=%v (agy=%d)",
				pyLine, pyCount, pyIDs, goLine, goCount, goIDs, wantGoCount, wantGoIDs, len(agyFindings))
		}
		return ""
	default:
		return fmt.Sprintf("unknown recorded exception %q", exc.id)
	}
}

func gitInitAndAddAll(t *testing.T, repo string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "add", "-A"}} {
		cmd := exec.Command("git", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func writeLayoutFile(t *testing.T, base, rel, content string) {
	t.Helper()
	p := filepath.Join(base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func copyRepoFile(t *testing.T, realRoot, dstRoot, rel string) {
	t.Helper()
	data, err := osFS{}.ReadFile(filepath.Join(realRoot, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	writeLayoutFile(t, dstRoot, rel, string(data))
}

func copyHarnessManifestAndSources(t *testing.T, realRoot, dstRoot string) {
	t.Helper()
	manifestData, err := osFS{}.ReadFile(filepath.Join(realRoot, filepath.FromSlash(selfcheck.SourceManifestRel)))
	if err != nil {
		t.Fatal(err)
	}
	writeLayoutFile(t, dstRoot, selfcheck.SourceManifestRel, string(manifestData))
	for line := range strings.SplitSeq(strings.TrimSuffix(string(manifestData), "\n"), "\n") {
		if len(line) < 67 || line[64:66] != "  " {
			t.Fatalf("unexpected manifest line in %s: %q", selfcheck.SourceManifestRel, line)
		}
		copyRepoFile(t, realRoot, dstRoot, line[66:])
	}
}

// TestSelfcheckMatchesPython compares scripts/agent-harness/harness_selfcheck.py
// against the Go self-check on the real repository and on every layout built by
// test_selfcheck in scripts/tests/test-agent-harness.py. The only allowed
// difference is the .agents/hooks.json agy wiring check, which Python lacks.
func TestSelfcheckMatchesPython(t *testing.T) {
	python := requirePython(t)
	bin := buildHarnessBinary(t)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	realRoot := filepath.Dir(filepath.Dir(wd))
	tmp := t.TempDir()

	compared := 0
	agyOnlyCount := 0
	assertParity := func(name, targetRoot string, expectAgyFinding bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			compared++
			pyFindings, _ := runPythonSelfcheck(t, python, realRoot, targetRoot)
			goFindings, agyFindings, _ := runGoSelfcheckNormalized(targetRoot)
			if !reflect.DeepEqual(pyFindings, goFindings) {
				t.Errorf("selfcheck findings mismatch on %s\npython (%d): %v\ngo     (%d): %v",
					name, len(pyFindings), pyFindings, len(goFindings), goFindings)
			}
			if expectAgyFinding {
				if len(agyFindings) == 0 {
					t.Errorf("%s: expected agy-only finding for missing .agents/hooks.json, got none", name)
				}
				agyOnlyCount += len(agyFindings)
			} else if len(agyFindings) != 0 {
				t.Errorf("%s: unexpected agy findings: %v", name, agyFindings)
			}
		})
	}

	// (a) The real repository itself.
	assertParity("real_repo", realRoot, false)

	// (b.1) Kitchen-sink broken layout from test_selfcheck (H1-H10).
	broken := filepath.Join(tmp, "broken")
	copied := []string{".claude/settings.json", ".codex/hooks.json", "CLAUDE.md", "AGENTS.md"}
	for _, rel := range copied {
		copyRepoFile(t, realRoot, broken, rel)
	}
	intactSettingsBytes, err := osFS{}.ReadFile(filepath.Join(realRoot, ".claude/settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(intactSettingsBytes, &settings); err != nil {
		t.Fatal(err)
	}
	hooks := settings["hooks"].(map[string]any)
	pre := hooks["PreToolUse"].([]any)
	delete(pre[0].(map[string]any)["hooks"].([]any)[0].(map[string]any), "onFailure")
	pre[1].(map[string]any)["matcher"] = "Edit|Write"
	hooks["PreToolUse"] = append(pre, map[string]any{
		"matcher": "Bash",
		"hooks": []any{map[string]any{
			"type":      "command",
			"command":   `echo "$CLAUDE_TOOL_INPUT"; python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/gone.py"`,
			"onFailure": "block",
		}},
	})
	hooks["PostToolUse"].([]any)[0].(map[string]any)["matcher"] = "Edit|Write"
	perms := settings["permissions"].(map[string]any)
	var filteredDeny []any
	for _, r := range perms["deny"].([]any) {
		s := r.(string)
		if s != "Edit(spec/comparator.json)" && s != "Edit(spec/Nayutar/Fixture/**)" && s != "Edit(spec/lakefile.toml)" {
			filteredDeny = append(filteredDeny, r)
		}
	}
	perms["deny"] = filteredDeny
	writeLayoutFile(t, broken, ".claude/settings.json", string(mustJSON(t, settings)))

	codexBytes, err := osFS{}.ReadFile(filepath.Join(realRoot, ".codex/hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var codexCfg map[string]any
	if err := json.Unmarshal(codexBytes, &codexCfg); err != nil {
		t.Fatal(err)
	}
	codexHooks := codexCfg["hooks"].(map[string]any)
	var codexPre []any
	for _, g := range codexHooks["PreToolUse"].([]any) {
		if g.(map[string]any)["matcher"] != "Bash" {
			codexPre = append(codexPre, g)
		}
	}
	codexHooks["PreToolUse"] = codexPre
	delete(codexHooks, "PostToolUse")
	writeLayoutFile(t, broken, ".codex/hooks.json", string(mustJSON(t, codexCfg)))

	writeLayoutFile(t, broken, ".claude/rules/stale.md", "---\npaths: [\"nowhere/**\", \"CLAUDE.{md,txt}\"]\n---\n# x\n")
	writeLayoutFile(t, broken, "CLAUDE.md", "# CLAUDE.md\n"+strings.Repeat("line\n", 205))
	writeLayoutFile(t, broken, "AGENTS.md", strings.Repeat("x", 40000))
	writeLayoutFile(t, broken, "a/AGENTS.md", "# a\n")
	writeLayoutFile(t, broken, "b/AGENTS.md", "# b\n")
	writeLayoutFile(t, broken, "b/CLAUDE.md", "# b without import\n")
	writeLayoutFile(t, broken, "c/CLAUDE.md", "@AGENTS.md\n")
	if err := os.MkdirAll(filepath.Join(broken, ".agents/skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../.claude/skills/dangling", filepath.Join(broken, ".agents/skills/dangling")); err != nil {
		t.Fatal(err)
	}
	writeLayoutFile(t, broken, ".claude/skills/unlinked-skill/SKILL.md", "---\nname: unlinked-skill\n---\n# Skill\n")
	writeLayoutFile(t, broken, ".claude/skills/manual-only/SKILL.md", "---\nname: manual-only\ndisable-model-invocation: true\n---\n# Manual\n")
	gitInitAndAddAll(t, broken)
	assertParity("broken_all_rules", broken, true)

	// (b.2) Removing each single RequiredClaudeDeny rule one at a time (including all 15 ADR 0130 rules).
	if len(selfcheck.RequiredClaudeDeny) != 24 {
		t.Fatalf("len(selfcheck.RequiredClaudeDeny) = %d, want 24", len(selfcheck.RequiredClaudeDeny))
	}
	for _, rule := range selfcheck.RequiredClaudeDeny {
		safe := strings.NewReplacer("/", "_", "*", "S", "(", "_", ")", "_").Replace(rule)
		single := filepath.Join(tmp, "single_rule", safe)
		for _, rel := range copied {
			copyRepoFile(t, realRoot, single, rel)
		}
		var one map[string]any
		if err := json.Unmarshal(intactSettingsBytes, &one); err != nil {
			t.Fatal(err)
		}
		p := one["permissions"].(map[string]any)
		var kept []any
		for _, r := range p["deny"].([]any) {
			if r.(string) != rule {
				kept = append(kept, r)
			}
		}
		p["deny"] = kept
		writeLayoutFile(t, single, ".claude/settings.json", string(mustJSON(t, one)))
		gitInitAndAddAll(t, single)
		assertParity("single_missing_deny/"+safe, single, true)
	}

	// (b.3) Empty repository.
	empty := filepath.Join(tmp, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	gitInitAndAddAll(t, empty)
	assertParity("empty_repo", empty, true)

	// (b.4) Nested instructions: chain > 32768 bytes, missing target, ok pair, and root > 200 lines.
	nested := filepath.Join(tmp, "nested_instructions")
	for _, rel := range []string{".claude/settings.json", ".codex/hooks.json", "CLAUDE.md"} {
		copyRepoFile(t, realRoot, nested, rel)
	}
	writeLayoutFile(t, nested, "AGENTS.md", "# Map\n- `big/AGENTS.md`\n- `gone/AGENTS.md`\n- `ok/AGENTS.md`\n")
	writeLayoutFile(t, nested, "big/AGENTS.md", strings.Repeat("x", 33000))
	writeLayoutFile(t, nested, "big/CLAUDE.md", "@AGENTS.md\n")
	writeLayoutFile(t, nested, "ok/AGENTS.md", "# ok\n")
	writeLayoutFile(t, nested, "ok/CLAUDE.md", "@AGENTS.md\n")
	if out, err := exec.Command("git", "init", "-q", nested).CombinedOutput(); err != nil {
		t.Fatalf("git init nested: %v\n%s", err, out)
	}
	assertParity("nested_chain_and_missing_target", nested, true)

	writeLayoutFile(t, nested, "AGENTS.md", strings.Repeat("line\n", 201))
	assertParity("nested_root_agents_over_200_lines", nested, true)

	// (b.5) H9 dynamic protected model closure sync layouts.
	syncRepo := filepath.Join(tmp, "sync_repo")
	for _, rel := range []string{
		".claude/settings.json",
		".codex/hooks.json",
		"CLAUDE.md",
		".github/CODEOWNERS",
		"spec/lakefile.toml",
		"scripts/agent-harness/harness_selfcheck.py",
		"scripts/agent-harness/guard_push_commands.py",
		"scripts/agent-harness/guard_protected_paths.py",
		"scripts/agent-harness/post_edit_checks.py",
		"scripts/agent-harness/nayutar-harness",
	} {
		copyRepoFile(t, realRoot, syncRepo, rel)
	}
	if err := os.Chmod(filepath.Join(syncRepo, "scripts/agent-harness/nayutar-harness"), 0o755); err != nil {
		t.Fatal(err)
	}
	copyHarnessManifestAndSources(t, realRoot, syncRepo)
	writeLayoutFile(t, syncRepo, "AGENTS.md", "# Map\n")
	writeLayoutFile(t, syncRepo, "spec/comparator.json", `{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":["Nayutar.S.ok"]}`)
	writeLayoutFile(t, syncRepo, "spec/Nayutar/Statements.lean", "import Nayutar.Statements.S\n")
	writeLayoutFile(t, syncRepo, "spec/Nayutar/Statements/S.lean", "import Nayutar.Fixture.Register\nimport Nayutar.Store\nnamespace Nayutar.S\ntheorem ok : True := by sorry\nend Nayutar.S\n")
	writeLayoutFile(t, syncRepo, "spec/Nayutar/Proofs.lean", "import Nayutar.Proofs.S\n")
	writeLayoutFile(t, syncRepo, "spec/Nayutar/Proofs/S.lean", "namespace Nayutar.S\ntheorem ok : True := trivial\nend Nayutar.S\n")
	writeLayoutFile(t, syncRepo, "spec/Nayutar/Fixture/Register.lean", "")
	writeLayoutFile(t, syncRepo, "spec/Nayutar/Store.lean", "")
	gitInitAndAddAll(t, syncRepo)
	assertParity("sync_repo_passing", syncRepo, true)

	mutateSyncDeny := func(transform func([]string) []string) {
		var cfg map[string]any
		if err := json.Unmarshal(intactSettingsBytes, &cfg); err != nil {
			t.Fatal(err)
		}
		p := cfg["permissions"].(map[string]any)
		var orig []string
		for _, r := range p["deny"].([]any) {
			orig = append(orig, r.(string))
		}
		next := transform(orig)
		out := make([]any, len(next))
		for i, s := range next {
			out[i] = s
		}
		p["deny"] = out
		writeLayoutFile(t, syncRepo, ".claude/settings.json", string(mustJSON(t, cfg)))
	}

	mutateSyncDeny(func(orig []string) []string {
		var out []string
		for _, r := range orig {
			if r != "Edit(spec/Nayutar/Store.lean)" {
				out = append(out, r)
			}
		}
		return out
	})
	assertParity("sync_repo_missing_dynamic_deny", syncRepo, true)

	mutateSyncDeny(func(orig []string) []string {
		var out []string
		for _, r := range orig {
			if r != "Edit(spec/Nayutar/Store.lean)" {
				out = append(out, r)
			}
		}
		return append(out, "Edit(spec/Nayutar/**)")
	})
	assertParity("sync_repo_glob_dynamic_deny", syncRepo, true)

	mutateSyncDeny(func(orig []string) []string {
		out := make([]string, len(orig))
		for i, r := range orig {
			if rest, ok := strings.CutPrefix(r, "Edit(spec/"); ok {
				out[i] = "Edit(/spec/" + rest
			} else {
				out[i] = r
			}
		}
		return out
	})
	assertParity("sync_repo_slash_migrated_deny", syncRepo, true)

	mutateSyncDeny(func(orig []string) []string {
		out := make([]string, len(orig))
		for i, r := range orig {
			if rest, ok := strings.CutPrefix(r, "Edit(spec/"); ok {
				out[i] = "Edit(./spec/" + rest
			} else {
				out[i] = r
			}
		}
		return out
	})
	assertParity("sync_repo_dotslash_migrated_deny", syncRepo, true)

	mutateSyncDeny(func(orig []string) []string {
		out := make([]string, len(orig))
		for i, r := range orig {
			if r == "Edit(spec/comparator.json)" {
				out[i] = "Edit(//spec/comparator.json)"
			} else if rest, ok := strings.CutPrefix(r, "Edit(spec/"); ok {
				out[i] = "Edit(/spec/" + rest
			} else {
				out[i] = r
			}
		}
		return out
	})
	assertParity("sync_repo_doubleslash_rejected", syncRepo, true)

	// Restore valid slash-migrated settings for CODEOWNERS / broken Statements layouts.
	mutateSyncDeny(func(orig []string) []string {
		out := make([]string, len(orig))
		for i, r := range orig {
			if rest, ok := strings.CutPrefix(r, "Edit(spec/"); ok {
				out[i] = "Edit(/spec/" + rest
			} else {
				out[i] = r
			}
		}
		return out
	})

	writeLayoutFile(t, syncRepo, ".github/CODEOWNERS", "/spec/ @Kaikei-e\n/spec/Nayutar/Store.lean\n")
	assertParity("sync_repo_codeowners_unowned_override", syncRepo, true)

	writeLayoutFile(t, syncRepo, ".github/CODEOWNERS", "/.github/ @Kaikei-e\n")
	assertParity("sync_repo_codeowners_missing_spec", syncRepo, true)

	writeLayoutFile(t, syncRepo, ".github/CODEOWNERS", "/spec/ @Kaikei-e\n")
	writeLayoutFile(t, syncRepo, "spec/Nayutar/Statements.lean", "/- unclosed\n")
	assertParity("sync_repo_broken_statements", syncRepo, true)

	// (b.5b) H9 trust-root CODEOWNERS gaps for Groups A-D.
	copyRepoFile(t, realRoot, syncRepo, ".github/CODEOWNERS")
	writeLayoutFile(t, syncRepo, "spec/Nayutar/Statements.lean", "import Nayutar.Statements.S\n")
	intactCodeownersBytes, err := osFS{}.ReadFile(filepath.Join(realRoot, ".github/CODEOWNERS"))
	if err != nil {
		t.Fatal(err)
	}
	for _, removeLine := range []string{
		"/internal/agentharness/ @Kaikei-e\n",
		"/.claude/settings.local.json @Kaikei-e\n",
		"/.github/ @Kaikei-e\n",
		"/core/doc.go @Kaikei-e\n",
		"/core/theoremguard_fuzz_test.go @Kaikei-e\n",
	} {
		safe := strings.NewReplacer("/", "_", " ", "_", "@", "_", "\n", "").Replace(removeLine)
		writeLayoutFile(t, syncRepo, ".github/CODEOWNERS", strings.Replace(string(intactCodeownersBytes), removeLine, "", 1))
		assertParity("sync_repo_codeowners_missing_"+safe, syncRepo, true)
	}
	copyRepoFile(t, realRoot, syncRepo, ".github/CODEOWNERS")

	// (b.6) Go-launcher wiring parity and non-blocking / timeout / executable-bit layouts.
	goWired := filepath.Join(tmp, "go_wired")
	for _, rel := range []string{"CLAUDE.md", "scripts/agent-harness/nayutar-harness"} {
		copyRepoFile(t, realRoot, goWired, rel)
	}
	copyHarnessManifestAndSources(t, realRoot, goWired)
	goLauncherPath := filepath.Join(goWired, "scripts/agent-harness/nayutar-harness")
	if err := os.Chmod(goLauncherPath, 0o755); err != nil {
		t.Fatal(err)
	}
	writeLayoutFile(t, goWired, "AGENTS.md", "# Map\n")

	makeGoClaude := func(sessionCmd, preShellCmd, preEditCmd, postEditCmd string) string {
		var cfg map[string]any
		if err := json.Unmarshal(intactSettingsBytes, &cfg); err != nil {
			t.Fatal(err)
		}
		h := cfg["hooks"].(map[string]any)
		sh := h["SessionStart"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		sh["command"], sh["timeout"] = sessionCmd, 120
		ps := h["PreToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		ps["command"], ps["timeout"] = preShellCmd, 30
		pe := h["PreToolUse"].([]any)[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		pe["command"], pe["timeout"] = preEditCmd, 30
		po := h["PostToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		po["command"], po["timeout"] = postEditCmd, 60
		return string(mustJSON(t, cfg))
	}
	makeGoCodex := func(sessionCmd, preEditCmd, preShellCmd, postEditCmd string) string {
		var cfg map[string]any
		if err := json.Unmarshal(codexBytes, &cfg); err != nil {
			t.Fatal(err)
		}
		h := cfg["hooks"].(map[string]any)
		sh := h["SessionStart"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		sh["command"], sh["timeout"] = sessionCmd, 120
		pe := h["PreToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		pe["command"], pe["timeout"] = preEditCmd, 30
		ps := h["PreToolUse"].([]any)[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		ps["command"], ps["timeout"] = preShellCmd, 30
		po := h["PostToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		po["command"], po["timeout"] = postEditCmd, 60
		return string(mustJSON(t, cfg))
	}

	validGoClaudeSession := `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'`
	validGoClaudeShell := `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`
	validGoClaudeEdit := `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-edit || exit 2`
	validGoClaudePost := `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2`
	validGoCodexSession := `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'`
	validGoCodexEdit := `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2`
	validGoCodexShell := `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`
	validGoCodexPost := `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit || exit 2`

	validGoClaudeJSON := makeGoClaude(validGoClaudeSession, validGoClaudeShell, validGoClaudeEdit, validGoClaudePost)
	validGoCodexJSON := makeGoCodex(validGoCodexSession, validGoCodexEdit, validGoCodexShell, validGoCodexPost)

	writeLayoutFile(t, goWired, ".claude/settings.json", validGoClaudeJSON)
	writeLayoutFile(t, goWired, ".codex/hooks.json", validGoCodexJSON)
	gitInitAndAddAll(t, goWired)
	assertParity("go_wired_valid", goWired, true)

	writeLayoutFile(t, goWired, ".claude/settings.json", makeGoClaude(
		`"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" codex-hook session-start || echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'`,
		validGoClaudeShell,
		`"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2`,
		validGoClaudePost,
	))
	writeLayoutFile(t, goWired, ".codex/hooks.json", makeGoCodex(
		validGoCodexSession,
		validGoCodexEdit,
		`"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" claude-hook pre-shell || echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'`,
		`"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2`,
	))
	assertParity("go_wired_wrong_adapter", goWired, true)

	writeLayoutFile(t, goWired, ".claude/settings.json", makeGoClaude(
		validGoClaudeSession,
		validGoClaudeEdit,
		validGoClaudeShell,
		validGoClaudePost,
	))
	writeLayoutFile(t, goWired, ".codex/hooks.json", makeGoCodex(
		validGoCodexEdit,
		validGoCodexEdit,
		validGoCodexShell,
		`"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit-extra || exit 2`,
	))
	assertParity("go_wired_wrong_event_and_matcher", goWired, true)

	writeLayoutFile(t, goWired, ".claude/settings.json", validGoClaudeJSON)
	writeLayoutFile(t, goWired, ".codex/hooks.json", makeGoCodex(
		validGoCodexSession,
		strings.TrimSuffix(validGoCodexEdit, " || exit 2"),
		validGoCodexShell,
		validGoCodexPost,
	))
	assertParity("go_wired_codex_missing_or_exit_2", goWired, true)

	if err := os.Chmod(goLauncherPath, 0o644); err != nil {
		t.Fatal(err)
	}
	writeLayoutFile(t, goWired, ".claude/settings.json", validGoClaudeJSON)
	writeLayoutFile(t, goWired, ".codex/hooks.json", validGoCodexJSON)
	assertParity("go_wired_non_executable_launcher", goWired, true)
	if err := os.Chmod(goLauncherPath, 0o755); err != nil {
		t.Fatal(err)
	}

	pyWired := filepath.Join(tmp, "py_wired")
	for _, rel := range []string{
		"CLAUDE.md",
		".claude/settings.json",
		".codex/hooks.json",
		"scripts/agent-harness/harness_selfcheck.py",
		"scripts/agent-harness/guard_push_commands.py",
		"scripts/agent-harness/guard_protected_paths.py",
		"scripts/agent-harness/post_edit_checks.py",
	} {
		copyRepoFile(t, realRoot, pyWired, rel)
	}
	writeLayoutFile(t, pyWired, "AGENTS.md", "# Map\n")
	gitInitAndAddAll(t, pyWired)

	mutateHookJSON := func(raw []byte, eventName string, groupIdx int, fn func(map[string]any)) string {
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		h := cfg["hooks"].(map[string]any)[eventName].([]any)[groupIdx].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		fn(h)
		return string(mustJSON(t, cfg))
	}

	nonBlockingWrappers := []struct {
		name string
		wrap func(string) string
	}{
		{name: "echo_then_true", wrap: func(c string) string { return "echo " + c + "; true" }},
		{name: "or_true", wrap: func(c string) string { return c + " || true" }},
		{name: "true_or", wrap: func(c string) string { return "true || " + c }},
		{name: "exit_0_before", wrap: func(c string) string { return "exit 0; " + c }},
		{name: "commented_out", wrap: func(c string) string { return "true # " + c }},
		{name: "redirect_then_exit_0", wrap: func(c string) string { return c + " >/dev/null 2>&1; exit 0" }},
	}

	for _, mode := range []struct {
		name       string
		dir        string
		claudeBase []byte
		codexBase  []byte
	}{
		{name: "py", dir: pyWired, claudeBase: intactSettingsBytes, codexBase: codexBytes},
		{name: "go", dir: goWired, claudeBase: []byte(validGoClaudeJSON), codexBase: []byte(validGoCodexJSON)},
	} {
		for _, w := range nonBlockingWrappers {
			writeLayoutFile(t, mode.dir, ".claude/settings.json", mutateHookJSON(mode.claudeBase, "PreToolUse", 1, func(h map[string]any) {
				h["command"] = w.wrap(h["command"].(string))
			}))
			writeLayoutFile(t, mode.dir, ".codex/hooks.json", mutateHookJSON(mode.codexBase, "PreToolUse", 0, func(h map[string]any) {
				h["command"] = w.wrap(h["command"].(string))
			}))
			assertParity(mode.name+"_wrapper_"+w.name, mode.dir, true)
		}
		writeLayoutFile(t, mode.dir, ".claude/settings.json", mutateHookJSON(mode.claudeBase, "PreToolUse", 0, func(h map[string]any) {
			h["timeout"] = 1
		}))
		writeLayoutFile(t, mode.dir, ".codex/hooks.json", mutateHookJSON(mode.codexBase, "PreToolUse", 1, func(h map[string]any) {
			h["timeout"] = 1
		}))
		assertParity(mode.name+"_timeout_below_floor", mode.dir, true)

		writeLayoutFile(t, mode.dir, ".claude/settings.json", mutateHookJSON(mode.claudeBase, "SessionStart", 0, func(h map[string]any) {
			delete(h, "timeout")
		}))
		writeLayoutFile(t, mode.dir, ".codex/hooks.json", mutateHookJSON(mode.codexBase, "PostToolUse", 0, func(h map[string]any) {
			delete(h, "timeout")
		}))
		assertParity(mode.name+"_missing_timeout", mode.dir, true)

		writeLayoutFile(t, mode.dir, ".claude/settings.json", string(mode.claudeBase))
		writeLayoutFile(t, mode.dir, ".codex/hooks.json", string(mode.codexBase))
	}

	// (b.7) H11 source manifest parity (tampered digest, tampered source, missing manifest,
	// malformed/unsorted manifest, unlisted .go file, ignored _test.go file, Python wiring,
	// and agy-only Go launcher wiring).
	makeH11Repo := func(name string, withManifest bool) string {
		dir := filepath.Join(tmp, name)
		for _, rel := range []string{"CLAUDE.md", "scripts/agent-harness/nayutar-harness"} {
			copyRepoFile(t, realRoot, dir, rel)
		}
		if err := os.Chmod(filepath.Join(dir, "scripts/agent-harness/nayutar-harness"), 0o755); err != nil {
			t.Fatal(err)
		}
		if withManifest {
			copyHarnessManifestAndSources(t, realRoot, dir)
		}
		writeLayoutFile(t, dir, "AGENTS.md", "# Map\n")
		writeLayoutFile(t, dir, ".claude/settings.json", validGoClaudeJSON)
		writeLayoutFile(t, dir, ".codex/hooks.json", validGoCodexJSON)
		gitInitAndAddAll(t, dir)
		return dir
	}

	h11Repo := makeH11Repo("h11_repo", true)
	assertParity("h11_valid", h11Repo, true)

	origManifestBytes, err := osFS{}.ReadFile(filepath.Join(realRoot, filepath.FromSlash(selfcheck.SourceManifestRel)))
	if err != nil {
		t.Fatal(err)
	}
	tamperedManifest := string(origManifestBytes)
	if tamperedManifest[0] == '0' {
		tamperedManifest = "1" + tamperedManifest[1:]
	} else {
		tamperedManifest = "0" + tamperedManifest[1:]
	}
	writeLayoutFile(t, h11Repo, selfcheck.SourceManifestRel, tamperedManifest)
	assertParity("h11_tampered_digest", h11Repo, true)

	writeLayoutFile(t, h11Repo, selfcheck.SourceManifestRel, string(origManifestBytes))
	origSelfcheckBytes, err := osFS{}.ReadFile(filepath.Join(realRoot, "internal/agentharness/selfcheck/selfcheck.go"))
	if err != nil {
		t.Fatal(err)
	}
	writeLayoutFile(t, h11Repo, "internal/agentharness/selfcheck/selfcheck.go", string(origSelfcheckBytes)+" ")
	assertParity("h11_tampered_source", h11Repo, true)
	writeLayoutFile(t, h11Repo, "internal/agentharness/selfcheck/selfcheck.go", string(origSelfcheckBytes))

	h11Missing := makeH11Repo("h11_missing_manifest", false)
	assertParity("h11_missing_manifest", h11Missing, true)

	writeLayoutFile(t, h11Repo, selfcheck.SourceManifestRel, "not-a-valid-hex  cmd/nayutar-harness/main.go\n")
	assertParity("h11_malformed_manifest", h11Repo, true)

	h11UnlistedGo := makeH11Repo("h11_unlisted_go", true)
	writeLayoutFile(t, h11UnlistedGo, "internal/agentharness/policy/unlisted.go", "package policy\n")
	assertParity("h11_unlisted_go_file", h11UnlistedGo, true)

	h11UnlistedTest := makeH11Repo("h11_unlisted_test", true)
	writeLayoutFile(t, h11UnlistedTest, "internal/agentharness/policy/unlisted_test.go", "package policy\n")
	assertParity("h11_unlisted_test_go_file", h11UnlistedTest, true)

	pyClaudeJSON := makeGoClaude(
		`python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/harness_selfcheck.py" --hook`,
		`python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_push_commands.py"`,
		`python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_protected_paths.py"`,
		`python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/post_edit_checks.py"`,
	)
	pyCodexJSON := makeGoCodex(
		`python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/harness_selfcheck.py" --hook`,
		`python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_protected_paths.py"`,
		`python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_push_commands.py"`,
		`python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/post_edit_checks.py"`,
	)

	pyOnlyNoManifest := filepath.Join(tmp, "py_only_no_manifest")
	for _, rel := range []string{
		"CLAUDE.md",
		"scripts/agent-harness/harness_selfcheck.py",
		"scripts/agent-harness/guard_push_commands.py",
		"scripts/agent-harness/guard_protected_paths.py",
		"scripts/agent-harness/post_edit_checks.py",
	} {
		copyRepoFile(t, realRoot, pyOnlyNoManifest, rel)
	}
	writeLayoutFile(t, pyOnlyNoManifest, "AGENTS.md", "# Map\n")
	writeLayoutFile(t, pyOnlyNoManifest, ".claude/settings.json", pyClaudeJSON)
	writeLayoutFile(t, pyOnlyNoManifest, ".codex/hooks.json", pyCodexJSON)
	gitInitAndAddAll(t, pyOnlyNoManifest)
	assertParity("h11_python_wiring_skips_manifest", pyOnlyNoManifest, true)

	agyOnlyGoLauncher := filepath.Join(tmp, "agy_only_go_launcher")
	for _, rel := range []string{
		"CLAUDE.md",
		"scripts/agent-harness/harness_selfcheck.py",
		"scripts/agent-harness/guard_push_commands.py",
		"scripts/agent-harness/guard_protected_paths.py",
		"scripts/agent-harness/post_edit_checks.py",
		"scripts/agent-harness/nayutar-harness",
	} {
		copyRepoFile(t, realRoot, agyOnlyGoLauncher, rel)
	}
	if err := os.Chmod(filepath.Join(agyOnlyGoLauncher, "scripts/agent-harness/nayutar-harness"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeLayoutFile(t, agyOnlyGoLauncher, "AGENTS.md", "# Map\n")
	writeLayoutFile(t, agyOnlyGoLauncher, ".claude/settings.json", pyClaudeJSON)
	writeLayoutFile(t, agyOnlyGoLauncher, ".codex/hooks.json", pyCodexJSON)
	gitInitAndAddAll(t, agyOnlyGoLauncher)
	assertParity("h11_launcher_exists_runs_manifest", agyOnlyGoLauncher, true)

	ssStats := &hookStats{}
	for _, tc := range []struct {
		name string
		root string
		exc  recordedException
	}{
		{name: "real_repo", root: realRoot, exc: excSessionStartOKAgyCount},
		{name: "broken_all_rules", root: broken, exc: excSessionStartFailedAgyAndHint},
		{name: "empty_repo", root: empty, exc: excSessionStartFailedAgyAndHint},
		{name: "nested_root_agents_over_200_lines", root: nested, exc: excSessionStartFailedAgyAndHint},
	} {
		t.Run("session_start/"+tc.name, func(t *testing.T) {
			ssStats.compared++
			ssStats.recordException(tc.exc.id)
			pyR := runPythonSessionStart(t, python, realRoot, tc.root)
			goR := runGoSessionStart(t, bin, tc.root)
			_, agyFindings, meta := runGoSelfcheckNormalized(tc.root)
			if msg := checkSessionStartException(tc.exc, pyR, goR, agyFindings, meta.AgyHooks); msg != "" {
				ssStats.mismatches++
				t.Errorf("session-start %s (exception %s, canonical=%s): %s", tc.name, tc.exc.id, tc.exc.canonical, msg)
			}
		})
	}
	t.Logf("claude-hook session-start: compared=%d (mismatches %d, exceptions %d [%s])",
		ssStats.compared, ssStats.mismatches, ssStats.exceptionTotal(), ssStats.exceptionSummary())

	t.Logf("selfcheck parity: compared=%d layouts (0 non-agy mismatches; %d expected agy-only findings across fixtures without .agents/hooks.json)",
		compared, agyOnlyCount)
}

type bypassCorpusFile struct {
	Version int `json:"version"`
	Cases   []struct {
		ID             string `json:"id"`
		Category       string `json:"category"`
		Command        string `json:"command"`
		Expect         string `json:"expect"`
		ReasonContains string `json:"reason_contains"`
		Description    string `json:"description"`
	} `json:"cases"`
}

func loadBypassCorpus(t *testing.T) bypassCorpusFile {
	t.Helper()
	data, err := osFS{}.ReadFile("../../internal/agentharness/policy/testdata/shell_guard_bypass_corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus bypassCorpusFile
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	if corpus.Version != 1 || len(corpus.Cases) == 0 {
		t.Fatalf("unexpected bypass corpus version=%d len=%d", corpus.Version, len(corpus.Cases))
	}
	return corpus
}

// TestShellGuardBypassCorpusParity runs the shared ADR 0129 regression corpus
// through Python and all three Go adapters (claude-hook, codex-hook, agy-hook),
// proving zero mismatches, zero recorded exceptions, and exact agreement with
// each case's expected decision.
func TestShellGuardBypassCorpusParity(t *testing.T) {
	python := requirePython(t)
	bin := buildHarnessBinary(t)
	f := newFixture(t)
	corpus := loadBypassCorpus(t)

	type result struct {
		py        hookReply
		claude    hookReply
		codex     hookReply
		agyDeny   bool
		agyReason string
		err       error
	}
	results := make([]result, len(corpus.Cases))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for i := range jobs {
				tc := corpus.Cases[i]
				claudePayload := mustJSON(t, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": tc.Command}})
				codexPayload := mustJSON(t, map[string]any{"tool_name": "shell", "tool_input": map[string]any{"command": tc.Command}})
				r := &results[i]
				if r.py, r.err = f.runPythonHook(python, "pre-shell", f.repo, "", "", claudePayload); r.err != nil {
					continue
				}
				if r.claude, r.err = f.runGoHook(bin, "claude-hook", "pre-shell", f.repo, "", "", claudePayload); r.err != nil {
					continue
				}
				if r.codex, r.err = f.runGoHook(bin, "codex-hook", "pre-shell", f.repo, "", "", codexPayload); r.err != nil {
					continue
				}
				r.agyDeny, r.agyReason, r.err = f.golang(diffCase{shell: true, cwd: f.repo, input: tc.Command})
			}
		})
	}
	for i := range corpus.Cases {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	var denies, allows int
	for i, tc := range corpus.Cases {
		r := results[i]
		if r.err != nil {
			t.Errorf("%s: %v", tc.ID, r.err)
			continue
		}
		if msg := compareHookReplies("pre-shell", r.py, r.claude); msg != "" {
			t.Errorf("%s (claude-hook vs python): %s", tc.ID, msg)
		}
		if msg := compareHookReplies("pre-shell", r.py, r.codex); msg != "" {
			t.Errorf("%s (codex-hook vs python): %s", tc.ID, msg)
		}
		pyDeny, err := isHookDeny("pre-shell", r.py)
		if err != nil {
			t.Errorf("%s (python reply): %v", tc.ID, err)
			continue
		}
		if pyDeny != r.agyDeny {
			t.Errorf("%s (agy-hook vs python): python deny=%v, agy deny=%v reason=%q", tc.ID, pyDeny, r.agyDeny, r.agyReason)
		}
		wantDeny := tc.Expect == "deny"
		if wantDeny {
			denies++
		} else {
			allows++
		}
		if pyDeny != wantDeny {
			t.Errorf("%s [%s]: got deny=%v (reason=%q), want %s (%s)", tc.ID, tc.Category, pyDeny, r.agyReason, tc.Expect, tc.Description)
		}
		if tc.ReasonContains != "" && !strings.Contains(strings.ToLower(r.agyReason), strings.ToLower(tc.ReasonContains)) {
			t.Errorf("%s [%s]: reason=%q, want substring %q", tc.ID, tc.Category, r.agyReason, tc.ReasonContains)
		}
	}
	t.Logf("bypass corpus parity: total=%d (expect deny=%d, expect allow=%d, 0 exceptions)", len(corpus.Cases), denies, allows)
}
