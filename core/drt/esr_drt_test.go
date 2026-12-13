//go:build drt

package drt

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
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

type esrContainerEntryWire struct {
	Name       string              `json:"name"`
	Order      int64               `json:"order"`
	Image      string              `json:"image"`
	Command    []string            `json:"command"`
	Args       []string            `json:"args"`
	Env        []esrKVWire         `json:"env"`
	Mounts     []esrMountEntryWire `json:"mounts"`
	WorkingDir string              `json:"working_dir"`
}

type esrLeafWire struct {
	Path  []string `json:"path"`
	Value string   `json:"value"`
}

type esrTemplateWire struct {
	Containers     []esrContainerEntryWire `json:"containers"`
	RuntimeClass   string                  `json:"runtime_class"`
	Restart        string                  `json:"restart"`
	StopGraceMs    *int64                  `json:"stop_grace_ms"`
	BackoffBaseMs  *int64                  `json:"backoff_base_ms"`
	BackoffMaxMs   *int64                  `json:"backoff_max_ms"`
	BackoffResetMs *int64                  `json:"backoff_reset_ms"`
	Devices        []esrLeafWire           `json:"devices"`
	DeviceTopology []esrLeafWire           `json:"device_topology"`
}

func (t esrTemplateWire) MarshalJSON() ([]byte, error) {
	type alias esrTemplateWire
	a := alias(t)
	if a.Devices == nil {
		a.Devices = []esrLeafWire{}
	}
	if a.DeviceTopology == nil {
		a.DeviceTopology = []esrLeafWire{}
	}
	return json.Marshal(a)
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

type esrDeviceAllocWire struct {
	Key        string        `json:"key"`
	ForNode    string        `json:"for_node"`
	ForRequest []esrLeafWire `json:"for_request"`
	IDs        []string      `json:"ids"`
}

func (a esrDeviceAllocWire) MarshalJSON() ([]byte, error) {
	type alias esrDeviceAllocWire
	v := alias(a)
	if v.ForRequest == nil {
		v.ForRequest = []esrLeafWire{}
	}
	if v.IDs == nil {
		v.IDs = []string{}
	}
	return json.Marshal(v)
}

type esrPlacementWire struct {
	Node        string               `json:"node"`
	Epoch       int64                `json:"epoch"`
	Devices     []esrDeviceAllocWire `json:"devices"`
	ForTopology []esrLeafWire        `json:"for_topology"`
}

func (p esrPlacementWire) MarshalJSON() ([]byte, error) {
	type alias esrPlacementWire
	v := alias(p)
	if v.Devices == nil {
		v.Devices = []esrDeviceAllocWire{}
	}
	if v.ForTopology == nil {
		v.ForTopology = []esrLeafWire{}
	}
	return json.Marshal(v)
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
	UID        string                `json:"uid"`
	Generation int64                 `json:"generation"`
	Revision   int64                 `json:"revision"`
	Spec       esrWorkloadSpecWire   `json:"spec"`
	Status     esrWorkloadStatusWire `json:"status"`
	HasStatus  bool                  `json:"has_status"`
}

type esrUnitSpecWire struct {
	Owner     []string          `json:"owner"`
	OwnerUID  string            `json:"owner_uid"`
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
	UID        string            `json:"uid"`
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
	Cordoned  bool   `json:"cordoned"`
}

type esrWorkloadSnapWire struct {
	Tenant       string               `json:"tenant"`
	WorkloadName string               `json:"workload_name"`
	Workload     *esrWorkloadItemWire `json:"workload"`
	Units        []esrUnitItemWire    `json:"units"`
}

type esrPlacementSnapWire struct {
	Tenant string                 `json:"tenant"`
	Unit   esrUnitItemWire        `json:"unit"`
	Nodes  []esrNodeCandidateWire `json:"nodes"`
}

type esrDesiredWorkloadWire struct {
	Name       string              `json:"name"`
	UID        string              `json:"uid"`
	Generation int64               `json:"generation"`
	Spec       esrWorkloadSpecWire `json:"spec"`
}

type esrAbsentWorkloadRankWire struct {
	WorkloadName string            `json:"workload_name"`
	Units        []esrUnitItemWire `json:"units"`
}

type esrProjectedAbsentWorkloadMatchedWire struct {
	WorkloadName string            `json:"workload_name"`
	Units        []esrUnitItemWire `json:"units"`
}

type esrWorkloadRankWire struct {
	Tenant   string                 `json:"tenant"`
	Desired  esrDesiredWorkloadWire `json:"desired"`
	Workload esrWorkloadItemWire    `json:"workload"`
	Units    []esrUnitItemWire      `json:"units"`
}

type esrPlacementRankWire struct {
	Nodes []esrNodeCandidateWire `json:"nodes"`
	Units []esrUnitItemWire      `json:"units"`
}

type esrProjectedWorkloadMatchedWire struct {
	ExpectedTenant string                 `json:"expected_tenant"`
	StoreRev       int64                  `json:"store_rev"`
	Tenant         string                 `json:"tenant"`
	Desired        esrDesiredWorkloadWire `json:"desired"`
	Workload       esrWorkloadItemWire    `json:"workload"`
	Units          []esrUnitItemWire      `json:"units"`
}

type esrProjectedPlacementMatchedWire struct {
	WorkloadName string                 `json:"workload_name"`
	DesiredNodes []esrNodeCandidateWire `json:"desired_nodes"`
	StoreNodes   []esrNodeCandidateWire `json:"store_nodes"`
	Units        []esrUnitItemWire      `json:"units"`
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
	RefSourceKinds  []esrGroupKindWire         `json:"ref_source_kinds"`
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
	TestPaths    [][]string       `json:"test_paths,omitempty"`
	RefProof     *esrRefProofWire `json:"ref_proof"`
	IdentityHash string           `json:"identity_hash"`
}

type esrOp struct {
	Op                string
	WorkloadSnap      *esrWorkloadSnapWire
	PlaceSnap         *esrPlacementSnapWire
	Scope             *esrScopeWire
	Request           *esrRequestWire
	ScopeA            *esrScopeWire
	ScopeB            *esrScopeWire
	ErrorClass        string
	WorkloadRank      *esrWorkloadRankWire
	PlaceRank         *esrPlacementRankWire
	ProjWlMatch       *esrProjectedWorkloadMatchedWire
	ProjPlMatch       *esrProjectedPlacementMatchedWire
	AbsentWlRank      *esrAbsentWorkloadRankWire
	ProjAbsentWlMatch *esrProjectedAbsentWorkloadMatchedWire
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
	case "workload_rank":
		w := *o.WorkloadRank
		return json.Marshal(struct {
			Op       string                 `json:"op"`
			Tenant   string                 `json:"tenant"`
			Desired  esrDesiredWorkloadWire `json:"desired"`
			Workload esrWorkloadItemWire    `json:"workload"`
			Units    []esrUnitItemWire      `json:"units"`
		}{o.Op, w.Tenant, w.Desired, w.Workload, w.Units})
	case "placement_rank":
		p := *o.PlaceRank
		return json.Marshal(struct {
			Op    string                 `json:"op"`
			Nodes []esrNodeCandidateWire `json:"nodes"`
			Units []esrUnitItemWire      `json:"units"`
		}{o.Op, p.Nodes, p.Units})
	case "projected_workload_matched":
		m := *o.ProjWlMatch
		return json.Marshal(struct {
			Op             string                 `json:"op"`
			ExpectedTenant string                 `json:"expected_tenant"`
			StoreRev       int64                  `json:"store_rev"`
			Tenant         string                 `json:"tenant"`
			Desired        esrDesiredWorkloadWire `json:"desired"`
			Workload       esrWorkloadItemWire    `json:"workload"`
			Units          []esrUnitItemWire      `json:"units"`
		}{o.Op, m.ExpectedTenant, m.StoreRev, m.Tenant, m.Desired, m.Workload, m.Units})
	case "projected_placement_matched":
		m := *o.ProjPlMatch
		return json.Marshal(struct {
			Op           string                 `json:"op"`
			WorkloadName string                 `json:"workload_name"`
			DesiredNodes []esrNodeCandidateWire `json:"desired_nodes"`
			StoreNodes   []esrNodeCandidateWire `json:"store_nodes"`
			Units        []esrUnitItemWire      `json:"units"`
		}{o.Op, m.WorkloadName, m.DesiredNodes, m.StoreNodes, m.Units})
	case "absent_workload_rank":
		m := *o.AbsentWlRank
		return json.Marshal(struct {
			Op           string            `json:"op"`
			WorkloadName string            `json:"workload_name"`
			Units        []esrUnitItemWire `json:"units"`
		}{o.Op, m.WorkloadName, m.Units})
	case "projected_absent_workload_matched":
		m := *o.ProjAbsentWlMatch
		return json.Marshal(struct {
			Op           string            `json:"op"`
			WorkloadName string            `json:"workload_name"`
			Units        []esrUnitItemWire `json:"units"`
		}{o.Op, m.WorkloadName, m.Units})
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
	ExpectedUID     string                 `json:"expected_uid"`
	HasSpec         bool                   `json:"has_spec"`
	UnitOwner       []string               `json:"unit_owner"`
	UnitOwnerUID    string                 `json:"unit_owner_uid"`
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
	Op                     string
	OK                     bool
	ErrorClass             string
	Disposition            string
	Actions                []esrActionWire
	WorkloadSpecRank       int
	WorkloadStatusBad      int
	WorkloadRank           int
	PlacementSpecRank      int
	PlacementSpecMeasure   int
	PlacementStatusRank    int
	PlacementRank          int
	AbsentWorkloadSpecRank int
	WellFormed             bool
}

func (s esrStep) MarshalJSON() ([]byte, error) {
	switch s.Op {
	case "workload_rank":
		return json.Marshal(struct {
			Op                string `json:"op"`
			OK                bool   `json:"ok"`
			WorkloadSpecRank  int    `json:"workload_spec_rank"`
			WorkloadStatusBad int    `json:"workload_status_bad"`
			WorkloadRank      int    `json:"workload_rank"`
		}{s.Op, s.OK, s.WorkloadSpecRank, s.WorkloadStatusBad, s.WorkloadRank})
	case "placement_rank":
		return json.Marshal(struct {
			Op                   string `json:"op"`
			OK                   bool   `json:"ok"`
			PlacementSpecRank    int    `json:"placement_spec_rank"`
			PlacementSpecMeasure int    `json:"placement_spec_measure"`
			PlacementStatusRank  int    `json:"placement_status_rank"`
			PlacementRank        int    `json:"placement_rank"`
		}{s.Op, s.OK, s.PlacementSpecRank, s.PlacementSpecMeasure, s.PlacementStatusRank, s.PlacementRank})
	case "projected_workload_matched":
		return json.Marshal(struct {
			Op         string `json:"op"`
			OK         bool   `json:"ok"`
			WellFormed bool   `json:"well_formed"`
		}{s.Op, s.OK, s.WellFormed})
	case "projected_placement_matched":
		return json.Marshal(struct {
			Op string `json:"op"`
			OK bool   `json:"ok"`
		}{s.Op, s.OK})
	case "absent_workload_rank":
		return json.Marshal(struct {
			Op                     string `json:"op"`
			OK                     bool   `json:"ok"`
			AbsentWorkloadSpecRank int    `json:"absent_workload_spec_rank"`
		}{s.Op, s.OK, s.AbsentWorkloadSpecRank})
	case "projected_absent_workload_matched":
		return json.Marshal(struct {
			Op string `json:"op"`
			OK bool   `json:"ok"`
		}{s.Op, s.OK})
	default:
		acts := s.Actions
		if acts == nil {
			acts = []esrActionWire{}
		}
		return json.Marshal(struct {
			Op          string          `json:"op"`
			OK          bool            `json:"ok"`
			ErrorClass  string          `json:"error_class"`
			Disposition string          `json:"disposition"`
			Actions     []esrActionWire `json:"actions"`
		}{s.Op, s.OK, s.ErrorClass, s.Disposition, acts})
	}
}

type esrResult struct {
	ID    int       `json:"id"`
	Steps []esrStep `json:"steps"`
}

const (
	esrDefaultWlUID   = "11111111-1111-4111-8111-111111111111"
	esrStaleWlUID     = "00000000-0000-4000-8000-000000000001"
	esrDefaultUnitUID = "22222222-2222-4222-8222-222222222222"
)

var (
	esrOpNames = []string{
		"reconcile_workload",
		"reconcile_placement",
		"in_scope",
		"scopes_disjoint",
		"decide_retry",
		"workload_rank",
		"placement_rank",
		"projected_workload_matched",
		"projected_placement_matched",
		"absent_workload_rank",
		"projected_absent_workload_matched",
	}
	esrActionKinds      = []string{"apply", "applyExact", "prune", "delete", "deleteOrphan", "updateStatus", "patchStatus"}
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
	esrUnitPhases     = []string{"pending", "running", "succeeded", "failed", "stopped"}
	esrNodeStates     = []string{"pending", "ready", "not_ready"}
	esrTenants        = []string{"acme", "beta", "team-a"}
	esrImages         = []string{"registry.local/app:v1", "registry.local/app:v2", "registry.local/api:v3"}
	esrNodeNames      = []string{"node-a", "node-b", "node-c", "node-d"}
	esrContainerNames = []string{"main", "sidecar", "proxy", "metrics", "init-db"}
	esrRuntimeClasses = []string{"", "runc", "kata", "gvisor"}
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
	case "applyExact":
		return controller.VerbApplyExact, nil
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

func toWorkContainerSpec(c esrContainerEntryWire) work.ContainerSpec {
	var env map[string]string
	if len(c.Env) > 0 {
		env = make(map[string]string, len(c.Env))
		for _, kv := range c.Env {
			env[kv.Key] = kv.Value
		}
	}
	var mounts map[string]work.Mount
	if len(c.Mounts) > 0 {
		mounts = make(map[string]work.Mount, len(c.Mounts))
		for _, m := range c.Mounts {
			mounts[m.Key] = work.Mount{
				Source:      m.Source,
				Destination: m.Destination,
				Type:        m.MountType,
				Options:     slices.Clone(m.Options),
			}
		}
	}
	return work.ContainerSpec{
		Order:      c.Order,
		Image:      c.Image,
		Command:    slices.Clone(c.Command),
		Args:       slices.Clone(c.Args),
		Env:        env,
		Mounts:     mounts,
		WorkingDir: c.WorkingDir,
	}
}

func encodeOpaqueLeafValue(v lkal.Value) string {
	f, err := lkal.FromJSON([]byte(`{"$lkal":"0.1"}`))
	if err != nil {
		panic("esr drt: init lkal file: " + err.Error())
	}
	if err := f.Set("v", v); err != nil {
		panic("esr drt: set opaque leaf: " + err.Error())
	}
	raw, err := lkal.ToJSON(f, false)
	if err != nil {
		panic("esr drt: encode opaque leaf: " + err.Error())
	}
	val := jsontext.Value(raw)
	if err := val.Compact(); err != nil {
		panic("esr drt: compact opaque leaf: " + err.Error())
	}
	return string(val)
}

func decodeOpaqueLeafValue(s string) lkal.Value {
	f, err := lkal.FromJSON([]byte(s))
	if err != nil {
		panic("esr drt: decode opaque leaf json: " + err.Error())
	}
	v, err := f.Get("v")
	if err != nil {
		panic("esr drt: get opaque leaf v: " + err.Error())
	}
	return v
}

func flattenRecordToLeaves(rec lkal.Record) []esrLeafWire {
	var raw []esrLeafWire
	var walk func(prefix []string, r lkal.Record)
	walk = func(prefix []string, r lkal.Record) {
		for _, f := range r.Fields {
			next := append(slices.Clone(prefix), f.Key)
			if sub, ok := f.Value.(lkal.Record); ok {
				walk(next, sub)
				continue
			}
			raw = append(raw, esrLeafWire{Path: next, Value: encodeOpaqueLeafValue(f.Value)})
		}
	}
	walk(nil, rec)
	// Deduplicate last-wins by path and sort lexicographically by path segments.
	dedup := make([]esrLeafWire, 0, len(raw))
	for i := range raw {
		later := false
		for j := i + 1; j < len(raw); j++ {
			if slices.Equal(raw[i].Path, raw[j].Path) {
				later = true
				break
			}
		}
		if !later {
			dedup = append(dedup, raw[i])
		}
	}
	slices.SortFunc(dedup, func(a, b esrLeafWire) int {
		return slices.Compare(a.Path, b.Path)
	})
	return dedup
}

func setRecordPath(rec *lkal.Record, path []string, val lkal.Value) {
	if len(path) == 0 {
		return
	}
	key := path[0]
	if len(path) == 1 {
		for i := range rec.Fields {
			if rec.Fields[i].Key == key {
				rec.Fields[i].Value = val
				return
			}
		}
		rec.Fields = append(rec.Fields, lkal.Field{Key: key, Value: val})
		return
	}
	for i := range rec.Fields {
		if rec.Fields[i].Key == key {
			sub, ok := rec.Fields[i].Value.(lkal.Record)
			if !ok {
				sub = lkal.Record{}
			}
			setRecordPath(&sub, path[1:], val)
			rec.Fields[i].Value = sub
			return
		}
	}
	var sub lkal.Record
	setRecordPath(&sub, path[1:], val)
	rec.Fields = append(rec.Fields, lkal.Field{Key: key, Value: sub})
}

func unflattenLeavesToRecord(leaves []esrLeafWire) lkal.Record {
	var rec lkal.Record
	for _, lf := range leaves {
		setRecordPath(&rec, lf.Path, decodeOpaqueLeafValue(lf.Value))
	}
	return rec
}

func mustParseEsrLeaves(src string) []esrLeafWire {
	if strings.TrimSpace(src) == "" {
		return []esrLeafWire{}
	}
	f, err := lkal.Parse("esr_drt.lkal", []byte("@lkal \"0.1\"\n"+src))
	if err != nil {
		panic("esr drt: parse lkal record: " + err.Error())
	}
	return flattenRecordToLeaves(f.Data())
}

func toWorkTemplate(w esrTemplateWire) work.UnitTemplate {
	var containers map[string]work.ContainerSpec
	if len(w.Containers) > 0 {
		containers = make(map[string]work.ContainerSpec, len(w.Containers))
		for _, c := range w.Containers {
			containers[c.Name] = toWorkContainerSpec(c)
		}
	}
	return work.UnitTemplate{
		Containers:     containers,
		RuntimeClass:   w.RuntimeClass,
		Restart:        w.Restart,
		StopGraceMs:    w.StopGraceMs,
		BackoffBaseMs:  w.BackoffBaseMs,
		BackoffMaxMs:   w.BackoffMaxMs,
		BackoffResetMs: w.BackoffResetMs,
		Devices:        unflattenLeavesToRecord(w.Devices),
		DeviceTopology: unflattenLeavesToRecord(w.DeviceTopology),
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

func toWorkPlacement(w *esrPlacementWire) *work.Placement {
	if w == nil {
		return nil
	}
	var devs map[string]work.DeviceAllocation
	if len(w.Devices) > 0 {
		devs = make(map[string]work.DeviceAllocation, len(w.Devices))
		for _, d := range w.Devices {
			devs[d.Key] = work.DeviceAllocation{
				ForNode:    d.ForNode,
				ForRequest: unflattenLeavesToRecord(d.ForRequest),
				IDs:        slices.Clone(d.IDs),
			}
		}
	}
	return &work.Placement{
		Node:        w.Node,
		Epoch:       w.Epoch,
		Devices:     devs,
		ForTopology: unflattenLeavesToRecord(w.ForTopology),
	}
}

func fromWorkPlacement(p work.Placement) *esrPlacementWire {
	devs := make([]esrDeviceAllocWire, 0, len(p.Devices))
	for k, d := range p.Devices {
		ids := slices.Clone(d.IDs)
		if ids == nil {
			ids = []string{}
		}
		devs = append(devs, esrDeviceAllocWire{
			Key:        k,
			ForNode:    d.ForNode,
			ForRequest: flattenRecordToLeaves(d.ForRequest),
			IDs:        ids,
		})
	}
	slices.SortFunc(devs, func(a, b esrDeviceAllocWire) int {
		return strings.Compare(a.Key, b.Key)
	})
	return &esrPlacementWire{
		Node:        p.Node,
		Epoch:       p.Epoch,
		Devices:     devs,
		ForTopology: flattenRecordToLeaves(p.ForTopology),
	}
}

func toControllerUnitItem(w esrUnitItemWire) controller.UnitItem {
	pl := toWorkPlacement(w.Spec.Placement)
	spec := work.UnitSpecFromTemplate(
		lkal.Ref(slices.Clone(w.Spec.Owner)),
		toWorkTemplate(w.Spec.Template),
		toWorkRefs(w.Spec.Refs),
		pl,
	)
	spec.OwnerUID = w.Spec.OwnerUID
	return controller.UnitItem{
		Name:       w.Name,
		UID:        w.UID,
		Generation: w.Generation,
		Revision:   w.Revision,
		Spec:       spec,
		Status: work.UnitStatus{
			Phase:      work.Phase(w.Status.Phase),
			Conditions: toWorkConds(w.Status.Conditions),
		},
		HasStatus: w.HasStatus,
	}
}

func toControllerWorkloadItem(w esrWorkloadItemWire) controller.WorkloadItem {
	return controller.WorkloadItem{
		Name:       w.Name,
		UID:        w.UID,
		Generation: w.Generation,
		Revision:   w.Revision,
		Spec: work.WorkloadSpec{
			Replicas: w.Spec.Replicas,
			Template: toWorkTemplate(w.Spec.Template),
			Refs:     toWorkRefs(w.Spec.Refs),
		},
		Status: work.WorkloadStatus{
			ObservedGeneration: w.Status.ObservedGeneration,
			DesiredUnits:       w.Status.DesiredUnits,
			CurrentUnits:       w.Status.CurrentUnits,
			ReadyUnits:         w.Status.ReadyUnits,
			Conditions:         toWorkConds(w.Status.Conditions),
		},
		HasStatus: w.HasStatus,
	}
}

func toControllerDesiredWorkload(w esrDesiredWorkloadWire) controller.DesiredWorkload {
	return controller.DesiredWorkload{
		Name:       w.Name,
		UID:        w.UID,
		Generation: w.Generation,
		Spec: work.WorkloadSpec{
			Replicas: w.Spec.Replicas,
			Template: toWorkTemplate(w.Spec.Template),
			Refs:     toWorkRefs(w.Spec.Refs),
		},
	}
}

func toControllerUnitItems(ws []esrUnitItemWire) []controller.UnitItem {
	units := make([]controller.UnitItem, len(ws))
	for i, u := range ws {
		units[i] = toControllerUnitItem(u)
	}
	return units
}

func toControllerNodeCandidates(ws []esrNodeCandidateWire) ([]work.NodeCandidate, error) {
	nodes := make([]work.NodeCandidate, len(ws))
	for i, n := range ws {
		st, err := parseEsrNodeState(n.State)
		if err != nil {
			return nil, err
		}
		nodes[i] = work.NodeCandidate{Name: n.Name, State: st, Evictable: n.Evictable, Cordoned: n.Cordoned}
	}
	return nodes, nil
}

func toControllerWorkloadSnap(w esrWorkloadSnapWire) controller.WorkloadSnapshot {
	wlName := w.WorkloadName
	var wl *controller.WorkloadItem
	if w.Workload != nil {
		item := toControllerWorkloadItem(*w.Workload)
		wl = &item
		if wlName == "" {
			wlName = item.Name
		}
	}
	return controller.WorkloadSnapshot{
		Tenant:       w.Tenant,
		WorkloadName: wlName,
		Workload:     wl,
		Units:        toControllerUnitItems(w.Units),
	}
}

func toControllerPlacementSnap(w esrPlacementSnapWire) (controller.PlacementSnapshot, error) {
	nodes, err := toControllerNodeCandidates(w.Nodes)
	if err != nil {
		return controller.PlacementSnapshot{}, err
	}
	return controller.PlacementSnapshot{
		Tenant: w.Tenant,
		Unit:   toControllerUnitItem(w.Unit),
		Nodes:  nodes,
	}, nil
}

func toControllerScope(w esrScopeWire) (controller.ControllerScope, error) {
	return toControllerScopeWithMode(w, false, false)
}

func toControllerScopeWithMode(w esrScopeWire, firstWinsOwn, firstWinsStatus bool) (controller.ControllerScope, error) {
	switch w.Preset {
	case "workload":
		return controller.WorkloadControllerScope(w.Tenants...), nil
	case "placement":
		return controller.UnitPlacementControllerScope(w.Tenants...), nil
	case "node":
		return controller.NodeUnitStatusScope(w.Name, w.Tenants...), nil
	case "custom":
		sys := make([]controller.SysResource, len(w.ReadOnlySys))
		for i, s := range w.ReadOnlySys {
			sys[i] = controller.SysResource(s)
		}
		pks := make([]controller.GroupKind, len(w.PrimaryKinds))
		for i, gk := range w.PrimaryKinds {
			pks[i] = controller.GroupKind{Group: gk.Group, Kind: gk.Kind}
		}
		rsks := make([]controller.GroupKind, len(w.RefSourceKinds))
		for i, gk := range w.RefSourceKinds {
			rsks[i] = controller.GroupKind{Group: gk.Group, Kind: gk.Kind}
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
					rule = ownership.Rule{
						Match:  ownership.MatchRoot,
						Prefix: ownership.Path(slices.Clone(r.PrefixPath)),
						Perms:  perms,
					}
					err = rule.Validate()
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
			if _, exists := ownScopes[gk]; !firstWinsOwn || !exists {
				ownScopes[gk] = sc
			}
		}
		statusPfxs := make(map[controller.GroupKind][]ownership.Path, len(w.StatusPrefixes))
		for _, entry := range w.StatusPrefixes {
			gk := controller.GroupKind{Group: entry.Group, Kind: entry.Kind}
			pfxs := make([]ownership.Path, len(entry.Prefixes))
			for i, p := range entry.Prefixes {
				pfxs[i] = ownership.Path(slices.Clone(p))
			}
			if _, exists := statusPfxs[gk]; !firstWinsStatus || !exists {
				statusPfxs[gk] = pfxs
			}
		}
		return controller.ControllerScope{
			Name:            w.Name,
			Tenants:         slices.Clone(w.Tenants),
			ReadOnlySys:     sys,
			PrimaryKinds:    pks,
			RefSourceKinds:  rsks,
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
	var testPaths []ownership.Path
	if len(w.TestPaths) > 0 {
		testPaths = make([]ownership.Path, len(w.TestPaths))
		for i, p := range w.TestPaths {
			testPaths[i] = ownership.Path(slices.Clone(p))
		}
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
		TestPaths:    testPaths,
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

func fromWorkContainerSpec(name string, c work.ContainerSpec) esrContainerEntryWire {
	cmd := slices.Clone(c.Command)
	if cmd == nil {
		cmd = []string{}
	}
	args := slices.Clone(c.Args)
	if args == nil {
		args = []string{}
	}
	env := make([]esrKVWire, 0, len(c.Env))
	for k, v := range c.Env {
		env = append(env, esrKVWire{Key: k, Value: v})
	}
	slices.SortFunc(env, func(a, b esrKVWire) int {
		return strings.Compare(a.Key, b.Key)
	})
	mounts := make([]esrMountEntryWire, 0, len(c.Mounts))
	for k, m := range c.Mounts {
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
	return esrContainerEntryWire{
		Name:       name,
		Order:      c.Order,
		Image:      c.Image,
		Command:    cmd,
		Args:       args,
		Env:        env,
		Mounts:     mounts,
		WorkingDir: c.WorkingDir,
	}
}

func fromWorkTemplate(t work.UnitTemplate) esrTemplateWire {
	containers := make([]esrContainerEntryWire, 0, len(t.Containers))
	for name, c := range t.Containers {
		containers = append(containers, fromWorkContainerSpec(name, c))
	}
	slices.SortFunc(containers, func(a, b esrContainerEntryWire) int {
		return strings.Compare(a.Name, b.Name)
	})
	return esrTemplateWire{
		Containers:     containers,
		RuntimeClass:   t.RuntimeClass,
		Restart:        t.Restart,
		StopGraceMs:    cloneI64Ptr(t.StopGraceMs),
		BackoffBaseMs:  cloneI64Ptr(t.BackoffBaseMs),
		BackoffMaxMs:   cloneI64Ptr(t.BackoffMaxMs),
		BackoffResetMs: cloneI64Ptr(t.BackoffResetMs),
		Devices:        flattenRecordToLeaves(t.Devices),
		DeviceTopology: flattenRecordToLeaves(t.DeviceTopology),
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
		ExpectedUID:     act.ExpectedUID,
		HasSpec:         act.Spec != nil,
		UnitOwner:       []string{},
		UnitOwnerUID:    "",
		UnitRefs:        []esrRefEntryWire{},
		LeafPaths:       sortEsrPaths(leafPaths),
		ProjectionError: projErr,
		StatusPaths:     rawEsrPaths(req.StatusPaths),
		StatusOps:       []esrStatusOpWire{},
		InScope:         controller.InScope(scope, req) == nil,
	}
	if act.Spec != nil {
		if isPlacement {
			if act.Kind == controller.ActionApply || act.Kind == controller.ActionPrune || act.Kind == controller.ActionApplyExact {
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
						out.Placement = fromWorkPlacement(p)
					}
				}
			}
		} else {
			us, err := work.DecodeUnitSpec(*act.Spec)
			if err != nil {
				return esrActionWire{}, err
			}
			out.UnitOwner = slices.Clone([]string(us.Owner))
			out.UnitOwnerUID = us.OwnerUID
			tmpl := fromWorkTemplate(us.UnitTemplate())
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

func defaultEsrContainer(name string, order int64, img string) esrContainerEntryWire {
	return esrContainerEntryWire{
		Name:    name,
		Order:   order,
		Image:   img,
		Command: []string{},
		Args:    []string{},
		Env:     []esrKVWire{},
		Mounts:  []esrMountEntryWire{},
	}
}

func defaultEsrTemplate(img string) esrTemplateWire {
	return esrTemplateWire{
		Containers: []esrContainerEntryWire{defaultEsrContainer("main", 10, img)},
	}
}

func cloneEsrContainer(c esrContainerEntryWire) esrContainerEntryWire {
	cc := c
	cc.Command = slices.Clone(c.Command)
	cc.Args = slices.Clone(c.Args)
	cc.Env = slices.Clone(c.Env)
	if c.Mounts != nil {
		cc.Mounts = make([]esrMountEntryWire, len(c.Mounts))
		for i, m := range c.Mounts {
			mc := m
			mc.Options = slices.Clone(m.Options)
			cc.Mounts[i] = mc
		}
	}
	return cc
}

func cloneEsrTemplateVal(t esrTemplateWire) esrTemplateWire {
	return *cloneEsrTemplate(&t)
}

func genEsrValidContainer(rng *rand.Rand, name string, order int64) esrContainerEntryWire {
	c := defaultEsrContainer(name, order, pick(rng, esrImages))
	if chance(rng, 50) {
		c.Command = pick(rng, [][]string{{"/bin/app"}, {"/bin/sh", "-c"}})
	}
	if chance(rng, 50) {
		c.Args = pick(rng, [][]string{{"--port=8080", "--mode=prod"}, {"--verbose"}})
	}
	if chance(rng, 60) {
		c.Env = append(c.Env, esrKVWire{Key: "ENV", Value: pick(rng, []string{"dev", "prod"})})
		if chance(rng, 45) {
			c.Env = append(c.Env, esrKVWire{Key: "LOG", Value: pick(rng, []string{"info", "debug"})})
		}
	}
	if chance(rng, 45) {
		mt := pick(rng, []string{"", "bind"})
		opts := []string{}
		if chance(rng, 50) {
			opts = []string{"ro"}
		}
		c.Mounts = append(c.Mounts, esrMountEntryWire{
			Key:         "data",
			Source:      "/host/data",
			Destination: "/data",
			MountType:   mt,
			Options:     opts,
		})
	}
	if chance(rng, 45) {
		c.WorkingDir = pick(rng, []string{"/app", "/srv/work"})
	}
	return c
}

func genEsrLeafSafeTemplate(rng *rand.Rand) esrTemplateWire {
	n := 1 + rng.IntN(4)
	perm := rng.Perm(len(esrContainerNames))
	orders := []int64{-10, 0, 10, 20, 30}
	orderPerm := rng.Perm(len(orders))
	cs := make([]esrContainerEntryWire, n)
	for i := range n {
		c := defaultEsrContainer(esrContainerNames[perm[i]], orders[orderPerm[i]], pick(rng, esrImages))
		if chance(rng, 70) {
			c.Env = append(c.Env, esrKVWire{Key: "ENV", Value: pick(rng, []string{"dev", "prod"})})
			if chance(rng, 50) {
				c.Env = append(c.Env, esrKVWire{Key: "LOG", Value: pick(rng, []string{"info", "debug"})})
			}
		}
		cs[i] = c
	}
	return esrTemplateWire{
		Containers:   cs,
		RuntimeClass: pick(rng, esrRuntimeClasses),
	}
}

func genEsrValidTemplate(rng *rand.Rand) esrTemplateWire {
	n := 1 + rng.IntN(4)
	perm := rng.Perm(len(esrContainerNames))
	orders := []int64{-20, -5, 0, 10, 20, 30}
	orderPerm := rng.Perm(len(orders))
	cs := make([]esrContainerEntryWire, 0, n+1)
	for i := range n {
		cs = append(cs, genEsrValidContainer(rng, esrContainerNames[perm[i]], orders[orderPerm[i]]))
	}
	if chance(rng, 15) {
		shadowed := cloneEsrContainer(cs[0])
		shadowed.Image = "registry.local/shadowed:v0"
		shadowed.Order = 999
		cs = append([]esrContainerEntryWire{shadowed}, cs...)
	}
	t := esrTemplateWire{
		Containers:   cs,
		RuntimeClass: pick(rng, esrRuntimeClasses),
		Restart:      pick(rng, []string{"", "onFailure", "always", "never"}),
	}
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
	if chance(rng, 30) {
		t.Devices, t.DeviceTopology = genEsrDevicesAndTopology(rng, cs)
	}
	return t
}

func genEsrDevicesAndTopology(rng *rand.Rand, cs []esrContainerEntryWire) ([]esrLeafWire, []esrLeafWire) {
	if len(cs) == 0 {
		return []esrLeafWire{}, []esrLeafWire{}
	}
	c0 := cs[len(cs)-1].Name
	c1 := c0
	for i := len(cs) - 2; i >= 0; i-- {
		if cs[i].Name != c0 {
			c1 = cs[i].Name
			break
		}
	}
	switch rng.IntN(6) {
	case 0:
		return mustParseEsrLeaves(fmt.Sprintf(`gpu0 { class = "gpu-h100", count = 1, container = %q }`, c0)), []esrLeafWire{}
	case 1:
		return mustParseEsrLeaves(fmt.Sprintf(`gpu0 { class = "gpu-h100", profile = "1g.10gb", container = %q, attributes { memory { type = .bytes, min = 40Gi }, model { type = .string, equals = "h100" } } }`, c0)), []esrLeafWire{}
	case 2:
		return mustParseEsrLeaves(fmt.Sprintf(`gpu0 { class = "gpu-h100", slice { memory = 16Gi, compute = 0.5 }, container = %q }`, c0)), []esrLeafWire{}
	case 3:
		ctrs := fmt.Sprintf("[%q]", c0)
		if c1 != c0 {
			ctrs = fmt.Sprintf("[%q, %q]", c0, c1)
		}
		return mustParseEsrLeaves(fmt.Sprintf(`gpu0 { class = "gpu-h100", timeSliced { maxClients = 4, containers = %s } }`, ctrs)), []esrLeafWire{}
	case 4:
		ctrs := fmt.Sprintf("[%q]", c0)
		if c1 != c0 {
			ctrs = fmt.Sprintf("[%q, %q]", c0, c1)
		}
		return mustParseEsrLeaves(fmt.Sprintf(`gpu0 { class = "gpu-h100", fractional { share = 0.5, containers = %s } }`, ctrs)), []esrLeafWire{}
	default:
		devs := mustParseEsrLeaves(fmt.Sprintf(`
gpu0 { class = "gpu-h100", count = 1, container = %q }
gpu1 { class = "gpu-h100", count = 1, container = %q }
`, c0, c1))
		topo := []esrLeafWire{}
		if chance(rng, 70) {
			rel := pick(rng, []string{".same", ".distinct"})
			lvl := pick(rng, []string{".numa", ".pcie-root", ".interconnect"})
			topo = mustParseEsrLeaves(fmt.Sprintf(`nvlink { requests = ["gpu0", "gpu1"], relation = %s, level = %s }`, rel, lvl))
		}
		return devs, topo
	}
}

func genEsrTemplate(rng *rand.Rand) esrTemplateWire {
	t := genEsrValidTemplate(rng)
	if chance(rng, 12) {
		switch rng.IntN(10) {
		case 0:
			t.Containers[len(t.Containers)-1].Image = ""
		case 1:
			t.Restart = "sometimes"
		case 2:
			idx := len(t.Containers) - 1
			t.Containers[idx].Mounts = append(t.Containers[idx].Mounts, esrMountEntryWire{Key: "badsrc", Source: "", Destination: "/data", Options: []string{}})
		case 3:
			idx := len(t.Containers) - 1
			t.Containers[idx].Mounts = append(t.Containers[idx].Mounts, esrMountEntryWire{Key: "baddst", Source: "/host/data", Destination: "", Options: []string{}})
		case 4:
			idx := len(t.Containers) - 1
			t.Containers[idx].Mounts = append(t.Containers[idx].Mounts, esrMountEntryWire{Key: "$mnt", Source: "/host/a", Destination: "/data", Options: []string{}})
		case 5:
			idx := len(t.Containers) - 1
			t.Containers[idx].Env = append(t.Containers[idx].Env, esrKVWire{Key: "$SECRET", Value: "1"})
		case 6:
			c0 := defaultEsrContainer("main", 10, pick(rng, esrImages))
			c1 := defaultEsrContainer("sidecar", 10, pick(rng, esrImages))
			t.Containers = []esrContainerEntryWire{c0, c1}
		case 7:
			t.Containers = []esrContainerEntryWire{}
		case 8:
			t.Containers[len(t.Containers)-1].Name = pick(rng, []string{"Bad_Name", "-bad", "bad-"})
		case 9:
			t.RuntimeClass = pick(rng, []string{"BAD_RC", "-bad"})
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

func esrMaxWorkloadName() string {
	return strings.Repeat("a", 59)
}

func esrMaxMultiLabelWorkloadName() string {
	return strings.Repeat("a", 29) + "." + strings.Repeat("b", 29)
}

func esrWorkloadName60() string {
	return strings.Repeat("a", 60)
}

func esrWorkloadName250() string {
	return strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." +
		strings.Repeat("c", 60) + "." + strings.Repeat("d", 60) + ".123456"
}

func esrWorkloadName251() string {
	return strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." +
		strings.Repeat("c", 60) + "." + strings.Repeat("d", 60) + ".1234567"
}

func esrLongWorkloadName() string {
	return strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." +
		strings.Repeat("c", 60) + "." + strings.Repeat("d", 60) + ".12345678"
}

func genWorkloadOp(rng *rand.Rand, profile string) esrOp {
	tenant := pick(rng, esrTenants)
	wlName := pick(rng, []string{"web", "api", "worker"})
	snapWlName := ""
	wlUID := esrDefaultWlUID
	wlPresent := true
	preserveUnitUIDs := false
	replicas := int64(rng.IntN(4))
	tmpl := genEsrValidTemplate(rng)
	refs := genEsrRefs(rng)
	gen := int64(rng.IntN(6))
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
		tmpl.Containers[0].Mounts = []esrMountEntryWire{{Key: "data", Source: "", Destination: "/data", Options: []string{}}}
	case "wl_invalid_template_empty_mount_dest":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Containers[0].Mounts = []esrMountEntryWire{{Key: "data", Source: "/host/data", Destination: "", Options: []string{}}}
	case "wl_invalid_template_zero_containers":
		replicas = 1
		tmpl = esrTemplateWire{Containers: []esrContainerEntryWire{}}
	case "wl_invalid_template_dup_order":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 10, "registry.local/app:v2"),
			},
		}
	case "wl_invalid_template_bad_container_name":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{defaultEsrContainer("Bad_Name", 10, "registry.local/app:v1")},
		}
	case "wl_invalid_template_bad_runtime_class":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.RuntimeClass = "BAD_RC"
	case "wl_omitted_leaf_paths_fields":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Containers[0].Command = []string{"/bin/app"}
		tmpl.Containers[0].Args = []string{"--port=8080"}
		tmpl.Containers[0].Env = []esrKVWire{{Key: "ENV", Value: "prod"}}
		tmpl.Containers[0].Mounts = []esrMountEntryWire{{Key: "data", Source: "/host/data", Destination: "/data", MountType: "bind", Options: []string{"ro"}}}
		tmpl.Containers[0].WorkingDir = "/app"
		tmpl.RuntimeClass = "runc"
		tmpl.Restart = "always"
		tmpl.StopGraceMs = i64ptr(5000)
		tmpl.BackoffBaseMs = i64ptr(500)
		tmpl.BackoffMaxMs = i64ptr(60000)
		tmpl.BackoffResetMs = i64ptr(30000)
		hasStatus = false
	case "wl_invalid_mount_key":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Containers[0].Mounts = []esrMountEntryWire{{Key: "$mnt", Source: "/host/a", Destination: "/data", Options: []string{}}}
		hasStatus = false
	case "wl_invalid_env_key":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Containers[0].Env = []esrKVWire{{Key: "$SECRET", Value: "1"}}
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
			Spec:       esrUnitSpecWire{Owner: owner, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_long_name_bad_child_unit":
		wlName = esrLongWorkloadName()
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_boundary_59b_name":
		wlName = esrMaxWorkloadName()
		owner = []string{work.QualifiedWorkload, wlName}
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       controller.UnitName(wlName, 999),
			Generation: 1,
			Revision:   8,
			Spec:       esrUnitSpecWire{Owner: owner, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_boundary_251b_ok":
		wlName = esrWorkloadName251()
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_dup_mount_invalid_then_valid":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "m", Source: "", Destination: "/data", Options: []string{}},
			{Key: "m", Source: "/host/s", Destination: "/data", MountType: "bind", Options: []string{"ro"}},
		}
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_dup_mount_valid_then_invalid":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "m", Source: "/host/s", Destination: "/data", MountType: "bind", Options: []string{}},
			{Key: "m", Source: "", Destination: "/data", Options: []string{}},
		}
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_dup_container_invalid_then_valid":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, ""),
				defaultEsrContainer("sidecar", 10, "registry.local/app:v2"),
				defaultEsrContainer("main", 20, "registry.local/app:v1"),
			},
		}
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_dup_container_valid_then_invalid":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("main", 10, ""),
			},
		}
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_dup_env_and_refs_last_wins":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Containers[0].Env = []esrKVWire{
			{Key: "ENV", Value: "old"},
			{Key: "ENV", Value: "new"},
		}
		refs = []esrRefEntryWire{
			{Key: "cfg", Kind: "configmap", Name: "old-cfg"},
			{Key: "cfg", Kind: "configmap", Name: "new-cfg"},
		}
		hasStatus = false
	case "wl_dup_cond_last_wins":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   4,
			Spec:       esrUnitSpecWire{Owner: owner, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = true
		wlStatus = esrWorkloadStatusWire{
			ObservedGeneration: gen,
			DesiredUnits:       1,
			CurrentUnits:       1,
			ReadyUnits:         1,
			Conditions: []esrCondWire{
				{Name: "Ready", State: "false", Reason: "Reconciling"},
				{Name: "Ready", State: "true", Reason: "Available"},
				{Name: "Progressing", State: "true", Reason: "Reconciling"},
				{Name: "Progressing", State: "false", Reason: "Settled"},
			},
		}
	case "wl_stale_bad_foreign_unit":
		replicas = 0
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       "Bad_Unit",
			Generation: 1,
			Revision:   3,
			Spec:       esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_create_units":
		replicas = 2
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Containers[0].Env = []esrKVWire{{Key: "ENV", Value: "prod"}, {Key: "LOG", Value: "info"}}
		refs = []esrRefEntryWire{
			{Key: "cfg", Kind: "configmap", Name: "app-cfg"},
			{Key: "sec", Kind: "secret", Name: "db-creds"},
		}
		hasStatus = false
	case "wl_multi_container_create":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("init-db", -5, "registry.local/app:v1"),
				defaultEsrContainer("main", 10, "registry.local/app:v2"),
				defaultEsrContainer("sidecar", 20, "registry.local/api:v3"),
			},
			RuntimeClass: "kata",
		}
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_prune_removed_container":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		oldTmpl := esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 20, "registry.local/app:v2"),
			},
		}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   7,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_update_runtime_class_only":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.RuntimeClass = "kata"
		refs = []esrRefEntryWire{}
		oldTmpl := defaultEsrTemplate("registry.local/app:v1")
		oldTmpl.RuntimeClass = "runc"
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   7,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_update_order_only":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 20, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 10, "registry.local/app:v2"),
			},
		}
		refs = []esrRefEntryWire{}
		oldTmpl := esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 20, "registry.local/app:v2"),
			},
		}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   7,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_runtime_class_default_equiv_noop":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.RuntimeClass = ""
		unitTmpl := defaultEsrTemplate("registry.local/app:v1")
		unitTmpl.RuntimeClass = work.DefaultRuntimeClass
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   5,
			Spec:       esrUnitSpecWire{Owner: owner, Template: unitTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = true
		wlStatus = esrSettledWlStatus(gen, 1)
	case "wl_prune_retired":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v2")
		refs = []esrRefEntryWire{}
		oldTmpl := defaultEsrTemplate("registry.local/app:v1")
		oldTmpl.Containers[0].Env = []esrKVWire{{Key: "OLD", Value: "1"}}
		oldTmpl.Containers[0].WorkingDir = "/legacy"
		oldTmpl.Containers[0].Command = []string{"/old"}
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
	case "wl_generation_zero":
		gen = 0
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_prune_retired_and_modified":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v2")
		tmpl.Containers[0].Env = []esrKVWire{{Key: "KEEP", Value: "1"}}
		tmpl.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{}},
		}
		refs = []esrRefEntryWire{{Key: "cfg", Kind: "configmap", Name: "app-cfg"}}
		oldTmpl := defaultEsrTemplate("registry.local/app:v1")
		oldTmpl.Containers[0].Command = []string{"/bin/old"}
		oldTmpl.Containers[0].Args = []string{"--legacy"}
		oldTmpl.Containers[0].WorkingDir = "/legacy"
		oldTmpl.Containers[0].Env = []esrKVWire{{Key: "KEEP", Value: "1"}, {Key: "OLD", Value: "1"}}
		oldTmpl.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{"ro"}},
			{Key: "extra", Source: "/var/tmp", Destination: "/tmp", MountType: "bind", Options: []string{}},
		}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   7,
			Spec: esrUnitSpecWire{
				Owner:    owner,
				Template: oldTmpl,
				Refs: []esrRefEntryWire{
					{Key: "cfg", Kind: "configmap", Name: "app-cfg"},
					{Key: "oldref", Kind: "configmap", Name: "old"},
				},
			},
			Status:    esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus: true,
		}}
		hasStatus = false
	case "wl_dup_mount_shadowed_options_apply":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v2")
		tmpl.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{}},
		}
		refs = []esrRefEntryWire{}
		oldTmpl := defaultEsrTemplate("registry.local/app:v1")
		oldTmpl.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{"ro"}},
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{}},
		}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   7,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
		hasStatus = false
	case "wl_update_apply":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v2")
		tmpl.Containers[0].Command = []string{"/bin/app"}
		tmpl.Containers[0].Args = []string{"--port=9090"}
		tmpl.Containers[0].Env = []esrKVWire{{Key: "ENV", Value: "dev"}}
		tmpl.Containers[0].Mounts = []esrMountEntryWire{{Key: "data", Source: "/host/data", Destination: "/data", MountType: "bind", Options: []string{"ro"}}}
		tmpl.Containers[0].WorkingDir = "/app"
		tmpl.RuntimeClass = "kata"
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
				Spec:       esrUnitSpecWire{Owner: owner, Template: cloneEsrTemplateVal(tmpl), Refs: refs, Placement: &esrPlacementWire{Node: "node-a", Epoch: 1}},
				Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
			{
				Name:       wlName + "-2",
				Generation: 1,
				Revision:   6,
				Spec:       esrUnitSpecWire{Owner: owner, Template: cloneEsrTemplateVal(tmpl), Refs: refs},
				Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
			{
				Name:       wlName + "-1",
				Generation: 1,
				Revision:   5,
				Spec:       esrUnitSpecWire{Owner: owner, Template: cloneEsrTemplateVal(tmpl), Refs: refs},
				Status:     esrUnitStatusWire{Phase: "stopped", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
		}
		hasStatus = false
	case "wl_converged_noop":
		replicas = 2
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.RuntimeClass = ""
		tmpl.Restart = ""
		explicitTmpl := defaultEsrTemplate("registry.local/app:v1")
		explicitTmpl.RuntimeClass = work.DefaultRuntimeClass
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
				Spec:       esrUnitSpecWire{Owner: owner, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
				HasStatus:  true,
			},
			{
				Name:       "foreign-0",
				Generation: 1,
				Revision:   3,
				Spec:       esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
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
			Spec:       esrUnitSpecWire{Owner: owner, Template: cloneEsrTemplateVal(tmpl), Refs: refs, Placement: &esrPlacementWire{Node: "node-a", Epoch: 1}},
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
	case "wl_device_create":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 20, "registry.local/app:v2"),
			},
			Devices: mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", count = 1, container = "main", attributes { memory { type = .bytes, min = 40Gi } } }
gpu1 { class = "gpu-h100", count = 1, container = "sidecar" }
`),
			DeviceTopology: mustParseEsrLeaves(`
nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }
`),
		}
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_device_remove_request":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 20, "registry.local/app:v2"),
			},
			Devices: mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`),
		}
		oldTmpl := cloneEsrTemplateVal(tmpl)
		oldTmpl.Devices = mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", count = 1, container = "main" }
