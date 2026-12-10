package work

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	maxNodeUnitIDLen = 63
	defaultCNICount  = 2 // loopback followed by bridge + host-local, matching core/node
)

var (
	ErrInvalidDeviceSpec             = errors.New("work: invalid device spec")
	ErrUnallocatedDeviceRequest      = errors.New("work: unallocated device request")
	ErrOrphanDeviceAllocation        = errors.New("work: orphan device allocation")
	ErrDeviceAllocationNodeMismatch  = errors.New("work: device allocation node mismatch")
	ErrStaleDeviceAllocation         = errors.New("work: stale device allocation")
	ErrDeviceAllocationCountMismatch = errors.New("work: device allocation count mismatch")
	ErrExclusiveDeviceConflict       = errors.New("work: exclusive device conflict")
	ErrUnknownDeviceID               = errors.New("work: unknown device id")
	ErrDeviceClassMismatch           = errors.New("work: device class mismatch")
	ErrDuplicateResolvedDevice       = errors.New("work: duplicate resolved device")
	ErrInvalidCatalogEntry           = errors.New("work: invalid catalog entry")
)

// NodeCandidate is the minimal /sys/nodes/<node> and /sys/node-health/<node> snapshot used for placement.
type NodeCandidate struct {
	Name      string
	State     detector.State
	Evictable bool
	Cordoned  bool
}

// NodeCandidateFromRecords projects liveness and optional node-health records into a NodeCandidate.
func NodeCandidateFromRecords(rec liveness.Record, health *nodehealth.Record) NodeCandidate {
	return NodeCandidate{
		Name:      rec.Node,
		State:     rec.State,
		Evictable: rec.Evictable,
		Cordoned:  health != nil && health.Cordon != nil,
	}
}

// ToNodeUnit converts a device-free work.nayutar/unit spec record into a core/node.UnitSpec
// with containers ordered strictly ascending by their order field.
// Units declaring spec/devices or spec/placement/devices are rejected fail-closed.
func ToNodeUnit(tenant, name string, spec lkal.Record) (node.UnitSpec, error) {
	return ToNodeUnitWithDevices(tenant, name, "", spec, nil)
}

