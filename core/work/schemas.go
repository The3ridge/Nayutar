// Package work defines the minimal workload, unit, secret, and configmap resource
// kind schemas, typed LKAL record codecs, ownership scopes, and pure bridges to
// core/node and core/liveness.
package work

import (
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"slices"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	// GroupCore is the built-in core API group (omitted in envelope meta/group).
	GroupCore = keyspace.CoreGroup
	// GroupWork is the API group for workload and unit resources.
	GroupWork = "work.nayutar"

	KindWorkload  = "workload"
	KindUnit      = "unit"
	KindSecret    = "secret"
	KindConfigMap = "configmap"

	QualifiedWorkload  = "workload.work.nayutar"
	QualifiedUnit      = "unit.work.nayutar"
	QualifiedSecret    = "secret"
	QualifiedConfigMap = "configmap"

	ConditionReady       = "Ready"
	ConditionProgressing = "Progressing"
	ConditionDegraded    = "Degraded"
	ConditionScheduled   = "Scheduled"
	ConditionEvicted     = "Evicted"

	// DefaultRuntimeClass is the schema default for spec/runtimeClass.
	DefaultRuntimeClass = node.DefaultRuntimeClass
	// MaxContainers is the maximum number of peer containers allowed in a unit.
	MaxContainers = node.MaxContainers
)

// Phase represents the status/phase enum of a work.nayutar/unit object.
type Phase string

const (
	PhasePending   Phase = "pending"
	PhaseRunning   Phase = "running"
	PhaseSucceeded Phase = "succeeded"
	PhaseFailed    Phase = "failed"
	PhaseStopped   Phase = "stopped"
)

// Valid reports whether p is one of the five defined unit phases.
func (p Phase) Valid() bool {
	switch p {
	case PhasePending, PhaseRunning, PhaseSucceeded, PhaseFailed, PhaseStopped:
		return true
	default:
		return false
	}
}

// ContainerState represents the status/containers/<name>/state enum of a work.nayutar/unit object.
type ContainerState string

const (
	ContainerStatePending ContainerState = "pending"
	ContainerStateRunning ContainerState = "running"
	ContainerStateExited  ContainerState = "exited"
)

// Valid reports whether s is one of the three defined container states.
func (s ContainerState) Valid() bool {
	switch s {
	case ContainerStatePending, ContainerStateRunning, ContainerStateExited:
		return true
	default:
		return false
	}
}

//go:embed workload.schema.lkal
var workloadSchemaBytes []byte

//go:embed unit.schema.lkal
var unitSchemaBytes []byte

//go:embed secret.schema.lkal
var secretSchemaBytes []byte

//go:embed configmap.schema.lkal
var configmapSchemaBytes []byte

var (
	compiledWorkloadSchema     *resource.KindSchema
	compiledUnitSchema         *resource.KindSchema
	compiledSecretSchema       *resource.KindSchema
	compiledConfigMapSchema    *resource.KindSchema
	compiledUnitTemplateSchema *schema.Schema

	workloadUnitScope  ownership.Scope
	placementUnitScope ownership.Scope
)

func init() {
	var err error
	compiledWorkloadSchema, err = resource.CompileKindSchema("workload.schema.lkal", workloadSchemaBytes)
	if err != nil {
		panic("work: embedded workload.schema.lkal failed to compile: " + err.Error())
	}
	compiledWorkloadSchema, err = compiledWorkloadSchema.WithSpecValidator(ValidateWorkloadSpec)
	if err != nil {
		panic("work: failed to bind workload spec validator: " + err.Error())
	}
	compiledUnitSchema, err = resource.CompileKindSchema("unit.schema.lkal", unitSchemaBytes)
	if err != nil {
		panic("work: embedded unit.schema.lkal failed to compile: " + err.Error())
	}
	compiledUnitSchema, err = compiledUnitSchema.WithSpecValidator(ValidateUnitSpec)
	if err != nil {
		panic("work: failed to bind unit spec validator: " + err.Error())
	}
	compiledUnitSchema, err = compiledUnitSchema.WithSpecTransitionValidator(ValidateUnitSpecTransition)
	if err != nil {
		panic("work: failed to bind unit spec transition validator: " + err.Error())
	}
	compiledSecretSchema, err = resource.CompileKindSchema("secret.schema.lkal", secretSchemaBytes)
	if err != nil {
		panic("work: embedded secret.schema.lkal failed to compile: " + err.Error())
	}
	compiledSecretSchema, err = compiledSecretSchema.WithSpecValidator(ValidateSecretSpec)
	if err != nil {
		panic("work: failed to bind secret spec validator: " + err.Error())
	}
	compiledConfigMapSchema, err = resource.CompileKindSchema("configmap.schema.lkal", configmapSchemaBytes)
	if err != nil {
		panic("work: embedded configmap.schema.lkal failed to compile: " + err.Error())
	}
	compiledConfigMapSchema, err = compiledConfigMapSchema.WithSpecValidator(ValidateConfigMapSpec)
	if err != nil {
		panic("work: failed to bind configmap spec validator: " + err.Error())
	}
	compiledUnitTemplateSchema, err = compileUnitTemplateSubschema("workload.schema.lkal", workloadSchemaBytes)
	if err != nil {
		panic("work: embedded unit-template subschema failed to compile: " + err.Error())
	}

	mustExact := func(seg string) ownership.Rule {
		r, rerr := ownership.NewExactRule(ownership.Path{"spec", seg}, ownership.PermRegular)
		if rerr != nil {
			panic("work: build spec/" + seg + " rule: " + rerr.Error())
		}
		return r
	}
	mustSubtree := func(seg string) ownership.Rule {
		r, rerr := ownership.NewSubtreeRule(ownership.Path{"spec", seg}, ownership.PermRegular)
		if rerr != nil {
			panic("work: build spec/" + seg + " rule: " + rerr.Error())
		}
		return r
	}

	workloadUnitScope = ownership.MustNewScope(
		mustExact("owner"),
		mustSubtree("containers"),
		mustExact("runtimeClass"),
		mustExact("restart"),
		mustExact("stopGraceMs"),
		mustExact("backoffBaseMs"),
		mustExact("backoffMaxMs"),
		mustExact("backoffResetMs"),
		mustSubtree("devices"),
		mustSubtree("deviceTopology"),
		mustSubtree("refs"),
		mustExact("ownerUid"),
	)
	placementUnitScope = ownership.MustNewScope(mustSubtree("placement"))
}

func compileUnitTemplateSubschema(name string, workloadSrc []byte) (*schema.Schema, error) {
	f, err := lkal.Parse(name, workloadSrc)
	if err != nil {
		return nil, err
	}
	if _, err := schema.CompileFile(f); err != nil {
		return nil, err
	}
	schemaVerVal, err := f.Get("lkal-schema")
	if err != nil {
		return nil, err
	}
	schemaVer, ok := schemaVerVal.(lkal.String)
	if !ok {
		return nil, errors.New("workload schema missing lkal-schema string")
	}
	defRec, ok := recordField(f.Data(), "def")
	if !ok {
		return nil, errors.New("workload schema missing def block")
	}
	tmplDef, ok := recordField(defRec, "unit-template")
	if !ok {
		return nil, errors.New("workload schema missing def/unit-template")
	}
	jf, err := lkal.FromJSON([]byte(`{"$lkal":"0.1"}`))
	if err != nil {
		return nil, err
	}
	if err := jf.Set("lkal-schema", schemaVer); err != nil {
		return nil, err
	}
	if err := jf.Set("def", defRec); err != nil {
		return nil, err
	}
	rootFields := make([]lkal.Field, 0, len(tmplDef.Fields))
	for _, fld := range tmplDef.Fields {
		if fld.Key == "type" {
			continue
		}
		rootFields = append(rootFields, fld)
	}
	if err := jf.Set("root", lkal.Record{Fields: rootFields}); err != nil {
		return nil, err
	}
	return schema.Compile("unit-template.schema.lkal", jf.Format())
}

// WorkloadSchema returns the compiled resource.KindSchema for work.nayutar/workload.
func WorkloadSchema() *resource.KindSchema {
	return compiledWorkloadSchema
}

// UnitSchema returns the compiled resource.KindSchema for work.nayutar/unit.
func UnitSchema() *resource.KindSchema {
	return compiledUnitSchema
}

// SecretSchema returns the compiled resource.KindSchema for core/secret.
func SecretSchema() *resource.KindSchema {
	return compiledSecretSchema
}

// ConfigMapSchema returns the compiled resource.KindSchema for core/configmap.
func ConfigMapSchema() *resource.KindSchema {
	return compiledConfigMapSchema
}

// UnitTemplateSchema returns the compiled LKAL v0.3 subschema for def "unit-template".
func UnitTemplateSchema() *schema.Schema {
	return compiledUnitTemplateSchema
}

// WorkloadSchemaBytes returns a defensive copy of the embedded workload.schema.lkal source.
func WorkloadSchemaBytes() []byte {
	return slices.Clone(workloadSchemaBytes)
}

// UnitSchemaBytes returns a defensive copy of the embedded unit.schema.lkal source.
func UnitSchemaBytes() []byte {
	return slices.Clone(unitSchemaBytes)
}

// RegisterSchemas inserts workload, unit, secret, and configmap KindSchemas into dst.
func RegisterSchemas(dst resource.Schemas) {
	if dst == nil {
		return
	}
	dst[QualifiedWorkload] = compiledWorkloadSchema
	dst[QualifiedUnit] = compiledUnitSchema
	dst[QualifiedSecret] = compiledSecretSchema
	dst[QualifiedConfigMap] = compiledConfigMapSchema
}

// Schemas returns a new resource.Schemas map containing workload, unit, secret, and configmap.
func Schemas() resource.Schemas {
	out := make(resource.Schemas, 4)
	RegisterSchemas(out)
	return out
}

