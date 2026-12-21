package bad

import (
	"maps"
	"slices"
)

func Clone(xs []int) []int {
	var acc []int
	for _, x := range xs {
		acc = append(slices.Clone(acc), x) // want `loopcopy: copying accumulator acc`
	}
	return acc
}

func EmptyLiteral(xs []int) []int {
	acc := []int{}
	for _, x := range xs {
		acc = append(append([]int{}, acc...), x) // want `loopcopy: copying accumulator acc`
	}
	return acc
}

func NilConversion(xs []int) []int {
	var acc []int
	for i := 0; i < len(xs); i++ {
		acc = append([]int(nil), acc...) // want `loopcopy: copying accumulator acc`
		acc = append(acc, xs[i])
	}
	return acc
}

func Maps(keys []string) map[string]bool {
	seen := map[string]bool{}
	for _, k := range keys {
		seen = maps.Clone(seen) // want `loopcopy: copying accumulator seen`
		seen[k] = true
	}
	return seen
}

func Concat(parts [][]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = slices.Concat(out, p) // want `loopcopy: copying accumulator out`
	}
	return out
}
