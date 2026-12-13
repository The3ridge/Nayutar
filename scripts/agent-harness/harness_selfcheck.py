#!/usr/bin/env python3
"""Self-check for Nayutar coding-agent harness wiring, guards, rules and instruction files."""

from __future__ import annotations

import argparse
import hashlib
import json
import math
import re
import stat
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path, PurePosixPath
from typing import Any

_SELF_DIR = str(Path(__file__).resolve().parent)
if _SELF_DIR not in sys.path:
    sys.path.insert(0, _SELF_DIR)

from guard_protected_paths import has_spec_project, protected_model_closure  # noqa: E402

BAD_ENV_VARS: tuple[str, ...] = ("CLAUDE_TOOL_INPUT", "CLAUDE_FILE_PATHS")
REPO_SCRIPT_REF_RE = re.compile(
    r"(?:\$CLAUDE_PROJECT_DIR|\$\{CLAUDE_PROJECT_DIR\}|\$\(git rev-parse --show-toplevel\))/([^\s'\"]+)"
)
CLAUDE_MD_IMPORT_RE = re.compile(r"^@AGENTS\.md\s*$", re.MULTILINE)
NESTED_AGENTS_REF_RE = re.compile(r"`([^`\s]+/AGENTS\.md)`")
MAX_CLAUDE_MD_LINES = 200
MAX_AGENTS_MD_BYTES = 32768
MAX_ROOT_AGENTS_MD_BYTES = 16384
MAX_ROOT_AGENTS_MD_LINES = 200
MIN_PYTHON_HOOK_TIMEOUT = 10
MIN_GO_HOOK_TIMEOUT = 30
IGNORED_INSTRUCTION_DIRS: frozenset[str] = frozenset(
    {".git", ".claude", ".agents", ".codex", ".lake", "node_modules"}
)

CLAUDE_SETTINGS_REL = ".claude/settings.json"
CODEX_HOOKS_REL = ".codex/hooks.json"
GO_LAUNCHER_REL = "scripts/agent-harness/nayutar-harness"
SOURCE_MANIFEST_REL = "scripts/agent-harness/sources.sha256"


@dataclass(frozen=True)
class HookRequirement:
    py_script: str
    python_cmd: str
    go_cmd: str
    tools: tuple[str, ...] = ()


REQUIRED_SESSION_HOOKS: dict[str, tuple[HookRequirement, ...]] = {
    CLAUDE_SETTINGS_REL: (
        HookRequirement(
            py_script="harness_selfcheck.py",
            python_cmd='python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/harness_selfcheck.py" --hook',
            go_cmd=(
                '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook session-start '
                "|| echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'"
            ),
        ),
    ),
    CODEX_HOOKS_REL: (
        HookRequirement(
            py_script="harness_selfcheck.py",
            python_cmd='python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/harness_selfcheck.py" --hook',
            go_cmd=(
                '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook session-start '
                "|| echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'"
            ),
        ),
    ),
}

REQUIRED_GUARDS: dict[str, tuple[HookRequirement, ...]] = {
    CLAUDE_SETTINGS_REL: (
        HookRequirement(
            py_script="guard_protected_paths.py",
            python_cmd='python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_protected_paths.py"',
            go_cmd='"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-edit || exit 2',
            tools=("Edit", "MultiEdit", "Write", "NotebookEdit"),
        ),
        HookRequirement(
            py_script="guard_push_commands.py",
            python_cmd='python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_push_commands.py"',
            go_cmd=(
                '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-shell '
                """|| echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'"""
            ),
            tools=("Bash",),
        ),
    ),
    CODEX_HOOKS_REL: (
        HookRequirement(
            py_script="guard_protected_paths.py",
            python_cmd='python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_protected_paths.py"',
            go_cmd='"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2',
            tools=("apply_patch", "Edit", "Write"),
        ),
        HookRequirement(
            py_script="guard_push_commands.py",
            python_cmd='python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_push_commands.py"',
            go_cmd=(
                '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-shell '
                """|| echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'"""
            ),
            tools=("Bash",),
        ),
    ),
}

REQUIRED_POST_HOOKS: dict[str, tuple[HookRequirement, ...]] = {
    CLAUDE_SETTINGS_REL: (
        HookRequirement(
            py_script="post_edit_checks.py",
            python_cmd='python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/post_edit_checks.py"',
            go_cmd='"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2',
            tools=("Edit", "MultiEdit", "Write", "NotebookEdit"),
        ),
    ),
    CODEX_HOOKS_REL: (
        HookRequirement(
            py_script="post_edit_checks.py",
            python_cmd='python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/post_edit_checks.py"',
            go_cmd='"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit || exit 2',
            tools=("apply_patch", "Edit", "Write"),
        ),
    ),
}