// WorkloadUnitScope returns the leaf-path ownership scope for the workload controller
// on work.nayutar/unit objects.
func WorkloadUnitScope() ownership.Scope {
	return workloadUnitScope
}

// PlacementUnitScope returns the leaf-path ownership scope for the unit-placement
// controller on work.nayutar/unit objects (spec/placement/**).
func PlacementUnitScope() ownership.Scope {
	return placementUnitScope
}

// Mount aliases node.Mount for container mount declarations.
type Mount = node.Mount

// Condition mirrors an envelope status/condition entry.
type Condition struct {
	State  string // "true", "false", or "unknown"
	Reason string
	Since  string
}

// EnvRef is the typed representation of def "env-ref".
type EnvRef struct {
	Ref      string
	Key      string
	Optional *bool
}

// ProjectedItem is the typed representation of def "projected-item".
type ProjectedItem struct {
	Ref  string
	Key  string
	Path string
	Mode string
	UID  *int64
	GID  *int64
}

// ProjectedMount is the typed representation of def "projected-mount".
type ProjectedMount struct {
	Destination string
	DefaultMode string
	UID         *int64
	GID         *int64
	Items       map[string]ProjectedItem
}

// ContainerPort is the typed representation of def "container-port".
type ContainerPort struct {
	ContainerPort int64
	Protocol      string
	HostPort      *int64
	HostIP        string
}

// ContainerSpec is the typed representation of def "container-spec".
type ContainerSpec struct {
	Order           int64
	Image           string
	Command         []string
	Args            []string
	Env             map[string]string
	EnvRefs         map[string]EnvRef
	Mounts          map[string]Mount
	ProjectedMounts map[string]ProjectedMount
	Ports           map[string]ContainerPort
	WorkingDir      string
}

// OrderedContainer pairs a container name with its ContainerSpec in ascending Order.
type OrderedContainer struct {
	Name string
	Spec ContainerSpec
}

// UnitTemplate is the typed representation of def "unit-template".
// Empty RuntimeClass/Restart, nil pointer fields, and empty Devices/DeviceTopology
// records allow schema default materialization and omit optional fields on encode.
type UnitTemplate struct {
	Containers     map[string]ContainerSpec
	RuntimeClass   string // "", or valid RFC 1123 label (schema default "runc")
	Restart        string // "", "never", "onFailure", or "always"
	StopGraceMs    *int64
	BackoffBaseMs  *int64
	BackoffMaxMs   *int64
	BackoffResetMs *int64
	Devices        lkal.Record
	DeviceTopology lkal.Record
}

// DeviceAllocation is the typed representation of def "device-allocation" in spec/placement/devices.
type DeviceAllocation struct {
	ForNode    string
	ForRequest lkal.Record
	IDs        []string
}

// Equal reports whether a and b hold the same node, request copy, and ordered ID list.
func (a DeviceAllocation) Equal(b DeviceAllocation) bool {
	return a.ForNode == b.ForNode && lkal.Equal(a.ForRequest, b.ForRequest) && slices.Equal(a.IDs, b.IDs)
}

// Placement is the typed representation of work.nayutar/unit spec/placement.
type Placement struct {
	Node        string
	Epoch       int64
	Devices     map[string]DeviceAllocation
	ForTopology lkal.Record
}

// Equal reports whether p and other describe the same placement and device allocations.
func (p Placement) Equal(other Placement) bool {
	if p.Node != other.Node || p.Epoch != other.Epoch || len(p.Devices) != len(other.Devices) {
		return false
	}
	if !lkal.Equal(p.ForTopology, other.ForTopology) {
		return false
	}
	for k, v := range p.Devices {
		ov, ok := other.Devices[k]
		if !ok || !v.Equal(ov) {
			return false
		}
	}
	return true
}

// WorkloadSpec is the typed representation of work.nayutar/workload spec.
type WorkloadSpec struct {
	Replicas int64
	Template UnitTemplate
	Refs     map[string]lkal.Ref
}

// WorkloadStatus is the typed representation of work.nayutar/workload status.
type WorkloadStatus struct {
	ObservedGeneration int64
	Conditions         map[string]Condition
	DesiredUnits       int64
	CurrentUnits       int64
	ReadyUnits         int64
}

// UnitSpec is the typed representation of work.nayutar/unit spec.
// Placement == nil represents the unplaced state (spec/placement absent, never {}).
type UnitSpec struct {
	Owner          lkal.Ref
	OwnerUID       string
	Containers     map[string]ContainerSpec
	RuntimeClass   string // "", or valid RFC 1123 label (schema default "runc")
	Restart        string // "", "never", "onFailure", or "always"
	StopGraceMs    *int64
	BackoffBaseMs  *int64
	BackoffMaxMs   *int64
	BackoffResetMs *int64
	Devices        lkal.Record
	DeviceTopology lkal.Record
	Refs           map[string]lkal.Ref
	Placement      *Placement
}

// UnitTemplate returns the unit-level template fields of s.
func (s UnitSpec) UnitTemplate() UnitTemplate {
	return UnitTemplate{
		Containers:     s.Containers,
		RuntimeClass:   s.RuntimeClass,
		Restart:        s.Restart,
		StopGraceMs:    s.StopGraceMs,
		BackoffBaseMs:  s.BackoffBaseMs,
		BackoffMaxMs:   s.BackoffMaxMs,
		BackoffResetMs: s.BackoffResetMs,
		Devices:        s.Devices,
		DeviceTopology: s.DeviceTopology,
	}
}

// UnitSpecFromTemplate builds a UnitSpec from owner, tmpl, refs, and optional placement.
func UnitSpecFromTemplate(owner lkal.Ref, tmpl UnitTemplate, refs map[string]lkal.Ref, placement *Placement) UnitSpec {
	return UnitSpec{
		Owner:          owner,
		Containers:     tmpl.Containers,
		RuntimeClass:   tmpl.RuntimeClass,
		Restart:        tmpl.Restart,
		StopGraceMs:    tmpl.StopGraceMs,
		BackoffBaseMs:  tmpl.BackoffBaseMs,
		BackoffMaxMs:   tmpl.BackoffMaxMs,
		BackoffResetMs: tmpl.BackoffResetMs,
		Devices:        tmpl.Devices,
		DeviceTopology: tmpl.DeviceTopology,
		Refs:           refs,
		Placement:      placement,
	}
}

// ContainerStatus is the typed representation of def "container-status" in unit status/containers.
type ContainerStatus struct {
	State        ContainerState
	LastExitCode *int64
}

// UnitStatus is the typed representation of work.nayutar/unit status.
type UnitStatus struct {
	ObservedGeneration int64
	Conditions         map[string]Condition
	Phase              Phase
	AssignedNode       string
	RestartCount       *int64
	LastExitCode       *int64
	Containers         map[string]ContainerStatus
}

// SecretSpec is the typed representation of core/secret spec.
type SecretSpec struct {
	Data       map[string]string
	BinaryData map[string]string
}

// ConfigMapSpec is the typed representation of core/configmap spec.
type ConfigMapSpec struct {
	Data       map[string]string
	BinaryData map[string]string
}

// OrderedContainers validates container count, names, and order uniqueness, returning
// entries sorted strictly ascending by ContainerSpec.Order.
func OrderedContainers(containers map[string]ContainerSpec) ([]OrderedContainer, error) {
	if len(containers) < 1 || len(containers) > MaxContainers {
		return nil, fmt.Errorf("work: containers count %d must be in 1..%d", len(containers), MaxContainers)
	}
	keys := sortedKeys(containers)
	seenOrders := make(map[int64]string, len(keys))
	out := make([]OrderedContainer, 0, len(keys))
	for _, name := range keys {
		if !isValidRFC1123Label(name) {
			return nil, fmt.Errorf("work: invalid container name %q", name)
		}
		c := containers[name]
		if prev, dup := seenOrders[c.Order]; dup {
			return nil, fmt.Errorf("work: container %q %w: order %d duplicates %q", name, orderedset.ErrDuplicateOrder, c.Order, prev)
		}
		seenOrders[c.Order] = name
		out = append(out, OrderedContainer{Name: name, Spec: c})
	}
	slices.SortFunc(out, func(a, b OrderedContainer) int {
		return cmp.Compare(a.Spec.Order, b.Spec.Order)
	})
	return out, nil
}

// EncodeContainerSpec encodes c as a deterministic def "container-spec" LKAL record,
// omitting empty maps/lists to avoid K102 nested empty records.
func EncodeContainerSpec(c ContainerSpec) (lkal.Record, error) {
	if c.Image == "" {
		return lkal.Record{}, errors.New("work: container image is required")
	}
	fields := []lkal.Field{
		{Key: orderedset.OrderField, Value: lkal.Int(c.Order)},
		{Key: "image", Value: lkal.String(c.Image)},
	}
	if len(c.Command) > 0 {
		fields = append(fields, lkal.Field{Key: "command", Value: encodeStringList(c.Command)})
	}
	if len(c.Args) > 0 {
		fields = append(fields, lkal.Field{Key: "args", Value: encodeStringList(c.Args)})
	}
	if len(c.Env) > 0 {
		fields = append(fields, lkal.Field{Key: "env", Value: encodeStringMap(c.Env)})
	}
	if len(c.EnvRefs) > 0 {
		erRec, err := encodeEnvRefs(c.EnvRefs)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "envRefs", Value: erRec})
	}
	if len(c.Mounts) > 0 {
		mountKeys := sortedKeys(c.Mounts)
		mountFields := make([]lkal.Field, 0, len(mountKeys))
		for _, k := range mountKeys {
			m := c.Mounts[k]
			if m.Source == "" || m.Destination == "" {
				return lkal.Record{}, fmt.Errorf("work: mounts.%s requires non-empty source and destination", k)
			}
			mf := []lkal.Field{
				{Key: "source", Value: lkal.String(m.Source)},
				{Key: "destination", Value: lkal.String(m.Destination)},
			}
			if m.Type != "" {
				mf = append(mf, lkal.Field{Key: "type", Value: lkal.String(m.Type)})
			}
			if len(m.Options) > 0 {
				mf = append(mf, lkal.Field{Key: "options", Value: encodeStringList(m.Options)})
			}
			mountFields = append(mountFields, lkal.Field{Key: k, Value: lkal.Record{Fields: mf}})
		}
		fields = append(fields, lkal.Field{Key: "mounts", Value: lkal.Record{Fields: mountFields}})
	}
	if len(c.ProjectedMounts) > 0 {
		pmRec, err := encodeProjectedMounts(c.ProjectedMounts)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "projectedMounts", Value: pmRec})
	}
	if len(c.Ports) > 0 {
		portsRec, err := encodeContainerPorts(c.Ports)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "ports", Value: portsRec})
	}
	if c.WorkingDir != "" {
		fields = append(fields, lkal.Field{Key: "workingDir", Value: lkal.String(c.WorkingDir)})
	}
	return lkal.Record{Fields: fields}, nil
}

