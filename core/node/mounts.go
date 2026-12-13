package node

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	MinTmpfsSizeBytes     int64 = 1 << 20
	DefaultTmpfsSizeBytes int64 = 64 << 20
	MaxDefaultTmpfsBytes  int64 = 1 << 30
	DefaultMaxTmpfsBytes  int64 = 256 << 20
	MaxTmpfsSizeBytes     int64 = 64 << 30
	DefaultTmpfsMode            = "0755"
	MaxContainerMounts          = 32
	MaxMountOptions             = 16
	MaxMountPathLen             = 4096
	MaxMountOptionLen           = 64
	MaxAllowedHostPaths         = 64
)

// AllowedHostPath grants a single tenant host bind mounts under PathPrefix.
type AllowedHostPath struct {
	PathPrefix string
	Tenant     string
	ReadOnly   bool
	AllowExec  bool
}

// MountPolicy configures node-local host bind allowlists and tmpfs limits.
type MountPolicy struct {
	AllowedHostPaths      map[string]AllowedHostPath
	AllowTmpfs            bool
	AllowTmpfsExec        bool
	DefaultTmpfsSizeBytes int64
	MaxTmpfsSizeBytes     int64
}

// EvaluatedMount carries a synthesized OCI-ready mount and, for bind mounts,
// the matched allowlist root prefix that must be verified on the host.
type EvaluatedMount struct {
	Mount       Mount
	AllowedRoot string
}

var forbiddenContainerDestinations = []string{
	"/proc",
	"/sys",
	"/dev",
}

var forbiddenHostPrefixes = []string{
	"/proc",
	"/sys",
	"/dev",
	"/etc",
	"/run",
	"/var/run",
	"/boot",
	"/root",
	"/usr",
	"/bin",
	"/sbin",
	"/lib",
	"/lib64",
	"/var/lib/containerd",
	"/var/lib/nayutar",
	"/var/lib/etcd",
}

// DefaultMountPolicy returns the effective default policy when mountPolicy is omitted:
// all host binds denied, tmpfs enabled with noexec, 64 MiB default and 256 MiB container cap.
func DefaultMountPolicy() *MountPolicy {
	return &MountPolicy{
		AllowTmpfs:            true,
		AllowTmpfsExec:        false,
		DefaultTmpfsSizeBytes: DefaultTmpfsSizeBytes,
		MaxTmpfsSizeBytes:     DefaultMaxTmpfsBytes,
	}
}

// CloneMountPolicy returns a deep copy of p, or DefaultMountPolicy() if p is nil.
func CloneMountPolicy(p *MountPolicy) *MountPolicy {
	if p == nil {
		return DefaultMountPolicy()
	}
	cp := *p
	if p.AllowedHostPaths != nil {
		cp.AllowedHostPaths = maps.Clone(p.AllowedHostPaths)
	}
	return &cp
}

