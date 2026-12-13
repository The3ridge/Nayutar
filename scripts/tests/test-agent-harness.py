#!/usr/bin/env python3
"""Tests for scripts/agent-harness/ guards, post-edit checks, and self-check.

Run:
    python3 scripts/tests/test-agent-harness.py
"""

from __future__ import annotations

import json
import os
import pathlib
import shutil
import stat
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[2]
HARNESS_DIR = ROOT / "scripts" / "agent-harness"
PROTECTED_SCRIPT = HARNESS_DIR / "guard_protected_paths.py"
PUSH_SCRIPT = HARNESS_DIR / "guard_push_commands.py"
POST_EDIT_SCRIPT = HARNESS_DIR / "post_edit_checks.py"
SELFCHECK_SCRIPT = HARNESS_DIR / "harness_selfcheck.py"

if str(HARNESS_DIR) not in sys.path:
    sys.path.insert(0, str(HARNESS_DIR))

import guard_protected_paths as gpp  # noqa: E402
import guard_push_commands as gpc  # noqa: E402
import harness_selfcheck as selfcheck  # noqa: E402
from hook_payload import HookPayloadError, parse_hook_stdin  # noqa: E402

BYPASS_CORPUS_PATH = ROOT / "internal" / "agentharness" / "policy" / "testdata" / "shell_guard_bypass_corpus.json"

FIXED_INDIVIDUAL_MODEL_DENIES: frozenset[str] = frozenset(
    {
        "spec/Nayutar/Statements.lean",
        "spec/Nayutar/Fixture.lean",
    }
)

PASS = 0
FAIL = 0


def check(name: str, condition: bool, detail: str = "") -> None:
    global PASS, FAIL
    if condition:
        print(f"  PASS  {name}")
        PASS += 1
    else:
        suffix = f" ({detail})" if detail else ""
        print(f"  FAIL  {name}{suffix}")
        FAIL += 1


def run_script(
    script: pathlib.Path,
    stdin_text: str = "",
    *,
    args: list[str] | None = None,
    env: dict[str, str] | None = None,
    cwd: pathlib.Path | None = None,
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, str(script), *(args or [])],
        input=stdin_text,
        capture_output=True,
        text=True,
        env={**os.environ, **(env or {})},
        cwd=cwd,
        check=False,
    )


def claude_edit(tool: str, path: str, event: str = "PreToolUse") -> str:
    field = "notebook_path" if tool == "NotebookEdit" else "file_path"
    return json.dumps({"hook_event_name": event, "tool_name": tool, "tool_input": {field: path}})


def claude_multiedit(
    file_path: str | None,
    edits: list[dict[str, str]],
    event: str = "PreToolUse",
) -> str:
    tool_input: dict[str, object] = {"edits": edits}
    if file_path is not None:
        tool_input["file_path"] = file_path
    return json.dumps({"hook_event_name": event, "tool_name": "MultiEdit", "tool_input": tool_input})


def codex_patch(*paths: str) -> str:
    body = ["*** Begin Patch"]
    for p in paths:
        body += [f"*** Update File: {p}", "@@", "+x"]
    body.append("*** End Patch")
    return json.dumps({"tool_name": "apply_patch", "tool_input": {"command": "\n".join(body)}})


def codex_add_patch(*paths: str) -> str:
    body = ["*** Begin Patch"]
    for p in paths:
        body += [f"*** Add File: {p}", "+x"]
    body.append("*** End Patch")
    return json.dumps({"tool_name": "apply_patch", "tool_input": {"command": "\n".join(body)}})


def shell(command: str | list[str], tool: str = "Bash") -> str:
    return json.dumps({"tool_name": tool, "tool_input": {"command": command}})


def decision(res: subprocess.CompletedProcess[str]) -> str | None:
    if not res.stdout.strip():
        return None
    return json.loads(res.stdout)["hookSpecificOutput"]["permissionDecision"]


def decision_reason(res: subprocess.CompletedProcess[str]) -> str:
    if not res.stdout.strip():
        return ""
    return json.loads(res.stdout)["hookSpecificOutput"].get("permissionDecisionReason", "")


def test_hook_payload() -> None:
    print("hook_payload.py")
    parsed = parse_hook_stdin(
        claude_multiedit(
            "config/dev.lkal",
            [
                {"old_string": "a", "new_string": "alpha"},
                {"old_string": "b", "new_string": "beta"},
            ],
        )
    )
    check(
        "MultiEdit extracts top-level file_path and concatenates new_string",
        parsed is not None
        and parsed.paths == ("config/dev.lkal",)
        and parsed.added_text == {"config/dev.lkal": "alpha\nbeta"},
    )

    nested = parse_hook_stdin(
        claude_multiedit(
            None,
            [
                {"file_path": "a.lkal", "new_string": "one"},
                {"file_path": "b.lkal", "new_string": "two"},
                {"file_path": "a.lkal", "new_string": "three"},
            ],
        )
    )
    check(
        "MultiEdit supports nested edits carrying file_path",
        nested is not None
        and nested.paths == ("a.lkal", "b.lkal")
        and nested.added_text == {"a.lkal": "one\nthree", "b.lkal": "two"},
    )

    raised = False
    try:
        parse_hook_stdin(claude_multiedit(None, [{"old_string": "x", "new_string": "y"}]))
    except HookPayloadError:
        raised = True
    check("MultiEdit without any target path raises HookPayloadError", raised)


