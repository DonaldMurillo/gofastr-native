package windows

import (
	"slices"
	"testing"
)

func TestButtonRowsNeverOverlap(t *testing.T) {
	// 246 units fit three 64-unit buttons with 4 between them.
	lefts, rows := buttonRows(5, 246, 64, 4)
	if !slices.Equal(lefts, []int{46, 114, 182, 114, 182}) || !slices.Equal(rows, []int{0, 0, 0, 1, 1}) {
		t.Fatalf("lefts %v rows %v", lefts, rows)
	}
	for count := 1; count <= 16; count++ {
		lefts, rows := buttonRows(count, 246, 64, 4)
		for i := range count {
			if lefts[i] < 0 || lefts[i]+64 > 246 {
				t.Fatalf("%d buttons: button %d at %d leaves the room", count, i, lefts[i])
			}
			for j := range i {
				if rows[i] == rows[j] && lefts[i] < lefts[j]+64+4 && lefts[j] < lefts[i]+64+4 {
					t.Fatalf("%d buttons: %d and %d overlap", count, i, j)
				}
			}
		}
	}
}
