package k8smap

import (
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func getLKALField(rec lkal.Record, key string) (lkal.Value, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

func getLKALRecord(rec lkal.Record, key string) (lkal.Record, bool) {
	v, ok := getLKALField(rec, key)
	if !ok {
		return lkal.Record{}, false
	}
	r, ok := v.(lkal.Record)
	return r, ok
}

func decodeEnvelope(doc lkal.Record) (envelopeIR, error) {
	for _, f := range doc.Fields {
		if f.Key != "meta" && f.Key != "spec" && f.Key != "status" {
			return envelopeIR{}, &Error{Kind: ErrMalformed, Path: f.Key, Detail: "unexpected top-level field"}
		}
	}
	// Step 1: Identify meta kind and enforce meta/namespace tenant boundary before CheckShape.
	metaVal, hasMeta := getLKALField(doc, "meta")
	if !hasMeta {
		return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta", Detail: "missing required meta record"}
	}
	metaRec, ok := metaVal.(lkal.Record)
	if !ok {
		return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta", Detail: "meta must be a record"}
	}
	if _, hasNS := getLKALField(metaRec, "namespace"); hasNS {
		return envelopeIR{}, &Error{Kind: ErrTenantBoundary, Path: "meta/namespace", Detail: "namespace is forbidden in meta"}
	}

	var (
		group    string
		hasGroup bool
	)
	if gv, ok := getLKALField(metaRec, "group"); ok {
		gs, isStr := gv.(lkal.String)
		if !isStr {
			return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta/group", Detail: "group must be a string"}
		}
		if string(gs) == keyspace.CoreGroup {
			return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta/group", Detail: "core group must be omitted"}
		}
		group = string(gs)
		hasGroup = true
	}
	kv, hasKind := getLKALField(metaRec, "kind")
	if !hasKind {
		return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta/kind", Detail: "missing required kind"}
	}
	ks, isStr := kv.(lkal.String)
	if !isStr {
		return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta/kind", Detail: "kind must be a string"}
	}
	rKind, ok := lookupEnvelopeKind(group, hasGroup, string(ks))
	if !ok {
		return envelopeIR{}, &Error{Kind: ErrUnsupportedKind, Path: "meta/kind", Detail: "unsupported resource kind"}
	}
	nv, hasName := getLKALField(metaRec, "name")
	if !hasName {
		return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta/name", Detail: "missing required name"}
	}
	ns, isStr := nv.(lkal.String)
	if !isStr || !isValidObjectName(rKind, string(ns)) {
		return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta/name", Detail: "invalid object name"}
	}
	if rKind == KindNetworkPolicy && string(ns) == DefaultDenyPolicyName {
		return envelopeIR{}, &Error{Kind: ErrMalformed, Path: "meta/name", Detail: "default-deny-all is reserved for baseline policy"}
	}

	// Step 2: Validate envelope shape and compiled LKAL KindSchema, then complete defaults.
	if err := envelope.CheckShape(doc); err != nil {
		return envelopeIR{}, &Error{Kind: ErrMalformed, Detail: err.Error()}
	}
	if err := validateKindSchema(rKind, doc); err != nil {
		return envelopeIR{}, err
	}
	completed, err := completeKindSchema(rKind, doc)
	if err != nil {
		return envelopeIR{}, err
	}
	if err := validateKindSchema(rKind, completed); err != nil {
		return envelopeIR{}, err
	}

	metaRec, _ = getLKALRecord(completed, "meta")
	meta := extractEnvelopeMeta(rKind, metaRec)
	specRec, hasSpec := getLKALRecord(completed, "spec")
	statusRec, hasStatus := getLKALRecord(completed, "status")

	// Step 3: Extract IR, validate cross-field invariants (ErrMalformed / ErrRefTarget),
	// and reject KRM-unrepresentable or K8s-invalid leaves (ErrUnsupportedFeature).
	var pendingUnsupported *Error
	recordUnsupported := func(e *Error) {
		if pendingUnsupported == nil {
			pendingUnsupported = e
		}
	}

	if rKind == KindWorkload && len(meta.name) > krmLabelValueMaxLength {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "meta/name", Detail: "workload name exceeds 63-byte Kubernetes label value limit"})
	}
	for _, p := range meta.labels {
		if len(p.val) > krmLabelValueMaxLength {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "meta/labels/" + p.key, Detail: "label value exceeds 63-byte Kubernetes limit"})
		}
	}

	ir := envelopeIR{meta: meta}
	switch rKind {
	case KindWorkload:
		ws, err := decodeCompletedWorkloadSpec(specRec, recordUnsupported)
		if err != nil {
			return envelopeIR{}, err
		}
		ir.workloadSpec = &ws
		if hasStatus {
			st := decodeCompletedWorkloadStatus(statusRec, recordUnsupported)
			if hasWorkloadStatusData(st) {
				ir.workloadStatus = &st
			}
		}

	case KindUnit:
		us, err := decodeCompletedUnitSpec(specRec, recordUnsupported)
		if err != nil {
			return envelopeIR{}, err
		}
		ir.unitSpec = &us
		if hasStatus {
			st := decodeCompletedUnitStatus(statusRec, recordUnsupported)
			if hasUnitStatusData(st) {
				ir.unitStatus = &st
			}
		}

	case KindSecret, KindConfigMap:
		if hasSpec {
			ir.dataMap = extractDataSpec(specRec)
		}
		if hasStatus {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status", Detail: "Kubernetes Secret and ConfigMap have no status field"})
		}

	case KindNetworkPolicy:
		nsSpec, err := decodeCompletedNetpolSpec(specRec, recordUnsupported)
		if err != nil {
			return envelopeIR{}, err
		}
		ir.netpolSpec = &nsSpec
		if hasStatus {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status", Detail: "Kubernetes NetworkPolicy has no status field"})
		}
	}

	if pendingUnsupported != nil {
		return envelopeIR{}, pendingUnsupported
	}
	if !refsValidInTenant(completed) {
		return envelopeIR{}, &Error{Kind: ErrRefTarget, Path: "spec", Detail: "invalid or excessive references"}
	}
	return ir, nil
}

