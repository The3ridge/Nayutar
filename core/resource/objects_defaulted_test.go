package resource

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

type scalarFieldSpec struct {
	name       string
	kind       string
	hasDefault bool
	defVal     lkal.Value
	altVal     lkal.Value
	enumVals   []string
}

type variantSpec struct {
	name      string
	defaults  []scalarFieldSpec
	ownedOnly scalarFieldSpec
}

type subRecordSpec struct {
	bodyDef  scalarFieldSpec
	variants []variantSpec
}

type generatedSchema struct {
	src        string
	ks         *KindSchema
	bodyDefs   []scalarFieldSpec
	bodyPlains []scalarFieldSpec
	variants   []variantSpec
	sharedDef  bool
	sub        *subRecordSpec
}

type propFailure struct {
	prop   string
	caseID int
	detail string
}

type detRand struct {
	mu  sync.Mutex
	ctr byte
}

func (r *detRand) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ctr++
	for i := range p {
		p[i] = r.ctr + byte(i)
	}
	return len(p), nil
}

func defaultedTestPrincipal() identity.Principal {
	return identity.Principal{Type: "User", ID: "alice"}
}

func defaultedTestResolver(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
	if p.Type == "User" && p.ID != "" {
		actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
		if err != nil {
			return "", ownership.Scope{}, err
		}
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
	}
	return "", ownership.Scope{}, errors.New("unknown principal")
}

func newDefaultedTestObjects(ks *KindSchema) (*Objects, *memstore.Store) {
	st := memstore.New()
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	objs := NewObjects(st, Config{
		Now:           func() time.Time { return now },
		Rand:          &detRand{},
		Schemas:       Schemas{"item": ks},
		ScopeResolver: defaultedTestResolver,
	})
	return objs, st
}

func formatScalarLiteral(v lkal.Value) string {
	switch x := v.(type) {
	case lkal.Int:
		return fmt.Sprintf("%d", int64(x))
	case lkal.String:
		return fmt.Sprintf("%q", string(x))
	case lkal.Bool:
		if bool(x) {
			return "true"
		}
		return "false"
	case lkal.Enum:
		return "." + string(x)
	default:
		panic(fmt.Sprintf("unsupported literal %T", v))
	}
}

func genScalarField(rng *rand.Rand, name string, withDefault bool) scalarFieldSpec {
	switch rng.Intn(4) {
	case 0:
		d := int64(rng.Intn(50) + 1)
		a := d + int64(rng.Intn(50)+1)
		return scalarFieldSpec{name: name, kind: "int", hasDefault: withDefault, defVal: lkal.Int(d), altVal: lkal.Int(a)}
	case 1:
		d := fmt.Sprintf("d%d", rng.Intn(100))
		a := d + "_alt"
		return scalarFieldSpec{name: name, kind: "string", hasDefault: withDefault, defVal: lkal.String(d), altVal: lkal.String(a)}
	case 2:
		d := rng.Intn(2) == 0
		return scalarFieldSpec{name: name, kind: "bool", hasDefault: withDefault, defVal: lkal.Bool(d), altVal: lkal.Bool(!d)}
	default:
		vals := []string{"alpha", "beta", "gamma"}
		di := rng.Intn(len(vals))
		ai := (di + 1) % len(vals)
		return scalarFieldSpec{
			name:       name,
			kind:       "enum",
			hasDefault: withDefault,
			defVal:     lkal.Enum(vals[di]),
			altVal:     lkal.Enum(vals[ai]),
			enumVals:   vals,
		}
	}
}

func writeFieldDecl(b *strings.Builder, indent string, sf scalarFieldSpec) {
	fmt.Fprintf(b, "%sfield %q { type = .%s", indent, sf.name, sf.kind)
	if sf.kind == "enum" {
		b.WriteString(", values = [")
		for i, ev := range sf.enumVals {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteByte('.')
			b.WriteString(ev)
		}
		b.WriteByte(']')
	}
	if sf.hasDefault {
		fmt.Fprintf(b, ", default = %s", formatScalarLiteral(sf.defVal))
	}
	b.WriteString(" }\n")
}

func genVariantSchema(t *testing.T, rng *rand.Rand) generatedSchema {
	t.Helper()
	numVariants := 2 + rng.Intn(2)
	sharedDef := rng.Intn(2) == 0
	withSub := rng.Intn(2) == 0

	numBodyDefs := 1 + rng.Intn(2)
	bodyDefs := make([]scalarFieldSpec, numBodyDefs)
	for i := range numBodyDefs {
		bodyDefs[i] = genScalarField(rng, fmt.Sprintf("bdef%d", i), true)
	}
	numBodyPlains := 2
	bodyPlains := make([]scalarFieldSpec, numBodyPlains)
	for i := range numBodyPlains {
		bodyPlains[i] = genScalarField(rng, fmt.Sprintf("bplain%d", i), false)
	}

	variants := make([]variantSpec, numVariants)
	for i := range numVariants {
		vname := fmt.Sprintf("v%d", i)
		numVDefs := 1 + rng.Intn(2)
		vdefs := make([]scalarFieldSpec, 0, numVDefs+1)
		for j := range numVDefs {
			vdefs = append(vdefs, genScalarField(rng, fmt.Sprintf("%sdef%d", vname, j), true))
		}
		if sharedDef && i < 2 {
			dval := int64((i + 1) * 100)
			vdefs = append(vdefs, scalarFieldSpec{
				name:       "sharedDef",
				kind:       "int",
				hasDefault: true,
				defVal:     lkal.Int(dval),
				altVal:     lkal.Int(dval + 7),
			})
		}
		variants[i] = variantSpec{
			name:      vname,
			defaults:  vdefs,
			ownedOnly: genScalarField(rng, fmt.Sprintf("%sown", vname), false),
		}
	}

	var sub *subRecordSpec
	if withSub {
		sub = &subRecordSpec{
			bodyDef: genScalarField(rng, "sbdef", true),
			variants: []variantSpec{
				{
					name:      "s0",
					defaults:  []scalarFieldSpec{genScalarField(rng, "sv0def", true)},
					ownedOnly: genScalarField(rng, "sv0own", false),
				},
				{
					name:      "s1",
					defaults:  []scalarFieldSpec{genScalarField(rng, "sv1def", true)},
					ownedOnly: genScalarField(rng, "sv1own", false),
				},
			},
		}
	}

	var b strings.Builder
	b.WriteString("@lkal \"0.1\"\nlkal-schema = \"0.3\"\nroot {\n  field \"spec\" {\n    type = .record\n    discriminator = \"mode\"\n")
	b.WriteString("    field \"mode\" { type = .enum, values = [")
	for i, v := range variants {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('.')
		b.WriteString(v.name)
	}
	b.WriteString("], required = true }\n")
	for _, bf := range bodyDefs {
		writeFieldDecl(&b, "    ", bf)
	}
	for _, bf := range bodyPlains {
		writeFieldDecl(&b, "    ", bf)
	}
	if sub != nil {
		b.WriteString("    field \"sub\" {\n      type = .record\n      discriminator = \"submode\"\n      field \"submode\" { type = .enum, required = true, values = [.s0, .s1] }\n")
		writeFieldDecl(&b, "      ", sub.bodyDef)
		for _, sv := range sub.variants {
			fmt.Fprintf(&b, "      variant %q {\n", sv.name)
			for _, df := range sv.defaults {
				writeFieldDecl(&b, "        ", df)
			}
			writeFieldDecl(&b, "        ", sv.ownedOnly)
			b.WriteString("      }\n")
		}
		b.WriteString("    }\n")
	}
	for _, v := range variants {
		fmt.Fprintf(&b, "    variant %q {\n", v.name)
		for _, df := range v.defaults {
			writeFieldDecl(&b, "      ", df)
		}
		writeFieldDecl(&b, "      ", v.ownedOnly)
		b.WriteString("    }\n")
	}
	b.WriteString("  }\n}\n")

	src := b.String()
	ks, err := CompileKindSchema("gen.schema.lkal", []byte(src))
	if err != nil {
		t.Fatalf("CompileKindSchema generated schema failed: %v\n%s", err, src)
	}
	return generatedSchema{
		src:        src,
		ks:         ks,
		bodyDefs:   bodyDefs,
		bodyPlains: bodyPlains,
		variants:   variants,
		sharedDef:  sharedDef,
		sub:        sub,
	}
}

