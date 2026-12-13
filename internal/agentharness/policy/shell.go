package policy

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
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
	depthLimitReason = "BLOCKED: shell command exceeded the nesting depth limit (8), so it fails closed (AGENTS.md). " +
		"Simplify the command or ask the user to run it."
	dynamicCommandReason = "BLOCKED: dynamic or expanded command name cannot be statically verified, so it fails closed (AGENTS.md). " +
		"Use an explicit literal command name or ask the user to run it."
	dynamicSubcommandReason = "BLOCKED: dynamic or expanded subcommand on a watched command cannot be statically verified, so it fails closed (AGENTS.md). " +
		"Use an explicit literal subcommand or ask the user to run it."
	processSubstReason = "BLOCKED: passing a process substitution directly to a shell or source builtin cannot be statically verified, so it fails closed (AGENTS.md). " +
		"Ask the user to run it."
	shellPipeReason = "BLOCKED: piping commands into a shell interpreter cannot be statically verified, so it fails closed (AGENTS.md). " +
		"Run explicit commands directly or ask the user to run it."
	xargsIndirectReason = "BLOCKED: running a watched command, shell, or placeholder command via xargs cannot be statically verified, so it fails closed (AGENTS.md). " +
		"Ask the user to run it."
	shellAliasReason         = "BLOCKED: defining shell aliases is prohibited because it can hide blocked commands (AGENTS.md)."
	gitConfigInjectionReason = "BLOCKED: configuring git aliases, includes, external execution hooks, or dynamic config keys is prohibited (AGENTS.md). " +
		"Ask the user to run the command themselves."
	ghApiMutationReason = "BLOCKED: non-read-only or unverified 'gh api' calls require an explicit request from the user (AGENTS.md). " +
		"Ask the user to run the command themselves."
	ghAliasExtReason = "BLOCKED: modifying gh aliases or installing/executing gh extensions is prohibited (AGENTS.md). " +
		"Ask the user to run the command themselves."
	inlineScriptExecReason = "BLOCKED: inline script invokes an external process with a blocked git, gh, or lake operation (AGENTS.md). " +
		"Ask the user to run the command themselves."
	patchApplyReason = "BLOCKED: applying patches via 'git apply', 'git am', or 'patch' without a read-only check flag can modify protected paths and cannot be statically verified, so it fails closed (AGENTS.md). " +
		"Edit unprotected files directly or ask the user to apply the patch."
	gitWorktreeRewriteReason = "BLOCKED: this git command rewrites the working tree across revisions and can modify protected paths (AGENTS.md). " +
		"Specify explicit unprotected paths after '--' (or use 'git checkout -b' / 'git switch -c' at HEAD), or ask the user to run it."
)

func parseFailReason(detail string) string {
	return fmt.Sprintf("BLOCKED: shell command could not be parsed (%s), so it fails closed (AGENTS.md). "+
		"Fix the command syntax or ask the user to run it.", detail)
}

func envInjectionReason(name string) string {
	return fmt.Sprintf("BLOCKED: setting %s is prohibited because it can override git/gh hooks, aliases, or execution paths (AGENTS.md).", name)
}

