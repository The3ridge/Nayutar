package k8smap

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func rec(fields ...lkal.Field) lkal.Record {
	return lkal.Record{Fields: fields}
}

func fld(k string, v lkal.Value) lkal.Field {
	return lkal.Field{Key: k, Value: v}
}

func kobj(fields ...KrmField) KrmObject {
	return KrmObject{Fields: fields}
}

func kfld(k string, v KrmValue) KrmField {
	return KrmField{Key: k, Value: v}
}

func lkalField(r lkal.Record, path ...string) (lkal.Value, bool) {
	var cur lkal.Value = r
	for _, key := range path {
		recVal, ok := cur.(lkal.Record)
		if !ok {
			return nil, false
		}
		v, ok := getLKALField(recVal, key)
		if !ok {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

func shuffleLKAL(rng *rand.Rand, v lkal.Value) lkal.Value {
	switch val := v.(type) {
	case lkal.Record:
		fs := make([]lkal.Field, len(val.Fields))
		for i, f := range val.Fields {
			fs[i] = lkal.Field{Key: f.Key, Value: shuffleLKAL(rng, f.Value)}
		}
		rng.Shuffle(len(fs), func(i, j int) { fs[i], fs[j] = fs[j], fs[i] })
		return lkal.Record{Fields: fs}
	case lkal.List:
		out := make(lkal.List, len(val))
		for i, elem := range val {
			out[i] = shuffleLKAL(rng, elem)
		}
		return out
	case lkal.Ref:
		return lkal.Ref(slices.Clone(val))
	default:
		return v
	}
}

func shuffleKrm(rng *rand.Rand, v KrmValue) KrmValue {
	switch val := v.(type) {
	case KrmObject:
		fs := make([]KrmField, len(val.Fields))
		for i, f := range val.Fields {
			fs[i] = KrmField{Key: f.Key, Value: shuffleKrm(rng, f.Value)}
		}
		rng.Shuffle(len(fs), func(i, j int) { fs[i], fs[j] = fs[j], fs[i] })
		return KrmObject{Fields: fs}
	case KrmArray:
		out := make(KrmArray, len(val))
		for i, elem := range val {
			out[i] = shuffleKrm(rng, elem)
		}
		return out
	default:
		return v
	}
}

func sampleWorkloadDoc() lkal.Record {
	containers, err := orderedset.FromKeyedSlice([]lkal.Record{
		rec(
			fld("name", lkal.String("web")),
			fld("image", lkal.String("registry.example/web:1.0")),
			fld("command", lkal.List{lkal.String("/bin/web")}),
			fld("args", lkal.List{lkal.String("--port"), lkal.String("8080")}),
			fld("env", rec(
				fld("LOG_LEVEL", lkal.String("info")),
				fld("MODE", lkal.String("prod")),
			)),
			fld("mounts", rec(
				fld("cfg", rec(
					fld("source", lkal.String("/var/lib/cfg")),
					fld("destination", lkal.String("/etc/app")),
					fld("options", lkal.List{lkal.String("ro")}),
				)),
				fld("data", rec(
					fld("source", lkal.String("/var/lib/data")),
					fld("destination", lkal.String("/data")),
				)),
			)),
			fld("workingDir", lkal.String("/app")),
		),
	}, "name")
	if err != nil {
		panic(err)
	}
	return rec(
		fld("meta", rec(
			fld("group", lkal.String("work.nayutar")),
			fld("kind", lkal.String("workload")),
			fld("name", lkal.String("web")),
			fld("labels", rec(fld("app", lkal.String("web")), fld("tier", lkal.String("frontend")))),
			fld("uid", lkal.String("01234567-89ab-cdef-0123-456789abcdef")),
			fld("generation", lkal.Int(3)),
			fld("revision", lkal.Int(42)),
		)),
		fld("spec", rec(
			fld("replicas", lkal.Int(2)),
			fld("template", rec(
				fld("containers", containers),
				fld("runtimeClass", lkal.String("runc")),
				fld("restart", lkal.Enum("always")),
				fld("stopGraceMs", lkal.Int(15000)),
			)),
			fld("refs", rec(
				fld("APP_CFG", lkal.Ref{"configmap", "app-cfg", "spec", "data", "config.json"}),
				fld("DB_PASS", lkal.Ref{"secret", "db-creds", "spec", "data", "password"}),
				fld("EXTRA_", lkal.Ref{"configmap", "extra-cm"}),
				fld("SEC_", lkal.Ref{"secret", "extra-sec"}),
			)),
		)),
		fld("status", rec(
			fld("observedGeneration", lkal.Int(3)),
			fld("currentUnits", lkal.Int(2)),
			fld("readyUnits", lkal.Int(1)),
			fld("condition", rec(
				fld("Progressing", rec(
					fld("state", lkal.Enum("true")),
					fld("reason", lkal.String("Reconciling")),
					fld("since", lkal.String("2026-11-28T01:02:03Z")),
				)),
				fld("Ready", rec(
					fld("state", lkal.Enum("false")),
					fld("reason", lkal.String("WaitingForUnits")),
					fld("since", lkal.String("2026-11-28T01:02:04Z")),
				)),
			)),
		)),
	)
}

func sampleUnitDoc() lkal.Record {
	containers, err := orderedset.FromKeyedSlice([]lkal.Record{
		rec(
			fld("name", lkal.String("web")),
			fld("image", lkal.String("registry.example/web:1.0")),
			fld("env", rec(fld("FOO", lkal.String("bar")))),
		),
	}, "name")
	if err != nil {
		panic(err)
	}
	return rec(
		fld("meta", rec(
			fld("group", lkal.String("work.nayutar")),
			fld("kind", lkal.String("unit")),
			fld("name", lkal.String("web-0")),
			fld("labels", rec(fld("app", lkal.String("web")))),
			fld("uid", lkal.String("fedcba98-7654-3210-fedc-ba9876543210")),
			fld("generation", lkal.Int(2)),
			fld("revision", lkal.Int(7)),
		)),
		fld("spec", rec(
			fld("containers", containers),
			fld("runtimeClass", lkal.String("runc")),
			fld("restart", lkal.Enum("onFailure")),
			fld("stopGraceMs", lkal.Int(10000)),
			fld("refs", rec(
				fld("TOKEN", lkal.Ref{"secret", "api-tok", "spec", "data", "token"}),
			)),
			fld("placement", rec(
				fld("node", lkal.String("worker-1")),
				fld("epoch", lkal.Int(1)),
			)),
		)),
		fld("status", rec(
			fld("observedGeneration", lkal.Int(2)),
			fld("phase", lkal.Enum("running")),
			fld("restartCount", lkal.Int(1)),
			fld("lastExitCode", lkal.Int(137)),
			fld("containers", rec(
				fld("web", rec(
					fld("state", lkal.Enum("running")),
					fld("lastExitCode", lkal.Int(137)),
				)),
			)),
			fld("condition", rec(
				fld("Ready", rec(
					fld("state", lkal.Enum("true")),
					fld("reason", lkal.String("ContainerRunning")),
					fld("since", lkal.String("2026-11-28T02:00:00Z")),
				)),
				fld("Scheduled", rec(
					fld("state", lkal.Enum("true")),
					fld("reason", lkal.String("Placed")),
					fld("since", lkal.String("2026-11-28T01:59:59Z")),
				)),
			)),
		)),
	)
}

func sampleSecretDoc() lkal.Record {
	return rec(
		fld("meta", rec(
			fld("kind", lkal.String("secret")),
			fld("name", lkal.String("db-creds")),
			fld("uid", lkal.String("11111111-2222-3333-4444-555555555555")),
			fld("generation", lkal.Int(1)),
		)),
		fld("spec", rec(
			fld("data", rec(
				fld("note", lkal.String("日本語")),
				fld("password", lkal.String("secret")),
				fld("user", lkal.String("admin")),
			)),
		)),
	)
}

func sampleConfigMapDoc() lkal.Record {
	return rec(
		fld("meta", rec(
			fld("kind", lkal.String("configmap")),
			fld("name", lkal.String("app-cfg")),
			fld("labels", rec(fld("env", lkal.String("prod")))),
		)),
		fld("spec", rec(
			fld("data", rec(
				fld("config.json", lkal.String(`{"debug":false}`)),
			)),
		)),
	)
}

func sampleNetpolDoc() lkal.Record {
	rules, err := orderedset.FromKeyedSlice([]lkal.Record{
		rec(
			fld("name", lkal.String("ingress-0")),
			fld("direction", lkal.Enum("ingress")),
			fld("peerTenant", lkal.String("frontend")),
			fld("protocol", lkal.Enum("tcp")),
			fld("ports", rec(fld("min", lkal.Int(443)), fld("max", lkal.Int(443)))),
		),
		rec(
			fld("name", lkal.String("ingress-1")),
			fld("direction", lkal.Enum("ingress")),
			fld("peerCIDR", lkal.String("10.20.0.0/16")),
			fld("protocol", lkal.Enum("any")),
		),
		rec(
			fld("name", lkal.String("egress-0")),
			fld("direction", lkal.Enum("egress")),
			fld("peerTenant", lkal.String("db")),
			fld("protocol", lkal.Enum("tcp")),
			fld("ports", rec(fld("min", lkal.Int(5432)), fld("max", lkal.Int(5439)))),
		),
		rec(
			fld("name", lkal.String("egress-1")),
			fld("direction", lkal.Enum("egress")),
			fld("peerCIDR", lkal.String("2001:db8::/32")),
			fld("protocol", lkal.Enum("udp")),
		),
	}, "name")
	if err != nil {
		panic(err)
	}
	return rec(
		fld("meta", rec(
			fld("group", lkal.String("net.nayutar")),
			fld("kind", lkal.String("networkpolicy")),
			fld("name", lkal.String("backend-policy")),
			fld("uid", lkal.String("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee")),
			fld("generation", lkal.Int(1)),
		)),
		fld("spec", rec(
			fld("intraTenant", lkal.Enum("allow")),
			fld("rules", rules),
		)),
	)
}

func validateWithKindSchema(t *testing.T, ks *resource.KindSchema, doc lkal.Record) {
	t.Helper()
	if err := envelope.CheckShape(doc); err != nil {
		t.Fatalf("envelope.CheckShape failed: %v", err)
	}
	obj, err := envelope.Object(doc)
	if err != nil {
		t.Fatalf("envelope.Object failed: %v", err)
	}
	if specVal, ok := getLKALRecord(doc, "spec"); ok {
		specDoc := lkal.Record{Fields: []lkal.Field{{Key: "spec", Value: specVal}}}
		completed, err := ks.Schema().Complete(specDoc)
		if err != nil {
			t.Fatalf("KindSchema.Schema().Complete failed: %v", err)
		}
		if err := ks.Schema().ValidateValue(completed); err != nil {
			t.Fatalf("KindSchema.Schema().ValidateValue failed: %v", err)
		}
	}
	qkind, err := keyspace.QualifiedKind(obj.Group, obj.Kind)
	if err != nil {
		t.Fatalf("keyspace.QualifiedKind failed: %v", err)
	}
	refSchema := refs.Schema{qkind: ks.RefRules()}
	if _, err := refs.Prepare(refs.Input{Source: obj, Schema: refSchema, Next: doc}); err != nil {
		t.Fatalf("refs.Prepare failed: %v", err)
	}
}

func TestRoundTripAllFiveKindsAndSchemas(t *testing.T) {
	netpolKS, err := netpol.KindSchema()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name         string
		tenant       string
		doc          lkal.Record
		wantBaseline bool
		schema       *resource.KindSchema
	}{
		{"workload", "tenant-a", sampleWorkloadDoc(), false, work.WorkloadSchema()},
		{"unit", "tenant-a", sampleUnitDoc(), false, work.UnitSchema()},
		{"secret", "tenant-b", sampleSecretDoc(), false, work.SecretSchema()},
		{"configmap", "tenant-b", sampleConfigMapDoc(), false, work.ConfigMapSchema()},
		{"networkpolicy", "backend", sampleNetpolDoc(), true, netpolKS},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !IsCanonicalDoc(tc.doc) {
				t.Fatalf("expected sample %s to be canonical", tc.name)
			}
			validateWithKindSchema(t, tc.schema, tc.doc)

			krmRes, err := ToKRM(tc.tenant, tc.doc)
			if err != nil {
				t.Fatalf("ToKRM failed: %v", err)
			}
			if (krmRes.Baseline != nil) != tc.wantBaseline {
				t.Fatalf("Baseline present = %v, want %v", krmRes.Baseline != nil, tc.wantBaseline)
			}
			if tc.wantBaseline {
				wantBase, err := DefaultDenyAllPolicy(tc.tenant)
				if err != nil {
					t.Fatal(err)
				}
				if !KrmEqual(*krmRes.Baseline, wantBase) {
					t.Fatalf("baseline mismatch:\ngot:  %#v\nwant: %#v", *krmRes.Baseline, wantBase)
				}
			}

			if tc.name == "secret" {
				dataVal, ok := krmRes.Primary.Get("data")
				if !ok {
					t.Fatal("secret KRM missing data")
				}
				dataObj := dataVal.(KrmObject)
				if pw, _ := dataObj.Get("password"); pw != KrmString("c2VjcmV0") {
					t.Fatalf("secret password = %#v, want base64 c2VjcmV0", pw)
				}
				if usr, _ := dataObj.Get("user"); usr != KrmString("YWRtaW4=") {
					t.Fatalf("secret user = %#v, want base64 YWRtaW4=", usr)
				}
				if note, _ := dataObj.Get("note"); note != KrmString("5pel5pys6Kqe") {
					t.Fatalf("secret note = %#v, want base64 5pel5pys6Kqe", note)
				}
			}

			// Verify plain JSON round-trip of Primary (zero YAML).
			rawJSON, err := MarshalKrmJSON(krmRes.Primary)
			if err != nil {
				t.Fatalf("MarshalKrmJSON failed: %v", err)
			}
			parsedKRM, err := ParseKrmJSON(rawJSON)
			if err != nil {
				t.Fatalf("ParseKrmJSON failed: %v", err)
			}
			if !KrmEqual(parsedKRM, krmRes.Primary) {
				t.Fatalf("JSON round-trip altered KRM tree")
			}

			back, err := FromKRM(ModeStrict, parsedKRM)
			if err != nil {
				t.Fatalf("FromKRM(ModeStrict) failed: %v", err)
			}
			if back.Tenant != tc.tenant {
				t.Fatalf("tenant = %q, want %q", back.Tenant, tc.tenant)
			}
			if len(back.DroppedFields) != 0 {
				t.Fatalf("ModeStrict dropped fields: %v", back.DroppedFields)
			}
			if !lkal.Equal(back.Doc, tc.doc) {
				t.Fatalf("round-trip mismatch:\ngot:  %#v\nwant: %#v", back.Doc, tc.doc)
			}
			if metaRec, ok := getLKALRecord(back.Doc, "meta"); !ok {
				t.Fatal("missing meta in round-tripped doc")
			} else if _, leaked := getLKALField(metaRec, "namespace"); leaked {
				t.Fatal("meta/namespace leaked into envelope")
			}
			validateWithKindSchema(t, tc.schema, back.Doc)

			if tc.name == "networkpolicy" {
				specRec, _ := getLKALRecord(back.Doc, "spec")
				rulesRec, _ := getLKALRecord(specRec, "rules")
				es, err := orderedset.Entries(rulesRec)
				if err != nil {
					t.Fatalf("orderedset.Entries failed: %v", err)
				}
				wantKeys := []string{"ingress-0", "ingress-1", "egress-0", "egress-1"}
				wantOrders := []int64{10, 20, 30, 40}
				if len(es) != len(wantKeys) {
					t.Fatalf("got %d rules, want %d", len(es), len(wantKeys))
				}
				for i, e := range es {
					if e.Key != wantKeys[i] || e.Order != wantOrders[i] {
						t.Fatalf("rule[%d] = (%q, %d), want (%q, %d)", i, e.Key, e.Order, wantKeys[i], wantOrders[i])
					}
				}
				if _, err := netpol.DecodeTenantPolicySpec(back.Tenant, specRec, nil); err != nil {
					t.Fatalf("netpol.DecodeTenantPolicySpec failed: %v", err)
				}
			}
		})
	}
}

