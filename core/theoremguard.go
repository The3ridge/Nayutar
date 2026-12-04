package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type comparatorConfig struct {
	ChallengeModule string   `json:"challenge_module"`
	SolutionModule  string   `json:"solution_module"`
	TheoremNames    []string `json:"theorem_names"`
}

// CheckProtectedTheorems reports whether every theorem listed in
// spec/comparator.json is declared in both the challenge module and the
// solution module. Declarations count only when an import from that module's
// root reaches them. A missing theorem is a distinct error so callers can
// reject it before lake comparator, which panics when the constant is absent.
func CheckProtectedTheorems(root string) error {
	cfg, errs, err := checkProtectedTheoremDecls(root)
	if err != nil {
		return err
	}
	models, err := protectedModelClosureFromConfig(root, cfg)
	if err != nil {
		errs = append(errs, err)
	} else {
		errs = append(errs, checkProtectedModelsSynced(root, models)...)
	}
	return errors.Join(errs...)
}

// LeanClosureDeps injects the host-boundary operations needed to verify Lean's
// --src-deps import closure against the Go and Python header parsers while
// keeping core/ free of direct subprocess and environment effects.
type LeanClosureDeps struct {
	// ResolvePath canonicalizes a path (for example via filepath.Abs and
	// filepath.EvalSymlinks). If nil, filepath.Clean is used.
	ResolvePath func(path string) (string, error)
	// LeanSysroot is the active Lean toolchain prefix (for example from
	// `lean --print-prefix`). Only files under <LeanSysroot>/src/lean/
	// classify as standard library dependencies.
	LeanSysroot string
	// RunLeanSrcDeps runs `lean --src-deps <relFile>` in specDir and returns
	// the raw output path lines.
	RunLeanSrcDeps func(specDir, relFile string) ([]string, error)
	// RunPythonClosure runs guard_protected_paths.py protected_model_closure
	// on root and returns the sorted repo-relative POSIX model paths.
	RunPythonClosure func(root string) ([]string, error)
}

// CheckProtectedTheoremsWithLeanDeps verifies protected theorem declarations
// and checks that Lean's own --src-deps import closure matches both the Go and
// Python header parsers and is fully covered by the agent guards,
// .claude/settings.json deny rules, and .github/CODEOWNERS.
func CheckProtectedTheoremsWithLeanDeps(root string, deps LeanClosureDeps) error {
	_, errs, err := checkProtectedTheoremDecls(root)
	if err != nil {
		return err
	}
	if parityErr := VerifyLeanClosureParity(root, deps); parityErr != nil {
		errs = append(errs, parityErr)
	}
	return errors.Join(errs...)
}

func readComparatorConfig(root string) (comparatorConfig, error) {
	data, err := os.ReadFile(filepath.Join(root, "spec", "comparator.json"))
	if err != nil {
		return comparatorConfig{}, fmt.Errorf("read spec/comparator.json: %w", err)
	}
	var cfg comparatorConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return comparatorConfig{}, fmt.Errorf("parse spec/comparator.json: %w", err)
	}
	if cfg.ChallengeModule == "" || cfg.SolutionModule == "" {
		return comparatorConfig{}, errors.New("spec/comparator.json challenge_module and solution_module must be set")
	}
	return cfg, nil
}

func checkProtectedTheoremDecls(root string) (comparatorConfig, []error, error) {
	cfg, err := readComparatorConfig(root)
	if err != nil {
		return comparatorConfig{}, nil, err
	}
	if len(cfg.TheoremNames) == 0 {
		return comparatorConfig{}, nil, errors.New("spec/comparator.json theorem_names is empty")
	}
	seen := make(map[string]bool, len(cfg.TheoremNames))
	var errs []error
	for _, name := range cfg.TheoremNames {
		if seen[name] {
			errs = append(errs, fmt.Errorf("duplicate protected theorem: %s", name))
		}
		seen[name] = true
	}
	challenge, err := theoremDeclsInModule(root, cfg.ChallengeModule)
	if err != nil {
		return comparatorConfig{}, nil, err
	}
	solution, err := theoremDeclsInModule(root, cfg.SolutionModule)
	if err != nil {
		return comparatorConfig{}, nil, err
	}
	reported := map[string]bool{}
	for _, name := range cfg.TheoremNames {
		if countName(name, cfg.TheoremNames) > 1 || reported[name] {
			continue
		}
		reported[name] = true
		errs = append(errs, theoremPresence(name, "challenge module "+cfg.ChallengeModule, challenge)...)
		errs = append(errs, theoremPresence(name, "solution module "+cfg.SolutionModule, solution)...)
	}
	return cfg, errs, nil
}

// ProtectedModelClosure returns the sorted list of repo-relative POSIX paths for
// every local Lean model file transitively imported by spec/comparator.json's
// challenge_module, excluding the challenge module and its submodules.
func ProtectedModelClosure(root string) ([]string, error) {
	cfg, err := readComparatorConfig(root)
	if err != nil {
		return nil, err
	}
	return protectedModelClosureFromConfig(root, cfg)
}

