package node

import (
	"bytes"
	"errors"
	"fmt"
	"path"
)

// ErrCgroupV2Required reports that the host does not expose a unified cgroup v2 hierarchy.
var ErrCgroupV2Required = errors.New("node: cgroup v2 unified hierarchy required")

const (
	// DefaultCgroupMount is the standard Linux unified cgroup v2 mount point.
	DefaultCgroupMount = "/sys/fs/cgroup"
	cgroup2SuperMagic  = int64(0x63677270)
)

// CgroupProbe abstracts the OS calls required to verify a cgroup v2 unified hierarchy.
type CgroupProbe interface {
	StatfsMagic(path string) (int64, error)
	ReadControllers(path string) ([]byte, error)
}

// CheckCgroupV2 verifies that DefaultCgroupMount is mounted as cgroup2 and exposes non-empty controllers.
func CheckCgroupV2(probe CgroupProbe) error {
	if probe == nil {
		return fmt.Errorf("%w: nil probe", ErrCgroupV2Required)
	}
	magic, err := probe.StatfsMagic(DefaultCgroupMount)
	if err != nil {
		return fmt.Errorf("%w: statfs %s: %w", ErrCgroupV2Required, DefaultCgroupMount, err)
	}
	if magic != cgroup2SuperMagic {
		return fmt.Errorf("%w: %s has filesystem magic 0x%x, want cgroup2 (0x%x)", ErrCgroupV2Required, DefaultCgroupMount, uint64(magic), uint64(cgroup2SuperMagic))
	}
	controllersPath := path.Join(DefaultCgroupMount, "cgroup.controllers")
	data, err := probe.ReadControllers(controllersPath)
	if err != nil {
		return fmt.Errorf("%w: read %s: %w", ErrCgroupV2Required, controllersPath, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return fmt.Errorf("%w: %s is empty", ErrCgroupV2Required, controllersPath)
	}
	return nil
}