func pyRe(pattern string) *regexp.Regexp {
	const (
		space    = `\t-\r `
		nonSpace = `\x00-\x08\x0e-\x1f\x21-\x{10ffff}`
	)
	var b strings.Builder
	b.Grow(len(pattern) + 16)
	inClass := false
	for i := 0; i < len(pattern); {
		ch := pattern[i]
		if !inClass {
			switch {
			case ch == '\\' && i+1 < len(pattern):
				switch pattern[i+1] {
				case 's':
					b.WriteString(`[` + space + `]`)
				case 'S':
					b.WriteString(`[^` + space + `]`)
				default:
					b.WriteString(pattern[i : i+2])
				}
				i += 2
			case ch == '[':
				b.WriteByte('[')
				inClass = true
				i++
				if i < len(pattern) && pattern[i] == '^' {
					b.WriteByte('^')
					i++
				}
				if i < len(pattern) && pattern[i] == ']' {
					b.WriteByte(']')
					i++
				}
			case ch == '$':
				b.WriteString(`(?:\n?\z)`)
				i++
			default:
				b.WriteByte(ch)
				i++
			}
			continue
		}
		switch {
		case ch == '\\' && i+1 < len(pattern):
			switch pattern[i+1] {
			case 's':
				b.WriteString(space)
			case 'S':
				b.WriteString(nonSpace)
			default:
				b.WriteString(pattern[i : i+2])
			}
			i += 2
		case ch == ']':
			b.WriteByte(']')
			inClass = false
			i++
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return regexp.MustCompile(b.String())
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
	inlineExecPrimRe = pyRe(`\bsubprocess\.\w+` +
		`|\bos\.(?:system|popen|exec\w*|spawn\w*)\b` +
		`|\bpty\.spawn\b` +
		`|\bchild_process\b` +
		`|\b(?:exec|spawn)(?:File)?(?:Sync)?\s*\(` +
		`|\b(?:system|popen|open3?)\s*\(` +
		`|\bIO\.popen\b` +
		`|\bOpen3\.\w+` +
		`|\bqx\s*[^\w\s]`)
	inlineQxHeadRe          = pyRe(`\bqx\b`)
	perlExecPrimRe          = pyRe(`\b(?:qx|system|exec|open[23]|popen)\b`)
	perlOpenWordRe          = pyRe(`\bopen\b`)
	inlineGitWordRe         = pyRe(`\b[Gg][Ii][Tt]\b`)
	inlineArgTokRe          = pyRe(`(?:[A-Za-z0-9_.=:/@-]|[^\x00-\x7f])+`)
	inlineNonGitBlockedOpRe = pyRe(`\bgh\b[^;\n]{0,120}(?:\bpr\b[^;\n]{0,40}\b(?:create|merge)\b|\bworkflow\b[^;\n]{0,40}\brun\b|\brun\b[^;\n]{0,40}\b(?:rerun|cancel)\b|\brelease\b[^;\n]{0,40}\b(?:create|upload)\b|\brepo\b[^;\n]{0,40}\bsync\b|\bapi\b[^;\n]{0,80}(?:post|put|patch|delete|mutation)|\balias\b[^;\n]{0,40}\b(?:set|import)\b|\bext(?:ension)?\b[^;\n]{0,40}\b(?:install|exec|upgrade|create)\b)` +
		`|\blake\b[^;\n]{0,80}(?:\bupdate\b|\bupgrade\b|--update|(?:^|[^\w-])-u(?:$|[^\w-])|--inadvisably-no-sandbox)` +
		`|\bcomparator\b[^;\n]{0,80}--inadvisably-no-sandbox`)
	graphqlMutationRe   = pyRe(`\bmutation\b`)
	graphqlQueryStartRe = pyRe(`^(?:\{|query(?:$|[\s({@]))`)
)

var inlineReadOnlyGitSubs = []string{
	"status", "log", "diff", "show", "grep", "ls-files", "rev-parse", "rev-list",
	"cat-file", "ls-tree", "blame", "shortlog", "describe", "for-each-ref",
	"name-rev", "merge-base", "show-ref", "symbolic-ref", "check-ignore",
	"diff-index", "diff-files", "diff-tree",
}

func asciiToLower(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isASCIILetters(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

func inlineGitConfigArgBlocked(arg string) bool {
	k := asciiToLower(arg)
	return strings.Contains(k, "core.hookspath") ||
		strings.Contains(k, "commit.gpgsign") ||
		strings.Contains(k, "tag.gpgsign") ||
		strings.HasPrefix(k, "alias.") ||
		strings.Contains(k, "include.path") ||
		(strings.HasPrefix(k, "includeif.") && strings.Contains(k, ".path")) ||
		strings.Contains(k, "core.sshcommand") ||
		strings.Contains(k, "core.fsmonitor") ||
		strings.Contains(k, "diff.external")
}

const inlineGitMaxTailBytes = 4096

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func isASCIISpaceByte(b byte) bool {
	return (b >= '\t' && b <= '\r') || b == ' '
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func trimTrailingInlineDelim(tok string) string {
	end := len(tok)
	for end > 0 {
		r, sz := utf8.DecodeLastRuneInString(tok[:end])
		if r < utf8.RuneSelf && isASCIIAlnum(byte(r)) {
			break
		}
		end -= sz
	}
	return tok[:end]
}

func stripPerlLineComments(s string) string {
	lines := strings.Split(s, "\n")
	for idx, line := range lines {
		for i := 0; i < len(line); i++ {
			if line[i] == '#' && (i == 0 || isASCIISpaceByte(line[i-1])) {
				lines[idx] = line[:i]
				break
			}
		}
	}
	return strings.Join(lines, "\n")
}

func perlHasExecPrim(s string) bool {
	return perlExecPrimRe.MatchString(s) ||
		strings.ContainsRune(s, '`') ||
		(perlOpenWordRe.MatchString(s) && strings.ContainsRune(s, '|')) ||
		inlineExecPrimRe.MatchString(s)
}

func inlineHasBlockedOp(text string) bool {
	return inlineGitBlocked(text) || inlineNonGitBlockedOpRe.MatchString(asciiToLower(text))
}

func normalizeQxDelimiters(s string, allowWordDelim bool) string {
	var b strings.Builder
	pos := 0
	for pos < len(s) {
		loc := inlineQxHeadRe.FindStringIndex(s[pos:])
		if loc == nil {
			b.WriteString(s[pos:])
			break
		}
		matchEnd := pos + loc[1]
		delimPos := matchEnd
		for delimPos < len(s) && isASCIISpaceByte(s[delimPos]) {
			delimPos++
		}
		if delimPos >= len(s) {
			b.WriteString(s[pos:])
			break
		}
		d, dLen := utf8.DecodeRuneInString(s[delimPos:])
		hadSpace := delimPos > matchEnd
		if isASCIIWordRune(d) {
			if !allowWordDelim || !hadSpace {
				b.WriteString(s[pos:matchEnd])
				pos = matchEnd
				continue
			}
		} else if d == '(' || d == '{' || d == '[' || d == '<' {
			b.WriteString(s[pos : delimPos+dLen])
			pos = delimPos + dLen
			continue
		}
		closePos := -1
		for j := delimPos + dLen; j < len(s); {
			r, sz := utf8.DecodeRuneInString(s[j:])
			if d != '\\' && r == '\\' && j+sz < len(s) {
				_, nextSz := utf8.DecodeRuneInString(s[j+sz:])
				j += sz + nextSz
				continue
			}
			if r == d {
				closePos = j
				break
			}
			j += sz
		}
		if closePos >= 0 {
			b.WriteString(s[pos:delimPos])
			b.WriteByte('(')
			b.WriteString(s[delimPos+dLen : closePos])
			b.WriteByte(')')
			pos = closePos + dLen
		} else {
			b.WriteString(s[pos : delimPos+dLen])
			pos = delimPos + dLen
		}
	}
	return b.String()
}

func inlineGitBlocked(combined string) bool {
	for _, loc := range inlineGitWordRe.FindAllStringIndex(combined, -1) {
		tail := combined[loc[1]:]
		if cut := strings.IndexAny(tail, ";\n&|"); cut >= 0 {
			tail = tail[:cut]
		}
		truncated := false
		if len(tail) > inlineGitMaxTailBytes {
			truncated = true
			end := inlineGitMaxTailBytes
			for end > 0 && !utf8.RuneStart(tail[end]) {
				end--
			}
			tail = tail[:end]
		}
		toks := inlineArgTokRe.FindAllString(tail, -1)
		idx := 0
		for idx < len(toks) {
			t := toks[idx]
			tl := asciiToLower(t)
			tlTrim := trimTrailingInlineDelim(tl)
			switch {
			case tlTrim == "--exec-path" || strings.HasPrefix(tl, "--exec-path="):
				return true
			case t == "-c" && idx+1 < len(toks):
				if inlineGitConfigArgBlocked(toks[idx+1]) {
					return true
				}
				idx += 2
			case strings.HasPrefix(t, "-c") && len(t) > 2:
				if inlineGitConfigArgBlocked(t[2:]) {
					return true
				}
				idx++
			case tl == "--config-env" && idx+1 < len(toks):
				if inlineGitConfigArgBlocked(toks[idx+1]) {
					return true
				}
				idx += 2
			case strings.HasPrefix(tl, "--config-env="):
				if inlineGitConfigArgBlocked(t[len("--config-env="):]) {
					return true
				}
				idx++
			case in(t, "-C", "--git-dir", "--work-tree", "--namespace", "--super-prefix") && idx+1 < len(toks):
				idx += 2
			case strings.HasPrefix(t, "-"):
				idx++
			default:
				goto gotSub
			}
		}
	gotSub:
		if idx >= len(toks) {
			if truncated {
				return true
			}
			continue
		}
		sub := trimTrailingInlineDelim(asciiToLower(toks[idx]))
		rest := toks[idx+1:]
		if in(sub, inlineReadOnlyGitSubs...) && (!truncated || idx+1 < len(toks)) {
			continue
		}
		switch sub {
		case "push", "send-pack", "http-push":
			return true
		case "subtree":
			if slices.ContainsFunc(rest, func(s string) bool { return trimTrailingInlineDelim(asciiToLower(s)) == "push" }) {
				return true
			}
		case "remote":
			if slices.ContainsFunc(rest, func(s string) bool { return in(trimTrailingInlineDelim(asciiToLower(s)), "add", "set-url", "update") }) {
				return true
			}
		case "commit":
			if slices.ContainsFunc(rest, func(s string) bool {
				lt := trimTrailingInlineDelim(asciiToLower(s))
				return lt == "--no-verify" || lt == "--no-gpg-sign" ||
					(strings.HasPrefix(lt, "--gpg-sign=") && isFalsy(lt[len("--gpg-sign="):])) ||
					(strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "--") && strings.ContainsRune(s[1:], 'n'))
			}) {
				return true
			}
		case "merge":
			if slices.ContainsFunc(rest, func(s string) bool { return trimTrailingInlineDelim(asciiToLower(s)) == "--no-verify" }) {
				return true
			}
		case "config":
			if slices.ContainsFunc(rest, inlineGitConfigArgBlocked) {
				return true
			}
		}
		if truncated {
			return true
		}
	}
	return false
}

const (
	textLead  = `(?:^|[\s'"/(,=])`
	textTrail = `(?:$|[\s'"\);|&>,\]}])`
)

type trustRootRule struct {
	re   *regexp.Regexp
	desc string
}

var (
	trustRootTokRules = []trustRootRule{
		{pyRe(`(?:^|/)internal/agentharness(?:/|$)`), "internal/agentharness/"},
		{pyRe(`(?:^|/)cmd/nayutar-harness(?:/|$)`), "cmd/nayutar-harness/"},
		{pyRe(`(?:^|/)scripts/agent-harness(?:/|$)`), "scripts/agent-harness/"},
		{pyRe(`(?:^|/)scripts/tests(?:/|$)`), "scripts/tests/"},
		{pyRe(`(?:^|/)\.claude/settings\.json$`), ".claude/settings.json"},
		{pyRe(`(?:^|/)\.claude/settings\.local\.json$`), ".claude/settings.local.json"},
		{pyRe(`(?:^|/)\.codex/hooks\.json$`), ".codex/hooks.json"},
		{pyRe(`(?:^|/)\.agents/hooks\.json$`), ".agents/hooks.json"},
		{pyRe(`(?:^|/)\.github(?:/|$)`), ".github/"},
		{pyRe(`(?:^|/)core/theoremguard\.go$`), "core/theoremguard.go"},
		{pyRe(`(?:^|/)core/theoremguard_test\.go$`), "core/theoremguard_test.go"},
		{pyRe(`(?:^|/)core/theoremguard_fuzz_test\.go$`), "core/theoremguard_fuzz_test.go"},
		{pyRe(`(?:^|/)core/doc\.go$`), "core/doc.go"},
		{pyRe(`(?:^|/)core/ci_test\.go$`), "core/ci_test.go"},
		{pyRe(`(?:^|/)cmd/check-protected-theorems(?:/|$)`), "cmd/check-protected-theorems/"},
	}
	trustRootTextRules = []trustRootRule{
		{pyRe(textLead + `internal/agentharness(?:/|` + textTrail + `)`), "internal/agentharness/"},
		{pyRe(textLead + `cmd/nayutar-harness(?:/|` + textTrail + `)`), "cmd/nayutar-harness/"},
		{pyRe(textLead + `scripts/agent-harness(?:/|` + textTrail + `)`), "scripts/agent-harness/"},
		{pyRe(textLead + `scripts/tests(?:/|` + textTrail + `)`), "scripts/tests/"},
		{pyRe(textLead + `\.claude/settings\.json` + textTrail), ".claude/settings.json"},
		{pyRe(textLead + `\.claude/settings\.local\.json` + textTrail), ".claude/settings.local.json"},
		{pyRe(textLead + `\.codex/hooks\.json` + textTrail), ".codex/hooks.json"},
		{pyRe(textLead + `\.agents/hooks\.json` + textTrail), ".agents/hooks.json"},
		{pyRe(textLead + `\.github(?:/|` + textTrail + `)`), ".github/"},
		{pyRe(textLead + `core/theoremguard\.go` + textTrail), "core/theoremguard.go"},
		{pyRe(textLead + `core/theoremguard_test\.go` + textTrail), "core/theoremguard_test.go"},
		{pyRe(textLead + `core/theoremguard_fuzz_test\.go` + textTrail), "core/theoremguard_fuzz_test.go"},
		{pyRe(textLead + `core/doc\.go` + textTrail), "core/doc.go"},
		{pyRe(textLead + `core/ci_test\.go` + textTrail), "core/ci_test.go"},
		{pyRe(textLead + `cmd/check-protected-theorems(?:/|` + textTrail + `)`), "cmd/check-protected-theorems/"},
	}
	trustRootParentTextRules = []struct {
		parent string
		rules  []trustRootRule
	}{
		{
			parent: "internal",
			rules: []trustRootRule{
				{pyRe(textLead + `agentharness(?:/|` + textTrail + `)`), "internal/agentharness/"},
			},
		},
		{
			parent: "cmd",
			rules: []trustRootRule{
				{pyRe(textLead + `nayutar-harness(?:/|` + textTrail + `)`), "cmd/nayutar-harness/"},
				{pyRe(textLead + `check-protected-theorems(?:/|` + textTrail + `)`), "cmd/check-protected-theorems/"},
			},
		},
		{
			parent: "scripts",
			rules: []trustRootRule{
				{pyRe(textLead + `agent-harness(?:/|` + textTrail + `)`), "scripts/agent-harness/"},
				{pyRe(textLead + `tests(?:/|` + textTrail + `)`), "scripts/tests/"},
			},
		},
		{
			parent: ".claude",
			rules: []trustRootRule{
				{pyRe(textLead + `settings\.json` + textTrail), ".claude/settings.json"},
				{pyRe(textLead + `settings\.local\.json` + textTrail), ".claude/settings.local.json"},
			},
		},
		{
			parent: ".codex",
			rules: []trustRootRule{
				{pyRe(textLead + `hooks\.json` + textTrail), ".codex/hooks.json"},
			},
		},
		{
			parent: ".agents",
			rules: []trustRootRule{
				{pyRe(textLead + `hooks\.json` + textTrail), ".agents/hooks.json"},
			},
		},
		{
			parent: "core",
			rules: []trustRootRule{
				{pyRe(textLead + `theoremguard\.go` + textTrail), "core/theoremguard.go"},
				{pyRe(textLead + `theoremguard_test\.go` + textTrail), "core/theoremguard_test.go"},
				{pyRe(textLead + `theoremguard_fuzz_test\.go` + textTrail), "core/theoremguard_fuzz_test.go"},
				{pyRe(textLead + `doc\.go` + textTrail), "core/doc.go"},
				{pyRe(textLead + `ci_test\.go` + textTrail), "core/ci_test.go"},
			},
		},
	}
)

func matchTrustRootToken(p string) string {
	for _, r := range trustRootTokRules {
		if r.re.MatchString(p) {
			return r.desc
		}
	}
	return ""
}

func matchTrustRootText(text, cwd string) string {
	for _, r := range trustRootTextRules {
		if r.re.MatchString(text) {
			return r.desc
		}
	}
	if cwd != "" {
		if hit := matchTrustRootToken(cwd); hit != "" {
			return hit
		}
		for _, p := range trustRootParentTextRules {
			if cwd == p.parent || strings.HasSuffix(cwd, "/"+p.parent) {
				for _, r := range p.rules {
					if r.re.MatchString(text) {
						return r.desc
					}
				}
			}
		}
	}
	return ""
}

func cdTarget(args []string) (string, bool) {
	afterDD := false
	for _, a := range args {
		if afterDD {
			return a, true
		}
		if a == "--" {
			afterDD = true
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			continue
		}
		return a, true
	}
	return "", false
}

func in(s string, set ...string) bool {
	return slices.Contains(set, s)
}

func isWriteRedir(op, target string) bool {
	if in(strings.TrimLeft(op, "0123456789"), ">", ">>", ">|", "&>", "&>>", "<>") {
		return true
	}
	return op == ">&" && target != "-" && !isASCIIDigits(target)
}

func isForbiddenEnvVar(name string) bool {
	if in(name,
		"GIT_CONFIG", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS",
		"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM",
		"GIT_SSH_COMMAND", "GIT_SSH", "GIT_EXEC_PATH", "GH_CONFIG_DIR",
	) {
		return true
	}
	return strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")
}

func tokValues(toks []shellTok) []string {
	out := make([]string, len(toks))
	for i, t := range toks {
		out[i] = t.value
	}
	return out
}

func isDynamicSubcommand(t shellTok) bool {
	return t.hasShellExpansion || t.hasUnquotedGlob
}

func checkWatchedToken(t shellTok) string {
	if t.hasLocaleQuote {
		return parseFailReason("locale-translated quote in command position")
	}
	if isDynamicSubcommand(t) {
		return dynamicSubcommandReason
	}
	return ""
}

type unwrapResult struct {
	rest                  []shellTok
	assignments           [][2]string
	viaXargs              bool
	xargsReplaceStr       string
	sudoShell             bool
	sudoShellScript       string
	sudoShellHasProcSubst bool
	hasEnvSplit           bool
	envSplitStr           string
	envSplitRest          []shellTok
	denyReason            string
}

func isCoprocReservedWord(v string) bool {
	return in(v, "{", "}", "!", "if", "then", "elif", "else", "fi",
		"while", "until", "for", "select", "do", "done", "case", "esac",
		"time", "coproc", "function", "[[", "]]", "in", "(())")
}

func unwrapWrapperTokens(words []shellTok) unwrapResult {
	var res unwrapResult
	i, n := 0, len(words)
	for i < n {
		w := words[i]
		if !w.quoted && in(w.value, "{", "}", "!", "if", "then", "elif", "else", "fi", "while", "until", "do", "done") {
			i++
			continue
		}
		if !w.quoted && w.value == "function" {
			i++
			if i < n && (words[i].quoted || words[i].value != "{") {
				i++
			}
			continue
		}
		if !w.quoted && w.value == "coproc" {
			i++
			if i+1 < n && !words[i].quoted && !isCoprocReservedWord(words[i].value) &&
				!words[i+1].quoted && in(words[i+1].value, "{", "if", "while", "until", "for", "select", "case") {
				i++
			}
			continue
		}
		if assignmentRe.MatchString(w.value) {
			name, val, _ := strings.Cut(w.value, "=")
			if isForbiddenEnvVar(name) {
				res.denyReason = envInjectionReason(name)
				return res
			}
			res.assignments = append(res.assignments, [2]string{name, val})
			i++
			continue
		}
		if w.hasShellExpansion || w.hasLocaleQuote || (w.hasUnquotedGlob && w.value != "[" && w.value != "[[") {
			break
		}
		switch base := baseName(w.value); base {
		case "env":
			i++
		envLoop:
			for i < n {
				cur := words[i].value
				switch {
				case assignmentRe.MatchString(cur):
					name, _, _ := strings.Cut(cur, "=")
					if isForbiddenEnvVar(name) {
						res.denyReason = envInjectionReason(name)
						return res
					}
					i++
				case in(cur, "-u", "-C", "--unset", "--chdir", "-a", "--argv0"):
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				case in(cur, "-S", "--split-string"):
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					res.hasEnvSplit = true
					res.envSplitStr = words[i+1].value
					res.envSplitRest = words[i+2:]
					return res
				case strings.HasPrefix(cur, "--split-string="):
					res.hasEnvSplit = true
					res.envSplitStr = strings.SplitN(cur, "=", 2)[1]
					res.envSplitRest = words[i+1:]
					return res
				case strings.HasPrefix(cur, "-S") && len(cur) > 2:
					res.hasEnvSplit = true
					res.envSplitStr = cur[2:]
					res.envSplitRest = words[i+1:]
					return res
				case cur == "--":
					i++
					break envLoop
				case strings.HasPrefix(cur, "-"):
					i++
				default:
					break envLoop
				}
			}
		case "command":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				flag := words[i].value
				if flag == "--" {
					i++
					break
				}
				if strings.ContainsAny(flag, "vV") {
					return res
				}
				i++
			}
		case "builtin", "nohup":
			i++
			if i < n && words[i].value == "--" {
				i++
			}
		case "exec":
			i++
		execLoop:
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				switch {
				case cur == "--":
					i++
					break execLoop
				case cur == "-a":
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				case !strings.HasPrefix(cur, "--") && len(cur) > 1:
					cluster := cur[1:]
					for k, ch := range cluster {
						if ch == 'a' {
							if k == len(cluster)-1 {
								if i+1 >= n {
									res.denyReason = parseFailReason("malformed wrapper options")
									return res
								}
								i++
							}
							break
						}
					}
					i++
				default:
					i++
				}
			}
		case "time":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-f", "--format", "-o", "--output") {
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				} else {
					i++
				}
			}
		case "nice":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-n", "--adjustment") {
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				} else {
					i++
				}
			}
		case "timeout":
			i++
		timeoutLoop:
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				switch {
				case cur == "--":
					i++
					break timeoutLoop
				case in(cur, "-k", "-s", "--kill-after", "--signal"):
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				case !strings.HasPrefix(cur, "--") && len(cur) > 1:
					cluster := cur[1:]
					for k, ch := range cluster {
						if ch == 'k' || ch == 's' {
							if k == len(cluster)-1 {
								if i+1 >= n {
									res.denyReason = parseFailReason("malformed wrapper options")
									return res
								}
								i++
							}
							break
						}
					}
					i++
				default:
					i++
				}
			}
			if i >= n {
				res.denyReason = parseFailReason("malformed wrapper options")
				return res
			}
			i++
		case "sudo":
			i++
			shellMode := false
		sudoLoop:
			for i < n {
				cur := words[i].value
				switch {
				case cur == "--":
					i++
					break sudoLoop
				case assignmentRe.MatchString(cur):
					name, _, _ := strings.Cut(cur, "=")
					if isForbiddenEnvVar(name) {
						res.denyReason = envInjectionReason(name)
						return res
					}
					i++
				case in(cur, "-u", "-g", "-C", "-D", "-h", "-p", "-r", "-t", "-U", "-T", "-R",
					"--user", "--group", "--close-from", "--chdir", "--host", "--prompt",
					"--role", "--type", "--other-user", "--command-timeout", "--chroot"):
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				case strings.HasPrefix(cur, "--"):
					if cur == "--login" || cur == "--shell" {
						shellMode = true
					}
					i++
				case strings.HasPrefix(cur, "-") && len(cur) > 1:
					cluster := cur[1:]
					for k, ch := range cluster {
						if ch == 'i' || ch == 's' {
							shellMode = true
						}
						if strings.ContainsRune("ugCDhprtUTR", ch) {
							if k == len(cluster)-1 {
								if i+1 >= n {
									res.denyReason = parseFailReason("malformed wrapper options")
									return res
								}
								i++
							}
							break
						}
					}
					i++
				default:
					break sudoLoop
				}
			}
			if shellMode {
				res.sudoShell = true
				if i < n {
					res.sudoShellHasProcSubst = slices.ContainsFunc(words[i:], func(t shellTok) bool { return t.hasProcessSubst })
					res.sudoShellScript = strings.Join(tokValues(words[i:]), " ")
				}
				return res
			}
		case "doas":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-u", "-C", "-a") {
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				} else {
					i++
				}
			}
		case "setsid", "unbuffer":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				i++
			}
		case "stdbuf":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-i", "-o", "-e", "--input", "--output", "--error") {
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				} else {
					i++
				}
			}
		case "chroot":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				if in(cur, "--userspec", "--groups") {
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				} else {
					i++
				}
			}
			if i >= n {
				res.denyReason = parseFailReason("malformed wrapper options")
				return res
			}
			i++
		case "ionice":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-c", "--class", "-n", "--classdata", "-p", "-P", "-u") {
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				} else {
					i++
				}
			}
		case "taskset":
			i++
			hasList := false
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-c", "--cpu-list") {
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					hasList = true
					i += 2
				} else if strings.HasPrefix(cur, "--cpu-list=") || (strings.HasPrefix(cur, "-c") && len(cur) > 2) {
					hasList = true
					i++
				} else {
					i++
				}
			}
			if !hasList {
				if i >= n {
					res.denyReason = parseFailReason("malformed wrapper options")
					return res
				}
				i++
			}
		case "chrt":
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				if in(cur, "-T", "--sched-runtime", "-D", "--sched-deadline", "-P", "--sched-period") {
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				} else {
					i++
				}
			}
			if i >= n {
				res.denyReason = parseFailReason("malformed wrapper options")
				return res
			}
			i++
		case "xargs":
			res.viaXargs = true
			i++
			for i < n && strings.HasPrefix(words[i].value, "-") {
				cur := words[i].value
				if cur == "--" {
					i++
					break
				}
				switch {
				case cur == "-I":
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					res.xargsReplaceStr = words[i+1].value
					i += 2
				case strings.HasPrefix(cur, "-I") && len(cur) > 2:
					res.xargsReplaceStr = cur[2:]
					i++
				case cur == "-i" || cur == "--replace":
					res.xargsReplaceStr = "{}"
					i++
				case strings.HasPrefix(cur, "-i") && len(cur) > 2:
					res.xargsReplaceStr = cur[2:]
					i++
				case strings.HasPrefix(cur, "--replace="):
					rep := cur[len("--replace="):]
					if rep == "" {
						rep = "{}"
					}
					res.xargsReplaceStr = rep
					i++
				case in(cur, "-n", "-L", "-P", "-d", "-a", "-s", "-E",
					"--max-args", "--max-lines", "--max-procs", "--delimiter",
					"--arg-file", "--max-chars", "--eof"):
					if i+1 >= n {
						res.denyReason = parseFailReason("malformed wrapper options")
						return res
					}
					i += 2
				default:
					i++
				}
			}
		default:
			res.rest = words[i:]
			return res
		}
	}
	res.rest = words[i:]
	return res
}

