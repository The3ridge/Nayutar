package wire_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/wire"
)

const (
	testDocExpect  = "ksg-doc-v1:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testLeafExpect = "ksg-tok-v1:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func assertSchemaErrorCode(t *testing.T, err error, wantCode, wantPath string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want schema error %s at %q", wantCode, wantPath)
	}
	var el *lkal.ErrorList
	if !errors.As(err, &el) {
		t.Fatalf("got %T (%v), want *lkal.ErrorList with %s at %q", err, err, wantCode, wantPath)
	}
	for _, e := range el.Errors {
		if e.Code == wantCode && (wantPath == "" || e.Path == wantPath) {
			return
		}
	}
	t.Fatalf("error list %v does not contain %s at %q", el, wantCode, wantPath)
}

func TestWireSchemasHeaderV03(t *testing.T) {
	schemas := []struct {
		name string
		raw  []byte
	}{
		{name: "error.schema.lkal", raw: wire.ErrorSchemaBytes()},
		{name: "explain.schema.lkal", raw: wire.ExplainSchemaBytes()},
		{name: "list.schema.lkal", raw: wire.ListSchemaBytes()},
		{name: "resolve.schema.lkal", raw: wire.ResolveSchemaBytes()},
		{name: "watch_event.schema.lkal", raw: wire.WatchEventSchemaBytes()},
	}
	for _, tc := range schemas {
		t.Run(tc.name, func(t *testing.T) {
			f, err := lkal.Parse(tc.name, tc.raw)
			if err != nil {
				t.Fatalf("lkal.Parse(%s): %v", tc.name, err)
			}
			var got string
			for _, fld := range f.Data().Fields {
				if fld.Key == "lkal-schema" {
					if s, ok := fld.Value.(lkal.String); ok {
						got = string(s)
					}
				}
			}
			if got != "0.3" {
				t.Fatalf("%s lkal-schema = %q, want %q", tc.name, got, "0.3")
			}
		})
	}
}

