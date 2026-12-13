package controller_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func refMapsEqual(a, b map[string]lkal.Ref) bool {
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

// workloadSpecRank delegates to controller.WorkloadSpecRank for wl.
func workloadSpecRank(wl controller.WorkloadItem, units []controller.UnitItem) int {
	return controller.WorkloadSpecRank(controller.DesiredWorkload{
		Name:       wl.Name,
		UID:        wl.UID,
		Generation: wl.Generation,
		Spec:       wl.Spec,
	}, units)
}

func int64Ptr(v int64) *int64 { return &v }

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneRefMap(m map[string]lkal.Ref) map[string]lkal.Ref {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]lkal.Ref, len(m))
	for k, v := range m {
		out[k] = slices.Clone(v)
	}
	return out
}

func cloneEnvMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneMount(m work.Mount) work.Mount {
	m.Options = slices.Clone(m.Options)
	return m
}

func cloneMountMap(m map[string]work.Mount) map[string]work.Mount {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]work.Mount, len(m))
	for k, v := range m {
		out[k] = cloneMount(v)
	}
	return out
}

func clonePlacement(p *work.Placement) *work.Placement {
	if p == nil {
		return nil
	}
	cp := *p
	if len(p.Devices) > 0 {
		devs := make(map[string]work.DeviceAllocation, len(p.Devices))
		for k, v := range p.Devices {
			v.IDs = slices.Clone(v.IDs)
			devs[k] = v
		}
		cp.Devices = devs
	}
	return &cp
}

func cloneContainerSpec(c work.ContainerSpec) work.ContainerSpec {
	c.Command = slices.Clone(c.Command)
	c.Args = slices.Clone(c.Args)
	c.Env = cloneEnvMap(c.Env)
	c.Mounts = cloneMountMap(c.Mounts)
	return c
}

func cloneContainerMap(m map[string]work.ContainerSpec) map[string]work.ContainerSpec {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]work.ContainerSpec, len(m))
	for k, v := range m {
		out[k] = cloneContainerSpec(v)
	}
	return out
}

// applyUnitOwnedSpec models kisage ModeApply on workload-owned fields: sets declared leaves
// without deleting retired leaves and preserves sibling-owned placement.
func applyUnitOwnedSpec(cur, desired work.UnitSpec) work.UnitSpec {
	owner := slices.Clone(cur.Owner)
	if len(desired.Owner) > 0 {
		owner = slices.Clone(desired.Owner)
	}
	ownerUID := cur.OwnerUID
	if desired.OwnerUID != "" {
		ownerUID = desired.OwnerUID
	}
	containers := cloneContainerMap(cur.Containers)
	if len(desired.Containers) > 0 {
		if containers == nil {
			containers = make(map[string]work.ContainerSpec, len(desired.Containers))
		}
		for name, dc := range desired.Containers {
			cc, ok := cur.Containers[name]
			if !ok {
				containers[name] = cloneContainerSpec(dc)
				continue
			}
			cmd := slices.Clone(cc.Command)
			if len(dc.Command) > 0 {
				cmd = slices.Clone(dc.Command)
			}
			args := slices.Clone(cc.Args)
			if len(dc.Args) > 0 {
				args = slices.Clone(dc.Args)
			}
			wd := cc.WorkingDir
			if dc.WorkingDir != "" {
				wd = dc.WorkingDir
			}
			env := cloneEnvMap(cc.Env)
			if len(dc.Env) > 0 {
				if env == nil {
					env = make(map[string]string, len(dc.Env))
				}
				for k, v := range dc.Env {
					env[k] = v
				}
			}
			mounts := cloneMountMap(cc.Mounts)
			if len(dc.Mounts) > 0 {
				if mounts == nil {
					mounts = make(map[string]work.Mount, len(dc.Mounts))
				}
				for k, dm := range dc.Mounts {
					nm := cloneMount(dm)
					if cm, ok := cc.Mounts[k]; ok {
						if nm.Type == "" {
							nm.Type = cm.Type
						}
						if len(nm.Options) == 0 {
							nm.Options = slices.Clone(cm.Options)
						}
					}
					mounts[k] = nm
				}
			}
			containers[name] = work.ContainerSpec{
				Order:      dc.Order,
				Image:      dc.Image,
				Command:    cmd,
				Args:       args,
				Env:        env,
				Mounts:     mounts,
				WorkingDir: wd,
			}
		}
	}
	runtimeClass := cur.RuntimeClass
	if desired.RuntimeClass != "" {
		runtimeClass = desired.RuntimeClass
	}
	restart := cur.Restart
	if desired.Restart != "" {
		restart = desired.Restart
	}
	stopGrace := cloneInt64Ptr(cur.StopGraceMs)
	if desired.StopGraceMs != nil {
		stopGrace = cloneInt64Ptr(desired.StopGraceMs)
	}
	backoffBase := cloneInt64Ptr(cur.BackoffBaseMs)
	if desired.BackoffBaseMs != nil {
		backoffBase = cloneInt64Ptr(desired.BackoffBaseMs)
	}
	backoffMax := cloneInt64Ptr(cur.BackoffMaxMs)
	if desired.BackoffMaxMs != nil {
		backoffMax = cloneInt64Ptr(desired.BackoffMaxMs)
	}
	backoffReset := cloneInt64Ptr(cur.BackoffResetMs)
	if desired.BackoffResetMs != nil {
		backoffReset = cloneInt64Ptr(desired.BackoffResetMs)
	}
	refs := cloneRefMap(cur.Refs)
	if len(desired.Refs) > 0 {
		if refs == nil {
			refs = make(map[string]lkal.Ref, len(desired.Refs))
		}
		for k, v := range desired.Refs {
			refs[k] = slices.Clone(v)
		}
	}
	return work.UnitSpec{
		Owner:          owner,
		OwnerUID:       ownerUID,
		Containers:     containers,
		RuntimeClass:   runtimeClass,
		Restart:        restart,
		StopGraceMs:    stopGrace,
		BackoffBaseMs:  backoffBase,
		BackoffMaxMs:   backoffMax,
		BackoffResetMs: backoffReset,
		Refs:           refs,
		Placement:      clonePlacement(cur.Placement),
	}
}

// pruneUnitOwnedSpec models kisage ModePrune on workload-owned fields: deletes retired leaves
// only, defers declared/modified leaves, and preserves sibling-owned placement.
func pruneUnitOwnedSpec(cur, desired work.UnitSpec) work.UnitSpec {
	var containers map[string]work.ContainerSpec
	for name, cc := range cur.Containers {
		dc, ok := desired.Containers[name]
		if !ok {
			continue
		}
		if containers == nil {
			containers = make(map[string]work.ContainerSpec)
		}
		var cmd []string
		if len(dc.Command) > 0 {
			cmd = slices.Clone(cc.Command)
		}
		var args []string
		if len(dc.Args) > 0 {
			args = slices.Clone(cc.Args)
		}
		wd := ""
		if dc.WorkingDir != "" {
			wd = cc.WorkingDir
		}
		var env map[string]string
		for k, v := range cc.Env {
			if _, ok := dc.Env[k]; ok {
				if env == nil {
					env = make(map[string]string)
				}
				env[k] = v
			}
		}
		var mounts map[string]work.Mount
		for k, cm := range cc.Mounts {
			dm, ok := dc.Mounts[k]
			if !ok {
				continue
			}
			if mounts == nil {
				mounts = make(map[string]work.Mount)
			}
			nm := cloneMount(cm)
			if len(dm.Options) == 0 {
				nm.Options = nil
			}
			mounts[k] = nm
		}
		containers[name] = work.ContainerSpec{
			Order:      cc.Order,
			Image:      cc.Image,
			Command:    cmd,
			Args:       args,
			Env:        env,
			Mounts:     mounts,
			WorkingDir: wd,
		}
	}
	var refs map[string]lkal.Ref
	for k, v := range cur.Refs {
		if _, ok := desired.Refs[k]; ok {
			if refs == nil {
				refs = make(map[string]lkal.Ref)
			}
			refs[k] = slices.Clone(v)
		}
	}
	return work.UnitSpec{
		Owner:          slices.Clone(cur.Owner),
		OwnerUID:       cur.OwnerUID,
		Containers:     containers,
		RuntimeClass:   cur.RuntimeClass,
		Restart:        cur.Restart,
		StopGraceMs:    cloneInt64Ptr(cur.StopGraceMs),
		BackoffBaseMs:  cloneInt64Ptr(cur.BackoffBaseMs),
		BackoffMaxMs:   cloneInt64Ptr(cur.BackoffMaxMs),
		BackoffResetMs: cloneInt64Ptr(cur.BackoffResetMs),
		Refs:           refs,
		Placement:      clonePlacement(cur.Placement),
	}
}

