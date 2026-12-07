//go:build !linux

package cgroup

import (
	"errors"

	"github.com/Kaikei-e/Nayutar/core/node"
)

var errUnsupportedPlatform = errors.New("unsupported platform")

type unsupportedProbe struct{}

// OSProbe returns a CgroupProbe that always reports an unsupported platform on non-Linux hosts.
func OSProbe() node.CgroupProbe {
	return unsupportedProbe{}
}

func (unsupportedProbe) StatfsMagic(string) (int64, error) {
	return 0, errUnsupportedPlatform
}

func (unsupportedProbe) ReadControllers(string) ([]byte, error) {
	return nil, errUnsupportedPlatform
}
