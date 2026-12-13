package wire_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestWireApplyExactHTTP2RoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name   string
		useTLS bool
	}{
		{name: "h2c", useTLS: false},
		{name: "tls_h2", useTLS: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()

				wlPrincipal := identity.Principal{Type: "Controller", ID: "workload"}
				plPrincipal := identity.Principal{Type: "Controller", ID: "placement"}
				adminPrincipal := identity.Principal{Type: "User", ID: "admin"}
				noDelPrincipal := identity.Principal{Type: "User", ID: "nodelete"}

				authFn := func(r *http.Request) (identity.Principal, error) {
					switch r.Header.Get("X-Test-Actor") {
					case "workload":
						return wlPrincipal, nil
					case "placement":
						return plPrincipal, nil
					case "admin":
						return adminPrincipal, nil
					case "nodelete":
						return noDelPrincipal, nil
					default:
						return identity.Principal{}, errors.New("missing actor")
					}
				}
				resolver := func(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
					actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
					if err != nil {
						return "", ownership.Scope{}, err
					}
					if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
						switch p {
						case wlPrincipal:
							return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
						case plPrincipal:
							return ownership.ActorID(actor), work.PlacementUnitScope(), nil
						case noDelPrincipal:
							return ownership.ActorID(actor), ownership.RootScope(ownership.PermSet | ownership.PermOwn), nil
						}
					}
					return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
				}

				env := startTestEnv(t, envOpts{
					useTLS:        tc.useTLS,
					schemas:       work.Schemas(),
					authorizer:    allowAllWireRefs{},
					authFn:        authFn,
					scopeResolver: resolver,
				})
				wlCli := clientAs(env, "workload")
				plCli := clientAs(env, "placement")
				adminCli := clientAs(env, "admin")
				noDelCli := clientAs(env, "nodelete")

				unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "app-0"}

				// 1. Absent object with meta/revision -> 409 KindCasConflict (no ownership code).
				absentVer := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
  revision = 1
}
spec {
  containers { a { order = 10, image = "busybox:1" } }
}
`)
				_, err := wlCli.ApplyExact(ctx, "acme", unitObj, absentVer, resource.ApplyOptions{})
				var we *wire.Error
				if !errors.As(err, &we) || we.Status != http.StatusConflict || we.Kind != wire.KindCasConflict || we.Code != "" || !wire.IsCasConflict(err) {
					t.Fatalf("absent versioned ApplyExact err = %v, want 409 casConflict", err)
				}
				if got := env.proto.Load(); got != 2 {
					t.Fatalf("expected HTTP/2, got HTTP/%d", got)
				}

				// 2. Absent object without meta/revision -> 201 Created + Nayutar-Owner-Revision.
				initUnit := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
}
spec {
  containers {
    a { order = 10, image = "busybox:1" }
  }
  devices {
    gpu-a { class = "gpu-h100", container = "a" }
  }
}
`)
				res1, err := wlCli.ApplyExact(ctx, "acme", unitObj, initUnit, resource.ApplyOptions{})
				if err != nil {
					t.Fatalf("ApplyExact create: %v", err)
				}
				if !res1.Created || res1.OwnerRevision < 1 {
					t.Fatalf("ApplyExact create = (created=%v ownerRev=%d), want (true, >=1)", res1.Created, res1.OwnerRevision)
				}

				// Seed placement owned by placement controller.
				plDecl := parseWireLKAL(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "app-0" }
