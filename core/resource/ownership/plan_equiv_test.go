package ownership

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

func referenceRunPlan(in PlanInput, mode Mode) (PlanResult, error) {
	if err := ValidateActorID(in.Actor); err != nil {
		return PlanResult{}, err
	}
	if err := in.Scope.Validate(); err != nil {
		return PlanResult{}, err
	}
	if err := in.CurrentState.Validate(); err != nil {
		return PlanResult{}, err
	}
	if in.CurrentOwnerRev < 0 || in.ExpectedOwnerRev < 0 {
		return PlanResult{}, newError(CodeInvalidInput, nil, "ownerRevision must be >= 0", "")
	}
	if in.ExpectedOwnerRev != 0 && in.ExpectedOwnerRev != in.CurrentOwnerRev {
		return PlanResult{}, newError(CodeOwnershipConflict, nil, fmt.Sprintf("ownerRevision mismatch: expected %d, current %d", in.ExpectedOwnerRev, in.CurrentOwnerRev), "run explain to obtain the current ownerRevision")
	}
	if in.Expect != "" {
		if err := VerifyDocConditionToken(in.Expect, in.Object, in.CurrentDoc); err != nil {
			return PlanResult{}, err
		}
	}
	declLeaves, err := ProjectDeclaration(in.Declaration, false)
	if err != nil {
		return PlanResult{}, err
	}

	evalMap := make(map[string]Path, len(declLeaves)+len(in.CurrentState.Entries))
	for k, lf := range declLeaves {
		evalMap[k] = lf.Path
	}
	sigmaAPaths := make([]Path, 0)
	foreignPaths := make([]Path, 0)
	for _, p := range in.CurrentState.SortedPaths() {
		e, _ := in.CurrentState.Get(p)
		if e.State != StateOwned {
			continue
		}
		if e.Owner == in.Actor {
			sigmaAPaths = append(sigmaAPaths, p)
			evalMap[p.String()] = p
		} else {
			foreignPaths = append(foreignPaths, p)
		}
	}
	evalPaths := make([]Path, 0, len(evalMap))
	for _, p := range evalMap {
		evalPaths = append(evalPaths, p)
	}
	slices.SortFunc(evalPaths, func(a, b Path) int { return a.Compare(b) })

	declPaths := sortedLeafPaths(declLeaves)
	planned := make([]PathPlan, 0, len(evalPaths))
	for _, p := range evalPaths {
		key := p.String()
		leaf, isDecl := declLeaves[key]
		obs, ancs := InspectDocPath(in.CurrentDoc, p)
		curEntry, hasEntry := in.CurrentState.Get(p)

		var fOverlaps []Path
		var selfRetCreated, selfRetModified []Path
		var declOverlap Path
		if isDecl {
			for _, fp := range foreignPaths {
				if fp.Overlaps(p) {
					fOverlaps = append(fOverlaps, fp)
				}
			}
			for _, sp := range sigmaAPaths {
				if !sp.Equal(p) && sp.Overlaps(p) {
					se, _ := in.CurrentState.Get(sp)
					if se.Origin == OriginCreated {
						selfRetCreated = append(selfRetCreated, sp)
					} else {
						selfRetModified = append(selfRetModified, sp)
					}
				}
			}
		} else {
			for _, dp := range declPaths {
				if !dp.Equal(p) && dp.Overlaps(p) {
					declOverlap = dp
					break
				}
			}
		}

		cp := ClassifyPath(PathInput{
			Path:                  p,
			Actor:                 in.Actor,
			Declared:              isDecl,
			Desired:               leaf.Value,
			Observed:              obs,
			Ancestors:             ancs,
			Entry:                 curEntry,
			HasEntry:              hasEntry,
			ForeignOverlaps:       fOverlaps,
			SelfRetiredCreated:    selfRetCreated,
			SelfRetiredModified:   selfRetModified,
			DeclaredOverlapTarget: declOverlap,
		})
		sp := SelectModeForPath(cp, mode)
		ap := AuthorizePath(sp, in.Scope)
		planned = append(planned, ap)
	}

	gate := GateBatch(planned)
	res := PlanResult{
		Mode:        mode,
		Blocked:     gate.Blocked,
		NextDoc:     cloneRecord(in.CurrentDoc),
		NextState:   in.CurrentState.Clone(),
		Gate:        gate,
		Diagnostics: gate.Diagnostics,
	}
	if gate.Blocked {
		return res, nil
	}

	nextDoc := cloneRecord(in.CurrentDoc)
	nextState := in.CurrentState.Clone()
	for _, pp := range gate.Paths {
		if pp.Decision != DecisionAuthorized {
			continue
		}
		switch pp.Action {
		case ActionSet:
			updated, err := referenceSetLeafInDoc(nextDoc, pp.Path, pp.Desired)
			if err != nil {
				return PlanResult{}, err
			}
			nextDoc = updated
			nextState.Set(pp.Path, *pp.After)
		case ActionAdoptModified:
			nextState.Set(pp.Path, *pp.After)
		}
	}
	for _, pp := range gate.Paths {
		if pp.Decision != DecisionAuthorized {
			continue
		}
		switch pp.Action {
		case ActionDelete:
			nextState.Delete(pp.Path)
			updated, _ := deleteLeafPruneInDoc(nextDoc, pp.Path, &nextState)
			nextDoc = updated
		case ActionUnmanage:
			if pp.After == nil {
				nextState.Delete(pp.Path)
			} else {
				nextState.Set(pp.Path, *pp.After)
			}
		case ActionClearRecord:
			nextState.Delete(pp.Path)
		}
	}

	res.NextDoc = nextDoc
	res.NextState = nextState
	res.EnvChanged = !lkal.Equal(in.CurrentDoc, nextDoc)
	res.OwnChanged = !in.CurrentState.Equal(nextState)
	return res, nil
}

