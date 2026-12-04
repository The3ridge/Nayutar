package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func makeScenarioSources(n int) []SourceFile {
	var b strings.Builder
	b.WriteString("//go:build k8sdiff\n\npackage k8sdiff\n\nimport \"testing\"\n\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "func TestK8sDiff_S%02d_Scenario(t *testing.T) {}\n", i)
	}
	b.WriteString("func TestK8sDiff_HarnessSelfCheck(t *testing.T) {}\n")
	return []SourceFile{
		{Name: "scenarios_k8sdiff_test.go", Content: []byte(b.String())},
		{Name: "canonical_test.go", Content: []byte("package k8sdiff\nimport \"testing\"\nfunc TestCanonical(t *testing.T) {}\n")},
	}
}

func validMeta() Metadata {
	start := time.Date(2026, 4, 19, 3, 17, 0, 0, time.UTC)
	return Metadata{
		RunID:                      "123456789",
		RunAttempt:                 1,
		Event:                      "schedule",
		Ref:                        "refs/heads/main",
		SHA:                        "0123456789abcdef0123456789abcdef01234567",
		StartedAt:                  start,
		SuiteStartedAt:             start.Add(45 * time.Second),
		FinishedAt:                 start.Add(165 * time.Second),
		RunnerImageVersion:         "20260415.1.0",
		KindVersion:                "kind v0.33.0 go1.24.0 linux/amd64",
		NodeImage:                  "kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5",
		KwokControllerImageID:      "registry.k8s.io/kwok/kwok@sha256:6d25aa8fbdfe78845423160bf125b5513f9522e2770981f0945c2a250c2b26f0",
		KubeNetworkPoliciesImageID: "registry.k8s.io/networking/kube-network-policies@sha256:c671f98e444825d57c590c92da1b5e66070917c4d3dff1f9279775e6b73254fe",
		TestExitCode:               0,
	}
}

