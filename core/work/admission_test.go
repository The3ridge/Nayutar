package work_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func parseLKALRecord(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("test.lkal", []byte(src))
	if err != nil {
		t.Fatalf("parse LKAL: %v", err)
	}
	return f.Data()
}

type validationPathCarrier interface {
	ValidationPath() string
}

func TestAdmissionUnitSpecValid(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "no devices or placement",
			src: `@lkal "0.1"
containers {
  app {
    order = 10
    image = "busybox:latest"
  }
}
`,
		},
		{
			name: "timeSliced containers equal to maxClients",
			src: `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
  b {
    order = 20
    image = "busybox:latest"
  }
}
devices {
  gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 2
      containers = ["a", "b"]
    }
  }
}
`,
		},
		{
			name: "timeSliced containers fewer than maxClients",
			src: `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
}
devices {
  gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 4
      containers = ["a"]
    }
  }
}
`,
		},
		{
			name: "placement devices forNode matches placement node",
			src: `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
}
devices {
  gpu {
    class = "gpu-h100"
    container = "a"
  }
}
placement {
  node = "node-1"
  epoch = 1
  devices {
    gpu {
      forNode = "node-1"
      forRequest {
        class = "gpu-h100"
        container = "a"
      }
      ids = ["gpu-0"]
    }
  }
}
`,
		},
		{
			name: "orphan placement devices with matching forNode allowed at admission",
			src: `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
}
placement {
  node = "node-1"
  epoch = 1
  devices {
    old-gpu {
      forNode = "node-1"
      forRequest {
        class = "gpu-h100"
        container = "a"
      }
      ids = ["gpu-0"]
    }
  }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := parseLKALRecord(t, tc.src)
			if err := work.ValidateUnitSpec(spec); err != nil {
				t.Fatalf("ValidateUnitSpec unexpected error: %v", err)
			}
		})
	}
}

func TestAdmissionUnitSpecRejectsTimeSlicedExceedingMaxClients(t *testing.T) {
	spec := parseLKALRecord(t, `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
  b {
    order = 20
    image = "busybox:latest"
  }
  c {
    order = 30
    image = "busybox:latest"
  }
}
devices {
  gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 2
      containers = ["a", "b", "c"]
    }
  }
}
`)
	err := work.ValidateUnitSpec(spec)
	if !errors.Is(err, work.ErrInvalidDeviceSpec) {
		t.Fatalf("ValidateUnitSpec error = %v, want ErrInvalidDeviceSpec", err)
	}
	var pc validationPathCarrier
	if !errors.As(err, &pc) || pc.ValidationPath() != "spec/devices/gpu/timeSliced/containers" {
		t.Fatalf("validation path = %q, want spec/devices/gpu/timeSliced/containers", pathOf(err))
	}
}

func TestAdmissionUnitSpecRejectsForNodeMismatch(t *testing.T) {
	spec := parseLKALRecord(t, `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
}
devices {
  gpu {
    class = "gpu-h100"
    container = "a"
  }
}
placement {
  node = "node-1"
  epoch = 1
  devices {
    gpu {
      forNode = "node-2"
      forRequest {
        class = "gpu-h100"
        container = "a"
      }
      ids = ["gpu-0"]
    }
  }
}
`)
	err := work.ValidateUnitSpec(spec)
	if !errors.Is(err, work.ErrDeviceAllocationNodeMismatch) {
		t.Fatalf("ValidateUnitSpec error = %v, want ErrDeviceAllocationNodeMismatch", err)
	}
	if got := pathOf(err); got != "spec/placement/devices/gpu/forNode" {
		t.Fatalf("validation path = %q, want spec/placement/devices/gpu/forNode", got)
	}
}

func TestAdmissionUnitSpecDeterministicOrder(t *testing.T) {
	spec := parseLKALRecord(t, `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
  b {
    order = 20
    image = "busybox:latest"
  }
  c {
    order = 30
    image = "busybox:latest"
  }
}
devices {
  z-gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 2
      containers = ["a", "b", "c"]
    }
  }
  a-gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 2
      containers = ["a", "b", "c"]
    }
  }
}
`)
	err := work.ValidateUnitSpec(spec)
	if !errors.Is(err, work.ErrInvalidDeviceSpec) {
		t.Fatalf("ValidateUnitSpec error = %v, want ErrInvalidDeviceSpec", err)
	}
	if got := pathOf(err); got != "spec/devices/a-gpu/timeSliced/containers" {
		t.Fatalf("validation path = %q, want spec/devices/a-gpu/timeSliced/containers", got)
	}
}

func TestAdmissionWorkloadSpec(t *testing.T) {
	valid := parseLKALRecord(t, `@lkal "0.1"
replicas = 1
template {
  containers {
    a {
    order = 10
    image = "busybox:latest"
  }
    b {
    order = 20
    image = "busybox:latest"
  }
  }
  devices {
    gpu {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["a", "b"]
      }
    }
  }
}
`)
	if err := work.ValidateWorkloadSpec(valid); err != nil {
		t.Fatalf("ValidateWorkloadSpec(valid) unexpected error: %v", err)
	}

	invalid := parseLKALRecord(t, `@lkal "0.1"
replicas = 1
template {
  containers {
    a {
    order = 10
    image = "busybox:latest"
  }
    b {
    order = 20
    image = "busybox:latest"
  }
    c {
    order = 30
    image = "busybox:latest"
  }
  }
  devices {
    gpu {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["a", "b", "c"]
      }
    }
  }
}
`)
	err := work.ValidateWorkloadSpec(invalid)
	if !errors.Is(err, work.ErrInvalidDeviceSpec) {
		t.Fatalf("ValidateWorkloadSpec(invalid) error = %v, want ErrInvalidDeviceSpec", err)
	}
	if got := pathOf(err); got != "spec/template/devices/gpu/timeSliced/containers" {
		t.Fatalf("validation path = %q, want spec/template/devices/gpu/timeSliced/containers", got)
	}
	if !strings.Contains(err.Error(), "maxClients") {
		t.Fatalf("error detail %q missing maxClients context", err.Error())
	}
}

func TestAdmissionValidatorsBoundToKindSchemas(t *testing.T) {
	noop := func(lkal.Record) error { return nil }
	if _, err := work.UnitSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("UnitSchema missing bound SpecValidator")
	}
	if _, err := work.WorkloadSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("WorkloadSchema missing bound SpecValidator")
	}
	if _, err := work.SecretSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("SecretSchema missing bound SpecValidator")
	}
	if _, err := work.ConfigMapSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("ConfigMapSchema missing bound SpecValidator")
	}

	registered := make(resource.Schemas)
	work.RegisterSchemas(registered)
	for name, schemas := range map[string]resource.Schemas{
		"Schemas":         work.Schemas(),
		"RegisterSchemas": registered,
	} {
		t.Run(name, func(t *testing.T) {
			if schemas[work.QualifiedUnit] != work.UnitSchema() {
				t.Fatalf("%s unit schema does not match work.UnitSchema()", name)
			}
			if schemas[work.QualifiedWorkload] != work.WorkloadSchema() {
				t.Fatalf("%s workload schema does not match work.WorkloadSchema()", name)
			}
			ctx := context.Background()
			reg := tenant.NewRegistry(memstore.New())
			if err := reg.Register(ctx, "acme"); err != nil {
				t.Fatalf("register tenant: %v", err)
			}
			view, err := reg.View(ctx, "acme")
			if err != nil {
				t.Fatalf("tenant view: %v", err)
			}
			objs := resource.NewObjects(view, resource.Config{
				Now:        func() time.Time { return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) },
				Rand:       sim.RandReader(sim.NewDetRand(101)),
				Tenant:     "acme",
				Schemas:    schemas,
				Authorizer: allowAllAuthorizer{},
			})
			principal := identity.Principal{Type: "User", ID: "alice"}

			badUnit := parseLKALRecord(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-bad" }
spec {
  containers {
    a { order = 10, image = "img:1" }
    b { order = 20, image = "img:1" }
    c { order = 30, image = "img:1" }
  }
  devices {
    gpu {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["a", "b", "c"]
      }
    }
  }
}
`)
			_, err = objs.Create(ctx, principal, badUnit)
			var ee *envelope.Error
			if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || ee.Path != "spec/devices/gpu/timeSliced/containers" {
				t.Fatalf("bad unit Create err = %v, want ErrMalformed at spec/devices/gpu/timeSliced/containers", err)
			}

			badWorkload := parseLKALRecord(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "workload", name = "wl-bad" }
