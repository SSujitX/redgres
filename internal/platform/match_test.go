package platform

import (
	"slices"
	"testing"
)

func TestBestNames(t *testing.T) {
	names := []string{"a-shop", "b-shop", "shop-b", "Shop", "shop", "shop-a", "other"}
	for _, tc := range []struct {
		q     string
		limit int
		want  []string
		more  bool
	}{
		{"shop", 0, []string{"shop", "Shop", "shop-a", "shop-b", "a-shop", "b-shop"}, false},
		{"shop", 2, []string{"shop", "Shop"}, true},
		{"SHOP", 3, []string{"Shop", "shop", "shop-a"}, true},
		{"other", 1, []string{"other"}, false},
		{"none", 5, []string{}, false},
		{"", 5, []string{}, false},
	} {
		if got, more := BestNames(names, tc.q, tc.limit); !slices.Equal(got, tc.want) || more != tc.more {
			t.Errorf("%q, %d: %v %v, want %v %v", tc.q, tc.limit, got, more, tc.want, tc.more)
		}
	}
}
