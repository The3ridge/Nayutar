package liveness

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

func recordsEqual(a, b Record) bool {
	return a.Node == b.Node &&
		a.State == b.State &&
		a.Since == b.Since &&
		slices.Equal(a.Topology, b.Topology) &&
		a.Evictable == b.Evictable &&
		a.ModRev == b.ModRev
}

func makeSegments(n int, seg string) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = seg
	}
	return out
}

func TestValidateTopologyAndSchemaAgreement(t *testing.T) {
	maxSeg := strings.Repeat("a", MaxTopologySegmentLen)
	tooLongSeg := strings.Repeat("a", MaxTopologySegmentLen+1)

	cases := []struct {
		name    string
		path    []string
		wantErr bool
	}{
		{"nil", nil, true},
		{"empty", []string{}, true},
		{"single-1-byte", []string{"a"}, false},
		{"single-digit", []string{"0"}, false},
		{"single-hyphenated", []string{"rack-a1"}, false},
		{"single-63-bytes", []string{maxSeg}, false},
		{"single-64-bytes", []string{tooLongSeg}, true},
		{"multi-level", []string{"zone-a", "rack-01", "sw-02", "nvlink-0"}, false},
		{"duplicate-labels-across-levels", []string{"pod-0", "0", "0"}, false},
		{"same-label-twice", []string{"east", "east"}, false},
		{"max-depth-16-short", makeSegments(16, "r0"), false},
		{"max-depth-16-max-bytes", makeSegments(16, maxSeg), false},
		{"depth-17", makeSegments(17, "r0"), true},
		{"empty-segment", []string{"zone-a", ""}, true},
		{"uppercase", []string{"zone-a", "Rack-1"}, true},
		{"dot", []string{"zone.a"}, true},
		{"slash", []string{"zone-a/rack-1"}, true},
		{"underscore", []string{"zone_a"}, true},
		{"dollar", []string{"$zone"}, true},
		{"percent", []string{"zone%20a"}, true},
		{"space", []string{"zone a"}, true},
		{"control-char", []string{"zone\na"}, true},
		{"leading-dash", []string{"-zone"}, true},
		{"trailing-dash", []string{"zone-"}, true},
		{"single-dash", []string{"-"}, true},
		{"non-ascii", []string{"zone-é"}, true},
		{"bad-later-segment", []string{"zone-a", "rack-1", "BAD"}, true},
		{"64-byte-later-segment", []string{"zone-a", tooLongSeg}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateTopology(tc.path)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidTopology) {
					t.Fatalf("ValidateTopology(%q) = %v, want ErrInvalidTopology", tc.path, err)
				}
			} else if err != nil {
				t.Fatalf("ValidateTopology(%q) = %v, want nil", tc.path, err)
			}

			topoList := make(lkal.List, len(tc.path))
			for i, seg := range tc.path {
				topoList[i] = lkal.String(seg)
			}
			doc := lkal.Record{
				Fields: []lkal.Field{
					{Key: "evictable", Value: lkal.Bool(false)},
					{Key: "since", Value: lkal.Int(0)},
					{Key: "state", Value: lkal.Enum("ready")},
					{Key: "topology", Value: topoList},
				},
			}
			schemaErr := nodeSchema.ValidateValue(doc)
			if (schemaErr != nil) != tc.wantErr {
				t.Fatalf("nodeSchema.ValidateValue(%q) = %v, wantErr=%v (disagrees with ValidateTopology)", tc.path, schemaErr, tc.wantErr)
			}
		})
	}
}

