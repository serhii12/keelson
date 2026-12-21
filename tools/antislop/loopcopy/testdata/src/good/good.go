package good

import "slices"

func Append(xs []int) []int {
	var acc []int
	for _, x := range xs {
		acc = append(acc, x)
	}
	return acc
}

func Snapshots(xs []int) [][]int {
	var acc []int
	var snaps [][]int
	for _, x := range xs {
		acc = append(acc, x)
		snaps = append(snaps, slices.Clone(acc))
	}
	return snaps
}

func PerIteration(xs [][]int) int {
	n := 0
	for _, x := range xs {
		cur := []int{}
		cur = append(cur, x...)
		cur = slices.Clone(cur)
		n += len(cur)
	}
	return n
}

func Once(xs []int) []int {
	acc := slices.Clone(xs)
	acc = append([]int{}, acc...)
	return acc
}