// applyExactUnitOwnedSpec models ModeApplyExact on workload-owned fields: atomically replaces
// parent-owned fields with desired and preserves sibling-owned placement.
func applyExactUnitOwnedSpec(cur, desired work.UnitSpec) work.UnitSpec {
	return work.UnitSpec{
		Owner:          slices.Clone(desired.Owner),
		OwnerUID:       desired.OwnerUID,
		Containers:     cloneContainerMap(desired.Containers),
		RuntimeClass:   desired.RuntimeClass,
		Restart:        desired.Restart,
		StopGraceMs:    cloneInt64Ptr(desired.StopGraceMs),
		BackoffBaseMs:  cloneInt64Ptr(desired.BackoffBaseMs),
		BackoffMaxMs:   cloneInt64Ptr(desired.BackoffMaxMs),
		BackoffResetMs: cloneInt64Ptr(desired.BackoffResetMs),
		Devices:        desired.Devices,
		DeviceTopology: desired.DeviceTopology,
		Refs:           cloneRefMap(desired.Refs),
		Placement:      clonePlacement(cur.Placement),
	}
}

// placementSpecMeasure delegates to controller.PlacementSpecMeasure.
func placementSpecMeasure(nodes []work.NodeCandidate, units []controller.UnitItem) int {
	return controller.PlacementSpecMeasure(nodes, units)
}

func unitSpecsEqual(a, b work.UnitSpec) bool {
	if !slices.Equal(a.Owner, b.Owner) || a.OwnerUID != b.OwnerUID || !refMapsEqual(a.Refs, b.Refs) || !controller.TemplateEquivalent(a.UnitTemplate(), b.UnitTemplate()) {
		return false
	}
	if (a.Placement == nil) != (b.Placement == nil) {
		return false
	}
	if a.Placement != nil && !a.Placement.Equal(*b.Placement) {
		return false
	}
	return true
}

type rankModelStore struct {
	nextRev int64
	units   map[string]controller.UnitItem
}

func (s *rankModelStore) listUnits() []controller.UnitItem {
	names := make([]string, 0, len(s.units))
	for n := range s.units {
		names = append(names, n)
	}
	slices.Sort(names)
	out := make([]controller.UnitItem, len(names))
	for i, n := range names {
		out[i] = s.units[n]
	}
	return out
}

func (s *rankModelStore) applyWorkloadSpecOp(act controller.Action, createOnly bool) (ok bool, changed bool, err error) {
	name := act.Object.Name
	cur, exists := s.units[name]
	switch act.Kind {
	case controller.ActionApply:
		if act.Spec == nil {
			return false, false, nil
		}
		desired, derr := work.DecodeUnitSpec(*act.Spec)
		if derr != nil {
			return false, false, derr
		}
		if act.ExpectedRev == 0 {
			if createOnly && exists {
				return false, false, nil
			}
			s.nextRev++
			if !exists {
				s.units[name] = controller.UnitItem{
					Name:     name,
					Revision: s.nextRev,
					Spec:     desired,
				}
				return true, true, nil
			}
			// ModeApply upsert updates declared leaves without deleting retired leaves.
			next := cur
			next.Spec = applyUnitOwnedSpec(cur.Spec, desired)
			changed = !unitSpecsEqual(cur.Spec, next.Spec)
			next.Revision = s.nextRev
			s.units[name] = next
			return true, changed, nil
		}
		if !exists || cur.Revision != act.ExpectedRev {
			return false, false, nil
		}
		next := cur
		next.Spec = applyUnitOwnedSpec(cur.Spec, desired)
		changed = !unitSpecsEqual(cur.Spec, next.Spec)
		s.nextRev++
		next.Revision = s.nextRev
		s.units[name] = next
		return true, changed, nil
	case controller.ActionPrune:
		if act.Spec == nil || act.ExpectedRev == 0 || !exists || cur.Revision != act.ExpectedRev {
			return false, false, nil
		}
		desired, derr := work.DecodeUnitSpec(*act.Spec)
		if derr != nil {
			return false, false, derr
		}
		next := cur
		next.Spec = pruneUnitOwnedSpec(cur.Spec, desired)
		changed = !unitSpecsEqual(cur.Spec, next.Spec)
		s.nextRev++
		next.Revision = s.nextRev
		s.units[name] = next
		return true, changed, nil
	case controller.ActionApplyExact:
		if act.Spec == nil || act.ExpectedRev == 0 || !exists || cur.Revision != act.ExpectedRev {
			return false, false, nil
		}
		desired, derr := work.DecodeUnitSpec(*act.Spec)
		if derr != nil {
			return false, false, derr
		}
		next := cur
		next.Spec = applyExactUnitOwnedSpec(cur.Spec, desired)
		changed = !unitSpecsEqual(cur.Spec, next.Spec)
		s.nextRev++
		next.Revision = s.nextRev
		s.units[name] = next
		return true, changed, nil
	case controller.ActionDelete:
		if !exists || cur.Revision != act.ExpectedRev {
			return false, false, nil
		}
		delete(s.units, name)
		s.nextRev++
		return true, true, nil
	default:
		return false, false, nil
	}
}

func (s *rankModelStore) applyPlacementSpecOp(act controller.Action) (ok bool, changed bool, err error) {
	name := act.Object.Name
	cur, exists := s.units[name]
	if !exists || cur.Revision != act.ExpectedRev {
		return false, false, nil
	}
	next := cur
	switch act.Kind {
	case controller.ActionApply:
		if act.Spec == nil {
			return false, false, nil
		}
		var pRec lkal.Record
		for _, f := range act.Spec.Fields {
			if f.Key == "placement" {
				if r, ok := f.Value.(lkal.Record); ok {
					pRec = r
				}
			}
		}
		p, perr := work.DecodePlacement(pRec)
		if perr != nil {
			return false, false, perr
		}
		next.Spec.Placement = &p
	case controller.ActionPrune:
		if cur.Spec.Placement == nil || act.Spec == nil {
			next.Spec.Placement = nil
			break
		}
		var (
			pRec  lkal.Record
			hasPl bool
		)
		for _, f := range act.Spec.Fields {
			if f.Key == "placement" {
				if r, ok := f.Value.(lkal.Record); ok {
					pRec = r
					hasPl = true
				}
			}
		}
		if !hasPl {
			next.Spec.Placement = nil
			break
		}
		desired, perr := work.DecodePlacement(pRec)
		if perr != nil {
			return false, false, perr
		}
		pruned := work.Placement{
			Node:  cur.Spec.Placement.Node,
			Epoch: cur.Spec.Placement.Epoch,
		}
		if len(cur.Spec.Placement.Devices) > 0 && len(desired.Devices) > 0 {
			kept := make(map[string]work.DeviceAllocation)
			for k, v := range cur.Spec.Placement.Devices {
				if _, ok := desired.Devices[k]; ok {
					v.IDs = slices.Clone(v.IDs)
					kept[k] = v
				}
			}
			if len(kept) > 0 {
				pruned.Devices = kept
			}
		}
		if len(cur.Spec.Placement.ForTopology.Fields) > 0 && len(desired.ForTopology.Fields) > 0 {
			pruned.ForTopology = cur.Spec.Placement.ForTopology
		}
		next.Spec.Placement = &pruned
	default:
		return false, false, nil
	}
	changed = !unitSpecsEqual(cur.Spec, next.Spec)
	s.nextRev++
	next.Revision = s.nextRev
	s.units[name] = next
	return true, changed, nil
}

