package k8smap

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/work"
)

// ToKRM converts a Nayutar LKAL envelope under tenant into its Kubernetes v1.37 KRM
// plain-JSON representation. For net.nayutar/networkpolicy it also emits the explicit
// baseline default-deny-all NetworkPolicy separated from Primary.
func ToKRM(tenant string, doc lkal.Record) (ToKRMResult, error) {
	if !uniqueLKALValue(doc) {
		return ToKRMResult{}, &Error{Kind: ErrMalformed, Detail: "duplicate key or invalid LKAL value"}
	}
	if !isValidTenantName(tenant) {
		return ToKRMResult{}, &Error{Kind: ErrTenantBoundary, Path: "tenant", Detail: "invalid tenant label"}
	}
	canon := CanonRecord(doc)
	ir, err := decodeEnvelope(canon)
	if err != nil {
		return ToKRMResult{}, err
	}
	return encodeKRM(tenant, ir), nil
}

// FromKRM converts a Kubernetes v1.37 KRM plain-JSON object into an external tenant
// identifier and a validated Nayutar LKAL envelope.
func FromKRM(mode Mode, krm KrmObject) (FromKRMResult, error) {
	if !KrmUnique(krm) {
		return FromKRMResult{}, &Error{Kind: ErrMalformed, Detail: "duplicate key or invalid KRM value"}
	}
	canon := CanonKrmObject(krm)
	tenant, ir, dropped, err := decodeKRM(mode, canon)
	if err != nil {
		return FromKRMResult{}, err
	}
	doc := encodeEnvelope(ir)
	if !isValidTenantName(tenant) {
		return FromKRMResult{}, &Error{Kind: ErrTenantBoundary, Path: "metadata.namespace", Detail: "invalid tenant"}
	}
	if err := envelope.CheckShape(doc); err != nil {
		return FromKRMResult{}, &Error{Kind: ErrMalformed, Detail: err.Error()}
	}
	if err := validateKindSchema(ir.meta.kind, doc); err != nil {
		return FromKRMResult{}, err
	}
	if !refsValidInTenant(doc) {
		return FromKRMResult{}, &Error{Kind: ErrRefTarget, Path: "spec", Detail: "invalid references"}
	}
	return FromKRMResult{
		Tenant:        tenant,
		Doc:           doc,
		DroppedFields: sortStringsUnique(dropped),
	}, nil
}

func checkExtraKrmFields(mode Mode, obj KrmObject, prefix string, allowed []string, dropped *[]string) error {
	for _, f := range obj.Fields {
		if slices.Contains(allowed, f.Key) {
			continue
		}
		path := f.Key
		if prefix != "" {
			path = prefix + "." + f.Key
		}
		if mode == ModeStrict {
			return &Error{Kind: ErrUnsupportedFeature, Path: path, Detail: "unsupported KRM field"}
		}
		*dropped = append(*dropped, path)
	}
	return nil
}

func decodeKRM(mode Mode, top KrmObject) (string, envelopeIR, []string, error) {
	apiVerVal, hasAPI := top.Get("apiVersion")
	if !hasAPI {
		return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "apiVersion", Detail: "missing required apiVersion"}
	}
	apiVer, isStr := apiVerVal.(KrmString)
	if !isStr {
		return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "apiVersion", Detail: "apiVersion must be a string"}
	}
	kindVal, hasKind := top.Get("kind")
	if !hasKind {
		return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "kind", Detail: "missing required kind"}
	}
	kindStr, isStr := kindVal.(KrmString)
	if !isStr {
		return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "kind", Detail: "kind must be a string"}
	}
	rKind, ok := lookupKrmKind(string(apiVer), string(kindStr))
	if !ok {
		return "", envelopeIR{}, nil, &Error{Kind: ErrUnsupportedKind, Path: "kind", Detail: "unsupported apiVersion/kind"}
	}

	metaVal, hasMeta := top.Get("metadata")
	if !hasMeta {
		return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "metadata", Detail: "missing required metadata"}
	}
	metaObj, isObj := metaVal.(KrmObject)
	if !isObj {
		return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "metadata", Detail: "metadata must be an object"}
	}

	var dropped []string
	tenant, meta, owner, hasOwner, err := decodeKrmMetadata(mode, rKind, metaObj, &dropped)
	if err != nil {
		return "", envelopeIR{}, nil, err
	}

	var allowedTop []string
	switch rKind {
	case KindSecret, KindConfigMap:
		allowedTop = []string{"apiVersion", "data", "kind", "metadata"}
	case KindNetworkPolicy:
		allowedTop = []string{"apiVersion", "kind", "metadata", "spec"}
	default:
		allowedTop = []string{"apiVersion", "kind", "metadata", "spec", "status"}
	}
	if err := checkExtraKrmFields(mode, top, "", allowedTop, &dropped); err != nil {
		return "", envelopeIR{}, nil, err
	}

	ir := envelopeIR{meta: meta}
	switch rKind {
	case KindWorkload:
		specVal, hasSpec := top.Get("spec")
		if !hasSpec {
			return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "spec", Detail: "ReplicaSet requires spec"}
		}
		specObj, isObj := specVal.(KrmObject)
		if !isObj {
			return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "spec", Detail: "spec must be an object"}
		}
		ws, err := decodeKrmReplicaSetSpec(mode, tenant, meta.name, specObj, &dropped)
		if err != nil {
			return "", envelopeIR{}, nil, err
		}
		ir.workloadSpec = &ws
		if stVal, hasSt := top.Get("status"); hasSt {
			stObj, isObj := stVal.(KrmObject)
			if !isObj {
				return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "status", Detail: "status must be an object"}
			}
			st, err := decodeKrmReplicaSetStatus(mode, stObj, &dropped)
			if err != nil {
				return "", envelopeIR{}, nil, err
			}
			if hasWorkloadStatusData(st) {
				ir.workloadStatus = &st
			}
		}

	case KindUnit:
		specVal, hasSpec := top.Get("spec")
		if !hasSpec {
			return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "spec", Detail: "Pod requires spec"}
		}
		specObj, isObj := specVal.(KrmObject)
		if !isObj {
			return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "spec", Detail: "spec must be an object"}
		}
		tmpl, refList, placement, err := decodeKrmPodSpec(mode, "spec", true, false, specObj, &dropped)
		if err != nil {
			return "", envelopeIR{}, nil, err
		}
		if countDistinctTargets(owner, hasOwner, refList) > refs.MaxTargets {
			return "", envelopeIR{}, nil, &Error{Kind: ErrRefTarget, Path: "spec", Detail: "exceeds 32 distinct reference targets"}
		}
		ir.unitSpec = &unitSpecIR{
			owner:     owner,
			hasOwner:  hasOwner,
			template:  tmpl,
			refs:      refList,
			placement: placement,
		}
		if stVal, hasSt := top.Get("status"); hasSt {
			stObj, isObj := stVal.(KrmObject)
			if !isObj {
				return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "status", Detail: "status must be an object"}
			}
			st, err := decodeKrmPodStatus(mode, stObj, &dropped)
			if err != nil {
				return "", envelopeIR{}, nil, err
			}
			if hasUnitStatusData(st) {
				ir.unitStatus = &st
			}
		}

	case KindSecret:
		if dv, hasData := top.Get("data"); hasData {
			dObj, isObj := dv.(KrmObject)
			if !isObj {
				return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "data", Detail: "data must be an object"}
			}
			pairs, err := decodeKrmSecretDataMap(mode, dObj, &dropped)
			if err != nil {
				return "", envelopeIR{}, nil, err
			}
			ir.dataMap = pairs
		}

	case KindConfigMap:
		if dv, hasData := top.Get("data"); hasData {
			dObj, isObj := dv.(KrmObject)
			if !isObj {
				return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "data", Detail: "data must be an object"}
			}
			pairs, err := decodeKrmConfigMapDataMap(dObj)
			if err != nil {
				return "", envelopeIR{}, nil, err
			}
			ir.dataMap = pairs
		}

	case KindNetworkPolicy:
		specVal, hasSpec := top.Get("spec")
		if !hasSpec {
			return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "spec", Detail: "NetworkPolicy requires spec"}
		}
		specObj, isObj := specVal.(KrmObject)
		if !isObj {
			return "", envelopeIR{}, nil, &Error{Kind: ErrMalformed, Path: "spec", Detail: "spec must be an object"}
		}
		ns, err := decodeKrmNetpolSpec(mode, specObj, &dropped)
		if err != nil {
			return "", envelopeIR{}, nil, err
		}
		ir.netpolSpec = &ns
	}

	return tenant, ir, dropped, nil
}

func decodeKrmMetadata(mode Mode, rKind ResourceKind, metaObj KrmObject, dropped *[]string) (string, metaIR, string, bool, error) {
	nsVal, hasNS := metaObj.Get("namespace")
	if !hasNS {
		return "", metaIR{}, "", false, &Error{Kind: ErrTenantBoundary, Path: "metadata.namespace", Detail: "missing required namespace"}
	}
	nsStr, isStr := nsVal.(KrmString)
	if !isStr || !isValidTenantName(string(nsStr)) {
		return "", metaIR{}, "", false, &Error{Kind: ErrTenantBoundary, Path: "metadata.namespace", Detail: "namespace must be a valid RFC 1123 tenant label"}
	}
	tenant := string(nsStr)

	nameVal, hasName := metaObj.Get("name")
	if !hasName {
		return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.name", Detail: "missing required name"}
	}
	nameStr, isStr := nameVal.(KrmString)
	if !isStr || !isValidObjectName(rKind, string(nameStr)) {
		return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.name", Detail: "invalid object name"}
	}
	if rKind == KindNetworkPolicy && string(nameStr) == DefaultDenyPolicyName {
		return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.name", Detail: "default-deny-all is reserved for baseline policy"}
	}

	allowedMeta := []string{"generation", "labels", "name", "namespace", "resourceVersion", "uid"}
	if rKind == KindUnit && mode == ModeOracleProject {
		// In ModeStrict, Pod ownerReferences are rejected fail-closed because Nayutar spec/owner carries no uid.
		allowedMeta = []string{"generation", "labels", "name", "namespace", "ownerReferences", "resourceVersion", "uid"}
	}
	if err := checkExtraKrmFields(mode, metaObj, "metadata", allowedMeta, dropped); err != nil {
		return "", metaIR{}, "", false, err
	}

	out := metaIR{
		kind: rKind,
		name: string(nameStr),
	}

	if lv, ok := metaObj.Get("labels"); ok {
		lObj, isObj := lv.(KrmObject)
		if !isObj {
			return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.labels", Detail: "labels must be an object"}
		}
		if len(lObj.Fields) > 0 {
			pairs := make([]kvPair, len(lObj.Fields))
			for i, lf := range lObj.Fields {
				ls, isStr := lf.Value.(KrmString)
				if !isStr || len(string(ls)) > krmLabelValueMaxLength {
					return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.labels." + lf.Key, Detail: "label value must be a string of at most 63 bytes"}
				}
				pairs[i] = kvPair{key: lf.Key, val: string(ls)}
			}
			out.labels = pairs
		}
	}

	if uv, ok := metaObj.Get("uid"); ok {
		us, isStr := uv.(KrmString)
		if !isStr || !isUID(string(us)) {
			return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.uid", Detail: "invalid uid"}
		}
		out.uid = string(us)
		out.hasUID = true
	}

	if gv, ok := metaObj.Get("generation"); ok {
		gn, isInt := gv.(KrmInt)
		if !isInt || int64(gn) < 1 {
			return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.generation", Detail: "generation must be >= 1"}
		}
		out.generation = int64(gn)
		out.hasGen = true
	}

	if rv, ok := metaObj.Get("resourceVersion"); ok {
		rs, isStr := rv.(KrmString)
		if !isStr {
			return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.resourceVersion", Detail: "resourceVersion must be a string"}
		}
		rn, ok := parsePosIntStr(string(rs))
		if !ok {
			return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.resourceVersion", Detail: "resourceVersion must be a positive decimal integer"}
		}
		out.revision = rn
		out.hasRev = true
	}

	var (
		owner    string
		hasOwner bool
	)
	if rKind == KindUnit && mode == ModeOracleProject {
		if orVal, ok := metaObj.Get("ownerReferences"); ok {
			orArr, isArr := orVal.(KrmArray)
			if !isArr {
				return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.ownerReferences", Detail: "ownerReferences must be an array"}
			}
			if len(orArr) != 1 {
				*dropped = append(*dropped, "metadata.ownerReferences")
			} else {
				refObj, isObj := orArr[0].(KrmObject)
				if !isObj {
					return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.ownerReferences[0]", Detail: "ownerReference must be an object"}
				}
				if _, hasRefNS := refObj.Get("namespace"); hasRefNS {
					return "", metaIR{}, "", false, &Error{Kind: ErrTenantBoundary, Path: "metadata.ownerReferences[0].namespace", Detail: "cross-tenant ownerReference is forbidden"}
				}
				oAPIVal, hasOAPI := refObj.Get("apiVersion")
				oKindVal, hasOKind := refObj.Get("kind")
				oNameVal, hasOName := refObj.Get("name")
				if !hasOAPI || !hasOKind || !hasOName {
					return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.ownerReferences[0]", Detail: "ownerReference requires apiVersion, kind, and name"}
				}
				oAPI, ok1 := oAPIVal.(KrmString)
				oKind, ok2 := oKindVal.(KrmString)
				oName, ok3 := oNameVal.(KrmString)
				if !ok1 || !ok2 || !ok3 {
					return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.ownerReferences[0]", Detail: "ownerReference fields must be strings"}
				}
				if string(oAPI) != "apps/v1" || string(oKind) != "ReplicaSet" {
					*dropped = append(*dropped, "metadata.ownerReferences")
				} else {
					if strings.Contains(string(oName), "/") {
						return "", metaIR{}, "", false, &Error{Kind: ErrTenantBoundary, Path: "metadata.ownerReferences[0].name", Detail: "ownerReference name must not cross tenant boundary"}
					}
					if _, err := refs.Parse(lkal.Ref{"workload.work.nayutar", string(oName)}); err != nil {
						return "", metaIR{}, "", false, &Error{Kind: ErrMalformed, Path: "metadata.ownerReferences[0].name", Detail: "invalid owner name"}
					}
					if err := checkExtraKrmFields(mode, refObj, "metadata.ownerReferences[0]", []string{"apiVersion", "kind", "name"}, dropped); err != nil {
						return "", metaIR{}, "", false, err
					}
					owner = string(oName)
					hasOwner = true
				}
			}
		}
	}

	return tenant, out, owner, hasOwner, nil
}

