package wire_test

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/wire"
)

func workloadCandidate(name string, replicas int64) lkal.Record {
	return rec(
		fld("meta", rec(
			fld("kind", lkal.String("workload")),
			fld("name", lkal.String(name)),
		)),
		fld("spec", rec(
			fld("replicas", lkal.Int(replicas)),
		)),
	)
}

func TestLeaderTermHeaderAndStaleTermMapping(t *testing.T) {
	electedPrincipal := identity.Principal{Type: "Controller", ID: "workload"}
	userPrincipal := identity.Principal{Type: "User", ID: "alice"}

	t.Run("no term source disables check", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startTestEnv(t, envOpts{})
			ctx := context.Background()

			if _, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("no-source-absent", 1)); err != nil {
				t.Fatalf("Create without source and without header: %v", err)
			}
			env.client.LeaderTerm = func() int64 { return 99 }
			if _, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("no-source-present", 1)); err != nil {
				t.Fatalf("Create without source and with header: %v", err)
			}
		})
	})

	t.Run("handler table-driven header checks", func(t *testing.T) {
		cases := []struct {
			name       string
			principal  identity.Principal
			sourceRole leader.Role
			sourceTerm int64
			sourceErr  error
			rawHeaders []string
			wantErr    error
			wantStatus int
			wantKind   wire.ErrorKind
			wantPath   string
			wantCalls  int32
			realTerm   bool
		}{
			{
				name:       "header present matches active term",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				realTerm:   true,
				wantCalls:  1,
			},
			{
				name:       "header absent for elected principal rejected 400",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				sourceTerm: 7,
				wantErr:    wire.ErrBadRequest,
				wantStatus: http.StatusBadRequest,
				wantKind:   wire.KindBadRequest,
				wantPath:   wire.HeaderLeaderTerm,
				wantCalls:  1,
			},
			{
				name:       "header absent for non-elected principal allowed",
				principal:  userPrincipal,
				sourceRole: "",
				sourceTerm: 0,
				wantCalls:  1,
			},
			{
				name:       "header present for non-elected principal rejected 403",
				principal:  userPrincipal,
				sourceRole: "",
				sourceTerm: 0,
				rawHeaders: []string{"7"},
				wantErr:    wire.ErrForbidden,
				wantStatus: http.StatusForbidden,
				wantKind:   wire.KindForbidden,
				wantPath:   wire.HeaderLeaderTerm,
				wantCalls:  1,
			},
			{
				name:       "stale header term mismatch rejected 412 staleTerm",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				sourceTerm: 9,
				rawHeaders: []string{"7"},
				wantErr:    leader.ErrStaleTerm,
				wantStatus: http.StatusPreconditionFailed,
				wantKind:   wire.KindStaleTerm,
				wantPath:   "/sys/leaders/reconciler/term",
				wantCalls:  1,
			},
			{
				name:       "stale term from source ErrStaleTerm rejected 412 staleTerm",
				principal:  electedPrincipal,
				sourceRole: leader.RoleScheduler,
				sourceErr:  leader.ErrStaleTerm,
				rawHeaders: []string{"5"},
				wantErr:    leader.ErrStaleTerm,
				wantStatus: http.StatusPreconditionFailed,
				wantKind:   wire.KindStaleTerm,
				wantPath:   "/sys/leaders/scheduler/term",
				wantCalls:  1,
			},
			{
				name:       "absent header when source returns ErrStaleTerm still 400",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				sourceErr:  leader.ErrStaleTerm,
				wantErr:    wire.ErrBadRequest,
				wantStatus: http.StatusBadRequest,
				wantKind:   wire.KindBadRequest,
				wantPath:   wire.HeaderLeaderTerm,
				wantCalls:  1,
			},
			{
				name:       "zero active term rejects header 412 staleTerm",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				sourceTerm: 0,
				rawHeaders: []string{"1"},
				wantErr:    leader.ErrStaleTerm,
				wantStatus: http.StatusPreconditionFailed,
				wantKind:   wire.KindStaleTerm,
				wantPath:   "/sys/leaders/reconciler/term",
				wantCalls:  1,
			},
			{
				name:       "malformed header zero rejected 400 before term source",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				sourceTerm: 7,
				rawHeaders: []string{"0"},
				wantErr:    wire.ErrBadRequest,
				wantStatus: http.StatusBadRequest,
				wantKind:   wire.KindBadRequest,
				wantPath:   wire.HeaderLeaderTerm,
				wantCalls:  0,
			},
			{
				name:       "malformed header leading zero rejected 400 before term source",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				sourceTerm: 7,
				rawHeaders: []string{"07"},
				wantErr:    wire.ErrBadRequest,
				wantStatus: http.StatusBadRequest,
				wantKind:   wire.KindBadRequest,
				wantPath:   wire.HeaderLeaderTerm,
				wantCalls:  0,
			},
			{
				name:       "duplicate header rejected 400 before term source",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				sourceTerm: 7,
				rawHeaders: []string{"7", "7"},
				wantErr:    wire.ErrBadRequest,
				wantStatus: http.StatusBadRequest,
				wantKind:   wire.KindBadRequest,
				wantPath:   wire.HeaderLeaderTerm,
				wantCalls:  0,
			},
			{
				name:       "term source backend error maps to 503 unavailable",
				principal:  electedPrincipal,
				sourceRole: leader.RoleReconciler,
				sourceErr:  errors.New("etcd quorum lost"),
				rawHeaders: []string{"7"},
				wantErr:    wire.ErrUnavailable,
				wantStatus: http.StatusServiceUnavailable,
				wantKind:   wire.KindUnavailable,
				wantCalls:  1,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var calls atomic.Int32
					root := memstore.New()
					sourceTerm, rawHeaders := tc.sourceTerm, tc.rawHeaders
					if tc.realTerm {
						sourceTerm = putTerm(t, root, tc.sourceRole, leader.StateActive)
						rawHeaders = []string{strconv.FormatInt(sourceTerm, 10)}
					}
					env := startTestEnv(t, envOpts{
						root: root,
						authFn: func(*http.Request) (identity.Principal, error) {
							return tc.principal, nil
						},
						leaderTermSource: wire.LeaderTermSourceFunc(func(_ context.Context, _ identity.Principal) (leader.Role, int64, error) {
							calls.Add(1)
							return tc.sourceRole, sourceTerm, tc.sourceErr
						}),
					})
					env.client.BeforeRequest = func(req *http.Request) {
						req.Header.Del(wire.HeaderLeaderTerm)
						for _, v := range rawHeaders {
							req.Header.Add(wire.HeaderLeaderTerm, v)
						}
					}
					_, err := env.client.Create(context.Background(), "acme", keyspace.CoreGroup, "workload", workloadCandidate("w1", 2))
					if got := calls.Load(); got != tc.wantCalls {
						t.Fatalf("LeaderTermSource calls = %d, want %d", got, tc.wantCalls)
					}
					if tc.wantErr == nil {
						if err != nil {
							t.Fatalf("Create unexpected error: %v", err)
						}
						return
					}
					if !errors.Is(err, tc.wantErr) {
						t.Fatalf("Create err = %v, want errors.Is(..., %v)", err, tc.wantErr)
					}
					var we *wire.Error
					if !errors.As(err, &we) {
						t.Fatalf("Create err = %T, want *wire.Error", err)
					}
					if we.Status != tc.wantStatus || we.Kind != tc.wantKind || we.Code != "" {
						t.Fatalf("wire.Error = (status=%d kind=%s code=%q), want (%d %s empty)", we.Status, we.Kind, we.Code, tc.wantStatus, tc.wantKind)
					}
					if tc.wantPath != "" && we.Path != tc.wantPath {
						t.Fatalf("wire.Error.Path = %q, want %q", we.Path, tc.wantPath)
					}
					if tc.wantKind == wire.KindStaleTerm {
						if !errors.Is(err, wire.ErrStaleTerm) || !errors.Is(err, leader.ErrStaleTerm) || !wire.IsStaleTerm(err) {
							t.Fatalf("staleTerm error failed typed/sentinel checks: %v", err)
						}
						if wire.IsCasConflict(err) {
							t.Fatalf("staleTerm must not match IsCasConflict: %v", err)
						}
					}
				})
			})
		}
	})

	t.Run("client sends header on writes only and maps 412 staleTerm", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			root := memstore.New()
			term := putTerm(t, root, leader.RoleReconciler, leader.StateActive)
			var activeTerm atomic.Int64
			activeTerm.Store(term)

			env := startTestEnv(t, envOpts{
				root: root,
				authFn: func(*http.Request) (identity.Principal, error) {
					return electedPrincipal, nil
				},
				scopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
					actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
					if err != nil {
						return "", ownership.Scope{}, err
					}
					return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
				},
				leaderTermSource: wire.LeaderTermSourceFunc(func(_ context.Context, _ identity.Principal) (leader.Role, int64, error) {
					return leader.RoleReconciler, activeTerm.Load(), nil
				}),
			})

			var clientTerm atomic.Int64
			clientTerm.Store(term)
			env.client.LeaderTerm = clientTerm.Load

			ctx := context.Background()
			obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}

			// Write succeeds with matching term header; reads omit the header and succeed.
			created, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 1))
			if err != nil {
				t.Fatalf("Create with matching term: %v", err)
			}
			if _, err := env.client.Get(ctx, "acme", obj, 0); err != nil {
				t.Fatalf("Get with LeaderTerm configured: %v", err)
			}
			if _, err := env.client.List(ctx, "acme", keyspace.CoreGroup, "workload", resource.ListOptions{}); err != nil {
				t.Fatalf("List with LeaderTerm configured: %v", err)
			}
			if _, err := env.client.Explain(ctx, "acme", obj, 0); err != nil {
				t.Fatalf("Explain with LeaderTerm configured: %v", err)
			}
			rev := getInt(mustRecord(t, created, "meta"), "revision")
			if _, err := env.client.Patch(ctx, "acme", obj, []patch.Op{
				{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(rev)},
				{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(2)},
			}); err != nil {
				t.Fatalf("Patch with matching term: %v", err)
			}

			// Explicit header on GET is rejected 400.
			env.client.BeforeRequest = func(req *http.Request) {
				if req.Method == http.MethodGet {
					req.Header.Set(wire.HeaderLeaderTerm, strconv.FormatInt(term, 10))
				}
			}
			if _, err := env.client.Get(ctx, "acme", obj, 0); !errors.Is(err, wire.ErrBadRequest) {
				t.Fatalf("GET with leader term header = %v, want ErrBadRequest", err)
			}
			env.client.BeforeRequest = nil

			// Advance server term; client writes with old term map 412 staleTerm to typed error.
			activeTerm.Store(term + 1)
			if err := env.client.Delete(ctx, "acme", obj, 0); !errors.Is(err, wire.ErrStaleTerm) || !errors.Is(err, leader.ErrStaleTerm) || !wire.IsStaleTerm(err) {
				t.Fatalf("Delete with stale term = %v, want staleTerm", err)
			}
			var we *wire.Error
			_, applyErr := env.client.Apply(ctx, "acme", obj, workloadCandidate("web", 3), resource.ApplyOptions{})
			if !errors.As(applyErr, &we) || we.Status != http.StatusPreconditionFailed || we.Kind != wire.KindStaleTerm || !errors.Is(applyErr, leader.ErrStaleTerm) {
				t.Fatalf("Apply with stale term = %v, want 412 staleTerm", applyErr)
			}
		})
	})

	t.Run("client maps status-only 412 fallback to staleTerm", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			mn := sim.NewMemNet()
			ln, err := mn.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			srv := &http.Server{
				Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusPreconditionFailed)
				}),
			}
			wire.ConfigureServer(srv, true)
			go func() { _ = srv.Serve(ln) }()
			t.Cleanup(func() { _ = srv.Close() })

			cli := wire.NewH2CClientWithNet("http://"+ln.Addr().String(), mn)
			_, err = cli.Create(context.Background(), "acme", keyspace.CoreGroup, "workload", workloadCandidate("fallback", 1))
			var we *wire.Error
			if !errors.As(err, &we) || we.Status != http.StatusPreconditionFailed || we.Kind != wire.KindStaleTerm || !errors.Is(err, wire.ErrStaleTerm) || !errors.Is(err, leader.ErrStaleTerm) {
				t.Fatalf("fallback 412 err = %v, want typed 412 staleTerm", err)
			}
		})
	})
}

func mustRecord(t *testing.T, r lkal.Record, key string) lkal.Record {
	t.Helper()
	sub, ok := getRecord(r, key)
	if !ok {
		t.Fatalf("missing record field %q", key)
	}
	return sub
}
