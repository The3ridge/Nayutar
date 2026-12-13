package controller

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	maxWorkloadNameLen  = 59
	maxWorkloadReplicas = 1000
)

// DesiredWorkload is the frozen desired workload state used by convergence rank and predicates.
type DesiredWorkload struct {
	Name       string
	UID        string
	Generation int64
	Spec       work.WorkloadSpec
}

// CollectOwnedUnits filters units to those owned by workloadName, keeps the last entry
// per duplicate Name, and returns them sorted lexicographically by Name.
func CollectOwnedUnits(workloadName string, units []UnitItem) []UnitItem {
	ownerRef := lkal.Ref{work.QualifiedWorkload, workloadName}
	byName := make(map[string]UnitItem)
	names := make([]string, 0)
	for _, u := range units {
		if !slices.Equal(u.Spec.Owner, ownerRef) {
			continue
		}
		if _, dup := byName[u.Name]; !dup {
			names = append(names, u.Name)
		}
		byName[u.Name] = u
	}
	slices.Sort(names)
	out := make([]UnitItem, len(names))
	for i, n := range names {
		out[i] = byName[n]
	}
	return out
}

// WorkloadSpecsEqual reports whether a and b have identical fields without applying schema defaults,
// matching the Lean model's structural equality on WorkloadSpec.
func WorkloadSpecsEqual(a, b work.WorkloadSpec) bool {
	return a.Replicas == b.Replicas &&
		refMapEqual(a.Refs, b.Refs) &&
		unitTemplatesExactEqual(a.Template, b.Template)
}

// NodeCandidatesEqual reports whether a and b contain identical node candidates in identical order.
func NodeCandidatesEqual(a, b []work.NodeCandidate) bool {
	return slices.Equal(a, b)
}

// WorkloadSpecRank computes 2 * (absentDesiredCount + sum_u leafDiffCount(desiredSpec, u.Spec) + surplusCount + staleOwnerCount)
// projected onto CollectOwnedUnits(desired.Name, units). Negative Replicas is clamped to 0.
// Current-incarnation owned units (u.Spec.OwnerUID == desired.UID) contribute to absentDesired/leafDiff/surplus;
// stale-incarnation units (u.Spec.OwnerUID != desired.UID) contribute to staleOwnerCount.
// Callers must pass schema-default-completed (store-originated or schema.Complete'd) templates;
// uncompleted Devices/DeviceTopology or future defaulted fields are compared verbatim as opaque
// (path, val) leaf pairs without default normalization.
func WorkloadSpecRank(desired DesiredWorkload, units []UnitItem) int {
	allOwned := CollectOwnedUnits(desired.Name, units)
	currentOwned := make([]UnitItem, 0, len(allOwned))
	byName := make(map[string]UnitItem, len(allOwned))
	staleCount := 0
	for _, u := range allOwned {
		if u.Spec.OwnerUID == desired.UID {
			currentOwned = append(currentOwned, u)
			byName[u.Name] = u
		} else {
			staleCount++
		}
	}
	replicas := clampNonNegReplicas(desired.Spec.Replicas)
	desiredSpec := work.UnitSpecFromTemplate(
		lkal.Ref{work.QualifiedWorkload, desired.Name},
		desired.Spec.Template,
		desired.Spec.Refs,
		nil,
	)
	desiredSpec.OwnerUID = desired.UID
	desiredNames := make(map[string]struct{}, replicas)
	absentDesired := 0
	leafDiffs := 0
	for i := range replicas {
		name := UnitName(desired.Name, i)
		desiredNames[name] = struct{}{}
		u, ok := byName[name]
		if !ok {
			absentDesired++
			continue
		}
		leafDiffs += leafDiffCount(desiredSpec, u.Spec)
	}
	surplus := 0
	for _, u := range currentOwned {
		if _, keep := desiredNames[u.Name]; !keep {
			surplus++
		}
	}
	return 2 * (absentDesired + leafDiffs + surplus + staleCount)
}

// AbsentWorkloadSpecRank computes 2 * |{u in CollectOwnedUnits(workloadName, units)}|,
// measuring remaining orphan units for a deleted workload.
func AbsentWorkloadSpecRank(workloadName string, units []UnitItem) int {
	return 2 * len(CollectOwnedUnits(workloadName, units))
}

