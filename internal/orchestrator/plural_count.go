package orchestrator

import "fmt"

// pluralCount renders a count with its noun: "1 cluster", "3 clusters".
func pluralCount(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
