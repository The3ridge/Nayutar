#!/usr/bin/env python3
"""PreToolUse guard blocking edits to git internals, env, key and secret files, theorem statements, comparator config, human-facing YAML, and the kisage trust boundary."""

from __future__ import annotations

import json
import os
import re
import sys
from dataclasses import dataclass
from pathlib import Path, PurePosixPath

_SELF_DIR = str(Path(__file__).resolve().parent)
if _SELF_DIR not in sys.path:
    sys.path.insert(0, _SELF_DIR)

from hook_payload import read_hook_stdin_or_exit  # noqa: E402

ENV_ALLOWED_SUFFIXES: tuple[str, ...] = (".example", ".template", ".sample")
KEY_SUFFIXES: tuple[str, ...] = (".key", ".pem")
YAML_SUFFIXES: tuple[str, ...] = (".yaml", ".yml")
PROTECTED_DIRS = frozenset({"secrets", ".git"})
DEFAULT_KISAGE_HOST_CONFIG = "~/.config/kisage/nayutar.json"
HOST_CONFIG_PATH_KEYS: tuple[str, ...] = ("storeDirectory", "lockDirectory")
RESOURCE_PATH_KEYS: tuple[str, ...] = ("managementRoot", "targetPath")
FALLBACK_REPO_ROOT = Path(__file__).resolve().parents[2]


def _is_protected_env_name(name: str) -> bool:
    is_env = name == ".env" or name.startswith(".env.") or name.endswith(".env")
    return is_env and not name.endswith(ENV_ALLOWED_SUFFIXES)


def _expand_home_tilde(raw: str) -> tuple[str, bool]:
    if not raw.startswith("~"):
        return raw, True
    if raw == "~" or raw.startswith("~/"):
        home = os.environ.get("HOME", "")
        if home:
            expanded = home.rstrip("/") + raw[1:]
            return (expanded or "/"), True
    return raw, False


def _lexical_abs(raw: str) -> Path:
    p, _ = _expand_home_tilde(raw)
    return Path(os.path.abspath(p))


def _lexical_abs_strict(raw: str) -> Path | None:
    p, ok = _expand_home_tilde(raw)
    if not ok:
        return None
    return Path(os.path.abspath(p))


def _resolve(raw: str) -> Path:
    return _lexical_abs(raw).resolve()


def _git_toplevel_from(start: Path) -> Path | None:
    cur = start
    for candidate in (cur, *cur.parents):
        if (candidate / ".git").exists():
            try:
                return candidate.resolve()
            except (OSError, RuntimeError):
                return candidate
    return None


def _discover_worktree_roots(seed: Path) -> list[Path]:
    dot_git = seed / ".git"
    try:
        is_dir = dot_git.is_dir()
        exists = dot_git.exists()
    except OSError:
        return []
    if not exists:
        return []
    common_dir: Path | None = None
    if is_dir:
        common_dir = dot_git
    else:
        try:
            first_line = dot_git.read_text(encoding="utf-8", errors="replace").splitlines()[0].strip()
        except (OSError, IndexError):
            return []
        if not first_line.startswith("gitdir:"):
            return []
        wt_git_raw = first_line[len("gitdir:") :].strip()
        if not wt_git_raw:
            return []
        wt_git_dir = Path(os.path.normpath(wt_git_raw if os.path.isabs(wt_git_raw) else os.path.join(str(seed), wt_git_raw)))
        try:
            cd_line = (wt_git_dir / "commondir").read_text(encoding="utf-8", errors="replace").splitlines()[0].strip()
        except (OSError, IndexError):
            return []
        if not cd_line:
            return []
        common_dir = Path(os.path.normpath(cd_line if os.path.isabs(cd_line) else os.path.join(str(wt_git_dir), cd_line)))
    try:
        common_dir = common_dir.resolve()
    except (OSError, RuntimeError):
        pass
    found: list[Path] = []
    if common_dir.name == ".git":
        main_root = common_dir.parent
        try:
            main_root = main_root.resolve()
        except (OSError, RuntimeError):
            pass
        found.append(main_root)
    wt_parent = common_dir / "worktrees"
    try:
        entries = sorted(wt_parent.iterdir(), key=lambda p: p.name)
    except OSError:
        return found
    for entry in entries:
        try:
            gd_line = (entry / "gitdir").read_text(encoding="utf-8", errors="replace").splitlines()[0].strip()
        except (OSError, IndexError):
            continue
        if not gd_line:
            continue
        gd_path = Path(os.path.normpath(gd_line if os.path.isabs(gd_line) else os.path.join(str(entry), gd_line)))
        if gd_path.name == ".git":
            wt_root = gd_path.parent
            try:
                wt_root = wt_root.resolve()
            except (OSError, RuntimeError):
                pass
            found.append(wt_root)
    return found


