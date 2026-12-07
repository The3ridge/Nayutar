package k8smap

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func mcPod(specFields []KrmField, status *KrmObject) KrmObject {
	top := []KrmField{
		kfld("apiVersion", KrmString("v1")),
		kfld("kind", KrmString("Pod")),
		kfld("metadata", kobj(
			kfld("name", KrmString("demo")),
			kfld("namespace", KrmString("tenant-a")),
		)),
		kfld("spec", KrmObject{Fields: specFields}),
	}
	if status != nil {
		top = append(top, kfld("status", *status))
	}
	return KrmObject{Fields: top}
}

func mcReplicaSet(podSpecFields []KrmField) KrmObject {
	return kobj(
		kfld("apiVersion", KrmString("apps/v1")),
		kfld("kind", KrmString("ReplicaSet")),
		kfld("metadata", kobj(
			kfld("name", KrmString("demo")),
			kfld("namespace", KrmString("tenant-a")),
		)),
		kfld("spec", kobj(
			kfld("replicas", KrmInt(2)),
			kfld("selector", kobj(
				kfld("matchLabels", kobj(kfld("nayutar.io/workload", KrmString("demo")))),
			)),
			kfld("template", kobj(
				kfld("metadata", kobj(
					kfld("labels", kobj(kfld("nayutar.io/workload", KrmString("demo")))),
				)),
				kfld("spec", KrmObject{Fields: podSpecFields}),
			)),
		)),
	)
}

func mcContainer(name, image string, extra ...KrmField) KrmObject {
	fields := []KrmField{
		kfld("name", KrmString(name)),
		kfld("image", KrmString(image)),
	}
	fields = append(fields, extra...)
	return KrmObject{Fields: fields}
}

func assertMapError(t *testing.T, err error, wantSentinel error, wantPath string) {
	t.Helper()
	if !errors.Is(err, wantSentinel) {
		t.Fatalf("err = %v, want sentinel %v", err, wantSentinel)
	}
	var ke *Error
	if !errors.As(err, &ke) {
		t.Fatalf("err = %T (%v), want *Error", err, err)
	}
	if ke.Path != wantPath {
		t.Fatalf("err.Path = %q, want %q (full err: %v)", ke.Path, wantPath, err)
	}
}

func krmContainerNames(t *testing.T, obj KrmObject, isWorkload bool) []string {
	t.Helper()
	specVal, ok := obj.Get("spec")
	if !ok {
		t.Fatal("missing spec")
	}
	podSpec := specVal.(KrmObject)
	if isWorkload {
		tmplVal, ok := podSpec.Get("template")
		if !ok {
			t.Fatal("missing spec.template")
		}
		pVal, ok := tmplVal.(KrmObject).Get("spec")
		if !ok {
			t.Fatal("missing spec.template.spec")
		}
		podSpec = pVal.(KrmObject)
	}
	cVal, ok := podSpec.Get("containers")
	if !ok {
		t.Fatal("missing containers")
	}
	arr := cVal.(KrmArray)
	names := make([]string, len(arr))
	for i, elem := range arr {
		nVal, ok := elem.(KrmObject).Get("name")
		if !ok {
			t.Fatalf("containers[%d] missing name", i)
		}
		names[i] = string(nVal.(KrmString))
	}
	return names
}

func TestMultiContainerRoundTrip(t *testing.T) {
	thirtyTwoNames := make([]string, 32)
	thirtyTwoKRM := make(KrmArray, 32)
	for i := range 32 {
		// Reverse-numbered names ensure order is preserved by array/order, not lexicographically.
		name := fmt.Sprintf("peer-%02d", 32-i)
		thirtyTwoNames[i] = name
		thirtyTwoKRM[i] = mcContainer(name, fmt.Sprintf("registry.example/app:%d", i+1))
	}

	cases := []struct {
		name       string
		isWorkload bool
		schema     *resource.KindSchema
		input      KrmObject
		wantNames  []string
	}{
		{
			name:   "pod_1_container_real_name",
			schema: work.UnitSchema(),
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("OnFailure")),
				kfld("terminationGracePeriodSeconds", KrmInt(15)),
				kfld("containers", KrmArray{
					mcContainer("api", "registry.example/api:1.0",
						kfld("command", KrmArray{KrmString("/bin/api")}),
						kfld("args", KrmArray{KrmString("--listen"), KrmString(":8080")}),
						kfld("workingDir", KrmString("/srv/api")),
					),
				}),
			}, nil),
			wantNames: []string{"api"},
		},
		{
			name:   "pod_2_containers",
			schema: work.UnitSchema(),
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(20)),
				kfld("containers", KrmArray{
					mcContainer("zeta", "registry.example/zeta:1.0",
						kfld("env", KrmArray{kobj(kfld("name", KrmString("ROLE")), kfld("value", KrmString("primary")))}),
					),
					mcContainer("alpha", "registry.example/alpha:2.0",
						kfld("env", KrmArray{kobj(kfld("name", KrmString("ROLE")), kfld("value", KrmString("helper")))}),
					),
				}),
			}, nil),
			wantNames: []string{"zeta", "alpha"},
		},
		{
			name:   "pod_32_containers",
			schema: work.UnitSchema(),
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Never")),
				kfld("terminationGracePeriodSeconds", KrmInt(10)),
				kfld("containers", thirtyTwoKRM),
			}, nil),
			wantNames: thirtyTwoNames,
		},
		{
			name:       "replicaset_2_containers",
			isWorkload: true,
			schema:     work.WorkloadSchema(),
			input: mcReplicaSet([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("zeta", "registry.example/zeta:1.0"),
					mcContainer("alpha", "registry.example/alpha:2.0"),
				}),
			}),
			wantNames: []string{"zeta", "alpha"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res1, err := FromKRM(ModeStrict, tc.input)
			if err != nil {
				t.Fatalf("FromKRM #1 failed: %v", err)
			}
			if len(res1.DroppedFields) != 0 {
				t.Fatalf("unexpected DroppedFields: %v", res1.DroppedFields)
			}
			validateWithKindSchema(t, tc.schema, res1.Doc)

			var containersRec lkal.Record
			if tc.isWorkload {
				v, ok := lkalField(res1.Doc, "spec", "template", "containers")
				if !ok {
					t.Fatal("missing spec/template/containers")
				}
				containersRec = v.(lkal.Record)
			} else {
				v, ok := lkalField(res1.Doc, "spec", "containers")
				if !ok {
					t.Fatal("missing spec/containers")
				}
				containersRec = v.(lkal.Record)
			}

			entries, err := orderedset.Entries(containersRec)
			if err != nil {
				t.Fatalf("orderedset.Entries failed: %v", err)
			}
			if len(entries) != len(tc.wantNames) {
				t.Fatalf("len(entries) = %d, want %d", len(entries), len(tc.wantNames))
			}
			for i, e := range entries {
				wantOrder := int64(10 * (i + 1))
				if e.Key != tc.wantNames[i] || e.Order != wantOrder {
					t.Fatalf("entry[%d] = (%q, %d), want (%q, %d)", i, e.Key, e.Order, tc.wantNames[i], wantOrder)
				}
			}

			krmRes, err := ToKRM(res1.Tenant, res1.Doc)
			if err != nil {
				t.Fatalf("ToKRM failed: %v", err)
			}
			if !KrmEqual(krmRes.Primary, tc.input) {
				t.Fatalf("ToKRM mismatch:\ngot:  %#v\nwant: %#v", krmRes.Primary, tc.input)
			}
			gotNames := krmContainerNames(t, krmRes.Primary, tc.isWorkload)
			if !slices.Equal(gotNames, tc.wantNames) {
				t.Fatalf("ToKRM container names = %v, want %v", gotNames, tc.wantNames)
			}

			res2, err := FromKRM(ModeStrict, krmRes.Primary)
			if err != nil {
				t.Fatalf("FromKRM #2 failed: %v", err)
			}
			if res2.Tenant != res1.Tenant {
				t.Fatalf("tenant = %q, want %q", res2.Tenant, res1.Tenant)
			}
			if len(res2.DroppedFields) != 0 {
				t.Fatalf("FromKRM #2 DroppedFields = %v, want empty", res2.DroppedFields)
			}
			if !lkal.Equal(res2.Doc, res1.Doc) {
				t.Fatalf("round-trip doc mismatch:\ngot:  %#v\nwant: %#v", res2.Doc, res1.Doc)
			}
		})
	}
}