func isWithinDir(baseDir, target string) (string, bool) {
	rel, err := filepath.Rel(baseDir, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func isWithinEitherDir(dir, altDir, target string) bool {
	if _, ok := isWithinDir(dir, target); ok {
		return true
	}
	if altDir != dir {
		if _, ok := isWithinDir(altDir, target); ok {
			return true
		}
	}
	return false
}

func joinUnresolvedPath(base, rel string) string {
	if strings.HasSuffix(base, string(filepath.Separator)) {
		return base + rel
	}
	return base + string(filepath.Separator) + rel
}

func isLeanStdlibPath(realRoot, stdlibDir, realDep string) bool {
	if realDep == realRoot {
		return false
	}
	if _, insideRepo := isWithinDir(realRoot, realDep); insideRepo {
		return false
	}
	rel, ok := isWithinDir(stdlibDir, realDep)
	return ok && strings.HasSuffix(rel, ".lean")
}

// LeanSrcDepsClosure computes the ground-truth transitive local model closure
// by repeatedly running deps.RunLeanSrcDeps from spec/comparator.json's
// challenge_module until a fixed point.
func LeanSrcDepsClosure(root string, deps LeanClosureDeps) ([]string, error) {
	if deps.RunLeanSrcDeps == nil {
		return nil, errors.New("RunLeanSrcDeps must be configured")
	}
	if !filepath.IsAbs(deps.LeanSysroot) {
		return nil, fmt.Errorf("LeanSysroot must be an absolute path: %q", deps.LeanSysroot)
	}
	resolve := deps.ResolvePath
	if resolve == nil {
		resolve = func(p string) (string, error) { return filepath.Clean(p), nil }
	}
	realSysroot, err := resolve(deps.LeanSysroot)
	if err != nil {
		return nil, fmt.Errorf("resolve Lean sysroot: %w", err)
	}
	realSysroot = filepath.Clean(realSysroot)
	stdlibDir := filepath.Join(realSysroot, "src", "lean")
	if resolvedStdlib, rErr := resolve(stdlibDir); rErr == nil {
		stdlibDir = filepath.Clean(resolvedStdlib)
	}

	if _, err := os.ReadFile(filepath.Join(root, "spec", "lakefile.lean")); err == nil {
		return nil, errors.New("spec/lakefile.lean must not exist: Lake prefers it over spec/lakefile.toml")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("check spec/lakefile.lean: %w", err)
	}

	cfg, err := readComparatorConfig(root)
	if err != nil {
		return nil, err
	}
	requires, _, err := parseLakefileTOML(root)
	if err != nil {
		return nil, err
	}
	challengeParts, err := validateLeanModuleName(cfg.ChallengeModule)
	if err != nil {
		return nil, fmt.Errorf("invalid challenge_module: %w", err)
	}

	realRoot, err := resolve(root)
	if err != nil {
		return nil, fmt.Errorf("resolve repo root: %w", err)
	}
	realRoot = filepath.Clean(realRoot)
	specDir := filepath.Join(realRoot, "spec")
	cleanRoot := filepath.Clean(root)
	cleanSpecDir := filepath.Join(cleanRoot, "spec")

	challengeSpecRel := strings.Join(challengeParts, "/") + ".lean"
	challengeRepoFile := "spec/" + challengeSpecRel
	challengeRepoPrefix := "spec/" + strings.Join(challengeParts, "/") + "/"
	if _, readErr := os.ReadFile(filepath.Join(specDir, filepath.FromSlash(challengeSpecRel))); readErr != nil {
		return nil, fmt.Errorf("missing challenge module file %s: %w", challengeRepoFile, readErr)
	}

	forbiddenPrefixes := []string{"spec/Nayutar/Proofs", "spec/Nayutar/Drt"}
	if solParts, solErr := validateLeanModuleName(cfg.SolutionModule); solErr == nil {
		solPrefix := "spec/" + strings.Join(solParts, "/")
		if !slices.Contains(forbiddenPrefixes, solPrefix) {
			forbiddenPrefixes = append(forbiddenPrefixes, solPrefix)
		}
	}

	isForbiddenRepoPath := func(relPosix string) bool {
		for _, prefix := range forbiddenPrefixes {
			if relPosix == prefix+".lean" || strings.HasPrefix(relPosix, prefix+"/") {
				return true
			}
		}
		return false
	}

	visited := map[string]bool{challengeSpecRel: true}
	queue := []string{challengeSpecRel}
	localFiles := map[string]bool{}

	for len(queue) > 0 {
		curRel := queue[0]
		queue = queue[1:]

		rawDeps, err := deps.RunLeanSrcDeps(specDir, curRel)
		if err != nil {
			return nil, err
		}
		for _, rawDep := range rawDeps {
			dep := strings.TrimSpace(rawDep)
			if dep == "" {
				continue
			}
			cand := dep
			if !filepath.IsAbs(cand) {
				cand = joinUnresolvedPath(specDir, cand)
			}
			cleanDep := filepath.Clean(cand)
			realDep := cleanDep
			if resolved, rErr := resolve(cand); rErr == nil {
				realDep = filepath.Clean(resolved)
			}

			lexInSpec := isWithinEitherDir(specDir, cleanSpecDir, cleanDep)
			relToSpec, realInSpec := isWithinDir(specDir, realDep)
			if lexInSpec && !realInSpec {
				return nil, fmt.Errorf("symlink under spec/ escapes repository for %s: %s", curRel, rawDep)
			}
			if realInSpec {
				if rest, underLake := strings.CutPrefix(relToSpec, ".lake/"); underLake {
					if pkgRest, underPkgs := strings.CutPrefix(rest, "packages/"); underPkgs {
						pkgName, subPath, hasSub := strings.Cut(pkgRest, "/")
						if hasSub && pkgName != "" && subPath != "" && requires[strings.ToLower(pkgName)] {
							continue
						}
					}
					return nil, fmt.Errorf("unexpected dependency under spec/.lake/ from %s: %s", curRel, rawDep)
				}
				if !strings.HasSuffix(relToSpec, ".lean") {
					return nil, fmt.Errorf("non-Lean local dependency from %s: %s", curRel, rawDep)
				}
				if _, readErr := os.ReadFile(realDep); readErr != nil {
					return nil, fmt.Errorf("missing local Lean dependency spec/%s reported by lean --src-deps for %s: %w", relToSpec, curRel, readErr)
				}
				repoRel := "spec/" + relToSpec
				if isForbiddenRepoPath(repoRel) {
					return nil, fmt.Errorf("boundary violation: %s (imported by spec/%s) must not be imported by %s", repoRel, curRel, cfg.ChallengeModule)
				}
				if repoRel != challengeRepoFile && !strings.HasPrefix(repoRel, challengeRepoPrefix) {
					localFiles[repoRel] = true
				}
				if !visited[relToSpec] {
					visited[relToSpec] = true
					queue = append(queue, relToSpec)
				}
				continue
			}

			if !isWithinEitherDir(realRoot, cleanRoot, cleanDep) && isLeanStdlibPath(realRoot, stdlibDir, realDep) {
				continue
			}
			return nil, fmt.Errorf("unclassified dependency from lean --src-deps for %s: %s", curRel, rawDep)
		}
	}

	out := make([]string, 0, len(localFiles))
	for rel := range localFiles {
		out = append(out, rel)
	}
	slices.Sort(out)
	return out, nil
}

func diffClosureSets(parserName string, leanSet, parserSet []string) error {
	leanMap := make(map[string]bool, len(leanSet))
	for _, f := range leanSet {
		leanMap[f] = true
	}
	parserMap := make(map[string]bool, len(parserSet))
	for _, f := range parserSet {
		parserMap[f] = true
	}
	var leanOnly, parserOnly []string
	for _, f := range leanSet {
		if !parserMap[f] {
			leanOnly = append(leanOnly, f)
		}
	}
	for _, f := range parserSet {
		if !leanMap[f] {
			parserOnly = append(parserOnly, f)
		}
	}
	if len(leanOnly) == 0 && len(parserOnly) == 0 {
		return nil
	}
	slices.Sort(leanOnly)
	slices.Sort(parserOnly)
	return fmt.Errorf(
		"protected model closure mismatch between Lean --src-deps and %s parser: Lean only: %v; parser only: %v",
		parserName, leanOnly, parserOnly,
	)
}

// VerifyLeanClosureParity computes Lean's --src-deps closure L, compares it
// against both Go's ProtectedModelClosure and Python's protected_model_closure,
// and verifies guard wiring, .claude/settings.json deny rules, and
// .github/CODEOWNERS cover every file in L.
func VerifyLeanClosureParity(root string, deps LeanClosureDeps) error {
	if deps.RunPythonClosure == nil {
		return errors.New("RunPythonClosure must be configured")
	}
	leanModels, err := LeanSrcDepsClosure(root, deps)
	if err != nil {
		return err
	}

	var errs []error
	goModels, goErr := ProtectedModelClosure(root)
	if goErr != nil {
		errs = append(errs, fmt.Errorf("go protected model closure failed: %w", goErr))
	} else if diffErr := diffClosureSets("Go", leanModels, goModels); diffErr != nil {
		errs = append(errs, diffErr)
	}

	pyModels, pyErr := deps.RunPythonClosure(root)
	if pyErr != nil {
		errs = append(errs, fmt.Errorf("python protected model closure failed: %w", pyErr))
	} else if diffErr := diffClosureSets("Python", leanModels, pyModels); diffErr != nil {
		errs = append(errs, diffErr)
	}

	errs = append(errs, checkProtectedModelsSynced(root, leanModels)...)
	return errors.Join(errs...)
}

var leanStdlibRoots = map[string]bool{
	"Init": true,
	"Std":  true,
	"Lean": true,
}

func protectedModelClosureFromConfig(root string, cfg comparatorConfig) ([]string, error) {
	if _, err := os.ReadFile(filepath.Join(root, "spec", "lakefile.lean")); err == nil {
		return nil, errors.New("spec/lakefile.lean must not exist: Lake prefers it over spec/lakefile.toml")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("check spec/lakefile.lean: %w", err)
	}

	requires, leanLibs, err := parseLakefileTOML(root)
	if err != nil {
		return nil, err
	}

	challengeParts, err := validateLeanModuleName(cfg.ChallengeModule)
	if err != nil {
		return nil, fmt.Errorf("invalid challenge_module: %w", err)
	}
	localRoots := map[string]bool{challengeParts[0]: true}
	for lib := range leanLibs {
		localRoots[lib] = true
	}
	forbiddenPrefixes := []string{"Nayutar.Proofs", "Nayutar.Drt"}
	if cfg.SolutionModule != "" && !slices.Contains(forbiddenPrefixes, cfg.SolutionModule) {
		forbiddenPrefixes = append(forbiddenPrefixes, cfg.SolutionModule)
	}

	models := map[string]bool{}
	visited := map[string]bool{}
	var walk func(mod, importer string) error
	walk = func(mod, importer string) error {
		if visited[mod] {
			return nil
		}
		visited[mod] = true
		parts, err := validateLeanModuleName(mod)
		if err != nil {
			return err
		}
		for _, forbidden := range forbiddenPrefixes {
			if isModuleOrChild(mod, forbidden) {
				if importer != "" {
					return fmt.Errorf("boundary violation: %s (imported by %s) must not be imported by %s", mod, importer, cfg.ChallengeModule)
				}
				return fmt.Errorf("boundary violation: %s must not be imported by %s", mod, cfg.ChallengeModule)
			}
		}
		relPosix := "spec/" + strings.Join(parts, "/") + ".lean"
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPosix)))
		if err != nil {
			return fmt.Errorf("missing local module %s (%s): %w", mod, relPosix, err)
		}
		if !isModuleOrChild(mod, cfg.ChallengeModule) {
			models[relPosix] = true
		}
		imports, err := leanImportsChecked(string(data))
		if err != nil {
			return fmt.Errorf("parse imports in %s: %w", relPosix, err)
		}
		for _, imp := range imports {
			impParts, err := validateLeanModuleName(imp)
			if err != nil {
				return fmt.Errorf("invalid import in %s: %w", relPosix, err)
			}
			impRoot := impParts[0]
			if localRoots[impRoot] {
				if err := walk(imp, mod); err != nil {
					return err
				}
			} else if leanStdlibRoots[impRoot] || requires[strings.ToLower(impRoot)] {
				continue
			} else {
				return fmt.Errorf("unknown external import %q in %s (not a local module, Lean stdlib, or [[require]] in spec/lakefile.toml)", imp, relPosix)
			}
		}
		return nil
	}

	if err := walk(cfg.ChallengeModule, ""); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(models))
	for rel := range models {
		out = append(out, rel)
	}
	slices.Sort(out)
	return out, nil
}

