#!/usr/bin/env python3
"""PreToolUse guard denying push-class commands, hook/sandbox bypasses, and shell mutations of protected paths."""

from __future__ import annotations

import json
import os
import re
import shlex
import sys
from dataclasses import dataclass
from pathlib import Path
from typing import Any

_SELF_DIR = str(Path(__file__).resolve().parent)
if _SELF_DIR not in sys.path:
    sys.path.insert(0, _SELF_DIR)

from guard_protected_paths import (  # noqa: E402
    _check_dynamic_model_path,
    _discover_repo_roots,
    _expand_home_tilde,
    _git_toplevel_from,
    _inside,
    _is_protected_env_name,
    _is_protected_statement_path,
    find_active_spec_root,
    is_protected_trust_root_rel,
    kisage_trust_boundary,
    match_dynamic_model_token,
    protected_model_closure,
    text_mentions_dynamic_model,
)

WATCHED_SHELL_TOOLS = frozenset({"Bash", "shell"})

DENY_REASON = (
    "BLOCKED: pushing, creating or merging pull requests, publishing releases and running, "
    "re-running or cancelling workflows need an explicit request from the user (AGENTS.md). "
    "Ask the user to run the command themselves."
)
HOOK_BYPASS_REASON = (
    "BLOCKED: bypassing git hooks or commit signatures (--no-verify, -n, --no-gpg-sign, "
    "core.hooksPath, or commit.gpgsign=false) is prohibited (AGENTS.md). "
    "Fix the underlying hook failure instead of skipping verification."
)
COMPARATOR_SANDBOX_REASON = (
    "BLOCKED: running 'lake comparator' with '--inadvisably-no-sandbox' is prohibited (AGENTS.md). "
    "Run comparator inside its bubblewrap sandbox."
)
LAKE_UPDATE_REASON = (
    "BLOCKED: 'lake update' and the lake '--update' (-U) option rewrite spec/lake-manifest.json, which is part "
    "of the Lean build configuration that the user owns (AGENTS.md). Ask the user to run it."
)
LEAN_BUILD_CONFIG_DESC = (
    "the Lean build configuration (spec/lakefile.toml, spec/lakefile.lean, "
    "spec/lake-manifest.json, spec/lean-toolchain)"
)
DEPTH_LIMIT_REASON = (
    "BLOCKED: shell command exceeded the nesting depth limit (8), so it fails closed (AGENTS.md). "
    "Simplify the command or ask the user to run it."
)
DYNAMIC_COMMAND_REASON = (
    "BLOCKED: dynamic or expanded command name cannot be statically verified, so it fails closed (AGENTS.md). "
    "Use an explicit literal command name or ask the user to run it."
)
DYNAMIC_SUBCOMMAND_REASON = (
    "BLOCKED: dynamic or expanded subcommand on a watched command cannot be statically verified, so it fails closed (AGENTS.md). "
    "Use an explicit literal subcommand or ask the user to run it."
)
PROCESS_SUBST_REASON = (
    "BLOCKED: passing a process substitution directly to a shell or source builtin cannot be statically verified, so it fails closed (AGENTS.md). "
    "Ask the user to run it."
)
SHELL_PIPE_REASON = (
    "BLOCKED: piping commands into a shell interpreter cannot be statically verified, so it fails closed (AGENTS.md). "
    "Run explicit commands directly or ask the user to run it."
)
XARGS_INDIRECT_REASON = (
    "BLOCKED: running a watched command, shell, or placeholder command via xargs cannot be statically verified, so it fails closed (AGENTS.md). "
    "Ask the user to run it."
)
SHELL_ALIAS_REASON = (
    "BLOCKED: defining shell aliases is prohibited because it can hide blocked commands (AGENTS.md)."
)
GIT_CONFIG_INJECTION_REASON = (
    "BLOCKED: configuring git aliases, includes, external execution hooks, or dynamic config keys is prohibited (AGENTS.md). "
    "Ask the user to run the command themselves."
)
GH_API_MUTATION_REASON = (
    "BLOCKED: non-read-only or unverified 'gh api' calls require an explicit request from the user (AGENTS.md). "
    "Ask the user to run the command themselves."
)
GH_ALIAS_EXT_REASON = (
    "BLOCKED: modifying gh aliases or installing/executing gh extensions is prohibited (AGENTS.md). "
    "Ask the user to run the command themselves."
)
INLINE_SCRIPT_EXEC_REASON = (
    "BLOCKED: inline script invokes an external process with a blocked git, gh, or lake operation (AGENTS.md). "
    "Ask the user to run the command themselves."
)
PATCH_APPLY_REASON = (
    "BLOCKED: applying patches via 'git apply', 'git am', or 'patch' without a read-only check flag can modify protected paths and cannot be statically verified, so it fails closed (AGENTS.md). "
    "Edit unprotected files directly or ask the user to apply the patch."
)
GIT_WORKTREE_REWRITE_REASON = (
    "BLOCKED: this git command rewrites the working tree across revisions and can modify protected paths (AGENTS.md). "
    "Specify explicit unprotected paths after '--' (or use 'git checkout -b' / 'git switch -c' at HEAD), or ask the user to run it."
)


def _parse_fail_reason(detail: str) -> str:
    return (
        f"BLOCKED: shell command could not be parsed ({detail}), so it fails closed (AGENTS.md). "
        "Fix the command syntax or ask the user to run it."
    )


def _env_injection_reason(name: str) -> str:
    return (
        f"BLOCKED: setting {name} is prohibited because it can override git/gh hooks, aliases, or execution paths (AGENTS.md)."
    )


LAKE_ARG_OPTIONS = frozenset({"-d", "--dir", "-f", "--file", "-K", "--packages", "--lean"})
LAKE_UPDATE_SUBCOMMANDS = frozenset({"update", "upgrade"})
LAKE_UPDATE_OPTIONS = frozenset({"--update", "-U"})
LAKE_PROGRAM_SUBCOMMANDS = frozenset({"exe", "exec", "env", "lean", "script", "run"})
UNREADABLE_REASON = (
    "BLOCKED: the push guard could not read this shell command, so it fails closed. "
    "Report the payload problem to the user."
)

WRITE_REDIR_OPS = frozenset({">", ">>", ">|", "&>", "&>>", "<>"})
SHELL_BINS = frozenset({"sh", "bash", "zsh", "dash", "ksh"})
XARGS_FORBIDDEN_BINS = frozenset(
    {"git", "gh", "lake", "comparator", "sh", "bash", "zsh", "dash", "ksh", "eval", "source", "."}
)
FORBIDDEN_ENV_VARS = frozenset(
    {
        "GIT_CONFIG",
        "GIT_CONFIG_COUNT",
        "GIT_CONFIG_PARAMETERS",
        "GIT_CONFIG_GLOBAL",
        "GIT_CONFIG_SYSTEM",
        "GIT_SSH_COMMAND",
        "GIT_SSH",
        "GIT_EXEC_PATH",
        "GH_CONFIG_DIR",
    }
)
ASSIGNMENT_RE = re.compile(r"^[A-Za-z_]\w*=", re.ASCII)
PYTHON_BIN_RE = re.compile(r"^python(?:\d+(?:\.\d+)*)?$", re.ASCII)
GIT_COMMIT_ARG_SHORT_FLAGS = frozenset({"m", "F", "c", "C", "t", "u", "S"})
GIT_COMMIT_ARG_LONG_FLAGS = frozenset(
    {
        "--message",
        "--file",
        "--reuse-message",
        "--reedit-message",
        "--fixup",
        "--squash",
        "--author",
        "--date",
        "--template",
        "--cleanup",
        "--pathspec-from-file",
        "--trailer",
    }
)
GIT_GLOBAL_ARG_FLAGS = frozenset(
    {"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--config-env", "--super-prefix"}
)
GIT_CONFIG_ARG_FLAGS = frozenset(
    {"-f", "--file", "--blob", "--type", "--default", "--comment", "--value", "--ref"}
)
GIT_SUBTREE_ARG_FLAGS = frozenset(
    {"-P", "--prefix", "-m", "--message", "--annotate", "-b", "--branch", "--onto"}
)
GIT_MERGE_ARG_FLAGS = frozenset(
    {"-m", "-F", "--file", "-s", "--strategy", "-X", "--strategy-option", "--cleanup", "--into-name"}
)
GH_SUB_ARG_FLAGS = frozenset({"-R", "--repo", "--hostname", "-q", "--jq", "-t", "--template"})
GH_API_ARG_FLAGS = frozenset(
    {"-H", "--header", "-q", "--jq", "-t", "--template", "-p", "--preview", "--hostname", "--cache", "-R", "--repo"}
)
PYTHON_WRITE_RE = re.compile(
    r"""
    \.write(?:_text|_bytes|lines)?\s*\(
    | \bshutil\.(?:copy\w*|move|rmtree)\b
    | \bos\.(?:remove|unlink|rename|replace|symlink|link|truncate|open)\b
    | \.(?:unlink|rename|replace|symlink_to|hardlink_to)\s*\(
    | \bopen\s*\([^)]*,\s*(?:mode\s*=\s*)?['"][wax+rbBtU]*[wax+]
    """,
    re.VERBOSE | re.ASCII,
)
INLINE_EXEC_PRIM_RE = re.compile(
    r"\bsubprocess\.\w+"
    r"|\bos\.(?:system|popen|exec\w*|spawn\w*)\b"
    r"|\bpty\.spawn\b"
    r"|\bchild_process\b"
    r"|\b(?:exec|spawn)(?:File)?(?:Sync)?\s*\("
    r"|\b(?:system|popen|open3?)\s*\("
    r"|\bIO\.popen\b"
    r"|\bOpen3\.\w+"
    r"|\bqx\s*[^\w\s]",
    re.ASCII,
)
INLINE_QX_HEAD_RE = re.compile(r"\bqx\b", re.ASCII)
PERL_EXEC_PRIM_RE = re.compile(r"\b(?:qx|system|exec|open[23]|popen)\b", re.ASCII)
PERL_OPEN_WORD_RE = re.compile(r"\bopen\b", re.ASCII)
INLINE_GIT_WORD_RE = re.compile(r"\b[Gg][Ii][Tt]\b", re.ASCII)
INLINE_ARG_TOK_RE = re.compile(r"(?:[A-Za-z0-9_.=:/@-]|[^\x00-\x7f])+", re.ASCII)
INLINE_GIT_MAX_TAIL_BYTES = 4096
INLINE_NON_GIT_BLOCKED_OP_RE = re.compile(
    r"\bgh\b[^;\n]{0,120}(?:\bpr\b[^;\n]{0,40}\b(?:create|merge)\b|\bworkflow\b[^;\n]{0,40}\brun\b|\brun\b[^;\n]{0,40}\b(?:rerun|cancel)\b|\brelease\b[^;\n]{0,40}\b(?:create|upload)\b|\brepo\b[^;\n]{0,40}\bsync\b|\bapi\b[^;\n]{0,80}(?:post|put|patch|delete|mutation)|\balias\b[^;\n]{0,40}\b(?:set|import)\b|\bext(?:ension)?\b[^;\n]{0,40}\b(?:install|exec|upgrade|create)\b)"
    r"|\blake\b[^;\n]{0,80}(?:\bupdate\b|\bupgrade\b|--update|(?:^|[^\w-])-u(?:$|[^\w-])|--inadvisably-no-sandbox)"
    r"|\bcomparator\b[^;\n]{0,80}--inadvisably-no-sandbox",
    re.ASCII,
)
COPROC_RESERVED_WORDS = frozenset(
    {
        "{",
        "}",
        "!",
        "if",
        "then",
        "elif",
        "else",
        "fi",
        "while",
        "until",
        "for",
        "select",
        "do",
        "done",
        "case",
        "esac",
        "time",
        "coproc",
        "function",
        "[[",
        "]]",
        "in",
        "(())",
    }
)
INLINE_READONLY_GIT_SUBS = frozenset(
    {
        "status",
        "log",
        "diff",
        "show",
        "grep",
        "ls-files",
        "rev-parse",
        "rev-list",
        "cat-file",
        "ls-tree",
        "blame",
        "shortlog",
        "describe",
        "for-each-ref",
        "name-rev",
        "merge-base",
        "show-ref",
        "symbolic-ref",
        "check-ignore",
        "diff-index",
        "diff-files",
        "diff-tree",
    }
)
GRAPHQL_MUTATION_RE = re.compile(r"\bmutation\b", re.ASCII)
GRAPHQL_QUERY_START_RE = re.compile(r"^(?:\{|query(?:$|[\s({@]))", re.ASCII)

_TEXT_LEAD = r"(?:^|[\s'\"/(,=])"
_TEXT_TRAIL = r"(?:$|[\s'\"\);|&>,\]}])"

TRUST_ROOT_TOK_RULES: tuple[tuple[re.Pattern[str], str], ...] = (
    (re.compile(r"(?:^|/)internal/agentharness(?:/|$)", re.ASCII), "internal/agentharness/"),
    (re.compile(r"(?:^|/)cmd/nayutar-harness(?:/|$)", re.ASCII), "cmd/nayutar-harness/"),
    (re.compile(r"(?:^|/)scripts/agent-harness(?:/|$)", re.ASCII), "scripts/agent-harness/"),
    (re.compile(r"(?:^|/)scripts/tests(?:/|$)", re.ASCII), "scripts/tests/"),
    (re.compile(r"(?:^|/)\.claude/settings\.json$", re.ASCII), ".claude/settings.json"),
    (re.compile(r"(?:^|/)\.claude/settings\.local\.json$", re.ASCII), ".claude/settings.local.json"),
    (re.compile(r"(?:^|/)\.codex/hooks\.json$", re.ASCII), ".codex/hooks.json"),
    (re.compile(r"(?:^|/)\.agents/hooks\.json$", re.ASCII), ".agents/hooks.json"),
    (re.compile(r"(?:^|/)\.github(?:/|$)", re.ASCII), ".github/"),
    (re.compile(r"(?:^|/)core/theoremguard\.go$", re.ASCII), "core/theoremguard.go"),
    (re.compile(r"(?:^|/)core/theoremguard_test\.go$", re.ASCII), "core/theoremguard_test.go"),
    (re.compile(r"(?:^|/)core/theoremguard_fuzz_test\.go$", re.ASCII), "core/theoremguard_fuzz_test.go"),
    (re.compile(r"(?:^|/)core/doc\.go$", re.ASCII), "core/doc.go"),
    (re.compile(r"(?:^|/)core/ci_test\.go$", re.ASCII), "core/ci_test.go"),
    (re.compile(r"(?:^|/)cmd/check-protected-theorems(?:/|$)", re.ASCII), "cmd/check-protected-theorems/"),
)

TRUST_ROOT_TEXT_RULES: tuple[tuple[re.Pattern[str], str], ...] = (
    (re.compile(_TEXT_LEAD + r"internal/agentharness(?:/|" + _TEXT_TRAIL + r")", re.ASCII), "internal/agentharness/"),
    (re.compile(_TEXT_LEAD + r"cmd/nayutar-harness(?:/|" + _TEXT_TRAIL + r")", re.ASCII), "cmd/nayutar-harness/"),
    (re.compile(_TEXT_LEAD + r"scripts/agent-harness(?:/|" + _TEXT_TRAIL + r")", re.ASCII), "scripts/agent-harness/"),
    (re.compile(_TEXT_LEAD + r"scripts/tests(?:/|" + _TEXT_TRAIL + r")", re.ASCII), "scripts/tests/"),
    (re.compile(_TEXT_LEAD + r"\.claude/settings\.json" + _TEXT_TRAIL, re.ASCII), ".claude/settings.json"),
    (re.compile(_TEXT_LEAD + r"\.claude/settings\.local\.json" + _TEXT_TRAIL, re.ASCII), ".claude/settings.local.json"),
    (re.compile(_TEXT_LEAD + r"\.codex/hooks\.json" + _TEXT_TRAIL, re.ASCII), ".codex/hooks.json"),
    (re.compile(_TEXT_LEAD + r"\.agents/hooks\.json" + _TEXT_TRAIL, re.ASCII), ".agents/hooks.json"),
    (re.compile(_TEXT_LEAD + r"\.github(?:/|" + _TEXT_TRAIL + r")", re.ASCII), ".github/"),
    (re.compile(_TEXT_LEAD + r"core/theoremguard\.go" + _TEXT_TRAIL, re.ASCII), "core/theoremguard.go"),
    (re.compile(_TEXT_LEAD + r"core/theoremguard_test\.go" + _TEXT_TRAIL, re.ASCII), "core/theoremguard_test.go"),
    (re.compile(_TEXT_LEAD + r"core/theoremguard_fuzz_test\.go" + _TEXT_TRAIL, re.ASCII), "core/theoremguard_fuzz_test.go"),
    (re.compile(_TEXT_LEAD + r"core/doc\.go" + _TEXT_TRAIL, re.ASCII), "core/doc.go"),
    (re.compile(_TEXT_LEAD + r"core/ci_test\.go" + _TEXT_TRAIL, re.ASCII), "core/ci_test.go"),
    (
        re.compile(_TEXT_LEAD + r"cmd/check-protected-theorems(?:/|" + _TEXT_TRAIL + r")", re.ASCII),
        "cmd/check-protected-theorems/",
    ),
)

TRUST_ROOT_PARENT_TEXT_RULES: tuple[tuple[str, tuple[tuple[re.Pattern[str], str], ...]], ...] = (
    (
        "internal",
        ((re.compile(_TEXT_LEAD + r"agentharness(?:/|" + _TEXT_TRAIL + r")", re.ASCII), "internal/agentharness/"),),
    ),
    (
        "cmd",
        (
            (re.compile(_TEXT_LEAD + r"nayutar-harness(?:/|" + _TEXT_TRAIL + r")", re.ASCII), "cmd/nayutar-harness/"),
            (
                re.compile(_TEXT_LEAD + r"check-protected-theorems(?:/|" + _TEXT_TRAIL + r")", re.ASCII),
                "cmd/check-protected-theorems/",
            ),
        ),
    ),
    (
        "scripts",
        (
            (re.compile(_TEXT_LEAD + r"agent-harness(?:/|" + _TEXT_TRAIL + r")", re.ASCII), "scripts/agent-harness/"),
            (re.compile(_TEXT_LEAD + r"tests(?:/|" + _TEXT_TRAIL + r")", re.ASCII), "scripts/tests/"),
        ),
    ),
    (
        ".claude",
        (
            (re.compile(_TEXT_LEAD + r"settings\.json" + _TEXT_TRAIL, re.ASCII), ".claude/settings.json"),
            (re.compile(_TEXT_LEAD + r"settings\.local\.json" + _TEXT_TRAIL, re.ASCII), ".claude/settings.local.json"),
        ),
    ),
    (
        ".codex",
        ((re.compile(_TEXT_LEAD + r"hooks\.json" + _TEXT_TRAIL, re.ASCII), ".codex/hooks.json"),),
    ),
    (
        ".agents",
        ((re.compile(_TEXT_LEAD + r"hooks\.json" + _TEXT_TRAIL, re.ASCII), ".agents/hooks.json"),),
    ),
    (
        "core",
        (
            (re.compile(_TEXT_LEAD + r"theoremguard\.go" + _TEXT_TRAIL, re.ASCII), "core/theoremguard.go"),
            (re.compile(_TEXT_LEAD + r"theoremguard_test\.go" + _TEXT_TRAIL, re.ASCII), "core/theoremguard_test.go"),
            (
                re.compile(_TEXT_LEAD + r"theoremguard_fuzz_test\.go" + _TEXT_TRAIL, re.ASCII),
                "core/theoremguard_fuzz_test.go",
            ),
            (re.compile(_TEXT_LEAD + r"doc\.go" + _TEXT_TRAIL, re.ASCII), "core/doc.go"),
            (re.compile(_TEXT_LEAD + r"ci_test\.go" + _TEXT_TRAIL, re.ASCII), "core/ci_test.go"),
        ),
    ),
)


