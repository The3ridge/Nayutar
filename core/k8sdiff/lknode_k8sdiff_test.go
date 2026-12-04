//go:build k8sdiff

package k8sdiff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	envLKNodeBin     = "NAYUTAR_K8S_LK_NODE_BIN"
	envNodeContainer = "NAYUTAR_K8S_NODE_CONTAINER"
	envCNIBinDir     = "NAYUTAR_K8S_CNI_BIN_DIR"

	defaultCtrdSocket = "/run/containerd/containerd.sock"
	defaultS30Subnet  = "10.209.0.0/24"
	defaultS30Gateway = "10.209.0.1"
)

type lkNodeSummary struct {
	Unit     string
	Phase    lifecycle.Phase
	Restarts int
	Exited   bool
	ExitCode uint32
}

func (s lkNodeSummary) projectPhase() string {
	return string(work.ProjectLifecyclePhase(lifecycle.State{
		Phase:        s.Phase,
		RestartCount: s.Restarts,
		HasExited:    s.Exited,
		LastExitCode: s.ExitCode,
	}))
}

func parseLifecyclePhase(raw string) (lifecycle.Phase, error) {
	switch raw {
	case "init":
		return lifecycle.PhaseInit, nil
	case "starting":
		return lifecycle.PhaseStarting, nil
	case "running":
		return lifecycle.PhaseRunning, nil
	case "backoff":
		return lifecycle.PhaseBackoff, nil
	case "rolling_back":
		return lifecycle.PhaseRollingBack, nil
	case "stopping":
		return lifecycle.PhaseStopping, nil
	case "stopped":
		return lifecycle.PhaseStopped, nil
	default:
		return 0, fmt.Errorf("k8sdiff: unknown lk-node phase %q", raw)
	}
}

func parseLKNodeSummary(stdout string) (lkNodeSummary, error) {
	var found bool
	var out lkNodeSummary
	for _, rawLine := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "unit=") {
			continue
		}
		fields := strings.Fields(line)
		kv := make(map[string]string, len(fields))
		for _, f := range fields {
			k, v, ok := strings.Cut(f, "=")
			if !ok {
				return lkNodeSummary{}, fmt.Errorf("k8sdiff: malformed lk-node status token %q in %q", f, line)
			}
			kv[k] = v
		}
		phase, err := parseLifecyclePhase(kv["phase"])
		if err != nil {
			return lkNodeSummary{}, fmt.Errorf("%w (line=%q)", err, line)
		}
		restarts, err := strconv.Atoi(kv["restarts"])
		if err != nil {
			return lkNodeSummary{}, fmt.Errorf("k8sdiff: parse lk-node restarts %q: %w", kv["restarts"], err)
		}
		exited, err := strconv.ParseBool(kv["exited"])
		if err != nil {
			return lkNodeSummary{}, fmt.Errorf("k8sdiff: parse lk-node exited %q: %w", kv["exited"], err)
		}
		code64, err := strconv.ParseUint(kv["exitCode"], 10, 32)
		if err != nil {
			return lkNodeSummary{}, fmt.Errorf("k8sdiff: parse lk-node exitCode %q: %w", kv["exitCode"], err)
		}
		out = lkNodeSummary{
			Unit:     kv["unit"],
			Phase:    phase,
			Restarts: restarts,
			Exited:   exited,
			ExitCode: uint32(code64),
		}
		found = true
	}
	if !found {
		return lkNodeSummary{}, fmt.Errorf("k8sdiff: lk-node stdout missing summary line (stdout=%q)", strings.TrimSpace(stdout))
	}
	return out, nil
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func formatLKNodeDiag(exitStatus, stdout, stderr, cfgText string) string {
	return fmt.Sprintf("exit=%s\nstdout:\n%s\nstderr:\n%s\nconfig:\n%s",
		exitStatus,
		strings.TrimSpace(stdout),
		strings.TrimSpace(stderr),
		strings.TrimSpace(cfgText),
	)
}