spec {
  replicas = 1
  template {
    containers {
      a { order = 10, image = "img:1" }
      b { order = 20, image = "img:1" }
      c { order = 30, image = "img:1" }
    }
    devices {
      gpu {
        class = "gpu-h100"
        timeSliced {
          maxClients = 2
          containers = ["a", "b", "c"]
        }
      }
    }
  }
}
`)
			_, err = objs.Create(ctx, principal, badWorkload)
			ee = nil
			if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || ee.Path != "spec/template/devices/gpu/timeSliced/containers" {
				t.Fatalf("bad workload Create err = %v, want ErrMalformed at spec/template/devices/gpu/timeSliced/containers", err)
			}
		})
	}
}

func pathOf(err error) string {
	var pc validationPathCarrier
	if errors.As(err, &pc) {
		return pc.ValidationPath()
	}
	return ""
}

func TestAdmissionDataSpecSecretAndConfigMap(t *testing.T) {
	for _, kind := range []struct {
		name     string
		validate func(lkal.Record) error
	}{
		{work.KindSecret, work.ValidateSecretSpec},
		{work.KindConfigMap, work.ValidateConfigMapSpec},
	} {
		t.Run(kind.name, func(t *testing.T) {
			validCases := []struct {
				name string
				spec lkal.Record
			}{
				{
					name: "empty spec",
					spec: lkal.Record{},
				},
				{
					name: "data and binaryData disjoint with empty b64",
					spec: mustEncodeDataSpec(t, kind.name,
						map[string]string{"text": "hello"},
						map[string]string{"raw": base64.StdEncoding.EncodeToString([]byte{0x00, 0xff, 0x01}), "empty": ""},
					),
				},
				{
					name: "combined 256 entries exact",
					spec: mustEncodeDataSpec(t, kind.name,
						makeKeyMap("d-", 128, "v"),
						makeKeyMap("b-", 128, base64.StdEncoding.EncodeToString([]byte("x"))),
					),
				},
				{
					name: "binaryData 1-byte key exact max 774114 raw bytes",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						"k": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xab}, 774114)),
					}),
				},
				{
					name: "binaryData 253-byte key exact max 773925 raw bytes",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						strings.Repeat("k", 253): base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xcd}, 773925)),
					}),
				},
				{
					name: "data 1-byte key exact 1008KiB canonical bytes",
					// {"$lkal":"0.1","data":{"k":""}} is 31 bytes; 1032192 - 31 = 1032161 bytes.
					spec: mustEncodeDataSpec(t, kind.name, map[string]string{
						"k": strings.Repeat("a", work.MaxDataSpecCanonicalBytes-31),
					}, nil),
				},
			}
			for _, tc := range validCases {
				t.Run("valid/"+tc.name, func(t *testing.T) {
					if err := kind.validate(tc.spec); err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
				})
			}

			invalidCases := []struct {
				name     string
				spec     lkal.Record
				wantPath string
			}{
				{
					name: "duplicate key across data and binaryData",
					spec: mustEncodeDataSpec(t, kind.name,
						map[string]string{"shared": "text"},
						map[string]string{"shared": base64.StdEncoding.EncodeToString([]byte("bin"))},
					),
					wantPath: "spec/binaryData/shared",
				},
				{
					name: "unpadded base64",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						"bad": "YWI",
					}),
					wantPath: "spec/binaryData/bad",
				},
				{
					name: "base64 with newline",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						"bad": "YWJj\n",
					}),
					wantPath: "spec/binaryData/bad",
				},
				{
					name: "base64 with whitespace",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						"bad": "YWJj ",
					}),
					wantPath: "spec/binaryData/bad",
				},
				{
					name: "base64 non-zero trailing unused bits",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						"bad": "AB==",
					}),
					wantPath: "spec/binaryData/bad",
				},
				{
					name: "base64 invalid character",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						"bad": "YWJ$",
					}),
					wantPath: "spec/binaryData/bad",
				},
				{
					name: "combined 257 entries exceeds 256",
					spec: mustEncodeDataSpec(t, kind.name,
						makeKeyMap("d-", 129, "v"),
						makeKeyMap("b-", 128, base64.StdEncoding.EncodeToString([]byte("x"))),
					),
					wantPath: "spec",
				},
				{
					name: "binaryData 1-byte key 774115 raw bytes exceeds 1008KiB",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						"k": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xab}, 774115)),
					}),
					wantPath: "spec",
				},
				{
					name: "binaryData 253-byte key 773926 raw bytes exceeds 1008KiB",
					spec: mustEncodeDataSpec(t, kind.name, nil, map[string]string{
						strings.Repeat("k", 253): base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xcd}, 773926)),
					}),
					wantPath: "spec",
				},
				{
					name: "data 1-byte key 1008KiB+1 canonical bytes exceeds cap",
					spec: mustEncodeDataSpec(t, kind.name, map[string]string{
						"k": strings.Repeat("a", work.MaxDataSpecCanonicalBytes-30),
					}, nil),
					wantPath: "spec",
				},
			}
			for _, tc := range invalidCases {
				t.Run("invalid/"+tc.name, func(t *testing.T) {
					err := kind.validate(tc.spec)
					if !errors.Is(err, work.ErrInvalidDataSpec) {
						t.Fatalf("error = %v, want ErrInvalidDataSpec", err)
					}
					if got := pathOf(err); got != tc.wantPath {
						t.Fatalf("validation path = %q, want %q", got, tc.wantPath)
					}
				})
			}
		})
	}
}

func TestAdmissionDataSpecAllWriteEntrancesAndCodecRoundTrip(t *testing.T) {
	ctx := context.Background()
	objs, _ := newTestObjects(t, "acme", twoControllerScopeResolver)

	// Codec round-trip with both data and binaryData.
	secIn := work.SecretSpec{
		Data:       map[string]string{"user": "admin"},
		BinaryData: map[string]string{"key.der": base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})},
	}
	secRec, err := work.EncodeSecretSpec(secIn)
	if err != nil {
		t.Fatalf("EncodeSecretSpec: %v", err)
	}
	createdSec, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "tls", secRec))
	if err != nil {
		t.Fatalf("Create valid secret: %v", err)
	}
	gotSec, err := work.DecodeSecretSpec(fieldRecord(t, createdSec, "spec"))
	if err != nil {
		t.Fatalf("DecodeSecretSpec: %v", err)
	}
	if gotSec.Data["user"] != "admin" || gotSec.BinaryData["key.der"] != secIn.BinaryData["key.der"] {
		t.Fatalf("DecodeSecretSpec = %+v, want %+v", gotSec, secIn)
	}

	cmIn := work.ConfigMapSpec{
		Data:       map[string]string{"mode": "prod"},
		BinaryData: map[string]string{"blob": base64.StdEncoding.EncodeToString([]byte{9, 8, 7})},
	}
	cmRec, err := work.EncodeConfigMapSpec(cmIn)
	if err != nil {
		t.Fatalf("EncodeConfigMapSpec: %v", err)
	}
	createdCM, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindConfigMap, "cfg", cmRec))
	if err != nil {
		t.Fatalf("Create valid configmap: %v", err)
	}
	gotCM, err := work.DecodeConfigMapSpec(fieldRecord(t, createdCM, "spec"))
	if err != nil {
		t.Fatalf("DecodeConfigMapSpec: %v", err)
	}
	if gotCM.Data["mode"] != "prod" || gotCM.BinaryData["blob"] != cmIn.BinaryData["blob"] {
		t.Fatalf("DecodeConfigMapSpec = %+v, want %+v", gotCM, cmIn)
	}

	// Enforce SpecValidator across all 5 write entrances: Create, Update, Patch, Apply, ApplyExact.
	key := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "grow"}
	halfVal := strings.Repeat("x", 600_000)
	initRec, err := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"part1": halfVal}})
	if err != nil {
		t.Fatalf("EncodeSecretSpec: %v", err)
	}
	createdGrow, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "grow", initRec))
	if err != nil {
		t.Fatalf("Create initial secret: %v", err)
	}

	// 1. Create rejected for duplicate key across data/binaryData.
	dupRec, _ := work.EncodeSecretSpec(work.SecretSpec{
		Data:       map[string]string{"k": "v"},
		BinaryData: map[string]string{"k": base64.StdEncoding.EncodeToString([]byte("v"))},
	})
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "dup", dupRec)); !isMalformedAt(err, "spec/binaryData/k") {
		t.Fatalf("Create dup err = %v, want ErrMalformed at spec/binaryData/k", err)
	}

	// 2. Update rejected for invalid base64.
	badB64, _ := work.EncodeSecretSpec(work.SecretSpec{BinaryData: map[string]string{"raw": "not-base64!"}})
	updateCand := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: fieldRecord(t, createdGrow, "meta")},
		{Key: "spec", Value: badB64},
	}}
	if _, err := objs.Update(ctx, actorAdmin, updateCand); !isMalformedAt(err, "spec/binaryData/raw") {
		t.Fatalf("Update bad b64 err = %v, want ErrMalformed at spec/binaryData/raw", err)
	}

	// 3. Patch rejected when incremental addition exceeds 1008 KiB cap.
	if _, err := objs.Patch(ctx, actorAdmin, key, []patch.Op{
		{Kind: patch.OpSet, Path: "spec/data/part2", Value: lkal.String(halfVal)},
	}); !isMalformedAt(err, "spec") {
		t.Fatalf("Patch over cap err = %v, want ErrMalformed at spec", err)
	}

	// 4. Apply rejected when incremental apply adds duplicate binaryData key.
	applyDupSpec, _ := work.EncodeSecretSpec(work.SecretSpec{
		BinaryData: map[string]string{"part1": base64.StdEncoding.EncodeToString([]byte("dup"))},
	})
	if _, err := objs.Apply(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "grow", applyDupSpec), resource.ApplyOptions{}); !isMalformedAt(err, "spec/binaryData/part1") {
		t.Fatalf("Apply dup err = %v, want ErrMalformed at spec/binaryData/part1", err)
	}

	// 5. ApplyExact rejected when combined spec exceeds 1008 KiB cap.
	overExact, _ := work.EncodeSecretSpec(work.SecretSpec{
		Data: map[string]string{"part1": halfVal, "part2": halfVal},
	})
	if _, err := objs.ApplyExact(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "grow", overExact), resource.ApplyOptions{}); !isMalformedAt(err, "spec") {
		t.Fatalf("ApplyExact over cap err = %v, want ErrMalformed at spec", err)
	}
}

func TestAdmissionUnitAndWorkloadProjections(t *testing.T) {
	ctx := context.Background()
	objs, _ := newTestObjects(t, "acme", twoControllerScopeResolver)

	secRec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"token": "s3cr3t"}})
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "db-secret", secRec)); err != nil {
		t.Fatalf("create secret: %v", err)
	}
	cmRec, _ := work.EncodeConfigMapSpec(work.ConfigMapSpec{Data: map[string]string{"app.conf": "ok"}})
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindConfigMap, "app-cm", cmRec)); err != nil {
		t.Fatalf("create configmap: %v", err)
	}

	// Valid unit with envRefs, projectedMounts (including dotfiles, nested destinations, non-prefix paths), and ports.
	optTrue := true
	uid := int64(1000)
	gid := int64(1000)
	hp8080 := int64(8080)
	unitSpecIn := work.UnitSpec{
		Containers: map[string]work.ContainerSpec{
			"app": {
				Order: 10,
				Image: "ghcr.io/example/app:1.0",
				Env:   map[string]string{"STATIC": "1"},
				EnvRefs: map[string]work.EnvRef{
					"DB_TOKEN": {Ref: "creds", Key: "token"},
					"OPT_KEY":  {Ref: "cfg", Key: "missing", Optional: &optTrue},
				},
				Mounts: map[string]work.Mount{
					"data": {Source: "/var/lib/app", Destination: "/var/data"},
				},
				ProjectedMounts: map[string]work.ProjectedMount{
					"parent": {
						Destination: "/etc/app",
						UID:         &uid,
						GID:         &gid,
						Items: map[string]work.ProjectedItem{
							"dot":    {Ref: "creds", Key: "token", Path: ".env", Mode: "0440"},
							"docker": {Ref: "creds", Key: "token", Path: ".dockerconfigjson"},
							"a":      {Ref: "cfg", Key: "app.conf", Path: "a"},
							"ab":     {Ref: "cfg", Key: "app.conf", Path: "ab"},
						},
					},
					"nested": {
						Destination: "/etc/app/sub",
						DefaultMode: "0444",
						Items: map[string]work.ProjectedItem{
							"cfg": {Ref: "cfg", Key: "app.conf", Path: "dir/app.conf", UID: &uid, GID: &gid},
						},
					},
				},
				Ports: map[string]work.ContainerPort{
					"metrics": {ContainerPort: 9090},
					"http":    {ContainerPort: 8080, HostPort: &hp8080},
				},
			},
		},
		Refs: map[string]lkal.Ref{
			"creds": {"secret", "db-secret"},
			"cfg":   {"configmap", "app-cm"},
		},
	}
	unitRec, err := work.EncodeUnitSpec(unitSpecIn)
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}
	createdUnit, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindUnit, "u-proj", unitRec))
	if err != nil {
		t.Fatalf("Create valid projected unit: %v", err)
	}
	gotUnit, err := work.DecodeUnitSpec(fieldRecord(t, createdUnit, "spec"))
	if err != nil {
		t.Fatalf("DecodeUnitSpec: %v", err)
	}
	app := gotUnit.Containers["app"]
	if app.EnvRefs["DB_TOKEN"].Optional == nil || *app.EnvRefs["DB_TOKEN"].Optional != false {
		t.Fatalf("DB_TOKEN optional default = %v, want false", app.EnvRefs["DB_TOKEN"].Optional)
	}
	if app.EnvRefs["OPT_KEY"].Optional == nil || !*app.EnvRefs["OPT_KEY"].Optional {
		t.Fatalf("OPT_KEY optional = %v, want true", app.EnvRefs["OPT_KEY"].Optional)
	}
	if app.ProjectedMounts["parent"].DefaultMode != "0400" {
		t.Fatalf("parent defaultMode = %q, want 0400", app.ProjectedMounts["parent"].DefaultMode)
	}
	if app.Ports["metrics"].Protocol != "tcp" || app.Ports["metrics"].HostIP != "" || app.Ports["metrics"].HostPort != nil {
		t.Fatalf("metrics port = %+v, want tcp without hostPort/hostIP", app.Ports["metrics"])
	}
	if app.Ports["http"].Protocol != "tcp" || app.Ports["http"].HostPort == nil || *app.Ports["http"].HostPort != 8080 || app.Ports["http"].HostIP != "" {
		t.Fatalf("http port = %+v, want tcp hostPort=8080 omitted hostIP", app.Ports["http"])
	}
	if _, err := work.ToNodeUnit("acme", "u-proj", fieldRecord(t, createdUnit, "spec")); err != nil {
		t.Fatalf("ToNodeUnit valid projected unit: %v", err)
	}

	// Valid workload with same template and refs.
	wlRec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 1,
		Template: unitSpecIn.UnitTemplate(),
		Refs:     unitSpecIn.Refs,
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec: %v", err)
	}
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, "wl-proj", wlRec)); err != nil {
		t.Fatalf("Create valid projected workload: %v", err)
	}

	// Schema key-ref violations on unit and workload.
	badEnvKeyRef := parseLKALRecord(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-bad-envref" }
spec {
  containers {
    app {
      order = 10
      image = "img:1"
      envRefs {
        TOKEN { ref = "missing", key = "token" }
      }
    }
  }
  refs {
    creds = &secret/db-secret
  }
}
`)
	if _, err := objs.Create(ctx, actorAdmin, badEnvKeyRef); err == nil {
		t.Fatal("expected key-ref failure for unknown envRefs ref on unit")
	}

	badProjKeyRefWL := parseLKALRecord(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "workload", name = "wl-bad-projref" }
