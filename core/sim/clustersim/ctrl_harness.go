package clustersim

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	// ControllerWorkload is the default logical name of the workload controller.
	ControllerWorkload = "workload"
	// ControllerPlacement is the default logical name of the unit-placement controller.
	ControllerPlacement = "unit-placement"
	// ActorAdmin identifies scripted administrator writes in ledgers and watch history.
	ActorAdmin = "admin"
	// ActorNode identifies periodic node-runtime status writes in ledgers and watch history.
	ActorNode = "node"
	// ActorRogue identifies foreign non-controller writes (e.g. K201 probes).
	ActorRogue = "rogue"

	// DefaultNodeTickMs is the default fixed periodic tick interval of the simulated node runtime actor.
	DefaultNodeTickMs int64 = 100
	// DefaultPerturbationRestartDelayMs is the restart delay after an intermediate crash in delayed runs.
	DefaultPerturbationRestartDelayMs int64 = 10
	// DefaultMaxRecoveryEvents is the fallback recovery-phase controller event cap when none is given.
	DefaultMaxRecoveryEvents = 100_000
	// DefaultMaxTotalSteps is the fallback Queue.Step cap preventing runaway loops with periodic timers.
	DefaultMaxTotalSteps = 1_000_000

	controllerObjectsRandStream uint64 = 10
	controllerStreamBase        uint64 = (1 << 20) + 100
	controllerStreamStride      uint64 = 10_000
)

// Single-line switchable defaults allowing go test -overlay sabotage builds without editing test files.
const (
	defaultMutSerializeControllers             = false
	defaultMutFirstReadFromLiveStore           = false
	defaultMutAdvanceSelfSnapshotOnWrite       = false
	defaultMutZeroImmediateRetries             = false
	defaultMutDisableRequeue                   = false
	defaultMutSuppressPerturbations            = false
	defaultMutReuseStaleNonTargetInputsOnRetry = false
	defaultMutInjectOnlyNoInterleave           = false
)

var (
	// PrincipalAdmin is the default administrator principal for scripted writes.
	PrincipalAdmin = identity.Principal{Type: "User", ID: "admin"}
	// PrincipalWorkload is the default ServiceAccount principal for the workload controller.
	PrincipalWorkload = identity.Principal{Type: "ServiceAccount", ID: "workload"}
	// PrincipalPlacement is the default ServiceAccount principal for the unit-placement controller.
	PrincipalPlacement = identity.Principal{Type: "ServiceAccount", ID: "unit-placement"}
	// PrincipalRogue is the default foreign principal for ownership-conflict probes.
	PrincipalRogue = identity.Principal{Type: "User", ID: "rogue"}

	errInstanceCrashed = errors.New("clustersim: controller instance crashed")
	errPartitioned     = errors.New("clustersim: simulated network partition")
)

type ctrlAllowAllRefs struct{}

func (ctrlAllowAllRefs) Authorize(refs.Request) bool { return true }

// ControllerScopeResolver binds the standard simulation principals to ownership actor IDs and scopes.
func ControllerScopeResolver(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
	actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
	if err != nil {
		return "", ownership.Scope{}, err
	}
	switch p {
	case PrincipalAdmin, PrincipalRogue:
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
	case PrincipalWorkload:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
		}
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermRegular), nil
	case PrincipalPlacement:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return ownership.ActorID(actor), work.PlacementUnitScope(), nil
		}
		return "", ownership.Scope{}, errors.New("unit-placement only writes unit objects")
	default:
		return "", ownership.Scope{}, errors.New("unknown principal")
	}
}

// UnitOwnerKeyFunc maps work.nayutar/unit watch events to their owning workload name.
func UnitOwnerKeyFunc(tenantName string) func(ev watchcache.Event) (string, bool) {
	return func(ev watchcache.Event) (string, bool) {
		parsed, err := keyspace.ParseRel(tenantName, ev.Key)
		if err != nil {
			return "", false
		}
		if ev.Type == watchcache.EventPut && len(ev.Value) > 0 {
			if doc, derr := resource.DecodeObject(parsed.Object, ev.Value, ev.Rev); derr == nil {
				if u, uerr := controller.DecodeUnitItem(doc); uerr == nil {
					if owner, ok := controller.ParseWorkloadFromUnitName(u); ok {
						return owner, true
					}
					return "", false
				}
			}
		}
		if idx := strings.LastIndex(parsed.Object.Name, "-"); idx > 0 {
			return parsed.Object.Name[:idx], true
		}
		return "", false
	}
}

// RunUnitToRunningPhase drives the pure container lifecycle machine for unitName to Running.
func RunUnitToRunningPhase(tenantName, unitName string, spec work.UnitSpec, nowMs int64) (work.Phase, error) {
	specRec, err := work.EncodeUnitSpec(spec)
	if err != nil {
		return "", err
	}
	nu, err := work.ToNodeUnit(tenantName, unitName, specRec)
	if err != nil {
		return "", err
	}
	st := lifecycle.InitState(nu.Lifecycle.ContainerCount)
	st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvStartRequested, NowMs: nowMs})
	maxSteps := 1 + nu.Lifecycle.CNICount + 3*nu.Lifecycle.ContainerCount + 4
	for range maxSteps {
		if !lifecycle.WellFormed(nu.Lifecycle, st) {
			return "", fmt.Errorf("clustersim: unit %s lifecycle not well-formed in phase %s", unitName, st.Phase)
		}
		if st.Phase == lifecycle.PhaseRunning {
			return work.ProjectLifecyclePhase(st), nil
		}
		act := lifecycle.NextStep(nu.Lifecycle, st, nowMs)
		switch act.Kind {
		case lifecycle.ActionCreateNetns:
			st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvNetnsCreated, NowMs: nowMs})
		case lifecycle.ActionAddCNI:
			st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvCNIAdded, CNIIndex: act.CNIIndex, NowMs: nowMs})
		case lifecycle.ActionEnsureImage:
			st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvImageReady, ContainerIndex: act.ContainerIndex, NowMs: nowMs})
		case lifecycle.ActionCreateContainer:
			st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvContainerCreated, ContainerIndex: act.ContainerIndex, NowMs: nowMs})
		case lifecycle.ActionStartTask:
			st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvTaskStarted, ContainerIndex: act.ContainerIndex, NowMs: nowMs})
		default:
			return "", fmt.Errorf("clustersim: unit %s unexpected lifecycle action %s in phase %s", unitName, act.Kind, st.Phase)
		}
	}
	return "", fmt.Errorf("clustersim: unit %s did not reach running phase (stuck in %s)", unitName, st.Phase)
}

// ConflictClass attributes a rejected backend write over its revision interval.
type ConflictClass uint8

const (
	ConflictNone ConflictClass = iota
	ConflictRealCAS
	ConflictSelf
	ConflictEnv
	ConflictInjected
	ConflictNonBodyTxn
)

// String returns the canonical token for c.
func (c ConflictClass) String() string {
	switch c {
	case ConflictRealCAS:
		return "real_cas"
	case ConflictSelf:
		return "self"
	case ConflictEnv:
		return "env"
	case ConflictInjected:
		return "injected"
	case ConflictNonBodyTxn:
		return "non_body_txn"
	default:
		return "none"
	}
}

// WriteLedgerEntry records one committed object write that advanced the store revision.
type WriteLedgerEntry struct {
	Object       keyspace.Object
	ModRev       store.Rev
	Writer       string
	IsController bool
	Op           string
}

// WriteLedger holds all committed object writes grouped by target for interval conflict attribution.
type WriteLedger struct {
	byObj map[keyspace.Object][]WriteLedgerEntry
	all   []WriteLedgerEntry
}

// NewWriteLedger constructs an empty WriteLedger.
func NewWriteLedger() *WriteLedger {
	return &WriteLedger{
		byObj: make(map[keyspace.Object][]WriteLedgerEntry),
	}
}

// Record appends e to the ledger.
func (l *WriteLedger) Record(e WriteLedgerEntry) {
	l.byObj[e.Object] = append(l.byObj[e.Object], e)
	l.all = append(l.all, e)
}

// EntriesFor returns all recorded writes for obj in commit order.
func (l *WriteLedger) EntriesFor(obj keyspace.Object) []WriteLedgerEntry {
	if l == nil {
		return nil
	}
	return l.byObj[obj]
}

// All returns a copy of every recorded write in commit order.
func (l *WriteLedger) All() []WriteLedgerEntry {
	if l == nil {
		return nil
	}
	return slices.Clone(l.all)
}

// RejectedWriteInput describes one rejected backend write for ClassifyRejectedWrite.
type RejectedWriteInput struct {
	WriterController string
	Object           keyspace.Object
	ExpectedRev      int64
	ObservedRev      store.Rev
	CreateOnly       bool
	RejectStoreRev   store.Rev
	HasBodyCheck     bool
	BodyExists       bool
	CurrentBodyRev   store.Rev
	Err              error
	Injected         bool
	NonBodyTxnFail   bool
}

// ClassifyRejectedWrite attributes a rejected write using the half-open interval (lower, RejectStoreRev].
// If both another controller and WriterController wrote in the interval, ConflictRealCAS wins.
func ClassifyRejectedWrite(ledger *WriteLedger, in RejectedWriteInput) ConflictClass {
	if in.Err == nil {
		return ConflictNone
	}
	if in.Injected {
		return ConflictInjected
	}
	if in.NonBodyTxnFail {
		return ConflictNonBodyTxn
	}
	if !resource.IsTransientCASConflict(in.Err) && !wire.IsCasConflict(in.Err) {
		var ee *envelope.Error
		if errors.As(in.Err, &ee) && ee.Kind == envelope.ErrConflict && ee.Path != resource.RevisionPath {
			return ConflictNonBodyTxn
		}
		var pe *patch.Error
		if errors.As(in.Err, &pe) && pe.Kind == patch.Conflict && pe.Path != resource.RevisionPath {
			return ConflictNonBodyTxn
		}
		return ConflictNone
	}
	if in.CreateOnly {
		if in.HasBodyCheck && !in.BodyExists {
			return ConflictNonBodyTxn
		}
	} else if in.ExpectedRev > 0 && in.BodyExists && int64(in.CurrentBodyRev) == in.ExpectedRev {
		return ConflictNonBodyTxn
	}

	lower := store.Rev(in.ExpectedRev)
	if in.CreateOnly && in.ObservedRev > lower {
		lower = in.ObservedRev
	}
	sawOther := false
	sawSelf := false
	for _, e := range ledger.EntriesFor(in.Object) {
		if e.ModRev <= lower || e.ModRev > in.RejectStoreRev {
			continue
		}
		if !e.IsController {
			continue
		}
		if e.Writer != in.WriterController {
			sawOther = true
		} else {
			sawSelf = true
		}
	}
	if sawOther {
		return ConflictRealCAS
	}
	if sawSelf {
		return ConflictSelf
	}
	return ConflictEnv
}

// RecordedObjectInput records the last answer returned to a reconcile for one object key.
type RecordedObjectInput struct {
	Object         keyspace.Object
	Exists         bool
	Doc            lkal.Record
	ReadRev        store.Rev
	StoreRevAtRead store.Rev
	FromSnapshot   bool
}

// RecordedListInput records the last answer returned to a reconcile for one (tenant, group, kind) list.
type RecordedListInput struct {
	Kind           KindKey
	Items          []lkal.Record
	ReadRev        store.Rev
	StoreRevAtRead store.Rev
	FromSnapshot   bool
}

// RecordedNodesInput records the last ListNodes and ListNodeHealth answers returned to a reconcile.
type RecordedNodesInput struct {
	HasRead           bool
	HasHealth         bool
	Nodes             []liveness.Record
	NodeHealth        []nodehealth.Record
	ReadRev           store.Rev
	StoreRevAtRead    store.Rev
	MatchedLiveAtRead bool
}

// InputSnapshot captures the inputs consumed by a reconcile (either initialInputs or retryInputs).
type InputSnapshot struct {
	Objects map[keyspace.Object]RecordedObjectInput
	Lists   map[KindKey]RecordedListInput
	Nodes   RecordedNodesInput
}

func newInputSnapshot() InputSnapshot {
	return InputSnapshot{
		Objects: make(map[keyspace.Object]RecordedObjectInput),
		Lists:   make(map[KindKey]RecordedListInput),
	}
}

// Clone returns a deep copy of s.
func (s InputSnapshot) Clone() InputSnapshot {
	cp := InputSnapshot{
		Objects: make(map[keyspace.Object]RecordedObjectInput, len(s.Objects)),
		Lists:   make(map[KindKey]RecordedListInput, len(s.Lists)),
		Nodes: RecordedNodesInput{
			HasRead:           s.Nodes.HasRead,
			HasHealth:         s.Nodes.HasHealth,
			Nodes:             slices.Clone(s.Nodes.Nodes),
			NodeHealth:        cloneNodeHealthRecords(s.Nodes.NodeHealth),
			ReadRev:           s.Nodes.ReadRev,
			StoreRevAtRead:    s.Nodes.StoreRevAtRead,
			MatchedLiveAtRead: s.Nodes.MatchedLiveAtRead,
		},
	}
	for k, v := range s.Objects {
		v.Doc = cloneLKALRecord(v.Doc)
		cp.Objects[k] = v
	}
	for k, v := range s.Lists {
		items := make([]lkal.Record, len(v.Items))
		for i, doc := range v.Items {
			items[i] = cloneLKALRecord(doc)
		}
		v.Items = items
		cp.Lists[k] = v
	}
	return cp
}

// ClusterStoreSnapshot captures live store envelopes and node liveness records for test-side inspection
// without scheduling queue events or perturbing TraceHash.
type ClusterStoreSnapshot struct {
	Rev        store.Rev
	Workloads  []lkal.Record
	Units      []lkal.Record
	Nodes      []liveness.Record
	NodeHealth []nodehealth.Record
	NodeRev    store.Rev
}

// WriteObservation describes one fired controller backend write passed to observers and results.
type WriteObservation struct {
	Controller              string
	Role                    ControllerRole
	Incarnation             uint64
	ReconcileKey            string
	ReconcileSeq            uint64
	Op                      string
	Object                  keyspace.Object
	IsSpecWrite             bool
	IsStatusWrite           bool
	InRecovery              bool
	NowMs                   int64
	RevBefore               store.Rev
	RevAfter                store.Rev
	ExpectedRev             int64
	ObservedRev             store.Rev
	CreateOnly              bool
	ExistedBefore           bool
	Created                 bool
	StoreChanged            bool
	BeforeDoc               *lkal.Record
	AfterDoc                *lkal.Record
	BeforeStore             *ClusterStoreSnapshot
	AfterStore              *ClusterStoreSnapshot
	Inputs                  InputSnapshot
	InitialInputs           InputSnapshot
	IsRetry                 bool
	RetryAfterConflict      ConflictClass
	RetryUsedFreshNonTarget bool
	Err                     error
	Injected                bool
	Conflict                ConflictClass
}

// StepObservation describes the completion of one RunnerCore.ProcessKey step.
type StepObservation struct {
	Controller string
	Key        string
	Err        error
	Requeue    bool
	Delay      time.Duration
	InRecovery bool
	NowMs      int64
}

// ControllerRole identifies the built-in or custom controller template for a ControllerSpec.
type ControllerRole uint8

const (
	RoleWorkload ControllerRole = iota + 1
	RolePlacement
	RoleCustom
)

// ControllerSpec configures one logical controller managed by ControllerHarness.
type ControllerSpec struct {
	Name            string
	Role            ControllerRole
	Tenant          string
	Scope           controller.ControllerScope
	Principal       identity.Principal
	Watches         []controller.WatchSource
	Reconcile       func(ctx context.Context, client *controller.ScopedClient, tenantName, key string) error
	RandStreamBase  uint64
	MaxRetries      int
	BaseBackoff     time.Duration
	MaxBackoff      time.Duration
	RequeueDelay    time.Duration
	RequeueMaxDelay time.Duration
	ResyncInterval  time.Duration
}

// AdminWriteKind selects the store operation performed by an AdminWrite.
type AdminWriteKind uint8

const (
	AdminCreateWorkload AdminWriteKind = iota + 1
	AdminUpdateWorkload
	AdminDeleteWorkload
	AdminApplyUnit
	AdminDeleteUnit
	AdminCustom
)

// AdminWrite is one scripted administrator/environment write in a controller simulation scenario.
type AdminWrite struct {
	AtMs      int64
	Kind      AdminWriteKind
	Tenant    string
	Name      string
	Principal identity.Principal
	Workload  work.WorkloadSpec
	Unit      work.UnitSpec
	Tag       string
	Custom    func(ctx context.Context, objs *resource.Objects, st tenant.Store) error
}

// NodeEventKind selects a node liveness transition in a scenario script.
type NodeEventKind uint8

const (
	NodeSetReady NodeEventKind = iota + 1
	NodeSetNotReady
	NodeGrantEviction
	NodeEvict
)

// NodeScriptEvent schedules one liveness registry transition on Node at AtMs.
type NodeScriptEvent struct {
	AtMs int64
	Node string
	Kind NodeEventKind
}

// LifecycleEventKind selects a scripted controller crash, restart, or network partition transition.
type LifecycleEventKind uint8