func decodeKrmReplicaSetSpec(mode Mode, tenant, metaName string, specObj KrmObject, dropped *[]string) (workloadSpecIR, error) {
	rv, hasRep := specObj.Get("replicas")
	if !hasRep {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.replicas", Detail: "missing required replicas"}
	}
	rn, isInt := rv.(KrmInt)
	if !isInt || int64(rn) < 0 {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.replicas", Detail: "replicas must be a non-negative integer"}
	}
	if err := checkExtraKrmFields(mode, specObj, "spec", []string{"replicas", "selector", "template"}, dropped); err != nil {
		return workloadSpecIR{}, err
	}

	selVal, hasSel := specObj.Get("selector")
	if !hasSel {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.selector", Detail: "missing required selector"}
	}
	selObj, isObj := selVal.(KrmObject)
	if !isObj {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.selector", Detail: "selector must be an object"}
	}
	var meLen int
	if meVal, hasME := selObj.Get("matchExpressions"); hasME {
		meArr, isArr := meVal.(KrmArray)
		if !isArr {
			return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.selector.matchExpressions", Detail: "matchExpressions must be an array"}
		}
		meLen = len(meArr)
	}
	var (
		mlObj KrmObject
		hasML bool
	)
	if mlVal, ok := selObj.Get("matchLabels"); ok {
		obj, isObj := mlVal.(KrmObject)
		if !isObj {
			return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.selector.matchLabels", Detail: "matchLabels must be an object"}
		}
		for _, f := range obj.Fields {
			s, isStr := f.Value.(KrmString)
			if !isStr || len(string(s)) > krmLabelValueMaxLength {
				return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.selector.matchLabels." + f.Key, Detail: "label value must be a string of at most 63 bytes"}
			}
		}
		mlObj = obj
		hasML = true
	}
	if len(mlObj.Fields) == 0 && meLen == 0 {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.selector", Detail: "selector must specify matchLabels or matchExpressions"}
	}
	if err := checkExtraKrmFields(mode, selObj, "spec.selector", []string{"matchLabels"}, dropped); err != nil {
		return workloadSpecIR{}, err
	}
	if !hasML || !isCanonicalWorkloadLabels(mlObj, metaName) {
		if mode == ModeStrict {
			return workloadSpecIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "spec.selector.matchLabels", Detail: "selector matchLabels must equal {\"nayutar.io/workload\": metadata.name}"}
		}
		*dropped = append(*dropped, "spec.selector.matchLabels")
	}

	tmplVal, hasTmpl := specObj.Get("template")
	if !hasTmpl {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.template", Detail: "missing required template"}
	}
	tmplObj, isObj := tmplVal.(KrmObject)
	if !isObj {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.template", Detail: "template must be an object"}
	}
	if err := checkExtraKrmFields(mode, tmplObj, "spec.template", []string{"metadata", "spec"}, dropped); err != nil {
		return workloadSpecIR{}, err
	}
	if tMetaVal, hasTM := tmplObj.Get("metadata"); hasTM {
		tMetaObj, isObj := tMetaVal.(KrmObject)
		if !isObj {
			return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.template.metadata", Detail: "template metadata must be an object"}
		}
		if tnsVal, hasTNS := tMetaObj.Get("namespace"); hasTNS {
			tns, isStr := tnsVal.(KrmString)
			if !isStr || string(tns) != tenant {
				return workloadSpecIR{}, &Error{Kind: ErrTenantBoundary, Path: "spec.template.metadata.namespace", Detail: "template namespace must match metadata.namespace"}
			}
			if mode == ModeStrict {
				return workloadSpecIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "spec.template.metadata.namespace", Detail: "template metadata namespace is unsupported in strict mode"}
			}
			*dropped = append(*dropped, "spec.template.metadata.namespace")
		}
		if err := checkExtraKrmFields(mode, tMetaObj, "spec.template.metadata", []string{"labels", "namespace"}, dropped); err != nil {
			return workloadSpecIR{}, err
		}
		if tLabVal, hasTL := tMetaObj.Get("labels"); hasTL {
			tLabObj, isObj := tLabVal.(KrmObject)
			if !isObj {
				return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.template.metadata.labels", Detail: "template labels must be an object"}
			}
			for _, f := range tLabObj.Fields {
				s, isStr := f.Value.(KrmString)
				if !isStr || len(string(s)) > krmLabelValueMaxLength {
					return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.template.metadata.labels." + f.Key, Detail: "label value must be a string of at most 63 bytes"}
				}
			}
			if !isCanonicalWorkloadLabels(tLabObj, metaName) {
				if mode == ModeStrict {
					return workloadSpecIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "spec.template.metadata.labels", Detail: "template labels must equal {\"nayutar.io/workload\": metadata.name}"}
				}
				*dropped = append(*dropped, "spec.template.metadata.labels")
			}
		} else {
			if mode == ModeStrict {
				return workloadSpecIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "spec.template.metadata.labels", Detail: "template labels must equal {\"nayutar.io/workload\": metadata.name}"}
			}
			*dropped = append(*dropped, "spec.template.metadata.labels")
		}
	} else {
		if mode == ModeStrict {
			return workloadSpecIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "spec.template.metadata.labels", Detail: "template metadata.labels must equal {\"nayutar.io/workload\": metadata.name}"}
		}
		*dropped = append(*dropped, "spec.template.metadata.labels")
	}

	podSpecVal, hasPS := tmplObj.Get("spec")
	if !hasPS {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.template.spec", Detail: "missing required template spec"}
	}
	podSpecObj, isObj := podSpecVal.(KrmObject)
	if !isObj {
		return workloadSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.template.spec", Detail: "template spec must be an object"}
	}
	tmpl, refList, _, err := decodeKrmPodSpec(mode, "spec.template.spec", false, true, podSpecObj, dropped)
	if err != nil {
		return workloadSpecIR{}, err
	}
	if countDistinctTargets("", false, refList) > refs.MaxTargets {
		return workloadSpecIR{}, &Error{Kind: ErrRefTarget, Path: "spec.template.spec", Detail: "exceeds 32 distinct reference targets"}
	}

	return workloadSpecIR{
		replicas: int64(rn),
		template: tmpl,
		refs:     refList,
	}, nil
}

func decodeKrmPodSpec(mode Mode, prefix string, allowNodeName, requireAlwaysRestart bool, specObj KrmObject, dropped *[]string) (unitTemplateIR, []refIR, *placementIR, error) {
	// Validate terminationGracePeriodSeconds range before unsupported-feature checks so
	// out-of-range numbers are never misclassified as ErrUnsupportedFeature.
	stopGraceMs := krmDefaultStopGraceMs
	if tgVal, ok := specObj.Get("terminationGracePeriodSeconds"); ok {
		tgn, isInt := tgVal.(KrmInt)
		if !isInt || int64(tgn) < 0 || int64(tgn) > krmMaxTerminationGraceSeconds {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".terminationGracePeriodSeconds", Detail: "terminationGracePeriodSeconds must be an integer in 0..3600"}
		}
		stopGraceMs = int64(tgn) * 1000
	}

	var (
		rcStr           string
		hasRuntimeClass bool
	)
	if rcVal, ok := specObj.Get("runtimeClassName"); ok {
		rcs, isStr := rcVal.(KrmString)
		if !isStr || (!isValidTenantName(string(rcs)) && !isValidNodeSubdomain(string(rcs))) {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".runtimeClassName", Detail: "runtimeClassName must be a valid DNS subdomain"}
		}
		rcStr = string(rcs)
		hasRuntimeClass = true
	}

	// Materialize Kubernetes v1.37 krmDefaults explicitly so Nayutar schema completion cannot alter them.
	restart := krmDefaultRestartEnum
	if rpVal, ok := specObj.Get("restartPolicy"); ok {
		rps, isStr := rpVal.(KrmString)
		if !isStr {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".restartPolicy", Detail: "restartPolicy must be a string"}
		}
		switch string(rps) {
		case "Always":
			restart = "always"
		case "Never":
			if requireAlwaysRestart {
				return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".restartPolicy", Detail: "ReplicaSet template restartPolicy must be Always"}
			}
			restart = "never"
		case "OnFailure":
			if requireAlwaysRestart {
				return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".restartPolicy", Detail: "ReplicaSet template restartPolicy must be Always"}
			}
			restart = "onFailure"
		default:
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".restartPolicy", Detail: "invalid restartPolicy"}
		}
	}

	if icVal, hasIC := specObj.Get("initContainers"); hasIC {
		icArr, isArr := icVal.(KrmArray)
		if !isArr {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".initContainers", Detail: "initContainers must be an array"}
		}
		if len(icArr) > 0 || mode == ModeStrict {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".initContainers", Detail: "initContainers are not supported"}
		}
		*dropped = append(*dropped, prefix+".initContainers")
	}
	if ecVal, hasEC := specObj.Get("ephemeralContainers"); hasEC {
		ecArr, isArr := ecVal.(KrmArray)
		if !isArr {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".ephemeralContainers", Detail: "ephemeralContainers must be an array"}
		}
		if len(ecArr) > 0 || mode == ModeStrict {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".ephemeralContainers", Detail: "ephemeralContainers are not supported"}
		}
		*dropped = append(*dropped, prefix+".ephemeralContainers")
	}

	allowed := []string{"containers", "ephemeralContainers", "initContainers", "restartPolicy", "runtimeClassName", "terminationGracePeriodSeconds", "volumes"}
	if allowNodeName {
		allowed = append(allowed, "nodeName")
	}
	if err := checkExtraKrmFields(mode, specObj, prefix, allowed, dropped); err != nil {
		return unitTemplateIR{}, nil, nil, err
	}

	cVal, hasC := specObj.Get("containers")
	if !hasC {
		return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".containers", Detail: "missing required containers"}
	}
	cArr, isArr := cVal.(KrmArray)
	if !isArr {
		return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".containers", Detail: "containers must be an array"}
	}
	if len(cArr) == 0 {
		return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".containers", Detail: "containers must not be empty"}
	}

	cObjs := make([]KrmObject, len(cArr))
	cNames := make([]string, len(cArr))
	seenNames := make(map[string]struct{}, len(cArr))
	for i, elem := range cArr {
		cObj, isObj := elem.(KrmObject)
		if !isObj {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".containers[" + strconv.Itoa(i) + "]", Detail: "container must be an object"}
		}
		nv, hasName := cObj.Get("name")
		if !hasName {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".containers", Detail: "missing container name"}
		}
		ns, isStr := nv.(KrmString)
		if !isStr || !isValidTenantName(string(ns)) {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".containers", Detail: "invalid container name"}
		}
		cName := string(ns)
		if _, dup := seenNames[cName]; dup {
			return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".containers", Detail: "duplicate container name"}
		}
		seenNames[cName] = struct{}{}
		cObjs[i] = cObj
		cNames[i] = cName
	}
	if len(cArr) > work.MaxContainers {
		return unitTemplateIR{}, nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".containers", Detail: "containers exceeds maximum of 32"}
	}

	volumes, droppedVols, err := decodeKrmVolumes(mode, prefix, specObj, dropped)
	if err != nil {
		return unitTemplateIR{}, nil, nil, err
	}

	allowRefs := len(cArr) == 1
	containers := make([]containerSpecIR, len(cArr))
	var refList []refIR
	usedVols := map[string]struct{}{}
	for i, cObj := range cObjs {
		cPath := prefix + ".containers[" + strconv.Itoa(i) + "]"
		cs, cRefs, err := decodeKrmContainer(mode, cPath, cNames[i], cObj, allowRefs, volumes, droppedVols, usedVols, dropped)
		if err != nil {
			return unitTemplateIR{}, nil, nil, err
		}
		containers[i] = cs
		if allowRefs {
			refList = cRefs
		}
	}
	for _, vName := range sortedVolKeys(volumes) {
		if _, used := usedVols[vName]; !used {
			if mode == ModeStrict {
				return unitTemplateIR{}, nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".volumes." + vName, Detail: "unmounted volume"}
			}
			*dropped = append(*dropped, prefix+".volumes."+vName)
		}
	}

	runtimeClass := krmDefaultRuntimeClass
	if hasRuntimeClass {
		switch {
		case rcStr == defaultRuntimeClass:
			if mode == ModeStrict {
				return unitTemplateIR{}, nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".runtimeClassName", Detail: "explicit runtimeClassName \"runc\" cannot be distinguished from omitted default on round-trip"}
			}
			*dropped = append(*dropped, prefix+".runtimeClassName")
		case !isValidTenantName(rcStr):
			if mode == ModeStrict {
				return unitTemplateIR{}, nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".runtimeClassName", Detail: "runtimeClassName is not a single RFC 1123 label"}
			}
			*dropped = append(*dropped, prefix+".runtimeClassName")
		default:
			runtimeClass = rcStr
		}
	}

	var placement *placementIR
	if allowNodeName {
		if nnVal, ok := specObj.Get("nodeName"); ok {
			nns, isStr := nnVal.(KrmString)
			if !isStr {
				return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".nodeName", Detail: "nodeName must be a string"}
			}
			nodeStr := string(nns)
			switch {
			case nodeStr == "":
				if mode == ModeStrict {
					return unitTemplateIR{}, nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".nodeName", Detail: "empty nodeName has no Nayutar placement equivalent"}
				}
				*dropped = append(*dropped, prefix+".nodeName")
			case isValidTenantName(nodeStr):
				placement = &placementIR{node: nodeStr, epoch: 1}
			case isValidNodeSubdomain(nodeStr):
				if mode == ModeStrict {
					return unitTemplateIR{}, nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".nodeName", Detail: "nodeName is not a single RFC 1123 label"}
				}
				*dropped = append(*dropped, prefix+".nodeName")
			default:
				return unitTemplateIR{}, nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".nodeName", Detail: "invalid nodeName"}
			}
		}
	}

	tmpl := unitTemplateIR{
		containers:   containers,
		runtimeClass: runtimeClass,
		restart:      restart,
		stopGraceMs:  stopGraceMs,
	}
	return tmpl, refList, placement, nil
}

func sortedVolKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func decodeKrmVolumes(mode Mode, prefix string, specObj KrmObject, dropped *[]string) (map[string]string, map[string]struct{}, error) {
	volVal, hasVols := specObj.Get("volumes")
	if !hasVols {
		return nil, nil, nil
	}
	volArr, isArr := volVal.(KrmArray)
	if !isArr {
		return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".volumes", Detail: "volumes must be an array"}
	}
	hostPaths := make(map[string]string, len(volArr))
	seen := make(map[string]struct{}, len(volArr))
	droppedVols := make(map[string]struct{})
	for _, elem := range volArr {
		vObj, isObj := elem.(KrmObject)
		if !isObj {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".volumes", Detail: "volume must be an object"}
		}
		nv, hasName := vObj.Get("name")
		if !hasName {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".volumes", Detail: "volume missing name"}
		}
		ns, isStr := nv.(KrmString)
		if !isStr || !isMountKey(string(ns)) {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".volumes", Detail: "invalid volume name"}
		}
		vName := string(ns)
		if _, dup := seen[vName]; dup {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".volumes." + vName, Detail: "duplicate volume name"}
		}
		seen[vName] = struct{}{}

		hpVal, hasHP := vObj.Get("hostPath")
		if !hasHP {
			if mode == ModeStrict {
				return nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".volumes." + vName, Detail: "only hostPath volumes are supported"}
			}
			droppedVols[vName] = struct{}{}
			*dropped = append(*dropped, prefix+".volumes."+vName)
			continue
		}
		hpObj, isObj := hpVal.(KrmObject)
		if !isObj {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".volumes." + vName + ".hostPath", Detail: "hostPath must be an object"}
		}
		if err := checkExtraKrmFields(mode, vObj, prefix+".volumes."+vName, []string{"hostPath", "name"}, dropped); err != nil {
			return nil, nil, err
		}
		if err := checkExtraKrmFields(mode, hpObj, prefix+".volumes."+vName+".hostPath", []string{"path"}, dropped); err != nil {
			return nil, nil, err
		}
		pv, hasPath := hpObj.Get("path")
		if !hasPath {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".volumes." + vName + ".hostPath.path", Detail: "missing hostPath path"}
		}
		ps, isStr := pv.(KrmString)
		if !isStr || string(ps) == "" {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + ".volumes." + vName + ".hostPath.path", Detail: "hostPath path must be a non-empty string"}
		}
		hostPaths[vName] = string(ps)
	}
	return hostPaths, droppedVols, nil
}

func decodeKrmContainer(
	mode Mode,
	prefix string,
	name string,
	cObj KrmObject,
	allowRefs bool,
	volumes map[string]string,
	droppedVols map[string]struct{},
	usedVols map[string]struct{},
	dropped *[]string,
) (containerSpecIR, []refIR, error) {
	if err := checkExtraKrmFields(mode, cObj, prefix, []string{"args", "command", "env", "envFrom", "image", "name", "volumeMounts", "workingDir"}, dropped); err != nil {
		return containerSpecIR{}, nil, err
	}

	iv, hasImg := cObj.Get("image")
	if !hasImg {
		return containerSpecIR{}, nil, &Error{Kind: ErrMalformed, Path: prefix + ".image", Detail: "missing container image"}
	}
	img, isStr := iv.(KrmString)
	if !isStr || string(img) == "" {
		return containerSpecIR{}, nil, &Error{Kind: ErrMalformed, Path: prefix + ".image", Detail: "container image must be a non-empty string"}
	}
	out := containerSpecIR{name: name, image: string(img)}

	if cv, ok := cObj.Get("command"); ok {
		sl, err := decodeKrmStringArray(prefix+".command", cv)
		if err != nil {
			return containerSpecIR{}, nil, err
		}
		out.command = sl
	}
	if av, ok := cObj.Get("args"); ok {
		sl, err := decodeKrmStringArray(prefix+".args", av)
		if err != nil {
			return containerSpecIR{}, nil, err
		}
		out.args = sl
	}
	if wv, ok := cObj.Get("workingDir"); ok {
		ws, isStr := wv.(KrmString)
		if !isStr || string(ws) == "" {
			return containerSpecIR{}, nil, &Error{Kind: ErrMalformed, Path: prefix + ".workingDir", Detail: "workingDir must be a non-empty string"}
		}
		out.workingDir = string(ws)
		out.hasWorkingDir = true
	}

	var refList []refIR
	seenRefKeys := map[string]struct{}{}
	if ev, ok := cObj.Get("env"); ok {
		envPairs, envRefs, err := decodeKrmEnv(mode, prefix+".env", ev, allowRefs, dropped)
		if err != nil {
			return containerSpecIR{}, nil, err
		}
		out.env = envPairs
		for _, r := range envRefs {
			seenRefKeys[r.key] = struct{}{}
			refList = append(refList, r)
		}
	}
	if efv, ok := cObj.Get("envFrom"); ok {
		if allowRefs {
			fromRefs, err := decodeKrmEnvFrom(mode, prefix+".envFrom", efv, seenRefKeys, dropped)
			if err != nil {
				return containerSpecIR{}, nil, err
			}
			refList = append(refList, fromRefs...)
		} else {
			count, err := validateKrmMultiContainerEnvFrom(mode, prefix+".envFrom", efv)
			if err != nil {
				return containerSpecIR{}, nil, err
			}
			if count > 0 {
				if mode == ModeStrict {
					return containerSpecIR{}, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + ".envFrom", Detail: "envFrom is not supported with multiple containers"}
				}
				*dropped = append(*dropped, prefix+".envFrom")
			}
		}
	}
	slices.SortFunc(refList, func(a, b refIR) int {
		return strings.Compare(a.key, b.key)
	})

	if vmv, ok := cObj.Get("volumeMounts"); ok {
		mounts, err := decodeKrmVolumeMounts(mode, prefix+".volumeMounts", vmv, volumes, droppedVols, usedVols, dropped)
		if err != nil {
			return containerSpecIR{}, nil, err
		}
		out.mounts = mounts
	}

	return out, refList, nil
}

func decodeKrmEnv(mode Mode, prefix string, v KrmValue, allowRefs bool, dropped *[]string) ([]kvPair, []refIR, error) {
	arr, isArr := v.(KrmArray)
	if !isArr {
		return nil, nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "env must be an array"}
	}
	var (
		envPairs []kvPair
		envRefs  []refIR
		seen     = make(map[string]struct{}, len(arr))
	)
	for _, elem := range arr {
		eObj, isObj := elem.(KrmObject)
		if !isObj {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "env entry must be an object"}
		}
		nv, hasName := eObj.Get("name")
		if !hasName {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "env entry missing name"}
		}
		ns, isStr := nv.(KrmString)
		if !isStr {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "env name must be a string"}
		}
		name := string(ns)
		if _, dup := seen[name]; dup {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + "." + name, Detail: "duplicate env name"}
		}
		seen[name] = struct{}{}

		valV, hasVal := eObj.Get("value")
		vfV, hasVF := eObj.Get("valueFrom")
		if hasVal && hasVF {
			return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + "." + name, Detail: "env entry cannot set both value and valueFrom"}
		}
		if !hasVF {
			if !isEnvKey(name) {
				return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + "." + name, Detail: "invalid env variable name"}
			}
			valStr := krmDefaultEnvVarValue
			if hasVal {
				vs, isStr := valV.(KrmString)
				if !isStr {
					return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + "." + name + ".value", Detail: "env value must be a string"}
				}
				valStr = string(vs)
			}
			if strings.Contains(valStr, "$(") {
				if mode == ModeStrict {
					return nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + "." + name + ".value", Detail: "Kubernetes $(VAR) expansion syntax is not supported"}
				}
				*dropped = append(*dropped, prefix+"."+name)
				continue
			}
			if err := checkExtraKrmFields(mode, eObj, prefix+"."+name, []string{"name", "value", "valueFrom"}, dropped); err != nil {
				return nil, nil, err
			}
			envPairs = append(envPairs, kvPair{key: name, val: valStr})
		} else {
			if !isDataKey(name) {
				return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + "." + name, Detail: "invalid ref key name"}
			}
			vfObj, isObj := vfV.(KrmObject)
			if !isObj {
				return nil, nil, &Error{Kind: ErrMalformed, Path: prefix + "." + name + ".valueFrom", Detail: "valueFrom must be an object"}
			}
			targetDropped := dropped
			var subDropped []string
			if !allowRefs {
				targetDropped = &subDropped
			}
			if err := checkExtraKrmFields(mode, eObj, prefix+"."+name, []string{"name", "value", "valueFrom"}, targetDropped); err != nil {
				return nil, nil, err
			}
			if !allowRefs {
				if err := validateKrmMultiContainerValueFrom(mode, prefix+"."+name+".valueFrom", vfObj); err != nil {
					return nil, nil, err
				}
				if mode == ModeStrict {
					return nil, nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + "." + name + ".valueFrom", Detail: "env[].valueFrom is not supported with multiple containers"}
				}
				*dropped = append(*dropped, prefix+"."+name)
				continue
			}
			r, err := decodeKrmValueFrom(mode, prefix+"."+name+".valueFrom", name, vfObj, dropped)
			if err != nil {
				return nil, nil, err
			}
			envRefs = append(envRefs, r)
		}
	}
	slices.SortFunc(envPairs, func(a, b kvPair) int {
		return strings.Compare(a.key, b.key)
	})
	return envPairs, envRefs, nil
}

func decodeKrmValueFrom(mode Mode, prefix, envName string, vfObj KrmObject, dropped *[]string) (refIR, error) {
	for _, f := range vfObj.Fields {
		if f.Key != "secretKeyRef" && f.Key != "configMapKeyRef" {
			return refIR{}, &Error{Kind: ErrUnsupportedFeature, Path: prefix + "." + f.Key, Detail: "unsupported valueFrom source"}
		}
	}
	skVal, hasSK := vfObj.Get("secretKeyRef")
	cmVal, hasCM := vfObj.Get("configMapKeyRef")
	if hasSK == hasCM {
		return refIR{}, &Error{Kind: ErrMalformed, Path: prefix, Detail: "valueFrom must specify exactly one of secretKeyRef or configMapKeyRef"}
	}
	var (
		tk     refTargetKind
		rawObj KrmValue
		subKey string
	)
	if hasSK {
		tk = refTargetSecret
		rawObj = skVal
		subKey = "secretKeyRef"
	} else {
		tk = refTargetConfigMap
		rawObj = cmVal
		subKey = "configMapKeyRef"
	}
	refObj, isObj := rawObj.(KrmObject)
	if !isObj {
		return refIR{}, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey, Detail: subKey + " must be an object"}
	}
	if _, hasNS := refObj.Get("namespace"); hasNS {
		return refIR{}, &Error{Kind: ErrTenantBoundary, Path: prefix + "." + subKey + ".namespace", Detail: "cross-tenant reference is forbidden"}
	}
	if err := checkExtraKrmFields(mode, refObj, prefix+"."+subKey, []string{"key", "name"}, dropped); err != nil {
		return refIR{}, err
	}
	nv, hasName := refObj.Get("name")
	kv, hasKey := refObj.Get("key")
	if !hasName || !hasKey {
		return refIR{}, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey, Detail: subKey + " requires name and key"}
	}
	ns, ok1 := nv.(KrmString)
	ks, ok2 := kv.(KrmString)
	if !ok1 || !ok2 {
		return refIR{}, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey, Detail: "name and key must be strings"}
	}
	if strings.Contains(string(ns), "/") {
		return refIR{}, &Error{Kind: ErrTenantBoundary, Path: prefix + "." + subKey + ".name", Detail: "reference name must not cross tenant boundary"}
	}
	if !isDataKey(string(ks)) {
		return refIR{}, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".key", Detail: "invalid referenced data key"}
	}
	if _, err := refs.Parse(lkal.Ref{tk.qkind(), string(ns), "spec", "data", string(ks)}); err != nil {
		return refIR{}, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".name", Detail: "invalid target name"}
	}
	return refIR{
		key:        envName,
		targetKind: tk,
		targetName: string(ns),
		dataKey:    string(ks),
		hasDataKey: true,
	}, nil
}