spec {
  replicas = 1
  template {
    containers {
      app {
        order = 10
        image = "img:1"
        projectedMounts {
          m {
            destination = "/etc/app"
            items {
              f { ref = "missing", key = "token", path = "token" }
            }
          }
        }
      }
    }
  }
  refs {
    creds = &secret/db-secret
  }
}
`)
	if _, err := objs.Create(ctx, actorAdmin, badProjKeyRefWL); err == nil {
		t.Fatal("expected key-ref failure for unknown projectedMounts ref on workload")
	}

	// Schema rejects setuid/setgid/sticky mode bits.
	for _, badMode := range []string{"4400", "2400", "1400", "644", "0800"} {
		badModeDoc := parseLKALRecord(t, fmt.Sprintf(`@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-bad-mode" }
spec {
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "/etc/app"
          defaultMode = %q
          items {
            f { ref = "creds", key = "token", path = "token" }
          }
        }
      }
    }
  }
  refs {
    creds = &secret/db-secret
  }
}
`, badMode))
		if _, err := objs.Create(ctx, actorAdmin, badModeDoc); err == nil {
			t.Fatalf("expected schema rejection for mode %q", badMode)
		}
	}

	// Semantic projection validation failures on unit, workload, and ToNodeUnit.
	badCases := []struct {
		name     string
		body     string
		wantTail string
	}{
		{
			name: "env and envRefs overlap",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      env { TOKEN = "lit" }
      envRefs {
        TOKEN { ref = "creds", key = "token" }
      }
    }
  }
`,
			wantTail: "containers/app/envRefs/TOKEN",
		},
		{
			name: "projectedMount root destination",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "/"
          items {
            f { ref = "creds", key = "token", path = "token" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/destination",
		},
		{
			name: "projectedMount relative destination",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "etc/app"
          items {
            f { ref = "creds", key = "token", path = "token" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/destination",
		},
		{
			name: "projectedMount uncleaned destination",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "/etc/app/"
          items {
            f { ref = "creds", key = "token", path = "token" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/destination",
		},
		{
			name: "projectedMount duplicates mounts destination",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        d { source = "/host/data", destination = "/etc/app" }
      }
      projectedMounts {
        m {
          destination = "/etc/app"
          items {
            f { ref = "creds", key = "token", path = "token" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/destination",
		},
		{
			name: "item path dot segment",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "/etc/app"
          items {
            f { ref = "creds", key = "token", path = "a/./b" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/items/f/path",
		},
		{
			name: "item path dotdot segment",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "/etc/app"
          items {
            f { ref = "creds", key = "token", path = "a/../b" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/items/f/path",
		},
		{
			name: "item path reserved ..data prefix",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "/etc/app"
          items {
            f { ref = "creds", key = "token", path = "..data" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/items/f/path",
		},
		{
			name: "item path reserved ..rev-seq nested segment",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "/etc/app"
          items {
            f { ref = "creds", key = "token", path = "sub/..1-0" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/items/f/path",
		},
		{
			name: "item path directory prefix overlap",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      projectedMounts {
        m {
          destination = "/etc/app"
          items {
            a { ref = "creds", key = "token", path = "dir" }
            b { ref = "creds", key = "token", path = "dir/file" }
          }
        }
      }
    }
  }
`,
			wantTail: "containers/app/projectedMounts/m/items/b/path",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			unitSpec := parseLKALRecord(t, "@lkal \"0.1\"\n"+tc.body+"refs { creds = &secret/db-secret }\n")
			err := work.ValidateUnitSpec(unitSpec)
			if !errors.Is(err, work.ErrInvalidProjectionSpec) {
				t.Fatalf("ValidateUnitSpec error = %v, want ErrInvalidProjectionSpec", err)
			}
			if got := pathOf(err); got != "spec/"+tc.wantTail {
				t.Fatalf("unit path = %q, want %q", got, "spec/"+tc.wantTail)
			}
			if _, err := work.ToNodeUnit("acme", "u-bad", unitSpec); !errors.Is(err, work.ErrInvalidProjectionSpec) {
				t.Fatalf("ToNodeUnit error = %v, want ErrInvalidProjectionSpec", err)
			}

			wlSpec := parseLKALRecord(t, "@lkal \"0.1\"\nreplicas = 1\ntemplate {\n"+tc.body+"}\nrefs { creds = &secret/db-secret }\n")
			err = work.ValidateWorkloadSpec(wlSpec)
			if !errors.Is(err, work.ErrInvalidProjectionSpec) {
				t.Fatalf("ValidateWorkloadSpec error = %v, want ErrInvalidProjectionSpec", err)
			}
			if got := pathOf(err); got != "spec/template/"+tc.wantTail {
				t.Fatalf("workload path = %q, want %q", got, "spec/template/"+tc.wantTail)
			}
		})
	}
}

func TestAdmissionUnitAndWorkloadPorts(t *testing.T) {
	validCases := []struct {
		name string
		body string
	}{
		{
			name: "containerPort only without hostPort",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      ports {
        http { containerPort = 8080 }
        dns { containerPort = 53, protocol = .udp }
      }
    }
  }
`,
		},
		{
			name: "same hostPort different protocol and different address families",
			body: `
  containers {
    a {
      order = 10
      image = "img:1"
      ports {
        v4-tcp { containerPort = 8080, hostPort = 8080, hostIP = "0.0.0.0" }
        v6-tcp { containerPort = 8080, hostPort = 8080, hostIP = "::" }
        v4-udp { containerPort = 8080, protocol = .udp, hostPort = 8080 }
      }
    }
    b {
      order = 20
      image = "img:1"
      ports {
        v6-udp { containerPort = 8081, protocol = .udp, hostPort = 8080, hostIP = "fd00::1" }
      }
    }
  }
`,
		},
		{
			name: "same hostPort distinct non-wildcard IPv4 addresses",
			body: `
  containers {
    a {
      order = 10
      image = "img:1"
      ports {
        lo { containerPort = 8080, hostPort = 8080 }
        nic { containerPort = 8081, hostPort = 8080, hostIP = "192.0.2.1" }
      }
    }
  }
`,
		},
		{
			name: "exact 16 hostPorts across containers",
			body: buildHostPortsContainers(8, 8),
		},
		{
			name: "explicit IPv4 loopback 127.0.0.1",
			body: singleHostPortContainer(`"127.0.0.1"`),
		},
		{
			name: "IPv4 wildcard 0.0.0.0",
			body: singleHostPortContainer(`"0.0.0.0"`),
		},
		{
			name: "normal IPv4 unicast 192.0.2.10",
			body: singleHostPortContainer(`"192.0.2.10"`),
		},
	}

	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			unitSpec := parseLKALRecord(t, "@lkal \"0.1\"\n"+tc.body)
			if err := work.ValidateUnitSpec(unitSpec); err != nil {
				t.Fatalf("ValidateUnitSpec unexpected error: %v", err)
			}
			if _, err := work.ToNodeUnit("acme", "u-ok", unitSpec); err != nil {
				t.Fatalf("ToNodeUnit unexpected error: %v", err)
			}
			wlSpec := parseLKALRecord(t, "@lkal \"0.1\"\nreplicas = 1\ntemplate {\n"+tc.body+"}\n")
			if err := work.ValidateWorkloadSpec(wlSpec); err != nil {
				t.Fatalf("ValidateWorkloadSpec unexpected error: %v", err)
			}
		})
	}

	invalidCases := []struct {
		name     string
		body     string
		wantTail string
	}{
		{
			name: "hostIP without hostPort",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      ports {
        http { containerPort = 8080, hostIP = "127.0.0.1" }
      }
    }
  }
`,
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "17 hostPorts exceeds unit max 16",
			body:     buildHostPortsContainers(9, 8),
			wantTail: "containers/b/ports/p-7/hostPort",
		},
		{
			name:     "forbidden IPv6 loopback ::1",
			body:     singleHostPortContainer(`"::1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden non-127.0.0.1 IPv4 loopback 127.0.0.2",
			body:     singleHostPortContainer(`"127.0.0.2"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden non-wildcard 0.0.0.0/8 address 0.0.0.1",
			body:     singleHostPortContainer(`"0.0.0.1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden IPv4 broadcast 255.255.255.255",
			body:     singleHostPortContainer(`"255.255.255.255"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden IPv4-mapped IPv6",
			body:     singleHostPortContainer(`"::ffff:127.0.0.1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden IPv4 multicast",
			body:     singleHostPortContainer(`"224.0.0.1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden IPv6 multicast",
			body:     singleHostPortContainer(`"ff02::1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden IPv4 link-local",
			body:     singleHostPortContainer(`"169.254.1.1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden IPv6 link-local",
			body:     singleHostPortContainer(`"fe80::1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "forbidden IPv6 zone",
			body:     singleHostPortContainer(`"fe80::1%eth0"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "non-canonical IPv6 leading zeros",
			body:     singleHostPortContainer(`"2001:0db8::1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "non-canonical IPv6 uppercase",
			body:     singleHostPortContainer(`"2001:DB8::1"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name:     "not an IP",
			body:     singleHostPortContainer(`"localhost"`),
			wantTail: "containers/app/ports/http/hostIP",
		},
		{
			name: "duplicate omitted hostIP defaults to 127.0.0.1 across containers",
			body: `
  containers {
    a {
      order = 10
      image = "img:1"
      ports { http { containerPort = 8080, hostPort = 8080 } }
    }
    b {
      order = 20
      image = "img:1"
      ports { http { containerPort = 8081, hostPort = 8080 } }
    }
  }
`,
			wantTail: "containers/b/ports/http/hostPort",
		},
		{
			name: "omitted hostIP conflicts with explicit 127.0.0.1",
			body: `
  containers {
    a {
      order = 10
      image = "img:1"
      ports { http { containerPort = 8080, hostPort = 8080 } }
    }
    b {
      order = 20
      image = "img:1"
      ports { http { containerPort = 8081, hostPort = 8080, hostIP = "127.0.0.1" } }
    }
  }
`,
			wantTail: "containers/b/ports/http/hostPort",
		},
		{
			name: "IPv4 wildcard 0.0.0.0 overlaps omitted default 127.0.0.1",
			body: `
  containers {
    a {
      order = 10
      image = "img:1"
      ports { http { containerPort = 8080, hostPort = 8080, hostIP = "0.0.0.0" } }
    }
    b {
      order = 20
      image = "img:1"
      ports { http { containerPort = 8081, hostPort = 8080 } }
    }
  }
`,
			wantTail: "containers/b/ports/http/hostPort",
		},
		{
			name: "IPv6 wildcard :: overlaps explicit fd00::1",
			body: `
  containers {
    a {
      order = 10
      image = "img:1"
      ports { http { containerPort = 8080, hostPort = 8080, hostIP = "fd00::1" } }
    }
    b {
      order = 20
      image = "img:1"
      ports { http { containerPort = 8081, hostPort = 8080, hostIP = "::" } }
    }
  }
`,
			wantTail: "containers/b/ports/http/hostPort",
		},
	}

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			unitSpec := parseLKALRecord(t, "@lkal \"0.1\"\n"+tc.body)
			err := work.ValidateUnitSpec(unitSpec)
			if !errors.Is(err, work.ErrInvalidPortSpec) {
				t.Fatalf("ValidateUnitSpec error = %v, want ErrInvalidPortSpec", err)
			}
			if got := pathOf(err); got != "spec/"+tc.wantTail {
				t.Fatalf("unit path = %q, want %q", got, "spec/"+tc.wantTail)
			}
			if _, err := work.ToNodeUnit("acme", "u-bad-port", unitSpec); !errors.Is(err, work.ErrInvalidPortSpec) {
				t.Fatalf("ToNodeUnit error = %v, want ErrInvalidPortSpec", err)
			}
			wlSpec := parseLKALRecord(t, "@lkal \"0.1\"\nreplicas = 1\ntemplate {\n"+tc.body+"}\n")
			err = work.ValidateWorkloadSpec(wlSpec)
			if !errors.Is(err, work.ErrInvalidPortSpec) {
				t.Fatalf("ValidateWorkloadSpec error = %v, want ErrInvalidPortSpec", err)
			}
			if got := pathOf(err); got != "spec/template/"+tc.wantTail {
				t.Fatalf("workload path = %q, want %q", got, "spec/template/"+tc.wantTail)
			}
		})
	}
}

func mustEncodeDataSpec(t *testing.T, kind string, data, binaryData map[string]string) lkal.Record {
	t.Helper()
	var (
		rec lkal.Record
		err error
	)
	if kind == work.KindSecret {
		rec, err = work.EncodeSecretSpec(work.SecretSpec{Data: data, BinaryData: binaryData})
	} else {
		rec, err = work.EncodeConfigMapSpec(work.ConfigMapSpec{Data: data, BinaryData: binaryData})
	}
	if err != nil {
		t.Fatalf("encode %s spec: %v", kind, err)
	}
	return rec
}

func makeKeyMap(prefix string, n int, val string) map[string]string {
	out := make(map[string]string, n)
	for i := range n {
		out[fmt.Sprintf("%s%03d", prefix, i)] = val
	}
	return out
}

func isMalformedAt(err error, wantPath string) bool {
	var ee *envelope.Error
	return errors.As(err, &ee) && ee.Kind == envelope.ErrMalformed && ee.Path == wantPath
}

func singleHostPortContainer(hostIPQuoted string) string {
	return fmt.Sprintf(`
  containers {
    app {
      order = 10
      image = "img:1"
      ports {
        http { containerPort = 8080, hostPort = 8080, hostIP = %s }
      }
    }
  }
`, hostIPQuoted)
}

func buildHostPortsContainers(nA, nB int) string {
	var sb strings.Builder
	sb.WriteString("  containers {\n")
	writeCtr := func(name string, order, startPort, count int) {
		fmt.Fprintf(&sb, "    %s {\n      order = %d\n      image = \"img:1\"\n      ports {\n", name, order)
		for i := range count {
			fmt.Fprintf(&sb, "        p-%d { containerPort = %d, hostPort = %d }\n", i, startPort+i, startPort+i)
		}
		sb.WriteString("      }\n    }\n")
	}
	writeCtr("a", 10, 8000, nA)
	writeCtr("b", 20, 9000, nB)
	sb.WriteString("  }\n")
	return sb.String()
}

func TestValidateUnitAndWorkloadMounts(t *testing.T) {
	ctx := context.Background()
	objs, _ := newTestObjects(t, "acme", twoControllerScopeResolver)

	secRec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"token": "s3cr3t"}})
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "mount-sec", secRec)); err != nil {
		t.Fatalf("create secret: %v", err)
	}

	validCases := []struct {
		name    string
		body    string
		hasRefs bool
	}{
		{
			name: "bind default type and sibling destinations",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "/srv/tenant-a/data", destination = "/data", options = ["ro", "noexec", "nosuid", "nodev"] }
        b { source = "/var/lib/containerd2", destination = "/data2", type = "bind", options = ["rw", "exec"] }
      }
    }
  }
`,
		},
		{
			name: "tmpfs valid options and exact 64 GiB sum",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "tmpfs", destination = "/cache/a", type = "tmpfs", options = ["ro", "noexec", "nosuid", "nodev", "size=34359738368", "mode=0700"] }
        b { source = "tmpfs", destination = "/cache/b", type = "tmpfs", options = ["rw", "exec", "size=34359738368", "mode=0755"] }
      }
    }
  }
`,
		},
		{
			name: "tmpfs min 1 MiB and omitted options",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "tmpfs", destination = "/tmp/a", type = "tmpfs", options = ["size=1048576"] }
        b { source = "tmpfs", destination = "/tmp/b", type = "tmpfs" }
      }
    }
  }
`,
		},
		{
			name:    "nested projectedMounts allowed alongside disjoint mount and sibling prefix",
			hasRefs: true,
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "/srv/data", destination = "/etc/app2" }
      }
      projectedMounts {
        parent {
          destination = "/etc/app"
          items {
            f { ref = "creds", key = "token", path = "token" }
          }
        }
        nested {
          destination = "/etc/app/sub"
          items {
            f { ref = "creds", key = "token", path = "sub" }
          }
        }
      }
    }
  }
`,
		},
	}

	for i, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			refsBlock := ""
			if tc.hasRefs {
				refsBlock = "refs { creds = &secret/mount-sec }\n"
			}
			unitSpec := parseLKALRecord(t, "@lkal \"0.1\"\n"+tc.body+refsBlock)
			if err := work.ValidateUnitSpec(unitSpec); err != nil {
				t.Fatalf("ValidateUnitSpec unexpected error: %v", err)
			}
			if _, err := work.ToNodeUnit("acme", fmt.Sprintf("u-valid-%d", i), unitSpec); err != nil {
				t.Fatalf("ToNodeUnit unexpected error: %v", err)
			}
			if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindUnit, fmt.Sprintf("u-valid-%d", i), unitSpec)); err != nil {
				t.Fatalf("Objects.Create(unit) unexpected error: %v", err)
			}

			wlSpec := parseLKALRecord(t, "@lkal \"0.1\"\nreplicas = 1\ntemplate {\n"+tc.body+"}\n"+refsBlock)
			if err := work.ValidateWorkloadSpec(wlSpec); err != nil {
				t.Fatalf("ValidateWorkloadSpec unexpected error: %v", err)
			}
			if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, fmt.Sprintf("wl-valid-%d", i), wlSpec)); err != nil {
				t.Fatalf("Objects.Create(workload) unexpected error: %v", err)
			}
		})
	}

	singleMount := func(mountFields string) string {
		return fmt.Sprintf(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { %s }
      }
    }
  }
`, mountFields)
	}

	type invalidCase struct {
		name     string
		body     string
		hasRefs  bool
		rawOnly  bool // bypasses schema (e.g., forbidden type or future volumeMounts/initContainers)
		wantErr  error
		wantTail string
	}

	invalidCases := []invalidCase{
		// Forbidden destinations.
		{name: "dest root", body: singleMount(`source = "/srv/a", destination = "/"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest relative", body: singleMount(`source = "/srv/a", destination = "data"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest trailing slash", body: singleMount(`source = "/srv/a", destination = "/data/"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest dotdot", body: singleMount(`source = "/srv/a", destination = "/data/../other"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest /proc", body: singleMount(`source = "/srv/a", destination = "/proc"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest /proc/foo", body: singleMount(`source = "/srv/a", destination = "/proc/foo"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest /sys", body: singleMount(`source = "/srv/a", destination = "/sys"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest /sys/fs", body: singleMount(`source = "/srv/a", destination = "/sys/fs"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest /dev", body: singleMount(`source = "/srv/a", destination = "/dev"`), wantTail: "containers/app/mounts/m/destination"},
		{name: "dest /dev/shm", body: singleMount(`source = "/srv/a", destination = "/dev/shm"`), wantTail: "containers/app/mounts/m/destination"},
		// Destination prefix overlap among mounts.
		{
			name: "mounts parent-child overlap",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "/srv/a", destination = "/data" }
        b { source = "/srv/b", destination = "/data/sub" }
      }
    }
  }
`,
			wantTail: "containers/app/mounts/b/destination",
		},
		{
			name: "mounts child-parent overlap",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "/srv/a", destination = "/data/sub" }
        b { source = "/srv/b", destination = "/data" }
      }
    }
  }
`,
			wantTail: "containers/app/mounts/b/destination",
		},
		// Destination overlap between mounts and projectedMounts.
		{
			name:    "mounts exact match projectedMounts",
			hasRefs: true,
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/a", destination = "/etc/app" }
      }
      projectedMounts {
        p {
          destination = "/etc/app"
          items { f { ref = "creds", key = "token", path = "token" } }
        }
      }
    }
  }
`,
			wantErr:  work.ErrInvalidProjectionSpec,
			wantTail: "containers/app/projectedMounts/p/destination",
		},
		{
			name:    "mounts parent of projectedMounts",
			hasRefs: true,
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/a", destination = "/etc/app" }
      }
      projectedMounts {
        p {
          destination = "/etc/app/sub"
          items { f { ref = "creds", key = "token", path = "token" } }
        }
      }
    }
  }
`,
			wantTail: "containers/app/mounts/m/destination",
		},
		{
			name:    "mounts child of projectedMounts",
			hasRefs: true,
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/a", destination = "/etc/app/sub" }
      }
      projectedMounts {
        p {
          destination = "/etc/app"
          items { f { ref = "creds", key = "token", path = "token" } }
        }
      }
    }
  }
`,
			wantTail: "containers/app/mounts/m/destination",
		},
		// Destination overlap between mounts and future volumeMounts.
		{
			name:    "mounts exact match volumeMounts",
			rawOnly: true,
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/a", destination = "/vol" }
      }
      volumeMounts {
        v { destination = "/vol" }
      }
    }
  }
`,
			wantTail: "containers/app/mounts/m/destination",
		},
		{
			name:    "mounts parent of volumeMounts",
			rawOnly: true,
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/a", destination = "/vol" }
      }
      volumeMounts {
        v { destination = "/vol/sub" }
      }
    }
  }
