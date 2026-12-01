//go:build drt

package drt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type esrKVWire struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type esrRefEntryWire struct {
	Key  string `json:"key"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type esrMountEntryWire struct {
	Key         string   `json:"key"`
	Source      string   `json:"source"`
	Destination string   `json:"destination"`
	MountType   string   `json:"mount_type"`
	Options     []string `json:"options"`
}

type esrTemplateWire struct {
	Image          string              `json:"image"`
	Command        []string            `json:"command"`
	Args           []string            `json:"args"`
	Env            []esrKVWire         `json:"env"`
	Mounts         []esrMountEntryWire `json:"mounts"`
	WorkingDir     string              `json:"working_dir"`
	Restart        string              `json:"restart"`
	StopGraceMs    *int64              `json:"stop_grace_ms"`
	BackoffBaseMs  *int64              `json:"backoff_base_ms"`
	BackoffMaxMs   *int64              `json:"backoff_max_ms"`
	BackoffResetMs *int64              `json:"backoff_reset_ms"`
}

type esrCondWire struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

type esrPlacementWire struct {
	Node  string `json:"node"`
	Epoch int64  `json:"epoch"`
}

type esrWorkloadSpecWire struct {
	Replicas int64             `json:"replicas"`
	Template esrTemplateWire   `json:"template"`
	Refs     []esrRefEntryWire `json:"refs"`
}

type esrWorkloadStatusWire struct {
	ObservedGeneration int64         `json:"observed_generation"`
	DesiredUnits       int64         `json:"desired_units"`
	CurrentUnits       int64         `json:"current_units"`
	ReadyUnits         int64         `json:"ready_units"`
	Conditions         []esrCondWire `json:"conditions"`
}

type esrWorkloadItemWire struct {
	Name       string                `json:"name"`
	Generation int64                 `json:"generation"`
	Revision   int64                 `json:"revision"`
	Spec       esrWorkloadSpecWire   `json:"spec"`
	Status     esrWorkloadStatusWire `json:"status"`
	HasStatus  bool                  `json:"has_status"`
}

type esrUnitSpecWire struct {
	Owner     []string          `json:"owner"`
	Template  esrTemplateWire   `json:"template"`
	Refs      []esrRefEntryWire `json:"refs"`
	Placement *esrPlacementWire `json:"placement"`
}

type esrUnitStatusWire struct {
	Phase      string        `json:"phase"`
	Conditions []esrCondWire `json:"conditions"`
}

type esrUnitItemWire struct {
	Name       string            `json:"name"`
	Generation int64             `json:"generation"`
	Revision   int64             `json:"revision"`
	Spec       esrUnitSpecWire   `json:"spec"`
	Status     esrUnitStatusWire `json:"status"`
	HasStatus  bool              `json:"has_status"`
}

type esrNodeCandidateWire struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	Evictable bool   `json:"evictable"`
}

type esrWorkloadSnapWire struct {
	Tenant   string              `json:"tenant"`
	Workload esrWorkloadItemWire `json:"workload"`
	Units    []esrUnitItemWire   `json:"units"`
}

type esrPlacementSnapWire struct {
	Tenant string                 `json:"tenant"`
	Unit   esrUnitItemWire        `json:"unit"`
	Nodes  []esrNodeCandidateWire `json:"nodes"`
}

type esrGroupKindWire struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

type esrObjRefWire struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

type esrWritePermWire struct {
	Group    string `json:"group"`
	Kind     string `json:"kind"`
	Entrance string `json:"entrance"`
	Verb     string `json:"verb"`
}

type esrScopeRuleWire struct {
	MatchKind   string   `json:"match_kind"`
	PrefixPath  []string `json:"prefix_path"`
	AllowDelete bool     `json:"allow_delete"`
}

type esrOwnershipEntryWire struct {
	Group string             `json:"group"`
	Kind  string             `json:"kind"`
	Rules []esrScopeRuleWire `json:"rules"`
}

type esrStatusPrefixEntryWire struct {
	Group    string     `json:"group"`
	Kind     string     `json:"kind"`
	Prefixes [][]string `json:"prefixes"`
}

type esrScopeWire struct {
	Preset          string                     `json:"preset"`
	Tenants         []string                   `json:"tenants"`
	Name            string                     `json:"name"`
	ReadOnlySys     []string                   `json:"read_only_sys"`
	PrimaryKinds    []esrGroupKindWire         `json:"primary_kinds"`
	Writes          []esrWritePermWire         `json:"writes"`
	OwnershipScopes []esrOwnershipEntryWire    `json:"ownership_scopes"`
	StatusPrefixes  []esrStatusPrefixEntryWire `json:"status_prefixes"`
}

type esrRefProofWire struct {
	Source           esrObjRefWire `json:"source"`
	BackRefPresent   bool          `json:"back_ref_present"`
	SourceRefsTarget bool          `json:"source_refs_target"`
}

type esrRequestWire struct {
	Tenant       string           `json:"tenant"`
	SysResource  string           `json:"sys_resource"`
	Object       esrObjRefWire    `json:"object"`
	Entrance     string           `json:"entrance"`
	Verb         string           `json:"verb"`
	LeafPaths    [][]string       `json:"leaf_paths"`
	StatusPaths  [][]string       `json:"status_paths"`
	RefProof     *esrRefProofWire `json:"ref_proof"`
	IdentityHash string           `json:"identity_hash"`
}

type esrOp struct {
	Op           string
	WorkloadSnap *esrWorkloadSnapWire
	PlaceSnap    *esrPlacementSnapWire
	Scope        *esrScopeWire
	Request      *esrRequestWire
	ScopeA       *esrScopeWire
	ScopeB       *esrScopeWire
	ErrorClass   string
}

func (o esrOp) MarshalJSON() ([]byte, error) {
	switch o.Op {
	case "reconcile_workload":
		return json.Marshal(struct {
			Op       string              `json:"op"`
			Snapshot esrWorkloadSnapWire `json:"snapshot"`
		}{o.Op, *o.WorkloadSnap})
	case "reconcile_placement":
		return json.Marshal(struct {
			Op       string               `json:"op"`
			Snapshot esrPlacementSnapWire `json:"snapshot"`
		}{o.Op, *o.PlaceSnap})
	case "in_scope":
		return json.Marshal(struct {
			Op      string         `json:"op"`
			Scope   esrScopeWire   `json:"scope"`
			Request esrRequestWire `json:"request"`
		}{o.Op, *o.Scope, *o.Request})
	case "scopes_disjoint":
		return json.Marshal(struct {
			Op     string       `json:"op"`
			ScopeA esrScopeWire `json:"scope_a"`
			ScopeB esrScopeWire `json:"scope_b"`
		}{o.Op, *o.ScopeA, *o.ScopeB})
	case "decide_retry":
		return json.Marshal(struct {
			Op         string `json:"op"`
			ErrorClass string `json:"error_class"`
		}{o.Op, o.ErrorClass})
	default:
		return nil, fmt.Errorf("unknown esr op %q", o.Op)
	}
}

type esrCase struct {
	ID  int     `json:"id"`
	Ops []esrOp `json:"ops"`
}

type esrActionWire struct {
	Kind           string                 `json:"kind"`
	Tenant         string                 `json:"tenant"`
	Group          string                 `json:"group"`
	KindName       string                 `json:"kind_name"`
	Name           string                 `json:"name"`
	ExpectedRev    int64                  `json:"expected_rev"`
	HasSpec        bool                   `json:"has_spec"`
	UnitOwner      []string               `json:"unit_owner"`
	UnitImage      string                 `json:"unit_image"`
	Placement      *esrPlacementWire      `json:"placement"`
	WorkloadStatus *esrWorkloadStatusWire `json:"workload_status"`
	StatusOps      []esrCondWire          `json:"status_ops"`
	InScope        bool                   `json:"in_scope"`
}

type esrStep struct {
	Op          string          `json:"op"`
	OK          bool            `json:"ok"`
	Disposition string          `json:"disposition"`
	Actions     []esrActionWire `json:"actions"`
}

type esrResult struct {
	ID    int       `json:"id"`
	Steps []esrStep `json:"steps"`
}

var (
	esrOpNames      = []string{"reconcile_workload", "reconcile_placement", "in_scope", "scopes_disjoint", "decide_retry"}
	esrActionKinds  = []string{"apply", "prune", "delete", "updateStatus", "patchStatus"}
	esrDispositions = []string{"", "fail_closed", "retry_cas", "re_read_on_indeterminate"}
	esrErrorClasses = []string{
		"cas_conflict",
		"indeterminate",
		"ownership_conflict",
		"policy_denied",
		"invalid_input",
		"non_revision_patch_conflict",
		"exists",
		"tenant_lifecycle",
		"out_of_scope",
		"other_fatal",
	}
	esrUnitPhases = []string{"pending", "running", "succeeded", "failed", "stopped"}
	esrNodeStates = []string{"pending", "ready", "not_ready"}
	esrTenants    = []string{"acme", "beta", "team-a"}
	esrImages     = []string{"registry.local/app:v1", "registry.local/app:v2", "registry.local/api:v3"}
	esrNodeNames  = []string{"node-a", "node-b", "node-c", "node-d"}
)

func i64ptr(v int64) *int64 { return &v }

func parseEsrVerb(s string) (controller.Verb, error) {
	switch s {
	case "get":
		return controller.VerbGet, nil
	case "list":
		return controller.VerbList, nil
	case "watch":
		return controller.VerbWatch, nil
	case "apply":
		return controller.VerbApply, nil
	case "prune":
		return controller.VerbPrune, nil
	case "delete":
		return controller.VerbDelete, nil
	case "updateStatus":
		return controller.VerbUpdateStatus, nil
	case "patchStatus":
		return controller.VerbPatchStatus, nil
	default:
		return 0, fmt.Errorf("unknown verb %q", s)
	}
}

func parseEsrEntrance(s string) (controller.Entrance, error) {
	switch s {
	case "none":
		return controller.EntranceNone, nil
	case "spec":
		return controller.EntranceSpec, nil
	case "status":
		return controller.EntranceStatus, nil
	default:
		return 0, fmt.Errorf("unknown entrance %q", s)
	}
}

func parseEsrNodeState(s string) (detector.State, error) {
	switch s {
	case "pending":
		return detector.StatePending, nil
	case "ready":
		return detector.StateReady, nil
	case "not_ready":
		return detector.StateNotReady, nil
	default:
		return 0, fmt.Errorf("unknown node state %q", s)
	}
}

func parseEsrErrorClass(s string) (controller.ErrorClass, error) {
	switch s {
	case "cas_conflict":
		return controller.ErrorClassCASConflict, nil
	case "indeterminate":
		return controller.ErrorClassIndeterminate, nil
	case "ownership_conflict":
		return controller.ErrorClassOwnershipConflict, nil
	case "policy_denied":
		return controller.ErrorClassPolicyDenied, nil
	case "invalid_input":
		return controller.ErrorClassInvalidInput, nil
	case "non_revision_patch_conflict":
		return controller.ErrorClassNonRevisionPatchConflict, nil
	case "exists":
		return controller.ErrorClassExists, nil
	case "tenant_lifecycle":
		return controller.ErrorClassTenantLifecycle, nil
	case "out_of_scope":
		return controller.ErrorClassOutOfScope, nil
	case "other_fatal":
		return controller.ErrorClassOtherFatal, nil
	default:
		return 0, fmt.Errorf("unknown error class %q", s)
	}
}

func esrDispositionString(d controller.RetryDisposition) string {
	switch d {
	case controller.DispositionFailClosed:
		return "fail_closed"
	case controller.DispositionRetryCAS:
		return "retry_cas"
	case controller.DispositionReReadOnIndeterminate:
		return "re_read_on_indeterminate"
	default:
		return fmt.Sprintf("unknown(%d)", d)
	}
}

func toWorkTemplate(w esrTemplateWire) work.ContainerTemplate {
	var env map[string]string
	if len(w.Env) > 0 {
		env = make(map[string]string, len(w.Env))
		for _, kv := range w.Env {
			env[kv.Key] = kv.Value
		}
	}
	var mounts map[string]work.Mount
	if len(w.Mounts) > 0 {
		mounts = make(map[string]work.Mount, len(w.Mounts))
		for _, m := range w.Mounts {
			mounts[m.Key] = work.Mount{
				Source:      m.Source,
				Destination: m.Destination,
				Type:        m.MountType,
				Options:     slices.Clone(m.Options),
			}
		}
	}
	return work.ContainerTemplate{
		Image:          w.Image,
		Command:        slices.Clone(w.Command),
		Args:           slices.Clone(w.Args),
		Env:            env,
		Mounts:         mounts,
		WorkingDir:     w.WorkingDir,
		Restart:        w.Restart,
		StopGraceMs:    w.StopGraceMs,
		BackoffBaseMs:  w.BackoffBaseMs,
		BackoffMaxMs:   w.BackoffMaxMs,
		BackoffResetMs: w.BackoffResetMs,
	}
}

func toWorkRefs(xs []esrRefEntryWire) map[string]lkal.Ref {
	if len(xs) == 0 {
		return nil
	}
	out := make(map[string]lkal.Ref, len(xs))
	for _, r := range xs {
		out[r.Key] = lkal.Ref{r.Kind, r.Name}
	}
	return out
}

func toWorkConds(xs []esrCondWire) map[string]work.Condition {
	if len(xs) == 0 {
		return nil
	}
	out := make(map[string]work.Condition, len(xs))
	for _, c := range xs {
		out[c.Name] = work.Condition{State: c.State, Reason: c.Reason}
	}
	return out
}

func toControllerUnitItem(w esrUnitItemWire) controller.UnitItem {
	var pl *work.Placement
	if w.Spec.Placement != nil {
		pl = &work.Placement{Node: w.Spec.Placement.Node, Epoch: w.Spec.Placement.Epoch}
	}
	return controller.UnitItem{
		Name:       w.Name,
		Generation: w.Generation,
		Revision:   w.Revision,
		Spec: work.UnitSpec{
			Owner:     lkal.Ref(slices.Clone(w.Spec.Owner)),
			Template:  toWorkTemplate(w.Spec.Template),
			Refs:      toWorkRefs(w.Spec.Refs),
			Placement: pl,
		},
		Status: work.UnitStatus{
			Phase:      work.Phase(w.Status.Phase),
			Conditions: toWorkConds(w.Status.Conditions),
		},
		HasStatus: w.HasStatus,
	}
}

func toControllerWorkloadSnap(w esrWorkloadSnapWire) controller.WorkloadSnapshot {
	units := make([]controller.UnitItem, len(w.Units))
	for i, u := range w.Units {
		units[i] = toControllerUnitItem(u)
	}
	return controller.WorkloadSnapshot{
		Tenant: w.Tenant,
		Workload: controller.WorkloadItem{
			Name:       w.Workload.Name,
			Generation: w.Workload.Generation,
			Revision:   w.Workload.Revision,
			Spec: work.WorkloadSpec{
				Replicas: w.Workload.Spec.Replicas,
				Template: toWorkTemplate(w.Workload.Spec.Template),
				Refs:     toWorkRefs(w.Workload.Spec.Refs),
			},
			Status: work.WorkloadStatus{
				ObservedGeneration: w.Workload.Status.ObservedGeneration,
				DesiredUnits:       w.Workload.Status.DesiredUnits,
				CurrentUnits:       w.Workload.Status.CurrentUnits,
				ReadyUnits:         w.Workload.Status.ReadyUnits,
				Conditions:         toWorkConds(w.Workload.Status.Conditions),
			},
			HasStatus: w.Workload.HasStatus,
		},
		Units: units,
	}
}

func toControllerPlacementSnap(w esrPlacementSnapWire) (controller.PlacementSnapshot, error) {
	nodes := make([]work.NodeCandidate, len(w.Nodes))
	for i, n := range w.Nodes {
		st, err := parseEsrNodeState(n.State)
		if err != nil {
			return controller.PlacementSnapshot{}, err
		}
		nodes[i] = work.NodeCandidate{Name: n.Name, State: st, Evictable: n.Evictable}
	}
	return controller.PlacementSnapshot{
		Tenant: w.Tenant,
		Unit:   toControllerUnitItem(w.Unit),
		Nodes:  nodes,
	}, nil
}

func toControllerScope(w esrScopeWire) (controller.ControllerScope, error) {
	switch w.Preset {
	case "workload":
		return controller.WorkloadControllerScope(w.Tenants...), nil
	case "placement":
		return controller.UnitPlacementControllerScope(w.Tenants...), nil
	case "custom":
		sys := make([]controller.SysResource, len(w.ReadOnlySys))
		for i, s := range w.ReadOnlySys {
			sys[i] = controller.SysResource(s)
		}
		pks := make([]controller.GroupKind, len(w.PrimaryKinds))
		for i, gk := range w.PrimaryKinds {
			pks[i] = controller.GroupKind{Group: gk.Group, Kind: gk.Kind}
		}
		writes := make([]controller.WritePerm, len(w.Writes))
		for i, wp := range w.Writes {
			ent, err := parseEsrEntrance(wp.Entrance)
			if err != nil {
				return controller.ControllerScope{}, err
			}
			v, err := parseEsrVerb(wp.Verb)
			if err != nil {
				return controller.ControllerScope{}, err
			}
			writes[i] = controller.WritePerm{Group: wp.Group, Kind: wp.Kind, Entrance: ent, Verb: v}
		}
		ownScopes := make(map[controller.GroupKind]ownership.Scope, len(w.OwnershipScopes))
		for _, entry := range w.OwnershipScopes {
			gk := controller.GroupKind{Group: entry.Group, Kind: entry.Kind}
			rules := make([]ownership.Rule, len(entry.Rules))
			for i, r := range entry.Rules {
				perms := ownership.PermSet | ownership.PermOwn
				if r.AllowDelete {
					perms = ownership.PermRegular
				}
				var (
					rule ownership.Rule
					err  error
				)
				switch r.MatchKind {
				case "root":
					rule, err = ownership.NewRootRule(perms)
				case "exact":
					rule, err = ownership.NewExactRule(ownership.Path(slices.Clone(r.PrefixPath)), perms)
				case "subtree":
					rule, err = ownership.NewSubtreeRule(ownership.Path(slices.Clone(r.PrefixPath)), perms)
				default:
					return controller.ControllerScope{}, fmt.Errorf("unknown match_kind %q", r.MatchKind)
				}
				if err != nil {
					return controller.ControllerScope{}, err
				}
				rules[i] = rule
			}
			sc, err := ownership.NewScope(rules...)
			if err != nil {
				return controller.ControllerScope{}, err
			}
			ownScopes[gk] = sc
		}
		statusPfxs := make(map[controller.GroupKind][]ownership.Path, len(w.StatusPrefixes))
		for _, entry := range w.StatusPrefixes {
			gk := controller.GroupKind{Group: entry.Group, Kind: entry.Kind}
			pfxs := make([]ownership.Path, len(entry.Prefixes))
			for i, p := range entry.Prefixes {
				pfxs[i] = ownership.Path(slices.Clone(p))
			}
			statusPfxs[gk] = pfxs
		}
		return controller.ControllerScope{
			Name:            w.Name,
			Tenants:         slices.Clone(w.Tenants),
			ReadOnlySys:     sys,
			PrimaryKinds:    pks,
			Writes:          writes,
			OwnershipScopes: ownScopes,
			StatusPrefixes:  statusPfxs,
			Bindings:        controller.IntraTenantOnlyBindingChecker{},
		}, nil
	default:
		return controller.ControllerScope{}, fmt.Errorf("unknown scope preset %q", w.Preset)
	}
}

func qualifiedRefFor(obj keyspace.Object) lkal.Ref {
	qk := obj.Kind
	if obj.Group != "" && obj.Group != keyspace.CoreGroup {
		qk = obj.Kind + "." + obj.Group
	}
	return lkal.Ref{qk, obj.Name}
}

func toControllerRequest(w esrRequestWire) (controller.Request, error) {
	ent, err := parseEsrEntrance(w.Entrance)
	if err != nil {
		return controller.Request{}, err
	}
	v, err := parseEsrVerb(w.Verb)
	if err != nil {
		return controller.Request{}, err
	}
	leafPaths := make([]ownership.Path, len(w.LeafPaths))
	for i, p := range w.LeafPaths {
		leafPaths[i] = ownership.Path(slices.Clone(p))
	}
	statusPaths := make([]ownership.Path, len(w.StatusPaths))
	for i, p := range w.StatusPaths {
		statusPaths[i] = ownership.Path(slices.Clone(p))
	}
	target := keyspace.Object{Group: w.Object.Group, Kind: w.Object.Kind, Name: w.Object.Name}
	var proof *controller.RefProof
	if w.RefProof != nil {
		src := keyspace.Object{
			Group: w.RefProof.Source.Group,
			Kind:  w.RefProof.Source.Kind,
			Name:  w.RefProof.Source.Name,
		}
		var specRec lkal.Record
		if w.RefProof.SourceRefsTarget {
			specRec = lkal.Record{Fields: []lkal.Field{
				{Key: "refs", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "target", Value: qualifiedRefFor(target)},
				}}},
			}}
		}
		proof = &controller.RefProof{
			Source:         src,
			BackRefPresent: w.RefProof.BackRefPresent,
			SourceDoc:      controller.BuildSpecEnvelope(src, 1, specRec),
		}
	}
	return controller.Request{
		Tenant:       w.Tenant,
		SysResource:  controller.SysResource(w.SysResource),
		Object:       target,
		Entrance:     ent,
		Verb:         v,
		LeafPaths:    leafPaths,
		StatusPaths:  statusPaths,
		RefProof:     proof,
		IdentityHash: w.IdentityHash,
	}, nil
}

func projectActionToWire(scope controller.ControllerScope, isPlacement bool, act controller.Action) (esrActionWire, error) {
	out := esrActionWire{
		Kind:        act.Kind.String(),
		Tenant:      act.Tenant,
		Group:       act.Object.Group,
		KindName:    act.Object.Kind,
		Name:        act.Object.Name,
		ExpectedRev: act.ExpectedRev,
		HasSpec:     act.Spec != nil,
		UnitOwner:   []string{},
		StatusOps:   []esrCondWire{},
		InScope:     controller.InScope(scope, act.ToRequest()) == nil,
	}
	if act.Spec != nil {
		if isPlacement {
			if act.Kind == controller.ActionApply {
				for _, f := range act.Spec.Fields {
					if f.Key == "placement" {
						rec, ok := f.Value.(lkal.Record)
						if !ok {
							return esrActionWire{}, fmt.Errorf("placement spec field is not record")
						}
						p, err := work.DecodePlacement(rec)
						if err != nil {
							return esrActionWire{}, err
						}
						out.Placement = &esrPlacementWire{Node: p.Node, Epoch: p.Epoch}
					}
				}
			}
		} else {
			us, err := work.DecodeUnitSpec(*act.Spec)
			if err != nil {
				return esrActionWire{}, err
			}
			out.UnitOwner = slices.Clone([]string(us.Owner))
			out.UnitImage = us.Template.Image
		}
	}
	if act.Status != nil {
		ws, err := work.DecodeWorkloadStatus(*act.Status)
		if err != nil {
			return esrActionWire{}, err
		}
		conds := make([]esrCondWire, 0, len(ws.Conditions))
		for k, c := range ws.Conditions {
			conds = append(conds, esrCondWire{Name: k, State: c.State, Reason: c.Reason})
		}
		slices.SortFunc(conds, func(a, b esrCondWire) int {
			return strings.Compare(a.Name, b.Name)
		})
		out.WorkloadStatus = &esrWorkloadStatusWire{
			ObservedGeneration: ws.ObservedGeneration,
			DesiredUnits:       ws.DesiredUnits,
			CurrentUnits:       ws.CurrentUnits,
			ReadyUnits:         ws.ReadyUnits,
			Conditions:         conds,
		}
	}
	if len(act.StatusOps) > 0 {
		ops := make([]esrCondWire, 0, len(act.StatusOps))
		for _, op := range act.StatusOps {
			condName := strings.TrimPrefix(op.Path, "status/condition/")
			rec, ok := op.Value.(lkal.Record)
			if !ok {
				return esrActionWire{}, fmt.Errorf("status op %q value is not record", op.Path)
			}
			var st, reason string
			for _, f := range rec.Fields {
				switch f.Key {
				case "state":
					if e, ok := f.Value.(lkal.Enum); ok {
						st = string(e)
					}
				case "reason":
					if s, ok := f.Value.(lkal.String); ok {
						reason = string(s)
					}
				}
			}
			ops = append(ops, esrCondWire{Name: condName, State: st, Reason: reason})
		}
		out.StatusOps = ops
	}
	return out, nil
}

func defaultEsrTemplate(img string) esrTemplateWire {
	return esrTemplateWire{
		Image:   img,
		Command: []string{},
		Args:    []string{},
		Env:     []esrKVWire{},
		Mounts:  []esrMountEntryWire{},
	}
}

func genEsrTemplate(rng *rand.Rand) esrTemplateWire {
	t := defaultEsrTemplate(pick(rng, esrImages))
	if chance(rng, 45) {
		t.Command = []string{"/bin/app"}
	}
	if chance(rng, 40) {
		t.Args = []string{"--port=8080", "--mode=prod"}
	}
	if chance(rng, 55) {
		t.Env = append(t.Env, esrKVWire{Key: "ENV", Value: pick(rng, []string{"dev", "prod"})})
		if chance(rng, 45) {
			t.Env = append(t.Env, esrKVWire{Key: "LOG", Value: pick(rng, []string{"info", "debug"})})
		}
	}
	if chance(rng, 40) {
		mt := pick(rng, []string{"", "bind"})
		opts := []string{}
		if chance(rng, 50) {
			opts = []string{"ro"}
		}
		t.Mounts = append(t.Mounts, esrMountEntryWire{
			Key:         "data",
			Source:      "/host/data",
			Destination: "/data",
			MountType:   mt,
			Options:     opts,
		})
	}
	if chance(rng, 35) {
		t.WorkingDir = "/app"
	}
	t.Restart = pick(rng, []string{"", "onFailure", "always", "never"})
	if chance(rng, 40) {
		t.StopGraceMs = i64ptr(pick(rng, []int64{10000, 5000}))
	}
	if chance(rng, 30) {
		t.BackoffBaseMs = i64ptr(pick(rng, []int64{1000, 500}))
	}
	if chance(rng, 30) {
		t.BackoffMaxMs = i64ptr(pick(rng, []int64{300000, 60000}))
	}
	if chance(rng, 30) {
		t.BackoffResetMs = i64ptr(pick(rng, []int64{60000, 30000}))
	}
	return t
}

func genEsrRefs(rng *rand.Rand) []esrRefEntryWire {
	out := []esrRefEntryWire{}
	if chance(rng, 50) {
		out = append(out, esrRefEntryWire{Key: "cfg", Kind: "configmap", Name: pick(rng, []string{"app-cfg", "app-cfg-2"})})
	}
	if chance(rng, 35) {
		out = append(out, esrRefEntryWire{Key: "sec", Kind: "secret", Name: "db-creds"})
	}
	return out
}

func genWorkloadOp(rng *rand.Rand, profile string) esrOp {
	tenant := pick(rng, esrTenants)
	wlName := pick(rng, []string{"web", "api", "worker"})
	replicas := int64(rng.IntN(4))
	tmpl := genEsrTemplate(rng)
	refs := genEsrRefs(rng)
	gen := int64(1 + rng.IntN(5))
	rev := int64(1 + rng.IntN(20))
	owner := []string{work.QualifiedWorkload, wlName}

	wlStatus := esrWorkloadStatusWire{
		ObservedGeneration: gen,
		DesiredUnits:       replicas,
		CurrentUnits:       replicas,
		ReadyUnits:         replicas,
		Conditions: []esrCondWire{
			{Name: "Ready", State: "true", Reason: "Available"},
			{Name: "Progressing", State: "false", Reason: "Settled"},
		},
	}
	hasStatus := chance(rng, 70)
	units := []esrUnitItemWire{}

	switch profile {
	case "wl_invalid_tenant":
		tenant = "BAD_TENANT"
	case "wl_invalid_name":
		wlName = "-bad-"
	case "wl_create_units":
		replicas = 2
		hasStatus = false
	case "wl_prune_retired":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v2")
		refs = []esrRefEntryWire{}
		oldTmpl := defaultEsrTemplate("registry.local/app:v1")
		oldTmpl.Env = []esrKVWire{{Key: "OLD", Value: "1"}}
		oldTmpl.WorkingDir = "/legacy"
		oldTmpl.Command = []string{"/old"}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   7,
			Spec: esrUnitSpecWire{
				Owner:    owner,
				Template: oldTmpl,
				Refs:     []esrRefEntryWire{{Key: "oldref", Kind: "configmap", Name: "old"}},
			},
			Status:    esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus: true,
		}}
		hasStatus = false
	case "wl_update_apply":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v2")
		oldTmpl := defaultEsrTemplate("registry.local/app:v1")
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   9,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: refs},
			Status:     esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
	case "wl_delete_surplus":
		replicas = 1
		units = []esrUnitItemWire{
			{
				Name:       wlName + "-0",
				Generation: 1,
				Revision:   4,
				Spec:       esrUnitSpecWire{Owner: owner, Template: tmpl, Refs: refs, Placement: &esrPlacementWire{Node: "node-a", Epoch: 1}},
				Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
			{
				Name:       wlName + "-2",
				Generation: 1,
				Revision:   6,
				Spec:       esrUnitSpecWire{Owner: owner, Template: tmpl, Refs: refs},
				Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
			{
				Name:       wlName + "-1",
				Generation: 1,
				Revision:   5,
				Spec:       esrUnitSpecWire{Owner: owner, Template: tmpl, Refs: refs},
				Status:     esrUnitStatusWire{Phase: "stopped", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
		}
		hasStatus = false
	case "wl_converged_noop":
		replicas = 2
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Restart = ""
		explicitTmpl := defaultEsrTemplate("registry.local/app:v1")
		explicitTmpl.Restart = "onFailure"
		explicitTmpl.StopGraceMs = i64ptr(10000)
		explicitTmpl.BackoffBaseMs = i64ptr(1000)
		explicitTmpl.BackoffMaxMs = i64ptr(300000)
		explicitTmpl.BackoffResetMs = i64ptr(60000)
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{
			{
				Name:       wlName + "-0",
				Generation: 1,
				Revision:   4,
				Spec:       esrUnitSpecWire{Owner: owner, Template: explicitTmpl, Refs: []esrRefEntryWire{}, Placement: &esrPlacementWire{Node: "node-b", Epoch: 2}},
				Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
			{
				Name:       wlName + "-1",
				Generation: 1,
				Revision:   5,
				Spec:       esrUnitSpecWire{Owner: owner, Template: tmpl, Refs: []esrRefEntryWire{}},
				Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
			{
				Name:       "foreign-0",
				Generation: 1,
				Revision:   3,
				Spec:       esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, Template: tmpl, Refs: []esrRefEntryWire{}},
				Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
		}
		hasStatus = true
		wlStatus = esrWorkloadStatusWire{
			ObservedGeneration: gen,
			DesiredUnits:       2,
			CurrentUnits:       2,
			ReadyUnits:         2,
			Conditions: []esrCondWire{
				{Name: "Ready", State: "true", Reason: "Available"},
				{Name: "Progressing", State: "false", Reason: "Settled"},
			},
		}
	case "wl_settled_status_update":
		replicas = 1
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   4,
			Spec:       esrUnitSpecWire{Owner: owner, Template: tmpl, Refs: refs, Placement: &esrPlacementWire{Node: "node-a", Epoch: 1}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = true
		wlStatus = esrWorkloadStatusWire{
			ObservedGeneration: gen,
			DesiredUnits:       1,
			CurrentUnits:       1,
			ReadyUnits:         0,
			Conditions: []esrCondWire{
				{Name: "Ready", State: "false", Reason: "Reconciling"},
				{Name: "Progressing", State: "true", Reason: "Reconciling"},
			},
		}
	default:
		nUnits := rng.IntN(5)
		for i := range nUnits {
			uOwner := owner
			uName := fmt.Sprintf("%s-%d", wlName, i)
			if chance(rng, 20) {
				uOwner = []string{work.QualifiedWorkload, "other"}
				uName = fmt.Sprintf("other-%d", i)
			}
			uTmpl := tmpl
			if chance(rng, 40) {
				uTmpl = genEsrTemplate(rng)
			}
			uRefs := refs
			if chance(rng, 35) {
				uRefs = genEsrRefs(rng)
			}
			var pl *esrPlacementWire
			if chance(rng, 45) {
				pl = &esrPlacementWire{Node: pick(rng, esrNodeNames), Epoch: int64(1 + rng.IntN(4))}
			}
			units = append(units, esrUnitItemWire{
				Name:       uName,
				Generation: int64(1 + rng.IntN(4)),
				Revision:   int64(1 + rng.IntN(30)),
				Spec:       esrUnitSpecWire{Owner: uOwner, Template: uTmpl, Refs: uRefs, Placement: pl},
				Status:     esrUnitStatusWire{Phase: pick(rng, esrUnitPhases), Conditions: []esrCondWire{}},
				HasStatus:  chance(rng, 60),
			})
		}
		if chance(rng, 40) {
			wlStatus.ReadyUnits = int64(rng.IntN(int(replicas) + 1))
			wlStatus.Conditions = []esrCondWire{
				{Name: "Ready", State: "false", Reason: "Reconciling"},
				{Name: "Progressing", State: "true", Reason: "Reconciling"},
			}
		}
	}

	return esrOp{
		Op: "reconcile_workload",
		WorkloadSnap: &esrWorkloadSnapWire{
			Tenant: tenant,
			Workload: esrWorkloadItemWire{
				Name:       wlName,
				Generation: gen,
				Revision:   rev,
				Spec:       esrWorkloadSpecWire{Replicas: replicas, Template: tmpl, Refs: refs},
				Status:     wlStatus,
				HasStatus:  hasStatus,
			},
			Units: units,
		},
	}
}

func genPlacementOp(rng *rand.Rand, profile string) esrOp {
	tenant := pick(rng, esrTenants)
	unitName := pick(rng, []string{"web-0", "api-1", "worker-2"})
	rev := int64(1 + rng.IntN(25))
	tmpl := defaultEsrTemplate("registry.local/app:v1")
	unit := esrUnitItemWire{
		Name:       unitName,
		Generation: 1,
		Revision:   rev,
		Spec: esrUnitSpecWire{
			Owner:    []string{work.QualifiedWorkload, "web"},
			Template: tmpl,
			Refs:     []esrRefEntryWire{},
		},
		Status:    esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}},
		HasStatus: true,
	}
	nodes := []esrNodeCandidateWire{}

	switch profile {
	case "pl_invalid_tenant":
		tenant = "BAD_TENANT"
	case "pl_invalid_name":
		unit.Name = "BAD.NAME!"
	case "pl_unplaced_placed":
		nodes = []esrNodeCandidateWire{
			{Name: "node-c", State: "ready", Evictable: false},
			{Name: "node-a", State: "ready", Evictable: false},
			{Name: "node-0", State: "not_ready", Evictable: false},
		}
	case "pl_unplaced_unschedulable":
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "not_ready", Evictable: true},
			{Name: "node-b", State: "pending", Evictable: false},
		}
	case "pl_healthy_noop":
		unit.Spec.Placement = &esrPlacementWire{Node: "node-a", Epoch: 2}
		unit.Status.Conditions = []esrCondWire{
			{Name: "Scheduled", State: "true", Reason: "Placed"},
			{Name: "Evicted", State: "false", Reason: "Healthy"},
		}
		nodes = []esrNodeCandidateWire{{Name: "node-a", State: "ready", Evictable: false}}
	case "pl_not_ready_kept":
		unit.Spec.Placement = &esrPlacementWire{Node: "node-a", Epoch: 1}
		unit.Status.Conditions = []esrCondWire{
			{Name: "Scheduled", State: "true", Reason: "Placed"},
		}
		nodes = []esrNodeCandidateWire{{Name: "node-a", State: "not_ready", Evictable: false}}
	case "pl_evicted_reassign":
		unit.Spec.Placement = &esrPlacementWire{Node: "node-a", Epoch: 3}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "not_ready", Evictable: true},
			{Name: "node-c", State: "ready", Evictable: false},
			{Name: "node-b", State: "ready", Evictable: false},
		}
	case "pl_evicted_prune":
		unit.Spec.Placement = &esrPlacementWire{Node: "node-a", Epoch: 2}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "not_ready", Evictable: true},
		}
	case "pl_missing_node":
		unit.Spec.Placement = &esrPlacementWire{Node: "node-gone", Epoch: 1}
		nodes = []esrNodeCandidateWire{
			{Name: "node-b", State: "ready", Evictable: false},
		}
	default:
		if chance(rng, 60) {
			unit.Spec.Placement = &esrPlacementWire{
				Node:  pick(rng, []string{"node-a", "node-b", "node-c", "node-gone"}),
				Epoch: int64(1 + rng.IntN(5)),
			}
		}
		if chance(rng, 50) {
			unit.Status.Conditions = append(unit.Status.Conditions, esrCondWire{
				Name:   "Scheduled",
				State:  pick(rng, []string{"true", "false"}),
				Reason: pick(rng, []string{"Placed", "Unschedulable"}),
			})
		}
		if chance(rng, 50) {
			unit.Status.Conditions = append(unit.Status.Conditions, esrCondWire{
				Name:   "Evicted",
				State:  pick(rng, []string{"true", "false"}),
				Reason: pick(rng, []string{"Healthy", "NodeEvicted", "ReassignedAfterEviction"}),
			})
		}
		k := rng.IntN(len(esrNodeNames) + 1)
		perm := rng.Perm(len(esrNodeNames))
		for i := range k {
			st := pick(rng, esrNodeStates)
			evict := st == "not_ready" && chance(rng, 60)
			if st == "ready" && chance(rng, 15) {
				evict = true
			}
			nodes = append(nodes, esrNodeCandidateWire{
				Name:      esrNodeNames[perm[i]],
				State:     st,
				Evictable: evict,
			})
		}
	}

	return esrOp{
		Op: "reconcile_placement",
		PlaceSnap: &esrPlacementSnapWire{
			Tenant: tenant,
			Unit:   unit,
			Nodes:  nodes,
		},
	}
}

func makeWorkloadScopeWire(tenants ...string) esrScopeWire {
	return esrScopeWire{
		Preset:          "workload",
		Tenants:         tenants,
		ReadOnlySys:     []string{},
		PrimaryKinds:    []esrGroupKindWire{},
		Writes:          []esrWritePermWire{},
		OwnershipScopes: []esrOwnershipEntryWire{},
		StatusPrefixes:  []esrStatusPrefixEntryWire{},
	}
}

func makePlacementScopeWire(tenants ...string) esrScopeWire {
	return esrScopeWire{
		Preset:          "placement",
		Tenants:         tenants,
		ReadOnlySys:     []string{},
		PrimaryKinds:    []esrGroupKindWire{},
		Writes:          []esrWritePermWire{},
		OwnershipScopes: []esrOwnershipEntryWire{},
		StatusPrefixes:  []esrStatusPrefixEntryWire{},
	}
}

func genInScopeOp(rng *rand.Rand, profile string) esrOp {
	wlScope := makeWorkloadScopeWire("acme")
	plScope := makePlacementScopeWire("acme")
	noDeleteScope := esrScopeWire{
		Preset:       "custom",
		Name:         "no-delete",
		Tenants:      []string{"acme"},
		ReadOnlySys:  []string{},
		PrimaryKinds: []esrGroupKindWire{{Group: work.GroupWork, Kind: work.KindUnit}},
		Writes: []esrWritePermWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "prune"},
		},
		OwnershipScopes: []esrOwnershipEntryWire{{
			Group: work.GroupWork,
			Kind:  work.KindUnit,
			Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "placement"}, AllowDelete: false}},
		}},
		StatusPrefixes: []esrStatusPrefixEntryWire{},
	}

	unitObj := esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	cmObj := esrObjRefWire{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "app-cfg"}
	emptyObj := esrObjRefWire{}

	mk := func(sc esrScopeWire, req esrRequestWire) esrOp {
		if req.LeafPaths == nil {
			req.LeafPaths = [][]string{}
		}
		if req.StatusPaths == nil {
			req.StatusPaths = [][]string{}
		}
		return esrOp{Op: "in_scope", Scope: &sc, Request: &req}
	}

	switch profile {
	case "scope_sys_read_ok":
		return mk(plScope, esrRequestWire{SysResource: string(controller.SysNodes), Object: emptyObj, Entrance: "none", Verb: "list"})
	case "scope_sys_write_denied":
		return mk(plScope, esrRequestWire{SysResource: string(controller.SysNodes), Object: emptyObj, Entrance: "none", Verb: "apply"})
	case "scope_sys_unlisted_denied":
		return mk(wlScope, esrRequestWire{SysResource: string(controller.SysNodes), Object: emptyObj, Entrance: "none", Verb: "list"})
	case "scope_tenant_denied":
		return mk(wlScope, esrRequestWire{Tenant: "beta", Object: unitObj, Entrance: "none", Verb: "get"})
	case "scope_primary_read_ok":
		return mk(wlScope, esrRequestWire{Tenant: "acme", Object: esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit}, Entrance: "none", Verb: "watch"})
	case "scope_non_primary_list_denied":
		return mk(wlScope, esrRequestWire{Tenant: "acme", Object: esrObjRefWire{Group: keyspace.CoreGroup, Kind: work.KindConfigMap}, Entrance: "none", Verb: "list"})
	case "scope_ref_proof_ok":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: unitObj, BackRefPresent: true, SourceRefsTarget: true},
		})
	case "scope_ref_proof_missing":
		return mk(wlScope, esrRequestWire{Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get"})
	case "scope_ref_proof_no_backref":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: unitObj, BackRefPresent: false, SourceRefsTarget: true},
		})
	case "scope_ref_proof_no_spec_ref":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: unitObj, BackRefPresent: true, SourceRefsTarget: false},
		})
	case "scope_spec_apply_ok":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "node"}, {"spec", "placement", "epoch"}},
		})
	case "scope_spec_apply_cross_denied":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "node"}},
		})
	case "scope_pl_cross_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "template", "image"}},
		})
	case "scope_spec_apply_empty_denied":
		return mk(plScope, esrRequestWire{Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply"})
	case "scope_spec_prune_ok":
		return mk(plScope, esrRequestWire{Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "prune"})
	case "scope_spec_prune_no_del_denied":
		return mk(noDeleteScope, esrRequestWire{Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "prune"})
	case "scope_spec_status_path_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"status", "phase"}},
		})
	case "scope_status_patch_ok":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "condition", "Scheduled"}},
		})
	case "scope_status_patch_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
		})
	default:
		sc := wlScope
		if chance(rng, 50) {
			sc = plScope
		}
		verb := pick(rng, []string{"get", "list", "watch", "apply", "prune", "delete", "updateStatus", "patchStatus"})
		ent := pick(rng, []string{"none", "spec", "status"})
		if chance(rng, 60) {
			switch verb {
			case "get", "list", "watch":
				ent = "none"
			case "apply", "prune", "delete":
				ent = "spec"
			default:
				ent = "status"
			}
		}
		obj := pick(rng, []esrObjRefWire{
			unitObj,
			{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"},
			cmObj,
			{Group: work.GroupWork, Kind: work.KindUnit, Name: ""},
		})
		lps := [][]string{}
		if ent == "spec" && chance(rng, 70) {
			lps = append(lps, pick(rng, [][]string{
				{"spec", "owner"},
				{"spec", "template", "image"},
				{"spec", "placement", "node"},
				{"spec", "refs", "cfg"},
				{"status", "phase"},
			}))
		}
		sps := [][]string{}
		if ent == "status" && chance(rng, 70) {
			sps = append(sps, pick(rng, [][]string{
				{"status", "condition", "Scheduled"},
				{"status", "condition", "Evicted"},
				{"status", "phase"},
				{"status", "readyUnits"},
			}))
		}
		var proof *esrRefProofWire
		if verb == "get" && obj.Kind == work.KindConfigMap && chance(rng, 65) {
			proof = &esrRefProofWire{
				Source:           pick(rng, []esrObjRefWire{unitObj, cmObj}),
				BackRefPresent:   chance(rng, 65),
				SourceRefsTarget: chance(rng, 65),
			}
		}
		return mk(sc, esrRequestWire{
			Tenant:      pick(rng, []string{"acme", "beta", "BAD"}),
			Object:      obj,
			Entrance:    ent,
			Verb:        verb,
			LeafPaths:   lps,
			StatusPaths: sps,
			RefProof:    proof,
		})
	}
}

func genScopesDisjointOp(rng *rand.Rand, profile string) esrOp {
	wl := makeWorkloadScopeWire("acme")
	pl := makePlacementScopeWire("acme")
	mkCustom := func(name string, writes []esrWritePermWire, own []esrOwnershipEntryWire, st []esrStatusPrefixEntryWire) esrScopeWire {
		return esrScopeWire{
			Preset:          "custom",
			Name:            name,
			Tenants:         []string{"acme"},
			ReadOnlySys:     []string{},
			PrimaryKinds:    []esrGroupKindWire{{Group: work.GroupWork, Kind: work.KindUnit}},
			Writes:          writes,
			OwnershipScopes: own,
			StatusPrefixes:  st,
		}
	}

	switch profile {
	case "disj_canonical":
		return esrOp{Op: "scopes_disjoint", ScopeA: &wl, ScopeB: &pl}
	case "disj_double_delete":
		a := mkCustom("del-a",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "delete"}},
			[]esrOwnershipEntryWire{}, []esrStatusPrefixEntryWire{})
		b := mkCustom("del-b",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "delete"}},
			[]esrOwnershipEntryWire{}, []esrStatusPrefixEntryWire{})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &b}
	case "disj_overlap_spec":
		a := mkCustom("sp-a",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
			[]esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "template"}, AllowDelete: true}},
			}}, []esrStatusPrefixEntryWire{})
		b := mkCustom("sp-b",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
			[]esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "exact", PrefixPath: []string{"spec", "template", "image"}, AllowDelete: true}},
			}}, []esrStatusPrefixEntryWire{})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &b}
	case "disj_root_overlap":
		a := mkCustom("root-a",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
			[]esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "root", PrefixPath: []string{}, AllowDelete: true}},
			}}, []esrStatusPrefixEntryWire{})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
	case "disj_status_disjoint":
		a := mkCustom("st-a",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
			[]esrOwnershipEntryWire{},
			[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "phase"}, {"status", "condition", "Ready"}}}})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
	case "disj_status_overlap":
		a := mkCustom("st-ov",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
			[]esrOwnershipEntryWire{},
			[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "condition"}}}})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
	default:
		choices := []string{"disj_canonical", "disj_double_delete", "disj_overlap_spec", "disj_root_overlap", "disj_status_disjoint", "disj_status_overlap"}
		return genScopesDisjointOp(rng, pick(rng, choices))
	}
}

func generateEsrCases(seed uint64, n int) []esrCase {
	rng := rand.New(rand.NewPCG(seed, 0x657372636f726531))
	wlProfiles := []string{
		"wl_invalid_tenant", "wl_invalid_name", "wl_create_units", "wl_prune_retired",
		"wl_update_apply", "wl_delete_surplus", "wl_converged_noop", "wl_settled_status_update",
	}
	plProfiles := []string{
		"pl_invalid_tenant", "pl_invalid_name", "pl_unplaced_placed", "pl_unplaced_unschedulable",
		"pl_healthy_noop", "pl_not_ready_kept", "pl_evicted_reassign", "pl_evicted_prune", "pl_missing_node",
	}
	scopeProfiles := []string{
		"scope_sys_read_ok", "scope_sys_write_denied", "scope_sys_unlisted_denied",
		"scope_tenant_denied", "scope_primary_read_ok", "scope_non_primary_list_denied",
		"scope_ref_proof_ok", "scope_ref_proof_missing", "scope_ref_proof_no_backref", "scope_ref_proof_no_spec_ref",
		"scope_spec_apply_ok", "scope_spec_apply_cross_denied", "scope_pl_cross_denied",
		"scope_spec_apply_empty_denied", "scope_spec_prune_ok", "scope_spec_prune_no_del_denied",
		"scope_spec_status_path_denied", "scope_status_patch_ok", "scope_status_patch_denied",
	}
	disjProfiles := []string{
		"disj_canonical", "disj_double_delete", "disj_overlap_spec",
		"disj_root_overlap", "disj_status_disjoint", "disj_status_overlap",
	}

	cases := make([]esrCase, n)
	for i := range n {
		ops := make([]esrOp, 0, 12)
		switch i {
		case 0:
			for _, p := range wlProfiles {
				ops = append(ops, genWorkloadOp(rng, p))
			}
			for _, p := range plProfiles {
				ops = append(ops, genPlacementOp(rng, p))
			}
		case 1:
			for _, p := range scopeProfiles {
				ops = append(ops, genInScopeOp(rng, p))
			}
			for _, p := range disjProfiles {
				ops = append(ops, genScopesDisjointOp(rng, p))
			}
			for _, ec := range esrErrorClasses {
				ops = append(ops, esrOp{Op: "decide_retry", ErrorClass: ec})
			}
		default:
			numOps := 6 + rng.IntN(10)
			for range numOps {
				roll := rng.IntN(100)
				switch {
				case roll < 30:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, wlProfiles)
					}
					ops = append(ops, genWorkloadOp(rng, prof))
				case roll < 60:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, plProfiles)
					}
					ops = append(ops, genPlacementOp(rng, prof))
				case roll < 80:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, scopeProfiles)
					}
					ops = append(ops, genInScopeOp(rng, prof))
				case roll < 90:
					ops = append(ops, genScopesDisjointOp(rng, "random"))
				default:
					ops = append(ops, esrOp{Op: "decide_retry", ErrorClass: pick(rng, esrErrorClasses)})
				}
			}
		}
		cases[i] = esrCase{ID: i, Ops: ops}
	}
	return cases
}

func encodeEsrCases(t *testing.T, cases []esrCase) [][]byte {
	t.Helper()
	out := make([][]byte, len(cases))
	for i, c := range cases {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatalf("marshal esr case %d: %v", c.ID, err)
		}
		out[i] = b
	}
	return out
}

type esrHooks struct {
	wlUseApplyInsteadOfPrune      bool
	wlSkipSurplusDelete           bool
	wlZeroExpectedRevOnUpdate     bool
	wlDropStatusUpdate            bool
	wlCountPendingAsReady         bool
	plPickMaxLexNode              bool
	plKeepEpochOneOnReassign      bool
	plEvictNotReadyNonEvictable   bool
	plDropUnschedulableStatus     bool
	plSkipPruneWhenNoReplacement  bool
	inScopeAllowSysWrite          bool
	inScopeIgnoreMissingRefProof  bool
	inScopeAllowWrongStatusPrefix bool
	disjointAllowDoubleDelete     bool
	retryOwnershipConflict        bool
}

func runEsrCase(tc esrCase, hooks esrHooks) (esrResult, error) {
	steps := make([]esrStep, len(tc.Ops))
	for i, op := range tc.Ops {
		switch op.Op {
		case "reconcile_workload":
			snap := toControllerWorkloadSnap(*op.WorkloadSnap)
			if hooks.wlCountPendingAsReady {
				for idx := range snap.Units {
					if snap.Units[idx].Status.Phase == work.PhasePending {
						snap.Units[idx].Status.Phase = work.PhaseRunning
					}
				}
			}
			acts, err := controller.ReconcileWorkload(snap)
			if err != nil {
				steps[i] = esrStep{Op: op.Op, OK: false, Disposition: "", Actions: []esrActionWire{}}
				continue
			}
			scope := controller.WorkloadControllerScope(snap.Tenant)
			wireActs := make([]esrActionWire, 0, len(acts))
			for _, a := range acts {
				if hooks.wlSkipSurplusDelete && a.Kind == controller.ActionDelete {
					continue
				}
				if hooks.wlDropStatusUpdate && a.Kind == controller.ActionUpdateStatus {
					continue
				}
				if hooks.wlUseApplyInsteadOfPrune && a.Kind == controller.ActionPrune {
					a.Kind = controller.ActionApply
				}
				if hooks.wlZeroExpectedRevOnUpdate && a.Kind == controller.ActionApply && a.ExpectedRev > 0 {
					a.ExpectedRev = 0
				}
				wa, err := projectActionToWire(scope, false, a)
				if err != nil {
					return esrResult{}, err
				}
				wireActs = append(wireActs, wa)
			}
			steps[i] = esrStep{Op: op.Op, OK: true, Disposition: "", Actions: wireActs}
		case "reconcile_placement":
			snap, err := toControllerPlacementSnap(*op.PlaceSnap)
			if err != nil {
				return esrResult{}, err
			}
			if hooks.plEvictNotReadyNonEvictable {
				for idx := range snap.Nodes {
					if snap.Nodes[idx].State == detector.StateNotReady {
						snap.Nodes[idx].Evictable = true
					}
				}
			}
			acts, err := controller.ReconcilePlacement(snap)
			if err != nil {
				steps[i] = esrStep{Op: op.Op, OK: false, Disposition: "", Actions: []esrActionWire{}}
				continue
			}
			scope := controller.UnitPlacementControllerScope(snap.Tenant)
			wireActs := make([]esrActionWire, 0, len(acts))
			for _, a := range acts {
				if hooks.plSkipPruneWhenNoReplacement && a.Kind == controller.ActionPrune {
					continue
				}
				if hooks.plDropUnschedulableStatus && a.Kind == controller.ActionPatchStatus && len(a.StatusOps) == 1 {
					continue
				}
				wa, err := projectActionToWire(scope, true, a)
				if err != nil {
					return esrResult{}, err
				}
				if hooks.plPickMaxLexNode && wa.Placement != nil {
					maxNode := wa.Placement.Node
					for _, n := range snap.Nodes {
						if work.IsPlacementEligible(n) && n.Name > maxNode {
							maxNode = n.Name
						}
					}
					wa.Placement.Node = maxNode
				}
				if hooks.plKeepEpochOneOnReassign && wa.Placement != nil && wa.Placement.Epoch > 1 {
					wa.Placement.Epoch = 1
				}
				wireActs = append(wireActs, wa)
			}
			steps[i] = esrStep{Op: op.Op, OK: true, Disposition: "", Actions: wireActs}
		case "in_scope":
			sc, err := toControllerScope(*op.Scope)
			if err != nil {
				return esrResult{}, err
			}
			req, err := toControllerRequest(*op.Request)
			if err != nil {
				return esrResult{}, err
			}
			ok := controller.InScope(sc, req) == nil
			if hooks.inScopeAllowSysWrite && req.SysResource != "" && req.Verb.IsWrite() && slices.Contains(sc.ReadOnlySys, req.SysResource) {
				ok = true
			}
			if hooks.inScopeIgnoreMissingRefProof && req.Verb == controller.VerbGet && req.RefProof == nil && req.Tenant != "" && slices.Contains(sc.Tenants, req.Tenant) {
				ok = true
			}
			if hooks.inScopeAllowWrongStatusPrefix && req.Entrance == controller.EntranceStatus && req.Verb == controller.VerbPatchStatus && slices.Contains(sc.Tenants, req.Tenant) {
				ok = true
			}
			steps[i] = esrStep{Op: op.Op, OK: ok, Disposition: "", Actions: []esrActionWire{}}
		case "scopes_disjoint":
			scA, err := toControllerScope(*op.ScopeA)
			if err != nil {
				return esrResult{}, err
			}
			scB, err := toControllerScope(*op.ScopeB)
			if err != nil {
				return esrResult{}, err
			}
			ok := controller.ScopesDisjoint(scA, scB)
			if hooks.disjointAllowDoubleDelete && !ok && len(scA.Writes) == 1 && len(scB.Writes) == 1 &&
				scA.Writes[0].Verb == controller.VerbDelete && scB.Writes[0].Verb == controller.VerbDelete {
				ok = true
			}
			steps[i] = esrStep{Op: op.Op, OK: ok, Disposition: "", Actions: []esrActionWire{}}
		case "decide_retry":
			ec, err := parseEsrErrorClass(op.ErrorClass)
			if err != nil {
				return esrResult{}, err
			}
			disp := controller.DecideRetry(ec)
			if hooks.retryOwnershipConflict && ec == controller.ErrorClassOwnershipConflict {
				disp = controller.DispositionRetryCAS
			}
			steps[i] = esrStep{Op: op.Op, OK: true, Disposition: esrDispositionString(disp), Actions: []esrActionWire{}}
		default:
			return esrResult{}, fmt.Errorf("unknown esr op %q", op.Op)
		}
	}
	return esrResult{ID: tc.ID, Steps: steps}, nil
}

func decodeEsrCond(raw json.RawMessage) (esrCondWire, error) {
	obj, err := decodeObject(raw, "name", "state", "reason")
	if err != nil {
		return esrCondWire{}, err
	}
	name, err := decodeString(obj["name"])
	if err != nil {
		return esrCondWire{}, fmt.Errorf("name: %w", err)
	}
	st, err := decodeString(obj["state"])
	if err != nil {
		return esrCondWire{}, fmt.Errorf("state: %w", err)
	}
	reason, err := decodeString(obj["reason"])
	if err != nil {
		return esrCondWire{}, fmt.Errorf("reason: %w", err)
	}
	return esrCondWire{Name: name, State: st, Reason: reason}, nil
}

func decodeEsrCondSlice(raw json.RawMessage) ([]esrCondWire, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([]esrCondWire, len(rawElems))
	for i, r := range rawElems {
		c, err := decodeEsrCond(r)
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out[i] = c
	}
	return out, nil
}

func decodeEsrPlacement(raw json.RawMessage) (*esrPlacementWire, error) {
	if isJSONNull(raw) {
		return nil, nil
	}
	obj, err := decodeObject(raw, "node", "epoch")
	if err != nil {
		return nil, err
	}
	node, err := decodeString(obj["node"])
	if err != nil {
		return nil, fmt.Errorf("node: %w", err)
	}
	epoch, err := decodeNonNegInt64(obj["epoch"])
	if err != nil {
		return nil, fmt.Errorf("epoch: %w", err)
	}
	return &esrPlacementWire{Node: node, Epoch: epoch}, nil
}

func decodeEsrWorkloadStatus(raw json.RawMessage) (*esrWorkloadStatusWire, error) {
	if isJSONNull(raw) {
		return nil, nil
	}
	obj, err := decodeObject(raw, "observed_generation", "desired_units", "current_units", "ready_units", "conditions")
	if err != nil {
		return nil, err
	}
	og, err := decodeNonNegInt64(obj["observed_generation"])
	if err != nil {
		return nil, fmt.Errorf("observed_generation: %w", err)
	}
	du, err := decodeNonNegInt64(obj["desired_units"])
	if err != nil {
		return nil, fmt.Errorf("desired_units: %w", err)
	}
	cu, err := decodeNonNegInt64(obj["current_units"])
	if err != nil {
		return nil, fmt.Errorf("current_units: %w", err)
	}
	ru, err := decodeNonNegInt64(obj["ready_units"])
	if err != nil {
		return nil, fmt.Errorf("ready_units: %w", err)
	}
	conds, err := decodeEsrCondSlice(obj["conditions"])
	if err != nil {
		return nil, fmt.Errorf("conditions: %w", err)
	}
	return &esrWorkloadStatusWire{
		ObservedGeneration: og,
		DesiredUnits:       du,
		CurrentUnits:       cu,
		ReadyUnits:         ru,
		Conditions:         conds,
	}, nil
}

func decodeEsrAction(raw json.RawMessage) (esrActionWire, error) {
	obj, err := decodeObject(raw,
		"kind", "tenant", "group", "kind_name", "name", "expected_rev",
		"has_spec", "unit_owner", "unit_image", "placement", "workload_status",
		"status_ops", "in_scope",
	)
	if err != nil {
		return esrActionWire{}, err
	}
	kind, err := decodeString(obj["kind"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("kind: %w", err)
	}
	if !slices.Contains(esrActionKinds, kind) {
		return esrActionWire{}, fmt.Errorf("unknown action kind %q", kind)
	}
	tenant, err := decodeString(obj["tenant"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("tenant: %w", err)
	}
	group, err := decodeString(obj["group"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("group: %w", err)
	}
	kindName, err := decodeString(obj["kind_name"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("kind_name: %w", err)
	}
	name, err := decodeString(obj["name"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("name: %w", err)
	}
	expRev, err := decodeNonNegInt64(obj["expected_rev"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("expected_rev: %w", err)
	}
	hasSpec, err := decodeBool(obj["has_spec"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("has_spec: %w", err)
	}
	owner, err := decodeStringSlice(obj["unit_owner"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("unit_owner: %w", err)
	}
	img, err := decodeString(obj["unit_image"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("unit_image: %w", err)
	}
	pl, err := decodeEsrPlacement(obj["placement"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("placement: %w", err)
	}
	ws, err := decodeEsrWorkloadStatus(obj["workload_status"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("workload_status: %w", err)
	}
	ops, err := decodeEsrCondSlice(obj["status_ops"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("status_ops: %w", err)
	}
	inScope, err := decodeBool(obj["in_scope"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("in_scope: %w", err)
	}
	return esrActionWire{
		Kind:           kind,
		Tenant:         tenant,
		Group:          group,
		KindName:       kindName,
		Name:           name,
		ExpectedRev:    expRev,
		HasSpec:        hasSpec,
		UnitOwner:      owner,
		UnitImage:      img,
		Placement:      pl,
		WorkloadStatus: ws,
		StatusOps:      ops,
		InScope:        inScope,
	}, nil
}

func decodeEsrStep(raw json.RawMessage) (esrStep, error) {
	obj, err := decodeObject(raw, "op", "ok", "disposition", "actions")
	if err != nil {
		return esrStep{}, err
	}
	op, err := decodeString(obj["op"])
	if err != nil {
		return esrStep{}, fmt.Errorf("op: %w", err)
	}
	if !slices.Contains(esrOpNames, op) {
		return esrStep{}, fmt.Errorf("unknown op %q", op)
	}
	ok, err := decodeBool(obj["ok"])
	if err != nil {
		return esrStep{}, fmt.Errorf("ok: %w", err)
	}
	disp, err := decodeString(obj["disposition"])
	if err != nil {
		return esrStep{}, fmt.Errorf("disposition: %w", err)
	}
	if !slices.Contains(esrDispositions, disp) {
		return esrStep{}, fmt.Errorf("unknown disposition %q", disp)
	}
	var rawActs []json.RawMessage
	if err := decodeStrictJSON(obj["actions"], &rawActs); err != nil {
		return esrStep{}, fmt.Errorf("actions: %w", err)
	}
	if rawActs == nil {
		return esrStep{}, fmt.Errorf("actions: null array")
	}
	acts := make([]esrActionWire, len(rawActs))
	for i, ra := range rawActs {
		a, err := decodeEsrAction(ra)
		if err != nil {
			return esrStep{}, fmt.Errorf("actions[%d]: %w", i, err)
		}
		acts[i] = a
	}
	return esrStep{Op: op, OK: ok, Disposition: disp, Actions: acts}, nil
}

func decodeEsrResult(line []byte) (esrResult, error) {
	trimmed := bytes.TrimSpace(line)
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var rawTop json.RawMessage
	if err := dec.Decode(&rawTop); err != nil {
		return esrResult{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return esrResult{}, fmt.Errorf("unexpected trailing data in result line: %v", err)
	}
	top, err := decodeObject(rawTop, "id", "steps")
	if err != nil {
		return esrResult{}, err
	}
	id, err := decodeNonNegInt(top["id"])
	if err != nil {
		return esrResult{}, fmt.Errorf("id: %w", err)
	}
	var rawSteps []json.RawMessage
	if err := decodeStrictJSON(top["steps"], &rawSteps); err != nil {
		return esrResult{}, fmt.Errorf("steps: %w", err)
	}
	if rawSteps == nil {
		return esrResult{}, fmt.Errorf("steps: null array")
	}
	steps := make([]esrStep, len(rawSteps))
	for i, rs := range rawSteps {
		s, err := decodeEsrStep(rs)
		if err != nil {
			return esrResult{}, fmt.Errorf("steps[%d]: %w", i, err)
		}
		steps[i] = s
	}
	return esrResult{ID: id, Steps: steps}, nil
}

func compareEsrConds(prefix string, want, got []esrCondWire) string {
	if len(want) != len(got) {
		return fmt.Sprintf("%s len: lean=%d go=%d", prefix, len(want), len(got))
	}
	for i := range want {
		if want[i].Name != got[i].Name {
			return fmt.Sprintf("%s[%d].name: lean=%q go=%q", prefix, i, want[i].Name, got[i].Name)
		}
		if want[i].State != got[i].State {
			return fmt.Sprintf("%s[%d].state: lean=%q go=%q", prefix, i, want[i].State, got[i].State)
		}
		if want[i].Reason != got[i].Reason {
			return fmt.Sprintf("%s[%d].reason: lean=%q go=%q", prefix, i, want[i].Reason, got[i].Reason)
		}
	}
	return ""
}

func compareEsrAction(prefix string, w, g esrActionWire) string {
	switch {
	case w.Kind != g.Kind:
		return fmt.Sprintf("%s.kind: lean=%q go=%q", prefix, w.Kind, g.Kind)
	case w.Tenant != g.Tenant:
		return fmt.Sprintf("%s.tenant: lean=%q go=%q", prefix, w.Tenant, g.Tenant)
	case w.Group != g.Group:
		return fmt.Sprintf("%s.group: lean=%q go=%q", prefix, w.Group, g.Group)
	case w.KindName != g.KindName:
		return fmt.Sprintf("%s.kind_name: lean=%q go=%q", prefix, w.KindName, g.KindName)
	case w.Name != g.Name:
		return fmt.Sprintf("%s.name: lean=%q go=%q", prefix, w.Name, g.Name)
	case w.ExpectedRev != g.ExpectedRev:
		return fmt.Sprintf("%s.expected_rev: lean=%d go=%d", prefix, w.ExpectedRev, g.ExpectedRev)
	case w.HasSpec != g.HasSpec:
		return fmt.Sprintf("%s.has_spec: lean=%v go=%v", prefix, w.HasSpec, g.HasSpec)
	case !slices.Equal(w.UnitOwner, g.UnitOwner):
		return fmt.Sprintf("%s.unit_owner: lean=%v go=%v", prefix, w.UnitOwner, g.UnitOwner)
	case w.UnitImage != g.UnitImage:
		return fmt.Sprintf("%s.unit_image: lean=%q go=%q", prefix, w.UnitImage, g.UnitImage)
	case w.InScope != g.InScope:
		return fmt.Sprintf("%s.in_scope: lean=%v go=%v", prefix, w.InScope, g.InScope)
	}
	if (w.Placement == nil) != (g.Placement == nil) {
		return fmt.Sprintf("%s.placement presence: lean=%v go=%v", prefix, w.Placement != nil, g.Placement != nil)
	}
	if w.Placement != nil {
		if w.Placement.Node != g.Placement.Node {
			return fmt.Sprintf("%s.placement.node: lean=%q go=%q", prefix, w.Placement.Node, g.Placement.Node)
		}
		if w.Placement.Epoch != g.Placement.Epoch {
			return fmt.Sprintf("%s.placement.epoch: lean=%d go=%d", prefix, w.Placement.Epoch, g.Placement.Epoch)
		}
	}
	if (w.WorkloadStatus == nil) != (g.WorkloadStatus == nil) {
		return fmt.Sprintf("%s.workload_status presence: lean=%v go=%v", prefix, w.WorkloadStatus != nil, g.WorkloadStatus != nil)
	}
	if w.WorkloadStatus != nil {
		ws, gs := w.WorkloadStatus, g.WorkloadStatus
		switch {
		case ws.ObservedGeneration != gs.ObservedGeneration:
			return fmt.Sprintf("%s.workload_status.observed_generation: lean=%d go=%d", prefix, ws.ObservedGeneration, gs.ObservedGeneration)
		case ws.DesiredUnits != gs.DesiredUnits:
			return fmt.Sprintf("%s.workload_status.desired_units: lean=%d go=%d", prefix, ws.DesiredUnits, gs.DesiredUnits)
		case ws.CurrentUnits != gs.CurrentUnits:
			return fmt.Sprintf("%s.workload_status.current_units: lean=%d go=%d", prefix, ws.CurrentUnits, gs.CurrentUnits)
		case ws.ReadyUnits != gs.ReadyUnits:
			return fmt.Sprintf("%s.workload_status.ready_units: lean=%d go=%d", prefix, ws.ReadyUnits, gs.ReadyUnits)
		}
		if diff := compareEsrConds(prefix+".workload_status.conditions", ws.Conditions, gs.Conditions); diff != "" {
			return diff
		}
	}
	return compareEsrConds(prefix+".status_ops", w.StatusOps, g.StatusOps)
}

func compareEsrResult(want, got esrResult) string {
	if want.ID != got.ID {
		return fmt.Sprintf("id mismatch: lean=%d go=%d", want.ID, got.ID)
	}
	if len(want.Steps) != len(got.Steps) {
		return fmt.Sprintf("steps len mismatch: lean=%d go=%d", len(want.Steps), len(got.Steps))
	}
	for i := range want.Steps {
		w, g := want.Steps[i], got.Steps[i]
		switch {
		case w.Op != g.Op:
			return fmt.Sprintf("step %d op: lean=%q go=%q", i, w.Op, g.Op)
		case w.OK != g.OK:
			return fmt.Sprintf("step %d ok: lean=%v go=%v", i, w.OK, g.OK)
		case w.Disposition != g.Disposition:
			return fmt.Sprintf("step %d disposition: lean=%q go=%q", i, w.Disposition, g.Disposition)
		case len(w.Actions) != len(g.Actions):
			return fmt.Sprintf("step %d actions len: lean=%d go=%d", i, len(w.Actions), len(g.Actions))
		}
		for j := range w.Actions {
			if diff := compareEsrAction(fmt.Sprintf("step %d action %d", i, j), w.Actions[j], g.Actions[j]); diff != "" {
				return diff
			}
		}
	}
	return ""
}

func cloneEsrResult(r esrResult) esrResult {
	steps := make([]esrStep, len(r.Steps))
	for i, s := range r.Steps {
		acts := make([]esrActionWire, len(s.Actions))
		for j, a := range s.Actions {
			ac := a
			ac.UnitOwner = slices.Clone(a.UnitOwner)
			if a.Placement != nil {
				p := *a.Placement
				ac.Placement = &p
			}
			if a.WorkloadStatus != nil {
				ws := *a.WorkloadStatus
				ws.Conditions = slices.Clone(a.WorkloadStatus.Conditions)
				ac.WorkloadStatus = &ws
			}
			ac.StatusOps = slices.Clone(a.StatusOps)
			acts[j] = ac
		}
		steps[i] = esrStep{Op: s.Op, OK: s.OK, Disposition: s.Disposition, Actions: acts}
	}
	return esrResult{ID: r.ID, Steps: steps}
}

func leanEsrResults(t *testing.T, cases []esrCase) ([][]byte, [][]byte, []esrResult) {
	t.Helper()
	encoded := encodeEsrCases(t, cases)
	lines, err := RunModel("esr", encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != len(cases) {
		t.Fatalf("RunModel returned %d lines, want %d", len(lines), len(cases))
	}
	results := make([]esrResult, len(lines))
	for i, line := range lines {
		res, err := decodeEsrResult(line)
		if err != nil {
			t.Fatalf("id=%d decode error: %v\ncase: %s\nlean: %s", cases[i].ID, err, encoded[i], line)
		}
		results[i] = res
	}
	return encoded, lines, results
}

func TestEsrMatchesLeanModel(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateEsrCases(cfg.Seed, cfg.Cases)
	encoded, leanLines, leanResults := leanEsrResults(t, cases)

	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags drt -run '^TestEsrMatchesLeanModel$' ./core/drt/...", cfg.Seed, cfg.Cases)
	totalSteps := 0
	for i, tc := range cases {
		goRes, err := runEsrCase(tc, esrHooks{})
		if err != nil {
			t.Fatalf("seed=%d id=%d go error: %v\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, err, encoded[i], leanLines[i], repro)
		}
		if diff := compareEsrResult(leanResults[i], goRes); diff != "" {
			t.Fatalf("seed=%d id=%d mismatch (%s)\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, diff, encoded[i], leanLines[i], repro)
		}
		totalSteps += len(goRes.Steps)
	}
	t.Logf("compared %d cases (%d steps, seed=%d)", len(cases), totalSteps, cfg.Seed)
}

func checkEsrCoverage(t *testing.T, cases []esrCase, results []esrResult, seed uint64) {
	t.Helper()
	seen := map[string]int{}
	for i, tc := range cases {
		res := results[i]
		for j, op := range tc.Ops {
			s := res.Steps[j]
			seen["op/"+s.Op]++
			switch op.Op {
			case "reconcile_workload":
				if !s.OK {
					seen["wl/error"]++
				} else if len(s.Actions) == 0 {
					seen["wl/noop"]++
				}
				for _, a := range s.Actions {
					seen["wl/action/"+a.Kind]++
					if a.Kind == "apply" && a.ExpectedRev == 0 {
						seen["wl/create"]++
					}
					if a.Kind == "apply" && a.ExpectedRev > 0 {
						seen["wl/update"]++
					}
					if a.WorkloadStatus != nil {
						for _, c := range a.WorkloadStatus.Conditions {
							if c.Name == "Ready" {
								seen["wl/status/ready="+c.State]++
							}
						}
					}
					if a.InScope {
						seen["wl/in_scope"]++
					}
				}
			case "reconcile_placement":
				if !s.OK {
					seen["pl/error"]++
				} else if len(s.Actions) == 0 {
					seen["pl/noop"]++
				}
				for _, a := range s.Actions {
					seen["pl/action/"+a.Kind]++
					if a.Placement != nil {
						if a.Placement.Epoch == 1 {
							seen["pl/epoch=1"]++
						} else if a.Placement.Epoch > 1 {
							seen["pl/epoch>1"]++
						}
					}
					for _, opCond := range a.StatusOps {
						seen["pl/cond/"+opCond.Name+"="+opCond.State+"/"+opCond.Reason]++
					}
					if a.InScope {
						seen["pl/in_scope"]++
					}
				}
			case "in_scope":
				if s.OK {
					seen["in_scope/true"]++
				} else {
					seen["in_scope/false"]++
				}
				if op.Request.SysResource != "" {
					seen[fmt.Sprintf("in_scope/sys/%v", s.OK)]++
				}
				if op.Request.RefProof != nil {
					seen[fmt.Sprintf("in_scope/ref_proof/%v", s.OK)]++
				}
			case "scopes_disjoint":
				seen[fmt.Sprintf("scopes_disjoint/%v", s.OK)]++
			case "decide_retry":
				seen["retry/class/"+op.ErrorClass]++
				seen["retry/disp/"+s.Disposition]++
			}
		}
	}

	required := []string{
		"op/reconcile_workload",
		"op/reconcile_placement",
		"op/in_scope",
		"op/scopes_disjoint",
		"op/decide_retry",
		"wl/error",
		"wl/noop",
		"wl/action/apply",
		"wl/action/prune",
		"wl/action/delete",
		"wl/action/updateStatus",
		"wl/create",
		"wl/update",
		"wl/status/ready=true",
		"wl/status/ready=false",
		"wl/in_scope",
		"pl/error",
		"pl/noop",
		"pl/action/apply",
		"pl/action/prune",
		"pl/action/patchStatus",
		"pl/epoch=1",
		"pl/epoch>1",
		"pl/cond/Scheduled=true/Placed",
		"pl/cond/Scheduled=false/Unschedulable",
		"pl/cond/Evicted=false/Healthy",
		"pl/cond/Evicted=true/ReassignedAfterEviction",
		"pl/cond/Evicted=true/NodeEvicted",
		"pl/in_scope",
		"in_scope/true",
		"in_scope/false",
		"in_scope/sys/true",
		"in_scope/sys/false",
		"in_scope/ref_proof/true",
		"in_scope/ref_proof/false",
		"scopes_disjoint/true",
		"scopes_disjoint/false",
		"retry/disp/fail_closed",
		"retry/disp/retry_cas",
		"retry/disp/re_read_on_indeterminate",
	}
	for _, ec := range esrErrorClasses {
		required = append(required, "retry/class/"+ec)
	}
	for _, item := range required {
		if seen[item] == 0 {
			t.Errorf("no case reached coverage item %q (seed=%d, cases=%d)", item, seed, len(cases))
		}
	}
}

func TestEsrCasesReachEveryOutcome(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateEsrCases(cfg.Seed, cfg.Cases)
	_, _, results := leanEsrResults(t, cases)
	checkEsrCoverage(t, cases, results, cfg.Seed)
}

func checkEsrFieldMutations(t *testing.T, results []esrResult, firstLine []byte) {
	t.Helper()
	applied := map[string]int{}
	assertDetects := func(kind string, orig esrResult, mutate func(r *esrResult)) {
		t.Helper()
		mut := cloneEsrResult(orig)
		mutate(&mut)
		applied[kind]++
		if compareEsrResult(orig, mut) == "" {
			t.Fatalf("mutation %q on case %d was not detected", kind, orig.ID)
		}
	}

	for _, orig := range results {
		assertDetects("id+1", orig, func(r *esrResult) { r.ID++ })
		if n := len(orig.Steps); n > 0 {
			assertDetects("drop-last-step", orig, func(r *esrResult) { r.Steps = r.Steps[:n-1] })
		}
		for si, st := range orig.Steps {
			assertDetects("step-op", orig, func(r *esrResult) {
				if r.Steps[si].Op == "in_scope" {
					r.Steps[si].Op = "decide_retry"
				} else {
					r.Steps[si].Op = "in_scope"
				}
			})
			assertDetects("step-ok", orig, func(r *esrResult) { r.Steps[si].OK = !r.Steps[si].OK })
			assertDetects("step-disposition", orig, func(r *esrResult) {
				if r.Steps[si].Disposition == "fail_closed" {
					r.Steps[si].Disposition = "retry_cas"
				} else {
					r.Steps[si].Disposition = "fail_closed"
				}
			})
			if len(st.Actions) > 0 {
				assertDetects("drop-action", orig, func(r *esrResult) {
					r.Steps[si].Actions = r.Steps[si].Actions[:len(r.Steps[si].Actions)-1]
				})
			}
			for ai, a := range st.Actions {
				assertDetects("act-kind", orig, func(r *esrResult) {
					if r.Steps[si].Actions[ai].Kind == "apply" {
						r.Steps[si].Actions[ai].Kind = "prune"
					} else {
						r.Steps[si].Actions[ai].Kind = "apply"
					}
				})
				assertDetects("act-tenant", orig, func(r *esrResult) { r.Steps[si].Actions[ai].Tenant += "x" })
				assertDetects("act-group", orig, func(r *esrResult) { r.Steps[si].Actions[ai].Group += "x" })
				assertDetects("act-kind_name", orig, func(r *esrResult) { r.Steps[si].Actions[ai].KindName += "x" })
				assertDetects("act-name", orig, func(r *esrResult) { r.Steps[si].Actions[ai].Name += "x" })
				assertDetects("act-expected_rev", orig, func(r *esrResult) { r.Steps[si].Actions[ai].ExpectedRev++ })
				assertDetects("act-has_spec", orig, func(r *esrResult) { r.Steps[si].Actions[ai].HasSpec = !r.Steps[si].Actions[ai].HasSpec })
				assertDetects("act-unit_owner", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitOwner = append(r.Steps[si].Actions[ai].UnitOwner, "x") })
				assertDetects("act-unit_image", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitImage += ":mut" })
				assertDetects("act-in_scope", orig, func(r *esrResult) { r.Steps[si].Actions[ai].InScope = !r.Steps[si].Actions[ai].InScope })
				if a.Placement != nil {
					assertDetects("act-placement-nil", orig, func(r *esrResult) { r.Steps[si].Actions[ai].Placement = nil })
					assertDetects("act-placement-node", orig, func(r *esrResult) { r.Steps[si].Actions[ai].Placement.Node += "x" })
					assertDetects("act-placement-epoch", orig, func(r *esrResult) { r.Steps[si].Actions[ai].Placement.Epoch++ })
				}
				if a.WorkloadStatus != nil {
					assertDetects("act-ws-nil", orig, func(r *esrResult) { r.Steps[si].Actions[ai].WorkloadStatus = nil })
					assertDetects("act-ws-gen", orig, func(r *esrResult) { r.Steps[si].Actions[ai].WorkloadStatus.ObservedGeneration++ })
					assertDetects("act-ws-desired", orig, func(r *esrResult) { r.Steps[si].Actions[ai].WorkloadStatus.DesiredUnits++ })
					assertDetects("act-ws-current", orig, func(r *esrResult) { r.Steps[si].Actions[ai].WorkloadStatus.CurrentUnits++ })
					assertDetects("act-ws-ready", orig, func(r *esrResult) { r.Steps[si].Actions[ai].WorkloadStatus.ReadyUnits++ })
					if len(a.WorkloadStatus.Conditions) > 0 {
						assertDetects("act-ws-cond-name", orig, func(r *esrResult) { r.Steps[si].Actions[ai].WorkloadStatus.Conditions[0].Name += "x" })
						assertDetects("act-ws-cond-state", orig, func(r *esrResult) { r.Steps[si].Actions[ai].WorkloadStatus.Conditions[0].State = "unknown" })
						assertDetects("act-ws-cond-reason", orig, func(r *esrResult) { r.Steps[si].Actions[ai].WorkloadStatus.Conditions[0].Reason += "x" })
					}
				}
				if len(a.StatusOps) > 0 {
					assertDetects("act-status-op-len", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].StatusOps = r.Steps[si].Actions[ai].StatusOps[:len(r.Steps[si].Actions[ai].StatusOps)-1]
					})
					assertDetects("act-status-op-reason", orig, func(r *esrResult) { r.Steps[si].Actions[ai].StatusOps[0].Reason += "x" })
				}
			}
		}
	}

	for _, kind := range []string{
		"id+1", "drop-last-step", "step-op", "step-ok", "step-disposition", "drop-action",
		"act-kind", "act-tenant", "act-group", "act-kind_name", "act-name", "act-expected_rev",
		"act-has_spec", "act-unit_owner", "act-unit_image", "act-in_scope",
		"act-placement-nil", "act-placement-node", "act-placement-epoch",
		"act-ws-nil", "act-ws-gen", "act-ws-desired", "act-ws-current", "act-ws-ready",
		"act-ws-cond-name", "act-ws-cond-state", "act-ws-cond-reason",
		"act-status-op-len", "act-status-op-reason",
	} {
		if applied[kind] == 0 {
			t.Errorf("mutation %q was never applicable across %d cases", kind, len(results))
		}
	}

	var raw map[string]any
	if err := json.Unmarshal(firstLine, &raw); err != nil {
		t.Fatal(err)
	}
	raw["extra"] = 1
	withExtra, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}

	invalidLines := []struct {
		name string
		line string
	}{
		{"unknown top-level field", string(withExtra)},
		{"missing id", `{"steps":[]}`},
		{"missing steps", `{"id":0}`},
		{"null steps", `{"id":0,"steps":null}`},
		{"negative id", `{"id":-1,"steps":[]}`},
		{"trailing object", `{"id":0,"steps":[]}{"id":1,"steps":[]}`},
		{"unknown op", `{"id":0,"steps":[{"op":"bogus","ok":true,"disposition":"","actions":[]}]}`},
		{"unknown disposition", `{"id":0,"steps":[{"op":"decide_retry","ok":true,"disposition":"bogus","actions":[]}]}`},
		{"null actions", `{"id":0,"steps":[{"op":"in_scope","ok":true,"disposition":"","actions":null}]}`},
		{"unknown action kind", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"disposition":"","actions":[{"kind":"explode","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":0,"has_spec":false,"unit_owner":[],"unit_image":"","placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"negative expected_rev", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":-1,"has_spec":false,"unit_owner":[],"unit_image":"","placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"extra action field", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"has_spec":false,"unit_owner":[],"unit_image":"","placement":null,"workload_status":null,"status_ops":[],"in_scope":true,"extra":1}]}]}`},
	}
	for _, tc := range invalidLines {
		if _, err := decodeEsrResult([]byte(tc.line)); err == nil {
			t.Errorf("decodeEsrResult accepted %s: %s", tc.name, tc.line)
		}
	}

	validLine := `{"id":7,"steps":[{"op":"reconcile_placement","ok":true,"disposition":"","actions":[{"kind":"apply","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":4,"has_spec":true,"unit_owner":[],"unit_image":"","placement":{"node":"node-a","epoch":2},"workload_status":null,"status_ops":[],"in_scope":true}]}]}`
	got, err := decodeEsrResult([]byte(validLine))
	if err != nil {
		t.Fatalf("decodeEsrResult(valid): %v", err)
	}
	want := esrResult{
		ID: 7,
		Steps: []esrStep{{
			Op: "reconcile_placement", OK: true, Disposition: "",
			Actions: []esrActionWire{{
				Kind: "apply", Tenant: "acme", Group: "work.nayutar", KindName: "unit", Name: "web-0",
				ExpectedRev: 4, HasSpec: true, UnitOwner: []string{}, UnitImage: "",
				Placement: &esrPlacementWire{Node: "node-a", Epoch: 2},
				StatusOps: []esrCondWire{}, InScope: true,
			}},
		}},
	}
	if diff := compareEsrResult(want, got); diff != "" {
		t.Fatalf("decodeEsrResult(valid) differs from expected: %s", diff)
	}
}

