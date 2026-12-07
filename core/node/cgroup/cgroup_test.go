package cgroup_test

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/cgroup"
)

const cgroup2SuperMagic = int64(0x63677270)

type remappedProbe struct {
	base node.CgroupProbe
	root string
}

func (p remappedProbe) rewrite(path string) string {
	if path == node.DefaultCgroupMount {
		return p.root
	}
	rel := strings.TrimPrefix(path, node.DefaultCgroupMount+"/")
	return filepath.Join(p.root, rel)
}

func (p remappedProbe) StatfsMagic(path string) (int64, error) {
	return p.base.StatfsMagic(p.rewrite(path))
}

func (p remappedProbe) ReadControllers(path string) ([]byte, error) {
	return p.base.ReadControllers(p.rewrite(path))
}

func TestOSProbeTempDirAndMissingPaths(t *testing.T) {
	probe := cgroup.OSProbe()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")

	if _, err := probe.StatfsMagic(missing); err == nil {
		t.Fatalf("StatfsMagic(%s) succeeded, want error", missing)
	}
	if _, err := probe.ReadControllers(missing); err == nil {
		t.Fatalf("ReadControllers(%s) succeeded, want error", missing)
	}
	if err := node.CheckCgroupV2(remappedProbe{base: probe, root: missing}); !errors.Is(err, node.ErrCgroupV2Required) {
		t.Fatalf("CheckCgroupV2(missing) = %v, want wrapping ErrCgroupV2Required", err)
	}

	if runtime.GOOS != "linux" {
		return
	}

	magic, err := probe.StatfsMagic(dir)
	if err != nil {
		t.Fatalf("StatfsMagic(%s) failed: %v", dir, err)
	}
	if magic == cgroup2SuperMagic {
		t.Fatalf("StatfsMagic(%s) = 0x%x, unexpectedly matched cgroup2 magic", dir, uint64(magic))
	}
	if err := node.CheckCgroupV2(remappedProbe{base: probe, root: dir}); !errors.Is(err, node.ErrCgroupV2Required) {
		t.Fatalf("CheckCgroupV2(tempdir) = %v, want wrapping ErrCgroupV2Required", err)
	}
}
