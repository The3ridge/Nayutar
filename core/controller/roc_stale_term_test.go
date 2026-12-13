package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/Kaikei-e/LKAL"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/wire"
)

func TestClassifyWriteErrorStaleTermFailsClosedBeforeK502(t *testing.T) {
	stale := &leader.StaleTermError{Key: "/sys/leaders/reconciler/term", Detail: "taken over"}
	for name, err := range map[string]error{
		"bare":    stale,
		"wrapped": fmt.Errorf("update: %w", stale),
		"in K502": &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Cause: stale},
	} {
		if got := ClassifyWriteError(err); got != DispositionFailClosed {
			t.Errorf("%s: ClassifyWriteError = %v, want DispositionFailClosed", name, got)
		}
	}
}

type rocFenceFaultStore struct {
	store.Store
	targetKey   string
	bumpTenant  bool
	bumpTerm    bool
	armTxn      atomic.Bool
	failGet     atomic.Bool
	failErr     error
	getFailures atomic.Int64
}

func (s *rocFenceFaultStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if s.armTxn.CompareAndSwap(true, false) {
		if s.bumpTenant {
			if ok, _, err := s.Store.Txn(ctx, nil, []store.Op{{
				Type:  store.OpPut,
				Key:   "/sys/tenants/acme",
				Value: []byte(`{"$lkal":"0.1","state":{"$enum":"terminating"}}`),
			}}); err != nil || !ok {
				return false, 0, fmt.Errorf("bump tenant: ok=%t err=%w", ok, err)
			}
		}
		if s.bumpTerm {
			raw, err := leader.EncodeTerm(leader.TermRecord{
				Holder:    "r2",
				Principal: "spiffe://nayutar.local/controller/workload",
				TermSeq:   2,
				State:     leader.StateActive,
			})
			if err != nil {
				return false, 0, err
			}
			if ok, _, err := s.Store.Txn(ctx, nil, []store.Op{{
				Type:  store.OpPut,
				Key:   "/sys/leaders/reconciler/term",
				Value: raw,
			}}); err != nil || !ok {
				return false, 0, fmt.Errorf("bump term: ok=%t err=%w", ok, err)
			}
		}
		s.failGet.Store(true)
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func (s *rocFenceFaultStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if key == s.targetKey && s.failGet.Load() {
		s.getFailures.Add(1)
		return store.KV{}, 0, s.failErr
	}
	return s.Store.Get(ctx, key, atRev)
}

func TestFenceReadFailureClassificationAndRequeue(t *testing.T) {
	assertFenceReadFailure := func(t *testing.T, label string, err error) {
		t.Helper()
		if got := ClassifyWriteError(err); got != DispositionFailClosed {
			t.Errorf("%s: ClassifyWriteError = %v, want DispositionFailClosed", label, got)
		}
		if !IsReadFailure(err) {
			t.Errorf("%s: IsReadFailure = false, want true (err=%v)", label, err)
		}
		if !ShouldRequeueError(err) {
			t.Errorf("%s: ShouldRequeueError = false, want true (err=%v)", label, err)
		}
		if tok := failureReasonToken(err); tok != "" {
			t.Errorf("%s: failureReasonToken = %q, want empty", label, tok)
		}
	}

	causes := []struct {
		name string
		err  error
	}{
		{"QuorumLost", errors.New("quorum lost")},
		{"DeadlineExceeded", context.DeadlineExceeded},
		{"ErrTooLarge", store.ErrTooLarge},
		{"ErrInvalidArgument", store.ErrInvalidArgument},
		{"ErrCompacted", store.ErrCompacted},
	}

	for _, sentinel := range []struct {
		name string
		err  error
	}{
		{"TenantFenceReadFailed", tenant.ErrFenceReadFailed},
		{"LeaderFenceReadFailed", leader.ErrFenceReadFailed},
	} {
		for _, c := range causes {
			t.Run("Wrapped/"+sentinel.name+"/"+c.name, func(t *testing.T) {
				err := fmt.Errorf("%w: update o/core/workload/web: %w",
					resource.ErrReadFailed,
					fmt.Errorf("%w: /sys/fence: %w", sentinel.err, c.err),
				)
				assertFenceReadFailure(t, sentinel.name+"/"+c.name, err)
			})
		}
	}

	t.Run("WireCodeLess503", func(t *testing.T) {
		we := &wire.Error{
			Kind:    wire.KindUnavailable,
			Status:  http.StatusServiceUnavailable,
			Message: "store read unavailable",
		}
		assertFenceReadFailure(t, "wire 503 no code", we)
	})

	t.Run("StaleTermBeatsReadFailureAndFenceReadFailed", func(t *testing.T) {
		stale := &leader.StaleTermError{Key: "/sys/leaders/reconciler/term", Detail: "taken over"}
		for name, err := range map[string]error{
			"ErrReadFailed+StaleTerm": fmt.Errorf("%w: %w", resource.ErrReadFailed, stale),
			"TenantFenceRead+Stale":   fmt.Errorf("%w: %w: %w", resource.ErrReadFailed, tenant.ErrFenceReadFailed, stale),
		} {
			if got := ClassifyWriteError(err); got != DispositionFailClosed {
				t.Errorf("%s: ClassifyWriteError = %v, want DispositionFailClosed", name, got)
			}
			if IsReadFailure(err) {
				t.Errorf("%s: IsReadFailure = true, want false", name)
			}
			if ShouldRequeueError(err) {
				t.Errorf("%s: ShouldRequeueError = true, want false", name)
			}
			if tok := failureReasonToken(err); tok != "" {
				t.Errorf("%s: failureReasonToken = %q, want empty", name, tok)
			}
		}
	})

	// Verify real Objects -> tenant.view / leader.Fenced error chains directly through RoC and RunnerCore.
	workloadSchema, err := resource.CompileKindSchema("roc-fence-workload.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.2"

root {
  field "spec" {
    type = .record
    field "replicas" { type = .int, default = 1 }
  }
}
`))
	if err != nil {
		t.Fatalf("compile schema: %v", err)
	}
	alice := identity.Principal{Type: "User", ID: "alice"}
	makeDoc := func(replicas int64) lkal.Record {
		return lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "kind", Value: lkal.String("workload")},
				{Key: "name", Value: lkal.String("web")},
			}}},
			{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "replicas", Value: lkal.Int(replicas)},
			}}},
		}}
	}

	for _, mode := range []struct {
		name         string
		bumpTenant   bool
		bumpTerm     bool
		targetKey    string
		wantSentinel error
	}{
		{"InProcessTenantFenceRead", true, false, "/sys/tenants/acme", tenant.ErrFenceReadFailed},
		{"InProcessLeaderFenceRead", false, true, "/sys/leaders/reconciler/term", leader.ErrFenceReadFailed},
	} {
		for _, cause := range []struct {
			name string
			err  error
		}{
			{"ErrTooLarge", store.ErrTooLarge},
			{"ErrCompacted", store.ErrCompacted},
		} {
			t.Run(mode.name+"/"+cause.name, func(t *testing.T) {
				ctx := context.Background()
				raw := memstore.New()
				clk := sim.NewFakeClock(sim.DefaultEpoch)
				st := &rocFenceFaultStore{
					Store:      raw,
					targetKey:  mode.targetKey,
					bumpTenant: mode.bumpTenant,
					bumpTerm:   mode.bumpTerm,
					failErr:    cause.err,
				}

				var base tenant.Store = st
				if mode.bumpTerm {
					coord := leader.NewCoordinator(raw, clk)
					lease, err := coord.Acquire(ctx, leader.RoleReconciler, "r1", "spiffe://nayutar.local/controller/workload", 15000, 0, 0)
					if err != nil {
						t.Fatalf("Acquire: %v", err)
					}
					fenced, err := leader.Fence(ctx, st, leader.RoleReconciler, lease.TermModRev)
					if err != nil {
						t.Fatalf("Fence: %v", err)
					}
					base = fenced
				}
				reg := tenant.NewRegistry(base)
				if err := reg.Register(ctx, "acme"); err != nil {
					t.Fatal(err)
				}
				v, err := reg.View(ctx, "acme")
				if err != nil {
					t.Fatal(err)
				}
				objs := resource.NewObjects(v, resource.Config{
					Now:     clk.Now,
					Rand:    sim.RandReader(sim.NewDetRand(11)),
					Tenant:  "acme",
					Schemas: resource.Schemas{"workload": workloadSchema},
					ScopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
						actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
						if err != nil {
							return "", ownership.Scope{}, err
						}
						return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
					},
				})
				if _, err := objs.Create(ctx, alice, makeDoc(1)); err != nil {
					t.Fatalf("seed Create: %v", err)
				}

				st.armTxn.Store(true)
				_, gotErr := objs.Update(ctx, alice, makeDoc(2))
				if st.getFailures.Load() != 1 {
					t.Fatalf("getFailures = %d, want 1", st.getFailures.Load())
				}
				if !errors.Is(gotErr, resource.ErrReadFailed) || !errors.Is(gotErr, mode.wantSentinel) || !errors.Is(gotErr, cause.err) {
					t.Fatalf("Objects.Update err = %v, want ErrReadFailed wrapping %v wrapping %v", gotErr, mode.wantSentinel, cause.err)
				}
				assertFenceReadFailure(t, mode.name+"/"+cause.name, gotErr)

				staleCalled := false
				rc, err := NewRunnerCore(RunnerCoreConfig{
					Reconcile:   func(context.Context, string) error { return gotErr },
					Rand:        sim.NewDetRand(13),
					OnStaleTerm: func() { staleCalled = true },
				})
				if err != nil {
					t.Fatal(err)
				}
				rc.Enqueue("web")
				step := rc.Step(ctx)
				if !step.Handled || !step.Requeue || step.Delay <= 0 || staleCalled {
					t.Fatalf("RunnerCore.Step = %+v, staleCalled=%t; want Handled=true Requeue=true Delay>0 staleCalled=false", step, staleCalled)
				}
			})
		}
	}
}
