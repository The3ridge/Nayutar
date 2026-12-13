package controller

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	defaultRuntimeClass   = work.DefaultRuntimeClass
	defaultRestart        = "onFailure"
	defaultStopGraceMs    = int64(10000)
	defaultBackoffBaseMs  = int64(1000)
	defaultBackoffMaxMs   = int64(300000)
	defaultBackoffResetMs = int64(60000)
	defaultMountType      = "bind"
)

// UnitName returns the deterministic child unit name for workloadName at replica index i.
func UnitName(workloadName string, index int) string {
	return workloadName + "-" + strconv.Itoa(index)
}

// ReconcileWorkload computes the deterministic declarative actions needed to converge
// child work.nayutar/unit objects and work.nayutar/workload status toward snap.Workload,
// or collect orphan child units via ActionDeleteOrphan when snap.Workload == nil or
// when existing units carry a stale spec/ownerUid.
// It touches only the 12 parent-owned unit spec rules (spec/owner, spec/ownerUid,
// spec/containers/**, spec/runtimeClass, spec/restart, spec/stopGraceMs,
// spec/backoffBaseMs, spec/backoffMaxMs, spec/backoffResetMs, spec/devices/**,
// spec/deviceTopology/**, spec/refs/**), emitting ActionApply for absent units,
// ActionApplyExact for existing divergent units, ActionDelete for surplus current-incarnation
// units, and ActionDeleteOrphan for absent-parent or stale-UID orphan units, never emitting
// spec/placement or unit status writes.
//
// Callers must pass schema-default-completed (store-originated or schema.Complete'd)
// workload and unit templates; uncompleted Devices/DeviceTopology or future defaulted
// fields are not normalized as equivalent.
func ReconcileWorkload(snap WorkloadSnapshot) ([]Action, error) {
	if err := keyspace.ValidateTenant(snap.Tenant); err != nil {
		return nil, fmt.Errorf("controller: invalid tenant %q: %w", snap.Tenant, err)
	}
	if err := keyspace.ValidateName(snap.WorkloadName); err != nil {
		return nil, fmt.Errorf("controller: invalid workload name %q: %w", snap.WorkloadName, err)
	}

	ownerRef := lkal.Ref{work.QualifiedWorkload, snap.WorkloadName}
	allOwned := CollectOwnedUnits(snap.WorkloadName, snap.Units)

	if snap.Workload == nil {
		actions := make([]Action, 0, len(allOwned))
		for _, u := range allOwned {
			actions = append(actions, Action{
				Kind:        ActionDeleteOrphan,
				Tenant:      snap.Tenant,
				Object:      keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: u.Name},
				ExpectedRev: u.Revision,
				ExpectedUID: u.UID,
			})
		}
		return actions, nil
	}

	wl := *snap.Workload
	if wl.Name != snap.WorkloadName {
		return nil, fmt.Errorf("controller: workload name %q does not match snapshot workloadName %q", wl.Name, snap.WorkloadName)
	}
	if wl.UID == "" {
		return nil, fmt.Errorf("controller: workload %q missing meta/uid", wl.Name)
	}
	if wl.Spec.Replicas < 0 {
		return nil, fmt.Errorf("controller: workload %q replicas %d must be >= 0", wl.Name, wl.Spec.Replicas)
	}

	desiredUnitSpec := work.UnitSpecFromTemplate(ownerRef, wl.Spec.Template, wl.Spec.Refs, nil)
	desiredUnitSpec.OwnerUID = wl.UID
	desiredUnitSpecRec, err := work.EncodeUnitSpec(desiredUnitSpec)
	if err != nil {
		return nil, fmt.Errorf("controller: encode desired unit spec for workload %q: %w", wl.Name, err)
	}

	// Partition units referencing ownerRef into current-incarnation owned and stale-UID orphans.
	owned := make(map[string]UnitItem)
	ownedNames := make([]string, 0)
	staleOwned := make(map[string]UnitItem)
	staleOwnedNames := make([]string, 0)
	for _, u := range allOwned {
		if u.Spec.OwnerUID == wl.UID {
			owned[u.Name] = u
			ownedNames = append(ownedNames, u.Name)
		} else {
			staleOwned[u.Name] = u
			staleOwnedNames = append(staleOwnedNames, u.Name)
		}
	}

	desiredSet := make(map[string]struct{}, int(wl.Spec.Replicas))
	actions := make([]Action, 0)
	specChanged := false
	var readyCount int64

	// 1. Ensure each desired child unit exists and matches the parent-owned spec subtree.
	// Suppress CreateOnly Apply while a stale-UID orphan still occupies uName.
	for i := range int(wl.Spec.Replicas) {
		uName := UnitName(wl.Name, i)
		desiredSet[uName] = struct{}{}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: uName}

		if _, isStale := staleOwned[uName]; isStale {
			specChanged = true
			continue
		}

		existing, exists := owned[uName]
		if !exists {
			specCopy := desiredUnitSpecRec
			actions = append(actions, Action{
				Kind:        ActionApply,
				Tenant:      snap.Tenant,
				Object:      uObj,
				ExpectedRev: 0,
				Spec:        &specCopy,
			})
			specChanged = true
			continue
		}

		matches := unitOwnedSpecMatches(desiredUnitSpec, existing.Spec)
		if !matches {
			specCopy := desiredUnitSpecRec
			actions = append(actions, Action{
				Kind:        ActionApplyExact,
				Tenant:      snap.Tenant,
				Object:      uObj,
				ExpectedRev: existing.Revision,
				Spec:        &specCopy,
			})
			specChanged = true
		} else if existing.Status.Phase == work.PhaseRunning {
			readyCount++
		}
	}

	// 2. Delete surplus current-incarnation owned units in deterministic ascending name order.
	for _, uName := range ownedNames {
		if _, keep := desiredSet[uName]; keep {
			continue
		}
		u := owned[uName]
		actions = append(actions, Action{
			Kind:        ActionDelete,
			Tenant:      snap.Tenant,
			Object:      keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: uName},
			ExpectedRev: u.Revision,
			ExpectedUID: u.UID,
		})
		specChanged = true
	}

	// 3. Collect stale-UID orphan units in deterministic ascending name order without adoption.
	for _, uName := range staleOwnedNames {
		u := staleOwned[uName]
		actions = append(actions, Action{
			Kind:        ActionDeleteOrphan,
			Tenant:      snap.Tenant,
			Object:      keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: uName},
			ExpectedRev: u.Revision,
			ExpectedUID: u.UID,
		})
		specChanged = true
	}

	// 4. Reconcile workload status counters and Ready/Progressing conditions.
	failReasons := normalizeFailureReasons(snap.SpecFailureReasons)
	desiredUnits := wl.Spec.Replicas
	currentUnits := int64(len(ownedNames))
	settled := !specChanged && len(failReasons) == 0 && currentUnits == desiredUnits && readyCount == desiredUnits
	readyState, readyReason := "false", "Reconciling"
	progState, progReason := "true", "Reconciling"
	if settled {
		readyState, readyReason = "true", "Available"
		progState, progReason = "false", "Settled"
	}

	conds := map[string]work.Condition{
		work.ConditionReady:       {State: readyState, Reason: readyReason},
		work.ConditionProgressing: {State: progState, Reason: progReason},
	}
	if len(failReasons) > 0 {
		conds[ConditionUnitsReconciled] = work.Condition{
			State:  "false",
			Reason: strings.Join(failReasons, ","),
		}
	}

	desiredStatus := work.WorkloadStatus{
		ObservedGeneration: wl.Generation,
		DesiredUnits:       desiredUnits,
		CurrentUnits:       currentUnits,
		ReadyUnits:         readyCount,
		Conditions:         conds,
	}

	if !wl.HasStatus || !workloadStatusMatches(desiredStatus, wl.Status) {
		statusRec, err := work.EncodeWorkloadStatus(desiredStatus)
		if err != nil {
			return nil, fmt.Errorf("controller: encode workload %q status: %w", wl.Name, err)
		}
		actions = append(actions, Action{
			Kind:        ActionUpdateStatus,
			Tenant:      snap.Tenant,
			Object:      keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: wl.Name},
			ExpectedRev: wl.Revision,
			Status:      &statusRec,
		})
	}

	return actions, nil
}