func referenceSetLeafInDoc(doc lkal.Record, p Path, v lkal.Value) (lkal.Record, error) {
	return referenceSetAtRec(doc, p, cloneValue(v), p)
}

func referenceSetAtRec(rec lkal.Record, segs []string, val lkal.Value, full Path) (lkal.Record, error) {
	k := segs[0]
	if len(segs) == 1 {
		return upsertField(rec, k, val), nil
	}
	existing, found := findField(rec, k)
	if !found {
		sub, err := referenceSetAtRec(lkal.Record{}, segs[1:], val, full)
		if err != nil {
			return lkal.Record{}, err
		}
		return upsertField(rec, k, sub), nil
	}
	subRec, isRec := existing.(lkal.Record)
	if !isRec {
		return lkal.Record{}, newError(CodeStructureConflict, full, fmt.Sprintf("ancestor %q is not a record", k), "")
	}
	sub, err := referenceSetAtRec(subRec, segs[1:], val, full)
	if err != nil {
		return lkal.Record{}, err
	}
	return upsertField(rec, k, sub), nil
}

func referenceCheckImperative(actor ActorID, sc Scope, oldDoc lkal.Record, oldState State, nextRawDoc lkal.Record) (State, error) {
	if err := ValidateActorID(actor); err != nil {
		return State{}, err
	}
	if err := sc.Validate(); err != nil {
		return State{}, err
	}
	if err := oldState.Validate(); err != nil {
		return State{}, err
	}
	oldLeaves, err := ProjectEntranceSpec(oldDoc)
	if err != nil {
		return State{}, err
	}
	nextLeaves, err := ProjectEntranceSpec(nextRawDoc)
	if err != nil {
		return State{}, err
	}

	nextState := oldState.Clone()
	var diags []Diagnostic

	for _, p := range sortedLeafPaths(nextLeaves) {
		key := p.String()
		nextVal := nextLeaves[key].Value
		oldLeaf, existed := oldLeaves[key]
		if existed && lkal.Equal(oldLeaf.Value, nextVal) {
			continue
		}
		if existed {
			cur, hasCur := oldState.Get(p)
			switch {
			case hasCur && cur.State == StateOwned && cur.Owner != actor:
				diags = append(diags, Diagnostic{
					Code:       CodeOwnershipConflict,
					Path:       p.Clone(),
					Reason:     fmt.Sprintf("path %s is owned by %q", p.String(), cur.Owner),
					NextAction: "coordinate ownership release with current owner",
				})
			case !hasCur || cur.State == StateUnowned:
				diags = append(diags, Diagnostic{
					Code:       CodeUnownedValueConflict,
					Path:       p.Clone(),
					Reason:     fmt.Sprintf("unowned path %s cannot be overwritten without adopt", p.String()),
					NextAction: "adopt -> update",
				})
			case cur.State == StateDefaulted:
				if d := sc.authorizePerm(p, ActionSet, RequiredPerms(ActionSet)); d != nil {
					diags = append(diags, *d)
				} else {
					nextState.Set(p, Entry{State: StateOwned, Owner: actor, Origin: OriginCreated})
				}
			default:
				if d := sc.authorizePerm(p, ActionSet, RequiredPerms(ActionSet)); d != nil {
					diags = append(diags, *d)
				} else {
					nextState.Set(p, Entry{State: StateOwned, Owner: actor, Origin: cur.Origin})
				}
			}
			continue
		}

		blocked := false
		addedOrigin := OriginCreated
		for _, op := range oldState.SortedPaths() {
			if !op.Overlaps(p) {
				continue
			}
			oe, _ := oldState.Get(op)
			switch oe.State {
			case StateOwned:
				if oe.Owner != actor {
					diags = append(diags, Diagnostic{
						Code:       CodeOwnershipConflict,
						Path:       p.Clone(),
						Reason:     fmt.Sprintf("path %s overlaps foreign-owned path %s", p.String(), op.String()),
						NextAction: "coordinate ownership release with current owner",
					})
					blocked = true
				} else if op.Equal(p) {
					addedOrigin = oe.Origin
				} else if _, inOld := oldLeaves[op.String()]; !inOld {
					if oe.Origin == OriginCreated {
						diags = append(diags, Diagnostic{
							Code:       CodeMigrationRequired,
							Path:       p.Clone(),
							Reason:     fmt.Sprintf("path %s overlaps retired created path %s", p.String(), op.String()),
							NextAction: "release -> migrate -> update",
						})
					} else {
						diags = append(diags, Diagnostic{
							Code:       CodeOwnershipConflict,
							Path:       p.Clone(),
							Reason:     fmt.Sprintf("path %s overlaps retired modified path %s", p.String(), op.String()),
							NextAction: "release overlapping path before update",
						})
					}
					blocked = true
				}
			case StateUnowned:
				diags = append(diags, Diagnostic{
					Code:       CodeUnownedValueConflict,
					Path:       p.Clone(),
					Reason:     fmt.Sprintf("path %s overlaps unowned path %s", p.String(), op.String()),
					NextAction: "adopt -> update",
				})
				blocked = true
			}
		}
		if !blocked {
			if d := sc.authorizePerm(p, ActionSet, RequiredPerms(ActionSet)); d != nil {
				diags = append(diags, *d)
			} else {
				nextState.Set(p, Entry{State: StateOwned, Owner: actor, Origin: addedOrigin})
			}
		}
	}

	for _, p := range sortedLeafPaths(oldLeaves) {
		key := p.String()
		if _, stillPresent := nextLeaves[key]; stillPresent {
			continue
		}
		cur, hasCur := oldState.Get(p)
		switch {
		case hasCur && cur.State == StateOwned && cur.Owner != actor:
			diags = append(diags, Diagnostic{
				Code:       CodeOwnershipConflict,
				Path:       p.Clone(),
				Reason:     fmt.Sprintf("cannot delete foreign-owned path %s owned by %q", p.String(), cur.Owner),
				NextAction: "coordinate ownership release with current owner",
			})
		case !hasCur || cur.State == StateUnowned:
			diags = append(diags, Diagnostic{
				Code:       CodeUnownedValueConflict,
				Path:       p.Clone(),
				Reason:     fmt.Sprintf("cannot delete unowned path %s without adopt", p.String()),
				NextAction: "adopt -> delete",
			})
		case cur.State == StateDefaulted:
			nextState.Delete(p)
		default:
			if d := sc.authorizePerm(p, ActionDelete, RequiredPerms(ActionDelete)); d != nil {
				diags = append(diags, *d)
			} else {
				nextState.Delete(p)
			}
		}
	}

	if len(diags) > 0 {
		return State{}, errorFromDiagnostics(diags)
	}
	return nextState, nil
}

