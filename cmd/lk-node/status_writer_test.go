package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/node/nodesim"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type wireTestEnv struct {
	root    *memstore.Store
	reg     *tenant.Registry
	caches  *watchcache.Manager
	net     *sim.MemNet
	baseURL string
	client  *wire.Client
	proto   atomic.Int32
}

func startWireTestEnv(t *testing.T, tenantName string) *wireTestEnv {
	t.Helper()
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	ctx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 5*time.Second)
	defer cancel()
	if err := reg.Register(ctx, tenantName); err != nil {
		t.Fatalf("register tenant %s: %v", tenantName, err)
	}
	caches, err := watchcache.NewManager(root, watchcache.Config{
		ProgressInterval: 10 * time.Millisecond,
		BookmarkInterval: 100 * time.Millisecond,
		ReadWait:         2 * time.Second,
	})
	if err != nil {
		t.Fatalf("new watchcache manager: %v", err)
	}

	clk := node.RealClock()
	h, err := wire.New(wire.Config{
		Registry: reg,
		Caches:   caches,
		Schemas:  work.Schemas(),
		Now:      clk.Now,
		Rand:     sim.RandReader(sim.NewDetRand(7)),
	})
	if err != nil {
		caches.Close()
		t.Fatalf("wire.New: %v", err)
	}

	env := &wireTestEnv{
		root:   root,
		reg:    reg,
		caches: caches,
	}
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.proto.Store(int32(r.ProtoMajor))
		h.ServeHTTP(w, r)
	})
	mn := sim.NewMemNet()
	ln, err := mn.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = mn.Close()
		caches.Close()
		t.Fatalf("memnet listen: %v", err)
	}
	srv := &http.Server{Handler: wrapped}
	wire.ConfigureServer(srv, true)
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = srv.Serve(ln)
	}()

	baseURL := "http://" + ln.Addr().String()
	client := wire.NewH2CClientWithNet(baseURL, mn)
	env.net = mn
	env.baseURL = baseURL
	env.client = client

	t.Cleanup(func() {
		client.CloseIdleConnections()
		_ = srv.Close()
		_ = ln.Close()
		_ = mn.Close()
		<-srvDone
		caches.Close()
	})
	return env
}

func (e *wireTestEnv) createPlacedUnit(t *testing.T, tenantName, unitName, nodeName string, epoch int64, containers map[string]work.ContainerSpec, withPlacementConds bool) (lkal.Record, work.NodePlacementFence) {
	t.Helper()
	if containers == nil {
		containers = map[string]work.ContainerSpec{
			"app": {Order: 10, Image: "oci.local/app:v1"},
		}
	}
	specRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Containers: containers,
		Placement:  &work.Placement{Node: nodeName, Epoch: epoch},
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}
	cand := lkal.Record{Fields: []lkal.Field{
		{
			Key: "meta",
			Value: lkal.Record{Fields: []lkal.Field{
				{Key: "group", Value: lkal.String(work.GroupWork)},
				{Key: "kind", Value: lkal.String(work.KindUnit)},
				{Key: "name", Value: lkal.String(unitName)},
			}},
		},
		{Key: "spec", Value: specRec},
	}}
	ctx := context.Background()
	created, err := e.client.Create(ctx, tenantName, work.GroupWork, work.KindUnit, cand)
	if err != nil {
		t.Fatalf("create unit: %v", err)
	}
	if withPlacementConds {
		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: unitName}
		rev := mustMetaInt(t, created, "revision")
		created, err = e.client.PatchStatus(ctx, tenantName, obj, []patch.Op{
			{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(rev)},
			{
				Kind: patch.OpSet,
				Path: "status/condition/" + work.ConditionScheduled,
				Value: lkal.Record{Fields: []lkal.Field{
					{Key: "state", Value: lkal.Enum("true")},
					{Key: "reason", Value: lkal.String("Placed")},
				}},
			},
			{
				Kind: patch.OpSet,
				Path: "status/condition/" + work.ConditionEvicted,
				Value: lkal.Record{Fields: []lkal.Field{
					{Key: "state", Value: lkal.Enum("false")},
					{Key: "reason", Value: lkal.String("Healthy")},
				}},
			},
		})
		if err != nil {
			t.Fatalf("seed placement conditions: %v", err)
		}
	}
	fence := work.NodePlacementFence{
		UnitUID:           mustMetaString(t, created, "uid"),
		Node:              nodeName,
		PlacementEpoch:    epoch,
		RunSpecGeneration: mustMetaInt(t, created, "generation"),
	}
	return created, fence
}

func mustRecField(t *testing.T, rec lkal.Record, key string) lkal.Value {
	t.Helper()
	for _, f := range rec.Fields {
		if f.Key == key {
			return f.Value
		}
	}
	t.Fatalf("missing field %q in %+v", key, rec)
	return nil
}

func mustMetaString(t *testing.T, doc lkal.Record, key string) string {
	t.Helper()
	meta := mustRecField(t, doc, "meta").(lkal.Record)
	return string(mustRecField(t, meta, key).(lkal.String))
}

func mustMetaInt(t *testing.T, doc lkal.Record, key string) int64 {
	t.Helper()
	meta := mustRecField(t, doc, "meta").(lkal.Record)
	return int64(mustRecField(t, meta, key).(lkal.Int))
}

func mustUnitStatus(t *testing.T, doc lkal.Record) work.UnitStatus {
	t.Helper()
	stVal := mustRecField(t, doc, "status").(lkal.Record)
	st, err := work.DecodeUnitStatus(stVal)
	if err != nil {
		t.Fatalf("DecodeUnitStatus: %v", err)
	}
	return st
}

type interceptStatusClient struct {
	inner   unitStatusAPI
	mu      sync.Mutex
	onGet   func(ctx context.Context, call int, tenant string, obj keyspace.Object, atRev store.Rev) (lkal.Record, error, bool)
	onPatch func(ctx context.Context, call int, tenant string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error, bool)
	gets    int
	patches int
	seenOps [][]patch.Op
}

func (c *interceptStatusClient) Get(ctx context.Context, tenantName string, obj keyspace.Object, atRev store.Rev) (lkal.Record, error) {
	c.mu.Lock()
	c.gets++
	call := c.gets
	fn := c.onGet
	c.mu.Unlock()
	if fn != nil {
		if rec, err, handled := fn(ctx, call, tenantName, obj, atRev); handled {
			return rec, err
		}
	}
	return c.inner.Get(ctx, tenantName, obj, atRev)
}

func (c *interceptStatusClient) PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	c.mu.Lock()
	c.patches++
	call := c.patches
	cp := append([]patch.Op(nil), ops...)
	c.seenOps = append(c.seenOps, cp)
	fn := c.onPatch
	c.mu.Unlock()
	if fn != nil {
		if rec, err, handled := fn(ctx, call, tenantName, obj, cp); handled {
			return rec, err
		}
	}
	return c.inner.PatchStatus(ctx, tenantName, obj, ops)
}

func (c *interceptStatusClient) counts() (gets, patches int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gets, c.patches
}

func (c *interceptStatusClient) lastOps() []patch.Op {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.seenOps) == 0 {
		return nil
	}
	return append([]patch.Op(nil), c.seenOps[len(c.seenOps)-1]...)
}