func TestStoredEnvelopeInvariantOnFromKRM(t *testing.T) {
	// Secret with uid & generation, no revision -> Envelope.CheckStored must pass.
	doc := sampleSecretDoc()
	krmRes, err := ToKRM("alpha", doc)
	if err != nil {
		t.Fatal(err)
	}
	back, err := FromKRM(ModeStrict, krmRes.Primary)
	if err != nil {
		t.Fatal(err)
	}
	if err := envelope.CheckStored(back.Doc); err != nil {
		t.Fatalf("CheckStored failed: %v", err)
	}
}

func TestModeStrictVsOracleProject(t *testing.T) {
	podKRM := kobj(
		kfld("apiVersion", KrmString("v1")),
		kfld("kind", KrmString("Pod")),
		kfld("metadata", kobj(
			kfld("name", KrmString("web-0")),
			kfld("namespace", KrmString("tenant-a")),
			kfld("annotations", kobj(kfld("k8s.io/note", KrmString("hello")))),
			kfld("creationTimestamp", KrmString("2026-11-28T00:00:00Z")),
			kfld("finalizers", KrmArray{KrmString("example.com/cleanup")}),
			kfld("managedFields", KrmArray{kobj(kfld("manager", KrmString("kube-controller-manager")))}),
			kfld("ownerReferences", KrmArray{kobj(
				kfld("apiVersion", KrmString("apps/v1")),
				kfld("kind", KrmString("ReplicaSet")),
				kfld("name", KrmString("web")),
				kfld("controller", KrmBool(true)),
				kfld("blockOwnerDeletion", KrmBool(true)),
				kfld("uid", KrmString("01234567-89ab-cdef-0123-456789abcdef")),
			)}),
		)),
		kfld("spec", kobj(
			kfld("dnsPolicy", KrmString("ClusterFirst")),
			kfld("serviceAccountName", KrmString("default")),
			kfld("volumes", KrmArray{
				kobj(kfld("name", KrmString("sa-tok")), kfld("projected", kobj())),
			}),
			kfld("containers", KrmArray{kobj(
				kfld("name", KrmString("main")),
				kfld("image", KrmString("nginx:1.27")),
				kfld("imagePullPolicy", KrmString("IfNotPresent")),
				kfld("ports", KrmArray{kobj(kfld("containerPort", KrmInt(80)))}),
				kfld("volumeMounts", KrmArray{
					kobj(kfld("name", KrmString("sa-tok")), kfld("mountPath", KrmString("/var/run/secrets"))),
				}),
			)}),
		)),
		kfld("status", kobj(
			kfld("phase", KrmString("Running")),
			kfld("podIP", KrmString("10.244.0.5")),
			kfld("conditions", KrmArray{kobj(
				kfld("type", KrmString("Ready")),
				kfld("status", KrmString("True")),
				kfld("reason", KrmString("PodReady")),
				kfld("message", KrmString("all containers ready")),
				kfld("lastTransitionTime", KrmString("2026-11-28T04:00:00Z")),
			)}),
		)),
	)

	// Strict mode must reject unsupported fields fail-closed.
	if _, err := FromKRM(ModeStrict, podKRM); !errors.Is(err, ErrSentinelUnsupportedFeature) {
		t.Fatalf("ModeStrict error = %v, want ErrUnsupportedFeature", err)
	}

	// OracleProject mode strips unsupported fields with an explicit sorted loss record,
	// maps ownerReferences[0] -> spec/owner, and materializes krmDefaults (restart=.always, stopGraceMs=30000).
	proj, err := FromKRM(ModeOracleProject, podKRM)
	if err != nil {
		t.Fatalf("ModeOracleProject failed: %v", err)
	}
	if proj.Tenant != "tenant-a" {
		t.Fatalf("tenant = %q, want tenant-a", proj.Tenant)
	}
	wantDropped := []string{
		"metadata.annotations",
		"metadata.creationTimestamp",
		"metadata.finalizers",
		"metadata.managedFields",
		"metadata.ownerReferences[0].blockOwnerDeletion",
		"metadata.ownerReferences[0].controller",
		"metadata.ownerReferences[0].uid",
		"spec.containers[0].imagePullPolicy",
		"spec.containers[0].ports",
		"spec.containers[0].volumeMounts.sa-tok",
		"spec.dnsPolicy",
		"spec.serviceAccountName",
		"spec.volumes.sa-tok",
		"status.conditions.Ready.message",
		"status.podIP",
	}
	if !slices.Equal(proj.DroppedFields, wantDropped) {
		t.Fatalf("DroppedFields mismatch:\ngot:  %v\nwant: %v", proj.DroppedFields, wantDropped)
	}
	validateWithKindSchema(t, work.UnitSchema(), proj.Doc)

	specRec, _ := getLKALRecord(proj.Doc, "spec")
	ownerVal, hasOwner := getLKALField(specRec, "owner")
	if !hasOwner || !lkal.Equal(ownerVal, lkal.Ref{"workload.work.nayutar", "web"}) {
		t.Fatalf("projected owner = %#v (present=%v), want &workload.work.nayutar/web", ownerVal, hasOwner)
	}
	if rc, _ := getLKALField(specRec, "runtimeClass"); rc != lkal.String("runc") {
		t.Fatalf("projected runtimeClass = %#v, want runc from krmDefaults", rc)
	}
	if r, _ := getLKALField(specRec, "restart"); r != lkal.Enum("always") {
		t.Fatalf("projected restart = %#v, want .always from krmDefaults", r)
	}
	if sg, _ := getLKALField(specRec, "stopGraceMs"); sg != lkal.Int(30000) {
		t.Fatalf("projected stopGraceMs = %#v, want 30000 from krmDefaults", sg)
	}
	// Because proj.Doc carries spec/owner, ToKRM must reject it fail-closed.
	if _, err := ToKRM(proj.Tenant, proj.Doc); !errors.Is(err, ErrSentinelUnsupportedFeature) {
		t.Fatalf("ToKRM on unit with spec/owner = %v, want ErrUnsupportedFeature", err)
	}

	// Without ownerReferences, projected Pod must be canonical and round-trippable via ToKRM.
	noOwnerPod := CloneKrmObject(podKRM)
	metaVal, _ := noOwnerPod.Get("metadata")
	metaObj := metaVal.(KrmObject)
	filteredMeta := make([]KrmField, 0, len(metaObj.Fields))
	for _, f := range metaObj.Fields {
		if f.Key != "ownerReferences" {
			filteredMeta = append(filteredMeta, f)
		}
	}
	for i := range noOwnerPod.Fields {
		if noOwnerPod.Fields[i].Key == "metadata" {
			noOwnerPod.Fields[i].Value = KrmObject{Fields: filteredMeta}
		}
	}
	proj2, err := FromKRM(ModeOracleProject, noOwnerPod)
	if err != nil {
		t.Fatalf("ModeOracleProject (no owner) failed: %v", err)
	}
	if !IsCanonicalDoc(proj2.Doc) {
		t.Fatal("projected doc without ownerReferences must be canonical")
	}
}