var equivSegments = []string{"a", "aa", "a-1", "a/b", "b", "b.1", "c", "d"}

func randPath(rng *rand.Rand, maxDepth int) Path {
	depth := 1 + rng.IntN(maxDepth)
	p := make(Path, depth)
	for i := range depth {
		p[i] = equivSegments[rng.IntN(len(equivSegments))]
	}
	return p
}

func randEntrancePath(rng *rand.Rand) Path {
	if rng.IntN(4) == 0 {
		return Path{"meta", "labels", equivSegments[rng.IntN(len(equivSegments))]}
	}
	depth := 1 + rng.IntN(4)
	p := make(Path, 1+depth)
	p[0] = "spec"
	for i := range depth {
		p[i+1] = equivSegments[rng.IntN(len(equivSegments))]
	}
	return p
}

func randValue(rng *rand.Rand) lkal.Value {
	switch rng.IntN(4) {
	case 0:
		return lkal.Int(rng.IntN(4))
	case 1:
		return lkal.String(fmt.Sprintf("v%d", rng.IntN(4)))
	case 2:
		return lkal.Bool(rng.IntN(2) == 0)
	default:
		return lkal.List{lkal.String(fmt.Sprintf("e%d", rng.IntN(3)))}
	}
}

func randSpecRecord(rng *rand.Rand, depth int) lkal.Record {
	n := 1 + rng.IntN(4)
	used := make(map[string]struct{}, n)
	fields := make([]lkal.Field, 0, n)
	for range n {
		k := equivSegments[rng.IntN(len(equivSegments))]
		if _, dup := used[k]; dup {
			continue
		}
		used[k] = struct{}{}
		if depth < 3 && rng.IntN(3) == 0 {
			fields = append(fields, lkal.Field{Key: k, Value: randSpecRecord(rng, depth+1)})
		} else {
			fields = append(fields, lkal.Field{Key: k, Value: randValue(rng)})
		}
	}
	return lkal.Record{Fields: fields}
}

