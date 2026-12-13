package node_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/node"
)

func TestEvaluateMountsNormalization(t *testing.T) {
	t.Run("bind_defaults_and_relaxation", func(t *testing.T) {
		policy := &node.MountPolicy{
			AllowedHostPaths: map[string]node.AllowedHostPath{
				"ro-root": {
					PathPrefix: "/srv/tenants/alpha",
					Tenant:     "alpha",
					ReadOnly:   true,
					AllowExec:  false,
				},
				"rw-sub": {
					PathPrefix: "/srv/tenants/alpha/rw",
					Tenant:     "alpha",
					ReadOnly:   false,
					AllowExec:  false,
				},
				"exec-sub": {
					PathPrefix: "/srv/tenants/alpha/bin",
					Tenant:     "alpha",
					ReadOnly:   true,
					AllowExec:  true,
				},
			},
			AllowTmpfs:            true,
			DefaultTmpfsSizeBytes: node.DefaultTmpfsSizeBytes,
			MaxTmpfsSizeBytes:     node.DefaultMaxTmpfsBytes,
		}

		// Default bind options synthesize bind,rprivate,nosuid,nodev,noexec,ro.
		got, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "/srv/tenants/alpha/data", Destination: "/data", Type: "bind"},
		})
		if err != nil {
			t.Fatalf("EvaluateMounts bind default: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("len = %d, want 1", len(got))
		}
		wantOpts := []string{"bind", "rprivate", "nosuid", "nodev", "noexec", "ro"}
		if !reflect.DeepEqual(got[0].Mount.Options, wantOpts) {
			t.Fatalf("options = %v, want %v", got[0].Mount.Options, wantOpts)
		}
		if got[0].AllowedRoot != "/srv/tenants/alpha" {
			t.Fatalf("AllowedRoot = %q, want /srv/tenants/alpha", got[0].AllowedRoot)
		}

		// Longest prefix match selects rw-sub and allows rw while keeping noexec/nosuid/nodev.
		gotRW, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "/srv/tenants/alpha/rw/work", Destination: "/work", Type: "bind", Options: []string{"rw"}},
		})
		if err != nil {
			t.Fatalf("EvaluateMounts bind rw: %v", err)
		}
		wantRW := []string{"bind", "rprivate", "nosuid", "nodev", "noexec", "rw"}
		if !reflect.DeepEqual(gotRW[0].Mount.Options, wantRW) {
			t.Fatalf("rw options = %v, want %v", gotRW[0].Mount.Options, wantRW)
		}
		if gotRW[0].AllowedRoot != "/srv/tenants/alpha/rw" {
			t.Fatalf("AllowedRoot = %q, want /srv/tenants/alpha/rw", gotRW[0].AllowedRoot)
		}

		// ReadOnly=true rejects rw.
		_, err = node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "/srv/tenants/alpha/data", Destination: "/data", Type: "bind", Options: []string{"rw"}},
		})
		if !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("rw on readOnly=true err = %v, want ErrMountPolicyDenied", err)
		}

		// AllowExec=true permits exec; AllowExec=false rejects exec.
		gotExec, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "/srv/tenants/alpha/bin/tools", Destination: "/tools", Type: "bind", Options: []string{"exec"}},
		})
		if err != nil {
			t.Fatalf("EvaluateMounts bind exec: %v", err)
		}
		wantExec := []string{"bind", "rprivate", "nosuid", "nodev", "exec", "ro"}
		if !reflect.DeepEqual(gotExec[0].Mount.Options, wantExec) {
			t.Fatalf("exec options = %v, want %v", gotExec[0].Mount.Options, wantExec)
		}
		_, err = node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "/srv/tenants/alpha/data", Destination: "/data", Type: "bind", Options: []string{"exec"}},
		})
		if !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("exec on allowExec=false err = %v, want ErrMountPolicyDenied", err)
		}

		// Path-boundary check: /srv/a must not match /srv/ab.
		pBoundary := &node.MountPolicy{
			AllowedHostPaths: map[string]node.AllowedHostPath{
				"a": {PathPrefix: "/srv/a", Tenant: "alpha", ReadOnly: true},
			},
			AllowTmpfs: true,
		}
		if _, err := node.EvaluateMounts(pBoundary, "alpha", []node.Mount{
			{Source: "/srv/ab", Destination: "/data", Type: "bind"},
		}); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("/srv/ab against /srv/a err = %v, want ErrMountPolicyDenied", err)
		}

		// Empty tenant or cross-tenant bind is denied.
		for _, tc := range []struct {
			name   string
			tenant string
		}{
			{"empty_tenant", ""},
			{"other_tenant", "beta"},
		} {
			if _, err := node.EvaluateMounts(policy, tc.tenant, []node.Mount{
				{Source: "/srv/tenants/alpha/data", Destination: "/data", Type: "bind"},
			}); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("%s err = %v, want ErrMountPolicyDenied", tc.name, err)
			}
		}

		// Nil policy denies all host binds.
		if _, err := node.EvaluateMounts(nil, "alpha", []node.Mount{
			{Source: "/srv/tenants/alpha/data", Destination: "/data", Type: "bind"},
		}); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("nil policy bind err = %v, want ErrMountPolicyDenied", err)
		}
	})

	t.Run("tmpfs_defaults_caps_and_disable", func(t *testing.T) {
		// Nil policy allows tmpfs with defaults: nosuid,nodev,noexec,rw,size=67108864,mode=0755.
		got, err := node.EvaluateMounts(nil, "", []node.Mount{
			{Source: "tmpfs", Destination: "/scratch", Type: "tmpfs"},
		})
		if err != nil {
			t.Fatalf("EvaluateMounts tmpfs default: %v", err)
		}
		wantOpts := []string{"nosuid", "nodev", "noexec", "rw", "size=67108864", "mode=0755"}
		if !reflect.DeepEqual(got[0].Mount.Options, wantOpts) {
			t.Fatalf("tmpfs options = %v, want %v", got[0].Mount.Options, wantOpts)
		}

		// AllowTmpfs=false denies all tmpfs.
		disabled := &node.MountPolicy{AllowTmpfs: false}
		if _, err := node.EvaluateMounts(disabled, "alpha", []node.Mount{
			{Source: "tmpfs", Destination: "/scratch", Type: "tmpfs"},
		}); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("AllowTmpfs=false err = %v, want ErrMountPolicyDenied", err)
		}

		// Explicit ro, size, mode and allowTmpfsExec.
		execPolicy := &node.MountPolicy{
			AllowTmpfs:            true,
			AllowTmpfsExec:        true,
			DefaultTmpfsSizeBytes: 16 << 20,
			MaxTmpfsSizeBytes:     64 << 20,
		}
		gotCustom, err := node.EvaluateMounts(execPolicy, "alpha", []node.Mount{
			{
				Source:      "tmpfs",
				Destination: "/cache",
				Type:        "tmpfs",
				Options:     []string{"ro", "exec", "size=33554432", "mode=0700"},
			},
		})
		if err != nil {
			t.Fatalf("EvaluateMounts tmpfs custom: %v", err)
		}
		wantCustom := []string{"nosuid", "nodev", "exec", "ro", "size=33554432", "mode=0700"}
		if !reflect.DeepEqual(gotCustom[0].Mount.Options, wantCustom) {
			t.Fatalf("custom tmpfs options = %v, want %v", gotCustom[0].Mount.Options, wantCustom)
		}

		// AllowTmpfsExec=false denies tmpfs exec.
		if _, err := node.EvaluateMounts(nil, "alpha", []node.Mount{
			{Source: "tmpfs", Destination: "/cache", Type: "tmpfs", Options: []string{"exec"}},
		}); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("tmpfs exec with AllowTmpfsExec=false err = %v, want ErrMountPolicyDenied", err)
		}

		// Single tmpfs exceeding maxTmpfsSizeBytes is denied.
		if _, err := node.EvaluateMounts(nil, "alpha", []node.Mount{
			{Source: "tmpfs", Destination: "/big", Type: "tmpfs", Options: []string{"size=268435457"}},
		}); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("single tmpfs over cap err = %v, want ErrMountPolicyDenied", err)
		}

		// Aggregate container tmpfs exceeding maxTmpfsSizeBytes is denied (5 x 64 MiB = 320 MiB > 256 MiB).
		fiveTmpfs := []node.Mount{
			{Source: "tmpfs", Destination: "/t1", Type: "tmpfs"},
			{Source: "tmpfs", Destination: "/t2", Type: "tmpfs"},
			{Source: "tmpfs", Destination: "/t3", Type: "tmpfs"},
			{Source: "tmpfs", Destination: "/t4", Type: "tmpfs"},
			{Source: "tmpfs", Destination: "/t5", Type: "tmpfs"},
		}
		if _, err := node.EvaluateMounts(nil, "alpha", fiveTmpfs); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("aggregate tmpfs over cap err = %v, want ErrMountPolicyDenied", err)
		}
		// Exactly 4 x 64 MiB = 256 MiB is allowed.
		if _, err := node.EvaluateMounts(nil, "alpha", fiveTmpfs[:4]); err != nil {
			t.Fatalf("4 x 64 MiB tmpfs at cap failed: %v", err)
		}
	})

	t.Run("forbidden_types_options_sources_and_destination_overlaps", func(t *testing.T) {
		policy := &node.MountPolicy{
			AllowedHostPaths: map[string]node.AllowedHostPath{
				"root": {PathPrefix: "/srv/alpha", Tenant: "alpha", ReadOnly: false, AllowExec: true},
			},
			AllowTmpfs: true,
		}

		badTypes := []string{"", "proc", "sysfs", "devtmpfs", "cgroup", "cgroup2", "overlay", "bpf", "nfs", "fuse", "none"}
		for _, typ := range badTypes {
			if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
				{Source: "/srv/alpha/d", Destination: "/d", Type: typ},
			}); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("type %q err = %v, want ErrMountPolicyDenied", typ, err)
			}
		}

		forbiddenOpts := []string{
			"suid", "dev", "rbind", "bind", "shared", "rshared", "slave", "rslave",
			"unbindable", "runbindable", "private", "rprivate", "remount", "move", "unknown",
		}
		for _, opt := range forbiddenOpts {
			if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
				{Source: "/srv/alpha/d", Destination: "/d", Type: "bind", Options: []string{opt}},
			}); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("bind option %q err = %v, want ErrMountPolicyDenied", opt, err)
			}
			if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
				{Source: "tmpfs", Destination: "/d", Type: "tmpfs", Options: []string{opt}},
			}); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("tmpfs option %q err = %v, want ErrMountPolicyDenied", opt, err)
			}
		}

		// Exclusive option pairs and duplicate/malformed tmpfs size/mode options.
		badOptSets := [][]string{
			{"ro", "rw"},
			{"noexec", "exec"},
			{"ro", "ro"},
		}
		for _, opts := range badOptSets {
			if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
				{Source: "/srv/alpha/d", Destination: "/d", Type: "bind", Options: opts},
			}); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("bind opts %v err = %v, want ErrMountPolicyDenied", opts, err)
			}
		}

		badTmpfsOptSets := [][]string{
			{"size=01048576"},
			{"size=+1048576"},
			{"size=1048575"},
			{"size=68719476737"},
			{"size=1048576", "size=2097152"},
			{"mode=04755"},
			{"mode=02755"},
			{"mode=01777"},
			{"mode=755"},
			{"mode=0755", "mode=0700"},
			{"ro", "rw"},
			{"noexec", "exec"},
		}
		for _, opts := range badTmpfsOptSets {
			if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
				{Source: "tmpfs", Destination: "/d", Type: "tmpfs", Options: opts},
			}); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("tmpfs opts %v err = %v, want ErrMountPolicyDenied", opts, err)
			}
		}

		// Non-"tmpfs" source for tmpfs mount is rejected.
		if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "/srv/alpha/d", Destination: "/d", Type: "tmpfs"},
		}); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("tmpfs non-tmpfs source err = %v, want ErrMountPolicyDenied", err)
		}

		// Forbidden container destinations: /, /proc, /proc/x, /sys, /sys/x, /dev, /dev/x, NUL, relative, unclean.
		badDests := []string{"/", "/proc", "/proc/sys", "/sys", "/sys/fs", "/dev", "/dev/shm", "rel", "/a/../b", "/a\x00b", "/" + strings.Repeat("a", 4096)}
		for _, d := range badDests {
			if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
				{Source: "tmpfs", Destination: d, Type: "tmpfs"},
			}); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("dest %q err = %v, want ErrMountPolicyDenied", d, err)
			}
		}

		// Prefix overlap between two mounts (both parent->child and child->parent).
		overlapPairs := [][2]string{
			{"/data", "/data"},
			{"/data", "/data/sub"},
			{"/data/sub", "/data"},
		}
		for _, pair := range overlapPairs {
			if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
				{Source: "tmpfs", Destination: pair[0], Type: "tmpfs"},
				{Source: "tmpfs", Destination: pair[1], Type: "tmpfs"},
			}); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("overlapping mounts %v err = %v, want ErrMountPolicyDenied", pair, err)
			}
		}

		// Sibling prefix /data and /data2 do NOT overlap.
		if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "tmpfs", Destination: "/data", Type: "tmpfs"},
			{Source: "tmpfs", Destination: "/data2", Type: "tmpfs"},
		}); err != nil {
			t.Fatalf("disjoint sibling mounts /data and /data2 failed: %v", err)
		}

		// Prefix overlap with projected mounts (exact, parent, child).
		for _, proj := range []string{"/data", "/data/secret", "/"} {
			if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
				{Source: "tmpfs", Destination: "/data", Type: "tmpfs"},
			}, proj); !errors.Is(err, node.ErrMountPolicyDenied) {
				t.Fatalf("overlap with projected mount %q err = %v, want ErrMountPolicyDenied", proj, err)
			}
		}
		if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "tmpfs", Destination: "/data/sub", Type: "tmpfs"},
		}, "/data"); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("child mount under projected mount /data err = %v, want ErrMountPolicyDenied", err)
		}
		// Disjoint projected mount passes.
		if _, err := node.EvaluateMounts(policy, "alpha", []node.Mount{
			{Source: "tmpfs", Destination: "/data", Type: "tmpfs"},
		}, "/data2", "/var/run/secrets"); err != nil {
			t.Fatalf("disjoint projected mounts failed: %v", err)
		}
	})
}
