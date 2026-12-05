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

func unitMatchesDesiredWorkload(wl controller.WorkloadItem, u controller.UnitItem) bool {
	ownerRef := lkal.Ref{work.QualifiedWorkload, wl.Name}
	if !slices.Equal(u.Spec.Owner, ownerRef) {
		return false
	}
	if !refMapsEqual(wl.Spec.Refs, u.Spec.Refs) {
		return false
	}
	return controller.TemplateEquivalent(wl.Spec.Template, u.Spec.Template)
}

// workloadSpecRank computes the single canonical spec-only workload convergence rank
// (excluding status terms), matching Lean `2 * (badDesiredCount + retiredDesiredCount + surplusCount)`.
func workloadSpecRank(wl controller.WorkloadItem, units []controller.UnitItem) int {
	byName := make(map[string]controller.UnitItem, len(units))
	for _, u := range units {
		byName[u.Name] = u
	}
	desiredSet := make(map[string]struct{}, int(wl.Spec.Replicas))
	badDesired := 0
	retiredDesired := 0
	for i := range int(wl.Spec.Replicas) {
		name := controller.UnitName(wl.Name, i)
		desiredSet[name] = struct{}{}
		u, ok := byName[name]
		if !ok {
			badDesired++
			continue
		}
		if !unitMatchesDesiredWorkload(wl, u) {
			badDesired++
			if hasRetiredWorkloadFields(wl, u) {
				retiredDesired++
			}
		}
	}
	ownerRef := lkal.Ref{work.QualifiedWorkload, wl.Name}
	surplus := 0
	for _, u := range units {
		if !slices.Equal(u.Spec.Owner, ownerRef) {
			continue
		}
		if _, keep := desiredSet[u.Name]; !keep {
			surplus++
		}
	}
	return 2 * (badDesired + retiredDesired + surplus)
}

func hasRetiredWorkloadFields(wl controller.WorkloadItem, u controller.UnitItem) bool {
	for k := range u.Spec.Refs {
		if _, ok := wl.Spec.Refs[k]; !ok {
			return true
		}
	}
	for k := range u.Spec.Template.Env {
		if _, ok := wl.Spec.Template.Env[k]; !ok {
			return true
		}
	}
	for k, cm := range u.Spec.Template.Mounts {
		dm, ok := wl.Spec.Template.Mounts[k]
		if !ok {
			return true
		}
		if len(cm.Options) > 0 && len(dm.Options) == 0 {
			return true
		}
	}
	if len(u.Spec.Template.Command) > 0 && len(wl.Spec.Template.Command) == 0 {
		return true
	}
	if len(u.Spec.Template.Args) > 0 && len(wl.Spec.Template.Args) == 0 {
		return true
	}
	if u.Spec.Template.WorkingDir != "" && wl.Spec.Template.WorkingDir == "" {
		return true
	}
	return false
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
	return &cp
}

