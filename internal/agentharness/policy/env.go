// Package policy decides which edits and shell commands an agent may make in
// this repository. It reaches the outside world only through Env, so the same
// rules can be driven by any agent's hook adapter and by tests.
package policy

import (
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
)

// FS is the read-only view of the filesystem the rules need.
type FS interface {
	Lstat(name string) (fs.FileInfo, error)
	Stat(name string) (fs.FileInfo, error)
	Readlink(name string) (string, error)
	ReadFile(name string) ([]byte, error)
	ReadDir(name string) ([]fs.DirEntry, error)
}

// Env carries everything a verdict depends on besides the path or command.
type Env struct {
	// Cwd is the absolute directory relative paths resolve against.
	Cwd string
	// Home replaces a leading ~ in a path.
	Home string
	// KisageHostConfig is the KISAGE_HOST_CONFIG value; empty selects the default.
	KisageHostConfig string
	// HarnessRoot is the repository the harness itself belongs to.
	HarnessRoot string
	FS          FS
	// Closure returns the repo-relative Lean models the theorem statements
	// import under root, or an error when that cannot be decided.
	Closure func(root string) ([]string, error)

	closures map[string]closure
}

type closure struct {
	models map[string]bool
	err    error
}

const defaultKisageHostConfig = "~/.config/kisage/nayutar.json"

func (e *Env) modelClosure(root string) (map[string]bool, error) {
	if c, ok := e.closures[root]; ok {
		return c.models, c.err
	}
	list, err := e.Closure(root)
	c := closure{models: map[string]bool{}, err: err}
	for _, rel := range list {
		c.models[rel] = true
	}
	if e.closures == nil {
		e.closures = map[string]closure{}
	}
	e.closures[root] = c
	return c.models, c.err
}

func (e *Env) exists(name string) bool {
	_, err := e.FS.Stat(name)
	return err == nil
}

func (e *Env) lexists(name string) bool {
	_, err := e.FS.Lstat(name)
	return err == nil
}

// expandHomeTilde expands a leading ~ or ~/ using Env.Home. Any other leading
// tilde path (such as ~user/...) or a tilde path when Home is empty cannot be
// resolved identically across Go and Python, so ok is false.
func (e *Env) expandHomeTilde(raw string) (string, bool) {
	if !strings.HasPrefix(raw, "~") {
		return raw, true
	}
	if (raw == "~" || strings.HasPrefix(raw, "~/")) && e.Home != "" {
		p := strings.TrimRight(e.Home, "/") + raw[1:]
		if p == "" {
			p = "/"
		}
		return p, true
	}
	return raw, false
}

// lexicalAbs expands a leading ~ and makes the path absolute against Cwd
// without touching the filesystem.
func (e *Env) lexicalAbs(raw string) string {
	p, _ := e.expandHomeTilde(raw)
	if !strings.HasPrefix(p, "/") {
		p = e.Cwd + "/" + p
	}
	return normpath(p)
}

func (e *Env) lexicalAbsStrict(raw string) (string, bool) {
	p, ok := e.expandHomeTilde(raw)
	if !ok {
		return "", false
	}
	if !strings.HasPrefix(p, "/") {
		p = e.Cwd + "/" + p
	}
	return normpath(p), true
}

var (
	errSymlinkLoop = errors.New("too many levels of symbolic links")
	errEmbeddedNul = errors.New("path contains NUL byte")
)

// realpath resolves symlinks the way a non-strict resolve does: components
// that do not exist are kept as written, and a loop or NUL byte is an error.
func (e *Env) realpath(abs string) (string, error) {
	if strings.IndexByte(abs, 0) >= 0 {
		return "", errEmbeddedNul
	}
	pending := splitPath(abs)
	resolved := ""
	for hops := 0; len(pending) > 0; {
		name := pending[0]
		pending = pending[1:]
		if name == ".." {
			resolved = parentDir(resolved)
			continue
		}
		candidate := resolved + "/" + name
		info, err := e.FS.Lstat(candidate)
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			resolved = candidate
			continue
		}
		if hops++; hops > 40 {
			return "", errSymlinkLoop
		}
		target, err := e.FS.Readlink(candidate)
		if err != nil {
			resolved = candidate
			continue
		}
		if strings.IndexByte(target, 0) >= 0 {
			return "", errEmbeddedNul
		}
		if strings.HasPrefix(target, "/") {
			resolved = ""
		}
		pending = append(splitPath(target), pending...)
	}
	if resolved == "" {
		return "/", nil
	}
	return resolved, nil
}

