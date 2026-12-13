package controller_test

import (
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func singleContainer(image string) map[string]work.ContainerSpec {
	return map[string]work.ContainerSpec{
		"main": {Order: 10, Image: image},
	}
}

func singleContainerTemplate(image string) work.UnitTemplate {
	return work.UnitTemplate{Containers: singleContainer(image)}
}

func baseTestTemplate(image string) work.UnitTemplate {
	return work.UnitTemplate{
		Containers:     singleContainer(image),
		RuntimeClass:   work.DefaultRuntimeClass,
		Restart:        "onFailure",
		StopGraceMs:    int64Ptr(10000),
		BackoffBaseMs:  int64Ptr(1000),
		BackoffMaxMs:   int64Ptr(300000),
		BackoffResetMs: int64Ptr(60000),
	}
}

func settledWorkloadStatus(gen, replicas int64) work.WorkloadStatus {
	return work.WorkloadStatus{
		ObservedGeneration: gen,
		DesiredUnits:       replicas,
		CurrentUnits:       replicas,
		ReadyUnits:         replicas,
		Conditions: map[string]work.Condition{
			work.ConditionReady:       {State: "true", Reason: "Available"},
			work.ConditionProgressing: {State: "false", Reason: "Settled"},
		},
	}
}

func reconcilingWorkloadStatus(gen, desired, current, ready int64) work.WorkloadStatus {
	return work.WorkloadStatus{
		ObservedGeneration: gen,
		DesiredUnits:       desired,
		CurrentUnits:       current,
		ReadyUnits:         ready,
		Conditions: map[string]work.Condition{
			work.ConditionReady:       {State: "false", Reason: "Reconciling"},
			work.ConditionProgressing: {State: "true", Reason: "Reconciling"},
		},
	}
}

func rogueUnit() controller.UnitItem {
	return controller.UnitItem{
		Name:     "rogue-k201",
		Revision: 0,
		Spec: work.UnitSpec{
			Owner:      nil,
			Containers: map[string]work.ContainerSpec{"main": {Order: 10, Image: ""}},
		},
		Status: work.UnitStatus{Phase: work.PhasePending},
	}
}

func TestCollectOwnedUnits(t *testing.T) {
	ownerWeb := lkal.Ref{work.QualifiedWorkload, "web"}
	units := []controller.UnitItem{
		{Name: "web-1", Revision: 2, Spec: work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("v1")}},
		{Name: "rogue-k201", Revision: 1, Spec: work.UnitSpec{Containers: singleContainer("rogue")}},
		{Name: "web-0", Revision: 1, Spec: work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("old")}},
		{Name: "web-0", Revision: 9, Spec: work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "other"}, Containers: singleContainer("foreign")}},
		{Name: "web-2", Revision: 3, Spec: work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "web", "extra"}, Containers: singleContainer("bad-ref")}},
		{Name: "web-0", Revision: 4, Spec: work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("new")}},
	}

	got := controller.CollectOwnedUnits("web", units)
	if len(got) != 2 {
		t.Fatalf("len(CollectOwnedUnits) = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].Name != "web-0" || got[0].Revision != 4 || got[0].Spec.Containers["main"].Image != "new" {
		t.Fatalf("got[0] = %+v, want web-0 rev=4 image=new", got[0])
	}
	if got[1].Name != "web-1" || got[1].Revision != 2 {
		t.Fatalf("got[1] = %+v, want web-1 rev=2", got[1])
	}

	// A trailing foreign unit with the same name must not erase an earlier owned entry.
	withTrailingForeign := []controller.UnitItem{
		{Name: "web-0", Revision: 5, Spec: work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("kept")}},
		{Name: "web-0", Revision: 6, Spec: work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "other"}, Containers: singleContainer("ignored")}},
	}
	got2 := controller.CollectOwnedUnits("web", withTrailingForeign)
	if len(got2) != 1 || got2[0].Spec.Containers["main"].Image != "kept" {
		t.Fatalf("trailing foreign erased owned unit: %+v", got2)
	}

	// Idempotence.
	again := controller.CollectOwnedUnits("web", got)
	if len(again) != len(got) || again[0].Name != got[0].Name || again[1].Name != got[1].Name {
		t.Fatalf("CollectOwnedUnits not idempotent: %+v vs %+v", again, got)
	}

	if empty := controller.CollectOwnedUnits("none", units); len(empty) != 0 {
		t.Fatalf("expected empty slice, got %+v", empty)
	}
}