gpu1 { class = "gpu-h100", count = 1, container = "sidecar" }
`)
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   6,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
	case "wl_device_remove_topology":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 20, "registry.local/app:v2"),
			},
			Devices: mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", count = 1, container = "main" }
gpu1 { class = "gpu-h100", count = 1, container = "sidecar" }
`),
		}
		oldTmpl := cloneEsrTemplateVal(tmpl)
		oldTmpl.DeviceTopology = mustParseEsrLeaves(`
nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .numa }
`)
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   6,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
	case "wl_device_remove_inner_field":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 20, "registry.local/app:v2"),
			},
			Devices: mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", slice { compute = 0.5 }, container = "main" }
`),
		}
		oldTmpl := cloneEsrTemplateVal(tmpl)
		oldTmpl.Devices = mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", slice { memory = 16Gi, compute = 0.5 }, attributes { model { type = .string, equals = "h100" } }, container = "main" }
`)
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   6,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
	case "wl_device_additive_update":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("main", 10, "registry.local/app:v1"),
				defaultEsrContainer("sidecar", 20, "registry.local/app:v2"),
			},
			Devices: mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", count = 2, container = "main", attributes { model { type = .string, equals = "h100" } } }
gpu1 { class = "gpu-h100", count = 1, container = "sidecar" }
`),
			DeviceTopology: mustParseEsrLeaves(`
nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .numa }
`),
		}
		oldTmpl := esrTemplateWire{
			Containers: cloneEsrTemplateVal(tmpl).Containers,
			Devices:    mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`),
		}
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   6,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
	case "wl_device_invalid_key":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		tmpl.Devices = []esrLeafWire{{Path: []string{"$bad", "class"}, Value: encodeOpaqueLeafValue(lkal.String("gpu-h100"))}}
		refs = []esrRefEntryWire{}
		hasStatus = false
	case "wl_replace_container_same_order":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{defaultEsrContainer("c", 10, "registry.local/app:v2")},
		}
		oldTmpl := esrTemplateWire{
			Containers: []esrContainerEntryWire{defaultEsrContainer("a", 10, "registry.local/app:v1")},
		}
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   6,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
	case "wl_replace_container_one_to_two":
		replicas = 1
		tmpl = esrTemplateWire{
			Containers: []esrContainerEntryWire{
				defaultEsrContainer("c", 10, "registry.local/app:v2"),
				defaultEsrContainer("d", 20, "registry.local/api:v3"),
			},
		}
		oldTmpl := esrTemplateWire{
			Containers: []esrContainerEntryWire{defaultEsrContainer("a", 10, "registry.local/app:v1")},
		}
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   6,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
	case "wl_device_and_topology_replace":
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v2")
		tmpl.Devices = mustParseEsrLeaves(`gpu1 { class = "gpu-h100", count = 2, container = "main" }`)
		tmpl.DeviceTopology = mustParseEsrLeaves(`pcie { requests = ["gpu1"], relation = .same, level = .host }`)
		oldTmpl := defaultEsrTemplate("registry.local/app:v1")
		oldTmpl.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		oldTmpl.DeviceTopology = mustParseEsrLeaves(`nvlink { requests = ["gpu0"], relation = .same, level = .interconnect }`)
		refs = []esrRefEntryWire{}
		units = []esrUnitItemWire{{
			Name:       wlName + "-0",
			Generation: 1,
			Revision:   6,
			Spec:       esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
			Status:     esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}},
			HasStatus:  true,
		}}
	default:
		rollTmpl := rng.IntN(100)
		switch {
		case rollTmpl < 20:
			tmpl = genEsrLeafSafeTemplate(rng)
		case rollTmpl < 88:
			tmpl = genEsrValidTemplate(rng)
		default:
			tmpl = genEsrTemplate(rng)
		}
		nUnits := rng.IntN(5)
		for i := range nUnits {
			uOwner := owner
			uName := fmt.Sprintf("%s-%d", wlName, i)
			switch uKindRoll := rng.IntN(100); {
			case uKindRoll < 15:
				uOwner = []string{}
				uName = fmt.Sprintf("standalone-%d", i)
			case uKindRoll < 30:
				uOwner = []string{work.QualifiedWorkload, "other"}
				uName = fmt.Sprintf("other-%d", i)
			case uKindRoll < 36:
				uName = "Bad_Unit"
			}
			uTmpl := cloneEsrTemplateVal(tmpl)
			switch uRoll := rng.IntN(100); {
			case uRoll < 28:
				uTmpl = genEsrTemplate(rng)
			case uRoll < 38:
				uTmpl.Containers = append(uTmpl.Containers, defaultEsrContainer("retired-c", 900, "registry.local/app:v1"))
			case uRoll < 48 && len(uTmpl.Containers) > 0:
				uTmpl.Containers[len(uTmpl.Containers)-1].Order += 100
			case uRoll < 56:
				if uTmpl.RuntimeClass == "kata" {
					uTmpl.RuntimeClass = "runc"
				} else {
					uTmpl.RuntimeClass = "kata"
				}
			case uRoll < 64 && (uTmpl.RuntimeClass == "" || uTmpl.RuntimeClass == work.DefaultRuntimeClass):
				if uTmpl.RuntimeClass == "" {
					uTmpl.RuntimeClass = work.DefaultRuntimeClass
				} else {
					uTmpl.RuntimeClass = ""
				}
			case uRoll < 74:
				if len(uTmpl.Devices) > 0 {
					uTmpl.Devices = []esrLeafWire{}
					uTmpl.DeviceTopology = []esrLeafWire{}
				} else {
					uTmpl.Devices, uTmpl.DeviceTopology = genEsrDevicesAndTopology(rng, uTmpl.Containers)
				}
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
				UID:        fmt.Sprintf("unit-uid-%d", len(units)),
				Generation: int64(1 + rng.IntN(4)),
				Revision:   int64(1 + rng.IntN(30)),
				Spec: esrUnitSpecWire{Owner: uOwner, OwnerUID: func() string {
					if slices.Equal(uOwner, owner) {
						switch rng.IntN(8) {
						case 0:
							return esrStaleWlUID
						case 1:
							return ""
						default:
							return wlUID
						}
					}
					return ""
				}(), Template: uTmpl, Refs: uRefs, Placement: pl},
				Status:    esrUnitStatusWire{Phase: pick(rng, esrUnitPhases), Conditions: []esrCondWire{}},
				HasStatus: chance(rng, 60),
			})
		}
		preserveUnitUIDs = true
		if chance(rng, 18) {
			wlPresent = false
		}
		if chance(rng, 40) {
			wlStatus.ReadyUnits = int64(rng.IntN(int(replicas) + 1))
			wlStatus.Conditions = []esrCondWire{
				{Name: "Ready", State: "false", Reason: "Reconciling"},
				{Name: "Progressing", State: "true", Reason: "Reconciling"},
			}
		}
	case "wl_absent_parent_orphan_gc":
		wlPresent = false
		preserveUnitUIDs = true
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		units = []esrUnitItemWire{
			{
				Name: wlName + "-1", UID: "unit-uid-orphan-1", Generation: 1, Revision: 7,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
			{
				Name: wlName + "-0", UID: "unit-uid-orphan-0", Generation: 1, Revision: 5,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: "", Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}}, HasStatus: false,
			},
			{
				Name: "standalone-0", UID: "unit-uid-standalone", Generation: 1, Revision: 3,
				Spec:   esrUnitSpecWire{Owner: []string{}, OwnerUID: "", Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
			{
				Name: "other-0", UID: "unit-uid-foreign", Generation: 1, Revision: 4,
				Spec:   esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, OwnerUID: esrDefaultWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	case "wl_absent_parent_empty":
		wlPresent = false
		preserveUnitUIDs = true
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		units = []esrUnitItemWire{
			{
				Name: "standalone-0", UID: "unit-uid-standalone", Generation: 1, Revision: 3,
				Spec:   esrUnitSpecWire{Owner: []string{}, OwnerUID: "", Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	case "wl_stale_uid_orphan_gc_and_suppress_create":
		preserveUnitUIDs = true
		replicas = 2
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		hasStatus = false
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", UID: "unit-uid-stale-0", Generation: 1, Revision: 6,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
			{
				Name: "standalone-0", UID: "unit-uid-standalone", Generation: 1, Revision: 2,
				Spec:   esrUnitSpecWire{Owner: []string{}, OwnerUID: "", Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	case "wl_stale_and_surplus_and_live":
		preserveUnitUIDs = true
		replicas = 2
		tmpl = defaultEsrTemplate("registry.local/app:v1")
		refs = []esrRefEntryWire{}
		hasStatus = false
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", UID: "unit-uid-live-0", Generation: 1, Revision: 4,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: wlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
			{
				Name: wlName + "-1", UID: "unit-uid-stale-1", Generation: 1, Revision: 5,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
			{
				Name: wlName + "-2", UID: "unit-uid-surplus-2", Generation: 1, Revision: 6,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: wlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	case "wl_missing_uid_error":
		wlUID = ""
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
	case "wl_name_mismatch_error":
		snapWlName = "other"
		replicas = 1
		tmpl = defaultEsrTemplate("registry.local/app:v1")
	}

	if snapWlName == "" {
		snapWlName = wlName
	}
	if !preserveUnitUIDs {
		for idx := range units {
			if units[idx].UID == "" {
				units[idx].UID = fmt.Sprintf("unit-uid-%d", idx)
			}
			if slices.Equal(units[idx].Spec.Owner, []string{work.QualifiedWorkload, wlName}) && units[idx].Spec.OwnerUID == "" {
				units[idx].Spec.OwnerUID = wlUID
			}
		}
	}

	var wlItem *esrWorkloadItemWire
	if wlPresent {
		wlItem = &esrWorkloadItemWire{
			Name:       wlName,
			UID:        wlUID,
			Generation: gen,
			Revision:   rev,
			Spec:       esrWorkloadSpecWire{Replicas: replicas, Template: tmpl, Refs: refs},
			Status:     wlStatus,
			HasStatus:  hasStatus,
		}
	}

	return esrOp{
		Op: "reconcile_workload",
		WorkloadSnap: &esrWorkloadSnapWire{
			Tenant:       tenant,
			WorkloadName: snapWlName,
			Workload:     wlItem,
			Units:        units,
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
	case "pl_dup_cond_last_wins":
		unit.Spec.Placement = &esrPlacementWire{Node: "node-a", Epoch: 2}
		unit.Status.Conditions = []esrCondWire{
			{Name: "Scheduled", State: "false", Reason: "Unschedulable"},
			{Name: "Scheduled", State: "true", Reason: "Placed"},
			{Name: "Evicted", State: "true", Reason: "NodeEvicted"},
			{Name: "Evicted", State: "false", Reason: "Healthy"},
		}
		nodes = []esrNodeCandidateWire{{Name: "node-a", State: "ready", Evictable: false}}
	case "pl_cordoned_skip":
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false, Cordoned: true},
			{Name: "node-b", State: "ready", Evictable: false, Cordoned: false},
		}
	case "pl_cordoned_unschedulable":
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false, Cordoned: true},
		}
	case "pl_cordoned_kept":
		unit.Spec.Placement = &esrPlacementWire{Node: "node-a", Epoch: 1}
		unit.Status.Conditions = []esrCondWire{
			{Name: "Scheduled", State: "true", Reason: "Placed"},
			{Name: "Evicted", State: "false", Reason: "Healthy"},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false, Cordoned: true},
			{Name: "node-b", State: "ready", Evictable: false, Cordoned: false},
		}
	case "pl_unplaced_with_devices":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
			{Name: "node-b", State: "ready", Evictable: false},
		}
	case "pl_unplaced_with_devices_settled":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		unit.Status.Conditions = []esrCondWire{
			{Name: "Scheduled", State: "false", Reason: "DeviceSchedulingUnsupported"},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_evicted_with_devices_prune":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		unit.Spec.Placement = &esrPlacementWire{Node: "node-a", Epoch: 2}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "not_ready", Evictable: true},
			{Name: "node-b", State: "ready", Evictable: false},
		}
	case "pl_healthy_with_devices_kept":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 1,
			Devices: []esrDeviceAllocWire{{
				Key:        "gpu0",
				ForNode:    "node-a",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			}},
		}
		unit.Status.Conditions = []esrCondWire{
			{Name: "Scheduled", State: "true", Reason: "Placed"},
			{Name: "Evicted", State: "false", Reason: "Healthy"},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_healthy_with_devices_and_topology_kept":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", count = 1, container = "main" }
gpu1 { class = "gpu-h100", count = 1, container = "main" }
`)
		unit.Spec.Template.DeviceTopology = mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 1,
			Devices: []esrDeviceAllocWire{
				{
					Key:        "gpu0",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-0"},
				},
				{
					Key:        "gpu1",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-1"},
				},
			},
			ForTopology: mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`),
		}
		unit.Status.Conditions = []esrCondWire{
			{Name: "Scheduled", State: "true", Reason: "Placed"},
			{Name: "Evicted", State: "false", Reason: "Healthy"},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_device_missing_alloc":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		unit.Spec.Placement = &esrPlacementWire{Node: "node-a", Epoch: 1}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_device_for_node_mismatch":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 2,
			Devices: []esrDeviceAllocWire{{
				Key:        "gpu0",
				ForNode:    "node-b",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			}},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_device_stale_for_request":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 2, container = "main" }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 2,
			Devices: []esrDeviceAllocWire{{
				Key:        "gpu0",
				ForNode:    "node-a",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			}},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_device_topology_missing":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", count = 1, container = "main" }
gpu1 { class = "gpu-h100", count = 1, container = "main" }
`)
		unit.Spec.Template.DeviceTopology = mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 1,
			Devices: []esrDeviceAllocWire{
				{
					Key:        "gpu0",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-0"},
				},
				{
					Key:        "gpu1",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-1"},
				},
			},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_device_topology_different":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", count = 1, container = "main" }
gpu1 { class = "gpu-h100", count = 1, container = "main" }
`)
		unit.Spec.Template.DeviceTopology = mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 1,
			Devices: []esrDeviceAllocWire{
				{
					Key:        "gpu0",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-0"},
				},
				{
					Key:        "gpu1",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-1"},
				},
			},
			ForTopology: mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .distinct, level = .numa }`),
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_device_topology_extra":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 1,
			Devices: []esrDeviceAllocWire{{
				Key:        "gpu0",
				ForNode:    "node-a",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			}},
			ForTopology: mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`),
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_device_orphan_with_remaining":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 2,
			Devices: []esrDeviceAllocWire{
				{
					Key:        "gpu0",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-0"},
				},
				{
					Key:        "gpu1",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-1"},
				},
			},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_device_orphan_with_remaining_and_topology":
		unit.Spec.Template.Devices = mustParseEsrLeaves(`
gpu0 { class = "gpu-h100", count = 1, container = "main" }
gpu1 { class = "gpu-h100", count = 1, container = "main" }
`)
		unit.Spec.Template.DeviceTopology = mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`)
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 2,
			Devices: []esrDeviceAllocWire{
				{
					Key:        "gpu0",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-0"},
				},
				{
					Key:        "gpu1",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-1"},
				},
				{
					Key:        "oldgpu",
					ForNode:    "node-a",
					ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
					IDs:        []string{"gpu-2"},
				},
			},
			ForTopology: mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`),
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_non_device_with_orphans":
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 2,
			Devices: []esrDeviceAllocWire{{
				Key:        "gpu0",
				ForNode:    "node-a",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			}},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_non_device_with_for_topology":
		unit.Spec.Placement = &esrPlacementWire{
			Node:        "node-a",
			Epoch:       2,
			ForTopology: mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`),
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_non_device_with_orphans_and_for_topology":
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 2,
			Devices: []esrDeviceAllocWire{{
				Key:        "gpu0",
				ForNode:    "node-a",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			}},
			ForTopology: mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`),
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "ready", Evictable: false},
		}
	case "pl_evicted_non_device_with_orphans":
		unit.Spec.Placement = &esrPlacementWire{
			Node:  "node-a",
			Epoch: 2,
			Devices: []esrDeviceAllocWire{{
				Key:        "gpu0",
				ForNode:    "node-a",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			}},
		}
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "not_ready", Evictable: true},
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
				Reason: pick(rng, []string{"Placed", "Unschedulable", "DeviceSchedulingUnsupported"}),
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
				Cordoned:  chance(rng, 30),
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

func esrSpecPathOfLen(n int) []string {
	p := make([]string, n)
	p[0] = "spec"
	for i := 1; i < n; i++ {
		p[i] = "a"
	}
	return p
}

func makeWorkloadScopeWire(tenants ...string) esrScopeWire {
	return esrScopeWire{
		Preset:          "workload",
		Tenants:         tenants,
		ReadOnlySys:     []string{},
		PrimaryKinds:    []esrGroupKindWire{},
		RefSourceKinds:  []esrGroupKindWire{},
		Writes:          []esrWritePermWire{},
		OwnershipScopes: []esrOwnershipEntryWire{},
		StatusPrefixes:  []esrStatusPrefixEntryWire{},
	}
}

func makePlacementScopeWire(tenants ...string) esrScopeWire {
	return esrScopeWire{
		Preset:          "placement",
		Tenants:         tenants,
		ReadOnlySys:     []string{string(controller.SysNodes), string(controller.SysNodeHealth)},
		PrimaryKinds:    []esrGroupKindWire{},
		RefSourceKinds:  []esrGroupKindWire{},
		Writes:          []esrWritePermWire{},
		OwnershipScopes: []esrOwnershipEntryWire{},
		StatusPrefixes:  []esrStatusPrefixEntryWire{},
	}
}

func makeNodeScopeWire(nodeName string, tenants ...string) esrScopeWire {
	return esrScopeWire{
		Preset:          "node",
		Name:            nodeName,
		Tenants:         tenants,
		ReadOnlySys:     []string{},
		PrimaryKinds:    []esrGroupKindWire{},
		RefSourceKinds:  []esrGroupKindWire{},
		Writes:          []esrWritePermWire{},
		OwnershipScopes: []esrOwnershipEntryWire{},
		StatusPrefixes:  []esrStatusPrefixEntryWire{},
	}
}

func esrWorkloadTemplateScopeRules() []esrScopeRuleWire {
	return []esrScopeRuleWire{
		{MatchKind: "subtree", PrefixPath: []string{"spec", "containers"}, AllowDelete: true},
		{MatchKind: "exact", PrefixPath: []string{"spec", "runtimeClass"}, AllowDelete: true},
		{MatchKind: "exact", PrefixPath: []string{"spec", "restart"}, AllowDelete: true},
		{MatchKind: "exact", PrefixPath: []string{"spec", "stopGraceMs"}, AllowDelete: true},
		{MatchKind: "exact", PrefixPath: []string{"spec", "backoffBaseMs"}, AllowDelete: true},
		{MatchKind: "exact", PrefixPath: []string{"spec", "backoffMaxMs"}, AllowDelete: true},
		{MatchKind: "exact", PrefixPath: []string{"spec", "backoffResetMs"}, AllowDelete: true},
	}
}

func makeCustomScopeWire(name string, tenants []string, primary, refSources []esrGroupKindWire, writes []esrWritePermWire, own []esrOwnershipEntryWire, status []esrStatusPrefixEntryWire) esrScopeWire {
	if refSources == nil {
		refSources = []esrGroupKindWire{}
	}
	return esrScopeWire{
		Preset:          "custom",
		Name:            name,
		Tenants:         tenants,
		ReadOnlySys:     []string{},
		PrimaryKinds:    primary,
		RefSourceKinds:  refSources,
		Writes:          writes,
		OwnershipScopes: own,
		StatusPrefixes:  status,
	}
}