type lkNodeSandbox struct {
	container    string
	remoteDir    string
	remoteBinDir string
	remoteBin    string
	netnsDir     string
	ipamDir      string
	cniBinDir    string
	ctrdNS       string
	bridgeName   string
	clock        sim.Clock
}

func readLKNodeEnv(getenv func(string) string) (lkNodeBin, container, cniBinDir string, err error) {
	lkNodeBin = strings.TrimSpace(getenv(envLKNodeBin))
	if lkNodeBin == "" {
		return "", "", "", fmt.Errorf("%s must be set to a host path of a statically linked (CGO_ENABLED=0) lk-node binary", envLKNodeBin)
	}
	container = strings.TrimSpace(getenv(envNodeContainer))
	if container == "" {
		return "", "", "", fmt.Errorf("%s must be set to the docker container name of the kind node", envNodeContainer)
	}
	cniBinDir = strings.TrimSpace(getenv(envCNIBinDir))
	if cniBinDir == "" {
		return "", "", "", fmt.Errorf("%s must be set to the CNI plugin binary directory inside the kind node", envCNIBinDir)
	}
	return lkNodeBin, container, cniBinDir, nil
}

func newLKNodeSandbox(t *testing.T, ctx context.Context, clock sim.Clock) *lkNodeSandbox {
	t.Helper()
	lkNodeBin, container, cniBinDir, err := readLKNodeEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(lkNodeBin)
	if err != nil {
		t.Fatalf("stat %s (%q): %v", envLKNodeBin, lkNodeBin, err)
	}
	if fi.IsDir() || fi.Mode()&0o111 == 0 {
		t.Fatalf("%s (%q) must be an executable regular file", envLKNodeBin, lkNodeBin)
	}

	seq := scenarioCounter.Add(1)
	suffix := fmt.Sprintf("s30-%s-%d", runTag, seq)
	remoteDir := "/tmp/nayutar-" + suffix
	// Place the executable under /var/tmp (kind's /var volume) rather than /tmp (tmpfs, which Docker defaults to noexec).
	remoteBinDir := "/var/tmp/nayutar-" + suffix
	sb := &lkNodeSandbox{
		container:    container,
		remoteDir:    remoteDir,
		remoteBinDir: remoteBinDir,
		remoteBin:    remoteBinDir + "/lk-node",
		netnsDir:     remoteDir + "/netns",
		ipamDir:      remoteDir + "/ipam",
		cniBinDir:    cniBinDir,
		ctrdNS:       "nayutar-" + suffix,
		bridgeName:   fmt.Sprintf("ns30%s%d", runTag, seq%1000),
		clock:        clock,
	}

	t.Cleanup(func() {
		cctx, cancel := sim.WithTimeout(context.Background(), clock, 30*time.Second)
		defer cancel()
		sb.cleanup(t, cctx)
	})

	preflightScript := `
set -eu
test -S "$1" || { echo "missing containerd socket: $1" >&2; exit 1; }
for p in loopback bridge host-local; do
  test -x "$2/$p" || { echo "missing executable CNI plugin: $2/$p" >&2; exit 1; }
done
mkdir -p "$3" "$4" "$5" "$6"
`
	if out, err := sb.dockerExecCombined(ctx, "sh", "-c", preflightScript, "_",
		defaultCtrdSocket, sb.cniBinDir, sb.remoteDir, sb.netnsDir, sb.ipamDir, sb.remoteBinDir); err != nil {
		t.Fatalf("kind node preflight failed (container=%s sock=%s cniBinDir=%s): %v\n%s",
			sb.container, defaultCtrdSocket, sb.cniBinDir, err, out)
	}
	if out, err := sb.copyLocalFile(ctx, lkNodeBin, sb.remoteBin); err != nil {
		t.Fatalf("stream lk-node into %s:%s: %v\n%s", sb.container, sb.remoteBin, err, out)
	}
	if out, err := sb.dockerExecCombined(ctx, "chmod", "0755", sb.remoteBin); err != nil {
		t.Fatalf("chmod lk-node inside %s: %v\n%s", sb.container, err, out)
	}
	return sb
}