func makeItemDoc(name string, labels []lkal.Field, specFields ...lkal.Field) lkal.Record {
	metaFields := []lkal.Field{
		{Key: "kind", Value: lkal.String("item")},
		{Key: "name", Value: lkal.String(name)},
	}
	if len(labels) > 0 {
		metaFields = append(metaFields, lkal.Field{Key: "labels", Value: lkal.Record{Fields: labels}})
	}
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: metaFields}},
		{Key: "spec", Value: lkal.Record{Fields: specFields}},
	}}
}

func setRecordField(r lkal.Record, key string, val lkal.Value) lkal.Record {
	out := make([]lkal.Field, len(r.Fields))
	replaced := false
	for i, fld := range r.Fields {
		if fld.Key == key {
			out[i] = lkal.Field{Key: key, Value: val}
			replaced = true
		} else {
			out[i] = fld
		}
	}
	if !replaced {
		out = append(out, lkal.Field{Key: key, Value: val})
	}
	return lkal.Record{Fields: out}
}

func setNestedSpecField(doc lkal.Record, path []string, val lkal.Value) lkal.Record {
	specVal, ok := findValue(doc, "spec")
	var specRec lkal.Record
	if ok {
		specRec, _ = specVal.(lkal.Record)
	}
	updatedSpec := setPathInRecord(specRec, path, val)
	return setRecordField(doc, "spec", updatedSpec)
}

func setPathInRecord(rec lkal.Record, path []string, val lkal.Value) lkal.Record {
	if len(path) == 1 {
		return setRecordField(rec, path[0], val)
	}
	var sub lkal.Record
	if cur, ok := findValue(rec, path[0]); ok {
		sub, _ = cur.(lkal.Record)
	}
	return setRecordField(rec, path[0], setPathInRecord(sub, path[1:], val))
}

func setLabelInDoc(doc lkal.Record, key, val string) lkal.Record {
	metaVal, _ := findValue(doc, "meta")
	metaRec, _ := metaVal.(lkal.Record)
	var labelsRec lkal.Record
	if lv, ok := findValue(metaRec, "labels"); ok {
		labelsRec, _ = lv.(lkal.Record)
	}
	labelsRec = setRecordField(labelsRec, key, lkal.String(val))
	metaRec = setRecordField(metaRec, "labels", labelsRec)
	return setRecordField(doc, "meta", metaRec)
}

func docGeneration(doc lkal.Record) int64 {
	metaVal, ok := findValue(doc, "meta")
	if !ok {
		return 0
	}
	metaRec, ok := metaVal.(lkal.Record)
	if !ok {
		return 0
	}
	genVal, ok := findValue(metaRec, "generation")
	if !ok {
		return 0
	}
	g, _ := genVal.(lkal.Int)
	return int64(g)
}

func explainLeafMap(exp ownership.Explanation) map[string]ownership.LeafExplanation {
	m := make(map[string]ownership.LeafExplanation, len(exp.Leaves))
	for _, lf := range exp.Leaves {
		m[lf.Path.String()] = lf
	}
	return m
}

func isL503Malformed(err error) bool {
	var ee *envelope.Error
	return errors.As(err, &ee) && ee.Kind == envelope.ErrMalformed && strings.Contains(ee.Detail, "L503")
}

func withStripErr(fn func(lkal.Record, lkal.Record, ownership.State, []ownership.Path) lkal.Record, body func() error) error {
	prev := stripDefaultedFn
	stripDefaultedFn = fn
	defer func() { stripDefaultedFn = prev }()
	return body()
}

func noopStrip(candidate, _ lkal.Record, _ ownership.State, _ []ownership.Path) lkal.Record {
	return candidate
}