func (e *Env) resolve(raw string) (string, error) {
	return e.realpath(e.lexicalAbs(raw))
}

// gitToplevel returns the nearest ancestor of start that holds a .git entry.
func (e *Env) gitToplevel(start string) (string, bool) {
	for dir := start; ; dir = parentDir(dir) {
		if e.exists(joinPath(dir, ".git")) {
			if real, err := e.realpath(dir); err == nil {
				return real, true
			}
			return dir, true
		}
		if dir == "/" || dir == "" {
			return "", false
		}
	}
}

func (e *Env) discoverWorktreeRoots(seed string) []string {
	dotGit := joinPath(seed, ".git")
	info, err := e.FS.Stat(dotGit)
	if err != nil {
		return nil
	}
	commonDir := ""
	if info.IsDir() {
		commonDir = dotGit
	} else {
		data, err := e.FS.ReadFile(dotGit)
		if err != nil {
			return nil
		}
		firstLine, _, _ := strings.Cut(string(data), "\n")
		firstLine = strings.TrimSpace(firstLine)
		if !strings.HasPrefix(firstLine, "gitdir:") {
			return nil
		}
		wtGitDir := strings.TrimSpace(firstLine[len("gitdir:"):])
		if wtGitDir == "" {
			return nil
		}
		if !strings.HasPrefix(wtGitDir, "/") {
			wtGitDir = normpath(joinPath(seed, wtGitDir))
		} else {
			wtGitDir = normpath(wtGitDir)
		}
		cdData, err := e.FS.ReadFile(joinPath(wtGitDir, "commondir"))
		if err != nil {
			return nil
		}
		cdLine, _, _ := strings.Cut(string(cdData), "\n")
		cdLine = strings.TrimSpace(cdLine)
		if cdLine == "" {
			return nil
		}
		if !strings.HasPrefix(cdLine, "/") {
			commonDir = normpath(joinPath(wtGitDir, cdLine))
		} else {
			commonDir = normpath(cdLine)
		}
	}
	if commonDir == "" {
		return nil
	}
	if real, err := e.realpath(commonDir); err == nil {
		commonDir = real
	}
	var found []string
	if baseName(commonDir) == ".git" {
		mainRoot := parentDir(commonDir)
		if real, err := e.realpath(mainRoot); err == nil {
			mainRoot = real
		}
		if mainRoot != "" {
			found = append(found, mainRoot)
		}
	}
	wtParent := joinPath(commonDir, "worktrees")
	entries, err := e.FS.ReadDir(wtParent)
	if err != nil {
		return found
	}
	names := make([]string, 0, len(entries))
	for _, ent := range entries {
		names = append(names, ent.Name())
	}
	slices.Sort(names)
	for _, name := range names {
		wtMeta := joinPath(wtParent, name)
		data, err := e.FS.ReadFile(joinPath(wtMeta, "gitdir"))
		if err != nil {
			continue
		}
		gdLine, _, _ := strings.Cut(string(data), "\n")
		gdLine = strings.TrimSpace(gdLine)
		if gdLine == "" {
			continue
		}
		if !strings.HasPrefix(gdLine, "/") {
			gdLine = normpath(joinPath(wtMeta, gdLine))
		} else {
			gdLine = normpath(gdLine)
		}
		if baseName(gdLine) == ".git" {
			wtRoot := parentDir(gdLine)
			if real, err := e.realpath(wtRoot); err == nil {
				wtRoot = real
			}
			if wtRoot != "" {
				found = append(found, wtRoot)
			}
		}
	}
	return found
}