func TestSpecRankWorkloadExhaustiveGrid(t *testing.T) {
	// Schema-completed desired template (matches workload.schema.lkal Complete on Objects-stored workloads).
	v1 := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "app:v1",
				Env:   map[string]string{"KEEP": "1"},
				Mounts: map[string]work.Mount{
					"cfg": {Source: "/srv/cfg", Destination: "/cfg", Type: "bind"},
				},
			},
		},
		RuntimeClass:   work.DefaultRuntimeClass,
		Restart:        "onFailure",
		StopGraceMs:    int64Ptr(10000),
		BackoffBaseMs:  int64Ptr(1000),
		BackoffMaxMs:   int64Ptr(300000),
		BackoffResetMs: int64Ptr(60000),
	}
	v1Refs := map[string]lkal.Ref{
		"cfg": {work.QualifiedConfigMap, "cm-a"},
	}
	v0Modified := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "app:v0",
				Env:   map[string]string{"KEEP": "0"},
				Mounts: map[string]work.Mount{
					"cfg": {Source: "tmpfs", Destination: "/cfg", Type: "tmpfs"},
				},
			},
		},
		RuntimeClass:   "kata",
		Restart:        "always",
		StopGraceMs:    int64Ptr(5000),
		BackoffBaseMs:  int64Ptr(1000),
		BackoffMaxMs:   int64Ptr(300000),
		BackoffResetMs: int64Ptr(60000),
	}
	v0Retired := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order:      10,
				Image:      "app:v0",
				Command:    []string{"/bin/old"},
				Args:       []string{"--legacy"},
				WorkingDir: "/old",
				Env:        map[string]string{"KEEP": "1", "OLD": "1"},
				Mounts: map[string]work.Mount{
					"cfg":   {Source: "tmpfs", Destination: "/cfg", Type: "tmpfs", Options: []string{"ro"}},
					"extra": {Source: "/var/tmp", Destination: "/tmp", Type: "bind"},
				},
			},
			"side": {
				Order: 20,
				Image: "side:v0",
			},
		},
		RuntimeClass:   "kata",
		Restart:        "always",
		StopGraceMs:    int64Ptr(5000),
		BackoffBaseMs:  int64Ptr(1000),
		BackoffMaxMs:   int64Ptr(300000),
		BackoffResetMs: int64Ptr(60000),
	}
	v0Refs := map[string]lkal.Ref{
		"cfg": {work.QualifiedConfigMap, "cm-a"},
		"old": {work.QualifiedConfigMap, "cm-b"},
	}
	ownerRef := lkal.Ref{work.QualifiedWorkload, "w"}
	foreignUnit := controller.UnitItem{
		Name:     "other-0",
		Revision: 9,
		Spec: work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "other"},
			Containers: singleContainer("foreign:v1"),
		},
	}

	const slotStates = 6
	const totalCombos = slotStates * slotStates * slotStates

	slotToUnit := func(slot int, state int, rev int64) (controller.UnitItem, bool) {
		name := controller.UnitName("w", slot)
		withUID := func(sp work.UnitSpec) work.UnitSpec {
			sp.OwnerUID = uidWlV1
			return sp
		}
		switch state {
		case 0:
			return controller.UnitItem{}, false
		case 1:
			return controller.UnitItem{Name: name, UID: uidU0, Revision: rev, Spec: withUID(work.UnitSpecFromTemplate(ownerRef, v1, v1Refs, nil))}, true
		case 2:
			return controller.UnitItem{Name: name, UID: uidU0, Revision: rev, Spec: withUID(work.UnitSpecFromTemplate(ownerRef, v1, v1Refs, &work.Placement{Node: "node-a", Epoch: 1}))}, true
		case 3:
			return controller.UnitItem{Name: name, UID: uidU0, Revision: rev, Spec: withUID(work.UnitSpecFromTemplate(ownerRef, v0Modified, v1Refs, nil))}, true
		case 4:
			return controller.UnitItem{Name: name, UID: uidU0, Revision: rev, Spec: withUID(work.UnitSpecFromTemplate(ownerRef, v0Retired, v0Refs, nil))}, true
		case 5:
			return controller.UnitItem{Name: name, UID: uidU0, Revision: rev, Spec: withUID(work.UnitSpecFromTemplate(ownerRef, v0Retired, v0Refs, &work.Placement{Node: "node-a", Epoch: 1}))}, true
		default:
			panic("invalid slot state")
		}
	}

	decodeTriple := func(idx int) [3]int {
		return [3]int{idx % slotStates, (idx / slotStates) % slotStates, (idx / (slotStates * slotStates)) % slotStates}
	}

	// Precompute ReconcileWorkload actions for all 3 replicas x 216 stale snapshots.
	cachedActions := make([][][]controller.Action, 3)
	for rep := range 3 {
		cachedActions[rep] = make([][]controller.Action, totalCombos)
		wl := controller.WorkloadItem{
			Name: "w", UID: uidWlV1, Generation: 1, Revision: 1,
			Spec: work.WorkloadSpec{Replicas: int64(rep), Template: v1, Refs: v1Refs},
		}
		for staleIdx := range totalCombos {
			st := decodeTriple(staleIdx)
			units := []controller.UnitItem{foreignUnit}
			for slot := range 3 {
				if u, ok := slotToUnit(slot, st[slot], int64(10+slot)); ok {
					units = append(units, u)
				}
			}
			acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
				Tenant:       "acme",
				WorkloadName: wl.Name,
				Workload:     &wl,
				Units:        units,
			})
			if err != nil {
				t.Fatalf("ReconcileWorkload(rep=%d, stale=%d): %v", rep, staleIdx, err)
			}
			for _, a := range acts {
				if a.Object.Name == foreignUnit.Name {
					t.Fatalf("ReconcileWorkload emitted action %s targeting foreign-owned unit %s", a.Kind, foreignUnit.Name)
				}
			}
			cachedActions[rep][staleIdx] = acts
		}
	}

	var (
		monotoneWrites      int
		laterOpWrites       int
		createWrites        int
		applyExactWrites    int
		deleteWrites        int
		reuseNonIncreaseOps int
	)

	for rep := range 3 {
		wl := controller.WorkloadItem{
			Name: "w", UID: uidWlV1, Generation: 1, Revision: 1,
			Spec: work.WorkloadSpec{Replicas: int64(rep), Template: v1, Refs: v1Refs},
		}
		for curIdx := range totalCombos {
			curTriple := decodeTriple(curIdx)
			for staleIdx := range totalCombos {
				staleTriple := decodeTriple(staleIdx)
				acts := cachedActions[rep][staleIdx]

				// (1) Non-reused monotone v>=1 + create-only v=0 (also with intervening placement write).
				for _, injectPlacement := range []bool{false, true} {
					st := &rankModelStore{nextRev: 100, units: map[string]controller.UnitItem{foreignUnit.Name: foreignUnit}}
					for slot := range 3 {
						rev := int64(10 + slot)
						if curTriple[slot] != staleTriple[slot] {
							// Distinct monotone revision when slot changed since snapshot.
							rev = int64(50 + slot)
						}
						if u, ok := slotToUnit(slot, curTriple[slot], rev); ok {
							st.units[u.Name] = u
						}
					}

					specIdx := 0
					for _, act := range acts {
						if act.Kind == controller.ActionUpdateStatus {
							continue
						}
						if injectPlacement && specIdx == 1 {
							// Intervening sibling placement write on another slot bumps its rev without changing workload-owned fields.
							for n, u := range st.units {
								if n != act.Object.Name {
									st.nextRev++
									u.Revision = st.nextRev
									u.Spec.Placement = &work.Placement{Node: "node-b", Epoch: 2}
									st.units[n] = u
									break
								}
							}
						}
						before := workloadSpecRank(wl, st.listUnits())
						ok, changed, err := st.applyWorkloadSpecOp(act, true)
						if err != nil {
							t.Fatalf("applyWorkloadSpecOp: %v", err)
						}
						if ok {
							after := workloadSpecRank(wl, st.listUnits())
							monotoneWrites++
							if specIdx > 0 {
								laterOpWrites++
							}
							switch act.Kind {
							case controller.ActionApply:
								if act.ExpectedRev == 0 {
									createWrites++
								} else {
									t.Fatalf("unexpected non-create ActionApply in ReconcileWorkload: %+v", act)
								}
							case controller.ActionApplyExact:
								applyExactWrites++
							case controller.ActionDelete:
								deleteWrites++
							default:
								t.Fatalf("unexpected workload spec action kind: %s", act.Kind)
							}
							if after > before {
								t.Fatalf("monotone specRank INCREASED (rep=%d cur=%v stale=%v op=%d %s %s): %d -> %d",
									rep, curTriple, staleTriple, specIdx, act.Kind, act.Object.Name, before, after)
							}
							if changed && after >= before {
								t.Fatalf("monotone state-changing spec op did not STRICTLY decrease rank (rep=%d cur=%v stale=%v op=%d %s %s): %d -> %d",
									rep, curTriple, staleTriple, specIdx, act.Kind, act.Object.Name, before, after)
							}
						}
						specIdx++
					}
				}

				// (2) Half (a) holds even under revision reuse and upsert v=0 as long as external input (wl) is current.
				stReuse := &rankModelStore{nextRev: 100, units: make(map[string]controller.UnitItem, 3)}
				for slot := range 3 {
					// Deliberately assign the SAME revision 10+slot even when content differs.
					if u, ok := slotToUnit(slot, curTriple[slot], int64(10+slot)); ok {
						stReuse.units[u.Name] = u
					}
				}
				for _, act := range acts {
					if act.Kind == controller.ActionUpdateStatus {
						continue
					}
					before := workloadSpecRank(wl, stReuse.listUnits())
					ok, _, err := stReuse.applyWorkloadSpecOp(act, false)
					if err != nil {
						t.Fatalf("reuse applyWorkloadSpecOp: %v", err)
					}
					if ok {
						reuseNonIncreaseOps++
						after := workloadSpecRank(wl, stReuse.listUnits())
						if after > before {
							t.Fatalf("specRank INCREASED under rev reuse (rep=%d cur=%v stale=%v %s %s): %d -> %d",
								rep, curTriple, staleTriple, act.Kind, act.Object.Name, before, after)
						}
					}
				}
			}
		}
	}

	if monotoneWrites == 0 || laterOpWrites == 0 || createWrites == 0 || applyExactWrites == 0 || deleteWrites == 0 || reuseNonIncreaseOps == 0 {
		t.Fatalf("vacuous workload grid: monotone=%d later=%d create=%d applyExact=%d del=%d reuse=%d",
			monotoneWrites, laterOpWrites, createWrites, applyExactWrites, deleteWrites, reuseNonIncreaseOps)
	}
}

