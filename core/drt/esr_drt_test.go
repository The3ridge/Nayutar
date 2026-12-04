//go:build drt

package drt

import (
	"bytes"
	"encoding/json"
	"errors"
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

type esrStatusOpWire struct {
	OpKind string `json:"op_kind"`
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
	Kind            string                 `json:"kind"`
	Tenant          string                 `json:"tenant"`
	Group           string                 `json:"group"`
	KindName        string                 `json:"kind_name"`
	Name            string                 `json:"name"`
	ExpectedRev     int64                  `json:"expected_rev"`
	HasSpec         bool                   `json:"has_spec"`
	UnitOwner       []string               `json:"unit_owner"`
	UnitTemplate    *esrTemplateWire       `json:"unit_template"`
	UnitRefs        []esrRefEntryWire      `json:"unit_refs"`
	LeafPaths       [][]string             `json:"leaf_paths"`
	ProjectionError string                 `json:"projection_error"`
	StatusPaths     [][]string             `json:"status_paths"`
	Placement       *esrPlacementWire      `json:"placement"`
	WorkloadStatus  *esrWorkloadStatusWire `json:"workload_status"`
	StatusOps       []esrStatusOpWire      `json:"status_ops"`
	InScope         bool                   `json:"in_scope"`
}

type esrStep struct {
	Op          string          `json:"op"`
	OK          bool            `json:"ok"`
	ErrorClass  string          `json:"error_class"`
	Disposition string          `json:"disposition"`
	Actions     []esrActionWire `json:"actions"`
}

type esrResult struct {
	ID    int       `json:"id"`
	Steps []esrStep `json:"steps"`
}

var (
	esrOpNames          = []string{"reconcile_workload", "reconcile_placement", "in_scope", "scopes_disjoint", "decide_retry"}
	esrActionKinds      = []string{"apply", "prune", "delete", "updateStatus", "patchStatus"}
	esrStatusOpKinds    = []string{"test", "set", "del"}
	esrDispositions     = []string{"", "fail_closed", "retry_cas", "re_read_on_indeterminate"}
	esrStepErrorClasses = []string{
		"",
		"invalid_tenant",
		"invalid_name",
		"invalid_replicas",
		"invalid_spec",
		"invalid_status",
		"invalid_placement",
		"other",
	}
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

func cloneI64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func classifyReconcileErr(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "invalid tenant"):
		return "invalid_tenant"
	case strings.Contains(msg, "invalid workload name") || strings.Contains(msg, "invalid unit name"):
		return "invalid_name"
	case strings.Contains(msg, "must be >= 0"):
		return "invalid_replicas"
	case strings.Contains(msg, "encode desired unit spec"):
		return "invalid_spec"
	case strings.Contains(msg, "encode workload"):
		return "invalid_status"
	case strings.Contains(msg, "encode placement") || strings.Contains(msg, "encode replacement"):
		return "invalid_placement"
	default:
		return "other"
	}
}

func fromWorkTemplate(t work.ContainerTemplate) esrTemplateWire {
	cmd := slices.Clone(t.Command)
	if cmd == nil {
		cmd = []string{}
	}
	args := slices.Clone(t.Args)
	if args == nil {
		args = []string{}
	}
	env := make([]esrKVWire, 0, len(t.Env))
	for k, v := range t.Env {
		env = append(env, esrKVWire{Key: k, Value: v})
	}
	slices.SortFunc(env, func(a, b esrKVWire) int {
		return strings.Compare(a.Key, b.Key)
	})
	mounts := make([]esrMountEntryWire, 0, len(t.Mounts))
	for k, m := range t.Mounts {
		opts := slices.Clone(m.Options)
		if opts == nil {
			opts = []string{}
		}
		mounts = append(mounts, esrMountEntryWire{
			Key:         k,
			Source:      m.Source,
			Destination: m.Destination,
			MountType:   m.Type,
			Options:     opts,
		})
	}
	slices.SortFunc(mounts, func(a, b esrMountEntryWire) int {
		return strings.Compare(a.Key, b.Key)
	})
	return esrTemplateWire{
		Image:          t.Image,
		Command:        cmd,
		Args:           args,
		Env:            env,
		Mounts:         mounts,
		WorkingDir:     t.WorkingDir,
		Restart:        t.Restart,
		StopGraceMs:    cloneI64Ptr(t.StopGraceMs),
		BackoffBaseMs:  cloneI64Ptr(t.BackoffBaseMs),
		BackoffMaxMs:   cloneI64Ptr(t.BackoffMaxMs),
		BackoffResetMs: cloneI64Ptr(t.BackoffResetMs),
	}
}

func fromWorkRefs(refs map[string]lkal.Ref) ([]esrRefEntryWire, error) {
	out := make([]esrRefEntryWire, 0, len(refs))
	for k, r := range refs {
		if len(r) != 2 {
			return nil, fmt.Errorf("ref %q has len %d, want 2", k, len(r))
		}
		out = append(out, esrRefEntryWire{Key: k, Kind: r[0], Name: r[1]})
	}
	slices.SortFunc(out, func(a, b esrRefEntryWire) int {
		return strings.Compare(a.Key, b.Key)
	})
	return out, nil
}

func rawEsrPaths(paths []ownership.Path) [][]string {
	if len(paths) == 0 {
		return [][]string{}
	}
	out := make([][]string, len(paths))
	for i, p := range paths {
		seg := slices.Clone([]string(p))
		if seg == nil {
			seg = []string{}
		}
		out[i] = seg
	}
	return out
}

func sortEsrPaths(paths []ownership.Path) [][]string {
	out := rawEsrPaths(paths)
	slices.SortFunc(out, slices.Compare[[]string, string])
	return out
}

func classifyProjectionErr(err error) string {
	if err == nil {
		return ""
	}
	var oe *ownership.Error
	if errors.As(err, &oe) && oe.Code != "" {
		return string(oe.Code)
	}
	return "other"
}

