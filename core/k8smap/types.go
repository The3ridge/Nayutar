package k8smap

import (
	"errors"
	"fmt"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/work"
)

// Mode controls how FromKRM handles KRM fields outside the lossless Nayutar subset.
type Mode uint8

const (
	// ModeStrict rejects unsupported KRM metadata, spec, and status fields fail-closed.
	ModeStrict Mode = iota
	// ModeOracleProject strips unmapped KRM server/admission fields and records their paths in DroppedFields.
	ModeOracleProject
)

// String returns the canonical mode name.
func (m Mode) String() string {
	switch m {
	case ModeStrict:
		return "strict"
	case ModeOracleProject:
		return "oracleProject"
	default:
		return fmt.Sprintf("unknown(%d)", m)
	}
}

// ErrorKind classifies conversion failures.
type ErrorKind uint8

const (
	// ErrMalformed indicates duplicate keys, wrong types, missing required fields, or invalid syntax/ranges.
	ErrMalformed ErrorKind = iota + 1
	// ErrUnsupportedKind indicates an apiVersion/kind or meta/group+kind outside the 5 supported kinds.
	ErrUnsupportedKind
	// ErrUnsupportedFeature indicates a KRM or Nayutar feature outside the bidirectional subset.
	ErrUnsupportedFeature
	// ErrTenantBoundary indicates a missing/invalid tenant/namespace, meta/namespace leak, or cross-tenant reference.
	ErrTenantBoundary
	// ErrRefTarget indicates an unsupported reference target kind or exceeding the 32-target bound.
	ErrRefTarget
)

// String returns the canonical camelCase name of k.
func (k ErrorKind) String() string {
	switch k {
	case ErrMalformed:
		return "malformed"
	case ErrUnsupportedKind:
		return "unsupportedKind"
	case ErrUnsupportedFeature:
		return "unsupportedFeature"
	case ErrTenantBoundary:
		return "tenantBoundary"
	case ErrRefTarget:
		return "refTarget"
	default:
		return fmt.Sprintf("unknown(%d)", k)
	}
}

var (
	// ErrSentinelMalformed is unwrapped for ErrMalformed failures.
	ErrSentinelMalformed = errors.New("k8smap: malformed")
	// ErrSentinelUnsupportedKind is unwrapped for ErrUnsupportedKind failures.
	ErrSentinelUnsupportedKind = errors.New("k8smap: unsupportedKind")
	// ErrSentinelUnsupportedFeature is unwrapped for ErrUnsupportedFeature failures.
	ErrSentinelUnsupportedFeature = errors.New("k8smap: unsupportedFeature")
	// ErrSentinelTenantBoundary is unwrapped for ErrTenantBoundary failures.
	ErrSentinelTenantBoundary = errors.New("k8smap: tenantBoundary")
	// ErrSentinelRefTarget is unwrapped for ErrRefTarget failures.
	ErrSentinelRefTarget = errors.New("k8smap: refTarget")
)

func (k ErrorKind) sentinel() error {
	switch k {
	case ErrMalformed:
		return ErrSentinelMalformed
	case ErrUnsupportedKind:
		return ErrSentinelUnsupportedKind
	case ErrUnsupportedFeature:
		return ErrSentinelUnsupportedFeature
	case ErrTenantBoundary:
		return ErrSentinelTenantBoundary
	case ErrRefTarget:
		return ErrSentinelRefTarget
	default:
		return nil
	}
}

// Error describes a k8smap conversion failure with its error class, path, and detail.
type Error struct {
	Kind   ErrorKind
	Path   string
	Detail string
}

// Error formats the error with its kind, path, and detail.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	msg := "k8smap: " + e.Kind.String()
	if e.Path != "" {
		msg += ": " + e.Path
	}
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

// Unwrap returns the sentinel error matching e.Kind.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Kind.sentinel()
}

// ResourceKind identifies one of the five supported resource kinds.
type ResourceKind uint8

const (
	KindWorkload ResourceKind = iota + 1
	KindUnit
	KindSecret
	KindConfigMap
	KindNetworkPolicy
)

// DefaultDenyPolicyName is the reserved name of the explicit baseline NetworkPolicy
// emitted alongside allow policies by ToKRM for net.nayutar/networkpolicy.
const DefaultDenyPolicyName = "default-deny-all"

