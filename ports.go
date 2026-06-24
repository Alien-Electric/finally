package main

import "fmt"

func allocPort(used map[int]bool, lo, hi int) (int, error) {
	for p := lo; p <= hi; p++ {
		if !used[p] {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free port in range %d–%d", lo, hi)
}