func validateKrmMultiContainerValueFrom(mode Mode, prefix string, vfObj KrmObject) error {
	for _, f := range vfObj.Fields {
		switch f.Key {
		case "secretKeyRef", "configMapKeyRef", "fieldRef", "resourceFieldRef":
		default:
			return &Error{Kind: ErrUnsupportedFeature, Path: prefix + "." + f.Key, Detail: "unsupported valueFrom source"}
		}
	}
	skVal, hasSK := vfObj.Get("secretKeyRef")
	cmVal, hasCM := vfObj.Get("configMapKeyRef")
	frVal, hasFR := vfObj.Get("fieldRef")
	rfrVal, hasRFR := vfObj.Get("resourceFieldRef")
	sources := 0
	if hasSK {
		sources++
	}
	if hasCM {
		sources++
	}
	if hasFR {
		sources++
	}
	if hasRFR {
		sources++
	}
	if sources != 1 {
		return &Error{Kind: ErrMalformed, Path: prefix, Detail: "valueFrom must specify exactly one source"}
	}
	var subDropped []string
	switch {
	case hasSK || hasCM:
		tk := refTargetConfigMap
		rawObj := cmVal
		subKey := "configMapKeyRef"
		if hasSK {
			tk = refTargetSecret
			rawObj = skVal
			subKey = "secretKeyRef"
		}
		refObj, isObj := rawObj.(KrmObject)
		if !isObj {
			return &Error{Kind: ErrMalformed, Path: prefix + "." + subKey, Detail: subKey + " must be an object"}
		}
		if _, hasNS := refObj.Get("namespace"); hasNS {
			return &Error{Kind: ErrTenantBoundary, Path: prefix + "." + subKey + ".namespace", Detail: "cross-tenant reference is forbidden"}
		}
		if optVal, hasOpt := refObj.Get("optional"); hasOpt {
			if _, isBool := optVal.(KrmBool); !isBool {
				return &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".optional", Detail: "optional must be a boolean"}
			}
		}
		nv, hasName := refObj.Get("name")
		kv, hasKey := refObj.Get("key")
		if !hasName || !hasKey {
			return &Error{Kind: ErrMalformed, Path: prefix + "." + subKey, Detail: subKey + " requires name and key"}
		}
		ns, ok1 := nv.(KrmString)
		ks, ok2 := kv.(KrmString)
		if !ok1 || !ok2 {
			return &Error{Kind: ErrMalformed, Path: prefix + "." + subKey, Detail: "name and key must be strings"}
		}
		if strings.Contains(string(ns), "/") {
			return &Error{Kind: ErrTenantBoundary, Path: prefix + "." + subKey + ".name", Detail: "reference name must not cross tenant boundary"}
		}
		if !isDataKey(string(ks)) {
			return &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".key", Detail: "invalid referenced data key"}
		}
		if _, err := refs.Parse(lkal.Ref{tk.qkind(), string(ns), "spec", "data", string(ks)}); err != nil {
			return &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".name", Detail: "invalid target name"}
		}
		return checkExtraKrmFields(mode, refObj, prefix+"."+subKey, []string{"key", "name", "optional"}, &subDropped)
	case hasFR:
		refObj, isObj := frVal.(KrmObject)
		if !isObj {
			return &Error{Kind: ErrMalformed, Path: prefix + ".fieldRef", Detail: "fieldRef must be an object"}
		}
		fpVal, hasFP := refObj.Get("fieldPath")
		if !hasFP {
			return &Error{Kind: ErrMalformed, Path: prefix + ".fieldRef.fieldPath", Detail: "fieldRef requires fieldPath"}
		}
		fps, isStr := fpVal.(KrmString)
		if !isStr || string(fps) == "" {
			return &Error{Kind: ErrMalformed, Path: prefix + ".fieldRef.fieldPath", Detail: "fieldPath must be a non-empty string"}
		}
		if avVal, hasAV := refObj.Get("apiVersion"); hasAV {
			if _, isStr := avVal.(KrmString); !isStr {
				return &Error{Kind: ErrMalformed, Path: prefix + ".fieldRef.apiVersion", Detail: "apiVersion must be a string"}
			}
		}
		return checkExtraKrmFields(mode, refObj, prefix+".fieldRef", []string{"apiVersion", "fieldPath"}, &subDropped)
	default:
		refObj, isObj := rfrVal.(KrmObject)
		if !isObj {
			return &Error{Kind: ErrMalformed, Path: prefix + ".resourceFieldRef", Detail: "resourceFieldRef must be an object"}
		}
		resVal, hasRes := refObj.Get("resource")
		if !hasRes {
			return &Error{Kind: ErrMalformed, Path: prefix + ".resourceFieldRef.resource", Detail: "resourceFieldRef requires resource"}
		}
		ress, isStr := resVal.(KrmString)
		if !isStr || string(ress) == "" {
			return &Error{Kind: ErrMalformed, Path: prefix + ".resourceFieldRef.resource", Detail: "resource must be a non-empty string"}
		}
		if cnVal, hasCN := refObj.Get("containerName"); hasCN {
			if _, isStr := cnVal.(KrmString); !isStr {
				return &Error{Kind: ErrMalformed, Path: prefix + ".resourceFieldRef.containerName", Detail: "containerName must be a string"}
			}
		}
		if divVal, hasDiv := refObj.Get("divisor"); hasDiv {
			switch dv := divVal.(type) {
			case KrmString:
				if string(dv) == "" {
					return &Error{Kind: ErrMalformed, Path: prefix + ".resourceFieldRef.divisor", Detail: "divisor must be a non-empty string or non-negative integer"}
				}
			case KrmInt:
				if int64(dv) < 0 {
					return &Error{Kind: ErrMalformed, Path: prefix + ".resourceFieldRef.divisor", Detail: "divisor must be a non-empty string or non-negative integer"}
				}
			default:
				return &Error{Kind: ErrMalformed, Path: prefix + ".resourceFieldRef.divisor", Detail: "divisor must be a non-empty string or non-negative integer"}
			}
		}
		return checkExtraKrmFields(mode, refObj, prefix+".resourceFieldRef", []string{"containerName", "divisor", "resource"}, &subDropped)
	}
}

func validateKrmMultiContainerEnvFrom(mode Mode, prefix string, v KrmValue) (int, error) {
	arr, isArr := v.(KrmArray)
	if !isArr {
		return 0, &Error{Kind: ErrMalformed, Path: prefix, Detail: "envFrom must be an array"}
	}
	var subDropped []string
	for _, elem := range arr {
		eObj, isObj := elem.(KrmObject)
		if !isObj {
			return 0, &Error{Kind: ErrMalformed, Path: prefix, Detail: "envFrom entry must be an object"}
		}
		for _, f := range eObj.Fields {
			if f.Key != "prefix" && f.Key != "secretRef" && f.Key != "configMapRef" {
				return 0, &Error{Kind: ErrUnsupportedFeature, Path: prefix + "." + f.Key, Detail: "unsupported envFrom field"}
			}
		}
		if pv, hasPfx := eObj.Get("prefix"); hasPfx {
			ps, isStr := pv.(KrmString)
			if !isStr || (string(ps) != "" && !isDataKey(string(ps))) {
				return 0, &Error{Kind: ErrMalformed, Path: prefix + ".prefix", Detail: "invalid envFrom prefix"}
			}
		}
		srVal, hasSR := eObj.Get("secretRef")
		cmVal, hasCM := eObj.Get("configMapRef")
		if hasSR == hasCM {
			return 0, &Error{Kind: ErrMalformed, Path: prefix, Detail: "envFrom entry must specify exactly one of secretRef or configMapRef"}
		}
		tk := refTargetConfigMap
		rawObj := cmVal
		subKey := "configMapRef"
		if hasSR {
			tk = refTargetSecret
			rawObj = srVal
			subKey = "secretRef"
		}
		refObj, isObj := rawObj.(KrmObject)
		if !isObj {
			return 0, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey, Detail: subKey + " must be an object"}
		}
		if _, hasNS := refObj.Get("namespace"); hasNS {
			return 0, &Error{Kind: ErrTenantBoundary, Path: prefix + "." + subKey + ".namespace", Detail: "cross-tenant reference is forbidden"}
		}
		if optVal, hasOpt := refObj.Get("optional"); hasOpt {
			if _, isBool := optVal.(KrmBool); !isBool {
				return 0, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".optional", Detail: "optional must be a boolean"}
			}
		}
		nv, hasName := refObj.Get("name")
		if !hasName {
			return 0, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".name", Detail: "missing target name"}
		}
		ns, isStr := nv.(KrmString)
		if !isStr {
			return 0, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".name", Detail: "target name must be a string"}
		}
		if strings.Contains(string(ns), "/") {
			return 0, &Error{Kind: ErrTenantBoundary, Path: prefix + "." + subKey + ".name", Detail: "reference name must not cross tenant boundary"}
		}
		if _, err := refs.Parse(lkal.Ref{tk.qkind(), string(ns)}); err != nil {
			return 0, &Error{Kind: ErrMalformed, Path: prefix + "." + subKey + ".name", Detail: "invalid target name"}
		}
		if err := checkExtraKrmFields(mode, refObj, prefix+"."+subKey, []string{"name", "optional"}, &subDropped); err != nil {
			return 0, err
		}
	}
	return len(arr), nil
}

func decodeKrmEnvFrom(mode Mode, prefix string, v KrmValue, seenRefKeys map[string]struct{}, dropped *[]string) ([]refIR, error) {
	arr, isArr := v.(KrmArray)
	if !isArr {
		return nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "envFrom must be an array"}
	}
	out := make([]refIR, 0, len(arr))
	for _, elem := range arr {
		eObj, isObj := elem.(KrmObject)
		if !isObj {
			return nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "envFrom entry must be an object"}
		}
		for _, f := range eObj.Fields {
			if f.Key != "prefix" && f.Key != "secretRef" && f.Key != "configMapRef" {
				return nil, &Error{Kind: ErrUnsupportedFeature, Path: prefix + "." + f.Key, Detail: "unsupported envFrom field"}
			}
		}
		pv, hasPfx := eObj.Get("prefix")
		if !hasPfx {
			return nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "envFrom entry requires prefix"}
		}
		ps, isStr := pv.(KrmString)
		if !isStr || !isDataKey(string(ps)) {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + ".prefix", Detail: "invalid envFrom prefix"}
		}
		key := string(ps)
		if _, dup := seenRefKeys[key]; dup {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + key, Detail: "duplicate ref key"}
		}
		seenRefKeys[key] = struct{}{}

		srVal, hasSR := eObj.Get("secretRef")
		cmVal, hasCM := eObj.Get("configMapRef")
		if hasSR == hasCM {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + key, Detail: "envFrom entry must specify exactly one of secretRef or configMapRef"}
		}
		var (
			tk     refTargetKind
			rawObj KrmValue
			subKey string
		)
		if hasSR {
			tk = refTargetSecret
			rawObj = srVal
			subKey = "secretRef"
		} else {
			tk = refTargetConfigMap
			rawObj = cmVal
			subKey = "configMapRef"
		}
		refObj, isObj := rawObj.(KrmObject)
		if !isObj {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + key + "." + subKey, Detail: subKey + " must be an object"}
		}
		if _, hasNS := refObj.Get("namespace"); hasNS {
			return nil, &Error{Kind: ErrTenantBoundary, Path: prefix + "." + key + "." + subKey + ".namespace", Detail: "cross-tenant reference is forbidden"}
		}
		if err := checkExtraKrmFields(mode, refObj, prefix+"."+key+"."+subKey, []string{"name"}, dropped); err != nil {
			return nil, err
		}
		nv, hasName := refObj.Get("name")
		if !hasName {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + key + "." + subKey + ".name", Detail: "missing target name"}
		}
		ns, isStr := nv.(KrmString)
		if !isStr {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + key + "." + subKey + ".name", Detail: "target name must be a string"}
		}
		if strings.Contains(string(ns), "/") {
			return nil, &Error{Kind: ErrTenantBoundary, Path: prefix + "." + key + "." + subKey + ".name", Detail: "reference name must not cross tenant boundary"}
		}
		if _, err := refs.Parse(lkal.Ref{tk.qkind(), string(ns)}); err != nil {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + key + "." + subKey + ".name", Detail: "invalid target name"}
		}
		out = append(out, refIR{
			key:        key,
			targetKind: tk,
			targetName: string(ns),
		})
	}
	return out, nil
}

func decodeKrmVolumeMounts(
	mode Mode,
	prefix string,
	v KrmValue,
	volumes map[string]string,
	droppedVols map[string]struct{},
	usedVols map[string]struct{},
	dropped *[]string,
) ([]mountIR, error) {
	arr, isArr := v.(KrmArray)
	if !isArr {
		return nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "volumeMounts must be an array"}
	}
	var (
		out      []mountIR
		seenKey  = make(map[string]struct{}, len(arr))
		seenDest = make(map[string]struct{}, len(arr))
	)
	for _, elem := range arr {
		mObj, isObj := elem.(KrmObject)
		if !isObj {
			return nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "volumeMount must be an object"}
		}
		nv, hasName := mObj.Get("name")
		if !hasName {
			return nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "volumeMount missing name"}
		}
		ns, isStr := nv.(KrmString)
		if !isStr || !isMountKey(string(ns)) {
			return nil, &Error{Kind: ErrMalformed, Path: prefix, Detail: "invalid volumeMount name"}
		}
		mName := string(ns)
		if _, isDropped := droppedVols[mName]; isDropped && mode == ModeOracleProject {
			*dropped = append(*dropped, prefix+"."+mName)
			continue
		}
		if _, dup := seenKey[mName]; dup {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + mName, Detail: "duplicate volumeMount name"}
		}
		seenKey[mName] = struct{}{}

		if err := checkExtraKrmFields(mode, mObj, prefix+"."+mName, []string{"mountPath", "name", "readOnly"}, dropped); err != nil {
			return nil, err
		}
		mpVal, hasMP := mObj.Get("mountPath")
		if !hasMP {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + mName + ".mountPath", Detail: "missing mountPath"}
		}
		mps, isStr := mpVal.(KrmString)
		if !isStr || string(mps) == "" {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + mName + ".mountPath", Detail: "mountPath must be a non-empty string"}
		}
		if _, dup := seenDest[string(mps)]; dup {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + mName + ".mountPath", Detail: "duplicate mount destination"}
		}
		seenDest[string(mps)] = struct{}{}

		src, found := volumes[mName]
		if !found {
			return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + mName, Detail: "volumeMount references undefined volume"}
		}
		usedVols[mName] = struct{}{}

		readOnly := false
		if roVal, ok := mObj.Get("readOnly"); ok {
			rob, isBool := roVal.(KrmBool)
			if !isBool {
				return nil, &Error{Kind: ErrMalformed, Path: prefix + "." + mName + ".readOnly", Detail: "readOnly must be a bool"}
			}
			readOnly = bool(rob)
		}
		out = append(out, mountIR{
			key:         mName,
			source:      src,
			destination: string(mps),
			readOnly:    readOnly,
		})
	}
	slices.SortFunc(out, func(a, b mountIR) int {
		return strings.Compare(a.key, b.key)
	})
	return out, nil
}