REQUIRED_CLAUDE_DENY: tuple[str, ...] = (
    "Edit(spec/comparator.json)",
    "Edit(spec/Nayutar/Statements.lean)",
    "Edit(spec/Nayutar/Statements/**)",
    "Edit(spec/Nayutar/Fixture.lean)",
    "Edit(spec/Nayutar/Fixture/**)",
    "Edit(spec/lakefile.toml)",
    "Edit(spec/lakefile.lean)",
    "Edit(spec/lake-manifest.json)",
    "Edit(spec/lean-toolchain)",
    "Edit(internal/agentharness/**)",
    "Edit(cmd/nayutar-harness/**)",
    "Edit(scripts/agent-harness/**)",
    "Edit(scripts/tests/**)",
    "Edit(.claude/settings.json)",
    "Edit(.claude/settings.local.json)",
    "Edit(.codex/hooks.json)",
    "Edit(.agents/hooks.json)",
    "Edit(.github/**)",
    "Edit(core/theoremguard.go)",
    "Edit(core/theoremguard_test.go)",
    "Edit(core/theoremguard_fuzz_test.go)",
    "Edit(core/doc.go)",
    "Edit(core/ci_test.go)",
    "Edit(cmd/check-protected-theorems/**)",
)

TRUST_ROOT_CODEOWNERS_PATHS: tuple[str, ...] = (
    ".agents/hooks.json",
    ".claude/settings.json",
    ".claude/settings.local.json",
    ".codex/hooks.json",
    ".github/CODEOWNERS",
    ".github/dependabot.yml",
    ".github/workflows/ci.yml",
    "cmd/check-protected-theorems/main.go",
    "cmd/nayutar-harness/main.go",
    "core/ci_test.go",
    "core/doc.go",
    "core/theoremguard.go",
    "core/theoremguard_fuzz_test.go",
    "core/theoremguard_test.go",
    "internal/agentharness/policy/paths.go",
    "scripts/agent-harness/nayutar-harness",
    "scripts/agent-harness/sources.sha256",
    "scripts/tests/test-agent-harness.py",
)

MANIFEST_HEX_RE = re.compile(r"^[0-9a-f]{64}$")
MANIFEST_PATH_RE = re.compile(r"^[A-Za-z0-9._/-]+$")
MANIFEST_GO_DIRS: tuple[str, ...] = (
    "cmd/nayutar-harness",
    "internal/agentharness",
)
MANIFEST_REQUIRED_CORE_FILES: tuple[str, ...] = (
    "core/doc.go",
    "core/theoremguard.go",
)
MANIFEST_FORBIDDEN_BASENAMES: frozenset[str] = frozenset(
    {"go.mod", "go.sum", "go.work", "go.work.sum"}
)


@dataclass(frozen=True)
class Finding:
    finding_id: str
    path: str
    message: str


def _resolve_default_root() -> Path:
    res = subprocess.run(
        ["git", "rev-parse", "--show-toplevel"],
        capture_output=True,
        text=True,
        check=False,
    )
    if res.returncode == 0 and res.stdout.strip():
        return Path(res.stdout.strip()).resolve()
    return Path(__file__).resolve().parents[2]


def _git_ls_files(root: Path, *, include_untracked: bool = False) -> list[str]:
    cmd = ["git", "-C", str(root), "ls-files", "-z"]
    if include_untracked:
        cmd.extend(["--cached", "--others", "--exclude-standard"])
    res = subprocess.run(cmd, capture_output=True, check=False)
    if res.returncode != 0:
        return []
    raw = res.stdout.decode("utf-8", errors="replace")
    return [entry for entry in raw.split("\x00") if entry]


def _iter_hooks_with_matchers(entries: Any) -> list[tuple[Any, dict[str, Any]]]:
    result: list[tuple[Any, dict[str, Any]]] = []
    if not isinstance(entries, list):
        return result
    for group in entries:
        if not isinstance(group, dict):
            continue
        nested = group.get("hooks")
        if isinstance(nested, list):
            result.extend((group.get("matcher"), h) for h in nested if isinstance(h, dict))
    return result


def _matcher_matches_tool(matcher: Any, tool_name: str) -> bool:
    if matcher is None:
        return True
    if not isinstance(matcher, str):
        return False
    pat = matcher.strip()
    if pat in ("", "*"):
        return True
    try:
        return re.fullmatch(pat, tool_name) is not None
    except re.error:
        return pat == tool_name


def _is_owner_executable_file(path: Path) -> bool:
    try:
        st = path.stat()
    except OSError:
        return False
    return stat.S_ISREG(st.st_mode) and bool(st.st_mode & stat.S_IXUSR)


def _timeout_at_least(raw: Any, floor: float) -> bool:
    if isinstance(raw, bool) or not isinstance(raw, (int, float)):
        return False
    return math.isfinite(raw) and raw >= floor