// shellCtx is what one command's checks share; the cwd flags follow cd.
type shellCtx struct {
	env                                    *Env
	boundary                               []string
	roots                                  []string
	models                                 map[string]bool
	sorted                                 []string
	modelErr                               error
	cwd                                    string
	cwdInSpec, cwdInStatements, cwdInNayut bool
	vars                                   map[string]string
}

func isVarNameChar(c byte, first bool) bool {
	if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' {
		return true
	}
	return !first && c >= '0' && c <= '9'
}

func isValidVarName(s string) bool {
	if s == "" || !isVarNameChar(s[0], true) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isVarNameChar(s[i], false) {
			return false
		}
	}
	return true
}

func (c *shellCtx) expandVars(s string) string {
	if len(c.vars) == 0 || !strings.ContainsRune(s, '$') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '$' && i+1 < len(s) {
			if s[i+1] == '{' {
				if closeRel := strings.IndexByte(s[i+2:], '}'); closeRel > 0 {
					name := s[i+2 : i+2+closeRel]
					if isValidVarName(name) {
						if val, ok := c.vars[name]; ok {
							b.WriteString(val)
							i = i + 2 + closeRel + 1
							continue
						}
					}
				}
			} else if isVarNameChar(s[i+1], true) {
				end := i + 2
				for end < len(s) && isVarNameChar(s[end], false) {
					end++
				}
				name := s[i+1 : end]
				if val, ok := c.vars[name]; ok {
					b.WriteString(val)
					i = end
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func (c *shellCtx) resolveCwdDir(base, target string) string {
	t := strings.ReplaceAll(target, `\`, "/")
	switch {
	case strings.HasPrefix(t, "/"):
		return normpath(t)
	case strings.HasPrefix(t, "~"):
		if exp, ok := c.env.expandHomeTilde(t); ok {
			return normpath(exp)
		}
		return ""
	case strings.HasPrefix(t, "$"):
		return normpath(t)
	case base != "":
		return normpath(joinPath(base, t))
	default:
		return normpath(t)
	}
}

func (c *shellCtx) updateCwd(target string) {
	c.cwd = c.resolveCwdDir(c.cwd, target)
}

func (c *shellCtx) withCwd(baseCwd string) *shellCtx {
	if baseCwd == "" || baseCwd == c.cwd {
		return c
	}
	sub := *c
	normBase := strings.TrimRight(strings.ReplaceAll(baseCwd, `\`, "/"), "/")
	sub.cwd = normpath(strings.ReplaceAll(baseCwd, `\`, "/"))
	sub.cwdInSpec = strings.HasSuffix(normBase, "/spec") || normBase == "spec"
	sub.cwdInStatements = cwdStatementsRe.MatchString(normBase) || cdStatementsRe.MatchString(normBase)
	sub.cwdInNayut = strings.HasSuffix(normBase, "/spec/Nayutar") || normBase == "spec/Nayutar"
	return &sub
}

var protectedAncestorDirs = []string{
	"spec", "spec/Nayutar", "internal", "cmd", "scripts", ".claude", ".codex", ".agents", "core",
}

func (c *shellCtx) checkProtectedDirToken(raw string) string {
	if hit := c.checkProtectedDirTokenCore(raw); hit != "" {
		return hit
	}
	if len(c.vars) > 0 && strings.ContainsRune(raw, '$') {
		if expanded := c.expandVars(raw); expanded != raw {
			return c.checkProtectedDirTokenCore(expanded)
		}
	}
	return ""
}

func (c *shellCtx) checkProtectedDirTokenAt(raw, baseCwd string) string {
	return c.withCwd(baseCwd).checkProtectedDirToken(raw)
}

func (c *shellCtx) checkProtectedDirTokenCore(raw string) string {
	tok := strings.TrimFunc(raw, pySpace)
	if tok == "" || tok == "/dev/null" || tok == "-" {
		return ""
	}
	effCwd := c.cwd
	if effCwd == "" {
		effCwd = c.env.Cwd
	}
	switch {
	case tok == "$PWD" || tok == "${PWD}":
		tok = effCwd
	case strings.HasPrefix(tok, "$PWD/"):
		tok = joinPath(effCwd, tok[len("$PWD/"):])
	case strings.HasPrefix(tok, "${PWD}/"):
		tok = joinPath(effCwd, tok[len("${PWD}/"):])
	}
	if hit := c.checkProtectedTokenCore(tok); hit != "" {
		return hit
	}
	if strings.Contains(tok, "$") {
		norm := strings.ReplaceAll(tok, `\`, "/")
		for strings.HasPrefix(norm, "./") {
			norm = norm[2:]
		}
		if norm != "/" {
			norm = strings.TrimRight(norm, "/")
		}
		for _, anc := range protectedAncestorDirs {
			if norm == anc || strings.HasSuffix(norm, "/"+anc) {
				return anc + "/ (contains protected paths)"
			}
		}
		return ""
	}
	lexical := c.lexicalAbs(tok)
	cands := []string{lexical}
	if resolved, err := c.env.realpath(lexical); err == nil {
		cands = append(cands, resolved)
	}
	for _, cand := range cands {
		for _, bRoot := range c.boundary {
			if inside(bRoot, cand) {
				return fmt.Sprintf("the kisage trust boundary (%s)", bRoot)
			}
		}
		for _, root := range c.roots {
			if inside(root, cand) {
				return fmt.Sprintf("repository root (%s)", root)
			}
			if inside(cand, root) {
				rel := strings.TrimPrefix(strings.TrimPrefix(cand, root), "/")
				if in(rel, protectedAncestorDirs...) {
					return rel + "/ (contains protected paths)"
				}
				for _, modelRel := range c.sorted {
					if strings.HasPrefix(modelRel, rel+"/") {
						return rel + "/ (contains protected paths)"
					}
				}
			}
		}
	}
	return ""
}

func (c *shellCtx) checkGitPathspec(ps, gitCwd string) string {
	tok := c.expandVars(ps)
	if tok == "" {
		return ""
	}
	effCwd := gitCwd
	if effCwd == "" {
		effCwd = c.cwd
	}
	if effCwd == "" {
		effCwd = c.env.Cwd
	}
	gitRoot := effCwd
	if r, ok := c.env.gitToplevel(effCwd); ok {
		gitRoot = r
	} else if len(c.roots) > 0 {
		gitRoot = c.roots[0]
	}
	literal := false
	base := effCwd
	if strings.HasPrefix(tok, ":") {
		if tok == ":" || tok == ":/" {
			return ":/ (repository root)"
		}
		if strings.HasPrefix(tok, ":/") {
			rest := tok[2:]
			if rest == "" || rest == "." {
				return ":/ (repository root)"
			}
			base = gitRoot
			tok = rest
		} else if strings.HasPrefix(tok, ":(") {
			closeIdx := strings.IndexByte(tok, ')')
			if closeIdx < 0 {
				return fmt.Sprintf("git magic pathspec (%s)", tok)
			}
			magic := tok[2:closeIdx]
			rest := tok[closeIdx+1:]
			isTop := false
			for _, m := range strings.Split(magic, ",") {
				switch m {
				case "top":
					isTop = true
				case "literal":
					literal = true
				case "glob", "":
				default:
					return fmt.Sprintf("git magic pathspec (%s)", tok)
				}
			}
			if isTop {
				if rest == "" || rest == "." {
					return fmt.Sprintf("%s (repository root)", tok)
				}
				base = gitRoot
			}
			tok = rest
		} else {
			return fmt.Sprintf("git magic pathspec (%s)", tok)
		}
	}
	if !literal {
		if globIdx := strings.IndexAny(tok, "*?["); globIdx >= 0 {
			prefix := tok[:globIdx]
			dir := "."
			if slash := strings.LastIndexByte(prefix, '/'); slash >= 0 {
				dir = prefix[:slash]
				if dir == "" {
					dir = "/"
				}
			}
			if hit := c.checkProtectedDirTokenAt(dir, base); hit != "" {
				return hit
			}
		}
	}
	return c.checkProtectedDirTokenAt(tok, base)
}

func (c *shellCtx) lexicalAbs(tok string) string {
	p, _ := c.env.expandHomeTilde(tok)
	if !strings.HasPrefix(p, "/") {
		base := c.env.Cwd
		if c.cwd != "" && !strings.Contains(c.cwd, "$") {
			base = c.cwd
		}
		p = joinPath(base, p)
	}
	return normpath(p)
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
	if hit := c.checkProtectedTokenCore(raw); hit != "" {
		return hit
	}
	if len(c.vars) > 0 && strings.ContainsRune(raw, '$') {
		if expanded := c.expandVars(raw); expanded != raw {
			return c.checkProtectedTokenCore(expanded)
		}
	}
	return ""
}

func (c *shellCtx) checkProtectedTokenCore(raw string) string {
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
	if hit := matchTrustRootToken(norm); hit != "" {
		return hit
	}
	if c.cwd != "" && !strings.HasPrefix(norm, "/") && !strings.HasPrefix(norm, "~") &&
		(!strings.HasPrefix(norm, "$") || !strings.Contains(norm, "/")) {
		vpath := normpath(joinPath(c.cwd, norm))
		if hit := matchTrustRootToken(vpath); hit != "" {
			return hit
		}
	}
	if _, ok := c.env.expandHomeTilde(tok); !ok {
		return fmt.Sprintf("unresolvable tilde path (%s)", tok)
	}
	if strings.Contains(tok, "$") {
		return ""
	}
	lexical := c.lexicalAbs(tok)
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
		for _, root := range c.roots {
			if cand != root && inside(cand, root) {
				rel := strings.TrimPrefix(strings.TrimPrefix(cand, root), "/")
				if isProtectedTrustRootRel(rel) {
					return rel
				}
			}
		}
	}
	return ""
}

func (c *shellCtx) textMentionsProtectedPath(text string) string {
	if hit := c.textMentionsProtectedPathCore(text); hit != "" {
		return hit
	}
	if len(c.vars) > 0 && strings.ContainsRune(text, '$') {
		if expanded := c.expandVars(text); expanded != text {
			return c.textMentionsProtectedPathCore(expanded)
		}
	}
	return ""
}

func (c *shellCtx) textMentionsProtectedPathCore(text string) string {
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
	if hit := matchTrustRootText(text, c.cwd); hit != "" {
		return hit
	}
	for _, root := range c.boundary {
		if root != "" && strings.Contains(text, root) {
			return fmt.Sprintf("the kisage trust boundary (%s)", root)
		}
	}
	return ""
}

func isFalsy(v string) bool {
	return in(asciiToLower(strings.TrimFunc(v, pySpace)), "false", "0", "no", "off")
}

func checkGitConfigKV(key, val string, hasVal, keyHasExpansion bool) string {
	if keyHasExpansion {
		return gitConfigInjectionReason
	}
	k := asciiToLower(strings.TrimFunc(key, pySpace))
	if k == "core.hookspath" || (hasVal && in(k, "commit.gpgsign", "tag.gpgsign") && isFalsy(val)) {
		return hookBypassReason
	}
	if strings.HasPrefix(k, "alias.") ||
		k == "include.path" ||
		(strings.HasPrefix(k, "includeif.") && strings.HasSuffix(k, ".path")) ||
		in(k, "core.sshcommand", "core.fsmonitor", "diff.external") {
		return gitConfigInjectionReason
	}
	if hasVal && strings.HasPrefix(strings.TrimLeftFunc(val, pySpace), "!") {
		return gitConfigInjectionReason
	}
	return ""
}

func checkGitConfigEnvKV(kv string, keyHasExpansion bool) string {
	key, _, _ := strings.Cut(kv, "=")
	if keyHasExpansion {
		return gitConfigInjectionReason
	}
	k := asciiToLower(strings.TrimFunc(key, pySpace))
	if k == "core.hookspath" || in(k, "commit.gpgsign", "tag.gpgsign") {
		return hookBypassReason
	}
	if strings.HasPrefix(k, "alias.") ||
		k == "include.path" ||
		(strings.HasPrefix(k, "includeif.") && strings.HasSuffix(k, ".path")) ||
		in(k, "core.sshcommand", "core.fsmonitor", "diff.external") {
		return gitConfigInjectionReason
	}
	return ""
}

var (
	gitGlobalArgFlags   = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--config-env", "--super-prefix"}
	gitCommitLongFlags  = []string{"--message", "--file", "--reuse-message", "--reedit-message", "--fixup", "--squash", "--author", "--date", "--template", "--cleanup", "--pathspec-from-file", "--trailer"}
	gitConfigArgFlags   = []string{"-f", "--file", "--blob", "--type", "--default", "--comment", "--value", "--ref"}
	gitSubtreeArgFlags  = []string{"-P", "--prefix", "-m", "--message", "--annotate", "-b", "--branch", "--onto"}
	gitMergeArgFlags    = []string{"-m", "-F", "--file", "-s", "--strategy", "-X", "--strategy-option", "--cleanup", "--into-name"}
	ghSubArgFlags       = []string{"-R", "--repo", "--hostname", "-q", "--jq", "-t", "--template"}
	ghApiArgFlags       = []string{"-H", "--header", "-q", "--jq", "-t", "--template", "-p", "--preview", "--hostname", "--cache", "-R", "--repo"}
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

func positionalTokensWithFlags(args []shellTok, argFlags []string) []shellTok {
	var out []shellTok
	afterDD := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if afterDD {
			out = append(out, tok)
			continue
		}
		if tok.value == "--" {
			afterDD = true
			continue
		}
		if slices.Contains(argFlags, tok.value) && i+1 < len(args) {
			i++
			continue
		}
		if strings.HasPrefix(tok.value, "-") {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func checkGitInvocation(c *shellCtx, args []shellTok) string {
	gitCwd := c.cwd
	i, n := 0, len(args)
scan:
	for i < n {
		tok := args[i]
		v := tok.value
		switch {
		case v == "--":
			i++
			break scan
		case strings.HasPrefix(v, "-") && tok.hasUnquotedBrace:
			return gitConfigInjectionReason
		case v == "-C" && i+1 < n:
			gitCwd = c.resolveCwdDir(gitCwd, c.expandVars(args[i+1].value))
			i += 2
		case strings.HasPrefix(v, "-C") && len(v) > 2:
			gitCwd = c.resolveCwdDir(gitCwd, c.expandVars(v[2:]))
			i++
		case v == "--work-tree" && i+1 < n:
			gitCwd = c.resolveCwdDir(c.cwd, c.expandVars(args[i+1].value))
			i += 2
		case strings.HasPrefix(v, "--work-tree="):
			gitCwd = c.resolveCwdDir(c.cwd, c.expandVars(v[len("--work-tree="):]))
			i++
		case v == "-c" && i+1 < n:
			kvTok := args[i+1]
			key, val, hasVal := strings.Cut(kvTok.value, "=")
			if reason := checkGitConfigKV(key, val, hasVal, kvTok.expansionBeforeEq || kvTok.hasUnquotedBrace); reason != "" {
				return reason
			}
			i += 2
		case strings.HasPrefix(v, "-c") && len(v) > 2:
			key, val, hasVal := strings.Cut(v[2:], "=")
			if reason := checkGitConfigKV(key, val, hasVal, tok.expansionBeforeEq || tok.hasUnquotedBrace); reason != "" {
				return reason
			}
			i++
		case v == "--config-env" && i+1 < n:
			kvTok := args[i+1]
			if reason := checkGitConfigEnvKV(kvTok.value, kvTok.expansionBeforeEq || kvTok.hasUnquotedBrace); reason != "" {
				return reason
			}
			i += 2
		case strings.HasPrefix(v, "--config-env="):
			kv := v[len("--config-env="):]
			key, _, _ := strings.Cut(kv, "=")
			keyExp := (tok.hasShellExpansion && strings.ContainsAny(key, "$`")) || tok.hasUnquotedBrace
			if reason := checkGitConfigEnvKV(kv, keyExp); reason != "" {
				return reason
			}
			i++
		case v == "--exec-path" || strings.HasPrefix(v, "--exec-path="):
			return gitConfigInjectionReason
		case slices.Contains(gitGlobalArgFlags, v) && i+1 < n:
			i += 2
		case strings.HasPrefix(v, "-"):
			i++
		default:
			break scan
		}
	}
	if i >= n {
		return ""
	}
	subTok := args[i]
	if reason := checkWatchedToken(subTok); reason != "" {
		return reason
	}
	sub, rest := asciiToLower(subTok.value), args[i+1:]
	switch sub {
	case "push", "send-pack", "http-push":
		return denyPushReason
	case "remote":
		if pos := positionalTokensWithFlags(rest, nil); len(pos) > 0 {
			if reason := checkWatchedToken(pos[0]); reason != "" {
				return reason
			}
			if in(asciiToLower(pos[0].value), "add", "set-url", "update") {
				return denyPushReason
			}
		}
	case "subtree":
		if pos := positionalTokensWithFlags(rest, gitSubtreeArgFlags); len(pos) > 0 {
			if reason := checkWatchedToken(pos[0]); reason != "" {
				return reason
			}
			if asciiToLower(pos[0].value) == "push" {
				return denyPushReason
			}
		}
	case "fetch":
		if slices.ContainsFunc(rest, func(t shellTok) bool { return strings.Contains(asciiToLower(t.value), "push") }) {
			return denyPushReason
		}
	case "config":
		isReadOnly := false
		seenSet := false
		afterDD := false
		var pos []shellTok
		for j := 0; j < len(rest); j++ {
			tok := rest[j]
			v := tok.value
			if afterDD {
				pos = append(pos, tok)
				continue
			}
			if v == "--" {
				afterDD = true
				continue
			}
			if len(pos) == 0 {
				if strings.HasPrefix(v, "-") {
					if tok.hasUnquotedBrace {
						return gitConfigInjectionReason
					}
					if !seenSet && in(v, "--get", "--get-all", "--get-regexp", "--get-urlmatch", "--list", "-l") {
						isReadOnly = true
						continue
					}
					if slices.Contains(gitConfigArgFlags, v) && j+1 < len(rest) {
						j++
					}
					continue
				}
				if !seenSet && in(asciiToLower(v), "get", "list") {
					return ""
				}
				if !seenSet && asciiToLower(v) == "set" {
					seenSet = true
					continue
				}
			}
			pos = append(pos, tok)
		}
		if isReadOnly {
			return ""
		}
		if len(pos) < 2 {
			return ""
		}
		if reason := checkGitConfigKV(pos[0].value, pos[1].value, true, pos[0].hasShellExpansion || pos[0].hasUnquotedBrace); reason != "" {
			return reason
		}
	case "commit":
		for j := 0; j < len(rest); j++ {
			tok := rest[j].value
			switch {
			case tok == "--":
				return ""
			case strings.HasPrefix(tok, "-") && rest[j].hasUnquotedBrace:
				return hookBypassReason
			case tok == "--no-verify" || tok == "--no-gpg-sign":
				return hookBypassReason
			case strings.HasPrefix(tok, "--gpg-sign=") && isFalsy(tok[len("--gpg-sign="):]):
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
						if k == len(cluster)-1 && ch != 'S' && ch != 'u' {
							j++
						}
						break
					}
				}
			}
		}
	case "merge":
		for j := 0; j < len(rest); j++ {
			tok := rest[j].value
			switch {
			case tok == "--":
				return ""
			case strings.HasPrefix(tok, "-") && rest[j].hasUnquotedBrace:
				return hookBypassReason
			case tok == "--no-verify":
				return hookBypassReason
			case slices.Contains(gitMergeArgFlags, tok):
				j++
			}
		}
	case "apply":
		hasReadOnly := false
		hasApply := false
		for j := 0; j < len(rest); j++ {
			v := rest[j].value
			if v == "--" {
				break
			}
			if strings.HasPrefix(v, "-") && rest[j].hasUnquotedBrace {
				return patchApplyReason
			}
			switch {
			case in(v, "-p", "-C", "--directory", "--include", "--exclude", "--whitespace", "--build-fake-ancestor") && j+1 < len(rest):
				j++
			case in(v, "--check", "--stat", "--numstat", "--summary"):
				hasReadOnly = true
			case v == "--apply":
				hasApply = true
			}
		}
		if !hasReadOnly || hasApply {
			return patchApplyReason
		}
	case "am":
		hasReadOnly := false
		hasMutating := false
		afterDD := false
		posCount := 0
		for j := 0; j < len(rest); j++ {
			v := rest[j].value
			if afterDD {
				posCount++
				continue
			}
			if v == "--" {
				afterDD = true
				continue
			}
			if strings.HasPrefix(v, "-") && rest[j].hasUnquotedBrace {
				return patchApplyReason
			}
			switch {
			case v == "-h" || v == "--help":
				return ""
			case v == "--show-current-patch" || strings.HasPrefix(v, "--show-current-patch="):
				hasReadOnly = true
			case strings.HasPrefix(v, "-"):
				hasMutating = true
			default:
				posCount++
			}
		}
		if !hasReadOnly || hasMutating || posCount > 0 {
			return patchApplyReason
		}
	case "checkout":
		var prePos, afterDD []string
		seenDD := false
		hasForce, hasPatch, hasDetach, hasOursTheirs := false, false, false, false
		for j := 0; j < len(rest); j++ {
			v := rest[j].value
			if seenDD {
				afterDD = append(afterDD, v)
				continue
			}
			if v == "--" {
				seenDD = true
				continue
			}
			if strings.HasPrefix(v, "-") && rest[j].hasUnquotedBrace {
				return gitWorktreeRewriteReason
			}
			switch {
			case v == "-h" || v == "--help":
				return ""
			case v == "--pathspec-from-file" || strings.HasPrefix(v, "--pathspec-from-file="):
				return gitWorktreeRewriteReason
			case in(v, "-b", "-B", "--orphan"):
				if j+1 < len(rest) {
					j++
				}
			case strings.HasPrefix(v, "--orphan="):
			case in(v, "--conflict", "-U", "--unified", "--inter-hunk-context") && j+1 < len(rest):
				j++
			case v == "-f" || v == "--force":
				hasForce = true
			case v == "-p" || v == "--patch":
				hasPatch = true
			case v == "-d" || v == "--detach":
				hasDetach = true
			case v == "--ours" || v == "--theirs" || v == "-2" || v == "-3":
				hasOursTheirs = true
			case strings.HasPrefix(v, "--"):
			case strings.HasPrefix(v, "-") && len(v) > 1:
				cluster := v[1:]
				for k, ch := range cluster {
					switch ch {
					case 'b', 'B':
						if k == len(cluster)-1 && j+1 < len(rest) {
							j++
						}
						goto nextCheckoutTok
					case 'U':
						if k == len(cluster)-1 && j+1 < len(rest) {
							j++
						}
						goto nextCheckoutTok
					case 'f':
						hasForce = true
					case 'p':
						hasPatch = true
					case 'd':
						hasDetach = true
					case '2', '3':
						hasOursTheirs = true
					}
				}
			default:
				prePos = append(prePos, v)
			}
		nextCheckoutTok:
		}
		if seenDD {
			if len(afterDD) == 0 {
				if len(prePos) > 0 || hasPatch || hasForce || hasDetach {
					return gitWorktreeRewriteReason
				}
				return ""
			}
			for _, ps := range afterDD {
				if hit := c.checkGitPathspec(ps, gitCwd); hit != "" {
					return protectedMutationReason(hit)
				}
			}
			return ""
		}
		if hasForce || hasPatch || hasDetach || hasOursTheirs {
			return gitWorktreeRewriteReason
		}
		if len(prePos) == 0 {
			return ""
		}
		if len(prePos) == 1 {
			target := c.expandVars(prePos[0])
			if target == "-" {
				return ""
			}
			if hit := c.checkGitPathspec(target, gitCwd); hit != "" {
				return protectedMutationReason(hit)
			}
			if isGitRevExpr(target) {
				return gitWorktreeRewriteReason
			}
			return ""
		}
		return gitWorktreeRewriteReason
	case "switch":
		var prePos []string
		afterDD := false
		createBranch, hasForce, hasDetach := false, false, false
		for j := 0; j < len(rest); j++ {
			v := rest[j].value
			if afterDD {
				prePos = append(prePos, v)
				continue
			}
			if v == "--" {
				afterDD = true
				continue
			}
			if strings.HasPrefix(v, "-") && rest[j].hasUnquotedBrace {
				return gitWorktreeRewriteReason
			}
			switch {
			case v == "-h" || v == "--help":
				return ""
			case in(v, "-c", "-C", "--create", "--force-create", "--orphan"):
				createBranch = true
				if j+1 < len(rest) {
					j++
				}
			case strings.HasPrefix(v, "--create=") || strings.HasPrefix(v, "--force-create=") || strings.HasPrefix(v, "--orphan="):
				createBranch = true
			case v == "--conflict" && j+1 < len(rest):
				j++
			case v == "-f" || v == "--force" || v == "--discard-changes":
				hasForce = true
			case v == "-d" || v == "--detach":
				hasDetach = true
			case strings.HasPrefix(v, "--"):
			case strings.HasPrefix(v, "-") && len(v) > 1:
				cluster := v[1:]
				for k, ch := range cluster {
					switch ch {
					case 'c', 'C':
						createBranch = true
						if k == len(cluster)-1 && j+1 < len(rest) {
							j++
						}
						goto nextSwitchTok
					case 'f':
						hasForce = true
					case 'd':
						hasDetach = true
					}
				}
			default:
				prePos = append(prePos, v)
			}
		nextSwitchTok:
		}
		if hasForce || hasDetach {
			return gitWorktreeRewriteReason
		}
		if createBranch && len(prePos) == 0 {
			return ""
		}
		if len(prePos) == 1 {
			target := c.expandVars(prePos[0])
			if target == "-" || !isGitRevExpr(target) {
				return ""
			}
		}
		return gitWorktreeRewriteReason
	case "restore":
		var pathspecs []string
		seenDD := false
		hasPatch := false
		hasSource := false
		for j := 0; j < len(rest); j++ {
			v := rest[j].value
			if seenDD {
				pathspecs = append(pathspecs, v)
				continue
			}
			if v == "--" {
				seenDD = true
				continue
			}
			if strings.HasPrefix(v, "-") && rest[j].hasUnquotedBrace {
				return gitWorktreeRewriteReason
			}
			switch {
			case v == "-h" || v == "--help":
				return ""
			case v == "--pathspec-from-file" || strings.HasPrefix(v, "--pathspec-from-file="):
				return gitWorktreeRewriteReason
			case in(v, "-s", "--source") && j+1 < len(rest):
				hasSource = true
				j++
			case v == "-s" || v == "--source" || strings.HasPrefix(v, "--source="):
				hasSource = true
			case in(v, "--conflict", "-U", "--unified", "--inter-hunk-context") && j+1 < len(rest):
				j++
			case v == "-p" || v == "--patch":
				hasPatch = true
			case strings.HasPrefix(v, "--"):
			case strings.HasPrefix(v, "-") && len(v) > 1:
				cluster := v[1:]
				for k, ch := range cluster {
					if ch == 's' {
						hasSource = true
						if k == len(cluster)-1 && j+1 < len(rest) {
							j++
						}
						break
					}
					if ch == 'U' {
						if k == len(cluster)-1 && j+1 < len(rest) {
							j++
						}
						break
					}
					if ch == 'p' {
						hasPatch = true
					}
				}
			default:
				pathspecs = append(pathspecs, v)
			}
		}
		if len(pathspecs) == 0 {
			if hasPatch || hasSource {
				return gitWorktreeRewriteReason
			}
			return ""
		}
		for _, ps := range pathspecs {
			if hit := c.checkGitPathspec(ps, gitCwd); hit != "" {
				return protectedMutationReason(hit)
			}
		}
		return ""
	case "reset":
		var prePos, afterDD []string
		seenDD := false
		hasPatch := false
		for j := 0; j < len(rest); j++ {
			v := rest[j].value
			if seenDD {
				afterDD = append(afterDD, v)
				continue
			}
			if v == "--" {
				seenDD = true
				continue
			}
			if strings.HasPrefix(v, "-") && rest[j].hasUnquotedBrace {
				return gitWorktreeRewriteReason
			}
			switch {
			case v == "-h" || v == "--help":
				return ""
			case v == "--pathspec-from-file" || strings.HasPrefix(v, "--pathspec-from-file="):
				return gitWorktreeRewriteReason
			case v == "--hard" || v == "--merge" || v == "--keep":
				return gitWorktreeRewriteReason
			case in(v, "-U", "--unified", "--inter-hunk-context") && j+1 < len(rest):
				j++
			case v == "-p" || v == "--patch":
				hasPatch = true
			case strings.HasPrefix(v, "--"):
			case strings.HasPrefix(v, "-") && len(v) > 1:
				cluster := v[1:]
				for k, ch := range cluster {
					if ch == 'U' {
						if k == len(cluster)-1 && j+1 < len(rest) {
							j++
						}
						break
					}
					if ch == 'p' {
						hasPatch = true
					}
				}
			default:
				prePos = append(prePos, v)
			}
		}
		if seenDD {
			for _, ps := range afterDD {
				if hit := c.checkGitPathspec(ps, gitCwd); hit != "" {
					return protectedMutationReason(hit)
				}
			}
			return ""
		}
		if hasPatch && len(prePos) <= 1 {
			return gitWorktreeRewriteReason
		}
		for _, ps := range prePos {
			if hit := c.checkGitPathspec(ps, gitCwd); hit != "" {
				return protectedMutationReason(hit)
			}
		}
		return ""
	}
	return ""
}

func isGitRevExpr(s string) bool {
	return strings.ContainsAny(s, "~^:") || strings.Contains(s, "..") || strings.Contains(s, "@{")
}

func isReadOnlyGraphQL(q string) bool {
	var clean strings.Builder
	i, n := 0, len(q)
	for i < n {
		if q[i] == '#' {
			for i < n && q[i] != '\n' {
				i++
			}
			continue
		}
		clean.WriteByte(q[i])
		i++
	}
	body := strings.TrimFunc(clean.String(), pySpace)
	if !graphqlQueryStartRe.MatchString(body) {
		return false
	}
	return !graphqlMutationRe.MatchString(body)
}

func checkGhApiInvocation(rest []shellTok) string {
	type apiField struct {
		kv                string
		hasShellExpansion bool
	}
	var (
		methods  []shellTok
		fields   []apiField
		hasInput bool
		hasField bool
		endpoint string
		afterDD  bool
	)
	for j := 0; j < len(rest); j++ {
		tok := rest[j]
		v := tok.value
		if afterDD {
			if endpoint == "" {
				endpoint = v
			}
			continue
		}
		switch {
		case v == "--":
			afterDD = true
		case strings.HasPrefix(v, "-") && tok.hasUnquotedBrace:
			return ghApiMutationReason
		case v == "-X" || v == "--method":
			if j+1 >= len(rest) {
				return ghApiMutationReason
			}
			methods = append(methods, rest[j+1])
			j++
		case strings.HasPrefix(v, "--method="):
			methods = append(methods, shellTok{value: v[len("--method="):], hasShellExpansion: tok.hasShellExpansion})
		case v == "--input":
			hasInput = true
			j++
		case strings.HasPrefix(v, "--input="):
			hasInput = true
		case in(v, "-f", "--raw-field", "-F", "--field"):
			hasField = true
			if j+1 >= len(rest) {
				return ghApiMutationReason
			}
			fields = append(fields, apiField{kv: rest[j+1].value, hasShellExpansion: rest[j+1].hasShellExpansion})
			j++
		case strings.HasPrefix(v, "--raw-field="):
			hasField = true
			fields = append(fields, apiField{kv: v[len("--raw-field="):], hasShellExpansion: tok.hasShellExpansion})
		case strings.HasPrefix(v, "--field="):
			hasField = true
			fields = append(fields, apiField{kv: v[len("--field="):], hasShellExpansion: tok.hasShellExpansion})
		case slices.Contains(ghApiArgFlags, v):
			j++
		case strings.HasPrefix(v, "--"):
		case strings.HasPrefix(v, "-") && len(v) > 1:
			cluster := v[1:]
			for k, ch := range cluster {
				switch {
				case ch == 'X':
					if k < len(cluster)-1 {
						methods = append(methods, shellTok{value: cluster[k+1:], hasShellExpansion: tok.hasShellExpansion})
					} else {
						if j+1 >= len(rest) {
							return ghApiMutationReason
						}
						methods = append(methods, rest[j+1])
						j++
					}
					goto nextGhApiTok
				case ch == 'f' || ch == 'F':
					hasField = true
					if k < len(cluster)-1 {
						fields = append(fields, apiField{kv: cluster[k+1:], hasShellExpansion: tok.hasShellExpansion})
					} else {
						if j+1 >= len(rest) {
							return ghApiMutationReason
						}
						fields = append(fields, apiField{kv: rest[j+1].value, hasShellExpansion: rest[j+1].hasShellExpansion})
						j++
					}
					goto nextGhApiTok
				case strings.ContainsRune("HqtpR", ch):
					if k == len(cluster)-1 {
						j++
					}
					goto nextGhApiTok
				}
			}
		default:
			if endpoint == "" {
				endpoint = v
			}
		}
	nextGhApiTok:
	}
	normEP := endpoint
	if idx := strings.IndexAny(normEP, "?#"); idx >= 0 {
		normEP = normEP[:idx]
	}
	normEP = asciiToLower(strings.TrimRight(normEP, "/"))
	isGraphQL := normEP == "graphql" || strings.HasSuffix(normEP, "/graphql")
	if isGraphQL {
		for _, m := range methods {
			if m.hasShellExpansion || asciiToLower(strings.TrimFunc(m.value, pySpace)) != "post" {
				return ghApiMutationReason
			}
		}
		if hasInput {
			return ghApiMutationReason
		}
		foundQuery := false
		for _, f := range fields {
			k, val, ok := strings.Cut(f.kv, "=")
			if !ok || k != "query" {
				continue
			}
			foundQuery = true
			if f.hasShellExpansion || strings.HasPrefix(val, "@") || !isReadOnlyGraphQL(val) {
				return ghApiMutationReason
			}
		}
		if !foundQuery {
			return ghApiMutationReason
		}
		return ""
	}
	for _, m := range methods {
		if m.hasShellExpansion || !in(asciiToLower(strings.TrimFunc(m.value, pySpace)), "get", "head") {
			return ghApiMutationReason
		}
	}
	if hasInput {
		return ghApiMutationReason
	}
	if hasField && len(methods) == 0 {
		return ghApiMutationReason
	}
	return ""
}

func checkGhInvocation(args []shellTok) string {
	i, n := 0, len(args)
	for i < n {
		v := args[i].value
		if strings.HasPrefix(v, "-") && args[i].hasUnquotedBrace {
			return dynamicSubcommandReason
		}
		if in(v, "-R", "--repo", "--hostname") && i+1 < n {
			i += 2
		} else if strings.HasPrefix(v, "-") {
			i++
		} else {
			break
		}
	}
	if i >= n {
		return ""
	}
	subTok := args[i]
	if reason := checkWatchedToken(subTok); reason != "" {
		return reason
	}
	sub, rest := asciiToLower(subTok.value), args[i+1:]
	if sub == "api" {
		return checkGhApiInvocation(rest)
	}
	pos := positionalTokensWithFlags(rest, ghSubArgFlags)
	action := ""
	if len(pos) > 0 {
		if in(sub, "pr", "workflow", "run", "release", "repo", "alias", "extension", "ext") {
			if reason := checkWatchedToken(pos[0]); reason != "" {
				return reason
			}
		}
		action = asciiToLower(pos[0].value)
	}
	if (sub == "repo" && action == "sync") || (sub == "release" && in(action, "upload", "create")) ||
		(sub == "pr" && in(action, "create", "merge")) || (sub == "workflow" && action == "run") ||
		(sub == "run" && in(action, "rerun", "cancel")) {
		return denyPushReason
	}
	if (sub == "alias" && in(action, "set", "import")) ||
		(in(sub, "extension", "ext") && in(action, "install", "exec", "upgrade", "create")) {
		return ghAliasExtReason
	}
	return ""
}

func lakeSubcommandToken(args []shellTok) (shellTok, bool) {
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i].value, "-") {
			return args[i], true
		}
		if slices.Contains(lakeArgOptions, args[i].value) {
			i++
		}
	}
	return shellTok{}, false
}