// unitOwnedSpecMatches reports whether current's parent-owned fields (owner, ownerUid, unit template, refs)
// equal desired, ignoring spec/placement and normalizing unit-template and mount defaults.
func unitOwnedSpecMatches(desired, current work.UnitSpec) bool {
	if !slices.Equal(desired.Owner, current.Owner) {
		return false
	}
	if desired.OwnerUID != current.OwnerUID {
		return false
	}
	if !refMapEqual(desired.Refs, current.Refs) {
		return false
	}
	return TemplateEquivalent(desired.UnitTemplate(), current.UnitTemplate())
}

// TemplateEquivalent reports whether a and b describe the same unit template.
// Callers must pass schema-default-completed (store-originated or schema.Complete'd)
// templates: Devices and DeviceTopology (and any future defaulted fields) are compared
// verbatim with lkal.Equal and uncompleted values are not treated as equivalent.
// The seven legacy template and mount eff* normalizations are frozen for Lean model parity.
func TemplateEquivalent(a, b work.UnitTemplate) bool {
	if !containerMapEquivalent(a.Containers, b.Containers) {
		return false
	}
	if effRuntimeClass(a.RuntimeClass) != effRuntimeClass(b.RuntimeClass) {
		return false
	}
	if effRestart(a.Restart) != effRestart(b.Restart) {
		return false
	}
	if effInt64(a.StopGraceMs, defaultStopGraceMs) != effInt64(b.StopGraceMs, defaultStopGraceMs) {
		return false
	}
	if effInt64(a.BackoffBaseMs, defaultBackoffBaseMs) != effInt64(b.BackoffBaseMs, defaultBackoffBaseMs) {
		return false
	}
	if effInt64(a.BackoffMaxMs, defaultBackoffMaxMs) != effInt64(b.BackoffMaxMs, defaultBackoffMaxMs) {
		return false
	}
	if effInt64(a.BackoffResetMs, defaultBackoffResetMs) != effInt64(b.BackoffResetMs, defaultBackoffResetMs) {
		return false
	}
	if !lkal.Equal(a.Devices, b.Devices) {
		return false
	}
	if !lkal.Equal(a.DeviceTopology, b.DeviceTopology) {
		return false
	}
	return true
}