// DecodeContainerSpec decodes a single def "container-spec" LKAL record (including order).
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeContainerSpec(rec lkal.Record) (ContainerSpec, error) {
	var (
		hasOrder bool
		order    int64
	)
	bodyFields := make([]lkal.Field, 0, len(rec.Fields))
	for _, fld := range rec.Fields {
		if fld.Key == orderedset.OrderField {
			if hasOrder {
				return ContainerSpec{}, errors.New("work: duplicate container.order field")
			}
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return ContainerSpec{}, errors.New("work: container.order must be an int")
			}
			order = int64(v)
			hasOrder = true
			continue
		}
		bodyFields = append(bodyFields, fld)
	}
	if !hasOrder {
		return ContainerSpec{}, errors.New("work: container missing required field order")
	}
	return decodeContainerSpecBody("container", order, lkal.Record{Fields: bodyFields})
}

func decodeContainerSpecBody(prefix string, order int64, body lkal.Record) (ContainerSpec, error) {
	var (
		out      ContainerSpec
		hasImage bool
	)
	out.Order = order
	for _, fld := range body.Fields {
		switch fld.Key {
		case "image":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return ContainerSpec{}, fmt.Errorf("work: %s.image must be a non-empty string", prefix)
			}
			out.Image = string(s)
			hasImage = true
		case "command":
			sl, err := decodeStringList(prefix+".command", fld.Value)
			if err != nil {
				return ContainerSpec{}, err
			}
			out.Command = sl
		case "args":
			sl, err := decodeStringList(prefix+".args", fld.Value)
			if err != nil {
				return ContainerSpec{}, err
			}
			out.Args = sl
		case "env":
			em, err := decodeStringMap(prefix+".env", fld.Value)
			if err != nil {
				return ContainerSpec{}, err
			}
			out.Env = em
		case "envRefs":
			er, err := decodeEnvRefs(prefix, fld.Value)
			if err != nil {
				return ContainerSpec{}, err
			}
			out.EnvRefs = er
		case "mounts":
			mRec, ok := fld.Value.(lkal.Record)
			if !ok {
				return ContainerSpec{}, fmt.Errorf("work: %s.mounts must be a record", prefix)
			}
			if len(mRec.Fields) > 0 {
				out.Mounts = make(map[string]Mount, len(mRec.Fields))
				for _, mf := range mRec.Fields {
					entry, ok := mf.Value.(lkal.Record)
					if !ok {
						return ContainerSpec{}, fmt.Errorf("work: %s.mounts.%s must be a record", prefix, mf.Key)
					}
					m, err := decodeMount(prefix, mf.Key, entry)
					if err != nil {
						return ContainerSpec{}, err
					}
					out.Mounts[mf.Key] = m
				}
			}
		case "projectedMounts":
			pm, err := decodeProjectedMounts(prefix, fld.Value)
			if err != nil {
				return ContainerSpec{}, err
			}
			out.ProjectedMounts = pm
		case "ports":
			ports, err := decodeContainerPorts(prefix, fld.Value)
			if err != nil {
				return ContainerSpec{}, err
			}
			out.Ports = ports
		case "workingDir":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return ContainerSpec{}, fmt.Errorf("work: %s.workingDir must be a non-empty string", prefix)
			}
			out.WorkingDir = string(s)
		default:
			return ContainerSpec{}, fmt.Errorf("work: unknown %s field %q", prefix, fld.Key)
		}
	}
	if !hasImage {
		return ContainerSpec{}, fmt.Errorf("work: %s missing required field image", prefix)
	}
	return out, nil
}

// EncodeContainers encodes containers as a deterministic ordered record set in ascending Order.
func EncodeContainers(containers map[string]ContainerSpec) (lkal.Record, error) {
	ordered, err := OrderedContainers(containers)
	if err != nil {
		return lkal.Record{}, err
	}
	fields := make([]lkal.Field, len(ordered))
	for i, oc := range ordered {
		cRec, err := EncodeContainerSpec(oc.Spec)
		if err != nil {
			return lkal.Record{}, fmt.Errorf("work: containers.%s: %w", oc.Name, err)
		}
		fields[i] = lkal.Field{Key: oc.Name, Value: cRec}
	}
	return lkal.Record{Fields: fields}, nil
}

// DecodeContainers decodes a spec/containers ordered record set using core/resource/orderedset.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeContainers(rec lkal.Record) (map[string]ContainerSpec, error) {
	entries, err := orderedset.Entries(rec)
	if err != nil {
		return nil, fmt.Errorf("work: containers: %w", err)
	}
	if len(entries) < 1 || len(entries) > MaxContainers {
		return nil, fmt.Errorf("work: containers count %d must be in 1..%d", len(entries), MaxContainers)
	}
	out := make(map[string]ContainerSpec, len(entries))
	for _, entry := range entries {
		if !isValidRFC1123Label(entry.Key) {
			return nil, fmt.Errorf("work: invalid container name %q", entry.Key)
		}
		cs, err := decodeContainerSpecBody("containers."+entry.Key, entry.Order, entry.Value)
		if err != nil {
			return nil, err
		}
		out[entry.Key] = cs
	}
	return out, nil
}

// EncodeUnitTemplate encodes t as a deterministic def "unit-template" LKAL record,
// omitting unset defaulted fields so schema default materialization applies cleanly.
func EncodeUnitTemplate(t UnitTemplate) (lkal.Record, error) {
	fields, err := encodeUnitTemplateFields(t)
	if err != nil {
		return lkal.Record{}, err
	}
	return lkal.Record{Fields: fields}, nil
}

func encodeUnitTemplateFields(t UnitTemplate) ([]lkal.Field, error) {
	containersRec, err := EncodeContainers(t.Containers)
	if err != nil {
		return nil, err
	}
	fields := make([]lkal.Field, 0, 9)
	fields = append(fields, lkal.Field{Key: "containers", Value: containersRec})
	if t.RuntimeClass != "" {
		if !isValidRFC1123Label(t.RuntimeClass) {
			return nil, fmt.Errorf("work: invalid runtimeClass %q", t.RuntimeClass)
		}
		fields = append(fields, lkal.Field{Key: "runtimeClass", Value: lkal.String(t.RuntimeClass)})
	}
	if t.Restart != "" {
		switch t.Restart {
		case "never", "onFailure", "always":
			fields = append(fields, lkal.Field{Key: "restart", Value: lkal.Enum(t.Restart)})
		default:
			return nil, fmt.Errorf("work: invalid restart policy %q", t.Restart)
		}
	}
	if t.StopGraceMs != nil {
		fields = append(fields, lkal.Field{Key: "stopGraceMs", Value: lkal.Int(*t.StopGraceMs)})
	}
	if t.BackoffBaseMs != nil {
		fields = append(fields, lkal.Field{Key: "backoffBaseMs", Value: lkal.Int(*t.BackoffBaseMs)})
	}
	if t.BackoffMaxMs != nil {
		fields = append(fields, lkal.Field{Key: "backoffMaxMs", Value: lkal.Int(*t.BackoffMaxMs)})
	}
	if t.BackoffResetMs != nil {
		fields = append(fields, lkal.Field{Key: "backoffResetMs", Value: lkal.Int(*t.BackoffResetMs)})
	}
	if len(t.Devices.Fields) > 0 {
		fields = append(fields, lkal.Field{Key: "devices", Value: cloneRecord(t.Devices)})
	}
	if len(t.DeviceTopology.Fields) > 0 {
		fields = append(fields, lkal.Field{Key: "deviceTopology", Value: cloneRecord(t.DeviceTopology)})
	}
	return fields, nil
}

// DecodeUnitTemplate decodes a def "unit-template" LKAL record into UnitTemplate.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeUnitTemplate(rec lkal.Record) (UnitTemplate, error) {
	var (
		out           UnitTemplate
		hasContainers bool
	)
	for _, fld := range rec.Fields {
		matched, err := decodeUnitTemplateField("template", &out, &hasContainers, fld)
		if err != nil {
			return UnitTemplate{}, err
		}
		if !matched {
			return UnitTemplate{}, fmt.Errorf("work: unknown template field %q", fld.Key)
		}
	}
	if !hasContainers {
		return UnitTemplate{}, errors.New("work: template missing required field containers")
	}
	return out, nil
}