func decodeKrmConfigMapDataMap(obj KrmObject) ([]kvPair, error) {
	if len(obj.Fields) == 0 {
		return nil, nil
	}
	pairs := make([]kvPair, len(obj.Fields))
	for i, f := range obj.Fields {
		if !isDataKey(f.Key) {
			return nil, &Error{Kind: ErrMalformed, Path: "data." + f.Key, Detail: "invalid data key"}
		}
		sv, isStr := f.Value.(KrmString)
		if !isStr {
			return nil, &Error{Kind: ErrMalformed, Path: "data." + f.Key, Detail: "data value must be a string"}
		}
		pairs[i] = kvPair{key: f.Key, val: string(sv)}
	}
	return pairs, nil
}

func decodeKrmSecretDataMap(mode Mode, obj KrmObject, dropped *[]string) ([]kvPair, error) {
	if len(obj.Fields) == 0 {
		return nil, nil
	}
	pairs := make([]kvPair, 0, len(obj.Fields))
	for _, f := range obj.Fields {
		if !isDataKey(f.Key) {
			return nil, &Error{Kind: ErrMalformed, Path: "data." + f.Key, Detail: "invalid data key"}
		}
		sv, isStr := f.Value.(KrmString)
		if !isStr {
			return nil, &Error{Kind: ErrMalformed, Path: "data." + f.Key, Detail: "data value must be a string"}
		}
		raw, ok := decodeStrictCanonicalBase64(string(sv))
		if !ok {
			return nil, &Error{Kind: ErrMalformed, Path: "data." + f.Key, Detail: "secret data value must be canonical RFC 4648 base64"}
		}
		if !utf8.Valid(raw) {
			if mode == ModeStrict {
				return nil, &Error{Kind: ErrUnsupportedFeature, Path: "data." + f.Key, Detail: "secret data bytes are not valid UTF-8"}
			}
			*dropped = append(*dropped, "data."+f.Key)
			continue
		}
		pairs = append(pairs, kvPair{key: f.Key, val: string(raw)})
	}
	return pairs, nil
}

func decodeKrmNetpolSpec(mode Mode, specObj KrmObject, dropped *[]string) (netpolSpecIR, error) {
	if err := checkExtraKrmFields(mode, specObj, "spec", []string{"egress", "ingress", "podSelector", "policyTypes"}, dropped); err != nil {
		return netpolSpecIR{}, err
	}

	psVal, hasPS := specObj.Get("podSelector")
	if !hasPS {
		return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.podSelector", Detail: "missing required podSelector"}
	}
	psObj, isObj := psVal.(KrmObject)
	if !isObj {
		return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.podSelector", Detail: "podSelector must be an object"}
	}
	if len(psObj.Fields) != 0 {
		return netpolSpecIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "spec.podSelector", Detail: "non-empty podSelector is not supported"}
	}

	var hasIng, hasEgr bool
	if ptVal, hasPT := specObj.Get("policyTypes"); hasPT {
		ptArr, isArr := ptVal.(KrmArray)
		if !isArr {
			return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.policyTypes", Detail: "policyTypes must be an array"}
		}
		for _, elem := range ptArr {
			s, isStr := elem.(KrmString)
			if !isStr {
				return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.policyTypes", Detail: "policyTypes elements must be strings"}
			}
			switch string(s) {
			case "Ingress":
				if hasIng {
					return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.policyTypes", Detail: "duplicate Ingress in policyTypes"}
				}
				hasIng = true
			case "Egress":
				if hasEgr {
					return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.policyTypes", Detail: "duplicate Egress in policyTypes"}
				}
				hasEgr = true
			default:
				return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.policyTypes", Detail: "invalid policyType"}
			}
		}
	} else {
		// Kubernetes v1.37 krmDefaults: omitted policyTypes defaults to Ingress, plus Egress iff spec.egress is present.
		hasIng = true
		_, hasEgr = specObj.Get("egress")
	}

	iv, hasIngField := specObj.Get("ingress")
	if hasIngField {
		if _, isArr := iv.(KrmArray); !isArr {
			return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.ingress", Detail: "ingress must be an array"}
		}
	}
	ev, hasEgrField := specObj.Get("egress")
	if hasEgrField {
		if _, isArr := ev.(KrmArray); !isArr {
			return netpolSpecIR{}, &Error{Kind: ErrMalformed, Path: "spec.egress", Detail: "egress must be an array"}
		}
	}

	if !hasIng || !hasEgr {
		if mode == ModeStrict {
			return netpolSpecIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "spec.policyTypes", Detail: "effective policyTypes must include both Ingress and Egress"}
		}
		*dropped = append(*dropped, "spec.policyTypes")
	}

	var (
		ingRules  []netpolRuleIR
		egrRules  []netpolRuleIR
		ingIntra  bool
		egrIntra  bool
		ruleError error
	)
	if hasIngField {
		if !hasIng {
			*dropped = append(*dropped, "spec.ingress")
		} else {
			ingRules, ingIntra, ruleError = decodeKrmNetpolDirRules(mode, netpol.DirectionIngress, iv, dropped)
			if ruleError != nil {
				return netpolSpecIR{}, ruleError
			}
		}
	}
	if hasEgrField {
		if !hasEgr {
			*dropped = append(*dropped, "spec.egress")
		} else {
			egrRules, egrIntra, ruleError = decodeKrmNetpolDirRules(mode, netpol.DirectionEgress, ev, dropped)
			if ruleError != nil {
				return netpolSpecIR{}, ruleError
			}
		}
	}
	if ingIntra != egrIntra {
		return netpolSpecIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "spec", Detail: "asymmetric intra-tenant allow rules are not supported"}
	}
	intra := netpol.IntraTenantDeny
	if ingIntra {
		intra = netpol.IntraTenantAllow
	}
	rules := make([]netpolRuleIR, 0, len(ingRules)+len(egrRules))
	rules = append(rules, ingRules...)
	rules = append(rules, egrRules...)

	return netpolSpecIR{
		intraTenant: intra,
		rules:       rules,
	}, nil
}

func decodeKrmNetpolDirRules(mode Mode, dir netpol.Direction, v KrmValue, dropped *[]string) ([]netpolRuleIR, bool, error) {
	dirKey := "ingress"
	peerField := "from"
	if dir == netpol.DirectionEgress {
		dirKey = "egress"
		peerField = "to"
	}
	arr, isArr := v.(KrmArray)
	if !isArr {
		return nil, false, &Error{Kind: ErrMalformed, Path: "spec." + dirKey, Detail: dirKey + " must be an array"}
	}
	var (
		rules []netpolRuleIR
		intra bool
		idx   int
	)
	for _, elem := range arr {
		rObj, isObj := elem.(KrmObject)
		if !isObj {
			return nil, false, &Error{Kind: ErrMalformed, Path: "spec." + dirKey, Detail: "rule must be an object"}
		}
		if err := checkExtraKrmFields(mode, rObj, "spec."+dirKey, []string{peerField, "ports"}, dropped); err != nil {
			return nil, false, err
		}
		peersVal, hasPeers := rObj.Get(peerField)
		if !hasPeers {
			return nil, false, &Error{Kind: ErrUnsupportedFeature, Path: "spec." + dirKey + "." + peerField, Detail: "unrestricted wildcard rule without peer selector is not supported"}
		}
		peersArr, isArr := peersVal.(KrmArray)
		if !isArr {
			return nil, false, &Error{Kind: ErrMalformed, Path: "spec." + dirKey + "." + peerField, Detail: peerField + " must be an array"}
		}
		if len(peersArr) != 1 {
			return nil, false, &Error{Kind: ErrUnsupportedFeature, Path: "spec." + dirKey + "." + peerField, Detail: peerField + " must have exactly 1 peer"}
		}
		peerObj, isObj := peersArr[0].(KrmObject)
		if !isObj {
			return nil, false, &Error{Kind: ErrMalformed, Path: "spec." + dirKey + "." + peerField, Detail: "peer must be an object"}
		}

		// Check intra-tenant rule: { podSelector: {} } with no ports.
		if psVal, hasPS := peerObj.Get("podSelector"); hasPS {
			psObj, isObj := psVal.(KrmObject)
			if !isObj {
				return nil, false, &Error{Kind: ErrMalformed, Path: "spec." + dirKey + "." + peerField + ".podSelector", Detail: "podSelector must be an object"}
			}
			_, hasPorts := rObj.Get("ports")
			if len(psObj.Fields) == 0 && len(peerObj.Fields) == 1 && !hasPorts {
				if intra {
					return nil, false, &Error{Kind: ErrMalformed, Path: "spec." + dirKey, Detail: "duplicate intra-tenant allow rule"}
				}
				intra = true
				continue
			}
			return nil, false, &Error{Kind: ErrUnsupportedFeature, Path: "spec." + dirKey + "." + peerField + ".podSelector", Detail: "podSelector peer matching is not supported"}
		}

		rule := netpolRuleIR{
			key:       dirKey + "-" + strconv.Itoa(idx),
			direction: dir,
			protocol:  netpol.RuleProtoAny,
		}
		if err := decodeKrmNetpolPeer("spec."+dirKey+"."+peerField, peerObj, &rule); err != nil {
			return nil, false, err
		}
		if portsVal, hasPorts := rObj.Get("ports"); hasPorts {
			if err := decodeKrmNetpolPorts("spec."+dirKey+".ports", portsVal, &rule); err != nil {
				return nil, false, err
			}
		}
		rules = append(rules, rule)
		idx++
	}
	return rules, intra, nil
}

func decodeKrmNetpolPeer(path string, peerObj KrmObject, rule *netpolRuleIR) error {
	for _, f := range peerObj.Fields {
		if f.Key != "namespaceSelector" && f.Key != "ipBlock" {
			return &Error{Kind: ErrUnsupportedFeature, Path: path + "." + f.Key, Detail: "unsupported peer selector"}
		}
	}
	nsVal, hasNS := peerObj.Get("namespaceSelector")
	ipVal, hasIP := peerObj.Get("ipBlock")
	if hasNS == hasIP {
		return &Error{Kind: ErrUnsupportedFeature, Path: path, Detail: "peer must specify exactly one of namespaceSelector or ipBlock"}
	}
	if hasNS {
		nsObj, isObj := nsVal.(KrmObject)
		if !isObj {
			return &Error{Kind: ErrMalformed, Path: path + ".namespaceSelector", Detail: "namespaceSelector must be an object"}
		}
		if len(nsObj.Fields) != 1 {
			return &Error{Kind: ErrUnsupportedFeature, Path: path + ".namespaceSelector", Detail: "namespaceSelector must have only matchLabels"}
		}
		mlVal, hasML := nsObj.Get("matchLabels")
		if !hasML {
			return &Error{Kind: ErrUnsupportedFeature, Path: path + ".namespaceSelector", Detail: "namespaceSelector must use matchLabels"}
		}
		mlObj, isObj := mlVal.(KrmObject)
		if !isObj {
			return &Error{Kind: ErrMalformed, Path: path + ".namespaceSelector.matchLabels", Detail: "matchLabels must be an object"}
		}
		if len(mlObj.Fields) != 1 {
			return &Error{Kind: ErrUnsupportedFeature, Path: path + ".namespaceSelector.matchLabels", Detail: "namespaceSelector must match kubernetes.io/metadata.name only"}
		}
		ptVal, hasPT := mlObj.Get(namespaceMetadataLabel)
		if !hasPT {
			return &Error{Kind: ErrUnsupportedFeature, Path: path + ".namespaceSelector.matchLabels", Detail: "namespaceSelector must match kubernetes.io/metadata.name"}
		}
		ptStr, isStr := ptVal.(KrmString)
		if !isStr || !isValidTenantName(string(ptStr)) {
			return &Error{Kind: ErrMalformed, Path: path + ".namespaceSelector.matchLabels", Detail: "invalid peer tenant name"}
		}
		rule.peerTenant = string(ptStr)
		return nil
	}
	ipObj, isObj := ipVal.(KrmObject)
	if !isObj {
		return &Error{Kind: ErrMalformed, Path: path + ".ipBlock", Detail: "ipBlock must be an object"}
	}
	if _, hasExcept := ipObj.Get("except"); hasExcept {
		return &Error{Kind: ErrUnsupportedFeature, Path: path + ".ipBlock.except", Detail: "ipBlock.except is not supported"}
	}
	for _, f := range ipObj.Fields {
		if f.Key != "cidr" {
			return &Error{Kind: ErrUnsupportedFeature, Path: path + ".ipBlock." + f.Key, Detail: "unsupported ipBlock field"}
		}
	}
	cidrVal, hasCIDR := ipObj.Get("cidr")
	if !hasCIDR {
		return &Error{Kind: ErrMalformed, Path: path + ".ipBlock.cidr", Detail: "missing required cidr"}
	}
	cidrStr, isStr := cidrVal.(KrmString)
	if !isStr {
		return &Error{Kind: ErrMalformed, Path: path + ".ipBlock.cidr", Detail: "cidr must be a string"}
	}
	if _, ok := parseCIDR(string(cidrStr)); !ok {
		return &Error{Kind: ErrMalformed, Path: path + ".ipBlock.cidr", Detail: "invalid canonical CIDR"}
	}
	rule.isCIDR = true
	rule.peerCIDR = string(cidrStr)
	return nil
}

