// Package work defines the minimal workload, unit, secret, and configmap resource
// kind schemas, typed LKAL record codecs, ownership scopes, and pure bridges to
// core/node and core/liveness.
package work

import (
	_ "embed"
	"errors"
	"fmt"
	"slices"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/resource"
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

//go:embed workload.schema.lkal
var workloadSchemaBytes []byte

//go:embed unit.schema.lkal
var unitSchemaBytes []byte

//go:embed secret.schema.lkal
var secretSchemaBytes []byte

//go:embed configmap.schema.lkal
var configmapSchemaBytes []byte

var (
	compiledWorkloadSchema  *resource.KindSchema
	compiledUnitSchema      *resource.KindSchema
	compiledSecretSchema    *resource.KindSchema
	compiledConfigMapSchema *resource.KindSchema
	compiledTemplateSchema  *schema.Schema

	workloadUnitScope  ownership.Scope
	placementUnitScope ownership.Scope
)

func init() {
	var err error
	compiledWorkloadSchema, err = resource.CompileKindSchema("workload.schema.lkal", workloadSchemaBytes)
	if err != nil {
		panic("work: embedded workload.schema.lkal failed to compile: " + err.Error())
	}
	compiledUnitSchema, err = resource.CompileKindSchema("unit.schema.lkal", unitSchemaBytes)
	if err != nil {
		panic("work: embedded unit.schema.lkal failed to compile: " + err.Error())
	}
	compiledSecretSchema, err = resource.CompileKindSchema("secret.schema.lkal", secretSchemaBytes)
	if err != nil {
		panic("work: embedded secret.schema.lkal failed to compile: " + err.Error())
	}
	compiledConfigMapSchema, err = resource.CompileKindSchema("configmap.schema.lkal", configmapSchemaBytes)
	if err != nil {
		panic("work: embedded configmap.schema.lkal failed to compile: " + err.Error())
	}
	compiledTemplateSchema, err = compileTemplateSubschema("unit.schema.lkal", unitSchemaBytes)
	if err != nil {
		panic("work: embedded container-template subschema failed to compile: " + err.Error())
	}

	ownerRule, err := ownership.NewExactRule(ownership.Path{"spec", "owner"}, ownership.PermRegular)
	if err != nil {
		panic("work: build spec/owner rule: " + err.Error())
	}
	templateRule, err := ownership.NewSubtreeRule(ownership.Path{"spec", "template"}, ownership.PermRegular)
	if err != nil {
		panic("work: build spec/template rule: " + err.Error())
	}
	refsRule, err := ownership.NewSubtreeRule(ownership.Path{"spec", "refs"}, ownership.PermRegular)
	if err != nil {
		panic("work: build spec/refs rule: " + err.Error())
	}
	workloadUnitScope = ownership.MustNewScope(ownerRule, templateRule, refsRule)

	placementRule, err := ownership.NewSubtreeRule(ownership.Path{"spec", "placement"}, ownership.PermRegular)
	if err != nil {
		panic("work: build spec/placement rule: " + err.Error())
	}
	placementUnitScope = ownership.MustNewScope(placementRule)
}

func compileTemplateSubschema(name string, unitSrc []byte) (*schema.Schema, error) {
	f, err := lkal.Parse(name, unitSrc)
	if err != nil {
		return nil, err
	}
	defRec, ok := recordField(f.Data(), "def")
	if !ok {
		return nil, errors.New("unit schema missing def block")
	}
	mountDef, ok := recordField(defRec, "mount")
	if !ok {
		return nil, errors.New("unit schema missing def/mount")
	}
	tmplDef, ok := recordField(defRec, "container-template")
	if !ok {
		return nil, errors.New("unit schema missing def/container-template")
	}
	jf, err := lkal.FromJSON([]byte(`{"$lkal":"0.1"}`))
	if err != nil {
		return nil, err
	}
	if err := jf.Set("lkal-schema", lkal.String("0.2")); err != nil {
		return nil, err
	}
	if err := jf.Set("def", lkal.Record{Fields: []lkal.Field{
		{Key: "mount", Value: mountDef},
		{Key: "container-template", Value: tmplDef},
	}}); err != nil {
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
	return schema.Compile("container-template.schema.lkal", jf.Format())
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
// on work.nayutar/unit objects (spec/owner, spec/template/**, spec/refs/**).
func WorkloadUnitScope() ownership.Scope {
	return workloadUnitScope
}

// PlacementUnitScope returns the leaf-path ownership scope for the unit-placement
// controller on work.nayutar/unit objects (spec/placement/**).
func PlacementUnitScope() ownership.Scope {
	return placementUnitScope
}

// Mount aliases node.Mount for single-container mount declarations.
type Mount = node.Mount

// Condition mirrors an envelope status/condition entry.
type Condition struct {
	State  string // "true", "false", or "unknown"
	Reason string
	Since  string
}

// ContainerTemplate is the typed representation of def "container-template".
// Omitted pointer fields and empty Restart allow schema default materialization.
type ContainerTemplate struct {
	Image          string
	Command        []string
	Args           []string
	Env            map[string]string
	Mounts         map[string]Mount
	WorkingDir     string
	Restart        string // "", "never", "onFailure", or "always"
	StopGraceMs    *int64
	BackoffBaseMs  *int64
	BackoffMaxMs   *int64
	BackoffResetMs *int64
}

// Placement is the typed representation of work.nayutar/unit spec/placement.
type Placement struct {
	Node  string
	Epoch int64
}

// WorkloadSpec is the typed representation of work.nayutar/workload spec.
type WorkloadSpec struct {
	Replicas int64
	Template ContainerTemplate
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
	Owner     lkal.Ref
	Template  ContainerTemplate
	Refs      map[string]lkal.Ref
	Placement *Placement
}

// UnitStatus is the typed representation of work.nayutar/unit status.
type UnitStatus struct {
	ObservedGeneration int64
	Conditions         map[string]Condition
	Phase              Phase
	AssignedNode       string
	RestartCount       *int64
	LastExitCode       *int64
}

// SecretSpec is the typed representation of core/secret spec.
type SecretSpec struct {
	Data map[string]string
}

// ConfigMapSpec is the typed representation of core/configmap spec.
type ConfigMapSpec struct {
	Data map[string]string
}

// EncodeContainerTemplate encodes t as a deterministic LKAL record, omitting empty maps
// to avoid K102 nested empty records and omitting unset defaulted fields.
func EncodeContainerTemplate(t ContainerTemplate) (lkal.Record, error) {
	if t.Image == "" {
		return lkal.Record{}, errors.New("work: template image is required")
	}
	fields := []lkal.Field{
		{Key: "image", Value: lkal.String(t.Image)},
	}
	if len(t.Command) > 0 {
		fields = append(fields, lkal.Field{Key: "command", Value: encodeStringList(t.Command)})
	}
	if len(t.Args) > 0 {
		fields = append(fields, lkal.Field{Key: "args", Value: encodeStringList(t.Args)})
	}
	if len(t.Env) > 0 {
		fields = append(fields, lkal.Field{Key: "env", Value: encodeStringMap(t.Env)})
	}
	if len(t.Mounts) > 0 {
		mountKeys := sortedKeys(t.Mounts)
		mountFields := make([]lkal.Field, 0, len(mountKeys))
		for _, k := range mountKeys {
			m := t.Mounts[k]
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
	if t.WorkingDir != "" {
		fields = append(fields, lkal.Field{Key: "workingDir", Value: lkal.String(t.WorkingDir)})
	}
	if t.Restart != "" {
		switch t.Restart {
		case "never", "onFailure", "always":
			fields = append(fields, lkal.Field{Key: "restart", Value: lkal.Enum(t.Restart)})
		default:
			return lkal.Record{}, fmt.Errorf("work: invalid restart policy %q", t.Restart)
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
	return lkal.Record{Fields: fields}, nil
}

// DecodeContainerTemplate decodes a container-template LKAL record into ContainerTemplate.
func DecodeContainerTemplate(rec lkal.Record) (ContainerTemplate, error) {
	var (
		out      ContainerTemplate
		hasImage bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "image":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return ContainerTemplate{}, errors.New("work: template.image must be a non-empty string")
			}
			out.Image = string(s)
			hasImage = true
		case "command":
			sl, err := decodeStringList("template.command", fld.Value)
			if err != nil {
				return ContainerTemplate{}, err
			}
			out.Command = sl
		case "args":
			sl, err := decodeStringList("template.args", fld.Value)
			if err != nil {
				return ContainerTemplate{}, err
			}
			out.Args = sl
		case "env":
			em, err := decodeStringMap("template.env", fld.Value)
			if err != nil {
				return ContainerTemplate{}, err
			}
			out.Env = em
		case "mounts":
			mRec, ok := fld.Value.(lkal.Record)
			if !ok {
				return ContainerTemplate{}, errors.New("work: template.mounts must be a record")
			}
			if len(mRec.Fields) > 0 {
				out.Mounts = make(map[string]Mount, len(mRec.Fields))
				for _, mf := range mRec.Fields {
					entry, ok := mf.Value.(lkal.Record)
					if !ok {
						return ContainerTemplate{}, fmt.Errorf("work: template.mounts.%s must be a record", mf.Key)
					}
					m, err := decodeMount(mf.Key, entry)
					if err != nil {
						return ContainerTemplate{}, err
					}
					out.Mounts[mf.Key] = m
				}
			}
		case "workingDir":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return ContainerTemplate{}, errors.New("work: template.workingDir must be a non-empty string")
			}
			out.WorkingDir = string(s)
		case "restart":
			e, ok := fld.Value.(lkal.Enum)
			if !ok {
				return ContainerTemplate{}, errors.New("work: template.restart must be an enum")
			}
			switch string(e) {
			case "never", "onFailure", "always":
				out.Restart = string(e)
			default:
				return ContainerTemplate{}, fmt.Errorf("work: unknown template.restart %q", string(e))
			}
		case "stopGraceMs":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return ContainerTemplate{}, errors.New("work: template.stopGraceMs must be an int")
			}
			n := int64(v)
			out.StopGraceMs = &n
		case "backoffBaseMs":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return ContainerTemplate{}, errors.New("work: template.backoffBaseMs must be an int")
			}
			n := int64(v)
			out.BackoffBaseMs = &n
		case "backoffMaxMs":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return ContainerTemplate{}, errors.New("work: template.backoffMaxMs must be an int")
			}
			n := int64(v)
			out.BackoffMaxMs = &n
		case "backoffResetMs":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return ContainerTemplate{}, errors.New("work: template.backoffResetMs must be an int")
			}
			n := int64(v)
			out.BackoffResetMs = &n
		default:
			return ContainerTemplate{}, fmt.Errorf("work: unknown template field %q", fld.Key)
		}
	}
	if !hasImage {
		return ContainerTemplate{}, errors.New("work: template missing required field image")
	}
	return out, nil
}

