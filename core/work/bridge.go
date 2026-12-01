package work

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	maxNodeUnitIDLen = 63
	defaultCNICount  = 2 // loopback followed by bridge + host-local, matching core/node
)

// NodeCandidate is the minimal /sys/nodes/<node> liveness snapshot used for placement.
type NodeCandidate struct {
	Name      string
	State     detector.State
	Evictable bool
}

// NodeCandidateFromRecord projects a liveness.Record into a NodeCandidate.
func NodeCandidateFromRecord(rec liveness.Record) NodeCandidate {
	return NodeCandidate{
		Name:      rec.Node,
		State:     rec.State,
		Evictable: rec.Evictable,
	}
}

// ToNodeUnit converts a work.nayutar/unit spec record into a core/node.UnitSpec.
// ID is derived from name and Tenant from the object keyspace tenant argument;
// tenant is never read from spec.
func ToNodeUnit(tenant, name string, spec lkal.Record) (node.UnitSpec, error) {
	if err := keyspace.ValidateTenant(tenant); err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: invalid tenant %q: %w", tenant, err)
	}
	if err := keyspace.ValidateName(name); err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: invalid unit name %q: %w", name, err)
	}
	if len(name) > maxNodeUnitIDLen {
		return node.UnitSpec{}, fmt.Errorf("work: unit name %q length %d exceeds node unit id limit %d", name, len(name), maxNodeUnitIDLen)
	}
	if _, err := DecodeUnitSpec(spec); err != nil {
		return node.UnitSpec{}, err
	}
	rawTmpl, ok := recordField(spec, "template")
	if !ok {
		return node.UnitSpec{}, fmt.Errorf("work: unit spec missing template record")
	}
	completedVal, err := compiledTemplateSchema.Complete(rawTmpl)
	if err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: complete unit template: %w", err)
	}
	if err := compiledTemplateSchema.ValidateValue(completedVal); err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: validate unit template: %w", err)
	}
	completedTmpl, err := DecodeContainerTemplate(completedVal.(lkal.Record))
	if err != nil {
		return node.UnitSpec{}, err
	}

	policy, err := parseRestartPolicy(completedTmpl.Restart)
	if err != nil {
		return node.UnitSpec{}, err
	}
	lc := lifecycle.Spec{
		RestartPolicy:  policy,
		StopGraceMs:    *completedTmpl.StopGraceMs,
		BackoffBaseMs:  *completedTmpl.BackoffBaseMs,
		BackoffMaxMs:   *completedTmpl.BackoffMaxMs,
		BackoffResetMs: *completedTmpl.BackoffResetMs,
		CNICount:       defaultCNICount,
	}
	if err := lc.Validate(); err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: %w", err)
	}

	if completedTmpl.WorkingDir != "" && (!strings.HasPrefix(completedTmpl.WorkingDir, "/") || filepath.Clean(completedTmpl.WorkingDir) != completedTmpl.WorkingDir) {
		return node.UnitSpec{}, fmt.Errorf("work: unit template.workingDir %q must be a clean absolute path", completedTmpl.WorkingDir)
	}

	var mounts []node.Mount
	if len(completedTmpl.Mounts) > 0 {
		keys := sortedKeys(completedTmpl.Mounts)
		mounts = make([]node.Mount, 0, len(keys))
		for _, k := range keys {
			m := completedTmpl.Mounts[k]
			if !strings.HasPrefix(m.Destination, "/") || filepath.Clean(m.Destination) != m.Destination {
				return node.UnitSpec{}, fmt.Errorf("work: unit template.mounts.%s.destination %q must be a clean absolute path", k, m.Destination)
			}
			if filepath.Clean(m.Destination) == "/" {
				return node.UnitSpec{}, fmt.Errorf("work: unit template.mounts.%s.destination must not be root \"/\"", k)
			}
			if m.Type == "bind" && (!filepath.IsAbs(m.Source) || filepath.Clean(m.Source) != m.Source) {
				return node.UnitSpec{}, fmt.Errorf("work: unit template.mounts.%s.source %q must be a clean absolute path for bind mount", k, m.Source)
			}
			mounts = append(mounts, node.Mount{
				Source:      m.Source,
				Destination: m.Destination,
				Type:        m.Type,
				Options:     slices.Clone(m.Options),
			})
		}
	}

	var env []string
	if len(completedTmpl.Env) > 0 {
		env = make([]string, 0, len(completedTmpl.Env))
		for k, v := range completedTmpl.Env {
			env = append(env, k+"="+v)
		}
		slices.Sort(env)
	}

	return node.UnitSpec{
		ID:         name,
		Tenant:     tenant,
		Image:      completedTmpl.Image,
		Command:    slices.Clone(completedTmpl.Command),
		Args:       slices.Clone(completedTmpl.Args),
		Env:        env,
		Mounts:     mounts,
		WorkingDir: completedTmpl.WorkingDir,
		Lifecycle:  lc,
	}, nil
}

