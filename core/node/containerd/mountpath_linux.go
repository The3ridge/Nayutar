//go:build linux

package containerd

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Kaikei-e/Nayutar/core/node"
	"golang.org/x/sys/unix"
)

type devIno struct {
	dev uint64
	ino uint64
}

type openat2HostPathVerifier struct {
	mu     sync.RWMutex
	closed bool
	roots  map[string]int
}

func newDefaultHostPathVerifier(policy *node.MountPolicy) (node.HostPathVerifier, io.Closer, error) {
	v := &openat2HostPathVerifier{
		roots: make(map[string]int),
	}
	if policy == nil || len(policy.AllowedHostPaths) == 0 {
		return v, v, nil
	}

	keys := slices.Sorted(maps.Keys(policy.AllowedHostPaths))
	seenDevIno := make(map[devIno]string, len(keys))
	closeOpened := func() {
		for _, fd := range v.roots {
			_ = unix.Close(fd)
		}
		clear(v.roots)
	}

	for _, k := range keys {
		entry := policy.AllowedHostPaths[k]
		if _, dup := v.roots[entry.PathPrefix]; dup {
			closeOpened()
			return nil, nil, fmt.Errorf("%w: duplicate allowed host path %q", node.ErrMountPolicyDenied, entry.PathPrefix)
		}
		fd, err := unix.Openat2(unix.AT_FDCWD, entry.PathPrefix, &unix.OpenHow{
			Flags:   unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
		})
		if err != nil {
			closeOpened()
			return nil, nil, fmt.Errorf("%w: open allowed host path %q: %w", node.ErrMountSourceEscape, entry.PathPrefix, err)
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			_ = unix.Close(fd)
			closeOpened()
			return nil, nil, fmt.Errorf("%w: fstat allowed host path %q: %w", node.ErrMountSourceEscape, entry.PathPrefix, err)
		}
		if (st.Mode & unix.S_IFMT) != unix.S_IFDIR {
			_ = unix.Close(fd)
			closeOpened()
			return nil, nil, fmt.Errorf("%w: allowed host path %q is not a directory", node.ErrMountSourceEscape, entry.PathPrefix)
		}
		id := devIno{dev: uint64(st.Dev), ino: st.Ino}
		if prevTenant, ok := seenDevIno[id]; ok && prevTenant != entry.Tenant {
			_ = unix.Close(fd)
			closeOpened()
			return nil, nil, fmt.Errorf("%w: allowed host path %q shares underlying directory with tenant %q",
				node.ErrMountPolicyDenied, entry.PathPrefix, prevTenant)
		}
		seenDevIno[id] = entry.Tenant
		v.roots[entry.PathPrefix] = fd
	}
	return v, v, nil
}

func (v *openat2HostPathVerifier) VerifyHostPath(allowedRoot, sourcePath string) (string, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	if v.closed {
		return "", fmt.Errorf("%w: host path verifier is closed", node.ErrMountSourceEscape)
	}
	rootFD, ok := v.roots[allowedRoot]
	if !ok {
		return "", fmt.Errorf("%w: allowed root %q is not registered", node.ErrMountSourceEscape, allowedRoot)
	}
	rel, err := relativeWithinRoot(allowedRoot, sourcePath)
	if err != nil {
		return "", err
	}

	targetFD, err := unix.Openat2(rootFD, rel, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return "", fmt.Errorf("%w: openat2 %q under %q: %w", node.ErrMountSourceEscape, sourcePath, allowedRoot, err)
	}
	defer func() { _ = unix.Close(targetFD) }()

	var st unix.Stat_t
	if err := unix.Fstat(targetFD, &st); err != nil {
		return "", fmt.Errorf("%w: fstat %q: %w", node.ErrMountSourceEscape, sourcePath, err)
	}
	ftype := st.Mode & unix.S_IFMT
	if ftype != unix.S_IFDIR && ftype != unix.S_IFREG {
		return "", fmt.Errorf("%w: %q has disallowed file mode 0%o", node.ErrMountSourceEscape, sourcePath, ftype)
	}

	fdLink := "/proc/self/fd/" + strconv.Itoa(targetFD)
	resolved, err := readlinkFull(fdLink)
	if err != nil {
		return "", fmt.Errorf("%w: readlink %s: %w", node.ErrMountSourceEscape, fdLink, err)
	}
	if resolved != sourcePath || (resolved != allowedRoot && !strings.HasPrefix(resolved, allowedRoot+"/")) {
		return "", fmt.Errorf("%w: resolved path %q does not match requested %q under %q",
			node.ErrMountSourceEscape, resolved, sourcePath, allowedRoot)
	}
	return resolved, nil
}

func (v *openat2HostPathVerifier) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	v.closed = true
	var errs []error
	for _, fd := range v.roots {
		if err := unix.Close(fd); err != nil {
			errs = append(errs, err)
		}
	}
	clear(v.roots)
	return errors.Join(errs...)
}

func relativeWithinRoot(allowedRoot, sourcePath string) (string, error) {
	if strings.ContainsRune(allowedRoot, 0) || strings.ContainsRune(sourcePath, 0) {
		return "", fmt.Errorf("%w: path contains NUL byte", node.ErrMountSourceEscape)
	}
	if !strings.HasPrefix(sourcePath, "/") || path.Clean(sourcePath) != sourcePath || sourcePath == "/" {
		return "", fmt.Errorf("%w: source path %q must be a clean absolute non-root path", node.ErrMountSourceEscape, sourcePath)
	}
	if sourcePath == allowedRoot {
		return ".", nil
	}
	if !strings.HasPrefix(sourcePath, allowedRoot+"/") {
		return "", fmt.Errorf("%w: source path %q is outside allowed root %q", node.ErrMountSourceEscape, sourcePath, allowedRoot)
	}
	rel := strings.TrimPrefix(sourcePath, allowedRoot+"/")
	if rel == "" || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("%w: invalid relative path %q", node.ErrMountSourceEscape, rel)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: disallowed path segment %q in %q", node.ErrMountSourceEscape, seg, sourcePath)
		}
	}
	return rel, nil
}

func readlinkFull(linkPath string) (string, error) {
	for size := 4096; size <= 65536; size *= 2 {
		buf := make([]byte, size)
		n, err := unix.Readlink(linkPath, buf)
		if err != nil {
			return "", err
		}
		if n < size {
			return string(buf[:n]), nil
		}
	}
	return "", errors.New("resolved path exceeds maximum length")
}