func projectActionToWire(scope controller.ControllerScope, isPlacement bool, act controller.Action) (esrActionWire, error) {
	req := act.ToRequest()
	leafPaths := slices.Clone(req.LeafPaths)
	var projErr string
	if req.Declaration != nil {
		projected, err := ownership.ProjectDeclaration(*req.Declaration, false)
		if err != nil {
			projErr = classifyProjectionErr(err)
		} else {
			for _, lf := range projected {
				leafPaths = append(leafPaths, lf.Path)
			}
		}
	}
	out := esrActionWire{
		Kind:            act.Kind.String(),
		Tenant:          act.Tenant,
		Group:           act.Object.Group,
		KindName:        act.Object.Kind,
		Name:            act.Object.Name,
		ExpectedRev:     act.ExpectedRev,
		HasSpec:         act.Spec != nil,
		UnitOwner:       []string{},
		UnitRefs:        []esrRefEntryWire{},
		LeafPaths:       sortEsrPaths(leafPaths),
		ProjectionError: projErr,
		StatusPaths:     rawEsrPaths(req.StatusPaths),
		StatusOps:       []esrStatusOpWire{},
		InScope:         controller.InScope(scope, req) == nil,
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
			tmpl := fromWorkTemplate(us.Template)
			out.UnitTemplate = &tmpl
			refs, err := fromWorkRefs(us.Refs)
			if err != nil {
				return esrActionWire{}, err
			}
			out.UnitRefs = refs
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
		ops := make([]esrStatusOpWire, 0, len(act.StatusOps))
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
			ops = append(ops, esrStatusOpWire{OpKind: op.Kind.String(), Name: condName, State: st, Reason: reason})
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

func genEsrLeafSafeTemplate(rng *rand.Rand) esrTemplateWire {
	t := defaultEsrTemplate(pick(rng, esrImages))
	if chance(rng, 70) {
		t.Env = append(t.Env, esrKVWire{Key: "ENV", Value: pick(rng, []string{"dev", "prod"})})
		if chance(rng, 50) {
			t.Env = append(t.Env, esrKVWire{Key: "LOG", Value: pick(rng, []string{"info", "debug"})})
		}
	}
	return t
}

func genEsrValidTemplate(rng *rand.Rand) esrTemplateWire {
	t := defaultEsrTemplate(pick(rng, esrImages))
	if chance(rng, 50) {
		t.Command = pick(rng, [][]string{{"/bin/app"}, {"/bin/sh", "-c"}})
	}
	if chance(rng, 50) {
		t.Args = pick(rng, [][]string{{"--port=8080", "--mode=prod"}, {"--verbose"}})
	}
	if chance(rng, 60) {
		t.Env = append(t.Env, esrKVWire{Key: "ENV", Value: pick(rng, []string{"dev", "prod"})})
		if chance(rng, 45) {
			t.Env = append(t.Env, esrKVWire{Key: "LOG", Value: pick(rng, []string{"info", "debug"})})
		}
	}
	if chance(rng, 45) {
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
	if chance(rng, 45) {
		t.WorkingDir = pick(rng, []string{"/app", "/srv/work"})
	}
	t.Restart = pick(rng, []string{"", "onFailure", "always", "never"})
	if chance(rng, 45) {
		t.StopGraceMs = i64ptr(pick(rng, []int64{10000, 5000}))
	}
	if chance(rng, 40) {
		t.BackoffBaseMs = i64ptr(pick(rng, []int64{1000, 500}))
	}
	if chance(rng, 40) {
		t.BackoffMaxMs = i64ptr(pick(rng, []int64{300000, 60000}))
	}
	if chance(rng, 40) {
		t.BackoffResetMs = i64ptr(pick(rng, []int64{60000, 30000}))
	}
	return t
}

func genEsrTemplate(rng *rand.Rand) esrTemplateWire {
	t := genEsrValidTemplate(rng)
	if chance(rng, 6) {
		switch rng.IntN(6) {
		case 0:
			t.Image = ""
		case 1:
			t.Restart = "sometimes"
		case 2:
			t.Mounts = append(t.Mounts, esrMountEntryWire{Key: "badsrc", Source: "", Destination: "/data", Options: []string{}})
		case 3:
			t.Mounts = append(t.Mounts, esrMountEntryWire{Key: "baddst", Source: "/host/data", Destination: "", Options: []string{}})
		case 4:
			t.Mounts = append(t.Mounts, esrMountEntryWire{Key: "$mnt", Source: "/host/a", Destination: "/data", Options: []string{}})
		case 5:
			t.Env = append(t.Env, esrKVWire{Key: "$SECRET", Value: "1"})
		}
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

func esrLongWorkloadName() string {
	return strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." +
		strings.Repeat("c", 60) + "." + strings.Repeat("d", 60) + ".12345678"
}

func genWorkloadOp(rng *rand.Rand, profile string) esrOp {
	tenant := pick(rng, esrTenants)
	wlName := pick(rng, []string{"web", "api", "worker"})
	replicas := int64(rng.IntN(4))
	tmpl := genEsrValidTemplate(rng)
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
	case "wl_invalid_template_empty_image":
		replicas = 1
		tmpl = defaultEsrTemplate("")
	case "wl_invalid_template_bad_restart":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Restart = "sometimes"
	case "wl_invalid_template_empty_mount_source":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Mounts = []esrMountEntryWire{{Key: "data", Source: "", Destination: "/data", Options: []string{}}}
	case "wl_invalid_template_empty_mount_dest":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Mounts = []esrMountEntryWire{{Key: "data", Source: "/host/data", Destination: "", Options: []string{}}}
	case "wl_omitted_leaf_paths_fields":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Command = []string{"/bin/app"}
		tmpl.Args = []string{"--port=8080"}
		tmpl.Env = []esrKVWire{{Key: "ENV", Value: "prod"}}
		tmpl.Mounts = []esrMountEntryWire{{Key: "data", Source: "/host/data", Destination: "/data", MountType: "bind", Options: []string{"ro"}}}
		tmpl.WorkingDir = "/app"
		tmpl.Restart = "always"
		tmpl.StopGraceMs = i64ptr(5000)
		tmpl.BackoffBaseMs = i64ptr(500)
		tmpl.BackoffMaxMs = i64ptr(60000)
		tmpl.BackoffResetMs = i64ptr(30000)
		hasStatus = false
	case "wl_invalid_mount_key":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Mounts = []esrMountEntryWire{{Key: "$mnt", Source: "/host/a", Destination: "/data", Options: []string{}}}
		hasStatus = false
	case "wl_invalid_env_key":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Env = []esrKVWire{{Key: "$SECRET", Value: "1"}}
		hasStatus = false
	case "wl_invalid_ref_key":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{{Key: "$ref", Kind: "configmap", Name: "app-cfg"}}
		hasStatus = false
	case "wl_stale_bad_unit_name":
		replicas = 0
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       "Bad_Unit",
			Generation: 1,
			Revision:   3,
			Spec:       esrUnitSpecWire{Owner: owner, Template: tmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_long_name_bad_child_unit":
		wlName = esrLongWorkloadName()
		owner = []string{work.QualifiedWorkload, wlName}
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_stale_bad_foreign_unit":
		replicas = 0
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       "Bad_Unit",
			Generation: 1,
			Revision:   3,
			Spec:       esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, Template: tmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_create_units":
		replicas = 2
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Env = []esrKVWire{{Key: "ENV", Value: "prod"}, {Key: "LOG", Value: "info"}}
		refs = []esrRefEntryWire{
			{Key: "cfg", Kind: "configmap", Name: "app-cfg"},
			{Key: "sec", Kind: "secret", Name: "db-creds"},
		}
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
		tmpl.Command = []string{"/bin/app"}
		tmpl.Args = []string{"--port=9090"}
		tmpl.Env = []esrKVWire{{Key: "ENV", Value: "dev"}}
		tmpl.Mounts = []esrMountEntryWire{{Key: "data", Source: "/host/data", Destination: "/data", MountType: "bind", Options: []string{"ro"}}}
		tmpl.WorkingDir = "/app"
		tmpl.Restart = "onFailure"
		tmpl.StopGraceMs = i64ptr(5000)
		tmpl.BackoffBaseMs = i64ptr(500)
		tmpl.BackoffMaxMs = i64ptr(60000)
		tmpl.BackoffResetMs = i64ptr(30000)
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
		tmpl = genEsrValidTemplate(rng)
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
		tmpl = genEsrValidTemplate(rng)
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
		rollTmpl := rng.IntN(100)
		switch {
		case rollTmpl < 20:
			tmpl = genEsrLeafSafeTemplate(rng)
		case rollTmpl < 90:
			tmpl = genEsrValidTemplate(rng)
		default:
			tmpl = genEsrTemplate(rng)
		}
		nUnits := rng.IntN(5)
		for i := range nUnits {
			uOwner := owner
			uName := fmt.Sprintf("%s-%d", wlName, i)
			if chance(rng, 20) {
				uOwner = []string{work.QualifiedWorkload, "other"}
				uName = fmt.Sprintf("other-%d", i)
			} else if chance(rng, 8) {
				uName = "Bad_Unit"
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
	case "pl_invalid_name_underscore":
		unit.Name = "Bad_Unit"
	case "pl_invalid_name_empty":
		unit.Name = ""
	case "pl_invalid_name_too_long":
		unit.Name = esrLongWorkloadName() + "-0"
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
		if chance(rng, 50) {
			unit.Spec.Template = genEsrValidTemplate(rng)
		}
		if chance(rng, 8) {
			unit.Name = pick(rng, []string{"Bad_Unit", "BAD.NAME!", ""})
		}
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

func makeCustomScopeWire(name string, tenants []string, primary []esrGroupKindWire, writes []esrWritePermWire, own []esrOwnershipEntryWire, status []esrStatusPrefixEntryWire) esrScopeWire {
	return esrScopeWire{
		Preset:          "custom",
		Name:            name,
		Tenants:         tenants,
		ReadOnlySys:     []string{},
		PrimaryKinds:    primary,
		Writes:          writes,
		OwnershipScopes: own,
		StatusPrefixes:  status,
	}
}

func genInScopeOp(rng *rand.Rand, profile string) esrOp {
	wlScope := makeWorkloadScopeWire("acme")
	plScope := makePlacementScopeWire("acme")
	noDeleteScope := makeCustomScopeWire(
		"no-delete",
		[]string{"acme"},
		[]esrGroupKindWire{{Group: work.GroupWork, Kind: work.KindUnit}},
		[]esrWritePermWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "prune"},
		},
		[]esrOwnershipEntryWire{{
			Group: work.GroupWork,
			Kind:  work.KindUnit,
			Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "placement"}, AllowDelete: false}},
		}},
		[]esrStatusPrefixEntryWire{},
	)
	rootScope := makeCustomScopeWire(
		"root-spec",
		[]string{"acme"},
		[]esrGroupKindWire{{Group: work.GroupWork, Kind: work.KindUnit}},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
		[]esrOwnershipEntryWire{{
			Group: work.GroupWork,
			Kind:  work.KindUnit,
			Rules: []esrScopeRuleWire{{MatchKind: "root", PrefixPath: []string{}, AllowDelete: true}},
		}},
		[]esrStatusPrefixEntryWire{},
	)
	badGroupPrimaryScope := makeCustomScopeWire(
		"bad-group-primary",
		[]string{"acme"},
		[]esrGroupKindWire{{Group: "BAD_GROUP", Kind: work.KindUnit}},
		[]esrWritePermWire{},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{},
	)
	badKindPrimaryScope := makeCustomScopeWire(
		"bad-kind-primary",
		[]string{"acme"},
		[]esrGroupKindWire{{Group: work.GroupWork, Kind: "BAD_KIND"}},
		[]esrWritePermWire{},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{},
	)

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
	case "scope_ref_proof_non_primary_source":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: cmObj, BackRefPresent: true, SourceRefsTarget: true},
		})
	case "scope_ref_proof_bad_source_name":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{
				Source:           esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit, Name: "BAD_SOURCE"},
				BackRefPresent:   true,
				SourceRefsTarget: true,
			},
		})
	case "scope_ref_proof_bad_source_name_no_backref":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{
				Source:           esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit, Name: "BAD_SOURCE"},
				BackRefPresent:   false,
				SourceRefsTarget: true,
			},
		})
	case "scope_ref_proof_bad_source_group":
		return mk(badGroupPrimaryScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{
				Source:           esrObjRefWire{Group: "BAD_GROUP", Kind: work.KindUnit, Name: "valid-name"},
				BackRefPresent:   true,
				SourceRefsTarget: true,
			},
		})
	case "scope_ref_proof_bad_source_kind":
		return mk(badKindPrimaryScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{
				Source:           esrObjRefWire{Group: work.GroupWork, Kind: "BAD_KIND", Name: "valid-name"},
				BackRefPresent:   true,
				SourceRefsTarget: true,
			},
		})
	case "scope_spec_apply_ok":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "node"}, {"spec", "placement", "epoch"}},
		})
	case "scope_leaf_empty_seg":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", ""}},
		})
	case "scope_leaf_dollar_seg":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "$x"}},
		})
	case "scope_leaf_ctrl_seg":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "\t"}},
		})
	case "scope_leaf_meta_label_dollar_seg":
		return mk(rootScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"meta", "labels", "$x"}},
		})
	case "scope_leaf_dollar_seg_outside_rule":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "template", "$x"}},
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
				{"spec", "placement", ""},
				{"spec", "placement", "$x"},
				{"spec", "template", "$x"},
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
			src := pick(rng, []esrObjRefWire{
				unitObj,
				cmObj,
				{Group: work.GroupWork, Kind: work.KindUnit, Name: "BAD_SOURCE"},
			})
			proof = &esrRefProofWire{
				Source:           src,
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

func esrTemplateHasInvalidField(t esrTemplateWire) bool {
	if t.Image == "" {
		return true
	}
	if t.Restart != "" && t.Restart != "never" && t.Restart != "onFailure" && t.Restart != "always" {
		return true
	}
	for _, m := range t.Mounts {
		if m.Source == "" || m.Destination == "" {
			return true
		}
	}
	return false
}

func esrHasInvalidMountKey(t esrTemplateWire) bool {
	for _, m := range t.Mounts {
		if !ownership.ValidSeg(m.Key) {
			return true
		}
	}
	return false
}

func esrHasInvalidEnvOrRefKey(t esrTemplateWire, refs []esrRefEntryWire) bool {
	for _, kv := range t.Env {
		if !ownership.ValidSeg(kv.Key) {
			return true
		}
	}
	for _, r := range refs {
		if !ownership.ValidSeg(r.Key) {
			return true
		}
	}
	return false
}

func esrTemplateHasOmittedLeafFields(t esrTemplateWire) bool {
	return len(t.Command) > 0 || len(t.Args) > 0 || len(t.Mounts) > 0 ||
		t.WorkingDir != "" || t.Restart != "" ||
		t.StopGraceMs != nil || t.BackoffBaseMs != nil ||
		t.BackoffMaxMs != nil || t.BackoffResetMs != nil
}

func esrRefMapsEqual(a, b map[string]lkal.Ref) bool {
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

func esrWorkloadWouldEmitUnitSpecWrite(snap esrWorkloadSnapWire) bool {
	if snap.Workload.Spec.Replicas <= 0 {
		return false
	}
	ownerRef := lkal.Ref{work.QualifiedWorkload, snap.Workload.Name}
	owned := make(map[string]controller.UnitItem, len(snap.Units))
	for _, u := range snap.Units {
		cu := toControllerUnitItem(u)
		if slices.Equal(cu.Spec.Owner, ownerRef) {
			owned[cu.Name] = cu
		}
	}
	desiredTmpl := toWorkTemplate(snap.Workload.Spec.Template)
	desiredRefs := toWorkRefs(snap.Workload.Spec.Refs)
	for i := range int(snap.Workload.Spec.Replicas) {
		uName := controller.UnitName(snap.Workload.Name, i)
		existing, ok := owned[uName]
		if !ok {
			return true
		}
		if !slices.Equal(ownerRef, existing.Spec.Owner) ||
			!esrRefMapsEqual(desiredRefs, existing.Spec.Refs) ||
			!controller.TemplateEquivalent(desiredTmpl, existing.Spec.Template) {
			return true
		}
	}
	return false
}

func esrLeanIsEntranceSpecPath(p []string) bool {
	if len(p) >= 2 && p[0] == "spec" {
		return true
	}
	return len(p) == 3 && p[0] == "meta" && p[1] == "labels"
}

func esrPathMatchesPrefix(pfx, p []string) bool {
	if len(pfx) > len(p) {
		return false
	}
	return slices.Equal(pfx, p[:len(pfx)])
}

func esrResolveScopeRules(sc esrScopeWire, gk esrGroupKindWire) (primary []esrGroupKindWire, writes []esrWritePermWire, rules []esrScopeRuleWire, hasRules bool) {
	switch sc.Preset {
	case "workload":
		primary = []esrGroupKindWire{
			{Group: work.GroupWork, Kind: work.KindWorkload},
			{Group: work.GroupWork, Kind: work.KindUnit},
		}
		writes = []esrWritePermWire{
			{Group: work.GroupWork, Kind: work.KindWorkload, Entrance: "status", Verb: "updateStatus"},
			{Group: work.GroupWork, Kind: work.KindWorkload, Entrance: "status", Verb: "patchStatus"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "prune"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "delete"},
		}
		if gk.Group == work.GroupWork && gk.Kind == work.KindUnit {
			rules = []esrScopeRuleWire{
				{MatchKind: "exact", PrefixPath: []string{"spec", "owner"}, AllowDelete: true},
				{MatchKind: "subtree", PrefixPath: []string{"spec", "template"}, AllowDelete: true},
				{MatchKind: "subtree", PrefixPath: []string{"spec", "refs"}, AllowDelete: true},
			}
			hasRules = true
		}
	case "placement":
		primary = []esrGroupKindWire{
			{Group: work.GroupWork, Kind: work.KindUnit},
		}
		writes = []esrWritePermWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "prune"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"},
		}
		if gk.Group == work.GroupWork && gk.Kind == work.KindUnit {
			rules = []esrScopeRuleWire{
				{MatchKind: "subtree", PrefixPath: []string{"spec", "placement"}, AllowDelete: true},
			}
			hasRules = true
		}
	case "custom":
		primary = sc.PrimaryKinds
		writes = sc.Writes
		for _, entry := range sc.OwnershipScopes {
			if entry.Group == gk.Group && entry.Kind == gk.Kind {
				rules = entry.Rules
				hasRules = true
				break
			}
		}
	}
	return primary, writes, rules, hasRules
}

func esrInScopeMatchesInvalidLeafSeg(op esrOp) bool {
	if op.Op != "in_scope" || op.Scope == nil || op.Request == nil {
		return false
	}
	sc, req := *op.Scope, *op.Request
	if req.SysResource != "" || req.Entrance != "spec" || (req.Verb != "apply" && req.Verb != "prune") {
		return false
	}
	if keyspace.ValidateTenant(req.Tenant) != nil || !slices.Contains(sc.Tenants, req.Tenant) {
		return false
	}
	if keyspace.ValidateGroup(req.Object.Group) != nil || keyspace.ValidateKind(req.Object.Kind) != nil || keyspace.ValidateName(req.Object.Name) != nil {
		return false
	}
	gk := esrGroupKindWire{Group: req.Object.Group, Kind: req.Object.Kind}
	_, writes, rules, hasRules := esrResolveScopeRules(sc, gk)
	wantPerm := esrWritePermWire{Group: gk.Group, Kind: gk.Kind, Entrance: req.Entrance, Verb: req.Verb}
	if !slices.Contains(writes, wantPerm) || !hasRules {
		return false
	}
	isPrune := req.Verb == "prune"
	if isPrune {
		hasDel := false
		for _, r := range rules {
			if r.AllowDelete {
				hasDel = true
				break
			}
		}
		if !hasDel {
			return false
		}
	}
	if req.Verb == "apply" && len(req.LeafPaths) == 0 {
		return false
	}
	hasBadSeg := false
	for _, p := range req.LeafPaths {
		if !esrLeanIsEntranceSpecPath(p) {
			return false
		}
		matched := false
		for _, r := range rules {
			if isPrune && !r.AllowDelete {
				continue
			}
			switch r.MatchKind {
			case "root":
				matched = true
			case "exact":
				matched = slices.Equal(p, r.PrefixPath)
			case "subtree":
				matched = esrPathMatchesPrefix(r.PrefixPath, p)
			}
			if matched {
				break
			}
		}
		if !matched {
			return false
		}
		if ownership.ValidatePath(ownership.Path(p)) != nil {
			hasBadSeg = true
		}
	}
	return hasBadSeg
}

func esrInScopeMatchesInvalidRefProofSource(op esrOp) bool {
	if op.Op != "in_scope" || op.Scope == nil || op.Request == nil {
		return false
	}
	sc, req := *op.Scope, *op.Request
	if req.SysResource != "" || req.Verb != "get" || req.Entrance != "none" || req.RefProof == nil {
		return false
	}
	if keyspace.ValidateTenant(req.Tenant) != nil || !slices.Contains(sc.Tenants, req.Tenant) {
		return false
	}
	if keyspace.ValidateGroup(req.Object.Group) != nil || keyspace.ValidateKind(req.Object.Kind) != nil || keyspace.ValidateName(req.Object.Name) != nil {
		return false
	}
	gk := esrGroupKindWire{Group: req.Object.Group, Kind: req.Object.Kind}
	primary, _, _, _ := esrResolveScopeRules(sc, gk)
	if slices.Contains(primary, gk) {
		return false
	}
	pf := req.RefProof
	if !pf.BackRefPresent || !pf.SourceRefsTarget {
		return false
	}
	srcGK := esrGroupKindWire{Group: pf.Source.Group, Kind: pf.Source.Kind}
	if !slices.Contains(primary, srcGK) {
		return false
	}
	return keyspace.ValidateGroup(pf.Source.Group) != nil ||
		keyspace.ValidateKind(pf.Source.Kind) != nil ||
		keyspace.ValidateName(pf.Source.Name) != nil
}

type esrActionFieldMask struct {
	leafPaths       bool
	projectionError bool
	inScope         bool
}

func esrActionMaskFromFields(fields []string) esrActionFieldMask {
	var m esrActionFieldMask
	for _, f := range fields {
		switch f {
		case "leaf_paths":
			m.leafPaths = true
		case "projection_error":
			m.projectionError = true
		case "in_scope":
			m.inScope = true
		default:
			panic(fmt.Sprintf("unknown esr masked field %q", f))
		}
	}
	return m
}

type esrModelDivergence struct {
	name         string
	modelLines   string
	reason       string
	wholeOp      bool
	maskedFields []string
	matches      func(op esrOp) bool
	reproOp      func() esrOp
}

// esrKnownModelDivergences lists Go-Lean mismatches rooted in the user-owned Lean model
// (spec/Nayutar/Esr.lean). Entries with wholeOp=true are excluded from generation;
// entries with wholeOp=false remain in the corpus and mask only maskedFields on unit spec writes.
var esrKnownModelDivergences = []esrModelDivergence{
	{
		name:       "wl_invalid_template",
		modelLines: "spec/Nayutar/Esr.lean:790-801",
		reason:     "Lean reconcileWorkload accepts invalid templates (empty image, unknown restart, empty mount source/dest) that Go work.EncodeUnitSpec rejects",
		wholeOp:    true,
		matches: func(op esrOp) bool {
			if op.Op != "reconcile_workload" || op.WorkloadSnap == nil {
				return false
			}
			s := *op.WorkloadSnap
			return keyspace.ValidateTenant(s.Tenant) == nil &&
				keyspace.ValidateName(s.Workload.Name) == nil &&
				esrTemplateHasInvalidField(s.Workload.Spec.Template)
		},
		reproOp: func() esrOp {
			return genWorkloadOp(rand.New(rand.NewPCG(1, 1)), "wl_invalid_template_empty_image")
		},
	},
	{
		name:         "wl_invalid_mount_key",
		modelLines:   "spec/Nayutar/Esr.lean:668-675,238-241",
		reason:       "Lean desiredUnitLeafPaths omits mounts and isEntranceSpecPath skips segment validation, so invalid mount keys like \"$mnt\" pass inScope in Lean while Go ownership.ProjectDeclaration rejects them with K101 (core/resource/ownership/project.go:140-142, core/resource/ownership/path.go:18-28)",
		maskedFields: []string{"leaf_paths", "projection_error", "in_scope"},
		matches: func(op esrOp) bool {
			if op.Op != "reconcile_workload" || op.WorkloadSnap == nil {
				return false
			}
			s := *op.WorkloadSnap
			return keyspace.ValidateTenant(s.Tenant) == nil &&
				keyspace.ValidateName(s.Workload.Name) == nil &&
				!esrTemplateHasInvalidField(s.Workload.Spec.Template) &&
				esrHasInvalidMountKey(s.Workload.Spec.Template) &&
				esrWorkloadWouldEmitUnitSpecWrite(s)
		},
		reproOp: func() esrOp {
			return genWorkloadOp(rand.New(rand.NewPCG(1, 2)), "wl_invalid_mount_key")
		},
	},
	{
		name:         "wl_invalid_env_or_ref_key",
		modelLines:   "spec/Nayutar/Esr.lean:238-241,673-674",
		reason:       "Lean isEntranceSpecPath skips segment validation, so invalid env/ref keys like \"$SECRET\" pass inScope in Lean while Go ownership.ProjectDeclaration rejects them with K101 (core/resource/ownership/project.go:140-142, core/resource/ownership/path.go:18-28)",
		maskedFields: []string{"leaf_paths", "projection_error", "in_scope"},
		matches: func(op esrOp) bool {
			if op.Op != "reconcile_workload" || op.WorkloadSnap == nil {
				return false
			}
			s := *op.WorkloadSnap
			return keyspace.ValidateTenant(s.Tenant) == nil &&
				keyspace.ValidateName(s.Workload.Name) == nil &&
				!esrTemplateHasInvalidField(s.Workload.Spec.Template) &&
				!esrHasInvalidMountKey(s.Workload.Spec.Template) &&
				esrHasInvalidEnvOrRefKey(s.Workload.Spec.Template, s.Workload.Spec.Refs) &&
				esrWorkloadWouldEmitUnitSpecWrite(s)
		},
		reproOp: func() esrOp {
			return genWorkloadOp(rand.New(rand.NewPCG(1, 3)), "wl_invalid_env_key")
		},
	},
	{
		name:         "wl_desired_leaf_paths_omitted_fields",
		modelLines:   "spec/Nayutar/Esr.lean:668-675",
		reason:       "Lean desiredUnitLeafPaths omits command, args, mounts, workingDir, restart, stopGraceMs, and backoff* from specLeafPaths on unit apply/prune",
		maskedFields: []string{"leaf_paths"},
		matches: func(op esrOp) bool {
			if op.Op != "reconcile_workload" || op.WorkloadSnap == nil {
				return false
			}
			s := *op.WorkloadSnap
			return keyspace.ValidateTenant(s.Tenant) == nil &&
				keyspace.ValidateName(s.Workload.Name) == nil &&
				!esrTemplateHasInvalidField(s.Workload.Spec.Template) &&
				!esrHasInvalidMountKey(s.Workload.Spec.Template) &&
				!esrHasInvalidEnvOrRefKey(s.Workload.Spec.Template, s.Workload.Spec.Refs) &&
				esrTemplateHasOmittedLeafFields(s.Workload.Spec.Template) &&
				esrWorkloadWouldEmitUnitSpecWrite(s)
		},
		reproOp: func() esrOp {
			return genWorkloadOp(rand.New(rand.NewPCG(1, 4)), "wl_omitted_leaf_paths_fields")
		},
	},
	{
		name:       "in_scope_invalid_leaf_segment",
		modelLines: "spec/Nayutar/Esr.lean:238-241",
		reason:     "Lean isEntranceSpecPath does not validate path segments, accepting empty, '$'-prefixed, and control-char segments that Go ownership.ValidatePath rejects",
		wholeOp:    true,
		matches:    esrInScopeMatchesInvalidLeafSeg,
		reproOp: func() esrOp {
			return genInScopeOp(rand.New(rand.NewPCG(1, 5)), "scope_leaf_dollar_seg")
		},
	},
	{
		name:       "in_scope_invalid_ref_proof_source",
		modelLines: "spec/Nayutar/Esr.lean:293-299",
		reason:     "Lean inScope RefProof check omits isGroup/isLabel/isSubdomain checks on pf.source that Go checkRefProof enforces via envelope.Object",
		wholeOp:    true,
		matches:    esrInScopeMatchesInvalidRefProofSource,
		reproOp: func() esrOp {
			return genInScopeOp(rand.New(rand.NewPCG(1, 6)), "scope_ref_proof_bad_source_name")
		},
	},
}

func esrMatchKnownDivergence(op esrOp) (esrModelDivergence, bool) {
	for _, d := range esrKnownModelDivergences {
		if d.matches(op) {
			return d, true
		}
	}
	return esrModelDivergence{}, false
}

func esrStepActionMask(op esrOp) esrActionFieldMask {
	d, ok := esrMatchKnownDivergence(op)
	if !ok || d.wholeOp {
		return esrActionFieldMask{}
	}
	return esrActionMaskFromFields(d.maskedFields)
}

type esrCorpusStats struct {
	generatedOps int
	excludedOps  int
	byDivergence map[string]int
}

func generateEsrCases(seed uint64, n int) []esrCase {
	cases, _ := generateEsrCasesWithStats(seed, n)
	return cases
}

func generateEsrCasesWithStats(seed uint64, n int) ([]esrCase, esrCorpusStats) {
	rng := rand.New(rand.NewPCG(seed, 0x657372636f726531))
	wlProfiles := []string{
		"wl_invalid_tenant", "wl_invalid_name",
		"wl_invalid_template_empty_image", "wl_invalid_template_bad_restart",
		"wl_invalid_template_empty_mount_source", "wl_invalid_template_empty_mount_dest",
		"wl_omitted_leaf_paths_fields", "wl_invalid_mount_key", "wl_invalid_env_key", "wl_invalid_ref_key",
		"wl_stale_bad_unit_name", "wl_long_name_bad_child_unit", "wl_stale_bad_foreign_unit",
		"wl_create_units", "wl_prune_retired",
		"wl_update_apply", "wl_delete_surplus", "wl_converged_noop", "wl_settled_status_update",
	}
	plProfiles := []string{
		"pl_invalid_tenant", "pl_invalid_name", "pl_invalid_name_underscore", "pl_invalid_name_empty", "pl_invalid_name_too_long",
		"pl_unplaced_placed", "pl_unplaced_unschedulable",
		"pl_healthy_noop", "pl_not_ready_kept", "pl_evicted_reassign", "pl_evicted_prune", "pl_missing_node",
	}
	scopeProfiles := []string{
		"scope_sys_read_ok", "scope_sys_write_denied", "scope_sys_unlisted_denied",
		"scope_tenant_denied", "scope_primary_read_ok", "scope_non_primary_list_denied",
		"scope_ref_proof_ok", "scope_ref_proof_missing", "scope_ref_proof_no_backref", "scope_ref_proof_no_spec_ref",
		"scope_ref_proof_non_primary_source", "scope_ref_proof_bad_source_name", "scope_ref_proof_bad_source_name_no_backref",
		"scope_ref_proof_bad_source_group", "scope_ref_proof_bad_source_kind",
		"scope_spec_apply_ok", "scope_leaf_empty_seg", "scope_leaf_dollar_seg", "scope_leaf_ctrl_seg",
		"scope_leaf_meta_label_dollar_seg", "scope_leaf_dollar_seg_outside_rule",
		"scope_spec_apply_cross_denied", "scope_pl_cross_denied",
		"scope_spec_apply_empty_denied", "scope_spec_prune_ok", "scope_spec_prune_no_del_denied",
		"scope_spec_status_path_denied", "scope_status_patch_ok", "scope_status_patch_denied",
	}
	disjProfiles := []string{
		"disj_canonical", "disj_double_delete", "disj_overlap_spec",
		"disj_root_overlap", "disj_status_disjoint", "disj_status_overlap",
	}

	stats := esrCorpusStats{
		byDivergence: make(map[string]int, len(esrKnownModelDivergences)),
	}
	appendIfAllowed := func(ops []esrOp, op esrOp) []esrOp {
		stats.generatedOps++
		if d, matched := esrMatchKnownDivergence(op); matched {
			stats.byDivergence[d.name]++
			if d.wholeOp {
				stats.excludedOps++
				return ops
			}
		}
		return append(ops, op)
	}

	cases := make([]esrCase, n)
	for i := range n {
		ops := make([]esrOp, 0, 12)
		switch i {
		case 0:
			for _, p := range wlProfiles {
				ops = appendIfAllowed(ops, genWorkloadOp(rng, p))
			}
			for _, p := range plProfiles {
				ops = appendIfAllowed(ops, genPlacementOp(rng, p))
			}
		case 1:
			for _, p := range scopeProfiles {
				ops = appendIfAllowed(ops, genInScopeOp(rng, p))
			}
			for _, p := range disjProfiles {
				ops = appendIfAllowed(ops, genScopesDisjointOp(rng, p))
			}
			for _, ec := range esrErrorClasses {
				ops = appendIfAllowed(ops, esrOp{Op: "decide_retry", ErrorClass: ec})
			}
		default:
			numOps := 6 + rng.IntN(10)
			for len(ops) < numOps {
				roll := rng.IntN(100)
				var op esrOp
				switch {
				case roll < 30:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, wlProfiles)
					}
					op = genWorkloadOp(rng, prof)
				case roll < 60:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, plProfiles)
					}
					op = genPlacementOp(rng, prof)
				case roll < 80:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, scopeProfiles)
					}
					op = genInScopeOp(rng, prof)
				case roll < 90:
					op = genScopesDisjointOp(rng, "random")
				default:
					op = esrOp{Op: "decide_retry", ErrorClass: pick(rng, esrErrorClasses)}
				}
				ops = appendIfAllowed(ops, op)
			}
		}
		cases[i] = esrCase{ID: i, Ops: ops}
	}
	return cases, stats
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
	wlCorruptErrorClass           bool
	wlCorruptTemplateImage        bool
	wlDropTemplateCommand         bool
	wlDropTemplateArgs            bool
	wlDropTemplateEnv             bool
	wlDropTemplateMounts          bool
	wlCorruptTemplateMountDest    bool
	wlDropTemplateWorkingDir      bool
	wlDropTemplateRestart         bool
	wlDropTemplateStopGrace       bool
	wlDropTemplateBackoffBase     bool
	wlDropTemplateBackoffMax      bool
	wlDropTemplateBackoffReset    bool
	wlDropUnitRefs                bool
	wlDropLeafPath                bool
	wlDropStatusPath              bool
	plPickMaxLexNode              bool
	plKeepEpochOneOnReassign      bool
	plEvictNotReadyNonEvictable   bool
	plDropUnschedulableStatus     bool
	plSkipPruneWhenNoReplacement  bool
	plCorruptErrorClass           bool
	plDropLeafPath                bool
	plDropStatusPath              bool
	inScopeAllowSysWrite          bool
	inScopeIgnoreMissingRefProof  bool
	inScopeAllowWrongStatusPrefix bool
	disjointAllowDoubleDelete     bool
	retryOwnershipConflict        bool
}

