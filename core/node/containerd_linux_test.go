//go:build linux && containerd

package node_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/cgroup"
	"github.com/Kaikei-e/Nayutar/core/node/cni"
	ctrd "github.com/Kaikei-e/Nayutar/core/node/containerd"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/node/netns"
	"github.com/Kaikei-e/Nayutar/core/work"
	"github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/snapshots"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"tags.cncf.io/container-device-interface/pkg/cdi"
)

const probeProgramSource = `package main

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type report struct {
	LoopbackOK   bool   ` + "`json:\"loopbackOK\"`" + `
	Eth0IP       string ` + "`json:\"eth0IP\"`" + `
	ServerEth0IP string ` + "`json:\"serverEth0IP,omitempty\"`" + `
	ServerReply  string ` + "`json:\"serverReply,omitempty\"`" + `
	EnvValue     string ` + "`json:\"envValue\"`" + `
	MountInput   string ` + "`json:\"mountInput\"`" + `
	MountInfo    string ` + "`json:\"mountInfo,omitempty\"`" + `
}

func checkLoopback() bool {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return false
	}
	defer ln.Close()
	done := make(chan bool, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- false
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("ok"))
		done <- true
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		return false
	}
	defer c.Close()
	b, err := io.ReadAll(c)
	return err == nil && string(b) == "ok" && <-done
}

func findEth0IP() string {
	iface, err := net.InterfaceByName("eth0")
	if err != nil {
		return ""
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if ok && ipNet.IP.To4() != nil {
			return ipNet.IP.To4().String()
		}
	}
	return ""
}

func writeReport(name string, rep report) {
	raw, _ := json.Marshal(rep)
	_ = os.WriteFile("/out/"+name+"-report.json", raw, 0o644)
}

func exitCodeEnv() int {
	raw := os.Getenv("PROBE_EXIT_CODE")
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 1
	}
	return n
}

func main() {
	name := os.Getenv("PROBE_NAME")
	if name == "" {
		name = "probe"
	}
	inputRaw, _ := os.ReadFile("/out/input.txt")
	mountInput := strings.TrimSpace(string(inputRaw))
	eth0IP := findEth0IP()
	envVal := os.Getenv("NAYUTAR_TEST_ENV")

	switch os.Getenv("PROBE_MODE") {
	case "tcp-server":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)

		addr := os.Getenv("PROBE_ADDR")
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			os.Exit(11)
		}
		writeReport(name, report{
			LoopbackOK: true,
			Eth0IP:     eth0IP,
			EnvValue:   envVal,
			MountInput: mountInput,
		})
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_, _ = conn.Write([]byte("hello-from-server:" + eth0IP))
				_ = conn.Close()
			}
		}()
		<-sigCh
		_ = ln.Close()
		_ = os.WriteFile("/out/"+name+"-term", []byte("got-sigterm"), 0o644)
		os.Exit(0)

	case "tcp-client":
		addr := os.Getenv("PROBE_ADDR")
		var reply string
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			b, rerr := io.ReadAll(conn)
			_ = conn.Close()
			if rerr == nil && len(b) > 0 {
				reply = string(b)
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if reply == "" {
			os.Exit(12)
		}
		serverIP := strings.TrimPrefix(reply, "hello-from-server:")
		writeReport(name, report{
			LoopbackOK:   true,
			Eth0IP:       eth0IP,
			ServerEth0IP: serverIP,
			ServerReply:  reply,
			EnvValue:     envVal,
			MountInput:   mountInput,
		})
		os.Exit(exitCodeEnv())

	default:
		var mountInfo string
		if os.Getenv("PROBE_READ_MOUNTINFO") == "1" {
			if raw, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
				mountInfo = string(raw)
			}
		}
		writeReport(name, report{
			LoopbackOK: checkLoopback(),
			Eth0IP:     eth0IP,
			EnvValue:   envVal,
			MountInput: mountInput,
			MountInfo:  mountInfo,
		})
		os.Exit(exitCodeEnv())
	}
}
`

type probeReport struct {
	LoopbackOK   bool   `json:"loopbackOK"`
	Eth0IP       string `json:"eth0IP"`
	ServerEth0IP string `json:"serverEth0IP"`
	ServerReply  string `json:"serverReply"`
	EnvValue     string `json:"envValue"`
	MountInput   string `json:"mountInput"`
	MountInfo    string `json:"mountInfo"`
}

type recordingRuntime struct {
	inner node.Runtime

	mu     sync.Mutex
	events []string
}

func (r *recordingRuntime) record(op, cid string) {
	r.mu.Lock()
	r.events = append(r.events, op+":"+cid)
	r.mu.Unlock()
}

func (r *recordingRuntime) teardownEvents() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.events))
	copy(out, r.events)
	return out
}

func (r *recordingRuntime) EnsureImage(ctx context.Context, image string) error {
	return r.inner.EnsureImage(ctx, image)
}

func (r *recordingRuntime) CreateContainer(ctx context.Context, spec node.ContainerSpec) error {
	return r.inner.CreateContainer(ctx, spec)
}

func (r *recordingRuntime) StartTask(ctx context.Context, containerID string) (<-chan node.ExitResult, error) {
	return r.inner.StartTask(ctx, containerID)
}

func (r *recordingRuntime) SignalTask(ctx context.Context, containerID string, sig syscall.Signal) error {
	return r.inner.SignalTask(ctx, containerID, sig)
}

func (r *recordingRuntime) DeleteTask(ctx context.Context, containerID string) error {
	r.record("delete-task", containerID)
	return r.inner.DeleteTask(ctx, containerID)
}

func (r *recordingRuntime) DeleteContainer(ctx context.Context, containerID string) error {
	r.record("delete-container", containerID)
	return r.inner.DeleteContainer(ctx, containerID)
}

func requireContainerdSock(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Fatalf("containerd integration tests require root (euid=0), got euid=%d", os.Geteuid())
	}
	sockPath := os.Getenv("NAYUTAR_CONTAINERD_SOCK")
	if sockPath == "" {
		t.Fatal("NAYUTAR_CONTAINERD_SOCK must be set for -tags containerd tests")
	}
	return sockPath
}

func requireContainerdEnv(t *testing.T) (sockPath, cniBinDir string) {
	t.Helper()
	sockPath = requireContainerdSock(t)
	cniBinDir = os.Getenv("NAYUTAR_CNI_BIN_DIR")
	if cniBinDir == "" {
		t.Fatal("NAYUTAR_CNI_BIN_DIR must be set for -tags containerd tests")
	}
	return sockPath, cniBinDir
}

