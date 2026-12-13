package clustersim_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/sim/clustersim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestControllerClusterSim100RunsDeterministicTraceHash(t *testing.T) {
	const seed = uint64(38001)
	goroutinesBefore := runtime.NumGoroutine()
	sc := clustersim.MonotoneEvictK201Scenario()

	runOnce := func(s uint64) *clustersim.EvaluatedRun {
		t.Helper()
		cfg := sc.BuildFaultPhaseConfig(s, sc.DelayMs)
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario:              sc.Name,
			ValidateFrozenDesired: sc.ValidateFrozenDesired,
		})
		if err != nil {
			t.Fatalf("seed %d harness error: %v", s, err)
		}
		if ev.Err != nil {
			t.Fatalf("seed %d evaluation failed: %v", s, ev.Err)
		}
		return ev
	}

	base := runOnce(seed)
	for run := 1; run < 100; run++ {
		got := runOnce(seed)
		if got.Sim.TraceHash != base.Sim.TraceHash {
			t.Fatalf("run %d TraceHash = %s, want %s", run, got.Sim.TraceHash, base.Sim.TraceHash)
		}
		if got.Sim.UntimedSignature != base.Sim.UntimedSignature {
			t.Fatalf("run %d UntimedSignature = %s, want %s", run, got.Sim.UntimedSignature, base.Sim.UntimedSignature)
		}
		if got.Sim.TotalCtrlEvents != base.Sim.TotalCtrlEvents || got.Sim.FinalStoreRev != base.Sim.FinalStoreRev {
			t.Fatalf("run %d counters diverged: events=%d/%d rev=%d/%d",
				run, got.Sim.TotalCtrlEvents, base.Sim.TotalCtrlEvents, got.Sim.FinalStoreRev, base.Sim.FinalStoreRev)
		}
	}

	other := runOnce(seed ^ 0x9e3779b97f4a7c15)
	if other.Sim.TraceHash == base.Sim.TraceHash {
		t.Fatalf("distinct seeds produced identical TraceHash %s", base.Sim.TraceHash)
	}
	if after := runtime.NumGoroutine(); after > goroutinesBefore {
		t.Fatalf("goroutine leak: before=%d after=%d", goroutinesBefore, after)
	}
	t.Logf("scenario=%s seed=%d runs=100 traceHash=%s untimedSig=%s events=%d",
		sc.Name, seed, base.Sim.TraceHash[:16], base.Sim.UntimedSignature[:16], base.Sim.TotalCtrlEvents)
}

func TestControllerClusterSimTraceHashSensitivity(t *testing.T) {
	const seed = uint64(38001)
	sc := clustersim.MonotoneEvictK201Scenario()
	baseCfg := sc.BuildFaultFreeConfig(seed, sc.DelayMs)
	baseRes, err := clustersim.RunControllerSim(baseCfg)
	if err != nil {
		t.Fatalf("baseline failed: %v", err)
	}

	t.Run("DelayBoundChangesTraceHash", func(t *testing.T) {
		alt := sc.BuildFaultFreeConfig(seed, sc.DelayMs+15)
		got, err := clustersim.RunControllerSim(alt)
		if err != nil {
			t.Fatalf("alt delay run failed: %v", err)
		}
		if got.TraceHash == baseRes.TraceHash {
			t.Fatalf("TraceHash insensitive to delay bound D: %s", got.TraceHash)
		}
	})

	t.Run("WrittenPayloadChangesTraceHash", func(t *testing.T) {
		alt := sc.BuildFaultFreeConfig(seed, sc.DelayMs)
		for i := range alt.AdminWrites {
			if alt.AdminWrites[i].Kind == clustersim.AdminUpdateWorkload {
				c := alt.AdminWrites[i].Workload.Template.Containers["main"]
				c.Image = "ghcr.io/example/web:v2b"
				c.Env = map[string]string{"MODE": "wave1", "EXTRA": "1"}
				alt.AdminWrites[i].Workload.Template.Containers["main"] = c
			}
			if alt.AdminWrites[i].Kind == clustersim.AdminCreateWorkload {
				alt.AdminWrites[i].Workload.Replicas = 4
			}
		}
		got, err := clustersim.RunControllerSim(alt)
		if err != nil {
			t.Fatalf("alt payload run failed: %v", err)
		}
		if got.TraceHash == baseRes.TraceHash {
			t.Fatalf("TraceHash insensitive to workload change: %s", got.TraceHash)
		}
	})

	t.Run("DeleteOccurrenceChangesTraceHash", func(t *testing.T) {
		alt := sc.BuildFaultFreeConfig(seed, sc.DelayMs)
		for i := range alt.AdminWrites {
			if alt.AdminWrites[i].Kind == clustersim.AdminUpdateWorkload {
				alt.AdminWrites[i].Workload.Replicas = 3
			}
		}
		got, err := clustersim.RunControllerSim(alt)
		if err != nil {
			t.Fatalf("no-delete run failed: %v", err)
		}
		u2 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-2"}
		if baseRes.ObservedBounds[u2].Deletes == 0 {
			t.Fatalf("expected baseline Delete on web-2, got %+v", baseRes.ObservedBounds)
		}
		if got.ObservedBounds[u2].Deletes != 0 {
			t.Fatalf("expected 0 Deletes on web-2 when replicas stay 3, got %d", got.ObservedBounds[u2].Deletes)
		}
		if got.TraceHash == baseRes.TraceHash {
			t.Fatalf("TraceHash insensitive to Delete occurrence: %s", got.TraceHash)
		}
	})
}