func decodeUnitTemplateField(prefix string, out *UnitTemplate, hasContainers *bool, fld lkal.Field) (bool, error) {
	switch fld.Key {
	case "containers":
		cRec, ok := fld.Value.(lkal.Record)
		if !ok {
			return true, fmt.Errorf("work: %s.containers must be a record", prefix)
		}
		cs, err := DecodeContainers(cRec)
		if err != nil {
			return true, err
		}
		out.Containers = cs
		*hasContainers = true
		return true, nil
	case "runtimeClass":
		s, ok := fld.Value.(lkal.String)
		if !ok || !isValidRFC1123Label(string(s)) {
			return true, fmt.Errorf("work: %s.runtimeClass must be a valid RFC 1123 label", prefix)
		}
		out.RuntimeClass = string(s)
		return true, nil
	case "restart":
		e, ok := fld.Value.(lkal.Enum)
		if !ok {
			return true, fmt.Errorf("work: %s.restart must be an enum", prefix)
		}
		switch string(e) {
		case "never", "onFailure", "always":
			out.Restart = string(e)
		default:
			return true, fmt.Errorf("work: unknown %s.restart %q", prefix, string(e))
		}
		return true, nil
	case "stopGraceMs":
		v, ok := fld.Value.(lkal.Int)
		if !ok {
			return true, fmt.Errorf("work: %s.stopGraceMs must be an int", prefix)
		}
		n := int64(v)
		out.StopGraceMs = &n
		return true, nil
	case "backoffBaseMs":
		v, ok := fld.Value.(lkal.Int)
		if !ok {
			return true, fmt.Errorf("work: %s.backoffBaseMs must be an int", prefix)
		}
		n := int64(v)
		out.BackoffBaseMs = &n
		return true, nil
	case "backoffMaxMs":
		v, ok := fld.Value.(lkal.Int)
		if !ok {
			return true, fmt.Errorf("work: %s.backoffMaxMs must be an int", prefix)
		}
		n := int64(v)
		out.BackoffMaxMs = &n
		return true, nil
	case "backoffResetMs":
		v, ok := fld.Value.(lkal.Int)
		if !ok {
			return true, fmt.Errorf("work: %s.backoffResetMs must be an int", prefix)
		}
		n := int64(v)
		out.BackoffResetMs = &n
		return true, nil
	case "devices":
		dRec, ok := fld.Value.(lkal.Record)
		if !ok || len(dRec.Fields) == 0 {
			return true, fmt.Errorf("work: %s.devices must be a non-empty record", prefix)
		}
		if len(out.Devices.Fields) > 0 {
			return true, fmt.Errorf("work: duplicate %s.devices field", prefix)
		}
		out.Devices = cloneRecord(dRec)
		return true, nil
	case "deviceTopology":
		dtRec, ok := fld.Value.(lkal.Record)
		if !ok || len(dtRec.Fields) == 0 {
			return true, fmt.Errorf("work: %s.deviceTopology must be a non-empty record", prefix)
		}
		if len(out.DeviceTopology.Fields) > 0 {
			return true, fmt.Errorf("work: duplicate %s.deviceTopology field", prefix)
		}
		out.DeviceTopology = cloneRecord(dtRec)
		return true, nil
	default:
		return false, nil
	}
}

func decodeMount(prefix, name string, rec lkal.Record) (Mount, error) {
	var (
		out     Mount
		hasSrc  bool
		hasDest bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "source":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return Mount{}, fmt.Errorf("work: %s.mounts.%s.source must be a non-empty string", prefix, name)
			}
			out.Source = string(s)
			hasSrc = true
		case "destination":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return Mount{}, fmt.Errorf("work: %s.mounts.%s.destination must be a non-empty string", prefix, name)
			}
			out.Destination = string(s)
			hasDest = true
		case "type":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return Mount{}, fmt.Errorf("work: %s.mounts.%s.type must be a non-empty string", prefix, name)
			}
			out.Type = string(s)
		case "options":
			sl, err := decodeStringList(prefix+".mounts."+name+".options", fld.Value)
			if err != nil {
				return Mount{}, err
			}
			out.Options = sl
		default:
			return Mount{}, fmt.Errorf("work: unknown %s.mounts.%s field %q", prefix, name, fld.Key)
		}
	}
	if !hasSrc {
		return Mount{}, fmt.Errorf("work: %s.mounts.%s missing required field source", prefix, name)
	}
	if !hasDest {
		return Mount{}, fmt.Errorf("work: %s.mounts.%s missing required field destination", prefix, name)
	}
	return out, nil
}

const (
	maxDeviceRequests      = 32
	maxDeviceAllocationIDs = 64
)

// EncodePlacement encodes p as a work.nayutar/unit spec/placement record.
func EncodePlacement(p Placement) (lkal.Record, error) {
	if !isValidRFC1123Label(p.Node) {
		return lkal.Record{}, fmt.Errorf("work: invalid placement node %q", p.Node)
	}
	if p.Epoch < 1 {
		return lkal.Record{}, fmt.Errorf("work: placement epoch %d must be >= 1", p.Epoch)
	}
	fields := []lkal.Field{
		{Key: "node", Value: lkal.String(p.Node)},
		{Key: "epoch", Value: lkal.Int(p.Epoch)},
	}
	if len(p.Devices) > 0 {
		devRec, err := encodePlacementDevices(p.Devices)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "devices", Value: devRec})
	}
	if len(p.ForTopology.Fields) > 0 {
		fields = append(fields, lkal.Field{Key: "forTopology", Value: cloneRecord(p.ForTopology)})
	}
	return lkal.Record{Fields: fields}, nil
}

func encodePlacementDevices(devs map[string]DeviceAllocation) (lkal.Record, error) {
	if len(devs) > maxDeviceRequests {
		return lkal.Record{}, fmt.Errorf("work: placement.devices count %d exceeds %d", len(devs), maxDeviceRequests)
	}
	keys := sortedKeys(devs)
	fields := make([]lkal.Field, 0, len(keys))
	for _, req := range keys {
		if !isValidRFC1123Label(req) {
			return lkal.Record{}, fmt.Errorf("work: invalid placement.devices key %q", req)
		}
		alloc := devs[req]
		if !isValidRFC1123Label(alloc.ForNode) {
			return lkal.Record{}, fmt.Errorf("work: invalid placement.devices.%s.forNode %q", req, alloc.ForNode)
		}
		if len(alloc.ForRequest.Fields) == 0 {
			return lkal.Record{}, fmt.Errorf("work: placement.devices.%s.forRequest must be a non-empty record", req)
		}
		if len(alloc.IDs) < 1 || len(alloc.IDs) > maxDeviceAllocationIDs {
			return lkal.Record{}, fmt.Errorf("work: placement.devices.%s.ids count %d must be in 1..%d", req, len(alloc.IDs), maxDeviceAllocationIDs)
		}
		seen := make(map[string]struct{}, len(alloc.IDs))
		for _, id := range alloc.IDs {
			if !isValidRFC1123Label(id) {
				return lkal.Record{}, fmt.Errorf("work: invalid placement.devices.%s id %q", req, id)
			}
			if _, dup := seen[id]; dup {
				return lkal.Record{}, fmt.Errorf("work: duplicate placement.devices.%s id %q", req, id)
			}
			seen[id] = struct{}{}
		}
		fields = append(fields, lkal.Field{
			Key: req,
			Value: lkal.Record{Fields: []lkal.Field{
				{Key: "forNode", Value: lkal.String(alloc.ForNode)},
				{Key: "forRequest", Value: cloneRecord(alloc.ForRequest)},
				{Key: "ids", Value: encodeStringList(alloc.IDs)},
			}},
		})
	}
	return lkal.Record{Fields: fields}, nil
}

// DecodePlacement decodes a work.nayutar/unit spec/placement record.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodePlacement(rec lkal.Record) (Placement, error) {
	var (
		out            Placement
		hasNode        bool
		hasEpoch       bool
		hasDevs        bool
		hasForTopology bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "node":
			s, ok := fld.Value.(lkal.String)
			if !ok || !isValidRFC1123Label(string(s)) {
				return Placement{}, errors.New("work: placement.node must be a valid RFC 1123 label")
			}
			out.Node = string(s)
			hasNode = true
		case "epoch":
			v, ok := fld.Value.(lkal.Int)
			if !ok || int64(v) < 1 {
				return Placement{}, errors.New("work: placement.epoch must be an integer >= 1")
			}
			out.Epoch = int64(v)
			hasEpoch = true
		case "devices":
			if hasDevs {
				return Placement{}, errors.New("work: duplicate placement.devices field")
			}
			devs, err := decodePlacementDevices(fld.Value)
			if err != nil {
				return Placement{}, err
			}
			out.Devices = devs
			hasDevs = true
		case "forTopology":
			if hasForTopology {
				return Placement{}, errors.New("work: duplicate placement.forTopology field")
			}
			ftRec, ok := fld.Value.(lkal.Record)
			if !ok || len(ftRec.Fields) == 0 {
				return Placement{}, errors.New("work: placement.forTopology must be a non-empty record")
			}
			out.ForTopology = cloneRecord(ftRec)
			hasForTopology = true
		default:
			return Placement{}, fmt.Errorf("work: unknown placement field %q", fld.Key)
		}
	}
	if !hasNode {
		return Placement{}, errors.New("work: placement missing required field node")
	}
	if !hasEpoch {
		return Placement{}, errors.New("work: placement missing required field epoch")
	}
	return out, nil
}

func decodePlacementDevices(val lkal.Value) (map[string]DeviceAllocation, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, errors.New("work: placement.devices must be a record")
	}
	if len(rec.Fields) < 1 || len(rec.Fields) > maxDeviceRequests {
		return nil, fmt.Errorf("work: placement.devices count %d must be in 1..%d", len(rec.Fields), maxDeviceRequests)
	}
	out := make(map[string]DeviceAllocation, len(rec.Fields))
	for _, fld := range rec.Fields {
		if !isValidRFC1123Label(fld.Key) {
			return nil, fmt.Errorf("work: invalid placement.devices key %q", fld.Key)
		}
		if _, dup := out[fld.Key]; dup {
			return nil, fmt.Errorf("work: duplicate placement.devices key %q", fld.Key)
		}
		aRec, ok := fld.Value.(lkal.Record)
		if !ok {
			return nil, fmt.Errorf("work: placement.devices.%s must be a record", fld.Key)
		}
		alloc, err := decodeDeviceAllocation(fld.Key, aRec)
		if err != nil {
			return nil, err
		}
		out[fld.Key] = alloc
	}
	return out, nil
}