// applyUnitOwnedSpec models kisage ModeApply on workload-owned fields: sets declared leaves
// without deleting retired leaves and preserves sibling-owned placement.
func applyUnitOwnedSpec(cur, desired work.UnitSpec) work.UnitSpec {
	owner := slices.Clone(cur.Owner)
	if len(desired.Owner) > 0 {
		owner = slices.Clone(desired.Owner)
	}
	cmd := slices.Clone(cur.Template.Command)
	if len(desired.Template.Command) > 0 {
		cmd = slices.Clone(desired.Template.Command)
	}
	args := slices.Clone(cur.Template.Args)
	if len(desired.Template.Args) > 0 {
		args = slices.Clone(desired.Template.Args)
	}
	wd := cur.Template.WorkingDir
	if desired.Template.WorkingDir != "" {
		wd = desired.Template.WorkingDir
	}
	env := cloneEnvMap(cur.Template.Env)
	if len(desired.Template.Env) > 0 {
		if env == nil {
			env = make(map[string]string, len(desired.Template.Env))
		}
		for k, v := range desired.Template.Env {
			env[k] = v
		}
	}
	mounts := cloneMountMap(cur.Template.Mounts)
	if len(desired.Template.Mounts) > 0 {
		if mounts == nil {
			mounts = make(map[string]work.Mount, len(desired.Template.Mounts))
		}
		for k, dm := range desired.Template.Mounts {
			nm := cloneMount(dm)
			if cm, ok := cur.Template.Mounts[k]; ok {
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
	restart := cur.Template.Restart
	if desired.Template.Restart != "" {
		restart = desired.Template.Restart
	}
	stopGrace := cloneInt64Ptr(cur.Template.StopGraceMs)
	if desired.Template.StopGraceMs != nil {
		stopGrace = cloneInt64Ptr(desired.Template.StopGraceMs)
	}
	backoffBase := cloneInt64Ptr(cur.Template.BackoffBaseMs)
	if desired.Template.BackoffBaseMs != nil {
		backoffBase = cloneInt64Ptr(desired.Template.BackoffBaseMs)
	}
	backoffMax := cloneInt64Ptr(cur.Template.BackoffMaxMs)
	if desired.Template.BackoffMaxMs != nil {
		backoffMax = cloneInt64Ptr(desired.Template.BackoffMaxMs)
	}
	backoffReset := cloneInt64Ptr(cur.Template.BackoffResetMs)
	if desired.Template.BackoffResetMs != nil {
		backoffReset = cloneInt64Ptr(desired.Template.BackoffResetMs)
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
		Owner: owner,
		Template: work.ContainerTemplate{
			Image:          desired.Template.Image,
			Command:        cmd,
			Args:           args,
			Env:            env,
			Mounts:         mounts,
			WorkingDir:     wd,
			Restart:        restart,
			StopGraceMs:    stopGrace,
			BackoffBaseMs:  backoffBase,
			BackoffMaxMs:   backoffMax,
			BackoffResetMs: backoffReset,
		},
		Refs:      refs,
		Placement: clonePlacement(cur.Placement),
	}
}

// pruneUnitOwnedSpec models kisage ModePrune on workload-owned fields: deletes retired leaves
// only, defers declared/modified leaves, and preserves sibling-owned placement.
func pruneUnitOwnedSpec(cur, desired work.UnitSpec) work.UnitSpec {
	var cmd []string
	if len(desired.Template.Command) > 0 {
		cmd = slices.Clone(cur.Template.Command)
	}
	var args []string
	if len(desired.Template.Args) > 0 {
		args = slices.Clone(cur.Template.Args)
	}
	wd := ""
	if desired.Template.WorkingDir != "" {
		wd = cur.Template.WorkingDir
	}
	var env map[string]string
	for k, v := range cur.Template.Env {
		if _, ok := desired.Template.Env[k]; ok {
			if env == nil {
				env = make(map[string]string)
			}
			env[k] = v
		}
	}
	var mounts map[string]work.Mount
	for k, cm := range cur.Template.Mounts {
		dm, ok := desired.Template.Mounts[k]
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
		Owner: slices.Clone(cur.Owner),
		Template: work.ContainerTemplate{
			Image:          cur.Template.Image,
			Command:        cmd,
			Args:           args,
			Env:            env,
			Mounts:         mounts,
			WorkingDir:     wd,
			Restart:        cur.Template.Restart,
			StopGraceMs:    cloneInt64Ptr(cur.Template.StopGraceMs),
			BackoffBaseMs:  cloneInt64Ptr(cur.Template.BackoffBaseMs),
			BackoffMaxMs:   cloneInt64Ptr(cur.Template.BackoffMaxMs),
			BackoffResetMs: cloneInt64Ptr(cur.Template.BackoffResetMs),
		},
		Refs:      refs,
		Placement: clonePlacement(cur.Placement),
	}
}

func unitPlacementSpecBad(nodes []work.NodeCandidate, u controller.UnitItem) bool {
	if u.Spec.Placement == nil {
		_, ok := work.SelectPlacementNode(u.Name, nodes)
		return ok
	}
	return work.ShouldEvictPlacement(u.Spec.Placement.Node, nodes)
}

// placementSpecRank computes the spec-only placement convergence rank (excluding status terms),
// matching 2 * |{u | unitPlacementSpecBad(nodes, u)}|.
func placementSpecRank(nodes []work.NodeCandidate, units []controller.UnitItem) int {
	bad := 0
	for _, u := range units {
		if unitPlacementSpecBad(nodes, u) {
			bad++
		}
	}
	return 2 * bad
}

func unitSpecsEqual(a, b work.UnitSpec) bool {
	if !slices.Equal(a.Owner, b.Owner) || !refMapsEqual(a.Refs, b.Refs) || !controller.TemplateEquivalent(a.Template, b.Template) {
		return false
	}
	if (a.Placement == nil) != (b.Placement == nil) {
		return false
	}
	if a.Placement != nil && *a.Placement != *b.Placement {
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
		next.Spec.Placement = nil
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
	v1 := work.ContainerTemplate{
		Image: "app:v1",
		Env:   map[string]string{"KEEP": "1"},
		Mounts: map[string]work.Mount{
			"cfg": {Source: "/etc/cfg", Destination: "/cfg", Type: "bind"},
		},
		Restart:        "onFailure",
		StopGraceMs:    int64Ptr(10000),
		BackoffBaseMs:  int64Ptr(1000),
		BackoffMaxMs:   int64Ptr(300000),
		BackoffResetMs: int64Ptr(60000),
	}
	v1Refs := map[string]lkal.Ref{
		"cfg": {work.QualifiedConfigMap, "cm-a"},
	}
	v0Modified := work.ContainerTemplate{
		Image: "app:v0",
		Env:   map[string]string{"KEEP": "0"},
		Mounts: map[string]work.Mount{
			"cfg": {Source: "/etc/cfg", Destination: "/cfg", Type: "tmpfs"},
		},
		Restart:        "always",
		StopGraceMs:    int64Ptr(5000),
		BackoffBaseMs:  int64Ptr(1000),
		BackoffMaxMs:   int64Ptr(300000),
		BackoffResetMs: int64Ptr(60000),
	}
	v0Retired := work.ContainerTemplate{
		Image:      "app:v0",
		Command:    []string{"/bin/old"},
		Args:       []string{"--legacy"},
		WorkingDir: "/old",
		Env:        map[string]string{"KEEP": "1", "OLD": "1"},
		Mounts: map[string]work.Mount{
			"cfg":   {Source: "/etc/cfg", Destination: "/cfg", Type: "tmpfs", Options: []string{"ro"}},
			"extra": {Source: "/var/tmp", Destination: "/tmp", Type: "bind"},
		},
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
			Owner:    lkal.Ref{work.QualifiedWorkload, "other"},
			Template: work.ContainerTemplate{Image: "foreign:v1"},
		},
	}

	const slotStates = 6
	const totalCombos = slotStates * slotStates * slotStates

	slotToUnit := func(slot int, state int, rev int64) (controller.UnitItem, bool) {
		name := controller.UnitName("w", slot)
		switch state {
		case 0:
			return controller.UnitItem{}, false
		case 1:
			return controller.UnitItem{Name: name, Revision: rev, Spec: work.UnitSpec{Owner: ownerRef, Template: v1, Refs: v1Refs}}, true
		case 2:
			return controller.UnitItem{Name: name, Revision: rev, Spec: work.UnitSpec{Owner: ownerRef, Template: v1, Refs: v1Refs, Placement: &work.Placement{Node: "node-a", Epoch: 1}}}, true
		case 3:
			return controller.UnitItem{Name: name, Revision: rev, Spec: work.UnitSpec{Owner: ownerRef, Template: v0Modified, Refs: v1Refs}}, true
		case 4:
			return controller.UnitItem{Name: name, Revision: rev, Spec: work.UnitSpec{Owner: ownerRef, Template: v0Retired, Refs: v0Refs}}, true
		case 5:
			return controller.UnitItem{Name: name, Revision: rev, Spec: work.UnitSpec{Owner: ownerRef, Template: v0Retired, Refs: v0Refs, Placement: &work.Placement{Node: "node-a", Epoch: 1}}}, true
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
			Name: "w", Generation: 1, Revision: 1,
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
				Tenant:   "acme",
				Workload: wl,
				Units:    units,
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
		applyUpdateWrites   int
		pruneWrites         int
		deleteWrites        int
		reuseNonIncreaseOps int
	)

	for rep := range 3 {
		wl := controller.WorkloadItem{
			Name: "w", Generation: 1, Revision: 1,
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
									applyUpdateWrites++
								}
							case controller.ActionPrune:
								pruneWrites++
							case controller.ActionDelete:
								deleteWrites++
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

	if monotoneWrites == 0 || laterOpWrites == 0 || createWrites == 0 || applyUpdateWrites == 0 || pruneWrites == 0 || deleteWrites == 0 || reuseNonIncreaseOps == 0 {
		t.Fatalf("vacuous workload grid: monotone=%d later=%d create=%d applyUpd=%d prune=%d del=%d reuse=%d",
			monotoneWrites, laterOpWrites, createWrites, applyUpdateWrites, pruneWrites, deleteWrites, reuseNonIncreaseOps)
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
				Owner:     lkal.Ref{work.QualifiedWorkload, "w"},
				Template:  work.ContainerTemplate{Image: images[imgIdx]},
				Placement: pl,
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
							before := placementSpecRank(nodes, st.listUnits())
							ok, changed, err := st.applyPlacementSpecOp(act)
							if err != nil {
								t.Fatalf("applyPlacementSpecOp: %v", err)
							}
							if ok {
								after := placementSpecRank(nodes, st.listUnits())
								monotoneWrites++
								switch act.Kind {
								case controller.ActionApply:
									applyWrites++
								case controller.ActionPrune:
									pruneWrites++
								}
								if after > before {
									t.Fatalf("placement specRank INCREASED (nodes=%d cur=(%d,%d) stale=(%d,%d) %s): %d -> %d",
										ni, curP, curImg, staleP, staleImg, act.Kind, before, after)
								}
								if changed && after >= before {
									t.Fatalf("placement state-changing op did not STRICTLY decrease rank (nodes=%d cur=(%d,%d) stale=(%d,%d) %s): %d -> %d",
										ni, curP, curImg, staleP, staleImg, act.Kind, before, after)
								}
							}
						}

						// (2) Revision reuse still satisfies half (a): never increases specRank when nodes are current.
						stReuse := &rankModelStore{
							nextRev: 100,
							units:   map[string]controller.UnitItem{"w-0": makeUnit(curP, curImg, 10)},
						}
						for _, act := range acts {
							if act.Kind == controller.ActionPatchStatus {
								continue
							}
							before := placementSpecRank(nodes, stReuse.listUnits())
							ok, _, err := stReuse.applyPlacementSpecOp(act)
							if err != nil {
								t.Fatalf("reuse applyPlacementSpecOp: %v", err)
							}
							if ok {
								reuseWrites++
								after := placementSpecRank(nodes, stReuse.listUnits())
								if after > before {
									t.Fatalf("placement specRank INCREASED under rev reuse (nodes=%d): %d -> %d", ni, before, after)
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
	before := placementSpecRank(liveNodes, st.listUnits())
	ok, _, err := st.applyPlacementSpecOp(acts[0])
	if err != nil || !ok {
		t.Fatalf("stale-node applyPlacementSpecOp = (%v, %v), want (true, nil)", ok, err)
	}
	after := placementSpecRank(liveNodes, st.listUnits())
	if after <= before {
		t.Fatalf("negative control failed: expected stale nodes to allow specRank increase, got %d -> %d", before, after)
	}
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
		{"cfg": {Source: "/etc/cfg", Destination: "/cfg", Type: "tmpfs", Options: []string{"ro"}}},
		{"cfg": {Source: "/etc/cfg", Destination: "/cfg"}},
		{"cfg": {Source: "/etc/cfg", Destination: "/cfg"}, "data": {Source: "/var/data", Destination: "/data"}},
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
		wlUpdates       int
		wlPrunes        int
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
			out[i] = work.NodeCandidateFromRecord(r)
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
		otherWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: work.ContainerTemplate{Image: "foreign:v1"}})
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(otherWlObj, 0, otherWlSpec)); err != nil {
			t.Fatalf("seed %d create other workload: %v", seed, err)
		}
		otherUnitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "other-0"}
		otherUnitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "other"},
			Template: work.ContainerTemplate{Image: "foreign:v1"},
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(otherUnitObj, 0, otherUnitSpec), resource.ApplyOptions{CreateOnly: true}); err != nil {
			t.Fatalf("seed %d create other-0: %v", seed, err)
		}

		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		initSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 2,
			Template: work.ContainerTemplate{
				Image:      images[0],
				Env:        envs[1],
				Mounts:     mountsChoices[1],
				Command:    commands[1],
				Args:       argsChoices[1],
				WorkingDir: workDirs[1],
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
			history = append(history, histEntry{
				wlSnap: controller.WorkloadSnapshot{Tenant: "acme", Workload: wlItem, Units: slices.Clone(units)},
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
				spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
					Replicas: rep,
					Template: work.ContainerTemplate{
						Image:       img,
						Env:         env,
						Mounts:      mt,
						Command:     cmd,
						Args:        arg,
						WorkingDir:  wd,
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
						h.wlSnap.Workload.Spec.Replicas == curWl.Spec.Replicas &&
						refMapsEqual(h.wlSnap.Workload.Spec.Refs, curWl.Spec.Refs) &&
						controller.TemplateEquivalent(h.wlSnap.Workload.Spec.Template, curWl.Spec.Template) {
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
					case controller.ActionPrune:
						_, werr = tc.objects.Prune(ctx, pWorkload, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), resource.ApplyOptions{})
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
								wlUpdates++
							}
						case controller.ActionPrune:
							wlPrunes++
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
					if slices.Equal(h.nodes, curNodes) && len(h.units) > 0 {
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
					beforeRank := placementSpecRank(curNodes, beforeUnits)
					var werr error
					switch act.Kind {
					case controller.ActionApply:
						_, werr = tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), resource.ApplyOptions{})
					case controller.ActionPrune:
						_, werr = tc.objects.Prune(ctx, pPlacement, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), resource.ApplyOptions{})
					}
					if werr == nil {
						afterUnits := listUnitsFromObjects(t, tc.objects)
						afterRank := placementSpecRank(curNodes, afterUnits)
						plSpecWrites++
						switch act.Kind {
						case controller.ActionApply:
							plApplies++
						case controller.ActionPrune:
							plPrunes++
						}
						if afterRank > beforeRank {
							t.Fatalf("seed=%d step=%d pl %s %s increased specRank %d -> %d",
								seed, step, act.Kind, act.Object.Name, beforeRank, afterRank)
						}
						if unitsSpecsChanged(beforeUnits, afterUnits) && afterRank >= beforeRank {
							t.Fatalf("seed=%d step=%d pl state-changing %s %s did not strictly decrease specRank %d -> %d",
								seed, step, act.Kind, act.Object.Name, beforeRank, afterRank)
						}
					}
				}
			}
			recordHist()
		}
	}

	if wlSpecWrites == 0 || wlLaterOpWrites == 0 || wlCreates == 0 || wlUpdates == 0 || wlPrunes == 0 || wlDeletes == 0 ||
		plSpecWrites == 0 || plApplies == 0 || plPrunes == 0 {
		t.Fatalf("vacuous random trace test: wl=%d (later=%d create=%d upd=%d prune=%d del=%d) pl=%d (apply=%d prune=%d)",
			wlSpecWrites, wlLaterOpWrites, wlCreates, wlUpdates, wlPrunes, wlDeletes, plSpecWrites, plApplies, plPrunes)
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
				Template: work.ContainerTemplate{Image: "app:v1"},
				Refs:     map[string]lkal.Ref{"cfg": cmA, "old": cmB},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v2"},
				Refs:     map[string]lkal.Ref{"cfg": cmA},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune, controller.ActionApply},
			wantPassBefore: []int{4, 2},
			wantPassAfter:  []int{2, 0},
		},
		{
			name: "RetireAllRefsWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v1"},
				Refs:     map[string]lkal.Ref{"cfg": cmA},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v2"},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune, controller.ActionApply},
			wantPassBefore: []int{4, 2},
			wantPassAfter:  []int{2, 0},
		},
		{
			name: "RetireEnvKeyWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v1", Env: map[string]string{"KEEP": "1", "OLD": "1"}},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v2", Env: map[string]string{"KEEP": "1"}},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune, controller.ActionApply},
			wantPassBefore: []int{4, 2},
			wantPassAfter:  []int{2, 0},
		},
		{
			name: "RetireEnvKeyOnly",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v1", Env: map[string]string{"KEEP": "1", "OLD": "1"}},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v1", Env: map[string]string{"KEEP": "1"}},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune},
			wantPassBefore: []int{4},
			wantPassAfter:  []int{0},
		},
		{
			name: "RetireMountKeyWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{
					Image: "app:v1",
					Mounts: map[string]work.Mount{
						"cfg":   {Source: "/etc/cfg", Destination: "/cfg"},
						"extra": {Source: "/var/tmp", Destination: "/tmp"},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{
					Image: "app:v2",
					Mounts: map[string]work.Mount{
						"cfg": {Source: "/etc/cfg", Destination: "/cfg"},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune, controller.ActionApply},
			wantPassBefore: []int{4, 2},
			wantPassAfter:  []int{2, 0},
		},
		{
			name: "RetireMountOptionsWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{
					Image: "app:v1",
					Mounts: map[string]work.Mount{
						"cfg": {Source: "/etc/cfg", Destination: "/cfg", Options: []string{"ro"}},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{
					Image: "app:v2",
					Mounts: map[string]work.Mount{
						"cfg": {Source: "/etc/cfg", Destination: "/cfg"},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune, controller.ActionApply},
			wantPassBefore: []int{4, 2},
			wantPassAfter:  []int{2, 0},
		},
		{
			name: "RetireCommandWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v1", Command: []string{"/bin/app"}},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v2"},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune, controller.ActionApply},
			wantPassBefore: []int{4, 2},
			wantPassAfter:  []int{2, 0},
		},
		{
			name: "RetireArgsWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v1", Args: []string{"--serve"}},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v2"},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune, controller.ActionApply},
			wantPassBefore: []int{4, 2},
			wantPassAfter:  []int{2, 0},
		},
		{
			name: "RetireWorkingDirWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v1", WorkingDir: "/app"},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{Image: "app:v2"},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionPrune, controller.ActionApply},
			wantPassBefore: []int{4, 2},
			wantPassAfter:  []int{2, 0},
		},
		{
			name: "RevertDefaultedFieldsWithImageChange",
			from: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{
					Image:       "app:v1",
					Restart:     "always",
					StopGraceMs: int64Ptr(5000),
					Mounts: map[string]work.Mount{
						"cfg": {Source: "/etc/cfg", Destination: "/cfg", Type: "tmpfs"},
					},
				},
			},
			to: work.WorkloadSpec{
				Replicas: 1,
				Template: work.ContainerTemplate{
					Image: "app:v2",
					Mounts: map[string]work.Mount{
						"cfg": {Source: "/etc/cfg", Destination: "/cfg"},
					},
				},
			},
			wantPassKinds:  []controller.ActionKind{controller.ActionApply},
			wantPassBefore: []int{2},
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
			otherWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: work.ContainerTemplate{Image: "other:v1"}})
			_, _ = tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(otherWlObj, 0, otherWlSpec))
			otherUnitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "other-0"}
			otherUnitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:    lkal.Ref{work.QualifiedWorkload, "other"},
				Template: work.ContainerTemplate{Image: "other:v1"},
			})
			_, _ = tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(otherUnitObj, 0, otherUnitSpec), resource.ApplyOptions{CreateOnly: true})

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
					Tenant:   "acme",
					Workload: curWl,
					Units:    units,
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
					case controller.ActionPrune:
						_, werr = tc.objects.Prune(ctx, pWorkload, controller.BuildSpecEnvelope(act.Object, act.ExpectedRev, *act.Spec), resource.ApplyOptions{})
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