func validateLeanModuleName(mod string) ([]string, error) {
	if mod == "" {
		return nil, errors.New("empty module name")
	}
	parts := strings.Split(mod, ".")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, `/\`+"\x00") {
			return nil, fmt.Errorf("invalid module name %q", mod)
		}
	}
	return parts, nil
}

func isModuleOrChild(mod, prefix string) bool {
	return prefix != "" && (mod == prefix || strings.HasPrefix(mod, prefix+"."))
}

func parseLakefileTOML(root string) (requires map[string]bool, leanLibs map[string]bool, err error) {
	data, err := os.ReadFile(filepath.Join(root, "spec", "lakefile.toml"))
	if err != nil {
		return nil, nil, fmt.Errorf("read spec/lakefile.toml: %w", err)
	}
	requires = map[string]bool{}
	leanLibs = map[string]bool{}
	section := ""
	for rawLine := range strings.SplitSeq(string(data), "\n") {
		line := strings.TrimSpace(stripTOMLComment(rawLine))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
			section = strings.TrimSpace(line[2 : len(line)-2])
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "name" {
			continue
		}
		name := unquoteTOMLString(val)
		if name == "" {
			continue
		}
		switch section {
		case "require":
			requires[strings.ToLower(name)] = true
		case "lean_lib":
			leanLibs[name] = true
		}
	}
	return requires, leanLibs, nil
}

func stripTOMLComment(line string) string {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inDouble {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDouble = false
			}
		} else if inSingle {
			if ch == '\'' {
				inSingle = false
			}
		} else {
			switch ch {
			case '"':
				inDouble = true
			case '\'':
				inSingle = true
			case '#':
				return line[:i]
			}
		}
	}
	return line
}

func unquoteTOMLString(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func checkProtectedModelsSynced(root string, models []string) []error {
	var errs []error
	errs = append(errs, checkHarnessGuardProtection(root, models)...)
	errs = append(errs, checkClaudeSettingsProtection(root, models)...)
	errs = append(errs, checkCodeownersProtection(root, models)...)
	return errs
}

func checkHarnessGuardProtection(root string, models []string) []error {
	var errs []error

	protectedPath := "scripts/agent-harness/guard_protected_paths.py"
	protectedData, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(protectedPath)))
	if err != nil {
		errs = append(errs, fmt.Errorf("read %s: %w", protectedPath, err))
	} else {
		src := stripPythonComments(string(protectedData))
		hasClosureDef := strings.Contains(src, "def protected_model_closure(")
		targetFn := extractPythonFuncBody(src, "check_target_path")
		wiresDynamic := hasClosureDef && strings.Contains(targetFn, "_check_dynamic_model_path(")
		if !wiresDynamic {
			if len(models) == 0 {
				errs = append(errs, fmt.Errorf("%s does not wire dynamic protected_model_closure in check_target_path", protectedPath))
			}
			for _, m := range models {
				errs = append(errs, fmt.Errorf("protected model %s is not protected by %s (dynamic closure wiring missing)", m, protectedPath))
			}
		}
	}

	pushPath := "scripts/agent-harness/guard_push_commands.py"
	pushData, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(pushPath)))
	if err != nil {
		errs = append(errs, fmt.Errorf("read %s: %w", pushPath, err))
	} else {
		src := stripPythonComments(string(pushData))
		tokenFn := extractPythonFuncBody(src, "_check_protected_token")
		textFn := extractPythonFuncBody(src, "_text_mentions_protected_path")
		dollarIdx := strings.Index(tokenFn, `if "$" not in tok:`)
		matchIdx := strings.Index(tokenFn, "match_dynamic_model_token(")
		hasDollarBranch := dollarIdx >= 0 && matchIdx >= 0 && matchIdx < dollarIdx
		hasConcreteBranch := strings.Contains(tokenFn, "_check_dynamic_model_path(")
		hasTextBranch := strings.Contains(textFn, "text_mentions_dynamic_model(")
		if !hasDollarBranch || !hasConcreteBranch || !hasTextBranch {
			var missing []string
			if !hasDollarBranch {
				missing = append(missing, "$VAR token branch")
			}
			if !hasConcreteBranch {
				missing = append(missing, "concrete path branch")
			}
			if !hasTextBranch {
				missing = append(missing, "_text_mentions_protected_path")
			}
			detail := strings.Join(missing, ", ")
			if len(models) == 0 {
				errs = append(errs, fmt.Errorf("%s does not wire dynamic protected model checks (%s)", pushPath, detail))
			}
			for _, m := range models {
				errs = append(errs, fmt.Errorf("protected model %s is not protected by %s (missing %s)", m, pushPath, detail))
			}
		}
	}

	return errs
}

func stripPythonComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	for line := range strings.SplitSeq(src, "\n") {
		inSingle, inDouble, escaped := false, false, false
		cut := len(line)
		for i := 0; i < len(line); i++ {
			ch := line[i]
			if inDouble {
				if escaped {
					escaped = false
				} else if ch == '\\' {
					escaped = true
				} else if ch == '"' {
					inDouble = false
				}
			} else if inSingle {
				if escaped {
					escaped = false
				} else if ch == '\\' {
					escaped = true
				} else if ch == '\'' {
					inSingle = false
				}
			} else {
				switch ch {
				case '"':
					inDouble = true
				case '\'':
					inSingle = true
				case '#':
					cut = i
				}
				if cut != len(line) {
					break
				}
			}
		}
		b.WriteString(line[:cut])
		b.WriteByte('\n')
	}
	return b.String()
}

func extractPythonFuncBody(src, name string) string {
	header := "def " + name + "("
	lines := strings.Split(src, "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, header) {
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
		if line != "" && line[0] != ' ' && line[0] != '\t' && line[0] != ')' {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], "\n")
}

func checkClaudeSettingsProtection(root string, models []string) []error {
	const settingsRel = ".claude/settings.json"
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(settingsRel)))
	if err != nil {
		return []error{fmt.Errorf("read %s: %w", settingsRel, err)}
	}
	return CheckClaudeSettingsProtectionBytes(data, models)
}

// CheckClaudeSettingsProtectionBytes reports every model in models that is not
// covered by the given .claude/settings.json payload's permissions.deny rules.
func CheckClaudeSettingsProtectionBytes(data []byte, models []string) []error {
	const settingsRel = ".claude/settings.json"
	var cfg struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return []error{fmt.Errorf("parse %s: %w", settingsRel, err)}
	}
	var matchers []*regexp.Regexp
	for _, rule := range cfg.Permissions.Deny {
		if !strings.HasPrefix(rule, "Edit(") || !strings.HasSuffix(rule, ")") {
			continue
		}
		pat := strings.TrimSpace(rule[len("Edit(") : len(rule)-1])
		if pat == "" {
			continue
		}
		matchers = append(matchers, globToRegexp(pat))
	}
	var errs []error
	for _, rel := range models {
		covered := false
		for _, rx := range matchers {
			if rx.MatchString(rel) {
				covered = true
				break
			}
		}
		if !covered {
			errs = append(errs, fmt.Errorf("protected model %s is not covered by %s permissions.deny", rel, settingsRel))
		}
	}
	return errs
}

func globToRegexp(pattern string) *regexp.Regexp {
	pat := strings.TrimSpace(pattern)
	if strings.HasPrefix(pat, "./") {
		pat = pat[2:]
	} else if strings.HasPrefix(pat, "/") {
		pat = pat[1:]
	}
	var b strings.Builder
	b.WriteByte('^')
	for i := 0; i < len(pat); {
		switch {
		case strings.HasPrefix(pat[i:], "**/"):
			b.WriteString("(?:.+/)?")
			i += 3
		case pat[i:] == "/**":
			b.WriteString("/.+")
			i += 3
		case strings.HasPrefix(pat[i:], "**"):
			b.WriteString(".*")
			i += 2
		case pat[i] == '*':
			b.WriteString("[^/]*")
			i++
		case pat[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			_, w := utf8.DecodeRuneInString(pat[i:])
			b.WriteString(regexp.QuoteMeta(pat[i : i+w]))
			i += w
		}
	}
	b.WriteByte('$')
	return regexp.MustCompile(b.String())
}

type codeownersRule struct {
	pattern string
	owners  []string
}

func checkCodeownersProtection(root string, models []string) []error {
	const coRel = ".github/CODEOWNERS"
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(coRel)))
	if err != nil {
		return []error{fmt.Errorf("read %s: %w", coRel, err)}
	}
	return CheckCodeownersProtectionBytes(data, models)
}

// CheckCodeownersProtectionBytes reports every model in models that is not
// covered by the given .github/CODEOWNERS payload.
func CheckCodeownersProtectionBytes(data []byte, models []string) []error {
	const coRel = ".github/CODEOWNERS"
	rules := parseCodeowners(string(data))
	var errs []error
	for _, rel := range models {
		if !codeownersCovers(rules, rel) {
			errs = append(errs, fmt.Errorf("protected model %s is not covered by %s", rel, coRel))
		}
	}
	return errs
}

func parseCodeowners(text string) []codeownersRule {
	var rules []codeownersRule
	for rawLine := range strings.SplitSeq(text, "\n") {
		line := strings.TrimSpace(strings.TrimRight(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var pat strings.Builder
		i := 0
		for i < len(line) {
			if line[i] == '\\' && i+1 < len(line) && line[i+1] == ' ' {
				pat.WriteByte(' ')
				i += 2
				continue
			}
			r, w := utf8.DecodeRuneInString(line[i:])
			if unicode.IsSpace(r) {
				break
			}
			pat.WriteString(line[i : i+w])
			i += w
		}
		pattern := pat.String()
		if pattern == "" || strings.HasPrefix(pattern, "!") {
			continue
		}
		var owners []string
		for _, tok := range strings.Fields(line[i:]) {
			if strings.HasPrefix(tok, "#") {
				break
			}
			if strings.HasPrefix(tok, "@") || (strings.Contains(tok, "@") && !strings.HasSuffix(tok, "@")) {
				owners = append(owners, tok)
			}
		}
		rules = append(rules, codeownersRule{pattern: pattern, owners: owners})
	}
	return rules
}

func codeownersPatternMatches(pattern, relPosix string) bool {
	dirOnly := strings.HasSuffix(pattern, "/")
	pat := strings.TrimSuffix(pattern, "/")
	if pat == "" || pat == "/" {
		return false
	}
	anchored := strings.HasPrefix(pat, "/") || strings.Contains(pat, "/")
	pat = strings.TrimLeft(pat, "/")
	if pat == "" {
		return false
	}
	core := globToRegexp(pat).String()
	core = core[1 : len(core)-1]
	prefix := "^(?:.+/)?"
	if anchored {
		prefix = "^"
	}
	suffix := "$"
	if dirOnly {
		suffix = "/.+$"
	}
	return regexp.MustCompile(prefix + core + suffix).MatchString(relPosix)
}

func codeownersCovers(rules []codeownersRule, relPosix string) bool {
	matched := false
	var lastOwners []string
	for _, r := range rules {
		if codeownersPatternMatches(r.pattern, relPosix) {
			matched = true
			lastOwners = r.owners
		}
	}
	return matched && len(lastOwners) > 0
}

func countName(name string, names []string) int {
	n := 0
	for _, other := range names {
		if other == name {
			n++
		}
	}
	return n
}

func theoremPresence(name, where string, decls []string) []error {
	switch n := countTheoremMatches(name, decls); n {
	case 0:
		return []error{fmt.Errorf("missing protected theorem: %s in %s", name, where)}
	case 1:
		return nil
	default:
		return []error{fmt.Errorf("protected theorem %s matched %d declarations in %s, want 1", name, n, where)}
	}
}

func theoremDeclsInModule(root, module string) ([]string, error) {
	var decls []string
	seen := map[string]bool{}
	var walk func(mod string) error
	walk = func(mod string) error {
		if seen[mod] {
			return nil
		}
		seen[mod] = true
		if mod != module && !strings.HasPrefix(mod, module+".") {
			return nil
		}
		path := filepath.Join(root, "spec", filepath.FromSlash(strings.ReplaceAll(mod, ".", "/"))+".lean")
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read module %s: %w", mod, err)
		}
		text := string(data)
		decls = append(decls, leanTheoremDecls(text)...)
		for _, imported := range leanImports(text) {
			if imported == module || strings.HasPrefix(imported, module+".") {
				if err := walk(imported); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(module); err != nil {
		return nil, err
	}
	return decls, nil
}

func countTheoremMatches(listed string, decls []string) int {
	matches := 0
	for _, decl := range decls {
		if decl == listed {
			matches++
		}
	}
	return matches
}

type leanTokenKind int

const (
	tokIdent leanTokenKind = iota
	tokPunct
	tokStr
)

type leanToken struct {
	kind    leanTokenKind
	text    string
	escaped bool
	line    int
	col     int
}

type leanScanner struct {
	src  string
	pos  int
	line int
	col  int
}

func (s *leanScanner) advanceTo(target int) {
	if target > len(s.src) {
		target = len(s.src)
	}
	for s.pos < target {
		r, w := utf8.DecodeRuneInString(s.src[s.pos:])
		if r == '\n' {
			s.line++
			s.col = 1
		} else {
			s.col++
		}
		s.pos += w
	}
}

func tokenizeLean(src string) []leanToken {
	s := leanScanner{src: src, line: 1, col: 1}
	var tokens []leanToken
	n := len(src)
	for s.pos < n {
		r, w := utf8.DecodeRuneInString(src[s.pos:])
		if unicode.IsSpace(r) {
			s.advanceTo(s.pos + w)
			continue
		}
		if s.pos+1 < n && src[s.pos] == '-' && src[s.pos+1] == '-' {
			s.advanceTo(scanLineComment(src, s.pos))
			continue
		}
		if s.pos+1 < n && src[s.pos] == '/' && src[s.pos+1] == '-' {
			s.advanceTo(scanBlockComment(src, s.pos))
			continue
		}
		if endIdx, ok := scanRawString(src, s.pos); ok {
			tokens = append(tokens, leanToken{kind: tokStr, text: src[s.pos:endIdx], line: s.line, col: s.col})
			s.advanceTo(endIdx)
			continue
		}
		if src[s.pos] == '"' {
			endIdx := scanStringLiteral(src, s.pos)
			tokens = append(tokens, leanToken{kind: tokStr, text: src[s.pos:endIdx], line: s.line, col: s.col})
			s.advanceTo(endIdx)
			continue
		}
		if src[s.pos] == '\'' {
			if endIdx, ok := scanCharLiteral(src, s.pos); ok {
				tokens = append(tokens, leanToken{kind: tokStr, text: src[s.pos:endIdx], line: s.line, col: s.col})
				s.advanceTo(endIdx)
				continue
			}
		}
		if s.pos+1 < n && src[s.pos] == '.' && src[s.pos+1] == '{' {
			tokens = append(tokens, leanToken{kind: tokPunct, text: ".{", line: s.line, col: s.col})
			s.advanceTo(s.pos + 2)
			continue
		}
		if s.pos+1 < n && src[s.pos] == ':' && src[s.pos+1] == '=' {
			tokens = append(tokens, leanToken{kind: tokPunct, text: ":=", line: s.line, col: s.col})
			s.advanceTo(s.pos + 2)
			continue
		}
		switch src[s.pos] {
		case '(', ')', '{', '}', '[', ']', ':', ',', ';', '@', '.':
			tokens = append(tokens, leanToken{kind: tokPunct, text: src[s.pos : s.pos+1], line: s.line, col: s.col})
			s.advanceTo(s.pos + 1)
			continue
		}
		if ident, escaped, nextPos, ok := scanIdent(src, s.pos); ok {
			if !escaped && strings.HasSuffix(ident, "!") && !strings.Contains(ident, ".") && nextPos < n && src[nextPos] == '"' {
				endIdx := scanInterpString(src, nextPos)
				tokens = append(tokens, leanToken{kind: tokStr, text: src[s.pos:endIdx], line: s.line, col: s.col})
				s.advanceTo(endIdx)
				continue
			}
			tokens = append(tokens, leanToken{kind: tokIdent, text: ident, escaped: escaped, line: s.line, col: s.col})
			s.advanceTo(nextPos)
			continue
		}
		tokens = append(tokens, leanToken{kind: tokPunct, text: src[s.pos : s.pos+w], line: s.line, col: s.col})
		s.advanceTo(s.pos + w)
	}
	return tokens
}

func scanLineComment(src string, i int) int {
	nl := strings.IndexByte(src[i+2:], '\n')
	if nl < 0 {
		return len(src)
	}
	return i + 2 + nl + 1
}

func scanBlockComment(src string, i int) int {
	i += 2
	depth := 1
	for i < len(src) && depth > 0 {
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '-' {
			depth++
			i += 2
			continue
		}
		if i+1 < len(src) && src[i] == '-' && src[i+1] == '/' {
			depth--
			i += 2
			continue
		}
		_, w := utf8.DecodeRuneInString(src[i:])
		i += w
	}
	return i
}

func scanRawString(src string, i int) (int, bool) {
	if i+2 >= len(src) || src[i] != 'r' || src[i+1] != '#' {
		return 0, false
	}
	hashes := 0
	for i+1+hashes < len(src) && src[i+1+hashes] == '#' {
		hashes++
	}
	openQuote := i + 1 + hashes
	if openQuote >= len(src) || src[openQuote] != '"' {
		return 0, false
	}
	closeDelim := `"` + strings.Repeat("#", hashes)
	idx := strings.Index(src[openQuote+1:], closeDelim)
	if idx < 0 {
		return len(src), true
	}
	return openQuote + 1 + idx + len(closeDelim), true
}