func (s *lkNodeSandbox) cleanup(t *testing.T, ctx context.Context) {
	t.Helper()
	cleanupScript := `
ns="$1"
remote_dir="$2"
netns_dir="$3"
bridge="$4"
remote_bin_dir="$5"
if [ -d "$remote_dir" ]; then
  for pf in "$remote_dir"/*.pid; do
    [ -f "$pf" ] || continue
    pid="$(cat "$pf" 2>/dev/null || true)"
    if [ -n "$pid" ]; then
      kill -TERM "$pid" 2>/dev/null || true
      kill -KILL "$pid" 2>/dev/null || true
    fi
  done
fi
for id in $(ctr -n "$ns" tasks ls -q 2>/dev/null || true); do
  ctr -n "$ns" tasks kill -s SIGKILL "$id" || true
  ctr -n "$ns" tasks rm -f "$id" || true
done
for id in $(ctr -n "$ns" containers ls -q 2>/dev/null || true); do
  ctr -n "$ns" containers rm "$id" || true
done
for img in $(ctr -n "$ns" images ls -q 2>/dev/null || true); do
  ctr -n "$ns" images rm --sync "$img" || true
done
ctr namespaces rm "$ns" || true
if [ -d "$netns_dir" ]; then
  for f in "$netns_dir"/*; do
    [ -e "$f" ] || continue
    umount -l "$f" 2>/dev/null || true
    rm -f "$f" 2>/dev/null || true
  done
fi
ip link del "$bridge" 2>/dev/null || true
rm -rf "$remote_dir" "$remote_bin_dir" 2>/dev/null || true
`
	cleanupOut, cleanupErr := s.dockerExecCombined(ctx, "sh", "-c", cleanupScript, "_", s.ctrdNS, s.remoteDir, s.netnsDir, s.bridgeName, s.remoteBinDir)
	nsOut, nsErr := s.dockerExecCombined(ctx, "ctr", "namespaces", "ls", "-q")
	if nsErr != nil {
		t.Errorf("verify containerd namespace %s removed: ctr namespaces ls -q failed: %v\nns output:\n%s\ncleanup err=%v output:\n%s",
			s.ctrdNS, nsErr, nsOut, cleanupErr, cleanupOut)
		return
	}
	for _, listed := range strings.Fields(nsOut) {
		if listed == s.ctrdNS {
			t.Errorf("containerd namespace %s still listed after cleanup\nnamespaces:\n%s\ncleanup err=%v output:\n%s",
				s.ctrdNS, nsOut, cleanupErr, cleanupOut)
			return
		}
	}
}