func ToNodeUnitWithDevices(tenant, name, nodeName string, spec lkal.Record, catalog map[string]node.DeviceCatalogEntry) (node.UnitSpec, error) {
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

	wrapper := lkal.Record{Fields: []lkal.Field{{Key: "spec", Value: spec}}}
	completedWrapper, err := compiledUnitSchema.Schema().Complete(wrapper)
	if err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: complete unit spec: %w", err)
	}
	if err := compiledUnitSchema.Schema().ValidateValue(completedWrapper); err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: validate unit spec: %w", err)
	}
	completedSpecRec, ok := recordField(completedWrapper.(lkal.Record), "spec")
	if !ok {
		return node.UnitSpec{}, fmt.Errorf("work: completed unit spec missing spec record")
	}
	if err := ValidateUnitSpec(completedSpecRec); err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: validate unit spec: %w", err)
	}
	completedSpec, err := DecodeUnitSpec(completedSpecRec)
	if err != nil {
		return node.UnitSpec{}, err
	}

	containersRec, ok := recordField(completedSpecRec, "containers")
	if !ok {
		return node.UnitSpec{}, fmt.Errorf("work: unit spec missing containers record")
	}
	entries, err := orderedset.Entries(containersRec)
	if err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: unit spec.containers: %w", err)
	}
	containers := make([]node.UnitContainerSpec, len(entries))
	for i, entry := range entries {
		cs, err := decodeContainerSpecBody("containers."+entry.Key, entry.Order, entry.Value)
		if err != nil {
			return node.UnitSpec{}, err
		}
		if cs.WorkingDir != "" && (!strings.HasPrefix(cs.WorkingDir, "/") || filepath.Clean(cs.WorkingDir) != cs.WorkingDir) {
			return node.UnitSpec{}, fmt.Errorf("work: unit spec.containers.%s.workingDir %q must be a clean absolute path", entry.Key, cs.WorkingDir)
		}

		var mounts []node.Mount
		if len(cs.Mounts) > 0 {
			keys := sortedKeys(cs.Mounts)
			mounts = make([]node.Mount, 0, len(keys))
			for _, k := range keys {
				m := cs.Mounts[k]
				if !strings.HasPrefix(m.Destination, "/") || filepath.Clean(m.Destination) != m.Destination {
					return node.UnitSpec{}, fmt.Errorf("work: unit spec.containers.%s.mounts.%s.destination %q must be a clean absolute path", entry.Key, k, m.Destination)
				}
				if filepath.Clean(m.Destination) == "/" {
					return node.UnitSpec{}, fmt.Errorf("work: unit spec.containers.%s.mounts.%s.destination must not be root \"/\"", entry.Key, k)
				}
				if m.Type == "bind" && (!filepath.IsAbs(m.Source) || filepath.Clean(m.Source) != m.Source) {
					return node.UnitSpec{}, fmt.Errorf("work: unit spec.containers.%s.mounts.%s.source %q must be a clean absolute path for bind mount", entry.Key, k, m.Source)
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
		if len(cs.Env) > 0 {
			env = make([]string, 0, len(cs.Env))
			for k, v := range cs.Env {
				env = append(env, k+"="+v)
			}
			slices.Sort(env)
		}

		containers[i] = node.UnitContainerSpec{
			Name:       entry.Key,
			Order:      entry.Order,
			Image:      cs.Image,
			Command:    slices.Clone(cs.Command),
			Args:       slices.Clone(cs.Args),
			Env:        env,
			Mounts:     mounts,
			WorkingDir: cs.WorkingDir,
		}
	}

	policy, err := parseRestartPolicy(completedSpec.Restart)
	if err != nil {
		return node.UnitSpec{}, err
	}
	lc := lifecycle.Spec{
		RestartPolicy:  policy,
		StopGraceMs:    *completedSpec.StopGraceMs,
		BackoffBaseMs:  *completedSpec.BackoffBaseMs,
		BackoffMaxMs:   *completedSpec.BackoffMaxMs,
		BackoffResetMs: *completedSpec.BackoffResetMs,
		CNICount:       defaultCNICount,
		ContainerCount: len(containers),
	}
	if err := lc.Validate(); err != nil {
		return node.UnitSpec{}, fmt.Errorf("work: %w", err)
	}

	if err := resolveUnitDevices(nodeName, completedSpec, catalog, containers); err != nil {
		return node.UnitSpec{}, err
	}

	return node.UnitSpec{
		ID:           name,
		Tenant:       tenant,
		RuntimeClass: completedSpec.RuntimeClass,
		Containers:   containers,
		Lifecycle:    lc,
	}, nil
}

type parsedDeviceRequest struct {
	name       string
	class      string
	count      int64
	exclusive  bool
	containers []string
	raw        lkal.Record
}

func parseDeviceRequests(rec lkal.Record) ([]parsedDeviceRequest, map[string]parsedDeviceRequest, error) {
	if len(rec.Fields) == 0 {
		return nil, nil, nil
	}
	reqs := make([]parsedDeviceRequest, 0, len(rec.Fields))
	byName := make(map[string]parsedDeviceRequest, len(rec.Fields))
	for _, fld := range rec.Fields {
		reqRec, ok := fld.Value.(lkal.Record)
		if !ok {
			return nil, nil, fmt.Errorf("work: spec.devices.%s must be a record: %w", fld.Key, ErrInvalidDeviceSpec)
		}
		var (
			req          parsedDeviceRequest
			hasClass     bool
			hasCount     bool
			bindingCount int
		)
		req.name = fld.Key
		req.raw = reqRec
		for _, rf := range reqRec.Fields {
			switch rf.Key {
			case "class":
				s, ok := rf.Value.(lkal.String)
				if !ok || !isValidRFC1123Label(string(s)) {
					return nil, nil, fmt.Errorf("work: spec.devices.%s.class invalid: %w", fld.Key, ErrInvalidDeviceSpec)
				}
				req.class = string(s)
				hasClass = true
			case "count":
				v, ok := rf.Value.(lkal.Int)
				if !ok || int64(v) < 1 {
					return nil, nil, fmt.Errorf("work: spec.devices.%s.count invalid: %w", fld.Key, ErrInvalidDeviceSpec)
				}
				req.count = int64(v)
				hasCount = true
			case "container":
				s, ok := rf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, nil, fmt.Errorf("work: spec.devices.%s.container invalid: %w", fld.Key, ErrInvalidDeviceSpec)
				}
				req.exclusive = true
				req.containers = []string{string(s)}
				bindingCount++
			case "timeSliced":
				tsRec, ok := rf.Value.(lkal.Record)
				if !ok {
					return nil, nil, fmt.Errorf("work: spec.devices.%s.timeSliced must be a record: %w", fld.Key, ErrInvalidDeviceSpec)
				}
				var (
					maxClients int64
					hasMax     bool
					tsCtrs     []string
					hasCtrs    bool
				)
				for _, tf := range tsRec.Fields {
					switch tf.Key {
					case "maxClients":
						v, ok := tf.Value.(lkal.Int)
						if !ok || int64(v) < 2 {
							return nil, nil, fmt.Errorf("work: spec.devices.%s.timeSliced.maxClients invalid: %w", fld.Key, ErrInvalidDeviceSpec)
						}
						maxClients = int64(v)
						hasMax = true
					case "containers":
						list, err := decodeStringList("spec.devices."+fld.Key+".timeSliced.containers", tf.Value)
						if err != nil || len(list) == 0 {
							return nil, nil, fmt.Errorf("work: spec.devices.%s.timeSliced.containers invalid: %w", fld.Key, ErrInvalidDeviceSpec)
						}
						tsCtrs = list
						hasCtrs = true
					}
				}
				if !hasMax || !hasCtrs {
					return nil, nil, fmt.Errorf("work: spec.devices.%s.timeSliced missing required fields: %w", fld.Key, ErrInvalidDeviceSpec)
				}
				if int64(len(tsCtrs)) > maxClients {
					return nil, nil, fmt.Errorf("work: spec.devices.%s.timeSliced has %d containers exceeding maxClients %d: %w", fld.Key, len(tsCtrs), maxClients, ErrInvalidDeviceSpec)
				}
				req.containers = tsCtrs
				bindingCount++
			case "fractional":
				frRec, ok := rf.Value.(lkal.Record)
				if !ok {
					return nil, nil, fmt.Errorf("work: spec.devices.%s.fractional must be a record: %w", fld.Key, ErrInvalidDeviceSpec)
				}
				var (
					frCtrs  []string
					hasCtrs bool
				)
				for _, ff := range frRec.Fields {
					if ff.Key == "containers" {
						list, err := decodeStringList("spec.devices."+fld.Key+".fractional.containers", ff.Value)
						if err != nil || len(list) == 0 {
							return nil, nil, fmt.Errorf("work: spec.devices.%s.fractional.containers invalid: %w", fld.Key, ErrInvalidDeviceSpec)
						}
						frCtrs = list
						hasCtrs = true
					}
				}
				if !hasCtrs {
					return nil, nil, fmt.Errorf("work: spec.devices.%s.fractional missing containers: %w", fld.Key, ErrInvalidDeviceSpec)
				}
				req.containers = frCtrs
				bindingCount++
			}
		}
		if !hasClass || !hasCount || bindingCount != 1 {
			return nil, nil, fmt.Errorf("work: spec.devices.%s malformed: %w", fld.Key, ErrInvalidDeviceSpec)
		}
		reqs = append(reqs, req)
		byName[req.name] = req
	}
	slices.SortFunc(reqs, func(a, b parsedDeviceRequest) int {
		return strings.Compare(a.name, b.name)
	})
	return reqs, byName, nil
}

func DeviceAllocationState(spec UnitSpec) (current bool, orphans []string) {
	if spec.Placement == nil {
		return false, nil
	}
	reqKeys := make(map[string]struct{}, len(spec.Devices.Fields))
	current = lkal.Equal(spec.Placement.ForTopology, spec.DeviceTopology)
	for _, f := range spec.Devices.Fields {
		reqKeys[f.Key] = struct{}{}
		reqRec, ok := f.Value.(lkal.Record)
		if !ok {
			current = false
			continue
		}
		alloc, exists := spec.Placement.Devices[f.Key]
		if !exists || alloc.ForNode != spec.Placement.Node || len(alloc.ForRequest.Fields) == 0 || !lkal.Equal(alloc.ForRequest, reqRec) {
			current = false
		}
	}
	for allocKey := range spec.Placement.Devices {
		if _, ok := reqKeys[allocKey]; !ok {
			orphans = append(orphans, allocKey)
		}
	}
	slices.Sort(orphans)
	return current, orphans
}

func resolveUnitDevices(nodeName string, completedSpec UnitSpec, catalog map[string]node.DeviceCatalogEntry, containers []node.UnitContainerSpec) error {
	reqs, reqByName, err := parseDeviceRequests(completedSpec.Devices)
	if err != nil {
		return err
	}

	if completedSpec.Placement != nil && len(completedSpec.Placement.Devices) > 0 {
		for _, allocReq := range sortedKeys(completedSpec.Placement.Devices) {
			alloc := completedSpec.Placement.Devices[allocReq]
			if alloc.ForNode != completedSpec.Placement.Node {
				return fmt.Errorf("work: placement.devices.%s.forNode %q does not match placement.node %q: %w", allocReq, alloc.ForNode, completedSpec.Placement.Node, ErrDeviceAllocationNodeMismatch)
			}
		}
	}

	if len(reqs) == 0 {
		if completedSpec.Placement != nil && len(completedSpec.Placement.Devices) > 0 {
			return fmt.Errorf("work: placement.devices present without spec.devices: %w", ErrOrphanDeviceAllocation)
		}
		if completedSpec.Placement != nil && len(completedSpec.Placement.ForTopology.Fields) > 0 {
			return fmt.Errorf("work: placement.forTopology present without spec.deviceTopology: %w", ErrStaleDeviceAllocation)
		}
		return nil
	}

	if completedSpec.Placement == nil {
		return fmt.Errorf("work: unit has device requests without placement: %w", ErrUnallocatedDeviceRequest)
	}
	if nodeName == "" || completedSpec.Placement.Node != nodeName {
		return fmt.Errorf("work: placement.node %q does not match node %q: %w", completedSpec.Placement.Node, nodeName, ErrDeviceAllocationNodeMismatch)
	}

	for _, allocReq := range sortedKeys(completedSpec.Placement.Devices) {
		if _, ok := reqByName[allocReq]; !ok {
			return fmt.Errorf("work: placement.devices.%s has no matching spec.devices request: %w", allocReq, ErrOrphanDeviceAllocation)
		}
	}

	for _, req := range reqs {
		alloc, ok := completedSpec.Placement.Devices[req.name]
		if !ok {
			return fmt.Errorf("work: device request %q has no placement allocation: %w", req.name, ErrUnallocatedDeviceRequest)
		}
		if alloc.ForNode != nodeName || alloc.ForNode != completedSpec.Placement.Node {
			return fmt.Errorf("work: placement.devices.%s.forNode %q does not match node %q: %w", req.name, alloc.ForNode, nodeName, ErrDeviceAllocationNodeMismatch)
		}
		if !lkal.Equal(alloc.ForRequest, req.raw) {
			return fmt.Errorf("work: placement.devices.%s.forRequest does not match spec.devices.%s: %w", req.name, req.name, ErrStaleDeviceAllocation)
		}
		if int64(len(alloc.IDs)) != req.count {
			return fmt.Errorf("work: placement.devices.%s has %d ids, want count %d: %w", req.name, len(alloc.IDs), req.count, ErrDeviceAllocationCountMismatch)
		}
	}

	if !lkal.Equal(completedSpec.Placement.ForTopology, completedSpec.DeviceTopology) {
		return fmt.Errorf("work: placement.forTopology does not match spec.deviceTopology: %w", ErrStaleDeviceAllocation)
	}

	exclusiveOwner := make(map[string]string)
	for _, req := range reqs {
		if !req.exclusive {
			continue
		}
		alloc := completedSpec.Placement.Devices[req.name]
		for _, id := range alloc.IDs {
			if prev, exists := exclusiveOwner[id]; exists {
				return fmt.Errorf("work: exclusive device %q allocated to both %q and %q: %w", id, prev, req.name, ErrExclusiveDeviceConflict)
			}
			exclusiveOwner[id] = req.name
		}
	}
	for _, req := range reqs {
		alloc := completedSpec.Placement.Devices[req.name]
		for _, id := range alloc.IDs {
			if owner, isExcl := exclusiveOwner[id]; isExcl && owner != req.name {
				return fmt.Errorf("work: exclusive device %q from %q conflicts with %q: %w", id, owner, req.name, ErrExclusiveDeviceConflict)
			}
		}
	}

	cdiOwner := make(map[string]string, len(catalog))
	for _, id := range sortedKeys(catalog) {
		cdiName := catalog[id].CDIName
		if cdiName == "" {
			continue
		}
		if prev, dup := cdiOwner[cdiName]; dup {
			return fmt.Errorf("work: catalog entries %q and %q share cdiName %q: %w", prev, id, cdiName, ErrInvalidCatalogEntry)
		}
		cdiOwner[cdiName] = id
	}

	resolvedByReq := make(map[string][]string, len(reqs))
	for _, req := range reqs {
		alloc := completedSpec.Placement.Devices[req.name]
		resolved := make([]string, 0, len(alloc.IDs))
		for _, id := range alloc.IDs {
			entry, ok := catalog[id]
			if !ok {
				return fmt.Errorf("work: device request %q references unknown catalog id %q: %w", req.name, id, ErrUnknownDeviceID)
			}
			if entry.Class == "" || !isValidRFC1123Label(entry.Class) || !node.IsQualifiedCDIDevice(entry.CDIName) {
				return fmt.Errorf("work: catalog entry %q invalid (class=%q, cdiName=%q): %w", id, entry.Class, entry.CDIName, ErrInvalidCatalogEntry)
			}
			if entry.Class != req.class {
				return fmt.Errorf("work: catalog device %q has class %q, request %q wants %q: %w", id, entry.Class, req.name, req.class, ErrDeviceClassMismatch)
			}
			resolved = append(resolved, entry.CDIName)
		}
		resolvedByReq[req.name] = resolved
	}

	for i := range containers {
		cname := containers[i].Name
		seenCDI := make(map[string]struct{})
		var cdiDevices []string
		for _, req := range reqs {
			if !slices.Contains(req.containers, cname) {
				continue
			}
			for _, cdiName := range resolvedByReq[req.name] {
				if _, dup := seenCDI[cdiName]; dup {
					return fmt.Errorf("work: container %q resolved duplicate CDI device %q: %w", cname, cdiName, ErrDuplicateResolvedDevice)
				}
				seenCDI[cdiName] = struct{}{}
				cdiDevices = append(cdiDevices, cdiName)
			}
		}
		if len(cdiDevices) > 0 {
			containers[i].CDIDevices = cdiDevices
		}
	}
	return nil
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
	case lifecycle.PhaseRollingBack, lifecycle.PhaseTeardownFailed:
		return PhaseFailed
	case lifecycle.PhaseStopping, lifecycle.PhaseStopped:
		if st.Failed {
			return PhaseFailed
		}
		if st.AllCleanExited() {
			return PhaseSucceeded
		}
		for _, c := range st.Containers {
			if !c.TaskRunning && c.HasExited && c.LastExitCode != 0 {
				return PhaseFailed
			}
		}
		if st.HasExited && st.LastExitCode != 0 {
			return PhaseFailed
		}
		return PhaseStopped
	default:
		return PhasePending
	}
}