func TestWorkloadSpecsEqualAndNodeCandidatesEqual(t *testing.T) {
	cloneSpec := func(s work.WorkloadSpec) work.WorkloadSpec {
		cs := make(map[string]work.ContainerSpec, len(s.Template.Containers))
		for k, c := range s.Template.Containers {
			c.Command = append([]string(nil), c.Command...)
			c.Args = append([]string(nil), c.Args...)
			if c.Env != nil {
				env := make(map[string]string, len(c.Env))
				for ek, ev := range c.Env {
					env[ek] = ev
				}
				c.Env = env
			}
			if c.Mounts != nil {
				ms := make(map[string]work.Mount, len(c.Mounts))
				for mk, mv := range c.Mounts {
					mv.Options = append([]string(nil), mv.Options...)
					ms[mk] = mv
				}
				c.Mounts = ms
			}
			cs[k] = c
		}
		out := s
		out.Template.Containers = cs
		out.Template.StopGraceMs = cloneInt64Ptr(s.Template.StopGraceMs)
		out.Template.BackoffBaseMs = cloneInt64Ptr(s.Template.BackoffBaseMs)
		out.Template.BackoffMaxMs = cloneInt64Ptr(s.Template.BackoffMaxMs)
		out.Template.BackoffResetMs = cloneInt64Ptr(s.Template.BackoffResetMs)
		out.Refs = cloneRefMap(s.Refs)
		return out
	}

	a := work.WorkloadSpec{
		Replicas: 2,
		Template: work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"main": {
					Order:      10,
					Image:      "app:v1",
					Command:    []string{"/app"},
					Args:       []string{"--run"},
					Env:        map[string]string{"K": "V"},
					Mounts:     map[string]work.Mount{"m": {Source: "/s", Destination: "/d", Type: "bind", Options: []string{"ro"}}},
					WorkingDir: "/w",
				},
			},
			RuntimeClass:   work.DefaultRuntimeClass,
			Restart:        "onFailure",
			StopGraceMs:    int64Ptr(10000),
			BackoffBaseMs:  int64Ptr(1000),
			BackoffMaxMs:   int64Ptr(300000),
			BackoffResetMs: int64Ptr(60000),
		},
		Refs: map[string]lkal.Ref{"cfg": {work.QualifiedConfigMap, "cm"}},
	}
	b := cloneSpec(a)
	if !controller.WorkloadSpecsEqual(a, b) {
		t.Fatal("identical workload specs reported unequal")
	}

	// Nil vs empty slices and maps are equal.
	emptyA := work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("app:v1")}
	emptyB := work.WorkloadSpec{
		Replicas: 1,
		Template: work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"main": {
					Order:   10,
					Image:   "app:v1",
					Command: []string{},
					Args:    []string{},
					Env:     map[string]string{},
					Mounts:  map[string]work.Mount{},
				},
			},
		},
		Refs: map[string]lkal.Ref{},
	}
	if !controller.WorkloadSpecsEqual(emptyA, emptyB) {
		t.Fatal("nil vs empty collections reported unequal")
	}

	// Schema defaults are NOT folded (exact structural equality).
	diffCases := []struct {
		name   string
		mutate func(*work.WorkloadSpec)
	}{
		{"replicas", func(s *work.WorkloadSpec) { s.Replicas = 3 }},
		{"container_added", func(s *work.WorkloadSpec) {
			s.Template.Containers["side"] = work.ContainerSpec{Order: 20, Image: "side:v1"}
		}},
		{"order", func(s *work.WorkloadSpec) {
			c := s.Template.Containers["main"]
			c.Order = 20
			s.Template.Containers["main"] = c
		}},
		{"image", func(s *work.WorkloadSpec) {
			c := s.Template.Containers["main"]
			c.Image = "app:v2"
			s.Template.Containers["main"] = c
		}},
		{"command", func(s *work.WorkloadSpec) {
			c := s.Template.Containers["main"]
			c.Command = []string{"/other"}
			s.Template.Containers["main"] = c
		}},
		{"args", func(s *work.WorkloadSpec) {
			c := s.Template.Containers["main"]
			c.Args = nil
			s.Template.Containers["main"] = c
		}},
		{"env", func(s *work.WorkloadSpec) {
			c := s.Template.Containers["main"]
			c.Env = map[string]string{"K": "X"}
			s.Template.Containers["main"] = c
		}},
		{"mount_type_default", func(s *work.WorkloadSpec) {
			c := s.Template.Containers["main"]
			c.Mounts = map[string]work.Mount{"m": {Source: "/s", Destination: "/d", Type: "", Options: []string{"ro"}}}
			s.Template.Containers["main"] = c
		}},
		{"mount_options", func(s *work.WorkloadSpec) {
			c := s.Template.Containers["main"]
			c.Mounts = map[string]work.Mount{"m": {Source: "/s", Destination: "/d", Type: "bind", Options: []string{"rw"}}}
			s.Template.Containers["main"] = c
		}},
		{"working_dir", func(s *work.WorkloadSpec) {
			c := s.Template.Containers["main"]
			c.WorkingDir = "/other"
			s.Template.Containers["main"] = c
		}},
		{"runtime_class_default", func(s *work.WorkloadSpec) { s.Template.RuntimeClass = "" }},
		{"runtime_class_val", func(s *work.WorkloadSpec) { s.Template.RuntimeClass = "kata" }},
		{"restart_default", func(s *work.WorkloadSpec) { s.Template.Restart = "" }},
		{"stop_grace_nil", func(s *work.WorkloadSpec) { s.Template.StopGraceMs = nil }},
		{"stop_grace_val", func(s *work.WorkloadSpec) { s.Template.StopGraceMs = int64Ptr(5000) }},
		{"backoff_base_nil", func(s *work.WorkloadSpec) { s.Template.BackoffBaseMs = nil }},
		{"backoff_max_nil", func(s *work.WorkloadSpec) { s.Template.BackoffMaxMs = nil }},
		{"backoff_reset_nil", func(s *work.WorkloadSpec) { s.Template.BackoffResetMs = nil }},
		{"refs", func(s *work.WorkloadSpec) { s.Refs = map[string]lkal.Ref{"cfg": {work.QualifiedConfigMap, "cm2"}} }},
	}
	for _, tc := range diffCases {
		t.Run(tc.name, func(t *testing.T) {
			mut := cloneSpec(b)
			tc.mutate(&mut)
			if controller.WorkloadSpecsEqual(a, mut) {
				t.Fatalf("expected WorkloadSpecsEqual false for %s", tc.name)
			}
		})
	}

	n1 := work.NodeCandidate{Name: "node-a", State: detector.StateReady}
	n2 := work.NodeCandidate{Name: "node-b", State: detector.StateNotReady, Evictable: true}
	if !controller.NodeCandidatesEqual(nil, []work.NodeCandidate{}) {
		t.Fatal("nil and empty NodeCandidate slices must be equal")
	}
	if !controller.NodeCandidatesEqual([]work.NodeCandidate{n1, n2}, []work.NodeCandidate{n1, n2}) {
		t.Fatal("identical NodeCandidate slices must be equal")
	}
	if controller.NodeCandidatesEqual([]work.NodeCandidate{n1, n2}, []work.NodeCandidate{n2, n1}) {
		t.Fatal("reordered NodeCandidate slices must not be equal")
	}
}

