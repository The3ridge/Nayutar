package policy

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckEditPath(t *testing.T) {
	f := newPolicyFixture()
	r := f.repo
	specDir := r + "/spec"
	fixtureDir := specDir + "/Nayutar/Fixture"
	statementsDir := specDir + "/Nayutar/Statements"
	nayutarDir := specDir + "/Nayutar"
	proofsDir := specDir + "/Nayutar/Proofs"
	otherDir := r + "/other"

	type editCase struct {
		name          string
		src           string // independent expectation source (test-agent-harness.py or AGENTS.md)
		cwd           string // defaults to f.repo
		path          string
		wantDeny      bool
		wantSubstr    string // optional substring expected in deny reason
		wantNotSubstr string // optional substring forbidden in deny reason
	}

	cases := []editCase{
		// --- .env, keys, certificates, secrets, .git ---
		{name: "dotenv", src: "test_protected_paths:192", path: r + "/.env", wantDeny: true},
		{name: "dotenv_with_suffix", src: "test_protected_paths:193", path: r + "/.env.local", wantDeny: true},
		{name: "prod_env_suffix", src: "AGENTS.md (protected .env)", path: "prod.env", wantDeny: true},
		{name: "home_dotenv", src: "AGENTS.md (protected .env)", path: "~/.env", wantDeny: true},
		{name: "env_example_allowed", src: "test_protected_paths:408", path: r + "/.env.example", wantDeny: false},
		{name: "env_template_allowed", src: "test_protected_paths:409", path: r + "/deploy/.env.template", wantDeny: false},
		{name: "env_sample_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: ".env.sample", wantDeny: false},
		{name: "named_env_sample_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: "x.env.sample", wantDeny: false},
		{name: "envrc_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: ".envrc", wantDeny: false},
		{name: "private_key", src: "test_protected_paths:194", path: r + "/tls/server.key", wantDeny: true},
		{name: "certificate_pem", src: "test_protected_paths:195", path: r + "/tls/ca.pem", wantDeny: true},
		{name: "pem_txt_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: "tls/ca.pem.txt", wantDeny: false},
		{name: "secrets_dir", src: "test_protected_paths:196", path: r + "/secrets/token", wantDeny: true},
		{name: "nested_secrets_dir", src: "scripts/agent-harness/AGENTS.md:7", path: "a/secrets/api_token", wantDeny: true},
		{name: "notsecrets_dir_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: "notsecrets/token", wantDeny: false},
		{name: "file_named_secrets_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: "a/secrets", wantDeny: false},
		{name: "git_internals_config", src: "test_protected_paths:197", path: r + "/.git/config", wantDeny: true},
		{name: "git_internals_notebook", src: "test_protected_paths:198", path: r + "/.git/x.ipynb", wantDeny: true},
		{name: "git_entry_itself", src: "AGENTS.md (.git internals)", path: ".git", wantDeny: true},
		{name: "nested_git_hooks", src: "AGENTS.md (.git internals)", path: "x/.git/hooks/pre-commit", wantDeny: true},
		{name: "gitignore_allowed", src: "AGENTS.md (.git internals)", path: ".gitignore", wantDeny: false},

		// --- Kisage trust boundary ---
		{name: "kisage_host_config", src: "test_protected_paths:199", path: f.hostConfig, wantDeny: true, wantSubstr: "config/dev.lkal"},
		{name: "kisage_store", src: "test_protected_paths:200", path: f.storeDir + "/nayutar/rev", wantDeny: true},
		{name: "kisage_store_root", src: "test_protected_paths:200", path: f.storeDir, wantDeny: true},
		{name: "kisage_locks", src: "test_protected_paths:201", path: f.locksDir + "/a.lock", wantDeny: true},
		{name: "kisage_managed_target", src: "test_protected_paths:202,210", path: f.managedDir + "/dev.lkal", wantDeny: true, wantSubstr: "config/dev.lkal"},
		{name: "kisage_managed_root", src: "test_protected_paths:202", path: f.managedDir, wantDeny: true},
		{name: "kisage_store_via_dotdot", src: "test_protected_paths:203", path: f.storeDir + "/../store/x", wantDeny: true},
		{name: "kisage_sibling_allowed", src: "test_protected_paths:412", path: f.root + "/kisage/notes.md", wantDeny: false},
		{name: "kisage_managed_prefix_nonmatch_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: f.root + "/managedx/dev.lkal", wantDeny: false},
		{name: "kisage_other_state_dir_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: f.root + "/state/other", wantDeny: false},
		{name: "tracked_declaration_allowed", src: "test_protected_paths:410", path: r + "/config/dev.lkal", wantDeny: false},

		// --- Theorem statements & comparator.json ---
		{name: "comparator_config", src: "test_protected_paths:214", path: "spec/comparator.json", wantDeny: true, wantSubstr: "theorem statements"},
		{name: "statements_root", src: "test_protected_paths:215", path: "spec/Nayutar/Statements.lean", wantDeny: true, wantSubstr: "theorem statements"},
		{name: "statements_file_no_model_msg", src: "test_protected_paths:216,379", path: "spec/Nayutar/Statements/Register.lean", wantDeny: true, wantSubstr: "theorem statements", wantNotSubstr: "determine what the protected theorem statements mean"},
		{name: "nested_statements_file", src: "test_protected_paths:217", path: "spec/Nayutar/Statements/Store/Watch.lean", wantDeny: true, wantSubstr: "theorem statements"},
		{name: "absolute_statements_file", src: "test_protected_paths:218", path: f.root + "/spec/Nayutar/Statements/Register.lean", wantDeny: true, wantSubstr: "theorem statements"},
		{name: "worktree_statements_file", src: "test_protected_paths:219", path: "/x/.claude/worktrees/w/spec/Nayutar/Statements/Register.lean", wantDeny: true, wantSubstr: "theorem statements"},
		{name: "statements_root_from_spec", src: "test_protected_paths:257", cwd: specDir, path: "Nayutar/Statements.lean", wantDeny: true, wantSubstr: "theorem statements"},
		{name: "comparator_from_spec", src: "test_protected_paths:258", cwd: specDir, path: "comparator.json", wantDeny: true, wantSubstr: "theorem statements"},
		{name: "statements_via_dotdot_from_fixture", src: "test_protected_paths:259", cwd: fixtureDir, path: "../Statements/Register.lean", wantDeny: true, wantSubstr: "theorem statements"},
		{name: "docs_statements_notes_allowed", src: "test_protected_paths:439", path: "docs/Statements/notes.md", wantDeny: false},
		{name: "other_comparator_allowed", src: "test_protected_paths:440", path: "other/comparator.json", wantDeny: false},
		{name: "comparator_from_other_allowed", src: "test_protected_paths:459", cwd: otherDir, path: "comparator.json", wantDeny: false},
		{name: "statements_helper_allowed", src: "test_protected_paths:441", path: "spec/Nayutar/StatementsHelper.lean", wantDeny: false},

		// --- Fixture & Lean build configuration ---
		{name: "fixture_file", src: "test_protected_paths:220,374", path: "spec/Nayutar/Fixture/Register.lean", wantDeny: true, wantSubstr: "spec/Nayutar/Fixture/ and spec/Nayutar/Fixture.lean", wantNotSubstr: "Fixture*"},
		{name: "nested_fixture_file", src: "test_protected_paths:221", path: "spec/Nayutar/Fixture/Deep/Model.lean", wantDeny: true, wantSubstr: "determine what the protected theorem statements mean"},
		{name: "fixture_root", src: "test_protected_paths:222,360", path: "spec/Nayutar/Fixture.lean", wantDeny: true, wantSubstr: "belongs to the user"},
		{name: "lakefile_toml", src: "test_protected_paths:223,357", path: "spec/lakefile.toml", wantDeny: true, wantSubstr: "determine what the protected theorem statements mean"},
		{name: "lakefile_lean", src: "test_protected_paths:224,371", path: "spec/lakefile.lean", wantDeny: true, wantSubstr: "spec/lakefile.lean,"},
		{name: "lake_manifest", src: "test_protected_paths:225,361", path: "spec/lake-manifest.json", wantDeny: true, wantSubstr: "determine what the protected theorem statements mean"},
		{name: "lean_toolchain", src: "test_protected_paths:226,362", path: "spec/lean-toolchain", wantDeny: true, wantSubstr: "determine what the protected theorem statements mean"},
		{name: "abs_fixture_file", src: "test_protected_paths:227", path: f.root + "/spec/Nayutar/Fixture/Register.lean", wantDeny: true},
		{name: "abs_fixture_root", src: "test_protected_paths:228", path: f.root + "/spec/Nayutar/Fixture.lean", wantDeny: true},
		{name: "abs_lakefile_toml", src: "test_protected_paths:229", path: f.root + "/spec/lakefile.toml", wantDeny: true},
		{name: "abs_lakefile_lean", src: "test_protected_paths:230", path: f.root + "/spec/lakefile.lean", wantDeny: true},
		{name: "abs_lake_manifest", src: "test_protected_paths:231", path: f.root + "/spec/lake-manifest.json", wantDeny: true},
		{name: "abs_lean_toolchain", src: "test_protected_paths:232", path: f.root + "/spec/lean-toolchain", wantDeny: true},
		{name: "worktree_fixture_file", src: "test_protected_paths:233", path: "/x/.claude/worktrees/w/spec/Nayutar/Fixture/Register.lean", wantDeny: true},
		{name: "worktree_fixture_root", src: "test_protected_paths:234", path: "/x/.claude/worktrees/w/spec/Nayutar/Fixture.lean", wantDeny: true},
		{name: "worktree_lakefile_toml", src: "test_protected_paths:235", path: "/x/.claude/worktrees/w/spec/lakefile.toml", wantDeny: true},
		{name: "worktree_lakefile_lean", src: "test_protected_paths:236", path: "/x/.claude/worktrees/w/spec/lakefile.lean", wantDeny: true},
		{name: "worktree_lake_manifest", src: "test_protected_paths:237", path: "/x/.claude/worktrees/w/spec/lake-manifest.json", wantDeny: true},
		{name: "worktree_lean_toolchain", src: "test_protected_paths:238", path: "/x/.claude/worktrees/w/spec/lean-toolchain", wantDeny: true},
		{name: "fixture_via_dotdot", src: "test_protected_paths:239", path: "spec/Nayutar/Proofs/../Fixture/Register.lean", wantDeny: true},
		{name: "lakefile_toml_via_dotdot", src: "test_protected_paths:240", path: "spec/Nayutar/../lakefile.toml", wantDeny: true},
		{name: "lakefile_lean_via_dotdot", src: "test_protected_paths:241", path: "spec/Nayutar/../lakefile.lean", wantDeny: true},
		{name: "fixture_file_from_spec", src: "test_protected_paths:261", cwd: specDir, path: "Nayutar/Fixture/Register.lean", wantDeny: true},
		{name: "fixture_root_from_spec", src: "test_protected_paths:262", cwd: specDir, path: "Nayutar/Fixture.lean", wantDeny: true},
		{name: "lakefile_toml_from_spec", src: "test_protected_paths:263", cwd: specDir, path: "lakefile.toml", wantDeny: true},
		{name: "lakefile_lean_from_spec", src: "test_protected_paths:264", cwd: specDir, path: "lakefile.lean", wantDeny: true},
		{name: "lakefile_lean_via_dotdot_from_fixture", src: "test_protected_paths:265", cwd: fixtureDir, path: "../../lakefile.lean", wantDeny: true},
		{name: "lake_manifest_from_spec", src: "test_protected_paths:267", cwd: specDir, path: "lake-manifest.json", wantDeny: true},
		{name: "lean_toolchain_from_spec", src: "test_protected_paths:268", cwd: specDir, path: "lean-toolchain", wantDeny: true},
		{name: "fixture_file_via_dotdot_from_statements", src: "test_protected_paths:269", cwd: statementsDir, path: "../Fixture/Register.lean", wantDeny: true},
		{name: "fixture_root_via_dotdot_from_fixture", src: "test_protected_paths:270", cwd: fixtureDir, path: "../Fixture.lean", wantDeny: true},
		{name: "lakefile_toml_via_dotdot_from_fixture", src: "test_protected_paths:271", cwd: fixtureDir, path: "../../lakefile.toml", wantDeny: true},
		{name: "fixture_file_from_fixture", src: "test_protected_paths:272", cwd: fixtureDir, path: "Register.lean", wantDeny: true},
		{name: "fixture_helper_allowed", src: "test_protected_paths:426", path: "spec/Nayutar/FixtureHelper.lean", wantDeny: false},
		{name: "fixture_helper_from_spec_allowed", src: "test_protected_paths:458", cwd: specDir, path: "Nayutar/FixtureHelper.lean", wantDeny: false},
		{name: "docs_fixture_notes_allowed", src: "test_protected_paths:427", path: "docs/Fixture/notes.md", wantDeny: false},
		{name: "other_lakefile_toml_allowed", src: "test_protected_paths:428", path: "other/lakefile.toml", wantDeny: false},
		{name: "other_lakefile_lean_allowed", src: "test_protected_paths:429", path: "other/lakefile.lean", wantDeny: false},
		{name: "root_lakefile_lean_allowed", src: "test_protected_paths:430", path: "lakefile.lean", wantDeny: false},
		{name: "spec_subdir_lakefile_lean_allowed", src: "test_protected_paths:431", path: "spec/sub/lakefile.lean", wantDeny: false},
		{name: "other_lean_toolchain_allowed", src: "test_protected_paths:433", path: "other/lean-toolchain", wantDeny: false},
		{name: "other_lake_manifest_allowed", src: "test_protected_paths:434", path: "other/lake-manifest.json", wantDeny: false},
		{name: "root_lakefile_toml_allowed", src: "test_protected_paths:435", path: "lakefile.toml", wantDeny: false},
		{name: "lakefile_toml_from_other_allowed", src: "test_protected_paths:454", cwd: otherDir, path: "lakefile.toml", wantDeny: false},
		{name: "lakefile_lean_from_other_allowed", src: "test_protected_paths:455", cwd: otherDir, path: "lakefile.lean", wantDeny: false},
		{name: "lean_toolchain_from_other_allowed", src: "test_protected_paths:456", cwd: otherDir, path: "lean-toolchain", wantDeny: false},

		// --- Dynamic protected model closure ---
		{name: "closure_imported_store", src: "test_protected_paths:525", path: "spec/Nayutar/Store.lean", wantDeny: true, wantSubstr: "determine what the protected theorem statements mean"},
		{name: "closure_transitively_imported_base", src: "test_protected_paths:525", path: "spec/Nayutar/Base.lean", wantDeny: true, wantSubstr: "belongs to the user"},
		{name: "closure_nested_transitive_hop2", src: "test_protected_paths:582", path: "spec/Nayutar/Sub/Hop2.lean", wantDeny: true, wantSubstr: "belongs to the user"},
		{name: "closure_worktree_store", src: "test_protected_paths:534", path: "/x/.claude/worktrees/w/spec/Nayutar/Store.lean", wantDeny: true},
		{name: "closure_relative_from_spec", src: "test_protected_paths:540", cwd: specDir, path: "Nayutar/Store.lean", wantDeny: true},
		{name: "closure_relative_from_nayutar", src: "test_protected_paths:542", cwd: nayutarDir, path: "Store.lean", wantDeny: true},
		{name: "closure_dotdot_from_proofs", src: "test_protected_paths:544", cwd: proofsDir, path: "../Store.lean", wantDeny: true},
		{name: "closure_abs_with_dotdot", src: "test_protected_paths:525", path: r + "/spec/./Nayutar/../Nayutar/Base.lean", wantDeny: true},
		{name: "unimported_model_allowed", src: "test_protected_paths:422", path: "spec/Nayutar/UnimportedDraft.lean", wantDeny: false},
		{name: "unrelated_model_allowed", src: "test_protected_paths:422", path: "spec/Nayutar/Unrelated.lean", wantDeny: false},
		{name: "spec_root_module_allowed", src: "test_protected_paths:423", path: "spec/Nayutar/Spec.lean", wantDeny: false},
		{name: "library_root_module_allowed", src: "test_protected_paths:424", path: "spec/Nayutar.lean", wantDeny: false},
		{name: "proofs_file_allowed", src: "test_protected_paths:418", path: "spec/Nayutar/Proofs/Register.lean", wantDeny: false},
		{name: "proofs_root_allowed", src: "test_protected_paths:419", path: "spec/Nayutar/Proofs.lean", wantDeny: false},
		{name: "proofs_from_spec_allowed", src: "test_protected_paths:453", cwd: specDir, path: "Nayutar/Proofs/Register.lean", wantDeny: false},
		{name: "drt_root_allowed", src: "test_protected_paths:420", path: "spec/Nayutar/Drt.lean", wantDeny: false},
		{name: "drt_file_allowed", src: "test_protected_paths:421", path: "spec/Nayutar/Drt/Store.lean", wantDeny: false},
		{name: "drt_from_spec_allowed", src: "test_protected_paths:457", cwd: specDir, path: "Nayutar/Drt/Store.lean", wantDeny: false},
		{name: "non_lean_in_nayutar_allowed", src: "AGENTS.md (Lean models)", path: "spec/Nayutar/Store.md", wantDeny: false},

		// --- Symlinks (protected targets, allowed targets, dangling, cyclic) ---
		{name: "symlink_to_env", src: "test_protected_paths:299", path: f.symDir + "/to_env.txt", wantDeny: true},
		{name: "symlink_to_env_production", src: "test_protected_paths:300", path: f.symDir + "/to_env_local.txt", wantDeny: true},
		{name: "symlink_to_private_key", src: "test_protected_paths:301", path: f.symDir + "/to_key.txt", wantDeny: true},
		{name: "symlink_to_secrets_file", src: "test_protected_paths:302", path: f.symDir + "/to_secret.txt", wantDeny: true},
		{name: "symlink_to_git_config", src: "test_protected_paths:303", path: f.symDir + "/to_git_cfg.txt", wantDeny: true},
		{name: "symlink_to_statements_file", src: "test_protected_paths:304", path: f.symDir + "/to_stmt.txt", wantDeny: true},
		{name: "symlink_to_comparator_json", src: "test_protected_paths:305", path: f.symDir + "/to_comp.txt", wantDeny: true},
		{name: "file_through_symlinked_statements_dir", src: "test_protected_paths:306", path: f.symDir + "/stmt_dir/Register.lean", wantDeny: true},
		{name: "symlink_to_fixture_file", src: "test_protected_paths:307", path: f.symDir + "/to_fixture.txt", wantDeny: true},
		{name: "symlink_to_fixture_root", src: "test_protected_paths:308", path: f.symDir + "/to_fixture_root.txt", wantDeny: true},
		{name: "symlink_to_lakefile_toml", src: "test_protected_paths:309", path: f.symDir + "/to_lakefile.txt", wantDeny: true},
		{name: "symlink_to_lakefile_lean", src: "test_protected_paths:310", path: f.symDir + "/to_lakefile_lean.txt", wantDeny: true},
		{name: "symlink_to_lake_manifest", src: "test_protected_paths:311", path: f.symDir + "/to_manifest.txt", wantDeny: true},
		{name: "symlink_to_lean_toolchain", src: "test_protected_paths:312", path: f.symDir + "/to_toolchain.txt", wantDeny: true},
		{name: "file_through_symlinked_fixture_dir", src: "test_protected_paths:313", path: f.symDir + "/fixture_dir/Register.lean", wantDeny: true},
		{name: "symlink_to_imported_store_model", src: "test_protected_paths:537", path: f.symDir + "/to_store.txt", wantDeny: true},
		{name: "symlink_to_repo_yaml", src: "test_protected_paths:401", path: f.symDir + "/to_repo_yaml.txt", wantDeny: true, wantSubstr: ".lkal"},
		{name: "repo_symlink_to_kisage_store", src: "scripts/agent-harness/AGENTS.md:7", path: "links/store-dir/x", wantDeny: true},
		{name: "repo_symlink_to_spec_dir_model", src: "scripts/agent-harness/AGENTS.md:7", path: "links/spec-dir/Nayutar/Store.lean", wantDeny: true},
		{name: "repo_symlink_to_unrelated_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: "links/to-unrelated", wantDeny: false},
		{name: "repo_symlink_to_docdag_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: "links/to-docdag", wantDeny: false},
		{name: "symlink_to_proofs_dir_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: f.symDir + "/proofs_dir/Register.lean", wantDeny: false},
		{name: "dangling_symlink_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: "links/dangling", wantDeny: false},
		{name: "cyclic_symlink_denied", src: "fail closed on symlink loop", path: "links/loop-a", wantDeny: true, wantSubstr: "could not be safely resolved"},
		{name: "cyclic_symlink_child_denied", src: "fail closed on symlink loop", path: "links/loop-a/x", wantDeny: true, wantSubstr: "could not be safely resolved"},

		// --- YAML / YML vs allowed YAML & frontmatter ---
		{name: "repo_relative_yaml", src: "test_protected_paths:388", path: "config/cluster.yaml", wantDeny: true, wantSubstr: ".lkal"},
		{name: "repo_relative_yml", src: "test_protected_paths:389", path: "deploy/service.yml", wantDeny: true, wantSubstr: ".lkal"},
		{name: "repo_uppercase_yaml", src: "scripts/agent-harness/AGENTS.md:7", path: "config/X.YAML", wantDeny: true, wantSubstr: ".lkal"},
		{name: "absolute_repo_yaml", src: "test_protected_paths:390", path: r + "/manifest.yaml", wantDeny: true, wantSubstr: ".lkal"},
		{name: "non_workflow_github_yml", src: "ADR 0130 decision 1 (before YAML rule)", path: ".github/labeler.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "dependabot_yaml_spelling", src: "ADR 0130 decision 1 (before YAML rule)", path: ".github/dependabot.yaml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "dependabot_in_github_subdir", src: "ADR 0130 decision 1 (before YAML rule)", path: ".github/sub/dependabot.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "dependabot_outside_github", src: "ADR 0130 decision 1: trust-root paths at any depth (before YAML rule)", path: "sub/.github/dependabot.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "dependabot_at_root", src: "test_protected_paths:397", path: "dependabot.yml", wantDeny: true, wantSubstr: ".lkal"},
		{name: "abs_nested_dependabot_yml", src: "ADR 0130 decision 1: trust-root paths at any depth (before YAML rule)", path: r + "/sub/.github/dependabot.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "nested_workflow_subdir_yml", src: "ADR 0130 decision 1 (before YAML rule)", path: ".github/workflows/sub/extra.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "yaml_in_rules_dir_denied", src: "AGENTS.md (YAML policy)", path: ".claude/rules/extra.yml", wantDeny: true, wantSubstr: ".lkal"},
		{name: "docdag_yaml_allowed", src: "test_protected_paths:442", path: "docdag.yaml", wantDeny: false},
		{name: "abs_docdag_yaml_allowed", src: "test_protected_paths:443", path: r + "/docdag.yaml", wantDeny: false},
		{name: "dependabot_yml_denied", src: "ADR 0130 decision 1 (Group C)", path: ".github/dependabot.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "abs_dependabot_yml_denied", src: "ADR 0130 decision 1 (Group C)", path: r + "/.github/dependabot.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "github_workflow_yml_denied", src: "ADR 0130 decision 1 (Group C)", path: ".github/workflows/ci.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "github_workflow_yaml_denied", src: "ADR 0130 decision 1 (Group C)", path: ".github/workflows/release.yaml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "adr_frontmatter_md_allowed", src: "test_protected_paths:411", path: r + "/docs/ADR/0002-x.md", wantDeny: false},
		{name: "claude_skill_frontmatter_md_allowed", src: "AGENTS.md (skill/rule frontmatter)", path: ".claude/skills/grill-with-docs/SKILL.md", wantDeny: false},
		{name: "claude_rule_frontmatter_md_allowed", src: "AGENTS.md (skill/rule frontmatter)", path: ".claude/rules/ci-workflows.md", wantDeny: false},
		{name: "agents_skill_frontmatter_md_allowed", src: "AGENTS.md (skill/rule frontmatter)", path: ".agents/skills/nayutar-mode/SKILL.md", wantDeny: false},
		{name: "dot_yaml_dotfile_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: ".yaml", wantDeny: false},
		{name: "yaml_lkal_extension_allowed", src: "scripts/agent-harness/AGENTS.md:7", path: "x.yaml.lkal", wantDeny: false},

		// --- ADR 0130 Decision 1: Groups A-D trust root (direct, subpaths, relative, symlinks) ---
		// Group A: harness implementation, launcher, manifest, cache, tests
		{name: "group_a_internal_agentharness_file", src: "ADR 0130 decision 1 (Group A)", path: "internal/agentharness/policy/paths.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_internal_agentharness_dir", src: "ADR 0130 decision 1 (Group A)", path: "internal/agentharness", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_internal_agentharness_new_sub", src: "ADR 0130 decision 1 (Group A)", path: "internal/agentharness/newpkg/x.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_cmd_nayutar_harness_main", src: "ADR 0130 decision 1 (Group A)", path: "cmd/nayutar-harness/main.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_cmd_nayutar_harness_dir", src: "ADR 0130 decision 1 (Group A)", path: "cmd/nayutar-harness", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_scripts_agent_harness_launcher", src: "ADR 0130 decision 1 (Group A)", path: "scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_scripts_agent_harness_manifest", src: "ADR 0130 decision 1 (Group A)", path: "scripts/agent-harness/sources.sha256", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_scripts_agent_harness_bin", src: "ADR 0130 decision 1 (Group A)", path: "scripts/agent-harness/.bin/nayutar-harness", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_scripts_agent_harness_stamp", src: "ADR 0130 decision 1 (Group A)", path: "scripts/agent-harness/.bin/nayutar-harness.stamp", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_scripts_agent_harness_py", src: "ADR 0130 decision 1 (Group A)", path: "scripts/agent-harness/guard_protected_paths.py", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_scripts_agent_harness_agents_md", src: "ADR 0130 decision 1 (Group A)", path: "scripts/agent-harness/AGENTS.md", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_scripts_tests_harness", src: "ADR 0130 decision 1 (Group A)", path: "scripts/tests/test-agent-harness.py", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_scripts_tests_comparator", src: "ADR 0130 decision 1 (Group A)", path: "scripts/tests/test-comparator-rejections.sh", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_abs_harness_file", src: "ADR 0130 decision 1 (Group A)", path: r + "/internal/agentharness/policy/shell.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_cwd_subdir_harness", src: "ADR 0130 decision 1 (Group A)", cwd: r + "/internal/agentharness/policy", path: "paths.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_dotdot_harness", src: "ADR 0130 decision 1 (Group A)", cwd: otherDir, path: "../scripts/agent-harness/sources.sha256", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_symlink_repo_harness", src: "ADR 0130 decision 1 (Group A)", path: "links/to-harness-go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_symlink_repo_launcher", src: "ADR 0130 decision 1 (Group A)", path: "links/to-launcher", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_symlink_ext_harness", src: "ADR 0130 decision 1 (Group A)", path: f.symDir + "/to_harness_go.txt", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_a_symlink_ext_bin", src: "ADR 0130 decision 1 (Group A)", path: f.symDir + "/to_harness_bin.txt", wantDeny: true, wantSubstr: "trust root"},
		// Group B: hook wiring
		{name: "group_b_claude_settings", src: "ADR 0130 decision 1 (Group B)", path: ".claude/settings.json", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_b_claude_settings_local", src: "ADR 0130 decision 1 (Group B)", path: ".claude/settings.local.json", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_b_codex_hooks", src: "ADR 0130 decision 1 (Group B)", path: ".codex/hooks.json", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_b_agents_hooks", src: "ADR 0130 decision 1 (Group B)", path: ".agents/hooks.json", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_b_cwd_claude_settings", src: "ADR 0130 decision 1 (Group B)", cwd: r + "/.claude", path: "settings.json", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_b_symlink_repo_claude", src: "ADR 0130 decision 1 (Group B)", path: "links/to-claude-settings", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_b_symlink_ext_claude", src: "ADR 0130 decision 1 (Group B)", path: f.symDir + "/to_claude_settings.txt", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_b_symlink_ext_codex", src: "ADR 0130 decision 1 (Group B)", path: f.symDir + "/to_codex_hooks.txt", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_b_symlink_ext_agents", src: "ADR 0130 decision 1 (Group B)", path: f.symDir + "/to_agents_hooks.txt", wantDeny: true, wantSubstr: "trust root"},
		// Group C: .github/
		{name: "group_c_github_codeowners", src: "ADR 0130 decision 1 (Group C)", path: ".github/CODEOWNERS", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_c_github_dir", src: "ADR 0130 decision 1 (Group C)", path: ".github", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_c_github_new_file", src: "ADR 0130 decision 1 (Group C)", path: ".github/ISSUE_TEMPLATE/bug.md", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_c_cwd_workflows_ci", src: "ADR 0130 decision 1 (Group C)", cwd: r + "/.github/workflows", path: "ci.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "group_c_symlink_repo_ci", src: "ADR 0130 decision 1 (Group C)", path: "links/to-ci-yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "group_c_symlink_repo_github_dir", src: "ADR 0130 decision 1 (Group C)", path: "links/to-github-dir/CODEOWNERS", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_c_symlink_ext_ci", src: "ADR 0130 decision 1 (Group C)", path: f.symDir + "/to_ci_yml.txt", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "group_c_symlink_ext_codeowners", src: "ADR 0130 decision 1 (Group C)", path: f.symDir + "/to_codeowners.txt", wantDeny: true, wantSubstr: "trust root"},
		// Group D: theorem guard & CI shape tests
		{name: "group_d_core_theoremguard", src: "ADR 0130 decision 1 (Group D)", path: "core/theoremguard.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_core_theoremguard_test", src: "ADR 0130 decision 1 (Group D)", path: "core/theoremguard_test.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_core_theoremguard_fuzz_test", src: "ADR 0130 decision 1 (Group D)", path: "core/theoremguard_fuzz_test.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_core_doc", src: "ADR 0130 decision 1 (Group D)", path: "core/doc.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_core_ci_test", src: "ADR 0130 decision 1 (Group D)", path: "core/ci_test.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_cmd_check_protected_theorems", src: "ADR 0130 decision 1 (Group D)", path: "cmd/check-protected-theorems/main.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_cmd_check_protected_theorems_dir", src: "ADR 0130 decision 1 (Group D)", path: "cmd/check-protected-theorems", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_cwd_core_doc", src: "ADR 0130 decision 1 (Group D)", cwd: r + "/core", path: "doc.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_symlink_repo_theoremguard", src: "ADR 0130 decision 1 (Group D)", path: "links/to-theoremguard", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_symlink_ext_core_doc", src: "ADR 0130 decision 1 (Group D)", path: f.symDir + "/to_core_doc.txt", wantDeny: true, wantSubstr: "trust root"},
		{name: "group_d_symlink_ext_check_theorems_dir", src: "ADR 0130 decision 1 (Group D)", path: f.symDir + "/check_theorems_dir/main.go", wantDeny: true, wantSubstr: "trust root"},
		// Unprotected siblings remain allowed
		{name: "unprotected_core_store_allowed", src: "ADR 0130 decision 1 (non-protected sibling)", path: "core/store/store.go", wantDeny: false},
		// In-repo worktree trust-root paths matched at any depth below a repo root
		{name: "worktree_group_a_paths_go", src: "ADR 0130 decision 1: trust-root paths at any depth", path: ".claude/worktrees/w/internal/agentharness/policy/paths.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "worktree_group_a_sources_sha256", src: "ADR 0130 decision 1: trust-root paths at any depth", path: ".claude/worktrees/w/scripts/agent-harness/sources.sha256", wantDeny: true, wantSubstr: "trust root"},
		{name: "worktree_group_b_claude_settings", src: "ADR 0130 decision 1: trust-root paths at any depth", path: ".claude/worktrees/w/.claude/settings.json", wantDeny: true, wantSubstr: "trust root"},
		{name: "worktree_group_b_agents_hooks", src: "ADR 0130 decision 1: trust-root paths at any depth", path: ".claude/worktrees/w/.agents/hooks.json", wantDeny: true, wantSubstr: "trust root"},
		{name: "worktree_group_c_github_ci", src: "ADR 0130 decision 1: trust-root paths at any depth", path: ".claude/worktrees/w/.github/workflows/ci.yml", wantDeny: true, wantSubstr: "trust root", wantNotSubstr: ".lkal"},
		{name: "worktree_group_d_theoremguard", src: "ADR 0130 decision 1: trust-root paths at any depth", path: ".claude/worktrees/w/core/theoremguard.go", wantDeny: true, wantSubstr: "trust root"},
		{name: "worktree_unprotected_file_allowed", src: "ADR 0130 decision 1: trust-root paths at any depth", path: ".claude/worktrees/w/core/store/store.go", wantDeny: false},
		{name: "unprotected_core_boundaries_test_allowed", src: "ADR 0130 decision 1 (non-protected sibling)", path: "core/boundaries_test.go", wantDeny: false},
		{name: "unprotected_core_doc_test_allowed", src: "ADR 0130 decision 1 (non-protected sibling)", path: "core/doc_test.go", wantDeny: false},
		{name: "unprotected_internal_prefix_sibling_allowed", src: "ADR 0130 decision 1 (non-protected sibling)", path: "internal/agentharnessx/x.go", wantDeny: false},
		{name: "unprotected_cmd_lk_node_allowed", src: "ADR 0130 decision 1 (non-protected sibling)", path: "cmd/lk-node/main.go", wantDeny: false},
		{name: "unprotected_scripts_other_allowed", src: "ADR 0130 decision 1 (non-protected sibling)", path: "scripts/other.sh", wantDeny: false},
		{name: "unprotected_outside_core_doc_allowed", src: "ADR 0130 decision 1 (outside repo)", path: f.root + "/outside/core/doc.go", wantDeny: false},

		// --- Paths outside the repository ---
		{name: "outside_repo_scratch_yaml_allowed", src: "test_protected_paths:446", path: f.root + "/scratch.yaml", wantDeny: false},
		{name: "outside_repo_via_dotdot_yaml_allowed", src: "test_protected_paths:446", path: "../outside/x.yaml", wantDeny: false},
		{name: "outside_repo_ordinary_file_allowed", src: "AGENTS.md", path: "/tmp/notes.txt", wantDeny: false},
		{name: "outside_repo_home_notes_allowed", src: "AGENTS.md", path: "~/notes.txt", wantDeny: false},
		{name: "outside_repo_dotenv_denied", src: "scripts/agent-harness/AGENTS.md:7", path: "/tmp/.env", wantDeny: true},
		{name: "outside_repo_key_denied", src: "scripts/agent-harness/AGENTS.md:7", path: "/tmp/client.key", wantDeny: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := f.env(tc.cwd)
			got := env.CheckEditPath(tc.path)
			gotDeny := got != ""
			if gotDeny != tc.wantDeny {
				t.Fatalf("[%s] CheckEditPath(%q) deny=%v (msg=%q), want deny=%v", tc.src, tc.path, gotDeny, got, tc.wantDeny)
			}
			if tc.wantSubstr != "" && !strings.Contains(got, tc.wantSubstr) {
				t.Errorf("[%s] CheckEditPath(%q) msg=%q, want substring %q", tc.src, tc.path, got, tc.wantSubstr)
			}
			if tc.wantNotSubstr != "" && strings.Contains(got, tc.wantNotSubstr) {
				t.Errorf("[%s] CheckEditPath(%q) msg=%q, must not contain %q", tc.src, tc.path, got, tc.wantNotSubstr)
			}
		})
	}
}

func TestCheckEditPathFailClosedClosure(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		setup func(*policyFixture)
	}{
		{
			name: "lakefile_lean_present",
			src:  "fail closed when spec/lakefile.lean is present",
			setup: func(f *policyFixture) {
				f.fs.addFile(f.repo+"/spec/lakefile.lean", "")
			},
		},
		{
			name: "comparator_json_missing",
			src:  "fail closed when spec/comparator.json is missing",
			setup: func(f *policyFixture) {
				delete(f.fs.nodes, f.repo+"/spec/comparator.json")
			},
		},
		{
			name: "statements_lean_missing",
			src:  "test_protected_paths:723-727",
			setup: func(f *policyFixture) {
				delete(f.fs.nodes, f.repo+"/spec/Nayutar/Statements.lean")
			},
		},
		{
			name: "closure_parse_error",
			src:  "test_protected_paths:644-671",
			setup: func(f *policyFixture) {
				f.closureErr = errors.New("unterminated block comment in spec/Nayutar/Statements.lean")
			},
		},
		{
			name: "no_spec_project_markers_anywhere",
			src:  "test_protected_paths:644-671 (fail closed when spec root missing)",
			setup: func(f *policyFixture) {
				for _, marker := range specProjectMarkers {
					delete(f.fs.nodes, f.repo+"/"+marker)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPolicyFixture()
			tc.setup(f)
			env := f.env(f.repo)

			// Unrelated / draft models fail closed when closure cannot be computed.
			for _, rel := range []string{"spec/Nayutar/Unrelated.lean", "spec/Nayutar/UnimportedDraft.lean"} {
				got := env.CheckEditPath(rel)
				if got == "" || !strings.Contains(got, "fails closed") {
					t.Errorf("[%s] CheckEditPath(%q) = %q, want fail-closed deny", tc.src, rel, got)
				}
			}
			// Proofs/, Drt/, and non-spec files remain allowed even when closure fails.
			for _, rel := range []string{"spec/Nayutar/Proofs/Register.lean", "spec/Nayutar/Drt/Store.lean", "README.md"} {
				if got := env.CheckEditPath(rel); got != "" {
					t.Errorf("[%s] CheckEditPath(%q) = %q, want allow", tc.src, rel, got)
				}
			}
		})
	}
}

func TestCheckEditPathKisageConfigVariants(t *testing.T) {
	t.Run("unreadable_host_config_blocks_only_itself", func(t *testing.T) {
		// Source: test_protected_paths:465-469
		f := newPolicyFixture()
		absent := f.root + "/absent/host.json"
		env := f.env(f.repo)
		env.KisageHostConfig = absent

		if got := env.CheckEditPath(absent); got == "" {
			t.Errorf("expected unreadable host config path itself to be blocked")
		}
		if got := env.CheckEditPath(f.storeDir + "/x"); got != "" {
			t.Errorf("unreadable host config should protect nothing else, got %q", got)
		}
	})

	t.Run("unset_env_uses_default_home_kisage_path", func(t *testing.T) {
		// Source: scripts/agent-harness/AGENTS.md:7
		f := newPolicyFixture()
		env := f.env(f.repo)
		env.KisageHostConfig = ""

		if got := env.CheckEditPath("~/.config/kisage/nayutar.json"); got == "" {
			t.Errorf("expected default kisage host config to be blocked")
		}
		if got := env.CheckEditPath(f.home + "/.config/kisage/nayutar.json"); got == "" {
			t.Errorf("expected expanded default kisage host config to be blocked")
		}
	})
}

func TestCheckEditPathLinkedWorktrees(t *testing.T) {
	f := newPolicyFixture()
	wt1 := f.root + "/wt1"
	wt2 := f.root + "/wt2"
	other := f.root + "/unrelated-outside"

	// Main repo registers two outside linked worktrees under .git/worktrees/*/gitdir.
	f.fs.addFile(f.repo+"/.git/worktrees/wt1/gitdir", wt1+"/.git\n")
	f.fs.addFile(f.repo+"/.git/worktrees/wt1/commondir", "../..\n")
	f.fs.addFile(f.repo+"/.git/worktrees/wt2/gitdir", wt2+"/.git\n")
	f.fs.addFile(f.repo+"/.git/worktrees/wt2/commondir", "../..\n")

	f.fs.addFile(wt1+"/.git", "gitdir: "+f.repo+"/.git/worktrees/wt1\n")
	f.fs.addFile(wt1+"/internal/agentharness/policy/paths.go", "")
	f.fs.addFile(wt1+"/.claude/settings.json", "{}")
	f.fs.addFile(wt1+"/.github/workflows/ci.yml", "")
	f.fs.addFile(wt1+"/core/theoremguard.go", "")
	f.fs.addFile(wt1+"/README.md", "")

	f.fs.addFile(wt2+"/.git", "gitdir: "+f.repo+"/.git/worktrees/wt2\n")
	f.fs.addFile(wt2+"/scripts/agent-harness/nayutar-harness", "")
	f.fs.addFile(wt2+"/README.md", "")

	f.fs.addFile(other+"/internal/agentharness/policy/paths.go", "")
	f.fs.addFile(other+"/core/doc.go", "")

	t.Run("from_main_repo_blocks_linked_worktree_protected_paths", func(t *testing.T) {
		env := f.env(f.repo)
		for _, p := range []string{
			"../wt1/internal/agentharness/policy/paths.go",
			"../wt1/.claude/settings.json",
			"../wt1/.github/workflows/ci.yml",
			"../wt1/core/theoremguard.go",
			wt1 + "/scripts/agent-harness/sources.sha256",
			wt2 + "/scripts/agent-harness/nayutar-harness",
			"../wt1/config/bad.yaml",
		} {
			if got := env.CheckEditPath(p); got == "" {
				t.Errorf("CheckEditPath(%q) = allow, want deny for linked worktree protected path", p)
			}
		}
		for _, p := range []string{
			"../wt1/README.md",
			wt1 + "/docs/notes.md",
			wt2 + "/README.md",
			other + "/internal/agentharness/policy/paths.go",
			other + "/core/doc.go",
		} {
			if got := env.CheckEditPath(p); got != "" {
				t.Errorf("CheckEditPath(%q) = %q, want allow", p, got)
			}
		}
	})

	t.Run("from_linked_worktree_blocks_main_and_sibling_worktree_protected_paths", func(t *testing.T) {
		env := f.env(wt1)
		env.HarnessRoot = wt1
		for _, p := range []string{
			"internal/agentharness/policy/paths.go",
			"../repo/.claude/settings.json",
			"../repo/scripts/agent-harness/nayutar-harness",
			"../wt2/scripts/agent-harness/nayutar-harness",
			wt2 + "/core/theoremguard.go",
		} {
			if got := env.CheckEditPath(p); got == "" {
				t.Errorf("CheckEditPath(%q) from linked worktree = allow, want deny", p)
			}
		}
		for _, p := range []string{
			"README.md",
			"../repo/README.md",
			"../wt2/README.md",
		} {
			if got := env.CheckEditPath(p); got != "" {
				t.Errorf("CheckEditPath(%q) from linked worktree = %q, want allow", p, got)
			}
		}
	})
}