// ProjectContainerStatuses deterministically projects per-container lifecycle slots
// onto work.nayutar/unit status/containers entries keyed by ordered container names.
func ProjectContainerStatuses(st lifecycle.State, names []string) map[string]ContainerStatus {
	n := min(len(names), len(st.Containers))
	if n == 0 {
		return nil
	}
	out := make(map[string]ContainerStatus, n)
	for i := range n {
		slot := st.Containers[i]
		switch {
		case slot.TaskRunning:
			out[names[i]] = ContainerStatus{State: ContainerStateRunning}
		case slot.HasExited:
			code := int64(slot.LastExitCode)
			out[names[i]] = ContainerStatus{State: ContainerStateExited, LastExitCode: &code}
		default:
			out[names[i]] = ContainerStatus{State: ContainerStatePending}
		}
	}
	return out
}

// IsPlacementEligible reports whether c is ready, not marked evictable, not cordoned,
// and carries a valid RFC 1123 label name matching unit.schema.lkal's spec/placement/node grammar.
func IsPlacementEligible(c NodeCandidate) bool {
	return c.State == detector.StateReady && !c.Evictable && !c.Cordoned && isValidRFC1123Label(c.Name)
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
// eligible node (State == detector.StateReady && !Evictable && !Cordoned with a valid
// RFC 1123 label name) from nodes. Selection is pure, order-independent over nodes, and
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

// isValidRFC1123Label checks the lowercase RFC 1123 label grammar [a-z0-9]([a-z0-9-]*[a-z0-9])? (1..63).
func isValidRFC1123Label(s string) bool {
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
