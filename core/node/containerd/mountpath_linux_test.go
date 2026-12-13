//go:build linux

package containerd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/containerd/containerd/v2/client"
	"golang.org/x/sys/unix"
)

func TestOpenat2HostPathVerifier(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(TempDir): %v", err)
	}

	allowedDir := filepath.Join(base, "allowed")
	outsideDir := filepath.Join(base, "outside")
	if err := os.MkdirAll(filepath.Join(allowedDir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir allowed/sub: %v", err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	regFile := filepath.Join(allowedDir, "sub", "data.txt")
	if err := os.WriteFile(regFile, []byte("ok"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("nope"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	// Symlink inside allowed root pointing outside.
	escapeLink := filepath.Join(allowedDir, "escape")
	if err := os.Symlink(outsideDir, escapeLink); err != nil {
		t.Fatalf("symlink escape: %v", err)
	}
	// Symlink inside allowed root pointing to another file inside allowed root.
	internalLink := filepath.Join(allowedDir, "internal-link")
	if err := os.Symlink(regFile, internalLink); err != nil {
		t.Fatalf("symlink internal: %v", err)
	}
	// Intermediate symlink directory.
	midLink := filepath.Join(allowedDir, "mid")
	if err := os.Symlink(filepath.Join(allowedDir, "sub"), midLink); err != nil {
		t.Fatalf("symlink mid: %v", err)
	}
	// FIFO inside allowed root.
	fifoPath := filepath.Join(allowedDir, "pipe")
	if err := unix.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	// Unix domain socket inside allowed root.
	sockPath := filepath.Join(allowedDir, "agent.sock")
	sfd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("unix socket: %v", err)
	}
	if err := unix.Bind(sfd, &unix.SockaddrUnix{Name: sockPath}); err != nil {
		_ = unix.Close(sfd)
		t.Fatalf("unix bind %s: %v", sockPath, err)
	}
	_ = unix.Close(sfd)

	policy := &node.MountPolicy{
		AllowedHostPaths: map[string]node.AllowedHostPath{
			"alpha-root": {
				PathPrefix: allowedDir,
				Tenant:     "alpha",
				ReadOnly:   true,
			},
		},
		AllowTmpfs: true,
	}

	a, err := NewWithClient((*client.Client)(nil), Config{MountPolicy: policy})
	if err != nil {
		t.Fatalf("NewWithClient with real openat2 verifier: %v", err)
	}
	t.Cleanup(func() {
		_ = a.Close()
	})

	// Capture opened rootFD so we can prove Adapter.Close() closes it.
	ov, ok := a.cfg.HostPathVerifier.(*openat2HostPathVerifier)
	if !ok {
		t.Fatalf("default verifier type = %T, want *openat2HostPathVerifier", a.cfg.HostPathVerifier)
	}
	rootFD := ov.roots[allowedDir]

	t.Run("allowed_root_subdir_and_regular_file_pass", func(t *testing.T) {
		for _, target := range []string{allowedDir, filepath.Join(allowedDir, "sub"), regFile} {
			got, err := a.cfg.HostPathVerifier.VerifyHostPath(allowedDir, target)
			if err != nil {
				t.Fatalf("VerifyHostPath(%q, %q) failed: %v", allowedDir, target, err)
			}
			if got != target {
				t.Fatalf("VerifyHostPath = %q, want %q", got, target)
			}
		}

		called := false
		a.createContainerFn = func(_ context.Context, _ node.ContainerSpec, _ string) error {
			called = true
			return nil
		}
		if err := a.CreateContainer(context.Background(), node.ContainerSpec{
			ID:           "c-linux-ok",
			UnitID:       "u1",
			Tenant:       "alpha",
			Name:         "app",
			RuntimeClass: node.DefaultRuntimeClass,
			Image:        "oci.local/app:v1",
			Mounts:       []node.Mount{{Source: regFile, Destination: "/data/file.txt", Type: "bind"}},
		}); err != nil {
			t.Fatalf("CreateContainer with valid host file failed: %v", err)
		}
		if !called {
			t.Fatal("expected createContainerFn to run for valid host file")
		}
	})

	t.Run("symlinks_dotdot_missing_fifo_and_socket_rejected", func(t *testing.T) {
		badPaths := []struct {
			name string
			path string
		}{
			{"leaf_symlink_outside", escapeLink},
			{"intermediate_symlink_outside", filepath.Join(escapeLink, "secret.txt")},
			{"leaf_symlink_inside", internalLink},
			{"intermediate_symlink_inside", filepath.Join(midLink, "data.txt")},
			{"dotdot_traversal", allowedDir + "/sub/../../outside/secret.txt"},
			{"missing_path", filepath.Join(allowedDir, "does-not-exist")},
			{"fifo", fifoPath},
			{"unix_socket", sockPath},
		}
		for _, tc := range badPaths {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := a.cfg.HostPathVerifier.VerifyHostPath(allowedDir, tc.path); !errors.Is(err, node.ErrMountSourceEscape) {
					t.Fatalf("VerifyHostPath(%q) err = %v, want ErrMountSourceEscape", tc.path, err)
				}
				called := false
				a.createContainerFn = func(_ context.Context, _ node.ContainerSpec, _ string) error {
					called = true
					return nil
				}
				wantErr := node.ErrMountSourceEscape
				if tc.name == "dotdot_traversal" {
					wantErr = node.ErrMountPolicyDenied
				}
				err := a.CreateContainer(context.Background(), node.ContainerSpec{
					ID:           "c-linux-bad-" + tc.name,
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: tc.path, Destination: "/data", Type: "bind"}},
				})
				if !errors.Is(err, wantErr) {
					t.Fatalf("CreateContainer(%q) err = %v, want %v", tc.path, err, wantErr)
				}
				if called {
					t.Fatalf("createContainerFn ran for rejected path %q", tc.path)
				}
			})
		}
	})

	t.Run("symlink_pathPrefix_rejected_at_NewWithClient", func(t *testing.T) {
		rootLink := filepath.Join(base, "root-link")
		if err := os.Symlink(allowedDir, rootLink); err != nil {
			t.Fatalf("symlink rootLink: %v", err)
		}
		_, err := NewWithClient((*client.Client)(nil), Config{
			MountPolicy: &node.MountPolicy{
				AllowedHostPaths: map[string]node.AllowedHostPath{
					"sym": {PathPrefix: rootLink, Tenant: "alpha", ReadOnly: true},
				},
			},
		})
		if !errors.Is(err, node.ErrMountSourceEscape) {
			t.Fatalf("NewWithClient with symlink pathPrefix err = %v, want ErrMountSourceEscape", err)
		}
	})

	t.Run("adapter_close_releases_rootFD_and_subsequent_verify_fails_closed", func(t *testing.T) {
		if err := a.Close(); err != nil {
			t.Fatalf("Adapter.Close: %v", err)
		}
		var st unix.Stat_t
		if err := unix.Fstat(rootFD, &st); !errors.Is(err, unix.EBADF) {
			t.Fatalf("fstat(rootFD=%d) after Close err = %v, want EBADF", rootFD, err)
		}
		if _, err := a.cfg.HostPathVerifier.VerifyHostPath(allowedDir, regFile); !errors.Is(err, node.ErrMountSourceEscape) {
			t.Fatalf("VerifyHostPath after Close err = %v, want ErrMountSourceEscape", err)
		}
	})
}

