// Package node implements the direct containerd node unit runner, LKAL v0.3
// configuration schema, and simulation interfaces isolating external effects.
package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"syscall"

	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	// DefaultRuntimeClass is the default unit runtimeClass name.
	DefaultRuntimeClass = "runc"
	// DefaultRuntimeShim is the default containerd Shim v2 runtime mapped to DefaultRuntimeClass.
	DefaultRuntimeShim = "io.containerd.runc.v2"
	// MaxContainers is the maximum number of peer containers in one unit.
	MaxContainers = lifecycle.MaxContainers
)

var (
	// ErrUnknownRuntimeClass reports that a unit's runtimeClass is not in the node allowlist.
	ErrUnknownRuntimeClass = errors.New("node: unknown runtimeClass")
	// ErrCDIDeviceUnresolved reports that a requested CDI device could not be resolved.
	ErrCDIDeviceUnresolved = errors.New("node: cdi device unresolved")
	// ErrTaskNotDeleted reports that cleanup deletion of a partially started task failed and the task may remain live.
	ErrTaskNotDeleted = errors.New("node: task not deleted")
	// ErrMountPolicyDenied reports that a container mount or mountPolicy violates node mount restrictions.
	ErrMountPolicyDenied = errors.New("node: mount policy denied")
	// ErrMountSourceEscape reports that a host bind mount source escaped its allowed root or resolved to a disallowed file type.
	ErrMountSourceEscape = errors.New("node: mount source escape")
)

// HostPathVerifier verifies that sourcePath resides beneath allowedRoot without
// traversing symlinks, magic links, mount boundaries, or special files.
type HostPathVerifier interface {
	VerifyHostPath(allowedRoot, sourcePath string) (string, error)
}

// ResolveRuntime looks up runtimeClass in allowlist without any implicit fallback.
func ResolveRuntime(allowlist map[string]string, runtimeClass string) (string, error) {
	if runtimeClass == "" {
		return "", fmt.Errorf("%w: %q", ErrUnknownRuntimeClass, runtimeClass)
	}
	shim, ok := allowlist[runtimeClass]
	if !ok || shim == "" {
		return "", fmt.Errorf("%w: %q", ErrUnknownRuntimeClass, runtimeClass)
	}
	return shim, nil
}

// ContainerID derives a deterministic, collision-resistant containerd identifier
// (at most 54 bytes, valid containerd grammar) from unitID and containerName.
func ContainerID(unitID, containerName string) string {
	sum := sha256.Sum256([]byte(unitID + "\x00" + containerName))
	suffix := hex.EncodeToString(sum[:8])
	uSlug := containerIDSlug(unitID, 20)
	cSlug := containerIDSlug(containerName, 16)
	switch {
	case uSlug != "" && cSlug != "":
		return uSlug + "-" + cSlug + "-" + suffix
	case uSlug != "":
		return uSlug + "-" + suffix
	case cSlug != "":
		return cSlug + "-" + suffix
	default:
		return "c-" + suffix
	}
}

func containerIDSlug(s string, maxLen int) string {
	buf := make([]byte, 0, min(len(s), maxLen))
	pendingDash := false
	for i := range len(s) {
		b := s[i]
		if isASCIIAlphaNum(b) {
			if pendingDash && len(buf) > 0 {
				buf = append(buf, '-')
			}
			pendingDash = false
			buf = append(buf, b)
		} else {
			pendingDash = true
		}
	}
	if len(buf) > maxLen {
		buf = buf[:maxLen]
	}
	for len(buf) > 0 && buf[len(buf)-1] == '-' {
		buf = buf[:len(buf)-1]
	}
	return string(buf)
}

func isASCIILetter(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

func isASCIIAlphaNum(b byte) bool {
	return isASCIILetter(b) || ('0' <= b && b <= '9')
}

// Clock is the time source used by Runner.
type Clock = sim.Clock

// RealClock returns a Clock backed by the Go standard time package.
func RealClock() Clock {
	return sim.RealClock()
}

// Mount describes a container filesystem mount.
type Mount struct {
	Source      string
	Destination string
	Type        string
	Options     []string
}

// ContainerSpec describes a single OCI container to create in Runtime.
type ContainerSpec struct {
	ID           string
	UnitID       string
	Tenant       string
	Name         string
	RuntimeClass string
	Image        string
	Command      []string
	Args         []string
	Env          []string
	Mounts       []Mount
	NetnsPath    string
	WorkingDir   string
	CDIDevices   []string
}

// ExitResult reports a container task's exit code and any wait transport error.
type ExitResult struct {
	ExitCode uint32
	Err      error
}

// Runtime abstracts containerd image, container, and task operations.
type Runtime interface {
	EnsureImage(ctx context.Context, image string) error
	CreateContainer(ctx context.Context, spec ContainerSpec) error
	StartTask(ctx context.Context, containerID string) (<-chan ExitResult, error)
	SignalTask(ctx context.Context, containerID string, sig syscall.Signal) error
	DeleteTask(ctx context.Context, containerID string) error
	DeleteContainer(ctx context.Context, containerID string) error
}

// NetnsManager creates and removes Linux network namespaces.
type NetnsManager interface {
	Create(ctx context.Context, name string) (string, error)
	Remove(ctx context.Context, name string) error
}

// CNIRunner executes one CNI plugin chain step in ADD or DEL mode.
type CNIRunner interface {
	Count() int
	Add(ctx context.Context, step int, containerID, netnsPath string, prevResult []byte) ([]byte, error)
	Del(ctx context.Context, step int, containerID, netnsPath string, prevResult []byte) error
}