func TestStatusWriterHappyPathPreservesPlacementAndClearsLastExitCode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env := startWireTestEnv(t, "alpha")
		created, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
			"init": {Order: 10, Image: "oci.local/init:v1"},
			"app":  {Order: 20, Image: "oci.local/app:v1"},
		}, true)
		origScheduled := mustUnitStatus(t, created).Conditions[work.ConditionScheduled]
		origEvicted := mustUnitStatus(t, created).Conditions[work.ConditionEvicted]

		spy := &interceptStatusClient{inner: env.client}
		w, err := newNodeStatusWriter(statusWriterConfig{
			Client:       spy,
			Tenant:       "alpha",
			UnitName:     "web-0",
			Fence:        fence,
			OrderedNames: []string{"init", "app"},
			Clock:        node.RealClock(),
			Rand:         sim.NewDetRand(1),
		})
		if err != nil {
			t.Fatalf("newNodeStatusWriter: %v", err)
		}
		if err := w.VerifyInitialFence(context.Background()); err != nil {
			t.Fatalf("VerifyInitialFence: %v", err)
		}
		w.Start()

		// Step 1: Running -> urgent immediate flush.
		w.OnTransition(lifecycle.State{
			Phase: lifecycle.PhaseRunning,
			Containers: []lifecycle.ContainerSlot{
				{TaskCreated: true, TaskRunning: true},
				{TaskCreated: true, TaskRunning: true},
			},
		})
		synctest.Wait()

		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		doc, err := env.client.Get(context.Background(), "alpha", obj, 0)
		if err != nil {
			t.Fatalf("Get after running: %v", err)
		}
		if got := env.proto.Load(); got != 2 {
			t.Fatalf("HTTP ProtoMajor = %d, want 2 (h2c)", got)
		}
		st := mustUnitStatus(t, doc)
		if st.Phase != work.PhaseRunning || st.AssignedNode != "node-a" || st.ObservedGeneration != 1 {
			t.Fatalf("unexpected running status: %+v", st)
		}
		if st.Conditions[work.ConditionScheduled] != origScheduled {
			t.Fatalf("Scheduled condition modified: got %+v, want %+v", st.Conditions[work.ConditionScheduled], origScheduled)
		}
		if st.Conditions[work.ConditionEvicted] != origEvicted {
			t.Fatalf("Evicted condition modified: got %+v, want %+v", st.Conditions[work.ConditionEvicted], origEvicted)
		}
		if st.Conditions[work.ConditionReady].State != "true" || st.Conditions[work.ConditionReady].Reason != work.ReadyReasonRunning || st.Conditions[work.ConditionReady].Since == "" {
			t.Fatalf("Ready condition = %+v", st.Conditions[work.ConditionReady])
		}

		// Step 2: Non-zero exit entering backoff -> sets lastExitCode = 7 immediately.
		w.OnTransition(lifecycle.State{
			Phase:        lifecycle.PhaseBackoff,
			RestartCount: 1,
			HasExited:    true,
			LastExitCode: 7,
			Containers: []lifecycle.ContainerSlot{
				{HasExited: true, LastExitCode: 0},
				{HasExited: true, LastExitCode: 7},
			},
		})
		synctest.Wait()
		doc, err = env.client.Get(context.Background(), "alpha", obj, 0)
		if err != nil {
			t.Fatalf("Get after backoff: %v", err)
		}
		st = mustUnitStatus(t, doc)
		if st.Phase != work.PhasePending || st.LastExitCode == nil || *st.LastExitCode != 7 || *st.RestartCount != 1 {
			t.Fatalf("unexpected backoff status: %+v", st)
		}

		// Step 3: Restart cycle becomes running -> OpDel clears lastExitCode and clears container lastExitCode.
		w.OnTransition(lifecycle.State{
			Phase:        lifecycle.PhaseRunning,
			RestartCount: 1,
			HasExited:    false,
			Containers: []lifecycle.ContainerSlot{
				{TaskCreated: true, TaskRunning: true},
				{TaskCreated: true, TaskRunning: true},
			},
		})
		synctest.Wait()
		sawDel := false
		for _, op := range spy.lastOps() {
			if op.Kind == patch.OpDel && op.Path == work.NodeStatusPathLastExitCode {
				sawDel = true
			}
		}
		if !sawDel {
			t.Fatalf("expected OpDel on status/lastExitCode, got ops: %+v", spy.lastOps())
		}
		doc, err = env.client.Get(context.Background(), "alpha", obj, 0)
		if err != nil {
			t.Fatalf("Get after restart running: %v", err)
		}
		st = mustUnitStatus(t, doc)
		if st.LastExitCode != nil || st.Containers["app"].LastExitCode != nil || st.Containers["app"].State != work.ContainerStateRunning {
			t.Fatalf("expected cleared lastExitCode after restart, got %+v", st)
		}

		// Step 4: Clean completion -> terminal succeeded flushed on Close.
		w.OnTransition(lifecycle.State{
			Phase:        lifecycle.PhaseStopped,
			RestartCount: 1,
			HasExited:    true,
			LastExitCode: 0,
			Containers: []lifecycle.ContainerSlot{
				{HasExited: true, LastExitCode: 0},
				{HasExited: true, LastExitCode: 0},
			},
		})
		flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 2*time.Second)
		defer cancel()
		if err := w.Close(flushCtx); err != nil {
			t.Fatalf("Close: %v", err)
		}
		doc, err = env.client.Get(context.Background(), "alpha", obj, 0)
		if err != nil {
			t.Fatalf("Get final: %v", err)
		}
		st = mustUnitStatus(t, doc)
		if st.Phase != work.PhaseSucceeded || st.Conditions[work.ConditionReady].Reason != work.ReadyReasonSucceeded {
			t.Fatalf("unexpected final status: %+v", st)
		}
		if st.Conditions[work.ConditionScheduled] != origScheduled || st.Conditions[work.ConditionEvicted] != origEvicted {
			t.Fatalf("placement conditions altered after final flush: %+v", st.Conditions)
		}
	})
}

func TestStatusWriterCASConflictReReadsAndRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env := startWireTestEnv(t, "alpha")
		created, fence := env.createPlacedUnit(t, "alpha", "cas-0", "node-a", 1, nil, true)
		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "cas-0"}

		spy := &interceptStatusClient{inner: env.client}
		w, err := newNodeStatusWriter(statusWriterConfig{
			Client:       spy,
			Tenant:       "alpha",
			UnitName:     "cas-0",
			Fence:        fence,
			OrderedNames: []string{"app"},
			Clock:        node.RealClock(),
			Rand:         sim.NewDetRand(2),
		})
		if err != nil {
			t.Fatalf("newNodeStatusWriter: %v", err)
		}
		if err := w.VerifyInitialFence(context.Background()); err != nil {
			t.Fatalf("VerifyInitialFence: %v", err)
		}

		// Concurrent unit-placement status update advances meta/revision while keeping placement intact.
		rev := mustMetaInt(t, created, "revision")
		_, err = env.client.PatchStatus(context.Background(), "alpha", obj, []patch.Op{
			{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(rev)},
			{
				Kind: patch.OpSet,
				Path: "status/condition/" + work.ConditionScheduled,
				Value: lkal.Record{Fields: []lkal.Field{
					{Key: "state", Value: lkal.Enum("true")},
					{Key: "reason", Value: lkal.String("Reverified")},
				}},
			},
		})
		if err != nil {
			t.Fatalf("concurrent placement PatchStatus: %v", err)
		}

		w.Start()
		w.OnTransition(lifecycle.State{
			Phase:      lifecycle.PhaseRunning,
			Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
		})
		flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 2*time.Second)
		defer cancel()
		if err := w.Close(flushCtx); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if triggered, _ := w.TeardownTriggered(); triggered {
			t.Fatal("transient CAS conflict must not trigger teardown")
		}
		gets, patches := spy.counts()
		if gets != 2 || patches != 2 {
			t.Fatalf("counts: gets=%d patches=%d, want 2 and 2 (initial GET + conflict re-read GET, 1 failed + 1 succeeded PATCH)", gets, patches)
		}
		doc, err := env.client.Get(context.Background(), "alpha", obj, 0)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		st := mustUnitStatus(t, doc)
		if st.Phase != work.PhaseRunning || st.Conditions[work.ConditionScheduled].Reason != "Reverified" {
			t.Fatalf("unexpected converged status: %+v", st)
		}
	})
}

func TestStatusWriterCASBudgetExhaustionFallsBackToRequeueBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env := startWireTestEnv(t, "alpha")
		_, fence := env.createPlacedUnit(t, "alpha", "cas-exp", "node-a", 1, nil, false)
		spy := &interceptStatusClient{inner: env.client}
		spy.onPatch = func(_ context.Context, call int, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error, bool) {
			if call <= 6 {
				return lkal.Record{}, &wire.Error{
					Kind:    wire.KindCasConflict,
					Status:  http.StatusConflict,
					Path:    "meta/revision",
					Message: "revision conflict",
				}, true
			}
			return lkal.Record{}, nil, false
		}
		w, err := newNodeStatusWriter(statusWriterConfig{
			Client:       spy,
			Tenant:       "alpha",
			UnitName:     "cas-exp",
			Fence:        fence,
			OrderedNames: []string{"app"},
			Clock:        node.RealClock(),
			Rand:         sim.NewDetRand(3),
		})
		if err != nil {
			t.Fatalf("newNodeStatusWriter: %v", err)
		}
		if err := w.VerifyInitialFence(context.Background()); err != nil {
			t.Fatalf("VerifyInitialFence: %v", err)
		}
		start := node.RealClock().Now()
		w.Start()
		w.OnTransition(lifecycle.State{
			Phase:      lifecycle.PhaseRunning,
			Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
		})
		flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 10*time.Second)
		defer cancel()
		if err := w.Close(flushCtx); err != nil {
			t.Fatalf("Close: %v", err)
		}
		elapsed := node.RealClock().Now().Sub(start)
		gets, patches := spy.counts()
		if patches != 7 || gets != 7 {
			t.Fatalf("gets=%d patches=%d, want 7 and 7", gets, patches)
		}
		if elapsed < 50*time.Millisecond {
			t.Fatalf("expected bounded backoff elapsed >= 50ms, got %v", elapsed)
		}
	})
}

func TestStatusWriterK502AndTransportIndeterminateReReadWithoutBlindResend(t *testing.T) {
	t.Run("k502_already_applied_avoids_second_patch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "k502-ok", "node-a", 1, nil, false)
			spy := &interceptStatusClient{inner: env.client}
			spy.onPatch = func(ctx context.Context, call int, tenant string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error, bool) {
				if call == 1 {
					// Apply to server, then return K502 indeterminate outcome.
					if _, err := env.client.PatchStatus(ctx, tenant, obj, ops); err != nil {
						t.Errorf("inner PatchStatus: %v", err)
					}
					return lkal.Record{}, &wire.Error{
						Kind:    wire.KindUnavailable,
						Status:  http.StatusServiceUnavailable,
						Code:    ownership.CodeIndeterminateOutcome,
						Message: "indeterminate",
					}, true
				}
				return lkal.Record{}, nil, false
			}
			w, err := newNodeStatusWriter(statusWriterConfig{
				Client:       spy,
				Tenant:       "alpha",
				UnitName:     "k502-ok",
				Fence:        fence,
				OrderedNames: []string{"app"},
				Clock:        node.RealClock(),
				Rand:         sim.NewDetRand(4),
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter: %v", err)
			}
			if err := w.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence: %v", err)
			}
			w.Start()
			w.OnTransition(lifecycle.State{
				Phase:      lifecycle.PhaseRunning,
				Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
			})
			flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 2*time.Second)
			defer cancel()
			if err := w.Close(flushCtx); err != nil {
				t.Fatalf("Close: %v", err)
			}
			gets, patches := spy.counts()
			if gets != 2 || patches != 1 {
				t.Fatalf("gets=%d patches=%d, want 2 GETs (initial+re-read) and 1 PATCH (no blind resend)", gets, patches)
			}
		})
	})

	t.Run("transport_drop_not_applied_rereads_then_patches", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "drop-retry", "node-a", 1, nil, false)
			spy := &interceptStatusClient{inner: env.client}
			spy.onPatch = func(_ context.Context, call int, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error, bool) {
				if call == 1 {
					return lkal.Record{}, io.ErrUnexpectedEOF, true
				}
				return lkal.Record{}, nil, false
			}
			w, err := newNodeStatusWriter(statusWriterConfig{
				Client:       spy,
				Tenant:       "alpha",
				UnitName:     "drop-retry",
				Fence:        fence,
				OrderedNames: []string{"app"},
				Clock:        node.RealClock(),
				Rand:         sim.NewDetRand(5),
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter: %v", err)
			}
			if err := w.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence: %v", err)
			}
			w.Start()
			w.OnTransition(lifecycle.State{
				Phase:      lifecycle.PhaseRunning,
				Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
			})
			flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 2*time.Second)
			defer cancel()
			if err := w.Close(flushCtx); err != nil {
				t.Fatalf("Close: %v", err)
			}
			gets, patches := spy.counts()
			if gets != 2 || patches != 2 {
				t.Fatalf("gets=%d patches=%d, want 2 GETs and 2 PATCHes", gets, patches)
			}
		})
	})

	t.Run("503_without_code_backs_off_then_succeeds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "read-503", "node-a", 1, nil, false)
			spy := &interceptStatusClient{inner: env.client}
			spy.onPatch = func(_ context.Context, call int, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error, bool) {
				if call == 1 {
					return lkal.Record{}, &wire.Error{
						Kind:    wire.KindUnavailable,
						Status:  http.StatusServiceUnavailable,
						Message: "read failed",
					}, true
				}
				return lkal.Record{}, nil, false
			}
			w, err := newNodeStatusWriter(statusWriterConfig{
				Client:       spy,
				Tenant:       "alpha",
				UnitName:     "read-503",
				Fence:        fence,
				OrderedNames: []string{"app"},
				Clock:        node.RealClock(),
				Rand:         sim.NewDetRand(6),
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter: %v", err)
			}
			if err := w.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence: %v", err)
			}
			start := node.RealClock().Now()
			w.Start()
			w.OnTransition(lifecycle.State{
				Phase:      lifecycle.PhaseRunning,
				Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
			})
			flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 2*time.Second)
			defer cancel()
			if err := w.Close(flushCtx); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if elapsed := node.RealClock().Now().Sub(start); elapsed < 10*time.Millisecond {
				t.Fatalf("expected exponential requeue backoff >= 10ms, got %v", elapsed)
			}
			_, patches := spy.counts()
			if patches != 2 {
				t.Fatalf("patches = %d, want 2", patches)
			}
		})
	})
}