func decodeKrmNetpolPorts(path string, portsVal KrmValue, rule *netpolRuleIR) error {
	arr, isArr := portsVal.(KrmArray)
	if !isArr {
		return &Error{Kind: ErrMalformed, Path: path, Detail: "ports must be an array"}
	}
	if len(arr) == 0 {
		// Kubernetes v1.37 krmDefaults: empty networking/v1 NetworkPolicy rule ports matches all ports, equivalent to omitted ports.
		return nil
	}
	if len(arr) != 1 {
		return &Error{Kind: ErrUnsupportedFeature, Path: path, Detail: "multiple port entries per rule are not supported"}
	}
	pObj, isObj := arr[0].(KrmObject)
	if !isObj {
		return &Error{Kind: ErrMalformed, Path: path + "[0]", Detail: "port entry must be an object"}
	}
	proto := krmDefaultNetpolPortProtocol
	isSCTP := false
	if pv, ok := pObj.Get("protocol"); ok {
		ps, isStr := pv.(KrmString)
		if !isStr {
			return &Error{Kind: ErrMalformed, Path: path + "[0].protocol", Detail: "protocol must be a string"}
		}
		switch string(ps) {
		case "TCP":
			proto = netpol.RuleProtoTCP
		case "UDP":
			proto = netpol.RuleProtoUDP
		case "SCTP":
			isSCTP = true
		default:
			return &Error{Kind: ErrMalformed, Path: path + "[0].protocol", Detail: "invalid protocol"}
		}
	}

	portVal, hasPort := pObj.Get("port")
	endPortVal, hasEndPort := pObj.Get("endPort")
	var (
		isNamedPort bool
		portsRange  *portRangeIR
	)
	if !hasPort {
		if hasEndPort {
			return &Error{Kind: ErrMalformed, Path: path + "[0].endPort", Detail: "endPort requires port"}
		}
	} else if _, isNamed := portVal.(KrmString); isNamed {
		isNamedPort = true
		if hasEndPort {
			em, isInt := endPortVal.(KrmInt)
			if !isInt || int64(em) < krmMinPort || int64(em) > krmMaxPort {
				return &Error{Kind: ErrMalformed, Path: path + "[0].endPort", Detail: "endPort must be an integer in 1..65535"}
			}
		}
	} else {
		pMin, isInt := portVal.(KrmInt)
		if !isInt || int64(pMin) < krmMinPort || int64(pMin) > krmMaxPort {
			return &Error{Kind: ErrMalformed, Path: path + "[0].port", Detail: "port must be an integer in 1..65535"}
		}
		pMax := int64(pMin)
		if hasEndPort {
			em, isInt := endPortVal.(KrmInt)
			if !isInt || int64(em) < int64(pMin) || int64(em) > krmMaxPort {
				return &Error{Kind: ErrMalformed, Path: path + "[0].endPort", Detail: "endPort must be an integer in port..65535"}
			}
			pMax = int64(em)
		}
		portsRange = &portRangeIR{min: int64(pMin), max: pMax}
	}

	for _, f := range pObj.Fields {
		if f.Key != "protocol" && f.Key != "port" && f.Key != "endPort" {
			return &Error{Kind: ErrUnsupportedFeature, Path: path + "[0]." + f.Key, Detail: "unsupported port field"}
		}
	}
	if isSCTP {
		return &Error{Kind: ErrUnsupportedFeature, Path: path + "[0].protocol", Detail: "SCTP protocol is not supported"}
	}
	if isNamedPort {
		return &Error{Kind: ErrUnsupportedFeature, Path: path + "[0].port", Detail: "named ports are not supported"}
	}
	rule.protocol = proto
	rule.ports = portsRange
	return nil
}

func decodeKrmReplicaSetStatus(mode Mode, stObj KrmObject, dropped *[]string) (workloadStatusIR, error) {
	var out workloadStatusIR
	if ov, ok := stObj.Get("observedGeneration"); ok {
		on, isInt := ov.(KrmInt)
		if !isInt || int64(on) < 1 {
			return workloadStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.observedGeneration", Detail: "observedGeneration must be >= 1"}
		}
		out.observedGen = int64(on)
		out.hasObsGen = true
	}
	if rv, ok := stObj.Get("replicas"); ok {
		rn, isInt := rv.(KrmInt)
		if !isInt || int64(rn) < 0 {
			return workloadStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.replicas", Detail: "replicas must be a non-negative integer"}
		}
		out.currentUnits = int64(rn)
		out.hasCurrent = true
	}
	if rdv, ok := stObj.Get("readyReplicas"); ok {
		rdn, isInt := rdv.(KrmInt)
		if !isInt || int64(rdn) < 0 {
			return workloadStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.readyReplicas", Detail: "readyReplicas must be a non-negative integer"}
		}
		out.readyUnits = int64(rdn)
		out.hasReady = true
	}
	if err := checkExtraKrmFields(mode, stObj, "status", []string{"conditions", "observedGeneration", "readyReplicas", "replicas"}, dropped); err != nil {
		return workloadStatusIR{}, err
	}
	if cv, ok := stObj.Get("conditions"); ok {
		conds, err := decodeKrmConditions(mode, cv, dropped)
		if err != nil {
			return workloadStatusIR{}, err
		}
		out.conditions = conds
	}
	return out, nil
}

func decodeKrmPodStatus(mode Mode, stObj KrmObject, dropped *[]string) (unitStatusIR, error) {
	var out unitStatusIR
	if ov, ok := stObj.Get("observedGeneration"); ok {
		on, isInt := ov.(KrmInt)
		if !isInt || int64(on) < 1 {
			return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.observedGeneration", Detail: "observedGeneration must be >= 1"}
		}
		out.observedGen = int64(on)
		out.hasObsGen = true
	}
	if err := checkExtraKrmFields(mode, stObj, "status", []string{"conditions", "containerStatuses", "observedGeneration", "phase"}, dropped); err != nil {
		return unitStatusIR{}, err
	}
	if cv, ok := stObj.Get("conditions"); ok {
		conds, err := decodeKrmConditions(mode, cv, dropped)
		if err != nil {
			return unitStatusIR{}, err
		}
		out.conditions = conds
	}
	if pv, ok := stObj.Get("phase"); ok {
		ps, isStr := pv.(KrmString)
		if !isStr {
			return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.phase", Detail: "phase must be a string"}
		}
		switch string(ps) {
		case "Pending":
			out.phase = "pending"
			out.hasPhase = true
		case "Running":
			out.phase = "running"
			out.hasPhase = true
		case "Succeeded":
			out.phase = "succeeded"
			out.hasPhase = true
		case "Failed":
			out.phase = "failed"
			out.hasPhase = true
		case "Unknown":
			if mode == ModeStrict {
				return unitStatusIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "status.phase", Detail: "Pod phase Unknown has no Nayutar equivalent"}
			}
			*dropped = append(*dropped, "status.phase")
		default:
			return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.phase", Detail: "invalid Pod phase"}
		}
	}
	if csv, ok := stObj.Get("containerStatuses"); ok {
		csArr, isArr := csv.(KrmArray)
		if !isArr {
			return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.containerStatuses", Detail: "containerStatuses must be an array"}
		}
		if len(csArr) == 0 {
			if mode == ModeStrict {
				return unitStatusIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "status.containerStatuses", Detail: "empty containerStatuses array"}
			}
			*dropped = append(*dropped, "status.containerStatuses")
		} else {
			type parsedCS struct {
				obj          KrmObject
				name         string
				hasRestart   bool
				restartCount int64
				hasState     bool
				stateObj     KrmObject
				stateKind    string // "", "running", "terminated", "waiting"
				subStateObj  KrmObject
				termExit     int64
				hasLastState bool
				lastStateObj KrmObject
				hasLastTerm  bool
				lastTermObj  KrmObject
				lastTermExit int64
			}
			parsed := make([]parsedCS, 0, len(csArr))
			seenNames := make(map[string]struct{}, len(csArr))
			// Pass 1: validate malformed shapes and ranges before unsupported-feature checks.
			for i, elem := range csArr {
				csObj, isObj := elem.(KrmObject)
				if !isObj {
					return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.containerStatuses[" + strconv.Itoa(i) + "]", Detail: "containerStatus must be an object"}
				}
				cnv, hasCN := csObj.Get("name")
				if !hasCN {
					return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.containerStatuses[" + strconv.Itoa(i) + "].name", Detail: "missing containerStatus name"}
				}
				cns, isStr := cnv.(KrmString)
				if !isStr || !isValidTenantName(string(cns)) {
					return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.containerStatuses[" + strconv.Itoa(i) + "].name", Detail: "invalid containerStatus name"}
				}
				cName := string(cns)
				if _, dup := seenNames[cName]; dup {
					return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: "status.containerStatuses", Detail: "duplicate containerStatus name"}
				}
				seenNames[cName] = struct{}{}

				csPath := "status.containerStatuses." + cName
				p := parsedCS{obj: csObj, name: cName}
				if rcv, ok := csObj.Get("restartCount"); ok {
					rcn, isInt := rcv.(KrmInt)
					if !isInt || int64(rcn) < 0 {
						return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".restartCount", Detail: "restartCount must be a non-negative integer"}
					}
					p.hasRestart = true
					p.restartCount = int64(rcn)
				}
				if sv, ok := csObj.Get("state"); ok {
					sObj, isObj := sv.(KrmObject)
					if !isObj {
						return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".state", Detail: "state must be an object"}
					}
					p.hasState = true
					p.stateObj = sObj
					runV, hasRun := sObj.Get("running")
					termV, hasTerm := sObj.Get("terminated")
					waitV, hasWait := sObj.Get("waiting")
					count := 0
					if hasRun {
						count++
					}
					if hasTerm {
						count++
					}
					if hasWait {
						count++
					}
					if count > 1 {
						return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".state", Detail: "state must specify at most one of running, terminated, or waiting"}
					}
					switch {
					case hasRun:
						rObj, isObj := runV.(KrmObject)
						if !isObj {
							return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".state.running", Detail: "running must be an object"}
						}
						p.stateKind = "running"
						p.subStateObj = rObj
					case hasTerm:
						tObj, isObj := termV.(KrmObject)
						if !isObj {
							return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".state.terminated", Detail: "terminated must be an object"}
						}
						ecv, hasEC := tObj.Get("exitCode")
						if !hasEC {
							return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".state.terminated.exitCode", Detail: "missing exitCode"}
						}
						ecn, isInt := ecv.(KrmInt)
						if !isInt {
							return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".state.terminated.exitCode", Detail: "exitCode must be an int"}
						}
						p.stateKind = "terminated"
						p.subStateObj = tObj
						p.termExit = int64(ecn)
					case hasWait:
						wObj, isObj := waitV.(KrmObject)
						if !isObj {
							return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".state.waiting", Detail: "waiting must be an object"}
						}
						p.stateKind = "waiting"
						p.subStateObj = wObj
					}
				}
				if p.stateKind != "terminated" {
					if lsv, ok := csObj.Get("lastState"); ok {
						lsObj, isObj := lsv.(KrmObject)
						if !isObj {
							return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".lastState", Detail: "lastState must be an object"}
						}
						p.hasLastState = true
						p.lastStateObj = lsObj
						if tv, ok := lsObj.Get("terminated"); ok {
							tObj, isObj := tv.(KrmObject)
							if !isObj {
								return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".lastState.terminated", Detail: "terminated must be an object"}
							}
							ecv, hasEC := tObj.Get("exitCode")
							if !hasEC {
								return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".lastState.terminated.exitCode", Detail: "missing exitCode"}
							}
							ecn, isInt := ecv.(KrmInt)
							if !isInt {
								return unitStatusIR{}, &Error{Kind: ErrMalformed, Path: csPath + ".lastState.terminated.exitCode", Detail: "exitCode must be an int"}
							}
							p.hasLastTerm = true
							p.lastTermObj = tObj
							p.lastTermExit = int64(ecn)
						}
					}
				}
				parsed = append(parsed, p)
			}

			if len(parsed) > work.MaxContainers {
				return unitStatusIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "status.containerStatuses", Detail: "containerStatuses exceeds maximum of 32"}
			}

			// Pass 2: check unsupported fields and construct containerStatusIR entries.
			containers := make([]containerStatusIR, len(parsed))
			for i, p := range parsed {
				csPath := "status.containerStatuses." + p.name
				allowedCS := []string{"lastState", "name", "restartCount", "state"}
				if p.stateKind == "terminated" {
					allowedCS = []string{"name", "restartCount", "state"}
				}
				if err := checkExtraKrmFields(mode, p.obj, csPath, allowedCS, dropped); err != nil {
					return unitStatusIR{}, err
				}

				cs := containerStatusIR{name: p.name, state: "pending"}
				if p.hasState {
					if err := checkExtraKrmFields(mode, p.stateObj, csPath+".state", []string{"running", "terminated", "waiting"}, dropped); err != nil {
						return unitStatusIR{}, err
					}
					switch p.stateKind {
					case "running":
						if err := checkExtraKrmFields(mode, p.subStateObj, csPath+".state.running", nil, dropped); err != nil {
							return unitStatusIR{}, err
						}
						cs.state = "running"
					case "terminated":
						if err := checkExtraKrmFields(mode, p.subStateObj, csPath+".state.terminated", []string{"exitCode"}, dropped); err != nil {
							return unitStatusIR{}, err
						}
						cs.state = "exited"
						cs.lastExitCode = p.termExit
						cs.hasLastExit = true
					case "waiting":
						if err := checkExtraKrmFields(mode, p.subStateObj, csPath+".state.waiting", nil, dropped); err != nil {
							return unitStatusIR{}, err
						}
						cs.state = "pending"
					}
				}
				if p.stateKind != "terminated" && p.hasLastState {
					if err := checkExtraKrmFields(mode, p.lastStateObj, csPath+".lastState", []string{"terminated"}, dropped); err != nil {
						return unitStatusIR{}, err
					}
					if p.hasLastTerm {
						if err := checkExtraKrmFields(mode, p.lastTermObj, csPath+".lastState.terminated", []string{"exitCode"}, dropped); err != nil {
							return unitStatusIR{}, err
						}
						cs.lastExitCode = p.lastTermExit
						cs.hasLastExit = true
					} else if len(p.lastStateObj.Fields) == 0 {
						if mode == ModeStrict {
							return unitStatusIR{}, &Error{Kind: ErrUnsupportedFeature, Path: csPath + ".lastState", Detail: "empty lastState without terminated exitCode"}
						}
						*dropped = append(*dropped, csPath+".lastState")
					}
				}
				containers[i] = cs
			}
			slices.SortFunc(containers, func(a, b containerStatusIR) int {
				return strings.Compare(a.name, b.name)
			})
			out.containers = containers

			// Map unit-level restartCount when all containers agree; reject or drop when they differ.
			anyRestart := false
			allRestart := true
			for _, p := range parsed {
				if p.hasRestart {
					anyRestart = true
				} else {
					allRestart = false
				}
			}
			if anyRestart {
				uniform := allRestart
				firstRC := parsed[0].restartCount
				firstDiffName := ""
				if uniform {
					for _, p := range parsed[1:] {
						if p.restartCount != firstRC {
							uniform = false
							firstDiffName = p.name
							break
						}
					}
				} else {
					for _, p := range parsed {
						if p.hasRestart {
							firstDiffName = p.name
							break
						}
					}
				}
				if uniform {
					out.restartCount = firstRC
					out.hasRestart = true
				} else {
					if mode == ModeStrict {
						return unitStatusIR{}, &Error{Kind: ErrUnsupportedFeature, Path: "status.containerStatuses." + firstDiffName + ".restartCount", Detail: "differing restartCount across containers cannot be represented in Nayutar"}
					}
					for _, p := range parsed {
						if p.hasRestart {
							*dropped = append(*dropped, "status.containerStatuses."+p.name+".restartCount")
						}
					}
				}
			}

			// Map unit-level lastExitCode: single container mirrors its lastExitCode; multi-container
			// sets 0 when phase is Succeeded and every container terminated with exitCode 0.
			if len(containers) == 1 {
				if containers[0].hasLastExit {
					out.lastExitCode = containers[0].lastExitCode
					out.hasLastExit = true
				}
			} else if out.hasPhase && out.phase == "succeeded" && allContainersZeroExited(containers) {
				out.lastExitCode = 0
				out.hasLastExit = true
			}
		}
	}
	return out, nil
}