const (
	LifecycleCrash LifecycleEventKind = iota + 1
	LifecycleRestart
	LifecyclePartitionStart
	LifecyclePartitionEnd
)

// ControllerLifecycleEvent schedules a scripted controller lifecycle transition at AtMs.
type ControllerLifecycleEvent struct {
	AtMs       int64
	Controller string
	Kind       LifecycleEventKind
}

// CustomScriptEvent executes an arbitrary callback against the harness at AtMs.
type CustomScriptEvent struct {
	AtMs int64
	Tag  string
	Fn   func(ctx context.Context, h *ControllerHarness) error
}

// FaultConfig configures optional fault-phase random injection (stopped at QuiescenceMs and disabled when JitterFree).
type FaultConfig struct {
	CASPermille        int
	K502CommitPermille int
	K502AbortPermille  int
	ReadErrPermille    int
	MaxInjected        int
}

// ControllerSimMutations holds sabotage hooks for verifying test gates; the zero value changes nothing.
type ControllerSimMutations struct {
	SerializeControllers             bool
	FirstReadFromLiveStore           bool
	AdvanceSelfSnapshotOnWrite       bool
	ZeroImmediateRetries             bool
	DisableRequeue                   bool
	SuppressPerturbations            bool
	ReuseStaleNonTargetInputsOnRetry bool
	InjectOnlyNoInterleave           bool
	ExtraFaultInjectionPermille      int
	FlipFlopSpecWrite                bool
	DropUnitWatchMapping             bool
	DropUnitResync                   bool
	DisableResync                    bool
	ExtraDeleteCreateOnRestart       bool
	WorsenSpecRankInRecovery         bool
	SkipAbsentWorkloadGC             bool
}

func resolveControllerMutations(m ControllerSimMutations) ControllerSimMutations {
	m.SerializeControllers = m.SerializeControllers || defaultMutSerializeControllers
	m.FirstReadFromLiveStore = m.FirstReadFromLiveStore || defaultMutFirstReadFromLiveStore
	m.AdvanceSelfSnapshotOnWrite = m.AdvanceSelfSnapshotOnWrite || defaultMutAdvanceSelfSnapshotOnWrite
	m.ZeroImmediateRetries = m.ZeroImmediateRetries || defaultMutZeroImmediateRetries
	m.DisableRequeue = m.DisableRequeue || defaultMutDisableRequeue
	m.SuppressPerturbations = m.SuppressPerturbations || defaultMutSuppressPerturbations
	m.ReuseStaleNonTargetInputsOnRetry = m.ReuseStaleNonTargetInputsOnRetry || defaultMutReuseStaleNonTargetInputsOnRetry
	m.InjectOnlyNoInterleave = m.InjectOnlyNoInterleave || defaultMutInjectOnlyNoInterleave
	if m.InjectOnlyNoInterleave {
		m.SerializeControllers = true
		m.FirstReadFromLiveStore = true
		if m.ExtraFaultInjectionPermille <= 0 {
			m.ExtraFaultInjectionPermille = 300
		}
	}
	return m
}

// ControllerSimConfig parameterizes a deterministic coroutine-based controller simulation.
type ControllerSimConfig struct {
	Seed                       uint64
	Tenant                     string
	Nodes                      []string
	Controllers                []ControllerSpec
	MaxDelayMs                 int64
	JitterFree                 bool
	NodeTickMs                 int64         // 0 => DefaultNodeTickMs (100), < 0 => disabled
	ResyncInterval             time.Duration // 0 => controller.DefaultResyncInterval (30s), < 0 => disabled
	QuiescenceMs               int64
	PerturbationRestartDelayMs int64 // 0 => DefaultPerturbationRestartDelayMs (10) in delayed mode; always 1 in JitterFree
	AdminWrites                []AdminWrite
	NodeEvents                 []NodeScriptEvent
	LifecycleEvents            []ControllerLifecycleEvent
	CustomEvents               []CustomScriptEvent
	Faults                     FaultConfig
	Plan                       *PerturbationPlan
	Mutations                  ControllerSimMutations
	MaxRecoveryEvents          int
	MaxTotalSteps              int
	NoFullResyncPeriodWait     bool // default false waits 1 full resync period whenever resync is active
	RetainUntimedEvents        bool
	RetainWriteObservations    bool
	CaptureStoreSnapshots      bool
	RecordReferenceTrace       bool
	OnWrite                    func(h *ControllerHarness, obs WriteObservation)
	OnStep                     func(h *ControllerHarness, obs StepObservation)
	OnQuiescence               func(h *ControllerHarness)
	OnError                    func(controllerName, key string, err error)
	StopWhen                   func(h *ControllerHarness) bool
	evalOnWriteOnly            bool
}

// QuiescenceStatus reports the live quiescence state of all controllers and periodic sources.
type QuiescenceStatus struct {
	InRecovery            bool
	ScriptRemaining       int
	ControllersIdle       bool
	PendingCtrlEvents     int
	TotalQueuedKeys       int
	CrashedControllers    int
	HeldUnobserved        bool
	NodeTicksTotal        uint64
	NodeTicksInRecovery   uint64
	ResyncTicksInRecovery map[string]uint64
	RecoverySuccessWrites uint64
	RecoveryCtrlEvents    uint64
	TotalCtrlEvents       uint64
	NowMs                 int64
}

// ControllerSimResult summarizes one finished controller simulation run.
type ControllerSimResult struct {
	Seed                  uint64
	TraceHash             string
	UntimedSignature      string
	UntimedEvents         []UntimedEvent
	UntimedEventCount     uint64
	DelayDraws            uint64
	FinalNowMs            int64
	FinalStoreRev         store.Rev
	FinalStore            *ClusterStoreSnapshot
	TotalSteps            int
	TotalCtrlEvents       uint64
	RecoveryCtrlEvents    uint64
	RecoverySuccessWrites uint64
	HitRecoveryBudget     bool
	HitTotalStepCap       bool
	Quiescent             bool
	QuietWindowStartMs    int64
	ScopeViolations       int64
	InjectedFaults        int
	HasRealCASConflict    bool
	LiveListReReads       int
	LiveNodeListReReads   int
	NodeTicksTotal        uint64
	NodeTicksInRecovery   uint64
	ResyncTicksInRecovery map[string]uint64
	ObservedBounds        map[keyspace.Object]ObjectOpCount
	Ledger                *WriteLedger
	Writes                []WriteObservation
	Steps                 []StepObservation
	Perturbation          PerturbationOutcome
	ReferenceTrace        *ReferenceTrace
}

type yieldKind uint8

const (
	yieldIdle yieldKind = iota + 1
	yieldCall
	yieldStepDone
)

type parkedRequest struct {
	kind       yieldKind
	exec       func()
	isWrite    bool
	delayExtra int64
	opName     string
	target     string
}

type planState uint8

const (
	planNone planState = iota
	planArmed
	planActive
	planDone
)

type activePlanRuntime struct {
	plan            PerturbationPlan
	state           planState
	triggerEventIdx int
	outcome         PerturbationOutcome
}

type ctrlInstance struct {
	spec             ControllerSpec
	ctrlIdx          int
	incarnation      uint64
	client           *controller.ScopedClient
	core             *controller.RunnerCore
	backend          *ctrlBackendWrapper
	watches          []controller.WatchSource
	snapshots        map[KindKey]*KindSnapshot
	next             func() (parkedRequest, bool)
	stop             func()
	yield            func(parkedRequest) bool
	idle             bool
	crashed          bool
	inCoro           bool
	pendingBackoffMs int64
	pendingCtrlSeqs  map[uint64]struct{}
	pendingSync      map[KindKey]bool
	resyncSeq        uint64
	resyncTicks      uint64
	reconcileSeq     uint64
}

type ctrlBackoffClock struct {
	q    *sim.Queue
	inst *ctrlInstance
}

func (c ctrlBackoffClock) Now() time.Time { return c.q.Clock().Now() }

func (c ctrlBackoffClock) After(d time.Duration) <-chan time.Time {
	ms := DurationToMsCeil(d)
	if ms > 0 && c.inst != nil && !c.inst.crashed {
		c.inst.pendingBackoffMs += ms
		c.q.Record("ctrl-backoff", c.inst.spec.Name, strconv.FormatInt(ms, 10))
	}
	ch := make(chan time.Time, 1)
	ch <- c.Now()
	return ch
}

// ControllerHarness drives real controller SDK shells as single-runnable iter.Pull coroutines on sim.Queue.
type ControllerHarness struct {
	cfg                     ControllerSimConfig
	muts                    ControllerSimMutations
	ctx                     context.Context
	q                       *sim.Queue
	delay                   *DelayScheduler
	faultRng                sim.Rand
	root                    *memstore.Store
	rawView                 tenant.Store
	histStore               *historyTenantStore
	history                 *StoreHistory
	ledger                  *WriteLedger
	objs                    *resource.Objects
	nodes                   *liveness.Registry
	nodeHealth              *nodehealth.Registry
	baseBackend             *controller.ObjectsBackend
	sig                     *UntimedSignatureBuilder
	refTrace                *ReferenceTrace
	planRT                  *activePlanRuntime
	activeWriter            writerContext
	nodeSeq                 int64
	nodeTickMs              int64
	nodeTickSeq             uint64
	hasIdleNodeTick         bool
	lastIdleNodeTickRootRev store.Rev
	liveSnapRootRev         store.Rev
	liveSnap                *ClusterStoreSnapshot
	resyncInterval          time.Duration

	specs          []ControllerSpec
	specByName     map[string]int
	incarnations   map[string]uint64
	instances      map[string]*ctrlInstance
	restartSeqs    map[string]uint64
	partitionedAll bool
	partitioned    map[string]bool

	inRecovery            bool
	scriptRemaining       int
	pendingCtrlEvents     int
	totalSteps            int
	totalCtrlEvents       uint64
	recoveryCtrlEvents    uint64
	recoverySuccessWrites uint64
	nodeTicksTotal        uint64
	nodeTicksInRecovery   uint64
	resyncTicksInRecovery map[string]uint64
	scopeViolations       int64
	injectedFaults        int
	hasRealCASConflict    bool
	liveListReReads       int
	liveNodeListReReads   int
	observedBounds        map[keyspace.Object]ObjectOpCount
	writes                []WriteObservation
	steps                 []StepObservation
	flipCount             map[keyspace.Object]int
	extraDeleteCreateDone bool
	worsenRankDone        bool
	fatalErr              error
	closed                bool
}

// NewControllerHarness initializes the store, node registry, per-kind snapshot history,
// delay scheduler, scripted events, periodic timers, and controller coroutines.
func NewControllerHarness(cfg ControllerSimConfig) (*ControllerHarness, error) {
	if cfg.Tenant == "" {
		cfg.Tenant = "alpha"
	}
	if len(cfg.Nodes) == 0 {
		cfg.Nodes = []string{"node-0", "node-1", "node-2"}
	}
	if !cfg.JitterFree && cfg.MaxDelayMs < 1 {
		cfg.MaxDelayMs = 10
	}
	nodeTickMs := cfg.NodeTickMs
	if nodeTickMs == 0 {
		nodeTickMs = DefaultNodeTickMs
	}
	muts := resolveControllerMutations(cfg.Mutations)
	resyncInterval := cfg.ResyncInterval
	if muts.DisableResync {
		resyncInterval = -1
	} else if resyncInterval == 0 {
		resyncInterval = controller.DefaultResyncInterval
	}
	if cfg.MaxRecoveryEvents <= 0 {
		cfg.MaxRecoveryEvents = DefaultMaxRecoveryEvents
	}
	if cfg.MaxTotalSteps <= 0 {
		cfg.MaxTotalSteps = DefaultMaxTotalSteps
	}
	if cfg.PerturbationRestartDelayMs <= 0 {
		cfg.PerturbationRestartDelayMs = DefaultPerturbationRestartDelayMs
	}

	ctx := context.Background()
	q := sim.NewQueue(cfg.Seed)
	qClk := q.Clock()
	root := memstore.New()
	tReg := tenant.NewRegistry(root)
	if err := tReg.Register(ctx, cfg.Tenant); err != nil {
		return nil, err
	}
	rawView, err := tReg.View(ctx, cfg.Tenant)
	if err != nil {
		return nil, err
	}

	hist := NewStoreHistory()
	ledger := NewWriteLedger()
	h := &ControllerHarness{
		cfg:                   cfg,
		muts:                  muts,
		ctx:                   ctx,
		q:                     q,
		delay:                 NewDelayScheduler(q, cfg.MaxDelayMs, cfg.JitterFree),
		faultRng:              q.SubRand(ControllerFaultRandStream),
		root:                  root,
		rawView:               rawView,
		history:               hist,
		ledger:                ledger,
		sig:                   NewUntimedSignatureBuilder(cfg.RetainUntimedEvents),
		activeWriter:          writerContext{name: ActorAdmin},
		nodeSeq:               100,
		nodeTickMs:            nodeTickMs,
		resyncInterval:        resyncInterval,
		specByName:            make(map[string]int),
		incarnations:          make(map[string]uint64),
		instances:             make(map[string]*ctrlInstance),
		restartSeqs:           make(map[string]uint64),
		partitioned:           make(map[string]bool),
		resyncTicksInRecovery: make(map[string]uint64),
		observedBounds:        make(map[keyspace.Object]ObjectOpCount),
		flipCount:             make(map[keyspace.Object]int),
	}
	if cfg.RecordReferenceTrace {
		h.refTrace = &ReferenceTrace{Seed: cfg.Seed}
	}
	if cfg.Plan != nil && cfg.Plan.Family != PerturbationNone {
		h.planRT = &activePlanRuntime{
			plan:  *cfg.Plan,
			state: planArmed,
			outcome: PerturbationOutcome{
				PlanName: cfg.Plan.Name,
				Family:   cfg.Plan.Family,
			},
		}
	}

	h.histStore = &historyTenantStore{
		Store:      rawView,
		tenantName: cfg.Tenant,
		history:    hist,
		ledger:     ledger,
		getWriter:  func() writerContext { return h.activeWriter },
		onKindChanged: func(kk KindKey, newRev store.Rev, _ []RecordedWatchEvent) {
			h.scheduleSyncNotifyAll(kk, newRev)
		},
	}
	h.objs = resource.NewObjects(h.histStore, resource.Config{
		Now:           qClk.Now,
		Rand:          sim.RandReader(q.SubRand(controllerObjectsRandStream)),
		Tenant:        cfg.Tenant,
		Schemas:       work.Schemas(),
		Authorizer:    ctrlAllowAllRefs{},
		ScopeResolver: ControllerScopeResolver,
	})
	h.nodes = liveness.NewRegistryWithClock(root, qClk)
	h.nodeHealth = nodehealth.NewRegistryWithClock(root, qClk)
	h.baseBackend = controller.NewObjectsBackend(map[string]controller.TenantObjects{
		cfg.Tenant: {Objects: h.objs, Store: rawView},
	}, h.nodes, h.nodeHealth)

	for _, n := range cfg.Nodes {
		h.nodeSeq++
		rec, rerr := h.nodes.Register(ctx, n, []string{"rack-0"}, h.nodeSeq)
		if rerr != nil {
			return nil, rerr
		}
		h.nodeSeq++
		if out, serr := h.nodes.SetReady(ctx, rec, h.nodeSeq); serr != nil || out != liveness.Committed {
			return nil, fmt.Errorf("clustersim: SetReady(%s): (%v, %v)", n, out, serr)
		}
		q.Record("node-ready", n)
	}

	specs := cfg.Controllers
	if len(specs) == 0 {
		specs = DefaultControllerSpecs(cfg.Tenant)
	}
	h.specs = make([]ControllerSpec, len(specs))
	for i, sp := range specs {
		norm, nerr := normalizeControllerSpec(sp, cfg.Tenant)
		if nerr != nil {
			return nil, nerr
		}
		if _, dup := h.specByName[norm.Name]; dup {
			return nil, fmt.Errorf("clustersim: duplicate controller name %q", norm.Name)
		}
		if norm.Role == RoleWorkload && h.muts.SkipAbsentWorkloadGC {
			inner := norm.Reconcile
			norm.Reconcile = func(rctx context.Context, client *controller.ScopedClient, tn, key string) error {
				wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: key}
				_, exists, gerr := client.Get(rctx, tn, wlObj)
				if gerr != nil || !exists {
					return gerr
				}
				return inner(rctx, client, tn, key)
			}
		}
		h.specs[i] = norm
		h.specByName[norm.Name] = i
	}
	if len(h.specs) == 2 && h.specs[0].Role == RoleWorkload && h.specs[1].Role == RolePlacement {
		if !controller.ScopesDisjoint(h.specs[0].Scope, h.specs[1].Scope) {
			return nil, errors.New("clustersim: workload and placement scopes are not disjoint")
		}
	}

	for i := range h.specs {
		if err := h.startInstance(i, false); err != nil {
			h.Close()
			return nil, err
		}
	}

	h.scheduleScriptEvents()
	if h.nodeTickMs > 0 {
		h.scheduleNextNodeTick()
	}
	if cfg.QuiescenceMs > 0 {
		q.ScheduleAt(cfg.QuiescenceMs, func() {
			h.EnterQuiescence()
		})
	}
	return h, nil
}