func TestWatchEventSchemaV03(t *testing.T) {
	validPayloads := []struct {
		name string
		json string
	}{
		{
			name: "put",
			json: `{"$lkal":"0.1","type":{"$enum":"put"},"revision":1,"object":{"meta":{"kind":"secret","name":"a","revision":1}}}`,
		},
		{
			name: "delete",
			json: `{"$lkal":"0.1","type":{"$enum":"delete"},"revision":1,"target":{"kind":"secret","name":"a"}}`,
		},
		{
			name: "bookmark_rev0",
			json: `{"$lkal":"0.1","type":{"$enum":"bookmark"},"revision":0}`,
		},
		{
			name: "bookmark_initial_events_end",
			json: `{"$lkal":"0.1","type":{"$enum":"bookmark"},"revision":2,"initialEventsEnd":true}`,
		},
		{
			name: "error",
			json: `{"$lkal":"0.1","type":{"$enum":"error"},"error":{"kind":{"$enum":"gone"},"status":410,"message":"compacted"}}`,
		},
	}
	for _, tc := range validPayloads {
		t.Run("valid_"+tc.name, func(t *testing.T) {
			f, err := lkal.FromJSON([]byte(tc.json))
			if err != nil {
				t.Fatalf("FromJSON: %v", err)
			}
			if err := wire.WatchEventSchema().Validate(f); err != nil {
				t.Fatalf("WatchEventSchema.Validate: %v", err)
			}
			if _, err := wire.DecodeWatchEvent([]byte(tc.json)); err != nil {
				t.Fatalf("DecodeWatchEvent: %v", err)
			}
		})
	}

	invalidPayloads := []struct {
		name     string
		json     string
		wantCode string
		wantPath string
	}{
		{
			name:     "put_missing_revision",
			json:     `{"$lkal":"0.1","type":{"$enum":"put"},"object":{"meta":{"kind":"secret","name":"a"}}}`,
			wantCode: "L502",
			wantPath: "revision",
		},
		{
			name:     "delete_missing_revision",
			json:     `{"$lkal":"0.1","type":{"$enum":"delete"},"target":{"kind":"secret","name":"a"}}`,
			wantCode: "L502",
			wantPath: "revision",
		},
		{
			name:     "bookmark_missing_revision",
			json:     `{"$lkal":"0.1","type":{"$enum":"bookmark"}}`,
			wantCode: "L502",
			wantPath: "revision",
		},
		{
			name:     "put_revision_zero",
			json:     `{"$lkal":"0.1","type":{"$enum":"put"},"revision":0,"object":{"meta":{"kind":"secret","name":"a"}}}`,
			wantCode: "L504",
			wantPath: "revision",
		},
		{
			name:     "error_with_revision",
			json:     `{"$lkal":"0.1","type":{"$enum":"error"},"revision":1,"error":{"kind":{"$enum":"gone"},"status":410,"message":"compacted"}}`,
			wantCode: "L503",
			wantPath: "revision",
		},
		{
			name:     "delete_revision_zero",
			json:     `{"$lkal":"0.1","type":{"$enum":"delete"},"revision":0,"target":{"kind":"secret","name":"a"}}`,
			wantCode: "L504",
			wantPath: "revision",
		},
		{
			name:     "put_missing_object",
			json:     `{"$lkal":"0.1","type":{"$enum":"put"},"revision":1}`,
			wantCode: "L502",
			wantPath: "object",
		},
		{
			name:     "put_with_target",
			json:     `{"$lkal":"0.1","type":{"$enum":"put"},"revision":1,"object":{"meta":{"kind":"secret","name":"a"}},"target":{"kind":"secret","name":"a"}}`,
			wantCode: "L503",
			wantPath: "target",
		},
		{
			name:     "put_with_error",
			json:     `{"$lkal":"0.1","type":{"$enum":"put"},"revision":1,"object":{"meta":{"kind":"secret","name":"a"}},"error":{"kind":{"$enum":"gone"},"status":410,"message":"x"}}`,
			wantCode: "L503",
			wantPath: "error",
		},
		{
			name:     "put_with_initial_events_end",
			json:     `{"$lkal":"0.1","type":{"$enum":"put"},"revision":1,"object":{"meta":{"kind":"secret","name":"a"}},"initialEventsEnd":false}`,
			wantCode: "L503",
			wantPath: "initialEventsEnd",
		},
		{
			name:     "delete_missing_target",
			json:     `{"$lkal":"0.1","type":{"$enum":"delete"},"revision":1}`,
			wantCode: "L502",
			wantPath: "target",
		},
		{
			name:     "delete_with_object",
			json:     `{"$lkal":"0.1","type":{"$enum":"delete"},"revision":1,"target":{"kind":"secret","name":"a"},"object":{"meta":{"kind":"secret","name":"a"}}}`,
			wantCode: "L503",
			wantPath: "object",
		},
		{
			name:     "delete_with_error",
			json:     `{"$lkal":"0.1","type":{"$enum":"delete"},"revision":1,"target":{"kind":"secret","name":"a"},"error":{"kind":{"$enum":"gone"},"status":410,"message":"x"}}`,
			wantCode: "L503",
			wantPath: "error",
		},
		{
			name:     "delete_with_initial_events_end",
			json:     `{"$lkal":"0.1","type":{"$enum":"delete"},"revision":1,"target":{"kind":"secret","name":"a"},"initialEventsEnd":true}`,
			wantCode: "L503",
			wantPath: "initialEventsEnd",
		},
		{
			name:     "bookmark_with_object",
			json:     `{"$lkal":"0.1","type":{"$enum":"bookmark"},"revision":1,"object":{"meta":{"kind":"secret","name":"a"}}}`,
			wantCode: "L503",
			wantPath: "object",
		},
		{
			name:     "bookmark_with_target",
			json:     `{"$lkal":"0.1","type":{"$enum":"bookmark"},"revision":1,"target":{"kind":"secret","name":"a"}}`,
			wantCode: "L503",
			wantPath: "target",
		},
		{
			name:     "bookmark_with_error",
			json:     `{"$lkal":"0.1","type":{"$enum":"bookmark"},"revision":1,"error":{"kind":{"$enum":"gone"},"status":410,"message":"x"}}`,
			wantCode: "L503",
			wantPath: "error",
		},
		{
			name:     "error_missing_error",
			json:     `{"$lkal":"0.1","type":{"$enum":"error"}}`,
			wantCode: "L502",
			wantPath: "error",
		},
		{
			name:     "error_with_initial_events_end",
			json:     `{"$lkal":"0.1","type":{"$enum":"error"},"initialEventsEnd":true,"error":{"kind":{"$enum":"gone"},"status":410,"message":"compacted"}}`,
			wantCode: "L503",
			wantPath: "initialEventsEnd",
		},
		{
			name:     "error_with_object",
			json:     `{"$lkal":"0.1","type":{"$enum":"error"},"object":{"meta":{"kind":"secret","name":"a"}},"error":{"kind":{"$enum":"gone"},"status":410,"message":"compacted"}}`,
			wantCode: "L503",
			wantPath: "object",
		},
		{
			name:     "error_with_target",
			json:     `{"$lkal":"0.1","type":{"$enum":"error"},"target":{"kind":"secret","name":"a"},"error":{"kind":{"$enum":"gone"},"status":410,"message":"compacted"}}`,
			wantCode: "L503",
			wantPath: "target",
		},
	}
	for _, tc := range invalidPayloads {
		t.Run(tc.name, func(t *testing.T) {
			f, err := lkal.FromJSON([]byte(tc.json))
			if err != nil {
				t.Fatalf("FromJSON: %v", err)
			}
			assertSchemaErrorCode(t, wire.WatchEventSchema().Validate(f), tc.wantCode, tc.wantPath)
			_, err = wire.DecodeWatchEvent([]byte(tc.json))
			assertSchemaErrorCode(t, err, tc.wantCode, tc.wantPath)
		})
	}
}