func scanStringLiteral(src string, i int) int {
	i++
	for i < len(src) {
		if src[i] == '\\' {
			if i+1 < len(src) {
				_, w := utf8.DecodeRuneInString(src[i+1:])
				i += 1 + w
			} else {
				i++
			}
			continue
		}
		if src[i] == '"' {
			return i + 1
		}
		_, w := utf8.DecodeRuneInString(src[i:])
		i += w
	}
	return i
}

func scanInterpString(src string, i int) int {
	i++
	for i < len(src) {
		switch src[i] {
		case '\\':
			if i+1 < len(src) {
				_, w := utf8.DecodeRuneInString(src[i+1:])
				i += 1 + w
			} else {
				i++
			}
		case '"':
			return i + 1
		case '{':
			i = skipBalancedBraces(src, i+1)
		default:
			_, w := utf8.DecodeRuneInString(src[i:])
			i += w
		}
	}
	return i
}

func skipBalancedBraces(src string, i int) int {
	depth := 1
	for i < len(src) && depth > 0 {
		if i+1 < len(src) && src[i] == '-' && src[i+1] == '-' {
			i = scanLineComment(src, i)
			continue
		}
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '-' {
			i = scanBlockComment(src, i)
			continue
		}
		if endIdx, ok := scanRawString(src, i); ok {
			i = endIdx
			continue
		}
		if src[i] == '\'' {
			if endIdx, ok := scanCharLiteral(src, i); ok {
				i = endIdx
				continue
			}
		}
		if src[i] == '"' {
			if i > 0 && src[i-1] == '!' {
				i = scanInterpString(src, i)
			} else {
				i = scanStringLiteral(src, i)
			}
			continue
		}
		switch src[i] {
		case '{':
			depth++
			i++
		case '}':
			depth--
			i++
		default:
			_, w := utf8.DecodeRuneInString(src[i:])
			i += w
		}
	}
	return i
}