func extractEnvelopeMeta(rKind ResourceKind, metaRec lkal.Record) metaIR {
	nameVal, _ := getLKALField(metaRec, "name")
	out := metaIR{
		kind: rKind,
		name: string(nameVal.(lkal.String)),
	}
	if lRec, ok := getLKALRecord(metaRec, "labels"); ok && len(lRec.Fields) > 0 {
		pairs := make([]kvPair, len(lRec.Fields))
		for i, lf := range lRec.Fields {
			pairs[i] = kvPair{key: lf.Key, val: string(lf.Value.(lkal.String))}
		}
		out.labels = pairs
	}
	if uv, ok := getLKALField(metaRec, "uid"); ok {
		out.uid = string(uv.(lkal.String))
		out.hasUID = true
	}
	if genv, ok := getLKALField(metaRec, "generation"); ok {
		out.generation = int64(genv.(lkal.Int))
		out.hasGen = true
	}
	if rv, ok := getLKALField(metaRec, "revision"); ok {
		out.revision = int64(rv.(lkal.Int))
		out.hasRev = true
	}
	return out
}

func decodeCompletedWorkloadSpec(specRec lkal.Record, recordUnsupported func(*Error)) (workloadSpecIR, error) {
	rv, _ := getLKALField(specRec, "replicas")
	tRec, _ := getLKALRecord(specRec, "template")
	tmpl, err := extractCompletedUnitTemplate(tRec, "spec/template", true, recordUnsupported)
	if err != nil {
		return workloadSpecIR{}, err
	}

	var refList []refIR
	if refRec, hasRefs := getLKALRecord(specRec, "refs"); hasRefs && len(refRec.Fields) > 0 {
		var env []kvPair
		if len(tmpl.containers) > 1 {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "spec/refs", Detail: "spec/refs cannot be mapped when multiple containers are present"})
		} else {
			env = tmpl.containers[0].env
		}
		refList, err = decodeCompletedRefsMap(refRec, env, recordUnsupported)
		if err != nil {
			return workloadSpecIR{}, err
		}
	}
	if countDistinctTargets("", false, refList) > refs.MaxTargets {
		return workloadSpecIR{}, &Error{Kind: ErrRefTarget, Path: "spec/refs", Detail: "exceeds 32 distinct reference targets"}
	}
	return workloadSpecIR{
		replicas: int64(rv.(lkal.Int)),
		template: tmpl,
		refs:     refList,
	}, nil
}

func decodeCompletedUnitSpec(specRec lkal.Record, recordUnsupported func(*Error)) (unitSpecIR, error) {
	var (
		owner    string
		hasOwner bool
	)
	if ov, ok := getLKALField(specRec, "owner"); ok {
		parsed, err := refs.Parse(ov.(lkal.Ref))
		if err != nil {
			return unitSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec/owner", Detail: err.Error()}
		}
		if len(parsed.Leaf) != 0 {
			return unitSpecIR{}, &Error{Kind: ErrRefTarget, Path: "spec/owner", Detail: "owner must target workload.work.nayutar without leaf path"}
		}
		owner = parsed.Object.Name
		hasOwner = true
		// Kubernetes v1.37 ObjectMeta.OwnerReferences requires non-empty uid, which Nayutar spec/owner does not carry.
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "spec/owner", Detail: "unit spec/owner cannot synthesize required Kubernetes ownerReferences[].uid"})
	}

	tmpl, err := extractCompletedUnitTemplate(specRec, "spec", false, recordUnsupported)
	if err != nil {
		return unitSpecIR{}, err
	}

	var refList []refIR
	if refRec, hasRefs := getLKALRecord(specRec, "refs"); hasRefs && len(refRec.Fields) > 0 {
		var env []kvPair
		if len(tmpl.containers) > 1 {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "spec/refs", Detail: "spec/refs cannot be mapped when multiple containers are present"})
		} else {
			env = tmpl.containers[0].env
		}
		refList, err = decodeCompletedRefsMap(refRec, env, recordUnsupported)
		if err != nil {
			return unitSpecIR{}, err
		}
	}
	if countDistinctTargets(owner, hasOwner, refList) > refs.MaxTargets {
		return unitSpecIR{}, &Error{Kind: ErrRefTarget, Path: "spec/refs", Detail: "exceeds 32 distinct reference targets"}
	}

	var placement *placementIR
	if pRec, hasP := getLKALRecord(specRec, "placement"); hasP {
		nv, _ := getLKALField(pRec, "node")
		ev, _ := getLKALField(pRec, "epoch")
		epoch := int64(ev.(lkal.Int))
		if epoch != 1 {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "spec/placement/epoch", Detail: "only placement epoch 1 is representable in KRM"})
		}
		if _, hasDevices := getLKALField(pRec, "devices"); hasDevices {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "spec/placement/devices", Detail: "placement devices are not representable in KRM"})
		}
		if _, hasForTopology := getLKALField(pRec, "forTopology"); hasForTopology {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "spec/placement/forTopology", Detail: "placement forTopology is not representable in KRM"})
		}
		placement = &placementIR{node: string(nv.(lkal.String)), epoch: epoch}
	}

	return unitSpecIR{
		owner:     owner,
		hasOwner:  hasOwner,
		template:  tmpl,
		refs:      refList,
		placement: placement,
	}, nil
}

