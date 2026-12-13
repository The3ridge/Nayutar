//go:build !linux

package containerd

import (
	"fmt"
	"io"

	"github.com/Kaikei-e/Nayutar/core/node"
)

type failClosedHostPathVerifier struct{}

func newDefaultHostPathVerifier(_ *node.MountPolicy) (node.HostPathVerifier, io.Closer, error) {
	v := failClosedHostPathVerifier{}
	return v, v, nil
}

func (failClosedHostPathVerifier) VerifyHostPath(_, sourcePath string) (string, error) {
	return "", fmt.Errorf("%w: host bind mount %q requires Linux openat2 verifier", node.ErrMountSourceEscape, sourcePath)
}

func (failClosedHostPathVerifier) Close() error {
	return nil
}
