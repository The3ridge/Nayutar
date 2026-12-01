package etcddrt

import "testing"

func TestParseShardCount(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		cases   int
		want    int
		wantErr bool
	}{
		{name: "default with 1000 cases", raw: "", cases: 1000, want: 4},
		{name: "default with 4 cases", raw: "", cases: 4, want: 4},
		{name: "default capped by 3 cases", raw: "", cases: 3, want: 3},
		{name: "default capped by 1 case", raw: "", cases: 1, want: 1},
		{name: "override 1", raw: "1", cases: 100, want: 1},
		{name: "override 8", raw: "8", cases: 100, want: 8},
		{name: "override capped by cases", raw: "8", cases: 3, want: 3},
		{name: "invalid zero", raw: "0", cases: 10, wantErr: true},
		{name: "invalid negative", raw: "-2", cases: 10, wantErr: true},
		{name: "invalid non-numeric", raw: "abc", cases: 10, wantErr: true},
		{name: "invalid float", raw: "2.5", cases: 10, wantErr: true},
		{name: "invalid zero cases", raw: "", cases: 0, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseShardCount(tc.raw, tc.cases)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseShardCount(%q, %d) = %d, want error", tc.raw, tc.cases, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseShardCount(%q, %d) unexpected error: %v", tc.raw, tc.cases, err)
			}
			if got != tc.want {
				t.Fatalf("ParseShardCount(%q, %d) = %d, want %d", tc.raw, tc.cases, got, tc.want)
			}
		})
	}
}

func TestShardRangesCoversEveryCaseOnce(t *testing.T) {
	for _, tc := range []struct {
		cases  int
		shards int
	}{
		{1, 1},
		{1, 4},
		{3, 4},
		{4, 4},
		{10, 4},
		{1000, 4},
		{10000, 4},
		{17, 5},
	} {
		ranges := ShardRanges(tc.cases, tc.shards)
		wantShards := min(tc.cases, tc.shards)
		if len(ranges) != wantShards {
			t.Fatalf("ShardRanges(%d, %d) len = %d, want %d", tc.cases, tc.shards, len(ranges), wantShards)
		}
		cursor := 0
		minSize, maxSize := tc.cases, 0
		for i, r := range ranges {
			if r[0] != cursor || r[1] <= r[0] {
				t.Fatalf("ShardRanges(%d, %d)[%d] = %v, expected contiguous non-empty starting at %d", tc.cases, tc.shards, i, r, cursor)
			}
			size := r[1] - r[0]
			minSize = min(minSize, size)
			maxSize = max(maxSize, size)
			cursor = r[1]
		}
		if cursor != tc.cases {
			t.Fatalf("ShardRanges(%d, %d) ended at %d, want %d", tc.cases, tc.shards, cursor, tc.cases)
		}
		if maxSize-minSize > 1 {
			t.Fatalf("ShardRanges(%d, %d) unbalanced: min=%d max=%d", tc.cases, tc.shards, minSize, maxSize)
		}
	}
}