func decodeDeviceAllocation(req string, rec lkal.Record) (DeviceAllocation, error) {
	var (
		out     DeviceAllocation
		hasNode bool
		hasReq  bool
		hasIDs  bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "forNode":
			if hasNode {
				return DeviceAllocation{}, fmt.Errorf("work: duplicate placement.devices.%s.forNode field", req)
			}
			s, ok := fld.Value.(lkal.String)
			if !ok || !isValidRFC1123Label(string(s)) {
				return DeviceAllocation{}, fmt.Errorf("work: placement.devices.%s.forNode must be a valid RFC 1123 label", req)
			}
			out.ForNode = string(s)
			hasNode = true
		case "forRequest":
			if hasReq {
				return DeviceAllocation{}, fmt.Errorf("work: duplicate placement.devices.%s.forRequest field", req)
			}
			reqRec, ok := fld.Value.(lkal.Record)
			if !ok || len(reqRec.Fields) == 0 {
				return DeviceAllocation{}, fmt.Errorf("work: placement.devices.%s.forRequest must be a non-empty record", req)
			}
			out.ForRequest = cloneRecord(reqRec)
			hasReq = true
		case "ids":
			if hasIDs {
				return DeviceAllocation{}, fmt.Errorf("work: duplicate placement.devices.%s.ids field", req)
			}
			ids, err := decodeStringList("placement.devices."+req+".ids", fld.Value)
			if err != nil {
				return DeviceAllocation{}, err
			}
			if len(ids) < 1 || len(ids) > maxDeviceAllocationIDs {
				return DeviceAllocation{}, fmt.Errorf("work: placement.devices.%s.ids count %d must be in 1..%d", req, len(ids), maxDeviceAllocationIDs)
			}
			seen := make(map[string]struct{}, len(ids))
			for _, id := range ids {
				if !isValidRFC1123Label(id) {
					return DeviceAllocation{}, fmt.Errorf("work: invalid placement.devices.%s id %q", req, id)
				}
				if _, dup := seen[id]; dup {
					return DeviceAllocation{}, fmt.Errorf("work: duplicate placement.devices.%s id %q", req, id)
				}
				seen[id] = struct{}{}
			}
			out.IDs = ids
			hasIDs = true
		default:
			return DeviceAllocation{}, fmt.Errorf("work: unknown placement.devices.%s field %q", req, fld.Key)
		}
	}
	if !hasNode {
		return DeviceAllocation{}, fmt.Errorf("work: placement.devices.%s missing required field forNode", req)
	}
	if !hasReq {
		return DeviceAllocation{}, fmt.Errorf("work: placement.devices.%s missing required field forRequest", req)
	}
	if !hasIDs {
		return DeviceAllocation{}, fmt.Errorf("work: placement.devices.%s missing required field ids", req)
	}
	return out, nil
}

// EncodeWorkloadSpec encodes s as a deterministic work.nayutar/workload spec record.
func EncodeWorkloadSpec(s WorkloadSpec) (lkal.Record, error) {
	tmplRec, err := EncodeUnitTemplate(s.Template)
	if err != nil {
		return lkal.Record{}, err
	}
	fields := []lkal.Field{
		{Key: "replicas", Value: lkal.Int(s.Replicas)},
		{Key: "template", Value: tmplRec},
	}
	if len(s.Refs) > 0 {
		refsRec, err := encodeRefMap(s.Refs)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "refs", Value: refsRec})
	}
	return lkal.Record{Fields: fields}, nil
}

// DecodeWorkloadSpec decodes a work.nayutar/workload spec record.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeWorkloadSpec(rec lkal.Record) (WorkloadSpec, error) {
	var (
		out         WorkloadSpec
		hasReplicas bool
		hasTemplate bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "replicas":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return WorkloadSpec{}, errors.New("work: workload spec.replicas must be an int")
			}
			out.Replicas = int64(v)
			hasReplicas = true
		case "template":
			tRec, ok := fld.Value.(lkal.Record)
			if !ok {
				return WorkloadSpec{}, errors.New("work: workload spec.template must be a record")
			}
			tmpl, err := DecodeUnitTemplate(tRec)
			if err != nil {
				return WorkloadSpec{}, err
			}
			out.Template = tmpl
			hasTemplate = true
		case "refs":
			rm, err := decodeRefMap("workload spec.refs", fld.Value)
			if err != nil {
				return WorkloadSpec{}, err
			}
			out.Refs = rm
		default:
			return WorkloadSpec{}, fmt.Errorf("work: unknown workload spec field %q", fld.Key)
		}
	}
	if !hasReplicas {
		return WorkloadSpec{}, errors.New("work: workload spec missing required field replicas")
	}
	if !hasTemplate {
		return WorkloadSpec{}, errors.New("work: workload spec missing required field template")
	}
	return out, nil
}

// EncodeWorkloadStatus encodes s as a deterministic work.nayutar/workload status record.
func EncodeWorkloadStatus(s WorkloadStatus) (lkal.Record, error) {
	if s.ObservedGeneration < 0 {
		return lkal.Record{}, fmt.Errorf("work: observedGeneration %d must be >= 0", s.ObservedGeneration)
	}
	if s.DesiredUnits < 0 || s.CurrentUnits < 0 || s.ReadyUnits < 0 {
		return lkal.Record{}, errors.New("work: workload status counts must be >= 0")
	}
	fields := make([]lkal.Field, 0, 5)
	if s.ObservedGeneration > 0 {
		fields = append(fields, lkal.Field{Key: "observedGeneration", Value: lkal.Int(s.ObservedGeneration)})
	}
	if len(s.Conditions) > 0 {
		condRec, err := encodeConditions(s.Conditions)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "condition", Value: condRec})
	}
	fields = append(fields,
		lkal.Field{Key: "desiredUnits", Value: lkal.Int(s.DesiredUnits)},
		lkal.Field{Key: "currentUnits", Value: lkal.Int(s.CurrentUnits)},
		lkal.Field{Key: "readyUnits", Value: lkal.Int(s.ReadyUnits)},
	)
	return lkal.Record{Fields: fields}, nil
}

// DecodeWorkloadStatus decodes a work.nayutar/workload status record.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeWorkloadStatus(rec lkal.Record) (WorkloadStatus, error) {
	var out WorkloadStatus
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "observedGeneration":
			v, ok := fld.Value.(lkal.Int)
			if !ok || int64(v) < 1 {
				return WorkloadStatus{}, errors.New("work: status.observedGeneration must be an int >= 1")
			}
			out.ObservedGeneration = int64(v)
		case "condition":
			conds, err := decodeConditions(fld.Value)
			if err != nil {
				return WorkloadStatus{}, err
			}
			out.Conditions = conds
		case "desiredUnits":
			v, ok := fld.Value.(lkal.Int)
			if !ok || int64(v) < 0 {
				return WorkloadStatus{}, errors.New("work: status.desiredUnits must be an int >= 0")
			}
			out.DesiredUnits = int64(v)
		case "currentUnits":
			v, ok := fld.Value.(lkal.Int)
			if !ok || int64(v) < 0 {
				return WorkloadStatus{}, errors.New("work: status.currentUnits must be an int >= 0")
			}
			out.CurrentUnits = int64(v)
		case "readyUnits":
			v, ok := fld.Value.(lkal.Int)
			if !ok || int64(v) < 0 {
				return WorkloadStatus{}, errors.New("work: status.readyUnits must be an int >= 0")
			}
			out.ReadyUnits = int64(v)
		default:
			return WorkloadStatus{}, fmt.Errorf("work: unknown workload status field %q", fld.Key)
		}
	}
	return out, nil
}

// EncodeUnitSpec encodes s as a deterministic work.nayutar/unit spec record.
// When s.Placement is nil, spec/placement is omitted (never {}).
func EncodeUnitSpec(s UnitSpec) (lkal.Record, error) {
	tmplFields, err := encodeUnitTemplateFields(s.UnitTemplate())
	if err != nil {
		return lkal.Record{}, err
	}
	fields := make([]lkal.Field, 0, len(tmplFields)+4)
	if len(s.Owner) > 0 {
		fields = append(fields, lkal.Field{Key: "owner", Value: slices.Clone(s.Owner)})
	}
	if s.OwnerUID != "" {
		fields = append(fields, lkal.Field{Key: "ownerUid", Value: lkal.String(s.OwnerUID)})
	}
	fields = append(fields, tmplFields...)
	if len(s.Refs) > 0 {
		refsRec, err := encodeRefMap(s.Refs)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "refs", Value: refsRec})
	}
	if s.Placement != nil {
		pRec, err := EncodePlacement(*s.Placement)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "placement", Value: pRec})
	}
	return lkal.Record{Fields: fields}, nil
}

// DecodeUnitSpec decodes a work.nayutar/unit spec record.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeUnitSpec(rec lkal.Record) (UnitSpec, error) {
	var (
		owner         lkal.Ref
		ownerUID      string
		tmpl          UnitTemplate
		refs          map[string]lkal.Ref
		placement     *Placement
		hasContainers bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "owner":
			r, ok := fld.Value.(lkal.Ref)
			if !ok || len(r) == 0 {
				return UnitSpec{}, errors.New("work: unit spec.owner must be a non-empty ref")
			}
			owner = slices.Clone(r)
		case "ownerUid":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return UnitSpec{}, errors.New("work: unit spec.ownerUid must be a non-empty string")
			}
			ownerUID = string(s)
		case "refs":
			rm, err := decodeRefMap("unit spec.refs", fld.Value)
			if err != nil {
				return UnitSpec{}, err
			}
			refs = rm
		case "placement":
			pRec, ok := fld.Value.(lkal.Record)
			if !ok {
				return UnitSpec{}, errors.New("work: unit spec.placement must be a record")
			}
			p, err := DecodePlacement(pRec)
			if err != nil {
				return UnitSpec{}, err
			}
			placement = &p
		default:
			matched, err := decodeUnitTemplateField("unit spec", &tmpl, &hasContainers, fld)
			if err != nil {
				return UnitSpec{}, err
			}
			if !matched {
				return UnitSpec{}, fmt.Errorf("work: unknown unit spec field %q", fld.Key)
			}
		}
	}
	if !hasContainers {
		return UnitSpec{}, errors.New("work: unit spec missing required field containers")
	}
	spec := UnitSpecFromTemplate(owner, tmpl, refs, placement)
	spec.OwnerUID = ownerUID
	return spec, nil
}