func checkP1Case(
	ctx context.Context,
	caseID int,
	rng *rand.Rand,
	gs generatedSchema,
	candidateFn func(lkal.Record, lkal.Record, ownership.State, []ownership.Path) lkal.Record,
) *propFailure {
	alice := defaultedTestPrincipal()
	objID := keyspace.Object{Group: "core", Kind: "item", Name: "p1"}
	objKey, _ := objectKey(objID)
	ownKey, _ := ownershipKey(objID)

	objsTest, stTest := newDefaultedTestObjects(gs.ks)
	objsRef, stRef := newDefaultedTestObjects(gs.ks)

	initVariant := gs.variants[rng.Intn(len(gs.variants))]
	specFields := []lkal.Field{
		{Key: "mode", Value: lkal.Enum(initVariant.name)},
		{Key: gs.bodyPlains[0].name, Value: gs.bodyPlains[0].defVal},
	}
	if gs.sub != nil {
		specFields = append(specFields, lkal.Field{
			Key:   "sub",
			Value: lkal.Record{Fields: []lkal.Field{{Key: "submode", Value: lkal.Enum("s0")}}},
		})
	}
	initDoc := makeItemDoc("p1", []lkal.Field{{Key: "env", Value: lkal.String("init")}}, specFields...)

	if err := withStripErr(candidateFn, func() error {
		_, err := objsTest.Apply(ctx, alice, initDoc, ApplyOptions{})
		return err
	}); err != nil {
		return &propFailure{prop: "P1", caseID: caseID, detail: fmt.Sprintf("init Apply failed: %v", err)}
	}
	if err := withStripErr(noopStrip, func() error {
		_, err := objsRef.Apply(ctx, alice, initDoc, ApplyOptions{})
		return err
	}); err != nil {
		return &propFailure{prop: "P1", caseID: caseID, detail: fmt.Sprintf("ref init Apply failed: %v", err)}
	}

	plainVal := gs.bodyPlains[0].defVal
	altPlain := gs.bodyPlains[0].altVal
	extraPlainVal := gs.bodyPlains[1].defVal
	ownVal := initVariant.ownedOnly.defVal

	for step := range 7 {
		revTestBefore, _ := stTest.CurrentRev(ctx)
		revRefBefore, _ := stRef.CurrentRev(ctx)

		var errTest, errRef error
		var opKind int
		switch step {
		case 0:
			opKind = 5
		case 1:
			opKind = 6
		default:
			opKind = rng.Intn(7)
		}
		switch opKind {
		case 0:
			docT, _ := objsTest.Get(ctx, objID)
			docR, _ := objsRef.Get(ctx, objID)
			lblVal := fmt.Sprintf("u%d", step)
			if step%2 == 0 {
				docT = setLabelInDoc(docT, "step", lblVal)
				docR = setLabelInDoc(docR, "step", lblVal)
			}
			errTest = withStripErr(candidateFn, func() error {
				_, err := objsTest.Update(ctx, alice, docT)
				return err
			})
			errRef = withStripErr(noopStrip, func() error {
				_, err := objsRef.Update(ctx, alice, docR)
				return err
			})
		case 1:
			nextPlain := altPlain
			if lkal.Equal(plainVal, altPlain) {
				nextPlain = gs.bodyPlains[0].defVal
			}
			plainVal = nextPlain
			docT, _ := objsTest.Get(ctx, objID)
			docR, _ := objsRef.Get(ctx, objID)
			docT = setNestedSpecField(docT, []string{gs.bodyPlains[0].name}, nextPlain)
			docR = setNestedSpecField(docR, []string{gs.bodyPlains[0].name}, nextPlain)
			errTest = withStripErr(candidateFn, func() error {
				_, err := objsTest.Update(ctx, alice, docT)
				return err
			})
			errRef = withStripErr(noopStrip, func() error {
				_, err := objsRef.Update(ctx, alice, docR)
				return err
			})
		case 2:
			decl := makeItemDoc("p1",
				[]lkal.Field{{Key: "env", Value: lkal.String(fmt.Sprintf("a%d", step))}},
				specFields...,
			)
			decl = setNestedSpecField(decl, []string{gs.bodyPlains[0].name}, plainVal)
			errTest = withStripErr(candidateFn, func() error {
				_, err := objsTest.Apply(ctx, alice, decl, ApplyOptions{})
				return err
			})
			errRef = withStripErr(noopStrip, func() error {
				_, err := objsRef.Apply(ctx, alice, decl, ApplyOptions{})
				return err
			})
		case 3:
			decl := makeItemDoc("p1",
				[]lkal.Field{{Key: "env", Value: lkal.String(fmt.Sprintf("p%d", step))}},
				specFields...,
			)
			decl = setNestedSpecField(decl, []string{gs.bodyPlains[0].name}, plainVal)
			errTest = withStripErr(candidateFn, func() error {
				_, err := objsTest.Prune(ctx, alice, decl, ApplyOptions{})
				return err
			})
			errRef = withStripErr(noopStrip, func() error {
				_, err := objsRef.Prune(ctx, alice, decl, ApplyOptions{})
				return err
			})
		case 4:
			ops := []patch.Op{
				{Kind: patch.OpSet, Path: "meta/labels/patchstep", Value: lkal.String(fmt.Sprintf("k%d", step))},
			}
			if step%2 == 1 {
				ops = append(ops, patch.Op{
					Kind:  patch.OpSet,
					Path:  "spec/" + gs.bodyDefs[0].name,
					Value: gs.bodyDefs[0].defVal,
				})
			}
			errTest = withStripErr(candidateFn, func() error {
				_, err := objsTest.Patch(ctx, alice, objID, ops)
				return err
			})
			errRef = withStripErr(noopStrip, func() error {
				_, err := objsRef.Patch(ctx, alice, objID, ops)
				return err
			})
		case 5:
			if lkal.Equal(ownVal, initVariant.ownedOnly.defVal) {
				ownVal = initVariant.ownedOnly.altVal
			} else {
				ownVal = initVariant.ownedOnly.defVal
			}
			ops := []patch.Op{
				{Kind: patch.OpSet, Path: "spec/" + initVariant.ownedOnly.name, Value: ownVal},
			}
			errTest = withStripErr(candidateFn, func() error {
				_, err := objsTest.Patch(ctx, alice, objID, ops)
				return err
			})
			errRef = withStripErr(noopStrip, func() error {
				_, err := objsRef.Patch(ctx, alice, objID, ops)
				return err
			})
		case 6:
			if lkal.Equal(extraPlainVal, gs.bodyPlains[1].defVal) {
				extraPlainVal = gs.bodyPlains[1].altVal
			} else {
				extraPlainVal = gs.bodyPlains[1].defVal
			}
			docT, _ := objsTest.Get(ctx, objID)
			docR, _ := objsRef.Get(ctx, objID)
			docT = setNestedSpecField(docT, []string{gs.bodyPlains[1].name}, extraPlainVal)
			docR = setNestedSpecField(docR, []string{gs.bodyPlains[1].name}, extraPlainVal)
			errTest = withStripErr(candidateFn, func() error {
				_, err := objsTest.Update(ctx, alice, docT)
				return err
			})
			errRef = withStripErr(noopStrip, func() error {
				_, err := objsRef.Update(ctx, alice, docR)
				return err
			})
		}

		if (errTest != nil) != (errRef != nil) {
			return &propFailure{prop: "P1", caseID: caseID, detail: fmt.Sprintf("step %d op %d err mismatch: got %v, ref %v", step, opKind, errTest, errRef)}
		}
		if errTest != nil {
			continue
		}

		revTestAfter, _ := stTest.CurrentRev(ctx)
		revRefAfter, _ := stRef.CurrentRev(ctx)
		if (revTestAfter != revTestBefore) != (revRefAfter != revRefBefore) {
			return &propFailure{prop: "P1", caseID: caseID, detail: fmt.Sprintf("step %d op %d txn omission mismatch: test moved=%v ref moved=%v", step, opKind, revTestAfter != revTestBefore, revRefAfter != revRefBefore)}
		}

		kvTestO, _, _ := stTest.Get(ctx, objKey, 0)
		kvRefO, _, _ := stRef.Get(ctx, objKey, 0)
		if !bytes.Equal(kvTestO.Value, kvRefO.Value) {
			return &propFailure{prop: "P1", caseID: caseID, detail: fmt.Sprintf("step %d op %d o/ mismatch:\ngot: %s\nref: %s", step, opKind, kvTestO.Value, kvRefO.Value)}
		}

		kvTestOwn, _, _ := stTest.Get(ctx, ownKey, 0)
		kvRefOwn, _, _ := stRef.Get(ctx, ownKey, 0)
		if !bytes.Equal(kvTestOwn.Value, kvRefOwn.Value) {
			return &propFailure{prop: "P1", caseID: caseID, detail: fmt.Sprintf("step %d op %d own/ mismatch:\ngot: %s\nref: %s", step, opKind, kvTestOwn.Value, kvRefOwn.Value)}
		}

		docT, _ := objsTest.Get(ctx, objID)
		docR, _ := objsRef.Get(ctx, objID)
		if docGeneration(docT) != docGeneration(docR) {
			return &propFailure{prop: "P1", caseID: caseID, detail: fmt.Sprintf("step %d op %d generation mismatch: got %d ref %d", step, opKind, docGeneration(docT), docGeneration(docR))}
		}
	}
	return nil
}

