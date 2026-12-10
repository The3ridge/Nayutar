package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestLeanBuildIsSeparateFromGoCI(t *testing.T) {
	ci, ciErr := os.ReadFile(repoFile(t, ".github/workflows/ci.yml"))
	lean, leanErr := os.ReadFile(repoFile(t, ".github/workflows/lean.yml"))
	if ciErr != nil {
		t.Error(ciErr)
	}
	if leanErr != nil {
		t.Error(leanErr)
	}
	if ciErr == nil {
		for _, msg := range checkCIWorkflow(string(ci)) {
			t.Error(msg)
		}
	}
	if leanErr == nil {
		for _, msg := range checkLeanWorkflow(string(lean)) {
			t.Error(msg)
		}
	}
}

func checkCIWorkflow(body string) []string {
	var errs []string
	if strings.Contains(body, "lake") {
		errs = append(errs, "Go CI must not run lake; Lean builds belong in the Lean workflow")
	}
	if strings.Contains(body, "continue-on-error") || strings.Contains(body, "|| true") {
		errs = append(errs, "ci.yml must not swallow job or step failures")
	}
	errs = append(errs, checkRunsOnEveryChange("ci.yml", body)...)
	decisions := extractJob(body, "decisions:")
	if decisions == "" {
		errs = append(errs, "ci.yml has no decisions job")
	} else {
		for _, needle := range []string{
			`--immutable-since "origin/${GITHUB_BASE_REF}"`,
			`--immutable-since "${BEFORE_SHA}"`,
		} {
			if !strings.Contains(decisions, needle) {
				errs = append(errs, fmt.Sprintf("decisions job missing %s", needle))
			}
		}
	}
	harness := extractJob(body, "agent-harness:")
	if harness == "" {
		errs = append(errs, "ci.yml has no agent-harness job")
	} else {
		for _, needle := range []string{
			"python3 scripts/tests/test-agent-harness.py",
			"python3 scripts/agent-harness/harness_selfcheck.py",
		} {
			if !strings.Contains(harness, needle) {
				errs = append(errs, fmt.Sprintf("agent-harness job missing %s", needle))
			}
		}
	}
	job := extractJob(body, "go:")
	if job == "" {
		errs = append(errs, "ci.yml has no go job")
	} else {
		if !hasTrimmedLine(job, "name: Go core") {
			errs = append(errs, "go job must keep required check name Go core")
		}
		hasTimeout20 := false
		for _, line := range strings.Split(job, "\n") {
			if stripYAMLComment(line) == "    timeout-minutes: 20" {
				hasTimeout20 = true
				break
			}
		}
		if !hasTimeout20 {
			errs = append(errs, "go job must set job-level timeout-minutes: 20")
		}
		if !strings.Contains(job, "GO_VERSION: ${{ matrix.go-version }}") {
			errs = append(errs, "go job must branch on GO_VERSION from matrix.go-version")
		}
		if !strings.Contains(job, "go vet ./...") {
			errs = append(errs, "go job must run go vet ./...")
		}
		if !strings.Contains(job, "go test ./...") {
			errs = append(errs, "go job must run go test ./...")
		}
		if !strings.Contains(job, "go test -race ./...") {
			errs = append(errs, "go job must run go test -race ./...")
		}
		if !strings.Contains(job, "go test -count=1 ./core/liveness/livesim") {
			errs = append(errs, "go job must run non-race livesim on the newest 1.27 leg")
		}
		if !strings.Contains(job, "1.27.3") {
			errs = append(errs, "go job must test the 1.27.3 floor")
		}
		if !strings.Contains(job, `"1.27"`) {
			errs = append(errs, `go job must track the newest 1.27 release with "1.27"`)
		}
		if strings.Contains(job, "lake") {
			errs = append(errs, "go job must not build Lean")
		}
	}
	return errs
}

func checkLeanWorkflow(body string) []string {
	var errs []string
	if !hasTrimmedLine(body, "name: Lean specification (lake build)") {
		errs = append(errs, "lean workflow must keep required check name Lean specification (lake build)")
	}
	if !strings.Contains(body, "lake build") {
		errs = append(errs, "lean workflow must run lake build")
	}
	if !strings.Contains(body, "lake comparator") {
		errs = append(errs, "lean workflow must run lake comparator")
	}
	if strings.Contains(body, "--inadvisably-no-sandbox") {
		errs = append(errs, "lean workflow must not pass --inadvisably-no-sandbox")
	}
	checkIdx := strings.Index(body, `go build -o "${RUNNER_TEMP}/check-protected-theorems" ./cmd/check-protected-theorems`)
	elanIdx := strings.Index(body, "name: Install Elan")
	stmtsBuildIdx := strings.Index(body, "lake build Nayutar.Statements")
	verifyDepsIdx := strings.Index(body, `lake env "${RUNNER_TEMP}/check-protected-theorems" -root .. -verify-lean-deps`)
	fullBuildIdx := strings.Index(body, "\n          lake build\n")
	compIdx := strings.Index(body, "lake comparator")
	if checkIdx < 0 || elanIdx < 0 || stmtsBuildIdx < 0 || verifyDepsIdx < 0 || fullBuildIdx < 0 || compIdx < 0 {
		errs = append(errs, fmt.Sprintf("lean workflow missing required ordered steps (check=%d elan=%d stmts=%d verifyDeps=%d build=%d comp=%d)",
			checkIdx, elanIdx, stmtsBuildIdx, verifyDepsIdx, fullBuildIdx, compIdx))
	} else if checkIdx >= elanIdx || elanIdx >= stmtsBuildIdx || stmtsBuildIdx >= verifyDepsIdx || verifyDepsIdx >= fullBuildIdx || fullBuildIdx >= compIdx {
		errs = append(errs, "lean workflow steps out of order: want check-protected-theorems < Install Elan < lake build Nayutar.Statements < -verify-lean-deps < lake build < lake comparator")
	}
	if !strings.Contains(body, "bash scripts/tests/test-comparator-rejections.sh") {
		errs = append(errs, "lean workflow must run the comparator rejection cases")
	}
	if !strings.Contains(body, "working-directory: spec") {
		errs = append(errs, "lake build must run in spec/")
	}
	errs = append(errs, checkRunsOnEveryChange("lean.yml", body)...)
	if strings.Contains(body, "continue-on-error") || strings.Contains(body, "|| true") {
		errs = append(errs, "lean workflow must not swallow lake build failures")
	}
	if !strings.Contains(body, "sha256sum --check") {
		errs = append(errs, "lean workflow must verify downloaded toolchain binaries")
	}
	return errs
}

func TestLkalJobDecodesTheDevelopmentDeclaration(t *testing.T) {
	job := extractJob(readRepoFile(t, ".github/workflows/ci.yml"), "lkal:")
	if job == "" {
		t.Fatal("ci.yml has no lkal job")
	}
	lkalVersion := ""
	for line := range strings.SplitSeq(readRepoFile(t, "go.mod"), "\n") {
		trimmed := strings.TrimSpace(line)
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "require "))
		if rest, ok := strings.CutPrefix(trimmed, "github.com/Kaikei-e/LKAL "); ok {
			if fields := strings.Fields(rest); len(fields) > 0 {
				lkalVersion = fields[0]
				break
			}
		}
	}
	if lkalVersion == "" {
		t.Fatal("go.mod does not require github.com/Kaikei-e/LKAL")
	}
	for _, needle := range []string{
		"go install github.com/Kaikei-e/LKAL/cmd/lkal@" + lkalVersion,
		"lkal schema check",
		"lkal check --schema",
		"name: Decode the development etcd declaration",
		"set -euo pipefail",
	} {
		if !strings.Contains(job, needle) {
			t.Errorf("lkal job missing %s", needle)
		}
	}
	for _, want := range []string{
		`go test -count=1 -v -run '^TestDevDeclarationDecodes$' ./cmd/dev-etcd | tee "${RUNNER_TEMP}/dev-declaration.log"`,
		`grep -q '^--- PASS: TestDevDeclarationDecodes' "${RUNNER_TEMP}/dev-declaration.log"`,
	} {
		if !hasTrimmedLine(job, want) {
			t.Errorf("lkal job must contain the exact line %q", want)
		}
	}
	step := job[strings.Index(job, "name: Decode the development etcd declaration"):]
	if !strings.Contains(step, "set -euo pipefail") {
		t.Error("the decode step must run with set -euo pipefail")
	}
	if !strings.Contains(readRepoFile(t, "cmd/dev-etcd/main_test.go"), "func TestDevDeclarationDecodes(") {
		t.Error("cmd/dev-etcd/main_test.go must define TestDevDeclarationDecodes; the lkal job runs it by name")
	}
}

func TestVulnerabilityScanIsPinnedAndNotSwallowed(t *testing.T) {
	body := readRepoFile(t, ".github/workflows/ci.yml")
	job := extractJob(body, "vulncheck:")
	if job == "" {
		t.Fatal("ci.yml has no vulncheck job")
	}
	for _, needle := range []string{
		`go-version: "1.27"`,
		"check-latest: true",
		"persist-credentials: false",
		"timeout-minutes",
		"contents: read",
	} {
		if !strings.Contains(job, needle) {
			t.Errorf("vulncheck job missing %s", needle)
		}
	}
	for _, want := range []string{
		"run: go install golang.org/x/vuln/cmd/govulncheck@v1.10.0",
		"run: govulncheck -test -tags drt,etcd,containerd,nftables,k8sdiff ./...",
	} {
		if !hasTrimmedLine(job, want) {
			t.Errorf("vulncheck job must contain the exact line %q", want)
		}
	}
	for _, redundant := range []string{
		"run: govulncheck -test ./...",
		"run: govulncheck -test -tags drt,etcd ./...",
	} {
		if hasTrimmedLine(job, redundant) {
			t.Errorf("vulncheck job must not run redundant scan %q; the superset tag scan covers it", redundant)
		}
	}
	if strings.Contains(job, "@latest") {
		t.Error("vulncheck job must pin govulncheck to a version")
	}
	for _, swallow := range []string{"continue-on-error", "|| true", "|| :", "|| echo", "|| exit 0"} {
		if strings.Contains(job, swallow) {
			t.Errorf("vulncheck job must not swallow findings (%s)", swallow)
		}
	}
	for _, mode := range []string{"-format", "-json"} {
		if strings.Contains(job, mode) {
			t.Errorf("vulncheck job must keep the default text output; %s exits 0 on findings", mode)
		}
	}
}

func TestDependabotPinsContainerdTo23LTS(t *testing.T) {
	if err := checkDependabotContainerdPin(readRepoFile(t, ".github/dependabot.yml")); err != nil {
		t.Fatal(err)
	}
}

func TestCheckDependabotContainerdPin(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr bool
	}{
		{
			name: "multiline list under unquoted gomod",
			content: `version: 2
updates:
  - package-ecosystem: gomod # Go dependencies
    directory: /
    ignore:
      # Pin containerd to the 2.3 LTS line.
      - dependency-name: "github.com/containerd/containerd/v2"
        update-types:
          - "version-update:semver-major"
          - "version-update:semver-minor"
  - package-ecosystem: github-actions
    directory: /
`,
		},
		{
			name: "inline list under double-quoted gomod with unrelated ignore rule",
			content: `version: 2
updates:
  - package-ecosystem: "gomod"
    ignore:
      - dependency-name: "example.com/other"
      - dependency-name: 'github.com/containerd/containerd/v2'
        update-types: ["version-update:semver-major", "version-update:semver-minor"]
`,
		},
		{
			name: "single-quoted gomod and unquoted module",
			content: `version: 2
updates:
  - package-ecosystem: 'gomod'
    ignore:
      - dependency-name: github.com/containerd/containerd/v2
        update-types: [version-update:semver-minor, version-update:semver-major]
`,
		},
		{
			name: "commented out rule",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    ignore:
      # - dependency-name: "github.com/containerd/containerd/v2"
      #   update-types:
      #     - "version-update:semver-major"
      #     - "version-update:semver-minor"
`,
			wantErr: true,
		},
		{
			name: "ignore placed under github-actions instead of gomod",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    directory: /
  - package-ecosystem: github-actions
    ignore:
      - dependency-name: "github.com/containerd/containerd/v2"
        update-types: ["version-update:semver-major", "version-update:semver-minor"]
`,
			wantErr: true,
		},
		{
			name: "dependency-name and update-types split across separate items",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    ignore:
      - dependency-name: "github.com/containerd/containerd/v2"
      - update-types:
          - "version-update:semver-major"
          - "version-update:semver-minor"
`,
			wantErr: true,
		},
		{
			name: "dependency-name without update-types blocks patches",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    ignore:
      - dependency-name: "github.com/containerd/containerd/v2"
`,
			wantErr: true,
		},
		{
			name: "semver-minor missing",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    ignore:
      - dependency-name: "github.com/containerd/containerd/v2"
        update-types:
          - "version-update:semver-major"
`,
			wantErr: true,
		},
		{
			name: "semver-patch included",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    ignore:
      - dependency-name: "github.com/containerd/containerd/v2"
        update-types:
          - "version-update:semver-major"
          - "version-update:semver-minor"
          - "version-update:semver-patch"
`,
			wantErr: true,
		},
		{
			name: "versions field included",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    ignore:
      - dependency-name: "github.com/containerd/containerd/v2"
        update-types:
          - "version-update:semver-major"
          - "version-update:semver-minor"
        versions:
          - ">= 2.4.0"
`,
			wantErr: true,
		},
		{
			name: "partial module name match",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    ignore:
      - dependency-name: "github.com/containerd/containerd/v2/client"
        update-types: ["version-update:semver-major", "version-update:semver-minor"]
`,
			wantErr: true,
		},
		{
			name: "ignore indented under commit-message",
			content: `version: 2
updates:
  - package-ecosystem: gomod
    commit-message:
      prefix: "chore(deps)"
      ignore:
        - dependency-name: "github.com/containerd/containerd/v2"
          update-types: ["version-update:semver-major", "version-update:semver-minor"]
`,
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkDependabotContainerdPin(tc.content)
			if tc.wantErr && err == nil {
				t.Error("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

type dependabotIgnoreItem struct {
	dependencyName string
	hasUpdateTypes bool
	updateTypes    []string
	hasVersions    bool
}

func checkDependabotContainerdPin(content string) error {
	const targetModule = "github.com/containerd/containerd/v2"

	var items []dependabotIgnoreItem
	var current *dependabotIgnoreItem
	flushItem := func() {
		if current != nil {
			items = append(items, *current)
			current = nil
		}
	}

	inUpdates := false
	inGomod := false
	inIgnore := false
	inUpdateTypes := false

	applyItemField := func(item *dependabotIgnoreItem, key, val string) {
		inUpdateTypes = false
		switch key {
		case "dependency-name":
			item.dependencyName = unquoteYAML(val)
		case "versions":
			item.hasVersions = true
		case "update-types":
			item.hasUpdateTypes = true
			if val == "" {
				inUpdateTypes = true
				return
			}
			if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
				inner := strings.TrimSpace(val[1 : len(val)-1])
				if inner != "" {
					for elem := range strings.SplitSeq(inner, ",") {
						if u := unquoteYAML(elem); u != "" {
							item.updateTypes = append(item.updateTypes, u)
						}
					}
				}
			}
		}
	}

	for rawLine := range strings.SplitSeq(content, "\n") {
		line := stripYAMLComment(rawLine)
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := leadingSpaces(line)

		if indent == 0 {
			flushItem()
			inGomod = false
			inIgnore = false
			inUpdateTypes = false
			inUpdates = line == "updates:"
			continue
		}
		if !inUpdates {
			continue
		}

		if strings.HasPrefix(line, "  - ") {
			flushItem()
			inGomod = false
			inIgnore = false
			inUpdateTypes = false
			if k, v, ok := strings.Cut(strings.TrimSpace(line[len("  - "):]), ":"); ok {
				if strings.TrimSpace(k) == "package-ecosystem" && unquoteYAML(v) == "gomod" {
					inGomod = true
				}
			}
			continue
		}
		if indent <= 2 {
			flushItem()
			inGomod = false
			inIgnore = false
			inUpdateTypes = false
			continue
		}
		if !inGomod {
			continue
		}

		if indent == 4 {
			flushItem()
			inUpdateTypes = false
			inIgnore = line == "    ignore:"
			continue
		}
		if !inIgnore {
			continue
		}

		if line == "      -" || strings.HasPrefix(line, "      - ") {
			flushItem()
			inUpdateTypes = false
			current = &dependabotIgnoreItem{}
			if len(line) > len("      - ") {
				if k, v, ok := strings.Cut(strings.TrimSpace(line[len("      - "):]), ":"); ok {
					applyItemField(current, strings.TrimSpace(k), strings.TrimSpace(v))
				}
			}
			continue
		}
		if current == nil {
			continue
		}

		if indent == 8 && !strings.HasPrefix(line[8:], "- ") {
			if k, v, ok := strings.Cut(line[8:], ":"); ok {
				applyItemField(current, strings.TrimSpace(k), strings.TrimSpace(v))
			}
			continue
		}
		if inUpdateTypes && indent >= 8 {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "- ") {
				if u := unquoteYAML(trimmed[2:]); u != "" {
					current.updateTypes = append(current.updateTypes, u)
				}
			}
		}
	}
	flushItem()

	wantTypes := []string{"version-update:semver-major", "version-update:semver-minor"}
	found := false
	for _, item := range items {
		if item.dependencyName != targetModule {
			continue
		}
		if item.hasVersions {
			return fmt.Errorf("dependabot gomod ignore item for %s must not specify versions", targetModule)
		}
		if !item.hasUpdateTypes {
			return fmt.Errorf("dependabot gomod ignore item for %s must specify update-types", targetModule)
		}
		got := slices.Clone(item.updateTypes)
		slices.Sort(got)
		if !slices.Equal(got, wantTypes) {
			return fmt.Errorf("dependabot gomod ignore update-types for %s = %v, want %v", targetModule, got, wantTypes)
		}
		found = true
	}
	if !found {
		return fmt.Errorf("dependabot gomod ignore block missing exact rule for %s", targetModule)
	}
	return nil
}

func stripYAMLComment(line string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
				return strings.TrimRight(line[:i], " \t\r")
			}
		}
	}
	return strings.TrimRight(line, " \t\r")
}