func mutateEmittedUnitSpec(a *controller.Action, hooks esrHooks) error {
	if a.Spec == nil {
		return nil
	}
	if !hooks.wlCorruptTemplateImage &&
		!hooks.wlDropTemplateCommand &&
		!hooks.wlDropTemplateArgs &&
		!hooks.wlDropTemplateEnv &&
		!hooks.wlDropTemplateMounts &&
		!hooks.wlCorruptTemplateMountDest &&
		!hooks.wlDropTemplateWorkingDir &&
		!hooks.wlDropTemplateRestart &&
		!hooks.wlDropTemplateStopGrace &&
		!hooks.wlDropTemplateBackoffBase &&
		!hooks.wlDropTemplateBackoffMax &&
		!hooks.wlDropTemplateBackoffReset &&
		!hooks.wlDropUnitRefs {
		return nil
	}
	us, err := work.DecodeUnitSpec(*a.Spec)
	if err != nil {
		return err
	}
	if hooks.wlCorruptTemplateImage {
		us.Template.Image += ":mut"
	}
	if hooks.wlDropTemplateCommand {
		us.Template.Command = nil
	}
	if hooks.wlDropTemplateArgs {
		us.Template.Args = nil
	}
	if hooks.wlDropTemplateEnv {
		us.Template.Env = nil
	}
	if hooks.wlDropTemplateMounts {
		us.Template.Mounts = nil
	}
	if hooks.wlCorruptTemplateMountDest && len(us.Template.Mounts) > 0 {
		for k, m := range us.Template.Mounts {
			m.Destination += "/mut"
			us.Template.Mounts[k] = m
		}
	}
	if hooks.wlDropTemplateWorkingDir {
		us.Template.WorkingDir = ""
	}
	if hooks.wlDropTemplateRestart {
		us.Template.Restart = ""
	}
	if hooks.wlDropTemplateStopGrace {
		us.Template.StopGraceMs = nil
	}
	if hooks.wlDropTemplateBackoffBase {
		us.Template.BackoffBaseMs = nil
	}
	if hooks.wlDropTemplateBackoffMax {
		us.Template.BackoffMaxMs = nil
	}
	if hooks.wlDropTemplateBackoffReset {
		us.Template.BackoffResetMs = nil
	}
	if hooks.wlDropUnitRefs {
		us.Refs = nil
	}
	rec, err := work.EncodeUnitSpec(us)
	if err != nil {
		return err
	}
	a.Spec = &rec
	return nil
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
				ec := classifyReconcileErr(err)
				if hooks.wlCorruptErrorClass && ec == "invalid_name" {
					ec = "invalid_tenant"
				}
				steps[i] = esrStep{Op: op.Op, OK: false, ErrorClass: ec, Disposition: "", Actions: []esrActionWire{}}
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
				if err := mutateEmittedUnitSpec(&a, hooks); err != nil {
					return esrResult{}, err
				}
				wa, err := projectActionToWire(scope, false, a)
				if err != nil {
					return esrResult{}, err
				}
				if hooks.wlDropLeafPath && len(wa.LeafPaths) > 0 {
					wa.LeafPaths = wa.LeafPaths[:len(wa.LeafPaths)-1]
				}
				if hooks.wlDropStatusPath && len(wa.StatusPaths) > 0 {
					wa.StatusPaths = wa.StatusPaths[:len(wa.StatusPaths)-1]
				}
				wireActs = append(wireActs, wa)
			}
			steps[i] = esrStep{Op: op.Op, OK: true, ErrorClass: "", Disposition: "", Actions: wireActs}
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
				ec := classifyReconcileErr(err)
				if hooks.plCorruptErrorClass && ec == "invalid_name" {
					ec = "invalid_tenant"
				}
				steps[i] = esrStep{Op: op.Op, OK: false, ErrorClass: ec, Disposition: "", Actions: []esrActionWire{}}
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
				if hooks.plDropLeafPath && len(wa.LeafPaths) > 0 {
					wa.LeafPaths = wa.LeafPaths[:len(wa.LeafPaths)-1]
				}
				if hooks.plDropStatusPath && len(wa.StatusPaths) > 0 {
					wa.StatusPaths = wa.StatusPaths[:len(wa.StatusPaths)-1]
				}
				wireActs = append(wireActs, wa)
			}
			steps[i] = esrStep{Op: op.Op, OK: true, ErrorClass: "", Disposition: "", Actions: wireActs}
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