// Canonical fixed KRM values emitted by ToKRM and Kubernetes v1.37 grammar limits
// outside Nayutar's LKAL schemas.
const (
	workloadSelectorLabelKey = "nayutar.io/workload"
	namespaceMetadataLabel   = "kubernetes.io/metadata.name"

	// Kubernetes v1.37 label value length limit (k8s.io/apimachinery/pkg/api/validate/content/kube.go LabelValueMaxLength).
	krmLabelValueMaxLength = 63

	// Kubernetes v1.37 TCP/UDP port range (k8s.io/apimachinery/pkg/util/validation.IsValidPortNum).
	krmMinPort int64 = 1
	krmMaxPort int64 = 65535

	// Maximum Pod terminationGracePeriodSeconds representable in Nayutar stopGraceMs (3600000ms).
	krmMaxTerminationGraceSeconds int64 = 3600
)

// krmDefaults records the Kubernetes v1.37 API defaulting equivalences treated as
// lossless by FromKRM and materialized explicitly into the converted Nayutar document.
const (
	// Kubernetes v1.37 core/v1 PodSpec.RestartPolicy defaults to "Always" -> Nayutar .always.
	krmDefaultRestartPolicy = "Always"
	krmDefaultRestartEnum   = "always"

	// Kubernetes v1.37 core/v1 PodSpec.TerminationGracePeriodSeconds defaults to 30s -> Nayutar 30000ms.
	krmDefaultTerminationGracePeriodSeconds int64 = 30
	krmDefaultStopGraceMs                   int64 = krmDefaultTerminationGracePeriodSeconds * 1000

	// Kubernetes v1.37 networking/v1 NetworkPolicyPort.Protocol defaults to "TCP" -> Nayutar .tcp.
	krmDefaultNetpolPortProtocol = netpol.RuleProtoTCP

	// Kubernetes v1.37 core/v1 EnvVar.Value defaults to "" when both value and valueFrom are omitted.
	krmDefaultEnvVarValue = ""

	// Kubernetes v1.37 omitted PodSpec.RuntimeClassName maps to Nayutar's default runtimeClass "runc".
	krmDefaultRuntimeClass = work.DefaultRuntimeClass
)

func kindGroup(k ResourceKind) (string, bool) {
	switch k {
	case KindWorkload, KindUnit:
		return "work.nayutar", true
	case KindNetworkPolicy:
		return "net.nayutar", true
	default:
		return "", false
	}
}

func kindName(k ResourceKind) string {
	switch k {
	case KindWorkload:
		return "workload"
	case KindUnit:
		return "unit"
	case KindSecret:
		return "secret"
	case KindConfigMap:
		return "configmap"
	case KindNetworkPolicy:
		return "networkpolicy"
	default:
		return ""
	}
}

func kindKrmIdentity(k ResourceKind) (apiVersion, kind string) {
	switch k {
	case KindWorkload:
		return "apps/v1", "ReplicaSet"
	case KindUnit:
		return "v1", "Pod"
	case KindSecret:
		return "v1", "Secret"
	case KindConfigMap:
		return "v1", "ConfigMap"
	case KindNetworkPolicy:
		return "networking.k8s.io/v1", "NetworkPolicy"
	default:
		return "", ""
	}
}

func lookupKrmKind(apiVersion, kind string) (ResourceKind, bool) {
	switch {
	case apiVersion == "apps/v1" && kind == "ReplicaSet":
		return KindWorkload, true
	case apiVersion == "v1" && kind == "Pod":
		return KindUnit, true
	case apiVersion == "v1" && kind == "Secret":
		return KindSecret, true
	case apiVersion == "v1" && kind == "ConfigMap":
		return KindConfigMap, true
	case apiVersion == "networking.k8s.io/v1" && kind == "NetworkPolicy":
		return KindNetworkPolicy, true
	default:
		return 0, false
	}
}

func lookupEnvelopeKind(group string, hasGroup bool, kind string) (ResourceKind, bool) {
	if !hasGroup {
		switch kind {
		case "secret":
			return KindSecret, true
		case "configmap":
			return KindConfigMap, true
		default:
			return 0, false
		}
	}
	switch {
	case group == "work.nayutar" && kind == "workload":
		return KindWorkload, true
	case group == "work.nayutar" && kind == "unit":
		return KindUnit, true
	case group == "net.nayutar" && kind == "networkpolicy":
		return KindNetworkPolicy, true
	default:
		return 0, false
	}
}

// ToKRMResult holds the primary KRM object and, for networkpolicy, the explicit
// baseline default-deny-all NetworkPolicy that aligns Kubernetes default-allow
// with Nayutar default-deny semantics.
type ToKRMResult struct {
	Primary  KrmObject
	Baseline *KrmObject
}