// EncodeUnitStatus encodes s as a deterministic work.nayutar/unit status record.
func EncodeUnitStatus(s UnitStatus) (lkal.Record, error) {
	if s.ObservedGeneration < 0 {
		return lkal.Record{}, fmt.Errorf("work: observedGeneration %d must be >= 0", s.ObservedGeneration)
	}
	fields := make([]lkal.Field, 0, 7)
	if s.ObservedGeneration > 0 {
		fields = append(fields, lkal.Field{Key: "observedGeneration", Value: lkal.Int(s.ObservedGeneration)})
	}
	if len(s.Conditions) > 0 {
		condRec, err := encodeConditions(s.Conditions)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "condition", Value: condRec})
	}
	if s.Phase != "" {
		if !s.Phase.Valid() {
			return lkal.Record{}, fmt.Errorf("work: invalid unit status phase %q", s.Phase)
		}
		fields = append(fields, lkal.Field{Key: "phase", Value: lkal.Enum(s.Phase)})
	}
	if s.AssignedNode != "" {
		if !isValidRFC1123Label(s.AssignedNode) {
			return lkal.Record{}, fmt.Errorf("work: invalid unit status assignedNode %q", s.AssignedNode)
		}
		fields = append(fields, lkal.Field{Key: "assignedNode", Value: lkal.String(s.AssignedNode)})
	}
	if s.RestartCount != nil {
		if *s.RestartCount < 0 {
			return lkal.Record{}, fmt.Errorf("work: unit status restartCount %d must be >= 0", *s.RestartCount)
		}
		fields = append(fields, lkal.Field{Key: "restartCount", Value: lkal.Int(*s.RestartCount)})
	}
	if s.LastExitCode != nil {
		fields = append(fields, lkal.Field{Key: "lastExitCode", Value: lkal.Int(*s.LastExitCode)})
	}
	if len(s.Containers) > 0 {
		cRec, err := encodeContainerStatuses(s.Containers)
		if err != nil {
			return lkal.Record{}, err
		}
		fields = append(fields, lkal.Field{Key: "containers", Value: cRec})
	}
	return lkal.Record{Fields: fields}, nil
}

// DecodeUnitStatus decodes a work.nayutar/unit status record.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeUnitStatus(rec lkal.Record) (UnitStatus, error) {
	var out UnitStatus
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "observedGeneration":
			v, ok := fld.Value.(lkal.Int)
			if !ok || int64(v) < 1 {
				return UnitStatus{}, errors.New("work: status.observedGeneration must be an int >= 1")
			}
			out.ObservedGeneration = int64(v)
		case "condition":
			conds, err := decodeConditions(fld.Value)
			if err != nil {
				return UnitStatus{}, err
			}
			out.Conditions = conds
		case "phase":
			e, ok := fld.Value.(lkal.Enum)
			if !ok {
				return UnitStatus{}, errors.New("work: unit status.phase must be an enum")
			}
			p := Phase(e)
			if !p.Valid() {
				return UnitStatus{}, fmt.Errorf("work: unknown unit status.phase %q", string(e))
			}
			out.Phase = p
		case "assignedNode":
			s, ok := fld.Value.(lkal.String)
			if !ok || !isValidRFC1123Label(string(s)) {
				return UnitStatus{}, errors.New("work: unit status.assignedNode must be a valid RFC 1123 label")
			}
			out.AssignedNode = string(s)
		case "restartCount":
			v, ok := fld.Value.(lkal.Int)
			if !ok || int64(v) < 0 {
				return UnitStatus{}, errors.New("work: unit status.restartCount must be an int >= 0")
			}
			n := int64(v)
			out.RestartCount = &n
		case "lastExitCode":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return UnitStatus{}, errors.New("work: unit status.lastExitCode must be an int")
			}
			n := int64(v)
			out.LastExitCode = &n
		case "containers":
			cs, err := decodeContainerStatuses(fld.Value)
			if err != nil {
				return UnitStatus{}, err
			}
			out.Containers = cs
		default:
			return UnitStatus{}, fmt.Errorf("work: unknown unit status field %q", fld.Key)
		}
	}
	return out, nil
}

func encodeContainerStatuses(m map[string]ContainerStatus) (lkal.Record, error) {
	keys := sortedKeys(m)
	fields := make([]lkal.Field, 0, len(keys))
	for _, k := range keys {
		if !isValidRFC1123Label(k) {
			return lkal.Record{}, fmt.Errorf("work: invalid unit status container name %q", k)
		}
		cs := m[k]
		if !cs.State.Valid() {
			return lkal.Record{}, fmt.Errorf("work: status.containers.%s has invalid state %q", k, cs.State)
		}
		cf := []lkal.Field{
			{Key: "state", Value: lkal.Enum(cs.State)},
		}
		if cs.LastExitCode != nil {
			cf = append(cf, lkal.Field{Key: "lastExitCode", Value: lkal.Int(*cs.LastExitCode)})
		}
		fields = append(fields, lkal.Field{Key: k, Value: lkal.Record{Fields: cf}})
	}
	return lkal.Record{Fields: fields}, nil
}

func decodeContainerStatuses(val lkal.Value) (map[string]ContainerStatus, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, errors.New("work: unit status.containers must be a record")
	}
	if len(rec.Fields) == 0 {
		return nil, nil
	}
	out := make(map[string]ContainerStatus, len(rec.Fields))
	for _, fld := range rec.Fields {
		if !isValidRFC1123Label(fld.Key) {
			return nil, fmt.Errorf("work: invalid unit status container name %q", fld.Key)
		}
		cRec, ok := fld.Value.(lkal.Record)
		if !ok {
			return nil, fmt.Errorf("work: unit status.containers.%s must be a record", fld.Key)
		}
		var (
			cs       ContainerStatus
			hasState bool
		)
		for _, cf := range cRec.Fields {
			switch cf.Key {
			case "state":
				e, ok := cf.Value.(lkal.Enum)
				if !ok {
					return nil, fmt.Errorf("work: unit status.containers.%s.state must be an enum", fld.Key)
				}
				st := ContainerState(e)
				if !st.Valid() {
					return nil, fmt.Errorf("work: unknown unit status.containers.%s.state %q", fld.Key, string(e))
				}
				cs.State = st
				hasState = true
			case "lastExitCode":
				v, ok := cf.Value.(lkal.Int)
				if !ok {
					return nil, fmt.Errorf("work: unit status.containers.%s.lastExitCode must be an int", fld.Key)
				}
				n := int64(v)
				cs.LastExitCode = &n
			default:
				return nil, fmt.Errorf("work: unknown unit status.containers.%s field %q", fld.Key, cf.Key)
			}
		}
		if !hasState {
			return nil, fmt.Errorf("work: unit status.containers.%s missing required field state", fld.Key)
		}
		out[fld.Key] = cs
	}
	return out, nil
}

// EncodeSecretSpec encodes s as a deterministic core/secret spec record.
func EncodeSecretSpec(s SecretSpec) (lkal.Record, error) {
	return encodeDataSpec(s.Data, s.BinaryData), nil
}

// DecodeSecretSpec decodes a core/secret spec record.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeSecretSpec(rec lkal.Record) (SecretSpec, error) {
	data, binData, err := decodeDataSpec("secret", rec)
	if err != nil {
		return SecretSpec{}, err
	}
	return SecretSpec{Data: data, BinaryData: binData}, nil
}

// EncodeConfigMapSpec encodes s as a deterministic core/configmap spec record.
func EncodeConfigMapSpec(s ConfigMapSpec) (lkal.Record, error) {
	return encodeDataSpec(s.Data, s.BinaryData), nil
}

// DecodeConfigMapSpec decodes a core/configmap spec record.
// It is an internal decoder that assumes rec has already passed compiled-schema validation.
func DecodeConfigMapSpec(rec lkal.Record) (ConfigMapSpec, error) {
	data, binData, err := decodeDataSpec("configmap", rec)
	if err != nil {
		return ConfigMapSpec{}, err
	}
	return ConfigMapSpec{Data: data, BinaryData: binData}, nil
}

func encodeDataSpec(data, binaryData map[string]string) lkal.Record {
	var fields []lkal.Field
	if len(data) > 0 {
		fields = append(fields, lkal.Field{Key: "data", Value: encodeStringMap(data)})
	}
	if len(binaryData) > 0 {
		fields = append(fields, lkal.Field{Key: "binaryData", Value: encodeStringMap(binaryData)})
	}
	if len(fields) == 0 {
		return lkal.Record{}
	}
	return lkal.Record{Fields: fields}
}

func decodeDataSpec(kind string, rec lkal.Record) (map[string]string, map[string]string, error) {
	var (
		data       map[string]string
		binaryData map[string]string
		hasData    bool
		hasBin     bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "data":
			if hasData {
				return nil, nil, fmt.Errorf("work: duplicate %s spec field %q", kind, fld.Key)
			}
			m, err := decodeStringMap(kind+" spec.data", fld.Value)
			if err != nil {
				return nil, nil, err
			}
			data = m
			hasData = true
		case "binaryData":
			if hasBin {
				return nil, nil, fmt.Errorf("work: duplicate %s spec field %q", kind, fld.Key)
			}
			m, err := decodeStringMap(kind+" spec.binaryData", fld.Value)
			if err != nil {
				return nil, nil, err
			}
			binaryData = m
			hasBin = true
		default:
			return nil, nil, fmt.Errorf("work: unknown %s spec field %q", kind, fld.Key)
		}
	}
	return data, binaryData, nil
}