func TestControllerClusterSimUnifiedGateSuite(t *testing.T) {
	start := time.Now()
	seeds, err := sim.ConfigFromEnv(sim.SeedConfig{
		DefaultCount: clustersim.DefaultEvalSeedCount,
		PackagePath:  "./core/sim/clustersim",
	})
	if err != nil {
		t.Fatalf("ConfigFromEnv: %v", err)
	}

	// Verify ADR 0070 selection seed set (100001..100200) is strictly disjoint from evaluation seeds.
	selSet := make(map[uint64]struct{}, clustersim.DefaultSelectionSeedCount)
	for _, s := range clustersim.SelectionSeeds(clustersim.DefaultSelectionSeedCount) {
		selSet[s] = struct{}{}
	}
	for _, s := range seeds {
		if _, overlap := selSet[s]; overlap {
			t.Fatalf("evaluation seed %d overlaps ADR 0070 selection seed set %d..%d",
				s, clustersim.SelectionSeedStart, clustersim.SelectionSeedStart+clustersim.DefaultSelectionSeedCount-1)
		}
	}

	covAgg := clustersim.NewCoverageAggregator()
	covAgg.SetScopeLimitSeedCount(len(seeds))
	var rankAgg clustersim.RankMonitorReport
	var totalIntermediatePlans, totalUnobservedPlans int

	assertPeriodicQuiescence := func(t *testing.T, label string, cfg clustersim.ControllerSimConfig, simRes *clustersim.ControllerSimResult) {
		t.Helper()
		if !simRes.Quiescent {
			t.Fatalf("%s: expected Quiescent=true", label)
		}
		if cfg.NodeTickMs > 0 {
			if simRes.NodeTicksInRecovery < 1 {
				t.Fatalf("%s: expected NodeTicksInRecovery >= 1, got %d", label, simRes.NodeTicksInRecovery)
			}
			if elapsed := simRes.FinalNowMs - simRes.QuietWindowStartMs; elapsed < cfg.NodeTickMs {
				t.Fatalf("%s: quiet window elapsed %dms < 1 node tick period %dms", label, elapsed, cfg.NodeTickMs)
			}
		}
		if !cfg.NoFullResyncPeriodWait && cfg.ResyncInterval >= 0 && !cfg.Mutations.DisableResync {
			iv := cfg.ResyncInterval
			if iv == 0 {
				iv = controller.DefaultResyncInterval
			}
			wantResyncMs := clustersim.DurationToMsCeil(iv)
			if elapsed := simRes.FinalNowMs - simRes.QuietWindowStartMs; elapsed < wantResyncMs {
				t.Fatalf("%s: quiet window elapsed %dms < 1 resync period %dms", label, elapsed, wantResyncMs)
			}
			for _, sp := range cfg.Controllers {
				if simRes.ResyncTicksInRecovery[sp.Name] < 1 {
					t.Fatalf("%s: controller %s had ResyncTicksInRecovery=%d, want >= 1",
						label, sp.Name, simRes.ResyncTicksInRecovery[sp.Name])
				}
			}
		}
	}

	for _, sc := range clustersim.StandardControllerScenarios() {
		scStart := time.Now()
		refBase := sc.BuildReferenceConfig(0)
		scriptBounds := clustersim.ComputeScriptBounds(refBase.AdminWrites)

		// 1. ADR 0063 multi-seed jitter-free reference runs & plan generation + ADR 0074 reference bounds.
		plans, maskRep, refResults, perr := clustersim.GeneratePerturbationPlans(refBase, nil)
		if perr != nil {
			t.Fatalf("scenario %s GeneratePerturbationPlans: %v", sc.Name, perr)
		}
		for _, rr := range refResults {
			if viols := clustersim.CheckJitterFreeBounds(scriptBounds, rr.ObservedBounds); len(viols) > 0 {
				t.Fatalf("scenario %s reference seed %d violated ADR 0074 bounds: %v", sc.Name, rr.Seed, viols)
			}
		}
		var nInter, nUnobs int
		for _, p := range plans {
			switch p.Family {
			case clustersim.PerturbationIntermediate:
				nInter++
			case clustersim.PerturbationUnobserved:
				nUnobs++
			}
		}
		totalIntermediatePlans += nInter
		totalUnobservedPlans += nUnobs
		if sc.ExpectIntermediate && nInter == 0 {
			t.Fatalf("scenario %s generated 0 intermediate perturbation plans", sc.Name)
		}
		if sc.ExpectUnobserved && nUnobs == 0 {
			t.Fatalf("scenario %s generated 0 unobserved perturbation plans", sc.Name)
		}
		covAgg.RegisterPlans(plans)

		// 2. ADR 0063 + ADR 0074 jitter-free execution of every generated perturbation plan.
		jfFiredInter, jfFiredUnobs := 0, 0
		for _, plan := range plans {
			p := plan
			pCfg := sc.BuildReferenceConfig(clustersim.DefaultReferenceSeeds[0])
			pCfg.Plan = &p
			ev, rerr := clustersim.RunEvaluatedControllerSim(pCfg, clustersim.EvalOptions{
				Scenario:              sc.Name + "/jf",
				CheckJitterFreeBounds: true,
				ScriptBounds:          scriptBounds,
				ValidateFrozenDesired: sc.ValidateFrozenDesired,
			})
			if rerr != nil {
				t.Fatalf("scenario %s jitter-free plan %s harness error: %v", sc.Name, p.Name, rerr)
			}
			if ev.Err != nil {
				t.Errorf("scenario %s jitter-free plan %s failed (outcome=%s): %v", sc.Name, p.Name, ev.Outcome, ev.Err)
			}
			rankAgg.Merge(ev.RankReport)
			if ev.Sim.Perturbation.Triggered {
				switch p.Family {
				case clustersim.PerturbationIntermediate:
					jfFiredInter++
				case clustersim.PerturbationUnobserved:
					jfFiredUnobs++
				}
			}
		}

		// 3. ADR 0064 D8: measure R on fault-free [1, D] runs across the evaluation seed set
		// (never from jitter-free reference runs!), deriving Budget = 20 * R.
		// Scenarios whose fault-phase script equals fault-free reuse these runs directly in coverage/rank.
		hasDistinctFaultPhase := sc.Name == "monotone-evict-k201"
		ffTotals := make([]int, 0, len(seeds))
		var maxFF uint64
		for _, seed := range seeds {
			ffCfg := sc.BuildFaultFreeConfig(seed, sc.DelayMs)
			ffCfg.MaxRecoveryEvents = clustersim.DefaultMaxRecoveryEvents
			ev, rerr := clustersim.RunEvaluatedControllerSim(ffCfg, clustersim.EvalOptions{
				Scenario:              sc.Name + "/fault-free",
				ValidateFrozenDesired: sc.ValidateFrozenDesired,
			})
			if rerr != nil {
				t.Fatalf("scenario %s fault-free seed %d error: %v", sc.Name, seed, rerr)
			}
			if ev.Err != nil || ev.Outcome != clustersim.OutcomeConverged {
				t.Fatalf("scenario %s fault-free seed %d failed (outcome=%s): %v", sc.Name, seed, ev.Outcome, ev.Err)
			}
			assertPeriodicQuiescence(t, fmt.Sprintf("%s/ff/seed=%d", sc.Name, seed), ffCfg, ev.Sim)
			if ev.Sim.TotalCtrlEvents > maxFF {
				maxFF = ev.Sim.TotalCtrlEvents
			}
			ffTotals = append(ffTotals, int(ev.Sim.TotalCtrlEvents))
			if !hasDistinctFaultPhase {
				rankAgg.Merge(ev.RankReport)
				covAgg.AddRun(ev.RunCoverage)
			}
		}
		slices.Sort(ffTotals)
		budget := max(int(maxFF)*clustersim.ConvergenceBudgetMultiplier, 1)

		// 4. Fault-phase [1, D] evaluation runs under Budget = 20 * R (with 10x diagnostic replay on BUDGET).
		if hasDistinctFaultPhase {
			for _, seed := range seeds {
				fpCfg := sc.BuildFaultPhaseConfig(seed, sc.DelayMs)
				ev, rerr := clustersim.RunEvaluatedControllerSim(fpCfg, clustersim.EvalOptions{
					Scenario:              sc.Name + "/fault",
					Budget:                budget,
					ReplayOnBudget:        true,
					ValidateFrozenDesired: sc.ValidateFrozenDesired,
				})
				if rerr != nil {
					t.Fatalf("scenario %s fault seed %d error: %v", sc.Name, seed, rerr)
				}
				if ev.Err != nil {
					t.Fatalf("scenario %s fault seed %d failed (outcome=%s replay=%+v): %v\nrerun: %s=%d go test ./core/sim/clustersim -run ^TestControllerClusterSimUnifiedGateSuite$",
						sc.Name, seed, ev.Outcome, ev.Replay, ev.Err, sim.EnvSeed, seed)
				}
				assertPeriodicQuiescence(t, fmt.Sprintf("%s/fp/seed=%d", sc.Name, seed), fpCfg, ev.Sim)
				rankAgg.Merge(ev.RankReport)
				covAgg.AddRun(ev.RunCoverage)
			}
		}

		// 5. Delayed [1, D] perturbation runs under Budget = 20 * R (ADR 0063 D6: judged by 0064 + 0066, not 0074).
		delayedFiredInter, delayedFiredUnobs := 0, 0
		for i, plan := range plans {
			p := plan
			seed := seeds[i%len(seeds)]
			pCfg := sc.BuildFaultFreeConfig(seed, sc.DelayMs)
			pCfg.Plan = &p
			ev, rerr := clustersim.RunEvaluatedControllerSim(pCfg, clustersim.EvalOptions{
				Scenario:              sc.Name + "/perturb",
				Budget:                budget,
				ReplayOnBudget:        true,
				ValidateFrozenDesired: sc.ValidateFrozenDesired,
			})
			if rerr != nil {
				t.Fatalf("scenario %s delayed plan %s seed %d error: %v", sc.Name, p.Name, seed, rerr)
			}
			if ev.Err != nil {
				t.Fatalf("scenario %s delayed plan %s seed %d failed (outcome=%s): %v", sc.Name, p.Name, seed, ev.Outcome, ev.Err)
			}
			rankAgg.Merge(ev.RankReport)
			covAgg.AddRun(ev.RunCoverage)
			if ev.Sim.Perturbation.Triggered {
				switch p.Family {
				case clustersim.PerturbationIntermediate:
					delayedFiredInter++
				case clustersim.PerturbationUnobserved:
					delayedFiredUnobs++
				}
			}
		}

		p95 := ffTotals[(95*len(ffTotals)+99)/100-1]
		p99 := ffTotals[(99*len(ffTotals)+99)/100-1]
		t.Logf("scenario=%-26s D=%dms seeds=%d R=%d (min=%d p95=%d p99=%d) budget(20*R)=%d plans(inter=%d unobs=%d jfFired=%d/%d delFired=%d/%d) masked=%v elapsed=%s",
			sc.Name, sc.DelayMs, len(seeds), maxFF, ffTotals[0], p95, p99, budget,
			nInter, nUnobs, jfFiredInter, jfFiredUnobs, delayedFiredInter, delayedFiredUnobs,
			maskRep.DiscoveredMaskedPaths, time.Since(scStart).Round(time.Millisecond))
	}

	if totalIntermediatePlans == 0 || totalUnobservedPlans == 0 {
		t.Fatalf("both Sieve perturbation families must be non-empty: intermediate=%d unobserved=%d",
			totalIntermediatePlans, totalUnobservedPlans)
	}

	covRep := covAgg.Report()
	// Always print full ADR 0065 & ADR 0066 reports regardless of pass/fail (ADR 0065 D7).
	t.Log("\n" + covRep.Format())
	t.Log("\n" + rankAgg.Format())
	t.Logf("GATE_FAILED_COUNTERS=%v", covRep.FailedCounters)
	cVal := func(id clustersim.CoverageCounterID) int {
		cr, _ := covRep.Counter(id)
		return cr.Observed
	}
	t.Logf("GATE_COUNTS a=%d b=%d c=%d c2=%d d=%d raw_d=%d r1=%d r2=%d e_inter=%d e_unobs=%d list_rereads=%d node_rereads=%d distinct=%d raw=%d elapsed=%s",
		cVal(clustersim.CounterRealCAS),
		cVal(clustersim.CounterSelfConflict),
		cVal(clustersim.CounterStaleFirstRead),
		cVal(clustersim.CounterDepth2StaleCAS),
		cVal(clustersim.CounterRetrySuccess),
		covRep.DistinctRawRetryRuns,
		cVal(clustersim.CounterRequeue),
		cVal(clustersim.CounterRequeueRecovered),
		cVal(clustersim.CounterPerturbIntermediate),
		cVal(clustersim.CounterPerturbUnobserved),
		covRep.LiveListReReads,
		covRep.LiveNodeListReReads,
		covRep.DistinctRuns,
		covRep.RawRuns,
		time.Since(start).Round(time.Millisecond),
	)

	if len(rankAgg.Violations) > 0 {
		t.Fatalf("ADR 0066 specRank violations: %v", rankAgg.Violations[0])
	}
	if !covRep.Passed() {
		t.Fatalf("ADR 0065 sometimes-coverage gate failed on counters %v", covRep.FailedCounters)
	}
}