def _hook_command_form(cmd: str, req: HookRequirement) -> str:
    trimmed = cmd.strip()
    if trimmed == req.python_cmd:
        return "python"
    if trimmed == req.go_cmd:
        return "go"
    return ""


def _hook_command_matches(cmd: str, req: HookRequirement) -> bool:
    return _hook_command_form(cmd, req) != ""


def _event_hook_form(rel_label: str, event_name: str, cmd: str) -> str:
    if event_name == "SessionStart":
        reqs = REQUIRED_SESSION_HOOKS.get(rel_label, ())
    elif event_name == "PreToolUse":
        reqs = REQUIRED_GUARDS.get(rel_label, ())
    elif event_name == "PostToolUse":
        reqs = REQUIRED_POST_HOOKS.get(rel_label, ())
    else:
        return ""
    for req in reqs:
        kind = _hook_command_form(cmd, req)
        if kind:
            return kind
    return ""


def _normalize_edit_deny_rule(rule: str) -> str:
    if not (rule.startswith("Edit(") and rule.endswith(")")):
        return rule
    pat = rule[len("Edit(") : -1].strip()
    if pat.startswith("./"):
        pat = pat[2:]
    elif pat.startswith("/"):
        pat = pat[1:]
    return f"Edit({pat})"


def _edit_deny_covers(deny_rules: set[str], rel_posix: str) -> bool:
    for rule in deny_rules:
        if not (rule.startswith("Edit(") and rule.endswith(")")):
            continue
        pat = rule[len("Edit(") : -1].strip()
        if not pat:
            continue
        if _glob_to_regex(pat).match(rel_posix):
            return True
    return False


def _split_codeowners_line(line: str) -> tuple[str, list[str]] | None:
    stripped = line.rstrip("\r\n").strip()
    if not stripped or stripped.startswith("#"):
        return None
    pat_chars: list[str] = []
    i = 0
    n = len(stripped)
    while i < n:
        ch = stripped[i]
        if ch == "\\" and i + 1 < n and stripped[i + 1] == " ":
            pat_chars.append(" ")
            i += 2
            continue
        if ch.isspace():
            break
        pat_chars.append(ch)
        i += 1
    pattern = "".join(pat_chars)
    if not pattern or pattern.startswith("!"):
        return None
    owners: list[str] = []
    for tok in stripped[i:].split():
        if tok.startswith("#"):
            break
        if tok.startswith("@") or ("@" in tok and not tok.endswith("@")):
            owners.append(tok)
    return pattern, owners


def _codeowners_pattern_matches(pattern: str, rel_posix: str) -> bool:
    dir_only = pattern.endswith("/")
    pat = pattern[:-1] if dir_only else pattern
    if not pat or pat == "/":
        return False
    anchored = pat.startswith("/") or "/" in pat
    pat = pat.lstrip("/")
    if not pat:
        return False
    core_rx = _glob_to_regex(pat).pattern[1:-1]
    prefix = "^" if anchored else "^(?:.+/)?"
    suffix = "/.+$" if dir_only else "$"
    return re.match(prefix + core_rx + suffix, rel_posix) is not None


def _parse_codeowners(text: str) -> list[tuple[str, list[str]]]:
    rules: list[tuple[str, list[str]]] = []
    for line in text.splitlines():
        parsed = _split_codeowners_line(line)
        if parsed is not None:
            rules.append(parsed)
    return rules


def _codeowners_covers(rules: list[tuple[str, list[str]]], rel_posix: str) -> bool:
    matched = False
    last_owners: list[str] = []
    for pattern, owners in rules:
        if _codeowners_pattern_matches(pattern, rel_posix):
            matched = True
            last_owners = owners
    return matched and bool(last_owners)


def _check_protected_model_closure_sync(
    root: Path,
    claude_deny_set: set[str] | None,
    findings: list[Finding],
) -> None:
    has_spec = has_spec_project(root)
    sorted_models: list[str] = []
    if has_spec:
        models, err = protected_model_closure(root)
        if err is not None:
            findings.append(
                Finding(
                    "H9",
                    "spec/Nayutar/Statements.lean",
                    f"could not compute protected model closure: {err}",
                )
            )
        else:
            sorted_models = sorted(models)
            if claude_deny_set is not None:
                for rel_model in sorted_models:
                    if not _edit_deny_covers(claude_deny_set, rel_model):
                        findings.append(
                            Finding(
                                "H9",
                                CLAUDE_SETTINGS_REL,
                                f"permissions.deny does not cover protected model '{rel_model}' (add 'Edit({rel_model})')",
                            )
                        )

    codeowners_rel = ".github/CODEOWNERS"
    codeowners_path = root / codeowners_rel
    if not has_spec and not codeowners_path.is_file():
        return
    if not codeowners_path.is_file():
        findings.append(Finding("H9", codeowners_rel, f"{codeowners_rel} is missing"))
        return
    try:
        codeowners_text = codeowners_path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        findings.append(Finding("H9", codeowners_rel, f"could not read {codeowners_rel}: {exc}"))
        return
    rules = _parse_codeowners(codeowners_text)
    targets = sorted(set(sorted_models) | set(TRUST_ROOT_CODEOWNERS_PATHS))
    for rel_path in targets:
        if not _codeowners_covers(rules, rel_path):
            findings.append(
                Finding(
                    "H9",
                    codeowners_rel,
                    f"CODEOWNERS does not cover protected model '{rel_path}'",
                )
            )