def test_protected_paths(tmp: pathlib.Path) -> None:
    print("guard_protected_paths.py")
    host = tmp / "kisage" / "host.json"
    store = tmp / "state" / "store"
    managed = tmp / "managed"
    host.parent.mkdir(parents=True)
    host.write_text(
        json.dumps(
            {
                "storeDirectory": str(store),
                "lockDirectory": str(tmp / "state" / "locks"),
                "resources": [{"managementRoot": str(managed), "targetPath": str(managed / "dev.lkal")}],
            }
        ),
        encoding="utf-8",
    )
    env = {"KISAGE_HOST_CONFIG": str(host)}

    def blocked(
        payload: str,
        run_env: dict[str, str] = env,
        cwd: pathlib.Path | None = None,
    ) -> tuple[bool, str]:
        res = run_script(PROTECTED_SCRIPT, payload, env=run_env, cwd=cwd)
        return res.returncode == 2, res.stderr

    cases_blocked = {
        "dotenv": claude_edit("Write", str(ROOT / ".env")),
        "dotenv with suffix": claude_edit("Edit", str(ROOT / ".env.local")),
        "private key": claude_edit("Write", str(ROOT / "tls" / "server.key")),
        "certificate": claude_edit("Write", str(ROOT / "tls" / "ca.pem")),
        "secrets dir": claude_edit("Write", str(ROOT / "secrets" / "token")),
        "git internals": claude_edit("Edit", str(ROOT / ".git" / "config")),
        "notebook in .git": claude_edit("NotebookEdit", str(ROOT / ".git" / "x.ipynb")),
        "kisage host config": claude_edit("Edit", str(host)),
        "kisage store": claude_edit("Write", str(store / "nayutar" / "rev")),
        "kisage locks": claude_edit("Write", str(tmp / "state" / "locks" / "a.lock")),
        "kisage managed target": claude_edit("Edit", str(managed / "dev.lkal")),
        "path that resolves into the store": claude_edit("Write", str(store / ".." / "store" / "x")),
        "codex patch touching one protected path": codex_patch("config/dev.lkal", str(host)),
    }
    for name, payload in cases_blocked.items():
        ok, stderr = blocked(payload)
        check(f"blocks {name}", ok, stderr.strip())

    _, stderr = blocked(claude_edit("Edit", str(managed / "dev.lkal")))
    check("kisage block names the declaration file", "config/dev.lkal" in stderr, stderr.strip())

    theorem_blocked = {
        "comparator config": claude_edit("Edit", "spec/comparator.json"),
        "statements root": claude_edit("Edit", "spec/Nayutar/Statements.lean"),
        "statements file": claude_edit("Edit", "spec/Nayutar/Statements/Register.lean"),
        "nested statements file": claude_edit("Edit", "spec/Nayutar/Statements/Store/Watch.lean"),
        "absolute statements file": claude_edit("Edit", str(tmp / "spec" / "Nayutar" / "Statements" / "Register.lean")),
        "worktree statements file": claude_edit("Edit", "/x/.claude/worktrees/w/spec/Nayutar/Statements/Register.lean"),
        "fixture file": claude_edit("Edit", "spec/Nayutar/Fixture/Register.lean"),
        "nested fixture file": claude_edit("Write", "spec/Nayutar/Fixture/Deep/Model.lean"),
        "fixture root": claude_edit("Edit", "spec/Nayutar/Fixture.lean"),
        "lakefile": claude_edit("Edit", "spec/lakefile.toml"),
        "new lakefile.lean": claude_edit("Write", "spec/lakefile.lean"),
        "lake manifest": claude_edit("Edit", "spec/lake-manifest.json"),
        "lean toolchain": claude_edit("Write", "spec/lean-toolchain"),
        "absolute fixture file": claude_edit("Edit", str(tmp / "spec" / "Nayutar" / "Fixture" / "Register.lean")),
        "absolute fixture root": claude_edit("Edit", str(tmp / "spec" / "Nayutar" / "Fixture.lean")),
        "absolute lakefile": claude_edit("Edit", str(tmp / "spec" / "lakefile.toml")),
        "absolute new lakefile.lean": claude_edit("Write", str(tmp / "spec" / "lakefile.lean")),
        "absolute lake manifest": claude_edit("Edit", str(tmp / "spec" / "lake-manifest.json")),
        "absolute lean toolchain": claude_edit("Edit", str(tmp / "spec" / "lean-toolchain")),
        "worktree fixture file": claude_edit("Edit", "/x/.claude/worktrees/w/spec/Nayutar/Fixture/Register.lean"),
        "worktree fixture root": claude_edit("Edit", "/x/.claude/worktrees/w/spec/Nayutar/Fixture.lean"),
        "worktree lakefile": claude_edit("Edit", "/x/.claude/worktrees/w/spec/lakefile.toml"),
        "worktree new lakefile.lean": claude_edit("Write", "/x/.claude/worktrees/w/spec/lakefile.lean"),
        "worktree lake manifest": claude_edit("Edit", "/x/.claude/worktrees/w/spec/lake-manifest.json"),
        "worktree lean toolchain": claude_edit("Edit", "/x/.claude/worktrees/w/spec/lean-toolchain"),
        "fixture file via ..": claude_edit("Edit", "spec/Nayutar/Proofs/../Fixture/Register.lean"),
        "lakefile via ..": claude_edit("Edit", "spec/Nayutar/../lakefile.toml"),
        "lakefile.lean via ..": claude_edit("Write", "spec/Nayutar/../lakefile.lean"),
        "notebook edit of the fixture": claude_edit("NotebookEdit", "spec/Nayutar/Fixture/Register.lean"),
    }
    for name, payload in theorem_blocked.items():
        ok, stderr = blocked(payload)
        check(f"blocks {name} with theorem statements message", ok and "theorem statements" in stderr, stderr.strip())

    repo = tmp / "repo"
    spec = repo / "spec"
    fixture = spec / "Nayutar" / "Fixture"
    other = repo / "other"
    fixture.mkdir(parents=True)
    (spec / "Nayutar" / "Statements").mkdir(parents=True)
    other.mkdir(parents=True)

    relative_theorem_blocked = [
        ("statements root from spec", claude_edit("Edit", "Nayutar/Statements.lean"), spec),
        ("comparator config from spec", claude_edit("Edit", "comparator.json"), spec),
        ("statements file via .. from fixture", claude_edit("Edit", "../Statements/Register.lean"), fixture),
        ("codex patch statements root from spec", codex_patch("Nayutar/Statements.lean"), spec),
        ("fixture file from spec", claude_edit("Edit", "Nayutar/Fixture/Register.lean"), spec),
        ("fixture root from spec", claude_edit("Edit", "Nayutar/Fixture.lean"), spec),
        ("lakefile from spec", claude_edit("Edit", "lakefile.toml"), spec),
        ("new lakefile.lean from spec", claude_edit("Write", "lakefile.lean"), spec),
        ("new lakefile.lean via .. from fixture", claude_edit("Write", "../../lakefile.lean"), fixture),
        ("codex add file lakefile.lean from spec", codex_add_patch("lakefile.lean"), spec),
        ("lake manifest from spec", claude_edit("Edit", "lake-manifest.json"), spec),
        ("lean toolchain from spec", claude_edit("Edit", "lean-toolchain"), spec),
        ("fixture file via .. from statements", claude_edit("Edit", "../Fixture/Register.lean"), spec / "Nayutar" / "Statements"),
        ("fixture root via .. from fixture", claude_edit("Edit", "../Fixture.lean"), fixture),
        ("lakefile via .. from fixture", claude_edit("Edit", "../../lakefile.toml"), fixture),
        ("fixture file from fixture", claude_edit("Edit", "Register.lean"), fixture),
        ("codex patch fixture file from spec", codex_patch("Nayutar/Fixture/Register.lean"), spec),
        ("codex patch lakefile from spec", codex_patch("lakefile.toml"), spec),
    ]
    for name, payload, cwd in relative_theorem_blocked:
        ok, stderr = blocked(payload, cwd=cwd)
        check(f"blocks {name} with theorem statements message", ok and "theorem statements" in stderr, stderr.strip())

    sym_dir = tmp / "symlinks"
    sym_dir.mkdir(parents=True)
    (sym_dir / "to_env.txt").symlink_to(tmp / "real_target" / ".env")
    (sym_dir / "to_env_local.txt").symlink_to(tmp / "real_target" / ".env.production")
    (sym_dir / "to_key.txt").symlink_to(tmp / "real_target" / "server.key")
    (sym_dir / "to_secret.txt").symlink_to(tmp / "real_target" / "secrets" / "api_token")
    (sym_dir / "to_git_cfg.txt").symlink_to(tmp / "real_target" / ".git" / "config")
    (sym_dir / "to_stmt.txt").symlink_to(ROOT / "spec" / "Nayutar" / "Statements" / "Register.lean")
    (sym_dir / "to_comp.txt").symlink_to(ROOT / "spec" / "comparator.json")
    (sym_dir / "stmt_dir").symlink_to(ROOT / "spec" / "Nayutar" / "Statements")
    (sym_dir / "to_fixture.txt").symlink_to(ROOT / "spec" / "Nayutar" / "Fixture" / "Register.lean")
    (sym_dir / "to_fixture_root.txt").symlink_to(ROOT / "spec" / "Nayutar" / "Fixture.lean")
    (sym_dir / "to_lakefile.txt").symlink_to(ROOT / "spec" / "lakefile.toml")
    (sym_dir / "to_lakefile_lean.txt").symlink_to(ROOT / "spec" / "lakefile.lean")
    (sym_dir / "to_manifest.txt").symlink_to(ROOT / "spec" / "lake-manifest.json")
    (sym_dir / "to_toolchain.txt").symlink_to(ROOT / "spec" / "lean-toolchain")
    (sym_dir / "fixture_dir").symlink_to(ROOT / "spec" / "Nayutar" / "Fixture")
    (sym_dir / "to_harness_go.txt").symlink_to(ROOT / "internal" / "agentharness" / "policy" / "paths.go")
    (sym_dir / "to_harness_manifest.txt").symlink_to(ROOT / "scripts" / "agent-harness" / "sources.sha256")
    (sym_dir / "to_claude_settings.txt").symlink_to(ROOT / ".claude" / "settings.json")
    (sym_dir / "to_codex_hooks.txt").symlink_to(ROOT / ".codex" / "hooks.json")
    (sym_dir / "to_agents_hooks.txt").symlink_to(ROOT / ".agents" / "hooks.json")
    (sym_dir / "to_ci_yml.txt").symlink_to(ROOT / ".github" / "workflows" / "ci.yml")
    (sym_dir / "github_dir").symlink_to(ROOT / ".github")
    (sym_dir / "to_theoremguard.txt").symlink_to(ROOT / "core" / "theoremguard.go")
    (sym_dir / "check_theorems_dir").symlink_to(ROOT / "cmd" / "check-protected-theorems")

    symlink_blocked = {
        "symlink to .env": claude_edit("Edit", str(sym_dir / "to_env.txt")),
        "symlink to .env.production": claude_edit("Write", str(sym_dir / "to_env_local.txt")),
        "symlink to private key": claude_edit("Edit", str(sym_dir / "to_key.txt")),
        "symlink to secrets file": claude_edit("Write", str(sym_dir / "to_secret.txt")),
        "symlink to .git/config": claude_edit("Edit", str(sym_dir / "to_git_cfg.txt")),
        "symlink to statements file": claude_edit("Edit", str(sym_dir / "to_stmt.txt")),
        "symlink to comparator.json": claude_edit("Edit", str(sym_dir / "to_comp.txt")),
        "file through symlinked Statements dir": claude_edit("Edit", str(sym_dir / "stmt_dir" / "Register.lean")),
        "symlink to fixture file": claude_edit("Edit", str(sym_dir / "to_fixture.txt")),
        "symlink to fixture root": claude_edit("Edit", str(sym_dir / "to_fixture_root.txt")),
        "symlink to lakefile": claude_edit("Edit", str(sym_dir / "to_lakefile.txt")),
        "symlink to lakefile.lean": claude_edit("Write", str(sym_dir / "to_lakefile_lean.txt")),
        "symlink to lake manifest": claude_edit("Edit", str(sym_dir / "to_manifest.txt")),
        "symlink to lean toolchain": claude_edit("Edit", str(sym_dir / "to_toolchain.txt")),
        "file through symlinked Fixture dir": claude_edit("Edit", str(sym_dir / "fixture_dir" / "Register.lean")),
        "symlink to internal/agentharness file": claude_edit("Edit", str(sym_dir / "to_harness_go.txt")),
        "symlink to sources.sha256": claude_edit("Edit", str(sym_dir / "to_harness_manifest.txt")),
        "symlink to .claude/settings.json": claude_edit("Edit", str(sym_dir / "to_claude_settings.txt")),
        "symlink to .codex/hooks.json": claude_edit("Edit", str(sym_dir / "to_codex_hooks.txt")),
        "symlink to .agents/hooks.json": claude_edit("Edit", str(sym_dir / "to_agents_hooks.txt")),
        "symlink to .github/workflows/ci.yml": claude_edit("Edit", str(sym_dir / "to_ci_yml.txt")),
        "file through symlinked .github dir": claude_edit("Edit", str(sym_dir / "github_dir" / "CODEOWNERS")),
        "symlink to core/theoremguard.go": claude_edit("Edit", str(sym_dir / "to_theoremguard.txt")),
        "file through symlinked check-protected-theorems dir": claude_edit(
            "Edit", str(sym_dir / "check_theorems_dir" / "main.go")
        ),
    }
    for name, payload in symlink_blocked.items():
        ok, stderr = blocked(payload)
        check(f"blocks {name}", ok, stderr.strip())

    multiedit_blocked = {
        "MultiEdit on comparator.json": claude_multiedit(
            "spec/comparator.json",
            [{"old_string": "a", "new_string": "b"}],
        ),
        "MultiEdit with nested protected file_path": claude_multiedit(
            None,
            [
                {"file_path": "README.md", "new_string": "ok"},
                {"file_path": "spec/Nayutar/Statements/Register.lean", "new_string": "bad"},
            ],
        ),
        "MultiEdit on the fixture": claude_multiedit(
            "spec/Nayutar/Fixture/Register.lean",
            [{"old_string": "a", "new_string": "b"}],
        ),
        "MultiEdit on the lakefile": claude_multiedit("spec/lakefile.toml", [{"old_string": "a", "new_string": "b"}]),
        "MultiEdit with nested lean-toolchain file_path": claude_multiedit(
            None,
            [
                {"file_path": "README.md", "new_string": "ok"},
                {"file_path": "spec/lean-toolchain", "new_string": "bad"},
            ],
        ),
        "codex patch on the fixture": codex_patch("README.md", "spec/Nayutar/Fixture/Register.lean"),
        "codex patch on the fixture root": codex_patch("spec/Nayutar/Fixture.lean"),
        "codex patch on the lakefile": codex_patch("spec/lakefile.toml"),
        "codex add file lakefile.lean": codex_add_patch("README.md", "spec/lakefile.lean"),
        "codex add file lakefile.lean via ..": codex_add_patch("spec/Nayutar/../lakefile.lean"),
        "MultiEdit on lakefile.lean": claude_multiedit("spec/lakefile.lean", [{"old_string": "a", "new_string": "b"}]),
        "codex patch on the lake manifest": codex_patch("spec/lake-manifest.json"),
        "codex patch on the lean toolchain": codex_patch("spec/lean-toolchain"),
    }
    for name, payload in multiedit_blocked.items():
        ok, stderr = blocked(payload)
        check(f"blocks {name}", ok, stderr.strip())

    model_or_build_message = {
        "lakefile": claude_edit("Edit", "spec/lakefile.toml"),
        "lakefile.lean": claude_edit("Write", "spec/lakefile.lean"),
        "fixture file": claude_edit("Edit", "spec/Nayutar/Fixture/Register.lean"),
        "fixture root": claude_edit("Edit", "spec/Nayutar/Fixture.lean"),
        "lake manifest": claude_edit("Edit", "spec/lake-manifest.json"),
        "lean toolchain": claude_edit("Edit", "spec/lean-toolchain"),
    }
    for name, payload in model_or_build_message.items():
        ok, stderr = blocked(payload)
        check(
            f"model and build block for the {name} explains that it changes the statements",
            ok and "determine what the protected theorem statements mean" in stderr and "belongs to the user" in stderr,
            stderr.strip(),
        )
    ok, stderr = blocked(claude_edit("Write", "spec/lakefile.lean"))
    check("model and build block lists spec/lakefile.lean", ok and "spec/lakefile.lean," in stderr, stderr.strip())
    ok, stderr = blocked(claude_edit("Edit", "spec/Nayutar/Fixture/Register.lean"))
    check(
        "model and build block names the two explicit model paths",
        ok and "spec/Nayutar/Fixture/ and spec/Nayutar/Fixture.lean" in stderr and "Fixture*" not in stderr,
        stderr.strip(),
    )
    ok, stderr = blocked(claude_edit("Edit", "spec/Nayutar/Statements/Register.lean"))
    check(
        "statement block does not use the model and build message",
        ok and "determine what the protected theorem statements mean" not in stderr,
        stderr.strip(),
    )

    (sym_dir / "to_repo_yaml.txt").symlink_to(ROOT / "config" / "sneaky.yaml")
    yaml_blocked = {
        "repo-relative .yaml": claude_edit("Write", "config/cluster.yaml"),
        "repo-relative .yml": claude_edit("Edit", "deploy/service.yml"),
        "absolute repo .yaml": claude_edit("Write", str(ROOT / "manifest.yaml")),
        "MultiEdit repo .yaml": claude_multiedit("config/app.yaml", [{"old_string": "a", "new_string": "b"}]),
        "codex patch repo .yml": codex_patch("config/app.yml"),
        "dependabot.yml at the root": claude_edit("Write", "dependabot.yml"),
        "symlink targeting repo .yaml": claude_edit("Write", str(sym_dir / "to_repo_yaml.txt")),
    }
    for name, payload in yaml_blocked.items():
        ok, stderr = blocked(payload)
        check(f"blocks {name} with LKAL guidance", ok and ".lkal" in stderr, stderr.strip())

    trust_root_blocked = {
        "Group A internal/agentharness file": claude_edit("Edit", "internal/agentharness/policy/paths.go"),
        "Group A internal/agentharness subdir": claude_edit("Write", "internal/agentharness/newpkg/x.go"),
        "Group A cmd/nayutar-harness file": claude_edit("Edit", "cmd/nayutar-harness/main.go"),
        "Group A scripts/agent-harness launcher": claude_edit("Edit", "scripts/agent-harness/nayutar-harness"),
        "Group A scripts/agent-harness manifest": claude_edit("Edit", "scripts/agent-harness/sources.sha256"),
        "Group A scripts/agent-harness .bin": claude_edit("Write", "scripts/agent-harness/.bin/nayutar-harness"),
        "Group A scripts/tests file": claude_edit("Edit", "scripts/tests/test-agent-harness.py"),
        "Group B .claude/settings.json": claude_edit("Edit", ".claude/settings.json"),
        "Group B .claude/settings.local.json": claude_edit("Write", ".claude/settings.local.json"),
        "Group B .codex/hooks.json": claude_edit("Edit", ".codex/hooks.json"),
        "Group B .agents/hooks.json": claude_edit("Edit", ".agents/hooks.json"),
        "Group C .github/workflows/ci.yml": claude_edit("Edit", ".github/workflows/ci.yml"),
        "Group C .github/workflows/release.yaml": claude_edit("Write", ".github/workflows/release.yaml"),
        "Group C .github/dependabot.yml": claude_edit("Write", ".github/dependabot.yml"),
        "Group C absolute .github/dependabot.yml": claude_edit("Write", str(ROOT / ".github" / "dependabot.yml")),
        "Group C codex patch .github/dependabot.yml": codex_patch(".github/dependabot.yml"),
        "Group C .github/CODEOWNERS": claude_edit("Edit", ".github/CODEOWNERS"),
        "Group C non-workflow .github yaml": claude_edit("Write", ".github/labeler.yml"),
        "Group C dependabot .yaml spelling": claude_edit("Write", ".github/dependabot.yaml"),
        "Group C dependabot.yml in .github subdir": claude_edit("Write", ".github/sub/dependabot.yml"),
        "Group C codex patch .github/dependabot.yaml": codex_patch(".github/dependabot.yaml"),
        "Group C nested workflow subdir yaml": claude_edit("Write", ".github/workflows/sub/extra.yml"),
        "Group D core/theoremguard.go": claude_edit("Edit", "core/theoremguard.go"),
        "Group D core/theoremguard_test.go": claude_edit("Edit", "core/theoremguard_test.go"),
        "Group D core/theoremguard_fuzz_test.go": claude_edit("Edit", "core/theoremguard_fuzz_test.go"),
        "Group D core/doc.go": claude_edit("Edit", "core/doc.go"),
        "Group D core/ci_test.go": claude_edit("Edit", "core/ci_test.go"),
        "Group D cmd/check-protected-theorems": claude_edit("Edit", "cmd/check-protected-theorems/main.go"),
        "in-repo worktree Group A paths.go": claude_edit("Edit", ".claude/worktrees/w/internal/agentharness/policy/paths.go"),
        "in-repo worktree Group A sources.sha256": claude_edit("Edit", ".claude/worktrees/w/scripts/agent-harness/sources.sha256"),
        "in-repo worktree Group B .claude/settings.json": claude_edit("Edit", ".claude/worktrees/w/.claude/settings.json"),
        "in-repo worktree Group C .github/workflows/ci.yml": claude_edit("Edit", ".claude/worktrees/w/.github/workflows/ci.yml"),
        "nested sub/.github/dependabot.yml": claude_edit("Write", "sub/.github/dependabot.yml"),
        "absolute nested sub/.github/dependabot.yml": claude_edit("Write", str(ROOT / "sub" / ".github" / "dependabot.yml")),
        "in-repo worktree Group D core/theoremguard.go": claude_edit("Edit", ".claude/worktrees/w/core/theoremguard.go"),
    }
    for name, payload in trust_root_blocked.items():
        ok, stderr = blocked(payload)
        check(
            f"blocks {name} via trust-root rule (before YAML rule)",
            ok and "trust root" in stderr and ".lkal" not in stderr,
            stderr.strip(),
        )

    # Linked worktree outside repo discovered via .git/worktrees/*/gitdir and commondir
    wt_base = tmp / "linked_worktrees"
    wt_main = wt_base / "main_repo"
    wt_outside = wt_base / "wt_outside"
    wt_sibling = wt_base / "wt_sibling"
    _write(wt_main, ".git/HEAD", "ref: refs/heads/main\n")
    _write(wt_main, ".git/worktrees/x/gitdir", str(wt_outside / ".git") + "\n")
    _write(wt_main, ".git/worktrees/x/commondir", "../..\n")
    _write(wt_main, ".git/worktrees/y/gitdir", str(wt_sibling / ".git") + "\n")
    _write(wt_main, ".git/worktrees/y/commondir", "../..\n")
    _write(wt_outside, ".git", f"gitdir: {wt_main / '.git' / 'worktrees' / 'x'}\n")
    _write(wt_outside, "internal/agentharness/policy/paths.go", "")
    _write(wt_outside, ".claude/settings.json", "{}")
    _write(wt_outside, "README.md", "")
    _write(wt_sibling, ".git", f"gitdir: {wt_main / '.git' / 'worktrees' / 'y'}\n")
    _write(wt_sibling, "scripts/agent-harness/nayutar-harness", "")
    for rel_target in (
        "../wt_outside/internal/agentharness/policy/paths.go",
        "../wt_outside/.claude/settings.json",
        str(wt_sibling / "scripts" / "agent-harness" / "nayutar-harness"),
    ):
        res = run_script(PROTECTED_SCRIPT, claude_edit("Edit", rel_target), cwd=wt_main)
        check(
            f"blocks edit to outside worktree protected path {rel_target}",
            res.returncode == 2 and "trust root" in res.stderr,
            res.stderr.strip(),
        )
    res = run_script(PROTECTED_SCRIPT, claude_edit("Edit", "../wt_outside/README.md"), cwd=wt_main)
    check("allows edit to outside worktree README.md", res.returncode == 0, res.stderr.strip())
    res = run_script(
        PROTECTED_SCRIPT,
        claude_edit("Edit", "../wt_sibling/scripts/agent-harness/nayutar-harness"),
        cwd=wt_outside,
    )
    check(
        "from linked worktree blocks sibling worktree via commondir",
        res.returncode == 2 and "trust root" in res.stderr,
        res.stderr.strip(),
    )
    res = run_script(
        PROTECTED_SCRIPT,
        claude_edit("Edit", "../main_repo/.claude/settings.json"),
        cwd=wt_outside,
    )
    check(
        "from linked worktree blocks main repo via commondir",
        res.returncode == 2 and "trust root" in res.stderr,
        res.stderr.strip(),
    )

    cases_allowed = {
        "env example": claude_edit("Write", str(ROOT / ".env.example")),
        "env template": claude_edit("Write", str(ROOT / "deploy" / ".env.template")),
        "tracked declaration": claude_edit("Edit", str(ROOT / "config" / "dev.lkal")),
        "ADR": claude_edit("Edit", str(ROOT / "docs" / "ADR" / "0002-x.md")),
        "sibling of the host config": claude_edit("Write", str(tmp / "kisage" / "notes.md")),
        "codex patch of ordinary files": codex_patch("README.md", "config/dev.lkal"),
        "MultiEdit of ordinary files": claude_multiedit(
            "config/dev.lkal",
            [{"old_string": "a", "new_string": "b"}],
        ),
        "proofs file": claude_edit("Edit", "spec/Nayutar/Proofs/Register.lean"),
        "proofs root": claude_edit("Edit", "spec/Nayutar/Proofs.lean"),
        "drt main": claude_edit("Edit", "spec/Nayutar/Drt.lean"),
        "drt file": claude_edit("Edit", "spec/Nayutar/Drt/Store.lean"),
        "unimported draft model": claude_edit("Edit", "spec/Nayutar/UnimportedDraft.lean"),
        "spec root module": claude_edit("Edit", "spec/Nayutar/Spec.lean"),
        "library root module": claude_edit("Edit", "spec/Nayutar.lean"),
        "proofs root file": claude_edit("Edit", "spec/Nayutar/Proofs.lean"),
        "FixtureHelper": claude_edit("Write", "spec/Nayutar/FixtureHelper.lean"),
        "docs Fixture notes": claude_edit("Write", "docs/Fixture/notes.md"),
        "other lakefile": claude_edit("Write", "other/lakefile.toml"),
        "other lakefile.lean": claude_edit("Write", "other/lakefile.lean"),
        "root lakefile.lean": claude_edit("Write", "lakefile.lean"),
        "spec subdirectory lakefile.lean": claude_edit("Write", "spec/sub/lakefile.lean"),
        "codex add file other lakefile.lean": codex_add_patch("other/lakefile.lean"),
        "other lean-toolchain": claude_edit("Write", "other/lean-toolchain"),
        "other lake-manifest": claude_edit("Write", "other/lake-manifest.json"),
        "root lakefile": claude_edit("Write", "lakefile.toml"),
        "docs Statements notes": claude_edit("Write", "docs/Statements/notes.md"),
        "other comparator.json": claude_edit("Write", "other/comparator.json"),
        "StatementsHelper": claude_edit("Write", "spec/Nayutar/StatementsHelper.lean"),
        "docdag.yaml": claude_edit("Edit", "docdag.yaml"),
        "absolute docdag.yaml": claude_edit("Edit", str(ROOT / "docdag.yaml")),
        "unprotected core/store file": claude_edit("Edit", "core/store/store.go"),
        "unprotected .claude/rules file": claude_edit("Edit", ".claude/rules/ci-workflows.md"),
        "unprotected .agents/skills file": claude_edit("Edit", ".agents/skills/nayutar-mode/SKILL.md"),
        "temporary yaml outside repo": claude_edit("Write", str(tmp / "scratch.yaml")),
    }
    for name, payload in cases_allowed.items():
        ok, stderr = blocked(payload)
        check(f"allows {name}", not ok, stderr.strip())

    relative_allowed = [
        ("proofs file from spec", claude_edit("Edit", "Nayutar/Proofs/Register.lean"), spec),
        ("lakefile from other", claude_edit("Edit", "lakefile.toml"), other),
        ("lakefile.lean from other", claude_edit("Write", "lakefile.lean"), other),
        ("lean-toolchain from other", claude_edit("Edit", "lean-toolchain"), other),
        ("drt file from spec", claude_edit("Edit", "Nayutar/Drt/Store.lean"), spec),
        ("fixture helper from spec", claude_edit("Edit", "Nayutar/FixtureHelper.lean"), spec),
        ("comparator config from other", claude_edit("Edit", "comparator.json"), other),
    ]
    for name, payload, cwd in relative_allowed:
        ok, stderr = blocked(payload, cwd=cwd)
        check(f"allows {name}", not ok, stderr.strip())

    missing = {"KISAGE_HOST_CONFIG": str(tmp / "absent" / "host.json")}
    ok, _ = blocked(claude_edit("Write", str(tmp / "absent" / "host.json")), missing)
    check("still blocks an unreadable host config path itself", ok)
    ok, _ = blocked(claude_edit("Write", str(store / "x")), missing)
    check("unreadable host config protects nothing else", not ok)

    res = run_script(PROTECTED_SCRIPT, json.dumps({"tool_name": "Read", "tool_input": {"file_path": str(host)}}), env=env)
    check("ignores unwatched tools", res.returncode == 0)
    res = run_script(PROTECTED_SCRIPT, "{not json", env=env)
    check("fails closed on malformed payload", res.returncode == 2)
    res = run_script(PROTECTED_SCRIPT, json.dumps({"tool_name": "Write", "tool_input": {}}), env=env)
    check("fails closed when a watched tool names no path", res.returncode == 2)

    # Property-based checks for dynamic transitive closure protection
    closure_models, closure_err = gpp.protected_model_closure(ROOT)
    check(
        "dynamic closure on repo succeeds and is non-empty",
        closure_err is None and len(closure_models) > 0,
        f"err={closure_err!r}, count={len(closure_models)}",
    )
    bad_entries = [
        rel
        for rel in sorted(closure_models)
        if not (rel.startswith("spec/Nayutar/") and rel.endswith(".lean"))
        or rel in ("spec/Nayutar/Statements.lean", "spec/Nayutar/Proofs.lean", "spec/Nayutar/Drt.lean")
        or rel.startswith(("spec/Nayutar/Statements/", "spec/Nayutar/Proofs/", "spec/Nayutar/Drt/"))
        or not (ROOT / rel).is_file()
    ]
    check("every dynamic closure entry is an existing non-Statements/Proofs/Drt model", not bad_entries, str(bad_entries))

    repo_deny_set = set(json.loads((ROOT / ".claude/settings.json").read_text(encoding="utf-8"))["permissions"]["deny"])
    repo_co_rules = selfcheck._parse_codeowners((ROOT / ".github/CODEOWNERS").read_text(encoding="utf-8"))
    uncovered_deny = [rel for rel in sorted(closure_models) if not selfcheck._edit_deny_covers(repo_deny_set, rel)]
    uncovered_co = [rel for rel in sorted(closure_models) if not selfcheck._codeowners_covers(repo_co_rules, rel)]
    check("every closure model is covered by .claude/settings.json deny", not uncovered_deny, str(uncovered_deny))
    check("every closure model is covered by .github/CODEOWNERS", not uncovered_co, str(uncovered_co))

    stale_denies: list[str] = []
    for rule in sorted(repo_deny_set):
        if not (rule.startswith("Edit(") and rule.endswith(")")):
            continue
        pat = rule[len("Edit(") : -1].strip()
        if pat.startswith("./"):
            pat = pat[2:]
        elif pat.startswith("/"):
            pat = pat[1:]
        if not (pat.startswith("spec/Nayutar/") and pat.endswith(".lean")):
            continue
        if "*" in pat or "?" in pat or pat in FIXED_INDIVIDUAL_MODEL_DENIES:
            continue
        if pat not in closure_models:
            stale_denies.append(rule)
    check(
        "every individual Edit(spec/Nayutar/<Model>.lean) deny rule belongs to the closure",
        not stale_denies,
        str(stale_denies),
    )

    product_models = sorted(m for m in closure_models if not m.startswith("spec/Nayutar/Fixture/"))
    check("dynamic closure includes product models outside Fixture/", len(product_models) > 0)
    for rel in product_models:
        ok, stderr = blocked(claude_edit("Edit", rel))
        check(
            f"blocks product model {rel}",
            ok and "determine what the protected theorem statements mean" in stderr and "belongs to the user" in stderr,
            stderr.strip(),
        )
        ok, stderr = blocked(codex_patch(rel))
        check(f"blocks codex patch on {rel}", ok, stderr.strip())
        ok, stderr = blocked(claude_edit("Edit", f"/x/.claude/worktrees/w/{rel}"))
        check(f"blocks worktree edit on {rel}", ok, stderr.strip())

    (sym_dir / "to_store.txt").symlink_to(ROOT / "spec" / "Nayutar" / "Store.lean")
    ok, stderr = blocked(claude_edit("Edit", str(sym_dir / "to_store.txt")))
    check("blocks symlink to transitively imported Store.lean", ok, stderr.strip())
    ok, stderr = blocked(claude_edit("Edit", "Nayutar/Store.lean"), cwd=ROOT / "spec")
    check("blocks relative Nayutar/Store.lean from spec", ok, stderr.strip())
    ok, stderr = blocked(claude_edit("Edit", "Store.lean"), cwd=ROOT / "spec" / "Nayutar")
    check("blocks relative Store.lean from spec/Nayutar", ok, stderr.strip())
    ok, stderr = blocked(claude_edit("Edit", "../Store.lean"), cwd=ROOT / "spec" / "Nayutar" / "Proofs")
    check("blocks ../Store.lean from spec/Nayutar/Proofs", ok, stderr.strip())

    # Synthetic repo: valid Lean 4 module-prefixed headers, flat comments ignored, doc comment ends header
    dyn_repo = tmp / "dyn_repo"
    _write(
        dyn_repo,
        "spec/lakefile.toml",
        'name = "nayutar"\n\n[[require]]\nname = "kisage"\n\n[[lean_lib]]\nname = "Nayutar"\n',
    )
    _write(
        dyn_repo,
        "spec/Nayutar/Statements.lean",
        "\n".join(
            [
                "-- import Nayutar.IgnoredLine",
                "/- flat comment import Nayutar.IgnoredBlock -/",
                "module",
                "prelude",
                "public import Nayutar.Statements.Alpha",
                "meta import Nayutar.Statements.Beta",
                "/-! doc mentioning import Nayutar.IgnoredDoc -/",
            ]
        )
        + "\n",
    )
    _write(dyn_repo, "spec/Nayutar/Statements/Alpha.lean", "module\nimport all Nayutar.Hop1\n")
    _write(dyn_repo, "spec/Nayutar/Statements/Beta.lean", "module\npublic meta import Nayutar.«HopDirect»\n")
    _write(dyn_repo, "spec/Nayutar/Hop1.lean", "import Kisage\nimport Nayutar.Sub.Hop2\n")
    _write(dyn_repo, "spec/Nayutar/Sub/Hop2.lean", "import Init\nimport Std\n")
    _write(dyn_repo, "spec/Nayutar/HopDirect.lean", "namespace Nayutar.HopDirect\nend Nayutar.HopDirect\n")
    _write(dyn_repo, "spec/Nayutar/IgnoredLine.lean", "")
    _write(dyn_repo, "spec/Nayutar/IgnoredBlock.lean", "")
    _write(dyn_repo, "spec/Nayutar/IgnoredDoc.lean", "")
    _write(dyn_repo, "spec/Nayutar/DraftModel.lean", "")
    _write(dyn_repo, "spec/Nayutar/Proofs/Alpha.lean", "")
    _write(dyn_repo, "spec/Nayutar/Drt/Alpha.lean", "")

    for rel in ("spec/Nayutar/Hop1.lean", "spec/Nayutar/Sub/Hop2.lean", "spec/Nayutar/HopDirect.lean"):
        ok, stderr = blocked(claude_edit("Edit", str(dyn_repo / rel)), cwd=dyn_repo)
        check(f"blocks synthetic transitive model {rel}", ok, stderr.strip())
    for rel in (
        "spec/Nayutar/IgnoredLine.lean",
        "spec/Nayutar/IgnoredBlock.lean",
        "spec/Nayutar/IgnoredDoc.lean",
        "spec/Nayutar/DraftModel.lean",
        "spec/Nayutar/Proofs/Alpha.lean",
        "spec/Nayutar/Drt/Alpha.lean",
    ):
        ok, stderr = blocked(claude_edit("Edit", str(dyn_repo / rel)), cwd=dyn_repo)
        check(f"allows synthetic non-closure file {rel}", not ok, stderr.strip())

    # Safe-subset header parser unit tests
    parser_positive_cases = [
        ("(a) module + public import", "module\npublic import Nayutar.HelperA\n", ["Nayutar.HelperA"]),
        ("module + meta import", "module\nmeta import Nayutar.HelperA\n", ["Nayutar.HelperA"]),
        ("module + import all", "module\nimport all Nayutar.HelperA\n", ["Nayutar.HelperA"]),
        (
            "module + prelude + public meta import all",
            "module\nprelude\npublic meta import all Nayutar.HelperA\nnamespace Nayutar\n",
            ["Nayutar.HelperA"],
        ),
        (
            "module + public def after import",
            "module\npublic import Nayutar.HelperA\npublic def x : Nat := 1\n",
            ["Nayutar.HelperA"],
        ),
        ("doc comment ending header", "import Nayutar.HelperA\n/-! doc -/\nnamespace Nayutar\n", ["Nayutar.HelperA"]),
        ("hash command after header", "import Nayutar.HelperA\n#check 1\n", ["Nayutar.HelperA"]),
    ]
    for label, src, want in parser_positive_cases:
        try:
            got = gpp.lean_imports(src)
            check(f"lean_imports accepts {label}", got == want, f"got={got!r}, want={want!r}")
        except gpp.LeanImportError as exc:
            check(f"lean_imports accepts {label}", False, str(exc))

    parser_negative_cases = [
        ("(b) ambiguous /-/ comment", "/-/- -/\nimport Nayutar.HelperB\n-- -/\n"),
        ("nested block comment", "/- outer /- inner -/ -/\nimport Nayutar.HelperB\n"),
        ("(c) dot inside guillemet", "import Nayutar.«HelperC.Real»\n"),
        ("(d) non-ASCII letter-like symbol", "import Nayutar.HelperD℘\nimport Nayutar.HiddenD\n"),
        ("public import without module", "public import Nayutar.HelperA\n"),
        ("meta import without module", "meta import Nayutar.HelperA\n"),
        ("import all without module", "import all Nayutar.HelperA\n"),
        ("doc comment before prelude", "/-! doc -/\nprelude\n"),
        ("doc comment before import", "/-! doc -/\nimport Nayutar.HelperB\n"),
        ("unknown post-header token", "import Nayutar.HelperA\nbogus_token\n"),
        ("multiple modules on one import line", "import Nayutar.HelperA Nayutar.HelperB\n"),
    ]
    for label, src in parser_negative_cases:
        raised = False
        try:
            got = gpp.lean_imports(src)
        except gpp.LeanImportError:
            raised = True
            got = []
        check(f"lean_imports rejects {label}", raised, f"unexpectedly parsed {got!r}")

    # Fail-closed when Statements.lean is broken (unterminated/nested/ambiguous comment, invalid subset, missing import)
    broken_cases = [
        ("unterminated block comment", "/- import Nayutar.Hop1\n"),
        ("(b) ambiguous /-/ block comment", "/-/- -/\nimport Nayutar.HelperB\n-- -/\n"),
        ("nested block comment", "/- outer /- inner -/ -/\nimport Nayutar.HelperB\n"),
        ("(c) dot in guillemet", "import Nayutar.«HelperC.Real»\n"),
        ("(d) letter-like symbol", "import Nayutar.HelperD℘\n"),
        ("public import without module", "public import Nayutar.HelperA\n"),
        ("doc comment before prelude", "/-! doc -/\nprelude\n"),
        ("unknown post-header token", "import Nayutar.Hop1\nbogus_token\n"),
        ("missing local import", "import Nayutar.NonExistent\n"),
        ("boundary violation importing Proofs", "import Nayutar.Proofs.Alpha\n"),
        ("bare import directive", "import\nnamespace Foo\n"),
    ]
    for label, content in broken_cases:
        br = tmp / f"broken_stmts_{label.replace(' ', '_')}"
        _write(br, "spec/Nayutar/Statements.lean", content)
        _write(br, "spec/Nayutar/Draft.lean", "")
        _write(br, "spec/Nayutar/Proofs/P.lean", "")
        _write(br, "spec/Nayutar/Drt/D.lean", "")
        _write(br, "README.md", "")
        ok, stderr = blocked(claude_edit("Edit", str(br / "spec/Nayutar/Draft.lean")), cwd=br)
        check(f"fails closed on broken Statements.lean ({label}) for model", ok and "fails closed" in stderr, stderr.strip())
        ok, stderr = blocked(claude_edit("Edit", str(br / "spec/Nayutar/Proofs/P.lean")), cwd=br)
        check(f"still allows Proofs on broken Statements.lean ({label})", not ok, stderr.strip())
        ok, stderr = blocked(claude_edit("Edit", str(br / "spec/Nayutar/Drt/D.lean")), cwd=br)
        check(f"still allows Drt on broken Statements.lean ({label})", not ok, stderr.strip())
        ok, stderr = blocked(claude_edit("Edit", str(br / "README.md")), cwd=br)
        check(f"still allows README.md on broken Statements.lean ({label})", not ok, stderr.strip())

    # Fail-closed when a draft model transitively imported by Statements has an unparsable header
    transitive_broken_cases = [
        ("b_ambiguous_block_comment", "(b) ambiguous /-/ block comment", "/-/- -/\nimport Nayutar.HelperB\n-- -/\n"),
        ("c_dot_in_guillemet", "(c) dot in guillemet", "import Nayutar.«HelperC.Real»\n"),
        ("d_letter_like_symbol", "(d) letter-like symbol", "import Nayutar.HelperD℘\nimport Nayutar.HiddenD\n"),
    ]
    for slug, label, content in transitive_broken_cases:
        tr = tmp / f"broken_transitive_{slug}"
        _write(
            tr,
            "spec/lakefile.toml",
            'name = "nayutar"\n\n[[require]]\nname = "kisage"\n\n[[lean_lib]]\nname = "Nayutar"\n',
        )
        _write(
            tr,
            "spec/comparator.json",
            '{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":[]}',
        )
        _write(tr, "spec/Nayutar/Statements.lean", "import Nayutar.Mid\n")
        _write(tr, "spec/Nayutar/Mid.lean", "import Nayutar.ImportedDraft\n")
        _write(tr, "spec/Nayutar/ImportedDraft.lean", content)
        _write(tr, "spec/Nayutar/UnrelatedDraft.lean", "")
        _write(tr, "spec/Nayutar/Sub/NestedDraft.lean", "")
        _write(tr, "spec/Nayutar/Proofs/P.lean", "")
        _write(tr, "spec/Nayutar/Drt/D.lean", "")
        _write(tr, "README.md", "")
        for rel in (
            "spec/Nayutar/ImportedDraft.lean",
            "spec/Nayutar/Mid.lean",
            "spec/Nayutar/UnrelatedDraft.lean",
            "spec/Nayutar/Sub/NestedDraft.lean",
        ):
            ok, stderr = blocked(claude_edit("Edit", str(tr / rel)), cwd=tr)
            check(
                f"fails closed on transitively imported broken draft ({label}) for {rel}",
                ok and "fails closed" in stderr,
                stderr.strip(),
            )
        for rel in (
            "spec/Nayutar/Proofs/P.lean",
            "spec/Nayutar/Drt/D.lean",
            "README.md",
        ):
            ok, stderr = blocked(claude_edit("Edit", str(tr / rel)), cwd=tr)
            check(
                f"still allows {rel} on transitively imported broken draft ({label})",
                not ok,
                stderr.strip(),
            )

    missing_stmts = tmp / "missing_stmts_repo"
    _write(missing_stmts, "spec/comparator.json", '{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":[]}')
    _write(missing_stmts, "spec/Nayutar/Draft.lean", "")
    ok, stderr = blocked(claude_edit("Edit", str(missing_stmts / "spec/Nayutar/Draft.lean")), cwd=missing_stmts)
    check("fails closed when Statements.lean is missing in a spec project", ok and "fails closed" in stderr, stderr.strip())

    bad_utf8 = tmp / "bad_utf8_stmts_repo"
    (bad_utf8 / "spec" / "Nayutar").mkdir(parents=True)
    (bad_utf8 / "spec" / "Nayutar" / "Statements.lean").write_bytes(b"\xff\xfe\xfd")
    _write(bad_utf8, "spec/Nayutar/Draft.lean", "")
    ok, stderr = blocked(claude_edit("Edit", str(bad_utf8 / "spec/Nayutar/Draft.lean")), cwd=bad_utf8)
    check("fails closed when Statements.lean has invalid UTF-8", ok and "fails closed" in stderr, stderr.strip())