func TestFailureDomainAndSameDomainAtDepth(t *testing.T) {
	t.Run("FailureDomain", func(t *testing.T) {
		path := []string{"zone-a", "rack-1", "nvlink-0"}
		cases := []struct {
			name  string
			in    []string
			depth int
			want  []string
		}{
			{"depth-0-full", path, 0, []string{"zone-a", "rack-1", "nvlink-0"}},
			{"negative-depth-full", path, -1, []string{"zone-a", "rack-1", "nvlink-0"}},
			{"depth-1", path, 1, []string{"zone-a"}},
			{"depth-2", path, 2, []string{"zone-a", "rack-1"}},
			{"depth-3-exact", path, 3, []string{"zone-a", "rack-1", "nvlink-0"}},
			{"depth-greater-than-len", path, 5, []string{"zone-a", "rack-1", "nvlink-0"}},
			{"short-path-depth-2", []string{"zone-a"}, 2, []string{"zone-a"}},
			{"nil-path-depth-0", nil, 0, nil},
			{"nil-path-depth-2", nil, 2, nil},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				inCopy := slices.Clone(tc.in)
				got := FailureDomain(inCopy, tc.depth)
				if !slices.Equal(got, tc.want) {
					t.Fatalf("FailureDomain(%q, %d) = %q, want %q", tc.in, tc.depth, got, tc.want)
				}
				if len(got) > 0 {
					got[0] = "mutated"
					if !slices.Equal(inCopy, tc.in) {
						t.Fatalf("mutating FailureDomain result mutated input slice")
					}
				}
			})
		}
	})

	t.Run("SameDomainAtDepth", func(t *testing.T) {
		cases := []struct {
			name  string
			a, b  []string
			depth int
			want  bool
		}{
			{"depth-0-false", []string{"zone-a"}, []string{"zone-a"}, 0, false},
			{"negative-depth-false", []string{"zone-a"}, []string{"zone-a"}, -1, false},
			{"same-zone-same-rack-depth-1", []string{"zone-a", "rack-1"}, []string{"zone-a", "rack-2"}, 1, true},
			{"same-zone-same-rack-depth-2", []string{"zone-a", "rack-1", "nv-0"}, []string{"zone-a", "rack-1", "nv-1"}, 2, true},
			{"equal-lower-label-different-zone-depth-2", []string{"zone-a", "rack-1"}, []string{"zone-b", "rack-1"}, 2, false},
			{"equal-labels-at-different-depths", []string{"rack-1", "zone-a"}, []string{"zone-a", "rack-1"}, 1, false},
			{"same-label-across-levels-match", []string{"east", "east", "n0"}, []string{"east", "east", "n1"}, 2, true},
			{"shorter-a-depth-3-false", []string{"zone-a", "rack-1"}, []string{"zone-a", "rack-1", "nv-0"}, 3, false},
			{"shorter-b-depth-3-false", []string{"zone-a", "rack-1", "nv-0"}, []string{"zone-a", "rack-1"}, 3, false},
			{"both-shorter-depth-3-false", []string{"zone-a", "rack-1"}, []string{"zone-a", "rack-1"}, 3, false},
			{"heterogeneous-cpu-gpu-depth-2-true", []string{"zone-a", "rack-1"}, []string{"zone-a", "rack-1", "nv-0"}, 2, true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := SameDomainAtDepth(tc.a, tc.b, tc.depth); got != tc.want {
					t.Fatalf("SameDomainAtDepth(%q, %q, %d) = %v, want %v", tc.a, tc.b, tc.depth, got, tc.want)
				}
			})
		}
	})
}

func TestRecordEncodeDecodeRoundTrip(t *testing.T) {
	states := []detector.State{
		detector.StatePending,
		detector.StateReady,
		detector.StateNotReady,
	}
	flags := []bool{false, true}
	sinces := []int64{0, 1700000000000, maxSafeInt - 1}
	topologies := [][]string{
		{"r1"},
		{"zone-a", "rack-01"},
		{"zone-a", "rack-01", "sw-02", "nvlink-0"},
		{"east", "east"},
		makeSegments(MaxTopologyDepth, strings.Repeat("a", MaxTopologySegmentLen)),
	}

	for _, st := range states {
		for _, evictable := range flags {
			for _, since := range sinces {
				for _, topo := range topologies {
					want := Record{
						Node:      "node-1.rack-a",
						State:     st,
						Since:     since,
						Topology:  slices.Clone(topo),
						Evictable: evictable,
						ModRev:    42,
					}
					enc, err := encodeRecord(want)
					if err != nil {
						t.Fatalf("encodeRecord(%+v): %v", want, err)
					}
					got, err := DecodeRecord(want.Node, enc, want.ModRev)
					if err != nil {
						t.Fatalf("DecodeRecord(%q): %v", enc, err)
					}
					if !recordsEqual(got, want) {
						t.Fatalf("round trip got %+v, want %+v", got, want)
					}
					reenc, err := encodeRecord(got)
					if err != nil || !bytes.Equal(reenc, enc) {
						t.Fatalf("canonical re-encode mismatch: got %q err %v, want %q", reenc, err, enc)
					}
				}
			}
		}
	}
}

