package k8smap

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestADR0127HostPathFromKRM(t *testing.T) {
	mkPod := func(specFields ...KrmField) KrmObject {
		return kobj(
			kfld("apiVersion", KrmString("v1")),
			kfld("kind", KrmString("Pod")),
			kfld("metadata", kobj(
				kfld("name", KrmString("p1")),
				kfld("namespace", KrmString("alpha")),
			)),
			kfld("spec", kobj(specFields...)),
		)
	}
	mkRS := func(specFields ...KrmField) KrmObject {
		sel := kobj(kfld(workloadSelectorLabelKey, KrmString("rs1")))
		return kobj(
			kfld("apiVersion", KrmString("apps/v1")),
			kfld("kind", KrmString("ReplicaSet")),
			kfld("metadata", kobj(
				kfld("name", KrmString("rs1")),
				kfld("namespace", KrmString("alpha")),
			)),
			kfld("spec", kobj(
				kfld("replicas", KrmInt(1)),
				kfld("selector", kobj(kfld("matchLabels", sel))),
				kfld("template", kobj(
					kfld("metadata", kobj(kfld("labels", sel))),
					kfld("spec", kobj(specFields...)),
				)),
			)),
		)
	}

	kinds := []struct {
		name      string
		prefix    string
		mountPath []string
		schema    *resource.KindSchema
		build     func(...KrmField) KrmObject
	}{
		{
			name:      "pod",
			prefix:    "spec",
			mountPath: []string{"spec", "containers"},
			schema:    work.UnitSchema(),
			build:     mkPod,
		},
		{
			name:      "replicaset",
			prefix:    "spec.template.spec",
			mountPath: []string{"spec", "template", "containers"},
			schema:    work.WorkloadSchema(),
			build:     mkRS,
		},
	}

	unsupportedCases := []struct {
		name        string
		specFields  []KrmField
		wantDropped func(prefix string) []string
	}{
		{
			name: "hostPath_mounted",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(kfld("name", KrmString("hp")), kfld("hostPath", kobj(kfld("path", KrmString("/srv/data"))))),
				}),
				kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("volumeMounts", KrmArray{
							kobj(kfld("name", KrmString("hp")), kfld("mountPath", KrmString("/data")), kfld("readOnly", KrmBool(true))),
						}),
					),
				}),
			},
			wantDropped: func(p string) []string {
				return []string{p + ".containers[0].volumeMounts.hp", p + ".volumes.hp"}
			},
		},
		{
			name: "hostPath_with_type_and_multi_container",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(
						kfld("name", KrmString("shared")),
						kfld("hostPath", kobj(
							kfld("path", KrmString("/srv/shared")),
							kfld("type", KrmString("Directory")),
						)),
					),
				}),
				kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("writer")),
						kfld("image", KrmString("img:1")),
						kfld("volumeMounts", KrmArray{
							kobj(kfld("name", KrmString("shared")), kfld("mountPath", KrmString("/out"))),
						}),
					),
					kobj(
						kfld("name", KrmString("reader")),
						kfld("image", KrmString("img:2")),
						kfld("volumeMounts", KrmArray{
							kobj(kfld("name", KrmString("shared")), kfld("mountPath", KrmString("/in")), kfld("readOnly", KrmBool(true))),
						}),
					),
				}),
			},
			wantDropped: func(p string) []string {
				return []string{
					p + ".containers[0].volumeMounts.shared",
					p + ".containers[1].volumeMounts.shared",
					p + ".volumes.shared",
				}
			},
		},
		{
			name: "hostPath_unmounted",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(kfld("name", KrmString("unused")), kfld("hostPath", kobj(kfld("path", KrmString("/srv/u"))))),
				}),
				kfld("containers", KrmArray{
					kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1"))),
				}),
			},
			wantDropped: func(p string) []string {
				return []string{p + ".volumes.unused"}
			},
		},
		{
			name: "emptyDir_unchanged",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(kfld("name", KrmString("scratch")), kfld("emptyDir", kobj())),
				}),
				kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("volumeMounts", KrmArray{
							kobj(kfld("name", KrmString("scratch")), kfld("mountPath", KrmString("/tmp"))),
						}),
					),
				}),
			},
			wantDropped: func(p string) []string {
				return []string{p + ".containers[0].volumeMounts.scratch", p + ".volumes.scratch"}
			},
		},
		{
			name: "projected_unchanged",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(kfld("name", KrmString("tok")), kfld("projected", kobj())),
				}),
				kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("volumeMounts", KrmArray{
							kobj(kfld("name", KrmString("tok")), kfld("mountPath", KrmString("/var/run/tok"))),
						}),
					),
				}),
			},
			wantDropped: func(p string) []string {
				return []string{p + ".containers[0].volumeMounts.tok", p + ".volumes.tok"}
			},
		},
	}

	for _, k := range kinds {
		for _, tc := range unsupportedCases {
			obj := k.build(tc.specFields...)
			t.Run(k.name+"/strict/"+tc.name, func(t *testing.T) {
				_, err := FromKRM(ModeStrict, obj)
				if !errors.Is(err, ErrSentinelUnsupportedFeature) {
					t.Fatalf("FromKRM(ModeStrict) err = %v, want ErrUnsupportedFeature", err)
				}
			})
			t.Run(k.name+"/oracleProject/"+tc.name, func(t *testing.T) {
				res, err := FromKRM(ModeOracleProject, obj)
				if err != nil {
					t.Fatalf("FromKRM(ModeOracleProject) failed: %v", err)
				}
				want := tc.wantDropped(k.prefix)
				if !slices.Equal(res.DroppedFields, want) {
					t.Fatalf("DroppedFields = %v, want %v", res.DroppedFields, want)
				}
				validateWithKindSchema(t, k.schema, res.Doc)
				// Ensure no container has mounts emitted.
				ctrsVal, ok := lkalField(res.Doc, k.mountPath...)
				if !ok {
					t.Fatalf("missing containers at %v", k.mountPath)
				}
				for _, cf := range ctrsVal.(lkal.Record).Fields {
					if _, hasMounts := getLKALField(cf.Value.(lkal.Record), "mounts"); hasMounts {
						t.Fatalf("container %q unexpectedly has mounts field", cf.Key)
					}
				}
				// Resulting envelope must cleanly round-trip through ToKRM.
				if _, err := ToKRM(res.Tenant, res.Doc); err != nil {
					t.Fatalf("ToKRM(projected) failed: %v", err)
				}
			})
		}
	}

	malformedCases := []struct {
		name       string
		specFields []KrmField
	}{
		{
			name: "parity2_non_object_hostPath_with_emptyDir",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(kfld("name", KrmString("v1")), kfld("hostPath", KrmString("bad")), kfld("emptyDir", kobj())),
				}),
				kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
			},
		},
		{
			name: "hostPath_missing_path",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(kfld("name", KrmString("v1")), kfld("hostPath", kobj())),
				}),
				kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
			},
		},
		{
			name: "hostPath_empty_path_with_type",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(kfld("name", KrmString("v1")), kfld("hostPath", kobj(kfld("path", KrmString("")), kfld("type", KrmString("Directory"))))),
				}),
				kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
			},
		},
		{
			name: "hostPath_non_string_path",
			specFields: []KrmField{
				kfld("volumes", KrmArray{
					kobj(kfld("name", KrmString("v1")), kfld("hostPath", kobj(kfld("path", KrmInt(42))))),
				}),
				kfld("containers", KrmArray{kobj(kfld("name", KrmString("main")), kfld("image", KrmString("img:1")))}),
			},
		},
		{
			name: "volumeMount_references_undefined_volume",
			specFields: []KrmField{
				kfld("containers", KrmArray{
					kobj(
						kfld("name", KrmString("main")),
						kfld("image", KrmString("img:1")),
						kfld("volumeMounts", KrmArray{
							kobj(kfld("name", KrmString("ghost")), kfld("mountPath", KrmString("/data"))),
						}),
					),
				}),
			},
		},
	}

	for _, k := range kinds {
		for _, tc := range malformedCases {
			obj := k.build(tc.specFields...)
			for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
				t.Run(k.name+"/"+mode.String()+"/malformed/"+tc.name, func(t *testing.T) {
					_, err := FromKRM(mode, obj)
					if !errors.Is(err, ErrSentinelMalformed) {
						t.Fatalf("FromKRM(%s) err = %v, want ErrMalformed", mode, err)
					}
				})
			}
		}
	}

	// Empty volumes and volumeMounts arrays remain accepted in both modes.
	for _, k := range kinds {
		obj := k.build(
			kfld("volumes", KrmArray{}),
			kfld("containers", KrmArray{
				kobj(
					kfld("name", KrmString("main")),
					kfld("image", KrmString("img:1")),
					kfld("volumeMounts", KrmArray{}),
				),
			}),
		)
		for _, mode := range []Mode{ModeStrict, ModeOracleProject} {
			t.Run(k.name+"/"+mode.String()+"/empty_volumes_and_mounts", func(t *testing.T) {
				res, err := FromKRM(mode, obj)
				if err != nil {
					t.Fatalf("FromKRM(%s) failed: %v", mode, err)
				}
				if len(res.DroppedFields) != 0 {
					t.Fatalf("DroppedFields = %v, want empty", res.DroppedFields)
				}
			})
		}
	}
}