def _is_valid_manifest_rel_path(rel: str) -> bool:
    if not rel or MANIFEST_PATH_RE.fullmatch(rel) is None:
        return False
    if rel.startswith("/") or rel.endswith("/"):
        return False
    if "//" in rel or ".." in rel:
        return False
    if "/./" in f"/{rel}/":
        return False
    return PurePosixPath(rel).name not in MANIFEST_FORBIDDEN_BASENAMES


def _check_source_manifest(root: Path, findings: list[Finding]) -> None:
    manifest_path = root / SOURCE_MANIFEST_REL
    if not manifest_path.exists() and not manifest_path.is_symlink():
        findings.append(Finding("H11", SOURCE_MANIFEST_REL, f"{SOURCE_MANIFEST_REL} is missing"))
        return
    if manifest_path.is_symlink() or not manifest_path.is_file():
        findings.append(Finding("H11", SOURCE_MANIFEST_REL, f"{SOURCE_MANIFEST_REL} must be a regular file"))
        return
    try:
        text = manifest_path.read_bytes().decode("utf-8")
    except (OSError, UnicodeDecodeError):
        findings.append(Finding("H11", SOURCE_MANIFEST_REL, f"could not read {SOURCE_MANIFEST_REL}"))
        return
    body = text[:-1] if text.endswith("\n") else text
    if not body:
        findings.append(Finding("H11", SOURCE_MANIFEST_REL, f"{SOURCE_MANIFEST_REL} is empty"))
        return

    entries: list[tuple[str, str]] = []
    manifest_set: set[str] = set()
    prev_rel = ""
    for idx, line in enumerate(body.split("\n")):
        line_no = idx + 1
        if len(line) < 67 or line[64:66] != "  ":
            findings.append(Finding("H11", SOURCE_MANIFEST_REL, f"invalid manifest entry on line {line_no}"))
            return
        hex_digest = line[:64]
        rel = line[66:]
        if MANIFEST_HEX_RE.fullmatch(hex_digest) is None or not _is_valid_manifest_rel_path(rel):
            findings.append(Finding("H11", SOURCE_MANIFEST_REL, f"invalid manifest entry on line {line_no}"))
            return
        if prev_rel and rel <= prev_rel:
            findings.append(
                Finding(
                    "H11",
                    SOURCE_MANIFEST_REL,
                    f"manifest entry on line {line_no} is not strictly sorted: '{rel}'",
                )
            )
            return
        prev_rel = rel
        entries.append((hex_digest, rel))
        manifest_set.add(rel)

    for expected_hex, rel in entries:
        target = root / rel
        if not target.exists() and not target.is_symlink():
            findings.append(Finding("H11", rel, f"listed in {SOURCE_MANIFEST_REL} but missing"))
            continue
        if target.is_symlink() or not target.is_file():
            findings.append(Finding("H11", rel, f"listed in {SOURCE_MANIFEST_REL} but not a regular file"))
            continue
        try:
            file_bytes = target.read_bytes()
        except OSError:
            findings.append(Finding("H11", rel, f"listed in {SOURCE_MANIFEST_REL} but unreadable"))
            continue
        if hashlib.sha256(file_bytes).hexdigest() != expected_hex:
            findings.append(Finding("H11", rel, f"SHA-256 mismatch against {SOURCE_MANIFEST_REL}"))

    required_set: set[str] = set(MANIFEST_REQUIRED_CORE_FILES)

    def _walk_go_dir(rel_dir: str) -> None:
        abs_dir = root / rel_dir
        if abs_dir.is_symlink() or not abs_dir.is_dir():
            return
        try:
            children = sorted(abs_dir.iterdir(), key=lambda p: p.name)
        except OSError:
            return
        for entry in children:
            child_rel = f"{rel_dir}/{entry.name}"
            if not entry.is_symlink() and entry.is_dir():
                _walk_go_dir(child_rel)
            elif entry.name.endswith(".go") and not entry.name.endswith("_test.go"):
                required_set.add(child_rel)

    for dir_rel in MANIFEST_GO_DIRS:
        _walk_go_dir(dir_rel)

    for rel in sorted(required_set):
        if rel not in manifest_set:
            findings.append(Finding("H11", rel, f"missing from {SOURCE_MANIFEST_REL}"))