func encodeEvents(events []TestEvent) string {
	var b strings.Builder
	for _, ev := range events {
		data, err := json.Marshal(ev)
		if err != nil {
			panic(err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	return b.String()
}

func passingEvents(n int) []TestEvent {
	const pkg = "github.com/Kaikei-e/Nayutar/core/k8sdiff"
	evs := []TestEvent{
		{Action: "run", Package: pkg, Test: "TestCanonical"},
		{Action: "pass", Package: pkg, Test: "TestCanonical", Elapsed: 0.01},
		{Action: "run", Package: pkg, Test: "TestK8sDiff_HarnessSelfCheck"},
		{Action: "pass", Package: pkg, Test: "TestK8sDiff_HarnessSelfCheck", Elapsed: 0.25},
	}
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("TestK8sDiff_S%02d_Scenario", i)
		elapsed := float64(i) * 0.1
		evs = append(evs,
			TestEvent{Action: "run", Package: pkg, Test: name},
			TestEvent{Action: "run", Package: pkg, Test: name + "/sub"},
			TestEvent{Action: "pass", Package: pkg, Test: name + "/sub", Elapsed: elapsed / 2},
			TestEvent{Action: "pass", Package: pkg, Test: name, Elapsed: elapsed},
		)
	}
	evs = append(evs, TestEvent{Action: "pass", Package: pkg, Elapsed: 120.0})
	return evs
}

func TestProcessTable(t *testing.T) {
	const pkg = "github.com/Kaikei-e/Nayutar/core/k8sdiff"

	cases := []struct {
		name           string
		files          []SourceFile
		eventsJSON     string
		meta           Metadata
		wantExit       int
		wantRecord     bool
		wantSummary    bool
		wantSummarySub []string
		wantErrSub     string
	}{
		{
			name:        "all pass writes record with exact counts and durations",
			files:       makeScenarioSources(32),
			eventsJSON:  encodeEvents(passingEvents(32)),
			meta:        validMeta(),
			wantExit:    0,
			wantRecord:  true,
			wantSummary: true,
			wantSummarySub: []string{
				"Defined: 32 | Passed: 32 | Failed: 0 | Skipped: 0 | Exit code: 0",
				"| `TestK8sDiff_S01_Scenario` | pass | 0.100 |",
				"| `TestK8sDiff_S32_Scenario` | pass | 3.200 |",
			},
		},
		{
			name:  "one failure writes no record exits non-zero and writes summary",
			files: makeScenarioSources(30),
			eventsJSON: func() string {
				evs := passingEvents(29)
				evs = append(evs,
					TestEvent{Action: "run", Package: pkg, Test: "TestK8sDiff_S30_Scenario"},
					TestEvent{Action: "output", Package: pkg, Test: "TestK8sDiff_S30_Scenario", Output: "    boom: mismatch\n"},
					TestEvent{Action: "fail", Package: pkg, Test: "TestK8sDiff_S30_Scenario", Elapsed: 1.5},
					TestEvent{Action: "fail", Package: pkg, Elapsed: 50.0},
				)
				return encodeEvents(evs)
			}(),
			meta: func() Metadata {
				m := validMeta()
				m.TestExitCode = 1
				return m
			}(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: true,
			wantSummarySub: []string{
				"Defined: 30 | Passed: 29 | Failed: 1 | Skipped: 0 | Exit code: 1",
				"| `TestK8sDiff_S30_Scenario` | fail | 1.500 |",
			},
			wantErrSub: "1 scenario(s) failed",
		},
		{
			name:  "skipped scenario writes no record and exits non-zero",
			files: makeScenarioSources(30),
			eventsJSON: func() string {
				evs := passingEvents(29)
				evs = append(evs,
					TestEvent{Action: "run", Package: pkg, Test: "TestK8sDiff_S30_Scenario"},
					TestEvent{Action: "skip", Package: pkg, Test: "TestK8sDiff_S30_Scenario", Elapsed: 0.02},
				)
				return encodeEvents(evs)
			}(),
			meta:        validMeta(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: true,
			wantSummarySub: []string{
				"Defined: 30 | Passed: 29 | Failed: 0 | Skipped: 1 | Exit code: 0",
				"| `TestK8sDiff_S30_Scenario` | skip | 0.020 |",
			},
			wantErrSub: "1 scenario(s) skipped",
		},
		{
			name:        "fewer passed than defined writes no record and marks missing",
			files:       makeScenarioSources(32),
			eventsJSON:  encodeEvents(passingEvents(30)),
			meta:        validMeta(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: true,
			wantSummarySub: []string{
				"Defined: 32 | Passed: 30 | Failed: 0 | Skipped: 0 | Exit code: 0",
				"| `TestK8sDiff_S31_Scenario` | missing | 0.000 |",
				"| `TestK8sDiff_S32_Scenario` | missing | 0.000 |",
			},
			wantErrSub: "2 defined scenario(s) did not run",
		},
		{
			name:        "malformed JSON line returns error and writes no record",
			files:       makeScenarioSources(30),
			eventsJSON:  encodeEvents(passingEvents(2)) + "{not valid json\n",
			meta:        validMeta(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: false,
			wantErrSub:  "malformed test json",
		},
		{
			name:        "fewer than 30 defined scenarios writes no record",
			files:       makeScenarioSources(29),
			eventsJSON:  encodeEvents(passingEvents(29)),
			meta:        validMeta(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: true,
			wantErrSub:  "below minimum 30",
		},
		{
			name:       "non-zero go test exit code prevents record even if all scenarios passed",
			files:      makeScenarioSources(30),
			eventsJSON: encodeEvents(passingEvents(30)),
			meta: func() Metadata {
				m := validMeta()
				m.TestExitCode = 2
				return m
			}(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: true,
			wantErrSub:  "go test exited with code 2",
		},
		{
			name:  "non-scenario failure prevents record",
			files: makeScenarioSources(30),
			eventsJSON: func() string {
				evs := passingEvents(30)
				evs = append(evs, TestEvent{Action: "fail", Package: pkg, Test: "TestK8sDiff_HarnessSelfCheck", Elapsed: 0.5})
				return encodeEvents(evs)
			}(),
			meta:        validMeta(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: true,
			wantSummarySub: []string{
				"Non-scenario failures: `TestK8sDiff_HarnessSelfCheck`",
			},
			wantErrSub: "non-scenario failures",
		},
		{
			name:  "duplicate terminal event for scenario returns error",
			files: makeScenarioSources(30),
			eventsJSON: func() string {
				evs := passingEvents(30)
				evs = append(evs, TestEvent{Action: "pass", Package: pkg, Test: "TestK8sDiff_S01_Scenario", Elapsed: 0.1})
				return encodeEvents(evs)
			}(),
			meta:        validMeta(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: false,
			wantErrSub:  "duplicate terminal event",
		},
		{
			name:       "missing metadata field prevents record",
			files:      makeScenarioSources(30),
			eventsJSON: encodeEvents(passingEvents(30)),
			meta: func() Metadata {
				m := validMeta()
				m.KwokControllerImageID = ""
				return m
			}(),
			wantExit:    1,
			wantRecord:  false,
			wantSummary: true,
			wantErrSub:  "kwok_controller_image_id",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Process(tc.files, strings.NewReader(tc.eventsJSON), tc.meta)
			if res.ExitCode != tc.wantExit {
				t.Fatalf("ExitCode = %d, want %d (err=%v)", res.ExitCode, tc.wantExit, res.Err)
			}
			if tc.wantRecord {
				if res.Record == nil || len(res.RecordJSON) == 0 {
					t.Fatal("expected non-empty record")
				}
				if res.Err != nil {
					t.Fatalf("unexpected error: %v", res.Err)
				}
			} else {
				if res.Record != nil || len(res.RecordJSON) != 0 {
					t.Fatalf("expected no record, got %s", string(res.RecordJSON))
				}
				if res.Err == nil {
					t.Fatal("expected non-nil error")
				}
				if tc.wantErrSub != "" && !strings.Contains(res.Err.Error(), tc.wantErrSub) {
					t.Errorf("Err = %q, want substring %q", res.Err.Error(), tc.wantErrSub)
				}
			}
			if tc.wantSummary {
				if res.SummaryMarkdown == "" {
					t.Fatal("expected non-empty SummaryMarkdown")
				}
				for _, sub := range tc.wantSummarySub {
					if !strings.Contains(res.SummaryMarkdown, sub) {
						t.Errorf("SummaryMarkdown missing %q:\n%s", sub, res.SummaryMarkdown)
					}
				}
			}
		})
	}
}

func TestRecordJSONFieldsMatchTheDecidedSchema(t *testing.T) {
	res := Process(makeScenarioSources(32), strings.NewReader(encodeEvents(passingEvents(32))), validMeta())
	if res.ExitCode != 0 {
		t.Fatalf("Process failed: %v", res.Err)
	}

	var raw map[string]any
	if err := json.Unmarshal(res.RecordJSON, &raw); err != nil {
		t.Fatalf("unmarshal record JSON: %v", err)
	}

	wantKeys := []string{
		"event",
		"failed",
		"finished_at",
		"job_seconds",
		"kind_version",
		"kube_network_policies_image_id",
		"kwok_controller_image_id",
		"node_image",
		"passed",
		"ref",
		"run_attempt",
		"run_id",
		"runner_image_version",
		"scenarios",
		"scenarios_defined",
		"setup_seconds",
		"sha",
		"skipped",
		"started_at",
		"suite_seconds",
	}
	gotKeys := make([]string, 0, len(raw))
	for k := range raw {
		gotKeys = append(gotKeys, k)
	}
	slices.Sort(gotKeys)
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("record JSON keys = %v, want %v", gotKeys, wantKeys)
	}

	if res.Record.SetupSeconds != 45 || res.Record.SuiteSeconds != 120 || res.Record.JobSeconds != 165 {
		t.Errorf("durations = setup:%v suite:%v job:%v, want 45/120/165",
			res.Record.SetupSeconds, res.Record.SuiteSeconds, res.Record.JobSeconds)
	}
	if res.Record.StartedAt != "2026-04-19T03:17:00Z" || res.Record.FinishedAt != "2026-04-19T03:19:45Z" {
		t.Errorf("timestamps = %s .. %s", res.Record.StartedAt, res.Record.FinishedAt)
	}
	if len(res.Record.Scenarios) != 32 {
		t.Fatalf("len(Scenarios) = %d, want 32", len(res.Record.Scenarios))
	}
	if res.Record.Scenarios[0].Name != "TestK8sDiff_S01_Scenario" || res.Record.Scenarios[0].DurationSeconds != 0.1 {
		t.Errorf("first scenario = %+v", res.Record.Scenarios[0])
	}
}

func TestParseDefinedScenariosIgnoresNonTestsAndComments(t *testing.T) {
	files := []SourceFile{
		{
			Name: "a_k8sdiff_test.go",
			Content: []byte(`//go:build k8sdiff
package k8sdiff
import "testing"
// func TestK8sDiff_S99_CommentedOut(t *testing.T) {}
type x struct{}
func (x) TestK8sDiff_S98_Method(t *testing.T) {}
func TestK8sDiff_S02_Second(t *testing.T) {}
func TestK8sDiff_HarnessSelfCheck(t *testing.T) {}
`),
		},
		{
			Name: "b_k8sdiff_test.go",
			Content: []byte(`//go:build k8sdiff
package k8sdiff
import "testing"
func TestK8sDiff_S01_First(t *testing.T) {}
`),
		},
		{
			Name: "helper.go",
			Content: []byte(`package k8sdiff
func TestK8sDiff_S97_NotATestFile() {}
`),
		},
	}

	got, err := ParseDefinedScenarios(files)
	if err != nil {
		t.Fatalf("ParseDefinedScenarios: %v", err)
	}
	want := []string{"TestK8sDiff_S01_First", "TestK8sDiff_S02_Second"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