func encodeEnvRefs(m map[string]EnvRef) (lkal.Record, error) {
	keys := sortedKeys(m)
	fields := make([]lkal.Field, 0, len(keys))
	for _, k := range keys {
		er := m[k]
		if er.Ref == "" || er.Key == "" {
			return lkal.Record{}, fmt.Errorf("work: envRefs.%s requires non-empty ref and key", k)
		}
		ef := []lkal.Field{
			{Key: "ref", Value: lkal.String(er.Ref)},
			{Key: "key", Value: lkal.String(er.Key)},
		}
		if er.Optional != nil {
			ef = append(ef, lkal.Field{Key: "optional", Value: lkal.Bool(*er.Optional)})
		}
		fields = append(fields, lkal.Field{Key: k, Value: lkal.Record{Fields: ef}})
	}
	return lkal.Record{Fields: fields}, nil
}

func decodeEnvRefs(prefix string, val lkal.Value) (map[string]EnvRef, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, fmt.Errorf("work: %s.envRefs must be a record", prefix)
	}
	if len(rec.Fields) == 0 {
		return nil, nil
	}
	out := make(map[string]EnvRef, len(rec.Fields))
	for _, fld := range rec.Fields {
		entry, ok := fld.Value.(lkal.Record)
		if !ok {
			return nil, fmt.Errorf("work: %s.envRefs.%s must be a record", prefix, fld.Key)
		}
		var (
			er     EnvRef
			hasRef bool
			hasKey bool
		)
		for _, ef := range entry.Fields {
			switch ef.Key {
			case "ref":
				s, ok := ef.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.envRefs.%s.ref must be a non-empty string", prefix, fld.Key)
				}
				er.Ref = string(s)
				hasRef = true
			case "key":
				s, ok := ef.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.envRefs.%s.key must be a non-empty string", prefix, fld.Key)
				}
				er.Key = string(s)
				hasKey = true
			case "optional":
				b, ok := ef.Value.(lkal.Bool)
				if !ok {
					return nil, fmt.Errorf("work: %s.envRefs.%s.optional must be a bool", prefix, fld.Key)
				}
				v := bool(b)
				er.Optional = &v
			default:
				return nil, fmt.Errorf("work: unknown %s.envRefs.%s field %q", prefix, fld.Key, ef.Key)
			}
		}
		if !hasRef || !hasKey {
			return nil, fmt.Errorf("work: %s.envRefs.%s requires ref and key", prefix, fld.Key)
		}
		out[fld.Key] = er
	}
	return out, nil
}

func encodeProjectedMounts(m map[string]ProjectedMount) (lkal.Record, error) {
	keys := sortedKeys(m)
	fields := make([]lkal.Field, 0, len(keys))
	for _, k := range keys {
		pm := m[k]
		if pm.Destination == "" {
			return lkal.Record{}, fmt.Errorf("work: projectedMounts.%s requires non-empty destination", k)
		}
		if len(pm.Items) == 0 {
			return lkal.Record{}, fmt.Errorf("work: projectedMounts.%s requires non-empty items", k)
		}
		pmf := []lkal.Field{
			{Key: "destination", Value: lkal.String(pm.Destination)},
		}
		if pm.DefaultMode != "" {
			pmf = append(pmf, lkal.Field{Key: "defaultMode", Value: lkal.String(pm.DefaultMode)})
		}
		if pm.UID != nil {
			pmf = append(pmf, lkal.Field{Key: "uid", Value: lkal.Int(*pm.UID)})
		}
		if pm.GID != nil {
			pmf = append(pmf, lkal.Field{Key: "gid", Value: lkal.Int(*pm.GID)})
		}
		itemKeys := sortedKeys(pm.Items)
		itemFields := make([]lkal.Field, 0, len(itemKeys))
		for _, ik := range itemKeys {
			it := pm.Items[ik]
			if it.Ref == "" || it.Key == "" || it.Path == "" {
				return lkal.Record{}, fmt.Errorf("work: projectedMounts.%s.items.%s requires ref, key, and path", k, ik)
			}
			itf := []lkal.Field{
				{Key: "ref", Value: lkal.String(it.Ref)},
				{Key: "key", Value: lkal.String(it.Key)},
				{Key: "path", Value: lkal.String(it.Path)},
			}
			if it.Mode != "" {
				itf = append(itf, lkal.Field{Key: "mode", Value: lkal.String(it.Mode)})
			}
			if it.UID != nil {
				itf = append(itf, lkal.Field{Key: "uid", Value: lkal.Int(*it.UID)})
			}
			if it.GID != nil {
				itf = append(itf, lkal.Field{Key: "gid", Value: lkal.Int(*it.GID)})
			}
			itemFields = append(itemFields, lkal.Field{Key: ik, Value: lkal.Record{Fields: itf}})
		}
		pmf = append(pmf, lkal.Field{Key: "items", Value: lkal.Record{Fields: itemFields}})
		fields = append(fields, lkal.Field{Key: k, Value: lkal.Record{Fields: pmf}})
	}
	return lkal.Record{Fields: fields}, nil
}

func decodeProjectedMounts(prefix string, val lkal.Value) (map[string]ProjectedMount, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, fmt.Errorf("work: %s.projectedMounts must be a record", prefix)
	}
	if len(rec.Fields) == 0 {
		return nil, nil
	}
	out := make(map[string]ProjectedMount, len(rec.Fields))
	for _, fld := range rec.Fields {
		entry, ok := fld.Value.(lkal.Record)
		if !ok {
			return nil, fmt.Errorf("work: %s.projectedMounts.%s must be a record", prefix, fld.Key)
		}
		var (
			pm       ProjectedMount
			hasDest  bool
			hasItems bool
		)
		for _, pf := range entry.Fields {
			switch pf.Key {
			case "destination":
				s, ok := pf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.projectedMounts.%s.destination must be a non-empty string", prefix, fld.Key)
				}
				pm.Destination = string(s)
				hasDest = true
			case "defaultMode":
				s, ok := pf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.projectedMounts.%s.defaultMode must be a non-empty string", prefix, fld.Key)
				}
				pm.DefaultMode = string(s)
			case "uid":
				v, ok := pf.Value.(lkal.Int)
				if !ok {
					return nil, fmt.Errorf("work: %s.projectedMounts.%s.uid must be an int", prefix, fld.Key)
				}
				n := int64(v)
				pm.UID = &n
			case "gid":
				v, ok := pf.Value.(lkal.Int)
				if !ok {
					return nil, fmt.Errorf("work: %s.projectedMounts.%s.gid must be an int", prefix, fld.Key)
				}
				n := int64(v)
				pm.GID = &n
			case "items":
				items, err := decodeProjectedItems(prefix+".projectedMounts."+fld.Key, pf.Value)
				if err != nil {
					return nil, err
				}
				if len(items) == 0 {
					return nil, fmt.Errorf("work: %s.projectedMounts.%s.items must be non-empty", prefix, fld.Key)
				}
				pm.Items = items
				hasItems = true
			default:
				return nil, fmt.Errorf("work: unknown %s.projectedMounts.%s field %q", prefix, fld.Key, pf.Key)
			}
		}
		if !hasDest || !hasItems {
			return nil, fmt.Errorf("work: %s.projectedMounts.%s requires destination and items", prefix, fld.Key)
		}
		out[fld.Key] = pm
	}
	return out, nil
}

func decodeProjectedItems(prefix string, val lkal.Value) (map[string]ProjectedItem, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, fmt.Errorf("work: %s.items must be a record", prefix)
	}
	out := make(map[string]ProjectedItem, len(rec.Fields))
	for _, fld := range rec.Fields {
		entry, ok := fld.Value.(lkal.Record)
		if !ok {
			return nil, fmt.Errorf("work: %s.items.%s must be a record", prefix, fld.Key)
		}
		var (
			it      ProjectedItem
			hasRef  bool
			hasKey  bool
			hasPath bool
		)
		for _, itf := range entry.Fields {
			switch itf.Key {
			case "ref":
				s, ok := itf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.items.%s.ref must be a non-empty string", prefix, fld.Key)
				}
				it.Ref = string(s)
				hasRef = true
			case "key":
				s, ok := itf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.items.%s.key must be a non-empty string", prefix, fld.Key)
				}
				it.Key = string(s)
				hasKey = true
			case "path":
				s, ok := itf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.items.%s.path must be a non-empty string", prefix, fld.Key)
				}
				it.Path = string(s)
				hasPath = true
			case "mode":
				s, ok := itf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.items.%s.mode must be a non-empty string", prefix, fld.Key)
				}
				it.Mode = string(s)
			case "uid":
				v, ok := itf.Value.(lkal.Int)
				if !ok {
					return nil, fmt.Errorf("work: %s.items.%s.uid must be an int", prefix, fld.Key)
				}
				n := int64(v)
				it.UID = &n
			case "gid":
				v, ok := itf.Value.(lkal.Int)
				if !ok {
					return nil, fmt.Errorf("work: %s.items.%s.gid must be an int", prefix, fld.Key)
				}
				n := int64(v)
				it.GID = &n
			default:
				return nil, fmt.Errorf("work: unknown %s.items.%s field %q", prefix, fld.Key, itf.Key)
			}
		}
		if !hasRef || !hasKey || !hasPath {
			return nil, fmt.Errorf("work: %s.items.%s requires ref, key, and path", prefix, fld.Key)
		}
		out[fld.Key] = it
	}
	return out, nil
}

