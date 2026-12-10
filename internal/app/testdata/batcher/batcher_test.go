package batcher

import (
	"slices"
	"testing"
)

func TestSizes(t *testing.T) {
	if got := Sizes(10, 4); !slices.Equal(got, []int{4, 4, 2}) {
		t.Errorf("Sizes(10, 4) = %v, want [4 4 2]", got)
	}
	if got := Sizes(3, 4); !slices.Equal(got, []int{3}) {
		t.Errorf("Sizes(3, 4) = %v, want [3]", got)
	}
}