func TestMultiContainerSharedHostPathVolume(t *testing.T) {
	sharedPodSpec := []KrmField{
		kfld("restartPolicy", KrmString("Always")),
		kfld("terminationGracePeriodSeconds", KrmInt(30)),
		kfld("volumes", KrmArray{
			kobj(
				kfld("name", KrmString("shared-vol")),
				kfld("hostPath", kobj(kfld("path", KrmString("/var/lib/shared")))),
			),
		}),
		kfld("containers", KrmArray{
			mcContainer("writer", "registry.example/writer:1.0",
				kfld("volumeMounts", KrmArray{
					kobj(
						kfld("name", KrmString("shared-vol")),
						kfld("mountPath", KrmString("/out")),
					),
				}),
			),
			mcContainer("reader", "registry.example/reader:1.0",
				kfld("volumeMounts", KrmArray{
					kobj(
						kfld("name", KrmString("shared-vol")),
						kfld("mountPath", KrmString("/in")),
						kfld("readOnly", KrmBool(true)),
					),
				}),
			),
		}),
	}

	cases := []struct {
		name       string
		isWorkload bool
		schema     *resource.KindSchema
		input      KrmObject
	}{
		{
			name:   "pod_shared_hostpath",
			schema: work.UnitSchema(),
			input:  mcPod(sharedPodSpec, nil),
		},
		{
			name:       "replicaset_shared_hostpath",
			isWorkload: true,
			schema:     work.WorkloadSchema(),
			input:      mcReplicaSet(sharedPodSpec),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res1, err := FromKRM(ModeStrict, tc.input)
			if err != nil {
				t.Fatalf("FromKRM #1 failed: %v", err)
			}
			validateWithKindSchema(t, tc.schema, res1.Doc)

			basePath := []string{"spec", "containers"}
			if tc.isWorkload {
				basePath = []string{"spec", "template", "containers"}
			}
			writerMount, ok := lkalField(res1.Doc, append(slices.Clone(basePath), "writer", "mounts", "shared-vol")...)
			if !ok {
				t.Fatal("missing writer mount shared-vol")
			}
			wantWriterMount := rec(
				fld("destination", lkal.String("/out")),
				fld("source", lkal.String("/var/lib/shared")),
			)
			if !lkal.Equal(writerMount, wantWriterMount) {
				t.Fatalf("writer mount = %#v, want %#v", writerMount, wantWriterMount)
			}

			readerMount, ok := lkalField(res1.Doc, append(slices.Clone(basePath), "reader", "mounts", "shared-vol")...)
			if !ok {
				t.Fatal("missing reader mount shared-vol")
			}
			wantReaderMount := rec(
				fld("destination", lkal.String("/in")),
				fld("options", lkal.List{lkal.String("ro")}),
				fld("source", lkal.String("/var/lib/shared")),
			)
			if !lkal.Equal(readerMount, wantReaderMount) {
				t.Fatalf("reader mount = %#v, want %#v", readerMount, wantReaderMount)
			}

			krmRes, err := ToKRM(res1.Tenant, res1.Doc)
			if err != nil {
				t.Fatalf("ToKRM failed: %v", err)
			}
			specVal, _ := krmRes.Primary.Get("spec")
			podSpec := specVal.(KrmObject)
			if tc.isWorkload {
				tmplVal, _ := podSpec.Get("template")
				pVal, _ := tmplVal.(KrmObject).Get("spec")
				podSpec = pVal.(KrmObject)
			}
			volVal, ok := podSpec.Get("volumes")
			if !ok {
				t.Fatal("ToKRM missing spec.volumes")
			}
			vols := volVal.(KrmArray)
			wantVols := KrmArray{
				kobj(
					kfld("name", KrmString("shared-vol")),
					kfld("hostPath", kobj(kfld("path", KrmString("/var/lib/shared")))),
				),
			}
			if !KrmEqual(vols, wantVols) {
				t.Fatalf("ToKRM volumes = %#v, want %#v", vols, wantVols)
			}

			res2, err := FromKRM(ModeStrict, krmRes.Primary)
			if err != nil {
				t.Fatalf("FromKRM #2 failed: %v", err)
			}
			if !lkal.Equal(res2.Doc, res1.Doc) {
				t.Fatalf("round-trip mismatch:\ngot:  %#v\nwant: %#v", res2.Doc, res1.Doc)
			}
		})
	}
}