func buildProbeOCIArchive(t *testing.T, imageRef string) []byte {
	t.Helper()
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcFile, []byte(probeProgramSource), 0o600); err != nil {
		t.Fatalf("write probe source: %v", err)
	}
	goMod := "module probe\n\ngo 1.24\n"
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte(goMod), 0o600); err != nil {
		t.Fatalf("write probe go.mod: %v", err)
	}
	binPath := filepath.Join(srcDir, "probe")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", binPath, ".")
	cmd.Dir = srcDir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build static probe binary: %v\n%s", err, out)
	}
	binBytes, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatalf("read probe binary: %v", err)
	}

	var layerBuf bytes.Buffer
	ltw := tar.NewWriter(&layerBuf)
	for _, dir := range []string{"bin/", "out/"} {
		if err := ltw.WriteHeader(&tar.Header{
			Name:     dir,
			Typeflag: tar.TypeDir,
			Mode:     0o755,
		}); err != nil {
			t.Fatalf("tar dir %s: %v", dir, err)
		}
	}
	if err := ltw.WriteHeader(&tar.Header{
		Name:     "bin/probe",
		Typeflag: tar.TypeReg,
		Mode:     0o755,
		Size:     int64(len(binBytes)),
	}); err != nil {
		t.Fatalf("tar bin/probe header: %v", err)
	}
	if _, err := ltw.Write(binBytes); err != nil {
		t.Fatalf("tar bin/probe body: %v", err)
	}
	if err := ltw.Close(); err != nil {
		t.Fatalf("close layer tar: %v", err)
	}
	layerBytes := layerBuf.Bytes()
	layerDigest := digest.FromBytes(layerBytes)

	imgCfg := v1.Image{
		Platform: v1.Platform{
			Architecture: runtime.GOARCH,
			OS:           "linux",
		},
		Config: v1.ImageConfig{
			Entrypoint: []string{"/bin/probe"},
			WorkingDir: "/",
		},
		RootFS: v1.RootFS{
			Type:    "layers",
			DiffIDs: []digest.Digest{layerDigest},
		},
	}
	cfgBytes, err := json.Marshal(imgCfg)
	if err != nil {
		t.Fatalf("marshal image config: %v", err)
	}
	cfgDigest := digest.FromBytes(cfgBytes)

	manifest := v1.Manifest{
		Versioned: ocispec.Versioned{SchemaVersion: 2},
		MediaType: v1.MediaTypeImageManifest,
		Config: v1.Descriptor{
			MediaType: v1.MediaTypeImageConfig,
			Digest:    cfgDigest,
			Size:      int64(len(cfgBytes)),
		},
		Layers: []v1.Descriptor{
			{
				MediaType: v1.MediaTypeImageLayer,
				Digest:    layerDigest,
				Size:      int64(len(layerBytes)),
			},
		},
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	manifestDigest := digest.FromBytes(manifestBytes)

	index := v1.Index{
		Versioned: ocispec.Versioned{SchemaVersion: 2},
		MediaType: v1.MediaTypeImageIndex,
		Manifests: []v1.Descriptor{
			{
				MediaType: v1.MediaTypeImageManifest,
				Digest:    manifestDigest,
				Size:      int64(len(manifestBytes)),
				Platform:  &v1.Platform{Architecture: runtime.GOARCH, OS: "linux"},
				Annotations: map[string]string{
					v1.AnnotationRefName: imageRef,
				},
			},
		},
	}
	indexBytes, err := json.Marshal(index)
	if err != nil {
		t.Fatalf("marshal index: %v", err)
	}
	layoutBytes := []byte(`{"imageLayoutVersion":"1.0.0"}`)

	var archiveBuf bytes.Buffer
	tw := tar.NewWriter(&archiveBuf)
	addFile := func(name string, data []byte) {
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Typeflag: tar.TypeReg,
			Mode:     0o644,
			Size:     int64(len(data)),
		}); err != nil {
			t.Fatalf("archive header %s: %v", name, err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatalf("archive body %s: %v", name, err)
		}
	}
	addFile("oci-layout", layoutBytes)
	addFile("index.json", indexBytes)
	addFile("blobs/sha256/"+hexDigest(layerBytes), layerBytes)
	addFile("blobs/sha256/"+hexDigest(cfgBytes), cfgBytes)
	addFile("blobs/sha256/"+hexDigest(manifestBytes), manifestBytes)
	if err := tw.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return archiveBuf.Bytes()
}

func hexDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%x", sum[:])
}

func readProbeReport(t *testing.T, outDir, name string) probeReport {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(outDir, name+"-report.json"))
	if err != nil {
		t.Fatalf("read %s-report.json: %v", name, err)
	}
	var rep probeReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("unmarshal %s-report.json: %v", name, err)
	}
	return rep
}

func assertContainerAndSnapshotsAbsent(t *testing.T, ctx context.Context, adapter *ctrd.Adapter, cid string) {
	t.Helper()
	if ctr, err := adapter.Client().LoadContainer(ctx, cid); !errdefs.IsNotFound(err) {
		if err == nil {
			if _, terr := ctr.Task(ctx, nil); terr == nil {
				t.Fatalf("task for container %s still exists", cid)
			}
		}
		t.Fatalf("container %s still exists or unexpected error: %v", cid, err)
	}

	snapSvc := adapter.Client().SnapshotService(ctrd.DefaultSnapshotter)
	var leakedSnaps []string
	err := snapSvc.Walk(ctx, func(_ context.Context, info snapshots.Info) error {
		if strings.HasPrefix(info.Name, cid+"-snap-") {
			leakedSnaps = append(leakedSnaps, info.Name)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk snapshots: %v", err)
	}
	if len(leakedSnaps) > 0 {
		t.Fatalf("leaked snapshots for %s: %v", cid, leakedSnaps)
	}
}

func setupContainerdWithProbeImage(t *testing.T, ctx context.Context, sockPath, nsName string, cdiSpecDirs []string, mountPolicy *node.MountPolicy) (*ctrd.Adapter, string) {
	t.Helper()
	const imageRef = "oci.local/nayutar-probe:test"

	adapter, err := ctrd.New(ctrd.Config{
		Address:     sockPath,
		Namespace:   nsName,
		Snapshotter: ctrd.DefaultSnapshotter,
		CDISpecDirs: cdiSpecDirs,
		MountPolicy: mountPolicy,
	})
	if err != nil {
		t.Fatalf("connect containerd: %v", err)
	}
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(namespaces.WithNamespace(context.Background(), nsName), 10*time.Second)
		defer cancel()
		_ = adapter.Client().ImageService().Delete(cctx, imageRef)
		_ = adapter.Close()
	})

	archive := buildProbeOCIArchive(t, imageRef)
	imported, err := adapter.Import(ctx, bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("import OCI archive: %v", err)
	}
	if len(imported) == 0 {
		t.Fatal("import returned zero images")
	}
	if err := adapter.EnsureImage(ctx, imageRef); err != nil {
		t.Fatalf("ensure image %s: %v", imageRef, err)
	}
	return adapter, imageRef
}