func resolveMountPolicy(p *MountPolicy) (*MountPolicy, error) {
	if p == nil {
		return DefaultMountPolicy(), nil
	}
	eff := CloneMountPolicy(p)
	if eff.DefaultTmpfsSizeBytes == 0 {
		eff.DefaultTmpfsSizeBytes = DefaultTmpfsSizeBytes
	}
	if eff.MaxTmpfsSizeBytes == 0 {
		eff.MaxTmpfsSizeBytes = DefaultMaxTmpfsBytes
	}
	if eff.DefaultTmpfsSizeBytes < MinTmpfsSizeBytes || eff.DefaultTmpfsSizeBytes > MaxDefaultTmpfsBytes {
		return nil, fmt.Errorf("%w: defaultTmpfsSizeBytes %d out of range [%d, %d]",
			ErrMountPolicyDenied, eff.DefaultTmpfsSizeBytes, MinTmpfsSizeBytes, MaxDefaultTmpfsBytes)
	}
	if eff.MaxTmpfsSizeBytes < MinTmpfsSizeBytes || eff.MaxTmpfsSizeBytes > MaxTmpfsSizeBytes {
		return nil, fmt.Errorf("%w: maxTmpfsSizeBytes %d out of range [%d, %d]",
			ErrMountPolicyDenied, eff.MaxTmpfsSizeBytes, MinTmpfsSizeBytes, MaxTmpfsSizeBytes)
	}
	if eff.DefaultTmpfsSizeBytes > eff.MaxTmpfsSizeBytes {
		return nil, fmt.Errorf("%w: defaultTmpfsSizeBytes %d exceeds maxTmpfsSizeBytes %d",
			ErrMountPolicyDenied, eff.DefaultTmpfsSizeBytes, eff.MaxTmpfsSizeBytes)
	}
	if len(eff.AllowedHostPaths) > MaxAllowedHostPaths {
		return nil, fmt.Errorf("%w: allowedHostPaths count %d exceeds %d",
			ErrMountPolicyDenied, len(eff.AllowedHostPaths), MaxAllowedHostPaths)
	}

	keys := slices.Sorted(maps.Keys(eff.AllowedHostPaths))
	type checkedEntry struct {
		key   string
		entry AllowedHostPath
	}
	checked := make([]checkedEntry, 0, len(keys))
	for _, k := range keys {
		if err := keyspace.ValidateTenant(k); err != nil {
			return nil, fmt.Errorf("%w: invalid allowedHostPaths key %q: %w", ErrMountPolicyDenied, k, err)
		}
		e := eff.AllowedHostPaths[k]
		if err := keyspace.ValidateTenant(e.Tenant); err != nil {
			return nil, fmt.Errorf("%w: allowedHostPaths.%s invalid tenant %q: %w", ErrMountPolicyDenied, k, e.Tenant, err)
		}
		if err := validateCleanAbsNonRoot(e.PathPrefix); err != nil {
			return nil, fmt.Errorf("%w: allowedHostPaths.%s pathPrefix %q: %w", ErrMountPolicyDenied, k, e.PathPrefix, err)
		}
		if overlapsForbiddenHostPrefix(e.PathPrefix) {
			return nil, fmt.Errorf("%w: allowedHostPaths.%s pathPrefix %q overlaps forbidden host directory",
				ErrMountPolicyDenied, k, e.PathPrefix)
		}
		for _, prev := range checked {
			if prev.entry.Tenant == e.Tenant {
				if prev.entry.PathPrefix == e.PathPrefix {
					return nil, fmt.Errorf("%w: allowedHostPaths.%s duplicates pathPrefix %q of %s for tenant %q",
						ErrMountPolicyDenied, k, e.PathPrefix, prev.key, e.Tenant)
				}
				continue
			}
			if pathsOverlap(prev.entry.PathPrefix, e.PathPrefix) {
				return nil, fmt.Errorf("%w: allowedHostPaths.%s (%q, tenant %q) overlaps %s (%q, tenant %q)",
					ErrMountPolicyDenied, k, e.PathPrefix, e.Tenant, prev.key, prev.entry.PathPrefix, prev.entry.Tenant)
			}
		}
		checked = append(checked, checkedEntry{key: k, entry: e})
	}
	return eff, nil
}

// ValidateMountPolicy verifies tmpfs caps, entry syntax, forbidden host prefixes,
// same-tenant prefix uniqueness, and cross-tenant prefix disjointness.
func ValidateMountPolicy(p *MountPolicy) error {
	_, err := resolveMountPolicy(p)
	return err
}

// ValidateMountPolicyAgainstInfraDirs rejects any allowedHostPaths entry whose pathPrefix
// overlaps one of the node's own infrastructure directories.
func ValidateMountPolicyAgainstInfraDirs(p *MountPolicy, infraDirs []string) error {
	eff, err := resolveMountPolicy(p)
	if err != nil {
		return err
	}
	keys := slices.Sorted(maps.Keys(eff.AllowedHostPaths))
	for _, k := range keys {
		pfx := eff.AllowedHostPaths[k].PathPrefix
		for _, raw := range infraDirs {
			if raw == "" {
				continue
			}
			clean := path.Clean(raw)
			if !strings.HasPrefix(clean, "/") || clean == "/" {
				continue
			}
			if pathsOverlap(pfx, clean) {
				return fmt.Errorf("%w: allowedHostPaths.%s pathPrefix %q overlaps node infrastructure directory %q",
					ErrMountPolicyDenied, k, pfx, clean)
			}
		}
	}
	return nil
}