func TestRuntimeClassName(t *testing.T) {
	podSpecWithRC := func(rc *string) []KrmField {
		fields := []KrmField{
			kfld("restartPolicy", KrmString("Always")),
			kfld("terminationGracePeriodSeconds", KrmInt(30)),
			kfld("containers", KrmArray{mcContainer("app", "registry.example/app:1.0")}),
		}
		if rc != nil {
			fields = append(fields, kfld("runtimeClassName", KrmString(*rc)))
		}
		return fields
	}
	strPtr := func(s string) *string { return &s }

	cases := []struct {
		name          string
		isWorkload    bool
		mode          Mode
		input         KrmObject
		wantErr       error
		wantErrPath   string
		wantDropped   []string
		wantLKALRC    string
		wantKRMRC     string
		wantKRMRCEmit bool
	}{
		{
			name:          "pod_absent_defaults_to_runc",
			mode:          ModeStrict,
			input:         mcPod(podSpecWithRC(nil), nil),
			wantLKALRC:    "runc",
			wantKRMRCEmit: false,
		},
		{
			name:          "pod_kata_roundtrip",
			mode:          ModeStrict,
			input:         mcPod(podSpecWithRC(strPtr("kata")), nil),
			wantLKALRC:    "kata",
			wantKRMRC:     "kata",
			wantKRMRCEmit: true,
		},
		{
			name:        "pod_explicit_runc_strict",
			mode:        ModeStrict,
			input:       mcPod(podSpecWithRC(strPtr("runc")), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.runtimeClassName",
		},
		{
			name:          "pod_explicit_runc_oracle",
			mode:          ModeOracleProject,
			input:         mcPod(podSpecWithRC(strPtr("runc")), nil),
			wantDropped:   []string{"spec.runtimeClassName"},
			wantLKALRC:    "runc",
			wantKRMRCEmit: false,
		},
		{
			name:          "rs_absent_defaults_to_runc",
			isWorkload:    true,
			mode:          ModeStrict,
			input:         mcReplicaSet(podSpecWithRC(nil)),
			wantLKALRC:    "runc",
			wantKRMRCEmit: false,
		},
		{
			name:          "rs_kata_roundtrip",
			isWorkload:    true,
			mode:          ModeStrict,
			input:         mcReplicaSet(podSpecWithRC(strPtr("kata"))),
			wantLKALRC:    "kata",
			wantKRMRC:     "kata",
			wantKRMRCEmit: true,
		},
		{
			name:        "rs_explicit_runc_strict",
			isWorkload:  true,
			mode:        ModeStrict,
			input:       mcReplicaSet(podSpecWithRC(strPtr("runc"))),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.template.spec.runtimeClassName",
		},
		{
			name:          "rs_explicit_runc_oracle",
			isWorkload:    true,
			mode:          ModeOracleProject,
			input:         mcReplicaSet(podSpecWithRC(strPtr("runc"))),
			wantDropped:   []string{"spec.template.spec.runtimeClassName"},
			wantLKALRC:    "runc",
			wantKRMRCEmit: false,
		},
		{
			name:        "pod_dotted_subdomain_strict",
			mode:        ModeStrict,
			input:       mcPod(podSpecWithRC(strPtr("kata.v2")), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.runtimeClassName",
		},
		{
			name:          "pod_dotted_subdomain_oracle",
			mode:          ModeOracleProject,
			input:         mcPod(podSpecWithRC(strPtr("kata.v2")), nil),
			wantDropped:   []string{"spec.runtimeClassName"},
			wantLKALRC:    "runc",
			wantKRMRCEmit: false,
		},
		{
			name:        "rs_dotted_subdomain_strict",
			isWorkload:  true,
			mode:        ModeStrict,
			input:       mcReplicaSet(podSpecWithRC(strPtr("runtime.kata.v2"))),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.template.spec.runtimeClassName",
		},
		{
			name:          "rs_dotted_subdomain_oracle",
			isWorkload:    true,
			mode:          ModeOracleProject,
			input:         mcReplicaSet(podSpecWithRC(strPtr("runtime.kata.v2"))),
			wantDropped:   []string{"spec.template.spec.runtimeClassName"},
			wantLKALRC:    "runc",
			wantKRMRCEmit: false,
		},
		{
			name:        "pod_overlong_single_label_subdomain_strict",
			mode:        ModeStrict,
			input:       mcPod(podSpecWithRC(strPtr(strings.Repeat("a", 64))), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.runtimeClassName",
		},
		{
			name:          "pod_overlong_single_label_subdomain_oracle",
			mode:          ModeOracleProject,
			input:         mcPod(podSpecWithRC(strPtr(strings.Repeat("a", 64))), nil),
			wantDropped:   []string{"spec.runtimeClassName"},
			wantLKALRC:    "runc",
			wantKRMRCEmit: false,
		},
		{
			name:        "pod_invalid_subdomain_strict",
			mode:        ModeStrict,
			input:       mcPod(podSpecWithRC(strPtr("Bad_RC!")), nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.runtimeClassName",
		},
		{
			name:        "pod_invalid_subdomain_double_dot_oracle",
			mode:        ModeOracleProject,
			input:       mcPod(podSpecWithRC(strPtr("kata..v2")), nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.runtimeClassName",
		},
		{
			name:        "pod_empty_runtimeClass_strict",
			mode:        ModeStrict,
			input:       mcPod(podSpecWithRC(strPtr("")), nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.runtimeClassName",
		},
		{
			name:        "pod_overlong_subdomain_254_strict",
			mode:        ModeStrict,
			input:       mcPod(podSpecWithRC(strPtr(strings.Repeat("a", 127)+"."+strings.Repeat("b", 126))), nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.runtimeClassName",
		},
		{
			name: "pod_dotted_runtimeClass_keeps_malformed_restartPolicy_precedence",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("runtimeClassName", KrmString("kata.v2")),
				kfld("restartPolicy", KrmString("Bogus")),
				kfld("containers", KrmArray{mcContainer("app", "registry.example/app:1.0")}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.restartPolicy",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res1, err := FromKRM(tc.mode, tc.input)
			if tc.wantErr != nil {
				assertMapError(t, err, tc.wantErr, tc.wantErrPath)
				return
			}
			if err != nil {
				t.Fatalf("FromKRM(%s) failed: %v", tc.mode, err)
			}
			if !slices.Equal(res1.DroppedFields, tc.wantDropped) {
				t.Fatalf("DroppedFields = %v, want %v", res1.DroppedFields, tc.wantDropped)
			}

			var rcVal lkal.Value
			var ok bool
			if tc.isWorkload {
				rcVal, ok = lkalField(res1.Doc, "spec", "template", "runtimeClass")
			} else {
				rcVal, ok = lkalField(res1.Doc, "spec", "runtimeClass")
			}
			if !ok || !lkal.Equal(rcVal, lkal.String(tc.wantLKALRC)) {
				t.Fatalf("runtimeClass = %#v (ok=%v), want %q", rcVal, ok, tc.wantLKALRC)
			}

			krmRes, err := ToKRM(res1.Tenant, res1.Doc)
			if err != nil {
				t.Fatalf("ToKRM failed: %v", err)
			}
			specVal, _ := krmRes.Primary.Get("spec")
			podSpec := specVal.(KrmObject)
			if tc.isWorkload {
				tmplVal, _ := podSpec.Get("template")
				pVal, _ := tmplVal.(KrmObject).Get("spec")
				podSpec = pVal.(KrmObject)
			}
			gotRC, hasRC := podSpec.Get("runtimeClassName")
			if hasRC != tc.wantKRMRCEmit {
				t.Fatalf("ToKRM runtimeClassName present = %v (%#v), want %v", hasRC, gotRC, tc.wantKRMRCEmit)
			}
			if tc.wantKRMRCEmit && gotRC != KrmString(tc.wantKRMRC) {
				t.Fatalf("ToKRM runtimeClassName = %#v, want %q", gotRC, tc.wantKRMRC)
			}

			res2, err := FromKRM(ModeStrict, krmRes.Primary)
			if err != nil {
				t.Fatalf("FromKRM #2 failed: %v", err)
			}
			if !lkal.Equal(res2.Doc, res1.Doc) {
				t.Fatalf("round-trip mismatch:\ngot:  %#v\nwant: %#v", res2.Doc, res1.Doc)
			}
		})
	}
}

func TestMultiContainerStatuses(t *testing.T) {
	twoSpec := []KrmField{
		kfld("restartPolicy", KrmString("OnFailure")),
		kfld("terminationGracePeriodSeconds", KrmInt(30)),
		kfld("containers", KrmArray{
			mcContainer("job", "registry.example/job:1.0"),
			mcContainer("srv", "registry.example/srv:1.0"),
		}),
	}
	oneSpec := []KrmField{
		kfld("restartPolicy", KrmString("Always")),
		kfld("terminationGracePeriodSeconds", KrmInt(30)),
		kfld("containers", KrmArray{
			mcContainer("app", "registry.example/app:1.0"),
		}),
	}

	cases := []struct {
		name              string
		mode              Mode
		input             KrmObject
		wantErr           error
		wantErrPath       string
		wantDropped       []string
		wantStatus        lkal.Record
		wantExpandRestart *int64
		checkRoundTrip    bool
	}{
		{
			name: "two_containers_mixed_terminated0_and_running",
			mode: ModeStrict,
			input: mcPod(twoSpec, &KrmObject{Fields: []KrmField{
				kfld("phase", KrmString("Running")),
				kfld("containerStatuses", KrmArray{
					kobj(
						kfld("name", KrmString("job")),
						kfld("restartCount", KrmInt(0)),
						kfld("state", kobj(kfld("terminated", kobj(kfld("exitCode", KrmInt(0)))))),
					),
					kobj(
						kfld("name", KrmString("srv")),
						kfld("restartCount", KrmInt(0)),
						kfld("state", kobj(kfld("running", kobj()))),
					),
				}),
			}}),
			wantStatus: rec(
				fld("containers", rec(
					fld("job", rec(fld("lastExitCode", lkal.Int(0)), fld("state", lkal.Enum("exited")))),
					fld("srv", rec(fld("state", lkal.Enum("running")))),
				)),
				fld("phase", lkal.Enum("running")),
				fld("restartCount", lkal.Int(0)),
			),
			checkRoundTrip: true,
		},
		{
			name: "two_containers_both_terminated0_succeeded",
			mode: ModeStrict,
			input: mcPod(twoSpec, &KrmObject{Fields: []KrmField{
				kfld("phase", KrmString("Succeeded")),
				kfld("containerStatuses", KrmArray{
					kobj(
						kfld("name", KrmString("job")),
						kfld("restartCount", KrmInt(0)),
						kfld("state", kobj(kfld("terminated", kobj(kfld("exitCode", KrmInt(0)))))),
					),
					kobj(
						kfld("name", KrmString("srv")),
						kfld("restartCount", KrmInt(0)),
						kfld("state", kobj(kfld("terminated", kobj(kfld("exitCode", KrmInt(0)))))),
					),
				}),
			}}),
			wantStatus: rec(
				fld("containers", rec(
					fld("job", rec(fld("lastExitCode", lkal.Int(0)), fld("state", lkal.Enum("exited")))),
					fld("srv", rec(fld("lastExitCode", lkal.Int(0)), fld("state", lkal.Enum("exited")))),
				)),
				fld("lastExitCode", lkal.Int(0)),
				fld("phase", lkal.Enum("succeeded")),
				fld("restartCount", lkal.Int(0)),
			),
			checkRoundTrip: true,
		},
		{
			name: "two_containers_equal_restart_count_expands_on_ToKRM",
			mode: ModeStrict,
			input: mcPod(twoSpec, &KrmObject{Fields: []KrmField{
				kfld("phase", KrmString("Running")),
				kfld("containerStatuses", KrmArray{
					kobj(
						kfld("name", KrmString("job")),
						kfld("restartCount", KrmInt(3)),
						kfld("state", kobj(kfld("running", kobj()))),
					),
					kobj(
						kfld("name", KrmString("srv")),
						kfld("restartCount", KrmInt(3)),
						kfld("state", kobj(kfld("running", kobj()))),
					),
				}),
			}}),
			wantStatus: rec(
				fld("containers", rec(
					fld("job", rec(fld("state", lkal.Enum("running")))),
					fld("srv", rec(fld("state", lkal.Enum("running")))),
				)),
				fld("phase", lkal.Enum("running")),
				fld("restartCount", lkal.Int(3)),
			),
			wantExpandRestart: func() *int64 { v := int64(3); return &v }(),
			checkRoundTrip:    true,
		},
		{
			name: "two_containers_differing_restart_count_strict",
			mode: ModeStrict,
			input: mcPod(twoSpec, &KrmObject{Fields: []KrmField{
				kfld("phase", KrmString("Running")),
				kfld("containerStatuses", KrmArray{
					kobj(
						kfld("name", KrmString("job")),
						kfld("restartCount", KrmInt(1)),
						kfld("state", kobj(kfld("running", kobj()))),
					),
					kobj(
						kfld("name", KrmString("srv")),
						kfld("restartCount", KrmInt(2)),
						kfld("state", kobj(kfld("running", kobj()))),
					),
				}),
			}}),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "status.containerStatuses.srv.restartCount",
		},
		{
			name: "two_containers_differing_restart_count_oracle",
			mode: ModeOracleProject,
			input: mcPod(twoSpec, &KrmObject{Fields: []KrmField{
				kfld("phase", KrmString("Running")),
				kfld("containerStatuses", KrmArray{
					kobj(
						kfld("name", KrmString("job")),
						kfld("restartCount", KrmInt(1)),
						kfld("state", kobj(kfld("running", kobj()))),
					),
					kobj(
						kfld("name", KrmString("srv")),
						kfld("restartCount", KrmInt(2)),
						kfld("state", kobj(kfld("running", kobj()))),
					),
				}),
			}}),
			wantDropped: []string{
				"status.containerStatuses.job.restartCount",
				"status.containerStatuses.srv.restartCount",
			},
			wantStatus: rec(
				fld("containers", rec(
					fld("job", rec(fld("state", lkal.Enum("running")))),
					fld("srv", rec(fld("state", lkal.Enum("running")))),
				)),
				fld("phase", lkal.Enum("running")),
			),
			checkRoundTrip: true,
		},
		{
			name: "single_container_keeps_old_mapping_running_lastState",
			mode: ModeStrict,
			input: mcPod(oneSpec, &KrmObject{Fields: []KrmField{
				kfld("phase", KrmString("Running")),
				kfld("containerStatuses", KrmArray{
					kobj(
						kfld("name", KrmString("app")),
						kfld("restartCount", KrmInt(2)),
						kfld("state", kobj(kfld("running", kobj()))),
						kfld("lastState", kobj(kfld("terminated", kobj(kfld("exitCode", KrmInt(137)))))),
					),
				}),
			}}),
			wantStatus: rec(
				fld("containers", rec(
					fld("app", rec(fld("lastExitCode", lkal.Int(137)), fld("state", lkal.Enum("running")))),
				)),
				fld("lastExitCode", lkal.Int(137)),
				fld("phase", lkal.Enum("running")),
				fld("restartCount", lkal.Int(2)),
			),
			checkRoundTrip: true,
		},
		{
			name: "single_container_keeps_old_mapping_failed_terminated",
			mode: ModeStrict,
			input: mcPod(oneSpec, &KrmObject{Fields: []KrmField{
				kfld("phase", KrmString("Failed")),
				kfld("containerStatuses", KrmArray{
					kobj(
						kfld("name", KrmString("app")),
						kfld("restartCount", KrmInt(1)),
						kfld("state", kobj(kfld("terminated", kobj(kfld("exitCode", KrmInt(2)))))),
					),
				}),
			}}),
			wantStatus: rec(
				fld("containers", rec(
					fld("app", rec(fld("lastExitCode", lkal.Int(2)), fld("state", lkal.Enum("exited")))),
				)),
				fld("lastExitCode", lkal.Int(2)),
				fld("phase", lkal.Enum("failed")),
				fld("restartCount", lkal.Int(1)),
			),
			checkRoundTrip: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res1, err := FromKRM(tc.mode, tc.input)
			if tc.wantErr != nil {
				assertMapError(t, err, tc.wantErr, tc.wantErrPath)
				return
			}
			if err != nil {
				t.Fatalf("FromKRM(%s) failed: %v", tc.mode, err)
			}
			if !slices.Equal(res1.DroppedFields, tc.wantDropped) {
				t.Fatalf("DroppedFields = %v, want %v", res1.DroppedFields, tc.wantDropped)
			}
			validateWithKindSchema(t, work.UnitSchema(), res1.Doc)

			gotStatus, ok := getLKALRecord(res1.Doc, "status")
			if !ok {
				t.Fatal("missing status record")
			}
			if !lkal.Equal(gotStatus, tc.wantStatus) {
				t.Fatalf("status mismatch:\ngot:  %#v\nwant: %#v", gotStatus, tc.wantStatus)
			}

			if tc.checkRoundTrip {
				krmRes, err := ToKRM(res1.Tenant, res1.Doc)
				if err != nil {
					t.Fatalf("ToKRM failed: %v", err)
				}
				if tc.wantExpandRestart != nil {
					stVal, ok := krmRes.Primary.Get("status")
					if !ok {
						t.Fatal("ToKRM missing status")
					}
					csVal, ok := stVal.(KrmObject).Get("containerStatuses")
					if !ok {
						t.Fatal("ToKRM missing status.containerStatuses")
					}
					csArr := csVal.(KrmArray)
					if len(csArr) != 2 {
						t.Fatalf("len(containerStatuses) = %d, want 2", len(csArr))
					}
					for i, elem := range csArr {
						rc, ok := elem.(KrmObject).Get("restartCount")
						if !ok || rc != KrmInt(*tc.wantExpandRestart) {
							t.Fatalf("containerStatuses[%d].restartCount = %#v (ok=%v), want %d", i, rc, ok, *tc.wantExpandRestart)
						}
					}
				}
				res2, err := FromKRM(ModeStrict, krmRes.Primary)
				if err != nil {
					t.Fatalf("FromKRM #2 failed: %v", err)
				}
				if !lkal.Equal(res2.Doc, res1.Doc) {
					t.Fatalf("round-trip mismatch:\ngot:  %#v\nwant: %#v", res2.Doc, res1.Doc)
				}
			}
		})
	}
}

func TestMultiContainerRejectionsFromKRM(t *testing.T) {
	thirtyThreeKRM := make(KrmArray, 33)
	for i := range 33 {
		thirtyThreeKRM[i] = mcContainer(fmt.Sprintf("c-%02d", i), "registry.example/app:1.0")
	}

	baseOne := func(extra ...KrmField) []KrmField {
		fields := []KrmField{
			kfld("restartPolicy", KrmString("Always")),
			kfld("terminationGracePeriodSeconds", KrmInt(30)),
			kfld("containers", KrmArray{mcContainer("app", "registry.example/app:1.0")}),
		}
		return append(fields, extra...)
	}

	cases := []struct {
		name        string
		mode        Mode
		input       KrmObject
		wantErr     error
		wantErrPath string
		wantDropped []string
	}{
		{
			name: "pod_empty_containers",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers",
		},
		{
			name: "rs_empty_containers",
			mode: ModeStrict,
			input: mcReplicaSet([]KrmField{
				kfld("containers", KrmArray{}),
			}),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.template.spec.containers",
		},
		{
			name: "pod_duplicate_container_names",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("dup", "registry.example/a:1"),
					mcContainer("dup", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers",
		},
		{
			name: "pod_invalid_container_name",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("Bad_Name", "registry.example/a:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers",
		},
		{
			name: "pod_33_containers",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("containers", thirtyThreeKRM),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers",
		},
		{
			name: "rs_33_containers",
			mode: ModeStrict,
			input: mcReplicaSet([]KrmField{
				kfld("containers", thirtyThreeKRM),
			}),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.template.spec.containers",
		},
		{
			name: "pod_initContainers_nonempty_strict",
			mode: ModeStrict,
			input: mcPod(baseOne(
				kfld("initContainers", KrmArray{mcContainer("init", "registry.example/init:1")}),
			), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.initContainers",
		},
		{
			name: "pod_initContainers_nonempty_oracle",
			mode: ModeOracleProject,
			input: mcPod(baseOne(
				kfld("initContainers", KrmArray{mcContainer("init", "registry.example/init:1")}),
			), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.initContainers",
		},
		{
			name: "rs_initContainers_nonempty_strict",
			mode: ModeStrict,
			input: mcReplicaSet(baseOne(
				kfld("initContainers", KrmArray{mcContainer("init", "registry.example/init:1")}),
			)),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.template.spec.initContainers",
		},
		{
			name: "pod_initContainers_empty_strict",
			mode: ModeStrict,
			input: mcPod(baseOne(
				kfld("initContainers", KrmArray{}),
			), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.initContainers",
		},
		{
			name: "pod_initContainers_empty_oracle",
			mode: ModeOracleProject,
			input: mcPod(baseOne(
				kfld("initContainers", KrmArray{}),
			), nil),
			wantDropped: []string{"spec.initContainers"},
		},
		{
			name: "pod_ephemeralContainers_nonempty_strict",
			mode: ModeStrict,
			input: mcPod(baseOne(
				kfld("ephemeralContainers", KrmArray{mcContainer("dbg", "registry.example/dbg:1")}),
			), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.ephemeralContainers",
		},
		{
			name: "pod_ephemeralContainers_nonempty_oracle",
			mode: ModeOracleProject,
			input: mcPod(baseOne(
				kfld("ephemeralContainers", KrmArray{mcContainer("dbg", "registry.example/dbg:1")}),
			), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.ephemeralContainers",
		},
		{
			name: "pod_ephemeralContainers_empty_strict",
			mode: ModeStrict,
			input: mcPod(baseOne(
				kfld("ephemeralContainers", KrmArray{}),
			), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.ephemeralContainers",
		},
		{
			name: "pod_ephemeralContainers_empty_oracle",
			mode: ModeOracleProject,
			input: mcPod(baseOne(
				kfld("ephemeralContainers", KrmArray{}),
			), nil),
			wantDropped: []string{"spec.ephemeralContainers"},
		},
		{
			name:        "pod_shareProcessNamespace_strict",
			mode:        ModeStrict,
			input:       mcPod(baseOne(kfld("shareProcessNamespace", KrmBool(true))), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.shareProcessNamespace",
		},
		{
			name:        "pod_shareProcessNamespace_oracle",
			mode:        ModeOracleProject,
			input:       mcPod(baseOne(kfld("shareProcessNamespace", KrmBool(true))), nil),
			wantDropped: []string{"spec.shareProcessNamespace"},
		},
		{
			name:        "pod_hostNetwork_strict",
			mode:        ModeStrict,
			input:       mcPod(baseOne(kfld("hostNetwork", KrmBool(true))), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.hostNetwork",
		},
		{
			name:        "pod_hostNetwork_oracle",
			mode:        ModeOracleProject,
			input:       mcPod(baseOne(kfld("hostNetwork", KrmBool(true))), nil),
			wantDropped: []string{"spec.hostNetwork"},
		},
		{
			name:        "pod_hostPID_strict",
			mode:        ModeStrict,
			input:       mcPod(baseOne(kfld("hostPID", KrmBool(true))), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.hostPID",
		},
		{
			name:        "pod_hostPID_oracle",
			mode:        ModeOracleProject,
			input:       mcPod(baseOne(kfld("hostPID", KrmBool(true))), nil),
			wantDropped: []string{"spec.hostPID"},
		},
		{
			name:        "pod_hostIPC_strict",
			mode:        ModeStrict,
			input:       mcPod(baseOne(kfld("hostIPC", KrmBool(true))), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.hostIPC",
		},
		{
			name:        "pod_hostIPC_oracle",
			mode:        ModeOracleProject,
			input:       mcPod(baseOne(kfld("hostIPC", KrmBool(true))), nil),
			wantDropped: []string{"spec.hostIPC"},
		},
		{
			name:        "pod_hostUsers_strict",
			mode:        ModeStrict,
			input:       mcPod(baseOne(kfld("hostUsers", KrmBool(false))), nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.hostUsers",
		},
		{
			name:        "pod_hostUsers_oracle",
			mode:        ModeOracleProject,
			input:       mcPod(baseOne(kfld("hostUsers", KrmBool(false))), nil),
			wantDropped: []string{"spec.hostUsers"},
		},
		{
			name: "pod_container_ports_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("ports", KrmArray{kobj(kfld("containerPort", KrmInt(8080)))}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[1].ports",
		},
		{
			name: "pod_container_ports_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("ports", KrmArray{kobj(kfld("containerPort", KrmInt(8080)))}),
					),
				}),
			}, nil),
			wantDropped: []string{"spec.containers[1].ports"},
		},
		{
			name: "pod_container_resources_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("resources", kobj(kfld("limits", kobj(kfld("cpu", KrmString("100m")))))),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[0].resources",
		},
		{
			name: "pod_container_resources_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("resources", kobj(kfld("limits", kobj(kfld("cpu", KrmString("100m")))))),
					),
				}),
			}, nil),
			wantDropped: []string{"spec.containers[0].resources"},
		},
		{
			name: "pod_two_containers_env_valueFrom_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(
								kfld("name", KrmString("SECRET_VAL")),
								kfld("valueFrom", kobj(
									kfld("secretKeyRef", kobj(
										kfld("name", KrmString("my-sec")),
										kfld("key", KrmString("k")),
									)),
								)),
							),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[0].env.SECRET_VAL.valueFrom",
		},
		{
			name: "pod_two_containers_env_valueFrom_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(
								kfld("name", KrmString("SECRET_VAL")),
								kfld("valueFrom", kobj(
									kfld("secretKeyRef", kobj(
										kfld("name", KrmString("my-sec")),
										kfld("key", KrmString("k")),
									)),
								)),
							),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantDropped: []string{"spec.containers[0].env.SECRET_VAL"},
		},
		{
			name: "pod_two_containers_envFrom_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(
								kfld("prefix", KrmString("CM_")),
								kfld("configMapRef", kobj(kfld("name", KrmString("my-cm")))),
							),
						}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[1].envFrom",
		},
		{
			name: "pod_two_containers_envFrom_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(
								kfld("prefix", KrmString("CM_")),
								kfld("configMapRef", kobj(kfld("name", KrmString("my-cm")))),
							),
						}),
					),
				}),
			}, nil),
			wantDropped: []string{"spec.containers[1].envFrom"},
		},
		{
			name: "pod_two_containers_envFrom_no_prefix_configMapRef_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(kfld("configMapRef", kobj(kfld("name", KrmString("cfg"))))),
						}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[1].envFrom",
		},
		{
			name: "pod_two_containers_envFrom_no_prefix_configMapRef_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(kfld("configMapRef", kobj(kfld("name", KrmString("cfg"))))),
						}),
					),
				}),
			}, nil),
			wantDropped: []string{"spec.containers[1].envFrom"},
		},
		{
			name: "pod_two_containers_envFrom_no_prefix_secretRef_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(kfld("secretRef", kobj(kfld("name", KrmString("sec")), kfld("optional", KrmBool(true))))),
						}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[1].envFrom",
		},
		{
			name: "pod_two_containers_envFrom_multiple_no_prefix_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("restartPolicy", KrmString("Always")),
				kfld("terminationGracePeriodSeconds", KrmInt(30)),
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(kfld("configMapRef", kobj(kfld("name", KrmString("cm-a"))))),
							kobj(kfld("secretRef", kobj(kfld("name", KrmString("sec-b")), kfld("optional", KrmBool(true))))),
						}),
					),
				}),
			}, nil),
			wantDropped: []string{"spec.containers[1].envFrom"},
		},
		{
			name: "pod_two_containers_envFrom_malformed_not_object_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{KrmString("bad")}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[1].envFrom",
		},
		{
			name: "pod_two_containers_envFrom_malformed_no_source_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{kobj()}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[1].envFrom",
		},
		{
			name: "pod_two_containers_envFrom_malformed_bad_prefix_type_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(kfld("prefix", KrmInt(1)), kfld("configMapRef", kobj(kfld("name", KrmString("cfg"))))),
						}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[1].envFrom.prefix",
		},
		{
			name: "pod_two_containers_envFrom_malformed_bad_optional_type_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(kfld("configMapRef", kobj(kfld("name", KrmString("cfg")), kfld("optional", KrmString("yes"))))),
						}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[1].envFrom.configMapRef.optional",
		},
		{
			name: "pod_two_containers_envFrom_cross_tenant_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1"),
					mcContainer("b", "registry.example/b:1",
						kfld("envFrom", KrmArray{
							kobj(kfld("secretRef", kobj(kfld("namespace", KrmString("other")), kfld("name", KrmString("sec"))))),
						}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelTenantBoundary,
			wantErrPath: "spec.containers[1].envFrom.secretRef.namespace",
		},
		{
			name: "pod_two_containers_env_valueFrom_configMapKeyRef_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(
								kfld("name", KrmString("CFG_VAL")),
								kfld("valueFrom", kobj(kfld("configMapKeyRef", kobj(
									kfld("name", KrmString("my-cm")),
									kfld("key", KrmString("k")),
									kfld("optional", KrmBool(true)),
								)))),
							),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[0].env.CFG_VAL.valueFrom",
		},
		{
			name: "pod_two_containers_env_valueFrom_fieldRef_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(
								kfld("name", KrmString("POD_NAME")),
								kfld("valueFrom", kobj(kfld("fieldRef", kobj(kfld("fieldPath", KrmString("metadata.name")))))),
							),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[0].env.POD_NAME.valueFrom",
		},
		{
			name: "pod_two_containers_env_valueFrom_fieldRef_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(
								kfld("name", KrmString("POD_NAME")),
								kfld("valueFrom", kobj(kfld("fieldRef", kobj(kfld("fieldPath", KrmString("metadata.name")))))),
							),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantDropped: []string{"spec.containers[0].env.POD_NAME"},
		},
		{
			name: "pod_two_containers_env_valueFrom_resourceFieldRef_strict",
			mode: ModeStrict,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(
								kfld("name", KrmString("CPU_LIM")),
								kfld("valueFrom", kobj(kfld("resourceFieldRef", kobj(
									kfld("containerName", KrmString("a")),
									kfld("resource", KrmString("limits.cpu")),
									kfld("divisor", KrmString("1m")),
								)))),
							),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec.containers[0].env.CPU_LIM.valueFrom",
		},
		{
			name: "pod_two_containers_env_valueFrom_all_four_sources_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(
								kfld("name", KrmString("A_CFG")),
								kfld("valueFrom", kobj(kfld("configMapKeyRef", kobj(
									kfld("name", KrmString("my-cm")),
									kfld("key", KrmString("k")),
									kfld("optional", KrmBool(true)),
								)))),
							),
							kobj(
								kfld("name", KrmString("B_FIELD")),
								kfld("valueFrom", kobj(kfld("fieldRef", kobj(
									kfld("apiVersion", KrmString("v1")),
									kfld("fieldPath", KrmString("status.podIP")),
								)))),
							),
							kobj(
								kfld("name", KrmString("C_RES")),
								kfld("valueFrom", kobj(kfld("resourceFieldRef", kobj(
									kfld("resource", KrmString("limits.memory")),
									kfld("divisor", KrmInt(1)),
								)))),
							),
							kobj(
								kfld("name", KrmString("D_SEC")),
								kfld("valueFrom", kobj(kfld("secretKeyRef", kobj(
									kfld("name", KrmString("my-sec")),
									kfld("key", KrmString("tok")),
								)))),
							),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantDropped: []string{
				"spec.containers[0].env.A_CFG",
				"spec.containers[0].env.B_FIELD",
				"spec.containers[0].env.C_RES",
				"spec.containers[0].env.D_SEC",
			},
		},
		{
			name: "pod_two_containers_env_valueFrom_malformed_not_object_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(kfld("name", KrmString("BAD")), kfld("valueFrom", KrmString("nope"))),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[0].env.BAD.valueFrom",
		},
		{
			name: "pod_two_containers_env_valueFrom_malformed_empty_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(kfld("name", KrmString("BAD")), kfld("valueFrom", kobj())),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[0].env.BAD.valueFrom",
		},
		{
			name: "pod_two_containers_env_valueFrom_malformed_two_sources_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(kfld("name", KrmString("BAD")), kfld("valueFrom", kobj(
								kfld("fieldRef", kobj(kfld("fieldPath", KrmString("metadata.name")))),
								kfld("secretKeyRef", kobj(kfld("name", KrmString("s")), kfld("key", KrmString("k")))),
							))),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[0].env.BAD.valueFrom",
		},
		{
			name: "pod_two_containers_env_valueFrom_malformed_fieldRef_bad_type_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(kfld("name", KrmString("BAD")), kfld("valueFrom", kobj(
								kfld("fieldRef", kobj(kfld("fieldPath", KrmInt(1)))),
							))),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[0].env.BAD.valueFrom.fieldRef.fieldPath",
		},
		{
			name: "pod_two_containers_env_valueFrom_malformed_resourceFieldRef_missing_resource_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(kfld("name", KrmString("BAD")), kfld("valueFrom", kobj(
								kfld("resourceFieldRef", kobj()),
							))),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[0].env.BAD.valueFrom.resourceFieldRef.resource",
		},
		{
			name: "pod_two_containers_env_valueFrom_cross_tenant_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("env", KrmArray{
							kobj(kfld("name", KrmString("SEC")), kfld("valueFrom", kobj(
								kfld("secretKeyRef", kobj(
									kfld("namespace", KrmString("other")),
									kfld("name", KrmString("my-sec")),
									kfld("key", KrmString("k")),
								)),
							))),
						}),
					),
					mcContainer("b", "registry.example/b:1"),
				}),
			}, nil),
			wantErr:     ErrSentinelTenantBoundary,
			wantErrPath: "spec.containers[0].env.SEC.valueFrom.secretKeyRef.namespace",
		},
		{
			name: "pod_single_container_envFrom_no_prefix_unchanged_oracle",
			mode: ModeOracleProject,
			input: mcPod([]KrmField{
				kfld("containers", KrmArray{
					mcContainer("a", "registry.example/a:1",
						kfld("envFrom", KrmArray{
							kobj(kfld("configMapRef", kobj(kfld("name", KrmString("cfg"))))),
						}),
					),
				}),
			}, nil),
			wantErr:     ErrSentinelMalformed,
			wantErrPath: "spec.containers[0].envFrom",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := FromKRM(tc.mode, tc.input)
			if tc.wantErr != nil {
				assertMapError(t, err, tc.wantErr, tc.wantErrPath)
				return
			}
			if err != nil {
				t.Fatalf("FromKRM(%s) failed: %v", tc.mode, err)
			}
			if !slices.Equal(res.DroppedFields, tc.wantDropped) {
				t.Fatalf("DroppedFields = %v, want %v", res.DroppedFields, tc.wantDropped)
			}
		})
	}
}