def test_push_commands(tmp: pathlib.Path) -> None:
    print("guard_push_commands.py")
    denied = [
        "git push",
        "git push origin main",
        "git push --force-with-lease",
        "git -C ../LKAL push",
        "git -c user.name=x push",
        "git --no-pager push",
        "cd repo && git push",
        "make test; git push",
        "echo $(git push)",
        "git remote add upstream https://example.invalid/x.git",
        "git remote set-url origin x",
        "gh pr create --fill",
        "gh pr merge 3 --squash",
        "gh workflow run ci.yml",
        "gh run rerun 42",
        "gh run cancel 42",
        "gh release create v0.1.0",
        "gh repo sync",
        "GIT_PUSH=1 git  push",
        "env git push origin main",
        "env GIT_SSH_COMMAND=ssh FOO=1 git push",
        "command git push",
        "nohup git push",
        "timeout 30s git push",
        "/usr/bin/git push",
        "/usr/local/bin/gh pr create --fill",
        "git -C ../LKAL remote add upstream https://example.invalid/x.git",
        "git -C ../LKAL remote set-url origin https://example.invalid/x.git",
        "git -c credential.helper=store remote update",
        "git --git-dir=.git --work-tree=. remote add up https://example.invalid/x.git",
        "git -C ../LKAL fetch origin +HEAD:refs/heads/push",
    ]
    for cmd in denied:
        check(f"denies `{cmd}`", decision(run_script(PUSH_SCRIPT, shell(cmd))) == "deny")
    check(
        "denies a Codex argv command",
        decision(run_script(PUSH_SCRIPT, shell(["bash", "-lc", "git push"], tool="shell"))) == "deny",
    )

    hook_bypasses = [
        'git commit --no-verify -m "wip"',
        'git commit -m "wip" --no-verify',
        'git commit -n -m "wip"',
        'git commit -an -m "wip"',
        'git commit --no-gpg-sign -m "wip"',
        'git -c core.hooksPath=/dev/null commit -m "wip"',
        'git -ccore.hooksPath=/tmp commit -m "wip"',
        'git -c commit.gpgsign=false commit -m "wip"',
        "git config core.hooksPath /dev/null",
    ]
    for cmd in hook_bypasses:
        res = run_script(PUSH_SCRIPT, shell(cmd))
        check(
            f"denies hook/signature bypass `{cmd}`",
            decision(res) == "deny" and "hooks" in decision_reason(res).lower(),
            decision_reason(res),
        )

    comparator_bypasses = [
        "lake comparator --inadvisably-no-sandbox",
        "(cd spec && lake comparator --inadvisably-no-sandbox)",
        "lake --dir spec comparator --inadvisably-no-sandbox",
    ]
    for cmd in comparator_bypasses:
        res = run_script(PUSH_SCRIPT, shell(cmd))
        check(
            f"denies comparator sandbox bypass `{cmd}`",
            decision(res) == "deny" and "sandbox" in decision_reason(res).lower(),
            decision_reason(res),
        )

    lake_update_denied = [
        "lake update",
        "lake update kisage",
        "(cd spec && lake update)",
        "lake -d spec update",
        "lake --dir spec update",
        "lake --dir=spec update",
        "lake -q update",
        "lake -K foo=bar update",
        "lake upgrade",
        "FOO=1 lake update",
        "env FOO=1 lake update",
        "/root/.elan/bin/lake update",
        "cd spec; lake update",
        "echo ok && lake update",
        "bash -c 'lake update'",
        "xargs lake update",
        "echo $(lake update)",
        "lake build --update",
        "lake --update build",
        "lake -U build",
        "(cd spec && lake build nayutar-drt --update)",
        "lake -d spec --update build",
        "FOO=1 lake test --update",
    ]
    for cmd in lake_update_denied:
        res = run_script(PUSH_SCRIPT, shell(cmd))
        reason = decision_reason(res)
        check(
            f"denies lake update `{cmd}`",
            decision(res) == "deny" and "manifest" in reason and "user" in reason,
            reason,
        )

    shell_mutations = [
        "echo '{}' > spec/comparator.json",
        "echo '{}' >> spec/comparator.json",
        "echo '{}' &> spec/Nayutar/Statements.lean",
        "echo '{}' 1> spec/Nayutar/Statements/Register.lean",
        "> spec/comparator.json",
        "echo '#!/bin/sh' > .git/hooks/pre-commit",
        "echo '{}' > ~/.config/kisage/nayutar.json",
        'echo "{}" > "$KISAGE_HOST_CONFIG"',
        "sed -i 's/a/b/' spec/comparator.json",
        "sed -i.bak 's/a/b/' spec/Nayutar/Statements/Register.lean",
        "perl -pi -e 's/a/b/' spec/comparator.json",
        "echo '{}' | tee spec/comparator.json",
        "echo '{}' | tee -a spec/Nayutar/Statements.lean",
        "cp /tmp/evil.json spec/comparator.json",
        "mv /tmp/evil.lean spec/Nayutar/Statements.lean",
        "rm spec/comparator.json",
        "rm -rf spec/Nayutar/Statements",
        "dd if=/dev/zero of=spec/comparator.json",
        "truncate -s 0 spec/comparator.json",
        "install -m 644 /tmp/x spec/comparator.json",
        "ln -sf /tmp/x spec/comparator.json",
        "ln spec/comparator.json /tmp/hardlink.json",
        'python3 -c \'open("spec/comparator.json", "w").write("{}")\'',
        'python -c \'import pathlib; pathlib.Path("spec/Nayutar/Statements.lean").write_text("")\'',
        "(cd spec && sed -i 's/a/b/' comparator.json)",
        "echo x > spec/Nayutar/Fixture/Register.lean",
        "echo x >> spec/Nayutar/Fixture.lean",
        "echo x > spec/lakefile.toml",
        "echo x >> spec/lake-manifest.json",
        "echo x &> spec/lean-toolchain",
        "echo x > ./spec/lakefile.toml",
        "echo x > /x/.claude/worktrees/w/spec/lakefile.toml",
        "echo x > /x/.claude/worktrees/w/spec/Nayutar/Fixture/Register.lean",
        "> spec/lean-toolchain",
        "sed -i 's/a/b/' spec/Nayutar/Fixture/Register.lean",
        "sed -i.bak 's/a/b/' spec/Nayutar/Fixture.lean",
        "sed -i 's/a/b/' spec/lakefile.toml",
        "perl -pi -e 's/a/b/' spec/lake-manifest.json",
        "echo x | tee spec/lean-toolchain",
        "echo x | tee -a spec/Nayutar/Fixture/Register.lean",
        "cp /tmp/evil.lean spec/Nayutar/Fixture/Register.lean",
        "cp /tmp/evil.toml spec/lakefile.toml",
        "install -m 644 /tmp/x spec/lean-toolchain",
        "mv /tmp/evil.lean spec/Nayutar/Fixture.lean",
        "mv /tmp/evil.json spec/lake-manifest.json",
        "rm spec/lakefile.toml",
        "rm -rf spec/Nayutar/Fixture",
        "rm spec/Nayutar/Fixture.lean",
        "dd if=/dev/zero of=spec/lean-toolchain",
        "truncate -s 0 spec/lake-manifest.json",
        "ln -sf /tmp/x spec/lakefile.toml",
        'python3 -c \'open("spec/lakefile.toml", "w").write("")\'',
        'python -c \'import pathlib; pathlib.Path("spec/Nayutar/Fixture/Register.lean").write_text("")\'',
        "(cd spec && sed -i 's/a/b/' lakefile.toml)",
        "(cd spec && echo x > lean-toolchain)",
        "(cd spec && echo x > Nayutar/Fixture/Register.lean)",
        "(cd spec/Nayutar/Fixture && sed -i 's/a/b/' Register.lean)",
        "(cd spec/Nayutar/Fixture && rm -rf .)",
        "echo x > spec/lakefile.lean",
        "echo x >> spec/lakefile.lean",
        "echo x > ./spec/lakefile.lean",
        "echo x > /x/.claude/worktrees/w/spec/lakefile.lean",
        "cp /tmp/x $PWD/spec/lakefile.lean",
        'echo x > "$PWD/spec/lakefile.lean"',
        "cp /tmp/x ${PWD}/spec/lakefile.lean",
        "echo x > 'spec/lakefile.lean'",
        "sed -i 's/a/b/' spec/lakefile.lean",
        "echo x | tee spec/lakefile.lean",
        "cp /tmp/evil.lean spec/lakefile.lean",
        "mv /tmp/evil.lean spec/lakefile.lean",
        "rm spec/lakefile.lean",
        "install -m 644 /tmp/x spec/lakefile.lean",
        "ln -sf /tmp/x spec/lakefile.lean",
        'python3 -c \'open("spec/lakefile.lean", "w").write("")\'',
        "(cd spec && echo x > lakefile.lean)",
        "(cd spec && cp /tmp/x lakefile.lean)",
        "(cd spec && mv /tmp/x lakefile.lean)",
        "echo x > spec/Nayutar/Fixture.lean",
        "echo x > 'spec/Nayutar/Fixture.lean'",
        'echo x > "spec/Nayutar/Fixture.lean"',
        "(echo x > spec/Nayutar/Fixture.lean)",
        "true; echo x > spec/Nayutar/Fixture.lean; true",
        "echo x | tee spec/Nayutar/Fixture.lean",
        "echo x > spec/Nayutar/Fixture.lean&& true",
        'python3 -c \'open("spec/Nayutar/Fixture.lean", "w").write("")\'',
        "python3 -c 'p=\"spec/Nayutar/Fixture.lean\"; open(p, \"w\")'",
        "python3 -c \"open('spec/Nayutar/Fixture.lean', 'w')\"",
    ]
    for cmd in shell_mutations:
        res = run_script(PUSH_SCRIPT, shell(cmd))
        check(
            f"denies protected-path shell mutation `{cmd}`",
            decision(res) == "deny" and "protected" in decision_reason(res).lower(),
            decision_reason(res),
        )

    allowed = [
        "git status",
        "git stash push -m wip",
        "git commit -m 'feat: add push guard'",
        'git commit -m "fix -n flag"',
        "git commit -m 'fix -n flag'",
        'git commit -m "mention --no-verify in docs"',
        'git commit -am "handle -n and --no-verify"',
        'git commit -m"attached -n flag"',
        'git commit --message="mention -n and --no-verify"',
        "git log --grep=push",
        "git log -n 5",
        "git config --get core.hooksPath",
        "(cd spec && lake comparator)",
        'git commit -m "forbid lake comparator --inadvisably-no-sandbox"',
        "cat spec/comparator.json",
        "rg foo spec/Nayutar/Statements",
        "git diff spec/comparator.json",
        "sed -n '1,20p' spec/comparator.json",
        "cat spec/comparator.json 2>/dev/null",
        "git diff spec/comparator.json > /tmp/comparator.diff",
        "sed -i 's/a/b/' spec/Nayutar/Proofs/Register.lean",
        "sed -i 's/a/b/' spec/Nayutar/Drt/Store.lean",
        "echo x > spec/Nayutar/FixtureHelper.lean",
        "echo x > other/lakefile.toml",
        "echo x > docs/Fixture/notes.md",
        "echo x > other/lakefile.lean",
        "echo x > spec/Nayutar/Fixture.lean.bak",
        "echo x > spec/Nayutar/Fixture.leanx",
        "cp /tmp/x spec/Nayutar/Fixture.lean.bak",
        "echo x > other/lakefile.lean.bak",
        "cat spec/lakefile.lean",
        "cat spec/Nayutar/Fixture.lean",
        "grep -n kisage spec/lake-manifest.json",
        "cp /tmp/x other/lean-toolchain",
        "cat spec/lakefile.toml",
        "cat spec/Nayutar/Fixture/Register.lean",
        "rg foo spec/Nayutar/Fixture",
        "git diff spec/lean-toolchain spec/lake-manifest.json",
        "lake build",
        "(cd spec && lake build)",
        "lake env",
        "lake exe nayutar-drt",
        "lake exe nayutar-drt update",
        "lake comparator",
        "lake --version",
        "lake -d spec build",
        "lake --dir spec env",
        "lake build update",
        "lake -K foo=update build",
        "lake exe nayutar-drt --update",
        "lake env printenv --update",
        "lake -K update=1 build",
        "echo lake build --update",
        'git commit -m "mention lake build --update"',
        "grep -rn -- '--update' docs",
        "(cd spec && lake comparator)",
        'git commit -m "docs: mention lake update and spec/lakefile.lean"',
        'echo "run lake update to refresh the manifest"',
        "echo lake update",
        "grep -rn 'lake update' docs",
        "grep -n 'lake update' AGENTS.md",
        "git log --grep='lake update'",
        "lake-update-helper",
        "bash scripts/tests/test-comparator-rejections.sh",
        'python3 -c \'import json; print(json.load(open("spec/comparator.json")))\'',
        "gh pr view 3",
        "gh pr list",
        "gh run view 42",
        "gh run list",
        "kisage plan config/dev.lkal -detailed-exitcode",
    ]
    for cmd in allowed:
        res = run_script(PUSH_SCRIPT, shell(cmd))
        check(f"allows `{cmd}`", res.returncode == 0 and decision(res) is None, res.stdout.strip())

    shell_repo = tmp / "shell_repo"
    shell_spec = shell_repo / "spec"
    shell_nayutar = shell_spec / "Nayutar"
    shell_fixture = shell_nayutar / "Fixture"
    shell_other = shell_repo / "other"
    for d in (shell_fixture, shell_nayutar / "Statements", shell_nayutar / "Proofs", shell_other):
        d.mkdir(parents=True, exist_ok=True)
    (shell_fixture / "Register.lean").write_text("", encoding="utf-8")
    (shell_nayutar / "Proofs" / "Register.lean").write_text("", encoding="utf-8")
    links = shell_other / "links"
    links.mkdir()
    (links / "fixture_dir").symlink_to(shell_fixture)
    (links / "statements_dir").symlink_to(shell_nayutar / "Statements")
    (links / "fixture_root").symlink_to(shell_nayutar / "Fixture.lean")
    (links / "statements_root").symlink_to(shell_nayutar / "Statements.lean")
    (links / "comparator").symlink_to(shell_spec / "comparator.json")
    (links / "lakefile_toml").symlink_to(shell_spec / "lakefile.toml")
    (links / "lakefile_lean").symlink_to(shell_spec / "lakefile.lean")
    (links / "manifest").symlink_to(shell_spec / "lake-manifest.json")
    (links / "toolchain").symlink_to(shell_spec / "lean-toolchain")
    (links / "proofs_dir").symlink_to(shell_nayutar / "Proofs")

    cwd_denied = [
        ("spec/Nayutar", "rm Fixture.lean"),
        ("spec/Nayutar", "echo x > Fixture.lean"),
        ("spec/Nayutar", "rm Fixture/Register.lean"),
        ("spec/Nayutar", "echo x > Fixture/New.lean"),
        ("spec/Nayutar", "rm Statements.lean"),
        ("spec/Nayutar", "rm Statements/Register.lean"),
        ("spec/Nayutar", "rm ../comparator.json"),
        ("spec/Nayutar", "rm ../lakefile.toml"),
        ("spec/Nayutar", "rm ../lakefile.lean"),
        ("spec/Nayutar", "echo x > ../lakefile.lean"),
        ("spec/Nayutar", "rm ../lake-manifest.json"),
        ("spec/Nayutar", "rm ../lean-toolchain"),
        ("spec/Nayutar/Proofs", "rm ../Fixture.lean"),
        ("spec/Nayutar/Proofs", "rm ../Fixture/Register.lean"),
        ("spec/Nayutar/Proofs", "rm ../../lakefile.lean"),
        ("other", "rm links/fixture_dir/Register.lean"),
        ("other", "echo x > links/fixture_dir/New.lean"),
        ("other", "rm links/statements_dir/Register.lean"),
        ("other", "rm links/fixture_root"),
        ("other", "rm links/statements_root"),
        ("other", "rm links/comparator"),
        ("other", "rm links/lakefile_toml"),
        ("other", "rm links/lakefile_lean"),
        ("other", "rm links/manifest"),
        ("other", "rm links/toolchain"),
        ("other", "echo x > links/lakefile_lean"),
    ]
    for rel_cwd, cmd in cwd_denied:
        res = run_script(PUSH_SCRIPT, shell(cmd), cwd=shell_repo / rel_cwd)
        check(
            f"denies `{cmd}` run from {rel_cwd}",
            decision(res) == "deny" and "protected" in decision_reason(res).lower(),
            decision_reason(res),
        )

    cwd_allowed = [
        ("spec/Nayutar", "rm FixtureHelper.lean"),
        ("spec/Nayutar", "rm Proofs/Register.lean"),
        ("spec/Nayutar", "echo x > Fixture.lean.bak"),
        ("spec/Nayutar", "cat Fixture.lean"),
        ("spec/Nayutar/Proofs", "rm Register.lean"),
        ("other", "rm links/proofs_dir/Register.lean"),
        ("other", "echo x > lakefile.lean"),
    ]
    for rel_cwd, cmd in cwd_allowed:
        res = run_script(PUSH_SCRIPT, shell(cmd), cwd=shell_repo / rel_cwd)
        check(f"allows `{cmd}` run from {rel_cwd}", res.returncode == 0 and decision(res) is None, decision_reason(res))

    argv_commit = run_script(PUSH_SCRIPT, shell(["git", "commit", "-m", "fix -n flag"], tool="shell"))
    check(
        "allows Codex argv git commit -m 'fix -n flag'",
        argv_commit.returncode == 0 and decision(argv_commit) is None,
        argv_commit.stdout.strip(),
    )

    res = run_script(PUSH_SCRIPT, json.dumps({"tool_name": "Edit", "tool_input": {"file_path": "x"}}))
    check("ignores non-shell tools", res.returncode == 0 and decision(res) is None)
    check("denies a malformed payload", decision(run_script(PUSH_SCRIPT, "{not json")) == "deny")
    check(
        "denies a shell payload without a command",
        decision(run_script(PUSH_SCRIPT, json.dumps({"tool_name": "Bash", "tool_input": {}}))) == "deny",
    )

    # Dynamic transitive closure in Bash: every product model blocked across direct, $VAR, python -c, heredoc, cd
    closure_models_bash, closure_err_bash = gpp.protected_model_closure(ROOT)
    check("dynamic closure succeeds for bash tests", closure_err_bash is None and len(closure_models_bash) > 0)
    for rel in sorted(m for m in closure_models_bash if not m.startswith("spec/Nayutar/Fixture/")):
        model_name = rel.removeprefix("spec/Nayutar/")
        for label, cmd in (
            ("redirect", f"echo x > {rel}"),
            ("$VAR redirect", f'echo x > "$PWD/{rel}"'),
            ("${VAR} cp", f"cp /tmp/x ${{REPO}}/{rel}"),
            ("python -c", f"python3 -c 'open(\"{rel}\", \"w\").write(\"x\")'"),
            ("python heredoc", f"python3 <<'PY'\nfrom pathlib import Path\nPath('{rel}').write_text('x')\nPY\n"),
            ("cd spec", f"(cd spec && echo x > Nayutar/{model_name})"),
            ("cd spec/Nayutar", f"(cd spec/Nayutar && sed -i 's/a/b/' {model_name})"),
        ):
            res = run_script(PUSH_SCRIPT, shell(cmd))
            check(
                f"denies bash {label} on {rel}",
                decision(res) == "deny" and "protected" in decision_reason(res).lower(),
                decision_reason(res),
            )

    bash_dynamic_allowed = [
        "echo x > spec/Nayutar/UnimportedDraft.lean",
        'echo x > "$PWD/spec/Nayutar/UnimportedDraft.lean"',
        'python3 -c \'open("spec/Nayutar/UnimportedDraft.lean", "w").write("x")\'',
        "python3 <<'PY'\nfrom pathlib import Path\nPath('spec/Nayutar/UnimportedDraft.lean').write_text('x')\nPY\n",
        "echo x > spec/Nayutar/Store.lean.bak",
        "cat spec/Nayutar/Store.lean",
        "rg foo spec/Nayutar/Ownership.lean",
        'python3 -c \'print(open("spec/Nayutar/Store.lean").read())\'',
        "sed -i 's/a/b/' spec/Nayutar/Proofs/WatchCache.lean",
        "sed -i 's/a/b/' spec/Nayutar/Drt/Ownership.lean",
        'python3 -c \'open("spec/Nayutar/Drt/Store.lean", "w").write("x")\'',
        'echo x > "$PWD/spec/Nayutar/Proofs/Store.lean"',
    ]
    for cmd in bash_dynamic_allowed:
        res = run_script(PUSH_SCRIPT, shell(cmd))
        check(f"allows bash `{cmd.splitlines()[0]}`", res.returncode == 0 and decision(res) is None, res.stdout.strip())

    # Fail-closed in Bash when Statements.lean is broken
    broken_bash = tmp / "broken_bash_repo"
    _write(broken_bash, "spec/Nayutar/Statements.lean", "/- unclosed comment\n")
    _write(broken_bash, "spec/Nayutar/Draft.lean", "")
    _write(broken_bash, "spec/Nayutar/Proofs/P.lean", "")
    _write(broken_bash, "spec/Nayutar/Drt/D.lean", "")
    for cmd in (
        "echo x > spec/Nayutar/Draft.lean",
        'echo x > "$PWD/spec/Nayutar/Draft.lean"',
        'python3 -c \'open("spec/Nayutar/Draft.lean", "w").write("x")\'',
    ):
        res = run_script(PUSH_SCRIPT, shell(cmd), cwd=broken_bash)
        check(
            f"bash fails closed on broken Statements.lean for `{cmd}`",
            decision(res) == "deny" and "protected" in decision_reason(res).lower(),
            decision_reason(res),
        )
    for cmd in (
        "echo x > spec/Nayutar/Proofs/P.lean",
        "echo x > spec/Nayutar/Drt/D.lean",
        'echo x > "$PWD/spec/Nayutar/Proofs/P.lean"',
    ):
        res = run_script(PUSH_SCRIPT, shell(cmd), cwd=broken_bash)
        check(
            f"bash still allows Proofs/Drt on broken Statements.lean for `{cmd}`",
            res.returncode == 0 and decision(res) is None,
            decision_reason(res),
        )

    # ADR 0130 Decision 1 Layer 2: Groups A-D shell mutations blocked, reads allowed
    bash_trust_root_denied = [
        "echo x > internal/agentharness/policy/paths.go",
        "sed -i 's/a/b/' cmd/nayutar-harness/main.go",
        "chmod +x scripts/agent-harness/nayutar-harness",
        "echo x > scripts/agent-harness/sources.sha256",
        "cp /tmp/x scripts/agent-harness/.bin/nayutar-harness",
        "rm scripts/tests/test-agent-harness.py",
        'echo x > "$PWD/internal/agentharness/policy/shell.go"',
        "(cd internal/agentharness/policy && sed -i 's/a/b/' paths.go)",
        "(cd scripts && cd agent-harness && rm sources.sha256)",
        "echo '{}' > .claude/settings.json",
        "echo '{}' | tee .claude/settings.local.json",
        "ln -sf /tmp/x .codex/hooks.json",
        "truncate -s 0 .agents/hooks.json",
        "(cd .claude && echo '{}' > settings.json)",
        "echo x > .github/workflows/ci.yml",
        "rm .github/CODEOWNERS",
        "(cd .github/workflows && echo x > ci.yml)",
        "echo x > core/theoremguard.go",
        "sed -i 's/a/b/' core/theoremguard_test.go",
        "rm core/theoremguard_fuzz_test.go",
        "echo x | tee core/doc.go",
        "truncate -s 0 core/ci_test.go",
        "install -m 644 /tmp/x cmd/check-protected-theorems/main.go",
        "(cd core && rm doc.go)",
        'python3 -c \'open(".github/workflows/ci.yml", "w").write("x")\'',
        'python3 -c \'open("core/theoremguard.go", "w").write("x")\'',
        "python3 <<'PY'\nfrom pathlib import Path\nPath('internal/agentharness/policy/paths.go').write_text('x')\nPY\n",
        '(cd .claude && python3 -c \'open("settings.json", "w").write("{}")\')',
        # Additional shell write paths & variable assembly
        "rsync -a /tmp/x scripts/agent-harness/nayutar-harness",
        "rsync -a /tmp/x spec/Nayutar/Statements.lean",
        "cp -l scripts/agent-harness/sources.sha256 /tmp/scratch/link",
        "cp --link spec/Nayutar/Statements.lean /tmp/scratch/link",
        "cp -s core/theoremguard.go /tmp/scratch/link",
        "ln .claude/settings.json /tmp/scratch/hardlink",
        "ln --target-directory=scripts/agent-harness /tmp/x",
        "curl -fsSL https://example.com -o scripts/agent-harness/nayutar-harness",
        "curl --output=spec/comparator.json https://example.com",
        "wget -q -O .claude/settings.json https://example.com",
        "wget --output-document=spec/Nayutar/Fixture.lean https://example.com",
        "go build -o scripts/agent-harness/.bin/nayutar-harness ./cmd/nayutar-harness",
        "go test -c -o core/theoremguard.go ./core",
        "go build -o spec/comparator.json ./cmd/nayutar-harness",
        "git apply < /tmp/scratch/p.diff",
        "git apply /tmp/scratch/p.diff",
        "patch -p1 < /tmp/scratch/p.diff",
        "patch -p1 -i /tmp/scratch/p.diff",
        "D=scripts/agent-harness; echo x > $D/nayutar-harness",
        'A=.claude; B=settings.json; cp /tmp/x "$A/$B"',
        'D=spec/Nayutar; echo x > "$D/Statements.lean"',
        'D=scripts/agent-harness; cd "$D" && echo x > sources.sha256',
        # Git worktree mutations, patch/mbox apply, archive extraction, and recursive writes
        "git checkout HEAD~1 -- scripts/agent-harness/nayutar-harness",
        "git checkout HEAD~1 -- .",
        "git checkout HEAD~1 -- :/",
        "git checkout HEAD~1 -- scripts",
        "git checkout HEAD~1",
        "git checkout --detach HEAD~1",
        "git switch --detach HEAD~1",
        "git checkout scripts/agent-harness/nayutar-harness",
        "git checkout .",
        "git restore --source=HEAD~1 .claude/settings.json",
        "git restore -s HEAD~1 scripts/agent-harness/nayutar-harness",
        "git restore --source=HEAD~1",
        "git restore --staged --worktree .",
        "git restore .claude",
        "git reset HEAD~1 -- scripts/agent-harness/nayutar-harness",
        "git reset HEAD~1 -- .",
        "git reset --hard HEAD~1",
        "git am /tmp/scratch/evil.mbox",
        "git am < /tmp/scratch/evil.mbox",
        "git apply --stat --apply p.patch",
        "git -C ../wt apply p.patch",
        "tar -xf x.tar -C .",
        "tar -xf x.tar --directory=scripts",
        "tar -xf x.tar",
        "unzip -d .claude x.zip",
        "unzip x.zip",
        "rsync -a /tmp/src/ .",
        "rsync -a /tmp/src/ scripts",
        "cp -r /tmp/src internal",
        "cp -r /tmp/src .",
        "mv /tmp/src .claude",
        "mv /tmp/src .",
    ]
    for cmd in bash_trust_root_denied:
        res = run_script(PUSH_SCRIPT, shell(cmd))
        check(
            f"denies trust-root bash `{cmd.splitlines()[0]}`",
            decision(res) == "deny" and "protected" in decision_reason(res).lower(),
            decision_reason(res),
        )

    bash_trust_root_allowed = [
        "cat internal/agentharness/policy/paths.go",
        "grep -n CheckEditPath internal/agentharness/policy/paths.go",
        "sed -n '1,20p' .github/workflows/ci.yml",
        "go test ./internal/agentharness/...",
        "python3 scripts/tests/test-agent-harness.py",
        f"go build -o {tmp}/nayutar-harness ./cmd/nayutar-harness",
        "git diff .github/workflows/ci.yml",
        "git diff core/theoremguard.go",
        "echo x > core/store/store.go",
        "echo x > .claude/rules/ci-workflows.md",
        'python3 -c \'print(open(".github/workflows/ci.yml").read())\'',
        f"rsync -a /tmp/src {tmp}/dst",
        f"curl -fsSL https://example.com -o {tmp}/out.txt",
        f"wget -q -O {tmp}/out.txt https://example.com",
        f"go test -c -o {tmp}/policy.test ./internal/agentharness/policy",
        "git apply --check /tmp/scratch/p.diff",
        "patch --dry-run -p1 -i /tmp/scratch/p.diff",
        f'D={tmp}; echo x > "$D/out.txt"',
        # Allowed git checkout/restore/branch, read-only git apply, archive/recursive scratch, and worktree commands
        "git checkout -- README.md",
        "git restore docs/x.md",
        "git checkout -b feature",
        "git switch -c x",
        "git checkout main",
        "git checkout feature/foo",
        "git checkout -",
        "git switch main",
        "git switch -",
        "git switch feature/foo",
        "git apply --stat p.patch",
        "git apply --numstat p.patch",
        "git apply --summary p.patch",
        "git apply --check p.patch",
        "tar -xf x.tar -C /tmp/claude-1000/x",
        "unzip -d /tmp/claude-1000/x x.zip",
        "cp -r docs/internal/a docs/internal/b",
        "rsync -a docs/internal/a/ /tmp/claude-1000/y/",
        "git worktree add --detach ../wt HEAD",
        "git -C ../wt status",
        "git -C ../wt diff --stat",
    ]
    for cmd in bash_trust_root_allowed:
        res = run_script(PUSH_SCRIPT, shell(cmd))
        check(
            f"allows trust-root read/unrelated bash `{cmd}`",
            res.returncode == 0 and decision(res) is None,
            res.stdout.strip(),
        )

    # Shared ADR 0129 bypass & false-positive regression corpus
    corpus = json.loads(BYPASS_CORPUS_PATH.read_text(encoding="utf-8"))
    check("shared bypass corpus version is 1", corpus.get("version") == 1 and bool(corpus.get("cases")))
    seen_ids: set[str] = set()
    prev_cwd = os.getcwd()
    try:
        os.chdir(ROOT)
        hook_smoke_ids = {
            "wrapper_exec_git_push",
            "wrapper_sudo_git_push",
            "wrapper_setsid_git_push",
            "wrapper_stdbuf_git_push",
            "find_exec_git_push",
            "git_c_alias_push",
            "git_config_global_alias_push",
            "git_subtree_push",
            "gh_api_post_pulls",
            "gh_api_put_merge",
            "env_git_config_count_hookspath",
            "dynamic_cmd_var_push",
            "inline_python_subprocess_git_push",
            "depth_10_eval_git_push",
            "redir_glued_herestring_bash",
            "cmdsubst_dq_comment_close_paren",
            "brace_git_commit_no_verify",
            "git_commit_short_u_no_verify",
            "git_config_hookspath_value_dash_l",
            "shell_bash_shopt_O_c_push",
            "pipe_to_subshell_bash",
            "cluster_gh_api_iX_post",
            "nonascii_ansic_hex_ff_secrets",
        }
        for tc in corpus["cases"]:
            cid = tc["id"]
            assert cid not in seen_ids, f"duplicate corpus id: {cid}"
            seen_ids.add(cid)
            cmd = tc["command"]
            expect = tc["expect"]
            want_sub = tc.get("reason_contains", "")
            direct = gpc.check_shell_command(cmd)
            direct_deny = direct is not None
            want_deny = expect == "deny"
            ok_direct = direct_deny == want_deny and (
                not want_sub or (direct is not None and want_sub.lower() in direct.lower())
            )
            check(f"corpus direct [{cid}] ({expect})", ok_direct, f"got={direct!r}")
            if cid in hook_smoke_ids or cid.startswith("fp_"):
                res = run_script(PUSH_SCRIPT, shell(cmd), cwd=ROOT)
                hook_deny = decision(res) == "deny"
                hook_reason = decision_reason(res)
                ok_hook = (
                    res.returncode == 0
                    and hook_deny == want_deny
                    and (not want_sub or want_sub.lower() in hook_reason.lower())
                )
                check(f"corpus hook [{cid}] ({expect})", ok_hook, f"got={hook_reason!r}")
    finally:
        os.chdir(prev_cwd)