// DefaultControllerSpecs returns the standard disjoint workload and unit-placement controller specs.
func DefaultControllerSpecs(tenantName string) []ControllerSpec {
	return []ControllerSpec{
		{
			Name:      ControllerWorkload,
			Role:      RoleWorkload,
			Tenant:    tenantName,
			Scope:     controller.WorkloadControllerScope(tenantName),
			Principal: PrincipalWorkload,
			Watches: []controller.WatchSource{
				{Tenant: tenantName, Group: work.GroupWork, Kind: work.KindWorkload},
				{Tenant: tenantName, Group: work.GroupWork, Kind: work.KindUnit, KeyFunc: UnitOwnerKeyFunc(tenantName)},
			},
			Reconcile: controller.ExecuteWorkloadReconcile,
		},
		{
			Name:      ControllerPlacement,
			Role:      RolePlacement,
			Tenant:    tenantName,
			Scope:     controller.UnitPlacementControllerScope(tenantName),
			Principal: PrincipalPlacement,
			Watches: []controller.WatchSource{
				{Tenant: tenantName, Group: work.GroupWork, Kind: work.KindUnit},
			},
			Reconcile: controller.ExecutePlacementReconcile,
		},
	}
}

func normalizeControllerSpec(sp ControllerSpec, defaultTenant string) (ControllerSpec, error) {
	if sp.Tenant == "" {
		sp.Tenant = defaultTenant
	}
	switch sp.Role {
	case RoleWorkload:
		if sp.Name == "" {
			sp.Name = ControllerWorkload
		}
		if sp.Scope.Name == "" {
			sp.Scope = controller.WorkloadControllerScope(sp.Tenant)
		}
		if sp.Principal.ID == "" {
			sp.Principal = PrincipalWorkload
		}
		if len(sp.Watches) == 0 {
			sp.Watches = []controller.WatchSource{
				{Tenant: sp.Tenant, Group: work.GroupWork, Kind: work.KindWorkload},
				{Tenant: sp.Tenant, Group: work.GroupWork, Kind: work.KindUnit, KeyFunc: UnitOwnerKeyFunc(sp.Tenant)},
			}
		}
		if sp.Reconcile == nil {
			sp.Reconcile = controller.ExecuteWorkloadReconcile
		}
	case RolePlacement:
		if sp.Name == "" {
			sp.Name = ControllerPlacement
		}
		if sp.Scope.Name == "" {
			sp.Scope = controller.UnitPlacementControllerScope(sp.Tenant)
		}
		if sp.Principal.ID == "" {
			sp.Principal = PrincipalPlacement
		}
		if len(sp.Watches) == 0 {
			sp.Watches = []controller.WatchSource{
				{Tenant: sp.Tenant, Group: work.GroupWork, Kind: work.KindUnit},
			}
		}
		if sp.Reconcile == nil {
			sp.Reconcile = controller.ExecutePlacementReconcile
		}
	default:
		if sp.Name == "" {
			return ControllerSpec{}, errors.New("clustersim: custom controller requires Name")
		}
		if sp.Reconcile == nil {
			return ControllerSpec{}, fmt.Errorf("clustersim: controller %q requires Reconcile", sp.Name)
		}
	}
	sp.Watches = slices.Clone(sp.Watches)
	for i := range sp.Watches {
		if sp.Watches[i].Tenant == "" {
			sp.Watches[i].Tenant = sp.Tenant
		}
	}
	return sp, nil
}

// RunControllerSim constructs a ControllerHarness, drives it until StopWhen / quiescence / budget,
// cleanly stops all coroutines, and returns the collected ControllerSimResult.
func RunControllerSim(cfg ControllerSimConfig) (*ControllerSimResult, error) {
	h, err := NewControllerHarness(cfg)
	if err != nil {
		return nil, err
	}
	defer h.Close()

	var (
		quietActive        bool
		quietStartMs       int64
		quietNodeTicksBase uint64
		quietWritesBase    uint64
		quietRevBase       store.Rev
		quietResyncBase    map[string]uint64
		hitBudget          bool
		hitStepCap         bool
	)

	resetQuiet := func() {
		quietActive = false
		quietStartMs = 0
		quietResyncBase = nil
	}

	for {
		if h.fatalErr != nil {
			return nil, h.fatalErr
		}
		if h.cfg.StopWhen != nil && h.cfg.StopWhen(h) {
			break
		}
		if h.inRecovery && int(h.recoveryCtrlEvents) >= h.cfg.MaxRecoveryEvents {
			hitBudget = true
			break
		}

		controllersIdle, _, crashed, held := h.quiescenceSummary()
		if !h.inRecovery && h.cfg.QuiescenceMs <= 0 && h.scriptRemaining == 0 && controllersIdle && crashed == 0 {
			h.EnterQuiescence()
			controllersIdle, _, crashed, held = h.quiescenceSummary()
		}

		if h.cfg.StopWhen == nil && h.inRecovery && h.scriptRemaining == 0 {
			curRev, _ := h.rawView.CurrentRev(h.ctx)
			// Keep the quiet window armed across read-only periodic resync passes;
			// restart it only when a write succeeds, store revision advances, or an instance crashes/holds.
			if quietActive && (h.recoverySuccessWrites != quietWritesBase || curRev != quietRevBase || crashed > 0 || held) {
				resetQuiet()
			}
			if controllersIdle && crashed == 0 && !held {
				nowMs := h.q.NowMs()
				if !quietActive {
					quietActive = true
					quietStartMs = nowMs
					quietNodeTicksBase = h.nodeTicksInRecovery
					quietWritesBase = h.recoverySuccessWrites
					quietRevBase = curRev
					quietResyncBase = make(map[string]uint64, len(h.resyncTicksInRecovery))
					for k, v := range h.resyncTicksInRecovery {
						quietResyncBase[k] = v
					}
				}
				nodeOK := h.nodeTickMs <= 0 || (h.nodeTicksInRecovery > quietNodeTicksBase && nowMs >= quietStartMs+h.nodeTickMs)
				resyncOK := true
				if !h.cfg.NoFullResyncPeriodWait {
					for _, sp := range h.specs {
						if iv := h.effectiveResyncInterval(sp); iv > 0 {
							if h.resyncTicksInRecovery[sp.Name] <= quietResyncBase[sp.Name] || nowMs < quietStartMs+DurationToMsCeil(iv) {
								resyncOK = false
								break
							}
						}
					}
				}
				if nodeOK && resyncOK {
					break
				}
			}
		}

		if h.totalSteps >= h.cfg.MaxTotalSteps {
			hitStepCap = true
			break
		}
		if !h.Step() {
			break
		}
	}

	if h.fatalErr != nil {
		return nil, h.fatalErr
	}
	res := h.Result()
	res.HitRecoveryBudget = hitBudget
	res.HitTotalStepCap = hitStepCap
	res.QuietWindowStartMs = quietStartMs
	return res, nil
}

// Step advances the simulation by one scheduled Queue event.
func (h *ControllerHarness) Step() bool {
	if h.closed || h.fatalErr != nil {
		return false
	}
	ok := h.q.Step()
	if ok {
		h.totalSteps++
	}
	return ok
}

// Close marks all active controller instances crashed, stops their iter.Pull coroutines,
// and cancels any remaining queued events so no coroutine or goroutine leaks.
func (h *ControllerHarness) Close() {
	if h.closed {
		return
	}
	h.closed = true
	if h.nodeTickSeq != 0 {
		h.q.Cancel(h.nodeTickSeq)
		h.nodeTickSeq = 0
	}
	names := make([]string, 0, len(h.instances))
	for name := range h.instances {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		inst := h.instances[name]
		if inst == nil {
			continue
		}
		inst.crashed = true
		h.stopCoro(inst)
		h.cancelInstanceEvents(inst)
	}
	for name, seq := range h.restartSeqs {
		h.q.Cancel(seq)
		delete(h.restartSeqs, name)
	}
}

// Queue returns the underlying deterministic simulation Queue.
func (h *ControllerHarness) Queue() *sim.Queue { return h.q }

// Objects returns the tenant's *resource.Objects handle wrapped with history tracking.
func (h *ControllerHarness) Objects() *resource.Objects { return h.objs }

// RawStore returns the unwrapped tenant.Store for read-only test inspection.
func (h *ControllerHarness) RawStore() tenant.Store { return h.rawView }

// RootStore returns the cluster root store shared by tenants, liveness, and nodehealth.
func (h *ControllerHarness) RootStore() store.Store { return h.root }

// Nodes returns the liveness registry.
func (h *ControllerHarness) Nodes() *liveness.Registry { return h.nodes }

// NodeHealth returns the node-health registry.
func (h *ControllerHarness) NodeHealth() *nodehealth.Registry { return h.nodeHealth }

// History returns the per-kind StoreHistory.
func (h *ControllerHarness) History() *StoreHistory { return h.history }

// Ledger returns the shared WriteLedger.
func (h *ControllerHarness) Ledger() *WriteLedger { return h.ledger }

// Delay returns the run's DelayScheduler.
func (h *ControllerHarness) Delay() *DelayScheduler { return h.delay }

// InRecovery reports whether EnterQuiescence has been reached.
func (h *ControllerHarness) InRecovery() bool { return h.inRecovery }

// FatalErr returns the first fatal harness error (e.g. goroutine spawned inside coroutine resume).
func (h *ControllerHarness) FatalErr() error { return h.fatalErr }

// Client returns the active ScopedClient for controllerName, or nil if currently crashed/unknown.
func (h *ControllerHarness) Client(controllerName string) *controller.ScopedClient {
	inst := h.instances[controllerName]
	if inst == nil || inst.crashed {
		return nil
	}
	return inst.client
}

// SetActiveWriter runs fn with the store history/ledger attributed to (name, isController, op).
func (h *ControllerHarness) SetActiveWriter(name string, isController bool, op string, fn func() error) error {
	prev := h.activeWriter
	h.activeWriter = writerContext{name: name, isController: isController, op: op}
	defer func() { h.activeWriter = prev }()
	return fn()
}

func (h *ControllerHarness) setActiveWriterWithTarget(name string, isController bool, op string, target keyspace.Object, fn func() error) error {
	prev := h.activeWriter
	h.activeWriter = writerContext{name: name, isController: isController, op: op, hasTarget: true, target: target}
	defer func() { h.activeWriter = prev }()
	return fn()
}

// LiveClusterSnapshot reads live workloads, units, and nodes directly from store without touching Queue.
func (h *ControllerHarness) LiveClusterSnapshot() (*ClusterStoreSnapshot, error) {
	snap, err := h.cachedLiveClusterSnapshot()
	if err != nil {
		return nil, err
	}
	cp := cloneClusterStoreSnapshot(*snap)
	return &cp, nil
}

func (h *ControllerHarness) cachedLiveClusterSnapshot() (*ClusterStoreSnapshot, error) {
	rootRev, err := h.root.CurrentRev(h.ctx)
	if err != nil {
		return nil, err
	}
	if h.liveSnap != nil && h.liveSnapRootRev == rootRev {
		return h.liveSnap, nil
	}
	rev, err := h.rawView.CurrentRev(h.ctx)
	if err != nil {
		return nil, err
	}
	wls, err := listLiveKind(h.ctx, h.rawView, h.cfg.Tenant, work.GroupWork, work.KindWorkload, rev)
	if err != nil {
		return nil, err
	}
	units, err := listLiveKind(h.ctx, h.rawView, h.cfg.Tenant, work.GroupWork, work.KindUnit, rev)
	if err != nil {
		return nil, err
	}
	nodeRecs, nodeRev, err := h.nodes.List(h.ctx)
	if err != nil {
		return nil, err
	}
	healthRecs, herr := h.nodeHealth.ListAt(h.ctx, nodeRev)
	if herr != nil && !errors.Is(herr, nodehealth.ErrCorruptRecord) {
		return nil, herr
	}
	snap := &ClusterStoreSnapshot{
		Rev:        rev,
		Workloads:  wls,
		Units:      units,
		Nodes:      slices.Clone(nodeRecs),
		NodeHealth: cloneNodeHealthRecords(healthRecs),
		NodeRev:    nodeRev,
	}
	h.liveSnap = snap
	h.liveSnapRootRev = rootRev
	return snap, nil
}

func listLiveKind(ctx context.Context, st tenant.Store, tenantName, group, kind string, atRev store.Rev) ([]lkal.Record, error) {
	prefix, err := keyspace.ObjectPrefix(group, kind)
	if err != nil {
		return nil, err
	}
	var (
		kvs  []store.KV
		cont string
	)
	for {
		page, _, next, rerr := st.Range(ctx, prefix, atRev, 512, cont)
		if rerr != nil {
			return nil, rerr
		}
		kvs = append(kvs, page...)
		if next == "" {
			break
		}
		cont = next
	}
	items := make([]lkal.Record, 0, len(kvs))
	for _, kv := range kvs {
		parsed, perr := keyspace.ParseRel(tenantName, kv.Key)
		if perr != nil {
			return nil, perr
		}
		doc, derr := resource.DecodeObject(parsed.Object, kv.Value, kv.ModRev)
		if derr != nil {
			return nil, derr
		}
		items = append(items, doc)
	}
	return items, nil
}

func (h *ControllerHarness) quiescenceSummary() (controllersIdle bool, totalQueued int, crashed int, held bool) {
	allIdle := true
	for _, sp := range h.specs {
		inst := h.instances[sp.Name]
		if inst == nil || inst.crashed {
			crashed++
			allIdle = false
			continue
		}
		ql := inst.core.Queue().Len()
		totalQueued += ql
		if !inst.idle || ql > 0 {
			allIdle = false
		}
	}
	held = h.planRT != nil && h.planRT.plan.Family == PerturbationUnobserved && h.planRT.state == planActive
	controllersIdle = allIdle && h.pendingCtrlEvents == 0 && totalQueued == 0 && len(h.restartSeqs) == 0 && crashed == 0
	return controllersIdle, totalQueued, crashed, held
}

// Quiescence returns a snapshot of pending controller work, queued keys, crashed instances, and periodic tick counters.
func (h *ControllerHarness) Quiescence() QuiescenceStatus {
	controllersIdle, totalQueued, crashed, held := h.quiescenceSummary()
	resyncCopy := make(map[string]uint64, len(h.resyncTicksInRecovery))
	for k, v := range h.resyncTicksInRecovery {
		resyncCopy[k] = v
	}
	return QuiescenceStatus{
		InRecovery:            h.inRecovery,
		ScriptRemaining:       h.scriptRemaining,
		ControllersIdle:       controllersIdle,
		PendingCtrlEvents:     h.pendingCtrlEvents,
		TotalQueuedKeys:       totalQueued,
		CrashedControllers:    crashed,
		HeldUnobserved:        held,
		NodeTicksTotal:        h.nodeTicksTotal,
		NodeTicksInRecovery:   h.nodeTicksInRecovery,
		ResyncTicksInRecovery: resyncCopy,
		RecoverySuccessWrites: h.recoverySuccessWrites,
		RecoveryCtrlEvents:    h.recoveryCtrlEvents,
		TotalCtrlEvents:       h.totalCtrlEvents,
		NowMs:                 h.q.NowMs(),
	}
}

// EnterQuiescence transitions from the fault phase to recovery: heals partitions, stops fault
// injection, unblocks any held unobserved perturbation plan, and restarts only crashed instances
// while leaving alive instances running untouched.
func (h *ControllerHarness) EnterQuiescence() {
	if h.inRecovery {
		return
	}
	h.inRecovery = true
	h.partitionedAll = false
	clear(h.partitioned)
	h.q.Record("quiescence")

	if h.planRT != nil && h.planRT.plan.Family == PerturbationUnobserved && h.planRT.state == planActive {
		h.planRT.state = planDone
		h.planRT.outcome.UnblockedAtQuiescence = true
		h.planRT.outcome.UnblockedAtMs = h.q.NowMs()
		h.q.Record("perturb-unblock-quiescence", h.planRT.plan.Name)
		if inst := h.instances[h.planRT.plan.Controller]; inst != nil && !inst.crashed {
			curRev, _ := h.rawView.CurrentRev(h.ctx)
			h.scheduleSyncNotifyOne(inst, h.planRT.plan.Kind, curRev)
		}
	}

	for i, sp := range h.specs {
		inst := h.instances[sp.Name]
		if inst != nil && !inst.crashed {
			continue
		}
		if seq, ok := h.restartSeqs[sp.Name]; ok {
			if h.q.Cancel(seq) {
				h.pendingCtrlEvents--
			}
			delete(h.restartSeqs, sp.Name)
		}
		if err := h.startInstance(i, true); err != nil {
			h.recordFatal(err)
		}
	}
	if h.cfg.OnQuiescence != nil {
		h.cfg.OnQuiescence(h)
	}
}

// CrashController immediately crashes controllerName using ADR 0062 stop-and-cancel semantics.
func (h *ControllerHarness) CrashController(controllerName string) {
	inst := h.instances[controllerName]
	if inst == nil || inst.crashed {
		return
	}
	h.crashInstance(inst)
}