func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func isPostEditHookCommand(cmd, adapter string) bool {
	if strings.Contains(cmd, "scripts/agent-harness/post_edit_checks.py") {
		return true
	}
	if adapter == "" {
		return false
	}
	for _, sep := range []string{`" `, `' `, " "} {
		needle := "scripts/agent-harness/nayutar-harness" + sep + adapter + " post-edit"
		if idx := strings.Index(cmd, needle); idx >= 0 {
			rest := cmd[idx+len(needle):]
			if rest == "" || rest[0] == ' ' || rest[0] == '\t' {
				return true
			}
		}
	}
	return false
}

func TestAgentHarnessPostEditChecksAreWired(t *testing.T) {
	if !fileExists(repoFile(t, "scripts/agent-harness/post_edit_checks.py")) {
		t.Error("scripts/agent-harness/post_edit_checks.py is missing")
	}
	t.Run("isPostEditHookCommand", func(t *testing.T) {
		cases := []struct {
			name    string
			cmd     string
			adapter string
			want    bool
		}{
			{
				name:    "python form claude",
				cmd:     `python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/post_edit_checks.py"`,
				adapter: "claude-hook",
				want:    true,
			},
			{
				name:    "python form codex",
				cmd:     `python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/post_edit_checks.py"`,
				adapter: "codex-hook",
				want:    true,
			},
			{
				name:    "go post-edit form claude",
				cmd:     `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2`,
				adapter: "claude-hook",
				want:    true,
			},
			{
				name:    "go post-edit form codex",
				cmd:     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit || exit 2`,
				adapter: "codex-hook",
				want:    true,
			},
			{
				name:    "go pre-edit form rejected",
				cmd:     `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-edit || exit 2`,
				adapter: "claude-hook",
				want:    false,
			},
			{
				name:    "go post-edit wrong adapter for claude rejected",
				cmd:     `"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" codex-hook post-edit || exit 2`,
				adapter: "claude-hook",
				want:    false,
			},
			{
				name:    "go post-edit wrong adapter for codex rejected",
				cmd:     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2`,
				adapter: "codex-hook",
				want:    false,
			},
			{
				name:    "go post-edit suffix mismatch rejected",
				cmd:     `"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit-extra || exit 2`,
				adapter: "codex-hook",
				want:    false,
			},
			{
				name:    "unrelated command rejected",
				cmd:     "echo ok",
				adapter: "claude-hook",
				want:    false,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := isPostEditHookCommand(tc.cmd, tc.adapter); got != tc.want {
					t.Errorf("isPostEditHookCommand(%q, %q) = %v, want %v", tc.cmd, tc.adapter, got, tc.want)
				}
			})
		}
	})
	for _, target := range []struct {
		rel     string
		adapter string
	}{
		{rel: ".claude/settings.json", adapter: "claude-hook"},
		{rel: ".codex/hooks.json", adapter: "codex-hook"},
	} {
		var cfg struct {
			Hooks struct {
				PostToolUse []struct {
					Hooks []struct {
						Type    string `json:"type"`
						Command string `json:"command"`
					} `json:"hooks"`
				} `json:"PostToolUse"`
			} `json:"hooks"`
		}
		if err := json.Unmarshal([]byte(readRepoFile(t, target.rel)), &cfg); err != nil {
			t.Fatalf("parse %s: %v", target.rel, err)
		}
		wired := false
		for _, group := range cfg.Hooks.PostToolUse {
			for _, hook := range group.Hooks {
				if hook.Type == "command" && isPostEditHookCommand(hook.Command, target.adapter) {
					wired = true
				}
			}
		}
		if !wired {
			t.Errorf(
				"%s does not wire scripts/agent-harness/post_edit_checks.py or scripts/agent-harness/nayutar-harness %s post-edit under PostToolUse",
				target.rel,
				target.adapter,
			)
		}
	}
}

func TestDifferentialTestsRunInTheirOwnWorkflow(t *testing.T) {
	raw, err := os.ReadFile(repoFile(t, ".github/workflows/drt.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range checkDRTWorkflow(string(raw)) {
		t.Error(msg)
	}
}

func checkDRTWorkflow(body string) []string {
	var errs []string
	for _, needle := range []string{
		`go vet -tags "drt etcd" ./core/drt/...`,
		"lake build nayutar-drt",
		"working-directory: spec",
		"NAYUTAR_DRT_CASES",
		"'10000'",
		"'1000'",
		`NAYUTAR_DRT_CASES: ${{ github.event_name == 'push' && '10000' || '1000' }}`,
		"sha256sum --check",
		"permissions: {}",
		"persist-credentials: false",
		"timeout-minutes",
	} {
		if !strings.Contains(body, needle) {
			errs = append(errs, fmt.Sprintf("drt workflow missing %s", needle))
		}
	}
	for _, want := range []string{
		"run: go test -count=1 -tags drt ./core/drt",
		`run: go test -count=1 -tags "drt etcd" ./core/drt/etcddrt -timeout 25m`,
	} {
		if !hasTrimmedLine(body, want) {
			errs = append(errs, fmt.Sprintf("drt workflow must contain the exact line %q", want))
		}
	}
	if strings.Contains(body, "go test -count=1 -tags drt ./core/drt/...") || strings.Contains(body, `go test -count=1 -tags "drt etcd" ./core/drt/...`) {
		errs = append(errs, "drt workflow must separate ./core/drt and ./core/drt/etcddrt so pure suites do not run twice")
	}
	errs = append(errs, checkRunsOnEveryChange("drt.yml", body)...)
	if strings.Contains(body, "continue-on-error") || strings.Contains(body, "|| true") {
		errs = append(errs, "drt workflow must not swallow test failures")
	}
	return errs
}

func TestDifferentialTestsStayBehindTheDrtBuildTag(t *testing.T) {
	reg := readRepoFile(t, "core/drt/register_drt_test.go")
	firstLine, _, _ := strings.Cut(reg, "\n")
	if firstLine != "//go:build drt" {
		t.Errorf("core/drt/register_drt_test.go first line = %q, want %q", firstLine, "//go:build drt")
	}
	for _, fn := range []string{
		"func TestRegisterMatchesLeanModel(",
		"func TestRegisterComparisonDetectsEveryFieldMutation(",
		"func TestRegisterDRTCatchesBrokenImplementations(",
	} {
		if !strings.Contains(reg, fn) {
			t.Errorf("core/drt/register_drt_test.go missing %s", fn)
		}
	}

	cfg := readRepoFile(t, "core/drt/config_test.go")
	for _, line := range strings.Split(cfg, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "//go:build") {
			t.Errorf("core/drt/config_test.go must not have a //go:build line: %s", line)
		}
	}
}

func TestStoreChecksRunAgainstPinnedEtcd(t *testing.T) {
	const install = `echo "${ETCD_SHA256}  ${RUNNER_TEMP}/${archive}" | sha256sum --check --strict`

	job := extractJob(readRepoFile(t, ".github/workflows/ci.yml"), "store-etcd:")
	if job == "" {
		t.Fatal("ci.yml has no store-etcd job")
	}
	drt := readRepoFile(t, ".github/workflows/drt.yml")
	for name, body := range map[string]string{"ci.yml store-etcd job": job, "drt.yml": drt} {
		for _, needle := range []string{
			"ETCD_VERSION: v3.6.",
			"ETCD_SHA256: ",
			install,
			"NAYUTAR_ETCD_BIN: ${{ runner.temp }}/etcd/etcd",
		} {
			if !strings.Contains(body, needle) {
				t.Errorf("%s missing %s", name, needle)
			}
		}
	}
	if !strings.Contains(job, "go vet -tags etcd ./core/store/... ./core/liveness/... ./core/nodehealth/... ./core/resource/... ./core/wire/... ./core/controller/... ./core/ca/... ./core/hostport/... ./core/leader/...\n") {
		t.Error("store-etcd job must run go vet with the etcd tag on the store, liveness, nodehealth, resource, wire, controller, ca, hostport and leader packages")
	}
	if strings.Contains(job, "go test -count=1 -tags etcd ") {
		t.Error("store-etcd job must run a single -race test invocation rather than duplicating non-race and -race runs")
	}
	if !strings.Contains(job, "go test -race -count=1 -tags etcd ./core/store/... ./core/liveness/ ./core/nodehealth/... ./core/resource/ ./core/wire/... ./core/controller/ ./core/ca/... ./core/hostport/... ./core/leader/...\n") {
		t.Error("store-etcd job must run the store, liveness, nodehealth, resource, wire, controller, ca, hostport and leader tests with -race and the etcd tag")
	}
	if !strings.Contains(drt, `-tags "drt etcd" ./core/drt/etcddrt`) {
		t.Error("drt workflow must run the etcd differential tests in ./core/drt/etcddrt")
	}
	if fileExists(repoFile(t, "core/drt/store_etcd_drt_test.go")) {
		t.Error("core/drt/store_etcd_drt_test.go must be moved to core/drt/etcddrt/store_etcd_drt_test.go")
	}
	for _, body := range []string{job, drt} {
		if strings.Contains(body, " -run ") {
			t.Error("etcd test steps must not narrow the run with -run; a filter that matches nothing still passes")
		}
	}

	for rel, want := range map[string]string{
		"core/store/etcdstore/etcdstore_test.go":         "//go:build etcd",
		"core/store/etcdstore/faults_test.go":            "//go:build etcd",
		"core/store/etcdstore/cotenancy_test.go":         "//go:build etcd",
		"core/store/etcdstore/partition_test.go":         "//go:build etcd",
		"core/store/etcdstore/etcdtest/etcdtest_test.go": "//go:build etcd",
		"core/store/tenant/tenant_etcd_test.go":          "//go:build etcd",
		"core/store/watchcache/watchcache_etcd_test.go":  "//go:build etcd",
		"core/liveness/registry_etcd_test.go":            "//go:build etcd",
		"core/nodehealth/registry_etcd_test.go":          "//go:build etcd",
		"core/resource/objects_etcd_test.go":             "//go:build etcd",
		"core/wire/wire_etcd_test.go":                    "//go:build etcd",
		"core/controller/controller_etcd_test.go":        "//go:build etcd",
		"core/drt/store_drt_test.go":                     "//go:build drt",
		"core/drt/store_tenant_drt_test.go":              "//go:build drt",
		"core/drt/keyspace_drt_test.go":                  "//go:build drt",
		"core/drt/watchcache_drt_test.go":                "//go:build drt",
		"core/drt/liveness_drt_test.go":                  "//go:build drt",
		"core/drt/envelope_drt_test.go":                  "//go:build drt",
		"core/drt/refs_drt_test.go":                      "//go:build drt",
		"core/drt/orderedset_drt_test.go":                "//go:build drt",
		"core/drt/patch_drt_test.go":                     "//go:build drt",
		"core/drt/ownership_drt_test.go":                 "//go:build drt",
		"core/drt/node_drt_test.go":                      "//go:build drt",
		"core/drt/netpol_drt_test.go":                    "//go:build drt",
		"core/drt/esr_drt_test.go":                       "//go:build drt",
		"core/drt/k8smap_drt_test.go":                    "//go:build drt",
		"core/node/containerd_linux_test.go":             "//go:build linux && containerd",
		"core/netpol/nftables_linux_test.go":             "//go:build linux && nftables",
		"core/netpol/nftables_binding_linux_test.go":     "//go:build linux && nftables",
		"core/netpol/nftables_input_linux_test.go":       "//go:build linux && nftables",
		"core/drt/store_harness.go":                      "//go:build drt",
		"core/drt/etcddrt/store_etcd_drt_test.go":        "//go:build drt && etcd",
	} {
		firstLine, _, _ := strings.Cut(readRepoFile(t, rel), "\n")
		if firstLine != want {
			t.Errorf("%s first line = %q, want %q", rel, firstLine, want)
		}
	}
	for rel, fns := range map[string][]string{
		"core/store/etcdstore/etcdstore_test.go":          {"func TestServerIsEtcd36(", "func TestContract(", "func TestLinearizability(", "func TestEmptyPrefixCoversEveryKey(", "func TestCompareOnlyTxnIsLinearizable(", "func TestWatchFromNowStartsAfterTheCall(", "func TestWatchFromNowAnswersProgressOnAnIdleStore(", "func TestWatchBelowCompactionEndsCompactedOnALaggingFollower("},
		"core/store/etcdstore/faults_test.go":             {"func TestLinearizabilityAcrossMemberFailures(", "func TestWatchAcrossMemberFailures("},
		"core/store/etcdstore/cotenancy_test.go":          {"func TestCotenancyMeasurement("},
		"core/store/etcdstore/partition_test.go":          {"func TestLinearizabilityAcrossMajorityLossAndPartitions(", "func TestMajorityLossRejectsStrongOperations(", "func TestIsolatedMemberDoesNotServeStaleState(", "func TestWatchOnIsolatedMemberEndsAndResumesElsewhere("},
		"core/store/etcdstore/etcdtest/etcdtest_test.go":  {"func TestIsolatedFollowerStopsReceivingWrites(", "func TestIsolatedLeaderIsReplaced("},
		"core/store/etcdstore/etcdtest/peerproxy_test.go": {"func TestPeerProxyForwardsUncutPOST(", "func TestPeerProxyHoldsCutPOSTAndClosesOnHeal(", "func TestPeerProxyStopsInFlightStreamWhileCut(", "func TestPeerProxyKeepsBackendSilentWhenClientClosesDuringCut(", "func TestPeerProxyFailClosedOnRaftPaths(", "func TestPeerProxyAbortsWhenBackendDown("},
		"core/store/memstore/memstore_test.go":            {"func TestContract(", "func TestLinearizability("},
		"core/store/storetest/cotenancy_test.go":          {"func TestMeasureCotenancy(", "func TestMeasureCotenancyReturnsTxnError(", "func TestSummarizeLatencies("},
		"core/store/tenant/tenant_test.go":                {"func TestValidateName(", "func TestViewHasNoCompact(", "func TestIsolation(", "func TestContract(", "func TestLinearizability("},
		"core/store/tenant/tenant_etcd_test.go":           {"func TestEtcdIsolation(", "func TestEtcdContract(", "func TestEtcdLinearizability("},
		"core/store/watchcache/linearizability_test.go":   {"func TestLinearizability(", "func TestLinearizabilityServesFromCache(", "func TestLinearizabilityCatchesStaleCacheReads("},
		"core/store/watchcache/manager_test.go":           {"func TestManagerCompaction(", "func TestManagerCompactLaggingCache(", "func TestManagerTenantIsolationAndRelativeKeys("},
		"core/store/watchcache/watchcache_etcd_test.go":   {"func TestEtcdReadYourWrites(", "func TestEtcdQuietPrefix(", "func TestEtcdFallback(", "func TestEtcdExactRevisions(", "func TestEtcdWatchFromRev(", "func TestEtcdWatchList(", "func TestEtcdBookmarks(", "func TestEtcdTooOld(", "func TestEtcdRelist(", "func TestEtcdStress(", "func TestEtcdLinearizability(", "func TestEtcdLinearizabilityAcrossLeaderFailure(", "func TestEtcdManagerCompaction(", "func TestEtcdManagerLaggingCache("},
		"core/controller/controller_etcd_test.go":         {"func TestEtcdControllerRoC("},
		"core/nodehealth/registry_etcd_test.go":           {"func TestEtcdRegistry("},
		"core/drt/etcddrt/store_etcd_drt_test.go":         {"func TestEtcdStoreMatchesLeanModel("},
		"core/drt/store_tenant_drt_test.go":               {"func TestTenantViewMatchesLeanModel("},
		"core/drt/store_drt_test.go": {
			"func TestStoreMatchesLeanModel(",
			"func TestStoreCasesReachEveryOutcome(",
			"func TestStoreComparisonDetectsEveryFieldMutation(",
			"func TestStoreDRTCatchesBrokenImplementations(",
		},
		"core/drt/keyspace_drt_test.go": {
			"func TestKeyspaceMatchesLeanModel(",
			"func TestKeyspaceCasesReachEveryOutcome(",
			"func TestKeyspaceComparisonDetectsEveryFieldMutation(",
		},
		"core/drt/watchcache_drt_test.go": {
			"func TestWatchCacheMatchesLeanModel(",
			"func TestWatchCacheCasesReachEveryOutcome(",
			"func TestWatchCacheComparisonDetectsEveryFieldMutation(",
			"func TestWatchCacheDRTCatchesBrokenImplementations(",
		},
		"core/drt/liveness_drt_test.go": {
			"func TestLivenessMatchesLeanModel(",
			"func TestLivenessGeneratorCoverage(",
			"func TestLivenessComparisonDetectsEveryFieldMutation(",
			"func TestLivenessDRTCatchesBrokenImplementations(",
		},
		"core/drt/envelope_drt_test.go": {
			"func TestEnvelopeMatchesLeanModel(",
			"func TestEnvelopeCasesReachEveryOutcome(",
			"func TestEnvelopeComparisonDetectsEveryFieldMutation(",
			"func TestEnvelopeDRTCatchesBrokenImplementations(",
		},
		"core/drt/refs_drt_test.go": {
			"func TestRefsMatchesLeanModel(",
			"func TestRefsCasesReachEveryOutcome(",
			"func TestRefsComparisonDetectsEveryFieldMutation(",
			"func TestRefsDRTCatchesBrokenImplementations(",
		},
		"core/drt/orderedset_drt_test.go": {
			"func TestOrderedSetMatchesLeanModel(",
			"func TestOrderedSetCasesReachEveryOutcome(",
			"func TestOrderedSetComparisonDetectsEveryFieldMutation(",
			"func TestOrderedSetDRTCatchesBrokenImplementations(",
		},
		"core/drt/patch_drt_test.go": {
			"func TestPatchMatchesLeanModel(",
			"func TestPatchCasesReachEveryOutcome(",
			"func TestPatchComparisonDetectsEveryFieldMutation(",
			"func TestPatchDRTCatchesBrokenImplementations(",
		},
		"core/drt/ownership_drt_test.go": {
			"func TestOwnershipMatchesLeanModel(",
			"func TestOwnershipCasesReachEveryOutcome(",
			"func TestOwnershipComparisonDetectsEveryFieldMutation(",
			"func TestOwnershipDRTCatchesBrokenImplementations(",
		},
		"core/drt/node_drt_test.go": {
			"func TestNodeMatchesLeanModel(",
			"func TestNodeCasesReachEveryOutcome(",
			"func TestNodeComparisonDetectsEveryFieldMutation(",
			"func TestNodeDRTCatchesBrokenImplementations(",
		},
		"core/drt/netpol_drt_test.go": {
			"func TestNetpolMatchesLeanModel(",
			"func TestNetpolCasesReachEveryOutcome(",
			"func TestNetpolComparisonDetectsEveryFieldMutation(",
			"func TestNetpolDRTCatchesBrokenImplementations(",
		},
		"core/drt/esr_drt_test.go": {
			"func TestEsrMatchesLeanModel(",
			"func TestEsrCasesReachEveryOutcome(",
			"func TestEsrComparisonDetectsEveryFieldMutation(",
			"func TestEsrDRTCatchesBrokenImplementations(",
		},
		"core/drt/k8smap_drt_test.go": {
			"func TestK8sMapMatchesLeanModel(",
			"func TestK8sMapCasesReachEveryOutcome(",
			"func TestK8sMapComparisonDetectsEveryFieldMutation(",
			"func TestK8sMapDRTCatchesBrokenImplementations(",
		},
		"core/netpol/nftables_linux_test.go": {
			"func TestNftablesDefaultDenyAndMutualAllow(",
			"func TestNftablesIntraTenantDenyDualStack(",
			"func TestNftablesSourceSpoofIsBlocked(",
			"func TestNftablesHostInputGuard(",
			"func TestNftablesBridgeTableLifecycle(",
		},
		"core/netpol/nftables_binding_linux_test.go": {
			"func TestNftablesBridgeBindingBlocksL2Forgery(",
			"func TestNftablesBridgeNetfilterRefused(",
			"func TestNftablesHostInputEchoIsBoundToTheTenantGateway(",
			"func TestNftablesUnknownTenantBridgeCannotForward(",
			"func TestNftablesDeliveryIsBoundToTheTenantBridge(",
			"func TestNftablesUnrelatedBridgeStaysUntouchedByTheBridgeTable(",
			"func TestNftablesNonTenantInterfaceCannotInjectTenantSource(",
			"func TestNftablesFamilyWithoutCIDRCannotForward(",
			"func TestNftablesHostReachesContainerNeighbourDiscovery(",
			"func TestNftablesBridgeBlocksMissingFamilySpoofingOtherTenant(",
		},
		"core/netpol/nftables_input_linux_test.go": {
			"func TestNftablesInputEchoReflectionAcrossTenantsIsBlocked(",
			"func TestNftablesInputForgedReplyCannotEnterHostConversation(",
			"func TestNftablesHostReachesItsOwnGatewayOverLoopback(",
			"func TestNftablesInputNonTenantInterfaceCannotReflectIntoTenant(",
			"func TestNftablesInputKeepsIPv6NeighbourDiscoveryAndGatewayPing(",
			"func TestNftablesBridgeDropsRogueRouterAdvertisement(",
			"func TestNftablesInputUnboundSourceCannotBounceOffHost(",
			"func TestNftablesInputUnknownTenantBridgeCannotEnterHostConversation(",
		},
	} {
		body := readRepoFile(t, rel)
		for _, fn := range fns {
			if !strings.Contains(body, fn) {
				t.Errorf("%s missing %s", rel, fn)
			}
		}
	}
}

