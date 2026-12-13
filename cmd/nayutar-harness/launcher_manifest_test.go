package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/internal/agentharness/agy"
)

const (
	sourceManifestRel = "scripts/agent-harness/sources.sha256"
	launcherBinRel    = "scripts/agent-harness/.bin/nayutar-harness"
	launcherStampRel  = "scripts/agent-harness/.bin/nayutar-harness.stamp"
)

func sha256FileHex(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func rewriteManifestForTree(t *testing.T, root string) {
	t.Helper()
	manifestPath := filepath.Join(root, sourceManifestRel)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest %s: %v", manifestPath, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	var out strings.Builder
	for _, line := range lines {
		_, rel, ok := strings.Cut(line, "  ")
		if !ok {
			t.Fatalf("unexpected manifest line %q", line)
		}
		out.WriteString(sha256FileHex(t, filepath.Join(root, filepath.FromSlash(rel))))
		out.WriteString("  ")
		out.WriteString(rel)
		out.WriteByte('\n')
	}
	if err := os.WriteFile(manifestPath, []byte(out.String()), 0o644); err != nil {
		t.Fatalf("write manifest %s: %v", manifestPath, err)
	}
}

func pathWithHasher(t *testing.T, baseTools []string) string {
	t.Helper()
	tools := append([]string(nil), baseTools...)
	if _, err := exec.LookPath("sha256sum"); err == nil {
		tools = append(tools, "sha256sum")
	} else if _, err := exec.LookPath("shasum"); err == nil {
		tools = append(tools, "shasum")
	} else {
		t.Fatal("neither sha256sum nor shasum found on PATH")
	}
	return pathWithTools(t, tools)
}

func pathWithoutHasher(t *testing.T) string {
	t.Helper()
	return pathWithTools(t, []string{"sh", "dirname", "mkdir", "cp", "mv", "rm", "go"})
}

type launcherModeSpec struct {
	mode           string
	edit           string
	protectedEdit  string
	shell          string
	protectedShell string
}

func allLauncherModes() []launcherModeSpec {
	return []launcherModeSpec{
		{
			mode:           "claude-hook",
			edit:           `{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`,
			protectedEdit:  `{"tool_name":"Write","tool_input":{"file_path":".env"}}`,
			shell:          `{"tool_name":"Bash","tool_input":{"command":"git status"}}`,
			protectedShell: `{"tool_name":"Bash","tool_input":{"command":"git push origin main"}}`,
		},
		{
			mode:           "codex-hook",
			edit:           `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: notes.txt\n@@\n+x\n*** End Patch"}}`,
			protectedEdit:  `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: .env\n@@\n+x\n*** End Patch"}}`,
			shell:          `{"tool_name":"shell","tool_input":{"command":["git","status"]}}`,
			protectedShell: `{"tool_name":"shell","tool_input":{"command":["git","push","origin","main"]}}`,
		},
		{
			mode:           "agy-hook",
			edit:           `{"cwd":"/nonexistent","toolCall":{"name":"write_file","args":{"Path":"notes.txt"}}}`,
			protectedEdit:  `{"cwd":"/nonexistent","toolCall":{"name":"write_file","args":{"Path":".env"}}}`,
			shell:          `{"cwd":"/nonexistent","toolCall":{"name":"run_command","args":{"CommandLine":"git status"}}}`,
			protectedShell: `{"cwd":"/nonexistent","toolCall":{"name":"run_command","args":{"CommandLine":"git push origin main"}}}`,
		},
	}
}

func assertLauncherFailedClosedAllAdapters(t *testing.T, label, root string, env []string, wantSubstr string) {
	t.Helper()
	launcher := filepath.Join(root, agy.Launcher)
	for _, m := range allLauncherModes() {
		events := []struct {
			name  string
			stdin string
		}{
			{name: "pre-edit", stdin: m.edit},
			{name: "pre-shell", stdin: m.shell},
			{name: "post-edit", stdin: m.edit},
			{name: "session-start", stdin: ""},
		}
		for _, ev := range events {
			t.Run(m.mode+"/"+ev.name, func(t *testing.T) {
				cmd := exec.Command(launcher, m.mode, ev.name)
				cmd.Dir = root
				cmd.Env = env
				cmd.Stdin = strings.NewReader(ev.stdin)
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if cmd.ProcessState == nil {
					t.Fatalf("launcher failed to start: %v", err)
				}
				code := cmd.ProcessState.ExitCode()
				outStr, errStr := stdout.String(), stderr.String()
				if m.mode == "agy-hook" {
					if code != 0 || !strings.Contains(errStr, wantSubstr) {
						t.Errorf("%s agy-hook %s: code=%d stdout=%q stderr=%q (want stderr containing %q)", label, ev.name, code, outStr, errStr, wantSubstr)
					}
					switch ev.name {
					case "pre-edit", "pre-shell":
						assertAgyDenyJSON(t, label+" agy-hook "+ev.name, outStr, wantSubstr)
					case "post-edit":
						if outStr != "{}\n" {
							t.Errorf("%s agy-hook post-edit: stdout=%q, want {}\n", label, outStr)
						}
					case "session-start":
						assertAgySessionStartFailed(t, label+" agy-hook session-start", outStr, wantSubstr)
					}
					return
				}
				switch ev.name {
				case "pre-edit", "post-edit":
					if code != 2 || outStr != "" || !strings.Contains(errStr, wantSubstr) {
						t.Errorf("%s %s %s: code=%d stdout=%q stderr=%q (want stderr containing %q)", label, m.mode, ev.name, code, outStr, errStr, wantSubstr)
					}
				case "pre-shell":
					if code != 0 || !strings.Contains(errStr, wantSubstr) {
						t.Errorf("%s %s pre-shell: code=%d stdout=%q stderr=%q (want stderr containing %q)", label, m.mode, code, outStr, errStr, wantSubstr)
					}
					reason := assertShellDenyJSON(t, label+" "+m.mode+" pre-shell", outStr, wantSubstr)
					if !strings.HasPrefix(reason, "BLOCKED: ") || strings.Contains(reason, "could not read this shell command") {
						t.Errorf("%s %s pre-shell: unexpected deny reason %q", label, m.mode, reason)
					}
				case "session-start":
					if code != 0 || !strings.HasPrefix(outStr, "agent_harness_selfcheck_FAILED: ") ||
						!strings.Contains(outStr, wantSubstr) || !strings.Contains(errStr, wantSubstr) {
						t.Errorf("%s %s session-start: code=%d stdout=%q stderr=%q (want %q)", label, m.mode, code, outStr, errStr, wantSubstr)
					}
				}
			})
		}
	}
}

func assertNoStagingDirs(t *testing.T, root string) {
	t.Helper()
	binDir := filepath.Join(root, "scripts/agent-harness/.bin")
	entries, err := os.ReadDir(binDir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatalf("readdir %s: %v", binDir, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".stage.") {
			t.Errorf("leftover staging entry in .bin: %s", entry.Name())
		}
	}
}

func TestHarnessSourceManifestMatchesBuildDeps(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("go must be on PATH to check harness build deps: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Dir(filepath.Dir(wd))

	cmd := exec.Command("go", "list", "-deps", "-json", "./cmd/nayutar-harness")
	cmd.Dir = repoRoot
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list -deps -json ./cmd/nayutar-harness failed: %v\n%s", err, stderr.String())
	}

	const modulePrefix = "github.com/Kaikei-e/Nayutar"
	type listPkg struct {
		ImportPath string   `json:"ImportPath"`
		Standard   bool     `json:"Standard"`
		Dir        string   `json:"Dir"`
		GoFiles    []string `json:"GoFiles"`
		CgoFiles   []string `json:"CgoFiles"`
		SFiles     []string `json:"SFiles"`
		EmbedFiles []string `json:"EmbedFiles"`
	}

	dec := json.NewDecoder(&stdout)
	var depFiles []string
	for {
		var pkg listPkg
		err := dec.Decode(&pkg)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("decode go list JSON: %v", err)
		}
		if pkg.Standard {
			continue
		}
		if pkg.ImportPath != modulePrefix && !strings.HasPrefix(pkg.ImportPath, modulePrefix+"/") {
			t.Errorf("cmd/nayutar-harness must not depend on external package %q", pkg.ImportPath)
			continue
		}
		if len(pkg.CgoFiles) > 0 || len(pkg.SFiles) > 0 || len(pkg.EmbedFiles) > 0 {
			t.Errorf("package %q has non-GoFiles build inputs (cgo=%v s=%v embed=%v)", pkg.ImportPath, pkg.CgoFiles, pkg.SFiles, pkg.EmbedFiles)
		}
		for _, f := range pkg.GoFiles {
			if strings.HasSuffix(f, "_test.go") {
				t.Errorf("unexpected test file in non-test deps: %s/%s", pkg.Dir, f)
				continue
			}
			rel, err := filepath.Rel(repoRoot, filepath.Join(pkg.Dir, f))
			if err != nil {
				t.Fatalf("rel path for %s/%s: %v", pkg.Dir, f, err)
			}
			depFiles = append(depFiles, filepath.ToSlash(rel))
		}
	}
	slices.Sort(depFiles)

	manifestPath := filepath.Join(repoRoot, sourceManifestRel)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v", sourceManifestRel, err)
	}
	content := string(raw)
	if content == "" || !strings.HasSuffix(content, "\n") {
		t.Fatalf("%s must be non-empty and end with a single LF", sourceManifestRel)
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	var manifestFiles []string
	var prev string
	for i, line := range lines {
		if line == "" {
			t.Errorf("%s line %d: empty line is forbidden", sourceManifestRel, i+1)
			continue
		}
		digest, rel, ok := strings.Cut(line, "  ")
		if !ok || !isLowerHex64(digest) || rel == "" || strings.HasPrefix(rel, " ") {
			t.Errorf("%s line %d: malformed entry %q", sourceManifestRel, i+1, line)
			continue
		}
		if strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
			t.Errorf("%s line %d: disallowed path %q", sourceManifestRel, i+1, rel)
		}
		if prev != "" && rel <= prev {
			t.Errorf("%s line %d: path %q is not strictly after %q", sourceManifestRel, i+1, rel, prev)
		}
		prev = rel
		manifestFiles = append(manifestFiles, rel)

		actual := sha256FileHex(t, filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if actual != digest {
			t.Errorf("%s: digest mismatch for %s: manifest=%s actual=%s", sourceManifestRel, rel, digest, actual)
		}
	}

	if !slices.Equal(manifestFiles, depFiles) {
		t.Errorf("%s path set does not match go list -deps ./cmd/nayutar-harness:\nmanifest: %v\ndeps:     %v", sourceManifestRel, manifestFiles, depFiles)
	}
}

