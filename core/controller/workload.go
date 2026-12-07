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
// child work.nayutar/unit objects and work.nayutar/workload status toward snap.Workload.
// It touches only parent-owned unit spec paths (spec/owner, spec/containers/**,
// spec/runtimeClass, spec/restart, spec/stopGraceMs, spec/backoffBaseMs,
// spec/backoffMaxMs, spec/backoffResetMs, spec/refs/**), never emitting spec/placement
// or unit status writes.
func ReconcileWorkload(snap WorkloadSnapshot) ([]Action, error) {
	wl := snap.Workload
	if err := keyspace.ValidateTenant(snap.Tenant); err != nil {
		return nil, fmt.Errorf("controller: invalid tenant %q: %w", snap.Tenant, err)
	}
	if err := keyspace.ValidateName(wl.Name); err != nil {
		return nil, fmt.Errorf("controller: invalid workload name %q: %w", wl.Name, err)
	}
	if wl.Spec.Replicas < 0 {
		return nil, fmt.Errorf("controller: workload %q replicas %d must be >= 0", wl.Name, wl.Spec.Replicas)
	}

	ownerRef := lkal.Ref{work.QualifiedWorkload, wl.Name}
	desiredUnitSpec := work.UnitSpecFromTemplate(ownerRef, wl.Spec.Template, wl.Spec.Refs, nil)
	desiredUnitSpecRec, err := work.EncodeUnitSpec(desiredUnitSpec)
	if err != nil {
		return nil, fmt.Errorf("controller: encode desired unit spec for workload %q: %w", wl.Name, err)
	}

	// Collect child units owned by wl.Name, sorted deterministically by name.
	owned := make(map[string]UnitItem)
	ownedNames := make([]string, 0)
	for _, u := range snap.Units {
		if !slices.Equal(u.Spec.Owner, ownerRef) {
			continue
		}
		if _, dup := owned[u.Name]; !dup {
			ownedNames = append(ownedNames, u.Name)
		}
		owned[u.Name] = u
	}
	slices.Sort(ownedNames)

	desiredSet := make(map[string]struct{}, int(wl.Spec.Replicas))
	actions := make([]Action, 0)
	specChanged := false
	var readyCount int64

	// 1. Ensure each desired child unit exists and matches the parent-owned spec subtree.
	for i := range int(wl.Spec.Replicas) {
		uName := UnitName(wl.Name, i)
		desiredSet[uName] = struct{}{}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: uName}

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
			actKind := ActionApply
			if hasRetiredUnitOwnedFields(desiredUnitSpec, existing.Spec) {
				actKind = ActionPrune
			}
			actions = append(actions, Action{
				Kind:        actKind,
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

	// 2. Delete surplus owned units in deterministic ascending name order.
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
		})
		specChanged = true
	}

	// 3. Reconcile workload status counters and Ready/Progressing conditions.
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

// unitOwnedSpecMatches reports whether current's parent-owned fields (owner, unit template, refs)
// equal desired, ignoring spec/placement and normalizing unit-template and mount defaults.
func unitOwnedSpecMatches(desired, current work.UnitSpec) bool {
	if !slices.Equal(desired.Owner, current.Owner) {
		return false
	}
	if !refMapEqual(desired.Refs, current.Refs) {
		return false
	}
	return TemplateEquivalent(desired.UnitTemplate(), current.UnitTemplate())
}

// TemplateEquivalent reports whether a and b describe the same unit template
// after applying the schema defaults of def "unit-template" and def "mount".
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

func hasRetiredUnitOwnedFields(desired, current work.UnitSpec) bool {
	for k := range current.Refs {
		if _, ok := desired.Refs[k]; !ok {
			return true
		}
	}
	for name, cc := range current.Containers {
		dc, ok := desired.Containers[name]
		if !ok {
			return true
		}
		if hasRetiredContainerFields(dc, cc) {
			return true
		}
	}
	if hasRetiredRecordLeaves(desired.Devices, current.Devices) {
		return true
	}
	if hasRetiredRecordLeaves(desired.DeviceTopology, current.DeviceTopology) {
		return true
	}
	return false
}

func hasRetiredRecordLeaves(desired, current lkal.Record) bool {
	for _, cf := range current.Fields {
		dv, found := findRecordField(desired, cf.Key)
		if curSub, isRec := cf.Value.(lkal.Record); isRec {
			if len(curSub.Fields) == 0 {
				continue
			}
			if !found {
				if recordHasAnyLeaf(curSub) {
					return true
				}
				continue
			}
			desSub, desIsRec := dv.(lkal.Record)
			if !desIsRec {
				if recordHasAnyLeaf(curSub) {
					return true
				}
				continue
			}
			if hasRetiredRecordLeaves(desSub, curSub) {
				return true
			}
			continue
		}
		if !found {
			return true
		}
		if _, desIsRec := dv.(lkal.Record); desIsRec {
			return true
		}
	}
	return false
}

func recordHasAnyLeaf(rec lkal.Record) bool {
	for _, f := range rec.Fields {
		if sub, isRec := f.Value.(lkal.Record); isRec {
			if recordHasAnyLeaf(sub) {
				return true
			}
			continue
		}
		return true
	}
	return false
}

func findRecordField(rec lkal.Record, key string) (lkal.Value, bool) {
	var (
		val   lkal.Value
		found bool
	)
	for _, f := range rec.Fields {
		if f.Key == key {
			val = f.Value
			found = true
		}
	}
	return val, found
}

func hasRetiredContainerFields(desired, current work.ContainerSpec) bool {
	for k := range current.Env {
		if _, ok := desired.Env[k]; !ok {
			return true
		}
	}
	for k, cm := range current.Mounts {
		dm, ok := desired.Mounts[k]
		if !ok {
			return true
		}
		if len(cm.Options) > 0 && len(dm.Options) == 0 {
			return true
		}
	}
	if len(current.Command) > 0 && len(desired.Command) == 0 {
		return true
	}
	if len(current.Args) > 0 && len(desired.Args) == 0 {
		return true
	}
	if current.WorkingDir != "" && desired.WorkingDir == "" {
		return true
	}
	return false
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