func TestNetpolNftablesJobRunsWithoutSkipping(t *testing.T) {
	job := extractJob(readRepoFile(t, ".github/workflows/ci.yml"), "netpol-nftables:")
	if job == "" {
		t.Fatal("ci.yml has no netpol-nftables job")
	}
	const (
		wantCompile = `go test -race -tags nftables -c -o "${RUNNER_TEMP}/netpol-nftables.test" ./core/netpol`
		wantRun     = `"${RUNNER_TEMP}/netpol-nftables.test" -test.v -test.count=1`
	)
	for _, needle := range []string{
		"timeout-minutes: 10",
		"contents: read",
		"persist-credentials: false",
		"CNI_PLUGINS_SHA256:",
		"sha256sum --check --strict",
		"nftables",
		"if ! command -v nft >/dev/null 2>&1 || ! command -v ip >/dev/null 2>&1; then",
		"go vet -tags nftables ./core/netpol/...",
	} {
		if !strings.Contains(job, needle) {
			t.Errorf("netpol-nftables job missing %s", needle)
		}
	}
	if !hasTrimmedLine(job, wantCompile) {
		t.Errorf("netpol-nftables job must compile test binary without sudo using %q", wantCompile)
	}
	if !hasTrimmedLine(job, wantRun) {
		t.Errorf("netpol-nftables job must run compiled test binary under sudo using %q", wantRun)
	}
	compileIdx := strings.Index(job, wantCompile)
	sudoIdx := strings.Index(job, "sudo env")
	runIdx := strings.Index(job, wantRun)
	if compileIdx < 0 || sudoIdx <= compileIdx || runIdx <= sudoIdx {
		t.Errorf("netpol-nftables job must compile before sudo and execute binary under sudo")
	}
	if strings.Contains(job, "go test -count=1 -tags nftables") {
		t.Error("netpol-nftables job must run a single -race test invocation rather than duplicating non-race and -race runs")
	}
	if strings.Contains(job, "go test -race -count=1 -tags nftables") {
		t.Error("netpol-nftables job must precompile outside sudo rather than running go test under sudo")
	}
	if strings.Contains(job, "GOCACHE=${RUNNER_TEMP}/go-build") {
		t.Error("netpol-nftables job must reuse actions/setup-go GOCACHE by compiling outside sudo")
	}
	if strings.Contains(job, " -run ") || strings.Contains(job, "-test.run") {
		t.Error("netpol-nftables test steps must not narrow the run with -run/-test.run")
	}

	netpolRoot := repoFile(t, "core/netpol")
	err := filepath.WalkDir(netpolRoot, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		dir := filepath.Dir(p)
		if dir == netpolRoot {
			return nil
		}
		relDir, relErr := filepath.Rel(repoRoot(t), dir)
		if relErr != nil {
			return relErr
		}
		pkg := "./" + filepath.ToSlash(relDir)
		if !strings.Contains(job, pkg) {
			t.Errorf("core/netpol subpackage %s contains %s but is not wired into ci.yml netpol-nftables job (which precompiles only ./core/netpol)", pkg, d.Name())
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk core/netpol: %v", err)
	}
}

func TestNodeContainerdJobRunsRaceOnlyOnNodePackage(t *testing.T) {
	job := extractJob(readRepoFile(t, ".github/workflows/ci.yml"), "node-containerd:")
	if job == "" {
		t.Fatal("ci.yml has no node-containerd job")
	}
	const (
		wantCompile = `go test -race -tags containerd -c -o "${RUNNER_TEMP}/node-containerd.test" ./core/node`
		wantRun     = `"${RUNNER_TEMP}/node-containerd.test" -test.v -test.count=1`
	)
	for _, needle := range []string{
		"timeout-minutes: 15",
		"contents: read",
		"persist-credentials: false",
		"CONTAINERD_SHA256:",
		"RUNC_SHA256:",
		"CNI_PLUGINS_SHA256:",
		"sha256sum --check --strict",
		"go vet -tags containerd ./core/node/...",
	} {
		if !strings.Contains(job, needle) {
			t.Errorf("node-containerd job missing %s", needle)
		}
	}
	if !hasTrimmedLine(job, wantCompile) {
		t.Errorf("node-containerd job must compile test binary without sudo using %q", wantCompile)
	}
	if !hasTrimmedLine(job, wantRun) {
		t.Errorf("node-containerd job must run compiled test binary under sudo using %q", wantRun)
	}
	compileIdx := strings.Index(job, wantCompile)
	firstSudoIdx := strings.Index(job, "sudo env")
	lastSudoIdx := strings.LastIndex(job, "sudo env")
	runIdx := strings.Index(job, wantRun)
	if compileIdx < 0 || firstSudoIdx <= compileIdx || lastSudoIdx <= compileIdx || runIdx <= lastSudoIdx {
		t.Error("node-containerd job must compile the test binary before sudo and run it under sudo")
	}
	const wantGocache = `"GOCACHE=${RUNNER_TEMP}/go-build"`
	gocacheIdx := strings.Index(job, wantGocache)
	if gocacheIdx <= lastSudoIdx || gocacheIdx >= runIdx || strings.Count(job, "GOCACHE=") != 1 {
		t.Errorf("node-containerd job must keep %s isolation on the sudo execution side only", wantGocache)
	}
	if strings.Contains(job, "go test -count=1 -tags containerd") {
		t.Error("node-containerd job must run a single -race test invocation rather than duplicating non-race and -race runs")
	}
	if strings.Contains(job, "./core/node/...") && strings.Contains(job, "-tags containerd -c") && strings.Contains(job, "-tags containerd -c -o \"${RUNNER_TEMP}/node-containerd.test\" ./core/node/...") {
		t.Error("node-containerd job must narrow tests to ./core/node instead of re-running ./core/node/nodesim under sudo")
	}
	if strings.Contains(job, "go test -race -count=1 -tags containerd") {
		t.Error("node-containerd job must precompile outside sudo rather than running go test under sudo")
	}
	if strings.Contains(job, " -run ") || strings.Contains(job, "-test.run") {
		t.Error("node-containerd test steps must not narrow the run with -run/-test.run")
	}
}

func TestNoRaceBuildTagIsAllowlisted(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	var got []string
	walkGoFiles(t, root, func(gf goFile) {
		if !strings.HasSuffix(gf.rel, ".go") {
			return
		}
		for _, expr := range fileBuildConstraints(t, fset, gf.path) {
			if hasNegatedBuildTag(expr, false, "race") {
				got = append(got, gf.rel)
				break
			}
		}
	})
	slices.Sort(got)
	want := []string{"core/liveness/livesim/seeds_norace_test.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("files with !race build tag = %v, want allowlist %v; update Go core (1.27) non-race step if a new !race test is added", got, want)
	}
}

func TestNoNegativeIntegrationBuildTags(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	banned := []string{"drt", "etcd", "containerd", "nftables", "k8sdiff"}
	walkGoFiles(t, root, func(gf goFile) {
		if !strings.HasSuffix(gf.rel, ".go") {
			return
		}
		for _, expr := range fileBuildConstraints(t, fset, gf.path) {
			for _, tag := range banned {
				if hasNegatedBuildTag(expr, false, tag) {
					t.Errorf("%s uses negated integration build tag !%s; negative integration tags break superset vulncheck and subpackage separation", gf.rel, tag)
				}
			}
		}
	})
}

func TestHasNegatedBuildTag(t *testing.T) {
	cases := []struct {
		line string
		tag  string
		want bool
	}{
		{"//go:build !race", "race", true},
		{"//go:build linux && !race", "race", true},
		{"//go:build !(race || linux)", "race", true},
		{"//go:build !(!(!race))", "race", true},
		{"//go:build race", "race", false},
		{"//go:build !(!race)", "race", false},
		{"//go:build !etcd", "etcd", true},
		{"//go:build drt && !etcd", "etcd", true},
		{"//go:build drt && etcd", "etcd", false},
		{"//go:build !(drt && linux)", "drt", true},
		{"// +build !containerd", "containerd", true},
		{"// +build containerd", "containerd", false},
	}
	for _, tc := range cases {
		expr, err := constraint.Parse(tc.line)
		if err != nil {
			t.Fatalf("constraint.Parse(%q): %v", tc.line, err)
		}
		if got := hasNegatedBuildTag(expr, false, tc.tag); got != tc.want {
			t.Errorf("hasNegatedBuildTag(%q, %q) = %v, want %v", tc.line, tc.tag, got, tc.want)
		}
	}
}

var shaPinnedActionsCache = regexp.MustCompile(`uses:\s*actions/cache@[0-9a-f]{40}\b`)

func TestWorkflowCachesMatchADR0044(t *testing.T) {
	for _, rel := range []string{
		".github/workflows/ci.yml",
		".github/workflows/drt.yml",
		".github/workflows/lean.yml",
	} {
		body := readRepoFile(t, rel)
		if strings.Contains(body, "cache: false") {
			t.Errorf("%s must enable Go caches (found cache: false)", rel)
		}
		lines := strings.Split(body, "\n")
		setupGoCount := 0
		for i, line := range lines {
			if !strings.Contains(line, "uses: actions/setup-go@") {
				continue
			}
			setupGoCount++
			foundCacheTrue := false
			for j := i + 1; j < len(lines); j++ {
				trimmed := strings.TrimSpace(lines[j])
				if strings.HasPrefix(trimmed, "- name:") || strings.HasPrefix(trimmed, "- uses:") || (len(lines[j]) > 0 && lines[j][0] != ' ') {
					break
				}
				if trimmed == "cache: true" {
					foundCacheTrue = true
					break
				}
			}
			if !foundCacheTrue {
				t.Errorf("%s line %d: actions/setup-go step must set cache: true", rel, i+1)
			}
		}
		if setupGoCount == 0 {
			t.Errorf("%s has no actions/setup-go step", rel)
		}
	}

	wantPrefixes := map[string]string{
		".github/workflows/lean.yml": "lean-spec-",
		".github/workflows/drt.yml":  "lean-drt-",
	}
	for _, rel := range []string{
		".github/workflows/drt.yml",
		".github/workflows/lean.yml",
	} {
		prefix := wantPrefixes[rel]
		wantKey := "key: " + prefix + "${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-${{ hashFiles('spec/**/*.lean') }}"
		wantRestoreKey := prefix + "${{ runner.os }}-${{ hashFiles('spec/lean-toolchain', 'spec/lake-manifest.json', 'spec/lakefile.toml') }}-"
		body := readRepoFile(t, rel)
		if !shaPinnedActionsCache.MatchString(body) {
			t.Errorf("%s must pin actions/cache to a 40-char commit SHA", rel)
		}
		if strings.Contains(body, "key: lean-${{ runner.os }}-") {
			t.Errorf("%s must not share unseparated lean- cache key prefix across lean.yml and drt.yml", rel)
		}
		for _, needle := range []string{
			"~/.elan",
			"spec/.lake",
			wantKey,
			wantRestoreKey,
			`if [ ! -x "${HOME}/.elan/bin/lake" ]; then`,
			"sha256sum --check --strict",
			"elan --version",
			"lake --version",
		} {
			if !strings.Contains(body, needle) {
				t.Errorf("%s missing %s", rel, needle)
			}
		}
	}
}

func fileBuildConstraints(t *testing.T, fset *token.FileSet, filePath string) []constraint.Expr {
	t.Helper()
	file, err := parser.ParseFile(fset, filePath, nil, parser.ParseComments|parser.PackageClauseOnly)
	if err != nil {
		t.Fatalf("parse %s: %v", filePath, err)
	}
	var out []constraint.Expr
	for _, cg := range file.Comments {
		if cg.Pos() > file.Package {
			break
		}
		for _, c := range cg.List {
			if !constraint.IsGoBuild(c.Text) && !constraint.IsPlusBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				t.Fatalf("parse build tag in %s (%q): %v", filePath, c.Text, err)
			}
			out = append(out, expr)
		}
	}
	return out
}