func checkP2Case(
	ctx context.Context,
	caseID int,
	rng *rand.Rand,
	gs generatedSchema,
	candidateFn func(lkal.Record, lkal.Record, ownership.State, []ownership.Path) lkal.Record,
) *propFailure {
	alice := defaultedTestPrincipal()
	objID := keyspace.Object{Group: "core", Kind: "item", Name: "p2"}
	objs, _ := newDefaultedTestObjects(gs.ks)

	curVarIdx := rng.Intn(len(gs.variants))
	curSubIdx := 0

	initFields := []lkal.Field{
		{Key: "mode", Value: lkal.Enum(gs.variants[curVarIdx].name)},
	}
	if gs.sub != nil {
		initFields = append(initFields, lkal.Field{
			Key:   "sub",
			Value: lkal.Record{Fields: []lkal.Field{{Key: "submode", Value: lkal.Enum(gs.sub.variants[curSubIdx].name)}}},
		})
	}
	initDoc := makeItemDoc("p2", nil, initFields...)
	if err := withStripErr(candidateFn, func() error {
		_, err := objs.Apply(ctx, alice, initDoc, ApplyOptions{})
		return err
	}); err != nil {
		return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("init Apply: %v", err)}
	}

	entrances := []string{"apply", "prune", "update", "patch"}
	for step := range 6 {
		nextVarIdx := (curVarIdx + 1 + rng.Intn(len(gs.variants)-1)) % len(gs.variants)
		nextSubIdx := curSubIdx
		if gs.sub != nil && rng.Intn(2) == 0 {
			nextSubIdx = 1 - curSubIdx
		}
		entrance := entrances[step%len(entrances)]
		if step >= len(entrances) {
			entrance = entrances[rng.Intn(len(entrances))]
		}

		nextVariant := gs.variants[nextVarIdx]
		var err error
		switch entrance {
		case "apply":
			fields := []lkal.Field{{Key: "mode", Value: lkal.Enum(nextVariant.name)}}
			if gs.sub != nil {
				fields = append(fields, lkal.Field{
					Key:   "sub",
					Value: lkal.Record{Fields: []lkal.Field{{Key: "submode", Value: lkal.Enum(gs.sub.variants[nextSubIdx].name)}}},
				})
			}
			err = withStripErr(candidateFn, func() error {
				_, e := objs.Apply(ctx, alice, makeItemDoc("p2", nil, fields...), ApplyOptions{})
				return e
			})
		case "prune":
			curVariant := gs.variants[curVarIdx]
			prepFields := []lkal.Field{
				{Key: "mode", Value: lkal.Enum(curVariant.name)},
				{Key: curVariant.ownedOnly.name, Value: curVariant.ownedOnly.defVal},
			}
			if gs.sub != nil {
				prepFields = append(prepFields, lkal.Field{
					Key:   "sub",
					Value: lkal.Record{Fields: []lkal.Field{{Key: "submode", Value: lkal.Enum(gs.sub.variants[curSubIdx].name)}}},
				})
			}
			if prepErr := withStripErr(candidateFn, func() error {
				_, e := objs.Apply(ctx, alice, makeItemDoc("p2", nil, prepFields...), ApplyOptions{})
				return e
			}); prepErr != nil {
				return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d prune prep Apply: %v", step, prepErr)}
			}
			pruneFields := []lkal.Field{{Key: "mode", Value: lkal.Enum(curVariant.name)}}
			if gs.sub != nil {
				pruneFields = append(pruneFields, lkal.Field{
					Key:   "sub",
					Value: lkal.Record{Fields: []lkal.Field{{Key: "submode", Value: lkal.Enum(gs.sub.variants[curSubIdx].name)}}},
				})
			}
			if pruneErr := withStripErr(candidateFn, func() error {
				_, e := objs.Prune(ctx, alice, makeItemDoc("p2", nil, pruneFields...), ApplyOptions{})
				return e
			}); pruneErr != nil {
				return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d Prune retire: %v", step, pruneErr)}
			}
			fields := []lkal.Field{{Key: "mode", Value: lkal.Enum(nextVariant.name)}}
			if gs.sub != nil {
				fields = append(fields, lkal.Field{
					Key:   "sub",
					Value: lkal.Record{Fields: []lkal.Field{{Key: "submode", Value: lkal.Enum(gs.sub.variants[nextSubIdx].name)}}},
				})
			}
			err = withStripErr(candidateFn, func() error {
				_, e := objs.Apply(ctx, alice, makeItemDoc("p2", nil, fields...), ApplyOptions{})
				return e
			})
		case "update":
			got, getErr := objs.Get(ctx, objID)
			if getErr != nil {
				return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d Get: %v", step, getErr)}
			}
			cand := setNestedSpecField(got, []string{"mode"}, lkal.Enum(nextVariant.name))
			if gs.sub != nil && nextSubIdx != curSubIdx {
				cand = setNestedSpecField(cand, []string{"sub", "submode"}, lkal.Enum(gs.sub.variants[nextSubIdx].name))
			}
			err = withStripErr(candidateFn, func() error {
				_, e := objs.Update(ctx, alice, cand)
				return e
			})
		case "patch":
			oldVariant := gs.variants[curVarIdx]
			ops := []patch.Op{
				{Kind: patch.OpTest, Path: "spec/" + oldVariant.defaults[0].name, Value: oldVariant.defaults[0].defVal},
				{Kind: patch.OpSet, Path: "spec/mode", Value: lkal.Enum(nextVariant.name)},
			}
			if gs.sub != nil && nextSubIdx != curSubIdx {
				ops = append(ops, patch.Op{
					Kind:  patch.OpSet,
					Path:  "spec/sub/submode",
					Value: lkal.Enum(gs.sub.variants[nextSubIdx].name),
				})
			}
			err = withStripErr(candidateFn, func() error {
				_, e := objs.Patch(ctx, alice, objID, ops)
				return e
			})
		}

		if err != nil {
			return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s %s->%s) failed: %v", step, entrance, gs.variants[curVarIdx].name, nextVariant.name, err)}
		}
		curVarIdx = nextVarIdx
		curSubIdx = nextSubIdx

		doc, err := objs.Get(ctx, objID)
		if err != nil {
			return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d Get after switch: %v", step, err)}
		}
		exp, err := objs.Explain(ctx, objID, 0)
		if err != nil {
			return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d Explain after switch: %v", step, err)}
		}
		leaves := explainLeafMap(exp)
		specVal, _ := findValue(doc, "spec")
		specRec := specVal.(lkal.Record)

		selectedNames := make(map[string]struct{}, len(nextVariant.defaults))
		for _, df := range nextVariant.defaults {
			selectedNames[df.name] = struct{}{}
			val, ok := findValue(specRec, df.name)
			if !ok || !lkal.Equal(val, df.defVal) {
				return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): selected default spec/%s = (%v, ok=%v), want %v", step, entrance, df.name, val, ok, df.defVal)}
			}
			lf, ok := leaves["spec/"+df.name]
			if !ok || lf.State != ownership.StateDefaulted {
				return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): spec/%s ownership = (%+v, ok=%v), want StateDefaulted", step, entrance, df.name, lf, ok)}
			}
		}
		for _, bf := range gs.bodyDefs {
			val, ok := findValue(specRec, bf.name)
			if !ok || !lkal.Equal(val, bf.defVal) {
				return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): body default spec/%s = (%v, ok=%v), want %v", step, entrance, bf.name, val, ok, bf.defVal)}
			}
			lf, ok := leaves["spec/"+bf.name]
			if !ok || lf.State != ownership.StateDefaulted {
				return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): body default spec/%s ownership = (%+v, ok=%v), want StateDefaulted", step, entrance, bf.name, lf, ok)}
			}
		}
		for vi, v := range gs.variants {
			if vi == curVarIdx {
				continue
			}
			for _, df := range v.defaults {
				if _, shared := selectedNames[df.name]; shared {
					continue
				}
				if _, exists := findValue(specRec, df.name); exists {
					return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): stale deselected default spec/%s still in doc", step, entrance, df.name)}
				}
				if _, exists := leaves["spec/"+df.name]; exists {
					return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): stale deselected default spec/%s still in own", step, entrance, df.name)}
				}
			}
		}
		if gs.sub != nil {
			subVal, _ := findValue(specRec, "sub")
			subRec := subVal.(lkal.Record)
			selSub := gs.sub.variants[curSubIdx]
			for _, df := range selSub.defaults {
				val, ok := findValue(subRec, df.name)
				if !ok || !lkal.Equal(val, df.defVal) {
					return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): selected sub default spec/sub/%s missing or wrong", step, entrance, df.name)}
				}
				lf, ok := leaves["spec/sub/"+df.name]
				if !ok || lf.State != ownership.StateDefaulted {
					return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): spec/sub/%s ownership = (%+v, ok=%v), want StateDefaulted", step, entrance, df.name, lf, ok)}
				}
			}
			otherSub := gs.sub.variants[1-curSubIdx]
			for _, df := range otherSub.defaults {
				if _, exists := findValue(subRec, df.name); exists {
					return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): stale sub default spec/sub/%s still in doc", step, entrance, df.name)}
				}
				if _, exists := leaves["spec/sub/"+df.name]; exists {
					return &propFailure{prop: "P2", caseID: caseID, detail: fmt.Sprintf("step %d (%s): stale sub default spec/sub/%s still in own", step, entrance, df.name)}
				}
			}
		}
	}
	return nil
}