func containerMapEquivalent(a, b map[string]work.ContainerSpec) bool {
	if len(a) != len(b) {
		return false
	}
	for name, ac := range a {
		bc, ok := b[name]
		if !ok || !containerSpecEquivalent(ac, bc) {
			return false
		}
	}
	return true
}

func containerSpecEquivalent(a, b work.ContainerSpec) bool {
	if a.Order != b.Order || a.Image != b.Image || a.WorkingDir != b.WorkingDir {
		return false
	}
	if !slices.Equal(a.Command, b.Command) || !slices.Equal(a.Args, b.Args) {
		return false
	}
	if !stringMapEqual(a.Env, b.Env) {
		return false
	}
	return mountMapEqual(a.Mounts, b.Mounts)
}

func workloadStatusMatches(desired, current work.WorkloadStatus) bool {
	if desired.ObservedGeneration != current.ObservedGeneration ||
		desired.DesiredUnits != current.DesiredUnits ||
		desired.CurrentUnits != current.CurrentUnits ||
		desired.ReadyUnits != current.ReadyUnits {
		return false
	}
	if len(desired.Conditions) != len(current.Conditions) {
		return false
	}
	for k, dc := range desired.Conditions {
		cc, ok := current.Conditions[k]
		if !ok || dc.State != cc.State || dc.Reason != cc.Reason {
			return false
		}
	}
	return true
}

func effRuntimeClass(s string) string {
	if s == "" {
		return defaultRuntimeClass
	}
	return s
}

func effRestart(s string) string {
	if s == "" {
		return defaultRestart
	}
	return s
}

func effInt64(p *int64, def int64) int64 {
	if p == nil {
		return def
	}
	return *p
}

func effMountType(s string) string {
	if s == "" {
		return defaultMountType
	}
	return s
}

func stringMapEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func refMapEqual(a, b map[string]lkal.Ref) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || !slices.Equal(v, bv) {
			return false
		}
	}
	return true
}

func mountMapEqual(a, b map[string]work.Mount) bool {
	if len(a) != len(b) {
		return false
	}
	for k, am := range a {
		bm, ok := b[k]
		if !ok {
			return false
		}
		if am.Source != bm.Source || am.Destination != bm.Destination ||
			effMountType(am.Type) != effMountType(bm.Type) ||
			!slices.Equal(am.Options, bm.Options) {
			return false
		}
	}
	return true
}

// ParseWorkloadFromUnitName is a pure helper returning the owning workload name when u carries
// a valid spec/owner reference to work.nayutar/workload.
func ParseWorkloadFromUnitName(u UnitItem) (string, bool) {
	if len(u.Spec.Owner) == 2 && u.Spec.Owner[0] == work.QualifiedWorkload && strings.TrimSpace(u.Spec.Owner[1]) != "" {
		return u.Spec.Owner[1], true
	}
	return "", false
}