func assertFullHostCleanup(t *testing.T, adapter *ctrd.Adapter, nsName, unitID string, containerNames []string, netnsDir, ipamNetDir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(namespaces.WithNamespace(context.Background(), nsName), 10*time.Second)
	defer cancel()

	// 1. Netns mount point removed.
	if _, err := os.Stat(filepath.Join(netnsDir, unitID)); !os.IsNotExist(err) {
		t.Fatalf("netns file %s still exists: err=%v", filepath.Join(netnsDir, unitID), err)
	}

	// 2. host-local IPAM has no IP file referencing unitID.
	entries, err := os.ReadDir(ipamNetDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read ipam dir %s: %v", ipamNetDir, err)
	}
	for _, ent := range entries {
		if ent.IsDir() || ent.Name() == "lock" || ent.Name() == "last_reserved_ip.0" {
			continue
		}
		raw, _ := os.ReadFile(filepath.Join(ipamNetDir, ent.Name()))
		if strings.Contains(string(raw), unitID) {
			t.Fatalf("host-local IPAM leaked IP %s for %s: %s", ent.Name(), unitID, string(raw))
		}
	}

	// 3. Containers, tasks, and snapshots removed for every derived container ID.
	for _, cname := range containerNames {
		assertContainerAndSnapshotsAbsent(t, ctx, adapter, node.ContainerID(unitID, cname))
	}
}