func countOpenFDsForPath(t *testing.T, targetPath string) int {
	t.Helper()
	var targetStat unix.Stat_t
	if err := unix.Stat(targetPath, &targetStat); err != nil {
		t.Fatalf("stat %q: %v", targetPath, err)
	}
	probeFD, err := unix.Open(targetPath, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("probe open %q: %v", targetPath, err)
	}
	_ = unix.Close(probeFD)

	hi := probeFD + 64
	count := 0
	for fd := 3; fd <= hi; fd++ {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			continue
		}
		if st.Dev == targetStat.Dev && st.Ino == targetStat.Ino {
			count++
		}
	}
	return count
}

func TestOpenat2HostPathVerifierDirectDuplicateAliasAndFDCleanup(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(TempDir): %v", err)
	}
	dirA := filepath.Join(base, "dir-a")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatalf("mkdir dir-a: %v", err)
	}
	regFile := filepath.Join(base, "not-a-dir.txt")
	if err := os.WriteFile(regFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("write regFile: %v", err)
	}

	if got := countOpenFDsForPath(t, dirA); got != 0 {
		t.Fatalf("precondition: open FDs for %q = %d, want 0", dirA, got)
	}

	t.Run("duplicate_pathPrefix_across_tenants_rejected_and_closes_fds", func(t *testing.T) {
		_, closer, err := newDefaultHostPathVerifier(&node.MountPolicy{
			AllowedHostPaths: map[string]node.AllowedHostPath{
				"a-alpha": {PathPrefix: dirA, Tenant: "alpha", ReadOnly: true},
				"b-beta":  {PathPrefix: dirA, Tenant: "beta", ReadOnly: true},
			},
		})
		if closer != nil {
			_ = closer.Close()
		}
		if !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("newDefaultHostPathVerifier duplicate pathPrefix err = %v, want ErrMountPolicyDenied", err)
		}
		if got := countOpenFDsForPath(t, dirA); got != 0 {
			t.Fatalf("open FDs for %q after duplicate pathPrefix failure = %d, want 0", dirA, got)
		}
	})

	t.Run("distinct_path_aliases_same_dev_ino_across_tenants_rejected_and_closes_fds", func(t *testing.T) {
		_, closer, err := newDefaultHostPathVerifier(&node.MountPolicy{
			AllowedHostPaths: map[string]node.AllowedHostPath{
				"a-alpha": {PathPrefix: dirA, Tenant: "alpha", ReadOnly: true},
				"b-beta":  {PathPrefix: dirA + "/.", Tenant: "beta", ReadOnly: true},
			},
		})
		if closer != nil {
			_ = closer.Close()
		}
		if !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("newDefaultHostPathVerifier cross-tenant dev/ino alias err = %v, want ErrMountPolicyDenied", err)
		}
		if got := countOpenFDsForPath(t, dirA); got != 0 {
			t.Fatalf("open FDs for %q after cross-tenant alias failure = %d, want 0", dirA, got)
		}
	})

	t.Run("later_root_open_failure_closes_earlier_opened_fds", func(t *testing.T) {
		cases := []struct {
			name    string
			badPath string
		}{
			{"missing_later_root", filepath.Join(base, "missing")},
			{"non_directory_later_root", regFile},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, closer, err := newDefaultHostPathVerifier(&node.MountPolicy{
					AllowedHostPaths: map[string]node.AllowedHostPath{
						"a-good": {PathPrefix: dirA, Tenant: "alpha", ReadOnly: true},
						"b-bad":  {PathPrefix: tc.badPath, Tenant: "beta", ReadOnly: true},
					},
				})
				if closer != nil {
					_ = closer.Close()
				}
				if !errors.Is(err, node.ErrMountSourceEscape) {
					t.Fatalf("newDefaultHostPathVerifier(%s) err = %v, want ErrMountSourceEscape", tc.name, err)
				}
				if got := countOpenFDsForPath(t, dirA); got != 0 {
					t.Fatalf("open FDs for %q after %s = %d, want 0", dirA, tc.name, got)
				}
			})
		}
	})
}