func (e *Env) repoRoots() []string {
	var roots []string
	addRoot := func(r string) {
		if r != "" && !slices.Contains(roots, r) {
			roots = append(roots, r)
		}
	}
	if root, ok := e.gitToplevel(e.Cwd); ok {
		addRoot(root)
	}
	addRoot(e.HarnessRoot)
	seeds := slices.Clone(roots)
	for _, seed := range seeds {
		for _, wt := range e.discoverWorktreeRoots(seed) {
			addRoot(wt)
		}
	}
	return roots
}

var specProjectMarkers = []string{
	"spec/Nayutar/Statements.lean", "spec/comparator.json", "spec/lakefile.toml", "spec/lakefile.lean",
}

func (e *Env) hasSpecProject(root string) bool {
	for _, marker := range specProjectMarkers {
		if e.lexists(joinPath(root, marker)) {
			return true
		}
	}
	return false
}

// kisageTrustBoundary returns the host config and every store, lock and
// managed path it names.
func (e *Env) kisageTrustBoundary() []string {
	configured := e.KisageHostConfig
	if configured == "" {
		configured = defaultKisageHostConfig
	}
	hostConfig, err := e.resolve(configured)
	if err != nil {
		hostConfig = e.lexicalAbs(configured)
	}
	boundary := []string{hostConfig}
	data, err := e.FS.ReadFile(hostConfig)
	if err != nil {
		return boundary
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil {
		return boundary
	}
	candidates := []any{cfg["storeDirectory"], cfg["lockDirectory"]}
	if resources, ok := cfg["resources"].([]any); ok {
		for _, resource := range resources {
			if r, ok := resource.(map[string]any); ok {
				candidates = append(candidates, r["managementRoot"], r["targetPath"])
			}
		}
	}
	for _, candidate := range candidates {
		if s, ok := candidate.(string); ok && strings.TrimFunc(s, pySpace) != "" {
			if resolved, err := e.resolve(s); err == nil {
				boundary = append(boundary, resolved)
			}
		}
	}
	return boundary
}

// normpath collapses "." and ".." lexically; an absolute path never climbs
// above the root.
func normpath(p string) string {
	if p == "" {
		return "."
	}
	abs := strings.HasPrefix(p, "/")
	var out []string
	for _, part := range strings.Split(p, "/") {
		switch {
		case part == "" || part == ".":
		case part != "..":
			out = append(out, part)
		case len(out) > 0 && out[len(out)-1] != "..":
			out = out[:len(out)-1]
		case !abs:
			out = append(out, part)
		}
	}
	joined := strings.Join(out, "/")
	if abs {
		return "/" + joined
	}
	if joined == "" {
		return "."
	}
	return joined
}

// splitPath returns the named components of a path, without the root.
func splitPath(p string) []string {
	var parts []string
	for _, part := range strings.Split(p, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	return parts
}

func joinPath(dir, rel string) string {
	if dir == "/" {
		return "/" + rel
	}
	return dir + "/" + rel
}

func parentDir(p string) string {
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		if strings.HasPrefix(p, "/") {
			return "/"
		}
		return ""
	}
	return p[:i]
}

// inside reports whether target is root or lies below it.
func inside(target, root string) bool {
	if target == root {
		return true
	}
	if root == "/" {
		return strings.HasPrefix(target, "/")
	}
	return strings.HasPrefix(target, root+"/")
}

func baseName(p string) string {
	return p[strings.LastIndex(p, "/")+1:]
}

// suffix is the extension of a file name; a leading dot alone is not one.
func suffix(name string) string {
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return name[i:]
}

func hasAnySuffix(s string, suffixes ...string) bool {
	for _, suf := range suffixes {
		if strings.HasSuffix(s, suf) {
			return true
		}
	}
	return false
}

// pySpace is the whitespace set the reference guards strip and split on.
func pySpace(r rune) bool {
	switch {
	case r >= '\t' && r <= '\r', r >= 0x1c && r <= 0x20, r == 0x85, r == 0xa0, r == 0x1680,
		r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}