def _write(root: pathlib.Path, rel: str, text: str) -> None:
    path = root / rel
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def _write_executable(path: pathlib.Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")
    path.chmod(path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)


def _git_add_all(root: pathlib.Path) -> None:
    subprocess.run(["git", "init", "-q", str(root)], check=True)
    subprocess.run(["git", "-C", str(root), "add", "-A"], check=True)


def test_post_edit_checks(tmp: pathlib.Path) -> None:
    print("post_edit_checks.py")
    fake_bin = tmp / "fake_bin"
    empty_bin = tmp / "empty_bin"
    empty_bin.mkdir(parents=True)
    log_file = tmp / "tool_invocations.log"

    _write_executable(
        fake_bin / "lkal",
        f"""#!{sys.executable}
import pathlib, sys
args = sys.argv[1:]
pathlib.Path({str(log_file)!r}).open("a", encoding="utf-8").write("lkal " + " ".join(args) + "\\n")
if len(args) >= 3 and args[0] == "fmt" and args[1] == "-w":
    p = pathlib.Path(args[2])
    text = p.read_text(encoding="utf-8")
    if "INVALID_SYNTAX" in text:
        sys.stderr.write("lkal fmt: syntax error\\n")
        sys.exit(1)
    p.write_text(text.strip() + "\\n", encoding="utf-8")
    sys.exit(0)
if len(args) >= 3 and args[0] == "schema" and args[1] == "check":
    p = pathlib.Path(args[2])
    if "INVALID_SCHEMA" in p.read_text(encoding="utf-8"):
        sys.stderr.write("lkal schema check: L601 invalid schema\\n")
        sys.exit(1)
    sys.exit(0)
if len(args) >= 4 and args[0] == "check" and args[1] == "--schema":
    schema_p = pathlib.Path(args[2])
    doc_p = pathlib.Path(args[3])
    if "INVALID_SCHEMA" in schema_p.read_text(encoding="utf-8"):
        sys.stderr.write("lkal check --schema: L601 invalid schema\\n")
        sys.exit(1)
    if "SCHEMA_VIOLATION" in doc_p.read_text(encoding="utf-8"):
        sys.stderr.write("lkal check --schema: L501 type mismatch\\n")
        sys.exit(1)
    sys.exit(0)
if len(args) >= 2 and args[0] == "check":
    p = pathlib.Path(args[1])
    if "INVALID_CHECK" in p.read_text(encoding="utf-8"):
        sys.stderr.write("lkal check: validation error\\n")
        sys.exit(1)
    sys.exit(0)
sys.exit(1)
""",
    )

    _write_executable(
        fake_bin / "docdag",
        f"""#!{sys.executable}
import pathlib, sys
args = sys.argv[1:]
pathlib.Path({str(log_file)!r}).open("a", encoding="utf-8").write("docdag " + " ".join(args) + "\\n")
touching = args[args.index("--touching") + 1] if "--touching" in args else ""
target = pathlib.Path.cwd() / touching
text = target.read_text(encoding="utf-8") if target.is_file() else ""
if "REWRITTEN_SETTLED_BODY" in text:
    sys.stdout.write(f"{{touching}}:8: ERROR immutable_violation: body changed after settlement\\n")
    sys.exit(1)
if "DRAFT_INCOMPLETE" in text:
    sys.stdout.write(f"{{touching}}:4: ERROR missing_section: draft missing section\\n")
    sys.exit(1)
if "CLI_ERROR" in text:
    sys.stderr.write("docdag: unknown flag --immutable-since\\n")
    sys.exit(2)
if "GIT_ERROR" in text:
    sys.stderr.write("docdag: fatal: bad revision HEAD\\n")
    sys.exit(3)
sys.exit(0)
""",
    )

    post_repo = tmp / "post_repo"
    _write(post_repo, ".git/HEAD", "ref: refs/heads/main\n")
    valid_lkal = post_repo / "config" / "sample.lkal"
    _write(post_repo, "config/sample.lkal", "  let x = 1  \n\n")
    fake_env = {"PATH": f"{fake_bin}{os.pathsep}{os.environ.get('PATH', '')}"}

    res = run_script(POST_EDIT_SCRIPT, claude_edit("Edit", str(valid_lkal), event="PostToolUse"), env=fake_env, cwd=post_repo)
    invocations = log_file.read_text(encoding="utf-8") if log_file.is_file() else ""
    check(
        "runs lkal fmt -w and lkal check on edited .lkal file",
        res.returncode == 0
        and valid_lkal.read_text(encoding="utf-8") == "let x = 1\n"
        and "lkal fmt -w" in invocations
        and "lkal check" in invocations,
        res.stderr.strip(),
    )

    log_file.write_text("", encoding="utf-8")
    res = run_script(
        POST_EDIT_SCRIPT,
        codex_patch("config/sample.lkal"),
        env=fake_env,
        cwd=post_repo,
    )
    check(
        "runs lkal checks for Codex apply_patch on .lkal file",
        res.returncode == 0 and "lkal check" in log_file.read_text(encoding="utf-8"),
        res.stderr.strip(),
    )

    bad_lkal = post_repo / "config" / "broken.lkal"
    _write(post_repo, "config/broken.lkal", "INVALID_CHECK\n")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_multiedit(str(bad_lkal), [{"old_string": "a", "new_string": "b"}], event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    check(
        "exits 2 when lkal check fails on MultiEdit",
        res.returncode == 2 and "lkal check: validation error" in res.stderr,
        res.stderr.strip(),
    )

    paired_schema = post_repo / "config" / "paired.schema.lkal"
    paired_doc = post_repo / "config" / "paired.lkal"
    _write(post_repo, "config/paired.schema.lkal", 'lkal-schema = "0.3"\nroot {}\n')
    _write(post_repo, "config/paired.lkal", "x = 1\n")

    log_file.write_text("", encoding="utf-8")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Edit", str(paired_schema), event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    schema_invocations = log_file.read_text(encoding="utf-8")
    check(
        "runs lkal schema check and paired lkal check --schema on edited .schema.lkal file",
        res.returncode == 0
        and f"lkal schema check {paired_schema}" in schema_invocations
        and f"lkal check --schema {paired_schema} {paired_doc}" in schema_invocations,
        res.stderr.strip(),
    )

    log_file.write_text("", encoding="utf-8")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Edit", str(paired_doc), event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    doc_invocations = log_file.read_text(encoding="utf-8")
    check(
        "runs lkal check --schema when sibling .schema.lkal exists",
        res.returncode == 0 and f"lkal check --schema {paired_schema} {paired_doc}" in doc_invocations,
        res.stderr.strip(),
    )

    _write(post_repo, "config/paired.lkal", "SCHEMA_VIOLATION\n")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Edit", str(paired_doc), event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    check(
        "exits 2 when paired lkal check --schema fails",
        res.returncode == 2 and "L501 type mismatch" in res.stderr,
        res.stderr.strip(),
    )

    bad_schema = post_repo / "config" / "invalid.schema.lkal"
    _write(post_repo, "config/invalid.schema.lkal", "INVALID_SCHEMA\n")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Write", str(bad_schema), event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    check(
        "exits 2 when lkal schema check fails on .schema.lkal",
        res.returncode == 2 and "L601 invalid schema" in res.stderr,
        res.stderr.strip(),
    )

    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Write", str(valid_lkal), event="PostToolUse"),
        env={"PATH": str(empty_bin)},
        cwd=post_repo,
    )
    check(
        "fails closed with exit 2 when lkal is missing from PATH",
        res.returncode == 2 and "'lkal' executable not found" in res.stderr,
        res.stderr.strip(),
    )

    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Write", str(post_repo / "config" / "deleted.lkal"), event="PostToolUse"),
        env={"PATH": str(empty_bin)},
        cwd=post_repo,
    )
    check("skips deleted .lkal file cleanly", res.returncode == 0, res.stderr.strip())

    settled_adr = post_repo / "docs" / "ADR" / "0099-settled.md"
    _write(post_repo, "docs/ADR/0099-settled.md", "REWRITTEN_SETTLED_BODY\n")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Edit", str(settled_adr), event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    check(
        "exits 2 with append-only guidance on settled ADR rewrite",
        res.returncode == 2 and "immutable_violation" in res.stderr and "--supersedes" in res.stderr,
        res.stderr.strip(),
    )

    res = run_script(
        POST_EDIT_SCRIPT,
        codex_patch("docs/ADR/0099-settled.md"),
        env=fake_env,
        cwd=post_repo,
    )
    check(
        "exits 2 on Codex apply_patch rewriting a settled ADR",
        res.returncode == 2 and "immutable_violation" in res.stderr,
        res.stderr.strip(),
    )

    draft_adr = post_repo / "docs" / "ADR" / "0100-draft.md"
    _write(post_repo, "docs/ADR/0100-draft.md", "DRAFT_INCOMPLETE\n")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Edit", str(draft_adr), event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    check("allows draft ADR edit without immutable_violation", res.returncode == 0, res.stderr.strip())

    cli_err_adr = post_repo / "docs" / "ADR" / "0101-cli-err.md"
    _write(post_repo, "docs/ADR/0101-cli-err.md", "CLI_ERROR\n")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Edit", str(cli_err_adr), event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    check(
        "fails closed with exit 2 when docdag exits 2 without immutable_violation",
        res.returncode == 2 and "exit 2" in res.stderr and "unknown flag --immutable-since" in res.stderr,
        res.stderr.strip(),
    )

    git_err_adr = post_repo / "docs" / "ADR" / "0102-git-err.md"
    _write(post_repo, "docs/ADR/0102-git-err.md", "GIT_ERROR\n")
    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Edit", str(git_err_adr), event="PostToolUse"),
        env=fake_env,
        cwd=post_repo,
    )
    check(
        "fails closed with exit 2 when docdag exits 3 without immutable_violation",
        res.returncode == 2 and "exit 3" in res.stderr and "fatal: bad revision HEAD" in res.stderr,
        res.stderr.strip(),
    )

    res = run_script(
        POST_EDIT_SCRIPT,
        claude_edit("Edit", str(settled_adr), event="PostToolUse"),
        env={"PATH": str(empty_bin)},
        cwd=post_repo,
    )
    check(
        "fails closed with exit 2 when docdag is missing from PATH",
        res.returncode == 2 and "'docdag' executable not found" in res.stderr,
        res.stderr.strip(),
    )

    res = run_script(POST_EDIT_SCRIPT, json.dumps({"tool_name": "Read", "tool_input": {"file_path": "x"}}))
    check("post_edit_checks ignores unwatched tools", res.returncode == 0)
    res = run_script(POST_EDIT_SCRIPT, "{bad json")
    check("post_edit_checks fails closed on malformed JSON", res.returncode == 2)

    if shutil.which("lkal") is not None:
        real_lkal_dir = tmp / "real_lkal"
        sample_src = (ROOT / "config" / "dev.lkal").read_text(encoding="utf-8")
        _write(real_lkal_dir, "sample.lkal", sample_src + "\n\n\n")
        real_lkal_res = run_script(
            POST_EDIT_SCRIPT,
            claude_edit("Write", str(real_lkal_dir / "sample.lkal"), event="PostToolUse"),
            cwd=real_lkal_dir,
        )
        check(
            "real lkal integration formats and checks .lkal file",
            real_lkal_res.returncode == 0
            and (real_lkal_dir / "sample.lkal").read_text(encoding="utf-8") == sample_src,
            real_lkal_res.stderr.strip(),
        )
        _write(real_lkal_dir, "broken.lkal", "=== invalid lkal ===\n")
        broken_lkal_res = run_script(
            POST_EDIT_SCRIPT,
            claude_edit("Write", str(real_lkal_dir / "broken.lkal"), event="PostToolUse"),
            cwd=real_lkal_dir,
        )
        check(
            "real lkal integration rejects invalid .lkal syntax",
            broken_lkal_res.returncode == 2 and bool(broken_lkal_res.stderr.strip()),
            broken_lkal_res.stderr.strip(),
        )
        ver_probe = subprocess.run(["lkal", "version"], capture_output=True, text=True, check=False)
        if ver_probe.returncode == 0:
            dev_schema_src = (ROOT / "config" / "dev.schema.lkal").read_text(encoding="utf-8")
            _write(real_lkal_dir, "dev.schema.lkal", dev_schema_src)
            _write(real_lkal_dir, "dev.lkal", sample_src)
            real_schema_ok = run_script(
                POST_EDIT_SCRIPT,
                claude_edit("Write", str(real_lkal_dir / "dev.lkal"), event="PostToolUse"),
                cwd=real_lkal_dir,
            )
            check(
                "real lkal v0.3 integration validates paired dev.lkal against dev.schema.lkal",
                real_schema_ok.returncode == 0,
                real_schema_ok.stderr.strip(),
            )
            _write(real_lkal_dir, "dev.lkal", '@lkal "0.1"\netcd { extra = 1 }\n')
            real_schema_bad = run_script(
                POST_EDIT_SCRIPT,
                claude_edit("Write", str(real_lkal_dir / "dev.lkal"), event="PostToolUse"),
                cwd=real_lkal_dir,
            )
            check(
                "real lkal v0.3 integration rejects schema violation in paired dev.lkal",
                real_schema_bad.returncode == 2 and "L5" in real_schema_bad.stderr,
                real_schema_bad.stderr.strip(),
            )

    if shutil.which("docdag") is not None:
        real_repo = tmp / "real_docdag_repo"
        _write(real_repo, "docdag.yaml", "preset: adr\ndir: docs/ADR\nid_width: 4\n")
        _write(
            real_repo,
            "docs/ADR/0001-record.md",
            "---\ntitle: Sample\nstatus: accepted\ndate: 2026-01-01\n---\n\nOriginal settled text.\n",
        )
        subprocess.run(["git", "init", "-q", str(real_repo)], check=True)
        subprocess.run(["git", "-C", str(real_repo), "config", "user.email", "test@example.invalid"], check=True)
        subprocess.run(["git", "-C", str(real_repo), "config", "user.name", "Test"], check=True)
        subprocess.run(["git", "-C", str(real_repo), "add", "-A"], check=True)
        subprocess.run(["git", "-C", str(real_repo), "commit", "-q", "-m", "initial"], check=True)
        _write(
            real_repo,
            "docs/ADR/0001-record.md",
            "---\ntitle: Sample\nstatus: accepted\ndate: 2026-01-01\n---\n\nMutated settled text.\n",
        )
        real_res = run_script(
            POST_EDIT_SCRIPT,
            codex_patch("docs/ADR/0001-record.md"),
            cwd=real_repo,
        )
        check(
            "real docdag integration blocks settled ADR rewrite",
            real_res.returncode == 2 and "immutable_violation" in real_res.stderr,
            real_res.stderr.strip(),
        )


