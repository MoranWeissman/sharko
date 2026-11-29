package main

import "fmt"

// plural renders a count with its noun: "1 cluster", "3 clusters". It is
// used instead of writing "cluster(s)" in text a person reads (LO-70).
func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