// RestartController starts a fresh incarnation of controllerName at NowMs initialized to current store rev.
func (h *ControllerHarness) RestartController(controllerName string) error {
	idx, ok := h.specByName[controllerName]
	if !ok {
		return fmt.Errorf("clustersim: unknown controller %q", controllerName)
	}
	if inst := h.instances[controllerName]; inst != nil && !inst.crashed {
		h.crashInstance(inst)
	}
	if seq, ok := h.restartSeqs[controllerName]; ok {
		if h.q.Cancel(seq) {
			h.pendingCtrlEvents--
		}
		delete(h.restartSeqs, controllerName)
	}
	return h.startInstance(idx, true)
}

// InstanceSnapshotRev returns the current monotonic snapshot revision of (controllerName, kindKey).
func (h *ControllerHarness) InstanceSnapshotRev(controllerName string, kk KindKey) (store.Rev, bool) {
	inst := h.instances[controllerName]
	if inst == nil || inst.crashed {
		return 0, false
	}
	snap, ok := inst.snapshots[kk]
	if !ok {
		return 0, false
	}
	return snap.Rev(), true
}

// InstanceSnapshot returns a cloned snapshot of (controllerName, kindKey) for test inspection.
func (h *ControllerHarness) InstanceSnapshot(controllerName string, kk KindKey) (*KindSnapshot, bool) {
	inst := h.instances[controllerName]
	if inst == nil || inst.crashed {
		return nil, false
	}
	snap, ok := inst.snapshots[kk]
	if !ok {
		return nil, false
	}
	return snap.Clone(), true
}

// Result extracts the collected ControllerSimResult from h.
func (h *ControllerHarness) Result() *ControllerSimResult {
	rev, _ := h.rawView.CurrentRev(h.ctx)
	finalSnap, _ := h.LiveClusterSnapshot()
	boundsCopy := make(map[keyspace.Object]ObjectOpCount, len(h.observedBounds))
	for k, v := range h.observedBounds {
		boundsCopy[k] = v
	}
	resyncCopy := make(map[string]uint64, len(h.resyncTicksInRecovery))
	for k, v := range h.resyncTicksInRecovery {
		resyncCopy[k] = v
	}
	var pOut PerturbationOutcome
	if h.planRT != nil {
		pOut = h.planRT.outcome
	}
	controllersIdle, _, _, _ := h.quiescenceSummary()
	return &ControllerSimResult{
		Seed:                  h.cfg.Seed,
		TraceHash:             h.q.TraceHash(),
		UntimedSignature:      h.sig.Digest(),
		UntimedEvents:         h.sig.Events(),
		UntimedEventCount:     h.sig.Count(),
		DelayDraws:            h.delay.DrawCount(),
		FinalNowMs:            h.q.NowMs(),
		FinalStoreRev:         rev,
		FinalStore:            finalSnap,
		TotalSteps:            h.totalSteps,
		TotalCtrlEvents:       h.totalCtrlEvents,
		RecoveryCtrlEvents:    h.recoveryCtrlEvents,
		RecoverySuccessWrites: h.recoverySuccessWrites,
		Quiescent:             controllersIdle,
		ScopeViolations:       h.scopeViolations,
		InjectedFaults:        h.injectedFaults,
		HasRealCASConflict:    h.hasRealCASConflict,
		LiveListReReads:       h.liveListReReads,
		LiveNodeListReReads:   h.liveNodeListReReads,
		NodeTicksTotal:        h.nodeTicksTotal,
		NodeTicksInRecovery:   h.nodeTicksInRecovery,
		ResyncTicksInRecovery: resyncCopy,
		ObservedBounds:        boundsCopy,
		Ledger:                h.ledger,
		Writes:                slices.Clone(h.writes),
		Steps:                 slices.Clone(h.steps),
		Perturbation:          pOut,
		ReferenceTrace:        h.refTrace,
	}
}

func (h *ControllerHarness) recordFatal(err error) {
	if err != nil && h.fatalErr == nil {
		h.fatalErr = err
	}
}

func (h *ControllerHarness) effectiveResyncInterval(sp ControllerSpec) time.Duration {
	if h.muts.DisableResync {
		return 0
	}
	if sp.ResyncInterval < 0 {
		return 0
	}
	if sp.ResyncInterval > 0 {
		return sp.ResyncInterval
	}
	if h.resyncInterval <= 0 {
		return 0
	}
	return h.resyncInterval
}

func (h *ControllerHarness) isPartitioned(controllerName string) bool {
	return h.partitionedAll || h.partitioned[controllerName]
}

func (h *ControllerHarness) startInstance(ctrlIdx int, isRestart bool) error {
	sp := h.specs[ctrlIdx]
	inc := h.incarnations[sp.Name] + 1
	h.incarnations[sp.Name] = inc

	streamBase := sp.RandStreamBase
	if streamBase == 0 {
		streamBase = controllerStreamBase + uint64(ctrlIdx)*controllerStreamStride
	}
	clientRand := h.q.SubRand(streamBase + inc*2)
	runnerRand := h.q.SubRand(streamBase + inc*2 + 1)

	inst := &ctrlInstance{
		spec:            sp,
		ctrlIdx:         ctrlIdx,
		incarnation:     inc,
		watches:         slices.Clone(sp.Watches),
		snapshots:       make(map[KindKey]*KindSnapshot, len(sp.Watches)),
		pendingCtrlSeqs: make(map[uint64]struct{}),
		pendingSync:     make(map[KindKey]bool),
	}
	for _, ws := range inst.watches {
		kk := KindKey{Tenant: ws.Tenant, Group: ws.Group, Kind: ws.Kind}
		snap, err := h.history.CurrentSnapshot(h.ctx, h.rawView, kk)
		if err != nil {
			return err
		}
		inst.snapshots[kk] = snap
	}

	maxRetries := sp.MaxRetries
	if maxRetries <= 0 {
		maxRetries = controller.DefaultMaxImmediateRetries
	}
	bw := &ctrlBackendWrapper{
		h:             h,
		inst:          inst,
		maxRetries:    maxRetries,
		initialInputs: newInputSnapshot(),
	}
	inst.backend = bw

	client, err := controller.NewScopedClient(controller.ClientConfig{
		Scope:               sp.Scope,
		Principal:           sp.Principal,
		Backend:             bw,
		Clock:               ctrlBackoffClock{q: h.q, inst: inst},
		Rand:                clientRand,
		MaxImmediateRetries: sp.MaxRetries,
		BaseBackoff:         sp.BaseBackoff,
		MaxBackoff:          sp.MaxBackoff,
		OnScopeViolation: func(req controller.Request, verr error) {
			if inst.crashed {
				return
			}
			h.scopeViolations++
			h.q.Record("scope-violation", sp.Name, req.Verb.String(), verr.Error())
		},
	})
	if err != nil {
		return err
	}
	inst.client = client

	reconcileFn := func(ctx context.Context, key string) error {
		if sp.Role == RoleWorkload && inc >= 2 && h.muts.ExtraDeleteCreateOnRestart && !h.extraDeleteCreateDone {
			h.runExtraDeleteCreateSabotage(ctx, client, sp.Tenant, key)
		}
		return sp.Reconcile(ctx, client, sp.Tenant, key)
	}

	rc, err := controller.NewRunnerCore(controller.RunnerCoreConfig{
		Reconcile:       reconcileFn,
		Rand:            runnerRand,
		RequeueDelay:    sp.RequeueDelay,
		RequeueMaxDelay: sp.RequeueMaxDelay,
		OnError: func(key string, rerr error) {
			if inst.crashed || errors.Is(rerr, errInstanceCrashed) {
				return
			}
			h.q.Record("ctrl-err", sp.Name, key, rerr.Error())
			if h.cfg.OnError != nil {
				h.cfg.OnError(sp.Name, key, rerr)
			}
		},
	})
	if err != nil {
		return err
	}
	inst.core = rc
	h.instances[sp.Name] = inst

	if isRestart {
		h.q.Record("restart", sp.Name, strconv.FormatUint(inc, 10))
		h.sig.Record(UntimedEvent{
			Controller: sp.Name,
			EventKind:  "restart",
			Target:     sp.Name,
			Outcome:    "ok",
		})
	}

	inst.next, inst.stop = iter.Pull(func(yield func(parkedRequest) bool) {
		inst.yield = yield
		for {
			if inst.crashed {
				return
			}
			key, ok := inst.core.Queue().TryGet()
			if !ok {
				if !yield(parkedRequest{kind: yieldIdle}) {
					return
				}
				continue
			}
			inst.reconcileSeq++
			inst.backend.beginReconcile(key, inst.reconcileSeq)
			res := inst.core.ProcessKey(h.ctx, key)
			inst.backend.endReconcile()
			if inst.crashed {
				return
			}
			h.handleStepResult(inst, res)
			if h.muts.SerializeControllers && inst.core.Queue().Len() > 0 {
				if !yield(parkedRequest{kind: yieldStepDone}) {
					return
				}
			}
		}
	})

	h.advanceInstance(inst)

	if isRestart || h.hasAnySnapshotEntries(inst) {
		h.scheduleCtrlEvent(inst, 0, func() {
			h.countFiredCtrlEvent()
			added := 0
			for _, ws := range inst.watches {
				kk := KindKey{Tenant: ws.Tenant, Group: ws.Group, Kind: ws.Kind}
				snap := inst.snapshots[kk]
				if snap == nil {
					continue
				}
				added += inst.core.EnqueueListItems(ws, snap.KVs(), snap.Rev())
			}
			h.q.Record("timer-initial-list", sp.Name, strconv.Itoa(added))
			h.sig.Record(UntimedEvent{
				Controller: sp.Name,
				EventKind:  "timer:initial_list",
				Target:     sp.Name,
				Outcome:    "enqueued",
			})
			h.wakeIfIdle(inst)
		})
	}

	if interval := h.effectiveResyncInterval(sp); interval > 0 {
		h.scheduleNextResync(inst, interval)
	}
	return nil
}

func (h *ControllerHarness) hasAnySnapshotEntries(inst *ctrlInstance) bool {
	for _, snap := range inst.snapshots {
		if len(snap.entries) > 0 {
			return true
		}
	}
	return false
}

func (h *ControllerHarness) runExtraDeleteCreateSabotage(ctx context.Context, client *controller.ScopedClient, tenantName, wlName string) {
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: controller.UnitName(wlName, 0)}
	doc, exists, err := h.baseBackend.Get(ctx, tenantName, uObj)
	if err != nil || !exists {
		return
	}
	uItem, err := controller.DecodeUnitItem(doc)
	if err != nil {
		return
	}
	h.extraDeleteCreateDone = true
	_, derr := client.CheckThenDelete(ctx, tenantName, uObj, nil, func(lkal.Record) (bool, error) {
		return true, nil
	})
	if derr != nil {
		return
	}
	ownedSpec := work.UnitSpecFromTemplate(uItem.Spec.Owner, uItem.Spec.UnitTemplate(), uItem.Spec.Refs, nil)
	specRec, serr := work.EncodeUnitSpec(ownedSpec)
	if serr != nil {
		return
	}
	_, _ = client.CheckThenApply(ctx, tenantName, uObj, nil, func(*lkal.Record) (lkal.Record, bool, error) {
		return specRec, true, nil
	})
}

func (h *ControllerHarness) resume(inst *ctrlInstance) (parkedRequest, bool) {
	before := runtime.NumGoroutine()
	inst.inCoro = true
	req, ok := inst.next()
	inst.inCoro = false
	after := runtime.NumGoroutine()
	if after > before {
		h.recordFatal(fmt.Errorf("clustersim: coroutine %s spawned %d goroutine(s) during resume (before=%d, after=%d)",
			inst.spec.Name, after-before, before, after))
	}
	if inst.crashed {
		h.stopCoro(inst)
	}
	return req, ok
}

func (h *ControllerHarness) stopCoro(inst *ctrlInstance) {
	if inst.stop == nil {
		return
	}
	before := runtime.NumGoroutine()
	inst.stop()
	after := runtime.NumGoroutine()
	inst.stop = nil
	inst.next = nil
	if after > before {
		h.recordFatal(fmt.Errorf("clustersim: coroutine %s spawned %d goroutine(s) during stop (before=%d, after=%d)",
			inst.spec.Name, after-before, before, after))
	}
}

func (h *ControllerHarness) advanceInstance(inst *ctrlInstance) {
	if inst.crashed || inst.next == nil {
		return
	}
	req, ok := h.resume(inst)
	if !ok || inst.crashed {
		inst.idle = true
		return
	}
	switch req.kind {
	case yieldIdle:
		inst.idle = true
	case yieldStepDone:
		delay := h.delay.DrawDelayMs()
		h.scheduleCtrlEvent(inst, delay, func() {
			if inst.crashed {
				return
			}
			h.advanceInstance(inst)
		})
	case yieldCall:
		inst.idle = false
		delay := req.delayExtra + h.delay.DrawDelayMs()
		h.scheduleCtrlEvent(inst, delay, func() {
			if inst.crashed {
				return
			}
			h.countFiredCtrlEvent()
			req.exec()
			if !inst.crashed {
				h.advanceInstance(inst)
			}
		})
	}
}

func (h *ControllerHarness) wakeIfIdle(inst *ctrlInstance) {
	if inst == nil || inst.crashed || !inst.idle || inst.core.Queue().Len() == 0 {
		return
	}
	inst.idle = false
	h.advanceInstance(inst)
}

func (h *ControllerHarness) scheduleCtrlEvent(inst *ctrlInstance, delayMs int64, fn func()) uint64 {
	var seq uint64
	h.pendingCtrlEvents++
	seq = h.q.ScheduleAfter(delayMs, func() {
		if _, tracked := inst.pendingCtrlSeqs[seq]; tracked {
			delete(inst.pendingCtrlSeqs, seq)
			h.pendingCtrlEvents--
		}
		if inst.crashed || h.closed || h.fatalErr != nil {
			return
		}
		fn()
	})
	inst.pendingCtrlSeqs[seq] = struct{}{}
	return seq
}

func (h *ControllerHarness) cancelInstanceEvents(inst *ctrlInstance) {
	if inst.resyncSeq != 0 {
		h.q.Cancel(inst.resyncSeq)
		inst.resyncSeq = 0
	}
	seqs := make([]uint64, 0, len(inst.pendingCtrlSeqs))
	for seq := range inst.pendingCtrlSeqs {
		seqs = append(seqs, seq)
	}
	slices.Sort(seqs)
	for _, seq := range seqs {
		delete(inst.pendingCtrlSeqs, seq)
		if h.q.Cancel(seq) {
			h.pendingCtrlEvents--
		}
	}
}

func (h *ControllerHarness) crashInstance(inst *ctrlInstance) {
	if inst.crashed {
		return
	}
	inst.crashed = true
	if h.planRT != nil &&
		h.planRT.plan.Family == PerturbationUnobserved &&
		h.planRT.state == planActive &&
		h.planRT.plan.Controller == inst.spec.Name {
		h.planRT.state = planDone
		h.planRT.outcome.UnblockedAtMs = h.q.NowMs()
	}
	if !inst.inCoro {
		h.stopCoro(inst)
	}
	h.cancelInstanceEvents(inst)
	h.q.Record("crash", inst.spec.Name, strconv.FormatUint(inst.incarnation, 10))
	h.sig.Record(UntimedEvent{
		Controller: inst.spec.Name,
		EventKind:  "crash",
		Target:     inst.spec.Name,
		Outcome:    "ok",
	})
}

func (h *ControllerHarness) schedulePerturbationRestart(controllerName string) {
	delayMs := h.cfg.PerturbationRestartDelayMs
	if h.cfg.JitterFree {
		delayMs = JitterFreeDelayMs
	}
	if oldSeq, ok := h.restartSeqs[controllerName]; ok {
		if h.q.Cancel(oldSeq) {
			h.pendingCtrlEvents--
		}
		delete(h.restartSeqs, controllerName)
	}
	h.planRT.outcome.CrashScheduledRestartMs = h.q.NowMs() + delayMs
	h.pendingCtrlEvents++
	var seq uint64
	seq = h.q.ScheduleAfter(delayMs, func() {
		if cur, ok := h.restartSeqs[controllerName]; ok && cur == seq {
			delete(h.restartSeqs, controllerName)
			h.pendingCtrlEvents--
		}
		if h.closed || h.fatalErr != nil {
			return
		}
		if err := h.RestartController(controllerName); err != nil {
			h.recordFatal(err)
		}
	})
	h.restartSeqs[controllerName] = seq
}

func (h *ControllerHarness) countFiredCtrlEvent() {
	h.totalCtrlEvents++
	if h.inRecovery {
		h.recoveryCtrlEvents++
	}
}

func (h *ControllerHarness) handleStepResult(inst *ctrlInstance, res controller.StepResult) {
	if h.muts.DisableRequeue {
		res.Requeue = false
		res.Delay = 0
	}
	obs := StepObservation{
		Controller: inst.spec.Name,
		Key:        res.Key,
		Err:        res.Err,
		Requeue:    res.Requeue,
		Delay:      res.Delay,
		InRecovery: h.inRecovery,
		NowMs:      h.q.NowMs(),
	}
	h.steps = append(h.steps, obs)
	if h.cfg.OnStep != nil {
		h.cfg.OnStep(h, obs)
	}
	if !res.Requeue {
		return
	}
	h.sig.Record(UntimedEvent{
		Controller: inst.spec.Name,
		EventKind:  "requeue",
		Target:     res.Key,
		Outcome:    requeueOutcomeToken(res.Err),
	})
	delayMs := DurationToMsCeil(res.Delay)
	h.q.Record("requeue-schedule", inst.spec.Name, res.Key, strconv.FormatInt(delayMs, 10))
	h.scheduleCtrlEvent(inst, delayMs, func() {
		h.countFiredCtrlEvent()
		inst.core.Enqueue(res.Key)
		h.q.Record("timer-requeue", inst.spec.Name, res.Key)
		h.sig.Record(UntimedEvent{
			Controller: inst.spec.Name,
			EventKind:  "timer:requeue",
			Target:     res.Key,
			Outcome:    "enqueued",
		})
		h.wakeIfIdle(inst)
	})
}