func TestExplainSchemaV03(t *testing.T) {
	validPayloads := []struct {
		name string
		json string
	}{
		{
			name: "owned_created",
			json: `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"owned"},"owner":"User:alice","origin":{"$enum":"created"},"expect":"` + testLeafExpect + `"}}}`,
		},
		{
			name: "unowned",
			json: `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"unowned"},"expect":"` + testLeafExpect + `"}}}`,
		},
		{
			name: "defaulted",
			json: `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"defaulted"},"expect":"` + testLeafExpect + `"}}}`,
		},
	}
	for _, tc := range validPayloads {
		t.Run("valid_"+tc.name, func(t *testing.T) {
			f, err := lkal.FromJSON([]byte(tc.json))
			if err != nil {
				t.Fatalf("FromJSON: %v", err)
			}
			if err := wire.ExplainSchema().Validate(f); err != nil {
				t.Fatalf("ExplainSchema.Validate: %v", err)
			}
			if _, err := wire.DecodeExplain([]byte(tc.json)); err != nil {
				t.Fatalf("DecodeExplain: %v", err)
			}
		})
	}

	invalidPayloads := []struct {
		name     string
		json     string
		wantCode string
		wantPath string
	}{
		{
			name:     "owned_missing_owner",
			json:     `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"owned"},"origin":{"$enum":"created"},"expect":"` + testLeafExpect + `"}}}`,
			wantCode: "L502",
			wantPath: `leaves/"spec/replicas"/owner`,
		},
		{
			name:     "owned_missing_origin",
			json:     `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"owned"},"owner":"User:alice","expect":"` + testLeafExpect + `"}}}`,
			wantCode: "L502",
			wantPath: `leaves/"spec/replicas"/origin`,
		},
		{
			name:     "unowned_with_owner",
			json:     `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"unowned"},"owner":"User:alice","expect":"` + testLeafExpect + `"}}}`,
			wantCode: "L503",
			wantPath: `leaves/"spec/replicas"/owner`,
		},
		{
			name:     "unowned_with_origin",
			json:     `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"unowned"},"origin":{"$enum":"created"},"expect":"` + testLeafExpect + `"}}}`,
			wantCode: "L503",
			wantPath: `leaves/"spec/replicas"/origin`,
		},
		{
			name:     "defaulted_with_owner",
			json:     `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"defaulted"},"owner":"User:alice","expect":"` + testLeafExpect + `"}}}`,
			wantCode: "L503",
			wantPath: `leaves/"spec/replicas"/owner`,
		},
		{
			name:     "defaulted_with_origin",
			json:     `{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"defaulted"},"origin":{"$enum":"modified"},"expect":"` + testLeafExpect + `"}}}`,
			wantCode: "L503",
			wantPath: `leaves/"spec/replicas"/origin`,
		},
	}
	for _, tc := range invalidPayloads {
		t.Run(tc.name, func(t *testing.T) {
			f, err := lkal.FromJSON([]byte(tc.json))
			if err != nil {
				t.Fatalf("FromJSON: %v", err)
			}
			assertSchemaErrorCode(t, wire.ExplainSchema().Validate(f), tc.wantCode, tc.wantPath)
			_, err = wire.DecodeExplain([]byte(tc.json))
			assertSchemaErrorCode(t, err, tc.wantCode, tc.wantPath)
		})
	}

	p, err := ownership.ParsePath("spec/replicas")
	if err != nil {
		t.Fatalf("ParsePath: %v", err)
	}
	badEncodeExplains := []ownership.Explanation{
		{
			Revision: 1, OwnerRevision: 1, Expect: testDocExpect, DefaultOwner: "User:alice",
			Leaves: []ownership.LeafExplanation{{Path: p, State: ownership.StateOwned, Origin: ownership.OriginCreated, Expect: testLeafExpect}},
		},
		{
			Revision: 1, OwnerRevision: 1, Expect: testDocExpect, DefaultOwner: "User:alice",
			Leaves: []ownership.LeafExplanation{{Path: p, State: ownership.StateUnowned, Owner: "User:alice", Expect: testLeafExpect}},
		},
		{
			Revision: 1, OwnerRevision: 1, Expect: testDocExpect, DefaultOwner: "User:alice",
			Leaves: []ownership.LeafExplanation{{Path: p, State: ownership.StateDefaulted, Origin: ownership.OriginModified, Expect: testLeafExpect}},
		},
	}
	for i, exp := range badEncodeExplains {
		if _, err := wire.EncodeExplain(exp); err == nil {
			t.Errorf("EncodeExplain invalid[%d] unexpectedly succeeded", i)
		}
	}
}