func TestSpecRankPlacementExhaustiveGrid(t *testing.T) {
	nodeConfigs := [][]work.NodeCandidate{
		{},
		{{Name: "node-a", State: detector.StateReady, Evictable: false}},
		{{Name: "node-a", State: detector.StateNotReady, Evictable: true}},
		{
			{Name: "node-a", State: detector.StateReady, Evictable: false},
			{Name: "node-b", State: detector.StateReady, Evictable: false},
		},
		{
			{Name: "node-a", State: detector.StateNotReady, Evictable: true},
			{Name: "node-b", State: detector.StateReady, Evictable: false},
		},
		{
			{Name: "node-a", State: detector.StateNotReady, Evictable: false},
			{Name: "node-b", State: detector.StateReady, Evictable: false},
		},
		{
			{Name: "node-a", State: detector.StateNotReady, Evictable: true},
			{Name: "node-b", State: detector.StateNotReady, Evictable: true},
		},
	}

	placements := []*work.Placement{
		nil,
		{Node: "node-a", Epoch: 1},
		{Node: "node-b", Epoch: 1},
		{Node: "node-a", Epoch: 2},
		{Node: "node-c", Epoch: 1},
	}
	images := []string{"app:v1", "app:v2"}

	makeUnit := func(pIdx, imgIdx int, rev int64) controller.UnitItem {
		var pl *work.Placement
		if placements[pIdx] != nil {
			cp := *placements[pIdx]
			pl = &cp
		}
		return controller.UnitItem{
			Name:     "w-0",
			Revision: rev,
			Spec: work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				Containers: singleContainer(images[imgIdx]),
				Placement:  pl,
			},
		}
	}

	var (
		monotoneWrites int
		applyWrites    int
		pruneWrites    int
		reuseWrites    int
	)

	for ni, nodes := range nodeConfigs {
		for curP := range placements {
			for curImg := range images {
				for staleP := range placements {
					for staleImg := range images {
						staleUnit := makeUnit(staleP, staleImg, 10)
						acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
							Tenant: "acme",
							Unit:   staleUnit,
							Nodes:  nodes,
						})
						if err != nil {
							t.Fatalf("ReconcilePlacement: %v", err)
						}

						// (1) Non-reused monotone v>=1: revision matches iff unit state is unchanged since snapshot.
						curRev := int64(10)
						if curP != staleP || curImg != staleImg {
							curRev = 20
						}
						st := &rankModelStore{
							nextRev: 100,
							units:   map[string]controller.UnitItem{"w-0": makeUnit(curP, curImg, curRev)},
						}
						for _, act := range acts {
							if act.Kind == controller.ActionPatchStatus {
								continue
							}
							before := placementSpecMeasure(nodes, st.listUnits())
							ok, changed, err := st.applyPlacementSpecOp(act)
							if err != nil {
								t.Fatalf("applyPlacementSpecOp: %v", err)
							}
							if ok {
								after := placementSpecMeasure(nodes, st.listUnits())
								monotoneWrites++
								switch act.Kind {
								case controller.ActionApply:
									applyWrites++
								case controller.ActionPrune:
									pruneWrites++
								}
								if after > before {
									t.Fatalf("placement specMeasure INCREASED (nodes=%d cur=(%d,%d) stale=(%d,%d) %s): %d -> %d",
										ni, curP, curImg, staleP, staleImg, act.Kind, before, after)
								}
								if changed && after >= before {
									t.Fatalf("placement state-changing op did not STRICTLY decrease measure (nodes=%d cur=(%d,%d) stale=(%d,%d) %s): %d -> %d",
										ni, curP, curImg, staleP, staleImg, act.Kind, before, after)
								}
							}
						}

						// (2) Revision reuse still satisfies half (a): never increases specMeasure when nodes are current.
						stReuse := &rankModelStore{
							nextRev: 100,
							units:   map[string]controller.UnitItem{"w-0": makeUnit(curP, curImg, 10)},
						}
						for _, act := range acts {
							if act.Kind == controller.ActionPatchStatus {
								continue
							}
							before := placementSpecMeasure(nodes, stReuse.listUnits())
							ok, _, err := stReuse.applyPlacementSpecOp(act)
							if err != nil {
								t.Fatalf("reuse applyPlacementSpecOp: %v", err)
							}
							if ok {
								reuseWrites++
								after := placementSpecMeasure(nodes, stReuse.listUnits())
								if after > before {
									t.Fatalf("placement specMeasure INCREASED under rev reuse (nodes=%d): %d -> %d", ni, before, after)
								}
							}
						}
					}
				}
			}
		}
	}

	if monotoneWrites == 0 || applyWrites == 0 || pruneWrites == 0 || reuseWrites == 0 {
		t.Fatalf("vacuous placement grid: monotone=%d apply=%d prune=%d reuse=%d", monotoneWrites, applyWrites, pruneWrites, reuseWrites)
	}

	// Negative control: when externally-written Nodes are stale, specRank CAN strictly increase.
	staleNodes := []work.NodeCandidate{{Name: "node-a", State: detector.StateReady, Evictable: false}}
	liveNodes := []work.NodeCandidate{{Name: "node-a", State: detector.StateNotReady, Evictable: true}}
	u := makeUnit(0, 0, 10)
	acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{Tenant: "acme", Unit: u, Nodes: staleNodes})
	if err != nil {
		t.Fatalf("stale-node ReconcilePlacement: %v", err)
	}
	st := &rankModelStore{nextRev: 100, units: map[string]controller.UnitItem{"w-0": u}}
	before := placementSpecMeasure(liveNodes, st.listUnits())
	ok, _, err := st.applyPlacementSpecOp(acts[0])
	if err != nil || !ok {
		t.Fatalf("stale-node applyPlacementSpecOp = (%v, %v), want (true, nil)", ok, err)
	}
	after := placementSpecMeasure(liveNodes, st.listUnits())
	if after <= before {
		t.Fatalf("negative control failed: expected stale nodes to allow specMeasure increase, got %d -> %d", before, after)
	}
}