func TestStatusWriterDirectWire409KindConflictZeroRetriesAndTeardown(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(t *testing.T, env *wireTestEnv, created lkal.Record) int64
		wantPath string
	}{
		{
			name: "node_reassigned",
			mutate: func(t *testing.T, env *wireTestEnv, created lkal.Record) int64 {
				obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-0"}
				upd, err := env.client.Patch(context.Background(), "alpha", obj, []patch.Op{
					{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(mustMetaInt(t, created, "revision"))},
					{Kind: patch.OpSet, Path: "spec/placement/node", Value: lkal.String("node-b")},
				})
				if err != nil {
					t.Fatalf("reassign node: %v", err)
				}
				return mustMetaInt(t, upd, "revision")
			},
			wantPath: "spec/placement/node",
		},
		{
			name: "epoch_incremented",
			mutate: func(t *testing.T, env *wireTestEnv, created lkal.Record) int64 {
				obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-0"}
				upd, err := env.client.Patch(context.Background(), "alpha", obj, []patch.Op{
					{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(mustMetaInt(t, created, "revision"))},
					{Kind: patch.OpSet, Path: "spec/placement/epoch", Value: lkal.Int(2)},
				})
				if err != nil {
					t.Fatalf("bump epoch: %v", err)
				}
				return mustMetaInt(t, upd, "revision")
			},
			wantPath: "spec/placement/epoch",
		},
		{
			name: "placement_pruned",
			mutate: func(t *testing.T, env *wireTestEnv, created lkal.Record) int64 {
				obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-0"}
				upd, err := env.client.Patch(context.Background(), "alpha", obj, []patch.Op{
					{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(mustMetaInt(t, created, "revision"))},
					{Kind: patch.OpDel, Path: "spec/placement"},
				})
				if err != nil {
					t.Fatalf("prune placement: %v", err)
				}
				return mustMetaInt(t, upd, "revision")
			},
			wantPath: "spec/placement/node",
		},
		{
			name: "uid_replaced_after_delete_recreate",
			mutate: func(t *testing.T, env *wireTestEnv, created lkal.Record) int64 {
				obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-0"}
				if err := env.client.Delete(context.Background(), "alpha", obj, mustMetaInt(t, created, "revision")); err != nil {
					t.Fatalf("delete: %v", err)
				}
				recreated, _ := env.createPlacedUnit(t, "alpha", "u-0", "node-a", 1, nil, false)
				return mustMetaInt(t, recreated, "revision")
			},
			wantPath: "meta/uid",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env := startWireTestEnv(t, "alpha")
				created, fence := env.createPlacedUnit(t, "alpha", "u-0", "node-a", 1, nil, false)
				newRev := tc.mutate(t, env, created)

				// Seed cached doc with server's current meta/revision so OpTest #0 (meta/revision) passes
				// and the real wire.Handler rejects the exact non-revision OpTest with 409 KindConflict.
				seeded := envelope.WithRevision(created, newRev)

				spy := &interceptStatusClient{inner: env.client}
				var teardownCalls atomic.Int32
				var teardownErr error
				var errMu sync.Mutex
				w, err := newNodeStatusWriter(statusWriterConfig{
					Client:       spy,
					Tenant:       "alpha",
					UnitName:     "u-0",
					Fence:        fence,
					OrderedNames: []string{"app"},
					Clock:        node.RealClock(),
					Rand:         sim.NewDetRand(9),
					OnTeardown: func(e error) {
						errMu.Lock()
						teardownErr = e
						errMu.Unlock()
						teardownCalls.Add(1)
					},
				})
				if err != nil {
					t.Fatalf("newNodeStatusWriter: %v", err)
				}
				if err := w.SeedLatest(seeded); err != nil {
					t.Fatalf("SeedLatest: %v", err)
				}
				w.Start()
				w.OnTransition(lifecycle.State{
					Phase:      lifecycle.PhaseRunning,
					Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
				})
				synctest.Wait()

				// Further transitions after fence loss must be ignored with 0 additional RPCs.
				w.OnTransition(lifecycle.State{
					Phase:      lifecycle.PhaseStopped,
					Containers: []lifecycle.ContainerSlot{{HasExited: true, LastExitCode: 0}},
				})
				flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), time.Second)
				defer cancel()
				_ = w.Close(flushCtx)

				gets, patches := spy.counts()
				if gets != 0 || patches != 1 {
					t.Fatalf("gets=%d patches=%d, want 0 GETs and exactly 1 PATCH (0 retries)", gets, patches)
				}
				if teardownCalls.Load() != 1 {
					t.Fatalf("teardownCalls = %d, want 1", teardownCalls.Load())
				}
				errMu.Lock()
				gotErr := teardownErr
				errMu.Unlock()
				var we *wire.Error
				if !errors.As(gotErr, &we) || we.Status != http.StatusConflict || we.Kind != wire.KindConflict || we.Path != tc.wantPath {
					t.Fatalf("teardown err = %v, want *wire.Error(409, conflict, path=%q)", gotErr, tc.wantPath)
				}
			})
		})
	}
}