func TestWatchEventSchemaV03MutationControl(t *testing.T) {
	orig := wire.WatchEventSchemaBytes()

	t.Run("remove_discriminator_and_variants", func(t *testing.T) {
		if !bytes.Contains(orig, []byte(`discriminator = "type"`)) {
			t.Fatal(`discriminator = "type" not found in watch_event.schema.lkal`)
		}
		rootIdx := bytes.Index(orig, []byte("\nroot {"))
		if rootIdx < 0 {
			t.Fatal("root block not found in watch_event.schema.lkal")
		}
		mutated := append(bytes.Clone(orig[:rootIdx]), []byte(`
root {
  field "type" {
    type = .enum
    required = true
    values = [.put, .delete, .bookmark, .error]
  }
  field "revision" {
    type = .int
    min = 0
  }
  field "initialEventsEnd" { type = .bool }
  field "object" {
    type = .record
    open = true
  }
  field "target" { use = &def/target }
  field "error" { use = &def/error }
}
`)...)
		ms, err := schema.Compile("mutated-watch-event.schema.lkal", mutated)
		if err != nil {
			t.Fatalf("Compile mutated schema: %v", err)
		}
		for _, raw := range []string{
			`{"$lkal":"0.1","type":{"$enum":"error"},"revision":1,"error":{"kind":{"$enum":"gone"},"status":410,"message":"compacted"}}`,
			`{"$lkal":"0.1","type":{"$enum":"put"},"revision":0,"object":{"meta":{"kind":"secret","name":"a"}}}`,
			`{"$lkal":"0.1","type":{"$enum":"bookmark"}}`,
		} {
			f, err := lkal.FromJSON([]byte(raw))
			if err != nil {
				t.Fatalf("FromJSON: %v", err)
			}
			if err := ms.Validate(f); err != nil {
				t.Fatalf("mutated schema unexpectedly rejected %s: %v", raw, err)
			}
		}
	})

	t.Run("remove_revision_required", func(t *testing.T) {
		oldBlock := []byte("    field \"revision\" {\n      type = .int\n      required = true\n")
		newBlock := []byte("    field \"revision\" {\n      type = .int\n")
		if bytes.Count(orig, oldBlock) != 3 {
			t.Fatalf("expected 3 required revision blocks in watch_event.schema.lkal, got %d", bytes.Count(orig, oldBlock))
		}
		mutated := bytes.ReplaceAll(orig, oldBlock, newBlock)
		ms, err := schema.Compile("mutated-watch-event-noreq.schema.lkal", mutated)
		if err != nil {
			t.Fatalf("Compile mutated schema: %v", err)
		}
		for _, raw := range []string{
			`{"$lkal":"0.1","type":{"$enum":"put"},"object":{"meta":{"kind":"secret","name":"a"}}}`,
			`{"$lkal":"0.1","type":{"$enum":"delete"},"target":{"kind":"secret","name":"a"}}`,
			`{"$lkal":"0.1","type":{"$enum":"bookmark"}}`,
		} {
			f, err := lkal.FromJSON([]byte(raw))
			if err != nil {
				t.Fatalf("FromJSON: %v", err)
			}
			if err := ms.Validate(f); err != nil {
				t.Fatalf("mutated schema unexpectedly rejected %s: %v", raw, err)
			}
		}
	})
}