func lakeHasUpdateOption(args []shellTok) bool {
	afterSubcommand := false
	for i := 0; i < len(args); i++ {
		tok := args[i].value
		switch {
		case tok == "--":
			return false
		case strings.HasPrefix(tok, "-"):
			if tok == "--update" || tok == "-U" || args[i].hasUnquotedBrace {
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

func checkLakeOrComparator(base string, args []shellTok) string {
	argVals := tokValues(args)
	if base == "lake" {
		if subTok, ok := lakeSubcommandToken(args); ok {
			if reason := checkWatchedToken(subTok); reason != "" {
				return reason
			}
			if in(subTok.value, "update", "upgrade") {
				return lakeUpdateReason
			}
		}
		if lakeHasUpdateOption(args) {
			return lakeUpdateReason
		}
	}
	noSandbox := slices.ContainsFunc(args, func(t shellTok) bool {
		return t.value == "--inadvisably-no-sandbox" || strings.HasPrefix(t.value, "--inadvisably-no-sandbox=") ||
			(strings.HasPrefix(t.value, "-") && t.hasUnquotedBrace)
	})
	if noSandbox && (base == "comparator" || (base == "lake" && slices.Contains(argVals, "comparator"))) {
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

func extractCpDestinations(args []string, isInstall bool) ([]string, bool) {
	var targets, pos []string
	dirMode, linkMode, recursive, afterDD := false, false, false, false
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
		case !isInstall && in(tok, "--link", "--symbolic-link"):
			linkMode = true
		case !isInstall && in(tok, "--recursive", "--archive"):
			recursive = true
		case !isInstall && in(tok, "-S", "--suffix") && i+1 < len(args):
			i++
		case isInstall && in(tok, "-m", "-o", "-g", "-S", "--mode", "--owner", "--group", "--suffix"):
			i++
		case isInstall && (tok == "-d" || (strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && strings.Contains(tok[1:], "d"))):
			dirMode = true
		case !isInstall && strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 't' {
					if k < len(cluster)-1 {
						targets = append(targets, cluster[k+1:])
					} else if i+1 < len(args) {
						targets = append(targets, args[i+1])
						i++
					}
					break
				}
				if ch == 'S' {
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					break
				}
				if ch == 'l' || ch == 's' {
					linkMode = true
				}
				if ch == 'r' || ch == 'R' || ch == 'a' {
					recursive = true
				}
			}
		case strings.HasPrefix(tok, "-"):
		default:
			pos = append(pos, tok)
		}
	}
	switch {
	case dirMode || linkMode:
		return append(targets, pos...), recursive
	case len(targets) == 0 && len(pos) >= 2:
		return []string{pos[len(pos)-1]}, recursive
	}
	return targets, recursive
}

func extractMvTargets(args []string) []string {
	var targets []string
	afterDD := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case afterDD:
			targets = append(targets, tok)
		case tok == "--":
			afterDD = true
		case in(tok, "-t", "--target-directory") && i+1 < len(args):
			targets = append(targets, args[i+1])
			i++
		case strings.HasPrefix(tok, "--target-directory="):
			targets = append(targets, strings.SplitN(tok, "=", 2)[1])
		case in(tok, "-S", "--suffix") && i+1 < len(args):
			i++
		case strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 't' {
					if k < len(cluster)-1 {
						targets = append(targets, cluster[k+1:])
					} else if i+1 < len(args) {
						targets = append(targets, args[i+1])
						i++
					}
					break
				}
				if ch == 'S' {
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					break
				}
			}
		case strings.HasPrefix(tok, "-"):
		default:
			targets = append(targets, tok)
		}
	}
	return targets
}

