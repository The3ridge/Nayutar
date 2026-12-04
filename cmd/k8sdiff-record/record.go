package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"math"
	"slices"
	"strings"
	"time"
)

const (
	MinScenarios   = 30
	ScenarioPrefix = "TestK8sDiff_S"
)

type SourceFile struct {
	Name    string
	Content []byte
}

type TestEvent struct {
	Time    time.Time `json:"Time"`
	Action  string    `json:"Action"`
	Package string    `json:"Package"`
	Test    string    `json:"Test"`
	Elapsed float64   `json:"Elapsed"`
	Output  string    `json:"Output"`
}

type Metadata struct {
	RunID                      string
	RunAttempt                 int
	Event                      string
	Ref                        string
	SHA                        string
	StartedAt                  time.Time
	SuiteStartedAt             time.Time
	FinishedAt                 time.Time
	RunnerImageVersion         string
	KindVersion                string
	NodeImage                  string
	KwokControllerImageID      string
	KubeNetworkPoliciesImageID string
	TestExitCode               int
}

type ScenarioRecord struct {
	Name            string  `json:"name"`
	Result          string  `json:"result"`
	DurationSeconds float64 `json:"duration_seconds"`
}

type Record struct {
	RunID                      string           `json:"run_id"`
	RunAttempt                 int              `json:"run_attempt"`
	Event                      string           `json:"event"`
	Ref                        string           `json:"ref"`
	SHA                        string           `json:"sha"`
	StartedAt                  string           `json:"started_at"`
	FinishedAt                 string           `json:"finished_at"`
	JobSeconds                 float64          `json:"job_seconds"`
	SetupSeconds               float64          `json:"setup_seconds"`
	SuiteSeconds               float64          `json:"suite_seconds"`
	ScenariosDefined           int              `json:"scenarios_defined"`
	Passed                     int              `json:"passed"`
	Failed                     int              `json:"failed"`
	Skipped                    int              `json:"skipped"`
	Scenarios                  []ScenarioRecord `json:"scenarios"`
	RunnerImageVersion         string           `json:"runner_image_version"`
	KindVersion                string           `json:"kind_version"`
	NodeImage                  string           `json:"node_image"`
	KwokControllerImageID      string           `json:"kwok_controller_image_id"`
	KubeNetworkPoliciesImageID string           `json:"kube_network_policies_image_id"`
}

type RunSummary struct {
	Scenarios        map[string]ScenarioRecord
	StartedScenarios map[string]bool
	ScenarioOutputs  map[string][]string
	OtherFailures    []string
	OtherSkips       []string
	OtherOutputs     map[string][]string
}

type ProcessResult struct {
	ExitCode        int
	Record          *Record
	RecordJSON      []byte
	SummaryMarkdown string
	FailureLog      string
	Err             error
}

func ParseTimestamp(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", s, err)
	}
	return t.UTC(), nil
}

func ParseDefinedScenarios(files []SourceFile) ([]string, error) {
	fset := token.NewFileSet()
	seen := make(map[string]string)
	var names []string

	for _, sf := range files {
		if !strings.HasSuffix(sf.Name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, sf.Name, sf.Content, 0)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", sf.Name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			name := fn.Name.Name
			if !strings.HasPrefix(name, ScenarioPrefix) {
				continue
			}
			if prev, dup := seen[name]; dup {
				return nil, fmt.Errorf("duplicate scenario %s in %s and %s", name, prev, sf.Name)
			}
			seen[name] = sf.Name
			names = append(names, name)
		}
	}

	slices.Sort(names)
	return names, nil
}

func topLevelScenario(testName string) (string, bool) {
	if !strings.HasPrefix(testName, ScenarioPrefix) {
		return "", false
	}
	base, _, _ := strings.Cut(testName, "/")
	return base, true
}