func requeueOutcomeToken(err error) string {
	switch {
	case errors.Is(err, controller.ErrConflictBudgetExhausted):
		return "requeue:budget"
	case controller.ClassifyWriteError(err) == controller.DispositionReReadOnIndeterminate:
		return "requeue:k502"
	case controller.IsReadFailure(err):
		return "requeue:read"
	default:
		return "requeue:other"
	}
}

func (h *ControllerHarness) watchSourceForDelivery(ws controller.WatchSource) controller.WatchSource {
	if h.muts.DropUnitWatchMapping && ws.Group == work.GroupWork && ws.Kind == work.KindUnit {
		cp := ws
		cp.KeyFunc = func(watchcache.Event) (string, bool) { return "", false }
		return cp
	}
	return ws
}

func (h *ControllerHarness) scheduleSyncNotifyAll(kk KindKey, newRev store.Rev) {
	for _, sp := range h.specs {
		inst := h.instances[sp.Name]
		if inst == nil || inst.crashed {
			continue
		}
		if _, watching := inst.snapshots[kk]; !watching {
			continue
		}
		h.scheduleSyncNotifyOne(inst, kk, newRev)
	}
}

func (h *ControllerHarness) scheduleSyncNotifyOne(inst *ctrlInstance, kk KindKey, _ store.Rev) {
	if h.muts.SerializeControllers {
		if inst.pendingSync[kk] {
			return
		}
		inst.pendingSync[kk] = true
	}
	delayMs := h.delay.DrawDelayMs()
	h.scheduleCtrlEvent(inst, delayMs, func() {
		delete(inst.pendingSync, kk)
		h.countFiredCtrlEvent()
		h.deliverSyncNotify(inst, kk)
	})
}

func (h *ControllerHarness) deliverSyncNotify(inst *ctrlInstance, kk KindKey) {
	snap, ok := inst.snapshots[kk]
	if !ok {
		return
	}
	ws, hasWS := findWatchSource(inst.watches, kk)
	if !hasWS {
		return
	}
	deliveryWS := h.watchSourceForDelivery(ws)
	curRev, err := h.rawView.CurrentRev(h.ctx)
	if err != nil {
		h.recordFatal(err)
		return
	}
	all := h.history.Events(kk)
	startIdx := snap.EventIndex()
	endIdx := startIdx
	for endIdx < len(all) && all[endIdx].Event.Rev <= curRev {
		endIdx++
	}

	if h.matchesUnobservedPlanTarget(inst.spec.Name, kk) {
		pr := h.planRT
		if pr.state == planActive {
			unblock := false
			for j := pr.triggerEventIdx + 1; j < endIdx; j++ {
				if pr.plan.Cancel.Matches(all[j].Object, all[j].AfterDoc != nil, all[j].AfterDoc) {
					unblock = true
					break
				}
			}
			if !unblock {
				pr.outcome.EventsDeferred++
				h.q.Record("sync-notify-held", inst.spec.Name, kk.String())
				h.sig.Record(UntimedEvent{
					Controller: inst.spec.Name,
					EventKind:  "sync+notify",
					Target:     kk.String(),
					Outcome:    "held",
				})
				return
			}
			pr.state = planDone
			pr.outcome.UnblockedByCancel = true
			pr.outcome.UnblockedAtMs = h.q.NowMs()
			delivered := snap.AdvanceToRev(h.history, curRev)
			h.enqueueDeliveredEvents(inst, deliveryWS, kk, delivered)
			h.q.Record("sync-notify-unblocked", inst.spec.Name, kk.String(), strconv.Itoa(len(delivered)))
			h.sig.Record(UntimedEvent{
				Controller: inst.spec.Name,
				EventKind:  "sync+notify",
				Target:     kk.String(),
				Outcome:    "unblocked",
			})
			h.wakeIfIdle(inst)
			return
		}

		if pr.state == planArmed && !h.inRecovery && !h.muts.SuppressPerturbations {
			for i := startIdx; i < endIdx; i++ {
				ev := all[i]
				if ev.Object != pr.plan.Object {
					continue
				}
				if !pr.plan.Trigger.Matches(ev.BeforeDoc != nil, ev.BeforeDoc, ev.AfterDoc != nil, ev.AfterDoc) {
					continue
				}
				cancelAlreadyPresent := false
				for j := i + 1; j < endIdx; j++ {
					if pr.plan.Cancel.Matches(all[j].Object, all[j].AfterDoc != nil, all[j].AfterDoc) {
						cancelAlreadyPresent = true
						break
					}
				}
				if cancelAlreadyPresent {
					continue
				}
				// Advance and deliver strictly pre-N events, leaving snapshot stopped right before N.
				var preDelivered []RecordedWatchEvent
				for snap.EventIndex() < i {
					pev := all[snap.EventIndex()]
					snap.AdvanceOne(pev)
					preDelivered = append(preDelivered, pev)
				}
				if len(preDelivered) > 0 {
					h.enqueueDeliveredEvents(inst, deliveryWS, kk, preDelivered)
				}
				pr.state = planActive
				pr.triggerEventIdx = i
				pr.outcome.Triggered = true
				pr.outcome.TriggeredAtMs = h.q.NowMs()
				pr.outcome.EventsDeferred++
				h.q.Record("perturb-unobserved-hold", inst.spec.Name, kk.String(), pr.plan.Name)
				h.sig.Record(UntimedEvent{
					Controller: inst.spec.Name,
					EventKind:  "sync+notify",
					Target:     kk.String(),
					Outcome:    "held",
				})
				if len(preDelivered) > 0 {
					h.wakeIfIdle(inst)
				}
				return
			}
		}
	}

	delivered := snap.AdvanceToRev(h.history, curRev)
	if len(delivered) == 0 {
		h.q.Record("sync-notify-noop", inst.spec.Name, kk.String())
		h.sig.Record(UntimedEvent{
			Controller: inst.spec.Name,
			EventKind:  "sync+notify",
			Target:     kk.String(),
			Outcome:    "noop",
		})
		return
	}
	h.enqueueDeliveredEvents(inst, deliveryWS, kk, delivered)
	h.q.Record("sync-notify", inst.spec.Name, kk.String(), strconv.Itoa(len(delivered)))
	h.sig.Record(UntimedEvent{
		Controller: inst.spec.Name,
		EventKind:  "sync+notify",
		Target:     kk.String(),
		Outcome:    "delivered",
	})
	h.wakeIfIdle(inst)
}

func (h *ControllerHarness) enqueueDeliveredEvents(inst *ctrlInstance, ws controller.WatchSource, kk KindKey, delivered []RecordedWatchEvent) {
	for _, ev := range delivered {
		if h.refTrace != nil {
			var bLeaves, aLeaves map[string]string
			if ev.BeforeDoc != nil {
				bLeaves = FlattenRecordLeaves(*ev.BeforeDoc)
			}
			if ev.AfterDoc != nil {
				aLeaves = FlattenRecordLeaves(*ev.AfterDoc)
			}
			h.refTrace.Notifies = append(h.refTrace.Notifies, RefNotifyRecord{
				Controller:   inst.spec.Name,
				Kind:         kk,
				EventType:    ev.Event.Type,
				Object:       ev.Object,
				Writer:       ev.Writer,
				BeforeExists: ev.BeforeDoc != nil,
				AfterExists:  ev.AfterDoc != nil,
				BeforeLeaves: bLeaves,
				AfterLeaves:  aLeaves,
			})
		}
		inst.core.EnqueueWatchEvent(ws, ev.Event)
	}
}

func (h *ControllerHarness) matchesUnobservedPlanTarget(ctrlName string, kk KindKey) bool {
	if h.planRT == nil || h.planRT.plan.Family != PerturbationUnobserved {
		return false
	}
	if h.planRT.plan.Controller != ctrlName {
		return false
	}
	pk := h.planRT.plan.Kind
	if pk.Tenant != "" && pk.Tenant != kk.Tenant {
		return false
	}
	return pk.Group == kk.Group && pk.Kind == kk.Kind
}

func findWatchSource(watches []controller.WatchSource, kk KindKey) (controller.WatchSource, bool) {
	for _, ws := range watches {
		if ws.Tenant == kk.Tenant && ws.Group == kk.Group && ws.Kind == kk.Kind {
			return ws, true
		}
	}
	return controller.WatchSource{}, false
}

func (h *ControllerHarness) scheduleNextResync(inst *ctrlInstance, interval time.Duration) {
	delay := inst.core.NextResyncDelay(interval)
	delayMs := DurationToMsCeil(delay)
	if delayMs < 1 {
		delayMs = 1
	}
	inst.resyncSeq = h.q.ScheduleAfter(delayMs, func() {
		inst.resyncSeq = 0
		if inst.crashed || h.closed || h.fatalErr != nil {
			return
		}
		inst.resyncTicks++
		if h.inRecovery {
			h.resyncTicksInRecovery[inst.spec.Name]++
		}
		added := 0
		for _, ws := range inst.watches {
			if h.muts.DropUnitResync && ws.Group == work.GroupWork && ws.Kind == work.KindUnit {
				continue
			}
			kk := KindKey{Tenant: ws.Tenant, Group: ws.Group, Kind: ws.Kind}
			snap := inst.snapshots[kk]
			if snap == nil {
				continue
			}
			added += inst.core.EnqueueListItems(ws, snap.KVs(), snap.Rev())
		}
		h.q.Record("timer-resync", inst.spec.Name, strconv.Itoa(added))
		if added > 0 {
			h.sig.Record(UntimedEvent{
				Controller: inst.spec.Name,
				EventKind:  "timer:resync",
				Target:     inst.spec.Name,
				Outcome:    "enqueued",
			})
		}
		h.wakeIfIdle(inst)
		h.scheduleNextResync(inst, interval)
	})
}

func (h *ControllerHarness) scheduleNextNodeTick() {
	h.nodeTickSeq = h.q.ScheduleAfter(h.nodeTickMs, func() {
		h.nodeTickSeq = 0
		if h.closed || h.fatalErr != nil {
			return
		}
		h.nodeTicksTotal++
		if h.inRecovery {
			h.nodeTicksInRecovery++
		}
		if err := h.runNodeRuntimeTick(); err != nil {
			h.recordFatal(err)
			return
		}
		h.scheduleNextNodeTick()
	})
}

func (h *ControllerHarness) runNodeRuntimeTick() error {
	rootRev, err := h.root.CurrentRev(h.ctx)
	if err != nil {
		return err
	}
	if h.hasIdleNodeTick && rootRev == h.lastIdleNodeTickRootRev {
		return nil
	}
	recs, _, err := h.nodes.List(h.ctx)
	if err != nil {
		return err
	}
	healthy := make(map[string]bool, len(recs))
	for _, r := range recs {
		if r.State == detector.StateReady && !r.Evictable {
			healthy[r.Node] = true
		}
	}
	list, err := h.objs.List(h.ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
	if err != nil {
		return err
	}
	wrote := false
	for _, doc := range list.Items {
		u, uerr := controller.DecodeUnitItem(doc)
		if uerr != nil {
			return uerr
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: u.Name}
		if u.Spec.Placement == nil || !healthy[u.Spec.Placement.Node] {
			if u.Status.Phase == work.PhaseRunning {
				stoppedPhase := work.ProjectLifecyclePhase(lifecycle.State{Phase: lifecycle.PhaseStopped})
				err := h.SetActiveWriter(ActorNode, false, "patchStatus", func() error {
					_, perr := h.objs.PatchStatus(h.ctx, uObj, []patch.Op{
						{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(u.Revision)},
						{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(stoppedPhase)},
						{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionReady, Value: lkal.Record{Fields: []lkal.Field{
							{Key: "state", Value: lkal.Enum("false")},
							{Key: "reason", Value: lkal.String("NodeEvicted")},
						}}},
					})
					return perr
				})
				if err != nil {
					return err
				}
				wrote = true
				h.q.Record("node-stop-unit", u.Name, string(stoppedPhase))
				h.sig.Record(UntimedEvent{
					Controller: ActorNode,
					EventKind:  "write:patchStatus",
					Target:     formatObject(uObj),
					Outcome:    "ok:changed",
				})
			}
			continue
		}
		if u.Status.Phase == work.PhaseRunning && u.Status.AssignedNode == u.Spec.Placement.Node &&
			u.Status.Conditions[work.ConditionReady].State == "true" {
			continue
		}
		phase, perr := RunUnitToRunningPhase(h.cfg.Tenant, u.Name, u.Spec, h.q.NowMs())
		if perr != nil {
			return perr
		}
		if u.Status.Phase == phase && u.Status.AssignedNode == u.Spec.Placement.Node &&
			u.Status.Conditions[work.ConditionReady].State == "true" {
			continue
		}
		err := h.SetActiveWriter(ActorNode, false, "patchStatus", func() error {
			_, werr := h.objs.PatchStatus(h.ctx, uObj, []patch.Op{
				{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(u.Revision)},
				{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(phase)},
				{Kind: patch.OpSet, Path: "status/assignedNode", Value: lkal.String(u.Spec.Placement.Node)},
				{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionReady, Value: lkal.Record{Fields: []lkal.Field{
					{Key: "state", Value: lkal.Enum("true")},
					{Key: "reason", Value: lkal.String("Running")},
				}}},
			})
			return werr
		})
		if err != nil {
			return err
		}
		wrote = true
		h.q.Record("node-run-unit", u.Name, u.Spec.Placement.Node, string(phase))
		h.sig.Record(UntimedEvent{
			Controller: ActorNode,
			EventKind:  "write:patchStatus",
			Target:     formatObject(uObj),
			Outcome:    "ok:changed",
		})
	}
	if !wrote {
		h.hasIdleNodeTick = true
		h.lastIdleNodeTickRootRev = rootRev
	} else {
		h.hasIdleNodeTick = false
	}
	return nil
}

func (h *ControllerHarness) scheduleScriptEvents() {
	for _, aw := range h.cfg.AdminWrites {
		w := aw
		h.scriptRemaining++
		h.q.ScheduleAt(w.AtMs, func() {
			h.scriptRemaining--
			if h.closed || h.fatalErr != nil {
				return
			}
			if err := h.executeAdminWrite(w); err != nil {
				h.recordFatal(err)
			}
		})
	}
	for _, ne := range h.cfg.NodeEvents {
		ev := ne
		h.scriptRemaining++
		h.q.ScheduleAt(ev.AtMs, func() {
			h.scriptRemaining--
			if h.closed || h.fatalErr != nil {
				return
			}
			if err := h.executeNodeEvent(ev); err != nil {
				h.recordFatal(err)
			}
		})
	}
	for _, le := range h.cfg.LifecycleEvents {
		ev := le
		h.scriptRemaining++
		h.q.ScheduleAt(ev.AtMs, func() {
			h.scriptRemaining--
			if h.closed || h.fatalErr != nil {
				return
			}
			if err := h.executeLifecycleEvent(ev); err != nil {
				h.recordFatal(err)
			}
		})
	}
	for _, ce := range h.cfg.CustomEvents {
		ev := ce
		h.scriptRemaining++
		h.q.ScheduleAt(ev.AtMs, func() {
			h.scriptRemaining--
			if h.closed || h.fatalErr != nil || ev.Fn == nil {
				return
			}
			if err := ev.Fn(h.ctx, h); err != nil {
				h.recordFatal(err)
			}
		})
	}
}

func (h *ControllerHarness) executeAdminWrite(w AdminWrite) error {
	principal := w.Principal
	if principal.ID == "" {
		principal = PrincipalAdmin
	}
	writerName := ActorAdmin
	if principal == PrincipalRogue {
		writerName = ActorRogue
	}
	switch w.Kind {
	case AdminCreateWorkload:
		spec, err := work.EncodeWorkloadSpec(w.Workload)
		if err != nil {
			return err
		}
		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: w.Name}
		if err := h.SetActiveWriter(writerName, false, "create", func() error {
			_, cerr := h.objs.Create(h.ctx, principal, controller.BuildSpecEnvelope(obj, 0, spec))
			return cerr
		}); err != nil {
			return err
		}
		h.q.Record("admin-create-workload", w.Name, strconv.FormatInt(w.Workload.Replicas, 10))
		h.sig.Record(UntimedEvent{Controller: writerName, EventKind: "write:create", Target: formatObject(obj), Outcome: "ok:created"})
		return nil

	case AdminUpdateWorkload:
		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: w.Name}
		cur, err := h.objs.Get(h.ctx, obj)
		if err != nil {
			return err
		}
		spec, err := work.EncodeWorkloadSpec(w.Workload)
		if err != nil {
			return err
		}
		if err := h.SetActiveWriter(writerName, false, "update", func() error {
			_, uerr := h.objs.Update(h.ctx, principal, controller.BuildSpecEnvelope(obj, controller.EnvelopeRevision(cur), spec))
			return uerr
		}); err != nil {
			return err
		}
		h.q.Record("admin-update-workload", w.Name, strconv.FormatInt(w.Workload.Replicas, 10))
		h.sig.Record(UntimedEvent{Controller: writerName, EventKind: "write:update", Target: formatObject(obj), Outcome: "ok:changed"})
		return nil

	case AdminDeleteWorkload:
		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: w.Name}
		err := h.SetActiveWriter(writerName, false, "delete", func() error {
			return h.objs.Delete(h.ctx, obj, 0)
		})
		if errors.Is(err, resource.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		h.q.Record("admin-delete-workload", w.Name)
		h.sig.Record(UntimedEvent{Controller: writerName, EventKind: "write:delete", Target: formatObject(obj), Outcome: "ok:changed"})
		return nil

	case AdminApplyUnit:
		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: w.Name}
		unitSpec := w.Unit
		if len(unitSpec.Owner) == 2 && unitSpec.Owner[0] == work.QualifiedWorkload && unitSpec.OwnerUID == "" {
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: unitSpec.Owner[1]}
			if wlDoc, gerr := h.objs.Get(h.ctx, wlObj); gerr == nil {
				unitSpec.OwnerUID = controller.EnvelopeUID(wlDoc)
			}
		}
		spec, err := work.EncodeUnitSpec(unitSpec)
		if err != nil {
			return err
		}
		if err := h.SetActiveWriter(writerName, false, "apply", func() error {
			_, aerr := h.objs.Apply(h.ctx, principal, controller.BuildSpecEnvelope(obj, 0, spec), resource.ApplyOptions{})
			return aerr
		}); err != nil {
			return err
		}
		h.q.Record("admin-apply-unit", w.Name, writerName)
		h.sig.Record(UntimedEvent{Controller: writerName, EventKind: "write:apply", Target: formatObject(obj), Outcome: "ok:changed"})
		return nil

	case AdminDeleteUnit:
		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: w.Name}
		err := h.SetActiveWriter(writerName, false, "delete", func() error {
			return h.objs.Delete(h.ctx, obj, 0)
		})
		if errors.Is(err, resource.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		h.q.Record("admin-delete-unit", w.Name)
		h.sig.Record(UntimedEvent{Controller: writerName, EventKind: "write:delete", Target: formatObject(obj), Outcome: "ok:changed"})
		return nil

	case AdminCustom:
		if w.Custom == nil {
			return nil
		}
		return h.SetActiveWriter(writerName, false, "custom", func() error {
			return w.Custom(h.ctx, h.objs, h.histStore)
		})
	default:
		return fmt.Errorf("clustersim: unknown AdminWriteKind %d", w.Kind)
	}
}

