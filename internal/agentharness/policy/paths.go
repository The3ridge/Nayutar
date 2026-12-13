package policy

import (
	"fmt"
	"slices"
	"strings"
)

var (
	statementTrees = [][]string{
		{"spec", "Nayutar", "Statements"},
		{"spec", "Nayutar", "Fixture"},
	}
	statementFiles = [][]string{
		{"spec", "comparator.json"},
		{"spec", "Nayutar", "Statements.lean"},
		{"spec", "Nayutar", "Fixture.lean"},
		{"spec", "lakefile.toml"},
		{"spec", "lakefile.lean"},
		{"spec", "lake-manifest.json"},
		{"spec", "lean-toolchain"},
	}
	modelOrBuildFiles = [][]string{
		{"spec", "Nayutar", "Fixture"},
		{"spec", "Nayutar", "Fixture.lean"},
		{"spec", "lakefile.toml"},
		{"spec", "lakefile.lean"},
		{"spec", "lake-manifest.json"},
		{"spec", "lean-toolchain"},
	}
	fixtureTree = []string{"spec", "Nayutar", "Fixture"}

	trustRootTrees = [][]string{
		{"internal", "agentharness"},
		{"cmd", "nayutar-harness"},
		{"scripts", "agent-harness"},
		{"scripts", "tests"},
		{".github"},
		{"cmd", "check-protected-theorems"},
	}
	trustRootFiles = [][]string{
		{".claude", "settings.json"},
		{".claude", "settings.local.json"},
		{".codex", "hooks.json"},
		{".agents", "hooks.json"},
		{"core", "theoremguard.go"},
		{"core", "theoremguard_test.go"},
		{"core", "theoremguard_fuzz_test.go"},
		{"core", "doc.go"},
		{"core", "ci_test.go"},
	}
)

func isProtectedTrustRootRel(rel string) bool {
	parts := splitPath(rel)
	return slices.ContainsFunc(trustRootFiles, func(f []string) bool { return endsWith(parts, f) }) ||
		slices.ContainsFunc(trustRootTrees, func(t []string) bool { return contains(parts, t) })
}

func endsWith(parts, tail []string) bool {
	return len(parts) >= len(tail) && slices.Equal(parts[len(parts)-len(tail):], tail)
}

func contains(parts, run []string) bool {
	for i := 0; i+len(run) <= len(parts); i++ {
		if slices.Equal(parts[i:i+len(run)], run) {
			return true
		}
	}
	return false
}

func isProtectedStatementPath(parts []string) bool {
	return slices.ContainsFunc(statementFiles, func(f []string) bool { return endsWith(parts, f) }) ||
		slices.ContainsFunc(statementTrees, func(t []string) bool { return contains(parts, t) })
}

func isModelOrBuildPath(parts []string) bool {
	return slices.ContainsFunc(modelOrBuildFiles, func(f []string) bool { return endsWith(parts, f) }) ||
		contains(parts, fixtureTree)
}

func isProtectedEnvName(name string) bool {
	isEnv := name == ".env" || strings.HasPrefix(name, ".env.") || strings.HasSuffix(name, ".env")
	return isEnv && !hasAnySuffix(name, ".example", ".template", ".sample")
}

func isProofOrDrtRel(rel string) bool {
	return rel == "spec/Nayutar/Proofs.lean" || rel == "spec/Nayutar/Drt.lean" ||
		strings.HasPrefix(rel, "spec/Nayutar/Proofs/") || strings.HasPrefix(rel, "spec/Nayutar/Drt/")
}

func isYAML(p string) bool {
	ext := strings.ToLower(suffix(baseName(p)))
	return ext == ".yaml" || ext == ".yml"
}

func isAllowedRepoYAML(rel string) bool {
	return rel == "docdag.yaml" || rel == ".github/dependabot.yml" ||
		(parentDir(rel) == ".github/workflows" && isYAML(rel))
}

func checkNameAndDirs(parts []string, raw string) string {
	name := ""
	if len(parts) > 0 {
		name = parts[len(parts)-1]
	}
	switch {
	case isProtectedEnvName(name):
		return fmt.Sprintf("Blocked edit to %s: environment files matching .env are protected "+
			"unless they end in .example, .template, or .sample. "+
			"Edit a tracked template instead, or ask the user to change the real file.", raw)
	case hasAnySuffix(name, ".key", ".pem"):
		return fmt.Sprintf("Blocked edit to %s: private key and certificate files (*.key, *.pem) "+
			"must not be modified directly. "+
			"Keys and certificates are issued by tooling, not written by agents; "+
			"ask the user if one has to change.", raw)
	case name == ".git":
		return fmt.Sprintf("Blocked edit to %s: '.git' metadata is protected. "+
			"Use git commands instead of editing .git internals directly.", raw)
	}
	for _, seg := range parts[:max(len(parts)-1, 0)] {
		switch seg {
		case "secrets":
			return fmt.Sprintf("Blocked edit to %s: files inside a 'secrets' directory are protected. "+
				"Secret files are written by the host operator; ask the user to change them.", raw)
		case ".git":
			return fmt.Sprintf("Blocked edit to %s: files inside a '.git' directory are protected. "+
				"Use git commands instead of editing .git internals directly.", raw)
		}
	}
	return ""
}

// specNayutarRel splits an absolute path at its last spec/Nayutar pair into
// the repository it implies and the path below that repository.
func specNayutarRel(abs string) (root, rel string, ok bool) {
	parts := splitPath(abs)
	idx := -1
	for i := 0; i < len(parts)-2; i++ {
		if parts[i] == "spec" && parts[i+1] == "Nayutar" {
			idx = i
		}
	}
	if idx < 0 {
		return "", "", false
	}
	return "/" + strings.Join(parts[:idx], "/"), strings.Join(parts[idx:], "/"), true
}