// FromKRMResult holds the external tenant identifier, the converted Nayutar LKAL
// envelope, and the sorted list of KRM field paths stripped in ModeOracleProject.
type FromKRMResult struct {
	Tenant        string
	Doc           lkal.Record
	DroppedFields []string
}

// DefaultDenyAllPolicy returns the explicit baseline KRM NetworkPolicy for tenant.
func DefaultDenyAllPolicy(tenant string) (KrmObject, error) {
	if !isValidTenantName(tenant) {
		return KrmObject{}, &Error{Kind: ErrTenantBoundary, Path: "tenant", Detail: "invalid tenant label"}
	}
	return defaultDenyAllObject(tenant), nil
}

func defaultDenyAllObject(tenant string) KrmObject {
	return KrmObject{
		Fields: []KrmField{
			{Key: "apiVersion", Value: KrmString("networking.k8s.io/v1")},
			{Key: "kind", Value: KrmString("NetworkPolicy")},
			{Key: "metadata", Value: KrmObject{
				Fields: []KrmField{
					{Key: "name", Value: KrmString(DefaultDenyPolicyName)},
					{Key: "namespace", Value: KrmString(tenant)},
				},
			}},
			{Key: "spec", Value: KrmObject{
				Fields: []KrmField{
					{Key: "podSelector", Value: KrmObject{}},
					{Key: "policyTypes", Value: KrmArray{KrmString("Ingress"), KrmString("Egress")}},
				},
			}},
		},
	}
}

// Internal typed IR matching spec/Nayutar/K8sMap.lean 1-to-1.

type kvPair struct {
	key string
	val string
}

type condIR struct {
	condType string
	state    string
	reason   string
	since    string
	hasSince bool
}

type metaIR struct {
	kind       ResourceKind
	name       string
	labels     []kvPair
	uid        string
	hasUID     bool
	generation int64
	hasGen     bool
	revision   int64
	hasRev     bool
}

type mountIR struct {
	key         string
	source      string
	destination string
	readOnly    bool
}

type refTargetKind uint8

const (
	refTargetSecret refTargetKind = iota + 1
	refTargetConfigMap
)

func (k refTargetKind) qkind() string {
	if k == refTargetSecret {
		return "secret"
	}
	return "configmap"
}

type refIR struct {
	key        string
	targetKind refTargetKind
	targetName string
	dataKey    string
	hasDataKey bool
}

type containerSpecIR struct {
	name          string
	image         string
	command       []string
	args          []string
	env           []kvPair
	mounts        []mountIR
	workingDir    string
	hasWorkingDir bool
}

type unitTemplateIR struct {
	containers   []containerSpecIR
	runtimeClass string
	restart      string
	stopGraceMs  int64
}

type placementIR struct {
	node  string
	epoch int64
}

type workloadSpecIR struct {
	replicas int64
	template unitTemplateIR
	refs     []refIR
}

type workloadStatusIR struct {
	observedGen  int64
	hasObsGen    bool
	conditions   []condIR
	currentUnits int64
	hasCurrent   bool
	readyUnits   int64
	hasReady     bool
}

type unitSpecIR struct {
	owner     string
	hasOwner  bool
	template  unitTemplateIR
	refs      []refIR
	placement *placementIR
}

type containerStatusIR struct {
	name         string
	state        string
	lastExitCode int64
	hasLastExit  bool
}

type unitStatusIR struct {
	observedGen  int64
	hasObsGen    bool
	conditions   []condIR
	phase        string
	hasPhase     bool
	restartCount int64
	hasRestart   bool
	lastExitCode int64
	hasLastExit  bool
	containers   []containerStatusIR
}

type portRangeIR struct {
	min int64
	max int64
}

type netpolRuleIR struct {
	key        string
	direction  netpol.Direction
	isCIDR     bool
	peerTenant string
	peerCIDR   string
	protocol   netpol.RuleProto
	ports      *portRangeIR
}

type netpolSpecIR struct {
	intraTenant netpol.IntraTenantMode
	rules       []netpolRuleIR
}

type envelopeIR struct {
	meta           metaIR
	workloadSpec   *workloadSpecIR
	workloadStatus *workloadStatusIR
	unitSpec       *unitSpecIR
	unitStatus     *unitStatusIR
	dataMap        []kvPair
	netpolSpec     *netpolSpecIR
}