func (h *ControllerHarness) executeNodeEvent(ev NodeScriptEvent) error {
	rec, err := h.nodes.Get(h.ctx, ev.Node)
	if err != nil {
		return err
	}
	switch ev.Kind {
	case NodeSetReady:
		h.nodeSeq++
		if out, serr := h.nodes.SetReady(h.ctx, rec, h.nodeSeq); serr != nil || out != liveness.Committed {
			return fmt.Errorf("clustersim: SetReady(%s): (%v, %v)", ev.Node, out, serr)
		}
		h.q.Record("node-set-ready", ev.Node)
	case NodeSetNotReady:
		if rec.State != detector.StateNotReady {
			h.nodeSeq++
			if out, serr := h.nodes.SetNotReady(h.ctx, rec, h.nodeSeq); serr != nil || out != liveness.Committed {
				return fmt.Errorf("clustersim: SetNotReady(%s): (%v, %v)", ev.Node, out, serr)
			}
		}
		h.q.Record("node-set-notready", ev.Node)
	case NodeGrantEviction:
		h.nodeSeq++
		if out, serr := h.nodes.GrantEviction(h.ctx, rec, h.nodeSeq, len(h.cfg.Nodes)); serr != nil || out != liveness.Committed {
			return fmt.Errorf("clustersim: GrantEviction(%s): (%v, %v)", ev.Node, out, serr)
		}
		h.q.Record("node-grant-eviction", ev.Node)
	case NodeEvict:
		if rec.State != detector.StateNotReady {
			h.nodeSeq++
			if out, serr := h.nodes.SetNotReady(h.ctx, rec, h.nodeSeq); serr != nil || out != liveness.Committed {
				return fmt.Errorf("clustersim: SetNotReady(%s): (%v, %v)", ev.Node, out, serr)
			}
			rec, err = h.nodes.Get(h.ctx, ev.Node)
			if err != nil {
				return err
			}
		}
		if !rec.Evictable {
			h.nodeSeq++
			if out, serr := h.nodes.GrantEviction(h.ctx, rec, h.nodeSeq, len(h.cfg.Nodes)); serr != nil || out != liveness.Committed {
				return fmt.Errorf("clustersim: GrantEviction(%s): (%v, %v)", ev.Node, out, serr)
			}
		}
		h.q.Record("node-evicted", ev.Node)
	default:
		return fmt.Errorf("clustersim: unknown NodeEventKind %d", ev.Kind)
	}
	return nil
}

func (h *ControllerHarness) executeLifecycleEvent(ev ControllerLifecycleEvent) error {
	switch ev.Kind {
	case LifecycleCrash:
		h.CrashController(ev.Controller)
		return nil
	case LifecycleRestart:
		return h.RestartController(ev.Controller)
	case LifecyclePartitionStart:
		if ev.Controller == "" {
			h.partitionedAll = true
		} else {
			h.partitioned[ev.Controller] = true
		}
		h.q.Record("partition-start", ev.Controller)
		return nil
	case LifecyclePartitionEnd:
		if ev.Controller == "" {
			h.partitionedAll = false
			clear(h.partitioned)
		} else {
			delete(h.partitioned, ev.Controller)
		}
		h.q.Record("partition-end", ev.Controller)
		return nil
	default:
		return fmt.Errorf("clustersim: unknown LifecycleEventKind %d", ev.Kind)
	}
}

func (h *ControllerHarness) canInjectFault() bool {
	if h.cfg.JitterFree || h.inRecovery {
		return false
	}
	if h.cfg.Faults.MaxInjected > 0 && h.injectedFaults >= h.cfg.Faults.MaxInjected {
		return false
	}
	return true
}

func (h *ControllerHarness) rollPermille(p int) bool {
	if p <= 0 {
		return false
	}
	if p >= 1000 {
		return true
	}
	return h.faultRng.Int64N(1000) < int64(p)
}

type ctrlBackendWrapper struct {
	h            *ControllerHarness
	inst         *ctrlInstance
	maxRetries   int
	reconcileKey string
	reconcileSeq uint64

	inReRead            bool
	retryTarget         keyspace.Object
	retryOp             string
	retryCause          ConflictClass
	reReadAttempts      int
	reReadTargetFetched bool
	reReadObjects       map[keyspace.Object]bool
	reReadLists         map[KindKey]bool
	reReadNodes         bool
	initialInputs       InputSnapshot
	retryInputs         *InputSnapshot
}

func (w *ctrlBackendWrapper) beginReconcile(key string, seq uint64) {
	w.reconcileKey = key
	w.reconcileSeq = seq
	w.clearReRead()
	w.initialInputs = newInputSnapshot()
}

func (w *ctrlBackendWrapper) endReconcile() {
	w.clearReRead()
	w.initialInputs = newInputSnapshot()
	w.reconcileKey = ""
}

func (w *ctrlBackendWrapper) enterReRead(target keyspace.Object, op string, cause ConflictClass, nextAttempt int) {
	w.inReRead = true
	w.retryTarget = target
	w.retryOp = op
	w.retryCause = cause
	w.reReadAttempts = nextAttempt
	w.reReadTargetFetched = false
	w.reReadObjects = make(map[keyspace.Object]bool)
	w.reReadLists = make(map[KindKey]bool)
	w.reReadNodes = false
	cp := w.initialInputs.Clone()
	w.retryInputs = &cp
}

func (w *ctrlBackendWrapper) clearReRead() {
	w.inReRead = false
	w.retryTarget = keyspace.Object{}
	w.retryOp = ""
	w.retryCause = ConflictNone
	w.reReadAttempts = 0
	w.reReadTargetFetched = false
	w.reReadObjects = nil
	w.reReadLists = nil
	w.reReadNodes = false
	w.retryInputs = nil
}

func cloneNodesInput(in RecordedNodesInput) RecordedNodesInput {
	return RecordedNodesInput{
		HasRead:           in.HasRead,
		Nodes:             slices.Clone(in.Nodes),
		ReadRev:           in.ReadRev,
		StoreRevAtRead:    in.StoreRevAtRead,
		MatchedLiveAtRead: in.MatchedLiveAtRead,
	}
}

func (w *ctrlBackendWrapper) propagatePlacementAbortedRetryInputs() {
	if !w.inReRead || w.retryInputs == nil || w.inst.spec.Role != RolePlacement {
		return
	}
	if w.retryOp != "apply" && w.retryOp != "prune" && w.retryOp != "applyExact" {
		return
	}
	if w.reReadNodes {
		w.initialInputs.Nodes = cloneNodesInput(w.retryInputs.Nodes)
	}
	if w.reReadTargetFetched {
		if rec, ok := w.retryInputs.Objects[w.retryTarget]; ok {
			rec.Doc = cloneLKALRecord(rec.Doc)
			w.initialInputs.Objects[w.retryTarget] = rec
		}
	}
}

func (w *ctrlBackendWrapper) computeRetryFreshNonTarget(tenantName string) bool {
	if !w.reReadTargetFetched {
		return false
	}
	for obj := range w.initialInputs.Objects {
		if obj == w.retryTarget {
			continue
		}
		if w.reReadObjects[obj] {
			continue
		}
		kk := KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}
		if w.reReadLists[kk] {
			continue
		}
		return false
	}
	for kk := range w.initialInputs.Lists {
		if !w.reReadLists[kk] {
			return false
		}
	}
	if w.initialInputs.Nodes.HasRead && !w.reReadNodes {
		return false
	}
	return true
}

func (w *ctrlBackendWrapper) activeInputs() *InputSnapshot {
	if w.inReRead && w.retryInputs != nil {
		return w.retryInputs
	}
	return &w.initialInputs
}

func (w *ctrlBackendWrapper) parkAndRun(isWrite bool, opName, target string, exec func()) error {
	if w.inst.crashed {
		return errInstanceCrashed
	}
	extra := w.inst.pendingBackoffMs
	w.inst.pendingBackoffMs = 0
	if w.h.muts.SerializeControllers {
		if extra > 0 {
			w.h.q.Record("ctrl-backoff-inline", w.inst.spec.Name, strconv.FormatInt(extra, 10))
		}
		w.h.countFiredCtrlEvent()
		exec()
		if w.inst.crashed {
			return errInstanceCrashed
		}
		return nil
	}
	ok := w.inst.yield(parkedRequest{
		kind:       yieldCall,
		exec:       exec,
		isWrite:    isWrite,
		delayExtra: extra,
		opName:     opName,
		target:     target,
	})
	if !ok || w.inst.crashed {
		return errInstanceCrashed
	}
	return nil
}

func (w *ctrlBackendWrapper) Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error) {
	var (
		doc    lkal.Record
		exists bool
		err    error
	)
	target := formatObject(obj)
	if perr := w.parkAndRun(false, "read:get", target, func() {
		// If a previous target's retry aborted with ok=false and the reconcile moved on to either
		// a different object of the same kind or a second Get of retryTarget without an intervening write,
		// reset re-read state so this Get is a first read.
		if w.inReRead && ((obj.Group == w.retryTarget.Group && obj.Kind == w.retryTarget.Kind && obj != w.retryTarget) || (obj == w.retryTarget && w.reReadTargetFetched)) {
			w.propagatePlacementAbortedRetryInputs()
			w.clearReRead()
		}
		isReRead := w.inReRead
		readClass := "first"
		if isReRead {
			readClass = "reread"
		}
		if w.h.isPartitioned(w.inst.spec.Name) {
			err = fmt.Errorf("%w: %w", resource.ErrReadFailed, errPartitioned)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:get", target, readClass, "err:read")
			return
		}
		if w.h.canInjectFault() && w.h.rollPermille(w.h.cfg.Faults.ReadErrPermille) {
			w.h.injectedFaults++
			err = fmt.Errorf("%w: injected read error", resource.ErrReadFailed)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:get", target, readClass, "err:injected")
			return
		}

		storeRev, _ := w.h.rawView.CurrentRev(ctx)
		if isReRead && obj != w.retryTarget && w.h.muts.ReuseStaleNonTargetInputsOnRetry {
			if prev, ok := w.initialInputs.Objects[obj]; ok {
				doc = cloneLKALRecord(prev.Doc)
				exists = prev.Exists
				w.activeInputs().Objects[obj] = RecordedObjectInput{
					Object:         obj,
					Exists:         exists,
					Doc:            cloneLKALRecord(doc),
					ReadRev:        prev.ReadRev,
					StoreRevAtRead: storeRev,
					FromSnapshot:   prev.FromSnapshot,
				}
				w.recordReadEvent("read:get", target, readClass, readBoolOutcome(exists))
				return
			}
		}

		kk := KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}
		snap, hasSnap := w.inst.snapshots[kk]
		useSnap := !isReRead && hasSnap && !w.h.muts.FirstReadFromLiveStore
		var readRev store.Rev
		if useSnap {
			doc, exists, err = snap.Get(obj)
			readRev = snap.Rev()
		} else {
			doc, exists, err = w.h.baseBackend.Get(ctx, tenantName, obj)
			readRev = storeRev
		}
		if err != nil {
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:get", target, readClass, "err:read")
			return
		}
		w.activeInputs().Objects[obj] = RecordedObjectInput{
			Object:         obj,
			Exists:         exists,
			Doc:            cloneLKALRecord(doc),
			ReadRev:        readRev,
			StoreRevAtRead: storeRev,
			FromSnapshot:   useSnap,
		}
		if isReRead && !useSnap {
			if obj == w.retryTarget {
				w.reReadTargetFetched = true
				if !exists && w.retryOp != "apply" {
					w.clearReRead()
				}
			} else {
				w.reReadObjects[obj] = true
			}
		}
		w.recordReadEvent("read:get", target, readClass, readBoolOutcome(exists))
	}); perr != nil {
		return lkal.Record{}, false, perr
	}
	return doc, exists, err
}

func (w *ctrlBackendWrapper) GetLinearizable(ctx context.Context, tenantName string, obj keyspace.Object, minRev store.Rev) (lkal.Record, bool, store.Rev, error) {
	var (
		doc     lkal.Record
		exists  bool
		readRev store.Rev
		err     error
	)
	target := formatObject(obj)
	if perr := w.parkAndRun(false, "read:get", target, func() {
		if w.inReRead && ((obj.Group == w.retryTarget.Group && obj.Kind == w.retryTarget.Kind && obj != w.retryTarget) || (obj == w.retryTarget && w.reReadTargetFetched)) {
			w.propagatePlacementAbortedRetryInputs()
			w.clearReRead()
		}
		isReRead := w.inReRead
		readClass := "first"
		if isReRead {
			readClass = "reread"
		}
		if w.h.isPartitioned(w.inst.spec.Name) {
			err = fmt.Errorf("%w: %w", resource.ErrReadFailed, errPartitioned)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:get", target, readClass, "err:read")
			return
		}
		if w.h.canInjectFault() && w.h.rollPermille(w.h.cfg.Faults.ReadErrPermille) {
			w.h.injectedFaults++
			err = fmt.Errorf("%w: injected read error", resource.ErrReadFailed)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:get", target, readClass, "err:injected")
			return
		}

		storeRev, _ := w.h.rawView.CurrentRev(ctx)
		doc, exists, readRev, err = w.h.baseBackend.GetLinearizable(ctx, tenantName, obj, minRev)
		if err != nil {
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:get", target, readClass, "err:read")
			return
		}
		w.activeInputs().Objects[obj] = RecordedObjectInput{
			Object:         obj,
			Exists:         exists,
			Doc:            cloneLKALRecord(doc),
			ReadRev:        readRev,
			StoreRevAtRead: storeRev,
			FromSnapshot:   false,
		}
		if isReRead {
			if obj == w.retryTarget {
				w.reReadTargetFetched = true
				if !exists && w.retryOp != "apply" {
					w.clearReRead()
				}
			} else {
				w.reReadObjects[obj] = true
			}
		}
		w.recordReadEvent("read:get", target, readClass, readBoolOutcome(exists))
	}); perr != nil {
		return lkal.Record{}, false, 0, perr
	}
	return doc, exists, readRev, err
}