func extractLnTargets(args []string) []string {
	var targets []string
	afterDD := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case afterDD:
			targets = append(targets, tok)
		case tok == "--":
			afterDD = true
		case in(tok, "-t", "--target-directory") && i+1 < len(args):
			targets = append(targets, args[i+1])
			i++
		case strings.HasPrefix(tok, "--target-directory="):
			targets = append(targets, strings.SplitN(tok, "=", 2)[1])
		case in(tok, "-S", "--suffix") && i+1 < len(args):
			i++
		case strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 't' {
					if k < len(cluster)-1 {
						targets = append(targets, cluster[k+1:])
					} else if i+1 < len(args) {
						targets = append(targets, args[i+1])
						i++
					}
					break
				}
				if ch == 'S' {
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					break
				}
			}
		case strings.HasPrefix(tok, "-"):
		default:
			targets = append(targets, tok)
		}
	}
	return targets
}

var rsyncArgFlags = []string{
	"-e", "--rsh", "--rsync-path", "--exclude", "--exclude-from", "--include", "--include-from",
	"--files-from", "-f", "--filter", "--suffix", "--compare-dest", "--copy-dest", "--link-dest",
	"-T", "--temp-dir", "--partial-dir", "--log-file", "--log-file-format", "--out-format",
	"--bwlimit", "--max-size", "--min-size", "--modify-window", "-B", "--block-size",
	"--chmod", "--chown", "--usermap", "--groupmap", "--iconv", "--timeout", "--contimeout",
	"--address", "--port", "--sockopts", "--password-file", "--early-input", "--outbuf",
	"-M", "--remote-option", "--info", "--debug", "--copy-as", "--skip-compress",
	"--compress-level", "--compress-choice", "--checksum-choice",
}