func randDoc(rng *rand.Rand) lkal.Record {
	metaFields := []lkal.Field{
		{Key: "kind", Value: lkal.String("workload")},
		{Key: "name", Value: lkal.String("web")},
	}
	if rng.IntN(4) != 0 {
		nLabels := rng.IntN(6)
		used := make(map[string]struct{}, nLabels)
		labelFields := make([]lkal.Field, 0, nLabels)
		for range nLabels {
			k := equivSegments[rng.IntN(len(equivSegments))]
			if _, dup := used[k]; dup {
				continue
			}
			used[k] = struct{}{}
			labelFields = append(labelFields, lkal.Field{Key: k, Value: lkal.String(fmt.Sprintf("lv%d", rng.IntN(4)))})
		}
		metaFields = append(metaFields, lkal.Field{Key: "labels", Value: lkal.Record{Fields: labelFields}})
	}
	fields := []lkal.Field{{Key: "meta", Value: lkal.Record{Fields: metaFields}}}
	if rng.IntN(5) == 0 {
		fields = append(fields, lkal.Field{Key: "spec", Value: lkal.Record{}})
	} else {
		fields = append(fields, lkal.Field{Key: "spec", Value: randSpecRecord(rng, 0)})
	}
	return lkal.Record{Fields: fields}
}