func TestEsrComparisonDetectsEveryFieldMutation(t *testing.T) {
	cases := generateEsrCases(1, 30)
	_, leanLines, results := leanEsrResults(t, cases)
	checkEsrFieldMutations(t, results, leanLines[0])
}

type esrHookVariant struct {
	name  string
	hooks esrHooks
}

func esrBrokenVariants() []esrHookVariant {
	return []esrHookVariant{
		{"workload uses Apply instead of Prune for retired fields", esrHooks{wlUseApplyInsteadOfPrune: true}},
		{"workload skips surplus unit delete", esrHooks{wlSkipSurplusDelete: true}},
		{"workload zeroes expected_rev on existing unit update", esrHooks{wlZeroExpectedRevOnUpdate: true}},
		{"workload drops status update action", esrHooks{wlDropStatusUpdate: true}},
		{"workload counts pending units as ready", esrHooks{wlCountPendingAsReady: true}},
		{"placement picks lexicographically largest node", esrHooks{plPickMaxLexNode: true}},
		{"placement keeps epoch 1 on reassignment", esrHooks{plKeepEpochOneOnReassign: true}},
		{"placement evicts NotReady node before Evictable permit", esrHooks{plEvictNotReadyNonEvictable: true}},
		{"placement drops Unschedulable status patch", esrHooks{plDropUnschedulableStatus: true}},
		{"placement skips Prune when no replacement node exists", esrHooks{plSkipPruneWhenNoReplacement: true}},
		{"InScope allows write on read-only /sys/nodes/", esrHooks{inScopeAllowSysWrite: true}},
		{"InScope allows non-primary read without RefProof", esrHooks{inScopeIgnoreMissingRefProof: true}},
		{"InScope ignores status prefix restriction", esrHooks{inScopeAllowWrongStatusPrefix: true}},
		{"ScopesDisjoint allows two controllers both holding Delete", esrHooks{disjointAllowDoubleDelete: true}},
		{"DecideRetry retries K201 ownership conflict", esrHooks{retryOwnershipConflict: true}},
	}
}