// ProjectedAbsentWorkloadMatched reports whether no unit referencing workloadName remains.
func ProjectedAbsentWorkloadMatched(workloadName string, units []UnitItem) bool {
	return AbsentWorkloadSpecRank(workloadName, units) == 0
}

func leafDiffCount(desired, current work.UnitSpec) int {
	diff := 0
	if !slices.Equal(desired.Owner, current.Owner) {
		diff++
	}
	if desired.OwnerUID != current.OwnerUID {
		diff++
	}
	if effRuntimeClass(desired.RuntimeClass) != effRuntimeClass(current.RuntimeClass) {
		diff++
	}
	if effRestart(desired.Restart) != effRestart(current.Restart) {
		diff++
	}
	if effInt64(desired.StopGraceMs, defaultStopGraceMs) != effInt64(current.StopGraceMs, defaultStopGraceMs) {
		diff++
	}
	if effInt64(desired.BackoffBaseMs, defaultBackoffBaseMs) != effInt64(current.BackoffBaseMs, defaultBackoffBaseMs) {
		diff++
	}
	if effInt64(desired.BackoffMaxMs, defaultBackoffMaxMs) != effInt64(current.BackoffMaxMs, defaultBackoffMaxMs) {
		diff++
	}
	if effInt64(desired.BackoffResetMs, defaultBackoffResetMs) != effInt64(current.BackoffResetMs, defaultBackoffResetMs) {
		diff++
	}
	diff += containerMapLeafDiff(desired.Containers, current.Containers)
	diff += opaqueRecordLeafDiff(desired.Devices, current.Devices)
	diff += opaqueRecordLeafDiff(desired.DeviceTopology, current.DeviceTopology)
	diff += refMapLeafDiff(desired.Refs, current.Refs)
	return diff
}

func desiredMountLeafCount(m work.Mount) int {
	n := 3
	if len(m.Options) > 0 {
		n++
	}
	return n
}

func extraMountLeafCount(m work.Mount) int {
	n := 2
	if effMountType(m.Type) != defaultMountType {
		n++
	}
	if len(m.Options) > 0 {
		n++
	}
	return n
}

func mountMapLeafDiff(desired, current map[string]work.Mount) int {
	diff := 0
	for k, dm := range desired {
		cm, ok := current[k]
		if !ok {
			diff += desiredMountLeafCount(dm)
			continue
		}
		if dm.Source != cm.Source {
			diff++
		}
		if dm.Destination != cm.Destination {
			diff++
		}
		if effMountType(dm.Type) != effMountType(cm.Type) {
			diff++
		}
		if !slices.Equal(dm.Options, cm.Options) {
			diff++
		}
	}
	for k, cm := range current {
		if _, ok := desired[k]; !ok {
			diff += extraMountLeafCount(cm)
		}
	}
	return diff
}

func desiredContainerLeafCount(c work.ContainerSpec) int {
	n := 2
	if len(c.Command) > 0 {
		n++
	}
	if len(c.Args) > 0 {
		n++
	}
	n += len(c.Env)
	for _, m := range c.Mounts {
		n += desiredMountLeafCount(m)
	}
	if c.WorkingDir != "" {
		n++
	}
	return n
}

func extraContainerLeafCount(c work.ContainerSpec) int {
	n := 2
	if len(c.Command) > 0 {
		n++
	}
	if len(c.Args) > 0 {
		n++
	}
	n += len(c.Env)
	for _, m := range c.Mounts {
		n += extraMountLeafCount(m)
	}
	if c.WorkingDir != "" {
		n++
	}
	return n
}

func containerLeafDiff(desired, current work.ContainerSpec) int {
	diff := 0
	if desired.Order != current.Order {
		diff++
	}
	if desired.Image != current.Image {
		diff++
	}
	if !slices.Equal(desired.Command, current.Command) {
		diff++
	}
	if !slices.Equal(desired.Args, current.Args) {
		diff++
	}
	diff += stringMapLeafDiff(desired.Env, current.Env)
	diff += mountMapLeafDiff(desired.Mounts, current.Mounts)
	if desired.WorkingDir != current.WorkingDir {
		diff++
	}
	return diff
}

func containerMapLeafDiff(desired, current map[string]work.ContainerSpec) int {
	diff := 0
	for name, dc := range desired {
		cc, ok := current[name]
		if !ok {
			diff += desiredContainerLeafCount(dc)
			continue
		}
		diff += containerLeafDiff(dc, cc)
	}
	for name, cc := range current {
		if _, ok := desired[name]; !ok {
			diff += extraContainerLeafCount(cc)
		}
	}
	return diff
}

