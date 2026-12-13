package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCheckProtectedTheoremsAcceptsTheRepository(t *testing.T) {
	if err := CheckProtectedTheorems(repoRoot(t)); err != nil {
		t.Fatal(err)
	}
}

func TestDeletingProtectedTheoremFromProofsFailsWithDiagnostic(t *testing.T) {
	root := copyProtectedSpec(t)
	proof := filepath.Join(root, "spec", "Nayutar", "Proofs", "Register.lean")
	src := readFile(t, proof)
	updated := deleteTheoremBlock(src, "Register.step_revision_monotone")
	if updated == src {
		t.Fatal("proof fixture was not changed")
	}
	writeFile(t, proof, updated)

	const want = "missing protected theorem: Nayutar.Fixture.Register.step_revision_monotone in solution module Nayutar.Proofs"
	err := CheckProtectedTheorems(root)
	if err == nil {
		t.Fatal("deleted proof theorem was accepted")
	}
	if err.Error() != want {
		t.Fatalf("CheckProtectedTheorems() = %q, want %q", err.Error(), want)
	}

	code, out := runProtectedTheoremCheck(t, root)
	if code != 1 {
		t.Fatalf("checker exit = %d, want 1\n%s", code, out)
	}
	if strings.TrimSpace(out) != want {
		t.Fatalf("checker output = %q, want %q", strings.TrimSpace(out), want)
	}
}

func TestDeletingProtectedTheoremFromStatementsFailsWithDiagnostic(t *testing.T) {
	root := copyProtectedSpec(t)
	path := filepath.Join(root, "spec", "Nayutar", "Statements", "Register.lean")
	src := readFile(t, path)
	updated := deleteTheoremBlock(src, "Register.step_revision_monotone")
	writeFile(t, path, updated)

	err := CheckProtectedTheorems(root)
	if err == nil {
		t.Fatal("deleted statement theorem was accepted")
	}
	const want = "missing protected theorem: Nayutar.Fixture.Register.step_revision_monotone in challenge module Nayutar.Statements"
	if err.Error() != want {
		t.Fatalf("CheckProtectedTheorems() = %q, want %q", err.Error(), want)
	}
}

func TestUnimportedProtectedTheoremIsMissing(t *testing.T) {
	root := copyProtectedSpec(t)
	path := filepath.Join(root, "spec", "Nayutar", "Proofs.lean")
	src := readFile(t, path)
	updated := strings.Replace(src, "import Nayutar.Proofs.Register\n", "", 1)
	if updated == src {
		t.Fatal("proof root import was not removed")
	}
	writeFile(t, path, updated)

	err := CheckProtectedTheorems(root)
	if err == nil {
		t.Fatal("unimported proof module was accepted")
	}
	for _, name := range []string{
		"Nayutar.Fixture.Register.step_revision_monotone",
		"Nayutar.Fixture.Register.step_rejected_unchanged",
		"Nayutar.Fixture.Register.step_accepted_bumps",
	} {
		line := "missing protected theorem: " + name + " in solution module Nayutar.Proofs"
		if !strings.Contains(err.Error(), line) {
			t.Errorf("diagnostic missing %q\n%s", line, err.Error())
		}
	}
	if strings.Contains(err.Error(), "challenge module") {
		t.Errorf("statements were reported missing:\n%s", err.Error())
	}
}