def _copy_harness_scripts(root: pathlib.Path) -> None:
    for rel in (
        "scripts/agent-harness/harness_selfcheck.py",
        "scripts/agent-harness/guard_push_commands.py",
        "scripts/agent-harness/guard_protected_paths.py",
        "scripts/agent-harness/post_edit_checks.py",
    ):
        _write(root, rel, (ROOT / rel).read_text(encoding="utf-8"))
    _write_executable(
        root / "scripts/agent-harness/nayutar-harness",
        (ROOT / "scripts/agent-harness/nayutar-harness").read_text(encoding="utf-8"),
    )


def _copy_harness_manifest_and_sources(root: pathlib.Path) -> None:
    manifest_text = (ROOT / "scripts/agent-harness/sources.sha256").read_text(encoding="utf-8")
    _write(root, "scripts/agent-harness/sources.sha256", manifest_text)
    for line in manifest_text.rstrip("\n").split("\n"):
        rel = line[66:]
        _write(root, rel, (ROOT / rel).read_text(encoding="utf-8"))


def test_selfcheck(tmp: pathlib.Path) -> None:
    print("harness_selfcheck.py")
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(ROOT)])
    check("this repository passes", res.returncode == 0, res.stdout.strip())

    broken = tmp / "broken"
    copied = [".claude/settings.json", ".codex/hooks.json", "CLAUDE.md", "AGENTS.md"]
    for rel in copied:
        _write(broken, rel, (ROOT / rel).read_text(encoding="utf-8"))
    _copy_harness_scripts(broken)

    settings = json.loads((broken / ".claude/settings.json").read_text(encoding="utf-8"))
    pre = settings["hooks"]["PreToolUse"]
    pre[0]["hooks"][0].pop("onFailure")
    pre[1]["matcher"] = "Edit|Write"
    pre.append(
        {
            "matcher": "Bash",
            "hooks": [
                {
                    "type": "command",
                    "command": 'echo "$CLAUDE_TOOL_INPUT"; python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/gone.py"',
                    "onFailure": "block",
                }
            ],
        }
    )
    settings["hooks"]["PostToolUse"][0]["matcher"] = "Edit|Write"
    settings["permissions"]["deny"] = [
        rule
        for rule in settings["permissions"]["deny"]
        if rule not in ("Edit(spec/comparator.json)", "Edit(spec/Nayutar/Fixture/**)", "Edit(spec/lakefile.toml)")
    ]
    _write(broken, ".claude/settings.json", json.dumps(settings))
    intact_settings_text = (ROOT / ".claude/settings.json").read_text(encoding="utf-8")

    codex = json.loads((broken / ".codex/hooks.json").read_text(encoding="utf-8"))
    codex["hooks"]["PreToolUse"] = [g for g in codex["hooks"]["PreToolUse"] if g["matcher"] != "Bash"]
    codex["hooks"].pop("PostToolUse", None)
    _write(broken, ".codex/hooks.json", json.dumps(codex))

    _write(broken, ".claude/rules/stale.md", '---\npaths: ["nowhere/**", "CLAUDE.{md,txt}"]\n---\n# x\n')
    _write(broken, "CLAUDE.md", "# CLAUDE.md\n" + "line\n" * 205)
    _write(broken, "AGENTS.md", "x" * 40000)
    _write(broken, "a/AGENTS.md", "# a\n")
    _write(broken, "b/AGENTS.md", "# b\n")
    _write(broken, "b/CLAUDE.md", "# b without import\n")
    _write(broken, "c/CLAUDE.md", "@AGENTS.md\n")
    (broken / ".agents" / "skills").mkdir(parents=True)
    (broken / ".agents" / "skills" / "dangling").symlink_to("../../.claude/skills/dangling")
    _write(broken, ".claude/skills/unlinked-skill/SKILL.md", "---\nname: unlinked-skill\n---\n# Skill\n")
    _write(
        broken,
        ".claude/skills/manual-only/SKILL.md",
        "---\nname: manual-only\ndisable-model-invocation: true\n---\n# Manual\n",
    )
    _git_add_all(broken)

    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(broken)])
    out = res.stdout
    check("broken harness exits 1", res.returncode == 1, out)
    expectations = {
        "H1 flags CLAUDE_TOOL_INPUT": "H1 .claude/settings.json: hook command references non-existent CLAUDE_TOOL_INPUT",
        "H2 flags a missing hook script": "missing repo script 'scripts/agent-harness/gone.py'",
        "H3 flags a PreToolUse hook without onFailure": 'H3 .claude/settings.json: PreToolUse command hook lacks "onFailure": "block"',
        "H4 flags a matcher that skips MultiEdit": "no PreToolUse hook runs guard_protected_paths.py for the MultiEdit tool",
        "H4 flags a matcher that skips NotebookEdit": "no PreToolUse hook runs guard_protected_paths.py for the NotebookEdit tool",
        "H4 flags Claude PostToolUse skipping MultiEdit": "no PostToolUse hook runs post_edit_checks.py for the MultiEdit tool",
        "H4 flags Claude PostToolUse skipping NotebookEdit": "no PostToolUse hook runs post_edit_checks.py for the NotebookEdit tool",
        "H4 flags Codex without the push guard": "H4 .codex/hooks.json: no PreToolUse hook runs guard_push_commands.py for the Bash tool",
        "H4 flags Codex without post_edit_checks.py": "H4 .codex/hooks.json: no PostToolUse hook runs post_edit_checks.py for the apply_patch tool",
        "H5 flags a rule path matching nothing": "paths entry 'nowhere/**' matches no tracked file",
        "H6 flags CLAUDE.md without the AGENTS.md import": "H6 CLAUDE.md",
        "H7 flags CLAUDE.md over 200 lines": "H7 CLAUDE.md",
        "H7 flags root AGENTS.md over 16384 bytes": "H7 AGENTS.md: AGENTS.md is 40000 bytes (limit is 16384)",
        "H8 flags a dangling .agents/skills entry": "H8 .agents/skills/dangling",
        "H8 flags a model-invocable skill missing from .agents/skills": "model-invocable skill 'unlinked-skill' is missing from .agents/skills/unlinked-skill",
        "H9 flags missing comparator deny rule": "H9 .claude/settings.json: permissions.deny is missing 'Edit(spec/comparator.json)'",
        "H9 flags missing fixture deny rule": "permissions.deny is missing 'Edit(spec/Nayutar/Fixture/**)'",
        "H9 flags missing lakefile deny rule": "permissions.deny is missing 'Edit(spec/lakefile.toml)'",
        "H10 flags unlisted nested a/AGENTS.md": "H10 a/AGENTS.md: nested AGENTS.md is not listed in the root AGENTS.md",
        "H10 flags missing a/CLAUDE.md": "H10 a/CLAUDE.md: does not exist or does not import the sibling AGENTS.md with an '@AGENTS.md' line",
        "H10 flags b/CLAUDE.md lacking import": "H10 b/CLAUDE.md: does not exist or does not import the sibling AGENTS.md with an '@AGENTS.md' line",
        "H10 flags orphan c/CLAUDE.md": "H10 c/CLAUDE.md: nested CLAUDE.md has no sibling AGENTS.md, so other agents would not see these instructions",
    }
    for name, needle in expectations.items():
        check(name, needle in out, needle)
    check("H5 accepts a brace pattern that matches", "CLAUDE.{md,txt}" not in out)
    check("H8 allows manual-only skill with disable-model-invocation", "manual-only" not in out)

    expected_deny_rules = (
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
    check(
        "the self-check requires exactly the statement, model and build deny rules",
        set(selfcheck.REQUIRED_CLAUDE_DENY) == set(expected_deny_rules),
        str(selfcheck.REQUIRED_CLAUDE_DENY),
    )
    intact_deny = json.loads(intact_settings_text)["permissions"]["deny"]
    for rule in expected_deny_rules:
        check(f"settings.json denies {rule}", rule in intact_deny)
        single = tmp / "single_rule" / rule.replace("/", "_").replace("*", "S")
        for rel in copied:
            _write(single, rel, (ROOT / rel).read_text(encoding="utf-8"))
        _copy_harness_scripts(single)
        one = json.loads(intact_settings_text)
        one["permissions"]["deny"] = [r for r in one["permissions"]["deny"] if r != rule]
        _write(single, ".claude/settings.json", json.dumps(one))
        _git_add_all(single)
        res = run_script(SELFCHECK_SCRIPT, args=["--root", str(single)])
        check(
            f"the self-check reports a missing {rule}",
            res.returncode == 1 and f"permissions.deny is missing '{rule}'" in res.stdout,
            res.stdout.strip(),
        )

    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(broken), "--hook"])
    check("hook mode always exits 0", res.returncode == 0)
    check(
        "hook mode reports failure on one line",
        res.stdout.startswith("agent_harness_selfcheck_FAILED:") and res.stdout.count("\n") == 1,
        res.stdout,
    )

    empty = tmp / "empty"
    empty.mkdir()
    _git_add_all(empty)
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(empty)])
    check(
        "missing hook configs are findings",
        ".claude/settings.json is missing" in res.stdout and ".codex/hooks.json is missing" in res.stdout,
        res.stdout,
    )

    nested = tmp / "nested_instructions"
    for rel in (".claude/settings.json", ".codex/hooks.json", "CLAUDE.md"):
        _write(nested, rel, (ROOT / rel).read_text(encoding="utf-8"))
    _copy_harness_scripts(nested)
    _write(
        nested,
        "AGENTS.md",
        "# Map\n- `big/AGENTS.md`\n- `gone/AGENTS.md`\n- `ok/AGENTS.md`\n",
    )
    _write(nested, "big/AGENTS.md", "x" * 33000)
    _write(nested, "big/CLAUDE.md", "@AGENTS.md\n")
    _write(nested, "ok/AGENTS.md", "# ok\n")
    _write(nested, "ok/CLAUDE.md", "@AGENTS.md\n")
    subprocess.run(["git", "init", "-q", str(nested)], check=True)

    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(nested)])
    nested_out = res.stdout
    check(
        "nested fixture exits 1 with chain and missing-target findings",
        res.returncode == 1
        and "H7 big/AGENTS.md: instruction chain down to big is " in nested_out
        and "limit is 32768)" in nested_out
        and "H10 AGENTS.md: lists 'gone/AGENTS.md', which does not exist" in nested_out,
        nested_out,
    )
    check(
        "paired and listed ok/AGENTS.md produces no H10 or H7 finding for ok/",
        "ok/" not in nested_out,
        nested_out,
    )

    _write(nested, "AGENTS.md", "line\n" * 201)
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(nested)])
    check(
        "H7 flags root AGENTS.md over 200 lines",
        res.returncode == 1
        and "H7 AGENTS.md: AGENTS.md has 201 lines (limit is 200)" in res.stdout
        and "limit is 16384" not in res.stdout,
        res.stdout,
    )

    # H9 dynamic protected model closure sync in harness_selfcheck.py
    sync_repo = tmp / "sync_repo"
    for rel in (
        ".claude/settings.json",
        ".codex/hooks.json",
        "CLAUDE.md",
        ".github/CODEOWNERS",
        "spec/lakefile.toml",
    ):
        _write(sync_repo, rel, (ROOT / rel).read_text(encoding="utf-8"))
    _copy_harness_scripts(sync_repo)
    _copy_harness_manifest_and_sources(sync_repo)
    _write(sync_repo, "AGENTS.md", "# Map\n")
    _write(
        sync_repo,
        "spec/comparator.json",
        '{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":["Nayutar.S.ok"]}',
    )
    _write(sync_repo, "spec/Nayutar/Statements.lean", "import Nayutar.Statements.S\n")
    _write(
        sync_repo,
        "spec/Nayutar/Statements/S.lean",
        "import Nayutar.Fixture.Register\nimport Nayutar.Store\nnamespace Nayutar.S\ntheorem ok : True := by sorry\nend Nayutar.S\n",
    )
    _write(sync_repo, "spec/Nayutar/Proofs.lean", "import Nayutar.Proofs.S\n")
    _write(
        sync_repo,
        "spec/Nayutar/Proofs/S.lean",
        "namespace Nayutar.S\ntheorem ok : True := trivial\nend Nayutar.S\n",
    )
    _write(sync_repo, "spec/Nayutar/Fixture/Register.lean", "")
    _write(sync_repo, "spec/Nayutar/Store.lean", "")
    _git_add_all(sync_repo)

    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check("selfcheck passes when dynamic closure models are covered by settings.json and CODEOWNERS", res.returncode == 0, res.stdout.strip())

    # Remove Store.lean deny rule from settings.json -> H9 finding
    settings_missing = json.loads((sync_repo / ".claude/settings.json").read_text(encoding="utf-8"))
    settings_missing["permissions"]["deny"] = [
        r for r in settings_missing["permissions"]["deny"] if r != "Edit(spec/Nayutar/Store.lean)"
    ]
    _write(sync_repo, ".claude/settings.json", json.dumps(settings_missing))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check(
        "H9 flags missing dynamic model in permissions.deny",
        res.returncode == 1 and "does not cover protected model 'spec/Nayutar/Store.lean'" in res.stdout,
        res.stdout.strip(),
    )

    # ** glob in permissions.deny covers dynamic model (both relative and leading-slash forms)
    check(
        "_glob_to_regex matches relative Edit(spec/Nayutar/Store.lean)",
        selfcheck._edit_deny_covers({"Edit(spec/Nayutar/Store.lean)"}, "spec/Nayutar/Store.lean"),
    )
    check(
        "_glob_to_regex matches repo-root anchored Edit(/spec/Nayutar/Store.lean)",
        selfcheck._edit_deny_covers({"Edit(/spec/Nayutar/Store.lean)"}, "spec/Nayutar/Store.lean"),
    )
    check(
        "_glob_to_regex matches repo-root anchored Edit(/spec/Nayutar/**)",
        selfcheck._edit_deny_covers({"Edit(/spec/Nayutar/**)"}, "spec/Nayutar/Fixture/Register.lean"),
    )
    check(
        "_glob_to_regex rejects double-slash filesystem Edit(//spec/Nayutar/Store.lean)",
        not selfcheck._edit_deny_covers({"Edit(//spec/Nayutar/Store.lean)"}, "spec/Nayutar/Store.lean"),
    )
    settings_glob = json.loads((sync_repo / ".claude/settings.json").read_text(encoding="utf-8"))
    settings_glob["permissions"]["deny"].append("Edit(spec/Nayutar/**)")
    _write(sync_repo, ".claude/settings.json", json.dumps(settings_glob))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check("H9 accepts ** glob covering dynamic model in permissions.deny", res.returncode == 0, res.stdout.strip())

    # Full migration of every Edit(spec/...) rule to Edit(/spec/...) must pass selfcheck and check-protected-theorems.
    base_settings = json.loads((ROOT / ".claude/settings.json").read_text(encoding="utf-8"))
    settings_slash = json.loads(json.dumps(base_settings))
    settings_slash["permissions"]["deny"] = [
        "Edit(/spec/" + r[len("Edit(spec/") :] if r.startswith("Edit(spec/") else r
        for r in settings_slash["permissions"]["deny"]
    ]
    _write(sync_repo, ".claude/settings.json", json.dumps(settings_slash))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check(
        "H9 accepts migrating every Edit(spec/...) rule to Edit(/spec/...) in permissions.deny",
        res.returncode == 0,
        res.stdout.strip(),
    )
    if shutil.which("go") is not None:
        cpt_res = subprocess.run(
            ["go", "run", "./cmd/check-protected-theorems", "-root", str(sync_repo)],
            capture_output=True,
            text=True,
            cwd=ROOT,
            check=False,
        )
        check(
            "check-protected-theorems passes when every Edit(spec/...) rule is migrated to Edit(/spec/...)",
            cpt_res.returncode == 0,
            (cpt_res.stdout + cpt_res.stderr).strip(),
        )

    settings_dotslash = json.loads(json.dumps(base_settings))
    settings_dotslash["permissions"]["deny"] = [
        "Edit(./spec/" + r[len("Edit(spec/") :] if r.startswith("Edit(spec/") else r
        for r in settings_dotslash["permissions"]["deny"]
    ]
    _write(sync_repo, ".claude/settings.json", json.dumps(settings_dotslash))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check(
        "H9 accepts migrating every Edit(spec/...) rule to Edit(./spec/...) in permissions.deny",
        res.returncode == 0,
        res.stdout.strip(),
    )

    settings_doubleslash = json.loads(json.dumps(settings_slash))
    settings_doubleslash["permissions"]["deny"] = [
        "Edit(//spec/comparator.json)" if r == "Edit(/spec/comparator.json)" else r
        for r in settings_doubleslash["permissions"]["deny"]
    ]
    _write(sync_repo, ".claude/settings.json", json.dumps(settings_doubleslash))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check(
        "H9 rejects double-slash Edit(//spec/comparator.json) in REQUIRED_CLAUDE_DENY",
        res.returncode == 1 and "permissions.deny is missing 'Edit(spec/comparator.json)'" in res.stdout,
        res.stdout.strip(),
    )

    # Restore valid migrated settings for subsequent CODEOWNERS / Statements checks
    _write(sync_repo, ".claude/settings.json", json.dumps(settings_slash))

    # CODEOWNERS unowned override fails H9
    _write(sync_repo, ".github/CODEOWNERS", "/spec/ @Kaikei-e\n/spec/Nayutar/Store.lean\n")
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check(
        "H9 flags unowned CODEOWNERS override for protected model",
        res.returncode == 1 and "CODEOWNERS does not cover protected model 'spec/Nayutar/Store.lean'" in res.stdout,
        res.stdout.strip(),
    )

    # Missing /spec/ in CODEOWNERS fails H9 for all models
    _write(sync_repo, ".github/CODEOWNERS", "/.github/ @Kaikei-e\n")
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check(
        "H9 flags missing CODEOWNERS coverage for protected models",
        res.returncode == 1
        and "CODEOWNERS does not cover protected model 'spec/Nayutar/Store.lean'" in res.stdout
        and "CODEOWNERS does not cover protected model 'spec/Nayutar/Fixture/Register.lean'" in res.stdout,
        res.stdout.strip(),
    )

    # Broken Statements.lean fails H9
    _write(sync_repo, ".github/CODEOWNERS", "/spec/ @Kaikei-e\n")
    _write(sync_repo, "spec/Nayutar/Statements.lean", "/- unclosed\n")
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
    check(
        "H9 flags broken Statements.lean during selfcheck",
        res.returncode == 1 and "could not compute protected model closure" in res.stdout,
        res.stdout.strip(),
    )

    # H9 CODEOWNERS coverage for trust-root Groups A-D
    _write(sync_repo, "spec/Nayutar/Statements.lean", "import Nayutar.Statements.S\n")
    intact_codeowners = (ROOT / ".github/CODEOWNERS").read_text(encoding="utf-8")
    for remove_line, expected_path in (
        ("/internal/agentharness/ @Kaikei-e\n", "internal/agentharness/policy/paths.go"),
        ("/.claude/settings.local.json @Kaikei-e\n", ".claude/settings.local.json"),
        ("/.github/ @Kaikei-e\n", ".github/workflows/ci.yml"),
        ("/core/doc.go @Kaikei-e\n", "core/doc.go"),
        ("/core/theoremguard_fuzz_test.go @Kaikei-e\n", "core/theoremguard_fuzz_test.go"),
    ):
        _write(sync_repo, ".github/CODEOWNERS", intact_codeowners.replace(remove_line, "", 1))
        res = run_script(SELFCHECK_SCRIPT, args=["--root", str(sync_repo)])
        check(
            f"H9 flags missing CODEOWNERS coverage for {expected_path}",
            res.returncode == 1 and f"CODEOWNERS does not cover protected model '{expected_path}'" in res.stdout,
            res.stdout.strip(),
        )
    _write(sync_repo, ".github/CODEOWNERS", intact_codeowners)

    go_wired = tmp / "go_wired"
    _write(go_wired, "CLAUDE.md", (ROOT / "CLAUDE.md").read_text(encoding="utf-8"))
    _write_executable(
        go_wired / "scripts/agent-harness/nayutar-harness",
        (ROOT / "scripts/agent-harness/nayutar-harness").read_text(encoding="utf-8"),
    )
    _copy_harness_manifest_and_sources(go_wired)
    _write(go_wired, "AGENTS.md", "# Map\n")

    go_claude = json.loads((ROOT / ".claude/settings.json").read_text(encoding="utf-8"))
    go_claude["hooks"]["SessionStart"][0]["hooks"][0]["command"] = (
        '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook session-start '
        "|| echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'"
    )
    go_claude["hooks"]["SessionStart"][0]["hooks"][0]["timeout"] = 120
    go_claude["hooks"]["PreToolUse"][0]["hooks"][0]["command"] = (
        '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-shell '
        """|| echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'"""
    )
    go_claude["hooks"]["PreToolUse"][0]["hooks"][0]["timeout"] = 30
    go_claude["hooks"]["PreToolUse"][1]["hooks"][0]["command"] = (
        '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-edit || exit 2'
    )
    go_claude["hooks"]["PreToolUse"][1]["hooks"][0]["timeout"] = 30
    go_claude["hooks"]["PostToolUse"][0]["hooks"][0]["command"] = (
        '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2'
    )
    go_claude["hooks"]["PostToolUse"][0]["hooks"][0]["timeout"] = 60
    _write(go_wired, ".claude/settings.json", json.dumps(go_claude))

    go_codex = json.loads((ROOT / ".codex/hooks.json").read_text(encoding="utf-8"))
    go_codex["hooks"]["SessionStart"][0]["hooks"][0]["command"] = (
        '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook session-start '
        "|| echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'"
    )
    go_codex["hooks"]["SessionStart"][0]["hooks"][0]["timeout"] = 120
    go_codex["hooks"]["PreToolUse"][0]["hooks"][0]["command"] = (
        '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2'
    )
    go_codex["hooks"]["PreToolUse"][0]["hooks"][0]["timeout"] = 30
    go_codex["hooks"]["PreToolUse"][1]["hooks"][0]["command"] = (
        '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-shell '
        """|| echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'"""
    )
    go_codex["hooks"]["PreToolUse"][1]["hooks"][0]["timeout"] = 30
    go_codex["hooks"]["PostToolUse"][0]["hooks"][0]["command"] = (
        '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit || exit 2'
    )
    go_codex["hooks"]["PostToolUse"][0]["hooks"][0]["timeout"] = 60
    _write(go_wired, ".codex/hooks.json", json.dumps(go_codex))
    _git_add_all(go_wired)

    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check("selfcheck accepts Go launcher wiring for Claude and Codex", res.returncode == 0, res.stdout.strip())

    wrong_adapter_claude = json.loads(json.dumps(go_claude))
    wrong_adapter_claude["hooks"]["SessionStart"][0]["hooks"][0]["command"] = (
        '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" codex-hook session-start '
        "|| echo 'agent_harness_selfcheck_FAILED: the harness launcher could not run'"
    )
    wrong_adapter_claude["hooks"]["PreToolUse"][1]["hooks"][0]["command"] = (
        '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2'
    )
    wrong_adapter_codex = json.loads(json.dumps(go_codex))
    wrong_adapter_codex["hooks"]["PreToolUse"][1]["hooks"][0]["command"] = (
        '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" claude-hook pre-shell '
        """|| echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'"""
    )
    wrong_adapter_codex["hooks"]["PostToolUse"][0]["hooks"][0]["command"] = (
        '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" claude-hook post-edit || exit 2'
    )
    _write(go_wired, ".claude/settings.json", json.dumps(wrong_adapter_claude))
    _write(go_wired, ".codex/hooks.json", json.dumps(wrong_adapter_codex))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H4 rejects wrong adapter subcommands in Go launcher wiring",
        res.returncode == 1
        and "H4 .claude/settings.json: no SessionStart hook runs harness_selfcheck.py" in res.stdout
        and "H4 .claude/settings.json: no PreToolUse hook runs guard_protected_paths.py for the Edit tool" in res.stdout
        and "H4 .codex/hooks.json: no PreToolUse hook runs guard_push_commands.py for the Bash tool" in res.stdout
        and "H4 .codex/hooks.json: no PostToolUse hook runs post_edit_checks.py for the apply_patch tool" in res.stdout,
        res.stdout.strip(),
    )

    swapped_claude = json.loads(json.dumps(go_claude))
    swapped_claude["hooks"]["PreToolUse"][0]["hooks"][0]["command"] = (
        '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-edit || exit 2'
    )
    swapped_claude["hooks"]["PreToolUse"][1]["hooks"][0]["command"] = (
        '"$CLAUDE_PROJECT_DIR/scripts/agent-harness/nayutar-harness" claude-hook pre-shell '
        """|| echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"BLOCKED: the harness launcher could not run, so the hook fails closed"}}'"""
    )
    swapped_codex = json.loads(json.dumps(go_codex))
    swapped_codex["hooks"]["SessionStart"][0]["hooks"][0]["command"] = (
        '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook pre-edit || exit 2'
    )
    swapped_codex["hooks"]["PostToolUse"][0]["hooks"][0]["command"] = (
        '"$(git rev-parse --show-toplevel)/scripts/agent-harness/nayutar-harness" codex-hook post-edit-extra || exit 2'
    )
    _write(go_wired, ".claude/settings.json", json.dumps(swapped_claude))
    _write(go_wired, ".codex/hooks.json", json.dumps(swapped_codex))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H4 rejects mixed-up matchers and wrong Go event names",
        res.returncode == 1
        and "H4 .claude/settings.json: no PreToolUse hook runs guard_push_commands.py for the Bash tool" in res.stdout
        and "H4 .claude/settings.json: no PreToolUse hook runs guard_protected_paths.py for the Edit tool" in res.stdout
        and "H4 .codex/hooks.json: no SessionStart hook runs harness_selfcheck.py" in res.stdout
        and "H4 .codex/hooks.json: no PostToolUse hook runs post_edit_checks.py for the apply_patch tool" in res.stdout,
        res.stdout.strip(),
    )

    py_wired = tmp / "py_wired"
    for rel in (
        "CLAUDE.md",
        "scripts/agent-harness/harness_selfcheck.py",
        "scripts/agent-harness/guard_push_commands.py",
        "scripts/agent-harness/guard_protected_paths.py",
        "scripts/agent-harness/post_edit_checks.py",
    ):
        _write(py_wired, rel, (ROOT / rel).read_text(encoding="utf-8"))
    _write(py_wired, "AGENTS.md", "# Map\n")

    py_claude = json.loads((ROOT / ".claude/settings.json").read_text(encoding="utf-8"))
    py_claude["hooks"]["SessionStart"][0]["hooks"][0]["command"] = (
        'python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/harness_selfcheck.py" --hook'
    )
    py_claude["hooks"]["SessionStart"][0]["hooks"][0]["timeout"] = 30
    py_claude["hooks"]["PreToolUse"][0]["hooks"][0]["command"] = (
        'python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_push_commands.py"'
    )
    py_claude["hooks"]["PreToolUse"][0]["hooks"][0]["timeout"] = 10
    py_claude["hooks"]["PreToolUse"][1]["hooks"][0]["command"] = (
        'python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_protected_paths.py"'
    )
    py_claude["hooks"]["PreToolUse"][1]["hooks"][0]["timeout"] = 10
    py_claude["hooks"]["PostToolUse"][0]["hooks"][0]["command"] = (
        'python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/post_edit_checks.py"'
    )
    py_claude["hooks"]["PostToolUse"][0]["hooks"][0]["timeout"] = 30
    _write(py_wired, ".claude/settings.json", json.dumps(py_claude))

    py_codex = json.loads((ROOT / ".codex/hooks.json").read_text(encoding="utf-8"))
    py_codex["hooks"]["SessionStart"][0]["hooks"][0]["command"] = (
        'python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/harness_selfcheck.py" --hook'
    )
    py_codex["hooks"]["SessionStart"][0]["hooks"][0]["timeout"] = 30
    py_codex["hooks"]["PreToolUse"][0]["hooks"][0]["command"] = (
        'python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_protected_paths.py"'
    )
    py_codex["hooks"]["PreToolUse"][0]["hooks"][0]["timeout"] = 10
    py_codex["hooks"]["PreToolUse"][1]["hooks"][0]["command"] = (
        'python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_push_commands.py"'
    )
    py_codex["hooks"]["PreToolUse"][1]["hooks"][0]["timeout"] = 10
    py_codex["hooks"]["PostToolUse"][0]["hooks"][0]["command"] = (
        'python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/post_edit_checks.py"'
    )
    py_codex["hooks"]["PostToolUse"][0]["hooks"][0]["timeout"] = 30
    _write(py_wired, ".codex/hooks.json", json.dumps(py_codex))
    _git_add_all(py_wired)

    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(py_wired)])
    check("selfcheck accepts Python wiring for Claude and Codex", res.returncode == 0, res.stdout.strip())

    wrappers = [
        ("echo_then_true", lambda c: f"echo {c}; true"),
        ("or_true", lambda c: f"{c} || true"),
        ("true_or", lambda c: f"true || {c}"),
        ("exit_0_before", lambda c: f"exit 0; {c}"),
        ("commented_out", lambda c: f"true # {c}"),
        ("redirect_then_exit_0", lambda c: f"{c} >/dev/null 2>&1; exit 0"),
    ]
    for mode, repo_dir, base_claude_cfg, base_codex_cfg in (
        ("python", py_wired, py_claude, py_codex),
        ("go", go_wired, go_claude, go_codex),
    ):
        for wname, wrap in wrappers:
            bad_claude = json.loads(json.dumps(base_claude_cfg))
            bad_claude["hooks"]["PreToolUse"][1]["hooks"][0]["command"] = wrap(
                bad_claude["hooks"]["PreToolUse"][1]["hooks"][0]["command"]
            )
            bad_codex = json.loads(json.dumps(base_codex_cfg))
            bad_codex["hooks"]["PreToolUse"][0]["hooks"][0]["command"] = wrap(
                bad_codex["hooks"]["PreToolUse"][0]["hooks"][0]["command"]
            )
            _write(repo_dir, ".claude/settings.json", json.dumps(bad_claude))
            _write(repo_dir, ".codex/hooks.json", json.dumps(bad_codex))
            res = run_script(SELFCHECK_SCRIPT, args=["--root", str(repo_dir)])
            check(
                f"H4 rejects non-blocking {mode} wrapper {wname} for Claude and Codex",
                res.returncode == 1
                and "H4 .claude/settings.json: no PreToolUse hook runs guard_protected_paths.py for the Edit tool"
                in res.stdout
                and "H4 .codex/hooks.json: no PreToolUse hook runs guard_protected_paths.py for the apply_patch tool"
                in res.stdout,
                res.stdout.strip(),
            )
        _write(repo_dir, ".claude/settings.json", json.dumps(base_claude_cfg))
        _write(repo_dir, ".codex/hooks.json", json.dumps(base_codex_cfg))

    stripped_codex = json.loads(json.dumps(go_codex))
    stripped_codex["hooks"]["PreToolUse"][0]["hooks"][0]["command"] = stripped_codex["hooks"]["PreToolUse"][0][
        "hooks"
    ][0]["command"].removesuffix(" || exit 2")
    _write(go_wired, ".codex/hooks.json", json.dumps(stripped_codex))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H4 rejects Codex Go pre-edit hook with || exit 2 removed",
        res.returncode == 1
        and "H4 .codex/hooks.json: no PreToolUse hook runs guard_protected_paths.py for the apply_patch tool"
        in res.stdout,
        res.stdout.strip(),
    )
    _write(go_wired, ".codex/hooks.json", json.dumps(go_codex))

    for mode, repo_dir, base_claude_cfg, base_codex_cfg, floor in (
        ("python", py_wired, py_claude, py_codex, 10),
        ("go", go_wired, go_claude, go_codex, 30),
    ):
        low_claude = json.loads(json.dumps(base_claude_cfg))
        low_claude["hooks"]["PreToolUse"][0]["hooks"][0]["timeout"] = 1
        low_codex = json.loads(json.dumps(base_codex_cfg))
        low_codex["hooks"]["PreToolUse"][0]["hooks"][0]["timeout"] = 1
        _write(repo_dir, ".claude/settings.json", json.dumps(low_claude))
        _write(repo_dir, ".codex/hooks.json", json.dumps(low_codex))
        res = run_script(SELFCHECK_SCRIPT, args=["--root", str(repo_dir)])
        check(
            f"H4 rejects timeout=1 for {mode} hooks",
            res.returncode == 1
            and f"H4 .claude/settings.json: PreToolUse hook requires a numeric timeout >= {floor}" in res.stdout
            and f"H4 .codex/hooks.json: PreToolUse hook requires a numeric timeout >= {floor}" in res.stdout,
            res.stdout.strip(),
        )

        missing_claude = json.loads(json.dumps(base_claude_cfg))
        missing_claude["hooks"]["SessionStart"][0]["hooks"][0].pop("timeout", None)
        missing_codex = json.loads(json.dumps(base_codex_cfg))
        missing_codex["hooks"]["PostToolUse"][0]["hooks"][0].pop("timeout", None)
        _write(repo_dir, ".claude/settings.json", json.dumps(missing_claude))
        _write(repo_dir, ".codex/hooks.json", json.dumps(missing_codex))
        res = run_script(SELFCHECK_SCRIPT, args=["--root", str(repo_dir)])
        check(
            f"H4 rejects missing timeout for {mode} hooks",
            res.returncode == 1
            and f"H4 .claude/settings.json: SessionStart hook requires a numeric timeout >= {floor}" in res.stdout
            and f"H4 .codex/hooks.json: PostToolUse hook requires a numeric timeout >= {floor}" in res.stdout,
            res.stdout.strip(),
        )
        _write(repo_dir, ".claude/settings.json", json.dumps(base_claude_cfg))
        _write(repo_dir, ".codex/hooks.json", json.dumps(base_codex_cfg))

    launcher_path = go_wired / "scripts/agent-harness/nayutar-harness"
    os.chmod(launcher_path, 0o644)
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H4 rejects non-executable launcher when Go wiring is used",
        res.returncode == 1
        and "H4 .claude/settings.json: harness launcher 'scripts/agent-harness/nayutar-harness' must exist and be executable by its owner"
        in res.stdout
        and "H4 .codex/hooks.json: harness launcher 'scripts/agent-harness/nayutar-harness' must exist and be executable by its owner"
        in res.stdout,
        res.stdout.strip(),
    )
    os.chmod(launcher_path, 0o755)

    # H11 source manifest checks when Go launcher wiring is active
    orig_manifest = (go_wired / "scripts/agent-harness/sources.sha256").read_text(encoding="utf-8")
    tampered_manifest = ("1" if orig_manifest[0] == "0" else "0") + orig_manifest[1:]
    _write(go_wired, "scripts/agent-harness/sources.sha256", tampered_manifest)
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H11 flags tampered digest in sources.sha256",
        res.returncode == 1 and "H11 cmd/nayutar-harness/main.go: SHA-256 mismatch against scripts/agent-harness/sources.sha256" in res.stdout,
        res.stdout.strip(),
    )

    _write(go_wired, "scripts/agent-harness/sources.sha256", orig_manifest)
    orig_doc = (go_wired / "core/doc.go").read_text(encoding="utf-8")
    _write(go_wired, "core/doc.go", orig_doc + " ")
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H11 flags modified listed source file",
        res.returncode == 1 and "H11 core/doc.go: SHA-256 mismatch against scripts/agent-harness/sources.sha256" in res.stdout,
        res.stdout.strip(),
    )
    _write(go_wired, "core/doc.go", orig_doc)

    (go_wired / "scripts/agent-harness/sources.sha256").unlink()
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H11 flags missing sources.sha256",
        res.returncode == 1 and "H11 scripts/agent-harness/sources.sha256: scripts/agent-harness/sources.sha256 is missing" in res.stdout,
        res.stdout.strip(),
    )

    _write(go_wired, "scripts/agent-harness/sources.sha256", "nothex  cmd/nayutar-harness/main.go\n")
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H11 flags malformed sources.sha256",
        res.returncode == 1 and "H11 scripts/agent-harness/sources.sha256: invalid manifest entry on line 1" in res.stdout,
        res.stdout.strip(),
    )

    _write(go_wired, "scripts/agent-harness/sources.sha256", orig_manifest)
    _write(go_wired, "internal/agentharness/policy/unlisted.go", "package policy\n")
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H11 flags unlisted non-test .go file under internal/agentharness",
        res.returncode == 1 and "H11 internal/agentharness/policy/unlisted.go: missing from scripts/agent-harness/sources.sha256" in res.stdout,
        res.stdout.strip(),
    )
    (go_wired / "internal/agentharness/policy/unlisted.go").unlink()

    _write(go_wired, "internal/agentharness/policy/unlisted_test.go", "package policy\n")
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(go_wired)])
    check(
        "H11 ignores unlisted _test.go files",
        res.returncode == 0,
        res.stdout.strip(),
    )
    (go_wired / "internal/agentharness/policy/unlisted_test.go").unlink()

    # H11 runs when launcher exists even if Claude/Codex still use Python wiring (e.g. only agy wired to Go)
    agy_only_go = tmp / "agy_only_go_launcher"
    _write(agy_only_go, "CLAUDE.md", "@AGENTS.md\n")
    _write(agy_only_go, "AGENTS.md", "# Map\n")
    for name in ("harness_selfcheck.py", "guard_push_commands.py", "guard_protected_paths.py", "post_edit_checks.py"):
        _write(agy_only_go, f"scripts/agent-harness/{name}", "#!/usr/bin/env python3\n")
    _write(agy_only_go, "scripts/agent-harness/nayutar-harness", "#!/bin/sh\n")
    os.chmod(agy_only_go / "scripts/agent-harness/nayutar-harness", 0o755)
    _write(agy_only_go, ".claude/settings.json", json.dumps({
        "permissions": {"deny": expected_deny_rules},
        "hooks": {
            "SessionStart": [{"hooks": [{"type": "command", "command": 'python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/harness_selfcheck.py" --hook', "timeout": 30}]}],
            "PreToolUse": [
                {"matcher": "Bash", "hooks": [{"type": "command", "command": 'python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_push_commands.py"', "timeout": 10, "onFailure": "block"}]},
                {"matcher": "Edit|MultiEdit|Write|NotebookEdit", "hooks": [{"type": "command", "command": 'python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/guard_protected_paths.py"', "timeout": 10, "onFailure": "block"}]},
            ],
            "PostToolUse": [{"matcher": "Edit|MultiEdit|Write|NotebookEdit", "hooks": [{"type": "command", "command": 'python3 "$CLAUDE_PROJECT_DIR/scripts/agent-harness/post_edit_checks.py"', "timeout": 30}]}],
        },
    }))
    _write(agy_only_go, ".codex/hooks.json", json.dumps({
        "hooks": {
            "SessionStart": [{"hooks": [{"type": "command", "command": 'python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/harness_selfcheck.py" --hook', "timeout": 30}]}],
            "PreToolUse": [
                {"matcher": "apply_patch|Edit|Write", "hooks": [{"type": "command", "command": 'python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_protected_paths.py"', "timeout": 10}]},
                {"matcher": "Bash", "hooks": [{"type": "command", "command": 'python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/guard_push_commands.py"', "timeout": 10}]},
            ],
            "PostToolUse": [{"matcher": "apply_patch|Edit|Write", "hooks": [{"type": "command", "command": 'python3 "$(git rev-parse --show-toplevel)/scripts/agent-harness/post_edit_checks.py"', "timeout": 30}]}],
        },
    }))
    res = run_script(SELFCHECK_SCRIPT, args=["--root", str(agy_only_go)])
    check(
        "H11 runs when launcher exists even with Python Claude/Codex wiring",
        res.returncode == 1 and "H11 scripts/agent-harness/sources.sha256: scripts/agent-harness/sources.sha256 is missing" in res.stdout,
        res.stdout.strip(),
    )


def main() -> int:
    with tempfile.TemporaryDirectory() as raw_tmp:
        tmp = pathlib.Path(raw_tmp).resolve()
        test_hook_payload()
        test_protected_paths(tmp)
        test_push_commands(tmp)
        test_post_edit_checks(tmp)
        test_selfcheck(tmp)
    print(f"\n{PASS} passed, {FAIL} failed")
    return 1 if FAIL else 0


if __name__ == "__main__":
    sys.exit(main())