func checkP3Case(
	ctx context.Context,
	caseID int,
	rng *rand.Rand,
	gs generatedSchema,
	candidateFn func(lkal.Record, lkal.Record, ownership.State, []ownership.Path) lkal.Record,
) *propFailure {
	alice := defaultedTestPrincipal()
	v0 := gs.variants[0]
	v1 := gs.variants[1]
	oldDef := v0.defaults[0]
	bodyDef := gs.bodyDefs[0]
	bodyPlain := gs.bodyPlains[0]

	{
		objID := keyspace.Object{Group: "core", Kind: "item", Name: "p3-changed"}
		objs, _ := newDefaultedTestObjects(gs.ks)
		initDoc := makeItemDoc("p3-changed", nil,
			lkal.Field{Key: "mode", Value: lkal.Enum(v0.name)},
			lkal.Field{Key: bodyPlain.name, Value: bodyPlain.defVal},
		)
		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Apply(ctx, alice, initDoc, ApplyOptions{})
			return e
		}); err != nil {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("changed init Apply: %v", err)}
		}

		got, _ := objs.Get(ctx, objID)
		cand := setNestedSpecField(got, []string{bodyDef.name}, bodyDef.altVal)
		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Update(ctx, alice, cand)
			return e
		}); err != nil {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Update changing body default: %v", err)}
		}
		after, _ := objs.Get(ctx, objID)
		specRec := mustSpecRecord(after)
		if gotVal, ok := findValue(specRec, bodyDef.name); !ok || !lkal.Equal(gotVal, bodyDef.altVal) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Update stripped changed default spec/%s: got (%v, ok=%v), want %v", bodyDef.name, gotVal, ok, bodyDef.altVal)}
		}
		if gotVal, ok := findValue(specRec, bodyPlain.name); !ok || !lkal.Equal(gotVal, bodyPlain.defVal) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Update stripped owned leaf spec/%s", bodyPlain.name)}
		}
		exp, _ := objs.Explain(ctx, objID, 0)
		if lf := explainLeafMap(exp)["spec/"+bodyDef.name]; lf.State != ownership.StateOwned {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("changed default spec/%s state = %s, want owned", bodyDef.name, lf.State)}
		}

		got2, _ := objs.Get(ctx, objID)
		cand2 := setNestedSpecField(got2, []string{"mode"}, lkal.Enum(v1.name))
		cand2 = setNestedSpecField(cand2, []string{oldDef.name}, oldDef.altVal)
		err := withStripErr(candidateFn, func() error {
			_, e := objs.Update(ctx, alice, cand2)
			return e
		})
		if !isL503Malformed(err) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Update switching mode + changing old default = %v, want L503 ErrMalformed", err)}
		}

		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Patch(ctx, alice, objID, []patch.Op{
				{Kind: patch.OpSet, Path: "spec/" + oldDef.name, Value: oldDef.altVal},
			})
			return e
		}); err != nil {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Patch changing old default: %v", err)}
		}
		afterP, _ := objs.Get(ctx, objID)
		if gotVal, ok := findValue(mustSpecRecord(afterP), oldDef.name); !ok || !lkal.Equal(gotVal, oldDef.altVal) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Patch stripped changed default spec/%s: got (%v, ok=%v), want %v", oldDef.name, gotVal, ok, oldDef.altVal)}
		}
	}

	{
		objID := keyspace.Object{Group: "core", Kind: "item", Name: "p3-declared"}
		objs, _ := newDefaultedTestObjects(gs.ks)
		initDoc := makeItemDoc("p3-declared", nil, lkal.Field{Key: "mode", Value: lkal.Enum(v0.name)})
		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Apply(ctx, alice, initDoc, ApplyOptions{})
			return e
		}); err != nil {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("declared init Apply: %v", err)}
		}

		declBad := makeItemDoc("p3-declared", nil,
			lkal.Field{Key: "mode", Value: lkal.Enum(v1.name)},
			lkal.Field{Key: oldDef.name, Value: oldDef.defVal},
		)
		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Apply(ctx, alice, declBad, ApplyOptions{})
			return e
		}); !isL503Malformed(err) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Apply declaring v1 + unchanged old default = %v, want L503 ErrMalformed", err)}
		}

		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Patch(ctx, alice, objID, []patch.Op{
				{Kind: patch.OpSet, Path: "spec/mode", Value: lkal.Enum(v1.name)},
				{Kind: patch.OpSet, Path: "spec/" + oldDef.name, Value: oldDef.defVal},
			})
			return e
		}); !isL503Malformed(err) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Patch .set exact old default + mode switch = %v, want L503 ErrMalformed", err)}
		}

		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Patch(ctx, alice, objID, []patch.Op{
				{Kind: patch.OpSet, Path: "spec", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "mode", Value: lkal.Enum(v1.name)},
					{Key: oldDef.name, Value: oldDef.defVal},
				}}},
			})
			return e
		}); !isL503Malformed(err) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Patch .set ancestor spec + old default = %v, want L503 ErrMalformed", err)}
		}

		declSame := makeItemDoc("p3-declared", nil,
			lkal.Field{Key: "mode", Value: lkal.Enum(v0.name)},
			lkal.Field{Key: bodyDef.name, Value: bodyDef.defVal},
		)
		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Apply(ctx, alice, declSame, ApplyOptions{})
			return e
		}); err != nil {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Apply declaring unchanged body default: %v", err)}
		}
		exp, _ := objs.Explain(ctx, objID, 0)
		if lf := explainLeafMap(exp)["spec/"+bodyDef.name]; lf.State != ownership.StateOwned {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Apply-declared body default state = %s, want owned", lf.State)}
		}
	}

	{
		objID := keyspace.Object{Group: "core", Kind: "item", Name: "p3-owned"}
		objs, _ := newDefaultedTestObjects(gs.ks)
		initDoc := makeItemDoc("p3-owned", nil,
			lkal.Field{Key: "mode", Value: lkal.Enum(v0.name)},
			lkal.Field{Key: v0.ownedOnly.name, Value: v0.ownedOnly.defVal},
		)
		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Apply(ctx, alice, initDoc, ApplyOptions{})
			return e
		}); err != nil {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("owned init Apply: %v", err)}
		}

		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Apply(ctx, alice, makeItemDoc("p3-owned", nil, lkal.Field{Key: "mode", Value: lkal.Enum(v1.name)}), ApplyOptions{})
			return e
		}); !isL503Malformed(err) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Apply switch with StateOwned old leaf = %v, want L503 ErrMalformed", err)}
		}

		got, _ := objs.Get(ctx, objID)
		cand := setNestedSpecField(got, []string{"mode"}, lkal.Enum(v1.name))
		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Update(ctx, alice, cand)
			return e
		}); !isL503Malformed(err) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Update switch with StateOwned old leaf = %v, want L503 ErrMalformed", err)}
		}

		if err := withStripErr(candidateFn, func() error {
			_, e := objs.Patch(ctx, alice, objID, []patch.Op{
				{Kind: patch.OpSet, Path: "spec/mode", Value: lkal.Enum(v1.name)},
			})
			return e
		}); !isL503Malformed(err) {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Patch switch with StateOwned old leaf = %v, want L503 ErrMalformed", err)}
		}

		exp, err := objs.Explain(ctx, objID, 0)
		if err != nil {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Explain before Release: %v", err)}
		}
		leafTok := explainLeafMap(exp)["spec/"+v0.ownedOnly.name].Expect
		if _, err := objs.Release(ctx, alice, objID, ResolveOptions{
			Path:             "spec/" + v0.ownedOnly.name,
			Expect:           leafTok,
			ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
		}); err != nil {
			return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Release old leaf: %v", err)}
		}

		switch rng.Intn(3) {
		case 0:
			if err := withStripErr(candidateFn, func() error {
				_, e := objs.Apply(ctx, alice, makeItemDoc("p3-owned", nil, lkal.Field{Key: "mode", Value: lkal.Enum(v1.name)}), ApplyOptions{})
				return e
			}); !isL503Malformed(err) {
				return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Apply switch with StateUnowned old leaf = %v, want L503 ErrMalformed", err)}
			}
		case 1:
			gotU, _ := objs.Get(ctx, objID)
			candU := setNestedSpecField(gotU, []string{"mode"}, lkal.Enum(v1.name))
			if err := withStripErr(candidateFn, func() error {
				_, e := objs.Update(ctx, alice, candU)
				return e
			}); !isL503Malformed(err) {
				return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Update switch with StateUnowned old leaf = %v, want L503 ErrMalformed", err)}
			}
		default:
			if err := withStripErr(candidateFn, func() error {
				_, e := objs.Patch(ctx, alice, objID, []patch.Op{
					{Kind: patch.OpSet, Path: "spec/mode", Value: lkal.Enum(v1.name)},
				})
				return e
			}); !isL503Malformed(err) {
				return &propFailure{prop: "P3", caseID: caseID, detail: fmt.Sprintf("Patch switch with StateUnowned old leaf = %v, want L503 ErrMalformed", err)}
			}
		}
	}

	return nil
}