spec { placement { node = "node-1", epoch = 1 } }
`)
				if _, err := plCli.Apply(ctx, "acme", unitObj, plDecl, resource.ApplyOptions{}); err != nil {
					t.Fatalf("seed placement: %v", err)
				}

				expBefore, err := wlCli.Explain(ctx, "acme", unitObj, 0)
				if err != nil {
					t.Fatalf("Explain: %v", err)
				}

				// 3. Atomic container + device key-ref rename reusing order=10 with expect + ownerRev -> 200 OK.
				replacedUnit := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
  revision = `+strconv.FormatInt(expBefore.Revision, 10)+`
}
spec {
  containers {
    c { order = 10, image = "busybox:2" }
  }
  devices {
    gpu-c { class = "gpu-h100", container = "c" }
  }
}
`)
				res2, err := wlCli.ApplyExact(ctx, "acme", unitObj, replacedUnit, resource.ApplyOptions{
					Expect:           expBefore.Expect,
					ExpectedOwnerRev: store.Rev(expBefore.OwnerRevision),
				})
				if err != nil {
					t.Fatalf("ApplyExact replace: %v", err)
				}
				if res2.Created || res2.OwnerRevision <= store.Rev(expBefore.OwnerRevision) {
					t.Fatalf("ApplyExact replace = (created=%v ownerRev=%d)", res2.Created, res2.OwnerRevision)
				}
				spec2, _ := getRecord(res2.Object, "spec")
				cRec, _ := getRecord(spec2, "containers")
				if _, hasA := getField(cRec, "a"); hasA {
					t.Fatal("retired container a still present")
				}
				if _, hasC := getField(cRec, "c"); !hasC {
					t.Fatal("new container c missing")
				}
				if _, hasPl := getField(spec2, "placement"); !hasPl {
					t.Fatal("foreign placement lost")
				}

				// 4. No-op -> 200 OK with unchanged o/ and own/ revisions.
				rev2 := docRev(t, res2.Object)
				noopUnit := parseWireLKAL(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "app-0" }