func decodeEsrStatusOp(raw json.RawMessage) (esrStatusOpWire, error) {
	obj, err := decodeObject(raw, "op_kind", "name", "state", "reason")
	if err != nil {
		return esrStatusOpWire{}, err
	}
	opKind, err := decodeString(obj["op_kind"])
	if err != nil {
		return esrStatusOpWire{}, fmt.Errorf("op_kind: %w", err)
	}
	if !slices.Contains(esrStatusOpKinds, opKind) {
		return esrStatusOpWire{}, fmt.Errorf("unknown status_op op_kind %q", opKind)
	}
	name, err := decodeString(obj["name"])
	if err != nil {
		return esrStatusOpWire{}, fmt.Errorf("name: %w", err)
	}
	st, err := decodeString(obj["state"])
	if err != nil {
		return esrStatusOpWire{}, fmt.Errorf("state: %w", err)
	}
	reason, err := decodeString(obj["reason"])
	if err != nil {
		return esrStatusOpWire{}, fmt.Errorf("reason: %w", err)
	}
	return esrStatusOpWire{OpKind: opKind, Name: name, State: st, Reason: reason}, nil
}

func decodeEsrStatusOpSlice(raw json.RawMessage) ([]esrStatusOpWire, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([]esrStatusOpWire, len(rawElems))
	for i, r := range rawElems {
		op, err := decodeEsrStatusOp(r)
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out[i] = op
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

func decodeOptNonNegInt64(raw json.RawMessage) (*int64, error) {
	if isJSONNull(raw) {
		return nil, nil
	}
	v, err := decodeNonNegInt64(raw)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func decodeEsrKVSlice(raw json.RawMessage) ([]esrKVWire, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([]esrKVWire, len(rawElems))
	for i, r := range rawElems {
		obj, err := decodeObject(r, "key", "value")
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		k, err := decodeString(obj["key"])
		if err != nil {
			return nil, fmt.Errorf("[%d].key: %w", i, err)
		}
		v, err := decodeString(obj["value"])
		if err != nil {
			return nil, fmt.Errorf("[%d].value: %w", i, err)
		}
		out[i] = esrKVWire{Key: k, Value: v}
	}
	return out, nil
}

func decodeEsrMountSlice(raw json.RawMessage) ([]esrMountEntryWire, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([]esrMountEntryWire, len(rawElems))
	for i, r := range rawElems {
		obj, err := decodeObject(r, "key", "source", "destination", "mount_type", "options")
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		k, err := decodeString(obj["key"])
		if err != nil {
			return nil, fmt.Errorf("[%d].key: %w", i, err)
		}
		src, err := decodeString(obj["source"])
		if err != nil {
			return nil, fmt.Errorf("[%d].source: %w", i, err)
		}
		dst, err := decodeString(obj["destination"])
		if err != nil {
			return nil, fmt.Errorf("[%d].destination: %w", i, err)
		}
		mt, err := decodeString(obj["mount_type"])
		if err != nil {
			return nil, fmt.Errorf("[%d].mount_type: %w", i, err)
		}
		opts, err := decodeStringSlice(obj["options"])
		if err != nil {
			return nil, fmt.Errorf("[%d].options: %w", i, err)
		}
		out[i] = esrMountEntryWire{
			Key:         k,
			Source:      src,
			Destination: dst,
			MountType:   mt,
			Options:     opts,
		}
	}
	return out, nil
}

func decodeEsrTemplate(raw json.RawMessage) (*esrTemplateWire, error) {
	if isJSONNull(raw) {
		return nil, nil
	}
	obj, err := decodeObject(raw,
		"image", "command", "args", "env", "mounts",
		"working_dir", "restart",
		"stop_grace_ms", "backoff_base_ms", "backoff_max_ms", "backoff_reset_ms",
	)
	if err != nil {
		return nil, err
	}
	img, err := decodeString(obj["image"])
	if err != nil {
		return nil, fmt.Errorf("image: %w", err)
	}
	cmd, err := decodeStringSlice(obj["command"])
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	args, err := decodeStringSlice(obj["args"])
	if err != nil {
		return nil, fmt.Errorf("args: %w", err)
	}
	env, err := decodeEsrKVSlice(obj["env"])
	if err != nil {
		return nil, fmt.Errorf("env: %w", err)
	}
	mounts, err := decodeEsrMountSlice(obj["mounts"])
	if err != nil {
		return nil, fmt.Errorf("mounts: %w", err)
	}
	wd, err := decodeString(obj["working_dir"])
	if err != nil {
		return nil, fmt.Errorf("working_dir: %w", err)
	}
	restart, err := decodeString(obj["restart"])
	if err != nil {
		return nil, fmt.Errorf("restart: %w", err)
	}
	sg, err := decodeOptNonNegInt64(obj["stop_grace_ms"])
	if err != nil {
		return nil, fmt.Errorf("stop_grace_ms: %w", err)
	}
	bb, err := decodeOptNonNegInt64(obj["backoff_base_ms"])
	if err != nil {
		return nil, fmt.Errorf("backoff_base_ms: %w", err)
	}
	bm, err := decodeOptNonNegInt64(obj["backoff_max_ms"])
	if err != nil {
		return nil, fmt.Errorf("backoff_max_ms: %w", err)
	}
	br, err := decodeOptNonNegInt64(obj["backoff_reset_ms"])
	if err != nil {
		return nil, fmt.Errorf("backoff_reset_ms: %w", err)
	}
	return &esrTemplateWire{
		Image:          img,
		Command:        cmd,
		Args:           args,
		Env:            env,
		Mounts:         mounts,
		WorkingDir:     wd,
		Restart:        restart,
		StopGraceMs:    sg,
		BackoffBaseMs:  bb,
		BackoffMaxMs:   bm,
		BackoffResetMs: br,
	}, nil
}

func decodeEsrRefSlice(raw json.RawMessage) ([]esrRefEntryWire, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([]esrRefEntryWire, len(rawElems))
	for i, r := range rawElems {
		obj, err := decodeObject(r, "key", "kind", "name")
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		k, err := decodeString(obj["key"])
		if err != nil {
			return nil, fmt.Errorf("[%d].key: %w", i, err)
		}
		kind, err := decodeString(obj["kind"])
		if err != nil {
			return nil, fmt.Errorf("[%d].kind: %w", i, err)
		}
		name, err := decodeString(obj["name"])
		if err != nil {
			return nil, fmt.Errorf("[%d].name: %w", i, err)
		}
		out[i] = esrRefEntryWire{Key: k, Kind: kind, Name: name}
	}
	return out, nil
}

func decodeEsrPaths(raw json.RawMessage) ([][]string, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([][]string, len(rawElems))
	for i, r := range rawElems {
		p, err := decodeStringSlice(r)
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out[i] = p
	}
	return out, nil
}

func decodeEsrAction(raw json.RawMessage) (esrActionWire, error) {
	obj, err := decodeObject(raw,
		"kind", "tenant", "group", "kind_name", "name", "expected_rev",
		"has_spec", "unit_owner", "unit_template", "unit_refs",
		"leaf_paths", "projection_error", "status_paths", "placement", "workload_status",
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
	tmpl, err := decodeEsrTemplate(obj["unit_template"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("unit_template: %w", err)
	}
	refs, err := decodeEsrRefSlice(obj["unit_refs"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("unit_refs: %w", err)
	}
	leafPaths, err := decodeEsrPaths(obj["leaf_paths"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("leaf_paths: %w", err)
	}
	projErr, err := decodeString(obj["projection_error"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("projection_error: %w", err)
	}
	if projErr != "" && projErr != "other" && !ownership.Code(projErr).IsValid() {
		return esrActionWire{}, fmt.Errorf("unknown projection_error %q", projErr)
	}
	statusPaths, err := decodeEsrPaths(obj["status_paths"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("status_paths: %w", err)
	}
	pl, err := decodeEsrPlacement(obj["placement"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("placement: %w", err)
	}
	ws, err := decodeEsrWorkloadStatus(obj["workload_status"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("workload_status: %w", err)
	}
	ops, err := decodeEsrStatusOpSlice(obj["status_ops"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("status_ops: %w", err)
	}
	inScope, err := decodeBool(obj["in_scope"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("in_scope: %w", err)
	}
	return esrActionWire{
		Kind:            kind,
		Tenant:          tenant,
		Group:           group,
		KindName:        kindName,
		Name:            name,
		ExpectedRev:     expRev,
		HasSpec:         hasSpec,
		UnitOwner:       owner,
		UnitTemplate:    tmpl,
		UnitRefs:        refs,
		LeafPaths:       leafPaths,
		ProjectionError: projErr,
		StatusPaths:     statusPaths,
		Placement:       pl,
		WorkloadStatus:  ws,
		StatusOps:       ops,
		InScope:         inScope,
	}, nil
}

func decodeEsrStep(raw json.RawMessage) (esrStep, error) {
	obj, err := decodeObject(raw, "op", "ok", "error_class", "disposition", "actions")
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
	errClass, err := decodeString(obj["error_class"])
	if err != nil {
		return esrStep{}, fmt.Errorf("error_class: %w", err)
	}
	if !slices.Contains(esrStepErrorClasses, errClass) {
		return esrStep{}, fmt.Errorf("unknown error_class %q", errClass)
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
	return esrStep{Op: op, OK: ok, ErrorClass: errClass, Disposition: disp, Actions: acts}, nil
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

func compareOptI64(prefix string, w, g *int64) string {
	if (w == nil) != (g == nil) {
		return fmt.Sprintf("%s presence: lean=%v go=%v", prefix, w != nil, g != nil)
	}
	if w != nil && *w != *g {
		return fmt.Sprintf("%s: lean=%d go=%d", prefix, *w, *g)
	}
	return ""
}

func compareEsrTemplate(prefix string, w, g *esrTemplateWire) string {
	if (w == nil) != (g == nil) {
		return fmt.Sprintf("%s presence: lean=%v go=%v", prefix, w != nil, g != nil)
	}
	if w == nil {
		return ""
	}
	switch {
	case w.Image != g.Image:
		return fmt.Sprintf("%s.image: lean=%q go=%q", prefix, w.Image, g.Image)
	case !slices.Equal(w.Command, g.Command):
		return fmt.Sprintf("%s.command: lean=%v go=%v", prefix, w.Command, g.Command)
	case !slices.Equal(w.Args, g.Args):
		return fmt.Sprintf("%s.args: lean=%v go=%v", prefix, w.Args, g.Args)
	case len(w.Env) != len(g.Env):
		return fmt.Sprintf("%s.env len: lean=%d go=%d", prefix, len(w.Env), len(g.Env))
	}
	for i := range w.Env {
		if w.Env[i].Key != g.Env[i].Key {
			return fmt.Sprintf("%s.env[%d].key: lean=%q go=%q", prefix, i, w.Env[i].Key, g.Env[i].Key)
		}
		if w.Env[i].Value != g.Env[i].Value {
			return fmt.Sprintf("%s.env[%d].value: lean=%q go=%q", prefix, i, w.Env[i].Value, g.Env[i].Value)
		}
	}
	if len(w.Mounts) != len(g.Mounts) {
		return fmt.Sprintf("%s.mounts len: lean=%d go=%d", prefix, len(w.Mounts), len(g.Mounts))
	}
	for i := range w.Mounts {
		wm, gm := w.Mounts[i], g.Mounts[i]
		switch {
		case wm.Key != gm.Key:
			return fmt.Sprintf("%s.mounts[%d].key: lean=%q go=%q", prefix, i, wm.Key, gm.Key)
		case wm.Source != gm.Source:
			return fmt.Sprintf("%s.mounts[%d].source: lean=%q go=%q", prefix, i, wm.Source, gm.Source)
		case wm.Destination != gm.Destination:
			return fmt.Sprintf("%s.mounts[%d].destination: lean=%q go=%q", prefix, i, wm.Destination, gm.Destination)
		case wm.MountType != gm.MountType:
			return fmt.Sprintf("%s.mounts[%d].mount_type: lean=%q go=%q", prefix, i, wm.MountType, gm.MountType)
		case !slices.Equal(wm.Options, gm.Options):
			return fmt.Sprintf("%s.mounts[%d].options: lean=%v go=%v", prefix, i, wm.Options, gm.Options)
		}
	}
	if w.WorkingDir != g.WorkingDir {
		return fmt.Sprintf("%s.working_dir: lean=%q go=%q", prefix, w.WorkingDir, g.WorkingDir)
	}
	if w.Restart != g.Restart {
		return fmt.Sprintf("%s.restart: lean=%q go=%q", prefix, w.Restart, g.Restart)
	}
	if diff := compareOptI64(prefix+".stop_grace_ms", w.StopGraceMs, g.StopGraceMs); diff != "" {
		return diff
	}
	if diff := compareOptI64(prefix+".backoff_base_ms", w.BackoffBaseMs, g.BackoffBaseMs); diff != "" {
		return diff
	}
	if diff := compareOptI64(prefix+".backoff_max_ms", w.BackoffMaxMs, g.BackoffMaxMs); diff != "" {
		return diff
	}
	return compareOptI64(prefix+".backoff_reset_ms", w.BackoffResetMs, g.BackoffResetMs)
}

func compareEsrRefs(prefix string, w, g []esrRefEntryWire) string {
	if len(w) != len(g) {
		return fmt.Sprintf("%s len: lean=%d go=%d", prefix, len(w), len(g))
	}
	for i := range w {
		if w[i].Key != g[i].Key {
			return fmt.Sprintf("%s[%d].key: lean=%q go=%q", prefix, i, w[i].Key, g[i].Key)
		}
		if w[i].Kind != g[i].Kind {
			return fmt.Sprintf("%s[%d].kind: lean=%q go=%q", prefix, i, w[i].Kind, g[i].Kind)
		}
		if w[i].Name != g[i].Name {
			return fmt.Sprintf("%s[%d].name: lean=%q go=%q", prefix, i, w[i].Name, g[i].Name)
		}
	}
	return ""
}

func compareEsrStatusOps(prefix string, want, got []esrStatusOpWire) string {
	if len(want) != len(got) {
		return fmt.Sprintf("%s len: lean=%d go=%d", prefix, len(want), len(got))
	}
	for i := range want {
		if want[i].OpKind != got[i].OpKind {
			return fmt.Sprintf("%s[%d].op_kind: lean=%q go=%q", prefix, i, want[i].OpKind, got[i].OpKind)
		}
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

func compareEsrPaths(prefix string, w, g [][]string) string {
	if len(w) != len(g) {
		return fmt.Sprintf("%s len: lean=%d (%v) go=%d (%v)", prefix, len(w), w, len(g), g)
	}
	for i := range w {
		if !slices.Equal(w[i], g[i]) {
			return fmt.Sprintf("%s[%d]: lean=%v go=%v", prefix, i, w[i], g[i])
		}
	}
	return ""
}

func compareEsrPathsSorted(prefix string, w, g [][]string) string {
	ws := cloneEsrPaths(w)
	gs := cloneEsrPaths(g)
	slices.SortFunc(ws, slices.Compare[[]string, string])
	slices.SortFunc(gs, slices.Compare[[]string, string])
	return compareEsrPaths(prefix, ws, gs)
}

func compareEsrAction(prefix string, w, g esrActionWire) string {
	return compareEsrActionMasked(prefix, w, g, esrActionFieldMask{})
}

func compareEsrActionMasked(prefix string, w, g esrActionWire, mask esrActionFieldMask) string {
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
	}
	applyMask := mask
	if w.Kind != "apply" && w.Kind != "prune" {
		applyMask = esrActionFieldMask{}
	}
	if !applyMask.inScope && w.InScope != g.InScope {
		return fmt.Sprintf("%s.in_scope: lean=%v go=%v", prefix, w.InScope, g.InScope)
	}
	if diff := compareEsrTemplate(prefix+".unit_template", w.UnitTemplate, g.UnitTemplate); diff != "" {
		return diff
	}
	if diff := compareEsrRefs(prefix+".unit_refs", w.UnitRefs, g.UnitRefs); diff != "" {
		return diff
	}
	if !applyMask.leafPaths {
		if diff := compareEsrPaths(prefix+".leaf_paths", w.LeafPaths, g.LeafPaths); diff != "" {
			return diff
		}
	}
	if !applyMask.projectionError && w.ProjectionError != g.ProjectionError {
		return fmt.Sprintf("%s.projection_error: lean=%q go=%q", prefix, w.ProjectionError, g.ProjectionError)
	}
	if w.Kind == "updateStatus" {
		if diff := compareEsrPathsSorted(prefix+".status_paths", w.StatusPaths, g.StatusPaths); diff != "" {
			return diff
		}
	} else {
		if diff := compareEsrPaths(prefix+".status_paths", w.StatusPaths, g.StatusPaths); diff != "" {
			return diff
		}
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
	return compareEsrStatusOps(prefix+".status_ops", w.StatusOps, g.StatusOps)
}

func compareEsrResult(want, got esrResult) string {
	return compareEsrResultMasked(want, got, nil)
}

func compareEsrResultForCase(tc esrCase, want, got esrResult) string {
	return compareEsrResultMasked(want, got, func(stepIdx int) esrActionFieldMask {
		return esrStepActionMask(tc.Ops[stepIdx])
	})
}

func compareEsrResultMasked(want, got esrResult, stepMask func(stepIdx int) esrActionFieldMask) string {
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
		case w.ErrorClass != g.ErrorClass:
			return fmt.Sprintf("step %d error_class: lean=%q go=%q", i, w.ErrorClass, g.ErrorClass)
		case w.Disposition != g.Disposition:
			return fmt.Sprintf("step %d disposition: lean=%q go=%q", i, w.Disposition, g.Disposition)
		case len(w.Actions) != len(g.Actions):
			return fmt.Sprintf("step %d actions len: lean=%d go=%d", i, len(w.Actions), len(g.Actions))
		}
		var mask esrActionFieldMask
		if stepMask != nil {
			mask = stepMask(i)
		}
		for j := range w.Actions {
			if diff := compareEsrActionMasked(fmt.Sprintf("step %d action %d", i, j), w.Actions[j], g.Actions[j], mask); diff != "" {
				return diff
			}
		}
	}
	return ""
}

func cloneEsrPaths(ps [][]string) [][]string {
	if ps == nil {
		return nil
	}
	out := make([][]string, len(ps))
	for i, p := range ps {
		out[i] = slices.Clone(p)
	}
	return out
}

func cloneEsrTemplate(t *esrTemplateWire) *esrTemplateWire {
	if t == nil {
		return nil
	}
	tc := *t
	tc.Command = slices.Clone(t.Command)
	tc.Args = slices.Clone(t.Args)
	tc.Env = slices.Clone(t.Env)
	if t.Mounts != nil {
		tc.Mounts = make([]esrMountEntryWire, len(t.Mounts))
		for i, m := range t.Mounts {
			mc := m
			mc.Options = slices.Clone(m.Options)
			tc.Mounts[i] = mc
		}
	}
	tc.StopGraceMs = cloneI64Ptr(t.StopGraceMs)
	tc.BackoffBaseMs = cloneI64Ptr(t.BackoffBaseMs)
	tc.BackoffMaxMs = cloneI64Ptr(t.BackoffMaxMs)
	tc.BackoffResetMs = cloneI64Ptr(t.BackoffResetMs)
	return &tc
}

func cloneEsrResult(r esrResult) esrResult {
	steps := make([]esrStep, len(r.Steps))
	for i, s := range r.Steps {
		acts := make([]esrActionWire, len(s.Actions))
		for j, a := range s.Actions {
			ac := a
			ac.UnitOwner = slices.Clone(a.UnitOwner)
			ac.UnitTemplate = cloneEsrTemplate(a.UnitTemplate)
			ac.UnitRefs = slices.Clone(a.UnitRefs)
			ac.LeafPaths = cloneEsrPaths(a.LeafPaths)
			ac.StatusPaths = cloneEsrPaths(a.StatusPaths)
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
		steps[i] = esrStep{
			Op:          s.Op,
			OK:          s.OK,
			ErrorClass:  s.ErrorClass,
			Disposition: s.Disposition,
			Actions:     acts,
		}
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
	cases, stats := generateEsrCasesWithStats(cfg.Seed, cfg.Cases)
	encoded, leanLines, leanResults := leanEsrResults(t, cases)

	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags drt -run '^TestEsrMatchesLeanModel$' ./core/drt/...", cfg.Seed, cfg.Cases)
	totalSteps := 0
	goResults := make([]esrResult, len(cases))
	for i, tc := range cases {
		goRes, err := runEsrCase(tc, esrHooks{})
		if err != nil {
			t.Fatalf("seed=%d id=%d go error: %v\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, err, encoded[i], leanLines[i], repro)
		}
		if diff := compareEsrResultForCase(tc, leanResults[i], goRes); diff != "" {
			t.Fatalf("seed=%d id=%d mismatch (%s)\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, diff, encoded[i], leanLines[i], repro)
		}
		goResults[i] = goRes
		totalSteps += len(goRes.Steps)
	}
	t.Logf("compared %d cases (%d steps compared, %d generated ops, %d whole-op excluded, seed=%d)",
		len(cases), totalSteps, stats.generatedOps, stats.excludedOps, cfg.Seed)
	for _, d := range esrKnownModelDivergences {
		cnt := stats.byDivergence[d.name]
		mode := "masked=" + strings.Join(d.maskedFields, ",")
		if d.wholeOp {
			mode = "whole-op"
		}
		t.Logf("divergence %-38s %-30s ops=%d/%d (%.2f%%)",
			d.name, mode, cnt, stats.generatedOps, 100*float64(cnt)/float64(max(stats.generatedOps, 1)))
	}
	t.Logf("normalization leaf_paths: sorted (no dedup) because Go ownership.ProjectDeclaration returns unordered map[string]Leaf (core/resource/ownership/project.go:65-66) and Lean desiredUnitLeafPaths emits input order (spec/Nayutar/Esr.lean:668-675)")
	t.Logf("normalization updateStatus.status_paths: sorted multiset (no dedup) because Lean Action.toRequest (spec/Nayutar/Esr.lean:543-552) orders counters before conditions whereas Go EncodeWorkloadStatus+extractStatusRecordPaths (core/work/schemas.go:646-660,933; core/controller/reconciler.go:291-306) orders conditions before counters; patchStatus.status_paths compared as exact sequence")
	checkEsrTemplateCoverage(t, goResults, cfg.Seed)
}

func checkEsrTemplateCoverage(t *testing.T, goResults []esrResult, seed uint64) {
	t.Helper()
	var total int
	counts := map[string]int{
		"image":            0,
		"command":          0,
		"args":             0,
		"env":              0,
		"mounts":           0,
		"working_dir":      0,
		"restart":          0,
		"stop_grace_ms":    0,
		"backoff_base_ms":  0,
		"backoff_max_ms":   0,
		"backoff_reset_ms": 0,
		"refs":             0,
	}
	for _, res := range goResults {
		for _, s := range res.Steps {
			for _, a := range s.Actions {
				if a.UnitTemplate == nil {
					continue
				}
				total++
				tm := a.UnitTemplate
				if tm.Image != "" {
					counts["image"]++
				}
				if len(tm.Command) > 0 {
					counts["command"]++
				}
				if len(tm.Args) > 0 {
					counts["args"]++
				}
				if len(tm.Env) > 0 {
					counts["env"]++
				}
				if len(tm.Mounts) > 0 {
					counts["mounts"]++
				}
				if tm.WorkingDir != "" {
					counts["working_dir"]++
				}
				if tm.Restart != "" {
					counts["restart"]++
				}
				if tm.StopGraceMs != nil {
					counts["stop_grace_ms"]++
				}
				if tm.BackoffBaseMs != nil {
					counts["backoff_base_ms"]++
				}
				if tm.BackoffMaxMs != nil {
					counts["backoff_max_ms"]++
				}
				if tm.BackoffResetMs != nil {
					counts["backoff_reset_ms"]++
				}
				if len(a.UnitRefs) > 0 {
					counts["refs"]++
				}
			}
		}
	}
	order := []string{
		"image", "command", "args", "env", "mounts", "working_dir", "restart",
		"stop_grace_ms", "backoff_base_ms", "backoff_max_ms", "backoff_reset_ms", "refs",
	}
	parts := make([]string, 0, len(order))
	for _, k := range order {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	t.Logf("template coverage (compared Go unit_template actions=%d): %s", total, strings.Join(parts, " "))
	for _, k := range order {
		if counts[k] == 0 {
			t.Errorf("compared Go unit_template actions had 0 non-empty values for %q (seed=%d, cases=%d)", k, seed, len(goResults))
		}
	}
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
					seen["wl/error/"+s.ErrorClass]++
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
					if a.UnitTemplate != nil {
						if a.UnitTemplate.Image != "" {
							seen["wl/template/image"]++
						}
						if len(a.UnitTemplate.Command) > 0 {
							seen["wl/template/command"]++
						}
						if len(a.UnitTemplate.Args) > 0 {
							seen["wl/template/args"]++
						}
						if len(a.UnitTemplate.Env) > 0 {
							seen["wl/template/env"]++
						}
						if len(a.UnitTemplate.Mounts) > 0 {
							seen["wl/template/mounts"]++
						}
						if a.UnitTemplate.WorkingDir != "" {
							seen["wl/template/working_dir"]++
						}
						if a.UnitTemplate.Restart != "" {
							seen["wl/template/restart"]++
						}
						if a.UnitTemplate.StopGraceMs != nil {
							seen["wl/template/stop_grace_ms"]++
						}
						if a.UnitTemplate.BackoffBaseMs != nil {
							seen["wl/template/backoff_base_ms"]++
						}
						if a.UnitTemplate.BackoffMaxMs != nil {
							seen["wl/template/backoff_max_ms"]++
						}
						if a.UnitTemplate.BackoffResetMs != nil {
							seen["wl/template/backoff_reset_ms"]++
						}
					}
					if len(a.UnitRefs) > 0 {
						seen["wl/refs/nonempty"]++
					}
					if len(a.LeafPaths) > 0 && !esrStepActionMask(op).leafPaths {
						seen["wl/leaf_paths/nonempty"]++
					}
					if len(a.StatusPaths) > 0 {
						seen["wl/status_paths/nonempty"]++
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
					} else {
						seen["wl/in_scope=false"]++
					}
				}
			case "reconcile_placement":
				if !s.OK {
					seen["pl/error"]++
					seen["pl/error/"+s.ErrorClass]++
				} else if len(s.Actions) == 0 {
					seen["pl/noop"]++
				}
				for _, a := range s.Actions {
					seen["pl/action/"+a.Kind]++
					if len(a.LeafPaths) > 0 {
						seen["pl/leaf_paths/nonempty"]++
					}
					if len(a.StatusPaths) > 0 {
						seen["pl/status_paths/nonempty"]++
					}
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
		"wl/error/invalid_tenant",
		"wl/error/invalid_name",
		"wl/noop",
		"wl/action/apply",
		"wl/action/prune",
		"wl/action/delete",
		"wl/action/updateStatus",
		"wl/create",
		"wl/update",
		"wl/template/image",
		"wl/template/command",
		"wl/template/args",
		"wl/template/env",
		"wl/template/mounts",
		"wl/template/working_dir",
		"wl/template/restart",
		"wl/template/stop_grace_ms",
		"wl/template/backoff_base_ms",
		"wl/template/backoff_max_ms",
		"wl/template/backoff_reset_ms",
		"wl/refs/nonempty",
		"wl/leaf_paths/nonempty",
		"wl/status_paths/nonempty",
		"wl/status/ready=true",
		"wl/status/ready=false",
		"wl/in_scope",
		"wl/in_scope=false",
		"pl/error",
		"pl/error/invalid_tenant",
		"pl/error/invalid_name",
		"pl/noop",
		"pl/action/apply",
		"pl/action/prune",
		"pl/action/patchStatus",
		"pl/leaf_paths/nonempty",
		"pl/status_paths/nonempty",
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
			assertDetects("step-error_class", orig, func(r *esrResult) {
				if r.Steps[si].ErrorClass == "invalid_name" {
					r.Steps[si].ErrorClass = "invalid_tenant"
				} else {
					r.Steps[si].ErrorClass = "invalid_name"
				}
			})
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
				assertDetects("act-projection_error", orig, func(r *esrResult) {
					if r.Steps[si].Actions[ai].ProjectionError == "" {
						r.Steps[si].Actions[ai].ProjectionError = "K101"
					} else {
						r.Steps[si].Actions[ai].ProjectionError = ""
					}
				})
				assertDetects("act-in_scope", orig, func(r *esrResult) { r.Steps[si].Actions[ai].InScope = !r.Steps[si].Actions[ai].InScope })
				if a.UnitTemplate != nil {
					assertDetects("act-tmpl-nil", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitTemplate = nil })
					assertDetects("act-tmpl-image", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitTemplate.Image += ":mut" })
					assertDetects("act-tmpl-command", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].UnitTemplate.Command = append(r.Steps[si].Actions[ai].UnitTemplate.Command, "--mut")
					})
					assertDetects("act-tmpl-args", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].UnitTemplate.Args = append(r.Steps[si].Actions[ai].UnitTemplate.Args, "--mut")
					})
					if len(a.UnitTemplate.Env) > 0 {
						assertDetects("act-tmpl-env-len", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Env = r.Steps[si].Actions[ai].UnitTemplate.Env[:len(r.Steps[si].Actions[ai].UnitTemplate.Env)-1]
						})
						assertDetects("act-tmpl-env-key", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Env[0].Key += "x"
						})
						assertDetects("act-tmpl-env-val", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Env[0].Value += "x"
						})
					}
					assertDetects("act-tmpl-mounts-len", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].UnitTemplate.Mounts = append(r.Steps[si].Actions[ai].UnitTemplate.Mounts, esrMountEntryWire{
							Key: "mut", Source: "/src", Destination: "/dst", Options: []string{},
						})
					})
					assertDetects("act-tmpl-working_dir", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].UnitTemplate.WorkingDir += "/mut"
					})
					assertDetects("act-tmpl-restart", orig, func(r *esrResult) {
						if r.Steps[si].Actions[ai].UnitTemplate.Restart == "always" {
							r.Steps[si].Actions[ai].UnitTemplate.Restart = "never"
						} else {
							r.Steps[si].Actions[ai].UnitTemplate.Restart = "always"
						}
					})
					assertDetects("act-tmpl-stop_grace_ms", orig, func(r *esrResult) {
						if r.Steps[si].Actions[ai].UnitTemplate.StopGraceMs == nil {
							r.Steps[si].Actions[ai].UnitTemplate.StopGraceMs = i64ptr(1)
						} else {
							*r.Steps[si].Actions[ai].UnitTemplate.StopGraceMs++
						}
					})
					assertDetects("act-tmpl-backoff_base_ms", orig, func(r *esrResult) {
						if r.Steps[si].Actions[ai].UnitTemplate.BackoffBaseMs == nil {
							r.Steps[si].Actions[ai].UnitTemplate.BackoffBaseMs = i64ptr(1)
						} else {
							*r.Steps[si].Actions[ai].UnitTemplate.BackoffBaseMs++
						}
					})
					assertDetects("act-tmpl-backoff_max_ms", orig, func(r *esrResult) {
						if r.Steps[si].Actions[ai].UnitTemplate.BackoffMaxMs == nil {
							r.Steps[si].Actions[ai].UnitTemplate.BackoffMaxMs = i64ptr(1)
						} else {
							*r.Steps[si].Actions[ai].UnitTemplate.BackoffMaxMs++
						}
					})
					assertDetects("act-tmpl-backoff_reset_ms", orig, func(r *esrResult) {
						if r.Steps[si].Actions[ai].UnitTemplate.BackoffResetMs == nil {
							r.Steps[si].Actions[ai].UnitTemplate.BackoffResetMs = i64ptr(1)
						} else {
							*r.Steps[si].Actions[ai].UnitTemplate.BackoffResetMs++
						}
					})
				}
				if len(a.UnitRefs) > 0 {
					assertDetects("act-refs-len", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].UnitRefs = r.Steps[si].Actions[ai].UnitRefs[:len(r.Steps[si].Actions[ai].UnitRefs)-1]
					})
					assertDetects("act-refs-key", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].UnitRefs[0].Key += "x"
					})
					assertDetects("act-refs-kind", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].UnitRefs[0].Kind += "x"
					})
					assertDetects("act-refs-name", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].UnitRefs[0].Name += "x"
					})
				}
				if len(a.LeafPaths) > 0 {
					assertDetects("act-leaf_paths-len", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].LeafPaths = r.Steps[si].Actions[ai].LeafPaths[:len(r.Steps[si].Actions[ai].LeafPaths)-1]
					})
					assertDetects("act-leaf_paths-seg", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].LeafPaths[0][len(r.Steps[si].Actions[ai].LeafPaths[0])-1] += "x"
					})
				}
				if len(a.StatusPaths) > 0 {
					assertDetects("act-status_paths-len", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].StatusPaths = r.Steps[si].Actions[ai].StatusPaths[:len(r.Steps[si].Actions[ai].StatusPaths)-1]
					})
					assertDetects("act-status_paths-seg", orig, func(r *esrResult) {
						r.Steps[si].Actions[ai].StatusPaths[0][len(r.Steps[si].Actions[ai].StatusPaths[0])-1] += "x"
					})
					if a.Kind == "patchStatus" && len(a.StatusPaths) >= 2 && !slices.Equal(a.StatusPaths[0], a.StatusPaths[1]) {
						assertDetects("act-status_paths-order", orig, func(r *esrResult) {
							p := r.Steps[si].Actions[ai].StatusPaths
							p[0], p[1] = p[1], p[0]
						})
					}
				}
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
					assertDetects("act-status-op-kind", orig, func(r *esrResult) {
						if r.Steps[si].Actions[ai].StatusOps[0].OpKind == "set" {
							r.Steps[si].Actions[ai].StatusOps[0].OpKind = "test"
						} else {
							r.Steps[si].Actions[ai].StatusOps[0].OpKind = "set"
						}
					})
					assertDetects("act-status-op-reason", orig, func(r *esrResult) { r.Steps[si].Actions[ai].StatusOps[0].Reason += "x" })
				}
			}
		}
	}

	// Also exercise deep subfield mutations on a fully populated template (mounts + non-nil timers)
	// so every compareEsrTemplate branch is deterministically verified.
	fullTmplResult := esrResult{
		ID: 999,
		Steps: []esrStep{{
			Op: "reconcile_workload", OK: true, ErrorClass: "", Disposition: "",
			Actions: []esrActionWire{{
				Kind: "apply", Tenant: "acme", Group: work.GroupWork, KindName: work.KindUnit, Name: "web-0",
				ExpectedRev: 0, HasSpec: true, UnitOwner: []string{work.QualifiedWorkload, "web"},
				UnitTemplate: &esrTemplateWire{
					Image:          "registry.local/app:v1",
					Command:        []string{"/bin/app"},
					Args:           []string{"--port=8080"},
					Env:            []esrKVWire{{Key: "ENV", Value: "prod"}},
					Mounts:         []esrMountEntryWire{{Key: "data", Source: "/host/data", Destination: "/data", MountType: "bind", Options: []string{"ro"}}},
					WorkingDir:     "/app",
					Restart:        "always",
					StopGraceMs:    i64ptr(5000),
					BackoffBaseMs:  i64ptr(500),
					BackoffMaxMs:   i64ptr(60000),
					BackoffResetMs: i64ptr(30000),
				},
				UnitRefs:    []esrRefEntryWire{{Key: "cfg", Kind: "configmap", Name: "app-cfg"}},
				LeafPaths:   [][]string{{"spec", "owner"}, {"spec", "template", "image"}},
				StatusPaths: [][]string{},
				StatusOps:   []esrStatusOpWire{},
				InScope:     true,
			}},
		}},
	}
	assertDetects("full-tmpl-mount-key", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Mounts[0].Key += "x" })
	assertDetects("full-tmpl-mount-src", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Mounts[0].Source += "x" })
	assertDetects("full-tmpl-mount-dst", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Mounts[0].Destination += "x" })
	assertDetects("full-tmpl-mount-type", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Mounts[0].MountType += "x" })
	assertDetects("full-tmpl-mount-opts", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Mounts[0].Options[0] = "rw" })
	assertDetects("full-tmpl-stop_grace_ms-val", fullTmplResult, func(r *esrResult) { *r.Steps[0].Actions[0].UnitTemplate.StopGraceMs++ })
	assertDetects("full-tmpl-stop_grace_ms-nil", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.StopGraceMs = nil })
	assertDetects("full-tmpl-backoff_base_ms-val", fullTmplResult, func(r *esrResult) { *r.Steps[0].Actions[0].UnitTemplate.BackoffBaseMs++ })
	assertDetects("full-tmpl-backoff_max_ms-val", fullTmplResult, func(r *esrResult) { *r.Steps[0].Actions[0].UnitTemplate.BackoffMaxMs++ })
	assertDetects("full-tmpl-backoff_reset_ms-val", fullTmplResult, func(r *esrResult) { *r.Steps[0].Actions[0].UnitTemplate.BackoffResetMs++ })

	for _, kind := range []string{
		"id+1", "drop-last-step", "step-op", "step-ok", "step-error_class", "step-disposition", "drop-action",
		"act-kind", "act-tenant", "act-group", "act-kind_name", "act-name", "act-expected_rev",
		"act-has_spec", "act-unit_owner", "act-projection_error", "act-in_scope",
		"act-tmpl-nil", "act-tmpl-image", "act-tmpl-command", "act-tmpl-args",
		"act-tmpl-env-len", "act-tmpl-env-key", "act-tmpl-env-val",
		"act-tmpl-mounts-len", "act-tmpl-working_dir", "act-tmpl-restart",
		"act-tmpl-stop_grace_ms", "act-tmpl-backoff_base_ms", "act-tmpl-backoff_max_ms", "act-tmpl-backoff_reset_ms",
		"act-refs-len", "act-refs-key", "act-refs-kind", "act-refs-name",
		"act-leaf_paths-len", "act-leaf_paths-seg",
		"act-status_paths-len", "act-status_paths-seg", "act-status_paths-order",
		"full-tmpl-mount-key", "full-tmpl-mount-src", "full-tmpl-mount-dst", "full-tmpl-mount-type", "full-tmpl-mount-opts",
		"full-tmpl-stop_grace_ms-val", "full-tmpl-stop_grace_ms-nil",
		"full-tmpl-backoff_base_ms-val", "full-tmpl-backoff_max_ms-val", "full-tmpl-backoff_reset_ms-val",
		"act-placement-nil", "act-placement-node", "act-placement-epoch",
		"act-ws-nil", "act-ws-gen", "act-ws-desired", "act-ws-current", "act-ws-ready",
		"act-ws-cond-name", "act-ws-cond-state", "act-ws-cond-reason",
		"act-status-op-len", "act-status-op-kind", "act-status-op-reason",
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
		{"unknown op", `{"id":0,"steps":[{"op":"bogus","ok":true,"error_class":"","disposition":"","actions":[]}]}`},
		{"unknown error_class", `{"id":0,"steps":[{"op":"reconcile_workload","ok":false,"error_class":"bogus","disposition":"","actions":[]}]}`},
		{"missing error_class", `{"id":0,"steps":[{"op":"in_scope","ok":true,"disposition":"","actions":[]}]}`},
		{"unknown disposition", `{"id":0,"steps":[{"op":"decide_retry","ok":true,"error_class":"","disposition":"bogus","actions":[]}]}`},
		{"null actions", `{"id":0,"steps":[{"op":"in_scope","ok":true,"error_class":"","disposition":"","actions":null}]}`},
		{"unknown action kind", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"explode","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":0,"has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"negative expected_rev", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":-1,"has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"extra action field", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true,"extra":1}]}]}`},
		{"null unit_refs", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":null,"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"null leaf_paths", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":null,"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"unknown projection_error", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"BOGUS","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"unknown status_op op_kind", `{"id":0,"steps":[{"op":"reconcile_placement","ok":true,"error_class":"","disposition":"","actions":[{"kind":"patchStatus","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[["status","condition","Scheduled"]],"placement":null,"workload_status":null,"status_ops":[{"op_kind":"bogus","name":"Scheduled","state":"true","reason":"Placed"}],"in_scope":true}]}]}`},
		{"null status_paths", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":null,"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"negative stop_grace_ms", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"apply","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":0,"has_spec":true,"unit_owner":["work.nayutar/workload","web"],"unit_template":{"image":"app:v1","command":[],"args":[],"env":[],"mounts":[],"working_dir":"","restart":"","stop_grace_ms":-1,"backoff_base_ms":null,"backoff_max_ms":null,"backoff_reset_ms":null},"unit_refs":[],"leaf_paths":[["spec","owner"]],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
	}
	for _, tc := range invalidLines {
		if _, err := decodeEsrResult([]byte(tc.line)); err == nil {
			t.Errorf("decodeEsrResult accepted %s: %s", tc.name, tc.line)
		}
	}

	validLine := `{"id":7,"steps":[{"op":"reconcile_placement","ok":true,"error_class":"","disposition":"","actions":[{"kind":"apply","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":4,"has_spec":true,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":[["spec","placement","epoch"],["spec","placement","node"]],"projection_error":"","status_paths":[],"placement":{"node":"node-a","epoch":2},"workload_status":null,"status_ops":[],"in_scope":true}]}]}`
	got, err := decodeEsrResult([]byte(validLine))
	if err != nil {
		t.Fatalf("decodeEsrResult(valid): %v", err)
	}
	want := esrResult{
		ID: 7,
		Steps: []esrStep{{
			Op: "reconcile_placement", OK: true, ErrorClass: "", Disposition: "",
			Actions: []esrActionWire{{
				Kind: "apply", Tenant: "acme", Group: "work.nayutar", KindName: "unit", Name: "web-0",
				ExpectedRev: 4, HasSpec: true, UnitOwner: []string{}, UnitTemplate: nil,
				UnitRefs:    []esrRefEntryWire{},
				LeafPaths:   [][]string{{"spec", "placement", "epoch"}, {"spec", "placement", "node"}},
				StatusPaths: [][]string{},
				Placement:   &esrPlacementWire{Node: "node-a", Epoch: 2},
				StatusOps:   []esrStatusOpWire{}, InScope: true,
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
		{"workload misclassifies invalid_name error as invalid_tenant", esrHooks{wlCorruptErrorClass: true}},
		{"workload corrupts desired unit template image", esrHooks{wlCorruptTemplateImage: true}},
		{"workload drops desired unit template command", esrHooks{wlDropTemplateCommand: true}},
		{"workload drops desired unit template args", esrHooks{wlDropTemplateArgs: true}},
		{"workload drops desired unit template env", esrHooks{wlDropTemplateEnv: true}},
		{"workload drops desired unit template mounts", esrHooks{wlDropTemplateMounts: true}},
		{"workload corrupts desired unit template mount destination", esrHooks{wlCorruptTemplateMountDest: true}},
		{"workload drops desired unit template workingDir", esrHooks{wlDropTemplateWorkingDir: true}},
		{"workload drops desired unit template restart", esrHooks{wlDropTemplateRestart: true}},
		{"workload drops desired unit template stopGraceMs", esrHooks{wlDropTemplateStopGrace: true}},
		{"workload drops desired unit template backoffBaseMs", esrHooks{wlDropTemplateBackoffBase: true}},
		{"workload drops desired unit template backoffMaxMs", esrHooks{wlDropTemplateBackoffMax: true}},
		{"workload drops desired unit template backoffResetMs", esrHooks{wlDropTemplateBackoffReset: true}},
		{"workload drops desired unit refs", esrHooks{wlDropUnitRefs: true}},
		{"workload drops a desired unit leaf path", esrHooks{wlDropLeafPath: true}},
		{"workload drops a workload status path", esrHooks{wlDropStatusPath: true}},
		{"placement picks lexicographically largest node", esrHooks{plPickMaxLexNode: true}},
		{"placement keeps epoch 1 on reassignment", esrHooks{plKeepEpochOneOnReassign: true}},
		{"placement evicts NotReady node before Evictable permit", esrHooks{plEvictNotReadyNonEvictable: true}},
		{"placement drops Unschedulable status patch", esrHooks{plDropUnschedulableStatus: true}},
		{"placement skips Prune when no replacement node exists", esrHooks{plSkipPruneWhenNoReplacement: true}},
		{"placement misclassifies invalid_name error as invalid_tenant", esrHooks{plCorruptErrorClass: true}},
		{"placement drops a placement leaf path", esrHooks{plDropLeafPath: true}},
		{"placement drops a placement status path", esrHooks{plDropStatusPath: true}},
		{"InScope allows write on read-only /sys/nodes/", esrHooks{inScopeAllowSysWrite: true}},
		{"InScope allows non-primary read without RefProof", esrHooks{inScopeIgnoreMissingRefProof: true}},
		{"InScope ignores status prefix restriction", esrHooks{inScopeAllowWrongStatusPrefix: true}},
		{"ScopesDisjoint allows two controllers both holding Delete", esrHooks{disjointAllowDoubleDelete: true}},
		{"DecideRetry retries K201 ownership conflict", esrHooks{retryOwnershipConflict: true}},
	}
}

func TestEsrKnownModelDivergencesReproduce(t *testing.T) {
	cases := make([]esrCase, len(esrKnownModelDivergences))
	for i, d := range esrKnownModelDivergences {
		if d.wholeOp && len(d.maskedFields) > 0 {
			t.Fatalf("divergence %q sets both wholeOp and maskedFields", d.name)
		}
		if !d.wholeOp && len(d.maskedFields) == 0 {
			t.Fatalf("divergence %q has wholeOp=false but empty maskedFields", d.name)
		}
		op := d.reproOp()
		matched, ok := esrMatchKnownDivergence(op)
		if !ok || matched.name != d.name {
			t.Fatalf("divergence %q reproOp matched (%q, %v), want (%q, true)", d.name, matched.name, ok, d.name)
		}
		cases[i] = esrCase{ID: i, Ops: []esrOp{op}}
	}
	_, leanLines, leanResults := leanEsrResults(t, cases)
	for i, d := range esrKnownModelDivergences {
		goRes, err := runEsrCase(cases[i], esrHooks{})
		if err != nil {
			t.Fatalf("divergence %q go error: %v", d.name, err)
		}
		rawDiff := compareEsrResult(leanResults[i], goRes)
		if rawDiff == "" {
			t.Fatalf("divergence %q (%s) no longer reproduces against Lean; remove it from esrKnownModelDivergences\nlean: %s",
				d.name, d.modelLines, leanLines[i])
		}
		if d.wholeOp {
			t.Logf("confirmed whole-op divergence %q (%s): %s", d.name, d.modelLines, rawDiff)
			continue
		}
		fullMask := esrActionMaskFromFields(d.maskedFields)
		if maskedDiff := compareEsrResultMasked(leanResults[i], goRes, func(int) esrActionFieldMask { return fullMask }); maskedDiff != "" {
			t.Fatalf("divergence %q (%s) has unmasked mismatch under mask %v: %s\nlean: %s",
				d.name, d.modelLines, d.maskedFields, maskedDiff, leanLines[i])
		}
		for _, f := range d.maskedFields {
			reduced := make([]string, 0, len(d.maskedFields)-1)
			for _, other := range d.maskedFields {
				if other != f {
					reduced = append(reduced, other)
				}
			}
			redMask := esrActionMaskFromFields(reduced)
			fieldDiff := compareEsrResultMasked(leanResults[i], goRes, func(int) esrActionFieldMask { return redMask })
			if fieldDiff == "" {
				t.Fatalf("divergence %q (%s) masks field %q but it does not differ on reproOp; remove %q from maskedFields",
					d.name, d.modelLines, f, f)
			}
			t.Logf("confirmed masked field %q of %q (%s): %s", f, d.name, d.modelLines, fieldDiff)
		}
	}

	rng := rand.New(rand.NewPCG(42, 42))
	mustAllow := []struct {
		name string
		op   esrOp
	}{
		{"wl_stale_bad_unit_name", genWorkloadOp(rng, "wl_stale_bad_unit_name")},
		{"wl_long_name_bad_child_unit", genWorkloadOp(rng, "wl_long_name_bad_child_unit")},
		{"wl_stale_bad_foreign_unit", genWorkloadOp(rng, "wl_stale_bad_foreign_unit")},
		{"wl_prune_retired", genWorkloadOp(rng, "wl_prune_retired")},
		{"wl_converged_noop", genWorkloadOp(rng, "wl_converged_noop")},
		{"pl_invalid_name_underscore", genPlacementOp(rng, "pl_invalid_name_underscore")},
		{"pl_invalid_name_empty", genPlacementOp(rng, "pl_invalid_name_empty")},
		{"pl_invalid_name_too_long", genPlacementOp(rng, "pl_invalid_name_too_long")},
		{"scope_leaf_dollar_seg_outside_rule", genInScopeOp(rng, "scope_leaf_dollar_seg_outside_rule")},
		{"scope_ref_proof_bad_source_name_no_backref", genInScopeOp(rng, "scope_ref_proof_bad_source_name_no_backref")},
		{"scope_ref_proof_non_primary_source", genInScopeOp(rng, "scope_ref_proof_non_primary_source")},
	}
	for _, tc := range mustAllow {
		if d, excluded := esrMatchKnownDivergence(tc.op); excluded {
			t.Errorf("non-divergent case %q was over-matched by %q", tc.name, d.name)
		}
	}

	// Self-test that updateStatus status_paths genuinely differs in emitted sequence order
	// between Lean (spec/Nayutar/Esr.lean:543-552) and Go (core/work/schemas.go:646-660,933;
	// core/controller/reconciler.go:291-306) while matching as a sorted multiset.
	usCase := esrCase{ID: 0, Ops: []esrOp{genWorkloadOp(rand.New(rand.NewPCG(99, 99)), "wl_settled_status_update")}}
	_, _, usLean := leanEsrResults(t, []esrCase{usCase})
	usGo, err := runEsrCase(usCase, esrHooks{})
	if err != nil {
		t.Fatalf("updateStatus ordering self-test go error: %v", err)
	}
	var foundUpdateStatus bool
	for ai := range usLean[0].Steps[0].Actions {
		la := usLean[0].Steps[0].Actions[ai]
		ga := usGo.Steps[0].Actions[ai]
		if la.Kind != "updateStatus" {
			continue
		}
		foundUpdateStatus = true
		rawOrderDiff := compareEsrPaths("updateStatus.status_paths", la.StatusPaths, ga.StatusPaths)
		if rawOrderDiff == "" {
			t.Fatalf("updateStatus status_paths now matches in raw order; remove updateStatus sort normalization")
		}
		if sortedDiff := compareEsrPathsSorted("updateStatus.status_paths", la.StatusPaths, ga.StatusPaths); sortedDiff != "" {
			t.Fatalf("updateStatus status_paths differs beyond ordering: %s", sortedDiff)
		}
		t.Logf("confirmed updateStatus.status_paths order-only normalization (spec/Nayutar/Esr.lean:543-552 vs core/work/schemas.go:646-660,933): %s", rawOrderDiff)
	}
	if !foundUpdateStatus {
		t.Fatalf("updateStatus ordering self-test produced no updateStatus action")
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
				if compareEsrResultForCase(tc, leanResults[i], goRes) != "" {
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
			if err != nil || compareEsrResultForCase(tc, results[i], mutRes) != "" {
				caught = true
				break
			}
		}
		if !caught {
			t.Fatalf("broken hook %q produced zero divergence on Go corpus", v.name)
		}
	}
}
