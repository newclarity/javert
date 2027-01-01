package datafile

import (
	"slices"
	"strings"
)

// maxCells limits the work of comparing two files line by line.
const maxCells = 30_000_000

// block is a run of lines that differ, in the old and the new text.
type block struct {
	start, end int
	with       []string
}

// Merge makes the changes from base to want in now, which may have others. ok
// is false if both changed the same lines, or lines next to each other.
func Merge(base, want, now []byte) (merged []byte, ok bool) {
	var mine, others []block
	var out []string
	var at int

	old := slices.Collect(strings.Lines(string(base)))
	mine, ok = compare(old, slices.Collect(strings.Lines(string(want))))
	if !ok {
		goto end
	}
	others, ok = compare(old, slices.Collect(strings.Lines(string(now))))
	if !ok {
		goto end
	}
	for _, m := range mine {
		for _, o := range others {
			ok = ok && (m.end < o.start || o.end < m.start)
		}
	}
	if !ok {
		goto end
	}
	mine = append(mine, others...)
	slices.SortFunc(mine, func(a, b block) int { return a.start - b.start })
	for _, b := range mine {
		out = append(out, old[at:b.start]...)
		out = append(out, b.with...)
		at = b.end
	}
	out = append(out, old[at:]...)
	merged = []byte(strings.Join(out, ""))
end:
	return merged, ok
}

// compare returns the blocks that turn a into b. ok is false if that would
// take too long.
func compare(a, b []string) (blocks []block, ok bool) {
	var head, tail int
	var longest [][]int32
	var i, j int

	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	a, b = a[:len(a)-tail], b[:len(b)-tail]
	rows, columns := len(a)-head, len(b)-head
	ok = rows*columns <= maxCells
	if !ok || rows+columns == 0 {
		goto end
	}
	// longest has how many lines the rests of both have in common.
	longest = make([][]int32, rows+1)
	for i := range longest {
		longest[i] = make([]int32, columns+1)
	}
	for i := rows - 1; i >= 0; i-- {
		for j := columns - 1; j >= 0; j-- {
			longest[i][j] = max(longest[i+1][j], longest[i][j+1])
			if a[head+i] == b[head+j] {
				longest[i][j] = longest[i+1][j+1] + 1
			}
		}
	}
	for i < rows || j < columns {
		if i < rows && j < columns && a[head+i] == b[head+j] {
			i, j = i+1, j+1
			continue
		}
		fromI, fromJ := i, j
		for (i < rows || j < columns) && !(i < rows && j < columns && a[head+i] == b[head+j]) {
			if j >= columns || i < rows && longest[i+1][j] >= longest[i][j+1] {
				i++
			} else {
				j++
			}
		}
		blocks = append(blocks, block{head + fromI, head + i, b[head+fromJ : head+j]})
	}
end:
	return blocks, ok
}