func hasNegatedBuildTag(e constraint.Expr, negated bool, target string) bool {
	switch x := e.(type) {
	case *constraint.AndExpr:
		return hasNegatedBuildTag(x.X, negated, target) || hasNegatedBuildTag(x.Y, negated, target)
	case *constraint.OrExpr:
		return hasNegatedBuildTag(x.X, negated, target) || hasNegatedBuildTag(x.Y, negated, target)
	case *constraint.NotExpr:
		return hasNegatedBuildTag(x.X, !negated, target)
	case *constraint.TagExpr:
		return negated && x.Tag == target
	default:
		return false
	}
}

func TestCorePackagesNeverSkipTests(t *testing.T) {
	root := repoRoot(t)
	err := filepath.WalkDir(filepath.Join(root, "core"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return walkErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if rel == "core/ci_test.go" {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		text := string(data)
		for _, banned := range []string{"t.Skip(", "t.Skipf(", "t.SkipNow(", ".Skip(", ".Skipf(", ".SkipNow("} {
			if strings.Contains(text, banned) {
				t.Errorf("%s calls %s; missing dependencies or oracles must fail", rel, banned)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStoreContractHasNoLeases(t *testing.T) {
	contract := readRepoFile(t, "core/store/store.go")
	for _, needle := range []string{
		"Get(ctx context.Context, key string, atRev Rev) (KV, Rev, error)",
		"Range(ctx context.Context, prefix string, atRev Rev, limit int, cont string) ([]KV, Rev, string, error)",
		"Txn(ctx context.Context, cmps []Cmp, ops []Op) (bool, Rev, error)",
		"Watch(ctx context.Context, prefix string, fromRev Rev) (WatchStream, error)",
		"CurrentRev(ctx context.Context) (Rev, error)",
		"Compact(ctx context.Context, rev Rev) error",
		"Events() <-chan Event",
		"RequestProgress(ctx context.Context) error",
	} {
		if !strings.Contains(contract, needle) {
			t.Errorf("store contract missing %s", needle)
		}
	}
	root := repoRoot(t)
	err := filepath.WalkDir(filepath.Join(root, "core", "store"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return walkErr
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		for _, banned := range []string{"clientv3.WithLease", "clientv3.NewLease", ".Grant(", "LeaseID", "TTL("} {
			if strings.Contains(string(data), banned) {
				t.Errorf("%s uses %s; the store contract has no leases", filepath.ToSlash(rel), banned)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoReferencesToResearchNotes(t *testing.T) {
	root := repoRoot(t)
	cmd := exec.Command("git", "ls-files", "-z")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files -z: %v", err)
	}
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		rel := filepath.ToSlash(string(entry))
		if rel == ".gitignore" || rel == "core/ci_test.go" {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(abs)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("lstat %s: %v", rel, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
			continue
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		for _, lineNum := range researchNotesRefLines(rel, string(data)) {
			t.Errorf("%s:%d: references removed research notes", rel, lineNum)
		}
	}
}

func TestResearchNotesRefLines(t *testing.T) {
	cases := []struct {
		name    string
		rel     string
		content string
		want    []int
	}{
		{
			name: "match",
			rel:  "AGENTS.md",
			content: "line one\n" +
				"see docs/research/poc.md\n" +
				"and poc.md\n" +
				"and draft_20261117_001.md\n",
			want: []int{2, 3, 4},
		},
		{
			name:    "no match",
			rel:     "README.md",
			content: "clean line\nanother clean line\n",
			want:    nil,
		},
		{
			name: "accepted ADR skipped",
			rel:  "docs/ADR/0001-example.md",
			content: "---\n" +
				"title: Example\n" +
				"status: accepted\n" +
				"---\n\n" +
				"Historical note: docs/research/poc.md\n",
			want: nil,
		},
		{
			name: "proposed ADR checked",
			rel:  "docs/ADR/0099-example.md",
			content: "---\n" +
				"title: Example\n" +
				"status: proposed\n" +
				"---\n\n" +
				"status: accepted\n" +
				"Ref: docs/research/poc.md\n",
			want: []int{7},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := researchNotesRefLines(tc.rel, tc.content)
			if !slices.Equal(got, tc.want) {
				t.Errorf("researchNotesRefLines(%q, ...) = %v, want %v", tc.rel, got, tc.want)
			}
		})
	}
}

var researchNoteNeedles = []string{
	"docs/research",
	"poc.md",
	"draft_20261117_001",
}

func researchNotesRefLines(rel, content string) []int {
	rel = filepath.ToSlash(rel)
	if rel == ".gitignore" || rel == "core/ci_test.go" || isAcceptedADR(rel, content) {
		return nil
	}
	var lines []int
	for i, line := range strings.Split(content, "\n") {
		for _, needle := range researchNoteNeedles {
			if strings.Contains(line, needle) {
				lines = append(lines, i+1)
				break
			}
		}
	}
	return lines
}

func isAcceptedADR(rel, content string) bool {
	if path.Dir(rel) != "docs/ADR" || !strings.HasSuffix(rel, ".md") {
		return false
	}
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], "\r") != "---" {
		return false
	}
	accepted := false
	for _, line := range lines[1:] {
		trimmed := strings.TrimRight(line, "\r")
		if trimmed == "---" {
			return accepted
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok {
			if strings.TrimSpace(k) == "status" && strings.Trim(strings.TrimSpace(v), `"'`) == "accepted" {
				accepted = true
			}
		}
	}
	return false
}

func TestAgentInstructionsMatchTheGoAndLeanSplit(t *testing.T) {
	body := readRepoFile(t, "AGENTS.md")
	if strings.Contains(body, "実装言語・ストア構成・拡張モデルは未決定") {
		t.Error("AGENTS.md still says the implementation language is undecided")
	}
	if !strings.Contains(body, "go test ./...") {
		t.Error("AGENTS.md verification commands must include go test ./...")
	}
	if !strings.Contains(body, "lake build") {
		t.Error("AGENTS.md verification commands must include lake build")
	}
	for _, needle := range []string{
		"go test -tags drt ./core/drt/...",
		"go test -tags etcd ./core/store/... ./core/liveness/ ./core/nodehealth/... ./core/resource/ ./core/wire/ ./core/controller/",
		`go test -tags "drt etcd" ./core/drt/...`,
		"NAYUTAR_ETCD_BIN",
		"lake comparator",
		"spec/Nayutar/Statements",
	} {
		if !strings.Contains(body, needle) {
			t.Errorf("AGENTS.md must document %s", needle)
		}
	}
}

var (
	yamlIfKey                = regexp.MustCompile(`^\s*(?:-\s+)*(?:if|"if"|'if')\s*:`)
	yamlBlockScalarIndicator = regexp.MustCompile(`^[|>](?:[+-][1-9]?|[1-9][+-]?)?$`)
	yamlFilterKey            = regexp.MustCompile(`^\s*["']?(paths|paths-ignore|types|tags|tags-ignore)["']?\s*:`)
	yamlBranchLine           = regexp.MustCompile(`^\s*-\s+main\s*$`)
)

type yamlFlowFrame struct {
	kind      byte
	expectKey bool
}

// workflowIfKeyLines returns trimmed YAML lines that declare an if: key
// (block mapping, first key of a sequence item, or flow mapping) while skipping
// indented block scalar bodies such as run: | scripts and heredocs.
func workflowIfKeyLines(body string) []string {
	var hits []string
	inBlockScalar := false
	blockParentIndent := 0
	var flowStack []yamlFlowFrame

	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if inBlockScalar {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if leadingSpaces(line) > blockParentIndent {
				continue
			}
			inBlockScalar = false
		}

		clean := stripYAMLComment(line)
		if strings.TrimSpace(clean) == "" {
			continue
		}

		if len(flowStack) > 0 {
			if scanFlowForIfKey(clean, &flowStack) {
				hits = append(hits, strings.TrimSpace(line))
			}
			continue
		}

		matched := yamlIfKey.MatchString(clean)
		if flowExpr, ok := flowStartOnLine(clean); ok {
			if scanFlowForIfKey(flowExpr, &flowStack) {
				matched = true
			}
		}
		if matched {
			hits = append(hits, strings.TrimSpace(line))
		}

		if len(flowStack) == 0 {
			if parentIndent, ok := blockScalarParentIndent(clean); ok {
				inBlockScalar = true
				blockParentIndent = parentIndent
			}
		}
	}
	return hits
}

func skipLeadingSequenceMarkers(line string) (rest string, itemCol int, lastDashCol int) {
	i := leadingSpaces(line)
	lastDashCol = -1
	for i < len(line) && line[i] == '-' {
		if i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t' {
			lastDashCol = i
			i++
			for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			continue
		}
		break
	}
	return line[i:], i, lastDashCol
}

func splitYAMLMappingKeyValue(rest string) (val string, ok bool) {
	if rest == "" {
		return "", false
	}
	if rest[0] == '"' || rest[0] == '\'' {
		quote := rest[0]
		i := 1
		for i < len(rest) {
			if quote == '"' && rest[i] == '\\' && i+1 < len(rest) {
				i += 2
				continue
			}
			if quote == '\'' && rest[i] == '\'' && i+1 < len(rest) && rest[i+1] == '\'' {
				i += 2
				continue
			}
			if rest[i] == quote {
				i++
				break
			}
			i++
		}
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
			i++
		}
		if i < len(rest) && rest[i] == ':' {
			return strings.TrimSpace(rest[i+1:]), true
		}
		return "", false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] == ':' && (i+1 == len(rest) || rest[i+1] == ' ' || rest[i+1] == '\t') {
			return strings.TrimSpace(rest[i+1:]), true
		}
	}
	return "", false
}

func flowStartOnLine(clean string) (string, bool) {
	rest, _, _ := skipLeadingSequenceMarkers(clean)
	if rest == "" {
		return "", false
	}
	if rest[0] == '{' || rest[0] == '[' {
		return rest, true
	}
	if val, ok := splitYAMLMappingKeyValue(rest); ok && len(val) > 0 && (val[0] == '{' || val[0] == '[') {
		return val, true
	}
	return "", false
}

func blockScalarParentIndent(clean string) (int, bool) {
	rest, itemCol, lastDashCol := skipLeadingSequenceMarkers(clean)
	trimmed := strings.TrimSpace(rest)
	if lastDashCol >= 0 && yamlBlockScalarIndicator.MatchString(trimmed) {
		return lastDashCol, true
	}
	if val, ok := splitYAMLMappingKeyValue(rest); ok && yamlBlockScalarIndicator.MatchString(val) {
		return itemCol, true
	}
	return 0, false
}

func scanFlowForIfKey(s string, stack *[]yamlFlowFrame) bool {
	found := false
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		if len(*stack) > 0 && (*stack)[len(*stack)-1].kind == '{' && (*stack)[len(*stack)-1].expectKey {
			if s[i] == '}' {
				*stack = (*stack)[:len(*stack)-1]
				i++
				continue
			}
			if s[i] == ',' {
				i++
				continue
			}
			key, next, ok := readFlowKey(s, i)
			if ok {
				if key == "if" {
					found = true
				}
				(*stack)[len(*stack)-1].expectKey = false
				i = next
				continue
			}
		}

		// Skip GitHub Actions expressions ${{ ... }} inside flow values so
		// braces or quotes inside expressions cannot skew flow nesting.
		if strings.HasPrefix(s[i:], "${{") {
			end := strings.Index(s[i+3:], "}}")
			if end >= 0 {
				i += 3 + end + 2
				continue
			}
		}

		switch s[i] {
		case '"', '\'':
			i = skipYAMLQuoted(s, i)
		case '{':
			*stack = append(*stack, yamlFlowFrame{kind: '{', expectKey: true})
			i++
		case '[':
			*stack = append(*stack, yamlFlowFrame{kind: '[', expectKey: false})
			i++
		case '}', ']':
			if len(*stack) > 0 {
				*stack = (*stack)[:len(*stack)-1]
			}
			i++
		case ',':
			if len(*stack) > 0 && (*stack)[len(*stack)-1].kind == '{' {
				(*stack)[len(*stack)-1].expectKey = true
			}
			i++
		default:
			i++
		}
	}
	return found
}

func readFlowKey(s string, start int) (key string, next int, ok bool) {
	if start >= len(s) {
		return "", start, false
	}
	i := start
	if s[i] == '"' || s[i] == '\'' {
		end := skipYAMLQuoted(s, i)
		key = unquoteYAML(s[i:end])
		i = end
	} else {
		for i < len(s) && s[i] != ':' && s[i] != ',' && s[i] != '}' && s[i] != ']' && s[i] != '{' && s[i] != '[' {
			i++
		}
		key = strings.TrimSpace(s[start:i])
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i < len(s) && s[i] == ':' {
		return key, i + 1, true
	}
	return "", start, false
}

func skipYAMLQuoted(s string, start int) int {
	quote := s[start]
	i := start + 1
	for i < len(s) {
		if quote == '"' && s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if quote == '\'' && s[i] == '\'' && i+1 < len(s) && s[i+1] == '\'' {
			i += 2
			continue
		}
		if s[i] == quote {
			return i + 1
		}
		i++
	}
	return len(s)
}

// checkRunsOnEveryChange keeps a workflow's checks reportable as required
// status checks: a skipped workflow, job or step leaves them pending or falsely green.
func checkRunsOnEveryChange(name, body string) []string {
	var errs []string
	for _, trigger := range []string{"push:", "pull_request:"} {
		block := extractJob(body, trigger)
		if block == "" {
			errs = append(errs, fmt.Sprintf("%s has no %s trigger", name, trigger))
			continue
		}
		var rest []string
		for _, line := range strings.Split(block, "\n")[1:] {
			if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				rest = append(rest, line)
			}
		}
		if len(rest) != 2 || strings.TrimSpace(rest[0]) != "branches:" || !yamlBranchLine.MatchString(rest[1]) {
			errs = append(errs, fmt.Sprintf("%s %s must list exactly branches: [main] and nothing else (no paths, types or other filters), got %q", name, trigger, rest))
		}
		for _, line := range strings.Split(block, "\n") {
			if yamlFilterKey.MatchString(line) {
				errs = append(errs, fmt.Sprintf("%s %s must not filter events: %q", name, trigger, strings.TrimSpace(line)))
			}
		}
	}
	for _, hit := range workflowIfKeyLines(body) {
		errs = append(errs, fmt.Sprintf("%s must not skip a job or step with an if: key: %q", name, hit))
	}
	return errs
}

func hasTrimmedLine(body, want string) bool {
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func extractJob(body, header string) string {
	lines := strings.Split(body, "\n")
	start := -1
	for i, line := range lines {
		if line == "  "+header {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		line := lines[i]
		if line != "" && line[0] != ' ' && line[0] != '#' {
			end = i
			break
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(line, ":") {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], "\n")
}

func repoFile(t *testing.T, rel string) string {
	t.Helper()
	return filepath.Join(repoRoot(t), rel)
}

var (
	shaPinnedUploadArtifact = regexp.MustCompile(`uses:\s*actions/upload-artifact@[0-9a-f]{40}\b`)
	sha256Hex64             = regexp.MustCompile(`^[0-9a-f]{64}$`)
	pinnedImageDigestRe     = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	workflowURLRe           = regexp.MustCompile(`https?://[^\s"']+`)
	yamlTimeoutMinutesKey   = regexp.MustCompile(`^\s*(?:-\s+)*["']?timeout-minutes["']?\s*:`)
	forbiddenGoTestFlagRe   = regexp.MustCompile(`(?:^|\s)--?(?:test\.)?(?:run|skip)(?:=|\s|$)`)
	setPlusERe              = regexp.MustCompile(`(?m)\bset\s+(?:[^\n#]*\s)?(?:\+[a-zA-Z]*e|\+o\s+errexit)\b`)
)

type k8sDiffEnvPin struct {
	key   string
	value string
	count int
}

var k8sDiffWorkflowPins = struct {
	cron      string
	goVersion string
	env       []k8sDiffEnvPin
	urls      []string
}{
	cron:      "17 3 * * *",
	goVersion: "1.27.3",
	env: []k8sDiffEnvPin{
		{key: "KIND_VERSION", value: "v0.33.0", count: 1},
		{key: "KIND_SHA256", value: "aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d", count: 1},
		{key: "KIND_NODE_IMAGE", value: "kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5", count: 2},
		{key: "BUSYBOX_IMAGE", value: "registry.k8s.io/e2e-test-images/busybox:1.37.0-2@sha256:690925c6f3493b235eb590113f8c481564dcd4f1962cf7d5b321f185980721ef", count: 1},
		{key: "NAYUTAR_K8S_BUSYBOX_IMAGE", value: "registry.k8s.io/e2e-test-images/busybox:1.37.0-2@sha256:690925c6f3493b235eb590113f8c481564dcd4f1962cf7d5b321f185980721ef", count: 1},
		{key: "CNI_PLUGINS_VERSION", value: "v1.9.0", count: 1},
		{key: "CNI_PLUGINS_SHA256", value: "58c03705426e929658f45a851df15a86d06ef680cacbf3f2dc127731ca265c28", count: 1},
		{key: "KWOK_VERSION", value: "v0.8.0", count: 1},
		{key: "KWOK_SHA256", value: "a4c16e6431e382dcb5c1903139344b7a68652f16a6460337fe17a678a426f405", count: 1},
		{key: "KWOK_STAGE_FAST_SHA256", value: "2f28d95564ec43056c0873f7a25ac7d2a5bba4c8496c72f8b3ee73fd4f54ee24", count: 1},
		{key: "KWOK_NODE_NOT_READY_SHA256", value: "ec9d5a1b97e99536e836b6c2df9409403ea43c49430bc0347329893d033f8977", count: 1},
		{key: "KWOK_IMAGE_TAG", value: "registry.k8s.io/kwok/kwok:v0.8.0", count: 1},
		{key: "KWOK_IMAGE", value: "registry.k8s.io/kwok/kwok:v0.8.0@sha256:6d25aa8fbdfe78845423160bf125b5513f9522e2770981f0945c2a250c2b26f0", count: 1},
		{key: "EXPECTED_KWOK_IMAGE_ID", value: "registry.k8s.io/kwok/kwok@sha256:6d25aa8fbdfe78845423160bf125b5513f9522e2770981f0945c2a250c2b26f0", count: 1},
		{key: "KNP_VERSION", value: "v1.1.3", count: 1},
		{key: "KNP_SHA256", value: "a40594785fce33ded02582117f3b78123af53c62f3b73d514f62c5541974984a", count: 1},
		{key: "KNP_IMAGE_TAG", value: "registry.k8s.io/networking/kube-network-policies:v1.1.2", count: 1},
		{key: "KNP_IMAGE", value: "registry.k8s.io/networking/kube-network-policies:v1.1.2@sha256:c671f98e444825d57c590c92da1b5e66070917c4d3dff1f9279775e6b73254fe", count: 1},
		{key: "EXPECTED_KNP_IMAGE_ID", value: "registry.k8s.io/networking/kube-network-policies@sha256:c671f98e444825d57c590c92da1b5e66070917c4d3dff1f9279775e6b73254fe", count: 1},
	},
	urls: []string{
		"https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-linux-amd64",
		"https://github.com/containernetworking/plugins/releases/download/${CNI_PLUGINS_VERSION}/${cni_archive}",
		"https://raw.githubusercontent.com/kubernetes-sigs/kube-network-policies/${KNP_VERSION}/install.yaml",
		"https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}/kwok.yaml",
		"https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}/stage-fast.yaml",
		"https://raw.githubusercontent.com/kubernetes-sigs/kwok/156033d7df7ea0e09cea82b715fe566ea68aeeb4/kustomize/stage/node/chaos/node-not-ready.yaml",
	},
}

type workflowStep struct {
	name string
	raw  string
	run  string
}

func extractJobSteps(job string) []workflowStep {
	lines := strings.Split(job, "\n")
	stepsStart := -1
	for i, line := range lines {
		if stripYAMLComment(line) == "    steps:" {
			stepsStart = i + 1
			break
		}
	}
	if stepsStart < 0 {
		return nil
	}

	var stepBlocks [][]string
	var cur []string
	inBlockScalar := false
	blockParentIndent := 0
	for i := stepsStart; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r")
		if inBlockScalar {
			if strings.TrimSpace(line) == "" || leadingSpaces(line) > blockParentIndent {
				cur = append(cur, line)
				continue
			}
			inBlockScalar = false
		}
		if strings.HasPrefix(line, "      - ") {
			if len(cur) > 0 {
				stepBlocks = append(stepBlocks, cur)
			}
			cur = []string{line}
		} else if len(cur) > 0 {
			cur = append(cur, line)
		}
		clean := stripYAMLComment(line)
		if parentIndent, ok := blockScalarParentIndent(clean); ok {
			inBlockScalar = true
			blockParentIndent = parentIndent
		}
	}
	if len(cur) > 0 {
		stepBlocks = append(stepBlocks, cur)
	}

	steps := make([]workflowStep, 0, len(stepBlocks))
	for _, blk := range stepBlocks {
		step := workflowStep{raw: strings.Join(blk, "\n")}
		for idx, line := range blk {
			clean := stripYAMLComment(line)
			rest, itemCol, _ := skipLeadingSequenceMarkers(clean)
			if strings.HasPrefix(rest, "name:") && step.name == "" {
				step.name = unquoteYAML(strings.TrimPrefix(rest, "name:"))
			}
			if strings.HasPrefix(rest, "run:") && step.run == "" {
				val := strings.TrimSpace(strings.TrimPrefix(rest, "run:"))
				if yamlBlockScalarIndicator.MatchString(val) {
					var runLines []string
					for j := idx + 1; j < len(blk); j++ {
						rline := blk[j]
						if strings.TrimSpace(rline) == "" {
							runLines = append(runLines, "")
							continue
						}
						if leadingSpaces(rline) <= itemCol {
							break
						}
						runLines = append(runLines, strings.TrimSpace(rline))
					}
					step.run = strings.Join(runLines, "\n")
				} else {
					step.run = val
				}
			}
		}
		steps = append(steps, step)
	}
	return steps
}

func findWorkflowStep(steps []workflowStep, name string) (workflowStep, bool) {
	for _, s := range steps {
		if s.name == name {
			return s, true
		}
	}
	return workflowStep{}, false
}

func findWorkflowStepIndex(steps []workflowStep, name string) int {
	for i, s := range steps {
		if s.name == name {
			return i
		}
	}
	return -1
}

func extractStepWithPaths(stepRaw string) []string {
	lines := strings.Split(stepRaw, "\n")
	for i, line := range lines {
		clean := stripYAMLComment(line)
		trimmed := strings.TrimSpace(clean)
		if !strings.HasPrefix(trimmed, "path:") {
			continue
		}
		val := strings.TrimSpace(strings.TrimPrefix(trimmed, "path:"))
		if yamlBlockScalarIndicator.MatchString(val) {
			parentIndent := leadingSpaces(clean)
			var paths []string
			for j := i + 1; j < len(lines); j++ {
				rline := strings.TrimRight(lines[j], "\r")
				if strings.TrimSpace(rline) == "" {
					continue
				}
				if leadingSpaces(rline) <= parentIndent {
					break
				}
				paths = append(paths, strings.TrimSpace(rline))
			}
			return paths
		}
		if val != "" {
			return []string{unquoteYAML(val)}
		}
	}
	return nil
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func nonBlockScalarMatchingLines(body string, re *regexp.Regexp) []string {
	var hits []string
	inBlockScalar := false
	blockParentIndent := 0
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if inBlockScalar {
			if strings.TrimSpace(line) == "" || leadingSpaces(line) > blockParentIndent {
				continue
			}
			inBlockScalar = false
		}
		clean := stripYAMLComment(line)
		if strings.TrimSpace(clean) == "" {
			continue
		}
		if re.MatchString(clean) {
			hits = append(hits, clean)
		}
		if parentIndent, ok := blockScalarParentIndent(clean); ok {
			inBlockScalar = true
			blockParentIndent = parentIndent
		}
	}
	return hits
}

func yamlEnvValues(body, key string) []string {
	prefix := key + ":"
	var vals []string
	inBlockScalar := false
	blockParentIndent := 0
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if inBlockScalar {
			if strings.TrimSpace(line) == "" || leadingSpaces(line) > blockParentIndent {
				continue
			}
			inBlockScalar = false
		}
		clean := stripYAMLComment(line)
		trimmed := strings.TrimSpace(clean)
		if strings.HasPrefix(trimmed, prefix) {
			vals = append(vals, unquoteYAML(strings.TrimPrefix(trimmed, prefix)))
		}
		if parentIndent, ok := blockScalarParentIndent(clean); ok {
			inBlockScalar = true
			blockParentIndent = parentIndent
		}
	}
	return vals
}

func TestK8sDiffWorkflowMatchesADR0045(t *testing.T) {
	body := readRepoFile(t, ".github/workflows/k8s-diff.yml")
	for _, msg := range checkK8sDiffWorkflow(body) {
		t.Error(msg)
	}

	// Verify build tag isolation and >= 30 concrete differential scenarios in core/k8sdiff.
	fset := token.NewFileSet()
	foundTagged := 0
	foundPure := 0
	walkGoFiles(t, repoFile(t, "core/k8sdiff"), func(gf goFile) {
		if !strings.HasSuffix(gf.rel, ".go") {
			return
		}
		exprs := fileBuildConstraints(t, fset, gf.path)
		hasTag := false
		for _, expr := range exprs {
			if expr.Eval(func(tag string) bool { return tag == "k8sdiff" }) && !expr.Eval(func(string) bool { return false }) {
				hasTag = true
			}
		}
		base := filepath.Base(gf.rel)
		wantTagged := strings.Contains(base, "_k8sdiff")
		if wantTagged {
			foundTagged++
			if !hasTag {
				t.Errorf("core/k8sdiff/%s must carry //go:build k8sdiff", base)
			}
		} else {
			foundPure++
			if hasTag {
				t.Errorf("core/k8sdiff/%s must not carry a k8sdiff build tag", base)
			}
		}
	})
	if foundTagged == 0 || foundPure == 0 {
		t.Errorf("core/k8sdiff expected both tagged and pure Go files, got tagged=%d pure=%d", foundTagged, foundPure)
	}

	scenarioSrc := readRepoFile(t, "core/k8sdiff/scenarios_k8sdiff_test.go")
	scenarioRe := regexp.MustCompile(`(?m)^func TestK8sDiff_S\d+_`)
	matches := scenarioRe.FindAllString(scenarioSrc, -1)
	if len(matches) < 30 {
		t.Errorf("core/k8sdiff/scenarios_k8sdiff_test.go defines %d scenarios, want at least 30", len(matches))
	}
}

func checkK8sDiffWorkflow(body string) []string {
	var errs []string

	if !hasTrimmedLine(body, "permissions: {}") {
		errs = append(errs, "k8s-diff.yml must declare top-level permissions: {}")
	}
	if extractJob(body, "pull_request:") != "" {
		errs = append(errs, "k8s-diff.yml must not declare a pull_request trigger")
	}
	pushBlock := extractJob(body, "push:")
	if pushBlock == "" {
		errs = append(errs, "k8s-diff.yml must declare a push trigger on main")
	} else {
		var rest []string
		for _, line := range strings.Split(pushBlock, "\n")[1:] {
			if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				rest = append(rest, line)
			}
		}
		if len(rest) != 2 || strings.TrimSpace(rest[0]) != "branches:" || !yamlBranchLine.MatchString(rest[1]) {
			errs = append(errs, fmt.Sprintf("k8s-diff.yml push trigger must list exactly branches: [main], got %q", rest))
		}
		for _, line := range strings.Split(pushBlock, "\n") {
			if yamlFilterKey.MatchString(line) {
				errs = append(errs, fmt.Sprintf("k8s-diff.yml push trigger must not filter events: %q", strings.TrimSpace(line)))
			}
		}
	}
	scheduleBlock := extractJob(body, "schedule:")
	if scheduleBlock == "" {
		errs = append(errs, "k8s-diff.yml must declare a daily schedule cron trigger")
	} else {
		var schedLines []string
		for _, line := range strings.Split(scheduleBlock, "\n")[1:] {
			if clean := strings.TrimSpace(stripYAMLComment(line)); clean != "" {
				schedLines = append(schedLines, clean)
			}
		}
		if len(schedLines) != 1 {
			errs = append(errs, fmt.Sprintf("k8s-diff.yml schedule must declare exactly one cron entry, got %q", schedLines))
		} else {
			rest, _, lastDash := skipLeadingSequenceMarkers(schedLines[0])
			if lastDash < 0 || !strings.HasPrefix(rest, "cron:") {
				errs = append(errs, fmt.Sprintf("k8s-diff.yml schedule entry must be '- cron: ...', got %q", schedLines[0]))
			} else if got := unquoteYAML(strings.TrimPrefix(rest, "cron:")); got != k8sDiffWorkflowPins.cron {
				errs = append(errs, fmt.Sprintf("k8s-diff.yml schedule cron = %q, want %q", got, k8sDiffWorkflowPins.cron))
			}
		}
	}
	if !hasTrimmedLine(body, "workflow_dispatch:") {
		errs = append(errs, "k8s-diff.yml must declare workflow_dispatch")
	}
	if !hasTrimmedLine(body, "cancel-in-progress: false") {
		errs = append(errs, "k8s-diff.yml concurrency must set cancel-in-progress: false")
	}
	for _, hit := range workflowIfKeyLines(body) {
		errs = append(errs, fmt.Sprintf("k8s-diff.yml must not skip a job or step with an if: key: %q", hit))
	}

	// Lock job-level timeout-minutes: 20 exactly and forbid any other timeout-minutes.
	timeoutLines := nonBlockScalarMatchingLines(body, yamlTimeoutMinutesKey)
	if len(timeoutLines) != 1 || timeoutLines[0] != "    timeout-minutes: 20" {
		errs = append(errs, fmt.Sprintf("k8s-diff.yml must declare exactly one job-level '    timeout-minutes: 20' and no other timeout-minutes, got %q", timeoutLines))
	}

	job := extractJob(body, "k8s-diff:")
	if job == "" {
		return append(errs, "k8s-diff.yml has no k8s-diff job")
	}
	if strings.Contains(job, "ubuntu-latest") {
		errs = append(errs, "k8s-diff.yml must pin runs-on: ubuntu-24.04 instead of ubuntu-latest")
	}
	if strings.Contains(job, "actions/cache") {
		errs = append(errs, "k8s-diff.yml must not cache kindest/node images with actions/cache")
	}
	for _, needle := range []string{
		"runs-on: ubuntu-24.04",
		"contents: read",
		"persist-credentials: false",
		fmt.Sprintf("go-version: %q", k8sDiffWorkflowPins.goVersion),
		"cache: true",
		"go vet -tags k8sdiff ./core/k8sdiff/...",
		"go vet ./cmd/k8sdiff-record/...",
		`go build -o "${RUNNER_TEMP}/k8sdiff-record" ./cmd/k8sdiff-record`,
		"go vet ./cmd/lk-node/...",
		`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "${RUNNER_TEMP}/lk-node" ./cmd/lk-node`,
		"sudo sysctl -w fs.inotify.max_user_watches=524288 fs.inotify.max_user_instances=512",
		"kubeadm.k8s.io/v1beta4",
		"- name: \"etcd-compaction-interval\"\n                        value: \"5s\"",
		"- name: \"watch-cache-sizes\"\n                        value: \"secrets#0\"",
		`docker exec nayutar-k8sdiff-control-plane crictl pull "${BUSYBOX_IMAGE}"`,
		"./loopback ./bridge ./host-local",
		"nayutar-k8sdiff-control-plane:/opt/nayutar-cni/bin/",
		`NAYUTAR_K8S_LK_NODE_BIN: "${{ runner.temp }}/lk-node"`,
		`NAYUTAR_K8S_NODE_CONTAINER: "nayutar-k8sdiff-control-plane"`,
		`NAYUTAR_K8S_CNI_BIN_DIR: "/opt/nayutar-cni/bin"`,
		`kubectl apply -f "${RUNNER_TEMP}/node-not-ready.yaml"`,
		"kube-network-policies",
	} {
		if !strings.Contains(job, needle) {
			errs = append(errs, fmt.Sprintf("k8s-diff job missing %q", needle))
		}
	}

	for _, pin := range k8sDiffWorkflowPins.env {
		vals := yamlEnvValues(job, pin.key)
		if len(vals) != pin.count {
			errs = append(errs, fmt.Sprintf("k8s-diff job env %s count = %d, want %d", pin.key, len(vals), pin.count))
			continue
		}
		for _, v := range vals {
			if strings.HasSuffix(pin.key, "_SHA256") && !sha256Hex64.MatchString(v) {
				errs = append(errs, fmt.Sprintf("k8s-diff job env %s=%q must be a 64-char hex sha256 digest", pin.key, v))
			}
			if (strings.HasSuffix(pin.key, "_IMAGE") || strings.HasSuffix(pin.key, "_IMAGE_ID")) && !pinnedImageDigestRe.MatchString(v) {
				errs = append(errs, fmt.Sprintf("k8s-diff job image env %s=%q must end with @sha256:<64 hex digits>", pin.key, v))
			}
			if v != pin.value {
				errs = append(errs, fmt.Sprintf("k8s-diff job env %s = %q, want %q", pin.key, v, pin.value))
			}
		}
	}

	gotURLs := workflowURLRe.FindAllString(job, -1)
	if !slices.Equal(gotURLs, k8sDiffWorkflowPins.urls) {
		errs = append(errs, fmt.Sprintf("k8s-diff job download URLs = %q, want %q", gotURLs, k8sDiffWorkflowPins.urls))
	}

	steps := extractJobSteps(job)

	inotifyStepIdx := -1
	createClusterStepIdx := -1
	for i, step := range steps {
		if strings.Contains(step.run, "sudo sysctl -w fs.inotify.max_user_watches=524288 fs.inotify.max_user_instances=512") {
			inotifyStepIdx = i
		}
		if strings.Contains(step.run, "kind create cluster") {
			createClusterStepIdx = i
		}
	}
	if inotifyStepIdx < 0 || createClusterStepIdx < 0 {
		errs = append(errs, fmt.Sprintf("k8s-diff job missing inotify or kind create cluster step (inotify=%d create=%d)", inotifyStepIdx, createClusterStepIdx))
	} else if inotifyStepIdx >= createClusterStepIdx {
		errs = append(errs, "k8s-diff job must raise host inotify limits in a step before kind create cluster")
	}

	if createClusterStep, ok := findWorkflowStep(steps, "Create single-node kind cluster (Kubernetes v1.37.0)"); !ok {
		errs = append(errs, "k8s-diff job missing Create single-node kind cluster step")
	} else {
		errs = append(errs, checkKindClusterAPIServerArgs(createClusterStep.raw)...)
	}

	// Every step downloading with curl must verify checksums with sha256sum --check --strict.
	for _, step := range steps {
		if strings.Contains(step.run, "curl ") && !strings.Contains(step.run, "sha256sum --check --strict") {
			errs = append(errs, fmt.Sprintf("k8s-diff step %q downloads with curl without sha256sum --check --strict", step.name))
		}
	}

	// Lock per-artifact checksum verification on kind, CNI tarball, and KNP/KWOK manifests.
	if kindStep, ok := findWorkflowStep(steps, "Install kind v0.33.0 with SHA-256 verification"); !ok {
		errs = append(errs, "k8s-diff job missing kind install step")
	} else {
		chk := `printf '%s  %s\n' "${KIND_SHA256}" "${RUNNER_TEMP}/kind" | sha256sum --check --strict`
		chkIdx := strings.Index(kindStep.run, chk)
		instIdx := strings.Index(kindStep.run, "sudo install ")
		if chkIdx < 0 {
			errs = append(errs, "kind install step must verify ${RUNNER_TEMP}/kind against ${KIND_SHA256} with sha256sum --check --strict")
		} else if instIdx < 0 || chkIdx >= instIdx {
			errs = append(errs, "kind install step must verify sha256sum before installing kind")
		}
	}

	if cniStep, ok := findWorkflowStep(steps, "Provision CNI plugins v1.9.0 in kind node with SHA-256 verification"); !ok {
		errs = append(errs, "k8s-diff job missing CNI provisioning step")
	} else {
		chk := `printf '%s  %s\n' "${CNI_PLUGINS_SHA256}" "${RUNNER_TEMP}/${cni_archive}" | sha256sum --check --strict`
		chkIdx := strings.Index(cniStep.run, chk)
		tarIdx := strings.Index(cniStep.run, "tar -xzf ")
		if chkIdx < 0 {
			errs = append(errs, "CNI provisioning step must verify ${RUNNER_TEMP}/${cni_archive} against ${CNI_PLUGINS_SHA256} with sha256sum --check --strict")
		} else if tarIdx < 0 || chkIdx >= tarIdx {
			errs = append(errs, "CNI provisioning step must verify sha256sum before extracting the CNI archive")
		}
	}

	if deployStep, ok := findWorkflowStep(steps, "Install kube-network-policies and KWOK v0.8.0 with SHA-256 verification"); !ok {
		errs = append(errs, "k8s-diff job missing KNP/KWOK deploy step")
	} else {
		shaIdx := strings.Index(deployStep.run, "} | sha256sum --check --strict")
		if shaIdx < 0 {
			errs = append(errs, "KNP/KWOK deploy step must pipe manifest checksums into sha256sum --check --strict")
		}
		for _, line := range []string{
			`printf '%s  %s\n' "${KNP_SHA256}" "${RUNNER_TEMP}/kube-network-policies.yaml"`,
			`printf '%s  %s\n' "${KWOK_SHA256}" "${RUNNER_TEMP}/kwok.yaml"`,
			`printf '%s  %s\n' "${KWOK_STAGE_FAST_SHA256}" "${RUNNER_TEMP}/stage-fast.yaml"`,
			`printf '%s  %s\n' "${KWOK_NODE_NOT_READY_SHA256}" "${RUNNER_TEMP}/node-not-ready.yaml"`,
		} {
			idx := strings.Index(deployStep.run, line)
			if idx < 0 || (shaIdx >= 0 && idx >= shaIdx) {
				errs = append(errs, fmt.Sprintf("KNP/KWOK deploy step must verify %s before sha256sum --check --strict", line))
			}
		}
		pinKNP := `pin_manifest_image "${RUNNER_TEMP}/kube-network-policies.yaml" "${KNP_IMAGE_TAG}" "${KNP_IMAGE}"`
		pinKWOK := `pin_manifest_image "${RUNNER_TEMP}/kwok.yaml" "${KWOK_IMAGE_TAG}" "${KWOK_IMAGE}"`
		applyKNP := `kubectl apply -f "${RUNNER_TEMP}/kube-network-policies.yaml"`
		applyKWOK := `kubectl apply -f "${RUNNER_TEMP}/kwok.yaml"`
		pinKNPIdx := strings.Index(deployStep.run, pinKNP)
		pinKWOKIdx := strings.Index(deployStep.run, pinKWOK)
		applyKNPIdx := strings.Index(deployStep.run, applyKNP)
		applyKWOKIdx := strings.Index(deployStep.run, applyKWOK)
		if pinKNPIdx < 0 {
			errs = append(errs, "KNP/KWOK deploy step missing pin_manifest_image call for kube-network-policies.yaml")
		} else if applyKNPIdx < 0 || pinKNPIdx >= applyKNPIdx {
			errs = append(errs, "KNP/KWOK deploy step must pin kube-network-policies.yaml before kubectl apply")
		}
		if pinKWOKIdx < 0 {
			errs = append(errs, "KNP/KWOK deploy step missing pin_manifest_image call for kwok.yaml")
		} else if applyKWOKIdx < 0 || pinKWOKIdx >= applyKWOKIdx {
			errs = append(errs, "KNP/KWOK deploy step must pin kwok.yaml before kubectl apply")
		}
		applyStageFast := `kubectl apply -f "${RUNNER_TEMP}/stage-fast.yaml"`
		applyNodeNotReady := `kubectl apply -f "${RUNNER_TEMP}/node-not-ready.yaml"`
		stageFastLineIdx, nodeNotReadyLineIdx := -1, -1
		for i, line := range strings.Split(deployStep.run, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == applyStageFast {
				stageFastLineIdx = i
			}
			if trimmed == applyNodeNotReady && nodeNotReadyLineIdx < 0 {
				nodeNotReadyLineIdx = i
			}
		}
		if stageFastLineIdx < 0 {
			errs = append(errs, "KNP/KWOK deploy step missing kubectl apply for stage-fast.yaml")
		} else if shaIdx >= 0 && shaIdx >= strings.Index(deployStep.run, applyStageFast) {
			errs = append(errs, "KNP/KWOK deploy step must verify sha256sum before applying stage-fast.yaml")
		}
		if nodeNotReadyLineIdx < 0 {
			errs = append(errs, "KNP/KWOK deploy step missing kubectl apply for node-not-ready.yaml")
		} else {
			if shaIdx >= 0 && shaIdx >= strings.Index(deployStep.run, applyNodeNotReady) {
				errs = append(errs, "KNP/KWOK deploy step must verify sha256sum before applying node-not-ready.yaml")
			}
			if stageFastLineIdx >= 0 && stageFastLineIdx >= nodeNotReadyLineIdx {
				errs = append(errs, "KNP/KWOK deploy step must apply node-not-ready.yaml after stage-fast.yaml")
			}
		}
		for _, needle := range []string{
			`index(val, "@sha256:")`,
			`length(digest) != 64`,
			`unpinned image reference(s) remaining`,
		} {
			if !strings.Contains(deployStep.run, needle) {
				errs = append(errs, fmt.Sprintf("pin_manifest_image must reject unpinned remaining images (missing %q)", needle))
			}
		}
	}

	// Lock verify_pod_image_id: reads cluster containerStatuses + initContainerStatuses,
	// rejects empty imageID, exits non-zero on mismatch, writes observed imageID, and calls both checks.
	if verifyStep, ok := findWorkflowStep(steps, "Verify deployed Pod imageIDs match pinned digests"); !ok {
		errs = append(errs, "k8s-diff job missing Pod imageID verification step")
	} else {
		if firstNonEmptyLine(verifyStep.run) != "set -euo pipefail" {
			errs = append(errs, "Pod imageID verification step must start with set -euo pipefail")
		}
		for _, needle := range []string{
			`kubectl -n kube-system get pods -l "${label}"`,
			`.status.containerStatuses[*]`,
			`.status.initContainerStatuses[*]`,
			`if [ -z "${observed}" ]; then`,
			`if [ "${observed}" != "${expected}" ]; then`,
			`observed_id="${observed}"`,
			`printf '%s\n' "${observed_id}" > "${out_file}"`,
			`verify_pod_image_id "app=kwok-controller" "${EXPECTED_KWOK_IMAGE_ID}" "${RUNNER_TEMP}/kwok-image-id"`,
			`verify_pod_image_id "app=kube-network-policies" "${EXPECTED_KNP_IMAGE_ID}" "${RUNNER_TEMP}/knp-image-id"`,
		} {
			if !strings.Contains(verifyStep.run, needle) {
				errs = append(errs, fmt.Sprintf("Pod imageID verification step missing %q", needle))
			}
		}
		if strings.Contains(verifyStep.run, `"${expected}" > "${out_file}"`) {
			errs = append(errs, "Pod imageID verification step must write the observed imageID, not ${expected}")
		}
		if hasTrimmedLine(verifyStep.run, "continue") {
			errs = append(errs, "Pod imageID verification step must fail on empty imageID instead of using continue")
		}
		emptyIdx := strings.Index(verifyStep.run, `if [ -z "${observed}" ]; then`)
		mismatchIdx := strings.Index(verifyStep.run, `if [ "${observed}" != "${expected}" ]; then`)
		if emptyIdx >= 0 && !blockHasExit1(verifyStep.run[emptyIdx:]) {
			errs = append(errs, "Pod imageID verification empty-imageID branch must exit 1")
		}
		if mismatchIdx >= 0 && !blockHasExit1(verifyStep.run[mismatchIdx:]) {
			errs = append(errs, "Pod imageID verification mismatch branch must exit 1")
		}
	}

	// Lock the suite step: set -euo pipefail first, exact go test -timeout 12m, no -run/-skip,
	// and post-record test_rc re-raise plus test -s checks.
	if suiteStep, ok := findWorkflowStep(steps, "Run Kubernetes v1.37 differential oracle suite"); !ok {
		errs = append(errs, "k8s-diff job missing differential oracle suite step")
	} else {
		if firstNonEmptyLine(suiteStep.run) != "set -euo pipefail" {
			errs = append(errs, "differential oracle suite step must start with set -euo pipefail")
		}
		exactGoTest := `if go test -json -count=1 -timeout 12m -tags k8sdiff ./core/k8sdiff/... > "${RUNNER_TEMP}/k8sdiff-go-test.json"; then`
		if !hasTrimmedLine(suiteStep.run, exactGoTest) {
			errs = append(errs, fmt.Sprintf("differential oracle suite step must contain exact go test line %q", exactGoTest))
		}
		for _, line := range strings.Split(suiteStep.run, "\n") {
			if strings.Contains(line, "go test") && forbiddenGoTestFlagRe.MatchString(line) {
				errs = append(errs, fmt.Sprintf("differential oracle suite go test line must not pass -run or -skip: %q", strings.TrimSpace(line)))
			}
		}
		for _, needle := range []string{
			`"${RUNNER_TEMP}/k8sdiff-record"`,
			`-events "${RUNNER_TEMP}/k8sdiff-go-test.json"`,
			`-record-out "${RUNNER_TEMP}/k8sdiff-record.json"`,
			`-summary-out "${GITHUB_STEP_SUMMARY}"`,
			`-test-exit-code "${test_rc}"`,
		} {
			if !strings.Contains(suiteStep.run, needle) {
				errs = append(errs, fmt.Sprintf("differential oracle suite step missing %q", needle))
			}
		}
		recIdx := strings.Index(suiteStep.run, `"${RUNNER_TEMP}/k8sdiff-record"`)
		rcCheckIdx := strings.Index(suiteStep.run, `if [ "${test_rc}" -ne 0 ]; then`)
		rcExitIdx := strings.Index(suiteStep.run, `exit "${test_rc}"`)
		if recIdx < 0 || rcCheckIdx < 0 || rcExitIdx < 0 {
			errs = append(errs, "differential oracle suite step must re-raise test_rc after k8sdiff-record")
		} else if !(recIdx < rcCheckIdx && rcCheckIdx < rcExitIdx) {
			errs = append(errs, "differential oracle suite step must run k8sdiff-record before re-raising test_rc")
		}
	}

	// Single merged artifact upload requires a preceding non-empty check on both files.
	suiteStepIdx := findWorkflowStepIndex(steps, "Run Kubernetes v1.37 differential oracle suite")
	verifyArtifactsIdx := findWorkflowStepIndex(steps, "Verify differential oracle artifact files exist")
	if verifyArtifactsIdx < 0 {
		errs = append(errs, "k8s-diff job missing Verify differential oracle artifact files exist step")
	} else {
		verifyArtifactsStep := steps[verifyArtifactsIdx]
		if firstNonEmptyLine(verifyArtifactsStep.run) != "set -euo pipefail" {
			errs = append(errs, "artifact verification step must start with set -euo pipefail")
		}
		for _, want := range []string{
			`test -s "${RUNNER_TEMP}/k8sdiff-record.json"`,
			`test -s "${RUNNER_TEMP}/k8sdiff-go-test.json"`,
		} {
			if !hasTrimmedLine(verifyArtifactsStep.run, want) {
				errs = append(errs, fmt.Sprintf("artifact verification step missing %q", want))
			}
		}
	}

	var uploadStepIdxs []int
	for i, step := range steps {
		if strings.Contains(step.raw, "upload-artifact") {
			uploadStepIdxs = append(uploadStepIdxs, i)
		}
	}
	if len(uploadStepIdxs) != 1 {
		errs = append(errs, fmt.Sprintf("k8s-diff job must have exactly 1 upload-artifact step, got %d", len(uploadStepIdxs)))
	}
	uploadStepIdx := findWorkflowStepIndex(steps, "Upload differential oracle execution record")
	if uploadStepIdx < 0 {
		errs = append(errs, "k8s-diff job missing Upload differential oracle execution record step")
	} else {
		recUpload := steps[uploadStepIdx]
		if !shaPinnedUploadArtifact.MatchString(recUpload.raw) {
			errs = append(errs, "record upload step must pin actions/upload-artifact to a 40-char commit SHA")
		}
		for _, want := range []string{
			"name: k8sdiff-record-${{ github.run_id }}",
			"if-no-files-found: error",
		} {
			if !hasTrimmedLine(recUpload.raw, want) {
				errs = append(errs, fmt.Sprintf("record upload step must contain exact line %q", want))
			}
		}
		wantPaths := []string{
			"${{ runner.temp }}/k8sdiff-record.json",
			"${{ runner.temp }}/k8sdiff-go-test.json",
		}
		gotPaths := extractStepWithPaths(recUpload.raw)
		if !slices.Equal(gotPaths, wantPaths) {
			errs = append(errs, fmt.Sprintf("record upload step path = %q, want %q", gotPaths, wantPaths))
		}
	}
	if suiteStepIdx >= 0 && verifyArtifactsIdx >= 0 && uploadStepIdx >= 0 {
		if !(suiteStepIdx < verifyArtifactsIdx && verifyArtifactsIdx < uploadStepIdx) {
			errs = append(errs, "artifact verification step must run after differential oracle suite and before upload-artifact")
		}
	}

	buildLkNodeIdx := strings.Index(job, "name: Build static lk-node binary")
	cniProvisionIdx := strings.Index(job, "name: Provision CNI plugins v1.9.0 in kind node with SHA-256 verification")
	deployIdx := strings.Index(job, "rollout status deployment/kwok-controller")
	verifyIdx := strings.Index(job, "name: Verify deployed Pod imageIDs match pinned digests")
	testIdx := strings.Index(job, "go test -json -count=1 -timeout 12m -tags k8sdiff ./core/k8sdiff/...")
	recordIdx := strings.Index(job, `"${RUNNER_TEMP}/k8sdiff-record" \`)
	verifyArtifactsPos := strings.Index(job, "name: Verify differential oracle artifact files exist")
	uploadIdx := strings.Index(job, "name: Upload differential oracle execution record")
	if buildLkNodeIdx < 0 || cniProvisionIdx < 0 || deployIdx < 0 || verifyIdx < 0 || testIdx < 0 || recordIdx < 0 || verifyArtifactsPos < 0 || uploadIdx < 0 {
		errs = append(errs, fmt.Sprintf("k8s-diff job missing required ordered steps (lk-node=%d cni=%d deploy=%d verify=%d test=%d record=%d verifyArtifacts=%d upload=%d)",
			buildLkNodeIdx, cniProvisionIdx, deployIdx, verifyIdx, testIdx, recordIdx, verifyArtifactsPos, uploadIdx))
	} else if buildLkNodeIdx >= cniProvisionIdx || cniProvisionIdx >= deployIdx || deployIdx >= verifyIdx || verifyIdx >= testIdx || testIdx >= recordIdx || recordIdx >= verifyArtifactsPos || verifyArtifactsPos >= uploadIdx {
		errs = append(errs, "k8s-diff job steps out of order: want build lk-node < provision CNI < deploy < verify imageIDs < go test -json < k8sdiff-record < verify artifact files < upload-artifact")
	}
	if setPlusERe.MatchString(job) {
		errs = append(errs, "k8s-diff job must not disable errexit with set +e or set +o errexit")
	}
	for _, forbidden := range []string{"continue-on-error", "|| true", "|| :", "|| echo", "|| exit 0", "kind load docker-image"} {
		if strings.Contains(job, forbidden) {
			errs = append(errs, fmt.Sprintf("k8s-diff job must not contain %q", forbidden))
		}
	}
	for _, line := range strings.Split(job, "\n") {
		if strings.Contains(line, "go test") && forbiddenGoTestFlagRe.MatchString(line) {
			errs = append(errs, fmt.Sprintf("k8s-diff job go test line must not pass -run or -skip: %q", strings.TrimSpace(line)))
		}
	}
	return errs
}

func blockHasExit1(s string) bool {
	fiIdx := strings.Index(s, "\nfi")
	block := s
	if fiIdx >= 0 {
		block = s[:fiIdx]
	}
	return hasTrimmedLine(block, "exit 1")
}

func extractRawStepRunLines(stepRaw string) []string {
	rawLines := strings.Split(stepRaw, "\n")
	for idx, line := range rawLines {
		clean := stripYAMLComment(line)
		rest, itemCol, _ := skipLeadingSequenceMarkers(clean)
		if !strings.HasPrefix(rest, "run:") {
			continue
		}
		val := strings.TrimSpace(strings.TrimPrefix(rest, "run:"))
		if !yamlBlockScalarIndicator.MatchString(val) {
			return []string{val}
		}
		var runLines []string
		for j := idx + 1; j < len(rawLines); j++ {
			rline := strings.TrimRight(rawLines[j], "\r")
			if strings.TrimSpace(rline) == "" {
				runLines = append(runLines, "")
				continue
			}
			if leadingSpaces(rline) <= itemCol {
				break
			}
			runLines = append(runLines, rline)
		}
		return runLines
	}
	return nil
}

func checkKindClusterAPIServerArgs(stepRaw string) []string {
	var errs []string
	lines := extractRawStepRunLines(stepRaw)
	stepRun := strings.Join(lines, "\n")

	const heredocStart = `cat > "${RUNNER_TEMP}/kind-config.yaml" <<'EOF'`
	startIdx, endIdx := -1, -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if startIdx < 0 {
			if trimmed == heredocStart {
				startIdx = i
			}
			continue
		}
		if trimmed == "EOF" {
			endIdx = i
			break
		}
	}
	if startIdx < 0 || endIdx < 0 {
		return append(errs, "kind cluster step missing heredoc writing ${RUNNER_TEMP}/kind-config.yaml")
	}

	if strings.Count(stepRun, "kind-config.yaml") != 2 {
		errs = append(errs, fmt.Sprintf("kind cluster step must reference kind-config.yaml exactly twice (heredoc + kind create --config), got %d", strings.Count(stepRun, "kind-config.yaml")))
	}

	// Join backslash-continued shell commands after the heredoc and verify kind create cluster passes --config.
	foundKindCreate := false
	for i := endIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		var cmdParts []string
		for ; i < len(lines); i++ {
			part := strings.TrimSpace(lines[i])
			if strings.HasPrefix(part, "#") {
				break
			}
			if strings.HasSuffix(part, `\`) {
				cmdParts = append(cmdParts, strings.TrimSpace(strings.TrimSuffix(part, `\`)))
				continue
			}
			cmdParts = append(cmdParts, part)
			break
		}
		cmd := strings.Join(cmdParts, " ")
		if strings.HasPrefix(cmd, "kind create cluster ") || cmd == "kind create cluster" {
			foundKindCreate = true
			if !strings.Contains(cmd, `--config "${RUNNER_TEMP}/kind-config.yaml"`) {
				errs = append(errs, `kind create cluster command must pass --config "${RUNNER_TEMP}/kind-config.yaml"`)
			}
			if strings.Count(cmd, "--config") != 1 {
				errs = append(errs, fmt.Sprintf("kind create cluster command must pass --config exactly once, got %d", strings.Count(cmd, "--config")))
			}
		}
	}
	if !foundKindCreate {
		errs = append(errs, "kind cluster step missing kind create cluster command after kind-config.yaml heredoc")
	}

	configLines := lines[startIdx+1 : endIdx]
	kindConfig := strings.Join(configLines, "\n")
	if !hasTrimmedLine(kindConfig, "apiVersion: kubeadm.k8s.io/v1beta4") {
		errs = append(errs, "kind-config.yaml missing kubeadm.k8s.io/v1beta4 patch")
	}
	if !hasTrimmedLine(kindConfig, "kind: ClusterConfiguration") {
		errs = append(errs, "kind-config.yaml missing ClusterConfiguration patch")
	}

	// Parse apiServer.extraArgs entries scoped strictly under ClusterConfiguration's apiServer block.
	type extraArg struct {
		name  string
		value string
	}
	var apiServerArgs []extraArg
	clusterCfgIndent := -1
	inV1Beta4 := false
	inClusterCfg := false
	for i := 0; i < len(configLines); i++ {
		clean := stripYAMLComment(configLines[i])
		trimmed := strings.TrimSpace(clean)
		if trimmed == "" {
			continue
		}
		indent := leadingSpaces(clean)
		if clusterCfgIndent >= 0 && indent < clusterCfgIndent {
			clusterCfgIndent = -1
			inV1Beta4 = false
			inClusterCfg = false
		}
		if trimmed == "apiVersion: kubeadm.k8s.io/v1beta4" {
			inV1Beta4 = true
			inClusterCfg = false
			clusterCfgIndent = indent
			continue
		}
		if trimmed == "kind: ClusterConfiguration" && inV1Beta4 && indent == clusterCfgIndent {
			inClusterCfg = true
			continue
		}
		if trimmed != "apiServer:" || !inV1Beta4 || !inClusterCfg || indent != clusterCfgIndent {
			continue
		}
		apiIndent := indent
		j := i + 1
		for ; j < len(configLines); j++ {
			innerClean := stripYAMLComment(configLines[j])
			innerTrim := strings.TrimSpace(innerClean)
			if innerTrim == "" {
				continue
			}
			innerIndent := leadingSpaces(innerClean)
			if innerIndent <= apiIndent {
				break
			}
			if innerTrim != "extraArgs:" {
				continue
			}
			extraIndent := innerIndent
			var cur extraArg
			hasCur := false
			parseField := func(s string) {
				switch {
				case strings.HasPrefix(s, "name:"):
					cur.name = unquoteYAML(strings.TrimPrefix(s, "name:"))
				case strings.HasPrefix(s, "value:"):
					cur.value = unquoteYAML(strings.TrimPrefix(s, "value:"))
				}
			}
			k := j + 1
			for ; k < len(configLines); k++ {
				itemClean := stripYAMLComment(configLines[k])
				itemTrim := strings.TrimSpace(itemClean)
				if itemTrim == "" {
					continue
				}
				if leadingSpaces(itemClean) <= extraIndent {
					break
				}
				if strings.HasPrefix(itemTrim, "- ") {
					if hasCur {
						apiServerArgs = append(apiServerArgs, cur)
					}
					cur = extraArg{}
					hasCur = true
					parseField(strings.TrimSpace(strings.TrimPrefix(itemTrim, "- ")))
					continue
				}
				if hasCur {
					parseField(itemTrim)
				}
			}
			if hasCur {
				apiServerArgs = append(apiServerArgs, cur)
			}
			j = k - 1
		}
		i = j - 1
	}

	wantArgs := []struct {
		name  string
		value string
	}{
		{name: "etcd-compaction-interval", value: "5s"},
		{name: "watch-cache-sizes", value: "secrets#0"},
	}
	for _, want := range wantArgs {
		var vals []string
		for _, got := range apiServerArgs {
			if got.name == want.name {
				vals = append(vals, got.value)
			}
		}
		if len(vals) != 1 {
			errs = append(errs, fmt.Sprintf("kind-config.yaml apiServer.extraArgs must contain %q exactly once, got %d (%q)", want.name, len(vals), vals))
		} else if vals[0] != want.value {
			errs = append(errs, fmt.Sprintf("kind-config.yaml apiServer.extraArgs %q = %q, want %q", want.name, vals[0], want.value))
		}
		if n := strings.Count(kindConfig, want.name); n != 1 {
			errs = append(errs, fmt.Sprintf("kind-config.yaml must mention %q exactly once, got %d", want.name, n))
		}
	}
	return errs
}

func TestK8sDiffWorkflowLockRejectsDangerousEdits(t *testing.T) {
	orig := readRepoFile(t, ".github/workflows/k8s-diff.yml")
	if errs := checkK8sDiffWorkflow(orig); len(errs) != 0 {
		t.Fatalf("unmodified k8s-diff.yml failed check: %v", errs)
	}

	cases := []struct {
		name   string
		mutate func(string) string
	}{
		{
			name: "F2 mismatch branch drops exit 1",
			mutate: func(s string) string {
				return strings.Replace(s, "echo \"pod (${label}) imageID mismatch: got ${observed}, want ${expected}\" >&2\n                exit 1", "echo \"pod (${label}) imageID mismatch: got ${observed}, want ${expected}\" >&2", 1)
			},
		},
		{
			name: "F2 removes kwok verify_pod_image_id call",
			mutate: func(s string) string {
				return strings.Replace(s, `verify_pod_image_id "app=kwok-controller" "${EXPECTED_KWOK_IMAGE_ID}" "${RUNNER_TEMP}/kwok-image-id"`, "# removed", 1)
			},
		},
		{
			name: "F2 removes knp verify_pod_image_id call",
			mutate: func(s string) string {
				return strings.Replace(s, `verify_pod_image_id "app=kube-network-policies" "${EXPECTED_KNP_IMAGE_ID}" "${RUNNER_TEMP}/knp-image-id"`, "# removed", 1)
			},
		},
		{
			name: "F2 writes expected constant instead of observed imageID",
			mutate: func(s string) string {
				return strings.Replace(s, `printf '%s\n' "${observed_id}" > "${out_file}"`, `printf '%s\n' "${expected}" > "${out_file}"`, 1)
			},
		},
		{
			name: "F2 replaces verify step with printing constants",
			mutate: func(s string) string {
				return strings.Replace(s, `kubectl -n kube-system get pods -l "${label}"`, `printf 'id:%s\n' "${expected}" #`, 1)
			},
		},
		{
			name: "F5 skips empty imageID with continue",
			mutate: func(s string) string {
				return strings.Replace(s, "echo \"pod (${label}) has empty imageID\" >&2\n                exit 1", "continue", 1)
			},
		},
		{
			name: "F5 drops initContainerStatuses check",
			mutate: func(s string) string {
				return strings.Replace(s, `{range .status.initContainerStatuses[*]}id:{.imageID}{"\n"}{end}`, "", 1)
			},
		},
		{
			name: "F5 drops post-rewrite unpinned image assertion",
			mutate: func(s string) string {
				return strings.Replace(s, `if (idx == 0 || length(digest) != 64 || digest ~ /[^0-9a-f]/)`, `if (0)`, 1)
			},
		},
		{
			name: "F3 inserts set +e in suite step",
			mutate: func(s string) string {
				return strings.Replace(s, "          suite_started_at=", "          set +e\n          suite_started_at=", 1)
			},
		},
		{
			name: "F3 drops test_rc re-raise in suite step",
			mutate: func(s string) string {
				return strings.Replace(s, "          if [ \"${test_rc}\" -ne 0 ]; then\n            exit \"${test_rc}\"\n          fi", "          # removed", 1)
			},
		},
		{
			name: "F3 drops test -s on record",
			mutate: func(s string) string {
				return strings.Replace(s, `test -s "${RUNNER_TEMP}/k8sdiff-record.json"`, "# removed", 1)
			},
		},
		{
			name: "splits record and events into two separate upload artifacts",
			mutate: func(s string) string {
				return strings.Replace(s,
					"          path: |\n            ${{ runner.temp }}/k8sdiff-record.json\n            ${{ runner.temp }}/k8sdiff-go-test.json\n          if-no-files-found: error",
					"          path: ${{ runner.temp }}/k8sdiff-record.json\n          if-no-files-found: error\n\n      - name: Upload differential oracle test events\n        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2\n        with:\n          name: k8sdiff-go-test-${{ github.run_id }}\n          path: ${{ runner.temp }}/k8sdiff-go-test.json\n          if-no-files-found: error",
					1,
				)
			},
		},
		{
			name: "merged upload without preceding existence check step",
			mutate: func(s string) string {
				return strings.Replace(s,
					"\n      - name: Verify differential oracle artifact files exist\n        run: |\n          set -euo pipefail\n          test -s \"${RUNNER_TEMP}/k8sdiff-record.json\"\n          test -s \"${RUNNER_TEMP}/k8sdiff-go-test.json\"\n",
					"\n",
					1,
				)
			},
		},
		{
			name: "existence check covers only record file",
			mutate: func(s string) string {
				return strings.Replace(s, `test -s "${RUNNER_TEMP}/k8sdiff-go-test.json"`, "# removed", 1)
			},
		},
		{
			name: "changes daily schedule cron to weekly",
			mutate: func(s string) string {
				return strings.Replace(s, `- cron: "17 3 * * *"`, `- cron: "17 3 * * 0"`, 1)
			},
		},
		{
			name: "adds a second schedule cron entry",
			mutate: func(s string) string {
				return strings.Replace(s, "    - cron: \"17 3 * * *\"", "    - cron: \"17 3 * * *\"\n    - cron: \"0 0 * * 0\"", 1)
			},
		},
		{
			name: "moves host inotify sysctl step after kind create cluster",
			mutate: func(s string) string {
				step := "      - name: Raise host inotify limits for kind\n        run: sudo sysctl -w fs.inotify.max_user_watches=524288 fs.inotify.max_user_instances=512\n\n"
				without := strings.Replace(s, step, "", 1)
				if without == s {
					return s
				}
				return strings.Replace(without, "      - name: Provision CNI plugins", step+"      - name: Provision CNI plugins", 1)
			},
		},
		{
			name: "changes KNP manifest version to v1.1.2",
			mutate: func(s string) string {
				return strings.Replace(s, `KNP_VERSION: "v1.1.3"`, `KNP_VERSION: "v1.1.2"`, 1)
			},
		},
		{
			name: "changes KNP manifest URL to a fork",
			mutate: func(s string) string {
				return strings.Replace(s, "https://raw.githubusercontent.com/kubernetes-sigs/kube-network-policies/", "https://raw.githubusercontent.com/example-fork/kube-network-policies/", 1)
			},
		},
		{
			name: "changes kind release URL to a fork",
			mutate: func(s string) string {
				return strings.Replace(s, "https://github.com/kubernetes-sigs/kind/releases/download/", "https://github.com/example-fork/kind/releases/download/", 1)
			},
		},
		{
			name: "changes CNI plugins URL to a fork",
			mutate: func(s string) string {
				return strings.Replace(s, "https://github.com/containernetworking/plugins/releases/download/", "https://github.com/example-fork/plugins/releases/download/", 1)
			},
		},
		{
			name: "changes KWOK manifest URL to a fork",
			mutate: func(s string) string {
				return strings.Replace(s, "https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}/kwok.yaml", "https://github.com/example-fork/kwok/releases/download/${KWOK_VERSION}/kwok.yaml", 1)
			},
		},
		{
			name: "changes KWOK node-not-ready URL to a fork",
			mutate: func(s string) string {
				return strings.Replace(s, "https://raw.githubusercontent.com/kubernetes-sigs/kwok/156033d7df7ea0e09cea82b715fe566ea68aeeb4/", "https://raw.githubusercontent.com/example-fork/kwok/156033d7df7ea0e09cea82b715fe566ea68aeeb4/", 1)
			},
		},
		{
			name: "changes kind version",
			mutate: func(s string) string {
				return strings.Replace(s, `KIND_VERSION: "v0.33.0"`, `KIND_VERSION: "v0.32.0"`, 1)
			},
		},
		{
			name: "changes CNI plugins version",
			mutate: func(s string) string {
				return strings.Replace(s, `CNI_PLUGINS_VERSION: "v1.9.0"`, `CNI_PLUGINS_VERSION: "v1.8.0"`, 1)
			},
		},
		{
			name: "changes KWOK version",
			mutate: func(s string) string {
				return strings.Replace(s, `KWOK_VERSION: "v0.8.0"`, `KWOK_VERSION: "v0.7.0"`, 1)
			},
		},
		{
			name: "changes KNP image tag",
			mutate: func(s string) string {
				return strings.Replace(s, `KNP_IMAGE_TAG: "registry.k8s.io/networking/kube-network-policies:v1.1.2"`, `KNP_IMAGE_TAG: "registry.k8s.io/networking/kube-network-policies:v1.1.3"`, 1)
			},
		},
		{
			name: "changes KWOK image tag",
			mutate: func(s string) string {
				return strings.Replace(s, `KWOK_IMAGE_TAG: "registry.k8s.io/kwok/kwok:v0.8.0"`, `KWOK_IMAGE_TAG: "registry.k8s.io/kwok/kwok:v0.7.0"`, 1)
			},
		},
		{
			name: "replaces KIND_SHA256 with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces CNI_PLUGINS_SHA256 with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "58c03705426e929658f45a851df15a86d06ef680cacbf3f2dc127731ca265c28", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces KWOK_SHA256 with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "a4c16e6431e382dcb5c1903139344b7a68652f16a6460337fe17a678a426f405", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces KWOK_STAGE_FAST_SHA256 with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "2f28d95564ec43056c0873f7a25ac7d2a5bba4c8496c72f8b3ee73fd4f54ee24", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces KWOK_NODE_NOT_READY_SHA256 with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "ec9d5a1b97e99536e836b6c2df9409403ea43c49430bc0347329893d033f8977", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces KNP_SHA256 with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "a40594785fce33ded02582117f3b78123af53c62f3b73d514f62c5541974984a", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces KIND_NODE_IMAGE digest with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5", "kindest/node:v1.37.0@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces second KIND_NODE_IMAGE digest with another 64-hex digest",
			mutate: func(s string) string {
				needle := "kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5"
				idx := strings.LastIndex(s, needle)
				if idx < 0 {
					return s
				}
				return s[:idx] + "kindest/node:v1.37.0@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" + s[idx+len(needle):]
			},
		},
		{
			name: "replaces BUSYBOX_IMAGE digest with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, `BUSYBOX_IMAGE: "registry.k8s.io/e2e-test-images/busybox:1.37.0-2@sha256:690925c6f3493b235eb590113f8c481564dcd4f1962cf7d5b321f185980721ef"`, `BUSYBOX_IMAGE: "registry.k8s.io/e2e-test-images/busybox:1.37.0-2@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`, 1)
			},
		},
		{
			name: "replaces NAYUTAR_K8S_BUSYBOX_IMAGE digest with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, `NAYUTAR_K8S_BUSYBOX_IMAGE: "registry.k8s.io/e2e-test-images/busybox:1.37.0-2@sha256:690925c6f3493b235eb590113f8c481564dcd4f1962cf7d5b321f185980721ef"`, `NAYUTAR_K8S_BUSYBOX_IMAGE: "registry.k8s.io/e2e-test-images/busybox:1.37.0-2@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`, 1)
			},
		},
		{
			name: "replaces KWOK_IMAGE digest with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "registry.k8s.io/kwok/kwok:v0.8.0@sha256:6d25aa8fbdfe78845423160bf125b5513f9522e2770981f0945c2a250c2b26f0", "registry.k8s.io/kwok/kwok:v0.8.0@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces EXPECTED_KWOK_IMAGE_ID digest with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "registry.k8s.io/kwok/kwok@sha256:6d25aa8fbdfe78845423160bf125b5513f9522e2770981f0945c2a250c2b26f0", "registry.k8s.io/kwok/kwok@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces KNP_IMAGE digest with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "registry.k8s.io/networking/kube-network-policies:v1.1.2@sha256:c671f98e444825d57c590c92da1b5e66070917c4d3dff1f9279775e6b73254fe", "registry.k8s.io/networking/kube-network-policies:v1.1.2@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "replaces EXPECTED_KNP_IMAGE_ID digest with another 64-hex digest",
			mutate: func(s string) string {
				return strings.Replace(s, "registry.k8s.io/networking/kube-network-policies@sha256:c671f98e444825d57c590c92da1b5e66070917c4d3dff1f9279775e6b73254fe", "registry.k8s.io/networking/kube-network-policies@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 1)
			},
		},
		{
			name: "F4 drops CNI sha256sum verification",
			mutate: func(s string) string {
				return strings.Replace(s, `printf '%s  %s\n' "${CNI_PLUGINS_SHA256}" "${RUNNER_TEMP}/${cni_archive}" | sha256sum --check --strict`, "# removed", 1)
			},
		},
		{
			name: "F4 drops kind sha256sum verification",
			mutate: func(s string) string {
				return strings.Replace(s, `printf '%s  %s\n' "${KIND_SHA256}" "${RUNNER_TEMP}/kind" | sha256sum --check --strict`, "# removed", 1)
			},
		},
		{
			name: "F4 drops KNP manifest sha256sum entry",
			mutate: func(s string) string {
				return strings.Replace(s, `printf '%s  %s\n' "${KNP_SHA256}" "${RUNNER_TEMP}/kube-network-policies.yaml"`, "# removed", 1)
			},
		},
		{
			name: "F4 drops pin_manifest_image call for kwok",
			mutate: func(s string) string {
				return strings.Replace(s, `pin_manifest_image "${RUNNER_TEMP}/kwok.yaml" "${KWOK_IMAGE_TAG}" "${KWOK_IMAGE}"`, "# removed", 1)
			},
		},
		{
			name: "F4 drops pin_manifest_image call for knp",
			mutate: func(s string) string {
				return strings.Replace(s, `pin_manifest_image "${RUNNER_TEMP}/kube-network-policies.yaml" "${KNP_IMAGE_TAG}" "${KNP_IMAGE}"`, "# removed", 1)
			},
		},
		{
			name: "F4 replaces image digest with unpinned tag",
			mutate: func(s string) string {
				return strings.Replace(s, "registry.k8s.io/kwok/kwok:v0.8.0@sha256:6d25aa8fbdfe78845423160bf125b5513f9522e2770981f0945c2a250c2b26f0", "registry.k8s.io/kwok/kwok:v0.8.0", 1)
			},
		},
		{
			name: "F6 changes timeout-minutes 20 to 200",
			mutate: func(s string) string {
				return strings.Replace(s, "    timeout-minutes: 20", "    timeout-minutes: 200", 1)
			},
		},
		{
			name: "F6 adds step-level timeout-minutes on suite step",
			mutate: func(s string) string {
				return strings.Replace(s, "      - name: Run Kubernetes v1.37 differential oracle suite", "      - name: Run Kubernetes v1.37 differential oracle suite\n        timeout-minutes: 5", 1)
			},
		},
		{
			name: "F6 changes go test -timeout 12m to 12m5s",
			mutate: func(s string) string {
				return strings.Replace(s, "-timeout 12m ", "-timeout 12m5s ", 1)
			},
		},
		{
			name: "F6 adds -run=S01 to go test",
			mutate: func(s string) string {
				return strings.Replace(s, "-tags k8sdiff ", "-tags k8sdiff -run=S01 ", 1)
			},
		},
		{
			name: "F6 adds -skip S01 to go test",
			mutate: func(s string) string {
				return strings.Replace(s, "-tags k8sdiff ", "-tags k8sdiff -skip S01 ", 1)
			},
		},
		{
			name: "alters etcd-compaction-interval value from 5s to 5m",
			mutate: func(s string) string {
				return strings.Replace(s, "- name: \"etcd-compaction-interval\"\n                        value: \"5s\"", "- name: \"etcd-compaction-interval\"\n                        value: \"5m\"", 1)
			},
		},
		{
			name: "removes etcd-compaction-interval extraArg",
			mutate: func(s string) string {
				return strings.Replace(s, "                      - name: \"etcd-compaction-interval\"\n                        value: \"5s\"\n", "", 1)
			},
		},
		{
			name: "alters watch-cache-sizes value from secrets#0 to secrets#100",
			mutate: func(s string) string {
				return strings.Replace(s, "- name: \"watch-cache-sizes\"\n                        value: \"secrets#0\"", "- name: \"watch-cache-sizes\"\n                        value: \"secrets#100\"", 1)
			},
		},
		{
			name: "removes watch-cache-sizes extraArg",
			mutate: func(s string) string {
				return strings.Replace(s, "                      - name: \"watch-cache-sizes\"\n                        value: \"secrets#0\"\n", "", 1)
			},
		},
		{
			name: "applies node-not-ready.yaml before stage-fast.yaml",
			mutate: func(s string) string {
				return strings.Replace(s,
					"          kubectl apply -f \"${RUNNER_TEMP}/stage-fast.yaml\"\n          kubectl apply -f \"${RUNNER_TEMP}/node-not-ready.yaml\"",
					"          kubectl apply -f \"${RUNNER_TEMP}/node-not-ready.yaml\"\n          kubectl apply -f \"${RUNNER_TEMP}/stage-fast.yaml\"",
					1,
				)
			},
		},
		{
			name: "overrides etcd-compaction-interval to 5m via second extraArg",
			mutate: func(s string) string {
				target := "                      - name: \"etcd-compaction-interval\"\n                        value: \"5s\""
				return strings.Replace(s, target, target+"\n                      - name: \"etcd-compaction-interval\"\n                        value: \"5m\"", 1)
			},
		},
		{
			name: "overrides watch-cache-sizes to secrets#100 via second extraArg",
			mutate: func(s string) string {
				target := "                      - name: \"watch-cache-sizes\"\n                        value: \"secrets#0\""
				return strings.Replace(s, target, target+"\n                      - name: \"watch-cache-sizes\"\n                        value: \"secrets#100\"", 1)
			},
		},
		{
			name: "removes --config kind-config.yaml from kind create cluster",
			mutate: func(s string) string {
				return strings.Replace(s, "            --config \"${RUNNER_TEMP}/kind-config.yaml\" \\\n", "", 1)
			},
		},
		{
			name: "moves extraArgs from apiServer to controllerManager",
			mutate: func(s string) string {
				return strings.Replace(s, "                  apiServer:\n", "                  controllerManager:\n", 1)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutated := tc.mutate(orig)
			if mutated == orig {
				t.Fatalf("mutation %q did not change workflow", tc.name)
			}
			if errs := checkK8sDiffWorkflow(mutated); len(errs) == 0 {
				t.Errorf("checkK8sDiffWorkflow accepted dangerous mutation %q", tc.name)
			}
		})
	}
}

func TestWorkflowIfKeyLines(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantMatch bool
	}{
		{
			name:      "job-level if",
			yaml:      "jobs:\n  build:\n    if: ${{ github.event_name == 'never' }}\n    runs-on: ubuntu-24.04\n",
			wantMatch: true,
		},
		{
			name:      "step-level if",
			yaml:      "    steps:\n      - name: test\n        if: false\n        run: echo ok\n",
			wantMatch: true,
		},
		{
			name:      "list item starting with if",
			yaml:      "    steps:\n      - if: ${{ github.event_name == 'never' }}\n        name: test\n        run: echo ok\n",
			wantMatch: true,
		},
		{
			name:      "list item with extra spaces and double-quoted if",
			yaml:      "    steps:\n      -   \"if\": false\n        run: echo ok\n",
			wantMatch: true,
		},
		{
			name:      "list item with single-quoted if and space before colon",
			yaml:      "    steps:\n      - 'if' : false\n        run: echo ok\n",
			wantMatch: true,
		},
		{
			name:      "flow-style step mapping on one line",
			yaml:      "    steps:\n      - { name: test, if: ${{ false }}, run: echo ok }\n",
			wantMatch: true,
		},
		{
			name:      "flow-style step mapping with quoted if",
			yaml:      "    steps:\n      - {\"if\":false, \"run\": \"echo ok\"}\n",
			wantMatch: true,
		},
		{
			name:      "flow-style sequence of step mappings",
			yaml:      "    steps: [{ run: echo ok, if: false }]\n",
			wantMatch: true,
		},
		{
			name:      "flow-style job mapping",
			yaml:      "jobs:\n  build: { runs-on: ubuntu-24.04, if: false }\n",
			wantMatch: true,
		},
		{
			name:      "if with block scalar value",
			yaml:      "    steps:\n      - if: |\n          false\n        run: echo ok\n",
			wantMatch: true,
		},
		{
			name:      "sibling if after list-item run block scalar",
			yaml:      "    steps:\n      - run: |\n          echo ok\n        if: false\n",
			wantMatch: true,
		},
		{
			name:      "elif key does not match",
			yaml:      "    env:\n      elif: true\n",
			wantMatch: false,
		},
		{
			name:      "notify key does not match",
			yaml:      "    env:\n      notify: true\n",
			wantMatch: false,
		},
		{
			name:      "if-no-files-found does not match",
			yaml:      "        with:\n          if-no-files-found: error\n",
			wantMatch: false,
		},
		{
			name:      "yaml comment with if does not match",
			yaml:      "      # - if: false\n      - run: echo ok\n",
			wantMatch: false,
		},
		{
			name:      "single-line run script with shell if does not match",
			yaml:      "      - run: if [ -f a ]; then echo ok; fi\n",
			wantMatch: false,
		},
		{
			name: "run block scalar with shell if and heredoc if keys does not match",
			yaml: `    steps:
      - name: script
        run: |
          if [ -f foo ]; then
            echo bar
          fi

          cat <<'EOF'
          if: not-a-workflow-key
          - if: also-not-a-workflow-key
          { if: also-not-a-workflow-key }
          EOF
      - name: next
        run: echo ok
`,
			wantMatch: false,
		},
		{
			name:      "flow mapping with if inside quoted value does not match",
			yaml:      "    steps:\n      - { name: \"foo, if: bar\", run: \"echo ok\" }\n",
			wantMatch: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := workflowIfKeyLines(tc.yaml)
			if tc.wantMatch && len(hits) == 0 {
				t.Errorf("workflowIfKeyLines(%q) = empty, want match", tc.yaml)
			}
			if !tc.wantMatch && len(hits) > 0 {
				t.Errorf("workflowIfKeyLines(%q) = %q, want no match", tc.yaml, hits)
			}
		})
	}
}