func mustSpecRecord(doc lkal.Record) lkal.Record {
	v, _ := findValue(doc, "spec")
	r, _ := v.(lkal.Record)
	return r
}

func runDefaultedPropertySuite(
	t *testing.T,
	numCases int,
	seed int64,
	candidateFn func(lkal.Record, lkal.Record, ownership.State, []ownership.Path) lkal.Record,
) map[string]propFailure {
	t.Helper()
	ctx := context.Background()
	rng := rand.New(rand.NewSource(seed))
	failures := make(map[string]propFailure)

	for i := range numCases {
		gs := genVariantSchema(t, rng)
		if _, seen := failures["P1"]; !seen {
			if f := checkP1Case(ctx, i, rng, gs, candidateFn); f != nil {
				failures["P1"] = *f
			}
		}
		if _, seen := failures["P2"]; !seen {
			if f := checkP2Case(ctx, i, rng, gs, candidateFn); f != nil {
				failures["P2"] = *f
			}
		}
		if _, seen := failures["P3"]; !seen {
			if f := checkP3Case(ctx, i, rng, gs, candidateFn); f != nil {
				failures["P3"] = *f
			}
		}
		if len(failures) == 3 {
			break
		}
	}
	return failures
}

func TestDefaultedStripRecompleteProperty(t *testing.T) {
	const numCases = 240
	failures := runDefaultedPropertySuite(t, numCases, 20260951, stripDefaultedForRecomplete)
	for _, prop := range []string{"P1", "P2", "P3"} {
		if f, failed := failures[prop]; failed {
			t.Errorf("property %s failed at case %d: %s", f.prop, f.caseID, f.detail)
		}
	}
}

func TestDefaultedStripMutationControlDisabled(t *testing.T) {
	failures := runDefaultedPropertySuite(t, 20, 20260952, noopStrip)
	f, failed := failures["P2"]
	if !failed {
		t.Fatalf("mutation (disabled stripping) did not fail P2; failures=%+v", failures)
	}
	t.Logf("observed P2 failure (case %d): %s", f.caseID, f.detail)
}