`,
			wantTail: "containers/app/mounts/m/destination",
		},
		{
			name:    "mounts child of volumeMounts",
			rawOnly: true,
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/a", destination = "/vol/sub" }
      }
      volumeMounts {
        v { destination = "/vol" }
      }
    }
  }
`,
			wantTail: "containers/app/mounts/m/destination",
		},
		// Forbidden mount types (direct SpecValidator defense-in-depth).
		{name: "type proc", rawOnly: true, body: singleMount(`source = "proc", destination = "/m", type = "proc"`), wantTail: "containers/app/mounts/m/type"},
		{name: "type sysfs", rawOnly: true, body: singleMount(`source = "sysfs", destination = "/m", type = "sysfs"`), wantTail: "containers/app/mounts/m/type"},
		{name: "type overlay", rawOnly: true, body: singleMount(`source = "overlay", destination = "/m", type = "overlay"`), wantTail: "containers/app/mounts/m/type"},
		{name: "type none", rawOnly: true, body: singleMount(`source = "/srv/a", destination = "/m", type = "none"`), wantTail: "containers/app/mounts/m/type"},
		// Bind source: malformed and forbidden host paths.
		{name: "bind source root", body: singleMount(`source = "/", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source relative", body: singleMount(`source = "rel/path", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source dotdot", body: singleMount(`source = "/srv/../data", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source trailing slash", body: singleMount(`source = "/srv/a/", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /etc", body: singleMount(`source = "/etc", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /etc/passwd", body: singleMount(`source = "/etc/passwd", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /run/containerd/containerd.sock", body: singleMount(`source = "/run/containerd/containerd.sock", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /var/run", body: singleMount(`source = "/var/run/sock", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /proc", body: singleMount(`source = "/proc/1", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /sys", body: singleMount(`source = "/sys/fs", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /dev", body: singleMount(`source = "/dev/sda", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /boot", body: singleMount(`source = "/boot", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /root", body: singleMount(`source = "/root", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /usr", body: singleMount(`source = "/usr/bin", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /bin", body: singleMount(`source = "/bin", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /sbin", body: singleMount(`source = "/sbin", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /lib", body: singleMount(`source = "/lib", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /lib64", body: singleMount(`source = "/lib64", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /var/lib/containerd", body: singleMount(`source = "/var/lib/containerd/io", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /var/lib/nayutar", body: singleMount(`source = "/var/lib/nayutar/state", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /var/lib/etcd", body: singleMount(`source = "/var/lib/etcd/member", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /var ancestor", body: singleMount(`source = "/var", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		{name: "bind source /var/lib ancestor", body: singleMount(`source = "/var/lib", destination = "/data"`), wantTail: "containers/app/mounts/m/source"},
		// Bind mutex & disallowed options.
		{name: "bind ro+rw", body: singleMount(`source = "/srv/a", destination = "/data", options = ["ro", "rw"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "bind noexec+exec", body: singleMount(`source = "/srv/a", destination = "/data", options = ["noexec", "exec"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "bind size option", body: singleMount(`source = "/srv/a", destination = "/data", options = ["size=1048576"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "bind mode option", body: singleMount(`source = "/srv/a", destination = "/data", options = ["mode=0755"]`), wantTail: "containers/app/mounts/m/options"},
		// Tmpfs source, options, syntax, and sum.
		{name: "tmpfs non-tmpfs source", body: singleMount(`source = "/srv/a", destination = "/cache", type = "tmpfs"`), wantTail: "containers/app/mounts/m/source"},
		{name: "tmpfs ro+rw", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["ro", "rw"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs noexec+exec", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["noexec", "exec"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs size leading zero", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=01048576"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs size plus sign", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=+1048576"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs size suffix", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=64m"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs size below 1MiB", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=1048575"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs size above 64GiB", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=68719476737"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs duplicate size", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=1048576", "size=2097152"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs mode setuid", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["mode=04755"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs mode setgid", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["mode=02755"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs mode sticky", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["mode=01777"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs mode 3 digits", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["mode=755"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs mode non-octal", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["mode=0758"]`), wantTail: "containers/app/mounts/m/options"},
		{name: "tmpfs duplicate mode", body: singleMount(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["mode=0755", "mode=0700"]`), wantTail: "containers/app/mounts/m/options"},
		{
			name: "tmpfs per-container sum exceeds 64GiB explicit",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "tmpfs", destination = "/c1", type = "tmpfs", options = ["size=34359738368"] }
        b { source = "tmpfs", destination = "/c2", type = "tmpfs", options = ["size=34359738369"] }
      }
    }
  }
`,
			wantTail: "containers/app/mounts",
		},
		{
			name: "tmpfs per-container sum exceeds 64GiB with omitted size",
			body: `
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "tmpfs", destination = "/c1", type = "tmpfs", options = ["size=68719476736"] }
        b { source = "tmpfs", destination = "/c2", type = "tmpfs" }
      }
    }
  }
`,
			wantTail: "containers/app/mounts",
		},
		{
			name:    "initContainers forbidden source",
			rawOnly: true,
			body: `
  containers {
    app { order = 10, image = "img:1" }
  }
  initContainers {
    init {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/etc/passwd", destination = "/cfg" }
      }
    }
  }
`,
			wantTail: "initContainers/init/mounts/m/source",
		},
	}

	forbiddenOpts := []string{
		"suid", "dev", "rbind", "bind", "shared", "rshared",
		"slave", "rslave", "unbindable", "runbindable",
		"private", "rprivate", "remount", "move", "unknown-opt",
	}
	for _, opt := range forbiddenOpts {
		invalidCases = append(invalidCases,
			invalidCase{
				name:     "bind forbidden opt " + opt,
				body:     singleMount(fmt.Sprintf(`source = "/srv/a", destination = "/data", options = [%q]`, opt)),
				wantTail: "containers/app/mounts/m/options",
			},
			invalidCase{
				name:     "tmpfs forbidden opt " + opt,
				body:     singleMount(fmt.Sprintf(`source = "tmpfs", destination = "/cache", type = "tmpfs", options = [%q]`, opt)),
				wantTail: "containers/app/mounts/m/options",
			},
		)
	}

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			wantErr := tc.wantErr
			if wantErr == nil {
				wantErr = work.ErrInvalidMountSpec
			}
			refsBlock := ""
			if tc.hasRefs {
				refsBlock = "refs { creds = &secret/mount-sec }\n"
			}
			unitSpec := parseLKALRecord(t, "@lkal \"0.1\"\n"+tc.body+refsBlock)
			err := work.ValidateUnitSpec(unitSpec)
			if !errors.Is(err, wantErr) {
				t.Fatalf("ValidateUnitSpec error = %v, want %v", err, wantErr)
			}
			if got := pathOf(err); got != "spec/"+tc.wantTail {
				t.Fatalf("unit path = %q, want %q", got, "spec/"+tc.wantTail)
			}
			if !tc.rawOnly {
				if _, err := work.ToNodeUnit("acme", "u-bad-mount", unitSpec); !errors.Is(err, wantErr) {
					t.Fatalf("ToNodeUnit error = %v, want %v", err, wantErr)
				}
			}

			wlSpec := parseLKALRecord(t, "@lkal \"0.1\"\nreplicas = 1\ntemplate {\n"+tc.body+"}\n"+refsBlock)
			err = work.ValidateWorkloadSpec(wlSpec)
			if !errors.Is(err, wantErr) {
				t.Fatalf("ValidateWorkloadSpec error = %v, want %v", err, wantErr)
			}
			if got := pathOf(err); got != "spec/template/"+tc.wantTail {
				t.Fatalf("workload path = %q, want %q", got, "spec/template/"+tc.wantTail)
			}
		})
	}

	// Direct NUL byte checks (NUL cannot be written as raw byte in LKAL source).
	t.Run("invalid/nul_bytes", func(t *testing.T) {
		mkMountSpec := func(src, dest string) lkal.Record {
			return lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "order", Value: lkal.Int(10)},
						{Key: "image", Value: lkal.String("img:1")},
						{Key: "mounts", Value: lkal.Record{Fields: []lkal.Field{
							{Key: "m", Value: lkal.Record{Fields: []lkal.Field{
								{Key: "source", Value: lkal.String(src)},
								{Key: "destination", Value: lkal.String(dest)},
							}}},
						}}},
					}}},
				}}},
			}}
		}
		if err := work.ValidateUnitSpec(mkMountSpec("/srv/a\x00b", "/data")); !errors.Is(err, work.ErrInvalidMountSpec) || pathOf(err) != "spec/containers/app/mounts/m/source" {
			t.Fatalf("NUL source err = %v (path=%q), want ErrInvalidMountSpec at source", err, pathOf(err))
		}
		if err := work.ValidateUnitSpec(mkMountSpec("/srv/a", "/data\x00b")); !errors.Is(err, work.ErrInvalidMountSpec) || pathOf(err) != "spec/containers/app/mounts/m/destination" {
			t.Fatalf("NUL dest err = %v (path=%q), want ErrInvalidMountSpec at destination", err, pathOf(err))
		}
	})

	// Enforce mount admission across all 6 Objects spec write entrances
	// (Create, Update, Patch, Apply, ApplyExact, Prune) for both unit and workload.
	for _, kind := range []string{work.KindUnit, work.KindWorkload} {
		t.Run("entrances/"+kind, func(t *testing.T) {
			prefix := "spec/containers/app"
			wrapSpec := func(containersBody, refsBody string) lkal.Record {
				if kind == work.KindUnit {
					return parseLKALRecord(t, "@lkal \"0.1\"\n"+containersBody+refsBody)
				}
				return parseLKALRecord(t, "@lkal \"0.1\"\nreplicas = 1\ntemplate {\n"+containersBody+"}\n"+refsBody)
			}
			if kind == work.KindWorkload {
				prefix = "spec/template/containers/app"
			}

			objName := "mnt-" + kind
			objKey := keyspace.Object{Group: work.GroupWork, Kind: kind, Name: objName}

			// 1. Create rejected for forbidden host bind source.
			badCreateSpec := wrapSpec(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts { m { source = "/etc/passwd", destination = "/cfg" } }
    }
  }
`, "")
			if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, kind, objName+"-bad", badCreateSpec)); !isMalformedAt(err, prefix+"/mounts/m/source") {
				t.Fatalf("Create forbidden source err = %v, want ErrMalformed at %s/mounts/m/source", err, prefix)
			}

			// Create valid baseline with one tmpfs mount and one bind mount.
			baseSpec := wrapSpec(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "/srv/data", destination = "/data" }
        t { source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=1048576"] }
      }
    }
  }
