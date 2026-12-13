package netpol_test

import (
	"context"
	"net/netip"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

func TestEnforcerSerializesConcurrentApplies(t *testing.T) {
	cpAlpha, cerr := netpol.Compile(netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "alpha",
				IntraTenant: netpol.IntraTenantAllow,
				CIDRs:       []netpol.Prefix{mustPrefix(t, "10.40.0.0/24")},
			},
		},
	})
	if cerr != nil {
		t.Fatalf("Compile alpha: %v", cerr)
	}

	cpBoth, cerr := netpol.Compile(netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "alpha",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustPrefix(t, "10.40.0.0/24")},
			},
			{
				Tenant:      "beta",
				IntraTenant: netpol.IntraTenantAllow,
				CIDRs:       []netpol.Prefix{mustPrefix(t, "10.41.0.0/24")},
			},
		},
	})
	if cerr != nil {
		t.Fatalf("Compile both: %v", cerr)
	}

	allowedRanges := hostport.AllowedRanges{"edge": {Min: 8000, Max: 9999}}
	hpBindings := []hostport.HostPortBinding{
		{
			Tenant:        "alpha",
			UnitIP:        netip.MustParseAddr("10.40.0.10"),
			HostIP:        netip.MustParseAddr("127.0.0.1"),
			HostPort:      8080,
			ContainerPort: 80,
			Protocol:      hostport.ProtocolTCP,
		},
	}
	localAddrs := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	hpCfg := netpol.HostPortConfig{
		Bindings:      hpBindings,
		LocalSubnets:  netpol.SingleNodeLocalSubnets(cpBoth),
		AllowedRanges: allowedRanges,
		LocalAddrs:    localAddrs,
	}

	scriptAlpha, err := netpol.RenderNft(cpAlpha)
	if err != nil {
		t.Fatalf("RenderNft alpha: %v", err)
	}
	scriptBothHP, err := netpol.RenderNftWithHostPorts(cpBoth, hpCfg)
	if err != nil {
		t.Fatalf("RenderNftWithHostPorts: %v", err)
	}
	scriptTeardown := netpol.RenderTeardownNft()

	renderState := func(t *testing.T, cp *netpol.CompiledPolicy, bindings []hostport.HostPortBinding) string {
		t.Helper()
		if cp == nil {
			if len(bindings) != 0 {
				t.Fatalf("nil Applied policy with non-empty AppliedHostPorts: %+v", bindings)
			}
			return netpol.RenderTeardownNft()
		}
		if len(bindings) == 0 {
			s, err := netpol.RenderNft(cp)
			if err != nil {
				t.Fatalf("RenderNft(Applied): %v", err)
			}
			return s
		}
		s, err := netpol.RenderNftWithHostPorts(cp, netpol.HostPortConfig{
			Bindings:      bindings,
			LocalSubnets:  netpol.SingleNodeLocalSubnets(cp),
			AllowedRanges: allowedRanges,
			LocalAddrs:    localAddrs,
		})
		if err != nil {
			t.Fatalf("RenderNftWithHostPorts(Applied): %v", err)
		}
		return s
	}

	cases := []struct {
		name          string
		seed          func(context.Context, *netpol.Enforcer) error
		callA         func(context.Context, *netpol.Enforcer) error
		callB         func(context.Context, *netpol.Enforcer) error
		wantScript    string
		wantHostPorts []hostport.HostPortBinding
		wantApplied   bool
	}{
		{
			name: "ApplyCompiled_vs_ApplyCompiledWithHostPorts",
			callA: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.ApplyCompiled(ctx, cpAlpha)
			},
			callB: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.ApplyCompiledWithHostPorts(ctx, cpBoth, hpCfg)
			},
			wantScript:    scriptBothHP,
			wantHostPorts: hpBindings,
			wantApplied:   true,
		},
		{
			name: "ApplyCompiledWithHostPorts_vs_ApplyCompiled",
			callA: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.ApplyCompiledWithHostPorts(ctx, cpBoth, hpCfg)
			},
			callB: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.ApplyCompiled(ctx, cpAlpha)
			},
			wantScript:    scriptAlpha,
			wantHostPorts: nil,
			wantApplied:   true,
		},
		{
			name: "ApplyCompiledWithHostPorts_vs_Teardown",
			callA: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.ApplyCompiledWithHostPorts(ctx, cpBoth, hpCfg)
			},
			callB: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.Teardown(ctx)
			},
			wantScript:    scriptTeardown,
			wantHostPorts: nil,
			wantApplied:   false,
		},
		{
			name: "Teardown_vs_ApplyCompiled",
			seed: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.ApplyCompiledWithHostPorts(ctx, cpBoth, hpCfg)
			},
			callA: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.Teardown(ctx)
			},
			callB: func(ctx context.Context, e *netpol.Enforcer) error {
				return e.ApplyCompiled(ctx, cpAlpha)
			},
			wantScript:    scriptAlpha,
			wantHostPorts: nil,
			wantApplied:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			runner := &netpol.FakeNftRunner{}
			enf, err := netpol.NewEnforcer(runner, sim.NewMemDisk())
			if err != nil {
				t.Fatalf("NewEnforcer: %v", err)
			}

			wantCalls := 2
			if tc.seed != nil {
				if err := tc.seed(ctx, enf); err != nil {
					t.Fatalf("seed: %v", err)
				}
				wantCalls = 3
			}

			var (
				callSeq       atomic.Int32
				inExec        atomic.Int32
				maxConcurrent atomic.Int32
			)
			aEntered := make(chan struct{})
			releaseA := make(chan struct{})
			bEntered := make(chan struct{}, 1)

			runner.OnExec = func(ctx context.Context, script string) error {
				seq := callSeq.Add(1)
				cur := inExec.Add(1)
				for {
					prev := maxConcurrent.Load()
					if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer inExec.Add(-1)

				if seq == 1 {
					close(aEntered)
					<-releaseA
					return nil
				}
				select {
				case bEntered <- struct{}{}:
				default:
				}
				return nil
			}

			aErrCh := make(chan error, 1)
			go func() {
				aErrCh <- tc.callA(ctx, enf)
			}()

			<-aEntered

			// Readers use mu rather than applyMu, so they must complete while call A holds applyMu in ExecBatch.
			_ = enf.Applied()
			_ = enf.AppliedHostPorts()

			bStarted := make(chan struct{})
			bErrCh := make(chan error, 1)
			go func() {
				close(bStarted)
				bErrCh <- tc.callB(ctx, enf)
			}()
			<-bStarted

			// sync.Mutex.Lock is not a durable block in testing/synctest, so yield to let call B reach applyMu or ExecBatch.
			var bReachedEarly bool
			var bErr error
			for range 10000 {
				select {
				case <-bEntered:
					bReachedEarly = true
					bErr = <-bErrCh
				default:
					runtime.Gosched()
				}
				if bReachedEarly {
					break
				}
			}

			close(releaseA)

			if aErr := <-aErrCh; aErr != nil {
				t.Fatalf("call A: %v", aErr)
			}
			if !bReachedEarly {
				bErr = <-bErrCh
			}
			if bErr != nil {
				t.Fatalf("call B: %v", bErr)
			}

			if bReachedEarly {
				t.Errorf("call B reached ExecBatch before call A returned")
			}
			if got := maxConcurrent.Load(); got != 1 {
				t.Errorf("max concurrent ExecBatch calls = %d, want 1", got)
			}
			if got := runner.CallCount(); got != wantCalls {
				t.Errorf("runner CallCount = %d, want %d", got, wantCalls)
			}
			if got := runner.LastScript(); got != tc.wantScript {
				t.Errorf("LastScript did not match call B")
			}

			gotApplied := enf.Applied()
			gotHostPorts := enf.AppliedHostPorts()
			if (gotApplied != nil) != tc.wantApplied {
				t.Errorf("Applied() != nil is %v, want %v", gotApplied != nil, tc.wantApplied)
			}
			if !slices.Equal(gotHostPorts, tc.wantHostPorts) {
				t.Errorf("AppliedHostPorts() = %+v, want %+v", gotHostPorts, tc.wantHostPorts)
			}
			if rendered := renderState(t, gotApplied, gotHostPorts); rendered != runner.LastScript() {
				t.Errorf("recorded Applied()/AppliedHostPorts() state does not match LastScript()")
			}
		})
	}
}
