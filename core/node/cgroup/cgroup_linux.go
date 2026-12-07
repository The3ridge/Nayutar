//go:build linux

package cgroup

import (
	"golang.org/x/sys/unix"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

type osProbe struct {
	disk sim.Disk
}

// OSProbe returns a CgroupProbe backed by Linux statfs and the host filesystem.
func OSProbe() node.CgroupProbe {
	return osProbe{disk: sim.OSDisk()}
}

func (osProbe) StatfsMagic(path string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}
	return int64(st.Type), nil
}

func (p osProbe) ReadControllers(path string) ([]byte, error) {
	return p.disk.ReadFile(path)
}
