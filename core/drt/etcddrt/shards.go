// Package etcddrt runs the store differential tests against independent three-member etcd clusters.
package etcddrt

import (
	"fmt"
	"strconv"
)

// DefaultShards is the default number of independent etcd clusters used to shard store DRT cases.
const DefaultShards = 4

// ShardsEnv overrides DefaultShards when set to a positive integer.
const ShardsEnv = "NAYUTAR_ETCD_DRT_SHARDS"

// ParseShardCount resolves the worker shard count from raw and caps it at cases.
func ParseShardCount(raw string, cases int) (int, error) {
	if cases < 1 {
		return 0, fmt.Errorf("cases must be >= 1, got %d", cases)
	}
	if raw == "" {
		return min(DefaultShards, max(1, cases)), nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", ShardsEnv, err)
	}
	if n < 1 {
		return 0, fmt.Errorf("%s must be >= 1, got %d", ShardsEnv, n)
	}
	return min(n, cases), nil
}

// ShardRanges partitions [0, cases) into shards contiguous, non-empty [start, end) slices.
func ShardRanges(cases, shards int) [][2]int {
	if cases < 1 || shards < 1 {
		return nil
	}
	if shards > cases {
		shards = cases
	}
	base := cases / shards
	rem := cases % shards
	ranges := make([][2]int, shards)
	start := 0
	for i := range shards {
		size := base
		if i < rem {
			size++
		}
		ranges[i] = [2]int{start, start + size}
		start += size
	}
	return ranges
}