func TestADR0047Decisions(t *testing.T) {
	basePod := func(metaExtra []KrmField, specFields []KrmField, status *KrmObject) KrmObject {
		meta := []KrmField{
			kfld("name", KrmString("p1")),
			kfld("namespace", KrmString("t1")),
		}
		meta = append(meta, metaExtra...)
		top := []KrmField{
			kfld("apiVersion", KrmString("v1")),
			kfld("kind", KrmString("Pod")),
			kfld("metadata", KrmObject{Fields: meta}),
			kfld("spec", KrmObject{Fields: specFields}),
		}
		if status != nil {
			top = append(top, kfld("status", *status))
		}
		return KrmObject{Fields: top}
	}
	baseRS := func(name string, selLabels KrmObject, tmplMeta *KrmObject, podSpecFields []KrmField, status *KrmObject) KrmObject {
		tmplFields := []KrmField{
			kfld("spec", KrmObject{Fields: podSpecFields}),
		}
		if tmplMeta != nil {
			tmplFields = append([]KrmField{kfld("metadata", *tmplMeta)}, tmplFields...)
		}
		top := []KrmField{
			kfld("apiVersion", KrmString("apps/v1")),
			kfld("kind", KrmString("ReplicaSet")),
			kfld("metadata", kobj(kfld("name", KrmString(name)), kfld("namespace", KrmString("t1")))),
			kfld("spec", kobj(
				kfld("replicas", KrmInt(2)),
				kfld("selector", kobj(kfld("matchLabels", selLabels))),
				kfld("template", KrmObject{Fields: tmplFields}),
			)),
		}
		if status != nil {
			top = append(top, kfld("status", *status))
		}
		return KrmObject{Fields: top}
	}
	baseNP := func(specFields ...KrmField) KrmObject {
		return kobj(
			kfld("apiVersion", KrmString("networking.k8s.io/v1")),
			kfld("kind", KrmString("NetworkPolicy")),
			kfld("metadata", kobj(kfld("name", KrmString("np1")), kfld("namespace", KrmString("t1")))),
			kfld("spec", KrmObject{Fields: specFields}),
		)
	}

	t.Run("D1 krmDefaults materialized explicitly in FromKRM and ToKRM", func(t *testing.T) {
		pod := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(
				kfld("name", KrmString("main")),
				kfld("image", KrmString("img:1")),
				kfld("env", KrmArray{kobj(kfld("name", KrmString("EMPTY_VAR")))}),
			)}),
		}, nil)
		res, err := FromKRM(ModeStrict, pod)
		if err != nil {
			t.Fatalf("FromKRM(ModeStrict) failed: %v", err)
		}
		if len(res.DroppedFields) != 0 {
			t.Fatalf("DroppedFields = %v, want empty", res.DroppedFields)
		}
		specRec, _ := getLKALRecord(res.Doc, "spec")
		if rc, _ := getLKALField(specRec, "runtimeClass"); rc != lkal.String("runc") {
			t.Fatalf("runtimeClass = %#v, want runc", rc)
		}
		if r, _ := getLKALField(specRec, "restart"); r != lkal.Enum("always") {
			t.Fatalf("restart = %#v, want .always", r)
		}
		if sg, _ := getLKALField(specRec, "stopGraceMs"); sg != lkal.Int(30000) {
			t.Fatalf("stopGraceMs = %#v, want 30000", sg)
		}
		if ev, ok := lkalField(res.Doc, "spec", "containers", "main", "env", "EMPTY_VAR"); !ok || ev != lkal.String("") {
			t.Fatalf("EMPTY_VAR = %#v (ok=%v), want empty string", ev, ok)
		}

		// Unit omitting restart, stopGraceMs, and runtimeClass gets Nayutar schema defaults (.onFailure, 10000ms, omitted runtimeClassName).
		minimalUnit := rec(
			fld("meta", rec(
				fld("group", lkal.String("work.nayutar")),
				fld("kind", lkal.String("unit")),
				fld("name", lkal.String("u1")),
			)),
			fld("spec", rec(
				fld("containers", rec(
					fld("app", rec(fld("order", lkal.Int(10)), fld("image", lkal.String("img:1")))),
				)),
			)),
		)
		out, err := ToKRM("t1", minimalUnit)
		if err != nil {
			t.Fatalf("ToKRM(minimalUnit) failed: %v", err)
		}
		spVal, _ := out.Primary.Get("spec")
		spObj := spVal.(KrmObject)
		if rp, _ := spObj.Get("restartPolicy"); rp != KrmString("OnFailure") {
			t.Fatalf("restartPolicy = %#v, want OnFailure", rp)
		}
		if tg, _ := spObj.Get("terminationGracePeriodSeconds"); tg != KrmInt(10) {
			t.Fatalf("terminationGracePeriodSeconds = %#v, want 10", tg)
		}
		if _, hasRC := spObj.Get("runtimeClassName"); hasRC {
			t.Fatal("default runtimeClass runc must omit runtimeClassName in KRM")
		}
	})

	t.Run("D2 custom selector, template labels, and preserved real container name", func(t *testing.T) {
		customSel := kobj(kfld("app", KrmString("web")))
		customMeta := kobj(kfld("labels", kobj(kfld("app", KrmString("web")))))
		rs := baseRS("web", customSel, &customMeta, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("app")), kfld("image", KrmString("img:1")))}),
		}, nil)
		if _, err := FromKRM(ModeStrict, rs); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("ModeStrict error = %v, want ErrUnsupportedFeature", err)
		}
		proj, err := FromKRM(ModeOracleProject, rs)
		if err != nil {
			t.Fatalf("ModeOracleProject failed: %v", err)
		}
		want := []string{
			"spec.selector.matchLabels",
			"spec.template.metadata.labels",
		}
		if !slices.Equal(proj.DroppedFields, want) {
			t.Fatalf("DroppedFields = %v, want %v", proj.DroppedFields, want)
		}
		if img, ok := lkalField(proj.Doc, "spec", "template", "containers", "app", "image"); !ok || img != lkal.String("img:1") {
			t.Fatalf("preserved container app image = %#v (ok=%v), want img:1", img, ok)
		}

		// Missing template.metadata entirely must also fail strict and record spec.template.metadata.labels in oracleProject.
		canonSel := kobj(kfld(workloadSelectorLabelKey, KrmString("web")))
		rsNoMeta := baseRS("web", canonSel, nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, nil)
		if _, err := FromKRM(ModeStrict, rsNoMeta); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("missing template metadata strict error = %v, want ErrUnsupportedFeature", err)
		}
		projNoMeta, err := FromKRM(ModeOracleProject, rsNoMeta)
		if err != nil {
			t.Fatalf("missing template metadata oracle failed: %v", err)
		}
		if !slices.Equal(projNoMeta.DroppedFields, []string{"spec.template.metadata.labels"}) {
			t.Fatalf("missing template metadata DroppedFields = %v", projNoMeta.DroppedFields)
		}
	})

	t.Run("D2 NetworkPolicy effective policyTypes and ignored rule side", func(t *testing.T) {
		// Omitted policyTypes WITH spec.egress present -> effective {Ingress, Egress}, accepted in both modes!
		npImplicitBoth := baseNP(
			kfld("podSelector", kobj()),
			kfld("egress", KrmArray{kobj(
				kfld("to", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.0.0/24")))))}),
				kfld("ports", KrmArray{}),
			)}),
		)
		resStrict, err := FromKRM(ModeStrict, npImplicitBoth)
		if err != nil {
			t.Fatalf("omitted policyTypes with egress failed in strict: %v", err)
		}
		if len(resStrict.DroppedFields) != 0 {
			t.Fatalf("DroppedFields = %v, want empty", resStrict.DroppedFields)
		}

		// Omitted policyTypes WITHOUT spec.egress -> effective {Ingress}, rejected in strict, dropped in oracleProject.
		npImplicitIng := baseNP(kfld("podSelector", kobj()))
		if _, err := FromKRM(ModeStrict, npImplicitIng); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("omitted policyTypes without egress strict = %v, want ErrUnsupportedFeature", err)
		}
		projIng, err := FromKRM(ModeOracleProject, npImplicitIng)
		if err != nil {
			t.Fatalf("omitted policyTypes without egress oracle failed: %v", err)
		}
		if !slices.Equal(projIng.DroppedFields, []string{"spec.policyTypes"}) {
			t.Fatalf("DroppedFields = %v, want [spec.policyTypes]", projIng.DroppedFields)
		}

		// policyTypes: [Ingress] with spec.egress present -> drops spec.policyTypes AND spec.egress, does NOT emit egress rules!
		npIngWithEgr := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{KrmString("Ingress")}),
			kfld("ingress", KrmArray{kobj(
				kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.1.0.0/16")))))}),
			)}),
			kfld("egress", KrmArray{kobj(
				kfld("to", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.2.0.0/16")))))}),
			)}),
		)
		projIngWithEgr, err := FromKRM(ModeOracleProject, npIngWithEgr)
		if err != nil {
			t.Fatalf("policyTypes=[Ingress] with egress oracle failed: %v", err)
		}
		if !slices.Equal(projIngWithEgr.DroppedFields, []string{"spec.egress", "spec.policyTypes"}) {
			t.Fatalf("DroppedFields = %v, want [spec.egress spec.policyTypes]", projIngWithEgr.DroppedFields)
		}
		spRec, _ := getLKALRecord(projIngWithEgr.Doc, "spec")
		rulesRec, _ := getLKALRecord(spRec, "rules")
		if len(rulesRec.Fields) != 1 || rulesRec.Fields[0].Key != "ingress-0" {
			t.Fatalf("expected only ingress-0 rule, got %#v", rulesRec.Fields)
		}

		// policyTypes: [Egress] with spec.ingress present -> drops spec.policyTypes AND spec.ingress, does NOT emit ingress rules!
		npEgrWithIng := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{KrmString("Egress")}),
			kfld("ingress", KrmArray{kobj(
				kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.1.0.0/16")))))}),
			)}),
			kfld("egress", KrmArray{kobj(
				kfld("to", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.2.0.0/16")))))}),
			)}),
		)
		projEgrWithIng, err := FromKRM(ModeOracleProject, npEgrWithIng)
		if err != nil {
			t.Fatalf("policyTypes=[Egress] with ingress oracle failed: %v", err)
		}
		if !slices.Equal(projEgrWithIng.DroppedFields, []string{"spec.ingress", "spec.policyTypes"}) {
			t.Fatalf("DroppedFields = %v, want [spec.ingress spec.policyTypes]", projEgrWithIng.DroppedFields)
		}
		spRec, _ = getLKALRecord(projEgrWithIng.Doc, "spec")
		rulesRec, _ = getLKALRecord(spRec, "rules")
		if len(rulesRec.Fields) != 1 || rulesRec.Fields[0].Key != "egress-0" {
			t.Fatalf("expected only egress-0 rule, got %#v", rulesRec.Fields)
		}
	})

	t.Run("D2 EnvVar $(VAR) expansion rejected in strict and ToKRM, dropped in oracleProject", func(t *testing.T) {
		pod := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(
				kfld("name", KrmString("main")),
				kfld("image", KrmString("img:1")),
				kfld("env", KrmArray{
					kobj(kfld("name", KrmString("BASE")), kfld("value", KrmString("ok"))),
					kobj(kfld("name", KrmString("DERIVED")), kfld("value", KrmString("$(BASE)/sub"))),
				}),
			)}),
		}, nil)
		if _, err := FromKRM(ModeStrict, pod); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("strict $(VAR) error = %v, want ErrUnsupportedFeature", err)
		}
		proj, err := FromKRM(ModeOracleProject, pod)
		if err != nil {
			t.Fatalf("oracle $(VAR) failed: %v", err)
		}
		if !slices.Equal(proj.DroppedFields, []string{"spec.containers[0].env.DERIVED"}) {
			t.Fatalf("DroppedFields = %v", proj.DroppedFields)
		}
		if _, stillThere := lkalField(proj.Doc, "spec", "containers", "main", "env", "DERIVED"); stillThere {
			t.Fatal("DERIVED env var should have been omitted")
		}
		if v, _ := lkalField(proj.Doc, "spec", "containers", "main", "env", "BASE"); v != lkal.String("ok") {
			t.Fatalf("BASE = %#v, want ok", v)
		}

		// ToKRM must also reject env containing $(.
		unitWithExp := rec(
			fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("unit")), fld("name", lkal.String("u1")))),
			fld("spec", rec(fld("containers", rec(fld("main", rec(
				fld("order", lkal.Int(10)),
				fld("image", lkal.String("img:1")),
				fld("env", rec(fld("X", lkal.String("$(Y)")))),
			)))))),
		)
		if _, err := ToKRM("t1", unitWithExp); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("ToKRM $(Y) error = %v, want ErrUnsupportedFeature", err)
		}
	})

	t.Run("D2 Secret.data base64 validation and non-UTF8 handling", func(t *testing.T) {
		mkSecret := func(data KrmObject) KrmObject {
			return kobj(
				kfld("apiVersion", KrmString("v1")),
				kfld("kind", KrmString("Secret")),
				kfld("metadata", kobj(kfld("name", KrmString("s1")), kfld("namespace", KrmString("t1")))),
				kfld("data", data),
			)
		}
		for _, bad := range []string{"hunter2!", "abc", "AB==", "YWRt\naW4="} {
			for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
				if _, err := FromKRM(mode, mkSecret(kobj(kfld("k", KrmString(bad))))); !errors.Is(err, ErrSentinelMalformed) {
					t.Fatalf("Secret invalid base64 %q (%s) = %v, want ErrMalformed", bad, mode, err)
				}
			}
		}
		// Valid base64 but non-UTF-8 bytes (0xff, 0xfe -> "//4="):
		nonUTF8 := mkSecret(kobj(
			kfld("bin", KrmString("//4=")),
			kfld("txt", KrmString("YWRtaW4=")),
		))
		if _, err := FromKRM(ModeStrict, nonUTF8); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("Secret non-UTF8 strict = %v, want ErrUnsupportedFeature", err)
		}
		proj, err := FromKRM(ModeOracleProject, nonUTF8)
		if err != nil {
			t.Fatalf("Secret non-UTF8 oracle failed: %v", err)
		}
		if !slices.Equal(proj.DroppedFields, []string{"data.bin"}) {
			t.Fatalf("DroppedFields = %v, want [data.bin]", proj.DroppedFields)
		}
		spRec, _ := getLKALRecord(proj.Doc, "spec")
		dRec, _ := getLKALRecord(spRec, "data")
		if len(dRec.Fields) != 1 || dRec.Fields[0].Key != "txt" || dRec.Fields[0].Value != lkal.String("admin") {
			t.Fatalf("decoded secret data = %#v, want {txt: admin}", dRec.Fields)
		}
	})

	t.Run("D2 Secret/ConfigMap/NetworkPolicy status rejected in strict & ToKRM, dropped in oracle", func(t *testing.T) {
		krmObjs := []KrmObject{
			kobj(
				kfld("apiVersion", KrmString("v1")),
				kfld("kind", KrmString("Secret")),
				kfld("metadata", kobj(kfld("name", KrmString("s1")), kfld("namespace", KrmString("t1")))),
				kfld("status", kobj(kfld("observedGeneration", KrmInt(1)))),
			),
			kobj(
				kfld("apiVersion", KrmString("v1")),
				kfld("kind", KrmString("ConfigMap")),
				kfld("metadata", kobj(kfld("name", KrmString("cm1")), kfld("namespace", KrmString("t1")))),
				kfld("status", kobj(kfld("observedGeneration", KrmInt(1)))),
			),
			baseNP(kfld("podSelector", kobj()), kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")})),
		}
		krmObjs[2].Fields = append(krmObjs[2].Fields, kfld("status", kobj(kfld("observedGeneration", KrmInt(1)))))
		for _, obj := range krmObjs {
			if _, err := FromKRM(ModeStrict, obj); !errors.Is(err, ErrSentinelUnsupportedFeature) {
				t.Fatalf("FromKRM(strict) with status = %v, want ErrUnsupportedFeature", err)
			}
			proj, err := FromKRM(ModeOracleProject, obj)
			if err != nil {
				t.Fatalf("FromKRM(oracle) with status failed: %v", err)
			}
			if !slices.Equal(proj.DroppedFields, []string{"status"}) {
				t.Fatalf("DroppedFields = %v, want [status]", proj.DroppedFields)
			}
		}

		// ToKRM rejects valid status on Secret/ConfigMap/NetworkPolicy with ErrUnsupportedFeature,
		// and malformed status with ErrMalformed.
		for _, doc := range []lkal.Record{
			rec(fld("meta", rec(fld("kind", lkal.String("secret")), fld("name", lkal.String("s1")))), fld("status", rec(fld("observedGeneration", lkal.Int(1))))),
			rec(fld("meta", rec(fld("kind", lkal.String("configmap")), fld("name", lkal.String("cm1")))), fld("status", rec(fld("observedGeneration", lkal.Int(1))))),
			rec(fld("meta", rec(fld("group", lkal.String("net.nayutar")), fld("kind", lkal.String("networkpolicy")), fld("name", lkal.String("np1")))), fld("spec", rec()), fld("status", rec(fld("appliedGeneration", lkal.Int(1))))),
		} {
			if _, err := ToKRM("t1", doc); !errors.Is(err, ErrSentinelUnsupportedFeature) {
				t.Fatalf("ToKRM with valid status = %v, want ErrUnsupportedFeature", err)
			}
		}
		badSecretStatus := rec(
			fld("meta", rec(fld("kind", lkal.String("secret")), fld("name", lkal.String("s1")))),
			fld("status", rec(fld("condition", rec(fld("Bad/Type", rec(fld("state", lkal.Enum("true")), fld("reason", lkal.String("Ok")))))))),
		)
		if _, err := ToKRM("t1", badSecretStatus); !errors.Is(err, ErrSentinelMalformed) {
			t.Fatalf("ToKRM secret malformed status = %v, want ErrMalformed", err)
		}
	})

	t.Run("D2 & D5 dotted Pod spec.nodeName", func(t *testing.T) {
		dottedPod := basePod(nil, []KrmField{
			kfld("nodeName", KrmString("ip-10-0-0-1.ec2.internal")),
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, nil)
		if _, err := FromKRM(ModeStrict, dottedPod); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("dotted nodeName strict = %v, want ErrUnsupportedFeature", err)
		}
		proj, err := FromKRM(ModeOracleProject, dottedPod)
		if err != nil {
			t.Fatalf("dotted nodeName oracle failed: %v", err)
		}
		if !slices.Equal(proj.DroppedFields, []string{"spec.nodeName"}) {
			t.Fatalf("DroppedFields = %v, want [spec.nodeName]", proj.DroppedFields)
		}
		spRec, _ := getLKALRecord(proj.Doc, "spec")
		if _, hasPl := getLKALField(spRec, "placement"); hasPl {
			t.Fatal("dotted nodeName must not populate spec/placement")
		}

		badNodePod := basePod(nil, []KrmField{
			kfld("nodeName", KrmString("Bad_Node!")),
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, nil)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, badNodePod); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("invalid nodeName (%s) = %v, want ErrMalformed", mode, err)
			}
		}
	})

	t.Run("D3 removed status mappings and lastExitCode state vs lastState and reason-less condition", func(t *testing.T) {
		// availableReplicas dropped in oracleProject, rejected in strict; desiredUnits rejected in ToKRM.
		canonSel := kobj(kfld(workloadSelectorLabelKey, KrmString("web")))
		canonMeta := kobj(kfld("labels", canonSel))
		rsSt := kobj(kfld("availableReplicas", KrmInt(3)), kfld("replicas", KrmInt(2)))
		rs := baseRS("web", canonSel, &canonMeta, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &rsSt)
		if _, err := FromKRM(ModeStrict, rs); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("availableReplicas strict = %v, want ErrUnsupportedFeature", err)
		}
		projRS, err := FromKRM(ModeOracleProject, rs)
		if err != nil {
			t.Fatalf("availableReplicas oracle failed: %v", err)
		}
		if !slices.Equal(projRS.DroppedFields, []string{"status.availableReplicas"}) {
			t.Fatalf("DroppedFields = %v", projRS.DroppedFields)
		}

		// Pod Unknown phase, nominatedNodeName, reason-less condition:
		podSt := kobj(
			kfld("phase", KrmString("Unknown")),
			kfld("nominatedNodeName", KrmString("n1")),
			kfld("conditions", KrmArray{
				kobj(kfld("type", KrmString("Ready")), kfld("status", KrmString("True")), kfld("lastProbeTime", KrmNull{})),
				kobj(kfld("type", KrmString("Scheduled")), kfld("status", KrmString("True")), kfld("reason", KrmString("Placed"))),
			}),
		)
		pod := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &podSt)
		if _, err := FromKRM(ModeStrict, pod); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("Unknown/nominatedNodeName/reasonless strict = %v, want ErrUnsupportedFeature", err)
		}
		projPod, err := FromKRM(ModeOracleProject, pod)
		if err != nil {
			t.Fatalf("Unknown/nominatedNodeName/reasonless oracle failed: %v", err)
		}
		wantPodDropped := []string{"status.conditions.Ready", "status.nominatedNodeName", "status.phase"}
		if !slices.Equal(projPod.DroppedFields, wantPodDropped) {
			t.Fatalf("DroppedFields = %v, want %v", projPod.DroppedFields, wantPodDropped)
		}
		stRec, _ := getLKALRecord(projPod.Doc, "status")
		if _, has := getLKALField(stRec, "phase"); has {
			t.Fatal("Unknown phase must not emit status/phase")
		}
		if _, has := getLKALField(stRec, "assignedNode"); has {
			t.Fatal("nominatedNodeName must not emit status/assignedNode")
		}
		condRec, _ := getLKALRecord(stRec, "condition")
		if len(condRec.Fields) != 1 || condRec.Fields[0].Key != "Scheduled" {
			t.Fatalf("expected only Scheduled condition, got %#v", condRec.Fields)
		}

		// Reason-less condition alone in ModeStrict must be ErrUnsupportedFeature (never ErrMalformed!).
		podNoReasonSt := kobj(
			kfld("conditions", KrmArray{
				kobj(kfld("type", KrmString("Ready")), kfld("status", KrmString("True"))),
			}),
		)
		podNoReason := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &podNoReasonSt)
		if _, err := FromKRM(ModeStrict, podNoReason); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("reason-less condition strict = %v, want ErrUnsupportedFeature", err)
		}

		// lastExitCode: Succeeded reads state.terminated.exitCode and ToKRM writes state.terminated.exitCode.
		succeededSt := kobj(
			kfld("phase", KrmString("Succeeded")),
			kfld("containerStatuses", KrmArray{kobj(
				kfld("name", KrmString("main")),
				kfld("state", kobj(kfld("terminated", kobj(kfld("exitCode", KrmInt(0)), kfld("reason", KrmString("Completed")))))),
				kfld("lastState", kobj(kfld("terminated", kobj(kfld("exitCode", KrmInt(137)))))),
			)}),
		)
		succeededPod := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &succeededSt)
		if _, err := FromKRM(ModeStrict, succeededPod); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("Succeeded with lastState strict = %v, want ErrUnsupportedFeature", err)
		}
		projSucc, err := FromKRM(ModeOracleProject, succeededPod)
		if err != nil {
			t.Fatalf("Succeeded oracle failed: %v", err)
		}
		wantSuccDrop := []string{"status.containerStatuses.main.lastState", "status.containerStatuses.main.state.terminated.reason"}
		if !slices.Equal(projSucc.DroppedFields, wantSuccDrop) {
			t.Fatalf("Succeeded DroppedFields = %v, want %v", projSucc.DroppedFields, wantSuccDrop)
		}
		stSucc, _ := getLKALRecord(projSucc.Doc, "status")
		if ec, _ := getLKALField(stSucc, "lastExitCode"); ec != lkal.Int(0) {
			t.Fatalf("Succeeded lastExitCode = %#v, want 0", ec)
		}
		if cs, ok := lkalField(projSucc.Doc, "status", "containers", "main", "state"); !ok || cs != lkal.Enum("exited") {
			t.Fatalf("Succeeded container state = %#v (ok=%v), want .exited", cs, ok)
		}
		krmSucc, err := ToKRM(projSucc.Tenant, projSucc.Doc)
		if err != nil {
			t.Fatalf("ToKRM(Succeeded unit) failed: %v", err)
		}
		backSucc, err := FromKRM(ModeStrict, krmSucc.Primary)
		if err != nil {
			t.Fatalf("FromKRM(ModeStrict, krmSucc) failed: %v", err)
		}
		if !lkal.Equal(backSucc.Doc, projSucc.Doc) {
			t.Fatalf("Succeeded roundtrip mismatch")
		}
		// Verify ToKRM emitted state.terminated.exitCode (NOT lastState).
		krmStVal, _ := krmSucc.Primary.Get("status")
		krmCSVal, _ := krmStVal.(KrmObject).Get("containerStatuses")
		krmCS0 := krmCSVal.(KrmArray)[0].(KrmObject)
		if _, hasState := krmCS0.Get("state"); !hasState {
			t.Fatalf("expected state in Succeeded containerStatuses[0], got %#v", krmCS0)
		}
		if _, hasLast := krmCS0.Get("lastState"); hasLast {
			t.Fatalf("unexpected lastState in Succeeded containerStatuses[0]")
		}

		// ToKRM rejects desiredUnits, .stopped, and assignedNode.
		oneContainer := rec(fld("main", rec(fld("order", lkal.Int(10)), fld("image", lkal.String("img:1")))))
		badStatusDocs := []lkal.Record{
			rec(
				fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("workload")), fld("name", lkal.String("w1")))),
				fld("spec", rec(fld("replicas", lkal.Int(1)), fld("template", rec(fld("containers", oneContainer), fld("restart", lkal.Enum("always")))))),
				fld("status", rec(fld("desiredUnits", lkal.Int(1)))),
			),
			rec(
				fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("unit")), fld("name", lkal.String("u1")))),
				fld("spec", rec(fld("containers", oneContainer))),
				fld("status", rec(fld("phase", lkal.Enum("stopped")))),
			),
			rec(
				fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("unit")), fld("name", lkal.String("u1")))),
				fld("spec", rec(fld("containers", oneContainer))),
				fld("status", rec(fld("assignedNode", lkal.String("node-1")))),
			),
		}
		for i, doc := range badStatusDocs {
			if _, err := ToKRM("t1", doc); !errors.Is(err, ErrSentinelUnsupportedFeature) {
				t.Fatalf("badStatusDocs[%d] ToKRM = %v, want ErrUnsupportedFeature", i, err)
			}
		}
	})

	t.Run("D4 & D6 ToKRM validity gate and compiled schema defaults", func(t *testing.T) {
		oneContainer := rec(fld("main", rec(fld("order", lkal.Int(10)), fld("image", lkal.String("img:1")))))
		// Workload without explicit restart completes to .onFailure -> rejected by ToKRM!
		wlDefaultRestart := rec(
			fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("workload")), fld("name", lkal.String("w1")))),
			fld("spec", rec(fld("replicas", lkal.Int(1)), fld("template", rec(fld("containers", oneContainer))))),
		)
		if _, err := ToKRM("t1", wlDefaultRestart); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("workload default restart ToKRM = %v, want ErrUnsupportedFeature", err)
		}

		// Workload with >63 char name -> rejected by ToKRM!
		longName := strings.Repeat("a", 64)
		wlLongName := rec(
			fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("workload")), fld("name", lkal.String(longName)))),
			fld("spec", rec(fld("replicas", lkal.Int(1)), fld("template", rec(fld("containers", oneContainer), fld("restart", lkal.Enum("always")))))),
		)
		if _, err := ToKRM("t1", wlLongName); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("workload >63 name ToKRM = %v, want ErrUnsupportedFeature", err)
		}

		// meta/labels value > 63 bytes -> rejected by ToKRM!
		cmLongLabel := rec(
			fld("meta", rec(fld("kind", lkal.String("configmap")), fld("name", lkal.String("cm1")), fld("labels", rec(fld("k", lkal.String(longName)))))),
		)
		if _, err := ToKRM("t1", cmLongLabel); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("label value >63 ToKRM = %v, want ErrUnsupportedFeature", err)
		}

		// Unit with placement epoch != 1 -> rejected by ToKRM!
		unitEpoch5 := rec(
			fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("unit")), fld("name", lkal.String("u1")))),
			fld("spec", rec(
				fld("containers", oneContainer),
				fld("placement", rec(fld("node", lkal.String("n1")), fld("epoch", lkal.Int(5)))),
			)),
		)
		if _, err := ToKRM("t1", unitEpoch5); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("unit epoch=5 ToKRM = %v, want ErrUnsupportedFeature", err)
		}

		// Unit with schema-default backoff values -> ACCEPTED by ToKRM!
		unitDefaultBackoff := rec(
			fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("unit")), fld("name", lkal.String("u1")))),
			fld("spec", rec(
				fld("containers", oneContainer),
				fld("backoffBaseMs", lkal.Int(1000)),
				fld("backoffMaxMs", lkal.Int(300000)),
				fld("backoffResetMs", lkal.Int(60000)),
			)),
		)
		if _, err := ToKRM("t1", unitDefaultBackoff); err != nil {
			t.Fatalf("unit default backoff ToKRM failed: %v", err)
		}

		// NetworkPolicy with non-canonical rule key or non-Step=10 order -> rejected by ToKRM!
		npBadKey := rec(
			fld("meta", rec(fld("group", lkal.String("net.nayutar")), fld("kind", lkal.String("networkpolicy")), fld("name", lkal.String("p1")))),
			fld("spec", rec(
				fld("intraTenant", lkal.Enum("deny")),
				fld("rules", rec(fld("web", rec(
					fld("order", lkal.Int(10)),
					fld("direction", lkal.Enum("ingress")),
					fld("peerTenant", lkal.String("other")),
				)))),
			)),
		)
		if _, err := ToKRM("t1", npBadKey); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("netpol non-canonical key ToKRM = %v, want ErrUnsupportedFeature", err)
		}
		npBadOrder := rec(
			fld("meta", rec(fld("group", lkal.String("net.nayutar")), fld("kind", lkal.String("networkpolicy")), fld("name", lkal.String("p1")))),
			fld("spec", rec(
				fld("intraTenant", lkal.Enum("deny")),
				fld("rules", rec(fld("ingress-0", rec(
					fld("order", lkal.Int(5)),
					fld("direction", lkal.Enum("ingress")),
					fld("peerTenant", lkal.String("other")),
				)))),
			)),
		)
		if _, err := ToKRM("t1", npBadOrder); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("netpol non-Step=10 order ToKRM = %v, want ErrUnsupportedFeature", err)
		}
	})

	t.Run("PARITY-1 and PARITY-2 error precedence", func(t *testing.T) {
		// PARITY-1: non-object matchLabels in namespaceSelector must return ErrMalformed (not ErrUnsupportedFeature).
		npBadML := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
			kfld("ingress", KrmArray{kobj(
				kfld("from", KrmArray{kobj(kfld("namespaceSelector", kobj(kfld("matchLabels", KrmString("bad")))))}),
			)}),
		)
		if _, err := FromKRM(ModeStrict, npBadML); !errors.Is(err, ErrSentinelMalformed) {
			t.Fatalf("PARITY-1 error = %v, want ErrMalformed", err)
		}

		// PARITY-2: non-object hostPath with extra volume field must return ErrMalformed (not ErrUnsupportedFeature).
		podBadHP := basePod(nil, []KrmField{
			kfld("volumes", KrmArray{kobj(
				kfld("name", KrmString("v1")),
				kfld("hostPath", KrmString("bad")),
				kfld("emptyDir", kobj()),
			)}),
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, nil)
		if _, err := FromKRM(ModeStrict, podBadHP); !errors.Is(err, ErrSentinelMalformed) {
			t.Fatalf("PARITY-2 error = %v, want ErrMalformed", err)
		}
	})

	t.Run("Additional ADR 0047 edge cases", func(t *testing.T) {
		// ReplicaSet with non-Always restartPolicy is malformed in both modes.
		canonSel := kobj(kfld(workloadSelectorLabelKey, KrmString("web")))
		canonMeta := kobj(kfld("labels", canonSel))
		rsNever := baseRS("web", canonSel, &canonMeta, []KrmField{
			kfld("restartPolicy", KrmString("Never")),
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, nil)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, rsNever); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("ReplicaSet restartPolicy=Never (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Pod containerStatuses edge cases: real container name, empty lastState, ready dropped, Failed phase.
		csNoMetrics := kobj(
			kfld("phase", KrmString("Running")),
			kfld("containerStatuses", KrmArray{kobj(
				kfld("name", KrmString("app")),
				kfld("ready", KrmBool(true)),
				kfld("lastState", kobj()),
			)}),
		)
		podNoMetrics := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &csNoMetrics)
		if _, err := FromKRM(ModeStrict, podNoMetrics); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("podNoMetrics strict = %v, want ErrUnsupportedFeature", err)
		}
		projNM, err := FromKRM(ModeOracleProject, podNoMetrics)
		if err != nil {
			t.Fatalf("podNoMetrics oracle failed: %v", err)
		}
		wantNMDrop := []string{
			"status.containerStatuses.app.lastState",
			"status.containerStatuses.app.ready",
		}
		if !slices.Equal(projNM.DroppedFields, wantNMDrop) {
			t.Fatalf("podNoMetrics DroppedFields = %v, want %v", projNM.DroppedFields, wantNMDrop)
		}
		if st, ok := lkalField(projNM.Doc, "status", "containers", "app", "state"); !ok || st != lkal.Enum("pending") {
			t.Fatalf("podNoMetrics app state = %#v (ok=%v), want .pending", st, ok)
		}

		// Running Pod with restartCount + empty lastState + running state: maps running state and restartCount, drops empty lastState.
		csRunning := kobj(
			kfld("phase", KrmString("Running")),
			kfld("containerStatuses", KrmArray{kobj(
				kfld("name", KrmString("main")),
				kfld("restartCount", KrmInt(0)),
				kfld("state", kobj(kfld("running", kobj()))),
				kfld("lastState", kobj()),
			)}),
		)
		podRunning := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &csRunning)
		projRun, err := FromKRM(ModeOracleProject, podRunning)
		if err != nil {
			t.Fatalf("podRunning oracle failed: %v", err)
		}
		wantRunDrop := []string{"status.containerStatuses.main.lastState"}
		if !slices.Equal(projRun.DroppedFields, wantRunDrop) {
			t.Fatalf("podRunning DroppedFields = %v, want %v", projRun.DroppedFields, wantRunDrop)
		}
		if st, ok := lkalField(projRun.Doc, "status", "containers", "main", "state"); !ok || st != lkal.Enum("running") {
			t.Fatalf("podRunning main state = %#v (ok=%v), want .running", st, ok)
		}

		// Failed Pod with state.terminated.exitCode=7 round-trips cleanly.
		csFailed := kobj(
			kfld("phase", KrmString("Failed")),
			kfld("containerStatuses", KrmArray{kobj(
				kfld("name", KrmString("main")),
				kfld("restartCount", KrmInt(2)),
				kfld("state", kobj(kfld("terminated", kobj(kfld("exitCode", KrmInt(7)))))),
			)}),
		)
		podFailed := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &csFailed)
		resFail, err := FromKRM(ModeStrict, podFailed)
		if err != nil {
			t.Fatalf("podFailed strict failed: %v", err)
		}
		krmFail, err := ToKRM(resFail.Tenant, resFail.Doc)
		if err != nil {
			t.Fatalf("ToKRM(podFailed) failed: %v", err)
		}
		backFail, err := FromKRM(ModeStrict, krmFail.Primary)
		if err != nil || !lkal.Equal(backFail.Doc, resFail.Doc) {
			t.Fatalf("podFailed roundtrip failed: err=%v", err)
		}

		// NetworkPolicy reversed policyTypes [Egress, Ingress], omitted protocol, endPort == port.
		npRev := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{KrmString("Egress"), KrmString("Ingress")}),
			kfld("ingress", KrmArray{kobj(
				kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.0.0/24")))))}),
				kfld("ports", KrmArray{kobj(kfld("port", KrmInt(80)), kfld("endPort", KrmInt(80)))}),
			)}),
		)
		resNP, err := FromKRM(ModeStrict, npRev)
		if err != nil {
			t.Fatalf("npRev strict failed: %v", err)
		}
		if len(resNP.DroppedFields) != 0 {
			t.Fatalf("npRev DroppedFields = %v", resNP.DroppedFields)
		}

		// NetworkPolicy empty policyTypes: [] with both ingress & egress drops policyTypes, ingress, and egress.
		npEmptyPT := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{}),
			kfld("ingress", KrmArray{kobj(kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.0.0/24")))))}))}),
			kfld("egress", KrmArray{kobj(kfld("to", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.1.0.0/24")))))}))}),
		)
		if _, err := FromKRM(ModeStrict, npEmptyPT); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("npEmptyPT strict = %v, want ErrUnsupportedFeature", err)
		}
		projEmptyPT, err := FromKRM(ModeOracleProject, npEmptyPT)
		if err != nil {
			t.Fatalf("npEmptyPT oracle failed: %v", err)
		}
		if !slices.Equal(projEmptyPT.DroppedFields, []string{"spec.egress", "spec.ingress", "spec.policyTypes"}) {
			t.Fatalf("npEmptyPT DroppedFields = %v", projEmptyPT.DroppedFields)
		}

		// KRM metadata.labels value > 63 bytes is malformed in both modes.
		longLabel := strings.Repeat("x", 64)
		cmBadLbl := kobj(
			kfld("apiVersion", KrmString("v1")),
			kfld("kind", KrmString("ConfigMap")),
			kfld("metadata", kobj(
				kfld("name", KrmString("cm1")),
				kfld("namespace", KrmString("t1")),
				kfld("labels", kobj(kfld("k", KrmString(longLabel)))),
			)),
		)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, cmBadLbl); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("metadata.labels >63 (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Secret empty value "" base64 round-trips cleanly.
		secEmptyVal := rec(
			fld("meta", rec(fld("kind", lkal.String("secret")), fld("name", lkal.String("s-empty")))),
			fld("spec", rec(fld("data", rec(fld("empty", lkal.String("")))))),
		)
		krmSecEmpty, err := ToKRM("t1", secEmptyVal)
		if err != nil {
			t.Fatalf("ToKRM(secEmptyVal) failed: %v", err)
		}
		backSecEmpty, err := FromKRM(ModeStrict, krmSecEmpty.Primary)
		if err != nil || !lkal.Equal(backSecEmpty.Doc, secEmptyVal) {
			t.Fatalf("secEmptyVal roundtrip failed: err=%v", err)
		}
	})

	t.Run("Audit findings 3 and 4: real K8s shapes, ignored array validation, inline ranges, ToKRM precedence", func(t *testing.T) {
		// Finding 4(a).1: lastTransitionTime null (krmDefaults: zero metav1.Time{} == omitted) & fractional/offset RFC3339.
		stNullLTT := kobj(kfld("conditions", KrmArray{
			kobj(
				kfld("type", KrmString("Ready")),
				kfld("status", KrmString("True")),
				kfld("reason", KrmString("Ok")),
				kfld("lastTransitionTime", KrmNull{}),
			),
		}))
		podNullLTT := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &stNullLTT)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			res, err := FromKRM(mode, podNullLTT)
			if err != nil {
				t.Fatalf("lastTransitionTime=null (%s) failed: %v", mode, err)
			}
			if len(res.DroppedFields) != 0 {
				t.Fatalf("lastTransitionTime=null (%s) DroppedFields = %v, want empty", mode, res.DroppedFields)
			}
			if _, ok := lkalField(res.Doc, "status", "condition", "Ready", "since"); ok {
				t.Fatalf("lastTransitionTime=null (%s) should omit since", mode)
			}
		}

		for _, ts := range []string{"2026-11-28T01:02:03.123456Z", "2026-11-28T10:02:03+09:00", "2026-11-28T10:02:03.5-05:30"} {
			stFrac := kobj(kfld("conditions", KrmArray{
				kobj(
					kfld("type", KrmString("Ready")),
					kfld("status", KrmString("True")),
					kfld("reason", KrmString("Ok")),
					kfld("lastTransitionTime", KrmString(ts)),
				),
			}))
			podFrac := basePod(nil, []KrmField{
				kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
			}, &stFrac)
			if _, err := FromKRM(ModeStrict, podFrac); !errors.Is(err, ErrSentinelUnsupportedFeature) {
				t.Fatalf("non-canonical RFC3339 %q strict = %v, want ErrUnsupportedFeature", ts, err)
			}
			proj, err := FromKRM(ModeOracleProject, podFrac)
			if err != nil {
				t.Fatalf("non-canonical RFC3339 %q oracle failed: %v", ts, err)
			}
			if !slices.Equal(proj.DroppedFields, []string{"status.conditions.Ready.lastTransitionTime"}) {
				t.Fatalf("non-canonical RFC3339 %q DroppedFields = %v", ts, proj.DroppedFields)
			}
			if _, ok := lkalField(proj.Doc, "status", "condition", "Ready", "reason"); !ok {
				t.Fatalf("non-canonical RFC3339 %q should preserve Ready condition", ts)
			}
			if _, ok := lkalField(proj.Doc, "status", "condition", "Ready", "since"); ok {
				t.Fatalf("non-canonical RFC3339 %q should omit since", ts)
			}
		}

		// Malformed lastTransitionTime returns ErrMalformed in both modes even on custom condition type.
		stBadLTT := kobj(kfld("conditions", KrmArray{
			kobj(
				kfld("type", KrmString("example.com/CustomGate")),
				kfld("status", KrmString("True")),
				kfld("reason", KrmString("free form reason")),
				kfld("lastTransitionTime", KrmString("not-a-timestamp")),
			),
		}))
		podBadLTT := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &stBadLTT)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, podBadLTT); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("bad lastTransitionTime (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Finding 4(a).2: custom condition type (readinessGates) & free-form reason.
		stCustomConds := kobj(kfld("conditions", KrmArray{
			kobj(kfld("type", KrmString("example.com/CustomGate")), kfld("status", KrmString("True")), kfld("reason", KrmString("Ready"))),
			kobj(kfld("type", KrmString("ContainersReady")), kfld("status", KrmString("False")), kfld("reason", KrmString("ContainersNotReady (waiting)"))),
			kobj(kfld("type", KrmString("Ready")), kfld("status", KrmString("True")), kfld("reason", KrmString("Ok"))),
		}))
		podCustomConds := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &stCustomConds)
		if _, err := FromKRM(ModeStrict, podCustomConds); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("custom conditions strict = %v, want ErrUnsupportedFeature", err)
		}
		projCC, err := FromKRM(ModeOracleProject, podCustomConds)
		if err != nil {
			t.Fatalf("custom conditions oracle failed: %v", err)
		}
		wantCCDrop := []string{"status.conditions.ContainersReady", "status.conditions.example.com/CustomGate"}
		if !slices.Equal(projCC.DroppedFields, wantCCDrop) {
			t.Fatalf("custom conditions DroppedFields = %v, want %v", projCC.DroppedFields, wantCCDrop)
		}
		if _, ok := lkalField(projCC.Doc, "status", "condition", "Ready", "reason"); !ok {
			t.Fatalf("Ready condition must survive dropping custom conditions")
		}

		// Duplicate custom condition type and empty condition type remain ErrMalformed in both modes.
		stDupCustom := kobj(kfld("conditions", KrmArray{
			kobj(kfld("type", KrmString("example.com/CustomGate")), kfld("status", KrmString("True"))),
			kobj(kfld("type", KrmString("example.com/CustomGate")), kfld("status", KrmString("False"))),
		}))
		podDupCustom := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &stDupCustom)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, podDupCustom); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("duplicate custom condition type (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Finding 4(a).3: ReplicaSet spec.selector with matchExpressions & omitted matchLabels.
		canonMeta := kobj(kfld("labels", kobj(kfld(workloadSelectorLabelKey, KrmString("web")))))
		rsMatchExpr := kobj(
			kfld("apiVersion", KrmString("apps/v1")),
			kfld("kind", KrmString("ReplicaSet")),
			kfld("metadata", kobj(kfld("name", KrmString("web")), kfld("namespace", KrmString("t1")))),
			kfld("spec", kobj(
				kfld("replicas", KrmInt(1)),
				kfld("selector", kobj(
					kfld("matchExpressions", KrmArray{kobj(
						kfld("key", KrmString("app")),
						kfld("operator", KrmString("In")),
						kfld("values", KrmArray{KrmString("web")}),
					)}),
				)),
				kfld("template", kobj(
					kfld("metadata", canonMeta),
					kfld("spec", kobj(kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}))),
				)),
			)),
		)
		if _, err := FromKRM(ModeStrict, rsMatchExpr); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("RS matchExpressions strict = %v, want ErrUnsupportedFeature", err)
		}
		projME, err := FromKRM(ModeOracleProject, rsMatchExpr)
		if err != nil {
			t.Fatalf("RS matchExpressions oracle failed: %v", err)
		}
		wantMEDrop := []string{"spec.selector.matchExpressions", "spec.selector.matchLabels"}
		if !slices.Equal(projME.DroppedFields, wantMEDrop) {
			t.Fatalf("RS matchExpressions DroppedFields = %v, want %v", projME.DroppedFields, wantMEDrop)
		}

		// Empty selector {} and non-array matchExpressions remain ErrMalformed in both modes.
		rsEmptySel := kobj(
			kfld("apiVersion", KrmString("apps/v1")),
			kfld("kind", KrmString("ReplicaSet")),
			kfld("metadata", kobj(kfld("name", KrmString("web")), kfld("namespace", KrmString("t1")))),
			kfld("spec", kobj(
				kfld("replicas", KrmInt(1)),
				kfld("selector", kobj()),
				kfld("template", kobj(
					kfld("metadata", canonMeta),
					kfld("spec", kobj(kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}))),
				)),
			)),
		)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, rsEmptySel); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("RS empty selector (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Finding 4(b): malformed non-array ignored spec.egress / spec.ingress must return ErrMalformed.
		npBadIgnoredEgr := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{KrmString("Ingress")}),
			kfld("egress", KrmInt(12345)),
		)
		npBadIgnoredIng := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{KrmString("Egress")}),
			kfld("ingress", KrmString("not-an-array")),
		)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, npBadIgnoredEgr); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("ignored non-array egress (%s) = %v, want ErrMalformed", mode, err)
			}
			if _, err := FromKRM(mode, npBadIgnoredIng); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("ignored non-array ingress (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Finding 4(c): inline wire numeric range checks before ErrUnsupportedFeature.
		// KRM3-A: port 99999 in rule 0 + SCTP in rule 1 -> ErrMalformed in both modes.
		npBadPortThenSCTP := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
			kfld("ingress", KrmArray{
				kobj(
					kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.0.0/24")))))}),
					kfld("ports", KrmArray{kobj(kfld("protocol", KrmString("TCP")), kfld("port", KrmInt(99999)))}),
				),
				kobj(
					kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.1.0/24")))))}),
					kfld("ports", KrmArray{kobj(kfld("protocol", KrmString("SCTP")), kfld("port", KrmInt(80)))}),
				),
			}),
		)
		// Single port entry with SCTP + out-of-range port 99999 -> ErrMalformed.
		npSCTPBadPort := baseNP(
			kfld("podSelector", kobj()),
			kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
			kfld("ingress", KrmArray{
				kobj(
					kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.0.0/24")))))}),
					kfld("ports", KrmArray{kobj(kfld("protocol", KrmString("SCTP")), kfld("port", KrmInt(99999)))}),
				),
			}),
		)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, npBadPortThenSCTP); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("KRM3-A port 99999 + SCTP (%s) = %v, want ErrMalformed", mode, err)
			}
			if _, err := FromKRM(mode, npSCTPBadPort); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("SCTP + port 99999 (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// KRM3-B: ReplicaSet replicas=-1 + custom selector.matchLabels -> ErrMalformed in both modes.
		rsNegRepCustomSel := kobj(
			kfld("apiVersion", KrmString("apps/v1")),
			kfld("kind", KrmString("ReplicaSet")),
			kfld("metadata", kobj(kfld("name", KrmString("web")), kfld("namespace", KrmString("t1")))),
			kfld("spec", kobj(
				kfld("replicas", KrmInt(-1)),
				kfld("selector", kobj(kfld("matchLabels", kobj(kfld("app", KrmString("web")))))),
				kfld("template", kobj(
					kfld("metadata", canonMeta),
					kfld("spec", kobj(kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}))),
				)),
			)),
		)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, rsNegRepCustomSel); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("KRM3-B replicas=-1 + custom selector (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Pod terminationGracePeriodSeconds=3601 + unsupported hostNetwork -> ErrMalformed in both modes.
		podBadGrace := basePod(nil, []KrmField{
			kfld("hostNetwork", KrmBool(true)),
			kfld("terminationGracePeriodSeconds", KrmInt(3601)),
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("app")), kfld("image", KrmString("img:1")))}),
		}, nil)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, podBadGrace); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("terminationGracePeriodSeconds=3601 (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Pod containerStatuses[0].restartCount=-1 + unsupported ready field -> ErrMalformed in both modes.
		stNegRC := kobj(kfld("containerStatuses", KrmArray{kobj(
			kfld("name", KrmString("app")),
			kfld("ready", KrmBool(true)),
			kfld("restartCount", KrmInt(-1)),
		)}))
		podNegRC := basePod(nil, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &stNegRC)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, podNegRC); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("restartCount=-1 (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// ReplicaSet status.readyReplicas=-1 + availableReplicas=1 -> ErrMalformed in both modes.
		rsNegSt := baseRS("web", kobj(kfld(workloadSelectorLabelKey, KrmString("web"))), &canonMeta, []KrmField{
			kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
		}, &KrmObject{Fields: []KrmField{
			kfld("availableReplicas", KrmInt(1)),
			kfld("readyReplicas", KrmInt(-1)),
		}})
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			if _, err := FromKRM(mode, rsNegSt); !errors.Is(err, ErrSentinelMalformed) {
				t.Fatalf("RS status readyReplicas=-1 + availableReplicas (%s) = %v, want ErrMalformed", mode, err)
			}
		}

		// Finding 3 Go parity assertions:
		// 3.1: Phase 2 L508 (ErrRefTarget) preempts Phase 3 env/refs collision.
		unitL508Collision := rec(
			fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("unit")), fld("name", lkal.String("u1")))),
			fld("spec", rec(
				fld("containers", rec(fld("main", rec(
					fld("order", lkal.Int(10)),
					fld("image", lkal.String("img:1")),
					fld("env", rec(fld("FOO", lkal.String("val")))),
				)))),
				fld("refs", rec(
					fld("FOO", lkal.Ref{"unit.work.nayutar", "u2", "spec", "data", "x"}),
				)),
			)),
		)
		if _, err := ToKRM("t1", unitL508Collision); !errors.Is(err, ErrSentinelRefTarget) {
			t.Fatalf("Phase 2 L508 vs Phase 3 collision = %v, want ErrRefTarget", err)
		}

		// 3.2: unit status/assignedNode with dots fails Phase 2 schema (ErrMalformed), valid label fails Phase 4 (ErrUnsupportedFeature).
		unitDottedAssigned := rec(
			fld("meta", rec(fld("group", lkal.String("work.nayutar")), fld("kind", lkal.String("unit")), fld("name", lkal.String("u1")))),
			fld("spec", rec(fld("containers", rec(fld("main", rec(fld("order", lkal.Int(10)), fld("image", lkal.String("img:1")))))))),
			fld("status", rec(fld("assignedNode", lkal.String("ip-10-0-0-1.ec2.internal")))),
		)
		if _, err := ToKRM("t1", unitDottedAssigned); !errors.Is(err, ErrSentinelMalformed) {
			t.Fatalf("dotted assignedNode = %v, want ErrMalformed", err)
		}

		// 3.3: networkpolicy status appliedGeneration=1 -> ErrUnsupportedFeature, appliedGeneration=-1 -> ErrMalformed.
		npStatusNeg := rec(
			fld("meta", rec(fld("group", lkal.String("net.nayutar")), fld("kind", lkal.String("networkpolicy")), fld("name", lkal.String("p1")))),
			fld("spec", rec(fld("intraTenant", lkal.Enum("deny")))),
			fld("status", rec(fld("appliedGeneration", lkal.Int(-1)))),
		)
		if _, err := ToKRM("t1", npStatusNeg); !errors.Is(err, ErrSentinelMalformed) {
			t.Fatalf("netpol status appliedGeneration=-1 = %v, want ErrMalformed", err)
		}

		// 3.4: UTF-8 byte length (22 CJK runes = 66 bytes > 63).
		utf8Long := strings.Repeat("あ", 22)
		cmUTF8 := rec(
			fld("meta", rec(
				fld("kind", lkal.String("configmap")),
				fld("name", lkal.String("cm1")),
				fld("labels", rec(fld("k", lkal.String(utf8Long)))),
			)),
		)
		if _, err := ToKRM("t1", cmUTF8); !errors.Is(err, ErrSentinelUnsupportedFeature) {
			t.Fatalf("ToKRM 66-byte UTF-8 label = %v, want ErrUnsupportedFeature", err)
		}
		krmUTF8 := kobj(
			kfld("apiVersion", KrmString("v1")),
			kfld("kind", KrmString("ConfigMap")),
			kfld("metadata", kobj(
				kfld("name", KrmString("cm1")),
				kfld("namespace", KrmString("t1")),
				kfld("labels", kobj(kfld("k", KrmString(utf8Long)))),
			)),
		)
		if _, err := FromKRM(ModeOracleProject, krmUTF8); !errors.Is(err, ErrSentinelMalformed) {
			t.Fatalf("FromKRM 66-byte UTF-8 label = %v, want ErrMalformed", err)
		}
	})
}