func randEntry(rng *rand.Rand, actors []ActorID) Entry {
	switch rng.IntN(6) {
	case 0:
		return Entry{State: StateUnowned}
	case 1:
		return Entry{State: StateDefaulted}
	default:
		origin := OriginCreated
		if rng.IntN(2) == 0 {
			origin = OriginModified
		}
		return Entry{
			State:  StateOwned,
			Owner:  actors[rng.IntN(len(actors))],
			Origin: origin,
		}
	}
}

func randState(rng *rand.Rand, doc lkal.Record, actors []ActorID, orphans int) State {
	st := NewState(actors[0])
	leaves, _ := ProjectEntranceSpec(doc)
	for _, p := range sortedLeafPaths(leaves) {
		if rng.IntN(5) != 0 {
			st.Set(p, randEntry(rng, actors))
		}
	}
	for range orphans {
		p := randEntrancePath(rng)
		st.Set(p, randEntry(rng, actors))
	}
	return st
}

func randScope(rng *rand.Rand) Scope {
	switch rng.IntN(5) {
	case 0:
		return RootScope(PermAll)
	case 1:
		return RootScope(PermRegular)
	case 2:
		return RootScope(PermSet | PermOwn)
	case 3:
		return MustNewScope(
			Rule{Prefix: Path{"spec", equivSegments[rng.IntN(len(equivSegments))]}, Match: MatchSubtree, Perms: PermRegular},
			Rule{Prefix: Path{"meta", "labels", equivSegments[rng.IntN(len(equivSegments))]}, Match: MatchExact, Perms: PermSet | PermOwn},
		)
	default:
		return Scope{}
	}
}

func checkPathIndexOverlap(t *testing.T, label string, sorted []Path, queries []Path) {
	t.Helper()
	idx := newPathIndex(sorted)
	for _, q := range queries {
		var want []Path
		for _, p := range sorted {
			if p.Overlaps(q) {
				want = append(want, p)
			}
		}

		var got []Path
		idx.forEachOverlap(q, func(p Path) bool {
			got = append(got, p)
			return true
		})
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s query %v:\ngot:  %v\nwant: %v\nset:  %v", label, q, got, want, sorted)
		}

		for limit := 1; limit <= 3; limit++ {
			var gotLimited []Path
			idx.forEachOverlap(q, func(p Path) bool {
				gotLimited = append(gotLimited, p)
				return len(gotLimited) < limit
			})
			wantLimited := want
			if len(wantLimited) > limit {
				wantLimited = wantLimited[:limit]
			}
			if !reflect.DeepEqual(gotLimited, wantLimited) {
				t.Fatalf("%s query %v limit %d:\ngot:  %v\nwant: %v", label, q, limit, gotLimited, wantLimited)
			}
		}
	}
}

func TestPathIndexOverlapEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		paths   []Path
		queries []Path
	}{
		{
			name: "duplicates_and_descendants",
			paths: []Path{
				{"spec"},
				{"spec"},
				{"spec", "a"},
				{"spec", "a"},
				{"spec", "a", "x"},
				{"spec", "a", "x"},
				{"spec", "b"},
			},
			queries: []Path{
				{},
				{"spec"},
				{"spec", "a"},
				{"spec", "a", "x"},
				{"spec", "a", "y"},
				{"spec", "b"},
			},
		},
		{
			name: "root_path",
			paths: []Path{
				{},
				{},
				{"a"},
				{"a", "b"},
			},
			queries: []Path{
				{},
				{"a"},
				{"a", "b"},
				{"a", "b", "c"},
				{"z"},
			},
		},
		{
			name: "prefix_vs_sibling",
			paths: []Path{
				{"a"},
				{"a", "b"},
				{"a", "b"},
				{"a", "b", "c"},
				{"a", "bc"},
				{"a", "bc", "d"},
			},
			queries: []Path{
				{"a"},
				{"a", "b"},
				{"a", "b", "c"},
				{"a", "bb"},
				{"a", "bc"},
				{"a", "bc", "d"},
				{"a", "bd"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sorted := slices.Clone(tc.paths)
			slices.SortFunc(sorted, func(a, b Path) int { return a.Compare(b) })
			checkPathIndexOverlap(t, tc.name, sorted, tc.queries)
		})
	}
}

