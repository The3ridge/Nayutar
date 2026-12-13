package ownership_test

import (
	"fmt"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
)

func buildLabelBenchFixture(n int) (oldDoc, nextDoc, declDoc lkal.Record, oldState ownership.State) {
	alice := ownership.ActorID("User:alice")
	bob := ownership.ActorID("User:bob")

	existing := n / 2
	added := n - existing

	oldLabels := make([]lkal.Field, 0, existing)
	nextLabels := make([]lkal.Field, 0, n)
	declLabels := make([]lkal.Field, 0, added+existing/4+1)

	oldState = ownership.NewState(alice)
	for i := range existing {
		key := fmt.Sprintf("existing-%04d", i)
		val := lkal.String(fmt.Sprintf("v-%04d", i))
		f := lkal.Field{Key: key, Value: val}
		oldLabels = append(oldLabels, f)
		nextLabels = append(nextLabels, f)

		owner := alice
		if i%2 == 1 {
			owner = bob
			if i%4 == 1 {
				declLabels = append(declLabels, f)
			}
		}
		oldState.Set(ownership.Path{"meta", "labels", key}, ownership.Entry{
			State:  ownership.StateOwned,
			Owner:  owner,
			Origin: ownership.OriginCreated,
		})
	}

	for i := range added {
		key := fmt.Sprintf("added-%04d", i)
		val := lkal.String(fmt.Sprintf("new-%04d", i))
		f := lkal.Field{Key: key, Value: val}
		nextLabels = append(nextLabels, f)
		declLabels = append(declLabels, f)
	}

	emptySpec := lkal.Record{}
	oldDoc = objDoc("web", &lkal.Record{Fields: oldLabels}, &emptySpec)
	nextDoc = objDoc("web", &lkal.Record{Fields: nextLabels}, &emptySpec)
	declDoc = objDoc("web", &lkal.Record{Fields: declLabels}, &emptySpec)
	return oldDoc, nextDoc, declDoc, oldState
}

func BenchmarkCheckUpdateLabels(b *testing.B) {
	bob := ownership.ActorID("User:bob")
	sc := ownership.RootScope(ownership.PermRegular)

	for _, n := range []int{250, 500, 1000, 2000} {
		oldDoc, nextDoc, _, oldState := buildLabelBenchFixture(n)
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				st, err := ownership.CheckUpdate(bob, sc, oldDoc, oldState, nextDoc)
				if err != nil {
					b.Fatalf("CheckUpdate failed: %v", err)
				}
				if len(st.Entries) != n {
					b.Fatalf("entries = %d, want %d", len(st.Entries), n)
				}
			}
		})
	}
}

func BenchmarkPlanApplyLabels(b *testing.B) {
	bob := ownership.ActorID("User:bob")
	sc := ownership.RootScope(ownership.PermRegular)

	for _, n := range []int{250, 500, 1000, 2000} {
		oldDoc, _, declDoc, oldState := buildLabelBenchFixture(n)
		in := ownership.PlanInput{
			Object:          testObj,
			Actor:           bob,
			Scope:           sc,
			CurrentDoc:      oldDoc,
			CurrentState:    oldState,
			CurrentOwnerRev: 1,
			Declaration:     declDoc,
		}
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				res, err := ownership.PlanApply(in)
				if err != nil {
					b.Fatalf("PlanApply failed: %v", err)
				}
				if res.Blocked {
					b.Fatalf("PlanApply unexpectedly blocked: %v", res.Err())
				}
			}
		})
	}
}
