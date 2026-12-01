//go:build drt && etcd

package etcddrt

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/drt"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore/etcdtest"
	"github.com/Kaikei-e/Nayutar/core/store/storetest"
)

type shardOutcome struct {
	steps    int
	versions []string
	err      error
}

func runStoreCaseWithTimeout(parent context.Context, tc drt.StoreCase, s store.Store) (drt.StoreResult, error) {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	return drt.RunStoreCase(ctx, tc, s)
}

func advanceBaseRev(parent context.Context, inner store.Store) (store.Rev, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	_, base, err := inner.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/drt/base"}})
	return base, err
}

func TestEtcdStoreMatchesLeanModel(t *testing.T) {
	cfg, err := drt.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	shards, err := ParseShardCount(os.Getenv(ShardsEnv), cfg.Cases)
	if err != nil {
		t.Fatal(err)
	}

	rng := rand.New(rand.NewPCG(cfg.Seed, drt.StoreSeedStream))
	cases := drt.GenerateStoreCases(rng, cfg.Cases)
	encoded, leanLines, leanResults, err := drt.RunStoreModel(cases)
	if err != nil {
		t.Fatal(err)
	}

	ranges := ShardRanges(len(cases), shards)
	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags \"drt etcd\" -run '^TestEtcdStoreMatchesLeanModel$' ./core/drt/etcddrt", cfg.Seed, cfg.Cases)

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	outcomes := make([]shardOutcome, len(ranges))
	var wg sync.WaitGroup
	for shardIdx, r := range ranges {
		wg.Add(1)
		go func(shard int, bounds [2]int) {
			defer wg.Done()
			if runCtx.Err() != nil {
				return
			}
			// Each worker owns an independent three-member cluster so storetest.Scope
			// preserves strict per-case revision monotonicity without cross-worker interference.
			cluster, err := etcdtest.Start()
			if err != nil {
				outcomes[shard].err = fmt.Errorf("shard %d: start etcd cluster: %w", shard, err)
				cancelRun()
				return
			}
			defer cluster.Stop()

			verCtx, verCancel := context.WithTimeout(runCtx, 10*time.Second)
			versions, err := cluster.Versions(verCtx)
			verCancel()
			if err != nil {
				if runCtx.Err() != nil {
					return
				}
				outcomes[shard].err = fmt.Errorf("shard %d: read cluster versions: %w", shard, err)
				cancelRun()
				return
			}
			if len(versions) != etcdtest.Members {
				outcomes[shard].err = fmt.Errorf("shard %d: got %d member versions, want %d", shard, len(versions), etcdtest.Members)
				cancelRun()
				return
			}
			for i, version := range versions {
				if !strings.HasPrefix(version, "3.6.") {
					outcomes[shard].err = fmt.Errorf("shard %d: member %d version = %s, want 3.6.x", shard, i, version)
					cancelRun()
					return
				}
			}
			outcomes[shard].versions = versions

			client, err := cluster.Client()
			if err != nil {
				outcomes[shard].err = fmt.Errorf("shard %d: create etcd client: %w", shard, err)
				cancelRun()
				return
			}
			defer func() { _ = client.Close() }()
			inner := etcdstore.New(client)

			steps := 0
			for i := bounds[0]; i < bounds[1]; i++ {
				if runCtx.Err() != nil {
					return
				}
				tc := cases[i]
				base, err := advanceBaseRev(runCtx, inner)
				if err != nil {
					if runCtx.Err() != nil {
						return
					}
					outcomes[shard].err = fmt.Errorf("shard %d id=%d: set the base revision: %w", shard, tc.ID, err)
					cancelRun()
					return
				}
				scoped := storetest.Scope(inner, fmt.Sprintf("/drt/case/%d/", tc.ID), base-1)
				goRes, err := runStoreCaseWithTimeout(runCtx, tc, scoped)
				if err != nil {
					if runCtx.Err() != nil {
						return
					}
					outcomes[shard].err = fmt.Errorf("shard %d seed=%d id=%d store error: %w\ncase: %s\nlean: %s\nreproduce: %s",
						shard, cfg.Seed, tc.ID, err, encoded[i], leanLines[i], repro)
					cancelRun()
					return
				}
				if diff := drt.CompareStoreResult(leanResults[i], goRes); diff != "" {
					goJSON, marshalErr := json.Marshal(goRes)
					if marshalErr != nil {
						outcomes[shard].err = fmt.Errorf("shard %d seed=%d id=%d marshal go result: %w", shard, cfg.Seed, tc.ID, marshalErr)
						cancelRun()
						return
					}
					outcomes[shard].err = fmt.Errorf("shard %d seed=%d id=%d mismatch (%s)\ncase: %s\nlean: %s\ngo:   %s\nreproduce: %s",
						shard, cfg.Seed, tc.ID, diff, encoded[i], leanLines[i], goJSON, repro)
					cancelRun()
					return
				}
				steps += len(tc.Ops)
			}
			outcomes[shard].steps = steps
		}(shardIdx, r)
	}
	wg.Wait()

	totalSteps := 0
	for _, out := range outcomes {
		if out.err != nil {
			t.Fatal(out.err)
		}
		totalSteps += out.steps
	}
	if totalSteps == 0 {
		t.Fatal("zero ops exercised across all cases")
	}
	t.Logf("compared %d cases and %d steps across %d etcd clusters (seed=%d, versions=%v)", len(cases), totalSteps, len(ranges), cfg.Seed, outcomes[0].versions)
}
