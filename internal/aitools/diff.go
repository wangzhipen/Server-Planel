package aitools

import (
	"fmt"
	"strings"
)

const (
	diffContext  = 2
	diffMaxLines = 160
	// diffMaxCells bounds the LCS table for the changed middle of a file.
	diffMaxCells = 4_000_000
)

type diffOp struct {
	kind byte // ' ', '-', '+'
	text string
}

// unifiedDiff renders the change from before to after as hunks of "- " and
// "+ " lines with two lines of context, headed by the line number. It
// returns the rendering and the added/removed line counts.
func unifiedDiff(before, after string) (string, int, int) {
	ops := diffOps(before, after)
	added, removed := 0, 0
	for _, op := range ops {
		switch op.kind {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	return renderHunks(ops), added, removed
}

// diffOps is the line-by-line edit from before to after.
func diffOps(before, after string) []diffOp {
	a, b := splitLines(before), splitLines(after)
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	ops := make([]diffOp, 0, len(a)+len(b))
	for _, line := range a[:prefix] {
		ops = append(ops, diffOp{' ', line})
	}
	ops = append(ops, middleOps(a[prefix:len(a)-suffix], b[prefix:len(b)-suffix])...)
	for _, line := range a[len(a)-suffix:] {
		ops = append(ops, diffOp{' ', line})
	}
	return ops
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// middleOps diffs the changed region with a longest-common-subsequence
// table; an oversized region is shown as removed then added.
func middleOps(a, b []string) []diffOp {
	ops := make([]diffOp, 0, len(a)+len(b))
	if len(a)*len(b) > diffMaxCells {
		for _, line := range a {
			ops = append(ops, diffOp{'-', line})
		}
		for _, line := range b {
			ops = append(ops, diffOp{'+', line})
		}
		return ops
	}
	table := make([][]int32, len(a)+1)
	for i := range table {
		table[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i][j] = table[i+1][j+1] + 1
			} else if table[i+1][j] >= table[i][j+1] {
				table[i][j] = table[i+1][j]
			} else {
				table[i][j] = table[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{' ', a[i]})
			i, j = i+1, j+1
		case table[i+1][j] >= table[i][j+1]:
			ops = append(ops, diffOp{'-', a[i]})
			i++
		default:
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		ops = append(ops, diffOp{'-', a[i]})
	}
	for ; j < len(b); j++ {
		ops = append(ops, diffOp{'+', b[j]})
	}
	return ops
}

func renderHunks(ops []diffOp) string {
	show := make([]bool, len(ops))
	for index, op := range ops {
		if op.kind == ' ' {
			continue
		}
		for k := index - diffContext; k <= index+diffContext; k++ {
			if k >= 0 && k < len(ops) {
				show[k] = true
			}
		}
	}
	var out []string
	line := 1 // line number in the original file
	for index, op := range ops {
		if show[index] && (index == 0 || !show[index-1]) {
			out = append(out, fmt.Sprintf("@@ 第 %d 行 @@", line))
		}
		if show[index] {
			out = append(out, string(op.kind)+" "+op.text)
		}
		if op.kind != '+' {
			line++
		}
		if len(out) >= diffMaxLines {
			out = append(out, "…（改动较多，仅显示前 160 行）")
			break
		}
	}
	return strings.Join(out, "\n")
}