func TestADR0127MountsToKRM(t *testing.T) {
	wrapDoc := func(kind string, mountsField lkal.Field) lkal.Record {
		ctr := rec(
			fld("order", lkal.Int(10)),
			fld("image", lkal.String("img:1")),
			mountsField,
		)
		ctrs := rec(fld("app", ctr))
		if kind == "unit" {
			return rec(
				fld("meta", rec(
					fld("group", lkal.String("work.nayutar")),
					fld("kind", lkal.String("unit")),
					fld("name", lkal.String("u1")),
				)),
				fld("spec", rec(
					fld("containers", ctrs),
					fld("restart", lkal.Enum("always")),
					fld("stopGraceMs", lkal.Int(30000)),
				)),
			)
		}
		return rec(
			fld("meta", rec(
				fld("group", lkal.String("work.nayutar")),
				fld("kind", lkal.String("workload")),
				fld("name", lkal.String("w1")),
			)),
			fld("spec", rec(
				fld("replicas", lkal.Int(1)),
				fld("template", rec(
					fld("containers", ctrs),
					fld("restart", lkal.Enum("always")),
					fld("stopGraceMs", lkal.Int(30000)),
				)),
			)),
		)
	}

	buildNMounts := func(n int) lkal.Record {
		fields := make([]lkal.Field, n)
		for i := range n {
			fields[i] = fld(fmt.Sprintf("m%02d", i), rec(
				fld("source", lkal.String(fmt.Sprintf("/srv/d%02d", i))),
				fld("destination", lkal.String(fmt.Sprintf("/data/d%02d", i))),
			))
		}
		return lkal.Record{Fields: fields}
	}

	buildNOptions := func(n int, dup bool) lkal.List {
		items := make(lkal.List, n)
		for i := range n {
			if dup && i == n-1 {
				items[i] = lkal.String("opt00")
			} else {
				items[i] = lkal.String(fmt.Sprintf("opt%02d", i))
			}
		}
		return items
	}

	schemaValidMounts := []struct {
		name   string
		mounts lkal.Record
	}{
		{
			name: "bind_default_type",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/srv/a")),
				fld("destination", lkal.String("/data")),
			))),
		},
		{
			name: "bind_ro",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/srv/a")),
				fld("destination", lkal.String("/data")),
				fld("type", lkal.String("bind")),
				fld("options", lkal.List{lkal.String("ro")}),
			))),
		},
		{
			name: "tmpfs_valid",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("tmpfs")),
				fld("destination", lkal.String("/cache")),
				fld("type", lkal.String("tmpfs")),
				fld("options", lkal.List{lkal.String("size=1048576"), lkal.String("mode=0755")}),
			))),
		},
		{
			name:   "max_32_mounts",
			mounts: buildNMounts(32),
		},
		{
			name: "max_16_options_and_4096_paths",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/"+strings.Repeat("a", 4095))),
				fld("destination", lkal.String("/"+strings.Repeat("b", 4095))),
				fld("options", buildNOptions(16, false)),
			))),
		},
		{
			name: "option_64_chars",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/srv/a")),
				fld("destination", lkal.String("/data")),
				fld("options", lkal.List{lkal.String(strings.Repeat("x", 64))}),
			))),
		},
	}

	schemaInvalidMounts := []struct {
		name   string
		mounts lkal.Record
	}{
		{
			name:   "empty_mounts",
			mounts: rec(),
		},
		{
			name:   "33_mounts",
			mounts: buildNMounts(33),
		},
		{
			name: "type_proc",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("proc")),
				fld("destination", lkal.String("/p")),
				fld("type", lkal.String("proc")),
			))),
		},
		{
			name: "type_overlay",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("overlay")),
				fld("destination", lkal.String("/o")),
				fld("type", lkal.String("overlay")),
			))),
		},
		{
			name: "duplicate_destination",
			mounts: rec(
				fld("m1", rec(fld("source", lkal.String("/srv/a")), fld("destination", lkal.String("/same")))),
				fld("m2", rec(fld("source", lkal.String("/srv/b")), fld("destination", lkal.String("/same")))),
			),
		},
		{
			name: "17_options",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/srv/a")),
				fld("destination", lkal.String("/data")),
				fld("options", buildNOptions(17, false)),
			))),
		},
		{
			name: "duplicate_options",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/srv/a")),
				fld("destination", lkal.String("/data")),
				fld("options", buildNOptions(3, true)),
			))),
		},
		{
			name: "option_65_chars",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/srv/a")),
				fld("destination", lkal.String("/data")),
				fld("options", lkal.List{lkal.String(strings.Repeat("x", 65))}),
			))),
		},
		{
			name: "source_4097_chars",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/"+strings.Repeat("a", 4096))),
				fld("destination", lkal.String("/data")),
			))),
		},
		{
			name: "destination_4097_chars",
			mounts: rec(fld("m1", rec(
				fld("source", lkal.String("/srv/a")),
				fld("destination", lkal.String("/"+strings.Repeat("b", 4096))),
			))),
		},
	}

	for _, kind := range []string{"unit", "workload"} {
		for _, tc := range schemaValidMounts {
			t.Run(kind+"/unsupported/"+tc.name, func(t *testing.T) {
				doc := wrapDoc(kind, fld("mounts", tc.mounts))
				_, err := ToKRM("alpha", doc)
				if !errors.Is(err, ErrSentinelUnsupportedFeature) {
					t.Fatalf("ToKRM(%s/%s) err = %v, want ErrUnsupportedFeature", kind, tc.name, err)
				}
			})
		}
		for _, tc := range schemaInvalidMounts {
			t.Run(kind+"/malformed/"+tc.name, func(t *testing.T) {
				doc := wrapDoc(kind, fld("mounts", tc.mounts))
				_, err := ToKRM("alpha", doc)
				if !errors.Is(err, ErrSentinelMalformed) {
					t.Fatalf("ToKRM(%s/%s) err = %v, want ErrMalformed", kind, tc.name, err)
				}
			})
		}
	}
}