func (w *ctrlBackendWrapper) List(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error) {
	var (
		res resource.ListResult
		err error
	)
	kk := KindKey{Tenant: tenantName, Group: group, Kind: kind}
	target := kk.String()
	if perr := w.parkAndRun(false, "read:list", target, func() {
		isReRead := w.inReRead
		readClass := "first"
		if isReRead {
			readClass = "reread"
		}
		if w.h.isPartitioned(w.inst.spec.Name) {
			err = fmt.Errorf("%w: %w", resource.ErrReadFailed, errPartitioned)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:list", target, readClass, "err:read")
			return
		}
		if w.h.canInjectFault() && w.h.rollPermille(w.h.cfg.Faults.ReadErrPermille) {
			w.h.injectedFaults++
			err = fmt.Errorf("%w: injected read error", resource.ErrReadFailed)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:list", target, readClass, "err:injected")
			return
		}

		storeRev, _ := w.h.rawView.CurrentRev(ctx)
		if isReRead && w.h.muts.ReuseStaleNonTargetInputsOnRetry {
			if prev, ok := w.initialInputs.Lists[kk]; ok {
				items := cloneRecordSlice(prev.Items)
				res = resource.ListResult{Items: items, Revision: prev.ReadRev}
				w.activeInputs().Lists[kk] = RecordedListInput{
					Kind:           kk,
					Items:          cloneRecordSlice(items),
					ReadRev:        prev.ReadRev,
					StoreRevAtRead: storeRev,
					FromSnapshot:   prev.FromSnapshot,
				}
				w.recordReadEvent("read:list", target, readClass, "ok")
				return
			}
		}

		snap, hasSnap := w.inst.snapshots[kk]
		useSnap := !isReRead && hasSnap && !w.h.muts.FirstReadFromLiveStore
		if useSnap {
			res, err = snap.List(w.h.history, opts)
		} else {
			res, err = w.h.baseBackend.List(ctx, tenantName, group, kind, opts)
		}
		if err != nil {
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:list", target, readClass, "err:read")
			return
		}
		w.activeInputs().Lists[kk] = RecordedListInput{
			Kind:           kk,
			Items:          cloneRecordSlice(res.Items),
			ReadRev:        res.Revision,
			StoreRevAtRead: storeRev,
			FromSnapshot:   useSnap,
		}
		if isReRead && !useSnap {
			w.h.liveListReReads++
			if opts.AtRev == 0 && opts.Continue == "" && res.Continue == "" {
				w.reReadLists[kk] = true
			}
		}
		w.recordReadEvent("read:list", target, readClass, "ok")
	}); perr != nil {
		return resource.ListResult{}, perr
	}
	return res, err
}

func (w *ctrlBackendWrapper) HasBackRef(ctx context.Context, tenantName string, targetObj, source keyspace.Object) (bool, error) {
	var (
		has bool
		err error
	)
	target := formatObject(targetObj) + "<-" + formatObject(source)
	if perr := w.parkAndRun(false, "read:hasBackRef", target, func() {
		readClass := "first"
		if w.inReRead {
			readClass = "reread"
		}
		if w.h.isPartitioned(w.inst.spec.Name) {
			err = fmt.Errorf("%w: %w", resource.ErrReadFailed, errPartitioned)
			w.recordReadEvent("read:hasBackRef", target, readClass, "err:read")
			return
		}
		// HasBackRef is never cached in production (ADR 0073 D4); always read live store.
		has, err = w.h.baseBackend.HasBackRef(ctx, tenantName, targetObj, source)
		if err != nil {
			w.recordReadEvent("read:hasBackRef", target, readClass, "err:read")
			return
		}
		w.recordReadEvent("read:hasBackRef", target, readClass, readBoolOutcome(has))
	}); perr != nil {
		return false, perr
	}
	return has, err
}

func (w *ctrlBackendWrapper) ListNodes(ctx context.Context) ([]liveness.Record, store.Rev, error) {
	var (
		recs []liveness.Record
		rev  store.Rev
		err  error
	)
	if perr := w.parkAndRun(false, "read:listNodes", "sys/nodes", func() {
		isReRead := w.inReRead
		readClass := "first"
		if isReRead {
			readClass = "reread"
		}
		if w.h.isPartitioned(w.inst.spec.Name) {
			err = fmt.Errorf("%w: %w", resource.ErrReadFailed, errPartitioned)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:listNodes", "sys/nodes", readClass, "err:read")
			return
		}
		if w.h.canInjectFault() && w.h.rollPermille(w.h.cfg.Faults.ReadErrPermille) {
			w.h.injectedFaults++
			err = fmt.Errorf("%w: injected read error", resource.ErrReadFailed)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:listNodes", "sys/nodes", readClass, "err:injected")
			return
		}
		if isReRead && w.h.muts.ReuseStaleNonTargetInputsOnRetry && w.initialInputs.Nodes.HasRead {
			recs = slices.Clone(w.initialInputs.Nodes.Nodes)
			rev = w.initialInputs.Nodes.ReadRev
			liveRecs, liveRev, liveErr := w.h.baseBackend.ListNodes(ctx)
			matched := liveErr == nil && nodeRecordsEqual(recs, liveRecs)
			w.activeInputs().Nodes = RecordedNodesInput{
				HasRead:           true,
				Nodes:             slices.Clone(recs),
				ReadRev:           rev,
				StoreRevAtRead:    liveRev,
				MatchedLiveAtRead: matched,
			}
			w.recordReadEvent("read:listNodes", "sys/nodes", readClass, "ok")
			return
		}
		// ListNodes is never cached in production (ADR 0073 D4); always read live registry.
		recs, rev, err = w.h.baseBackend.ListNodes(ctx)
		if err != nil {
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:listNodes", "sys/nodes", readClass, "err:read")
			return
		}
		w.activeInputs().Nodes = RecordedNodesInput{
			HasRead:           true,
			Nodes:             slices.Clone(recs),
			ReadRev:           rev,
			StoreRevAtRead:    rev,
			MatchedLiveAtRead: true,
		}
		if isReRead {
			w.h.liveNodeListReReads++
			w.reReadNodes = true
		}
		w.recordReadEvent("read:listNodes", "sys/nodes", readClass, "ok")
	}); perr != nil {
		return nil, 0, perr
	}
	return recs, rev, err
}

func (w *ctrlBackendWrapper) ListNodeHealth(ctx context.Context, atRev store.Rev) ([]nodehealth.Record, error) {
	var (
		recs []nodehealth.Record
		err  error
	)
	if perr := w.parkAndRun(false, "read:listNodeHealth", "sys/node-health", func() {
		isReRead := w.inReRead
		readClass := "first"
		if isReRead {
			readClass = "reread"
		}
		if w.h.isPartitioned(w.inst.spec.Name) {
			err = fmt.Errorf("%w: %w", resource.ErrReadFailed, errPartitioned)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:listNodeHealth", "sys/node-health", readClass, "err:read")
			return
		}
		if w.h.canInjectFault() && w.h.rollPermille(w.h.cfg.Faults.ReadErrPermille) {
			w.h.injectedFaults++
			err = fmt.Errorf("%w: injected read error", resource.ErrReadFailed)
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:listNodeHealth", "sys/node-health", readClass, "err:injected")
			return
		}
		if isReRead && w.h.muts.ReuseStaleNonTargetInputsOnRetry && w.initialInputs.Nodes.HasHealth {
			recs = cloneNodeHealthRecords(w.initialInputs.Nodes.NodeHealth)
			liveRecs, liveErr := w.h.baseBackend.ListNodeHealth(ctx, atRev)
			matched := w.activeInputs().Nodes.MatchedLiveAtRead && liveErr == nil && nodeHealthCordonEqual(recs, liveRecs)
			w.activeInputs().Nodes.HasHealth = true
			w.activeInputs().Nodes.NodeHealth = cloneNodeHealthRecords(recs)
			w.activeInputs().Nodes.MatchedLiveAtRead = matched
			w.recordReadEvent("read:listNodeHealth", "sys/node-health", readClass, "ok")
			return
		}
		recs, err = w.h.baseBackend.ListNodeHealth(ctx, atRev)
		if err != nil {
			if isReRead {
				w.clearReRead()
			}
			w.recordReadEvent("read:listNodeHealth", "sys/node-health", readClass, "err:read")
			return
		}
		w.activeInputs().Nodes.HasHealth = true
		w.activeInputs().Nodes.NodeHealth = cloneNodeHealthRecords(recs)
		w.recordReadEvent("read:listNodeHealth", "sys/node-health", readClass, "ok")
	}); perr != nil {
		return nil, perr
	}
	return recs, err
}

func (w *ctrlBackendWrapper) Apply(ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	obj, _ := envelope.Object(decl)
	expectedRev := controller.EnvelopeRevision(decl)
	if opts.CreateOnly {
		expectedRev = 0
	}
	var (
		res resource.ApplyResult
		err error
	)
	err = w.execWrite(ctx, tenantName, obj, "apply", true, expectedRev, opts.CreateOnly, func() (bool, error) {
		appliedDecl := w.maybeMutateApplyDecl(obj, decl)
		r, aerr := w.h.baseBackend.Apply(ctx, tenantName, p, appliedDecl, opts)
		res = r
		return r.Created, aerr
	})
	return res, err
}

func (w *ctrlBackendWrapper) Prune(ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	obj, _ := envelope.Object(decl)
	expectedRev := controller.EnvelopeRevision(decl)
	var (
		res resource.ApplyResult
		err error
	)
	err = w.execWrite(ctx, tenantName, obj, "prune", true, expectedRev, false, func() (bool, error) {
		r, perr := w.h.baseBackend.Prune(ctx, tenantName, p, decl, opts)
		res = r
		return r.Created, perr
	})
	return res, err
}

func (w *ctrlBackendWrapper) ApplyExact(ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	obj, _ := envelope.Object(decl)
	expectedRev := controller.EnvelopeRevision(decl)
	var (
		res resource.ApplyResult
		err error
	)
	err = w.execWrite(ctx, tenantName, obj, "applyExact", true, expectedRev, false, func() (bool, error) {
		appliedDecl := w.maybeMutateApplyDecl(obj, decl)
		r, aerr := w.h.baseBackend.ApplyExact(ctx, tenantName, p, appliedDecl, opts)
		res = r
		return r.Created, aerr
	})
	return res, err
}

func (w *ctrlBackendWrapper) Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error {
	return w.execWrite(ctx, tenantName, obj, "delete", true, rev, false, func() (bool, error) {
		return false, w.h.baseBackend.Delete(ctx, tenantName, obj, rev)
	})
}

func (w *ctrlBackendWrapper) UpdateStatus(ctx context.Context, tenantName string, cand lkal.Record) (lkal.Record, error) {
	obj, _ := envelope.Object(cand)
	expectedRev := controller.EnvelopeRevision(cand)
	var (
		res lkal.Record
		err error
	)
	err = w.execWrite(ctx, tenantName, obj, "updateStatus", false, expectedRev, false, func() (bool, error) {
		r, uerr := w.h.baseBackend.UpdateStatus(ctx, tenantName, cand)
		res = r
		return false, uerr
	})
	return res, err
}

func (w *ctrlBackendWrapper) PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	expectedRev := extractPatchExpectedRev(ops)
	var (
		res lkal.Record
		err error
	)
	err = w.execWrite(ctx, tenantName, obj, "patchStatus", false, expectedRev, false, func() (bool, error) {
		r, perr := w.h.baseBackend.PatchStatus(ctx, tenantName, obj, ops)
		res = r
		return false, perr
	})
	return res, err
}