func decodeMount(name string, rec lkal.Record) (Mount, error) {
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
				return Mount{}, fmt.Errorf("work: template.mounts.%s.source must be a non-empty string", name)
			}
			out.Source = string(s)
			hasSrc = true
		case "destination":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return Mount{}, fmt.Errorf("work: template.mounts.%s.destination must be a non-empty string", name)
			}
			out.Destination = string(s)
			hasDest = true
		case "type":
			s, ok := fld.Value.(lkal.String)
			if !ok || string(s) == "" {
				return Mount{}, fmt.Errorf("work: template.mounts.%s.type must be a non-empty string", name)
			}
			out.Type = string(s)
		case "options":
			sl, err := decodeStringList("template.mounts."+name+".options", fld.Value)
			if err != nil {
				return Mount{}, err
			}
			out.Options = sl
		default:
			return Mount{}, fmt.Errorf("work: unknown template.mounts.%s field %q", name, fld.Key)
		}
	}
	if !hasSrc {
		return Mount{}, fmt.Errorf("work: template.mounts.%s missing required field source", name)
	}
	if !hasDest {
		return Mount{}, fmt.Errorf("work: template.mounts.%s missing required field destination", name)
	}
	return out, nil
}

// EncodePlacement encodes p as a work.nayutar/unit spec/placement record.
func EncodePlacement(p Placement) (lkal.Record, error) {
	if !isValidPlacementNodeName(p.Node) {
		return lkal.Record{}, fmt.Errorf("work: invalid placement node %q", p.Node)
	}
	if p.Epoch < 1 {
		return lkal.Record{}, fmt.Errorf("work: placement epoch %d must be >= 1", p.Epoch)
	}
	return lkal.Record{Fields: []lkal.Field{
		{Key: "node", Value: lkal.String(p.Node)},
		{Key: "epoch", Value: lkal.Int(p.Epoch)},
	}}, nil
}