func ParseTestJSON(r io.Reader) (RunSummary, error) {
	summary := RunSummary{
		Scenarios:        make(map[string]ScenarioRecord),
		StartedScenarios: make(map[string]bool),
		ScenarioOutputs:  make(map[string][]string),
		OtherOutputs:     make(map[string][]string),
	}

	br := bufio.NewReader(r)
	lineNum := 0
	for {
		line, readErr := br.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return summary, fmt.Errorf("read test json line %d: %w", lineNum+1, readErr)
		}
		lineNum++
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			var ev TestEvent
			if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
				return summary, fmt.Errorf("malformed test json on line %d: %w", lineNum, err)
			}
			if ev.Action == "" {
				return summary, fmt.Errorf("malformed test json on line %d: missing Action", lineNum)
			}
			if err := recordEvent(&summary, ev); err != nil {
				return summary, fmt.Errorf("line %d: %w", lineNum, err)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}

	slices.Sort(summary.OtherFailures)
	summary.OtherFailures = slices.Compact(summary.OtherFailures)
	slices.Sort(summary.OtherSkips)
	summary.OtherSkips = slices.Compact(summary.OtherSkips)
	return summary, nil
}

func recordEvent(summary *RunSummary, ev TestEvent) error {
	if ev.Action == "build-output" {
		key := ev.Package
		if key == "" {
			key = "<build>"
		}
		summary.OtherOutputs[key] = append(summary.OtherOutputs[key], ev.Output)
		return nil
	}
	if ev.Action == "build-fail" {
		key := ev.Package
		if key == "" {
			key = "<build>"
		}
		summary.OtherFailures = append(summary.OtherFailures, "build:"+key)
		return nil
	}

	if ev.Test == "" {
		pkgKey := ev.Package
		if pkgKey == "" {
			pkgKey = "<package>"
		}
		switch ev.Action {
		case "output":
			summary.OtherOutputs[pkgKey] = append(summary.OtherOutputs[pkgKey], ev.Output)
		case "fail":
			summary.OtherFailures = append(summary.OtherFailures, "package:"+pkgKey)
		}
		return nil
	}

	if base, ok := topLevelScenario(ev.Test); ok {
		isSubtest := strings.Contains(ev.Test, "/")
		switch ev.Action {
		case "run":
			if !isSubtest {
				summary.StartedScenarios[base] = true
			}
		case "output":
			summary.ScenarioOutputs[base] = append(summary.ScenarioOutputs[base], ev.Output)
		case "pass", "fail", "skip":
			if isSubtest {
				return nil
			}
			if _, dup := summary.Scenarios[base]; dup {
				return fmt.Errorf("duplicate terminal event %q for scenario %s", ev.Action, base)
			}
			summary.Scenarios[base] = ScenarioRecord{
				Name:            base,
				Result:          ev.Action,
				DurationSeconds: roundSecondsFloat(ev.Elapsed),
			}
		}
		return nil
	}

	if strings.Contains(ev.Test, "/") {
		base, _, _ := strings.Cut(ev.Test, "/")
		if ev.Action == "output" {
			summary.OtherOutputs[base] = append(summary.OtherOutputs[base], ev.Output)
		}
		return nil
	}

	switch ev.Action {
	case "output":
		summary.OtherOutputs[ev.Test] = append(summary.OtherOutputs[ev.Test], ev.Output)
	case "fail":
		summary.OtherFailures = append(summary.OtherFailures, ev.Test)
	case "skip":
		summary.OtherSkips = append(summary.OtherSkips, ev.Test)
	}
	return nil
}

