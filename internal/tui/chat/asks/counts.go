package asks

import (
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
)

// farthest is how many changed lines are told apart. A file that changes more counts as rewritten from its first change to its last.
const farthest = 4000

// counts returns how many lines an edit adds and removes.
func counts(e *agentv1.Edit) (added, gone int) {
	before, after := lines(e.GetBefore()), lines(e.GetAfter())
	for len(before) > 0 && len(after) > 0 && before[0] == after[0] {
		before, after = before[1:], after[1:]
	}
	for len(before) > 0 && len(after) > 0 && before[len(before)-1] == after[len(after)-1] {
		before, after = before[:len(before)-1], after[:len(after)-1]
	}
	n, m := len(before), len(after)
	if n == 0 || m == 0 {
		return m, n
	}
	// The shortest way from one text to the other, by Myers: reach[k] is how far into before it gets on diagonal k with d changes.
	most := min(n+m, farthest)
	reach := make([]int, 2*most+3)
	for d := 0; d <= most; d++ {
		for k := -d; k <= d; k += 2 {
			at := most + 1 + k
			x := reach[at-1] + 1
			if k == -d || k != d && reach[at-1] < reach[at+1] {
				x = reach[at+1]
			}
			for x < n && x-k < m && before[x] == after[x-k] {
				x++
			}
			if reach[at] = x; x >= n && x-k >= m {
				return (d + m - n) / 2, (d + n - m) / 2
			}
		}
	}
	return m, n
}

func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}