func TestStatusWriterEndToEndHijackTriggersRunnerLIFOTeardown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env := startWireTestEnv(t, "alpha")
		created, fence := env.createPlacedUnit(t, "alpha", "srv-0", "node-a", 1, nil, true)
		obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "srv-0"}

		f := nodesim.DefaultFaults()
		f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
			return nodesim.TaskScript{RunDuration: 0, TermDelay: 20 * time.Millisecond}
		}
		world := nodesim.NewWorld(node.RealClock(), 2, f)

		runCtx, cancelRun := context.WithCancel(context.Background())
		defer cancelRun()

		spy := &interceptStatusClient{inner: env.client}
		w, err := newNodeStatusWriter(statusWriterConfig{
			Client:       spy,
			Tenant:       "alpha",
			UnitName:     "srv-0",
			Fence:        fence,
			OrderedNames: []string{"app"},
			Clock:        node.RealClock(),
			Rand:         sim.NewDetRand(10),
			OnTeardown: func(_ error) {
				cancelRun()
			},
		})
		if err != nil {
			t.Fatalf("newNodeStatusWriter: %v", err)
		}
		if err := w.VerifyInitialFence(context.Background()); err != nil {
			t.Fatalf("VerifyInitialFence: %v", err)
		}

		// Hijack placement to node-b after initial fence verification (also bumps meta/revision).
		if _, err := env.client.Patch(context.Background(), "alpha", obj, []patch.Op{
			{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(mustMetaInt(t, created, "revision"))},
			{Kind: patch.OpSet, Path: "spec/placement/node", Value: lkal.String("node-b")},
			{Kind: patch.OpSet, Path: "spec/placement/epoch", Value: lkal.Int(2)},
		}); err != nil {
			t.Fatalf("hijack placement: %v", err)
		}

		w.Start()
		runner, err := node.NewRunner(node.RunnerConfig{
			Unit: node.UnitSpec{
				ID:     "srv-0",
				Tenant: "alpha",
				Containers: []node.UnitContainerSpec{
					{Name: "app", Order: 10, Image: "oci.local/app:v1"},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartAlways,
					StopGraceMs:    1000,
					BackoffBaseMs:  100,
					BackoffMaxMs:   1000,
					BackoffResetMs: 5000,
					CNICount:       2,
					ContainerCount: 1,
				},
			},
			Runtime:      world,
			Netns:        world,
			CNI:          world,
			Clock:        node.RealClock(),
			OnTransition: w.OnTransition,
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
		st, _ := runner.Run(runCtx)
		flushCtx, cancelFlush := sim.WithTimeout(context.Background(), node.RealClock(), time.Second)
		defer cancelFlush()
		_ = w.Close(flushCtx)

		if st.Phase != lifecycle.PhaseStopped {
			t.Fatalf("final phase = %s, want stopped after teardown", st.Phase)
		}
		if triggered, terr := w.TeardownTriggered(); !triggered || !errors.Is(terr, work.ErrNodePlacementLost) {
			t.Fatalf("TeardownTriggered = (%v, %v), want (true, ErrNodePlacementLost)", triggered, terr)
		}
		_, patches := spy.counts()
		if patches != 1 {
			t.Fatalf("patches = %d, want 1 (0 PatchStatus retries after fence loss)", patches)
		}
		if err := world.AssertClean(); err != nil {
			t.Fatalf("world not clean after LIFO teardown: %v", err)
		}
		// Hijacked unit status must NOT contain stale node-a execution status.
		after, err := env.client.Get(context.Background(), "alpha", obj, 0)
		if err != nil {
			t.Fatalf("Get after hijack: %v", err)
		}
		afterStatus := mustUnitStatus(t, after)
		if afterStatus.Phase != "" || afterStatus.AssignedNode != "" {
			t.Fatalf("stale node-a status leaked onto hijacked unit: %+v", afterStatus)
		}
	})
}

func TestStatusWriter404And403And422ZeroRetries(t *testing.T) {
	t.Run("404_notFound_zero_retries_and_teardown", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			created, fence := env.createPlacedUnit(t, "alpha", "gone-0", "node-a", 1, nil, false)
			obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "gone-0"}

			spy := &interceptStatusClient{inner: env.client}
			var teardownCount atomic.Int32
			w, err := newNodeStatusWriter(statusWriterConfig{
				Client:       spy,
				Tenant:       "alpha",
				UnitName:     "gone-0",
				Fence:        fence,
				OrderedNames: []string{"app"},
				Clock:        node.RealClock(),
				Rand:         sim.NewDetRand(11),
				OnTeardown:   func(error) { teardownCount.Add(1) },
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter: %v", err)
			}
			if err := w.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence: %v", err)
			}
			if err := env.client.Delete(context.Background(), "alpha", obj, mustMetaInt(t, created, "revision")); err != nil {
				t.Fatalf("delete: %v", err)
			}

			w.Start()
			w.OnTransition(lifecycle.State{
				Phase:      lifecycle.PhaseRunning,
				Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
			})
			synctest.Wait()
			flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), time.Second)
			defer cancel()
			_ = w.Close(flushCtx)

			gets, patches := spy.counts()
			if gets != 1 || patches != 1 {
				t.Fatalf("gets=%d patches=%d, want 1 initial GET and 1 PATCH (0 retries)", gets, patches)
			}
			if teardownCount.Load() != 1 {
				t.Fatalf("teardownCount = %d, want 1", teardownCount.Load())
			}
		})
	})

	nonTeardown := []struct {
		name string
		werr *wire.Error
	}{
		{"403_forbidden", &wire.Error{Kind: wire.KindForbidden, Status: http.StatusForbidden, Message: "forbidden"}},
		{"422_unprocessable", &wire.Error{Kind: wire.KindUnprocessable, Status: http.StatusUnprocessableEntity, Message: "invalid status"}},
		{"422_observed", &wire.Error{Kind: wire.KindObserved, Status: http.StatusUnprocessableEntity, Path: "status/observedGeneration", Message: "regressed"}},
		{"422_pathNotFound", &wire.Error{Kind: wire.KindPathNotFound, Status: http.StatusUnprocessableEntity, Path: "status/lastExitCode", Message: "absent"}},
	}
	for _, tc := range nonTeardown {
		t.Run(tc.name+"_zero_retries_no_teardown", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env := startWireTestEnv(t, "alpha")
				_, fence := env.createPlacedUnit(t, "alpha", "err-0", "node-a", 1, nil, false)
				spy := &interceptStatusClient{inner: env.client}
				spy.onPatch = func(_ context.Context, _ int, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error, bool) {
					return lkal.Record{}, tc.werr, true
				}
				var teardownCount atomic.Int32
				w, err := newNodeStatusWriter(statusWriterConfig{
					Client:       spy,
					Tenant:       "alpha",
					UnitName:     "err-0",
					Fence:        fence,
					OrderedNames: []string{"app"},
					Clock:        node.RealClock(),
					Rand:         sim.NewDetRand(12),
					OnTeardown:   func(error) { teardownCount.Add(1) },
				})
				if err != nil {
					t.Fatalf("newNodeStatusWriter: %v", err)
				}
				if err := w.VerifyInitialFence(context.Background()); err != nil {
					t.Fatalf("VerifyInitialFence: %v", err)
				}
				w.Start()
				w.OnTransition(lifecycle.State{
					Phase:      lifecycle.PhaseRunning,
					Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
				})
				synctest.Wait()
				flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), time.Second)
				defer cancel()
				_ = w.Close(flushCtx)

				gets, patches := spy.counts()
				if gets != 1 || patches != 1 {
					t.Fatalf("gets=%d patches=%d, want 1 initial GET and 1 PATCH (0 retries)", gets, patches)
				}
				if teardownCount.Load() != 0 {
					t.Fatalf("teardownCount = %d, want 0 for %s", teardownCount.Load(), tc.name)
				}
				if halted, herr := w.Halted(); !halted || !errors.Is(herr, tc.werr.Unwrap()) {
					t.Fatalf("Halted = (%v, %v), want (true, %v)", halted, herr, tc.werr)
				}
			})
		})
	}
}