def _normpath_posix(p: str) -> str:
    if not p:
        return "."
    is_abs = p.startswith("/")
    out: list[str] = []
    for part in p.split("/"):
        if not part or part == ".":
            continue
        if part != "..":
            out.append(part)
        elif out and out[-1] != "..":
            out.pop()
        elif not is_abs:
            out.append(part)
    joined = "/".join(out)
    if is_abs:
        return "/" + joined
    return joined or "."


def _join_posix(base: str, rel: str) -> str:
    if base == "/":
        return "/" + rel
    return base + "/" + rel


def _match_trust_root_token(p: str) -> str | None:
    for pat, desc in TRUST_ROOT_TOK_RULES:
        if pat.search(p):
            return desc
    return None


def _match_trust_root_text(text: str, cwd: str) -> str | None:
    for pat, desc in TRUST_ROOT_TEXT_RULES:
        if pat.search(text):
            return desc
    if cwd:
        if (hit := _match_trust_root_token(cwd)) is not None:
            return hit
        for parent, rules in TRUST_ROOT_PARENT_TEXT_RULES:
            if cwd == parent or cwd.endswith("/" + parent):
                for pat, desc in rules:
                    if pat.search(text):
                        return desc
    return None


def _cd_target(args: list[str]) -> str | None:
    after_dd = False
    for a in args:
        if after_dd:
            return a
        if a == "--":
            after_dd = True
            continue
        if a.startswith("-") and a != "-":
            continue
        return a
    return None


def _ascii_lower(s: str) -> str:
    return "".join(chr(ord(c) + 32) if "A" <= c <= "Z" else c for c in s)


def _is_ascii_letters(s: str) -> bool:
    return bool(s) and all(("a" <= c <= "z") or ("A" <= c <= "Z") for c in s)


def _inline_git_config_arg_blocked(arg: str) -> bool:
    k = _ascii_lower(arg)
    return (
        "core.hookspath" in k
        or "commit.gpgsign" in k
        or "tag.gpgsign" in k
        or k.startswith("alias.")
        or "include.path" in k
        or (k.startswith("includeif.") and ".path" in k)
        or "core.sshcommand" in k
        or "core.fsmonitor" in k
        or "diff.external" in k
    )


def _is_ascii_word_char(ch: str) -> bool:
    return ("a" <= ch <= "z") or ("A" <= ch <= "Z") or ("0" <= ch <= "9") or ch == "_"


def _is_ascii_space_char(ch: str) -> bool:
    return ch in (" ", "\t", "\n", "\v", "\f", "\r")


def _is_ascii_alnum(ch: str) -> bool:
    return ("a" <= ch <= "z") or ("A" <= ch <= "Z") or ("0" <= ch <= "9")


def _trim_trailing_inline_delim(tok: str) -> str:
    end = len(tok)
    while end > 0 and not _is_ascii_alnum(tok[end - 1]):
        end -= 1
    return tok[:end]


def _strip_perl_line_comments(s: str) -> str:
    lines = s.split("\n")
    for idx, line in enumerate(lines):
        for i, ch in enumerate(line):
            if ch == "#" and (i == 0 or _is_ascii_space_char(line[i - 1])):
                lines[idx] = line[:i]
                break
    return "\n".join(lines)


def _perl_has_exec_prim(s: str) -> bool:
    return (
        PERL_EXEC_PRIM_RE.search(s) is not None
        or "`" in s
        or (PERL_OPEN_WORD_RE.search(s) is not None and "|" in s)
        or INLINE_EXEC_PRIM_RE.search(s) is not None
    )


def _inline_has_blocked_op(text: str) -> bool:
    return _inline_git_blocked(text) or INLINE_NON_GIT_BLOCKED_OP_RE.search(_ascii_lower(text)) is not None


def _normalize_qx_delimiters(s: str, allow_word_delim: bool) -> str:
    out: list[str] = []
    pos = 0
    n = len(s)
    while pos < n:
        m = INLINE_QX_HEAD_RE.search(s, pos)
        if m is None:
            out.append(s[pos:])
            break
        match_end = m.end()
        delim_pos = match_end
        while delim_pos < n and _is_ascii_space_char(s[delim_pos]):
            delim_pos += 1
        if delim_pos >= n:
            out.append(s[pos:])
            break
        d = s[delim_pos]
        had_space = delim_pos > match_end
        if _is_ascii_word_char(d):
            if not allow_word_delim or not had_space:
                out.append(s[pos:match_end])
                pos = match_end
                continue
        elif d in ("(", "{", "[", "<"):
            out.append(s[pos : delim_pos + 1])
            pos = delim_pos + 1
            continue
        close_pos = -1
        j = delim_pos + 1
        while j < n:
            if d != "\\" and s[j] == "\\" and j + 1 < n:
                j += 2
                continue
            if s[j] == d:
                close_pos = j
                break
            j += 1
        if close_pos >= 0:
            out.append(s[pos:delim_pos])
            out.append("(")
            out.append(s[delim_pos + 1 : close_pos])
            out.append(")")
            pos = close_pos + 1
        else:
            out.append(s[pos : delim_pos + 1])
            pos = delim_pos + 1
    return "".join(out)


def _inline_git_blocked(combined: str) -> bool:
    for m in INLINE_GIT_WORD_RE.finditer(combined):
        tail = combined[m.end() :]
        cut = len(tail)
        for sep in (";", "\n", "&", "|"):
            pos = tail.find(sep)
            if 0 <= pos < cut:
                cut = pos
        tail = tail[:cut]
        tail_bytes = tail.encode("utf-8")
        truncated = False
        if len(tail_bytes) > INLINE_GIT_MAX_TAIL_BYTES:
            truncated = True
            end = INLINE_GIT_MAX_TAIL_BYTES
            while end > 0 and (tail_bytes[end] & 0xC0) == 0x80:
                end -= 1
            tail = tail_bytes[:end].decode("utf-8")
        toks = INLINE_ARG_TOK_RE.findall(tail)
        idx = 0
        while idx < len(toks):
            t = toks[idx]
            tl = _ascii_lower(t)
            tl_trim = _trim_trailing_inline_delim(tl)
            if tl_trim == "--exec-path" or tl.startswith("--exec-path="):
                return True
            if t == "-c" and idx + 1 < len(toks):
                if _inline_git_config_arg_blocked(toks[idx + 1]):
                    return True
                idx += 2
                continue
            if t.startswith("-c") and len(t) > 2:
                if _inline_git_config_arg_blocked(t[2:]):
                    return True
                idx += 1
                continue
            if tl == "--config-env" and idx + 1 < len(toks):
                if _inline_git_config_arg_blocked(toks[idx + 1]):
                    return True
                idx += 2
                continue
            if tl.startswith("--config-env="):
                if _inline_git_config_arg_blocked(t[len("--config-env=") :]):
                    return True
                idx += 1
                continue
            if t in ("-C", "--git-dir", "--work-tree", "--namespace", "--super-prefix") and idx + 1 < len(toks):
                idx += 2
                continue
            if t.startswith("-"):
                idx += 1
                continue
            break
        if idx >= len(toks):
            if truncated:
                return True
            continue
        sub = _trim_trailing_inline_delim(_ascii_lower(toks[idx]))
        rest = toks[idx + 1 :]
        if sub in INLINE_READONLY_GIT_SUBS and (not truncated or idx + 1 < len(toks)):
            continue
        if sub in ("push", "send-pack", "http-push"):
            return True
        if sub == "subtree" and any(_trim_trailing_inline_delim(_ascii_lower(s)) == "push" for s in rest):
            return True
        if sub == "remote" and any(_trim_trailing_inline_delim(_ascii_lower(s)) in ("add", "set-url", "update") for s in rest):
            return True
        if sub == "commit":
            for s in rest:
                sl = _trim_trailing_inline_delim(_ascii_lower(s))
                if (
                    sl in ("--no-verify", "--no-gpg-sign")
                    or (sl.startswith("--gpg-sign=") and _is_falsy(sl[len("--gpg-sign=") :]))
                    or (s.startswith("-") and not s.startswith("--") and "n" in s[1:])
                ):
                    return True
        if sub == "merge" and any(_trim_trailing_inline_delim(_ascii_lower(s)) == "--no-verify" for s in rest):
            return True
        if sub == "config" and any(_inline_git_config_arg_blocked(s) for s in rest):
            return True
        if truncated:
            return True
    return False


@dataclass
class _Tok:
    kind: str
    value: str
    heredoc: str = ""
    quoted: bool = False
    has_shell_expansion: bool = False
    expansion_before_eq: bool = False
    has_unquoted_glob: bool = False
    has_unquoted_brace: bool = False
    has_locale_quote: bool = False
    has_process_subst: bool = False


def _decision(reason: str) -> dict[str, Any]:
    return {
        "hookSpecificOutput": {
            "hookEventName": "PreToolUse",
            "permissionDecision": "deny",
            "permissionDecisionReason": reason,
        }
    }


def _is_ascii_digits(s: str) -> bool:
    return bool(s) and all("0" <= c <= "9" for c in s)


def _is_shell_expansion_start(ch: str) -> bool:
    return ("A" <= ch <= "Z") or ("a" <= ch <= "z") or ("0" <= ch <= "9") or ch in "_{(@*?#$-!"


def _is_hex_digit(ch: str) -> bool:
    return ("0" <= ch <= "9") or ("a" <= ch <= "f") or ("A" <= ch <= "F")


def _hex_val(ch: str) -> int:
    if "0" <= ch <= "9":
        return ord(ch) - ord("0")
    if "a" <= ch <= "f":
        return ord(ch) - ord("a") + 10
    return ord(ch) - ord("A") + 10


def _decode_ansi_c_quote(text: str, start: int) -> tuple[str, int, str]:
    i = start + 2
    n = len(text)
    buf: list[str] = []
    simple_escapes = {
        "a": "\a",
        "b": "\b",
        "e": "\x1b",
        "E": "\x1b",
        "f": "\f",
        "n": "\n",
        "r": "\r",
        "t": "\t",
        "v": "\v",
        "\\": "\\",
        "'": "'",
        '"': '"',
        "?": "?",
    }
    while i < n and text[i] != "'":
        ch = text[i]
        if ch != "\\":
            buf.append(ch)
            i += 1
            continue
        if i + 1 >= n:
            return "", n, "unterminated ANSI-C quote"
        esc = text[i + 1]
        if esc in simple_escapes:
            buf.append(simple_escapes[esc])
            i += 2
        elif "0" <= esc <= "7":
            v = 0
            j = i + 1
            count = 0
            while count < 3 and j < n and "0" <= text[j] <= "7":
                v = v * 8 + (ord(text[j]) - ord("0"))
                j += 1
                count += 1
            if (v & 0xFF) == 0:
                return "", j, "invalid ANSI-C escape"
            buf.append(chr(v & 0xFF))
            i = j
        elif esc == "x":
            v = 0
            j = i + 2
            digits = 0
            while digits < 2 and j < n and _is_hex_digit(text[j]):
                v = v * 16 + _hex_val(text[j])
                j += 1
                digits += 1
            if digits == 0 or (v & 0xFF) == 0:
                return "", j, "invalid ANSI-C escape"
            buf.append(chr(v & 0xFF))
            i = j
        elif esc in ("u", "U"):
            max_digits = 4 if esc == "u" else 8
            v = 0
            j = i + 2
            digits = 0
            while digits < max_digits and j < n and _is_hex_digit(text[j]):
                v = v * 16 + _hex_val(text[j])
                j += 1
                digits += 1
            if digits == 0 or v == 0 or v > 0x10FFFF or (0xD800 <= v <= 0xDFFF):
                return "", j, "invalid ANSI-C escape"
            buf.append(chr(v))
            i = j
        elif esc == "c":
            if i + 2 >= n:
                return "", n, "invalid ANSI-C escape"
            ctrl = text[i + 2]
            if (ord(ctrl) & 0x1F) == 0:
                return "", i + 3, "invalid ANSI-C escape"
            if ctrl == "\\" and i + 3 < n and text[i + 3] == "\\":
                buf.append(chr(ord(ctrl) & 0x1F))
                i += 4
            else:
                buf.append(chr(ord(ctrl) & 0x1F))
                i += 3
        else:
            buf.append("\\")
            buf.append(esc)
            i += 2
    if i >= n or text[i] != "'":
        return "", n, "unterminated ANSI-C quote"
    return "".join(buf), i + 1, ""


_CASE_WAIT_WORD = 0
_CASE_WAIT_IN = 1
_CASE_IN_PATTERN = 2
_CASE_IN_BODY = 3


def _is_shell_word_sep(ch: str) -> bool:
    return ch in " \t\r\n;&|()<>"


def _skip_double_quoted_in_subst(text: str, i: int) -> tuple[int, bool]:
    n = len(text)
    while i < n and text[i] != '"':
        ch = text[i]
        if ch == "\\" and i + 1 < n:
            i += 2
            continue
        if text[i : i + 3] == "$((":
            dummy: list[str] = []
            next_i, matched, err_msg = _scan_arith_strict(text, i, 3, True, dummy)
            if err_msg:
                return next_i, False
            if matched:
                i = next_i
                continue
        if text[i : i + 2] == "$(":
            _, next_i, ok = _extract_dollar_paren_strict(text, i)
            if not ok:
                return next_i, False
            i = next_i
            continue
        if ch == "`":
            _, next_i, ok = _extract_backtick_strict(text, i)
            if not ok:
                return next_i, False
            i = next_i
            continue
        i += 1
    if i >= n:
        return n, False
    return i + 1, True


def _extract_dollar_paren_strict(text: str, start: int) -> tuple[str, int, bool]:
    depth = 1
    i = start + 2
    n = len(text)
    cmd_pos = True
    prev_open_paren = False
    # Each entry: [entry_depth, state, pat_start]
    case_stack: list[list[int]] = []

    def in_case_pattern() -> bool:
        return bool(case_stack) and case_stack[-1][1] == _CASE_IN_PATTERN and depth == case_stack[-1][0]

    def in_case_body() -> bool:
        return bool(case_stack) and case_stack[-1][1] == _CASE_IN_BODY and depth == case_stack[-1][0]

    while i < n and depth > 0:
        ch = text[i]
        if ch in (" ", "\t", "\r"):
            i += 1
            continue
        if ch == "\n":
            cmd_pos = True
            prev_open_paren = False
            i += 1
            continue
        if ch == "#" and (i == start + 2 or _is_shell_word_sep(text[i - 1])):
            prev_open_paren = False
            nl = text.find("\n", i)
            i = n if nl == -1 else nl
            continue
        if text[i : i + 3] == ";;&":
            if in_case_body():
                case_stack[-1][1] = _CASE_IN_PATTERN
                case_stack[-1][2] = 1
            cmd_pos = True
            prev_open_paren = False
            i += 3
            continue
        if text[i : i + 2] in (";;", ";&"):
            if in_case_body():
                case_stack[-1][1] = _CASE_IN_PATTERN
                case_stack[-1][2] = 1
            cmd_pos = True
            prev_open_paren = False
            i += 2
            continue
        if text[i : i + 2] in ("&&", "||", "|&"):
            cmd_pos = True
            prev_open_paren = False
            i += 2
            continue
        if ch in (";", "&", "|"):
            if not (ch == "|" and in_case_pattern()):
                cmd_pos = True
            prev_open_paren = False
            i += 1
            continue
        if ch == "(":
            if in_case_pattern() and case_stack[-1][2]:
                case_stack[-1][2] = 0
                prev_open_paren = False
                i += 1
                continue
            depth += 1
            cmd_pos = True
            prev_open_paren = True
            i += 1
            continue
        if ch == ")":
            if in_case_pattern():
                case_stack[-1][1] = _CASE_IN_BODY
                case_stack[-1][2] = 0
                cmd_pos = True
                prev_open_paren = False
                i += 1
                continue
            depth -= 1
            if depth == 0:
                return text[start + 2 : i], i + 1, True
            cmd_pos = prev_open_paren
            prev_open_paren = False
            i += 1
            continue
        if text[i : i + 2] in ("<(", ">("):
            _, next_i, ok = _extract_dollar_paren_strict(text, i)
            if not ok:
                return "", next_i, False
            cmd_pos = False
            prev_open_paren = False
            i = next_i
            continue
        if ch in ("<", ">"):
            prev_open_paren = False
            i += 1
            continue

        prev_open_paren = False

        word_start = i
        plain = True
        while i < n and not _is_shell_word_sep(text[i]):
            c = text[i]
            if c == "\\" and i + 1 < n:
                plain = False
                i += 2
                continue
            if text[i : i + 2] == "$'":
                plain = False
                _, next_i, err_msg = _decode_ansi_c_quote(text, i)
                if err_msg:
                    return "", next_i, False
                i = next_i
                continue
            if text[i : i + 2] == '$"':
                plain = False
                next_i, ok = _skip_double_quoted_in_subst(text, i + 2)
                if not ok:
                    return "", next_i, False
                i = next_i
                continue
            if c == "'":
                plain = False
                end = text.find("'", i + 1)
                if end == -1:
                    return "", n, False
                i = end + 1
                continue
            if c == '"':
                plain = False
                next_i, ok = _skip_double_quoted_in_subst(text, i + 1)
                if not ok:
                    return "", next_i, False
                i = next_i
                continue
            if text[i : i + 3] == "$((":
                plain = False
                dummy: list[str] = []
                next_i, matched, err_msg = _scan_arith_strict(text, i, 3, True, dummy)
                if err_msg:
                    return "", next_i, False
                if matched:
                    i = next_i
                    continue
            if text[i : i + 2] == "$(":
                plain = False
                _, next_i, ok = _extract_dollar_paren_strict(text, i)
                if not ok:
                    return "", next_i, False
                i = next_i
                continue
            if c == "`":
                plain = False
                _, next_i, ok = _extract_backtick_strict(text, i)
                if not ok:
                    return "", next_i, False
                i = next_i
                continue
            i += 1

        word_text = text[word_start:i]
        if case_stack and depth == case_stack[-1][0]:
            top = case_stack[-1]
            if top[1] == _CASE_WAIT_WORD:
                top[1] = _CASE_WAIT_IN
                cmd_pos = False
            elif top[1] == _CASE_WAIT_IN:
                if plain and word_text == "in":
                    top[1] = _CASE_IN_PATTERN
                    top[2] = 1
                    cmd_pos = False
            elif top[1] == _CASE_IN_PATTERN:
                if plain and word_text == "esac" and top[2]:
                    case_stack.pop()
                    cmd_pos = True
                else:
                    top[2] = 0
            elif top[1] == _CASE_IN_BODY:
                if plain and cmd_pos and word_text == "esac":
                    case_stack.pop()
                    cmd_pos = True
                elif plain and cmd_pos and word_text == "case":
                    case_stack.append([depth, _CASE_WAIT_WORD, 0])
                    cmd_pos = False
                elif plain and cmd_pos and word_text in ("{", "!", "if", "then", "elif", "else", "while", "until", "do", "time", "coproc"):
                    cmd_pos = True
                else:
                    cmd_pos = False
        else:
            if plain and cmd_pos and word_text == "case":
                case_stack.append([depth, _CASE_WAIT_WORD, 0])
                cmd_pos = False
            elif plain and cmd_pos and word_text in ("{", "!", "if", "then", "elif", "else", "while", "until", "do", "time", "coproc"):
                cmd_pos = True
            else:
                cmd_pos = False

    return text[min(start + 2, n) : min(i, n)], i, False