func scanCharLiteral(src string, i int) (int, bool) {
	if i+2 >= len(src) || src[i] != '\'' {
		return 0, false
	}
	j := i + 1
	if src[j] == '\\' {
		j++
		if j >= len(src) {
			return 0, false
		}
		switch src[j] {
		case 'x':
			if j+3 >= len(src) || !isHexDigit(src[j+1]) || !isHexDigit(src[j+2]) {
				return 0, false
			}
			j += 3
		case 'u':
			if j+5 >= len(src) || !isHexDigit(src[j+1]) || !isHexDigit(src[j+2]) || !isHexDigit(src[j+3]) || !isHexDigit(src[j+4]) {
				return 0, false
			}
			j += 5
		default:
			_, w := utf8.DecodeRuneInString(src[j:])
			j += w
		}
	} else {
		r, w := utf8.DecodeRuneInString(src[j:])
		if r == '\'' || r == '\n' || r == '\r' {
			return 0, false
		}
		j += w
	}
	if j < len(src) && src[j] == '\'' {
		return j + 1, true
	}
	return 0, false
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func scanIdent(src string, i int) (string, bool, int, bool) {
	seg, esc, pos, ok := scanIdentSegment(src, i)
	if !ok {
		return "", false, 0, false
	}
	parts := []string{seg}
	escaped := esc
	for pos < len(src) && src[pos] == '.' {
		if pos+1 < len(src) && src[pos+1] == '{' {
			break
		}
		nextSeg, nextEsc, nextPos, nextOK := scanIdentSegment(src, pos+1)
		if !nextOK {
			break
		}
		parts = append(parts, nextSeg)
		escaped = escaped || nextEsc
		pos = nextPos
	}
	return strings.Join(parts, "."), escaped, pos, true
}

func scanIdentSegment(src string, i int) (string, bool, int, bool) {
	const openGuillemet = "«"
	const closeGuillemet = "»"
	if strings.HasPrefix(src[i:], openGuillemet) {
		start := i + len(openGuillemet)
		end := strings.Index(src[start:], closeGuillemet)
		if end <= 0 {
			return "", false, 0, false
		}
		return src[start : start+end], true, start + end + len(closeGuillemet), true
	}
	r, w := utf8.DecodeRuneInString(src[i:])
	if !isLeanIdentStart(r) {
		return "", false, 0, false
	}
	pos := i + w
	for pos < len(src) {
		rc, wc := utf8.DecodeRuneInString(src[pos:])
		if !isLeanIdentContinue(rc) {
			break
		}
		pos += wc
	}
	return src[i:pos], false, pos, true
}

func isLeanIdentStart(r rune) bool {
	if r < utf8.RuneSelf {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
	}
	return unicode.IsLetter(r)
}

func isLeanIdentContinue(r rune) bool {
	if r < utf8.RuneSelf {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '\'' || r == '?' || r == '!'
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func isUnescapedIdent(tok leanToken, want string) bool {
	return tok.kind == tokIdent && !tok.escaped && tok.text == want
}

func isLeanCommandKeyword(s string) bool {
	switch s {
	case "prelude", "import", "public", "meta",
		"namespace", "section", "mutual", "end",
		"open", "export", "variable", "universe", "universes",
		"set_option", "attribute", "include", "omit",
		"private", "protected", "noncomputable", "unsafe", "partial", "scoped", "local",
		"theorem", "axiom", "constant", "opaque", "def", "abbrev",
		"instance", "example", "structure", "class", "inductive", "coinductive",
		"deriving", "where", "syntax", "macro", "macro_rules", "elab", "elab_rules",
		"notation", "prefix", "infix", "infixl", "infixr", "postfix",
		"initialize", "builtin_initialize":
		return true
	default:
		return false
	}
}

func isScopeIdent(tok leanToken) bool {
	return tok.kind == tokIdent && (tok.escaped || !isLeanCommandKeyword(tok.text))
}

func leanImports(src string) []string {
	tokens := tokenizeLean(src)
	var imports []string
	i := 0
	if i < len(tokens) && isUnescapedIdent(tokens[i], "module") {
		i++
	}
	for i < len(tokens) {
		if isUnescapedIdent(tokens[i], "prelude") {
			i++
			continue
		}
		j := i
		if j < len(tokens) && isUnescapedIdent(tokens[j], "public") {
			j++
		}
		if j < len(tokens) && isUnescapedIdent(tokens[j], "meta") {
			j++
		}
		if j < len(tokens) && isUnescapedIdent(tokens[j], "import") {
			j++
			if j < len(tokens) && isUnescapedIdent(tokens[j], "all") && j+1 < len(tokens) && isScopeIdent(tokens[j+1]) {
				j++
			}
			for j < len(tokens) && isScopeIdent(tokens[j]) {
				imports = append(imports, tokens[j].text)
				j++
			}
			i = j
			continue
		}
		break
	}
	return imports
}

var leanPostHeaderCommandHeads = map[string]bool{
	"namespace":              true,
	"open":                   true,
	"set_option":             true,
	"section":                true,
	"end":                    true,
	"universe":               true,
	"universes":              true,
	"variable":               true,
	"variables":              true,
	"def":                    true,
	"abbrev":                 true,
	"structure":              true,
	"inductive":              true,
	"coinductive":            true,
	"class":                  true,
	"theorem":                true,
	"lemma":                  true,
	"example":                true,
	"axiom":                  true,
	"opaque":                 true,
	"private":                true,
	"protected":              true,
	"noncomputable":          true,
	"partial":                true,
	"unsafe":                 true,
	"mutual":                 true,
	"attribute":              true,
	"deriving":               true,
	"macro":                  true,
	"macro_rules":            true,
	"syntax":                 true,
	"elab":                   true,
	"elab_rules":             true,
	"declare_syntax_cat":     true,
	"instance":               true,
	"notation":               true,
	"infix":                  true,
	"infixl":                 true,
	"infixr":                 true,
	"prefix":                 true,
	"postfix":                true,
	"local":                  true,
	"scoped":                 true,
	"export":                 true,
	"initialize":             true,
	"builtin_initialize":     true,
	"gen_injective_theorems": true,
	"register_simp_attr":     true,
	"add_decl_doc":           true,
}

var leanPostHeaderHashCommands = map[string]bool{
	"#check":  true,
	"#eval":   true,
	"#print":  true,
	"#reduce": true,
	"#guard":  true,
	"#exit":   true,
}

func isLeanHeaderReservedWord(s string) bool {
	if leanPostHeaderCommandHeads[s] {
		return true
	}
	switch s {
	case "module", "prelude", "import", "public", "meta", "all", "where", "include", "omit", "constant":
		return true
	default:
		return false
	}
}

type headerTokenKind int

const (
	headerTokEOF headerTokenKind = iota
	headerTokDocComment
	headerTokIdent
	headerTokHashCmd
)

type headerToken struct {
	kind    headerTokenKind
	text    string
	parts   []string
	escaped bool
	delimOK bool
}

func isHeaderWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isHeaderASCIIIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isHeaderASCIIIdentContinue(b byte) bool {
	return isHeaderASCIIIdentStart(b) || (b >= '0' && b <= '9') || b == '\''
}

func isHeaderDelimBoundary(src string, pos int) bool {
	if pos >= len(src) {
		return true
	}
	if isHeaderWhitespace(src[pos]) {
		return true
	}
	if pos+1 < len(src) && ((src[pos] == '-' && src[pos+1] == '-') || (src[pos] == '/' && src[pos+1] == '-')) {
		return true
	}
	return false
}

func scanHeaderIdentComponent(src string, pos int) (string, bool, int, error) {
	const openGuillemet = "«"
	const closeGuillemet = "»"
	if strings.HasPrefix(src[pos:], openGuillemet) {
		start := pos + len(openGuillemet)
		endRel := strings.Index(src[start:], closeGuillemet)
		if endRel < 0 {
			return "", false, pos, errors.New("unterminated guillemet identifier in Lean header")
		}
		if endRel == 0 {
			return "", false, pos, errors.New("empty guillemet identifier in Lean header")
		}
		inner := src[start : start+endRel]
		for i := 0; i < len(inner); i++ {
			b := inner[i]
			if b == '.' {
				return "", false, pos, errors.New("dot inside guillemet identifier is not allowed in Lean header")
			}
			if b == '/' || b == '\\' {
				return "", false, pos, errors.New("path separator inside guillemet identifier is not allowed in Lean header")
			}
			if b < 0x20 || b > 0x7E {
				return "", false, pos, errors.New("non-printable or non-ASCII character inside guillemet identifier in Lean header")
			}
		}
		return inner, true, start + endRel + len(closeGuillemet), nil
	}
	if pos >= len(src) || !isHeaderASCIIIdentStart(src[pos]) {
		return "", false, pos, errors.New("invalid identifier component in Lean header")
	}
	cur := pos + 1
	for cur < len(src) && isHeaderASCIIIdentContinue(src[cur]) {
		cur++
	}
	return src[pos:cur], false, cur, nil
}

func nextHeaderToken(src string, pos int) (headerToken, int, error) {
	n := len(src)
	for pos < n {
		if isHeaderWhitespace(src[pos]) {
			pos++
			continue
		}
		if pos+1 < n && src[pos] == '-' && src[pos+1] == '-' {
			pos = scanLineComment(src, pos)
			continue
		}
		if pos+1 < n && src[pos] == '/' && src[pos+1] == '-' {
			if pos+2 >= n {
				return headerToken{}, pos, errors.New("unterminated block comment in Lean header")
			}
			third := src[pos+2]
			if third == '-' || third == '!' {
				i := pos + 3
				for i < n {
					if i+1 < n && src[i] == '/' && src[i+1] == '-' {
						return headerToken{}, i, errors.New("nested block comment in Lean doc comment")
					}
					if i+1 < n && src[i] == '-' && src[i+1] == '/' {
						return headerToken{kind: headerTokDocComment, text: src[pos : i+2]}, i + 2, nil
					}
					i++
				}
				return headerToken{}, pos, errors.New("unterminated doc comment in Lean header")
			}
			if third == '/' {
				return headerToken{}, pos, errors.New("ambiguous block comment starting with /-/ in Lean header")
			}
			i := pos + 2
			closed := false
			for i < n {
				if i+1 < n && src[i] == '/' && src[i+1] == '-' {
					return headerToken{}, i, errors.New("nested block comment in Lean header")
				}
				if i+1 < n && src[i] == '-' && src[i+1] == '/' {
					pos = i + 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				return headerToken{}, pos, errors.New("unterminated block comment in Lean header")
			}
			continue
		}
		break
	}
	if pos >= n {
		return headerToken{kind: headerTokEOF}, pos, nil
	}
	if src[pos] == '#' {
		if pos+1 >= n || !isHeaderASCIIIdentStart(src[pos+1]) {
			return headerToken{}, pos, errors.New("invalid hash command in Lean header")
		}
		cur := pos + 2
		for cur < n && isHeaderASCIIIdentContinue(src[cur]) {
			cur++
		}
		if cur < n && (src[cur] >= utf8.RuneSelf || src[cur] == '.' || src[cur] == '?' || src[cur] == '!') {
			return headerToken{}, cur, errors.New("unexpected character after hash command in Lean header")
		}
		return headerToken{
			kind:    headerTokHashCmd,
			text:    src[pos:cur],
			delimOK: isHeaderDelimBoundary(src, cur),
		}, cur, nil
	}
	if isHeaderASCIIIdentStart(src[pos]) || strings.HasPrefix(src[pos:], "«") {
		comp, esc, cur, err := scanHeaderIdentComponent(src, pos)
		if err != nil {
			return headerToken{}, pos, err
		}
		parts := []string{comp}
		anyEsc := esc
		for cur < n && src[cur] == '.' {
			if cur+1 >= n {
				return headerToken{}, cur, errors.New("trailing dot in Lean header identifier")
			}
			nextComp, nextEsc, nextCur, err := scanHeaderIdentComponent(src, cur+1)
			if err != nil {
				return headerToken{}, cur + 1, err
			}
			parts = append(parts, nextComp)
			anyEsc = anyEsc || nextEsc
			cur = nextCur
		}
		if cur < n && (src[cur] >= utf8.RuneSelf || src[cur] == '?' || src[cur] == '!') {
			return headerToken{}, cur, errors.New("non-ASCII or unsupported character in Lean header identifier")
		}
		return headerToken{
			kind:    headerTokIdent,
			text:    strings.Join(parts, "."),
			parts:   parts,
			escaped: anyEsc,
			delimOK: isHeaderDelimBoundary(src, cur),
		}, cur, nil
	}
	r, _ := utf8.DecodeRuneInString(src[pos:])
	return headerToken{}, pos, fmt.Errorf("unexpected token starting with %q in Lean header", r)
}

func isHeaderKeyword(tok headerToken, want string) bool {
	return tok.kind == headerTokIdent && !tok.escaped && len(tok.parts) == 1 && tok.text == want && tok.delimOK
}

func isPostHeaderKeyword(tok headerToken) bool {
	return tok.kind == headerTokIdent && !tok.escaped && len(tok.parts) == 1 && leanPostHeaderCommandHeads[tok.text]
}

// leanImportsChecked parses only the fail-closed safe subset of Lean 4 module
// headers (ADR 0049 Decision 3) and rejects unrecognized header forms or
// unexpected post-header tokens.
func leanImportsChecked(src string) ([]string, error) {
	if !utf8.ValidString(src) {
		return nil, errors.New("invalid UTF-8 in Lean source")
	}

	var buf []headerToken
	pos := 0
	idx := 0
	peek := func(offset int) (headerToken, error) {
		target := idx + offset
		for len(buf) <= target {
			tok, nextPos, err := nextHeaderToken(src, pos)
			if err != nil {
				return headerToken{}, err
			}
			pos = nextPos
			buf = append(buf, tok)
			if tok.kind == headerTokEOF {
				break
			}
		}
		if target >= len(buf) {
			return headerToken{kind: headerTokEOF}, nil
		}
		return buf[target], nil
	}

	hasModule := false
	tok, err := peek(0)
	if err != nil {
		return nil, err
	}
	if isHeaderKeyword(tok, "module") {
		hasModule = true
		idx++
		tok, err = peek(0)
		if err != nil {
			return nil, err
		}
	}
	if isHeaderKeyword(tok, "prelude") {
		idx++
	}

	var imports []string
	for {
		tok0, err := peek(0)
		if err != nil {
			return nil, err
		}
		if tok0.kind == headerTokEOF || tok0.kind == headerTokDocComment {
			break
		}
		isPublic := false
		isMeta := false
		j := 0
		if isHeaderKeyword(tok0, "public") {
			isPublic = true
			j++
		}
		tokJ, err := peek(j)
		if err != nil {
			return nil, err
		}
		if isHeaderKeyword(tokJ, "meta") {
			isMeta = true
			j++
			tokJ, err = peek(j)
			if err != nil {
				return nil, err
			}
		}
		if isHeaderKeyword(tokJ, "import") {
			if (isPublic || isMeta) && !hasModule {
				return nil, errors.New("public/meta import requires 'module' header")
			}
			idx += j + 1
			nextTok, err := peek(0)
			if err != nil {
				return nil, err
			}
			if isHeaderKeyword(nextTok, "all") {
				if !hasModule {
					return nil, errors.New("'import all' requires 'module' header")
				}
				idx++
				nextTok, err = peek(0)
				if err != nil {
					return nil, err
				}
			}
			if nextTok.kind != headerTokIdent {
				return nil, errors.New("import directive has no module name")
			}
			if !nextTok.delimOK {
				return nil, fmt.Errorf("unexpected trailing character after import module %q", nextTok.text)
			}
			if !nextTok.escaped && len(nextTok.parts) == 1 && isLeanHeaderReservedWord(nextTok.text) {
				return nil, fmt.Errorf("import directive has no module name (got keyword %q)", nextTok.text)
			}
			imports = append(imports, nextTok.text)
			idx++
			continue
		}
		break
	}

	for {
		tok, err := peek(0)
		if err != nil {
			return nil, err
		}
		if tok.kind != headerTokDocComment {
			break
		}
		idx++
	}

	afterTok, err := peek(0)
	if err != nil {
		return nil, err
	}
	switch afterTok.kind {
	case headerTokEOF:
		return imports, nil
	case headerTokHashCmd:
		if leanPostHeaderHashCommands[afterTok.text] {
			return imports, nil
		}
		return nil, fmt.Errorf("unrecognized post-header command %q", afterTok.text)
	case headerTokIdent:
		if isPostHeaderKeyword(afterTok) {
			return imports, nil
		}
		if hasModule && (isHeaderKeyword(afterTok, "public") || isHeaderKeyword(afterTok, "meta")) {
			modWord := afterTok.text
			idx++
			nextTok, err := peek(0)
			if err != nil {
				return nil, err
			}
			if modWord == "public" && isHeaderKeyword(nextTok, "meta") {
				idx++
				nextTok, err = peek(0)
				if err != nil {
					return nil, err
				}
			}
			if isPostHeaderKeyword(nextTok) {
				return imports, nil
			}
			return nil, fmt.Errorf("unexpected token %q after %q in Lean header", nextTok.text, modWord)
		}
		return nil, fmt.Errorf("unexpected token %q after Lean header", afterTok.text)
	default:
		return nil, fmt.Errorf("unexpected token %q after Lean header", afterTok.text)
	}
}

type leanScope struct {
	header      string
	isNamespace bool
}

type leanTheoremDecl struct {
	name      string
	usesSorry bool
}

func leanTheoremDecls(src string) []string {
	parsed := scanLeanTheorems(src)
	decls := make([]string, len(parsed))
	for i, thm := range parsed {
		decls[i] = thm.name
	}
	return decls
}

func scanLeanTheorems(src string) []leanTheoremDecl {
	tokens := tokenizeLean(src)
	var scopes []leanScope
	var out []leanTheoremDecl
	activeThm := -1
	hasPrivate := false

	for i := 0; i < len(tokens); {
		prevDot := i > 0 && tokens[i-1].kind == tokPunct && tokens[i-1].text == "."
		if !prevDot && tokens[i].kind == tokPunct && tokens[i].text == "@" &&
			i+1 < len(tokens) && tokens[i+1].kind == tokPunct && tokens[i+1].text == "[" {
			activeThm = -1
			i = skipBracketGroup(tokens, i+1)
			continue
		}
		if !prevDot && tokens[i].kind == tokIdent && !tokens[i].escaped {
			switch tokens[i].text {
			case "private":
				activeThm = -1
				hasPrivate = true
				i++
				continue
			case "protected", "noncomputable", "public", "unsafe", "partial":
				activeThm = -1
				i++
				continue
			case "namespace":
				activeThm = -1
				hasPrivate = false
				i++
				if i < len(tokens) && isScopeIdent(tokens[i]) {
					for _, seg := range strings.Split(tokens[i].text, ".") {
						scopes = append(scopes, leanScope{header: seg, isNamespace: true})
					}
					i++
				}
				continue
			case "section":
				activeThm = -1
				hasPrivate = false
				secLine := tokens[i].line
				i++
				if i < len(tokens) && isScopeIdent(tokens[i]) && tokens[i].line == secLine {
					for _, seg := range strings.Split(tokens[i].text, ".") {
						scopes = append(scopes, leanScope{header: seg, isNamespace: false})
					}
					i++
				} else {
					scopes = append(scopes, leanScope{header: "", isNamespace: false})
				}
				continue
			case "mutual":
				activeThm = -1
				hasPrivate = false
				scopes = append(scopes, leanScope{header: "", isNamespace: false})
				i++
				continue
			case "end":
				activeThm = -1
				hasPrivate = false
				endLine := tokens[i].line
				i++
				if i < len(tokens) && isScopeIdent(tokens[i]) && tokens[i].line == endLine {
					parts := strings.Split(tokens[i].text, ".")
					for k := len(parts) - 1; k >= 0; k-- {
						if n := len(scopes); n > 0 && scopes[n-1].header == parts[k] {
							scopes = scopes[:n-1]
						}
					}
					i++
				} else if len(scopes) > 0 {
					scopes = scopes[:len(scopes)-1]
				}
				continue
			case "theorem":
				activeThm = -1
				priv := hasPrivate
				hasPrivate = false
				i++
				if i < len(tokens) && tokens[i].kind == tokIdent {
					if !priv {
						full := resolveLeanDecl(activeNamespace(scopes), tokens[i].text)
						out = append(out, leanTheoremDecl{name: full})
						activeThm = len(out) - 1
					}
					i++
				}
				continue
			case "sorry", "sorryAx":
				hasPrivate = false
				if activeThm >= 0 {
					out[activeThm].usesSorry = true
				}
				i++
				continue
			case "def", "abbrev", "opaque", "axiom", "constant",
				"instance", "example", "structure", "class", "inductive", "coinductive":
				activeThm = -1
				hasPrivate = false
				i++
				continue
			}
		}
		hasPrivate = false
		i++
	}
	return out
}

func skipBracketGroup(tokens []leanToken, i int) int {
	depth := 0
	for i < len(tokens) {
		if tokens[i].kind == tokPunct {
			switch tokens[i].text {
			case "[":
				depth++
			case "]":
				depth--
				if depth <= 0 {
					return i + 1
				}
			}
		}
		i++
	}
	return i
}

func activeNamespace(scopes []leanScope) string {
	var parts []string
	for _, s := range scopes {
		if s.isNamespace && s.header != "" {
			parts = append(parts, s.header)
		}
	}
	return strings.Join(parts, ".")
}

func resolveLeanDecl(ns, decl string) string {
	if trimmed, ok := strings.CutPrefix(decl, "_root_."); ok {
		return trimmed
	}
	if ns == "" {
		return decl
	}
	return ns + "." + decl
}

func leanUsesSorry(src string) bool {
	for _, tok := range tokenizeLean(src) {
		if isUnescapedIdent(tok, "sorry") || isUnescapedIdent(tok, "sorryAx") {
			return true
		}
	}
	return false
}

func leanHasAxiom(src string) bool {
	tokens := tokenizeLean(src)
	for i, tok := range tokens {
		prevDot := i > 0 && tokens[i-1].kind == tokPunct && tokens[i-1].text == "."
		if !prevDot && isUnescapedIdent(tok, "axiom") {
			return true
		}
	}
	return false
}