func extractCompletedUnitTemplate(rec lkal.Record, prefix string, requireAlwaysRestart bool, recordUnsupported func(*Error)) (unitTemplateIR, error) {
	if bv, ok := getLKALField(rec, "backoffBaseMs"); ok && int64(bv.(lkal.Int)) != defaultBackoffBaseMs {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: prefix + "/backoffBaseMs", Detail: "non-default backoffBaseMs is not representable in KRM"})
	}
	if bv, ok := getLKALField(rec, "backoffMaxMs"); ok && int64(bv.(lkal.Int)) != defaultBackoffMaxMs {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: prefix + "/backoffMaxMs", Detail: "non-default backoffMaxMs is not representable in KRM"})
	}
	if bv, ok := getLKALField(rec, "backoffResetMs"); ok && int64(bv.(lkal.Int)) != defaultBackoffResetMs {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: prefix + "/backoffResetMs", Detail: "non-default backoffResetMs is not representable in KRM"})
	}

	rcv, _ := getLKALField(rec, "runtimeClass")
	rv, _ := getLKALField(rec, "restart")
	sv, _ := getLKALField(rec, "stopGraceMs")
	runtimeClass := string(rcv.(lkal.String))
	restart := string(rv.(lkal.Enum))
	stopGraceMs := int64(sv.(lkal.Int))

	if requireAlwaysRestart && restart != "always" {
		// Kubernetes v1.37 ValidatePodTemplateSpecForReplicaSet only accepts restartPolicy: Always.
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: prefix + "/restart", Detail: "Kubernetes ReplicaSet only permits restart = .always"})
	}
	if stopGraceMs%1000 != 0 {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: prefix + "/stopGraceMs", Detail: "sub-second stopGraceMs is not representable in KRM"})
	}
	if _, ok := getLKALField(rec, "deviceTopology"); ok {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: prefix + "/deviceTopology", Detail: "deviceTopology is not representable in KRM"})
	}
	if _, ok := getLKALField(rec, "devices"); ok {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: prefix + "/devices", Detail: "devices are not representable in KRM"})
	}

	containersPath := prefix + "/containers"
	cRec, _ := getLKALRecord(rec, "containers")
	es, err := orderedset.Entries(cRec)
	if err != nil {
		return unitTemplateIR{}, &Error{Kind: ErrMalformed, Path: containersPath, Detail: err.Error()}
	}
	volSources := make(map[string]string)
	containers := make([]containerSpecIR, len(es))
	for i, e := range es {
		cPath := containersPath + "/" + e.Key
		wantOrder := orderedset.Step * int64(i+1)
		if e.Order != wantOrder {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: cPath + "/order", Detail: "container orders must be sequential Step=10"})
		}
		containers[i] = extractCompletedContainer(e.Key, cPath, e.Value, volSources, recordUnsupported)
	}

	return unitTemplateIR{
		containers:   containers,
		runtimeClass: runtimeClass,
		restart:      restart,
		stopGraceMs:  stopGraceMs,
	}, nil
}

func extractCompletedContainer(name, cPath string, rec lkal.Record, volSources map[string]string, recordUnsupported func(*Error)) containerSpecIR {
	iv, _ := getLKALField(rec, "image")
	out := containerSpecIR{
		name:  name,
		image: string(iv.(lkal.String)),
	}

	if cv, ok := getLKALField(rec, "command"); ok {
		out.command = extractLKALStringList(cv.(lkal.List))
	}
	if av, ok := getLKALField(rec, "args"); ok {
		out.args = extractLKALStringList(av.(lkal.List))
	}
	if eRec, ok := getLKALRecord(rec, "env"); ok && len(eRec.Fields) > 0 {
		pairs := make([]kvPair, len(eRec.Fields))
		for i, ef := range eRec.Fields {
			val := string(ef.Value.(lkal.String))
			if strings.Contains(val, "$(") {
				recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: cPath + "/env/" + ef.Key, Detail: "env value containing $( has expansion semantics in Kubernetes"})
			}
			pairs[i] = kvPair{key: ef.Key, val: val}
		}
		out.env = pairs
	}
	if mRec, ok := getLKALRecord(rec, "mounts"); ok && len(mRec.Fields) > 0 {
		mounts := make([]mountIR, len(mRec.Fields))
		for i, mf := range mRec.Fields {
			entryRec := mf.Value.(lkal.Record)
			mPath := cPath + "/mounts/" + mf.Key
			m := extractCompletedMount(mPath, mf.Key, entryRec, recordUnsupported)
			if prevSrc, exists := volSources[mf.Key]; exists {
				if prevSrc != m.source {
					recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: mPath + "/source", Detail: "shared mount key has conflicting source paths across containers"})
				}
			} else {
				volSources[mf.Key] = m.source
			}
			mounts[i] = m
		}
		out.mounts = mounts
	}
	if wv, ok := getLKALField(rec, "workingDir"); ok {
		out.workingDir = string(wv.(lkal.String))
		out.hasWorkingDir = true
	}

	return out
}