func (s *lkNodeSandbox) dockerExecCombined(ctx context.Context, args ...string) (string, error) {
	cmdArgs := append([]string{"exec", s.container}, args...)
	cmd := exec.CommandContext(ctx, "docker", cmdArgs...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (s *lkNodeSandbox) writeRemoteFile(ctx context.Context, remotePath string, r io.Reader) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", s.container, "sh", "-c", `cat > "$1"`, "_", remotePath)
	cmd.Stdin = r
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (s *lkNodeSandbox) copyLocalFile(ctx context.Context, localPath, remotePath string) (string, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", localPath, err)
	}
	defer func() { _ = f.Close() }()
	return s.writeRemoteFile(ctx, remotePath, f)
}

func (s *lkNodeSandbox) encodeConfig(nu node.UnitSpec) ([]byte, error) {
	f, err := lkal.Parse(nu.ID+".lkal", []byte("@lkal \"0.1\"\n"))
	if err != nil {
		return nil, fmt.Errorf("k8sdiff: init lk-node LKAL config: %w", err)
	}
	if err := f.Set("containerd", lkal.Record{Fields: []lkal.Field{
		{Key: "socket", Value: lkal.String(defaultCtrdSocket)},
		{Key: "namespace", Value: lkal.String(s.ctrdNS)},
		{Key: "snapshotter", Value: lkal.String("overlayfs")},
	}}); err != nil {
		return nil, fmt.Errorf("k8sdiff: encode containerd block: %w", err)
	}
	if err := f.Set("cni", lkal.Record{Fields: []lkal.Field{
		{Key: "binDir", Value: lkal.String(s.cniBinDir)},
		{Key: "netnsDir", Value: lkal.String(s.netnsDir)},
		{Key: "network", Value: lkal.String(s.bridgeName)},
		{Key: "bridge", Value: lkal.String(s.bridgeName)},
		{Key: "dataDir", Value: lkal.String(s.ipamDir)},
		{Key: "ranges", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "r0", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "subnet", Value: lkal.String(defaultS30Subnet)},
				{Key: "gateway", Value: lkal.String(defaultS30Gateway)},
			}}},
		}}},
	}}); err != nil {
		return nil, fmt.Errorf("k8sdiff: encode cni block: %w", err)
	}

	// Omit unit.tenant and netpol: lk-node shares the kind node's root netns where
	// br_netfilter is enabled and applying Nayutar's inet forward policy drop would disrupt kind pods.
	unitFields := []lkal.Field{
		{Key: "id", Value: lkal.String(nu.ID)},
		{Key: "image", Value: lkal.String(nu.Image)},
	}
	if len(nu.Command) > 0 {
		list := make(lkal.List, len(nu.Command))
		for i, c := range nu.Command {
			list[i] = lkal.String(c)
		}
		unitFields = append(unitFields, lkal.Field{Key: "command", Value: list})
	}
	if len(nu.Args) > 0 {
		list := make(lkal.List, len(nu.Args))
		for i, a := range nu.Args {
			list[i] = lkal.String(a)
		}
		unitFields = append(unitFields, lkal.Field{Key: "args", Value: list})
	}
	if len(nu.Env) > 0 {
		envFields := make([]lkal.Field, 0, len(nu.Env))
		for _, kv := range nu.Env {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return nil, fmt.Errorf("k8sdiff: malformed env entry %q", kv)
			}
			envFields = append(envFields, lkal.Field{Key: k, Value: lkal.String(v)})
		}
		unitFields = append(unitFields, lkal.Field{Key: "env", Value: lkal.Record{Fields: envFields}})
	}
	if len(nu.Mounts) > 0 {
		mountFields := make([]lkal.Field, 0, len(nu.Mounts))
		for i, m := range nu.Mounts {
			mf := []lkal.Field{
				{Key: "source", Value: lkal.String(m.Source)},
				{Key: "destination", Value: lkal.String(m.Destination)},
			}
			if m.Type != "" {
				mf = append(mf, lkal.Field{Key: "type", Value: lkal.String(m.Type)})
			}
			if len(m.Options) > 0 {
				opts := make(lkal.List, len(m.Options))
				for j, o := range m.Options {
					opts[j] = lkal.String(o)
				}
				mf = append(mf, lkal.Field{Key: "options", Value: opts})
			}
			mountFields = append(mountFields, lkal.Field{
				Key:   fmt.Sprintf("m%d", i),
				Value: lkal.Record{Fields: mf},
			})
		}
		unitFields = append(unitFields, lkal.Field{Key: "mounts", Value: lkal.Record{Fields: mountFields}})
	}
	if nu.WorkingDir != "" {
		unitFields = append(unitFields, lkal.Field{Key: "workingDir", Value: lkal.String(nu.WorkingDir)})
	}
	unitFields = append(unitFields,
		lkal.Field{Key: "restart", Value: lkal.Enum(nu.Lifecycle.RestartPolicy.String())},
		lkal.Field{Key: "stopGraceMs", Value: lkal.Int(nu.Lifecycle.StopGraceMs)},
		lkal.Field{Key: "backoffBaseMs", Value: lkal.Int(nu.Lifecycle.BackoffBaseMs)},
		lkal.Field{Key: "backoffMaxMs", Value: lkal.Int(nu.Lifecycle.BackoffMaxMs)},
		lkal.Field{Key: "backoffResetMs", Value: lkal.Int(nu.Lifecycle.BackoffResetMs)},
	)
	if err := f.Set("unit", lkal.Record{Fields: unitFields}); err != nil {
		return nil, fmt.Errorf("k8sdiff: encode unit block: %w", err)
	}
	src := f.Format()
	if _, err := node.DecodeConfig(nu.ID+".lkal", src); err != nil {
		return nil, fmt.Errorf("k8sdiff: generated lk-node config failed node.DecodeConfig: %w\n%s", err, string(src))
	}
	return src, nil
}