func encodeContainerPorts(m map[string]ContainerPort) (lkal.Record, error) {
	keys := sortedKeys(m)
	fields := make([]lkal.Field, 0, len(keys))
	for _, k := range keys {
		p := m[k]
		if p.ContainerPort < 1 || p.ContainerPort > 65535 {
			return lkal.Record{}, fmt.Errorf("work: ports.%s.containerPort %d must be in 1..65535", k, p.ContainerPort)
		}
		pf := []lkal.Field{
			{Key: "containerPort", Value: lkal.Int(p.ContainerPort)},
		}
		if p.Protocol != "" {
			switch p.Protocol {
			case "tcp", "udp":
				pf = append(pf, lkal.Field{Key: "protocol", Value: lkal.Enum(p.Protocol)})
			default:
				return lkal.Record{}, fmt.Errorf("work: ports.%s has invalid protocol %q", k, p.Protocol)
			}
		}
		if p.HostPort != nil {
			pf = append(pf, lkal.Field{Key: "hostPort", Value: lkal.Int(*p.HostPort)})
		}
		if p.HostIP != "" {
			pf = append(pf, lkal.Field{Key: "hostIP", Value: lkal.String(p.HostIP)})
		}
		fields = append(fields, lkal.Field{Key: k, Value: lkal.Record{Fields: pf}})
	}
	return lkal.Record{Fields: fields}, nil
}

func decodeContainerPorts(prefix string, val lkal.Value) (map[string]ContainerPort, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, fmt.Errorf("work: %s.ports must be a record", prefix)
	}
	if len(rec.Fields) == 0 {
		return nil, nil
	}
	out := make(map[string]ContainerPort, len(rec.Fields))
	for _, fld := range rec.Fields {
		entry, ok := fld.Value.(lkal.Record)
		if !ok {
			return nil, fmt.Errorf("work: %s.ports.%s must be a record", prefix, fld.Key)
		}
		var (
			p       ContainerPort
			hasPort bool
		)
		for _, pf := range entry.Fields {
			switch pf.Key {
			case "containerPort":
				v, ok := pf.Value.(lkal.Int)
				if !ok {
					return nil, fmt.Errorf("work: %s.ports.%s.containerPort must be an int", prefix, fld.Key)
				}
				p.ContainerPort = int64(v)
				hasPort = true
			case "protocol":
				e, ok := pf.Value.(lkal.Enum)
				if !ok {
					return nil, fmt.Errorf("work: %s.ports.%s.protocol must be an enum", prefix, fld.Key)
				}
				switch string(e) {
				case "tcp", "udp":
					p.Protocol = string(e)
				default:
					return nil, fmt.Errorf("work: unknown %s.ports.%s.protocol %q", prefix, fld.Key, string(e))
				}
			case "hostPort":
				v, ok := pf.Value.(lkal.Int)
				if !ok {
					return nil, fmt.Errorf("work: %s.ports.%s.hostPort must be an int", prefix, fld.Key)
				}
				n := int64(v)
				p.HostPort = &n
			case "hostIP":
				s, ok := pf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: %s.ports.%s.hostIP must be a non-empty string", prefix, fld.Key)
				}
				p.HostIP = string(s)
			default:
				return nil, fmt.Errorf("work: unknown %s.ports.%s field %q", prefix, fld.Key, pf.Key)
			}
		}
		if !hasPort {
			return nil, fmt.Errorf("work: %s.ports.%s missing required field containerPort", prefix, fld.Key)
		}
		out[fld.Key] = p
	}
	return out, nil
}

func encodeConditions(conds map[string]Condition) (lkal.Record, error) {
	keys := sortedKeys(conds)
	fields := make([]lkal.Field, 0, len(keys))
	for _, k := range keys {
		c := conds[k]
		switch c.State {
		case "true", "false", "unknown":
		default:
			return lkal.Record{}, fmt.Errorf("work: condition.%s has invalid state %q", k, c.State)
		}
		if c.Reason == "" {
			return lkal.Record{}, fmt.Errorf("work: condition.%s missing required reason", k)
		}
		cf := []lkal.Field{
			{Key: "state", Value: lkal.Enum(c.State)},
			{Key: "reason", Value: lkal.String(c.Reason)},
		}
		if c.Since != "" {
			cf = append(cf, lkal.Field{Key: "since", Value: lkal.String(c.Since)})
		}
		fields = append(fields, lkal.Field{Key: k, Value: lkal.Record{Fields: cf}})
	}
	return lkal.Record{Fields: fields}, nil
}

func decodeConditions(val lkal.Value) (map[string]Condition, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, errors.New("work: status.condition must be a record")
	}
	if len(rec.Fields) == 0 {
		return nil, nil
	}
	out := make(map[string]Condition, len(rec.Fields))
	for _, fld := range rec.Fields {
		cRec, ok := fld.Value.(lkal.Record)
		if !ok {
			return nil, fmt.Errorf("work: status.condition.%s must be a record", fld.Key)
		}
		var (
			c         Condition
			hasState  bool
			hasReason bool
		)
		for _, cf := range cRec.Fields {
			switch cf.Key {
			case "state":
				e, ok := cf.Value.(lkal.Enum)
				if !ok {
					return nil, fmt.Errorf("work: status.condition.%s.state must be an enum", fld.Key)
				}
				switch string(e) {
				case "true", "false", "unknown":
					c.State = string(e)
					hasState = true
				default:
					return nil, fmt.Errorf("work: status.condition.%s has invalid state %q", fld.Key, string(e))
				}
			case "reason":
				s, ok := cf.Value.(lkal.String)
				if !ok || string(s) == "" {
					return nil, fmt.Errorf("work: status.condition.%s.reason must be a non-empty string", fld.Key)
				}
				c.Reason = string(s)
				hasReason = true
			case "since":
				s, ok := cf.Value.(lkal.String)
				if !ok {
					return nil, fmt.Errorf("work: status.condition.%s.since must be a string", fld.Key)
				}
				c.Since = string(s)
			default:
				return nil, fmt.Errorf("work: unknown status.condition.%s field %q", fld.Key, cf.Key)
			}
		}
		if !hasState || !hasReason {
			return nil, fmt.Errorf("work: status.condition.%s requires state and reason", fld.Key)
		}
		out[fld.Key] = c
	}
	return out, nil
}

func encodeStringList(xs []string) lkal.List {
	out := make(lkal.List, len(xs))
	for i, s := range xs {
		out[i] = lkal.String(s)
	}
	return out
}

func decodeStringList(label string, val lkal.Value) ([]string, error) {
	list, ok := val.(lkal.List)
	if !ok {
		return nil, fmt.Errorf("work: %s must be a list", label)
	}
	if len(list) == 0 {
		return nil, nil
	}
	out := make([]string, len(list))
	for i, el := range list {
		s, ok := el.(lkal.String)
		if !ok {
			return nil, fmt.Errorf("work: %s[%d] must be a string", label, i)
		}
		out[i] = string(s)
	}
	return out, nil
}

func encodeStringMap(m map[string]string) lkal.Record {
	keys := sortedKeys(m)
	fields := make([]lkal.Field, len(keys))
	for i, k := range keys {
		fields[i] = lkal.Field{Key: k, Value: lkal.String(m[k])}
	}
	return lkal.Record{Fields: fields}
}

func decodeStringMap(label string, val lkal.Value) (map[string]string, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, fmt.Errorf("work: %s must be a record", label)
	}
	if len(rec.Fields) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(rec.Fields))
	for _, fld := range rec.Fields {
		s, ok := fld.Value.(lkal.String)
		if !ok {
			return nil, fmt.Errorf("work: %s.%s must be a string", label, fld.Key)
		}
		out[fld.Key] = string(s)
	}
	return out, nil
}

func encodeRefMap(m map[string]lkal.Ref) (lkal.Record, error) {
	keys := sortedKeys(m)
	fields := make([]lkal.Field, len(keys))
	for i, k := range keys {
		if len(m[k]) == 0 {
			return lkal.Record{}, fmt.Errorf("work: refs.%s must be a non-empty ref", k)
		}
		fields[i] = lkal.Field{Key: k, Value: slices.Clone(m[k])}
	}
	return lkal.Record{Fields: fields}, nil
}

func decodeRefMap(label string, val lkal.Value) (map[string]lkal.Ref, error) {
	rec, ok := val.(lkal.Record)
	if !ok {
		return nil, fmt.Errorf("work: %s must be a record", label)
	}
	if len(rec.Fields) == 0 {
		return nil, nil
	}
	out := make(map[string]lkal.Ref, len(rec.Fields))
	for _, fld := range rec.Fields {
		r, ok := fld.Value.(lkal.Ref)
		if !ok || len(r) == 0 {
			return nil, fmt.Errorf("work: %s.%s must be a non-empty ref", label, fld.Key)
		}
		out[fld.Key] = slices.Clone(r)
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func recordField(rec lkal.Record, key string) (lkal.Record, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			r, ok := f.Value.(lkal.Record)
			return r, ok
		}
	}
	return lkal.Record{}, false
}

func cloneRecord(rec lkal.Record) lkal.Record {
	if len(rec.Fields) == 0 {
		return lkal.Record{}
	}
	fields := make([]lkal.Field, len(rec.Fields))
	for i, f := range rec.Fields {
		fields[i] = lkal.Field{Key: f.Key, Value: cloneValue(f.Value)}
	}
	return lkal.Record{Fields: fields}
}

func cloneValue(v lkal.Value) lkal.Value {
	switch val := v.(type) {
	case lkal.Record:
		return cloneRecord(val)
	case lkal.List:
		if len(val) == 0 {
			return lkal.List{}
		}
		out := make(lkal.List, len(val))
		for i, el := range val {
			out[i] = cloneValue(el)
		}
		return out
	case lkal.Ref:
		return slices.Clone(val)
	default:
		return v
	}
}