func decodeKrmConditions(mode Mode, v KrmValue, dropped *[]string) ([]condIR, error) {
	arr, isArr := v.(KrmArray)
	if !isArr {
		return nil, &Error{Kind: ErrMalformed, Path: "status.conditions", Detail: "conditions must be an array"}
	}
	if len(arr) == 0 {
		return nil, nil
	}
	type parsedCond struct {
		obj       KrmObject
		condType  string
		state     string
		reasonStr string
		lttStr    string
		hasLTT    bool
	}
	parsed := make([]parsedCond, 0, len(arr))
	seen := make(map[string]struct{}, len(arr))
	for _, elem := range arr {
		cObj, isObj := elem.(KrmObject)
		if !isObj {
			return nil, &Error{Kind: ErrMalformed, Path: "status.conditions", Detail: "condition must be an object"}
		}
		tv, hasType := cObj.Get("type")
		if !hasType {
			return nil, &Error{Kind: ErrMalformed, Path: "status.conditions", Detail: "condition missing type"}
		}
		ts, isStr := tv.(KrmString)
		if !isStr || string(ts) == "" {
			return nil, &Error{Kind: ErrMalformed, Path: "status.conditions", Detail: "condition type must be a non-empty string"}
		}
		cType := string(ts)
		if _, dup := seen[cType]; dup {
			return nil, &Error{Kind: ErrMalformed, Path: "status.conditions." + cType, Detail: "duplicate condition type"}
		}
		seen[cType] = struct{}{}

		sv, hasStatus := cObj.Get("status")
		if !hasStatus {
			return nil, &Error{Kind: ErrMalformed, Path: "status.conditions." + cType + ".status", Detail: "missing condition status"}
		}
		ss, isStr := sv.(KrmString)
		if !isStr {
			return nil, &Error{Kind: ErrMalformed, Path: "status.conditions." + cType + ".status", Detail: "condition status must be a string"}
		}
		var state string
		switch string(ss) {
		case "True":
			state = "true"
		case "False":
			state = "false"
		case "Unknown":
			state = "unknown"
		default:
			return nil, &Error{Kind: ErrMalformed, Path: "status.conditions." + cType + ".status", Detail: "invalid condition status"}
		}

		rv, hasReason := cObj.Get("reason")
		var reasonStr string
		if hasReason {
			rs, isStr := rv.(KrmString)
			if !isStr {
				return nil, &Error{Kind: ErrMalformed, Path: "status.conditions." + cType + ".reason", Detail: "condition reason must be a string"}
			}
			reasonStr = string(rs)
		}

		var (
			lttStr string
			hasLTT bool
		)
		if lttVal, ok := cObj.Get("lastTransitionTime"); ok {
			// Zero metav1.Time{} serializes as JSON null in Kubernetes API responses (krmDefaults: null == omitted).
			if _, isNull := lttVal.(KrmNull); !isNull {
				ltts, isStr := lttVal.(KrmString)
				if !isStr || !isRFC3339Timestamp(string(ltts)) {
					return nil, &Error{Kind: ErrMalformed, Path: "status.conditions." + cType + ".lastTransitionTime", Detail: "invalid lastTransitionTime"}
				}
				lttStr = string(ltts)
				hasLTT = true
			}
		}

		parsed = append(parsed, parsedCond{
			obj:       cObj,
			condType:  cType,
			state:     state,
			reasonStr: reasonStr,
			lttStr:    lttStr,
			hasLTT:    hasLTT,
		})
	}

	out := make([]condIR, 0, len(parsed))
	for _, pc := range parsed {
		if !isConditionType(pc.condType) {
			if mode == ModeStrict {
				return nil, &Error{Kind: ErrUnsupportedFeature, Path: "status.conditions." + pc.condType, Detail: "condition type cannot be represented in Nayutar"}
			}
			*dropped = append(*dropped, "status.conditions."+pc.condType)
			continue
		}
		if pc.reasonStr == "" || !isReason(pc.reasonStr) {
			if mode == ModeStrict {
				return nil, &Error{Kind: ErrUnsupportedFeature, Path: "status.conditions." + pc.condType + ".reason", Detail: "condition reason cannot be represented in Nayutar"}
			}
			*dropped = append(*dropped, "status.conditions."+pc.condType)
			continue
		}

		if err := checkExtraKrmFields(mode, pc.obj, "status.conditions."+pc.condType, []string{"lastTransitionTime", "reason", "status", "type"}, dropped); err != nil {
			return nil, err
		}

		c := condIR{
			condType: pc.condType,
			state:    pc.state,
			reason:   pc.reasonStr,
		}
		if pc.hasLTT {
			if isTimestamp(pc.lttStr) {
				c.since = pc.lttStr
				c.hasSince = true
			} else {
				if mode == ModeStrict {
					return nil, &Error{Kind: ErrUnsupportedFeature, Path: "status.conditions." + pc.condType + ".lastTransitionTime", Detail: "non-canonical RFC3339 lastTransitionTime cannot be represented in Nayutar"}
				}
				*dropped = append(*dropped, "status.conditions."+pc.condType+".lastTransitionTime")
			}
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b condIR) int {
		return strings.Compare(a.condType, b.condType)
	})
	return out, nil
}

func decodeKrmStringArray(path string, v KrmValue) ([]string, error) {
	arr, isArr := v.(KrmArray)
	if !isArr {
		return nil, &Error{Kind: ErrMalformed, Path: path, Detail: "must be an array"}
	}
	if len(arr) == 0 {
		return nil, nil
	}
	out := make([]string, len(arr))
	for i, elem := range arr {
		s, isStr := elem.(KrmString)
		if !isStr {
			return nil, &Error{Kind: ErrMalformed, Path: path, Detail: "array element must be a string"}
		}
		out[i] = string(s)
	}
	return out, nil
}

// encodeKRM emits canonical sorted-key KRM objects matching spec/Nayutar/K8sMap.lean 1-to-1.
func encodeKRM(tenant string, ir envelopeIR) ToKRMResult {
	apiVer, krmKind := kindKrmIdentity(ir.meta.kind)
	metaObj := encodeKrmMetadata(tenant, ir.meta)

	var fields []KrmField
	switch ir.meta.kind {
	case KindWorkload:
		fields = append(fields,
			KrmField{Key: "apiVersion", Value: KrmString(apiVer)},
			KrmField{Key: "kind", Value: KrmString(krmKind)},
			KrmField{Key: "metadata", Value: metaObj},
			KrmField{Key: "spec", Value: encodeKrmReplicaSetSpec(ir.meta.name, *ir.workloadSpec)},
		)
		if ir.workloadStatus != nil && hasWorkloadStatusData(*ir.workloadStatus) {
			fields = append(fields, KrmField{Key: "status", Value: encodeKrmReplicaSetStatus(*ir.workloadStatus)})
		}
		return ToKRMResult{Primary: KrmObject{Fields: fields}}

	case KindUnit:
		fields = append(fields,
			KrmField{Key: "apiVersion", Value: KrmString(apiVer)},
			KrmField{Key: "kind", Value: KrmString(krmKind)},
			KrmField{Key: "metadata", Value: metaObj},
			KrmField{Key: "spec", Value: encodeKrmPodSpec(ir.unitSpec.template, ir.unitSpec.refs, ir.unitSpec.placement)},
		)
		if ir.unitStatus != nil && hasUnitStatusData(*ir.unitStatus) {
			fields = append(fields, KrmField{Key: "status", Value: encodeKrmPodStatus(*ir.unitStatus)})
		}
		return ToKRMResult{Primary: KrmObject{Fields: fields}}

	case KindSecret:
		// apiVersion < data < kind < metadata
		fields = append(fields, KrmField{Key: "apiVersion", Value: KrmString(apiVer)})
		if len(ir.dataMap) > 0 {
			fields = append(fields, KrmField{Key: "data", Value: encodeKrmSecretKVObject(ir.dataMap)})
		}
		fields = append(fields,
			KrmField{Key: "kind", Value: KrmString(krmKind)},
			KrmField{Key: "metadata", Value: metaObj},
		)
		return ToKRMResult{Primary: KrmObject{Fields: fields}}

	case KindConfigMap:
		// apiVersion < data < kind < metadata
		fields = append(fields, KrmField{Key: "apiVersion", Value: KrmString(apiVer)})
		if len(ir.dataMap) > 0 {
			fields = append(fields, KrmField{Key: "data", Value: encodeKrmKVObject(ir.dataMap)})
		}
		fields = append(fields,
			KrmField{Key: "kind", Value: KrmString(krmKind)},
			KrmField{Key: "metadata", Value: metaObj},
		)
		return ToKRMResult{Primary: KrmObject{Fields: fields}}

	case KindNetworkPolicy:
		fields = append(fields,
			KrmField{Key: "apiVersion", Value: KrmString(apiVer)},
			KrmField{Key: "kind", Value: KrmString(krmKind)},
			KrmField{Key: "metadata", Value: metaObj},
			KrmField{Key: "spec", Value: encodeKrmNetpolSpec(*ir.netpolSpec)},
		)
		base := defaultDenyAllObject(tenant)
		return ToKRMResult{Primary: KrmObject{Fields: fields}, Baseline: &base}
	}

	return ToKRMResult{}
}

func encodeKrmMetadata(tenant string, m metaIR) KrmObject {
	// generation < labels < name < namespace < resourceVersion < uid
	fields := make([]KrmField, 0, 6)
	if m.hasGen {
		fields = append(fields, KrmField{Key: "generation", Value: KrmInt(m.generation)})
	}
	if len(m.labels) > 0 {
		fields = append(fields, KrmField{Key: "labels", Value: encodeKrmKVObject(m.labels)})
	}
	fields = append(fields,
		KrmField{Key: "name", Value: KrmString(m.name)},
		KrmField{Key: "namespace", Value: KrmString(tenant)},
	)
	if m.hasRev {
		fields = append(fields, KrmField{Key: "resourceVersion", Value: KrmString(posIntToStr(m.revision))})
	}
	if m.hasUID {
		fields = append(fields, KrmField{Key: "uid", Value: KrmString(m.uid)})
	}
	return KrmObject{Fields: fields}
}

func encodeKrmKVObject(pairs []kvPair) KrmObject {
	sorted := slices.Clone(pairs)
	slices.SortFunc(sorted, func(a, b kvPair) int {
		return strings.Compare(a.key, b.key)
	})
	fields := make([]KrmField, len(sorted))
	for i, p := range sorted {
		fields[i] = KrmField{Key: p.key, Value: KrmString(p.val)}
	}
	return KrmObject{Fields: fields}
}

func encodeKrmSecretKVObject(pairs []kvPair) KrmObject {
	sorted := slices.Clone(pairs)
	slices.SortFunc(sorted, func(a, b kvPair) int {
		return strings.Compare(a.key, b.key)
	})
	fields := make([]KrmField, len(sorted))
	for i, p := range sorted {
		fields[i] = KrmField{Key: p.key, Value: KrmString(encodeCanonicalBase64(p.val))}
	}
	return KrmObject{Fields: fields}
}

func encodeKrmStringArray(xs []string) KrmArray {
	out := make(KrmArray, len(xs))
	for i, s := range xs {
		out[i] = KrmString(s)
	}
	return out
}

func encodeKrmReplicaSetSpec(name string, s workloadSpecIR) KrmObject {
	// replicas < selector < template
	selLabels := KrmObject{Fields: []KrmField{{Key: workloadSelectorLabelKey, Value: KrmString(name)}}}
	return KrmObject{
		Fields: []KrmField{
			{Key: "replicas", Value: KrmInt(s.replicas)},
			{Key: "selector", Value: KrmObject{Fields: []KrmField{{Key: "matchLabels", Value: selLabels}}}},
			{Key: "template", Value: KrmObject{
				Fields: []KrmField{
					{Key: "metadata", Value: KrmObject{Fields: []KrmField{{Key: "labels", Value: selLabels}}}},
					{Key: "spec", Value: encodeKrmPodSpec(s.template, s.refs, nil)},
				},
			}},
		},
	}
}