`, "refs { creds = &secret/mount-sec }\n")
			created, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, kind, objName, baseSpec))
			if err != nil {
				t.Fatalf("Create baseline %s: %v", kind, err)
			}

			// 2. Update rejected for propagation option rshared.
			badUpdateSpec := wrapSpec(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "/srv/data", destination = "/data", options = ["rshared"] }
      }
    }
  }
`, "")
			updateDoc := lkal.Record{Fields: []lkal.Field{
				{Key: "meta", Value: fieldRecord(t, created, "meta")},
				{Key: "spec", Value: badUpdateSpec},
			}}
			if _, err := objs.Update(ctx, actorAdmin, updateDoc); !isMalformedAt(err, prefix+"/mounts/a/options") {
				t.Fatalf("Update rshared err = %v, want ErrMalformed at %s/mounts/a/options", err, prefix)
			}

			// 3. Patch rejected when adding a mount whose destination overlaps an existing mount.
			if _, err := objs.Patch(ctx, actorAdmin, objKey, []patch.Op{
				{Kind: patch.OpSet, Path: prefix + "/mounts/b", Value: parseLKALRecord(t, "@lkal \"0.1\"\nsource = \"/srv/sub\"\ndestination = \"/data/sub\"\n")},
			}); !isMalformedAt(err, prefix+"/mounts/b/destination") {
				t.Fatalf("Patch overlapping dest err = %v, want ErrMalformed at %s/mounts/b/destination", err, prefix)
			}

			// 4. Apply rejected for tmpfs setuid mode=04755.
			badApplySpec := wrapSpec(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        t { source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["mode=04755"] }
      }
    }
  }