func genInScopeOp(rng *rand.Rand, profile string) esrOp {
	wlScope := makeWorkloadScopeWire("acme")
	plScope := makePlacementScopeWire("acme")
	nodeScope := makeNodeScopeWire("node-a", "acme")
	wlGK := esrGroupKindWire{Group: work.GroupWork, Kind: work.KindWorkload}
	unitGK := esrGroupKindWire{Group: work.GroupWork, Kind: work.KindUnit}
	noDeleteScope := makeCustomScopeWire(
		"no-delete",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "applyExact"},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "prune"},
		},
		[]esrOwnershipEntryWire{{
			Group: work.GroupWork,
			Kind:  work.KindUnit,
			Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "placement"}, AllowDelete: false}},
		}},
		[]esrStatusPrefixEntryWire{},
	)
	mixedDeleteApplyExactScope := makeCustomScopeWire(
		"mixed-delete-apply-exact",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "applyExact"},
		},
		[]esrOwnershipEntryWire{{
			Group: work.GroupWork,
			Kind:  work.KindUnit,
			Rules: []esrScopeRuleWire{
				{MatchKind: "subtree", PrefixPath: []string{"spec", "containers"}, AllowDelete: false},
				{MatchKind: "exact", PrefixPath: []string{"spec", "runtimeClass"}, AllowDelete: true},
			},
		}},
		[]esrStatusPrefixEntryWire{},
	)
	nonPrimaryPatchStatusScope := makeCustomScopeWire(
		"non-primary-patch-status",
		[]string{"acme"},
		[]esrGroupKindWire{},
		[]esrGroupKindWire{},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "phase"}}}},
	)
	statusRootPrefixScope := makeCustomScopeWire(
		"status-root-prefix",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status"}}}},
	)
	metaStatusPrefixScope := makeCustomScopeWire(
		"meta-status-prefix",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"meta"}}}},
	)
	rootScope := makeCustomScopeWire(
		"root-spec",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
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
		[]esrGroupKindWire{{Group: "BAD_GROUP", Kind: work.KindUnit}},
		[]esrWritePermWire{},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{},
	)
	badKindPrimaryScope := makeCustomScopeWire(
		"bad-kind-primary",
		[]string{"acme"},
		[]esrGroupKindWire{{Group: work.GroupWork, Kind: "BAD_KIND"}},
		[]esrGroupKindWire{{Group: work.GroupWork, Kind: "BAD_KIND"}},
		[]esrWritePermWire{},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{},
	)
	customUnitRefScope := makeCustomScopeWire(
		"custom-unit-ref-source",
		[]string{"acme"},
		[]esrGroupKindWire{wlGK, unitGK},
		[]esrGroupKindWire{unitGK},
		[]esrWritePermWire{},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{},
	)
	customWlRefScope := makeCustomScopeWire(
		"custom-wl-ref-source",
		[]string{"acme"},
		[]esrGroupKindWire{wlGK, unitGK},
		[]esrGroupKindWire{wlGK},
		[]esrWritePermWire{},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{},
	)
	customRefNotPrimaryScope := makeCustomScopeWire(
		"custom-ref-not-primary",
		[]string{"acme"},
		[]esrGroupKindWire{wlGK},
		[]esrGroupKindWire{unitGK},
		[]esrWritePermWire{},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{},
	)
	emptyStatusPrefixScope := makeCustomScopeWire(
		"empty-status-prefix",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{}}}},
	)
	dupOwnDenyThenAllowScope := makeCustomScopeWire(
		"dup-own-deny-then-allow",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
		[]esrOwnershipEntryWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "placement"}, AllowDelete: true}}},
			{Group: work.GroupWork, Kind: work.KindUnit, Rules: esrWorkloadTemplateScopeRules()},
		},
		[]esrStatusPrefixEntryWire{},
	)
	dupOwnAllowThenDenyScope := makeCustomScopeWire(
		"dup-own-allow-then-deny",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
		[]esrOwnershipEntryWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Rules: esrWorkloadTemplateScopeRules()},
			{Group: work.GroupWork, Kind: work.KindUnit, Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "placement"}, AllowDelete: true}}},
		},
		[]esrStatusPrefixEntryWire{},
	)
	dupStatusDenyThenAllowScope := makeCustomScopeWire(
		"dup-status-deny-then-allow",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "phase"}}},
			{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "condition", "Scheduled"}}},
		},
	)
	dupStatusAllowThenDenyScope := makeCustomScopeWire(
		"dup-status-allow-then-deny",
		[]string{"acme"},
		[]esrGroupKindWire{unitGK},
		[]esrGroupKindWire{},
		[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
		[]esrOwnershipEntryWire{},
		[]esrStatusPrefixEntryWire{
			{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "condition", "Scheduled"}}},
			{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "phase"}}},
		},
	)

	wlObj := esrObjRefWire{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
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
	case "scope_sys_health_read_ok":
		return mk(plScope, esrRequestWire{SysResource: string(controller.SysNodeHealth), Object: emptyObj, Entrance: "none", Verb: "list"})
	case "scope_sys_health_write_denied":
		return mk(plScope, esrRequestWire{SysResource: string(controller.SysNodeHealth), Object: emptyObj, Entrance: "none", Verb: "apply"})
	case "scope_sys_health_unlisted_denied":
		return mk(wlScope, esrRequestWire{SysResource: string(controller.SysNodeHealth), Object: emptyObj, Entrance: "none", Verb: "list"})
	case "scope_tenant_denied":
		return mk(wlScope, esrRequestWire{Tenant: "beta", Object: unitObj, Entrance: "none", Verb: "get"})
	case "scope_primary_read_ok":
		return mk(wlScope, esrRequestWire{Tenant: "acme", Object: esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit}, Entrance: "none", Verb: "watch"})
	case "scope_non_primary_list_denied":
		return mk(wlScope, esrRequestWire{Tenant: "acme", Object: esrObjRefWire{Group: keyspace.CoreGroup, Kind: work.KindConfigMap}, Entrance: "none", Verb: "list"})
	case "scope_ref_proof_ok":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: wlObj, BackRefPresent: true, SourceRefsTarget: true},
		})
	case "scope_ref_proof_unit_source":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: unitObj, BackRefPresent: true, SourceRefsTarget: true},
		})
	case "scope_custom_ref_source_ok":
		return mk(customUnitRefScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: unitObj, BackRefPresent: true, SourceRefsTarget: true},
		})
	case "scope_custom_ref_source_not_listed":
		return mk(customWlRefScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: unitObj, BackRefPresent: true, SourceRefsTarget: true},
		})
	case "scope_custom_ref_source_not_primary":
		return mk(customRefNotPrimaryScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: unitObj, BackRefPresent: true, SourceRefsTarget: true},
		})
	case "scope_ref_proof_placement_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: unitObj, BackRefPresent: true, SourceRefsTarget: true},
		})
	case "scope_ref_proof_missing":
		return mk(wlScope, esrRequestWire{Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get"})
	case "scope_ref_proof_no_backref":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: wlObj, BackRefPresent: false, SourceRefsTarget: true},
		})
	case "scope_ref_proof_no_spec_ref":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{Source: wlObj, BackRefPresent: true, SourceRefsTarget: false},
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
				Source:           esrObjRefWire{Group: work.GroupWork, Kind: work.KindWorkload, Name: "BAD_SOURCE"},
				BackRefPresent:   true,
				SourceRefsTarget: true,
			},
		})
	case "scope_ref_proof_bad_source_name_no_backref":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: cmObj, Entrance: "none", Verb: "get",
			RefProof: &esrRefProofWire{
				Source:           esrObjRefWire{Group: work.GroupWork, Kind: work.KindWorkload, Name: "BAD_SOURCE"},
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
			LeafPaths: [][]string{{"spec", "containers", "main", "$x"}},
		})
	case "scope_leaf_max_depth_ok":
		return mk(rootScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{esrSpecPathOfLen(ownership.MaxPathDepth + 1)},
		})
	case "scope_leaf_max_depth_exceeded":
		return mk(rootScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{esrSpecPathOfLen(ownership.MaxPathDepth + 2)},
		})
	case "scope_spec_apply_cross_denied":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "node"}},
		})
	case "scope_pl_cross_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "containers", "main", "image"}},
		})
	case "scope_wl_devices_ok":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "devices", "gpu0", "class"}, {"spec", "devices", "gpu0", "attributes", "memory", "min"}},
		})
	case "scope_wl_device_topology_ok":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
			LeafPaths: [][]string{{"spec", "deviceTopology", "nvlink", "requests"}, {"spec", "deviceTopology", "nvlink", "level"}},
		})
	case "scope_wl_owner_uid_ok":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
			LeafPaths: [][]string{{"spec", "owner"}, {"spec", "ownerUid"}},
		})
	case "scope_pl_owner_uid_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "ownerUid"}},
		})
	case "scope_wl_apply_exact_ok":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
			LeafPaths: [][]string{{"spec", "owner"}, {"spec", "containers", "main", "image"}},
		})
	case "scope_wl_apply_exact_empty_denied":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
		})
	case "scope_wl_prune_denied":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "prune",
			LeafPaths: [][]string{{"spec", "owner"}},
		})
	case "scope_wl_apply_exact_cross_denied":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
			LeafPaths: [][]string{{"spec", "placement", "node"}},
		})
	case "scope_apply_exact_no_del_rule_denied":
		return mk(noDeleteScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
			LeafPaths: [][]string{{"spec", "placement", "node"}},
		})
	case "scope_apply_exact_mixed_del_rule_ok":
		return mk(mixedDeleteApplyExactScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
			LeafPaths: [][]string{{"spec", "containers", "main", "image"}},
		})
	case "scope_pl_apply_exact_ok":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
			LeafPaths: [][]string{{"spec", "placement", "node"}, {"spec", "placement", "epoch"}},
		})
	case "scope_pl_apply_exact_empty_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
		})
	case "scope_pl_apply_exact_cross_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "applyExact",
			LeafPaths: [][]string{{"spec", "containers", "main", "image"}},
		})
	case "scope_node_read_ok":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "none", Verb: "get",
		})
	case "scope_node_sys_denied":
		return mk(nodeScope, esrRequestWire{
			SysResource: string(controller.SysNodes), Object: emptyObj, Entrance: "none", Verb: "list",
		})
	case "scope_node_spec_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "containers", "main", "image"}},
		})
	case "scope_node_update_status_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "updateStatus",
			StatusPaths: [][]string{{"status", "phase"}},
		})
	case "scope_node_patch_all_7_ok":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{
				{"status", "observedGeneration"},
				{"status", "phase"},
				{"status", "assignedNode"},
				{"status", "restartCount"},
				{"status", "lastExitCode"},
				{"status", "containers", "main", "state"},
				{"status", "condition", "Ready"},
			},
		})
	case "scope_node_patch_scheduled_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "condition", "Scheduled"}},
		})
	case "scope_node_patch_evicted_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "condition", "Evicted"}},
		})
	case "scope_node_patch_with_test_paths_ok":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths: [][]string{
				{"meta", "revision"},
				{"meta", "uid"},
				{"spec", "placement", "node"},
				{"spec", "placement", "epoch"},
				{"status", "phase"},
			},
		})
	case "scope_patch_test_paths_only_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			TestPaths: [][]string{{"spec", "placement", "node"}},
		})
	case "scope_patch_empty_status_paths_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
		})
	case "scope_test_paths_on_update_status_denied":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: wlObj, Entrance: "status", Verb: "updateStatus",
			StatusPaths: [][]string{{"status", "readyUnits"}},
			TestPaths:   [][]string{{"meta", "revision"}},
		})
	case "scope_test_paths_on_apply_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "node"}},
			TestPaths: [][]string{{"meta", "revision"}},
		})
	case "scope_test_paths_on_get_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "none", Verb: "get",
			TestPaths: [][]string{{"meta", "revision"}},
		})
	case "scope_test_paths_on_sys_read_denied":
		return mk(plScope, esrRequestWire{
			SysResource: string(controller.SysNodes), Object: emptyObj, Entrance: "none", Verb: "list",
			TestPaths: [][]string{{"meta", "revision"}},
		})
	case "scope_test_paths_non_primary_denied":
		return mk(nonPrimaryPatchStatusScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{{"meta", "revision"}},
		})
	case "scope_status_only_non_primary_ok":
		return mk(nonPrimaryPatchStatusScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
		})
	case "scope_test_paths_dotdot_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{{"spec", "..", "node"}},
		})
	case "scope_test_paths_dot_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{{"spec", ".", "node"}},
		})
	case "scope_test_paths_slash_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{{"spec", "placement/node"}},
		})
	case "scope_test_paths_root_only_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{{"meta"}},
		})
	case "scope_test_paths_bad_root_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{{"other", "x"}},
		})
	case "scope_test_paths_dollar_denied":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{{"meta", "$x"}},
		})
	case "scope_test_paths_max_depth_ok":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{esrSpecPathOfLen(ownership.MaxPathDepth + 1)},
		})
	case "scope_test_paths_max_depth_exceeded":
		return mk(nodeScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
			TestPaths:   [][]string{esrSpecPathOfLen(ownership.MaxPathDepth + 2)},
		})
	case "scope_status_path_root_only_denied":
		return mk(statusRootPrefixScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status"}},
		})
	case "scope_status_path_dotdot_denied":
		return mk(statusRootPrefixScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", ".."}},
		})
	case "scope_status_path_slash_denied":
		return mk(statusRootPrefixScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "a/b"}},
		})
	case "scope_status_path_non_status_root_denied":
		return mk(metaStatusPrefixScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"meta", "revision"}},
		})
	case "scope_pl_devices_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "devices", "gpu0", "class"}},
		})
	case "scope_pl_device_topology_denied":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "deviceTopology", "nvlink", "level"}},
		})
	case "scope_pl_placement_devices_ok":
		return mk(plScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "devices", "gpu0", "forNode"}},
		})
	case "scope_wl_placement_devices_denied":
		return mk(wlScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "placement", "devices", "gpu0", "forNode"}},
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
	case "scope_status_empty_prefix_denied":
		return mk(emptyStatusPrefixScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "phase"}},
		})
	case "scope_dup_gk_own_deny_then_allow":
		return mk(dupOwnDenyThenAllowScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "containers", "main", "image"}},
		})
	case "scope_dup_gk_own_allow_then_deny":
		return mk(dupOwnAllowThenDenyScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "spec", Verb: "apply",
			LeafPaths: [][]string{{"spec", "containers", "main", "image"}},
		})
	case "scope_dup_gk_status_deny_then_allow":
		return mk(dupStatusDenyThenAllowScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "condition", "Scheduled"}},
		})
	case "scope_dup_gk_status_allow_then_deny":
		return mk(dupStatusAllowThenDenyScope, esrRequestWire{
			Tenant: "acme", Object: unitObj, Entrance: "status", Verb: "patchStatus",
			StatusPaths: [][]string{{"status", "condition", "Scheduled"}},
		})
	case "scope_boundary_59b_idx999_ok":
		return mk(wlScope, esrRequestWire{
			Tenant:    "acme",
			Object:    esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit, Name: controller.UnitName(esrMaxWorkloadName(), 999)},
			Entrance:  "spec",
			Verb:      "apply",
			LeafPaths: [][]string{{"spec", "owner"}, {"spec", "containers", "main", "image"}},
		})
	case "scope_boundary_250b_idx99_ok":
		return mk(wlScope, esrRequestWire{
			Tenant:    "acme",
			Object:    esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit, Name: controller.UnitName(esrWorkloadName250(), 99)},
			Entrance:  "spec",
			Verb:      "apply",
			LeafPaths: [][]string{{"spec", "owner"}, {"spec", "containers", "main", "image"}},
		})
	case "scope_boundary_250b_idx100_denied":
		return mk(wlScope, esrRequestWire{
			Tenant:    "acme",
			Object:    esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit, Name: controller.UnitName(esrWorkloadName250(), 100)},
			Entrance:  "spec",
			Verb:      "apply",
			LeafPaths: [][]string{{"spec", "owner"}, {"spec", "containers", "main", "image"}},
		})
	default:
		sc := wlScope
		switch roll := rng.IntN(100); {
		case roll < 35:
			sc = plScope
		case roll < 55:
			sc = nodeScope
		case roll < 68:
			sc = customUnitRefScope
		}
		verb := pick(rng, []string{"get", "list", "watch", "apply", "applyExact", "prune", "delete", "updateStatus", "patchStatus"})
		ent := pick(rng, []string{"none", "spec", "status"})
		if chance(rng, 60) {
			switch verb {
			case "get", "list", "watch":
				ent = "none"
			case "apply", "applyExact", "prune", "delete":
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
				{"spec", "containers", "main", "image"},
				{"spec", "runtimeClass"},
				{"spec", "placement", "node"},
				{"spec", "placement", ""},
				{"spec", "placement", "$x"},
				{"spec", "containers", "main", "$x"},
				{"spec", "refs", "cfg"},
				{"status", "phase"},
			}))
		}
		sps := [][]string{}
		if ent == "status" && chance(rng, 70) {
			sps = append(sps, pick(rng, [][]string{
				{"status", "condition", "Scheduled"},
				{"status", "condition", "Evicted"},
				{"status", "condition", "Ready"},
				{"status", "containers", "main", "state"},
				{"status", "phase"},
				{"status", "readyUnits"},
			}))
		}
		var tps [][]string
		if (verb == "patchStatus" && chance(rng, 30)) || (verb != "patchStatus" && chance(rng, 8)) {
			tps = append(tps, pick(rng, [][]string{
				{"meta", "revision"},
				{"spec", "placement", "node"},
				{"status", "phase"},
				{"spec", "..", "node"},
				{"spec", "a/b"},
				{"meta"},
				{"other", "x"},
			}))
		}
		var proof *esrRefProofWire
		if verb == "get" && obj.Kind == work.KindConfigMap && chance(rng, 65) {
			src := pick(rng, []esrObjRefWire{
				wlObj,
				unitObj,
				cmObj,
				{Group: work.GroupWork, Kind: work.KindWorkload, Name: "BAD_SOURCE"},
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
			TestPaths:   tps,
			RefProof:    proof,
		})
	}
}

func genScopesDisjointOp(rng *rand.Rand, profile string) esrOp {
	wl := makeWorkloadScopeWire("acme")
	pl := makePlacementScopeWire("acme")
	node := makeNodeScopeWire("node-a", "acme")
	mkCustom := func(name string, writes []esrWritePermWire, own []esrOwnershipEntryWire, st []esrStatusPrefixEntryWire) esrScopeWire {
		return esrScopeWire{
			Preset:          "custom",
			Name:            name,
			Tenants:         []string{"acme"},
			ReadOnlySys:     []string{},
			PrimaryKinds:    []esrGroupKindWire{{Group: work.GroupWork, Kind: work.KindUnit}},
			RefSourceKinds:  []esrGroupKindWire{},
			Writes:          writes,
			OwnershipScopes: own,
			StatusPrefixes:  st,
		}
	}

	switch profile {
	case "disj_canonical":
		return esrOp{Op: "scopes_disjoint", ScopeA: &wl, ScopeB: &pl}
	case "disj_canonical_pl_wl":
		return esrOp{Op: "scopes_disjoint", ScopeA: &pl, ScopeB: &wl}
	case "disj_canonical_wl_node":
		return esrOp{Op: "scopes_disjoint", ScopeA: &wl, ScopeB: &node}
	case "disj_canonical_node_wl":
		return esrOp{Op: "scopes_disjoint", ScopeA: &node, ScopeB: &wl}
	case "disj_canonical_pl_node":
		return esrOp{Op: "scopes_disjoint", ScopeA: &pl, ScopeB: &node}
	case "disj_canonical_node_pl":
		return esrOp{Op: "scopes_disjoint", ScopeA: &node, ScopeB: &pl}
	case "disj_apply_exact_overlap_spec":
		a := mkCustom("ae-a",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "applyExact"}},
			[]esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: esrWorkloadTemplateScopeRules(),
			}}, []esrStatusPrefixEntryWire{})
		b := mkCustom("ae-b",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
			[]esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "exact", PrefixPath: []string{"spec", "containers", "main", "image"}, AllowDelete: true}},
			}}, []esrStatusPrefixEntryWire{})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &b}
	case "disj_apply_exact_disjoint_spec":
		a := mkCustom("ae-disj",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "applyExact"}},
			[]esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: esrWorkloadTemplateScopeRules(),
			}}, []esrStatusPrefixEntryWire{})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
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
				Rules: esrWorkloadTemplateScopeRules(),
			}}, []esrStatusPrefixEntryWire{})
		b := mkCustom("sp-b",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
			[]esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "exact", PrefixPath: []string{"spec", "containers", "main", "image"}, AllowDelete: true}},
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
	case "disj_status_empty_prefix_vs_placement":
		a := mkCustom("st-empty-vs-pl",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
			[]esrOwnershipEntryWire{},
			[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{}}}})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
	case "disj_status_empty_prefix_vs_empty_prefix":
		a := mkCustom("st-empty-a",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
			[]esrOwnershipEntryWire{},
			[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{}}}})
		b := mkCustom("st-empty-b",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
			[]esrOwnershipEntryWire{},
			[]esrStatusPrefixEntryWire{{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{}}}})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &b}
	case "disj_dup_gk_own_last_wins_disjoint":
		a := mkCustom("dup-own-disj",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
			[]esrOwnershipEntryWire{
				{Group: work.GroupWork, Kind: work.KindUnit, Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "placement"}, AllowDelete: true}}},
				{Group: work.GroupWork, Kind: work.KindUnit, Rules: esrWorkloadTemplateScopeRules()},
			},
			[]esrStatusPrefixEntryWire{})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
	case "disj_dup_gk_own_last_wins_overlap":
		a := mkCustom("dup-own-ov",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
			[]esrOwnershipEntryWire{
				{Group: work.GroupWork, Kind: work.KindUnit, Rules: esrWorkloadTemplateScopeRules()},
				{Group: work.GroupWork, Kind: work.KindUnit, Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "placement"}, AllowDelete: true}}},
			},
			[]esrStatusPrefixEntryWire{})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
	case "disj_dup_gk_status_last_wins_disjoint":
		a := mkCustom("dup-st-disj",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
			[]esrOwnershipEntryWire{},
			[]esrStatusPrefixEntryWire{
				{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "condition", "Scheduled"}}},
				{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "phase"}}},
			})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
	case "disj_dup_gk_status_last_wins_overlap":
		a := mkCustom("dup-st-ov",
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "status", Verb: "patchStatus"}},
			[]esrOwnershipEntryWire{},
			[]esrStatusPrefixEntryWire{
				{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "phase"}}},
				{Group: work.GroupWork, Kind: work.KindUnit, Prefixes: [][]string{{"status", "condition", "Scheduled"}}},
			})
		return esrOp{Op: "scopes_disjoint", ScopeA: &a, ScopeB: &pl}
	default:
		choices := []string{
			"disj_canonical", "disj_canonical_pl_wl",
			"disj_canonical_wl_node", "disj_canonical_node_wl",
			"disj_canonical_pl_node", "disj_canonical_node_pl",
			"disj_apply_exact_overlap_spec", "disj_apply_exact_disjoint_spec",
			"disj_double_delete", "disj_overlap_spec",
			"disj_root_overlap", "disj_status_disjoint", "disj_status_overlap",
			"disj_status_empty_prefix_vs_placement", "disj_status_empty_prefix_vs_empty_prefix",
			"disj_dup_gk_own_last_wins_disjoint", "disj_dup_gk_own_last_wins_overlap",
			"disj_dup_gk_status_last_wins_disjoint", "disj_dup_gk_status_last_wins_overlap",
		}
		return genScopesDisjointOp(rng, pick(rng, choices))
	}
}

func esrCompletedTemplate(img string) esrTemplateWire {
	t := defaultEsrTemplate(img)
	t.RuntimeClass = work.DefaultRuntimeClass
	t.Restart = "onFailure"
	t.StopGraceMs = i64ptr(10000)
	t.BackoffBaseMs = i64ptr(1000)
	t.BackoffMaxMs = i64ptr(300000)
	t.BackoffResetMs = i64ptr(60000)
	return t
}

func esrSettledWlStatus(gen, replicas int64) esrWorkloadStatusWire {
	return esrWorkloadStatusWire{
		ObservedGeneration: gen,
		DesiredUnits:       replicas,
		CurrentUnits:       replicas,
		ReadyUnits:         replicas,
		Conditions: []esrCondWire{
			{Name: "Ready", State: "true", Reason: "Available"},
			{Name: "Progressing", State: "false", Reason: "Settled"},
		},
	}
}

func esrReconcilingWlStatus(gen, desired, current, ready int64) esrWorkloadStatusWire {
	return esrWorkloadStatusWire{
		ObservedGeneration: gen,
		DesiredUnits:       desired,
		CurrentUnits:       current,
		ReadyUnits:         ready,
		Conditions: []esrCondWire{
			{Name: "Ready", State: "false", Reason: "Reconciling"},
			{Name: "Progressing", State: "true", Reason: "Reconciling"},
		},
	}
}

func esrRogueUnitWire() esrUnitItemWire {
	return esrUnitItemWire{
		Name:       "rogue-k201",
		Generation: 1,
		Revision:   0,
		Spec: esrUnitSpecWire{
			Owner:    []string{},
			Template: defaultEsrTemplate(""),
			Refs:     []esrRefEntryWire{},
		},
		Status:    esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}},
		HasStatus: false,
	}
}

func esrHealthyPlacedUnitWire(name, wlName, node string, rev int64, tmpl esrTemplateWire, refs []esrRefEntryWire) esrUnitItemWire {
	if refs == nil {
		refs = []esrRefEntryWire{}
	}
	return esrUnitItemWire{
		Name:       name,
		UID:        esrDefaultUnitUID,
		Generation: 1,
		Revision:   rev,
		Spec: esrUnitSpecWire{
			Owner:     []string{work.QualifiedWorkload, wlName},
			OwnerUID:  esrDefaultWlUID,
			Template:  tmpl,
			Refs:      refs,
			Placement: &esrPlacementWire{Node: node, Epoch: 1},
		},
		Status: esrUnitStatusWire{
			Phase: "running",
			Conditions: []esrCondWire{
				{Name: "Scheduled", State: "true", Reason: "Placed"},
				{Name: "Evicted", State: "false", Reason: "Healthy"},
			},
		},
		HasStatus: true,
	}
}

func genEsrRandomNodes(rng *rand.Rand) []esrNodeCandidateWire {
	k := rng.IntN(len(esrNodeNames) + 1)
	perm := rng.Perm(len(esrNodeNames))
	nodes := make([]esrNodeCandidateWire, 0, k)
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
			Cordoned:  chance(rng, 30),
		})
	}
	if chance(rng, 10) {
		nodes = append(nodes, esrNodeCandidateWire{Name: "BAD_NODE", State: "ready", Evictable: false})
	}
	return nodes
}

func genWorkloadRankOp(rng *rand.Rand, profile string) esrOp {
	tenant := pick(rng, esrTenants)
	wlName := pick(rng, []string{"web", "api", "worker"})
	owner := []string{work.QualifiedWorkload, wlName}
	tmpl := esrCompletedTemplate("registry.local/app:v1")
	refs := []esrRefEntryWire{}
	desired := esrDesiredWorkloadWire{
		Name:       wlName,
		UID:        esrDefaultWlUID,
		Generation: 2,
		Spec:       esrWorkloadSpecWire{Replicas: 1, Template: cloneEsrTemplateVal(tmpl), Refs: refs},
	}
	wl := esrWorkloadItemWire{
		Name:       wlName,
		UID:        esrDefaultWlUID,
		Generation: 2,
		Revision:   3,
		Spec:       esrWorkloadSpecWire{Replicas: 1, Template: cloneEsrTemplateVal(tmpl), Refs: refs},
		Status:     esrSettledWlStatus(2, 1),
		HasStatus:  true,
	}
	units := []esrUnitItemWire{}
	preserveUnitUIDs := false

	switch profile {
	case "wlr_empty_zero_replicas":
		desired.Spec.Replicas = 0
		wl.Spec.Replicas = 0
		wl.Status = esrSettledWlStatus(2, 0)
	case "wlr_empty_missing_units":
		desired.Spec.Replicas = 2
		wl.Spec.Replicas = 2
		wl.HasStatus = false
	case "wlr_converged_with_rogue":
		defaultedTmpl := defaultEsrTemplate("registry.local/app:v1")
		units = []esrUnitItemWire{
			esrRogueUnitWire(),
			esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, defaultedTmpl, refs),
		}
	case "wlr_retired_and_surplus":
		desired.Spec.Replicas = 2
		wl.Spec.Replicas = 2
		oldTmpl := defaultEsrTemplate("registry.local/app:v1")
		oldTmpl.Containers[0].WorkingDir = "/legacy"
		oldTmpl.Containers[0].Command = []string{"/old"}
		oldTmpl.Containers[0].Env = []esrKVWire{{Key: "OLD", Value: "1"}}
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", Generation: 1, Revision: 4,
				Spec: esrUnitSpecWire{
					Owner: owner, Template: oldTmpl,
					Refs: []esrRefEntryWire{{Key: "oldref", Kind: "configmap", Name: "old"}},
				},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
			esrHealthyPlacedUnitWire(wlName+"-2", wlName, "node-a", 5, cloneEsrTemplateVal(tmpl), refs),
		}
		wl.Status = esrReconcilingWlStatus(2, 2, 2, 0)
	case "wlr_retired_shadowed_mount_opts":
		desired.Spec.Template.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{}},
		}
		wl.Spec = desired.Spec
		wl.Spec.Template = cloneEsrTemplateVal(desired.Spec.Template)
		oldTmpl := esrCompletedTemplate("registry.local/app:v2")
		oldTmpl.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{"ro"}},
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{}},
		}
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", Generation: 1, Revision: 4,
				Spec:   esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
		wl.Status = esrReconcilingWlStatus(2, 1, 1, 0)
	case "wlr_foreign_colliding_unit_name":
		oldTmpl := defaultEsrTemplate("registry.local/app:v2")
		oldTmpl.Containers[0].WorkingDir = "/legacy"
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", Generation: 1, Revision: 4,
				Spec: esrUnitSpecWire{
					Owner:    []string{work.QualifiedWorkload, "other"},
					Template: oldTmpl,
					Refs:     []esrRefEntryWire{{Key: "old", Kind: "configmap", Name: "old"}},
				},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
		wl.Status = esrReconcilingWlStatus(2, 1, 0, 0)
	case "wlr_dup_owned_last_wins":
		oldTmpl := defaultEsrTemplate("registry.local/app:v2")
		oldTmpl.Containers[0].WorkingDir = "/legacy"
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", Generation: 1, Revision: 4,
				Spec:   esrUnitSpecWire{Owner: owner, Template: oldTmpl, Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}}, HasStatus: true,
			},
			esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 5, tmpl, refs),
		}
	case "wlr_dup_owned_then_foreign":
		units = []esrUnitItemWire{
			esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 5, tmpl, refs),
			{
				Name: wlName + "-0", Generation: 1, Revision: 6,
				Spec:   esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, Template: defaultEsrTemplate("other:v1"), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "failed", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	case "wlr_status_bad_extra_cond":
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, tmpl, refs)}
		wl.Status.Conditions = append(wl.Status.Conditions, esrCondWire{Name: controller.ConditionUnitsReconciled, State: "false", Reason: "K201"})
	case "wlr_status_settled_pending_unit":
		u := esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, tmpl, refs)
		u.Status.Phase = "pending"
		units = []esrUnitItemWire{u}
		wl.Status = esrReconcilingWlStatus(2, 1, 1, 0)
	case "wlr_partial_ready_missing_slot0":
		desired.Spec.Replicas = 2
		wl.Spec.Replicas = 2
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire(wlName+"-1", wlName, "node-a", 4, tmpl, refs)}
		wl.Status = esrReconcilingWlStatus(2, 2, 1, 1)
	case "wlr_invalid_tenant_and_name":
		tenant = "BAD_TENANT"
		desired.Name = "-bad-"
		wl.Name = "-bad-"
		desired.Spec.Template.Containers[0].Image = ""
		wl.Spec.Template.Containers[0].Image = ""
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire("-bad--0", "-bad-", "node-a", 4, cloneEsrTemplateVal(desired.Spec.Template), refs)}
	case "wlr_mismatched_wl_and_desired_name":
		desired.Name = "web"
		wl.Name = "api"
		units = []esrUnitItemWire{
			esrHealthyPlacedUnitWire("web-0", "web", "node-a", 4, tmpl, refs),
			esrHealthyPlacedUnitWire("api-0", "api", "node-a", 5, tmpl, refs),
		}
	case "wlr_spec_differs_from_desired":
		desired.Spec.Replicas = 2
		wl.Spec.Replicas = 1
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, tmpl, refs)}
	case "wlr_leaf_diff_extra_mount_default_bind":
		uTmpl := cloneEsrTemplateVal(tmpl)
		uTmpl.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "m-bind", Source: "/host/a", Destination: "/a", MountType: "", Options: []string{}},
			{Key: "m-tmpfs", Source: "tmpfs", Destination: "/tmp", MountType: "tmpfs", Options: []string{"ro"}},
		}
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, uTmpl, refs)}
	case "wlr_leaf_diff_container_replace":
		dC := defaultEsrContainer("c", 10, "registry.local/app:v2")
		dC.Args = []string{"--x"}
		desired.Spec.Template.Containers = []esrContainerEntryWire{dC}
		wl.Spec.Template = cloneEsrTemplateVal(desired.Spec.Template)
		uTmpl := cloneEsrTemplateVal(tmpl)
		uC := defaultEsrContainer("a", 10, "registry.local/app:v1")
		uC.Command = []string{"/a"}
		uC.Env = []esrKVWire{{Key: "K", Value: "V"}}
		uTmpl.Containers = []esrContainerEntryWire{uC}
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, uTmpl, refs)}
	case "wlr_leaf_diff_opaque_devices":
		desired.Spec.Template.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 2, container = "main" }, gpu1 { class = "gpu-h100", count = 1, container = "main" }`)
		wl.Spec.Template = cloneEsrTemplateVal(desired.Spec.Template)
		uTmpl := cloneEsrTemplateVal(tmpl)
		uTmpl.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		uTmpl.DeviceTopology = mustParseEsrLeaves(`nvlink { requests = ["gpu0"], relation = .same, level = .interconnect }`)
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, uTmpl, refs)}
	case "wlr_leaf_diff_dup_keys_last_wins":
		desired.Spec.Template.Containers[0].Env = []esrKVWire{
			{Key: "A", Value: "old"},
			{Key: "A", Value: "v1"},
		}
		wl.Spec.Template = cloneEsrTemplateVal(desired.Spec.Template)
		uTmpl := cloneEsrTemplateVal(tmpl)
		uTmpl.Containers[0].Env = []esrKVWire{
			{Key: "A", Value: "stale"},
			{Key: "A", Value: "v1"},
			{Key: "B", Value: "extra1"},
			{Key: "B", Value: "extra2"},
		}
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, uTmpl, refs)}
	default:
		replicas := int64(rng.IntN(4))
		dTmpl := genEsrValidTemplate(rng)
		dRefs := genEsrRefs(rng)
		desired.Generation = int64(rng.IntN(5))
		desired.Spec = esrWorkloadSpecWire{Replicas: replicas, Template: dTmpl, Refs: dRefs}
		wl.Generation = desired.Generation
		wl.Spec = desired.Spec
		if chance(rng, 20) {
			wl.Name = pick(rng, []string{"web", "api", "worker"})
		}
		if chance(rng, 25) {
			wl.Spec.Replicas = int64(rng.IntN(4))
		}
		if chance(rng, 25) {
			wl.Spec.Template = genEsrTemplate(rng)
		}
		wl.HasStatus = chance(rng, 70)
		if chance(rng, 50) {
			wl.Status = esrSettledWlStatus(wl.Generation, wl.Spec.Replicas)
		} else {
			wl.Status = esrReconcilingWlStatus(wl.Generation, wl.Spec.Replicas, int64(rng.IntN(4)), int64(rng.IntN(4)))
		}
		nUnits := rng.IntN(5)
		for i := range nUnits {
			uOwner := owner
			uName := fmt.Sprintf("%s-%d", wlName, i)
			switch roll := rng.IntN(100); {
			case roll < 15:
				units = append(units, esrRogueUnitWire())
				continue
			case roll < 30:
				uOwner = []string{work.QualifiedWorkload, "other"}
				if chance(rng, 50) {
					uName = fmt.Sprintf("other-%d", i)
				}
			case roll < 42 && i > 0:
				uName = fmt.Sprintf("%s-%d", wlName, i-1)
			case roll < 52:
				uOwner = []string{work.QualifiedWorkload, wl.Name}
				uName = fmt.Sprintf("%s-%d", wl.Name, i)
			}
			uTmpl := dTmpl
			if chance(rng, 45) {
				uTmpl = genEsrTemplate(rng)
			}
			uRefs := dRefs
			if chance(rng, 35) {
				uRefs = genEsrRefs(rng)
			}
			units = append(units, esrUnitItemWire{
				Name:       uName,
				UID:        fmt.Sprintf("unit-uid-%d", i),
				Generation: 1,
				Revision:   int64(rng.IntN(15)),
				Spec: esrUnitSpecWire{Owner: uOwner, OwnerUID: func() string {
					if len(uOwner) > 0 && chance(rng, 25) {
						return esrStaleWlUID
					}
					if len(uOwner) > 0 {
						return esrDefaultWlUID
					}
					return ""
				}(), Template: uTmpl, Refs: uRefs},
				Status:    esrUnitStatusWire{Phase: pick(rng, esrUnitPhases), Conditions: []esrCondWire{}},
				HasStatus: chance(rng, 60),
			})
		}
		preserveUnitUIDs = true
	case "wlr_stale_owner_uid":
		preserveUnitUIDs = true
		desired.Spec.Replicas = 2
		wl.Spec.Replicas = 2
		units = []esrUnitItemWire{
			esrHealthyPlacedUnitWire(wlName+"-0", wlName, "node-a", 4, cloneEsrTemplateVal(tmpl), refs),
			{
				Name: wlName + "-1", UID: "unit-uid-stale-1", Generation: 1, Revision: 5,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
		wl.Status = esrReconcilingWlStatus(2, 2, 1, 1)
	}

	if !preserveUnitUIDs {
		for idx := range units {
			if units[idx].UID == "" {
				units[idx].UID = fmt.Sprintf("unit-uid-%d", idx)
			}
			if len(units[idx].Spec.Owner) == 2 && units[idx].Spec.Owner[0] == work.QualifiedWorkload && units[idx].Spec.OwnerUID == "" {
				units[idx].Spec.OwnerUID = esrDefaultWlUID
			}
		}
	}

	return esrOp{
		Op: "workload_rank",
		WorkloadRank: &esrWorkloadRankWire{
			Tenant:   tenant,
			Desired:  desired,
			Workload: wl,
			Units:    units,
		},
	}
}

func genPlacementRankOp(rng *rand.Rand, profile string) esrOp {
	tmpl := defaultEsrTemplate("registry.local/app:v1")
	readyNodes := []esrNodeCandidateWire{
		{Name: "node-a", State: "ready", Evictable: false},
		{Name: "node-b", State: "not_ready", Evictable: true},
	}
	noEligible := []esrNodeCandidateWire{
		{Name: "node-b", State: "not_ready", Evictable: true},
		{Name: "BAD_NODE", State: "ready", Evictable: false},
	}
	ownerWeb := []string{work.QualifiedWorkload, "web"}
	nodes := []esrNodeCandidateWire{}
	units := []esrUnitItemWire{}

	switch profile {
	case "plr_empty":
	case "plr_all_healthy":
		nodes = readyNodes
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire("web-0", "web", "node-a", 2, tmpl, nil)}
	case "plr_includes_rogue_unowned":
		nodes = readyNodes
		units = []esrUnitItemWire{
			esrHealthyPlacedUnitWire("web-0", "web", "node-a", 2, tmpl, nil),
			esrRogueUnitWire(),
		}
	case "plr_unplaced_unschedulable":
		nodes = noEligible
		units = []esrUnitItemWire{{
			Name: "web-0", Generation: 1, Revision: 2,
			Spec: esrUnitSpecWire{Owner: ownerWeb, Template: tmpl, Refs: []esrRefEntryWire{}},
			Status: esrUnitStatusWire{
				Phase:      "pending",
				Conditions: []esrCondWire{{Name: "Scheduled", State: "false", Reason: "Unschedulable"}},
			},
			HasStatus: true,
		}}
	case "plr_unplaced_unschedulable_bad_status":
		nodes = noEligible
		units = []esrUnitItemWire{{
			Name: "web-0", Generation: 1, Revision: 2,
			Spec:      esrUnitSpecWire{Owner: ownerWeb, Template: tmpl, Refs: []esrRefEntryWire{}},
			Status:    esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}},
			HasStatus: false,
		}}
	case "plr_evict_reassign_settled_status":
		nodes = readyNodes
		units = []esrUnitItemWire{{
			Name: "web-0", Generation: 1, Revision: 3,
			Spec: esrUnitSpecWire{Owner: ownerWeb, Template: tmpl, Refs: []esrRefEntryWire{}, Placement: &esrPlacementWire{Node: "node-b", Epoch: 1}},
			Status: esrUnitStatusWire{
				Phase: "running",
				Conditions: []esrCondWire{
					{Name: "Scheduled", State: "true", Reason: "Placed"},
					{Name: "Evicted", State: "true", Reason: "ReassignedAfterEviction"},
				},
			},
			HasStatus: true,
		}}
	case "plr_evict_prune_settled_status":
		nodes = noEligible
		units = []esrUnitItemWire{{
			Name: "web-0", Generation: 1, Revision: 3,
			Spec: esrUnitSpecWire{Owner: ownerWeb, Template: tmpl, Refs: []esrRefEntryWire{}, Placement: &esrPlacementWire{Node: "node-gone", Epoch: 2}},
			Status: esrUnitStatusWire{
				Phase: "running",
				Conditions: []esrCondWire{
					{Name: "Scheduled", State: "false", Reason: "Unschedulable"},
					{Name: "Evicted", State: "true", Reason: "NodeEvicted"},
				},
			},
			HasStatus: true,
		}}
	case "plr_not_ready_non_evictable":
		nodes = []esrNodeCandidateWire{{Name: "node-a", State: "not_ready", Evictable: false}}
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire("web-0", "web", "node-a", 2, tmpl, nil)}
	case "plr_empty_placement_node":
		nodes = noEligible
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire("web-0", "web", "", 2, tmpl, nil)}
	case "plr_dup_nodes_first_wins":
		nodes = []esrNodeCandidateWire{
			{Name: "node-a", State: "not_ready", Evictable: false},
			{Name: "node-a", State: "not_ready", Evictable: true},
		}
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire("web-0", "web", "node-a", 2, tmpl, nil)}
	case "plr_dup_units_counted_twice":
		nodes = readyNodes
		u := esrUnitItemWire{
			Name: "web-0", Generation: 1, Revision: 2,
			Spec:      esrUnitSpecWire{Owner: ownerWeb, Template: tmpl, Refs: []esrRefEntryWire{}},
			Status:    esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}},
			HasStatus: true,
		}
		units = []esrUnitItemWire{u, u}
	case "plr_invalid_unit_name":
		nodes = readyNodes
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire("Bad_Unit", "web", "node-a", 2, tmpl, nil)}
	case "plr_device_current_healthy":
		nodes = readyNodes
		devTmpl := cloneEsrTemplateVal(tmpl)
		devTmpl.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		u := esrHealthyPlacedUnitWire("web-0", "web", "node-a", 2, devTmpl, nil)
		u.Spec.Placement.Devices = []esrDeviceAllocWire{{
			Key:        "gpu0",
			ForNode:    "node-a",
			ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
			IDs:        []string{"gpu-0"},
		}}
		units = []esrUnitItemWire{u}
	case "plr_device_stale_d2":
		nodes = readyNodes
		devTmpl := cloneEsrTemplateVal(tmpl)
		devTmpl.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 2, container = "main" }`)
		u := esrHealthyPlacedUnitWire("web-0", "web", "node-a", 2, devTmpl, nil)
		u.Spec.Placement.Devices = []esrDeviceAllocWire{{
			Key:        "gpu0",
			ForNode:    "node-a",
			ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
			IDs:        []string{"gpu-0"},
		}}
		units = []esrUnitItemWire{u}
	case "plr_device_orphan_d3":
		nodes = readyNodes
		devTmpl := cloneEsrTemplateVal(tmpl)
		devTmpl.Devices = mustParseEsrLeaves(`gpu0 { class = "gpu-h100", count = 1, container = "main" }`)
		u := esrHealthyPlacedUnitWire("web-0", "web", "node-a", 2, devTmpl, nil)
		u.Spec.Placement.Devices = []esrDeviceAllocWire{
			{
				Key:        "gpu0",
				ForNode:    "node-a",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			},
			{
				Key:        "orphan0",
				ForNode:    "node-a",
				ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
				IDs:        []string{"gpu-1"},
			},
		}
		units = []esrUnitItemWire{u}
	case "plr_non_device_stale_topology_d3":
		nodes = readyNodes
		u := esrHealthyPlacedUnitWire("web-0", "web", "node-a", 2, tmpl, nil)
		u.Spec.Placement.ForTopology = mustParseEsrLeaves(`nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`)
		units = []esrUnitItemWire{u}
	case "plr_evict_devices_measure_3":
		nodes = readyNodes
		u := esrHealthyPlacedUnitWire("web-0", "web", "node-b", 3, tmpl, nil)
		u.Spec.Placement.Devices = []esrDeviceAllocWire{{
			Key:        "gpu0",
			ForNode:    "node-b",
			ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
			IDs:        []string{"gpu-0"},
		}}
		units = []esrUnitItemWire{u}
	case "plr_evict_devices_after_prune_measure_2":
		nodes = readyNodes
		units = []esrUnitItemWire{{
			Name: "web-0", Generation: 1, Revision: 4,
			Spec: esrUnitSpecWire{Owner: ownerWeb, Template: tmpl, Refs: []esrRefEntryWire{}},
			Status: esrUnitStatusWire{
				Phase:      "pending",
				Conditions: []esrCondWire{{Name: "Evicted", State: "true", Reason: "NodeEvicted"}},
			},
			HasStatus: true,
		}}
	case "plr_evict_devices_after_apply_measure_0":
		nodes = readyNodes
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire("web-0", "web", "node-a", 5, tmpl, nil)}
	default:
		nodes = genEsrRandomNodes(rng)
		nUnits := rng.IntN(5)
		for i := range nUnits {
			if chance(rng, 20) {
				units = append(units, esrRogueUnitWire())
				continue
			}
			var pl *esrPlacementWire
			if chance(rng, 55) {
				nodeName := pick(rng, []string{"", "node-a", "node-b", "node-c", "node-gone"})
				pl = &esrPlacementWire{
					Node:  nodeName,
					Epoch: int64(1 + rng.IntN(4)),
				}
				if nodeName != "" && chance(rng, 25) {
					pl.Devices = []esrDeviceAllocWire{{
						Key:        "gpu0",
						ForNode:    nodeName,
						ForRequest: mustParseEsrLeaves(`class = "gpu-h100", count = 1, container = "main"`),
						IDs:        []string{"gpu-0"},
					}}
				}
			}
			conds := []esrCondWire{}
			if chance(rng, 60) {
				conds = append(conds, esrCondWire{
					Name:   "Scheduled",
					State:  pick(rng, []string{"true", "false"}),
					Reason: pick(rng, []string{"Placed", "Unschedulable"}),
				})
			}
			if chance(rng, 60) {
				conds = append(conds, esrCondWire{
					Name:   "Evicted",
					State:  pick(rng, []string{"true", "false"}),
					Reason: pick(rng, []string{"Healthy", "NodeEvicted", "ReassignedAfterEviction"}),
				})
			}
			uName := fmt.Sprintf("web-%d", i)
			if chance(rng, 15) && i > 0 {
				uName = fmt.Sprintf("web-%d", i-1)
			} else if chance(rng, 10) {
				uName = "Bad_Unit"
			}
			uOwner := ownerWeb
			if chance(rng, 25) {
				uOwner = []string{work.QualifiedWorkload, "other"}
			}
			units = append(units, esrUnitItemWire{
				Name:       uName,
				Generation: 1,
				Revision:   int64(1 + rng.IntN(10)),
				Spec:       esrUnitSpecWire{Owner: uOwner, Template: tmpl, Refs: []esrRefEntryWire{}, Placement: pl},
				Status:     esrUnitStatusWire{Phase: pick(rng, esrUnitPhases), Conditions: conds},
				HasStatus:  chance(rng, 70),
			})
		}
	}

	return esrOp{
		Op:        "placement_rank",
		PlaceRank: &esrPlacementRankWire{Nodes: nodes, Units: units},
	}
}