func parseRestartPolicy(s string) (lifecycle.RestartPolicy, error) {
	switch s {
	case "never":
		return lifecycle.RestartNever, nil
	case "onFailure":
		return lifecycle.RestartOnFailure, nil
	case "always":
		return lifecycle.RestartAlways, nil
	default:
		return 0, fmt.Errorf("work: unknown restart policy %q", s)
	}
}

// ProjectLifecyclePhase deterministically projects core/node/lifecycle.State onto
// the five work.nayutar/unit status/phase values.
func ProjectLifecyclePhase(st lifecycle.State) Phase {
	switch st.Phase {
	case lifecycle.PhaseInit, lifecycle.PhaseStarting, lifecycle.PhaseBackoff:
		return PhasePending
	case lifecycle.PhaseRunning:
		return PhaseRunning
	case lifecycle.PhaseRollingBack:
		return PhaseFailed
	case lifecycle.PhaseStopping, lifecycle.PhaseStopped:
		if st.Failed {
			return PhaseFailed
		}
		if st.HasExited {
			if st.LastExitCode == 0 {
				return PhaseSucceeded
			}
			return PhaseFailed
		}
		return PhaseStopped
	default:
		return PhasePending
	}
}

// IsPlacementEligible reports whether c is ready, not marked evictable, and carries
// a valid RFC 1123 label name matching unit.schema.lkal's spec/placement/node grammar.
func IsPlacementEligible(c NodeCandidate) bool {
	return c.State == detector.StateReady && !c.Evictable && isValidPlacementNodeName(c.Name)
}

// ShouldEvictPlacement reports whether an existing placement on nodeName must be
// unassigned/re-placed under the current /sys/nodes/* snapshot: true when nodeName
// is absent from nodes or marked Evictable == true; false while present with
// Evictable == false (respecting rate-limited eviction permits).
func ShouldEvictPlacement(nodeName string, nodes []NodeCandidate) bool {
	if nodeName == "" {
		return false
	}
	for _, n := range nodes {
		if n.Name == nodeName {
			return n.Evictable
		}
	}
	return true
}

// SelectPlacementNode deterministically selects the lexicographically smallest
// eligible node (State == detector.StateReady && !Evictable with a valid RFC 1123
// label name) from nodes. Selection is pure, order-independent over nodes, and
// uses unitName solely as part of the minimal placement signature.
func SelectPlacementNode(unitName string, nodes []NodeCandidate) (string, bool) {
	_ = unitName
	var best string
	found := false
	for _, c := range nodes {
		if !IsPlacementEligible(c) {
			continue
		}
		if !found || c.Name < best {
			best = c.Name
			found = true
		}
	}
	return best, found
}

// isValidPlacementNodeName checks the RFC 1123 label grammar [a-z0-9]([a-z0-9-]*[a-z0-9])? (1..63).
func isValidPlacementNodeName(s string) bool {
	if len(s) < 1 || len(s) > 63 {
		return false
	}
	for i := range len(s) {
		b := s[i]
		alnum := (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
		if alnum {
			continue
		}
		if b == '-' && i > 0 && i < len(s)-1 {
			continue
		}
		return false
	}
	return true
}