func TestDefaultedStripMutationControlStripChanged(t *testing.T) {
	stripIgnoringValueChange := func(candidate, old lkal.Record, ownState ownership.State, exclude []ownership.Path) lkal.Record {
		candSpecVal, ok := findValue(candidate, "spec")
		if !ok {
			return candidate
		}
		candSpec, ok := candSpecVal.(lkal.Record)
		if !ok {
			return candidate
		}
		var walk func(lkal.Record, ownership.Path) (lkal.Record, bool)
		walk = func(rec lkal.Record, prefix ownership.Path) (lkal.Record, bool) {
			changed := false
			out := make([]lkal.Field, 0, len(rec.Fields))
			for _, fld := range rec.Fields {
				p := prefix.Append(fld.Key)
				if sub, isRec := fld.Value.(lkal.Record); isRec {
					ns, sc := walk(sub, p)
					if sc {
						changed = true
					}
					out = append(out, lkal.Field{Key: fld.Key, Value: ns})
					continue
				}
				entry, has := ownState.Get(p)
				excluded := false
				for _, ex := range exclude {
					if p.Overlaps(ex) {
						excluded = true
						break
					}
				}
				if has && entry.State == ownership.StateDefaulted && !excluded {
					changed = true
					continue
				}
				out = append(out, fld)
			}
			if !changed {
				return rec, false
			}
			return lkal.Record{Fields: out}, true
		}
		ns, changed := walk(candSpec, ownership.Path{"spec"})
		if !changed {
			return candidate
		}
		return setRecordField(candidate, "spec", ns)
	}

	failures := runDefaultedPropertySuite(t, 20, 20260953, stripIgnoringValueChange)
	f, failed := failures["P3"]
	if !failed {
		t.Fatalf("mutation (stripping value-changed defaulted leaves) did not fail P3; failures=%+v", failures)
	}
	t.Logf("observed P3 failure (case %d): %s", f.caseID, f.detail)
}

func TestDefaultedStripMutationControlStripOwned(t *testing.T) {
	stripOwnedToo := func(candidate, old lkal.Record, ownState ownership.State, exclude []ownership.Path) lkal.Record {
		candSpecVal, ok := findValue(candidate, "spec")
		if !ok {
			return candidate
		}
		candSpec, ok := candSpecVal.(lkal.Record)
		if !ok {
			return candidate
		}
		oldSpecVal, ok := findValue(old, "spec")
		if !ok {
			return candidate
		}
		oldSpec, ok := oldSpecVal.(lkal.Record)
		if !ok {
			return candidate
		}
		var walk func(lkal.Record, ownership.Path) (lkal.Record, bool)
		walk = func(rec lkal.Record, prefix ownership.Path) (lkal.Record, bool) {
			changed := false
			out := make([]lkal.Field, 0, len(rec.Fields))
			for _, fld := range rec.Fields {
				p := prefix.Append(fld.Key)
				if sub, isRec := fld.Value.(lkal.Record); isRec {
					ns, sc := walk(sub, p)
					if sc {
						changed = true
					}
					out = append(out, lkal.Field{Key: fld.Key, Value: ns})
					continue
				}
				entry, has := ownState.Get(p)
				excluded := false
				for _, ex := range exclude {
					if p.Overlaps(ex) {
						excluded = true
						break
					}
				}
				if has && (entry.State == ownership.StateDefaulted || entry.State == ownership.StateOwned) && !excluded {
					if oldVal, ok := lookupLeafInRecord(oldSpec, p[1:]); ok && lkal.Equal(fld.Value, oldVal) {
						changed = true
						continue
					}
				}
				out = append(out, fld)
			}
			if !changed {
				return rec, false
			}
			return lkal.Record{Fields: out}, true
		}
		ns, changed := walk(candSpec, ownership.Path{"spec"})
		if !changed {
			return candidate
		}
		return setRecordField(candidate, "spec", ns)
	}

	failures := runDefaultedPropertySuite(t, 20, 20260954, stripOwnedToo)
	f, failed := failures["P3"]
	if !failed {
		t.Fatalf("mutation (stripping StateOwned leaves) did not fail P3; failures=%+v", failures)
	}
	t.Logf("observed P3 failure (case %d): %s", f.caseID, f.detail)
}

func TestDefaultedStripNarrowScopeUpdateSwitch(t *testing.T) {
	const src = `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "aDef" { type = .int, default = 10 }
    }
    variant "b" {
      field "bDef" { type = .string, default = "bb" }
    }
  }
}
`
	ks, err := CompileKindSchema("narrow.schema.lkal", []byte(src))
	if err != nil {
		t.Fatalf("CompileKindSchema: %v", err)
	}

	switcher := identity.Principal{Type: "ServiceAccount", ID: "switcher"}
	st := memstore.New()
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	objs := NewObjects(st, Config{
		Now:     func() time.Time { return now },
		Rand:    &detRand{},
		Schemas: Schemas{"item": ks},
		ScopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			if p == switcher {
				actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
				if err != nil {
					return "", ownership.Scope{}, err
				}
				r, err := ownership.NewExactRule(ownership.Path{"spec", "mode"}, ownership.PermSet|ownership.PermOwn)
				if err != nil {
					return "", ownership.Scope{}, err
				}
				return ownership.ActorID(actor), ownership.MustNewScope(r), nil
			}
			return "", ownership.Scope{}, errors.New("unknown principal")
		},
	})

	ctx := context.Background()
	objID := keyspace.Object{Group: "core", Kind: "item", Name: "narrow"}
	created, err := objs.Create(ctx, switcher, makeItemDoc("narrow", nil, lkal.Field{Key: "mode", Value: lkal.Enum("a")}))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cand := setNestedSpecField(created, []string{"mode"}, lkal.Enum("b"))
	updated, err := objs.Update(ctx, switcher, cand)
	if err != nil {
		t.Fatalf("narrow-scope Update switching variant: %v", err)
	}
	specRec := mustSpecRecord(updated)
	if _, exists := findValue(specRec, "aDef"); exists {
		t.Fatalf("stale spec/aDef remained after switch: %#v", specRec)
	}
	if v, ok := findValue(specRec, "bDef"); !ok || !lkal.Equal(v, lkal.String("bb")) {
		t.Fatalf("spec/bDef = (%v, ok=%v), want \"bb\"", v, ok)
	}
	exp, err := objs.Explain(ctx, objID, 0)
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	leaves := explainLeafMap(exp)
	if _, exists := leaves["spec/aDef"]; exists {
		t.Fatalf("stale spec/aDef remained in ownership state")
	}
	if lf := leaves["spec/bDef"]; lf.State != ownership.StateDefaulted {
		t.Fatalf("spec/bDef state = %s, want defaulted", lf.State)
	}
}