// EvaluateMounts validates every container mount against policy, tenant, static constraints,
// destination prefix disjointness (including any reservedDestinations such as projectedMounts),
// and aggregate tmpfs limits, returning synthesized OCI-ready mounts.
func EvaluateMounts(policy *MountPolicy, tenant string, mounts []Mount, reservedDestinations ...string) ([]EvaluatedMount, error) {
	eff, err := resolveMountPolicy(policy)
	if err != nil {
		return nil, err
	}
	if len(mounts) > MaxContainerMounts {
		return nil, fmt.Errorf("%w: container mount count %d exceeds %d",
			ErrMountPolicyDenied, len(mounts), MaxContainerMounts)
	}
	for _, res := range reservedDestinations {
		if err := validateCleanAbsNonRoot(res); err != nil {
			return nil, fmt.Errorf("%w: reserved mount destination %q: %w", ErrMountPolicyDenied, res, err)
		}
	}
	if len(mounts) == 0 {
		return nil, nil
	}

	out := make([]EvaluatedMount, len(mounts))
	seenDests := make([]string, 0, len(mounts))
	var totalTmpfsBytes int64

	for i, m := range mounts {
		if err := validateContainerDestination(m.Destination); err != nil {
			return nil, err
		}
		for _, prev := range seenDests {
			if pathsOverlap(m.Destination, prev) {
				return nil, fmt.Errorf("%w: mount destination %q overlaps %q",
					ErrMountPolicyDenied, m.Destination, prev)
			}
		}
		for _, res := range reservedDestinations {
			if pathsOverlap(m.Destination, res) {
				return nil, fmt.Errorf("%w: mount destination %q overlaps reserved destination %q",
					ErrMountPolicyDenied, m.Destination, res)
			}
		}
		seenDests = append(seenDests, m.Destination)

		if err := validateOptionSliceBasics(m.Options); err != nil {
			return nil, err
		}

		switch m.Type {
		case "bind":
			em, err := evaluateBindMount(eff, tenant, m)
			if err != nil {
				return nil, err
			}
			out[i] = em
		case "tmpfs":
			em, sizeBytes, err := evaluateTmpfsMount(eff, m)
			if err != nil {
				return nil, err
			}
			if totalTmpfsBytes > eff.MaxTmpfsSizeBytes-sizeBytes {
				return nil, fmt.Errorf("%w: aggregate container tmpfs size exceeds maxTmpfsSizeBytes %d",
					ErrMountPolicyDenied, eff.MaxTmpfsSizeBytes)
			}
			totalTmpfsBytes += sizeBytes
			out[i] = em
		default:
			return nil, fmt.Errorf("%w: unsupported mount type %q", ErrMountPolicyDenied, m.Type)
		}
	}
	return out, nil
}

func evaluateBindMount(eff *MountPolicy, tenant string, m Mount) (EvaluatedMount, error) {
	if err := validateCleanAbsNonRoot(m.Source); err != nil {
		return EvaluatedMount{}, fmt.Errorf("%w: bind mount source %q: %w", ErrMountPolicyDenied, m.Source, err)
	}
	if isForbiddenHostPath(m.Source) {
		return EvaluatedMount{}, fmt.Errorf("%w: bind mount source %q is in a forbidden host directory",
			ErrMountPolicyDenied, m.Source)
	}

	var hasRO, hasRW, hasNoExec, hasExec bool
	for _, opt := range m.Options {
		switch opt {
		case "ro":
			hasRO = true
		case "rw":
			hasRW = true
		case "noexec":
			hasNoExec = true
		case "exec":
			hasExec = true
		case "nosuid", "nodev":
		default:
			return EvaluatedMount{}, fmt.Errorf("%w: forbidden bind mount option %q", ErrMountPolicyDenied, opt)
		}
	}
	if hasRO && hasRW {
		return EvaluatedMount{}, fmt.Errorf("%w: bind mount options cannot combine ro and rw", ErrMountPolicyDenied)
	}
	if hasNoExec && hasExec {
		return EvaluatedMount{}, fmt.Errorf("%w: bind mount options cannot combine noexec and exec", ErrMountPolicyDenied)
	}

	if tenant == "" {
		return EvaluatedMount{}, fmt.Errorf("%w: bind mount %q requires a non-empty tenant", ErrMountPolicyDenied, m.Source)
	}
	if err := keyspace.ValidateTenant(tenant); err != nil {
		return EvaluatedMount{}, fmt.Errorf("%w: invalid tenant %q: %w", ErrMountPolicyDenied, tenant, err)
	}

	var (
		matched      AllowedHostPath
		found        bool
		longestMatch int
	)
	for _, entry := range eff.AllowedHostPaths {
		if entry.Tenant != tenant {
			continue
		}
		if !isPathAtOrUnder(m.Source, entry.PathPrefix) {
			continue
		}
		if !found || len(entry.PathPrefix) > longestMatch {
			matched = entry
			found = true
			longestMatch = len(entry.PathPrefix)
		}
	}
	if !found {
		return EvaluatedMount{}, fmt.Errorf("%w: bind mount source %q is not allowlisted for tenant %q",
			ErrMountPolicyDenied, m.Source, tenant)
	}
	if hasRW && matched.ReadOnly {
		return EvaluatedMount{}, fmt.Errorf("%w: bind mount %q requests rw but allowlist entry %q is read-only",
			ErrMountPolicyDenied, m.Source, matched.PathPrefix)
	}
	if hasExec && !matched.AllowExec {
		return EvaluatedMount{}, fmt.Errorf("%w: bind mount %q requests exec but allowlist entry %q forbids exec",
			ErrMountPolicyDenied, m.Source, matched.PathPrefix)
	}

	execOpt := "noexec"
	if hasExec {
		execOpt = "exec"
	}
	rwOpt := "ro"
	if hasRW {
		rwOpt = "rw"
	}
	return EvaluatedMount{
		Mount: Mount{
			Source:      m.Source,
			Destination: m.Destination,
			Type:        "bind",
			Options:     []string{"bind", "rprivate", "nosuid", "nodev", execOpt, rwOpt},
		},
		AllowedRoot: matched.PathPrefix,
	}, nil
}