func TestWorkloadRanksAndProjection(t *testing.T) {
	ownerWeb := lkal.Ref{work.QualifiedWorkload, "web"}
	desired := controller.DesiredWorkload{
		Name:       "web",
		Generation: 2,
		Spec: work.WorkloadSpec{
			Replicas: 2,
			Template: singleContainerTemplate("app:v1"),
		},
	}

	// Default-equivalent owned units + rogue unit => spec rank 0.
	matchedUnits := []controller.UnitItem{
		rogueUnit(),
		{
			Name:     "web-0",
			Revision: 2,
			Spec:     work.UnitSpecFromTemplate(ownerWeb, baseTestTemplate("app:v1"), nil, &work.Placement{Node: "node-a", Epoch: 1}),
			Status:   work.UnitStatus{Phase: work.PhaseRunning},
		},
		{
			Name:     "web-1",
			Revision: 3,
			Spec:     work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("app:v1")},
			Status:   work.UnitStatus{Phase: work.PhaseRunning},
		},
	}
	if r := controller.WorkloadSpecRank(desired, matchedUnits); r != 0 {
		t.Fatalf("WorkloadSpecRank(matched + rogue) = %d, want 0", r)
	}

	// Foreign unit colliding with web-0 carrying retired fields is excluded by projection:
	// web-0 counts as missing (+2), not retired (+4).
	colliding := []controller.UnitItem{
		{
			Name:     "web-0",
			Revision: 2,
			Spec: work.UnitSpec{
				Owner: lkal.Ref{work.QualifiedWorkload, "other"},
				Containers: map[string]work.ContainerSpec{
					"main": {Order: 10, Image: "old", WorkingDir: "/old", Command: []string{"/old"}},
				},
				Refs: map[string]lkal.Ref{"old": {work.QualifiedConfigMap, "cm"}},
			},
		},
		matchedUnits[2],
	}
	if r := controller.WorkloadSpecRank(desired, colliding); r != 2 {
		t.Fatalf("WorkloadSpecRank(colliding foreign) = %d, want 2", r)
	}

	// Owned unit with 1 retired leaf (+2) + missing web-1 (+2) + surplus web-2 (+2) = 6.
	mixed := []controller.UnitItem{
		{
			Name:     "web-0",
			Revision: 2,
			Spec: work.UnitSpec{
				Owner: ownerWeb,
				Containers: map[string]work.ContainerSpec{
					"main": {Order: 10, Image: "app:v1", WorkingDir: "/legacy"},
				},
			},
		},
		{
			Name:     "web-2",
			Revision: 3,
			Spec:     work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("app:v1")},
		},
	}
	if r := controller.WorkloadSpecRank(desired, mixed); r != 6 {
		t.Fatalf("WorkloadSpecRank(mixed) = %d, want 6", r)
	}

	// Retired container key contributes 2 extra leaves (order, image) -> 2 * 2 = 4.
	retiredContainer := []controller.UnitItem{
		{
			Name:     "web-0",
			Revision: 2,
			Spec: work.UnitSpec{
				Owner: ownerWeb,
				Containers: map[string]work.ContainerSpec{
					"main":  {Order: 10, Image: "app:v1"},
					"extra": {Order: 20, Image: "side:v1"},
				},
			},
		},
		matchedUnits[2],
	}
	if r := controller.WorkloadSpecRank(desired, retiredContainer); r != 4 {
		t.Fatalf("WorkloadSpecRank(retired container) = %d, want 4", r)
	}

	// Duplicate owned units use last-wins dedup in WorkloadSpecRank.
	dupOwned := []controller.UnitItem{
		{
			Name:     "web-0",
			Revision: 2,
			Spec: work.UnitSpec{
				Owner: ownerWeb,
				Containers: map[string]work.ContainerSpec{
					"main": {Order: 10, Image: "bad", WorkingDir: "/old"},
				},
			},
		},
		{Name: "web-0", Revision: 3, Spec: work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("app:v1")}},
		matchedUnits[2],
	}
	if r := controller.WorkloadSpecRank(desired, dupOwned); r != 0 {
		t.Fatalf("WorkloadSpecRank(dup last-wins) = %d, want 0", r)
	}

	// Negative replicas clamps to 0 without panic; existing owned units are surplus.
	negDesired := desired
	negDesired.Spec.Replicas = -3
	if r := controller.WorkloadSpecRank(negDesired, matchedUnits); r != 4 {
		t.Fatalf("WorkloadSpecRank(negative replicas) = %d, want 4", r)
	}

	// WorkloadStatusBad checks HasStatus, settled vs reconciling, extra conditions, and invalid names without error.
	wl := controller.WorkloadItem{
		Name:       "web",
		Generation: 2,
		Revision:   1,
		Spec:       desired.Spec,
		Status:     settledWorkloadStatus(2, 2),
		HasStatus:  true,
	}
	if b := controller.WorkloadStatusBad("acme", wl, matchedUnits); b != 0 {
		t.Fatalf("WorkloadStatusBad(settled) = %d, want 0", b)
	}
	wlNoStatus := wl
	wlNoStatus.HasStatus = false
	if b := controller.WorkloadStatusBad("acme", wlNoStatus, matchedUnits); b != 1 {
		t.Fatalf("WorkloadStatusBad(no status) = %d, want 1", b)
	}
	if r := controller.WorkloadRank("acme", desired, wlNoStatus, matchedUnits); r != 1 {
		t.Fatalf("WorkloadRank(spec=0, status=1) = %d, want 1", r)
	}
	wlExtraCond := wl
	wlExtraCond.Status = settledWorkloadStatus(2, 2)
	wlExtraCond.Status.Conditions[controller.ConditionUnitsReconciled] = work.Condition{State: "false", Reason: "K201"}
	if b := controller.WorkloadStatusBad("acme", wlExtraCond, matchedUnits); b != 1 {
		t.Fatalf("WorkloadStatusBad(extra cond) = %d, want 1", b)
	}

	// Pending unit with matching reconciling status => status bad 0.
	pendingUnits := []controller.UnitItem{
		{Name: "web-0", Revision: 2, Spec: work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("app:v1")}, Status: work.UnitStatus{Phase: work.PhasePending}},
		matchedUnits[2],
	}
	wlRec := wl
	wlRec.Status = reconcilingWorkloadStatus(2, 2, 2, 1)
	if b := controller.WorkloadStatusBad("acme", wlRec, pendingUnits); b != 0 {
		t.Fatalf("WorkloadStatusBad(pending matching status) = %d, want 0", b)
	}

	// Missing or mismatched slot 0 still counts ready matching slot 1.
	wlMissingSlot0 := wl
	wlMissingSlot0.Status = reconcilingWorkloadStatus(2, 2, 1, 1)
	if b := controller.WorkloadStatusBad("acme", wlMissingSlot0, []controller.UnitItem{matchedUnits[2]}); b != 0 {
		t.Fatalf("WorkloadStatusBad(missing slot 0, ready slot 1) = %d, want 0", b)
	}
	mismatchedSlot0 := []controller.UnitItem{
		{Name: "web-0", Revision: 2, Spec: work.UnitSpec{Owner: ownerWeb, Containers: singleContainer("app:v0")}, Status: work.UnitStatus{Phase: work.PhaseRunning}},
		matchedUnits[2],
	}
	if b := controller.WorkloadStatusBad("acme", wlRec, mismatchedSlot0); b != 0 {
		t.Fatalf("WorkloadStatusBad(mismatched slot 0, ready slot 1) = %d, want 0", b)
	}

	// Mismatched wl.Name vs desired.Name projects each term onto its own workload's units.
	apiWl := controller.WorkloadItem{
		Name:       "api",
		Generation: 1,
		Revision:   1,
		Spec:       work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("api:v1")},
		Status:     settledWorkloadStatus(1, 1),
		HasStatus:  true,
	}
	crossUnits := append(matchedUnits, controller.UnitItem{
		Name:     "api-0",
		Revision: 5,
		Spec:     work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "api"}, Containers: singleContainer("api:v1")},
		Status:   work.UnitStatus{Phase: work.PhaseRunning},
	})
	if b := controller.WorkloadStatusBad("BAD_TENANT", apiWl, crossUnits); b != 0 {
		t.Fatalf("WorkloadStatusBad(api with cross units) = %d, want 0", b)
	}
	if r := controller.WorkloadRank("BAD_TENANT", desired, apiWl, crossUnits); r != 0 {
		t.Fatalf("WorkloadRank(cross names) = %d, want 0", r)
	}

	// Negative replicas on WorkloadStatusBad clamps to 0 without panic.
	negWl := wl
	negWl.Spec.Replicas = -1
	negWl.Status = reconcilingWorkloadStatus(2, 0, 2, 0)
	if b := controller.WorkloadStatusBad("acme", negWl, matchedUnits); b != 0 {
		t.Fatalf("WorkloadStatusBad(negative replicas) = %d, want 0", b)
	}
}