// DecodePlacement decodes a work.nayutar/unit spec/placement record.
func DecodePlacement(rec lkal.Record) (Placement, error) {
	var (
		out      Placement
		hasNode  bool
		hasEpoch bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "node":
			s, ok := fld.Value.(lkal.String)
			if !ok || !isValidPlacementNodeName(string(s)) {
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

// EncodeWorkloadSpec encodes s as a deterministic work.nayutar/workload spec record.
func EncodeWorkloadSpec(s WorkloadSpec) (lkal.Record, error) {
	tmplRec, err := EncodeContainerTemplate(s.Template)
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
			tmpl, err := DecodeContainerTemplate(tRec)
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
	tmplRec, err := EncodeContainerTemplate(s.Template)
	if err != nil {
		return lkal.Record{}, err
	}
	fields := make([]lkal.Field, 0, 4)
	if len(s.Owner) > 0 {
		fields = append(fields, lkal.Field{Key: "owner", Value: slices.Clone(s.Owner)})
	}
	fields = append(fields, lkal.Field{Key: "template", Value: tmplRec})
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
func DecodeUnitSpec(rec lkal.Record) (UnitSpec, error) {
	var (
		out         UnitSpec
		hasTemplate bool
	)
	for _, fld := range rec.Fields {
		switch fld.Key {
		case "owner":
			r, ok := fld.Value.(lkal.Ref)
			if !ok || len(r) == 0 {
				return UnitSpec{}, errors.New("work: unit spec.owner must be a non-empty ref")
			}
			out.Owner = slices.Clone(r)
		case "template":
			tRec, ok := fld.Value.(lkal.Record)
			if !ok {
				return UnitSpec{}, errors.New("work: unit spec.template must be a record")
			}
			tmpl, err := DecodeContainerTemplate(tRec)
			if err != nil {
				return UnitSpec{}, err
			}
			out.Template = tmpl
			hasTemplate = true
		case "refs":
			rm, err := decodeRefMap("unit spec.refs", fld.Value)
			if err != nil {
				return UnitSpec{}, err
			}
			out.Refs = rm
		case "placement":
			pRec, ok := fld.Value.(lkal.Record)
			if !ok {
				return UnitSpec{}, errors.New("work: unit spec.placement must be a record")
			}
			p, err := DecodePlacement(pRec)
			if err != nil {
				return UnitSpec{}, err
			}
			out.Placement = &p
		default:
			return UnitSpec{}, fmt.Errorf("work: unknown unit spec field %q", fld.Key)
		}
	}
	if !hasTemplate {
		return UnitSpec{}, errors.New("work: unit spec missing required field template")
	}
	return out, nil
}

// EncodeUnitStatus encodes s as a deterministic work.nayutar/unit status record.
func EncodeUnitStatus(s UnitStatus) (lkal.Record, error) {
	if s.ObservedGeneration < 0 {
		return lkal.Record{}, fmt.Errorf("work: observedGeneration %d must be >= 0", s.ObservedGeneration)
	}
	fields := make([]lkal.Field, 0, 6)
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
		if !isValidPlacementNodeName(s.AssignedNode) {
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
	return lkal.Record{Fields: fields}, nil
}

// DecodeUnitStatus decodes a work.nayutar/unit status record.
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
			if !ok || !isValidPlacementNodeName(string(s)) {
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
		default:
			return UnitStatus{}, fmt.Errorf("work: unknown unit status field %q", fld.Key)
		}
	}
	return out, nil
}

// EncodeSecretSpec encodes s as a deterministic core/secret spec record.
func EncodeSecretSpec(s SecretSpec) (lkal.Record, error) {
	return encodeDataSpec(s.Data), nil
}

// DecodeSecretSpec decodes a core/secret spec record.
func DecodeSecretSpec(rec lkal.Record) (SecretSpec, error) {
	data, err := decodeDataSpec("secret", rec)
	if err != nil {
		return SecretSpec{}, err
	}
	return SecretSpec{Data: data}, nil
}

// EncodeConfigMapSpec encodes s as a deterministic core/configmap spec record.
func EncodeConfigMapSpec(s ConfigMapSpec) (lkal.Record, error) {
	return encodeDataSpec(s.Data), nil
}

// DecodeConfigMapSpec decodes a core/configmap spec record.
func DecodeConfigMapSpec(rec lkal.Record) (ConfigMapSpec, error) {
	data, err := decodeDataSpec("configmap", rec)
	if err != nil {
		return ConfigMapSpec{}, err
	}
	return ConfigMapSpec{Data: data}, nil
}

func encodeDataSpec(data map[string]string) lkal.Record {
	if len(data) == 0 {
		return lkal.Record{}
	}
	return lkal.Record{Fields: []lkal.Field{
		{Key: "data", Value: encodeStringMap(data)},
	}}
}

func decodeDataSpec(kind string, rec lkal.Record) (map[string]string, error) {
	var out map[string]string
	for _, fld := range rec.Fields {
		if fld.Key != "data" {
			return nil, fmt.Errorf("work: unknown %s spec field %q", kind, fld.Key)
		}
		m, err := decodeStringMap(kind+" spec.data", fld.Value)
		if err != nil {
			return nil, err
		}
		out = m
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