func TestControllerClusterSimKnownAnswerClassifier(t *testing.T) {
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	casErr := &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "rev mismatch"}
	nonRevEnvErr := &envelope.Error{Kind: envelope.ErrConflict, Path: "spec/template/image", Detail: "field conflict"}
	nonRevPatchErr := &patch.Error{Kind: patch.Conflict, Path: "status/phase", Detail: "phase conflict"}

	assertRouting := func(t *testing.T, sig string, writer string, err error, got clustersim.ConflictClass) {
		t.Helper()
		rec := clustersim.RunCoverageRecord{Signature: sig}
		rec.ObserveWrite(nil, clustersim.WriteObservation{
			Controller:   writer,
			ReconcileKey: "web",
			Object:       uObj,
			Err:          err,
			Injected:     got == clustersim.ConflictInjected,
			Conflict:     got,
		})
		agg := clustersim.NewCoverageAggregator()
		agg.AddRun(rec)
		rep := agg.Report()
		aRes, _ := rep.Counter(clustersim.CounterRealCAS)
		bRes, _ := rep.Counter(clustersim.CounterSelfConflict)
		wantA, wantB, wantEnv, wantInj, wantNonBody := 0, 0, 0, 0, 0
		switch got {
		case clustersim.ConflictRealCAS:
			wantA = 1
		case clustersim.ConflictSelf:
			wantB = 1
		case clustersim.ConflictEnv:
			wantEnv = 1
		case clustersim.ConflictInjected:
			wantInj = 1
		case clustersim.ConflictNonBodyTxn:
			wantNonBody = 1
		}
		if aRes.Observed != wantA || bRes.Observed != wantB ||
			rep.NonGatedEnv != wantEnv || rep.NonGatedInjected != wantInj || rep.NonGatedNonBodyTxn != wantNonBody {
			t.Fatalf("counter routing for %s: got (a=%d b=%d env=%d inj=%d nonBody=%d), want (%d %d %d %d %d)",
				got, aRes.Observed, bRes.Observed, rep.NonGatedEnv, rep.NonGatedInjected, rep.NonGatedNonBodyTxn,
				wantA, wantB, wantEnv, wantInj, wantNonBody)
		}
	}

	t.Run("OtherControllerInIntervalIsRealCAS", func(t *testing.T) {
		l := clustersim.NewWriteLedger()
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 5, Writer: clustersim.ControllerWorkload, IsController: true, Op: "apply"})
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 7, Writer: clustersim.ControllerPlacement, IsController: true, Op: "apply"})
		got := clustersim.ClassifyRejectedWrite(l, clustersim.RejectedWriteInput{
			WriterController: clustersim.ControllerWorkload, Object: uObj, ExpectedRev: 5, RejectStoreRev: 7,
			HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 7, Err: casErr,
		})
		if got != clustersim.ConflictRealCAS {
			t.Fatalf("got %s, want real_cas", got)
		}
		assertRouting(t, "case-1", clustersim.ControllerWorkload, casErr, got)
	})

	t.Run("SelfOnlyInIntervalIsSelf", func(t *testing.T) {
		l := clustersim.NewWriteLedger()
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 5, Writer: clustersim.ControllerWorkload, IsController: true, Op: "apply"})
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 8, Writer: clustersim.ControllerWorkload, IsController: true, Op: "apply"})
		got := clustersim.ClassifyRejectedWrite(l, clustersim.RejectedWriteInput{
			WriterController: clustersim.ControllerWorkload, Object: uObj, ExpectedRev: 5, RejectStoreRev: 8,
			HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 8, Err: casErr,
		})
		if got != clustersim.ConflictSelf {
			t.Fatalf("got %s, want self", got)
		}
		assertRouting(t, "case-2", clustersim.ControllerWorkload, casErr, got)
	})

	t.Run("EnvOnlyInIntervalIsEnv", func(t *testing.T) {
		l := clustersim.NewWriteLedger()
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 6, Writer: clustersim.ActorNode, IsController: false, Op: "patchStatus"})
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 9, Writer: clustersim.ActorAdmin, IsController: false, Op: "apply"})
		got := clustersim.ClassifyRejectedWrite(l, clustersim.RejectedWriteInput{
			WriterController: clustersim.ControllerWorkload, Object: uObj, ExpectedRev: 5, RejectStoreRev: 9,
			HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 9, Err: casErr,
		})
		if got != clustersim.ConflictEnv {
			t.Fatalf("got %s, want env", got)
		}
		assertRouting(t, "case-3", clustersim.ControllerWorkload, casErr, got)
	})

	t.Run("InjectedIsInjected", func(t *testing.T) {
		l := clustersim.NewWriteLedger()
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 7, Writer: clustersim.ControllerPlacement, IsController: true, Op: "apply"})
		got := clustersim.ClassifyRejectedWrite(l, clustersim.RejectedWriteInput{
			WriterController: clustersim.ControllerWorkload, Object: uObj, ExpectedRev: 5, RejectStoreRev: 7,
			Err: casErr, Injected: true,
		})
		if got != clustersim.ConflictInjected {
			t.Fatalf("got %s, want injected", got)
		}
		assertRouting(t, "case-4", clustersim.ControllerWorkload, casErr, got)
	})

	t.Run("DeleteAndRecreateInInterval", func(t *testing.T) {
		l := clustersim.NewWriteLedger()
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 4, Writer: "wl-a", IsController: true, Op: "apply"})
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 6, Writer: clustersim.ActorAdmin, IsController: false, Op: "delete"})
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 9, Writer: "wl-b", IsController: true, Op: "apply"})
		// CreateOnly observed absent at rev 7; recreate at rev 9 by wl-b -> ConflictRealCAS.
		got := clustersim.ClassifyRejectedWrite(l, clustersim.RejectedWriteInput{
			WriterController: "wl-a", Object: uObj, ExpectedRev: 0, ObservedRev: 7, CreateOnly: true,
			RejectStoreRev: 9, HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 9, Err: casErr,
		})
		if got != clustersim.ConflictRealCAS {
			t.Fatalf("CreateOnly after delete+recreate got %s, want real_cas", got)
		}
		assertRouting(t, "case-5a", "wl-a", casErr, got)
		// Versioned write expecting rev 4 rejected after admin delete at 6 -> ConflictRealCAS because wl-b recreated at 9.
		gotVer := clustersim.ClassifyRejectedWrite(l, clustersim.RejectedWriteInput{
			WriterController: "wl-a", Object: uObj, ExpectedRev: 4, RejectStoreRev: 9,
			HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 9, Err: casErr,
		})
		if gotVer != clustersim.ConflictRealCAS {
			t.Fatalf("versioned after delete+recreate got %s, want real_cas", gotVer)
		}
		assertRouting(t, "case-5b", "wl-a", casErr, gotVer)
	})

	t.Run("BothSelfAndOtherInIntervalFavorsRealCAS", func(t *testing.T) {
		l := clustersim.NewWriteLedger()
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 6, Writer: clustersim.ControllerWorkload, IsController: true, Op: "apply"})
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 7, Writer: clustersim.ControllerPlacement, IsController: true, Op: "patchStatus"})
		got := clustersim.ClassifyRejectedWrite(l, clustersim.RejectedWriteInput{
			WriterController: clustersim.ControllerWorkload, Object: uObj, ExpectedRev: 5, RejectStoreRev: 8,
			HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 7, Err: casErr,
		})
		if got != clustersim.ConflictRealCAS {
			t.Fatalf("got %s, want real_cas when both self and other wrote in interval", got)
		}
		assertRouting(t, "case-6", clustersim.ControllerWorkload, casErr, got)
	})

	t.Run("OtherWriteBeforeLastObservationExcluded", func(t *testing.T) {
		l := clustersim.NewWriteLedger()
		// Other controller wrote at rev 5 (== ExpectedRev), NOT inside (5, 8].
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 5, Writer: clustersim.ControllerPlacement, IsController: true, Op: "apply"})
		l.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 8, Writer: clustersim.ControllerWorkload, IsController: true, Op: "apply"})
		got := clustersim.ClassifyRejectedWrite(l, clustersim.RejectedWriteInput{
			WriterController: clustersim.ControllerWorkload, Object: uObj, ExpectedRev: 5, RejectStoreRev: 8,
			HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 8, Err: casErr,
		})
		if got != clustersim.ConflictSelf {
			t.Fatalf("other write at rev==ExpectedRev leaked into interval: got %s, want self", got)
		}
		assertRouting(t, "case-7a", clustersim.ControllerWorkload, casErr, got)
		// CreateOnly with ObservedRev=6 excludes wl-b's earlier write at rev 4.
		l2 := clustersim.NewWriteLedger()
		l2.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 4, Writer: "wl-b", IsController: true, Op: "apply"})
		l2.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 6, Writer: clustersim.ActorAdmin, IsController: false, Op: "delete"})
		l2.Record(clustersim.WriteLedgerEntry{Object: uObj, ModRev: 8, Writer: clustersim.ActorAdmin, IsController: false, Op: "apply"})
		gotCO := clustersim.ClassifyRejectedWrite(l2, clustersim.RejectedWriteInput{
			WriterController: "wl-a", Object: uObj, CreateOnly: true, ObservedRev: 6, RejectStoreRev: 8,
			HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 8, Err: casErr,
		})
		if gotCO != clustersim.ConflictEnv {
			t.Fatalf("CreateOnly leaked pre-ObservedRev write: got %s, want env", gotCO)
		}
		assertRouting(t, "case-7b", "wl-a", casErr, gotCO)
	})

	t.Run("NonBodyTxnFailures", func(t *testing.T) {
		l := clustersim.NewWriteLedger()
		cases := []struct {
			name string
			in   clustersim.RejectedWriteInput
		}{
			{"explicit flag", clustersim.RejectedWriteInput{WriterController: "wl", Object: uObj, Err: casErr, NonBodyTxnFail: true}},
			{"body rev unchanged", clustersim.RejectedWriteInput{WriterController: "wl", Object: uObj, ExpectedRev: 5, RejectStoreRev: 7, HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 5, Err: casErr}},
			{"createOnly body still absent", clustersim.RejectedWriteInput{WriterController: "wl", Object: uObj, CreateOnly: true, RejectStoreRev: 7, HasBodyCheck: true, BodyExists: false, Err: casErr}},
			{"envelope non-revision conflict", clustersim.RejectedWriteInput{WriterController: "wl", Object: uObj, Err: nonRevEnvErr}},
			{"patch non-revision conflict", clustersim.RejectedWriteInput{WriterController: "wl", Object: uObj, Err: nonRevPatchErr}},
		}
		for i, tc := range cases {
			got := clustersim.ClassifyRejectedWrite(l, tc.in)
			if got != clustersim.ConflictNonBodyTxn {
				t.Fatalf("%s: got %s, want non_body_txn", tc.name, got)
			}
			assertRouting(t, fmt.Sprintf("case-8-%d", i), "wl", tc.in.Err, got)
		}
	})

	t.Run("BudgetExhaustedRequeueBreakdownExcludesEnvAndSelf", func(t *testing.T) {
		budgetErr := fmt.Errorf("%w: %w", controller.ErrConflictBudgetExhausted, casErr)

		// Env-only conflict exhausting budget -> Requeues.Other (not BudgetExhaustedRealOrInjected).
		envRec := clustersim.RunCoverageRecord{Signature: "env-budget"}
		envRec.ObserveWrite(nil, clustersim.WriteObservation{
			Controller: clustersim.ControllerWorkload, ReconcileKey: "web", Object: uObj, Err: casErr, Conflict: clustersim.ConflictEnv,
		})
		envRec.ObserveStep(clustersim.StepObservation{
			Controller: clustersim.ControllerWorkload, Key: "web", Err: budgetErr, Requeue: true,
		})
		if envRec.Requeues.BudgetExhaustedRealOrInjected != 0 || envRec.Requeues.Other != 1 || !envRec.HasRequeue {
			t.Fatalf("env budget exhaustion misattributed: %+v HasRequeue=%v", envRec.Requeues, envRec.HasRequeue)
		}

		// Self-only conflict exhausting budget -> Requeues.Other.
		selfRec := clustersim.RunCoverageRecord{Signature: "self-budget"}
		selfRec.ObserveWrite(nil, clustersim.WriteObservation{
			Controller: clustersim.ControllerWorkload, ReconcileKey: "web", Object: uObj, Err: casErr, Conflict: clustersim.ConflictSelf,
		})
		selfRec.ObserveStep(clustersim.StepObservation{
			Controller: clustersim.ControllerWorkload, Key: "web", Err: budgetErr, Requeue: true,
		})
		if selfRec.Requeues.BudgetExhaustedRealOrInjected != 0 || selfRec.Requeues.Other != 1 {
			t.Fatalf("self budget exhaustion misattributed: %+v", selfRec.Requeues)
		}

		// Real CAS exhausting budget -> BudgetExhaustedRealOrInjected & WithRealCAS.
		realRec := clustersim.RunCoverageRecord{Signature: "real-budget"}
		realRec.ObserveWrite(nil, clustersim.WriteObservation{
			Controller: clustersim.ControllerWorkload, ReconcileKey: "web", Object: uObj, Err: casErr, Conflict: clustersim.ConflictRealCAS,
		})
		realRec.ObserveStep(clustersim.StepObservation{
			Controller: clustersim.ControllerWorkload, Key: "web", Err: budgetErr, Requeue: true,
		})
		if realRec.Requeues.BudgetExhaustedRealOrInjected != 1 || realRec.Requeues.BudgetExhaustedWithRealCAS != 1 || realRec.Requeues.Other != 0 {
			t.Fatalf("real CAS budget exhaustion misattributed: %+v", realRec.Requeues)
		}
	})

	t.Run("RankMonitorDecodeErrorRecordsViolationInRecovery", func(t *testing.T) {
		badDoc := lkal.Record{Fields: []lkal.Field{{Key: "meta", Value: lkal.String("invalid")}}}
		mon := clustersim.NewRankMonitor("alpha")
		mon.ObserveWrite(nil, clustersim.WriteObservation{
			Controller:  clustersim.ControllerWorkload,
			Role:        clustersim.RoleWorkload,
			Op:          "apply",
			Object:      uObj,
			IsSpecWrite: true,
			InRecovery:  true,
			BeforeStore: &clustersim.ClusterStoreSnapshot{Rev: 1, Units: []lkal.Record{badDoc}},
			AfterStore:  &clustersim.ClusterStoreSnapshot{Rev: 2, Units: []lkal.Record{}},
		})
		rep := mon.Report()
		if len(rep.Violations) != 1 || rep.Violations[0].Kind != "decode_error" {
			t.Fatalf("expected 1 decode_error violation, got %+v", rep.Violations)
		}
	})

	t.Run("StaleFirstReadCoreFieldsAndSelfExclusion", func(t *testing.T) {
		mkUnitDoc := func(name, img string, rev int64, placedNode string, phase work.Phase) lkal.Record {
			us := singleContainerUnitSpec(lkal.Ref{work.QualifiedWorkload, "web"}, img, nil)
			if placedNode != "" {
				us.Placement = &work.Placement{Node: placedNode, Epoch: 1}
			}
			specRec, _ := work.EncodeUnitSpec(us)
			doc := controller.BuildSpecEnvelope(keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name}, rev, specRec)
			if phase != "" {
				doc.Fields = append(doc.Fields, lkal.Field{
					Key: "status",
					Value: lkal.Record{Fields: []lkal.Field{
						{Key: "phase", Value: lkal.Enum(phase)},
					}},
				})
			}
			return doc
		}

		kk := clustersim.KindKey{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit}
		docV1 := mkUnitDoc("web-0", "img:v1", 2, "", work.PhasePending)
		docV2 := mkUnitDoc("web-0", "img:v2", 3, "", work.PhasePending)
		docPlaced := mkUnitDoc("web-0", "img:v1", 3, "node-0", work.PhasePending)
		docRun := mkUnitDoc("web-0", "img:v1", 3, "node-0", work.PhaseRunning)

		// Self-only template change must NOT be counted as (c).
		hSelf := clustersim.NewStoreHistory()
		hSelf.Record(kk, clustersim.RecordedWatchEvent{
			Event: watchcache.Event{Type: watchcache.EventPut, Rev: 3}, Object: uObj, ModRev: 3,
			Writer: clustersim.ControllerWorkload, IsController: true, BeforeDoc: &docV1, AfterDoc: &docV2,
		})
		obsSelf := clustersim.WriteObservation{
			Controller: clustersim.ControllerWorkload, Role: clustersim.RoleWorkload, RevBefore: 3,
			BeforeStore: &clustersim.ClusterStoreSnapshot{Rev: 3, Units: []lkal.Record{docV2}},
			InitialInputs: clustersim.InputSnapshot{Lists: map[clustersim.KindKey]clustersim.RecordedListInput{
				kk: {Kind: kk, Items: []lkal.Record{docV1}, ReadRev: 2, StoreRevAtRead: 3, FromSnapshot: true},
			}},
		}
		if sw, _ := clustersim.IsStaleFirstReadWrite("alpha", hSelf, obsSelf); sw {
			t.Fatal("self-only diff wrongly counted as (c)")
		}

		// Placement-only change (field not read by ReconcileWorkload) must NOT be counted as (c).
		hUnread := clustersim.NewStoreHistory()
		hUnread.Record(kk, clustersim.RecordedWatchEvent{
			Event: watchcache.Event{Type: watchcache.EventPut, Rev: 3}, Object: uObj, ModRev: 3,
			Writer: clustersim.ControllerPlacement, IsController: true, BeforeDoc: &docV1, AfterDoc: &docPlaced,
		})
		obsUnread := obsSelf
		obsUnread.BeforeStore = &clustersim.ClusterStoreSnapshot{Rev: 3, Units: []lkal.Record{docPlaced}}
		if sw, _ := clustersim.IsStaleFirstReadWrite("alpha", hUnread, obsUnread); sw {
			t.Fatal("unread spec/placement field diff wrongly counted as workload (c)")
		}

		// External phase change by node (read by ReconcileWorkload) IS counted as (c).
		hPhase := clustersim.NewStoreHistory()
		hPhase.Record(kk, clustersim.RecordedWatchEvent{
			Event: watchcache.Event{Type: watchcache.EventPut, Rev: 3}, Object: uObj, ModRev: 3,
			Writer: clustersim.ActorNode, IsController: false, BeforeDoc: &docV1, AfterDoc: &docRun,
		})
		obsPhase := obsSelf
		obsPhase.BeforeStore = &clustersim.ClusterStoreSnapshot{Rev: 3, Units: []lkal.Record{docRun}}
		if sw, sr := clustersim.IsStaleFirstReadWrite("alpha", hPhase, obsPhase); !sw || !sr {
			t.Fatalf("external phase diff expected stale (true, true), got (%v, %v)", sw, sr)
		}

		// Live-store first read (FromSnapshot=false) must NOT be counted as (c).
		obsLive := obsPhase
		obsLive.InitialInputs = clustersim.InputSnapshot{Lists: map[clustersim.KindKey]clustersim.RecordedListInput{
			kk: {Kind: kk, Items: []lkal.Record{docV1}, ReadRev: 2, StoreRevAtRead: 2, FromSnapshot: false},
		}}
		if sw, _ := clustersim.IsStaleFirstReadWrite("alpha", hPhase, obsLive); sw {
			t.Fatal("live-store read (FromSnapshot=false) wrongly counted as (c)")
		}
	})

	t.Run("UntimedSignatureDeduplicatesRuns", func(t *testing.T) {
		evs := []clustersim.UntimedEvent{
			{Controller: "workload", EventKind: "read:get", Target: "work.nayutar/workload/web", ReadClass: "first", Outcome: "ok"},
			{Controller: "workload", EventKind: "write:apply", Target: "work.nayutar/unit/web-0", Outcome: "conflict:real_cas"},
		}
		sig := clustersim.HashUntimedEvents(evs)
		agg := clustersim.NewCoverageAggregator()
		agg.AddRun(clustersim.RunCoverageRecord{Signature: sig, HasRealCAS: true})
		agg.AddRun(clustersim.RunCoverageRecord{Signature: sig, HasRealCAS: true})
		rep := agg.Report()
		if rep.RawRuns != 2 || rep.DistinctRuns != 1 || rep.DistinctRealCASRuns != 1 {
			t.Fatalf("signature dedup failed: raw=%d distinct=%d realCAS=%d, want 2/1/1",
				rep.RawRuns, rep.DistinctRuns, rep.DistinctRealCASRuns)
		}
	})
}

