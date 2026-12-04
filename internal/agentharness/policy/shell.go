package policy

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const (
	denyPushReason = "BLOCKED: pushing, creating or merging pull requests, publishing releases and running, " +
		"re-running or cancelling workflows need an explicit request from the user (AGENTS.md). " +
		"Ask the user to run the command themselves."
	hookBypassReason = "BLOCKED: bypassing git hooks or commit signatures (--no-verify, -n, --no-gpg-sign, " +
		"core.hooksPath, or commit.gpgsign=false) is prohibited (AGENTS.md). " +
		"Fix the underlying hook failure instead of skipping verification."
	comparatorSandboxReason = "BLOCKED: running 'lake comparator' with '--inadvisably-no-sandbox' is prohibited (AGENTS.md). " +
		"Run comparator inside its bubblewrap sandbox."
	lakeUpdateReason = "BLOCKED: 'lake update' and the lake '--update' (-U) option rewrite spec/lake-manifest.json, which is part " +
		"of the Lean build configuration that the user owns (AGENTS.md). Ask the user to run it."
	leanBuildConfigDesc = "the Lean build configuration (spec/lakefile.toml, spec/lakefile.lean, " +
		"spec/lake-manifest.json, spec/lean-toolchain)"
)

// pyRe compiles a pattern written for the reference guards: "$" also matches
// before a final newline, and \s, \S and \d are the Unicode classes.
func pyRe(pattern string) *regexp.Regexp {
	const space = `\t-\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`
	r := strings.NewReplacer(`$`, `(?:\n?\z)`, `[\s`, `[`+space, `[^\s`, `[^`+space, `\s`, `[`+space+`]`, `\S`, `[^`+space+`]`, `\d`, `\p{Nd}`)
	return regexp.MustCompile(r.Replace(pattern))
}

var (
	assignmentRe      = pyRe(`^[A-Za-z_]\w*=`)
	pythonBinRe       = pyRe(`^python(?:\d+(?:\.\d+)*)?$`)
	buildConfigTokRe  = pyRe(`(?:^|/)spec/(?:lakefile\.(?:toml|lean)|lake-manifest\.json|lean-toolchain)$`)
	statementsTokRe   = pyRe(`(?:^|/)(?:spec/)?Nayutar/Statements(?:\.lean|/|$)`)
	fixtureTokRe      = pyRe(`(?:^|/)(?:spec/)?Nayutar/Fixture(?:\.lean)?(?:/|$)`)
	gitTokRe          = pyRe(`(?:^|/)\.git(?:/|$)`)
	kisageTokRe       = pyRe(`(?:^|/)\.(?:config|local/state)/kisage(?:/|$)`)
	cwdStatementsRe   = pyRe(`/spec/Nayutar/(?:Statements|Fixture)(?:/|$)`)
	cdStatementsRe    = pyRe(`(?:^|/)(?:spec/)?Nayutar/(?:Statements|Fixture)(?:/|$)`)
	cdLocalStmtRe     = pyRe(`^(?:Statements|Fixture)(?:/|$)`)
	modelTokErrRe     = pyRe(`(?:^|/)(?:spec/)?Nayutar/(.+\.lean)$`)
	comparatorTextRe  = pyRe(`(?:^|[\s'"/])spec/comparator\.json(?:$|[\s'"])`)
	buildConfigTextRe = pyRe(`(?:^|[\s'"/])spec/(?:lakefile\.(?:toml|lean)|lake-manifest\.json|lean-toolchain)(?:$|[\s'"])`)
	statementsTextRe  = pyRe(`(?:^|[\s'"/])(?:spec/)?Nayutar/Statements(?:\.lean|/|(?:$|[\s'"]))`)
	fixtureTextRe     = pyRe(`(?:^|[\s'"/])(?:spec/)?Nayutar/Fixture(?:\.lean)?(?:/|$|[\s'";)|&>])`)
	gitTextRe         = pyRe(`(?:^|[\s'"/])\.git(?:/hooks|/config|/|$)`)
	kisageTextRe      = pyRe(`(?:^|[\s'"/])\.(?:config|local/state)/kisage(?:/|(?:$|[\s'"]))`)
	modelTextErrRe    = pyRe(`(?:^|[\s'"/(,=])(?:spec/)?Nayutar/([^\s'"\\);|&>,\]]+\.lean)(?:$|[\s'"\);|&>,\]}])`)
	localTextErrRe    = pyRe(`(?:^|[\s'"/(,=])([^\s'"/\\);|&>,\]]+\.lean)(?:$|[\s'"\);|&>,\]}])`)
	pythonWriteRe     = pyRe(`\.write(?:_text|_bytes|lines)?\s*\(` +
		`|\bshutil\.(?:copy\w*|move|rmtree)\b` +
		`|\bos\.(?:remove|unlink|rename|replace|symlink|link|truncate|open)\b` +
		`|\.(?:unlink|rename|replace|symlink_to|hardlink_to)\s*\(` +
		`|\bopen\s*\([^)]*,\s*(?:mode\s*=\s*)?['"][wax+rbBtU]*[wax+]`)
)