def _check_hook_file(root: Path, rel_label: str, findings: list[Finding]) -> tuple[int, set[str] | None, bool]:
    path = root / rel_label
    if not path.is_file():
        findings.append(Finding("H4", rel_label, f"{rel_label} is missing"))
        return 0, None, False
    try:
        cfg = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        findings.append(Finding("H4", rel_label, f"could not parse hook config: {exc}"))
        return 0, None, False
    hooks_map = cfg.get("hooks") if isinstance(cfg, dict) else None
    if not isinstance(hooks_map, dict):
        findings.append(Finding("H4", rel_label, "missing 'hooks' object"))
        return 0, None, False

    is_claude = rel_label == CLAUDE_SETTINGS_REL
    deny_set: set[str] | None = None
    if is_claude:
        perms = cfg.get("permissions")
        deny = perms.get("deny") if isinstance(perms, dict) else None
        deny_set = {item for item in deny if isinstance(item, str)} if isinstance(deny, list) else set()
        normalized_deny_set = {_normalize_edit_deny_rule(item) for item in deny_set}
        for rule in REQUIRED_CLAUDE_DENY:
            if rule not in normalized_deny_set:
                findings.append(Finding("H9", rel_label, f"permissions.deny is missing '{rule}'"))

    total = 0
    uses_go_launcher = False
    session_start: list[str] = []
    pre_tool: list[tuple[Any, str]] = []
    post_tool: list[tuple[Any, str]] = []
    for event_name in sorted(hooks_map):
        entries = hooks_map[event_name]
        for matcher, hook in _iter_hooks_with_matchers(entries):
            if hook.get("type") != "command":
                continue
            total += 1
            cmd = hook.get("command")
            cmd_str = cmd if isinstance(cmd, str) else ""

            if event_name == "SessionStart":
                session_start.append(cmd_str)
            elif event_name == "PreToolUse":
                pre_tool.append((matcher, cmd_str))
                if is_claude and hook.get("onFailure") != "block":
                    findings.append(
                        Finding("H3", rel_label, 'PreToolUse command hook lacks "onFailure": "block"')
                    )
            elif event_name == "PostToolUse":
                post_tool.append((matcher, cmd_str))

            form = _event_hook_form(rel_label, event_name, cmd_str)
            if form == "python":
                if not _timeout_at_least(hook.get("timeout"), MIN_PYTHON_HOOK_TIMEOUT):
                    findings.append(
                        Finding(
                            "H4",
                            rel_label,
                            f"{event_name} hook requires a numeric timeout >= {MIN_PYTHON_HOOK_TIMEOUT}",
                        )
                    )
            elif form == "go":
                uses_go_launcher = True
                if not _timeout_at_least(hook.get("timeout"), MIN_GO_HOOK_TIMEOUT):
                    findings.append(
                        Finding(
                            "H4",
                            rel_label,
                            f"{event_name} hook requires a numeric timeout >= {MIN_GO_HOOK_TIMEOUT}",
                        )
                    )

            for var in BAD_ENV_VARS:
                if var in cmd_str:
                    findings.append(
                        Finding(
                            "H1",
                            rel_label,
                            f"hook command references non-existent {var}; read JSON from stdin instead",
                        )
                    )

            for match in REPO_SCRIPT_REF_RE.finditer(cmd_str):
                rel_script = match.group(1)
                if not (root / rel_script).exists():
                    findings.append(
                        Finding("H2", rel_label, f"hook command references missing repo script '{rel_script}'")
                    )

    for req in REQUIRED_SESSION_HOOKS[rel_label]:
        if not any(_hook_command_matches(cmd, req) for cmd in session_start):
            findings.append(
                Finding(
                    "H4",
                    rel_label,
                    f"no SessionStart hook runs {req.py_script}",
                )
            )

    for req in REQUIRED_GUARDS[rel_label]:
        for tool in req.tools:
            if not any(_hook_command_matches(cmd, req) and _matcher_matches_tool(m, tool) for m, cmd in pre_tool):
                findings.append(
                    Finding(
                        "H4",
                        rel_label,
                        f"no PreToolUse hook runs {req.py_script} for the {tool} tool",
                    )
                )

    for req in REQUIRED_POST_HOOKS[rel_label]:
        for tool in req.tools:
            if not any(_hook_command_matches(cmd, req) and _matcher_matches_tool(m, tool) for m, cmd in post_tool):
                findings.append(
                    Finding(
                        "H4",
                        rel_label,
                        f"no PostToolUse hook runs {req.py_script} for the {tool} tool",
                    )
                )

    if uses_go_launcher and not _is_owner_executable_file(root / GO_LAUNCHER_REL):
        findings.append(
            Finding(
                "H4",
                rel_label,
                f"harness launcher '{GO_LAUNCHER_REL}' must exist and be executable by its owner",
            )
        )
    return total, deny_set, uses_go_launcher