func genProjectedWorkloadMatchedOp(rng *rand.Rand, profile string) esrOp {
	expTenant := "acme"
	tenant := "acme"
	storeRev := int64(10)
	wlName := "web"
	tmpl := esrCompletedTemplate("registry.local/app:v1")
	tmpl.Containers[0].Env = []esrKVWire{{Key: "A", Value: "1"}}
	tmpl.Containers[0].Mounts = []esrMountEntryWire{{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{}}}
	refs := []esrRefEntryWire{{Key: "cfg", Kind: "configmap", Name: "app-cfg"}}
	desired := esrDesiredWorkloadWire{
		Name:       wlName,
		UID:        esrDefaultWlUID,
		Generation: 3,
		Spec:       esrWorkloadSpecWire{Replicas: 1, Template: cloneEsrTemplateVal(tmpl), Refs: slices.Clone(refs)},
	}
	wl := esrWorkloadItemWire{
		Name:       wlName,
		UID:        esrDefaultWlUID,
		Generation: 3,
		Revision:   4,
		Spec:       esrWorkloadSpecWire{Replicas: 1, Template: cloneEsrTemplateVal(tmpl), Refs: slices.Clone(refs)},
		Status:     esrSettledWlStatus(3, 1),
		HasStatus:  true,
	}
	unit0 := esrHealthyPlacedUnitWire("web-0", wlName, "node-a", 7, cloneEsrTemplateVal(tmpl), slices.Clone(refs))
	units := []esrUnitItemWire{unit0}

	switch profile {
	case "wlm_matched_with_rogue":
		foreignCollide := esrUnitItemWire{
			Name: "web-0", Generation: 1, Revision: 0,
			Spec:      esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, Template: defaultEsrTemplate(""), Refs: []esrRefEntryWire{}},
			Status:    esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}},
			HasStatus: false,
		}
		units = []esrUnitItemWire{esrRogueUnitWire(), esrRogueUnitWire(), foreignCollide, unit0}
	case "wlm_matched_map_order_and_dup_keys":
		desired.Spec.Template.Containers[0].Env = []esrKVWire{{Key: "A", Value: "old"}, {Key: "B", Value: "2"}, {Key: "A", Value: "1"}}
		wl.Spec.Template.Containers[0].Env = []esrKVWire{{Key: "A", Value: "1"}, {Key: "B", Value: "2"}}
		desired.Spec.Refs = []esrRefEntryWire{
			{Key: "sec", Kind: "secret", Name: "s1"},
			{Key: "cfg", Kind: "configmap", Name: "old"},
			{Key: "cfg", Kind: "configmap", Name: "app-cfg"},
		}
		wl.Spec.Refs = []esrRefEntryWire{
			{Key: "cfg", Kind: "configmap", Name: "app-cfg"},
			{Key: "sec", Kind: "secret", Name: "s1"},
		}
		units = []esrUnitItemWire{esrHealthyPlacedUnitWire("web-0", wlName, "node-a", 7, cloneEsrTemplateVal(wl.Spec.Template), wl.Spec.Refs)}
	case "wlm_matched_rev_boundaries":
		wl.Revision = 1
		unit0.Revision = storeRev
		units = []esrUnitItemWire{unit0}
	case "wlm_matched_name_len_59":
		n59 := esrMaxWorkloadName()
		desired.Name = n59
		desired.Spec.Replicas = 0
		wl.Name = n59
		wl.Spec.Replicas = 0
		wl.Status = esrSettledWlStatus(3, 0)
		units = []esrUnitItemWire{}
	case "wlm_matched_pending_reconciling":
		unit0.Status.Phase = "pending"
		units = []esrUnitItemWire{unit0}
		wl.Status = esrReconcilingWlStatus(3, 1, 1, 0)
	case "wlm_wf_replicas_1000_unmatched":
		desired.Spec.Replicas = 1000
		wl.Spec.Replicas = 1000
		units = []esrUnitItemWire{}
	case "wlm_bad_replicas_1001":
		desired.Spec.Replicas = 1001
		wl.Spec.Replicas = 1001
		units = []esrUnitItemWire{}
	case "wlm_bad_name_len_60":
		n60 := esrWorkloadName60()
		desired.Name = n60
		desired.Spec.Replicas = 0
		wl.Name = n60
		wl.Spec.Replicas = 0
		wl.Status = esrSettledWlStatus(3, 0)
		units = []esrUnitItemWire{}
	case "wlm_bad_expected_tenant":
		expTenant = "BAD_TENANT"
		tenant = "BAD_TENANT"
	case "wlm_bad_expected_name":
		desired.Name = "-bad-"
		wl.Name = "-bad-"
		desired.Spec.Replicas = 0
		wl.Spec.Replicas = 0
		wl.Status = esrSettledWlStatus(3, 0)
		units = []esrUnitItemWire{}
	case "wlm_tenant_mismatch":
		tenant = "beta"
	case "wlm_wl_name_mismatch":
		wl.Name = "api"
	case "wlm_store_rev_zero":
		storeRev = 0
	case "wlm_wl_rev_zero":
		wl.Revision = 0
	case "wlm_wl_rev_gt_store":
		wl.Revision = storeRev + 1
	case "wlm_wl_bad_template":
		desired.Spec.Template.Containers[0].Image = ""
		wl.Spec.Template.Containers[0].Image = ""
	case "wlm_wl_dup_order":
		dupC := defaultEsrContainer("sidecar", 10, "registry.local/app:v2")
		desired.Spec.Template.Containers = append(desired.Spec.Template.Containers, dupC)
		wl.Spec.Template.Containers = append(wl.Spec.Template.Containers, cloneEsrContainer(dupC))
	case "wlm_wl_bad_map_key":
		wl.Spec.Template.Containers[0].Env = []esrKVWire{{Key: "$BAD", Value: "1"}}
		desired.Spec.Template.Containers[0].Env = slices.Clone(wl.Spec.Template.Containers[0].Env)
	case "wlm_dup_owned_unit_name":
		units = []esrUnitItemWire{unit0, unit0}
	case "wlm_unit_rev_zero":
		unit0.Revision = 0
		units = []esrUnitItemWire{unit0}
	case "wlm_unit_rev_gt_store":
		unit0.Revision = storeRev + 1
		units = []esrUnitItemWire{unit0}
	case "wlm_unit_bad_template":
		unit0.Spec.Template.Containers[0].Image = ""
		units = []esrUnitItemWire{unit0}
	case "wlm_unit_bad_map_key":
		unit0.Spec.Refs = []esrRefEntryWire{{Key: "$REF", Kind: "configmap", Name: "app-cfg"}}
		units = []esrUnitItemWire{unit0}
	case "wlm_unit_bad_name":
		unit0.Name = "Bad_Unit"
		units = []esrUnitItemWire{unit0}
	case "wlm_gen_mismatch":
		desired.Generation = 4
	case "wlm_spec_default_diff_runtime_class":
		desired.Spec.Template.RuntimeClass = ""
	case "wlm_spec_default_diff_restart":
		desired.Spec.Template.Restart = ""
	case "wlm_spec_default_diff_timer":
		desired.Spec.Template.StopGraceMs = nil
	case "wlm_spec_default_diff_mount_type":
		desired.Spec.Template.Containers[0].Mounts = []esrMountEntryWire{{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "", Options: []string{}}}
	case "wlm_spec_rank_nonzero":
		units = []esrUnitItemWire{}
	case "wlm_status_bad_nonzero":
		wl.HasStatus = false
	case "wlm_dup_mount_invalid_then_valid":
		wl.Spec.Template.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "cfg", Source: "", Destination: "/cfg", MountType: "bind", Options: []string{}},
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{}},
		}
	case "wlm_dup_mount_valid_then_invalid":
		wl.Spec.Template.Containers[0].Mounts = []esrMountEntryWire{
			{Key: "cfg", Source: "/etc/cfg", Destination: "/cfg", MountType: "bind", Options: []string{}},
			{Key: "cfg", Source: "", Destination: "/cfg", MountType: "bind", Options: []string{}},
		}
	default:
		if chance(rng, 25) {
			units = append(units, esrRogueUnitWire())
		}
		if chance(rng, 15) {
			tenant = pick(rng, []string{"acme", "beta", "BAD"})
		}
		if chance(rng, 15) {
			wl.Name = pick(rng, []string{"web", "api"})
		}
		if chance(rng, 20) {
			wl.Revision = pick(rng, []int64{0, 1, storeRev, storeRev + 1})
		}
		if chance(rng, 20) && len(units) > 0 {
			units[0].Revision = pick(rng, []int64{0, 1, storeRev, storeRev + 1})
		}
		if chance(rng, 20) {
			wl.Generation = int64(rng.IntN(5))
		}
		if chance(rng, 20) {
			desired.Spec.Template.Restart = pick(rng, []string{"", "onFailure", "always"})
		}
		if chance(rng, 15) {
			wl.Spec.Template = genEsrTemplate(rng)
		}
		if chance(rng, 15) {
			units = append(units, unit0)
		}
		if chance(rng, 25) {
			wl.HasStatus = false
		}
	case "wlm_uid_mismatch":
		wl.UID = esrStaleWlUID
	case "wlm_wl_missing_uid":
		wl.UID = ""
	case "wlm_unit_missing_uid":
		unit0.UID = ""
		units = []esrUnitItemWire{unit0}
	case "wlm_stale_owner_unit":
		unit0.Spec.OwnerUID = esrStaleWlUID
		units = []esrUnitItemWire{unit0}
	}

	return esrOp{
		Op: "projected_workload_matched",
		ProjWlMatch: &esrProjectedWorkloadMatchedWire{
			ExpectedTenant: expTenant,
			StoreRev:       storeRev,
			Tenant:         tenant,
			Desired:        desired,
			Workload:       wl,
			Units:          units,
		},
	}
}

func genAbsentWorkloadRankOp(rng *rand.Rand, profile string) esrOp {
	wlName := pick(rng, []string{"web", "api", "worker"})
	owner := []string{work.QualifiedWorkload, wlName}
	tmpl := defaultEsrTemplate("registry.local/app:v1")
	units := []esrUnitItemWire{}
	switch profile {
	case "awr_empty":
		units = []esrUnitItemWire{}
	case "awr_orphans_and_standalone":
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", UID: "unit-uid-0", Generation: 1, Revision: 4,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
			{
				Name: wlName + "-1", UID: "unit-uid-1", Generation: 1, Revision: 5,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: "", Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}}, HasStatus: false,
			},
			esrRogueUnitWire(),
			{
				Name: "other-0", UID: "unit-uid-other", Generation: 1, Revision: 6,
				Spec:   esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, OwnerUID: esrDefaultWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	case "awr_dup_owned_last_wins":
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", UID: "unit-uid-a", Generation: 1, Revision: 3,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}}, HasStatus: false,
			},
			{
				Name: wlName + "-0", UID: "unit-uid-b", Generation: 1, Revision: 4,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrDefaultWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	default:
		k := rng.IntN(4)
		for i := range k {
			uOwner := owner
			uName := fmt.Sprintf("%s-%d", wlName, i)
			switch rng.IntN(4) {
			case 0:
				uOwner = []string{}
				uName = fmt.Sprintf("standalone-%d", i)
			case 1:
				uOwner = []string{work.QualifiedWorkload, "other"}
				uName = fmt.Sprintf("other-%d", i)
			}
			units = append(units, esrUnitItemWire{
				Name: uName, UID: fmt.Sprintf("unit-uid-%d", i), Generation: 1, Revision: int64(1 + i),
				Spec:   esrUnitSpecWire{Owner: uOwner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			})
		}
	}
	return esrOp{
		Op: "absent_workload_rank",
		AbsentWlRank: &esrAbsentWorkloadRankWire{
			WorkloadName: wlName,
			Units:        units,
		},
	}
}

func genProjectedAbsentWorkloadMatchedOp(rng *rand.Rand, profile string) esrOp {
	wlName := pick(rng, []string{"web", "api", "worker"})
	owner := []string{work.QualifiedWorkload, wlName}
	tmpl := defaultEsrTemplate("registry.local/app:v1")
	units := []esrUnitItemWire{}
	switch profile {
	case "awm_empty_matched":
		units = []esrUnitItemWire{}
	case "awm_only_standalone_and_foreign":
		units = []esrUnitItemWire{
			esrRogueUnitWire(),
			{
				Name: "other-0", UID: "unit-uid-other", Generation: 1, Revision: 3,
				Spec:   esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, "other"}, OwnerUID: esrDefaultWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	case "awm_has_orphan_unmatched":
		units = []esrUnitItemWire{
			{
				Name: wlName + "-0", UID: "unit-uid-orphan", Generation: 1, Revision: 4,
				Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
				Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
			},
		}
	default:
		if chance(rng, 50) {
			units = []esrUnitItemWire{
				{
					Name: wlName + "-0", UID: "unit-uid-orphan", Generation: 1, Revision: 4,
					Spec:   esrUnitSpecWire{Owner: owner, OwnerUID: esrStaleWlUID, Template: cloneEsrTemplateVal(tmpl), Refs: []esrRefEntryWire{}},
					Status: esrUnitStatusWire{Phase: "running", Conditions: []esrCondWire{}}, HasStatus: true,
				},
			}
		} else {
			units = []esrUnitItemWire{esrRogueUnitWire()}
		}
	}
	return esrOp{
		Op: "projected_absent_workload_matched",
		ProjAbsentWlMatch: &esrProjectedAbsentWorkloadMatchedWire{
			WorkloadName: wlName,
			Units:        units,
		},
	}
}

func genProjectedPlacementMatchedOp(rng *rand.Rand, profile string) esrOp {
	tmpl := defaultEsrTemplate("registry.local/app:v1")
	desiredNodes := []esrNodeCandidateWire{
		{Name: "node-a", State: "ready", Evictable: false},
		{Name: "node-b", State: "not_ready", Evictable: true},
	}
	storeNodes := slices.Clone(desiredNodes)
	wlName := "web"
	healthy := esrHealthyPlacedUnitWire("web-0", wlName, "node-a", 3, tmpl, nil)
	units := []esrUnitItemWire{healthy}

	switch profile {
	case "plm_matched_with_rogue":
		units = []esrUnitItemWire{esrRogueUnitWire(), healthy}
	case "plm_matched_empty":
		desiredNodes = []esrNodeCandidateWire{}
		storeNodes = []esrNodeCandidateWire{}
		units = []esrUnitItemWire{}
	case "plm_matched_dup_owned_last_wins":
		unplaced := esrUnitItemWire{
			Name: "web-0", Generation: 1, Revision: 2,
			Spec:      esrUnitSpecWire{Owner: []string{work.QualifiedWorkload, wlName}, Template: tmpl, Refs: []esrRefEntryWire{}},
			Status:    esrUnitStatusWire{Phase: "pending", Conditions: []esrCondWire{}},
			HasStatus: false,
		}
		units = []esrUnitItemWire{unplaced, healthy}
	case "plm_nodes_order_mismatch":
		storeNodes = []esrNodeCandidateWire{desiredNodes[1], desiredNodes[0]}
	case "plm_nodes_state_mismatch":
		storeNodes[0].State = "not_ready"
	case "plm_nodes_evictable_mismatch":
		storeNodes[1].Evictable = false
	case "plm_nodes_len_mismatch":
		storeNodes = append(storeNodes, esrNodeCandidateWire{Name: "node-c", State: "ready", Evictable: false})
	case "plm_owned_spec_bad":
		healthy.Spec.Placement = nil
		units = []esrUnitItemWire{healthy}
	case "plm_owned_status_bad":
		healthy.Status.Conditions = []esrCondWire{{Name: "Scheduled", State: "true", Reason: "Placed"}}
		units = []esrUnitItemWire{healthy}
	default:
		desiredNodes = genEsrRandomNodes(rng)
		storeNodes = slices.Clone(desiredNodes)
		if chance(rng, 35) && len(storeNodes) >= 2 {
			storeNodes[0], storeNodes[1] = storeNodes[1], storeNodes[0]
		} else if chance(rng, 25) {
			storeNodes = genEsrRandomNodes(rng)
		}
		units = []esrUnitItemWire{}
		if chance(rng, 40) {
			units = append(units, esrRogueUnitWire())
		}
		if chance(rng, 70) {
			u := healthy
			if chance(rng, 40) {
				u.Spec.Placement = nil
			}
			if chance(rng, 35) {
				u.Status.Conditions = []esrCondWire{}
			}
			units = append(units, u)
		}
	}

	return esrOp{
		Op: "projected_placement_matched",
		ProjPlMatch: &esrProjectedPlacementMatchedWire{
			WorkloadName: wlName,
			DesiredNodes: desiredNodes,
			StoreNodes:   storeNodes,
			Units:        units,
		},
	}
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
// (spec/Nayutar/Esr.lean). All Layer-1 divergences (ADR 0046 D2(d) and ADR 0051 RefSourceKinds)
// are resolved, so this table must remain empty.
var esrKnownModelDivergences = []esrModelDivergence{}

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
		"wl_invalid_template_zero_containers", "wl_invalid_template_dup_order",
		"wl_invalid_template_bad_container_name", "wl_invalid_template_bad_runtime_class",
		"wl_omitted_leaf_paths_fields", "wl_invalid_mount_key", "wl_invalid_env_key", "wl_invalid_ref_key",
		"wl_stale_bad_unit_name", "wl_long_name_bad_child_unit", "wl_boundary_59b_name", "wl_boundary_251b_ok",
		"wl_dup_mount_invalid_then_valid", "wl_dup_mount_valid_then_invalid",
		"wl_dup_container_invalid_then_valid", "wl_dup_container_valid_then_invalid",
		"wl_dup_env_and_refs_last_wins", "wl_dup_cond_last_wins",
		"wl_stale_bad_foreign_unit",
		"wl_create_units", "wl_multi_container_create",
		"wl_prune_removed_container", "wl_update_runtime_class_only",
		"wl_update_order_only", "wl_runtime_class_default_equiv_noop",
		"wl_prune_retired",
		"wl_generation_zero", "wl_prune_retired_and_modified", "wl_dup_mount_shadowed_options_apply",
		"wl_update_apply", "wl_delete_surplus", "wl_converged_noop", "wl_settled_status_update",
		"wl_device_create", "wl_device_remove_request", "wl_device_remove_topology",
		"wl_device_remove_inner_field", "wl_device_additive_update", "wl_device_invalid_key",
		"wl_replace_container_same_order", "wl_replace_container_one_to_two", "wl_device_and_topology_replace",
		"wl_absent_parent_orphan_gc", "wl_absent_parent_empty",
		"wl_stale_uid_orphan_gc_and_suppress_create", "wl_stale_and_surplus_and_live",
		"wl_missing_uid_error", "wl_name_mismatch_error",
	}
	plProfiles := []string{
		"pl_invalid_tenant", "pl_invalid_name", "pl_invalid_name_underscore", "pl_invalid_name_empty", "pl_invalid_name_too_long",
		"pl_unplaced_placed", "pl_unplaced_unschedulable",
		"pl_healthy_noop", "pl_not_ready_kept", "pl_evicted_reassign", "pl_evicted_prune", "pl_missing_node",
		"pl_dup_cond_last_wins",
		"pl_cordoned_skip", "pl_cordoned_unschedulable", "pl_cordoned_kept",
		"pl_unplaced_with_devices", "pl_unplaced_with_devices_settled",
		"pl_evicted_with_devices_prune", "pl_healthy_with_devices_kept",
		"pl_healthy_with_devices_and_topology_kept",
		"pl_device_missing_alloc", "pl_device_for_node_mismatch", "pl_device_stale_for_request",
		"pl_device_topology_missing", "pl_device_topology_different", "pl_device_topology_extra",
		"pl_device_orphan_with_remaining", "pl_device_orphan_with_remaining_and_topology",
		"pl_non_device_with_orphans", "pl_non_device_with_for_topology",
		"pl_non_device_with_orphans_and_for_topology", "pl_evicted_non_device_with_orphans",
	}
	scopeProfiles := []string{
		"scope_sys_read_ok", "scope_sys_write_denied", "scope_sys_unlisted_denied",
		"scope_sys_health_read_ok", "scope_sys_health_write_denied", "scope_sys_health_unlisted_denied",
		"scope_tenant_denied", "scope_primary_read_ok", "scope_non_primary_list_denied",
		"scope_ref_proof_ok", "scope_ref_proof_unit_source",
		"scope_custom_ref_source_ok", "scope_custom_ref_source_not_listed", "scope_custom_ref_source_not_primary", "scope_ref_proof_placement_denied",
		"scope_ref_proof_missing", "scope_ref_proof_no_backref", "scope_ref_proof_no_spec_ref",
		"scope_ref_proof_non_primary_source", "scope_ref_proof_bad_source_name", "scope_ref_proof_bad_source_name_no_backref",
		"scope_ref_proof_bad_source_group", "scope_ref_proof_bad_source_kind",
		"scope_spec_apply_ok", "scope_leaf_empty_seg", "scope_leaf_dollar_seg", "scope_leaf_ctrl_seg",
		"scope_leaf_meta_label_dollar_seg", "scope_leaf_dollar_seg_outside_rule",
		"scope_leaf_max_depth_ok", "scope_leaf_max_depth_exceeded",
		"scope_spec_apply_cross_denied", "scope_pl_cross_denied",
		"scope_wl_devices_ok", "scope_wl_device_topology_ok",
		"scope_wl_owner_uid_ok", "scope_pl_owner_uid_denied",
		"scope_wl_apply_exact_ok", "scope_wl_apply_exact_empty_denied",
		"scope_wl_prune_denied", "scope_wl_apply_exact_cross_denied",
		"scope_apply_exact_no_del_rule_denied", "scope_apply_exact_mixed_del_rule_ok",
		"scope_pl_apply_exact_ok", "scope_pl_apply_exact_empty_denied", "scope_pl_apply_exact_cross_denied",
		"scope_node_read_ok", "scope_node_sys_denied", "scope_node_spec_denied", "scope_node_update_status_denied",
		"scope_node_patch_all_7_ok", "scope_node_patch_scheduled_denied", "scope_node_patch_evicted_denied",
		"scope_node_patch_with_test_paths_ok", "scope_patch_test_paths_only_denied", "scope_patch_empty_status_paths_denied",
		"scope_test_paths_on_update_status_denied", "scope_test_paths_on_apply_denied",
		"scope_test_paths_on_get_denied", "scope_test_paths_on_sys_read_denied",
		"scope_test_paths_non_primary_denied", "scope_status_only_non_primary_ok",
		"scope_test_paths_dotdot_denied", "scope_test_paths_dot_denied", "scope_test_paths_slash_denied",
		"scope_test_paths_root_only_denied", "scope_test_paths_bad_root_denied", "scope_test_paths_dollar_denied",
		"scope_test_paths_max_depth_ok", "scope_test_paths_max_depth_exceeded",
		"scope_status_path_root_only_denied", "scope_status_path_dotdot_denied",
		"scope_status_path_slash_denied", "scope_status_path_non_status_root_denied",
		"scope_pl_devices_denied", "scope_pl_device_topology_denied",
		"scope_pl_placement_devices_ok", "scope_wl_placement_devices_denied",
		"scope_spec_apply_empty_denied", "scope_spec_prune_ok", "scope_spec_prune_no_del_denied",
		"scope_spec_status_path_denied", "scope_status_patch_ok", "scope_status_patch_denied",
		"scope_status_empty_prefix_denied",
		"scope_dup_gk_own_deny_then_allow", "scope_dup_gk_own_allow_then_deny",
		"scope_dup_gk_status_deny_then_allow", "scope_dup_gk_status_allow_then_deny",
		"scope_boundary_59b_idx999_ok", "scope_boundary_250b_idx99_ok", "scope_boundary_250b_idx100_denied",
	}
	disjProfiles := []string{
		"disj_canonical", "disj_canonical_pl_wl",
		"disj_canonical_wl_node", "disj_canonical_node_wl",
		"disj_canonical_pl_node", "disj_canonical_node_pl",
		"disj_apply_exact_overlap_spec", "disj_apply_exact_disjoint_spec",
		"disj_double_delete", "disj_overlap_spec",
		"disj_root_overlap", "disj_status_disjoint", "disj_status_overlap",
		"disj_status_empty_prefix_vs_placement", "disj_status_empty_prefix_vs_empty_prefix",
		"disj_dup_gk_own_last_wins_disjoint", "disj_dup_gk_own_last_wins_overlap",
		"disj_dup_gk_status_last_wins_disjoint", "disj_dup_gk_status_last_wins_overlap",
	}
	wlRankProfiles := []string{
		"wlr_empty_zero_replicas", "wlr_empty_missing_units", "wlr_converged_with_rogue",
		"wlr_retired_and_surplus", "wlr_retired_shadowed_mount_opts", "wlr_foreign_colliding_unit_name",
		"wlr_dup_owned_last_wins", "wlr_dup_owned_then_foreign", "wlr_status_bad_extra_cond",
		"wlr_status_settled_pending_unit", "wlr_partial_ready_missing_slot0", "wlr_invalid_tenant_and_name",
		"wlr_mismatched_wl_and_desired_name", "wlr_spec_differs_from_desired",
		"wlr_leaf_diff_extra_mount_default_bind", "wlr_leaf_diff_container_replace",
		"wlr_leaf_diff_opaque_devices", "wlr_leaf_diff_dup_keys_last_wins",
		"wlr_stale_owner_uid",
	}
	plRankProfiles := []string{
		"plr_empty", "plr_all_healthy", "plr_includes_rogue_unowned",
		"plr_unplaced_unschedulable", "plr_unplaced_unschedulable_bad_status",
		"plr_evict_reassign_settled_status", "plr_evict_prune_settled_status",
		"plr_not_ready_non_evictable", "plr_empty_placement_node",
		"plr_dup_nodes_first_wins", "plr_dup_units_counted_twice", "plr_invalid_unit_name",
		"plr_device_current_healthy", "plr_device_stale_d2", "plr_device_orphan_d3", "plr_non_device_stale_topology_d3",
		"plr_evict_devices_measure_3", "plr_evict_devices_after_prune_measure_2", "plr_evict_devices_after_apply_measure_0",
	}
	wlMatchedProfiles := []string{
		"wlm_matched_with_rogue", "wlm_matched_map_order_and_dup_keys",
		"wlm_matched_rev_boundaries", "wlm_matched_name_len_59", "wlm_matched_pending_reconciling",
		"wlm_wf_replicas_1000_unmatched", "wlm_bad_replicas_1001", "wlm_bad_name_len_60",
		"wlm_bad_expected_tenant", "wlm_bad_expected_name", "wlm_tenant_mismatch",
		"wlm_wl_name_mismatch", "wlm_store_rev_zero", "wlm_wl_rev_zero", "wlm_wl_rev_gt_store",
		"wlm_wl_bad_template", "wlm_wl_dup_order", "wlm_wl_bad_map_key", "wlm_dup_owned_unit_name",
		"wlm_unit_rev_zero", "wlm_unit_rev_gt_store", "wlm_unit_bad_template",
		"wlm_unit_bad_map_key", "wlm_unit_bad_name", "wlm_gen_mismatch",
		"wlm_spec_default_diff_runtime_class", "wlm_spec_default_diff_restart", "wlm_spec_default_diff_timer", "wlm_spec_default_diff_mount_type",
		"wlm_spec_rank_nonzero", "wlm_status_bad_nonzero",
		"wlm_dup_mount_invalid_then_valid", "wlm_dup_mount_valid_then_invalid",
		"wlm_uid_mismatch", "wlm_wl_missing_uid", "wlm_unit_missing_uid", "wlm_stale_owner_unit",
	}
	plMatchedProfiles := []string{
		"plm_matched_with_rogue", "plm_matched_empty", "plm_matched_dup_owned_last_wins",
		"plm_nodes_order_mismatch", "plm_nodes_state_mismatch", "plm_nodes_evictable_mismatch",
		"plm_nodes_len_mismatch", "plm_owned_spec_bad", "plm_owned_status_bad",
	}
	absWlRankProfiles := []string{
		"awr_empty", "awr_orphans_and_standalone", "awr_dup_owned_last_wins",
	}
	absWlMatchedProfiles := []string{
		"awm_empty_matched", "awm_only_standalone_and_foreign", "awm_has_orphan_unmatched",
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
			for _, p := range wlRankProfiles {
				ops = appendIfAllowed(ops, genWorkloadRankOp(rng, p))
			}
			for _, p := range plRankProfiles {
				ops = appendIfAllowed(ops, genPlacementRankOp(rng, p))
			}
			for _, p := range wlMatchedProfiles {
				ops = appendIfAllowed(ops, genProjectedWorkloadMatchedOp(rng, p))
			}
			for _, p := range plMatchedProfiles {
				ops = appendIfAllowed(ops, genProjectedPlacementMatchedOp(rng, p))
			}
			for _, p := range absWlRankProfiles {
				ops = appendIfAllowed(ops, genAbsentWorkloadRankOp(rng, p))
			}
			for _, p := range absWlMatchedProfiles {
				ops = appendIfAllowed(ops, genProjectedAbsentWorkloadMatchedOp(rng, p))
			}
		default:
			numOps := 6 + rng.IntN(10)
			for len(ops) < numOps {
				roll := rng.IntN(100)
				var op esrOp
				switch {
				case roll < 22:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, wlProfiles)
					}
					op = genWorkloadOp(rng, prof)
				case roll < 42:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, plProfiles)
					}
					op = genPlacementOp(rng, prof)
				case roll < 54:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, scopeProfiles)
					}
					op = genInScopeOp(rng, prof)
				case roll < 60:
					op = genScopesDisjointOp(rng, "random")
				case roll < 64:
					op = esrOp{Op: "decide_retry", ErrorClass: pick(rng, esrErrorClasses)}
				case roll < 72:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, wlRankProfiles)
					}
					op = genWorkloadRankOp(rng, prof)
				case roll < 80:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, plRankProfiles)
					}
					op = genPlacementRankOp(rng, prof)
				case roll < 87:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, wlMatchedProfiles)
					}
					op = genProjectedWorkloadMatchedOp(rng, prof)
				case roll < 92:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, plMatchedProfiles)
					}
					op = genProjectedPlacementMatchedOp(rng, prof)
				case roll < 96:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, absWlRankProfiles)
					}
					op = genAbsentWorkloadRankOp(rng, prof)
				default:
					prof := "random"
					if chance(rng, 35) {
						prof = pick(rng, absWlMatchedProfiles)
					}
					op = genProjectedAbsentWorkloadMatchedOp(rng, prof)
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
	wlUseApplyInsteadOfApplyExact            bool
	wlUsePruneInsteadOfApplyExact            bool
	wlSkipSurplusDelete                      bool
	wlZeroExpectedRevOnUpdate                bool
	wlDropStatusUpdate                       bool
	wlCountPendingAsReady                    bool
	wlCorruptErrorClass                      bool
	wlCorruptTemplateImage                   bool
	wlDropTemplateCommand                    bool
	wlDropTemplateArgs                       bool
	wlDropTemplateEnv                        bool
	wlDropTemplateMounts                     bool
	wlCorruptTemplateMountDest               bool
	wlDropTemplateWorkingDir                 bool
	wlDropTemplateRestart                    bool
	wlDropTemplateStopGrace                  bool
	wlDropTemplateBackoffBase                bool
	wlDropTemplateBackoffMax                 bool
	wlDropTemplateBackoffReset               bool
	wlDropUnitRefs                           bool
	wlDropLeafPath                           bool
	wlDropStatusPath                         bool
	wlEmitObsGenOnGenZero                    bool
	wlShadowedMountOptionTriggersPrune       bool
	wlIgnoreRemovedContainerNoPrune          bool
	wlIgnoreRuntimeClassEquiv                bool
	wlIgnoreContainerOrderEquiv              bool
	wlAcceptDuplicateOrder                   bool
	wlSkipAbsentParentGC                     bool
	wlOrphanGCDeletesMatchingUID             bool
	wlOrphanGCDeletesStandaloneUnit          bool
	wlSkipStaleUIDOrphanGC                   bool
	wlDropExpectedUIDOnDelete                bool
	wlDropUnitOwnerUID                       bool
	plPickMaxLexNode                         bool
	plKeepEpochOneOnReassign                 bool
	plEvictNotReadyNonEvictable              bool
	plIgnoreCordon                           bool
	plIgnoreDevicesGuard                     bool
	plDropUnschedulableStatus                bool
	plSkipPruneWhenNoReplacement             bool
	plCorruptErrorClass                      bool
	plDropLeafPath                           bool
	plDropStatusPath                         bool
	inScopeAllowSysWrite                     bool
	inScopeIgnoreMissingRefProof             bool
	inScopeIgnoreRefSourceKinds              bool
	inScopeAllowWrongStatusPrefix            bool
	inScopeTreatEmptyStatusPrefixAsWildcard  bool
	inScopeFirstWinsOwnershipGK              bool
	inScopeFirstWinsStatusGK                 bool
	inScopeDropDeviceTopologyRule            bool
	inScopeAllowTestPathsOnlyPatchStatus     bool
	inScopeAllowTestPathsNonPatchStatus      bool
	inScopeIgnoreTestPathsPrimaryKind        bool
	inScopeAllowApplyExactWithoutDeleteRule  bool
	inScopeIgnoreStatusMutationPathCheck     bool
	disjointAllowDoubleDelete                bool
	disjointTreatEmptyStatusPrefixAsWildcard bool
	disjointFirstWinsOwnershipGK             bool
	disjointFirstWinsStatusGK                bool
	disjointIgnoreApplyExactOverlap          bool
	retryOwnershipConflict                   bool
	wlRankDropRetiredTerm                    bool
	wlRankCoarseInsteadOfLeafDiff            bool
	wlRankIncludeUnowned                     bool
	wlRankIgnoreStatusBad                    bool
	wlRankDropStatusFromTotal                bool
	wlRankProjectStatusByDesiredName         bool
	wlRankIgnoreStaleOwnerUID                bool
	plRankFilterOwnedOnly                    bool
	plRankUnweightedSpec                     bool
	plRankDropEvictDevicesFromMeasure        bool
	plRankIgnoreStatus                       bool
	plRankDropStatusFromTotal                bool
	wlMatchedSkipDupOwnedCheck               bool
	wlMatchedUseTemplateEquivalent           bool
	wlMatchedIgnoreGeneration                bool
	wlMatchedIgnoreUID                       bool
	wlMatchedAllowNameLen60                  bool
	wlMatchedRejectRogue                     bool
	plMatchedIgnoreNodeOrder                 bool
	plMatchedIncludeUnowned                  bool
	plMatchedIgnoreStatus                    bool
	absWlRankIgnoreOrphans                   bool
	absWlRankCountStandalone                 bool
	absWlMatchedIgnoreOrphans                bool
	absWlMatchedRejectStandalone             bool
}