func TestFailClosedRejections(t *testing.T) {
	t.Run("FromKRM negative cases", func(t *testing.T) {
		basePod := func(specFields ...KrmField) KrmObject {
			return kobj(
				kfld("apiVersion", KrmString("v1")),
				kfld("kind", KrmString("Pod")),
				kfld("metadata", kobj(kfld("name", KrmString("p1")), kfld("namespace", KrmString("t1")))),
				kfld("spec", kobj(specFields...)),
			)
		}
		baseNP := func(specFields ...KrmField) KrmObject {
			return kobj(
				kfld("apiVersion", KrmString("networking.k8s.io/v1")),
				kfld("kind", KrmString("NetworkPolicy")),
				kfld("metadata", kobj(kfld("name", KrmString("allow-1")), kfld("namespace", KrmString("t1")))),
				kfld("spec", kobj(specFields...)),
			)
		}

		tests := []struct {
			name string
			mode Mode
			krm  KrmObject
			want error
		}{
			{
				name: "duplicate object key",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("v1")),
					kfld("apiVersion", KrmString("v1")),
					kfld("kind", KrmString("Secret")),
					kfld("metadata", kobj(kfld("name", KrmString("s")), kfld("namespace", KrmString("t1")))),
				),
				want: ErrSentinelMalformed,
			},
			{
				name: "unsupported Deployment kind",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("apps/v1")),
					kfld("kind", KrmString("Deployment")),
					kfld("metadata", kobj(kfld("name", KrmString("d")), kfld("namespace", KrmString("t1")))),
				),
				want: ErrSentinelUnsupportedKind,
			},
			{
				name: "case mismatch kind pod",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("v1")),
					kfld("kind", KrmString("pod")),
					kfld("metadata", kobj(kfld("name", KrmString("p")), kfld("namespace", KrmString("t1")))),
				),
				want: ErrSentinelUnsupportedKind,
			},
			{
				name: "missing metadata.namespace",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("v1")),
					kfld("kind", KrmString("Secret")),
					kfld("metadata", kobj(kfld("name", KrmString("s")))),
				),
				want: ErrSentinelTenantBoundary,
			},
			{
				name: "uppercase metadata.namespace",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("v1")),
					kfld("kind", KrmString("Secret")),
					kfld("metadata", kobj(kfld("name", KrmString("s")), kfld("namespace", KrmString("TenantA")))),
				),
				want: ErrSentinelTenantBoundary,
			},
			{
				name: "zero containers",
				mode: ModeStrict,
				krm:  basePod(kfld("containers", KrmArray{})),
				want: ErrSentinelMalformed,
			},
			{
				name: "33 containers",
				mode: ModeOracleProject,
				krm: func() KrmObject {
					cs := make(KrmArray, 33)
					for i := range 33 {
						cs[i] = kobj(kfld("name", KrmString("c-"+strconv.Itoa(i))), kfld("image", KrmString("img:1")))
					}
					return basePod(kfld("containers", cs))
				}(),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "container ports in strict mode",
				mode: ModeStrict,
				krm: basePod(kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("ports", KrmArray{kobj(kfld("containerPort", KrmInt(80)))}),
					),
				})),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "cross-tenant secretKeyRef with slash",
				mode: ModeStrict,
				krm: basePod(kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("env", KrmArray{kobj(
							kfld("name", KrmString("PW")),
							kfld("valueFrom", kobj(kfld("secretKeyRef", kobj(
								kfld("name", KrmString("other-tenant/db")),
								kfld("key", KrmString("pw")),
							)))),
						)}),
					),
				})),
				want: ErrSentinelTenantBoundary,
			},
			{
				name: "cross-tenant secretKeyRef with namespace field",
				mode: ModeOracleProject,
				krm: basePod(kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("env", KrmArray{kobj(
							kfld("name", KrmString("PW")),
							kfld("valueFrom", kobj(kfld("secretKeyRef", kobj(
								kfld("namespace", KrmString("other")),
								kfld("name", KrmString("db")),
								kfld("key", KrmString("pw")),
							)))),
						)}),
					),
				})),
				want: ErrSentinelTenantBoundary,
			},
			{
				name: "unsupported valueFrom fieldRef",
				mode: ModeOracleProject,
				krm: basePod(kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("env", KrmArray{kobj(
							kfld("name", KrmString("NODE")),
							kfld("valueFrom", kobj(kfld("fieldRef", kobj(kfld("fieldPath", KrmString("spec.nodeName")))))),
						)}),
					),
				})),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "duplicate volumeMount destination",
				mode: ModeStrict,
				krm: basePod(
					kfld("volumes", KrmArray{
						kobj(kfld("name", KrmString("v1")), kfld("hostPath", kobj(kfld("path", KrmString("/a"))))),
						kobj(kfld("name", KrmString("v2")), kfld("hostPath", kobj(kfld("path", KrmString("/b"))))),
					}),
					kfld("containers", KrmArray{kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("volumeMounts", KrmArray{
							kobj(kfld("name", KrmString("v1")), kfld("mountPath", KrmString("/same"))),
							kobj(kfld("name", KrmString("v2")), kfld("mountPath", KrmString("/same"))),
						}),
					)}),
				),
				want: ErrSentinelMalformed,
			},
			{
				name: "duplicate condition type on Pod",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("v1")),
					kfld("kind", KrmString("Pod")),
					kfld("metadata", kobj(kfld("name", KrmString("p1")), kfld("namespace", KrmString("t1")))),
					kfld("spec", kobj(kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}))),
					kfld("status", kobj(kfld("conditions", KrmArray{
						kobj(kfld("type", KrmString("Ready")), kfld("status", KrmString("True")), kfld("reason", KrmString("Ok"))),
						kobj(kfld("type", KrmString("Ready")), kfld("status", KrmString("False")), kfld("reason", KrmString("Fail"))),
					}))),
				),
				want: ErrSentinelMalformed,
			},
			{
				name: "qualified condition type with slash on Pod rejected in strict mode",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("v1")),
					kfld("kind", KrmString("Pod")),
					kfld("metadata", kobj(kfld("name", KrmString("p1")), kfld("namespace", KrmString("t1")))),
					kfld("spec", kobj(kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}))),
					kfld("status", kobj(kfld("conditions", KrmArray{
						kobj(kfld("type", KrmString("example.com/Ready")), kfld("status", KrmString("True")), kfld("reason", KrmString("Ok"))),
					}))),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "netpol non-empty podSelector",
				mode: ModeStrict,
				krm: baseNP(
					kfld("podSelector", kobj(kfld("matchLabels", kobj(kfld("app", KrmString("web")))))),
					kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "netpol ipBlock.except",
				mode: ModeStrict,
				krm: baseNP(
					kfld("podSelector", kobj()),
					kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
					kfld("ingress", KrmArray{kobj(
						kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(
							kfld("cidr", KrmString("10.0.0.0/8")),
							kfld("except", KrmArray{KrmString("10.1.0.0/16")}),
						)))}),
					)}),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "netpol SCTP protocol",
				mode: ModeStrict,
				krm: baseNP(
					kfld("podSelector", kobj()),
					kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
					kfld("ingress", KrmArray{kobj(
						kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.0.0/8")))))}),
						kfld("ports", KrmArray{kobj(kfld("protocol", KrmString("SCTP")), kfld("port", KrmInt(80)))}),
					)}),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "netpol named port",
				mode: ModeStrict,
				krm: baseNP(
					kfld("podSelector", kobj()),
					kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
					kfld("ingress", KrmArray{kobj(
						kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.0.0/8")))))}),
						kfld("ports", KrmArray{kobj(kfld("protocol", KrmString("TCP")), kfld("port", KrmString("http")))}),
					)}),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "netpol single-direction policyTypes in strict mode",
				mode: ModeStrict,
				krm: baseNP(
					kfld("podSelector", kobj()),
					kfld("policyTypes", KrmArray{KrmString("Ingress")}),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name: "netpol reserved default-deny-all name",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("networking.k8s.io/v1")),
					kfld("kind", KrmString("NetworkPolicy")),
					kfld("metadata", kobj(kfld("name", KrmString("default-deny-all")), kfld("namespace", KrmString("t1")))),
					kfld("spec", kobj(
						kfld("podSelector", kobj()),
						kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
					)),
				),
				want: ErrSentinelMalformed,
			},
			{
				name: "netpol non-canonical CIDR host bits",
				mode: ModeStrict,
				krm: baseNP(
					kfld("podSelector", kobj()),
					kfld("policyTypes", KrmArray{KrmString("Ingress"), KrmString("Egress")}),
					kfld("ingress", KrmArray{kobj(
						kfld("from", KrmArray{kobj(kfld("ipBlock", kobj(kfld("cidr", KrmString("10.0.0.1/24")))))}),
					)}),
				),
				want: ErrSentinelMalformed,
			},
			{
				name: "Pod ownerReferences rejected in strict mode",
				mode: ModeStrict,
				krm: kobj(
					kfld("apiVersion", KrmString("v1")),
					kfld("kind", KrmString("Pod")),
					kfld("metadata", kobj(
						kfld("name", KrmString("p1")),
						kfld("namespace", KrmString("t1")),
						kfld("ownerReferences", KrmArray{kobj(
							kfld("apiVersion", KrmString("apps/v1")),
							kfld("kind", KrmString("ReplicaSet")),
							kfld("name", KrmString("web")),
						)}),
					)),
					kfld("spec", kobj(kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}))),
				),
				want: ErrSentinelUnsupportedFeature,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := FromKRM(tc.mode, tc.krm)
				if !errors.Is(err, tc.want) {
					t.Fatalf("FromKRM(%s) error = %v, want %v", tc.mode, err, tc.want)
				}
			})
		}
	})

	t.Run("ToKRM negative cases", func(t *testing.T) {
		tests := []struct {
			name   string
			tenant string
			doc    lkal.Record
			want   error
		}{
			{
				name:   "invalid tenant",
				tenant: "Bad_Tenant",
				doc:    sampleSecretDoc(),
				want:   ErrSentinelTenantBoundary,
			},
			{
				name:   "meta/namespace present",
				tenant: "t1",
				doc: rec(
					fld("meta", rec(
						fld("kind", lkal.String("secret")),
						fld("name", lkal.String("s1")),
						fld("namespace", lkal.String("t1")),
					)),
				),
				want: ErrSentinelTenantBoundary,
			},
			{
				name:   "explicit core group",
				tenant: "t1",
				doc: rec(
					fld("meta", rec(
						fld("group", lkal.String("core")),
						fld("kind", lkal.String("secret")),
						fld("name", lkal.String("s1")),
					)),
				),
				want: ErrSentinelMalformed,
			},
			{
				name:   "unsupported kind",
				tenant: "t1",
				doc: rec(
					fld("meta", rec(
						fld("group", lkal.String("custom.nayutar")),
						fld("kind", lkal.String("widget")),
						fld("name", lkal.String("w1")),
					)),
				),
				want: ErrSentinelUnsupportedKind,
			},
			{
				name:   "sub-second stopGraceMs",
				tenant: "t1",
				doc: rec(
					fld("meta", rec(
						fld("group", lkal.String("work.nayutar")),
						fld("kind", lkal.String("unit")),
						fld("name", lkal.String("u1")),
					)),
					fld("spec", rec(
						fld("containers", rec(fld("main", rec(fld("order", lkal.Int(10)), fld("image", lkal.String("img:1")))))),
						fld("stopGraceMs", lkal.Int(1500)),
					)),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name:   "non-default backoff field not representable in KRM",
				tenant: "t1",
				doc: rec(
					fld("meta", rec(
						fld("group", lkal.String("work.nayutar")),
						fld("kind", lkal.String("unit")),
						fld("name", lkal.String("u1")),
					)),
					fld("spec", rec(
						fld("containers", rec(fld("main", rec(fld("order", lkal.Int(10)), fld("image", lkal.String("img:1")))))),
						fld("backoffBaseMs", lkal.Int(500)),
					)),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name:   "netpol icmp protocol",
				tenant: "t1",
				doc: rec(
					fld("meta", rec(
						fld("group", lkal.String("net.nayutar")),
						fld("kind", lkal.String("networkpolicy")),
						fld("name", lkal.String("p1")),
					)),
					fld("spec", rec(
						fld("intraTenant", lkal.Enum("deny")),
						fld("rules", rec(
							fld("ingress-0", rec(
								fld("order", lkal.Int(10)),
								fld("direction", lkal.Enum("ingress")),
								fld("peerTenant", lkal.String("other")),
								fld("protocol", lkal.Enum("icmp")),
							)),
						)),
					)),
				),
				want: ErrSentinelUnsupportedFeature,
			},
			{
				name:   "ref target wrong kind",
				tenant: "t1",
				doc: rec(
					fld("meta", rec(
						fld("group", lkal.String("work.nayutar")),
						fld("kind", lkal.String("unit")),
						fld("name", lkal.String("u1")),
					)),
					fld("spec", rec(
						fld("containers", rec(fld("main", rec(fld("order", lkal.Int(10)), fld("image", lkal.String("img:1")))))),
						fld("refs", rec(fld("BAD", lkal.Ref{"networkpolicy.net.nayutar", "p1"}))),
					)),
				),
				want: ErrSentinelRefTarget,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := ToKRM(tc.tenant, tc.doc)
				if !errors.Is(err, tc.want) {
					t.Fatalf("ToKRM error = %v, want %v", err, tc.want)
				}
			})
		}
	})

	t.Run("exceeds 32 distinct ref targets", func(t *testing.T) {
		envArr := make(KrmArray, 33)
		for i := range 33 {
			idx := strconv.Itoa(i)
			envArr[i] = kobj(
				kfld("name", KrmString("K_"+idx)),
				kfld("valueFrom", kobj(kfld("secretKeyRef", kobj(
					kfld("name", KrmString("sec-"+idx)),
					kfld("key", KrmString("val")),
				)))),
			)
		}
		pod := kobj(
			kfld("apiVersion", KrmString("v1")),
			kfld("kind", KrmString("Pod")),
			kfld("metadata", kobj(kfld("name", KrmString("p1")), kfld("namespace", KrmString("t1")))),
			kfld("spec", kobj(kfld("containers", KrmArray{kobj(
				kfld("name", KrmString("main")),
				kfld("image", KrmString("img:1")),
				kfld("env", envArr),
			)}))),
		)
		if _, err := FromKRM(ModeStrict, pod); !errors.Is(err, ErrSentinelRefTarget) {
			t.Fatalf("33 targets error = %v, want ErrRefTarget", err)
		}
	})
}