const (
	textLead  = `(?:^|[\s'"/(,=])`
	textTrail = `(?:$|[\s'"\);|&>,\]}])`
)

func in(s string, set ...string) bool {
	return slices.Contains(set, s)
}

func isWriteRedir(op, target string) bool {
	if in(strings.TrimLeft(op, "0123456789"), ">", ">>", ">|", "&>", "&>>", "<>") {
		return true
	}
	return op == ">&" && target != "-" && !isASCIIDigits(target)
}

// unwrapWrappers strips environment assignments and command wrappers.
func unwrapWrappers(words []string) (rest []string, viaXargs bool, nested []string) {
	i, n := 0, len(words)
	for i < n {
		w := words[i]
		if assignmentRe.MatchString(w) {
			i++
			continue
		}
		switch base := baseName(w); {
		case base == "env":
			i++
		env:
			for i < n {
				cur := words[i]
				switch {
				case assignmentRe.MatchString(cur):
					i++
				case in(cur, "-u", "-C", "--unset", "--chdir") && i+1 < n:
					i += 2
				case in(cur, "-S", "--split-string") && i+1 < n:
					return nil, viaXargs, append(nested, words[i+1])
				case strings.HasPrefix(cur, "--split-string="):
					return nil, viaXargs, append(nested, strings.SplitN(cur, "=", 2)[1])
				case cur == "--":
					i++
					break env
				case strings.HasPrefix(cur, "-"):
					i++
				default:
					break env
				}
			}
		case base == "command":
			i++
			for i < n && strings.HasPrefix(words[i], "-") {
				flag := words[i]
				if flag == "--" {
					i++
					break
				}
				if strings.ContainsAny(flag, "vV") {
					return nil, viaXargs, nested
				}
				i++
			}
		case base == "nohup" || base == "time":
			i++
		case base == "nice":
			i++
			if i < n && in(words[i], "-n", "--adjustment") && i+1 < n {
				i += 2
			} else if i < n && strings.HasPrefix(words[i], "-") {
				i++
			}
		case base == "timeout":
			i++
			for i < n && strings.HasPrefix(words[i], "-") {
				cur := words[i]
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-k", "-s", "--kill-after", "--signal") && i+1 < n {
					i += 2
				} else {
					i++
				}
			}
			if i < n {
				i++
			}
		case base == "xargs":
			viaXargs = true
			i++
			for i < n && strings.HasPrefix(words[i], "-") {
				cur := words[i]
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-n", "-L", "-P", "-I", "-d", "-a", "-s", "-E") && i+1 < n {
					i += 2
				} else {
					i++
				}
			}
		default:
			return words[i:], viaXargs, nested
		}
	}
	return words[i:], viaXargs, nested
}

// shellCtx is what one command's checks share; the cwd flags follow cd.
type shellCtx struct {
	env                                    *Env
	boundary                               []string
	roots                                  []string
	models                                 map[string]bool
	sorted                                 []string
	modelErr                               error
	cwdInSpec, cwdInStatements, cwdInNayut bool
}

