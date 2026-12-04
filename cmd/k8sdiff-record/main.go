package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	eventsPath := flag.String("events", "", "path to go test -json output file")
	scenariosDir := flag.String("scenarios-dir", "core/k8sdiff", "directory containing core/k8sdiff Go sources")
	recordOut := flag.String("record-out", "", "path to write k8sdiff-record.json when all scenarios pass")
	summaryOut := flag.String("summary-out", "", "path to append Markdown summary (defaults to GITHUB_STEP_SUMMARY)")
	jobStartedAt := flag.String("job-started-at", "", "RFC3339 UTC timestamp when the job started")
	suiteStartedAt := flag.String("suite-started-at", "", "RFC3339 UTC timestamp when go test started")
	finishedAt := flag.String("finished-at", "", "RFC3339 UTC timestamp when go test finished (defaults to now UTC)")
	runID := flag.String("run-id", "", "workflow run ID (defaults to GITHUB_RUN_ID)")
	runAttempt := flag.String("run-attempt", "", "workflow run attempt (defaults to GITHUB_RUN_ATTEMPT)")
	eventName := flag.String("event", "", "workflow event name (defaults to GITHUB_EVENT_NAME)")
	ref := flag.String("ref", "", "git ref (defaults to GITHUB_REF)")
	sha := flag.String("sha", "", "git commit SHA (defaults to GITHUB_SHA)")
	runnerImageVersion := flag.String("runner-image-version", "", "runner image version (defaults to ImageVersion)")
	kindVersion := flag.String("kind-version", "", "installed kind version")
	nodeImage := flag.String("node-image", "", "pinned kindest/node image reference")
	kwokImageID := flag.String("kwok-image-id", "", "verified kwok-controller Pod imageID")
	knpImageID := flag.String("knp-image-id", "", "verified kube-network-policies Pod imageID")
	testExitCode := flag.Int("test-exit-code", 0, "exit code returned by go test -json")
	flag.Parse()

	if err := run(*eventsPath, *scenariosDir, *recordOut, *summaryOut, *jobStartedAt, *suiteStartedAt, *finishedAt,
		*runID, *runAttempt, *eventName, *ref, *sha, *runnerImageVersion, *kindVersion, *nodeImage,
		*kwokImageID, *knpImageID, *testExitCode); err != nil {
		fmt.Fprintf(os.Stderr, "k8sdiff-record: %s\n", err.Error())
		os.Exit(1)
	}
}

func run(
	eventsPath, scenariosDir, recordOut, summaryOut, jobStartedRaw, suiteStartedRaw, finishedRaw,
	runID, runAttemptRaw, eventName, ref, sha, runnerImageVersion, kindVersion, nodeImage,
	kwokImageID, knpImageID string, testExitCode int,
) error {
	if eventsPath == "" {
		return fmt.Errorf("-events is required")
	}
	if recordOut == "" {
		return fmt.Errorf("-record-out is required")
	}

	if summaryOut == "" {
		summaryOut = os.Getenv("GITHUB_STEP_SUMMARY")
	}
	if runID == "" {
		runID = os.Getenv("GITHUB_RUN_ID")
	}
	if runAttemptRaw == "" {
		runAttemptRaw = os.Getenv("GITHUB_RUN_ATTEMPT")
	}
	if eventName == "" {
		eventName = os.Getenv("GITHUB_EVENT_NAME")
	}
	if ref == "" {
		ref = os.Getenv("GITHUB_REF")
	}
	if sha == "" {
		sha = os.Getenv("GITHUB_SHA")
	}
	if runnerImageVersion == "" {
		runnerImageVersion = os.Getenv("ImageVersion")
	}

	var attempt int
	if strings.TrimSpace(runAttemptRaw) != "" {
		parsedAttempt, err := strconv.Atoi(strings.TrimSpace(runAttemptRaw))
		if err != nil {
			return fmt.Errorf("parse run_attempt %q: %w", runAttemptRaw, err)
		}
		attempt = parsedAttempt
	}

	var startedT, suiteStartedT, finishedT time.Time
	var err error
	if strings.TrimSpace(jobStartedRaw) != "" {
		if startedT, err = ParseTimestamp(jobStartedRaw); err != nil {
			return fmt.Errorf("job-started-at: %w", err)
		}
	}
	if strings.TrimSpace(suiteStartedRaw) != "" {
		if suiteStartedT, err = ParseTimestamp(suiteStartedRaw); err != nil {
			return fmt.Errorf("suite-started-at: %w", err)
		}
	}
	if strings.TrimSpace(finishedRaw) != "" {
		if finishedT, err = ParseTimestamp(finishedRaw); err != nil {
			return fmt.Errorf("finished-at: %w", err)
		}
	} else {
		finishedT = time.Now().UTC()
	}

	files, err := readScenarioSources(scenariosDir)
	if err != nil {
		return err
	}
	eventsData, err := os.ReadFile(eventsPath)
	if err != nil {
		return fmt.Errorf("read events %s: %w", eventsPath, err)
	}

	meta := Metadata{
		RunID:                      strings.TrimSpace(runID),
		RunAttempt:                 attempt,
		Event:                      strings.TrimSpace(eventName),
		Ref:                        strings.TrimSpace(ref),
		SHA:                        strings.TrimSpace(sha),
		StartedAt:                  startedT,
		SuiteStartedAt:             suiteStartedT,
		FinishedAt:                 finishedT,
		RunnerImageVersion:         strings.TrimSpace(runnerImageVersion),
		KindVersion:                strings.TrimSpace(kindVersion),
		NodeImage:                  strings.TrimSpace(nodeImage),
		KwokControllerImageID:      strings.TrimSpace(kwokImageID),
		KubeNetworkPoliciesImageID: strings.TrimSpace(knpImageID),
		TestExitCode:               testExitCode,
	}

	res := Process(files, bytes.NewReader(eventsData), meta)
	if res.SummaryMarkdown != "" {
		_, _ = os.Stdout.WriteString(res.SummaryMarkdown)
		if summaryOut != "" {
			if writeErr := appendFile(summaryOut, res.SummaryMarkdown); writeErr != nil {
				return fmt.Errorf("write summary %s: %w", summaryOut, writeErr)
			}
		}
	}
	if res.FailureLog != "" {
		_, _ = os.Stderr.WriteString(res.FailureLog)
	}
	if res.ExitCode != 0 {
		return res.Err
	}
	if err := os.WriteFile(recordOut, res.RecordJSON, 0o644); err != nil {
		return fmt.Errorf("write record %s: %w", recordOut, err)
	}
	return nil
}

func readScenarioSources(dir string) ([]SourceFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read scenarios dir %s: %w", dir, err)
	}
	var files []SourceFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		content, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", full, err)
		}
		files = append(files, SourceFile{Name: entry.Name(), Content: content})
	}
	return files, nil
}

func appendFile(path, content string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(content)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