func extractCompletedMount(path, key string, rec lkal.Record, recordUnsupported func(*Error)) mountIR {
	sv, _ := getLKALField(rec, "source")
	dv, _ := getLKALField(rec, "destination")
	if tv, ok := getLKALField(rec, "type"); ok && string(tv.(lkal.String)) != defaultMountType {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: path + "/type", Detail: "only bind mounts are representable as hostPath"})
	}
	readOnly := false
	if ov, ok := getLKALField(rec, "options"); ok {
		opts := extractLKALStringList(ov.(lkal.List))
		switch len(opts) {
		case 0:
		case 1:
			if opts[0] != "ro" {
				recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: path + "/options", Detail: "only [\"ro\"] mount option is representable in KRM"})
			} else {
				readOnly = true
			}
		default:
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: path + "/options", Detail: "mount options other than [\"ro\"] are not representable in KRM"})
		}
	}
	return mountIR{
		key:         key,
		source:      string(sv.(lkal.String)),
		destination: string(dv.(lkal.String)),
		readOnly:    readOnly,
	}
}

func decodeCompletedRefsMap(refRec lkal.Record, env []kvPair, recordUnsupported func(*Error)) ([]refIR, error) {
	if len(refRec.Fields) == 0 {
		return nil, nil
	}
	envKeys := make(map[string]struct{}, len(env))
	for _, p := range env {
		envKeys[p.key] = struct{}{}
	}
	out := make([]refIR, len(refRec.Fields))
	for i, f := range refRec.Fields {
		parsed, err := refs.Parse(f.Value.(lkal.Ref))
		if err != nil {
			return nil, &Error{Kind: ErrMalformed, Path: "spec/refs/" + f.Key, Detail: err.Error()}
		}
		qkind, err := keyspace.QualifiedKind(parsed.Object.Group, parsed.Object.Kind)
		if err != nil {
			return nil, &Error{Kind: ErrMalformed, Path: "spec/refs/" + f.Key, Detail: err.Error()}
		}
		var tk refTargetKind
		switch qkind {
		case "secret":
			tk = refTargetSecret
		case "configmap":
			tk = refTargetConfigMap
		default:
			return nil, &Error{Kind: ErrRefTarget, Path: "spec/refs/" + f.Key, Detail: "ref target kind must be secret or configmap"}
		}
		entry := refIR{
			key:        f.Key,
			targetKind: tk,
			targetName: parsed.Object.Name,
		}
		if len(parsed.Leaf) > 0 {
			if len(parsed.Leaf) != 3 || parsed.Leaf[0] != "spec" || parsed.Leaf[1] != "data" {
				recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "spec/refs/" + f.Key, Detail: "ref leaf path must be spec/data/<key>"})
			} else {
				if !isDataKey(parsed.Leaf[2]) {
					return nil, &Error{Kind: ErrMalformed, Path: "spec/refs/" + f.Key, Detail: "invalid referenced data key"}
				}
				if _, dup := envKeys[f.Key]; dup {
					return nil, &Error{Kind: ErrMalformed, Path: "spec/refs/" + f.Key, Detail: "leaf ref key collides with container env key"}
				}
				entry.dataKey = parsed.Leaf[2]
				entry.hasDataKey = true
			}
		}
		out[i] = entry
	}
	return out, nil
}

func extractDataSpec(specRec lkal.Record) []kvPair {
	dRec, ok := getLKALRecord(specRec, "data")
	if !ok || len(dRec.Fields) == 0 {
		return nil
	}
	pairs := make([]kvPair, len(dRec.Fields))
	for i, f := range dRec.Fields {
		pairs[i] = kvPair{key: f.Key, val: string(f.Value.(lkal.String))}
	}
	return pairs
}

func decodeCompletedNetpolSpec(specRec lkal.Record, recordUnsupported func(*Error)) (netpolSpecIR, error) {
	iv, _ := getLKALField(specRec, "intraTenant")
	intra := netpol.IntraTenantMode(iv.(lkal.Enum))

	var rules []netpolRuleIR
	if rRec, ok := getLKALRecord(specRec, "rules"); ok && len(rRec.Fields) > 0 {
		es, err := orderedset.Entries(rRec)
		if err != nil {
			return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec/rules", Detail: err.Error()}
		}
		rules = make([]netpolRuleIR, len(es))
		for i, e := range es {
			rule, err := decodeCompletedNetpolRule(e.Key, e.Value, recordUnsupported)
			if err != nil {
				return netpolSpecIR{}, err
			}
			rules[i] = rule
		}
		if err := checkCanonicalNetpolRules(rules, es); err != nil {
			recordUnsupported(err.(*Error))
		}
	}

	return netpolSpecIR{
		intraTenant: intra,
		rules:       rules,
	}, nil
}