def _expand_braces(pattern: str) -> list[str]:
    """Expand brace alternatives such as {a,b,c} (including nested braces)."""
    start = -1
    depth = 0
    for idx, ch in enumerate(pattern):
        if ch == "{":
            if depth == 0:
                start = idx
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0 and start != -1:
                prefix, inner, suffix = pattern[:start], pattern[start + 1 : idx], pattern[idx + 1 :]
                options: list[str] = []
                buf: list[str] = []
                inner_depth = 0
                for c in inner:
                    if c == "{":
                        inner_depth += 1
                    elif c == "}":
                        inner_depth -= 1
                    elif c == "," and inner_depth == 0:
                        options.append("".join(buf))
                        buf = []
                        continue
                    buf.append(c)
                options.append("".join(buf))
                expanded: list[str] = []
                for opt in options:
                    expanded.extend(_expand_braces(prefix + opt + suffix))
                return expanded
    return [pattern]


def _glob_to_regex(pattern: str) -> re.Pattern[str]:
    pat = pattern.strip()
    if pat.startswith("./"):
        pat = pat[2:]
    elif pat.startswith("/"):
        pat = pat[1:]
    out: list[str] = ["^"]
    i = 0
    n = len(pat)
    while i < n:
        if pat[i : i + 3] == "**/":
            out.append("(?:.+/)?")
            i += 3
        elif pat[i : i + 3] == "/**" and i + 3 == n:
            out.append("/.+")
            i += 3
        elif pat[i : i + 2] == "**":
            out.append(".*")
            i += 2
        elif pat[i] == "*":
            out.append("[^/]*")
            i += 1
        elif pat[i] == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(pat[i]))
            i += 1
    out.append("$")
    return re.compile("".join(out))


def _matches_rule_glob(pattern: str, tracked_files: list[str]) -> bool:
    regexes = [_glob_to_regex(alt) for alt in _expand_braces(pattern)]
    return any(rx.match(f) for rx in regexes for f in tracked_files)


def _strip_yaml_scalar(raw: str) -> str:
    val = raw.strip()
    if len(val) >= 2 and val[0] == val[-1] and val[0] in ('"', "'"):
        return val[1:-1]
    if " #" in val:
        val = val.split(" #", 1)[0].rstrip()
    return val


def _split_inline_yaml_list(inner: str) -> list[str]:
    items: list[str] = []
    buf: list[str] = []
    in_quote: str | None = None
    brace_depth = 0
    for i, ch in enumerate(inner):
        if in_quote is not None:
            if ch == in_quote and inner[i - 1] != "\\":
                in_quote = None
        elif ch in ('"', "'"):
            in_quote = ch
        elif ch == "{":
            brace_depth += 1
        elif ch == "}":
            brace_depth = max(0, brace_depth - 1)
        elif ch == "," and brace_depth == 0:
            if token := _strip_yaml_scalar("".join(buf)):
                items.append(token)
            buf = []
            continue
        buf.append(ch)
    if tail := _strip_yaml_scalar("".join(buf)):
        items.append(tail)
    return items


def extract_frontmatter_paths(text: str) -> list[str]:
    """Return the `paths:` entries of a rule file's frontmatter (block or inline list)."""
    lines = text.splitlines()
    if not lines or lines[0].lstrip("﻿").strip() != "---":
        return []
    try:
        end_idx = next(i for i in range(1, len(lines)) if lines[i].strip() == "---")
    except StopIteration:
        return []

    fm = lines[1:end_idx]
    paths: list[str] = []
    for idx, line in enumerate(fm):
        if not re.match(r"^paths\s*:", line):
            continue
        rest = line.split(":", 1)[1].strip()
        if rest.startswith("[") and rest.endswith("]"):
            paths.extend(_split_inline_yaml_list(rest[1:-1]))
        elif rest:
            paths.append(_strip_yaml_scalar(rest))
        else:
            for sub in fm[idx + 1 :]:
                if not sub.strip() or sub.lstrip().startswith("#"):
                    continue
                if not sub[0].isspace():
                    break
                m_item = re.match(r"^\s*-\s+(.*)$", sub)
                if m_item is not None and (item := _strip_yaml_scalar(m_item.group(1))):
                    paths.append(item)
    return paths


def _is_model_invocable_skill(skill_md: Path) -> bool:
    text = skill_md.read_text(encoding="utf-8", errors="replace")
    lines = text.splitlines()
    if not lines or lines[0].lstrip("\ufeff").strip() != "---":
        return True
    try:
        end_idx = next(i for i in range(1, len(lines)) if lines[i].strip() == "---")
    except StopIteration:
        return True
    for line in lines[1:end_idx]:
        m = re.match(r"^disable-model-invocation\s*:\s*(.+)$", line)
        if m is not None and _strip_yaml_scalar(m.group(1)).lower() == "true":
            return False
    return True