func TestWeakenedSorryAndExtraAxiomStayDeclared(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(string) string
	}{
		{
			name: "weakened statement",
			mutate: func(src string) string {
				return strings.Replace(src, "r.revision ≤", "r.revision <", 1)
			},
		},
		{
			name: "sorry",
			mutate: func(src string) string {
				return strings.Replace(src,
					"theorem Register.step_revision_monotone (r : Register) (op : Op) : r.revision ≤ (r.step op).state.revision := by\n  cases op with",
					"theorem Register.step_revision_monotone (r : Register) (op : Op) : r.revision ≤ (r.step op).state.revision := by\n  sorry\n  cases op with",
					1)
			},
		},
		{
			name: "extra axiom",
			mutate: func(src string) string {
				return strings.Replace(src, "namespace Nayutar.Fixture\n", "namespace Nayutar.Fixture\n\naxiom nayutarGuardAx : True\n", 1)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := copyProtectedSpec(t)
			path := filepath.Join(root, "spec", "Nayutar", "Proofs", "Register.lean")
			src := readFile(t, path)
			updated := tc.mutate(src)
			if updated == src {
				t.Fatal("proof fixture was not changed")
			}
			writeFile(t, path, updated)
			if err := CheckProtectedTheorems(root); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWrongNamespaceProtectedTheoremIsRejected(t *testing.T) {
	const want = "missing protected theorem: Nayutar.Fixture.Register.step_revision_monotone in solution module Nayutar.Proofs"

	cases := []struct {
		name        string
		replacement string
	}{
		{
			name:        "short name in wrong namespace",
			replacement: "end Nayutar.Fixture\n\nnamespace Wrong\ntheorem step_revision_monotone : True := trivial\nend Wrong\n",
		},
		{
			name:        "qualified suffix in wrong namespace",
			replacement: "end Nayutar.Fixture\n\nnamespace Wrong\ntheorem Register.step_revision_monotone : True := trivial\nend Wrong\n",
		},
		{
			name:        "qualified suffix outside namespace",
			replacement: "end Nayutar.Fixture\n\ntheorem Register.step_revision_monotone : True := trivial\n",
		},
		{
			name:        "root escape with incomplete name",
			replacement: "theorem _root_.Register.step_revision_monotone : True := trivial\nend Nayutar.Fixture\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := copyProtectedSpec(t)
			proof := filepath.Join(root, "spec", "Nayutar", "Proofs", "Register.lean")
			src := deleteTheoremBlock(readFile(t, proof), "Register.step_revision_monotone")
			updated := strings.Replace(src, "end Nayutar.Fixture", tc.replacement, 1)
			if updated == src {
				t.Fatal("proof fixture was not changed")
			}
			writeFile(t, proof, updated)

			err := CheckProtectedTheorems(root)
			if err == nil {
				t.Fatal("wrong-namespace theorem was accepted")
			}
			if err.Error() != want {
				t.Fatalf("CheckProtectedTheorems() = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestSameShortNameInDistinctNamespacesIsAccepted(t *testing.T) {
	root := t.TempDir()
	copyBaseProtectionFiles(t, root)
	writeSpecTree(t, root, map[string]string{
		"spec/comparator.json": `{
  "challenge_module": "Nayutar.Statements",
  "solution_module": "Nayutar.Proofs",
  "theorem_names": [
    "Nayutar.Watch.step_monotone",
    "Nayutar.Ownership.step_monotone"
  ]
}`,
		"spec/Nayutar/Statements.lean": "import Nayutar.Statements.Watch\nimport Nayutar.Statements.Ownership\n",
		"spec/Nayutar/Statements/Watch.lean": strings.Join([]string{
			"namespace Nayutar.Watch",
			"theorem step_monotone : True := by sorry",
			"end Nayutar.Watch",
		}, "\n"),
		"spec/Nayutar/Statements/Ownership.lean": strings.Join([]string{
			"namespace Nayutar.Ownership",
			"theorem step_monotone : True := by sorry",
			"end Nayutar.Ownership",
		}, "\n"),
		"spec/Nayutar/Proofs.lean": "module\npublic import Nayutar.Proofs.Watch\npublic import Nayutar.Proofs.Ownership\n",
		"spec/Nayutar/Proofs/Watch.lean": strings.Join([]string{
			"namespace Nayutar.Watch",
			"theorem step_monotone : True := trivial",
			"end Nayutar.Watch",
		}, "\n"),
		"spec/Nayutar/Proofs/Ownership.lean": strings.Join([]string{
			"namespace Nayutar.Ownership",
			"theorem step_monotone : True := trivial",
			"end Nayutar.Ownership",
		}, "\n"),
	})

	if err := CheckProtectedTheorems(root); err != nil {
		t.Fatalf("CheckProtectedTheorems() = %v, want nil", err)
	}
}

func TestPrivateProtectedTheoremIsRejected(t *testing.T) {
	const want = "missing protected theorem: Nayutar.Fixture.Register.step_revision_monotone in solution module Nayutar.Proofs"

	for _, prefix := range []string{
		"private theorem Register.step_revision_monotone",
		"@[simp] private theorem Register.step_revision_monotone",
		"private @[simp] noncomputable theorem Register.step_revision_monotone",
	} {
		t.Run(prefix, func(t *testing.T) {
			root := copyProtectedSpec(t)
			proof := filepath.Join(root, "spec", "Nayutar", "Proofs", "Register.lean")
			src := readFile(t, proof)
			updated := strings.Replace(src, "theorem Register.step_revision_monotone", prefix, 1)
			if updated == src {
				t.Fatal("proof fixture was not changed")
			}
			writeFile(t, proof, updated)

			err := CheckProtectedTheorems(root)
			if err == nil {
				t.Fatal("private theorem was accepted")
			}
			if err.Error() != want {
				t.Fatalf("CheckProtectedTheorems() = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestBlockCommentsAndStringsAreIgnored(t *testing.T) {
	const want = "missing protected theorem: Nayutar.Fixture.Register.step_revision_monotone in solution module Nayutar.Proofs"

	cases := []struct {
		name string
		stub string
	}{
		{
			name: "block comment",
			stub: "/- theorem Register.step_revision_monotone : True := trivial -/",
		},
		{
			name: "nested block comment",
			stub: "/- outer /- inner -/\ntheorem Register.step_revision_monotone : True := trivial\n-/",
		},
		{
			name: "string literal with escaped quote",
			stub: `def msg : String := "quote \" theorem Register.step_revision_monotone : True := trivial"`,
		},
		{
			name: "interpolated string literal",
			stub: `def msg : String := s!"{"theorem Register.step_revision_monotone : True := trivial"}"`,
		},
		{
			name: "raw string literal",
			stub: `def msg : String := r#"theorem Register.step_revision_monotone : True := trivial"#`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := copyProtectedSpec(t)
			proof := filepath.Join(root, "spec", "Nayutar", "Proofs", "Register.lean")
			src := deleteTheoremBlock(readFile(t, proof), "Register.step_revision_monotone")
			updated := strings.Replace(src, "namespace Nayutar.Fixture\n", "namespace Nayutar.Fixture\n"+tc.stub+"\n", 1)
			writeFile(t, proof, updated)

			err := CheckProtectedTheorems(root)
			if err == nil {
				t.Fatal("commented or quoted theorem was accepted")
			}
			if err.Error() != want {
				t.Fatalf("CheckProtectedTheorems() = %q, want %q", err.Error(), want)
			}
		})
	}

	t.Run("block-commented import", func(t *testing.T) {
		root := copyProtectedSpec(t)
		proofRoot := filepath.Join(root, "spec", "Nayutar", "Proofs.lean")
		writeFile(t, proofRoot, "/- import Nayutar.Proofs.Register -/\n")
		if err := CheckProtectedTheorems(root); err == nil {
			t.Fatal("block-commented import was accepted")
		}
	})
}

func TestMultilineDocstringDoesNotDuplicateTheorem(t *testing.T) {
	root := copyProtectedSpec(t)
	proof := filepath.Join(root, "spec", "Nayutar", "Proofs", "Register.lean")
	src := readFile(t, proof)
	doc := strings.Join([]string{
		"/--",
		"Proves theorem Register.step_revision_monotone",
		"and mentions theorem Nayutar.Fixture.Register.step_revision_monotone.",
		"-/",
		"theorem Register.step_revision_monotone",
	}, "\n")
	updated := strings.Replace(src, "theorem Register.step_revision_monotone", doc, 1)
	if updated == src {
		t.Fatal("proof fixture was not changed")
	}
	writeFile(t, proof, updated)

	if err := CheckProtectedTheorems(root); err != nil {
		t.Fatalf("CheckProtectedTheorems() = %v, want nil", err)
	}
}

func TestLeanSyntaxFormsScopesAndImportsParseCleanly(t *testing.T) {
	imports := leanImports(strings.Join([]string{
		"/-! Module header doc mentioning import Fake.Module -/",
		"-- import Commented.Out",
		"import Nayutar.A Nayutar.B",
		"public import Nayutar.C Nayutar.D",
		"meta import Nayutar.E",
		"namespace Nayutar",
	}, "\n"))
	wantImports := []string{"Nayutar.A", "Nayutar.B", "Nayutar.C", "Nayutar.D", "Nayutar.E"}
	if !slices.Equal(imports, wantImports) {
		t.Fatalf("leanImports() = %v, want %v", imports, wantImports)
	}

	src := strings.Join([]string{
		"open Unrelated.Namespace",
		"namespace Nayutar.Fixture",
		"def quoteChar : Char := '\"'",
		"def helper (x' : Nat) : Nat := x'",
		"section Helpers",
		"theorem foo(r : Nat) : True := trivial",
		"theorem bar: True := trivial",
		"theorem baz.{u, v} (α : Sort u) (β : Sort v) : True := trivial",
		"theorem",
		"  multiline",
		"  : True := trivial",
		"mutual",
		"  def f : Nat → Nat | 0 => 0 | n + 1 => g n",
		"  def g : Nat → Nat | 0 => 0 | n + 1 => f n",
		"end",
		"@[simp, inline] protected noncomputable theorem prot : True := trivial",
		"private def privHelper : Nat := 0",
		"theorem afterPrivDef : True := trivial",
		"private theorem hidden : True := trivial",
		"theorem _root_.Top.escaped : True := trivial",
		"end Helpers",
		"section",
		"  indentedCustomCommand arg",
		"  theorem inAnonSection : True := trivial",
		"end",
		"  indentedAfterEnd arg",
		"theorem stillInNamespace : True := trivial",
		"end Nayutar.Fixture",
		"theorem atRoot : True := trivial",
	}, "\n")

	got := leanTheoremDecls(src)
	want := []string{
		"Nayutar.Fixture.foo",
		"Nayutar.Fixture.bar",
		"Nayutar.Fixture.baz",
		"Nayutar.Fixture.multiline",
		"Nayutar.Fixture.prot",
		"Nayutar.Fixture.afterPrivDef",
		"Top.escaped",
		"Nayutar.Fixture.inAnonSection",
		"Nayutar.Fixture.stillInNamespace",
		"atRoot",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("leanTheoremDecls() =\n  %v\nwant\n  %v", got, want)
	}
}

func TestAnonymousSectionAndEndIgnoreNextLineIndentedTokens(t *testing.T) {
	src := strings.Join([]string{
		"namespace Outer",
		"section",
		"  CustomCommand x",
		"  theorem inside : True := trivial",
		"end",
		"  AnotherCommand y",
		"theorem afterAnonEnd : True := trivial",
		"end Outer",
		"theorem outside : True := trivial",
	}, "\n")

	got := leanTheoremDecls(src)
	want := []string{"Outer.inside", "Outer.afterAnonEnd", "outside"}
	if !slices.Equal(got, want) {
		t.Fatalf("leanTheoremDecls() = %v, want %v", got, want)
	}
}

func TestComparatorRejectionScriptCoversTheNegativeCases(t *testing.T) {
	script := readRepoFile(t, "scripts/tests/test-comparator-rejections.sh")
	if strings.Contains(script, "--inadvisably-no-sandbox") {
		t.Error("rejection script must not pass --inadvisably-no-sandbox")
	}
	for _, needle := range []string{
		"lake comparator",
		"./cmd/check-protected-theorems",
		"missing protected theorem",
		"weakened",
		"sorry",
		"axiom",
	} {
		if !strings.Contains(script, needle) {
			t.Errorf("rejection script missing %s", needle)
		}
	}
}

func TestProtectedModelClosureMatchesRepository(t *testing.T) {
	root := repoRoot(t)
	goModels, err := ProtectedModelClosure(root)
	if err != nil {
		t.Fatalf("ProtectedModelClosure() error = %v", err)
	}
	if len(goModels) == 0 {
		t.Fatal("ProtectedModelClosure() returned empty closure")
	}
	modelSet := make(map[string]bool, len(goModels))
	for _, rel := range goModels {
		if !strings.HasPrefix(rel, "spec/Nayutar/") || !strings.HasSuffix(rel, ".lean") {
			t.Errorf("closure entry %q is outside spec/Nayutar/*.lean", rel)
		}
		if strings.HasPrefix(rel, "spec/Nayutar/Statements/") || rel == "spec/Nayutar/Statements.lean" ||
			strings.HasPrefix(rel, "spec/Nayutar/Proofs/") || rel == "spec/Nayutar/Proofs.lean" ||
			strings.HasPrefix(rel, "spec/Nayutar/Drt/") || rel == "spec/Nayutar/Drt.lean" {
			t.Errorf("closure entry %q must not belong to Statements, Proofs, or Drt", rel)
		}
		if _, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); readErr != nil {
			t.Errorf("closure entry %q does not exist on disk: %v", rel, readErr)
		}
		modelSet[rel] = true
	}

	pyModels := runPythonClosure(t, root, root)
	if !slices.Equal(goModels, pyModels) {
		t.Fatalf("repo closure mismatch:\n  go: %v\n  py: %v", goModels, pyModels)
	}

	if errs := checkClaudeSettingsProtection(root, goModels); len(errs) > 0 {
		t.Fatalf(".claude/settings.json coverage errors: %v", errors.Join(errs...))
	}
	if errs := checkCodeownersProtection(root, goModels); len(errs) > 0 {
		t.Fatalf(".github/CODEOWNERS coverage errors: %v", errors.Join(errs...))
	}

	// Every individual Edit(spec/Nayutar/<Model>.lean) (or leading-slash form)
	// deny rule outside ADR 0021 fixed paths must refer to a member of the closure.
	var settings struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, ".claude/settings.json")), &settings); err != nil {
		t.Fatalf("parse .claude/settings.json: %v", err)
	}
	fixedModelDenies := map[string]bool{
		"spec/Nayutar/Statements.lean": true,
		"spec/Nayutar/Fixture.lean":    true,
	}
	for _, rule := range settings.Permissions.Deny {
		if !strings.HasPrefix(rule, "Edit(") || !strings.HasSuffix(rule, ")") {
			continue
		}
		pat := strings.TrimSpace(rule[len("Edit(") : len(rule)-1])
		if strings.HasPrefix(pat, "./") {
			pat = pat[2:]
		} else if strings.HasPrefix(pat, "/") {
			pat = pat[1:]
		}
		if !strings.HasPrefix(pat, "spec/Nayutar/") || !strings.HasSuffix(pat, ".lean") {
			continue
		}
		if strings.ContainsAny(pat, "*?") || fixedModelDenies[pat] {
			continue
		}
		if !modelSet[pat] {
			t.Errorf("stale deny rule %q in .claude/settings.json refers to %q which is not in ProtectedModelClosure", rule, pat)
		}
	}
}

func TestProtectedModelClosureFailClosedCases(t *testing.T) {
	t.Run("missing local module", func(t *testing.T) {
		root := copyProtectedSpec(t)
		stmtPath := filepath.Join(root, "spec", "Nayutar", "Statements", "Register.lean")
		writeFile(t, stmtPath, "import Nayutar.Fixture.Register\nimport Nayutar.DoesNotExist\n\nnamespace Nayutar.Fixture\ntheorem Register.step_revision_monotone (r : Register) (op : Op) : True := by sorry\nend Nayutar.Fixture\n")

		_, err := ProtectedModelClosure(root)
		if err == nil {
			t.Fatal("expected error for missing local module")
		}
		if !strings.Contains(err.Error(), "spec/Nayutar/DoesNotExist.lean") {
			t.Fatalf("error = %q, want mention of spec/Nayutar/DoesNotExist.lean", err.Error())
		}
		if err := CheckProtectedTheorems(root); err == nil || !strings.Contains(err.Error(), "DoesNotExist") {
			t.Fatalf("CheckProtectedTheorems() = %v, want missing module error", err)
		}
	})

	t.Run("missing transitive local module", func(t *testing.T) {
		root := copyProtectedSpec(t)
		modelPath := filepath.Join(root, "spec", "Nayutar", "Store.lean")
		writeFile(t, modelPath, "import Nayutar.MissingTransitive\n"+readFile(t, modelPath))

		_, err := ProtectedModelClosure(root)
		if err == nil || !strings.Contains(err.Error(), "spec/Nayutar/MissingTransitive.lean") {
			t.Fatalf("ProtectedModelClosure() = %v, want missing transitive module error", err)
		}
	})

	for _, tc := range []struct {
		name string
		imp  string
	}{
		{"Proofs root", "Nayutar.Proofs"},
		{"Proofs submodule", "Nayutar.Proofs.Register"},
		{"Drt root", "Nayutar.Drt"},
		{"Drt submodule", "Nayutar.Drt.Store"},
	} {
		t.Run("boundary violation "+tc.name, func(t *testing.T) {
			root := copyProtectedSpec(t)
			modelPath := filepath.Join(root, "spec", "Nayutar", "Store.lean")
			writeFile(t, modelPath, "import "+tc.imp+"\n"+readFile(t, modelPath))

			_, err := ProtectedModelClosure(root)
			if err == nil {
				t.Fatalf("expected boundary violation for import %s", tc.imp)
			}
			if !strings.Contains(err.Error(), "boundary violation") || !strings.Contains(err.Error(), tc.imp) {
				t.Fatalf("error = %q, want boundary violation naming %s", err.Error(), tc.imp)
			}
			if err := CheckProtectedTheorems(root); err == nil || !strings.Contains(err.Error(), "boundary violation") {
				t.Fatalf("CheckProtectedTheorems() = %v, want boundary violation", err)
			}
		})
	}

	t.Run("unknown external import rejected", func(t *testing.T) {
		root := copyProtectedSpec(t)
		modelPath := filepath.Join(root, "spec", "Nayutar", "Store.lean")
		writeFile(t, modelPath, "import UnknownExternal.Model\n"+readFile(t, modelPath))

		_, err := ProtectedModelClosure(root)
		if err == nil || !strings.Contains(err.Error(), "unknown external import") || !strings.Contains(err.Error(), "UnknownExternal.Model") {
			t.Fatalf("ProtectedModelClosure() = %v, want unknown external import error", err)
		}
	})

	t.Run("allowed external imports accepted", func(t *testing.T) {
		root := copyProtectedSpec(t)
		modelPath := filepath.Join(root, "spec", "Nayutar", "Store.lean")
		writeFile(t, modelPath, "import Init\nimport Std.Data.HashMap\nimport Lean.Data.Json\nimport Kisage.Core\n"+readFile(t, modelPath))

		if _, err := ProtectedModelClosure(root); err != nil {
			t.Fatalf("ProtectedModelClosure() = %v, want nil for stdlib and [[require]] imports", err)
		}
	})
}

func TestCheckProtectedTheoremsDetectsProtectionGaps(t *testing.T) {
	t.Run("missing .claude/settings.json deny entry", func(t *testing.T) {
		root := copyProtectedSpec(t)
		settingsPath := filepath.Join(root, ".claude", "settings.json")
		updated := strings.Replace(readFile(t, settingsPath), `"Edit(spec/Nayutar/Store.lean)",`, "", 1)
		writeFile(t, settingsPath, updated)

		err := CheckProtectedTheorems(root)
		if err == nil {
			t.Fatal("missing settings.json deny rule was accepted")
		}
		if !strings.Contains(err.Error(), "spec/Nayutar/Store.lean") || !strings.Contains(err.Error(), ".claude/settings.json") {
			t.Fatalf("error = %q, want missing spec/Nayutar/Store.lean in .claude/settings.json", err.Error())
		}

		code, out := runProtectedTheoremCheck(t, root)
		if code != 1 {
			t.Fatalf("checker exit = %d, want 1\n%s", code, out)
		}
		if !strings.Contains(out, "spec/Nayutar/Store.lean") {
			t.Fatalf("checker output = %q, want spec/Nayutar/Store.lean", out)
		}
	})

	t.Run("glob coverage in .claude/settings.json", func(t *testing.T) {
		if !globToRegexp("spec/Nayutar/Fixture/**").MatchString("spec/Nayutar/Fixture/Register.lean") {
			t.Error("Fixture/** did not match Fixture/Register.lean")
		}
		if !globToRegexp("spec/Nayutar/Fixture/**").MatchString("spec/Nayutar/Fixture/Sub/Deep.lean") {
			t.Error("Fixture/** did not match nested Fixture/Sub/Deep.lean")
		}
		if globToRegexp("spec/Nayutar/Fixture/**").MatchString("spec/Nayutar/Fixture.lean") {
			t.Error("Fixture/** must not match Fixture.lean")
		}
		if globToRegexp("spec/Nayutar/Fixture/**").MatchString("spec/Nayutar/FixtureHelper.lean") {
			t.Error("Fixture/** must not match FixtureHelper.lean")
		}
		if !globToRegexp("spec/Nayutar/*.lean").MatchString("spec/Nayutar/Store.lean") {
			t.Error("*.lean did not match Store.lean")
		}
		if globToRegexp("spec/Nayutar/*.lean").MatchString("spec/Nayutar/Fixture/Register.lean") {
			t.Error("*.lean must not match nested Fixture/Register.lean")
		}
		if !globToRegexp("**/Store.lean").MatchString("spec/Nayutar/Store.lean") {
			t.Error("**/Store.lean did not match spec/Nayutar/Store.lean")
		}
		if !globToRegexp("/spec/Nayutar/Store.lean").MatchString("spec/Nayutar/Store.lean") {
			t.Error("/spec/Nayutar/Store.lean did not match spec/Nayutar/Store.lean")
		}
		if !globToRegexp("/spec/Nayutar/Fixture/**").MatchString("spec/Nayutar/Fixture/Register.lean") {
			t.Error("/spec/Nayutar/Fixture/** did not match spec/Nayutar/Fixture/Register.lean")
		}
		if !globToRegexp("./spec/Nayutar/Store.lean").MatchString("spec/Nayutar/Store.lean") {
			t.Error("./spec/Nayutar/Store.lean did not match spec/Nayutar/Store.lean")
		}
		if globToRegexp("//spec/Nayutar/Store.lean").MatchString("spec/Nayutar/Store.lean") {
			t.Error("//spec/Nayutar/Store.lean (filesystem absolute) must not match repo-relative spec/Nayutar/Store.lean")
		}

		root := copyProtectedSpec(t)
		settingsPath := filepath.Join(root, ".claude", "settings.json")
		writeFile(t, settingsPath, `{"permissions":{"deny":["Edit(spec/Nayutar/**)"]}}`)
		if err := CheckProtectedTheorems(root); err != nil {
			t.Fatalf("CheckProtectedTheorems() with ** glob = %v, want nil", err)
		}
		writeFile(t, settingsPath, `{"permissions":{"deny":["Edit(/spec/Nayutar/**)"]}}`)
		if err := CheckProtectedTheorems(root); err != nil {
			t.Fatalf("CheckProtectedTheorems() with leading / glob = %v, want nil", err)
		}
		writeFile(t, settingsPath, `{"permissions":{"deny":["Edit(/spec/Nayutar/Store.lean)"]}}`)
		if errs := checkClaudeSettingsProtection(root, []string{"spec/Nayutar/Store.lean"}); len(errs) > 0 {
			t.Fatalf("checkClaudeSettingsProtection() with leading / file rule = %v, want nil", errs)
		}

		migratedRoot := copyProtectedSpec(t)
		migratedSettingsPath := filepath.Join(migratedRoot, ".claude", "settings.json")
		migratedSettings := strings.ReplaceAll(readFile(t, migratedSettingsPath), `"Edit(spec/`, `"Edit(/spec/`)
		writeFile(t, migratedSettingsPath, migratedSettings)
		if err := CheckProtectedTheorems(migratedRoot); err != nil {
			t.Fatalf("CheckProtectedTheorems() with all Edit(spec/...) migrated to Edit(/spec/...) = %v, want nil", err)
		}
		if code, out := runProtectedTheoremCheck(t, migratedRoot); code != 0 {
			t.Fatalf("checker CLI with all Edit(/spec/...) rules exited %d: %s", code, out)
		}
	})

	t.Run("missing CODEOWNERS coverage", func(t *testing.T) {
		root := copyProtectedSpec(t)
		coPath := filepath.Join(root, ".github", "CODEOWNERS")
		writeFile(t, coPath, "/.github/ @Kaikei-e\n")

		err := CheckProtectedTheorems(root)
		if err == nil {
			t.Fatal("missing CODEOWNERS coverage was accepted")
		}
		for _, want := range []string{"spec/Nayutar/Store.lean", "spec/Nayutar/Fixture/Register.lean", ".github/CODEOWNERS"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error missing %q:\n%s", want, err.Error())
			}
		}
	})

	t.Run("unowned CODEOWNERS override fails closed", func(t *testing.T) {
		root := copyProtectedSpec(t)
		coPath := filepath.Join(root, ".github", "CODEOWNERS")
		writeFile(t, coPath, readFile(t, coPath)+"\n/spec/Nayutar/Store.lean\n")

		err := CheckProtectedTheorems(root)
		if err == nil {
			t.Fatal("unowned CODEOWNERS override was accepted")
		}
		if !strings.Contains(err.Error(), "spec/Nayutar/Store.lean") || !strings.Contains(err.Error(), ".github/CODEOWNERS") {
			t.Fatalf("error = %q, want spec/Nayutar/Store.lean in .github/CODEOWNERS", err.Error())
		}
	})

	t.Run("unwired guard_protected_paths.py detected", func(t *testing.T) {
		root := copyProtectedSpec(t)
		p := filepath.Join(root, "scripts", "agent-harness", "guard_protected_paths.py")
		writeFile(t, p, "def check_target_path(raw_path, trust_boundary):\n    return None\n")

		err := CheckProtectedTheorems(root)
		if err == nil || !strings.Contains(err.Error(), "guard_protected_paths.py") || !strings.Contains(err.Error(), "spec/Nayutar/Store.lean") {
			t.Fatalf("CheckProtectedTheorems() = %v, want guard_protected_paths.py failure", err)
		}
	})

	t.Run("unwired guard_push_commands.py detected", func(t *testing.T) {
		root := copyProtectedSpec(t)
		p := filepath.Join(root, "scripts", "agent-harness", "guard_push_commands.py")
		src := strings.Replace(readFile(t, p), "match_dynamic_model_token(", "disabled_token_check(", 1)
		writeFile(t, p, src)

		err := CheckProtectedTheorems(root)
		if err == nil || !strings.Contains(err.Error(), "guard_push_commands.py") || !strings.Contains(err.Error(), "$VAR") {
			t.Fatalf("CheckProtectedTheorems() = %v, want guard_push_commands.py $VAR failure", err)
		}
	})
}

func TestGoAndPythonClosureParityAndGuardEnforcement(t *testing.T) {
	root := repoRoot(t)
	goRepoModels, err := ProtectedModelClosure(root)
	if err != nil {
		t.Fatalf("ProtectedModelClosure(repo): %v", err)
	}
	pyRepoModels := runPythonClosure(t, root, root)
	if !slices.Equal(goRepoModels, pyRepoModels) {
		t.Fatalf("repo closure mismatch:\n  go: %v\n  py: %v", goRepoModels, pyRepoModels)
	}

	synth := t.TempDir()
	copyBaseProtectionFiles(t, synth)
	writeSpecTree(t, synth, map[string]string{
		"spec/comparator.json": `{
  "challenge_module": "Nayutar.Statements",
  "solution_module": "Nayutar.Proofs",
  "theorem_names": ["Nayutar.Parity.ok"]
}`,
		"spec/Nayutar/Statements.lean": strings.Join([]string{
			"-- import Nayutar.IgnoredLine",
			"/- flat block comment import Nayutar.IgnoredBlock -/",
			"module",
			"prelude",
			"public import Nayutar.Statements.Parity",
			"/-! Module doc mentioning import Nayutar.IgnoredDoc -/",
		}, "\n") + "\n",
		"spec/Nayutar/Statements/Parity.lean": strings.Join([]string{
			"module",
			"import all Nayutar.HopA",
			"meta import Nayutar.«HopB»",
			"namespace Nayutar.Parity",
			"theorem ok : True := by sorry",
			"end Nayutar.Parity",
		}, "\n") + "\n",
		"spec/Nayutar/Proofs.lean":        "import Nayutar.Proofs.Parity\n",
		"spec/Nayutar/Proofs/Parity.lean": "namespace Nayutar.Parity\ntheorem ok : True := trivial\nend Nayutar.Parity\n",
		"spec/Nayutar/HopA.lean":          "module\nimport Kisage\npublic meta import Nayutar.Sub.HopC\n",
		"spec/Nayutar/HopB.lean":          "import Init\nimport Std\n",
		"spec/Nayutar/Sub/HopC.lean":      "namespace Nayutar.Sub\nend Nayutar.Sub\n",
		"spec/Nayutar/Unimported.lean":    "namespace Nayutar.Unimported\nend Nayutar.Unimported\n",
	})

	goSynth, err := ProtectedModelClosure(synth)
	if err != nil {
		t.Fatalf("ProtectedModelClosure(synth): %v", err)
	}
	wantSynth := []string{
		"spec/Nayutar/HopA.lean",
		"spec/Nayutar/HopB.lean",
		"spec/Nayutar/Sub/HopC.lean",
	}
	if !slices.Equal(goSynth, wantSynth) {
		t.Fatalf("go synthetic closure = %v, want %v", goSynth, wantSynth)
	}
	pySynth := runPythonClosure(t, root, synth)
	if !slices.Equal(goSynth, pySynth) {
		t.Fatalf("synthetic closure mismatch:\n  go: %v\n  py: %v", goSynth, pySynth)
	}

	// Verify live Python guards reject every model in the real repository closure across Edit, $VAR Bash, and inline Python.
	script := `
import json, pathlib, sys
sys.path.insert(0, sys.argv[1])
import guard_protected_paths as gpp
import guard_push_commands as gpc

root = pathlib.Path(sys.argv[2]).resolve()
models = json.loads(sys.argv[3])
errors = []
for rel in models:
    if gpp.check_target_path(str(root / rel), [], (root,)) is None:
        errors.append(f"guard_protected_paths allowed {rel}")
    for cmd in (
        f"echo x > {rel}",
        f'echo x > "$PWD/{rel}"',
        f"python3 -c 'open(\"{rel}\", \"w\").write(\"x\")'",
    ):
        if gpc.check_shell_command(cmd) is None:
            errors.append(f"guard_push_commands allowed {cmd}")
if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
`
	modelsJSON, err := json.Marshal(goRepoModels)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-c", script, filepath.Join(root, "scripts", "agent-harness"), root, string(modelsJSON))
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("live Python guard check failed: %v\n%s", err, out)
	}
}

func TestProtectedTrustRootCoversAllFourGroups(t *testing.T) {
	root := repoRoot(t)
	paths := []string{
		// Group A: harness implementation, launcher, manifest, and tests
		"internal/agentharness/policy/paths.go",
		"internal/agentharness/selfcheck/selfcheck.go",
		"cmd/nayutar-harness/main.go",
		"scripts/agent-harness/nayutar-harness",
		"scripts/agent-harness/sources.sha256",
		"scripts/agent-harness/guard_protected_paths.py",
		"scripts/tests/test-agent-harness.py",
		// Group B: hook wiring
		".claude/settings.json",
		".claude/settings.local.json",
		".codex/hooks.json",
		".agents/hooks.json",
		// Group C: CI, CODEOWNERS, and Dependabot
		".github/workflows/ci.yml",
		".github/CODEOWNERS",
		".github/dependabot.yml",
		// Group D: theorem-guard and CI-shape checks
		"core/theoremguard.go",
		"core/theoremguard_test.go",
		"core/theoremguard_fuzz_test.go",
		"core/doc.go",
		"core/ci_test.go",
		"cmd/check-protected-theorems/main.go",
	}

	if errs := checkCodeownersProtection(root, paths); len(errs) > 0 {
		t.Fatalf(".github/CODEOWNERS coverage errors: %v", errors.Join(errs...))
	}
	if errs := checkClaudeSettingsProtection(root, paths); len(errs) > 0 {
		t.Fatalf(".claude/settings.json permissions.deny coverage errors: %v", errors.Join(errs...))
	}

	script := `
import json, pathlib, sys
sys.path.insert(0, sys.argv[1])
import guard_protected_paths as gpp
import guard_push_commands as gpc

root = pathlib.Path(sys.argv[2]).resolve()
paths = json.loads(sys.argv[3])
errors = []
for rel in paths:
    if gpp.check_target_path(str(root / rel), [], (root,)) is None:
        errors.append(f"guard_protected_paths allowed {rel}")
    for cmd in (
        f"echo x > {rel}",
        f'echo x > "$PWD/{rel}"',
        f"python3 -c 'open(\"{rel}\", \"w\").write(\"x\")'",
    ):
        if gpc.check_shell_command(cmd) is None:
            errors.append(f"guard_push_commands allowed {cmd}")
if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
`
	pathsJSON, err := json.Marshal(paths)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-c", script, filepath.Join(root, "scripts", "agent-harness"), root, string(pathsJSON))
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("live Python guard check for trust-root groups failed: %v\n%s", err, out)
	}
}

func runPythonClosure(t *testing.T, repo, target string) []string {
	t.Helper()
	script := `
import json, pathlib, sys
sys.path.insert(0, sys.argv[1])
import guard_protected_paths as gpp
models, err = gpp.protected_model_closure(pathlib.Path(sys.argv[2]))
if err is not None:
    print(err, file=sys.stderr)
    sys.exit(1)
print(json.dumps(sorted(models)))
`
	cmd := exec.Command("python3", "-c", script, filepath.Join(repo, "scripts", "agent-harness"), target)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("python3 protected_model_closure(%s): %v\n%s", target, err, out)
	}
	var got []string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("parse python3 closure output %q: %v", string(out), err)
	}
	return got
}

func copyBaseProtectionFiles(t *testing.T, dst string) {
	t.Helper()
	srcRoot := repoRoot(t)
	rels := []string{
		"spec/lakefile.toml",
		".claude/settings.json",
		".github/CODEOWNERS",
		"scripts/agent-harness/hook_payload.py",
		"scripts/agent-harness/guard_protected_paths.py",
		"scripts/agent-harness/guard_push_commands.py",
	}
	for _, rel := range rels {
		data, err := os.ReadFile(filepath.Join(srcRoot, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dst, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func copyProtectedSpec(t *testing.T) string {
	t.Helper()
	srcRoot := repoRoot(t)
	dst := t.TempDir()
	copyBaseProtectionFiles(t, dst)
	rels := []string{
		"spec/comparator.json",
	}
	matches, err := filepath.Glob(filepath.Join(srcRoot, "spec", "Nayutar", "*.lean"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range matches {
		rels = append(rels, "spec/Nayutar/"+filepath.Base(m))
	}
	for _, dir := range []string{
		"spec/Nayutar/Statements",
		"spec/Nayutar/Proofs",
		"spec/Nayutar/Fixture",
	} {
		walkRoot := filepath.Join(srcRoot, filepath.FromSlash(dir))
		if err := filepath.WalkDir(walkRoot, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || filepath.Ext(path) != ".lean" {
				return nil
			}
			rel, err := filepath.Rel(srcRoot, path)
			if err != nil {
				return err
			}
			rels = append(rels, filepath.ToSlash(rel))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range rels {
		data, err := os.ReadFile(filepath.Join(srcRoot, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dst, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func writeSpecTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		out := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func deleteTheoremBlock(src, decl string) string {
	lines := strings.Split(src, "\n")
	var out []string
	skipping := false
	for _, line := range lines {
		code := line
		if i := strings.Index(code, "--"); i >= 0 {
			code = code[:i]
		}
		if strings.Contains(code, "theorem "+decl) {
			skipping = true
			continue
		}
		if skipping {
			if strings.Contains(code, "theorem ") {
				skipping = false
				out = append(out, line)
			}
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runProtectedTheoremCheck(t *testing.T, root string) (int, string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "check-protected-theorems")
	build := exec.Command("go", "build", "-o", bin, "./cmd/check-protected-theorems")
	build.Dir = repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build checker: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, "-root", root)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return exitErr.ExitCode(), string(out)
}

func TestLeanSafeSubsetHeaderParserGoAndPythonParity(t *testing.T) {
	type headerCase struct {
		name    string
		src     string
		want    []string
		wantErr bool
	}
	cases := []headerCase{
		// Positive cases (including ADR 0049 (a))
		{
			name: "(a) module + public import",
			src:  "module\npublic import Nayutar.HelperA\n",
			want: []string{"Nayutar.HelperA"},
		},
		{
			name: "module + meta import",
			src:  "module\nmeta import Nayutar.HelperA\n",
			want: []string{"Nayutar.HelperA"},
		},
		{
			name: "module + import all",
			src:  "module\nimport all Nayutar.HelperA\n",
			want: []string{"Nayutar.HelperA"},
		},
		{
			name: "module + prelude + public meta import all + ASCII guillemet",
			src:  "module\nprelude\npublic meta import all Nayutar.HelperA\nimport Nayutar.«HelperB»\nnamespace Nayutar\n",
			want: []string{"Nayutar.HelperA", "Nayutar.HelperB"},
		},
		{
			name: "module + public def after imports",
			src:  "module\npublic import Nayutar.HelperA\npublic def x : Nat := 1\n",
			want: []string{"Nayutar.HelperA"},
		},
		{
			name: "module + public meta def after imports",
			src:  "module\npublic import Nayutar.HelperA\npublic meta def x : Nat := 1\n",
			want: []string{"Nayutar.HelperA"},
		},
		{
			name: "line comment, flat block comment, doc comment ending header",
			src: strings.Join([]string{
				"-- import Nayutar.IgnoredLine",
				"/- flat block comment import Nayutar.IgnoredBlock -/",
				"import Nayutar.Real",
				"/-! doc mentioning import Nayutar.IgnoredDoc and → ∀ -/",
				"set_option autoImplicit false",
			}, "\n") + "\n",
			want: []string{"Nayutar.Real"},
		},
		{
			name: "doc comment ending header at EOF",
			src:  "import Nayutar.Real\n/-! module doc -/\n",
			want: []string{"Nayutar.Real"},
		},
		{
			name: "hash command after header",
			src:  "import Nayutar.Real\n#check 1\n",
			want: []string{"Nayutar.Real"},
		},
		{
			name: "empty file",
			src:  "",
			want: nil,
		},
		{
			name: "no imports followed by namespace",
			src:  "namespace Nayutar\n",
			want: nil,
		},
		// Negative cases (ADR 0049 (b)-(d) and strict subset violations)
		{
			name:    "(b) ambiguous /-/ block comment",
			src:     "/-/- -/\nimport Nayutar.HelperB\n-- -/\n",
			wantErr: true,
		},
		{
			name:    "nested block comment in header",
			src:     "/- outer /- inner -/ -/\nimport Nayutar.HelperB\n",
			wantErr: true,
		},
		{
			name:    "unterminated block comment in header",
			src:     "/- unclosed\nimport Nayutar.HelperB\n",
			wantErr: true,
		},
		{
			name:    "(c) dot inside guillemet identifier",
			src:     "import Nayutar.«HelperC.Real»\n",
			wantErr: true,
		},
		{
			name:    "(d) non-ASCII letter-like symbol in module name",
			src:     "import Nayutar.HelperD℘\nimport Nayutar.HiddenD\n",
			wantErr: true,
		},
		{
			name:    "non-ASCII inside guillemet",
			src:     "import Nayutar.«Helper℘»\n",
			wantErr: true,
		},
		{
			name:    "empty guillemet identifier",
			src:     "import Nayutar.«»\n",
			wantErr: true,
		},
		{
			name:    "unterminated guillemet identifier",
			src:     "import Nayutar.«Helper\n",
			wantErr: true,
		},
		{
			name:    "public import without module",
			src:     "public import Nayutar.HelperA\n",
			wantErr: true,
		},
		{
			name:    "meta import without module",
			src:     "meta import Nayutar.HelperA\n",
			wantErr: true,
		},
		{
			name:    "public meta import without module",
			src:     "public meta import Nayutar.HelperA\n",
			wantErr: true,
		},
		{
			name:    "import all without module",
			src:     "import all Nayutar.HelperA\n",
			wantErr: true,
		},
		{
			name:    "doc comment before prelude",
			src:     "/-! doc -/\nprelude\nimport Nayutar.HelperA\n",
			wantErr: true,
		},
		{
			name:    "doc comment before import",
			src:     "/-! doc -/\nimport Nayutar.HelperB\n",
			wantErr: true,
		},
		{
			name:    "doc comment before public import even with module",
			src:     "module\n/-! doc -/\npublic import Nayutar.HelperA\n",
			wantErr: true,
		},
		{
			name:    "unknown post-header token",
			src:     "import Nayutar.HelperA\nbogus_token\n",
			wantErr: true,
		},
		{
			name:    "multiple module names on one import line",
			src:     "import Nayutar.HelperA Nayutar.HelperB\n",
			wantErr: true,
		},
		{
			name:    "stray punctuation after header",
			src:     "import Nayutar.HelperA\n@foo\n",
			wantErr: true,
		},
		{
			name:    "bare import with no module name",
			src:     "import\nnamespace Foo\n",
			wantErr: true,
		},
		{
			name:    "module + bare import all with no module name",
			src:     "module\nimport all\nnamespace Foo\n",
			wantErr: true,
		},
		{
			name:    "duplicate prelude",
			src:     "prelude\nprelude\nimport Nayutar.HelperA\n",
			wantErr: true,
		},
		{
			name:    "prelude after import",
			src:     "import Nayutar.HelperA\nprelude\n",
			wantErr: true,
		},
		{
			name:    "module after prelude",
			src:     "prelude\nmodule\nimport Nayutar.HelperA\n",
			wantErr: true,
		},
		{
			name:    "public command without module",
			src:     "public def x := 1\n",
			wantErr: true,
		},
		{
			name:    "unknown hash command",
			src:     "import Nayutar.HelperA\n#unknown 1\n",
			wantErr: true,
		},
		{
			name:    "non-ASCII post-header token",
			src:     "import Nayutar.HelperA\n℘\n",
			wantErr: true,
		},
	}

	inputs := make([]string, len(cases))
	for i, tc := range cases {
		inputs[i] = tc.src
	}
	pyResults := runPythonLeanImportsBatch(t, repoRoot(t), inputs)

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotGo, goErr := leanImportsChecked(tc.src)
			pyRes := pyResults[i]
			if tc.wantErr {
				if goErr == nil {
					t.Errorf("Go leanImportsChecked() = %v, want error", gotGo)
				}
				if pyRes.Err == "" {
					t.Errorf("Python lean_imports() = %v, want error", pyRes.Imports)
				}
				return
			}
			if goErr != nil {
				t.Fatalf("Go leanImportsChecked() unexpected error: %v", goErr)
			}
			if pyRes.Err != "" {
				t.Fatalf("Python lean_imports() unexpected error: %s", pyRes.Err)
			}
			if !slices.Equal(gotGo, tc.want) {
				t.Errorf("Go leanImportsChecked() = %v, want %v", gotGo, tc.want)
			}
			if !slices.Equal(pyRes.Imports, tc.want) {
				t.Errorf("Python lean_imports() = %v, want %v", pyRes.Imports, tc.want)
			}
		})
	}

	// End-to-end positive controls for ADR 0049 (a)-(d).
	t.Run("end-to-end (a) enters protected closure", func(t *testing.T) {
		root := t.TempDir()
		copyBaseProtectionFiles(t, root)
		writeSpecTree(t, root, map[string]string{
			"spec/comparator.json":         `{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":["Nayutar.T.ok"]}`,
			"spec/Nayutar/Statements.lean": "import Nayutar.CaseA\nnamespace Nayutar.T\ntheorem ok : True := by sorry\nend Nayutar.T\n",
			"spec/Nayutar/Proofs.lean":     "namespace Nayutar.T\ntheorem ok : True := trivial\nend Nayutar.T\n",
			"spec/Nayutar/CaseA.lean":      "module\npublic import Nayutar.HelperA\n",
			"spec/Nayutar/HelperA.lean":    "namespace Nayutar.HelperA\nend Nayutar.HelperA\n",
		})
		gotGo, err := ProtectedModelClosure(root)
		if err != nil {
			t.Fatalf("ProtectedModelClosure() = %v", err)
		}
		want := []string{"spec/Nayutar/CaseA.lean", "spec/Nayutar/HelperA.lean"}
		if !slices.Equal(gotGo, want) {
			t.Fatalf("ProtectedModelClosure() = %v, want %v", gotGo, want)
		}
		gotPy := runPythonClosure(t, repoRoot(t), root)
		if !slices.Equal(gotPy, want) {
			t.Fatalf("Python closure = %v, want %v", gotPy, want)
		}
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{"(b) ambiguous /-/ comment", "/-/- -/\nimport Nayutar.HelperB\n-- -/\n"},
		{"(c) dot in guillemet", "import Nayutar.«HelperC.Real»\n"},
		{"(d) letter-like symbol", "import Nayutar.HelperD℘\nimport Nayutar.HiddenD\n"},
	} {
		t.Run("end-to-end "+tc.name+" fails closed", func(t *testing.T) {
			root := t.TempDir()
			copyBaseProtectionFiles(t, root)
			writeSpecTree(t, root, map[string]string{
				"spec/comparator.json":         `{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":["Nayutar.T.ok"]}`,
				"spec/Nayutar/Statements.lean": "import Nayutar.CaseBad\nnamespace Nayutar.T\ntheorem ok : True := by sorry\nend Nayutar.T\n",
				"spec/Nayutar/Proofs.lean":     "namespace Nayutar.T\ntheorem ok : True := trivial\nend Nayutar.T\n",
				"spec/Nayutar/CaseBad.lean":    tc.body,
			})
			if _, err := ProtectedModelClosure(root); err == nil {
				t.Fatalf("ProtectedModelClosure() succeeded on %s, want fail-closed error", tc.name)
			}
			if err := CheckProtectedTheorems(root); err == nil {
				t.Fatalf("CheckProtectedTheorems() succeeded on %s, want fail-closed error", tc.name)
			}
		})
	}
}

type pyImportsResult struct {
	Imports []string `json:"imports"`
	Err     string   `json:"err"`
}

func runPythonLeanImportsBatch(t *testing.T, repo string, inputs []string) []pyImportsResult {
	t.Helper()
	const script = `
import json, sys
sys.path.insert(0, sys.argv[1])
import guard_protected_paths as gpp
inputs = json.loads(sys.argv[2])
out = []
for src in inputs:
    try:
        out.append({"imports": gpp.lean_imports(src), "err": ""})
    except gpp.LeanImportError as exc:
        out.append({"imports": [], "err": str(exc)})
print(json.dumps(out))
`
	rawIn, err := json.Marshal(inputs)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-c", script, filepath.Join(repo, "scripts", "agent-harness"), string(rawIn))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("python3 lean_imports batch failed: %v\n%s", err, out)
	}
	var results []pyImportsResult
	if err := json.Unmarshal(out, &results); err != nil {
		t.Fatalf("unmarshal python batch output %q: %v", string(out), err)
	}
	return results
}

func TestLeanSrcDepsClosureAndParity(t *testing.T) {
	newSynth := func(t *testing.T) string {
		t.Helper()
		root := t.TempDir()
		copyBaseProtectionFiles(t, root)
		writeSpecTree(t, root, map[string]string{
			"spec/comparator.json":         `{"challenge_module":"Nayutar.Statements","solution_module":"Nayutar.Proofs","theorem_names":["Nayutar.Demo.ok"]}`,
			"spec/Nayutar/Statements.lean": "import Nayutar.Statements.Demo\n",
			"spec/Nayutar/Statements/Demo.lean": strings.Join([]string{
				"import Nayutar.ModelA",
				"namespace Nayutar.Demo",
				"theorem ok : True := by sorry",
				"end Nayutar.Demo",
			}, "\n") + "\n",
			"spec/Nayutar/Proofs.lean":      "import Nayutar.Proofs.Demo\n",
			"spec/Nayutar/Proofs/Demo.lean": "namespace Nayutar.Demo\ntheorem ok : True := trivial\nend Nayutar.Demo\n",
			"spec/Nayutar/ModelA.lean":      "import Kisage\nimport Nayutar.ModelB\nnamespace Nayutar.ModelA\nend Nayutar.ModelA\n",
			"spec/Nayutar/ModelB.lean":      "import Init\nnamespace Nayutar.ModelB\nend Nayutar.ModelB\n",
			"spec/Nayutar/Extra.lean":       "namespace Nayutar.Extra\nend Nayutar.Extra\n",
			".claude/settings.json": `{
  "permissions": {
    "deny": [
      "Edit(spec/Nayutar/ModelA.lean)",
      "Edit(/spec/Nayutar/ModelB.lean)"
    ]
  }
}`,
		})
		return root
	}

	matchingLeanRunner := func(specDir, relFile string) ([]string, error) {
		switch relFile {
		case "Nayutar/Statements.lean":
			return []string{
				"/fake-toolchain/bin/../src/lean/Init.lean",
				"/fake-toolchain/bin/../src/lean/Init.lean",
				filepath.Join(specDir, "Nayutar/Statements/Demo.lean"),
			}, nil
		case "Nayutar/Statements/Demo.lean":
			return []string{
				"/fake-toolchain/bin/../src/lean/Init.lean",
				filepath.Join(specDir, "Nayutar/ModelA.lean"),
			}, nil
		case "Nayutar/ModelA.lean":
			return []string{
				"/fake-toolchain/bin/../src/lean/Init.lean",
				filepath.Join(specDir, ".lake/packages/kisage/Kisage.lean"),
				filepath.Join(specDir, "Nayutar/ModelB.lean"),
			}, nil
		case "Nayutar/ModelB.lean":
			return []string{
				"/fake-toolchain/bin/../src/lean/Init.lean",
			}, nil
		default:
			return nil, errors.New("unexpected file: " + relFile)
		}
	}

	pyRunner := func(target string) ([]string, error) {
		return runPythonClosure(t, target, target), nil
	}
	makeDeps := func(leanRun func(specDir, relFile string) ([]string, error), pyRun func(string) ([]string, error)) LeanClosureDeps {
		return LeanClosureDeps{
			LeanSysroot:      "/fake-toolchain",
			RunLeanSrcDeps:   leanRun,
			RunPythonClosure: pyRun,
		}
	}

	t.Run("exact parity with Lean, Go, and Python passes", func(t *testing.T) {
		root := newSynth(t)
		gotL, err := LeanSrcDepsClosure(root, makeDeps(matchingLeanRunner, nil))
		if err != nil {
			t.Fatalf("LeanSrcDepsClosure() = %v", err)
		}
		want := []string{"spec/Nayutar/ModelA.lean", "spec/Nayutar/ModelB.lean"}
		if !slices.Equal(gotL, want) {
			t.Fatalf("L = %v, want %v", gotL, want)
		}
		if err := VerifyLeanClosureParity(root, makeDeps(matchingLeanRunner, pyRunner)); err != nil {
			t.Fatalf("VerifyLeanClosureParity() = %v, want nil", err)
		}
	})

	t.Run("1-file Lean-only mismatch fails with Lean only diagnostic", func(t *testing.T) {
		root := newSynth(t)
		wrapped := func(specDir, relFile string) ([]string, error) {
			if relFile == "Nayutar/Extra.lean" {
				return []string{"/fake-toolchain/src/lean/Init.lean"}, nil
			}
			deps, err := matchingLeanRunner(specDir, relFile)
			if err != nil {
				return nil, err
			}
			if relFile == "Nayutar/ModelB.lean" {
				deps = append(deps, filepath.Join(specDir, "Nayutar/Extra.lean"))
			}
			return deps, nil
		}
		err := VerifyLeanClosureParity(root, makeDeps(wrapped, pyRunner))
		if err == nil {
			t.Fatal("expected parity error when Lean returns 1 extra file")
		}
		msg := err.Error()
		if !strings.Contains(msg, "Lean only: [spec/Nayutar/Extra.lean]") || !strings.Contains(msg, "parser only: []") {
			t.Fatalf("error = %q, want Lean only: [spec/Nayutar/Extra.lean] and parser only: []", msg)
		}
		if !strings.Contains(msg, "spec/Nayutar/Extra.lean is not covered by .claude/settings.json") {
			t.Fatalf("error = %q, want settings.json coverage checked against Lean closure L", msg)
		}
	})

	t.Run("1-file parser-only mismatch fails with parser only diagnostic", func(t *testing.T) {
		root := newSynth(t)
		missingFromLean := func(specDir, relFile string) ([]string, error) {
			if relFile == "Nayutar/ModelA.lean" {
				return []string{
					"/fake-toolchain/src/lean/Init.lean",
					filepath.Join(specDir, ".lake/packages/kisage/Kisage.lean"),
				}, nil
			}
			return matchingLeanRunner(specDir, relFile)
		}
		err := VerifyLeanClosureParity(root, makeDeps(missingFromLean, pyRunner))
		if err == nil {
			t.Fatal("expected parity error when Lean omits 1 file returned by parsers")
		}
		msg := err.Error()
		if !strings.Contains(msg, "Lean only: []") || !strings.Contains(msg, "parser only: [spec/Nayutar/ModelB.lean]") {
			t.Fatalf("error = %q, want Lean only: [] and parser only: [spec/Nayutar/ModelB.lean]", msg)
		}
	})

	t.Run("Python-only divergence fails parity check", func(t *testing.T) {
		root := newSynth(t)
		badPy := func(string) ([]string, error) {
			return []string{"spec/Nayutar/ModelA.lean"}, nil
		}
		err := VerifyLeanClosureParity(root, makeDeps(matchingLeanRunner, badPy))
		if err == nil {
			t.Fatal("expected parity error when Python parser omits 1 file")
		}
		msg := err.Error()
		if !strings.Contains(msg, "Python parser") || !strings.Contains(msg, "Lean only: [spec/Nayutar/ModelB.lean]") {
			t.Fatalf("error = %q, want Python parser Lean only: [spec/Nayutar/ModelB.lean]", msg)
		}
	})

	t.Run("missing local file reported by lean --src-deps fails closed", func(t *testing.T) {
		root := newSynth(t)
		runner := func(specDir, relFile string) ([]string, error) {
			return []string{filepath.Join(specDir, "Nayutar/DoesNotExist.lean")}, nil
		}
		_, err := LeanSrcDepsClosure(root, makeDeps(runner, nil))
		if err == nil || !strings.Contains(err.Error(), "missing local Lean dependency") {
			t.Fatalf("LeanSrcDepsClosure() = %v, want missing local Lean dependency error", err)
		}
	})

	t.Run("non-zero lean exit fails closed", func(t *testing.T) {
		root := newSynth(t)
		runner := func(specDir, relFile string) ([]string, error) {
			return nil, errors.New("lean --src-deps failed: exit status 1")
		}
		if _, err := LeanSrcDepsClosure(root, makeDeps(runner, nil)); err == nil {
			t.Fatal("expected error when lean --src-deps exits non-zero")
		}
	})

	t.Run("undeclared external package under spec/.lake/ fails closed", func(t *testing.T) {
		root := newSynth(t)
		runner := func(specDir, relFile string) ([]string, error) {
			return []string{filepath.Join(specDir, ".lake/packages/undeclared/Undeclared.lean")}, nil
		}
		_, err := LeanSrcDepsClosure(root, makeDeps(runner, nil))
		if err == nil || !strings.Contains(err.Error(), "unexpected dependency under spec/.lake/") {
			t.Fatalf("LeanSrcDepsClosure() = %v, want unexpected spec/.lake/ dependency error", err)
		}
	})

	t.Run("unclassified external path and stdlib spoofs fail closed", func(t *testing.T) {
		root := newSynth(t)
		runnerOutside := func(specDir, relFile string) ([]string, error) {
			return []string{"/tmp/rogue/Rogue.lean"}, nil
		}
		if _, err := LeanSrcDepsClosure(root, makeDeps(runnerOutside, nil)); err == nil || !strings.Contains(err.Error(), "unclassified dependency") {
			t.Fatalf("outside path err = %v, want unclassified dependency", err)
		}

		for _, tc := range []struct {
			name string
			path string
		}{
			{"out-of-repo src/lean spoof", "/tmp/x/src/lean/Spoof.lean"},
			{"sibling stdlib prefix collision", "/fake-toolchain/src/lean-spoof/Spoof.lean"},
			{"non-lean file under stdlib", "/fake-toolchain/src/lean/README.md"},
			{"traversal out of stdlib", "/fake-toolchain/src/lean/../other/Spoof.lean"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				runner := func(specDir, relFile string) ([]string, error) {
					return []string{tc.path}, nil
				}
				if _, err := LeanSrcDepsClosure(root, makeDeps(runner, nil)); err == nil || !strings.Contains(err.Error(), "unclassified dependency") {
					t.Fatalf("%s (%s) err = %v, want unclassified dependency", tc.name, tc.path, err)
				}
			})
		}

		writeSpecTree(t, root, map[string]string{"src/lean/Spoof.lean": ""})
		runnerSpoof := func(specDir, relFile string) ([]string, error) {
			return []string{filepath.Join(root, "src/lean/Spoof.lean")}, nil
		}
		if _, err := LeanSrcDepsClosure(root, makeDeps(runnerSpoof, nil)); err == nil || !strings.Contains(err.Error(), "unclassified dependency") {
			t.Fatalf("in-repo stdlib spoof err = %v, want unclassified dependency", err)
		}

		depsMissingSysroot := LeanClosureDeps{RunLeanSrcDeps: matchingLeanRunner}
		if _, err := LeanSrcDepsClosure(root, depsMissingSysroot); err == nil || !strings.Contains(err.Error(), "LeanSysroot") {
			t.Fatalf("missing LeanSysroot err = %v, want LeanSysroot error", err)
		}

		depsRelativeSysroot := LeanClosureDeps{LeanSysroot: "relative/toolchain", RunLeanSrcDeps: matchingLeanRunner}
		if _, err := LeanSrcDepsClosure(root, depsRelativeSysroot); err == nil || !strings.Contains(err.Error(), "LeanSysroot") {
			t.Fatalf("relative LeanSysroot err = %v, want LeanSysroot error", err)
		}

		depsUncleanSysroot := LeanClosureDeps{LeanSysroot: "/fake-toolchain/bin/..", RunLeanSrcDeps: matchingLeanRunner}
		gotL, err := LeanSrcDepsClosure(root, depsUncleanSysroot)
		if err != nil {
			t.Fatalf("unclean LeanSysroot err = %v, want nil", err)
		}
		want := []string{"spec/Nayutar/ModelA.lean", "spec/Nayutar/ModelB.lean"}
		if !slices.Equal(gotL, want) {
			t.Fatalf("unclean LeanSysroot L = %v, want %v", gotL, want)
		}
	})

	t.Run("check-protected-theorems CLI -verify-lean-deps end-to-end", func(t *testing.T) {
		root := newSynth(t)
		fakeLean := filepath.Join(t.TempDir(), "fake-lean.sh")
		script := strings.Join([]string{
			"#!/bin/sh",
			"set -eu",
			`if [ "$1" = "--print-prefix" ]; then printf '/fake-toolchain\n'; exit 0; fi`,
			`if [ "$1" != "--src-deps" ]; then exit 2; fi`,
			`case "$2" in`,
			`  Nayutar/Statements.lean)`,
			`    printf '/fake-toolchain/bin/../src/lean/Init.lean\n%s/Nayutar/Statements/Demo.lean\n' "$(pwd)" ;;`,
			`  Nayutar/Statements/Demo.lean)`,
			`    printf '/fake-toolchain/bin/../src/lean/Init.lean\n%s/Nayutar/ModelA.lean\n' "$(pwd)" ;;`,
			`  Nayutar/ModelA.lean)`,
			`    printf '/fake-toolchain/bin/../src/lean/Init.lean\n%s/.lake/packages/kisage/Kisage.lean\n%s/Nayutar/ModelB.lean\n' "$(pwd)" "$(pwd)" ;;`,
			`  Nayutar/ModelB.lean)`,
			`    printf '/fake-toolchain/bin/../src/lean/Init.lean\n' ;;`,
			`  *) exit 1 ;;`,
			`esac`,
		}, "\n") + "\n"
		if err := os.WriteFile(fakeLean, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(t.TempDir(), "check-protected-theorems")
		build := exec.Command("go", "build", "-o", bin, "./cmd/check-protected-theorems")
		build.Dir = repoRoot(t)
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build checker: %v\n%s", err, out)
		}
		cmd := exec.Command(bin, "-root", root, "-verify-lean-deps", "-lean-bin", fakeLean)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("checker -verify-lean-deps failed: %v\n%s", err, out)
		}

		fakeLeanSpoof := filepath.Join(t.TempDir(), "fake-lean-spoof.sh")
		spoofScript := strings.Join([]string{
			"#!/bin/sh",
			"set -eu",
			`if [ "$1" = "--print-prefix" ]; then printf '/fake-toolchain\n'; exit 0; fi`,
			`if [ "$1" != "--src-deps" ]; then exit 2; fi`,
			`printf '/tmp/x/src/lean/Spoof.lean\n'`,
		}, "\n") + "\n"
		if err := os.WriteFile(fakeLeanSpoof, []byte(spoofScript), 0o755); err != nil {
			t.Fatal(err)
		}
		spoofCmd := exec.Command(bin, "-root", root, "-verify-lean-deps", "-lean-bin", fakeLeanSpoof)
		spoofOut, spoofErr := spoofCmd.CombinedOutput()
		if spoofErr == nil || !strings.Contains(string(spoofOut), "unclassified dependency") {
			t.Fatalf("checker -verify-lean-deps with out-of-toolchain src/lean spoof: err=%v out=%q, want unclassified dependency failure", spoofErr, string(spoofOut))
		}

		// Real OS symlinks exercise cmd/check-protected-theorems's resolveCanonicalPath directly.
		symBase := t.TempDir()
		realStdlib := filepath.Join(symBase, "real-stdlib", "lean")
		toolchain := filepath.Join(symBase, "toolchain")
		outsideSub := filepath.Join(symBase, "outside", "sub")
		for _, dir := range []string{realStdlib, filepath.Join(toolchain, "src"), outsideSub} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		writeFile(t, filepath.Join(realStdlib, "Init.lean"), "")
		writeFile(t, filepath.Join(symBase, "outside", "Escape.lean"), "")
		ln := func(target, linkPath string) {
			t.Helper()
			if out, err := exec.Command("ln", "-s", target, linkPath).CombinedOutput(); err != nil {
				t.Fatalf("ln -s %s %s: %v\n%s", target, linkPath, err, out)
			}
		}
		ln(realStdlib, filepath.Join(toolchain, "src", "lean"))
		ln(outsideSub, filepath.Join(realStdlib, "link"))
		ln(filepath.Join(realStdlib, "Init.lean"), filepath.Join(root, "spec", "Nayutar", "StdlibLink.lean"))

		fakeLeanSymStdlib := filepath.Join(t.TempDir(), "fake-lean-sym-stdlib.sh")
		symStdlibScript := strings.Join([]string{
			"#!/bin/sh",
			"set -eu",
			`if [ "$1" = "--print-prefix" ]; then printf '%s\n' "` + toolchain + `"; exit 0; fi`,
			`if [ "$1" != "--src-deps" ]; then exit 2; fi`,
			`case "$2" in`,
			`  Nayutar/Statements.lean)`,
			`    printf '%s/src/lean/Init.lean\n%s/Nayutar/Statements/Demo.lean\n' "` + toolchain + `" "$(pwd)" ;;`,
			`  Nayutar/Statements/Demo.lean)`,
			`    printf '%s/Init.lean\n%s/Nayutar/ModelA.lean\n' "` + realStdlib + `" "$(pwd)" ;;`,
			`  Nayutar/ModelA.lean)`,
			`    printf '%s/src/lean/Init.lean\n%s/.lake/packages/kisage/Kisage.lean\n%s/Nayutar/ModelB.lean\n' "` + toolchain + `" "$(pwd)" "$(pwd)" ;;`,
			`  Nayutar/ModelB.lean)`,
			`    printf '%s/src/lean/Init.lean\n' "` + toolchain + `" ;;`,
			`  *) exit 1 ;;`,
			`esac`,
		}, "\n") + "\n"
		if err := os.WriteFile(fakeLeanSymStdlib, []byte(symStdlibScript), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "-root", root, "-verify-lean-deps", "-lean-bin", fakeLeanSymStdlib).CombinedOutput(); err != nil {
			t.Fatalf("checker with symlinked sysroot src/lean failed: %v\n%s", err, out)
		}

		fakeLeanDotDot := filepath.Join(t.TempDir(), "fake-lean-dotdot.sh")
		dotDotScript := strings.Join([]string{
			"#!/bin/sh",
			"set -eu",
			`if [ "$1" = "--print-prefix" ]; then printf '%s\n' "` + toolchain + `"; exit 0; fi`,
			`if [ "$1" != "--src-deps" ]; then exit 2; fi`,
			`printf '%s/src/lean/link/../Escape.lean\n' "` + toolchain + `"`,
		}, "\n") + "\n"
		if err := os.WriteFile(fakeLeanDotDot, []byte(dotDotScript), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "-root", root, "-verify-lean-deps", "-lean-bin", fakeLeanDotDot).CombinedOutput(); err == nil || !strings.Contains(string(out), "unclassified dependency") {
			t.Fatalf("checker with symlink/.. escaping stdlib: err=%v out=%q, want unclassified dependency failure", err, string(out))
		}

		fakeLeanSpecLink := filepath.Join(t.TempDir(), "fake-lean-spec-link.sh")
		specLinkScript := strings.Join([]string{
			"#!/bin/sh",
			"set -eu",
			`if [ "$1" = "--print-prefix" ]; then printf '%s\n' "` + toolchain + `"; exit 0; fi`,
			`if [ "$1" != "--src-deps" ]; then exit 2; fi`,
			`printf '%s/Nayutar/StdlibLink.lean\n' "$(pwd)"`,
		}, "\n") + "\n"
		if err := os.WriteFile(fakeLeanSpecLink, []byte(specLinkScript), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "-root", root, "-verify-lean-deps", "-lean-bin", fakeLeanSpecLink).CombinedOutput(); err == nil || !strings.Contains(string(out), "escapes repository") {
			t.Fatalf("checker with spec/ symlink to stdlib: err=%v out=%q, want escapes repository failure", err, string(out))
		}
	})

	t.Run("symlink under spec targeting stdlib fails closed", func(t *testing.T) {
		root := newSynth(t)
		specStdlibLink := filepath.Join(root, "spec", "Nayutar", "StdlibLink.lean")
		specEscapeLink := filepath.Join(root, "spec", "Nayutar", "EscapeLink.lean")
		specInternalLink := filepath.Join(root, "spec", "Nayutar", "AliasB.lean")
		repoOutsideSpecLink := filepath.Join(root, "src", "lean", "StdlibLink.lean")
		modelB := filepath.Join(root, "spec", "Nayutar", "ModelB.lean")

		resolveMap := map[string]string{
			specStdlibLink:      "/fake-toolchain/src/lean/Init.lean",
			specEscapeLink:      "/tmp/outside/Evil.lean",
			specInternalLink:    modelB,
			repoOutsideSpecLink: "/fake-toolchain/src/lean/Init.lean",
		}
		resolver := func(p string) (string, error) {
			if target, ok := resolveMap[p]; ok {
				return target, nil
			}
			return filepath.Clean(p), nil
		}

		for _, tc := range []struct {
			name string
			dep  string
			want string
		}{
			{"absolute spec symlink to stdlib", specStdlibLink, "escapes repository"},
			{"relative spec symlink to stdlib", "Nayutar/StdlibLink.lean", "escapes repository"},
			{"spec symlink escaping outside repo", specEscapeLink, "escapes repository"},
			{"in-repo non-spec symlink to stdlib", repoOutsideSpecLink, "unclassified dependency"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				deps := LeanClosureDeps{
					ResolvePath: resolver,
					LeanSysroot: "/fake-toolchain",
					RunLeanSrcDeps: func(specDir, relFile string) ([]string, error) {
						return []string{tc.dep}, nil
					},
				}
				if _, err := LeanSrcDepsClosure(root, deps); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("%s err = %v, want %q", tc.name, err, tc.want)
				}
			})
		}

		depsInternal := LeanClosureDeps{
			ResolvePath: resolver,
			LeanSysroot: "/fake-toolchain",
			RunLeanSrcDeps: func(specDir, relFile string) ([]string, error) {
				if relFile == "Nayutar/ModelA.lean" {
					return []string{
						"/fake-toolchain/src/lean/Init.lean",
						filepath.Join(specDir, ".lake/packages/kisage/Kisage.lean"),
						specInternalLink,
					}, nil
				}
				return matchingLeanRunner(specDir, relFile)
			},
		}
		got, err := LeanSrcDepsClosure(root, depsInternal)
		if err != nil {
			t.Fatalf("in-repo spec symlink err = %v, want nil", err)
		}
		want := []string{"spec/Nayutar/ModelA.lean", "spec/Nayutar/ModelB.lean"}
		if !slices.Equal(got, want) {
			t.Fatalf("in-repo spec symlink closure = %v, want %v", got, want)
		}
	})

	t.Run("resolve before clean when dotdot follows symlink", func(t *testing.T) {
		root := newSynth(t)
		specDir := filepath.Join(root, "spec")
		// Clean before Resolve collapses link/.. before Resolve sees link; Resolve before Clean follows link first.
		stdlibEscapeRaw := "/fake-toolchain/src/lean/link/../Escape.lean"
		specRelLinkRaw := specDir + string(filepath.Separator) + "link/../ModelB.lean"
		resolver := func(p string) (string, error) {
			switch p {
			case stdlibEscapeRaw:
				return "/tmp/outside/Escape.lean", nil
			case specRelLinkRaw:
				return filepath.Join(specDir, "Nayutar", "ModelB.lean"), nil
			default:
				return filepath.Clean(p), nil
			}
		}

		depsEscape := LeanClosureDeps{
			ResolvePath: resolver,
			LeanSysroot: "/fake-toolchain",
			RunLeanSrcDeps: func(specDir, relFile string) ([]string, error) {
				return []string{stdlibEscapeRaw}, nil
			},
		}
		if _, err := LeanSrcDepsClosure(root, depsEscape); err == nil || !strings.Contains(err.Error(), "unclassified dependency") {
			t.Fatalf("stdlib symlink/.. escape err = %v, want unclassified dependency", err)
		}

		depsLocal := LeanClosureDeps{
			ResolvePath: resolver,
			LeanSysroot: "/fake-toolchain",
			RunLeanSrcDeps: func(specDir, relFile string) ([]string, error) {
				if relFile == "Nayutar/ModelA.lean" {
					return []string{
						"/fake-toolchain/src/lean/Init.lean",
						filepath.Join(specDir, ".lake/packages/kisage/Kisage.lean"),
						"link/../ModelB.lean",
					}, nil
				}
				return matchingLeanRunner(specDir, relFile)
			},
		}
		got, err := LeanSrcDepsClosure(root, depsLocal)
		if err != nil {
			t.Fatalf("relative spec symlink/.. err = %v, want nil", err)
		}
		want := []string{"spec/Nayutar/ModelA.lean", "spec/Nayutar/ModelB.lean"}
		if !slices.Equal(got, want) {
			t.Fatalf("relative spec symlink/.. closure = %v, want %v", got, want)
		}
	})

	t.Run("symlinked sysroot src/lean classifies canonical stdlib and rejects spoofs", func(t *testing.T) {
		root := newSynth(t)
		const symlinkStdlib = "/fake-toolchain/src/lean"
		const canonicalStdlib = "/real-stdlib/lean"
		rewriteStdlib := func(target string) func(string) (string, error) {
			return func(p string) (string, error) {
				if p == symlinkStdlib {
					return target, nil
				}
				if rest, ok := strings.CutPrefix(p, symlinkStdlib+string(filepath.Separator)); ok {
					return filepath.Join(target, rest), nil
				}
				clean := filepath.Clean(p)
				if clean == symlinkStdlib {
					return target, nil
				}
				if rest, ok := strings.CutPrefix(clean, symlinkStdlib+string(filepath.Separator)); ok {
					return filepath.Join(target, rest), nil
				}
				return clean, nil
			}
		}

		depsExternal := LeanClosureDeps{
			ResolvePath: rewriteStdlib(canonicalStdlib),
			LeanSysroot: "/fake-toolchain",
			RunLeanSrcDeps: func(specDir, relFile string) ([]string, error) {
				if relFile == "Nayutar/ModelB.lean" {
					return []string{
						"/fake-toolchain/src/lean/Init.lean",
						"/fake-toolchain/bin/../src/lean/Init/Core.lean",
						"/real-stdlib/lean/Init/Prelude.lean",
					}, nil
				}
				return matchingLeanRunner(specDir, relFile)
			},
		}
		got, err := LeanSrcDepsClosure(root, depsExternal)
		if err != nil {
			t.Fatalf("symlinked stdlib closure err = %v, want nil", err)
		}
		want := []string{"spec/Nayutar/ModelA.lean", "spec/Nayutar/ModelB.lean"}
		if !slices.Equal(got, want) {
			t.Fatalf("symlinked stdlib closure = %v, want %v", got, want)
		}

		for _, tc := range []struct {
			name   string
			target string
			dep    string
		}{
			{"canonical sibling prefix collision", canonicalStdlib, "/real-stdlib/lean-spoof/Spoof.lean"},
			{"traversal out of symlinked stdlib", canonicalStdlib, "/fake-toolchain/src/lean/../other/Spoof.lean"},
			{"sysroot src/lean symlinked inside repo", filepath.Join(root, "src", "lean"), "/fake-toolchain/src/lean/Spoof.lean"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				deps := LeanClosureDeps{
					ResolvePath: rewriteStdlib(tc.target),
					LeanSysroot: "/fake-toolchain",
					RunLeanSrcDeps: func(specDir, relFile string) ([]string, error) {
						return []string{tc.dep}, nil
					},
				}
				if _, err := LeanSrcDepsClosure(root, deps); err == nil || !strings.Contains(err.Error(), "unclassified dependency") {
					t.Fatalf("%s err = %v, want unclassified dependency", tc.name, err)
				}
			})
		}
	})
}

func TestProtectedModelClosureRejectsInvalidUTF8(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
	}{
		{name: "raw invalid bytes", raw: []byte{0xff, 0xfe, 0xfd}},
		{name: "invalid bytes in line comment", raw: []byte("-- \xff\xfe\xfd\nimport Nayutar.Fixture.Register\n")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := copyProtectedSpec(t)
			stmtPath := filepath.Join(root, "spec", "Nayutar", "Statements.lean")
			if err := os.WriteFile(stmtPath, tc.raw, 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := ProtectedModelClosure(root); err == nil || !strings.Contains(err.Error(), "invalid UTF-8") {
				t.Fatalf("ProtectedModelClosure() = %v, want invalid UTF-8 error", err)
			}
			if err := CheckProtectedTheorems(root); err == nil || !strings.Contains(err.Error(), "invalid UTF-8") {
				t.Fatalf("CheckProtectedTheorems() = %v, want invalid UTF-8 error", err)
			}
		})
	}
}

var esrStoreTxnCorrespondenceLemmas = []string{
	"Nayutar.Esr.ProofBase.esr_create_rev_matches_store_txn",
	"Nayutar.Esr.ProofBase.esr_update_rev_matches_store_txn",
	"Nayutar.Esr.ProofBase.esr_delete_rev_matches_store_txn",
	"Nayutar.Esr.ProofBase.esr_cas_mismatch_matches_store_txn",
}

func checkEsrStoreTxnCorrespondenceLemmas(src string) error {
	var errs []error
	if !slices.Contains(leanImports(src), "Nayutar.Store") {
		errs = append(errs, errors.New("spec/Nayutar/Proofs/Esr/Base.lean must import Nayutar.Store"))
	}
	if leanUsesSorry(src) {
		errs = append(errs, errors.New("spec/Nayutar/Proofs/Esr/Base.lean uses sorry"))
	}
	if leanHasAxiom(src) {
		errs = append(errs, errors.New("spec/Nayutar/Proofs/Esr/Base.lean declares an axiom"))
	}
	decls := scanLeanTheorems(src)
	for _, want := range esrStoreTxnCorrespondenceLemmas {
		matches := 0
		for _, d := range decls {
			if d.name == want {
				matches++
				if d.usesSorry {
					errs = append(errs, fmt.Errorf("lemma %s uses sorry", want))
				}
			}
		}
		if matches != 1 {
			errs = append(errs, fmt.Errorf("lemma %s matched %d declarations, want 1", want, matches))
		}
	}
	return errors.Join(errs...)
}

func TestEsrStoreTxnCorrespondenceLemmas(t *testing.T) {
	src := readRepoFile(t, "spec/Nayutar/Proofs/Esr/Base.lean")
	if err := checkEsrStoreTxnCorrespondenceLemmas(src); err != nil {
		t.Fatal(err)
	}
	proofDecls, err := theoremDeclsInModule(repoRoot(t), "Nayutar.Proofs")
	if err != nil {
		t.Fatalf("theoremDeclsInModule(Nayutar.Proofs): %v", err)
	}
	for _, want := range esrStoreTxnCorrespondenceLemmas {
		if n := countTheoremMatches(want, proofDecls); n != 1 {
			t.Errorf("lemma %s matched %d reachable declarations in Nayutar.Proofs, want 1", want, n)
		}
	}

	t.Run("rejects mutations", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(string) string
			needle string
		}{
			{
				name: "deleted lemma",
				mutate: func(s string) string {
					return deleteTheoremBlock(s, "esr_create_rev_matches_store_txn")
				},
				needle: "esr_create_rev_matches_store_txn matched 0 declarations",
			},
			{
				name: "private lemma",
				mutate: func(s string) string {
					return strings.Replace(s, "theorem esr_update_rev_matches_store_txn", "private theorem esr_update_rev_matches_store_txn", 1)
				},
				needle: "esr_update_rev_matches_store_txn matched 0 declarations",
			},
			{
				name: "commented lemma",
				mutate: func(s string) string {
					return strings.Replace(s, "theorem esr_delete_rev_matches_store_txn", "-- theorem esr_delete_rev_matches_store_txn", 1)
				},
				needle: "esr_delete_rev_matches_store_txn matched 0 declarations",
			},
			{
				name: "sorry in lemma",
				mutate: func(s string) string {
					return strings.Replace(
						s,
						"st.txn [{ key := k, op := .eq, modRev := expectedRev }] [w] = (.ok (false, st.rev), st) := by",
						"st.txn [{ key := k, op := .eq, modRev := expectedRev }] [w] = (.ok (false, st.rev), st) := by\n  sorry",
						1,
					)
				},
				needle: "esr_cas_mismatch_matches_store_txn uses sorry",
			},
			{
				name: "sorry in helper",
				mutate: func(s string) string {
					return strings.Replace(
						s,
						"private theorem beq_empty_false",
						"private theorem fake_helper : True := by sorry\n\nprivate theorem beq_empty_false",
						1,
					)
				},
				needle: "Base.lean uses sorry",
			},
			{
				name: "axiom declaration",
				mutate: func(s string) string {
					return strings.Replace(
						s,
						"namespace Nayutar.Esr.ProofBase\n",
						"namespace Nayutar.Esr.ProofBase\naxiom fake_ax : True\n",
						1,
					)
				},
				needle: "Base.lean declares an axiom",
			},
			{
				name: "missing Nayutar.Store import",
				mutate: func(s string) string {
					return strings.Replace(s, "import Nayutar.Store\n", "", 1)
				},
				needle: "must import Nayutar.Store",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mutated := tc.mutate(src)
				if mutated == src {
					t.Fatal("fixture was not changed")
				}
				err := checkEsrStoreTxnCorrespondenceLemmas(mutated)
				if err == nil || !strings.Contains(err.Error(), tc.needle) {
					t.Fatalf("checkEsrStoreTxnCorrespondenceLemmas() = %v, want substring %q", err, tc.needle)
				}
			})
		}
	})
}