func decodeCompletedNetpolRule(key string, rec lkal.Record, recordUnsupported func(*Error)) (netpolRuleIR, error) {
	rulePath := "spec/rules/" + key
	dv, _ := getLKALField(rec, "direction")
	dir := netpol.Direction(dv.(lkal.Enum))

	ptVal, hasPT := getLKALField(rec, "peerTenant")
	pcVal, hasPC := getLKALField(rec, "peerCIDR")
	if hasPT == hasPC {
		return netpolRuleIR{}, &Error{Kind: ErrMalformed, Path: rulePath, Detail: "rule must specify exactly one of peerTenant or peerCIDR"}
	}

	pv, _ := getLKALField(rec, "protocol")
	proto := netpol.RuleProto(pv.(lkal.Enum))

	out := netpolRuleIR{
		key:       key,
		direction: dir,
		protocol:  proto,
	}
	if hasPT {
		out.peerTenant = string(ptVal.(lkal.String))
	} else {
		pcs := string(pcVal.(lkal.String))
		if _, ok := parseCIDR(pcs); !ok {
			return netpolRuleIR{}, &Error{Kind: ErrMalformed, Path: rulePath + "/peerCIDR", Detail: "invalid canonical CIDR"}
		}
		out.isCIDR = true
		out.peerCIDR = pcs
	}

	if prRec, ok := getLKALRecord(rec, "ports"); ok {
		minV, _ := getLKALField(prRec, "min")
		maxV, _ := getLKALField(prRec, "max")
		minN := int64(minV.(lkal.Int))
		maxN := int64(maxV.(lkal.Int))
		if minN > maxN {
			return netpolRuleIR{}, &Error{Kind: ErrMalformed, Path: rulePath + "/ports", Detail: "ports min must be <= max"}
		}
		if proto != netpol.RuleProtoTCP && proto != netpol.RuleProtoUDP {
			return netpolRuleIR{}, &Error{Kind: ErrMalformed, Path: rulePath + "/ports", Detail: "ports require tcp or udp protocol"}
		}
		out.ports = &portRangeIR{min: minN, max: maxN}
	}

	if proto == netpol.RuleProtoICMP {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: rulePath + "/protocol", Detail: "ICMP is not representable in KRM NetworkPolicy"})
	}
	return out, nil
}

func decodeCompletedWorkloadStatus(stRec lkal.Record, recordUnsupported func(*Error)) workloadStatusIR {
	var out workloadStatusIR
	if ov, ok := getLKALField(stRec, "observedGeneration"); ok {
		out.observedGen = int64(ov.(lkal.Int))
		out.hasObsGen = true
	}
	if cRec, ok := getLKALRecord(stRec, "condition"); ok {
		out.conditions = extractEnvelopeConditions(cRec)
	}
	if _, ok := getLKALField(stRec, "desiredUnits"); ok {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/desiredUnits", Detail: "workload status/desiredUnits has no KRM status equivalent"})
	}
	if cv, ok := getLKALField(stRec, "currentUnits"); ok {
		out.currentUnits = int64(cv.(lkal.Int))
		out.hasCurrent = true
	}
	if rv, ok := getLKALField(stRec, "readyUnits"); ok {
		out.readyUnits = int64(rv.(lkal.Int))
		out.hasReady = true
	}
	return out
}

func allContainersZeroExited(cs []containerStatusIR) bool {
	if len(cs) == 0 {
		return false
	}
	for _, c := range cs {
		if c.state != "exited" || !c.hasLastExit || c.lastExitCode != 0 {
			return false
		}
	}
	return true
}

func decodeCompletedUnitStatus(stRec lkal.Record, recordUnsupported func(*Error)) unitStatusIR {
	var out unitStatusIR
	if ov, ok := getLKALField(stRec, "observedGeneration"); ok {
		out.observedGen = int64(ov.(lkal.Int))
		out.hasObsGen = true
	}
	if cRec, ok := getLKALRecord(stRec, "condition"); ok {
		out.conditions = extractEnvelopeConditions(cRec)
	}
	if pv, ok := getLKALField(stRec, "phase"); ok {
		phase := string(pv.(lkal.Enum))
		if phase == "stopped" {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/phase", Detail: "unit status/phase .stopped has no KRM Pod phase equivalent"})
		} else {
			out.phase = phase
			out.hasPhase = true
		}
	}
	if _, ok := getLKALField(stRec, "assignedNode"); ok {
		recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/assignedNode", Detail: "unit status/assignedNode has no KRM Pod status equivalent"})
	}
	if rv, ok := getLKALField(stRec, "restartCount"); ok {
		out.restartCount = int64(rv.(lkal.Int))
		out.hasRestart = true
	}
	if lv, ok := getLKALField(stRec, "lastExitCode"); ok {
		out.lastExitCode = int64(lv.(lkal.Int))
		out.hasLastExit = true
	}
	if cRec, ok := getLKALRecord(stRec, "containers"); ok && len(cRec.Fields) > 0 {
		if len(cRec.Fields) > work.MaxContainers {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/containers", Detail: "status/containers exceeds 32 containers"})
		}
		csList := make([]containerStatusIR, len(cRec.Fields))
		for i, cf := range cRec.Fields {
			entryRec := cf.Value.(lkal.Record)
			sv, _ := getLKALField(entryRec, "state")
			cs := containerStatusIR{
				name:  cf.Key,
				state: string(sv.(lkal.Enum)),
			}
			if lv, ok := getLKALField(entryRec, "lastExitCode"); ok {
				cs.lastExitCode = int64(lv.(lkal.Int))
				cs.hasLastExit = true
			}
			if cs.state == "exited" && !cs.hasLastExit {
				recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/containers/" + cf.Key, Detail: "exited container status without lastExitCode cannot be represented in KRM"})
			}
			csList[i] = cs
		}
		out.containers = csList
	}

	switch len(out.containers) {
	case 0:
		if out.hasRestart {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/restartCount", Detail: "unit status/restartCount requires status/containers in KRM"})
		}
		if out.hasLastExit {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/lastExitCode", Detail: "unit status/lastExitCode requires status/containers in KRM"})
		}
	case 1:
		c := out.containers[0]
		if out.hasLastExit != c.hasLastExit || (out.hasLastExit && out.lastExitCode != c.lastExitCode) {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/lastExitCode", Detail: "unit status/lastExitCode must match single container status lastExitCode"})
		}
	default:
		allZeroExited := out.hasPhase && out.phase == "succeeded" && allContainersZeroExited(out.containers)
		if out.hasLastExit != allZeroExited || (out.hasLastExit && out.lastExitCode != 0) {
			recordUnsupported(&Error{Kind: ErrUnsupportedFeature, Path: "status/lastExitCode", Detail: "multi-container unit status/lastExitCode is only representable as 0 when phase is .succeeded and all containers exited with 0"})
		}
	}
	return out
}