func TestControllerClusterSimInvariantsCatchSabotage(t *testing.T) {
	t.Run("GateI_FlipFlopWriteCycleHitsBudgetAnd10xReplay", func(t *testing.T) {
		cfg := clustersim.ControllerSimConfig{
			Seed:           11,
			Tenant:         "alpha",
			Nodes:          []string{"node-0"},
			MaxDelayMs:     5,
			NodeTickMs:     -1,
			ResyncInterval: -1,
			QuiescenceMs:   20,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
				},
				{
					AtMs: 19, Kind: clustersim.AdminUpdateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v2")},
				},
			},
			Mutations: clustersim.ControllerSimMutations{FlipFlopSpecWrite: true},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario:       "sabotage-flipflop",
			Budget:         40,
			ReplayOnBudget: true,
		})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if ev.Outcome != clustersim.OutcomeBudget || ev.Err == nil {
			t.Fatalf("expected BUDGET failure, got outcome=%s err=%v", ev.Outcome, ev.Err)
		}
		if !ev.Replay.Replayed || ev.Replay.ReplayBudget != 400 || !ev.Replay.WriteCycleCandidate {
			t.Fatalf("expected 10x replay to flag write-cycle candidate, got %+v", ev.Replay)
		}
	})

	t.Run("Budget10xReplayConvergenceStillFails", func(t *testing.T) {
		cfg := clustersim.ControllerSimConfig{
			Seed:           12,
			Tenant:         "alpha",
			Nodes:          []string{"node-0"},
			MaxDelayMs:     5,
			NodeTickMs:     -1,
			ResyncInterval: -1,
			QuiescenceMs:   2,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
				},
			},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario:       "sabotage-tight-budget",
			Budget:         4,
			ReplayOnBudget: true,
		})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if ev.Outcome != clustersim.OutcomeBudget || ev.Err == nil {
			t.Fatalf("expected BUDGET failure even when 10x replay converges, got outcome=%s err=%v", ev.Outcome, ev.Err)
		}
		if !ev.Replay.Replayed || ev.Replay.ReplayOutcome != clustersim.OutcomeConverged || ev.Replay.WriteCycleCandidate {
			t.Fatalf("expected 10x replay convergence finding, got %+v", ev.Replay)
		}
		if !strings.Contains(ev.Err.Error(), "budget/R finding") {
			t.Fatalf("expected budget/R finding diagnostic, got %v", ev.Err)
		}
	})

	t.Run("GateII_WatchOnlyDropUnitMappingStalls", func(t *testing.T) {
		cfg := clustersim.ControllerSimConfig{
			Seed:           21,
			Tenant:         "alpha",
			Nodes:          []string{"node-0"},
			JitterFree:     true,
			NodeTickMs:     100,
			ResyncInterval: -1,
			QuiescenceMs:   80,
			AdminWrites: []clustersim.AdminWrite{
				// Unit created after placement's start (no restart at quiescence).
				{
					AtMs: 5, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
				},
			},
			Mutations: clustersim.ControllerSimMutations{
				DropUnitWatchMapping: true,
				DisableResync:        true,
			},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario: "sabotage-stall-watch-only",
		})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if ev.Outcome != clustersim.OutcomeStall || ev.Err == nil {
			t.Fatalf("expected STALL, got outcome=%s err=%v", ev.Outcome, ev.Err)
		}
		if ev.Sim.NodeTicksInRecovery < 1 || ev.Sim.FinalNowMs-ev.Sim.QuietWindowStartMs < 100 {
			t.Fatalf("expected STALL after 1 full node tick period: ticks=%d start=%d final=%d",
				ev.Sim.NodeTicksInRecovery, ev.Sim.QuietWindowStartMs, ev.Sim.FinalNowMs)
		}
	})

	t.Run("GateII_PeriodicResyncAndNodeTickStallWaitsFullPeriods", func(t *testing.T) {
		const resyncPeriod = 150 * time.Millisecond
		cfg := clustersim.ControllerSimConfig{
			Seed:           22,
			Tenant:         "alpha",
			Nodes:          []string{"node-0"},
			JitterFree:     true,
			NodeTickMs:     100,
			ResyncInterval: resyncPeriod,
			QuiescenceMs:   80,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 5, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
				},
			},
			Mutations: clustersim.ControllerSimMutations{
				DropUnitWatchMapping: true,
				DropUnitResync:       true,
			},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario: "sabotage-stall-periodic",
		})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if ev.Outcome != clustersim.OutcomeStall || ev.Err == nil {
			t.Fatalf("expected STALL with periodic sources enabled, got outcome=%s err=%v", ev.Outcome, ev.Err)
		}
		elapsed := ev.Sim.FinalNowMs - ev.Sim.QuietWindowStartMs
		if elapsed < 150 {
			t.Fatalf("STALL returned before 1 full resync period (150ms): elapsed=%dms (start=%d final=%d)",
				elapsed, ev.Sim.QuietWindowStartMs, ev.Sim.FinalNowMs)
		}
		if ev.Sim.NodeTicksInRecovery < 1 ||
			ev.Sim.ResyncTicksInRecovery[clustersim.ControllerWorkload] < 1 ||
			ev.Sim.ResyncTicksInRecovery[clustersim.ControllerPlacement] < 1 {
			t.Fatalf("expected >=1 tick from every periodic source before STALL: node=%d resync=%+v",
				ev.Sim.NodeTicksInRecovery, ev.Sim.ResyncTicksInRecovery)
		}

		// Positive control: keeping unit resync recovers to CONVERGED.
		recoverCfg := cfg
		recoverCfg.Mutations.DropUnitResync = false
		recEv, err := clustersim.RunEvaluatedControllerSim(recoverCfg, clustersim.EvalOptions{
			Scenario: "control-resync-recovers",
		})
		if err != nil {
			t.Fatalf("control harness error: %v", err)
		}
		if recEv.Outcome != clustersim.OutcomeConverged || recEv.Err != nil {
			t.Fatalf("expected periodic resync to recover to CONVERGED, got outcome=%s err=%v", recEv.Outcome, recEv.Err)
		}
	})

	t.Run("GateII_DefaultWaitsFullResyncPeriodWithoutOptIn", func(t *testing.T) {
		cfg := clustersim.ControllerSimConfig{
			Seed:           23,
			Tenant:         "alpha",
			Nodes:          []string{"node-0"},
			JitterFree:     true,
			NodeTickMs:     -1,
			ResyncInterval: 150 * time.Millisecond,
			QuiescenceMs:   80,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 5, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
				},
			},
			Mutations: clustersim.ControllerSimMutations{
				DropUnitWatchMapping: true,
			},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario: "default-full-resync-wait",
		})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
			t.Fatalf("expected default full resync period wait to recover to CONVERGED, got outcome=%s finalNowMs=%d resyncTicks=%+v err=%v",
				ev.Outcome, ev.Sim.FinalNowMs, ev.Sim.ResyncTicksInRecovery, ev.Err)
		}
		if ev.Sim.ResyncTicksInRecovery[clustersim.ControllerPlacement] < 1 {
			t.Fatalf("expected placement resync tick >= 1, got %+v", ev.Sim.ResyncTicksInRecovery)
		}
		if elapsed := ev.Sim.FinalNowMs - ev.Sim.QuietWindowStartMs; elapsed < 150 {
			t.Fatalf("quiet window elapsed %dms < 150ms resync period", elapsed)
		}
	})

	t.Run("ADR0066_WorkloadSpecRankViolationCaughtWithSnapshots", func(t *testing.T) {
		cfg := clustersim.ControllerSimConfig{
			Seed:           31,
			Tenant:         "alpha",
			Nodes:          []string{"node-0"},
			JitterFree:     true,
			NodeTickMs:     -1,
			ResyncInterval: -1,
			QuiescenceMs:   2,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
				},
			},
			Mutations: clustersim.ControllerSimMutations{WorsenSpecRankInRecovery: true},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario: "sabotage-workload-rank",
		})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if len(ev.RankReport.Violations) == 0 || ev.Err == nil {
			t.Fatalf("expected workload specRank violation, got report=%+v err=%v", ev.RankReport, ev.Err)
		}
		if len(ev.RankReport.Violations[0].VisitedSnapshots) == 0 {
			t.Fatalf("expected visited store snapshots attached for offline Lean triage, got 0")
		}
	})

	t.Run("ADR0066_PlacementSpecRankMonitorsUnownedRogueUnit", func(t *testing.T) {
		cfg := clustersim.ControllerSimConfig{
			Seed:           32,
			Tenant:         "alpha",
			Nodes:          []string{"node-0"},
			Controllers:    []clustersim.ControllerSpec{{Name: clustersim.ControllerPlacement, Role: clustersim.RolePlacement, Tenant: "alpha"}},
			JitterFree:     true,
			NodeTickMs:     -1,
			ResyncInterval: -1,
			QuiescenceMs:   2,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 1, Kind: clustersim.AdminApplyUnit, Name: "rogue-k201", Principal: clustersim.PrincipalRogue,
					Unit: singleContainerUnitSpec(nil, "rogue:v1", nil),
				},
			},
			Mutations: clustersim.ControllerSimMutations{WorsenSpecRankInRecovery: true},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario: "sabotage-placement-rank-unowned",
		})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if len(ev.RankReport.Violations) == 0 || ev.Err == nil {
			t.Fatalf("expected all-units placement specRank violation on unowned rogue-k201, got report=%+v err=%v", ev.RankReport, ev.Err)
		}
		if ev.RankReport.Violations[0].Object.Name != "rogue-k201" {
			t.Fatalf("violation object = %s, want rogue-k201", ev.RankReport.Violations[0].Object.Name)
		}
	})

	t.Run("ADR0074_ExtraDeleteCreateOnRestartCaught", func(t *testing.T) {
		sc := clustersim.RevertingLifecycleScenario()
		refCfg := sc.BuildReferenceConfig(0)
		plans, _, _, err := clustersim.GeneratePerturbationPlans(refCfg, nil)
		if err != nil {
			t.Fatalf("GeneratePerturbationPlans: %v", err)
		}
		var interPlan *clustersim.PerturbationPlan
		for i := range plans {
			if plans[i].Family == clustersim.PerturbationIntermediate && plans[i].Controller == clustersim.ControllerWorkload {
				p := plans[i]
				interPlan = &p
				break
			}
		}
		if interPlan == nil {
			t.Fatal("expected at least one workload intermediate plan")
		}
		pCfg := sc.BuildReferenceConfig(clustersim.DefaultReferenceSeeds[0])
		pCfg.Plan = interPlan
		pCfg.Mutations.ExtraDeleteCreateOnRestart = true
		ev, err := clustersim.RunEvaluatedControllerSim(pCfg, clustersim.EvalOptions{
			Scenario:              "sabotage-0074-bound",
			CheckJitterFreeBounds: true,
		})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if len(ev.BoundViolations) == 0 || ev.Err == nil {
			t.Fatalf("expected ADR 0074 bound violation, got viols=%v err=%v", ev.BoundViolations, ev.Err)
		}
	})

	t.Run("OutOfScopeWriteViolationCaught", func(t *testing.T) {
		cfg := clustersim.ControllerSimConfig{
			Seed:           41,
			Tenant:         "alpha",
			Nodes:          []string{"node-0"},
			JitterFree:     true,
			NodeTickMs:     -1,
			ResyncInterval: -1,
			QuiescenceMs:   50,
			Controllers: []clustersim.ControllerSpec{
				{
					Name:      clustersim.ControllerWorkload,
					Role:      clustersim.RoleWorkload,
					Tenant:    "alpha",
					Scope:     controller.WorkloadControllerScope("alpha"),
					Principal: clustersim.PrincipalWorkload,
					Reconcile: func(ctx context.Context, client *controller.ScopedClient, tenantName, key string) error {
						pRec, _ := work.EncodePlacement(work.Placement{Node: "node-0", Epoch: 1})
						_, _ = client.CheckThenApply(ctx, tenantName, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}, nil,
							func(*lkal.Record) (lkal.Record, bool, error) {
								return lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}, true, nil
							})
						return controller.ExecuteWorkloadReconcile(ctx, client, tenantName, key)
					},
				},
				{Name: clustersim.ControllerPlacement, Role: clustersim.RolePlacement, Tenant: "alpha"},
			},
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
				},
			},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{Scenario: "sabotage-scope"})
		if err != nil {
			t.Fatalf("unexpected harness error: %v", err)
		}
		if ev.ScopeViolations == 0 || ev.Err == nil {
			t.Fatalf("expected scope violation failure, got count=%d err=%v", ev.ScopeViolations, ev.Err)
		}
	})

	t.Run("ADR0132_SkipAbsentWorkloadGCCaughtAndStandaloneSpared", func(t *testing.T) {
		baseCfg := clustersim.ControllerSimConfig{
			Seed:           13201,
			Tenant:         "alpha",
			Nodes:          []string{"node-0", "node-1"},
			JitterFree:     true,
			NodeTickMs:     clustersim.DefaultNodeTickMs,
			ResyncInterval: -1,
			QuiescenceMs:   220,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 2, Template: singleContainerTpl("img:v1")},
				},
				{
					AtMs: 40, Kind: clustersim.AdminApplyUnit, Name: "solo-0",
					Principal: clustersim.PrincipalRogue,
					Unit: work.UnitSpec{
						Containers: map[string]work.ContainerSpec{
							"main": {Order: 10, Image: "solo:v1"},
						},
					},
				},
				{
					AtMs: 200, Kind: clustersim.AdminDeleteWorkload, Name: "web",
				},
			},
		}

		// Control: without sabotage, orphans are collected and standalone solo-0 is spared -> CONVERGED.
		ctrlEv, err := clustersim.RunEvaluatedControllerSim(baseCfg, clustersim.EvalOptions{
			Scenario: "adr0132-control-standalone",
		})
		if err != nil {
			t.Fatalf("control harness error: %v", err)
		}
		if ctrlEv.Outcome != clustersim.OutcomeConverged || ctrlEv.Err != nil {
			t.Fatalf("control failed: outcome=%s err=%v", ctrlEv.Outcome, ctrlEv.Err)
		}
		if len(ctrlEv.Sim.FinalStore.Units) != 1 {
			t.Fatalf("control final units = %d, want 1 (solo-0 only)", len(ctrlEv.Sim.FinalStore.Units))
		}

		// Sabotage: SkipAbsentWorkloadGC leaves orphans behind -> EvaluateConvergencePredicate must return STALL.
		sabCfg := baseCfg
		sabCfg.Mutations.SkipAbsentWorkloadGC = true
		sabEv, err := clustersim.RunEvaluatedControllerSim(sabCfg, clustersim.EvalOptions{
			Scenario: "sabotage-0132-skip-absent-gc",
		})
		if err != nil {
			t.Fatalf("sabotage harness error: %v", err)
		}
		if sabEv.Outcome != clustersim.OutcomeStall || sabEv.Err == nil {
			t.Fatalf("expected STALL with SkipAbsentWorkloadGC=true, got outcome=%s err=%v", sabEv.Outcome, sabEv.Err)
		}
	})
}