func TestSpecRankPlacementDeviceAllocations(t *testing.T) {
	readyNodes := []work.NodeCandidate{
		{Name: "node-a", State: detector.StateReady},
	}
	ownerRef := lkal.Ref{work.QualifiedWorkload, "gpu"}
	reqA := mustParseRecord(t, `class = "gpu", count = 1, container = "main"`)
	reqB := mustParseRecord(t, `class = "gpu", count = 1, container = "side"`)
	devsA := mustParseRecord(t, `gpu0 { class = "gpu", count = 1, container = "main" }`)
	topoA := mustParseRecord(t, `nvlink { requests = ["gpu0"], relation = .same, level = .numa }`)
	containers := map[string]work.ContainerSpec{
		"main": {Order: 10, Image: "app:v1"},
		"side": {Order: 20, Image: "side:v1"},
	}

	cases := []struct {
		name string
		unit controller.UnitItem
	}{
		{
			name: "D2_unallocated",
			unit: controller.UnitItem{
				Name: "gpu-0", Revision: 10,
				Spec: work.UnitSpec{
					Owner: ownerRef, Containers: containers, Devices: devsA,
					Placement: &work.Placement{Node: "node-a", Epoch: 1},
				},
			},
		},
		{
			name: "D3_orphan_with_current",
			unit: controller.UnitItem{
				Name: "gpu-0", Revision: 10,
				Spec: work.UnitSpec{
					Owner: ownerRef, Containers: containers, Devices: devsA,
					Placement: &work.Placement{
						Node: "node-a", Epoch: 1,
						Devices: map[string]work.DeviceAllocation{
							"gpu0": {ForNode: "node-a", ForRequest: reqA, IDs: []string{"gpu-0"}},
							"gpu1": {ForNode: "node-a", ForRequest: reqB, IDs: []string{"gpu-1"}},
						},
					},
				},
			},
		},
		{
			name: "D3_nondev_orphan_and_topology",
			unit: controller.UnitItem{
				Name: "gpu-0", Revision: 10,
				Spec: work.UnitSpec{
					Owner: ownerRef, Containers: containers,
					Placement: &work.Placement{
						Node: "node-a", Epoch: 1, ForTopology: topoA,
						Devices: map[string]work.DeviceAllocation{
							"gpu0": {ForNode: "node-a", ForRequest: reqA, IDs: []string{"gpu-0"}},
						},
					},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
				Tenant: "acme",
				Unit:   tc.unit,
				Nodes:  readyNodes,
			})
			if err != nil {
				t.Fatalf("ReconcilePlacement: %v", err)
			}
			st := &rankModelStore{
				nextRev: 100,
				units:   map[string]controller.UnitItem{"gpu-0": tc.unit},
			}
			writes := 0
			for _, act := range acts {
				if act.Kind == controller.ActionPatchStatus {
					continue
				}
				before := placementSpecMeasure(readyNodes, st.listUnits())
				ok, changed, err := st.applyPlacementSpecOp(act)
				if err != nil || !ok || !changed {
					t.Fatalf("applyPlacementSpecOp = (%v, %v, %v), want (true, true, nil)", ok, changed, err)
				}
				after := placementSpecMeasure(readyNodes, st.listUnits())
				if before != 2 || after != 0 {
					t.Fatalf("specMeasure transition = %d -> %d, want 2 -> 0", before, after)
				}
				writes++
			}
			if writes != 1 {
				t.Fatalf("spec writes = %d, want 1", writes)
			}
		})
	}

	t.Run("EvictNonDeviceWithOrphanAllocTwoStep3To2To0", func(t *testing.T) {
		evictNodes := []work.NodeCandidate{
			{Name: "node-a", State: detector.StateNotReady, Evictable: true},
			{Name: "node-b", State: detector.StateReady, Evictable: false},
		}
		u := controller.UnitItem{
			Name: "gpu-0", Revision: 10,
			Spec: work.UnitSpec{
				Owner: ownerRef, Containers: containers,
				Placement: &work.Placement{
					Node: "node-a", Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu0": {ForNode: "node-a", ForRequest: reqA, IDs: []string{"gpu-0"}},
					},
				},
			},
		}
		st := &rankModelStore{
			nextRev: 100,
			units:   map[string]controller.UnitItem{"gpu-0": u},
		}
		if got := placementSpecMeasure(evictNodes, st.listUnits()); got != 3 {
			t.Fatalf("initial PlacementSpecMeasure = %d, want 3", got)
		}
		acts1, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme", Unit: st.units["gpu-0"], Nodes: evictNodes,
		})
		if err != nil {
			t.Fatalf("step 1 ReconcilePlacement: %v", err)
		}
		if len(acts1) == 0 || acts1[0].Kind != controller.ActionPrune {
			t.Fatalf("step 1 actions = %+v, want ActionPrune first", acts1)
		}
		ok, changed, err := st.applyPlacementSpecOp(acts1[0])
		if err != nil || !ok || !changed {
			t.Fatalf("step 1 applyPlacementSpecOp = (%v, %v, %v), want (true, true, nil)", ok, changed, err)
		}
		if got := placementSpecMeasure(evictNodes, st.listUnits()); got != 2 {
			t.Fatalf("after Prune PlacementSpecMeasure = %d, want 2", got)
		}
		if got := controller.PlacementSpecRank(evictNodes, st.listUnits()); got != 2 {
			t.Fatalf("after Prune PlacementSpecRank = %d, want 2", got)
		}
		acts2, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme", Unit: st.units["gpu-0"], Nodes: evictNodes,
		})
		if err != nil {
			t.Fatalf("step 2 ReconcilePlacement: %v", err)
		}
		if len(acts2) == 0 || acts2[0].Kind != controller.ActionApply {
			t.Fatalf("step 2 actions = %+v, want ActionApply first", acts2)
		}
		ok, changed, err = st.applyPlacementSpecOp(acts2[0])
		if err != nil || !ok || !changed {
			t.Fatalf("step 2 applyPlacementSpecOp = (%v, %v, %v), want (true, true, nil)", ok, changed, err)
		}
		if got := placementSpecMeasure(evictNodes, st.listUnits()); got != 0 {
			t.Fatalf("after Apply PlacementSpecMeasure = %d, want 0", got)
		}
		if got := controller.PlacementSpecRank(evictNodes, st.listUnits()); got != 0 {
			t.Fatalf("after Apply PlacementSpecRank = %d, want 0", got)
		}
	})
}