func TestStatusWriter250msCoalescingOverwriteLatestAndTokenBucket(t *testing.T) {
	t.Run("250ms_window_coalesces_intermediate_startup_and_urgent_flushes_immediately", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			containers := make(map[string]work.ContainerSpec, 4)
			names := make([]string, 4)
			for i := range 4 {
				name := fmt.Sprintf("c-%d", i)
				names[i] = name
				containers[name] = work.ContainerSpec{Order: int64(i + 1), Image: "oci.local/c:v1"}
			}
			_, fence := env.createPlacedUnit(t, "alpha", "coal-0", "node-a", 1, containers, false)
			spy := &interceptStatusClient{inner: env.client}
			w, err := newNodeStatusWriter(statusWriterConfig{
				Client:       spy,
				Tenant:       "alpha",
				UnitName:     "coal-0",
				Fence:        fence,
				OrderedNames: names,
				Clock:        node.RealClock(),
				Rand:         sim.NewDetRand(13),
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter: %v", err)
			}
			if err := w.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence: %v", err)
			}
			w.Start()

			slots := make([]lifecycle.ContainerSlot, 4)
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseStarting, DesiredRunning: true, Containers: append([]lifecycle.ContainerSlot(nil), slots...)})
			time.Sleep(100 * time.Millisecond)
			slots[0].TaskCreated, slots[0].TaskRunning = true, true
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseStarting, DesiredRunning: true, Containers: append([]lifecycle.ContainerSlot(nil), slots...)})
			time.Sleep(149 * time.Millisecond)
			slots[1].TaskCreated, slots[1].TaskRunning = true, true
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseStarting, DesiredRunning: true, Containers: append([]lifecycle.ContainerSlot(nil), slots...)})
			synctest.Wait()

			if _, patches := spy.counts(); patches != 0 {
				t.Fatalf("at t=249ms patches = %d, want 0 before 250ms coalesce window", patches)
			}

			// At t=250ms, all three starting transitions flush as a single PatchStatus with c-0 and c-1 running.
			time.Sleep(1 * time.Millisecond)
			synctest.Wait()
			if _, patches := spy.counts(); patches != 1 {
				t.Fatalf("at t=250ms patches = %d, want 1 coalesced patch", patches)
			}
			obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "coal-0"}
			doc, err := env.client.Get(context.Background(), "alpha", obj, 0)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			st := mustUnitStatus(t, doc)
			if st.Containers["c-0"].State != work.ContainerStateRunning || st.Containers["c-1"].State != work.ContainerStateRunning || st.Containers["c-2"].State != work.ContainerStatePending {
				t.Fatalf("unexpected coalesced container statuses: %+v", st.Containers)
			}

			// Start c-2 (non-urgent), then c-3 flipping to PhaseRunning (urgent) -> flushes immediately without waiting 250ms.
			slots[2].TaskCreated, slots[2].TaskRunning = true, true
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseStarting, DesiredRunning: true, Containers: append([]lifecycle.ContainerSlot(nil), slots...)})
			synctest.Wait()
			if _, patches := spy.counts(); patches != 1 {
				t.Fatalf("non-urgent c-2 should wait in window, patches = %d", patches)
			}
			slots[3].TaskCreated, slots[3].TaskRunning = true, true
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseRunning, DesiredRunning: true, Containers: append([]lifecycle.ContainerSlot(nil), slots...)})
			synctest.Wait()
			if _, patches := spy.counts(); patches != 2 {
				t.Fatalf("urgent PhaseRunning should flush immediately, patches = %d", patches)
			}

			flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), time.Second)
			defer cancel()
			if err := w.Close(flushCtx); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	})

	t.Run("overwrite_latest_non_blocking_while_rpc_in_flight", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "slow-0", "node-a", 1, nil, false)
			firstEntered := make(chan struct{})
			releaseFirst := make(chan struct{})
			spy := &interceptStatusClient{inner: env.client}
			spy.onPatch = func(ctx context.Context, call int, tenant string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error, bool) {
				if call == 1 {
					close(firstEntered)
					<-releaseFirst
				}
				return lkal.Record{}, nil, false
			}
			w, err := newNodeStatusWriter(statusWriterConfig{
				Client:          spy,
				Tenant:          "alpha",
				UnitName:        "slow-0",
				Fence:           fence,
				OrderedNames:    []string{"app"},
				Clock:           node.RealClock(),
				Rand:            sim.NewDetRand(14),
				DisableCoalesce: true,
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter: %v", err)
			}
			if err := w.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence: %v", err)
			}
			w.Start()

			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseRunning, Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}}})
			<-firstEntered

			// Enqueue 3 transitions while call #1 is blocked; OnTransition must not block and must keep only the latest.
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseBackoff, RestartCount: 1, HasExited: true, LastExitCode: 1, Containers: []lifecycle.ContainerSlot{{HasExited: true, LastExitCode: 1}}})
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseStarting, RestartCount: 1, Containers: []lifecycle.ContainerSlot{{ContainerCreated: true}}})
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseStopped, RestartCount: 1, HasExited: true, LastExitCode: 0, Containers: []lifecycle.ContainerSlot{{HasExited: true, LastExitCode: 0}}})

			// Stale 5-tuple arriving out of order must be dropped.
			if res := w.enqueueWithSeq(work.NodeStatusSeq{
				UnitUID:           fence.UnitUID,
				PlacementEpoch:    fence.PlacementEpoch,
				RunSpecGeneration: fence.RunSpecGeneration,
				RunnerSeq:         1,
				TransitionSeq:     2,
			}, lifecycle.State{Phase: lifecycle.PhaseRollingBack, Failed: true, Containers: make([]lifecycle.ContainerSlot, 1)}); res != work.NodeStatusEnqueueStale {
				t.Fatalf("stale enqueue result = %v, want Stale", res)
			}

			close(releaseFirst)
			flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), time.Second)
			defer cancel()
			if err := w.Close(flushCtx); err != nil {
				t.Fatalf("Close: %v", err)
			}
			_, patches := spy.counts()
			if patches != 2 {
				t.Fatalf("patches = %d, want 2 (1 in-flight + 1 overwritten latest)", patches)
			}
			doc, err := env.client.Get(context.Background(), "alpha", keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "slow-0"}, 0)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if st := mustUnitStatus(t, doc); st.Phase != work.PhaseSucceeded {
				t.Fatalf("final phase = %q, want succeeded", st.Phase)
			}
		})
	})

	t.Run("token_bucket_rate_limits_patches_deterministically", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fenceA := env.createPlacedUnit(t, "alpha", "rl-a", "node-a", 1, nil, false)
			_, fenceB := env.createPlacedUnit(t, "alpha", "rl-b", "node-a", 1, nil, false)
			// Shared node bucket: burst 1, 1 token per 200ms.
			bucket, err := newStatusTokenBucket(200*time.Millisecond, 1, node.RealClock().Now())
			if err != nil {
				t.Fatalf("newStatusTokenBucket: %v", err)
			}
			var timestamps []time.Duration
			var tsMu sync.Mutex
			start := node.RealClock().Now()
			mkSpy := func() *interceptStatusClient {
				s := &interceptStatusClient{inner: env.client}
				s.onPatch = func(_ context.Context, _ int, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error, bool) {
					tsMu.Lock()
					timestamps = append(timestamps, node.RealClock().Now().Sub(start))
					tsMu.Unlock()
					return lkal.Record{}, nil, false
				}
				return s
			}
			wA, err := newNodeStatusWriter(statusWriterConfig{
				Client:          mkSpy(),
				Tenant:          "alpha",
				UnitName:        "rl-a",
				Fence:           fenceA,
				OrderedNames:    []string{"app"},
				Clock:           node.RealClock(),
				Rand:            sim.NewDetRand(15),
				DisableCoalesce: true,
				RateLimiter:     bucket,
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter A: %v", err)
			}
			wB, err := newNodeStatusWriter(statusWriterConfig{
				Client:          mkSpy(),
				Tenant:          "alpha",
				UnitName:        "rl-b",
				Fence:           fenceB,
				OrderedNames:    []string{"app"},
				Clock:           node.RealClock(),
				Rand:            sim.NewDetRand(16),
				DisableCoalesce: true,
				RateLimiter:     bucket,
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter B: %v", err)
			}
			if err := wA.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence A: %v", err)
			}
			if err := wB.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence B: %v", err)
			}
			wA.Start()
			wB.Start()

			wA.OnTransition(lifecycle.State{Phase: lifecycle.PhaseRunning, Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}}})
			synctest.Wait()
			wB.OnTransition(lifecycle.State{Phase: lifecycle.PhaseRunning, Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}}})
			synctest.Wait()

			tsMu.Lock()
			gotAt0 := len(timestamps)
			tsMu.Unlock()
			if gotAt0 != 1 {
				t.Fatalf("at t=0 patches = %d, want 1 (shared node burst=1)", gotAt0)
			}

			time.Sleep(199 * time.Millisecond)
			synctest.Wait()
			tsMu.Lock()
			gotAt199 := len(timestamps)
			tsMu.Unlock()
			if gotAt199 != 1 {
				t.Fatalf("at t=199ms patches = %d, want 1", gotAt199)
			}

			time.Sleep(1 * time.Millisecond)
			synctest.Wait()
			tsMu.Lock()
			gotAt200 := len(timestamps)
			tsMu.Unlock()
			if gotAt200 != 2 {
				t.Fatalf("at t=200ms patches = %d, want 2", gotAt200)
			}

			flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), time.Second)
			defer cancel()
			if err := wA.Close(flushCtx); err != nil {
				t.Fatalf("Close A: %v", err)
			}
			if err := wB.Close(flushCtx); err != nil {
				t.Fatalf("Close B: %v", err)
			}
		})
	})

	t.Run("stale_observed_generation_suppressed_with_zero_patches", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			created, fence := env.createPlacedUnit(t, "alpha", "gen-0", "node-a", 1, nil, false)
			obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "gen-0"}
			// Bump spec generation to 2 and record observedGeneration = 2.
			upd, err := env.client.Patch(context.Background(), "alpha", obj, []patch.Op{
				{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(mustMetaInt(t, created, "revision"))},
				{Kind: patch.OpSet, Path: "spec/stopGraceMs", Value: lkal.Int(5000)},
			})
			if err != nil {
				t.Fatalf("bump spec gen: %v", err)
			}
			if _, err := env.client.PatchStatus(context.Background(), "alpha", obj, []patch.Op{
				{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(mustMetaInt(t, upd, "revision"))},
				{Kind: patch.OpSet, Path: "status/observedGeneration", Value: lkal.Int(2)},
			}); err != nil {
				t.Fatalf("set observedGeneration=2: %v", err)
			}

			spy := &interceptStatusClient{inner: env.client}
			w, err := newNodeStatusWriter(statusWriterConfig{
				Client:       spy,
				Tenant:       "alpha",
				UnitName:     "gen-0",
				Fence:        fence, // RunSpecGeneration == 1 < observedGeneration == 2
				OrderedNames: []string{"app"},
				Clock:        node.RealClock(),
				Rand:         sim.NewDetRand(17),
			})
			if err != nil {
				t.Fatalf("newNodeStatusWriter: %v", err)
			}
			if err := w.VerifyInitialFence(context.Background()); err != nil {
				t.Fatalf("VerifyInitialFence: %v", err)
			}
			w.Start()
			w.OnTransition(lifecycle.State{Phase: lifecycle.PhaseRunning, Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}}})
			flushCtx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), time.Second)
			defer cancel()
			if err := w.Close(flushCtx); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if _, patches := spy.counts(); patches != 0 {
				t.Fatalf("patches = %d, want 0 when observedGeneration already ahead", patches)
			}
			if st := w.stats(); st.StaleGenDrops != 1 {
				t.Fatalf("StaleGenDrops = %d, want 1", st.StaleGenDrops)
			}
		})
	})
}