func extractEnvelopeConditions(cRec lkal.Record) []condIR {
	if len(cRec.Fields) == 0 {
		return nil
	}
	out := make([]condIR, len(cRec.Fields))
	for i, cf := range cRec.Fields {
		entryRec := cf.Value.(lkal.Record)
		sv, _ := getLKALField(entryRec, "state")
		rv, _ := getLKALField(entryRec, "reason")
		c := condIR{
			condType: cf.Key,
			state:    string(sv.(lkal.Enum)),
			reason:   string(rv.(lkal.String)),
		}
		if snc, ok := getLKALField(entryRec, "since"); ok {
			c.since = string(snc.(lkal.String))
			c.hasSince = true
		}
		out[i] = c
	}
	return out
}

func extractLKALStringList(list lkal.List) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	for i, elem := range list {
		out[i] = string(elem.(lkal.String))
	}
	return out
}

func hasWorkloadStatusData(st workloadStatusIR) bool {
	return st.hasObsGen || len(st.conditions) > 0 || st.hasCurrent || st.hasReady
}

func hasUnitStatusData(st unitStatusIR) bool {
	return st.hasObsGen || len(st.conditions) > 0 || st.hasPhase || st.hasRestart || st.hasLastExit || len(st.containers) > 0
}

// encodeEnvelope renders ir as a deterministic LKAL envelope with sorted record fields
// (and orderedset.FromKeyedSlice for networkpolicy spec/rules).
func encodeEnvelope(ir envelopeIR) lkal.Record {
	topFields := make([]lkal.Field, 0, 3)
	topFields = append(topFields, lkal.Field{Key: "meta", Value: encodeEnvelopeMeta(ir.meta)})

	switch ir.meta.kind {
	case KindWorkload:
		topFields = append(topFields, lkal.Field{Key: "spec", Value: encodeWorkloadSpec(*ir.workloadSpec)})
		if ir.workloadStatus != nil && hasWorkloadStatusData(*ir.workloadStatus) {
			topFields = append(topFields, lkal.Field{Key: "status", Value: encodeWorkloadStatus(*ir.workloadStatus)})
		}
	case KindUnit:
		topFields = append(topFields, lkal.Field{Key: "spec", Value: encodeUnitSpec(*ir.unitSpec)})
		if ir.unitStatus != nil && hasUnitStatusData(*ir.unitStatus) {
			topFields = append(topFields, lkal.Field{Key: "status", Value: encodeUnitStatus(*ir.unitStatus)})
		}
	case KindSecret, KindConfigMap:
		if len(ir.dataMap) > 0 {
			topFields = append(topFields, lkal.Field{Key: "spec", Value: lkal.Record{
				Fields: []lkal.Field{{Key: "data", Value: encodeKVRecord(ir.dataMap)}},
			}})
		}
	case KindNetworkPolicy:
		topFields = append(topFields, lkal.Field{Key: "spec", Value: encodeNetpolSpec(*ir.netpolSpec)})
	}

	return lkal.Record{Fields: topFields}
}

func encodeEnvelopeMeta(m metaIR) lkal.Record {
	// Emit in canonical strLt order: generation < group < kind < labels < name < revision < uid.
	fields := make([]lkal.Field, 0, 7)
	if m.hasGen {
		fields = append(fields, lkal.Field{Key: "generation", Value: lkal.Int(m.generation)})
	}
	if g, hasGroup := kindGroup(m.kind); hasGroup {
		fields = append(fields, lkal.Field{Key: "group", Value: lkal.String(g)})
	}
	fields = append(fields, lkal.Field{Key: "kind", Value: lkal.String(kindName(m.kind))})
	if len(m.labels) > 0 {
		fields = append(fields, lkal.Field{Key: "labels", Value: encodeKVRecord(m.labels)})
	}
	fields = append(fields, lkal.Field{Key: "name", Value: lkal.String(m.name)})
	if m.hasRev {
		fields = append(fields, lkal.Field{Key: "revision", Value: lkal.Int(m.revision)})
	}
	if m.hasUID {
		fields = append(fields, lkal.Field{Key: "uid", Value: lkal.String(m.uid)})
	}
	return lkal.Record{Fields: fields}
}

func encodeKVRecord(pairs []kvPair) lkal.Record {
	sorted := slices.Clone(pairs)
	slices.SortFunc(sorted, func(a, b kvPair) int {
		return strings.Compare(a.key, b.key)
	})
	fields := make([]lkal.Field, len(sorted))
	for i, p := range sorted {
		fields[i] = lkal.Field{Key: p.key, Value: lkal.String(p.val)}
	}
	return lkal.Record{Fields: fields}
}

func encodeStringListLKAL(xs []string) lkal.List {
	out := make(lkal.List, len(xs))
	for i, s := range xs {
		out[i] = lkal.String(s)
	}
	return out
}

