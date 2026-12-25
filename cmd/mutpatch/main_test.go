package main

import (
	"os"
	"testing"
)

// TestMain runs the command itself when a test starts this binary for that.
func TestMain(m *testing.M) {
	if os.Getenv("MUTPATCH_TEST_MAIN") != "" {
		main()
	}
	os.Exit(m.Run())
}