spec {
  containers { c { order = 10, image = "busybox:2" } }
  devices { gpu-c { class = "gpu-h100", container = "c" } }
}
`)
				resNoop, err := wlCli.ApplyExact(ctx, "acme", unitObj, noopUnit, resource.ApplyOptions{})
				if err != nil {
					t.Fatalf("ApplyExact noop: %v", err)
				}
				if resNoop.Created || docRev(t, resNoop.Object) != rev2 || resNoop.OwnerRevision != res2.OwnerRevision {
					t.Fatalf("noop moved revisions: rev=%d/%d ownRev=%d/%d", docRev(t, resNoop.Object), rev2, resNoop.OwnerRevision, res2.OwnerRevision)
				}

				// 5. Stale meta/revision -> 409 casConflict; stale expect -> 409 K203; stale ownerRev -> 409 K201.
				_, err = wlCli.ApplyExact(ctx, "acme", unitObj, replacedUnit, resource.ApplyOptions{})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusConflict || !wire.IsCasConflict(err) {
					t.Fatalf("stale rev err = %v, want 409 casConflict", err)
				}
				_, err = wlCli.ApplyExact(ctx, "acme", unitObj, noopUnit, resource.ApplyOptions{Expect: expBefore.Expect})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusConflict || we.Kind != wire.KindConflict || we.Code != ownership.CodeExternalDrift {
					t.Fatalf("stale expect err = %v, want 409 K203", err)
				}
				_, err = wlCli.ApplyExact(ctx, "acme", unitObj, noopUnit, resource.ApplyOptions{ExpectedOwnerRev: store.Rev(expBefore.OwnerRevision)})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusConflict || we.Kind != wire.KindConflict || we.Code != ownership.CodeOwnershipConflict {
					t.Fatalf("stale ownerRev err = %v, want 409 K201", err)
				}

				// 6. Foreign leaf conflict -> 409 K201 with diagnostics.
				_, err = adminCli.ApplyExact(ctx, "acme", unitObj, parseWireLKAL(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "app-0" }
spec { placement { node = "other", epoch = 1 } }
`), resource.ApplyOptions{})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusConflict || we.Code != ownership.CodeOwnershipConflict || len(we.Diagnostics) == 0 {
					t.Fatalf("foreign conflict err = %v, want 409 K201 with diagnostics", err)
				}

				// 7. Missing PermDelete -> 403 K401.
				ndObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-nodel"}
				if _, err := noDelCli.ApplyExact(ctx, "acme", ndObj, parseWireLKAL(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-nodel" }
spec { containers { a { order = 10, image = "busybox:1" } } }
`), resource.ApplyOptions{}); err != nil {
					t.Fatalf("seed u-nodel: %v", err)
				}
				_, err = noDelCli.ApplyExact(ctx, "acme", ndObj, parseWireLKAL(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-nodel" }
spec { containers { b { order = 10, image = "busybox:2" } } }
`), resource.ApplyOptions{})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusForbidden || we.Code != ownership.CodePolicyDenied {
					t.Fatalf("missing PermDelete err = %v, want 403 K401", err)
				}

				// 8. Retired container with foreign leaf -> 422 Unprocessable (L502).
				if _, err := adminCli.Apply(ctx, "acme", unitObj, parseWireLKAL(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "app-0" }
spec { containers { c { env { X = "1" } } } }
`), resource.ApplyOptions{}); err != nil {
					t.Fatalf("seed admin env: %v", err)
				}
				_, err = wlCli.ApplyExact(ctx, "acme", unitObj, parseWireLKAL(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "app-0" }
spec { containers { d { order = 10, image = "busybox:3" } } }
`), resource.ApplyOptions{})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusUnprocessableEntity || we.Kind != wire.KindUnprocessable || !strings.Contains(we.Message, "L502") {
					t.Fatalf("retired container foreign leaf err = %v, want 422 L502", err)
				}

				// 9. Create-only meta schema violation (60B workload name) -> 422.
				longName := "w" + strings.Repeat("a", 59)
				wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: longName}
				_, err = adminCli.ApplyExact(ctx, "acme", wlObj, parseWireLKAL(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "workload", name = "`+longName+`" }
spec {
  replicas = 1
  template { containers { a { order = 10, image = "busybox:1" } } }
}
`), resource.ApplyOptions{})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusUnprocessableEntity || we.Kind != wire.KindUnprocessable {
					t.Fatalf("60B workload ApplyExact err = %v, want 422", err)
				}

				// 10. Client.ApplyExact CreateOnly=true -> 400 K101; ExpectedOwnerRev=-1 -> 400 K101.
				_, err = wlCli.ApplyExact(ctx, "acme", unitObj, noopUnit, resource.ApplyOptions{CreateOnly: true})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusBadRequest || we.Kind != wire.KindBadRequest || we.Code != ownership.CodeInvalidInput || we.Path != "createOnly" {
					t.Fatalf("Client.ApplyExact(CreateOnly) err = %v, want 400 K101 path=createOnly", err)
				}
				_, err = wlCli.ApplyExact(ctx, "acme", unitObj, noopUnit, resource.ApplyOptions{ExpectedOwnerRev: -1})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusBadRequest || we.Kind != wire.KindBadRequest || we.Code != ownership.CodeInvalidInput || we.Path != "ownerRev" {
					t.Fatalf("Client.ApplyExact(ownerRev=-1) err = %v, want 400 K101 path=ownerRev", err)
				}

				// 11. Candidate identity mismatch -> 403; unknown kind -> 404.
				otherObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "other"}
				_, err = wlCli.ApplyExact(ctx, "acme", otherObj, noopUnit, resource.ApplyOptions{})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusForbidden || we.Kind != wire.KindForbidden {
					t.Fatalf("identity mismatch err = %v, want 403", err)
				}
				unkObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "nosuch", Name: "x"}
				_, err = adminCli.ApplyExact(ctx, "acme", unkObj, rec(
					fld("meta", rec(fld("kind", lkal.String("nosuch")), fld("name", lkal.String("x")))),
					fld("spec", rec()),
				), resource.ApplyOptions{})
				we = nil
				if !errors.As(err, &we) || we.Status != http.StatusNotFound || we.Kind != wire.KindNotFound {
					t.Fatalf("unknown kind err = %v, want 404", err)
				}
			})
		})
	}
}

func TestWireApplyExactHTTPMethodsQueryParamsAndFaults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		fs := &faultInjectStore{Store: memstore.New()}
		authFn, resolver := ownershipAuthAndResolver()
		env := startTestEnv(t, envOpts{
			root:          fs,
			authFn:        authFn,
			scopeResolver: resolver,
			maxBodyBytes:  256,
		})
		base := env.baseURL + "/t/acme/o/core/workload/web/apply-exact"
		docBytes, err := resource.Encode(workloadDoc("web", 2))
		if err != nil {
			t.Fatal(err)
		}

		doRaw := func(method, target, ct string, body []byte) (*http.Response, []byte) {
			t.Helper()
			req, reqErr := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
			if reqErr != nil {
				t.Fatalf("NewRequest: %v", reqErr)
			}
			req.Header.Set("Accept", wire.MediaTypeResource)
			if ct != "" {
				req.Header.Set("Content-Type", ct)
			}
			req.Header.Set("X-Test-Actor", "alice")
			resp, doErr := env.rawHC.Do(req)
			if doErr != nil {
				t.Fatalf("Do(%s %s): %v", method, target, doErr)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			assertSecurityHeaders(t, resp.Header)
			return resp, raw
		}

		// Non-PUT methods -> 405 Method Not Allowed with Allow: PUT and no Accept-Patch.
		for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodDelete} {
			resp, _ := doRaw(m, base, "", nil)
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Fatalf("%s /apply-exact status = %d, want 405", m, resp.StatusCode)
			}
			if got := resp.Header.Get("Allow"); got != "PUT" {
				t.Fatalf("%s /apply-exact Allow = %q, want PUT", m, got)
			}
			if got := resp.Header.Get("Accept-Patch"); got != "" {
				t.Fatalf("%s /apply-exact set Accept-Patch = %q", m, got)
			}
		}

		// Forbidden and malformed query params -> 400 Bad Request with K101.
		for _, tc := range []struct {
			query    string
			wantPath string
		}{
			{"createOnly=true", "createOnly"},
			{"createOnly=false", "createOnly"},
			{"force=true", "force"},
			{"unknown=1", "unknown"},
			{"ownerRev=0", "ownerRev"},
			{"ownerRev=-1", "ownerRev"},
			{"ownerRev=abc", "ownerRev"},
			{"expect=", "expect"},
		} {
			resp, raw := doRaw(http.MethodPut, base+"?"+tc.query, wire.MediaTypeResource, docBytes)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("PUT ?%s status = %d (%s), want 400", tc.query, resp.StatusCode, raw)
			}
			we, decErr := wire.DecodeError(raw)
			if decErr != nil || we.Kind != wire.KindBadRequest || we.Code != ownership.CodeInvalidInput || we.Path != tc.wantPath {
				t.Fatalf("PUT ?%s error = (%+v, %v), want 400 K101 path=%s", tc.query, we, decErr, tc.wantPath)
			}
		}

		// 415 Unsupported Media Type and 413 Payload Too Large.
		resp, _ := doRaw(http.MethodPut, base, "application/json", docBytes)
		if resp.StatusCode != http.StatusUnsupportedMediaType {
			t.Fatalf("bad content-type status = %d, want 415", resp.StatusCode)
		}
		bigBody := []byte(`{"$lkal":"0.1","meta":{"kind":"workload","name":"web"},"spec":{"payload":"` + strings.Repeat("a", 300) + `"}}`)
		resp, _ = doRaw(http.MethodPut, base, wire.MediaTypeResource, bigBody)
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversize body status = %d, want 413", resp.StatusCode)
		}

		// Seed object, then test 503 K502 (Txn failure) vs 503 without code (pre-Txn read failure).
		resp, raw := doRaw(http.MethodPut, base, wire.MediaTypeResource, docBytes)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("seed PUT /apply-exact status = %d (%s), want 201", resp.StatusCode, raw)
		}
		if resp.Header.Get(wire.HeaderOwnerRevision) == "" {
			t.Fatal("missing Nayutar-Owner-Revision header on 201 response")
		}
		updBytes, _ := resource.Encode(workloadDoc("web", 5))

		fs.setTenantTxnErr(context.DeadlineExceeded)
		resp, raw = doRaw(http.MethodPut, base, wire.MediaTypeResource, updBytes)
		fs.setTenantTxnErr(nil)
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("K502 status = %d (%s), want 503", resp.StatusCode, raw)
		}
		for _, forbidden := range []string{"o/core/", "own/core/", "/t/acme/", "workload/web"} {
			if bytes.Contains(raw, []byte(forbidden)) {
				t.Fatalf("K502 leaked internal key %q: %s", forbidden, raw)
			}
		}
		we502, err := wire.DecodeError(raw)
		if err != nil || we502.Kind != wire.KindUnavailable || we502.Code != ownership.CodeIndeterminateOutcome || we502.Path != "" {
			t.Fatalf("K502 decoded = (%+v, %v), want 503 K502", we502, err)
		}

		fs.setTenantGetErr(errors.New("backend read unavailable"))
		resp, raw = doRaw(http.MethodPut, base, wire.MediaTypeResource, updBytes)
		fs.setTenantGetErr(nil)
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("read failure status = %d (%s), want 503", resp.StatusCode, raw)
		}
		weRead, err := wire.DecodeError(raw)
		if err != nil || weRead.Kind != wire.KindUnavailable || weRead.Code != "" {
			t.Fatalf("read failure decoded = (%+v, %v), want 503 without code", weRead, err)
		}
	})
}