func esrUnitHasShadowedMountOption(u esrUnitItemWire, desired []esrContainerEntryWire) bool {
	desiredByName := make(map[string]esrContainerEntryWire, len(desired))
	for _, dc := range desired {
		desiredByName[dc.Name] = dc
	}
	unitByName := make(map[string]esrContainerEntryWire, len(u.Spec.Template.Containers))
	for _, uc := range u.Spec.Template.Containers {
		unitByName[uc.Name] = uc
	}
	for name, uc := range unitByName {
		dc, ok := desiredByName[name]
		if !ok {
			continue
		}
		desiredOptsEmpty := make(map[string]bool, len(dc.Mounts))
		for _, dm := range dc.Mounts {
			desiredOptsEmpty[dm.Key] = len(dm.Options) == 0
		}
		seenWithOpts := make(map[string]bool, len(uc.Mounts))
		lastOptsEmpty := make(map[string]bool, len(uc.Mounts))
		for _, cm := range uc.Mounts {
			if len(cm.Options) > 0 {
				seenWithOpts[cm.Key] = true
			}
			lastOptsEmpty[cm.Key] = len(cm.Options) == 0
		}
		for k := range seenWithOpts {
			if lastOptsEmpty[k] && desiredOptsEmpty[k] {
				return true
			}
		}
	}
	return false
}

func esrHasRemovedContainer(desired, current map[string]work.ContainerSpec) bool {
	for name := range current {
		if _, ok := desired[name]; !ok {
			return true
		}
	}
	return false
}

func esrHasDuplicateContainerOrder(containers map[string]work.ContainerSpec) bool {
	seen := make(map[int64]struct{}, len(containers))
	for _, c := range containers {
		if _, dup := seen[c.Order]; dup {
			return true
		}
		seen[c.Order] = struct{}{}
	}
	return false
}

func esrCoarseWorkloadSpecRank(desired controller.DesiredWorkload, units []controller.UnitItem) int {
	owned := controller.CollectOwnedUnits(desired.Name, units)
	byName := make(map[string]controller.UnitItem, len(owned))
	for _, u := range owned {
		byName[u.Name] = u
	}
	replicas := int(max(desired.Spec.Replicas, 0))
	desiredNames := make(map[string]struct{}, replicas)
	singleDesired := desired
	singleDesired.Spec.Replicas = 1
	bad := 0
	for i := range replicas {
		name := controller.UnitName(desired.Name, i)
		desiredNames[name] = struct{}{}
		u, ok := byName[name]
		if !ok {
			bad++
			continue
		}
		uCopy := u
		uCopy.Name = controller.UnitName(desired.Name, 0)
		if controller.WorkloadSpecRank(singleDesired, []controller.UnitItem{uCopy}) > 0 {
			bad++
		}
	}
	surplus := 0
	for _, u := range owned {
		if _, ok := desiredNames[u.Name]; !ok {
			surplus++
		}
	}
	return 2 * (bad + surplus)
}

func esrHasEmptyPath(ps []ownership.Path) bool {
	for _, p := range ps {
		if len(p) == 0 {
			return true
		}
	}
	return false
}

func esrScopeWireHasEmptyStatusPrefix(w esrScopeWire) bool {
	last := make(map[esrGroupKindWire][][]string, len(w.StatusPrefixes))
	for _, e := range w.StatusPrefixes {
		last[esrGroupKindWire{Group: e.Group, Kind: e.Kind}] = e.Prefixes
	}
	for _, pfxs := range last {
		for _, p := range pfxs {
			if len(p) == 0 {
				return true
			}
		}
	}
	return false
}