func TestPathIndexOverlapEquivalence(t *testing.T) {
	rng := rand.New(rand.NewPCG(101, 202))
	segs := append(slices.Clone(equivSegments), "bc")
	randIndexPath := func(maxDepth int) Path {
		depth := 1 + rng.IntN(maxDepth)
		p := make(Path, depth)
		for i := range depth {
			p[i] = segs[rng.IntN(len(segs))]
		}
		return p
	}

	for trial := range 250 {
		n := rng.IntN(80)
		var sorted []Path
		if trial%2 == 0 {
			seen := make(map[string]Path, n)
			for range n {
				p := randIndexPath(5)
				seen[p.String()] = p
			}
			sorted = make([]Path, 0, len(seen))
			for _, p := range seen {
				sorted = append(sorted, p)
			}
		} else {
			sorted = make([]Path, 0, n+2)
			for range n {
				p := randIndexPath(5)
				sorted = append(sorted, p)
				if rng.IntN(4) == 0 {
					sorted = append(sorted, p.Clone())
				}
			}
		}
		if rng.IntN(5) == 0 {
			sorted = append(sorted, Path{})
			if trial%2 == 1 {
				sorted = append(sorted, Path{})
			}
		}
		slices.SortFunc(sorted, func(a, b Path) int { return a.Compare(b) })

		queries := make([]Path, 0, 40)
		queries = append(queries, Path{})
		for _, p := range sorted {
			if rng.IntN(4) == 0 {
				queries = append(queries, p)
				if len(p) > 1 {
					queries = append(queries, p[:len(p)-1].Clone())
				}
				queries = append(queries, p.Append(segs[rng.IntN(len(segs))]))
			}
		}
		for range 20 {
			queries = append(queries, randIndexPath(6))
		}

		checkPathIndexOverlap(t, fmt.Sprintf("trial %d", trial), sorted, queries)
	}
}