func (s *lkNodeSandbox) copyConfig(t *testing.T, ctx context.Context, nu node.UnitSpec) (string, string) {
	t.Helper()
	src, err := s.encodeConfig(nu)
	if err != nil {
		t.Fatal(err)
	}
	remoteCfg := s.remoteDir + "/" + nu.ID + ".lkal"
	if out, err := s.writeRemoteFile(ctx, remoteCfg, bytes.NewReader(src)); err != nil {
		t.Fatalf("stream config %s into %s:%s: %v\n%s", nu.ID, s.container, remoteCfg, err, out)
	}
	return remoteCfg, string(src)
}

func extractExitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	return -1, err
}

func (s *lkNodeSandbox) assertUnitReleased(t *testing.T, ctx context.Context, unitID string) {
	t.Helper()
	netnsPath := s.netnsDir + "/" + unitID
	if out, err := s.dockerExecCombined(ctx, "sh", "-c", `test ! -e "$1"`, "_", netnsPath); err != nil {
		t.Fatalf("netns %s still exists after lk-node stopped: %v\n%s", netnsPath, err, out)
	}
	ctrs, err := s.dockerExecCombined(ctx, "ctr", "-n", s.ctrdNS, "containers", "ls", "-q")
	if err != nil {
		t.Fatalf("list containerd containers in %s: %v\n%s", s.ctrdNS, err, ctrs)
	}
	for _, id := range strings.Fields(ctrs) {
		if id == unitID {
			t.Fatalf("container %s still exists in namespace %s after lk-node stopped\ncontainers:\n%s", unitID, s.ctrdNS, ctrs)
		}
	}
	tasks, err := s.dockerExecCombined(ctx, "ctr", "-n", s.ctrdNS, "tasks", "ls", "-q")
	if err != nil {
		t.Fatalf("list containerd tasks in %s: %v\n%s", s.ctrdNS, err, tasks)
	}
	for _, id := range strings.Fields(tasks) {
		if id == unitID {
			t.Fatalf("task %s still exists in namespace %s after lk-node stopped\ntasks:\n%s", unitID, s.ctrdNS, tasks)
		}
	}
}

func (s *lkNodeSandbox) isTaskRunning(ctx context.Context, pidFile, unitID string) (bool, string) {
	out, err := s.dockerExecCombined(ctx, "sh", "-c",
		`test -s "$1" && ctr -n "$2" tasks ls`, "_", pidFile, s.ctrdNS)
	if err != nil {
		return false, fmt.Sprintf("err=%v output=%q", err, out)
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == unitID && fields[2] == "RUNNING" {
			return true, out
		}
	}
	return false, fmt.Sprintf("tasks=%q", out)
}