func TestMultiContainerRejectionsToKRM(t *testing.T) {
	unitDoc := func(containers lkal.Record, extraSpec ...lkal.Field) lkal.Record {
		specFields := []lkal.Field{
			fld("containers", containers),
			fld("runtimeClass", lkal.String("runc")),
			fld("restart", lkal.Enum("always")),
			fld("stopGraceMs", lkal.Int(30000)),
		}
		specFields = append(specFields, extraSpec...)
		return rec(
			fld("meta", rec(
				fld("group", lkal.String("work.nayutar")),
				fld("kind", lkal.String("unit")),
				fld("name", lkal.String("demo")),
			)),
			fld("spec", lkal.Record{Fields: specFields}),
		)
	}

	workloadDoc := func(containers lkal.Record, extraSpec ...lkal.Field) lkal.Record {
		specFields := []lkal.Field{
			fld("replicas", lkal.Int(2)),
			fld("template", rec(
				fld("containers", containers),
				fld("runtimeClass", lkal.String("runc")),
				fld("restart", lkal.Enum("always")),
				fld("stopGraceMs", lkal.Int(30000)),
			)),
		}
		specFields = append(specFields, extraSpec...)
		return rec(
			fld("meta", rec(
				fld("group", lkal.String("work.nayutar")),
				fld("kind", lkal.String("workload")),
				fld("name", lkal.String("demo")),
			)),
			fld("spec", lkal.Record{Fields: specFields}),
		)
	}

	twoCanonical := rec(
		fld("a", rec(fld("image", lkal.String("registry.example/a:1")), fld("order", lkal.Int(10)))),
		fld("b", rec(fld("image", lkal.String("registry.example/b:1")), fld("order", lkal.Int(20)))),
	)
	oneCanonical := rec(
		fld("a", rec(fld("image", lkal.String("registry.example/a:1")), fld("order", lkal.Int(10)))),
	)
	refsMap := rec(
		fld("DB_PASS", lkal.Ref{"secret", "db-creds", "spec", "data", "password"}),
	)
	nonCanonicalOrder := rec(
		fld("a", rec(fld("image", lkal.String("registry.example/a:1")), fld("order", lkal.Int(10)))),
		fld("b", rec(fld("image", lkal.String("registry.example/b:1")), fld("order", lkal.Int(30)))),
	)
	conflictingMountSource := rec(
		fld("a", rec(
			fld("image", lkal.String("registry.example/a:1")),
			fld("order", lkal.Int(10)),
			fld("mounts", rec(
				fld("shared", rec(
					fld("source", lkal.String("/var/lib/one")),
					fld("destination", lkal.String("/mnt/a")),
				)),
			)),
		)),
		fld("b", rec(
			fld("image", lkal.String("registry.example/b:1")),
			fld("order", lkal.Int(20)),
			fld("mounts", rec(
				fld("shared", rec(
					fld("source", lkal.String("/var/lib/two")),
					fld("destination", lkal.String("/mnt/b")),
				)),
			)),
		)),
	)

	cases := []struct {
		name           string
		doc            lkal.Record
		wantErr        error
		wantErrPath    string
		checkRoundTrip bool
	}{
		{
			name:        "unit_two_containers_with_refs",
			doc:         unitDoc(twoCanonical, fld("refs", refsMap)),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec/refs",
		},
		{
			name:        "workload_two_containers_with_refs",
			doc:         workloadDoc(twoCanonical, fld("refs", refsMap)),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec/refs",
		},
		{
			name:           "unit_single_container_with_refs_roundtrips",
			doc:            unitDoc(oneCanonical, fld("refs", refsMap)),
			checkRoundTrip: true,
		},
		{
			name:           "workload_single_container_with_refs_roundtrips",
			doc:            workloadDoc(oneCanonical, fld("refs", refsMap)),
			checkRoundTrip: true,
		},
		{
			name:        "unit_non_canonical_order_10_30",
			doc:         unitDoc(nonCanonicalOrder),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec/containers/b/order",
		},
		{
			name:        "workload_non_canonical_order_10_30",
			doc:         workloadDoc(nonCanonicalOrder),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec/template/containers/b/order",
		},
		{
			name:        "unit_shared_mount_key_conflicting_source",
			doc:         unitDoc(conflictingMountSource),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec/containers/b/mounts/shared/source",
		},
		{
			name:        "workload_shared_mount_key_conflicting_source",
			doc:         workloadDoc(conflictingMountSource),
			wantErr:     ErrSentinelUnsupportedFeature,
			wantErrPath: "spec/template/containers/b/mounts/shared/source",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			krmRes, err := ToKRM("tenant-a", tc.doc)
			if tc.wantErr != nil {
				assertMapError(t, err, tc.wantErr, tc.wantErrPath)
				return
			}
			if err != nil {
				t.Fatalf("ToKRM failed: %v", err)
			}
			if tc.checkRoundTrip {
				back, err := FromKRM(ModeStrict, krmRes.Primary)
				if err != nil {
					t.Fatalf("FromKRM failed: %v", err)
				}
				if !lkal.Equal(back.Doc, tc.doc) {
					t.Fatalf("round-trip mismatch:\ngot:  %#v\nwant: %#v", back.Doc, tc.doc)
				}
			}
		})
	}
}