func TestRecordGoldenValues(t *testing.T) {
	tests := []struct {
		name string
		rec  Record
		want string
	}{
		{
			name: "pending",
			rec: Record{
				Node:      "n1",
				State:     detector.StatePending,
				Since:     1700000000000,
				Topology:  []string{"r1"},
				Evictable: false,
			},
			want: `{"$lkal":"0.1","evictable":false,"since":1700000000000,"state":{"$enum":"pending"},"topology":["r1"]}`,
		},
		{
			name: "ready-multilevel",
			rec: Record{
				Node:      "n1",
				State:     detector.StateReady,
				Since:     1700000000000,
				Topology:  []string{"zone-a", "rack-01"},
				Evictable: false,
			},
			want: `{"$lkal":"0.1","evictable":false,"since":1700000000000,"state":{"$enum":"ready"},"topology":["zone-a","rack-01"]}`,
		},
		{
			name: "notready-evictable",
			rec: Record{
				Node:      "n1",
				State:     detector.StateNotReady,
				Since:     1700000000000,
				Topology:  []string{"zone-a", "rack-01", "sw-02", "nvlink-0"},
				Evictable: true,
			},
			want: `{"$lkal":"0.1","evictable":true,"since":1700000000000,"state":{"$enum":"notready"},"topology":["zone-a","rack-01","sw-02","nvlink-0"]}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeRecord(tc.rec)
			if err != nil {
				t.Fatalf("encodeRecord: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("encodeRecord = %s, want %s", got, tc.want)
			}
			dec, err := DecodeRecord(tc.rec.Node, []byte(tc.want), 9)
			if err != nil {
				t.Fatalf("DecodeRecord: %v", err)
			}
			wantRec := tc.rec
			wantRec.ModRev = 9
			if !recordsEqual(dec, wantRec) {
				t.Fatalf("DecodeRecord = %+v, want %+v", dec, wantRec)
			}
		})
	}
}

func TestDecodeRecordRejections(t *testing.T) {
	depth17JSON := `"` + strings.Join(makeSegments(17, "r0"), `","`) + `"`
	badValues := []struct {
		name string
		raw  string
	}{
		{"empty", ``},
		{"null", `null`},
		{"not-json", `not json`},
		{"empty-object", `{}`},
		{"old-rack-only", `{"$lkal":"0.1","evictable":false,"rack":"r1","since":0,"state":{"$enum":"ready"}}`},
		{"mixed-rack-and-topology", `{"$lkal":"0.1","evictable":false,"rack":"r1","since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"unknown-member", `{"$lkal":"0.1","evictable":false,"extra":1,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"unknown-state-member", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready","extra":1},"topology":["r1"]}`},
		{"missing-lkal", `{"evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"missing-evictable", `{"$lkal":"0.1","since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"missing-topology", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"}}`},
		{"missing-since", `{"$lkal":"0.1","evictable":false,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"missing-state", `{"$lkal":"0.1","evictable":false,"since":0,"topology":["r1"]}`},
		{"missing-enum", `{"$lkal":"0.1","evictable":false,"since":0,"state":{},"topology":["r1"]}`},
		{"null-lkal", `{"$lkal":null,"evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"null-evictable", `{"$lkal":"0.1","evictable":null,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"null-topology", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":null}`},
		{"string-topology", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":"r1"}`},
		{"null-since", `{"$lkal":"0.1","evictable":false,"since":null,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"null-state", `{"$lkal":"0.1","evictable":false,"since":0,"state":null,"topology":["r1"]}`},
		{"null-enum", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":null},"topology":["r1"]}`},
		{"wrong-lkal", `{"$lkal":"0.2","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"unknown-state", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"active"},"topology":["r1"]}`},
		{"empty-state", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":""},"topology":["r1"]}`},
		{"fractional-since", `{"$lkal":"0.1","evictable":false,"since":1.5,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"decimal-zero-since", `{"$lkal":"0.1","evictable":false,"since":1.0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"exponent-since", `{"$lkal":"0.1","evictable":false,"since":1e2,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"string-since", `{"$lkal":"0.1","evictable":false,"since":"0","state":{"$enum":"ready"},"topology":["r1"]}`},
		{"negative-since", `{"$lkal":"0.1","evictable":false,"since":-1,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"too-large-since", `{"$lkal":"0.1","evictable":false,"since":9007199254740992,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"empty-topology", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":[]}`},
		{"depth-17-topology", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":[` + depth17JSON + `]}`},
		{"empty-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":[""]}`},
		{"null-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1",null]}`},
		{"int-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":[1]}`},
		{"leading-dash-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["-r1"]}`},
		{"trailing-dash-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1-"]}`},
		{"uppercase-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["R1"]}`},
		{"dot-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r.1"]}`},
		{"slash-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["z/r1"]}`},
		{"underscore-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r_1"]}`},
		{"too-long-segment", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["` + strings.Repeat("a", 64) + `"]}`},
		{"trailing-garbage", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]} trailing`},
		{"trailing-object", `{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]} {}`},
		{"duplicate-member", `{"$lkal":"0.1","$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"whitespace", `{ "$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		{"wrong-order", `{"$lkal":"0.1","topology":["r1"],"evictable":false,"since":0,"state":{"$enum":"ready"}}`},
	}

	for _, tc := range badValues {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeRecord("n1", []byte(tc.raw), 1)
			if !errors.Is(err, ErrCorruptRecord) {
				t.Fatalf("DecodeRecord(%q) = %v, want ErrCorruptRecord", tc.raw, err)
			}
			if !strings.Contains(err.Error(), "/sys/nodes/n1") {
				t.Fatalf("DecodeRecord error %q missing key context", err.Error())
			}
		})
	}

	if _, err := DecodeRecord("BAD", []byte(`{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`), 1); !errors.Is(err, keyspace.ErrInvalid) {
		t.Fatalf("DecodeRecord with invalid node = %v, want keyspace.ErrInvalid", err)
	}
}