func extractRsyncDestinations(args []string) ([]string, bool) {
	var targets, pos []string
	recursive, afterDD := false, false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case afterDD:
			pos = append(pos, tok)
		case tok == "--":
			afterDD = true
		case tok == "--backup-dir" && i+1 < len(args):
			targets = append(targets, args[i+1])
			i++
		case strings.HasPrefix(tok, "--backup-dir="):
			targets = append(targets, strings.SplitN(tok, "=", 2)[1])
		case in(tok, "--archive", "--recursive", "--dirs"):
			recursive = true
		case slices.Contains(rsyncArgFlags, tok) && i+1 < len(args):
			i++
		case strings.HasPrefix(tok, "--"):
		case strings.HasPrefix(tok, "-") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 'a' || ch == 'r' || ch == 'd' {
					recursive = true
				}
				if strings.ContainsRune("efTBM", ch) {
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					break
				}
			}
		default:
			pos = append(pos, tok)
		}
	}
	if len(pos) >= 2 {
		targets = append(targets, pos[len(pos)-1])
	}
	return targets, recursive
}

var tarLongArgFlags = []string{
	"--file", "--exclude", "--exclude-from", "--files-from", "--strip-components",
	"--transform", "--xform", "--checkpoint-action", "--use-compress-program",
	"--listed-incremental", "--newer", "--newer-mtime", "--owner", "--group",
	"--mode", "--mtime", "--format", "--blocking-factor", "--record-size",
	"--tape-length", "--label", "--index-file", "--to-command",
}

func isTarLegacyBundle(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isASCIIAlnum(s[i]) {
			return false
		}
	}
	return true
}

func parseTarArgs(args []string) (extract bool, extractDirs []string, archiveOut string) {
	createOrUpdate, toStdout := false, false
	archiveFile := ""
	afterDD := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if afterDD {
			continue
		}
		if tok == "--" {
			afterDD = true
			continue
		}
		if i == 0 && isTarLegacyBundle(tok) {
			extraArgs := 0
			for _, ch := range tok {
				switch ch {
				case 'x':
					extract = true
				case 'c', 'r', 'u':
					createOrUpdate = true
				case 'O':
					toStdout = true
				case 'f':
					extraArgs++
					if i+extraArgs < len(args) {
						archiveFile = args[i+extraArgs]
					}
				case 'C':
					extraArgs++
					if i+extraArgs < len(args) {
						extractDirs = append(extractDirs, args[i+extraArgs])
					}
				case 'T', 'X', 'I', 'g', 'L', 'b', 'V', 'N', 'K':
					extraArgs++
				}
			}
			i += extraArgs
			continue
		}
		switch {
		case tok == "--extract" || tok == "--get":
			extract = true
		case tok == "--create" || tok == "--append" || tok == "--update":
			createOrUpdate = true
		case tok == "--to-stdout":
			toStdout = true
		case tok == "--directory" && i+1 < len(args):
			extractDirs = append(extractDirs, args[i+1])
			i++
		case strings.HasPrefix(tok, "--directory="):
			extractDirs = append(extractDirs, tok[len("--directory="):])
		case tok == "--file" && i+1 < len(args):
			archiveFile = args[i+1]
			i++
		case strings.HasPrefix(tok, "--file="):
			archiveFile = tok[len("--file="):]
		case slices.Contains(tarLongArgFlags, tok) && i+1 < len(args):
			i++
		case strings.HasPrefix(tok, "--"):
		case strings.HasPrefix(tok, "-") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				switch ch {
				case 'x':
					extract = true
				case 'c', 'r', 'u':
					createOrUpdate = true
				case 'O':
					toStdout = true
				case 'C':
					if k < len(cluster)-1 {
						extractDirs = append(extractDirs, cluster[k+1:])
					} else if i+1 < len(args) {
						extractDirs = append(extractDirs, args[i+1])
						i++
					}
					goto nextTarTok
				case 'f':
					if k < len(cluster)-1 {
						archiveFile = cluster[k+1:]
					} else if i+1 < len(args) {
						archiveFile = args[i+1]
						i++
					}
					goto nextTarTok
				case 'T', 'X', 'I', 'g', 'L', 'b', 'V', 'N', 'K':
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					goto nextTarTok
				}
			}
		}
	nextTarTok:
	}
	if toStdout {
		extract = false
	}
	if createOrUpdate && archiveFile != "" && archiveFile != "-" {
		archiveOut = archiveFile
	}
	return extract, extractDirs, archiveOut
}

func parseUnzipArgs(args []string) (extract bool, extractDirs []string) {
	readOnly := false
	afterDD := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if afterDD {
			continue
		}
		if tok == "--" {
			afterDD = true
			continue
		}
		if tok == "-d" && i+1 < len(args) {
			extractDirs = append(extractDirs, args[i+1])
			i++
			continue
		}
		if strings.HasPrefix(tok, "-d") && len(tok) > 2 {
			extractDirs = append(extractDirs, tok[2:])
			continue
		}
		if tok == "-P" && i+1 < len(args) {
			i++
			continue
		}
		if tok == "-x" {
			// -x introduces exclude patterns, but -d may still follow later
			continue
		}
		if strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1 {
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 'd' {
					if k < len(cluster)-1 {
						extractDirs = append(extractDirs, cluster[k+1:])
					} else if i+1 < len(args) {
						extractDirs = append(extractDirs, args[i+1])
						i++
					}
					break
				}
				if ch == 'P' {
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					break
				}
				if strings.ContainsRune("ltpczZ", ch) {
					readOnly = true
				}
			}
		}
	}
	return !readOnly, extractDirs
}

var curlArgFlags = []string{
	"-H", "--header", "-d", "--data", "--data-raw", "--data-binary", "--data-urlencode",
	"-X", "--request", "-u", "--user", "-A", "--user-agent", "-e", "--referer",
	"-b", "--cookie", "-F", "--form", "-T", "--upload-file", "-w", "--write-out",
	"-K", "--config", "-x", "--proxy", "--resolve", "--connect-to", "--cacert",
	"--cert", "--key", "-m", "--max-time", "--connect-timeout",
}

func extractCurlOutputs(args []string) []string {
	var targets, urls []string
	remoteName, afterDD := false, false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case afterDD:
			urls = append(urls, tok)
		case tok == "--":
			afterDD = true
		case in(tok, "-o", "--output", "--output-dir", "-D", "--dump-header", "-c", "--cookie-jar") && i+1 < len(args):
			targets = append(targets, args[i+1])
			i++
		case strings.HasPrefix(tok, "--output="):
			targets = append(targets, tok[len("--output="):])
		case strings.HasPrefix(tok, "--output-dir="):
			targets = append(targets, tok[len("--output-dir="):])
		case strings.HasPrefix(tok, "--dump-header="):
			targets = append(targets, tok[len("--dump-header="):])
		case strings.HasPrefix(tok, "--cookie-jar="):
			targets = append(targets, tok[len("--cookie-jar="):])
		case in(tok, "-O", "--remote-name", "--remote-name-all"):
			remoteName = true
		case slices.Contains(curlArgFlags, tok) && i+1 < len(args):
			i++
		case strings.HasPrefix(tok, "--"):
		case strings.HasPrefix(tok, "-") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 'o' || ch == 'D' || ch == 'c' {
					if k < len(cluster)-1 {
						targets = append(targets, cluster[k+1:])
					} else if i+1 < len(args) {
						targets = append(targets, args[i+1])
						i++
					}
					break
				}
				if ch == 'O' {
					remoteName = true
					continue
				}
				if strings.ContainsRune("AbCdeEFHKmrtTuUwxXyYz", ch) {
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					break
				}
			}
		default:
			urls = append(urls, tok)
		}
	}
	if remoteName {
		targets = append(targets, ".")
		for _, u := range urls {
			clean := u
			if cut := strings.IndexAny(clean, "?#"); cut >= 0 {
				clean = clean[:cut]
			}
			clean = strings.TrimRight(clean, "/")
			if b := baseName(clean); b != "" {
				targets = append(targets, b)
			}
		}
	}
	return targets
}

var wgetArgFlags = []string{
	"--header", "--user", "--password", "--http-user", "--http-password",
	"--tries", "--timeout", "--wait", "--user-agent", "--referer",
	"--post-data", "--post-file", "--body-data", "--body-file", "--method",
	"--input-file", "--base", "--config", "--ca-certificate", "--certificate", "--private-key",
}

func extractWgetOutputs(args []string) []string {
	var targets []string
	afterDD := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case afterDD:
		case tok == "--":
			afterDD = true
		case in(tok, "-O", "--output-document", "-P", "--directory-prefix", "-o", "--output-file", "-a", "--append-output") && i+1 < len(args):
			targets = append(targets, args[i+1])
			i++
		case strings.HasPrefix(tok, "--output-document="):
			targets = append(targets, tok[len("--output-document="):])
		case strings.HasPrefix(tok, "--directory-prefix="):
			targets = append(targets, tok[len("--directory-prefix="):])
		case strings.HasPrefix(tok, "--output-file="):
			targets = append(targets, tok[len("--output-file="):])
		case strings.HasPrefix(tok, "--append-output="):
			targets = append(targets, tok[len("--append-output="):])
		case slices.Contains(wgetArgFlags, tok) && i+1 < len(args):
			i++
		case strings.HasPrefix(tok, "--"):
		case strings.HasPrefix(tok, "-") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 'O' || ch == 'P' || ch == 'o' || ch == 'a' {
					if k < len(cluster)-1 {
						targets = append(targets, cluster[k+1:])
					} else if i+1 < len(args) {
						targets = append(targets, args[i+1])
						i++
					}
					break
				}
				if strings.ContainsRune("iBtTwQUelARDIX", ch) {
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					break
				}
			}
		}
	}
	return targets
}

func extractGoOutputs(args []string) []string {
	if len(args) < 2 || !in(args[0], "build", "test") {
		return nil
	}
	var targets []string
	for i := 1; i < len(args); i++ {
		tok := args[i]
		if tok == "--" || tok == "-args" {
			break
		}
		switch {
		case (tok == "-o" || tok == "--o") && i+1 < len(args):
			targets = append(targets, args[i+1])
			i++
		case strings.HasPrefix(tok, "-o="):
			targets = append(targets, tok[3:])
		case strings.HasPrefix(tok, "--o="):
			targets = append(targets, tok[4:])
		}
	}
	return targets
}

var patchArgFlags = []string{
	"-i", "--input", "-d", "--directory", "-p", "--strip", "-F", "--fuzz",
	"-B", "--prefix", "-V", "--version-control", "-Y", "--basename-prefix",
	"-z", "--suffix", "-D", "--ifdef", "-g", "--get",
}