func stringMapLeafDiff(desired, current map[string]string) int {
	diff := 0
	for k, dv := range desired {
		if cv, ok := current[k]; !ok || cv != dv {
			diff++
		}
	}
	for k := range current {
		if _, ok := desired[k]; !ok {
			diff++
		}
	}
	return diff
}

func refMapLeafDiff(desired, current map[string]lkal.Ref) int {
	diff := 0
	for k, dv := range desired {
		if cv, ok := current[k]; !ok || !slices.Equal(dv, cv) {
			diff++
		}
	}
	for k := range current {
		if _, ok := desired[k]; !ok {
			diff++
		}
	}
	return diff
}

func opaqueLeafPathKey(path []string) string {
	var b strings.Builder
	for _, seg := range path {
		b.WriteString(strconv.Itoa(len(seg)))
		b.WriteByte(':')
		b.WriteString(seg)
	}
	return b.String()
}

func flattenOpaqueLeaves(rec lkal.Record) map[string]lkal.Value {
	if len(rec.Fields) == 0 {
		return nil
	}
	out := make(map[string]lkal.Value)
	var walk func(prefix []string, r lkal.Record)
	walk = func(prefix []string, r lkal.Record) {
		for _, f := range r.Fields {
			next := append(prefix, f.Key)
			if sub, ok := f.Value.(lkal.Record); ok {
				walk(next, sub)
				continue
			}
			out[opaqueLeafPathKey(next)] = f.Value
		}
	}
	walk(nil, rec)
	return out
}

func opaqueRecordLeafDiff(desired, current lkal.Record) int {
	des := flattenOpaqueLeaves(desired)
	cur := flattenOpaqueLeaves(current)
	diff := 0
	for k, dv := range des {
		if cv, ok := cur[k]; !ok || !lkal.Equal(dv, cv) {
			diff++
		}
	}
	for k := range cur {
		if _, ok := des[k]; !ok {
			diff++
		}
	}
	return diff
}

// WorkloadStatusBad returns 0 when wl.Status matches the baseline workload reconciler's
// desired status over current-incarnation owned units (with stale-UID orphans counted as specChanged),
// and 1 otherwise. Negative Replicas is clamped to 0.
func WorkloadStatusBad(tenant string, wl WorkloadItem, units []UnitItem) int {
	_ = tenant
	allOwned := CollectOwnedUnits(wl.Name, units)
	owned := make([]UnitItem, 0, len(allOwned))
	byName := make(map[string]UnitItem, len(allOwned))
	staleCount := 0
	for _, u := range allOwned {
		if u.Spec.OwnerUID == wl.UID {
			owned = append(owned, u)
			byName[u.Name] = u
		} else {
			staleCount++
		}
	}
	replicas := clampNonNegReplicas(wl.Spec.Replicas)
	desiredSpec := work.UnitSpecFromTemplate(
		lkal.Ref{work.QualifiedWorkload, wl.Name},
		wl.Spec.Template,
		wl.Spec.Refs,
		nil,
	)
	desiredSpec.OwnerUID = wl.UID
	desiredNames := make(map[string]struct{}, replicas)
	specChanged := staleCount > 0
	var readyCount int64
	for i := range replicas {
		name := UnitName(wl.Name, i)
		desiredNames[name] = struct{}{}
		existing, ok := byName[name]
		if !ok || !unitOwnedSpecMatches(desiredSpec, existing.Spec) {
			specChanged = true
			continue
		}
		if existing.Status.Phase == work.PhaseRunning {
			readyCount++
		}
	}
	if !specChanged {
		for _, u := range owned {
			if _, keep := desiredNames[u.Name]; !keep {
				specChanged = true
				break
			}
		}
	}
	desiredUnits := int64(replicas)
	currentUnits := int64(len(owned))
	settled := !specChanged && currentUnits == desiredUnits && readyCount == desiredUnits
	readyCond := work.Condition{State: "false", Reason: "Reconciling"}
	progCond := work.Condition{State: "true", Reason: "Reconciling"}
	if settled {
		readyCond = work.Condition{State: "true", Reason: "Available"}
		progCond = work.Condition{State: "false", Reason: "Settled"}
	}
	desiredStatus := work.WorkloadStatus{
		ObservedGeneration: wl.Generation,
		DesiredUnits:       desiredUnits,
		CurrentUnits:       currentUnits,
		ReadyUnits:         readyCount,
		Conditions: map[string]work.Condition{
			work.ConditionReady:       readyCond,
			work.ConditionProgressing: progCond,
		},
	}
	if wl.HasStatus && workloadStatusMatches(desiredStatus, wl.Status) {
		return 0
	}
	return 1
}