func (s *lkNodeSandbox) runUnitExit(t *testing.T, ctx context.Context, nu node.UnitSpec) (string, int64) {
	t.Helper()
	remoteCfg, cfgText := s.copyConfig(t, ctx, nu)
	cmd := exec.CommandContext(ctx, "docker", "exec", s.container, s.remoteBin, "-config", remoteCfg)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	procCode, execErr := extractExitCode(cmd.Run())
	if execErr != nil {
		t.Fatalf("run lk-node %s: %v\n%s", nu.ID, execErr,
			formatLKNodeDiag(fmt.Sprintf("unknown (%v)", execErr), stdout.String(), stderr.String(), cfgText))
	}
	codeStr := strconv.Itoa(procCode)
	if errText := strings.TrimSpace(stderr.String()); errText != "" {
		t.Fatalf("lk-node %s reported error on stderr\n%s", nu.ID,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	summary, err := parseLKNodeSummary(stdout.String())
	if err != nil {
		t.Fatalf("parse lk-node %s output: %v\n%s", nu.ID, err,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	if summary.Unit != nu.ID {
		t.Fatalf("lk-node reported unit=%q, want %q\n%s", summary.Unit, nu.ID,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	if summary.Phase != lifecycle.PhaseStopped || !summary.Exited {
		t.Fatalf("lk-node %s unexpected terminal summary: %+v\n%s", nu.ID, summary,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	wantProcCode := int(summary.ExitCode)
	if summary.ExitCode > 255 {
		wantProcCode = 1
	}
	if procCode != wantProcCode {
		t.Fatalf("lk-node %s process exit code %d != reported exitCode %d\n%s", nu.ID, procCode, summary.ExitCode,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	s.assertUnitReleased(t, ctx, nu.ID)

	return summary.projectPhase(), int64(summary.ExitCode)
}

func (s *lkNodeSandbox) runUnitAndStop(t *testing.T, ctx context.Context, nu node.UnitSpec) (string, int64) {
	t.Helper()
	remoteCfg, cfgText := s.copyConfig(t, ctx, nu)
	pidFile := s.remoteDir + "/" + nu.ID + ".pid"

	cmd := exec.CommandContext(ctx, "docker", "exec", s.container, "sh", "-c",
		`set -eu; echo $$ > "$1"; exec "$2" -config "$3"`, "_", pidFile, s.remoteBin, remoteCfg)
	var stdout, stderr lockedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lk-node %s: %v\nconfig:\n%s", nu.ID, err, strings.TrimSpace(cfgText))
	}
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	var earlyExited bool
	var earlyErr error
	var lastProbe string
	if err := Eventually(ctx, s.clock, 45*time.Second, 200*time.Millisecond, func(pctx context.Context) (bool, error) {
		select {
		case earlyErr = <-waitCh:
			earlyExited = true
			return true, nil
		default:
		}
		var running bool
		running, lastProbe = s.isTaskRunning(pctx, pidFile, nu.ID)
		return running, nil
	}); err != nil {
		t.Fatalf("wait for lk-node unit %s to enter RUNNING: %v (lastProbe=%s)\n%s",
			nu.ID, err, lastProbe,
			formatLKNodeDiag("running", stdout.String(), stderr.String(), cfgText))
	}
	if earlyExited {
		earlyCode, earlyExecErr := extractExitCode(earlyErr)
		status := strconv.Itoa(earlyCode)
		if earlyExecErr != nil {
			status = fmt.Sprintf("unknown (%v)", earlyExecErr)
		}
		t.Fatalf("lk-node %s exited before unit entered RUNNING (err=%v)\n%s",
			nu.ID, earlyErr, formatLKNodeDiag(status, stdout.String(), stderr.String(), cfgText))
	}

	if out, err := s.dockerExecCombined(ctx, "sh", "-c", `set -eu; pid="$(cat "$1")"; test -n "$pid"; kill -TERM "$pid"`, "_", pidFile); err != nil {
		t.Fatalf("send SIGTERM to lk-node %s: %v\n%s\n%s", nu.ID, err, out,
			formatLKNodeDiag("running", stdout.String(), stderr.String(), cfgText))
	}

	var runErr error
	select {
	case runErr = <-waitCh:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for lk-node %s to stop after SIGTERM: %v\n%s", nu.ID, ctx.Err(),
			formatLKNodeDiag("running", stdout.String(), stderr.String(), cfgText))
	}

	procCode, execErr := extractExitCode(runErr)
	if execErr != nil {
		t.Fatalf("wait lk-node %s after SIGTERM: %v\n%s", nu.ID, execErr,
			formatLKNodeDiag(fmt.Sprintf("unknown (%v)", execErr), stdout.String(), stderr.String(), cfgText))
	}
	codeStr := strconv.Itoa(procCode)
	if errText := strings.TrimSpace(stderr.String()); errText != "" {
		t.Fatalf("lk-node %s reported error on stderr during stop\n%s", nu.ID,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	summary, err := parseLKNodeSummary(stdout.String())
	if err != nil {
		t.Fatalf("parse lk-node %s stop output: %v\n%s", nu.ID, err,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	if summary.Unit != nu.ID {
		t.Fatalf("lk-node stop reported unit=%q, want %q\n%s", summary.Unit, nu.ID,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	if summary.Phase != lifecycle.PhaseStopped || !summary.Exited || summary.Restarts != 0 {
		t.Fatalf("lk-node %s unexpected stop summary: %+v\n%s", nu.ID, summary,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	wantProcCode := int(summary.ExitCode)
	if summary.ExitCode > 255 {
		wantProcCode = 1
	}
	if procCode != wantProcCode {
		t.Fatalf("lk-node %s stop process exit code %d != reported exitCode %d\n%s", nu.ID, procCode, summary.ExitCode,
			formatLKNodeDiag(codeStr, stdout.String(), stderr.String(), cfgText))
	}
	s.assertUnitReleased(t, ctx, nu.ID)

	return summary.projectPhase(), int64(summary.ExitCode)
}

func TestLKNodeS30Helpers(t *testing.T) {
	makeTerminatedPod := func(phase string, exitCode int64, withFinalizer bool) map[string]any {
		meta := map[string]any{
			"name":            "stop-pod",
			"namespace":       "kd-s30-test-1",
			"uid":             "00000000-0000-4000-8000-000000000030",
			"resourceVersion": "42",
			"generation":      1,
		}
		if withFinalizer {
			meta["finalizers"] = []string{"k8sdiff.nayutar.test/observe-exit"}
			meta["deletionTimestamp"] = "2026-12-04T15:00:00Z"
			meta["deletionGracePeriodSeconds"] = 2
		}
		term := map[string]any{
			"containerID": "containerd://abcdef",
			"exitCode":    exitCode,
			"finishedAt":  "2026-12-04T15:00:02Z",
			"startedAt":   "2026-12-04T15:00:00Z",
		}
		if exitCode == 0 {
			term["reason"] = "Completed"
		} else {
			term["reason"] = "Error"
			if exitCode == 137 {
				term["signal"] = 9
			}
		}
		return map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata":   meta,
			"spec": map[string]any{
				"nodeName":                      "nayutar-k8sdiff-control-plane",
				"restartPolicy":                 "Never",
				"terminationGracePeriodSeconds": 2,
				"volumes": []map[string]any{
					{
						"name":      "kube-api-access-abc12",
						"projected": map[string]any{"defaultMode": 420},
					},
				},
				"containers": []map[string]any{
					{
						"name":                     "main",
						"image":                    busyboxImage(),
						"imagePullPolicy":          "IfNotPresent",
						"command":                  []string{"sh", "-c", "sleep 300 & wait"},
						"resources":                map[string]any{},
						"terminationMessagePath":   "/dev/termination-log",
						"terminationMessagePolicy": "File",
						"volumeMounts": []map[string]any{
							{
								"name":      "kube-api-access-abc12",
								"mountPath": "/var/run/secrets/kubernetes.io/serviceaccount",
								"readOnly":  true,
							},
						},
					},
				},
			},
			"status": map[string]any{
				"phase":    phase,
				"qosClass": "BestEffort",
				"conditions": []map[string]any{
					{"type": "Ready", "status": "False", "reason": "PodCompleted", "lastProbeTime": nil, "lastTransitionTime": "2026-12-04T15:00:02Z"},
				},
				"containerStatuses": []map[string]any{
					{
						"name":         "main",
						"ready":        false,
						"started":      false,
						"restartCount": 0,
						"state":        map[string]any{"terminated": term},
						"lastState":    map[string]any{},
					},
				},
			},
		}
	}

	cases := []struct {
		name          string
		phase         string
		exitCode      int64
		withFinalizer bool
	}{
		{name: "zero", phase: "Succeeded", exitCode: 0},
		{name: "nonzero", phase: "Failed", exitCode: 7},
		{name: "stopTrapped", phase: "Succeeded", exitCode: 0, withFinalizer: true},
		{name: "stopUntrapped", phase: "Failed", exitCode: 137, withFinalizer: true},
	}
	for _, tc := range cases {
		pod := makeTerminatedPod(tc.phase, tc.exitCode, tc.withFinalizer)
		st, code := extractK8sPodTerminatedStatus(t, pod, tc.exitCode)
		if code != tc.exitCode {
			t.Fatalf("%s: got exitCode=%d, want %d", tc.name, code, tc.exitCode)
		}
		if string(st.Phase) != strings.ToLower(tc.phase) {
			t.Fatalf("%s: got phase=%q, want %q", tc.name, st.Phase, strings.ToLower(tc.phase))
		}
		line := fmt.Sprintf("unit=%s phase=stopped restarts=0 exited=true exitCode=%d\n", tc.name, tc.exitCode)
		summary, err := parseLKNodeSummary(line)
		if err != nil {
			t.Fatalf("%s: parseLKNodeSummary: %v", tc.name, err)
		}
		if got := summary.projectPhase(); got != string(st.Phase) {
			t.Fatalf("%s: lk-node projected phase=%q != k8s projected phase=%q", tc.name, got, st.Phase)
		}
	}

	fullEnv := map[string]string{
		envLKNodeBin:     "/tmp/lk-node",
		envNodeContainer: "nayutar-k8sdiff-control-plane",
		envCNIBinDir:     "/opt/cni/bin",
	}
	gotBin, gotCtr, gotCNI, err := readLKNodeEnv(func(k string) string { return fullEnv[k] })
	if err != nil {
		t.Fatalf("readLKNodeEnv with all required vars failed: %v", err)
	}
	if gotBin != fullEnv[envLKNodeBin] || gotCtr != fullEnv[envNodeContainer] || gotCNI != fullEnv[envCNIBinDir] {
		t.Fatalf("readLKNodeEnv got (%q, %q, %q), want (%q, %q, %q)",
			gotBin, gotCtr, gotCNI, fullEnv[envLKNodeBin], fullEnv[envNodeContainer], fullEnv[envCNIBinDir])
	}
	for _, missing := range []string{envLKNodeBin, envNodeContainer, envCNIBinDir} {
		_, _, _, err := readLKNodeEnv(func(k string) string {
			if k == missing {
				return ""
			}
			return fullEnv[k]
		})
		if err == nil {
			t.Fatalf("readLKNodeEnv succeeded when %s was empty", missing)
		}
	}

	mismatchPod := makeTerminatedPod("Failed", 137, true)
	proj := projectK8sViaK8sMap(t, mismatchPod)
	stRec, ok := recRecord(proj.Doc, "status")
	if !ok {
		t.Fatal("projected mismatch pod missing status")
	}
	uStatus, err := work.DecodeUnitStatus(stRec)
	if err != nil {
		t.Fatalf("DecodeUnitStatus: %v", err)
	}
	if _, err := crossCheckProjectedExitCode(uStatus, 0, K8sPodStatusSummary(mismatchPod)); err == nil {
		t.Fatal("expected mismatch error when projected lastExitCode differs from raw exitCode")
	}

	runningPod := makeTerminatedPod("Running", 137, true)
	rProj := projectK8sViaK8sMap(t, runningPod)
	rStRec, ok := recRecord(rProj.Doc, "status")
	if !ok {
		t.Fatal("projected running pod missing status")
	}
	rStatus, err := work.DecodeUnitStatus(rStRec)
	if err != nil {
		t.Fatalf("DecodeUnitStatus(running): %v", err)
	}
	if _, err := crossCheckProjectedExitCode(rStatus, 137, K8sPodStatusSummary(runningPod)); err == nil {
		t.Fatal("expected error when projected status omits lastExitCode")
	}
}