func (c *shellCtx) matchDynamicModelToken(norm string) string {
	if c.modelErr != nil {
		if m := modelTokErrRe.FindStringSubmatch(norm); m != nil {
			if rel := "spec/Nayutar/" + m[1]; !isProofOrDrtRel(rel) {
				return fmt.Sprintf("%s (fail-closed: %v)", rel, c.modelErr)
			}
		}
		if c.cwdInNayut {
			if norm == "." {
				return fmt.Sprintf("spec/Nayutar (fail-closed: %v)", c.modelErr)
			}
			if rel := "spec/Nayutar/" + norm; strings.HasSuffix(norm, ".lean") && !isProofOrDrtRel(rel) {
				return fmt.Sprintf("%s (fail-closed: %v)", rel, c.modelErr)
			}
		}
		return ""
	}
	for _, rel := range c.sorted {
		withoutSpec := strings.TrimPrefix(rel, "spec/")
		withoutNayutar := ""
		if strings.HasPrefix(rel, "spec/Nayutar/") {
			withoutNayutar = rel[len("spec/Nayutar/"):]
		}
		switch {
		case norm == rel || strings.HasSuffix(norm, "/"+rel),
			norm == withoutSpec || strings.HasSuffix(norm, "/"+withoutSpec),
			c.cwdInNayut && withoutNayutar != "" && (norm == withoutNayutar || strings.HasSuffix(norm, "/"+withoutNayutar) || norm == "."),
			norm == "spec/Nayutar" || norm == "spec" || strings.HasSuffix(norm, "/spec/Nayutar"),
			c.cwdInSpec && norm == "Nayutar",
			strings.HasPrefix(rel, norm+"/") && (strings.HasPrefix(norm, "spec/Nayutar/") || norm == "spec/Nayutar"):
			return rel
		}
	}
	return ""
}

func (c *shellCtx) textMentionsDynamicModel(text string) string {
	if c.modelErr != nil {
		for _, m := range modelTextErrRe.FindAllStringSubmatch(text, -1) {
			if rel := "spec/Nayutar/" + m[1]; !isProofOrDrtRel(rel) {
				return fmt.Sprintf("%s (fail-closed: %v)", rel, c.modelErr)
			}
		}
		if c.cwdInNayut {
			for _, m := range localTextErrRe.FindAllStringSubmatch(text, -1) {
				if rel := "spec/Nayutar/" + m[1]; !isProofOrDrtRel(rel) {
					return fmt.Sprintf("%s (fail-closed: %v)", rel, c.modelErr)
				}
			}
		}
		return ""
	}
	for _, rel := range c.sorted {
		withoutSpec := strings.TrimPrefix(rel, "spec/")
		if pyRe(textLead + `(?:spec/)?` + regexp.QuoteMeta(withoutSpec) + textTrail).MatchString(text) {
			return rel
		}
		if c.cwdInNayut && strings.HasPrefix(rel, "spec/Nayutar/") {
			if pyRe(textLead + regexp.QuoteMeta(rel[len("spec/Nayutar/"):]) + textTrail).MatchString(text) {
				return rel
			}
		}
	}
	return ""
}

