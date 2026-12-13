package budget

import (
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestLimit(t *testing.T) {
	tests := []struct {
		totalNodes int
		percent    int
		want       int
	}{
		{-5, 10, 1},
		{0, 10, 1},
		{1, 10, 1},
		{10, 10, 1},
		{11, 10, 2},
		{100, 30, 30},
		{101, 30, 31},
		{10, 0, 1},
		{10, -5, 1},
	}

	for _, tc := range tests {
		if got := Limit(tc.totalNodes, tc.percent); got != tc.want {
			t.Errorf("Limit(%d, %d) = %d, want %d", tc.totalNodes, tc.percent, got, tc.want)
		}
	}
}

func TestGrantTable(t *testing.T) {
	tests := []struct {
		name     string
		granted  []int64
		now      int64
		window   int64
		limit    int
		wantNext []int64
		wantOK   bool
	}{
		{
			name:     "empty slice granted",
			granted:  nil,
			now:      100,
			window:   60,
			limit:    2,
			wantNext: []int64{100},
			wantOK:   true,
		},
		{
			name:     "exact boundary now-window is pruned",
			granted:  []int64{40, 41},
			now:      100,
			window:   60,
			limit:    2,
			wantNext: []int64{41, 100},
			wantOK:   true,
		},
		{
			name:     "at limit after pruning denies",
			granted:  []int64{40, 41, 90},
			now:      100,
			window:   60,
			limit:    2,
			wantNext: []int64{41, 90},
			wantOK:   false,
		},
		{
			name:     "limit zero denies and prunes",
			granted:  []int64{10, 95},
			now:      100,
			window:   60,
			limit:    0,
			wantNext: []int64{95},
			wantOK:   false,
		},
		{
			name:     "now smaller than existing entries inserts before first strictly greater",
			granted:  []int64{50, 60, 60, 80},
			now:      60,
			window:   100,
			limit:    5,
			wantNext: []int64{50, 60, 60, 60, 80},
			wantOK:   true,
		},
		{
			name:     "now smaller than all kept inserts at front",
			granted:  []int64{50, 60},
			now:      40,
			window:   100,
			limit:    5,
			wantNext: []int64{40, 50, 60},
			wantOK:   true,
		},
		{
			name:     "unsorted input prunes without assuming order and inserts before first > now",
			granted:  []int64{80, 10, 50, 30, 70, 60},
			now:      55,
			window:   70, // cutoff = -15 -> all entries kept
			limit:    10,
			wantNext: []int64{55, 80, 10, 50, 30, 70, 60},
			wantOK:   true,
		},
		{
			name:     "unsorted input with pruning",
			granted:  []int64{80, 10, 50, 30, 70, 60},
			now:      55,
			window:   25, // cutoff = 30 -> 10 and 30 pruned; kept = [80, 50, 70, 60]
			limit:    5,
			wantNext: []int64{55, 80, 50, 70, 60},
			wantOK:   true,
		},
		{
			name:     "unsorted input inserts after equal elements before first strictly greater",
			granted:  []int64{40, 55, 55, 70, 35},
			now:      55,
			window:   30, // cutoff = 25 -> all kept
			limit:    6,
			wantNext: []int64{40, 55, 55, 55, 70, 35},
			wantOK:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Give input extra backing capacity to catch accidental in-place mutation.
			var input []int64
			var snapshot []int64
			if tc.granted != nil {
				backing := make([]int64, len(tc.granted)+4)
				copy(backing, tc.granted)
				backing[len(tc.granted)] = 999999
				input = backing[:len(tc.granted)]
				snapshot = slices.Clone(tc.granted)
			}

			gotNext, gotOK := Grant(input, tc.now, tc.window, tc.limit)
			if gotOK != tc.wantOK || !slices.Equal(gotNext, tc.wantNext) {
				t.Fatalf("Grant(%v, %d, %d, %d) = (%v, %v), want (%v, %v)",
					tc.granted, tc.now, tc.window, tc.limit, gotNext, gotOK, tc.wantNext, tc.wantOK)
			}
			if tc.granted != nil {
				if !slices.Equal(input, snapshot) {
					t.Fatalf("input slice mutated: got %v, want %v", input, snapshot)
				}
				if input[:cap(input)][len(tc.granted)] != 999999 {
					t.Fatalf("spare capacity of input slice mutated")
				}
			}
		})
	}
}

func TestGrantPropertyNonDecreasingNow(t *testing.T) {
	rng := rand.New(rand.NewPCG(0xbad6e7, 0x123456789abcdef0))

	for trial := range 500 {
		window := int64(1 + rng.IntN(500))
		limit := 1 + rng.IntN(10)
		var state []int64
		var allGranted []int64
		now := int64(0)

		for step := range 200 {
			now += int64(rng.IntN(80))
			prevCopy := slices.Clone(state)
			next, ok := Grant(state, now, window, limit)
			if !slices.Equal(state, prevCopy) {
				t.Fatalf("trial %d step %d: input slice mutated", trial, step)
			}
			if !slices.IsSorted(next) {
				t.Fatalf("trial %d step %d: next slice %v not sorted", trial, step, next)
			}
			if ok {
				allGranted = append(allGranted, now)
				if len(next) > limit {
					t.Fatalf("trial %d step %d: len(next)=%d > limit=%d", trial, step, len(next), limit)
				}
			} else if len(next) < limit {
				t.Fatalf("trial %d step %d: denied when len(next)=%d < limit=%d", trial, step, len(next), limit)
			}
			state = next

			// Check every window (t-window, t] across history and current time.
			for _, tVal := range allGranted {
				count := 0
				for _, g := range allGranted {
					if g > tVal-window && g <= tVal {
						count++
					}
				}
				if count > limit {
					t.Fatalf("trial %d step %d: window (%d, %d] has %d > limit %d",
						trial, step, tVal-window, tVal, count, limit)
				}
			}
			countNow := 0
			for _, g := range allGranted {
				if g > now-window && g <= now {
					countNow++
				}
			}
			if countNow > limit || countNow != len(state) {
				t.Fatalf("trial %d step %d: active window (%d, %d] count=%d len(state)=%d limit=%d",
					trial, step, now-window, now, countNow, len(state), limit)
			}
		}
	}
}