func TestContainerdDirectExecutionEndToEnd(t *testing.T) {
	sockPath, cniBinDir := requireContainerdEnv(t)

	nsName := fmt.Sprintf("nayutar-it-%d", os.Getpid())
	bridgeName := fmt.Sprintf("nayt%d", os.Getpid()%100000)
	netName := bridgeName
	subnet := netip.MustParsePrefix("10.203.0.0/24")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	const testTenant = "it-tenant"
	bindRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(TempDir): %v", err)
	}
	roDir := filepath.Join(bindRoot, "ro-check")
	if err := os.MkdirAll(roDir, 0o755); err != nil {
		t.Fatalf("mkdir ro-check: %v", err)
	}
	mountPolicy := &node.MountPolicy{
		AllowedHostPaths: map[string]node.AllowedHostPath{
			"out": {PathPrefix: bindRoot, Tenant: testTenant, ReadOnly: false, AllowExec: false},
			"ro":  {PathPrefix: roDir, Tenant: testTenant, ReadOnly: true, AllowExec: false},
		},
		AllowTmpfs: true,
	}

	adapter, imageRef := setupContainerdWithProbeImage(t, ctx, sockPath, nsName, nil, mountPolicy)
	t.Cleanup(func() {
		_ = exec.Command("ip", "link", "del", bridgeName).Run()
	})

	netnsDir := filepath.Join(t.TempDir(), "netns")
	ipamDataDir := filepath.Join(t.TempDir(), "ipam")
	nsMgr, err := netns.NewManager(netnsDir)
	if err != nil {
		t.Fatalf("netns.NewManager: %v", err)
	}
	cniChain, err := cni.NewBridgeChain(cni.BridgeConfig{
		BinDir:      cniBinDir,
		NetworkName: netName,
		Bridge:      bridgeName,
		DataDir:     ipamDataDir,
		Ranges: []cni.IPRange{
			{Subnet: subnet.String(), Gateway: "10.203.0.1"},
		},
	})
	if err != nil {
		t.Fatalf("cni.NewBridgeChain: %v", err)
	}
	ipamNetDir := filepath.Join(ipamDataDir, netName)

	t.Run("two_containers_shared_netns_clean_exit_keeps_running_then_stop", func(t *testing.T) {
		unitID := "probe-shared-netns"
		outDir, err := os.MkdirTemp(bindRoot, "out-*")
		if err != nil {
			t.Fatalf("MkdirTemp outDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(outDir, "input.txt"), []byte("hello-bind-mount"), 0o644); err != nil {
			t.Fatalf("write input.txt: %v", err)
		}

		rec := &recordingRuntime{inner: adapter}
		runCtx, runCancel := context.WithCancel(ctx)
		defer runCancel()

		clientExitedWhileRunning := make(chan struct{})
		var signalOnce sync.Once

		runner, err := node.NewRunner(node.RunnerConfig{
			Unit: node.UnitSpec{
				ID:           unitID,
				Tenant:       testTenant,
				RuntimeClass: node.DefaultRuntimeClass,
				Containers: []node.UnitContainerSpec{
					{
						Name:  "server",
						Order: 10,
						Image: imageRef,
						Env: []string{
							"PROBE_NAME=server",
							"PROBE_MODE=tcp-server",
							"PROBE_ADDR=127.0.0.1:18080",
							"NAYUTAR_TEST_ENV=server-env",
						},
						Mounts: []node.Mount{
							{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
						},
					},
					{
						Name:  "client",
						Order: 20,
						Image: imageRef,
						Env: []string{
							"PROBE_NAME=client",
							"PROBE_MODE=tcp-client",
							"PROBE_ADDR=127.0.0.1:18080",
							"NAYUTAR_TEST_ENV=client-env",
						},
						Mounts: []node.Mount{
							{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
						},
					},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartNever,
					StopGraceMs:    5000,
					BackoffBaseMs:  200,
					BackoffMaxMs:   1000,
					BackoffResetMs: 5000,
					CNICount:       2,
					ContainerCount: 2,
				},
			},
			Runtime: rec,
			Netns:   nsMgr,
			CNI:     cniChain,
			OnTransition: func(st lifecycle.State) {
				if st.Phase == lifecycle.PhaseRunning &&
					len(st.Containers) == 2 &&
					st.Containers[0].TaskRunning &&
					!st.Containers[1].TaskRunning &&
					st.Containers[1].HasExited &&
					st.Containers[1].LastExitCode == 0 {
					signalOnce.Do(func() { close(clientExitedWhileRunning) })
				}
			},
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}

		var observedRunningAfterClientExit bool
		stopDone := make(chan struct{})
		go func() {
			defer close(stopDone)
			select {
			case <-clientExitedWhileRunning:
				observedRunningAfterClientExit = true
				runCancel()
			case <-time.After(30 * time.Second):
				runCancel()
			}
		}()

		st, err := runner.Run(runCtx)
		<-stopDone
		if err != nil {
			t.Fatalf("Runner.Run: %v (state=%+v)", err, st)
		}
		if !observedRunningAfterClientExit {
			t.Fatalf("unit did not remain in PhaseRunning after client exited 0 (state=%+v)", st)
		}
		if st.Phase != lifecycle.PhaseStopped || len(st.Containers) != 2 {
			t.Fatalf("unexpected terminal state: %+v", st)
		}
		if !st.Containers[0].HasExited || st.Containers[0].LastExitCode != 0 ||
			!st.Containers[1].HasExited || st.Containers[1].LastExitCode != 0 {
			t.Fatalf("expected both containers to exit 0, got %+v", st.Containers)
		}

		serverRep := readProbeReport(t, outDir, "server")
		clientRep := readProbeReport(t, outDir, "client")
		if !clientRep.LoopbackOK || !strings.HasPrefix(clientRep.ServerReply, "hello-from-server:") {
			t.Fatalf("client failed to reach server over 127.0.0.1: %+v", clientRep)
		}
		ip, err := netip.ParseAddr(clientRep.Eth0IP)
		if err != nil || !subnet.Contains(ip) {
			t.Fatalf("client eth0 IP %q not inside subnet %s: %+v", clientRep.Eth0IP, subnet, clientRep)
		}
		if clientRep.Eth0IP != serverRep.Eth0IP || clientRep.ServerEth0IP != serverRep.Eth0IP {
			t.Fatalf("containers did not share netns eth0 IP: server=%+v client=%+v", serverRep, clientRep)
		}
		if serverRep.EnvValue != "server-env" || clientRep.EnvValue != "client-env" || clientRep.MountInput != "hello-bind-mount" {
			t.Fatalf("env or mount mismatch: server=%+v client=%+v", serverRep, clientRep)
		}
		termRaw, err := os.ReadFile(filepath.Join(outDir, "server-term"))
		if err != nil || strings.TrimSpace(string(termRaw)) != "got-sigterm" {
			t.Fatalf("server did not observe SIGTERM: raw=%q err=%v", string(termRaw), err)
		}

		serverID := node.ContainerID(unitID, "server")
		clientID := node.ContainerID(unitID, "client")
		wantTeardown := []string{
			"delete-task:" + clientID,
			"delete-task:" + serverID,
			"delete-container:" + clientID,
			"delete-container:" + serverID,
		}
		if got := rec.teardownEvents(); !reflect.DeepEqual(got, wantTeardown) {
			t.Fatalf("teardown order = %v, want %v", got, wantTeardown)
		}
		assertFullHostCleanup(t, adapter, nsName, unitID, []string{"server", "client"}, netnsDir, ipamNetDir)
	})

	t.Run("two_containers_both_exit0_succeeds_and_cleans_up", func(t *testing.T) {
		unitID := "probe-both-exit0"
		outDir, err := os.MkdirTemp(bindRoot, "out-*")
		if err != nil {
			t.Fatalf("MkdirTemp outDir: %v", err)
		}
		rec := &recordingRuntime{inner: adapter}

		runner, err := node.NewRunner(node.RunnerConfig{
			Unit: node.UnitSpec{
				ID:           unitID,
				Tenant:       testTenant,
				RuntimeClass: node.DefaultRuntimeClass,
				Containers: []node.UnitContainerSpec{
					{
						Name:  "first",
						Order: 10,
						Image: imageRef,
						Env:   []string{"PROBE_NAME=first", "PROBE_MODE=exit0"},
						Mounts: []node.Mount{
							{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
						},
					},
					{
						Name:  "second",
						Order: 20,
						Image: imageRef,
						Env:   []string{"PROBE_NAME=second", "PROBE_MODE=exit0"},
						Mounts: []node.Mount{
							{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
						},
					},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartNever,
					StopGraceMs:    3000,
					BackoffBaseMs:  200,
					BackoffMaxMs:   1000,
					BackoffResetMs: 5000,
					CNICount:       2,
					ContainerCount: 2,
				},
			},
			Runtime: rec,
			Netns:   nsMgr,
			CNI:     cniChain,
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
		st, err := runner.Run(ctx)
		if err != nil {
			t.Fatalf("Runner.Run: %v (state=%+v)", err, st)
		}
		if st.Phase != lifecycle.PhaseStopped || st.Failed || !st.HasExited || st.LastExitCode != 0 {
			t.Fatalf("expected clean succeeded terminal state, got %+v", st)
		}
		firstID := node.ContainerID(unitID, "first")
		secondID := node.ContainerID(unitID, "second")
		wantTeardown := []string{
			"delete-task:" + secondID,
			"delete-task:" + firstID,
			"delete-container:" + secondID,
			"delete-container:" + firstID,
		}
		if got := rec.teardownEvents(); !reflect.DeepEqual(got, wantTeardown) {
			t.Fatalf("teardown order = %v, want %v", got, wantTeardown)
		}
		assertFullHostCleanup(t, adapter, nsName, unitID, []string{"first", "second"}, netnsDir, ipamNetDir)
	})

	t.Run("two_containers_failure_fate_shared_reverse_teardown", func(t *testing.T) {
		unitID := "probe-fate-shared"
		outDir, err := os.MkdirTemp(bindRoot, "out-*")
		if err != nil {
			t.Fatalf("MkdirTemp outDir: %v", err)
		}
		rec := &recordingRuntime{inner: adapter}

		runner, err := node.NewRunner(node.RunnerConfig{
			Unit: node.UnitSpec{
				ID:           unitID,
				Tenant:       testTenant,
				RuntimeClass: node.DefaultRuntimeClass,
				Containers: []node.UnitContainerSpec{
					{
						Name:  "server",
						Order: 10,
						Image: imageRef,
						Env: []string{
							"PROBE_NAME=server",
							"PROBE_MODE=tcp-server",
							"PROBE_ADDR=127.0.0.1:18081",
						},
						Mounts: []node.Mount{
							{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
						},
					},
					{
						Name:  "worker",
						Order: 20,
						Image: imageRef,
						Env: []string{
							"PROBE_NAME=worker",
							"PROBE_MODE=tcp-client",
							"PROBE_ADDR=127.0.0.1:18081",
							"PROBE_EXIT_CODE=42",
						},
						Mounts: []node.Mount{
							{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
						},
					},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartNever,
					StopGraceMs:    5000,
					BackoffBaseMs:  200,
					BackoffMaxMs:   1000,
					BackoffResetMs: 5000,
					CNICount:       2,
					ContainerCount: 2,
				},
			},
			Runtime: rec,
			Netns:   nsMgr,
			CNI:     cniChain,
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
		st, err := runner.Run(ctx)
		if err != nil {
			t.Fatalf("Runner.Run: %v (state=%+v)", err, st)
		}
		if st.Phase != lifecycle.PhaseStopped || !st.HasExited || st.LastExitCode != 42 {
			t.Fatalf("expected representative exit code 42, got %+v", st)
		}
		if len(st.Containers) != 2 || st.Containers[1].LastExitCode != 42 || !st.Containers[0].HasExited {
			t.Fatalf("unexpected container exit states: %+v", st.Containers)
		}
		termRaw, err := os.ReadFile(filepath.Join(outDir, "server-term"))
		if err != nil || strings.TrimSpace(string(termRaw)) != "got-sigterm" {
			t.Fatalf("server did not observe SIGTERM on peer failure: raw=%q err=%v", string(termRaw), err)
		}
		serverID := node.ContainerID(unitID, "server")
		workerID := node.ContainerID(unitID, "worker")
		wantTeardown := []string{
			"delete-task:" + workerID,
			"delete-task:" + serverID,
			"delete-container:" + workerID,
			"delete-container:" + serverID,
		}
		if got := rec.teardownEvents(); !reflect.DeepEqual(got, wantTeardown) {
			t.Fatalf("teardown order = %v, want %v", got, wantTeardown)
		}
		assertFullHostCleanup(t, adapter, nsName, unitID, []string{"server", "worker"}, netnsDir, ipamNetDir)
	})

	t.Run("unknown_runtime_class_rejected_and_cleaned_up", func(t *testing.T) {
		unitID := "probe-bad-runtime"
		runner, err := node.NewRunner(node.RunnerConfig{
			Unit: node.UnitSpec{
				ID:           unitID,
				RuntimeClass: "kata",
				Containers: []node.UnitContainerSpec{
					{
						Name:  "main",
						Order: 10,
						Image: imageRef,
					},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartNever,
					StopGraceMs:    3000,
					BackoffBaseMs:  200,
					BackoffMaxMs:   1000,
					BackoffResetMs: 5000,
					CNICount:       2,
					ContainerCount: 1,
				},
			},
			Runtime: adapter,
			Netns:   nsMgr,
			CNI:     cniChain,
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
		st, err := runner.Run(ctx)
		if !errors.Is(err, node.ErrUnknownRuntimeClass) {
			t.Fatalf("Runner.Run err = %v, want errors.Is(err, node.ErrUnknownRuntimeClass)", err)
		}
		if st.Phase != lifecycle.PhaseStopped || !st.Failed {
			t.Fatalf("expected failed stopped state after unknown runtimeClass, got %+v", st)
		}
		assertFullHostCleanup(t, adapter, nsName, unitID, []string{"main"}, netnsDir, ipamNetDir)
	})

	t.Run("bind_mount_enforces_ro_nosuid_nodev_noexec_and_private_propagation_in_mountinfo", func(t *testing.T) {
		unitID := "probe-mountinfo"
		outDir, err := os.MkdirTemp(bindRoot, "out-*")
		if err != nil {
			t.Fatalf("MkdirTemp outDir: %v", err)
		}
		runner, err := node.NewRunner(node.RunnerConfig{
			Unit: node.UnitSpec{
				ID:           unitID,
				Tenant:       testTenant,
				RuntimeClass: node.DefaultRuntimeClass,
				Containers: []node.UnitContainerSpec{
					{
						Name:  "main",
						Order: 10,
						Image: imageRef,
						Env: []string{
							"PROBE_NAME=main",
							"PROBE_MODE=exit0",
							"PROBE_READ_MOUNTINFO=1",
						},
						Mounts: []node.Mount{
							{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
							{Source: roDir, Destination: "/rodata", Type: "bind"},
						},
					},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartNever,
					StopGraceMs:    3000,
					BackoffBaseMs:  200,
					BackoffMaxMs:   1000,
					BackoffResetMs: 5000,
					CNICount:       2,
					ContainerCount: 1,
				},
			},
			Runtime: adapter,
			Netns:   nsMgr,
			CNI:     cniChain,
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
		st, err := runner.Run(ctx)
		if err != nil || st.Failed || !st.AllCleanExited() {
			t.Fatalf("Runner.Run failed: st=%+v err=%v", st, err)
		}
		raw, err := os.ReadFile(filepath.Join(outDir, "main-report.json"))
		if err != nil {
			t.Fatalf("read main-report.json: %v", err)
		}
		var rep probeReport
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatalf("unmarshal report: %v", err)
		}
		var foundLine string
		for _, line := range strings.Split(rep.MountInfo, "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 7 && fields[4] == "/rodata" {
				foundLine = line
				opts := strings.Split(fields[5], ",")
				for _, req := range []string{"ro", "nosuid", "nodev", "noexec"} {
					if !slices.Contains(opts, req) {
						t.Fatalf("/rodata mountinfo options %v missing %q (line: %s)", opts, req, line)
					}
				}
				for _, optField := range fields[6:] {
					if optField == "-" {
						break
					}
					if strings.HasPrefix(optField, "shared:") ||
						strings.HasPrefix(optField, "master:") ||
						strings.HasPrefix(optField, "propagate_from:") ||
						optField == "unbindable" {
						t.Fatalf("/rodata mountinfo has disallowed propagation field %q (line: %s)", optField, line)
					}
				}
				break
			}
		}
		if foundLine == "" {
			t.Fatalf("/rodata entry missing in /proc/self/mountinfo:\n%s", rep.MountInfo)
		}
		assertFullHostCleanup(t, adapter, nsName, unitID, []string{"main"}, netnsDir, ipamNetDir)
	})
}

func TestContainerdUnresolvedCDIDeviceLeavesNothingBehind(t *testing.T) {
	sockPath := requireContainerdSock(t)

	cdiSpecDir := t.TempDir()
	// Stop the CDI fsnotify watcher before t.TempDir removes cdiSpecDir.
	t.Cleanup(func() {
		_ = cdi.Configure(cdi.WithAutoRefresh(false), cdi.WithSpecDirs(cdi.DefaultSpecDirs...))
	})

	nsName := fmt.Sprintf("nayutar-cdi-%d-%d", os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	adapter, imageRef := setupContainerdWithProbeImage(t, ctx, sockPath, nsName, []string{cdiSpecDir}, nil)

	unitID := fmt.Sprintf("cdi-precheck-%d-%d", os.Getpid(), time.Now().UnixNano())
	missingID := node.ContainerID(unitID, "missing")
	err := adapter.CreateContainer(ctx, node.ContainerSpec{
		ID:           missingID,
		UnitID:       unitID,
		Name:         "missing",
		RuntimeClass: node.DefaultRuntimeClass,
		Image:        imageRef,
		CDIDevices:   []string{"vendor.example/class=missing"},
	})
	if err == nil || !errors.Is(err, node.ErrCDIDeviceUnresolved) {
		t.Fatalf("CreateContainer(missing CDI) err = %v, want non-nil wrapping ErrCDIDeviceUnresolved", err)
	}

	nsCtx := namespaces.WithNamespace(ctx, nsName)
	assertContainerAndSnapshotsAbsent(t, nsCtx, adapter, missingID)

	const validCDISpecJSON = `{
  "cdiVersion": "0.6.0",
  "kind": "vendor.example/class",
  "devices": [
    {
      "name": "present",
      "containerEdits": {
        "env": ["NAYUTAR_CDI_TEST=1"]
      }
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(cdiSpecDir, "vendor-example.json"), []byte(validCDISpecJSON), 0o600); err != nil {
		t.Fatalf("write CDI spec: %v", err)
	}
	// Force a synchronous rescan because auto-refresh updates via fsnotify asynchronously.
	if err := cdi.Configure(cdi.WithSpecDirs(cdiSpecDir)); err != nil {
		t.Fatalf("refresh CDI spec dir: %v", err)
	}

	presentID := node.ContainerID(unitID, "present")
	t.Cleanup(func() {
		_ = adapter.DeleteContainer(context.Background(), presentID)
	})
	if err := adapter.CreateContainer(ctx, node.ContainerSpec{
		ID:           presentID,
		UnitID:       unitID,
		Name:         "present",
		RuntimeClass: node.DefaultRuntimeClass,
		Image:        imageRef,
		CDIDevices:   []string{"vendor.example/class=present"},
	}); err != nil {
		t.Fatalf("CreateContainer(present CDI) failed: %v", err)
	}

	ctr, err := adapter.Client().LoadContainer(nsCtx, presentID)
	if err != nil {
		t.Fatalf("LoadContainer(%s): %v", presentID, err)
	}
	ociSpec, err := ctr.Spec(nsCtx)
	if err != nil {
		t.Fatalf("container.Spec(%s): %v", presentID, err)
	}
	if ociSpec == nil || ociSpec.Process == nil || !slices.Contains(ociSpec.Process.Env, "NAYUTAR_CDI_TEST=1") {
		t.Fatalf("OCI spec missing NAYUTAR_CDI_TEST=1: %+v", ociSpec)
	}

	if err := adapter.DeleteContainer(ctx, presentID); err != nil {
		t.Fatalf("DeleteContainer(%s): %v", presentID, err)
	}
	assertContainerAndSnapshotsAbsent(t, nsCtx, adapter, presentID)
}

func TestContainerdUnitDeviceBridgeToCDI(t *testing.T) {
	sockPath := requireContainerdSock(t)

	cdiSpecDir := t.TempDir()
	// Stop the CDI fsnotify watcher before t.TempDir removes cdiSpecDir.
	t.Cleanup(func() {
		_ = cdi.Configure(cdi.WithAutoRefresh(false), cdi.WithSpecDirs(cdi.DefaultSpecDirs...))
	})

	nsName := fmt.Sprintf("nayutar-cdi-bridge-%d-%d", os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	adapter, imageRef := setupContainerdWithProbeImage(t, ctx, sockPath, nsName, []string{cdiSpecDir}, nil)

	const nodeCfgSrc = `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u0", containers "app" { order = 10, image = "oci.local/app:v1" } }
deviceCatalog {
  dev-missing { class = "accel-test", cdiName = "vendor.example/class=missing" }
  dev-present { class = "accel-test", cdiName = "vendor.example/class=present" }
}
`
	nodeCfg, err := node.DecodeConfig("bridge-catalog.lkal", []byte(nodeCfgSrc))
	if err != nil {
		t.Fatalf("node.DecodeConfig: %v", err)
	}

	unitID := fmt.Sprintf("cdi-bridge-%d", os.Getpid())
	unitDoc := fmt.Sprintf(`@lkal "0.1"
spec {
  containers {
    missing-consumer { order = 10, image = %q }
    present-consumer { order = 20, image = %q }
  }
  devices {
    req-missing { class = "accel-test", container = "missing-consumer" }
    req-present { class = "accel-test", container = "present-consumer" }
  }
  placement {
    node = "node-01"
    epoch = 1
    devices {
      req-missing { forNode = "node-01", forRequest { class = "accel-test", container = "missing-consumer" }, ids = ["dev-missing"] }
      req-present { forNode = "node-01", forRequest { class = "accel-test", container = "present-consumer" }, ids = ["dev-present"] }
    }
  }
}
`, imageRef, imageRef)
	f, err := lkal.Parse("bridge-unit.lkal", []byte(unitDoc))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	specVal, err := f.Get("spec")
	if err != nil {
		t.Fatalf("get spec: %v", err)
	}
	unitSpec, err := work.ToNodeUnitWithDevices("tenant-a", unitID, "node-01", specVal.(lkal.Record), nodeCfg.DeviceCatalog)
	if err != nil {
		t.Fatalf("ToNodeUnitWithDevices: %v", err)
	}
	if len(unitSpec.Containers) != 2 {
		t.Fatalf("containers len = %d, want 2", len(unitSpec.Containers))
	}

	cMissing := unitSpec.Containers[0]
	missingID := node.ContainerID(unitSpec.ID, cMissing.Name)
	err = adapter.CreateContainer(ctx, node.ContainerSpec{
		ID:           missingID,
		UnitID:       unitSpec.ID,
		Name:         cMissing.Name,
		RuntimeClass: unitSpec.RuntimeClass,
		Image:        cMissing.Image,
		CDIDevices:   cMissing.CDIDevices,
	})
	if err == nil || !errors.Is(err, node.ErrCDIDeviceUnresolved) {
		t.Fatalf("CreateContainer(missing bridged CDI) err = %v, want ErrCDIDeviceUnresolved", err)
	}
	nsCtx := namespaces.WithNamespace(ctx, nsName)
	assertContainerAndSnapshotsAbsent(t, nsCtx, adapter, missingID)

	const validCDISpecJSON = `{
  "cdiVersion": "0.6.0",
  "kind": "vendor.example/class",
  "devices": [
    {
      "name": "present",
      "containerEdits": {
        "env": ["NAYUTAR_CDI_BRIDGE_TEST=1"]
      }
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(cdiSpecDir, "vendor-example.json"), []byte(validCDISpecJSON), 0o600); err != nil {
		t.Fatalf("write CDI spec: %v", err)
	}
	// Force a synchronous rescan because auto-refresh updates via fsnotify asynchronously.
	if err := cdi.Configure(cdi.WithSpecDirs(cdiSpecDir)); err != nil {
		t.Fatalf("refresh CDI spec dir: %v", err)
	}

	cPresent := unitSpec.Containers[1]
	presentID := node.ContainerID(unitSpec.ID, cPresent.Name)
	t.Cleanup(func() {
		_ = adapter.DeleteContainer(context.Background(), presentID)
	})
	if err := adapter.CreateContainer(ctx, node.ContainerSpec{
		ID:           presentID,
		UnitID:       unitSpec.ID,
		Name:         cPresent.Name,
		RuntimeClass: unitSpec.RuntimeClass,
		Image:        cPresent.Image,
		CDIDevices:   cPresent.CDIDevices,
	}); err != nil {
		t.Fatalf("CreateContainer(present bridged CDI) failed: %v", err)
	}

	ctr, err := adapter.Client().LoadContainer(nsCtx, presentID)
	if err != nil {
		t.Fatalf("LoadContainer(%s): %v", presentID, err)
	}
	ociSpec, err := ctr.Spec(nsCtx)
	if err != nil {
		t.Fatalf("container.Spec(%s): %v", presentID, err)
	}
	if ociSpec == nil || ociSpec.Process == nil || !slices.Contains(ociSpec.Process.Env, "NAYUTAR_CDI_BRIDGE_TEST=1") {
		t.Fatalf("OCI spec missing NAYUTAR_CDI_BRIDGE_TEST=1: %+v", ociSpec)
	}

	if err := adapter.DeleteContainer(ctx, presentID); err != nil {
		t.Fatalf("DeleteContainer(%s): %v", presentID, err)
	}
	assertContainerAndSnapshotsAbsent(t, nsCtx, adapter, presentID)
}

func TestHostCgroupV2UnifiedHierarchy(t *testing.T) {
	probe := cgroup.OSProbe()
	if err := node.CheckCgroupV2(probe); err != nil {
		t.Fatalf("CheckCgroupV2(OSProbe()) failed: %v", err)
	}
	controllersPath := filepath.Join(node.DefaultCgroupMount, "cgroup.controllers")
	controllers, err := probe.ReadControllers(controllersPath)
	if err != nil {
		t.Fatalf("ReadControllers(%s) failed after CheckCgroupV2 passed: %v", controllersPath, err)
	}
	t.Logf("host %s cgroup v2 controllers=%q", node.DefaultCgroupMount, strings.TrimSpace(string(controllers)))
}

type transientDeleteTaskRuntime struct {
	inner     node.Runtime
	targetCID string
	failLeft  int
	injectErr error

	mu     sync.Mutex
	events []string
}

func (r *transientDeleteTaskRuntime) EnsureImage(ctx context.Context, image string) error {
	return r.inner.EnsureImage(ctx, image)
}

func (r *transientDeleteTaskRuntime) CreateContainer(ctx context.Context, spec node.ContainerSpec) error {
	return r.inner.CreateContainer(ctx, spec)
}

func (r *transientDeleteTaskRuntime) StartTask(ctx context.Context, containerID string) (<-chan node.ExitResult, error) {
	return r.inner.StartTask(ctx, containerID)
}

func (r *transientDeleteTaskRuntime) SignalTask(ctx context.Context, containerID string, sig syscall.Signal) error {
	return r.inner.SignalTask(ctx, containerID, sig)
}

func (r *transientDeleteTaskRuntime) DeleteTask(ctx context.Context, containerID string) error {
	r.mu.Lock()
	if containerID == r.targetCID && r.failLeft > 0 {
		r.failLeft--
		r.events = append(r.events, "delete-task-fail:"+containerID)
		r.mu.Unlock()
		return r.injectErr
	}
	r.mu.Unlock()
	err := r.inner.DeleteTask(ctx, containerID)
	r.mu.Lock()
	if err == nil {
		r.events = append(r.events, "delete-task-ok:"+containerID)
	} else {
		r.events = append(r.events, "delete-task-err:"+containerID)
	}
	r.mu.Unlock()
	return err
}

func (r *transientDeleteTaskRuntime) DeleteContainer(ctx context.Context, containerID string) error {
	r.mu.Lock()
	r.events = append(r.events, "delete-container:"+containerID)
	r.mu.Unlock()
	return r.inner.DeleteContainer(ctx, containerID)
}

func (r *transientDeleteTaskRuntime) snapshotEvents() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func TestContainerdTaskDeletionReliability(t *testing.T) {
	sockPath, cniBinDir := requireContainerdEnv(t)

	nsName := fmt.Sprintf("nayutar-del-%d-%d", os.Getpid(), time.Now().UnixNano())
	bridgeName := fmt.Sprintf("nayd%d", os.Getpid()%100000)
	netName := bridgeName
	subnet := netip.MustParsePrefix("10.204.0.0/24")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	const testTenant = "it-tenant"
	bindRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(TempDir): %v", err)
	}
	mountPolicy := &node.MountPolicy{
		AllowedHostPaths: map[string]node.AllowedHostPath{
			"out": {PathPrefix: bindRoot, Tenant: testTenant, ReadOnly: false, AllowExec: false},
		},
		AllowTmpfs: true,
	}

	adapter, imageRef := setupContainerdWithProbeImage(t, ctx, sockPath, nsName, nil, mountPolicy)
	t.Cleanup(func() {
		_ = exec.Command("ip", "link", "del", bridgeName).Run()
	})

	netnsDir := filepath.Join(t.TempDir(), "netns")
	ipamDataDir := filepath.Join(t.TempDir(), "ipam")
	nsMgr, err := netns.NewManager(netnsDir)
	if err != nil {
		t.Fatalf("netns.NewManager: %v", err)
	}
	cniChain, err := cni.NewBridgeChain(cni.BridgeConfig{
		BinDir:      cniBinDir,
		NetworkName: netName,
		Bridge:      bridgeName,
		DataDir:     ipamDataDir,
		Ranges: []cni.IPRange{
			{Subnet: subnet.String(), Gateway: "10.204.0.1"},
		},
	})
	if err != nil {
		t.Fatalf("cni.NewBridgeChain: %v", err)
	}
	ipamNetDir := filepath.Join(ipamDataDir, netName)

	t.Run("transient_delete_task_failure_recovers_and_cleans_up", func(t *testing.T) {
		unitID := "probe-del-retry"
		cid := node.ContainerID(unitID, "main")
		outDir, err := os.MkdirTemp(bindRoot, "out-*")
		if err != nil {
			t.Fatalf("MkdirTemp outDir: %v", err)
		}
		injectedErr := errors.New("transient delete task fault")
		wrapped := &transientDeleteTaskRuntime{
			inner:     adapter,
			targetCID: cid,
			failLeft:  2,
			injectErr: injectedErr,
		}

		runner, err := node.NewRunner(node.RunnerConfig{
			Unit: node.UnitSpec{
				ID:           unitID,
				Tenant:       testTenant,
				RuntimeClass: node.DefaultRuntimeClass,
				Containers: []node.UnitContainerSpec{
					{
						Name:  "main",
						Order: 10,
						Image: imageRef,
						Env:   []string{"PROBE_NAME=main", "PROBE_MODE=exit0"},
						Mounts: []node.Mount{
							{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
						},
					},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartNever,
					StopGraceMs:    3000,
					BackoffBaseMs:  200,
					BackoffMaxMs:   1000,
					BackoffResetMs: 5000,
					CNICount:       2,
					ContainerCount: 1,
				},
			},
			Runtime: wrapped,
			Netns:   nsMgr,
			CNI:     cniChain,
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
		st, runErr := runner.Run(ctx)
		if !errors.Is(runErr, injectedErr) {
			t.Fatalf("Runner.Run err = %v, want wrapped injectedErr", runErr)
		}
		if st.Phase != lifecycle.PhaseStopped || st.Failed || !st.ResourcesEmpty() || st.CleanupErrors != 2 {
			t.Fatalf("unexpected state: %+v", st)
		}
		wantEvents := []string{
			"delete-task-fail:" + cid,
			"delete-task-fail:" + cid,
			"delete-task-ok:" + cid,
			"delete-container:" + cid,
		}
		if got := wrapped.snapshotEvents(); !reflect.DeepEqual(got, wantEvents) {
			t.Fatalf("events = %v, want %v", got, wantEvents)
		}
		assertFullHostCleanup(t, adapter, nsName, unitID, []string{"main"}, netnsDir, ipamNetDir)
	})

	t.Run("double_delete_task_not_found_idempotent", func(t *testing.T) {
		unitID := "probe-del-idem"
		cid := node.ContainerID(unitID, "main")
		outDir, err := os.MkdirTemp(bindRoot, "out-*")
		if err != nil {
			t.Fatalf("MkdirTemp outDir: %v", err)
		}
		nsCtx := namespaces.WithNamespace(ctx, nsName)
		t.Cleanup(func() {
			_ = adapter.DeleteTask(context.Background(), cid)
			_ = adapter.DeleteContainer(context.Background(), cid)
		})

		if err := adapter.CreateContainer(ctx, node.ContainerSpec{
			ID:           cid,
			UnitID:       unitID,
			Tenant:       testTenant,
			Name:         "main",
			RuntimeClass: node.DefaultRuntimeClass,
			Image:        imageRef,
			Env:          []string{"PROBE_NAME=main", "PROBE_MODE=exit0"},
			Mounts: []node.Mount{
				{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
			},
		}); err != nil {
			t.Fatalf("CreateContainer: %v", err)
		}
		exitCh, err := adapter.StartTask(ctx, cid)
		if err != nil {
			t.Fatalf("StartTask: %v", err)
		}
		select {
		case res := <-exitCh:
			if res.Err != nil || res.ExitCode != 0 {
				t.Fatalf("unexpected exit result: %+v", res)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for exit: %v", ctx.Err())
		}

		if err := adapter.DeleteTask(ctx, cid); err != nil {
			t.Fatalf("first DeleteTask: %v", err)
		}
		if err := adapter.DeleteTask(ctx, cid); err != nil {
			t.Fatalf("second DeleteTask (task NotFound): %v", err)
		}
		if err := adapter.DeleteContainer(ctx, cid); err != nil {
			t.Fatalf("DeleteContainer: %v", err)
		}
		if err := adapter.DeleteTask(ctx, cid); err != nil {
			t.Fatalf("third DeleteTask (container NotFound): %v", err)
		}
		assertContainerAndSnapshotsAbsent(t, nsCtx, adapter, cid)
	})

	t.Run("reconcile_unit_cleans_only_target_unit_preserving_bystander", func(t *testing.T) {
		nsCtx := namespaces.WithNamespace(ctx, nsName)
		outDir, err := os.MkdirTemp(bindRoot, "out-*")
		if err != nil {
			t.Fatalf("MkdirTemp outDir: %v", err)
		}
		targetUnit := "probe-rec-target"
		bystanderUnit := "probe-rec-other"
		targetByID := node.ContainerID(targetUnit, "app")
		targetByLabel := node.ContainerID(targetUnit, "renamed")
		bystanderID := node.ContainerID(bystanderUnit, "svc")

		t.Cleanup(func() {
			for _, id := range []string{targetByID, targetByLabel, bystanderID} {
				_ = adapter.DeleteTask(context.Background(), id)
				_ = adapter.DeleteContainer(context.Background(), id)
			}
		})

		startServer := func(unitID, name, cid string) <-chan node.ExitResult {
			t.Helper()
			if err := adapter.CreateContainer(ctx, node.ContainerSpec{
				ID:           cid,
				UnitID:       unitID,
				Tenant:       testTenant,
				Name:         name,
				RuntimeClass: node.DefaultRuntimeClass,
				Image:        imageRef,
				Env: []string{
					"PROBE_NAME=" + name,
					"PROBE_MODE=tcp-server",
					"PROBE_ADDR=127.0.0.1:0",
				},
				Mounts: []node.Mount{
					{Source: outDir, Destination: "/out", Type: "bind", Options: []string{"rw"}},
				},
			}); err != nil {
				t.Fatalf("CreateContainer(%s): %v", cid, err)
			}
			ctr, err := adapter.Client().LoadContainer(nsCtx, cid)
			if err != nil {
				t.Fatalf("LoadContainer(%s): %v", cid, err)
			}
			labels, err := ctr.Labels(nsCtx)
			if err != nil {
				t.Fatalf("Labels(%s): %v", cid, err)
			}
			if labels[ctrd.LabelManagedBy] != ctrd.ManagedByValue || labels[ctrd.LabelUnitID] != unitID {
				t.Fatalf("container %s labels = %v, want managed-by=%s unit-id=%s", cid, labels, ctrd.ManagedByValue, unitID)
			}
			ch, err := adapter.StartTask(ctx, cid)
			if err != nil {
				t.Fatalf("StartTask(%s): %v", cid, err)
			}
			return ch
		}

		_ = startServer(targetUnit, "app", targetByID)
		_ = startServer(targetUnit, "renamed", targetByLabel)
		bystanderExit := startServer(bystanderUnit, "svc", bystanderID)

		freshAdapter, err := ctrd.New(ctrd.Config{
			Address:     sockPath,
			Namespace:   nsName,
			Snapshotter: ctrd.DefaultSnapshotter,
		})
		if err != nil {
			t.Fatalf("fresh ctrd.New: %v", err)
		}
		defer func() { _ = freshAdapter.Close() }()

		if err := freshAdapter.ReconcileUnit(ctx, targetUnit, []string{targetByID}); err != nil {
			t.Fatalf("ReconcileUnit(%s): %v", targetUnit, err)
		}

		assertContainerAndSnapshotsAbsent(t, nsCtx, adapter, targetByID)
		assertContainerAndSnapshotsAbsent(t, nsCtx, adapter, targetByLabel)

		bCtr, err := adapter.Client().LoadContainer(nsCtx, bystanderID)
		if err != nil {
			t.Fatalf("bystander container missing after reconciling target unit: %v", err)
		}
		bTask, err := bCtr.Task(nsCtx, nil)
		if err != nil {
			t.Fatalf("bystander task missing after reconciling target unit: %v", err)
		}
		bStatus, err := bTask.Status(nsCtx)
		if err != nil || bStatus.Status != client.Running {
			t.Fatalf("bystander task status = %+v (err=%v), want Running", bStatus, err)
		}
		select {
		case res := <-bystanderExit:
			t.Fatalf("bystander task exited unexpectedly during target ReconcileUnit: %+v", res)
		default:
		}

		if err := adapter.SignalTask(ctx, bystanderID, syscall.SIGTERM); err != nil {
			t.Fatalf("SignalTask bystander: %v", err)
		}
		select {
		case <-bystanderExit:
		case <-ctx.Done():
			t.Fatalf("timed out waiting for bystander shutdown: %v", ctx.Err())
		}
		if err := adapter.DeleteTask(ctx, bystanderID); err != nil {
			t.Fatalf("DeleteTask bystander: %v", err)
		}
		if err := adapter.DeleteContainer(ctx, bystanderID); err != nil {
			t.Fatalf("DeleteContainer bystander: %v", err)
		}
		assertContainerAndSnapshotsAbsent(t, nsCtx, adapter, bystanderID)
	})
}