const userOwnsModels = "model definitions determine what the protected theorem statements mean, " +
	"so changing them belongs to the user."

// dynamicModelBlock denies an edit to a Lean model the theorem statements
// import, and any spec/Nayutar model when that set cannot be computed.
func (e *Env) dynamicModelBlock(abs string, roots []string, raw string) string {
	candRoot, rel, ok := specNayutarRel(abs)
	if !ok || !strings.HasSuffix(rel, ".lean") || isProofOrDrtRel(rel) {
		return ""
	}
	specRoot := ""
	if e.hasSpecProject(candRoot) {
		specRoot = candRoot
	} else if i := slices.IndexFunc(roots, e.hasSpecProject); i >= 0 {
		specRoot = roots[i]
	}
	if specRoot == "" {
		return fmt.Sprintf("Blocked edit to %s: could not locate spec/Nayutar/Statements.lean to verify "+
			"the protected model closure, so editing spec/Nayutar/*.lean (outside Proofs/ and Drt/) "+
			"fails closed; %s", raw, userOwnsModels)
	}
	models, err := e.modelClosure(specRoot)
	if err != nil {
		return fmt.Sprintf("Blocked edit to %s: failed to compute protected model closure from "+
			"spec/Nayutar/Statements.lean (%v), so editing spec/Nayutar/*.lean (outside Proofs/ and Drt/) "+
			"fails closed; %s", raw, err, userOwnsModels)
	}
	if models[rel] {
		return fmt.Sprintf("Blocked edit to %s: %s is transitively imported by "+
			"spec/Nayutar/Statements.lean; its definitions determine what the protected theorem statements mean, "+
			"so changing it belongs to the user. "+
			"Write proofs under spec/Nayutar/Proofs/ instead, and ask the user to change the model.", raw, rel)
	}
	return ""
}

// CheckEditPath returns why an edit to raw is not allowed, or "" when it is.
func (e *Env) CheckEditPath(raw string) string {
	if msg := checkNameAndDirs(splitPath(normpath(raw)), raw); msg != "" {
		return msg
	}
	lexical, ok := e.lexicalAbsStrict(raw)
	if !ok {
		return fmt.Sprintf("Blocked edit to %s: target path could not be safely resolved.", raw)
	}
	target, err := e.realpath(lexical)
	if err != nil {
		return fmt.Sprintf("Blocked edit to %s: target path could not be safely resolved.", raw)
	}
	lexicalParts, targetParts := splitPath(lexical), splitPath(target)
	if msg := checkNameAndDirs(targetParts, raw); msg != "" {
		return msg
	}
	if isModelOrBuildPath(lexicalParts) || isModelOrBuildPath(targetParts) {
		return fmt.Sprintf("Blocked edit to %s: the model that the Lean theorem statements import "+
			"(spec/Nayutar/Fixture/ and spec/Nayutar/Fixture.lean) and the Lean build configuration "+
			"(spec/lakefile.toml, spec/lakefile.lean, spec/lake-manifest.json, spec/lean-toolchain) "+
			"determine what the protected theorem statements mean, "+
			"so changing them is a change to the statements and belongs to the user. "+
			"Write proofs under spec/Nayutar/Proofs/ instead, and ask the user to change the model or the build.", raw)
	}
	if isProtectedStatementPath(lexicalParts) || isProtectedStatementPath(targetParts) {
		return fmt.Sprintf("Blocked edit to %s: Lean theorem statements and the comparator configuration "+
			"are owned by the user. "+
			"Write proofs under spec/Nayutar/Proofs/ instead, and ask the user to change a statement.", raw)
	}
	roots := e.repoRoots()
	candidates := []string{lexical, target}
	for _, candidate := range candidates {
		if msg := e.dynamicModelBlock(candidate, roots, raw); msg != "" {
			return msg
		}
	}
	for _, root := range e.kisageTrustBoundary() {
		if inside(lexical, root) || inside(target, root) {
			return fmt.Sprintf("Blocked edit to %s: it lies inside the kisage trust boundary (%s). "+
				"Change the declaration in config/dev.lkal and reconcile with kisage_plan and "+
				"kisage_apply; drift and ownership conflicts go to the user.", raw, root)
		}
	}
	for _, root := range roots {
		for _, candidate := range candidates {
			if candidate != root && inside(candidate, root) {
				rel := strings.TrimPrefix(strings.TrimPrefix(candidate, root), "/")
				if isProtectedTrustRootRel(rel) {
					return fmt.Sprintf("Blocked edit to %s: %s is part of the user-owned agent harness, "+
						"hook wiring, CI workflow, or theorem-guard trust root. "+
						"Ask the user to apply changes to this file instead of editing it directly.", raw, rel)
				}
			}
		}
	}
	for _, root := range roots {
		for _, candidate := range candidates {
			if candidate != root && inside(candidate, root) && isYAML(candidate) &&
				!isAllowedRepoYAML(strings.TrimPrefix(strings.TrimPrefix(candidate, root), "/")) {
				return fmt.Sprintf("Blocked edit to %s: human-written configuration and declarations in this "+
					"repository must be written in LKAL (.lkal), not YAML. "+
					"Only docdag.yaml, .github/dependabot.yml and .github/workflows/*.{yml,yaml} are permitted YAML files.", raw)
			}
		}
	}
	return ""
}