func evaluateTmpfsMount(eff *MountPolicy, m Mount) (EvaluatedMount, int64, error) {
	if !eff.AllowTmpfs {
		return EvaluatedMount{}, 0, fmt.Errorf("%w: tmpfs mounts are disabled by node mountPolicy", ErrMountPolicyDenied)
	}
	if m.Source != "tmpfs" {
		return EvaluatedMount{}, 0, fmt.Errorf("%w: tmpfs mount source %q must be \"tmpfs\"", ErrMountPolicyDenied, m.Source)
	}

	var (
		hasRO, hasRW, hasNoExec, hasExec bool
		hasSize, hasMode                 bool
		sizeBytes                        int64
		modeVal                          string
	)
	for _, opt := range m.Options {
		switch {
		case opt == "ro":
			hasRO = true
		case opt == "rw":
			hasRW = true
		case opt == "noexec":
			hasNoExec = true
		case opt == "exec":
			hasExec = true
		case opt == "nosuid" || opt == "nodev":
		case strings.HasPrefix(opt, "size="):
			if hasSize {
				return EvaluatedMount{}, 0, fmt.Errorf("%w: duplicate tmpfs size option", ErrMountPolicyDenied)
			}
			parsed, err := parseTmpfsSize(strings.TrimPrefix(opt, "size="))
			if err != nil {
				return EvaluatedMount{}, 0, err
			}
			hasSize = true
			sizeBytes = parsed
		case strings.HasPrefix(opt, "mode="):
			if hasMode {
				return EvaluatedMount{}, 0, fmt.Errorf("%w: duplicate tmpfs mode option", ErrMountPolicyDenied)
			}
			rawMode := strings.TrimPrefix(opt, "mode=")
			if !isValidTmpfsMode(rawMode) {
				return EvaluatedMount{}, 0, fmt.Errorf("%w: invalid tmpfs mode %q", ErrMountPolicyDenied, rawMode)
			}
			hasMode = true
			modeVal = rawMode
		default:
			return EvaluatedMount{}, 0, fmt.Errorf("%w: forbidden tmpfs mount option %q", ErrMountPolicyDenied, opt)
		}
	}
	if hasRO && hasRW {
		return EvaluatedMount{}, 0, fmt.Errorf("%w: tmpfs mount options cannot combine ro and rw", ErrMountPolicyDenied)
	}
	if hasNoExec && hasExec {
		return EvaluatedMount{}, 0, fmt.Errorf("%w: tmpfs mount options cannot combine noexec and exec", ErrMountPolicyDenied)
	}
	if hasExec && !eff.AllowTmpfsExec {
		return EvaluatedMount{}, 0, fmt.Errorf("%w: tmpfs exec option is disabled by node mountPolicy", ErrMountPolicyDenied)
	}
	if !hasSize {
		sizeBytes = eff.DefaultTmpfsSizeBytes
	}
	if sizeBytes > eff.MaxTmpfsSizeBytes {
		return EvaluatedMount{}, 0, fmt.Errorf("%w: tmpfs size %d exceeds maxTmpfsSizeBytes %d",
			ErrMountPolicyDenied, sizeBytes, eff.MaxTmpfsSizeBytes)
	}
	if !hasMode {
		modeVal = DefaultTmpfsMode
	}

	execOpt := "noexec"
	if hasExec {
		execOpt = "exec"
	}
	rwOpt := "rw"
	if hasRO {
		rwOpt = "ro"
	}
	return EvaluatedMount{
		Mount: Mount{
			Source:      "tmpfs",
			Destination: m.Destination,
			Type:        "tmpfs",
			Options: []string{
				"nosuid",
				"nodev",
				execOpt,
				rwOpt,
				"size=" + strconv.FormatInt(sizeBytes, 10),
				"mode=" + modeVal,
			},
		},
	}, sizeBytes, nil
}