func TestControllerClusterSimDelaySweepTieBreakAndDisjointSeeds(t *testing.T) {
	// Verify ADR 0070 selection rule chooses smallest D achieving max distinct signatures,
	// ignoring higher RealCASConflictRuns on other candidates.
	res := clustersim.SweepDelayD(
		[]int64{2, 5, 10, 20},
		[]uint64{100001, 100002, 100003},
		func(delayMs int64, seed uint64) clustersim.DelaySweepSample {
			switch delayMs {
			case 2:
				return clustersim.DelaySweepSample{Signature: "same", HasRealCASConflict: true}
			case 5:
				return clustersim.DelaySweepSample{Signature: fmt.Sprintf("u-%d", seed), HasRealCASConflict: false}
			default:
				return clustersim.DelaySweepSample{Signature: fmt.Sprintf("u-%d", seed), HasRealCASConflict: true}
			}
		},
	)
	if res.ChosenDelayMs != 5 || res.MaxDistinct != 3 {
		t.Fatalf("SweepDelayD chose D=%d (maxDistinct=%d), want D=5 (maxDistinct=3)", res.ChosenDelayMs, res.MaxDistinct)
	}
	if res.Entries[0].RealCASFraction() != 1.0 || res.Entries[1].RealCASFraction() != 0.0 {
		t.Fatalf("unexpected informational RealCASFraction: %+v", res.Entries)
	}

	// Verify exact ADR 0064 D7 scope-limit sentence.
	want := "No write cycle, STALL, or budget exhaustion was observed across 200 seeded runs of the closed recovery phase."
	if got := clustersim.FormatScopeLimitStatement(200); got != want {
		t.Fatalf("FormatScopeLimitStatement(200) = %q, want %q", got, want)
	}
}