func bigLimit(totalNodes, percent int) int {
	if totalNodes <= 0 || percent <= 0 {
		return 1
	}
	prod := new(big.Int).Mul(big.NewInt(int64(totalNodes)), big.NewInt(int64(percent)))
	prod.Add(prod, big.NewInt(99))
	prod.Quo(prod, big.NewInt(100))
	maxInt := big.NewInt(int64(math.MaxInt))
	if prod.Cmp(maxInt) >= 0 {
		return math.MaxInt
	}
	return max(1, int(prod.Int64()))
}

func TestLimitOverflowAndSweep(t *testing.T) {
	got := Limit(math.MaxInt/2, 3)
	want := bigLimit(math.MaxInt/2, 3)
	if got == 1 {
		t.Fatalf("Limit(math.MaxInt/2, 3) = 1, want %d", want)
	}
	if got != want {
		t.Fatalf("Limit(math.MaxInt/2, 3) = %d, want %d", got, want)
	}

	vals := []int{
		math.MinInt, -100, -1, 0, 1, 2, 3, 7, 50, 99, 100, 101, 199, 200, 201,
		math.MaxInt/100 - 1, math.MaxInt / 100, math.MaxInt/100 + 1,
		math.MaxInt/10 - 1, math.MaxInt / 10, math.MaxInt/10 + 1,
		math.MaxInt/3 - 1, math.MaxInt / 3, math.MaxInt/3 + 1,
		math.MaxInt/2 - 1, math.MaxInt / 2, math.MaxInt/2 + 1,
		math.MaxInt - 101, math.MaxInt - 100, math.MaxInt - 99, math.MaxInt - 1, math.MaxInt,
	}
	for _, n := range vals {
		for _, p := range vals {
			want := bigLimit(n, p)
			if got := Limit(n, p); got != want {
				t.Errorf("Limit(%d, %d) = %d, want %d", n, p, got, want)
			}
		}
	}

	rng := rand.New(rand.NewPCG(0x11a17, 0x9e3779b97f4a7c15))
	for range 2000 {
		n := int(rng.Int64N(math.MaxInt))
		p := int(rng.Int64N(math.MaxInt))
		want := bigLimit(n, p)
		if got := Limit(n, p); got != want {
			t.Fatalf("Limit(%d, %d) = %d, want %d", n, p, got, want)
		}
	}
}

func TestGrantNegativeDomain(t *testing.T) {
	tests := []struct {
		name    string
		granted []int64
		now     int64
		window  int64
		limit   int
	}{
		{
			name:    "negative now",
			granted: []int64{10, 50},
			now:     -1,
			window:  60,
			limit:   5,
		},
		{
			name:    "min int64 now",
			granted: []int64{0, 10},
			now:     math.MinInt64,
			window:  1,
			limit:   5,
		},
		{
			name:    "negative window",
			granted: []int64{10, 50},
			now:     100,
			window:  -1,
			limit:   5,
		},
		{
			name:    "negative window wrapping cutoff",
			granted: []int64{10, 50},
			now:     math.MaxInt64,
			window:  -10,
			limit:   5,
		},
		{
			name:    "min int64 window",
			granted: []int64{10, 50},
			now:     100,
			window:  math.MinInt64,
			limit:   5,
		},
		{
			name:    "both now and window negative",
			granted: []int64{10, 50},
			now:     -5,
			window:  -10,
			limit:   5,
		},
		{
			name:    "negative limit",
			granted: []int64{10, 50},
			now:     100,
			window:  60,
			limit:   -1,
		},
		{
			name:    "negative entry in granted",
			granted: []int64{10, -1, 50},
			now:     100,
			window:  60,
			limit:   5,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			backing := make([]int64, len(tc.granted)+4)
			copy(backing, tc.granted)
			backing[len(tc.granted)] = 999999
			input := backing[:len(tc.granted)]
			snapshot := slices.Clone(tc.granted)

			gotNext, gotOK := Grant(input, tc.now, tc.window, tc.limit)
			if gotOK {
				t.Fatalf("Grant(%v, %d, %d, %d) ok = true, want false", tc.granted, tc.now, tc.window, tc.limit)
			}
			if !slices.Equal(gotNext, snapshot) {
				t.Fatalf("Grant(%v, %d, %d, %d) next = %v, want unchanged %v", tc.granted, tc.now, tc.window, tc.limit, gotNext, snapshot)
			}
			if !slices.Equal(input, snapshot) {
				t.Fatalf("input slice mutated: got %v, want %v", input, snapshot)
			}
			if input[:cap(input)][len(tc.granted)] != 999999 {
				t.Fatalf("spare capacity of input slice mutated")
			}
		})
	}
}