def _discover_repo_roots() -> tuple[Path, ...]:
    roots: list[Path] = []

    def add_root(r: Path | None) -> None:
        if r is not None and r not in roots:
            roots.append(r)

    add_root(_git_toplevel_from(Path.cwd()))
    add_root(FALLBACK_REPO_ROOT)
    for seed in list(roots):
        for wt in _discover_worktree_roots(seed):
            add_root(wt)
    return tuple(roots)


def kisage_trust_boundary() -> list[Path]:
    """Return the host config and every store, lock and managed path it names."""
    host_config = _resolve(os.environ.get("KISAGE_HOST_CONFIG") or DEFAULT_KISAGE_HOST_CONFIG)
    boundary = [host_config]
    try:
        data = json.loads(host_config.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return boundary
    if not isinstance(data, dict):
        return boundary

    candidates = [data.get(key) for key in HOST_CONFIG_PATH_KEYS]
    resources = data.get("resources")
    if isinstance(resources, list):
        for resource in resources:
            if isinstance(resource, dict):
                candidates.extend(resource.get(key) for key in RESOURCE_PATH_KEYS)
    for candidate in candidates:
        if isinstance(candidate, str) and candidate.strip():
            try:
                boundary.append(_resolve(candidate))
            except (OSError, RuntimeError):
                continue
    return boundary


def _inside(target: Path, root: Path) -> bool:
    return target == root or root in target.parents


STATEMENT_TREES: tuple[tuple[str, ...], ...] = (
    ("spec", "Nayutar", "Statements"),
    ("spec", "Nayutar", "Fixture"),
)
STATEMENT_FILES: tuple[tuple[str, ...], ...] = (
    ("spec", "comparator.json"),
    ("spec", "Nayutar", "Statements.lean"),
    ("spec", "Nayutar", "Fixture.lean"),
    ("spec", "lakefile.toml"),
    ("spec", "lakefile.lean"),
    ("spec", "lake-manifest.json"),
    ("spec", "lean-toolchain"),
)
MODEL_OR_BUILD_PATHS: tuple[tuple[str, ...], ...] = (
    ("spec", "Nayutar", "Fixture"),
    ("spec", "Nayutar", "Fixture.lean"),
    ("spec", "lakefile.toml"),
    ("spec", "lakefile.lean"),
    ("spec", "lake-manifest.json"),
    ("spec", "lean-toolchain"),
)
TRUST_ROOT_TREES: tuple[tuple[str, ...], ...] = (
    ("internal", "agentharness"),
    ("cmd", "nayutar-harness"),
    ("scripts", "agent-harness"),
    ("scripts", "tests"),
    (".github",),
    ("cmd", "check-protected-theorems"),
)
TRUST_ROOT_FILES: tuple[tuple[str, ...], ...] = (
    (".claude", "settings.json"),
    (".claude", "settings.local.json"),
    (".codex", "hooks.json"),
    (".agents", "hooks.json"),
    ("core", "theoremguard.go"),
    ("core", "theoremguard_test.go"),
    ("core", "theoremguard_fuzz_test.go"),
    ("core", "doc.go"),
    ("core", "ci_test.go"),
)


def is_protected_trust_root_rel(rel_posix: str) -> bool:
    parts = tuple(p for p in rel_posix.split("/") if p and p != ".")
    if any(parts[-len(f) :] == f for f in TRUST_ROOT_FILES):
        return True
    return any(
        parts[i : i + len(tree)] == tree
        for tree in TRUST_ROOT_TREES
        for i in range(len(parts) - len(tree) + 1)
    )


def _is_protected_statement_path(parts: tuple[str, ...]) -> bool:
    if any(parts[-len(f) :] == f for f in STATEMENT_FILES):
        return True
    return any(
        parts[i : i + len(tree)] == tree
        for tree in STATEMENT_TREES
        for i in range(len(parts) - len(tree) + 1)
    )


def _is_model_or_build_path(parts: tuple[str, ...]) -> bool:
    if any(parts[-len(f) :] == f for f in MODEL_OR_BUILD_PATHS):
        return True
    return any(parts[i : i + 3] == ("spec", "Nayutar", "Fixture") for i in range(len(parts) - 2))


LEAN_STDLIB_ROOTS = frozenset({"Init", "Std", "Lean"})
LEAN_POST_HEADER_COMMAND_HEADS = frozenset(
    {
        "namespace",
        "open",
        "set_option",
        "section",
        "end",
        "universe",
        "universes",
        "variable",
        "variables",
        "def",
        "abbrev",
        "structure",
        "inductive",
        "coinductive",
        "class",
        "theorem",
        "lemma",
        "example",
        "axiom",
        "opaque",
        "private",
        "protected",
        "noncomputable",
        "partial",
        "unsafe",
        "mutual",
        "attribute",
        "deriving",
        "macro",
        "macro_rules",
        "syntax",
        "elab",
        "elab_rules",
        "declare_syntax_cat",
        "instance",
        "notation",
        "infix",
        "infixl",
        "infixr",
        "prefix",
        "postfix",
        "local",
        "scoped",
        "export",
        "initialize",
        "builtin_initialize",
        "gen_injective_theorems",
        "register_simp_attr",
        "add_decl_doc",
    }
)
LEAN_POST_HEADER_HASH_COMMANDS = frozenset(
    {
        "#check",
        "#eval",
        "#print",
        "#reduce",
        "#guard",
        "#exit",
    }
)
LEAN_HEADER_RESERVED_WORDS = LEAN_POST_HEADER_COMMAND_HEADS | frozenset(
    {
        "module",
        "prelude",
        "import",
        "public",
        "meta",
        "all",
        "where",
        "include",
        "omit",
        "constant",
    }
)
SPEC_PROJECT_MARKERS: tuple[tuple[str, ...], ...] = (
    ("spec", "Nayutar", "Statements.lean"),
    ("spec", "comparator.json"),
    ("spec", "lakefile.toml"),
    ("spec", "lakefile.lean"),
)


class LeanImportError(ValueError):
    """Raised when Lean import headers or transitive module dependencies cannot be safely parsed."""


@dataclass(frozen=True)
class _HeaderToken:
    kind: str
    text: str = ""
    parts: tuple[str, ...] = ()
    escaped: bool = False
    delim_ok: bool = False


def _is_header_whitespace(ch: str) -> bool:
    return ch in (" ", "\t", "\n", "\r")


def _is_header_ascii_ident_start(ch: str) -> bool:
    return ("a" <= ch <= "z") or ("A" <= ch <= "Z") or ch == "_"


def _is_header_ascii_ident_continue(ch: str) -> bool:
    return _is_header_ascii_ident_start(ch) or ("0" <= ch <= "9") or ch == "'"


def _is_header_delim_boundary(src: str, pos: int) -> bool:
    n = len(src)
    if pos >= n:
        return True
    if _is_header_whitespace(src[pos]):
        return True
    if pos + 1 < n and ((src[pos] == "-" and src[pos + 1] == "-") or (src[pos] == "/" and src[pos + 1] == "-")):
        return True
    return False


def _scan_line_comment(src: str, i: int) -> int:
    nl = src.find("\n", i + 2)
    return len(src) if nl < 0 else nl + 1


def _scan_header_ident_component(src: str, pos: int) -> tuple[str, bool, int]:
    n = len(src)
    if pos < n and src[pos] == "«":
        end = src.find("»", pos + 1)
        if end < 0:
            raise LeanImportError("unterminated guillemet identifier in Lean header")
        if end == pos + 1:
            raise LeanImportError("empty guillemet identifier in Lean header")
        inner = src[pos + 1 : end]
        for ch in inner:
            if ch == ".":
                raise LeanImportError("dot inside guillemet identifier is not allowed in Lean header")
            if ch in ("/", "\\"):
                raise LeanImportError("path separator inside guillemet identifier is not allowed in Lean header")
            o = ord(ch)
            if o < 0x20 or o > 0x7E:
                raise LeanImportError("non-printable or non-ASCII character inside guillemet identifier in Lean header")
        return inner, True, end + 1
    if pos >= n or not _is_header_ascii_ident_start(src[pos]):
        raise LeanImportError("invalid identifier component in Lean header")
    cur = pos + 1
    while cur < n and _is_header_ascii_ident_continue(src[cur]):
        cur += 1
    return src[pos:cur], False, cur


def _next_header_token(src: str, pos: int) -> tuple[_HeaderToken, int]:
    n = len(src)
    while pos < n:
        ch = src[pos]
        if _is_header_whitespace(ch):
            pos += 1
            continue
        if pos + 1 < n and ch == "-" and src[pos + 1] == "-":
            pos = _scan_line_comment(src, pos)
            continue
        if pos + 1 < n and ch == "/" and src[pos + 1] == "-":
            if pos + 2 >= n:
                raise LeanImportError("unterminated block comment in Lean header")
            third = src[pos + 2]
            if third in ("-", "!"):
                i = pos + 3
                while i < n:
                    if i + 1 < n and src[i] == "/" and src[i + 1] == "-":
                        raise LeanImportError("nested block comment in Lean doc comment")
                    if i + 1 < n and src[i] == "-" and src[i + 1] == "/":
                        return _HeaderToken("doc", src[pos : i + 2]), i + 2
                    i += 1
                raise LeanImportError("unterminated doc comment in Lean header")
            if third == "/":
                raise LeanImportError("ambiguous block comment starting with /-/ in Lean header")
            i = pos + 2
            closed = False
            while i < n:
                if i + 1 < n and src[i] == "/" and src[i + 1] == "-":
                    raise LeanImportError("nested block comment in Lean header")
                if i + 1 < n and src[i] == "-" and src[i + 1] == "/":
                    pos = i + 2
                    closed = True
                    break
                i += 1
            if not closed:
                raise LeanImportError("unterminated block comment in Lean header")
            continue
        break

    if pos >= n:
        return _HeaderToken("eof"), pos

    ch = src[pos]
    if ch == "#":
        if pos + 1 >= n or not _is_header_ascii_ident_start(src[pos + 1]):
            raise LeanImportError("invalid hash command in Lean header")
        cur = pos + 2
        while cur < n and _is_header_ascii_ident_continue(src[cur]):
            cur += 1
        if cur < n and (ord(src[cur]) >= 128 or src[cur] in (".", "?", "!")):
            raise LeanImportError("unexpected character after hash command in Lean header")
        return _HeaderToken("hash", src[pos:cur], delim_ok=_is_header_delim_boundary(src, cur)), cur

    if _is_header_ascii_ident_start(ch) or ch == "«":
        comp, esc, cur = _scan_header_ident_component(src, pos)
        parts = [comp]
        any_esc = esc
        while cur < n and src[cur] == ".":
            if cur + 1 >= n:
                raise LeanImportError("trailing dot in Lean header identifier")
            next_comp, next_esc, cur = _scan_header_ident_component(src, cur + 1)
            parts.append(next_comp)
            any_esc = any_esc or next_esc
        if cur < n and (ord(src[cur]) >= 128 or src[cur] in ("?", "!")):
            raise LeanImportError("non-ASCII or unsupported character in Lean header identifier")
        return (
            _HeaderToken(
                "ident",
                ".".join(parts),
                tuple(parts),
                any_esc,
                _is_header_delim_boundary(src, cur),
            ),
            cur,
        )

    raise LeanImportError(f"unexpected token starting with {ch!r} in Lean header")


def _is_header_keyword(tok: _HeaderToken, want: str) -> bool:
    return tok.kind == "ident" and not tok.escaped and len(tok.parts) == 1 and tok.text == want and tok.delim_ok


def _is_post_header_keyword(tok: _HeaderToken) -> bool:
    return (
        tok.kind == "ident"
        and not tok.escaped
        and len(tok.parts) == 1
        and tok.text in LEAN_POST_HEADER_COMMAND_HEADS
    )


def lean_imports(src: str) -> list[str]:
    """Parse only the fail-closed safe subset of Lean 4 module headers (ADR 0049 Decision 3)."""
    buf: list[_HeaderToken] = []
    pos = 0
    idx = 0

    def peek(offset: int) -> _HeaderToken:
        nonlocal pos
        target = idx + offset
        while len(buf) <= target:
            tok, pos = _next_header_token(src, pos)
            buf.append(tok)
            if tok.kind == "eof":
                break
        if target >= len(buf):
            return _HeaderToken("eof")
        return buf[target]

    has_module = False
    tok = peek(0)
    if _is_header_keyword(tok, "module"):
        has_module = True
        idx += 1
        tok = peek(0)
    if _is_header_keyword(tok, "prelude"):
        idx += 1

    imports: list[str] = []
    while True:
        tok0 = peek(0)
        if tok0.kind in ("eof", "doc"):
            break
        is_public = False
        is_meta = False
        j = 0
        if _is_header_keyword(tok0, "public"):
            is_public = True
            j += 1
        tok_j = peek(j)
        if _is_header_keyword(tok_j, "meta"):
            is_meta = True
            j += 1
            tok_j = peek(j)
        if _is_header_keyword(tok_j, "import"):
            if (is_public or is_meta) and not has_module:
                raise LeanImportError("public/meta import requires 'module' header")
            idx += j + 1
            next_tok = peek(0)
            if _is_header_keyword(next_tok, "all"):
                if not has_module:
                    raise LeanImportError("'import all' requires 'module' header")
                idx += 1
                next_tok = peek(0)
            if next_tok.kind != "ident":
                raise LeanImportError("import directive has no module name")
            if not next_tok.delim_ok:
                raise LeanImportError(f"unexpected trailing character after import module {next_tok.text!r}")
            if not next_tok.escaped and len(next_tok.parts) == 1 and next_tok.text in LEAN_HEADER_RESERVED_WORDS:
                raise LeanImportError(f"import directive has no module name (got keyword {next_tok.text!r})")
            imports.append(next_tok.text)
            idx += 1
            continue
        break

    while peek(0).kind == "doc":
        idx += 1

    after_tok = peek(0)
    if after_tok.kind == "eof":
        return imports
    if after_tok.kind == "hash":
        if after_tok.text in LEAN_POST_HEADER_HASH_COMMANDS:
            return imports
        raise LeanImportError(f"unrecognized post-header command {after_tok.text!r}")
    if after_tok.kind == "ident":
        if _is_post_header_keyword(after_tok):
            return imports
        if has_module and (_is_header_keyword(after_tok, "public") or _is_header_keyword(after_tok, "meta")):
            mod_word = after_tok.text
            idx += 1
            next_tok = peek(0)
            if mod_word == "public" and _is_header_keyword(next_tok, "meta"):
                idx += 1
                next_tok = peek(0)
            if _is_post_header_keyword(next_tok):
                return imports
            raise LeanImportError(f"unexpected token {next_tok.text!r} after {mod_word!r} in Lean header")
    raise LeanImportError(f"unexpected token {after_tok.text!r} after Lean header")


def _strip_toml_comment(line: str) -> str:
    in_sq = False
    in_dq = False
    escaped = False
    for idx, ch in enumerate(line):
        if in_dq:
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == '"':
                in_dq = False
        elif in_sq:
            if ch == "'":
                in_sq = False
        else:
            if ch == '"':
                in_dq = True
            elif ch == "'":
                in_sq = True
            elif ch == "#":
                return line[:idx]
    return line


def _unquote_toml_string(raw: str) -> str:
    val = raw.strip()
    if len(val) >= 2 and val[0] == '"' and val[-1] == '"':
        return val[1:-1]
    if len(val) >= 2 and val[0] == "'" and val[-1] == "'":
        return val[1:-1]
    return val


def _parse_lakefile_toml(path: Path) -> tuple[frozenset[str], frozenset[str]]:
    """Return (lowercased require names, lean_lib names) from spec/lakefile.toml."""
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        raise LeanImportError(f"cannot read {path.name}: {exc}") from exc
    requires: set[str] = set()
    lean_libs: set[str] = set()
    section = ""
    for raw_line in text.splitlines():
        line = _strip_toml_comment(raw_line).strip()
        if not line:
            continue
        if line.startswith("[[") and line.endswith("]]"):
            section = line[2:-2].strip()
            continue
        if line.startswith("[") and line.endswith("]"):
            section = line[1:-1].strip()
            continue
        if "=" not in line:
            continue
        key, val = line.split("=", 1)
        if key.strip() == "name":
            name = _unquote_toml_string(val)
            if not name:
                continue
            if section == "require":
                requires.add(name.lower())
            elif section == "lean_lib":
                lean_libs.add(name)
    return frozenset(requires), frozenset(lean_libs)


def _validate_module_name(mod: str) -> list[str]:
    if not mod:
        raise LeanImportError("empty module name")
    parts = mod.split(".")
    for seg in parts:
        if not seg or seg in (".", "..") or "/" in seg or "\\" in seg or "\x00" in seg:
            raise LeanImportError(f"invalid module name {mod!r}")
    return parts


def _is_module_or_child(mod: str, prefix: str) -> bool:
    return bool(prefix) and (mod == prefix or mod.startswith(prefix + "."))


def has_spec_project(repo_root: Path) -> bool:
    return any(os.path.lexists(repo_root.joinpath(*marker)) for marker in SPEC_PROJECT_MARKERS)


def find_active_spec_root(start: Path | None = None) -> Path:
    cur = (start if start is not None else Path.cwd()).resolve()
    for candidate in (cur, *cur.parents):
        if has_spec_project(candidate):
            return candidate
    for root in _discover_repo_roots():
        if has_spec_project(root):
            return root
    return FALLBACK_REPO_ROOT


def protected_model_closure(repo_root: Path) -> tuple[frozenset[str], str | None]:
    """Compute the transitive local Lean model closure imported by challenge_module.

    Returns (frozenset of repo-relative POSIX paths, None) on success, or
    (frozenset(), error_message) on any read/parse/boundary failure (fail-closed).
    """
    spec_dir = repo_root / "spec"
    challenge_module = "Nayutar.Statements"
    solution_module = "Nayutar.Proofs"

    comparator_path = spec_dir / "comparator.json"
    if os.path.lexists(comparator_path):
        try:
            cfg = json.loads(comparator_path.read_text(encoding="utf-8"))
        except (OSError, ValueError, UnicodeDecodeError) as exc:
            return frozenset(), f"cannot parse spec/comparator.json: {exc}"
        if not isinstance(cfg, dict):
            return frozenset(), "spec/comparator.json must be a JSON object"
        cm = cfg.get("challenge_module")
        sm = cfg.get("solution_module")
        if isinstance(cm, str) and cm:
            challenge_module = cm
        else:
            return frozenset(), "spec/comparator.json challenge_module must be set"
        if isinstance(sm, str) and sm:
            solution_module = sm

    requires: frozenset[str] = frozenset()
    lean_libs: frozenset[str] = frozenset()
    lakefile_toml = spec_dir / "lakefile.toml"
    if os.path.lexists(lakefile_toml):
        try:
            requires, lean_libs = _parse_lakefile_toml(lakefile_toml)
        except LeanImportError as exc:
            return frozenset(), str(exc)

    try:
        challenge_parts = _validate_module_name(challenge_module)
    except LeanImportError as exc:
        return frozenset(), str(exc)

    local_roots = {challenge_parts[0], *lean_libs}
    forbidden_prefixes = ("Nayutar.Proofs", "Nayutar.Drt", solution_module)

    models: set[str] = set()
    visited: set[str] = set()

    def walk(mod: str, importer: str | None) -> None:
        if mod in visited:
            return
        visited.add(mod)
        parts = _validate_module_name(mod)
        for forbidden in forbidden_prefixes:
            if _is_module_or_child(mod, forbidden):
                via = f" (imported by {importer})" if importer else ""
                raise LeanImportError(f"boundary violation: {mod}{via} must not be imported by {challenge_module}")
        rel_posix = "spec/" + "/".join(parts) + ".lean"
        file_path = spec_dir.joinpath(*parts[:-1], parts[-1] + ".lean")
        try:
            text = file_path.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as exc:
            raise LeanImportError(f"missing or unreadable local module {mod} ({rel_posix}): {exc}") from exc

        if not _is_module_or_child(mod, challenge_module):
            models.add(rel_posix)

        for imp in lean_imports(text):
            imp_parts = _validate_module_name(imp)
            imp_root = imp_parts[0]
            if imp_root in local_roots:
                walk(imp, mod)
            elif imp_root in LEAN_STDLIB_ROOTS or imp_root.lower() in requires:
                continue
            else:
                raise LeanImportError(
                    f"unknown external import {imp!r} in {rel_posix} "
                    "(not a local module, Lean stdlib, or [[require]] in spec/lakefile.toml)"
                )

    try:
        walk(challenge_module, None)
    except LeanImportError as exc:
        return frozenset(), str(exc)

    return frozenset(models), None


def _is_proof_or_drt_rel(rel_posix: str) -> bool:
    return rel_posix in ("spec/Nayutar/Proofs.lean", "spec/Nayutar/Drt.lean") or rel_posix.startswith(
        ("spec/Nayutar/Proofs/", "spec/Nayutar/Drt/")
    )


def _extract_spec_nayutar_rel(parts: tuple[str, ...]) -> tuple[Path, str] | None:
    match_idx = -1
    for i in range(len(parts) - 2):
        if parts[i] == "spec" and parts[i + 1] == "Nayutar":
            match_idx = i
    if match_idx < 0:
        return None
    repo_root = Path(*parts[:match_idx]) if match_idx > 0 else Path("/")
    rel_posix = "/".join(parts[match_idx:])
    return repo_root, rel_posix


def _cached_closure(
    repo_root: Path,
    cache: dict[Path, tuple[frozenset[str], str | None]] | None,
) -> tuple[frozenset[str], str | None]:
    if cache is not None and repo_root in cache:
        return cache[repo_root]
    result = protected_model_closure(repo_root)
    if cache is not None:
        cache[repo_root] = result
    return result


def _check_dynamic_model_path(
    cand: Path,
    repo_roots: tuple[Path, ...],
    raw_path: str,
    cache: dict[Path, tuple[frozenset[str], str | None]] | None = None,
) -> str | None:
    extracted = _extract_spec_nayutar_rel(cand.parts)
    if extracted is None:
        return None
    cand_repo_root, rel_posix = extracted
    if not rel_posix.endswith(".lean") or _is_proof_or_drt_rel(rel_posix):
        return None

    spec_root: Path | None = None
    if has_spec_project(cand_repo_root):
        spec_root = cand_repo_root
    else:
        for root in repo_roots:
            if has_spec_project(root):
                spec_root = root
                break
    if spec_root is None:
        return (
            f"Blocked edit to {raw_path}: could not locate spec/Nayutar/Statements.lean to verify "
            "the protected model closure, so editing spec/Nayutar/*.lean (outside Proofs/ and Drt/) "
            "fails closed; model definitions determine what the protected theorem statements mean, "
            "so changing them belongs to the user."
        )

    models, err = _cached_closure(spec_root, cache)
    if err is not None:
        return (
            f"Blocked edit to {raw_path}: failed to compute protected model closure from "
            f"spec/Nayutar/Statements.lean ({err}), so editing spec/Nayutar/*.lean (outside Proofs/ and Drt/) "
            "fails closed; model definitions determine what the protected theorem statements mean, "
            "so changing them belongs to the user."
        )

    if rel_posix in models:
        return (
            f"Blocked edit to {raw_path}: {rel_posix} is transitively imported by "
            "spec/Nayutar/Statements.lean; its definitions determine what the protected theorem statements mean, "
            "so changing it belongs to the user. "
            "Write proofs under spec/Nayutar/Proofs/ instead, and ask the user to change the model."
        )
    return None


def match_dynamic_model_token(
    norm_stripped: str,
    cwd_in_spec: bool,
    cwd_in_nayutar: bool,
    models: frozenset[str],
    err: str | None,
) -> str | None:
    """Match a shell token (including tokens containing $VAR) against dynamic closure M."""
    if err is not None:
        m = re.search(r"(?:^|/)(?:spec/)?Nayutar/(.+\.lean)$", norm_stripped)
        if m is not None:
            sub = m.group(1)
            rel = f"spec/Nayutar/{sub}"
            if not _is_proof_or_drt_rel(rel):
                return f"{rel} (fail-closed: {err})"
        if cwd_in_nayutar:
            if norm_stripped == ".":
                return f"spec/Nayutar (fail-closed: {err})"
            if norm_stripped.endswith(".lean"):
                rel = f"spec/Nayutar/{norm_stripped}"
                if not _is_proof_or_drt_rel(rel):
                    return f"{rel} (fail-closed: {err})"
        return None

    for rel in sorted(models):
        without_spec = rel[len("spec/") :] if rel.startswith("spec/") else rel
        without_nayutar = rel[len("spec/Nayutar/") :] if rel.startswith("spec/Nayutar/") else ""
        if norm_stripped == rel or norm_stripped.endswith("/" + rel):
            return rel
        if norm_stripped == without_spec or norm_stripped.endswith("/" + without_spec):
            return rel
        if cwd_in_spec and norm_stripped == without_spec:
            return rel
        if cwd_in_nayutar and without_nayutar:
            if norm_stripped == without_nayutar or norm_stripped.endswith("/" + without_nayutar):
                return rel
            if norm_stripped == ".":
                return rel
        if norm_stripped in ("spec/Nayutar", "spec") or norm_stripped.endswith("/spec/Nayutar"):
            return rel
        if cwd_in_spec and norm_stripped == "Nayutar":
            return rel
        if rel.startswith(norm_stripped + "/") and (
            norm_stripped.startswith("spec/Nayutar/") or norm_stripped == "spec/Nayutar"
        ):
            return rel
    return None


def text_mentions_dynamic_model(
    text: str,
    models: frozenset[str],
    err: str | None,
    cwd_in_nayutar: bool = False,
) -> str | None:
    """Detect references to any dynamically protected model in inline scripts or heredocs."""
    if err is not None:
        for m in re.finditer(
            r"(?:^|[\s'\"/(,=])(?:spec/)?Nayutar/([^\s'\"\\);|&>,\]]+\.lean)(?:$|[\s'\"\);|&>,\]}])",
            text,
            re.ASCII,
        ):
            rel = f"spec/Nayutar/{m.group(1)}"
            if not _is_proof_or_drt_rel(rel):
                return f"{rel} (fail-closed: {err})"
        if cwd_in_nayutar:
            for m in re.finditer(
                r"(?:^|[\s'\"/(,=])([^\s'\"/\\);|&>,\]]+\.lean)(?:$|[\s'\"\);|&>,\]}])",
                text,
                re.ASCII,
            ):
                rel = f"spec/Nayutar/{m.group(1)}"
                if not _is_proof_or_drt_rel(rel):
                    return f"{rel} (fail-closed: {err})"
        return None

    for rel in sorted(models):
        without_spec = rel[len("spec/") :] if rel.startswith("spec/") else rel
        pat = rf"(?:^|[\s'\"/(,=])(?:spec/)?{re.escape(without_spec)}(?:$|[\s'\"\);|&>,\]}}])"
        if re.search(pat, text, re.ASCII):
            return rel
        if cwd_in_nayutar and rel.startswith("spec/Nayutar/"):
            without_nayutar = rel[len("spec/Nayutar/") :]
            pat_local = rf"(?:^|[\s'\"/(,=]){re.escape(without_nayutar)}(?:$|[\s'\"\);|&>,\]}}])"
            if re.search(pat_local, text, re.ASCII):
                return rel
    return None


def _is_allowed_repo_yaml(rel_posix: str) -> bool:
    if rel_posix == "docdag.yaml":
        return True
    rel = PurePosixPath(rel_posix)
    if rel_posix == ".github/dependabot.yml":
        return True
    return rel.parent == PurePosixPath(".github/workflows") and rel.suffix.lower() in YAML_SUFFIXES


def _check_name_and_dirs(parts: tuple[str, ...], raw_path: str) -> str | None:
    name = parts[-1] if parts else ""

    if _is_protected_env_name(name):
        return (
            f"Blocked edit to {raw_path}: environment files matching .env are protected "
            "unless they end in .example, .template, or .sample. "
            "Edit a tracked template instead, or ask the user to change the real file."
        )

    if name.endswith(KEY_SUFFIXES):
        return (
            f"Blocked edit to {raw_path}: private key and certificate files (*.key, *.pem) "
            "must not be modified directly. "
            "Keys and certificates are issued by tooling, not written by agents; "
            "ask the user if one has to change."
        )

    if name == ".git":
        return (
            f"Blocked edit to {raw_path}: '.git' metadata is protected. "
            "Use git commands instead of editing .git internals directly."
        )

    for seg in parts[:-1]:
        if seg in PROTECTED_DIRS:
            if seg == "secrets":
                next_step = "Secret files are written by the host operator; ask the user to change them."
            else:
                next_step = "Use git commands instead of editing .git internals directly."
            return (
                f"Blocked edit to {raw_path}: files inside a '{seg}' directory are protected. "
                f"{next_step}"
            )

    return None


def check_target_path(
    raw_path: str,
    trust_boundary: list[Path],
    repo_roots: tuple[Path, ...] | None = None,
) -> str | None:
    """Return a 1-2 sentence block message if raw_path is protected, else None."""
    p = Path(os.path.normpath(raw_path))
    if (msg := _check_name_and_dirs(p.parts, raw_path)) is not None:
        return msg

    lexical_target = _lexical_abs_strict(raw_path)
    if lexical_target is None:
        return f"Blocked edit to {raw_path}: target path could not be safely resolved."
    try:
        target = lexical_target.resolve()
    except (OSError, RuntimeError):
        return f"Blocked edit to {raw_path}: target path could not be safely resolved."

    if (msg := _check_name_and_dirs(target.parts, raw_path)) is not None:
        return msg

    if _is_model_or_build_path(lexical_target.parts) or _is_model_or_build_path(target.parts):
        return (
            f"Blocked edit to {raw_path}: the model that the Lean theorem statements import "
            "(spec/Nayutar/Fixture/ and spec/Nayutar/Fixture.lean) and the Lean build configuration "
            "(spec/lakefile.toml, spec/lakefile.lean, spec/lake-manifest.json, spec/lean-toolchain) "
            "determine what the protected theorem statements mean, "
            "so changing them is a change to the statements and belongs to the user. "
            "Write proofs under spec/Nayutar/Proofs/ instead, and ask the user to change the model or the build."
        )

    if _is_protected_statement_path(lexical_target.parts) or _is_protected_statement_path(target.parts):
        return (
            f"Blocked edit to {raw_path}: Lean theorem statements and the comparator configuration "
            "are owned by the user. "
            "Write proofs under spec/Nayutar/Proofs/ instead, and ask the user to change a statement."
        )

    roots = repo_roots if repo_roots is not None else _discover_repo_roots()
    closure_cache: dict[Path, tuple[frozenset[str], str | None]] = {}
    for candidate in (lexical_target, target):
        if (msg := _check_dynamic_model_path(candidate, roots, raw_path, closure_cache)) is not None:
            return msg

    for root in trust_boundary:
        if _inside(lexical_target, root) or _inside(target, root):
            return (
                f"Blocked edit to {raw_path}: it lies inside the kisage trust boundary ({root}). "
                "Change the declaration in config/dev.lkal and reconcile with kisage_plan and "
                "kisage_apply; drift and ownership conflicts go to the user."
            )

    for root in roots:
        for candidate in (lexical_target, target):
            if candidate != root and _inside(candidate, root):
                rel_posix = candidate.relative_to(root).as_posix()
                if is_protected_trust_root_rel(rel_posix):
                    return (
                        f"Blocked edit to {raw_path}: {rel_posix} is part of the user-owned agent harness, "
                        "hook wiring, CI workflow, or theorem-guard trust root. "
                        "Ask the user to apply changes to this file instead of editing it directly."
                    )

    for root in roots:
        for candidate in (lexical_target, target):
            if candidate != root and _inside(candidate, root) and candidate.suffix.lower() in YAML_SUFFIXES:
                rel_posix = candidate.relative_to(root).as_posix()
                if not _is_allowed_repo_yaml(rel_posix):
                    return (
                        f"Blocked edit to {raw_path}: human-written configuration and declarations in this "
                        "repository must be written in LKAL (.lkal), not YAML. "
                        "Only docdag.yaml, .github/dependabot.yml and .github/workflows/*.{yml,yaml} are permitted YAML files."
                    )

    return None


def main() -> int:
    payload = read_hook_stdin_or_exit()
    if payload is None:
        return 0

    boundary = kisage_trust_boundary()
    roots = _discover_repo_roots()
    violations = [
        msg for path in payload.paths if (msg := check_target_path(path, boundary, roots)) is not None
    ]
    if violations:
        print("\n".join(violations), file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