func validateOptionSliceBasics(opts []string) error {
	if len(opts) > MaxMountOptions {
		return fmt.Errorf("%w: mount option count %d exceeds %d", ErrMountPolicyDenied, len(opts), MaxMountOptions)
	}
	seen := make(map[string]struct{}, len(opts))
	for _, opt := range opts {
		if len(opt) == 0 || len(opt) > MaxMountOptionLen || strings.ContainsRune(opt, 0) {
			return fmt.Errorf("%w: invalid mount option %q", ErrMountPolicyDenied, opt)
		}
		if _, dup := seen[opt]; dup {
			return fmt.Errorf("%w: duplicate mount option %q", ErrMountPolicyDenied, opt)
		}
		seen[opt] = struct{}{}
	}
	return nil
}

func validateContainerDestination(dest string) error {
	if err := validateCleanAbsNonRoot(dest); err != nil {
		return fmt.Errorf("%w: mount destination %q: %w", ErrMountPolicyDenied, dest, err)
	}
	for _, forbidden := range forbiddenContainerDestinations {
		if isPathAtOrUnder(dest, forbidden) {
			return fmt.Errorf("%w: mount destination %q is under forbidden path %q",
				ErrMountPolicyDenied, dest, forbidden)
		}
	}
	return nil
}

func validateCleanAbsNonRoot(p string) error {
	if len(p) == 0 || len(p) > MaxMountPathLen {
		return fmt.Errorf("path length %d out of range 1..%d", len(p), MaxMountPathLen)
	}
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("path must not contain NUL")
	}
	if !strings.HasPrefix(p, "/") || path.Clean(p) != p {
		return fmt.Errorf("must be a clean absolute path")
	}
	if p == "/" {
		return fmt.Errorf("must not be root \"/\"")
	}
	return nil
}

func isPathAtOrUnder(p, prefix string) bool {
	if prefix == "/" {
		return strings.HasPrefix(p, "/")
	}
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func pathsOverlap(a, b string) bool {
	return isPathAtOrUnder(a, b) || isPathAtOrUnder(b, a)
}

func isForbiddenHostPath(p string) bool {
	for _, forbidden := range forbiddenHostPrefixes {
		if isPathAtOrUnder(p, forbidden) {
			return true
		}
	}
	return false
}

func overlapsForbiddenHostPrefix(p string) bool {
	for _, forbidden := range forbiddenHostPrefixes {
		if pathsOverlap(p, forbidden) {
			return true
		}
	}
	return false
}

func parseTmpfsSize(raw string) (int64, error) {
	if len(raw) == 0 || raw[0] < '1' || raw[0] > '9' {
		return 0, fmt.Errorf("%w: invalid tmpfs size %q", ErrMountPolicyDenied, raw)
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, fmt.Errorf("%w: invalid tmpfs size %q", ErrMountPolicyDenied, raw)
		}
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < MinTmpfsSizeBytes || v > MaxTmpfsSizeBytes {
		return 0, fmt.Errorf("%w: tmpfs size %q out of range [%d, %d]",
			ErrMountPolicyDenied, raw, MinTmpfsSizeBytes, MaxTmpfsSizeBytes)
	}
	return v, nil
}

func isValidTmpfsMode(raw string) bool {
	if len(raw) != 4 || raw[0] != '0' {
		return false
	}
	for i := 1; i < 4; i++ {
		if raw[i] < '0' || raw[i] > '7' {
			return false
		}
	}
	return true
}