func encodeEnvelopeContainers(containers []containerSpecIR) lkal.Record {
	keyed := make([]lkal.Record, len(containers))
	for i, c := range containers {
		// args < command < env < image < mounts < name < workingDir
		fields := make([]lkal.Field, 0, 7)
		if len(c.args) > 0 {
			fields = append(fields, lkal.Field{Key: "args", Value: encodeStringListLKAL(c.args)})
		}
		if len(c.command) > 0 {
			fields = append(fields, lkal.Field{Key: "command", Value: encodeStringListLKAL(c.command)})
		}
		if len(c.env) > 0 {
			fields = append(fields, lkal.Field{Key: "env", Value: encodeKVRecord(c.env)})
		}
		fields = append(fields, lkal.Field{Key: "image", Value: lkal.String(c.image)})
		if len(c.mounts) > 0 {
			sorted := slices.Clone(c.mounts)
			slices.SortFunc(sorted, func(a, b mountIR) int {
				return strings.Compare(a.key, b.key)
			})
			mFields := make([]lkal.Field, len(sorted))
			for j, m := range sorted {
				// destination < options < source
				ef := make([]lkal.Field, 0, 3)
				ef = append(ef, lkal.Field{Key: "destination", Value: lkal.String(m.destination)})
				if m.readOnly {
					ef = append(ef, lkal.Field{Key: "options", Value: lkal.List{lkal.String("ro")}})
				}
				ef = append(ef, lkal.Field{Key: "source", Value: lkal.String(m.source)})
				mFields[j] = lkal.Field{Key: m.key, Value: lkal.Record{Fields: ef}}
			}
			fields = append(fields, lkal.Field{Key: "mounts", Value: lkal.Record{Fields: mFields}})
		}
		fields = append(fields, lkal.Field{Key: "name", Value: lkal.String(c.name)})
		if c.hasWorkingDir {
			fields = append(fields, lkal.Field{Key: "workingDir", Value: lkal.String(c.workingDir)})
		}
		keyed[i] = lkal.Record{Fields: fields}
	}
	containersRec, err := orderedset.FromKeyedSlice(keyed, "name")
	if err != nil {
		panic("k8smap: internal error building containers orderedset: " + err.Error())
	}
	return containersRec
}

func encodeEnvelopeUnitTemplate(t unitTemplateIR) lkal.Record {
	// containers < restart < runtimeClass < stopGraceMs
	return lkal.Record{
		Fields: []lkal.Field{
			{Key: "containers", Value: encodeEnvelopeContainers(t.containers)},
			{Key: "restart", Value: lkal.Enum(t.restart)},
			{Key: "runtimeClass", Value: lkal.String(t.runtimeClass)},
			{Key: "stopGraceMs", Value: lkal.Int(t.stopGraceMs)},
		},
	}
}

func encodeEnvelopeRefsMap(refList []refIR) lkal.Record {
	sorted := slices.Clone(refList)
	slices.SortFunc(sorted, func(a, b refIR) int {
		return strings.Compare(a.key, b.key)
	})
	fields := make([]lkal.Field, len(sorted))
	for i, r := range sorted {
		var segs lkal.Ref
		if r.hasDataKey {
			segs = lkal.Ref{r.targetKind.qkind(), r.targetName, "spec", "data", r.dataKey}
		} else {
			segs = lkal.Ref{r.targetKind.qkind(), r.targetName}
		}
		fields[i] = lkal.Field{Key: r.key, Value: segs}
	}
	return lkal.Record{Fields: fields}
}

func encodeWorkloadSpec(s workloadSpecIR) lkal.Record {
	// refs < replicas < template
	fields := make([]lkal.Field, 0, 3)
	if len(s.refs) > 0 {
		fields = append(fields, lkal.Field{Key: "refs", Value: encodeEnvelopeRefsMap(s.refs)})
	}
	fields = append(fields,
		lkal.Field{Key: "replicas", Value: lkal.Int(s.replicas)},
		lkal.Field{Key: "template", Value: encodeEnvelopeUnitTemplate(s.template)},
	)
	return lkal.Record{Fields: fields}
}

func encodeUnitSpec(s unitSpecIR) lkal.Record {
	// containers < owner < placement < refs < restart < runtimeClass < stopGraceMs
	fields := make([]lkal.Field, 0, 7)
	fields = append(fields, lkal.Field{Key: "containers", Value: encodeEnvelopeContainers(s.template.containers)})
	if s.hasOwner {
		fields = append(fields, lkal.Field{Key: "owner", Value: lkal.Ref{"workload.work.nayutar", s.owner}})
	}
	if s.placement != nil {
		fields = append(fields, lkal.Field{Key: "placement", Value: lkal.Record{
			Fields: []lkal.Field{
				{Key: "epoch", Value: lkal.Int(s.placement.epoch)},
				{Key: "node", Value: lkal.String(s.placement.node)},
			},
		}})
	}
	if len(s.refs) > 0 {
		fields = append(fields, lkal.Field{Key: "refs", Value: encodeEnvelopeRefsMap(s.refs)})
	}
	fields = append(fields,
		lkal.Field{Key: "restart", Value: lkal.Enum(s.template.restart)},
		lkal.Field{Key: "runtimeClass", Value: lkal.String(s.template.runtimeClass)},
		lkal.Field{Key: "stopGraceMs", Value: lkal.Int(s.template.stopGraceMs)},
	)
	return lkal.Record{Fields: fields}
}