func TestProjectedWorkloadStoreWellFormedAndMatched(t *testing.T) {
	ownerWeb := lkal.Ref{work.QualifiedWorkload, "web"}
	spec := work.WorkloadSpec{
		Replicas: 1,
		Template: baseTestTemplate("app:v1"),
		Refs:     map[string]lkal.Ref{"cfg": {work.QualifiedConfigMap, "cm"}},
	}
	desired := controller.DesiredWorkload{Name: "web", UID: uidWlV1, Generation: 3, Spec: spec}
	wl := controller.WorkloadItem{
		Name:       "web",
		UID:        uidWlV1,
		Generation: 3,
		Revision:   4,
		Spec:       spec,
		Status:     settledWorkloadStatus(3, 1),
		HasStatus:  true,
	}
	unitSpec := work.UnitSpecFromTemplate(ownerWeb, spec.Template, spec.Refs, nil)
	unitSpec.OwnerUID = uidWlV1
	unit := controller.UnitItem{
		Name:     "web-0",
		UID:      uidU0,
		Revision: 10,
		Spec:     unitSpec,
		Status:   work.UnitStatus{Phase: work.PhaseRunning},
	}
	// Duplicate invalid foreign/unowned units are outside the projection and ignored.
	units := []controller.UnitItem{
		rogueUnit(),
		rogueUnit(),
		{Name: "Bad_Foreign", Revision: 999, Spec: work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "other"}}},
		{Name: "web-0", Revision: 0, Spec: work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "other"}}},
		unit,
	}

	if !controller.ProjectedWorkloadStoreWellFormed("acme", "web", 10, "acme", wl, units) {
		t.Fatal("expected ProjectedWorkloadStoreWellFormed true")
	}
	if !controller.ProjectedWorkloadMatched("acme", 10, "acme", desired, wl, units) {
		t.Fatal("expected ProjectedWorkloadMatched true")
	}

	// 59-byte workload name accepted; 60-byte rejected.
	name59 := strings.Repeat("a", 59)
	wl59 := controller.WorkloadItem{
		Name: name59, UID: uidWlV1, Generation: 1, Revision: 1,
		Spec:      work.WorkloadSpec{Replicas: 0, Template: baseTestTemplate("app:v1")},
		Status:    settledWorkloadStatus(1, 0),
		HasStatus: true,
	}
	d59 := controller.DesiredWorkload{Name: name59, UID: uidWlV1, Generation: 1, Spec: wl59.Spec}
	if !controller.ProjectedWorkloadMatched("acme", 1, "acme", d59, wl59, nil) {
		t.Fatal("expected 59-byte workload name to be well-formed and matched")
	}
	name60 := strings.Repeat("a", 60)
	wl60 := wl59
	wl60.Name = name60
	if controller.ProjectedWorkloadStoreWellFormed("acme", name60, 1, "acme", wl60, nil) {
		t.Fatal("expected 60-byte workload name to fail well-formedness")
	}

	// Replicas boundary 1000 valid, 1001 and -1 invalid.
	wl1000 := wl
	wl1000.Spec.Replicas = 1000
	if !controller.ProjectedWorkloadStoreWellFormed("acme", "web", 10, "acme", wl1000, nil) {
		t.Fatal("expected replicas=1000 well-formed")
	}
	wl1001 := wl
	wl1001.Spec.Replicas = 1001
	if controller.ProjectedWorkloadStoreWellFormed("acme", "web", 10, "acme", wl1001, nil) {
		t.Fatal("expected replicas=1001 ill-formed")
	}
	wlNeg := wl
	wlNeg.Spec.Replicas = -1
	if controller.ProjectedWorkloadStoreWellFormed("acme", "web", 10, "acme", wlNeg, nil) {
		t.Fatal("expected replicas=-1 ill-formed")
	}

	badWFCases := []struct {
		name     string
		expTen   string
		expName  string
		storeRev int64
		tenant   string
		wl       func(controller.WorkloadItem) controller.WorkloadItem
		units    []controller.UnitItem
	}{
		{"invalid_expected_tenant", "BAD_TENANT", "web", 10, "BAD_TENANT", nil, []controller.UnitItem{unit}},
		{"invalid_expected_name", "acme", "-bad-", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem { w.Name = "-bad-"; return w }, nil},
		{"tenant_mismatch", "acme", "web", 10, "beta", nil, []controller.UnitItem{unit}},
		{"workload_name_mismatch", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem { w.Name = "api"; return w }, nil},
		{"store_rev_zero", "acme", "web", 0, "acme", nil, nil},
		{"wl_rev_zero", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem { w.Revision = 0; return w }, nil},
		{"wl_rev_gt_store", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem { w.Revision = 11; return w }, nil},
		{"wl_empty_containers", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.Containers = nil
			return w
		}, nil},
		{"wl_dup_order", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.Containers = map[string]work.ContainerSpec{
				"a": {Order: 10, Image: "a:v1"},
				"b": {Order: 10, Image: "b:v1"},
			}
			return w
		}, nil},
		{"wl_bad_container_name", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.Containers = map[string]work.ContainerSpec{
				"BAD_NAME": {Order: 10, Image: "a:v1"},
			}
			return w
		}, nil},
		{"wl_empty_image", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.Containers = map[string]work.ContainerSpec{"main": {Order: 10, Image: ""}}
			return w
		}, nil},
		{"wl_bad_runtime_class", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.RuntimeClass = "BAD_RC"
			return w
		}, nil},
		{"wl_bad_restart", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.Restart = "sometimes"
			return w
		}, nil},
		{"wl_bad_mount", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.Containers = map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "app:v1", Mounts: map[string]work.Mount{"m": {Source: "", Destination: "/d"}}},
			}
			return w
		}, nil},
		{"wl_bad_env_key", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.Containers = map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "app:v1", Env: map[string]string{"$BAD": "1"}},
			}
			return w
		}, nil},
		{"wl_bad_mount_key", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Template.Containers = map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "app:v1", Mounts: map[string]work.Mount{"bad\tkey": {Source: "/s", Destination: "/d"}}},
			}
			return w
		}, nil},
		{"wl_bad_ref_key", "acme", "web", 10, "acme", func(w controller.WorkloadItem) controller.WorkloadItem {
			w.Spec.Refs = map[string]lkal.Ref{"": {work.QualifiedConfigMap, "cm"}}
			return w
		}, nil},
		{"dup_owned_unit_name", "acme", "web", 10, "acme", nil, []controller.UnitItem{unit, unit}},
		{"unit_rev_zero", "acme", "web", 10, "acme", nil, []controller.UnitItem{{Name: "web-0", Revision: 0, Spec: unit.Spec}}},
		{"unit_rev_gt_store", "acme", "web", 10, "acme", nil, []controller.UnitItem{{Name: "web-0", Revision: 11, Spec: unit.Spec}}},
		{"unit_bad_template", "acme", "web", 10, "acme", nil, []controller.UnitItem{{Name: "web-0", Revision: 5, Spec: work.UnitSpec{Owner: ownerWeb}}}},
		{"unit_bad_key", "acme", "web", 10, "acme", nil, []controller.UnitItem{{Name: "web-0", Revision: 5, Spec: work.UnitSpec{
			Owner: ownerWeb,
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "app:v1", Env: map[string]string{"$K": "1"}},
			},
		}}}},
		{"unit_bad_name", "acme", "web", 10, "acme", nil, []controller.UnitItem{{Name: "Bad_Unit", Revision: 5, Spec: unit.Spec}}},
	}
	for _, tc := range badWFCases {
		t.Run("wf/"+tc.name, func(t *testing.T) {
			w := wl
			if tc.wl != nil {
				w = tc.wl(w)
			}
			if controller.ProjectedWorkloadStoreWellFormed(tc.expTen, tc.expName, tc.storeRev, tc.tenant, w, tc.units) {
				t.Fatalf("expected ProjectedWorkloadStoreWellFormed false for %s", tc.name)
			}
		})
	}

	// Generation mismatch -> well-formed but not matched.
	dGen := desired
	dGen.Generation = 4
	if controller.ProjectedWorkloadMatched("acme", 10, "acme", dGen, wl, units) {
		t.Fatal("expected generation mismatch to fail ProjectedWorkloadMatched")
	}

	// Exact spec equality: Restart "" vs "onFailure" fails ProjectedWorkloadMatched.
	dDef := desired
	dDef.Spec.Template.Restart = ""
	if controller.ProjectedWorkloadMatched("acme", 10, "acme", dDef, wl, units) {
		t.Fatal("expected exact spec mismatch (Restart empty vs onFailure) to fail ProjectedWorkloadMatched")
	}

	// Pending unit with matching reconciling status has WorkloadRank == 0 => matched.
	pendingUnit := unit
	pendingUnit.Status.Phase = work.PhasePending
	wlPending := wl
	wlPending.Status = reconcilingWorkloadStatus(3, 1, 1, 0)
	if !controller.ProjectedWorkloadMatched("acme", 10, "acme", desired, wlPending, []controller.UnitItem{pendingUnit}) {
		t.Fatal("expected pending unit with settled reconciling status to satisfy ProjectedWorkloadMatched")
	}
}