func encodeKrmPodSpec(t unitTemplateIR, refList []refIR, placement *placementIR) KrmObject {
	// containers < nodeName < restartPolicy < runtimeClassName < terminationGracePeriodSeconds < volumes
	fields := make([]KrmField, 0, 6)
	cArr := make(KrmArray, len(t.containers))
	for i, c := range t.containers {
		var cRefs []refIR
		if len(t.containers) == 1 {
			cRefs = refList
		}
		cArr[i] = encodeKrmContainer(c, cRefs)
	}
	fields = append(fields, KrmField{Key: "containers", Value: cArr})
	if placement != nil {
		fields = append(fields, KrmField{Key: "nodeName", Value: KrmString(placement.node)})
	}
	rp := krmDefaultRestartPolicy
	switch t.restart {
	case "never":
		rp = "Never"
	case "onFailure":
		rp = "OnFailure"
	case "always":
		rp = "Always"
	}
	fields = append(fields, KrmField{Key: "restartPolicy", Value: KrmString(rp)})
	if t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass {
		fields = append(fields, KrmField{Key: "runtimeClassName", Value: KrmString(t.runtimeClass)})
	}
	fields = append(fields, KrmField{Key: "terminationGracePeriodSeconds", Value: KrmInt(t.stopGraceMs / 1000)})

	volMap := make(map[string]string)
	for _, c := range t.containers {
		for _, m := range c.mounts {
			if _, exists := volMap[m.key]; !exists {
				volMap[m.key] = m.source
			}
		}
	}
	if len(volMap) > 0 {
		volKeys := sortedVolKeys(volMap)
		vols := make(KrmArray, len(volKeys))
		for i, k := range volKeys {
			// hostPath < name
			vols[i] = KrmObject{
				Fields: []KrmField{
					{Key: "hostPath", Value: KrmObject{Fields: []KrmField{{Key: "path", Value: KrmString(volMap[k])}}}},
					{Key: "name", Value: KrmString(k)},
				},
			}
		}
		fields = append(fields, KrmField{Key: "volumes", Value: vols})
	}
	return KrmObject{Fields: fields}
}

type krmEnvEntry struct {
	key string
	obj KrmObject
}

func encodeKrmContainer(c containerSpecIR, refList []refIR) KrmObject {
	// args < command < env < envFrom < image < name < volumeMounts < workingDir
	fields := make([]KrmField, 0, 8)
	if len(c.args) > 0 {
		fields = append(fields, KrmField{Key: "args", Value: encodeKrmStringArray(c.args)})
	}
	if len(c.command) > 0 {
		fields = append(fields, KrmField{Key: "command", Value: encodeKrmStringArray(c.command)})
	}

	var envEntries []krmEnvEntry
	for _, p := range c.env {
		envEntries = append(envEntries, krmEnvEntry{
			key: p.key,
			obj: KrmObject{Fields: []KrmField{
				{Key: "name", Value: KrmString(p.key)},
				{Key: "value", Value: KrmString(p.val)},
			}},
		})
	}
	var envFromEntries []krmEnvEntry
	for _, r := range refList {
		if r.hasDataKey {
			subKey := "configMapKeyRef"
			if r.targetKind == refTargetSecret {
				subKey = "secretKeyRef"
			}
			envEntries = append(envEntries, krmEnvEntry{
				key: r.key,
				obj: KrmObject{Fields: []KrmField{
					{Key: "name", Value: KrmString(r.key)},
					{Key: "valueFrom", Value: KrmObject{Fields: []KrmField{
						{Key: subKey, Value: KrmObject{Fields: []KrmField{
							{Key: "key", Value: KrmString(r.dataKey)},
							{Key: "name", Value: KrmString(r.targetName)},
						}}},
					}}},
				}},
			})
		} else {
			if r.targetKind == refTargetConfigMap {
				// configMapRef < prefix
				envFromEntries = append(envFromEntries, krmEnvEntry{
					key: r.key,
					obj: KrmObject{Fields: []KrmField{
						{Key: "configMapRef", Value: KrmObject{Fields: []KrmField{{Key: "name", Value: KrmString(r.targetName)}}}},
						{Key: "prefix", Value: KrmString(r.key)},
					}},
				})
			} else {
				// prefix < secretRef
				envFromEntries = append(envFromEntries, krmEnvEntry{
					key: r.key,
					obj: KrmObject{Fields: []KrmField{
						{Key: "prefix", Value: KrmString(r.key)},
						{Key: "secretRef", Value: KrmObject{Fields: []KrmField{{Key: "name", Value: KrmString(r.targetName)}}}},
					}},
				})
			}
		}
	}
	if len(envEntries) > 0 {
		slices.SortFunc(envEntries, func(a, b krmEnvEntry) int {
			return strings.Compare(a.key, b.key)
		})
		arr := make(KrmArray, len(envEntries))
		for i, e := range envEntries {
			arr[i] = e.obj
		}
		fields = append(fields, KrmField{Key: "env", Value: arr})
	}
	if len(envFromEntries) > 0 {
		slices.SortFunc(envFromEntries, func(a, b krmEnvEntry) int {
			return strings.Compare(a.key, b.key)
		})
		arr := make(KrmArray, len(envFromEntries))
		for i, e := range envFromEntries {
			arr[i] = e.obj
		}
		fields = append(fields, KrmField{Key: "envFrom", Value: arr})
	}

	fields = append(fields,
		KrmField{Key: "image", Value: KrmString(c.image)},
		KrmField{Key: "name", Value: KrmString(c.name)},
	)

	if len(c.mounts) > 0 {
		sorted := slices.Clone(c.mounts)
		slices.SortFunc(sorted, func(a, b mountIR) int {
			return strings.Compare(a.key, b.key)
		})
		vms := make(KrmArray, len(sorted))
		for i, m := range sorted {
			// mountPath < name < readOnly
			mf := make([]KrmField, 0, 3)
			mf = append(mf,
				KrmField{Key: "mountPath", Value: KrmString(m.destination)},
				KrmField{Key: "name", Value: KrmString(m.key)},
			)
			if m.readOnly {
				mf = append(mf, KrmField{Key: "readOnly", Value: KrmBool(true)})
			}
			vms[i] = KrmObject{Fields: mf}
		}
		fields = append(fields, KrmField{Key: "volumeMounts", Value: vms})
	}
	if c.hasWorkingDir {
		fields = append(fields, KrmField{Key: "workingDir", Value: KrmString(c.workingDir)})
	}
	return KrmObject{Fields: fields}
}

func encodeKrmNetpolSpec(s netpolSpecIR) KrmObject {
	var ingArr, egrArr KrmArray
	if s.intraTenant == netpol.IntraTenantAllow {
		ingArr = append(ingArr, KrmObject{Fields: []KrmField{
			{Key: "from", Value: KrmArray{KrmObject{Fields: []KrmField{{Key: "podSelector", Value: KrmObject{}}}}}},
		}})
		egrArr = append(egrArr, KrmObject{Fields: []KrmField{
			{Key: "to", Value: KrmArray{KrmObject{Fields: []KrmField{{Key: "podSelector", Value: KrmObject{}}}}}},
		}})
	}
	for _, r := range s.rules {
		var peer KrmObject
		if r.isCIDR {
			peer = KrmObject{Fields: []KrmField{
				{Key: "ipBlock", Value: KrmObject{Fields: []KrmField{{Key: "cidr", Value: KrmString(r.peerCIDR)}}}},
			}}
		} else {
			peer = KrmObject{Fields: []KrmField{
				{Key: "namespaceSelector", Value: KrmObject{Fields: []KrmField{
					{Key: "matchLabels", Value: KrmObject{Fields: []KrmField{
						{Key: namespaceMetadataLabel, Value: KrmString(r.peerTenant)},
					}}},
				}}},
			}}
		}
		var portsArr KrmArray
		if r.protocol == netpol.RuleProtoTCP || r.protocol == netpol.RuleProtoUDP {
			protoStr := "TCP"
			if r.protocol == netpol.RuleProtoUDP {
				protoStr = "UDP"
			}
			// endPort < port < protocol
			pf := make([]KrmField, 0, 3)
			if r.ports != nil {
				if r.ports.max > r.ports.min {
					pf = append(pf, KrmField{Key: "endPort", Value: KrmInt(r.ports.max)})
				}
				pf = append(pf, KrmField{Key: "port", Value: KrmInt(r.ports.min)})
			}
			pf = append(pf, KrmField{Key: "protocol", Value: KrmString(protoStr)})
			portsArr = KrmArray{KrmObject{Fields: pf}}
		}

		if r.direction == netpol.DirectionIngress {
			// from < ports
			rf := make([]KrmField, 0, 2)
			rf = append(rf, KrmField{Key: "from", Value: KrmArray{peer}})
			if len(portsArr) > 0 {
				rf = append(rf, KrmField{Key: "ports", Value: portsArr})
			}
			ingArr = append(ingArr, KrmObject{Fields: rf})
		} else {
			// ports < to
			rf := make([]KrmField, 0, 2)
			if len(portsArr) > 0 {
				rf = append(rf, KrmField{Key: "ports", Value: portsArr})
			}
			rf = append(rf, KrmField{Key: "to", Value: KrmArray{peer}})
			egrArr = append(egrArr, KrmObject{Fields: rf})
		}
	}

	// egress < ingress < podSelector < policyTypes
	fields := make([]KrmField, 0, 4)
	if len(egrArr) > 0 {
		fields = append(fields, KrmField{Key: "egress", Value: egrArr})
	}
	if len(ingArr) > 0 {
		fields = append(fields, KrmField{Key: "ingress", Value: ingArr})
	}
	fields = append(fields,
		KrmField{Key: "podSelector", Value: KrmObject{}},
		KrmField{Key: "policyTypes", Value: KrmArray{KrmString("Ingress"), KrmString("Egress")}},
	)
	return KrmObject{Fields: fields}
}

func encodeKrmConditions(conds []condIR) KrmArray {
	sorted := slices.Clone(conds)
	slices.SortFunc(sorted, func(a, b condIR) int {
		return strings.Compare(a.condType, b.condType)
	})
	arr := make(KrmArray, len(sorted))
	for i, c := range sorted {
		status := "Unknown"
		switch c.state {
		case "true":
			status = "True"
		case "false":
			status = "False"
		}
		// lastTransitionTime < reason < status < type
		cf := make([]KrmField, 0, 4)
		if c.hasSince {
			cf = append(cf, KrmField{Key: "lastTransitionTime", Value: KrmString(c.since)})
		}
		cf = append(cf,
			KrmField{Key: "reason", Value: KrmString(c.reason)},
			KrmField{Key: "status", Value: KrmString(status)},
			KrmField{Key: "type", Value: KrmString(c.condType)},
		)
		arr[i] = KrmObject{Fields: cf}
	}
	return arr
}

func encodeKrmReplicaSetStatus(s workloadStatusIR) KrmObject {
	// conditions < observedGeneration < readyReplicas < replicas
	fields := make([]KrmField, 0, 4)
	if len(s.conditions) > 0 {
		fields = append(fields, KrmField{Key: "conditions", Value: encodeKrmConditions(s.conditions)})
	}
	if s.hasObsGen {
		fields = append(fields, KrmField{Key: "observedGeneration", Value: KrmInt(s.observedGen)})
	}
	if s.hasReady {
		fields = append(fields, KrmField{Key: "readyReplicas", Value: KrmInt(s.readyUnits)})
	}
	if s.hasCurrent {
		fields = append(fields, KrmField{Key: "replicas", Value: KrmInt(s.currentUnits)})
	}
	return KrmObject{Fields: fields}
}

func encodeKrmPodStatus(s unitStatusIR) KrmObject {
	// conditions < containerStatuses < observedGeneration < phase
	fields := make([]KrmField, 0, 4)
	if len(s.conditions) > 0 {
		fields = append(fields, KrmField{Key: "conditions", Value: encodeKrmConditions(s.conditions)})
	}
	if len(s.containers) > 0 {
		sorted := slices.Clone(s.containers)
		slices.SortFunc(sorted, func(a, b containerStatusIR) int {
			return strings.Compare(a.name, b.name)
		})
		csArr := make(KrmArray, len(sorted))
		for i, cs := range sorted {
			var stateObj KrmObject
			switch cs.state {
			case "running":
				stateObj = KrmObject{Fields: []KrmField{{Key: "running", Value: KrmObject{}}}}
			case "exited":
				stateObj = KrmObject{Fields: []KrmField{
					{Key: "terminated", Value: KrmObject{Fields: []KrmField{
						{Key: "exitCode", Value: KrmInt(cs.lastExitCode)},
					}}},
				}}
			default:
				stateObj = KrmObject{Fields: []KrmField{{Key: "waiting", Value: KrmObject{}}}}
			}
			// lastState < name < restartCount < state
			csf := make([]KrmField, 0, 4)
			if cs.state != "exited" && cs.hasLastExit {
				csf = append(csf, KrmField{Key: "lastState", Value: KrmObject{Fields: []KrmField{
					{Key: "terminated", Value: KrmObject{Fields: []KrmField{
						{Key: "exitCode", Value: KrmInt(cs.lastExitCode)},
					}}},
				}}})
			}
			csf = append(csf, KrmField{Key: "name", Value: KrmString(cs.name)})
			if s.hasRestart {
				csf = append(csf, KrmField{Key: "restartCount", Value: KrmInt(s.restartCount)})
			}
			csf = append(csf, KrmField{Key: "state", Value: stateObj})
			csArr[i] = KrmObject{Fields: csf}
		}
		fields = append(fields, KrmField{Key: "containerStatuses", Value: csArr})
	}
	if s.hasObsGen {
		fields = append(fields, KrmField{Key: "observedGeneration", Value: KrmInt(s.observedGen)})
	}
	if s.hasPhase {
		var phase string
		switch s.phase {
		case "pending":
			phase = "Pending"
		case "running":
			phase = "Running"
		case "succeeded":
			phase = "Succeeded"
		case "failed":
			phase = "Failed"
		}
		fields = append(fields, KrmField{Key: "phase", Value: KrmString(phase)})
	}
	return KrmObject{Fields: fields}
}