`, "")
			if _, err := objs.Apply(ctx, actorAdmin, workEnvelope(work.GroupWork, kind, objName, badApplySpec), resource.ApplyOptions{}); !isMalformedAt(err, prefix+"/mounts/t/options") {
				t.Fatalf("Apply bad mode err = %v, want ErrMalformed at %s/mounts/t/options", err, prefix)
			}

			// 5. ApplyExact rejected when mount destination is child of projectedMounts destination.
			badExactSpec := wrapSpec(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "/srv/data", destination = "/etc/app/sub" }
      }
      projectedMounts {
        p {
          destination = "/etc/app"
          items { f { ref = "creds", key = "token", path = "token" } }
        }
      }
    }
  }
`, "refs { creds = &secret/mount-sec }\n")
			if _, err := objs.ApplyExact(ctx, actorAdmin, workEnvelope(work.GroupWork, kind, objName, badExactSpec), resource.ApplyOptions{}); !isMalformedAt(err, prefix+"/mounts/a/destination") {
				t.Fatalf("ApplyExact projected overlap err = %v, want ErrMalformed at %s/mounts/a/destination", err, prefix)
			}

			// 6. Prune rejected when removing type="tmpfs" reverts mount to bind with source="tmpfs".
			pruneSpec := wrapSpec(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        a { source = "/srv/data", destination = "/data" }
        t { source = "tmpfs", destination = "/cache" }
      }
    }
  }