func esrScopeWireHasDupGroupKind(w esrScopeWire) bool {
	seenOwn := make(map[esrGroupKindWire]bool, len(w.OwnershipScopes))
	for _, e := range w.OwnershipScopes {
		gk := esrGroupKindWire{Group: e.Group, Kind: e.Kind}
		if seenOwn[gk] {
			return true
		}
		seenOwn[gk] = true
	}
	seenSt := make(map[esrGroupKindWire]bool, len(w.StatusPrefixes))
	for _, e := range w.StatusPrefixes {
		gk := esrGroupKindWire{Group: e.Group, Kind: e.Kind}
		if seenSt[gk] {
			return true
		}
		seenSt[gk] = true
	}
	return false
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
		!hooks.wlDropUnitRefs &&
		!hooks.wlDropUnitOwnerUID {
		return nil
	}
	us, err := work.DecodeUnitSpec(*a.Spec)
	if err != nil {
		return err
	}
	if hooks.wlCorruptTemplateImage {
		for name, c := range us.Containers {
			c.Image += ":mut"
			us.Containers[name] = c
		}
	}
	if hooks.wlDropTemplateCommand {
		for name, c := range us.Containers {
			c.Command = nil
			us.Containers[name] = c
		}
	}
	if hooks.wlDropTemplateArgs {
		for name, c := range us.Containers {
			c.Args = nil
			us.Containers[name] = c
		}
	}
	if hooks.wlDropTemplateEnv {
		for name, c := range us.Containers {
			c.Env = nil
			us.Containers[name] = c
		}
	}
	if hooks.wlDropTemplateMounts {
		for name, c := range us.Containers {
			c.Mounts = nil
			us.Containers[name] = c
		}
	}
	if hooks.wlCorruptTemplateMountDest {
		for name, c := range us.Containers {
			for k, m := range c.Mounts {
				m.Destination += "/mut"
				c.Mounts[k] = m
			}
			us.Containers[name] = c
		}
	}
	if hooks.wlDropTemplateWorkingDir {
		for name, c := range us.Containers {
			c.WorkingDir = ""
			us.Containers[name] = c
		}
	}
	if hooks.wlDropTemplateRestart {
		us.Restart = ""
	}
	if hooks.wlDropTemplateStopGrace {
		us.StopGraceMs = nil
	}
	if hooks.wlDropTemplateBackoffBase {
		us.BackoffBaseMs = nil
	}
	if hooks.wlDropTemplateBackoffMax {
		us.BackoffMaxMs = nil
	}
	if hooks.wlDropTemplateBackoffReset {
		us.BackoffResetMs = nil
	}
	if hooks.wlDropUnitRefs {
		us.Refs = nil
	}
	if hooks.wlDropUnitOwnerUID {
		us.OwnerUID = ""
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
			if hooks.wlIgnoreRuntimeClassEquiv && snap.Workload != nil {
				for idx := range snap.Units {
					snap.Units[idx].Spec.RuntimeClass = snap.Workload.Spec.Template.RuntimeClass
				}
			}
			if hooks.wlIgnoreContainerOrderEquiv && snap.Workload != nil {
				for idx := range snap.Units {
					for name, uc := range snap.Units[idx].Spec.Containers {
						if dc, ok := snap.Workload.Spec.Template.Containers[name]; ok {
							uc.Order = dc.Order
							snap.Units[idx].Spec.Containers[name] = uc
						}
					}
				}
			}
			if hooks.wlAcceptDuplicateOrder && snap.Workload != nil && esrHasDuplicateContainerOrder(snap.Workload.Spec.Template.Containers) {
				names := make([]string, 0, len(snap.Workload.Spec.Template.Containers))
				for name := range snap.Workload.Spec.Template.Containers {
					names = append(names, name)
				}
				slices.Sort(names)
				for idx, name := range names {
					c := snap.Workload.Spec.Template.Containers[name]
					c.Order = int64(idx+1) * 10
					snap.Workload.Spec.Template.Containers[name] = c
				}
			}
			if hooks.wlOrphanGCDeletesMatchingUID && snap.Workload != nil {
				ownerRef := lkal.Ref{work.QualifiedWorkload, snap.WorkloadName}
				for idx := range snap.Units {
					if slices.Equal(snap.Units[idx].Spec.Owner, ownerRef) && snap.Units[idx].Spec.OwnerUID == snap.Workload.UID {
						snap.Units[idx].Spec.OwnerUID = ""
					}
				}
			}
			if hooks.wlOrphanGCDeletesStandaloneUnit {
				ownerRef := lkal.Ref{work.QualifiedWorkload, snap.WorkloadName}
				for idx := range snap.Units {
					if len(snap.Units[idx].Spec.Owner) == 0 {
						snap.Units[idx].Spec.Owner = ownerRef
						snap.Units[idx].Spec.OwnerUID = ""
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
			ownedUnits := make(map[string]controller.UnitItem, len(snap.Units))
			ownerRef := lkal.Ref{work.QualifiedWorkload, snap.WorkloadName}
			for _, u := range snap.Units {
				if slices.Equal(u.Spec.Owner, ownerRef) {
					ownedUnits[u.Name] = u
				}
			}
			wireActs := make([]esrActionWire, 0, len(acts))
			for _, a := range acts {
				if hooks.wlSkipSurplusDelete && a.Kind == controller.ActionDelete {
					continue
				}
				if hooks.wlSkipAbsentParentGC && snap.Workload == nil && a.Kind == controller.ActionDeleteOrphan {
					continue
				}
				if hooks.wlSkipStaleUIDOrphanGC && snap.Workload != nil && a.Kind == controller.ActionDeleteOrphan {
					continue
				}
				if hooks.wlDropExpectedUIDOnDelete && (a.Kind == controller.ActionDelete || a.Kind == controller.ActionDeleteOrphan) {
					a.ExpectedUID = ""
				}
				if hooks.wlDropStatusUpdate && a.Kind == controller.ActionUpdateStatus {
					continue
				}
				if hooks.wlUseApplyInsteadOfApplyExact && a.Kind == controller.ActionApplyExact {
					a.Kind = controller.ActionApply
				}
				if hooks.wlUsePruneInsteadOfApplyExact && a.Kind == controller.ActionApplyExact {
					a.Kind = controller.ActionPrune
				}
				if hooks.wlIgnoreRemovedContainerNoPrune && snap.Workload != nil && a.Kind == controller.ActionApplyExact {
					if existing, ok := ownedUnits[a.Object.Name]; ok && esrHasRemovedContainer(snap.Workload.Spec.Template.Containers, existing.Spec.Containers) {
						a.Kind = controller.ActionApply
					}
				}
				if hooks.wlShadowedMountOptionTriggersPrune && op.WorkloadSnap.Workload != nil && a.Kind == controller.ActionApplyExact && a.ExpectedRev > 0 {
					for _, uw := range op.WorkloadSnap.Units {
						if uw.Name == a.Object.Name && esrUnitHasShadowedMountOption(uw, op.WorkloadSnap.Workload.Spec.Template.Containers) {
							a.Kind = controller.ActionPrune
							break
						}
					}
				}
				if hooks.wlZeroExpectedRevOnUpdate && (a.Kind == controller.ActionApply || a.Kind == controller.ActionApplyExact) && a.ExpectedRev > 0 {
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
				if hooks.wlEmitObsGenOnGenZero && snap.Workload != nil && a.Kind == controller.ActionUpdateStatus && snap.Workload.Generation == 0 {
					wa.StatusPaths = append(wa.StatusPaths, []string{"status", "observedGeneration"})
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
			if hooks.plIgnoreCordon {
				for idx := range snap.Nodes {
					snap.Nodes[idx].Cordoned = false
				}
			}
			if hooks.plIgnoreDevicesGuard {
				snap.Unit.Spec.Devices = lkal.Record{}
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
			sc, err := toControllerScopeWithMode(*op.Scope, hooks.inScopeFirstWinsOwnershipGK, hooks.inScopeFirstWinsStatusGK)
			if err != nil {
				return esrResult{}, err
			}
			req, err := toControllerRequest(*op.Request)
			if err != nil {
				return esrResult{}, err
			}
			if hooks.inScopeDropDeviceTopologyRule && op.Scope.Preset == "workload" {
				unitGK := controller.GroupKind{Group: work.GroupWork, Kind: work.KindUnit}
				if origScope, exists := sc.OwnershipScopes[unitGK]; exists {
					origRules := origScope.Rules()
					filtered := make([]ownership.Rule, 0, len(origRules))
					for _, r := range origRules {
						if r.Prefix.Equal(ownership.Path{"spec", "deviceTopology"}) {
							continue
						}
						filtered = append(filtered, r)
					}
					sc.OwnershipScopes[unitGK] = ownership.MustNewScope(filtered...)
				}
			}
			ok := controller.InScope(sc, req) == nil
			if hooks.inScopeAllowSysWrite && req.SysResource != "" && req.Verb.IsWrite() && slices.Contains(sc.ReadOnlySys, req.SysResource) {
				ok = true
			}
			if hooks.inScopeIgnoreMissingRefProof && req.Verb == controller.VerbGet && req.RefProof == nil && req.Tenant != "" && slices.Contains(sc.Tenants, req.Tenant) {
				ok = true
			}
			if hooks.inScopeIgnoreRefSourceKinds && !ok && req.RefProof != nil {
				alt := sc.Clone()
				alt.RefSourceKinds = slices.Clone(alt.PrimaryKinds)
				ok = controller.InScope(alt, req) == nil
			}
			if hooks.inScopeAllowWrongStatusPrefix && req.Entrance == controller.EntranceStatus && req.Verb == controller.VerbPatchStatus && slices.Contains(sc.Tenants, req.Tenant) {
				ok = true
			}
			if hooks.inScopeTreatEmptyStatusPrefixAsWildcard && !ok && req.Entrance == controller.EntranceStatus && len(req.StatusPaths) > 0 {
				gk := controller.GroupKind{Group: req.Object.Group, Kind: req.Object.Kind}
				if esrHasEmptyPath(sc.StatusPrefixes[gk]) {
					ok = true
				}
			}
			if hooks.inScopeAllowTestPathsOnlyPatchStatus && !ok && req.Entrance == controller.EntranceStatus && req.Verb == controller.VerbPatchStatus && len(req.StatusPaths) == 0 && len(req.TestPaths) > 0 && slices.Contains(sc.Tenants, req.Tenant) {
				ok = true
			}
			if hooks.inScopeAllowTestPathsNonPatchStatus && !ok && req.Verb != controller.VerbPatchStatus && len(req.TestPaths) > 0 {
				altReq := req
				altReq.TestPaths = nil
				ok = controller.InScope(sc, altReq) == nil
			}
			if hooks.inScopeIgnoreTestPathsPrimaryKind && !ok && req.Verb == controller.VerbPatchStatus && len(req.TestPaths) > 0 {
				alt := sc.Clone()
				alt.PrimaryKinds = append(alt.PrimaryKinds, controller.GroupKind{Group: req.Object.Group, Kind: req.Object.Kind})
				ok = controller.InScope(alt, req) == nil
			}
			if hooks.inScopeAllowApplyExactWithoutDeleteRule && !ok && req.Entrance == controller.EntranceSpec && req.Verb == controller.VerbApplyExact && len(req.LeafPaths) > 0 {
				wantPerm := controller.WritePerm{Group: req.Object.Group, Kind: req.Object.Kind, Entrance: controller.EntranceSpec, Verb: controller.VerbApplyExact}
				if slices.Contains(sc.Writes, wantPerm) {
					alt := sc.Clone()
					alt.Writes = append(alt.Writes, controller.WritePerm{Group: req.Object.Group, Kind: req.Object.Kind, Entrance: controller.EntranceSpec, Verb: controller.VerbApply})
					altReq := req
					altReq.Verb = controller.VerbApply
					ok = controller.InScope(alt, altReq) == nil
				}
			}
			if hooks.inScopeIgnoreStatusMutationPathCheck && !ok && req.Entrance == controller.EntranceStatus && req.Verb == controller.VerbPatchStatus && len(req.StatusPaths) > 0 && slices.Contains(sc.Tenants, req.Tenant) {
				for _, sp := range req.StatusPaths {
					if len(sp) < 2 || sp[0] != "status" {
						ok = true
						break
					}
				}
			}
			steps[i] = esrStep{Op: op.Op, OK: ok, Disposition: "", Actions: []esrActionWire{}}
		case "scopes_disjoint":
			scA, err := toControllerScopeWithMode(*op.ScopeA, hooks.disjointFirstWinsOwnershipGK, hooks.disjointFirstWinsStatusGK)
			if err != nil {
				return esrResult{}, err
			}
			scB, err := toControllerScopeWithMode(*op.ScopeB, hooks.disjointFirstWinsOwnershipGK, hooks.disjointFirstWinsStatusGK)
			if err != nil {
				return esrResult{}, err
			}
			ok := controller.ScopesDisjoint(scA, scB)
			if hooks.disjointAllowDoubleDelete && !ok && len(scA.Writes) == 1 && len(scB.Writes) == 1 &&
				scA.Writes[0].Verb == controller.VerbDelete && scB.Writes[0].Verb == controller.VerbDelete {
				ok = true
			}
			if hooks.disjointTreatEmptyStatusPrefixAsWildcard && ok {
				for gk, pa := range scA.StatusPrefixes {
					if pb, hasB := scB.StatusPrefixes[gk]; hasB && (esrHasEmptyPath(pa) || esrHasEmptyPath(pb)) {
						ok = false
						break
					}
				}
			}
			if hooks.disjointIgnoreApplyExactOverlap && !ok {
				stripApplyExact := func(s controller.ControllerScope) (controller.ControllerScope, bool) {
					c := s.Clone()
					kept := make([]controller.WritePerm, 0, len(c.Writes))
					removed := false
					for _, wp := range c.Writes {
						if wp.Verb == controller.VerbApplyExact {
							removed = true
							continue
						}
						kept = append(kept, wp)
					}
					c.Writes = kept
					return c, removed
				}
				a2, ra := stripApplyExact(scA)
				b2, rb := stripApplyExact(scB)
				if ra || rb {
					ok = controller.ScopesDisjoint(a2, b2)
				}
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
		case "workload_rank":
			w := *op.WorkloadRank
			desired := toControllerDesiredWorkload(w.Desired)
			wl := toControllerWorkloadItem(w.Workload)
			units := toControllerUnitItems(w.Units)
			if hooks.wlRankIgnoreStaleOwnerUID {
				ownerRef := lkal.Ref{work.QualifiedWorkload, desired.Name}
				for idx := range units {
					if slices.Equal(units[idx].Spec.Owner, ownerRef) && units[idx].Spec.OwnerUID != desired.UID {
						units[idx].Spec.OwnerUID = desired.UID
					}
				}
			}
			specRank := controller.WorkloadSpecRank(desired, units)
			statusBad := controller.WorkloadStatusBad(w.Tenant, wl, units)
			totalRank := controller.WorkloadRank(w.Tenant, desired, wl, units)
			if hooks.wlRankDropRetiredTerm && specRank >= 4 {
				specRank -= 2
				totalRank = specRank + statusBad
			}
			if hooks.wlRankCoarseInsteadOfLeafDiff {
				specRank = esrCoarseWorkloadSpecRank(desired, units)
				totalRank = specRank + statusBad
			}
			if hooks.wlRankIncludeUnowned {
				for _, u := range units {
					if len(u.Spec.Owner) == 0 {
						specRank += 2
						totalRank += 2
					}
				}
			}
			if hooks.wlRankIgnoreStatusBad {
				statusBad = 0
			}
			if hooks.wlRankDropStatusFromTotal {
				totalRank = specRank
			}
			if hooks.wlRankProjectStatusByDesiredName {
				projected := controller.CollectOwnedUnits(desired.Name, units)
				statusBad = controller.WorkloadStatusBad(w.Tenant, wl, projected)
				totalRank = specRank + statusBad
			}
			steps[i] = esrStep{
				Op:                op.Op,
				OK:                true,
				WorkloadSpecRank:  specRank,
				WorkloadStatusBad: statusBad,
				WorkloadRank:      totalRank,
			}
		case "placement_rank":
			p := *op.PlaceRank
			nodes, err := toControllerNodeCandidates(p.Nodes)
			if err != nil {
				return esrResult{}, err
			}
			units := toControllerUnitItems(p.Units)
			if hooks.plRankFilterOwnedOnly {
				filtered := make([]controller.UnitItem, 0, len(units))
				for _, u := range units {
					if len(u.Spec.Owner) > 0 {
						filtered = append(filtered, u)
					}
				}
				units = filtered
			}
			specRank := controller.PlacementSpecRank(nodes, units)
			specMeasure := controller.PlacementSpecMeasure(nodes, units)
			statusRank := controller.PlacementStatusRank(nodes, units)
			totalRank := controller.PlacementRank(nodes, units)
			if hooks.plRankUnweightedSpec {
				specRank /= 2
			}
			if hooks.plRankDropEvictDevicesFromMeasure {
				specMeasure = specRank
			}
			if hooks.plRankIgnoreStatus {
				statusRank = 0
			}
			if hooks.plRankDropStatusFromTotal {
				totalRank = specRank
			}
			steps[i] = esrStep{
				Op:                   op.Op,
				OK:                   true,
				PlacementSpecRank:    specRank,
				PlacementSpecMeasure: specMeasure,
				PlacementStatusRank:  statusRank,
				PlacementRank:        totalRank,
			}
		case "projected_workload_matched":
			m := *op.ProjWlMatch
			desired := toControllerDesiredWorkload(m.Desired)
			wl := toControllerWorkloadItem(m.Workload)
			units := toControllerUnitItems(m.Units)
			wfUnits := units
			if hooks.wlMatchedSkipDupOwnedCheck {
				wfUnits = controller.CollectOwnedUnits(desired.Name, units)
			}
			wf := controller.ProjectedWorkloadStoreWellFormed(m.ExpectedTenant, desired.Name, m.StoreRev, m.Tenant, wl, wfUnits)
			if hooks.wlMatchedAllowNameLen60 && !wf && len(desired.Name) == 60 {
				short := desired.Name[:59]
				wlCopy := wl
				if wlCopy.Name == desired.Name {
					wlCopy.Name = short
				}
				wf = controller.ProjectedWorkloadStoreWellFormed(m.ExpectedTenant, short, m.StoreRev, m.Tenant, wlCopy, nil)
			}
			if hooks.wlMatchedRejectRogue {
				for _, u := range units {
					if len(u.Spec.Owner) == 0 {
						wf = false
						break
					}
				}
			}
			matched := controller.ProjectedWorkloadMatched(m.ExpectedTenant, m.StoreRev, m.Tenant, desired, wl, wfUnits)
			if hooks.wlMatchedRejectRogue && !wf {
				matched = false
			}
			if hooks.wlMatchedIgnoreGeneration && wf && wl.Name == desired.Name &&
				wl.UID == desired.UID &&
				controller.WorkloadSpecsEqual(wl.Spec, desired.Spec) &&
				controller.WorkloadRank(m.Tenant, desired, wl, units) == 0 {
				matched = true
			}
			if hooks.wlMatchedIgnoreUID && wf && wl.Name == desired.Name &&
				wl.Generation == desired.Generation &&
				controller.WorkloadSpecsEqual(wl.Spec, desired.Spec) {
				wlCopy := wl
				wlCopy.UID = desired.UID
				if controller.WorkloadRank(m.Tenant, desired, wlCopy, units) == 0 {
					matched = true
				}
			}
			if hooks.wlMatchedUseTemplateEquivalent && wf && wl.Name == desired.Name &&
				wl.UID == desired.UID &&
				wl.Generation == desired.Generation &&
				wl.Spec.Replicas == desired.Spec.Replicas &&
				controller.TemplateEquivalent(wl.Spec.Template, desired.Spec.Template) &&
				controller.WorkloadRank(m.Tenant, desired, wl, units) == 0 {
				matched = true
			}
			steps[i] = esrStep{
				Op:         op.Op,
				OK:         matched,
				WellFormed: wf,
			}
		case "projected_placement_matched":
			m := *op.ProjPlMatch
			desiredNodes, err := toControllerNodeCandidates(m.DesiredNodes)
			if err != nil {
				return esrResult{}, err
			}
			storeNodes, err := toControllerNodeCandidates(m.StoreNodes)
			if err != nil {
				return esrResult{}, err
			}
			units := toControllerUnitItems(m.Units)
			if hooks.plMatchedIgnoreNodeOrder {
				cmpNode := func(a, b work.NodeCandidate) int {
					if c := strings.Compare(a.Name, b.Name); c != 0 {
						return c
					}
					if a.State != b.State {
						if a.State < b.State {
							return -1
						}
						return 1
					}
					if a.Evictable != b.Evictable {
						if !a.Evictable {
							return -1
						}
						return 1
					}
					if a.Cordoned != b.Cordoned {
						if !a.Cordoned {
							return -1
						}
						return 1
					}
					return 0
				}
				slices.SortFunc(desiredNodes, cmpNode)
				slices.SortFunc(storeNodes, cmpNode)
			}
			ok := controller.ProjectedPlacementMatched(m.WorkloadName, desiredNodes, storeNodes, units)
			if hooks.plMatchedIncludeUnowned {
				ok = controller.NodeCandidatesEqual(storeNodes, desiredNodes) && controller.PlacementRank(desiredNodes, units) == 0
			}
			if hooks.plMatchedIgnoreStatus {
				ok = controller.NodeCandidatesEqual(storeNodes, desiredNodes) &&
					controller.PlacementSpecRank(desiredNodes, controller.CollectOwnedUnits(m.WorkloadName, units)) == 0
			}
			steps[i] = esrStep{
				Op: op.Op,
				OK: ok,
			}
		case "absent_workload_rank":
			m := *op.AbsentWlRank
			units := toControllerUnitItems(m.Units)
			rank := controller.AbsentWorkloadSpecRank(m.WorkloadName, units)
			if hooks.absWlRankIgnoreOrphans {
				rank = 0
			}
			if hooks.absWlRankCountStandalone {
				for _, u := range units {
					if len(u.Spec.Owner) == 0 {
						rank += 2
					}
				}
			}
			steps[i] = esrStep{
				Op:                     op.Op,
				OK:                     true,
				AbsentWorkloadSpecRank: rank,
			}
		case "projected_absent_workload_matched":
			m := *op.ProjAbsentWlMatch
			units := toControllerUnitItems(m.Units)
			ok := controller.ProjectedAbsentWorkloadMatched(m.WorkloadName, units)
			if hooks.absWlMatchedIgnoreOrphans {
				ok = true
			}
			if hooks.absWlMatchedRejectStandalone {
				for _, u := range units {
					if len(u.Spec.Owner) == 0 {
						ok = false
						break
					}
				}
			}
			steps[i] = esrStep{
				Op: op.Op,
				OK: ok,
			}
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

func decodeEsrDeviceAllocSlice(raw json.RawMessage) ([]esrDeviceAllocWire, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([]esrDeviceAllocWire, len(rawElems))
	for i, r := range rawElems {
		obj, err := decodeObject(r, "key", "for_node", "for_request", "ids")
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		k, err := decodeString(obj["key"])
		if err != nil {
			return nil, fmt.Errorf("[%d].key: %w", i, err)
		}
		fn, err := decodeString(obj["for_node"])
		if err != nil {
			return nil, fmt.Errorf("[%d].for_node: %w", i, err)
		}
		fr, err := decodeEsrLeafSlice(obj["for_request"])
		if err != nil {
			return nil, fmt.Errorf("[%d].for_request: %w", i, err)
		}
		ids, err := decodeStringSlice(obj["ids"])
		if err != nil {
			return nil, fmt.Errorf("[%d].ids: %w", i, err)
		}
		out[i] = esrDeviceAllocWire{Key: k, ForNode: fn, ForRequest: fr, IDs: ids}
	}
	return out, nil
}

func decodeEsrPlacement(raw json.RawMessage) (*esrPlacementWire, error) {
	if isJSONNull(raw) {
		return nil, nil
	}
	obj, err := decodeObject(raw, "node", "epoch", "devices", "for_topology")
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
	devs, err := decodeEsrDeviceAllocSlice(obj["devices"])
	if err != nil {
		return nil, fmt.Errorf("devices: %w", err)
	}
	topo, err := decodeEsrLeafSlice(obj["for_topology"])
	if err != nil {
		return nil, fmt.Errorf("for_topology: %w", err)
	}
	return &esrPlacementWire{Node: node, Epoch: epoch, Devices: devs, ForTopology: topo}, nil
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

func decodeEsrInt64(raw json.RawMessage) (int64, error) {
	var n int64
	if err := decodeStrictJSON(raw, &n); err != nil {
		return 0, err
	}
	return n, nil
}

func decodeEsrContainerSlice(raw json.RawMessage) ([]esrContainerEntryWire, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([]esrContainerEntryWire, len(rawElems))
	for i, r := range rawElems {
		obj, err := decodeObject(r,
			"name", "order", "image", "command", "args", "env", "mounts", "working_dir",
		)
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		name, err := decodeString(obj["name"])
		if err != nil {
			return nil, fmt.Errorf("[%d].name: %w", i, err)
		}
		order, err := decodeEsrInt64(obj["order"])
		if err != nil {
			return nil, fmt.Errorf("[%d].order: %w", i, err)
		}
		img, err := decodeString(obj["image"])
		if err != nil {
			return nil, fmt.Errorf("[%d].image: %w", i, err)
		}
		cmd, err := decodeStringSlice(obj["command"])
		if err != nil {
			return nil, fmt.Errorf("[%d].command: %w", i, err)
		}
		args, err := decodeStringSlice(obj["args"])
		if err != nil {
			return nil, fmt.Errorf("[%d].args: %w", i, err)
		}
		env, err := decodeEsrKVSlice(obj["env"])
		if err != nil {
			return nil, fmt.Errorf("[%d].env: %w", i, err)
		}
		mounts, err := decodeEsrMountSlice(obj["mounts"])
		if err != nil {
			return nil, fmt.Errorf("[%d].mounts: %w", i, err)
		}
		wd, err := decodeString(obj["working_dir"])
		if err != nil {
			return nil, fmt.Errorf("[%d].working_dir: %w", i, err)
		}
		out[i] = esrContainerEntryWire{
			Name:       name,
			Order:      order,
			Image:      img,
			Command:    cmd,
			Args:       args,
			Env:        env,
			Mounts:     mounts,
			WorkingDir: wd,
		}
	}
	return out, nil
}

func decodeEsrLeafSlice(raw json.RawMessage) ([]esrLeafWire, error) {
	var rawElems []json.RawMessage
	if err := decodeStrictJSON(raw, &rawElems); err != nil {
		return nil, err
	}
	if rawElems == nil {
		return nil, fmt.Errorf("expected array, got null")
	}
	out := make([]esrLeafWire, len(rawElems))
	for i, r := range rawElems {
		obj, err := decodeObject(r, "path", "value")
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		p, err := decodeStringSlice(obj["path"])
		if err != nil {
			return nil, fmt.Errorf("[%d].path: %w", i, err)
		}
		v, err := decodeString(obj["value"])
		if err != nil {
			return nil, fmt.Errorf("[%d].value: %w", i, err)
		}
		out[i] = esrLeafWire{Path: p, Value: v}
	}
	return out, nil
}

func decodeEsrTemplate(raw json.RawMessage) (*esrTemplateWire, error) {
	if isJSONNull(raw) {
		return nil, nil
	}
	obj, err := decodeObject(raw,
		"containers", "runtime_class", "restart",
		"stop_grace_ms", "backoff_base_ms", "backoff_max_ms", "backoff_reset_ms",
		"devices", "device_topology",
	)
	if err != nil {
		return nil, err
	}
	containers, err := decodeEsrContainerSlice(obj["containers"])
	if err != nil {
		return nil, fmt.Errorf("containers: %w", err)
	}
	rc, err := decodeString(obj["runtime_class"])
	if err != nil {
		return nil, fmt.Errorf("runtime_class: %w", err)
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
	devs, err := decodeEsrLeafSlice(obj["devices"])
	if err != nil {
		return nil, fmt.Errorf("devices: %w", err)
	}
	devTopo, err := decodeEsrLeafSlice(obj["device_topology"])
	if err != nil {
		return nil, fmt.Errorf("device_topology: %w", err)
	}
	return &esrTemplateWire{
		Containers:     containers,
		RuntimeClass:   rc,
		Restart:        restart,
		StopGraceMs:    sg,
		BackoffBaseMs:  bb,
		BackoffMaxMs:   bm,
		BackoffResetMs: br,
		Devices:        devs,
		DeviceTopology: devTopo,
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
		"kind", "tenant", "group", "kind_name", "name", "expected_rev", "expected_uid",
		"has_spec", "unit_owner", "unit_owner_uid", "unit_template", "unit_refs",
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
	expUID, err := decodeString(obj["expected_uid"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("expected_uid: %w", err)
	}
	hasSpec, err := decodeBool(obj["has_spec"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("has_spec: %w", err)
	}
	owner, err := decodeStringSlice(obj["unit_owner"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("unit_owner: %w", err)
	}
	ownerUID, err := decodeString(obj["unit_owner_uid"])
	if err != nil {
		return esrActionWire{}, fmt.Errorf("unit_owner_uid: %w", err)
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
		ExpectedUID:     expUID,
		HasSpec:         hasSpec,
		UnitOwner:       owner,
		UnitOwnerUID:    ownerUID,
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

func checkEsrStepNoDupKeys(raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return fmt.Errorf("expected object")
	}
	seen := make(map[string]struct{})
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		k, ok := kt.(string)
		if !ok {
			return fmt.Errorf("expected string key")
		}
		if _, dup := seen[k]; dup {
			return fmt.Errorf("duplicate key %q", k)
		}
		seen[k] = struct{}{}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return err
		}
	}
	return nil
}

func decodeEsrStep(raw json.RawMessage) (esrStep, error) {
	if err := checkEsrStepNoDupKeys(raw); err != nil {
		return esrStep{}, err
	}
	var peek struct {
		Op json.RawMessage `json:"op"`
	}
	if err := decodeStrictJSON(raw, &peek); err != nil {
		return esrStep{}, err
	}
	if len(peek.Op) == 0 {
		return esrStep{}, fmt.Errorf("missing op")
	}
	op, err := decodeString(peek.Op)
	if err != nil {
		return esrStep{}, fmt.Errorf("op: %w", err)
	}
	if !slices.Contains(esrOpNames, op) {
		return esrStep{}, fmt.Errorf("unknown op %q", op)
	}
	switch op {
	case "workload_rank":
		obj, err := decodeObject(raw, "op", "ok", "workload_spec_rank", "workload_status_bad", "workload_rank")
		if err != nil {
			return esrStep{}, err
		}
		decodedOp, err := decodeString(obj["op"])
		if err != nil || decodedOp != op {
			return esrStep{}, fmt.Errorf("op: inconsistent value")
		}
		ok, err := decodeBool(obj["ok"])
		if err != nil {
			return esrStep{}, fmt.Errorf("ok: %w", err)
		}
		sr, err := decodeNonNegInt(obj["workload_spec_rank"])
		if err != nil {
			return esrStep{}, fmt.Errorf("workload_spec_rank: %w", err)
		}
		sb, err := decodeNonNegInt(obj["workload_status_bad"])
		if err != nil {
			return esrStep{}, fmt.Errorf("workload_status_bad: %w", err)
		}
		tr, err := decodeNonNegInt(obj["workload_rank"])
		if err != nil {
			return esrStep{}, fmt.Errorf("workload_rank: %w", err)
		}
		return esrStep{
			Op:                op,
			OK:                ok,
			WorkloadSpecRank:  sr,
			WorkloadStatusBad: sb,
			WorkloadRank:      tr,
		}, nil
	case "placement_rank":
		obj, err := decodeObject(raw, "op", "ok", "placement_spec_rank", "placement_spec_measure", "placement_status_rank", "placement_rank")
		if err != nil {
			return esrStep{}, err
		}
		decodedOp, err := decodeString(obj["op"])
		if err != nil || decodedOp != op {
			return esrStep{}, fmt.Errorf("op: inconsistent value")
		}
		ok, err := decodeBool(obj["ok"])
		if err != nil {
			return esrStep{}, fmt.Errorf("ok: %w", err)
		}
		sr, err := decodeNonNegInt(obj["placement_spec_rank"])
		if err != nil {
			return esrStep{}, fmt.Errorf("placement_spec_rank: %w", err)
		}
		sm, err := decodeNonNegInt(obj["placement_spec_measure"])
		if err != nil {
			return esrStep{}, fmt.Errorf("placement_spec_measure: %w", err)
		}
		str, err := decodeNonNegInt(obj["placement_status_rank"])
		if err != nil {
			return esrStep{}, fmt.Errorf("placement_status_rank: %w", err)
		}
		tr, err := decodeNonNegInt(obj["placement_rank"])
		if err != nil {
			return esrStep{}, fmt.Errorf("placement_rank: %w", err)
		}
		return esrStep{
			Op:                   op,
			OK:                   ok,
			PlacementSpecRank:    sr,
			PlacementSpecMeasure: sm,
			PlacementStatusRank:  str,
			PlacementRank:        tr,
		}, nil
	case "projected_workload_matched":
		obj, err := decodeObject(raw, "op", "ok", "well_formed")
		if err != nil {
			return esrStep{}, err
		}
		decodedOp, err := decodeString(obj["op"])
		if err != nil || decodedOp != op {
			return esrStep{}, fmt.Errorf("op: inconsistent value")
		}
		ok, err := decodeBool(obj["ok"])
		if err != nil {
			return esrStep{}, fmt.Errorf("ok: %w", err)
		}
		wf, err := decodeBool(obj["well_formed"])
		if err != nil {
			return esrStep{}, fmt.Errorf("well_formed: %w", err)
		}
		return esrStep{Op: op, OK: ok, WellFormed: wf}, nil
	case "projected_placement_matched":
		obj, err := decodeObject(raw, "op", "ok")
		if err != nil {
			return esrStep{}, err
		}
		decodedOp, err := decodeString(obj["op"])
		if err != nil || decodedOp != op {
			return esrStep{}, fmt.Errorf("op: inconsistent value")
		}
		ok, err := decodeBool(obj["ok"])
		if err != nil {
			return esrStep{}, fmt.Errorf("ok: %w", err)
		}
		return esrStep{Op: op, OK: ok}, nil
	case "absent_workload_rank":
		obj, err := decodeObject(raw, "op", "ok", "absent_workload_spec_rank")
		if err != nil {
			return esrStep{}, err
		}
		decodedOp, err := decodeString(obj["op"])
		if err != nil || decodedOp != op {
			return esrStep{}, fmt.Errorf("op: inconsistent value")
		}
		ok, err := decodeBool(obj["ok"])
		if err != nil {
			return esrStep{}, fmt.Errorf("ok: %w", err)
		}
		ar, err := decodeNonNegInt(obj["absent_workload_spec_rank"])
		if err != nil {
			return esrStep{}, fmt.Errorf("absent_workload_spec_rank: %w", err)
		}
		return esrStep{Op: op, OK: ok, AbsentWorkloadSpecRank: ar}, nil
	case "projected_absent_workload_matched":
		obj, err := decodeObject(raw, "op", "ok")
		if err != nil {
			return esrStep{}, err
		}
		decodedOp, err := decodeString(obj["op"])
		if err != nil || decodedOp != op {
			return esrStep{}, fmt.Errorf("op: inconsistent value")
		}
		ok, err := decodeBool(obj["ok"])
		if err != nil {
			return esrStep{}, fmt.Errorf("ok: %w", err)
		}
		return esrStep{Op: op, OK: ok}, nil
	}
	obj, err := decodeObject(raw, "op", "ok", "error_class", "disposition", "actions")
	if err != nil {
		return esrStep{}, err
	}
	decodedOp, err := decodeString(obj["op"])
	if err != nil || decodedOp != op {
		return esrStep{}, fmt.Errorf("op: inconsistent value")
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
	if len(w.Containers) != len(g.Containers) {
		return fmt.Sprintf("%s.containers len: lean=%d go=%d", prefix, len(w.Containers), len(g.Containers))
	}
	for i := range w.Containers {
		wc, gc := w.Containers[i], g.Containers[i]
		cp := fmt.Sprintf("%s.containers[%d]", prefix, i)
		switch {
		case wc.Name != gc.Name:
			return fmt.Sprintf("%s.name: lean=%q go=%q", cp, wc.Name, gc.Name)
		case wc.Order != gc.Order:
			return fmt.Sprintf("%s.order: lean=%d go=%d", cp, wc.Order, gc.Order)
		case wc.Image != gc.Image:
			return fmt.Sprintf("%s.image: lean=%q go=%q", cp, wc.Image, gc.Image)
		case !slices.Equal(wc.Command, gc.Command):
			return fmt.Sprintf("%s.command: lean=%v go=%v", cp, wc.Command, gc.Command)
		case !slices.Equal(wc.Args, gc.Args):
			return fmt.Sprintf("%s.args: lean=%v go=%v", cp, wc.Args, gc.Args)
		case len(wc.Env) != len(gc.Env):
			return fmt.Sprintf("%s.env len: lean=%d go=%d", cp, len(wc.Env), len(gc.Env))
		}
		for j := range wc.Env {
			if wc.Env[j].Key != gc.Env[j].Key {
				return fmt.Sprintf("%s.env[%d].key: lean=%q go=%q", cp, j, wc.Env[j].Key, gc.Env[j].Key)
			}
			if wc.Env[j].Value != gc.Env[j].Value {
				return fmt.Sprintf("%s.env[%d].value: lean=%q go=%q", cp, j, wc.Env[j].Value, gc.Env[j].Value)
			}
		}
		if len(wc.Mounts) != len(gc.Mounts) {
			return fmt.Sprintf("%s.mounts len: lean=%d go=%d", cp, len(wc.Mounts), len(gc.Mounts))
		}
		for j := range wc.Mounts {
			wm, gm := wc.Mounts[j], gc.Mounts[j]
			switch {
			case wm.Key != gm.Key:
				return fmt.Sprintf("%s.mounts[%d].key: lean=%q go=%q", cp, j, wm.Key, gm.Key)
			case wm.Source != gm.Source:
				return fmt.Sprintf("%s.mounts[%d].source: lean=%q go=%q", cp, j, wm.Source, gm.Source)
			case wm.Destination != gm.Destination:
				return fmt.Sprintf("%s.mounts[%d].destination: lean=%q go=%q", cp, j, wm.Destination, gm.Destination)
			case wm.MountType != gm.MountType:
				return fmt.Sprintf("%s.mounts[%d].mount_type: lean=%q go=%q", cp, j, wm.MountType, gm.MountType)
			case !slices.Equal(wm.Options, gm.Options):
				return fmt.Sprintf("%s.mounts[%d].options: lean=%v go=%v", cp, j, wm.Options, gm.Options)
			}
		}
		if wc.WorkingDir != gc.WorkingDir {
			return fmt.Sprintf("%s.working_dir: lean=%q go=%q", cp, wc.WorkingDir, gc.WorkingDir)
		}
	}
	if w.RuntimeClass != g.RuntimeClass {
		return fmt.Sprintf("%s.runtime_class: lean=%q go=%q", prefix, w.RuntimeClass, g.RuntimeClass)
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
	if diff := compareOptI64(prefix+".backoff_reset_ms", w.BackoffResetMs, g.BackoffResetMs); diff != "" {
		return diff
	}
	if diff := compareEsrLeaves(prefix+".devices", w.Devices, g.Devices); diff != "" {
		return diff
	}
	return compareEsrLeaves(prefix+".device_topology", w.DeviceTopology, g.DeviceTopology)
}

func compareEsrLeaves(prefix string, w, g []esrLeafWire) string {
	if len(w) != len(g) {
		return fmt.Sprintf("%s len: lean=%d go=%d", prefix, len(w), len(g))
	}
	for i := range w {
		if !slices.Equal(w[i].Path, g[i].Path) {
			return fmt.Sprintf("%s[%d].path: lean=%v go=%v", prefix, i, w[i].Path, g[i].Path)
		}
		if w[i].Value != g[i].Value {
			return fmt.Sprintf("%s[%d].value: lean=%q go=%q", prefix, i, w[i].Value, g[i].Value)
		}
	}
	return ""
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
	case w.ExpectedUID != g.ExpectedUID:
		return fmt.Sprintf("%s.expected_uid: lean=%q go=%q", prefix, w.ExpectedUID, g.ExpectedUID)
	case w.HasSpec != g.HasSpec:
		return fmt.Sprintf("%s.has_spec: lean=%v go=%v", prefix, w.HasSpec, g.HasSpec)
	case !slices.Equal(w.UnitOwner, g.UnitOwner):
		return fmt.Sprintf("%s.unit_owner: lean=%v go=%v", prefix, w.UnitOwner, g.UnitOwner)
	case w.UnitOwnerUID != g.UnitOwnerUID:
		return fmt.Sprintf("%s.unit_owner_uid: lean=%q go=%q", prefix, w.UnitOwnerUID, g.UnitOwnerUID)
	}
	applyMask := mask
	if w.Kind != "apply" && w.Kind != "prune" && w.Kind != "applyExact" {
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
		if len(w.Placement.Devices) != len(g.Placement.Devices) {
			return fmt.Sprintf("%s.placement.devices len: lean=%d go=%d", prefix, len(w.Placement.Devices), len(g.Placement.Devices))
		}
		for i := range w.Placement.Devices {
			wd, gd := w.Placement.Devices[i], g.Placement.Devices[i]
			switch {
			case wd.Key != gd.Key:
				return fmt.Sprintf("%s.placement.devices[%d].key: lean=%q go=%q", prefix, i, wd.Key, gd.Key)
			case wd.ForNode != gd.ForNode:
				return fmt.Sprintf("%s.placement.devices[%d].for_node: lean=%q go=%q", prefix, i, wd.ForNode, gd.ForNode)
			case !slices.Equal(wd.IDs, gd.IDs):
				return fmt.Sprintf("%s.placement.devices[%d].ids: lean=%v go=%v", prefix, i, wd.IDs, gd.IDs)
			}
			if diff := compareEsrLeaves(fmt.Sprintf("%s.placement.devices[%d].for_request", prefix, i), wd.ForRequest, gd.ForRequest); diff != "" {
				return diff
			}
		}
		if diff := compareEsrLeaves(prefix+".placement.for_topology", w.Placement.ForTopology, g.Placement.ForTopology); diff != "" {
			return diff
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
		case w.WorkloadSpecRank != g.WorkloadSpecRank:
			return fmt.Sprintf("step %d workload_spec_rank: lean=%d go=%d", i, w.WorkloadSpecRank, g.WorkloadSpecRank)
		case w.WorkloadStatusBad != g.WorkloadStatusBad:
			return fmt.Sprintf("step %d workload_status_bad: lean=%d go=%d", i, w.WorkloadStatusBad, g.WorkloadStatusBad)
		case w.WorkloadRank != g.WorkloadRank:
			return fmt.Sprintf("step %d workload_rank: lean=%d go=%d", i, w.WorkloadRank, g.WorkloadRank)
		case w.PlacementSpecRank != g.PlacementSpecRank:
			return fmt.Sprintf("step %d placement_spec_rank: lean=%d go=%d", i, w.PlacementSpecRank, g.PlacementSpecRank)
		case w.PlacementSpecMeasure != g.PlacementSpecMeasure:
			return fmt.Sprintf("step %d placement_spec_measure: lean=%d go=%d", i, w.PlacementSpecMeasure, g.PlacementSpecMeasure)
		case w.PlacementStatusRank != g.PlacementStatusRank:
			return fmt.Sprintf("step %d placement_status_rank: lean=%d go=%d", i, w.PlacementStatusRank, g.PlacementStatusRank)
		case w.PlacementRank != g.PlacementRank:
			return fmt.Sprintf("step %d placement_rank: lean=%d go=%d", i, w.PlacementRank, g.PlacementRank)
		case w.AbsentWorkloadSpecRank != g.AbsentWorkloadSpecRank:
			return fmt.Sprintf("step %d absent_workload_spec_rank: lean=%d go=%d", i, w.AbsentWorkloadSpecRank, g.AbsentWorkloadSpecRank)
		case w.WellFormed != g.WellFormed:
			return fmt.Sprintf("step %d well_formed: lean=%v go=%v", i, w.WellFormed, g.WellFormed)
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

func cloneEsrLeaves(xs []esrLeafWire) []esrLeafWire {
	if xs == nil {
		return nil
	}
	out := make([]esrLeafWire, len(xs))
	for i, lf := range xs {
		out[i] = esrLeafWire{Path: slices.Clone(lf.Path), Value: lf.Value}
	}
	return out
}

func cloneEsrTemplate(t *esrTemplateWire) *esrTemplateWire {
	if t == nil {
		return nil
	}
	tc := *t
	if t.Containers != nil {
		tc.Containers = make([]esrContainerEntryWire, len(t.Containers))
		for i, c := range t.Containers {
			tc.Containers[i] = cloneEsrContainer(c)
		}
	}
	tc.StopGraceMs = cloneI64Ptr(t.StopGraceMs)
	tc.BackoffBaseMs = cloneI64Ptr(t.BackoffBaseMs)
	tc.BackoffMaxMs = cloneI64Ptr(t.BackoffMaxMs)
	tc.BackoffResetMs = cloneI64Ptr(t.BackoffResetMs)
	tc.Devices = cloneEsrLeaves(t.Devices)
	tc.DeviceTopology = cloneEsrLeaves(t.DeviceTopology)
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
				if a.Placement.Devices != nil {
					p.Devices = make([]esrDeviceAllocWire, len(a.Placement.Devices))
					for k, d := range a.Placement.Devices {
						p.Devices[k] = esrDeviceAllocWire{
							Key:        d.Key,
							ForNode:    d.ForNode,
							ForRequest: cloneEsrLeaves(d.ForRequest),
							IDs:        slices.Clone(d.IDs),
						}
					}
				}
				p.ForTopology = cloneEsrLeaves(a.Placement.ForTopology)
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
			Op:                     s.Op,
			OK:                     s.OK,
			ErrorClass:             s.ErrorClass,
			Disposition:            s.Disposition,
			Actions:                acts,
			WorkloadSpecRank:       s.WorkloadSpecRank,
			WorkloadStatusBad:      s.WorkloadStatusBad,
			WorkloadRank:           s.WorkloadRank,
			PlacementSpecRank:      s.PlacementSpecRank,
			PlacementSpecMeasure:   s.PlacementSpecMeasure,
			PlacementStatusRank:    s.PlacementStatusRank,
			PlacementRank:          s.PlacementRank,
			AbsentWorkloadSpecRank: s.AbsentWorkloadSpecRank,
			WellFormed:             s.WellFormed,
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

func esrADR0071BoundaryCases(startID int) []esrCase {
	wlScope := makeWorkloadScopeWire("acme")
	tmpl := defaultEsrTemplate("registry.local/app:v1")
	mkWlOp := func(name string, replicas int64) esrOp {
		return esrOp{
			Op: "reconcile_workload",
			WorkloadSnap: &esrWorkloadSnapWire{
				Tenant:       "acme",
				WorkloadName: name,
				Workload: &esrWorkloadItemWire{
					Name:       name,
					UID:        esrDefaultWlUID,
					Generation: 1,
					Revision:   2,
					Spec:       esrWorkloadSpecWire{Replicas: replicas, Template: tmpl, Refs: []esrRefEntryWire{}},
					Status:     esrWorkloadStatusWire{Conditions: []esrCondWire{}},
					HasStatus:  false,
				},
				Units: []esrUnitItemWire{},
			},
		}
	}
	mkUnitApplyScopeOp := func(unitName string) esrOp {
		sc := wlScope
		req := esrRequestWire{
			Tenant:      "acme",
			Object:      esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit, Name: unitName},
			Entrance:    "spec",
			Verb:        "apply",
			LeafPaths:   [][]string{{"spec", "owner"}, {"spec", "containers", "main", "image"}},
			StatusPaths: [][]string{},
		}
		return esrOp{Op: "in_scope", Scope: &sc, Request: &req}
	}

	wl59 := esrMaxWorkloadName()
	wl59Multi := esrMaxMultiLabelWorkloadName()
	wl250 := esrWorkloadName250()
	wl60 := esrWorkloadName60()

	return []esrCase{
		{
			ID: startID,
			Ops: []esrOp{
				mkWlOp(wl59, 1000),
				mkUnitApplyScopeOp(controller.UnitName(wl59, 999)),
			},
		},
		{
			ID: startID + 1,
			Ops: []esrOp{
				mkWlOp(wl59Multi, 1000),
				mkUnitApplyScopeOp(controller.UnitName(wl59Multi, 999)),
			},
		},
		{
			ID: startID + 2,
			Ops: []esrOp{
				mkWlOp(wl250, 101),
				mkUnitApplyScopeOp(controller.UnitName(wl250, 99)),
				mkUnitApplyScopeOp(controller.UnitName(wl250, 100)),
			},
		},
		{
			ID: startID + 3,
			Ops: []esrOp{
				mkWlOp(wl60, 101),
				mkUnitApplyScopeOp(controller.UnitName(wl60, 99)),
				mkUnitApplyScopeOp(controller.UnitName(wl60, 100)),
			},
		},
	}
}

func assertEsrADR0071BoundaryResults(t *testing.T, results []esrResult) {
	t.Helper()
	if len(results) != 4 {
		t.Fatalf("got %d boundary results, want 4", len(results))
	}

	wl59 := esrMaxWorkloadName()
	wl59Multi := esrMaxMultiLabelWorkloadName()
	wl250 := esrWorkloadName250()
	wl60 := esrWorkloadName60()
	if len(wl59) != 59 || len(wl59Multi) != 59 || len(wl250) != 250 || len(wl60) != 60 {
		t.Fatalf("unexpected fixture lengths: wl59=%d wl59Multi=%d wl250=%d wl60=%d",
			len(wl59), len(wl59Multi), len(wl250), len(wl60))
	}

	// Cases 0 & 1: 59-byte single-label and multi-label workloads with 1000 replicas (0..999).
	for ci, wlName := range []string{wl59, wl59Multi} {
		step := results[ci].Steps[0]
		if !step.OK {
			t.Fatalf("boundary case %d reconcile failed: error_class=%q", ci, step.ErrorClass)
		}
		if len(step.Actions) != 1001 {
			t.Fatalf("boundary case %d actions = %d, want 1001", ci, len(step.Actions))
		}
		for idx := range 1000 {
			a := step.Actions[idx]
			wantName := controller.UnitName(wlName, idx)
			if a.Kind != "apply" || a.Name != wantName {
				t.Fatalf("boundary case %d action[%d] = (%s, %q), want (apply, %q)", ci, idx, a.Kind, a.Name, wantName)
			}
			if len(a.Name) > 63 {
				t.Fatalf("boundary case %d action[%d] name %q has len %d > 63", ci, idx, a.Name, len(a.Name))
			}
			if !a.InScope {
				t.Fatalf("boundary case %d action[%d] (%q) in_scope = false, want true", ci, idx, a.Name)
			}
		}
		if len(step.Actions[999].Name) != 63 {
			t.Fatalf("boundary case %d index 999 name len = %d, want 63", ci, len(step.Actions[999].Name))
		}
		if stAct := step.Actions[1000]; stAct.Kind != "updateStatus" || !stAct.InScope {
			t.Fatalf("boundary case %d status action = (%s, in_scope=%v), want (updateStatus, true)", ci, stAct.Kind, stAct.InScope)
		}
		if !results[ci].Steps[1].OK {
			t.Fatalf("boundary case %d direct in_scope for index 999 = false, want true", ci)
		}
	}

	// Case 2: 250-byte workload with 101 replicas (0..99 <= 253B in_scope=true, 100 = 254B in_scope=false).
	step250 := results[2].Steps[0]
	if !step250.OK || len(step250.Actions) != 102 {
		t.Fatalf("250B case reconcile = (ok=%v, actions=%d), want (true, 102)", step250.OK, len(step250.Actions))
	}
	for idx := range 100 {
		a := step250.Actions[idx]
		if a.Kind != "apply" || !a.InScope || len(a.Name) > 253 {
			t.Fatalf("250B case action[%d] = (%s, len=%d, in_scope=%v), want (apply, <=253, true)", idx, a.Kind, len(a.Name), a.InScope)
		}
	}
	if len(step250.Actions[99].Name) != 253 {
		t.Fatalf("250B case index 99 name len = %d, want 253", len(step250.Actions[99].Name))
	}
	if a100 := step250.Actions[100]; a100.Kind != "apply" || len(a100.Name) != 254 || a100.InScope {
		t.Fatalf("250B case index 100 = (%s, len=%d, in_scope=%v), want (apply, 254, false)", a100.Kind, len(a100.Name), a100.InScope)
	}
	if stAct := step250.Actions[101]; stAct.Kind != "updateStatus" || !stAct.InScope {
		t.Fatalf("250B case status action = (%s, in_scope=%v), want (updateStatus, true)", stAct.Kind, stAct.InScope)
	}
	if !results[2].Steps[1].OK {
		t.Fatalf("250B direct in_scope for index 99 (253B) = false, want true")
	}
	if results[2].Steps[2].OK {
		t.Fatalf("250B direct in_scope for index 100 (254B) = true, want false")
	}

	// Case 3: 60-byte workload with 101 replicas (pure core treats 64B child as valid subdomain).
	step60 := results[3].Steps[0]
	if !step60.OK || len(step60.Actions) != 102 {
		t.Fatalf("60B case reconcile = (ok=%v, actions=%d), want (true, 102)", step60.OK, len(step60.Actions))
	}
	if len(step60.Actions[99].Name) != 63 || !step60.Actions[99].InScope {
		t.Fatalf("60B case index 99 = (len=%d, in_scope=%v), want (63, true)", len(step60.Actions[99].Name), step60.Actions[99].InScope)
	}
	if len(step60.Actions[100].Name) != 64 || !step60.Actions[100].InScope {
		t.Fatalf("60B case index 100 = (len=%d, in_scope=%v), want (64, true)", len(step60.Actions[100].Name), step60.Actions[100].InScope)
	}
	if !results[3].Steps[1].OK || !results[3].Steps[2].OK {
		t.Fatalf("60B direct in_scope for indices 99/100 = (%v, %v), want (true, true)", results[3].Steps[1].OK, results[3].Steps[2].OK)
	}
}

func TestEsrADR0071NameLengthBoundaries(t *testing.T) {
	boundaryCases := esrADR0071BoundaryCases(0)
	encoded, leanLines, leanResults := leanEsrResults(t, boundaryCases)
	goResults := make([]esrResult, len(boundaryCases))
	for i, tc := range boundaryCases {
		goRes, err := runEsrCase(tc, esrHooks{})
		if err != nil {
			t.Fatalf("boundary case %d go error: %v\ncase: %s\nlean: %s", tc.ID, err, encoded[i], leanLines[i])
		}
		if diff := compareEsrResult(leanResults[i], goRes); diff != "" {
			t.Fatalf("boundary case %d mismatch (%s)\ncase: %s\nlean: %s", tc.ID, diff, encoded[i], leanLines[i])
		}
		goResults[i] = goRes
	}
	assertEsrADR0071BoundaryResults(t, goResults)
}

func TestEsrMatchesLeanModel(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases, stats := generateEsrCasesWithStats(cfg.Seed, cfg.Cases)
	if stats.excludedOps != 0 {
		t.Fatalf("expected 0 excluded ops with empty esrKnownModelDivergences, got %d", stats.excludedOps)
	}
	boundaryCases := esrADR0071BoundaryCases(len(cases))
	allCases := make([]esrCase, 0, len(cases)+len(boundaryCases))
	allCases = append(allCases, cases...)
	allCases = append(allCases, boundaryCases...)
	encoded, leanLines, leanResults := leanEsrResults(t, allCases)

	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags drt -run '^TestEsrMatchesLeanModel$' ./core/drt/...", cfg.Seed, cfg.Cases)
	totalSteps := 0
	goResults := make([]esrResult, len(allCases))
	for i, tc := range allCases {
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
	assertEsrADR0071BoundaryResults(t, goResults[len(cases):])
	t.Logf("compared %d cases (%d random + %d ADR 0071 boundary; %d steps compared, %d generated ops, %d whole-op excluded, seed=%d)",
		len(allCases), len(cases), len(boundaryCases), totalSteps, stats.generatedOps, stats.excludedOps, cfg.Seed)
	for _, d := range esrKnownModelDivergences {
		cnt := stats.byDivergence[d.name]
		mode := "masked=" + strings.Join(d.maskedFields, ",")
		if d.wholeOp {
			mode = "whole-op"
		}
		t.Logf("divergence %-38s %-30s ops=%d/%d (%.2f%%)",
			d.name, mode, cnt, stats.generatedOps, 100*float64(cnt)/float64(max(stats.generatedOps, 1)))
	}
	t.Logf("normalization leaf_paths: sorted (deduplicated in Lean insertPathSorted matching unique Go map keys) because Go ownership.ProjectDeclaration returns unordered map[string]Leaf (core/resource/ownership/project.go:65-66) and Lean desiredUnitLeafPaths emits input order (spec/Nayutar/Esr.lean:755-784)")
	t.Logf("normalization updateStatus.status_paths: sorted multiset (no dedup) because Lean Action.toRequest (spec/Nayutar/Esr.lean:582-603) orders counters before conditions whereas Go EncodeWorkloadStatus+extractStatusRecordPaths (core/work/schemas.go:646-660,933; core/controller/reconciler.go:316-331) orders conditions before counters; patchStatus.status_paths compared as exact sequence")
	checkEsrTemplateCoverage(t, goResults, cfg.Seed)
}

func checkEsrTemplateCoverage(t *testing.T, goResults []esrResult, seed uint64) {
	t.Helper()
	var total int
	counts := map[string]int{
		"containers":       0,
		"multi_container":  0,
		"order_neg":        0,
		"image":            0,
		"command":          0,
		"args":             0,
		"env":              0,
		"mounts":           0,
		"working_dir":      0,
		"runtime_class":    0,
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
				if len(tm.Containers) > 0 {
					counts["containers"]++
				}
				if len(tm.Containers) > 1 {
					counts["multi_container"]++
				}
				var hasNegOrder, hasImg, hasCmd, hasArgs, hasEnv, hasMounts, hasWd bool
				for _, c := range tm.Containers {
					if c.Order < 0 {
						hasNegOrder = true
					}
					if c.Image != "" {
						hasImg = true
					}
					if len(c.Command) > 0 {
						hasCmd = true
					}
					if len(c.Args) > 0 {
						hasArgs = true
					}
					if len(c.Env) > 0 {
						hasEnv = true
					}
					if len(c.Mounts) > 0 {
						hasMounts = true
					}
					if c.WorkingDir != "" {
						hasWd = true
					}
				}
				if hasNegOrder {
					counts["order_neg"]++
				}
				if hasImg {
					counts["image"]++
				}
				if hasCmd {
					counts["command"]++
				}
				if hasArgs {
					counts["args"]++
				}
				if hasEnv {
					counts["env"]++
				}
				if hasMounts {
					counts["mounts"]++
				}
				if hasWd {
					counts["working_dir"]++
				}
				if tm.RuntimeClass != "" {
					counts["runtime_class"]++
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
		"containers", "multi_container", "order_neg",
		"image", "command", "args", "env", "mounts", "working_dir",
		"runtime_class", "restart",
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

func esrRefMapsEqual(a, b map[string]lkal.Ref) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		bv, ok := b[k]
		if !ok || !slices.Equal(v, bv) {
			return false
		}
	}
	return true
}

func esrIsRuntimeClassOnlyUpdate(desiredTmpl work.UnitTemplate, desiredRefs map[string]lkal.Ref, existing work.UnitSpec) bool {
	if !esrRefMapsEqual(desiredRefs, existing.Refs) {
		return false
	}
	cur := existing.UnitTemplate()
	if controller.TemplateEquivalent(desiredTmpl, cur) {
		return false
	}
	cur.RuntimeClass = desiredTmpl.RuntimeClass
	return controller.TemplateEquivalent(desiredTmpl, cur)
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
				snap := toControllerWorkloadSnap(*op.WorkloadSnap)
				ownerRef := lkal.Ref{work.QualifiedWorkload, snap.WorkloadName}
				ownedUnits := make(map[string]controller.UnitItem, len(snap.Units))
				for _, u := range snap.Units {
					if slices.Equal(u.Spec.Owner, ownerRef) {
						ownedUnits[u.Name] = u
					}
				}
				if !s.OK {
					seen["wl/error"]++
					seen["wl/error/"+s.ErrorClass]++
					if s.ErrorClass == "invalid_spec" && snap.Workload != nil && esrHasDuplicateContainerOrder(snap.Workload.Spec.Template.Containers) {
						seen["wl/error/duplicate_order"]++
					}
				} else if len(s.Actions) == 0 {
					seen["wl/noop"]++
					if snap.Workload == nil {
						seen["wl/absent_parent/noop"]++
					} else {
						wlRC := snap.Workload.Spec.Template.RuntimeClass
						for _, u := range ownedUnits {
							uRC := u.Spec.RuntimeClass
							if (wlRC == "" && uRC == work.DefaultRuntimeClass) || (wlRC == work.DefaultRuntimeClass && uRC == "") {
								seen["wl/noop/runtime_class_default_equiv"]++
								break
							}
						}
					}
				}
				if s.OK {
					if snap.Workload == nil && len(s.Actions) > 0 {
						seen["wl/absent_parent/gc"]++
					}
					standaloneNames := make(map[string]struct{})
					for _, u := range snap.Units {
						if len(u.Spec.Owner) == 0 {
							standaloneNames[u.Name] = struct{}{}
						}
					}
					if len(standaloneNames) > 0 {
						touchedStandalone := false
						for _, a := range s.Actions {
							if _, isStandalone := standaloneNames[a.Name]; isStandalone {
								touchedStandalone = true
								break
							}
						}
						if !touchedStandalone {
							seen["wl/standalone_untouched"]++
						}
					}
				}
				for _, a := range s.Actions {
					seen["wl/action/"+a.Kind]++
					if a.Kind == "deleteOrphan" && snap.Workload != nil {
						seen["wl/stale_uid/gc"]++
					}
					if (a.Kind == "delete" || a.Kind == "deleteOrphan") && a.ExpectedUID != "" {
						seen["wl/action/expected_uid_nonempty"]++
					}
					if (a.Kind == "apply" || a.Kind == "applyExact") && a.UnitOwnerUID != "" {
						seen["wl/action/unit_owner_uid_nonempty"]++
					}
					if a.Kind == "apply" && a.ExpectedRev == 0 {
						seen["wl/create"]++
					}
					if a.Kind == "applyExact" && a.ExpectedRev > 0 {
						seen["wl/update"]++
						if snap.Workload != nil {
							if existing, ok := ownedUnits[a.Name]; ok && esrIsRuntimeClassOnlyUpdate(snap.Workload.Spec.Template, snap.Workload.Spec.Refs, existing.Spec) {
								seen["wl/update_runtime_class_only"]++
							}
							if existing, ok := ownedUnits[a.Name]; ok && esrHasRemovedContainer(snap.Workload.Spec.Template.Containers, existing.Spec.Containers) {
								seen["wl/replace_removed_container"]++
							}
						}
					}
					if a.UnitTemplate != nil {
						if len(a.UnitTemplate.Containers) > 1 {
							seen["wl/multi_container"]++
						}
						for _, c := range a.UnitTemplate.Containers {
							if c.Image != "" {
								seen["wl/template/image"]++
							}
							if len(c.Command) > 0 {
								seen["wl/template/command"]++
							}
							if len(c.Args) > 0 {
								seen["wl/template/args"]++
							}
							if len(c.Env) > 0 {
								seen["wl/template/env"]++
							}
							if len(c.Mounts) > 0 {
								seen["wl/template/mounts"]++
							}
							if c.WorkingDir != "" {
								seen["wl/template/working_dir"]++
							}
						}
						if a.UnitTemplate.RuntimeClass != "" {
							seen["wl/template/runtime_class"]++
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
						if len(a.UnitTemplate.Devices) > 0 {
							seen["wl/template/devices"]++
						}
						if len(a.UnitTemplate.DeviceTopology) > 0 {
							seen["wl/template/device_topology"]++
						}
					}
					if len(a.UnitRefs) > 0 {
						seen["wl/refs/nonempty"]++
					}
					if len(a.LeafPaths) > 0 && !esrStepActionMask(op).leafPaths {
						seen["wl/leaf_paths/nonempty"]++
					}
					if a.ProjectionError != "" {
						seen["wl/projection_error/"+a.ProjectionError]++
					}
					if len(a.StatusPaths) > 0 {
						seen["wl/status_paths/nonempty"]++
					}
					if a.Kind == "updateStatus" && a.WorkloadStatus != nil && a.WorkloadStatus.ObservedGeneration == 0 {
						hasObsGen := false
						for _, p := range a.StatusPaths {
							if slices.Equal(p, []string{"status", "observedGeneration"}) {
								hasObsGen = true
							}
						}
						if len(a.StatusPaths) == 7 && !hasObsGen {
							seen["wl/status_paths/gen_zero_no_obs_gen"]++
						}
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
				if esrScopeWireHasEmptyStatusPrefix(*op.Scope) {
					seen[fmt.Sprintf("in_scope/empty_status_prefix/%v", s.OK)]++
				}
				if esrScopeWireHasDupGroupKind(*op.Scope) {
					seen[fmt.Sprintf("in_scope/dup_gk/%v", s.OK)]++
				}
				if op.Scope.Preset == "node" {
					seen[fmt.Sprintf("in_scope/node/%v", s.OK)]++
				}
				if op.Request.Verb == "applyExact" {
					seen[fmt.Sprintf("in_scope/applyExact/%v", s.OK)]++
					if op.Scope.Preset == "placement" {
						seen[fmt.Sprintf("in_scope/pl_applyExact/%v", s.OK)]++
					}
				}
				if op.Scope.Preset == "workload" && op.Request.Verb == "prune" {
					seen[fmt.Sprintf("in_scope/wl_prune/%v", s.OK)]++
				}
				if len(op.Request.TestPaths) > 0 {
					seen[fmt.Sprintf("in_scope/test_paths/%v", s.OK)]++
				}
			case "scopes_disjoint":
				seen[fmt.Sprintf("scopes_disjoint/%v", s.OK)]++
				if op.ScopeA.Preset == "node" || op.ScopeB.Preset == "node" {
					seen[fmt.Sprintf("scopes_disjoint/node/%v", s.OK)]++
				}
				if esrScopeWireHasEmptyStatusPrefix(*op.ScopeA) || esrScopeWireHasEmptyStatusPrefix(*op.ScopeB) {
					seen[fmt.Sprintf("scopes_disjoint/empty_status_prefix/%v", s.OK)]++
				}
				if esrScopeWireHasDupGroupKind(*op.ScopeA) || esrScopeWireHasDupGroupKind(*op.ScopeB) {
					seen[fmt.Sprintf("scopes_disjoint/dup_gk/%v", s.OK)]++
				}
			case "decide_retry":
				seen["retry/class/"+op.ErrorClass]++
				seen["retry/disp/"+s.Disposition]++
			case "workload_rank":
				if s.WorkloadSpecRank == 0 {
					seen["wlr/spec=0"]++
				} else {
					seen["wlr/spec>0"]++
				}
				seen[fmt.Sprintf("wlr/status_bad=%d", s.WorkloadStatusBad)]++
				if s.WorkloadRank == 0 {
					seen["wlr/total=0"]++
				} else {
					seen["wlr/total>0"]++
				}
				if op.WorkloadRank.Workload.Name != op.WorkloadRank.Desired.Name {
					seen["wlr/cross_name"]++
				}
				for _, u := range op.WorkloadRank.Units {
					if u.Name == "rogue-k201" && s.WorkloadRank == 0 {
						seen["wlr/rogue_ignored"]++
						break
					}
				}
			case "placement_rank":
				if s.PlacementSpecRank == 0 {
					seen["plr/spec=0"]++
				} else {
					seen["plr/spec>0"]++
				}
				if s.PlacementSpecMeasure > s.PlacementSpecRank {
					seen["plr/measure_gt_spec_rank"]++
				}
				if s.PlacementStatusRank == 0 {
					seen["plr/status=0"]++
				} else {
					seen["plr/status>0"]++
				}
				if s.PlacementRank == 0 {
					seen["plr/total=0"]++
				} else {
					seen["plr/total>0"]++
				}
				for _, u := range op.PlaceRank.Units {
					if u.Name == "rogue-k201" && s.PlacementRank > 0 {
						seen["plr/rogue_counted"]++
						break
					}
				}
			case "projected_workload_matched":
				seen[fmt.Sprintf("wlm/wf=%v/ok=%v", s.WellFormed, s.OK)]++
			case "projected_placement_matched":
				seen[fmt.Sprintf("plm/ok=%v", s.OK)]++
			case "absent_workload_rank":
				if s.AbsentWorkloadSpecRank == 0 {
					seen["awr/rank=0"]++
				} else {
					seen["awr/rank>0"]++
				}
			case "projected_absent_workload_matched":
				seen[fmt.Sprintf("awm/ok=%v", s.OK)]++
			}
		}
	}

	required := []string{
		"op/reconcile_workload",
		"op/reconcile_placement",
		"op/in_scope",
		"op/scopes_disjoint",
		"op/decide_retry",
		"op/workload_rank",
		"op/placement_rank",
		"op/projected_workload_matched",
		"op/projected_placement_matched",
		"op/absent_workload_rank",
		"op/projected_absent_workload_matched",
		"wl/error",
		"wl/error/invalid_tenant",
		"wl/error/invalid_name",
		"wl/error/invalid_spec",
		"wl/error/other",
		"wl/error/duplicate_order",
		"wl/projection_error/K101",
		"wl/noop",
		"wl/absent_parent/noop",
		"wl/absent_parent/gc",
		"wl/stale_uid/gc",
		"wl/standalone_untouched",
		"wl/noop/runtime_class_default_equiv",
		"wl/action/apply",
		"wl/action/applyExact",
		"wl/action/delete",
		"wl/action/deleteOrphan",
		"wl/action/updateStatus",
		"wl/action/expected_uid_nonempty",
		"wl/action/unit_owner_uid_nonempty",
		"wl/create",
		"wl/update",
		"wl/update_runtime_class_only",
		"wl/replace_removed_container",
		"wl/multi_container",
		"wl/template/image",
		"wl/template/command",
		"wl/template/args",
		"wl/template/env",
		"wl/template/mounts",
		"wl/template/working_dir",
		"wl/template/runtime_class",
		"wl/template/restart",
		"wl/template/stop_grace_ms",
		"wl/template/backoff_base_ms",
		"wl/template/backoff_max_ms",
		"wl/template/backoff_reset_ms",
		"wl/template/devices",
		"wl/template/device_topology",
		"wl/refs/nonempty",
		"wl/leaf_paths/nonempty",
		"wl/status_paths/nonempty",
		"wl/status_paths/gen_zero_no_obs_gen",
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
		"pl/cond/Scheduled=false/DeviceSchedulingUnsupported",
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
		"in_scope/empty_status_prefix/false",
		"in_scope/dup_gk/true",
		"in_scope/dup_gk/false",
		"in_scope/node/true",
		"in_scope/node/false",
		"in_scope/applyExact/true",
		"in_scope/applyExact/false",
		"in_scope/pl_applyExact/true",
		"in_scope/wl_prune/false",
		"in_scope/test_paths/true",
		"in_scope/test_paths/false",
		"scopes_disjoint/true",
		"scopes_disjoint/false",
		"scopes_disjoint/node/true",
		"scopes_disjoint/empty_status_prefix/true",
		"scopes_disjoint/empty_status_prefix/false",
		"scopes_disjoint/dup_gk/true",
		"scopes_disjoint/dup_gk/false",
		"retry/disp/fail_closed",
		"retry/disp/retry_cas",
		"retry/disp/re_read_on_indeterminate",
		"wlr/spec=0",
		"wlr/spec>0",
		"wlr/status_bad=0",
		"wlr/status_bad=1",
		"wlr/total=0",
		"wlr/total>0",
		"wlr/cross_name",
		"wlr/rogue_ignored",
		"plr/spec=0",
		"plr/spec>0",
		"plr/measure_gt_spec_rank",
		"plr/status=0",
		"plr/status>0",
		"plr/total=0",
		"plr/total>0",
		"plr/rogue_counted",
		"wlm/wf=true/ok=true",
		"wlm/wf=true/ok=false",
		"wlm/wf=false/ok=false",
		"plm/ok=true",
		"plm/ok=false",
		"awr/rank=0",
		"awr/rank>0",
		"awm/ok=true",
		"awm/ok=false",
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
			switch st.Op {
			case "workload_rank":
				assertDetects("step-workload_spec_rank", orig, func(r *esrResult) { r.Steps[si].WorkloadSpecRank++ })
				assertDetects("step-workload_status_bad", orig, func(r *esrResult) { r.Steps[si].WorkloadStatusBad++ })
				assertDetects("step-workload_rank", orig, func(r *esrResult) { r.Steps[si].WorkloadRank++ })
			case "placement_rank":
				assertDetects("step-placement_spec_rank", orig, func(r *esrResult) { r.Steps[si].PlacementSpecRank++ })
				assertDetects("step-placement_spec_measure", orig, func(r *esrResult) { r.Steps[si].PlacementSpecMeasure++ })
				assertDetects("step-placement_status_rank", orig, func(r *esrResult) { r.Steps[si].PlacementStatusRank++ })
				assertDetects("step-placement_rank", orig, func(r *esrResult) { r.Steps[si].PlacementRank++ })
			case "projected_workload_matched":
				assertDetects("step-well_formed", orig, func(r *esrResult) { r.Steps[si].WellFormed = !r.Steps[si].WellFormed })
			case "absent_workload_rank":
				assertDetects("step-absent_workload_spec_rank", orig, func(r *esrResult) { r.Steps[si].AbsentWorkloadSpecRank++ })
			}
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
				assertDetects("act-expected_uid", orig, func(r *esrResult) { r.Steps[si].Actions[ai].ExpectedUID += "x" })
				assertDetects("act-has_spec", orig, func(r *esrResult) { r.Steps[si].Actions[ai].HasSpec = !r.Steps[si].Actions[ai].HasSpec })
				assertDetects("act-unit_owner", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitOwner = append(r.Steps[si].Actions[ai].UnitOwner, "x") })
				assertDetects("act-unit_owner_uid", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitOwnerUID += "x" })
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
					if len(a.UnitTemplate.Containers) > 0 {
						assertDetects("act-tmpl-containers-len", orig, func(r *esrResult) {
							cs := r.Steps[si].Actions[ai].UnitTemplate.Containers
							r.Steps[si].Actions[ai].UnitTemplate.Containers = cs[:len(cs)-1]
						})
						assertDetects("act-tmpl-container-name", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Name += "x" })
						assertDetects("act-tmpl-container-order", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Order++ })
						assertDetects("act-tmpl-image", orig, func(r *esrResult) { r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Image += ":mut" })
						assertDetects("act-tmpl-command", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Command = append(r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Command, "--mut")
						})
						assertDetects("act-tmpl-args", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Args = append(r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Args, "--mut")
						})
						if len(a.UnitTemplate.Containers[0].Env) > 0 {
							assertDetects("act-tmpl-env-len", orig, func(r *esrResult) {
								e := r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Env
								r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Env = e[:len(e)-1]
							})
							assertDetects("act-tmpl-env-key", orig, func(r *esrResult) {
								r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Env[0].Key += "x"
							})
							assertDetects("act-tmpl-env-val", orig, func(r *esrResult) {
								r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Env[0].Value += "x"
							})
						}
						assertDetects("act-tmpl-mounts-len", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Mounts = append(r.Steps[si].Actions[ai].UnitTemplate.Containers[0].Mounts, esrMountEntryWire{
								Key: "mut", Source: "/src", Destination: "/dst", Options: []string{},
							})
						})
						assertDetects("act-tmpl-working_dir", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Containers[0].WorkingDir += "/mut"
						})
					}
					assertDetects("act-tmpl-runtime_class", orig, func(r *esrResult) {
						if r.Steps[si].Actions[ai].UnitTemplate.RuntimeClass == "kata" {
							r.Steps[si].Actions[ai].UnitTemplate.RuntimeClass = "runc"
						} else {
							r.Steps[si].Actions[ai].UnitTemplate.RuntimeClass = "kata"
						}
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
					if len(a.UnitTemplate.Devices) > 0 {
						assertDetects("act-tmpl-devices-len", orig, func(r *esrResult) {
							d := r.Steps[si].Actions[ai].UnitTemplate.Devices
							r.Steps[si].Actions[ai].UnitTemplate.Devices = d[:len(d)-1]
						})
						assertDetects("act-tmpl-devices-path", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Devices[0].Path[0] += "x"
						})
						assertDetects("act-tmpl-devices-val", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.Devices[0].Value += "x"
						})
					}
					if len(a.UnitTemplate.DeviceTopology) > 0 {
						assertDetects("act-tmpl-device_topology-len", orig, func(r *esrResult) {
							d := r.Steps[si].Actions[ai].UnitTemplate.DeviceTopology
							r.Steps[si].Actions[ai].UnitTemplate.DeviceTopology = d[:len(d)-1]
						})
						assertDetects("act-tmpl-device_topology-val", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].UnitTemplate.DeviceTopology[0].Value += "x"
						})
					}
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
					if len(a.Placement.Devices) > 0 {
						assertDetects("act-placement-devices-len", orig, func(r *esrResult) {
							d := r.Steps[si].Actions[ai].Placement.Devices
							r.Steps[si].Actions[ai].Placement.Devices = d[:len(d)-1]
						})
						assertDetects("act-placement-devices-key", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].Placement.Devices[0].Key += "x"
						})
						assertDetects("act-placement-devices-for_node", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].Placement.Devices[0].ForNode += "x"
						})
						if len(a.Placement.Devices[0].ForRequest) > 0 {
							assertDetects("act-placement-devices-for_request-val", orig, func(r *esrResult) {
								r.Steps[si].Actions[ai].Placement.Devices[0].ForRequest[0].Value += "x"
							})
						}
						if len(a.Placement.Devices[0].IDs) > 0 {
							assertDetects("act-placement-devices-ids", orig, func(r *esrResult) {
								r.Steps[si].Actions[ai].Placement.Devices[0].IDs[0] += "x"
							})
						}
					}
					if len(a.Placement.ForTopology) > 0 {
						assertDetects("act-placement-for_topology-len", orig, func(r *esrResult) {
							ft := r.Steps[si].Actions[ai].Placement.ForTopology
							r.Steps[si].Actions[ai].Placement.ForTopology = ft[:len(ft)-1]
						})
						assertDetects("act-placement-for_topology-val", orig, func(r *esrResult) {
							r.Steps[si].Actions[ai].Placement.ForTopology[0].Value += "x"
						})
					}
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
					Containers: []esrContainerEntryWire{{
						Name:       "main",
						Order:      10,
						Image:      "registry.local/app:v1",
						Command:    []string{"/bin/app"},
						Args:       []string{"--port=8080"},
						Env:        []esrKVWire{{Key: "ENV", Value: "prod"}},
						Mounts:     []esrMountEntryWire{{Key: "data", Source: "/host/data", Destination: "/data", MountType: "bind", Options: []string{"ro"}}},
						WorkingDir: "/app",
					}},
					RuntimeClass:   "runc",
					Restart:        "always",
					StopGraceMs:    i64ptr(5000),
					BackoffBaseMs:  i64ptr(500),
					BackoffMaxMs:   i64ptr(60000),
					BackoffResetMs: i64ptr(30000),
				},
				UnitRefs:    []esrRefEntryWire{{Key: "cfg", Kind: "configmap", Name: "app-cfg"}},
				LeafPaths:   [][]string{{"spec", "owner"}, {"spec", "containers", "main", "image"}},
				StatusPaths: [][]string{},
				StatusOps:   []esrStatusOpWire{},
				InScope:     true,
			}},
		}},
	}
	assertDetects("full-tmpl-mount-key", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Containers[0].Mounts[0].Key += "x" })
	assertDetects("full-tmpl-mount-src", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Containers[0].Mounts[0].Source += "x" })
	assertDetects("full-tmpl-mount-dst", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Containers[0].Mounts[0].Destination += "x" })
	assertDetects("full-tmpl-mount-type", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Containers[0].Mounts[0].MountType += "x" })
	assertDetects("full-tmpl-mount-opts", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.Containers[0].Mounts[0].Options[0] = "rw" })
	assertDetects("full-tmpl-stop_grace_ms-val", fullTmplResult, func(r *esrResult) { *r.Steps[0].Actions[0].UnitTemplate.StopGraceMs++ })
	assertDetects("full-tmpl-stop_grace_ms-nil", fullTmplResult, func(r *esrResult) { r.Steps[0].Actions[0].UnitTemplate.StopGraceMs = nil })
	assertDetects("full-tmpl-backoff_base_ms-val", fullTmplResult, func(r *esrResult) { *r.Steps[0].Actions[0].UnitTemplate.BackoffBaseMs++ })
	assertDetects("full-tmpl-backoff_max_ms-val", fullTmplResult, func(r *esrResult) { *r.Steps[0].Actions[0].UnitTemplate.BackoffMaxMs++ })
	assertDetects("full-tmpl-backoff_reset_ms-val", fullTmplResult, func(r *esrResult) { *r.Steps[0].Actions[0].UnitTemplate.BackoffResetMs++ })

	for _, kind := range []string{
		"id+1", "drop-last-step", "step-op", "step-ok", "step-error_class", "step-disposition",
		"step-workload_spec_rank", "step-workload_status_bad", "step-workload_rank",
		"step-placement_spec_rank", "step-placement_spec_measure", "step-placement_status_rank", "step-placement_rank",
		"step-absent_workload_spec_rank", "step-well_formed", "drop-action",
		"act-kind", "act-tenant", "act-group", "act-kind_name", "act-name", "act-expected_rev", "act-expected_uid",
		"act-has_spec", "act-unit_owner", "act-unit_owner_uid", "act-projection_error", "act-in_scope",
		"act-tmpl-nil", "act-tmpl-containers-len", "act-tmpl-container-name", "act-tmpl-container-order",
		"act-tmpl-image", "act-tmpl-command", "act-tmpl-args",
		"act-tmpl-env-len", "act-tmpl-env-key", "act-tmpl-env-val",
		"act-tmpl-mounts-len", "act-tmpl-working_dir", "act-tmpl-runtime_class", "act-tmpl-restart",
		"act-tmpl-stop_grace_ms", "act-tmpl-backoff_base_ms", "act-tmpl-backoff_max_ms", "act-tmpl-backoff_reset_ms",
		"act-tmpl-devices-len", "act-tmpl-devices-path", "act-tmpl-devices-val",
		"act-tmpl-device_topology-len", "act-tmpl-device_topology-val",
		"act-refs-len", "act-refs-key", "act-refs-kind", "act-refs-name",
		"act-leaf_paths-len", "act-leaf_paths-seg",
		"act-status_paths-len", "act-status_paths-seg", "act-status_paths-order",
		"full-tmpl-mount-key", "full-tmpl-mount-src", "full-tmpl-mount-dst", "full-tmpl-mount-type", "full-tmpl-mount-opts",
		"full-tmpl-stop_grace_ms-val", "full-tmpl-stop_grace_ms-nil",
		"full-tmpl-backoff_base_ms-val", "full-tmpl-backoff_max_ms-val", "full-tmpl-backoff_reset_ms-val",
		"act-placement-nil", "act-placement-node", "act-placement-epoch",
		"act-placement-devices-len", "act-placement-devices-key", "act-placement-devices-for_node",
		"act-placement-devices-for_request-val", "act-placement-devices-ids",
		"act-placement-for_topology-len", "act-placement-for_topology-val",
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
		{"unknown action kind", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"explode","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":0,"expected_uid":"","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"negative expected_rev", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":-1,"expected_uid":"","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"extra action field", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"expected_uid":"","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true,"extra":1}]}]}`},
		{"null unit_refs", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"expected_uid":"","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":null,"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"null leaf_paths", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"expected_uid":"","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":null,"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"unknown projection_error", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"expected_uid":"","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"BOGUS","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"unknown status_op op_kind", `{"id":0,"steps":[{"op":"reconcile_placement","ok":true,"error_class":"","disposition":"","actions":[{"kind":"patchStatus","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"expected_uid":"","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[["status","condition","Scheduled"]],"placement":null,"workload_status":null,"status_ops":[{"op_kind":"bogus","name":"Scheduled","state":"true","reason":"Placed"}],"in_scope":true}]}]}`},
		{"null status_paths", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"delete","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"expected_uid":"","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":null,"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"negative stop_grace_ms", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"apply","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":0,"expected_uid":"","has_spec":true,"unit_owner":["work.nayutar/workload","web"],"unit_owner_uid":"u1","unit_template":{"containers":[{"name":"main","order":10,"image":"app:v1","command":[],"args":[],"env":[],"mounts":[],"working_dir":""}],"runtime_class":"","restart":"","stop_grace_ms":-1,"backoff_base_ms":null,"backoff_max_ms":null,"backoff_reset_ms":null,"devices":[],"device_topology":[]},"unit_refs":[],"leaf_paths":[["spec","owner"]],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"null containers in unit_template", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"apply","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":0,"expected_uid":"","has_spec":true,"unit_owner":["work.nayutar/workload","web"],"unit_owner_uid":"u1","unit_template":{"containers":null,"runtime_class":"","restart":"","stop_grace_ms":null,"backoff_base_ms":null,"backoff_max_ms":null,"backoff_reset_ms":null,"devices":[],"device_topology":[]},"unit_refs":[],"leaf_paths":[["spec","owner"]],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"missing runtime_class in unit_template", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"apply","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":0,"expected_uid":"","has_spec":true,"unit_owner":["work.nayutar/workload","web"],"unit_owner_uid":"u1","unit_template":{"containers":[{"name":"main","order":10,"image":"app:v1","command":[],"args":[],"env":[],"mounts":[],"working_dir":""}],"restart":"","stop_grace_ms":null,"backoff_base_ms":null,"backoff_max_ms":null,"backoff_reset_ms":null,"devices":[],"device_topology":[]},"unit_refs":[],"leaf_paths":[["spec","owner"]],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"null devices in unit_template", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"apply","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":0,"expected_uid":"","has_spec":true,"unit_owner":["work.nayutar/workload","web"],"unit_owner_uid":"u1","unit_template":{"containers":[{"name":"main","order":10,"image":"app:v1","command":[],"args":[],"env":[],"mounts":[],"working_dir":""}],"runtime_class":"","restart":"","stop_grace_ms":null,"backoff_base_ms":null,"backoff_max_ms":null,"backoff_reset_ms":null,"devices":null,"device_topology":[]},"unit_refs":[],"leaf_paths":[["spec","owner"]],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"workload_rank missing field", `{"id":0,"steps":[{"op":"workload_rank","ok":true,"workload_spec_rank":0,"workload_status_bad":0}]}`},
		{"workload_rank extra field", `{"id":0,"steps":[{"op":"workload_rank","ok":true,"workload_spec_rank":0,"workload_status_bad":0,"workload_rank":0,"extra":1}]}`},
		{"workload_rank negative spec rank", `{"id":0,"steps":[{"op":"workload_rank","ok":true,"workload_spec_rank":-1,"workload_status_bad":0,"workload_rank":0}]}`},
		{"workload_rank negative status bad", `{"id":0,"steps":[{"op":"workload_rank","ok":true,"workload_spec_rank":0,"workload_status_bad":-1,"workload_rank":0}]}`},
		{"workload_rank negative total rank", `{"id":0,"steps":[{"op":"workload_rank","ok":true,"workload_spec_rank":0,"workload_status_bad":0,"workload_rank":-1}]}`},
		{"placement_rank missing field", `{"id":0,"steps":[{"op":"placement_rank","ok":true,"placement_spec_rank":0,"placement_spec_measure":0,"placement_status_rank":0}]}`},
		{"placement_rank missing measure", `{"id":0,"steps":[{"op":"placement_rank","ok":true,"placement_spec_rank":0,"placement_status_rank":0,"placement_rank":0}]}`},
		{"placement_rank extra field", `{"id":0,"steps":[{"op":"placement_rank","ok":true,"placement_spec_rank":0,"placement_spec_measure":0,"placement_status_rank":0,"placement_rank":0,"extra":1}]}`},
		{"placement_rank negative spec rank", `{"id":0,"steps":[{"op":"placement_rank","ok":true,"placement_spec_rank":-2,"placement_spec_measure":0,"placement_status_rank":0,"placement_rank":0}]}`},
		{"placement_rank negative spec measure", `{"id":0,"steps":[{"op":"placement_rank","ok":true,"placement_spec_rank":0,"placement_spec_measure":-1,"placement_status_rank":0,"placement_rank":0}]}`},
		{"placement_rank negative status rank", `{"id":0,"steps":[{"op":"placement_rank","ok":true,"placement_spec_rank":0,"placement_spec_measure":0,"placement_status_rank":-1,"placement_rank":0}]}`},
		{"placement_rank negative total rank", `{"id":0,"steps":[{"op":"placement_rank","ok":true,"placement_spec_rank":0,"placement_spec_measure":0,"placement_status_rank":0,"placement_rank":-1}]}`},
		{"projected_workload_matched missing well_formed", `{"id":0,"steps":[{"op":"projected_workload_matched","ok":true}]}`},
		{"projected_workload_matched extra field", `{"id":0,"steps":[{"op":"projected_workload_matched","ok":true,"well_formed":true,"extra":1}]}`},
		{"projected_workload_matched non-bool well_formed", `{"id":0,"steps":[{"op":"projected_workload_matched","ok":true,"well_formed":1}]}`},
		{"projected_placement_matched missing ok", `{"id":0,"steps":[{"op":"projected_placement_matched"}]}`},
		{"projected_placement_matched extra field", `{"id":0,"steps":[{"op":"projected_placement_matched","ok":true,"well_formed":true}]}`},
		{"absent_workload_rank missing field", `{"id":0,"steps":[{"op":"absent_workload_rank","ok":true}]}`},
		{"absent_workload_rank extra field", `{"id":0,"steps":[{"op":"absent_workload_rank","ok":true,"absent_workload_spec_rank":0,"extra":1}]}`},
		{"absent_workload_rank negative spec rank", `{"id":0,"steps":[{"op":"absent_workload_rank","ok":true,"absent_workload_spec_rank":-2}]}`},
		{"projected_absent_workload_matched missing ok", `{"id":0,"steps":[{"op":"projected_absent_workload_matched"}]}`},
		{"projected_absent_workload_matched extra field", `{"id":0,"steps":[{"op":"projected_absent_workload_matched","ok":true,"extra":1}]}`},
		{"missing expected_uid", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"deleteOrphan","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"missing unit_owner_uid", `{"id":0,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"deleteOrphan","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":1,"expected_uid":"u1","has_spec":false,"unit_owner":[],"unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`},
		{"step missing op", `{"id":0,"steps":[{"ok":true}]}`},
		{"step duplicate op mismatch", `{"id":0,"steps":[{"op":"in_scope","op":"projected_placement_matched","ok":true}]}`},
	}
	for _, tc := range invalidLines {
		if _, err := decodeEsrResult([]byte(tc.line)); err == nil {
			t.Errorf("decodeEsrResult accepted %s: %s", tc.name, tc.line)
		}
	}

	validRankLine := `{"id":8,"steps":[{"op":"workload_rank","ok":true,"workload_spec_rank":4,"workload_status_bad":1,"workload_rank":5},{"op":"placement_rank","ok":true,"placement_spec_rank":2,"placement_spec_measure":3,"placement_status_rank":1,"placement_rank":3},{"op":"projected_workload_matched","ok":false,"well_formed":true},{"op":"projected_placement_matched","ok":true},{"op":"absent_workload_rank","ok":true,"absent_workload_spec_rank":4},{"op":"projected_absent_workload_matched","ok":false}]}`
	gotRank, err := decodeEsrResult([]byte(validRankLine))
	if err != nil {
		t.Fatalf("decodeEsrResult(valid rank): %v", err)
	}
	wantRank := esrResult{
		ID: 8,
		Steps: []esrStep{
			{Op: "workload_rank", OK: true, WorkloadSpecRank: 4, WorkloadStatusBad: 1, WorkloadRank: 5},
			{Op: "placement_rank", OK: true, PlacementSpecRank: 2, PlacementSpecMeasure: 3, PlacementStatusRank: 1, PlacementRank: 3},
			{Op: "projected_workload_matched", OK: false, WellFormed: true},
			{Op: "projected_placement_matched", OK: true},
			{Op: "absent_workload_rank", OK: true, AbsentWorkloadSpecRank: 4},
			{Op: "projected_absent_workload_matched", OK: false},
		},
	}
	if diff := compareEsrResult(wantRank, gotRank); diff != "" {
		t.Fatalf("decodeEsrResult(valid rank) differs from expected: %s", diff)
	}

	validDeleteOrphanLine := `{"id":9,"steps":[{"op":"reconcile_workload","ok":true,"error_class":"","disposition":"","actions":[{"kind":"deleteOrphan","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":5,"expected_uid":"unit-uid-orphan-0","has_spec":false,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[],"projection_error":"","status_paths":[],"placement":null,"workload_status":null,"status_ops":[],"in_scope":true}]}]}`
	gotDelOrphan, err := decodeEsrResult([]byte(validDeleteOrphanLine))
	if err != nil {
		t.Fatalf("decodeEsrResult(valid deleteOrphan): %v", err)
	}
	wantDelOrphan := esrResult{
		ID: 9,
		Steps: []esrStep{{
			Op: "reconcile_workload", OK: true, ErrorClass: "", Disposition: "",
			Actions: []esrActionWire{{
				Kind: "deleteOrphan", Tenant: "acme", Group: "work.nayutar", KindName: "unit", Name: "web-0",
				ExpectedRev: 5, ExpectedUID: "unit-uid-orphan-0", HasSpec: false, UnitOwner: []string{}, UnitOwnerUID: "",
				UnitRefs: []esrRefEntryWire{}, LeafPaths: [][]string{}, StatusPaths: [][]string{}, StatusOps: []esrStatusOpWire{}, InScope: true,
			}},
		}},
	}
	if diff := compareEsrResult(wantDelOrphan, gotDelOrphan); diff != "" {
		t.Fatalf("decodeEsrResult(valid deleteOrphan) differs from expected: %s", diff)
	}

	validLine := `{"id":7,"steps":[{"op":"reconcile_placement","ok":true,"error_class":"","disposition":"","actions":[{"kind":"apply","tenant":"acme","group":"work.nayutar","kind_name":"unit","name":"web-0","expected_rev":4,"expected_uid":"","has_spec":true,"unit_owner":[],"unit_owner_uid":"","unit_template":null,"unit_refs":[],"leaf_paths":[["spec","placement","epoch"],["spec","placement","node"]],"projection_error":"","status_paths":[],"placement":{"node":"node-a","epoch":2,"devices":[],"for_topology":[]},"workload_status":null,"status_ops":[],"in_scope":true}]}]}`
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
				Placement:   &esrPlacementWire{Node: "node-a", Epoch: 2, Devices: []esrDeviceAllocWire{}, ForTopology: []esrLeafWire{}},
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
		{"workload uses Apply instead of ApplyExact for existing unit update", esrHooks{wlUseApplyInsteadOfApplyExact: true}},
		{"workload uses Prune instead of ApplyExact for existing unit update", esrHooks{wlUsePruneInsteadOfApplyExact: true}},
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
		{"workload emits observedGeneration status path when generation is 0", esrHooks{wlEmitObsGenOnGenZero: true}},
		{"workload triggers Prune on shadowed duplicate mount options", esrHooks{wlShadowedMountOptionTriggersPrune: true}},
		{"workload ignores removed container instead of pruning", esrHooks{wlIgnoreRemovedContainerNoPrune: true}},
		{"workload ignores runtimeClass in template equivalence", esrHooks{wlIgnoreRuntimeClassEquiv: true}},
		{"workload ignores container order in template equivalence", esrHooks{wlIgnoreContainerOrderEquiv: true}},
		{"workload accepts duplicate container order", esrHooks{wlAcceptDuplicateOrder: true}},
		{"workload skips orphan GC when parent workload is absent", esrHooks{wlSkipAbsentParentGC: true}},
		{"workload orphan GC deletes a unit whose parent UID matches", esrHooks{wlOrphanGCDeletesMatchingUID: true}},
		{"workload orphan GC deletes a standalone unit", esrHooks{wlOrphanGCDeletesStandaloneUnit: true}},
		{"workload skips orphan GC for stale ownerUid units when parent exists", esrHooks{wlSkipStaleUIDOrphanGC: true}},
		{"workload drops expected_uid on delete and deleteOrphan actions", esrHooks{wlDropExpectedUIDOnDelete: true}},
		{"workload drops spec/ownerUid from desired unit spec", esrHooks{wlDropUnitOwnerUID: true}},
		{"placement picks lexicographically largest node", esrHooks{plPickMaxLexNode: true}},
		{"placement keeps epoch 1 on reassignment", esrHooks{plKeepEpochOneOnReassign: true}},
		{"placement evicts NotReady node before Evictable permit", esrHooks{plEvictNotReadyNonEvictable: true}},
		{"placement ignores node cordon", esrHooks{plIgnoreCordon: true}},
		{"placement ignores spec/devices unsupported guard", esrHooks{plIgnoreDevicesGuard: true}},
		{"placement drops Unschedulable status patch", esrHooks{plDropUnschedulableStatus: true}},
		{"placement skips Prune when no replacement node exists", esrHooks{plSkipPruneWhenNoReplacement: true}},
		{"placement misclassifies invalid_name error as invalid_tenant", esrHooks{plCorruptErrorClass: true}},
		{"placement drops a placement leaf path", esrHooks{plDropLeafPath: true}},
		{"placement drops a placement status path", esrHooks{plDropStatusPath: true}},
		{"InScope allows write on read-only /sys/nodes/", esrHooks{inScopeAllowSysWrite: true}},
		{"InScope allows non-primary read without RefProof", esrHooks{inScopeIgnoreMissingRefProof: true}},
		{"InScope ignores RefSourceKinds restriction on RefProof", esrHooks{inScopeIgnoreRefSourceKinds: true}},
		{"InScope ignores status prefix restriction", esrHooks{inScopeAllowWrongStatusPrefix: true}},
		{"InScope treats empty status prefix as wildcard", esrHooks{inScopeTreatEmptyStatusPrefixAsWildcard: true}},
		{"InScope uses first-wins on duplicate ownership_scopes GroupKind", esrHooks{inScopeFirstWinsOwnershipGK: true}},
		{"InScope uses first-wins on duplicate status_prefixes GroupKind", esrHooks{inScopeFirstWinsStatusGK: true}},
		{"InScope drops spec/deviceTopology rule from WorkloadControllerScope", esrHooks{inScopeDropDeviceTopologyRule: true}},
		{"InScope allows test_paths-only patchStatus without status_paths", esrHooks{inScopeAllowTestPathsOnlyPatchStatus: true}},
		{"InScope allows test_paths on non-patchStatus verb", esrHooks{inScopeAllowTestPathsNonPatchStatus: true}},
		{"InScope ignores PrimaryKinds check for patchStatus test_paths", esrHooks{inScopeIgnoreTestPathsPrimaryKind: true}},
		{"InScope allows applyExact without a PermDelete rule", esrHooks{inScopeAllowApplyExactWithoutDeleteRule: true}},
		{"InScope skips status mutation path root/depth validation", esrHooks{inScopeIgnoreStatusMutationPathCheck: true}},
		{"ScopesDisjoint allows two controllers both holding Delete", esrHooks{disjointAllowDoubleDelete: true}},
		{"ScopesDisjoint treats empty status prefix as wildcard", esrHooks{disjointTreatEmptyStatusPrefixAsWildcard: true}},
		{"ScopesDisjoint uses first-wins on duplicate ownership_scopes GroupKind", esrHooks{disjointFirstWinsOwnershipGK: true}},
		{"ScopesDisjoint uses first-wins on duplicate status_prefixes GroupKind", esrHooks{disjointFirstWinsStatusGK: true}},
		{"ScopesDisjoint ignores applyExact spec overlap", esrHooks{disjointIgnoreApplyExactOverlap: true}},
		{"DecideRetry retries K201 ownership conflict", esrHooks{retryOwnershipConflict: true}},
		{"WorkloadSpecRank drops retired desired term", esrHooks{wlRankDropRetiredTerm: true}},
		{"WorkloadSpecRank uses coarse unit count instead of leaf diff", esrHooks{wlRankCoarseInsteadOfLeafDiff: true}},
		{"WorkloadSpecRank counts unowned rogue units", esrHooks{wlRankIncludeUnowned: true}},
		{"WorkloadStatusBad always returns 0", esrHooks{wlRankIgnoreStatusBad: true}},
		{"WorkloadRank omits status term", esrHooks{wlRankDropStatusFromTotal: true}},
		{"WorkloadStatusBad projects by desired.Name instead of wl.Name", esrHooks{wlRankProjectStatusByDesiredName: true}},
		{"WorkloadSpecRank ignores stale ownerUid orphans", esrHooks{wlRankIgnoreStaleOwnerUID: true}},
		{"PlacementRank filters out unowned rogue units", esrHooks{plRankFilterOwnedOnly: true}},
		{"PlacementSpecRank uses weight 1 instead of 2", esrHooks{plRankUnweightedSpec: true}},
		{"PlacementSpecMeasure drops evicted-with-devices term", esrHooks{plRankDropEvictDevicesFromMeasure: true}},
		{"PlacementStatusRank always returns 0", esrHooks{plRankIgnoreStatus: true}},
		{"PlacementRank omits status term", esrHooks{plRankDropStatusFromTotal: true}},
		{"ProjectedWorkloadStoreWellFormed skips pre-dedup duplicate owned unit check", esrHooks{wlMatchedSkipDupOwnedCheck: true}},
		{"ProjectedWorkloadMatched uses TemplateEquivalent instead of exact WorkloadSpecsEqual", esrHooks{wlMatchedUseTemplateEquivalent: true}},
		{"ProjectedWorkloadMatched ignores generation mismatch", esrHooks{wlMatchedIgnoreGeneration: true}},
		{"ProjectedWorkloadMatched ignores workload UID mismatch", esrHooks{wlMatchedIgnoreUID: true}},
		{"ProjectedWorkloadStoreWellFormed allows 60-byte workload name", esrHooks{wlMatchedAllowNameLen60: true}},
		{"ProjectedWorkloadStoreWellFormed rejects unowned rogue units", esrHooks{wlMatchedRejectRogue: true}},
		{"ProjectedPlacementMatched ignores node candidate ordering", esrHooks{plMatchedIgnoreNodeOrder: true}},
		{"ProjectedPlacementMatched checks PlacementRank over unowned units", esrHooks{plMatchedIncludeUnowned: true}},
		{"ProjectedPlacementMatched ignores placement status rank", esrHooks{plMatchedIgnoreStatus: true}},
		{"AbsentWorkloadSpecRank returns 0 when orphans exist", esrHooks{absWlRankIgnoreOrphans: true}},
		{"AbsentWorkloadSpecRank counts standalone units", esrHooks{absWlRankCountStandalone: true}},
		{"ProjectedAbsentWorkloadMatched ignores remaining orphans", esrHooks{absWlMatchedIgnoreOrphans: true}},
		{"ProjectedAbsentWorkloadMatched rejects standalone units", esrHooks{absWlMatchedRejectStandalone: true}},
	}
}

