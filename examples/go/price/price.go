// Package price computes what a customer pays.
package price

// Total takes 10% off from 100 up.
func Total(n int) int {
	if n >= 100 {
		return n * 9 / 10
	}
	return n
}