func TestSpecRankMonotonicitySeededRandomTracesOnRealObjects(t *testing.T) {
	ctx := context.Background()
	images := []string{"app:v1", "app:v2", "app:v3"}
	envs := []map[string]string{
		{"A": "1"},
		{"A": "1", "B": "2"},
		{"A": "2"},
	}
	refsChoices := []map[string]lkal.Ref{
		nil,
		{"cfg": {work.QualifiedConfigMap, "cm-a"}},
		{"cfg": {work.QualifiedConfigMap, "cm-a"}, "extra": {work.QualifiedConfigMap, "cm-b"}},
	}
	mountsChoices := []map[string]work.Mount{
		nil,
		{"cfg": {Source: "tmpfs", Destination: "/cfg", Type: "tmpfs", Options: []string{"ro"}}},
		{"cfg": {Source: "/srv/cfg", Destination: "/cfg"}},
		{"cfg": {Source: "/srv/cfg", Destination: "/cfg"}, "data": {Source: "/var/data", Destination: "/data"}},
	}
	commands := [][]string{nil, {"/bin/app"}}
	argsChoices := [][]string{nil, {"--serve"}}
	workDirs := []string{"", "/app"}
	restarts := []string{"", "always", "onFailure"}
	stopGraces := []*int64{nil, int64Ptr(5000)}

	var (
		wlSpecWrites    int
		wlLaterOpWrites int
		wlCreates       int
		wlApplyExacts   int
		wlDeletes       int
		plSpecWrites    int
		plApplies       int
		plPrunes        int
	)

	listUnitsFromObjects := func(t *testing.T, objs *resource.Objects) []controller.UnitItem {
		t.Helper()
		lr, err := objs.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
		if err != nil {
			t.Fatalf("List units: %v", err)
		}
		out := make([]controller.UnitItem, len(lr.Items))
		for i, doc := range lr.Items {
			u, derr := controller.DecodeUnitItem(doc)
			if derr != nil {
				t.Fatalf("DecodeUnitItem: %v", derr)
			}
			out[i] = u
		}
		return out
	}
	listNodesFromReg := func(t *testing.T, nReg *liveness.Registry) []work.NodeCandidate {
		t.Helper()
		recs, _, err := nReg.List(ctx)
		if err != nil {
			t.Fatalf("List nodes: %v", err)
		}
		out := make([]work.NodeCandidate, len(recs))
		for i, r := range recs {
			out[i] = work.NodeCandidateFromRecords(r, nil)
		}
		return out
	}

	for seed := uint64(1); seed <= 30; seed++ {
		rng := sim.NewDetRand(seed * 7919)
		tc := newTestCluster(t, "acme", seed)
		nodeNames := []string{"node-a", "node-b"}
		if seed%2 == 0 {
			nodeNames = []string{"node-a"}
		}
		for _, n := range nodeNames {
			tc.addReadyNode(t, n)
		}
		for _, cmName := range []string{"cm-a", "cm-b"} {
			cmSpec, _ := work.EncodeConfigMapSpec(work.ConfigMapSpec{Data: map[string]string{"name": cmName}})
			cmObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindConfigMap, Name: cmName}
			if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(cmObj, 0, cmSpec)); err != nil {
				t.Fatalf("seed %d create %s: %v", seed, cmName, err)
			}
		}
		// Seed a foreign workload and child unit to ensure w never modifies foreign units.
		otherWlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "other"}
		otherWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("foreign:v1")})
		otherWlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(otherWlObj, 0, otherWlSpec))
		if err != nil {
			t.Fatalf("seed %d create other workload: %v", seed, err)
		}
		otherUnitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "other-0"}
		otherUnitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "other"},
			OwnerUID:   controller.EnvelopeUID(otherWlDoc),
			Containers: singleContainer("foreign:v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(otherUnitObj, 0, otherUnitSpec), resource.ApplyOptions{CreateOnly: true}); err != nil {
			t.Fatalf("seed %d create other-0: %v", seed, err)
		}

		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		initSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 2,
			Template: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"main": {
						Order:      10,
						Image:      images[0],
						Env:        envs[1],
						Mounts:     mountsChoices[1],
						Command:    commands[1],
						Args:       argsChoices[1],
						WorkingDir: workDirs[1],
					},
				},
			},
			Refs: refsChoices[2],
		})
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initSpec)); err != nil {
			t.Fatalf("seed %d create w: %v", seed, err)
		}

		type histEntry struct {
			wlSnap controller.WorkloadSnapshot
			nodes  []work.NodeCandidate
			units  []controller.UnitItem
		}
		var history []histEntry
		recordHist := func() {
			wlDoc, err := tc.objects.Get(ctx, wlObj)
			if err != nil {
				t.Fatalf("get w: %v", err)
			}
			wlItem, _ := controller.DecodeWorkloadItem(wlDoc)
			units := listUnitsFromObjects(t, tc.objects)
			nodes := listNodesFromReg(t, tc.nodes)
			wlCopy := wlItem
			history = append(history, histEntry{
				wlSnap: controller.WorkloadSnapshot{Tenant: "acme", WorkloadName: wlCopy.Name, Workload: &wlCopy, Units: slices.Clone(units)},
				nodes:  slices.Clone(nodes),
				units:  slices.Clone(units),
			})
		}
		recordHist()

		for step := range 18 {
			action := rng.Int64N(6)
			switch action {
			case 0:
				// Update workload desired spec (external input change).
				wlDoc, _ := tc.objects.Get(ctx, wlObj)
				rep := rng.Int64N(4) // 0..3
				img := images[rng.Int64N(int64(len(images)))]
				env := envs[rng.Int64N(int64(len(envs)))]
				rf := refsChoices[rng.Int64N(int64(len(refsChoices)))]
				mt := mountsChoices[rng.Int64N(int64(len(mountsChoices)))]
				cmd := commands[rng.Int64N(int64(len(commands)))]
				arg := argsChoices[rng.Int64N(int64(len(argsChoices)))]
				wd := workDirs[rng.Int64N(int64(len(workDirs)))]
				rs := restarts[rng.Int64N(int64(len(restarts)))]
				sg := stopGraces[rng.Int64N(int64(len(stopGraces)))]
				// Objects.Update completes workload.schema.lkal defaults on stored workloads.
				containers := map[string]work.ContainerSpec{
					"main": {
						Order:      10,
						Image:      img,
						Env:        env,
						Mounts:     mt,
						Command:    cmd,
						Args:       arg,
						WorkingDir: wd,
					},
				}
				if rng.Int64N(2) == 1 {
					containers["side"] = work.ContainerSpec{Order: 20, Image: "side:v1"}
				}
				spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
					Replicas: rep,
					Template: work.UnitTemplate{
						Containers:  containers,
						Restart:     rs,
						StopGraceMs: cloneInt64Ptr(sg),
					},
					Refs: rf,
				})
				_, _ = tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlDoc), spec))
			case 1:
				// Flip a node between Ready and Evictable (external input change).
				nodeName := nodeNames[rng.Int64N(int64(len(nodeNames)))]
				rec, err := tc.nodes.Get(ctx, nodeName)
				if err == nil {
					ts := int64(5000 + step*100)
					if rec.State == detector.StateReady {
						_, _ = tc.nodes.SetNotReady(ctx, rec, ts)
						if rec2, gerr := tc.nodes.Get(ctx, nodeName); gerr == nil {
							_, _ = tc.nodes.GrantEviction(ctx, rec2, ts+10, len(nodeNames))
						}
					} else {
						_, _ = tc.nodes.SetReady(ctx, rec, ts)
					}
				}
			case 2, 3:
				// Replay workload spec ops from a historical snapshot whose workload spec & generation match current store!
				wlDoc, _ := tc.objects.Get(ctx, wlObj)
				curWl, _ := controller.DecodeWorkloadItem(wlDoc)
				var matching []histEntry
				for _, h := range history {
					if h.wlSnap.Workload.Generation == curWl.Generation &&
						controller.WorkloadSpecsEqual(h.wlSnap.Workload.Spec, curWl.Spec) {
						matching = append(matching, h)
					}
				}
				if len(matching) == 0 {
					continue
				}
				chosen := matching[rng.Int64N(int64(len(matching)))]
				acts, err := controller.ReconcileWorkload(chosen.wlSnap)
				if err != nil {
					t.Fatalf("ReconcileWorkload: %v", err)
				}
				specIdx := 0
				for _, act := range acts {
					if act.Kind == controller.ActionUpdateStatus {
						continue
					}
					if act.Object.Name == otherUnitObj.Name {
						t.Fatalf("seed=%d step=%d ReconcileWorkload targeted foreign unit %s", seed, step, otherUnitObj.Name)
					}
					beforeUnits := listUnitsFromObjects(t, tc.objects)
					beforeRank := workloadSpecRank(curWl, beforeUnits)
					var werr error
					switch act.Kind {
					case controller.ActionApply:
						opts := resource.ApplyOptions{}
						if act.ExpectedRev == 0 {
							opts.CreateOnly = true
						}
						_, werr = tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), opts)
					case controller.ActionApplyExact:
						_, werr = tc.objects.ApplyExact(ctx, pWorkload, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), resource.ApplyOptions{})
					case controller.ActionDelete:
						werr = tc.objects.Delete(ctx, act.Object, act.ExpectedRev)
					}
					if werr == nil {
						afterUnits := listUnitsFromObjects(t, tc.objects)
						afterRank := workloadSpecRank(curWl, afterUnits)
						wlSpecWrites++
						if specIdx > 0 {
							wlLaterOpWrites++
						}
						switch act.Kind {
						case controller.ActionApply:
							if act.ExpectedRev == 0 {
								wlCreates++
							} else {
								t.Fatalf("unexpected non-create ActionApply in ReconcileWorkload: %+v", act)
							}
						case controller.ActionApplyExact:
							wlApplyExacts++
						case controller.ActionDelete:
							wlDeletes++
						}
						if afterRank > beforeRank {
							t.Fatalf("seed=%d step=%d wl %s %s increased specRank %d -> %d",
								seed, step, act.Kind, act.Object.Name, beforeRank, afterRank)
						}
						if unitsSpecsChanged(beforeUnits, afterUnits) && afterRank >= beforeRank {
							t.Fatalf("seed=%d step=%d wl state-changing %s %s did not strictly decrease specRank %d -> %d\ncurWl=%+v\nbefore=%+v\nafter=%+v",
								seed, step, act.Kind, act.Object.Name, beforeRank, afterRank, curWl.Spec, beforeUnits, afterUnits)
						}
					}
					specIdx++
				}
			case 4, 5:
				// Replay placement spec ops from a historical snapshot whose Nodes match current store Nodes!
				curNodes := listNodesFromReg(t, tc.nodes)
				var matching []histEntry
				for _, h := range history {
					if controller.NodeCandidatesEqual(h.nodes, curNodes) && len(h.units) > 0 {
						matching = append(matching, h)
					}
				}
				if len(matching) == 0 {
					continue
				}
				chosen := matching[rng.Int64N(int64(len(matching)))]
				staleU := chosen.units[rng.Int64N(int64(len(chosen.units)))]
				acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
					Tenant: "acme",
					Unit:   staleU,
					Nodes:  chosen.nodes,
				})
				if err != nil {
					t.Fatalf("ReconcilePlacement: %v", err)
				}
				for _, act := range acts {
					if act.Kind == controller.ActionPatchStatus {
						continue
					}
					beforeUnits := listUnitsFromObjects(t, tc.objects)
					beforeRank := placementSpecMeasure(curNodes, beforeUnits)
					var werr error
					switch act.Kind {
					case controller.ActionApply:
						_, werr = tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), resource.ApplyOptions{})
					case controller.ActionPrune:
						_, werr = tc.objects.Prune(ctx, pPlacement, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), resource.ApplyOptions{})
					}
					if werr == nil {
						afterUnits := listUnitsFromObjects(t, tc.objects)
						afterRank := placementSpecMeasure(curNodes, afterUnits)
						plSpecWrites++
						switch act.Kind {
						case controller.ActionApply:
							plApplies++
						case controller.ActionPrune:
							plPrunes++
						}
						if afterRank > beforeRank {
							t.Fatalf("seed=%d step=%d pl %s %s increased specMeasure %d -> %d",
								seed, step, act.Kind, act.Object.Name, beforeRank, afterRank)
						}
						if unitsSpecsChanged(beforeUnits, afterUnits) && afterRank >= beforeRank {
							t.Fatalf("seed=%d step=%d pl state-changing %s %s did not strictly decrease specMeasure %d -> %d",
								seed, step, act.Kind, act.Object.Name, beforeRank, afterRank)
						}
					}
				}
			}
			recordHist()
		}
	}

	if wlSpecWrites == 0 || wlLaterOpWrites == 0 || wlCreates == 0 || wlApplyExacts == 0 || wlDeletes == 0 ||
		plSpecWrites == 0 || plApplies == 0 || plPrunes == 0 {
		t.Fatalf("vacuous random trace test: wl=%d (later=%d create=%d applyExact=%d del=%d) pl=%d (apply=%d prune=%d)",
			wlSpecWrites, wlLaterOpWrites, wlCreates, wlApplyExacts, wlDeletes, plSpecWrites, plApplies, plPrunes)
	}
}