type k502PartitionBackend struct {
	controller.Backend
	q               *sim.Queue
	dropResponses   bool
	applyCalls      int
	pruneCalls      int
	applyExactCalls int
	deleteCalls     int
	statusCalls     int
	patchCalls      int
	k502Committed   int
}

func (b *k502PartitionBackend) Apply(ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyCalls++
	res, err := b.Backend.Apply(ctx, tn, p, decl, opts)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-apply-committed", p.Type+":"+p.ID, encodeRecordTrace(decl))
		return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-apply", p.Type+":"+p.ID, strconv.FormatBool(err == nil), encodeRecordTrace(decl))
	return res, err
}

func (b *k502PartitionBackend) Prune(ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.pruneCalls++
	res, err := b.Backend.Prune(ctx, tn, p, decl, opts)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-prune-committed", p.Type+":"+p.ID, encodeRecordTrace(decl))
		return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-prune", p.Type+":"+p.ID, strconv.FormatBool(err == nil), encodeRecordTrace(decl))
	return res, err
}

func (b *k502PartitionBackend) ApplyExact(ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyExactCalls++
	res, err := b.Backend.ApplyExact(ctx, tn, p, decl, opts)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-apply-exact-committed", p.Type+":"+p.ID, encodeRecordTrace(decl))
		return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-apply-exact", p.Type+":"+p.ID, strconv.FormatBool(err == nil), encodeRecordTrace(decl))
	return res, err
}

