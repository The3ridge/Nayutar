package policy

import (
	"errors"
	"io/fs"
	"sort"
	"strings"
	"time"
)

type memNode struct {
	mode   fs.FileMode
	data   []byte
	target string
}

type memInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (i memInfo) Name() string       { return i.name }
func (i memInfo) Size() int64        { return i.size }
func (i memInfo) Mode() fs.FileMode  { return i.mode }
func (i memInfo) ModTime() time.Time { return time.Time{} }
func (i memInfo) IsDir() bool        { return i.mode.IsDir() }
func (i memInfo) Sys() any           { return nil }

// memFS is an in-memory policy.FS supporting regular files, directories, and
// symlinks (including relative, absolute, dangling, and cyclic links) without
// touching the host filesystem.
type memFS struct {
	nodes map[string]memNode
}

func newMemFS() *memFS {
	return &memFS{
		nodes: map[string]memNode{
			"/": {mode: fs.ModeDir | 0o755},
		},
	}
}

func (m *memFS) addDir(abs string) {
	p := normpath(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	cur := ""
	for _, seg := range splitPath(p) {
		cur += "/" + seg
		if _, ok := m.nodes[cur]; !ok {
			m.nodes[cur] = memNode{mode: fs.ModeDir | 0o755}
		}
	}
}

func (m *memFS) addFile(abs, content string) {
	p := normpath(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	m.addDir(parentDir(p))
	m.nodes[p] = memNode{mode: 0o644, data: []byte(content)}
}

func (m *memFS) addSymlink(abs, target string) {
	p := normpath(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	m.addDir(parentDir(p))
	m.nodes[p] = memNode{mode: fs.ModeSymlink | 0o777, target: target}
}

func (m *memFS) walkPath(name string, followLast bool) (string, memNode, error) {
	if name == "" {
		return "", memNode{}, fs.ErrNotExist
	}
	pending := splitPath(name)
	if len(pending) == 0 {
		n, ok := m.nodes["/"]
		if !ok {
			return "", memNode{}, fs.ErrNotExist
		}
		return "/", n, nil
	}
	resolved := ""
	hops := 0
	for len(pending) > 0 {
		seg := pending[0]
		pending = pending[1:]
		if seg == ".." {
			resolved = parentDir(resolved)
			continue
		}
		candidate := resolved + "/" + seg
		node, ok := m.nodes[candidate]
		if !ok {
			return "", memNode{}, fs.ErrNotExist
		}
		if node.mode&fs.ModeSymlink != 0 && (followLast || len(pending) > 0) {
			hops++
			if hops > 40 {
				return "", memNode{}, errSymlinkLoop
			}
			if strings.HasPrefix(node.target, "/") {
				resolved = ""
			}
			pending = append(splitPath(node.target), pending...)
			continue
		}
		resolved = candidate
	}
	if resolved == "" {
		resolved = "/"
	}
	node, ok := m.nodes[resolved]
	if !ok {
		return "", memNode{}, fs.ErrNotExist
	}
	return resolved, node, nil
}

func (m *memFS) Lstat(name string) (fs.FileInfo, error) {
	resolved, node, err := m.walkPath(name, false)
	if err != nil {
		return nil, err
	}
	return memInfo{name: baseName(resolved), size: int64(len(node.data)), mode: node.mode}, nil
}

func (m *memFS) Stat(name string) (fs.FileInfo, error) {
	resolved, node, err := m.walkPath(name, true)
	if err != nil {
		return nil, err
	}
	return memInfo{name: baseName(resolved), size: int64(len(node.data)), mode: node.mode}, nil
}

func (m *memFS) Readlink(name string) (string, error) {
	_, node, err := m.walkPath(name, false)
	if err != nil {
		return "", err
	}
	if node.mode&fs.ModeSymlink == 0 {
		return "", fs.ErrInvalid
	}
	return node.target, nil
}

func (m *memFS) ReadFile(name string) ([]byte, error) {
	_, node, err := m.walkPath(name, true)
	if err != nil {
		return nil, err
	}
	if node.mode.IsDir() {
		return nil, errors.New("is a directory")
	}
	out := make([]byte, len(node.data))
	copy(out, node.data)
	return out, nil
}

type memDirEntry struct {
	info memInfo
}

func (d memDirEntry) Name() string               { return d.info.name }
func (d memDirEntry) IsDir() bool                { return d.info.mode.IsDir() }
func (d memDirEntry) Type() fs.FileMode          { return d.info.mode.Type() }
func (d memDirEntry) Info() (fs.FileInfo, error) { return d.info, nil }

func (m *memFS) ReadDir(name string) ([]fs.DirEntry, error) {
	resolved, node, err := m.walkPath(name, true)
	if err != nil {
		return nil, err
	}
	if !node.mode.IsDir() {
		return nil, errors.New("not a directory")
	}
	prefix := resolved
	if prefix != "/" {
		prefix += "/"
	}
	var entries []fs.DirEntry
	for k, n := range m.nodes {
		if k == resolved || !strings.HasPrefix(k, prefix) {
			continue
		}
		rest := k[len(prefix):]
		if strings.ContainsRune(rest, '/') {
			continue
		}
		entries = append(entries, memDirEntry{info: memInfo{name: rest, size: int64(len(n.data)), mode: n.mode}})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

// policyFixture mirrors the repository layout used by scripts/tests/test-agent-harness.py
// entirely in memory so policy tests run with zero OS or subprocess effects.
type policyFixture struct {
	fs          *memFS
	root        string
	repo        string
	home        string
	hostConfig  string
	storeDir    string
	locksDir    string
	managedDir  string
	symDir      string
	closure     []string
	closureErr  error
	closureFunc func(root string) ([]string, error)
}

func newPolicyFixture() *policyFixture {
	m := newMemFS()
	f := &policyFixture{
		fs:         m,
		root:       "/work",
		repo:       "/work/repo",
		home:       "/work/home",
		hostConfig: "/work/kisage/host.json",
		storeDir:   "/work/state/store",
		locksDir:   "/work/state/locks",
		managedDir: "/work/managed",
		symDir:     "/work/symlinks",
		closure: []string{
			"spec/Nayutar/Fixture/Register.lean",
			"spec/Nayutar/Store.lean",
			"spec/Nayutar/Base.lean",
			"spec/Nayutar/Sub/Hop2.lean",
		},
	}

	// Repository files
	m.addFile(f.repo+"/.git/config", "")
	m.addFile(f.repo+"/spec/comparator.json", `{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":["t"]}`)
	m.addFile(f.repo+"/spec/lakefile.toml", "name = \"nayutar\"\n\n[[lean_lib]]\nname = \"Nayutar\"\n")
	m.addFile(f.repo+"/spec/lake-manifest.json", "{}\n")
	m.addFile(f.repo+"/spec/lean-toolchain", "leanprover/lean4:v4.28.0\n")
	m.addFile(f.repo+"/spec/Nayutar/Statements.lean", "import Nayutar.Statements.Register\n")
	m.addFile(f.repo+"/spec/Nayutar/Statements/Register.lean", "import Nayutar.Fixture.Register\nimport Nayutar.Store\n")
	m.addFile(f.repo+"/spec/Nayutar/Fixture.lean", "import Nayutar.Fixture.Register\n")
	m.addFile(f.repo+"/spec/Nayutar/Fixture/Register.lean", "")
	m.addFile(f.repo+"/spec/Nayutar/Store.lean", "import Nayutar.Base\n")
	m.addFile(f.repo+"/spec/Nayutar/Base.lean", "")
	m.addFile(f.repo+"/spec/Nayutar/Unrelated.lean", "")
	m.addFile(f.repo+"/spec/Nayutar/UnimportedDraft.lean", "")
	m.addFile(f.repo+"/spec/Nayutar/Proofs.lean", "")
	m.addFile(f.repo+"/spec/Nayutar/Proofs/Register.lean", "")
	m.addFile(f.repo+"/spec/Nayutar/Drt.lean", "")
	m.addFile(f.repo+"/spec/Nayutar/Drt/Store.lean", "")

	for _, rel := range []string{
		"config/dev.lkal",
		"config/dev.schema.lkal",
		"docdag.yaml",
		".github/workflows/ci.yml",
		".github/dependabot.yml",
		".github/CODEOWNERS",
		".claude/settings.json",
		".claude/settings.local.json",
		".claude/skills/grill-with-docs/SKILL.md",
		".claude/rules/ci-workflows.md",
		".codex/hooks.json",
		".agents/hooks.json",
		".agents/skills/nayutar-mode/SKILL.md",
		"internal/agentharness/policy/paths.go",
		"cmd/nayutar-harness/main.go",
		"scripts/agent-harness/nayutar-harness",
		"scripts/agent-harness/sources.sha256",
		"scripts/agent-harness/.bin/nayutar-harness",
		"scripts/agent-harness/guard_protected_paths.py",
		"scripts/tests/test-agent-harness.py",
		"core/theoremguard.go",
		"core/theoremguard_test.go",
		"core/theoremguard_fuzz_test.go",
		"core/doc.go",
		"core/ci_test.go",
		"core/store/store.go",
		"cmd/check-protected-theorems/main.go",
		"docs/ADR/0002-x.md",
		"other/keep",
		".env",
		"secrets/token",
		"README.md",
	} {
		m.addFile(f.repo+"/"+rel, "")
	}

	// Kisage trust boundary and outside files
	m.addFile(f.home+"/.config/kisage/nayutar.json", "{}")
	m.addFile(f.storeDir+"/nayutar/rev", "")
	m.addFile(f.locksDir+"/a.lock", "")
	m.addFile(f.managedDir+"/dev.lkal", "")
	m.addFile(f.root+"/outside/keep", "")
	m.addFile(f.hostConfig, `{
		"storeDirectory": "`+f.storeDir+`",
		"lockDirectory": "`+f.locksDir+`",
		"resources": [{"managementRoot": "`+f.managedDir+`", "targetPath": "`+f.managedDir+`/dev.lkal"}]
	}`)

	// Repo-internal symlinks
	m.addSymlink(f.repo+"/links/to-statements", "../spec/Nayutar/Statements.lean")
	m.addSymlink(f.repo+"/links/to-model", "../spec/Nayutar/Store.lean")
	m.addSymlink(f.repo+"/links/to-unrelated", "../spec/Nayutar/Unrelated.lean")
	m.addSymlink(f.repo+"/links/spec-dir", "../spec")
	m.addSymlink(f.repo+"/links/store-dir", f.storeDir)
	m.addSymlink(f.repo+"/links/to-env", "../.env")
	m.addSymlink(f.repo+"/links/to-docdag", "../docdag.yaml")
	m.addSymlink(f.repo+"/links/dangling", "nowhere")
	m.addSymlink(f.repo+"/links/loop-a", "loop-b")
	m.addSymlink(f.repo+"/links/loop-b", "loop-a")
	m.addSymlink(f.repo+"/links/to-harness-go", "../internal/agentharness/policy/paths.go")
	m.addSymlink(f.repo+"/links/to-launcher", "../scripts/agent-harness/nayutar-harness")
	m.addSymlink(f.repo+"/links/to-claude-settings", "../.claude/settings.json")
	m.addSymlink(f.repo+"/links/to-ci-yml", "../.github/workflows/ci.yml")
	m.addSymlink(f.repo+"/links/to-github-dir", "../.github")
	m.addSymlink(f.repo+"/links/to-theoremguard", "../core/theoremguard.go")

	// External symlink directory (mirrors test_protected_paths sym_dir)
	m.addSymlink(f.symDir+"/to_env.txt", f.root+"/real_target/.env")
	m.addSymlink(f.symDir+"/to_env_local.txt", f.root+"/real_target/.env.production")
	m.addSymlink(f.symDir+"/to_key.txt", f.root+"/real_target/server.key")
	m.addSymlink(f.symDir+"/to_secret.txt", f.root+"/real_target/secrets/api_token")
	m.addSymlink(f.symDir+"/to_git_cfg.txt", f.root+"/real_target/.git/config")
	m.addSymlink(f.symDir+"/to_stmt.txt", f.repo+"/spec/Nayutar/Statements/Register.lean")
	m.addSymlink(f.symDir+"/to_comp.txt", f.repo+"/spec/comparator.json")
	m.addSymlink(f.symDir+"/stmt_dir", f.repo+"/spec/Nayutar/Statements")
	m.addSymlink(f.symDir+"/to_fixture.txt", f.repo+"/spec/Nayutar/Fixture/Register.lean")
	m.addSymlink(f.symDir+"/to_fixture_root.txt", f.repo+"/spec/Nayutar/Fixture.lean")
	m.addSymlink(f.symDir+"/to_lakefile.txt", f.repo+"/spec/lakefile.toml")
	m.addSymlink(f.symDir+"/to_lakefile_lean.txt", f.repo+"/spec/lakefile.lean")
	m.addSymlink(f.symDir+"/to_manifest.txt", f.repo+"/spec/lake-manifest.json")
	m.addSymlink(f.symDir+"/to_toolchain.txt", f.repo+"/spec/lean-toolchain")
	m.addSymlink(f.symDir+"/fixture_dir", f.repo+"/spec/Nayutar/Fixture")
	m.addSymlink(f.symDir+"/to_store.txt", f.repo+"/spec/Nayutar/Store.lean")
	m.addSymlink(f.symDir+"/to_repo_yaml.txt", f.repo+"/config/sneaky.yaml")
	m.addSymlink(f.symDir+"/proofs_dir", f.repo+"/spec/Nayutar/Proofs")
	m.addSymlink(f.symDir+"/to_harness_go.txt", f.repo+"/internal/agentharness/policy/paths.go")
	m.addSymlink(f.symDir+"/to_harness_bin.txt", f.repo+"/scripts/agent-harness/.bin/nayutar-harness")
	m.addSymlink(f.symDir+"/to_claude_settings.txt", f.repo+"/.claude/settings.json")
	m.addSymlink(f.symDir+"/to_codex_hooks.txt", f.repo+"/.codex/hooks.json")
	m.addSymlink(f.symDir+"/to_agents_hooks.txt", f.repo+"/.agents/hooks.json")
	m.addSymlink(f.symDir+"/to_ci_yml.txt", f.repo+"/.github/workflows/ci.yml")
	m.addSymlink(f.symDir+"/to_codeowners.txt", f.repo+"/.github/CODEOWNERS")
	m.addSymlink(f.symDir+"/to_core_doc.txt", f.repo+"/core/doc.go")
	m.addSymlink(f.symDir+"/check_theorems_dir", f.repo+"/cmd/check-protected-theorems")

	return f
}

func (f *policyFixture) env(cwd string) *Env {
	if cwd == "" {
		cwd = f.repo
	}
	closure := f.closureFunc
	if closure == nil {
		closure = func(root string) ([]string, error) {
			if f.closureErr != nil {
				return nil, f.closureErr
			}
			// Mirror core.ProtectedModelClosure fail-closed conditions:
			// spec/lakefile.lean present or spec/comparator.json missing.
			if _, err := f.fs.Lstat(joinPath(root, "spec/lakefile.lean")); err == nil {
				return nil, errors.New("spec/lakefile.lean is present")
			}
			if _, err := f.fs.Lstat(joinPath(root, "spec/comparator.json")); err != nil {
				return nil, errors.New("spec/comparator.json is missing")
			}
			if _, err := f.fs.Lstat(joinPath(root, "spec/Nayutar/Statements.lean")); err != nil {
				return nil, errors.New("spec/Nayutar/Statements.lean is missing")
			}
			return f.closure, nil
		}
	}
	return &Env{
		Cwd:              cwd,
		Home:             f.home,
		KisageHostConfig: f.hostConfig,
		HarnessRoot:      f.repo,
		FS:               f.fs,
		Closure:          closure,
	}
}