func encodeNetpolSpec(s netpolSpecIR) lkal.Record {
	// intraTenant < rules
	fields := make([]lkal.Field, 0, 2)
	fields = append(fields, lkal.Field{Key: "intraTenant", Value: lkal.Enum(s.intraTenant)})
	if len(s.rules) > 0 {
		keyed := make([]lkal.Record, len(s.rules))
		for i, r := range s.rules {
			rf := make([]lkal.Field, 0, 5)
			rf = append(rf,
				lkal.Field{Key: "name", Value: lkal.String(r.key)},
				lkal.Field{Key: "direction", Value: lkal.Enum(r.direction)},
			)
			if r.isCIDR {
				rf = append(rf, lkal.Field{Key: "peerCIDR", Value: lkal.String(r.peerCIDR)})
			} else {
				rf = append(rf, lkal.Field{Key: "peerTenant", Value: lkal.String(r.peerTenant)})
			}
			if r.ports != nil {
				rf = append(rf, lkal.Field{Key: "ports", Value: lkal.Record{
					Fields: []lkal.Field{
						{Key: "max", Value: lkal.Int(r.ports.max)},
						{Key: "min", Value: lkal.Int(r.ports.min)},
					},
				}})
			}
			rf = append(rf, lkal.Field{Key: "protocol", Value: lkal.Enum(r.protocol)})
			keyed[i] = lkal.Record{Fields: rf}
		}
		rulesRec, err := orderedset.FromKeyedSlice(keyed, "name")
		if err != nil {
			panic("k8smap: internal error building netpol orderedset: " + err.Error())
		}
		fields = append(fields, lkal.Field{Key: "rules", Value: rulesRec})
	}
	return lkal.Record{Fields: fields}
}

func encodeEnvelopeConditions(conds []condIR) lkal.Record {
	sorted := slices.Clone(conds)
	slices.SortFunc(sorted, func(a, b condIR) int {
		return strings.Compare(a.condType, b.condType)
	})
	fields := make([]lkal.Field, len(sorted))
	for i, c := range sorted {
		// reason < since < state
		cf := make([]lkal.Field, 0, 3)
		cf = append(cf, lkal.Field{Key: "reason", Value: lkal.String(c.reason)})
		if c.hasSince {
			cf = append(cf, lkal.Field{Key: "since", Value: lkal.String(c.since)})
		}
		cf = append(cf, lkal.Field{Key: "state", Value: lkal.Enum(c.state)})
		fields[i] = lkal.Field{Key: c.condType, Value: lkal.Record{Fields: cf}}
	}
	return lkal.Record{Fields: fields}
}

func encodeWorkloadStatus(s workloadStatusIR) lkal.Record {
	// condition < currentUnits < observedGeneration < readyUnits
	fields := make([]lkal.Field, 0, 4)
	if len(s.conditions) > 0 {
		fields = append(fields, lkal.Field{Key: "condition", Value: encodeEnvelopeConditions(s.conditions)})
	}
	if s.hasCurrent {
		fields = append(fields, lkal.Field{Key: "currentUnits", Value: lkal.Int(s.currentUnits)})
	}
	if s.hasObsGen {
		fields = append(fields, lkal.Field{Key: "observedGeneration", Value: lkal.Int(s.observedGen)})
	}
	if s.hasReady {
		fields = append(fields, lkal.Field{Key: "readyUnits", Value: lkal.Int(s.readyUnits)})
	}
	return lkal.Record{Fields: fields}
}

func encodeEnvelopeContainerStatuses(cs []containerStatusIR) lkal.Record {
	sorted := slices.Clone(cs)
	slices.SortFunc(sorted, func(a, b containerStatusIR) int {
		return strings.Compare(a.name, b.name)
	})
	fields := make([]lkal.Field, len(sorted))
	for i, c := range sorted {
		// lastExitCode < state
		cf := make([]lkal.Field, 0, 2)
		if c.hasLastExit {
			cf = append(cf, lkal.Field{Key: "lastExitCode", Value: lkal.Int(c.lastExitCode)})
		}
		cf = append(cf, lkal.Field{Key: "state", Value: lkal.Enum(c.state)})
		fields[i] = lkal.Field{Key: c.name, Value: lkal.Record{Fields: cf}}
	}
	return lkal.Record{Fields: fields}
}

func encodeUnitStatus(s unitStatusIR) lkal.Record {
	// condition < containers < lastExitCode < observedGeneration < phase < restartCount
	fields := make([]lkal.Field, 0, 6)
	if len(s.conditions) > 0 {
		fields = append(fields, lkal.Field{Key: "condition", Value: encodeEnvelopeConditions(s.conditions)})
	}
	if len(s.containers) > 0 {
		fields = append(fields, lkal.Field{Key: "containers", Value: encodeEnvelopeContainerStatuses(s.containers)})
	}
	if s.hasLastExit {
		fields = append(fields, lkal.Field{Key: "lastExitCode", Value: lkal.Int(s.lastExitCode)})
	}
	if s.hasObsGen {
		fields = append(fields, lkal.Field{Key: "observedGeneration", Value: lkal.Int(s.observedGen)})
	}
	if s.hasPhase {
		fields = append(fields, lkal.Field{Key: "phase", Value: lkal.Enum(s.phase)})
	}
	if s.hasRestart {
		fields = append(fields, lkal.Field{Key: "restartCount", Value: lkal.Int(s.restartCount)})
	}
	return lkal.Record{Fields: fields}
}