func (b *k502PartitionBackend) Delete(ctx context.Context, tn string, obj keyspace.Object, rev int64) error {
	b.deleteCalls++
	err := b.Backend.Delete(ctx, tn, obj, rev)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-delete-committed", obj.Name, strconv.FormatInt(rev, 10))
		return &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-delete", obj.Name, strconv.FormatInt(rev, 10), strconv.FormatBool(err == nil))
	return err
}

func (b *k502PartitionBackend) UpdateStatus(ctx context.Context, tn string, cand lkal.Record) (lkal.Record, error) {
	b.statusCalls++
	res, err := b.Backend.UpdateStatus(ctx, tn, cand)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-status-committed", encodeRecordTrace(cand))
		return lkal.Record{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-status", strconv.FormatBool(err == nil), encodeRecordTrace(cand))
	return res, err
}

func (b *k502PartitionBackend) PatchStatus(ctx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	b.patchCalls++
	res, err := b.Backend.PatchStatus(ctx, tn, obj, ops)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-patch-committed", obj.Name, encodePatchOpsTrace(ops))
		return lkal.Record{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-patch", obj.Name, strconv.FormatBool(err == nil), encodePatchOpsTrace(ops))
	return res, err
}

func runCommittedResponseLostK502Sim(seed uint64) (traceHash string, k502Count int, err error) {
	ctx := context.Background()
	const tenantName = "alpha"

	q := sim.NewQueue(seed)
	clk := &ctrlInstantClock{now: sim.DefaultEpoch, q: q}
	root := memstore.New()
	tReg := tenant.NewRegistry(root)
	if err := tReg.Register(ctx, tenantName); err != nil {
		return "", 0, err
	}
	view, err := tReg.View(ctx, tenantName)
	if err != nil {
		return "", 0, err
	}
	objs := resource.NewObjects(view, resource.Config{
		Now:           clk.Now,
		Rand:          sim.RandReader(q.SubRand(10)),
		Tenant:        tenantName,
		Schemas:       work.Schemas(),
		Authorizer:    ctrlAllowAllRefs{},
		ScopeResolver: ctrlScopeResolver,
	})
	nReg := liveness.NewRegistryWithClock(root, clk)
	for i, n := range []string{"node-0", "node-1"} {
		rec, rerr := nReg.Register(ctx, n, []string{"rack-0"}, int64(100+i))
		if rerr != nil {
			return "", 0, rerr
		}
		if out, serr := nReg.SetReady(ctx, rec, int64(200+i)); serr != nil || out != liveness.Committed {
			return "", 0, fmt.Errorf("SetReady(%s): (%v, %v)", n, out, serr)
		}
	}

	baseBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		tenantName: {Objects: objs, Store: view},
	}, nReg, nodehealth.NewRegistryWithClock(root, clk))
	kb := &k502PartitionBackend{Backend: baseBackend, q: q, dropResponses: true}

	wlClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope: controller.WorkloadControllerScope(tenantName), Principal: ctrlWorkload, Backend: kb, Clock: clk, Rand: q.SubRand(20),
	})
	if err != nil {
		return "", 0, err
	}
	plClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope: controller.UnitPlacementControllerScope(tenantName), Principal: ctrlPlacement, Backend: kb, Clock: clk, Rand: q.SubRand(21),
	})
	if err != nil {
		return "", 0, err
	}

	var simErr error
	recordErr := func(e error) {
		if e != nil && simErr == nil {
			simErr = e
		}
	}

	q.ScheduleAt(10, func() {
		spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 2,
			Template: singleContainerTpl("ghcr.io/example/web:v1"),
		})
		_, e := objs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(
			keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}, 0, spec,
		))
		recordErr(e)
	})
	q.ScheduleAt(20, func() {
		beforeApply := kb.applyCalls
		beforeStatus := kb.statusCalls
		recordErr(controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web"))
		if kb.applyCalls-beforeApply != 2 {
			recordErr(fmt.Errorf("K502 workload Apply blind resend: calls=%d, want 2", kb.applyCalls-beforeApply))
		}
		if kb.statusCalls-beforeStatus != 2 {
			recordErr(fmt.Errorf("K502 workload UpdateStatus calls=%d, want 2 (initial + re-evaluated currentUnits=2, then idempotent no-op)", kb.statusCalls-beforeStatus))
		}
	})
	q.ScheduleAt(30, func() {
		for _, uName := range []string{"web-0", "web-1"} {
			beforeApply := kb.applyCalls
			beforePatch := kb.patchCalls
			recordErr(controller.ExecutePlacementReconcile(ctx, plClient, tenantName, uName))
			if kb.applyCalls-beforeApply != 1 || kb.patchCalls-beforePatch != 1 {
				recordErr(fmt.Errorf("K502 placement %s blind resend: apply=%d patch=%d, want 1/1", uName, kb.applyCalls-beforeApply, kb.patchCalls-beforePatch))
			}
		}
	})
	q.ScheduleAt(40, func() {
		cur, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
		if gerr != nil {
			recordErr(gerr)
			return
		}
		spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: singleContainerTpl("ghcr.io/example/web:v2"),
		})
		_, uerr := objs.Update(ctx, ctrlAdmin, controller.BuildSpecEnvelope(
			keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}, controller.EnvelopeRevision(cur), spec,
		))
		recordErr(uerr)
	})
	q.ScheduleAt(50, func() {
		beforeDel := kb.deleteCalls
		recordErr(controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web"))
		if kb.deleteCalls-beforeDel != 1 {
			recordErr(fmt.Errorf("K502 Delete blind resend: calls=%d, want 1", kb.deleteCalls-beforeDel))
		}
	})
	q.ScheduleAt(55, func() {
		u0Doc, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"})
		if gerr != nil {
			recordErr(gerr)
			return
		}
		if _, perr := objs.PatchStatus(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}, []patch.Op{
			{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(u0Doc))},
			{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(work.PhaseRunning)},
		}); perr != nil {
			recordErr(perr)
			return
		}
		beforeStatus := kb.statusCalls
		recordErr(controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web"))
		if kb.statusCalls-beforeStatus != 1 {
			recordErr(fmt.Errorf("K502 pure UpdateStatus blind resend: calls=%d, want 1", kb.statusCalls-beforeStatus))
		}
	})
	q.ScheduleAt(60, func() {
		kb.dropResponses = false
		recordErr(controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web"))
		recordErr(controller.ExecutePlacementReconcile(ctx, plClient, tenantName, "web-0"))
	})

	q.Drain()
	if simErr != nil {
		return "", 0, simErr
	}
	if wlClient.ScopeViolations() != 0 || plClient.ScopeViolations() != 0 {
		return "", 0, fmt.Errorf("scope violations: wl=%d pl=%d", wlClient.ScopeViolations(), plClient.ScopeViolations())
	}
	if kb.k502Committed < 8 {
		return "", 0, fmt.Errorf("expected >= 8 committed-but-response-lost K502 writes, got %d", kb.k502Committed)
	}
	u0Doc, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"})
	if gerr != nil {
		return "", 0, fmt.Errorf("missing web-0: %w", gerr)
	}
	u0, derr := controller.DecodeUnitItem(u0Doc)
	if derr != nil {
		return "", 0, derr
	}
	if u0.Spec.Containers["main"].Image != "ghcr.io/example/web:v2" || u0.Spec.Placement == nil || u0.Spec.Placement.Node != "node-0" ||
		u0.Status.Conditions[work.ConditionScheduled].State != "true" {
		return "", 0, fmt.Errorf("web-0 not converged after K502 partition: %+v", u0)
	}
	if _, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}); !errors.Is(gerr, resource.ErrNotFound) {
		return "", 0, fmt.Errorf("web-1 not deleted after K502 partition: err=%v", gerr)
	}
	wlDoc, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
	if gerr != nil {
		return "", 0, gerr
	}
	wlItem, _ := controller.DecodeWorkloadItem(wlDoc)
	if wlItem.Status.DesiredUnits != 1 || wlItem.Status.CurrentUnits != 1 || wlItem.Status.ObservedGeneration != wlItem.Generation {
		return "", 0, fmt.Errorf("workload status not converged: %+v", wlItem.Status)
	}
	return q.TraceHash(), kb.k502Committed, nil
}