func TestValidateControlPlaneURL(t *testing.T) {
	valid := []struct {
		raw  string
		want string
	}{
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"https://127.0.0.1:8443/", "https://127.0.0.1:8443"},
		{"http://127.0.0.1:8080/prefix/", "http://127.0.0.1:8080/prefix"},
	}
	for _, tc := range valid {
		got, err := validateControlPlaneURL(tc.raw)
		if err != nil {
			t.Errorf("validateControlPlaneURL(%q) unexpected error: %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("validateControlPlaneURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	rejected := []string{
		"http://127.0.0.1:8080?",
		"http://127.0.0.1:8080#",
		"http://127.0.0.1:8080?#",
		"http://127.0.0.1:8080/prefix?",
		"http://127.0.0.1:8080/prefix#",
		"http://127.0.0.1:8080?x=1",
		"http://127.0.0.1:8080#frag",
	}
	for _, raw := range rejected {
		if got, err := validateControlPlaneURL(raw); err == nil {
			t.Errorf("validateControlPlaneURL(%q) = %q, want error", raw, got)
		}
	}
}

func TestStatusWriterEnforcesNodeUnitStatusScope(t *testing.T) {
	cases := []struct {
		name      string
		mutateOps func([]patch.Op) []patch.Op
	}{
		{
			name: "set_scheduled_condition",
			mutateOps: func(ops []patch.Op) []patch.Op {
				return append(ops, patch.Op{
					Kind: patch.OpSet,
					Path: "status/condition/" + work.ConditionScheduled,
					Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("false")},
						{Key: "reason", Value: lkal.String("HijackedByNode")},
					}},
				})
			},
		},
		{
			name: "del_scheduled_condition",
			mutateOps: func(ops []patch.Op) []patch.Op {
				return append(ops, patch.Op{
					Kind: patch.OpDel,
					Path: "status/condition/" + work.ConditionScheduled,
				})
			},
		},
		{
			name: "set_evicted_condition",
			mutateOps: func(ops []patch.Op) []patch.Op {
				return append(ops, patch.Op{
					Kind: patch.OpSet,
					Path: "status/condition/" + work.ConditionEvicted,
					Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("true")},
						{Key: "reason", Value: lkal.String("HijackedByNode")},
					}},
				})
			},
		},
		{
			name: "set_spec_placement_node",
			mutateOps: func(ops []patch.Op) []patch.Op {
				return append(ops, patch.Op{
					Kind:  patch.OpSet,
					Path:  "spec/placement/node",
					Value: lkal.String("node-b"),
				})
			},
		},
		{
			name: "optest_only_without_mutation",
			mutateOps: func(ops []patch.Op) []patch.Op {
				return append([]patch.Op(nil), ops[:4]...)
			},
		},
		{
			name: "invalid_optest_path",
			mutateOps: func(ops []patch.Op) []patch.Op {
				return append(ops, patch.Op{
					Kind:  patch.OpTest,
					Path:  "other/field",
					Value: lkal.String("x"),
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run("patch_"+tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env := startWireTestEnv(t, "acme")
				created, fence := env.createPlacedUnit(t, "acme", "web-0", "node-a", 1, nil, true)
				origScheduled := mustUnitStatus(t, created).Conditions[work.ConditionScheduled]
				origEvicted := mustUnitStatus(t, created).Conditions[work.ConditionEvicted]

				limiter, err := newStatusTokenBucket(time.Second, 1, node.RealClock().Now())
				if err != nil {
					t.Fatalf("newStatusTokenBucket: %v", err)
				}
				spy := &interceptStatusClient{inner: env.client}
				var (
					errMu         sync.Mutex
					reportedErr   error
					teardownCalls atomic.Int32
				)
				w, err := newNodeStatusWriter(statusWriterConfig{
					Client:          spy,
					Tenant:          "acme",
					UnitName:        "web-0",
					Fence:           fence,
					OrderedNames:    []string{"app"},
					Clock:           node.RealClock(),
					Rand:            sim.NewDetRand(1),
					DisableCoalesce: true,
					RateLimiter:     limiter,
					OnTeardown:      func(error) { teardownCalls.Add(1) },
					OnError: func(e error) {
						errMu.Lock()
						reportedErr = e
						errMu.Unlock()
					},
				})
				if err != nil {
					t.Fatalf("newNodeStatusWriter: %v", err)
				}
				w.planPatch = func(f work.NodePlacementFence, proj work.NodeStatusProjection, latest lkal.Record) (work.NodeStatusPlan, error) {
					plan, err := work.PlanNodeStatusPatchFromProjection(f, proj, latest)
					if err != nil || plan.Outcome != work.NodeStatusPlanPatch {
						return plan, err
					}
					plan.Ops = tc.mutateOps(plan.Ops)
					return plan, nil
				}

				ctx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 5*time.Second)
				defer cancel()
				if err := w.VerifyInitialFence(ctx); err != nil {
					t.Fatalf("VerifyInitialFence: %v", err)
				}
				w.Start()
				st := lifecycle.InitState(1)
				st.Phase = lifecycle.PhaseRunning
				st.Containers[0].TaskCreated = true
				st.Containers[0].TaskRunning = true
				w.OnTransition(st)
				synctest.Wait()

				// Subsequent transitions after halt must remain ignored with zero wire writes.
				w.OnTransition(lifecycle.State{
					Phase:      lifecycle.PhaseStopped,
					Containers: []lifecycle.ContainerSlot{{HasExited: true, LastExitCode: 0}},
				})
				closeErr := w.Close(ctx)
				if !errors.Is(closeErr, controller.ErrOutOfScope) {
					t.Fatalf("Close err = %v, want ErrOutOfScope", closeErr)
				}
				if halted, herr := w.Halted(); !halted || !errors.Is(herr, controller.ErrOutOfScope) {
					t.Fatalf("Halted = (%v, %v), want (true, ErrOutOfScope)", halted, herr)
				}
				if triggered, _ := w.TeardownTriggered(); triggered || teardownCalls.Load() != 0 {
					t.Fatalf("out-of-scope rejection must not trigger teardown (triggered=%v calls=%d)", triggered, teardownCalls.Load())
				}
				errMu.Lock()
				gotReported := reportedErr
				errMu.Unlock()
				if !errors.Is(gotReported, controller.ErrOutOfScope) {
					t.Fatalf("OnError = %v, want ErrOutOfScope", gotReported)
				}
				gets, patches := spy.counts()
				if gets != 1 || patches != 0 {
					t.Fatalf("wire calls: gets=%d patches=%d, want 1 and 0", gets, patches)
				}
				if st := w.stats(); st.PatchCalls != 0 {
					t.Fatalf("writer stats PatchCalls = %d, want 0", st.PatchCalls)
				}
				if wait := limiter.reserve(node.RealClock().Now()); wait != 0 {
					t.Fatalf("rate limiter token was consumed by rejected op (wait=%v)", wait)
				}

				got, err := env.client.Get(ctx, "acme", keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}, 0)
				if err != nil {
					t.Fatalf("Get: %v", err)
				}
				us := mustUnitStatus(t, got)
				if us.Conditions[work.ConditionScheduled] != origScheduled {
					t.Fatalf("Scheduled overwritten: got %+v, want %+v", us.Conditions[work.ConditionScheduled], origScheduled)
				}
				if us.Conditions[work.ConditionEvicted] != origEvicted {
					t.Fatalf("Evicted overwritten: got %+v, want %+v", us.Conditions[work.ConditionEvicted], origEvicted)
				}
				if us.Phase != "" {
					t.Fatalf("unit phase mutated despite out-of-scope rejection: %+v", us)
				}
			})
		})
	}

	t.Run("get_out_of_scope_refused_before_wire_call", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "acme")
			_, fence := env.createPlacedUnit(t, "acme", "web-0", "node-a", 1, nil, false)

			newWriter := func(spy *interceptStatusClient) *nodeStatusWriter {
				w, err := newNodeStatusWriter(statusWriterConfig{
					Client:          spy,
					Tenant:          "acme",
					UnitName:        "web-0",
					Fence:           fence,
					OrderedNames:    []string{"app"},
					Clock:           node.RealClock(),
					Rand:            sim.NewDetRand(2),
					DisableCoalesce: true,
				})
				if err != nil {
					t.Fatalf("newNodeStatusWriter: %v", err)
				}
				return w
			}

			spy := &interceptStatusClient{inner: env.client}
			w := newWriter(spy)
			w.tenant = "other"
			if err := w.VerifyInitialFence(context.Background()); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("VerifyInitialFence(wrong tenant) = %v, want ErrOutOfScope", err)
			}
			w.Start()
			w.OnTransition(lifecycle.State{
				Phase:      lifecycle.PhaseRunning,
				Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
			})
			ctx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 2*time.Second)
			defer cancel()
			if err := w.Close(ctx); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("Close(reload wrong tenant) = %v, want ErrOutOfScope", err)
			}
			if gets, patches := spy.counts(); gets != 0 || patches != 0 {
				t.Fatalf("wrong tenant wire calls: gets=%d patches=%d, want 0 and 0", gets, patches)
			}

			spyKind := &interceptStatusClient{inner: env.client}
			wKind := newWriter(spyKind)
			wKind.obj.Kind = work.KindWorkload
			if err := wKind.VerifyInitialFence(context.Background()); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("VerifyInitialFence(wrong kind) = %v, want ErrOutOfScope", err)
			}
			if gets, patches := spyKind.counts(); gets != 0 || patches != 0 {
				t.Fatalf("wrong kind wire calls: gets=%d patches=%d, want 0 and 0", gets, patches)
			}
		})
	})

	t.Run("classify_out_of_scope_is_fail_closed", func(t *testing.T) {
		wrapped := fmt.Errorf("scope check: %w", controller.ErrOutOfScope)
		if got := classifyPatchStatusError(wrapped); got != work.NodeStatusActionFailClosed {
			t.Fatalf("classifyPatchStatusError(ErrOutOfScope) = %v, want FailClosed", got)
		}
		if got := classifyGetError(wrapped); got != work.NodeStatusActionFailClosed {
			t.Fatalf("classifyGetError(ErrOutOfScope) = %v, want FailClosed", got)
		}
	})
}