`, "refs { creds = &secret/mount-sec }\n")
			if _, err := objs.Prune(ctx, actorAdmin, workEnvelope(work.GroupWork, kind, objName, pruneSpec), resource.ApplyOptions{}); !isMalformedAt(err, prefix+"/mounts/t/source") {
				t.Fatalf("Prune tmpfs type err = %v, want ErrMalformed at %s/mounts/t/source", err, prefix)
			}
		})
	}

	t.Run("overlong_projected_and_volume_mount_destinations", func(t *testing.T) {
		overlongDest := "/data/" + strings.Repeat("a", node.MaxMountPathLen-len("/data/")+1)
		maxDest := "/data/" + strings.Repeat("a", node.MaxMountPathLen-len("/data/"))

		projOverlongBody := fmt.Sprintf(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/data", destination = "/data", options = ["rw"] }
      }
      projectedMounts {
        p {
          destination = %q
          items { f { ref = "creds", key = "token", path = "token" } }
        }
      }
    }
  }
`, overlongDest)
		unitOverlong := parseLKALRecord(t, "@lkal \"0.1\"\n"+projOverlongBody+"refs { creds = &secret/mount-sec }\n")
		if err := work.ValidateUnitSpec(unitOverlong); !errors.Is(err, work.ErrInvalidProjectionSpec) || pathOf(err) != "spec/containers/app/projectedMounts/p/destination" {
			t.Fatalf("ValidateUnitSpec overlong projectedMount err = %v (path=%q), want ErrInvalidProjectionSpec at projectedMounts/p/destination", err, pathOf(err))
		}
		if _, err := work.ToNodeUnit("acme", "u-overlong-proj", unitOverlong); err == nil || !strings.Contains(err.Error(), "L504") {
			t.Fatalf("ToNodeUnit overlong projectedMount err = %v, want schema L504 rejection", err)
		}
		if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindUnit, "u-overlong-proj", unitOverlong)); !isMalformedAt(err, "spec/containers/app/projectedMounts/p/destination") {
			t.Fatalf("Objects.Create(unit) overlong projectedMount err = %v, want ErrMalformed at projectedMounts/p/destination", err)
		}

		wlOverlong := parseLKALRecord(t, "@lkal \"0.1\"\nreplicas = 1\ntemplate {\n"+projOverlongBody+"}\nrefs { creds = &secret/mount-sec }\n")
		if err := work.ValidateWorkloadSpec(wlOverlong); !errors.Is(err, work.ErrInvalidProjectionSpec) || pathOf(err) != "spec/template/containers/app/projectedMounts/p/destination" {
			t.Fatalf("ValidateWorkloadSpec overlong projectedMount err = %v (path=%q), want ErrInvalidProjectionSpec at template projectedMounts/p/destination", err, pathOf(err))
		}
		if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, "wl-overlong-proj", wlOverlong)); !isMalformedAt(err, "spec/template/containers/app/projectedMounts/p/destination") {
			t.Fatalf("Objects.Create(workload) overlong projectedMount err = %v, want ErrMalformed at template projectedMounts/p/destination", err)
		}

		projMaxOverlapBody := fmt.Sprintf(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/data", destination = "/data", options = ["rw"] }
      }
      projectedMounts {
        p {
          destination = %q
          items { f { ref = "creds", key = "token", path = "token" } }
        }
      }
    }
  }