func TestLauncherRejectsMalformedManifests(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("go must be on PATH: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Dir(filepath.Dir(wd))

	baseRoot := copyLauncherTree(t, repoRoot)
	initCmd := exec.Command(filepath.Join(baseRoot, agy.Launcher), "claude-hook", "pre-edit")
	initCmd.Dir = baseRoot
	initCmd.Stdin = strings.NewReader(`{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`)
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("initial build failed: %v\n%s", err, out)
	}
	origManifest, err := os.ReadFile(filepath.Join(baseRoot, sourceManifestRel))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(origManifest), "\n"), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 lines in manifest, got %d", len(lines))
	}

	badManifests := map[string]string{
		"empty_file":          "",
		"trailing_empty_line": string(origManifest) + "\n",
		"leading_empty_line":  "\n" + string(origManifest),
		"duplicate_entry":     lines[0] + "\n" + string(origManifest),
		"unsorted_entries":    lines[1] + "\n" + lines[0] + "\n",
		"dotdot_path":         strings.Repeat("a", 64) + "  core/../core/doc.go\n",
		"dot_segment":         strings.Repeat("a", 64) + "  ./core/doc.go\n",
		"absolute_path":       strings.Repeat("a", 64) + "  /etc/passwd\n",
		"uppercase_hex":       strings.ToUpper(lines[0][:64]) + lines[0][64:] + "\n",
		"short_hex":           lines[0][:63] + "  core/doc.go\n",
		"single_space_sep":    lines[0][:64] + " " + lines[0][66:] + "\n",
		"disallowed_char":     strings.Repeat("a", 64) + "  core/doc$.go\n",
		"gomod_entry":         strings.Repeat("a", 64) + "  go.mod\n",
	}

	for name, body := range badManifests {
		t.Run(name, func(t *testing.T) {
			tree := copyLauncherTree(t, repoRoot)
			copyFileMode(t, filepath.Join(baseRoot, launcherBinRel), filepath.Join(tree, launcherBinRel), 0o755)
			copyFileMode(t, filepath.Join(baseRoot, launcherStampRel), filepath.Join(tree, launcherStampRel), 0o644)
			if err := os.WriteFile(filepath.Join(tree, sourceManifestRel), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(filepath.Join(tree, agy.Launcher), "claude-hook", "pre-edit")
			cmd.Dir = tree
			cmd.Stdin = strings.NewReader(`{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			_ = cmd.Run()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "source manifest is invalid") {
				t.Errorf("%s: code=%v stdout=%q stderr=%q", name, cmd.ProcessState, stdout.String(), stderr.String())
			}
		})
	}

	t.Run("missing_manifest", func(t *testing.T) {
		tree := copyLauncherTree(t, repoRoot)
		copyFileMode(t, filepath.Join(baseRoot, launcherBinRel), filepath.Join(tree, launcherBinRel), 0o755)
		copyFileMode(t, filepath.Join(baseRoot, launcherStampRel), filepath.Join(tree, launcherStampRel), 0o644)
		if err := os.Remove(filepath.Join(tree, sourceManifestRel)); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(filepath.Join(tree, agy.Launcher), "claude-hook", "pre-edit")
		cmd.Dir = tree
		cmd.Stdin = strings.NewReader(`{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		_ = cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "source manifest is missing") {
			t.Errorf("missing_manifest: code=%v stdout=%q stderr=%q", cmd.ProcessState, stdout.String(), stderr.String())
		}
	})

	t.Run("malformed_stamp_rebuilds_never_runs_unverified", func(t *testing.T) {
		tree := copyLauncherTree(t, repoRoot)
		markerPath := filepath.Join(tree, "malformed_stamp_ran.marker")
		fakeBin := "#!/bin/sh\nprintf 'UNVERIFIED_RAN\\n' > " + markerPath + "\nexit 0\n"
		if err := os.MkdirAll(filepath.Dir(filepath.Join(tree, launcherBinRel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tree, launcherBinRel), []byte(fakeBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tree, launcherStampRel), []byte("not-a-valid-stamp\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Without go on PATH, the launcher must fail closed and never execute the unverified binary.
		cmdNoGo := exec.Command(filepath.Join(tree, agy.Launcher), "claude-hook", "pre-edit")
		cmdNoGo.Dir = tree
		cmdNoGo.Env = replaceEnv(os.Environ(), "PATH", pathWithoutGo(t))
		cmdNoGo.Stdin = strings.NewReader(`{"tool_name":"Write","tool_input":{"file_path":"notes.txt"}}`)
		var stdoutNoGo, stderrNoGo bytes.Buffer
		cmdNoGo.Stdout, cmdNoGo.Stderr = &stdoutNoGo, &stderrNoGo
		_ = cmdNoGo.Run()
		if cmdNoGo.ProcessState == nil || cmdNoGo.ProcessState.ExitCode() != 2 || stdoutNoGo.Len() != 0 || !strings.Contains(stderrNoGo.String(), "could not be built") {
			t.Errorf("malformed_stamp without go: code=%v stdout=%q stderr=%q", cmdNoGo.ProcessState, stdoutNoGo.String(), stderrNoGo.String())
		}
		if _, err := os.Stat(markerPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unverified binary executed when go was missing: stat err=%v", err)
		}

		// With go on PATH, the launcher rebuilds from manifest-verified sources and repairs the stamp.
		cmd := exec.Command(filepath.Join(tree, agy.Launcher), "claude-hook", "pre-shell")
		cmd.Dir = tree
		cmd.Stdin = strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"git push origin main"}}`)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("malformed_stamp rebuild failed: %v (stderr=%q)", err, stderr.String())
		}
		if _, err := os.Stat(markerPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unverified binary executed during rebuild: stat err=%v", err)
		}
		assertShellDenyJSON(t, "malformed_stamp rebuilt pre-shell", stdout.String(), "pushing, creating or merging pull requests")
		repairedStamp, err := os.ReadFile(filepath.Join(tree, launcherStampRel))
		if err != nil {
			t.Fatal(err)
		}
		wantStamp := sha256FileHex(t, filepath.Join(tree, sourceManifestRel)) + " " + sha256FileHex(t, filepath.Join(tree, launcherBinRel)) + "\n"
		if string(repairedStamp) != wantStamp {
			t.Errorf("repaired stamp = %q, want %q", string(repairedStamp), wantStamp)
		}
	})
}