func TestDeterminismFieldOrderInvariance(t *testing.T) {
	rng := rand.New(rand.NewPCG(20261128, 40))
	docs := []lkal.Record{
		sampleWorkloadDoc(),
		sampleUnitDoc(),
		sampleSecretDoc(),
		sampleConfigMapDoc(),
		sampleNetpolDoc(),
	}

	for idx, doc := range docs {
		wantKRM, err := ToKRM("tenant-z", doc)
		if err != nil {
			t.Fatalf("doc %d ToKRM failed: %v", idx, err)
		}
		wantBack, err := FromKRM(ModeStrict, wantKRM.Primary)
		if err != nil {
			t.Fatalf("doc %d FromKRM failed: %v", idx, err)
		}
		for range 25 {
			shuffledDoc := shuffleLKAL(rng, doc).(lkal.Record)
			gotKRM, err := ToKRM("tenant-z", shuffledDoc)
			if err != nil {
				t.Fatalf("shuffled doc %d ToKRM failed: %v", idx, err)
			}
			if !KrmEqual(gotKRM.Primary, wantKRM.Primary) {
				t.Fatalf("shuffled doc %d produced different KRM", idx)
			}
			gotBytes, err := MarshalKrmJSON(gotKRM.Primary)
			if err != nil {
				t.Fatal(err)
			}
			wantBytes, err := MarshalKrmJSON(wantKRM.Primary)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotBytes) != string(wantBytes) {
				t.Fatalf("shuffled doc %d non-canonical JSON:\ngot:  %s\nwant: %s", idx, gotBytes, wantBytes)
			}

			shuffledKRM := shuffleKrm(rng, wantKRM.Primary).(KrmObject)
			gotBack, err := FromKRM(ModeStrict, shuffledKRM)
			if err != nil {
				t.Fatalf("shuffled KRM %d FromKRM failed: %v", idx, err)
			}
			if gotBack.Tenant != wantBack.Tenant || !lkal.Equal(gotBack.Doc, wantBack.Doc) {
				t.Fatalf("shuffled KRM %d produced different envelope", idx)
			}
		}
	}
}