func (w *ctrlBackendWrapper) execWrite(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	op string,
	isSpec bool,
	expectedRev int64,
	createOnly bool,
	call func() (created bool, err error),
) error {
	var retErr error
	target := formatObject(obj)
	eventKind := "write:" + op
	if perr := w.parkAndRun(true, eventKind, target, func() {
		isRetry := w.inReRead && obj == w.retryTarget && op == w.retryOp
		if w.inReRead && !isRetry {
			w.propagatePlacementAbortedRetryInputs()
		}
		retryCause := ConflictNone
		retryFreshNonTarget := false
		writeAttempt := 0
		hadReReadNodes := false
		hadReReadTarget := false
		var inputsSnap, initialCopy InputSnapshot
		if isRetry && w.retryInputs != nil {
			inputsSnap = w.retryInputs.Clone()
			initialCopy = w.initialInputs.Clone()
			retryCause = w.retryCause
			writeAttempt = w.reReadAttempts
			hadReReadNodes = w.reReadNodes
			hadReReadTarget = w.reReadTargetFetched
			retryFreshNonTarget = w.computeRetryFreshNonTarget(tenantName)
		} else {
			inputsSnap = w.initialInputs.Clone()
			if w.h.cfg.evalOnWriteOnly && !w.h.cfg.RetainWriteObservations {
				initialCopy = inputsSnap
			} else {
				initialCopy = w.initialInputs.Clone()
			}
		}
		w.clearReRead()

		var observedRev store.Rev
		if recIn, ok := inputsSnap.Objects[obj]; ok {
			observedRev = recIn.ReadRev
		} else if listIn, ok := inputsSnap.Lists[KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}]; ok {
			observedRev = listIn.ReadRev
		}

		evalSnapOnly := w.h.cfg.evalOnWriteOnly && !w.h.cfg.CaptureStoreSnapshots && !w.h.cfg.RetainWriteObservations
		customNeedsFullSnap := w.h.cfg.CaptureStoreSnapshots || w.h.cfg.RetainWriteObservations || (w.h.cfg.OnWrite != nil && !evalSnapOnly)
		customNeedsDocs := w.h.cfg.RetainWriteObservations || (w.h.cfg.OnWrite != nil && !evalSnapOnly)
		snapStore := func() *ClusterStoreSnapshot {
			if w.h.cfg.RetainWriteObservations {
				s, _ := w.h.LiveClusterSnapshot()
				return s
			}
			s, _ := w.h.cachedLiveClusterSnapshot()
			return s
		}

		revBefore, _ := w.h.rawView.CurrentRev(ctx)
		var (
			beforeStore    *ClusterStoreSnapshot
			rawErr         error
			injected       bool
			created        bool
			nonBodyTxnFail bool
			committedEvs   []RecordedWatchEvent
		)

		if w.h.isPartitioned(w.inst.spec.Name) {
			if customNeedsFullSnap || (evalSnapOnly && (w.h.inRecovery || !isRetry)) {
				beforeStore = snapStore()
			}
			rawErr = fmt.Errorf("%w: %w", resource.ErrReadFailed, errPartitioned)
		} else if w.h.canInjectFault() && w.h.rollPermille(w.h.cfg.Faults.CASPermille+w.h.muts.ExtraFaultInjectionPermille) {
			if customNeedsFullSnap {
				beforeStore = snapStore()
			}
			w.h.injectedFaults++
			injected = true
			if op == "patchStatus" {
				rawErr = &patch.Error{Kind: patch.Conflict, Path: resource.RevisionPath, Detail: "injected CAS conflict"}
			} else {
				rawErr = &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "injected CAS conflict"}
			}
		} else if w.h.canInjectFault() && w.h.rollPermille(w.h.cfg.Faults.K502AbortPermille) {
			if customNeedsFullSnap {
				beforeStore = snapStore()
			}
			w.h.injectedFaults++
			injected = true
			rawErr = &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "injected K502 without commit"}
		} else {
			injectK502Commit := w.h.canInjectFault() && w.h.rollPermille(w.h.cfg.Faults.K502CommitPermille)
			if customNeedsFullSnap || (evalSnapOnly && (w.h.inRecovery || (!isRetry && !injectK502Commit))) {
				beforeStore = snapStore()
			}
			w.h.histStore.resetLastTxn()
			_ = w.h.setActiveWriterWithTarget(w.inst.spec.Name, true, op, obj, func() error {
				created, rawErr = call()
				return nil
			})
			nonBodyTxnFail = w.h.histStore.lastTxnNonBodyFail
			committedEvs = slices.Clone(w.h.histStore.lastCommittedEvs)
			if rawErr == nil && injectK502Commit {
				w.h.injectedFaults++
				injected = true
				rawErr = &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "injected K502 after commit"}
			} else if beforeStore == nil && evalSnapOnly && !isRetry && !injected {
				beforeStore = snapStore()
			}
		}

		revAfter, _ := w.h.rawView.CurrentRev(ctx)
		storeChanged := revAfter > revBefore && len(committedEvs) > 0

		var (
			beforeDoc     *lkal.Record
			afterDoc      *lkal.Record
			existedBefore bool
			existsAfter   bool
			curBodyRev    store.Rev
		)
		matchedEvIdx := -1
		if storeChanged {
			for i := range committedEvs {
				if committedEvs[i].Object == obj {
					matchedEvIdx = i
					break
				}
			}
		}
		needPlacementAfterDoc := rawErr == nil && w.inst.spec.Role == RolePlacement && isRetry && (op == "apply" || op == "prune" || op == "applyExact")
		needChangedDocs := storeChanged && (w.h.refTrace != nil || (w.h.planRT != nil && w.h.planRT.plan.Family == PerturbationIntermediate))
		if matchedEvIdx >= 0 {
			cev := committedEvs[matchedEvIdx]
			if cev.BeforeDoc != nil {
				existedBefore = true
				if customNeedsDocs {
					cp := cloneLKALRecord(*cev.BeforeDoc)
					beforeDoc = &cp
				} else {
					beforeDoc = cev.BeforeDoc
				}
			}
			if cev.Event.Type != watchcache.EventDelete && cev.AfterDoc != nil {
				existsAfter = true
				curBodyRev = cev.ModRev
				if customNeedsDocs {
					cp := cloneLKALRecord(*cev.AfterDoc)
					afterDoc = &cp
				} else {
					afterDoc = cev.AfterDoc
				}
			}
		} else if customNeedsDocs || needPlacementAfterDoc || needChangedDocs {
			afterDocVal, okA, _ := w.h.baseBackend.Get(ctx, tenantName, obj)
			if okA {
				existsAfter = true
				curBodyRev = store.Rev(controller.EnvelopeRevision(afterDocVal))
				cp := cloneLKALRecord(afterDocVal)
				afterDoc = &cp
			}
			if !storeChanged {
				existedBefore = existsAfter
				if afterDoc != nil {
					cp := cloneLKALRecord(*afterDoc)
					beforeDoc = &cp
				}
			} else if rel, rerr := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: tenantName, Object: obj}).Rel(); rerr == nil {
				if kv, _, gerr := w.h.rawView.Get(ctx, rel, revBefore); gerr == nil {
					if bDoc, derr := resource.DecodeObject(obj, kv.Value, kv.ModRev); derr == nil {
						existedBefore = true
						beforeDoc = &bDoc
					}
				}
			}
		} else if rawErr != nil {
			if rel, rerr := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: tenantName, Object: obj}).Rel(); rerr == nil {
				if kv, _, gerr := w.h.rawView.Get(ctx, rel, revAfter); gerr == nil {
					existsAfter = true
					curBodyRev = kv.ModRev
				}
			}
		}

		var afterStore *ClusterStoreSnapshot
		needAfterStore := (customNeedsFullSnap && (rawErr == nil || storeChanged)) || (evalSnapOnly && w.h.inRecovery && rawErr == nil)
		if needAfterStore {
			if !storeChanged && beforeStore != nil && !w.h.cfg.RetainWriteObservations {
				afterStore = beforeStore
			} else {
				afterStore = snapStore()
			}
		}

		if storeChanged && w.h.muts.AdvanceSelfSnapshotOnWrite {
			kk := KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}
			if snap, ok := w.inst.snapshots[kk]; ok {
				for _, cev := range committedEvs {
					snap.applySelfWrite(cev)
				}
			}
		}
		if storeChanged && w.h.muts.SerializeControllers {
			// Propagate committed controller writes to other controllers' snapshots without advancing
			// eventIdx or the writer's own snapshot, isolating (a) real cross-controller CAS removal
			// while preserving (b) self-conflicts, (c) env-driven snapshot lag, and (e) perturbations.
			kk := KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}
			for _, sp := range w.h.specs {
				other := w.h.instances[sp.Name]
				if other == nil || other.crashed || other == w.inst {
					continue
				}
				if snap, ok := other.snapshots[kk]; ok {
					for _, cev := range committedEvs {
						snap.applySelfWrite(cev)
					}
				}
			}
		}

		var conflict ConflictClass
		if rawErr != nil {
			conflict = ClassifyRejectedWrite(w.h.ledger, RejectedWriteInput{
				WriterController: w.inst.spec.Name,
				Object:           obj,
				ExpectedRev:      expectedRev,
				ObservedRev:      observedRev,
				CreateOnly:       createOnly,
				RejectStoreRev:   revAfter,
				HasBodyCheck:     true,
				BodyExists:       existsAfter,
				CurrentBodyRev:   curBodyRev,
				Err:              rawErr,
				Injected:         injected,
				NonBodyTxnFail:   nonBodyTxnFail,
			})
			if conflict == ConflictRealCAS {
				w.h.hasRealCASConflict = true
			}
		} else {
			if w.h.inRecovery {
				w.h.recoverySuccessWrites++
			}
			// ADR 0074 D2 & D6: count only successful Delete and create-Apply on previously absent objects;
			// skip ReconcilePlacement spec/placement updates.
			if w.inst.spec.Role != RolePlacement {
				switch op {
				case "delete":
					cnt := w.h.observedBounds[obj]
					cnt.Deletes++
					w.h.observedBounds[obj] = cnt
				case "apply", "applyExact":
					if !existedBefore && created {
						cnt := w.h.observedBounds[obj]
						cnt.Creates++
						w.h.observedBounds[obj] = cnt
					}
				}
			}
		}

		if rawErr == nil && storeChanged && w.h.refTrace != nil {
			var bLeaves, aLeaves map[string]string
			if beforeDoc != nil {
				bLeaves = FlattenRecordLeaves(*beforeDoc)
			}
			if afterDoc != nil {
				aLeaves = FlattenRecordLeaves(*afterDoc)
			}
			w.h.refTrace.Writes = append(w.h.refTrace.Writes, RefWriteRecord{
				Controller:   w.inst.spec.Name,
				ReconcileSeq: w.reconcileSeq,
				Op:           op,
				Object:       obj,
				BeforeExists: existedBefore,
				AfterExists:  existsAfter,
				BeforeLeaves: bLeaves,
				AfterLeaves:  aLeaves,
			})
		}

		obs := WriteObservation{
			Controller:              w.inst.spec.Name,
			Role:                    w.inst.spec.Role,
			Incarnation:             w.inst.incarnation,
			ReconcileKey:            w.reconcileKey,
			ReconcileSeq:            w.reconcileSeq,
			Op:                      op,
			Object:                  obj,
			IsSpecWrite:             isSpec,
			IsStatusWrite:           !isSpec,
			InRecovery:              w.h.inRecovery,
			NowMs:                   w.h.q.NowMs(),
			RevBefore:               revBefore,
			RevAfter:                revAfter,
			ExpectedRev:             expectedRev,
			ObservedRev:             observedRev,
			CreateOnly:              createOnly,
			ExistedBefore:           existedBefore,
			Created:                 created,
			StoreChanged:            storeChanged,
			BeforeDoc:               beforeDoc,
			AfterDoc:                afterDoc,
			BeforeStore:             beforeStore,
			AfterStore:              afterStore,
			Inputs:                  inputsSnap,
			InitialInputs:           initialCopy,
			IsRetry:                 isRetry,
			RetryAfterConflict:      retryCause,
			RetryUsedFreshNonTarget: retryFreshNonTarget,
			Err:                     rawErr,
			Injected:                injected,
			Conflict:                conflict,
		}
		if w.h.cfg.RetainWriteObservations {
			w.h.writes = append(w.h.writes, obs)
		}
		if w.h.cfg.OnWrite != nil {
			w.h.cfg.OnWrite(w.h, obs)
		}

		outcome := writeOutcomeToken(rawErr, conflict, storeChanged, created)
		w.h.q.Record(eventKind, w.inst.spec.Name, target, outcome)
		w.h.sig.Record(UntimedEvent{
			Controller: w.inst.spec.Name,
			EventKind:  eventKind,
			Target:     target,
			Outcome:    outcome,
		})

		if rawErr == nil && storeChanged && w.maybeTriggerIntermediatePlan(op, obj, existedBefore, beforeDoc, existsAfter, afterDoc) {
			retErr = errInstanceCrashed
			return
		}

		retErr = rawErr
		willRetry := false
		if rawErr != nil {
			disp := controller.ClassifyWriteError(rawErr)
			if disp == controller.DispositionRetryCAS || disp == controller.DispositionReReadOnIndeterminate {
				if w.h.muts.ZeroImmediateRetries {
					// ScopedClient defaults MaxImmediateRetries <= 0 to 5 (roc.go:521-524);
					// mask the inner error string so ClassifyWriteError stops immediately while
					// ShouldRequeueError still requeues via ErrConflictBudgetExhausted.
					retErr = fmt.Errorf("%w: immediate retry suppressed (%s)", controller.ErrConflictBudgetExhausted, rawErr.Error())
				} else if writeAttempt < w.maxRetries && ctx.Err() == nil {
					willRetry = true
				}
			}
		}
		if w.inst.spec.Role == RolePlacement && isRetry && (op == "apply" || op == "prune" || op == "applyExact") {
			if rawErr == nil {
				if hadReReadNodes {
					w.initialInputs.Nodes = cloneNodesInput(inputsSnap.Nodes)
				}
				if existsAfter && afterDoc != nil {
					w.initialInputs.Objects[obj] = RecordedObjectInput{
						Object:         obj,
						Exists:         true,
						Doc:            cloneLKALRecord(*afterDoc),
						ReadRev:        revAfter,
						StoreRevAtRead: revAfter,
						FromSnapshot:   false,
					}
				} else if hadReReadTarget {
					if rec, ok := inputsSnap.Objects[obj]; ok {
						rec.Doc = cloneLKALRecord(rec.Doc)
						w.initialInputs.Objects[obj] = rec
					}
				}
			} else if !willRetry && hadReReadNodes {
				w.initialInputs.Nodes = cloneNodesInput(inputsSnap.Nodes)
			}
		}
		if willRetry {
			w.enterReRead(obj, op, conflict, writeAttempt+1)
		}
	}); perr != nil {
		return perr
	}
	return retErr
}

func (w *ctrlBackendWrapper) maybeTriggerIntermediatePlan(
	op string,
	obj keyspace.Object,
	beforeExists bool,
	beforeDoc *lkal.Record,
	afterExists bool,
	afterDoc *lkal.Record,
) bool {
	pr := w.h.planRT
	if pr == nil || pr.plan.Family != PerturbationIntermediate || pr.state != planArmed {
		return false
	}
	if w.h.inRecovery || w.h.muts.SuppressPerturbations {
		return false
	}
	if pr.plan.Controller != w.inst.spec.Name || pr.plan.Op != op || pr.plan.Object != obj {
		return false
	}
	if !pr.plan.Trigger.Matches(beforeExists, beforeDoc, afterExists, afterDoc) {
		return false
	}
	pr.state = planDone
	pr.outcome.Triggered = true
	pr.outcome.TriggeredAtMs = w.h.q.NowMs()
	w.h.q.Record("perturb-intermediate-crash", w.inst.spec.Name, pr.plan.Name)
	ctrlName := w.inst.spec.Name
	w.h.crashInstance(w.inst)
	w.h.schedulePerturbationRestart(ctrlName)
	return true
}

func (w *ctrlBackendWrapper) maybeMutateApplyDecl(obj keyspace.Object, decl lkal.Record) lkal.Record {
	if obj.Group != work.GroupWork || obj.Kind != work.KindUnit {
		return decl
	}
	if w.inst.spec.Role == RoleWorkload {
		if w.h.muts.FlipFlopSpecWrite && w.h.inRecovery {
			n := w.h.flipCount[obj]
			w.h.flipCount[obj] = n + 1
			suffix := "-flip-a"
			if n%2 == 1 {
				suffix = "-flip-b"
			}
			return rewriteDeclImage(decl, func(img string) string { return img + suffix })
		}
		if w.h.muts.WorsenSpecRankInRecovery && w.h.inRecovery && !w.h.worsenRankDone {
			w.h.worsenRankDone = true
			return rewriteDeclImage(decl, func(string) string { return "sabotage:wrong" })
		}
	}
	if w.inst.spec.Role == RolePlacement && w.h.muts.WorsenSpecRankInRecovery && w.h.inRecovery && !w.h.worsenRankDone {
		w.h.worsenRankDone = true
		return rewriteDeclPlacementNode(decl, "sabotage-node")
	}
	return decl
}

func rewriteDeclPlacementNode(decl lkal.Record, nodeName string) lkal.Record {
	cp := cloneLKALRecord(decl)
	for i := range cp.Fields {
		if cp.Fields[i].Key != "spec" {
			continue
		}
		specRec, ok := cp.Fields[i].Value.(lkal.Record)
		if !ok {
			continue
		}
		for j := range specRec.Fields {
			if specRec.Fields[j].Key != "placement" {
				continue
			}
			pRec, ok := specRec.Fields[j].Value.(lkal.Record)
			if !ok {
				continue
			}
			for k := range pRec.Fields {
				if pRec.Fields[k].Key == "node" {
					pRec.Fields[k].Value = lkal.String(nodeName)
				}
			}
			specRec.Fields[j].Value = pRec
		}
		cp.Fields[i].Value = specRec
	}
	return cp
}

func rewriteDeclImage(decl lkal.Record, fn func(string) string) lkal.Record {
	cp := cloneLKALRecord(decl)
	for i := range cp.Fields {
		if cp.Fields[i].Key != "spec" {
			continue
		}
		specRec, ok := cp.Fields[i].Value.(lkal.Record)
		if !ok {
			continue
		}
		for j := range specRec.Fields {
			if specRec.Fields[j].Key != "containers" {
				continue
			}
			containersRec, ok := specRec.Fields[j].Value.(lkal.Record)
			if !ok {
				continue
			}
			for ci := range containersRec.Fields {
				cRec, ok := containersRec.Fields[ci].Value.(lkal.Record)
				if !ok {
					continue
				}
				for k := range cRec.Fields {
					if cRec.Fields[k].Key == "image" {
						if s, ok := cRec.Fields[k].Value.(lkal.String); ok {
							cRec.Fields[k].Value = lkal.String(fn(string(s)))
						}
					}
				}
				containersRec.Fields[ci].Value = cRec
			}
			specRec.Fields[j].Value = containersRec
		}
		cp.Fields[i].Value = specRec
	}
	return cp
}

func (w *ctrlBackendWrapper) recordReadEvent(eventKind, target, readClass, outcome string) {
	w.h.q.Record(eventKind, w.inst.spec.Name, target, readClass, outcome)
	w.h.sig.Record(UntimedEvent{
		Controller: w.inst.spec.Name,
		EventKind:  eventKind,
		Target:     target,
		ReadClass:  readClass,
		Outcome:    outcome,
	})
}

func readBoolOutcome(present bool) string {
	if present {
		return "ok"
	}
	return "absent"
}

func writeOutcomeToken(err error, conflict ConflictClass, changed, created bool) string {
	if err == nil {
		if created {
			return "ok:created"
		}
		if changed {
			return "ok:changed"
		}
		return "ok:noop"
	}
	if conflict != ConflictNone {
		return "conflict:" + conflict.String()
	}
	switch {
	case controller.ClassifyWriteError(err) == controller.DispositionReReadOnIndeterminate:
		return "err:k502"
	case errors.Is(err, resource.ErrNotFound), errors.Is(err, wire.ErrNotFound):
		return "err:not_found"
	case errors.Is(err, ownership.ErrOwnershipConflict):
		return "err:k201"
	case errors.Is(err, errInstanceCrashed):
		return "err:crashed"
	default:
		return "err:fail_closed"
	}
}

func extractPatchExpectedRev(ops []patch.Op) int64 {
	for _, op := range ops {
		if op.Kind == patch.OpTest && op.Path == resource.RevisionPath {
			if n, ok := op.Value.(lkal.Int); ok {
				return int64(n)
			}
		}
	}
	return 0
}

func cloneRecordSlice(items []lkal.Record) []lkal.Record {
	if len(items) == 0 {
		return nil
	}
	out := make([]lkal.Record, len(items))
	for i, doc := range items {
		out[i] = cloneLKALRecord(doc)
	}
	return out
}

func stripMetaRevision(rec lkal.Record) lkal.Record {
	cp := cloneLKALRecord(rec)
	for i := range cp.Fields {
		if cp.Fields[i].Key != "meta" {
			continue
		}
		meta, ok := cp.Fields[i].Value.(lkal.Record)
		if !ok {
			continue
		}
		filtered := make([]lkal.Field, 0, len(meta.Fields))
		for _, f := range meta.Fields {
			if f.Key == "revision" {
				continue
			}
			filtered = append(filtered, f)
		}
		meta.Fields = filtered
		cp.Fields[i].Value = meta
	}
	return cp
}

func objectContentsEqual(aExists bool, aDoc lkal.Record, bExists bool, bDoc lkal.Record) bool {
	if aExists != bExists {
		return false
	}
	if !aExists {
		return true
	}
	return lkal.Equal(stripMetaRevision(aDoc), stripMetaRevision(bDoc))
}

func nodeRecordsEqual(a, b []liveness.Record) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Node != b[i].Node || a[i].State != b[i].State || a[i].Evictable != b[i].Evictable || !slices.Equal(a[i].Topology, b[i].Topology) {
			return false
		}
	}
	return true
}

func cloneNodeHealthRecords(recs []nodehealth.Record) []nodehealth.Record {
	if len(recs) == 0 {
		return nil
	}
	out := make([]nodehealth.Record, len(recs))
	for i, r := range recs {
		cp := nodehealth.Record{Node: r.Node, ModRev: r.ModRev}
		if r.Cordon != nil {
			c := *r.Cordon
			cp.Cordon = &c
		}
		if len(r.Devices) > 0 {
			cp.Devices = maps.Clone(r.Devices)
		}
		if len(r.Links) > 0 {
			cp.Links = maps.Clone(r.Links)
		}
		out[i] = cp
	}
	return out
}

func nodeHealthCordonEqual(a, b []nodehealth.Record) bool {
	ac := make(map[string]bool, len(a))
	for _, r := range a {
		if r.Cordon != nil {
			ac[r.Node] = true
		}
	}
	bc := make(map[string]bool, len(b))
	for _, r := range b {
		if r.Cordon != nil {
			bc[r.Node] = true
		}
	}
	return maps.Equal(ac, bc)
}
