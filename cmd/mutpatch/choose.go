package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"

	"github.com/mpyw/mutpatch/internal/mutant"
)

// chooseMutants returns the mutants of a shard that match a filter. A shard may
// have none, but it is an error when no shard has one.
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
	matched := false
	for _, m := range mutants {
		text := m.Path + "\n" + m.Name + "\n" + m.Check + "\n" + string(m.Patch)
		if !re.MatchString(text) {
			continue
		}
		matched = true
		if chooseShard(m.Path, n) == k {
			chosen = append(chosen, m)
		}
	}
	if !matched {
		return nil, errors.New("no mutant to run")
	}
	return chosen, nil
}

// chooseShard goes by the path alone. By the place in the list, a new mutant would
// move those after it to other shards, where their results are not cached.
func chooseShard(path string, n int) int {
	sum := sha256.Sum256([]byte(path))
	return int(binary.BigEndian.Uint64(sum[:])%uint64(n)) + 1
}
