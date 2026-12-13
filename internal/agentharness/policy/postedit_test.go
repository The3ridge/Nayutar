package policy

import (
	"slices"
	"strings"
	"testing"
)

type recordedCall struct {
	dir  string
	name string
	args []string
}

func TestCheckEditedPath(t *testing.T) {
	f := newPolicyFixture()
	r := f.repo

	// Add post-edit fixture files matching test_post_edit_checks and differential_test.go.
	f.fs.addFile(r+"/config/solo.lkal", "x = 1\n")
	f.fs.addFile(r+"/config/orphan.schema.lkal", "lkal-schema = \"0.3\"\n")
	f.fs.addFile(r+"/config/DEV.LKAL", "x = 1\n")
	f.fs.addFile(r+"/config/.lkal", "x = 1\n")
	f.fs.addFile(r+"/docs/ADR/0099-settled.md", "REWRITTEN_SETTLED_BODY\n")
	f.fs.addFile(r+"/docs/ADR/0100-draft.md", "DRAFT_INCOMPLETE\n")
	f.fs.addFile(r+"/docs/ADR/0002-new.md", "NEW\n")
	f.fs.addFile(r+"/docs/ADR/sub/x.md", "nested\n")
	f.fs.addFile(r+"/docs/ADR/README.txt", "notes\n")
	f.fs.addFile(f.root+"/outside/x.lkal", "x = 1\n")
	f.fs.addFile(f.root+"/outside/docs/ADR/0001-settled.md", "REWRITTEN_SETTLED_BODY\n")
	f.fs.addSymlink(r+"/links/to-lkal", "../config/dev.lkal")
	f.fs.addSymlink(r+"/links/to-adr", "../docs/ADR/0099-settled.md")
	f.fs.addSymlink(r+"/links/to-nul", "../config/dev.lkal\x00")

	t.Run("tool_selection_success_cases", func(t *testing.T) {
		cases := []struct {
			name      string
			src       string
			cwd       string
			path      string
			wantCalls []recordedCall
		}{
			{
				name: "solo_lkal_runs_fmt_and_check",
				src:  "test_post_edit_checks:1264",
				path: "config/solo.lkal",
				wantCalls: []recordedCall{
					{r, "lkal", []string{"fmt", "-w", r + "/config/solo.lkal"}},
					{r, "lkal", []string{"check", r + "/config/solo.lkal"}},
				},
			},
			{
				name: "paired_lkal_runs_schema_check",
				src:  "test_post_edit_checks:1330",
				path: "config/dev.lkal",
				wantCalls: []recordedCall{
					{r, "lkal", []string{"fmt", "-w", r + "/config/dev.lkal"}},
					{r, "lkal", []string{"check", r + "/config/dev.lkal"}},
					{r, "lkal", []string{"check", "--schema", r + "/config/dev.schema.lkal", r + "/config/dev.lkal"}},
				},
			},
			{
				name: "paired_schema_lkal_runs_schema_check_and_doc_check",
				src:  "test_post_edit_checks:1314",
				path: "config/dev.schema.lkal",
				wantCalls: []recordedCall{
					{r, "lkal", []string{"fmt", "-w", r + "/config/dev.schema.lkal"}},
					{r, "lkal", []string{"check", r + "/config/dev.schema.lkal"}},
					{r, "lkal", []string{"schema", "check", r + "/config/dev.schema.lkal"}},
					{r, "lkal", []string{"check", "--schema", r + "/config/dev.schema.lkal", r + "/config/dev.lkal"}},
				},
			},
			{
				name: "orphan_schema_lkal_skips_paired_doc_check",
				src:  "scripts/agent-harness/AGENTS.md:9",
				path: "config/orphan.schema.lkal",
				wantCalls: []recordedCall{
					{r, "lkal", []string{"fmt", "-w", r + "/config/orphan.schema.lkal"}},
					{r, "lkal", []string{"check", r + "/config/orphan.schema.lkal"}},
					{r, "lkal", []string{"schema", "check", r + "/config/orphan.schema.lkal"}},
				},
			},
			{
				name: "uppercase_lkal_still_checked",
				src:  "scripts/agent-harness/AGENTS.md:9",
				path: "config/DEV.LKAL",
				wantCalls: []recordedCall{
					{r, "lkal", []string{"fmt", "-w", r + "/config/DEV.LKAL"}},
					{r, "lkal", []string{"check", r + "/config/DEV.LKAL"}},
				},
			},
			{
				name: "symlink_to_lkal_checks_resolved_target",
				src:  "scripts/agent-harness/AGENTS.md:9",
				path: "links/to-lkal",
				wantCalls: []recordedCall{
					{r, "lkal", []string{"fmt", "-w", r + "/config/dev.lkal"}},
					{r, "lkal", []string{"check", r + "/config/dev.lkal"}},
					{r, "lkal", []string{"check", "--schema", r + "/config/dev.schema.lkal", r + "/config/dev.lkal"}},
				},
			},
			{
				name: "outside_repo_lkal_still_checked",
				src:  "test_post_edit_checks:1445",
				path: f.root + "/outside/x.lkal",
				wantCalls: []recordedCall{
					{r, "lkal", []string{"fmt", "-w", f.root + "/outside/x.lkal"}},
					{r, "lkal", []string{"check", f.root + "/outside/x.lkal"}},
				},
			},
			{
				name:      "deleted_lkal_skipped_cleanly",
				src:       "test_post_edit_checks:1380",
				path:      "config/deleted.lkal",
				wantCalls: nil,
			},
			{
				name:      "dot_lkal_filename_has_no_extension_and_skips",
				src:       "scripts/agent-harness/AGENTS.md:9",
				path:      "config/.lkal",
				wantCalls: nil,
			},
			{
				name: "adr_runs_docdag_immutable_check_from_repo_root",
				src:  "test_post_edit_checks:1391",
				path: "docs/ADR/0002-new.md",
				wantCalls: []recordedCall{
					{r, "docdag", []string{"validate", "--immutable-since", "HEAD", "--touching", "docs/ADR/0002-new.md"}},
				},
			},
			{
				name: "adr_from_subdir_cwd_resolves_repo_root_and_rel",
				src:  "scripts/agent-harness/AGENTS.md:9",
				cwd:  r + "/other",
				path: "../docs/ADR/0002-new.md",
				wantCalls: []recordedCall{
					{r, "docdag", []string{"validate", "--immutable-since", "HEAD", "--touching", "docs/ADR/0002-new.md"}},
				},
			},
			{
				name: "symlink_to_adr_checks_resolved_adr",
				src:  "scripts/agent-harness/AGENTS.md:9",
				path: "links/to-adr",
				wantCalls: []recordedCall{
					{r, "docdag", []string{"validate", "--immutable-since", "HEAD", "--touching", "docs/ADR/0099-settled.md"}},
				},
			},
			{
				name:      "nested_dir_under_adr_ignored",
				src:       "scripts/agent-harness/AGENTS.md:9",
				path:      "docs/ADR/sub/x.md",
				wantCalls: nil,
			},
			{
				name:      "non_md_in_adr_ignored",
				src:       "scripts/agent-harness/AGENTS.md:9",
				path:      "docs/ADR/README.txt",
				wantCalls: nil,
			},
			{
				name:      "adr_directory_itself_ignored",
				src:       "scripts/agent-harness/AGENTS.md:9",
				path:      "docs/ADR",
				wantCalls: nil,
			},
			{
				name:      "outside_repo_adr_ignored",
				src:       "scripts/agent-harness/AGENTS.md:9",
				path:      f.root + "/outside/docs/ADR/0001-settled.md",
				wantCalls: nil,
			},
			{
				name:      "unrelated_go_file_ignored",
				src:       "scripts/agent-harness/AGENTS.md:9",
				path:      "core/doc.go",
				wantCalls: nil,
			},
			{
				name:      "docdag_yaml_ignored",
				src:       "scripts/agent-harness/AGENTS.md:9",
				path:      "docdag.yaml",
				wantCalls: nil,
			},
			{
				name:      "cyclic_symlink_falls_back_cleanly",
				src:       "scripts/agent-harness/AGENTS.md:9",
				path:      "links/loop-a",
				wantCalls: nil,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var gotCalls []recordedCall
				run := func(dir, name string, args ...string) (string, string, int, bool) {
					gotCalls = append(gotCalls, recordedCall{dir, name, slices.Clone(args)})
					return "", "", 0, true
				}
				got := f.env(tc.cwd).CheckEditedPath(tc.path, run)
				if got != "" {
					t.Fatalf("[%s] CheckEditedPath(%q) = %q, want empty", tc.src, tc.path, got)
				}
				if len(gotCalls) != len(tc.wantCalls) {
					t.Fatalf("[%s] got %d calls %+v, want %d calls %+v", tc.src, len(gotCalls), gotCalls, len(tc.wantCalls), tc.wantCalls)
				}
				for i := range tc.wantCalls {
					if gotCalls[i].dir != tc.wantCalls[i].dir || gotCalls[i].name != tc.wantCalls[i].name || !slices.Equal(gotCalls[i].args, tc.wantCalls[i].args) {
						t.Errorf("[%s] call[%d] = %+v, want %+v", tc.src, i, gotCalls[i], tc.wantCalls[i])
					}
				}
			})
		}
	})

	t.Run("failure_reporting_and_missing_tools", func(t *testing.T) {
		cases := []struct {
			name          string
			src           string
			path          string
			run           Run
			wantErr       bool
			wantSubstrs   []string
			wantNotSubstr string
		}{
			{
				name: "lkal_check_failure_reported",
				src:  "test_post_edit_checks:1295",
				path: "config/solo.lkal",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					if args[0] == "check" {
						return "", "lkal check: validation error\n", 1, true
					}
					return "", "", 0, true
				},
				wantErr:     true,
				wantSubstrs: []string{"lkal check: validation error"},
			},
			{
				name: "lkal_failure_with_empty_output_uses_fallback",
				src:  "scripts/agent-harness/AGENTS.md:9",
				path: "config/solo.lkal",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					return "", "", 1, true
				},
				wantErr:     true,
				wantSubstrs: []string{"lkal fmt failed"},
			},
			{
				name: "lkal_schema_check_failure_reported",
				src:  "test_post_edit_checks:1357",
				path: "config/orphan.schema.lkal",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					if args[0] == "schema" {
						return "", "lkal schema check: L601 invalid schema\n", 1, true
					}
					return "", "", 0, true
				},
				wantErr:     true,
				wantSubstrs: []string{"L601 invalid schema"},
			},
			{
				name: "lkal_paired_schema_violation_reported",
				src:  "test_post_edit_checks:1343",
				path: "config/dev.lkal",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					if len(args) >= 2 && args[0] == "check" && args[1] == "--schema" {
						return "", "lkal check --schema: L501 type mismatch\n", 1, true
					}
					return "", "", 0, true
				},
				wantErr:     true,
				wantSubstrs: []string{"L501 type mismatch"},
			},
			{
				name: "lkal_missing_from_PATH_fails_closed",
				src:  "test_post_edit_checks:1369",
				path: "config/solo.lkal",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					return "", "", 1, false
				},
				wantErr:     true,
				wantSubstrs: []string{"'lkal' executable not found"},
			},
			{
				name: "settled_adr_rewrite_reports_immutable_violation_and_guidance",
				src:  "test_post_edit_checks:1391",
				path: "docs/ADR/0099-settled.md",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					return "docs/ADR/0099-settled.md:8: ERROR immutable_violation: body changed after settlement\nunrelated warning\n", "", 1, true
				},
				wantErr:       true,
				wantSubstrs:   []string{"immutable_violation", "--supersedes"},
				wantNotSubstr: "unrelated warning",
			},
			{
				name: "draft_adr_missing_section_without_immutable_violation_allowed",
				src:  "test_post_edit_checks:1416",
				path: "docs/ADR/0100-draft.md",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					return "docs/ADR/0100-draft.md:4: ERROR missing_section: draft missing section\n", "", 1, true
				},
				wantErr: false,
			},
			{
				name: "docdag_exit_2_without_immutable_violation_fails_closed",
				src:  "policy/postedit.go",
				path: "docs/ADR/0099-settled.md",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					return "", "docdag: unknown flag --immutable-since\n", 2, true
				},
				wantErr:     true,
				wantSubstrs: []string{"exit 2", "unknown flag --immutable-since"},
			},
			{
				name: "docdag_exit_3_without_immutable_violation_fails_closed",
				src:  "policy/postedit.go",
				path: "docs/ADR/0099-settled.md",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					return "", "docdag: fatal: bad revision HEAD\n", 3, true
				},
				wantErr:     true,
				wantSubstrs: []string{"exit 3", "fatal: bad revision HEAD"},
			},
			{
				name: "docdag_exit_2_empty_output_fails_closed",
				src:  "policy/postedit.go",
				path: "docs/ADR/0099-settled.md",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					return "", "", 2, true
				},
				wantErr:     true,
				wantSubstrs: []string{"exit 2", "docs/ADR/0099-settled.md"},
			},
			{
				name: "docdag_missing_from_PATH_fails_closed",
				src:  "test_post_edit_checks:1425",
				path: "docs/ADR/0099-settled.md",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					return "", "", 1, false
				},
				wantErr:     true,
				wantSubstrs: []string{"'docdag' executable not found"},
			},
			{
				name: "embedded_nul_in_plain_path_reports_failure",
				src:  "policy/postedit.go",
				path: "README.md\x00",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					t.Errorf("unexpected tool call %s %v", name, args)
					return "", "", 0, true
				},
				wantErr:     true,
				wantSubstrs: []string{"post_edit_checks:", "could not be safely resolved"},
			},
			{
				name: "embedded_nul_in_lkal_path_reports_failure",
				src:  "policy/postedit.go",
				path: "config/dev.lkal\x00",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					t.Errorf("unexpected tool call %s %v", name, args)
					return "", "", 0, true
				},
				wantErr:     true,
				wantSubstrs: []string{"post_edit_checks:", "could not be safely resolved"},
			},
			{
				name: "embedded_nul_in_symlink_target_reports_failure",
				src:  "policy/postedit.go",
				path: "links/to-nul",
				run: func(dir, name string, args ...string) (string, string, int, bool) {
					t.Errorf("unexpected tool call %s %v", name, args)
					return "", "", 0, true
				},
				wantErr:     true,
				wantSubstrs: []string{"post_edit_checks:", "could not be safely resolved"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := f.env(r).CheckEditedPath(tc.path, tc.run)
				gotErr := got != ""
				if gotErr != tc.wantErr {
					t.Fatalf("[%s] CheckEditedPath(%q) err=%v (msg=%q), want err=%v", tc.src, tc.path, gotErr, got, tc.wantErr)
				}
				for _, sub := range tc.wantSubstrs {
					if !strings.Contains(got, sub) {
						t.Errorf("[%s] msg=%q, want substring %q", tc.src, got, sub)
					}
				}
				if tc.wantNotSubstr != "" && strings.Contains(got, tc.wantNotSubstr) {
					t.Errorf("[%s] msg=%q, must not contain %q", tc.src, got, tc.wantNotSubstr)
				}
			})
		}
	})
}