def _is_nested_instruction(rel: str, filename: str) -> bool:
    parts = PurePosixPath(rel).parts
    return (
        len(parts) > 1
        and parts[-1] == filename
        and not any(part in IGNORED_INSTRUCTION_DIRS for part in parts[:-1])
    )


def _instruction_chain_bytes(root: Path, dir_rel: str) -> int:
    total = 0
    root_agents = root / "AGENTS.md"
    if root_agents.is_file():
        total += root_agents.stat().st_size
    cur = root
    for part in PurePosixPath(dir_rel).parts:
        cur = cur / part
        candidate = cur / "AGENTS.md"
        if candidate.is_file():
            total += candidate.stat().st_size
    return total


def _check_nested_instructions(
    root: Path,
    repo_files: list[str],
    agents_text: str,
    findings: list[Finding],
) -> int:
    listed_paths = list(dict.fromkeys(NESTED_AGENTS_REF_RE.findall(agents_text)))
    listed_set = set(listed_paths)

    for listed in listed_paths:
        parts = PurePosixPath(listed).parts
        if listed.startswith("/") or ".." in parts or not (root / listed).is_file():
            findings.append(Finding("H10", "AGENTS.md", f"lists '{listed}', which does not exist"))

    nested_agents = [p for p in repo_files if _is_nested_instruction(p, "AGENTS.md") and (root / p).is_file()]
    for rel_path in nested_agents:
        dir_rel = PurePosixPath(rel_path).parent.as_posix()
        chain_bytes = _instruction_chain_bytes(root, dir_rel)
        if chain_bytes > MAX_AGENTS_MD_BYTES:
            findings.append(
                Finding(
                    "H7",
                    rel_path,
                    f"instruction chain down to {dir_rel} is {chain_bytes} bytes (limit is {MAX_AGENTS_MD_BYTES})",
                )
            )
        if rel_path not in listed_set:
            findings.append(Finding("H10", rel_path, "nested AGENTS.md is not listed in the root AGENTS.md"))

        sibling_claude_rel = f"{dir_rel}/CLAUDE.md"
        sibling_claude = root / sibling_claude_rel
        sibling_text = sibling_claude.read_text(encoding="utf-8", errors="replace") if sibling_claude.is_file() else ""
        if not sibling_claude.is_file() or not CLAUDE_MD_IMPORT_RE.search(sibling_text):
            findings.append(
                Finding(
                    "H10",
                    sibling_claude_rel,
                    "does not exist or does not import the sibling AGENTS.md with an '@AGENTS.md' line",
                )
            )

    for rel_path in repo_files:
        if not _is_nested_instruction(rel_path, "CLAUDE.md") or not (root / rel_path).is_file():
            continue
        dir_rel = PurePosixPath(rel_path).parent.as_posix()
        if not (root / dir_rel / "AGENTS.md").is_file():
            findings.append(
                Finding(
                    "H10",
                    rel_path,
                    "nested CLAUDE.md has no sibling AGENTS.md, so other agents would not see these instructions",
                )
            )

    return len(nested_agents)