`, maxDest)
		unitMaxOverlap := parseLKALRecord(t, "@lkal \"0.1\"\n"+projMaxOverlapBody+"refs { creds = &secret/mount-sec }\n")
		if err := work.ValidateUnitSpec(unitMaxOverlap); !errors.Is(err, work.ErrInvalidMountSpec) || pathOf(err) != "spec/containers/app/mounts/m/destination" {
			t.Fatalf("ValidateUnitSpec max-len overlapping projectedMount err = %v (path=%q), want ErrInvalidMountSpec at mounts/m/destination", err, pathOf(err))
		}

		projMaxDisjointBody := fmt.Sprintf(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/data", destination = "/other" }
      }
      projectedMounts {
        p {
          destination = %q
          items { f { ref = "creds", key = "token", path = "token" } }
        }
      }
    }
  }
`, maxDest)
		unitMaxDisjoint := parseLKALRecord(t, "@lkal \"0.1\"\n"+projMaxDisjointBody+"refs { creds = &secret/mount-sec }\n")
		if err := work.ValidateUnitSpec(unitMaxDisjoint); err != nil {
			t.Fatalf("ValidateUnitSpec max-len disjoint projectedMount unexpected error: %v", err)
		}
		if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindUnit, "u-max-proj-ok", unitMaxDisjoint)); err != nil {
			t.Fatalf("Objects.Create(unit) max-len disjoint projectedMount unexpected error: %v", err)
		}

		volOverlongBody := fmt.Sprintf(`
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        m { source = "/srv/data", destination = "/data", options = ["rw"] }
      }
      volumeMounts {
        v { destination = %q }
      }
    }
  }
`, overlongDest)
		unitVolOverlong := parseLKALRecord(t, "@lkal \"0.1\"\n"+volOverlongBody)
		if err := work.ValidateUnitSpec(unitVolOverlong); !errors.Is(err, work.ErrInvalidMountSpec) || pathOf(err) != "spec/containers/app/volumeMounts/v/destination" {
			t.Fatalf("ValidateUnitSpec overlong volumeMount err = %v (path=%q), want ErrInvalidMountSpec at volumeMounts/v/destination", err, pathOf(err))
		}
		wlVolOverlong := parseLKALRecord(t, "@lkal \"0.1\"\nreplicas = 1\ntemplate {\n"+volOverlongBody+"}\n")
		if err := work.ValidateWorkloadSpec(wlVolOverlong); !errors.Is(err, work.ErrInvalidMountSpec) || pathOf(err) != "spec/template/containers/app/volumeMounts/v/destination" {
			t.Fatalf("ValidateWorkloadSpec overlong volumeMount err = %v (path=%q), want ErrInvalidMountSpec at template volumeMounts/v/destination", err, pathOf(err))
		}
	})
}