def _extract_dollar_paren(text: str, start: int) -> tuple[str, int]:
    body, next_i, _ = _extract_dollar_paren_strict(text, start)
    return body, next_i


def _extract_backtick_strict(text: str, start: int) -> tuple[str, int, bool]:
    i = start + 1
    n = len(text)
    buf: list[str] = []
    while i < n:
        ch = text[i]
        if ch == "\\" and i + 1 < n and text[i + 1] in ("\\", "`", "$"):
            buf.append(text[i + 1])
            i += 2
            continue
        if ch == "`":
            return "".join(buf), i + 1, True
        buf.append(ch)
        i += 1
    return "".join(buf), i, False


def _extract_backtick(text: str, start: int) -> tuple[str, int]:
    body, next_i, _ = _extract_backtick_strict(text, start)
    return body, next_i


def _scan_arith_strict(
    text: str, start: int, offset: int, allow_backtrack: bool, subcommands: list[str]
) -> tuple[int, bool, str]:
    i = start + offset
    n = len(text)
    paren_depth = 0
    in_sq = False
    in_dq = False
    local_subs: list[str] = []
    while i < n:
        ch = text[i]
        if in_sq:
            if ch == "'":
                in_sq = False
            i += 1
        elif in_dq:
            if ch == "\\" and i + 1 < n:
                i += 2
                continue
            if text[i : i + 3] == "$((":
                next_i, matched, err_msg = _scan_arith_strict(text, i, 3, True, local_subs)
                if err_msg:
                    return next_i, False, err_msg
                if matched:
                    i = next_i
                    continue
            if text[i : i + 2] == "$(":
                inner, next_i, ok = _extract_dollar_paren_strict(text, i)
                if not ok:
                    return next_i, False, "unterminated command substitution"
                local_subs.append(inner)
                i = next_i
                continue
            if ch == "`":
                inner, next_i, ok = _extract_backtick_strict(text, i)
                if not ok:
                    return next_i, False, "unterminated backtick"
                local_subs.append(inner)
                i = next_i
                continue
            if ch == '"':
                in_dq = False
            i += 1
        else:
            if ch == "\\" and i + 1 < n:
                i += 2
                continue
            if text[i : i + 3] == "$((":
                next_i, matched, err_msg = _scan_arith_strict(text, i, 3, True, local_subs)
                if err_msg:
                    return next_i, False, err_msg
                if matched:
                    i = next_i
                    continue
            if text[i : i + 2] == "$(":
                inner, next_i, ok = _extract_dollar_paren_strict(text, i)
                if not ok:
                    return next_i, False, "unterminated command substitution"
                local_subs.append(inner)
                i = next_i
                continue
            if ch == "`":
                inner, next_i, ok = _extract_backtick_strict(text, i)
                if not ok:
                    return next_i, False, "unterminated backtick"
                local_subs.append(inner)
                i = next_i
                continue
            if text[i : i + 2] == "$'":
                _, next_i, err_msg = _decode_ansi_c_quote(text, i)
                if err_msg:
                    return next_i, False, err_msg
                i = next_i
                continue
            if ch == "'":
                in_sq = True
                i += 1
                continue
            if ch == '"':
                in_dq = True
                i += 1
                continue
            if ch == "(":
                paren_depth += 1
                i += 1
                continue
            if ch == ")":
                if paren_depth > 0:
                    paren_depth -= 1
                    i += 1
                    continue
                if i + 1 < n and text[i + 1] == ")":
                    subcommands.extend(local_subs)
                    return i + 2, True, ""
                if allow_backtrack:
                    return start, False, ""
                i += 1
                continue
            i += 1
    return n, False, "unterminated arithmetic expansion"


def _read_heredoc_delim_strict(text: str, pos: int) -> tuple[str, int, bool]:
    n = len(text)
    while pos < n and text[pos] in (" ", "\t"):
        pos += 1
    delim: list[str] = []
    while pos < n and text[pos] not in (" ", "\t", "\r", "\n", ";", "&", "|", "(", ")"):
        ch = text[pos]
        if ch in ("'", '"'):
            quote = ch
            pos += 1
            while pos < n and text[pos] != quote:
                delim.append(text[pos])
                pos += 1
            if pos >= n:
                return "", pos, False
            pos += 1
        elif ch == "\\" and pos + 1 < n:
            delim.append(text[pos + 1])
            pos += 2
        else:
            delim.append(ch)
            pos += 1
    d = "".join(delim)
    return d, pos, bool(d)


def _read_heredoc_delim(text: str, pos: int) -> tuple[str, int]:
    d, next_pos, _ = _read_heredoc_delim_strict(text, pos)
    return d, next_pos


def _lex_shell_strict(command: str) -> tuple[list[_Tok], list[str], str]:
    tokens: list[_Tok] = []
    subcommands: list[str] = []
    buf: list[str] = []
    quoted = False
    has_shell_expansion = False
    expansion_before_eq = False
    seen_eq = False
    has_unquoted_glob = False
    has_unquoted_brace = False
    has_locale_quote = False
    has_process_subst = False
    prev_unquoted_dollar = False
    pending_heredocs: list[tuple[str, bool, int]] = []
    i = 0
    n = len(command)

    def mark_expansion() -> None:
        nonlocal has_shell_expansion, expansion_before_eq
        has_shell_expansion = True
        if not seen_eq:
            expansion_before_eq = True

    def write_str(s: str) -> None:
        nonlocal seen_eq
        if "=" in s:
            seen_eq = True
        buf.append(s)

    def flush_word() -> None:
        nonlocal quoted, has_shell_expansion, expansion_before_eq, seen_eq
        nonlocal has_unquoted_glob, has_unquoted_brace, has_locale_quote, has_process_subst, prev_unquoted_dollar
        if buf or quoted:
            tokens.append(
                _Tok(
                    kind="word",
                    value="".join(buf),
                    quoted=quoted,
                    has_shell_expansion=has_shell_expansion,
                    expansion_before_eq=expansion_before_eq,
                    has_unquoted_glob=has_unquoted_glob,
                    has_unquoted_brace=has_unquoted_brace,
                    has_locale_quote=has_locale_quote,
                    has_process_subst=has_process_subst,
                )
            )
            buf.clear()
            quoted = False
            has_shell_expansion = False
            expansion_before_eq = False
            seen_eq = False
            has_unquoted_glob = False
            has_unquoted_brace = False
            has_locale_quote = False
            has_process_subst = False
        prev_unquoted_dollar = False

    def handle_subst(pos: int) -> tuple[int, str]:
        if command[pos] == "`":
            inner, next_i, ok = _extract_backtick_strict(command, pos)
            if not ok:
                return next_i, "unterminated backtick"
            mark_expansion()
            subcommands.append(inner)
            write_str(command[pos:next_i])
            return next_i, ""
        inner, next_i, ok = _extract_dollar_paren_strict(command, pos)
        if not ok:
            return next_i, "unterminated command substitution"
        mark_expansion()
        subcommands.append(inner)
        write_str(command[pos:next_i])
        return next_i, ""

    def lex_double_quoted(pos: int) -> tuple[int, str]:
        while pos < n and command[pos] != '"':
            c = command[pos]
            if c == "\\" and pos + 1 < n and command[pos + 1] in ('"', "\\", "$", "`", "\n"):
                if command[pos + 1] != "\n":
                    write_str(command[pos + 1])
                pos += 2
                continue
            if command[pos : pos + 3] == "$((":
                next_i, matched, err_msg = _scan_arith_strict(command, pos, 3, True, subcommands)
                if err_msg:
                    return next_i, err_msg
                if matched:
                    mark_expansion()
                    write_str(command[pos:next_i])
                    pos = next_i
                    continue
            if command[pos : pos + 2] == "$(" or c == "`":
                next_i, err_msg = handle_subst(pos)
                if err_msg:
                    return next_i, err_msg
                pos = next_i
                continue
            if c == "$":
                if pos + 1 < n and _is_shell_expansion_start(command[pos + 1]):
                    mark_expansion()
                write_str(c)
                pos += 1
                continue
            write_str(c)
            pos += 1
        if pos >= n:
            return n, "unterminated double quote"
        return pos + 1, ""

    while i < n:
        ch = command[i]

        if ch == "\n":
            flush_word()
            tokens.append(_Tok("op", "\n"))
            i += 1
            if pending_heredocs:
                for delim, strip_tabs, tok_idx in pending_heredocs:
                    body_lines: list[str] = []
                    found = False
                    while i < n:
                        nl = command.find("\n", i)
                        if nl == -1:
                            line = command[i:]
                            i = n
                        else:
                            line = command[i:nl]
                            i = nl + 1
                        line_clean = line.rstrip("\r")
                        cmp_line = line_clean.lstrip("\t") if strip_tabs else line_clean
                        if delim and cmp_line == delim:
                            found = True
                            break
                        body_lines.append(line_clean)
                    if not found:
                        return [], [], "unterminated heredoc"
                    tokens[tok_idx].heredoc = "\n".join(body_lines)
                pending_heredocs.clear()
            continue

        if ch in (" ", "\t", "\r"):
            flush_word()
            i += 1
            continue

        if ch == "#" and not buf and not quoted:
            nl = command.find("\n", i)
            i = n if nl == -1 else nl
            continue

        if ch == "\\":
            prev_unquoted_dollar = False
            if i + 1 >= n:
                i += 1
            elif command[i + 1] == "\n":
                i += 2
            else:
                write_str(command[i + 1])
                quoted = True
                i += 2
            continue

        if command[i : i + 2] == "$'":
            prev_unquoted_dollar = False
            quoted = True
            decoded, next_i, err_msg = _decode_ansi_c_quote(command, i)
            if err_msg:
                return [], [], err_msg
            write_str(decoded)
            i = next_i
            continue

        if command[i : i + 2] == '$"':
            prev_unquoted_dollar = False
            quoted = True
            has_locale_quote = True
            next_i, err_msg = lex_double_quoted(i + 2)
            if err_msg:
                return [], [], err_msg
            i = next_i
            continue

        if ch == "'":
            prev_unquoted_dollar = False
            quoted = True
            i += 1
            end = command.find("'", i)
            if end == -1:
                return [], [], "unterminated single quote"
            write_str(command[i:end])
            i = end + 1
            continue

        if ch == '"':
            prev_unquoted_dollar = False
            quoted = True
            next_i, err_msg = lex_double_quoted(i + 1)
            if err_msg:
                return [], [], err_msg
            i = next_i
            continue

        if command[i : i + 3] == "$((":
            prev_unquoted_dollar = False
            next_i, matched, err_msg = _scan_arith_strict(command, i, 3, True, subcommands)
            if err_msg:
                return [], [], err_msg
            if matched:
                mark_expansion()
                write_str(command[i:next_i])
                i = next_i
                continue

        if command[i : i + 2] == "$(" or ch == "`":
            prev_unquoted_dollar = False
            next_i, err_msg = handle_subst(i)
            if err_msg:
                return [], [], err_msg
            i = next_i
            continue

        if command[i : i + 2] in ("<(", ">("):
            prev_unquoted_dollar = False
            inner, next_i, ok = _extract_dollar_paren_strict(command, i)
            if not ok:
                return [], [], "unterminated command substitution"
            has_process_subst = True
            subcommands.append(inner)
            write_str(command[i:next_i])
            i = next_i
            continue

        if ch == "&" and i + 1 < n and command[i + 1] == ">":
            flush_word()
            if command[i : i + 3] == "&>>":
                tokens.append(_Tok("redir", "&>>"))
                i += 3
            else:
                tokens.append(_Tok("redir", "&>"))
                i += 2
            continue

        if ch in (">", "<"):
            fd_prefix = ""
            if not quoted and _is_ascii_digits("".join(buf)):
                fd_prefix = "".join(buf)
                buf.clear()
                seen_eq = False
                prev_unquoted_dollar = False
            else:
                flush_word()
            if command[i : i + 3] == "<<<":
                tokens.append(_Tok("redir", fd_prefix + "<<<"))
                i += 3
            elif command[i : i + 2] == "<<":
                strip_tabs = command[i : i + 3] == "<<-"
                op_str = "<<-" if strip_tabs else "<<"
                delim, i, ok = _read_heredoc_delim_strict(command, i + len(op_str))
                if not ok:
                    return [], [], "unterminated heredoc"
                pending_heredocs.append((delim, strip_tabs, len(tokens)))
                tokens.append(_Tok("redir", fd_prefix + op_str))
            elif command[i : i + 2] in (">>", ">|", ">&", "<>", "<&"):
                tokens.append(_Tok("redir", fd_prefix + command[i : i + 2]))
                i += 2
            else:
                tokens.append(_Tok("redir", fd_prefix + ch))
                i += 1
            continue

        if not buf and not quoted and command[i : i + 2] == "((":
            next_i, matched, err_msg = _scan_arith_strict(command, i, 2, True, subcommands)
            if err_msg:
                return [], [], err_msg
            if matched:
                tokens.append(_Tok("word", "(())"))
                i = next_i
            else:
                tokens.append(_Tok("op", "("))
                i += 1
            continue

        if ch in (";", "|", "&", "(", ")"):
            flush_word()
            if command[i : i + 3] == ";;&":
                tokens.append(_Tok("op", ";;&"))
                i += 3
            elif command[i : i + 2] in (";;", ";&", "&&", "||", "|&"):
                tokens.append(_Tok("op", command[i : i + 2]))
                i += 2
            else:
                tokens.append(_Tok("op", ch))
                i += 1
            continue

        if ch == "$" and i + 1 < n and _is_shell_expansion_start(command[i + 1]):
            mark_expansion()
        if ch in "*?[{":
            has_unquoted_glob = True
        if ch == "{" and not prev_unquoted_dollar:
            has_unquoted_brace = True
        prev_unquoted_dollar = ch == "$"
        write_str(ch)
        i += 1

    if pending_heredocs:
        return [], [], "unterminated heredoc"
    flush_word()
    return tokens, subcommands, ""


def _lex_shell(command: str) -> tuple[list[_Tok], list[str]]:
    toks, subs, _ = _lex_shell_strict(command)
    return toks, subs


def _is_write_redir(op: str, target: str) -> bool:
    base_op = op.lstrip("0123456789")
    if base_op in WRITE_REDIR_OPS:
        return True
    if op == ">&" and target != "-" and not _is_ascii_digits(target):
        return True
    return False


def _is_forbidden_env_var(name: str) -> bool:
    if name in FORBIDDEN_ENV_VARS:
        return True
    return name.startswith("GIT_CONFIG_KEY_") or name.startswith("GIT_CONFIG_VALUE_")


def _is_dynamic_subcommand(t: _Tok) -> bool:
    return t.has_shell_expansion or t.has_unquoted_glob


def _check_watched_token(t: _Tok) -> str | None:
    if t.has_locale_quote:
        return _parse_fail_reason("locale-translated quote in command position")
    if _is_dynamic_subcommand(t):
        return DYNAMIC_SUBCOMMAND_REASON
    return None


@dataclass
class _UnwrapResult:
    rest: list[_Tok]
    assignments: list[tuple[str, str]] | None = None
    via_xargs: bool = False
    xargs_replace_str: str = ""
    sudo_shell: bool = False
    sudo_shell_script: str = ""
    sudo_shell_has_proc_subst: bool = False
    has_env_split: bool = False
    env_split_str: str = ""
    env_split_rest: list[_Tok] | None = None
    deny_reason: str | None = None