func Process(files []SourceFile, events io.Reader, meta Metadata) ProcessResult {
	defined, err := ParseDefinedScenarios(files)
	if err != nil {
		return ProcessResult{ExitCode: 1, Err: err}
	}

	summary, err := ParseTestJSON(events)
	if err != nil {
		return ProcessResult{ExitCode: 1, Err: err}
	}

	definedSet := make(map[string]bool, len(defined))
	for _, name := range defined {
		definedSet[name] = true
	}

	var unexpected []string
	var passed, failed, skipped int
	for name, rec := range summary.Scenarios {
		switch rec.Result {
		case "pass":
			passed++
		case "fail":
			failed++
		case "skip":
			skipped++
		}
		if !definedSet[name] {
			unexpected = append(unexpected, name)
		}
	}
	slices.Sort(unexpected)

	rows := make([]ScenarioRecord, 0, len(defined)+len(unexpected))
	var missing []string
	var incomplete []string
	for _, name := range defined {
		if rec, ok := summary.Scenarios[name]; ok {
			rows = append(rows, rec)
		} else if summary.StartedScenarios[name] {
			incomplete = append(incomplete, name)
			rows = append(rows, ScenarioRecord{Name: name, Result: "incomplete"})
		} else {
			missing = append(missing, name)
			rows = append(rows, ScenarioRecord{Name: name, Result: "missing"})
		}
	}
	for _, name := range unexpected {
		rows = append(rows, summary.Scenarios[name])
	}

	failureLog := buildFailureLog(rows, summary)
	summaryMD := renderSummaryMarkdown(len(defined), passed, failed, skipped, rows, summary, meta)

	var problems []string
	if len(defined) < MinScenarios {
		problems = append(problems, fmt.Sprintf("scenarios_defined=%d is below minimum %d", len(defined), MinScenarios))
	}
	if meta.TestExitCode != 0 {
		problems = append(problems, fmt.Sprintf("go test exited with code %d", meta.TestExitCode))
	}
	if failed > 0 {
		problems = append(problems, fmt.Sprintf("%d scenario(s) failed", failed))
	}
	if skipped > 0 {
		problems = append(problems, fmt.Sprintf("%d scenario(s) skipped", skipped))
	}
	if len(incomplete) > 0 {
		problems = append(problems, fmt.Sprintf("%d scenario(s) did not finish: %s", len(incomplete), strings.Join(incomplete, ", ")))
	}
	if len(missing) > 0 {
		problems = append(problems, fmt.Sprintf("%d defined scenario(s) did not run: %s", len(missing), strings.Join(missing, ", ")))
	}
	if len(unexpected) > 0 {
		problems = append(problems, fmt.Sprintf("unexpected scenario(s) not in sources: %s", strings.Join(unexpected, ", ")))
	}
	if passed != len(defined) {
		problems = append(problems, fmt.Sprintf("passed=%d does not equal scenarios_defined=%d", passed, len(defined)))
	}
	if len(summary.OtherFailures) > 0 {
		problems = append(problems, fmt.Sprintf("non-scenario failures: %s", strings.Join(summary.OtherFailures, ", ")))
	}
	if len(summary.OtherSkips) > 0 {
		problems = append(problems, fmt.Sprintf("non-scenario skips: %s", strings.Join(summary.OtherSkips, ", ")))
	}

	if len(problems) > 0 {
		return ProcessResult{
			ExitCode:        1,
			SummaryMarkdown: summaryMD,
			FailureLog:      failureLog,
			Err:             errors.New(strings.Join(problems, "; ")),
		}
	}

	if err := validateMetadata(meta); err != nil {
		return ProcessResult{
			ExitCode:        1,
			SummaryMarkdown: summaryMD,
			FailureLog:      failureLog,
			Err:             err,
		}
	}

	started := meta.StartedAt.UTC()
	suiteStarted := meta.SuiteStartedAt.UTC()
	finished := meta.FinishedAt.UTC()
	setupSec := roundDurationSeconds(suiteStarted.Sub(started))
	suiteSec := roundDurationSeconds(finished.Sub(suiteStarted))
	jobSec := roundDurationSeconds(finished.Sub(started))

	rec := &Record{
		RunID:                      meta.RunID,
		RunAttempt:                 meta.RunAttempt,
		Event:                      meta.Event,
		Ref:                        meta.Ref,
		SHA:                        meta.SHA,
		StartedAt:                  started.Format(time.RFC3339),
		FinishedAt:                 finished.Format(time.RFC3339),
		JobSeconds:                 jobSec,
		SetupSeconds:               setupSec,
		SuiteSeconds:               suiteSec,
		ScenariosDefined:           len(defined),
		Passed:                     passed,
		Failed:                     failed,
		Skipped:                    skipped,
		Scenarios:                  rows,
		RunnerImageVersion:         meta.RunnerImageVersion,
		KindVersion:                meta.KindVersion,
		NodeImage:                  meta.NodeImage,
		KwokControllerImageID:      meta.KwokControllerImageID,
		KubeNetworkPoliciesImageID: meta.KubeNetworkPoliciesImageID,
	}

	encoded, err := MarshalRecord(rec)
	if err != nil {
		return ProcessResult{
			ExitCode:        1,
			SummaryMarkdown: summaryMD,
			Err:             err,
		}
	}

	return ProcessResult{
		ExitCode:        0,
		Record:          rec,
		RecordJSON:      encoded,
		SummaryMarkdown: summaryMD,
	}
}

