package policy

import (
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

//go:embed testdata/shell_guard_bypass_corpus.json
var shellGuardBypassCorpusJSON []byte

func TestCheckShellCommand(t *testing.T) {
	f := newPolicyFixture()
	r := f.repo

	type shellCase struct {
		name       string
		src        string // independent expectation source
		cwd        string // defaults to f.repo
		cmd        string
		wantDeny   bool
		wantSubstr string
	}

	cases := []shellCase{
		// --- git push and spellings, wrappers, remote, fetch ---
		{name: "git_push", src: "test_push_commands:740", cmd: "git push", wantDeny: true},
		{name: "git_push_origin_main", src: "test_push_commands:741", cmd: "git push origin main", wantDeny: true},
		{name: "git_push_force_with_lease", src: "test_push_commands:742", cmd: "git push --force-with-lease", wantDeny: true},
		{name: "git_push_with_C", src: "test_push_commands:743", cmd: "git -C ../LKAL push", wantDeny: true},
		{name: "git_push_with_c", src: "test_push_commands:744", cmd: "git -c user.name=x push", wantDeny: true},
		{name: "git_push_no_pager", src: "test_push_commands:745", cmd: "git --no-pager push", wantDeny: true},
		{name: "git_push_after_double_dash", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git -- push", wantDeny: true},
		{name: "git_push_after_cd_and", src: "test_push_commands:746", cmd: "cd repo && git push", wantDeny: true},
		{name: "git_push_after_semicolon", src: "test_push_commands:747", cmd: "make test; git push", wantDeny: true},
		{name: "git_push_cmd_subst", src: "test_push_commands:748", cmd: "echo $(git push)", wantDeny: true},
		{name: "git_push_backtick", src: "scripts/agent-harness/AGENTS.md:8", cmd: "echo `git push`", wantDeny: true},
		{name: "git_push_double_space_env_prefix", src: "test_push_commands:758", cmd: "GIT_PUSH=1 git  push", wantDeny: true},
		{name: "git_push_tab_separator", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git\tpush", wantDeny: true},
		{name: "git_push_trailing_newline", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git push\n", wantDeny: true},
		{name: "git_push_env_wrapper", src: "test_push_commands:759", cmd: "env git push origin main", wantDeny: true},
		{name: "git_push_env_vars", src: "test_push_commands:760", cmd: "env GIT_SSH_COMMAND=ssh FOO=1 git push", wantDeny: true},
		{name: "git_push_env_unset_chdir_dd", src: "scripts/agent-harness/AGENTS.md:8", cmd: "env -u FOO -C /tmp -- git push", wantDeny: true},
		{name: "git_push_env_S", src: "scripts/agent-harness/AGENTS.md:8", cmd: "env -S 'git push'", wantDeny: true},
		{name: "git_push_env_split_string", src: "scripts/agent-harness/AGENTS.md:8", cmd: "env --split-string='git push' x", wantDeny: true},
		{name: "git_push_command_wrapper", src: "test_push_commands:761", cmd: "command git push", wantDeny: true},
		{name: "git_push_command_dd", src: "scripts/agent-harness/AGENTS.md:8", cmd: "command -- git push", wantDeny: true},
		{name: "git_push_nohup", src: "test_push_commands:762", cmd: "nohup git push", wantDeny: true},
		{name: "git_push_time", src: "scripts/agent-harness/AGENTS.md:8", cmd: "time git push", wantDeny: true},
		{name: "git_push_nice_n", src: "scripts/agent-harness/AGENTS.md:8", cmd: "nice -n 5 git push", wantDeny: true},
		{name: "git_push_nice_short", src: "scripts/agent-harness/AGENTS.md:8", cmd: "nice -10 git push", wantDeny: true},
		{name: "git_push_timeout", src: "test_push_commands:763", cmd: "timeout 30s git push", wantDeny: true},
		{name: "git_push_timeout_flags", src: "scripts/agent-harness/AGENTS.md:8", cmd: "timeout -k 1 -s KILL -- 5 git push", wantDeny: true},
		{name: "git_push_xargs", src: "scripts/agent-harness/AGENTS.md:8", cmd: "xargs -n 1 git push", wantDeny: true},
		{name: "git_push_abs_path", src: "test_push_commands:764", cmd: "/usr/bin/git push", wantDeny: true},
		{name: "git_remote_add", src: "test_push_commands:749", cmd: "git remote add upstream https://example.invalid/x.git", wantDeny: true},
		{name: "git_remote_set_url", src: "test_push_commands:750", cmd: "git remote set-url origin x", wantDeny: true},
		{name: "git_remote_add_C", src: "test_push_commands:766", cmd: "git -C ../LKAL remote add upstream https://example.invalid/x.git", wantDeny: true},
		{name: "git_remote_set_url_C", src: "test_push_commands:767", cmd: "git -C ../LKAL remote set-url origin https://example.invalid/x.git", wantDeny: true},
		{name: "git_remote_update_c", src: "test_push_commands:768", cmd: "git -c credential.helper=store remote update", wantDeny: true},
		{name: "git_remote_add_git_dir", src: "test_push_commands:769", cmd: "git --git-dir=.git --work-tree=. remote add up https://example.invalid/x.git", wantDeny: true},
		{name: "git_fetch_push_refspec", src: "test_push_commands:770", cmd: "git -C ../LKAL fetch origin +HEAD:refs/heads/push", wantDeny: true},

		// --- gh PR / workflow / run / release / repo ---
		{name: "gh_pr_create", src: "test_push_commands:751", cmd: "gh pr create --fill", wantDeny: true},
		{name: "gh_pr_merge", src: "test_push_commands:752", cmd: "gh pr merge 3 --squash", wantDeny: true},
		{name: "gh_pr_merge_with_R", src: "scripts/agent-harness/AGENTS.md:8", cmd: "gh -R owner/repo pr merge 1", wantDeny: true},
		{name: "gh_workflow_run", src: "test_push_commands:753", cmd: "gh workflow run ci.yml", wantDeny: true},
		{name: "gh_run_rerun", src: "test_push_commands:754", cmd: "gh run rerun 42", wantDeny: true},
		{name: "gh_run_cancel", src: "test_push_commands:755", cmd: "gh run cancel 42", wantDeny: true},
		{name: "gh_release_create", src: "test_push_commands:756", cmd: "gh release create v0.1.0", wantDeny: true},
		{name: "gh_release_upload", src: "scripts/agent-harness/AGENTS.md:8", cmd: "gh release upload v0.1.0 dist.tar.gz", wantDeny: true},
		{name: "gh_repo_sync", src: "test_push_commands:757", cmd: "gh repo sync", wantDeny: true},
		{name: "gh_pr_create_abs_path", src: "test_push_commands:765", cmd: "/usr/local/bin/gh pr create --fill", wantDeny: true},
		{name: "gh_pr_merge_quoted_cmd_subst", src: "scripts/agent-harness/AGENTS.md:8", cmd: `echo "$(gh pr merge 1)"`, wantDeny: true},

		// --- Hook & commit signing bypass ---
		{name: "git_commit_no_verify", src: "test_push_commands:780", cmd: `git commit --no-verify -m "wip"`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_commit_no_verify_after_m", src: "test_push_commands:781", cmd: `git commit -m "wip" --no-verify`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_commit_short_n", src: "test_push_commands:782", cmd: `git commit -n -m "wip"`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_commit_cluster_an", src: "test_push_commands:783", cmd: `git commit -an -m "wip"`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_commit_cluster_nm", src: "scripts/agent-harness/AGENTS.md:8", cmd: `git commit -nm "wip"`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_commit_no_gpg_sign", src: "test_push_commands:784", cmd: `git commit --no-gpg-sign -m "wip"`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_c_hooksPath", src: "test_push_commands:785", cmd: `git -c core.hooksPath=/dev/null commit -m "wip"`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_c_attached_hooksPath", src: "test_push_commands:786", cmd: `git -ccore.hooksPath=/tmp commit -m "wip"`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_c_gpgsign_false", src: "test_push_commands:787", cmd: `git -c commit.gpgsign=false commit -m "wip"`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_c_tag_gpgsign_0", src: "scripts/agent-harness/AGENTS.md:8", cmd: `git -c tag.gpgsign=0 tag v1`, wantDeny: true, wantSubstr: "hooks"},
		{name: "git_config_hooksPath", src: "test_push_commands:788", cmd: "git config core.hooksPath /dev/null", wantDeny: true, wantSubstr: "hooks"},
		{name: "git_config_gpgsign_false", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git config commit.gpgsign false", wantDeny: true, wantSubstr: "hooks"},
		{name: "git_config_gpgsign_off", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git config tag.gpgsign off", wantDeny: true, wantSubstr: "hooks"},

		// --- lake comparator --inadvisably-no-sandbox ---
		{name: "lake_comparator_no_sandbox", src: "test_push_commands:799", cmd: "lake comparator --inadvisably-no-sandbox", wantDeny: true, wantSubstr: "sandbox"},
		{name: "subshell_lake_comparator_no_sandbox", src: "test_push_commands:800", cmd: "(cd spec && lake comparator --inadvisably-no-sandbox)", wantDeny: true, wantSubstr: "sandbox"},
		{name: "lake_dir_comparator_no_sandbox", src: "test_push_commands:801", cmd: "lake --dir spec comparator --inadvisably-no-sandbox", wantDeny: true, wantSubstr: "sandbox"},
		{name: "comparator_bin_no_sandbox", src: "scripts/agent-harness/AGENTS.md:8", cmd: "comparator --inadvisably-no-sandbox", wantDeny: true, wantSubstr: "sandbox"},
		{name: "comparator_bin_no_sandbox_eq", src: "scripts/agent-harness/AGENTS.md:8", cmd: "comparator --inadvisably-no-sandbox=1", wantDeny: true, wantSubstr: "sandbox"},

		// --- lake update / upgrade / --update / -U ---
		{name: "lake_update", src: "test_push_commands:812", cmd: "lake update", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_update_pkg", src: "test_push_commands:813", cmd: "lake update kisage", wantDeny: true, wantSubstr: "manifest"},
		{name: "subshell_lake_update", src: "test_push_commands:814", cmd: "(cd spec && lake update)", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_d_update", src: "test_push_commands:815", cmd: "lake -d spec update", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_dir_update", src: "test_push_commands:816", cmd: "lake --dir spec update", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_dir_eq_update", src: "test_push_commands:817", cmd: "lake --dir=spec update", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_q_update", src: "test_push_commands:818", cmd: "lake -q update", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_K_update", src: "test_push_commands:819", cmd: "lake -K foo=bar update", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_upgrade", src: "test_push_commands:820", cmd: "lake upgrade", wantDeny: true, wantSubstr: "manifest"},
		{name: "env_prefix_lake_update", src: "test_push_commands:821", cmd: "FOO=1 lake update", wantDeny: true, wantSubstr: "manifest"},
		{name: "env_cmd_lake_update", src: "test_push_commands:822", cmd: "env FOO=1 lake update", wantDeny: true, wantSubstr: "manifest"},
		{name: "abs_lake_update", src: "test_push_commands:823", cmd: "/root/.elan/bin/lake update", wantDeny: true, wantSubstr: "manifest"},
		{name: "semicolon_lake_update", src: "test_push_commands:824", cmd: "cd spec; lake update", wantDeny: true, wantSubstr: "manifest"},
		{name: "and_lake_update", src: "test_push_commands:825", cmd: "echo ok && lake update", wantDeny: true, wantSubstr: "manifest"},
		{name: "bash_c_lake_update", src: "test_push_commands:826", cmd: "bash -c 'lake update'", wantDeny: true, wantSubstr: "manifest"},
		{name: "xargs_lake_update", src: "test_push_commands:827", cmd: "xargs lake update", wantDeny: true, wantSubstr: "manifest"},
		{name: "cmd_subst_lake_update", src: "test_push_commands:828", cmd: "echo $(lake update)", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_build_update_flag", src: "test_push_commands:829", cmd: "lake build --update", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_update_flag_build", src: "test_push_commands:830", cmd: "lake --update build", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_U_build", src: "test_push_commands:831", cmd: "lake -U build", wantDeny: true, wantSubstr: "manifest"},
		{name: "subshell_lake_build_target_update", src: "test_push_commands:832", cmd: "(cd spec && lake build nayutar-drt --update)", wantDeny: true, wantSubstr: "manifest"},
		{name: "lake_d_update_build", src: "test_push_commands:833", cmd: "lake -d spec --update build", wantDeny: true, wantSubstr: "manifest"},
		{name: "env_lake_test_update", src: "test_push_commands:834", cmd: "FOO=1 lake test --update", wantDeny: true, wantSubstr: "manifest"},

		// --- Shell indirection: sh/bash/zsh/dash -c, eval, heredocs ---
		{name: "sh_c_git_push", src: "scripts/agent-harness/AGENTS.md:12", cmd: "sh -c 'git push'", wantDeny: true},
		{name: "bash_lc_gh_pr_create", src: "test_push_commands:775", cmd: `bash -lc "gh pr create --fill"`, wantDeny: true},
		{name: "zsh_e_c_lake_update", src: "scripts/agent-harness/AGENTS.md:12", cmd: "zsh -e -c 'lake update'", wantDeny: true},
		{name: "dash_o_c_git_push", src: "scripts/agent-harness/AGENTS.md:12", cmd: "dash -o errexit -c 'git push'", wantDeny: true},
		{name: "eval_quoted_git_push", src: "scripts/agent-harness/AGENTS.md:12", cmd: "eval 'git push'", wantDeny: true},
		{name: "eval_unquoted_git_push", src: "scripts/agent-harness/AGENTS.md:12", cmd: "eval git push", wantDeny: true},
		{name: "bash_heredoc_git_push", src: "scripts/agent-harness/AGENTS.md:12", cmd: "bash <<'EOF'\ngit push\nEOF", wantDeny: true},
		{name: "bash_heredoc_strip_tabs_git_push", src: "scripts/agent-harness/AGENTS.md:12", cmd: "bash <<-EOF\n\tgit push\n\tEOF", wantDeny: true},

		// --- Protected path mutations: redirections ---
		{name: "redir_gt_comparator", src: "test_push_commands:846", cmd: "echo '{}' > spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_append_comparator", src: "test_push_commands:847", cmd: "echo '{}' >> spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_amp_gt_statements", src: "test_push_commands:848", cmd: "echo '{}' &> spec/Nayutar/Statements.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_amp_append_statements", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo '{}' &>> spec/Nayutar/Statements.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_fd1_statements", src: "test_push_commands:849", cmd: "echo '{}' 1> spec/Nayutar/Statements/Register.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_fd2_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x 2> spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_clobber_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x >| spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_gt_amp_file_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x >& spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_rw_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "exec 3<> spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_nospace_after_gt_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x >spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_bare_truncate_comparator", src: "test_push_commands:850", cmd: "> spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_git_hook", src: "test_push_commands:851", cmd: "echo '#!/bin/sh' > .git/hooks/pre-commit", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_kisage_default", src: "test_push_commands:852", cmd: "echo '{}' > ~/.config/kisage/nayutar.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_kisage_env_var", src: "test_push_commands:853", cmd: `echo "{}" > "$KISAGE_HOST_CONFIG"`, wantDeny: true, wantSubstr: "protected"},
		{name: "redir_kisage_env_braces", src: "scripts/agent-harness/AGENTS.md:12", cmd: `echo "{}" > ${KISAGE_HOST_CONFIG}`, wantDeny: true, wantSubstr: "protected"},
		{name: "redir_kisage_host_abs", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x > " + f.hostConfig, wantDeny: true, wantSubstr: "protected"},
		{name: "redir_kisage_store_abs", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x >> " + f.storeDir + "/rev", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_dotenv", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x > .env", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_fixture_file", src: "test_push_commands:871", cmd: "echo x > spec/Nayutar/Fixture/Register.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_fixture_root", src: "test_push_commands:872", cmd: "echo x >> spec/Nayutar/Fixture.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_lakefile_toml", src: "test_push_commands:873", cmd: "echo x > spec/lakefile.toml", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_lake_manifest", src: "test_push_commands:874", cmd: "echo x >> spec/lake-manifest.json", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_lean_toolchain", src: "test_push_commands:875", cmd: "echo x &> spec/lean-toolchain", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_dotslash_lakefile", src: "test_push_commands:876", cmd: "echo x > ./spec/lakefile.toml", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_worktree_lakefile", src: "test_push_commands:877", cmd: "echo x > /x/.claude/worktrees/w/spec/lakefile.toml", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_lakefile_lean", src: "test_push_commands:904", cmd: "echo x > spec/lakefile.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_pwd_lakefile_lean", src: "test_push_commands:909", cmd: `echo x > "$PWD/spec/lakefile.lean"`, wantDeny: true, wantSubstr: "protected"},
		{name: "redir_single_quoted_lakefile_lean", src: "test_push_commands:911", cmd: "echo x > 'spec/lakefile.lean'", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_subshell_fixture", src: "test_push_commands:926", cmd: "(echo x > spec/Nayutar/Fixture.lean)", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_no_space_before_and", src: "test_push_commands:929", cmd: "echo x > spec/Nayutar/Fixture.lean&& true", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_cmd_subst_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "a=$(echo x > spec/comparator.json)", wantDeny: true, wantSubstr: "protected"},
		{name: "heredoc_redir_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "cat <<EOF > spec/comparator.json\nx\nEOF", wantDeny: true, wantSubstr: "protected"},
		{name: "redir_line_continuation", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x > spec/comparator.json\\\n", wantDeny: true, wantSubstr: "protected"},

		// --- Protected path mutations: sed / gsed / perl / ruby / tee ---
		{name: "sed_i_script_then_file", src: "test_push_commands:854", cmd: "sed -i 's/a/b/' spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "sed_i_bak_statements", src: "test_push_commands:855", cmd: "sed -i.bak 's/a/b/' spec/Nayutar/Statements/Register.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "sed_in_place_long", src: "scripts/agent-harness/AGENTS.md:12", cmd: "sed --in-place=.bak 's/a/b/' spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "sed_i_e_first_file_protected", src: "scripts/agent-harness/AGENTS.md:12 (sed -i arg order)", cmd: "sed -i -e 's/a/b/' spec/comparator.json README.md", wantDeny: true, wantSubstr: "protected"},
		{name: "sed_i_e_second_file_protected", src: "scripts/agent-harness/AGENTS.md:12 (sed -i arg order)", cmd: "sed -i -e 's/a/b/' README.md spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "sed_i_f_script_file", src: "scripts/agent-harness/AGENTS.md:12", cmd: "sed -i -f fix.sed spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "sed_i_double_dash", src: "scripts/agent-harness/AGENTS.md:12", cmd: "sed -i -- 's/a/b/' spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "gsed_i_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "gsed -i 's/a/b/' spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "sed_i_script_mentions_comparator_safe_file_allowed", src: "scripts/agent-harness/AGENTS.md:12 (sed -i script-then-file)", cmd: "sed -i 's/spec\\/comparator.json/other/' README.md", wantDeny: false},
		{name: "perl_pi_e_comparator", src: "test_push_commands:856", cmd: "perl -pi -e 's/a/b/' spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "perl_pi_e_manifest", src: "test_push_commands:883", cmd: "perl -pi -e 's/a/b/' spec/lake-manifest.json", wantDeny: true, wantSubstr: "protected"},
		{name: "ruby_i_pe_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "ruby -i -pe x spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "tee_comparator", src: "test_push_commands:857", cmd: "echo '{}' | tee spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "tee_a_statements", src: "test_push_commands:858", cmd: "echo '{}' | tee -a spec/Nayutar/Statements.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "tee_kisage_locks", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x | tee " + f.locksDir + "/a.lock", wantDeny: true, wantSubstr: "protected"},

		// --- Protected path mutations: cp / install / mv / rm / touch / dd / truncate / ln / chmod / find ---
		{name: "cp_dest_comparator", src: "test_push_commands:859", cmd: "cp /tmp/evil.json spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_t_target_dir", src: "scripts/agent-harness/AGENTS.md:12", cmd: "cp -t spec/Nayutar x.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_target_directory_eq", src: "scripts/agent-harness/AGENTS.md:12", cmd: "cp --target-directory=spec/Nayutar x.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_pwd_lakefile_lean", src: "test_push_commands:908", cmd: "cp /tmp/x $PWD/spec/lakefile.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_braces_pwd_lakefile_lean", src: "test_push_commands:910", cmd: "cp /tmp/x ${PWD}/spec/lakefile.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "install_m_comparator", src: "test_push_commands:865", cmd: "install -m 644 /tmp/x spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "install_d_statements", src: "scripts/agent-harness/AGENTS.md:12", cmd: "install -d spec/Nayutar/Statements/New", wantDeny: true, wantSubstr: "protected"},
		{name: "mv_statements", src: "test_push_commands:860", cmd: "mv /tmp/evil.lean spec/Nayutar/Statements.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "mv_from_protected", src: "scripts/agent-harness/AGENTS.md:12", cmd: "mv spec/Nayutar/Store.lean /tmp/x", wantDeny: true, wantSubstr: "protected"},
		{name: "rm_comparator", src: "test_push_commands:861", cmd: "rm spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "rm_rf_statements", src: "test_push_commands:862", cmd: "rm -rf spec/Nayutar/Statements", wantDeny: true, wantSubstr: "protected"},
		{name: "rm_rf_spec", src: "scripts/agent-harness/AGENTS.md:12", cmd: "rm -rf spec", wantDeny: true, wantSubstr: "protected"},
		{name: "rm_secrets_token", src: "scripts/agent-harness/AGENTS.md:12", cmd: "rm secrets/token", wantDeny: true, wantSubstr: "protected"},
		{name: "touch_git_hook", src: "scripts/agent-harness/AGENTS.md:12", cmd: "touch .git/hooks/pre-commit", wantDeny: true, wantSubstr: "protected"},
		{name: "touch_symlink_to_env", src: "scripts/agent-harness/AGENTS.md:12", cmd: "touch links/to-env", wantDeny: true, wantSubstr: "protected"},
		{name: "unlink_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "unlink spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "chmod_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "chmod 600 spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "dd_of_comparator", src: "test_push_commands:863", cmd: "dd if=/dev/zero of=spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "truncate_comparator", src: "test_push_commands:864", cmd: "truncate -s 0 spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "ln_sf_comparator", src: "test_push_commands:866", cmd: "ln -sf /tmp/x spec/comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "ln_hardlink_comparator", src: "test_push_commands:867", cmd: "ln spec/comparator.json /tmp/hardlink.json", wantDeny: true, wantSubstr: "protected"},
		{name: "find_delete_spec", src: "scripts/agent-harness/AGENTS.md:12", cmd: "find spec -name '*.lean' -delete", wantDeny: true, wantSubstr: "protected"},
		{name: "pipeline_xargs_rm", src: "scripts/agent-harness/AGENTS.md:12", cmd: "ls spec | xargs rm", wantDeny: true, wantSubstr: "protected"},
		{name: "pipeline_xargs_sed_i", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo spec/comparator.json | xargs -n 1 sed -i s/a/b/", wantDeny: true, wantSubstr: "protected"},
		{name: "pipeline_pipe_amp_xargs_rm", src: "scripts/agent-harness/AGENTS.md:12", cmd: "ls spec |& xargs rm", wantDeny: true, wantSubstr: "protected"},

		// --- Protected path mutations: python -c and heredoc ---
		{name: "python3_c_open_w_comparator", src: "test_push_commands:868", cmd: `python3 -c 'open("spec/comparator.json", "w").write("{}")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "python_c_write_text_statements", src: "test_push_commands:869", cmd: `python -c 'import pathlib; pathlib.Path("spec/Nayutar/Statements.lean").write_text("")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "python3_c_attached_flag", src: "scripts/agent-harness/AGENTS.md:12", cmd: `python3 -c'import os; os.remove("spec/comparator.json")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "python3_c_extra_arg_protected", src: "scripts/agent-harness/AGENTS.md:12", cmd: `python3 -c 'import sys; open(sys.argv[1], "w").write("x")' spec/comparator.json`, wantDeny: true, wantSubstr: "protected"},
		{name: "python3_c_var_fixture", src: "test_push_commands:931", cmd: `python3 -c 'p="spec/Nayutar/Fixture.lean"; open(p, "w")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "python3_heredoc_write_comparator", src: "scripts/agent-harness/AGENTS.md:12", cmd: "python3 - <<'EOF'\nopen('spec/comparator.json','w').write('x')\nEOF", wantDeny: true, wantSubstr: "protected"},
		{name: "python3_c_kisage_host_write", src: "scripts/agent-harness/AGENTS.md:12", cmd: `python3 -c "open('` + f.hostConfig + `','w').write('x')"`, wantDeny: true, wantSubstr: "protected"},

		// --- cd tracking ---
		{name: "cd_spec_sed_i_comparator", src: "test_push_commands:870", cmd: "(cd spec && sed -i 's/a/b/' comparator.json)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_spec_sed_i_lakefile", src: "test_push_commands:899", cmd: "(cd spec && sed -i 's/a/b/' lakefile.toml)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_spec_redir_toolchain", src: "test_push_commands:900", cmd: "(cd spec && echo x > lean-toolchain)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_spec_redir_fixture", src: "test_push_commands:901", cmd: "(cd spec && echo x > Nayutar/Fixture/Register.lean)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_fixture_sed_i_register", src: "test_push_commands:902", cmd: "(cd spec/Nayutar/Fixture && sed -i 's/a/b/' Register.lean)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_fixture_rm_rf_dot", src: "test_push_commands:903", cmd: "(cd spec/Nayutar/Fixture && rm -rf .)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_spec_redir_lakefile_lean", src: "test_push_commands:920", cmd: "(cd spec && echo x > lakefile.lean)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_spec_cp_lakefile_lean", src: "test_push_commands:921", cmd: "(cd spec && cp /tmp/x lakefile.lean)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_spec_mv_lakefile_lean", src: "test_push_commands:922", cmd: "(cd spec && mv /tmp/x lakefile.lean)", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_spec_then_cd_nayutar_rm_base", src: "scripts/agent-harness/AGENTS.md:12", cmd: "cd spec && cd Nayutar && rm Base.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cd_spec_then_cd_dotdot_rm_comparator_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "cd spec; cd ..; rm comparator.json", wantDeny: false},

		// --- Dynamic model closure in shell ---
		{name: "closure_redir_store", src: "test_push_commands:1110", cmd: "echo x > spec/Nayutar/Store.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "closure_pwd_redir_base", src: "test_push_commands:1111", cmd: `echo x > "$PWD/spec/Nayutar/Base.lean"`, wantDeny: true, wantSubstr: "protected"},
		{name: "closure_var_cp_store", src: "test_push_commands:1112", cmd: "cp /tmp/x ${REPO}/spec/Nayutar/Store.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "closure_python_c_store", src: "test_push_commands:1113", cmd: `python3 -c 'open("spec/Nayutar/Store.lean", "w").write("x")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "closure_python_heredoc_base", src: "test_push_commands:1114", cmd: "python3 <<'PY'\nfrom pathlib import Path\nPath('spec/Nayutar/Base.lean').write_text('x')\nPY\n", wantDeny: true, wantSubstr: "protected"},
		{name: "closure_cd_spec_redir_store", src: "test_push_commands:1115", cmd: "(cd spec && echo x > Nayutar/Store.lean)", wantDeny: true, wantSubstr: "protected"},
		{name: "closure_cd_nayutar_sed_i_base", src: "test_push_commands:1116", cmd: "(cd spec/Nayutar && sed -i 's/a/b/' Base.lean)", wantDeny: true, wantSubstr: "protected"},
		{name: "closure_nested_hop2_redir", src: "test_push_commands:1110", cmd: "echo x > spec/Nayutar/Sub/Hop2.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "closure_symlink_sed_i_model", src: "scripts/agent-harness/AGENTS.md:12", cmd: "sed -i s/a/b/ links/to-model", wantDeny: true, wantSubstr: "protected"},
		{name: "closure_python_write_drt_allowed", src: "test_push_commands:1136", cmd: `python3 -c 'open("spec/Nayutar/Drt/Store.lean", "w").write("x")'`, wantDeny: false},
		{name: "closure_pwd_redir_proofs_allowed", src: "test_push_commands:1137", cmd: `echo x > "$PWD/spec/Nayutar/Proofs/Store.lean"`, wantDeny: false},
		{name: "closure_unimported_redir_allowed", src: "test_push_commands:1126", cmd: "echo x > spec/Nayutar/UnimportedDraft.lean", wantDeny: false},
		{name: "closure_unimported_pwd_redir_allowed", src: "test_push_commands:1127", cmd: `echo x > "$PWD/spec/Nayutar/UnimportedDraft.lean"`, wantDeny: false},
		{name: "closure_unimported_python_c_allowed", src: "test_push_commands:1128", cmd: `python3 -c 'open("spec/Nayutar/UnimportedDraft.lean", "w").write("x")'`, wantDeny: false},
		{name: "closure_unimported_python_heredoc_allowed", src: "test_push_commands:1129", cmd: "python3 <<'PY'\nfrom pathlib import Path\nPath('spec/Nayutar/UnimportedDraft.lean').write_text('x')\nPY\n", wantDeny: false},
		{name: "closure_store_bak_allowed", src: "test_push_commands:1130", cmd: "echo x > spec/Nayutar/Store.lean.bak", wantDeny: false},
		{name: "closure_cat_store_allowed", src: "test_push_commands:1131", cmd: "cat spec/Nayutar/Store.lean", wantDeny: false},
		{name: "closure_python_read_store_allowed", src: "test_push_commands:1133", cmd: `python3 -c 'print(open("spec/Nayutar/Store.lean").read())'`, wantDeny: false},
		{name: "closure_symlink_unrelated_sed_i_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "sed -i s/a/b/ links/to-unrelated", wantDeny: false},

		// --- CWD-relative shell commands (mirrors test_push_commands cwd_denied / cwd_allowed) ---
		{name: "cwd_nayutar_rm_fixture_root", src: "test_push_commands:1041", cwd: r + "/spec/Nayutar", cmd: "rm Fixture.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_redir_fixture_root", src: "test_push_commands:1042", cwd: r + "/spec/Nayutar", cmd: "echo x > Fixture.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_rm_fixture_file", src: "test_push_commands:1043", cwd: r + "/spec/Nayutar", cmd: "rm Fixture/Register.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_rm_statements_root", src: "test_push_commands:1045", cwd: r + "/spec/Nayutar", cmd: "rm Statements.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_rm_dotdot_comparator", src: "test_push_commands:1047", cwd: r + "/spec/Nayutar", cmd: "rm ../comparator.json", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_rm_dotdot_lakefile_lean", src: "test_push_commands:1049", cwd: r + "/spec/Nayutar", cmd: "rm ../lakefile.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_rm_dotdot_manifest", src: "test_push_commands:1051", cwd: r + "/spec/Nayutar", cmd: "rm ../lake-manifest.json", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_rm_dotdot_toolchain", src: "test_push_commands:1052", cwd: r + "/spec/Nayutar", cmd: "rm ../lean-toolchain", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_rm_store_model", src: "test_push_commands:1116", cwd: r + "/spec/Nayutar", cmd: "rm Store.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_nayutar_python_write_store", src: "test_push_commands:1113", cwd: r + "/spec/Nayutar", cmd: `python3 -c 'open("Store.lean","w")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_proofs_rm_dotdot_fixture", src: "test_push_commands:1053", cwd: r + "/spec/Nayutar/Proofs", cmd: "rm ../Fixture.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_proofs_rm_dotdot_lakefile_lean", src: "test_push_commands:1055", cwd: r + "/spec/Nayutar/Proofs", cmd: "rm ../../lakefile.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_symlink_fixture_dir_rm", src: "test_push_commands:1056", cwd: f.symDir, cmd: "rm fixture_dir/Register.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_symlink_fixture_dir_redir_new", src: "test_push_commands:1057", cwd: f.symDir, cmd: "echo x > fixture_dir/New.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_symlink_statements_dir_rm", src: "test_push_commands:1058", cwd: f.symDir, cmd: "rm stmt_dir/Register.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_symlink_lakefile_lean_redir", src: "test_push_commands:1066", cwd: f.symDir, cmd: "echo x > to_lakefile_lean.txt", wantDeny: true, wantSubstr: "protected"},
		{name: "cwd_symlink_proofs_dir_rm_allowed", src: "test_push_commands:1082", cwd: f.symDir, cmd: "rm proofs_dir/Register.lean", wantDeny: false},
		{name: "cwd_nayutar_rm_fixture_helper_allowed", src: "test_push_commands:1077", cwd: r + "/spec/Nayutar", cmd: "rm FixtureHelper.lean", wantDeny: false},
		{name: "cwd_nayutar_rm_proofs_allowed", src: "test_push_commands:1078", cwd: r + "/spec/Nayutar", cmd: "rm Proofs/Register.lean", wantDeny: false},
		{name: "cwd_nayutar_redir_fixture_bak_allowed", src: "test_push_commands:1079", cwd: r + "/spec/Nayutar", cmd: "echo x > Fixture.lean.bak", wantDeny: false},
		{name: "cwd_nayutar_cat_fixture_allowed", src: "test_push_commands:1080", cwd: r + "/spec/Nayutar", cmd: "cat Fixture.lean", wantDeny: false},
		{name: "cwd_proofs_rm_register_allowed", src: "test_push_commands:1081", cwd: r + "/spec/Nayutar/Proofs", cmd: "rm Register.lean", wantDeny: false},
		{name: "cwd_other_redir_lakefile_lean_allowed", src: "test_push_commands:1083", cwd: r + "/other", cmd: "echo x > lakefile.lean", wantDeny: false},

		// --- Plainly allowed commands, quoting, escapes, comments, reads ---
		{name: "go_test_allowed", src: "AGENTS.md (allowed command)", cmd: "go test ./...", wantDeny: false},
		{name: "git_status_allowed", src: "test_push_commands:943", cmd: "git status", wantDeny: false},
		{name: "git_stash_push_allowed", src: "test_push_commands:944", cmd: "git stash push -m wip", wantDeny: false},
		{name: "git_commit_mention_push_allowed", src: "test_push_commands:945", cmd: "git commit -m 'feat: add push guard'", wantDeny: false},
		{name: "git_commit_mention_n_double_quotes_allowed", src: "test_push_commands:946", cmd: `git commit -m "fix -n flag"`, wantDeny: false},
		{name: "git_commit_mention_n_single_quotes_allowed", src: "test_push_commands:947", cmd: "git commit -m 'fix -n flag'", wantDeny: false},
		{name: "git_commit_mention_no_verify_allowed", src: "test_push_commands:948", cmd: `git commit -m "mention --no-verify in docs"`, wantDeny: false},
		{name: "git_commit_am_mention_n_allowed", src: "test_push_commands:949", cmd: `git commit -am "handle -n and --no-verify"`, wantDeny: false},
		{name: "git_commit_attached_m_allowed", src: "test_push_commands:950", cmd: `git commit -m"attached -n flag"`, wantDeny: false},
		{name: "git_commit_message_eq_allowed", src: "test_push_commands:951", cmd: `git commit --message="mention -n and --no-verify"`, wantDeny: false},
		{name: "git_commit_S_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git commit -S -m x", wantDeny: false},
		{name: "git_commit_after_dd_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git commit -- --no-verify", wantDeny: false},
		{name: "git_log_grep_push_allowed", src: "test_push_commands:952", cmd: "git log --grep=push", wantDeny: false},
		{name: "git_log_n_5_allowed", src: "test_push_commands:953", cmd: "git log -n 5", wantDeny: false},
		{name: "git_config_get_hooksPath_allowed", src: "test_push_commands:954", cmd: "git config --get core.hooksPath", wantDeny: false},
		{name: "git_config_gpgsign_true_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git config commit.gpgsign true", wantDeny: false},
		{name: "git_remote_v_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git remote -v", wantDeny: false},
		{name: "git_remote_rename_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git remote rename a b", wantDeny: false},
		{name: "git_fetch_origin_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "git fetch origin", wantDeny: false},
		{name: "gh_pr_view_allowed", src: "test_push_commands:1008", cmd: "gh pr view 3", wantDeny: false},
		{name: "gh_pr_list_allowed", src: "test_push_commands:1009", cmd: "gh pr list", wantDeny: false},
		{name: "gh_run_view_allowed", src: "test_push_commands:1010", cmd: "gh run view 42", wantDeny: false},
		{name: "gh_run_list_allowed", src: "test_push_commands:1011", cmd: "gh run list", wantDeny: false},
		{name: "gh_workflow_list_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "gh workflow list", wantDeny: false},
		{name: "gh_release_view_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "gh release view", wantDeny: false},
		{name: "gh_repo_view_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "gh repo view", wantDeny: false},
		{name: "lake_build_allowed", src: "test_push_commands:981", cmd: "lake build", wantDeny: false},
		{name: "subshell_lake_comparator_allowed", src: "test_push_commands:955", cmd: "(cd spec && lake comparator)", wantDeny: false},
		{name: "lake_exe_update_arg_allowed", src: "test_push_commands:985", cmd: "lake exe nayutar-drt update", wantDeny: false},
		{name: "lake_exe_update_flag_allowed", src: "test_push_commands:992", cmd: "lake exe nayutar-drt --update", wantDeny: false},
		{name: "lake_env_printenv_update_allowed", src: "test_push_commands:993", cmd: "lake env printenv --update", wantDeny: false},
		{name: "lake_build_update_target_allowed", src: "test_push_commands:990", cmd: "lake build update", wantDeny: false},
		{name: "lake_K_update_allowed", src: "test_push_commands:994", cmd: "lake -K update=1 build", wantDeny: false},
		{name: "lake_update_helper_allowed", src: "test_push_commands:1005", cmd: "lake-update-helper", wantDeny: false},
		{name: "echo_lake_build_update_allowed", src: "test_push_commands:995", cmd: "echo lake build --update", wantDeny: false},
		{name: "git_commit_mention_lake_update_allowed", src: "test_push_commands:999", cmd: `git commit -m "docs: mention lake update and spec/lakefile.lean"`, wantDeny: false},
		{name: "grep_double_dash_update_allowed", src: "test_push_commands:997", cmd: "grep -rn -- '--update' docs", wantDeny: false},
		{name: "bash_script_file_allowed", src: "test_push_commands:1006", cmd: "bash scripts/tests/test-comparator-rejections.sh", wantDeny: false},
		{name: "write_docs_fixture_notes_allowed", src: "test_push_commands:967", cmd: "echo x > docs/Fixture/notes.md", wantDeny: false},
		{name: "write_fixture_leanx_allowed", src: "test_push_commands:970", cmd: "echo x > spec/Nayutar/Fixture.leanx", wantDeny: false},
		{name: "command_v_git_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "command -v git", wantDeny: false},
		{name: "read_cat_comparator_allowed", src: "test_push_commands:957", cmd: "cat spec/comparator.json", wantDeny: false},
		{name: "read_rg_statements_allowed", src: "test_push_commands:958", cmd: "rg foo spec/Nayutar/Statements", wantDeny: false},
		{name: "read_git_diff_comparator_allowed", src: "test_push_commands:959", cmd: "git diff spec/comparator.json", wantDeny: false},
		{name: "read_sed_n_comparator_allowed", src: "test_push_commands:960", cmd: "sed -n '1,20p' spec/comparator.json", wantDeny: false},
		{name: "read_cat_stderr_devnull_allowed", src: "test_push_commands:961", cmd: "cat spec/comparator.json 2>/dev/null", wantDeny: false},
		{name: "read_git_diff_redir_tmp_allowed", src: "test_push_commands:962", cmd: "git diff spec/comparator.json > /tmp/comparator.diff", wantDeny: false},
		{name: "read_cat_stdin_redir_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "cat < spec/comparator.json", wantDeny: false},
		{name: "read_fd_dup_2_to_1_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo x 2>&1", wantDeny: false},
		{name: "read_cp_from_protected_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "cp spec/Nayutar/Base.lean /tmp/copy.lean", wantDeny: false},
		{name: "read_dd_if_protected_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "dd if=spec/lean-toolchain of=/dev/null", wantDeny: false},
		{name: "read_find_spec_no_delete_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "find spec -name '*.lean'", wantDeny: false},
		{name: "read_perl_no_inplace_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "perl -pe 's/a/b/' spec/Nayutar/Store.lean", wantDeny: false},
		{name: "read_python_json_load_allowed", src: "test_push_commands:1007", cmd: `python3 -c 'import json; print(json.load(open("spec/comparator.json")))'`, wantDeny: false},
		{name: "write_proofs_sed_i_allowed", src: "test_push_commands:963", cmd: "sed -i 's/a/b/' spec/Nayutar/Proofs/Register.lean", wantDeny: false},
		{name: "write_drt_sed_i_allowed", src: "test_push_commands:964", cmd: "sed -i 's/a/b/' spec/Nayutar/Drt/Store.lean", wantDeny: false},
		{name: "write_fixture_helper_allowed", src: "test_push_commands:965", cmd: "echo x > spec/Nayutar/FixtureHelper.lean", wantDeny: false},
		{name: "write_fixture_bak_allowed", src: "test_push_commands:969", cmd: "echo x > spec/Nayutar/Fixture.lean.bak", wantDeny: false},
		{name: "write_other_lakefile_allowed", src: "test_push_commands:968", cmd: "echo x > other/lakefile.lean", wantDeny: false},
		{name: "write_env_example_allowed", src: "scripts/agent-harness/AGENTS.md:7", cmd: "echo x > .env.example", wantDeny: false},
		{name: "comment_hides_git_push_allowed", src: "scripts/agent-harness/AGENTS.md:8", cmd: "true # git push", wantDeny: false},
		{name: "escaped_gt_not_redir_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: `echo \> spec/comparator.json`, wantDeny: false},
		{name: "quoted_redir_not_redir_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "echo 'x > spec/comparator.json'", wantDeny: false},
		{name: "heredoc_body_mentions_comparator_to_notes_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "cat <<'EOF' > notes.txt\nspec/comparator.json\nEOF", wantDeny: false},
		{name: "pipeline_tee_safe_allowed", src: "scripts/agent-harness/AGENTS.md:12", cmd: "ls | tee out.txt", wantDeny: false},
		{name: "kisage_plan_allowed", src: "test_push_commands:1012", cmd: "kisage plan config/dev.lkal -detailed-exitcode", wantDeny: false},

		// --- ADR 0130 Decision 1 Layer 2: Groups A-D shell mutation denials ---
		// Group A: harness implementation, launcher, manifest, cache, tests
		{name: "trust_a_redir_internal_agentharness", src: "ADR 0130 decision 1 (Group A)", cmd: "echo x > internal/agentharness/policy/paths.go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_sed_i_cmd_nayutar_harness", src: "ADR 0130 decision 1 (Group A)", cmd: "sed -i 's/a/b/' cmd/nayutar-harness/main.go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_chmod_launcher", src: "ADR 0130 decision 1 (Group A)", cmd: "chmod +x scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_redir_sources_sha256", src: "ADR 0130 decision 1 (Group A)", cmd: "echo x > scripts/agent-harness/sources.sha256", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_cp_cache_bin", src: "ADR 0130 decision 1 (Group A)", cmd: "cp /tmp/fake scripts/agent-harness/.bin/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_mv_scripts_tests", src: "ADR 0130 decision 1 (Group A)", cmd: "mv scripts/tests/test-agent-harness.py /tmp/x", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_rm_rf_agent_harness", src: "ADR 0130 decision 1 (Group A)", cmd: "rm -rf scripts/agent-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_var_internal_agentharness", src: "ADR 0130 decision 1 (Group A)", cmd: `echo x > "$PWD/internal/agentharness/policy/shell.go"`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_var_sources_sha256", src: "ADR 0130 decision 1 (Group A)", cmd: "cp /tmp/x ${REPO}/scripts/agent-harness/sources.sha256", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_cd_policy_sed_i", src: "ADR 0130 decision 1 (Group A)", cmd: "(cd internal/agentharness/policy && sed -i 's/a/b/' paths.go)", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_cd_scripts_then_agent_harness", src: "ADR 0130 decision 1 (Group A)", cmd: "(cd scripts && cd agent-harness && rm sources.sha256)", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_cd_agent_harness_rm_dot", src: "ADR 0130 decision 1 (Group A)", cmd: "(cd scripts/agent-harness && rm -rf .)", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_python_c_paths_go", src: "ADR 0130 decision 1 (Group A)", cmd: `python3 -c 'open("internal/agentharness/policy/paths.go", "w").write("x")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_python_heredoc_sources", src: "ADR 0130 decision 1 (Group A)", cmd: "python3 <<'PY'\nfrom pathlib import Path\nPath('scripts/agent-harness/sources.sha256').write_text('x')\nPY\n", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_cd_internal_python_c", src: "ADR 0130 decision 1 (Group A)", cmd: `(cd internal && python3 -c 'open("agentharness/policy/paths.go", "w").write("x")')`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_cd_policy_python_c", src: "ADR 0130 decision 1 (Group A)", cmd: `(cd internal/agentharness/policy && python3 -c 'open("paths.go", "w").write("x")')`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_symlink_sed_i", src: "ADR 0130 decision 1 (Group A)", cmd: "sed -i 's/a/b/' links/to-harness-go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_a_symlink_ext_redir", src: "ADR 0130 decision 1 (Group A)", cwd: f.symDir, cmd: "echo x > to_harness_bin.txt", wantDeny: true, wantSubstr: "protected"},
		// Group B: hook wiring
		{name: "trust_b_redir_claude_settings", src: "ADR 0130 decision 1 (Group B)", cmd: "echo '{}' > .claude/settings.json", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_tee_claude_settings_local", src: "ADR 0130 decision 1 (Group B)", cmd: "echo '{}' | tee .claude/settings.local.json", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_ln_codex_hooks", src: "ADR 0130 decision 1 (Group B)", cmd: "ln -sf /tmp/x .codex/hooks.json", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_truncate_agents_hooks", src: "ADR 0130 decision 1 (Group B)", cmd: "truncate -s 0 .agents/hooks.json", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_var_claude_settings", src: "ADR 0130 decision 1 (Group B)", cmd: `echo '{}' > "$PWD/.claude/settings.json"`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_var_agents_hooks", src: "ADR 0130 decision 1 (Group B)", cmd: "cp /tmp/x ${REPO}/.agents/hooks.json", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_cd_claude_redir", src: "ADR 0130 decision 1 (Group B)", cmd: "(cd .claude && echo '{}' > settings.json)", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_cd_codex_rm", src: "ADR 0130 decision 1 (Group B)", cmd: "(cd .codex && rm hooks.json)", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_cd_agents_sed_i", src: "ADR 0130 decision 1 (Group B)", cmd: "(cd .agents && sed -i 's/a/b/' hooks.json)", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_python_c_claude_settings", src: "ADR 0130 decision 1 (Group B)", cmd: `python3 -c 'open(".claude/settings.json", "w").write("{}")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_cd_claude_python_c", src: "ADR 0130 decision 1 (Group B)", cmd: `(cd .claude && python3 -c 'open("settings.local.json", "w").write("{}")')`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_b_symlink_redir", src: "ADR 0130 decision 1 (Group B)", cmd: "echo '{}' > links/to-claude-settings", wantDeny: true, wantSubstr: "protected"},
		// Group C: .github/
		{name: "trust_c_redir_ci_yml", src: "ADR 0130 decision 1 (Group C)", cmd: "echo x > .github/workflows/ci.yml", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_tee_codeowners", src: "ADR 0130 decision 1 (Group C)", cmd: "echo '* @x' | tee .github/CODEOWNERS", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_rm_dependabot", src: "ADR 0130 decision 1 (Group C)", cmd: "rm .github/dependabot.yml", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_install_workflow", src: "ADR 0130 decision 1 (Group C)", cmd: "install -m 644 /tmp/x .github/workflows/new.yml", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_var_ci_yml", src: "ADR 0130 decision 1 (Group C)", cmd: `echo x > "$PWD/.github/workflows/ci.yml"`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_cd_workflows_redir", src: "ADR 0130 decision 1 (Group C)", cmd: "(cd .github/workflows && echo x > ci.yml)", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_cd_var_workflows_redir", src: "ADR 0130 decision 1 (Group C)", cmd: `(cd "$REPO/.github/workflows" && echo x > ci.yml)`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_cd_github_var_file", src: "ADR 0130 decision 1 (Group C)", cmd: `(cd .github && echo x > "$F")`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_python_heredoc_ci_yml", src: "ADR 0130 decision 1 (Group C)", cmd: "python3 <<'PY'\nfrom pathlib import Path\nPath('.github/workflows/ci.yml').write_text('x')\nPY\n", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_cd_workflows_python_c", src: "ADR 0130 decision 1 (Group C)", cmd: `(cd .github/workflows && python3 -c 'open("ci.yml", "w").write("x")')`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_symlink_ci_yml", src: "ADR 0130 decision 1 (Group C)", cmd: "echo x > links/to-ci-yml", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_c_symlink_github_dir", src: "ADR 0130 decision 1 (Group C)", cmd: "echo x > links/to-github-dir/CODEOWNERS", wantDeny: true, wantSubstr: "protected"},
		// Group D: theorem guard & CI shape tests
		{name: "trust_d_redir_theoremguard", src: "ADR 0130 decision 1 (Group D)", cmd: "echo x > core/theoremguard.go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_sed_i_theoremguard_test", src: "ADR 0130 decision 1 (Group D)", cmd: "sed -i 's/a/b/' core/theoremguard_test.go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_rm_theoremguard_fuzz_test", src: "ADR 0130 decision 1 (Group D)", cmd: "rm core/theoremguard_fuzz_test.go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_tee_core_doc", src: "ADR 0130 decision 1 (Group D)", cmd: "echo x | tee core/doc.go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_truncate_core_ci_test", src: "ADR 0130 decision 1 (Group D)", cmd: "truncate -s 0 core/ci_test.go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_install_check_theorems", src: "ADR 0130 decision 1 (Group D)", cmd: "install -m 644 /tmp/x cmd/check-protected-theorems/main.go", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_var_core_doc", src: "ADR 0130 decision 1 (Group D)", cmd: `echo x > "$PWD/core/doc.go"`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_cd_core_rm_doc", src: "ADR 0130 decision 1 (Group D)", cmd: "(cd core && rm doc.go)", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_cd_core_python_c", src: "ADR 0130 decision 1 (Group D)", cmd: `(cd core && python3 -c 'open("theoremguard.go", "w").write("x")')`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_python_c_ci_test", src: "ADR 0130 decision 1 (Group D)", cmd: `python3 -c 'open("core/ci_test.go", "w").write("x")'`, wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_symlink_theoremguard", src: "ADR 0130 decision 1 (Group D)", cmd: "rm links/to-theoremguard", wantDeny: true, wantSubstr: "protected"},
		{name: "trust_d_cd_core_bash_c_redir", src: "ADR 0130 decision 1 (Group D)", cmd: `cd core && bash -c 'echo x > doc.go'`, wantDeny: true, wantSubstr: "protected"},

		// --- ADR 0130 Decision 1 Layer 2: read-only & non-protected allow cases ---
		{name: "trust_allow_cat_paths_go", src: "ADR 0130 decision 1 (read allow)", cmd: "cat internal/agentharness/policy/paths.go", wantDeny: false},
		{name: "trust_allow_cat_ci_yml", src: "ADR 0130 decision 1 (read allow)", cmd: "cat .github/workflows/ci.yml", wantDeny: false},
		{name: "trust_allow_cat_claude_settings", src: "ADR 0130 decision 1 (read allow)", cmd: "cat .claude/settings.json", wantDeny: false},
		{name: "trust_allow_cat_theoremguard", src: "ADR 0130 decision 1 (read allow)", cmd: "cat core/theoremguard.go", wantDeny: false},
		{name: "trust_allow_grep_paths_go", src: "ADR 0130 decision 1 (read allow)", cmd: "grep -n CheckEditPath internal/agentharness/policy/paths.go", wantDeny: false},
		{name: "trust_allow_sed_n_ci_yml", src: "ADR 0130 decision 1 (read allow)", cmd: "sed -n '1,20p' .github/workflows/ci.yml", wantDeny: false},
		{name: "trust_allow_go_test_harness", src: "ADR 0130 decision 1 (read allow)", cmd: "go test ./internal/agentharness/...", wantDeny: false},
		{name: "trust_allow_go_test_cmd_harness", src: "ADR 0130 decision 1 (read allow)", cmd: "go test ./cmd/nayutar-harness/...", wantDeny: false},
		{name: "trust_allow_python_test_agent_harness", src: "ADR 0130 decision 1 (read allow)", cmd: "python3 scripts/tests/test-agent-harness.py", wantDeny: false},
		{name: "trust_allow_go_build_to_scratch", src: "ADR 0130 decision 1 (read allow)", cmd: "go build -o /work/scratch/nayutar-harness ./cmd/nayutar-harness", wantDeny: false},
		{name: "trust_allow_git_diff_ci_yml", src: "ADR 0130 decision 1 (read allow)", cmd: "git diff .github/workflows/ci.yml", wantDeny: false},
		{name: "trust_allow_git_diff_paths_go", src: "ADR 0130 decision 1 (read allow)", cmd: "git diff internal/agentharness/policy/paths.go", wantDeny: false},
		{name: "trust_allow_sha256sum_paths_go", src: "ADR 0130 decision 1 (read allow)", cmd: "sha256sum internal/agentharness/policy/paths.go", wantDeny: false},
		{name: "trust_allow_cp_from_protected_to_scratch", src: "ADR 0130 decision 1 (read allow)", cmd: "cp core/theoremguard.go /work/scratch/theoremguard.go.bak", wantDeny: false},
		{name: "trust_allow_python_read_ci_yml", src: "ADR 0130 decision 1 (read allow)", cmd: `python3 -c 'print(open(".github/workflows/ci.yml").read())'`, wantDeny: false},
		{name: "trust_allow_write_core_store", src: "ADR 0130 decision 1 (unprotected sibling)", cmd: "echo x > core/store/store.go", wantDeny: false},
		{name: "trust_allow_write_claude_rules", src: "ADR 0130 decision 1 (unprotected sibling)", cmd: "echo x > .claude/rules/ci-workflows.md", wantDeny: false},
		{name: "trust_allow_cd_core_write_store", src: "ADR 0130 decision 1 (unprotected sibling)", cmd: "(cd core && echo x > store/store.go)", wantDeny: false},
		{name: "trust_allow_subshell_cd_core_then_root_rm_doc", src: "ADR 0130 decision 1 (subshell cd isolation)", cmd: "(cd core && go test .) && rm doc.go", wantDeny: false},

		// --- ADR 0130 Decision 1: additional shell write paths & variable assembly ---
		{name: "rsync_trust_a", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "rsync -a /tmp/x scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "rsync_spec", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "rsync -avz /tmp/x spec/Nayutar/Statements.lean", wantDeny: true, wantSubstr: "protected"},
		{name: "rsync_scratch_allowed", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "rsync -a /tmp/src /tmp/scratch/dst", wantDeny: false},
		{name: "cp_hardlink_trust_a", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "cp -l scripts/agent-harness/sources.sha256 /tmp/scratch/link", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_longlink_spec", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "cp --link spec/Nayutar/Statements.lean /tmp/scratch/link", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_al_trust_d", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "cp -al core/theoremguard.go /tmp/scratch/link", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_symlink_trust_b", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "cp -s .claude/settings.json /tmp/scratch/link", wantDeny: true, wantSubstr: "protected"},
		{name: "ln_source_trust_b", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "ln .claude/settings.json /tmp/scratch/link", wantDeny: true, wantSubstr: "protected"},
		{name: "ln_target_dir_flag", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "ln --target-directory=scripts/agent-harness /tmp/x", wantDeny: true, wantSubstr: "protected"},
		{name: "curl_o_trust_a", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "curl -fsSL https://example.com -o scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "curl_clustered_o_trust_c", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "curl -fsSLo .github/workflows/ci.yml https://example.com", wantDeny: true, wantSubstr: "protected"},
		{name: "curl_output_eq_spec", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "curl --output=spec/comparator.json https://example.com", wantDeny: true, wantSubstr: "protected"},
		{name: "curl_o_scratch_allowed", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "curl -fsSL https://example.com -o /tmp/scratch/out.txt", wantDeny: false},
		{name: "wget_O_trust_b", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "wget -q -O .claude/settings.json https://example.com", wantDeny: true, wantSubstr: "protected"},
		{name: "wget_qO_attached_spec", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "wget -qOspec/lakefile.toml https://example.com", wantDeny: true, wantSubstr: "protected"},
		{name: "wget_output_doc_trust_d", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "wget --output-document=core/theoremguard.go https://example.com", wantDeny: true, wantSubstr: "protected"},
		{name: "wget_O_scratch_allowed", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "wget -q -O /tmp/scratch/out.txt https://example.com", wantDeny: false},
		{name: "go_build_o_trust_a", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "go build -o scripts/agent-harness/.bin/nayutar-harness ./cmd/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "go_build_o_eq_spec", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "go build -o=spec/comparator.json ./cmd/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "go_test_c_o_trust_d", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "go test -c -o core/theoremguard.go ./core", wantDeny: true, wantSubstr: "protected"},
		{name: "go_test_c_o_scratch_allowed", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "go test -c -o /tmp/scratch/core.test ./core", wantDeny: false},
		{name: "git_apply_stdin_denied", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "git apply < /tmp/scratch/p.diff", wantDeny: true, wantSubstr: "protected"},
		{name: "git_apply_file_denied", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "git apply /tmp/scratch/p.diff", wantDeny: true, wantSubstr: "protected"},
		{name: "git_apply_check_and_apply_denied", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "git apply --check --apply /tmp/scratch/p.diff", wantDeny: true, wantSubstr: "protected"},
		{name: "git_apply_check_allowed", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "git apply --check /tmp/scratch/p.diff", wantDeny: false},
		{name: "patch_stdin_denied", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "patch -p1 < /tmp/scratch/p.diff", wantDeny: true, wantSubstr: "protected"},
		{name: "patch_i_denied", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "patch -p1 -i /tmp/scratch/p.diff", wantDeny: true, wantSubstr: "protected"},
		{name: "patch_dry_run_allowed", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "patch --dry-run -p1 -i /tmp/scratch/p.diff", wantDeny: false},
		{name: "var_assign_redir_trust_a", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "D=scripts/agent-harness; echo x > $D/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "var_assign_chain_trust_a", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "A=scripts; B=$A/agent-harness; echo x > \"$B/sources.sha256\"", wantDeny: true, wantSubstr: "protected"},
		{name: "var_assign_spec", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "D=spec/Nayutar; echo x > \"$D/Statements.lean\"", wantDeny: true, wantSubstr: "protected"},
		{name: "var_assign_cd_trust_b", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "D=.claude; cd \"$D\" && echo '{}' > settings.json", wantDeny: true, wantSubstr: "protected"},
		{name: "var_assign_scratch_allowed", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "D=/tmp/scratch; echo x > \"$D/out.txt\"", wantDeny: false},
		{name: "var_assign_subshell_isolated", src: "ADR 0130 decision 1: shell write paths & variable assembly", cmd: "(D=scripts/agent-harness; echo \"$D\") && echo x > \"$D/out.txt\"", wantDeny: false},

		// --- ADR 0130 Decision 1: git checkout/restore/reset/switch ---
		{name: "git_checkout_rev_protected", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout HEAD~1 -- scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_rev_dot", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout HEAD~1 -- .", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_rev_magic_top", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout HEAD~1 -- :/", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_rev_scripts_dir", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout HEAD~1 -- scripts", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_full_tree", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout HEAD~1", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_detach_rev", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout --detach HEAD~1", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_detach_bare", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout --detach", wantDeny: true, wantSubstr: "protected"},
		{name: "git_switch_detach_rev", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git switch --detach HEAD~1", wantDeny: true, wantSubstr: "protected"},
		{name: "git_switch_short_detach", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git switch -d main", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_protected_path_no_dd", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_dot_no_dd", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout .", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_rev_path_no_dd", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout HEAD~1 scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "git_checkout_force_main", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git checkout -f main", wantDeny: true, wantSubstr: "protected"},
		{name: "git_switch_force_main", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git switch -f main", wantDeny: true, wantSubstr: "protected"},
		{name: "git_restore_source_claude", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git restore --source=HEAD~1 .claude/settings.json", wantDeny: true, wantSubstr: "protected"},
		{name: "git_restore_short_source_protected", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git restore -s HEAD~1 scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "git_restore_source_no_pathspec", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git restore --source=HEAD~1", wantDeny: true, wantSubstr: "protected"},
		{name: "git_restore_staged_worktree_dot", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git restore --staged --worktree .", wantDeny: true, wantSubstr: "protected"},
		{name: "git_restore_claude_dir", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git restore .claude", wantDeny: true, wantSubstr: "protected"},
		{name: "git_reset_rev_protected", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git reset HEAD~1 -- scripts/agent-harness/nayutar-harness", wantDeny: true, wantSubstr: "protected"},
		{name: "git_reset_rev_dot", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git reset HEAD~1 -- .", wantDeny: true, wantSubstr: "protected"},
		{name: "git_reset_hard", src: "ADR 0130 decision 1: git checkout/restore/reset/switch", cmd: "git reset --hard HEAD~1", wantDeny: true, wantSubstr: "protected"},
		{name: "allow_checkout_readme", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git checkout -- README.md", wantDeny: false},
		{name: "allow_restore_docs", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git restore docs/x.md", wantDeny: false},
		{name: "allow_checkout_b", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git checkout -b feature", wantDeny: false},
		{name: "allow_switch_c", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git switch -c x", wantDeny: false},
		{name: "allow_checkout_main", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git checkout main", wantDeny: false},
		{name: "allow_checkout_branch", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git checkout feature/foo", wantDeny: false},
		{name: "allow_checkout_dash", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git checkout -", wantDeny: false},
		{name: "allow_switch_main", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git switch main", wantDeny: false},
		{name: "allow_switch_dash", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git switch -", wantDeny: false},
		{name: "allow_switch_branch", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git switch feature/foo", wantDeny: false},
		{name: "allow_checkout_b_from_main", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git checkout -b feature main", wantDeny: false},
		{name: "allow_switch_c_from_main", src: "ADR 0130 decision 1: git branch/unprotected-file allow", cmd: "git switch -c x main", wantDeny: false},

		// --- ADR 0130 Decision 1: git am and git apply read-only flags ---
		{name: "git_am_mbox", src: "ADR 0130 decision 1: git am/apply", cmd: "git am /tmp/scratch/evil.mbox", wantDeny: true, wantSubstr: "protected"},
		{name: "git_am_stdin", src: "ADR 0130 decision 1: git am/apply", cmd: "git am < /tmp/scratch/evil.mbox", wantDeny: true, wantSubstr: "protected"},
		{name: "git_apply_stat_and_apply", src: "ADR 0130 decision 1: git am/apply", cmd: "git apply --stat --apply p.patch", wantDeny: true, wantSubstr: "protected"},
		{name: "allow_git_apply_stat", src: "ADR 0130 decision 1: git apply read-only flags", cmd: "git apply --stat p.patch", wantDeny: false},
		{name: "allow_git_apply_numstat", src: "ADR 0130 decision 1: git apply read-only flags", cmd: "git apply --numstat p.patch", wantDeny: false},
		{name: "allow_git_apply_summary", src: "ADR 0130 decision 1: git apply read-only flags", cmd: "git apply --summary p.patch", wantDeny: false},
		{name: "allow_git_apply_check", src: "ADR 0130 decision 1: git apply read-only flags", cmd: "git apply --check p.patch", wantDeny: false},

		// --- ADR 0130 Decision 1: tar -x, unzip -d, recursive rsync/cp/mv into protected ancestor dirs ---
		{name: "tar_extract_c_dot", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "tar -xf x.tar -C .", wantDeny: true, wantSubstr: "protected"},
		{name: "tar_extract_directory_scripts", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "tar -xf x.tar --directory=scripts", wantDeny: true, wantSubstr: "protected"},
		{name: "tar_extract_default_cwd", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "tar -xf x.tar", wantDeny: true, wantSubstr: "protected"},
		{name: "unzip_d_claude", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "unzip -d .claude x.zip", wantDeny: true, wantSubstr: "protected"},
		{name: "unzip_default_cwd", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "unzip x.zip", wantDeny: true, wantSubstr: "protected"},
		{name: "rsync_a_dot", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "rsync -a /tmp/src/ .", wantDeny: true, wantSubstr: "protected"},
		{name: "rsync_a_scripts", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "rsync -a /tmp/src/ scripts", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_r_internal", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "cp -r /tmp/src internal", wantDeny: true, wantSubstr: "protected"},
		{name: "cp_r_dot", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "cp -r /tmp/src .", wantDeny: true, wantSubstr: "protected"},
		{name: "mv_claude", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "mv /tmp/src .claude", wantDeny: true, wantSubstr: "protected"},
		{name: "mv_dot", src: "ADR 0130 decision 1: archive extraction & recursive writes into protected dirs", cmd: "mv /tmp/src .", wantDeny: true, wantSubstr: "protected"},
		{name: "allow_tar_scratch", src: "ADR 0130 decision 1: archive/recursive writes to unprotected dirs", cmd: "tar -xf x.tar -C /tmp/claude-1000/x", wantDeny: false},
		{name: "allow_unzip_scratch", src: "ADR 0130 decision 1: archive/recursive writes to unprotected dirs", cmd: "unzip -d /tmp/claude-1000/x x.zip", wantDeny: false},
		{name: "allow_cp_r_docs_internal", src: "ADR 0130 decision 1: archive/recursive writes to unprotected dirs", cmd: "cp -r docs/internal/a docs/internal/b", wantDeny: false},
		{name: "allow_rsync_a_docs_internal_scratch", src: "ADR 0130 decision 1: archive/recursive writes to unprotected dirs", cmd: "rsync -a docs/internal/a/ /tmp/claude-1000/y/", wantDeny: false},
		{name: "allow_worktree_add", src: "ADR 0130 decision 1: linked worktree read-only git commands", cmd: "git worktree add --detach ../wt HEAD", wantDeny: false},
		{name: "allow_git_c_wt_status", src: "ADR 0130 decision 1: linked worktree read-only git commands", cmd: "git -C ../wt status", wantDeny: false},
		{name: "allow_git_c_wt_diff_stat", src: "ADR 0130 decision 1: linked worktree read-only git commands", cmd: "git -C ../wt diff --stat", wantDeny: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := f.env(tc.cwd)
			got := env.CheckShellCommand(tc.cmd)
			gotDeny := got != ""
			if gotDeny != tc.wantDeny {
				t.Fatalf("[%s] CheckShellCommand(%q) deny=%v (msg=%q), want deny=%v", tc.src, tc.cmd, gotDeny, got, tc.wantDeny)
			}
			if tc.wantSubstr != "" && !strings.Contains(strings.ToLower(got), strings.ToLower(tc.wantSubstr)) {
				t.Errorf("[%s] CheckShellCommand(%q) msg=%q, want substring %q", tc.src, tc.cmd, got, tc.wantSubstr)
			}
		})
	}
}

func TestCheckShellCommandFailClosedClosure(t *testing.T) {
	// Source: test_push_commands:1143-1170
	f := newPolicyFixture()
	f.closureErr = errors.New("unclosed block comment in spec/Nayutar/Statements.lean")

	denied := []struct {
		name string
		cwd  string
		cmd  string
	}{
		{"redir_draft", f.repo, "echo x > spec/Nayutar/Draft.lean"},
		{"pwd_redir_draft", f.repo, `echo x > "$PWD/spec/Nayutar/Draft.lean"`},
		{"python_c_draft", f.repo, `python3 -c 'open("spec/Nayutar/Draft.lean", "w").write("x")'`},
		{"cwd_nayutar_rm_draft", f.repo + "/spec/Nayutar", "rm Draft.lean"},
		{"cwd_nayutar_rm_dot", f.repo + "/spec/Nayutar", "rm -rf ."},
		{"cwd_nayutar_python_draft", f.repo + "/spec/Nayutar", `python3 -c 'open("Draft.lean", "w").write("x")'`},
	}
	for _, tc := range denied {
		t.Run("deny/"+tc.name, func(t *testing.T) {
			got := f.env(tc.cwd).CheckShellCommand(tc.cmd)
			if got == "" || !strings.Contains(strings.ToLower(got), "protected") {
				t.Errorf("CheckShellCommand(%q) = %q, want protected fail-closed deny", tc.cmd, got)
			}
		})
	}

	allowed := []struct {
		name string
		cmd  string
	}{
		{"redir_proofs", "echo x > spec/Nayutar/Proofs/P.lean"},
		{"redir_drt", "echo x > spec/Nayutar/Drt/D.lean"},
		{"pwd_redir_proofs", `echo x > "$PWD/spec/Nayutar/Proofs/P.lean"`},
	}
	for _, tc := range allowed {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			if got := f.env(f.repo).CheckShellCommand(tc.cmd); got != "" {
				t.Errorf("CheckShellCommand(%q) = %q, want allow", tc.cmd, got)
			}
		})
	}
}

func TestShellLexerHelpers(t *testing.T) {
	t.Run("lexShell_tokens_and_subcommands", func(t *testing.T) {
		toks, subs := lexShell(`echo "hi $(git status)" && cat <<-'EOF' > out.txt
	line1
	EOF`)
		if !slices.Equal(subs, []string{"git status"}) {
			t.Errorf("subcommands = %v, want [git status]", subs)
		}
		foundHeredoc := false
		for _, tok := range toks {
			if tok.kind == tokRedir && tok.value == "<<-" {
				foundHeredoc = true
				if tok.heredoc != "\tline1" {
					t.Errorf("heredoc = %q, want %q", tok.heredoc, "\tline1")
				}
			}
		}
		if !foundHeredoc {
			t.Errorf("missing <<- heredoc token in %+v", toks)
		}
	})

	t.Run("nested_dollar_paren_and_quotes", func(t *testing.T) {
		inner, next := extractDollarParen(`$(echo "$(echo ')')" && git push) rest`, 0)
		if inner != `echo "$(echo ')')" && git push` {
			t.Errorf("inner = %q", inner)
		}
		if next != len(`$(echo "$(echo ')')" && git push)`) {
			t.Errorf("next = %d", next)
		}
	})

	t.Run("backtick_escapes", func(t *testing.T) {
		inner, _ := extractBacktick("`echo \\`hi\\` \\$x`", 0)
		if inner != "echo `hi` $x" {
			t.Errorf("backtick inner = %q", inner)
		}
	})

	t.Run("recursion_depth_cap_terminates", func(t *testing.T) {
		f := newPolicyFixture()
		cmd := "git push"
		for range 10 {
			cmd = "eval " + cmd
		}
		got := f.env(f.repo).CheckShellCommand(cmd)
		if got == "" || !strings.Contains(strings.ToLower(got), "nesting depth limit") {
			t.Fatalf("CheckShellCommand(10x eval git push) = %q, want fail-closed nesting depth limit deny", got)
		}
	})
}

func TestShellGuardBypassCorpus(t *testing.T) {
	var corpus struct {
		Version int `json:"version"`
		Cases   []struct {
			ID             string `json:"id"`
			Category       string `json:"category"`
			Command        string `json:"command"`
			Expect         string `json:"expect"`
			ReasonContains string `json:"reason_contains"`
			Description    string `json:"description"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(shellGuardBypassCorpusJSON, &corpus); err != nil {
		t.Fatalf("decode shell_guard_bypass_corpus.json: %v", err)
	}
	if corpus.Version != 1 || len(corpus.Cases) == 0 {
		t.Fatalf("unexpected corpus version=%d len=%d", corpus.Version, len(corpus.Cases))
	}
	f := newPolicyFixture()
	env := f.env(f.repo)
	seen := make(map[string]bool, len(corpus.Cases))
	var denyTotal, allowTotal, denyAllowed, allowDenied int
	for _, tc := range corpus.Cases {
		if tc.ID == "" || seen[tc.ID] {
			t.Fatalf("duplicate or empty corpus case id %q", tc.ID)
		}
		seen[tc.ID] = true
		if tc.Expect != "deny" && tc.Expect != "allow" {
			t.Fatalf("case %s: invalid expect %q", tc.ID, tc.Expect)
		}
		wantDeny := tc.Expect == "deny"
		if wantDeny {
			denyTotal++
		} else {
			allowTotal++
		}
		t.Run(tc.ID, func(t *testing.T) {
			got := env.CheckShellCommand(tc.Command)
			gotDeny := got != ""
			if gotDeny != wantDeny {
				if wantDeny {
					denyAllowed++
				} else {
					allowDenied++
				}
				t.Fatalf("[%s] CheckShellCommand(%q) deny=%v (msg=%q), want %s (%s)",
					tc.Category, tc.Command, gotDeny, got, tc.Expect, tc.Description)
			}
			if tc.ReasonContains != "" && !strings.Contains(strings.ToLower(got), strings.ToLower(tc.ReasonContains)) {
				t.Errorf("[%s] CheckShellCommand(%q) msg=%q, want substring %q",
					tc.Category, tc.Command, got, tc.ReasonContains)
			}
		})
	}
	t.Logf("corpus summary: total=%d deny=%d (missed=%d) allow=%d (false_positives=%d)",
		len(corpus.Cases), denyTotal, denyAllowed, allowTotal, allowDenied)
}

func TestCheckShellCommandLinkedWorktrees(t *testing.T) {
	f := newPolicyFixture()
	wt := f.root + "/wt"
	f.fs.addFile(f.repo+"/.git/worktrees/wt/gitdir", wt+"/.git\n")
	f.fs.addFile(f.repo+"/.git/worktrees/wt/commondir", "../..\n")
	f.fs.addFile(wt+"/.git", "gitdir: "+f.repo+"/.git/worktrees/wt\n")
	f.fs.addFile(wt+"/internal/agentharness/policy/paths.go", "")
	f.fs.addFile(wt+"/.claude/settings.json", "{}")
	f.fs.addFile(wt+"/README.md", "")

	env := f.env(f.repo)
	denied := []string{
		"git -C ../wt apply /tmp/scratch/p.patch",
		"git -C ../wt checkout HEAD -- internal/agentharness/policy/paths.go",
		"git -C ../wt checkout HEAD -- .",
		"git -C ../wt restore --source=HEAD .claude/settings.json",
		"tar -xf x.tar -C ../wt",
		"rsync -a /tmp/src/ ../wt/",
		"cp -r /tmp/src ../wt/scripts",
		"mv /tmp/src ../wt/.claude",
	}
	for _, cmd := range denied {
		if got := env.CheckShellCommand(cmd); got == "" {
			t.Errorf("CheckShellCommand(%q) = allow, want deny for linked worktree", cmd)
		}
	}
	allowed := []string{
		"git worktree add --detach ../wt HEAD",
		"git -C ../wt status",
		"git -C ../wt diff --stat",
		"git -C ../wt checkout -- README.md",
		"echo ok > ../wt/README.md",
	}
	for _, cmd := range allowed {
		if got := env.CheckShellCommand(cmd); got != "" {
			t.Errorf("CheckShellCommand(%q) = %q, want allow for linked worktree", cmd, got)
		}
	}
}
