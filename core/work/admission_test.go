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