func TestSpecRankWorkloadRetirementFieldsOnRealObjects(t *testing.T) {
	ctx := context.Background()
	cmA := lkal.Ref{work.QualifiedConfigMap, "cm-a"}
	cmB := lkal.Ref{work.QualifiedConfigMap, "cm-b"}

	cases := []struct {
		name           string
		from           work.WorkloadSpec
		to             work.WorkloadSpec
		wantPassKinds  []controller.ActionKind
		wantPassBefore []int
		wantPassAfter  []int
	}{
		{
			name: "RetireRefKeyWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v1"),
				Refs:     map[string]lkal.Ref{"cfg": cmA, "old": cmB},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v2"),
				Refs:     map[string]lkal.Ref{"cfg": cmA},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireAllRefsWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v1"),
				Refs:     map[string]lkal.Ref{"cfg": cmA},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v2"),
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireContainerKeyOnly",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1"},
						"side": {Order: 20, Image: "side:v1"},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v1"),
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireContainerKeyWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1"},
						"side": {Order: 20, Image: "side:v1"},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v2"),
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{6},
			wantPassAfter:  []int{0},
		},
		{
			name: "AddContainer",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v1"),
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1"},
						"side": {Order: 20, Image: "side:v1"},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "ChangeRuntimeClassOnly",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v1"),
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers:   singleContainer("app:v1"),
					RuntimeClass: "kata",
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{2},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireEnvKeyWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1", Env: map[string]string{"KEEP": "1", "OLD": "1"}},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v2", Env: map[string]string{"KEEP": "1"}},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireEnvKeyOnly",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1", Env: map[string]string{"KEEP": "1", "OLD": "1"}},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1", Env: map[string]string{"KEEP": "1"}},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{2},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireMountKeyWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {
							Order: 10,
							Image: "app:v1",
							Mounts: map[string]work.Mount{
								"cfg":   {Source: "/srv/cfg", Destination: "/cfg"},
								"extra": {Source: "/var/tmp", Destination: "/tmp"},
							},
						},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {
							Order: 10,
							Image: "app:v2",
							Mounts: map[string]work.Mount{
								"cfg": {Source: "/srv/cfg", Destination: "/cfg"},
							},
						},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{6},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireMountOptionsWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {
							Order: 10,
							Image: "app:v1",
							Mounts: map[string]work.Mount{
								"cfg": {Source: "/srv/cfg", Destination: "/cfg", Options: []string{"ro"}},
							},
						},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {
							Order: 10,
							Image: "app:v2",
							Mounts: map[string]work.Mount{
								"cfg": {Source: "/srv/cfg", Destination: "/cfg"},
							},
						},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireCommandWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1", Command: []string{"/bin/app"}},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v2"),
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireArgsWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1", Args: []string{"--serve"}},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v2"),
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireWorkingDirWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "app:v1", WorkingDir: "/app"},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v2"),
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RevertDefaultedFieldsWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {
							Order: 10,
							Image: "app:v1",
							Mounts: map[string]work.Mount{
								"cfg": {Source: "tmpfs", Destination: "/cfg", Type: "tmpfs"},
							},
						},
					},
					RuntimeClass: "kata",
					Restart:      "always",
					StopGraceMs:  int64Ptr(5000),
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{
						"main": {
							Order: 10,
							Image: "app:v2",
							Mounts: map[string]work.Mount{
								"cfg": {Source: "/srv/cfg", Destination: "/cfg"},
							},
						},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApplyExact},
			wantPassBefore: []int{12},
			wantPassAfter:  []int{0},
		},
	}

	for i, tcCase := range cases {
		t.Run(tcCase.name, func(t *testing.T) {
			tc := newTestCluster(t, "acme", uint64(900+i))
			for _, cmName := range []string{"cm-a", "cm-b"} {
				cmSpec, _ := work.EncodeConfigMapSpec(work.ConfigMapSpec{Data: map[string]string{"name": cmName}})
				cmObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindConfigMap, Name: cmName}
				if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(cmObj, 0, cmSpec)); err != nil {
					t.Fatalf("create %s: %v", cmName, err)
				}
			}
			// Foreign workload & unit must never be touched.
			otherWlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "other"}
			otherWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("other:v1")})
			otherWlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(otherWlObj, 0, otherWlSpec))
			if err != nil {
				t.Fatalf("create other workload: %v", err)
			}
			otherUnitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "other-0"}
			otherUnitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "other"},
				OwnerUID:   controller.EnvelopeUID(otherWlDoc),
				Containers: singleContainer("other:v1"),
			})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(otherUnitObj, 0, otherUnitSpec), resource.ApplyOptions{CreateOnly: true}); err != nil {
				t.Fatalf("create other-0: %v", err)
			}

			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
			fromSpec, err := work.EncodeWorkloadSpec(tcCase.from)
			if err != nil {
				t.Fatalf("EncodeWorkloadSpec(from): %v", err)
			}
			wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, fromSpec))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}

			listUnits := func() []controller.UnitItem {
				lr, lerr := tc.objects.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
				if lerr != nil {
					t.Fatalf("list units: %v", lerr)
				}
				out := make([]controller.UnitItem, len(lr.Items))
				for idx, doc := range lr.Items {
					u, derr := controller.DecodeUnitItem(doc)
					if derr != nil {
						t.Fatalf("decode unit: %v", derr)
					}
					out[idx] = u
				}
				return out
			}

			runPass := func(wantKind controller.ActionKind, wantBefore, wantAfter int) int {
				curWlDoc, _ := tc.objects.Get(ctx, wlObj)
				curWl, _ := controller.DecodeWorkloadItem(curWlDoc)
				units := listUnits()
				acts, rerr := controller.ReconcileWorkload(controller.WorkloadSnapshot{
					Tenant:       "acme",
					WorkloadName: curWl.Name,
					Workload:     &curWl,
					Units:        units,
				})
				if rerr != nil {
					t.Fatalf("ReconcileWorkload: %v", rerr)
				}
				writes := 0
				for _, act := range acts {
					if act.Kind == controller.ActionUpdateStatus {
						continue
					}
					if act.Object.Name == otherUnitObj.Name {
						t.Fatalf("ReconcileWorkload targeted foreign unit %s", otherUnitObj.Name)
					}
					if act.Kind != wantKind {
						t.Fatalf("spec op kind = %s, want %s", act.Kind, wantKind)
					}
					beforeUnits := listUnits()
					beforeRank := workloadSpecRank(curWl, beforeUnits)
					var werr error
					switch act.Kind {
					case controller.ActionApply:
						opts := resource.ApplyOptions{}
						if act.ExpectedRev == 0 {
							opts.CreateOnly = true
						}
						_, werr = tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), opts)
					case controller.ActionApplyExact:
						_, werr = tc.objects.ApplyExact(ctx, pWorkload, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), resource.ApplyOptions{})
					case controller.ActionDelete:
						werr = tc.objects.Delete(ctx, act.Object, act.ExpectedRev)
					}
					if werr != nil {
						t.Fatalf("spec op %s %s failed: %v", act.Kind, act.Object.Name, werr)
					}
					writes++
					afterUnits := listUnits()
					afterRank := workloadSpecRank(curWl, afterUnits)
					if afterRank > beforeRank {
						t.Fatalf("%s increased workloadSpecRank %d -> %d", act.Kind, beforeRank, afterRank)
					}
					if !unitsSpecsChanged(beforeUnits, afterUnits) {
						t.Fatalf("%s produced no spec change (rank %d -> %d)", act.Kind, beforeRank, afterRank)
					}
					if afterRank >= beforeRank {
						t.Fatalf("%s did not strictly decrease workloadSpecRank %d -> %d", act.Kind, beforeRank, afterRank)
					}
					if beforeRank != wantBefore || afterRank != wantAfter {
						t.Fatalf("%s rank transition = %d -> %d, want %d -> %d", act.Kind, beforeRank, afterRank, wantBefore, wantAfter)
					}
				}
				return writes
			}

			// Step 1: create initial child unit matching tcCase.from (verifies Refs/Template creation strictly drops rank 2 -> 0).
			if w := runPass(controller.ActionApply, 2, 0); w != 1 {
				t.Fatalf("initial create writes = %d, want 1", w)
			}
			curWlDoc, _ := tc.objects.Get(ctx, wlObj)
			curWl, _ := controller.DecodeWorkloadItem(curWlDoc)
			if r := workloadSpecRank(curWl, listUnits()); r != 0 {
				t.Fatalf("rank after initial create = %d, want 0", r)
			}

			// Step 2: update workload from -> to (Objects.Update runs workload.schema.lkal Complete).
			toSpec, err := work.EncodeWorkloadSpec(tcCase.to)
			if err != nil {
				t.Fatalf("EncodeWorkloadSpec(to): %v", err)
			}
			wlDoc, err = tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlDoc), toSpec))
			if err != nil {
				t.Fatalf("update workload to: %v", err)
			}
			_ = wlDoc

			for passIdx, wantKind := range tcCase.wantPassKinds {
				if w := runPass(wantKind, tcCase.wantPassBefore[passIdx], tcCase.wantPassAfter[passIdx]); w != 1 {
					t.Fatalf("pass %d (%s) writes = %d, want 1", passIdx+1, wantKind, w)
				}
			}
			finalWlDoc, _ := tc.objects.Get(ctx, wlObj)
			finalWl, _ := controller.DecodeWorkloadItem(finalWlDoc)
			finalUnits := listUnits()
			if r := workloadSpecRank(finalWl, finalUnits); r != 0 {
				t.Fatalf("final workloadSpecRank = %d, want 0", r)
			}
		})
	}
}

func unitsSpecsChanged(before, after []controller.UnitItem) bool {
	if len(before) != len(after) {
		return true
	}
	byName := make(map[string]work.UnitSpec, len(before))
	for _, u := range before {
		byName[u.Name] = u.Spec
	}
	for _, u := range after {
		prev, ok := byName[u.Name]
		if !ok || !unitSpecsEqual(prev, u.Spec) {
			return true
		}
	}
	return false
}