func (c *shellCtx) checkProtectedToken(raw string) string {
	tok := strings.TrimFunc(raw, pySpace)
	if tok == "" || tok == "/dev/null" || tok == "-" {
		return ""
	}
	if strings.Contains(tok, "$KISAGE_HOST_CONFIG") || strings.Contains(tok, "${KISAGE_HOST_CONFIG}") {
		return "kisage host configuration ($KISAGE_HOST_CONFIG)"
	}
	norm := strings.ReplaceAll(tok, `\`, "/")
	for strings.HasPrefix(norm, "./") {
		norm = norm[2:]
	}
	if norm != "/" {
		norm = strings.TrimRight(norm, "/")
	}
	switch {
	case norm == "spec/comparator.json" || strings.HasSuffix(norm, "/spec/comparator.json"),
		c.cwdInSpec && norm == "comparator.json":
		return "spec/comparator.json"
	case buildConfigTokRe.MatchString(norm),
		c.cwdInSpec && in(norm, "lakefile.toml", "lakefile.lean", "lake-manifest.json", "lean-toolchain"):
		return leanBuildConfigDesc
	case statementsTokRe.MatchString(norm):
		return "spec/Nayutar/Statements"
	case fixtureTokRe.MatchString(norm):
		return "spec/Nayutar/Fixture"
	case c.cwdInStatements && (norm == "." || norm == ".." || strings.HasSuffix(norm, ".lean")):
		return "spec/Nayutar/Statements or spec/Nayutar/Fixture"
	}
	if hit := c.matchDynamicModelToken(norm); hit != "" {
		return hit
	}
	if gitTokRe.MatchString(norm) {
		return ".git internals"
	}
	if kisageTokRe.MatchString(norm) {
		return "the kisage trust boundary"
	}
	if strings.Contains(tok, "$") {
		return ""
	}
	lexical := c.env.lexicalAbs(tok)
	cands := []string{lexical}
	if resolved, err := c.env.realpath(lexical); err == nil {
		cands = append(cands, resolved)
	}
	for _, cand := range cands {
		parts := splitPath(cand)
		if isProtectedStatementPath(parts) {
			return "the theorem statements, the fixture model, the comparator configuration or the Lean build configuration"
		}
		if c.env.dynamicModelBlock(cand, c.roots, tok) != "" {
			return fmt.Sprintf("transitively imported Lean model (%s)", tok)
		}
		for _, root := range c.boundary {
			if inside(cand, root) {
				return fmt.Sprintf("the kisage trust boundary (%s)", root)
			}
		}
		if isProtectedEnvName(baseName(cand)) || slices.Contains(parts[:max(len(parts)-1, 0)], "secrets") || slices.Contains(parts, ".git") {
			return tok
		}
	}
	return ""
}

func (c *shellCtx) textMentionsProtectedPath(text string) string {
	switch {
	case strings.Contains(text, "KISAGE_HOST_CONFIG"):
		return "kisage host configuration (KISAGE_HOST_CONFIG)"
	case comparatorTextRe.MatchString(text):
		return "spec/comparator.json"
	case buildConfigTextRe.MatchString(text):
		return "the Lean build configuration"
	case statementsTextRe.MatchString(text):
		return "spec/Nayutar/Statements"
	case fixtureTextRe.MatchString(text):
		return "spec/Nayutar/Fixture"
	}
	if hit := c.textMentionsDynamicModel(text); hit != "" {
		return hit
	}
	switch {
	case gitTextRe.MatchString(text):
		return ".git internals"
	case kisageTextRe.MatchString(text):
		return "the kisage trust boundary"
	}
	for _, root := range c.boundary {
		if root != "" && strings.Contains(text, root) {
			return fmt.Sprintf("the kisage trust boundary (%s)", root)
		}
	}
	return ""
}

func isFalsy(v string) bool {
	return in(strings.ToLower(strings.TrimFunc(v, pySpace)), "false", "0", "no", "off")
}

func isHookBypassConfig(kv string) bool {
	key, val, hasVal := strings.Cut(kv, "=")
	key = strings.ToLower(strings.TrimFunc(key, pySpace))
	return key == "core.hookspath" || (hasVal && in(key, "commit.gpgsign", "tag.gpgsign") && isFalsy(val))
}

var (
	gitGlobalArgFlags   = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--config-env", "--super-prefix"}
	gitCommitLongFlags  = []string{"--message", "--file", "--reuse-message", "--reedit-message", "--fixup", "--squash", "--author", "--date", "--template", "--cleanup", "--untracked-files", "--pathspec-from-file", "--trailer"}
	lakeArgOptions      = []string{"-d", "--dir", "-f", "--file", "-K", "--packages", "--lean"}
	lakeProgramCommands = []string{"exe", "exec", "env", "lean", "script", "run"}
)

func positional(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}

func checkGitInvocation(args []string) string {
	i, n := 0, len(args)
scan:
	for i < n {
		tok := args[i]
		switch {
		case tok == "--":
			i++
			break scan
		case tok == "-c" && i+1 < n:
			if isHookBypassConfig(args[i+1]) {
				return hookBypassReason
			}
			i += 2
		case strings.HasPrefix(tok, "-c") && len(tok) > 2:
			if isHookBypassConfig(tok[2:]) {
				return hookBypassReason
			}
			i++
		case slices.Contains(gitGlobalArgFlags, tok) && i+1 < n:
			i += 2
		case strings.HasPrefix(tok, "-"):
			i++
		default:
			break scan
		}
	}
	if i >= n {
		return ""
	}
	sub, rest := strings.ToLower(args[i]), args[i+1:]
	switch sub {
	case "push":
		return denyPushReason
	case "remote":
		if pos := positional(rest); len(pos) > 0 && in(strings.ToLower(pos[0]), "add", "set-url", "update") {
			return denyPushReason
		}
	case "fetch":
		if slices.ContainsFunc(rest, func(t string) bool { return strings.Contains(strings.ToLower(t), "push") }) {
			return denyPushReason
		}
	case "config":
		if slices.ContainsFunc(rest, func(t string) bool { return in(t, "--get", "--get-all", "--get-regexp", "--list", "-l") }) {
			return ""
		}
		pos := positional(rest)
		if len(pos) < 2 {
			return ""
		}
		key := strings.ToLower(strings.TrimFunc(pos[0], pySpace))
		if key == "core.hookspath" || (in(key, "commit.gpgsign", "tag.gpgsign") && isFalsy(pos[1])) {
			return hookBypassReason
		}
	case "commit":
		for j := 0; j < len(rest); j++ {
			tok := rest[j]
			switch {
			case tok == "--":
				return ""
			case tok == "--no-verify" || tok == "--no-gpg-sign":
				return hookBypassReason
			case slices.Contains(gitCommitLongFlags, tok):
				j++
			case strings.HasPrefix(tok, "--"):
			case strings.HasPrefix(tok, "-") && len(tok) > 1:
				cluster := tok[1:]
				for k, ch := range cluster {
					if ch == 'n' {
						return hookBypassReason
					}
					if strings.ContainsRune("mFcCtuS", ch) {
						if k == len(cluster)-1 && ch != 'S' {
							j++
						}
						break
					}
				}
			}
		}
	}
	return ""
}

func checkGhInvocation(args []string) string {
	i, n := 0, len(args)
	for i < n {
		if in(args[i], "-R", "--repo", "--hostname") && i+1 < n {
			i += 2
		} else if strings.HasPrefix(args[i], "-") {
			i++
		} else {
			break
		}
	}
	if i >= n {
		return ""
	}
	sub, action := strings.ToLower(args[i]), ""
	if pos := positional(args[i+1:]); len(pos) > 0 {
		action = strings.ToLower(pos[0])
	}
	if (sub == "repo" && action == "sync") || (sub == "release" && in(action, "upload", "create")) ||
		(sub == "pr" && in(action, "create", "merge")) || (sub == "workflow" && action == "run") ||
		(sub == "run" && in(action, "rerun", "cancel")) {
		return denyPushReason
	}
	return ""
}

func lakeSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			return args[i]
		}
		if slices.Contains(lakeArgOptions, args[i]) {
			i++
		}
	}
	return ""
}

func lakeHasUpdateOption(args []string) bool {
	afterSubcommand := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case strings.HasPrefix(tok, "-"):
			if tok == "--update" || tok == "-U" {
				return true
			}
			if slices.Contains(lakeArgOptions, tok) {
				i++
			}
		case afterSubcommand:
		case slices.Contains(lakeProgramCommands, tok):
			return false
		default:
			afterSubcommand = true
		}
	}
	return false
}

func checkLakeOrComparator(base string, args []string) string {
	if base == "lake" && (in(lakeSubcommand(args), "update", "upgrade") || lakeHasUpdateOption(args)) {
		return lakeUpdateReason
	}
	noSandbox := slices.ContainsFunc(args, func(t string) bool {
		return t == "--inadvisably-no-sandbox" || strings.HasPrefix(t, "--inadvisably-no-sandbox=")
	})
	if noSandbox && (base == "comparator" || (base == "lake" && slices.Contains(args, "comparator"))) {
		return comparatorSandboxReason
	}
	return ""
}

func hasInplaceFlag(args []string, scriptFlags ...string) (inplace bool, pos []string) {
	afterDD := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case afterDD:
			pos = append(pos, tok)
		case tok == "--":
			afterDD = true
		case tok == "--in-place" || strings.HasPrefix(tok, "--in-place="):
			inplace = true
		case slices.Contains(scriptFlags, tok):
			i++
		case strings.HasPrefix(tok, "--"):
			if tok == "--expression" || tok == "--file" {
				i++
			}
		case strings.HasPrefix(tok, "-") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 'i' {
					inplace = true
					break
				}
				if slices.Contains(scriptFlags, "-"+string(ch)) {
					if k == len(cluster)-1 {
						i++
					}
					break
				}
			}
		default:
			pos = append(pos, tok)
		}
	}
	return inplace, pos
}

func extractCpDestinations(args []string, isInstall bool) []string {
	var targets, pos []string
	dirMode, afterDD := false, false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case afterDD:
			pos = append(pos, tok)
		case tok == "--":
			afterDD = true
		case in(tok, "-t", "--target-directory") && i+1 < len(args):
			targets = append(targets, args[i+1])
			i++
		case strings.HasPrefix(tok, "--target-directory="):
			targets = append(targets, strings.SplitN(tok, "=", 2)[1])
		case isInstall && in(tok, "-m", "-o", "-g", "-S", "--mode", "--owner", "--group", "--suffix"):
			i++
		case isInstall && (tok == "-d" || (strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && strings.Contains(tok[1:], "d"))):
			dirMode = true
		case strings.HasPrefix(tok, "-"):
		default:
			pos = append(pos, tok)
		}
	}
	switch {
	case dirMode:
		return append(targets, pos...)
	case len(targets) == 0 && len(pos) >= 2:
		return []string{pos[len(pos)-1]}
	}
	return targets
}

func protectedMutationReason(desc string) string {
	return fmt.Sprintf("BLOCKED: shell command attempts to modify a protected path (%s). "+
		"Protected files must not be edited or overwritten via shell redirections or utilities; "+
		"ask the user if a protected file needs to change.", desc)
}

func (c *shellCtx) firstProtected(toks []string) string {
	for _, tok := range toks {
		if hit := c.checkProtectedToken(tok); hit != "" {
			return hit
		}
	}
	return ""
}

func (c *shellCtx) checkSegmentMutation(base string, args, heredocs []string, viaXargs bool, pipelineProtected string) string {
	hit := ""
	orPipeline := func() string {
		if hit == "" && viaXargs {
			hit = pipelineProtected
		}
		return hit
	}
	switch {
	case in(base, "rm", "unlink", "shred", "mv", "truncate", "ln", "chmod", "chown", "touch", "patch", "tee"):
		hit = c.firstProtected(positional(args))
		hit = orPipeline()
	case base == "cp" || base == "install":
		hit = c.firstProtected(extractCpDestinations(args, base == "install"))
	case base == "dd":
		for _, tok := range args {
			if strings.HasPrefix(tok, "of=") && hit == "" {
				hit = c.checkProtectedToken(tok[3:])
			}
		}
	case base == "sed" || base == "gsed":
		if inplace, pos := hasInplaceFlag(args, "-e", "-f"); inplace {
			if len(pos) > 1 {
				hit = c.firstProtected(pos[1:])
			}
			if hit == "" {
				hit = c.firstProtected(pos)
			}
			hit = orPipeline()
		}
	case base == "perl" || base == "ruby":
		if inplace, pos := hasInplaceFlag(args, "-e", "-E"); inplace {
			hit = c.firstProtected(pos)
			hit = orPipeline()
		}
	case base == "find":
		if slices.ContainsFunc(args, func(t string) bool { return in(t, "-delete", "-exec", "-execdir") }) {
			hit = c.firstProtected(positional(args))
		}
	case pythonBinRe.MatchString(base):
		codes := slices.Clone(heredocs)
		var extra []string
		foundC := false
		for idx, tok := range args {
			if tok == "-c" && idx+1 < len(args) {
				codes, extra, foundC = append(codes, args[idx+1]), append(extra, args[idx+2:]...), true
				break
			}
			if strings.HasPrefix(tok, "-c") && len(tok) > 2 {
				codes, extra, foundC = append(codes, tok[2:]), append(extra, args[idx+1:]...), true
				break
			}
		}
		if len(heredocs) > 0 && !foundC {
			extra = append(extra, positional(args)...)
		}
		if code := strings.Join(codes, "\n"); len(codes) > 0 && pythonWriteRe.MatchString(code) {
			if hit = c.textMentionsProtectedPath(code); hit == "" {
				hit = c.firstProtected(extra)
			}
		}
	}
	if hit == "" {
		return ""
	}
	return protectedMutationReason(hit)
}

func extractShellCScript(args []string) (string, bool) {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--":
			return "", false
		case strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && strings.Contains(tok[1:], "c"):
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		case (tok == "-o" || tok == "+o") && i+1 < len(args):
			i++
		case strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "+"):
		default:
			return "", false
		}
	}
	return "", false
}

// CheckShellCommand returns why a shell command is not allowed, or "" when it is.
func (e *Env) CheckShellCommand(command string) string {
	return e.checkShell(command, 0)
}

func (e *Env) activeSpecRoot() string {
	start, err := e.realpath(e.Cwd)
	if err != nil {
		start = e.Cwd
	}
	for dir := start; ; dir = parentDir(dir) {
		if e.hasSpecProject(dir) {
			return dir
		}
		if dir == "/" || dir == "" {
			break
		}
	}
	for _, root := range e.repoRoots() {
		if e.hasSpecProject(root) {
			return root
		}
	}
	return e.HarnessRoot
}

func (e *Env) checkShell(command string, depth int) string {
	if depth > 8 {
		return ""
	}
	c := &shellCtx{env: e, boundary: e.kisageTrustBoundary(), roots: e.repoRoots()}
	c.models, c.modelErr = e.modelClosure(e.activeSpecRoot())
	for rel := range c.models {
		c.sorted = append(c.sorted, rel)
	}
	sort.Strings(c.sorted)
	cwd := strings.TrimRight(strings.ReplaceAll(e.Cwd, `\`, "/"), "/")
	c.cwdInSpec = strings.HasSuffix(cwd, "/spec")
	c.cwdInStatements = cwdStatementsRe.MatchString(cwd)
	c.cwdInNayut = strings.HasSuffix(cwd, "/spec/Nayutar")

	tokens, subcommands := lexShell(command)
	type segment struct {
		toks []shellTok
		sep  string
	}
	var segments []segment
	var cur []shellTok
	for _, tok := range tokens {
		if tok.kind != tokOp {
			cur = append(cur, tok)
		} else if len(cur) > 0 {
			segments, cur = append(segments, segment{cur, tok.value}), nil
		}
	}
	if len(cur) > 0 {
		segments = append(segments, segment{cur, ""})
	}

	pipelineProtected := ""
	for _, seg := range segments {
		var words, heredocs []string
		for idx := 0; idx < len(seg.toks); idx++ {
			t := seg.toks[idx]
			if t.kind != tokRedir {
				words = append(words, t.value)
				continue
			}
			if t.heredoc != "" {
				heredocs = append(heredocs, t.heredoc)
			}
			if in(strings.TrimLeft(t.value, "0123456789"), "<<", "<<-") {
				continue
			}
			if idx+1 < len(seg.toks) && seg.toks[idx+1].kind == tokWord {
				if next := seg.toks[idx+1].value; next != "" && isWriteRedir(t.value, next) {
					if hit := c.checkProtectedToken(next); hit != "" {
						return protectedMutationReason(hit)
					}
				}
				idx++
			}
		}

		segProtected := ""
		if len(words) > 1 {
			segProtected = c.firstProtected(positional(words[1:]))
		}
		unwrapped, viaXargs, wrapperScripts := unwrapWrappers(words)
		for _, script := range wrapperScripts {
			if reason := e.checkShell(script, depth+1); reason != "" {
				return reason
			}
		}
		if len(unwrapped) > 0 {
			base, args := baseName(unwrapped[0]), unwrapped[1:]
			if base == "cd" && len(args) > 0 {
				dest := strings.TrimRight(strings.ReplaceAll(args[0], `\`, "/"), "/")
				wasSpec, wasNayut := c.cwdInSpec, c.cwdInNayut
				c.cwdInSpec, c.cwdInStatements, c.cwdInNayut = false, false, false
				switch {
				case dest == "spec" || strings.HasSuffix(dest, "/spec"):
					c.cwdInSpec = true
				case dest == "spec/Nayutar" || strings.HasSuffix(dest, "/spec/Nayutar") || (wasSpec && dest == "Nayutar"):
					c.cwdInNayut = true
				case cdStatementsRe.MatchString(dest) || (wasNayut && cdLocalStmtRe.MatchString(dest)):
					c.cwdInStatements = true
				}
			}
			var reason string
			switch {
			case base == "eval" && len(args) > 0:
				reason = e.checkShell(strings.Join(args, " "), depth+1)
			case in(base, "sh", "bash", "zsh", "dash", "ksh"):
				if script, ok := extractShellCScript(args); ok {
					reason = e.checkShell(script, depth+1)
				}
				for _, hd := range heredocs {
					if reason == "" {
						reason = e.checkShell(hd, depth+1)
					}
				}
			case base == "git":
				reason = checkGitInvocation(args)
			case base == "gh":
				reason = checkGhInvocation(args)
			}
			if reason == "" && (base == "lake" || base == "comparator") {
				reason = checkLakeOrComparator(base, args)
			}
			if reason == "" {
				reason = c.checkSegmentMutation(base, args, heredocs, viaXargs, pipelineProtected)
			}
			if reason != "" {
				return reason
			}
		}
		if seg.sep == "|" || seg.sep == "|&" {
			if pipelineProtected == "" {
				pipelineProtected = segProtected
			}
		} else {
			pipelineProtected = ""
		}
	}
	for _, sub := range subcommands {
		if reason := e.checkShell(sub, depth+1); reason != "" {
			return reason
		}
	}
	return ""
}