func TestControllerClusterSimCommittedResponseLostK502(t *testing.T) {
	const seed = uint64(51002)
	baseHash, k502Count, err := runCommittedResponseLostK502Sim(seed)
	if err != nil {
		t.Fatalf("K502 committed-response-lost sim failed: %v", err)
	}
	for run := 1; run < 20; run++ {
		h, c, err := runCommittedResponseLostK502Sim(seed)
		if err != nil {
			t.Fatalf("run %d failed: %v", run, err)
		}
		if h != baseHash || c != k502Count {
			t.Fatalf("run %d nondeterministic: hash=%s (want %s) k502=%d (want %d)", run, h, baseHash, c, k502Count)
		}
	}
}

func TestControllerClusterSimContainerRemovalPrunesUnits(t *testing.T) {
	const seed = uint64(89001)
	sc := clustersim.ContainerRemovalPruneScenario()
	runOnce := func() *clustersim.EvaluatedRun {
		cfg := sc.BuildFaultFreeConfig(seed, sc.DelayMs)
		cfg.RetainWriteObservations = true
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario:              sc.Name,
			ValidateFrozenDesired: sc.ValidateFrozenDesired,
		})
		if err != nil {
			t.Fatalf("harness error: %v", err)
		}
		if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
			t.Fatalf("evaluation failed: outcome=%s err=%v", ev.Outcome, ev.Err)
		}
		return ev
	}

	ev1 := runOnce()
	prunedUnits := make(map[string]bool)
	for _, w := range ev1.Sim.Writes {
		if w.Role == clustersim.RoleWorkload && w.Op == "applyExact" && w.Err == nil && w.Object.Kind == work.KindUnit {
			prunedUnits[w.Object.Name] = true
		}
	}
	units := decodeUnitsByName(t, ev1.Sim.FinalStore)
	if len(units) != 2 {
		t.Fatalf("final unit count = %d, want 2", len(units))
	}
	for _, name := range []string{"web-0", "web-1"} {
		if !prunedUnits[name] {
			t.Fatalf("expected workload controller ApplyExact on %s after removing sidecar", name)
		}
		u, ok := units[name]
		if !ok {
			t.Fatalf("missing unit %q", name)
		}
		if len(u.Spec.Containers) != 1 {
			t.Fatalf("%s containers = %+v, want only main", name, u.Spec.Containers)
		}
		if _, hasSidecar := u.Spec.Containers["sidecar"]; hasSidecar {
			t.Fatalf("%s still retains removed sidecar container: %+v", name, u.Spec.Containers)
		}
		mainC, hasMain := u.Spec.Containers["main"]
		if !hasMain || mainC.Image != "ghcr.io/example/web:v1" || mainC.Order != 10 {
			t.Fatalf("%s main container = %+v, want order=10 image=ghcr.io/example/web:v1", name, mainC)
		}
		if u.Spec.Placement == nil || u.Status.Phase != work.PhaseRunning {
			t.Fatalf("%s not placed and running: placement=%+v phase=%q", name, u.Spec.Placement, u.Status.Phase)
		}
	}

	ev2 := runOnce()
	if ev2.Sim.TraceHash != ev1.Sim.TraceHash {
		t.Fatalf("non-deterministic TraceHash: %s != %s", ev2.Sim.TraceHash, ev1.Sim.TraceHash)
	}
}

func TestControllerClusterSimRuntimeClassOnlyChange(t *testing.T) {
	const seed = uint64(89002)
	sc := clustersim.RuntimeClassOnlyChangeScenario()
	runOnce := func() *clustersim.EvaluatedRun {
		cfg := sc.BuildFaultFreeConfig(seed, sc.DelayMs)
		cfg.RetainWriteObservations = true
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario:              sc.Name,
			ValidateFrozenDesired: sc.ValidateFrozenDesired,
		})
		if err != nil {
			t.Fatalf("harness error: %v", err)
		}
		if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
			t.Fatalf("evaluation failed: outcome=%s err=%v", ev.Outcome, ev.Err)
		}
		return ev
	}

	ev1 := runOnce()
	units := decodeUnitsByName(t, ev1.Sim.FinalStore)
	if len(units) != 2 {
		t.Fatalf("final unit count = %d, want 2", len(units))
	}
	for _, name := range []string{"web-0", "web-1"} {
		u, ok := units[name]
		if !ok {
			t.Fatalf("missing unit %q", name)
		}
		if u.Spec.RuntimeClass != "kata" {
			t.Fatalf("%s runtimeClass = %q, want %q", name, u.Spec.RuntimeClass, "kata")
		}
		if len(u.Spec.Containers) != 2 {
			t.Fatalf("%s container count = %d, want 2", name, len(u.Spec.Containers))
		}
		if u.Spec.Containers["main"].Image != "ghcr.io/example/web:v1" || u.Spec.Containers["sidecar"].Image != "ghcr.io/example/proxy:v1" {
			t.Fatalf("%s containers altered during runtimeClass-only change: %+v", name, u.Spec.Containers)
		}
		if u.Spec.Placement == nil || u.Status.Phase != work.PhaseRunning {
			t.Fatalf("%s not placed and running: placement=%+v phase=%q", name, u.Spec.Placement, u.Status.Phase)
		}
	}

	ev2 := runOnce()
	if ev2.Sim.TraceHash != ev1.Sim.TraceHash {
		t.Fatalf("non-deterministic TraceHash: %s != %s", ev2.Sim.TraceHash, ev1.Sim.TraceHash)
	}
}
