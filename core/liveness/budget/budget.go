// Package budget implements a pure sliding-window eviction rate budget.
package budget

import (
	"math"
	"slices"
)

// Limit returns max(1, ceil(totalNodes*percent/100)), saturating at math.MaxInt.
// Non-positive totalNodes or percent returns 1.
func Limit(totalNodes, percent int) int {
	if totalNodes <= 0 || percent <= 0 {
		return 1
	}
	qN, rN := totalNodes/100, totalNodes%100
	qP, rP := percent/100, percent%100
	base := 100 * qN
	if qP > 0 && base > math.MaxInt/qP {
		return math.MaxInt
	}
	res := satAdd(base*qP, qN*rP)
	res = satAdd(res, qP*rN)
	res = satAdd(res, (rN*rP+99)/100)
	return max(1, res)
}

func satAdd(a, b int) int {
	if a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

// Grant prunes entries not newer than now-window and, if fewer than limit remain, records now.
// Inputs outside the non-negative domain return an unchanged copy of granted and ok=false.
func Grant(granted []int64, now, window int64, limit int) (next []int64, ok bool) {
	if now < 0 || window < 0 || limit < 0 {
		return slices.Clone(granted), false
	}
	for _, e := range granted {
		if e < 0 {
			return slices.Clone(granted), false
		}
	}
	kept := make([]int64, 0, len(granted)+1)
	cutoff := now - window
	for _, e := range granted {
		if e > cutoff {
			kept = append(kept, e)
		}
	}
	if len(kept) >= limit {
		return kept, false
	}
	idx := len(kept)
	for i, e := range kept {
		if e > now {
			idx = i
			break
		}
	}
	kept = append(kept, 0)
	copy(kept[idx+1:], kept[idx:])
	kept[idx] = now
	return kept, true
}