func TestEsrDRTCatchesBrokenImplementations(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateEsrCases(cfg.Seed, cfg.Cases)
	_, _, leanResults := leanEsrResults(t, cases)

	for _, v := range esrBrokenVariants() {
		t.Run(v.name, func(t *testing.T) {
			caught := false
			for i, tc := range cases {
				goRes, err := runEsrCase(tc, v.hooks)
				if err != nil {
					caught = true
					break
				}
				if compareEsrResult(leanResults[i], goRes) != "" {
					caught = true
					break
				}
			}
			if !caught {
				t.Fatalf("DRT failed to catch broken implementation %q across %d cases (seed=%d)", v.name, len(cases), cfg.Seed)
			}
		})
	}
}

func TestEsrGoCorpusAndHooksSelfCheck(t *testing.T) {
	cases := generateEsrCases(1, 50)
	_ = encodeEsrCases(t, cases)
	results := make([]esrResult, len(cases))
	var firstLine []byte
	for i, tc := range cases {
		res, err := runEsrCase(tc, esrHooks{})
		if err != nil {
			t.Fatalf("case %d runEsrCase error: %v", tc.ID, err)
		}
		line, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("case %d marshal result: %v", tc.ID, err)
		}
		if i == 0 {
			firstLine = line
		}
		decoded, err := decodeEsrResult(line)
		if err != nil {
			t.Fatalf("case %d decodeEsrResult: %v\nline: %s", tc.ID, err, line)
		}
		if diff := compareEsrResult(res, decoded); diff != "" {
			t.Fatalf("case %d round-trip diff: %s", tc.ID, diff)
		}
		results[i] = decoded
	}
	checkEsrCoverage(t, cases, results, 1)
	checkEsrFieldMutations(t, results, firstLine)
	for _, v := range esrBrokenVariants() {
		caught := false
		for i, tc := range cases {
			mutRes, err := runEsrCase(tc, v.hooks)
			if err != nil || compareEsrResult(results[i], mutRes) != "" {
				caught = true
				break
			}
		}
		if !caught {
			t.Fatalf("broken hook %q produced zero divergence on Go corpus", v.name)
		}
	}
}
