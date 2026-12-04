package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Kaikei-e/Nayutar/core"
)

func main() {
	root := flag.String("root", ".", "repository root")
	verifyLeanDeps := flag.Bool("verify-lean-deps", false, "verify Lean --src-deps import closure parity with Go and Python parsers")
	leanBin := flag.String("lean-bin", "", "optional path to lean binary for -verify-lean-deps")
	flag.Parse()
	var err error
	if *verifyLeanDeps {
		realRoot, resolveErr := resolveCanonicalPath(*root)
		if resolveErr != nil {
			err = fmt.Errorf("resolve repo root: %w", resolveErr)
		} else {
			sysroot, sysrootErr := runLeanPrintPrefix(*leanBin, filepath.Join(realRoot, "spec"))
			if sysrootErr != nil {
				err = sysrootErr
			} else {
				deps := core.LeanClosureDeps{
					ResolvePath:      resolveCanonicalPath,
					LeanSysroot:      sysroot,
					RunLeanSrcDeps:   makeLeanSrcDepsRunner(*leanBin),
					RunPythonClosure: runPythonClosure,
				}
				err = core.CheckProtectedTheoremsWithLeanDeps(*root, deps)
			}
		}
	} else {
		err = core.CheckProtectedTheorems(*root)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err.Error())
		os.Exit(1)
	}
}

func resolveCanonicalPath(p string) (string, error) {
	if real, evalErr := filepath.EvalSymlinks(p); evalErr == nil {
		return filepath.Abs(real)
	}
	return filepath.Abs(p)
}

func leanCommand(leanBin string, args ...string) *exec.Cmd {
	if leanBin != "" {
		return exec.Command(leanBin, args...)
	}
	if os.Getenv("LEAN_SRC_PATH") != "" {
		return exec.Command("lean", args...)
	}
	lakeArgs := append([]string{"env", "lean"}, args...)
	return exec.Command("lake", lakeArgs...)
}

func runLeanPrintPrefix(leanBin, specDir string) (string, error) {
	cmd := leanCommand(leanBin, "--print-prefix")
	cmd.Dir = specDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if detail != "" {
			return "", fmt.Errorf("lean --print-prefix failed: %w: %s", err, detail)
		}
		return "", fmt.Errorf("lean --print-prefix failed: %w", err)
	}
	var lines []string
	for raw := range strings.SplitSeq(stdout.String(), "\n") {
		line := strings.TrimSpace(raw)
		if line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		return "", fmt.Errorf("lean --print-prefix returned unexpected output: %q", strings.TrimSpace(stdout.String()))
	}
	return lines[0], nil
}

func makeLeanSrcDepsRunner(leanBin string) func(specDir, relFile string) ([]string, error) {
	return func(specDir, relFile string) ([]string, error) {
		cmd := leanCommand(leanBin, "--src-deps", relFile)
		cmd.Dir = specDir
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			detail := strings.TrimSpace(stderr.String())
			if detail == "" {
				detail = strings.TrimSpace(stdout.String())
			}
			if detail != "" {
				return nil, fmt.Errorf("lean --src-deps %s failed: %w: %s", relFile, err, detail)
			}
			return nil, fmt.Errorf("lean --src-deps %s failed: %w", relFile, err)
		}
		var lines []string
		for raw := range strings.SplitSeq(stdout.String(), "\n") {
			line := strings.TrimSpace(raw)
			if line != "" {
				lines = append(lines, line)
			}
		}
		return lines, nil
	}
}

func runPythonClosure(root string) ([]string, error) {
	const script = `
import json, pathlib, sys
sys.path.insert(0, sys.argv[1])
import guard_protected_paths as gpp
models, err = gpp.protected_model_closure(pathlib.Path(sys.argv[2]))
if err is not None:
    print(err, file=sys.stderr)
    sys.exit(1)
print(json.dumps(sorted(models)))
`
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve repo root %q: %w", root, err)
	}
	cmd := exec.Command("python3", "-c", script, filepath.Join(absRoot, "scripts", "agent-harness"), absRoot)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("python protected_model_closure failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var got []string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		return nil, fmt.Errorf("parse python closure output %q: %w", stdout.String(), err)
	}
	slices.Sort(got)
	return got, nil
}