func TestStripDefaultedForRecompleteExcludeOverlaps(t *testing.T) {
	doc := makeItemDoc("ex",
		[]lkal.Field{{Key: "env", Value: lkal.String("prod")}},
		lkal.Field{Key: "exact", Value: lkal.Int(1)},
		lkal.Field{Key: "desc", Value: lkal.Int(2)},
		lkal.Field{Key: "free", Value: lkal.Int(3)},
		lkal.Field{Key: "nested", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "child", Value: lkal.Int(4)},
		}}},
	)
	st := ownership.NewState("User:alice")
	st.Set(ownership.Path{"meta", "labels", "env"}, ownership.Entry{State: ownership.StateDefaulted})
	st.Set(ownership.Path{"spec", "exact"}, ownership.Entry{State: ownership.StateDefaulted})
	st.Set(ownership.Path{"spec", "desc"}, ownership.Entry{State: ownership.StateDefaulted})
	st.Set(ownership.Path{"spec", "free"}, ownership.Entry{State: ownership.StateDefaulted})
	st.Set(ownership.Path{"spec", "nested", "child"}, ownership.Entry{State: ownership.StateDefaulted})

	exclude := []ownership.Path{
		{"spec", "exact"},
		{"spec", "desc", "sub"},
		{"spec", "nested"},
	}
	got := stripDefaultedForRecomplete(doc, doc, st, exclude)
	specRec := mustSpecRecord(got)
	if _, ok := findValue(specRec, "exact"); !ok {
		t.Fatal("exact excluded leaf was stripped")
	}
	if _, ok := findValue(specRec, "desc"); !ok {
		t.Fatal("leaf with descendant exclude was stripped")
	}
	if _, ok := findValue(specRec, "free"); ok {
		t.Fatal("unexcluded defaulted leaf was not stripped")
	}
	nestedVal, ok := findValue(specRec, "nested")
	if !ok {
		t.Fatal("nested record missing")
	}
	if _, ok := findValue(nestedVal.(lkal.Record), "child"); !ok {
		t.Fatal("leaf under excluded ancestor was stripped")
	}
	metaVal, _ := findValue(got, "meta")
	labelsVal, _ := findValue(metaVal.(lkal.Record), "labels")
	if _, ok := findValue(labelsVal.(lkal.Record), "env"); !ok {
		t.Fatal("meta/labels leaf was stripped")
	}
}

func TestDefaultedStripPreservesFieldOrder(t *testing.T) {
	const orderSchema = `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "a" { type = .int }
    field "d" { type = .int, default = 5 }
    field "n" { type = .int }
  }
}
`
	ks, err := CompileKindSchema("order.schema.lkal", []byte(orderSchema))
	if err != nil {
		t.Fatalf("CompileKindSchema: %v", err)
	}
	ctx := context.Background()
	alice := defaultedTestPrincipal()
	bob := identity.Principal{Type: "User", ID: "bob"}
	objID := keyspace.Object{Group: "core", Kind: "item", Name: "x"}
	objKey, _ := objectKey(objID)
	ownKey, _ := ownershipKey(objID)

	type step func(o *Objects) error
	scenarios := []struct {
		name  string
		steps []step
	}{
		{
			name: "patch-add-new-field",
			steps: []step{
				func(o *Objects) error {
					_, err := o.Create(ctx, alice, makeItemDoc("x", nil, lkal.Field{Key: "a", Value: lkal.Int(1)}))
					return err
				},
				func(o *Objects) error {
					_, err := o.Patch(ctx, alice, objID, []patch.Op{{Kind: patch.OpSet, Path: "spec/n", Value: lkal.Int(7)}})
					return err
				},
			},
		},
		{
			name: "update-add-new-field",
			steps: []step{
				func(o *Objects) error {
					_, err := o.Apply(ctx, alice, makeItemDoc("x", nil, lkal.Field{Key: "a", Value: lkal.Int(1)}), ApplyOptions{})
					return err
				},
				func(o *Objects) error {
					cur, err := o.Get(ctx, objID)
					if err != nil {
						return err
					}
					cur = setNestedSpecField(cur, []string{"n"}, lkal.Int(3))
					_, err = o.Update(ctx, alice, cur)
					return err
				},
			},
		},
		{
			name: "apply-add-new-field",
			steps: []step{
				func(o *Objects) error {
					_, err := o.Apply(ctx, alice, makeItemDoc("x", nil, lkal.Field{Key: "a", Value: lkal.Int(1)}), ApplyOptions{})
					return err
				},
				func(o *Objects) error {
					_, err := o.Apply(ctx, alice, makeItemDoc("x", nil, lkal.Field{Key: "a", Value: lkal.Int(1)}, lkal.Field{Key: "n", Value: lkal.Int(9)}), ApplyOptions{})
					return err
				},
			},
		},
		{
			name: "alice-apply-declares-d",
			steps: []step{
				func(o *Objects) error {
					_, err := o.Apply(ctx, alice, makeItemDoc("x", nil, lkal.Field{Key: "a", Value: lkal.Int(1)}), ApplyOptions{})
					return err
				},
				func(o *Objects) error {
					_, err := o.Apply(ctx, alice, makeItemDoc("x", nil, lkal.Field{Key: "a", Value: lkal.Int(1)}, lkal.Field{Key: "d", Value: lkal.Int(5)}), ApplyOptions{})
					return err
				},
			},
		},
		{
			name: "bob-apply-declares-d",
			steps: []step{
				func(o *Objects) error {
					_, err := o.Apply(ctx, alice, makeItemDoc("x", nil, lkal.Field{Key: "a", Value: lkal.Int(1)}), ApplyOptions{})
					return err
				},
				func(o *Objects) error {
					_, err := o.Apply(ctx, bob, makeItemDoc("x", nil, lkal.Field{Key: "d", Value: lkal.Int(5)}), ApplyOptions{})
					return err
				},
			},
		},
		{
			name: "patch-set-d-same",
			steps: []step{
				func(o *Objects) error {
					_, err := o.Apply(ctx, alice, makeItemDoc("x", nil, lkal.Field{Key: "a", Value: lkal.Int(1)}), ApplyOptions{})
					return err
				},
				func(o *Objects) error {
					_, err := o.Patch(ctx, bob, objID, []patch.Op{{Kind: patch.OpSet, Path: "spec/d", Value: lkal.Int(5)}})
					return err
				},
			},
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			run := func(strip bool) ([]byte, []byte) {
				objs, st := newDefaultedTestObjects(ks)
				for i, s := range sc.steps {
					var err error
					if strip {
						err = s(objs)
					} else {
						err = withStripErr(noopStrip, func() error { return s(objs) })
					}
					if err != nil {
						t.Fatalf("strip=%v step %d: %v", strip, i, err)
					}
				}
				o, _, _ := st.Get(ctx, objKey, 0)
				w, _, _ := st.Get(ctx, ownKey, 0)
				return o.Value, w.Value
			}
			gotO, gotOwn := run(true)
			refO, refOwn := run(false)
			if !bytes.Equal(gotO, refO) {
				t.Errorf("o/ byte mismatch:\nstrip: %s\nref  : %s", gotO, refO)
			}
			if !bytes.Equal(gotOwn, refOwn) {
				t.Errorf("own/ byte mismatch:\nstrip: %s\nref  : %s", gotOwn, refOwn)
			}
		})
	}
}