func parsePatchArgs(args []string) (dryRun bool, outputs []string, pos []string) {
	afterDD := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case afterDD:
			pos = append(pos, tok)
		case tok == "--":
			afterDD = true
		case tok == "--dry-run" || tok == "--check":
			dryRun = true
		case in(tok, "-o", "--output", "-r", "--reject-file") && i+1 < len(args):
			outputs = append(outputs, args[i+1])
			i++
		case strings.HasPrefix(tok, "--output="):
			outputs = append(outputs, tok[len("--output="):])
		case strings.HasPrefix(tok, "--reject-file="):
			outputs = append(outputs, tok[len("--reject-file="):])
		case slices.Contains(patchArgFlags, tok) && i+1 < len(args):
			i++
		case strings.HasPrefix(tok, "--"):
		case strings.HasPrefix(tok, "-") && len(tok) > 1:
			cluster := tok[1:]
			for k, ch := range cluster {
				if ch == 'o' || ch == 'r' {
					if k < len(cluster)-1 {
						outputs = append(outputs, cluster[k+1:])
					} else if i+1 < len(args) {
						outputs = append(outputs, args[i+1])
						i++
					}
					break
				}
				if ch == 'C' {
					dryRun = true
					continue
				}
				if strings.ContainsRune("idpFBVYzDg", ch) {
					if k == len(cluster)-1 && i+1 < len(args) {
						i++
					}
					break
				}
			}
		default:
			pos = append(pos, tok)
		}
	}
	return dryRun, outputs, pos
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

func (c *shellCtx) firstProtectedDir(toks []string) string {
	for _, tok := range toks {
		if hit := c.checkProtectedDirToken(tok); hit != "" {
			return hit
		}
	}
	return ""
}

func extractInlineScriptCodes(base string, args, heredocs, herestrings []string) (codes []string, extra []string, foundFlag bool) {
	codes = append(slices.Clone(heredocs), herestrings...)
	switch {
	case pythonBinRe.MatchString(base):
	pyLoop:
		for idx := 0; idx < len(args); idx++ {
			tok := args[idx]
			if tok == "--" {
				break
			}
			if strings.HasPrefix(tok, "--") {
				continue
			}
			if strings.HasPrefix(tok, "-") && len(tok) > 1 {
				cluster := tok[1:]
				for k, ch := range cluster {
					switch ch {
					case 'c':
						if k < len(cluster)-1 {
							codes = append(codes, cluster[k+1:])
							extra = append(extra, args[idx+1:]...)
							foundFlag = true
						} else if idx+1 < len(args) {
							codes = append(codes, args[idx+1])
							extra = append(extra, args[idx+2:]...)
							foundFlag = true
						}
						break pyLoop
					case 'm':
						break pyLoop
					case 'W', 'X':
						if k == len(cluster)-1 {
							idx++
						}
						goto nextPyTok
					}
				}
			}
		nextPyTok:
		}
		if len(codes) > 0 && !foundFlag {
			extra = append(extra, positional(args)...)
		}
	case base == "perl" || base == "ruby":
		for idx := 0; idx < len(args); idx++ {
			tok := args[idx]
			if tok == "--" {
				break
			}
			if strings.HasPrefix(tok, "--") {
				continue
			}
			if strings.HasPrefix(tok, "-") && len(tok) > 1 {
				cluster := tok[1:]
				for k, ch := range cluster {
					if ch == 'e' || (base == "perl" && ch == 'E') {
						if k < len(cluster)-1 {
							codes = append(codes, cluster[k+1:])
							foundFlag = true
						} else if idx+1 < len(args) {
							codes = append(codes, args[idx+1])
							foundFlag = true
							idx++
						}
						break
					}
					if base == "perl" && strings.ContainsRune("IMmFi", ch) {
						if ch == 'I' && k == len(cluster)-1 {
							idx++
						}
						break
					}
					if base == "ruby" && strings.ContainsRune("IrCFKExi", ch) {
						if strings.ContainsRune("IrCFKE", ch) && k == len(cluster)-1 {
							idx++
						}
						break
					}
				}
			}
		}
	case base == "node" || base == "nodejs":
		for idx := 0; idx < len(args); idx++ {
			tok := args[idx]
			if tok == "--" {
				break
			}
			switch {
			case in(tok, "-e", "--eval", "-p", "--print") && idx+1 < len(args):
				codes = append(codes, args[idx+1])
				foundFlag = true
				idx++
			case in(tok, "-r", "--require") && idx+1 < len(args):
				idx++
			case strings.HasPrefix(tok, "--eval="):
				codes = append(codes, tok[len("--eval="):])
				foundFlag = true
			case strings.HasPrefix(tok, "--print="):
				codes = append(codes, tok[len("--print="):])
				foundFlag = true
			case strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && len(tok) > 1 && strings.ContainsAny(tok[1:], "ep"):
				if isASCIILetters(tok[1:]) {
					if idx+1 < len(args) {
						codes = append(codes, args[idx+1])
						foundFlag = true
						idx++
					}
				} else if strings.HasPrefix(tok, "-e") || strings.HasPrefix(tok, "-p") {
					codes = append(codes, tok[2:])
					foundFlag = true
				}
			}
		}
	}
	return codes, extra, foundFlag
}

func checkInlineScriptExec(base string, args, heredocs, herestrings []string) string {
	if !pythonBinRe.MatchString(base) && !in(base, "perl", "ruby", "node", "nodejs") {
		return ""
	}
	codes, _, _ := extractInlineScriptCodes(base, args, heredocs, herestrings)
	if len(codes) == 0 {
		return ""
	}
	raw := strings.Join(codes, "\n")
	normalized := normalizeQxDelimiters(raw, base == "perl")
	if base == "perl" {
		if perlHasExecPrim(raw) {
			if inlineHasBlockedOp(raw) || inlineHasBlockedOp(normalized) || inlineHasBlockedOp(normalizeQxDelimiters(stripPerlLineComments(raw), true)) {
				return inlineScriptExecReason
			}
		}
		return ""
	}
	if inlineExecPrimRe.MatchString(normalized) && inlineHasBlockedOp(normalized) {
		return inlineScriptExecReason
	}
	return ""
}

func checkExportOrDeclare(base string, args []string) string {
	exporting := base == "export"
	afterDD := false
	for _, tok := range args {
		if !afterDD && tok == "--" {
			afterDD = true
			continue
		}
		if !afterDD && strings.HasPrefix(tok, "-") {
			if in(base, "declare", "typeset") && !strings.HasPrefix(tok, "--") && strings.ContainsRune(tok[1:], 'x') {
				exporting = true
			}
			continue
		}
		if exporting {
			name, _, _ := strings.Cut(tok, "=")
			if isForbiddenEnvVar(name) {
				return envInjectionReason(name)
			}
		}
	}
	return ""
}

func checkShellAliasDef(args []string) string {
	afterDD := false
	for _, tok := range args {
		if !afterDD && tok == "--" {
			afterDD = true
			continue
		}
		if !afterDD && strings.HasPrefix(tok, "-") {
			continue
		}
		if strings.Contains(tok, "=") {
			return shellAliasReason
		}
	}
	return ""
}