// WorkloadRank returns WorkloadSpecRank(desired, units) + WorkloadStatusBad(tenant, wl, units).
func WorkloadRank(tenant string, desired DesiredWorkload, wl WorkloadItem, units []UnitItem) int {
	return WorkloadSpecRank(desired, units) + WorkloadStatusBad(tenant, wl, units)
}

// ProjectedWorkloadStoreWellFormed checks ClusterConfig and StoreWellFormed projected onto wl
// and units owned by expectedWorkloadName, enforcing duplicate-name rejection before dedup.
func ProjectedWorkloadStoreWellFormed(expectedTenant, expectedWorkloadName string, storeRev int64, tenant string, wl WorkloadItem, units []UnitItem) bool {
	if keyspace.ValidateTenant(expectedTenant) != nil {
		return false
	}
	if keyspace.ValidateName(expectedWorkloadName) != nil || len(expectedWorkloadName) > maxWorkloadNameLen {
		return false
	}
	if tenant != expectedTenant || wl.Name != expectedWorkloadName {
		return false
	}
	if wl.UID == "" {
		return false
	}
	if wl.Revision < 1 || wl.Revision > storeRev {
		return false
	}
	if !validWorkloadSpec(wl.Spec) {
		return false
	}
	ownerRef := lkal.Ref{work.QualifiedWorkload, expectedWorkloadName}
	seen := make(map[string]struct{})
	for _, u := range units {
		if !slices.Equal(u.Spec.Owner, ownerRef) {
			continue
		}
		if _, dup := seen[u.Name]; dup {
			return false
		}
		seen[u.Name] = struct{}{}
		if u.UID == "" {
			return false
		}
		if u.Revision < 1 || u.Revision > storeRev {
			return false
		}
		if !validUnitOwnedSpec(u.Spec) {
			return false
		}
		if keyspace.ValidateName(u.Name) != nil {
			return false
		}
	}
	return true
}

// ProjectedWorkloadMatched reports whether wl and its owned units satisfy ProjectedWorkloadStoreWellFormed,
// match desired name, generation, and exact spec, and have WorkloadRank == 0.
func ProjectedWorkloadMatched(expectedTenant string, storeRev int64, tenant string, desired DesiredWorkload, wl WorkloadItem, units []UnitItem) bool {
	if !ProjectedWorkloadStoreWellFormed(expectedTenant, desired.Name, storeRev, tenant, wl, units) {
		return false
	}
	return wl.Name == desired.Name &&
		wl.UID == desired.UID &&
		wl.Generation == desired.Generation &&
		WorkloadSpecsEqual(wl.Spec, desired.Spec) &&
		WorkloadRank(tenant, desired, wl, units) == 0
}

// PlacementSpecRank returns 2 * count(unitPlacementSpecBad(nodes, u)) over all units passed in.
func PlacementSpecRank(nodes []work.NodeCandidate, units []UnitItem) int {
	bad := 0
	for _, u := range units {
		if unitPlacementSpecBad(nodes, u) {
			bad++
		}
	}
	return 2 * bad
}

func unitPlacementEvictDevices(nodes []work.NodeCandidate, u UnitItem) bool {
	if u.Spec.Placement == nil {
		return false
	}
	return work.ShouldEvictPlacement(u.Spec.Placement.Node, nodes) && len(u.Spec.Placement.Devices) > 0
}

// PlacementSpecMeasure returns PlacementSpecRank(nodes, units) plus the count of units
// placed on an evictable node with non-empty placement device allocations.
func PlacementSpecMeasure(nodes []work.NodeCandidate, units []UnitItem) int {
	extra := 0
	for _, u := range units {
		if unitPlacementEvictDevices(nodes, u) {
			extra++
		}
	}
	return PlacementSpecRank(nodes, units) + extra
}

// PlacementStatusRank returns count(unitPlacementStatusBad(nodes, u)) over all units passed in.
func PlacementStatusRank(nodes []work.NodeCandidate, units []UnitItem) int {
	bad := 0
	for _, u := range units {
		if unitPlacementStatusBad(nodes, u) {
			bad++
		}
	}
	return bad
}