func TestMultiContainerDeterminism(t *testing.T) {
	defectivePod := mcPod([]KrmField{
		kfld("runtimeClassName", KrmString("runc")),
		kfld("shareProcessNamespace", KrmBool(true)),
		kfld("hostNetwork", KrmBool(true)),
		kfld("hostPID", KrmBool(true)),
		kfld("hostIPC", KrmBool(true)),
		kfld("hostUsers", KrmBool(false)),
		kfld("restartPolicy", KrmString("Always")),
		kfld("terminationGracePeriodSeconds", KrmInt(30)),
		kfld("containers", KrmArray{
			mcContainer("zeta", "registry.example/zeta:1.0",
				kfld("ports", KrmArray{kobj(kfld("containerPort", KrmInt(8080)))}),
			),
			mcContainer("alpha", "registry.example/alpha:1.0",
				kfld("resources", kobj(kfld("limits", kobj(kfld("cpu", KrmString("100m")))))),
			),
		}),
	}, &KrmObject{Fields: []KrmField{
		kfld("phase", KrmString("Running")),
		kfld("podIP", KrmString("10.0.0.5")),
		kfld("containerStatuses", KrmArray{
			kobj(
				kfld("name", KrmString("zeta")),
				kfld("restartCount", KrmInt(1)),
				kfld("state", kobj(kfld("running", kobj()))),
			),
			kobj(
				kfld("name", KrmString("alpha")),
				kfld("restartCount", KrmInt(4)),
				kfld("state", kobj(kfld("running", kobj()))),
			),
		}),
	}})

	wantStrictPath := "spec.hostIPC"
	wantOracleDropped := []string{
		"spec.containers[0].ports",
		"spec.containers[1].resources",
		"spec.hostIPC",
		"spec.hostNetwork",
		"spec.hostPID",
		"spec.hostUsers",
		"spec.runtimeClassName",
		"spec.shareProcessNamespace",
		"status.containerStatuses.alpha.restartCount",
		"status.containerStatuses.zeta.restartCount",
		"status.podIP",
	}

	cases := []struct {
		name string
		mode Mode
	}{
		{name: "strict_50_runs", mode: ModeStrict},
		{name: "oracle_50_runs", mode: ModeOracleProject},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.mode == ModeStrict {
				for i := range 50 {
					_, err := FromKRM(ModeStrict, defectivePod)
					assertMapError(t, err, ErrSentinelUnsupportedFeature, wantStrictPath)
					_ = i
				}
				return
			}

			for i := range 50 {
				res, err := FromKRM(ModeOracleProject, defectivePod)
				if err != nil {
					t.Fatalf("run %d: ModeOracleProject failed: %v", i, err)
				}
				if !slices.Equal(res.DroppedFields, wantOracleDropped) {
					t.Fatalf("run %d: DroppedFields = %v, want %v", i, res.DroppedFields, wantOracleDropped)
				}
			}
		})
	}
}