func TestRunPlanEquivalence(t *testing.T) {
	rng := rand.New(rand.NewPCG(303, 404))
	actors := []ActorID{"User:alice", "User:bob", "User:carol"}
	obj := keyspace.Object{Group: "core", Kind: "workload", Name: "web"}
	modes := []Mode{ModeApply, ModePrune, ModeApplyExact}

	var (
		unblockedEnvChanged int
		blockedCount        int
		seenCodes           = make(map[Code]int)
	)

	check := func(t *testing.T, label string, in PlanInput) {
		t.Helper()
		for _, mode := range modes {
			got, gotErr := runPlan(in, mode)
			want, wantErr := referenceRunPlan(in, mode)
			if !reflect.DeepEqual(gotErr, wantErr) {
				t.Fatalf("%s mode %s err mismatch:\ngot:  %#v\nwant: %#v", label, mode, gotErr, wantErr)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s mode %s result mismatch:\ngot:  %#v\nwant: %#v", label, mode, got, want)
			}
			if got.Blocked {
				blockedCount++
			} else if got.EnvChanged {
				unblockedEnvChanged++
			}
			for _, d := range got.Diagnostics {
				seenCodes[d.Code]++
			}
		}
	}

	// Random conflict-heavy trials with prefixes, descendants, siblings, and orphans.
	for trial := range 300 {
		curDoc := randDoc(rng)
		declDoc := randDoc(rng)
		curState := randState(rng, curDoc, actors, rng.IntN(10))
		check(t, fmt.Sprintf("conflict-%d", trial), PlanInput{
			Object:          obj,
			Actor:           actors[rng.IntN(len(actors))],
			Scope:           randScope(rng),
			CurrentDoc:      curDoc,
			CurrentState:    curState,
			CurrentOwnerRev: 1,
			Declaration:     declDoc,
		})
	}

	// Single-actor full-permission trials to heavily exercise unblocked ActionSet and ActionDelete.
	for trial := range 100 {
		curDoc := randDoc(rng)
		declDoc := randDoc(rng)
		curState := NewState(actors[0])
		leaves, _ := ProjectEntranceSpec(curDoc)
		for _, p := range sortedLeafPaths(leaves) {
			curState.Set(p, Entry{State: StateOwned, Owner: actors[0], Origin: OriginCreated})
		}
		check(t, fmt.Sprintf("mutate-%d", trial), PlanInput{
			Object:          obj,
			Actor:           actors[0],
			Scope:           RootScope(PermAll),
			CurrentDoc:      curDoc,
			CurrentState:    curState,
			CurrentOwnerRev: 1,
			Declaration:     declDoc,
		})
	}

	// Larger label set trial exercising batch inserts/updates/retirements across 120 labels.
	{
		curLabels := make([]lkal.Field, 0, 80)
		declLabels := make([]lkal.Field, 0, 100)
		curState := NewState(actors[0])
		for i := range 80 {
			k := fmt.Sprintf("k/%03d", i)
			f := lkal.Field{Key: k, Value: lkal.String(fmt.Sprintf("v%d", i))}
			curLabels = append(curLabels, f)
			owner := actors[i%2]
			curState.Set(Path{"meta", "labels", k}, Entry{State: StateOwned, Owner: owner, Origin: OriginCreated})
			if owner == actors[1] && i%4 == 1 {
				declLabels = append(declLabels, lkal.Field{Key: k, Value: lkal.String(fmt.Sprintf("updated-%d", i))})
			}
		}
		for i := 80; i < 120; i++ {
			k := fmt.Sprintf("k/%03d", i)
			declLabels = append(declLabels, lkal.Field{Key: k, Value: lkal.String("new")})
		}
		curDoc := lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "kind", Value: lkal.String("workload")},
				{Key: "name", Value: lkal.String("web")},
				{Key: "labels", Value: lkal.Record{Fields: curLabels}},
			}}},
			{Key: "spec", Value: lkal.Record{}},
		}}
		declDoc := lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "kind", Value: lkal.String("workload")},
				{Key: "name", Value: lkal.String("web")},
				{Key: "labels", Value: lkal.Record{Fields: declLabels}},
			}}},
			{Key: "spec", Value: lkal.Record{}},
		}}
		check(t, "large-labels", PlanInput{
			Object:          obj,
			Actor:           actors[1],
			Scope:           RootScope(PermRegular),
			CurrentDoc:      curDoc,
			CurrentState:    curState,
			CurrentOwnerRev: 1,
			Declaration:     declDoc,
		})
	}

	// Duplicate keys in CurrentDoc: docIndex and recEditor must match findField/upsertField.
	{
		dupDoc := lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "kind", Value: lkal.String("workload")},
				{Key: "name", Value: lkal.String("web")},
			}}},
			{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "a", Value: lkal.Int(1)},
				{Key: "a", Value: lkal.Int(2)},
			}}},
		}}
		declDoc := lkal.Record{Fields: []lkal.Field{
			{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "a", Value: lkal.Int(3)},
				{Key: "b", Value: lkal.Int(4)},
			}}},
		}}
		st := NewState(actors[0])
		st.Set(Path{"spec", "a"}, Entry{State: StateOwned, Owner: actors[0], Origin: OriginCreated})
		check(t, "dup-keys", PlanInput{
			Object:          obj,
			Actor:           actors[0],
			Scope:           RootScope(PermRegular),
			CurrentDoc:      dupDoc,
			CurrentState:    st,
			CurrentOwnerRev: 1,
			Declaration:     declDoc,
		})
	}

	if unblockedEnvChanged == 0 || blockedCount == 0 {
		t.Fatalf("expected both unblocked mutations and blocked plans, got unblockedEnvChanged=%d blocked=%d", unblockedEnvChanged, blockedCount)
	}
	for _, wantCode := range []Code{
		CodeOwnershipConflict,
		CodeMigrationRequired,
		CodeStructureConflict,
		CodeUnownedValueConflict,
		CodePolicyDenied,
		CodeDeferredUntilRelease,
		CodePruneRequired,
	} {
		if seenCodes[wantCode] == 0 {
			t.Fatalf("randomized trials did not exercise diagnostic code %s (seen=%v)", wantCode, seenCodes)
		}
	}
}