func TestEsrKnownModelDivergencesReproduce(t *testing.T) {
	if len(esrKnownModelDivergences) != 0 {
		for _, d := range esrKnownModelDivergences {
			t.Errorf("unexpected remaining model divergence %q (%s): %s", d.name, d.modelLines, d.reason)
			_ = d.reproOp
		}
		t.Fatalf("expected 0 known ESR model divergences, got %d", len(esrKnownModelDivergences))
	}

	rng := rand.New(rand.NewPCG(42, 42))
	previouslyDivergentAndAllowed := []struct {
		name  string
		op    esrOp
		check func(t *testing.T, step esrStep)
	}{
		{
			name: "wl_invalid_template_empty_image",
			op:   genWorkloadOp(rng, "wl_invalid_template_empty_image"),
			check: func(t *testing.T, s esrStep) {
				if s.OK || s.ErrorClass != "invalid_spec" {
					t.Fatalf("got (ok=%v, error_class=%q), want (false, invalid_spec)", s.OK, s.ErrorClass)
				}
			},
		},
		{
			name: "wl_invalid_template_bad_restart",
			op:   genWorkloadOp(rng, "wl_invalid_template_bad_restart"),
			check: func(t *testing.T, s esrStep) {
				if s.OK || s.ErrorClass != "invalid_spec" {
					t.Fatalf("got (ok=%v, error_class=%q), want (false, invalid_spec)", s.OK, s.ErrorClass)
				}
			},
		},
		{
			name: "wl_invalid_template_empty_mount_source",
			op:   genWorkloadOp(rng, "wl_invalid_template_empty_mount_source"),
			check: func(t *testing.T, s esrStep) {
				if s.OK || s.ErrorClass != "invalid_spec" {
					t.Fatalf("got (ok=%v, error_class=%q), want (false, invalid_spec)", s.OK, s.ErrorClass)
				}
			},
		},
		{
			name: "wl_invalid_template_empty_mount_dest",
			op:   genWorkloadOp(rng, "wl_invalid_template_empty_mount_dest"),
			check: func(t *testing.T, s esrStep) {
				if s.OK || s.ErrorClass != "invalid_spec" {
					t.Fatalf("got (ok=%v, error_class=%q), want (false, invalid_spec)", s.OK, s.ErrorClass)
				}
			},
		},
		{
			name: "wl_invalid_mount_key",
			op:   genWorkloadOp(rng, "wl_invalid_mount_key"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) == 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >0)", s.OK, len(s.Actions))
				}
				a := s.Actions[0]
				if a.ProjectionError != "K101" || len(a.LeafPaths) != 0 || a.InScope {
					t.Fatalf("action[0] = (proj=%q, leaves=%v, in_scope=%v), want (K101, [], false)", a.ProjectionError, a.LeafPaths, a.InScope)
				}
			},
		},
		{
			name: "wl_invalid_env_key",
			op:   genWorkloadOp(rng, "wl_invalid_env_key"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) == 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >0)", s.OK, len(s.Actions))
				}
				a := s.Actions[0]
				if a.ProjectionError != "K101" || len(a.LeafPaths) != 0 || a.InScope {
					t.Fatalf("action[0] = (proj=%q, leaves=%v, in_scope=%v), want (K101, [], false)", a.ProjectionError, a.LeafPaths, a.InScope)
				}
			},
		},
		{
			name: "wl_invalid_ref_key",
			op:   genWorkloadOp(rng, "wl_invalid_ref_key"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) == 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >0)", s.OK, len(s.Actions))
				}
				a := s.Actions[0]
				if a.ProjectionError != "K101" || len(a.LeafPaths) != 0 || a.InScope {
					t.Fatalf("action[0] = (proj=%q, leaves=%v, in_scope=%v), want (K101, [], false)", a.ProjectionError, a.LeafPaths, a.InScope)
				}
			},
		},
		{
			name: "wl_omitted_leaf_paths_fields",
			op:   genWorkloadOp(rng, "wl_omitted_leaf_paths_fields"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) == 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >0)", s.OK, len(s.Actions))
				}
				a := s.Actions[0]
				if a.ProjectionError != "" || !a.InScope || len(a.LeafPaths) < 15 {
					t.Fatalf("action[0] = (proj=%q, in_scope=%v, leaves=%d), want (\"\", true, >=15)", a.ProjectionError, a.InScope, len(a.LeafPaths))
				}
			},
		},
		{name: "wl_stale_bad_unit_name", op: genWorkloadOp(rng, "wl_stale_bad_unit_name")},
		{name: "wl_long_name_bad_child_unit", op: genWorkloadOp(rng, "wl_long_name_bad_child_unit")},
		{name: "wl_boundary_59b_name", op: genWorkloadOp(rng, "wl_boundary_59b_name")},
		{name: "wl_boundary_251b_ok", op: genWorkloadOp(rng, "wl_boundary_251b_ok")},
		{
			name: "wl_dup_mount_invalid_then_valid",
			op:   genWorkloadOp(rng, "wl_dup_mount_invalid_then_valid"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) == 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >0)", s.OK, len(s.Actions))
				}
				a := s.Actions[0]
				if !a.InScope || a.UnitTemplate == nil || len(a.UnitTemplate.Containers) != 1 || len(a.UnitTemplate.Containers[0].Mounts) != 1 || a.UnitTemplate.Containers[0].Mounts[0].Source != "/host/s" {
					t.Fatalf("unexpected deduped mount action: %+v", a)
				}
			},
		},
		{
			name: "wl_dup_mount_valid_then_invalid",
			op:   genWorkloadOp(rng, "wl_dup_mount_valid_then_invalid"),
			check: func(t *testing.T, s esrStep) {
				if s.OK || s.ErrorClass != "invalid_spec" {
					t.Fatalf("got (ok=%v, error_class=%q), want (false, invalid_spec)", s.OK, s.ErrorClass)
				}
			},
		},
		{
			name: "wl_dup_env_and_refs_last_wins",
			op:   genWorkloadOp(rng, "wl_dup_env_and_refs_last_wins"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) == 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >0)", s.OK, len(s.Actions))
				}
				a := s.Actions[0]
				if a.UnitTemplate == nil || len(a.UnitTemplate.Containers) != 1 || len(a.UnitTemplate.Containers[0].Env) != 1 || a.UnitTemplate.Containers[0].Env[0].Value != "new" {
					t.Fatalf("unexpected deduped env: %+v", a.UnitTemplate)
				}
				if len(a.UnitRefs) != 1 || a.UnitRefs[0].Name != "new-cfg" {
					t.Fatalf("unexpected deduped refs: %+v", a.UnitRefs)
				}
			},
		},
		{
			name: "wl_dup_cond_last_wins",
			op:   genWorkloadOp(rng, "wl_dup_cond_last_wins"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) != 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, 0)", s.OK, len(s.Actions))
				}
			},
		},
		{name: "wl_stale_bad_foreign_unit", op: genWorkloadOp(rng, "wl_stale_bad_foreign_unit")},
		{name: "wl_prune_retired", op: genWorkloadOp(rng, "wl_prune_retired")},
		{name: "wl_converged_noop", op: genWorkloadOp(rng, "wl_converged_noop")},
		{name: "pl_invalid_name_underscore", op: genPlacementOp(rng, "pl_invalid_name_underscore")},
		{name: "pl_invalid_name_empty", op: genPlacementOp(rng, "pl_invalid_name_empty")},
		{name: "pl_invalid_name_too_long", op: genPlacementOp(rng, "pl_invalid_name_too_long")},
		{
			name: "pl_dup_cond_last_wins",
			op:   genPlacementOp(rng, "pl_dup_cond_last_wins"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) != 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, 0)", s.OK, len(s.Actions))
				}
			},
		},
		{
			name: "scope_leaf_empty_seg",
			op:   genInScopeOp(rng, "scope_leaf_empty_seg"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_leaf_dollar_seg",
			op:   genInScopeOp(rng, "scope_leaf_dollar_seg"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_leaf_ctrl_seg",
			op:   genInScopeOp(rng, "scope_leaf_ctrl_seg"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_leaf_meta_label_dollar_seg",
			op:   genInScopeOp(rng, "scope_leaf_meta_label_dollar_seg"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{name: "scope_leaf_dollar_seg_outside_rule", op: genInScopeOp(rng, "scope_leaf_dollar_seg_outside_rule")},
		{
			name: "scope_leaf_max_depth_ok",
			op:   genInScopeOp(rng, "scope_leaf_max_depth_ok"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK {
					t.Fatalf("got ok=false, want true")
				}
			},
		},
		{
			name: "scope_leaf_max_depth_exceeded",
			op:   genInScopeOp(rng, "scope_leaf_max_depth_exceeded"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_ref_proof_ok",
			op:   genInScopeOp(rng, "scope_ref_proof_ok"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK {
					t.Fatalf("got ok=false, want true")
				}
			},
		},
		{
			name: "scope_ref_proof_unit_source",
			op:   genInScopeOp(rng, "scope_ref_proof_unit_source"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_custom_ref_source_ok",
			op:   genInScopeOp(rng, "scope_custom_ref_source_ok"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK {
					t.Fatalf("got ok=false, want true")
				}
			},
		},
		{
			name: "scope_custom_ref_source_not_listed",
			op:   genInScopeOp(rng, "scope_custom_ref_source_not_listed"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_custom_ref_source_not_primary",
			op:   genInScopeOp(rng, "scope_custom_ref_source_not_primary"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_ref_proof_placement_denied",
			op:   genInScopeOp(rng, "scope_ref_proof_placement_denied"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_ref_proof_bad_source_name",
			op:   genInScopeOp(rng, "scope_ref_proof_bad_source_name"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_ref_proof_bad_source_group",
			op:   genInScopeOp(rng, "scope_ref_proof_bad_source_group"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_ref_proof_bad_source_kind",
			op:   genInScopeOp(rng, "scope_ref_proof_bad_source_kind"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{name: "scope_ref_proof_bad_source_name_no_backref", op: genInScopeOp(rng, "scope_ref_proof_bad_source_name_no_backref")},
		{name: "scope_ref_proof_non_primary_source", op: genInScopeOp(rng, "scope_ref_proof_non_primary_source")},
		{
			name: "wl_generation_zero",
			op:   genWorkloadOp(rng, "wl_generation_zero"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) < 2 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >=2)", s.OK, len(s.Actions))
				}
				stAct := s.Actions[len(s.Actions)-1]
				if stAct.Kind != "updateStatus" || stAct.WorkloadStatus == nil || stAct.WorkloadStatus.ObservedGeneration != 0 {
					t.Fatalf("unexpected status action: %+v", stAct)
				}
				if len(stAct.StatusPaths) != 7 {
					t.Fatalf("generation=0 status_paths len = %d (%v), want 7", len(stAct.StatusPaths), stAct.StatusPaths)
				}
				for _, p := range stAct.StatusPaths {
					if slices.Equal(p, []string{"status", "observedGeneration"}) {
						t.Fatalf("generation=0 status_paths unexpectedly included observedGeneration: %v", stAct.StatusPaths)
					}
				}
			},
		},
		{
			name: "wl_prune_retired_and_modified",
			op:   genWorkloadOp(rng, "wl_prune_retired_and_modified"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) == 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >0)", s.OK, len(s.Actions))
				}
				a := s.Actions[0]
				if a.Kind != "applyExact" || a.ExpectedRev != 7 || !a.InScope || a.UnitTemplate == nil || len(a.UnitTemplate.Containers) != 1 || a.UnitTemplate.Containers[0].Image != "registry.local/app:v2" {
					t.Fatalf("unexpected applyExact action: %+v", a)
				}
			},
		},
		{
			name: "wl_dup_mount_shadowed_options_apply",
			op:   genWorkloadOp(rng, "wl_dup_mount_shadowed_options_apply"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK || len(s.Actions) == 0 {
					t.Fatalf("got (ok=%v, actions=%d), want (true, >0)", s.OK, len(s.Actions))
				}
				a := s.Actions[0]
				if a.Kind != "applyExact" || a.ExpectedRev != 7 || !a.InScope {
					t.Fatalf("expected applyExact for shadowed mount options, got %+v", a)
				}
			},
		},
		{
			name: "scope_status_empty_prefix_denied",
			op:   genInScopeOp(rng, "scope_status_empty_prefix_denied"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_dup_gk_own_deny_then_allow",
			op:   genInScopeOp(rng, "scope_dup_gk_own_deny_then_allow"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK {
					t.Fatalf("got ok=false, want true")
				}
			},
		},
		{
			name: "scope_dup_gk_own_allow_then_deny",
			op:   genInScopeOp(rng, "scope_dup_gk_own_allow_then_deny"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "scope_dup_gk_status_deny_then_allow",
			op:   genInScopeOp(rng, "scope_dup_gk_status_deny_then_allow"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK {
					t.Fatalf("got ok=false, want true")
				}
			},
		},
		{
			name: "scope_dup_gk_status_allow_then_deny",
			op:   genInScopeOp(rng, "scope_dup_gk_status_allow_then_deny"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "disj_status_empty_prefix_vs_placement",
			op:   genScopesDisjointOp(rng, "disj_status_empty_prefix_vs_placement"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK {
					t.Fatalf("got ok=false, want true")
				}
			},
		},
		{
			name: "disj_status_empty_prefix_vs_empty_prefix",
			op:   genScopesDisjointOp(rng, "disj_status_empty_prefix_vs_empty_prefix"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "disj_dup_gk_own_last_wins_disjoint",
			op:   genScopesDisjointOp(rng, "disj_dup_gk_own_last_wins_disjoint"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK {
					t.Fatalf("got ok=false, want true")
				}
			},
		},
		{
			name: "disj_dup_gk_own_last_wins_overlap",
			op:   genScopesDisjointOp(rng, "disj_dup_gk_own_last_wins_overlap"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
		{
			name: "disj_dup_gk_status_last_wins_disjoint",
			op:   genScopesDisjointOp(rng, "disj_dup_gk_status_last_wins_disjoint"),
			check: func(t *testing.T, s esrStep) {
				if !s.OK {
					t.Fatalf("got ok=false, want true")
				}
			},
		},
		{
			name: "disj_dup_gk_status_last_wins_overlap",
			op:   genScopesDisjointOp(rng, "disj_dup_gk_status_last_wins_overlap"),
			check: func(t *testing.T, s esrStep) {
				if s.OK {
					t.Fatalf("got ok=true, want false")
				}
			},
		},
	}

	cases := make([]esrCase, len(previouslyDivergentAndAllowed))
	for i, tc := range previouslyDivergentAndAllowed {
		if d, excluded := esrMatchKnownDivergence(tc.op); excluded {
			t.Errorf("non-divergent case %q was over-matched by %q", tc.name, d.name)
		}
		cases[i] = esrCase{ID: i, Ops: []esrOp{tc.op}}
	}
	_, leanLines, leanResults := leanEsrResults(t, cases)
	for i, tc := range previouslyDivergentAndAllowed {
		goRes, err := runEsrCase(cases[i], esrHooks{})
		if err != nil {
			t.Fatalf("case %q go error: %v", tc.name, err)
		}
		if rawDiff := compareEsrResult(leanResults[i], goRes); rawDiff != "" {
			t.Fatalf("case %q diverged from Lean with zero masking: %s\nlean: %s", tc.name, rawDiff, leanLines[i])
		}
		if tc.check != nil {
			t.Run(tc.name, func(t *testing.T) {
				tc.check(t, goRes.Steps[0])
			})
		}
	}

	// Self-test that updateStatus status_paths genuinely differs in emitted sequence order
	// between Lean (spec/Nayutar/Esr.lean:582-603) and Go (core/work/schemas.go:646-660,933;
	// core/controller/reconciler.go:316-331) while matching as a sorted multiset.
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
		t.Logf("confirmed updateStatus.status_paths order-only normalization (spec/Nayutar/Esr.lean:582-603 vs core/work/schemas.go:646-660,933): %s", rawOrderDiff)
	}
	if !foundUpdateStatus {
		t.Fatalf("updateStatus ordering self-test produced no updateStatus action")
	}
}

type esrInvalidScopeCase struct {
	name  string
	scope esrScopeWire
}

func esrInvalidScopeRuleCases() []esrInvalidScopeCase {
	unitGK := esrGroupKindWire{Group: work.GroupWork, Kind: work.KindUnit}
	mk := func(name string, own []esrOwnershipEntryWire) esrScopeWire {
		return makeCustomScopeWire(
			name,
			[]string{"acme"},
			[]esrGroupKindWire{unitGK},
			[]esrGroupKindWire{},
			[]esrWritePermWire{{Group: work.GroupWork, Kind: work.KindUnit, Entrance: "spec", Verb: "apply"}},
			own,
			[]esrStatusPrefixEntryWire{},
		)
	}
	return []esrInvalidScopeCase{
		{
			name: "root_non_empty_prefix",
			scope: mk("bad-root", []esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "root", PrefixPath: []string{"spec"}, AllowDelete: true}},
			}}),
		},
		{
			name: "subtree_empty_prefix",
			scope: mk("bad-subtree-empty", []esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{}, AllowDelete: true}},
			}}),
		},
		{
			name: "exact_empty_prefix",
			scope: mk("bad-exact-empty", []esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "exact", PrefixPath: []string{}, AllowDelete: true}},
			}}),
		},
		{
			name: "exact_dollar_segment",
			scope: mk("bad-exact-dollar", []esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "exact", PrefixPath: []string{"spec", "$bad"}, AllowDelete: true}},
			}}),
		},
		{
			name: "subtree_control_segment",
			scope: mk("bad-subtree-ctrl", []esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "subtree", PrefixPath: []string{"spec", "\t"}, AllowDelete: true}},
			}}),
		},
		{
			name: "exact_exceeds_max_depth",
			scope: mk("bad-exact-depth", []esrOwnershipEntryWire{{
				Group: work.GroupWork, Kind: work.KindUnit,
				Rules: []esrScopeRuleWire{{MatchKind: "exact", PrefixPath: esrSpecPathOfLen(ownership.MaxPathDepth + 2), AllowDelete: true}},
			}}),
		},
		{
			name: "shadowed_invalid_root_in_dup_gk",
			scope: mk("bad-shadowed-root", []esrOwnershipEntryWire{
				{
					Group: work.GroupWork, Kind: work.KindUnit,
					Rules: []esrScopeRuleWire{{MatchKind: "root", PrefixPath: []string{"spec"}, AllowDelete: true}},
				},
				{
					Group: work.GroupWork, Kind: work.KindUnit,
					Rules: esrWorkloadTemplateScopeRules(),
				},
			}),
		},
	}
}

