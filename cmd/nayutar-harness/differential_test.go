package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Kaikei-e/Nayutar/internal/agentharness/agy"
)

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
	for _, rel := range []string{"config/dev.lkal", "docdag.yaml", ".github/workflows/ci.yml", ".github/dependabot.yml", "other/keep", ".env", "secrets/token"} {
		f.write("repo/"+rel, "")
	}
	for _, rel := range []string{"home/.config/kisage/keep", "state/store/keep", "state/locks/keep", "managed/dev.lkal", "outside/keep"} {
		f.write(rel, "")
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
	return f
}

func (f fixture) python(t *testing.T, python string, c diffCase) (deny bool, err error) {
	script, payload := "guard_protected_paths.py", map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": c.input}}
	if c.shell {
		script, payload = "guard_push_commands.py", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": c.input}}
	}
	stdin, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	cmd := exec.Command(python, f.realRoot+"/scripts/agent-harness/"+script)
	cmd.Dir = c.cwd
	cmd.Env = []string{"KISAGE_HOST_CONFIG=" + f.host, "HOME=" + f.home, "PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1"}
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	code := cmd.ProcessState.ExitCode()
	if !c.shell {
		if code == 0 || code == 2 {
			return code == 2, nil
		}
		return false, fmt.Errorf("python exit %d: %v: %s", code, runErr, stderr.String())
	}
	if code != 0 {
		return false, fmt.Errorf("python exit %d: %v: %s", code, runErr, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) == "" {
		return false, nil
	}
	var out struct {
		HookSpecificOutput struct {
			PermissionDecision string `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return false, fmt.Errorf("python stdout %q: %v", stdout.String(), err)
	}
	return out.HookSpecificOutput.PermissionDecision == "deny", nil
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

func (f fixture) cases(t *testing.T) []diffCase {
	data, err := osFS{}.ReadFile("testdata/mined_corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var mined struct {
		Shell []string `json:"shell"`
		Edit  []string `json:"edit"`
	}
	if err := json.Unmarshal(data, &mined); err != nil {
		t.Fatal(err)
	}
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
		"links/store-dir/x", "links/to-env", "links/dangling", "links/dangling/x", "links/loop-a", "links/loop-a/x", "links/new-file",
		f.host, d+"/kisage/other.json", d+"/state/store/nayutar/rev", d+"/state/store", d+"/state/locks/a.lock", d+"/state/other", d+"/managed/dev.lkal", d+"/managed", d+"/managedx/dev.lkal",
		d+"/state/store/../store/x", "~/.config/kisage/nayutar.json", "~/notes.txt", "~", "~/.env", "/", ".", "..", "config/dev.lkal", "core/doc.go", "README.md", "a b/c d.txt", "日本語.md",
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

// TestGoPolicyMatchesPythonGuards feeds one corpus to the Go policy and to the
// Python guards, invoked as .claude/settings.json invokes them, and requires
// the same allow or deny for every case.
func TestGoPolicyMatchesPythonGuards(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3 is required: the differential test proves the Go policy equal to the Python guards and must not be skipped: %v", err)
	}
	f := newFixture(t)
	cases := f.cases(t)
	type result struct {
		py, gode bool
		reason   string
		err      error
	}
	results := make([]result, len(cases))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for i := range jobs {
				r := &results[i]
				if r.py, r.err = f.python(t, python, cases[i]); r.err == nil {
					r.gode, r.reason, r.err = f.golang(cases[i])
				}
			}
		})
	}
	for i := range cases {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	denies, mismatches, exceptions := 0, 0, 0
	for i, r := range results {
		switch {
		case r.err != nil:
			t.Errorf("%v: %v", cases[i], r.err)
		case f.symlinkLoop(cases[i]):
			exceptions++
			if !r.gode {
				t.Errorf("%v: go must deny an edit through a symlink loop", cases[i])
			}
		case r.py != r.gode:
			if mismatches++; mismatches <= 40 {
				t.Errorf("%v: python deny=%v, go deny=%v %s", cases[i], r.py, r.gode, r.reason)
			}
		case r.py:
			denies++
		}
	}
	allows := len(cases) - denies - mismatches - exceptions
	t.Logf("differential cases: %d (both deny %d, both allow %d, mismatches %d, documented symlink-loop exceptions %d)", len(cases), denies, allows, mismatches, exceptions)
	if denies < 300 || allows < 300 {
		t.Errorf("corpus is lopsided: %d denies of %d cases", denies, len(cases))
	}
}

// TestDegenerateSpecProjectsFailClosed pins the known divergence from the
// reference: where core.ProtectedModelClosure refuses a project the Python
// closure still accepts, the Go guard denies every model edit.
func TestDegenerateSpecProjectsFailClosed(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3 is required: %v", err)
	}
	f := newFixture(t)
	f.specTree("lakefile-lean")
	f.write("lakefile-lean/spec/lakefile.lean", "")
	f.write("no-comparator/.git/config", "")
	f.write("no-comparator/spec/lakefile.toml", "name = \"nayutar\"\n\n[[lean_lib]]\nname = \"Nayutar\"\n")
	f.write("no-comparator/spec/Nayutar/Statements.lean", "")
	f.write("no-comparator/spec/Nayutar/Unrelated.lean", "")
	for _, repo := range []string{"lakefile-lean", "no-comparator"} {
		c := diffCase{false, f.dir + "/" + repo, "spec/Nayutar/Unrelated.lean"}
		py, err := f.python(t, python, c)
		if err != nil {
			t.Fatal(err)
		}
		deny, reason, err := f.golang(c)
		if err != nil {
			t.Fatal(err)
		}
		if !deny || !strings.Contains(reason, "fails closed") {
			t.Errorf("%s: go deny = %v (%s), want a fail-closed deny", repo, deny, reason)
		}
		if py {
			t.Errorf("%s: the Python guard now denies too; this is no longer a divergence", repo)
		}
	}
}

const fakeTool = `#!/bin/sh
echo "$(pwd) $(basename "$0") $*" >> "$FAKE_LOG"
case "$*" in
*bad*) echo "bad input" >&2; exit 1 ;;
*settled*) echo "docs/ADR/0001-settled.md: immutable_violation: line 3 was rewritten"; echo "unrelated line"; exit 1 ;;
esac
`

// TestPostEditMatchesPython runs the same edits through post_edit_checks.py
// and the Go post-edit hook with fake lkal and docdag binaries, and requires
// the same tool invocations and the same failure text.
func TestPostEditMatchesPython(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3 is required: %v", err)
	}
	f := newFixture(t)
	for _, rel := range []string{
		"repo/config/dev.schema.lkal", "repo/config/bad.lkal", "repo/config/bad.schema.lkal", "repo/config/solo.lkal", "repo/config/.lkal",
		"repo/docs/ADR/0001-settled.md", "repo/docs/ADR/0002-new.md", "repo/docs/ADR/sub/x.md", "repo/docs/ADR/README.txt", "outside/x.lkal", "outside/docs/ADR/0001-settled.md",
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
	var cases []postCase
	for _, path := range []string{f.dir + ":/usr/bin:/bin", "/usr/bin:/bin"} {
		for _, input := range []string{
			"config/dev.lkal", "config/dev.schema.lkal", "config/bad.lkal", "config/bad.schema.lkal", "config/solo.lkal", "config/missing.lkal", "config/.lkal", "config/DEV.LKAL",
			r + "/config/dev.lkal", f.dir + "/outside/x.lkal", "links/to-lkal", "links/to-adr", "links/dangling", "docs/ADR/0001-settled.md", "docs/ADR/0002-new.md", "docs/ADR/0003-missing.md",
			"docs/ADR/sub/x.md", "docs/ADR/README.txt", "docs/ADR", r + "/docs/ADR/0001-settled.md", f.dir + "/outside/docs/ADR/0001-settled.md", "core/doc.go", "docdag.yaml",
		} {
			cases = append(cases, postCase{path, r, input})
		}
		cases = append(cases, postCase{path, r + "/config", "dev.lkal"}, postCase{path, r + "/docs/ADR", "0001-settled.md"}, postCase{path, r + "/other", "../docs/ADR/0001-settled.md"})
	}
	readLog := func(name string) string {
		data, err := osFS{}.ReadFile(name)
		if err != nil {
			return ""
		}
		return string(data)
	}
	pyErrs := make([]bytes.Buffer, len(cases))
	pyCodes := make([]int, len(cases))
	var wg sync.WaitGroup
	for i, c := range cases {
		stdin, err := json.Marshal(map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": c.input}})
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			cmd := exec.Command(python, f.realRoot+"/scripts/agent-harness/post_edit_checks.py")
			cmd.Dir = c.cwd
			cmd.Env = []string{"PATH=" + c.path, "HOME=" + f.home, fmt.Sprintf("FAKE_LOG=%s/py-%d.log", f.dir, i), "PYTHONDONTWRITEBYTECODE=1"}
			cmd.Stdin = bytes.NewReader(stdin)
			cmd.Stderr = &pyErrs[i]
			_ = cmd.Run()
			pyCodes[i] = cmd.ProcessState.ExitCode()
		})
	}
	wg.Wait()
	for i, c := range cases {
		pyLog, goLog := fmt.Sprintf("%s/py-%d.log", f.dir, i), fmt.Sprintf("%s/go-%d.log", f.dir, i)
		pyErr := &pyErrs[i]
		if code := pyCodes[i]; (code != 0 && code != 2) || (code == 2) != (pyErr.Len() > 0) {
			t.Fatalf("%v: python exit %d, stderr %q", c, code, pyErr.String())
		}

		t.Setenv("PATH", c.path)
		t.Setenv("FAKE_LOG", goLog)
		payload, err := json.Marshal(map[string]any{"cwd": c.cwd, "toolCall": map[string]any{"name": "write_file", "args": map[string]any{"Path": c.input}}})
		if err != nil {
			t.Fatal(err)
		}
		var goErr bytes.Buffer
		if reply := agyHook("post-edit", f.realRoot, bytes.NewReader(payload), &goErr, f.system()); string(reply) != "{}\n" {
			t.Errorf("%v: reply = %q", c, reply)
		}
		if strings.TrimSpace(goErr.String()) != strings.TrimSpace(pyErr.String()) {
			t.Errorf("%v: failure text differs\npython: %q\ngo:     %q", c, pyErr.String(), goErr.String())
		}
		if got, want := readLog(goLog), readLog(pyLog); got != want {
			t.Errorf("%v: tool invocations differ\npython: %q\ngo:     %q", c, want, got)
		}
	}
	t.Logf("post-edit cases: %d", len(cases))
}
