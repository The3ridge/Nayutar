package k8smap_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/k8smap"
)

func parseK8sMapDoc(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("env.lkal", []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	return f.Data()
}

func assertK8sMapError(t *testing.T, err error, wantKind k8smap.ErrorKind, wantSubstr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected k8smap error %v (%q), got nil", wantKind, wantSubstr)
	}
	var ke *k8smap.Error
	if !errors.As(err, &ke) {
		t.Fatalf("got error %T (%v), want *k8smap.Error", err, err)
	}
	if ke.Kind != wantKind {
		t.Fatalf("got Error.Kind=%v Path=%q Detail=%q, want %v (%q)", ke.Kind, ke.Path, ke.Detail, wantKind, wantSubstr)
	}
	if wantSubstr != "" && !strings.Contains(ke.Detail, wantSubstr) {
		t.Fatalf("got Error.Detail=%q (Path=%q), want substring %q", ke.Detail, ke.Path, wantSubstr)
	}
}

func TestToKRMBoundaryCases(t *testing.T) {
	validUnit := parseK8sMapDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u1"
}
spec {
  containers "app" {
    order = 10
    image = "img:1"
    env { GOOD_KEY = "ok" }
  }
  stopGraceMs = 10000
}
`)
	if _, err := k8smap.ToKRM("alpha", validUnit); err != nil {
		t.Fatalf("ToKRM(valid unit): %v", err)
	}

	validWorkload := parseK8sMapDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w1"
}
spec {
  replicas = 1
  template {
    containers "app" {
      order = 10
      image = "img:1"
      env { GOOD_KEY = "ok" }
    }
    restart = .always
    stopGraceMs = 10000
  }
}
`)
	if _, err := k8smap.ToKRM("alpha", validWorkload); err != nil {
		t.Fatalf("ToKRM(valid workload): %v", err)
	}

	// Schema-valid mounts are rejected as ErrUnsupportedFeature rather than ErrMalformed.
	unitWithMounts := parseK8sMapDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-mounts"
}
spec {
  containers "app" {
    order = 10
    image = "img:1"
    mounts "m1" { source = "/host/a", destination = "/data/a", options = ["ro"] }
  }
  stopGraceMs = 10000
}
`)
	_, err := k8smap.ToKRM("alpha", unitWithMounts)
	assertK8sMapError(t, err, k8smap.ErrUnsupportedFeature, "mounts")

	workloadWithMounts := parseK8sMapDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-mounts"
}
spec {
  replicas = 1
  template {
    containers "app" {
      order = 10
      image = "img:1"
      mounts "m1" { source = "/host/a", destination = "/data/a", options = ["ro"] }
    }
    restart = .always
    stopGraceMs = 10000
  }
}
`)
	_, err = k8smap.ToKRM("alpha", workloadWithMounts)
	assertK8sMapError(t, err, k8smap.ErrUnsupportedFeature, "mounts")

	// Non-default backoff that satisfies backoffBaseMs <= backoffMaxMs after completion
	// must still be classified as ErrUnsupportedFeature, not ErrMalformed.
	nonDefaultValidBackoff := parseK8sMapDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-nondefault-backoff"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500
}
`)
	_, err = k8smap.ToKRM("alpha", nonDefaultValidBackoff)
	assertK8sMapError(t, err, k8smap.ErrUnsupportedFeature, "backoffBaseMs")

	bodyCases := []struct {
		name     string
		body     string
		wantCode string
	}{
		{
			name: "env_key_1A",
			body: `containers "app" {
    order = 10
    image = "img:1"
    env { "1A" = "bad" }
  }`,
			wantCode: "L510",
		},
		{
			name: "duplicate_mount_destination",
			body: `containers "app" {
    order = 10
    image = "img:1"
    mounts "m1" { source = "/host/a", destination = "/same" }
    mounts "m2" { source = "/host/b", destination = "/same" }
  }`,
			wantCode: "L509",
		},
		{
			name: "empty_mount_option",
			body: `containers "app" {
    order = 10
    image = "img:1"
    mounts "m1" { source = "/host/a", destination = "/data", options = [""] }
  }`,
			wantCode: "L504",
		},
		{
			name: "stopGraceMs_3600001",
			body: `containers "app" { order = 10, image = "img:1" }
  stopGraceMs = 3600001`,
			wantCode: "L504",
		},
		{
			name: "backoff_base_gt_max_explicit",
			body: `containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000`,
			wantCode: "L504",
		},
		{
			name: "backoff_base_one_sided_default_collision",
			body: `containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000`,
			wantCode: "L504",
		},
		{
			name: "backoff_max_one_sided_default_collision",
			body: `containers "app" { order = 10, image = "img:1" }
  backoffMaxMs = 500`,
			wantCode: "L504",
		},
	}

	for _, tc := range bodyCases {
		t.Run("unit/"+tc.name, func(t *testing.T) {
			doc := parseK8sMapDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad"
}
spec {
  `+tc.body+`
}
`)
			_, err := k8smap.ToKRM("alpha", doc)
			assertK8sMapError(t, err, k8smap.ErrMalformed, tc.wantCode)
		})

		t.Run("workload/"+tc.name, func(t *testing.T) {
			doc := parseK8sMapDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-bad"
}
spec {
  replicas = 1
  template {
    restart = .always
    `+tc.body+`
  }
}
`)
			_, err := k8smap.ToKRM("alpha", doc)
			assertK8sMapError(t, err, k8smap.ErrMalformed, tc.wantCode)
		})
	}
}

func kObj(fields ...k8smap.KrmField) k8smap.KrmObject {
	return k8smap.KrmObject{Fields: fields}
}

func kFld(k string, v k8smap.KrmValue) k8smap.KrmField {
	return k8smap.KrmField{Key: k, Value: v}
}

func kPodWithSpec(specFields ...k8smap.KrmField) k8smap.KrmObject {
	return kObj(
		kFld("apiVersion", k8smap.KrmString("v1")),
		kFld("kind", k8smap.KrmString("Pod")),
		kFld("metadata", kObj(
			kFld("name", k8smap.KrmString("p1")),
			kFld("namespace", k8smap.KrmString("alpha")),
		)),
		kFld("spec", kObj(specFields...)),
	)
}

func kReplicaSetWithPodSpec(specFields ...k8smap.KrmField) k8smap.KrmObject {
	return kObj(
		kFld("apiVersion", k8smap.KrmString("apps/v1")),
		kFld("kind", k8smap.KrmString("ReplicaSet")),
		kFld("metadata", kObj(
			kFld("name", k8smap.KrmString("rs1")),
			kFld("namespace", k8smap.KrmString("alpha")),
		)),
		kFld("spec", kObj(
			kFld("replicas", k8smap.KrmInt(1)),
			kFld("selector", kObj(kFld("matchLabels", kObj(kFld("nayutar.io/workload", k8smap.KrmString("rs1")))))),
			kFld("template", kObj(
				kFld("metadata", kObj(kFld("labels", kObj(kFld("nayutar.io/workload", k8smap.KrmString("rs1")))))),
				kFld("spec", kObj(specFields...)),
			)),
		)),
	)
}

func TestFromKRMBoundaryCases(t *testing.T) {
	malformedSpecs := []struct {
		name       string
		specFields []k8smap.KrmField
	}{
		{
			name: "env_key_1A",
			specFields: []k8smap.KrmField{
				kFld("containers", k8smap.KrmArray{
					kObj(
						kFld("name", k8smap.KrmString("app")),
						kFld("image", k8smap.KrmString("img:1")),
						kFld("env", k8smap.KrmArray{
							kObj(kFld("name", k8smap.KrmString("1A")), kFld("value", k8smap.KrmString("bad"))),
						}),
					),
				}),
			},
		},
		{
			name: "undefined_volume_mount",
			specFields: []k8smap.KrmField{
				kFld("containers", k8smap.KrmArray{
					kObj(
						kFld("name", k8smap.KrmString("app")),
						kFld("image", k8smap.KrmString("img:1")),
						kFld("volumeMounts", k8smap.KrmArray{
							kObj(kFld("name", k8smap.KrmString("v1")), kFld("mountPath", k8smap.KrmString("/same"))),
						}),
					),
				}),
			},
		},
		{
			name: "terminationGracePeriodSeconds_3601",
			specFields: []k8smap.KrmField{
				kFld("terminationGracePeriodSeconds", k8smap.KrmInt(3601)),
				kFld("containers", k8smap.KrmArray{
					kObj(kFld("name", k8smap.KrmString("app")), kFld("image", k8smap.KrmString("img:1"))),
				}),
			},
		},
	}

	modes := []struct {
		name string
		mode k8smap.Mode
	}{
		{"strict", k8smap.ModeStrict},
		{"oracleProject", k8smap.ModeOracleProject},
	}

	for _, tc := range malformedSpecs {
		for _, m := range modes {
			t.Run("pod/"+m.name+"/"+tc.name, func(t *testing.T) {
				_, err := k8smap.FromKRM(m.mode, kPodWithSpec(tc.specFields...))
				assertK8sMapError(t, err, k8smap.ErrMalformed, "")
			})
			t.Run("replicaset/"+m.name+"/"+tc.name, func(t *testing.T) {
				_, err := k8smap.FromKRM(m.mode, kReplicaSetWithPodSpec(tc.specFields...))
				assertK8sMapError(t, err, k8smap.ErrMalformed, "")
			})
		}
	}

	// KRM Pod/ReplicaSet has no mount options or backoff fields: unknown fields
	// carrying those values are rejected in ModeStrict and dropped in ModeOracleProject.
	unrepresentableSpecs := []struct {
		name        string
		specFields  []k8smap.KrmField
		wantDropped string
	}{
		{
			name: "mount_options_empty_string",
			specFields: []k8smap.KrmField{
				kFld("volumes", k8smap.KrmArray{
					kObj(kFld("name", k8smap.KrmString("v1")), kFld("hostPath", kObj(kFld("path", k8smap.KrmString("/host/a"))))),
				}),
				kFld("containers", k8smap.KrmArray{
					kObj(
						kFld("name", k8smap.KrmString("app")),
						kFld("image", k8smap.KrmString("img:1")),
						kFld("volumeMounts", k8smap.KrmArray{
							kObj(
								kFld("name", k8smap.KrmString("v1")),
								kFld("mountPath", k8smap.KrmString("/data")),
								kFld("options", k8smap.KrmArray{k8smap.KrmString("")}),
							),
						}),
					),
				}),
			},
			wantDropped: ".containers[0].volumeMounts.v1",
		},
		{
			name: "backoff_fields_not_in_krm",
			specFields: []k8smap.KrmField{
				kFld("backoffBaseMs", k8smap.KrmInt(500000)),
				kFld("containers", k8smap.KrmArray{
					kObj(kFld("name", k8smap.KrmString("app")), kFld("image", k8smap.KrmString("img:1"))),
				}),
			},
			wantDropped: ".backoffBaseMs",
		},
	}

	for _, tc := range unrepresentableSpecs {
		t.Run("pod/strict/"+tc.name, func(t *testing.T) {
			_, err := k8smap.FromKRM(k8smap.ModeStrict, kPodWithSpec(tc.specFields...))
			assertK8sMapError(t, err, k8smap.ErrUnsupportedFeature, "")
		})
		t.Run("pod/oracleProject/"+tc.name, func(t *testing.T) {
			res, err := k8smap.FromKRM(k8smap.ModeOracleProject, kPodWithSpec(tc.specFields...))
			if err != nil {
				t.Fatalf("FromKRM(ModeOracleProject): %v", err)
			}
			want := "spec" + tc.wantDropped
			found := false
			for _, d := range res.DroppedFields {
				if d == want {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("DroppedFields = %v, want %q", res.DroppedFields, want)
			}
		})
	}
}