func TestCheckImperativeEquivalence(t *testing.T) {
	rng := rand.New(rand.NewPCG(505, 606))
	actors := []ActorID{"User:alice", "User:bob", "User:carol"}

	var (
		okCount   int
		errCount  int
		seenCodes = make(map[Code]int)
	)

	check := func(t *testing.T, label string, actor ActorID, sc Scope, oldDoc lkal.Record, oldState State, nextDoc lkal.Record) {
		t.Helper()
		gotState, gotErr := CheckUpdate(actor, sc, oldDoc, oldState, nextDoc)
		wantState, wantErr := referenceCheckImperative(actor, sc, oldDoc, oldState, nextDoc)
		if !reflect.DeepEqual(gotErr, wantErr) {
			t.Fatalf("%s CheckUpdate err mismatch:\ngot:  %#v\nwant: %#v", label, gotErr, wantErr)
		}
		if !reflect.DeepEqual(gotState, wantState) {
			t.Fatalf("%s CheckUpdate state mismatch:\ngot:  %#v\nwant: %#v", label, gotState, wantState)
		}

		gotPatchState, gotPatchErr := CheckPatch(actor, sc, oldDoc, oldState, nextDoc)
		if !reflect.DeepEqual(gotPatchErr, wantErr) || !reflect.DeepEqual(gotPatchState, wantState) {
			t.Fatalf("%s CheckPatch mismatch:\ngot:  (%#v, %#v)\nwant: (%#v, %#v)", label, gotPatchState, gotPatchErr, wantState, wantErr)
		}

		if gotErr == nil {
			okCount++
		} else {
			errCount++
			var oe *Error
			if errors.As(gotErr, &oe) {
				for _, d := range oe.Diagnostics {
					seenCodes[d.Code]++
				}
			}
		}
	}

	for trial := range 300 {
		oldDoc := randDoc(rng)
		nextDoc := randDoc(rng)
		oldState := randState(rng, oldDoc, actors, rng.IntN(10))
		check(t, fmt.Sprintf("conflict-%d", trial), actors[rng.IntN(len(actors))], randScope(rng), oldDoc, oldState, nextDoc)
	}

	for trial := range 100 {
		oldDoc := randDoc(rng)
		nextDoc := randDoc(rng)
		oldState := NewState(actors[0])
		leaves, _ := ProjectEntranceSpec(oldDoc)
		for _, p := range sortedLeafPaths(leaves) {
			oldState.Set(p, Entry{State: StateOwned, Owner: actors[0], Origin: OriginCreated})
		}
		check(t, fmt.Sprintf("mutate-%d", trial), actors[0], RootScope(PermRegular), oldDoc, oldState, nextDoc)
	}

	if okCount == 0 || errCount == 0 {
		t.Fatalf("expected both succeeding and failing CheckUpdate trials, got ok=%d err=%d", okCount, errCount)
	}
	for _, wantCode := range []Code{
		CodeOwnershipConflict,
		CodeMigrationRequired,
		CodeUnownedValueConflict,
		CodePolicyDenied,
	} {
		if seenCodes[wantCode] == 0 {
			t.Fatalf("randomized CheckImperative trials did not exercise diagnostic code %s (seen=%v)", wantCode, seenCodes)
		}
	}
}