func TestBudgetEncodeDecodeRoundTripAndGolden(t *testing.T) {
	cases := []struct {
		name    string
		granted []int64
		want    string
	}{
		{"empty-nil", nil, `{"$lkal":"0.1","granted":[]}`},
		{"empty-slice", []int64{}, `{"$lkal":"0.1","granted":[]}`},
		{"single", []int64{0}, `{"$lkal":"0.1","granted":[0]}`},
		{"golden", []int64{1700000000000, 1700000000500}, `{"$lkal":"0.1","granted":[1700000000000,1700000000500]}`},
		{"equal-entries", []int64{500, 500, maxSafeInt - 1}, `{"$lkal":"0.1","granted":[500,500,9007199254740991]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			enc, err := encodeBudget(tc.granted)
			if err != nil {
				t.Fatalf("encodeBudget(%v): %v", tc.granted, err)
			}
			if string(enc) != tc.want {
				t.Fatalf("encodeBudget = %s, want %s", enc, tc.want)
			}
			dec, err := decodeBudget(keyspace.EvictionBudgetKey, enc)
			if err != nil {
				t.Fatalf("decodeBudget(%s): %v", enc, err)
			}
			if len(dec) != len(tc.granted) {
				t.Fatalf("decodeBudget len = %d, want %d", len(dec), len(tc.granted))
			}
			for i := range dec {
				if dec[i] != tc.granted[i] {
					t.Fatalf("decodeBudget[%d] = %d, want %d", i, dec[i], tc.granted[i])
				}
			}
			reenc, err := encodeBudget(dec)
			if err != nil || !bytes.Equal(reenc, enc) {
				t.Fatalf("re-encode = (%s, %v), want %s", reenc, err, enc)
			}
		})
	}
}

func TestDecodeBudgetRejections(t *testing.T) {
	badValues := []struct {
		name string
		raw  string
	}{
		{"empty", ``},
		{"null", `null`},
		{"not-json", `not json`},
		{"empty-object", `{}`},
		{"unknown-member", `{"$lkal":"0.1","extra":1,"granted":[]}`},
		{"missing-lkal", `{"granted":[]}`},
		{"missing-granted", `{"$lkal":"0.1"}`},
		{"null-granted", `{"$lkal":"0.1","granted":null}`},
		{"null-element", `{"$lkal":"0.1","granted":[1,null]}`},
		{"wrong-lkal", `{"$lkal":"0.2","granted":[]}`},
		{"fractional-entry", `{"$lkal":"0.1","granted":[1.5]}`},
		{"decimal-entry", `{"$lkal":"0.1","granted":[1.0]}`},
		{"exponent-entry", `{"$lkal":"0.1","granted":[1e2]}`},
		{"string-entry", `{"$lkal":"0.1","granted":["100"]}`},
		{"negative-entry", `{"$lkal":"0.1","granted":[-1]}`},
		{"too-large-entry", `{"$lkal":"0.1","granted":[9007199254740992]}`},
		{"descending", `{"$lkal":"0.1","granted":[200,100]}`},
		{"trailing-data", `{"$lkal":"0.1","granted":[]} trailing`},
		{"whitespace", `{"$lkal":"0.1","granted": []}`},
		{"wrong-order", `{"granted":[],"$lkal":"0.1"}`},
	}

	for _, tc := range badValues {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeBudget(keyspace.EvictionBudgetKey, []byte(tc.raw))
			if !errors.Is(err, ErrCorruptRecord) {
				t.Fatalf("decodeBudget(%q) = %v, want ErrCorruptRecord", tc.raw, err)
			}
			if !strings.Contains(err.Error(), keyspace.EvictionBudgetKey) {
				t.Fatalf("decodeBudget error %q missing key context", err.Error())
			}
		})
	}
}

func requireRev(*store.Rev) {}

func TestRecordModRevIsStoreRev(t *testing.T) {
	var r Record
	requireRev(&r.ModRev)
}
