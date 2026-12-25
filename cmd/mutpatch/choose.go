package main

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/mpyw/mutpatch/internal/mutant"
)

// chooseMutants takes the shard first, so that a filter moves no mutant to
// another one.
//
//declscope:shared // command.go runs these
func chooseMutants(mutants []mutant.Mutant, shard, filter string) ([]mutant.Mutant, error) {
	var k, n int
	if _, err := fmt.Sscanf(shard, "%d/%d", &k, &n); err != nil || k < 1 || k > n || shard != fmt.Sprintf("%d/%d", k, n) {
		return nil, fmt.Errorf("--shard is %q, not k/n with 1 <= k <= n, such as 2/4", shard)
	}
	re, err := regexp.Compile(filter)
	if err != nil {
		return nil, fmt.Errorf("--run: %w", err)
	}
	var chosen []mutant.Mutant
	for i, m := range mutants {
		text := m.Path + "\n" + m.Name + "\n" + m.Check + "\n" + string(m.Patch)
		if i%n == k-1 && re.MatchString(text) {
			chosen = append(chosen, m)
		}
	}
	if len(chosen) == 0 {
		return nil, errors.New("no mutant to run")
	}
	return chosen, nil
}