def _unwrap_wrapper_tokens(words: list[_Tok]) -> _UnwrapResult:
    res = _UnwrapResult(rest=[], assignments=[])
    i = 0
    n = len(words)

    while i < n:
        w = words[i]
        if not w.quoted and w.value in (
            "{",
            "}",
            "!",
            "if",
            "then",
            "elif",
            "else",
            "fi",
            "while",
            "until",
            "do",
            "done",
        ):
            i += 1
            continue
        if not w.quoted and w.value == "function":
            i += 1
            if i < n and (words[i].quoted or words[i].value != "{"):
                i += 1
            continue
        if not w.quoted and w.value == "coproc":
            i += 1
            if (
                i + 1 < n
                and not words[i].quoted
                and words[i].value not in COPROC_RESERVED_WORDS
                and not words[i + 1].quoted
                and words[i + 1].value in ("{", "if", "while", "until", "for", "select", "case")
            ):
                i += 1
            continue
        if ASSIGNMENT_RE.match(w.value):
            name, val = w.value.split("=", 1)
            if _is_forbidden_env_var(name):
                res.deny_reason = _env_injection_reason(name)
                return res
            assert res.assignments is not None
            res.assignments.append((name, val))
            i += 1
            continue
        if w.has_shell_expansion or w.has_locale_quote or (w.has_unquoted_glob and w.value not in ("[", "[[")):
            break

        base = os.path.basename(w.value)
        if base == "env":
            i += 1
            while i < n:
                cur = words[i].value
                if ASSIGNMENT_RE.match(cur):
                    name = cur.split("=", 1)[0]
                    if _is_forbidden_env_var(name):
                        res.deny_reason = _env_injection_reason(name)
                        return res
                    i += 1
                elif cur in ("-u", "-C", "--unset", "--chdir", "-a", "--argv0"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                elif cur in ("-S", "--split-string"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    res.has_env_split = True
                    res.env_split_str = words[i + 1].value
                    res.env_split_rest = words[i + 2 :]
                    return res
                elif cur.startswith("--split-string="):
                    res.has_env_split = True
                    res.env_split_str = cur.split("=", 1)[1]
                    res.env_split_rest = words[i + 1 :]
                    return res
                elif cur.startswith("-S") and len(cur) > 2:
                    res.has_env_split = True
                    res.env_split_str = cur[2:]
                    res.env_split_rest = words[i + 1 :]
                    return res
                elif cur == "--":
                    i += 1
                    break
                elif cur.startswith("-"):
                    i += 1
                else:
                    break
            continue
        if base == "command":
            i += 1
            while i < n and words[i].value.startswith("-"):
                flag = words[i].value
                if flag == "--":
                    i += 1
                    break
                if "v" in flag or "V" in flag:
                    return res
                i += 1
            continue
        if base in ("builtin", "nohup"):
            i += 1
            if i < n and words[i].value == "--":
                i += 1
            continue
        if base == "exec":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur == "-a":
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                elif not cur.startswith("--") and len(cur) > 1:
                    cluster = cur[1:]
                    for k, ch in enumerate(cluster):
                        if ch == "a":
                            if k == len(cluster) - 1:
                                if i + 1 >= n:
                                    res.deny_reason = _parse_fail_reason("malformed wrapper options")
                                    return res
                                i += 1
                            break
                    i += 1
                else:
                    i += 1
            continue
        if base == "time":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("-f", "--format", "-o", "--output"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                else:
                    i += 1
            continue
        if base == "nice":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("-n", "--adjustment"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                else:
                    i += 1
            continue
        if base == "timeout":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("-k", "-s", "--kill-after", "--signal"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                elif not cur.startswith("--") and len(cur) > 1:
                    cluster = cur[1:]
                    for k, ch in enumerate(cluster):
                        if ch in ("k", "s"):
                            if k == len(cluster) - 1:
                                if i + 1 >= n:
                                    res.deny_reason = _parse_fail_reason("malformed wrapper options")
                                    return res
                                i += 1
                            break
                    i += 1
                else:
                    i += 1
            if i >= n:
                res.deny_reason = _parse_fail_reason("malformed wrapper options")
                return res
            i += 1
            continue
        if base == "sudo":
            i += 1
            shell_mode = False
            sudo_arg_flags = {
                "-u",
                "-g",
                "-C",
                "-D",
                "-h",
                "-p",
                "-r",
                "-t",
                "-U",
                "-T",
                "-R",
                "--user",
                "--group",
                "--close-from",
                "--chdir",
                "--host",
                "--prompt",
                "--role",
                "--type",
                "--other-user",
                "--command-timeout",
                "--chroot",
            }
            while i < n:
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if ASSIGNMENT_RE.match(cur):
                    name = cur.split("=", 1)[0]
                    if _is_forbidden_env_var(name):
                        res.deny_reason = _env_injection_reason(name)
                        return res
                    i += 1
                elif cur in sudo_arg_flags:
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                elif cur.startswith("--"):
                    if cur in ("--login", "--shell"):
                        shell_mode = True
                    i += 1
                elif cur.startswith("-") and len(cur) > 1:
                    cluster = cur[1:]
                    for k, ch in enumerate(cluster):
                        if ch in ("i", "s"):
                            shell_mode = True
                        if ch in "ugCDhprtUTR":
                            if k == len(cluster) - 1:
                                if i + 1 >= n:
                                    res.deny_reason = _parse_fail_reason("malformed wrapper options")
                                    return res
                                i += 1
                            break
                    i += 1
                else:
                    break
            if shell_mode:
                res.sudo_shell = True
                if i < n:
                    res.sudo_shell_has_proc_subst = any(t.has_process_subst for t in words[i:])
                    res.sudo_shell_script = " ".join(t.value for t in words[i:])
                return res
            continue
        if base == "doas":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("-u", "-C", "-a"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                else:
                    i += 1
            continue
        if base in ("setsid", "unbuffer"):
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                i += 1
            continue
        if base == "stdbuf":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("-i", "-o", "-e", "--input", "--output", "--error"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                else:
                    i += 1
            continue
        if base == "chroot":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("--userspec", "--groups"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                else:
                    i += 1
            if i >= n:
                res.deny_reason = _parse_fail_reason("malformed wrapper options")
                return res
            i += 1
            continue
        if base == "ionice":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("-c", "--class", "-n", "--classdata", "-p", "-P", "-u"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                else:
                    i += 1
            continue
        if base == "taskset":
            i += 1
            has_list = False
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("-c", "--cpu-list"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    has_list = True
                    i += 2
                elif cur.startswith("--cpu-list=") or (cur.startswith("-c") and len(cur) > 2):
                    has_list = True
                    i += 1
                else:
                    i += 1
            if not has_list:
                if i >= n:
                    res.deny_reason = _parse_fail_reason("malformed wrapper options")
                    return res
                i += 1
            continue
        if base == "chrt":
            i += 1
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur in ("-T", "--sched-runtime", "-D", "--sched-deadline", "-P", "--sched-period"):
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                else:
                    i += 1
            if i >= n:
                res.deny_reason = _parse_fail_reason("malformed wrapper options")
                return res
            i += 1
            continue
        if base == "xargs":
            res.via_xargs = True
            i += 1
            xargs_arg_flags = {
                "-n",
                "-L",
                "-P",
                "-d",
                "-a",
                "-s",
                "-E",
                "--max-args",
                "--max-lines",
                "--max-procs",
                "--delimiter",
                "--arg-file",
                "--max-chars",
                "--eof",
            }
            while i < n and words[i].value.startswith("-"):
                cur = words[i].value
                if cur == "--":
                    i += 1
                    break
                if cur == "-I":
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    res.xargs_replace_str = words[i + 1].value
                    i += 2
                elif cur.startswith("-I") and len(cur) > 2:
                    res.xargs_replace_str = cur[2:]
                    i += 1
                elif cur in ("-i", "--replace"):
                    res.xargs_replace_str = "{}"
                    i += 1
                elif cur.startswith("-i") and len(cur) > 2:
                    res.xargs_replace_str = cur[2:]
                    i += 1
                elif cur.startswith("--replace="):
                    rep = cur[len("--replace=") :]
                    res.xargs_replace_str = rep if rep else "{}"
                    i += 1
                elif cur in xargs_arg_flags:
                    if i + 1 >= n:
                        res.deny_reason = _parse_fail_reason("malformed wrapper options")
                        return res
                    i += 2
                else:
                    i += 1
            continue
        break

    res.rest = words[i:]
    return res


def _is_var_name_char(ch: str, first: bool) -> bool:
    if ("A" <= ch <= "Z") or ("a" <= ch <= "z") or ch == "_":
        return True
    return (not first) and ("0" <= ch <= "9")


def _is_valid_var_name(s: str) -> bool:
    return bool(s) and _is_var_name_char(s[0], True) and all(_is_var_name_char(ch, False) for ch in s[1:])


def _expand_shell_vars(s: str, vars_map: dict[str, str] | None) -> str:
    if not vars_map or "$" not in s:
        return s
    out: list[str] = []
    i = 0
    n = len(s)
    while i < n:
        if s[i] == "$" and i + 1 < n:
            if s[i + 1] == "{":
                close_pos = s.find("}", i + 2)
                if close_pos > i + 2:
                    name = s[i + 2 : close_pos]
                    if _is_valid_var_name(name) and name in vars_map:
                        out.append(vars_map[name])
                        i = close_pos + 1
                        continue
            elif _is_var_name_char(s[i + 1], True):
                end = i + 2
                while end < n and _is_var_name_char(s[end], False):
                    end += 1
                name = s[i + 1 : end]
                if name in vars_map:
                    out.append(vars_map[name])
                    i = end
                    continue
        out.append(s[i])
        i += 1
    return "".join(out)


PROTECTED_ANCESTOR_DIRS = frozenset(
    {"spec", "spec/Nayutar", "internal", "cmd", "scripts", ".claude", ".codex", ".agents", "core"}
)


def _resolve_cwd_dir(base: str, target: str) -> str:
    t = target.replace("\\", "/")
    if t.startswith("/"):
        return _normpath_posix(t)
    if t.startswith("~"):
        exp, ok = _expand_home_tilde(t)
        return _normpath_posix(exp) if ok else ""
    if t.startswith("$"):
        return _normpath_posix(t)
    if base:
        return _normpath_posix(_join_posix(base, t))
    return _normpath_posix(t)


def _check_protected_dir_token_core(
    raw_token: str,
    cwd_in_spec: bool,
    cwd_in_statements: bool,
    cwd_in_nayutar: bool,
    boundary: list[Path],
    dynamic_models: frozenset[str],
    dynamic_err: str | None,
    repo_roots: tuple[Path, ...],
    closure_cache: dict[Path, tuple[frozenset[str], str | None]],
    cwd: str = "",
) -> str | None:
    tok = raw_token.strip()
    if not tok or tok in ("/dev/null", "-"):
        return None
    eff_cwd = cwd if cwd else os.getcwd().replace("\\", "/")
    if tok in ("$PWD", "${PWD}"):
        tok = eff_cwd
    elif tok.startswith("$PWD/"):
        tok = _join_posix(eff_cwd, tok[len("$PWD/") :])
    elif tok.startswith("${PWD}/"):
        tok = _join_posix(eff_cwd, tok[len("${PWD}/") :])
    hit = _check_protected_token(
        tok,
        cwd_in_spec,
        cwd_in_statements,
        cwd_in_nayutar,
        boundary,
        dynamic_models,
        dynamic_err,
        repo_roots,
        closure_cache,
        cwd=cwd,
        vars_map=None,
        _allow_var_expand=False,
    )
    if hit is not None:
        return hit
    if "$" in tok:
        norm = tok.replace("\\", "/")
        while norm.startswith("./"):
            norm = norm[2:]
        if norm != "/":
            norm = norm.rstrip("/")
        for anc in PROTECTED_ANCESTOR_DIRS:
            if norm == anc or norm.endswith("/" + anc):
                return anc + "/ (contains protected paths)"
        return None
    expanded, _ = _expand_home_tilde(tok)
    try:
        if expanded.startswith("/"):
            lexical = Path(_normpath_posix(expanded))
        else:
            base_cwd = cwd if (cwd and "$" not in cwd) else os.getcwd().replace("\\", "/")
            lexical = Path(_normpath_posix(_join_posix(base_cwd, expanded)))
    except (OSError, RuntimeError, ValueError):
        return None
    cands = [lexical]
    try:
        cands.append(lexical.resolve())
    except (OSError, RuntimeError, ValueError):
        pass
    sorted_models = sorted(dynamic_models)
    for cand in cands:
        for b_root in boundary:
            if _inside(b_root, cand):
                return f"the kisage trust boundary ({b_root})"
        for root in repo_roots:
            if _inside(root, cand):
                return f"repository root ({root})"
            if _inside(cand, root):
                rel = cand.relative_to(root).as_posix()
                if rel in PROTECTED_ANCESTOR_DIRS:
                    return rel + "/ (contains protected paths)"
                for model_rel in sorted_models:
                    if model_rel.startswith(rel + "/"):
                        return rel + "/ (contains protected paths)"
    return None


def _check_protected_dir_token(
    raw_token: str,
    cwd_in_spec: bool,
    cwd_in_statements: bool,
    cwd_in_nayutar: bool,
    boundary: list[Path],
    dynamic_models: frozenset[str],
    dynamic_err: str | None,
    repo_roots: tuple[Path, ...],
    closure_cache: dict[Path, tuple[frozenset[str], str | None]],
    cwd: str = "",
    vars_map: dict[str, str] | None = None,
) -> str | None:
    hit = _check_protected_dir_token_core(
        raw_token,
        cwd_in_spec,
        cwd_in_statements,
        cwd_in_nayutar,
        boundary,
        dynamic_models,
        dynamic_err,
        repo_roots,
        closure_cache,
        cwd=cwd,
    )
    if hit is not None:
        return hit
    if vars_map and "$" in raw_token:
        expanded = _expand_shell_vars(raw_token, vars_map)
        if expanded != raw_token:
            return _check_protected_dir_token_core(
                expanded,
                cwd_in_spec,
                cwd_in_statements,
                cwd_in_nayutar,
                boundary,
                dynamic_models,
                dynamic_err,
                repo_roots,
                closure_cache,
                cwd=cwd,
            )
    return None


def _check_protected_dir_token_at(ctx: _ShellCtx, raw_token: str, base_cwd: str) -> str | None:
    sub = ctx.with_cwd(base_cwd)
    return _check_protected_dir_token(
        raw_token,
        sub.cwd_in_spec,
        sub.cwd_in_statements,
        sub.cwd_in_nayutar,
        sub.boundary,
        sub.dynamic_models,
        sub.dynamic_err,
        sub.repo_roots,
        sub.closure_cache,
        cwd=sub.cwd,
        vars_map=sub.vars,
    )


def _is_git_rev_expr(s: str) -> bool:
    return any(ch in s for ch in ("~", "^", ":")) or ".." in s or "@{" in s


def _check_git_pathspec(ctx: _ShellCtx, ps: str, git_cwd: str) -> str | None:
    tok = _expand_shell_vars(ps, ctx.vars)
    if not tok:
        return None
    eff_cwd = git_cwd or ctx.cwd or os.getcwd().replace("\\", "/")
    git_root = eff_cwd
    toplevel = _git_toplevel_from(Path(eff_cwd))
    if toplevel is not None:
        git_root = toplevel.as_posix()
    elif ctx.repo_roots:
        git_root = ctx.repo_roots[0].as_posix()
    literal = False
    base = eff_cwd
    if tok.startswith(":"):
        if tok in (":", ":/"):
            return ":/ (repository root)"
        if tok.startswith(":/"):
            rest = tok[2:]
            if rest in ("", "."):
                return ":/ (repository root)"
            base = git_root
            tok = rest
        elif tok.startswith(":("):
            close_idx = tok.find(")")
            if close_idx < 0:
                return f"git magic pathspec ({tok})"
            magic = tok[2:close_idx]
            rest = tok[close_idx + 1 :]
            is_top = False
            for m in magic.split(","):
                if m == "top":
                    is_top = True
                elif m == "literal":
                    literal = True
                elif m in ("glob", ""):
                    pass
                else:
                    return f"git magic pathspec ({tok})"
            if is_top:
                if rest in ("", "."):
                    return f"{tok} (repository root)"
                base = git_root
            tok = rest
        else:
            return f"git magic pathspec ({tok})"
    if not literal:
        glob_indices = [idx for ch in "*?[" if (idx := tok.find(ch)) >= 0]
        if glob_indices:
            prefix = tok[: min(glob_indices)]
            slash = prefix.rfind("/")
            if slash >= 0:
                dir_part = prefix[:slash] or "/"
            else:
                dir_part = "."
            if (hit := _check_protected_dir_token_at(ctx, dir_part, base)) is not None:
                return hit
    return _check_protected_dir_token_at(ctx, tok, base)


def _check_protected_token(
    raw_token: str,
    cwd_in_spec: bool,
    cwd_in_statements: bool,
    cwd_in_nayutar: bool,
    boundary: list[Path],
    dynamic_models: frozenset[str],
    dynamic_err: str | None,
    repo_roots: tuple[Path, ...],
    closure_cache: dict[Path, tuple[frozenset[str], str | None]],
    cwd: str = "",
    vars_map: dict[str, str] | None = None,
    _allow_var_expand: bool = True,
) -> str | None:
    tok = raw_token.strip()
    if not tok or tok in ("/dev/null", "-"):
        return None
    if "$KISAGE_HOST_CONFIG" in tok or "${KISAGE_HOST_CONFIG}" in tok:
        return "kisage host configuration ($KISAGE_HOST_CONFIG)"

    norm = tok.replace("\\", "/")
    while norm.startswith("./"):
        norm = norm[2:]
    norm_stripped = norm.rstrip("/") if norm != "/" else norm

    if norm_stripped == "spec/comparator.json" or norm_stripped.endswith("/spec/comparator.json"):
        return "spec/comparator.json"
    if cwd_in_spec and norm_stripped == "comparator.json":
        return "spec/comparator.json"
    if re.search(r"(?:^|/)spec/(?:lakefile\.(?:toml|lean)|lake-manifest\.json|lean-toolchain)$", norm_stripped, re.ASCII):
        return LEAN_BUILD_CONFIG_DESC
    if cwd_in_spec and norm_stripped in ("lakefile.toml", "lakefile.lean", "lake-manifest.json", "lean-toolchain"):
        return LEAN_BUILD_CONFIG_DESC
    if re.search(r"(?:^|/)(?:spec/)?Nayutar/Statements(?:\.lean|/|$)", norm_stripped, re.ASCII):
        return "spec/Nayutar/Statements"
    if re.search(r"(?:^|/)(?:spec/)?Nayutar/Fixture(?:\.lean)?(?:/|$)", norm_stripped, re.ASCII):
        return "spec/Nayutar/Fixture"
    if cwd_in_statements and (norm_stripped in (".", "..") or norm_stripped.endswith(".lean")):
        return "spec/Nayutar/Statements or spec/Nayutar/Fixture"
    if (
        dynamic_hit := match_dynamic_model_token(
            norm_stripped, cwd_in_spec, cwd_in_nayutar, dynamic_models, dynamic_err
        )
    ) is not None:
        return dynamic_hit
    if re.search(r"(?:^|/)\.git(?:/|$)", norm_stripped, re.ASCII):
        return ".git internals"
    if re.search(r"(?:^|/)\.(?:config|local/state)/kisage(?:/|$)", norm_stripped, re.ASCII):
        return "the kisage trust boundary"
    if (trust_hit := _match_trust_root_token(norm_stripped)) is not None:
        return trust_hit
    if (
        cwd
        and not norm_stripped.startswith(("/", "~"))
        and (not norm_stripped.startswith("$") or "/" not in norm_stripped)
    ):
        vpath = _normpath_posix(_join_posix(cwd, norm_stripped))
        if (trust_hit := _match_trust_root_token(vpath)) is not None:
            return trust_hit

    expanded, ok = _expand_home_tilde(tok)
    if not ok:
        return f"unresolvable tilde path ({tok})"

    if "$" not in tok:
        try:
            if expanded.startswith("/"):
                lexical = Path(_normpath_posix(expanded))
            else:
                base_cwd = cwd if (cwd and "$" not in cwd) else os.getcwd().replace("\\", "/")
                lexical = Path(_normpath_posix(_join_posix(base_cwd, expanded)))
        except (OSError, RuntimeError, ValueError):
            return None
        cands = [lexical]
        try:
            cands.append(lexical.resolve())
        except (OSError, RuntimeError, ValueError):
            pass
        for cand in cands:
            if _is_protected_statement_path(cand.parts):
                return "the theorem statements, the fixture model, the comparator configuration or the Lean build configuration"
            if _check_dynamic_model_path(cand, repo_roots, tok, closure_cache) is not None:
                return f"transitively imported Lean model ({tok})"
            for root in boundary:
                if _inside(cand, root):
                    return f"the kisage trust boundary ({root})"
            if _is_protected_env_name(cand.name) or "secrets" in cand.parts[:-1] or ".git" in cand.parts:
                return str(tok)
            for root in repo_roots:
                if cand != root and _inside(cand, root):
                    rel_posix = cand.relative_to(root).as_posix()
                    if is_protected_trust_root_rel(rel_posix):
                        return rel_posix

    if _allow_var_expand and vars_map and "$" in raw_token:
        expanded = _expand_shell_vars(raw_token, vars_map)
        if expanded != raw_token:
            return _check_protected_token(
                expanded,
                cwd_in_spec,
                cwd_in_statements,
                cwd_in_nayutar,
                boundary,
                dynamic_models,
                dynamic_err,
                repo_roots,
                closure_cache,
                cwd=cwd,
                vars_map=vars_map,
                _allow_var_expand=False,
            )

    return None


def _text_mentions_protected_path(
    text: str,
    boundary: list[Path],
    dynamic_models: frozenset[str],
    dynamic_err: str | None,
    cwd_in_nayutar: bool = False,
    cwd: str = "",
    vars_map: dict[str, str] | None = None,
    _allow_var_expand: bool = True,
) -> str | None:
    if "KISAGE_HOST_CONFIG" in text:
        return "kisage host configuration (KISAGE_HOST_CONFIG)"
    if re.search(r"(?:^|[\s'\"/])spec/comparator\.json(?:$|[\s'\"])", text, re.ASCII):
        return "spec/comparator.json"
    if re.search(r"(?:^|[\s'\"/])spec/(?:lakefile\.(?:toml|lean)|lake-manifest\.json|lean-toolchain)(?:$|[\s'\"])", text, re.ASCII):
        return "the Lean build configuration"
    if re.search(r"(?:^|[\s'\"/])(?:spec/)?Nayutar/Statements(?:\.lean|/|(?:$|[\s'\"]))", text, re.ASCII):
        return "spec/Nayutar/Statements"
    if re.search(r"(?:^|[\s'\"/])(?:spec/)?Nayutar/Fixture(?:\.lean)?(?:/|(?=$|[\s'\";)|&>]))", text, re.ASCII):
        return "spec/Nayutar/Fixture"
    if (
        dynamic_hit := text_mentions_dynamic_model(
            text, dynamic_models, dynamic_err, cwd_in_nayutar=cwd_in_nayutar
        )
    ) is not None:
        return dynamic_hit
    if re.search(r"(?:^|[\s'\"/])\.git(?:/hooks|/config|/|$)", text, re.ASCII):
        return ".git internals"
    if re.search(r"(?:^|[\s'\"/])\.(?:config|local/state)/kisage(?:/|(?:$|[\s'\"]))", text, re.ASCII):
        return "the kisage trust boundary"
    if (trust_hit := _match_trust_root_text(text, cwd)) is not None:
        return trust_hit
    for root in boundary:
        root_str = str(root)
        if root_str and root_str in text:
            return f"the kisage trust boundary ({root})"
    if _allow_var_expand and vars_map and "$" in text:
        expanded = _expand_shell_vars(text, vars_map)
        if expanded != text:
            return _text_mentions_protected_path(
                expanded,
                boundary,
                dynamic_models,
                dynamic_err,
                cwd_in_nayutar=cwd_in_nayutar,
                cwd=cwd,
                vars_map=vars_map,
                _allow_var_expand=False,
            )
    return None


def _is_falsy(v: str) -> bool:
    return _ascii_lower(v.strip()) in ("false", "0", "no", "off")


def _check_git_config_kv(key: str, val: str, has_val: bool, key_has_expansion: bool) -> str | None:
    if key_has_expansion:
        return GIT_CONFIG_INJECTION_REASON
    k = _ascii_lower(key.strip())
    if k == "core.hookspath" or (has_val and k in ("commit.gpgsign", "tag.gpgsign") and _is_falsy(val)):
        return HOOK_BYPASS_REASON
    if (
        k.startswith("alias.")
        or k == "include.path"
        or (k.startswith("includeif.") and k.endswith(".path"))
        or k in ("core.sshcommand", "core.fsmonitor", "diff.external")
    ):
        return GIT_CONFIG_INJECTION_REASON
    if has_val and val.lstrip().startswith("!"):
        return GIT_CONFIG_INJECTION_REASON
    return None


def _check_git_config_env_kv(kv: str, key_has_expansion: bool) -> str | None:
    key = kv.split("=", 1)[0]
    if key_has_expansion:
        return GIT_CONFIG_INJECTION_REASON
    k = _ascii_lower(key.strip())
    if k == "core.hookspath" or k in ("commit.gpgsign", "tag.gpgsign"):
        return HOOK_BYPASS_REASON
    if (
        k.startswith("alias.")
        or k == "include.path"
        or (k.startswith("includeif.") and k.endswith(".path"))
        or k in ("core.sshcommand", "core.fsmonitor", "diff.external")
    ):
        return GIT_CONFIG_INJECTION_REASON
    return None


def _positional_tokens_with_flags(args: list[_Tok], arg_flags: frozenset[str]) -> list[_Tok]:
    out: list[_Tok] = []
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            out.append(tok)
            i += 1
            continue
        if tok.value == "--":
            after_dd = True
            i += 1
            continue
        if tok.value in arg_flags and i + 1 < len(args):
            i += 2
            continue
        if tok.value.startswith("-"):
            i += 1
            continue
        out.append(tok)
        i += 1
    return out


def _check_git_invocation(ctx: _ShellCtx, args: list[_Tok]) -> str | None:
    git_cwd = ctx.cwd
    i = 0
    n = len(args)
    while i < n:
        tok = args[i]
        v = tok.value
        if v == "--":
            i += 1
            break
        if v.startswith("-") and tok.has_unquoted_brace:
            return GIT_CONFIG_INJECTION_REASON
        if v == "-C" and i + 1 < n:
            git_cwd = _resolve_cwd_dir(git_cwd, _expand_shell_vars(args[i + 1].value, ctx.vars))
            i += 2
            continue
        if v.startswith("-C") and len(v) > 2:
            git_cwd = _resolve_cwd_dir(git_cwd, _expand_shell_vars(v[2:], ctx.vars))
            i += 1
            continue
        if v == "--work-tree" and i + 1 < n:
            git_cwd = _resolve_cwd_dir(ctx.cwd, _expand_shell_vars(args[i + 1].value, ctx.vars))
            i += 2
            continue
        if v.startswith("--work-tree="):
            git_cwd = _resolve_cwd_dir(ctx.cwd, _expand_shell_vars(v[len("--work-tree=") :], ctx.vars))
            i += 1
            continue
        if v == "-c" and i + 1 < n:
            kv_tok = args[i + 1]
            has_val = "=" in kv_tok.value
            key, val = kv_tok.value.split("=", 1) if has_val else (kv_tok.value, "")
            if (reason := _check_git_config_kv(key, val, has_val, kv_tok.expansion_before_eq or kv_tok.has_unquoted_brace)) is not None:
                return reason
            i += 2
            continue
        if v.startswith("-c") and len(v) > 2:
            raw_kv = v[2:]
            has_val = "=" in raw_kv
            key, val = raw_kv.split("=", 1) if has_val else (raw_kv, "")
            if (reason := _check_git_config_kv(key, val, has_val, tok.expansion_before_eq or tok.has_unquoted_brace)) is not None:
                return reason
            i += 1
            continue
        if v == "--config-env" and i + 1 < n:
            kv_tok = args[i + 1]
            if (reason := _check_git_config_env_kv(kv_tok.value, kv_tok.expansion_before_eq or kv_tok.has_unquoted_brace)) is not None:
                return reason
            i += 2
            continue
        if v.startswith("--config-env="):
            kv = v[len("--config-env=") :]
            key = kv.split("=", 1)[0]
            key_exp = (tok.has_shell_expansion and ("$" in key or "`" in key)) or tok.has_unquoted_brace
            if (reason := _check_git_config_env_kv(kv, key_exp)) is not None:
                return reason
            i += 1
            continue
        if v == "--exec-path" or v.startswith("--exec-path="):
            return GIT_CONFIG_INJECTION_REASON
        if v in GIT_GLOBAL_ARG_FLAGS and i + 1 < n:
            i += 2
            continue
        if v.startswith("-"):
            i += 1
            continue
        break

    if i >= n:
        return None

    sub_tok = args[i]
    if (reason := _check_watched_token(sub_tok)) is not None:
        return reason

    sub = _ascii_lower(sub_tok.value)
    rest = args[i + 1 :]

    if sub in ("push", "send-pack", "http-push"):
        return DENY_REASON

    if sub == "remote":
        pos = _positional_tokens_with_flags(rest, frozenset())
        if pos:
            if (reason := _check_watched_token(pos[0])) is not None:
                return reason
            if _ascii_lower(pos[0].value) in ("add", "set-url", "update"):
                return DENY_REASON
        return None

    if sub == "subtree":
        pos = _positional_tokens_with_flags(rest, GIT_SUBTREE_ARG_FLAGS)
        if pos:
            if (reason := _check_watched_token(pos[0])) is not None:
                return reason
            if _ascii_lower(pos[0].value) == "push":
                return DENY_REASON
        return None

    if sub == "fetch":
        if any("push" in _ascii_lower(t.value) for t in rest):
            return DENY_REASON
        return None

    if sub == "config":
        read_flags = {"--get", "--get-all", "--get-regexp", "--get-urlmatch", "--list", "-l"}
        is_read_only = False
        seen_set = False
        after_dd = False
        pos: list[_Tok] = []
        j = 0
        while j < len(rest):
            tok = rest[j]
            v = tok.value
            if after_dd:
                pos.append(tok)
                j += 1
                continue
            if v == "--":
                after_dd = True
                j += 1
                continue
            if not pos:
                if v.startswith("-"):
                    if tok.has_unquoted_brace:
                        return GIT_CONFIG_INJECTION_REASON
                    if not seen_set and v in read_flags:
                        is_read_only = True
                        j += 1
                        continue
                    if v in GIT_CONFIG_ARG_FLAGS and j + 1 < len(rest):
                        j += 2
                        continue
                    j += 1
                    continue
                if not seen_set and _ascii_lower(v) in ("get", "list"):
                    return None
                if not seen_set and _ascii_lower(v) == "set":
                    seen_set = True
                    j += 1
                    continue
            pos.append(tok)
            j += 1
        if is_read_only:
            return None
        if len(pos) < 2:
            return None
        return _check_git_config_kv(pos[0].value, pos[1].value, True, pos[0].has_shell_expansion or pos[0].has_unquoted_brace)

    if sub == "commit":
        j = 0
        while j < len(rest):
            tok_v = rest[j].value
            if tok_v == "--":
                break
            if tok_v.startswith("-") and rest[j].has_unquoted_brace:
                return HOOK_BYPASS_REASON
            if tok_v in ("--no-verify", "--no-gpg-sign"):
                return HOOK_BYPASS_REASON
            if tok_v.startswith("--gpg-sign=") and _is_falsy(tok_v[len("--gpg-sign=") :]):
                return HOOK_BYPASS_REASON
            if tok_v in GIT_COMMIT_ARG_LONG_FLAGS:
                j += 2
                continue
            if tok_v.startswith("--"):
                j += 1
                continue
            if tok_v.startswith("-") and len(tok_v) > 1:
                cluster = tok_v[1:]
                for idx_ch, ch in enumerate(cluster):
                    if ch == "n":
                        return HOOK_BYPASS_REASON
                    if ch in GIT_COMMIT_ARG_SHORT_FLAGS:
                        if idx_ch == len(cluster) - 1 and ch not in ("S", "u"):
                            j += 1
                        break
                j += 1
                continue
            j += 1

    if sub == "merge":
        j = 0
        while j < len(rest):
            tok_v = rest[j].value
            if tok_v == "--":
                break
            if tok_v.startswith("-") and rest[j].has_unquoted_brace:
                return HOOK_BYPASS_REASON
            if tok_v == "--no-verify":
                return HOOK_BYPASS_REASON
            if tok_v in GIT_MERGE_ARG_FLAGS:
                j += 2
                continue
            j += 1

    if sub == "apply":
        has_read_only = False
        has_apply = False
        j = 0
        while j < len(rest):
            v = rest[j].value
            if v == "--":
                break
            if v.startswith("-") and rest[j].has_unquoted_brace:
                return PATCH_APPLY_REASON
            if v in ("-p", "-C", "--directory", "--include", "--exclude", "--whitespace", "--build-fake-ancestor") and j + 1 < len(rest):
                j += 2
                continue
            if v in ("--check", "--stat", "--numstat", "--summary"):
                has_read_only = True
            elif v == "--apply":
                has_apply = True
            j += 1
        if not has_read_only or has_apply:
            return PATCH_APPLY_REASON
        return None

    if sub == "am":
        has_read_only = False
        has_mutating = False
        after_dd = False
        pos_count = 0
        for tok in rest:
            v = tok.value
            if after_dd:
                pos_count += 1
                continue
            if v == "--":
                after_dd = True
                continue
            if v.startswith("-") and tok.has_unquoted_brace:
                return PATCH_APPLY_REASON
            if v in ("-h", "--help"):
                return None
            if v == "--show-current-patch" or v.startswith("--show-current-patch="):
                has_read_only = True
            elif v.startswith("-"):
                has_mutating = True
            else:
                pos_count += 1
        if not has_read_only or has_mutating or pos_count > 0:
            return PATCH_APPLY_REASON
        return None

    if sub == "checkout":
        pre_pos: list[str] = []
        after_dd_list: list[str] = []
        seen_dd = False
        has_force = False
        has_patch = False
        has_detach = False
        has_ours_theirs = False
        j = 0
        while j < len(rest):
            v = rest[j].value
            if seen_dd:
                after_dd_list.append(v)
                j += 1
                continue
            if v == "--":
                seen_dd = True
                j += 1
                continue
            if v.startswith("-") and rest[j].has_unquoted_brace:
                return GIT_WORKTREE_REWRITE_REASON
            if v in ("-h", "--help"):
                return None
            if v == "--pathspec-from-file" or v.startswith("--pathspec-from-file="):
                return GIT_WORKTREE_REWRITE_REASON
            if v in ("-b", "-B", "--orphan"):
                j += 2 if j + 1 < len(rest) else 1
                continue
            if v.startswith("--orphan="):
                j += 1
                continue
            if v in ("--conflict", "-U", "--unified", "--inter-hunk-context") and j + 1 < len(rest):
                j += 2
                continue
            if v in ("-f", "--force"):
                has_force = True
                j += 1
                continue
            if v in ("-p", "--patch"):
                has_patch = True
                j += 1
                continue
            if v in ("-d", "--detach"):
                has_detach = True
                j += 1
                continue
            if v in ("--ours", "--theirs", "-2", "-3"):
                has_ours_theirs = True
                j += 1
                continue
            if v.startswith("--"):
                j += 1
                continue
            if v.startswith("-") and len(v) > 1:
                cluster = v[1:]
                for k, ch in enumerate(cluster):
                    if ch in ("b", "B"):
                        if k == len(cluster) - 1 and j + 1 < len(rest):
                            j += 1
                        break
                    if ch == "U":
                        if k == len(cluster) - 1 and j + 1 < len(rest):
                            j += 1
                        break
                    if ch == "f":
                        has_force = True
                    elif ch == "p":
                        has_patch = True
                    elif ch == "d":
                        has_detach = True
                    elif ch in ("2", "3"):
                        has_ours_theirs = True
                j += 1
                continue
            pre_pos.append(v)
            j += 1
        if seen_dd:
            if not after_dd_list:
                if pre_pos or has_patch or has_force or has_detach:
                    return GIT_WORKTREE_REWRITE_REASON
                return None
            for ps in after_dd_list:
                if (hit := _check_git_pathspec(ctx, ps, git_cwd)) is not None:
                    return _protected_mutation_reason(hit)
            return None
        if has_force or has_patch or has_detach or has_ours_theirs:
            return GIT_WORKTREE_REWRITE_REASON
        if not pre_pos:
            return None
        if len(pre_pos) == 1:
            target = _expand_shell_vars(pre_pos[0], ctx.vars)
            if target == "-":
                return None
            if (hit := _check_git_pathspec(ctx, target, git_cwd)) is not None:
                return _protected_mutation_reason(hit)
            if _is_git_rev_expr(target):
                return GIT_WORKTREE_REWRITE_REASON
            return None
        return GIT_WORKTREE_REWRITE_REASON

    if sub == "switch":
        pre_pos = []
        after_dd = False
        create_branch = False
        has_force = False
        has_detach = False
        j = 0
        while j < len(rest):
            v = rest[j].value
            if after_dd:
                pre_pos.append(v)
                j += 1
                continue
            if v == "--":
                after_dd = True
                j += 1
                continue
            if v.startswith("-") and rest[j].has_unquoted_brace:
                return GIT_WORKTREE_REWRITE_REASON
            if v in ("-h", "--help"):
                return None
            if v in ("-c", "-C", "--create", "--force-create", "--orphan"):
                create_branch = True
                j += 2 if j + 1 < len(rest) else 1
                continue
            if v.startswith(("--create=", "--force-create=", "--orphan=")):
                create_branch = True
                j += 1
                continue
            if v == "--conflict" and j + 1 < len(rest):
                j += 2
                continue
            if v in ("-f", "--force", "--discard-changes"):
                has_force = True
                j += 1
                continue
            if v in ("-d", "--detach"):
                has_detach = True
                j += 1
                continue
            if v.startswith("--"):
                j += 1
                continue
            if v.startswith("-") and len(v) > 1:
                cluster = v[1:]
                for k, ch in enumerate(cluster):
                    if ch in ("c", "C"):
                        create_branch = True
                        if k == len(cluster) - 1 and j + 1 < len(rest):
                            j += 1
                        break
                    if ch == "f":
                        has_force = True
                    elif ch == "d":
                        has_detach = True
                j += 1
                continue
            pre_pos.append(v)
            j += 1
        if has_force or has_detach:
            return GIT_WORKTREE_REWRITE_REASON
        if create_branch and not pre_pos:
            return None
        if len(pre_pos) == 1:
            target = _expand_shell_vars(pre_pos[0], ctx.vars)
            if target == "-" or not _is_git_rev_expr(target):
                return None
        return GIT_WORKTREE_REWRITE_REASON

    if sub == "restore":
        pathspecs: list[str] = []
        seen_dd = False
        has_patch = False
        has_source = False
        j = 0
        while j < len(rest):
            v = rest[j].value
            if seen_dd:
                pathspecs.append(v)
                j += 1
                continue
            if v == "--":
                seen_dd = True
                j += 1
                continue
            if v.startswith("-") and rest[j].has_unquoted_brace:
                return GIT_WORKTREE_REWRITE_REASON
            if v in ("-h", "--help"):
                return None
            if v == "--pathspec-from-file" or v.startswith("--pathspec-from-file="):
                return GIT_WORKTREE_REWRITE_REASON
            if v in ("-s", "--source") and j + 1 < len(rest):
                has_source = True
                j += 2
                continue
            if v in ("-s", "--source") or v.startswith("--source="):
                has_source = True
                j += 1
                continue
            if v in ("--conflict", "-U", "--unified", "--inter-hunk-context") and j + 1 < len(rest):
                j += 2
                continue
            if v in ("-p", "--patch"):
                has_patch = True
                j += 1
                continue
            if v.startswith("--"):
                j += 1
                continue
            if v.startswith("-") and len(v) > 1:
                cluster = v[1:]
                for k, ch in enumerate(cluster):
                    if ch == "s":
                        has_source = True
                        if k == len(cluster) - 1 and j + 1 < len(rest):
                            j += 1
                        break
                    if ch == "U":
                        if k == len(cluster) - 1 and j + 1 < len(rest):
                            j += 1
                        break
                    if ch == "p":
                        has_patch = True
                j += 1
                continue
            pathspecs.append(v)
            j += 1
        if not pathspecs:
            if has_patch or has_source:
                return GIT_WORKTREE_REWRITE_REASON
            return None
        for ps in pathspecs:
            if (hit := _check_git_pathspec(ctx, ps, git_cwd)) is not None:
                return _protected_mutation_reason(hit)
        return None

    if sub == "reset":
        pre_pos = []
        after_dd_list = []
        seen_dd = False
        has_patch = False
        j = 0
        while j < len(rest):
            v = rest[j].value
            if seen_dd:
                after_dd_list.append(v)
                j += 1
                continue
            if v == "--":
                seen_dd = True
                j += 1
                continue
            if v.startswith("-") and rest[j].has_unquoted_brace:
                return GIT_WORKTREE_REWRITE_REASON
            if v in ("-h", "--help"):
                return None
            if v == "--pathspec-from-file" or v.startswith("--pathspec-from-file="):
                return GIT_WORKTREE_REWRITE_REASON
            if v in ("--hard", "--merge", "--keep"):
                return GIT_WORKTREE_REWRITE_REASON
            if v in ("-U", "--unified", "--inter-hunk-context") and j + 1 < len(rest):
                j += 2
                continue
            if v in ("-p", "--patch"):
                has_patch = True
                j += 1
                continue
            if v.startswith("--"):
                j += 1
                continue
            if v.startswith("-") and len(v) > 1:
                cluster = v[1:]
                for k, ch in enumerate(cluster):
                    if ch == "U":
                        if k == len(cluster) - 1 and j + 1 < len(rest):
                            j += 1
                        break
                    if ch == "p":
                        has_patch = True
                j += 1
                continue
            pre_pos.append(v)
            j += 1
        if seen_dd:
            for ps in after_dd_list:
                if (hit := _check_git_pathspec(ctx, ps, git_cwd)) is not None:
                    return _protected_mutation_reason(hit)
            return None
        if has_patch and len(pre_pos) <= 1:
            return GIT_WORKTREE_REWRITE_REASON
        for ps in pre_pos:
            if (hit := _check_git_pathspec(ctx, ps, git_cwd)) is not None:
                return _protected_mutation_reason(hit)
        return None

    return None


def _is_read_only_graphql(q: str) -> bool:
    clean: list[str] = []
    i = 0
    n = len(q)
    while i < n:
        if q[i] == "#":
            while i < n and q[i] != "\n":
                i += 1
            continue
        clean.append(q[i])
        i += 1
    body = "".join(clean).strip()
    if not GRAPHQL_QUERY_START_RE.search(body):
        return False
    return GRAPHQL_MUTATION_RE.search(body) is None


def _check_gh_api_invocation(rest: list[_Tok]) -> str | None:
    methods: list[_Tok] = []
    fields: list[tuple[str, bool]] = []
    has_input = False
    has_field = False
    endpoint = ""
    after_dd = False
    j = 0
    while j < len(rest):
        tok = rest[j]
        v = tok.value
        if after_dd:
            if not endpoint:
                endpoint = v
            j += 1
            continue
        if v == "--":
            after_dd = True
            j += 1
            continue
        if v.startswith("-") and tok.has_unquoted_brace:
            return GH_API_MUTATION_REASON
        if v in ("-X", "--method"):
            if j + 1 >= len(rest):
                return GH_API_MUTATION_REASON
            methods.append(rest[j + 1])
            j += 2
            continue
        if v.startswith("--method="):
            methods.append(_Tok("word", v[len("--method=") :], has_shell_expansion=tok.has_shell_expansion))
            j += 1
            continue
        if v == "--input":
            has_input = True
            j += 2
            continue
        if v.startswith("--input="):
            has_input = True
            j += 1
            continue
        if v in ("-f", "--raw-field", "-F", "--field"):
            has_field = True
            if j + 1 >= len(rest):
                return GH_API_MUTATION_REASON
            fields.append((rest[j + 1].value, rest[j + 1].has_shell_expansion))
            j += 2
            continue
        if v.startswith("--raw-field="):
            has_field = True
            fields.append((v[len("--raw-field=") :], tok.has_shell_expansion))
            j += 1
            continue
        if v.startswith("--field="):
            has_field = True
            fields.append((v[len("--field=") :], tok.has_shell_expansion))
            j += 1
            continue
        if v in GH_API_ARG_FLAGS:
            j += 2
            continue
        if v.startswith("--"):
            j += 1
            continue
        if v.startswith("-") and len(v) > 1:
            cluster = v[1:]
            for k, ch in enumerate(cluster):
                if ch == "X":
                    if k < len(cluster) - 1:
                        methods.append(_Tok("word", cluster[k + 1 :], has_shell_expansion=tok.has_shell_expansion))
                    else:
                        if j + 1 >= len(rest):
                            return GH_API_MUTATION_REASON
                        methods.append(rest[j + 1])
                        j += 1
                    break
                if ch in ("f", "F"):
                    has_field = True
                    if k < len(cluster) - 1:
                        fields.append((cluster[k + 1 :], tok.has_shell_expansion))
                    else:
                        if j + 1 >= len(rest):
                            return GH_API_MUTATION_REASON
                        fields.append((rest[j + 1].value, rest[j + 1].has_shell_expansion))
                        j += 1
                    break
                if ch in "HqtpR":
                    if k == len(cluster) - 1:
                        j += 1
                    break
            j += 1
            continue
        if not endpoint:
            endpoint = v
        j += 1

    norm_ep = endpoint
    for sep in ("?", "#"):
        idx = norm_ep.find(sep)
        if idx >= 0:
            norm_ep = norm_ep[:idx]
    norm_ep = _ascii_lower(norm_ep.rstrip("/"))
    is_graphql = norm_ep == "graphql" or norm_ep.endswith("/graphql")

    if is_graphql:
        for m in methods:
            if m.has_shell_expansion or _ascii_lower(m.value.strip()) != "post":
                return GH_API_MUTATION_REASON
        if has_input:
            return GH_API_MUTATION_REASON
        found_query = False
        for kv, f_exp in fields:
            if "=" not in kv:
                continue
            k, val = kv.split("=", 1)
            if k != "query":
                continue
            found_query = True
            if f_exp or val.startswith("@") or not _is_read_only_graphql(val):
                return GH_API_MUTATION_REASON
        if not found_query:
            return GH_API_MUTATION_REASON
        return None

    for m in methods:
        if m.has_shell_expansion or _ascii_lower(m.value.strip()) not in ("get", "head"):
            return GH_API_MUTATION_REASON
    if has_input:
        return GH_API_MUTATION_REASON
    if has_field and not methods:
        return GH_API_MUTATION_REASON
    return None


def _check_gh_invocation(args: list[_Tok]) -> str | None:
    i = 0
    n = len(args)
    while i < n:
        v = args[i].value
        if v.startswith("-") and args[i].has_unquoted_brace:
            return DYNAMIC_SUBCOMMAND_REASON
        if v in ("-R", "--repo", "--hostname") and i + 1 < n:
            i += 2
            continue
        if v.startswith("-"):
            i += 1
            continue
        break
    if i >= n:
        return None
    sub_tok = args[i]
    if (reason := _check_watched_token(sub_tok)) is not None:
        return reason
    sub = _ascii_lower(sub_tok.value)
    rest = args[i + 1 :]
    if sub == "api":
        return _check_gh_api_invocation(rest)
    pos = _positional_tokens_with_flags(rest, GH_SUB_ARG_FLAGS)
    action = ""
    if pos:
        if sub in ("pr", "workflow", "run", "release", "repo", "alias", "extension", "ext"):
            if (reason := _check_watched_token(pos[0])) is not None:
                return reason
        action = _ascii_lower(pos[0].value)
    if (
        (sub == "repo" and action == "sync")
        or (sub == "release" and action in ("upload", "create"))
        or (sub == "pr" and action in ("create", "merge"))
        or (sub == "workflow" and action == "run")
        or (sub == "run" and action in ("rerun", "cancel"))
    ):
        return DENY_REASON
    if (sub == "alias" and action in ("set", "import")) or (
        sub in ("extension", "ext") and action in ("install", "exec", "upgrade", "create")
    ):
        return GH_ALIAS_EXT_REASON
    return None


def _lake_subcommand_token(args: list[_Tok]) -> _Tok | None:
    i = 0
    while i < len(args):
        tok = args[i]
        if tok.value.startswith("-"):
            i += 2 if tok.value in LAKE_ARG_OPTIONS else 1
            continue
        return tok
    return None


def _lake_has_update_option(args: list[_Tok]) -> bool:
    i = 0
    after_subcommand = False
    while i < len(args):
        tok = args[i].value
        if tok == "--":
            return False
        if tok.startswith("-"):
            if tok in LAKE_UPDATE_OPTIONS or args[i].has_unquoted_brace:
                return True
            i += 2 if tok in LAKE_ARG_OPTIONS else 1
            continue
        if after_subcommand:
            i += 1
            continue
        if tok in LAKE_PROGRAM_SUBCOMMANDS:
            return False
        after_subcommand = True
        i += 1
    return False


def _check_lake_or_comparator(base: str, args: list[_Tok]) -> str | None:
    arg_vals = [t.value for t in args]
    if base == "lake":
        sub_tok = _lake_subcommand_token(args)
        if sub_tok is not None:
            if (reason := _check_watched_token(sub_tok)) is not None:
                return reason
            if sub_tok.value in LAKE_UPDATE_SUBCOMMANDS:
                return LAKE_UPDATE_REASON
        if _lake_has_update_option(args):
            return LAKE_UPDATE_REASON
    has_no_sandbox = any(
        t.value == "--inadvisably-no-sandbox"
        or t.value.startswith("--inadvisably-no-sandbox=")
        or (t.value.startswith("-") and t.has_unquoted_brace)
        for t in args
    )
    if not has_no_sandbox:
        return None
    if base == "comparator" or (base == "lake" and any(tok == "comparator" for tok in arg_vals)):
        return COMPARATOR_SANDBOX_REASON
    return None


def _has_inplace_flag(args: list[str], script_flags: set[str]) -> tuple[bool, list[str]]:
    inplace = False
    positional: list[str] = []
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            positional.append(tok)
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok == "--in-place" or tok.startswith("--in-place="):
            inplace = True
            i += 1
            continue
        if tok in script_flags:
            i += 2
            continue
        if tok.startswith("--"):
            if tok in ("--expression", "--file"):
                i += 2
            else:
                i += 1
            continue
        if tok.startswith("-") and len(tok) > 1:
            cluster = tok[1:]
            for idx_ch, ch in enumerate(cluster):
                if ch == "i":
                    inplace = True
                    break
                if f"-{ch}" in script_flags:
                    if idx_ch == len(cluster) - 1:
                        i += 1
                    break
            i += 1
            continue
        positional.append(tok)
        i += 1
    return inplace, positional


def _extract_cp_destinations(args: list[str], is_install: bool = False) -> tuple[list[str], bool]:
    targets: list[str] = []
    positional: list[str] = []
    dir_mode = False
    link_mode = False
    recursive = False
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            positional.append(tok)
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok in ("-t", "--target-directory") and i + 1 < len(args):
            targets.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("--target-directory="):
            targets.append(tok.split("=", 1)[1])
            i += 1
            continue
        if not is_install and tok in ("--link", "--symbolic-link"):
            link_mode = True
            i += 1
            continue
        if not is_install and tok in ("--recursive", "--archive"):
            recursive = True
            i += 1
            continue
        if not is_install and tok in ("-S", "--suffix") and i + 1 < len(args):
            i += 2
            continue
        if is_install and tok in ("-m", "-o", "-g", "-S", "--mode", "--owner", "--group", "--suffix"):
            i += 2
            continue
        if is_install and (tok == "-d" or (tok.startswith("-") and not tok.startswith("--") and "d" in tok[1:])):
            dir_mode = True
            i += 1
            continue
        if not is_install and tok.startswith("-") and not tok.startswith("--") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch == "t":
                    if k < len(cluster) - 1:
                        targets.append(cluster[k + 1 :])
                    elif i + 1 < len(args):
                        targets.append(args[i + 1])
                        i += 1
                    break
                if ch == "S":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
                if ch in ("l", "s"):
                    link_mode = True
                if ch in ("r", "R", "a"):
                    recursive = True
            i += 1
            continue
        if tok.startswith("-"):
            i += 1
            continue
        positional.append(tok)
        i += 1

    if dir_mode or link_mode:
        targets.extend(positional)
    elif targets:
        pass
    elif len(positional) >= 2:
        targets.append(positional[-1])
    return targets, recursive


def _extract_mv_targets(args: list[str]) -> list[str]:
    targets: list[str] = []
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            targets.append(tok)
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok in ("-t", "--target-directory") and i + 1 < len(args):
            targets.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("--target-directory="):
            targets.append(tok.split("=", 1)[1])
            i += 1
            continue
        if tok in ("-S", "--suffix") and i + 1 < len(args):
            i += 2
            continue
        if tok.startswith("-") and not tok.startswith("--") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch == "t":
                    if k < len(cluster) - 1:
                        targets.append(cluster[k + 1 :])
                    elif i + 1 < len(args):
                        targets.append(args[i + 1])
                        i += 1
                    break
                if ch == "S":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
            i += 1
            continue
        if tok.startswith("-"):
            i += 1
            continue
        targets.append(tok)
        i += 1
    return targets


def _extract_ln_targets(args: list[str]) -> list[str]:
    targets: list[str] = []
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            targets.append(tok)
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok in ("-t", "--target-directory") and i + 1 < len(args):
            targets.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("--target-directory="):
            targets.append(tok.split("=", 1)[1])
            i += 1
            continue
        if tok in ("-S", "--suffix") and i + 1 < len(args):
            i += 2
            continue
        if tok.startswith("-") and not tok.startswith("--") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch == "t":
                    if k < len(cluster) - 1:
                        targets.append(cluster[k + 1 :])
                    elif i + 1 < len(args):
                        targets.append(args[i + 1])
                        i += 1
                    break
                if ch == "S":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
            i += 1
            continue
        if tok.startswith("-"):
            i += 1
            continue
        targets.append(tok)
        i += 1
    return targets


RSYNC_ARG_FLAGS = frozenset(
    {
        "-e",
        "--rsh",
        "--rsync-path",
        "--exclude",
        "--exclude-from",
        "--include",
        "--include-from",
        "--files-from",
        "-f",
        "--filter",
        "--suffix",
        "--compare-dest",
        "--copy-dest",
        "--link-dest",
        "-T",
        "--temp-dir",
        "--partial-dir",
        "--log-file",
        "--log-file-format",
        "--out-format",
        "--bwlimit",
        "--max-size",
        "--min-size",
        "--modify-window",
        "-B",
        "--block-size",
        "--chmod",
        "--chown",
        "--usermap",
        "--groupmap",
        "--iconv",
        "--timeout",
        "--contimeout",
        "--address",
        "--port",
        "--sockopts",
        "--password-file",
        "--early-input",
        "--outbuf",
        "-M",
        "--remote-option",
        "--info",
        "--debug",
        "--copy-as",
        "--skip-compress",
        "--compress-level",
        "--compress-choice",
        "--checksum-choice",
    }
)


def _extract_rsync_destinations(args: list[str]) -> tuple[list[str], bool]:
    targets: list[str] = []
    pos: list[str] = []
    recursive = False
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            pos.append(tok)
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok == "--backup-dir" and i + 1 < len(args):
            targets.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("--backup-dir="):
            targets.append(tok.split("=", 1)[1])
            i += 1
            continue
        if tok in ("--archive", "--recursive", "--dirs"):
            recursive = True
            i += 1
            continue
        if tok in RSYNC_ARG_FLAGS and i + 1 < len(args):
            i += 2
            continue
        if tok.startswith("--"):
            i += 1
            continue
        if tok.startswith("-") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch in ("a", "r", "d"):
                    recursive = True
                if ch in "efTBM":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
            i += 1
            continue
        pos.append(tok)
        i += 1
    if len(pos) >= 2:
        targets.append(pos[-1])
    return targets, recursive


TAR_LONG_ARG_FLAGS = frozenset(
    {
        "--file",
        "--exclude",
        "--exclude-from",
        "--files-from",
        "--strip-components",
        "--transform",
        "--xform",
        "--checkpoint-action",
        "--use-compress-program",
        "--listed-incremental",
        "--newer",
        "--newer-mtime",
        "--owner",
        "--group",
        "--mode",
        "--mtime",
        "--format",
        "--blocking-factor",
        "--record-size",
        "--tape-length",
        "--label",
        "--index-file",
        "--to-command",
    }
)


def _is_tar_legacy_bundle(s: str) -> bool:
    if not s or s.startswith("-"):
        return False
    return all(("a" <= ch <= "z") or ("A" <= ch <= "Z") or ("0" <= ch <= "9") for ch in s)


def _parse_tar_args(args: list[str]) -> tuple[bool, list[str], str]:
    extract = False
    extract_dirs: list[str] = []
    create_or_update = False
    to_stdout = False
    archive_file = ""
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if i == 0 and _is_tar_legacy_bundle(tok):
            extra_args = 0
            for ch in tok:
                if ch == "x":
                    extract = True
                elif ch in ("c", "r", "u"):
                    create_or_update = True
                elif ch == "O":
                    to_stdout = True
                elif ch == "f":
                    extra_args += 1
                    if i + extra_args < len(args):
                        archive_file = args[i + extra_args]
                elif ch == "C":
                    extra_args += 1
                    if i + extra_args < len(args):
                        extract_dirs.append(args[i + extra_args])
                elif ch in "TXIgLbVNK":
                    extra_args += 1
            i += 1 + extra_args
            continue
        if tok in ("--extract", "--get"):
            extract = True
            i += 1
            continue
        if tok in ("--create", "--append", "--update"):
            create_or_update = True
            i += 1
            continue
        if tok == "--to-stdout":
            to_stdout = True
            i += 1
            continue
        if tok == "--directory" and i + 1 < len(args):
            extract_dirs.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("--directory="):
            extract_dirs.append(tok[len("--directory=") :])
            i += 1
            continue
        if tok == "--file" and i + 1 < len(args):
            archive_file = args[i + 1]
            i += 2
            continue
        if tok.startswith("--file="):
            archive_file = tok[len("--file=") :]
            i += 1
            continue
        if tok in TAR_LONG_ARG_FLAGS and i + 1 < len(args):
            i += 2
            continue
        if tok.startswith("--"):
            i += 1
            continue
        if tok.startswith("-") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch == "x":
                    extract = True
                elif ch in ("c", "r", "u"):
                    create_or_update = True
                elif ch == "O":
                    to_stdout = True
                elif ch == "C":
                    if k < len(cluster) - 1:
                        extract_dirs.append(cluster[k + 1 :])
                    elif i + 1 < len(args):
                        extract_dirs.append(args[i + 1])
                        i += 1
                    break
                elif ch == "f":
                    if k < len(cluster) - 1:
                        archive_file = cluster[k + 1 :]
                    elif i + 1 < len(args):
                        archive_file = args[i + 1]
                        i += 1
                    break
                elif ch in "TXIgLbVNK":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
            i += 1
            continue
        i += 1
    if to_stdout:
        extract = False
    archive_out = archive_file if (create_or_update and archive_file and archive_file != "-") else ""
    return extract, extract_dirs, archive_out


def _parse_unzip_args(args: list[str]) -> tuple[bool, list[str]]:
    read_only = False
    extract_dirs: list[str] = []
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok == "-d" and i + 1 < len(args):
            extract_dirs.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("-d") and len(tok) > 2:
            extract_dirs.append(tok[2:])
            i += 1
            continue
        if tok == "-P" and i + 1 < len(args):
            i += 2
            continue
        if tok == "-x":
            i += 1
            continue
        if tok.startswith("-") and not tok.startswith("--") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch == "d":
                    if k < len(cluster) - 1:
                        extract_dirs.append(cluster[k + 1 :])
                    elif i + 1 < len(args):
                        extract_dirs.append(args[i + 1])
                        i += 1
                    break
                if ch == "P":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
                if ch in "ltpczZ":
                    read_only = True
            i += 1
            continue
        i += 1
    return (not read_only), extract_dirs


CURL_ARG_FLAGS = frozenset(
    {
        "-H",
        "--header",
        "-d",
        "--data",
        "--data-raw",
        "--data-binary",
        "--data-urlencode",
        "-X",
        "--request",
        "-u",
        "--user",
        "-A",
        "--user-agent",
        "-e",
        "--referer",
        "-b",
        "--cookie",
        "-F",
        "--form",
        "-T",
        "--upload-file",
        "-w",
        "--write-out",
        "-K",
        "--config",
        "-x",
        "--proxy",
        "--resolve",
        "--connect-to",
        "--cacert",
        "--cert",
        "--key",
        "-m",
        "--max-time",
        "--connect-timeout",
    }
)


def _extract_curl_outputs(args: list[str]) -> list[str]:
    targets: list[str] = []
    urls: list[str] = []
    remote_name = False
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            urls.append(tok)
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok in ("-o", "--output", "--output-dir", "-D", "--dump-header", "-c", "--cookie-jar") and i + 1 < len(args):
            targets.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("--output="):
            targets.append(tok[len("--output=") :])
            i += 1
            continue
        if tok.startswith("--output-dir="):
            targets.append(tok[len("--output-dir=") :])
            i += 1
            continue
        if tok.startswith("--dump-header="):
            targets.append(tok[len("--dump-header=") :])
            i += 1
            continue
        if tok.startswith("--cookie-jar="):
            targets.append(tok[len("--cookie-jar=") :])
            i += 1
            continue
        if tok in ("-O", "--remote-name", "--remote-name-all"):
            remote_name = True
            i += 1
            continue
        if tok in CURL_ARG_FLAGS and i + 1 < len(args):
            i += 2
            continue
        if tok.startswith("--"):
            i += 1
            continue
        if tok.startswith("-") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch in ("o", "D", "c"):
                    if k < len(cluster) - 1:
                        targets.append(cluster[k + 1 :])
                    elif i + 1 < len(args):
                        targets.append(args[i + 1])
                        i += 1
                    break
                if ch == "O":
                    remote_name = True
                    continue
                if ch in "AbCdeEFHKmrtTuUwxXyYz":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
            i += 1
            continue
        urls.append(tok)
        i += 1
    if remote_name:
        targets.append(".")
        for u in urls:
            clean = u
            for sep in ("?", "#"):
                cut = clean.find(sep)
                if cut >= 0:
                    clean = clean[:cut]
            clean = clean.rstrip("/")
            b = os.path.basename(clean)
            if b:
                targets.append(b)
    return targets


WGET_ARG_FLAGS = frozenset(
    {
        "--header",
        "--user",
        "--password",
        "--http-user",
        "--http-password",
        "--tries",
        "--timeout",
        "--wait",
        "--user-agent",
        "--referer",
        "--post-data",
        "--post-file",
        "--body-data",
        "--body-file",
        "--method",
        "--input-file",
        "--base",
        "--config",
        "--ca-certificate",
        "--certificate",
        "--private-key",
    }
)


def _extract_wget_outputs(args: list[str]) -> list[str]:
    targets: list[str] = []
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok in ("-O", "--output-document", "-P", "--directory-prefix", "-o", "--output-file", "-a", "--append-output") and i + 1 < len(args):
            targets.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("--output-document="):
            targets.append(tok[len("--output-document=") :])
            i += 1
            continue
        if tok.startswith("--directory-prefix="):
            targets.append(tok[len("--directory-prefix=") :])
            i += 1
            continue
        if tok.startswith("--output-file="):
            targets.append(tok[len("--output-file=") :])
            i += 1
            continue
        if tok.startswith("--append-output="):
            targets.append(tok[len("--append-output=") :])
            i += 1
            continue
        if tok in WGET_ARG_FLAGS and i + 1 < len(args):
            i += 2
            continue
        if tok.startswith("--"):
            i += 1
            continue
        if tok.startswith("-") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch in ("O", "P", "o", "a"):
                    if k < len(cluster) - 1:
                        targets.append(cluster[k + 1 :])
                    elif i + 1 < len(args):
                        targets.append(args[i + 1])
                        i += 1
                    break
                if ch in "iBtTwQUelARDIX":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
            i += 1
            continue
        i += 1
    return targets


def _extract_go_outputs(args: list[str]) -> list[str]:
    if len(args) < 2 or args[0] not in ("build", "test"):
        return []
    targets: list[str] = []
    i = 1
    while i < len(args):
        tok = args[i]
        if tok in ("--", "-args"):
            break
        if tok in ("-o", "--o") and i + 1 < len(args):
            targets.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("-o="):
            targets.append(tok[3:])
        elif tok.startswith("--o="):
            targets.append(tok[4:])
        i += 1
    return targets


PATCH_ARG_FLAGS = frozenset(
    {
        "-i",
        "--input",
        "-d",
        "--directory",
        "-p",
        "--strip",
        "-F",
        "--fuzz",
        "-B",
        "--prefix",
        "-V",
        "--version-control",
        "-Y",
        "--basename-prefix",
        "-z",
        "--suffix",
        "-D",
        "--ifdef",
        "-g",
        "--get",
    }
)


def _parse_patch_args(args: list[str]) -> tuple[bool, list[str], list[str]]:
    dry_run = False
    outputs: list[str] = []
    pos: list[str] = []
    after_dd = False
    i = 0
    while i < len(args):
        tok = args[i]
        if after_dd:
            pos.append(tok)
            i += 1
            continue
        if tok == "--":
            after_dd = True
            i += 1
            continue
        if tok in ("--dry-run", "--check"):
            dry_run = True
            i += 1
            continue
        if tok in ("-o", "--output", "-r", "--reject-file") and i + 1 < len(args):
            outputs.append(args[i + 1])
            i += 2
            continue
        if tok.startswith("--output="):
            outputs.append(tok[len("--output=") :])
            i += 1
            continue
        if tok.startswith("--reject-file="):
            outputs.append(tok[len("--reject-file=") :])
            i += 1
            continue
        if tok in PATCH_ARG_FLAGS and i + 1 < len(args):
            i += 2
            continue
        if tok.startswith("--"):
            i += 1
            continue
        if tok.startswith("-") and len(tok) > 1:
            cluster = tok[1:]
            for k, ch in enumerate(cluster):
                if ch in ("o", "r"):
                    if k < len(cluster) - 1:
                        outputs.append(cluster[k + 1 :])
                    elif i + 1 < len(args):
                        outputs.append(args[i + 1])
                        i += 1
                    break
                if ch == "C":
                    dry_run = True
                    continue
                if ch in "idpFBVYzDg":
                    if k == len(cluster) - 1 and i + 1 < len(args):
                        i += 1
                    break
            i += 1
            continue
        pos.append(tok)
        i += 1
    return dry_run, outputs, pos


def _protected_mutation_reason(target_desc: str) -> str:
    return (
        f"BLOCKED: shell command attempts to modify a protected path ({target_desc}). "
        "Protected files must not be edited or overwritten via shell redirections or utilities; "
        "ask the user if a protected file needs to change."
    )


def _extract_inline_script_codes(
    base: str, args: list[str], heredocs: list[str], herestrings: list[str]
) -> tuple[list[str], list[str], bool]:
    codes: list[str] = list(heredocs) + list(herestrings)
    extra: list[str] = []
    found_flag = False
    if PYTHON_BIN_RE.match(base):
        idx = 0
        done_py = False
        while idx < len(args) and not done_py:
            tok = args[idx]
            if tok == "--":
                break
            if tok.startswith("--"):
                idx += 1
                continue
            if tok.startswith("-") and len(tok) > 1:
                cluster = tok[1:]
                for k, ch in enumerate(cluster):
                    if ch == "c":
                        if k < len(cluster) - 1:
                            codes.append(cluster[k + 1 :])
                            extra.extend(args[idx + 1 :])
                            found_flag = True
                        elif idx + 1 < len(args):
                            codes.append(args[idx + 1])
                            extra.extend(args[idx + 2 :])
                            found_flag = True
                        done_py = True
                        break
                    if ch == "m":
                        done_py = True
                        break
                    if ch in ("W", "X"):
                        if k == len(cluster) - 1:
                            idx += 1
                        break
            idx += 1
        if codes and not found_flag:
            extra.extend(tok for tok in args if not tok.startswith("-"))
    elif base in ("perl", "ruby"):
        idx = 0
        while idx < len(args):
            tok = args[idx]
            if tok == "--":
                break
            if tok.startswith("--"):
                idx += 1
                continue
            if tok.startswith("-") and len(tok) > 1:
                cluster = tok[1:]
                for k, ch in enumerate(cluster):
                    if ch == "e" or (base == "perl" and ch == "E"):
                        if k < len(cluster) - 1:
                            codes.append(cluster[k + 1 :])
                            found_flag = True
                        elif idx + 1 < len(args):
                            codes.append(args[idx + 1])
                            found_flag = True
                            idx += 1
                        break
                    if base == "perl" and ch in "IMmFi":
                        if ch == "I" and k == len(cluster) - 1:
                            idx += 1
                        break
                    if base == "ruby" and ch in "IrCFKExi":
                        if ch in "IrCFKE" and k == len(cluster) - 1:
                            idx += 1
                        break
            idx += 1
    elif base in ("node", "nodejs"):
        idx = 0
        while idx < len(args):
            tok = args[idx]
            if tok == "--":
                break
            if tok in ("-e", "--eval", "-p", "--print") and idx + 1 < len(args):
                codes.append(args[idx + 1])
                found_flag = True
                idx += 2
                continue
            if tok in ("-r", "--require") and idx + 1 < len(args):
                idx += 2
                continue
            if tok.startswith("--eval="):
                codes.append(tok[len("--eval=") :])
                found_flag = True
            elif tok.startswith("--print="):
                codes.append(tok[len("--print=") :])
                found_flag = True
            elif tok.startswith("-") and not tok.startswith("--") and len(tok) > 1 and ("e" in tok[1:] or "p" in tok[1:]):
                if _is_ascii_letters(tok[1:]):
                    if idx + 1 < len(args):
                        codes.append(args[idx + 1])
                        found_flag = True
                        idx += 2
                        continue
                elif tok.startswith("-e") or tok.startswith("-p"):
                    codes.append(tok[2:])
                    found_flag = True
            idx += 1
    return codes, extra, found_flag


def _check_inline_script_exec(
    base: str, args: list[str], heredocs: list[str], herestrings: list[str]
) -> str | None:
    if not PYTHON_BIN_RE.match(base) and base not in ("perl", "ruby", "node", "nodejs"):
        return None
    codes, _, _ = _extract_inline_script_codes(base, args, heredocs, herestrings)
    if not codes:
        return None
    raw = "\n".join(codes)
    normalized = _normalize_qx_delimiters(raw, base == "perl")
    if base == "perl":
        if _perl_has_exec_prim(raw):
            if (
                _inline_has_blocked_op(raw)
                or _inline_has_blocked_op(normalized)
                or _inline_has_blocked_op(_normalize_qx_delimiters(_strip_perl_line_comments(raw), True))
            ):
                return INLINE_SCRIPT_EXEC_REASON
        return None
    if INLINE_EXEC_PRIM_RE.search(normalized) and _inline_has_blocked_op(normalized):
        return INLINE_SCRIPT_EXEC_REASON
    return None


def _check_export_or_declare(base: str, args: list[str]) -> str | None:
    exporting = base == "export"
    after_dd = False
    for tok in args:
        if not after_dd and tok == "--":
            after_dd = True
            continue
        if not after_dd and tok.startswith("-"):
            if base in ("declare", "typeset") and not tok.startswith("--") and "x" in tok[1:]:
                exporting = True
            continue
        if exporting:
            name = tok.split("=", 1)[0]
            if _is_forbidden_env_var(name):
                return _env_injection_reason(name)
    return None


def _check_shell_alias_def(args: list[str]) -> str | None:
    after_dd = False
    for tok in args:
        if not after_dd and tok == "--":
            after_dd = True
            continue
        if not after_dd and tok.startswith("-"):
            continue
        if "=" in tok:
            return SHELL_ALIAS_REASON
    return None


def _check_segment_mutation(
    base: str,
    args: list[str],
    heredocs: list[str],
    herestrings: list[str],
    via_xargs: bool,
    pipeline_protected: str | None,
    cwd_in_spec: bool,
    cwd_in_statements: bool,
    cwd_in_nayutar: bool,
    boundary: list[Path],
    dynamic_models: frozenset[str],
    dynamic_err: str | None,
    repo_roots: tuple[Path, ...],
    closure_cache: dict[Path, tuple[frozenset[str], str | None]],
    cwd: str = "",
    vars_map: dict[str, str] | None = None,
) -> str | None:
    def check_tok(tok: str) -> str | None:
        return _check_protected_token(
            tok,
            cwd_in_spec,
            cwd_in_statements,
            cwd_in_nayutar,
            boundary,
            dynamic_models,
            dynamic_err,
            repo_roots,
            closure_cache,
            cwd=cwd,
            vars_map=vars_map,
        )

    def check_dir_tok(tok: str) -> str | None:
        return _check_protected_dir_token(
            tok,
            cwd_in_spec,
            cwd_in_statements,
            cwd_in_nayutar,
            boundary,
            dynamic_models,
            dynamic_err,
            repo_roots,
            closure_cache,
            cwd=cwd,
            vars_map=vars_map,
        )

    if base in ("rm", "unlink", "shred", "truncate", "chmod", "chown", "touch", "tee"):
        for tok in args:
            if not tok.startswith("-") and (hit := check_tok(tok)) is not None:
                return _protected_mutation_reason(hit)
        if via_xargs and pipeline_protected is not None:
            return _protected_mutation_reason(pipeline_protected)
        return None

    if base == "mv":
        for tok in _extract_mv_targets(args):
            if (hit := check_dir_tok(tok)) is not None:
                return _protected_mutation_reason(hit)
        if via_xargs and pipeline_protected is not None:
            return _protected_mutation_reason(pipeline_protected)
        return None

    if base == "ln":
        for tok in _extract_ln_targets(args):
            if (hit := check_tok(tok)) is not None:
                return _protected_mutation_reason(hit)
        if via_xargs and pipeline_protected is not None:
            return _protected_mutation_reason(pipeline_protected)
        return None

    if base == "patch":
        dry_run, outputs, pos = _parse_patch_args(args)
        for tok in outputs:
            if (hit := check_tok(tok)) is not None:
                return _protected_mutation_reason(hit)
        if not dry_run:
            for tok in pos:
                if (hit := check_tok(tok)) is not None:
                    return _protected_mutation_reason(hit)
            if via_xargs and pipeline_protected is not None:
                return _protected_mutation_reason(pipeline_protected)
            return PATCH_APPLY_REASON
        return None

    if base in ("cp", "install"):
        dsts, recursive = _extract_cp_destinations(args, is_install=(base == "install"))
        checker = check_dir_tok if recursive else check_tok
        for dst in dsts:
            if (hit := checker(dst)) is not None:
                return _protected_mutation_reason(hit)
        return None

    if base == "rsync":
        dsts, recursive = _extract_rsync_destinations(args)
        checker = check_dir_tok if recursive else check_tok
        for dst in dsts:
            if (hit := checker(dst)) is not None:
                return _protected_mutation_reason(hit)
        if via_xargs and pipeline_protected is not None:
            return _protected_mutation_reason(pipeline_protected)
        return None

    if base == "tar":
        extract, extract_dirs, archive_out = _parse_tar_args(args)
        if extract:
            for d in extract_dirs or ["."]:
                if (hit := check_dir_tok(d)) is not None:
                    return _protected_mutation_reason(hit)
        if archive_out:
            if (hit := check_tok(archive_out)) is not None:
                return _protected_mutation_reason(hit)
        return None

    if base == "unzip":
        extract, extract_dirs = _parse_unzip_args(args)
        if extract:
            for d in extract_dirs or ["."]:
                if (hit := check_dir_tok(d)) is not None:
                    return _protected_mutation_reason(hit)
        return None

    if base == "curl":
        for dst in _extract_curl_outputs(args):
            if (hit := check_tok(dst)) is not None:
                return _protected_mutation_reason(hit)
        return None

    if base == "wget":
        for dst in _extract_wget_outputs(args):
            if (hit := check_tok(dst)) is not None:
                return _protected_mutation_reason(hit)
        return None

    if base == "go":
        for dst in _extract_go_outputs(args):
            if (hit := check_tok(dst)) is not None:
                return _protected_mutation_reason(hit)
        return None

    if base == "dd":
        for tok in args:
            if tok.startswith("of=") and (hit := check_tok(tok[3:])) is not None:
                return _protected_mutation_reason(hit)
        return None

    if base in ("sed", "gsed"):
        inplace, pos = _has_inplace_flag(args, {"-e", "-f"})
        if inplace:
            for tok in pos[1:] if pos else []:
                if (hit := check_tok(tok)) is not None:
                    return _protected_mutation_reason(hit)
            for tok in pos:
                if (hit := check_tok(tok)) is not None:
                    return _protected_mutation_reason(hit)
            if via_xargs and pipeline_protected is not None:
                return _protected_mutation_reason(pipeline_protected)
        return None

    if base in ("perl", "ruby"):
        inplace, pos = _has_inplace_flag(args, {"-e", "-E"})
        if inplace:
            for tok in pos:
                if (hit := check_tok(tok)) is not None:
                    return _protected_mutation_reason(hit)
            if via_xargs and pipeline_protected is not None:
                return _protected_mutation_reason(pipeline_protected)
        return None

    if base == "find":
        mutating_find = any(tok in ("-delete", "-exec", "-execdir", "-ok", "-okdir") for tok in args)
        if mutating_find:
            for tok in args:
                if not tok.startswith("-") and (hit := check_tok(tok)) is not None:
                    return _protected_mutation_reason(hit)
        return None

    if PYTHON_BIN_RE.match(base):
        inline_codes, extra_args, _ = _extract_inline_script_codes(base, args, heredocs, herestrings)
        if inline_codes:
            combined_code = "\n".join(inline_codes)
            if PYTHON_WRITE_RE.search(combined_code):
                if (
                    hit := _text_mentions_protected_path(
                        combined_code,
                        boundary,
                        dynamic_models,
                        dynamic_err,
                        cwd_in_nayutar=cwd_in_nayutar,
                        cwd=cwd,
                        vars_map=vars_map,
                    )
                ) is not None:
                    return _protected_mutation_reason(hit)
                for tok in extra_args:
                    if (hit := check_tok(tok)) is not None:
                        return _protected_mutation_reason(hit)
        return None

    return None


def _extract_shell_c_script(args: list[str]) -> str | None:
    has_c = False
    i = 0
    while i < len(args):
        tok = args[i]
        if tok in ("--", "-"):
            if has_c and i + 1 < len(args):
                return args[i + 1]
            return None
        if tok in ("-o", "+o", "-O", "+O", "--rcfile", "--init-file"):
            i += 2
            continue
        if tok.startswith("--"):
            i += 1
            continue
        if (tok.startswith("-") or tok.startswith("+")) and len(tok) > 1:
            if tok.startswith("-") and "c" in tok[1:]:
                has_c = True
            if tok[-1] in ("o", "O") and i + 1 < len(args):
                i += 2
                continue
            i += 1
            continue
        if has_c:
            return tok
        return None
    return None


@dataclass
class _ShellCtx:
    boundary: list[Path]
    repo_roots: tuple[Path, ...]
    dynamic_models: frozenset[str]
    dynamic_err: str | None
    closure_cache: dict[Path, tuple[frozenset[str], str | None]]
    cwd: str
    cwd_in_spec: bool
    cwd_in_statements: bool
    cwd_in_nayutar: bool
    vars: dict[str, str]

    def update_cwd(self, target: str) -> None:
        self.cwd = _resolve_cwd_dir(self.cwd, target)

    def with_cwd(self, base_cwd: str) -> _ShellCtx:
        if not base_cwd or base_cwd == self.cwd:
            return self
        norm_base = base_cwd.replace("\\", "/").rstrip("/")
        return _ShellCtx(
            boundary=self.boundary,
            repo_roots=self.repo_roots,
            dynamic_models=self.dynamic_models,
            dynamic_err=self.dynamic_err,
            closure_cache=self.closure_cache,
            cwd=_normpath_posix(base_cwd.replace("\\", "/")),
            cwd_in_spec=norm_base.endswith("/spec") or norm_base == "spec",
            cwd_in_statements=bool(
                re.search(r"(?:^|/)(?:spec/)?Nayutar/(?:Statements|Fixture)(?:/|$)", norm_base, re.ASCII)
            ),
            cwd_in_nayutar=norm_base.endswith("/spec/Nayutar") or norm_base == "spec/Nayutar",
            vars=self.vars,
        )


def _check_segment_tokens(
    ctx: _ShellCtx,
    word_toks: list[_Tok],
    heredocs: list[str],
    herestrings: list[str],
    has_proc_subst_redir: bool,
    from_pipe: bool,
    outer_via_xargs: bool,
    in_find_exec: bool,
    pipeline_protected: str | None,
    depth: int,
) -> str | None:
    if depth > 8:
        return DEPTH_LIMIT_REASON
    ur = _unwrap_wrapper_tokens(word_toks)
    if ur.deny_reason is not None:
        return ur.deny_reason
    via_xargs = outer_via_xargs or ur.via_xargs
    if ur.has_env_split:
        if depth + 1 > 8:
            return DEPTH_LIMIT_REASON
        split_toks, split_subs, parse_err = _lex_shell_strict(ur.env_split_str)
        if parse_err:
            return _parse_fail_reason(parse_err)
        for sub in split_subs:
            if (reason := check_shell_command(sub, depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)) is not None:
                return reason
        split_words = [t for t in split_toks if t.kind == "word"]
        combined = split_words + (ur.env_split_rest or [])
        return _check_segment_tokens(
            ctx,
            combined,
            heredocs,
            herestrings,
            has_proc_subst_redir,
            from_pipe,
            via_xargs,
            in_find_exec,
            pipeline_protected,
            depth + 1,
        )
    if ur.sudo_shell:
        if from_pipe:
            return SHELL_PIPE_REASON
        if has_proc_subst_redir or ur.sudo_shell_has_proc_subst:
            return PROCESS_SUBST_REASON
        if ur.sudo_shell_script:
            if (reason := check_shell_command(ur.sudo_shell_script, depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)) is not None:
                return reason
        for hd in heredocs:
            if (reason := check_shell_command(hd, depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)) is not None:
                return reason
        for hs in herestrings:
            if (reason := check_shell_command(hs, depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)) is not None:
                return reason
        return None
    if not ur.rest:
        for name, val in ur.assignments or ():
            ctx.vars[name] = _expand_shell_vars(val, ctx.vars)
        return None

    saved_assign_vars: dict[str, str] | None = None
    if ur.assignments:
        saved_assign_vars = dict(ctx.vars)
        for name, val in ur.assignments:
            ctx.vars[name] = _expand_shell_vars(val, ctx.vars)

    try:
        return _check_segment_command(
            ctx,
            ur,
            heredocs,
            herestrings,
            has_proc_subst_redir,
            from_pipe,
            via_xargs,
            in_find_exec,
            pipeline_protected,
            depth,
        )
    finally:
        if saved_assign_vars is not None:
            ctx.vars = saved_assign_vars


def _check_segment_command(
    ctx: _ShellCtx,
    ur: _UnwrapResult,
    heredocs: list[str],
    herestrings: list[str],
    has_proc_subst_redir: bool,
    from_pipe: bool,
    via_xargs: bool,
    in_find_exec: bool,
    pipeline_protected: str | None,
    depth: int,
) -> str | None:
    cmd_tok = ur.rest[0]
    arg_toks = ur.rest[1:]
    if via_xargs and ur.xargs_replace_str and ur.xargs_replace_str in cmd_tok.value:
        return XARGS_INDIRECT_REASON
    if in_find_exec and "{}" in cmd_tok.value:
        return DYNAMIC_COMMAND_REASON
    if cmd_tok.has_locale_quote:
        return _parse_fail_reason("locale-translated quote in command position")
    if cmd_tok.has_shell_expansion or (cmd_tok.has_unquoted_glob and cmd_tok.value not in ("[", "[[")):
        return DYNAMIC_COMMAND_REASON

    base = os.path.basename(cmd_tok.value)
    args = [t.value for t in arg_toks]

    if base == "cd":
        target = _cd_target(args)
        if target is not None:
            target = _expand_shell_vars(target, ctx.vars)
        was_spec, was_nayutar = ctx.cwd_in_spec, ctx.cwd_in_nayutar
        ctx.cwd_in_spec = False
        ctx.cwd_in_statements = False
        ctx.cwd_in_nayutar = False
        if target is None:
            home = os.environ.get("HOME", "")
            ctx.cwd = _normpath_posix(home.replace("\\", "/")) if home else ""
        elif target == "-":
            ctx.cwd = ""
        else:
            dest = target.replace("\\", "/").rstrip("/")
            if dest == "spec" or dest.endswith("/spec"):
                ctx.cwd_in_spec = True
            elif dest == "spec/Nayutar" or dest.endswith("/spec/Nayutar") or (was_spec and dest == "Nayutar"):
                ctx.cwd_in_nayutar = True
            elif re.search(r"(?:^|/)(?:spec/)?Nayutar/(?:Statements|Fixture)(?:/|$)", dest, re.ASCII) or (
                was_nayutar and re.search(r"^(?:Statements|Fixture)(?:/|$)", dest, re.ASCII)
            ):
                ctx.cwd_in_statements = True
            ctx.update_cwd(target)

    reason: str | None = None
    if base in ("export", "declare", "typeset", "local", "readonly"):
        if base in ("export", "declare", "typeset"):
            reason = _check_export_or_declare(base, args)
        if reason is None:
            after_dd = False
            for tok in args:
                if not after_dd and tok == "--":
                    after_dd = True
                    continue
                if not after_dd and tok.startswith("-"):
                    continue
                if ASSIGNMENT_RE.match(tok):
                    name, val = tok.split("=", 1)
                    ctx.vars[name] = _expand_shell_vars(val, ctx.vars)
    elif base == "unset":
        after_dd = False
        for tok in args:
            if not after_dd and tok == "--":
                after_dd = True
                continue
            if not after_dd and tok.startswith("-"):
                continue
            ctx.vars.pop(tok, None)
    elif base == "alias":
        reason = _check_shell_alias_def(args)
    elif base == "eval" and args:
        reason = check_shell_command(" ".join(args), depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)
    elif base in SHELL_BINS:
        if from_pipe:
            reason = SHELL_PIPE_REASON
        if reason is None and (has_proc_subst_redir or any(t.has_process_subst for t in arg_toks)):
            reason = PROCESS_SUBST_REASON
        if reason is None:
            c_script = _extract_shell_c_script(args)
            if c_script is not None:
                reason = check_shell_command(c_script, depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)
        for hd in heredocs:
            if reason is None:
                reason = check_shell_command(hd, depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)
        for hs in herestrings:
            if reason is None:
                reason = check_shell_command(hs, depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)
    elif base in ("source", "."):
        if has_proc_subst_redir or any(t.has_process_subst for t in arg_toks):
            reason = PROCESS_SUBST_REASON
    elif base == "git":
        reason = _check_git_invocation(ctx, arg_toks)
    elif base == "gh":
        reason = _check_gh_invocation(arg_toks)
    elif base == "find":
        j = 0
        while j < len(arg_toks):
            if arg_toks[j].value not in ("-exec", "-execdir", "-ok", "-okdir"):
                j += 1
                continue
            end = -1
            for k in range(j + 1, len(arg_toks)):
                if arg_toks[k].value in (";", "+"):
                    end = k
                    break
            if end < 0 or end == j + 1:
                reason = _parse_fail_reason("unterminated find action")
                break
            action_toks = arg_toks[j + 1 : end]
            reason = _check_segment_tokens(
                ctx, action_toks, [], [], False, False, False, True, None, depth + 1
            )
            if reason is not None:
                break
            j = end + 1

    if reason is None and base in ("lake", "comparator"):
        reason = _check_lake_or_comparator(base, arg_toks)
    if reason is None:
        reason = _check_inline_script_exec(base, args, heredocs, herestrings)
    if reason is None:
        reason = _check_segment_mutation(
            base,
            args,
            heredocs,
            herestrings,
            via_xargs,
            pipeline_protected,
            ctx.cwd_in_spec,
            ctx.cwd_in_statements,
            ctx.cwd_in_nayutar,
            ctx.boundary,
            ctx.dynamic_models,
            ctx.dynamic_err,
            ctx.repo_roots,
            ctx.closure_cache,
            cwd=ctx.cwd,
            vars_map=ctx.vars,
        )
    if reason is None and via_xargs and base in XARGS_FORBIDDEN_BINS:
        reason = XARGS_INDIRECT_REASON
    return reason


def check_shell_command(
    command: str,
    _depth: int = 0,
    _cwd: str | None = None,
    _vars: dict[str, str] | None = None,
) -> str | None:
    """Return a specific deny reason if command violates shell guard rules, else None."""
    if _depth > 8:
        return DEPTH_LIMIT_REASON

    boundary = kisage_trust_boundary()
    repo_roots = _discover_repo_roots()
    active_spec_root = find_active_spec_root()
    dynamic_models, dynamic_err = protected_model_closure(active_spec_root)
    closure_cache: dict[Path, tuple[frozenset[str], str | None]] = {
        active_spec_root: (dynamic_models, dynamic_err)
    }

    raw_cwd = _cwd if _cwd else os.getcwd()
    cwd_norm = raw_cwd.replace("\\", "/").rstrip("/")
    ctx = _ShellCtx(
        boundary=boundary,
        repo_roots=repo_roots,
        dynamic_models=dynamic_models,
        dynamic_err=dynamic_err,
        closure_cache=closure_cache,
        cwd=_normpath_posix(raw_cwd.replace("\\", "/")) if raw_cwd else "",
        cwd_in_spec=cwd_norm.endswith("/spec") or cwd_norm == "spec",
        cwd_in_statements=bool(
            re.search(r"(?:^|/)(?:spec/)?Nayutar/(?:Statements|Fixture)(?:/|$)", cwd_norm, re.ASCII)
        ),
        cwd_in_nayutar=cwd_norm.endswith("/spec/Nayutar") or cwd_norm == "spec/Nayutar",
        vars=dict(_vars) if _vars else {},
    )

    tokens, subcommands, parse_err = _lex_shell_strict(command)
    if parse_err:
        return _parse_fail_reason(parse_err)

    segments: list[tuple[list[_Tok], str]] = []
    cur_seg: list[_Tok] = []
    for tok in tokens:
        if tok.kind == "op":
            segments.append((cur_seg, tok.value))
            cur_seg = []
        else:
            cur_seg.append(tok)
    if cur_seg:
        segments.append((cur_seg, ""))

    pipeline_protected: str | None = None
    prev_sep = ""
    pipe_group_stack: list[list[Any]] = []

    def in_piped_group() -> bool:
        return bool(pipe_group_stack) and bool(pipe_group_stack[-1][1])

    def in_case_pattern() -> bool:
        return bool(pipe_group_stack) and pipe_group_stack[-1][0] == "case" and pipe_group_stack[-1][2] == "pattern"

    def in_case_body() -> bool:
        return bool(pipe_group_stack) and pipe_group_stack[-1][0] == "case" and pipe_group_stack[-1][2] == "body"

    def push_pipe_group(kind: str) -> None:
        nonlocal prev_sep
        pipe_group_stack.append(
            [
                kind,
                prev_sep in ("|", "|&") or in_piped_group(),
                "none",
                False,
                ctx.cwd,
                ctx.cwd_in_spec,
                ctx.cwd_in_statements,
                ctx.cwd_in_nayutar,
                dict(ctx.vars),
            ]
        )
        prev_sep = ""

    def pop_pipe_group(kind: str) -> None:
        if pipe_group_stack and pipe_group_stack[-1][0] == kind:
            top = pipe_group_stack.pop()
            if kind == "(":
                ctx.cwd = top[4]
                ctx.cwd_in_spec = top[5]
                ctx.cwd_in_statements = top[6]
                ctx.cwd_in_nayutar = top[7]
                ctx.vars = top[8]

    for seg_tokens, sep_op in segments:
        word_toks: list[_Tok] = []
        heredocs: list[str] = []
        herestrings: list[str] = []
        has_proc_subst_redir = False
        idx = 0
        while idx < len(seg_tokens):
            t = seg_tokens[idx]
            if t.kind != "redir":
                word_toks.append(t)
                idx += 1
                continue
            if t.heredoc:
                heredocs.append(t.heredoc)
            base_op = t.value.lstrip("0123456789")
            if base_op in ("<<", "<<-"):
                idx += 1
                continue
            if base_op == "<<<":
                if idx + 1 < len(seg_tokens) and seg_tokens[idx + 1].kind == "word":
                    herestrings.append(seg_tokens[idx + 1].value)
                    if seg_tokens[idx + 1].has_process_subst:
                        has_proc_subst_redir = True
                    idx += 2
                    continue
                idx += 1
                continue
            if idx + 1 < len(seg_tokens) and seg_tokens[idx + 1].kind == "word":
                if seg_tokens[idx + 1].has_process_subst:
                    has_proc_subst_redir = True
                next_word = seg_tokens[idx + 1].value
                if next_word and _is_write_redir(t.value, next_word):
                    hit = _check_protected_token(
                        next_word,
                        ctx.cwd_in_spec,
                        ctx.cwd_in_statements,
                        ctx.cwd_in_nayutar,
                        ctx.boundary,
                        ctx.dynamic_models,
                        ctx.dynamic_err,
                        ctx.repo_roots,
                        ctx.closure_cache,
                        cwd=ctx.cwd,
                        vars_map=ctx.vars,
                    )
                    if hit is not None:
                        return _protected_mutation_reason(hit)
                idx += 2
                continue
            idx += 1

        in_case_header_or_pattern = False
        wi = 0
        while wi < len(word_toks):
            w = word_toks[wi]
            if pipe_group_stack and pipe_group_stack[-1][0] == "case":
                top = pipe_group_stack[-1]
                if top[2] == "wait_word":
                    top[2] = "wait_in"
                    in_case_header_or_pattern = True
                    wi += 1
                    continue
                if top[2] == "wait_in":
                    if not w.quoted and w.value == "in":
                        top[2] = "pattern"
                        top[3] = True
                    in_case_header_or_pattern = True
                    wi += 1
                    continue
                if top[2] == "pattern":
                    if not w.quoted and w.value == "esac" and top[3]:
                        pipe_group_stack.pop()
                        in_case_header_or_pattern = False
                        wi += 1
                        continue
                    top[3] = False
                    in_case_header_or_pattern = True
                    wi += 1
                    continue
            in_case_header_or_pattern = False
            if w.quoted:
                break
            if w.value == "{":
                push_pipe_group("{")
            elif w.value == "if":
                push_pipe_group("if")
            elif w.value in ("while", "until"):
                push_pipe_group("loop")
            elif w.value in ("for", "select"):
                push_pipe_group("loop")
                break
            elif w.value == "case":
                push_pipe_group("case")
                pipe_group_stack[-1][2] = "wait_word"
                in_case_header_or_pattern = True
            elif w.value == "}":
                pop_pipe_group("{")
            elif w.value == "fi":
                pop_pipe_group("if")
            elif w.value == "done":
                pop_pipe_group("loop")
            elif w.value == "esac":
                pop_pipe_group("case")
            elif w.value in ("!", "then", "elif", "else", "do"):
                pass
            elif w.value == "time":
                while wi + 1 < len(word_toks) and not word_toks[wi + 1].quoted and word_toks[wi + 1].value in ("-p", "--"):
                    wi += 1
                    if word_toks[wi].value == "--":
                        break
            elif w.value == "function":
                if wi + 1 < len(word_toks) and (word_toks[wi + 1].quoted or word_toks[wi + 1].value != "{"):
                    wi += 1
            elif w.value == "coproc":
                if (
                    wi + 2 < len(word_toks)
                    and not word_toks[wi + 1].quoted
                    and word_toks[wi + 1].value not in COPROC_RESERVED_WORDS
                    and not word_toks[wi + 2].quoted
                    and word_toks[wi + 2].value in ("{", "if", "while", "until", "for", "select", "case")
                ):
                    wi += 1
            else:
                break
            wi += 1

        seg_protected: str | None = None
        for wt in word_toks[1:]:
            if not wt.value.startswith("-"):
                seg_protected = _check_protected_token(
                    wt.value,
                    ctx.cwd_in_spec,
                    ctx.cwd_in_statements,
                    ctx.cwd_in_nayutar,
                    ctx.boundary,
                    ctx.dynamic_models,
                    ctx.dynamic_err,
                    ctx.repo_roots,
                    ctx.closure_cache,
                    cwd=ctx.cwd,
                    vars_map=ctx.vars,
                )
                if seg_protected is not None:
                    break

        if not in_case_header_or_pattern and (word_toks or heredocs or herestrings):
            from_pipe = prev_sep in ("|", "|&") or in_piped_group()
            if (
                reason := _check_segment_tokens(
                    ctx,
                    word_toks,
                    heredocs,
                    herestrings,
                    has_proc_subst_redir,
                    from_pipe,
                    False,
                    False,
                    pipeline_protected,
                    _depth,
                )
            ) is not None:
                return reason

        if sep_op == "(":
            if in_case_pattern() and pipe_group_stack[-1][3]:
                pipe_group_stack[-1][3] = False
            else:
                push_pipe_group("(")
        elif sep_op == ")":
            if in_case_pattern():
                pipe_group_stack[-1][2] = "body"
                pipe_group_stack[-1][3] = False
                prev_sep = ""
            else:
                pop_pipe_group("(")
                prev_sep = ""
        elif sep_op in (";;", ";&", ";;&"):
            if in_case_body():
                pipe_group_stack[-1][2] = "pattern"
                pipe_group_stack[-1][3] = True
            pipeline_protected = None
            prev_sep = sep_op
        elif sep_op in ("|", "|&"):
            if sep_op == "|" and in_case_pattern():
                pass
            else:
                pipeline_protected = pipeline_protected or seg_protected
                prev_sep = sep_op
        elif sep_op == "\n":
            if in_case_pattern():
                pass
            elif not seg_tokens and prev_sep in ("|", "|&", "&&", "||"):
                pass
            else:
                pipeline_protected = None
                prev_sep = sep_op
        elif sep_op:
            pipeline_protected = None
            prev_sep = sep_op

    for subcmd in subcommands:
        if (reason := check_shell_command(subcmd, _depth + 1, _cwd=ctx.cwd, _vars=ctx.vars)) is not None:
            return reason

    return None


def is_push_class(command: str) -> bool:
    return check_shell_command(command) is not None


def read_shell_command(raw: str) -> str | None:
    """Return the shell command text, None for an unwatched tool; raise ValueError when unreadable."""
    payload = json.loads(raw)
    if not isinstance(payload, dict):
        raise ValueError("expected a JSON object")
    tool_name = payload.get("tool_name")
    if not isinstance(tool_name, str) or not tool_name:
        raise ValueError("missing tool_name")
    if tool_name not in WATCHED_SHELL_TOOLS:
        return None
    tool_input = payload.get("tool_input")
    if not isinstance(tool_input, dict):
        raise ValueError(f"missing tool_input for {tool_name}")
    command = tool_input.get("command")
    if isinstance(command, str):
        return command
    if isinstance(command, list) and command and all(isinstance(part, str) for part in command):
        return shlex.join(command)
    raise ValueError(f"missing or invalid command for {tool_name}")


def main() -> int:
    try:
        command = read_shell_command(sys.stdin.buffer.read().decode("utf-8"))
    except (ValueError, UnicodeDecodeError):
        print(json.dumps(_decision(UNREADABLE_REASON)))
        return 0
    if command is not None and (reason := check_shell_command(command)) is not None:
        print(json.dumps(_decision(reason)))
    return 0


if __name__ == "__main__":
    sys.exit(main())