func TestEsrInvalidScopeRuleRejectedByBothGoAndLean(t *testing.T) {
	plScope := makePlacementScopeWire("acme")
	req := esrRequestWire{
		Tenant:      "acme",
		Object:      esrObjRefWire{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"},
		Entrance:    "spec",
		Verb:        "apply",
		LeafPaths:   [][]string{{"spec", "containers", "main", "image"}},
		StatusPaths: [][]string{},
	}
	for _, tc := range esrInvalidScopeRuleCases() {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := toControllerScope(tc.scope); err == nil {
				t.Fatalf("Go toControllerScope unexpectedly accepted invalid scope rule %q", tc.name)
			}
			scCopy := tc.scope
			ops := []struct {
				label string
				op    esrOp
			}{
				{
					label: "in_scope",
					op:    esrOp{Op: "in_scope", Scope: &scCopy, Request: &req},
				},
				{
					label: "scopes_disjoint",
					op:    esrOp{Op: "scopes_disjoint", ScopeA: &scCopy, ScopeB: &plScope},
				},
			}
			for _, sub := range ops {
				c := esrCase{ID: 0, Ops: []esrOp{sub.op}}
				if _, err := runEsrCase(c, esrHooks{}); err == nil {
					t.Fatalf("Go runEsrCase(%s) accepted invalid scope rule %q", sub.label, tc.name)
				}
				encoded := encodeEsrCases(t, []esrCase{c})
				if _, err := RunModel("esr", encoded); err == nil {
					t.Fatalf("Lean nayutar-drt esr (%s) accepted invalid scope rule %q", sub.label, tc.name)
				} else if !strings.Contains(err.Error(), "invalid scope rule") {
					t.Fatalf("Lean nayutar-drt esr (%s) error = %v, want substring %q", sub.label, err, "invalid scope rule")
				}
			}
		})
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

func assertEsrRankEncodedRequestsValid(t *testing.T, encoded [][]byte) {
	t.Helper()
	checkArr := func(ctx string, raw json.RawMessage) []json.RawMessage {
		t.Helper()
		var elems []json.RawMessage
		if err := decodeStrictJSON(raw, &elems); err != nil || elems == nil {
			t.Fatalf("%s: expected non-null JSON array, got %s (err=%v)", ctx, raw, err)
		}
		return elems
	}
	checkTmpl := func(ctx string, raw json.RawMessage) {
		t.Helper()
		obj, err := decodeObject(raw, "containers", "runtime_class", "restart",
			"stop_grace_ms", "backoff_base_ms", "backoff_max_ms", "backoff_reset_ms",
			"devices", "device_topology")
		if err != nil {
			t.Fatalf("%s: %v", ctx, err)
		}
		for _, k := range []string{"devices", "device_topology"} {
			if _, err := decodeEsrLeafSlice(obj[k]); err != nil {
				t.Fatalf("%s.%s: %v", ctx, k, err)
			}
		}
		for ci, cr := range checkArr(ctx+".containers", obj["containers"]) {
			cctx := fmt.Sprintf("%s.containers[%d]", ctx, ci)
			co, err := decodeObject(cr, "name", "order", "image", "command", "args", "env", "mounts", "working_dir")
			if err != nil {
				t.Fatalf("%s: %v", cctx, err)
			}
			if _, err := decodeString(co["name"]); err != nil {
				t.Fatalf("%s.name: %v", cctx, err)
			}
			if _, err := decodeEsrInt64(co["order"]); err != nil {
				t.Fatalf("%s.order: %v", cctx, err)
			}
			if _, err := decodeString(co["image"]); err != nil {
				t.Fatalf("%s.image: %v", cctx, err)
			}
			for _, k := range []string{"command", "args", "env"} {
				checkArr(cctx+"."+k, co[k])
			}
			for i, mr := range checkArr(cctx+".mounts", co["mounts"]) {
				mo, err := decodeObject(mr, "key", "source", "destination", "mount_type", "options")
				if err != nil {
					t.Fatalf("%s.mounts[%d]: %v", cctx, i, err)
				}
				checkArr(fmt.Sprintf("%s.mounts[%d].options", cctx, i), mo["options"])
			}
			if _, err := decodeString(co["working_dir"]); err != nil {
				t.Fatalf("%s.working_dir: %v", cctx, err)
			}
		}
		if _, err := decodeString(obj["runtime_class"]); err != nil {
			t.Fatalf("%s.runtime_class: %v", ctx, err)
		}
		if _, err := decodeString(obj["restart"]); err != nil {
			t.Fatalf("%s.restart: %v", ctx, err)
		}
		for _, k := range []string{"stop_grace_ms", "backoff_base_ms", "backoff_max_ms", "backoff_reset_ms"} {
			if _, err := decodeOptNonNegInt64(obj[k]); err != nil {
				t.Fatalf("%s.%s: %v", ctx, k, err)
			}
		}
	}
	checkSpec := func(ctx string, raw json.RawMessage) {
		t.Helper()
		obj, err := decodeObject(raw, "replicas", "template", "refs")
		if err != nil {
			t.Fatalf("%s: %v", ctx, err)
		}
		if _, err := decodeNonNegInt64(obj["replicas"]); err != nil {
			t.Fatalf("%s.replicas: %v", ctx, err)
		}
		checkTmpl(ctx+".template", obj["template"])
		checkArr(ctx+".refs", obj["refs"])
	}
	checkDesired := func(ctx string, raw json.RawMessage) {
		t.Helper()
		obj, err := decodeObject(raw, "name", "uid", "generation", "spec")
		if err != nil {
			t.Fatalf("%s: %v", ctx, err)
		}
		if _, err := decodeString(obj["uid"]); err != nil {
			t.Fatalf("%s.uid: %v", ctx, err)
		}
		if _, err := decodeNonNegInt64(obj["generation"]); err != nil {
			t.Fatalf("%s.generation: %v", ctx, err)
		}
		checkSpec(ctx+".spec", obj["spec"])
	}
	checkWorkload := func(ctx string, raw json.RawMessage) {
		t.Helper()
		obj, err := decodeObject(raw, "name", "uid", "generation", "revision", "spec", "status", "has_status")
		if err != nil {
			t.Fatalf("%s: %v", ctx, err)
		}
		if _, err := decodeString(obj["uid"]); err != nil {
			t.Fatalf("%s.uid: %v", ctx, err)
		}
		for _, k := range []string{"generation", "revision"} {
			if _, err := decodeNonNegInt64(obj[k]); err != nil {
				t.Fatalf("%s.%s: %v", ctx, k, err)
			}
		}
		checkSpec(ctx+".spec", obj["spec"])
		if _, err := decodeEsrWorkloadStatus(obj["status"]); err != nil {
			t.Fatalf("%s.status: %v", ctx, err)
		}
		if _, err := decodeBool(obj["has_status"]); err != nil {
			t.Fatalf("%s.has_status: %v", ctx, err)
		}
	}
	checkUnits := func(ctx string, raw json.RawMessage) {
		t.Helper()
		for i, ur := range checkArr(ctx, raw) {
			uo, err := decodeObject(ur, "name", "uid", "generation", "revision", "spec", "status", "has_status")
			if err != nil {
				t.Fatalf("%s[%d]: %v", ctx, i, err)
			}
			if _, err := decodeString(uo["uid"]); err != nil {
				t.Fatalf("%s[%d].uid: %v", ctx, i, err)
			}
			for _, k := range []string{"generation", "revision"} {
				if _, err := decodeNonNegInt64(uo[k]); err != nil {
					t.Fatalf("%s[%d].%s: %v", ctx, i, k, err)
				}
			}
			so, err := decodeObject(uo["spec"], "owner", "owner_uid", "template", "refs", "placement")
			if err != nil {
				t.Fatalf("%s[%d].spec: %v", ctx, i, err)
			}
			if _, err := decodeString(so["owner_uid"]); err != nil {
				t.Fatalf("%s[%d].spec.owner_uid: %v", ctx, i, err)
			}
			checkArr(fmt.Sprintf("%s[%d].spec.owner", ctx, i), so["owner"])
			checkTmpl(fmt.Sprintf("%s[%d].spec.template", ctx, i), so["template"])
			checkArr(fmt.Sprintf("%s[%d].spec.refs", ctx, i), so["refs"])
			if _, err := decodeEsrPlacement(so["placement"]); err != nil {
				t.Fatalf("%s[%d].spec.placement: %v", ctx, i, err)
			}
			sto, err := decodeObject(uo["status"], "phase", "conditions")
			if err != nil {
				t.Fatalf("%s[%d].status: %v", ctx, i, err)
			}
			ph, err := decodeString(sto["phase"])
			if err != nil || !slices.Contains(esrUnitPhases, ph) {
				t.Fatalf("%s[%d].status.phase: invalid %q (err=%v)", ctx, i, ph, err)
			}
			if _, err := decodeEsrCondSlice(sto["conditions"]); err != nil {
				t.Fatalf("%s[%d].status.conditions: %v", ctx, i, err)
			}
			if _, err := decodeBool(uo["has_status"]); err != nil {
				t.Fatalf("%s[%d].has_status: %v", ctx, i, err)
			}
		}
	}
	checkNodes := func(ctx string, raw json.RawMessage) {
		t.Helper()
		for i, nr := range checkArr(ctx, raw) {
			no, err := decodeObject(nr, "name", "state", "evictable", "cordoned")
			if err != nil {
				t.Fatalf("%s[%d]: %v", ctx, i, err)
			}
			st, err := decodeString(no["state"])
			if err != nil || !slices.Contains(esrNodeStates, st) {
				t.Fatalf("%s[%d].state: invalid %q (err=%v)", ctx, i, st, err)
			}
			if _, err := decodeBool(no["evictable"]); err != nil {
				t.Fatalf("%s[%d].evictable: %v", ctx, i, err)
			}
			if _, err := decodeBool(no["cordoned"]); err != nil {
				t.Fatalf("%s[%d].cordoned: %v", ctx, i, err)
			}
		}
	}
	for ci, line := range encoded {
		top, err := decodeObject(line, "id", "ops")
		if err != nil {
			t.Fatalf("case %d: %v", ci, err)
		}
		for oi, or := range checkArr(fmt.Sprintf("case[%d].ops", ci), top["ops"]) {
			var peek struct {
				Op string `json:"op"`
			}
			if err := json.Unmarshal(or, &peek); err != nil {
				t.Fatalf("case %d op %d: %v", ci, oi, err)
			}
			ctx := fmt.Sprintf("case[%d].ops[%d](%s)", ci, oi, peek.Op)
			switch peek.Op {
			case "workload_rank":
				obj, err := decodeObject(or, "op", "tenant", "desired", "workload", "units")
				if err != nil {
					t.Fatalf("%s: %v", ctx, err)
				}
				checkDesired(ctx+".desired", obj["desired"])
				checkWorkload(ctx+".workload", obj["workload"])
				checkUnits(ctx+".units", obj["units"])
			case "placement_rank":
				obj, err := decodeObject(or, "op", "nodes", "units")
				if err != nil {
					t.Fatalf("%s: %v", ctx, err)
				}
				checkNodes(ctx+".nodes", obj["nodes"])
				checkUnits(ctx+".units", obj["units"])
			case "projected_workload_matched":
				obj, err := decodeObject(or, "op", "expected_tenant", "store_rev", "tenant", "desired", "workload", "units")
				if err != nil {
					t.Fatalf("%s: %v", ctx, err)
				}
				if _, err := decodeNonNegInt64(obj["store_rev"]); err != nil {
					t.Fatalf("%s.store_rev: %v", ctx, err)
				}
				checkDesired(ctx+".desired", obj["desired"])
				checkWorkload(ctx+".workload", obj["workload"])
				checkUnits(ctx+".units", obj["units"])
			case "projected_placement_matched":
				obj, err := decodeObject(or, "op", "workload_name", "desired_nodes", "store_nodes", "units")
				if err != nil {
					t.Fatalf("%s: %v", ctx, err)
				}
				checkNodes(ctx+".desired_nodes", obj["desired_nodes"])
				checkNodes(ctx+".store_nodes", obj["store_nodes"])
				checkUnits(ctx+".units", obj["units"])
			case "absent_workload_rank", "projected_absent_workload_matched":
				obj, err := decodeObject(or, "op", "workload_name", "units")
				if err != nil {
					t.Fatalf("%s: %v", ctx, err)
				}
				if _, err := decodeString(obj["workload_name"]); err != nil {
					t.Fatalf("%s.workload_name: %v", ctx, err)
				}
				checkUnits(ctx+".units", obj["units"])
			}
		}
	}
}

func TestEsrGoCorpusAndHooksSelfCheck(t *testing.T) {
	cases := generateEsrCases(1, 50)
	encoded := encodeEsrCases(t, cases)
	assertEsrRankEncodedRequestsValid(t, encoded)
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

	boundaryCases := esrADR0071BoundaryCases(len(cases))
	_ = encodeEsrCases(t, boundaryCases)
	boundaryResults := make([]esrResult, len(boundaryCases))
	for i, tc := range boundaryCases {
		res, err := runEsrCase(tc, esrHooks{})
		if err != nil {
			t.Fatalf("boundary case %d runEsrCase error: %v", tc.ID, err)
		}
		line, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("boundary case %d marshal result: %v", tc.ID, err)
		}
		decoded, err := decodeEsrResult(line)
		if err != nil {
			t.Fatalf("boundary case %d decodeEsrResult: %v", tc.ID, err)
		}
		if diff := compareEsrResult(res, decoded); diff != "" {
			t.Fatalf("boundary case %d round-trip diff: %s", tc.ID, diff)
		}
		boundaryResults[i] = decoded
	}
	assertEsrADR0071BoundaryResults(t, boundaryResults)

	for _, tc := range esrInvalidScopeRuleCases() {
		if _, err := toControllerScope(tc.scope); err == nil {
			t.Fatalf("Go toControllerScope unexpectedly accepted invalid scope rule %q", tc.name)
		}
	}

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

func TestEsrApplyExactNodeScopeAndMeasureOffline(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	evalOne := func(op esrOp) esrStep {
		t.Helper()
		tc := esrCase{ID: 0, Ops: []esrOp{op}}
		res, err := runEsrCase(tc, esrHooks{})
		if err != nil {
			t.Fatalf("runEsrCase(%s): %v", op.Op, err)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal(%s): %v", op.Op, err)
		}
		dec, err := decodeEsrResult(raw)
		if err != nil {
			t.Fatalf("decode(%s): %v\nline: %s", op.Op, err, raw)
		}
		if diff := compareEsrResult(res, dec); diff != "" {
			t.Fatalf("round-trip(%s): %s", op.Op, diff)
		}
		return dec.Steps[0]
	}

	for _, prof := range []string{
		"wl_replace_container_same_order",
		"wl_replace_container_one_to_two",
		"wl_device_and_topology_replace",
	} {
		st := evalOne(genWorkloadOp(rng, prof))
		if !st.OK || len(st.Actions) == 0 {
			t.Fatalf("%s: got (ok=%v, actions=%d), want (true, >0)", prof, st.OK, len(st.Actions))
		}
		a := st.Actions[0]
		if a.Kind != "applyExact" || a.ExpectedRev != 6 || !a.InScope {
			t.Fatalf("%s: action[0] = (kind=%q, rev=%d, in_scope=%v), want (applyExact, 6, true)", prof, a.Kind, a.ExpectedRev, a.InScope)
		}
	}

	scopeWant := []struct {
		prof string
		want bool
	}{
		{"scope_wl_device_topology_ok", true},
		{"scope_wl_owner_uid_ok", true},
		{"scope_pl_owner_uid_denied", false},
		{"scope_wl_apply_exact_ok", true},
		{"scope_wl_apply_exact_empty_denied", false},
		{"scope_wl_prune_denied", false},
		{"scope_wl_apply_exact_cross_denied", false},
		{"scope_apply_exact_no_del_rule_denied", false},
		{"scope_apply_exact_mixed_del_rule_ok", true},
		{"scope_pl_apply_exact_ok", true},
		{"scope_pl_apply_exact_empty_denied", false},
		{"scope_pl_apply_exact_cross_denied", false},
		{"scope_node_read_ok", true},
		{"scope_node_sys_denied", false},
		{"scope_node_spec_denied", false},
		{"scope_node_update_status_denied", false},
		{"scope_node_patch_all_7_ok", true},
		{"scope_node_patch_scheduled_denied", false},
		{"scope_node_patch_evicted_denied", false},
		{"scope_node_patch_with_test_paths_ok", true},
		{"scope_patch_test_paths_only_denied", false},
		{"scope_patch_empty_status_paths_denied", false},
		{"scope_test_paths_on_update_status_denied", false},
		{"scope_test_paths_on_apply_denied", false},
		{"scope_test_paths_on_get_denied", false},
		{"scope_test_paths_on_sys_read_denied", false},
		{"scope_test_paths_non_primary_denied", false},
		{"scope_status_only_non_primary_ok", true},
		{"scope_test_paths_dotdot_denied", false},
		{"scope_test_paths_dot_denied", false},
		{"scope_test_paths_slash_denied", false},
		{"scope_test_paths_root_only_denied", false},
		{"scope_test_paths_bad_root_denied", false},
		{"scope_test_paths_dollar_denied", false},
		{"scope_test_paths_max_depth_ok", true},
		{"scope_test_paths_max_depth_exceeded", false},
		{"scope_status_path_root_only_denied", false},
		{"scope_status_path_dotdot_denied", false},
		{"scope_status_path_slash_denied", false},
		{"scope_status_path_non_status_root_denied", false},
	}
	for _, tc := range scopeWant {
		st := evalOne(genInScopeOp(rng, tc.prof))
		if st.OK != tc.want {
			t.Errorf("%s: ok=%v, want %v", tc.prof, st.OK, tc.want)
		}
	}

	disjWant := []struct {
		prof string
		want bool
	}{
		{"disj_canonical", true},
		{"disj_canonical_pl_wl", true},
		{"disj_canonical_wl_node", true},
		{"disj_canonical_node_wl", true},
		{"disj_canonical_pl_node", true},
		{"disj_canonical_node_pl", true},
		{"disj_apply_exact_overlap_spec", false},
		{"disj_apply_exact_disjoint_spec", true},
	}
	for _, tc := range disjWant {
		st := evalOne(genScopesDisjointOp(rng, tc.prof))
		if st.OK != tc.want {
			t.Errorf("%s: ok=%v, want %v", tc.prof, st.OK, tc.want)
		}
	}

	wlrWant := []struct {
		prof     string
		wantSpec int
	}{
		{"wlr_leaf_diff_extra_mount_default_bind", 12},
		{"wlr_leaf_diff_container_replace", 14},
		{"wlr_leaf_diff_opaque_devices", 14},
		{"wlr_leaf_diff_dup_keys_last_wins", 2},
		{"wlr_stale_owner_uid", 4},
	}
	for _, tc := range wlrWant {
		st := evalOne(genWorkloadRankOp(rng, tc.prof))
		if st.WorkloadSpecRank != tc.wantSpec {
			t.Errorf("%s: workload_spec_rank=%d, want %d", tc.prof, st.WorkloadSpecRank, tc.wantSpec)
		}
	}

	absOp := genWorkloadOp(rng, "wl_absent_parent_orphan_gc")
	absWlName := absOp.WorkloadSnap.WorkloadName
	absSt := evalOne(absOp)
	if !absSt.OK || len(absSt.Actions) != 2 {
		t.Fatalf("wl_absent_parent_orphan_gc: got (ok=%v, actions=%d), want (true, 2)", absSt.OK, len(absSt.Actions))
	}
	if a := absSt.Actions[0]; a.Kind != "deleteOrphan" || a.Name != absWlName+"-0" || a.ExpectedRev != 5 || a.ExpectedUID != "unit-uid-orphan-0" || !a.InScope {
		t.Fatalf("wl_absent_parent_orphan_gc action[0] = %+v", a)
	}
	if a := absSt.Actions[1]; a.Kind != "deleteOrphan" || a.Name != absWlName+"-1" || a.ExpectedRev != 7 || a.ExpectedUID != "unit-uid-orphan-1" || !a.InScope {
		t.Fatalf("wl_absent_parent_orphan_gc action[1] = %+v", a)
	}
	if st := evalOne(genWorkloadOp(rng, "wl_absent_parent_empty")); !st.OK || len(st.Actions) != 0 {
		t.Fatalf("wl_absent_parent_empty: got (ok=%v, actions=%d), want (true, 0)", st.OK, len(st.Actions))
	}
	staleOp := genWorkloadOp(rng, "wl_stale_uid_orphan_gc_and_suppress_create")
	staleWlName := staleOp.WorkloadSnap.WorkloadName
	staleSt := evalOne(staleOp)
	if !staleSt.OK || len(staleSt.Actions) != 3 {
		t.Fatalf("wl_stale_uid_orphan_gc_and_suppress_create: got (ok=%v, actions=%d), want (true, 3)", staleSt.OK, len(staleSt.Actions))
	}
	if a := staleSt.Actions[0]; a.Kind != "apply" || a.Name != staleWlName+"-1" || a.UnitOwnerUID != esrDefaultWlUID || !a.InScope {
		t.Fatalf("wl_stale_uid_orphan_gc_and_suppress_create action[0] = %+v", a)
	}
	if a := staleSt.Actions[1]; a.Kind != "deleteOrphan" || a.Name != staleWlName+"-0" || a.ExpectedRev != 6 || a.ExpectedUID != "unit-uid-stale-0" || !a.InScope {
		t.Fatalf("wl_stale_uid_orphan_gc_and_suppress_create action[1] = %+v", a)
	}
	if a := staleSt.Actions[2]; a.Kind != "updateStatus" || !a.InScope {
		t.Fatalf("wl_stale_uid_orphan_gc_and_suppress_create action[2] = %+v", a)
	}
	for _, prof := range []string{"wl_missing_uid_error", "wl_name_mismatch_error"} {
		if st := evalOne(genWorkloadOp(rng, prof)); st.OK || st.ErrorClass != "other" {
			t.Fatalf("%s: got (ok=%v, error_class=%q), want (false, other)", prof, st.OK, st.ErrorClass)
		}
	}
	awrWant := []struct {
		prof     string
		wantRank int
	}{
		{"awr_empty", 0},
		{"awr_orphans_and_standalone", 4},
		{"awr_dup_owned_last_wins", 2},
	}
	for _, tc := range awrWant {
		if st := evalOne(genAbsentWorkloadRankOp(rng, tc.prof)); st.AbsentWorkloadSpecRank != tc.wantRank {
			t.Errorf("%s: absent_workload_spec_rank=%d, want %d", tc.prof, st.AbsentWorkloadSpecRank, tc.wantRank)
		}
	}
	awmWant := []struct {
		prof string
		want bool
	}{
		{"awm_empty_matched", true},
		{"awm_only_standalone_and_foreign", true},
		{"awm_has_orphan_unmatched", false},
	}
	for _, tc := range awmWant {
		if st := evalOne(genProjectedAbsentWorkloadMatchedOp(rng, tc.prof)); st.OK != tc.want {
			t.Errorf("%s: ok=%v, want %v", tc.prof, st.OK, tc.want)
		}
	}

	plrWant := []struct {
		prof        string
		wantSpec    int
		wantMeasure int
	}{
		{"plr_evict_devices_measure_3", 2, 3},
		{"plr_evict_devices_after_prune_measure_2", 2, 2},
		{"plr_evict_devices_after_apply_measure_0", 0, 0},
	}
	for _, tc := range plrWant {
		st := evalOne(genPlacementRankOp(rng, tc.prof))
		if st.PlacementSpecRank != tc.wantSpec || st.PlacementSpecMeasure != tc.wantMeasure {
			t.Errorf("%s: got (spec=%d, measure=%d), want (%d, %d)",
				tc.prof, st.PlacementSpecRank, st.PlacementSpecMeasure, tc.wantSpec, tc.wantMeasure)
		}
	}
}