func TestWorkflowChecksRejectInjectedIfKey(t *testing.T) {
	checks := []struct {
		name     string
		relPath  string
		stepName string
		check    func(string) []string
	}{
		{
			name:     "ci.yml",
			relPath:  ".github/workflows/ci.yml",
			stepName: "      - name: ",
			check:    checkCIWorkflow,
		},
		{
			name:     "lean.yml",
			relPath:  ".github/workflows/lean.yml",
			stepName: "      - name: ",
			check:    checkLeanWorkflow,
		},
		{
			name:     "drt.yml",
			relPath:  ".github/workflows/drt.yml",
			stepName: "      - name: ",
			check:    checkDRTWorkflow,
		},
		{
			name:     "k8s-diff.yml suite step",
			relPath:  ".github/workflows/k8s-diff.yml",
			stepName: "      - name: Run Kubernetes v1.37 differential oracle suite",
			check:    checkK8sDiffWorkflow,
		},
		{
			name:     "k8s-diff.yml upload step",
			relPath:  ".github/workflows/k8s-diff.yml",
			stepName: "      - name: Upload differential oracle execution record",
			check:    checkK8sDiffWorkflow,
		},
	}

	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			orig := readRepoFile(t, tc.relPath)
			if errs := tc.check(orig); len(errs) != 0 {
				t.Fatalf("unmodified %s failed check: %v", tc.relPath, errs)
			}
			injected := strings.Replace(orig, tc.stepName, "      - if: ${{ github.event_name == 'never' }}\n        "+strings.TrimPrefix(tc.stepName, "      - "), 1)
			if injected == orig {
				t.Fatalf("could not locate %q in %s", tc.stepName, tc.relPath)
			}
			errs := tc.check(injected)
			if !hasErrorSubstr(errs, "if:") {
				t.Errorf("check on %s with injected '- if:' did not reject it; errs=%v", tc.relPath, errs)
			}
		})
	}
}

func hasErrorSubstr(errs []string, sub string) bool {
	for _, e := range errs {
		if strings.Contains(e, sub) {
			return true
		}
	}
	return false
}