func (c *shellCtx) checkSegmentMutation(base string, args, heredocs, herestrings []string, viaXargs bool, pipelineProtected string) string {
	hit := ""
	orPipeline := func() string {
		if hit == "" && viaXargs {
			hit = pipelineProtected
		}
		return hit
	}
	switch {
	case in(base, "rm", "unlink", "shred", "truncate", "chmod", "chown", "touch", "tee"):
		hit = c.firstProtected(positional(args))
		hit = orPipeline()
	case base == "mv":
		hit = c.firstProtectedDir(extractMvTargets(args))
		hit = orPipeline()
	case base == "ln":
		hit = c.firstProtected(extractLnTargets(args))
		hit = orPipeline()
	case base == "patch":
		dryRun, outputs, pos := parsePatchArgs(args)
		if hit = c.firstProtected(outputs); hit != "" {
			return protectedMutationReason(hit)
		}
		if !dryRun {
			hit = c.firstProtected(pos)
			hit = orPipeline()
			if hit != "" {
				return protectedMutationReason(hit)
			}
			return patchApplyReason
		}
		return ""
	case base == "cp" || base == "install":
		dsts, recursive := extractCpDestinations(args, base == "install")
		if recursive {
			hit = c.firstProtectedDir(dsts)
		} else {
			hit = c.firstProtected(dsts)
		}
	case base == "rsync":
		dsts, recursive := extractRsyncDestinations(args)
		if recursive {
			hit = c.firstProtectedDir(dsts)
		} else {
			hit = c.firstProtected(dsts)
		}
		hit = orPipeline()
	case base == "tar":
		extract, extractDirs, archiveOut := parseTarArgs(args)
		if extract {
			if len(extractDirs) == 0 {
				extractDirs = []string{"."}
			}
			hit = c.firstProtectedDir(extractDirs)
		}
		if hit == "" && archiveOut != "" {
			hit = c.checkProtectedToken(archiveOut)
		}
	case base == "unzip":
		extract, extractDirs := parseUnzipArgs(args)
		if extract {
			if len(extractDirs) == 0 {
				extractDirs = []string{"."}
			}
			hit = c.firstProtectedDir(extractDirs)
		}
	case base == "curl":
		hit = c.firstProtected(extractCurlOutputs(args))
	case base == "wget":
		hit = c.firstProtected(extractWgetOutputs(args))
	case base == "go":
		hit = c.firstProtected(extractGoOutputs(args))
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
		if slices.ContainsFunc(args, func(t string) bool { return in(t, "-delete", "-exec", "-execdir", "-ok", "-okdir") }) {
			hit = c.firstProtected(positional(args))
		}
	case pythonBinRe.MatchString(base):
		codes, extra, _ := extractInlineScriptCodes(base, args, heredocs, herestrings)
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
	hasC := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--" || tok == "-":
			if hasC && i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		case in(tok, "-o", "+o", "-O", "+O", "--rcfile", "--init-file"):
			if i+1 < len(args) {
				i++
			}
		case strings.HasPrefix(tok, "--"):
		case (strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "+")) && len(tok) > 1:
			if strings.HasPrefix(tok, "-") && strings.ContainsRune(tok[1:], 'c') {
				hasC = true
			}
			last := tok[len(tok)-1]
			if (last == 'o' || last == 'O') && i+1 < len(args) {
				i++
			}
		default:
			if hasC {
				return tok, true
			}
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

func (e *Env) checkSegmentTokens(
	c *shellCtx,
	wordToks []shellTok,
	heredocs, herestrings []string,
	hasProcSubstRedir, fromPipe, outerViaXargs, inFindExec bool,
	pipelineProtected string,
	depth int,
) string {
	if depth > 8 {
		return depthLimitReason
	}
	ur := unwrapWrapperTokens(wordToks)
	if ur.denyReason != "" {
		return ur.denyReason
	}
	viaXargs := outerViaXargs || ur.viaXargs
	if ur.hasEnvSplit {
		if depth+1 > 8 {
			return depthLimitReason
		}
		splitToks, splitSubs, parseErr := lexShellStrict(ur.envSplitStr)
		if parseErr != "" {
			return parseFailReason(parseErr)
		}
		for _, sub := range splitSubs {
			if reason := e.checkShellWithCwd(sub, c.cwd, c.vars, depth+1); reason != "" {
				return reason
			}
		}
		var splitWords []shellTok
		for _, t := range splitToks {
			if t.kind == tokWord {
				splitWords = append(splitWords, t)
			}
		}
		combined := append(splitWords, ur.envSplitRest...)
		return e.checkSegmentTokens(c, combined, heredocs, herestrings, hasProcSubstRedir, fromPipe, viaXargs, inFindExec, pipelineProtected, depth+1)
	}
	if ur.sudoShell {
		if fromPipe {
			return shellPipeReason
		}
		if hasProcSubstRedir || ur.sudoShellHasProcSubst {
			return processSubstReason
		}
		if ur.sudoShellScript != "" {
			if reason := e.checkShellWithCwd(ur.sudoShellScript, c.cwd, c.vars, depth+1); reason != "" {
				return reason
			}
		}
		for _, hd := range heredocs {
			if reason := e.checkShellWithCwd(hd, c.cwd, c.vars, depth+1); reason != "" {
				return reason
			}
		}
		for _, hs := range herestrings {
			if reason := e.checkShellWithCwd(hs, c.cwd, c.vars, depth+1); reason != "" {
				return reason
			}
		}
		return ""
	}
	if len(ur.rest) == 0 {
		for _, kv := range ur.assignments {
			if c.vars == nil {
				c.vars = map[string]string{}
			}
			c.vars[kv[0]] = c.expandVars(kv[1])
		}
		return ""
	}
	var savedAssignVars map[string]string
	hasTempAssigns := len(ur.assignments) > 0
	if hasTempAssigns {
		savedAssignVars = maps.Clone(c.vars)
		if c.vars == nil {
			c.vars = map[string]string{}
		}
		for _, kv := range ur.assignments {
			c.vars[kv[0]] = c.expandVars(kv[1])
		}
		defer func() { c.vars = savedAssignVars }()
	}
	cmdTok, argToks := ur.rest[0], ur.rest[1:]
	if viaXargs && ur.xargsReplaceStr != "" && strings.Contains(cmdTok.value, ur.xargsReplaceStr) {
		return xargsIndirectReason
	}
	if inFindExec && strings.Contains(cmdTok.value, "{}") {
		return dynamicCommandReason
	}
	if cmdTok.hasLocaleQuote {
		return parseFailReason("locale-translated quote in command position")
	}
	if cmdTok.hasShellExpansion || (cmdTok.hasUnquotedGlob && cmdTok.value != "[" && cmdTok.value != "[[") {
		return dynamicCommandReason
	}
	base := baseName(cmdTok.value)
	args := tokValues(argToks)
	if base == "cd" {
		target, ok := cdTarget(args)
		if ok {
			target = c.expandVars(target)
		}
		wasSpec, wasNayut := c.cwdInSpec, c.cwdInNayut
		c.cwdInSpec, c.cwdInStatements, c.cwdInNayut = false, false, false
		if !ok {
			if e.Home != "" {
				c.cwd = normpath(strings.ReplaceAll(e.Home, `\`, "/"))
			} else {
				c.cwd = ""
			}
		} else if target == "-" {
			c.cwd = ""
		} else {
			dest := strings.TrimRight(strings.ReplaceAll(target, `\`, "/"), "/")
			switch {
			case dest == "spec" || strings.HasSuffix(dest, "/spec"):
				c.cwdInSpec = true
			case dest == "spec/Nayutar" || strings.HasSuffix(dest, "/spec/Nayutar") || (wasSpec && dest == "Nayutar"):
				c.cwdInNayut = true
			case cdStatementsRe.MatchString(dest) || (wasNayut && cdLocalStmtRe.MatchString(dest)):
				c.cwdInStatements = true
			}
			c.updateCwd(target)
		}
	}
	var reason string
	switch {
	case in(base, "export", "declare", "typeset", "local", "readonly"):
		if in(base, "export", "declare", "typeset") {
			reason = checkExportOrDeclare(base, args)
		}
		if reason == "" {
			afterDD := false
			for _, tok := range args {
				if !afterDD && tok == "--" {
					afterDD = true
					continue
				}
				if !afterDD && strings.HasPrefix(tok, "-") {
					continue
				}
				if assignmentRe.MatchString(tok) {
					name, val, _ := strings.Cut(tok, "=")
					if c.vars == nil {
						c.vars = map[string]string{}
					}
					c.vars[name] = c.expandVars(val)
				}
			}
		}
	case base == "unset":
		afterDD := false
		for _, tok := range args {
			if !afterDD && tok == "--" {
				afterDD = true
				continue
			}
			if !afterDD && strings.HasPrefix(tok, "-") {
				continue
			}
			delete(c.vars, tok)
		}
	case base == "alias":
		reason = checkShellAliasDef(args)
	case base == "eval" && len(args) > 0:
		reason = e.checkShellWithCwd(strings.Join(args, " "), c.cwd, c.vars, depth+1)
	case in(base, "sh", "bash", "zsh", "dash", "ksh"):
		if fromPipe {
			reason = shellPipeReason
		}
		if reason == "" && (hasProcSubstRedir || slices.ContainsFunc(argToks, func(t shellTok) bool { return t.hasProcessSubst })) {
			reason = processSubstReason
		}
		if reason == "" {
			if script, ok := extractShellCScript(args); ok {
				reason = e.checkShellWithCwd(script, c.cwd, c.vars, depth+1)
			}
		}
		for _, hd := range heredocs {
			if reason == "" {
				reason = e.checkShellWithCwd(hd, c.cwd, c.vars, depth+1)
			}
		}
		for _, hs := range herestrings {
			if reason == "" {
				reason = e.checkShellWithCwd(hs, c.cwd, c.vars, depth+1)
			}
		}
	case base == "source" || base == ".":
		if hasProcSubstRedir || slices.ContainsFunc(argToks, func(t shellTok) bool { return t.hasProcessSubst }) {
			reason = processSubstReason
		}
	case base == "git":
		reason = checkGitInvocation(c, argToks)
	case base == "gh":
		reason = checkGhInvocation(argToks)
	case base == "find":
		for j := 0; j < len(argToks); j++ {
			if !in(argToks[j].value, "-exec", "-execdir", "-ok", "-okdir") {
				continue
			}
			end := -1
			for k := j + 1; k < len(argToks); k++ {
				if argToks[k].value == ";" || argToks[k].value == "+" {
					end = k
					break
				}
			}
			if end < 0 || end == j+1 {
				reason = parseFailReason("unterminated find action")
				break
			}
			actionToks := argToks[j+1 : end]
			if reason = e.checkSegmentTokens(c, actionToks, nil, nil, false, false, false, true, "", depth+1); reason != "" {
				break
			}
			j = end
		}
	}
	if reason == "" && (base == "lake" || base == "comparator") {
		reason = checkLakeOrComparator(base, argToks)
	}
	if reason == "" {
		reason = checkInlineScriptExec(base, args, heredocs, herestrings)
	}
	if reason == "" {
		reason = c.checkSegmentMutation(base, args, heredocs, herestrings, viaXargs, pipelineProtected)
	}
	if reason == "" && viaXargs && in(base, "git", "gh", "lake", "comparator", "sh", "bash", "zsh", "dash", "ksh", "eval", "source", ".") {
		reason = xargsIndirectReason
	}
	return reason
}

func (e *Env) checkShell(command string, depth int) string {
	return e.checkShellWithCwd(command, e.Cwd, nil, depth)
}

func (e *Env) checkShellWithCwd(command, initCwd string, initVars map[string]string, depth int) string {
	if depth > 8 {
		return depthLimitReason
	}
	c := &shellCtx{env: e, boundary: e.kisageTrustBoundary(), roots: e.repoRoots(), vars: maps.Clone(initVars)}
	c.models, c.modelErr = e.modelClosure(e.activeSpecRoot())
	for rel := range c.models {
		c.sorted = append(c.sorted, rel)
	}
	sort.Strings(c.sorted)
	rawCwd := initCwd
	if rawCwd == "" {
		rawCwd = e.Cwd
	}
	cwd := strings.TrimRight(strings.ReplaceAll(rawCwd, `\`, "/"), "/")
	if rawCwd != "" {
		c.cwd = normpath(strings.ReplaceAll(rawCwd, `\`, "/"))
	}
	c.cwdInSpec = strings.HasSuffix(cwd, "/spec") || cwd == "spec"
	c.cwdInStatements = cwdStatementsRe.MatchString(cwd) || cdStatementsRe.MatchString(cwd)
	c.cwdInNayut = strings.HasSuffix(cwd, "/spec/Nayutar") || cwd == "spec/Nayutar"

	tokens, subcommands, parseErr := lexShellStrict(command)
	if parseErr != "" {
		return parseFailReason(parseErr)
	}
	type segment struct {
		toks []shellTok
		sep  string
	}
	var segments []segment
	var cur []shellTok
	for _, tok := range tokens {
		if tok.kind != tokOp {
			cur = append(cur, tok)
		} else {
			segments, cur = append(segments, segment{cur, tok.value}), nil
		}
	}
	if len(cur) > 0 {
		segments = append(segments, segment{cur, ""})
	}

	pipelineProtected := ""
	prevSep := ""
	const (
		caseStateNone = iota
		caseStateWaitWord
		caseStateWaitIn
		caseStatePattern
		caseStateBody
	)
	type pipeGroupFrame struct {
		kind         string
		piped        bool
		caseState    int
		patStart     bool
		savedCwd     string
		savedInSpec  bool
		savedInStmt  bool
		savedInNayut bool
		savedVars    map[string]string
	}
	var pipeGroupStack []pipeGroupFrame
	inPipedGroup := func() bool {
		return len(pipeGroupStack) > 0 && pipeGroupStack[len(pipeGroupStack)-1].piped
	}
	inCasePattern := func() bool {
		return len(pipeGroupStack) > 0 &&
			pipeGroupStack[len(pipeGroupStack)-1].kind == "case" &&
			pipeGroupStack[len(pipeGroupStack)-1].caseState == caseStatePattern
	}
	inCaseBody := func() bool {
		return len(pipeGroupStack) > 0 &&
			pipeGroupStack[len(pipeGroupStack)-1].kind == "case" &&
			pipeGroupStack[len(pipeGroupStack)-1].caseState == caseStateBody
	}
	pushPipeGroup := func(kind string) {
		pipeGroupStack = append(pipeGroupStack, pipeGroupFrame{
			kind:         kind,
			piped:        prevSep == "|" || prevSep == "|&" || inPipedGroup(),
			savedCwd:     c.cwd,
			savedInSpec:  c.cwdInSpec,
			savedInStmt:  c.cwdInStatements,
			savedInNayut: c.cwdInNayut,
			savedVars:    maps.Clone(c.vars),
		})
		prevSep = ""
	}
	popPipeGroup := func(kind string) {
		if len(pipeGroupStack) > 0 && pipeGroupStack[len(pipeGroupStack)-1].kind == kind {
			top := pipeGroupStack[len(pipeGroupStack)-1]
			pipeGroupStack = pipeGroupStack[:len(pipeGroupStack)-1]
			if kind == "(" {
				c.cwd = top.savedCwd
				c.cwdInSpec = top.savedInSpec
				c.cwdInStatements = top.savedInStmt
				c.cwdInNayut = top.savedInNayut
				c.vars = top.savedVars
			}
		}
	}
	for _, seg := range segments {
		var (
			wordToks          []shellTok
			heredocs          []string
			herestrings       []string
			hasProcSubstRedir bool
		)
		for idx := 0; idx < len(seg.toks); idx++ {
			t := seg.toks[idx]
			if t.kind != tokRedir {
				wordToks = append(wordToks, t)
				continue
			}
			if t.heredoc != "" {
				heredocs = append(heredocs, t.heredoc)
			}
			baseOp := strings.TrimLeft(t.value, "0123456789")
			if in(baseOp, "<<", "<<-") {
				continue
			}
			if baseOp == "<<<" {
				if idx+1 < len(seg.toks) && seg.toks[idx+1].kind == tokWord {
					herestrings = append(herestrings, seg.toks[idx+1].value)
					if seg.toks[idx+1].hasProcessSubst {
						hasProcSubstRedir = true
					}
					idx++
				}
				continue
			}
			if idx+1 < len(seg.toks) && seg.toks[idx+1].kind == tokWord {
				if seg.toks[idx+1].hasProcessSubst {
					hasProcSubstRedir = true
				}
				if next := seg.toks[idx+1].value; next != "" && isWriteRedir(t.value, next) {
					if hit := c.checkProtectedToken(next); hit != "" {
						return protectedMutationReason(hit)
					}
				}
				idx++
			}
		}

		inCaseHeaderOrPattern := false
		for wi := 0; wi < len(wordToks); wi++ {
			w := wordToks[wi]
			if len(pipeGroupStack) > 0 && pipeGroupStack[len(pipeGroupStack)-1].kind == "case" {
				top := &pipeGroupStack[len(pipeGroupStack)-1]
				switch top.caseState {
				case caseStateWaitWord:
					top.caseState = caseStateWaitIn
					inCaseHeaderOrPattern = true
					continue
				case caseStateWaitIn:
					if !w.quoted && w.value == "in" {
						top.caseState = caseStatePattern
						top.patStart = true
					}
					inCaseHeaderOrPattern = true
					continue
				case caseStatePattern:
					if !w.quoted && w.value == "esac" && top.patStart {
						pipeGroupStack = pipeGroupStack[:len(pipeGroupStack)-1]
						inCaseHeaderOrPattern = false
						continue
					}
					top.patStart = false
					inCaseHeaderOrPattern = true
					continue
				}
			}
			inCaseHeaderOrPattern = false
			if w.quoted {
				break
			}
			switch {
			case w.value == "{":
				pushPipeGroup("{")
			case w.value == "if":
				pushPipeGroup("if")
			case in(w.value, "while", "until"):
				pushPipeGroup("loop")
			case in(w.value, "for", "select"):
				pushPipeGroup("loop")
				goto doneGroupPrefix
			case w.value == "case":
				pushPipeGroup("case")
				pipeGroupStack[len(pipeGroupStack)-1].caseState = caseStateWaitWord
				inCaseHeaderOrPattern = true
			case w.value == "}":
				popPipeGroup("{")
			case w.value == "fi":
				popPipeGroup("if")
			case w.value == "done":
				popPipeGroup("loop")
			case w.value == "esac":
				popPipeGroup("case")
			case in(w.value, "!", "then", "elif", "else", "do"):
			case w.value == "time":
				for wi+1 < len(wordToks) && !wordToks[wi+1].quoted && (wordToks[wi+1].value == "-p" || wordToks[wi+1].value == "--") {
					wi++
					if wordToks[wi].value == "--" {
						break
					}
				}
			case w.value == "function":
				if wi+1 < len(wordToks) && (wordToks[wi+1].quoted || wordToks[wi+1].value != "{") {
					wi++
				}
			case w.value == "coproc":
				if wi+2 < len(wordToks) && !wordToks[wi+1].quoted && !isCoprocReservedWord(wordToks[wi+1].value) &&
					!wordToks[wi+2].quoted && in(wordToks[wi+2].value, "{", "if", "while", "until", "for", "select", "case") {
					wi++
				}
			default:
				goto doneGroupPrefix
			}
		}
	doneGroupPrefix:

		segProtected := ""
		if len(wordToks) > 1 {
			segProtected = c.firstProtected(positional(tokValues(wordToks[1:])))
		}
		if !inCaseHeaderOrPattern && (len(wordToks) > 0 || len(heredocs) > 0 || len(herestrings) > 0) {
			fromPipe := prevSep == "|" || prevSep == "|&" || inPipedGroup()
			if reason := e.checkSegmentTokens(c, wordToks, heredocs, herestrings, hasProcSubstRedir, fromPipe, false, false, pipelineProtected, depth); reason != "" {
				return reason
			}
		}
		switch seg.sep {
		case "(":
			if inCasePattern() && pipeGroupStack[len(pipeGroupStack)-1].patStart {
				pipeGroupStack[len(pipeGroupStack)-1].patStart = false
			} else {
				pushPipeGroup("(")
			}
		case ")":
			if inCasePattern() {
				pipeGroupStack[len(pipeGroupStack)-1].caseState = caseStateBody
				pipeGroupStack[len(pipeGroupStack)-1].patStart = false
				prevSep = ""
			} else {
				popPipeGroup("(")
				prevSep = ""
			}
		case ";;", ";&", ";;&":
			if inCaseBody() {
				pipeGroupStack[len(pipeGroupStack)-1].caseState = caseStatePattern
				pipeGroupStack[len(pipeGroupStack)-1].patStart = true
			}
			pipelineProtected = ""
			prevSep = seg.sep
		case "|", "|&":
			if seg.sep == "|" && inCasePattern() {
			} else {
				if pipelineProtected == "" {
					pipelineProtected = segProtected
				}
				prevSep = seg.sep
			}
		case "\n":
			if inCasePattern() {
			} else if len(seg.toks) == 0 && in(prevSep, "|", "|&", "&&", "||") {
			} else {
				pipelineProtected = ""
				prevSep = seg.sep
			}
		case "":
		default:
			pipelineProtected = ""
			prevSep = seg.sep
		}
	}
	for _, sub := range subcommands {
		if reason := e.checkShellWithCwd(sub, c.cwd, c.vars, depth+1); reason != "" {
			return reason
		}
	}
	return ""
}