// PlacementRank returns PlacementSpecRank(nodes, units) + PlacementStatusRank(nodes, units)
// over all units passed in.
func PlacementRank(nodes []work.NodeCandidate, units []UnitItem) int {
	return PlacementSpecRank(nodes, units) + PlacementStatusRank(nodes, units)
}

// ProjectedPlacementMatched reports whether storeNodes equals desiredNodes in exact order
// and PlacementRank(desiredNodes, CollectOwnedUnits(workloadName, units)) == 0.
func ProjectedPlacementMatched(workloadName string, desiredNodes, storeNodes []work.NodeCandidate, units []UnitItem) bool {
	return NodeCandidatesEqual(storeNodes, desiredNodes) &&
		PlacementRank(desiredNodes, CollectOwnedUnits(workloadName, units)) == 0
}

func clampNonNegReplicas(r int64) int {
	if r <= 0 {
		return 0
	}
	return int(r)
}

func validRuntimeClass(r string) bool {
	if r == "" {
		return true
	}
	if len(r) > 63 {
		return false
	}
	for i := range len(r) {
		b := r[i]
		if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
			continue
		}
		if b == '-' && i > 0 && i < len(r)-1 {
			continue
		}
		return false
	}
	return true
}

func validRestartPolicy(r string) bool {
	return r == "" || r == "never" || r == "onFailure" || r == "always"
}

func validUnitTemplate(t work.UnitTemplate) bool {
	if !validRuntimeClass(t.RuntimeClass) || !validRestartPolicy(t.Restart) {
		return false
	}
	ordered, err := work.OrderedContainers(t.Containers)
	if err != nil {
		return false
	}
	for _, oc := range ordered {
		c := oc.Spec
		if c.Image == "" {
			return false
		}
		for _, m := range c.Mounts {
			if m.Source == "" || m.Destination == "" {
				return false
			}
		}
	}
	return true
}

func validSpecMapKeys(t work.UnitTemplate, refs map[string]lkal.Ref) bool {
	for name, c := range t.Containers {
		if !ownership.ValidSeg(name) {
			return false
		}
		for k := range c.Env {
			if !ownership.ValidSeg(k) {
				return false
			}
		}
		for k := range c.Mounts {
			if !ownership.ValidSeg(k) {
				return false
			}
		}
	}
	for k := range refs {
		if !ownership.ValidSeg(k) {
			return false
		}
	}
	return validRecordLeafPaths(t.Devices, 2) && validRecordLeafPaths(t.DeviceTopology, 2)
}

func validRecordLeafPaths(rec lkal.Record, prefixLen int) bool {
	for _, f := range rec.Fields {
		if !ownership.ValidSeg(f.Key) {
			return false
		}
		nextLen := prefixLen + 1
		if nextLen > ownership.MaxPathDepth+1 {
			return false
		}
		if sub, isRec := f.Value.(lkal.Record); isRec {
			if !validRecordLeafPaths(sub, nextLen) {
				return false
			}
		}
	}
	return true
}

func validWorkloadSpec(sp work.WorkloadSpec) bool {
	return sp.Replicas >= 0 && sp.Replicas <= maxWorkloadReplicas &&
		validUnitTemplate(sp.Template) &&
		validSpecMapKeys(sp.Template, sp.Refs)
}

func validUnitOwnedSpec(us work.UnitSpec) bool {
	tmpl := us.UnitTemplate()
	return validUnitTemplate(tmpl) &&
		validSpecMapKeys(tmpl, us.Refs)
}