func validateMetadata(meta Metadata) error {
	var missing []string
	if strings.TrimSpace(meta.RunID) == "" {
		missing = append(missing, "run_id")
	}
	if meta.RunAttempt < 1 {
		missing = append(missing, "run_attempt")
	}
	if strings.TrimSpace(meta.Event) == "" {
		missing = append(missing, "event")
	}
	if strings.TrimSpace(meta.Ref) == "" {
		missing = append(missing, "ref")
	}
	if strings.TrimSpace(meta.SHA) == "" {
		missing = append(missing, "sha")
	}
	if strings.TrimSpace(meta.RunnerImageVersion) == "" {
		missing = append(missing, "runner_image_version")
	}
	if strings.TrimSpace(meta.KindVersion) == "" {
		missing = append(missing, "kind_version")
	}
	if strings.TrimSpace(meta.NodeImage) == "" {
		missing = append(missing, "node_image")
	}
	if strings.TrimSpace(meta.KwokControllerImageID) == "" {
		missing = append(missing, "kwok_controller_image_id")
	}
	if strings.TrimSpace(meta.KubeNetworkPoliciesImageID) == "" {
		missing = append(missing, "kube_network_policies_image_id")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required metadata fields: %s", strings.Join(missing, ", "))
	}
	if meta.StartedAt.IsZero() || meta.SuiteStartedAt.IsZero() || meta.FinishedAt.IsZero() {
		return errors.New("started_at, suite_started_at, and finished_at must all be set")
	}
	if meta.SuiteStartedAt.Before(meta.StartedAt) {
		return fmt.Errorf("suite_started_at (%s) is before started_at (%s)", meta.SuiteStartedAt.UTC().Format(time.RFC3339), meta.StartedAt.UTC().Format(time.RFC3339))
	}
	if meta.FinishedAt.Before(meta.SuiteStartedAt) {
		return fmt.Errorf("finished_at (%s) is before suite_started_at (%s)", meta.FinishedAt.UTC().Format(time.RFC3339), meta.SuiteStartedAt.UTC().Format(time.RFC3339))
	}
	return nil
}

func MarshalRecord(rec *Record) ([]byte, error) {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal record: %w", err)
	}
	return append(data, '\n'), nil
}

func renderSummaryMarkdown(defined, passed, failed, skipped int, rows []ScenarioRecord, summary RunSummary, meta Metadata) string {
	var b strings.Builder
	b.WriteString("## Kubernetes v1.37 Differential Oracle\n\n")
	fmt.Fprintf(&b, "- Defined: %d | Passed: %d | Failed: %d | Skipped: %d | Exit code: %d\n",
		defined, passed, failed, skipped, meta.TestExitCode)
	if len(summary.OtherFailures) > 0 {
		fmt.Fprintf(&b, "- Non-scenario failures: `%s`\n", strings.Join(summary.OtherFailures, "`, `"))
	}
	if len(summary.OtherSkips) > 0 {
		fmt.Fprintf(&b, "- Non-scenario skips: `%s`\n", strings.Join(summary.OtherSkips, "`, `"))
	}
	b.WriteString("\n| Scenario | Result | Duration (s) |\n")
	b.WriteString("| --- | --- | ---: |\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "| `%s` | %s | %.3f |\n", row.Name, row.Result, row.DurationSeconds)
	}
	return b.String()
}

func buildFailureLog(rows []ScenarioRecord, summary RunSummary) string {
	var b strings.Builder
	for _, row := range rows {
		if row.Result == "fail" || row.Result == "incomplete" {
			lines := summary.ScenarioOutputs[row.Name]
			if len(lines) == 0 {
				continue
			}
			fmt.Fprintf(&b, "=== %s (%s) ===\n", row.Name, row.Result)
			for _, line := range lines {
				b.WriteString(line)
				if !strings.HasSuffix(line, "\n") {
					b.WriteByte('\n')
				}
			}
		}
	}
	for _, other := range summary.OtherFailures {
		key := strings.TrimPrefix(strings.TrimPrefix(other, "package:"), "build:")
		lines := summary.OtherOutputs[key]
		if len(lines) == 0 {
			continue
		}
		fmt.Fprintf(&b, "=== %s ===\n", other)
		for _, line := range lines {
			b.WriteString(line)
			if !strings.HasSuffix(line, "\n") {
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

func roundDurationSeconds(d time.Duration) float64 {
	return roundSecondsFloat(d.Seconds())
}

func roundSecondsFloat(v float64) float64 {
	return math.Round(v*1000) / 1000
}