func TestPlacementRanksAndProjectedMatched(t *testing.T) {
	ownerWeb := lkal.Ref{work.QualifiedWorkload, "web"}
	readyNodes := []work.NodeCandidate{
		{Name: "node-a", State: detector.StateReady, Evictable: false},
		{Name: "node-b", State: detector.StateNotReady, Evictable: true},
	}
	noEligible := []work.NodeCandidate{
		{Name: "node-b", State: detector.StateNotReady, Evictable: true},
		{Name: "BAD_NODE", State: detector.StateReady, Evictable: false},
	}

	placedHealthy := controller.UnitItem{
		Name: "web-0",
		Spec: work.UnitSpec{Owner: ownerWeb, Placement: &work.Placement{Node: "node-a", Epoch: 1}},
		Status: work.UnitStatus{Conditions: map[string]work.Condition{
			work.ConditionScheduled: {State: "true", Reason: "Placed"},
			work.ConditionEvicted:   {State: "false", Reason: "Healthy"},
		}},
	}
	unplacedUnsched := controller.UnitItem{
		Name: "web-1",
		Spec: work.UnitSpec{Owner: ownerWeb},
		Status: work.UnitStatus{Conditions: map[string]work.Condition{
			work.ConditionScheduled: {State: "false", Reason: "Unschedulable"},
		}},
	}
	evictReassign := controller.UnitItem{
		Name: "Bad_Unit",
		Spec: work.UnitSpec{Owner: ownerWeb, Placement: &work.Placement{Node: "node-b", Epoch: 1}},
		Status: work.UnitStatus{Conditions: map[string]work.Condition{
			work.ConditionScheduled: {State: "true", Reason: "Placed"},
			work.ConditionEvicted:   {State: "true", Reason: "ReassignedAfterEviction"},
		}},
	}
	evictPrune := controller.UnitItem{
		Name: "web-2",
		Spec: work.UnitSpec{Owner: ownerWeb, Placement: &work.Placement{Node: "node-gone", Epoch: 2}},
		Status: work.UnitStatus{Conditions: map[string]work.Condition{
			work.ConditionScheduled: {State: "false", Reason: "Unschedulable"},
			work.ConditionEvicted:   {State: "true", Reason: "NodeEvicted"},
		}},
	}
	emptyNodePlacement := controller.UnitItem{
		Name: "web-3",
		Spec: work.UnitSpec{Owner: ownerWeb, Placement: &work.Placement{Node: "", Epoch: 1}},
		Status: work.UnitStatus{Conditions: map[string]work.Condition{
			work.ConditionScheduled: {State: "true", Reason: "Placed"},
			work.ConditionEvicted:   {State: "false", Reason: "Healthy"},
		}},
	}

	// Placement ranks include unowned rogue-k201 and duplicate entries.
	raw := []controller.UnitItem{placedHealthy, rogueUnit(), rogueUnit()}
	if sr := controller.PlacementSpecRank(readyNodes, raw); sr != 4 {
		t.Fatalf("PlacementSpecRank(with 2 rogues) = %d, want 4", sr)
	}
	if str := controller.PlacementStatusRank(readyNodes, raw); str != 2 {
		t.Fatalf("PlacementStatusRank(with 2 rogues) = %d, want 2", str)
	}
	if tr := controller.PlacementRank(readyNodes, raw); tr != 6 {
		t.Fatalf("PlacementRank(with 2 rogues) = %d, want 6", tr)
	}

	// ProjectedPlacementMatched ignores rogue-k201 when nodes match exactly.
	if !controller.ProjectedPlacementMatched("web", readyNodes, readyNodes, raw) {
		t.Fatal("expected ProjectedPlacementMatched true ignoring rogue units")
	}
	reordered := []work.NodeCandidate{readyNodes[1], readyNodes[0]}
	if controller.ProjectedPlacementMatched("web", readyNodes, reordered, raw) {
		t.Fatal("expected ProjectedPlacementMatched false on reordered storeNodes")
	}

	// Unschedulable branch ignores Evicted condition.
	if r := controller.PlacementRank(noEligible, []controller.UnitItem{unplacedUnsched}); r != 0 {
		t.Fatalf("PlacementRank(unplaced unschedulable) = %d, want 0", r)
	}
	// Healthy placed unit requires Evicted={false, Healthy}.
	noEvictedCond := placedHealthy
	noEvictedCond.Status.Conditions = map[string]work.Condition{
		work.ConditionScheduled: {State: "true", Reason: "Placed"},
	}
	if str := controller.PlacementStatusRank(readyNodes, []controller.UnitItem{noEvictedCond}); str != 1 {
		t.Fatalf("PlacementStatusRank(healthy missing Evicted) = %d, want 1", str)
	}
	// Reassign branch with matching status has spec=2, status=0 (even with invalid unit name).
	if sr, str := controller.PlacementSpecRank(readyNodes, []controller.UnitItem{evictReassign}),
		controller.PlacementStatusRank(readyNodes, []controller.UnitItem{evictReassign}); sr != 2 || str != 0 {
		t.Fatalf("evictReassign ranks = (%d, %d), want (2, 0)", sr, str)
	}
	// Prune branch with matching status has spec=2, status=0.
	if sr, str := controller.PlacementSpecRank(noEligible, []controller.UnitItem{evictPrune}),
		controller.PlacementStatusRank(noEligible, []controller.UnitItem{evictPrune}); sr != 2 || str != 0 {
		t.Fatalf("evictPrune ranks = (%d, %d), want (2, 0)", sr, str)
	}
	// Empty placement node is not evicted.
	if r := controller.PlacementRank(noEligible, []controller.UnitItem{emptyNodePlacement}); r != 0 {
		t.Fatalf("PlacementRank(empty placement node) = %d, want 0", r)
	}

	// Duplicate owned units: last-wins in ProjectedPlacementMatched.
	dup := []controller.UnitItem{
		{Name: "web-0", Spec: work.UnitSpec{Owner: ownerWeb}},
		placedHealthy,
	}
	if !controller.ProjectedPlacementMatched("web", readyNodes, readyNodes, dup) {
		t.Fatal("expected ProjectedPlacementMatched true via last-wins CollectOwnedUnits")
	}
	if controller.PlacementRank(readyNodes, dup) != 3 {
		t.Fatalf("PlacementRank(dup) = %d, want 3", controller.PlacementRank(readyNodes, dup))
	}

	// Duplicate node names: first match wins for ShouldEvictPlacement.
	dupNodes := []work.NodeCandidate{
		{Name: "node-a", State: detector.StateNotReady, Evictable: false},
		{Name: "node-a", State: detector.StateNotReady, Evictable: true},
	}
	if r := controller.PlacementRank(dupNodes, []controller.UnitItem{placedHealthy}); r != 0 {
		t.Fatalf("PlacementRank(dupNodes first non-evictable) = %d, want 0", r)
	}

	// D2/D3 device allocation rank cases on healthy node.
	devGPU0 := mustParseRecord(t, `gpu0 { class = "gpu", count = 1, container = "main" }`)
	reqGPU0 := mustParseRecord(t, `class = "gpu", count = 1, container = "main"`)
	reqGPU1 := mustParseRecord(t, `class = "gpu", count = 1, container = "side"`)
	topoRec := mustParseRecord(t, `nvlink { requests = ["gpu0"], relation = .same, level = .numa }`)

	d2MissingAlloc := controller.UnitItem{
		Name: "web-4",
		Spec: work.UnitSpec{
			Owner:     ownerWeb,
			Devices:   devGPU0,
			Placement: &work.Placement{Node: "node-a", Epoch: 1},
		},
		Status: work.UnitStatus{Conditions: map[string]work.Condition{
			work.ConditionScheduled: {State: "false", Reason: "DeviceSchedulingUnsupported"},
		}},
	}
	if sr, str := controller.PlacementSpecRank(readyNodes, []controller.UnitItem{d2MissingAlloc}),
		controller.PlacementStatusRank(readyNodes, []controller.UnitItem{d2MissingAlloc}); sr != 2 || str != 0 {
		t.Fatalf("d2MissingAlloc ranks = (%d, %d), want (2, 0)", sr, str)
	}
	d2StaleStatus := d2MissingAlloc
	d2StaleStatus.Status.Conditions = map[string]work.Condition{
		work.ConditionScheduled: {State: "true", Reason: "Placed"},
		work.ConditionEvicted:   {State: "false", Reason: "Healthy"},
	}
	if sr, str := controller.PlacementSpecRank(readyNodes, []controller.UnitItem{d2StaleStatus}),
		controller.PlacementStatusRank(readyNodes, []controller.UnitItem{d2StaleStatus}); sr != 2 || str != 1 {
		t.Fatalf("d2StaleStatus ranks = (%d, %d), want (2, 1)", sr, str)
	}

	d3Orphan := controller.UnitItem{
		Name: "web-5",
		Spec: work.UnitSpec{
			Owner:   ownerWeb,
			Devices: devGPU0,
			Placement: &work.Placement{
				Node:  "node-a",
				Epoch: 1,
				Devices: map[string]work.DeviceAllocation{
					"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
					"gpu1": {ForNode: "node-a", ForRequest: reqGPU1, IDs: []string{"gpu-1"}},
				},
			},
		},
		Status: placedHealthy.Status,
	}
	if sr, str := controller.PlacementSpecRank(readyNodes, []controller.UnitItem{d3Orphan}),
		controller.PlacementStatusRank(readyNodes, []controller.UnitItem{d3Orphan}); sr != 2 || str != 0 {
		t.Fatalf("d3Orphan ranks = (%d, %d), want (2, 0)", sr, str)
	}

	d3StaleTopo := controller.UnitItem{
		Name: "web-6",
		Spec: work.UnitSpec{
			Owner:     ownerWeb,
			Placement: &work.Placement{Node: "node-a", Epoch: 1, ForTopology: topoRec},
		},
		Status: placedHealthy.Status,
	}
	if sr, str := controller.PlacementSpecRank(readyNodes, []controller.UnitItem{d3StaleTopo}),
		controller.PlacementStatusRank(readyNodes, []controller.UnitItem{d3StaleTopo}); sr != 2 || str != 0 {
		t.Fatalf("d3StaleTopo ranks = (%d, %d), want (2, 0)", sr, str)
	}

	completeCurrent := controller.UnitItem{
		Name: "web-7",
		Spec: work.UnitSpec{
			Owner:          ownerWeb,
			Devices:        devGPU0,
			DeviceTopology: topoRec,
			Placement: &work.Placement{
				Node:        "node-a",
				Epoch:       1,
				ForTopology: topoRec,
				Devices: map[string]work.DeviceAllocation{
					"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
				},
			},
		},
		Status: placedHealthy.Status,
	}
	if r := controller.PlacementRank(readyNodes, []controller.UnitItem{completeCurrent}); r != 0 {
		t.Fatalf("PlacementRank(completeCurrent) = %d, want 0", r)
	}
}
