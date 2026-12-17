package repo

import "testing"

// TestSplitPagedRange covers the range conversion of a paged request over the "member final state" main segment and the "alias changed only" alias segment.
//
// Logically the result set is the concatenation of "the main segment (mainCount rows) followed by the alias segment"; the cases are classified by the position of offset relative to the main segment:
// entirely within the main segment, across the segment boundary, exactly on the boundary, entirely within the alias segment, beyond the main segment total, and degenerate cases such as an empty main segment and
// invalid parameters.
func TestSplitPagedRange(t *testing.T) {
	tests := []struct {
		name      string
		offset    int
		limit     int
		mainCount int64
		want      pagedRangeSplit
	}{
		{
			name:      "entirely within the main segment",
			offset:    0,
			limit:     500,
			mainCount: 1203,
			want:      pagedRangeSplit{MainOffset: 0, MainTake: 500, AliasOffset: 0, AliasTake: 0},
		},
		{
			name:      "entirely_within_main_segment_not_first_page",
			offset:    500,
			limit:     500,
			mainCount: 1203,
			want:      pagedRangeSplit{MainOffset: 500, MainTake: 500, AliasOffset: 0, AliasTake: 0},
		},
		{
			name:      "across_segment_boundary_main_segment_remainder_less_than_a_page",
			offset:    1000,
			limit:     500,
			mainCount: 1203,
			want:      pagedRangeSplit{MainOffset: 1000, MainTake: 203, AliasOffset: 0, AliasTake: 297},
		},
		{
			name:      "exactly_on_segment_boundary_all_from_alias_segment",
			offset:    1203,
			limit:     500,
			mainCount: 1203,
			want:      pagedRangeSplit{MainOffset: 1203, MainTake: 0, AliasOffset: 0, AliasTake: 500},
		},
		{
			name:      "entirely_within_alias_segment",
			offset:    1500,
			limit:     500,
			mainCount: 1203,
			want:      pagedRangeSplit{MainOffset: 1203, MainTake: 0, AliasOffset: 297, AliasTake: 500},
		},
		{
			name:      "empty_main_segment_all_from_alias_segment",
			offset:    0,
			limit:     500,
			mainCount: 0,
			want:      pagedRangeSplit{MainOffset: 0, MainTake: 0, AliasOffset: 0, AliasTake: 500},
		},
		{
			name:      "offset far beyond the main segment total",
			offset:    9999,
			limit:     100,
			mainCount: 10,
			want:      pagedRangeSplit{MainOffset: 10, MainTake: 0, AliasOffset: 9989, AliasTake: 100},
		},
		{
			name:      "limit larger than the main segment remainder and the main segment is taken exactly",
			offset:    0,
			limit:     500,
			mainCount: 200,
			want:      pagedRangeSplit{MainOffset: 0, MainTake: 200, AliasOffset: 0, AliasTake: 300},
		},
		{
			name:      "no rows taken when limit is 0",
			offset:    100,
			limit:     0,
			mainCount: 1203,
			want:      pagedRangeSplit{},
		},
		{
			name:      "no rows taken when limit is negative",
			offset:    100,
			limit:     -1,
			mainCount: 1203,
			want:      pagedRangeSplit{},
		},
		{
			name:      "negative offset is treated as 0",
			offset:    -5,
			limit:     100,
			mainCount: 1203,
			want:      pagedRangeSplit{MainOffset: 0, MainTake: 100, AliasOffset: 0, AliasTake: 0},
		},
		{
			name:      "negative mainCount is treated as 0",
			offset:    0,
			limit:     100,
			mainCount: -1,
			want:      pagedRangeSplit{MainOffset: 0, MainTake: 0, AliasOffset: 0, AliasTake: 100},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitPagedRange(tt.offset, tt.limit, tt.mainCount)
			if got != tt.want {
				t.Fatalf("splitPagedRange(%d, %d, %d) = %+v, want %+v",
					tt.offset, tt.limit, tt.mainCount, got, tt.want)
			}
		})
	}
}

// TestSplitPagedRangeCoversEveryRowExactlyOnce advances page by page, verifying that paging neither fetches a row twice nor skips one.
//
// This is exactly the core invariant of the paging: when the logical result set is paged through with a fixed page size, every row must be fetched once and only once.
func TestSplitPagedRangeCoversEveryRowExactlyOnce(t *testing.T) {
	const pageSize = 500

	cases := []struct {
		mainCount  int64
		aliasCount int
	}{
		{mainCount: 1203, aliasCount: 400},
		{mainCount: 1000, aliasCount: 0},
		{mainCount: 0, aliasCount: 137},
		{mainCount: 500, aliasCount: 500},
		{mainCount: 8174, aliasCount: 3},
		{mainCount: 1, aliasCount: 1},
	}

	for _, c := range cases {
		total := int(c.mainCount) + c.aliasCount

		// hits[i] records how many times row i of the logical result set was fetched
		hits := make([]int, total)

		for offset := 0; offset < total; offset += pageSize {
			split := splitPagedRange(offset, pageSize, c.mainCount)

			for i := 0; i < split.MainTake; i++ {
				idx := split.MainOffset + i
				if idx >= int(c.mainCount) {
					t.Fatalf("mainCount=%d aliasCount=%d offset=%d: main segment fetch out of range, idx=%d",
						c.mainCount, c.aliasCount, offset, idx)
				}
				hits[idx]++
			}

			// The actual number of rows of the alias segment is converged by getAliasRenameChangesPaged itself; the same trimming is simulated here
			aliasStart := min(split.AliasOffset, c.aliasCount)
			aliasEnd := min(aliasStart+split.AliasTake, c.aliasCount)
			for idx := aliasStart; idx < aliasEnd; idx++ {
				hits[int(c.mainCount)+idx]++
			}
		}

		for i, n := range hits {
			if n != 1 {
				t.Fatalf("mainCount=%d aliasCount=%d: row %d was fetched %d times, want exactly 1",
					c.mainCount, c.aliasCount, i, n)
			}
		}
	}
}