func TestExplainSchemaV03MutationControl(t *testing.T) {
	orig := wire.ExplainSchemaBytes()
	if !bytes.Contains(orig, []byte(`discriminator = "state"`)) {
		t.Fatal(`discriminator = "state" not found in explain.schema.lkal`)
	}
	defIdx := bytes.Index(orig, []byte(`def "leaf" {`))
	rootIdx := bytes.Index(orig, []byte("\nroot {"))
	if defIdx < 0 || rootIdx < 0 || rootIdx <= defIdx {
		t.Fatal("def leaf or root block not found in explain.schema.lkal")
	}
	mutated := make([]byte, 0, len(orig))
	mutated = append(mutated, orig[:defIdx]...)
	mutated = append(mutated, []byte(`def "leaf" {
  type = .record
  field "state" {
    type = .enum
    required = true
    values = [.owned, .unowned, .defaulted]
  }
  field "owner" {
    type = .string
    min-length = 1
  }
  field "origin" {
    type = .enum
    values = [.created, .modified]
  }
  field "expect" {
    type = .string
    required = true
    pattern = "ksg-tok-v1:[0-9a-f]{64}"
  }
}
`)...)
	mutated = append(mutated, orig[rootIdx:]...)
	ms, err := schema.Compile("mutated-explain.schema.lkal", mutated)
	if err != nil {
		t.Fatalf("Compile mutated schema: %v", err)
	}
	for _, raw := range []string{
		`{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"owned"},"origin":{"$enum":"created"},"expect":"` + testLeafExpect + `"}}}`,
		`{"$lkal":"0.1","revision":2,"ownerRevision":3,"expect":"` + testDocExpect + `","defaultOwner":"User:alice","leaves":{"spec/replicas":{"state":{"$enum":"unowned"},"owner":"User:alice","expect":"` + testLeafExpect + `"}}}`,
	} {
		f, err := lkal.FromJSON([]byte(raw))
		if err != nil {
			t.Fatalf("FromJSON: %v", err)
		}
		if err := ms.Validate(f); err != nil {
			t.Fatalf("mutated schema unexpectedly rejected %s: %v", raw, err)
		}
	}
}