func optInt64Equal(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func exactMountMapEqual(a, b map[string]work.Mount) bool {
	if len(a) != len(b) {
		return false
	}
	for k, am := range a {
		bm, ok := b[k]
		if !ok {
			return false
		}
		if am.Source != bm.Source || am.Destination != bm.Destination ||
			am.Type != bm.Type || !slices.Equal(am.Options, bm.Options) {
			return false
		}
	}
	return true
}

func exactContainerMapEqual(a, b map[string]work.ContainerSpec) bool {
	if len(a) != len(b) {
		return false
	}
	for k, ac := range a {
		bc, ok := b[k]
		if !ok {
			return false
		}
		if ac.Order != bc.Order ||
			ac.Image != bc.Image ||
			ac.WorkingDir != bc.WorkingDir ||
			!slices.Equal(ac.Command, bc.Command) ||
			!slices.Equal(ac.Args, bc.Args) ||
			!stringMapEqual(ac.Env, bc.Env) ||
			!exactMountMapEqual(ac.Mounts, bc.Mounts) {
			return false
		}
	}
	return true
}

func unitTemplatesExactEqual(a, b work.UnitTemplate) bool {
	return exactContainerMapEqual(a.Containers, b.Containers) &&
		a.RuntimeClass == b.RuntimeClass &&
		a.Restart == b.Restart &&
		optInt64Equal(a.StopGraceMs, b.StopGraceMs) &&
		optInt64Equal(a.BackoffBaseMs, b.BackoffBaseMs) &&
		optInt64Equal(a.BackoffMaxMs, b.BackoffMaxMs) &&
		optInt64Equal(a.BackoffResetMs, b.BackoffResetMs) &&
		lkal.Equal(a.Devices, b.Devices) &&
		lkal.Equal(a.DeviceTopology, b.DeviceTopology)
}

func unitPlacementSpecBad(nodes []work.NodeCandidate, u UnitItem) bool {
	if u.Spec.Placement == nil {
		if len(u.Spec.Devices.Fields) > 0 {
			return false
		}
		_, ok := work.SelectPlacementNode(u.Name, nodes)
		return ok
	}
	if work.ShouldEvictPlacement(u.Spec.Placement.Node, nodes) {
		return true
	}
	hasDevices := len(u.Spec.Devices.Fields) > 0
	current, orphans := work.DeviceAllocationState(u.Spec)
	if hasDevices && !current {
		return true
	}
	return len(orphans) > 0 || (len(u.Spec.DeviceTopology.Fields) == 0 && len(u.Spec.Placement.ForTopology.Fields) > 0)
}

func unitPlacementStatusBad(nodes []work.NodeCandidate, u UnitItem) bool {
	var (
		wantScheduled work.Condition
		wantEvicted   work.Condition
		hasEvicted    bool
	)
	hasDevices := len(u.Spec.Devices.Fields) > 0
	if u.Spec.Placement == nil {
		if hasDevices {
			wantScheduled = work.Condition{State: "false", Reason: "DeviceSchedulingUnsupported"}
		} else if _, ok := work.SelectPlacementNode(u.Name, nodes); ok {
			wantScheduled = work.Condition{State: "true", Reason: "Placed"}
			wantEvicted = work.Condition{State: "false", Reason: "Healthy"}
			hasEvicted = true
		} else {
			wantScheduled = work.Condition{State: "false", Reason: "Unschedulable"}
		}
	} else if work.ShouldEvictPlacement(u.Spec.Placement.Node, nodes) {
		if hasDevices {
			wantScheduled = work.Condition{State: "false", Reason: "DeviceSchedulingUnsupported"}
			wantEvicted = work.Condition{State: "true", Reason: "NodeEvicted"}
			hasEvicted = true
		} else if len(u.Spec.Placement.Devices) > 0 {
			wantScheduled = work.Condition{State: "false", Reason: "Unschedulable"}
			wantEvicted = work.Condition{State: "true", Reason: "NodeEvicted"}
			hasEvicted = true
		} else if _, ok := work.SelectPlacementNode(u.Name, nodes); ok {
			wantScheduled = work.Condition{State: "true", Reason: "Placed"}
			wantEvicted = work.Condition{State: "true", Reason: "ReassignedAfterEviction"}
			hasEvicted = true
		} else {
			wantScheduled = work.Condition{State: "false", Reason: "Unschedulable"}
			wantEvicted = work.Condition{State: "true", Reason: "NodeEvicted"}
			hasEvicted = true
		}
	} else {
		current, _ := work.DeviceAllocationState(u.Spec)
		if hasDevices && !current {
			wantScheduled = work.Condition{State: "false", Reason: "DeviceSchedulingUnsupported"}
		} else {
			wantScheduled = work.Condition{State: "true", Reason: "Placed"}
			wantEvicted = work.Condition{State: "false", Reason: "Healthy"}
			hasEvicted = true
		}
	}
	if !conditionMatches(u.Status.Conditions, work.ConditionScheduled, wantScheduled) {
		return true
	}
	return hasEvicted && !conditionMatches(u.Status.Conditions, work.ConditionEvicted, wantEvicted)
}