def run_selfcheck(root: Path) -> tuple[list[Finding], dict[str, Any]]:
    findings: list[Finding] = []
    tracked_files = _git_ls_files(root)

    # H1-H4, H9, H11: hook configs for both agents, protected model closure sync, and source manifest
    claude_hooks, claude_deny_set, claude_uses_go = _check_hook_file(root, CLAUDE_SETTINGS_REL, findings)
    codex_hooks, _, codex_uses_go = _check_hook_file(root, CODEX_HOOKS_REL, findings)
    _check_protected_model_closure_sync(root, claude_deny_set, findings)
    launcher_path = root / GO_LAUNCHER_REL
    if claude_uses_go or codex_uses_go or launcher_path.exists() or launcher_path.is_symlink():
        _check_source_manifest(root, findings)

    # H5: .claude/rules frontmatter paths: entries match at least one tracked file
    rules_dir = root / ".claude" / "rules"
    rule_count = 0
    if rules_dir.is_dir():
        for rule_file in sorted(rules_dir.rglob("*.md")):
            rule_count += 1
            rel_rule = rule_file.relative_to(root).as_posix()
            text = rule_file.read_text(encoding="utf-8", errors="replace")
            for pat in extract_frontmatter_paths(text):
                if not _matches_rule_glob(pat, tracked_files):
                    findings.append(Finding("H5", rel_rule, f"paths entry '{pat}' matches no tracked file"))

    # H6: CLAUDE.md imports AGENTS.md so both agents read one rule set
    claude_md = root / "CLAUDE.md"
    agents_md = root / "AGENTS.md"
    for doc in (claude_md, agents_md):
        if not doc.is_file():
            findings.append(Finding("H6", doc.name, f"{doc.name} does not exist"))
    if claude_md.is_file():
        claude_text = claude_md.read_text(encoding="utf-8", errors="replace")
        if not CLAUDE_MD_IMPORT_RE.search(claude_text):
            findings.append(Finding("H6", "CLAUDE.md", "CLAUDE.md does not import AGENTS.md with an '@AGENTS.md' line"))

        # H7: size limits
        line_count = len(claude_text.splitlines())
        if line_count > MAX_CLAUDE_MD_LINES:
            findings.append(
                Finding("H7", "CLAUDE.md", f"CLAUDE.md has {line_count} lines (limit is {MAX_CLAUDE_MD_LINES})")
            )
    agents_text = ""
    if agents_md.is_file():
        byte_size = agents_md.stat().st_size
        if byte_size > MAX_ROOT_AGENTS_MD_BYTES:
            findings.append(
                Finding("H7", "AGENTS.md", f"AGENTS.md is {byte_size} bytes (limit is {MAX_ROOT_AGENTS_MD_BYTES})")
            )
        agents_text = agents_md.read_text(encoding="utf-8", errors="replace")
        agents_lines = len(agents_text.splitlines())
        if agents_lines > MAX_ROOT_AGENTS_MD_LINES:
            findings.append(
                Finding("H7", "AGENTS.md", f"AGENTS.md has {agents_lines} lines (limit is {MAX_ROOT_AGENTS_MD_LINES})")
            )

    repo_files = sorted(set(_git_ls_files(root, include_untracked=True)))
    nested_instructions = _check_nested_instructions(root, repo_files, agents_text, findings)

    skills_dir = root / ".agents" / "skills"
    skill_links = 0
    if skills_dir.is_dir():
        for entry in sorted(skills_dir.iterdir(), key=lambda p: p.name):
            skill_links += 1
            if not entry.is_dir() or not (entry / "SKILL.md").is_file():
                findings.append(
                    Finding(
                        "H8",
                        entry.relative_to(root).as_posix(),
                        "entry under .agents/skills does not resolve to a directory containing SKILL.md",
                    )
                )

    claude_skills_dir = root / ".claude" / "skills"
    if claude_skills_dir.is_dir():
        for claude_skill in sorted(claude_skills_dir.iterdir(), key=lambda p: p.name):
            if not claude_skill.is_dir():
                continue
            skill_md = claude_skill / "SKILL.md"
            if not skill_md.is_file():
                findings.append(
                    Finding(
                        "H8",
                        claude_skill.relative_to(root).as_posix(),
                        "directory under .claude/skills is missing SKILL.md",
                    )
                )
                continue
            if not _is_model_invocable_skill(skill_md):
                continue
            agent_entry = skills_dir / claude_skill.name
            if not agent_entry.exists() and not agent_entry.is_symlink():
                findings.append(
                    Finding(
                        "H8",
                        claude_skill.relative_to(root).as_posix(),
                        f"model-invocable skill '{claude_skill.name}' is missing from .agents/skills/{claude_skill.name}",
                    )
                )
            elif agent_entry.is_dir() and (agent_entry / "SKILL.md").is_file():
                try:
                    same_target = agent_entry.resolve() == claude_skill.resolve()
                except (OSError, RuntimeError):
                    same_target = False
                if not same_target:
                    findings.append(
                        Finding(
                            "H8",
                            agent_entry.relative_to(root).as_posix(),
                            f"skill entry does not resolve to .claude/skills/{claude_skill.name}",
                        )
                    )

    meta = {
        "claude_hooks": claude_hooks,
        "codex_hooks": codex_hooks,
        "rules": rule_count,
        "codex_skills": skill_links,
        "nested_instructions": nested_instructions,
    }
    return findings, meta


def _summary(meta: dict[str, Any]) -> str:
    return (
        "agent_harness_selfcheck: OK "
        f"(claude_hooks={meta['claude_hooks']}, codex_hooks={meta['codex_hooks']}, "
        f"rules={meta['rules']}, codex_skills={meta['codex_skills']}, "
        f"nested_instructions={meta['nested_instructions']})"
    )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Verify Nayutar coding-agent harness health.")
    parser.add_argument("--root", type=Path, default=None, help="Repository root directory")
    parser.add_argument(
        "--hook",
        action="store_true",
        help="Emit a single-line SessionStart summary and always exit 0",
    )
    args = parser.parse_args(argv)

    root = args.root.resolve() if args.root is not None else _resolve_default_root()
    findings, meta = run_selfcheck(root)

    if args.hook:
        if findings:
            ids = ", ".join(sorted({f.finding_id for f in findings}))
            print(
                f"agent_harness_selfcheck_FAILED: {len(findings)} finding(s): {ids}; "
                "run python3 scripts/agent-harness/harness_selfcheck.py"
            )
        else:
            print(_summary(meta))
        return 0

    if findings:
        for finding in findings:
            print(f"{finding.finding_id} {finding.path}: {finding.message}")
        return 1
    print(_summary(meta))
    return 0


if __name__ == "__main__":
    sys.exit(main())
