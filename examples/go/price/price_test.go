package price

import "testing"

func TestTotal(t *testing.T) {
	for n, want := range map[int]int{99: 99, 100: 90} {
		if got := Total(n); got != want {
			t.Errorf("Total(%d) = %d, want %d", n, got, want)
		}
	}
}