func TestCIDRParserMatchesNetpol(t *testing.T) {
	valid := []string{
		"0.0.0.0/0",
		"10.0.0.0/8",
		"192.168.1.5/32",
		"::/0",
		"2001:db8::/32",
		"fd00:1:2:3::/64",
		"2001:db8:0:0:0:0:0:1/128",
	}
	for _, s := range valid {
		p, ok := parseCIDR(s)
		if !ok {
			t.Fatalf("parseCIDR(%q) = false, want true", s)
		}
		np, err := netpol.ParsePrefix(s)
		if err != nil {
			t.Fatalf("netpol.ParsePrefix(%q) error: %v", s, err)
		}
		if p != np {
			t.Fatalf("parseCIDR(%q) = %+v, netpol = %+v", s, p, np)
		}
	}

	invalid := []string{
		"",
		"10.0.0.0",
		"10.0.0.1/24",
		"10.00.0.0/8",
		"10.0.0.0/33",
		"256.0.0.0/8",
		"2001:DB8::/32",
		"fd00::1/64",
		"2001::db8::/32",
		":::/0",
		"1:2:3:4:5:6:7:8:9/128",
		"10.0.0.0/8/16",
	}
	for _, s := range invalid {
		if p, ok := parseCIDR(s); ok {
			t.Fatalf("parseCIDR(%q) unexpectedly accepted as %+v", s, p)
		}
	}
}

func TestParseKrmJSONRejectsInvalid(t *testing.T) {
	for _, bad := range []string{
		`[]`,
		`{"a":1,"a":2}`,
		`{"a":1.5}`,
		`{"a":1}{"b":2}`,
		`{bad}`,
	} {
		if _, err := ParseKrmJSON([]byte(bad)); err == nil {
			t.Errorf("ParseKrmJSON(%s) accepted invalid JSON", bad)
		}
	}
}
