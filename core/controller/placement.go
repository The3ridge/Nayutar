package controller

import (
	"fmt"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

// ReconcilePlacement computes the deterministic declarative actions for unit-placement
// on a single work.nayutar/unit object given the /sys/nodes/* liveness snapshot.
//
// Scope guarantees:
//   - EntranceSpec: touches ONLY spec/placement/** (Apply to place/reassign, Prune to unassign).
//   - EntranceStatus: emits ONLY ActionPatchStatus on status/condition/Scheduled and
//     status/condition/Evicted, preserving node-reported phase, assignedNode, restartCount,
//     lastExitCode, and Ready condition.
func ReconcilePlacement(snap PlacementSnapshot) ([]Action, error) {
	u := snap.Unit
	if err := keyspace.ValidateTenant(snap.Tenant); err != nil {
		return nil, fmt.Errorf("controller: invalid tenant %q: %w", snap.Tenant, err)
	}
	if err := keyspace.ValidateName(u.Name); err != nil {
		return nil, fmt.Errorf("controller: invalid unit name %q: %w", u.Name, err)
	}

	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: u.Name}
	actions := make([]Action, 0, 2)

	var (
		wantScheduled work.Condition
		wantEvicted   work.Condition
		hasEvicted    bool
	)

	if u.Spec.Placement == nil {
		target, ok := work.SelectPlacementNode(u.Name, snap.Nodes)
		if ok {
			pRec, err := work.EncodePlacement(work.Placement{Node: target, Epoch: 1})
			if err != nil {
				return nil, fmt.Errorf("controller: encode placement for %q: %w", u.Name, err)
			}
			specRec := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}
			actions = append(actions, Action{
				Kind:        ActionApply,
				Tenant:      snap.Tenant,
				Object:      uObj,
				ExpectedRev: u.Revision,
				Spec:        &specRec,
			})
			wantScheduled = work.Condition{State: "true", Reason: "Placed"}
			wantEvicted = work.Condition{State: "false", Reason: "Healthy"}
			hasEvicted = true
		} else {
			wantScheduled = work.Condition{State: "false", Reason: "Unschedulable"}
		}
	} else {
		cur := *u.Spec.Placement
		if work.ShouldEvictPlacement(cur.Node, snap.Nodes) {
			nextNode, ok := work.SelectPlacementNode(u.Name, snap.Nodes)
			if ok {
				pRec, err := work.EncodePlacement(work.Placement{Node: nextNode, Epoch: cur.Epoch + 1})
				if err != nil {
					return nil, fmt.Errorf("controller: encode replacement for %q: %w", u.Name, err)
				}
				specRec := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}
				actions = append(actions, Action{
					Kind:        ActionApply,
					Tenant:      snap.Tenant,
					Object:      uObj,
					ExpectedRev: u.Revision,
					Spec:        &specRec,
				})
				wantScheduled = work.Condition{State: "true", Reason: "Placed"}
				wantEvicted = work.Condition{State: "true", Reason: "ReassignedAfterEviction"}
				hasEvicted = true
			} else {
				emptySpec := lkal.Record{}
				actions = append(actions, Action{
					Kind:        ActionPrune,
					Tenant:      snap.Tenant,
					Object:      uObj,
					ExpectedRev: u.Revision,
					Spec:        &emptySpec,
				})
				wantScheduled = work.Condition{State: "false", Reason: "Unschedulable"}
				wantEvicted = work.Condition{State: "true", Reason: "NodeEvicted"}
				hasEvicted = true
			}
		} else {
			wantScheduled = work.Condition{State: "true", Reason: "Placed"}
			wantEvicted = work.Condition{State: "false", Reason: "Healthy"}
			hasEvicted = true
		}
	}

	if failReasons := normalizeFailureReasons(snap.SpecFailureReasons); len(failReasons) > 0 {
		wantScheduled = work.Condition{State: "false", Reason: strings.Join(failReasons, ",")}
		hasEvicted = false
	}

	var statusOps []patch.Op
	if !conditionMatches(u.Status.Conditions, work.ConditionScheduled, wantScheduled) {
		statusOps = append(statusOps, patch.Op{
			Kind:  patch.OpSet,
			Path:  "status/condition/" + work.ConditionScheduled,
			Value: conditionRecord(wantScheduled),
		})
	}
	if hasEvicted && !conditionMatches(u.Status.Conditions, work.ConditionEvicted, wantEvicted) {
		statusOps = append(statusOps, patch.Op{
			Kind:  patch.OpSet,
			Path:  "status/condition/" + work.ConditionEvicted,
			Value: conditionRecord(wantEvicted),
		})
	}
	if len(statusOps) > 0 {
		actions = append(actions, Action{
			Kind:        ActionPatchStatus,
			Tenant:      snap.Tenant,
			Object:      uObj,
			ExpectedRev: u.Revision,
			StatusOps:   statusOps,
		})
	}

	return actions, nil
}

func conditionMatches(conds map[string]work.Condition, name string, want work.Condition) bool {
	if len(conds) == 0 {
		return false
	}
	got, ok := conds[name]
	return ok && got.State == want.State && got.Reason == want.Reason
}

func conditionRecord(c work.Condition) lkal.Record {
	return lkal.Record{Fields: []lkal.Field{
		{Key: "state", Value: lkal.Enum(c.State)},
		{Key: "reason", Value: lkal.String(c.Reason)},
	}}
}
